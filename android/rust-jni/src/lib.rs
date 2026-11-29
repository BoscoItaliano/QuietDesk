//! Cross-platform C ABI and Android JNI bridge over `quietdesk-core`.
//!
//! Exposes both standard `extern "C"` functions (used by `AppChecks/MobileInteropChecks.swift` on macOS)
//! and `Java_local_quietdesk_mobile_core_NativeBridge_*` JNI symbols (used by the Android app).

#![allow(clippy::missing_safety_doc)]

pub mod jni_ffi;

use jni_ffi::{
    JNIEnv, jboolean, jbyteArray, jclass, jint, jlong, jstring, make_jbyte_array, make_jstring,
    read_jbyte_array, read_jstring,
};
use quietdesk_core::invitation::ConnectionInvitation;
use quietdesk_core::media::{DecodeReceipt, MediaStreamId};
use quietdesk_core::messages::{
    DeviceIdentity, RemoteInput, StreamSettings, VideoCodec, device_display_name,
};
use quietdesk_core::pairing::PairingKey;
use quietdesk_core::peer::{self, PeerConfig};
use quietdesk_core::qr::QrMatrix;
use quietdesk_core::qr_decode;
use quietdesk_core::reliability::{self, RetryStatus, ViewerControl};
use quietdesk_core::tls;
use quietdesk_core::video::VideoPacket;
use quietdesk_core::viewer::{ViewerCommand, ViewerEvent, ViewerPlatform, read_initial_hello};
use serde::Deserialize;
use serde_json::{Value, json};
use std::collections::{HashMap, VecDeque};
use std::ffi::{CString, c_char};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, LazyLock, Mutex};
use tokio::runtime::Runtime;
use tokio::sync::mpsc;
use uuid::Uuid;

static RUNTIME: LazyLock<Runtime> = LazyLock::new(|| {
    tokio::runtime::Builder::new_multi_thread()
        .worker_threads(2)
        .enable_all()
        .thread_name("quietdesk-mobile")
        .build()
        .expect("mobile tokio runtime initializes")
});

static NEXT_HANDLE: AtomicU64 = AtomicU64::new(1);
static VIEWERS: LazyLock<Mutex<HashMap<u64, Arc<ViewerBridgeSession>>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));

#[repr(C)]
#[derive(Clone, Copy, Debug, Default)]
pub struct QdVideoFrameMeta {
    pub sequence: u32,
    pub codec: u32, // 0 = H.264, 1 = HEVC
    pub is_keyframe: u32,
    pub is_media_frame: u32,
}

struct QueuedFrame {
    meta: QdVideoFrameMeta,
    annex_b: Vec<u8>,
    receipt: DecodeReceipt,
}

struct ViewerSharedState {
    events: VecDeque<Value>,
    frames: VecDeque<QueuedFrame>,
    pending_receipts: VecDeque<(u32, DecodeReceipt)>,
    ack_sender: Option<mpsc::UnboundedSender<DecodeReceipt>>,
}

struct ViewerBridgeSession {
    command_tx: mpsc::UnboundedSender<reliability::ViewerControl>,
    shared: Mutex<ViewerSharedState>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct StartViewerConfig {
    host: String,
    port: u16,
    code: String,
    #[serde(default = "default_edge")]
    longest_edge: i64,
    #[serde(default = "default_fps")]
    frames_per_second: i64,
    #[serde(default = "default_mbps")]
    megabits: i64,
    #[serde(default = "default_true")]
    auto_reconnect: bool,
    #[serde(default = "default_true")]
    allow_udp: bool,
    device_id: Option<String>,
    device_name: Option<String>,
}

fn default_edge() -> i64 {
    1920
}
fn default_fps() -> i64 {
    60
}
fn default_mbps() -> i64 {
    12
}
fn default_true() -> bool {
    true
}

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "camelCase")]
enum BridgeCommand {
    Disconnect,
    Idle {
        idle: bool,
    },
    RetryNow,
    AutoReconnect {
        enabled: bool,
    },
    Pause {
        paused: bool,
    },
    ReleaseInput,
    Quality {
        longest_edge: i64,
        frames_per_second: i64,
        megabits: i64,
    },
    SelectDisplay {
        display_id: u32,
    },
    RemoteAudio {
        enabled: bool,
    },
    SendClipboard {
        text: String,
    },
    RequestClipboard,
    Input {
        input: RemoteInput,
    },
}

