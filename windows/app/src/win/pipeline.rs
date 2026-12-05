//! The host's capture thread converts screen images to NV12 and encodes them within the viewer's frame credits.

use super::capture::{Pointer, ScreenCapture};

#[path = "capture_clock.rs"]
mod capture_clock;
use super::codec::{H264Encoder, HardwareEncoder, MediaFoundation, encoder_texture};
use super::desktop_session::DesktopLease;
use super::display_mode_session;
use super::displays::{self, Display};
use super::gesture_host::GestureHost;
use super::gpu_video::GpuScaler;
use super::host_cursor::{CursorTarget, CursorWorker, EmbeddedPointer};
use super::local_privacy::{self, Overlay, PrivacyState};
use super::util::{Com, failed};
use super::video_stats::VideoStats;
use super::{clipboard, inject};
use capture_clock::CaptureCadence;
use quietdesk_core::display::{DisplaySwitch, HostDisplays};
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::host::{FrameSink, FrameSubmission, HostCursorSample, HostPlatform, InputActionOutcome};
use quietdesk_core::input::InjectOp;
use quietdesk_core::messages::{DesktopWait, InputAction, RemoteDesktopAction, SessionEffectsState, StreamSettings, VideoCodec, VideoStreamState};
use quietdesk_core::pixel::{Nv12Converter, draw_pointer};
use quietdesk_core::session_permissions::SessionPermission;
use quietdesk_core::temporary_assistance::AssistScope;
use quietdesk_core::video::EncodedFrame;
use std::num::NonZeroU32;
use std::sync::mpsc::{Receiver, RecvTimeoutError, Sender, channel};
use std::sync::{Arc, Mutex, Weak};
use std::time::{Duration, Instant};
use tokio::sync::{oneshot, watch};
use windows::Win32::Graphics::Direct3D11::*;
use windows::Win32::Graphics::Dxgi::IDXGIDevice;
use windows::core::Interface;

enum Command {
    Stop,
    MatchLocalDisplay(display_mode_session::Request),
    Privacy(bool, Option<oneshot::Sender<Result<()>>>),
    Size(Sender<Result<(u32, u32)>>),
    InitialSize(oneshot::Sender<Result<(u32, u32)>>),
    Displays(oneshot::Sender<Result<HostDisplays>>),
    SwitchDisplay(u32, StreamSettings, FrameSink, oneshot::Sender<Result<DisplaySwitch>>),
    ProbeCodec(StreamSettings, VideoCodec, bool, oneshot::Sender<bool>),
    Configure(StreamSettings, VideoCodec, bool, FrameSink, oneshot::Sender<Result<(VideoStreamState, VideoCodec)>>),
    Bitrate(i64, oneshot::Sender<Result<()>>),
    Pause(bool, oneshot::Sender<Result<()>>),
    KeyFrame(oneshot::Sender<Result<()>>),
    Cursor(Option<watch::Sender<Option<HostCursorSample>>>, oneshot::Sender<Result<()>>),
}

struct PictureConversion {
    cpu: Nv12Converter,
    gpu: Option<GpuScaler>,
    gpu_unavailable: bool,
    gpu_picture: bool,
    size: (u32, u32),
    fps: u32,
    nv12: Vec<u8>,
    p010: Vec<u8>,
}

impl PictureConversion {
    fn new(source: (usize, usize), size: (u32, u32), fps: u32) -> Self {
        let cpu = Nv12Converter::new(source, (size.0 as usize, size.1 as usize));
        let nv12 = vec![0; cpu.output_bytes()];
        Self { cpu, gpu: None, gpu_unavailable: false, gpu_picture: false, size, fps, nv12, p010: Vec::new() }
    }

    fn prepare(&mut self, screen: &mut ScreenCapture) -> Result<()> {
        if self.gpu_unavailable || self.gpu.is_some() {
            return Ok(());
        }
        let Some(device) = screen.gpu_scaling_device() else { return Ok(()) };
        let source = (screen.width() as u32, screen.height() as u32);
        match GpuScaler::new(device, source, self.size, self.fps).and_then(|scaler| {
            screen.enable_gpu_capture()?;
            Ok(scaler)
        }) {
            Ok(scaler) => self.gpu = Some(scaler),
            Err(error) => {
                self.gpu_unavailable = true;
                log::info!("GPU scaling is unavailable; using CPU conversion: {error}");
                screen.disable_gpu_capture()?;
            }
        }
        Ok(())
    }

    fn convert(&mut self, screen: &mut ScreenCapture, hardware: bool) -> Result<()> {
        self.gpu_picture = false;
        if let Some(texture) = screen.gpu_frame() {
            let scaler = self.gpu.as_mut().expect("GPU capture follows scaler setup");
            match scaler.convert(texture).and_then(|()| if hardware { Ok(()) } else { scaler.read_nv12(&mut self.nv12) }) {
                Ok(()) => {
                    self.gpu_picture = hardware;
                    return Ok(());
                }
                Err(error) => {
                    log::warn!("GPU scaling failed; using CPU conversion: {error}");
                    self.gpu = None;
                    self.gpu_unavailable = true;
                    screen.disable_gpu_capture()?;
                }
            }
        }
        let size = (screen.width(), screen.height());
        let pointer = screen.pointer();
        self.convert_pixels(&mut screen.frame, size, pointer.as_ref());
        Ok(())
    }

    fn convert_main10(&mut self, pixels: &mut [u8], scrgb: &[[f32; 3]], source: (usize, usize), pointer: Option<&Pointer>) {
        let target = (self.size.0 as usize, self.size.1 as usize);
        self.p010.resize(target.0 * target.1 * 3, 0);
        let stride = source.0 * 4;
        let patch =
            pointer.and_then(|pointer| draw_pointer(pixels, stride, source, &pointer.shape, pointer.x - pointer.hotspot.0, pointer.y - pointer.hotspot.1));
        let sample = |x, y| {
            let index = y * source.0 + x;
            if patch.as_ref().and_then(|patch| patch.original_pixel(x, y)).is_some_and(|old| old != &pixels[index * 4..index * 4 + 4]) {
                [2, 1, 0].map(|channel| {
                    let srgb = f32::from(pixels[index * 4 + channel]) / 255.0;
                    if srgb <= 0.04045 { srgb / 12.92 } else { ((srgb + 0.055) / 1.055).powf(2.4) }
                })
            } else {
                scrgb[index]
            }
        };
        quietdesk_core::pixel::hdr::scrgb_to_p010(
            target,
            |x, y| {
                if source == target {
                    return sample(x, y);
                }
                let scale = |position: usize, from: usize, to: usize| ((position as f32 + 0.5) * from as f32 / to as f32 - 0.5).clamp(0.0, (from - 1) as f32);
                let (sx, sy) = (scale(x, source.0, target.0), scale(y, source.1, target.1));
                let (ix, iy) = (sx as usize, sy as usize);
                let (next_x, next_y) = ((ix + 1).min(source.0 - 1), (iy + 1).min(source.1 - 1));
                let (fx, fy) = (sx - ix as f32, sy - iy as f32);
                let [a, b, c, d] = [sample(ix, iy), sample(next_x, iy), sample(ix, next_y), sample(next_x, next_y)];
                std::array::from_fn(|i| (a[i] * (1.0 - fx) + b[i] * fx) * (1.0 - fy) + (c[i] * (1.0 - fx) + d[i] * fx) * fy)
            },
            &mut self.p010,
        );
        if let Some(patch) = patch {
            patch.restore(pixels, stride);
        }
        self.gpu_picture = false;
    }

