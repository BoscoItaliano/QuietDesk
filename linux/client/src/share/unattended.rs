//! Unattended X11 sharing: a system service that follows the screen of the first seat, from the
//! login screen into a user's desktop, and admits whoever holds the stored pairing code.

use super::{
    native::*,
    platform::{Platform, Screen, Source},
};
use crate::Result;
use quietdesk_core::{
    PairingKey,
    host::{self, HostCommand, HostOptions},
    messages::{DesktopWait, StreamSettings},
    peer, tls,
};
use std::{
    collections::HashMap,
    ffi::{CStr, CString, c_char},
    fs,
    io::Write,
    net::SocketAddr,
    os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt},
    path::{Path, PathBuf},
    process::Command,
    sync::{Arc, atomic::AtomicBool},
    time::Duration,
};
use tokio::{
    net::TcpListener,
    sync::{mpsc, watch},
    time,
};

const SERVICE: &str = "quietdesk-unattended.service";
const DEFAULT_BIND: &str = "0.0.0.0:9999";
const GDM_CONFIGURATION: &str = "/etc/gdm3/custom.conf";
const PINNED_DISPLAY: &str = "QUIETDESK_UNATTENDED_DISPLAY";
const CHECK_SEAT: Duration = Duration::from_millis(250);
const SEAT_TIMEOUT: Duration = Duration::from_secs(10);
const STARTUP_CHECK: Duration = Duration::from_secs(1);

pub const USAGE: &str = "\
  sudo quietdesk unattended enable [--x11] [IP:PORT]
  sudo quietdesk unattended status
  sudo quietdesk unattended disable

Unattended sharing starts at boot, follows the login screen and the signed-in X11 desktop,
and lets anyone holding its pairing code view and control this computer without approval.";

fn directory() -> PathBuf {
    std::env::var_os("QUIETDESK_UNATTENDED_DIR")
        .map_or_else(|| "/var/lib/quietdesk/unattended".into(), PathBuf::from)
}

fn stored_key(directory: &Path) -> Result<PairingKey> {
    let code = fs::read_to_string(directory.join("key"))
        .map_err(|_| "无人值守尚未开启。请运行 sudo quietdesk unattended enable。")?;
    Ok(PairingKey::parse(code.trim())?)
}

fn stored_bind(directory: &Path) -> Result<SocketAddr> {
    let bind = fs::read_to_string(directory.join("bind")).unwrap_or_else(|_| DEFAULT_BIND.into());
    Ok(bind.trim().parse()?)
}

/// A display number such as `:0`, without the screen suffix.
fn display_name(value: &str) -> Option<&str> {
    let digits = value.strip_prefix(':')?;
    let (number, screen) = digits.split_once('.').unwrap_or((digits, "0"));
    let numeric = |text: &str| !text.is_empty() && text.bytes().all(|byte| byte.is_ascii_digit());
    (numeric(number) && numeric(screen)).then(|| &value[..=number.len()])
}

#[derive(Clone, Debug, Default, PartialEq)]
struct Process {
    /// Belongs to the login session shown on the seat.
    in_session: bool,
    /// Runs as the user of that session.
    owned: bool,
    display: Option<String>,
    authority: Option<String>,
    /// The cookie file of an X server, with the display its command line names.
    server: Option<(Option<String>, String)>,
}

fn process(in_session: bool, owned: bool, environment: &[u8], arguments: &[u8]) -> Process {
    let variable = |name: &str| {
        environment
            .split(|byte| *byte == 0)
            .filter_map(|entry| std::str::from_utf8(entry).ok())
            .find_map(|entry| entry.strip_prefix(name)?.strip_prefix('='))
            .filter(|value| !value.is_empty())
    };
    let arguments: Vec<&str> = arguments
        .split(|byte| *byte == 0)
        .filter_map(|argument| std::str::from_utf8(argument).ok())
        .collect();
    let program = arguments
        .first()
        .map_or("", |path| path.rsplit('/').next().unwrap_or(""));
    let server = matches!(program, "Xorg" | "X" | "Xorg.bin" | "Xorg.wrap")
        .then(|| {
            let cookie = arguments
                .iter()
                .position(|argument| *argument == "-auth")
                .and_then(|index| arguments.get(index + 1))?;
            let display = arguments
                .iter()
                .skip(1)
                .find_map(|argument| display_name(argument));
            Some((display.map(str::to_owned), (*cookie).to_owned()))
        })
        .flatten();
    Process {
        in_session,
        owned,
        display: variable("DISPLAY")
            .and_then(display_name)
            .map(str::to_owned),
        authority: variable("XAUTHORITY").map(str::to_owned),
        server,
    }
}