struct BridgeViewerPlatform {
    shared: Arc<ViewerBridgeSession>,
    identity: Option<DeviceIdentity>,
}

impl ViewerPlatform for BridgeViewerPlatform {
    fn local_identity(&self) -> Option<&DeviceIdentity> {
        self.identity.as_ref()
    }

    fn video(&mut self, packet: VideoPacket) -> quietdesk_core::error::Result<()> {
        let annex_b = packet.annex_b()?;
        let sequence = packet.sequence;
        let meta = QdVideoFrameMeta {
            sequence,
            codec: u32::from(packet.codec == VideoCodec::Hevc),
            is_keyframe: u32::from(packet.is_key_frame()),
            is_media_frame: 0,
        };
        let mut guard = self.shared.shared.lock().unwrap();
        guard.frames.push_back(QueuedFrame {
            meta,
            annex_b,
            receipt: DecodeReceipt::Legacy(sequence),
        });
        Ok(())
    }

    fn media_receiving(&mut self, _stream: Option<MediaStreamId>) {
        let mut guard = self.shared.shared.lock().unwrap();
        guard.frames.retain(|f| f.meta.is_media_frame == 0);
        guard
            .pending_receipts
            .retain(|(_, r)| matches!(r, DecodeReceipt::Legacy(_)));
    }

    fn media_video(
        &mut self,
        packet: VideoPacket,
        stream: MediaStreamId,
        _first_in_stream: bool,
    ) -> quietdesk_core::error::Result<()> {
        let annex_b = packet.annex_b()?;
        let sequence = packet.sequence;
        let meta = QdVideoFrameMeta {
            sequence,
            codec: u32::from(packet.codec == VideoCodec::Hevc),
            is_keyframe: u32::from(packet.is_key_frame()),
            is_media_frame: 1,
        };
        let mut guard = self.shared.shared.lock().unwrap();
        guard.frames.push_back(QueuedFrame {
            meta,
            annex_b,
            receipt: DecodeReceipt::Media(stream, sequence),
        });
        Ok(())
    }

