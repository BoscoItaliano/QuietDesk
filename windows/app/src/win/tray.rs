//! The main window owns the notification icon and the desktop's single running copy.
use super::localization::Message as L;
use super::util::wide;
use std::cell::Cell;
use windows::Win32::Foundation::*;
use windows::Win32::System::Threading::{CreateMutexExW, MUTEX_MODIFY_STATE, ReleaseMutex, SYNCHRONIZATION_SYNCHRONIZE, WaitForSingleObject};
use windows::Win32::UI::Shell::{
    NIF_ICON, NIF_MESSAGE, NIF_SHOWTIP, NIF_TIP, NIM_ADD, NIM_DELETE, NIM_MODIFY, NIM_SETVERSION, NIN_SELECT, NOTIFYICON_VERSION_4, NOTIFYICONDATAW,
    Shell_NotifyIconW,
};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

pub(super) const CALLBACK: u32 = WM_APP + 60;
pub(super) const REOPEN: u32 = WM_APP + 61;
pub(super) const EXIT: usize = 0x1f10;
const OPEN: usize = 1;
const NIN_KEYSELECT: u32 = NIN_SELECT | 1;

pub(super) struct Instance(HANDLE);

impl Instance {
    pub fn acquire(class_name: &str, background: bool) -> windows::core::Result<Option<Self>> {
        let name = wide(&format!("Local\\{class_name}"));
        let class_name = wide(class_name);
        let class = PCWSTR(class_name.as_ptr());
        let access = SYNCHRONIZATION_SYNCHRONIZE | MUTEX_MODIFY_STATE;
        let restart = std::env::args_os().nth(1).is_some_and(|arg| arg == "--quietdesk-admin-restart") && super::inject::is_process_elevated();
        unsafe {
            // A UAC relaunch must wait for the previous UI and its helpers to finish shutting down.
            let mutex = match CreateMutexExW(None, PCWSTR(name.as_ptr()), 0, access.0) {
                Ok(mutex) => mutex,
                Err(error) if error.code() == ERROR_ACCESS_DENIED.to_hresult() && FindWindowW(class, None).is_ok() => {
                    if !background {
                        Self::activate(class);
                    }
                    return Ok(None);
                }
                Err(error) => return Err(error),
            };
            for _ in 0..100 {
                match WaitForSingleObject(mutex, if restart { 30_000 } else { 0 }) {
                    WAIT_OBJECT_0 | WAIT_ABANDONED => return Ok(Some(Self(mutex))),
                    WAIT_TIMEOUT if background || Self::activate(class) || restart => break,
                    WAIT_TIMEOUT => std::thread::sleep(std::time::Duration::from_millis(50)),
                    _ => {
                        let error = windows::core::Error::from_thread();
                        let _ = CloseHandle(mutex);
                        return Err(error);
                    }
                }
            }
            let _ = CloseHandle(mutex);
        }
        Ok(None)
    }

    fn activate(class: PCWSTR) -> bool {
        unsafe {
            let Ok(window) = FindWindowW(class, None) else { return false };
            let mut pid = 0;
            GetWindowThreadProcessId(window, Some(&mut pid));
            let _ = AllowSetForegroundWindow(pid);
            if PostMessageW(Some(window), REOPEN, WPARAM(0), LPARAM(0)).is_err() {
                let _ = ShowWindowAsync(window, SW_RESTORE);
                let _ = SetForegroundWindow(window);
            }
            true
        }
    }
}

impl Drop for Instance {
    fn drop(&mut self) {
        unsafe {
            let _ = ReleaseMutex(self.0);
            let _ = CloseHandle(self.0);
        }
    }
}

pub(super) struct Tray {
    window: HWND,
    icon: HICON,
    taskbar_created: u32,
    displayed: Cell<Option<bool>>,
}

impl Tray {
    pub fn new(window: HWND, icon: HICON) -> Self {
        unsafe {
            // Keep an explicit exit command available even if Explorer is unavailable.
            let menu = GetSystemMenu(window, false);
            let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
            let _ = AppendMenuW(menu, MF_STRING, EXIT, L::quit_app.wide());
            Self { window, icon, taskbar_created: RegisterWindowMessageW(w!("TaskbarCreated")), displayed: Cell::new(None) }
        }
    }

    pub fn explorer_restarted(&self, message: u32) -> bool {
        if message != 0 && message == self.taskbar_created {
            self.displayed.set(None);
            return true;
        }
        false
    }

    fn data(&self) -> NOTIFYICONDATAW {
        NOTIFYICONDATAW { cbSize: size_of::<NOTIFYICONDATAW>() as u32, hWnd: self.window, uID: 1, ..Default::default() }
    }

    pub fn refresh(&self, sharing: bool) -> bool {
        if self.displayed.get() == Some(sharing) {
            return true;
        }
        let mut data = self.data();
        data.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP | NIF_SHOWTIP;
        data.uCallbackMessage = CALLBACK;
        data.hIcon = self.icon;
        let status = if sharing { L::sharing_on } else { L::share_inactive };
        let tip = wide(&format!("QuietDesk · {}", status.text()));
        data.szTip[..tip.len()].copy_from_slice(&tip);
        unsafe {
            if !Shell_NotifyIconW(NIM_MODIFY, &data).as_bool() {
                if !Shell_NotifyIconW(NIM_ADD, &data).as_bool() {
                    self.displayed.set(None);
                    return false;
                }
                data.Anonymous.uVersion = NOTIFYICON_VERSION_4;
                let _ = Shell_NotifyIconW(NIM_SETVERSION, &data);
            }
        }
        self.displayed.set(Some(sharing));
        true
    }

    pub fn remove(&self) {
        if self.displayed.take().is_some() {
            let _ = unsafe { Shell_NotifyIconW(NIM_DELETE, &self.data()) };
        }
    }

    pub fn hide(&self) {
        let command = if self.displayed.get().is_some() { SW_HIDE } else { SW_SHOWMINNOACTIVE };
        let _ = unsafe { ShowWindow(self.window, command) };
    }

    pub fn open(&self) {
        unsafe {
            let command = if IsIconic(self.window).as_bool() { SW_RESTORE } else { SW_SHOW };
            let _ = ShowWindow(self.window, command);
            let _ = SetForegroundWindow(GetLastActivePopup(self.window));
        }
    }

    pub fn click(&self, event: LPARAM) {
        match event.0 as u16 as u32 {
            NIN_SELECT | NIN_KEYSELECT | WM_LBUTTONUP => self.open(),
            WM_CONTEXTMENU | WM_RBUTTONUP => self.menu(),
            _ => {}
        }
    }

    fn menu(&self) {
        unsafe {
            let Ok(menu) = CreatePopupMenu() else { return };
            let mut point = POINT::default();
            let _ = GetCursorPos(&mut point);
            let _ = AppendMenuW(menu, MF_STRING, OPEN, L::open_app.wide());
            let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
            let _ = AppendMenuW(menu, MF_STRING, EXIT, L::quit_app.wide());
            let _ = SetForegroundWindow(self.window);
            let action = TrackPopupMenu(menu, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON, point.x, point.y, None, self.window, None);
            let _ = DestroyMenu(menu);
            let _ = PostMessageW(Some(self.window), WM_NULL, WPARAM(0), LPARAM(0));
            match action.0 as usize {
                OPEN => self.open(),
                EXIT => PostQuitMessage(0),
                _ => {}
            }
        }
    }
}