/// The display of a session and the cookie file that opens it. logind does not always record
/// the display, so the session's own processes are the fallback.
fn locate(registered: Option<&str>, processes: &[Process]) -> Option<(String, Option<String>)> {
    let display = registered
        .and_then(display_name)
        .map(str::to_owned)
        .or_else(|| {
            let most_common = |belongs: fn(&Process) -> bool| {
                let mut counts = HashMap::<&str, usize>::new();
                for process in processes.iter().filter(|process| belongs(process)) {
                    if let Some(display) = &process.display {
                        *counts.entry(display).or_default() += 1;
                    }
                }
                counts
                    .into_iter()
                    .max_by_key(|(display, count)| (*count, std::cmp::Reverse(*display)))
                    .map(|(display, _)| display.to_owned())
            };
            most_common(|process| process.in_session)
                .or_else(|| most_common(|process| process.owned))
        })?;
    // The server's own cookie file is authoritative; a client's XAUTHORITY is the fallback.
    let server = processes.iter().find_map(|process| {
        let (named, cookie) = process.server.as_ref()?;
        (named.as_deref() == Some(&display) || (named.is_none() && process.in_session))
            .then(|| cookie.clone())
    });
    let client = |belongs: fn(&Process) -> bool| {
        processes
            .iter()
            .filter(|process| belongs(process) && process.display.as_deref() == Some(&display))
            .find_map(|process| process.authority.clone())
    };
    let authority = server
        .or_else(|| client(|process| process.in_session))
        .or_else(|| client(|process| process.owned));
    Some((display, authority))
}

#[derive(Debug, PartialEq)]
enum Seat {
    X11 {
        session: String,
        uid: u32,
        registered: Option<String>,
    },
    Empty,
    NotX11,
}

fn seat() -> Seat {
    if std::env::var_os(PINNED_DISPLAY).is_some() {
        return Seat::X11 {
            session: String::new(),
            uid: 0,
            registered: None,
        };
    }
    let mut session = [0 as c_char; 128];
    let mut display = [0 as c_char; 64];
    let mut uid = 0;
    let state = unsafe {
        qd_seat_session(
            session.as_mut_ptr(),
            session.len(),
            display.as_mut_ptr(),
            display.len(),
            &mut uid,
        )
    };
    let text = |buffer: &[c_char]| {
        unsafe { CStr::from_ptr(buffer.as_ptr()) }
            .to_string_lossy()
            .into_owned()
    };
    match state {
        0 => Seat::X11 {
            session: text(&session),
            uid,
            registered: Some(text(&display)).filter(|display| !display.is_empty()),
        },
        2 => Seat::NotX11,
        _ => Seat::Empty,
    }
}

fn processes(session: &str, uid: u32) -> Vec<Process> {
    let session = CString::new(session).unwrap_or_default();
    let Ok(entries) = fs::read_dir("/proc") else {
        return Vec::new();
    };
    entries
        .flatten()
        .filter_map(|entry| {
            let pid: i32 = entry.file_name().to_str()?.parse().ok()?;
            let path = entry.path();
            let owned = entry.metadata().ok()?.uid() == uid;
            let in_session = unsafe { qd_pid_in_session(pid, session.as_ptr()) } != 0;
            let trusted = owned || in_session || entry.metadata().ok()?.uid() == 0;
            // Any user can name a process Xorg, so only root's and the session's own count.
            let arguments = if trusted {
                fs::read(path.join("cmdline")).unwrap_or_default()
            } else {
                Vec::new()
            };
            let environment = if owned || in_session {
                fs::read(path.join("environ")).unwrap_or_default()
            } else {
                Vec::new()
            };
            let process = process(in_session, owned, &environment, &arguments);
            (process.display.is_some() || process.server.is_some()).then_some(process)
        })
        .collect()
}

/// Points new screen connections at the display on the seat and returns its session.
fn aim() -> std::result::Result<String, &'static str> {
    let (session, target) = match seat() {
        Seat::Empty => return Err("当前没有图形登录界面或桌面"),
        Seat::NotX11 => {
            return Err(
                "当前屏幕是 Wayland 会话。无人值守仅支持 X11，请运行 sudo quietdesk unattended enable --x11 后重启",
            );
        }
        Seat::X11 {
            session,
            uid,
            registered,
        } => {
            let target = match std::env::var(PINNED_DISPLAY) {
                Ok(pinned) => display_name(&pinned)
                    .map(|display| (display.to_owned(), std::env::var("XAUTHORITY").ok())),
                Err(_) => locate(registered.as_deref(), &processes(&session, uid)),
            };
            (session, target)
        }
    };
    let (display, authority) = target.ok_or("无法确定当前 X11 显示")?;
    let display = CString::new(display).map_err(|_| "无法确定当前 X11 显示")?;
    let authority =
        CString::new(authority.unwrap_or_default()).map_err(|_| "无法确定当前 X11 显示")?;
    unsafe { qd_screen_target(display.as_ptr(), authority.as_ptr()) };
    Ok(session)
}

