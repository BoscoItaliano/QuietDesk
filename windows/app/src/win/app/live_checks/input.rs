//! Loopback only. Route a small input sequence to a disposable foreground
//! window, change its color and require fresh decoded video after each round.
use super::*;
use quietdesk_core::input::{DoubleClick, ViewerInputTranslator};
use windows::Win32::Foundation::{HINSTANCE, HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::w;

struct Preview(HWND);

unsafe extern "system" fn test_window(window: HWND, message: u32, w: WPARAM, l: LPARAM) -> LRESULT {
    unsafe { DefWindowProcW(window, message, w, l) }
}

impl Preview {
    fn open() -> Self {
        let displays = crate::win::displays::outputs().unwrap();
        assert_eq!(displays.len(), 1, "requires a single virtual display");
        let r = displays[0].bounds;
        unsafe {
            let instance = HINSTANCE(GetModuleHandleW(None).unwrap().0);
            let class = w!("QuietDesk.IsolatedInputTest");
            let spec = WNDCLASSW { lpfnWndProc: Some(test_window), hInstance: instance, lpszClassName: class, ..Default::default() };
            assert_ne!(RegisterClassW(&spec), 0);
            let window = CreateWindowExW(
                WS_EX_TOPMOST | WS_EX_TOOLWINDOW,
                class,
                w!("QuietDesk preview"),
                WS_POPUP | WS_VISIBLE,
                r.left,
                r.top,
                r.right - r.left,
                r.bottom - r.top,
                None,
                None,
                Some(instance),
                None,
            )
            .unwrap();
            let _ = SetForegroundWindow(window);
            Self(window)
        }
    }

    fn poll(&self, counts: &mut [usize; 3]) {
        unsafe {
            let mut message = MSG::default();
            while PeekMessageW(&mut message, Some(self.0), 0, 0, PM_REMOVE).as_bool() {
                match message.message {
                    WM_LBUTTONDOWN => counts[0] += 1,
                    WM_LBUTTONUP => counts[1] += 1,
                    WM_MOUSEWHEEL => counts[2] += 1,
                    _ => {}
                }
                DispatchMessageW(&message);
            }
            assert_eq!(GetForegroundWindow(), self.0, "lost the test window");
        }
    }

    fn repaint(&self, dark: bool) {
        unsafe {
            let mut rect = RECT::default();
            GetClientRect(self.0, &mut rect).unwrap();
            let dc = GetDC(Some(self.0));
            let brush = GetSysColorBrush(if dark { COLOR_WINDOWTEXT } else { COLOR_WINDOW });
            let painted = FillRect(dc, &rect, brush);
            ReleaseDC(Some(self.0), dc);
            assert_ne!(painted, 0);
        }
    }
}

impl Drop for Preview {
    fn drop(&mut self) {
        unsafe {
            let _ = DestroyWindow(self.0);
        }
    }
}

pub(in crate::win::app) fn exercise() {
    isolated();
    assert_eq!(std::env::var("QUIETDESK_ISOLATED_INPUT_CHECK").as_deref(), Ok("1"));
    let preview = Preview::open();
    let mut counts = [0; 3];
    preview.poll(&mut counts);
    let runtime = network_runtime();
    runtime.block_on(async {
        let key = PairingKey::generate().unwrap();
        let (send, signals) = mpsc::unbounded_channel();
        let mut monitor = Monitor { signals, current: None };
        let (host, listener) = listen_with_control(0, key.clone(), &send, true);
        let Signal::Listening(port) = monitor.wait("listener", |s| matches!(s, Signal::Listening(_))).await else { unreachable!() };
        let frame = Arc::new(Mutex::new(Frame::default()));
        for _ in 0..2 {
            monitor.current = None;
            let (commands, queue) = mpsc::unbounded_channel();
            let session = runtime.spawn(run_viewer(
                (Ipv4Addr::LOCALHOST.to_string(), port),
                key.clone(),
                SETTINGS,
                false,
                queue,
                frame.clone(),
                Arc::new(View(send.clone())),
            ));
            monitor.wait("opening picture", |s| matches!(s, Signal::Frame(_))).await;
            let mut input = ViewerInputTranslator::new(Default::default(), DoubleClick { interval: Duration::from_millis(300), distance: 2 });
            for round in 0..6 {
                let target = counts.map(|n| n + 10);
                for step in 0..10 {
                    preview.poll(&mut counts);
                    let x = 0.4 + f64::from(step) * 0.02;
                    let event_time = Duration::from_millis((round * 10 + step as u64) * 25);
                    for event in [
                        input.pointer_move(x, 0.5),
                        input.button(0, true, x, 0.5, event_time, (step * 10, 0)),
                        input.button(0, false, x, 0.5, event_time, (step * 10, 0)),
                        input.wheel(if step % 2 == 0 { 1.0 } else { -1.0 }, 0., x, 0.5),
                    ] {
                        commands.send(ViewerCommand::Input(event).into()).unwrap();
                    }
                    tokio::time::sleep(Duration::from_millis(25)).await;
                }
                timeout(Duration::from_secs(4), async {
                    loop {
                        preview.poll(&mut counts);
                        if counts == target {
                            break;
                        }
                        tokio::time::sleep(Duration::from_millis(10)).await;
                    }
                })
                .await
                .unwrap_or_else(|_| panic!("expected {target:?}, received {counts:?}"));
                let serial = frame.lock().unwrap().serial;
                preview.repaint(round % 2 == 0);
                monitor.wait("picture after input", |s| matches!(s, Signal::Frame(_)) && frame.lock().unwrap().serial > serial).await;
            }
            commands.send(ViewerCommand::Disconnect.into()).unwrap();
            assert!(timeout(Duration::from_secs(5), session).await.unwrap().unwrap().local_stop);
            monitor.wait("release", |s| matches!(s, Signal::Released)).await;
        }
        assert_eq!(counts, [120; 3]);
        drop(host);
        timeout(Duration::from_secs(5), listener).await.unwrap().unwrap();
    });
}
