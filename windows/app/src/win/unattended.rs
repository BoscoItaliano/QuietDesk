//! Machine-level unattended sharing: a SYSTEM process in the console session
//! that follows the input desktop across sign-in, lock, UAC and user desktops.
//! Windows credentials are never stored or typed; Windows still signs the user in.
use std::cell::RefCell;
use std::sync::atomic::{AtomicBool, Ordering};
use windows::Win32::Foundation::HANDLE;
use windows::Win32::System::StationsAndDesktops::*;

static ACTIVE: AtomicBool = AtomicBool::new(false);

/// Whether this process is the unattended host. Every other process keeps the user-desktop rules.
pub fn active() -> bool {
    ACTIVE.load(Ordering::Acquire)
}

pub(super) fn activate() {
    ACTIVE.store(true, Ordering::Release);
}

const GENERIC_ALL: DESKTOP_ACCESS_FLAGS = DESKTOP_ACCESS_FLAGS(0x1000_0000);

struct Bound(HDESK, Vec<u16>);

impl Drop for Bound {
    fn drop(&mut self) {
        let _ = unsafe { CloseDesktop(self.0) };
    }
}

thread_local! {
    static BOUND: RefCell<Option<Bound>> = const { RefCell::new(None) };
}

pub(super) fn desktop_name(desktop: HDESK) -> Option<Vec<u16>> {
    let mut name = [0u16; 64];
    unsafe { GetUserObjectInformationW(HANDLE(desktop.0), UOI_NAME, Some(name.as_mut_ptr().cast()), size_of_val(&name) as u32, None) }.ok()?;
    Some(name.into_iter().take_while(|unit| *unit != 0).collect())
}

/// Attaches the calling thread to the desktop that currently receives input.
/// Capture and input calls act on the thread's desktop, and the sign-in and
/// user desktops are different objects. Threads that own windows cannot move.
pub(super) fn follow_input_desktop() -> bool {
    if !active() {
        return true;
    }
    let Ok(desktop) = (unsafe { OpenInputDesktop(DESKTOP_CONTROL_FLAGS(0), false, GENERIC_ALL) }) else { return false };
    let next = Bound(desktop, desktop_name(desktop).unwrap_or_default());
    BOUND.with_borrow_mut(|bound| {
        if bound.as_ref().is_some_and(|current| !next.1.is_empty() && current.1 == next.1) {
            return true;
        }
        if unsafe { SetThreadDesktop(next.0) }.is_err() {
            return false;
        }
        // The previous handle is closed only after the thread has left it.
        *bound = Some(next);
        true
    })
}

/// Ctrl and Alt as the peer currently holds them.
static CHORD: std::sync::atomic::AtomicU8 = std::sync::atomic::AtomicU8::new(0);

/// Tracks the peer's keys and returns true when `key` completed Ctrl+Alt+Del and was
/// replaced by a secure attention request. Windows does not accept that chord as injected
/// input. Ctrl+Alt+End is accepted too, because a Windows peer cannot send Ctrl+Alt+Del.
pub(super) fn secure_attention(key: quietdesk_core::keymap::PcKey, down: bool) -> bool {
    use quietdesk_core::keymap::PcKey::{Scan, Virtual};
    if !active() {
        return false;
    }
    let modifier = match key {
        Scan { code: 0x1D, .. } | Virtual(0x11 | 0xA2 | 0xA3) => 1,
        Scan { code: 0x38, .. } | Virtual(0x12 | 0xA4 | 0xA5) => 2,
        Scan { code: 0x53 | 0x4F, extended: true } | Virtual(0x2E | 0x23) => return down && CHORD.load(Ordering::Acquire) == 3 && send_secure_attention(),
        _ => return false,
    };
    if down {
        CHORD.fetch_or(modifier, Ordering::AcqRel);
    } else {
        CHORD.fetch_and(!modifier, Ordering::AcqRel);
    }
    false
}

fn send_secure_attention() -> bool {
    use windows::Win32::System::LibraryLoader::{GetProcAddress, LOAD_LIBRARY_SEARCH_SYSTEM32, LoadLibraryExW};
    use windows::core::{s, w};
    // sas.dll is absent from some Windows editions.
    let Ok(library) = (unsafe { LoadLibraryExW(w!("sas.dll"), None, LOAD_LIBRARY_SEARCH_SYSTEM32) }) else { return false };
    let Some(send) = (unsafe { GetProcAddress(library, s!("SendSAS")) }) else { return false };
    let send: unsafe extern "system" fn(i32) = unsafe { std::mem::transmute(send) };
    // FALSE: the caller is a LocalSystem process, not an application of the signed-in user.
    unsafe { send(0) };
    true
}

