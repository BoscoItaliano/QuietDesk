mod brand;
mod session;
mod window_capture;
mod window_host;
mod window_pixels;

use super::util::{from_wide, wide};
use brand::{Brand, Profile};
use session::{Decision, Identity, Update};
use std::cell::RefCell;
use std::sync::mpsc::{Receiver, channel};
use std::time::{Duration, Instant};
use tokio::sync::{mpsc, watch};
use window_capture::WindowChoice;
use windows::Win32::Foundation::{HINSTANCE, HWND, LPARAM, LRESULT, WPARAM};
use windows::Win32::Graphics::Gdi::{COLOR_WINDOW, DEFAULT_GUI_FONT, GetStockObject, HBRUSH};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Input::KeyboardAndMouse::{EnableWindow, IsWindowEnabled, SetFocus, VK_ESCAPE};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

const CLASS: PCWSTR = w!("QuietDeskPortableAssistance");
const JOIN: u16 = 1;
const CREATE: u16 = 2;
const VIEW: u16 = 3;
const CONTROL: u16 = 4;
const END: u16 = 5;
const VIEW_WINDOW: u16 = 6;
const WINDOWS: u16 = 7;

struct Session {
    decisions: mpsc::UnboundedSender<Decision>,
    stop: watch::Sender<Option<&'static str>>,
    updates: Receiver<Update>,
}

struct Window {
    window: HWND,
    server: HWND,
    code: HWND,
    join: HWND,
    create: HWND,
    view: HWND,
    view_window: HWND,
    picker: HWND,
    candidates: Option<Vec<WindowChoice>>,
    window_mode: bool,
    desktop_attempted: bool,
    control: HWND,
    end: HWND,
    status: HWND,
    session: Option<Session>,
    exit_requested: bool,
    close_at: Option<Instant>,
    live_control: Option<bool>,
    identity: Option<Identity>,
    brand: Option<Brand>,
}

thread_local! { static WINDOW: RefCell<Option<Window>> = const { RefCell::new(None) }; }

fn text(window: HWND) -> String {
    unsafe {
        let mut buffer = vec![0; 1 + GetWindowTextLengthW(window) as usize];
        GetWindowTextW(window, &mut buffer);
        from_wide(&buffer)
    }
}

fn label(window: HWND, value: &str) {
    unsafe {
        let _ = SetWindowTextW(window, PCWSTR(wide(value).as_ptr()));
    }
}

fn enabled(window: HWND, enabled: bool) {
    unsafe {
        let _ = EnableWindow(window, enabled);
    }
}

impl Window {
    fn idle(&self, idle: bool) {
        enabled(self.server, idle && self.brand.is_none());
        for handle in [self.code, self.join, self.create] {
            enabled(handle, idle);
        }
        enabled(self.end, !idle);
    }

    fn choices(&self, view: bool, control: bool) {
        enabled(self.view, view);
        enabled(self.view_window, view);
        enabled(self.control, control && self.brand.as_ref().is_none_or(|brand| brand.profile != Profile::ViewOnly));
    }

    fn sharing_status(&self, status: &str) {
        let message = self.identity.as_ref().map_or_else(|| status.to_owned(), |identity| identity.display(status));
        label(self.status, &message);
    }

    fn hide_picker(&mut self) {
        self.candidates = None;
        unsafe {
            let _ = ShowWindow(self.picker, SW_HIDE);
        }
        label(self.view_window, "共享一个窗口…");
    }

    fn select_window(&mut self) -> Option<Decision> {
        let identity = self.identity.clone()?;
        if let Some(entries) = &mut self.candidates {
            let index = unsafe { SendMessageW(self.picker, CB_GETCURSEL, None, None) }.0 as usize;
            if index >= entries.len() {
                return None;
            }
            let selected = entries.swap_remove(index);
            self.window_mode = true;
            self.hide_picker();
            self.choices(false, false);
            label(self.status, "正在确认所选窗口…");
            label(self.end, "停止共享");
            return Some(Decision::ViewWindow { choice: selected, identity });
        }
        let mut entries = window_capture::choices(self.window);
        if entries.is_empty() {
            self.stop_with("没有可共享的窗口，协助已结束。");
            return None;
        }
        unsafe {
            SendMessageW(self.picker, CB_RESETCONTENT, None, None);
            entries.retain(|choice| {
                let item = wide(choice.title());
                SendMessageW(self.picker, CB_ADDSTRING, None, Some(LPARAM(item.as_ptr() as isize))).0 >= 0
            });
        }
        if entries.is_empty() {
            self.stop_with("无法显示可共享窗口，协助已结束。");
            return None;
        }
        self.candidates = Some(entries);
        self.sharing_status("请选择一个窗口并确认，仅允许观看。");
        self.choices(false, false);
        label(self.view_window, "确认共享窗口");
        label(self.end, "取消协助");
        unsafe {
            let _ = ShowWindow(self.picker, SW_SHOW);
            let _ = SetFocus(Some(self.picker));
            SendMessageW(self.picker, CB_SHOWDROPDOWN, Some(WPARAM(1)), None);
        }
        None
    }

