mod endpoint;

use self::endpoint::{Service, Target};
use super::util::wide;
use std::ffi::OsString;
use std::os::windows::{ffi::OsStringExt, process::CommandExt};
use std::path::PathBuf;
use std::process::Command;
use windows::Win32::Foundation::{HWND, LPARAM, WPARAM};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::System::SystemInformation::GetSystemDirectoryW;
use windows::Win32::System::Threading::CREATE_NEW_CONSOLE;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::Shell::ShellExecuteW;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

pub(super) fn show(parent: HWND) -> windows::core::Result<()> {
    let instance = unsafe { GetModuleHandleW(None) }?;
    let result = unsafe { DialogBoxParamW(Some(instance.into()), PCWSTR(208usize as _), Some(parent), Some(dialog_proc), LPARAM(0)) };
    if result == -1 { Err(windows::core::Error::from_thread()) } else { Ok(()) }
}

unsafe extern "system" fn dialog_proc(dialog: HWND, message: u32, wparam: WPARAM, _: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                for (id, limit) in [(501, 512), (502, 16), (503, 512)] {
                    SendDlgItemMessageW(dialog, id, EM_SETLIMITTEXT, WPARAM(limit), LPARAM(0));
                }
                for label in [w!("RDP"), w!("VNC"), w!("SSH")] {
                    SendDlgItemMessageW(dialog, 504, CB_ADDSTRING, WPARAM(0), LPARAM(label.as_ptr() as isize));
                }
                SendDlgItemMessageW(dialog, 504, CB_SETCURSEL, WPARAM(0), LPARAM(0));
                update_service_fields(dialog, Service::Rdp);
                1
            }
            WM_COMMAND if wparam.0 as u16 == 504 && (wparam.0 >> 16) as u32 == CBN_SELCHANGE => {
                update_service_fields(dialog, selected_service(dialog));
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let read = |id| {
                    let mut buffer = [0u16; 513];
                    let len = GetDlgItemTextW(dialog, id, &mut buffer) as usize;
                    String::from_utf16_lossy(&buffer[..len])
                };
                match Target::parse(selected_service(dialog), &read(501), &read(502), &read(503)).and_then(|target| open(dialog, &target)) {
                    Ok(()) => {
                        let _ = EndDialog(dialog, IDOK.0 as isize);
                    }
                    Err(message) => {
                        let _ = SetDlgItemTextW(dialog, 506, PCWSTR(wide(message).as_ptr()));
                    }
                }
                1
            }
            WM_CLOSE | WM_COMMAND if message == WM_CLOSE || wparam.0 as u16 == IDCANCEL.0 as u16 => {
                let _ = EndDialog(dialog, IDCANCEL.0 as isize);
                1
            }
            _ => 0,
        }
    }
}

fn selected_service(dialog: HWND) -> Service {
    match unsafe { SendDlgItemMessageW(dialog, 504, CB_GETCURSEL, WPARAM(0), LPARAM(0)).0 } {
        1 => Service::Vnc,
        2 => Service::Ssh,
        _ => Service::Rdp,
    }
}

fn update_service_fields(dialog: HWND, service: Service) {
    let state = if matches!(service, Service::Ssh) { SW_SHOW } else { SW_HIDE };
    for id in [503, 505] {
        if let Ok(control) = unsafe { GetDlgItem(Some(dialog), id) } {
            let _ = unsafe { ShowWindow(control, state) };
        }
    }
    let hint = match service {
        Service::Vnc => w!("请使用支持服务器身份验证的 VNC 配置。传统 VNC 密码无法核对服务器身份。"),
        _ => w!("请在客户端核对服务器身份，再选择凭据。"),
    };
    let _ = unsafe { SetDlgItemTextW(dialog, 506, hint) };
}

fn open(parent: HWND, target: &Target) -> Result<(), &'static str> {
    match target.service {
        Service::Vnc => {
            let url = wide(&format!("vnc://{}", target.authority()));
            let result = unsafe { ShellExecuteW(Some(parent), w!("open"), PCWSTR(url.as_ptr()), PCWSTR::null(), PCWSTR::null(), SW_SHOWNORMAL) };
            if result.0 as isize > 32 { Ok(()) } else { Err("无法打开 VNC 客户端。请确认已安装支持 vnc:// 的客户端。") }
        }
        Service::Rdp => {
            let path = system_program("mstsc.exe")?;
            Command::new(path).arg(format!("/v:{}", target.authority())).arg("/public").spawn().map(|_| ()).map_err(|_| "无法打开 Windows 远程桌面连接。")
        }
        Service::Ssh => {
            let path = system_program(r"OpenSSH\ssh.exe")?;
            let mut command = Command::new(path);
            command
                .creation_flags(CREATE_NEW_CONSOLE.0)
                .args(["-o", "StrictHostKeyChecking=ask", "-o", "PermitLocalCommand=no", "-o", "RemoteCommand=none", "-p"])
                .arg(target.port.to_string());
            if let Some(user) = &target.user {
                command.arg("-l").arg(user);
            }
            command.arg("--").arg(&target.host).spawn().map(|_| ()).map_err(|_| "无法打开 OpenSSH。请确认已安装 Windows OpenSSH 客户端。")
        }
    }
}

pub(super) fn windows_login(address: std::net::SocketAddrV4) -> Result<(), &'static str> {
    Command::new(system_program("mstsc.exe")?)
        .arg(format!("/v:{address}"))
        .args(["/public", "/prompt"])
        .spawn()
        .map(|_| ())
        .map_err(|_| "无法打开 Windows 远程桌面连接。请检查是否已安装系统客户端。")
}

fn system_program(relative: &str) -> Result<PathBuf, &'static str> {
    let mut buffer = [0u16; 260];
    let len = unsafe { GetSystemDirectoryW(Some(&mut buffer)) } as usize;
    if len == 0 || len >= buffer.len() {
        return Err("无法定位 Windows 系统目录。");
    }
    Ok(PathBuf::from(OsString::from_wide(&buffer[..len])).join(relative))
}
