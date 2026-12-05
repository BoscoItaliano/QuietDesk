mod native;
mod platform;
mod playback;
mod target;

use self::native::*;
use self::platform::{Frame, Platform};
use crate::session_microphone::{
    Action as MicAction, Microphone, Panel as MicPanel, Status as MicStatus,
};
use quietdesk_core::PairingKey;
use quietdesk_core::account::AccountBridge;
use quietdesk_core::error::{DeskError, Result as CoreResult};
use quietdesk_core::input::{DoubleClick, PcKeyEvent, ViewerInputTranslator};
use quietdesk_core::keymap::PcModifierMapping;
use quietdesk_core::messages::StreamSettings;
use quietdesk_core::peer::{self, PeerConfig};
use quietdesk_core::reliability::{self, RetryStatus, ViewerControl};
use quietdesk_core::viewer::{ViewerCommand, ViewerEnd};
use quietdesk_core::wire::MAXIMUM_CLIPBOARD_BYTES;
use serde_json::json;
use std::ffi::{CStr, CString, c_char, c_void};
use std::io::{self, Write};
use std::ptr::{self, NonNull};
use std::sync::atomic::AtomicBool;
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};
use tokio::sync::{mpsc, watch};

use target::{Destination, Target};

const HELP: &str = "Ctrl+Alt+Shift+1   Show this help
Ctrl+Alt+Shift+2   Toggle Fit / Actual pixels
Ctrl+Alt+Shift+3   Toggle remote audio
Ctrl+Alt+Shift+4   Approve sending local clipboard text
Ctrl+Alt+Shift+5   Request remote text / approve copying received text
Ctrl+Alt+Shift+6   Choose audio output
Ctrl+Alt+Shift+7   Request or stop session microphone (if configured)
Ctrl+Alt+Shift+8   Mute or resume session microphone

Mouse and keys are sent while the picture is focused and the host allows control.
Close this window to disconnect and stop automatic retries.";

struct View {
    generation: u64,
    connected: bool,
    can_control: bool,
    host: String,
    status: String,
    frame: Option<Arc<Frame>>,
    clipboard: Option<String>,
    clipboard_sync: bool,
    remote_audio: bool,
    audio_enabled: bool,
    audio_pending: bool,
    microphone: MicPanel,
}

impl View {
    fn new(generation: u64, status: String) -> Self {
        Self {
            generation,
            status,
            connected: false,
            can_control: false,
            host: String::new(),
            frame: None,
            clipboard: None,
            clipboard_sync: false,
            remote_audio: false,
            audio_enabled: false,
            audio_pending: false,
            microphone: Default::default(),
        }
    }
}

type Shared = Arc<Mutex<View>>;

pub fn run(args: &[&str]) -> crate::Result<()> {
    let (microphone_source, args) = match args {
        ["--microphone-source", serial, rest @ ..] => {
            let serial = serial.parse::<u64>()?;
            if serial == 0 {
                return Err("Select a nonzero PipeWire source object.serial".into());
            }
            (Some(CString::new(serial.to_string())?), rest)
        }
        _ => (None, args),
    };
    let destination = match args {
        ["--terminal-menu"] => prompt()?,
        ["address", host, port] => {
            let code = crate::secret(&mut crate::secret_input()?, 256)?;
            Destination::paired(host, port.parse()?, PairingKey::parse(&code)?)?
        }
        ["invite"] => Destination::invitation(&crate::secret(&mut crate::secret_input()?, 512)?)?,
        ["account", id] => Destination::Account(id.parse()?),
        _ => return Err("Invalid connection command. See quietdesk --help.".into()),
    };
    if unsafe { qd_decoder_available(0) } == 0 {
        return Err("The installed FFmpeg cannot decode H.264".into());
    }
    let window = Window::open()?;
    let video_backend = c_string(unsafe { qd_backend() }).unwrap_or_else(|| "unknown".into());
    let audio_backend = c_string(unsafe { qd_audio_backend() });
    let (output, selection) = watch::channel(None);
    let selection = audio_backend.as_ref().map(|_| selection);
    let state = Arc::new(Mutex::new(View::new(0, "Connecting".into())));
    let (commands, controls) = mpsc::unbounded_channel();
    let worker = thread::Builder::new()
        .name("quietdesk-session".into())
        .spawn({
            let state = state.clone();
            let commands = commands.clone();
            move || {
                let result = tokio::runtime::Builder::new_current_thread()
                    .enable_all()
                    .build()
                    .map_err(DeskError::from)
                    .and_then(|runtime| {
                        runtime.block_on(session(
                            destination,
                            &state,
                            commands,
                            controls,
                            selection,
                            microphone_source,
                        ))
                    });
                let mut view = state.lock().unwrap();
                let status = match result {
                    Ok(end) => format!("Disconnected · {}", end.reason),
                    Err(error) => format!("Disconnected · {error}"),
                };
                *view = View::new(view.generation, status);
            }
        })?;
    let result = window.interact(
        &state,
        &commands,
        &output,
        &video_backend,
        audio_backend.as_deref(),
    );
    let _ = commands.send(ViewerCommand::Disconnect.into());
    worker
        .join()
        .map_err(|_| "Session worker stopped unexpectedly")?;
    result?;
    Ok(())
}

