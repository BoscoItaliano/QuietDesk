use super::chrome::MENU_PORT_MAPPING;
use super::{Canvas, GWLP_USERDATA, GetWindowLongPtrW, HWND, WPARAM};
use crate::win::util::wide;
use quietdesk_core::messages::{RemoteDesktopAction, TypeTextRequest};
use quietdesk_core::viewer::ViewerCommand;
use std::sync::Arc;
use windows::Win32::Foundation::{HINSTANCE, LPARAM};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

pub(super) const TYPE_TEXT: usize = 120;
pub(super) const CANCEL_TYPING: usize = 121;
pub(super) const DESKTOP: [(usize, RemoteDesktopAction, &str); 7] = [
    (122, RemoteDesktopAction::PreviousSpace, "上一个远端桌面"),
    (123, RemoteDesktopAction::NextSpace, "下一个远端桌面"),
    (124, RemoteDesktopAction::MissionControl, "查看远端窗口"),
    (125, RemoteDesktopAction::ShowDesktop, "显示远端桌面"),
    (126, RemoteDesktopAction::LockScreen, "锁定远端桌面"),
    (127, RemoteDesktopAction::RestartSystem, "重启远端设备"),
    (128, RemoteDesktopAction::ShutDownSystem, "关闭远端设备"),
];

#[derive(Default)]
pub(super) struct Tools {
    pub(super) typing: bool,
    pub(super) desktop: [bool; DESKTOP.len()],
    pending_typing: bool,
    cancelling: bool,
    pending_desktop: Option<usize>,
}

impl Tools {
    pub(super) fn unconfirmed_on_disconnect(&self) -> Option<&'static str> {
        self.pending_desktop.map(|index| DESKTOP[index].2).or(self.pending_typing.then_some("模拟键入"))
    }
}

impl Canvas {
    fn tools_unavailable(&self) -> Option<&'static str> {
        if !self.connected || !self.current_generation() || self.closing {
            Some("会话未连接")
        } else if !self.can_control {
            Some("被控端未开放控制")
        } else if self.view_only {
            Some("当前会话为仅观看模式")
        } else if self.paused || self.pending_pause.is_some() {
            Some("会话已暂停或正在切换暂停状态")
        } else {
            None
        }
    }

    fn tool_unavailable(&self, id: usize) -> Option<&'static str> {
        self.tools_unavailable().or_else(|| {
            if id == TYPE_TEXT {
                return if !self.session_tools.typing {
                    Some("被控端不支持")
                } else if self.session_tools.pending_typing {
                    Some("正在等待键入结果")
                } else {
                    None
                };
            }
            let index = DESKTOP.iter().position(|&(item, _, _)| item == id)?;
            if !self.session_tools.desktop[index] {
                Some("被控端不支持")
            } else if self.session_tools.pending_desktop.is_some() {
                Some("正在等待动作结果")
            } else {
                None
            }
        })
    }

    pub(super) fn refresh_tools(&self) {
        let mapping_reason = if !self.connected || !self.current_generation() || self.closing {
            Some("会话未连接")
        } else if self.account_tools().is_none() {
            Some("当前线路未提供映射")
        } else {
            None
        };
        self.chrome.set_tool(MENU_PORT_MAPPING, "TCP 端口映射…", mapping_reason);
        self.chrome.set_tool(TYPE_TEXT, "模拟键入…", self.tool_unavailable(TYPE_TEXT));
        for (id, _, label) in DESKTOP {
            self.chrome.set_tool(id, label, self.tool_unavailable(id));
        }
        let reason = if self.session_tools.cancelling {
            Some("已请求取消")
        } else if !self.session_tools.pending_typing || !self.connected || !self.current_generation() {
            Some("没有待完成的键入")
        } else {
            None
        };
        self.chrome.set_tool(CANCEL_TYPING, "取消模拟键入", reason);
    }

    pub(super) fn typing_result(&mut self, result: quietdesk_core::messages::TypeTextResult) {
        self.session_tools.pending_typing = false;
        self.session_tools.cancelling = false;
        self.set_status(&if let Some(error) = result.error {
            if result.typed_count == 0 {
                format!("模拟键入：{error}")
            } else {
                format!("模拟键入未完成，已键入 {} 字符：{error}", result.typed_count)
            }
        } else if result.cancelled {
            format!("模拟键入已取消，已键入 {} 字符", result.typed_count)
        } else {
            format!("远端已键入 {} 字符", result.typed_count)
        });
    }

    pub(super) fn desktop_result(&mut self, result: quietdesk_core::messages::DesktopActionResult) {
        let Some(index) = self.session_tools.pending_desktop.take() else { return };
        let (_, action, label) = DESKTOP[index];
        self.set_status(&if let Some(error) = result.error {
            let error: String = error.chars().filter(|c| !c.is_control()).take(240).collect();
            format!("{label}：{error}")
        } else if action.is_power_action() {
            format!("{label}：被控端已确认提交")
        } else {
            format!("{label}：被控端已确认")
        });
    }
}

