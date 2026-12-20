use super::super::localization::Message as L;
use super::super::settings::{PROFESSIONAL_QUALITY, SESSION_QUALITY_PRESETS, VIEWER_QUALITIES};
use super::super::util::wide;
use super::super::workspace_style::{ButtonKind, FontRole, NavigationIcon, Surface, TextTone, Theme};
use quietdesk_core::messages::VideoStreamState;
use std::cell::Cell;
use std::rc::Rc;
use std::time::{Duration, Instant};
use windows::Win32::Foundation::*;
use windows::Win32::Graphics::Direct2D::Common::{D2D_RECT_F, D2D1_COLOR_F};
use windows::Win32::Graphics::Direct2D::{
    D2D1_DC_INITIALIZE_MODE_COPY, D2D1_ROUNDED_RECT, ID2D1GdiInteropRenderTarget, ID2D1HwndRenderTarget, ID2D1SolidColorBrush,
};
use windows::Win32::Graphics::Gdi::{
    ClientToScreen, CreatePen, CreateSolidBrush, DRAW_TEXT_FORMAT, DT_CALCRECT, DT_CENTER, DT_END_ELLIPSIS, DT_LEFT, DT_NOPREFIX, DT_SINGLELINE, DT_VCENTER,
    DT_WORDBREAK, DeleteObject, DrawTextW, GetDC, HBRUSH, HDC, InvalidateRect, PS_SOLID, ReleaseDC, RestoreDC, RoundRect, SaveDC, SelectObject, SetBkMode,
    SetTextColor, TRANSPARENT,
};
use windows::Win32::UI::Controls::DRAWITEMSTRUCT;
use windows::Win32::UI::Input::KeyboardAndMouse::EnableWindow;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{Interface, PCWSTR, w};

pub(super) const MENU_FULL_SCREEN: usize = 100;
pub(super) const MENU_SEND_CLIPBOARD: usize = 101;
pub(super) const MENU_REQUEST_CLIPBOARD: usize = 102;
pub(super) const MENU_DISCONNECT: usize = 103;
pub(super) const RETRY_NOW: usize = 104;
pub(super) const CANCEL_RETRY: usize = 105;
pub(super) const MENU_CAPS_ACTIONS: usize = 106;
pub(super) const MENU_RELATIVE_MOUSE: usize = 107;
pub(super) const MENU_AUTO_CLIPBOARD: usize = 108;
pub(super) const MENU_REMOTE_AUDIO: usize = 109;
pub(super) const TOOL_DISPLAY: usize = 110;
pub(super) const TOOL_QUALITY: usize = 111;
const TOOL_CLIPBOARD: usize = 112;
pub(super) const TOOL_MORE: usize = 113;
const TOOL_SETTINGS: usize = 114;
pub(super) const MENU_RELEASE: usize = 115;
pub(super) const MENU_PORT_MAPPING: usize = 116;
pub(super) const MENU_EXTENSIONS: usize = 117;
pub(super) const MENU_PDF_PRINT: usize = 118;
pub(super) const MENU_ANNOTATE: usize = 135;
pub(super) const MENU_CLEAR_ANNOTATION: usize = 136;
pub(super) const MENU_TALK: usize = 137;
pub(super) const MENU_LISTEN: usize = 138;
pub(super) const MENU_GAMEPAD: usize = 139;
pub(super) const MENU_REQUEST_CONTROL: usize = 140;
pub(super) const MENU_WITHDRAW_CONTROL: usize = 141;
pub(super) const MENU_SCREENSHOT: usize = 142;
pub(super) const TOOL_INPUT: usize = 143;
pub(super) const MENU_PIN_TOOLBAR: usize = 144;
pub(super) const MENU_VIEW_ONLY: usize = 145;
pub(super) const MENU_QUALITY: usize = 200;
pub(super) const MENU_PRESET: usize = 210;
pub(super) const MENU_SCENARIO: usize = 220;
pub(super) const QUALITY_FEEDBACK: usize = 230;
pub(super) const MENU_DISPLAY: usize = 300;
pub(super) const MENU_DISPLAY_WINDOW: usize = 320;
pub(super) const MENU_DISPLAY_PREVIEWS: usize = 336;
pub(super) const MENU_DISPLAY_STITCHED: usize = 337;

const TOOLBAR_HEIGHT: i32 = 40;
const EXTRA_ROW: i32 = 34;
const BUTTON_INSET: i32 = 6;
const COMPACT_INSET: i32 = 5;
const STATUS_HEIGHT: i32 = 30;
const FULLSCREEN_DOCK_HEIGHT: i32 = 40;
const FULLSCREEN_DOCK_FLOAT_TOP: i32 = 10;
const FULLSCREEN_DOCK_PAD_X: i32 = 8;
const FULLSCREEN_REVEAL_STRIP: i32 = 8;
const FULLSCREEN_HIDE_MARGIN: i32 = 28;
const STATUS_STYLE: WINDOW_STYLE = WINDOW_STYLE(0x0200 | 0x4000 | 0x0080); // SS_CENTERIMAGE | SS_ENDELLIPSIS | SS_NOPREFIX
const STATUS_ALIGN_RIGHT: WINDOW_STYLE = WINDOW_STYLE(2); // SS_RIGHT
/// Breathing room for the separator and the outside edges.
const GROUP_PAD: i32 = 4;
/// Toolbar buttons in tab order, each with the gap that follows it. The wide gap separates the two groups.
const TOOLBAR: [(usize, L, i32); 9] = [
    (TOOL_DISPLAY, L::bar_screen, 2),
    (TOOL_QUALITY, L::bar_quality, 2),
    (TOOL_INPUT, L::bar_input, 2),
    (TOOL_CLIPBOARD, L::bar_clipboard, 2 * GROUP_PAD + 8),
    (MENU_REMOTE_AUDIO, L::bar_sound, 2),
    (MENU_FULL_SCREEN, L::bar_fullscreen, 2),
    (TOOL_MORE, L::bar_more, 2),
    (TOOL_SETTINGS, L::bar_settings, 2),
    (MENU_DISCONNECT, L::bar_leave, 0),
];
/// The icon drawn before each toolbar label, in the same order.
const ICONS: [NavigationIcon; TOOLBAR.len()] = [
    NavigationIcon::Computer,
    NavigationIcon::Options,
    NavigationIcon::Keyboard,
    NavigationIcon::Clipboard,
    NavigationIcon::Sound,
    NavigationIcon::FullScreen,
    NavigationIcon::More,
    NavigationIcon::Settings,
    NavigationIcon::Close,
];
/// The icon and the gap before the label, as `Theme::draw_button` lays them out.
const ICON_SPACE: i32 = 20;

pub(super) fn color_for_target(color: COLORREF) -> D2D1_COLOR_F {
    D2D1_COLOR_F { r: (color.0 & 255) as f32 / 255.0, g: ((color.0 >> 8) & 255) as f32 / 255.0, b: ((color.0 >> 16) & 255) as f32 / 255.0, a: 1.0 }
}

fn connected_label(seconds: u64) -> String {
    let (hours, minutes, seconds) = (seconds / 3600, seconds / 60 % 60, seconds % 60);
    let prefix = L::bar_time.text();
    if hours > 0 { format!("{prefix} {hours}:{minutes:02}:{seconds:02}") } else { format!("{prefix} {minutes}:{seconds:02}") }
}

pub(super) struct Popup(pub(super) HMENU);

impl Popup {
    pub(super) unsafe fn new() -> windows::core::Result<Self> {
        unsafe { CreatePopupMenu().map(Self) }
    }

    unsafe fn items(items: &[(usize, PCWSTR)]) -> windows::core::Result<Rc<Self>> {
        unsafe {
            let popup = Self::new()?;
            for &(id, title) in items {
                if id == 0 {
                    AppendMenuW(popup.0, MF_SEPARATOR, 0, None)?;
                } else {
                    AppendMenuW(popup.0, MF_STRING, id, title)?;
                }
            }
            Ok(Rc::new(popup))
        }
    }

    pub(super) unsafe fn track(&self, window: HWND, button: HWND) -> Option<usize> {
        unsafe {
            let mut rect = RECT::default();
            GetWindowRect(button, &mut rect).ok()?;
            let command = TrackPopupMenu(self.0, TPM_RETURNCMD | TPM_NONOTIFY, rect.left, rect.bottom, None, window, None).0 as usize;
            (command != 0).then_some(command)
        }
    }

    unsafe fn set_item(&self, id: usize, enabled: bool, checked: bool) {
        unsafe {
            let _ = EnableMenuItem(self.0, id as u32, if enabled { MF_ENABLED } else { MF_GRAYED });
            CheckMenuItem(self.0, id as u32, if enabled && checked { MF_CHECKED.0 } else { MF_UNCHECKED.0 });
        }
    }
}

impl Drop for Popup {
    fn drop(&mut self) {
        let _ = unsafe { DestroyMenu(self.0) };
    }
}

#[derive(Clone, Copy, Eq, PartialEq)]
pub(super) enum Mode {
    Connecting,
    Reconnecting,
    Paused,
    ViewOnly,
    Ready,
    Controlling,
    RelativeMouse,
    Closing,
}

impl Mode {
    fn label(self) -> &'static str {
        match self {
            Self::Connecting => L::connecting.text(),
            Self::Reconnecting => L::reconnecting.text(),
            Self::Paused => L::paused.text(),
            Self::ViewOnly => L::view_only.text(),
            Self::Ready => L::released.text(),
            Self::Controlling => L::controlling.text(),
            Self::RelativeMouse => L::relative_lock.text(),
            Self::Closing => L::disconnecting.text(),
        }
    }

    fn tone(self) -> TextTone {
        match self {
            Self::Controlling | Self::RelativeMouse => TextTone::Emerald,
            Self::Reconnecting | Self::Paused => TextTone::Amber,
            _ => TextTone::Secondary,
        }
    }

    fn needs_release_hint(self) -> bool {
        matches!(self, Self::Controlling | Self::RelativeMouse)
    }
}

struct ToolbarLayout<const N: usize> {
    // Offsets relative to the toolbar, widths including padding, and row numbers.
    buttons: [(i32, i32, i32); N],
    width: i32,
    wrapped: bool,
}