    fn convert_pixels(&mut self, pixels: &mut [u8], size: (usize, usize), pointer: Option<&Pointer>) {
        self.gpu_picture = false;
        let stride = size.0 * 4;
        let patch =
            pointer.and_then(|pointer| draw_pointer(pixels, stride, size, &pointer.shape, pointer.x - pointer.hotspot.0, pointer.y - pointer.hotspot.1));
        self.cpu.convert(pixels, stride, &mut self.nv12);
        if let Some(patch) = patch {
            patch.restore(pixels, stride);
        }
    }
}

struct HardwareVideo {
    encoder: HardwareEncoder,
    device: ID3D11Device,
    context: ID3D11DeviceContext,
    flush_cpu_upload: bool,
}

impl HardwareVideo {
    fn new(device: &ID3D11Device, width: u32, height: u32, settings: StreamSettings, codec: VideoCodec, main10_pq: bool) -> Result<Self> {
        let context = unsafe { device.GetImmediateContext() }.map_err(failed("读取硬件编码设备上下文"))?;
        let adapter = unsafe { device.cast::<IDXGIDevice>().and_then(|device| device.GetAdapter()).and_then(|adapter| adapter.GetDesc()) }
            .map_err(failed("读取硬件编码显卡"))?;
        let encoder = HardwareEncoder::new(width, height, settings, device, codec, main10_pq)?;
        Ok(Self { encoder, device: device.clone(), context, flush_cpu_upload: adapter.VendorId == 0x10de })
    }

    fn submit(&mut self, picture: &PictureConversion) -> Result<bool> {
        let pq = self.encoder.main10_pq;
        let pixels = if pq { &picture.p010 } else { &picture.nv12 };
        let texture = encoder_texture(&self.device, picture.size, (!picture.gpu_picture).then_some(pixels), pq)?;
        if picture.gpu_picture {
            // The transform may still own the submitted texture at the next desktop update.
            let scaled = picture.gpu.as_ref().expect("GPU picture was produced by a scaler").texture();
            unsafe { self.context.CopyResource(&texture, scaled) };
        } else if self.flush_cpu_upload {
            // The NVIDIA transform can access a CPU-initialized texture before its upload is submitted.
            unsafe { self.context.Flush() };
        }
        self.encoder.submit(&texture)
    }
}

enum Encoder {
    Hardware(Box<HardwareVideo>),
    Software(H264Encoder),
}

struct Stream {
    main10_requested: bool,
    stats: Option<VideoStats>,
    picture: PictureConversion,
    encoder: Encoder,
    settings: StreamSettings,
    sink: FrameSink,
    cadence: CaptureCadence,
    /// The viewer has nothing to predict from: the next frame is a keyframe of the screen as it is.
    fresh: bool,
    /// Frames in a row that were encoded while a keyframe was wanted and were not one.
    refused_key_frames: u32,
    /// Frames given to the encoder since the stream last turned fresh, for the log.
    fed: u32,
    /// Repeats of the current picture still to feed, so an encoder that holds frames back lets it out.
    flush: u32,
}

impl Stream {
    fn main10_pq(&self) -> bool {
        matches!(&self.encoder, Encoder::Hardware(hardware) if hardware.encoder.main10_pq)
    }

    fn codec(&self) -> VideoCodec {
        match &self.encoder {
            Encoder::Hardware(hardware) => hardware.encoder.codec(),
            Encoder::Software(_) => VideoCodec::H264,
        }
    }

    fn set_bitrate(&mut self, megabits: i64) -> Result<()> {
        match &mut self.encoder {
            Encoder::Hardware(hardware) => hardware.encoder.set_bitrate(megabits),
            Encoder::Software(software) => software.set_bitrate(megabits),
        }?;
        self.settings.megabits = megabits;
        Ok(())
    }

    fn use_software(&mut self, error: &DeskError) -> Result<()> {
        let (width, height) = self.picture.size;
        log::warn!("{:?} hardware encoding stopped; resuming with software H.264 at {width}x{height}: {error}", self.codec());
        self.encoder = Encoder::Software(H264Encoder::new(width, height, self.settings)?);
        self.cadence.resume(Instant::now());
        self.restart_from_key_frame(false)
    }

    fn can_capture(&self) -> bool {
        let slots = self.sink.available_credit();
        match &self.encoder {
            Encoder::Software(_) => slots != 0,
            Encoder::Hardware(hardware) => {
                let slots = if self.fresh { slots.min(1) } else { slots };
                hardware.encoder.can_submit() && (hardware.encoder.pending() as usize) < slots
            }
        }
    }

    fn video_wait(&self, now: Instant) -> Duration {
        let mut wait = if self.can_capture() { self.cadence.wait(now) } else { Duration::from_millis(2) };
        if let Encoder::Hardware(hardware) = &self.encoder
            && (hardware.encoder.pending() != 0 || !hardware.encoder.can_submit())
        {
            wait = wait.min(Duration::from_millis(2));
        }
        wait
    }

    fn output(&mut self, outputs: &mut Vec<EncodedFrame>) -> FrameSubmission {
        let stats = self.stats.as_mut().expect("statistics begin before video encoding");
        let mut submission = FrameSubmission::Queued;
        for frame in outputs.drain(..) {
            if submission != FrameSubmission::Queued {
                // A rejected reference frame may be needed by later outputs of this encoding call.
                stats.output(FrameSubmission::Dropped);
                continue;
            }
            if self.fresh && !frame.is_key_frame() {
                stats.output(FrameSubmission::Dropped);
                self.refused_key_frames += 1;
                continue;
            }
            let bytes = frame.avcc.len();
            submission = self.sink.try_submit(frame);
            stats.output(submission);
            if self.fresh && submission == FrameSubmission::Queued {
                log::info!("the stream opens with a keyframe of {bytes} bytes after {} captured frames", self.fed);
                if let Encoder::Software(software) = &self.encoder
                    && software.pending() > 0
                {
                    log::warn!("the encoder holds {} frames back; the picture is repeated after each change to let it out", software.pending());
                }
                self.fresh = false;
                self.refused_key_frames = 0;
            }
        }
        submission
    }

    /// After a pause or an interrupted capture the viewer's picture is stale: continue with a keyframe.
    fn restart_from_key_frame(&mut self, discard_software_pending: bool) -> Result<()> {
        self.fresh = true;
        self.refused_key_frames = 0;
        self.fed = 0;
        self.flush = 0;
        match &mut self.encoder {
            Encoder::Hardware(hardware) => {
                if hardware.encoder.pending() > 0 {
                    // Never let an older in-flight IDR open this gate after a pause or route change.
                    hardware.encoder.restart(self.settings, &hardware.device)?;
                }
                hardware.encoder.request_key_frame();
            }
            Encoder::Software(software) => {
                if discard_software_pending && software.pending() > 0 {
                    software.restart()?;
                }
                software.request_key_frame();
            }
        }
        Ok(())
    }

    fn request_key_frame(&mut self, discard_software_pending: bool, hardware_allowed: &mut bool) -> Result<()> {
        match self.restart_from_key_frame(discard_software_pending) {
            Err(error) if matches!(self.encoder, Encoder::Hardware(_)) => {
                *hardware_allowed = false;
                self.use_software(&error)
            }
            result => result,
        }
    }
}

fn request_stream_key_frame(stream: &mut Option<Stream>, discard_software_pending: bool, hardware_allowed: &mut bool) -> Result<()> {
    let result = stream.as_mut().ok_or_else(stopped)?.request_key_frame(discard_software_pending, hardware_allowed);
    if result.is_err() {
        *stream = None;
    }
    result
}