    fn event(&mut self, event: ViewerEvent) {
        let serialized = match event {
            ViewerEvent::Connected {
                name,
                device_id,
                can_control,
                stream,
                live_settings,
                session_pause,
                input_actions,
                relative_mouse,
                trackpad_gestures,
                clipboard_sync,
                remote_audio,
            } => json!({
                "event": "connected",
                "name": name,
                "deviceId": device_id.map(|id| id.to_string()),
                "canControl": can_control,
                "width": stream.width,
                "height": stream.height,
                "longestEdge": stream.settings.longest_edge,
                "framesPerSecond": stream.settings.frames_per_second,
                "megabits": stream.settings.megabits,
                "liveSettings": live_settings,
                "sessionPause": session_pause,
                "inputActions": input_actions,
                "relativeMouse": relative_mouse,
                "trackpadGestures": trackpad_gestures,
                "clipboardSync": clipboard_sync,
                "remoteAudio": remote_audio,
            }),
            ViewerEvent::Stream { stream, error } => json!({
                "event": "stream",
                "width": stream.width,
                "height": stream.height,
                "longestEdge": stream.settings.longest_edge,
                "framesPerSecond": stream.settings.frames_per_second,
                "megabits": stream.settings.megabits,
                "error": error,
            }),
            ViewerEvent::MediaCommitted(stream) => json!({
                "event": "mediaCommitted",
                "sessionId": stream.session_id.to_string(),
                "transportEpoch": stream.transport_epoch,
                "codecEpoch": stream.codec_epoch,
            }),
            ViewerEvent::Control(can_control) => json!({
                "event": "control",
                "canControl": can_control,
            }),
            ViewerEvent::Displays {
                displays,
                selected,
                pending,
                error,
                revision,
            } => json!({
                "event": "displays",
                "selected": selected,
                "pending": pending,
                "error": error,
                "revision": revision,
                "displays": displays.into_iter().map(|d| json!({
                    "id": d.id,
                    "name": d.name,
                    "width": d.width,
                    "height": d.height,
                    "isMain": d.is_main,
                })).collect::<Vec<_>>(),
            }),
            ViewerEvent::Paused { paused, error } => json!({
                "event": "paused",
                "paused": paused,
                "error": error,
            }),
            ViewerEvent::RoundTrip(ms) => json!({
                "event": "rtt",
                "milliseconds": ms,
            }),
            ViewerEvent::ClipboardText(text) => json!({
                "event": "clipboardText",
                "text": text,
            }),
            ViewerEvent::ClipboardStatus(status) => json!({
                "event": "clipboardStatus",
                "status": status,
            }),
            ViewerEvent::Audio {
                enabled,
                pending,
                error,
            } => json!({
                "event": "audio",
                "enabled": enabled,
                "pending": pending,
                "error": error,
            }),
            ViewerEvent::Cursor(cursor) => {
                let pos = cursor.position.as_ref();
                json!({
                    "event": "cursor",
                    "enabled": cursor.enabled,
                    "inDisplay": pos.map(|p| p.inside_display).unwrap_or(false),
                    "x": pos.map(|p| p.x).unwrap_or(0.5),
                    "y": pos.map(|p| p.y).unwrap_or(0.5),
                })
            }
            ViewerEvent::InputStatus(feedback) => json!({
                "event": "inputStatus",
                "message": feedback.message,
                "capsLocked": feedback.caps_locked,
            }),
            ViewerEvent::InputActionTimeout => json!({
                "event": "inputActionTimeout",
            }),
        };
        let mut guard = self.shared.shared.lock().unwrap();
        if guard.events.len() >= 512 {
            guard.events.pop_front();
        }
        guard.events.push_back(serialized);
    }
}

fn into_c_string(value: String) -> *mut c_char {
    CString::new(
        value
            .into_bytes()
            .into_iter()
            .filter(|&b| b != 0)
            .collect::<Vec<_>>(),
    )
    .map(CString::into_raw)
    .unwrap_or(std::ptr::null_mut())
}

fn slice_str<'a>(ptr: *const u8, len: usize) -> Option<&'a str> {
    if ptr.is_null() {
        return None;
    }
    let bytes = unsafe { std::slice::from_raw_parts(ptr, len) };
    std::str::from_utf8(bytes).ok()
}

fn parse_invitation_json(text: &str) -> String {
    match ConnectionInvitation::parse(text) {
        Some(inv) => json!({
            "ok": true,
            "address": inv.address,
            "port": inv.port,
            "code": inv.code,
            "text": inv.text(),
        })
        .to_string(),
        None => json!({ "ok": false }).to_string(),
    }
}

fn decode_qr_luminance_json(
    y_plane: &[u8],
    width: usize,
    height: usize,
    row_stride: usize,
) -> String {
    match qr_decode::decode_luminance(y_plane, width, height, row_stride) {
        Some(text) => json!({ "ok": true, "text": text }).to_string(),
        None => json!({ "ok": false }).to_string(),
    }
}

fn normalize_pairing_code_str(raw: &str) -> String {
    PairingKey::parse(raw)
        .map(|key| key.code())
        .unwrap_or_default()
}