struct TopBarGeometry {
    name_right: i32,
    tabs: Vec<(usize, RECT)>,
    add_btn: RECT,
    net_pill: RECT,
    mic_btn: RECT,
    control_center: RECT,
}

pub(super) enum TopBarAction {
    DisplayTab(usize),
    AddDisplay,
    ToggleNetworkPopover,
    ToggleHud,
    ConsumePopover,
    DismissPopover,
    ToggleMic,
    OpenControlCenter(POINT),
}

fn draw_text_str(dc: HDC, theme: &Theme, text: &str, rect: &RECT, role: FontRole, tone: TextTone, flags: DRAW_TEXT_FORMAT) {
    unsafe {
        let saved = SaveDC(dc);
        SelectObject(dc, theme.font(role).into());
        SetTextColor(dc, theme.color(tone));
        SetBkMode(dc, TRANSPARENT);
        let mut wide_text: Vec<u16> = text.encode_utf16().collect();
        let mut r = *rect;
        DrawTextW(dc, &mut wide_text, &mut r, flags);
        let _ = RestoreDC(dc, saved);
    }
}

fn fill_round_rect(dc: HDC, rect: &RECT, radius: i32, fill: COLORREF, border: COLORREF) {
    unsafe {
        let brush = CreateSolidBrush(fill);
        let pen = CreatePen(PS_SOLID, 1, border);
        let old_b = SelectObject(dc, brush.into());
        let old_p = SelectObject(dc, pen.into());
        let _ = RoundRect(dc, rect.left, rect.top, rect.right, rect.bottom, radius * 2, radius * 2);
        SelectObject(dc, old_p);
        SelectObject(dc, old_b);
        let _ = DeleteObject(pen.into());
        let _ = DeleteObject(brush.into());
    }
}

#[derive(Default)]
struct StatusNotice {
    text: String,
    input_until: Option<Instant>,
}

impl StatusNotice {
    fn new(text: &str, now: Instant) -> Self {
        Self { text: text.replace(char::is_control, " "), input_until: (text == L::input_blocked_elevated.text()).then(|| now + Duration::from_secs(8)) }
    }

    fn expired(&self, now: Instant) -> bool {
        self.input_until.is_some_and(|deadline| now >= deadline)
    }
}

pub(super) struct Chrome {
    pub(super) theme: Theme,
    heading: HWND,
    buttons: [HWND; TOOLBAR.len()],
    pin_button: HWND,
    /// Bounds of the two action groups, including padding for the separator.
    groups: Cell<[RECT; 2]>,
    compact: Cell<bool>,
    wrapped: Cell<bool>,
    full_screen: bool,
    full_screen_pinned: bool,
    full_screen_revealed: bool,
    full_screen_dock: Cell<RECT>,
    full_screen_dividers: Cell<[i32; 2]>,
    status: HWND,
    input_notice: HWND,
    notice_measurement: Cell<Option<(i32, i32)>>,
    metrics: HWND,
    mode: Mode,
    notice: StatusNotice,
    recording: Option<&'static str>,
    resolution: String,
    latency: Option<String>,
    frame_rate: Option<String>,
    connected_for: Option<String>,
    tailnet_route: Option<String>,
    hud_visible: bool,
    network_popover_open: bool,
    fullscreen_shortcut: String,
    host_name: std::cell::RefCell<String>,
    display_labels: Vec<String>,
    active_display: usize,
    bitrate: String,
    loss: String,
    bandwidth: String,
    quality: Rc<Popup>,
    input: Rc<Popup>,
    clipboard: Rc<Popup>,
    more: Rc<Popup>,
    settings: Rc<Popup>,
}

impl Chrome {
    pub(super) unsafe fn new(window: HWND, instance: HINSTANCE, dpi: u32, professional: bool) -> windows::core::Result<Self> {
        unsafe {
            let quality = Popup::new()?;
            for (index, (label, _)) in VIEWER_QUALITIES.iter().enumerate() {
                AppendMenuW(quality.0, MF_STRING, MENU_QUALITY + index, PCWSTR(wide(label).as_ptr()))?;
            }
            for (index, (label, _, _)) in SESSION_QUALITY_PRESETS.iter().enumerate() {
                AppendMenuW(quality.0, MF_STRING, MENU_PRESET + index, PCWSTR(wide(label).as_ptr()))?;
            }
            if professional {
                AppendMenuW(quality.0, MF_SEPARATOR, 0, PCWSTR::null())?;
                for (index, (label, _)) in PROFESSIONAL_QUALITY.iter().enumerate() {
                    AppendMenuW(quality.0, MF_STRING, MENU_SCENARIO + index, PCWSTR(wide(label).as_ptr()))?;
                }
                AppendMenuW(quality.0, MF_SEPARATOR, 0, PCWSTR::null())?;
                for id in QUALITY_FEEDBACK..QUALITY_FEEDBACK + 4 {
                    AppendMenuW(quality.0, MF_STRING | MF_GRAYED, id, w!(" "))?;
                }
            }
            let clipboard = Popup::items(&[(MENU_SEND_CLIPBOARD, L::clipboard_send.wide()), (MENU_REQUEST_CLIPBOARD, L::clipboard_get.wide())])?;
            // Each input command lives in this menu only, so its tick and enabled state have one home.
            let input = Popup::items(&[
                (MENU_RELEASE, L::release_shortcut.wide()),
                (MENU_VIEW_ONLY, L::view_only.wide()),
                (MENU_REQUEST_CONTROL, L::request_control.wide()),
                (MENU_WITHDRAW_CONTROL, L::withdraw_control.wide()),
                (MENU_RELATIVE_MOUSE, L::relative_mode.wide()),
                (MENU_GAMEPAD, L::gamepad_off.wide()),
                (0, PCWSTR::null()),
                (MENU_CAPS_ACTIONS, L::special_caps.wide()),
            ])?;
            let more = Popup::items(&[
                (MENU_PORT_MAPPING, L::tcp_port_mapping.wide()),
                (MENU_EXTENSIONS, L::session_actions.wide()),
                (MENU_PDF_PRINT, L::pdf_print.wide()),
                (MENU_SCREENSHOT, L::save_screenshot.wide()),
                (MENU_ANNOTATE, L::annotate.wide()),
                (MENU_CLEAR_ANNOTATION, L::clear_annotations.wide()),
                (MENU_TALK, L::hold_to_talk.wide()),
                (MENU_LISTEN, L::listen.wide()),
                (0, PCWSTR::null()),
                (super::tools::TYPE_TEXT, L::type_remote.wide()),
                (super::tools::CANCEL_TYPING, L::stop_typing.wide()),
                (0, PCWSTR::null()),
                (MENU_DISCONNECT, L::disconnect.wide()),
            ])?;
            for (id, _, label) in super::tools::DESKTOP {
                let title = wide(label);
                // Keep disconnect at the bottom of the native menu.
                InsertMenuW(more.0, MENU_DISCONNECT as u32, MF_BYCOMMAND | MF_STRING, id, PCWSTR(title.as_ptr()))?;
            }
            let settings =
                Popup::items(&[(MENU_AUTO_CLIPBOARD, L::clipboard_auto.wide()), (0, PCWSTR::null()), (MENU_FULL_SCREEN, L::bar_fullscreen_key.wide())])?;
            let control = |class, title, id, style| {
                CreateWindowExW(WINDOW_EX_STYLE(0), class, title, WS_CHILD | style, 0, 0, 0, 0, Some(window), Some(HMENU(id as _)), Some(instance), None)
            };
            let mut buttons = [HWND::default(); TOOLBAR.len()];
            for (button, (id, label, _)) in buttons.iter_mut().zip(TOOLBAR) {
                *button = control(w!("BUTTON"), label.wide(), id, WS_TABSTOP | WINDOW_STYLE(BS_OWNERDRAW as u32))?;
            }
            let pin_button = control(w!("BUTTON"), L::bar_pin.wide(), MENU_PIN_TOOLBAR, WS_TABSTOP | WINDOW_STYLE(BS_OWNERDRAW as u32))?;
            let chrome = Self {
                theme: Theme::new(dpi),
                heading: control(w!("STATIC"), L::remote_desktop.wide(), 0, STATUS_STYLE)?,
                buttons,
                pin_button,
                groups: Cell::default(),
                compact: Cell::new(false),
                wrapped: Cell::new(false),
                full_screen: false,
                full_screen_pinned: true,
                full_screen_revealed: true,
                full_screen_dock: Cell::default(),
                full_screen_dividers: Cell::default(),
                status: control(w!("STATIC"), w!(""), 0, STATUS_STYLE)?,
                // The normal single-line status uses ellipsis. Keep both remedies visible at narrow widths.
                notice_measurement: Cell::new(None),
                input_notice: control(w!("STATIC"), L::input_blocked_elevated.wide(), 0, WINDOW_STYLE(0x0080))?,
                metrics: control(w!("STATIC"), w!(""), 0, STATUS_STYLE | STATUS_ALIGN_RIGHT)?,
                mode: Mode::Connecting,
                notice: StatusNotice::default(),
                recording: None,
                resolution: String::new(),
                latency: None,
                frame_rate: None,
                connected_for: None,
                tailnet_route: None,
                hud_visible: true,
                network_popover_open: false,
                fullscreen_shortcut: "Ctrl+Alt+Enter".to_string(),
                host_name: std::cell::RefCell::new(L::remote_desktop.text().to_string()),
                display_labels: Vec::new(),
                active_display: 0,
                bitrate: String::new(),
                loss: String::new(),
                bandwidth: String::new(),
                quality: Rc::new(quality),
                input,
                clipboard,
                more,
                settings,
            };
            chrome.theme.apply_window_frame(window);
            chrome.apply_fonts();
            chrome.update_status_text();
            Ok(chrome)
        }
    }

    unsafe fn apply_fonts(&self) {
        unsafe {
            for (controls, role) in [
                (self.buttons.as_slice(), FontRole::Body),
                (&[self.pin_button], FontRole::Body),
                (&[self.heading], FontRole::Emphasis),
                (&[self.status, self.input_notice, self.metrics], FontRole::Small),
            ] {
                for &control in controls {
                    SendMessageW(control, WM_SETFONT, Some(WPARAM(self.theme.font(role).0 as usize)), Some(LPARAM(1)));
                }
            }
        }
    }