async fn session(
    destination: Destination,
    state: &Shared,
    commands: mpsc::UnboundedSender<ViewerControl>,
    controls: mpsc::UnboundedReceiver<ViewerControl>,
    selection: Option<watch::Receiver<Option<CString>>>,
    microphone_source: Option<CString>,
) -> CoreResult<ViewerEnd> {
    let target = Target::open(destination).await?;
    let hardware = Arc::new(AtomicBool::new(
        std::env::var_os("QUIETDESK_SOFTWARE_DECODE").is_none(),
    ));
    let mut generation = 0;
    let end = reliability::run(
        StreamSettings::new(1920, 30, 8),
        true,
        controls,
        |retry| {
            let status = match retry {
                RetryStatus::Waiting {
                    attempt, reason, ..
                } => format!("Reconnecting (attempt {attempt}) · {reason}"),
                RetryStatus::Connecting { attempt } => format!("Connecting (attempt {attempt})"),
                RetryStatus::Deferred { reason } => {
                    format!("Reconnect when window is focused · {reason}")
                }
            };
            let mut view = state.lock().unwrap();
            *view = View::new(view.generation, status);
        },
        || {
            let target = target.clone();
            async move { target.connect().await }
        },
        |connection, attempt| {
            generation += 1;
            state.lock().unwrap().generation = generation;
            let commands = commands.clone();
            let selection = selection.clone();
            let hardware = hardware.clone();
            let microphone_source = microphone_source.clone();
            async move {
                let (stream, _line) = (connection.stream, connection._line);
                let (peer, incoming) = peer::spawn(stream, PeerConfig::default());
                let (ack, acknowledgements) = mpsc::unbounded_channel();
                let mut platform = Platform::new(state.clone(), ack, commands, selection, hardware);
                if let Some(serial) = microphone_source {
                    platform.microphone = Some(Microphone::sender(
                        state.lock().unwrap().microphone.clone(),
                        serial,
                    ));
                }
                let end = attempt
                    .run(peer.clone(), incoming, &mut platform, acknowledgements)
                    .await;
                drop(platform);
                {
                    let mut view = state.lock().unwrap();
                    *view = View::new(view.generation, "Disconnected".into());
                }
                peer.finished().await;
                end
            }
        },
    )
    .await;
    Ok(end)
}

fn prompt() -> crate::Result<Destination> {
    println!(
        "QuietDesk\n  1  Address and pairing code\n  2  Pairing invitation\n  3  My account device"
    );
    match line("Connection method: ")?.as_str() {
        "1" => {
            let host = line("Host: ")?;
            let port = line("Port: ")?.parse()?;
            let code = hidden_line("Pairing code: ", 256)?;
            Ok(Destination::paired(&host, port, PairingKey::parse(&code)?)?)
        }
        "2" => Ok(Destination::invitation(&hidden_line(
            "Pairing invitation: ",
            512,
        )?)?),
        "3" => {
            let snapshot = crate::account::Bridge::open()?.request("account.state", json!({}))?;
            if snapshot["phase"] != "loggedIn" {
                return Err(
                    "Sign in with quietdesk account login before selecting a device.".into(),
                );
            }
            if let Some(devices) = snapshot["devices"].as_array() {
                for device in devices {
                    if let Some(uuid) = device["uuid"]
                        .as_str()
                        .and_then(|uuid| uuid.parse::<uuid::Uuid>().ok())
                    {
                        println!(
                            "  {uuid}  {}",
                            clean(device["name"].as_str().unwrap_or(""), 80)
                        );
                    }
                }
            }
            Ok(Destination::Account(line("Device UUID: ")?.parse()?))
        }
        _ => Err("Choose 1, 2, or 3.".into()),
    }
}

fn line(prompt: &str) -> crate::Result<String> {
    print!("{prompt}");
    io::stdout().flush()?;
    Ok(crate::secret(&mut io::stdin().lock(), 512)?.trim().into())
}

