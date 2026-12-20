//! Standalone 4-tab narrow Settings window (~520 DIP) aligned with the macOS visual style.

use super::settings::Settings;
use super::startup::Startup;
use super::workspace_style::{
    CaptionButton, FontRole, NavigationIcon, Surface, TextTone, Theme, caption_button_at, caption_button_rects, handle_nccalcsize, hit_test_custom_frame,
};
pub use crate::settings_layout::{
    GeneralTabLayout, KeyboardTabLayout, LayoutRect, NetworkTabLayout, SecurityTabLayout, SettingsAction, SettingsTab, ToggleRowSpec, general_layout,
    hit_targets_for_tab, hit_test_tab_content, keyboard_layout, network_layout, scale_px, security_layout, tab_bar_rects,
};
use crate::shortcuts::{ShortcutChord, ShortcutSettings};
use std::cell::RefCell;
use std::collections::VecDeque;
use std::rc::Rc;
use windows::Win32::Foundation::*;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::HiDpi::{GetDpiForSystem, GetDpiForWindow};
use windows::Win32::UI::Input::KeyboardAndMouse::{GetKeyState, SetFocus, VK_CONTROL, VK_ESCAPE, VK_MENU, VK_SHIFT};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::w;

fn tab_icon(tab: SettingsTab) -> NavigationIcon {
    match tab {
        SettingsTab::General => NavigationIcon::Settings,
        SettingsTab::Security => NavigationIcon::Lock,
        SettingsTab::Keyboard => NavigationIcon::Keyboard,
        SettingsTab::Network => NavigationIcon::Globe,
    }
}

const fn to_rect(r: LayoutRect) -> RECT {
    RECT { left: r.left, top: r.top, right: r.right, bottom: r.bottom }
}

#[derive(Clone)]
pub struct SettingsViewState {
    pub tab: SettingsTab,
    pub auto_launch: bool,
    pub auto_launch_editable: bool,
    pub auto_launch_subtitle: String,
    pub show_network_hud: bool,
    pub clipboard_sync: bool,
    pub auto_check_updates: bool,
    pub auto_install_updates: bool,
    pub updates_enabled: bool,
    pub check_updates_enabled: bool,
    pub check_updates_label: String,
    pub auto_share: bool,
    pub prevent_sleep_on_external_power: bool,
    pub default_view_only: bool,
    pub privacy_curtain: bool,
    pub lock_on_disconnect: bool,
    pub shortcuts: ShortcutSettings,
    pub recording_shortcut: Option<usize>,
    pub shortcut_hint: String,
    pub forward_system_shortcuts: bool,
    pub caps_forwarding: bool,
    pub prefer_lan_direct: bool,
    pub tailnet_enabled: bool,
    pub tailnet_subtitle: String,
    pub synced_relay_enabled: bool,
    pub synced_relay_editable: bool,
    pub synced_relay_subtitle: String,
    pub receive_dir: String,
    pub receive_dir_available: bool,
    pub version_label: String,
}

impl SettingsViewState {
    pub fn from_settings(settings: &Settings) -> Self {
        let startup = Startup::current();
        let auto_launch_subtitle = match startup {
            Startup::AllUsers => "管理员已为所有用户启用登录自启",
            Startup::OtherCopy => "另一份 QuietDesk 已登记自启，请先在该版本中关闭",
            Startup::Unavailable => "无法读取当前 Windows 启动项状态",
            _ => "登录 Windows 时自动在后台启动 QuietDesk",
        }
        .to_string();
        let (receive_dir, receive_dir_available) = match super::clipboard_session::received_files_directory() {
            Ok(dir) => (dir.display().to_string(), true),
            Err(err) => (err.to_string(), false),
        };
        Self {
            tab: SettingsTab::General,
            auto_launch: startup.enabled(),
            auto_launch_editable: startup.editable(),
            auto_launch_subtitle,
            show_network_hud: settings.show_network_hud,
            clipboard_sync: settings.clipboard,
            auto_check_updates: settings.auto_check_updates,
            auto_install_updates: settings.auto_install_updates,
            updates_enabled: true,
            check_updates_enabled: true,
            check_updates_label: "检查更新".to_string(),
            auto_share: settings.auto_share,
            prevent_sleep_on_external_power: settings.prevent_sleep_on_external_power,
            default_view_only: settings.default_view_only,
            privacy_curtain: settings.privacy_curtain,
            lock_on_disconnect: settings.lock_on_disconnect,
            shortcuts: settings.shortcuts.clone(),
            recording_shortcut: None,
            shortcut_hint: String::new(),
            forward_system_shortcuts: settings.forward_system_shortcuts,
            caps_forwarding: settings.caps_forwarding,
            prefer_lan_direct: settings.prefer_lan_direct,
            tailnet_enabled: settings.tailscale_enabled || settings.headscale_enabled,
            tailnet_subtitle: "自动发现虚拟专网中的已授权设备".to_string(),
            synced_relay_enabled: settings.synced_relay_enabled,
            synced_relay_editable: true,
            synced_relay_subtitle: "当直连不可达时自动经加密中继通道连接".to_string(),
            receive_dir,
            receive_dir_available,
            version_label: format!("当前版本 v{}", env!("QUIETDESK_VERSION")),
        }
    }