    pub(super) unsafe fn set_dpi(&mut self, dpi: u32) {
        self.notice_measurement.set(None);
        let previous = std::mem::replace(&mut self.theme, Theme::new(dpi));
        unsafe { self.apply_fonts() };
        drop(previous);
    }

    pub(super) fn shows_status_bar(&self) -> bool {
        self.recording.is_some() || !self.notice.text.trim().is_empty() || matches!(self.mode, Mode::Paused | Mode::ViewOnly | Mode::Reconnecting)
    }

    pub(super) fn shows_input_notice(&self) -> bool {
        self.notice.input_until.is_some()
    }

    fn input_notice_height(&self, width: i32) -> i32 {
        if !self.shows_input_notice() {
            return 0;
        }
        // viewport() also runs for each pointer event and video frame.
        let available = (width - 2 * self.theme.scale(14)).max(1);
        if let Some((measured, height)) = self.notice_measurement.get()
            && measured == available
        {
            return height;
        }
        let mut area = RECT { right: available, ..Default::default() };
        let mut text: Vec<u16> = self.notice.text.encode_utf16().collect();
        let required = unsafe {
            let dc = GetDC(Some(self.input_notice));
            let old = SelectObject(dc, self.theme.font(FontRole::Small).into());
            let height = DrawTextW(dc, &mut text, &mut area, DT_CALCRECT | DT_WORDBREAK | DT_NOPREFIX);
            SelectObject(dc, old);
            ReleaseDC(Some(self.input_notice), dc);
            height
        };
        if required <= 0 {
            return self.theme.scale(56);
        }
        let height = required + self.theme.scale(8);
        self.notice_measurement.set(Some((available, height)));
        height
    }

    pub(super) fn viewport(&self, mut client: RECT, full_screen: bool) -> RECT {
        if !full_screen {
            let extra = if self.wrapped.get() { EXTRA_ROW } else { 0 };
            client.top = self.theme.scale(TOOLBAR_HEIGHT + extra).min(client.bottom);
        }
        if self.shows_status_bar() {
            client.bottom = (client.bottom - self.theme.scale(STATUS_HEIGHT) - self.input_notice_height(client.right)).max(client.top);
        }
        client
    }

    pub(super) fn set_hud_visible(&mut self, visible: bool) {
        self.hud_visible = visible;
    }

    pub(super) fn hud_visible(&self) -> bool {
        self.hud_visible
    }

    pub(super) fn toggle_network_popover(&mut self) {
        self.network_popover_open = !self.network_popover_open;
    }

    pub(super) fn close_network_popover(&mut self) {
        self.network_popover_open = false;
    }

    pub(super) fn set_display_tabs(&mut self, labels: Vec<String>, active: usize) {
        self.display_labels = labels;
        self.active_display = active.min(self.display_labels.len().saturating_sub(1));
    }

    fn has_menu(button: HWND) -> bool {
        matches!(unsafe { GetDlgCtrlID(button) } as usize, TOOL_DISPLAY | TOOL_QUALITY | TOOL_INPUT | TOOL_CLIPBOARD | TOOL_MORE | TOOL_SETTINGS)
    }

    fn label_width(&self, button: HWND) -> i32 {
        unsafe {
            let mut label = [0u16; 32];
            let length = GetWindowTextW(button, &mut label) as usize;
            let dc = GetDC(Some(button));
            let font = SelectObject(dc, self.theme.font(FontRole::Body).into());
            let mut width = Theme::button_text_width(dc, &mut label[..length]);
            if button == self.button(MENU_REMOTE_AUDIO) {
                // The audio control can switch names without a resize.
                for title in [L::bar_mute, L::bar_unmute] {
                    let title = title.wide();
                    let text = title.as_wide();
                    label[..text.len()].copy_from_slice(text);
                    width = width.max(Theme::button_text_width(dc, &mut label[..text.len()]));
                }
            }
            if button == self.pin_button {
                // Pinning switches to semibold without resizing the dock.
                SelectObject(dc, self.theme.font(FontRole::Emphasis).into());
                width = width.max(Theme::button_text_width(dc, &mut label[..length]));
            }
            SelectObject(dc, font);
            ReleaseDC(Some(button), dc);
            width + if Self::has_menu(button) { self.theme.menu_indicator_width() } else { 0 }
        }
    }

    fn button_width(&self, button: HWND, text: i32, compact: bool) -> i32 {
        let icon = button != self.pin_button && (!compact || button == self.button(MENU_DISCONNECT));
        let inset = if compact { COMPACT_INSET } else { BUTTON_INSET };
        text + 2 * self.theme.scale(inset) + self.theme.scale(2) + if icon { self.theme.scale(ICON_SPACE) } else { 0 }
    }

    // A monitor can have fewer logical pixels than the minimum track size.
    // Try a tighter single row, then wrap without shrinking the glyphs or hit targets.
    fn arrange<const N: usize>(&self, order: [(HWND, i32); N], limit: i32, split: usize) -> ToolbarLayout<N> {
        let labels = order.map(|(button, _)| self.label_width(button));
        let widths = |compact| std::array::from_fn::<_, N, _>(|i| self.button_width(order[i].0, labels[i], compact));
        let row_width =
            |sizes: &[i32; N], start: usize, end: usize| sizes[start..end].iter().sum::<i32>() + order[start..end - 1].iter().map(|(_, gap)| gap).sum::<i32>();
        let wide = widths(false);
        let tight = widths(true);
        let wrapped = row_width(&tight, 0, N) > limit;
        let end = if wrapped { split } else { N };
        let needed = |sizes: &[i32; N]| {
            let first = row_width(sizes, 0, end);
            if wrapped { first.max(row_width(sizes, split, N)) } else { first }
        };
        let compact = needed(&wide) > limit;
        self.compact.set(compact);
        let sizes = if compact { tight } else { wide };
        let width = needed(&sizes).min(limit.max(0));
        let mut buttons = [(0, 0, 0); N];
        let mut place = |start: usize, end: usize, row: i32| {
            let total = row_width(&sizes, start, end);
            let mut x = (width - total).max(0) / 2;
            let content = sizes[start..end].iter().sum::<i32>().max(1);
            let available = (width - total + content).clamp(0, content);
            for i in start..end {
                let w = sizes[i] * available / content;
                buttons[i] = (x, w, row);
                x += w + order[i].1;
            }
        };
        place(0, end, 0);
        if wrapped {
            place(split, N, 1);
        }
        ToolbarLayout { buttons, width, wrapped }
    }

    pub(super) fn set_heading(&self, name: &str) {
        let cleaned = name.replace(char::is_control, " ");
        let label = if cleaned.trim().is_empty() { L::remote_desktop.text() } else { cleaned.trim() };
        *self.host_name.borrow_mut() = label.to_string();
        let text = wide(&format!("●  {label}"));
        let _ = unsafe { SetWindowTextW(self.heading, PCWSTR(text.as_ptr())) };
    }

    pub(super) fn set_fullscreen_shortcut(&mut self, shortcut: &str) {
        self.fullscreen_shortcut = shortcut.to_string();
        self.refresh_fullscreen_menu_label();
    }

    fn fullscreen_menu_text(&self) -> String {
        let base = if self.full_screen { L::bar_exit_key.text() } else { L::bar_fullscreen_key.text() };
        let title = base.split_once('\t').map_or(base, |(prefix, _)| prefix);
        format!("{title}\t{}", self.fullscreen_shortcut)
    }

    fn refresh_fullscreen_menu_label(&self) {
        let menu_label = wide(&self.fullscreen_menu_text());
        let _ = unsafe { ModifyMenuW(self.settings.0, MENU_FULL_SCREEN as u32, MF_BYCOMMAND | MF_STRING, MENU_FULL_SCREEN, PCWSTR(menu_label.as_ptr())) };
    }

    pub(super) fn set_full_screen(&mut self, full_screen: bool) {
        self.full_screen = full_screen;
        self.full_screen_revealed = true;
        let button_label = if full_screen { L::bar_exit_fullscreen.wide() } else { L::bar_fullscreen.wide() };
        unsafe {
            let _ = SetWindowTextW(self.button(MENU_FULL_SCREEN), button_label);
        }
        self.refresh_fullscreen_menu_label();
    }

    pub(super) fn toggle_full_screen_pin(&mut self) -> bool {
        self.full_screen_pinned = !self.full_screen_pinned;
        self.full_screen_revealed = true;
        let _ = unsafe { InvalidateRect(Some(self.pin_button), None, true) };
        self.full_screen_pinned
    }

    pub(super) fn full_screen_toolbar_visible(&self) -> bool {
        self.full_screen && (self.full_screen_pinned || self.full_screen_revealed)
    }

    pub(super) fn update_full_screen_hover(&mut self, y: i32) -> bool {
        if !self.full_screen || self.full_screen_pinned {
            return false;
        }
        if !self.full_screen_revealed && y <= self.theme.scale(FULLSCREEN_REVEAL_STRIP) {
            self.full_screen_revealed = true;
            return true;
        }
        if self.full_screen_revealed && y > self.full_screen_dock.get().bottom + self.theme.scale(FULLSCREEN_HIDE_MARGIN) {
            self.full_screen_revealed = false;
            return true;
        }
        false
    }

    pub(super) fn point_in_full_screen_dock(&self, x: i32, y: i32) -> bool {
        if !self.full_screen_toolbar_visible() {
            return false;
        }
        let dock = self.full_screen_dock.get();
        x >= dock.left && x <= dock.right && y >= dock.top && y <= dock.bottom
    }

    fn row_width(&self, compact: bool) -> i32 {
        let buttons = self.buttons.map(|button| self.button_width(button, self.label_width(button), compact));
        let gaps = TOOLBAR.iter().map(|&(_, _, gap)| self.theme.scale(gap)).sum::<i32>();
        buttons.iter().sum::<i32>() + gaps + 2 * (self.theme.scale(14) + self.theme.scale(GROUP_PAD))
    }

    pub(super) fn compact_width(&self) -> i32 {
        self.row_width(true)
    }