fn encode_qr_json(text: &str) -> String {
    match QrMatrix::encode_bytes(text.as_bytes()) {
        Ok(matrix) => {
            let size = matrix.size();
            let rows: Vec<String> = (0..size)
                .map(|y| {
                    (0..size)
                        .map(|x| if matrix.get(x, y) { '1' } else { '0' })
                        .collect()
                })
                .collect();
            json!({ "ok": true, "size": size, "rows": rows }).to_string()
        }
        Err(err) => json!({ "ok": false, "error": err.to_string() }).to_string(),
    }
}

fn start_viewer_internal(config_json: &str) -> u64 {
    let Ok(cfg) = serde_json::from_str::<StartViewerConfig>(config_json) else {
        return 0;
    };
    let Ok(key) = PairingKey::parse(&cfg.code) else {
        return 0;
    };
    if cfg.host.trim().is_empty() || cfg.port == 0 {
        return 0;
    }
    let quality = StreamSettings::new(cfg.longest_edge, cfg.frames_per_second, cfg.megabits);
    let identity = cfg
        .device_id
        .as_deref()
        .and_then(|raw| Uuid::parse_str(raw).ok())
        .map(|id| DeviceIdentity {
            id,
            name: device_display_name(cfg.device_name.as_deref().unwrap_or("QuietDesk Android")),
        });

    let (command_tx, command_rx) = mpsc::unbounded_channel();
    let bridge = Arc::new(ViewerBridgeSession {
        command_tx,
        shared: Mutex::new(ViewerSharedState {
            events: VecDeque::new(),
            frames: VecDeque::new(),
            pending_receipts: VecDeque::new(),
            ack_sender: None,
        }),
    });
    let handle = NEXT_HANDLE.fetch_add(1, Ordering::Relaxed);
    VIEWERS.lock().unwrap().insert(handle, bridge.clone());

    let host = cfg.host;
    let port = cfg.port;
    let auto_reconnect = cfg.auto_reconnect;
    let allow_udp = cfg.allow_udp;
    let session_ref = bridge;

    RUNTIME.spawn(async move {
        let status_ref = session_ref.clone();
        let dial_host = host.clone();
        let dial_key = key.clone();
        let run_key = key.clone();
        let run_ref = session_ref.clone();
        let run_identity = identity.clone();

        let end = reliability::run(
            quality,
            auto_reconnect,
            command_rx,
            move |status| {
                let payload = match status {
                    RetryStatus::Waiting {
                        attempt,
                        deadline,
                        reason,
                    } => json!({
                        "event": "reconnecting",
                        "attempt": attempt,
                        "delaySeconds": deadline.saturating_duration_since(std::time::Instant::now()).as_secs_f64(),
                        "reason": reason,
                    }),
                    RetryStatus::Connecting { attempt } => json!({
                        "event": "retryConnecting",
                        "attempt": attempt,
                    }),
                    RetryStatus::Deferred { reason } => json!({
                        "event": "retryDeferred",
                        "reason": reason,
                    }),
                };
                status_ref.shared.lock().unwrap().events.push_back(payload);
            },
            move || {
                let host = dial_host.clone();
                let key = dial_key.clone();
                async move {
                    let mut stream = tls::connect(&host, port, &key).await?;
                    let hello = read_initial_hello(&mut stream).await?;
                    Ok((stream, Some(hello)))
                }
            },
            move |(stream, hello), attempt| {
                let attempt = match stream.get_ref().peer_addr() {
                    Ok(addr) => {
                        let attempt = attempt.with_auxiliary(addr, run_key.clone());
                        if allow_udp {
                            attempt.with_datagrams(addr)
                        } else {
                            attempt
                        }
                    }
                    Err(_) => attempt,
                };
                let platform_ref = run_ref.clone();
                let identity = run_identity.clone();
                async move {
                    let (peer, incoming) =
                        peer::spawn_with_initial_message(stream, PeerConfig::default(), hello);
                    let (ack_tx, ack_rx) = mpsc::unbounded_channel();
                    {
                        let mut guard = platform_ref.shared.lock().unwrap();
                        guard.frames.clear();
                        guard.pending_receipts.clear();
                        guard.ack_sender = Some(ack_tx);
                    }
                    let mut platform = BridgeViewerPlatform {
                        shared: platform_ref.clone(),
                        identity,
                    };
                    let result = attempt
                        .run(peer.clone(), incoming, &mut platform, ack_rx)
                        .await;
                    peer.finished().await;
                    result
                }
            },
        )
        .await;

        session_ref.shared.lock().unwrap().events.push_back(json!({
            "event": "ended",
            "reason": end.reason,
            "hostEnded": end.host_ended,
            "retryable": end.retryable,
            "localStop": end.local_stop,
        }));
    });

    handle
}