/// The stream for these settings, at the largest of the standard sizes the encoder accepts.
fn open_stream(
    screen: &ScreenCapture,
    settings: StreamSettings,
    codec: VideoCodec,
    sink: FrameSink,
    hardware_allowed: bool,
    main10_requested: bool,
) -> Result<(Stream, VideoStreamState)> {
    let source = (screen.width(), screen.height());
    let settings = settings.high_refresh_compatible();
    let (width, height) = settings.dimensions(source.0 as u32, source.1 as u32);
    if matches!(codec, VideoCodec::Hevc | VideoCodec::Av1)
        && let Some(device) = screen.gpu_device().filter(|_| hardware_allowed)
    {
        if codec == VideoCodec::Hevc && main10_requested && !screen.scrgb.is_empty() {
            match HardwareVideo::new(device, width, height, settings, codec, true) {
                Ok(hardware) => return Ok(build_stream(source, (width, height), settings, Encoder::Hardware(Box::new(hardware)), sink, true)),
                Err(error) => log::info!("HEVC Main10 PQ at {width}x{height} was unavailable; trying HEVC Main: {error}"),
            }
        }
        match HardwareVideo::new(device, width, height, settings, codec, false) {
            Ok(hardware) => return Ok(build_stream(source, (width, height), settings, Encoder::Hardware(Box::new(hardware)), sink, main10_requested)),
            Err(error) => log::info!("{codec:?} at {width}x{height} was unavailable; opening H.264: {error}"),
        }
    }
    let edges = [settings.longest_edge, 3840, 2560, 1920, 1280];
    let mut failure = None;
    for edge in edges.into_iter().enumerate().filter(|(index, edge)| *index == 0 || *edge < settings.longest_edge).map(|(_, edge)| edge) {
        let applied = StreamSettings { longest_edge: edge, ..settings };
        let (width, height) = applied.dimensions(source.0 as u32, source.1 as u32);
        match H264Encoder::new(width, height, applied) {
            Ok(encoder) => {
                let mut encoder = Encoder::Software(encoder);
                if let Some(device) = screen.gpu_device().filter(|_| hardware_allowed) {
                    match HardwareVideo::new(device, width, height, applied, VideoCodec::H264, false) {
                        Ok(hardware) => encoder = Encoder::Hardware(Box::new(hardware)),
                        Err(error) => log::info!("H.264 hardware encoding unavailable; using software: {error}"),
                    }
                }
                return Ok(build_stream(source, (width, height), applied, encoder, sink, false));
            }
            Err(error) => {
                log::warn!("H.264 encoder refused {width}x{height}: {error}");
                failure = Some(error);
            }
        }
    }
    Err(failure.unwrap_or_else(|| DeskError::platform("没有可用的 H.264 编码尺寸")))
}

fn build_stream(
    source: (usize, usize),
    (width, height): (u32, u32),
    settings: StreamSettings,
    encoder: Encoder,
    sink: FrameSink,
    main10_requested: bool,
) -> (Stream, VideoStreamState) {
    let picture = PictureConversion::new(source, (width, height), settings.frames_per_second as u32);
    let cadence = CaptureCadence::new(Instant::now(), settings.frames_per_second as u32);
    let stream = Stream { main10_requested, stats: None, picture, encoder, settings, sink, cadence, fresh: true, refused_key_frames: 0, fed: 0, flush: 0 };
    (stream, VideoStreamState { canvas_generation: None, canvas_binding: None, settings, width: i64::from(width), height: i64::from(height) })
}

#[derive(Clone, Default)]
pub(super) struct SharedCaptures(Arc<Mutex<Vec<Weak<CaptureSurface>>>>);

struct CaptureSurface {
    display: Display,
    desktop: DesktopLease,
    latest: Mutex<CaptureLatest>,
}

#[derive(Default)]
struct CaptureLatest {
    picture: Option<Arc<CapturedPixels>>,
    producer: Option<(std::thread::ThreadId, Instant, Duration)>,
}

impl SharedCaptures {
    fn attach(&self, display: &Display, desktop: &DesktopLease) -> Arc<CaptureSurface> {
        let mut surfaces = self.0.lock().unwrap();
        surfaces.retain(|surface| surface.strong_count() != 0);
        if let Some(surface) =
            surfaces.iter().filter_map(Weak::upgrade).find(|surface| surface.desktop.same_generation(desktop) && surface.display.same_surface(display))
        {
            return surface;
        }
        let surface = Arc::new(CaptureSurface { display: display.clone(), desktop: desktop.clone(), latest: Mutex::default() });
        surfaces.push(Arc::downgrade(&surface));
        surface
    }
}

struct CapturedPixels {
    bgra: Vec<u8>,
    scrgb: Vec<[f32; 3]>,
}

struct CaptureSubscription {
    surface: Arc<CaptureSurface>,
    seen: Option<Weak<CapturedPixels>>,
    cursor: EmbeddedPointer,
    pixels: Vec<u8>,
}

impl CaptureSubscription {
    fn sample(&mut self, screen: &mut ScreenCapture, waited: &mut Duration, interval: Duration) -> Result<(Option<Arc<CapturedPixels>>, bool)> {
        // An exclusive viewer keeps the native GPU path. When multiple encoders are active,
        // viewers copy the current raw picture and perform conversion outside the capture lock.
        if Arc::strong_count(&self.surface) == 1 {
            *self.surface.latest.lock().unwrap() = CaptureLatest::default();
            let shared = self.seen.take().is_some();
            return if shared { screen.refresh_local_picture(waited) } else { screen.grab_timed(0, waited) }.map(|changed| (None, changed));
        }
        screen.disable_gpu_capture()?;
        let mut latest = self.surface.latest.lock().unwrap();
        let now = Instant::now();
        let producer = std::thread::current().id();
        if latest.producer.is_none_or(|(owner, expiry, previous_interval)| owner == producer || now >= expiry || interval < previous_interval) {
            let handover = latest.producer.is_none_or(|(owner, _, _)| owner != producer);
            let sampled = screen.grab_shared_picture(handover, waited);
            let changed = match sampled {
                Ok(changed) => changed,
                Err(error) => {
                    *latest = CaptureLatest::default();
                    return Err(error);
                }
            };
            latest.producer = Some((producer, Instant::now() + (interval * 2).min(Duration::from_millis(100)), interval));
            if screen.has_frame() && (changed || handover || latest.picture.is_none()) {
                latest.picture = Some(Arc::new(CapturedPixels { bgra: screen.frame.clone(), scrgb: screen.scrgb.clone() }));
            }
        }
        let picture = latest.picture.clone();
        let identity = picture.as_ref().map(Arc::downgrade);
        let changed = identity.as_ref().is_some_and(|next| self.seen.as_ref().is_none_or(|seen| !Weak::ptr_eq(seen, next)));
        self.seen = identity;
        Ok((picture, changed))
    }
}

#[derive(Default)]
struct CanvasGeneration {
    current: Option<(Display, i64, i64, NonZeroU32)>,
}

impl CanvasGeneration {
    fn update(&mut self, display: &Display, state: &mut VideoStreamState, replaced: bool) -> Result<()> {
        let generation = match &self.current {
            None => NonZeroU32::MIN,
            Some((surface, width, height, generation)) if !replaced && surface.same_surface(display) && (*width, *height) == (state.width, state.height) => {
                *generation
            }
            Some((_, _, _, generation)) => generation.checked_add(1).ok_or_else(|| DeskError::platform("屏幕画布代次已耗尽，请重新连接"))?,
        };
        self.current = Some((display.clone(), state.width, state.height, generation));
        state.canvas_generation = Some(generation);
        Ok(())
    }
}