    pub fn apply_to(&self, settings: &mut Settings) {
        settings.show_network_hud = self.show_network_hud;
        settings.clipboard = self.clipboard_sync;
        settings.auto_check_updates = self.auto_check_updates;
        settings.auto_install_updates = self.auto_install_updates;
        settings.auto_share = self.auto_share;
        settings.prevent_sleep_on_external_power = self.prevent_sleep_on_external_power;
        settings.default_view_only = self.default_view_only;
        settings.privacy_curtain = self.privacy_curtain;
        settings.lock_on_disconnect = self.lock_on_disconnect;
        settings.shortcuts = self.shortcuts.clone();
        settings.forward_system_shortcuts = self.forward_system_shortcuts;
        settings.caps_forwarding = self.caps_forwarding;
        settings.prefer_lan_direct = self.prefer_lan_direct;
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
    let dpi = scale_dpi(theme);
    tab_bar_rects(client.right, dpi).map(to_rect)
}

fn scale_dpi(theme: &Theme) -> u32 {
    ((theme.scale(960) + 5) / 10).max(84) as u32
}

pub fn paint_settings_window(dc: HDC, client: RECT, theme: &Theme, state: &SettingsViewState, hovered_caption: Option<CaptionButton>) {
    let dpi = scale_dpi(theme);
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
        theme.draw_icon(dc, tab_icon(*tab), (r.left + r.right - theme.scale(15)) / 2, r.top + theme.scale(9), icon_color);
        let label_r = RECT { left: r.left, top: r.top + theme.scale(30), right: r.right, bottom: r.bottom - theme.scale(4) };
        draw_text_color(dc, theme, FontRole::Small, icon_color, label_r, tab.label(), DT_CENTER | DT_SINGLELINE | DT_VCENTER);
    }
    let sep_y = scale_px(dpi, 104);
    theme.fill(dc, &RECT { left: 0, top: sep_y, right: client.right, bottom: sep_y + 1 }, Surface::Hairline);

    let draw_toggle_spec = |spec: &ToggleRowSpec, title: &str, subtitle: &str, on: bool, enabled: bool, draw_sep: bool| {
        let row = spec.row_rect;
        let h = row.bottom - row.top;
        let tr =
            RECT { left: row.left + theme.scale(16), top: row.top + theme.scale(8), right: row.right - theme.scale(72), bottom: row.top + theme.scale(28) };
        let title_tone = if enabled { TextTone::Ink } else { TextTone::Muted };
        draw_text(dc, theme, FontRole::Emphasis, title_tone, tr, title, DT_LEFT | DT_SINGLELINE | DT_VCENTER);
        let sr =
            RECT { left: row.left + theme.scale(16), top: row.top + theme.scale(28), right: row.right - theme.scale(72), bottom: row.top + h - theme.scale(5) };
        draw_text(dc, theme, FontRole::Small, TextTone::Muted, sr, subtitle, DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS);
        theme.draw_toggle_switch(dc, &to_rect(spec.switch_rect), on, enabled);
        if draw_sep {
            theme.fill(
                dc,
                &RECT { left: row.left + theme.scale(16), top: row.bottom, right: row.right - theme.scale(16), bottom: row.bottom + 1 },
                Surface::Hairline,
            );
        }
    };

    let draw_action_button = |rect: LayoutRect, label: &str, enabled: bool, active: bool| {
        let r = to_rect(rect);
        let border = if active { theme.primary_color() } else { theme.surface_color(Surface::Hairline) };
        theme.draw_round_box(dc, &r, 6, theme.surface_color(Surface::Inset), border);
        let tone = if active {
            TextTone::Accent
        } else if enabled {
            TextTone::Ink
        } else {
            TextTone::Muted
        };
        draw_text(dc, theme, FontRole::Small, tone, r, label, DT_CENTER | DT_SINGLELINE | DT_VCENTER);
    };

