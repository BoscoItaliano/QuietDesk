#![cfg_attr(windows, windows_subsystem = "windows")]

#[cfg(windows)]
fn main() {
    if let Err(error) = platform::run() {
        eprintln!("QuietDesk managed service: {error}");
        if matches!(std::env::args_os().nth(1).as_deref().and_then(std::ffi::OsStr::to_str), Some("--setup-apply" | "--setup-recover"))
            && let Some(directory) = std::env::current_exe().ok().as_deref().and_then(std::path::Path::parent)
        {
            let _ = std::fs::write(directory.join("managed-setup-error.txt"), error.to_string());
        }
        std::process::exit(1);
    }
}

#[cfg(not(windows))]
fn main() {
    std::process::exit(1);
}

#[cfg(windows)]
#[path = "managed_setup/mod.rs"]
mod setup;

#[cfg(windows)]
mod platform {
    use crate::setup;
    use std::ffi::{OsStr, OsString};
    use std::fs;
    use std::io::Read;
    use std::os::windows::ffi::{OsStrExt, OsStringExt};
    use std::os::windows::fs::MetadataExt;
    use std::os::windows::process::CommandExt;
    use std::path::{Path, PathBuf};
    use std::process::{Command, Stdio};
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
    use windows::Win32::System::Threading::CREATE_NO_WINDOW;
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

    const WORKER: &str = "QuietDeskMachine.exe";
    const ACCOUNT: &str = r"NT AUTHORITY\LocalService";
    const DISPLAY_NAME: &str = "QuietDesk Managed Service";
    type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;

    define_windows_service!(service_entry, service_main);

    pub fn run() -> Result<()> {
        let mut arguments = std::env::args_os().skip(1);
        match (arguments.next().as_deref().and_then(OsStr::to_str), arguments.next()) {
            (None, None) => service_dispatcher::start(SERVICE_NAME, service_entry)?,
            (Some("--install"), None) => install(&std::env::current_exe()?)?,
            (Some("--setup-recover"), None) => {
                let directory = install_directory()?;
                let _lock = setup::lock(&directory)?;
                setup::recover(&directory)?;
            }
            (Some("--setup-apply"), None) => {
                let directory = install_directory()?;
                let _lock = setup::lock(&directory)?;
                setup::apply(&directory, &std::env::current_exe()?)?;
            }
            (Some("--setup-pause-unattended"), None) => {
                // Restart Manager cannot close the boot service or its host, and Setup stops when it fails.
                if quietdesk_windows::managed::pause_unattended()?.keep() {
                    std::fs::write(unattended_marker()?, [])?;
                }
            }
            (Some("--setup-resume-unattended"), None) => {
                let _ = std::fs::remove_file(unattended_marker()?);
                quietdesk_windows::managed::resume_unattended()?;
            }
            (Some("--uninstall"), None) => {
                let executable = installed_service_path(&std::env::current_exe()?)?;
                let directory = executable.parent().ok_or("Missing managed installation directory")?;
                let _lock = setup::lock(directory)?;
                setup::cleanup_for_uninstall(directory)?;
                quietdesk_windows::managed::remove_unattended()?;
                uninstall(&executable)?;
            }
            _ => return Err("Unknown managed service operation".into()),
        }
        Ok(())
    }

    /// Tells Setup that it stopped the unattended service and has to start it again.
    fn unattended_marker() -> Result<std::path::PathBuf> {
        Ok(std::env::current_exe()?.parent().ok_or("Missing setup directory")?.join("unattended-paused"))
    }

    fn service_main(_: Vec<OsString>) {
        if run_service().is_err() {
            std::process::exit(1);
        }
    }

