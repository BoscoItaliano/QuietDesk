use super::super::account_routes::{ViewerTarget, ViewerToolsRoute};
use super::super::util::wide;
use super::super::workspace_style::{FontRole, Surface, TextTone, Theme};
use quietdesk_core::error::DeskError;
use quietdesk_core::port_mapping::{PortMappingState, PortMappingTarget, PortMappingViewer};
use std::sync::Once;
use tokio::runtime::Handle;
use tokio::sync::oneshot;
use tokio::task::AbortHandle;
use windows::Win32::Foundation::*;
use windows::Win32::Graphics::Gdi::{BeginPaint, COLOR_BTNFACE, EndPaint, GetSysColorBrush, HDC, PAINTSTRUCT};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::HiDpi::{AdjustWindowRectExForDpi, GetDpiForWindow};
use windows::Win32::UI::Input::KeyboardAndMouse::EnableWindow;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

const CLASS: PCWSTR = w!("QuietDeskAccountPortMapping");
const REFRESH: usize = 1;
const START: usize = 1;
const STOP: usize = 2;

pub(super) fn dialog_message(message: &MSG) -> bool {
    if !matches!(message.message, WM_KEYDOWN | WM_SYSKEYDOWN) {
        return false;
    }
    unsafe {
        let root = GetAncestor(message.hwnd, GA_ROOT);
        let mut name = [0u16; 32];
        let count = GetClassNameW(root, &mut name) as usize;
        name.get(..count) == Some(CLASS.as_wide()) && IsDialogMessageW(root, message).as_bool()
    }
}

pub(super) enum Source {
    Connected(ViewerToolsRoute),
    Account(Box<ViewerTarget>),
}

type RouteResult = Result<ViewerToolsRoute, DeskError>;

enum Route {
    Pending { result: oneshot::Receiver<RouteResult>, cancel: AbortHandle },
    Ready(ViewerToolsRoute),
    Closed,
}

impl Source {
    fn begin(self, runtime: &Handle) -> Route {
        match self {
            Self::Connected(route) => Route::Ready(route),
            Self::Account(target) => {
                let (send, result) = oneshot::channel();
                let task = runtime.spawn(async move {
                    let _ = send.send(target.open_account_tools().await);
                });
                Route::Pending { result, cancel: task.abort_handle() }
            }
        }
    }
}

impl Drop for Route {
    fn drop(&mut self) {
        if let Self::Pending { cancel, .. } = self {
            cancel.abort();
        }
    }
}

struct Dialog {
    theme: Theme,
    runtime: Handle,
    route: Route,
    viewer: Option<PortMappingViewer>,
    host: HWND,
    target_port: HWND,
    local_port: HWND,
    status: HWND,
    status_text: String,
    start: HWND,
    stop: HWND,
}

impl Dialog {
    fn start(&mut self) {
        let Route::Ready(route) = &self.route else { return };
        if self.viewer.is_some() || !route.active() {
            return;
        }
        let target_port = text(self.target_port).parse::<u16>();
        let local_port = text(self.local_port);
        let local_port = if local_port.is_empty() { Ok(0) } else { local_port.parse::<u16>() };
        let (Ok(target_port), Ok(local_port)) = (target_port, local_port) else {
            self.status("请填写 1 至 65535 的目标端口。本地端口可留空。");
            return;
        };
        match PortMappingTarget::new(&text(self.host), target_port) {
            Ok(target) => {
                let route = route.clone();
                let viewer = {
                    let _runtime = self.runtime.enter();
                    PortMappingViewer::start_routed(target, local_port, move || {
                        let route = route.clone();
                        async move { route.connect_mapping().await }
                    })
                };
                self.viewer = Some(viewer);
                self.refresh();
            }
            Err(error) => self.status(&error.to_string()),
        }
    }

    fn stop(&mut self) {
        if let Some(viewer) = &self.viewer {
            viewer.stop();
        }
    }

    fn status(&mut self, message: &str) {
        if self.status_text != message {
            let value = wide(message);
            if unsafe { SetWindowTextW(self.status, PCWSTR(value.as_ptr())) }.is_ok() {
                self.status_text = message.into();
            }
        }
    }