fn shown_session() -> Option<String> {
    match seat() {
        Seat::X11 { session, .. } => Some(session),
        _ => None,
    }
}

async fn session(stream: tls::SecureStream, viewer: SocketAddr) -> Result<()> {
    // A login in progress briefly leaves the seat without a usable display.
    let deadline = time::Instant::now() + SEAT_TIMEOUT;
    let (shown, screen) = loop {
        match aim().and_then(|shown| {
            Screen::open()
                .map(|screen| (shown, screen))
                .map_err(|_| "无法连接当前 X11 显示")
        }) {
            Ok(ready) => break ready,
            Err(error) if time::Instant::now() >= deadline => return Err(error.into()),
            Err(_) => time::sleep(CHECK_SEAT).await,
        }
    };
    let allow_control = screen.supports_control();
    let source = Source::X11(screen);
    let monitor_source = Source::X11(Screen::open()?);
    let mut size = monitor_source.size()?;
    let (peer, incoming) = peer::spawn(stream, peer::PeerConfig::default());
    let retiring_peer = peer.clone();
    let (commands, command_queue) = mpsc::unbounded_channel();
    let (desktop, desktop_status) = watch::channel(None);
    let mut platform = Platform::new(
        source,
        desktop_status,
        Arc::new(AtomicBool::new(allow_control)),
    );
    platform.clipboard = false;
    let name = fs::read_to_string("/proc/sys/kernel/hostname")
        .ok()
        .map(|name| name.trim().to_owned())
        .filter(|name| !name.is_empty())
        .unwrap_or_else(|| "QuietDesk X11".into());
    let options = HostOptions {
        name,
        device_id: None,
        allow_control,
        clipboard: false,
        preferred: StreamSettings::new(1280, 15, 3),
        limit: StreamSettings::new(1920, 30, 8),
        modifiers: Default::default(),
        preferred_display: None,
    };
    eprintln!("QuietDesk 无人值守：{} 已连接", viewer.ip());
    let monitor = async {
        loop {
            time::sleep(CHECK_SEAT).await;
            // A login or logout moves the seat to another session, often on another display.
            let wait = if shown_session().as_ref() != Some(&shown) {
                // No ending notice: viewers treat one as final, and this one should reconnect.
                return;
            } else {
                match monitor_source.size() {
                    Ok(current) if current != size => {
                        size = current;
                        let _ = commands.send(HostCommand::RefreshDisplays);
                        None
                    }
                    Ok(_) => None,
                    Err(_) => Some(DesktopWait::Unavailable),
                }
            };
            if wait.is_some() {
                let _ = desktop.send(wait);
                break;
            }
        }
        std::future::pending::<()>().await;
    };
    let reason = tokio::select! {
        biased;
        () = monitor => {
            retiring_peer.abort();
            DesktopWait::SessionChanged.message().into()
        }
        reason = host::run(peer, incoming, &mut platform, options, command_queue, |_| {}) => reason.to_string(),
    };
    drop(platform);
    if time::timeout(Duration::from_millis(250), retiring_peer.finished())
        .await
        .is_err()
    {
        retiring_peer.abort();
    }
    eprintln!("QuietDesk 无人值守：{} 的会话已结束：{reason}", viewer.ip());
    Ok(())
}

fn serve() -> Result<()> {
    let directory = directory();
    let key = stored_key(&directory)?;
    let address = stored_bind(&directory)?;
    tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?
        .block_on(async {
            let listener = TcpListener::bind(address).await?;
            let acceptor = Arc::new(tls::Acceptor::new(&key)?);
            eprintln!("QuietDesk 无人值守：正在监听 {}", listener.local_addr()?);
            loop {
                let (stream, viewer) = super::authenticated_connection(&listener, &acceptor).await?;
                tokio::select! {
                    biased;
                    result = session(stream, viewer) => {
                        if let Err(error) = result {
                            eprintln!("QuietDesk 无人值守：{error}");
                        }
                    }
                    () = super::refuse_connections(&listener) => unreachable!("refusing connections never completes"),
                }
            }
        })
}

fn require_root() -> Result<()> {
    if fs::metadata("/proc/self")?.uid() != 0 {
        return Err("此命令需要 root 权限，请使用 sudo 运行。".into());
    }
    Ok(())
}

