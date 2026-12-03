use quietdesk_core::error::{DeskError, Result};
use std::ffi::OsString;
use std::fs::{File, OpenOptions};
use std::io::{self, Read, Seek, SeekFrom};
use std::os::windows::ffi::{OsStrExt, OsStringExt};
use std::os::windows::fs::OpenOptionsExt;
use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
use std::path::{Component, Path, PathBuf, Prefix};
use windows::Win32::Foundation::{HANDLE, HWND, WAIT_TIMEOUT};
use windows::Win32::Storage::FileSystem::{BY_HANDLE_FILE_INFORMATION, FILE_SHARE_READ, GetDriveTypeW, GetFileInformationByHandle};
use windows::Win32::System::Threading::{
    CREATE_SUSPENDED, CreateProcessW, PROCESS_INFORMATION, PROCESS_NAME_WIN32, QueryFullProcessImageNameW, ResumeThread, STARTUPINFOW, TerminateProcess,
    WaitForSingleObject,
};
use windows::Win32::UI::Controls::Dialogs::*;
use windows::core::{PCWSTR, PWSTR, w};

const DRIVE_FIXED: u32 = 3;

pub(super) struct LocalApplication {
    path: PathBuf,
    _image: File,
    identity: (u32, u64),
}

pub(super) struct LaunchedApplication {
    process: OwnedHandle,
    pid: u32,
}

impl LaunchedApplication {
    pub(super) fn owns(&self, pid: u32) -> bool {
        pid == self.pid && self.running()
    }

    pub(super) fn running(&self) -> bool {
        unsafe { WaitForSingleObject(HANDLE(self.process.as_raw_handle()), 0) == WAIT_TIMEOUT }
    }
}

pub(super) fn pick(owner: HWND) -> Result<Option<PathBuf>> {
    let mut path = vec![0; 32768];
    let mut dialog = OPENFILENAMEW {
        lStructSize: size_of::<OPENFILENAMEW>() as u32,
        hwndOwner: owner,
        lpstrFilter: w!("Windows 应用 (*.exe)\0*.exe\0"),
        lpstrFile: PWSTR(path.as_mut_ptr()),
        nMaxFile: path.len() as u32,
        lpstrTitle: w!("登记本机应用"),
        Flags: OFN_EXPLORER | OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR | OFN_NODEREFERENCELINKS,
        ..Default::default()
    };
    if unsafe { GetOpenFileNameW(&mut dialog).as_bool() } {
        let end = path.iter().position(|unit| *unit == 0).unwrap_or(path.len());
        return Ok(Some(PathBuf::from(OsString::from_wide(&path[..end]))));
    }
    if unsafe { CommDlgExtendedError().0 } == 0 { Ok(None) } else { Err(DeskError::platform("无法打开本机应用选择器。")) }
}

fn local_path(path: &Path) -> io::Result<PathBuf> {
    let fixed_drive = |path: &Path| {
        let Some(Component::Prefix(prefix)) = path.components().next() else { return false };
        let (Prefix::Disk(drive) | Prefix::VerbatimDisk(drive)) = prefix.kind() else { return false };
        let root = [u16::from(drive), b':' as u16, b'\\' as u16, 0];
        path.is_absolute() && unsafe { GetDriveTypeW(PCWSTR(root.as_ptr())) } == DRIVE_FIXED
    };
    let invalid = || io::Error::new(io::ErrorKind::InvalidInput, "expected an executable on a local fixed drive");
    if !fixed_drive(path) || !path.extension().is_some_and(|ext| ext.eq_ignore_ascii_case("exe")) {
        return Err(invalid());
    }
    let resolved = path.canonicalize()?;
    if !fixed_drive(&resolved)
        || !resolved.extension().is_some_and(|ext| ext.eq_ignore_ascii_case("exe"))
        || resolved
            .components()
            .any(|part| matches!(part, Component::Normal(name) if name.encode_wide().any(|unit| unit == u16::from(b'"') || unit == u16::from(b':'))))
    {
        return Err(invalid());
    }
    Ok(resolved)
}

fn open_image(path: &Path) -> io::Result<File> {
    // Keep the registered image open without write or delete sharing for the life of the registration.
    OpenOptions::new().read(true).share_mode(FILE_SHARE_READ.0).open(path)
}