pub(super) unsafe fn command(window: HWND, canvas: *mut Canvas, id: usize) -> bool {
    if id == CANCEL_TYPING {
        let canvas = unsafe { &mut *canvas };
        if canvas.current_generation() && canvas.connected && canvas.session_tools.pending_typing && !canvas.session_tools.cancelling {
            canvas.send(ViewerCommand::CancelTypeText);
            canvas.session_tools.cancelling = true;
            canvas.set_status("已请求取消模拟键入，等待被控端确认");
        }
        return true;
    }
    let desktop = DESKTOP.iter().position(|&(item, _, _)| item == id);
    if id != TYPE_TEXT && desktop.is_none() {
        return false;
    }

    let (mailbox, generation, name) = unsafe {
        let canvas = &mut *canvas;
        if let Some(reason) = canvas.tool_unavailable(id) {
            canvas.set_status(reason);
            return true;
        }
        canvas.release();
        (canvas.mailbox.clone(), canvas.generation, canvas.name.replace(char::is_control, " "))
    };
    let command = if let Some(index) = desktop {
        let (_, action, label) = DESKTOP[index];
        let confirmed = if action.is_power_action() { confirm_power(window, &name, label, action) } else { Ok(true) };
        confirmed.map(|yes| yes.then_some(ViewerCommand::DesktopAction(action)))
    } else {
        typing_dialog(window).map(|text| text.map(|text| ViewerCommand::TypeText { text, submit_return: false }))
    };

    // Modal dialogs dispatch session events. Re-read the window and session before sending.
    let current = unsafe { GetWindowLongPtrW(window, GWLP_USERDATA) as *mut Canvas };
    if current != canvas {
        return true;
    }
    let canvas = unsafe { &mut *current };
    if !Arc::ptr_eq(&mailbox, &canvas.mailbox) || canvas.generation != generation {
        return true;
    }
    let command = match command {
        Ok(command) => command,
        Err(error) => {
            canvas.set_status(&format!("无法打开操作窗口：{error}"));
            return true;
        }
    };
    if let Some(command) = command {
        if let Some(reason) = canvas.tool_unavailable(id) {
            canvas.set_status(reason);
            return true;
        }
        canvas.send(command);
        if let Some(index) = desktop {
            canvas.session_tools.pending_desktop = Some(index);
            canvas.set_status("正在等待远端动作回执…");
        } else {
            canvas.session_tools.pending_typing = true;
            canvas.set_status("正在等待模拟键入回执…");
        }
    } else {
        canvas.set_status("操作已取消");
    }
    true
}

fn power_warning(action: RemoteDesktopAction) -> &'static str {
    match action {
        RemoteDesktopAction::RestartSystem | RemoteDesktopAction::ShutDownSystem => {
            "会话会断开，远端电脑上未保存的内容可能丢失。被控端是 Windows 时，阻止关机的程序会被强制关闭。"
        }
        _ => "会话可能断开，远端未保存的工作可能受到影响。",
    }
}