    fn start(&mut self, joining: bool) {
        let brand = self.brand.clone();
        let server = brand.as_ref().map_or_else(|| text(self.server).trim().to_owned(), |brand| brand.origin.clone());
        let code = if joining { text(self.code).trim().to_owned() } else { String::new() };
        if server.is_empty() || joining && code.is_empty() {
            label(self.status, "请输入技术员提供的账号服务器地址和协助码。");
            return;
        }
        let (decisions, inbox) = mpsc::unbounded_channel();
        let (stop, stopping) = watch::channel(None);
        let (ui, updates) = channel();
        let worker =
            std::thread::Builder::new().name("assistance".into()).spawn(move || match tokio::runtime::Builder::new_current_thread().enable_all().build() {
                Ok(runtime) => runtime.block_on(session::run(server, brand, code, inbox, stopping, ui)),
                Err(_) => {
                    let _ = ui.send(Update::Finished("无法启动临时协助。".into()));
                }
            });
        if worker.is_err() {
            label(self.status, "无法启动临时协助。");
            return;
        }
        self.session = Some(Session { decisions, stop, updates });
        self.idle(false);
        label(self.code, "");
        label(self.status, "正在连接账号服务器…");
    }

    fn stop(&self) {
        self.stop_with("已取消或结束协助");
    }

    fn stop_with(&self, reason: &'static str) {
        if let Some(session) = &self.session {
            session.stop.send_replace(Some(reason));
            enabled(self.picker, false);
            self.choices(false, false);
            enabled(self.end, false);
            label(self.status, "正在结束协助…");
        }
    }

    fn tick(&mut self) {
        if self.close_at.is_some_and(|deadline| Instant::now() >= deadline) {
            self.close_at = None;
            unsafe {
                let _ = PostMessageW(Some(self.window), WM_CLOSE, WPARAM(0), LPARAM(0));
            }
            return;
        }
        let Some(session) = &self.session else { return };
        if self.window_mode && session.stop.borrow().is_none() && !window_capture::visible(self.window) {
            self.stop_with("协助窗口已隐藏，共享已停止。");
        }
        loop {
            let update = match session.updates.try_recv() {
                Ok(update) => update,
                Err(std::sync::mpsc::TryRecvError::Empty) => return,
                Err(std::sync::mpsc::TryRecvError::Disconnected) => Update::Finished("临时协助已停止。".into()),
            };
            if session.stop.borrow().is_some() && !matches!(update, Update::Finished(_)) {
                continue;
            }
            match update {
                Update::Waiting(code) => {
                    label(self.status, "等待技术员领取。请通过你信任的渠道把协助码发给技术员。");
                    label(self.code, &code);
                }
                Update::Confirm { identity, error } => {
                    if self.candidates.is_some() || self.window_mode {
                        if self.identity.as_ref() != Some(&identity) {
                            self.stop_with("技术员已更换，协助已结束。");
                        }
                        continue;
                    }
                    if self.desktop_attempted && error.is_none() {
                        continue;
                    }
                    self.identity = Some(identity);
                    label(self.code, "");
                    let prompt = error.as_deref().unwrap_or("请先核对技术员身份，再选择是否允许观看。此时尚未共享。");
                    self.sharing_status(prompt);
                    self.choices(true, false);
                    enabled(self.view_window, !self.desktop_attempted);
                    label(self.end, "拒绝／结束");
                }
                Update::Connecting => {
                    self.choices(false, false);
                    label(self.end, if self.window_mode { "停止共享" } else { "结束协助" });
                    let connecting = if self.window_mode { "正在连接，所选窗口仅允许观看。" } else { "正在建立加密连接。" };
                    self.sharing_status(connecting);
                }
                Update::Viewing(control) => {
                    self.live_control = Some(control);
                    self.choices(false, true);
                    label(self.control, if control { "收回键鼠控制" } else { "允许键鼠控制" });
                    let status = if control { "正在共享屏幕，已允许键鼠控制。" } else { "正在共享屏幕，仅允许观看。" };
                    self.sharing_status(status);
                }
                Update::ViewingWindow(title) => {
                    self.sharing_status(&format!("正在共享窗口（仅观看）\r\n{title}\r\n选择“停止共享”即可结束。"));
                    label(self.end, "停止共享");
                }
                Update::Finished(reason) => {
                    let completed = self.live_control.take().is_some() || self.identity.take().is_some() || session.stop.borrow().is_some();
                    self.session = None;
                    self.hide_picker();
                    self.window_mode = false;
                    self.desktop_attempted = false;
                    self.identity = None;
                    self.choices(false, false);
                    self.idle(!completed);
                    enabled(self.end, false);
                    label(self.code, "");
                    label(self.control, "允许键鼠控制");
                    label(self.end, "结束协助");
                    label(self.status, &reason);
                    if self.exit_requested {
                        unsafe {
                            let _ = PostMessageW(Some(self.window), WM_CLOSE, WPARAM(0), LPARAM(0));
                        }
                    } else if completed {
                        self.close_at = Some(Instant::now() + Duration::from_secs(2));
                    }
                    return;
                }
            }
        }
    }

