//! The boot service behind unattended sharing. It runs as LocalSystem, holds no
//! connection itself, and keeps one unattended host alive in the session shown
//! on the physical console, including before anyone has signed in.
use super::unattended::HOST;
use super::util::wide;
use std::time::{Duration, Instant};
use windows::Win32::Foundation::{CloseHandle, HANDLE, WAIT_OBJECT_0};
use windows::Win32::Security::{
    DuplicateTokenEx, SecurityImpersonation, SetTokenInformation, TOKEN_ADJUST_DEFAULT, TOKEN_ADJUST_SESSIONID, TOKEN_ALL_ACCESS, TOKEN_ASSIGN_PRIMARY,
    TOKEN_DUPLICATE, TOKEN_QUERY, TokenPrimary, TokenSessionId,
};
use windows::Win32::System::JobObjects::{
    AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
    SetInformationJobObject, TerminateJobObject,
};
use windows::Win32::System::RemoteDesktop::WTSGetActiveConsoleSessionId;
use windows::Win32::System::Threading::{
    CREATE_NO_WINDOW, CREATE_SUSPENDED, CreateProcessAsUserW, GetCurrentProcess, OpenProcessToken, PROCESS_INFORMATION, ResumeThread, STARTUPINFOW,
    WaitForSingleObject,
};
use windows::core::{PCWSTR, PWSTR};
use windows_service::service::{ServiceControl, ServiceControlAccept, ServiceExitCode, ServiceState, ServiceStatus, ServiceType};
use windows_service::service_control_handler::{self, ServiceControlHandlerResult};
use windows_service::{define_windows_service, service_dispatcher};

use crate::managed::UNATTENDED_SERVICE as SERVICE_NAME;
pub(super) const SERVICE: &str = "--unattended-service";
const NO_CONSOLE: u32 = u32::MAX;

define_windows_service!(service_entry, service_main);

/// Hands the process to the service control manager when it was started as the boot service.
pub fn run_service_if_requested() -> bool {
    if std::env::args().nth(1).as_deref() != Some(SERVICE) {
        return false;
    }
    if crate::managed::is_managed_app() {
        let _ = service_dispatcher::start(SERVICE_NAME, service_entry);
    }
    true
}

fn service_main(_: Vec<std::ffi::OsString>) {
    if let Err(error) = serve() {
        log::error!("unattended service stopped: {error}");
    }
}

/// The host and every helper it starts end with this handle.
struct Host {
    process: HANDLE,
    job: HANDLE,
    session: u32,
}

impl Host {
    fn start(session: u32) -> windows::core::Result<Self> {
        let executable = std::env::current_exe()?;
        let directory = executable.parent().map(|parent| wide(&parent.to_string_lossy()));
        let mut command = wide(&format!("\"{}\" {HOST}", executable.display()));
        let mut desktop = wide("winsta0\\default");
        unsafe {
            let mut own = HANDLE::default();
            OpenProcessToken(
                GetCurrentProcess(),
                TOKEN_DUPLICATE | TOKEN_ASSIGN_PRIMARY | TOKEN_QUERY | TOKEN_ADJUST_SESSIONID | TOKEN_ADJUST_DEFAULT,
                &mut own,
            )?;
            let mut token = HANDLE::default();
            let duplicated = DuplicateTokenEx(own, TOKEN_ALL_ACCESS, None, SecurityImpersonation, TokenPrimary, &mut token);
            let _ = CloseHandle(own);
            duplicated?;
            // A copy of the service's own token, moved to the console session. No user token is used.
            let moved = SetTokenInformation(token, TokenSessionId, std::ptr::from_ref(&session).cast(), size_of::<u32>() as u32);
            let job = moved.and_then(|()| CreateJobObjectW(None, PCWSTR::null()));
            let Ok(job) = job else {
                let _ = CloseHandle(token);
                return Err(job.unwrap_err());
            };
            let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
            limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
            let startup = STARTUPINFOW { cb: size_of::<STARTUPINFOW>() as u32, lpDesktop: PWSTR(desktop.as_mut_ptr()), ..Default::default() };
            let mut created = PROCESS_INFORMATION::default();
            let result = SetInformationJobObject(job, JobObjectExtendedLimitInformation, std::ptr::from_ref(&limits).cast(), size_of_val(&limits) as u32)
                .and_then(|()| {
                    CreateProcessAsUserW(
                        Some(token),
                        PCWSTR::null(),
                        Some(PWSTR(command.as_mut_ptr())),
                        None,
                        None,
                        false,
                        CREATE_SUSPENDED | CREATE_NO_WINDOW,
                        None,
                        directory.as_ref().map_or(PCWSTR::null(), |directory| PCWSTR(directory.as_ptr())),
                        &startup,
                        &mut created,
                    )
                });
            let _ = CloseHandle(token);
            if let Err(error) = result {
                let _ = CloseHandle(job);
                return Err(error);
            }
            let host = Self { process: created.hProcess, job, session };
            let assigned = AssignProcessToJobObject(job, created.hProcess);
            if assigned.is_ok() {
                ResumeThread(created.hThread);
            }
            let _ = CloseHandle(created.hThread);
            // Dropping `host` ends a process that could not be placed in the job.
            assigned.map(|()| host)
        }
    }

