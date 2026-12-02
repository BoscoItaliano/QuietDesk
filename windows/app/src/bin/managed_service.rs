#![cfg_attr(windows, windows_subsystem = "windows")]

#[cfg(windows)]
fn main() {
    if let Err(error) = platform::run() {
        eprintln!("QuietDesk managed service: {error}");
        std::process::exit(1);
    }
}

#[cfg(not(windows))]
fn main() {
    std::process::exit(1);
}

#[cfg(windows)]
mod platform {
    use std::ffi::{OsStr, OsString};
    use std::fs;
    use std::os::windows::ffi::{OsStrExt, OsStringExt};
    use std::os::windows::fs::MetadataExt;
    use std::path::{Path, PathBuf};
    use std::sync::mpsc;
    use std::thread;
    use std::time::{Duration, Instant};

    use quietdesk_windows::managed::SERVICE_NAME;
    use windows::Win32::Foundation::{ERROR_SERVICE_CANNOT_ACCEPT_CTRL, ERROR_SERVICE_DOES_NOT_EXIST, ERROR_SERVICE_NOT_ACTIVE, HLOCAL, LocalFree};
    use windows::Win32::Security::Authorization::{ConvertStringSecurityDescriptorToSecurityDescriptorW, SDDL_REVISION_1};
    use windows::Win32::Security::{DACL_SECURITY_INFORMATION, PSECURITY_DESCRIPTOR};
    use windows::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT;
    use windows::Win32::System::Com::CoTaskMemFree;
    use windows::Win32::System::Services::{
        ChangeServiceConfig2W, ChangeServiceConfigW, ENUM_SERVICE_TYPE, SC_HANDLE, SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO, SERVICE_ERROR, SERVICE_NO_CHANGE,
        SERVICE_REQUIRED_PRIVILEGES_INFOW, SERVICE_START_TYPE, SetServiceObjectSecurity,
    };
    use windows::Win32::UI::Shell::{FOLDERID_ProgramFiles, KF_FLAG_DEFAULT, SHGetKnownFolderPath};
    use windows::core::{PCWSTR, PWSTR, w};
    use windows_service::define_windows_service;
    use windows_service::service::{
        Service, ServiceAccess, ServiceAction, ServiceActionType, ServiceControl, ServiceControlAccept, ServiceErrorControl, ServiceExitCode,
        ServiceFailureActions, ServiceFailureResetPeriod, ServiceInfo, ServiceStartType, ServiceState, ServiceStatus, ServiceType,
    };
    use windows_service::service_control_handler::{self, ServiceControlHandlerResult};
    use windows_service::{
        service_dispatcher,
        service_manager::{ServiceManager, ServiceManagerAccess},
    };

    const ACCOUNT: &str = r"NT AUTHORITY\LocalService";
    const DISPLAY_NAME: &str = "QuietDesk Managed Service";
    type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;

    define_windows_service!(service_entry, service_main);

    pub fn run() -> Result<()> {
        let mut arguments = std::env::args_os().skip(1);
        match (arguments.next().as_deref().and_then(OsStr::to_str), arguments.next()) {
            (None, None) => service_dispatcher::start(SERVICE_NAME, service_entry)?,
            (Some("--install"), None) => install(&std::env::current_exe()?)?,
            (Some("--uninstall"), None) => uninstall(&std::env::current_exe()?)?,
            _ => return Err("Unknown managed service operation".into()),
        }
        Ok(())
    }

    fn service_main(_: Vec<OsString>) {
        if run_service().is_err() {
            std::process::exit(1);
        }
    }

