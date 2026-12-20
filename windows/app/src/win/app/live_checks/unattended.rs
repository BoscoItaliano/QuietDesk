use super::{
    Duration, PairingKey, isolated,
    window::{WindowHost, run_ui_child},
};
use crate::win::workspace;
use windows::Win32::UI::Input::KeyboardAndMouse::IsWindowEnabled;
use windows::Win32::UI::WindowsAndMessaging::*;

#[test]
#[ignore = "requires an isolated Windows desktop and window fixture"]
fn background_page_shows_the_unattended_row() {
    isolated();
    if run_ui_child(Some("zh-CN")) {
        return;
    }
    let mut host =
        WindowHost::launch_ui(&PairingKey::generate().unwrap(), false, "win::app::live_checks::unattended::background_page_shows_the_unattended_row");
    host.send(WM_COMMAND, workspace::NAV_SHARING);
    host.send(WM_COMMAND, workspace::TAB_BACKGROUND);
    unsafe {
        let button = GetDlgItem(host.window(), workspace::MACHINE_UNATTENDED as i32).unwrap();
        let hint = GetDlgItem(host.window(), workspace::UNATTENDED_HINT as i32).unwrap();
        assert!(IsWindowVisible(button).as_bool() && IsWindowVisible(hint).as_bool());
        assert!(!IsWindowEnabled(button).as_bool());
        let mut text = [0u16; 256];
        let len = GetWindowTextW(hint, &mut text) as usize;
        assert_eq!(String::from_utf16_lossy(&text[..len]), "仅在用安装包为所有用户安装到 Program Files 时可用。");
    }
    std::thread::sleep(Duration::from_secs(20));
    host.quit_ui();
}
