use super::Window;
use quietdesk_assist_sdk::State;
use std::io::{self, Read, Write};
use std::sync::mpsc::{Receiver, SyncSender, TryRecvError, channel, sync_channel};
use windows::Win32::Foundation::{HANDLE_FLAG_INHERIT, HANDLE_FLAGS, SetHandleInformation};
use windows::Win32::Storage::FileSystem::{FILE_TYPE_PIPE, GetFileType};
use windows::Win32::System::Console::{GetStdHandle, STD_INPUT_HANDLE, STD_OUTPUT_HANDLE};
use windows::Win32::UI::WindowsAndMessaging::SetForegroundWindow;

#[derive(Clone, Copy)]
enum Command {
    Present,
    Status,
    End,
}

pub(super) struct HostSdk {
    commands: Receiver<Command>,
    replies: SyncSender<(State, bool)>,
    writer_done: Receiver<()>,
    ending: bool,
    end_reply_sent: bool,
}

impl HostSdk {
    pub(super) fn connect() -> Option<Self> {
        for standard in [STD_INPUT_HANDLE, STD_OUTPUT_HANDLE] {
            unsafe {
                let handle = GetStdHandle(standard).ok()?;
                if GetFileType(handle) != FILE_TYPE_PIPE {
                    return None;
                }
                // The guest kernel and any other descendants must not retain these handles.
                SetHandleInformation(handle, HANDLE_FLAG_INHERIT.0, HANDLE_FLAGS(0)).ok()?;
            }
        }

        let (input, commands) = sync_channel(1);
        let (replies, output) = sync_channel::<(State, bool)>(1);
        let (done, writer_done) = channel();
        std::thread::Builder::new()
            .name("assist-sdk-input".into())
            .spawn(move || {
                let stdin = io::stdin();
                let mut stdin = stdin.lock();
                let mut byte = [0];
                while stdin.read_exact(&mut byte).is_ok() {
                    let command = match byte[0] {
                        b'P' => Command::Present,
                        b'S' => Command::Status,
                        b'E' => Command::End,
                        _ => break,
                    };
                    if input.try_send(command).is_err() {
                        break;
                    }
                }
            })
            .ok()?;
        std::thread::Builder::new()
            .name("assist-sdk-output".into())
            .spawn(move || {
                let stdout = io::stdout();
                let mut stdout = stdout.lock();
                for (state, end) in output {
                    if serde_json::to_writer(&mut stdout, &state).is_err() || stdout.write_all(b"\n").is_err() || stdout.flush().is_err() {
                        break;
                    }
                    if end {
                        break;
                    }
                }
                let _ = done.send(());
            })
            .ok()?;

        Some(Self { commands, replies, writer_done, ending: false, end_reply_sent: false })
    }

    pub(super) fn is_ending(&self) -> bool {
        self.ending
    }

    /// Returns false when the caller should use the native window close path.
    pub(super) fn poll(&mut self, state: &mut Window) -> bool {
        if !matches!(self.writer_done.try_recv(), Err(TryRecvError::Empty)) {
            return false;
        }
        if self.ending {
            if state.session.is_none() && !self.end_reply_sent {
                self.end_reply_sent = true;
                return self.replies.try_send((State::Ended, true)).is_ok();
            }
            return true;
        }
        match self.commands.try_recv() {
            Ok(Command::End) => {
                self.ending = true;
                state.stop();
                true
            }
            Ok(command) => {
                if matches!(command, Command::Present) && !state.exit_requested {
                    state.show();
                    unsafe {
                        let _ = SetForegroundWindow(state.window);
                    }
                }
                self.replies.try_send((state.sdk_state, false)).is_ok()
            }
            Err(TryRecvError::Empty) => true,
            Err(TryRecvError::Disconnected) => false,
        }
    }
}