fn hidden_line(prompt: &str, limit: u64) -> crate::Result<String> {
    use std::io::IsTerminal;
    use std::process::{Command, Stdio};

    struct Restore(String);
    impl Drop for Restore {
        fn drop(&mut self) {
            let _ = Command::new("stty").arg(&self.0).status();
        }
    }

    print!("{prompt}");
    io::stdout().flush()?;
    if !io::stdin().is_terminal() {
        return crate::secret(&mut io::stdin().lock(), limit);
    }
    let saved = Command::new("stty")
        .arg("-g")
        .stdin(Stdio::inherit())
        .output()?;
    if !saved.status.success() {
        return Err("Cannot read terminal settings".into());
    }
    let restore = Restore(String::from_utf8(saved.stdout)?.trim().into());
    // In the short no-echo prompt, Ctrl+C produces a byte instead of terminating before restoration.
    if !Command::new("stty")
        .args(["-echo", "-isig"])
        .status()?
        .success()
    {
        return Err("Cannot hide terminal input".into());
    }
    let value = crate::secret(&mut io::stdin().lock(), limit);
    drop(restore);
    println!();
    value
}

struct Window(NonNull<c_void>);

impl Window {
    fn open() -> CoreResult<Self> {
        NonNull::new(unsafe { qd_window_new() })
            .map(Self)
            .ok_or_else(error)
    }

    fn dialog(&self, title: &str, text: &str, action: Option<&str>) -> CoreResult<bool> {
        let title = CString::new(title).expect("dialog title");
        let text = CString::new(text).expect("dialog text");
        let action = action.map(|text| CString::new(text).expect("dialog action"));
        match unsafe {
            qd_dialog(
                self.0.as_ptr(),
                title.as_ptr(),
                text.as_ptr(),
                action.as_ref().map_or(ptr::null(), |it| it.as_ptr()),
            )
        } {
            -1 => Err(error()),
            accepted => Ok(accepted == 1),
        }
    }

