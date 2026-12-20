use windows::Win32::Foundation::ERROR_SERVICE_DOES_NOT_EXIST;
use windows_service::service::{ServiceAccess, ServiceExitCode, ServiceState};
use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};

pub const SERVICE_NAME: &str = "QuietDeskManaged";

const WORKER: &str = "QuietDeskMachine.exe";

pub(crate) fn install_directory() -> Option<std::path::PathBuf> {
    use std::os::windows::ffi::OsStringExt;
    use windows::Win32::System::Com::CoTaskMemFree;
    use windows::Win32::UI::Shell::{FOLDERID_ProgramFiles, KF_FLAG_DEFAULT, SHGetKnownFolderPath};

    unsafe {
        let path = SHGetKnownFolderPath(&FOLDERID_ProgramFiles, KF_FLAG_DEFAULT, None).ok()?;
        let directory = std::path::PathBuf::from(std::ffi::OsString::from_wide(path.as_wide()));
        CoTaskMemFree(Some(path.0.cast()));
        Some(directory.join("QuietDesk Managed"))
    }
}

pub fn is_managed_app() -> bool {
    let Some(directory) = install_directory() else { return false };
    let Ok(exe) = std::env::current_exe().and_then(std::fs::canonicalize) else { return false };
    std::fs::canonicalize(directory.join("QuietDesk-Managed.exe")).is_ok_and(|installed| exe == installed)
}

pub fn machine_status() -> Option<serde_json::Value> {
    let path = install_directory()?.join("MachineState").join("Public").join("status.json");
    serde_json::from_slice(&std::fs::read(path).ok()?).ok()
}

pub fn disable(window: windows::Win32::Foundation::HWND) -> bool {
    use std::os::windows::ffi::OsStrExt;
    use windows::Win32::UI::Shell::ShellExecuteW;
    use windows::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;
    use windows::core::{PCWSTR, w};
    let Some(directory) = install_directory() else { return false };
    let path: Vec<_> = directory.join(WORKER).as_os_str().encode_wide().chain(Some(0)).collect();
    unsafe { ShellExecuteW(Some(window), w!("runas"), PCWSTR(path.as_ptr()), w!("disable"), None, SW_SHOWNORMAL).0 as isize > 32 }
}

pub fn status_text() -> &'static str {
    let result = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)
        .and_then(|manager| manager.open_service(SERVICE_NAME, ServiceAccess::QUERY_STATUS))
        .and_then(|service| service.query_status());

    match result {
        Ok(status) => match status.current_state {
            ServiceState::Running => "受管服务正在运行",
            ServiceState::Stopped if status.exit_code != ServiceExitCode::Win32(0) => "受管服务已停止（服务报告故障）",
            ServiceState::Stopped => "受管服务已停止",
            ServiceState::StartPending | ServiceState::ContinuePending => "受管服务正在启动",
            ServiceState::StopPending => "受管服务正在停止",
            ServiceState::Paused | ServiceState::PausePending => "受管服务已暂停或正在暂停",
        },
        Err(windows_service::Error::Winapi(error)) if error.raw_os_error() == Some(ERROR_SERVICE_DOES_NOT_EXIST.0 as i32) => "受管服务未安装",
        Err(_) => "无法读取受管服务状态",
    }
}

pub const UNATTENDED_SERVICE: &str = "QuietDeskUnattended";
const UNATTENDED_STATE: &str = "UnattendedState";

pub(crate) fn unattended_state_directory() -> Option<std::path::PathBuf> {
    install_directory().map(|directory| directory.join(UNATTENDED_STATE))
}

fn unattended_service(access: ServiceAccess) -> windows_service::Result<Option<windows_service::service::Service>> {
    match ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?.open_service(UNATTENDED_SERVICE, access) {
        Ok(service) => Ok(Some(service)),
        Err(windows_service::Error::Winapi(error)) if error.raw_os_error() == Some(ERROR_SERVICE_DOES_NOT_EXIST.0 as i32) => Ok(None),
        Err(error) => Err(error),
    }
}

pub fn unattended_enabled() -> bool {
    matches!(unattended_service(ServiceAccess::QUERY_STATUS), Ok(Some(_)))
}

fn stop_unattended(service: &windows_service::service::Service) -> windows_service::Result<bool> {
    let deadline = std::time::Instant::now() + std::time::Duration::from_secs(20);
    let mut was_running = false;
    loop {
        match service.query_status()?.current_state {
            ServiceState::Stopped => return Ok(was_running),
            ServiceState::StopPending => {}
            _ => {
                was_running = true;
                // The service may finish stopping between the query and this request.
                let _ = service.stop();
            }
        }
        if std::time::Instant::now() >= deadline {
            return Err(windows_service::Error::Winapi(std::io::Error::from(std::io::ErrorKind::TimedOut)));
        }
        std::thread::sleep(std::time::Duration::from_millis(200));
    }
}

/// Keeps the unattended host out of the installed files while setup replaces them.
pub struct UnattendedPause(Option<windows_service::service::Service>);