    pub(super) unsafe fn layout(&self, client: RECT, full_screen: bool) {
        unsafe {
            let px = |value| self.theme.scale(value);
            let inset = px(14);
            let hide = SWP_NOZORDER | SWP_NOACTIVATE | SWP_HIDEWINDOW;
            let height = self.input_notice_height(client.right);
            let notice_flags = if height > 0 { SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW } else { hide };
            let _ = SetWindowPos(self.input_notice, None, inset, client.bottom - height, (client.right - 2 * inset).max(0), height, notice_flags);
            if full_screen {
                let _ = SetWindowPos(self.heading, None, 0, 0, 0, 0, hide);
                let _ = SetWindowPos(self.metrics, None, 0, 0, 0, 0, hide);
                let status_flags = if self.shows_status_bar() { SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW } else { hide };
                let footer_y = self.viewport(client, true).bottom + px(1) + px(STATUS_HEIGHT - 26) / 2;
                let _ = SetWindowPos(self.status, None, inset, footer_y, (client.right - 2 * inset).max(0), px(26), status_flags);
                let show_dock = self.full_screen_pinned || self.full_screen_revealed;
                if !show_dock {
                    self.full_screen_dock.set(RECT::default());
                    self.full_screen_dividers.set([0, 0]);
                    for button in self.buttons.into_iter().chain([self.pin_button]) {
                        let _ = SetWindowPos(button, None, 0, 0, 0, 0, hide);
                    }
                    return;
                }
                // Order matches macOS FullScreenToolbar: display/quality/input/clipboard | audio/more/settings/pin | exit fullscreen / disconnect
                let order = [
                    (self.buttons[0], px(2)),
                    (self.buttons[1], px(2)),
                    (self.buttons[2], px(2)),
                    (self.buttons[3], px(11)),
                    (self.buttons[4], px(2)),
                    (self.buttons[6], px(2)),
                    (self.buttons[7], px(2)),
                    (self.pin_button, px(11)),
                    (self.buttons[5], px(2)),
                    (self.buttons[8], 0),
                ];
                let pad_x = px(FULLSCREEN_DOCK_PAD_X);
                let margin = px(16);
                let layout = self.arrange(order, client.right - 2 * (margin + pad_x), 5);
                let dock_width = layout.width + 2 * pad_x;
                let dock_left = ((client.right - dock_width) / 2).max(margin);
                let dock_top = if self.full_screen_pinned { 0 } else { px(FULLSCREEN_DOCK_FLOAT_TOP) };
                let dock_height = px(FULLSCREEN_DOCK_HEIGHT) * if layout.wrapped { 2 } else { 1 };
                let dock = RECT { left: dock_left, top: dock_top, right: dock_left + dock_width, bottom: dock_top + dock_height };
                self.full_screen_dock.set(dock);
                let show = SWP_NOACTIVATE | SWP_SHOWWINDOW;
                let mut dividers = [0, 0];
                for (index, ((button, gap), (offset, width, row))) in order.into_iter().zip(layout.buttons).enumerate() {
                    let x = dock.left + pad_x + offset;
                    let y = dock.top + row * px(FULLSCREEN_DOCK_HEIGHT) + (px(FULLSCREEN_DOCK_HEIGHT) - px(28)) / 2;
                    let _ = SetWindowPos(button, Some(HWND_TOP), x, y, width, px(28), show);
                    if !layout.wrapped && (index == 3 || index == 7) {
                        dividers[index / 4] = x + width + gap / 2;
                    }
                }
                self.full_screen_dividers.set(dividers);
                return;
            }

            let _ = SetWindowPos(self.pin_button, None, 0, 0, 0, 0, hide);
            let _ = SetWindowPos(self.heading, None, 0, 0, 0, 0, hide);
            for &button in &self.buttons {
                let _ = SetWindowPos(button, None, 0, 0, 0, 0, hide);
            }
            self.full_screen_dock.set(RECT::default());
            self.full_screen_dividers.set([0, 0]);
            self.wrapped.set(false);
            self.groups.set([RECT::default(); 2]);
            let flags = SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW;
            if self.shows_status_bar() {
                let footer_y = self.viewport(client, false).bottom + px(1) + px(STATUS_HEIGHT - 26) / 2;
                let metrics_width = (client.right * 11 / 20).min(px(540));
                let _ = SetWindowPos(self.status, None, inset, footer_y, (client.right - metrics_width - 2 * inset).max(0), px(26), flags);
                let _ = SetWindowPos(self.metrics, None, client.right - metrics_width, footer_y, (metrics_width - inset).max(0), px(26), flags);
            } else {
                let _ = SetWindowPos(self.status, None, 0, 0, 0, 0, hide);
                let _ = SetWindowPos(self.metrics, None, 0, 0, 0, 0, hide);
            }
        }
    }

