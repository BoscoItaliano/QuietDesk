use super::account_synced_relay::Node;
use super::util::wide;
use uuid::Uuid;
use windows::Win32::Foundation::HWND;
use windows::Win32::UI::Controls::{
    TASKDIALOG_BUTTON, TASKDIALOGCONFIG, TDCBF_CANCEL_BUTTON, TDF_ALLOW_DIALOG_CANCELLATION, TDF_NO_DEFAULT_RADIO_BUTTON, TaskDialogIndirect,
};
use windows::Win32::UI::WindowsAndMessaging::IDCANCEL;
use windows::core::{PCWSTR, w};

const CONNECT: i32 = 410;
const PROBE: i32 = 411;
const TOGGLE_HOST: i32 = 412;
const COPY_DEVICE: i32 = 413;
const FIRST_NODE: i32 = 1000;

pub(super) enum Choice {
    Connect(usize),
    Probe(usize),
    SelectNode,
    ToggleHost,
    CopyDevice,
}

pub(super) fn show(parent: HWND, nodes: &[Node], host_enabled: bool, device: Option<Uuid>) -> Option<Choice> {
    let content = if nodes.is_empty() {
        "当前没有可用的同步节点。请在账号个人中心添加或启用自托管中继。".into()
    } else {
        let state = if host_enabled { "已开启" } else { "已关闭" };
        let identifier = device.map_or_else(|| "不可用".into(), |id| id.hyphenated().to_string());
        format!("来自账号，只读。\n本机中继设备标识：{identifier}\n被控登记：{state}。登记需要开启共享并设置本机配对码。")
    };
    let content = wide(&content);
    let labels: Vec<_> = nodes.iter().map(|node| wide(&format!("{} · {}", node.name, node.endpoint.address()))).collect();
    let options: Vec<_> =
        labels.iter().enumerate().map(|(i, label)| TASKDIALOG_BUTTON { nButtonID: FIRST_NODE + i as i32, pszButtonText: PCWSTR(label.as_ptr()) }).collect();
    let mut buttons = Vec::new();
    if !nodes.is_empty() {
        buttons.push(TASKDIALOG_BUTTON { nButtonID: CONNECT, pszButtonText: w!("使用所选节点…") });
        buttons.push(TASKDIALOG_BUTTON { nButtonID: PROBE, pszButtonText: w!("测速") });
    }
    if !nodes.is_empty() || host_enabled {
        let text = if host_enabled { w!("关闭被控登记") } else { w!("开启被控登记") };
        buttons.push(TASKDIALOG_BUTTON { nButtonID: TOGGLE_HOST, pszButtonText: text });
    }
    if device.is_some() && !nodes.is_empty() {
        buttons.push(TASKDIALOG_BUTTON { nButtonID: COPY_DEVICE, pszButtonText: w!("复制本机标识") });
    }
    let config = TASKDIALOGCONFIG {
        cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
        hwndParent: parent,
        dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_NO_DEFAULT_RADIO_BUTTON,
        dwCommonButtons: TDCBF_CANCEL_BUTTON,
        pszWindowTitle: w!("QuietDesk · 账号自托管中继"),
        pszMainInstruction: w!("账号自托管中继"),
        pszContent: PCWSTR(content.as_ptr()),
        cButtons: buttons.len() as u32,
        pButtons: buttons.as_ptr(),
        nDefaultButton: IDCANCEL.0,
        cRadioButtons: options.len() as u32,
        pRadioButtons: options.as_ptr(),
        ..Default::default()
    };
    let (mut button, mut selection) = (0, 0);
    unsafe { TaskDialogIndirect(&config, Some(&mut button), Some(&mut selection), None) }.ok()?;
    let selected = usize::try_from(selection - FIRST_NODE).ok().filter(|index| *index < nodes.len());
    match button {
        CONNECT => Some(selected.map_or(Choice::SelectNode, Choice::Connect)),
        PROBE => Some(selected.map_or(Choice::SelectNode, Choice::Probe)),
        TOGGLE_HOST => Some(Choice::ToggleHost),
        COPY_DEVICE => Some(Choice::CopyDevice),
        _ => None,
    }
}

pub(super) fn manual(parent: HWND) -> windows::core::Result<Option<(super::account_synced_relay::Target, quietdesk_core::PairingKey)>> {
    use windows::Win32::Foundation::LPARAM;
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::DialogBoxParamW;

    let mut choice: Option<(super::account_synced_relay::Target, quietdesk_core::PairingKey)> = None;
    let instance = unsafe { GetModuleHandleW(None) }?;
    let result = unsafe {
        DialogBoxParamW(Some(instance.into()), PCWSTR(203usize as _), Some(parent), Some(manual_proc), LPARAM(std::ptr::from_mut(&mut choice) as isize))
    };
    if result == -1 { Err(windows::core::Error::from_thread()) } else { Ok(choice) }
}

unsafe extern "system" fn manual_proc(
    dialog: HWND,
    message: u32,
    wparam: windows::Win32::Foundation::WPARAM,
    lparam: windows::Win32::Foundation::LPARAM,
) -> isize {
    use super::account_synced_relay::Target;
    use quietdesk_core::PairingKey;
    use windows::Win32::Foundation::{LPARAM, WPARAM};
    use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
    use windows::Win32::UI::WindowsAndMessaging::*;

    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                for field in 501..=505 {
                    SendDlgItemMessageW(dialog, field, EM_SETLIMITTEXT, WPARAM(512), LPARAM(0));
                }
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let read = |id| {
                    let mut buffer = [0u16; 513];
                    let len = GetDlgItemTextW(dialog, id, &mut buffer) as usize;
                    String::from_utf16_lossy(&buffer[..len])
                };
                match Target::manual(&read(501), &read(502), &read(503), &read(504)).and_then(|target| PairingKey::parse(&read(505)).map(|key| (target, key))) {
                    Ok(choice) => {
                        *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut Option<(Target, PairingKey)>) = Some(choice);
                        let _ = EndDialog(dialog, IDOK.0 as isize);
                    }
                    Err(error) => {
                        let error = wide(&error.to_string());
                        let _ = SetDlgItemTextW(dialog, 506, PCWSTR(error.as_ptr()));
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