fn confirm_power(parent: HWND, name: &str, label: &str, action: RemoteDesktopAction) -> windows::core::Result<bool> {
    let prompt = wide(&format!("要对「{name}」执行“{label}”吗？{}", power_warning(action)));
    let answer = unsafe { MessageBoxW(Some(parent), PCWSTR(prompt.as_ptr()), w!("确认远端电源操作"), MB_YESNO | MB_DEFBUTTON2 | MB_ICONWARNING) };
    if answer.0 == 0 { Err(windows::core::Error::from_thread()) } else { Ok(answer == IDYES) }
}

fn typing_dialog(parent: HWND) -> windows::core::Result<Option<String>> {
    let mut text = String::new();
    let instance = unsafe { GetModuleHandleW(None) }?;
    let result = unsafe {
        DialogBoxParamW(Some(HINSTANCE(instance.0)), PCWSTR(201usize as _), Some(parent), Some(typing_proc), LPARAM((&mut text as *mut String) as isize))
    };
    if result == -1 { Err(windows::core::Error::from_thread()) } else { Ok((result == IDOK.0 as isize).then_some(text)) }
}

unsafe extern "system" fn typing_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                SendDlgItemMessageW(dialog, 501, EM_SETLIMITTEXT, WPARAM(2048), LPARAM(0));
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let mut buffer = [0u16; 2049];
                let len = GetDlgItemTextW(dialog, 501, &mut buffer) as usize;
                let text = String::from_utf16_lossy(&buffer[..len]);
                match TypeTextRequest::new(&text, false) {
                    Ok(request) => {
                        *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut String) = request.text;
                        let _ = EndDialog(dialog, IDOK.0 as isize);
                    }
                    Err(error) => {
                        let label = wide(&error.to_string());
                        let _ = SetDlgItemTextW(dialog, 502, PCWSTR(label.as_ptr()));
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_restart_and_shutdown_warn_about_forced_closure() {
        assert!(!power_warning(RemoteDesktopAction::LockScreen).contains("强制关闭"));
        for action in [RemoteDesktopAction::RestartSystem, RemoteDesktopAction::ShutDownSystem] {
            let warning = power_warning(action);
            assert!(warning.contains("未保存的内容可能丢失"));
            assert!(warning.contains("被控端是 Windows 时，阻止关机的程序会被强制关闭"));
        }
    }

    #[test]
    #[ignore = "opens a confirmation dialog on an isolated interactive desktop"]
    fn power_confirmation_defaults_to_no_and_returns_cancelled() {
        use windows::Win32::UI::Input::KeyboardAndMouse::{GetActiveWindow, GetFocus};

        unsafe extern "system" fn choose_default(_: HWND, _: u32, timer: usize, _: u32) {
            unsafe {
                let dialog = GetActiveWindow();
                let Ok(no_button) = GetDlgItem(Some(dialog), IDNO.0) else { return };
                let mut text = [0; 64];
                let count = GetWindowTextW(dialog, &mut text) as usize;
                if String::from_utf16_lossy(&text[..count]) != "确认远端电源操作" {
                    return;
                }
                let _ = KillTimer(None, timer);
                let id = if GetFocus() == no_button { IDNO } else { IDYES };
                let _ = PostMessageW(Some(dialog), WM_COMMAND, WPARAM(id.0 as usize), LPARAM(0));
            }
        }

        // This only opens the confirmation dialog. The test never queues a session command.
        let timer = unsafe { SetTimer(None, 0, 100, Some(choose_default)) };
        assert_ne!(timer, 0);
        let result = confirm_power(HWND::default(), "SYNTHETIC", "重启远端设备", RemoteDesktopAction::RestartSystem);
        let _ = unsafe { KillTimer(None, timer) };
        assert!(!result.unwrap());
    }
}