    fn run_service() -> Result<()> {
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
        let worker = std::env::current_exe()?.with_file_name(WORKER);
        let mut child =
            Command::new(worker).arg("--run").creation_flags(CREATE_NO_WINDOW.0).stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null()).spawn()?;
        let mut stdout = child.stdout.take().expect("worker readiness pipe");
        let (ready, startup) = mpsc::sync_channel(1);
        thread::spawn(move || {
            let mut byte = [0];
            let _ = ready.send(stdout.read_exact(&mut byte).map(|()| byte[0]));
        });
        let mut child = match startup.recv_timeout(Duration::from_secs(5)) {
            Ok(Ok(1)) => Some(child),
            Ok(Ok(2)) => {
                child.wait()?;
                None
            }
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return Err("machine identity worker could not open protected storage".into());
            }
        };
        status.set_service_status(state.clone())?;
        loop {
            if stopped.recv_timeout(Duration::from_millis(500)).is_ok() {
                break;
            }
            if let Some(worker) = &mut child
                && worker.try_wait()?.is_some()
            {
                return Err("machine identity worker stopped unexpectedly".into());
            }
        }
        state.current_state = ServiceState::StopPending;
        state.controls_accepted = ServiceControlAccept::empty();
        state.wait_hint = Duration::from_secs(5);
        status.set_service_status(state.clone())?;
        if let Some(mut worker) = child {
            drop(worker.stdin.take());
            let deadline = Instant::now() + Duration::from_secs(5);
            while worker.try_wait()?.is_none() {
                if Instant::now() >= deadline {
                    worker.kill()?;
                    worker.wait()?;
                    break;
                }
                thread::sleep(Duration::from_millis(100));
            }
        }
        state.current_state = ServiceState::Stopped;
        state.wait_hint = Duration::ZERO;
        status.set_service_status(state)?;
        Ok(())
    }

    pub(super) fn install_directory() -> Result<PathBuf> {
        let program_files = unsafe {
            let path = SHGetKnownFolderPath(&FOLDERID_ProgramFiles, KF_FLAG_DEFAULT, None)?;
            let directory = PathBuf::from(OsString::from_wide(path.as_wide()));
            CoTaskMemFree(Some(path.0.cast()));
            directory
        };
        Ok(program_files.join("QuietDesk Managed"))
    }

    fn installed_service_path(executable: &Path) -> Result<PathBuf> {
        let directory = install_directory()?;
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

    pub(super) fn install(executable: &Path) -> Result<()> {
        let executable = installed_service_path(executable)?;
        let worker = executable.with_file_name(WORKER);
        let metadata = fs::symlink_metadata(&worker)?;
        if !metadata.is_file() || metadata.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT.0 != 0 {
            return Err("Install the machine worker from the managed setup package".into());
        }
        match fs::symlink_metadata(executable.with_file_name("MachineState")) {
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {}
            Err(error) => return Err(error.into()),
            Ok(_) => return Err("Machine identity files already exist; remove the previous managed installation first".into()),
        }
        let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT | ServiceManagerAccess::CREATE_SERVICE)?;
        let service = manager.create_service(
            &ServiceInfo {
                name: SERVICE_NAME.into(),
                display_name: DISPLAY_NAME.into(),
                service_type: ServiceType::OWN_PROCESS,
                start_type: ServiceStartType::OnDemand,
                error_control: ServiceErrorControl::Normal,
                executable_path: executable.clone(),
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
        if let Err(error) = initialize_worker(&worker).and_then(|()| configure_and_start(&service)) {
            // A failed cleanup leaves the package registered for a later uninstall attempt.
            remove_registration(&service)?;
            remove_machine_state(&executable)?;
            return Err(error);
        }
        Ok(())
    }

    fn initialize_worker(worker: &Path) -> Result<()> {
        if !Command::new(worker).arg("--init").creation_flags(CREATE_NO_WINDOW.0).status()?.success() {
            return Err("could not protect machine identity storage".into());
        }
        Ok(())
    }

    fn remove_machine_state(executable: &Path) -> Result<()> {
        match fs::remove_dir_all(executable.with_file_name("MachineState")) {
            Err(error) if error.kind() != std::io::ErrorKind::NotFound => Err(error.into()),
            _ => Ok(()),
        }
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
        service.set_config_service_sid_info(windows_service::service::ServiceSidType::Unrestricted)?;
        service.set_description("Reports the separately enrolled QuietDesk machine identity.")?;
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

    pub(super) fn uninstall(executable: &Path) -> Result<()> {
        let installed = installed_service_path(executable)?;
        let executable = installed.as_path();
        let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?;
        let service = match manager.open_service(
            SERVICE_NAME,
            ServiceAccess::QUERY_CONFIG | ServiceAccess::CHANGE_CONFIG | ServiceAccess::STOP | ServiceAccess::QUERY_STATUS | ServiceAccess::DELETE,
        ) {
            Ok(service) => service,
            Err(windows_service::Error::Winapi(error)) if error.raw_os_error() == Some(ERROR_SERVICE_DOES_NOT_EXIST.0 as i32) => {
                return remove_machine_state(executable);
            }
            Err(error) => return Err(error.into()),
        };
        verify_registration(&service, executable)?;
        remove_registration(&service)?;
        remove_machine_state(executable)
    }

    pub(super) fn verify_registration(service: &Service, executable: &Path) -> Result<()> {
        let config = service.query_config()?;
        let mut quoted_path = OsString::from("\"");
        quoted_path.push(executable);
        quoted_path.push("\"");
        if config.executable_path != Path::new(&quoted_path)
            || config.service_type != ServiceType::OWN_PROCESS
            || !config.account_name.is_some_and(|name| name.eq_ignore_ascii_case(ACCOUNT))
        {
            return Err("The service name is registered to another component".into());
        }
        Ok(())
    }

    fn remove_registration(service: &Service) -> Result<()> {
        change_start_type(service, ServiceStartType::Disabled)?;
        wait_for_state(service, ServiceState::Stopped)?;
        service.delete()?;
        Ok(())
    }

    pub(super) fn change_start_type(service: &Service, start: ServiceStartType) -> Result<()> {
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

    pub(super) fn wait_for_state(service: &Service, desired: ServiceState) -> Result<()> {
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