struct CaptureSession {
    input_display: Arc<Mutex<Option<Display>>>,
    assist: Option<Arc<AssistScope>>,
    desktop: DesktopLease,
    privacy_state: Arc<PrivacyState>,
    shared_captures: Option<SharedCaptures>,
}

fn run(commands: Receiver<Command>, preferred: Option<u32>, capture_lost: impl Fn() -> bool, session: CaptureSession) {
    let CaptureSession { input_display, assist, desktop, privacy_state, shared_captures } = session;
    let _com = Com::enter();
    let media = MediaFoundation::start();
    let mut capture: Option<ScreenCapture> = None;
    let mut stream: Option<Stream> = None;
    let mut outputs = Vec::new();
    let mut sampler: Option<CursorWorker> = None;
    let mut paused = false;
    let mut selected = None;
    let mut generation = CanvasGeneration::default();
    let mut subscription: Option<CaptureSubscription> = None;
    let mut privacy: Option<Overlay> = None;
    let mut hardware_allowed = true;
    let mut mode = display_mode_session::Session::default();
    let mut capture_revision = 0u64;
    let mut next_mode_poll = Instant::now();
    let open = |capture: &mut Option<ScreenCapture>, selected: &mut Option<u32>, cursor: Option<&CursorWorker>, paused: bool| -> Result<(usize, usize)> {
        if capture.is_none() {
            let outputs = displays::outputs()?;
            let target = displays::preferred(&outputs, selected.or(preferred));
            if selected.is_some_and(|id| id != target.info.id) {
                return Err(DeskError::platform("原共享显示器已断开，正在重新选择"));
            }
            let opened = match &assist {
                Some(scope) => scope.perform(SessionPermission::VIEW, || ScreenCapture::for_cursor_mode(target, false)).ok_or_else(stopped)??,
                None => ScreenCapture::for_cursor_mode(target, cursor.is_some())?,
            };
            if let Some(cursor) = cursor
                && !paused
            {
                cursor.set_target(CursorTarget::Active(opened.display.bounds))?;
            }
            *selected = Some(target.info.id);
            *input_display.lock().unwrap() = Some(opened.display.clone());
            *capture = Some(opened);
        }
        let capture = capture.as_ref().expect("capture was opened above");
        Ok((capture.width(), capture.height()))
    };
    loop {
        let active = stream.as_ref().filter(|_| !paused && capture.is_some());
        let now = Instant::now();
        let mut video_wait = active.map(|active| active.video_wait(now));
        if let Some(overlay) = &privacy {
            if stream.is_none() || !overlay.pump() || !capture.as_ref().is_some_and(|screen| screen.display.still_at_bounds()) {
                privacy = None;
            } else {
                let poll = Duration::from_millis(24);
                video_wait = Some(video_wait.map_or(poll, |wait| wait.min(poll)));
            }
        }
        if let Some(poll) = mode.poll_delay() {
            let remaining = next_mode_poll.saturating_duration_since(now).min(poll);
            video_wait = Some(video_wait.map_or(remaining, |wait| wait.min(remaining)));
        }
        privacy_state.set_available(active.is_some() && capture.as_ref().is_some_and(ScreenCapture::is_plain_gdi));
        let command = match video_wait {
            Some(wait) => commands.recv_timeout(wait),
            None => commands.recv().map_err(|_| RecvTimeoutError::Disconnected),
        };
        if desktop.check().is_err() {
            *input_display.lock().unwrap() = None;
            drop(capture.take());
            mode.release(false);
            return;
        }
        match command {
            Ok(Command::MatchLocalDisplay(request)) => {
                mode.toggle(request, capture_revision, || {
                    let screen = capture.as_ref().filter(|_| assist.is_none() && !paused && privacy.is_none())?;
                    let active = stream.as_ref()?;
                    displays::ModeProposal::for_capture(
                        &screen.display,
                        active.picture.size.0.max(active.picture.size.1),
                        active.settings.frames_per_second as u32,
                    )
                });
            }
            Ok(Command::Privacy(enable, reply)) => {
                capture_revision += 1;
                if !enable {
                    privacy = None;
                }
                if let Some(reply) = reply.filter(|reply| !reply.is_closed()) {
                    let result = if enable && privacy.is_none() {
                        capture.as_mut().filter(|_| !paused && stream.is_some()).ok_or_else(local_privacy::unavailable).and_then(|screen| {
                            privacy = Some(Overlay::show(screen, privacy_state.clone(), || reply.is_closed())?);
                            Ok(())
                        })
                    } else {
                        Ok(())
                    };
                    if reply.send(result).is_err() && enable {
                        privacy = None;
                    }
                }
            }
            Ok(Command::Size(reply)) => {
                let _ = reply.send(open(&mut capture, &mut selected, sampler.as_ref(), paused).map(|(width, height)| (width as u32, height as u32)));
            }
            Ok(Command::InitialSize(reply)) => {
                let _ = reply.send(open(&mut capture, &mut selected, sampler.as_ref(), paused).map(|(width, height)| (width as u32, height as u32)));
            }
            Ok(Command::Displays(reply)) => {
                let snapshot = displays::outputs().map(|outputs| {
                    let target = displays::preferred(&outputs, selected.or(preferred));
                    let selected_display_id = target.info.id;
                    if privacy.is_some()
                        && !matches!(outputs.as_slice(), [display] if capture.as_ref().is_some_and(|screen| screen.display.same_surface(display)))
                    {
                        privacy = None;
                    }
                    let needs_restart = match &capture {
                        Some(current) => !current.display.same_surface(target),
                        None => stream.is_some(),
                    };
                    HostDisplays { selected_display_id, needs_restart, displays: displays::directory(outputs, Some(selected_display_id)) }
                });
                let _ = reply.send(snapshot);
            }
            Ok(Command::SwitchDisplay(id, settings, sink, reply)) => {
                capture_revision += 1;
                let result = (|| {
                    let outputs = displays::outputs()?;
                    let opened: Result<_> = (|| {
                        let display = outputs.iter().find(|d| d.info.id == id).ok_or_else(|| DeskError::platform("所选显示器已断开"))?;
                        let replacement = if capture.as_ref().is_some_and(|s| s.display.same_surface(display)) {
                            None
                        } else {
                            Some(ScreenCapture::for_cursor_mode(display, sampler.is_some())?.ready()?)
                        };
                        let screen = replacement.as_ref().or(capture.as_ref()).expect("the target capture was opened above");
                        let codec = stream.as_ref().map_or(VideoCodec::H264, Stream::codec);
                        let main10 = stream.as_ref().is_some_and(|stream| stream.main10_requested);
                        let new_stream = open_stream(screen, settings, codec, sink, hardware_allowed, main10)?;
                        if !display.still_at_bounds() {
                            return Err(DeskError::platform("准备采集期间显示器布局已改变"));
                        }
                        Ok((replacement, new_stream, display.clone()))
                    })();
                    match opened {
                        Ok((replacement, (new_stream, mut state), display)) => {
                            generation.update(&display, &mut state, replacement.is_some())?;
                            if let Some(sampler) = &sampler {
                                let target = if paused { CursorTarget::Unavailable } else { CursorTarget::Active(display.bounds) };
                                sampler.set_target(target)?;
                            }
                            if let Some(replacement) = replacement {
                                privacy = None;
                                capture = Some(replacement);
                            }
                            selected = Some(id);
                            stream = Some(new_stream);
                            *input_display.lock().unwrap() = Some(display);
                            Ok(DisplaySwitch::Applied(state))
                        }
                        Err(error) if capture.as_ref().is_some_and(|s| s.display.still_at_bounds() && outputs.iter().any(|d| d.same_surface(&s.display))) => {
                            Ok(DisplaySwitch::Retained(error.to_string()))
                        }
                        Err(error) => Err(error),
                    }
                })();
                let _ = reply.send(result);
            }
            Ok(Command::ProbeCodec(settings, codec, main10_pq, reply)) => {
                if main10_pq && let Some(screen) = &mut capture {
                    // InitialSize only opens the source. The format of an acquired frame is authoritative.
                    let _ = screen.grab(250);
                }
                let available = media.is_ok()
                    && capture
                        .as_ref()
                        .and_then(|screen| {
                            let device = screen.gpu_device().filter(|_| !main10_pq || !screen.scrgb.is_empty())?;
                            let (width, height) = settings.dimensions(screen.width() as u32, screen.height() as u32);
                            HardwareEncoder::new(width, height, settings, device, codec, main10_pq).ok()
                        })
                        .is_some();
                let _ = reply.send(available);
            }
            Ok(Command::Configure(settings, codec, main10_pq, sink, reply)) => {
                capture_revision += 1;
                stream = None;
                let opened = match &media {
                    Ok(_) => open(&mut capture, &mut selected, sampler.as_ref(), paused).and_then(|_| {
                        let screen = capture.as_ref().expect("capture was opened above");
                        let (stream, mut state) = open_stream(screen, settings, codec, sink, hardware_allowed, main10_pq)?;
                        if assist.is_none() {
                            generation.update(&screen.display, &mut state, false)?;
                        }
                        Ok((stream, state))
                    }),
                    Err(error) => Err(DeskError::platform(error.to_string())),
                };
                let _ = reply.send(opened.map(|(opened, state)| {
                    let codec = opened.codec();
                    stream = Some(opened);
                    (state, codec)
                }));
            }
            Ok(Command::Bitrate(megabits, reply)) => {
                let result = stream.as_mut().ok_or_else(stopped).and_then(|stream| stream.set_bitrate(megabits));
                let _ = reply.send(result);
            }
            Ok(Command::Pause(pause, reply)) => {
                capture_revision += 1;
                if pause {
                    privacy = None;
                }
                let result = (|| {
                    if stream.is_some() {
                        request_stream_key_frame(&mut stream, false, &mut hardware_allowed)?;
                    }
                    if let Some(sampler) = &sampler {
                        let target = match (pause, &capture) {
                            (true, _) => CursorTarget::Paused,
                            (false, Some(screen)) => CursorTarget::Active(screen.display.bounds),
                            (false, None) => CursorTarget::Unavailable,
                        };
                        sampler.set_target(target)?;
                    }
                    paused = pause;
                    Ok(())
                })();
                let _ = reply.send(result);
            }
            Ok(Command::KeyFrame(reply)) => {
                let result = request_stream_key_frame(&mut stream, true, &mut hardware_allowed);
                let _ = reply.send(result);
            }
            Ok(Command::Cursor(output, reply)) => {
                capture_revision += 1;
                let result = (|| {
                    let screen = capture.as_mut().ok_or_else(stopped)?;
                    let target = if paused { CursorTarget::Paused } else { CursorTarget::Active(screen.display.bounds) };
                    let next_sampler = match (sampler.as_ref(), output) {
                        (Some(sampler), Some(output)) => return sampler.rebind(output, target),
                        (None, Some(output)) => Some(CursorWorker::start(output, target)?),
                        (_, None) => None,
                    };
                    if next_sampler.is_some() != sampler.is_some() {
                        privacy = None;
                        if stream.is_some() {
                            request_stream_key_frame(&mut stream, false, &mut hardware_allowed)?;
                        }
                        screen.set_cursor_mode(next_sampler.is_some())?;
                    }
                    sampler = next_sampler;
                    Ok(())
                })();
                let _ = reply.send(result);
            }
            Ok(Command::Stop) | Err(RecvTimeoutError::Disconnected) => {
                *input_display.lock().unwrap() = None;
                drop(privacy.take());
                drop(capture.take());
                mode.release(desktop.check().is_ok());
                return;
            }
            Err(RecvTimeoutError::Timeout) => {}
        }
        if mode.poll_delay().is_some_and(|poll| {
            if Instant::now() < next_mode_poll {
                return false;
            }
            next_mode_poll = Instant::now() + poll;
            true
        }) {
            mode.tick(capture_revision, capture.is_some() && stream.is_some() && !paused && privacy.is_none(), selected);
        }
        let (Some(active), Some(screen), false) = (&mut stream, &mut capture, paused) else {
            if let Some(active) = &mut stream {
                active.stats = None;
            }
            continue;
        };
        if !screen.display.still_on_surface() {
            privacy = None;
            capture = None;
            capture_revision += 1;
            subscription = None;
            *input_display.lock().unwrap() = None;
            if let Some(sampler) = &sampler {
                let _ = sampler.set_target(CursorTarget::Unavailable);
            }
            if !capture_lost() {
                stream = None;
            }
            continue;
        }
        if let Some(shared) = &shared_captures
            && subscription.as_ref().is_none_or(|sub| !sub.surface.display.same_surface(&screen.display))
        {
            subscription = Some(CaptureSubscription {
                surface: shared.attach(&screen.display, &desktop),
                seen: None,
                cursor: EmbeddedPointer::default(),
                pixels: Vec::new(),
            });
        }
        let now = Instant::now();
        active.stats.get_or_insert_with(|| VideoStats::new(now, screen.backend())).report_if_due(now, screen.backend());
        if let Encoder::Hardware(hardware) = &mut active.encoder {
            // Poll even when capture has no frame credit or the desktop has stopped changing.
            match hardware.encoder.poll(&mut outputs) {
                Ok(()) => {
                    if let Some(elapsed) = hardware.encoder.take_encode_elapsed() {
                        active.sink.record_encode_time(elapsed);
                    }
                    match active.output(&mut outputs) {
                        FrameSubmission::Closed => {
                            stream = None;
                            continue;
                        }
                        FrameSubmission::Dropped => {
                            if let Err(error) = active.request_key_frame(false, &mut hardware_allowed) {
                                log::error!("the encoder could not restart after backpressure: {error}");
                                stream = None;
                            }
                            continue;
                        }
                        FrameSubmission::Queued => {}
                    }
                }
                Err(error) => {
                    outputs.clear();
                    hardware_allowed = false;
                    if let Err(error) = active.use_software(&error) {
                        log::error!("the software encoder could not resume the stream: {error}");
                        stream = None;
                        continue;
                    }
                }
            }
        }
        if !active.can_capture() || !active.cadence.take_slot(Instant::now()) {
            continue;
        }
        let hardware = matches!(active.encoder, Encoder::Hardware(_));
        let main10_pq = active.main10_pq();
        let mut hdr_lost = false;
        let stats = active.stats.as_mut().expect("statistics were started above");
        let (converted, changed) = match (if subscription.as_ref().is_none_or(|sub| Arc::strong_count(&sub.surface) == 1) {
            active.picture.prepare(screen)
        } else {
            active.picture.gpu = None;
            Ok(())
        })
        .and_then(|()| {
            let start = Instant::now();
            let mut waited = Duration::ZERO;
            let captured = match &assist {
                Some(scope) => scope.perform(SessionPermission::VIEW, || screen.grab_timed(0, &mut waited)).ok_or_else(stopped)?.map(|changed| (None, changed)),
                None => match &mut subscription {
                    Some(sub) => sub.sample(screen, &mut waited, Duration::from_secs_f64(1.0 / active.settings.frames_per_second as f64)),
                    None => screen.grab_timed(0, &mut waited).map(|changed| (None, changed)),
                },
            };
            stats.captured(screen.backend(), start.elapsed(), waited, matches!(captured, Ok((_, true))));
            stats.desktop_updates(screen.accumulated_frames());
            let (shared, mut changed) = captured?;
            let start = Instant::now();
            if let Some(picture) = shared {
                let sub = subscription.as_mut().expect("shared picture requires a subscription");
                let size = (screen.width(), screen.height());
                let pointer = if sampler.is_none() {
                    let (pointer, moved) = sub.cursor.sample(screen.display.bounds);
                    changed |= moved;
                    pointer
                } else {
                    None
                };
                if !changed && !active.fresh {
                    return Ok((false, false));
                }
                if main10_pq && !picture.scrgb.is_empty() {
                    if pointer.is_some() {
                        sub.pixels.clone_from(&picture.bgra);
                    }
                    active.picture.convert_main10(&mut sub.pixels, &picture.scrgb, size, pointer);
                } else if main10_pq {
                    hdr_lost = true;
                    return Ok((false, false));
                } else if let Some(pointer) = pointer {
                    sub.pixels.clone_from(&picture.bgra);
                    active.picture.convert_pixels(&mut sub.pixels, size, Some(pointer));
                } else {
                    active.picture.gpu_picture = false;
                    active.picture.cpu.convert(&picture.bgra, size.0 * 4, &mut active.picture.nv12);
                }
            } else {
                if !screen.has_frame() || !(changed || active.fresh) {
                    return Ok((false, false));
                }
                if main10_pq && !screen.scrgb.is_empty() {
                    let size = (screen.width(), screen.height());
                    let pointer = screen.pointer();
                    active.picture.convert_main10(&mut screen.frame, &screen.scrgb, size, pointer.as_ref());
                } else if main10_pq {
                    hdr_lost = true;
                    return Ok((false, false));
                } else {
                    active.picture.convert(screen, hardware)?;
                }
            }
            stats.convert.record(start.elapsed());
            Ok((true, changed))
        }) {
            Ok(picture) => picture,
            Err(error) => {
                // The desktop was switched (lock screen, elevation prompt) or the display mode changed.
                log::warn!("screen capture was interrupted: {error}");
                privacy = None;
                capture = None;
                capture_revision += 1;
                subscription = None;
                *input_display.lock().unwrap() = None;
                if let Some(sampler) = &sampler {
                    let _ = sampler.set_target(CursorTarget::Unavailable);
                }
                // Keep the sink alive while the session reconciles the current display topology.
                if !capture_lost() {
                    stream = None;
                }
                continue;
            }
        };
        if hdr_lost {
            if let Err(error) = active.use_software(&DeskError::platform("桌面采集回退为 SDR")) {
                log::error!("the software encoder could not resume the stream: {error}");
                stream = None;
            }
            continue;
        }
        let stats = active.stats.as_mut().expect("statistics were started above");
        // Desktop duplication can time out before delivering the very first surface.
        if !converted && active.flush == 0 {
            continue;
        }
        let start = Instant::now();
        if let Encoder::Hardware(hardware) = &mut active.encoder {
            match hardware.submit(&active.picture) {
                Ok(true) => {
                    stats.encoded(start.elapsed(), !changed, active.picture.gpu_picture);
                    active.fed += 1;
                }
                Ok(false) => {}
                Err(error) => {
                    hardware_allowed = false;
                    if let Err(error) = active.use_software(&error) {
                        log::error!("the software encoder could not resume the stream: {error}");
                        stream = None;
                    }
                }
            }
            continue;
        }
        let Encoder::Software(software) = &mut active.encoder else { unreachable!() };
        let encoded = software.encode(&active.picture.nv12, &mut outputs);
        let elapsed = start.elapsed();
        stats.encoded(elapsed, !changed, false);
        if encoded.is_ok() {
            active.sink.record_encode_time(elapsed);
        }
        if let Err(error) = encoded {
            log::error!("encoding failed, ending the stream: {error}");
            stream = None;
            continue;
        }
        active.fed += 1;
        // A one-in-one-out encoder holds nothing and needs no repeats. One that delays its output would
        // keep the newest picture, and the pointer in it, until the screen changes again.
        active.flush = if converted { software.pending() } else { active.flush - 1 };
        let produced = !outputs.is_empty();
        match active.output(&mut outputs) {
            FrameSubmission::Dropped => {
                if let Err(error) = active.request_key_frame(false, &mut hardware_allowed) {
                    log::error!("the encoder could not restart after backpressure: {error}");
                    stream = None;
                }
            }
            FrameSubmission::Closed => stream = None,
            FrameSubmission::Queued => {
                if produced
                    && active.refused_key_frames >= 3
                    && let Encoder::Software(software) = &mut active.encoder
                    && let Err(error) = software.restart()
                {
                    log::error!("the encoder could not be restarted for a keyframe, ending the stream: {error}");
                    stream = None;
                }
            }
        }
    }
}