    match state.tab {
        SettingsTab::General => {
            let g = general_layout(client.right, dpi);
            theme.draw_round_box(dc, &to_rect(g.card1), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_spec(&g.toggles[0], "开机自启动", &state.auto_launch_subtitle, state.auto_launch, state.auto_launch_editable, true);
            draw_toggle_spec(&g.toggles[1], "右下角悬浮展示网络状态", "远程会话中默认在画面右下角显示等宽网络状态 HUD", state.show_network_hud, true, true);
            draw_toggle_spec(&g.toggles[2], "剪贴板同步", "自动在本地和远端设备间同步文本与图片", state.clipboard_sync, true, false);

            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: g.card2.left + theme.scale(4), top: g.section_label_y, right: g.card2.right, bottom: g.section_label_y + theme.scale(18) },
                "文件与更新",
                DT_LEFT | DT_SINGLELINE,
            );
            theme.draw_round_box(dc, &to_rect(g.card2), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            // Row 0: receive dir
            let r0 = g.receive_row;
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                TextTone::Ink,
                RECT {
                    left: r0.left + theme.scale(16),
                    top: r0.top + theme.scale(8),
                    right: g.open_dir_btn.left - theme.scale(10),
                    bottom: r0.top + theme.scale(28),
                },
                "接收文件目录",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT {
                    left: r0.left + theme.scale(16),
                    top: r0.top + theme.scale(28),
                    right: g.open_dir_btn.left - theme.scale(10),
                    bottom: r0.bottom - theme.scale(5),
                },
                &state.receive_dir,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
            );
            draw_action_button(g.open_dir_btn, "打开文件夹", state.receive_dir_available, false);
            theme.fill(
                dc,
                &RECT { left: r0.left + theme.scale(16), top: r0.bottom, right: r0.right - theme.scale(16), bottom: r0.bottom + 1 },
                Surface::Hairline,
            );

            // Row 1: auto check updates + check now button
            let r1 = g.check_row;
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                if state.updates_enabled { TextTone::Ink } else { TextTone::Muted },
                RECT {
                    left: r1.left + theme.scale(16),
                    top: r1.top + theme.scale(8),
                    right: g.auto_check_switch.left - theme.scale(10),
                    bottom: r1.top + theme.scale(28),
                },
                "自动检查更新",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT {
                    left: r1.left + theme.scale(16),
                    top: r1.top + theme.scale(28),
                    right: g.auto_check_switch.left - theme.scale(10),
                    bottom: r1.bottom - theme.scale(5),
                },
                &state.version_label,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
            );
            theme.draw_toggle_switch(dc, &to_rect(g.auto_check_switch), state.auto_check_updates, state.updates_enabled);
            draw_action_button(g.check_updates_btn, &state.check_updates_label, state.check_updates_enabled, false);
            theme.fill(
                dc,
                &RECT { left: r1.left + theme.scale(16), top: r1.bottom, right: r1.right - theme.scale(16), bottom: r1.bottom + 1 },
                Surface::Hairline,
            );

