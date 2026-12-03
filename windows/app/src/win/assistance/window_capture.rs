use super::super::util::{failed, from_wide};
use quietdesk_core::error::{DeskError, Result};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use tokio::sync::watch;
use windows::Foundation::TypedEventHandler;
use windows::Graphics::Capture::*;
use windows::Graphics::DirectX::{Direct3D11::IDirect3DDevice, DirectXPixelFormat};
use windows::Graphics::SizeInt32;
use windows::Win32::Foundation::{E_NOINTERFACE, E_POINTER, HWND, LPARAM};
use windows::Win32::Graphics::Direct3D::D3D_DRIVER_TYPE_HARDWARE;
use windows::Win32::Graphics::Direct3D11::*;
use windows::Win32::Graphics::Dwm::{DWMWA_CLOAKED, DwmGetWindowAttribute};
use windows::Win32::Graphics::Dxgi::{Common::DXGI_FORMAT_B8G8R8A8_UNORM, IDXGIDevice};
use windows::Win32::System::WinRT::Direct3D11::{CreateDirect3D11DeviceFromDXGIDevice, IDirect3DDxgiInterfaceAccess};
use windows::Win32::System::WinRT::Graphics::Capture::IGraphicsCaptureItemInterop;
use windows::Win32::System::WinRT::{RO_INIT_MULTITHREADED, RoInitialize, RoUninitialize};
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{BOOL, Interface, factory};

use super::local_app::LaunchedApplication;
use super::window_pixels::pack_window_rows;

const BGRA: DirectXPixelFormat = DirectXPixelFormat::B8G8R8A8UIntNormalized;

pub(super) struct WindowChoice {
    handle: usize,
    thread: u32,
    process: u32,
    title: String,
    application: Option<Arc<LaunchedApplication>>,
}

impl WindowChoice {
    pub(super) fn title(&self) -> &str {
        &self.title
    }

    pub(super) fn restrict_to(&mut self, application: &Arc<LaunchedApplication>) -> bool {
        if !application.owns(self.process) {
            return false;
        }
        self.application = Some(application.clone());
        true
    }

    fn hwnd(&self) -> HWND {
        HWND(self.handle as *mut _)
    }

    fn still_visible(&self) -> bool {
        let mut process = 0;
        let thread = unsafe { GetWindowThreadProcessId(self.hwnd(), Some(&mut process)) };
        thread == self.thread && process == self.process && self.application.as_ref().is_none_or(|app| app.owns(process)) && visible(self.hwnd())
    }
}

pub(super) fn visible(window: HWND) -> bool {
    let mut cloaked = 0u32;
    unsafe {
        IsWindowVisible(window).as_bool()
            && !IsIconic(window).as_bool()
            && DwmGetWindowAttribute(window, DWMWA_CLOAKED, (&raw mut cloaked).cast(), size_of::<u32>() as u32).is_ok()
            && cloaked == 0
    }
}

pub(super) fn choices(owner: HWND) -> Vec<WindowChoice> {
    unsafe extern "system" fn visit(window: HWND, data: LPARAM) -> BOOL {
        let (owner, entries) = unsafe { &mut *(data.0 as *mut (HWND, Vec<WindowChoice>)) };
        if window == *owner || unsafe { window == GetShellWindow() || window == GetDesktopWindow() } || !visible(window) {
            return true.into();
        }
        let mut buffer = [0; 256];
        if unsafe { GetWindowTextW(window, &mut buffer) } == 0 {
            return true.into();
        }
        let mut process = 0;
        let thread = unsafe { GetWindowThreadProcessId(window, Some(&mut process)) };
        if thread != 0 {
            entries.push(WindowChoice {
                handle: window.0 as usize,
                thread,
                process,
                title: from_wide(&buffer).replace(char::is_control, " "),
                application: None,
            });
        }
        true.into()
    }
    let mut enumeration = (owner, Vec::new());
    let _ = unsafe { EnumWindows(Some(visit), LPARAM((&raw mut enumeration) as isize)) };
    enumeration.1
}

pub(super) fn lost_window() -> DeskError {
    DeskError::platform("所选窗口已关闭、隐藏或无法继续共享，协助已结束。")
}