/// What a host session needs from this PC. Dropping it ends the capture thread.
type AnnotationUpdate = Option<(windows::Win32::Foundation::RECT, Vec<quietdesk_core::collaboration::Point>)>;
type EffectsDialog = Box<dyn Fn(SessionEffectsState, super::app::MappingConsent, oneshot::Sender<bool>) + Send + Sync>;

#[derive(Clone)]
pub(super) struct DisplayModeControl(Sender<Command>);

impl DisplayModeControl {
    pub fn request(&self, request: display_mode_session::Request) {
        let _ = self.0.send(Command::MatchLocalDisplay(request));
    }
}

pub struct WindowsHost {
    commands: Sender<Command>,
    buttons: inject::MouseButtons,
    pointer_spans_desktop: bool,
    gestures: GestureHost,
    input_display: Arc<Mutex<Option<Display>>>,
    input_suspended: Arc<Mutex<bool>>,
    desktop: DesktopLease,
    session_tool_identity: Option<(String, String)>,
    effects_dialog: Option<EffectsDialog>,
    fine_input: super::gesture_host::FineInput,
    annotation: Option<Box<dyn Fn(AnnotationUpdate) + Send + Sync>>,
    local_mute: Option<super::local_mute::Lease>,
    privacy: Arc<PrivacyState>,
}

