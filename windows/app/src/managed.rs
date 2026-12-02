use windows::Win32::Foundation::ERROR_SERVICE_DOES_NOT_EXIST;
use windows_service::service::{ServiceAccess, ServiceExitCode, ServiceState};
use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};

pub const SERVICE_NAME: &str = "QuietDeskManaged";

pub fn is_managed_app() -> bool {
    std::env::current_exe().ok().and_then(|path| path.file_name().map(|name| name.eq_ignore_ascii_case("QuietDesk-Managed.exe"))).unwrap_or(false)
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