struct CaptureApartment;

impl Drop for CaptureApartment {
    fn drop(&mut self) {
        unsafe { RoUninitialize() };
    }
}

/// The only capture item constructor in this path takes an HWND. The generic Windows
/// GraphicsCapturePicker may return displays and does not expose a source-type discriminator.
pub(super) struct SelectedWindow {
    choice: WindowChoice,
    item: GraphicsCaptureItem,
    token: i64,
    closed: watch::Receiver<bool>,
    _apartment: CaptureApartment,
}

impl SelectedWindow {
    pub(super) fn bind(choice: WindowChoice) -> Result<Self> {
        if !choice.still_visible() {
            return Err(lost_window());
        }
        // Titles can change after consent. Check the visible label again at the binding boundary.
        let mut buffer = [0; 256];
        unsafe { GetWindowTextW(choice.hwnd(), &mut buffer) };
        if from_wide(&buffer).replace(char::is_control, " ") != choice.title {
            return Err(lost_window());
        }
        let prepare = failed("选择共享窗口");
        unsafe { RoInitialize(RO_INIT_MULTITHREADED) }.map_err(&prepare)?;
        let apartment = CaptureApartment;
        if !GraphicsCaptureSession::IsSupported().map_err(&prepare)? {
            return Err(DeskError::platform("此设备不支持 Windows 窗口共享。"));
        }
        let factory = factory::<GraphicsCaptureItem, IGraphicsCaptureItemInterop>().map_err(&prepare)?;
        let item: GraphicsCaptureItem = unsafe { factory.CreateForWindow(choice.hwnd()) }.map_err(&prepare)?;
        let (closed, receiver) = watch::channel(false);
        let token = item
            .Closed(&TypedEventHandler::new(move |_, _| {
                closed.send_replace(true);
                Ok(())
            }))
            .map_err(prepare)?;
        let selected = Self { choice, item, token, closed: receiver, _apartment: apartment };
        selected.check()?;
        Ok(selected)
    }

    pub(super) fn title(&self) -> &str {
        self.choice.title()
    }

    pub(super) fn check(&self) -> Result<()> {
        if *self.closed.borrow() || !self.choice.still_visible() { Err(lost_window()) } else { Ok(()) }
    }

    pub(super) async fn interrupted(&self) -> DeskError {
        let mut closed = self.closed.clone();
        loop {
            if let Err(error) = self.check() {
                return error;
            }
            let _ = tokio::time::timeout(std::time::Duration::from_millis(100), closed.changed()).await;
        }
    }

    pub(super) fn size(&self) -> Result<SizeInt32> {
        let size = self.item.Size().map_err(failed("读取共享窗口尺寸"))?;
        dimensions(size)?;
        Ok(size)
    }
}

impl Drop for SelectedWindow {
    fn drop(&mut self) {
        let _ = self.item.RemoveClosed(self.token);
    }
}

fn dimensions(size: SizeInt32) -> Result<(usize, usize)> {
    if !(1..=16384).contains(&size.Width) || !(1..=16384).contains(&size.Height) || i64::from(size.Width) * i64::from(size.Height) > 3840 * 2160 * 2 {
        return Err(DeskError::platform("所选窗口的采集尺寸不可用。"));
    }
    Ok((size.Width as usize, size.Height as usize))
}

pub(super) struct WindowCapture {
    session: GraphicsCaptureSession,
    pool: Direct3D11CaptureFramePool,
    device: ID3D11Device,
    context: ID3D11DeviceContext,
    winrt: IDirect3DDevice,
    arrived: Arc<AtomicBool>,
    frame_token: i64,
    size: SizeInt32,
    staging: Option<ID3D11Texture2D>,
}

pub(super) enum WindowFrame {
    Idle,
    Resized,
    Pixels((usize, usize)),
}