    fn run_service() -> windows_service::Result<()> {
        let (stop, stopped) = mpsc::sync_channel(1);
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
            wait_hint: Duration::ZERO,
            process_id: None,
        };
        status.set_service_status(state.clone())?;
        let _ = stopped.recv();
        state.current_state = ServiceState::Stopped;
        state.controls_accepted = ServiceControlAccept::empty();
        status.set_service_status(state)
    }

    fn installed_service_path(executable: &Path) -> Result<PathBuf> {
        let program_files = unsafe {
            let path = SHGetKnownFolderPath(&FOLDERID_ProgramFiles, KF_FLAG_DEFAULT, None)?;
            let directory = PathBuf::from(OsString::from_wide(path.as_wide()));
            CoTaskMemFree(Some(path.0.cast()));
            directory
        };
        let directory = program_files.join("QuietDesk Managed");
        let installed = directory.join("QuietDeskManagedService.exe");
        for path in [&directory, &installed] {
            if fs::symlink_metadata(path)?.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT.0 != 0 {
                return Err("The managed installation contains a redirected path".into());
            }
        }
        if fs::canonicalize(executable)? != fs::canonicalize(&installed)? {
            return Err("Register the component installed by managed setup".into());
        }
        Ok(installed)
    }

    fn install(executable: &Path) -> Result<()> {
        let executable = installed_service_path(executable)?;
        let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT | ServiceManagerAccess::CREATE_SERVICE)?;
        let service = manager.create_service(
            &ServiceInfo {
                name: SERVICE_NAME.into(),
                display_name: DISPLAY_NAME.into(),
                service_type: ServiceType::OWN_PROCESS,
                start_type: ServiceStartType::OnDemand,
                error_control: ServiceErrorControl::Normal,
                executable_path: executable,
                launch_arguments: vec![],
                dependencies: vec![],
                account_name: Some(ACCOUNT.into()),
                account_password: None,
            },
            ServiceAccess::CHANGE_CONFIG
                | ServiceAccess::WRITE_DAC
                | ServiceAccess::START
                | ServiceAccess::STOP
                | ServiceAccess::QUERY_STATUS
                | ServiceAccess::DELETE,
        )?;
        if let Err(error) = configure_and_start(&service) {
            // A failed cleanup leaves the package registered for a later uninstall attempt.
            remove_registration(&service)?;
            return Err(error);
        }
        Ok(())
    }

    fn configure_and_start(service: &Service) -> Result<()> {
        let handle = SC_HANDLE(service.raw_handle());
        let mut privileges: Vec<u16> = OsStr::new("SeChangeNotifyPrivilege\0\0").encode_wide().collect();
        let required = SERVICE_REQUIRED_PRIVILEGES_INFOW { pmszRequiredPrivileges: PWSTR(privileges.as_mut_ptr()) };
        unsafe {
            ChangeServiceConfig2W(handle, SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO, Some((&raw const required).cast()))?;
        }
        let mut descriptor = PSECURITY_DESCRIPTOR::default();
        unsafe {
            ConvertStringSecurityDescriptorToSecurityDescriptorW(w!("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;LC;;;IU)"), SDDL_REVISION_1, &mut descriptor, None)?;
            let result = SetServiceObjectSecurity(handle, DACL_SECURITY_INFORMATION, descriptor);
            let _ = LocalFree(Some(HLOCAL(descriptor.0)));
            result?;
        }
        service.set_description("Reports the lifecycle of the QuietDesk machine installation to local interactive users.")?;
        service.update_failure_actions(ServiceFailureActions {
            reset_period: ServiceFailureResetPeriod::After(Duration::from_secs(3600)),
            reboot_msg: None,
            command: None,
            actions: Some(vec![
                ServiceAction { action_type: ServiceActionType::Restart, delay: Duration::from_secs(5) },
                ServiceAction { action_type: ServiceActionType::None, delay: Duration::ZERO },
            ]),
        })?;
        service.start::<&str>(&[])?;
        wait_for_state(service, ServiceState::Running)?;
        change_start_type(service, ServiceStartType::AutoStart)
    }

    fn uninstall(executable: &Path) -> Result<()> {
        let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?;
        let service = match manager.open_service(
            SERVICE_NAME,
            ServiceAccess::QUERY_CONFIG | ServiceAccess::CHANGE_CONFIG | ServiceAccess::STOP | ServiceAccess::QUERY_STATUS | ServiceAccess::DELETE,
        ) {
            Ok(service) => service,
            Err(windows_service::Error::Winapi(error)) if error.raw_os_error() == Some(ERROR_SERVICE_DOES_NOT_EXIST.0 as i32) => return Ok(()),
            Err(error) => return Err(error.into()),
        };
        let config = service.query_config()?;
        let mut quoted_path = OsString::from("\"");
        quoted_path.push(executable);
        quoted_path.push("\"");
        if config.executable_path != PathBuf::from(quoted_path)
            || config.service_type != ServiceType::OWN_PROCESS
            || !config.account_name.is_some_and(|name| name.eq_ignore_ascii_case(ACCOUNT))
        {
            return Err("The service name is registered to another component".into());
        }
        remove_registration(&service)
    }

    fn remove_registration(service: &Service) -> Result<()> {
        change_start_type(service, ServiceStartType::Disabled)?;
        wait_for_state(service, ServiceState::Stopped)?;
        service.delete()?;
        Ok(())
    }

    fn change_start_type(service: &Service, start: ServiceStartType) -> Result<()> {
        unsafe {
            ChangeServiceConfigW(
                SC_HANDLE(service.raw_handle()),
                ENUM_SERVICE_TYPE(SERVICE_NO_CHANGE),
                SERVICE_START_TYPE(start.to_raw()),
                SERVICE_ERROR(SERVICE_NO_CHANGE),
                PCWSTR::null(),
                PCWSTR::null(),
                None,
                PCWSTR::null(),
                PCWSTR::null(),
                PCWSTR::null(),
                PCWSTR::null(),
            )?;
        }
        Ok(())
    }

    fn wait_for_state(service: &Service, desired: ServiceState) -> Result<()> {
        let deadline = Instant::now() + Duration::from_secs(15);
        loop {
            let current = service.query_status()?.current_state;
            if current == desired {
                return Ok(());
            }
            if Instant::now() >= deadline || (desired == ServiceState::Running && current == ServiceState::Stopped) {
                return Err(format!("Waiting for {desired:?}, service is {current:?}").into());
            }
            if desired == ServiceState::Stopped && matches!(current, ServiceState::Running | ServiceState::Paused) {
                match service.stop() {
                    Ok(_) => {}
                    Err(windows_service::Error::Winapi(error)) if matches!(error.raw_os_error().map(|code| code as u32), Some(code) if code == ERROR_SERVICE_NOT_ACTIVE.0 || code == ERROR_SERVICE_CANNOT_ACCEPT_CTRL.0) =>
                        {}
                    Err(error) => return Err(error.into()),
                }
            }
            thread::sleep(Duration::from_millis(100));
        }
    }
}