fn systemctl(arguments: &[&str]) -> Result<bool> {
    Ok(Command::new("systemctl")
        .args(arguments)
        .status()
        .map_err(|error| format!("无法运行 systemctl：{error}"))?
        .success())
}

/// GDM's configuration with its login screen and sessions moved to X11, or `None` if it already is.
fn gdm_on_x11(configuration: &str) -> Option<String> {
    const SETTING: &str = "WaylandEnable=false";
    let active = |line: &str| line.trim_start().starts_with("WaylandEnable");
    let commented = |line: &str| {
        line.trim_start()
            .strip_prefix('#')
            .is_some_and(|rest| rest.trim_start().starts_with("WaylandEnable"))
    };
    let mut lines: Vec<&str> = configuration.lines().collect();
    if lines.iter().any(|line| active(line)) {
        // GDM reads the last assignment, so every active one is set.
        if lines
            .iter()
            .all(|line| !active(line) || line.trim() == SETTING)
        {
            return None;
        }
        for line in lines.iter_mut().filter(|line| active(line)) {
            *line = SETTING;
        }
    } else if let Some(index) = lines.iter().position(|line| commented(line)) {
        lines[index] = SETTING;
    } else if let Some(index) = lines.iter().position(|line| line.trim() == "[daemon]") {
        lines.insert(index + 1, SETTING);
    } else {
        lines.extend(["[daemon]", SETTING]);
    }
    Some(lines.join("\n") + "\n")
}

fn enable(arguments: &[&str]) -> Result<()> {
    let (x11, arguments) = match arguments {
        ["--x11", rest @ ..] => (true, rest),
        _ => (false, arguments),
    };
    let bind: Option<SocketAddr> = match arguments {
        [] => None,
        [bind] => Some(bind.parse()?),
        _ => return Err("无效的无人值守命令。请参阅 quietdesk --help。".into()),
    };
    require_root()?;
    let directory = directory();
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(&directory)?;
    if stored_key(&directory).is_err() {
        let _ = fs::remove_file(directory.join("key"));
        let mut file = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(directory.join("key"))?;
        writeln!(file, "{}", PairingKey::generate()?.code())?;
    }
    if let Some(bind) = bind {
        fs::write(directory.join("bind"), format!("{bind}\n"))?;
    }
    let mut restart_needed = false;
    if x11 {
        match fs::read_to_string(GDM_CONFIGURATION) {
            Ok(configuration) => {
                if let Some(updated) = gdm_on_x11(&configuration) {
                    fs::write(GDM_CONFIGURATION, updated)?;
                    restart_needed = true;
                }
            }
            Err(_) => {
                eprintln!("未找到 {GDM_CONFIGURATION}。请在所用的显示管理器中选择 X11 会话。")
            }
        }
    }
    if !systemctl(&["enable", SERVICE])? || !systemctl(&["restart", SERVICE])? {
        return Err(format!("无法启动 {SERVICE}").into());
    }
    // systemd reports the start before the service has bound its port.
    std::thread::sleep(STARTUP_CHECK);
    if !systemctl(&["--quiet", "is-active", SERVICE])? {
        return Err(format!(
            "{SERVICE} 启动后退出，监听地址可能已被占用。请查看 journalctl -u {SERVICE}。"
        )
        .into());
    }
    println!("无人值守已开启，开机后自动运行。");
    report(&directory)?;
    if restart_needed {
        println!("已将 GDM 切换到 X11，重启后生效。");
    } else if seat() == Seat::NotX11 {
        println!(
            "当前屏幕是 Wayland 会话，无法无人值守共享。请运行 sudo quietdesk unattended enable --x11 后重启。"
        );
    }
    Ok(())
}

fn report(directory: &Path) -> Result<()> {
    println!("监听地址 {}", stored_bind(directory)?);
    println!("配对码 {}", stored_key(directory)?.code());
    println!("持有配对码即可查看并控制本机，请妥善保管。");
    Ok(())
}