impl WindowsHost {
    pub(super) fn display_mode_control(&self) -> DisplayModeControl {
        DisplayModeControl(self.commands.clone())
    }

    pub fn bind_annotation(&mut self, update: impl Fn(AnnotationUpdate) + Send + Sync + 'static) {
        self.annotation = Some(Box::new(update));
    }

    fn input_bounds(&self) -> Option<windows::Win32::Foundation::RECT> {
        self.input_display.lock().unwrap().as_ref().filter(|d| d.still_on_surface()).map(|d| d.bounds)
    }

    pub fn start(preferred: Option<u32>) -> Self {
        Self::start_notifying(preferred, DesktopLease::acquire(), || false)
    }

    pub(super) fn start_notifying(preferred: Option<u32>, desktop: DesktopLease, capture_lost: impl Fn() -> bool + Send + 'static) -> Self {
        Self::start_capture(preferred, desktop, capture_lost, None, None)
    }

    #[cfg(feature = "portable-assistance")]
    pub(super) fn start_assistance(scope: Arc<AssistScope>, desktop: DesktopLease) -> Self {
        Self::start_capture(None, desktop, || false, Some(scope), None)
    }

    pub(super) fn start_shared(
        preferred: Option<u32>,
        desktop: DesktopLease,
        shared: SharedCaptures,
        capture_lost: impl Fn() -> bool + Send + 'static,
    ) -> Self {
        Self::start_capture(preferred, desktop, capture_lost, None, Some(shared))
    }