    fn action(&mut self, id: u16) {
        if self.session.is_some() {
            if id == VIEW_WINDOW && unsafe { IsWindowEnabled(self.view_window).as_bool() } {
                if let Some(choice) = self.select_window() {
                    let _ = self.session.as_ref().unwrap().decisions.send(choice);
                }
                return;
            }
            let session = self.session.as_ref().unwrap();
            if session.stop.borrow().is_some() {
                return;
            }
            let choice = match id {
                VIEW if unsafe { IsWindowEnabled(self.view).as_bool() } => {
                    self.desktop_attempted = true;
                    self.choices(false, false);
                    let Some(identity) = &self.identity else { return };
                    Decision::View(identity.clone())
                }
                CONTROL if !self.window_mode && unsafe { IsWindowEnabled(self.control).as_bool() } => {
                    self.choices(false, false);
                    let Some(allowed) = self.live_control else { return };
                    Decision::SetControl(!allowed)
                }
                END => {
                    if unsafe { IsWindowEnabled(self.view).as_bool() } {
                        let _ = session.decisions.send(Decision::Deny);
                        self.choices(false, false);
                        label(self.end, "结束协助");
                    } else {
                        self.stop();
                    }
                    return;
                }
                _ => return,
            };
            let _ = session.decisions.send(choice);
        } else if self.close_at.is_none() && (id == JOIN || id == CREATE) {
            self.start(id == JOIN);
        }
    }
}

unsafe extern "system" fn procedure(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    match message {
        WM_COMMAND | WM_TIMER | WM_CLOSE => {
            let handled = WINDOW.with(|shared| {
                let Ok(mut shared) = shared.try_borrow_mut() else {
                    return false;
                };
                let Some(state) = shared.as_mut() else {
                    return false;
                };
                match message {
                    WM_COMMAND if wparam.0 >> 16 == 0 => state.action(wparam.0 as u16),
                    WM_COMMAND if wparam.0 as u16 == WINDOWS && state.candidates.is_some() => match (wparam.0 >> 16) as u32 {
                        CBN_SELCHANGE => {
                            let selected = unsafe { SendMessageW(state.picker, CB_GETCURSEL, None, None) }.0 >= 0;
                            enabled(state.view_window, selected);
                        }
                        CBN_SELENDCANCEL => state.stop(),
                        _ => {}
                    },
                    WM_TIMER => state.tick(),
                    WM_CLOSE if state.session.is_some() => {
                        state.exit_requested = true;
                        state.stop();
                    }
                    _ => return false,
                }
                true
            });
            if handled {
                return LRESULT(0);
            }
        }
        WM_DESTROY => {
            unsafe {
                PostQuitMessage(0);
            }
            return LRESULT(0);
        }
        _ => {}
    }
    unsafe { DefWindowProcW(window, message, wparam, lparam) }
}

pub fn run() {
    let brand = match brand::load() {
        Ok(brand) => brand,
        Err(error) => {
            unsafe {
                MessageBoxW(None, PCWSTR(wide(&error.to_string()).as_ptr()), w!("QuietDesk 临时协助"), MB_ICONERROR);
            }
            return;
        }
    };
    if launch(brand).is_err() {
        unsafe {
            MessageBoxW(None, w!("无法打开临时协助窗口。"), w!("QuietDesk 临时协助"), MB_ICONERROR);
        }
    }
}

