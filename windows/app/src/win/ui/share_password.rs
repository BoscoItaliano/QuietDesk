use super::*;
use crate::win::share_password::{scope, seal};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;

impl Main {
    pub(super) fn refresh_share_password(&self) {
        let member = self.account.get().and_then(|a| a.current_snapshot()).and_then(|snapshot| snapshot.membership());
        let active = member.as_ref().is_some_and(|owner| self.settings.share_passwords.contains_key(&scope(owner)));
        self.set_text(SHARE_PASSWORD, if active { L::share_pin_active } else { L::share_pin_setup }.text());
        let _ = unsafe { EnableWindow(self.item(SHARE_PASSWORD), !self.account_ui.dirty) };
    }

    pub(super) fn edit_share_password(&mut self) {
        let Some(state) = self.account.get().and_then(|a| a.current_snapshot()).filter(|s| s.membership().is_some()) else {
            return self.alert("请先登录 QuietDesk 账号。共享密码只对当前账号的直连生效。");
        };
        let Some(member) = state.membership() else { return };
        let activity = self.host_activity.clone();
        let Some(_local) = activity.begin_account_consent() else {
            return self.alert("请先结束本机被控会话，再在本机设置共享密码。");
        };
        let desktop = DesktopLease::acquire();
        if self.account_ui.dirty || desktop.initial_status().is_err() {
            return self.alert("请在本机 Windows 桌面设置，等待其他账号操作完成。");
        }
        let owner = scope(&member);
        let active = self.settings.share_passwords.contains_key(&owner);
        let mode = if !state.settings.account_direct {
            L::share_pin_direct_off
        } else if state.settings.confirm_account_direct {
            L::share_pin_confirm
        } else {
            L::share_pin_automatic
        };
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = prompt(self.window, active, mode);
        self.modal_prompt_open.store(false, Ordering::Release);
        let next = match result {
            Some(Change::Set(mut digits)) => {
                let value = seal(std::str::from_utf8(&digits).unwrap_or_default(), &owner);
                digits.fill(0);
                let Some(value) = value else { return self.alert("无法加密保存共享密码。原设置未更改。") };
                Some(value)
            }
            Some(Change::Remove) if active && self.confirm_account_action(L::share_pin_warning.text()) => None,
            _ => return,
        };
        if desktop.check().is_err()
            || !self.account.get().and_then(|a| a.current_snapshot()).is_some_and(|s| {
                s.membership().as_ref() == Some(&member)
                    && s.directory_epoch == state.directory_epoch
                    && s.helper_generation == state.helper_generation
                    && s.settings.account_direct == state.settings.account_direct
                    && s.settings.confirm_account_direct == state.settings.confirm_account_direct
            })
        {
            return self.alert("账号、桌面或直连设置已变化。请重新确认。");
        }
        let previous = self.settings.share_passwords.clone();
        match next {
            Some(value) => {
                self.settings.share_passwords.insert(owner, value);
            }
            None => {
                self.settings.share_passwords.remove(&owner);
            }
        }
        if let Err(error) = self.settings.save() {
            self.settings.share_passwords = previous;
            return self.alert(&error.to_string());
        }
        self.account.share_passwords().replace(&self.settings.share_passwords);
        self.refresh_share_password();
    }
}

impl Main {
    /// Turns sign-in screen access on or off. An administrator approves either change.
    pub(super) fn configure_unattended(&mut self) {
        use crate::managed::{Ownership, unattended_owner};
        use quietdesk_core::account::AccountBridge;
        // Check before asking the account to issue a machine enrollment link.
        let enabled = match unattended_owner() {
            Ok(Ownership::Current) => true,
            Ok(Ownership::Missing) => false,
            Ok(Ownership::Other) => return self.alert(L::boot_other.text()),
            Err(_) => return self.alert(L::boot_unknown.text()),
        };
        if enabled {
            if self.confirm_account_action("停用开机无人值守？本机将从账号设备中移除，重启后需有人登录 Windows 才能连接。")
                && !crate::win::unattended::request_disable(self.window)
            {
                self.alert("未能停用开机无人值守。请由本机管理员确认 Windows 授权。");
            }
            return;
        }
        let Some(account) = self.account.get().filter(|account| account.current_snapshot().is_some_and(|state| state.membership().is_some())) else {
            return self.alert("请先登录 QuietDesk 账号。开机无人值守只接受该账号下的设备。");
        };
        if !self.confirm_account_action(
            "启用后，本机开机即可被当前账号的其他设备连接，包括 Windows 登录界面和锁屏。\n\n连接需要输入接下来设置的六位无人值守密码；QuietDesk 不保存也不代填 Windows 密码。继续吗？",
        ) {
            return;
        }
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = prompt(self.window, false, L::share_pin_automatic);
        self.modal_prompt_open.store(false, Ordering::Release);
        let Some(Change::Set(mut digits)) = result else { return };
        // The link enrolls this computer as its own device of the same account.
        let enabled = account.request("account.enroll.createLink", serde_json::json!({})).ok().is_some_and(|reply| {
            reply["link"]
                .as_str()
                .is_some_and(|link| crate::win::unattended::request_enable(self.window, link, std::str::from_utf8(&digits).unwrap_or_default()))
        });
        digits.fill(0);
        self.alert(if enabled {
            "开机无人值守已启用。"
        } else {
            "未能启用开机无人值守。请确认账号在线，并由本机管理员确认 Windows 授权。"
        });
    }
}

