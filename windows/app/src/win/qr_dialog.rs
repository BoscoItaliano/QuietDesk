//! Modal window that renders a `quietdesk://` pairing QR code offline using Win32 GDI.

use super::clipboard;
use super::util::wide;
use quietdesk_core::invitation::ConnectionInvitation;
use quietdesk_core::qr::QrMatrix;
use std::cell::RefCell;
use std::sync::Once;
use windows::Win32::Foundation::{COLORREF, HINSTANCE, HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Gdi::{
    BeginPaint, CreateFontW, CreateSolidBrush, DeleteObject, EndPaint, FONT_CHARSET, FONT_CLIP_PRECISION, FONT_OUTPUT_PRECISION, FONT_QUALITY, FillRect,
    HBRUSH, HFONT, InvalidateRect, PAINTSTRUCT, SetBkMode, SetTextColor, TRANSPARENT,
};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::HiDpi::{AdjustWindowRectExForDpi, GetDpiForWindow};
use windows::Win32::UI::Input::KeyboardAndMouse::{EnableWindow, SetFocus, VK_ESCAPE};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

const ID_ROUTE_COMBO: usize = 2001;
const ID_COPY_INVITATION: usize = 2002;
const ID_CLOSE_DIALOG: usize = 2003;
const ID_STATUS_LABEL: usize = 2004;

pub struct QrEndpointOption {
    pub label: String,
    pub invitation: ConnectionInvitation,
    pub matrix: QrMatrix,
}

struct DialogState {
    dpi: u32,
    options: Vec<QrEndpointOption>,
    selected: usize,
    background: HBRUSH,
    card_border: HBRUSH,
    white: HBRUSH,
    black: HBRUSH,
    font: HFONT,
    small_font: HFONT,
    closed: bool,
}

impl Drop for DialogState {
    fn drop(&mut self) {
        unsafe {
            for brush in [self.background, self.card_border, self.white, self.black] {
                if !brush.0.is_null() {
                    let _ = DeleteObject(brush.into());
                }
            }
            for font in [self.font, self.small_font] {
                if !font.0.is_null() {
                    let _ = DeleteObject(font.into());
                }
            }
        }
    }
}

fn scale(dpi: u32, px: i32) -> i32 {
    (px * dpi as i32 + 48) / 96
}

fn create_ui_font(dpi: u32, points_96: i32, weight: i32) -> HFONT {
    unsafe {
        CreateFontW(
            -scale(dpi, points_96),
            0,
            0,
            0,
            weight,
            0,
            0,
            0,
            FONT_CHARSET(1),
            FONT_OUTPUT_PRECISION(0),
            FONT_CLIP_PRECISION(0),
            FONT_QUALITY(5),
            0,
            w!("Microsoft YaHei UI"),
        )
    }
}

unsafe extern "system" fn dialog_proc(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    unsafe {
        let ptr = GetWindowLongPtrW(window, GWLP_USERDATA) as *const RefCell<DialogState>;
        let Some(cell) = ptr.as_ref() else {
            return DefWindowProcW(window, message, wparam, lparam);
        };
        match message {
            WM_PAINT => {
                let mut paint = PAINTSTRUCT::default();
                let dc = BeginPaint(window, &mut paint);
                let state = cell.borrow();
                let mut client = RECT::default();
                let _ = GetClientRect(window, &mut client);
                FillRect(dc, &client, state.background);

                if let Some(option) = state.options.get(state.selected) {
                    let top_offset = if state.options.len() > 1 { 88 } else { 54 };
                    let box_size = scale(state.dpi, 248);
                    let box_left = (client.right - box_size) / 2;
                    let box_top = scale(state.dpi, top_offset);
                    let border_rect = RECT { left: box_left - 1, top: box_top - 1, right: box_left + box_size + 1, bottom: box_top + box_size + 1 };
                    FillRect(dc, &border_rect, state.card_border);
                    let card_rect = RECT { left: box_left, top: box_top, right: box_left + box_size, bottom: box_top + box_size };
                    FillRect(dc, &card_rect, state.white);

                    let qr_size = option.matrix.size() as i32;
                    let total_modules = qr_size + 8; // 4-module quiet zone on each side
                    let module_px = (box_size / total_modules).max(2);
                    let drawn = module_px * total_modules;
                    let origin_x = box_left + (box_size - drawn) / 2 + module_px * 4;
                    let origin_y = box_top + (box_size - drawn) / 2 + module_px * 4;
                    for y in 0..qr_size {
                        let mut x = 0;
                        while x < qr_size {
                            if option.matrix.get(x as usize, y as usize) {
                                let start = x;
                                while x < qr_size && option.matrix.get(x as usize, y as usize) {
                                    x += 1;
                                }
                                let run_rect = RECT {
                                    left: origin_x + start * module_px,
                                    top: origin_y + y * module_px,
                                    right: origin_x + x * module_px,
                                    bottom: origin_y + (y + 1) * module_px,
                                };
                                FillRect(dc, &run_rect, state.black);
                            } else {
                                x += 1;
                            }
                        }
                    }
                }
                let _ = EndPaint(window, &paint);
                LRESULT(0)
            }
            WM_CTLCOLORSTATIC => {
                let dc = windows::Win32::Graphics::Gdi::HDC(wparam.0 as _);
                let state = cell.borrow();
                SetBkMode(dc, TRANSPARENT);
                SetTextColor(dc, COLORREF(0x005A_4838));
                LRESULT(state.background.0 as isize)
            }
            WM_COMMAND => {
                let id = wparam.0 & 0xffff;
                let code = ((wparam.0 >> 16) & 0xffff) as u32;
                match (id, code) {
                    (ID_ROUTE_COMBO, CBN_SELCHANGE) => {
                        if let Ok(combo) = GetDlgItem(Some(window), ID_ROUTE_COMBO as i32) {
                            let choice = SendMessageW(combo, CB_GETCURSEL, None, None).0;
                            if choice >= 0 {
                                let mut state = cell.borrow_mut();
                                if (choice as usize) < state.options.len() {
                                    state.selected = choice as usize;
                                }
                                drop(state);
                                if let Ok(status) = GetDlgItem(Some(window), ID_STATUS_LABEL as i32) {
                                    let _ = SetWindowTextW(status, w!(""));
                                }
                                let _ = InvalidateRect(Some(window), None, true);
                            }
                        }
                    }
                    (ID_COPY_INVITATION, BN_CLICKED) => {
                        let text = {
                            let state = cell.borrow();
                            state.options.get(state.selected).map(|opt| opt.invitation.text())
                        };
                        if let Some(text) = text {
                            let msg = match clipboard::set_text(&text) {
                                Ok(()) => "已复制连接信息（含配对码）",
                                Err(_) => "复制失败，请重试",
                            };
                            if let Ok(status) = GetDlgItem(Some(window), ID_STATUS_LABEL as i32) {
                                let _ = SetWindowTextW(status, PCWSTR(wide(msg).as_ptr()));
                            }
                        }
                    }
                    (ID_CLOSE_DIALOG, BN_CLICKED) | (2, BN_CLICKED) => {
                        let _ = PostMessageW(Some(window), WM_CLOSE, WPARAM(0), LPARAM(0));
                    }
                    _ => {}
                }
                LRESULT(0)
            }
            WM_ACTIVATEAPP if wparam.0 == 0 => {
                // Dismiss automatically when QuietDesk loses foreground focus so pairing QR codes do not stay exposed.
                let _ = PostMessageW(Some(window), WM_CLOSE, WPARAM(0), LPARAM(0));
                LRESULT(0)
            }
            WM_CLOSE => {
                cell.borrow_mut().closed = true;
                let _ = DestroyWindow(window);
                LRESULT(0)
            }
            WM_NCDESTROY => {
                SetWindowLongPtrW(window, GWLP_USERDATA, 0);
                DefWindowProcW(window, message, wparam, lparam)
            }
            _ => DefWindowProcW(window, message, wparam, lparam),
        }
    }
}

pub fn show_modal(parent: HWND, options: Vec<QrEndpointOption>) {
    if options.is_empty() {
        return;
    }
    static REGISTER: Once = Once::new();
    unsafe {
        let Ok(module) = GetModuleHandleW(None) else { return };
        let instance: HINSTANCE = module.into();
        let class_name = w!("QuietDeskQrDialog");
        REGISTER.call_once(|| {
            let class = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                lpfnWndProc: Some(dialog_proc),
                hInstance: instance,
                hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
                lpszClassName: class_name,
                ..Default::default()
            };
            RegisterClassExW(&class);
        });

        let dpi = GetDpiForWindow(parent).max(96);
        let logical_height = if options.len() > 1 { 442 } else { 408 };
        let style = WS_POPUP | WS_CAPTION | WS_SYSMENU;
        let mut rect = RECT { right: scale(dpi, 360), bottom: scale(dpi, logical_height), ..Default::default() };
        let _ = AdjustWindowRectExForDpi(&mut rect, style, false, WINDOW_EX_STYLE(0), dpi);
        let width = rect.right - rect.left;
        let height = rect.bottom - rect.top;

        let mut parent_rect = RECT::default();
        let _ = GetWindowRect(parent, &mut parent_rect);
        let x = parent_rect.left + ((parent_rect.right - parent_rect.left) - width) / 2;
        let y = parent_rect.top + ((parent_rect.bottom - parent_rect.top) - height) / 2;

        let Ok(dialog) =
            CreateWindowExW(WINDOW_EX_STYLE(0), class_name, w!("QuietDesk 连接二维码"), style, x, y, width, height, Some(parent), None, Some(instance), None)
        else {
            return;
        };

        let font = create_ui_font(dpi, 13, 400);
        let small_font = create_ui_font(dpi, 12, 400);
        let state = Box::new(RefCell::new(DialogState {
            dpi,
            options,
            selected: 0,
            background: CreateSolidBrush(COLORREF(0x00FE_FCFB)),
            card_border: CreateSolidBrush(COLORREF(0x00EF_E5DD)),
            white: CreateSolidBrush(COLORREF(0x00FF_FFFF)),
            black: CreateSolidBrush(COLORREF(0x0000_0000)),
            font,
            small_font,
            closed: false,
        }));
        SetWindowLongPtrW(dialog, GWLP_USERDATA, std::ptr::from_ref(state.as_ref()) as isize);

        let create_child = |cls: PCWSTR, text: &str, child_style: WINDOW_STYLE, id: usize, lx: i32, ly: i32, lw: i32, lh: i32, child_font: HFONT| {
            if let Ok(hwnd) = CreateWindowExW(
                WINDOW_EX_STYLE(0),
                cls,
                PCWSTR(wide(text).as_ptr()),
                WS_CHILD | WS_VISIBLE | child_style,
                scale(dpi, lx),
                scale(dpi, ly),
                scale(dpi, lw),
                scale(dpi, lh),
                Some(dialog),
                Some(HMENU(id as _)),
                Some(instance),
                None,
            ) {
                SendMessageW(hwnd, WM_SETFONT, Some(WPARAM(child_font.0 as usize)), Some(LPARAM(1)));
                Some(hwnd)
            } else {
                None
            }
        };

        create_child(w!("STATIC"), "使用手机或平板端 QuietDesk 扫描以自动填入连接信息。", WINDOW_STYLE(0), 0, 20, 18, 320, 22, font);

        let count = state.borrow().options.len();
        if count > 1 {
            if let Some(combo) =
                create_child(w!("COMBOBOX"), "", WINDOW_STYLE(CBS_DROPDOWNLIST as u32) | WS_TABSTOP | WS_VSCROLL, ID_ROUTE_COMBO, 20, 46, 320, 200, font)
            {
                for opt in &state.borrow().options {
                    SendMessageW(combo, CB_ADDSTRING, None, Some(LPARAM(wide(&opt.label).as_ptr() as isize)));
                }
                SendMessageW(combo, CB_SETCURSEL, Some(WPARAM(0)), None);
            }
        } else if let Some(first) = state.borrow().options.first() {
            create_child(w!("STATIC"), &first.label, WINDOW_STYLE(0), 0, 20, 38, 320, 20, small_font);
        }

        let footer_top = if count > 1 { 346 } else { 312 };
        create_child(w!("STATIC"), "本地离线生成，含完整配对码；切出窗口自动关闭，切勿截图外传。", WINDOW_STYLE(0), 0, 20, footer_top, 320, 34, small_font);
        create_child(w!("STATIC"), "", WINDOW_STYLE(0), ID_STATUS_LABEL, 20, footer_top + 40, 148, 24, small_font);
        create_child(w!("BUTTON"), "复制连接信息", WINDOW_STYLE(BS_PUSHBUTTON as u32) | WS_TABSTOP, ID_COPY_INVITATION, 172, footer_top + 35, 96, 29, font);
        let close_btn =
            create_child(w!("BUTTON"), "关闭", WINDOW_STYLE(BS_PUSHBUTTON as u32) | WS_TABSTOP, ID_CLOSE_DIALOG, 274, footer_top + 35, 66, 29, font);

        let _ = EnableWindow(parent, false);
        let _ = ShowWindow(dialog, SW_SHOW);
        if let Some(btn) = close_btn {
            let _ = SetFocus(Some(btn));
        }

        let mut msg = MSG::default();
        while !state.borrow().closed && GetMessageW(&mut msg, None, 0, 0).0 > 0 {
            if msg.message == WM_KEYDOWN && msg.wParam.0 == VK_ESCAPE.0 as usize {
                let _ = PostMessageW(Some(dialog), WM_CLOSE, WPARAM(0), LPARAM(0));
                continue;
            }
            if IsDialogMessageW(dialog, &msg).as_bool() {
                continue;
            }
            let _ = TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }

        let _ = EnableWindow(parent, true);
        let _ = SetFocus(Some(parent));
        if IsWindow(Some(dialog)).as_bool() {
            let _ = DestroyWindow(dialog);
        }
    }
}