fn send_viewer_command_internal(handle: u64, cmd_json: &str) -> i32 {
    let Some(session) = VIEWERS.lock().unwrap().get(&handle).cloned() else {
        return -1;
    };
    let Ok(parsed) = serde_json::from_str::<BridgeCommand>(cmd_json) else {
        return -2;
    };
    let control: ViewerControl = match parsed {
        BridgeCommand::Disconnect => ViewerCommand::Disconnect.into(),
        BridgeCommand::Idle { idle } => ViewerControl::Idle(idle),
        BridgeCommand::RetryNow => ViewerControl::RetryNow,
        BridgeCommand::AutoReconnect { enabled } => ViewerControl::AutoReconnect(enabled),
        BridgeCommand::Pause { paused } => ViewerCommand::Pause(paused).into(),
        BridgeCommand::ReleaseInput => ViewerCommand::ReleaseInput.into(),
        BridgeCommand::Quality {
            longest_edge,
            frames_per_second,
            megabits,
        } => ViewerCommand::Quality(StreamSettings::new(
            longest_edge,
            frames_per_second,
            megabits,
        ))
        .into(),
        BridgeCommand::SelectDisplay { display_id } => {
            ViewerCommand::SelectDisplay(display_id).into()
        }
        BridgeCommand::RemoteAudio { enabled } => ViewerCommand::RemoteAudio(enabled).into(),
        BridgeCommand::SendClipboard { text } => ViewerCommand::SendClipboard(text).into(),
        BridgeCommand::RequestClipboard => ViewerCommand::RequestClipboard.into(),
        BridgeCommand::Input { input } => ViewerCommand::Input(input).into(),
    };
    if session.command_tx.send(control).is_ok() {
        0
    } else {
        -3
    }
}

fn poll_viewer_events_internal(handle: u64, max_events: usize) -> String {
    let Some(session) = VIEWERS.lock().unwrap().get(&handle).cloned() else {
        return "[]".to_string();
    };
    let mut guard = session.shared.lock().unwrap();
    let count = max_events.clamp(1, 128).min(guard.events.len());
    let mut batch = Vec::with_capacity(count);
    for _ in 0..count {
        if let Some(ev) = guard.events.pop_front() {
            batch.push(ev);
        }
    }
    Value::Array(batch).to_string()
}

fn pop_viewer_frame_internal(handle: u64) -> Option<(QdVideoFrameMeta, Vec<u8>)> {
    let session = VIEWERS.lock().unwrap().get(&handle).cloned()?;
    let mut guard = session.shared.lock().unwrap();
    let queued = guard.frames.pop_front()?;
    guard
        .pending_receipts
        .push_back((queued.meta.sequence, queued.receipt));
    if guard.pending_receipts.len() > 64 {
        guard.pending_receipts.pop_front();
    }
    Some((queued.meta, queued.annex_b))
}

fn confirm_viewer_decoded_internal(handle: u64, sequence: u32) -> bool {
    let Some(session) = VIEWERS.lock().unwrap().get(&handle).cloned() else {
        return false;
    };
    let mut guard = session.shared.lock().unwrap();
    let Some(pos) = guard
        .pending_receipts
        .iter()
        .position(|(seq, _)| *seq == sequence)
    else {
        return false;
    };
    let (_, receipt) = guard.pending_receipts.remove(pos).unwrap();
    if let Some(sender) = &guard.ack_sender {
        sender.send(receipt).is_ok()
    } else {
        false
    }
}