fn file_identity(file: &File) -> windows::core::Result<(u32, u64)> {
    let mut info = BY_HANDLE_FILE_INFORMATION::default();
    unsafe { GetFileInformationByHandle(HANDLE(file.as_raw_handle()), &mut info) }?;
    Ok((info.dwVolumeSerialNumber, (u64::from(info.nFileIndexHigh) << 32) | u64::from(info.nFileIndexLow)))
}

fn gui_image(file: &mut File) -> io::Result<bool> {
    let mut dos = [0; 64];
    file.read_exact(&mut dos)?;
    if &dos[..2] != b"MZ" {
        return Ok(false);
    }
    file.seek(SeekFrom::Start(u64::from(u32::from_le_bytes(dos[60..64].try_into().unwrap()))))?;
    let mut pe = [0; 24 + 70];
    file.read_exact(&mut pe)?;
    let characteristics = u16::from_le_bytes([pe[22], pe[23]]);
    Ok(&pe[..4] == b"PE\x00\x00"
        && u16::from_le_bytes([pe[20], pe[21]]) >= 70
        && characteristics & 0x2002 == 0x0002
        && matches!(u16::from_le_bytes([pe[24], pe[25]]), 0x10b | 0x20b)
        && u16::from_le_bytes([pe[92], pe[93]]) == 2) // IMAGE_SUBSYSTEM_WINDOWS_GUI
}

fn wide_path(path: &Path) -> Vec<u16> {
    path.as_os_str().encode_wide().chain([0]).collect()
}

impl LocalApplication {
    pub(super) fn register(path: &Path) -> Result<Self> {
        let invalid = || DeskError::invalid("请选择本机固定磁盘上的 Windows 图形应用（.exe）。");
        let path = local_path(path).map_err(|_| invalid())?;
        let mut image = open_image(&path).map_err(|_| invalid())?;
        if !gui_image(&mut image).unwrap_or(false) {
            return Err(invalid());
        }
        let identity = file_identity(&image).map_err(|_| invalid())?;
        Ok(Self { path, _image: image, identity })
    }

    pub(super) fn path(&self) -> &Path {
        &self.path
    }

    fn matches_image(&self, path: &Path) -> bool {
        local_path(path)
            .is_ok_and(|path| path == self.path && open_image(&path).is_ok_and(|file| file_identity(&file).is_ok_and(|identity| identity == self.identity)))
    }

    pub(super) fn launch(&self) -> Result<LaunchedApplication> {
        let unavailable = || DeskError::platform("无法打开已登记的应用。请结束协助，核对后重新登记。");
        if !self.matches_image(&self.path) {
            return Err(unavailable());
        }
        let path = wide_path(&self.path);
        let quote = u16::from(b'"');
        let mut argv0: Vec<u16> = [quote].into_iter().chain(path[..path.len() - 1].iter().copied()).chain([quote, 0]).collect();
        let directory = wide_path(self.path.parent().unwrap());
        let startup = STARTUPINFOW { cb: size_of::<STARTUPINFOW>() as u32, ..Default::default() };
        let mut created = PROCESS_INFORMATION::default();
        unsafe {
            CreateProcessW(
                PCWSTR(path.as_ptr()),
                Some(PWSTR(argv0.as_mut_ptr())),
                None,
                None,
                false,
                CREATE_SUSPENDED,
                None,
                PCWSTR(directory.as_ptr()),
                &startup,
                &mut created,
            )
        }
        .map_err(|_| unavailable())?;
        let (process, thread) = unsafe { (OwnedHandle::from_raw_handle(created.hProcess.0), OwnedHandle::from_raw_handle(created.hThread.0)) };
        let mut path = vec![0u16; 32768];
        let mut len = path.len() as u32;
        // Verify the native process image before any application code can run.
        let verified = unsafe { QueryFullProcessImageNameW(created.hProcess, PROCESS_NAME_WIN32, PWSTR(path.as_mut_ptr()), &mut len) }.is_ok()
            && self.matches_image(Path::new(&OsString::from_wide(&path[..len as usize])));
        if !verified || unsafe { ResumeThread(HANDLE(thread.as_raw_handle())) } != 1 {
            let _ = unsafe { TerminateProcess(created.hProcess, 1) };
            return Err(unavailable());
        }
        Ok(LaunchedApplication { process, pid: created.dwProcessId })
    }
}
