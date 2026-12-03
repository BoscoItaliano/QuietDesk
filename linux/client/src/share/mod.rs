mod native;
mod platform;

use crate::Result;
use native::*;
use platform::{Platform, Screen};
use quietdesk_core::{
    PairingKey,
    host::{self, HostCommand, HostEvent, HostOptions},
    messages::{DesktopWait, StreamSettings},
    peer, tls,
};
use std::{
    ffi::{CString, c_void},
    net::SocketAddr,
    ptr::NonNull,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::Duration,
};
use tokio::{
    net::TcpListener,
    sync::{mpsc, watch},
    time,
};

const TICK: Duration = Duration::from_millis(25);
const CHECK_SESSION: Duration = Duration::from_millis(100);

struct Login(NonNull<c_void>);

impl Login {
    fn open() -> Result<Self> {
        NonNull::new(unsafe { qd_login_open() })
            .map(Self)
            .ok_or_else(|| {
                "Sharing requires an unlocked, active local X11 login with a verified display"
                    .into()
            })
    }

    fn status(&self) -> Option<DesktopWait> {
        match unsafe { qd_login_status(self.0.as_ptr()) } {
            0 => None,
            1 => Some(DesktopWait::SignedOut),
            2 => Some(DesktopWait::SessionChanged),
            3 => Some(DesktopWait::Locked),
            _ => Some(DesktopWait::Unavailable),
        }
    }
}

impl Drop for Login {
    fn drop(&mut self) {
        unsafe { qd_login_free(self.0.as_ptr()) }
    }
}

struct Panel(NonNull<c_void>);

impl Panel {
    fn open() -> Result<Self> {
        NonNull::new(unsafe { qd_panel_open() })
            .map(Self)
            .ok_or_else(|| "Could not open the local X11 sharing panel".into())
    }

    fn poll(&self) -> i32 {
        unsafe { qd_panel_poll(self.0.as_ptr()) }
    }

    fn show(&self, state: i32, details: &str, can_control: bool) {
        let details = CString::new(details).expect("locally generated sharing panel text");
        unsafe {
            qd_panel_state(
                self.0.as_ptr(),
                state,
                details.as_ptr(),
                i32::from(can_control),
            )
        }
    }
}

impl Drop for Panel {
    fn drop(&mut self) {
        unsafe { qd_panel_free(self.0.as_ptr()) }
    }
}

async fn action(panel: &Panel, status: &impl Fn() -> Option<DesktopWait>) -> Result<i32> {
    let mut session_check = time::Instant::now();
    loop {
        if time::Instant::now() >= session_check {
            if status().is_some() {
                return Err("The current X11 login is no longer available".into());
            }
            session_check = time::Instant::now() + CHECK_SESSION;
        }
        let action = panel.poll();
        if action != 0 {
            return Ok(action);
        }
        time::sleep(TICK).await;
    }
}

pub fn run(bind: Option<&str>) -> Result<()> {
    let address: SocketAddr = bind.unwrap_or("0.0.0.0:9999").parse()?;
    let login = Login::open()?;
    let screen = Screen::open()?;
    screen.size()?;
    let panel = Panel::open()?;
    tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()?
        .block_on(share(address, &panel, screen, || login.status()))
}

async fn authenticated_connection(
    listener: TcpListener,
    key: PairingKey,
) -> Result<(tls::SecureStream, SocketAddr)> {
    let acceptor = tls::Acceptor::new(&key)?;
    loop {
        let (tcp, address) = listener.accept().await?;
        if let Ok(stream) = acceptor.accept(tcp).await {
            return Ok((stream, address));
        }
    }
}