fn stop_viewer_internal(handle: u64) {
    if let Some(session) = VIEWERS.lock().unwrap().remove(&handle) {
        let _ = session.command_tx.send(ViewerCommand::Disconnect.into());
    }
}

// MARK: - C ABI (used by AppChecks/MobileInteropChecks.swift)

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_parse_invitation(ptr: *const u8, len: usize) -> *mut c_char {
    let Some(text) = slice_str(ptr, len) else {
        return into_c_string(json!({ "ok": false }).to_string());
    };
    into_c_string(parse_invitation_json(text))
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_encode_qr(ptr: *const u8, len: usize) -> *mut c_char {
    let Some(text) = slice_str(ptr, len) else {
        return into_c_string(json!({ "ok": false }).to_string());
    };
    into_c_string(encode_qr_json(text))
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_decode_qr_luminance(
    ptr: *const u8,
    len: usize,
    width: u32,
    height: u32,
    row_stride: u32,
) -> *mut c_char {
    if ptr.is_null() {
        return into_c_string(json!({ "ok": false }).to_string());
    }
    let slice = unsafe { std::slice::from_raw_parts(ptr, len) };
    into_c_string(decode_qr_luminance_json(
        slice,
        width as usize,
        height as usize,
        row_stride as usize,
    ))
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_normalize_pairing_code(
    ptr: *const u8,
    len: usize,
) -> *mut c_char {
    let Some(text) = slice_str(ptr, len) else {
        return into_c_string(String::new());
    };
    into_c_string(normalize_pairing_code_str(text))
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_viewer_start(ptr: *const u8, len: usize) -> u64 {
    let Some(json_str) = slice_str(ptr, len) else {
        return 0;
    };
    start_viewer_internal(json_str)
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_viewer_command(handle: u64, ptr: *const u8, len: usize) -> i32 {
    let Some(json_str) = slice_str(ptr, len) else {
        return -2;
    };
    send_viewer_command_internal(handle, json_str)
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_viewer_poll_events(handle: u64, max_events: u32) -> *mut c_char {
    into_c_string(poll_viewer_events_internal(handle, max_events as usize))
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_viewer_pop_video_frame(
    handle: u64,
    out_meta: *mut QdVideoFrameMeta,
    out_buf: *mut u8,
    buf_cap: usize,
) -> isize {
    let Some((meta, annex_b)) = pop_viewer_frame_internal(handle) else {
        return 0;
    };
    if !out_meta.is_null() {
        unsafe { *out_meta = meta };
    }
    if !out_buf.is_null() && buf_cap >= annex_b.len() {
        unsafe { std::ptr::copy_nonoverlapping(annex_b.as_ptr(), out_buf, annex_b.len()) };
        annex_b.len() as isize
    } else {
        -(annex_b.len() as isize)
    }
}

#[unsafe(no_mangle)]
pub extern "C" fn qd_mobile_viewer_decoded(handle: u64, sequence: u32) -> bool {
    confirm_viewer_decoded_internal(handle, sequence)
}

#[unsafe(no_mangle)]
pub extern "C" fn qd_mobile_viewer_stop(handle: u64) {
    stop_viewer_internal(handle);
}

#[unsafe(no_mangle)]
pub unsafe extern "C" fn qd_mobile_string_free(ptr: *mut c_char) {
    if !ptr.is_null() {
        unsafe { drop(CString::from_raw(ptr)) };
    }
}

// MARK: - Android JNI Symbols (`local.quietdesk.mobile.core.NativeBridge`)

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_parseInvitation(
    env: *mut JNIEnv,
    _class: jclass,
    text: jstring,
) -> jstring {
    let raw = unsafe { read_jstring(env, text) }.unwrap_or_default();
    unsafe { make_jstring(env, &parse_invitation_json(&raw)) }
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_encodeQr(
    env: *mut JNIEnv,
    _class: jclass,
    text: jstring,
) -> jstring {
    let raw = unsafe { read_jstring(env, text) }.unwrap_or_default();
    unsafe { make_jstring(env, &encode_qr_json(&raw)) }
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_normalizePairingCode(
    env: *mut JNIEnv,
    _class: jclass,
    code: jstring,
) -> jstring {
    let raw = unsafe { read_jstring(env, code) }.unwrap_or_default();
    unsafe { make_jstring(env, &normalize_pairing_code_str(&raw)) }
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_decodeQrLuminance(
    env: *mut JNIEnv,
    _class: jclass,
    y_plane: jbyteArray,
    width: jint,
    height: jint,
    row_stride: jint,
) -> jstring {
    if width <= 0 || height <= 0 || row_stride < width {
        return unsafe { make_jstring(env, &json!({ "ok": false }).to_string()) };
    }
    let Some(bytes) = (unsafe { read_jbyte_array(env, y_plane, 16 * 1024 * 1024) }) else {
        return unsafe { make_jstring(env, &json!({ "ok": false }).to_string()) };
    };
    let result =
        decode_qr_luminance_json(&bytes, width as usize, height as usize, row_stride as usize);
    unsafe { make_jstring(env, &result) }
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerStart(
    env: *mut JNIEnv,
    _class: jclass,
    config_json: jstring,
) -> jlong {
    let Some(cfg) = (unsafe { read_jstring(env, config_json) }) else {
        return 0;
    };
    start_viewer_internal(&cfg) as jlong
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerCommand(
    env: *mut JNIEnv,
    _class: jclass,
    handle: jlong,
    cmd_json: jstring,
) -> jint {
    let Some(cmd) = (unsafe { read_jstring(env, cmd_json) }) else {
        return -2;
    };
    send_viewer_command_internal(handle as u64, &cmd)
}

#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerPollEvents(
    env: *mut JNIEnv,
    _class: jclass,
    handle: jlong,
    max_events: jint,
) -> jstring {
    let events = poll_viewer_events_internal(handle as u64, max_events.max(1) as usize);
    unsafe { make_jstring(env, &events) }
}

/// Pops the next video frame with a 16-byte big-endian metadata prefix:
/// `[sequence: u32, codec: u32, is_keyframe: u32, is_media_frame: u32, annex_b...]`.
#[unsafe(no_mangle)]
pub unsafe extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerPopVideoFrame(
    env: *mut JNIEnv,
    _class: jclass,
    handle: jlong,
) -> jbyteArray {
    let Some((meta, annex_b)) = pop_viewer_frame_internal(handle as u64) else {
        return std::ptr::null_mut();
    };
    let mut packet = Vec::with_capacity(16 + annex_b.len());
    packet.extend_from_slice(&meta.sequence.to_be_bytes());
    packet.extend_from_slice(&meta.codec.to_be_bytes());
    packet.extend_from_slice(&meta.is_keyframe.to_be_bytes());
    packet.extend_from_slice(&meta.is_media_frame.to_be_bytes());
    packet.extend_from_slice(&annex_b);
    unsafe { make_jbyte_array(env, &packet) }
}

#[unsafe(no_mangle)]
pub extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerDecoded(
    _env: *mut JNIEnv,
    _class: jclass,
    handle: jlong,
    sequence: jint,
) -> jboolean {
    jboolean::from(confirm_viewer_decoded_internal(
        handle as u64,
        sequence as u32,
    ))
}

#[unsafe(no_mangle)]
pub extern "system" fn Java_local_quietdesk_mobile_core_NativeBridge_viewerStop(
    _env: *mut JNIEnv,
    _class: jclass,
    handle: jlong,
) {
    stop_viewer_internal(handle as u64);
}
