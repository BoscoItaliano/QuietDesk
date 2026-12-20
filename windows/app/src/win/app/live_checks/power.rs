use super::{Duration, PairingKey, isolated, window::WindowHost};
use crate::settings_layout::{SettingsTab, tab_bar_rects};
use crate::win::{ui, workspace};
use std::thread::sleep;
use std::time::{SystemTime, UNIX_EPOCH};
use windows::Win32::Foundation::{LPARAM, RECT, WPARAM};
use windows::Win32::UI::HiDpi::GetDpiForWindow;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::w;

fn phase(name: &str) {
    println!("QD_POWER phase={name} unix_ms={}", SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_millis());
}

#[test]
#[ignore]
fn sharing_holds_a_system_power_request() {
    isolated();
    let mut host = WindowHost::launch(&PairingKey::generate().unwrap());
    phase("sharing");
    sleep(Duration::from_secs(25));
    host.send(WM_COMMAND, workspace::SHARE);
    phase("stopped");
    sleep(Duration::from_secs(15));
    host.quit();
    phase("quit");
    let lines = host.log_lines("host system power request ");
    assert_eq!(lines.len(), 2, "{lines:?}");
    assert!(lines[0].contains("request held sharing=true") && lines[1].contains("request cleared sharing=false"), "{lines:?}");
}

#[test]
#[ignore]
fn settings_page_shows_the_sleep_toggle() {
    isolated();
    let mut host = WindowHost::launch(&PairingKey::generate().unwrap());
    host.send(WM_COMMAND, ui::OPEN_SETTINGS_WINDOW);
    unsafe {
        let window = FindWindowW(w!("QuietDeskSettingsWindow"), None).unwrap();
        let mut pid = 0;
        GetWindowThreadProcessId(window, Some(&mut pid));
        assert_eq!(pid, host.pid());
        let mut client = RECT::default();
        GetClientRect(window, &mut client).unwrap();
        let (x, y) = tab_bar_rects(client.right, GetDpiForWindow(window))[SettingsTab::Security as usize].center();
        let point = LPARAM(((y << 16) | x) as isize);
        let result = SendMessageTimeoutW(window, WM_LBUTTONDOWN, WPARAM(1), point, SMTO_ABORTIFHUNG | SMTO_ERRORONEXIT, 5000, None);
        assert_ne!(result.0, 0);
    }
    sleep(Duration::from_secs(20));
    host.finish();
}