    fn route_ready(&mut self) -> bool {
        if let Route::Pending { result, .. } = &mut self.route {
            match result.try_recv() {
                Ok(Ok(route)) => {
                    self.route = Route::Ready(route);
                    self.status("");
                }
                Ok(Err(error)) => {
                    self.route = Route::Closed;
                    self.status(&error.to_string());
                }
                Err(oneshot::error::TryRecvError::Closed) => {
                    self.route = Route::Closed;
                    self.status("无法建立账号线路。");
                }
                Err(oneshot::error::TryRecvError::Empty) => {
                    self.status("正在建立账号线路…");
                }
            }
        }
        if let Route::Ready(route) = &self.route {
            if route.active() {
                return true;
            }
            self.route = Route::Closed;
            self.status("账号授权已结束，端口映射已停止。");
        }
        false
    }

    fn refresh(&mut self) {
        let authorized = self.route_ready();
        if !authorized {
            self.viewer.take();
        } else if let Some(viewer) = &self.viewer {
            match viewer.current_state() {
                PortMappingState::Authorizing => self.status("正在等待被控端确认…"),
                PortMappingState::Listening { port, connections } => self.status(&format!("本机监听 127.0.0.1:{port} · {connections} 条连接")),
                PortMappingState::TargetFailed { port, reason } => self.status(&format!("本机监听 127.0.0.1:{port} · {reason}")),
                PortMappingState::Failed(reason) => {
                    self.viewer.take();
                    self.status(&reason);
                }
                PortMappingState::Stopped => {
                    self.viewer.take();
                    self.status("端口映射已停止。");
                }
            }
        }
        let idle = authorized && self.viewer.is_none();
        for control in [self.host, self.target_port, self.local_port, self.start] {
            let _ = unsafe { EnableWindow(control, idle) };
        }
        let _ = unsafe { EnableWindow(self.stop, self.viewer.is_some()) };
    }
}

fn text(window: HWND) -> String {
    let mut buffer = [0u16; 64];
    let size = unsafe { GetWindowTextW(window, &mut buffer) } as usize;
    String::from_utf16_lossy(&buffer[..size]).trim().to_owned()
}

unsafe extern "system" fn window_proc(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    unsafe {
        let stored = GetWindowLongPtrW(window, GWLP_USERDATA) as *mut Dialog;
        if stored.is_null() {
            return DefWindowProcW(window, message, wparam, lparam);
        }
        match message {
            WM_PAINT => {
                let mut ps = PAINTSTRUCT::default();
                let dc = BeginPaint(window, &mut ps);
                let mut client = RECT::default();
                let _ = GetClientRect(window, &mut client);
                (*stored).theme.fill(dc, &client, Surface::Canvas);
                let _ = EndPaint(window, &ps);
                return LRESULT(0);
            }
            WM_ERASEBKGND => return LRESULT(1),
            WM_CTLCOLORSTATIC | WM_CTLCOLOREDIT => {
                let brush = (*stored).theme.control_colors(HDC(wparam.0 as _), Surface::Canvas, TextTone::Ink);
                return LRESULT(brush.0 as isize);
            }
            WM_CLOSE => {
                let _ = DestroyWindow(window);
            }
            WM_NCDESTROY => {
                let _ = KillTimer(Some(window), REFRESH);
                SetWindowLongPtrW(window, GWLP_USERDATA, 0);
                drop(Box::from_raw(stored));
                return DefWindowProcW(window, message, wparam, lparam);
            }
            WM_COMMAND => match wparam.0 & 0xffff {
                START => (*stored).start(),
                STOP => (*stored).stop(),
                _ => return DefWindowProcW(window, message, wparam, lparam),
            },
            WM_TIMER if wparam.0 == REFRESH => (*stored).refresh(),
            _ => return DefWindowProcW(window, message, wparam, lparam),
        }
        LRESULT(0)
    }
}

