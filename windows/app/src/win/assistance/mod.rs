mod session;

use super::util::{from_wide, wide};
use session::{Decision, Update};
use std::cell::RefCell;
use std::sync::mpsc::{Receiver, channel};
use std::time::{Duration, Instant};
use tokio::sync::{mpsc, watch};
use windows::Win32::Foundation::{HINSTANCE, HWND, LPARAM, LRESULT, WPARAM};
use windows::Win32::Graphics::Gdi::{COLOR_WINDOW, DEFAULT_GUI_FONT, GetStockObject, HBRUSH};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Input::KeyboardAndMouse::{EnableWindow, IsWindowEnabled};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

const CLASS: PCWSTR = w!("QuietDeskPortableAssistance");
const JOIN: u16 = 1;
const CREATE: u16 = 2;
const VIEW: u16 = 3;
const CONTROL: u16 = 4;
const END: u16 = 5;

struct Session {
    decisions: mpsc::UnboundedSender<Decision>,
    stop: watch::Sender<bool>,
    updates: Receiver<Update>,
}

struct Window {
    window: HWND,
    server: HWND,
    code: HWND,
    join: HWND,
    create: HWND,
    view: HWND,
    control: HWND,
    end: HWND,
    status: HWND,
    session: Option<Session>,
    exit_requested: bool,
    close_at: Option<Instant>,
    live_control: Option<bool>,
    technician: String,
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
        for handle in [self.server, self.code, self.join, self.create] {
            enabled(handle, idle);
        }
        enabled(self.end, !idle);
    }

    fn choices(&self, view: bool, control: bool) {
        enabled(self.view, view);
        enabled(self.control, control);
    }

    fn start(&mut self, joining: bool) {
        let server = text(self.server).trim().to_owned();
        let code = if joining { text(self.code).trim().to_owned() } else { String::new() };
        if server.is_empty() || joining && code.is_empty() {
            label(self.status, "请输入技术员提供的账号服务器地址和协助码。");
            return;
        }
        let (decisions, inbox) = mpsc::unbounded_channel();
        let (stop, stopping) = watch::channel(false);
        let (ui, updates) = channel();
        let worker =
            std::thread::Builder::new().name("assistance".into()).spawn(move || match tokio::runtime::Builder::new_current_thread().enable_all().build() {
                Ok(runtime) => runtime.block_on(session::run(server, code, inbox, stopping, ui)),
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
        if let Some(session) = &self.session {
            session.stop.send_replace(true);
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
        loop {
            let update = match session.updates.try_recv() {
                Ok(update) => update,
                Err(std::sync::mpsc::TryRecvError::Empty) => return,
                Err(std::sync::mpsc::TryRecvError::Disconnected) => Update::Finished("临时协助已停止。".into()),
            };
            if *session.stop.borrow() && !matches!(update, Update::Finished(_)) {
                continue;
            }
            match update {
                Update::Waiting(code) => {
                    label(self.status, "等待技术员领取。请通过你信任的渠道把协助码发给技术员。");
                    label(self.code, &code);
                }
                Update::Confirm { technician, error } => {
                    self.technician = technician;
                    label(self.code, "");
                    let prompt = error.as_deref().unwrap_or("请先核对技术员身份，再选择是否允许观看。此时尚未共享。");
                    label(self.status, &format!("技术员  {}\r\n{prompt}", self.technician));
                    self.choices(true, false);
                    label(self.end, "拒绝／结束");
                }
                Update::Connecting => {
                    self.choices(false, false);
                    label(self.end, "结束协助");
                    label(self.status, &format!("技术员  {}\r\n正在建立加密连接。", self.technician));
                }
                Update::Viewing(control) => {
                    self.live_control = Some(control);
                    self.choices(false, true);
                    label(self.control, if control { "收回键鼠控制" } else { "允许键鼠控制" });
                    let status = if control { "正在共享屏幕，已允许键鼠控制。" } else { "正在共享屏幕，仅允许观看。" };
                    label(self.status, &format!("技术员  {}\r\n{status}", self.technician));
                }
                Update::Finished(reason) => {
                    let completed = self.live_control.take().is_some() || !self.technician.is_empty() || *session.stop.borrow();
                    self.session = None;
                    self.technician.clear();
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
        if let Some(session) = &self.session {
            let choice = match id {
                VIEW => {
                    self.choices(false, false);
                    Decision::View
                }
                CONTROL => {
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
    if launch().is_err() {
        unsafe {
            MessageBoxW(None, w!("无法打开临时协助窗口。"), w!("QuietDesk 临时协助"), MB_ICONERROR);
        }
    }
}

fn launch() -> windows::core::Result<()> {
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
        let window = CreateWindowExW(
            WS_EX_TOPMOST,
            CLASS,
            w!("QuietDesk 临时协助"),
            WS_CAPTION | WS_SYSMENU,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            545,
            357,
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
        child(w!("STATIC"), w!("技术员提供的账号服务器（HTTPS）"), static_style, 20, 18, 490, 20, 0)?;
        let server = child(w!("EDIT"), w!(""), edit_style, 20, 40, 490, 25, 0)?;
        child(w!("STATIC"), w!("协助码"), static_style, 20, 76, 490, 20, 0)?;
        let code = child(w!("EDIT"), w!(""), edit_style, 20, 98, 490, 25, 0)?;
        let button = |title, x, y, width, id| child(w!("BUTTON"), title, WS_TABSTOP, x, y, width, 29, id);
        let join = button(w!("领取邀请"), 20, 137, 126, JOIN)?;
        let create = button(w!("生成协助码"), 155, 137, 126, CREATE)?;
        let status = child(w!("STATIC"), w!("打开技术员的邀请，或生成一个协助码。"), static_style, 20, 182, 490, 74, 0)?;
        let view = button(w!("仅允许观看"), 20, 264, 106, VIEW)?;
        let control = button(w!("允许键鼠控制"), 133, 264, 116, CONTROL)?;
        let end = button(w!("结束协助"), 385, 264, 125, END)?;
        let state = Window {
            window,
            server,
            code,
            join,
            create,
            view,
            control,
            end,
            status,
            session: None,
            exit_requested: false,
            close_at: None,
            live_control: None,
            technician: String::new(),
        };
        state.choices(false, false);
        state.idle(true);
        WINDOW.with(|shared| *shared.borrow_mut() = Some(state));
        SetTimer(Some(window), 1, 75, None);
        let _ = ShowWindow(window, SW_SHOW);
        let mut message = MSG::default();
        while GetMessageW(&mut message, None, 0, 0).0 > 0 {
            if !IsDialogMessageW(window, &message).as_bool() {
                let _ = TranslateMessage(&message);
                DispatchMessageW(&message);
            }
        }
        Ok(())
    }
}
