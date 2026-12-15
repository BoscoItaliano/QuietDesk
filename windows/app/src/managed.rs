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
    if std::fs::metadata(&path).ok()?.len() > 128 * 1024 {
        return None;
    }
    serde_json::from_slice(&std::fs::read(path).ok()?).ok()
}

pub fn disable(window: windows::Win32::Foundation::HWND) -> bool {
    administrator_command(window, "disable")
}

pub(crate) fn windows_sign_in(window: windows::Win32::Foundation::HWND, machine: uuid::Uuid, network: Option<(i64, &str)>) -> Option<String> {
    if !is_managed_app() {
        return None;
    }
    let id = uuid::Uuid::new_v4().simple().to_string();
    let command = sign_in_command(machine, network, &id)?;
    administrator_command(window, &command).then_some(id)
}

fn sign_in_command(machine: uuid::Uuid, network: Option<(i64, &str)>, id: &str) -> Option<String> {
    if machine.is_nil() || !valid_hex(id, 32) {
        return None;
    }
    let action = match network {
        Some((version, key)) if version > 0 && valid_hex(key, 64) => format!("windows-sign-in-enable {machine} {version} {key}"),
        None => format!("windows-sign-in-disable {machine}"),
        _ => return None,
    };
    Some(format!("{action} --request-id {id}"))
}

fn valid_hex(text: &str, length: usize) -> bool {
    text.len() == length && text.bytes().all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
}

fn administrator_command(window: windows::Win32::Foundation::HWND, command: &str) -> bool {
    use std::os::windows::ffi::OsStrExt;
    use windows::Win32::UI::Shell::ShellExecuteW;
    use windows::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;
    use windows::core::{PCWSTR, w};
    let Some(directory) = install_directory() else { return false };
    let path: Vec<_> = directory.join(WORKER).as_os_str().encode_wide().chain(Some(0)).collect();
    let args: Vec<_> = command.encode_utf16().chain(Some(0)).collect();
    unsafe { ShellExecuteW(Some(window), w!("runas"), PCWSTR(path.as_ptr()), PCWSTR(args.as_ptr()), None, SW_SHOWNORMAL).0 as isize > 32 }
}

fn query_service() -> windows_service::Result<windows_service::service::ServiceStatus> {
    ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)
        .and_then(|manager| manager.open_service(SERVICE_NAME, ServiceAccess::QUERY_STATUS))
        .and_then(|service| service.query_status())
}

pub(crate) fn service_running() -> bool {
    query_service().is_ok_and(|status| status.current_state == ServiceState::Running)
}

pub fn status_text() -> &'static str {
    let result = query_service();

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

#[test]
fn windows_sign_in_admin_arguments_are_fixed_and_typed() {
    let machine = uuid::Uuid::new_v4();
    let id = "a".repeat(32);
    let key = "b".repeat(64);
    assert_eq!(sign_in_command(machine, Some((2, &key)), &id).unwrap(), format!("windows-sign-in-enable {machine} 2 {key} --request-id {id}"));
    assert_eq!(sign_in_command(machine, None, &id).unwrap(), format!("windows-sign-in-disable {machine} --request-id {id}"));
    assert!(sign_in_command(machine, Some((1, "bad --args")), &id).is_none());
    assert!(sign_in_command(machine, Some((0, &key)), &id).is_none());
    assert!(sign_in_command(machine, None, "a/b").is_none());
    assert!(sign_in_command(uuid::Uuid::nil(), None, &id).is_none());
}