    fn start_capture(
        preferred: Option<u32>,
        desktop: DesktopLease,
        capture_lost: impl Fn() -> bool + Send + 'static,
        assist: Option<Arc<AssistScope>>,
        shared: Option<SharedCaptures>,
    ) -> Self {
        let (commands, queue) = channel();
        let input_display = Arc::new(Mutex::new(None));
        let privacy = Arc::new(PrivacyState::default());
        let session =
            CaptureSession { input_display: input_display.clone(), assist, desktop: desktop.clone(), privacy_state: privacy.clone(), shared_captures: shared };
        std::thread::Builder::new().name("capture".to_string()).spawn(move || run(queue, preferred, capture_lost, session)).expect("the capture thread starts");
        Self {
            commands,
            buttons: inject::MouseButtons::default(),
            pointer_spans_desktop: false,
            gestures: GestureHost::new(),
            input_display,
            input_suspended: Arc::default(),
            desktop,
            session_tool_identity: None,
            effects_dialog: None,
            annotation: None,
            fine_input: Default::default(),
            local_mute: None,
            privacy,
        }
    }

    pub(super) fn bind_session_tools(&mut self, actor: String, target: String) {
        self.session_tool_identity = Some((actor, target));
    }

    pub(super) fn bind_effects_dialog(
        &mut self,
        dialog: impl Fn(SessionEffectsState, super::app::MappingConsent, oneshot::Sender<bool>) + Send + Sync + 'static,
    ) {
        self.effects_dialog = Some(Box::new(dialog));
    }

    async fn set_privacy(&self, enable: bool) -> Result<()> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::Privacy(enable, Some(reply))).map_err(|_| stopped())?;
        tokio::time::timeout(Duration::from_secs(2), answer).await.map_err(|_| DeskError::platform("本机隐私屏验证超时"))?.map_err(|_| stopped())?
    }

    pub(super) fn suspend_input_while(&mut self, suspended: Arc<Mutex<bool>>) {
        self.input_suspended = suspended;
    }
}

fn stopped() -> DeskError {
    DeskError::platform("屏幕采集线程已停止")
}

async fn display_topology(commands: &Sender<Command>) -> Result<HostDisplays> {
    let (reply, answer) = oneshot::channel();
    commands.send(Command::Displays(reply)).map_err(|_| stopped())?;
    tokio::time::timeout(Duration::from_secs(10), answer).await.map_err(|_| stopped())?.map_err(|_| stopped())?
}

impl HostPlatform for WindowsHost {
    fn start_voice_capture(&mut self, epoch: NonZeroU32) -> Result<quietdesk_core::audio_session::AudioCapture> {
        super::audio::start_microphone(epoch)
    }

    fn start_voice_playback(&mut self, epoch: NonZeroU32) -> Result<quietdesk_core::audio_session::AudioPlayback> {
        super::audio::start_playback(epoch, false)
    }

    fn contacts(&mut self, surface: quietdesk_core::collaboration::Surface, points: &[quietdesk_core::collaboration::Point]) {
        let bounds = self.input_bounds();
        let can_inject = self.desktop.check().is_ok() && !*self.input_suspended.lock().unwrap();
        self.fine_input.apply(surface, points, bounds.filter(|_| can_inject));
    }

    fn annotation(&mut self, points: Option<&[quietdesk_core::collaboration::Point]>) {
        if let Some(update) = &self.annotation {
            update(points.and_then(|points| self.input_bounds().map(|bounds| (bounds, points.to_vec()))));
        }
    }

    fn desktop_status(&self) -> std::result::Result<(), DesktopWait> {
        self.desktop.check()
    }

    fn uses_stream_canvas(&self) -> bool {
        true
    }

    fn canvas_available(&self) -> bool {
        self.input_bounds().is_some()
    }