pub fn pause_unattended() -> windows_service::Result<UnattendedPause> {
    let Some(service) = unattended_service(ServiceAccess::QUERY_STATUS | ServiceAccess::STOP | ServiceAccess::START)? else {
        return Ok(UnattendedPause(None));
    };
    Ok(UnattendedPause(stop_unattended(&service)?.then_some(service)))
}

impl UnattendedPause {
    /// Leaves the service stopped and reports whether this pause stopped it.
    pub fn keep(mut self) -> bool {
        self.0.take().is_some()
    }
}

/// Starts the boot service again after `UnattendedPause::keep`.
pub fn resume_unattended() -> windows_service::Result<()> {
    let Some(service) = unattended_service(ServiceAccess::QUERY_STATUS | ServiceAccess::START)? else { return Ok(()) };
    if service.query_status()?.current_state == ServiceState::Stopped {
        service.start::<&str>(&[])?;
    }
    Ok(())
}

impl Drop for UnattendedPause {
    fn drop(&mut self) {
        if let Some(service) = &self.0 {
            // A failed start is retried by Windows at the next boot.
            let _ = service.start::<&str>(&[]);
        }
    }
}

mod secure_attention {
    use windows::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND};
    use windows::Win32::System::Registry::{HKEY_LOCAL_MACHINE, REG_DWORD, RRF_RT_REG_DWORD, RegDeleteKeyValueW, RegGetValueW, RegSetKeyValueW};
    use windows::core::{PCWSTR, w};

    const KEY: PCWSTR = w!("SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Policies\\System");
    const NAME: PCWSTR = w!("SoftwareSASGeneration");
    /// The policy bit that lets services request Ctrl+Alt+Del.
    const SERVICES: u32 = 1;
    /// Holds the policy value from before unattended access changed it; empty when it was not set.
    const PREVIOUS: &str = "secure-attention-policy";

    fn read() -> std::io::Result<Option<u32>> {
        let mut value = 0u32;
        let mut size = size_of::<u32>() as u32;
        let status = unsafe { RegGetValueW(HKEY_LOCAL_MACHINE, KEY, NAME, RRF_RT_REG_DWORD, None, Some((&raw mut value).cast()), Some(&mut size)) };
        if matches!(status, ERROR_FILE_NOT_FOUND | ERROR_PATH_NOT_FOUND) {
            return Ok(None);
        }
        status.ok()?;
        Ok(Some(value))
    }

    fn write(value: u32) -> std::io::Result<()> {
        Ok(unsafe { RegSetKeyValueW(HKEY_LOCAL_MACHINE, KEY, NAME, REG_DWORD.0, Some((&raw const value).cast()), size_of::<u32>() as u32) }.ok()?)
    }

    /// Windows ignores a service's Ctrl+Alt+Del request unless this policy allows it.
    pub fn allow(state: &std::path::Path) -> std::io::Result<()> {
        let previous = read()?;
        if previous.is_some_and(|value| value & SERVICES != 0) {
            return Ok(());
        }
        std::fs::write(state.join(PREVIOUS), previous.map(|value| value.to_string()).unwrap_or_default())?;
        write(previous.unwrap_or(0) | SERVICES)
    }

    /// Puts the policy back unless someone changed it after `allow`.
    pub fn restore(state: &std::path::Path) -> std::io::Result<()> {
        let Ok(previous) = std::fs::read_to_string(state.join(PREVIOUS)) else { return Ok(()) };
        let previous = previous.parse::<u32>().ok();
        if read()? != Some(previous.unwrap_or(0) | SERVICES) {
            return Ok(());
        }
        match previous {
            Some(value) => write(value),
            None => Ok(unsafe { RegDeleteKeyValueW(HKEY_LOCAL_MACHINE, KEY, NAME) }.ok()?),
        }
    }
}

/// Lets the unattended host request Ctrl+Alt+Del. Requires an administrator.
pub(crate) fn allow_secure_attention() -> std::io::Result<()> {
    secure_attention::allow(&unattended_state_directory().ok_or(std::io::ErrorKind::NotFound)?)
}

/// Removes the boot service and the machine sign-in it used. Requires an administrator.
pub fn remove_unattended() -> Result<(), Box<dyn std::error::Error>> {
    remove_unattended_with_retry(|_| false)
}

pub(crate) fn remove_unattended_with_retry(mut retry: impl FnMut(&std::io::Error) -> bool) -> Result<(), Box<dyn std::error::Error>> {
    if let Some(service) = unattended_service(ServiceAccess::QUERY_STATUS | ServiceAccess::STOP | ServiceAccess::DELETE)? {
        stop_unattended(&service)?;
        service.delete()?;
    }
    let Some(state) = unattended_state_directory() else { return Ok(()) };
    secure_attention::restore(&state)?;
    loop {
        // Recheck the entry on every attempt. Never repeat service or policy changes.
        let result = match std::fs::symlink_metadata(&state) {
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
            Err(error) => Err(error),
            // A link is removed without following it.
            Ok(metadata) if !metadata.file_type().is_dir() => std::fs::remove_file(&state),
            Ok(_) => std::fs::remove_dir_all(&state),
        };
        match result {
            Err(error) if retry(&error) => continue,
            other => return Ok(other?),
        }
    }
}