fn launch(brand: Option<Brand>) -> windows::core::Result<()> {
    unsafe {
        let module = HINSTANCE(GetModuleHandleW(None)?.0);
        let cursor = LoadCursorW(None, IDC_ARROW)?;
        let class = WNDCLASSW {
            hInstance: module,
            hCursor: cursor,
            hbrBackground: HBRUSH((COLOR_WINDOW.0 + 1) as usize as *mut _),
            lpfnWndProc: Some(procedure),
            lpszClassName: CLASS,
            ..Default::default()
        };
        RegisterClassW(&class);
        let branded_title = brand.as_ref().map(|brand| wide(&format!("{} · QuietDesk 临时协助", brand.name)));
        let window = CreateWindowExW(
            WS_EX_TOPMOST,
            CLASS,
            branded_title.as_ref().map_or(w!("QuietDesk 临时协助"), |title| PCWSTR(title.as_ptr())),
            WS_CAPTION | WS_SYSMENU,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            545,
            408,
            None,
            None,
            Some(module),
            None,
        )?;
        let child = |class, title, style, x, y, width, height, id: u16| {
            let handle = CreateWindowExW(
                WINDOW_EX_STYLE::default(),
                class,
                title,
                WS_CHILD | WS_VISIBLE | style,
                x,
                y,
                width,
                height,
                Some(window),
                (id != 0).then_some(HMENU(id as usize as *mut _)),
                Some(module),
                None,
            )?;
            let font = GetStockObject(DEFAULT_GUI_FONT);
            SendMessageW(handle, WM_SETFONT, Some(WPARAM(font.0 as usize)), Some(LPARAM(1)));
            Ok::<_, windows::core::Error>(handle)
        };
        let static_style = WINDOW_STYLE::default();
        let edit_style = WINDOW_STYLE(ES_AUTOHSCROLL as u32) | WS_BORDER | WS_TABSTOP;
        let server_label =
            if brand.is_some() { w!("此协助包绑定的账号服务器（HTTPS）") } else { w!("技术员提供的账号服务器（HTTPS）") };
        child(w!("STATIC"), server_label, static_style, 20, 18, 490, 20, 0)?;
        let server = child(w!("EDIT"), w!(""), edit_style, 20, 40, 490, 25, 0)?;
        if let Some(brand) = &brand {
            label(server, &brand.origin);
        }
        child(w!("STATIC"), w!("协助码"), static_style, 20, 76, 490, 20, 0)?;
        let code = child(w!("EDIT"), w!(""), edit_style, 20, 98, 490, 25, 0)?;
        let button = |title, x, y, width, id| child(w!("BUTTON"), title, WS_TABSTOP, x, y, width, 29, id);
        let join = button(w!("领取邀请"), 20, 137, 126, JOIN)?;
        let create = button(w!("生成协助码"), 155, 137, 126, CREATE)?;
        let status = child(
            w!("STATIC"),
            w!("打开技术员的邀请，或生成一个协助码。"),
            WINDOW_STYLE(windows::Win32::System::SystemServices::SS_NOPREFIX.0),
            20,
            182,
            490,
            83,
            0,
        )?;
        let picker = child(w!("COMBOBOX"), w!(""), WINDOW_STYLE(CBS_DROPDOWNLIST as u32) | WS_TABSTOP | WS_VSCROLL, 20, 261, 490, 200, WINDOWS)?;
        let view = button(w!("观看整个屏幕"), 20, 308, 112, VIEW)?;
        let view_window = button(w!("共享一个窗口…"), 138, 308, 119, VIEW_WINDOW)?;
        let control = button(w!("允许键鼠控制"), 263, 308, 116, CONTROL)?;
        let end = button(w!("结束协助"), 385, 308, 125, END)?;
        let _ = ShowWindow(picker, SW_HIDE);
        if brand.as_ref().is_some_and(|brand| brand.profile == Profile::ViewOnly) {
            let _ = ShowWindow(control, SW_HIDE);
        }
        let state = Window {
            window,
            server,
            code,
            join,
            create,
            view,
            view_window,
            picker,
            candidates: None,
            window_mode: false,
            desktop_attempted: false,
            control,
            end,
            status,
            session: None,
            exit_requested: false,
            close_at: None,
            live_control: None,
            identity: None,
            brand,
        };
        state.choices(false, false);
        state.idle(true);
        WINDOW.with(|shared| *shared.borrow_mut() = Some(state));
        SetTimer(Some(window), 1, 75, None);
        let _ = ShowWindow(window, SW_SHOW);
        let mut message = MSG::default();
        while GetMessageW(&mut message, None, 0, 0).0 > 0 {
            if message.message == WM_KEYDOWN
                && message.wParam.0 == usize::from(VK_ESCAPE.0)
                && WINDOW.with(|shared| {
                    shared.borrow().as_ref().is_some_and(|state| {
                        if state.candidates.is_none() {
                            return false;
                        }
                        state.stop();
                        true
                    })
                })
            {
                continue;
            }
            if !IsDialogMessageW(window, &message).as_bool() {
                let _ = TranslateMessage(&message);
                DispatchMessageW(&message);
            }
        }
        Ok(())
    }
}
