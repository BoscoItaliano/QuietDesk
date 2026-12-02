use super::{account_id_ui::pick_option, settings, util::wide};
use quietdesk_core::outbound_proxy::{self, Profile, Scope};
use serde_json::{Map, Value, json};
use windows::Win32::Foundation::{HWND, LPARAM, WPARAM};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

pub(super) fn install(settings: &settings::Settings) {
    let profiles: Map<_, _> = settings
        .outbound_proxies
        .iter()
        .map(|(scope, sealed)| {
            let profile = settings::unprotect(sealed).and_then(|value| serde_json::from_str(&value).ok()).unwrap_or(Value::Null);
            (scope.clone(), profile)
        })
        .collect();
    outbound_proxy::configure(&Value::Object(profiles));
}

pub(super) fn edit(parent: HWND, settings: &mut settings::Settings) -> Result<bool, String> {
    let labels = ["账号控制面", "应用中继", "设备直连"];
    let states = Scope::ALL.map(|scope| if settings.outbound_proxies.contains_key(scope.id()) { "必经代理" } else { "原有线路" });
    let scopes = std::array::from_fn::<_, 3, _>(|index| format!("{} · {}", labels[index], states[index]));
    let options = scopes.each_ref().map(String::as_str);
    let Some(index) = pick_option(parent, w!("出站代理"), w!("选择设置范围"), &options) else { return Ok(false) };
    let scope = Scope::ALL[index].id().to_owned();
    let Some(mode) =
        pick_option(parent, w!("出站代理"), w!("目标域名由代理解析。请使用可信的代理和网络。"), &["使用原有线路", "必经 HTTP CONNECT", "必经 SOCKS5"])
    else {
        return Ok(false);
    };
    let value = if mode == 0 {
        None
    } else {
        let mut form = Form { protocol: if mode == 1 { "connect" } else { "socks5" }, profile: None };
        let module = unsafe { GetModuleHandleW(None) }.map_err(|error| error.to_string())?;
        let code =
            unsafe { DialogBoxParamW(Some(module.into()), PCWSTR(207usize as _), Some(parent), Some(form_proc), LPARAM((&mut form as *mut Form) as isize)) };
        if code == -1 {
            return Err("无法打开代理设置窗口".into());
        }
        let Some(profile) = form.profile else { return Ok(false) };
        let plaintext = serde_json::to_string(&profile).map_err(|_| "无法保存代理配置")?;
        Some(settings::protect(&plaintext).map_err(|_| "无法用 Windows DPAPI 保护代理配置")?)
    };
    let mut updated = settings.clone();
    if let Some(value) = value {
        updated.outbound_proxies.insert(scope, value);
    } else {
        updated.outbound_proxies.remove(&scope);
    }
    updated.save().map_err(|error| error.to_string())?;
    *settings = updated;
    Ok(true)
}

struct Form {
    protocol: &'static str,
    profile: Option<Profile>,
}

unsafe extern "system" fn form_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                let form = &*(lparam.0 as *const Form);
                let title = if form.protocol == "connect" { w!("必经 HTTP CONNECT") } else { w!("必经 SOCKS5") };
                let _ = SetDlgItemTextW(dialog, 510, title);
                for (id, limit) in [(501, 253), (502, 5), (503, 255), (504, 255)] {
                    SendDlgItemMessageW(dialog, id, EM_SETLIMITTEXT, WPARAM(limit), LPARAM(0));
                }
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let form = &mut *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut Form);
                let field = |id| {
                    let mut buffer = [0u16; 256];
                    let length = GetDlgItemTextW(dialog, id, &mut buffer) as usize;
                    String::from_utf16_lossy(&buffer[..length])
                };
                match Profile::parse(json!({
                    "protocol": form.protocol, "host": field(501), "port": field(502).parse::<u16>().ok(),
                    "username": field(503), "password": field(504)
                })) {
                    Ok(profile) => {
                        form.profile = Some(profile);
                        let _ = EndDialog(dialog, IDOK.0 as isize);
                    }
                    Err(error) => {
                        let message = wide(&error.to_string());
                        let _ = SetDlgItemTextW(dialog, 511, PCWSTR(message.as_ptr()));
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