    fn topbar_rects(&self, client: RECT) -> TopBarGeometry {
        let dpi = ((self.theme.scale(960) + 5) / 10).max(84) as u32;
        let name = self.host_name.borrow();
        let char_counts: Vec<usize> = self.display_labels.iter().map(|s| s.chars().count()).collect();
        let layout = crate::settings_layout::compute_viewer_topbar(client.right, dpi, TOOLBAR_HEIGHT, name.chars().count(), &char_counts, self.active_display);
        let to_win = |r: crate::settings_layout::LayoutRect| RECT { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
        TopBarGeometry {
            name_right: layout.name_right,
            tabs: layout.tabs.into_iter().map(|(idx, r)| (idx, to_win(r))).collect(),
            add_btn: to_win(layout.add_btn),
            net_pill: to_win(layout.net_pill),
            mic_btn: to_win(layout.mic_btn),
            control_center: to_win(layout.control_center),
        }
    }

    fn popover_rect(&self, client: RECT, viewport: RECT) -> RECT {
        let px = |v: i32| self.theme.scale(v);
        let g = self.topbar_rects(client);
        let w = px(268);
        let h = px(208);
        let left = g.net_pill.left.min((client.right - w - px(12)).max(px(12)));
        let top = viewport.top + px(6);
        RECT { left, top, right: left + w, bottom: top + h }
    }

    pub(super) fn hit_test_topbar(&self, client: RECT, viewport: RECT, pt: POINT) -> Option<TopBarAction> {
        let contains = |r: &RECT| pt.x >= r.left && pt.x < r.right && pt.y >= r.top && pt.y < r.bottom;
        if self.network_popover_open {
            let pop = self.popover_rect(client, viewport);
            if contains(&pop) {
                let px = |v: i32| self.theme.scale(v);
                let toggle = RECT { left: pop.left + px(12), top: pop.bottom - px(44), right: pop.right - px(12), bottom: pop.bottom - px(10) };
                if contains(&toggle) {
                    return Some(TopBarAction::ToggleHud);
                }
                return Some(TopBarAction::ConsumePopover);
            }
            if pt.y >= viewport.top {
                return Some(TopBarAction::DismissPopover);
            }
        }
        if pt.y >= viewport.top {
            return None;
        }
        let g = self.topbar_rects(client);
        for &(idx, ref r) in &g.tabs {
            if contains(r) {
                return Some(TopBarAction::DisplayTab(idx));
            }
        }
        if contains(&g.add_btn) {
            return Some(TopBarAction::AddDisplay);
        }
        if contains(&g.net_pill) {
            return Some(TopBarAction::ToggleNetworkPopover);
        }
        if contains(&g.mic_btn) {
            return Some(TopBarAction::ToggleMic);
        }
        if contains(&g.control_center) {
            return Some(TopBarAction::OpenControlCenter(POINT { x: g.control_center.left, y: g.control_center.bottom }));
        }
        None
    }

    pub(super) unsafe fn show_control_center(&self, window: HWND, display: &Popup, anchor: POINT) {
        unsafe {
            let Ok(root) = CreatePopupMenu() else { return };
            let Ok(window_menu) = CreatePopupMenu() else {
                let _ = DestroyMenu(root);
                return;
            };
            let Ok(audio_menu) = CreatePopupMenu() else {
                let _ = DestroyMenu(window_menu);
                let _ = DestroyMenu(root);
                return;
            };
            let Ok(security_menu) = CreatePopupMenu() else {
                let _ = DestroyMenu(audio_menu);
                let _ = DestroyMenu(window_menu);
                let _ = DestroyMenu(root);
                return;
            };
            let fs_item = wide(&format!("进入/退出全屏\t{}", self.fullscreen_shortcut));
            let _ = AppendMenuW(window_menu, MF_STRING, MENU_FULL_SCREEN, PCWSTR(fs_item.as_ptr()));
            let _ = AppendMenuW(audio_menu, MF_STRING, MENU_REMOTE_AUDIO, w!("远端声音开关"));
            let _ = AppendMenuW(audio_menu, MF_STRING, MENU_TALK, L::hold_to_talk.wide());
            let _ = AppendMenuW(audio_menu, MF_STRING, MENU_LISTEN, L::listen.wide());
            let _ = AppendMenuW(security_menu, MF_STRING, MENU_VIEW_ONLY, L::view_only.wide());
            let _ = AppendMenuW(security_menu, MF_STRING, MENU_REQUEST_CONTROL, L::request_control.wide());
            let _ = AppendMenuW(security_menu, MF_STRING, MENU_WITHDRAW_CONTROL, L::withdraw_control.wide());
            let _ = AppendMenuW(security_menu, MF_STRING, MENU_RELEASE, L::release_shortcut.wide());

            let _ = AppendMenuW(root, MF_POPUP, display.0.0 as usize, w!("屏幕切换"));
            let _ = AppendMenuW(root, MF_POPUP, self.quality.0.0 as usize, w!("画质"));
            let _ = AppendMenuW(root, MF_POPUP, window_menu.0 as usize, w!("窗口"));
            let _ = AppendMenuW(root, MF_POPUP, audio_menu.0 as usize, w!("声音"));
            let _ = AppendMenuW(root, MF_POPUP, security_menu.0 as usize, w!("安全"));
            let _ = AppendMenuW(root, MF_POPUP, self.input.0.0 as usize, w!("外设与输入"));
            let _ = AppendMenuW(root, MF_POPUP, self.clipboard.0.0 as usize, w!("剪贴板"));
            let _ = AppendMenuW(root, MF_POPUP, self.more.0.0 as usize, w!("工具 / 更多"));
            let _ = AppendMenuW(root, MF_SEPARATOR, 0, PCWSTR::null());
            let root_fs = wide(&format!("{}\t{}", if self.full_screen { "退出全屏" } else { "进入全屏" }, self.fullscreen_shortcut));
            let _ = AppendMenuW(root, MF_STRING, MENU_FULL_SCREEN, PCWSTR(root_fs.as_ptr()));
            let _ = AppendMenuW(root, MF_STRING, MENU_DISCONNECT, w!("退出远控"));

            let mut screen = anchor;
            let _ = ClientToScreen(window, &mut screen);
            let _ = TrackPopupMenu(root, TPM_LEFTALIGN | TPM_TOPALIGN, screen.x, screen.y, Some(0), window, None);

            // Detach owned persistent submenus before destroying the transient root menu.
            for sub in [display.0, self.quality.0, self.input.0, self.clipboard.0, self.more.0] {
                let _ = RemoveMenu(root, sub.0 as u32, MF_BYCOMMAND);
            }
            let _ = DestroyMenu(root);
        }
    }

    pub(super) unsafe fn paint_bands(&self, target: &ID2D1HwndRenderTarget, brush: &ID2D1SolidColorBrush, client: RECT, viewport: RECT) {
        unsafe {
            let fill = |top, bottom, surface| {
                brush.SetColor(&color_for_target(self.theme.surface_color(surface)));
                target.FillRectangle(&D2D_RECT_F { left: 0.0, top: top as f32, right: client.right as f32, bottom: bottom as f32 }, brush);
            };
            fill(0, viewport.top, Surface::Toolbar);
            fill(viewport.top - 1, viewport.top, Surface::Hairline);
            if viewport.bottom < client.bottom {
                fill(viewport.bottom, client.bottom, Surface::Sidebar);
                fill(viewport.bottom, viewport.bottom + 1, Surface::Hairline);
            }
            if let Ok(interop) = target.cast::<ID2D1GdiInteropRenderTarget>()
                && let Ok(dc) = interop.GetDC(D2D1_DC_INITIALIZE_MODE_COPY)
            {
                let px = |v: i32| self.theme.scale(v);
                let g = self.topbar_rects(client);
                let name = self.host_name.borrow();
                let name_r = RECT { left: px(14), top: 0, right: g.name_right.max(px(40)), bottom: viewport.top };
                draw_text_str(dc, &self.theme, &name, &name_r, FontRole::Emphasis, TextTone::Ink, DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS);
                self.theme.draw_icon(dc, NavigationIcon::Shield, name_r.right + px(2), px(12), COLORREF(0x005CC628));

                for &(idx, ref r) in &g.tabs {
                    let Some(label) = self.display_labels.get(idx) else { continue };
                    let active = idx == self.active_display;
                    let bg = if active { self.theme.surface_color(Surface::Card) } else { self.theme.surface_color(Surface::Sidebar) };
                    let border = if active { self.theme.surface_color(Surface::Hairline) } else { bg };
                    fill_round_rect(dc, r, px(6), bg, border);
                    let tone = if active { TextTone::Ink } else { TextTone::Secondary };
                    draw_text_str(dc, &self.theme, label, r, FontRole::Small, tone, DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS);
                }

                fill_round_rect(dc, &g.add_btn, px(6), self.theme.surface_color(Surface::Sidebar), self.theme.surface_color(Surface::Sidebar));
                draw_text_str(dc, &self.theme, "+", &g.add_btn, FontRole::Body, TextTone::Secondary, DT_CENTER | DT_VCENTER | DT_SINGLELINE);

                let net_bg = if self.network_popover_open { self.theme.surface_color(Surface::Sidebar) } else { self.theme.surface_color(Surface::Toolbar) };
                fill_round_rect(dc, &g.net_pill, px(6), net_bg, net_bg);
                self.theme.draw_signal_bars(dc, g.net_pill.left + px(8), g.net_pill.top + px(7), 4, COLORREF(0x005CC628));
                let timer = self.connected_for.as_deref().unwrap_or("00:00:00");
                let timer_r = RECT { left: g.net_pill.left + px(26), top: g.net_pill.top, right: g.net_pill.right - px(4), bottom: g.net_pill.bottom };
                draw_text_str(dc, &self.theme, timer, &timer_r, FontRole::Small, TextTone::Ink, DT_LEFT | DT_VCENTER | DT_SINGLELINE);

                fill_round_rect(dc, &g.mic_btn, px(6), self.theme.surface_color(Surface::Sidebar), self.theme.surface_color(Surface::Sidebar));
                self.theme.draw_icon(dc, NavigationIcon::Mic, g.mic_btn.left + px(6), g.mic_btn.top + px(6), self.theme.color(TextTone::Ink));

                fill_round_rect(dc, &g.control_center, px(6), self.theme.surface_color(Surface::Card), self.theme.surface_color(Surface::Hairline));
                let cc_r = RECT {
                    left: g.control_center.left + px(8),
                    top: g.control_center.top,
                    right: g.control_center.right - px(8),
                    bottom: g.control_center.bottom,
                };
                draw_text_str(dc, &self.theme, "控制中心", &cc_r, FontRole::Small, TextTone::Ink, DT_CENTER | DT_VCENTER | DT_SINGLELINE);
                let _ = interop.ReleaseDC(None);
            }
        }
    }

    pub(super) unsafe fn paint_network_popover(&self, target: &ID2D1HwndRenderTarget, brush: &ID2D1SolidColorBrush, client: RECT, viewport: RECT) {
        if !self.network_popover_open {
            return;
        }
        let pop = self.popover_rect(client, viewport);
        let px = |v: i32| self.theme.scale(v);
        unsafe {
            let rect = D2D_RECT_F { left: pop.left as f32, top: pop.top as f32, right: pop.right as f32, bottom: pop.bottom as f32 };
            let r = px(10) as f32;
            brush.SetColor(&color_for_target(self.theme.surface_color(Surface::Card)));
            target.FillRoundedRectangle(&D2D1_ROUNDED_RECT { rect, radiusX: r, radiusY: r }, brush);
            brush.SetColor(&color_for_target(self.theme.surface_color(Surface::Hairline)));
            target.DrawRoundedRectangle(&D2D1_ROUNDED_RECT { rect, radiusX: r, radiusY: r }, brush, 1.0, None);
            if let Ok(interop) = target.cast::<ID2D1GdiInteropRenderTarget>()
                && let Ok(dc) = interop.GetDC(D2D1_DC_INITIALIZE_MODE_COPY)
            {
                let header = RECT { left: pop.left + px(14), top: pop.top + px(10), right: pop.right - px(14), bottom: pop.top + px(30) };
                let route = self.tailnet_route.as_deref().unwrap_or("网络质量");
                draw_text_str(dc, &self.theme, route, &header, FontRole::Emphasis, TextTone::Ink, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
                let cells = [
                    ("延迟", self.latency.as_deref().unwrap_or("--")),
                    ("帧率", self.frame_rate.as_deref().unwrap_or("--")),
                    ("码率", if self.bitrate.is_empty() { "--" } else { self.bitrate.as_str() }),
                    ("丢包率", if self.loss.is_empty() { "--" } else { self.loss.as_str() }),
                ];
                let cell_w = (pop.right - pop.left - px(36)) / 2;
                let cell_h = px(52);
                for (i, (label, val)) in cells.iter().enumerate() {
                    let col = (i % 2) as i32;
                    let row = (i / 2) as i32;
                    let cx = pop.left + px(14) + col * (cell_w + px(8));
                    let cy = pop.top + px(38) + row * (cell_h + px(8));
                    let cr = RECT { left: cx, top: cy, right: cx + cell_w, bottom: cy + cell_h };
                    fill_round_rect(dc, &cr, px(6), self.theme.surface_color(Surface::Sidebar), self.theme.surface_color(Surface::Hairline));
                    let lr = RECT { left: cx + px(8), top: cy + px(6), right: cr.right - px(8), bottom: cy + px(22) };
                    let vr = RECT { left: cx + px(8), top: cy + px(24), right: cr.right - px(8), bottom: cr.bottom - px(6) };
                    draw_text_str(dc, &self.theme, label, &lr, FontRole::Small, TextTone::Muted, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
                    draw_text_str(dc, &self.theme, val, &vr, FontRole::Emphasis, TextTone::Ink, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
                }
                let toggle_r = RECT { left: pop.left + px(14), top: pop.bottom - px(40), right: pop.right - px(58), bottom: pop.bottom - px(14) };
                draw_text_str(dc, &self.theme, "右下角悬浮展示状态信息", &toggle_r, FontRole::Small, TextTone::Ink, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
                let sw_r = RECT { left: pop.right - px(50), top: pop.bottom - px(37), right: pop.right - px(14), bottom: pop.bottom - px(17) };
                self.theme.draw_toggle_switch(dc, &sw_r, self.hud_visible, true);
                let _ = interop.ReleaseDC(None);
            }
        }
    }

    pub(super) unsafe fn paint_network_hud(&self, target: &ID2D1HwndRenderTarget, brush: &ID2D1SolidColorBrush, viewport: RECT) {
        if !self.hud_visible || !matches!(self.mode, Mode::ViewOnly | Mode::Ready | Mode::Controlling | Mode::RelativeMouse) {
            return;
        }
        let px = |v: i32| self.theme.scale(v);
        let hud_w = px(152);
        let line_h = px(15);
        let pad_x = px(10);
        let pad_y = px(8);
        let lines = [
            self.connected_for.as_deref().unwrap_or("--:--:--").to_string(),
            self.tailnet_route.as_deref().unwrap_or("--").to_string(),
            self.frame_rate.as_deref().unwrap_or("-- fps").to_string(),
            if self.bitrate.is_empty() { "--".to_string() } else { self.bitrate.clone() },
            self.latency.as_deref().unwrap_or("-- ms").to_string(),
            if self.resolution.is_empty() { "--".to_string() } else { self.resolution.clone() },
            if self.loss.is_empty() { "--".to_string() } else { self.loss.clone() },
            if self.bandwidth.is_empty() { "--".to_string() } else { self.bandwidth.clone() },
        ];
        let hud_h = pad_y * 2 + line_h * lines.len() as i32;
        let right = viewport.right - px(16);
        let bottom = viewport.bottom - px(48);
        let left = (right - hud_w).max(viewport.left + px(8));
        let top = (bottom - hud_h).max(viewport.top + px(8));
        if right - left < px(60) || bottom - top < px(40) {
            return;
        }
        unsafe {
            let rect = D2D_RECT_F { left: left as f32, top: top as f32, right: right as f32, bottom: bottom as f32 };
            let r = px(8) as f32;
            brush.SetColor(&D2D1_COLOR_F { r: 0.08, g: 0.08, b: 0.09, a: 0.74 });
            target.FillRoundedRectangle(&D2D1_ROUNDED_RECT { rect, radiusX: r, radiusY: r }, brush);
            brush.SetColor(&D2D1_COLOR_F { r: 1.0, g: 1.0, b: 1.0, a: 0.14 });
            target.DrawRoundedRectangle(&D2D1_ROUNDED_RECT { rect, radiusX: r, radiusY: r }, brush, 1.0, None);
            if let Ok(interop) = target.cast::<ID2D1GdiInteropRenderTarget>()
                && let Ok(dc) = interop.GetDC(D2D1_DC_INITIALIZE_MODE_COPY)
            {
                let saved = windows::Win32::Graphics::Gdi::SaveDC(dc);
                windows::Win32::Graphics::Gdi::SelectObject(dc, self.theme.font(FontRole::Code).into());
                windows::Win32::Graphics::Gdi::SetTextColor(dc, COLORREF(0x00F5F5F7));
                windows::Win32::Graphics::Gdi::SetBkMode(dc, windows::Win32::Graphics::Gdi::TRANSPARENT);
                for (i, line) in lines.iter().enumerate() {
                    let mut text: Vec<u16> = line.encode_utf16().collect();
                    let mut tr =
                        RECT { left: left + pad_x, top: top + pad_y + i as i32 * line_h, right: right - pad_x, bottom: top + pad_y + (i as i32 + 1) * line_h };
                    windows::Win32::Graphics::Gdi::DrawTextW(
                        dc,
                        &mut text,
                        &mut tr,
                        windows::Win32::Graphics::Gdi::DT_LEFT | windows::Win32::Graphics::Gdi::DT_SINGLELINE | windows::Win32::Graphics::Gdi::DT_VCENTER,
                    );
                }
                let _ = windows::Win32::Graphics::Gdi::RestoreDC(dc, saved);
                let _ = interop.ReleaseDC(None);
            }
        }
    }

    pub(super) unsafe fn paint_full_screen_overlay(&self, target: &ID2D1HwndRenderTarget, brush: &ID2D1SolidColorBrush, client: RECT) {
        unsafe {
            let px = |value| self.theme.scale(value) as f32;
            if self.full_screen_pinned || self.full_screen_revealed {
                let dock = self.full_screen_dock.get();
                if dock.right <= dock.left || dock.bottom <= dock.top {
                    return;
                }
                let radius = px(11);
                let top = if self.full_screen_pinned { -radius } else { dock.top as f32 + 0.5 };
                let rect = D2D_RECT_F { left: dock.left as f32 + 0.5, top, right: dock.right as f32 - 0.5, bottom: dock.bottom as f32 - 0.5 };
                let shadow_rect = D2D_RECT_F { left: rect.left - 1.0, top: rect.top + 3.0, right: rect.right + 1.0, bottom: rect.bottom + 4.0 };
                brush.SetColor(&D2D1_COLOR_F { r: 0.0, g: 0.0, b: 0.0, a: 0.24 });
                target.FillRoundedRectangle(&D2D1_ROUNDED_RECT { rect: shadow_rect, radiusX: radius + 1.0, radiusY: radius + 1.0 }, brush);

                let outline = D2D1_ROUNDED_RECT { rect, radiusX: radius, radiusY: radius };
                brush.SetColor(&color_for_target(self.theme.surface_color(Surface::Card)));
                target.FillRoundedRectangle(&outline, brush);
                brush.SetColor(&color_for_target(self.theme.surface_color(Surface::Hairline)));
                target.DrawRoundedRectangle(&outline, brush, 1.0, None);

                let div_top = dock.top as f32 + px(9);
                let div_bottom = dock.bottom as f32 - px(9);
                for x in self.full_screen_dividers.get() {
                    if x > dock.left && x < dock.right {
                        target.FillRectangle(&D2D_RECT_F { left: x as f32, top: div_top, right: x as f32 + 1.0, bottom: div_bottom }, brush);
                    }
                }
            } else {
                // Subtle macOS-style top edge grab handle when the fullscreen dock is auto-hidden.
                let width = px(64);
                let height = px(5);
                let left = (client.right as f32 - width) * 0.5;
                let top = px(4);
                let rect = D2D_RECT_F { left, top, right: left + width, bottom: top + height };
                let pill = D2D1_ROUNDED_RECT { rect, radiusX: height * 0.5, radiusY: height * 0.5 };
                let mut card = color_for_target(self.theme.surface_color(Surface::Card));
                card.a = 0.78;
                brush.SetColor(&card);
                target.FillRoundedRectangle(&pill, brush);
                let mut hairline = color_for_target(self.theme.surface_color(Surface::Hairline));
                hairline.a = 0.9;
                brush.SetColor(&hairline);
                target.DrawRoundedRectangle(&pill, brush, 1.0, None);
            }
        }
    }

    pub(super) unsafe fn paint_placeholder(&self, target: &ID2D1HwndRenderTarget, brush: &ID2D1SolidColorBrush, viewport: RECT) {
        unsafe {
            brush.SetColor(&color_for_target(self.theme.surface_color(Surface::Preview)));
            target.FillRectangle(
                &D2D_RECT_F { left: viewport.left as f32, top: viewport.top as f32, right: viewport.right as f32, bottom: viewport.bottom as f32 },
                brush,
            );
            // Keep the empty viewer distinct from both the launcher illustration and live frames.
            if let Ok(surface) = target.cast::<ID2D1GdiInteropRenderTarget>()
                && let Ok(dc) = surface.GetDC(D2D1_DC_INITIALIZE_MODE_COPY)
            {
                self.theme.device_preview(dc, &viewport);
                let _ = surface.ReleaseDC(None);
            }
        }
    }

    pub(super) fn popup(&self, id: usize, display: &Rc<Popup>) -> Option<Rc<Popup>> {
        let popup = match id {
            TOOL_DISPLAY => display,
            TOOL_QUALITY => &self.quality,
            TOOL_INPUT => &self.input,
            TOOL_CLIPBOARD => &self.clipboard,
            TOOL_MORE => &self.more,
            TOOL_SETTINGS => &self.settings,
            _ => return None,
        };
        Some(Rc::clone(popup))
    }

    fn button(&self, id: usize) -> HWND {
        self.buttons[TOOLBAR.iter().position(|&(action, _, _)| action == id).expect("toolbar action")]
    }

    pub(super) fn enable_button(&self, id: usize, enabled: bool) {
        let _ = unsafe { EnableWindow(self.button(id), enabled) };
    }

    pub(super) fn set_connected(&self, connected: bool) {
        unsafe {
            self.enable_button(TOOL_QUALITY, connected);
            self.enable_button(TOOL_CLIPBOARD, connected);
            self.input.set_item(MENU_RELEASE, connected, false);
            self.more.set_item(MENU_EXTENSIONS, connected, false);
            self.more.set_item(MENU_SCREENSHOT, connected, false);
            if !connected {
                self.set_pdf_print(None);
            }
        }
    }

    pub(super) fn set_pdf_print(&self, action: Option<&str>) {
        let label = wide(action.unwrap_or(L::pdf_print.text()));
        unsafe {
            let _ = ModifyMenuW(self.more.0, MENU_PDF_PRINT as u32, MF_BYCOMMAND | MF_STRING, MENU_PDF_PRINT, PCWSTR(label.as_ptr()));
            self.more.set_item(MENU_PDF_PRINT, action.is_some(), false);
        }
    }

    pub(super) fn set_tool(&self, id: usize, label: &str, reason: Option<&str>) {
        let label = wide(&reason.map_or_else(|| label.to_owned(), |reason| format!("{label}（{reason}）")));
        unsafe {
            let _ = ModifyMenuW(self.more.0, id as u32, MF_BYCOMMAND | MF_STRING, id, PCWSTR(label.as_ptr()));
            self.more.set_item(id, reason.is_none(), false);
        }
    }

    pub(super) fn set_action(&self, id: usize, enabled: bool, selected: bool) {
        unsafe {
            match id {
                MENU_AUTO_CLIPBOARD => self.settings.set_item(id, enabled, selected),
                MENU_SEND_CLIPBOARD | MENU_REQUEST_CLIPBOARD => {
                    let title = match (id, enabled) {
                        (MENU_SEND_CLIPBOARD, true) => L::clipboard_send.wide(),
                        (MENU_SEND_CLIPBOARD, false) => L::clipboard_send_off.wide(),
                        (_, true) => L::clipboard_get.wide(),
                        (_, false) => L::clipboard_get_off.wide(),
                    };
                    let _ = ModifyMenuW(self.clipboard.0, id as u32, MF_BYCOMMAND | MF_STRING, id, title);
                    self.clipboard.set_item(id, enabled, selected);
                }
                MENU_GAMEPAD => {
                    let title = if enabled { L::send_gamepad.wide() } else { L::gamepad_off.wide() };
                    let _ = ModifyMenuW(self.input.0, id as u32, MF_BYCOMMAND | MF_STRING, id, title);
                    self.input.set_item(id, enabled, selected);
                }
                MENU_VIEW_ONLY | MENU_CAPS_ACTIONS | MENU_RELATIVE_MOUSE | MENU_REQUEST_CONTROL | MENU_WITHDRAW_CONTROL => {
                    self.input.set_item(id, enabled, selected)
                }
                MENU_ANNOTATE | MENU_CLEAR_ANNOTATION | MENU_TALK | MENU_LISTEN => self.more.set_item(id, enabled, selected),
                MENU_REMOTE_AUDIO => {
                    let button = self.button(id);
                    let label = if selected { L::bar_mute.wide() } else { L::bar_unmute.wide() };
                    let _ = EnableWindow(button, enabled);
                    let _ = SetWindowTextW(button, label);
                }
                _ => unreachable!("session action"),
            }
        }
    }

    pub(super) fn draw_button(&self, item: &DRAWITEMSTRUCT) -> bool {
        let inset = if self.compact.get() { COMPACT_INSET } else { BUTTON_INSET };
        if item.hwndItem == self.pin_button {
            self.theme.draw_padded_button(item, ButtonKind::Tool { selected: self.full_screen_pinned, icon: None }, inset, false);
            return true;
        }
        let Some(index) = self.buttons.iter().position(|&button| button == item.hwndItem) else {
            return false;
        };
        let disconnect = TOOLBAR[index].0 == MENU_DISCONNECT;
        let icon = (!self.compact.get() || disconnect).then_some(ICONS[index]);
        let kind = if !self.full_screen {
            ButtonKind::SessionTool { icon, display: TOOLBAR[index].0 == TOOL_DISPLAY, disconnect }
        } else if disconnect {
            ButtonKind::DangerTool
        } else {
            ButtonKind::Tool { selected: false, icon }
        };
        self.theme.draw_padded_button(item, kind, inset, Self::has_menu(item.hwndItem));
        true
    }

    pub(super) fn status_colors(&self, control: HWND, hdc: HDC) -> Option<HBRUSH> {
        if control == self.heading {
            return Some(self.theme.control_colors(hdc, Surface::Toolbar, TextTone::Ink));
        }
        let tone = if control == self.status || control == self.input_notice {
            self.mode.tone()
        } else if control == self.metrics {
            TextTone::Muted
        } else {
            return None;
        };
        Some(self.theme.control_colors(hdc, Surface::Sidebar, tone))
    }

    pub(super) fn set_recording_indicator(&mut self, recording: Option<&'static str>) {
        self.recording = recording;
        self.update_status_text();
    }

    pub(super) fn notice_expired(&self, now: Instant) -> bool {
        self.notice.expired(now)
    }

    pub(super) fn set_notice(&mut self, notice: &str) {
        self.notice = StatusNotice::new(notice, Instant::now());
        self.update_status_text();
    }

    pub(super) fn set_mode(&mut self, mode: Mode) {
        if self.mode != mode {
            self.mode = mode;
            self.update_status_text();
            self.update_metrics_text();
        }
    }

    pub(super) fn set_stream(&mut self, stream: VideoStreamState) {
        self.resolution = format!("{} × {}", stream.width, stream.height);
        for (index, (_, settings)) in VIEWER_QUALITIES.iter().enumerate() {
            unsafe { self.quality.set_item(MENU_QUALITY + index, true, stream.settings == *settings) };
        }
        for (index, (_, settings, _)) in SESSION_QUALITY_PRESETS.iter().enumerate() {
            unsafe { self.quality.set_item(MENU_PRESET + index, true, stream.settings == *settings) };
        }
        self.update_metrics_text();
    }

    pub(super) fn set_quality_feedback(
        &self,
        can_change: bool,
        selected: Option<quietdesk_core::viewer::VideoScenario>,
        confirmed: Option<quietdesk_core::messages::StreamSettings>,
        lines: [&str; 4],
    ) {
        unsafe {
            for (index, (_, settings)) in VIEWER_QUALITIES.iter().enumerate() {
                self.quality.set_item(MENU_QUALITY + index, can_change, selected.is_none() && confirmed == Some(*settings));
            }
            for (index, (_, settings, _)) in SESSION_QUALITY_PRESETS.iter().enumerate() {
                self.quality.set_item(MENU_PRESET + index, can_change, selected.is_none() && confirmed == Some(*settings));
            }
            for (index, (_, scenario)) in PROFESSIONAL_QUALITY.iter().enumerate() {
                self.quality.set_item(MENU_SCENARIO + index, can_change, selected == Some(*scenario));
            }
            for (index, line) in lines.into_iter().enumerate() {
                let id = QUALITY_FEEDBACK + index;
                let _ = ModifyMenuW(self.quality.0, id as u32, MF_BYCOMMAND | MF_STRING | MF_GRAYED, id, PCWSTR(wide(line).as_ptr()));
            }
        }
    }

    pub(super) fn set_latency(&mut self, milliseconds: f64) {
        let latency = Some(format!("{milliseconds:.0} ms"));
        if latency != self.latency {
            self.latency = latency;
            self.update_metrics_text();
        }
    }

    /// The measured frame rate and time connected, or `None` to stop showing them.
    pub(super) fn set_session_metrics(&mut self, metrics: Option<(u32, std::time::Duration)>) {
        let (frame_rate, connected_for) = metrics.map(|(rate, connected)| (format!("{rate} fps"), connected_label(connected.as_secs()))).unzip();
        if frame_rate != self.frame_rate || connected_for != self.connected_for {
            self.frame_rate = frame_rate;
            self.connected_for = connected_for;
            self.update_metrics_text();
        }
    }

    pub(super) fn set_tailnet_route(&mut self, route: Option<String>) {
        self.tailnet_route = route;
        self.update_metrics_text();
    }

    pub(super) fn reset_metrics(&mut self) {
        self.set_recording_indicator(None);
        self.resolution.clear();
        self.latency = None;
        self.frame_rate = None;
        self.connected_for = None;
        self.tailnet_route = None;
        self.bitrate.clear();
        self.loss.clear();
        self.bandwidth.clear();
        self.network_popover_open = false;
        self.display_labels.clear();
        self.active_display = 0;
        self.update_metrics_text();
    }

    fn update_status_text(&self) {
        let headline = self.recording.unwrap_or_else(|| self.mode.label());
        let detail = if self.shows_input_notice() || self.notice.text.is_empty() || self.notice.text == headline {
            String::new()
        } else {
            format!("   ·   {}", self.notice.text)
        };
        let text = wide(&format!("●  {headline}{detail}"));
        let _ = unsafe { SetWindowTextW(self.status, PCWSTR(text.as_ptr())) };
        unsafe {
            if let Ok(parent) = GetParent(self.status)
                && parent != HWND::default()
            {
                let mut client = RECT::default();
                if GetClientRect(parent, &mut client).is_ok() && client.right > 0 && client.bottom > 0 {
                    self.layout(client, self.full_screen);
                }
            }
        }
    }

    fn update_metrics_text(&self) {
        let values = [
            self.tailnet_route.as_deref(),
            Some(self.resolution.as_str()).filter(|value| !value.is_empty()),
            self.frame_rate.as_deref(),
            self.latency.as_deref(),
            self.connected_for.as_deref(),
            self.mode.needs_release_hint().then_some(L::bar_release.text()),
        ];
        let text = wide(&values.into_iter().flatten().collect::<Vec<_>>().join("   ·   "));
        let _ = unsafe { SetWindowTextW(self.metrics, PCWSTR(text.as_ptr())) };
    }

    pub(super) unsafe fn refresh_palette(&mut self, window: HWND) {
        self.theme.refresh_palette();
        self.theme.apply_window_frame(window);
        unsafe {
            for control in self.buttons.into_iter().chain([self.pin_button, self.heading, self.status, self.input_notice, self.metrics]) {
                let _ = InvalidateRect(Some(control), None, true);
            }
        }
    }
}

#[cfg(test)]
mod notice_preview;
#[cfg(test)]
pub(in crate::win) use notice_preview::show_input_notice_preview;

#[cfg(test)]
mod tests {
    use super::*;
    use windows::Win32::Graphics::Gdi::MapWindowPoints;
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;

    #[test]
    fn input_notice_expires_only_eight_seconds_after_its_latest_delivery() {
        let start = Instant::now();
        let at = |seconds| start + Duration::from_secs(seconds);
        let mut notice = StatusNotice::new(L::input_blocked_elevated.text(), start);
        assert!(!notice.expired(at(7)));
        assert!(notice.expired(at(8)));
        notice = StatusNotice::new(L::input_blocked_elevated.text(), at(4));
        assert!(!notice.expired(at(8)));
        assert!(notice.expired(at(12)));
        for replacement in ["another status", ""] {
            notice = StatusNotice::new(replacement, at(6));
            assert!(!notice.expired(at(120)));
        }
    }

    fn has_visible_style(control: HWND) -> bool {
        let style = unsafe { GetWindowLongW(control, GWL_STYLE) } as u32;
        assert_ne!(style & WS_CHILD.0, 0);
        style & WS_VISIBLE.0 != 0
    }

    fn placed(parent: HWND, control: HWND) -> RECT {
        let mut rect = RECT::default();
        unsafe {
            GetWindowRect(control, &mut rect).unwrap();
            MapWindowPoints(None, Some(parent), std::slice::from_raw_parts_mut(&mut rect as *mut RECT as *mut POINT, 2));
        }
        rect
    }

    #[test]
    fn resetting_metrics_removes_previous_attempt_values_immediately() {
        unsafe {
            let instance = HINSTANCE(GetModuleHandleW(None).unwrap().0);
            let parent = CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!(""), WS_POPUP, 0, 0, 100, 100, None, None, None, None).unwrap();
            let mut chrome = Chrome::new(parent, instance, 96, false).unwrap();
            chrome.set_mode(Mode::Reconnecting);
            chrome.set_session_metrics(Some((23, std::time::Duration::from_secs(110))));
            chrome.set_latency(39.0);
            chrome.set_tailnet_route(Some("route".into()));
            assert!(GetWindowTextLengthW(chrome.metrics) > 0);
            chrome.reset_metrics();
            assert_eq!(GetWindowTextLengthW(chrome.metrics), 0);
            DestroyWindow(parent).unwrap();
        }
    }

    #[test]
    fn the_time_connected_reads_as_a_clock() {
        assert_eq!(connected_label(0), format!("{} 0:00", L::bar_time.text()));
        assert_eq!(connected_label(754), format!("{} 12:34", L::bar_time.text()));
        assert_eq!(connected_label(3_723), format!("{} 1:02:03", L::bar_time.text()));
    }

    #[test]
    fn each_input_command_is_offered_by_the_input_menu_alone() {
        let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
        let parent =
            unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!("fixture"), WS_OVERLAPPEDWINDOW, 0, 0, 100, 100, None, None, None, None) }.unwrap();
        let chrome = unsafe { Chrome::new(parent, instance, 96, true) }.unwrap();
        let offers = |popup: &Popup, id: usize| unsafe { GetMenuState(popup.0, id as u32, MF_BYCOMMAND) } != u32::MAX;
        for id in [MENU_RELEASE, MENU_VIEW_ONLY, MENU_REQUEST_CONTROL, MENU_WITHDRAW_CONTROL, MENU_RELATIVE_MOUSE, MENU_GAMEPAD, MENU_CAPS_ACTIONS] {
            assert!(offers(&chrome.input, id), "the input menu lacks command {id}");
            for other in [&chrome.quality, &chrome.clipboard, &chrome.more, &chrome.settings] {
                assert!(!offers(other, id), "command {id} is also offered outside the input menu");
            }
            if id == MENU_RELEASE {
                chrome.set_connected(true);
            } else {
                chrome.set_action(id, true, true);
            }
            assert_eq!(unsafe { GetMenuState(chrome.input.0, id as u32, MF_BYCOMMAND) } & (MF_GRAYED.0 | MF_DISABLED.0), 0);
        }
        unsafe { DestroyWindow(parent) }.unwrap();
    }

    #[test]
    fn only_popup_buttons_have_a_drawn_chevron() {
        unsafe {
            let instance = HINSTANCE(GetModuleHandleW(None).unwrap().0);
            let parent = CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!(""), WS_POPUP, 0, 0, 100, 100, None, None, None, None).unwrap();
            let chrome = Chrome::new(parent, instance, 96, false).unwrap();
            let display = Rc::new(Popup::new().unwrap());
            for button in chrome.buttons.into_iter().chain([chrome.pin_button]) {
                let id = GetDlgCtrlID(button) as usize;
                assert_eq!(Chrome::has_menu(button), chrome.popup(id, &display).is_some());
                let mut label = [0u16; 32];
                let length = GetWindowTextW(button, &mut label) as usize;
                assert!(!label[..length].contains(&('▾' as u16)));
            }
            DestroyWindow(parent).unwrap();
        }
    }

    #[test]
    fn compact_toolbar_keeps_every_action_and_its_native_label() {
        if let Ok(locale) = std::env::var("QUIETDESK_LOCALE_FIXTURE") {
            super::super::super::localization::initialize(&locale);
        }
        let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
        for dpi in [96, 120, 144, 192, 240] {
            let parent = unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!(""), WS_POPUP, 0, 0, 100, 100, None, None, None, None) }.unwrap();
            let chrome = unsafe { Chrome::new(parent, instance, dpi, true) }.unwrap();
            let width = chrome.compact_width();
            for playing in [false, true] {
                chrome.set_action(MENU_REMOTE_AUDIO, true, playing);
                let client = RECT { right: width, bottom: chrome.theme.scale(320), ..Default::default() };
                unsafe { chrome.layout(client, false) };
                for button in chrome.buttons {
                    assert!(unsafe { GetWindowTextLengthW(button) } > 0);
                }
                let geom = chrome.topbar_rects(client);
                assert!(geom.control_center.right <= client.right);
                assert!(geom.net_pill.right > geom.net_pill.left);
            }
            unsafe { DestroyWindow(parent) }.unwrap();
        }
    }

    #[test]
    fn work_area_narrower_than_the_track_limit_preserves_every_toolbar_action() {
        if let Ok(locale) = std::env::var("QUIETDESK_LOCALE_FIXTURE") {
            super::super::super::localization::initialize(&locale);
        }
        let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
        for dpi in [96, 144, 192] {
            let parent = unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!(""), WS_POPUP, 0, 0, 1280, 960, None, None, None, None) }.unwrap();
            let mut chrome = unsafe { Chrome::new(parent, instance, dpi, true) }.unwrap();
            for width in [chrome.theme.scale(640), chrome.theme.scale(960), chrome.theme.scale(1280)] {
                let client = RECT { right: width, bottom: chrome.theme.scale(320), ..Default::default() };
                unsafe { chrome.layout(client, false) };
                let viewport = chrome.viewport(client, false);
                assert_eq!(viewport.top, chrome.theme.scale(TOOLBAR_HEIGHT));
                assert_eq!(viewport.bottom, client.bottom);
                for &button in &chrome.buttons {
                    assert!(!has_visible_style(button));
                }
                let geom = chrome.topbar_rects(client);
                assert!(geom.control_center.right <= client.right);
                assert!(geom.mic_btn.right <= geom.control_center.left);
                assert!(geom.net_pill.bottom <= viewport.top);
            }
            chrome.set_full_screen(true);
            let client = RECT { right: chrome.theme.scale(1280), bottom: chrome.theme.scale(720), ..Default::default() };
            unsafe { chrome.layout(client, true) };
            let dock = chrome.full_screen_dock.get();
            assert!(dock.right > dock.left && dock.bottom > dock.top);
            unsafe { DestroyWindow(parent) }.unwrap();
        }
    }

    #[test]
    fn the_session_toolbar_shows_whole_labels_down_to_the_smallest_window() {
        for dpi in [96, 144, 192] {
            let scale = |value: i32| value * dpi as i32 / 96;
            let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
            let parent =
                unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!("fixture"), WS_OVERLAPPEDWINDOW, 0, 0, 100, 100, None, None, None, None) }
                    .unwrap();
            let mut chrome = unsafe { Chrome::new(parent, instance, dpi, true) }.unwrap();
            let client = RECT { right: scale(1100), bottom: scale(640), ..Default::default() };
            let viewport = chrome.viewport(client, false);
            let geom = chrome.topbar_rects(client);
            let net_pt = POINT { x: (geom.net_pill.left + geom.net_pill.right) / 2, y: (geom.net_pill.top + geom.net_pill.bottom) / 2 };
            assert!(matches!(chrome.hit_test_topbar(client, viewport, net_pt), Some(TopBarAction::ToggleNetworkPopover)));
            chrome.toggle_network_popover();
            assert!(chrome.hud_visible());
            chrome.set_hud_visible(false);
            assert!(!chrome.hud_visible());
            let cc_pt = POINT { x: (geom.control_center.left + geom.control_center.right) / 2, y: (geom.control_center.top + geom.control_center.bottom) / 2 };
            chrome.close_network_popover();
            assert!(matches!(chrome.hit_test_topbar(client, viewport, cc_pt), Some(TopBarAction::OpenControlCenter(_))));
            unsafe { DestroyWindow(parent) }.unwrap();
        }
    }

    #[test]
    fn full_screen_dock_exposes_controls_and_supports_auto_hide() {
        let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
        let parent =
            unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!("fixture"), WS_OVERLAPPEDWINDOW, 0, 0, 1280, 720, None, None, None, None) }.unwrap();
        let mut chrome = unsafe { Chrome::new(parent, instance, 96, true) }.unwrap();
        let client = RECT { right: 1280, bottom: 720, ..Default::default() };

        chrome.set_full_screen(true);
        unsafe { chrome.layout(client, true) };
        let dock = chrome.full_screen_dock.get();
        assert!(chrome.full_screen_toolbar_visible());
        assert_eq!(dock.top, 0, "pinned fullscreen dock should anchor to top edge");
        assert!(dock.right > dock.left && dock.bottom > dock.top);
        assert!(chrome.point_in_full_screen_dock((dock.left + dock.right) / 2, dock.bottom / 2));

        let disconnect = placed(parent, chrome.button(MENU_DISCONNECT));
        assert!(disconnect.left >= dock.left && disconnect.right <= dock.right);
        assert!(disconnect.top >= dock.top && disconnect.bottom <= dock.bottom);

        assert!(!chrome.toggle_full_screen_pin());
        unsafe { chrome.layout(client, true) };
        let floating = chrome.full_screen_dock.get();
        assert!(floating.top > 0, "unpinned fullscreen dock should float below top edge");

        assert!(chrome.update_full_screen_hover(floating.bottom + 80));
        assert!(!chrome.full_screen_toolbar_visible());
        unsafe { chrome.layout(client, true) };
        assert_eq!(chrome.full_screen_dock.get(), RECT::default());

        assert!(chrome.update_full_screen_hover(2));
        assert!(chrome.full_screen_toolbar_visible());

        unsafe { DestroyWindow(parent) }.unwrap();
    }

    #[test]
    fn reconnect_reset_status_visibility_shortcut_labels_and_many_displays_behave_consistently() {
        let instance = HINSTANCE(unsafe { GetModuleHandleW(None) }.unwrap().0);
        let parent = unsafe { CreateWindowExW(WINDOW_EX_STYLE(0), w!("STATIC"), w!(""), WS_POPUP, 0, 0, 960, 600, None, None, None, None) }.unwrap();
        let mut chrome = unsafe { Chrome::new(parent, instance, 96, true) }.unwrap();
        let client = RECT { right: 960, bottom: 600, ..Default::default() };

        // P2-20: Default fullscreen shortcut label matches Ctrl+Alt+Enter.
        assert!(chrome.fullscreen_menu_text().ends_with("\tCtrl+Alt+Enter"));

        // P1-15: 6 long display names at 960px never cover Control Center or Network Pill.
        let labels = (1..=6).map(|i| format!("UltraWide Studio Display #{i}")).collect();
        chrome.set_display_tabs(labels, 5);
        let viewport = chrome.viewport(client, false);
        let g = chrome.topbar_rects(client);
        let cc_pt = POINT { x: (g.control_center.left + g.control_center.right) / 2, y: (g.control_center.top + g.control_center.bottom) / 2 };
        assert!(matches!(chrome.hit_test_topbar(client, viewport, cc_pt), Some(TopBarAction::OpenControlCenter(_))));
        let net_pt = POINT { x: (g.net_pill.left + g.net_pill.right) / 2, y: (g.net_pill.top + g.net_pill.bottom) / 2 };
        assert!(matches!(chrome.hit_test_topbar(client, viewport, net_pt), Some(TopBarAction::ToggleNetworkPopover)));

        // P1-16: reset_metrics clears stale display tabs and closes network popover.
        chrome.toggle_network_popover();
        assert!(chrome.network_popover_open);
        chrome.reset_metrics();
        assert!(!chrome.network_popover_open);
        assert!(chrome.display_labels.is_empty());

        // P2-19: Non-recording status notice makes status control visible.
        assert!(!has_visible_style(chrome.status));
        chrome.set_notice("被控端未开放控制");
        unsafe { chrome.layout(client, false) };
        assert!(has_visible_style(chrome.status));
        let ordinary = chrome.viewport(client, false);
        chrome.set_notice(L::input_blocked_elevated.text());
        unsafe { chrome.layout(client, false) };
        assert!(has_visible_style(chrome.input_notice));
        assert!(chrome.viewport(client, false).bottom < ordinary.bottom);
        chrome.set_notice("");
        unsafe { chrome.layout(client, false) };
        assert!(!has_visible_style(chrome.input_notice));
        assert!(!has_visible_style(chrome.status));

        unsafe { DestroyWindow(parent) }.unwrap();
    }
}