    fn desktop_interrupted(&self) -> impl std::future::Future<Output = DesktopWait> + Send + 'static {
        self.desktop.clone().interrupted()
    }

    fn offers_session_effects(&self) -> bool {
        self.effects_dialog.is_some()
    }

    fn session_effects(&self) -> SessionEffectsState {
        SessionEffectsState {
            muted: self.local_mute.as_ref().is_some_and(super::local_mute::Lease::active),
            privacy: self.privacy.active(),
            ..Default::default()
        }
    }

    fn request_effect_consent(&self, add: SessionEffectsState) -> Result<oneshot::Receiver<bool>> {
        if add.privacy && !self.privacy.available() {
            return Err(local_privacy::unavailable());
        }
        let dialog = self.effects_dialog.as_ref().ok_or_else(|| DeskError::platform("当前会话无本机确认窗口"))?;
        let consent = super::app::acquire_local_consent(&self.input_suspended).ok_or_else(|| DeskError::platform("本机正在确认另一项请求"))?;
        let (reply, decision) = oneshot::channel();
        dialog(add, consent, reply);
        Ok(decision)
    }

    async fn set_session_effects(&mut self, state: SessionEffectsState, approved: SessionEffectsState) -> Result<()> {
        if !state.privacy && self.privacy.active() {
            self.set_privacy(false).await?;
        }
        if !state.muted {
            self.local_mute = None;
        } else if approved.muted && !self.session_effects().muted {
            self.local_mute = None;
            self.desktop.check().map_err(|reason| DeskError::platform(reason.message()))?;
            let (lease, ready) = super::local_mute::Lease::start()?;
            tokio::time::timeout(Duration::from_secs(3), ready)
                .await
                .map_err(|_| DeskError::platform("验证本机静音超时"))?
                .map_err(|_| DeskError::platform("本机静音保护已停止"))??;
            self.local_mute = Some(lease);
        }
        if state.privacy && approved.privacy && !self.privacy.active() {
            self.set_privacy(true).await?;
        }
        Ok(())
    }

    fn clear_session_effects(&mut self) {
        self.local_mute = None;
        if self.privacy.active() {
            let _ = self.commands.send(Command::Privacy(false, None));
        }
    }

    fn session_capabilities(&self) -> &[quietdesk_core::capabilities::SessionCapability] {
        use quietdesk_core::capabilities::SessionCapability;
        if self.session_tool_identity.is_some() {
            &[
                SessionCapability::SessionPermissions,
                SessionCapability::Annotation,
                SessionCapability::PenInput,
                SessionCapability::TouchInput,
                SessionCapability::TalkToHost,
                SessionCapability::TalkToViewer,
                SessionCapability::TextChat,
                SessionCapability::SystemSummary,
                SessionCapability::QualityPreset,
                SessionCapability::SurroundSystemAudio,
                SessionCapability::PowerActionOutcome,
                SessionCapability::RecordingConsent,
            ]
        } else {
            &[SessionCapability::QualityPreset, SessionCapability::SurroundSystemAudio]
        }
    }

    fn session_tool_binding(&self) -> Option<(String, String)> {
        self.session_tool_identity.clone()
    }

    fn system_summary(&mut self) -> quietdesk_core::session_system_summary::SessionSummaryOutcome {
        super::session_tools::system_summary()
    }
    fn supports_audio_capture(&self) -> bool {
        true
    }
    fn start_system_audio_capture(
        &mut self,
        epoch: std::num::NonZeroU32,
        redundant: bool,
        paused: bool,
        offered: quietdesk_core::audio::AudioLayout,
    ) -> Result<quietdesk_core::audio_session::AudioCapture> {
        super::audio::start_capture(epoch, redundant, paused, offered)
    }
    fn open_clipboard(&mut self, enabled: bool) -> Option<quietdesk_core::clipboard_session::SessionClipboard> {
        super::app::open_clipboard(quietdesk_core::clipboard::Role::Host, enabled)
    }

    fn supports_trackpad_gestures(&self) -> bool {
        self.gestures.available()
    }

    fn gesture_check_at(&self) -> Option<tokio::time::Instant> {
        self.gestures.check_at().into_iter().chain(self.fine_input.check_at()).min()
    }

    fn check_gestures(&mut self) {
        if self.desktop.check().is_err() {
            return;
        }
        if *self.input_suspended.lock().unwrap() {
            self.gestures.cancel();
            self.fine_input.clear();
            return;
        }
        let bounds = self.input_bounds();
        self.gestures.check(bounds);
        self.fine_input.check(bounds);
    }

    fn supports_relative_mouse(&self) -> bool {
        true
    }

    fn supports_input_only(&self) -> bool {
        true
    }

    fn set_pointer_spans_desktop(&mut self, spans: bool) {
        self.pointer_spans_desktop = spans;
    }

    fn supports_display_windows(&self) -> bool {
        true
    }

    fn host_platform(&self) -> Option<&'static str> {
        Some("windows")
    }

    fn supports_desktop_actions(&self) -> bool {
        true
    }

    fn supports_show_desktop(&self) -> bool {
        true
    }

    fn supports_system_action(&self, action: RemoteDesktopAction) -> bool {
        matches!(action, RemoteDesktopAction::LockScreen | RemoteDesktopAction::RestartSystem | RemoteDesktopAction::ShutDownSystem)
    }

    fn desktop_action(&mut self, action: RemoteDesktopAction) -> Result<()> {
        self.desktop.check().map_err(|reason| DeskError::platform(reason.message()))?;
        if *self.input_suspended.lock().unwrap() {
            return Err(DeskError::invalid("本机正在确认现场操作"));
        }
        inject::desktop_action(action)
    }

    fn supports_type_text(&self) -> bool {
        true
    }

    fn type_text(&mut self, text: &str, submit_return: bool) -> Result<usize> {
        self.desktop.check().map_err(|reason| DeskError::platform(reason.message()))?;
        if *self.input_suspended.lock().unwrap() {
            return Err(DeskError::invalid("本机正在确认现场操作"));
        }
        inject::type_text(text, submit_return)
    }

    fn supports_input_actions(&self) -> bool {
        inject::supports_input_actions()
    }

    fn input_action(&mut self, action: InputAction) -> impl Future<Output = Result<InputActionOutcome>> + Send + 'static {
        let display = self.input_display.clone();
        let suspended = self.input_suspended.clone();
        let desktop = self.desktop.clone();
        inject::input_action(action, move || {
            desktop.check().is_ok() && !*suspended.lock().unwrap() && display.lock().unwrap().as_ref().is_some_and(Display::still_on_surface)
        })
    }

    async fn displays(&mut self) -> Result<Option<HostDisplays>> {
        display_topology(&self.commands).await.map(Some)
    }

    async fn switch_display(&mut self, id: u32, settings: StreamSettings, sink: FrameSink) -> Result<DisplaySwitch> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::SwitchDisplay(id, settings, sink, reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    fn supports_independent_cursor(&self) -> bool {
        true
    }

    async fn configure_cursor(&mut self, samples: Option<watch::Sender<Option<HostCursorSample>>>) -> Result<()> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::Cursor(samples, reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    fn display_size(&mut self) -> Result<(u32, u32)> {
        let (reply, answer) = channel();
        self.commands.send(Command::Size(reply)).map_err(|_| stopped())?;
        answer.recv_timeout(Duration::from_secs(10)).map_err(|_| stopped())?
    }

    async fn initial_display_size(&mut self) -> Result<(u32, u32)> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::InitialSize(reply)).map_err(|_| stopped())?;
        tokio::time::timeout(Duration::from_secs(10), answer).await.map_err(|_| stopped())?.map_err(|_| stopped())?
    }

    async fn configure(&mut self, settings: StreamSettings, frames: FrameSink) -> Result<VideoStreamState> {
        self.configure_codec(settings, VideoCodec::H264, frames).await.map(|(state, _)| state)
    }

    async fn probe_hevc(&mut self, settings: StreamSettings) -> bool {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::ProbeCodec(settings, VideoCodec::Hevc, false, reply)).is_ok() && answer.await.unwrap_or(false)
    }

    async fn probe_av1(&mut self, settings: StreamSettings) -> bool {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::ProbeCodec(settings, VideoCodec::Av1, false, reply)).is_ok() && answer.await.unwrap_or(false)
    }

    async fn probe_main10_pq(&mut self, settings: StreamSettings) -> bool {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::ProbeCodec(settings, VideoCodec::Hevc, true, reply)).is_ok() && answer.await.unwrap_or(false)
    }

    async fn configure_codec(&mut self, settings: StreamSettings, codec: VideoCodec, frames: FrameSink) -> Result<(VideoStreamState, VideoCodec)> {
        self.configure_color(settings, codec, false, frames).await
    }

    async fn configure_color(
        &mut self,
        settings: StreamSettings,
        codec: VideoCodec,
        main10_pq: bool,
        frames: FrameSink,
    ) -> Result<(VideoStreamState, VideoCodec)> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::Configure(settings, codec, main10_pq, frames, reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    fn supports_adaptive_video(&self) -> bool {
        true
    }

    async fn set_bitrate(&mut self, megabits: i64) -> Result<()> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::Bitrate(megabits, reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    async fn set_paused(&mut self, paused: bool) -> Result<()> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::Pause(paused, reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    async fn request_key_frame(&mut self) -> Result<()> {
        let (reply, answer) = oneshot::channel();
        self.commands.send(Command::KeyFrame(reply)).map_err(|_| stopped())?;
        answer.await.map_err(|_| stopped())?
    }

    fn inject(&mut self, operations: &[InjectOp]) -> bool {
        if self.desktop.check().is_err() {
            return false;
        }
        if *self.input_suspended.lock().unwrap() {
            self.gestures.cancel();
            self.buttons.release_all();
            return false;
        }
        let bounds = self.input_bounds().map(|shared| if self.pointer_spans_desktop { inject::virtual_desktop() } else { shared });
        inject::inject(operations, bounds, &mut self.buttons, &mut self.gestures)
    }

    fn release_input(&mut self, operations: &[InjectOp]) {
        if self.desktop.check().is_ok() {
            inject::inject(operations, self.input_bounds(), &mut self.buttons, &mut self.gestures);
        } else {
            self.gestures.discard();
            let operations = operations.to_vec();
            let mut buttons = std::mem::take(&mut self.buttons);
            self.desktop.release_after_return(move || {
                inject::release_keys(&operations);
                buttons.release_all();
            });
        }
    }

    fn clipboard_text(&mut self) -> Option<String> {
        clipboard::text()
    }

    fn set_clipboard_text(&mut self, text: &str) -> Result<()> {
        clipboard::set_text(text)
    }

    fn stop(&mut self) {
        let _ = self.commands.send(Command::Stop);
        if self.desktop.check().is_ok() {
            self.gestures.cancel();
            self.buttons.release_all();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn slow_display_enumeration_yields_the_network_thread_and_preserves_worker_errors() {
        let (commands, capture) = channel();
        let query = display_topology(&commands);
        tokio::pin!(query);
        tokio::select! {
            biased;
            _ = &mut query => panic!("the capture worker has not replied"),
            () = tokio::task::yield_now() => {}
        }
        let Ok(Command::Displays(reply)) = capture.try_recv() else { panic!("missing topology request") };
        reply.send(Err(DeskError::platform("synthetic display failure"))).unwrap();
        assert!(query.await.unwrap_err().to_string().contains("synthetic display failure"));
    }
}
