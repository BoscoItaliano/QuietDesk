//! Standalone 4-tab narrow Settings window (~520 DIP) aligned with the macOS visual style.

use super::settings::Settings;
use super::workspace_style::{
    CaptionButton, FontRole, NavigationIcon, Surface, TextTone, Theme, caption_button_at, caption_button_rects, handle_nccalcsize, hit_test_custom_frame,
};
use std::cell::RefCell;
use std::rc::Rc;
use windows::Win32::Foundation::*;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::HiDpi::{GetDpiForSystem, GetDpiForWindow};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::w;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum SettingsTab {
    General = 0,
    Security = 1,
    Keyboard = 2,
    Network = 3,
}

impl SettingsTab {
    pub const ALL: [Self; 4] = [Self::General, Self::Security, Self::Keyboard, Self::Network];

    pub fn label(self) -> &'static str {
        match self {
            Self::General => "常规",
            Self::Security => "安全",
            Self::Keyboard => "键盘",
            Self::Network => "网络",
        }
    }

    pub fn icon(self) -> NavigationIcon {
        match self {
            Self::General => NavigationIcon::Settings,
            Self::Security => NavigationIcon::Lock,
            Self::Keyboard => NavigationIcon::Keyboard,
            Self::Network => NavigationIcon::Globe,
        }
    }
}

#[derive(Clone)]
pub struct SettingsViewState {
    pub tab: SettingsTab,
    pub auto_launch: bool,
    pub show_network_hud: bool,
    pub clipboard_sync: bool,
    pub auto_update: bool,
    pub auto_share: bool,
    pub default_view_only: bool,
    pub privacy_curtain: bool,
    pub lock_on_disconnect: bool,
    pub forward_system_shortcuts: bool,
    pub caps_forwarding: bool,
    pub receive_dir: String,
    pub version_label: String,
}

impl SettingsViewState {
    pub fn from_settings(settings: &Settings) -> Self {
        Self {
            tab: SettingsTab::General,
            auto_launch: true,
            show_network_hud: settings.show_network_hud,
            clipboard_sync: settings.clipboard,
            auto_update: settings.auto_install_updates || settings.auto_check_updates,
            auto_share: settings.allow_control,
            default_view_only: settings.default_view_only,
            privacy_curtain: settings.privacy_curtain,
            lock_on_disconnect: settings.lock_on_disconnect,
            forward_system_shortcuts: settings.forward_system_shortcuts,
            caps_forwarding: settings.caps_forwarding,
            receive_dir: "C:\\Users\\Administrator\\Downloads".to_string(),
            version_label: format!("当前版本 v{}", env!("QUIETDESK_VERSION")),
        }
    }

    pub fn apply_to(&self, settings: &mut Settings) {
        settings.show_network_hud = self.show_network_hud;
        settings.clipboard = self.clipboard_sync;
        settings.auto_install_updates = self.auto_update;
        settings.allow_control = self.auto_share;
        settings.default_view_only = self.default_view_only;
        settings.privacy_curtain = self.privacy_curtain;
        settings.lock_on_disconnect = self.lock_on_disconnect;
        settings.forward_system_shortcuts = self.forward_system_shortcuts;
        settings.caps_forwarding = self.caps_forwarding;
    }
}

fn draw_text(dc: HDC, theme: &Theme, role: FontRole, tone: TextTone, rect: RECT, text: &str, flags: DRAW_TEXT_FORMAT) {
    let mut wide: Vec<u16> = text.encode_utf16().collect();
    let mut r = rect;
    unsafe {
        let saved = SaveDC(dc);
        SelectObject(dc, theme.font(role).into());
        SetTextColor(dc, theme.color(tone));
        SetBkMode(dc, TRANSPARENT);
        DrawTextW(dc, &mut wide, &mut r, flags | DT_NOPREFIX);
        let _ = RestoreDC(dc, saved);
    }
}

fn draw_text_color(dc: HDC, theme: &Theme, role: FontRole, color: COLORREF, rect: RECT, text: &str, flags: DRAW_TEXT_FORMAT) {
    let mut wide: Vec<u16> = text.encode_utf16().collect();
    let mut r = rect;
    unsafe {
        let saved = SaveDC(dc);
        SelectObject(dc, theme.font(role).into());
        SetTextColor(dc, color);
        SetBkMode(dc, TRANSPARENT);
        DrawTextW(dc, &mut wide, &mut r, flags | DT_NOPREFIX);
        let _ = RestoreDC(dc, saved);
    }
}