            // Row 2: auto install updates (independent of auto_check_updates)
            draw_toggle_spec(
                &g.auto_install_row,
                "非远程控制时自动更新",
                "未处于远控会话时后台自动下载并安装更新",
                state.auto_install_updates,
                state.updates_enabled,
                false,
            );
        }
        SettingsTab::Security => {
            let sec = security_layout(client.right, dpi);
            theme.draw_round_box(dc, &to_rect(sec.card), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_spec(&sec.toggles[0], "自动开启本机共享", "启动应用后自动恢复或允许已授权设备连接", state.auto_share, true, true);
            let (title, hint) = if super::localization::english() {
                ("Prevent idle sleep on external power", "Keep this PC awake while sharing on AC power only")
            } else {
                ("接通外部电源时阻止空闲睡眠", "共享开启且接通电源时不让电脑空闲睡眠，使用电池时不生效")
            };
            draw_toggle_spec(&sec.toggles[1], title, hint, state.prevent_sleep_on_external_power, true, true);
            draw_toggle_spec(&sec.toggles[2], "新会话默认仅观看", "连接远端时默认禁用键盘与鼠标控制，避免误操作", state.default_view_only, true, true);
            draw_toggle_spec(&sec.toggles[3], "防窥模式（黑屏遮罩）", "被控期间自动遮挡本机物理显示器内容", state.privacy_curtain, true, true);
            draw_toggle_spec(&sec.toggles[4], "结束后自动锁屏", "远程控制断开后立即锁定 Windows 会话", state.lock_on_disconnect, true, false);
        }
        SettingsTab::Keyboard => {
            let k = keyboard_layout(client.right, dpi);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT {
                    left: k.shortcuts_card.left + theme.scale(4),
                    top: k.section1_label_y,
                    right: k.shortcuts_card.right,
                    bottom: k.section1_label_y + theme.scale(18),
                },
                "快捷键",
                DT_LEFT | DT_SINGLELINE,
            );
            theme.draw_round_box(dc, &to_rect(k.shortcuts_card), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            for (i, (row, edit)) in k.shortcut_rows.iter().enumerate() {
                let label = ShortcutSettings::LABELS[i];
                draw_text(
                    dc,
                    theme,
                    FontRole::Body,
                    TextTone::Ink,
                    RECT { left: row.left + theme.scale(16), top: row.top, right: row.left + theme.scale(210), bottom: row.bottom },
                    label,
                    DT_LEFT | DT_SINGLELINE | DT_VCENTER,
                );
                let recording = state.recording_shortcut == Some(i);
                draw_action_button(*edit, if recording { "按键…" } else { "编辑" }, true, recording);
                if let Some(chord) = state.shortcuts.get(i) {
                    let keys = chord.keycaps();
                    let mut cursor_x = edit.left - theme.scale(10);
                    for key in keys.iter().rev() {
                        let kw = theme.scale(match key.len() {
                            1 => 26,
                            2..=3 => 36,
                            _ => 46,
                        });
                        let kr = RECT { left: cursor_x - kw, top: row.top + theme.scale(8), right: cursor_x, bottom: row.bottom - theme.scale(8) };
                        theme.draw_keycap(dc, &kr, key);
                        cursor_x = kr.left - theme.scale(5);
                    }
                }
                theme.fill(
                    dc,
                    &RECT { left: row.left + theme.scale(16), top: row.bottom, right: row.right - theme.scale(16), bottom: row.bottom + 1 },
                    Surface::Hairline,
                );
            }
            if !state.shortcut_hint.is_empty() {
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    if state.recording_shortcut.is_some() { TextTone::Accent } else { TextTone::Muted },
                    to_rect(k.hint_rect),
                    &state.shortcut_hint,
                    DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
                );
            }
            draw_action_button(k.reset_btn, "还原默认按键", true, false);

            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT {
                    left: k.input_card.left + theme.scale(4),
                    top: k.section2_label_y,
                    right: k.input_card.right,
                    bottom: k.section2_label_y + theme.scale(18),
                },
                "键盘与输入转发",
                DT_LEFT | DT_SINGLELINE,
            );
            theme.draw_round_box(dc, &to_rect(k.input_card), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_spec(&k.toggles[0], "转发系统快捷键", "将 Alt+Tab、Win 组合键等直接发送至远端主机", state.forward_system_shortcuts, true, true);
            draw_toggle_spec(&k.toggles[1], "Caps Lock 状态同步", "保持本地与远端大小写锁定指示灯一致", state.caps_forwarding, true, false);
        }
        SettingsTab::Network => {
            let net = network_layout(client.right, dpi);
            theme.draw_round_box(dc, &to_rect(net.card), 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            draw_toggle_spec(&net.toggles[0], "优先局域网直连 (P2P / LAN)", "同网段或支持打洞时自动建立加密直连通道", state.prefer_lan_direct, true, true);
            draw_toggle_spec(&net.toggles[1], "启用 Tailscale / Headscale 组网", &state.tailnet_subtitle, state.tailnet_enabled, true, true);
            draw_toggle_spec(
                &net.toggles[2],
                "账号自托管中继回退",
                &state.synced_relay_subtitle,
                state.synced_relay_enabled,
                state.synced_relay_editable,
                false,
            );
        }
    }
}

struct SharedSettingsState {
    view: SettingsViewState,
    actions: VecDeque<SettingsAction>,
}

struct WindowData {
    owner: HWND,
    changed_msg: u32,
    closed_msg: u32,
    dpi: u32,
    theme: Theme,
    shared: Rc<RefCell<SharedSettingsState>>,
    hovered: Option<CaptionButton>,
    security_focus: Option<usize>,
}