    fn running(&self) -> bool {
        unsafe { WaitForSingleObject(self.process, 0) != WAIT_OBJECT_0 }
    }
}

impl Drop for Host {
    fn drop(&mut self) {
        unsafe {
            let _ = TerminateJobObject(self.job, 0);
            let _ = windows::Win32::System::Threading::TerminateProcess(self.process, 0);
            let _ = CloseHandle(self.process);
            let _ = CloseHandle(self.job);
        }
    }
}

const SECURE_ATTENTION: PCWSTR = windows::core::w!("Global\\QuietDeskUnattendedSecureAttention");

/// Asks the boot service for Ctrl+Alt+Del. Windows ignores the request of a process outside
/// session 0, which is where the host runs.
pub(super) fn request_secure_attention() -> bool {
    use windows::Win32::System::Threading::{EVENT_MODIFY_STATE, OpenEventW, SetEvent};
    let Ok(event) = (unsafe { OpenEventW(EVENT_MODIFY_STATE, false, SECURE_ATTENTION) }) else { return false };
    let signalled = unsafe { SetEvent(event) }.is_ok();
    let _ = unsafe { CloseHandle(event) };
    signalled
}

/// Sends Ctrl+Alt+Del to the console session each time the host asks.
fn serve_secure_attention() {
    use windows::Win32::Foundation::{ERROR_ALREADY_EXISTS, GetLastError, HLOCAL, LocalFree};
    use windows::Win32::Security::Authorization::{ConvertStringSecurityDescriptorToSecurityDescriptorW, SDDL_REVISION_1};
    use windows::Win32::Security::{PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES};
    use windows::Win32::System::LibraryLoader::{GetProcAddress, LOAD_LIBRARY_SEARCH_SYSTEM32, LoadLibraryExW};
    use windows::Win32::System::Threading::{CreateEventW, INFINITE};
    use windows::core::{s, w};
    // sas.dll is absent from some Windows editions.
    let Ok(library) = (unsafe { LoadLibraryExW(w!("sas.dll"), None, LOAD_LIBRARY_SEARCH_SYSTEM32) }) else { return };
    let Some(send) = (unsafe { GetProcAddress(library, s!("SendSAS")) }) else { return };
    let send: unsafe extern "system" fn(i32) = unsafe { std::mem::transmute(send) };
    let mut descriptor = PSECURITY_DESCRIPTOR::default();
    // Only LocalSystem, which the host runs as, may signal the event.
    if unsafe { ConvertStringSecurityDescriptorToSecurityDescriptorW(w!("D:P(A;;GA;;;SY)"), SDDL_REVISION_1, &mut descriptor, None) }.is_err() {
        return;
    }
    let attributes = SECURITY_ATTRIBUTES { nLength: size_of::<SECURITY_ATTRIBUTES>() as u32, lpSecurityDescriptor: descriptor.0, bInheritHandle: false.into() };
    let event = unsafe { CreateEventW(Some(&attributes), false, false, SECURE_ATTENTION) };
    // An event that already existed was not created with this access list.
    let foreign = unsafe { GetLastError() } == ERROR_ALREADY_EXISTS;
    let _ = unsafe { LocalFree(Some(HLOCAL(descriptor.0))) };
    let Ok(event) = event else { return };
    if foreign {
        log::warn!("unattended secure attention event already exists");
        return;
    }
    while unsafe { WaitForSingleObject(event, INFINITE) } == WAIT_OBJECT_0 {
        // FALSE: the caller is a service, not an application of the signed-in user.
        unsafe { send(0) };
    }
}