static MACHINE_PROFILE: AtomicBool = AtomicBool::new(false);
pub(super) const HOST: &str = "--unattended-host";

/// Whether settings and account state live in the machine directory instead of a user profile.
pub(super) fn machine_profile() -> bool {
    MACHINE_PROFILE.load(Ordering::Acquire)
}

pub(super) use crate::managed::unattended_state_directory as state_directory;

/// Points this process at the machine profile. Call before any other thread starts.
pub(super) fn enter_machine_profile() -> std::io::Result<()> {
    let root = state_directory().ok_or_else(|| std::io::Error::other("找不到受管安装目录"))?;
    for (variable, name) in [("APPDATA", "Roaming"), ("LOCALAPPDATA", "Local")] {
        let directory = root.join(name);
        std::fs::create_dir_all(&directory)?;
        // SAFETY: both entry points call this first, while the process has one thread.
        unsafe { std::env::set_var(variable, directory) };
    }
    MACHINE_PROFILE.store(true, Ordering::Release);
    Ok(())
}

fn is_local_system() -> bool {
    use windows::Win32::Foundation::CloseHandle;
    use windows::Win32::Security::{GetTokenInformation, IsWellKnownSid, TOKEN_QUERY, TOKEN_USER, TokenUser, WinLocalSystemSid};
    use windows::Win32::System::Threading::{GetCurrentProcess, OpenProcessToken};
    let mut token = HANDLE::default();
    if unsafe { OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token) }.is_err() {
        return false;
    }
    let mut buffer = [0u64; 32];
    let mut returned = 0;
    let read = unsafe { GetTokenInformation(token, TokenUser, Some(buffer.as_mut_ptr().cast()), size_of_val(&buffer) as u32, &mut returned) };
    let _ = unsafe { CloseHandle(token) };
    read.is_ok() && unsafe { IsWellKnownSid((*buffer.as_ptr().cast::<TOKEN_USER>()).User.Sid, WinLocalSystemSid) }.as_bool()
}

/// Runs the unattended host when the boot service started this process for it.
pub fn run_host_if_requested() -> bool {
    if std::env::args().nth(1).as_deref() != Some(HOST) {
        return false;
    }
    // Only the service's SYSTEM token and the administrator-installed copy may serve sign-in screens.
    if crate::managed::is_managed_app() && is_local_system() && enter_machine_profile().is_ok() {
        activate();
        host();
    }
    true
}

fn host() {
    use super::account::{AccountSlot, ShareState};
    use super::app::{HostActivity, HostNotice, network_runtime, serve_host_with_account};
    use super::settings::{Settings, local_device_id};
    use quietdesk_core::host::HostOptions;
    use std::sync::{Arc, Mutex};
    use std::time::Duration;

    let mut settings = Settings::load();
    let slot = AccountSlot::for_gui();
    slot.share_passwords().replace(&settings.share_passwords);
    let name = quietdesk_core::messages::device_display_name(&super::app::computer_name());
    let device = local_device_id();
    loop {
        // The account helper restores the sign-in an administrator enrolled; without one nothing is offered.
        let started = settings.account_key().is_ok_and(|mut key| {
            let started = slot.start(key, name.clone(), device).is_ok();
            key.fill(0);
            started
        });
        if started {
            let options = HostOptions {
                name: name.clone(),
                device_id: device,
                allow_control: true,
                clipboard: false,
                preferred: settings.quality_limit(),
                limit: settings.quality_limit(),
                modifiers: settings.mac_modifiers,
                preferred_display: None,
            };
            let (_commands, queue) = tokio::sync::mpsc::unbounded_channel();
            let account = slot.clone();
            let notify = move |notice: HostNotice| match notice {
                HostNotice::Listening(listener) => {
                    if let Ok(address) = listener.local_addr() {
                        account.share(ShareState { sharing: true, port: address.port(), udp: false, lan: super::ui::local_addresses() });
                    }
                }
                HostNotice::Failed(reason) | HostNotice::Interrupted(reason) => log::warn!("unattended host stopped: {reason}"),
                // Every request for a local decision is dropped, which the session reads as a refusal.
                _ => {}
            };
            // The signed-in user's own listener keeps the configured port.
            network_runtime().block_on(serve_host_with_account(
                std::net::SocketAddr::from(([0; 4], 0)),
                None,
                Arc::new(Mutex::new(options)),
                queue,
                Arc::new(HostActivity::default()),
                slot.clone(),
                None,
                None,
                notify,
            ));
            slot.share(ShareState::default());
        }
        std::thread::sleep(Duration::from_secs(5));
    }
}