enum Change {
    Set([u8; 6]),
    Remove,
}

struct Form {
    active: bool,
    mode: L,
    result: Option<Change>,
}

fn prompt(parent: HWND, active: bool, mode: L) -> Option<Change> {
    let instance = unsafe { GetModuleHandleW(None) }.ok()?;
    let mut form = Form { active, mode, result: None };
    unsafe {
        DialogBoxParamW(Some(instance.into()), PCWSTR(211usize as _), Some(parent), Some(procedure), LPARAM(std::ptr::from_mut(&mut form) as isize));
    }
    form.result
}

fn matching(first: &[u16], second: &[u16]) -> Option<[u8; 6]> {
    if first.len() == 6 && first == second && first.iter().all(|digit| (48..=57).contains(digit)) {
        Some(std::array::from_fn(|i| first[i] as u8))
    } else {
        None
    }
}

unsafe extern "system" fn procedure(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        if message == WM_INITDIALOG {
            SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
            let form = &*(lparam.0 as *const Form);
            let _ = SetWindowTextW(dialog, L::share_pin_title.wide());
            for (id, label) in [
                (501, L::share_pin_explain),
                (502, form.mode),
                (503, L::share_pin_new),
                (505, L::share_pin_repeat),
                (508, L::share_pin_remove),
                (IDOK.0, L::share_pin_save),
                (IDCANCEL.0, L::cancel),
            ] {
                let _ = SetDlgItemTextW(dialog, id, label.wide());
            }
            for id in [504, 506] {
                SendDlgItemMessageW(dialog, id, EM_SETLIMITTEXT, WPARAM(6), LPARAM(0));
            }
            if let Ok(remove) = GetDlgItem(Some(dialog), 508) {
                let _ = EnableWindow(remove, form.active);
            }
            return 1;
        }
        let id = wparam.0 as u16 as i32;
        if message == WM_CLOSE || message == WM_COMMAND && id == IDCANCEL.0 {
            let _ = EndDialog(dialog, IDCANCEL.0 as isize);
            return 1;
        }
        if message != WM_COMMAND {
            return 0;
        }
        let form = GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut Form;
        if form.is_null() {
            return 0;
        }
        if id == 508 && (*form).active {
            (*form).result = Some(Change::Remove);
            let _ = EndDialog(dialog, 508);
            return 1;
        }
        if id == IDOK.0 || matches!(id, 504 | 506) && (wparam.0 >> 16) as u32 == EN_CHANGE {
            let mut first = [0u16; 7];
            let mut second = [0u16; 7];
            let a = GetDlgItemTextW(dialog, 504, &mut first) as usize;
            let b = GetDlgItemTextW(dialog, 506, &mut second) as usize;
            let result = matching(&first[..a], &second[..b]);
            first.fill(0);
            second.fill(0);
            if let Ok(save) = GetDlgItem(Some(dialog), IDOK.0) {
                let _ = EnableWindow(save, result.is_some());
            }
            let message = if result.is_none() && b == 6 { L::share_pin_mismatch.wide() } else { w!("") };
            let _ = SetDlgItemTextW(dialog, 507, message);
            if id == IDOK.0
                && let Some(digits) = result
            {
                (*form).result = Some(Change::Set(digits));
                let _ = EndDialog(dialog, IDOK.0 as isize);
            }
            return 1;
        }
        0
    }
}

#[test]
fn share_password_requires_two_matching_ascii_entries() {
    let pin = [48, 50, 51, 52, 48, 56];
    assert!(matching(&pin, &pin).is_some());
    assert!(matching(&pin[..5], &pin).is_none());
    assert!(matching(&pin, &[48; 6]).is_none());
    assert!(matching(&[0xff12; 6], &[0xff12; 6]).is_none());
}
