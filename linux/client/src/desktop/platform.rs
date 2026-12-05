use super::{Shared, native::*, playback};
use crate::session_microphone::{self, Microphone};
use quietdesk_core::audio_session::AudioPlayback;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::media::{DecodeReceipt, MediaStreamId};
use quietdesk_core::messages::{StreamSettings, VideoCodec};
use quietdesk_core::reliability::ViewerControl;
use quietdesk_core::video::VideoPacket;
use quietdesk_core::viewer::{
    DecoderCapability, ViewerCommand, ViewerEvent, ViewerPlatform, ViewerVideoCapabilities,
};
use std::ffi::{CString, c_void};
use std::num::NonZeroU32;
use std::ptr::{self, NonNull};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use tokio::sync::{mpsc, watch};

pub struct Frame {
    pub pixels: Vec<u8>,
    pub width: i32,
    pub height: i32,
    pub stride: i32,
    pub decoder: &'static str,
}

struct Decoder {
    handle: NonNull<c_void>,
    codec: VideoCodec,
}

impl Decoder {
    fn open(codec: VideoCodec, hardware: bool) -> Result<Self> {
        let handle = unsafe {
            qd_decoder_new(
                i32::from(codec == VideoCodec::Hevc),
                i32::from(hardware),
                StreamSettings::NATIVE_LONGEST_EDGE as i32,
                StreamSettings::MAXIMUM_PIXELS as i64,
            )
        };
        let handle = NonNull::new(handle)
            .ok_or_else(|| DeskError::platform("Unable to initialize video decoding"))?;
        Ok(Self { handle, codec })
    }

    fn device(&self) -> bool {
        unsafe { qd_decoder_using_device(self.handle.as_ptr()) != 0 }
    }

    fn decode(
        &mut self,
        bytes: &[u8],
        sequence: u32,
        mut output: impl FnMut(u32, Frame),
    ) -> Result<()> {
        let handle = self.handle.as_ptr();
        let length =
            i32::try_from(bytes.len()).map_err(|_| DeskError::invalid("Video packet too large"))?;
        let status =
            unsafe { qd_decoder_send(handle, bytes.as_ptr(), length, i64::from(sequence)) };
        if status < 0 {
            return Err(DeskError::platform(format!(
                "Decoder rejected the frame ({status})"
            )));
        }
        loop {
            let mut picture = Picture {
                pixels: ptr::null(),
                width: 0,
                height: 0,
                stride: 0,
                hardware: 0,
                sequence: 0,
            };
            let status = unsafe { qd_decoder_receive(handle, &mut picture) };
            match status {
                0 => return Ok(()),
                1 => {
                    // The adapter guarantees a valid RGBA plane until the next decoder call.
                    let size = picture.stride as usize * picture.height as usize;
                    let pixels =
                        unsafe { std::slice::from_raw_parts(picture.pixels, size) }.to_vec();
                    let decoder = match (self.codec, picture.hardware != 0) {
                        (VideoCodec::H264, true) => "H.264 · VA-API",
                        (VideoCodec::Hevc, true) => "HEVC · VA-API",
                        (VideoCodec::H264, false) => "H.264 · software",
                        (VideoCodec::Hevc, false) => "HEVC · software",
                        (VideoCodec::Av1 | VideoCodec::Unknown, _) => {
                            return Err(DeskError::invalid("Unknown video codec"));
                        }
                    };
                    output(
                        picture.sequence as u32,
                        Frame {
                            pixels,
                            width: picture.width,
                            height: picture.height,
                            stride: picture.stride,
                            decoder,
                        },
                    );
                }
                _ => {
                    return Err(DeskError::platform(format!(
                        "Decoder could not produce usable pixels ({status})"
                    )));
                }
            }
        }
    }
}

impl Drop for Decoder {
    fn drop(&mut self) {
        unsafe { qd_decoder_free(self.handle.as_ptr()) }
    }
}

pub struct Platform {
    view: Shared,
    acks: mpsc::UnboundedSender<DecodeReceipt>,
    commands: mpsc::UnboundedSender<ViewerControl>,
    audio_output: Option<watch::Receiver<Option<CString>>>,
    allow_hardware: Arc<AtomicBool>,
    decoder: Option<Decoder>,
    receiving: Option<MediaStreamId>,
    committed: Option<MediaStreamId>,
    staged: Option<Arc<Frame>>,
    hevc_failed: bool,
    pub(super) microphone: Option<Microphone>,
}

impl Platform {
    pub fn new(
        view: Shared,
        acks: mpsc::UnboundedSender<DecodeReceipt>,
        commands: mpsc::UnboundedSender<ViewerControl>,
        audio_output: Option<watch::Receiver<Option<CString>>>,
        allow_hardware: Arc<AtomicBool>,
    ) -> Self {
        Self {
            view,
            acks,
            commands,
            audio_output,
            allow_hardware,
            decoder: None,
            receiving: None,
            committed: None,
            staged: None,
            hevc_failed: false,
            microphone: None,
        }
    }