pub(super) const SETUP: &str = "--unattended-setup";
const ENABLE: &str = "enable";
const DISABLE: &str = "disable";

#[derive(serde::Serialize, serde::Deserialize)]
struct Request {
    link: String,
    pin: String,
}

type Outcome = std::result::Result<(), Box<dyn std::error::Error>>;

/// Runs the administrator half of turning unattended access on or off.
pub fn run_setup_if_requested() -> bool {
    let mut arguments = std::env::args().skip(1);
    if arguments.next().as_deref() != Some(SETUP) {
        return false;
    }
    let result = if !crate::managed::is_managed_app() || !super::inject::is_process_elevated() {
        Err("需要管理员权限和受管安装".into())
    } else {
        match (arguments.next().as_deref(), arguments.next()) {
            (Some(ENABLE), Some(request)) => enable(std::path::Path::new(&request)),
            (Some(DISABLE), None) => disable(),
            _ => Err("未知操作".into()),
        }
    };
    if let Err(error) = &result {
        log::error!("unattended setup failed: {error}");
    }
    std::process::exit(i32::from(result.is_err()));
}

fn create_private_directory(path: &std::path::Path) -> Outcome {
    use windows::Win32::Foundation::{HLOCAL, LocalFree};
    use windows::Win32::Security::Authorization::{ConvertStringSecurityDescriptorToSecurityDescriptorW, SDDL_REVISION_1};
    use windows::Win32::Security::{PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES};
    use windows::Win32::Storage::FileSystem::CreateDirectoryW;
    use windows::core::{PCWSTR, w};
    let name = super::util::wide(&path.to_string_lossy());
    let mut descriptor = PSECURITY_DESCRIPTOR::default();
    unsafe {
        // Program Files is readable by every user; this directory holds the machine's account sign-in.
        ConvertStringSecurityDescriptorToSecurityDescriptorW(w!("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"), SDDL_REVISION_1, &mut descriptor, None)?;
        let attributes =
            SECURITY_ATTRIBUTES { nLength: size_of::<SECURITY_ATTRIBUTES>() as u32, lpSecurityDescriptor: descriptor.0, bInheritHandle: false.into() };
        let created = CreateDirectoryW(PCWSTR(name.as_ptr()), Some(&attributes));
        let _ = LocalFree(Some(HLOCAL(descriptor.0)));
        Ok(created?)
    }
}

fn enable(request: &std::path::Path) -> Outcome {
    use super::account::AccountSlot;
    use quietdesk_core::account::AccountBridge;
    use std::time::{Duration, Instant};

    let bytes = std::fs::read(request);
    let _ = std::fs::remove_file(request);
    let Request { link, pin } = serde_json::from_slice(&bytes?)?;
    crate::managed::remove_unattended()?;
    create_private_directory(&state_directory().ok_or("找不到受管安装目录")?)?;
    let enrolled = (|| -> Outcome {
        enter_machine_profile()?;
        let mut settings = super::settings::Settings::load();
        let slot = AccountSlot::for_gui();
        let mut key = settings.account_key()?;
        let name = quietdesk_core::messages::device_display_name(&super::app::computer_name());
        let account = slot.start(key, name, super::settings::local_device_id());
        key.fill(0);
        let account = account?;
        let enrolled = (|| -> Outcome {
            account.request("account.login.link", serde_json::json!({ "link": link }))?;
            let deadline = Instant::now() + Duration::from_secs(60);
            let member = loop {
                if let Some(member) = account.snapshot().and_then(|state| state.membership()) {
                    break member;
                }
                if Instant::now() >= deadline {
                    return Err("账号登记未在预期时间内完成".into());
                }
                std::thread::sleep(Duration::from_millis(250));
            };
            // The password replaces the local confirmation nobody is present to give.
            account.request("account.settings.set", serde_json::json!({ "accountDirect": true, "confirmAccountDirect": false }))?;
            let sealed = super::share_password::seal(&pin, &super::share_password::scope(&member)).ok_or("无法保存无人值守密码")?;
            settings.share_passwords = [(super::share_password::scope(&member), sealed)].into_iter().collect();
            Ok(settings.save()?)
        })();
        if enrolled.is_err() {
            let _ = account.request("account.logout", serde_json::json!({}));
        }
        slot.stop();
        enrolled
    })();
    let installed = enrolled.and_then(|()| Ok(crate::managed::allow_secure_attention()?)).and_then(|()| super::unattended_service::install());
    if installed.is_err() {
        let _ = crate::managed::remove_unattended();
    }
    installed
}