impl WindowCapture {
    pub(super) fn open(target: &SelectedWindow) -> Result<Self> {
        target.check()?;
        let size = target.size()?;
        let prepare = failed("启动 Windows 窗口采集");
        let (mut device, mut context) = (None, None);
        unsafe {
            D3D11CreateDevice(
                None,
                D3D_DRIVER_TYPE_HARDWARE,
                Default::default(),
                D3D11_CREATE_DEVICE_BGRA_SUPPORT,
                None,
                D3D11_SDK_VERSION,
                Some(&mut device),
                None,
                Some(&mut context),
            )
        }
        .map_err(&prepare)?;
        let device: ID3D11Device = device.ok_or_else(lost_window)?;
        let context = context.ok_or_else(lost_window)?;
        let dxgi = device.cast::<IDXGIDevice>().map_err(&prepare)?;
        let winrt: IDirect3DDevice = unsafe { CreateDirect3D11DeviceFromDXGIDevice(&dxgi) }.and_then(|device| device.cast()).map_err(&prepare)?;
        let pool = Direct3D11CaptureFramePool::CreateFreeThreaded(&winrt, BGRA, 2, size).map_err(&prepare)?;
        let session = pool.CreateCaptureSession(&target.item).map_err(&prepare)?;
        match session.SetIncludeSecondaryWindows(false) {
            Ok(()) => {}
            Err(error) if error.code() == E_NOINTERFACE => {} // Older WGC only captures the item.
            Err(error) => return Err(prepare(error)),
        }
        session.SetIsCursorCaptureEnabled(false).map_err(&prepare)?;
        let arrived = Arc::new(AtomicBool::new(false));
        let signal = arrived.clone();
        let frame_token = pool
            .FrameArrived(&TypedEventHandler::new(move |_, _| {
                signal.store(true, Ordering::Release);
                Ok(())
            }))
            .map_err(&prepare)?;
        let capture = Self { session, pool, device, context, winrt, arrived, frame_token, size, staging: None };
        capture.session.StartCapture().map_err(prepare)?;
        Ok(capture)
    }

    pub(super) fn grab(&mut self, pixels: &mut Vec<u8>) -> Result<WindowFrame> {
        if !self.arrived.swap(false, Ordering::AcqRel) {
            return Ok(WindowFrame::Idle);
        }
        let read = failed("读取所选窗口画面");
        let mut newest = None;
        // Drain the two-buffer pool so a viewer with limited credits sees the latest frame.
        for _ in 0..2 {
            match self.pool.TryGetNextFrame() {
                Ok(frame) => newest = Some(frame),
                Err(error) if error.code() == E_POINTER => break,
                Err(error) => return Err(read(error)),
            }
        }
        let Some(frame) = newest else {
            return Ok(WindowFrame::Idle);
        };
        let size = frame.ContentSize().map_err(&read)?;
        let (width, height) = dimensions(size)?;
        if size != self.size {
            frame.Close().map_err(&read)?;
            self.pool.Recreate(&self.winrt, BGRA, 2, size).map_err(read)?;
            self.size = size;
            self.staging = None;
            return Ok(WindowFrame::Resized);
        }
        let access = frame.Surface().and_then(|surface| surface.cast::<IDirect3DDxgiInterfaceAccess>()).map_err(&read)?;
        let texture: ID3D11Texture2D = unsafe { access.GetInterface() }.map_err(&read)?;
        self.read_pixels(&texture, width, height, pixels)?;
        frame.Close().map_err(read)?;
        Ok(WindowFrame::Pixels((width, height)))
    }

    fn read_pixels(&mut self, texture: &ID3D11Texture2D, width: usize, height: usize, pixels: &mut Vec<u8>) -> Result<()> {
        let read = failed("复制所选窗口画面");
        let mut desc = D3D11_TEXTURE2D_DESC::default();
        unsafe { texture.GetDesc(&mut desc) };
        if desc.Width as usize != width || desc.Height as usize != height || desc.Format != DXGI_FORMAT_B8G8R8A8_UNORM {
            return Err(lost_window());
        }
        if self.staging.is_none() {
            let mut staging = None;
            desc.Usage = D3D11_USAGE_STAGING;
            desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ.0 as u32;
            desc.BindFlags = 0;
            desc.MiscFlags = 0;
            unsafe { self.device.CreateTexture2D(&desc, None, Some(&mut staging)) }.map_err(&read)?;
            self.staging = staging;
        }
        let staging = self.staging.as_ref().ok_or_else(lost_window)?;
        let mut mapped = D3D11_MAPPED_SUBRESOURCE::default();
        unsafe {
            self.context.CopyResource(staging, texture);
            self.context.Map(staging, 0, D3D11_MAP_READ, 0, Some(&mut mapped)).map_err(read)?;
        }
        let pitch = mapped.RowPitch as usize;
        let accepted = !mapped.pData.is_null() && pitch >= width * 4;
        if accepted {
            pack_window_rows(width, height, pixels, |y| {
                // The mapped staging texture has exactly this content size. Read the active
                // columns of each row while mapped, leaving any alignment bytes untouched.
                unsafe { std::slice::from_raw_parts(mapped.pData.cast::<u8>().add(y * pitch), width * 4) }
            });
        }
        unsafe { self.context.Unmap(staging, 0) };
        if accepted { Ok(()) } else { Err(lost_window()) }
    }
}