/// Modeless standalone Settings window driven by the main thread's message loop.
pub struct SettingsWindow {
    hwnd: HWND,
    shared: Rc<RefCell<SharedSettingsState>>,
}

impl SettingsWindow {
    pub fn open_or_focus(owner: HWND, initial_tab: SettingsTab, mut view: SettingsViewState, changed_msg: u32, closed_msg: u32) -> Option<Self> {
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
                        let dpi = ((wparam.0 & 0xffff) as u32).max(84);
                        state.dpi = dpi;
                        state.theme = Theme::new(dpi);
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
                    WM_KEYDOWN | WM_SYSKEYDOWN => {
                        use windows::Win32::UI::Input::KeyboardAndMouse::{VK_RETURN, VK_SPACE, VK_TAB};
                        if message == WM_KEYDOWN
                            && let Ok(mut shared) = state.shared.try_borrow_mut()
                            && shared.view.tab == SettingsTab::Security
                        {
                            let mut client = RECT::default();
                            let _ = GetClientRect(window, &mut client);
                            let rows = security_layout(client.right, state.dpi).toggles;
                            let key = wparam.0 as u16;
                            if key == VK_TAB.0 {
                                let back = GetKeyState(i32::from(VK_SHIFT.0)) < 0;
                                let count = rows.len();
                                state.security_focus = Some(if back {
                                    (state.security_focus.unwrap_or(0) + count - 1) % count
                                } else {
                                    (state.security_focus.unwrap_or(count - 1) + 1) % count
                                });
                                let _ = InvalidateRect(Some(window), None, false);
                                return LRESULT(0);
                            }
                            if (key == VK_SPACE.0 || key == VK_RETURN.0)
                                && let Some(index) = state.security_focus
                            {
                                shared.actions.push_back(rows[index].action.clone());
                                let _ = PostMessageW(Some(state.owner), state.changed_msg, WPARAM(0), LPARAM(0));
                                return LRESULT(0);
                            }
                        }
                        let mut notify_owner = false;
                        let mut repaint = false;
                        if let Ok(mut shared) = state.shared.try_borrow_mut()
                            && let Some(idx) = shared.view.recording_shortcut
                        {
                            let vk = (wparam.0 & 0xffff) as u16;
                            if vk == VK_ESCAPE.0 {
                                shared.view.recording_shortcut = None;
                                shared.view.shortcut_hint.clear();
                                repaint = true;
                            } else {
                                let ctrl = GetKeyState(i32::from(VK_CONTROL.0)) < 0;
                                let alt = GetKeyState(i32::from(VK_MENU.0)) < 0;
                                let shift = GetKeyState(i32::from(VK_SHIFT.0)) < 0;
                                match ShortcutChord::from_vk(ctrl, alt, shift, vk) {
                                    Ok(None) => {}
                                    Ok(Some(chord)) => {
                                        let mut candidate = shared.view.shortcuts.clone();
                                        match candidate.set(idx, chord.clone()) {
                                            Ok(()) => {
                                                shared.view.shortcuts = candidate;
                                                shared.view.recording_shortcut = None;
                                                shared.view.shortcut_hint = format!("已设为 {}", chord.accelerator_text());
                                                shared.actions.push_back(SettingsAction::SetShortcut(idx, chord));
                                                notify_owner = true;
                                                repaint = true;
                                            }
                                            Err(reason) => {
                                                shared.view.shortcut_hint = reason.to_string();
                                                repaint = true;
                                            }
                                        }
                                    }
                                    Err(reason) => {
                                        shared.view.shortcut_hint = reason.to_string();
                                        repaint = true;
                                    }
                                }
                            }
                        }
                        if repaint {
                            let _ = InvalidateRect(Some(window), None, false);
                        }
                        if notify_owner && IsWindow(Some(state.owner)).as_bool() {
                            let _ = PostMessageW(Some(state.owner), state.changed_msg, WPARAM(0), LPARAM(0));
                        }
                        if repaint {
                            return LRESULT(0);
                        }
                        DefWindowProcW(window, message, wparam, lparam)
                    }
                    WM_LBUTTONDOWN => {
                        let _ = SetFocus(Some(window));
                        let mut client = RECT::default();
                        let _ = GetClientRect(window, &mut client);
                        let pt = POINT { x: lparam.0 as i16 as i32, y: (lparam.0 >> 16) as i32 };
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
                                    state.security_focus = None;
                                    shared.view.recording_shortcut = None;
                                    shared.view.shortcut_hint.clear();
                                }
                                let _ = InvalidateRect(Some(window), None, false);
                                return LRESULT(0);
                            }
                        }
                        let mut notify_owner = false;
                        if let Ok(mut shared) = state.shared.try_borrow_mut() {
                            let tab = shared.view.tab;
                            if let Some(action) = hit_test_tab_content(client.right, state.dpi, tab, pt.x, pt.y) {
                                state.security_focus = security_layout(client.right, state.dpi).toggles.iter().position(|row| row.action == action);
                                match action {
                                    SettingsAction::EditShortcut(idx) => {
                                        if shared.view.recording_shortcut == Some(idx) {
                                            shared.view.recording_shortcut = None;
                                            shared.view.shortcut_hint.clear();
                                        } else {
                                            shared.view.recording_shortcut = Some(idx);
                                            shared.view.shortcut_hint = "请按下含 Ctrl/Alt 的组合键，Esc 取消".to_string();
                                        }
                                        let _ = InvalidateRect(Some(window), None, false);
                                    }
                                    SettingsAction::ResetShortcuts => {
                                        shared.view.recording_shortcut = None;
                                        shared.view.shortcuts = ShortcutSettings::default();
                                        shared.view.shortcut_hint = "已还原默认快捷键".to_string();
                                        shared.actions.push_back(SettingsAction::ResetShortcuts);
                                        notify_owner = true;
                                        let _ = InvalidateRect(Some(window), None, false);
                                    }
                                    other => {
                                        shared.view.recording_shortcut = None;
                                        shared.actions.push_back(other);
                                        notify_owner = true;
                                        let _ = InvalidateRect(Some(window), None, false);
                                    }
                                }
                            } else if shared.view.recording_shortcut.take().is_some() {
                                shared.view.shortcut_hint.clear();
                                let _ = InvalidateRect(Some(window), None, false);
                            }
                        }
                        if notify_owner && IsWindow(Some(state.owner)).as_bool() {
                            let _ = PostMessageW(Some(state.owner), state.changed_msg, WPARAM(0), LPARAM(0));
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
                            if shared.view.tab == SettingsTab::Security
                                && let Some(index) = state.security_focus
                            {
                                let _ = DrawFocusRect(dc, &to_rect(security_layout(client.right, state.dpi).toggles[index].hit_rect));
                            }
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
        let shared = Rc::new(RefCell::new(SharedSettingsState { view, actions: VecDeque::new() }));
        let data = Box::new(WindowData { owner, changed_msg, closed_msg, dpi, theme, shared: shared.clone(), hovered: None, security_focus: None });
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
            view.recording_shortcut = None;
            shared.view = view;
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
            view.recording_shortcut = shared.view.recording_shortcut;
            if !shared.view.shortcut_hint.is_empty() && view.shortcut_hint.is_empty() {
                view.shortcut_hint = shared.view.shortcut_hint.clone();
            }
            shared.view = view;
        }
        let _ = unsafe { InvalidateRect(Some(self.hwnd), None, false) };
    }

    pub fn drain_actions(&self) -> Vec<SettingsAction> {
        let Ok(mut shared) = self.shared.try_borrow_mut() else { return Vec::new() };
        shared.actions.drain(..).collect()
    }

    pub fn close(&self) {
        if self.is_open() {
            let _ = unsafe { DestroyWindow(self.hwnd) };
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn toggling_hud_or_auto_share_never_alters_auto_install_updates_or_allow_control() {
        let mut settings = Settings::default();
        assert!(settings.auto_check_updates);
        assert!(!settings.auto_install_updates);
        assert!(settings.allow_control);
        assert!(!settings.auto_share);

        let mut view = SettingsViewState::from_settings(&settings);
        view.show_network_hud = false;
        view.auto_share = true;
        assert!(view.prevent_sleep_on_external_power);
        view.prevent_sleep_on_external_power = false;
        view.apply_to(&mut settings);

        assert!(!settings.show_network_hud);
        assert!(settings.auto_check_updates);
        assert!(!settings.auto_install_updates, "saving unrelated settings must not turn on auto_install_updates");
        assert!(settings.allow_control, "auto_share must not overwrite allow_control");
        assert!(settings.auto_share);
        assert!(!settings.prevent_sleep_on_external_power);
    }
}