async fn share(
    address: SocketAddr,
    panel: &Panel,
    screen: Screen,
    status: impl Fn() -> Option<DesktopWait>,
) -> Result<()> {
    if action(panel, &status).await? != 1 || status().is_some() {
        return Ok(());
    }
    let key = PairingKey::generate()?;
    let listener = TcpListener::bind(address).await?;
    panel.show(
        1,
        &format!(
            "Port {}\nOne-time pairing code\n{}",
            listener.local_addr()?.port(),
            key.code()
        ),
        false,
    );
    let (stream, viewer) = tokio::select! {
        biased;
        action = action(panel, &status) => { action?; return Ok(()); }
        result = time::timeout(Duration::from_secs(300), authenticated_connection(listener, key)) =>
            result.map_err(|_| "The pairing code expired")??,
    };

    let can_control = screen.supports_control();
    panel.show(
        2,
        &format!(
            "Paired viewer at {} requests to see this desktop.",
            viewer.ip()
        ),
        can_control,
    );
    let decision = time::timeout(Duration::from_secs(60), action(panel, &status))
        .await
        .map_err(|_| "The approval request expired")??;
    let allow_control = match decision {
        2 => false,
        3 if can_control => true,
        _ => return Ok(()),
    };
    if status().is_some() {
        return Err("The current X11 login is no longer available".into());
    }

    let monitor_screen = Screen::open()?;
    let mut size = monitor_screen.size()?;
    let (peer, incoming) = peer::spawn(stream, peer::PeerConfig::default());
    let retiring_peer = peer.clone();
    let (commands, command_queue) = mpsc::unbounded_channel();
    let (desktop, desktop_status) = watch::channel(None);
    let input_allowed = Arc::new(AtomicBool::new(allow_control));
    let mut platform = Platform::new(screen, desktop_status, input_allowed.clone());
    let options = HostOptions {
        name: "QuietDesk X11".into(),
        device_id: None,
        allow_control,
        clipboard: false,
        preferred: StreamSettings::new(1280, 15, 3),
        limit: StreamSettings::new(1920, 30, 8),
        modifiers: Default::default(),
        preferred_display: None,
    };
    let detail = format!(
        "Viewer at {}. Closing or minimizing this panel stops sharing.",
        viewer.ip()
    );
    panel.show(if allow_control { 4 } else { 3 }, &detail, false);
    let monitor = async {
        let mut next_check = time::Instant::now();
        loop {
            match panel.poll() {
                4 => {
                    input_allowed.store(false, Ordering::Release);
                    let _ = commands.send(HostCommand::AllowControl(false));
                }
                5 => {
                    input_allowed.store(false, Ordering::Release);
                    let _ = commands.send(HostCommand::End);
                    break;
                }
                _ => {}
            }
            if time::Instant::now() >= next_check {
                let mut wait = status();
                if wait.is_none() {
                    match monitor_screen.size() {
                        Ok(current) if current != size => {
                            size = current;
                            let _ = commands.send(HostCommand::RefreshDisplays);
                        }
                        Ok(_) => {}
                        Err(_) => wait = Some(DesktopWait::Unavailable),
                    }
                }
                if wait.is_some() {
                    input_allowed.store(false, Ordering::Release);
                    let _ = desktop.send(wait);
                    break;
                }
                next_check = time::Instant::now() + CHECK_SESSION;
            }
            time::sleep(TICK).await;
        }
        std::future::pending::<()>().await;
    };
    let reason = tokio::select! {
        reason = host::run(peer, incoming, &mut platform, options, command_queue, |event| {
            if event == HostEvent::ControlPermission(false) { panel.show(3, &detail, false); }
        }) => reason,
        () = monitor => unreachable!("monitor remains alive while the host cleans up"),
    };
    // This short-lived runtime must give the shared peer time to send its termination notice.
    if time::timeout(Duration::from_millis(250), retiring_peer.finished())
        .await
        .is_err()
    {
        retiring_peer.abort();
    }
    if panel.poll() != 5 && status().is_none() {
        panel.show(
            5,
            "The connection ended. Open a new panel to start sharing again.",
            false,
        );
        let _ = action(panel, &status).await;
    }
    eprintln!("QuietDesk sharing ended: {reason}");
    Ok(())
}