fn disable() -> Outcome {
    use quietdesk_core::account::AccountBridge;
    // Stop the host first; only one helper may hold the machine sign-in.
    let stopped = crate::managed::pause_unattended()?;
    if state_directory().is_some_and(|state| state.is_dir()) && enter_machine_profile().is_ok() {
        let slot = super::account::AccountSlot::for_gui();
        if let Ok(mut key) = super::settings::Settings::load().account_key() {
            let name = quietdesk_core::messages::device_display_name(&super::app::computer_name());
            // Removing the device from the account is best effort; the local sign-in is deleted either way.
            if let Ok(account) = slot.start(key, name, super::settings::local_device_id()) {
                let _ = account.request("account.logout", serde_json::json!({}));
            }
            key.fill(0);
            slot.stop();
        }
    }
    std::mem::forget(stopped);
    crate::managed::remove_unattended()
}

fn run_elevated(window: windows::Win32::Foundation::HWND, parameters: &str) -> bool {
    use windows::Win32::Foundation::CloseHandle;
    use windows::Win32::System::Threading::{GetExitCodeProcess, WaitForSingleObject};
    use windows::Win32::UI::Shell::{SEE_MASK_NOCLOSEPROCESS, SHELLEXECUTEINFOW, ShellExecuteExW};
    use windows::Win32::UI::WindowsAndMessaging::SW_HIDE;
    use windows::core::{PCWSTR, w};
    let Ok(executable) = std::env::current_exe() else { return false };
    let file = super::util::wide(&executable.to_string_lossy());
    let parameters = super::util::wide(parameters);
    let mut info = SHELLEXECUTEINFOW {
        cbSize: size_of::<SHELLEXECUTEINFOW>() as u32,
        fMask: SEE_MASK_NOCLOSEPROCESS,
        hwnd: window,
        lpVerb: w!("runas"),
        lpFile: PCWSTR(file.as_ptr()),
        lpParameters: PCWSTR(parameters.as_ptr()),
        nShow: SW_HIDE.0,
        ..Default::default()
    };
    if unsafe { ShellExecuteExW(&mut info) }.is_err() || info.hProcess.is_invalid() {
        return false;
    }
    let mut code = 1;
    unsafe {
        // Enrollment, service registration and the first start are all bounded below this.
        let finished = WaitForSingleObject(info.hProcess, 150_000) == windows::Win32::Foundation::WAIT_OBJECT_0;
        let read = GetExitCodeProcess(info.hProcess, &mut code);
        let _ = CloseHandle(info.hProcess);
        finished && read.is_ok() && code == 0
    }
}

/// Asks an administrator to remove the boot service and the machine sign-in.
pub(super) fn request_disable(window: windows::Win32::Foundation::HWND) -> bool {
    run_elevated(window, &format!("{SETUP} {DISABLE}"))
}

/// Asks an administrator to enroll this computer with `link` and start the boot service.
pub(super) fn request_enable(window: windows::Win32::Foundation::HWND, link: &str, pin: &str) -> bool {
    use std::io::Write;
    let Ok(directory) = super::tailnet::helper_root() else { return false };
    let path = directory.join(format!("unattended-{}.json", uuid::Uuid::new_v4()));
    let written = serde_json::to_vec(&Request { link: link.into(), pin: pin.into() }).ok().is_some_and(|mut request| {
        let written = std::fs::create_dir_all(&directory)
            .and_then(|()| std::fs::OpenOptions::new().write(true).create_new(true).open(&path))
            .and_then(|mut file| file.write_all(&request));
        request.fill(0);
        written.is_ok()
    });
    let enabled = written && run_elevated(window, &format!("{SETUP} {ENABLE} \"{}\"", path.display()));
    let _ = std::fs::remove_file(&path);
    enabled
}