    fn interact(
        &self,
        shared: &Shared,
        commands: &mpsc::UnboundedSender<ViewerControl>,
        output: &watch::Sender<Option<CString>>,
        backend: &str,
        audio: Option<&str>,
    ) -> CoreResult<()> {
        let handle = self.0.as_ptr();
        let send = |command: ViewerCommand| {
            let _ = commands.send(command.into());
        };
        let start = Instant::now();
        let mut input = ViewerInputTranslator::new(
            PcModifierMapping::Standard,
            DoubleClick {
                interval: Duration::from_millis(500),
                distance: 4,
            },
        );
        let mut seen_generation = 0;
        let mut toolbar = (String::new(), String::new(), 0);
        let mut installed: Option<Arc<Frame>> = None;
        let mut focused = false;
        let mut had_control = false;
        let mut dirty = true;
        let mut actual = false;

        'window: loop {
            let (generation, connected, can_control, frame, next_toolbar) = {
                let view = shared.lock().unwrap();
                let video = view
                    .frame
                    .as_ref()
                    .map_or("Awaiting video", |frame| frame.decoder);
                let access = if view.can_control {
                    "Control"
                } else {
                    "View only"
                };
                let zoom = if actual { "Actual pixels" } else { "Fit" };
                let audio = if view.audio_pending {
                    "Audio pending"
                } else if view.audio_enabled {
                    audio.unwrap_or("Audio")
                } else if view.remote_audio {
                    "Audio off"
                } else {
                    "Audio unavailable"
                };
                let microphone_status = view.microphone.lock().unwrap().status;
                let microphone = microphone_status.viewer_label();
                let capabilities = i32::from(view.connected && view.remote_audio)
                    | (i32::from(view.connected && view.clipboard_sync) << 1)
                    | (i32::from(view.connected && !microphone.is_empty()) << 2)
                    | (i32::from(view.connected && matches!(microphone_status, MicStatus::Live | MicStatus::Muted)) << 3);
                let heading = if view.connected {
                    format!("{} · {access}", clean(&view.host, 60))
                } else {
                    "Remote desktop".into()
                };
                let status = if view.connected {
                    [backend, video, audio, zoom, microphone, &clean(&view.status, 160)]
                        .into_iter()
                        .filter(|part| !part.is_empty())
                        .collect::<Vec<_>>()
                        .join(" · ")
                } else {
                    clean(&view.status, 200)
                };
                (
                    view.generation,
                    view.connected,
                    view.can_control,
                    view.frame.clone(),
                    (heading, status, capabilities),
                )
            };
            if toolbar != next_toolbar {
                toolbar = next_toolbar;
                dirty = true;
            }
            if generation != seen_generation || (had_control && !can_control) {
                input.release_all();
                seen_generation = generation;
            }
            had_control = can_control;
            match (&installed, &frame) {
                (Some(previous), Some(next)) if Arc::ptr_eq(previous, next) => {}
                (_, Some(frame)) => {
                    if unsafe {
                        qd_window_upload(
                            handle,
                            frame.pixels.as_ptr(),
                            frame.width,
                            frame.height,
                            frame.stride,
                        )
                    } < 0
                    {
                        return Err(error());
                    }
                    installed = Some(frame.clone());
                    dirty = true;
                }
                (Some(_), None) => {
                    unsafe { qd_window_clear(handle) };
                    installed = None;
                    dirty = true;
                }
                (None, None) => {}
            }
            if dirty {
                let heading = CString::new(toolbar.0.as_str()).expect("heading filtered for NUL");
                let status = CString::new(toolbar.1.as_str()).expect("status filtered for NUL");
                if unsafe { qd_window_draw(handle, heading.as_ptr(), status.as_ptr(), toolbar.2) } < 0 {
                    return Err(error());
                }
                dirty = false;
            }

            let mut event = Event::default();
            let mut pending_move = None;
            for _ in 0..256 {
                if unsafe { qd_window_poll(handle, &mut event, toolbar.2) } == 0 {
                    break;
                }
                let (x, y) = (event.nx, event.ny);
                if event.kind != 4
                    && let Some(movement) = pending_move.take()
                {
                    let view = shared.lock().unwrap();
                    if matches!(event.kind, 3 | 5 | 6)
                        && view.generation == generation
                        && view.can_control
                    {
                        send(ViewerCommand::FlushPointer(Box::new(movement)));
                    }
                }
                match event.kind {
                    1 => break 'window,
                    2 => {
                        focused = false;
                        input.release_all();
                        send(ViewerCommand::ReleaseInput);
                        let _ = commands.send(ViewerControl::Idle(true));
                    }
                    9 => {
                        focused = true;
                        let _ = commands.send(ViewerControl::Idle(false));
                    }
                    7 => {
                        input.release_all();
                        send(ViewerCommand::ReleaseInput);
                        match event.code {
                            1 => {
                                let details = format!("{}\n{}\n\n{HELP}", toolbar.0, toolbar.1);
                                if let Err(error) = self.dialog("QuietDesk controls", &details, None) {
                                    shared.lock().unwrap().status = error.to_string();
                                }
                            }
                            2 => {
                                unsafe { qd_zoom(handle) };
                                actual = !actual;
                                dirty = true;
                            }
                            9 => break 'window,
                            _ if connected => {
                                if let Err(error) =
                                    self.action(event.code, shared, generation, output, &send)
                                {
                                    let mut view = shared.lock().unwrap();
                                    if view.generation == generation {
                                        view.status = error.to_string();
                                    }
                                }
                            }
                            _ => {}
                        }
                        // A modal can outlive a connection. Refresh state before accepting input again.
                        break;
                    }
                    8 => dirty = true,
                    10 => {
                        installed = None;
                        unsafe { qd_window_clear(handle) };
                        dirty = true;
                    }
                    _ if focused && can_control && frame.is_some() => {
                        let view = shared.lock().unwrap();
                        if view.generation != generation || !view.can_control {
                            break;
                        }
                        let inside = event.inside != 0;
                        let remote = match event.kind {
                            3 => input.key(
                                PcKeyEvent {
                                    scan_code: (event.code & 0xff) as u16,
                                    extended: event.code & 0x100 != 0,
                                    virtual_key: if event.code & 0x10000 != 0 {
                                        (event.code & 0xff) as u16
                                    } else {
                                        0
                                    },
                                    down: event.down != 0,
                                    repeat: event.repeat != 0,
                                },
                                event.caps != 0,
                            ),
                            4 if inside || !input.pressed_buttons().is_empty() => {
                                pending_move = Some(input.pointer_move(x, y));
                                None
                            }
                            5 if (event.down != 0 && inside)
                                || (event.down == 0
                                    && input
                                        .pressed_buttons()
                                        .contains(&i64::from(event.code))) =>
                            {
                                Some(input.button(
                                    i64::from(event.code),
                                    event.down != 0,
                                    x,
                                    y,
                                    start.elapsed(),
                                    (event.x, event.y),
                                ))
                            }
                            6 if inside => Some(input.wheel(event.dy, event.dx, x, y)),
                            _ => None,
                        };
                        if let Some(remote) = remote {
                            send(ViewerCommand::Input(remote));
                        }
                    }
                    _ => {}
                }
            }
            if let Some(movement) = pending_move {
                let view = shared.lock().unwrap();
                if view.generation == generation && view.can_control {
                    send(ViewerCommand::Input(movement));
                }
            }
            thread::sleep(Duration::from_millis(8));
        }
        Ok(())
    }

    fn action(
        &self,
        action: i32,
        shared: &Shared,
        generation: u64,
        output: &watch::Sender<Option<CString>>,
        send: &impl Fn(ViewerCommand),
    ) -> CoreResult<()> {
        let active = |view: &View| view.generation == generation && view.connected;
        match action {
            3 => {
                let mut view = shared.lock().unwrap();
                if active(&view) && view.remote_audio && !view.audio_pending {
                    view.audio_pending = true;
                    send(ViewerCommand::RemoteAudio(!view.audio_enabled));
                }
            }
            4 => {
                {
                    let view = shared.lock().unwrap();
                    if !active(&view) || !view.clipboard_sync {
                        return Ok(());
                    }
                }
                if !self.dialog(
                    "Send clipboard text",
                    "Read the local clipboard and send its text to this remote session?",
                    Some("Send text"),
                )? {
                    return Ok(());
                }
                // Confirm that the original authorized session survived the dialog before reading.
                if !active(&shared.lock().unwrap()) {
                    return Ok(());
                }
                let text = owned_string(unsafe { qd_clipboard_read() }).ok_or_else(error)?;
                if text.is_empty() || text.len() > MAXIMUM_CLIPBOARD_BYTES {
                    return Err(DeskError::invalid(
                        "Clipboard must contain between 1 byte and 1 MiB of text",
                    ));
                }
                let view = shared.lock().unwrap();
                if active(&view) {
                    send(ViewerCommand::SendClipboard(text));
                }
            }
            5 => {
                let text = {
                    let mut view = shared.lock().unwrap();
                    if !active(&view) || !view.clipboard_sync {
                        return Ok(());
                    }
                    let text = view.clipboard.take();
                    if text.is_none() {
                        view.status = "Requesting clipboard text".into();
                        send(ViewerCommand::RequestClipboard);
                    } else {
                        view.status.clear();
                    }
                    text
                };
                if let Some(text) = text
                    && self.dialog("Receive clipboard text", "Replace your local clipboard with the text received from this remote session?", Some("Copy text"))?
                {
                    let text = CString::new(text).map_err(|_| DeskError::invalid("Remote clipboard text contains a NUL character"))?;
                    let view = shared.lock().unwrap();
                    if active(&view) && unsafe { qd_clipboard_write(text.as_ptr()) } < 0 { return Err(error()); }
                }
            }
            6 => {
                if !shared.lock().unwrap().remote_audio {
                    return Ok(());
                }
                let mut selected = 0;
                let name = owned_string(unsafe { qd_audio_choose(self.0.as_ptr(), &mut selected) });
                if selected < 0 {
                    return Err(error());
                }
                if selected > 0 && active(&shared.lock().unwrap()) {
                    output.send_replace(name.and_then(|name| CString::new(name).ok()));
                }
            }
            7 => {
                let view = shared.lock().unwrap();
                let mut mic = view.microphone.lock().unwrap();
                if active(&view) && mic.status != MicStatus::Unavailable {
                    mic.action = Some((
                        mic.id,
                        if mic.status.in_use() {
                            MicAction::Stop
                        } else {
                            MicAction::Request
                        },
                    ));
                }
            }
            8 => {
                let view = shared.lock().unwrap();
                let mut mic = view.microphone.lock().unwrap();
                if active(&view) && matches!(mic.status, MicStatus::Live | MicStatus::Muted) {
                    mic.action = Some((mic.id, MicAction::ToggleMute));
                }
            }
            _ => {}
        }
        Ok(())
    }
}

impl Drop for Window {
    fn drop(&mut self) {
        unsafe { qd_window_free(self.0.as_ptr()) }
    }
}

fn c_string(text: *const c_char) -> Option<String> {
    (!text.is_null()).then(|| {
        unsafe { CStr::from_ptr(text) }
            .to_string_lossy()
            .into_owned()
    })
}

fn owned_string(text: *mut c_char) -> Option<String> {
    let value = c_string(text);
    unsafe { qd_string_free(text) };
    value
}

fn clean(text: &str, limit: usize) -> String {
    text.chars()
        .filter(|ch| !ch.is_control())
        .take(limit)
        .collect()
}

#[cfg(test)]
mod tests;