fn serve() -> windows_service::Result<()> {
    let (stop, stopped) = std::sync::mpsc::sync_channel(1);
    let status = service_control_handler::register(SERVICE_NAME, move |control| match control {
        ServiceControl::Stop | ServiceControl::Shutdown => {
            let _ = stop.try_send(());
            ServiceControlHandlerResult::NoError
        }
        ServiceControl::Interrogate => ServiceControlHandlerResult::NoError,
        _ => ServiceControlHandlerResult::NotImplemented,
    })?;
    let mut state = ServiceStatus {
        service_type: ServiceType::OWN_PROCESS,
        current_state: ServiceState::Running,
        controls_accepted: ServiceControlAccept::STOP | ServiceControlAccept::SHUTDOWN,
        exit_code: ServiceExitCode::Win32(0),
        checkpoint: 0,
        wait_hint: Duration::default(),
        process_id: None,
    };
    status.set_service_status(state.clone())?;
    std::thread::spawn(serve_secure_attention);
    let mut host: Option<Host> = None;
    let mut next_start = Instant::now();
    while stopped.recv_timeout(Duration::from_millis(500)).is_err() {
        // The host cannot leave its session. A new console session gets a new host,
        // and the viewer reconnects through the account as it would after a restart.
        let session = unsafe { WTSGetActiveConsoleSessionId() };
        if host.as_ref().is_some_and(|host| host.session != session || !host.running()) {
            host = None;
        }
        if host.is_none() && session != NO_CONSOLE && Instant::now() >= next_start {
            next_start = Instant::now() + Duration::from_secs(3);
            match Host::start(session) {
                Ok(started) => host = Some(started),
                Err(error) => log::warn!("unattended host could not start in session {session}: {error}"),
            }
        }
    }
    drop(host);
    state.current_state = ServiceState::Stopped;
    state.controls_accepted = ServiceControlAccept::empty();
    status.set_service_status(state)
}

/// Registers the boot service for this installed copy and starts it. Requires an administrator.
pub(super) fn install() -> std::result::Result<(), Box<dyn std::error::Error>> {
    use windows_service::service::{
        ServiceAccess, ServiceAction, ServiceActionType, ServiceErrorControl, ServiceFailureActions, ServiceFailureResetPeriod, ServiceInfo, ServiceStartType,
    };
    use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};
    let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT | ServiceManagerAccess::CREATE_SERVICE)?;
    let service = manager.create_service(
        &ServiceInfo {
            name: SERVICE_NAME.into(),
            display_name: "QuietDesk Unattended Access".into(),
            service_type: ServiceType::OWN_PROCESS,
            start_type: ServiceStartType::AutoStart,
            error_control: ServiceErrorControl::Normal,
            executable_path: std::env::current_exe()?,
            launch_arguments: vec![SERVICE.into()],
            dependencies: vec![],
            // LocalSystem: the only account that may start a process on the sign-in desktop.
            account_name: None,
            account_password: None,
        },
        ServiceAccess::CHANGE_CONFIG | ServiceAccess::START | ServiceAccess::QUERY_STATUS,
    )?;
    service.set_description("Lets devices of the enrolled QuietDesk account reach this computer before a user signs in.")?;
    service.update_failure_actions(ServiceFailureActions {
        reset_period: ServiceFailureResetPeriod::After(Duration::from_secs(3600)),
        reboot_msg: None,
        command: None,
        actions: Some(vec![
            ServiceAction { action_type: ServiceActionType::Restart, delay: Duration::from_secs(5) },
            ServiceAction { action_type: ServiceActionType::Restart, delay: Duration::from_secs(30) },
            ServiceAction { action_type: ServiceActionType::None, delay: Duration::ZERO },
        ]),
    })?;
    Ok(service.start::<&str>(&[])?)
}
