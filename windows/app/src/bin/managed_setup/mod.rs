//! The signed Inno setup owns extraction and package verification. This helper
//! owns the protected on-disk transaction and the existing SCM registration.
mod payload;
mod verify;

use self::payload::{APP, PAYLOAD, SERVICE, WORKER, previous};
use crate::platform::{change_start_type, install, uninstall, verify_registration, wait_for_state};
use quietdesk_windows::managed::SERVICE_NAME;
use serde::{Deserialize, Serialize};
use std::fs::{self, File, OpenOptions};
use std::io::{self, Write};
use std::os::windows::ffi::OsStrExt;
use std::os::windows::fs::{MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::time::Duration;
use windows::Win32::Foundation::ERROR_SERVICE_DOES_NOT_EXIST;
use windows::Win32::Storage::FileSystem::{
    FILE_ATTRIBUTE_REPARSE_POINT, FILE_FLAG_DELETE_ON_CLOSE, MOVEFILE_REPLACE_EXISTING, MOVEFILE_WRITE_THROUGH, MoveFileExW,
};
use windows::core::PCWSTR;
use windows_service::service::{Service, ServiceAccess, ServiceStartType, ServiceState};
use windows_service::service_manager::{ServiceManager, ServiceManagerAccess};

const TRANSACTION: &str = ".managed-update";
const JOURNAL: &str = "pending.json";
type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;

#[derive(Serialize, Deserialize, Clone, Copy)]
enum Start {
    Automatic,
    Manual,
    Disabled,
}

impl Start {
    fn read(service: &Service) -> Result<Self> {
        Ok(match service.query_config()?.start_type {
            ServiceStartType::AutoStart => Self::Automatic,
            ServiceStartType::OnDemand => Self::Manual,
            ServiceStartType::Disabled => Self::Disabled,
            _ => return Err("Unsupported managed service startup mode".into()),
        })
    }

    fn restore(self, service: &Service) -> Result<()> {
        change_start_type(
            service,
            match self {
                Self::Automatic => ServiceStartType::AutoStart,
                Self::Manual => ServiceStartType::OnDemand,
                Self::Disabled => ServiceStartType::Disabled,
            },
        )
    }
}

#[derive(Serialize, Deserialize)]
enum Journal {
    Fresh,
    Upgrade { start: Start, running: bool },
}

fn checked_path(path: &Path) -> Result<bool> {
    match fs::symlink_metadata(path) {
        Ok(meta) if meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT.0 != 0 => Err(format!("Redirected setup path: {}", path.display()).into()),
        Ok(_) => Ok(true),
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(false),
        Err(error) => Err(error.into()),
    }
}

fn open_service(root: &Path) -> Result<Option<Service>> {
    let manager = ServiceManager::local_computer(None::<&str>, ServiceManagerAccess::CONNECT)?;
    let service = match manager.open_service(
        SERVICE_NAME,
        ServiceAccess::QUERY_CONFIG | ServiceAccess::QUERY_STATUS | ServiceAccess::CHANGE_CONFIG | ServiceAccess::STOP | ServiceAccess::START,
    ) {
        Ok(service) => service,
        Err(windows_service::Error::Winapi(error)) if error.raw_os_error() == Some(ERROR_SERVICE_DOES_NOT_EXIST.0 as i32) => return Ok(None),
        Err(error) => return Err(error.into()),
    };
    verify_registration(&service, &root.join(SERVICE))?;
    Ok(Some(service))
}

fn move_durable(source: &Path, destination: &Path) -> io::Result<()> {
    let native = |path: &Path| path.as_os_str().encode_wide().chain(Some(0)).collect::<Vec<_>>();
    unsafe {
        MoveFileExW(PCWSTR(native(source).as_ptr()), PCWSTR(native(destination).as_ptr()), MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH)
            .map_err(io::Error::other)?;
    }
    Ok(())
}

fn pause(service: &Service) -> Result<()> {
    change_start_type(service, ServiceStartType::Disabled)?;
    wait_for_state(service, ServiceState::Stopped)
}

fn probe(service: &Service) -> Result<()> {
    change_start_type(service, ServiceStartType::OnDemand)?;
    service.start::<&str>(&[])?;
    // The wrapper reports Running only after receiving the worker's readiness byte.
    wait_for_state(service, ServiceState::Running)?;
    let pid = service.query_status()?.process_id;
    std::thread::sleep(Duration::from_millis(1200));
    let status = service.query_status()?;
    if pid.is_none() || status.process_id != pid || status.current_state != ServiceState::Running {
        return Err("Managed worker did not remain healthy".into());
    }
    Ok(())
}

fn commit(transaction: &Path) -> Result<()> {
    move_durable(&transaction.join(JOURNAL), &transaction.join("finished.json"))?;
    // The finished marker makes directory cleanup safe to retry after interruption.
    let _ = fs::remove_dir_all(transaction);
    Ok(())
}

fn transaction_path(root: &Path) -> Result<PathBuf> {
    let transaction = root.join(TRANSACTION);
    checked_path(&transaction)?;
    checked_path(&transaction.join(JOURNAL))?;
    for name in PAYLOAD {
        checked_path(&root.join(name))?;
        checked_path(&previous(&transaction, name))?;
    }
    Ok(transaction)
}

pub(super) fn lock(root: &Path) -> Result<Option<File>> {
    checked_path(root.parent().ok_or("Missing Program Files directory")?)?;
    if !checked_path(root)? {
        return Ok(None);
    }
    let path = root.join(".managed-update.lock");
    checked_path(&path)?;
    // Keep the helper serialized even if the Setup process holding its own
    // lifecycle mutex terminates while waiting for this helper to finish.
    Ok(Some(OpenOptions::new().write(true).create(true).truncate(false).share_mode(0).custom_flags(FILE_FLAG_DELETE_ON_CLOSE.0).open(path)?))
}

pub(super) fn cleanup_for_uninstall(root: &Path) -> Result<()> {
    let transaction = transaction_path(root)?;
    if transaction.join(JOURNAL).exists() {
        return Err("Run managed setup to recover the interrupted transaction first".into());
    }
    if transaction.exists() {
        fs::remove_dir_all(&transaction)?;
    }
    Ok(())
}

pub(super) fn recover(root: &Path) -> Result<()> {
    let transaction = transaction_path(root)?;
    let journal = match fs::read(transaction.join(JOURNAL)) {
        Ok(bytes) => serde_json::from_slice(&bytes)?,
        Err(error) if error.kind() == io::ErrorKind::NotFound => {
            return cleanup_for_uninstall(root);
        }
        Err(error) => return Err(error.into()),
    };
    match journal {
        Journal::Fresh => {
            if open_service(root)?.is_some() || root.join(SERVICE).exists() {
                uninstall(&root.join(SERVICE))?;
            }
            // Delete the service image last so interrupted cleanup can use its path.
            for name in [APP, WORKER, SERVICE] {
                let path = root.join(name);
                if checked_path(&path)? {
                    fs::remove_file(path)?;
                }
            }
        }
        Journal::Upgrade { start, running } => {
            let service = open_service(root)?.ok_or("Installed managed service disappeared")?;
            pause(&service)?;
            payload::restore(root, &transaction, move_durable)?;
            if running {
                probe(&service)?;
            }
            start.restore(&service)?;
        }
    }
    commit(&transaction)
}

pub(super) fn apply(root: &Path, installer_component: &Path) -> Result<()> {
    let source = installer_component.parent().ok_or("Missing setup payload directory")?;
    let transaction = transaction_path(root)?;
    let service = open_service(root)?;
    let journal = if let Some(service) = &service {
        let status = service.query_status()?.current_state;
        if !matches!(status, ServiceState::Running | ServiceState::Stopped) {
            return Err("Wait for the Windows service to finish its current operation".into());
        }
        Journal::Upgrade { start: Start::read(service)?, running: status == ServiceState::Running }
    } else {
        for name in PAYLOAD.into_iter().chain(["MachineState"]) {
            if checked_path(&root.join(name))? {
                return Err("Existing files have no matching managed service registration".into());
            }
        }
        Journal::Fresh
    };
    fs::create_dir(&transaction)?;
    // Copy/flush both generations before stopping the service. An allocation
    // failure here leaves the running installation untouched.
    payload::stage(root, source, &transaction, service.is_some(), payload::snapshot)?;
    verify::candidate(root, &transaction, installer_component, service.is_some())?;
    let mut pending = File::create(transaction.join("write.json"))?;
    serde_json::to_writer(&mut pending, &journal)?;
    pending.flush()?;
    pending.sync_all()?;
    drop(pending);
    move_durable(&transaction.join("write.json"), &transaction.join(JOURNAL))?;

    let switched = (|| {
        // The unattended host runs from the desktop entry; it returns when this closure ends.
        let _unattended = quietdesk_windows::managed::pause_unattended()?;
        if let Some(service) = &service {
            pause(service)?;
        }
        for name in [SERVICE, WORKER] {
            payload::publish(root, &transaction, name, move_durable)?;
        }
        if let Some(service) = &service {
            probe(service)?;
        } else {
            install(&root.join(SERVICE))?;
        }
        // This is the public desktop entry and is replaced only after the new
        // service has opened its state and passed the SCM health probe.
        payload::publish(root, &transaction, APP, move_durable)?;
        if let (Some(service), Journal::Upgrade { start, running }) = (&service, &journal) {
            if !running {
                pause(service)?;
            }
            start.restore(service)?;
        }
        commit(&transaction)
    })();

    if let Err(error) = switched {
        drop(service);
        return match recover(root) {
            Ok(()) => Err(error),
            Err(recovery) => Err(format!("Update failed: {error}. Recovery pending: {recovery}").into()),
        };
    }
    Ok(())
}