pub fn run(arguments: &[&str]) -> Result<()> {
    match arguments {
        ["run"] => serve(),
        ["enable", rest @ ..] => enable(rest),
        ["status"] => {
            require_root()?;
            let active = systemctl(&["--quiet", "is-active", SERVICE])?;
            println!(
                "{}",
                if active {
                    "无人值守正在运行"
                } else {
                    "无人值守未运行"
                }
            );
            report(&directory())?;
            match seat() {
                Seat::X11 { .. } => println!("当前屏幕可共享（X11）"),
                Seat::NotX11 => println!("当前屏幕是 Wayland 会话，无法共享"),
                Seat::Empty => println!("当前没有图形登录界面或桌面"),
            }
            Ok(())
        }
        ["disable"] => {
            require_root()?;
            systemctl(&["disable", "--now", SERVICE])?;
            if let Err(error) = fs::remove_file(directory().join("key"))
                && error.kind() != std::io::ErrorKind::NotFound
            {
                return Err(format!("无人值守已停止，但未能作废配对码：{error}").into());
            }
            println!("无人值守已关闭，原配对码已作废。");
            Ok(())
        }
        _ => Err("无效的无人值守命令。请参阅 quietdesk --help。".into()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn client(in_session: bool, owned: bool, display: &str, authority: &str) -> Process {
        let environment = format!("HOME=/x\0DISPLAY={display}\0XAUTHORITY={authority}\0");
        process(in_session, owned, environment.as_bytes(), b"gnome-shell\0")
    }

    #[test]
    fn display_names_drop_the_screen_and_reject_remote_displays() {
        assert_eq!(display_name(":0"), Some(":0"));
        assert_eq!(display_name(":12.0"), Some(":12"));
        for invalid in ["", ":", "host:0", ":0.", ":a", "unix:0"] {
            assert_eq!(display_name(invalid), None, "{invalid}");
        }
    }

    #[test]
    fn a_gdm_session_without_a_registered_display_is_found_through_its_processes() {
        let server = process(
            true,
            true,
            b"",
            b"/usr/lib/xorg/Xorg\0vt2\0-displayfd\x003\0-auth\0/run/user/1000/gdm/Xauthority\0-nolisten\0tcp\0",
        );
        assert_eq!(
            server.server,
            Some((None, "/run/user/1000/gdm/Xauthority".into()))
        );
        let other_login = client(false, true, ":7", "/home/u/.Xauthority-other");
        let processes = [
            other_login,
            server,
            client(true, true, ":1", "/tmp/client"),
            client(false, true, ":1", "/tmp/late"),
        ];
        assert_eq!(
            locate(None, &processes),
            Some((":1".into(), Some("/run/user/1000/gdm/Xauthority".into())))
        );
    }

    #[test]
    fn a_lightdm_server_outside_the_session_is_matched_by_its_display() {
        let server = process(
            false,
            false,
            b"",
            b"/usr/lib/xorg/Xorg\0-core\0:0\0-seat\0seat0\0-auth\0/var/run/lightdm/root/:0\0vt7\0",
        );
        let elsewhere = process(
            false,
            false,
            b"",
            b"/usr/lib/xorg/Xorg\0:5\0-auth\0/elsewhere\0",
        );
        let processes = [
            elsewhere,
            server,
            client(false, true, ":0", "/var/lib/lightdm/.Xauthority"),
        ];
        assert_eq!(
            locate(Some(":0"), &processes),
            Some((":0".into(), Some("/var/run/lightdm/root/:0".into())))
        );
    }

    #[test]
    fn a_client_cookie_is_used_only_for_the_shown_display() {
        let processes = [
            client(false, true, ":3", "/wrong"),
            client(false, true, ":0", "/right"),
        ];
        assert_eq!(
            locate(Some(":0.0"), &processes),
            Some((":0".into(), Some("/right".into())))
        );
        assert_eq!(locate(Some(":9"), &processes), Some((":9".into(), None)));
        assert_eq!(locate(None, &[]), None);
    }

    #[test]
    fn gdm_is_moved_to_x11_once() {
        let stock = "[daemon]\n# Uncomment the line below to force the login screen to use Xorg\n#WaylandEnable=false\n\n[security]\n";
        let updated = gdm_on_x11(stock).unwrap();
        assert_eq!(
            updated,
            "[daemon]\n# Uncomment the line below to force the login screen to use Xorg\nWaylandEnable=false\n\n[security]\n"
        );
        assert_eq!(gdm_on_x11(&updated), None);
        assert_eq!(
            gdm_on_x11("[daemon]\nWaylandEnable=true\n").unwrap(),
            "[daemon]\nWaylandEnable=false\n"
        );
        assert_eq!(
            gdm_on_x11("[daemon]\nAutomaticLogin=u\n").unwrap(),
            "[daemon]\nWaylandEnable=false\nAutomaticLogin=u\n"
        );
        assert_eq!(gdm_on_x11("").unwrap(), "[daemon]\nWaylandEnable=false\n");
        assert_eq!(
            gdm_on_x11("[daemon]\n#WaylandEnable=false\nWaylandEnable=true\n").unwrap(),
            "[daemon]\n#WaylandEnable=false\nWaylandEnable=false\n"
        );
    }
}