pub(super) fn open(owner: HWND, runtime: &Handle, source: Source) -> windows::core::Result<()> {
    static REGISTER: Once = Once::new();
    unsafe {
        let instance: HINSTANCE = GetModuleHandleW(None)?.into();
        REGISTER.call_once(|| {
            let class = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                lpfnWndProc: Some(window_proc),
                hInstance: instance,
                hCursor: LoadCursorW(None, IDC_ARROW).unwrap_or_default(),
                hbrBackground: GetSysColorBrush(COLOR_BTNFACE),
                lpszClassName: CLASS,
                ..Default::default()
            };
            RegisterClassExW(&class);
        });

        let dpi = GetDpiForWindow(owner).max(96);
        let px = |value: i32| value * dpi as i32 / 96;
        let style = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU;
        let ex_style = WS_EX_CONTROLPARENT;
        let mut bounds = RECT { right: px(460), bottom: px(240), ..Default::default() };
        AdjustWindowRectExForDpi(&mut bounds, style, false, ex_style, dpi)?;
        let mut parent = RECT::default();
        GetWindowRect(owner, &mut parent)?;
        let width = bounds.right - bounds.left;
        let height = bounds.bottom - bounds.top;
        let left = parent.left + (parent.right - parent.left - width) / 2;
        let top = parent.top + (parent.bottom - parent.top - height) / 2;
        let window = CreateWindowExW(ex_style, CLASS, w!("TCP 端口映射"), style, left, top, width, height, Some(owner), None, Some(instance), None)?;
        let theme = Theme::new(dpi);
        theme.apply_window_frame(window);
        let body_font = theme.font(FontRole::Body);

        let child = |class: PCWSTR, name: PCWSTR, style: WINDOW_STYLE, id: usize, [x, y, w, h]: [i32; 4]| -> windows::core::Result<HWND> {
            let hwnd = CreateWindowExW(
                WINDOW_EX_STYLE(0),
                class,
                name,
                WS_CHILD | WS_VISIBLE | style,
                px(x),
                px(y),
                px(w),
                px(h),
                Some(window),
                (id != 0).then_some(HMENU(id as _)),
                Some(instance),
                None,
            )?;
            SendMessageW(hwnd, WM_SETFONT, Some(WPARAM(body_font.0 as usize)), Some(LPARAM(1)));
            Ok(hwnd)
        };
        let state = (|| {
            child(w!("STATIC"), w!("被控端目标 IP"), WINDOW_STYLE(0), 0, [18, 24, 120, 24])?;
            child(w!("STATIC"), w!("目标端口"), WINDOW_STYLE(0), 0, [18, 60, 120, 24])?;
            child(w!("STATIC"), w!("本地端口（可留空）"), WINDOW_STYLE(0), 0, [18, 96, 134, 24])?;
            let edit = WS_TABSTOP | WS_BORDER | WINDOW_STYLE(ES_AUTOHSCROLL as u32);
            let host = child(w!("EDIT"), w!("127.0.0.1"), edit, 0, [154, 19, 288, 24])?;
            let target_port = child(w!("EDIT"), w!(""), edit, 0, [154, 55, 136, 24])?;
            let local_port = child(w!("EDIT"), w!(""), edit, 0, [154, 91, 136, 24])?;
            for (field, limit) in [(host, 47), (target_port, 5), (local_port, 5)] {
                SendMessageW(field, EM_SETLIMITTEXT, Some(WPARAM(limit)), None);
            }
            let start = child(w!("BUTTON"), w!("开始映射"), WS_TABSTOP, START, [18, 132, 98, 28])?;
            let stop = child(w!("BUTTON"), w!("停止"), WS_TABSTOP, STOP, [126, 132, 76, 28])?;
            let status = child(w!("STATIC"), w!(""), WINDOW_STYLE(0), 0, [18, 178, 424, 50])?;
            Ok::<_, windows::core::Error>(Dialog {
                theme,
                runtime: runtime.clone(),
                route: source.begin(runtime),
                viewer: None,
                host,
                target_port,
                local_port,
                status,
                status_text: String::new(),
                start,
                stop,
            })
        })();
        let state = match state {
            Ok(mut state) => {
                state.refresh();
                state
            }
            Err(error) => {
                let _ = DestroyWindow(window);
                return Err(error);
            }
        };
        SetWindowLongPtrW(window, GWLP_USERDATA, Box::into_raw(Box::new(state)) as isize);
        if SetTimer(Some(window), REFRESH, 250, None) == 0 {
            let error = windows::core::Error::from_thread();
            let _ = DestroyWindow(window);
            return Err(error);
        }
        let _ = ShowWindow(window, SW_SHOW);
    }
    Ok(())
}