pub fn tab_rects(client: &RECT, theme: &Theme) -> [RECT; 4] {
    let tab_w = theme.scale(68);
    let tab_h = theme.scale(52);
    let gap = theme.scale(10);
    let total = 4 * tab_w + 3 * gap;
    let start_x = (client.right - total) / 2;
    let top = theme.scale(42);
    std::array::from_fn(|i| {
        let x = start_x + i as i32 * (tab_w + gap);
        RECT { left: x, top, right: x + tab_w, bottom: top + tab_h }
    })
}

pub fn paint_settings_window(dc: HDC, client: RECT, theme: &Theme, state: &SettingsViewState, hovered_caption: Option<CaptionButton>) {
    theme.fill(dc, &client, Surface::Canvas);
    // Titlebar
    let title_h = theme.scale(38);
    draw_text(
        dc,
        theme,
        FontRole::Emphasis,
        TextTone::Ink,
        RECT { left: theme.scale(16), top: 0, right: client.right - theme.scale(100), bottom: title_h },
        "设置",
        DT_LEFT | DT_SINGLELINE | DT_VCENTER,
    );
    theme.draw_caption_buttons(dc, &client, hovered_caption, false, false, Surface::Canvas);

    // 4 centered icon tabs
    let tabs = tab_rects(&client, theme);
    for (i, tab) in SettingsTab::ALL.iter().enumerate() {
        let r = tabs[i];
        let active = *tab == state.tab;
        if active {
            theme.draw_round_box(dc, &r, 8, theme.sidebar_selection_color(), theme.sidebar_selection_color());
        }
        let icon_color = if active { theme.primary_color() } else { theme.color(TextTone::Secondary) };
        theme.draw_icon(dc, tab.icon(), (r.left + r.right - theme.scale(15)) / 2, r.top + theme.scale(9), icon_color);
        let label_r = RECT { left: r.left, top: r.top + theme.scale(30), right: r.right, bottom: r.bottom - theme.scale(4) };
        draw_text_color(dc, theme, FontRole::Small, icon_color, label_r, tab.label(), DT_CENTER | DT_SINGLELINE | DT_VCENTER);
    }
    let sep_y = theme.scale(104);
    theme.fill(dc, &RECT { left: 0, top: sep_y, right: client.right, bottom: sep_y + 1 }, Surface::Hairline);

    let pad = theme.scale(22);
    let left = pad;
    let right = client.right - pad;

    let draw_toggle_row = |y: i32, h: i32, title: &str, subtitle: &str, on: bool, draw_sep: bool| {
        let tr = RECT { left: left + theme.scale(16), top: y + theme.scale(10), right: right - theme.scale(72), bottom: y + theme.scale(30) };
        draw_text(dc, theme, FontRole::Emphasis, TextTone::Ink, tr, title, DT_LEFT | DT_SINGLELINE | DT_VCENTER);
        let sr = RECT { left: left + theme.scale(16), top: y + theme.scale(30), right: right - theme.scale(72), bottom: y + h - theme.scale(6) };
        draw_text(dc, theme, FontRole::Small, TextTone::Muted, sr, subtitle, DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS);
        let sw_w = theme.scale(38);
        let sw_h = theme.scale(22);
        let sw_y = y + (h - sw_h) / 2;
        theme.draw_toggle_switch(dc, &RECT { left: right - theme.scale(16) - sw_w, top: sw_y, right: right - theme.scale(16), bottom: sw_y + sw_h }, on, true);
        if draw_sep {
            theme.fill(dc, &RECT { left: left + theme.scale(16), top: y + h, right: right - theme.scale(16), bottom: y + h + 1 }, Surface::Hairline);
        }
    };

    match state.tab {
        SettingsTab::General => {
            let y0 = sep_y + theme.scale(16);
            let row_h = theme.scale(56);
            let card1 = RECT { left, top: y0, right, bottom: y0 + row_h * 3 };
            theme.draw_round_box(dc, &card1, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_row(y0, row_h, "开机自启动", "登录 Windows 时自动在后台启动 QuietDesk", state.auto_launch, true);
            draw_toggle_row(y0 + row_h, row_h, "右下角悬浮展示网络状态", "远程会话中默认在画面右下角显示等宽网络状态 HUD", state.show_network_hud, true);
            draw_toggle_row(y0 + row_h * 2, row_h, "剪贴板同步", "自动在本地和远端设备间同步文本与图片", state.clipboard_sync, false);

            let sec2_y = card1.bottom + theme.scale(18);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: left + theme.scale(4), top: sec2_y, right, bottom: sec2_y + theme.scale(18) },
                "文件与更新",
                DT_LEFT | DT_SINGLELINE,
            );
            let y2 = sec2_y + theme.scale(24);
            let card2 = RECT { left, top: y2, right, bottom: y2 + row_h * 2 };
            theme.draw_round_box(dc, &card2, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            // Row 1: receive dir
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                TextTone::Ink,
                RECT { left: left + theme.scale(16), top: y2 + theme.scale(10), right: right - theme.scale(110), bottom: y2 + theme.scale(30) },
                "接收文件目录",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: left + theme.scale(16), top: y2 + theme.scale(30), right: right - theme.scale(110), bottom: y2 + row_h - theme.scale(6) },
                &state.receive_dir,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
            );
            let open_btn = RECT { left: right - theme.scale(98), top: y2 + theme.scale(14), right: right - theme.scale(16), bottom: y2 + theme.scale(42) };
            theme.draw_round_box(dc, &open_btn, 6, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
            draw_text(dc, theme, FontRole::Small, TextTone::Ink, open_btn, "打开文件夹", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
            theme.fill(dc, &RECT { left: left + theme.scale(16), top: y2 + row_h, right: right - theme.scale(16), bottom: y2 + row_h + 1 }, Surface::Hairline);
            // Row 2: auto update
            let y2b = y2 + row_h;
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                TextTone::Ink,
                RECT { left: left + theme.scale(16), top: y2b + theme.scale(10), right: right - theme.scale(150), bottom: y2b + theme.scale(30) },
                "非远程控制时自动更新",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: left + theme.scale(16), top: y2b + theme.scale(30), right: right - theme.scale(150), bottom: y2b + row_h - theme.scale(6) },
                &state.version_label,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            let sw_w = theme.scale(38);
            let sw_h = theme.scale(22);
            let sw_x = right - theme.scale(98) - sw_w - theme.scale(10);
            let sw_y = y2b + (row_h - sw_h) / 2;
            theme.draw_toggle_switch(dc, &RECT { left: sw_x, top: sw_y, right: sw_x + sw_w, bottom: sw_y + sw_h }, state.auto_update, true);
            let chk_btn = RECT { left: right - theme.scale(88), top: y2b + theme.scale(14), right: right - theme.scale(16), bottom: y2b + theme.scale(42) };
            theme.draw_round_box(dc, &chk_btn, 6, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
            draw_text(dc, theme, FontRole::Small, TextTone::Ink, chk_btn, "检查更新", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
        }
        SettingsTab::Security => {
            let y0 = sep_y + theme.scale(16);
            let row_h = theme.scale(60);
            let card = RECT { left, top: y0, right, bottom: y0 + row_h * 4 };
            theme.draw_round_box(dc, &card, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_row(y0, row_h, "自动开启本机共享", "启动应用后自动允许已授权同账号设备连接", state.auto_share, true);
            draw_toggle_row(y0 + row_h, row_h, "新会话默认仅观看", "连接远端时默认禁用键盘与鼠标控制，避免误操作", state.default_view_only, true);
            draw_toggle_row(y0 + row_h * 2, row_h, "防窥模式（黑屏遮罩）", "被控期间自动遮挡本机物理显示器内容", state.privacy_curtain, true);
            draw_toggle_row(y0 + row_h * 3, row_h, "结束后自动锁屏", "远程控制断开后立即锁定 Windows 会话", state.lock_on_disconnect, false);
        }
        SettingsTab::Keyboard => {
            let sec_y = sep_y + theme.scale(14);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: left + theme.scale(4), top: sec_y, right, bottom: sec_y + theme.scale(18) },
                "快捷键",
                DT_LEFT | DT_SINGLELINE,
            );
            let y0 = sec_y + theme.scale(22);
            let row_h = theme.scale(40);
            let shortcuts: [(&str, &[&str]); 7] = [
                ("主窗口切换设备", &["Ctrl", "Alt", "Tab"]),
                ("快速进入当前设备", &["Ctrl", "Enter"]),
                ("退出全屏 / 切换全屏", &["Ctrl", "Alt", "F"]),
                ("切换下一个显示器", &["Ctrl", "Alt", "N"]),
                ("发送远端 Ctrl+Alt+Del", &["Ctrl", "Alt", "End"]),
                ("快速静音 / 取消静音", &["Ctrl", "Alt", "M"]),
                ("打开文件传输中心", &["Ctrl", "Alt", "T"]),
            ];
            let card = RECT { left, top: y0, right, bottom: y0 + row_h * shortcuts.len() as i32 + theme.scale(44) };
            theme.draw_round_box(dc, &card, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            for (i, (label, keys)) in shortcuts.iter().enumerate() {
                let ry = y0 + i as i32 * row_h;
                draw_text(
                    dc,
                    theme,
                    FontRole::Body,
                    TextTone::Ink,
                    RECT { left: left + theme.scale(16), top: ry, right: left + theme.scale(210), bottom: ry + row_h },
                    label,
                    DT_LEFT | DT_SINGLELINE | DT_VCENTER,
                );
                // Edit button at right
                let edit_r =
                    RECT { left: right - theme.scale(56), top: ry + theme.scale(8), right: right - theme.scale(14), bottom: ry + row_h - theme.scale(8) };
                theme.draw_round_box(dc, &edit_r, 6, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
                draw_text(dc, theme, FontRole::Small, TextTone::Ink, edit_r, "编辑", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
                // Keycaps right-to-left before edit button
                let mut cursor_x = edit_r.left - theme.scale(10);
                for key in keys.iter().rev() {
                    let kw = theme.scale(match key.len() {
                        1 => 26,
                        2..=3 => 36,
                        _ => 46,
                    });
                    let kr = RECT { left: cursor_x - kw, top: ry + theme.scale(8), right: cursor_x, bottom: ry + row_h - theme.scale(8) };
                    theme.draw_keycap(dc, &kr, key);
                    cursor_x = kr.left - theme.scale(5);
                }
                theme.fill(
                    dc,
                    &RECT { left: left + theme.scale(16), top: ry + row_h, right: right - theme.scale(16), bottom: ry + row_h + 1 },
                    Surface::Hairline,
                );
            }
            let reset_y = y0 + row_h * shortcuts.len() as i32 + theme.scale(8);
            let reset_btn = RECT { left: right - theme.scale(106), top: reset_y, right: right - theme.scale(14), bottom: reset_y + theme.scale(28) };
            theme.draw_round_box(dc, &reset_btn, 6, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
            draw_text(dc, theme, FontRole::Small, TextTone::Ink, reset_btn, "还原默认按键", DT_CENTER | DT_SINGLELINE | DT_VCENTER);

            let sec2_y = card.bottom + theme.scale(14);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: left + theme.scale(4), top: sec2_y, right, bottom: sec2_y + theme.scale(18) },
                "键盘与输入转发",
                DT_LEFT | DT_SINGLELINE,
            );
            let y2 = sec2_y + theme.scale(22);
            let row2_h = theme.scale(48);
            let card2 = RECT { left, top: y2, right, bottom: y2 + row2_h * 2 };
            theme.draw_round_box(dc, &card2, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_row(y2, row2_h, "转发系统快捷键", "将 Alt+Tab、Win 组合键等直接发送至远端主机", state.forward_system_shortcuts, true);
            draw_toggle_row(y2 + row2_h, row2_h, "Caps Lock 状态同步", "保持本地与远端大小写锁定指示灯一致", state.caps_forwarding, false);
        }
        SettingsTab::Network => {
            let y0 = sep_y + theme.scale(16);
            let row_h = theme.scale(60);
            let card = RECT { left, top: y0, right, bottom: y0 + row_h * 3 };
            theme.draw_round_box(dc, &card, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_row(y0, row_h, "优先局域网直连 (P2P / LAN)", "同网段或支持打洞时自动建立加密直连通道", true, true);
            draw_toggle_row(y0 + row_h, row_h, "启用 Tailscale / Headscale 组网", "自动发现虚拟专网中的已授权设备", false, true);
            draw_toggle_row(y0 + row_h * 2, row_h, "账号自托管中继回退", "当直连不可达时自动经加密中继通道连接", true, false);
        }
    }
}

struct SharedSettingsState {
    view: SettingsViewState,
    dirty: bool,
}

struct WindowData {
    owner: HWND,
    changed_msg: u32,
    closed_msg: u32,
    theme: Theme,
    shared: Rc<RefCell<SharedSettingsState>>,
    hovered: Option<CaptionButton>,
}

/// Modeless standalone Settings window driven by the main thread's message loop.
pub struct SettingsWindow {
    hwnd: HWND,
    shared: Rc<RefCell<SharedSettingsState>>,
}

impl SettingsWindow {
    pub fn open_or_focus(owner: HWND, initial_tab: SettingsTab, mut view: SettingsViewState, changed_msg: u32, closed_msg: u32) -> Option<Self> {
        fn hit_toggle(rect: RECT, pt: POINT) -> bool {
            pt.x >= rect.left && pt.x < rect.right && pt.y >= rect.top && pt.y < rect.bottom
        }

        fn handle_content_click(client: RECT, theme: &Theme, view: &mut SettingsViewState, pt: POINT) -> bool {
            let s = |v: i32| theme.scale(v);
            let pad = s(22);
            let content_top = s(106);
            let card_r = client.right - pad;
            let sw_left = card_r - s(56);
            let sw_right = card_r - s(16);
            match view.tab {
                SettingsTab::General => {
                    let row_h = s(54);
                    let top = content_top + s(12);
                    for (i, field) in [0usize, 1, 2].into_iter().enumerate() {
                        let r = RECT { left: sw_left, top: top + i as i32 * row_h, right: sw_right, bottom: top + (i as i32 + 1) * row_h };
                        if hit_toggle(r, pt) {
                            match field {
                                0 => view.auto_launch = !view.auto_launch,
                                1 => view.show_network_hud = !view.show_network_hud,
                                _ => view.clipboard_sync = !view.clipboard_sync,
                            }
                            return true;
                        }
                    }
                    let card2_top = top + row_h * 3 + s(40);
                    let upd = RECT { left: card_r - s(144), top: card2_top + row_h, right: card_r - s(92), bottom: card2_top + row_h * 2 };
                    if hit_toggle(upd, pt) {
                        view.auto_update = !view.auto_update;
                        return true;
                    }
                }
                SettingsTab::Security => {
                    let row_h = s(54);
                    let top = content_top + s(12);
                    for i in 0..4 {
                        let r = RECT { left: sw_left, top: top + i * row_h, right: sw_right, bottom: top + (i + 1) * row_h };
                        if hit_toggle(r, pt) {
                            match i {
                                0 => view.auto_share = !view.auto_share,
                                1 => view.default_view_only = !view.default_view_only,
                                2 => view.privacy_curtain = !view.privacy_curtain,
                                _ => view.lock_on_disconnect = !view.lock_on_disconnect,
                            }
                            return true;
                        }
                    }
                }
                SettingsTab::Keyboard => {
                    let top = content_top + s(32);
                    let row_h = s(40);
                    let card2_top = top + row_h * 7 + s(44) + s(34);
                    let r2_h = s(46);
                    for i in 0..2 {
                        let r = RECT { left: sw_left, top: card2_top + i * r2_h, right: sw_right, bottom: card2_top + (i + 1) * r2_h };
                        if hit_toggle(r, pt) {
                            if i == 0 {
                                view.forward_system_shortcuts = !view.forward_system_shortcuts;
                            } else {
                                view.caps_forwarding = !view.caps_forwarding;
                            }
                            return true;
                        }
                    }
                }
                SettingsTab::Network => {}
            }
            false
        }

        unsafe extern "system" fn proc(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
            unsafe {
                if message == WM_NCCREATE {
                    let create = &*(lparam.0 as *const CREATESTRUCTW);
                    SetWindowLongPtrW(window, GWLP_USERDATA, create.lpCreateParams as isize);
                    return DefWindowProcW(window, message, wparam, lparam);
                }
                let ptr = GetWindowLongPtrW(window, GWLP_USERDATA) as *mut WindowData;
                if ptr.is_null() {
                    return DefWindowProcW(window, message, wparam, lparam);
                }
                if message == WM_NCDESTROY {
                    SetWindowLongPtrW(window, GWLP_USERDATA, 0);
                    let data = Box::from_raw(ptr);
                    if IsWindow(Some(data.owner)).as_bool() {
                        let _ = PostMessageW(Some(data.owner), data.closed_msg, WPARAM(window.0 as usize), LPARAM(0));
                    }
                    return DefWindowProcW(window, message, wparam, lparam);
                }
                let state = &mut *ptr;
                match message {
                    WM_NCCALCSIZE => {
                        if let Some(res) = handle_nccalcsize(window, wparam, lparam) {
                            return res;
                        }
                        DefWindowProcW(window, message, wparam, lparam)
                    }
                    WM_NCHITTEST => {
                        let mut client = RECT::default();
                        let _ = GetClientRect(window, &mut client);
                        let mut rects = Vec::new();
                        rects.extend_from_slice(&caption_button_rects(&client, &state.theme, false));
                        rects.extend_from_slice(&tab_rects(&client, &state.theme));
                        if let Some(res) = hit_test_custom_frame(window, lparam, state.theme.scale(44), &rects) {
                            return res;
                        }
                        DefWindowProcW(window, message, wparam, lparam)
                    }
                    WM_DPICHANGED if lparam.0 != 0 => {
                        let dpi = (wparam.0 & 0xffff) as u32;
                        state.theme = Theme::new(dpi.max(84));
                        state.theme.apply_window_frame(window);
                        let suggested = &*(lparam.0 as *const RECT);
                        let _ = SetWindowPos(
                            window,
                            None,
                            suggested.left,
                            suggested.top,
                            suggested.right - suggested.left,
                            suggested.bottom - suggested.top,
                            SWP_NOZORDER | SWP_NOACTIVATE,
                        );
                        let _ = InvalidateRect(Some(window), None, false);
                        LRESULT(0)
                    }
                    WM_MOUSEMOVE => {
                        let mut client = RECT::default();
                        let _ = GetClientRect(window, &mut client);
                        let pt = POINT { x: lparam.0 as i16 as i32, y: (lparam.0 >> 16) as i16 as i32 };
                        let cap = caption_button_at(pt, &client, &state.theme, false);
                        if cap != state.hovered {
                            state.hovered = cap;
                            let _ = InvalidateRect(Some(window), None, false);
                        }
                        LRESULT(0)
                    }
                    WM_LBUTTONDOWN => {
                        let mut client = RECT::default();
                        let _ = GetClientRect(window, &mut client);
                        let pt = POINT { x: lparam.0 as i16 as i32, y: (lparam.0 >> 16) as i16 as i32 };
                        if let Some(cap) = caption_button_at(pt, &client, &state.theme, false) {
                            match cap {
                                CaptionButton::Minimize => {
                                    let _ = ShowWindow(window, SW_MINIMIZE);
                                }
                                CaptionButton::Close => {
                                    let _ = DestroyWindow(window);
                                }
                                CaptionButton::Maximize => {}
                            }
                            return LRESULT(0);
                        }
                        for (i, r) in tab_rects(&client, &state.theme).iter().enumerate() {
                            if pt.x >= r.left && pt.x < r.right && pt.y >= r.top && pt.y < r.bottom {
                                if let Ok(mut shared) = state.shared.try_borrow_mut() {
                                    shared.view.tab = SettingsTab::ALL[i];
                                }
                                let _ = InvalidateRect(Some(window), None, false);
                                return LRESULT(0);
                            }
                        }
                        let changed = if let Ok(mut shared) = state.shared.try_borrow_mut() {
                            let hit = handle_content_click(client, &state.theme, &mut shared.view, pt);
                            if hit {
                                shared.dirty = true;
                            }
                            hit
                        } else {
                            false
                        };
                        if changed {
                            let _ = InvalidateRect(Some(window), None, false);
                            if IsWindow(Some(state.owner)).as_bool() {
                                let _ = PostMessageW(Some(state.owner), state.changed_msg, WPARAM(0), LPARAM(0));
                            }
                        }
                        LRESULT(0)
                    }
                    WM_PAINT => {
                        let mut ps = PAINTSTRUCT::default();
                        let dc = BeginPaint(window, &mut ps);
                        let mut client = RECT::default();
                        let _ = GetClientRect(window, &mut client);
                        if let Ok(shared) = state.shared.try_borrow() {
                            paint_settings_window(dc, client, &state.theme, &shared.view, state.hovered);
                        }
                        let _ = EndPaint(window, &ps);
                        LRESULT(0)
                    }
                    WM_ERASEBKGND => LRESULT(1),
                    WM_CLOSE => {
                        let _ = DestroyWindow(window);
                        LRESULT(0)
                    }
                    _ => DefWindowProcW(window, message, wparam, lparam),
                }
            }
        }

        let dpi = unsafe { if IsWindow(Some(owner)).as_bool() { GetDpiForWindow(owner) } else { GetDpiForSystem() } }.max(84);
        let theme = Theme::new(dpi);
        view.tab = initial_tab;
        let shared = Rc::new(RefCell::new(SharedSettingsState { view, dirty: false }));
        let data = Box::new(WindowData { owner, changed_msg, closed_msg, theme, shared: shared.clone(), hovered: None });
        let raw = Box::into_raw(data);
        unsafe {
            let instance: HINSTANCE = GetModuleHandleW(None).unwrap_or_default().into();
            let class = w!("QuietDeskSettingsWindow");
            let wc = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                lpfnWndProc: Some(proc),
                hInstance: instance,
                hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
                lpszClassName: class,
                ..Default::default()
            };
            let _ = RegisterClassExW(&wc);
            let w = (*raw).theme.scale(520);
            let h = (*raw).theme.scale(648);
            let mut parent_rect = RECT::default();
            let (left, top) = if GetWindowRect(owner, &mut parent_rect).is_ok() {
                (parent_rect.left + (parent_rect.right - parent_rect.left - w) / 2, parent_rect.top + (parent_rect.bottom - parent_rect.top - h) / 2)
            } else {
                (CW_USEDEFAULT, CW_USEDEFAULT)
            };
            match CreateWindowExW(
                WINDOW_EX_STYLE(0),
                class,
                w!("设置"),
                WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX | WS_VISIBLE,
                left,
                top,
                w,
                h,
                Some(owner),
                None,
                Some(instance),
                Some(raw.cast()),
            ) {
                Ok(hwnd) => {
                    (*raw).theme.apply_window_frame(hwnd);
                    let _ = SetWindowPos(hwnd, None, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER | SWP_FRAMECHANGED);
                    let _ = SetForegroundWindow(hwnd);
                    Some(Self { hwnd, shared })
                }
                Err(_) => {
                    drop(Box::from_raw(raw));
                    None
                }
            }
        }
    }

    pub fn is_open(&self) -> bool {
        unsafe { IsWindow(Some(self.hwnd)).as_bool() }
    }

    pub fn window_handle(&self) -> HWND {
        self.hwnd
    }

    pub fn focus_and_sync(&self, mut view: SettingsViewState, switch_tab: Option<SettingsTab>) {
        if !self.is_open() {
            return;
        }
        if let Ok(mut shared) = self.shared.try_borrow_mut() {
            view.tab = switch_tab.unwrap_or(shared.view.tab);
            shared.view = view;
            shared.dirty = false;
        }
        unsafe {
            if IsIconic(self.hwnd).as_bool() {
                let _ = ShowWindow(self.hwnd, SW_RESTORE);
            } else {
                let _ = ShowWindow(self.hwnd, SW_SHOW);
            }
            let _ = SetForegroundWindow(self.hwnd);
            let _ = InvalidateRect(Some(self.hwnd), None, false);
        }
    }

    pub fn sync_view(&self, mut view: SettingsViewState) {
        if !self.is_open() {
            return;
        }
        if let Ok(mut shared) = self.shared.try_borrow_mut() {
            view.tab = shared.view.tab;
            shared.view = view;
        }
        let _ = unsafe { InvalidateRect(Some(self.hwnd), None, false) };
    }

    pub fn take_dirty_view(&self) -> Option<SettingsViewState> {
        let mut shared = self.shared.try_borrow_mut().ok()?;
        if !shared.dirty {
            return None;
        }
        shared.dirty = false;
        Some(shared.view.clone())
    }

    pub fn close(&self) {
        if self.is_open() {
            let _ = unsafe { DestroyWindow(self.hwnd) };
        }
    }
}