impl Drop for WindowCapture {
    fn drop(&mut self) {
        let _ = self.session.Close();
        let _ = self.pool.RemoveFrameArrived(self.frame_token);
        let _ = self.pool.Close();
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{Duration, Instant};
    use windows::Win32::Foundation::{COLORREF, HINSTANCE, LRESULT, WPARAM};
    use windows::Win32::Graphics::Gdi::{CreateSolidBrush, UpdateWindow};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::core::{PCWSTR, w};

    unsafe extern "system" fn fixture_procedure(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
        unsafe { DefWindowProcW(window, message, wparam, lparam) }
    }

    struct Fixture(HWND);

    impl Fixture {
        fn show(class: PCWSTR, title: PCWSTR, color: u32, x: i32, width: i32) -> Self {
            unsafe {
                let module = HINSTANCE(GetModuleHandleW(None).unwrap().0);
                let class = WNDCLASSW {
                    lpfnWndProc: Some(fixture_procedure),
                    hInstance: module,
                    hbrBackground: CreateSolidBrush(COLORREF(color)),
                    lpszClassName: class,
                    ..Default::default()
                };
                assert_ne!(RegisterClassW(&class), 0);
                let window =
                    CreateWindowExW(WS_EX_TOPMOST, class.lpszClassName, title, WS_POPUP | WS_VISIBLE, x, 60, width, 180, None, None, Some(module), None)
                        .unwrap();
                let _ = UpdateWindow(window);
                Self(window)
            }
        }
    }

    impl Drop for Fixture {
        fn drop(&mut self) {
            let _ = unsafe { DestroyWindow(self.0) };
        }
    }

    fn pump_messages() {
        unsafe {
            let mut message = MSG::default();
            while PeekMessageW(&mut message, None, 0, 0, PM_REMOVE).as_bool() {
                DispatchMessageW(&message);
            }
        }
    }

    #[test]
    #[ignore = "requires an isolated interactive Windows compositor and shows two synthetic windows"]
    fn physical_wgc_excludes_a_separately_colored_overlapping_window() {
        let selected_fixture = Fixture::show(w!("QuietDeskFixtureNotes"), w!("Synthetic guest notes"), 0x0947D5, 60, 280);
        let _overlay = Fixture::show(w!("QuietDeskFixtureOverlay"), w!("Synthetic private overlay"), 0xD91F04, 200, 200);
        let choice = choices(HWND::default()).into_iter().find(|candidate| candidate.hwnd() == selected_fixture.0).unwrap();
        let target = SelectedWindow::bind(choice).unwrap();
        let mut capture = WindowCapture::open(&target).unwrap();
        let mut pixels = Vec::new();
        let limit = Instant::now() + Duration::from_secs(5);
        loop {
            assert!(Instant::now() < limit, "the selected WGC source supplied no fixture frame");
            pump_messages();
            if let WindowFrame::Pixels((width, height)) = capture.grab(&mut pixels).unwrap() {
                assert!(pixels.as_chunks::<4>().0.iter().all(|pixel| pixel[..3] != [217, 31, 4]));
                for (x, y) in [(width / 4, height / 2), (3 * width / 4, height / 2)] {
                    let index = (y * width + x) * 4;
                    assert_eq!(&pixels[index..index + 3], &[9, 71, 213]);
                }
                break;
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        drop(selected_fixture);
        assert!(target.check().is_err(), "the closed source must end the session");
    }
}
