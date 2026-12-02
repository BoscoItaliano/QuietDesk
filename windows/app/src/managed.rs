use windows::Win32::Foundation::ERROR_SERVICE_DOES_NOT_EXIST;
use windows_service::service::{ServiceAccess, ServiceExitCode, ServiceState};
use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};

pub const SERVICE_NAME: &str = "QuietDeskManaged";

const WORKER: &str = "QuietDeskMachine.exe";

fn install_directory() -> Option<std::path::PathBuf> {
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