    fn decode(&mut self, packet: VideoPacket, stream: Option<MediaStreamId>) -> Result<()> {
        if self.hevc_failed && packet.codec == VideoCodec::Hevc {
            return Ok(());
        }
        let bytes = packet.annex_b()?;
        if self
            .decoder
            .as_ref()
            .is_none_or(|decoder| decoder.codec != packet.codec)
        {
            let hardware = self.allow_hardware.load(Ordering::Relaxed);
            self.decoder = Some(Decoder::open(packet.codec, hardware)?);
        }
        let make_receipt = |sequence| {
            stream.map_or(DecodeReceipt::Legacy(sequence), |id| {
                DecodeReceipt::Media(id, sequence)
            })
        };
        loop {
            let decoder = self.decoder.as_mut().expect("decoder initialized");
            let result = decoder.decode(&bytes, packet.sequence, |sequence, frame| {
                let frame = Arc::new(frame);
                if stream.is_none() || stream == self.committed {
                    self.view.lock().unwrap().frame = Some(frame);
                } else {
                    self.staged = Some(frame);
                }
                let _ = self.acks.send(make_receipt(sequence));
            });
            if result.is_ok() {
                return result;
            }
            if decoder.device() {
                self.allow_hardware.store(false, Ordering::Relaxed);
                if packet.is_key_frame() {
                    self.decoder = Some(Decoder::open(packet.codec, false)?);
                    continue;
                }
            } else if packet.codec == VideoCodec::Hevc {
                self.hevc_failed = true;
                let _ = self.acks.send(DecodeReceipt::HevcFailed);
                return Ok(());
            }
            self.decoder = None;
            self.staged = None;
            let _ = self
                .commands
                .send(ViewerCommand::DecoderFailed(make_receipt(packet.sequence)).into());
            return Ok(());
        }
    }
}

impl ViewerPlatform for Platform {
    fn session_capabilities(&self) -> &[quietdesk_core::capabilities::SessionCapability] {
        if self.microphone.is_some() {
            session_microphone::CAPABILITIES
        } else {
            &[]
        }
    }

    fn session_microphone(&mut self, peer: &quietdesk_core::peer::PeerHandle, body: Option<&[u8]>) {
        if let Some(microphone) = &mut self.microphone {
            microphone.update(peer, body);
        }
    }

    fn video_capabilities(&self) -> ViewerVideoCapabilities {
        ViewerVideoCapabilities {
            decoders: [VideoCodec::H264, VideoCodec::Hevc]
                .into_iter()
                .filter(|codec| unsafe {
                    qd_decoder_available(i32::from(*codec == VideoCodec::Hevc)) != 0
                })
                .map(|codec| DecoderCapability {
                    codec,
                    maximum_frame_rate: 30,
                    maximum_megabits: 20,
                })
                .collect(),
            main10_pq: false,
            display_refresh_hz: None,
        }
    }

    fn supports_audio_playback(&self) -> bool {
        self.audio_output.is_some()
    }

    fn start_audio_playback(&mut self, epoch: NonZeroU32, paused: bool) -> Result<AudioPlayback> {
        let output = self
            .audio_output
            .clone()
            .ok_or_else(|| DeskError::platform("System audio is unavailable"))?;
        Ok(playback::start(epoch, paused, output))
    }

    fn video(&mut self, packet: VideoPacket) -> Result<()> {
        self.decode(packet, None)
    }

    fn media_receiving(&mut self, stream: Option<MediaStreamId>) {
        if self.receiving != stream {
            self.receiving = stream;
            self.decoder = None;
            self.staged = None;
        }
    }

    fn media_video(
        &mut self,
        packet: VideoPacket,
        stream: MediaStreamId,
        _first_in_stream: bool,
    ) -> Result<()> {
        self.decode(packet, Some(stream))
    }

    fn media_committed(&mut self, stream: MediaStreamId) -> Result<()> {
        self.committed = Some(stream);
        self.view.lock().unwrap().frame = self.staged.take();
        Ok(())
    }

    fn event(&mut self, event: ViewerEvent) {
        let mut view = self.view.lock().unwrap();
        match event {
            ViewerEvent::Connected {
                name,
                can_control,
                clipboard_sync,
                remote_audio,
                ..
            } => {
                view.connected = true;
                view.host = name;
                view.can_control = can_control;
                view.clipboard_sync = clipboard_sync;
                view.remote_audio = remote_audio;
                view.status.clear();
            }
            ViewerEvent::Control(can_control) => view.can_control = can_control,
            ViewerEvent::ClipboardText(text) => {
                view.clipboard = Some(text);
                view.status = "Remote text received · approve with Ctrl+Alt+Shift+5".into();
            }
            ViewerEvent::ClipboardStatus(status) => view.status = status,
            ViewerEvent::Audio {
                enabled,
                pending,
                error,
            } => {
                view.audio_enabled = enabled;
                view.audio_pending = pending;
                view.status = error.unwrap_or_default();
            }
            _ => {}
        }
    }
}
