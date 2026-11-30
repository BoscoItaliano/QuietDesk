//! The sessions behind the windows: a listener that serves one viewer at a time, and a viewer connection
//! with its decode thread. Both run on the network thread's runtime and report through callbacks.

pub use super::account::verify_helper as verify_account_helper;
use super::approved_connections::ApprovedConnections;
use super::codec::{H264Decoder, MediaFoundation, Picture};
use super::pipeline::WindowsHost;
pub use super::tailnet::{TailnetRoute, ViewerTarget};
use super::util::Com;
use quietdesk_core::clipboard::{Exchange, Role};
use quietdesk_core::clipboard_session::SessionClipboard;
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::host::{self, HostCommand, HostConnections, HostEvent, HostOptions};
use quietdesk_core::media::{DecodeReceipt, MediaStreamId, window};
use quietdesk_core::messages::{DeviceIdentity, StreamSettings};
use quietdesk_core::pairing::PairingKey;
use quietdesk_core::pairing_approval::{self, APPROVAL_TIMEOUT, HostPending, Incoming};
use quietdesk_core::peer::{self, PeerConfig};
use quietdesk_core::pixel::nv12_to_bgra;
use quietdesk_core::reliability::{self, Attempt, RetryStatus, ViewerControl};
use quietdesk_core::tls;
use quietdesk_core::video::VideoPacket;
use quietdesk_core::viewer::{ViewerEnd, ViewerEvent, ViewerPlatform};
use std::collections::VecDeque;
use std::net::SocketAddr;
use std::sync::{Arc, Condvar, Mutex};
use std::time::Duration;
use tokio::net::{TcpListener, TcpStream};
use tokio::sync::{mpsc, oneshot};
use tokio::task::JoinSet;
use tokio::time::Instant;

const ACCOUNT_GRANT_ENDED: &str = "账号会话凭据已撤销或到期";

#[derive(Debug)]
pub enum HostNotice {
    Listening(Arc<TcpListener>),
    MediaSocket(bool, Arc<std::net::UdpSocket>),
    /// Sharing could not start or had to stop.
    Failed(String),
    Approval(ConnectionApproval),
    AccountApproval(super::account_host::Approval),
    DisplayError(String),
    Connected,
    Session(HostEvent),
    Ended(String),
}

pub struct ConnectionApproval {
    pub(super) name: String,
    pub(super) comparison_code: String,
    pub(super) address: Option<SocketAddr>,
    pub(super) reply: oneshot::Sender<bool>,
}

impl std::fmt::Debug for ConnectionApproval {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("ConnectionApproval").finish_non_exhaustive()
    }
}

enum HostOpening {
    Control { stream: tls::SecureStream, grant: Option<(uuid::Uuid, tls::Acceptor, bool)> },
    Approval { pending: Box<HostPending>, address: Option<SocketAddr>, store: ApprovedConnections },
    AccountExchange(TcpStream),
    Auxiliary,
}

async fn open_host_connection(
    mut tcp: TcpStream,
    acceptor: Option<tls::Acceptor>,
    approved: Option<ApprovedConnections>,
    host_name: String,
    account: super::account_host::Host,
) -> Result<HostOpening> {
    match pairing_approval::classify(&mut tcp).await? {
        Incoming::Legacy => {
            let acceptor = acceptor.ok_or_else(|| DeskError::invalid("本机配对码待配置"))?;
            let (role, stream) = acceptor.accept_role(tcp).await?;
            Ok(if role.is_none() { HostOpening::Control { stream, grant: None } } else { HostOpening::Auxiliary })
        }
        Incoming::Approval => {
            let store = approved.ok_or_else(|| DeskError::platform("本机无法保存设备授权"))?;
            let address = tcp.peer_addr().ok();
            let pending = pairing_approval::accept(tcp, &host_name).await?;
            Ok(HostOpening::Approval { pending: Box::new(pending), address, store })
        }
        Incoming::Exchange => Ok(HostOpening::AccountExchange(tcp)),
        Incoming::Trusted(id) => {
            let account_key = account.lookup(id);
            let from_account = account_key.is_some();
            let key = match account_key {
                Some(key) => key,
                None => {
                    approved.as_ref().map(|store| store.lookup(id)).transpose()?.flatten().ok_or_else(|| DeskError::Pairing("此设备的连接授权不存在".into()))?
                }
            };
            let acceptor = tls::Acceptor::new_trusted(id, &key)?;
            let (role, stream) = acceptor.accept_role(tcp).await?;
            let current = if from_account { account.lookup(id) } else { approved.as_ref().map(|store| store.lookup(id)).transpose()?.flatten() };
            if current.as_ref() != Some(&key) {
                return Err(DeskError::Pairing("此设备的连接授权已撤销".into()));
            }
            Ok(if role.is_none() { HostOpening::Control { stream, grant: Some((id, acceptor, from_account)) } } else { HostOpening::Auxiliary })
        }
    }
}

enum ActiveOpening {
    Auxiliary(Option<tls::AuxiliaryRole>, tls::SecureStream),
    AccountExchange(TcpStream),
    Ignored,
}

async fn open_active_channel(mut tcp: TcpStream, acceptor: tls::Acceptor, credential: Option<uuid::Uuid>) -> Result<ActiveOpening> {
    match pairing_approval::classify(&mut tcp).await? {
        Incoming::Exchange => return Ok(ActiveOpening::AccountExchange(tcp)),
        Incoming::Legacy if credential.is_none() => {}
        Incoming::Trusted(id) if credential == Some(id) => {}
        _ => return Ok(ActiveOpening::Ignored),
    }
    let (role, stream) = acceptor.accept_role(tcp).await?;
    Ok(ActiveOpening::Auxiliary(role, stream))
}

fn start_account_exchange(
    exchanges: &mut JoinSet<Result<()>>,
    tcp: TcpStream,
    account: super::account_host::Host,
    notify: impl Fn(HostNotice) + Send + Sync + 'static,
) {
    if exchanges.len() < 4 {
        exchanges.spawn(async move { account.exchange(tcp, |request| notify(HostNotice::AccountApproval(request))).await });
    }
}

async fn settle_approval(mut pending: HostPending, address: Option<SocketAddr>, store: ApprovedConnections, notify: impl Fn(HostNotice)) -> Result<()> {
    let (reply, decision) = oneshot::channel();
    notify(HostNotice::Approval(ConnectionApproval {
        name: pending.display_name().to_owned(),
        comparison_code: pending.comparison_code().to_owned(),
        address,
        reply,
    }));
    let accepted = tokio::select! {
        r = tokio::time::timeout(APPROVAL_TIMEOUT, decision) => matches!(r, Ok(Ok(true))),
        _ = pending.disconnected() => return Ok(()),
    };
    if !accepted {
        return pending.finish(None).await;
    }
    let grant = match store.issue(pending.display_name()) {
        Ok(grant) => grant,
        Err(error) => {
            let _ = pending.finish(None).await;
            return Err(error);
        }
    };
    if let Err(error) = pending.finish(Some(&grant)).await {
        let _ = store.revoke(grant.id);
        return Err(error);
    }
    Ok(())
}

#[derive(Default)]
pub struct HostActivity(Mutex<HostActivityState>);

#[derive(Default, PartialEq, Eq)]
enum HostActivityState {
    #[default]
    Idle,
    Connected,
    Restarting,
    ConfirmingAccount,
}

impl HostActivity {
    pub(super) fn connected(&self) -> bool {
        *self.0.lock().unwrap() == HostActivityState::Connected
    }

    fn start_session(&self) -> Option<HostActivityGuard<'_>> {
        self.claim(HostActivityState::Connected).then(|| HostActivityGuard(self))
    }

    pub(super) fn begin_account_consent(&self) -> Option<HostActivityGuard<'_>> {
        self.claim(HostActivityState::ConfirmingAccount).then(|| HostActivityGuard(self))
    }

    pub(super) fn begin_restart(&self) -> bool {
        self.claim(HostActivityState::Restarting)
    }

    pub(super) fn cancel_restart(&self) {
        let mut state = self.0.lock().unwrap();
        if *state == HostActivityState::Restarting {
            *state = HostActivityState::Idle;
        }
    }

    fn claim(&self, next: HostActivityState) -> bool {
        let mut current = self.0.lock().unwrap();
        if *current != HostActivityState::Idle {
            return false;
        }
        *current = next;
        true
    }
}

pub(super) struct HostActivityGuard<'a>(&'a HostActivity);

impl Drop for HostActivityGuard<'_> {
    fn drop(&mut self) {
        *self.0.0.lock().unwrap() = HostActivityState::Idle;
    }
}

#[cfg(test)]
#[test]
fn updater_and_incoming_sessions_claim_the_host_exclusively() {
    let activity = HostActivity::default();
    let session = activity.start_session().unwrap();
    assert!(activity.connected());
    assert!(!activity.begin_restart());
    drop(session);

    assert!(activity.begin_restart());
    assert!(activity.start_session().is_none());
    activity.cancel_restart();
    assert!(activity.start_session().is_some());
}

#[cfg(test)]
#[test]
fn the_account_confirmation_and_remote_input_cannot_overlap() {
    let activity = HostActivity::default();
    let connected = activity.start_session().unwrap();
    assert!(activity.begin_account_consent().is_none());
    drop(connected);
    let consent = activity.begin_account_consent().unwrap();
    assert!(activity.start_session().is_none());
    assert!(!activity.begin_restart());
    activity.cancel_restart();
    assert!(activity.start_session().is_none());
    drop(consent);
    assert!(activity.start_session().is_some());
}

/// Shares this PC on `port` until `commands` closes. One viewer is served at a time.
pub async fn serve_host(
    port: u16,
    key: PairingKey,
    options: Arc<Mutex<HostOptions>>,
    commands: mpsc::UnboundedReceiver<HostCommand>,
    activity: Arc<HostActivity>,
    notify: impl Fn(HostNotice) + Clone + Send + Sync + 'static,
) {
    serve_host_with_account(port, Some(key), options, commands, activity, super::account::AccountSlot::default(), notify).await;
}

pub(super) async fn serve_host_with_account(
    port: u16,
    key: Option<PairingKey>,
    options: Arc<Mutex<HostOptions>>,
    mut commands: mpsc::UnboundedReceiver<HostCommand>,
    activity: Arc<HostActivity>,
    account: super::account::AccountSlot,
    notify: impl Fn(HostNotice) + Clone + Send + Sync + 'static,
) {
    let listener = match TcpListener::bind(("0.0.0.0", port)).await {
        Ok(listener) => listener,
        Err(error) => return notify(HostNotice::Failed(format!("无法监听端口 {port}：{error}"))),
    };
    let acceptor = match key.as_ref().map(tls::Acceptor::new).transpose() {
        Ok(acceptor) => acceptor,
        Err(error) => return notify(HostNotice::Failed(error.to_string())),
    };
    let listener = Arc::new(listener);
    notify(HostNotice::Listening(listener.clone()));
    let approved = ApprovedConnections::for_account().ok();
    let account = super::account_host::Host::new(account);
    let host_name = options.lock().unwrap().name.clone();
    let mut next_approval = Instant::now();
    let mut account_exchanges = JoinSet::new();
    let remember = |options: &Mutex<HostOptions>, command: &HostCommand| match command {
        HostCommand::AllowControl(allowed) => options.lock().unwrap().allow_control = *allowed,
        HostCommand::Clipboard(enabled) => options.lock().unwrap().clipboard = *enabled,
        HostCommand::End | HostCommand::SelectDisplay(_) | HostCommand::RefreshDisplays => {}
    };
    loop {
        let mut waiting = JoinSet::new();
        let mut approvals = JoinSet::new();
        let (stream, grant) = loop {
            tokio::select! {
                accepted = listener.accept() => {
                    if let Ok((tcp, _)) = accepted && waiting.len() < 4 {
                        waiting.spawn(open_host_connection(tcp, acceptor.clone(), approved.clone(), host_name.clone(), account.clone()));
                    }
                }
                command = commands.recv() => match command {
                    Some(command) => {
                        if matches!(command, HostCommand::SelectDisplay(_) | HostCommand::RefreshDisplays) {
                            match super::displays::outputs() {
                                Ok(outputs) => {
                                    let mut preference = options.lock().unwrap().preferred_display;
                                    let mut error = None;
                                    if let HostCommand::SelectDisplay(requested) = command {
                                        if requested.is_none_or(|id| outputs.iter().any(|d| d.info.id == id)) {
                                            preference = requested;
                                            options.lock().unwrap().preferred_display = requested;
                                            notify(HostNotice::Session(HostEvent::LocalDisplaySelected(requested)));
                                        } else {
                                            error = Some("所选显示器当前不可用".into());
                                        }
                                    }
                                    let selected = super::displays::preferred(&outputs, preference).info.id;
                                    let displays = super::displays::directory(outputs, Some(selected));
                                    notify(HostNotice::Session(HostEvent::Displays { displays, selected, error }));
                                }
                                Err(error) => notify(HostNotice::DisplayError(error.to_string())),
                            }
                        } else {
                            remember(&options, &command);
                        }
                        continue
                    }
                    None => return,
                },
                secured = waiting.join_next(), if !waiting.is_empty() => match secured {
                    Some(Ok(Ok(HostOpening::Control { stream, grant }))) => break (stream, grant),
                    Some(Ok(Ok(HostOpening::Approval { pending, address, store }))) => {
                        if approvals.is_empty() && Instant::now() >= next_approval {
                            next_approval = Instant::now() + Duration::from_secs(5);
                            approvals.spawn(settle_approval(*pending, address, store, notify.clone()));
                        }
                    }
                    Some(Ok(Ok(HostOpening::AccountExchange(tcp)))) => {
                        start_account_exchange(&mut account_exchanges, tcp, account.clone(), notify.clone());
                    }
                    Some(Ok(Err(error))) => log::info!("a connection did not complete the pairing handshake: {error}"),
                    _ => {}
                },
                _ = account_exchanges.join_next(), if !account_exchanges.is_empty() => {},
                settled = approvals.join_next(), if !approvals.is_empty() => {
                    if let Some(Ok(Err(error))) = settled {
                        log::warn!("could not complete a device approval: {error}");
                    }
                }
            }
        };
        drop(approvals);
        drop(waiting);
        let Some(session_activity) = activity.start_session() else { continue };
        let account_grant = grant.as_ref().and_then(|(id, _, account)| account.then_some(*id));
        let (active_acceptor, active_credential) = match grant {
            Some((id, acceptor, _)) => (acceptor, Some(id)),
            None => (acceptor.as_ref().expect("legacy approval requires the legacy acceptor").clone(), None),
        };
        let mut active = JoinSet::new();
        let (auxiliary, accepted) = mpsc::channel(4);
        let address = stream.get_ref().local_addr().ok();
        let report = notify.clone();
        let connections = HostConnections {
            auxiliary: Some(accepted),
            datagram: address,
            datagram_observer: address.filter(|a| a.ip() == std::net::Ipv4Addr::LOCALHOST).map(|_| {
                Arc::new(move |active, socket| report(HostNotice::MediaSocket(active, socket))) as quietdesk_core::datagram_transport::HostSocketObserver
            }),
        };
        notify(HostNotice::Connected);
        let (peer, incoming) = peer::spawn(stream, PeerConfig::default());
        let (session_commands, queue) = mpsc::unbounded_channel();
        let current = options.lock().unwrap().clone();
        let rescan = session_commands.clone();
        let mut platform = WindowsHost::start_notifying(current.preferred_display, move || rescan.send(HostCommand::RefreshDisplays).is_ok());
        let report = notify.clone();
        let saved = options.clone();
        let session = host::run_with_auxiliary(
            peer.clone(),
            incoming,
            &mut platform,
            current,
            queue,
            move |event| {
                if let HostEvent::LocalDisplaySelected(preferred) = &event {
                    saved.lock().unwrap().preferred_display = *preferred;
                }
                report(HostNotice::Session(event));
            },
            connections,
        );
        tokio::pin!(session);
        let period = std::time::Duration::from_secs(2);
        let mut display_check = tokio::time::interval_at(tokio::time::Instant::now() + period, period);
        display_check.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
        let mut stopping = false;
        let mut revoking = false;
        let reason = loop {
            tokio::select! {
                reason = &mut session => break reason,
                connected = listener.accept(), if !stopping && !revoking => {
                    if let Ok((tcp, _)) = connected && active.len() < 4 {
                        active.spawn(open_active_channel(tcp, active_acceptor.clone(), active_credential));
                    }
                }
                secured = active.join_next(), if !active.is_empty() && !stopping && !revoking => match secured {
                    Some(Ok(Ok(ActiveOpening::Auxiliary(Some(role), stream)))) => {
                        let _ = auxiliary.try_send((role, stream));
                    }
                    Some(Ok(Ok(ActiveOpening::AccountExchange(tcp)))) => {
                        start_account_exchange(&mut account_exchanges, tcp, account.clone(), notify.clone());
                    }
                    _ => {}
                },
                _ = account_exchanges.join_next(), if !account_exchanges.is_empty() => {},
                // A headless host has no WM_DISPLAYCHANGE for newly connected, unselected outputs.
                _ = display_check.tick(), if !stopping => {
                    if !revoking && account_grant.is_some_and(|id| account.lookup(id).is_none()) {
                        revoking = true;
                        let _ = session_commands.send(HostCommand::End);
                    } else {
                        let _ = session_commands.send(HostCommand::RefreshDisplays);
                    }
                }
                command = commands.recv(), if !stopping => match command {
                    Some(command) => { remember(&options, &command); let _ = session_commands.send(command); }
                    None => { stopping = true; let _ = session_commands.send(HostCommand::End); }
                },
            }
        };
        drop(active);
        peer.finished().await;
        drop(session_activity);
        notify(HostNotice::Ended(if revoking { ACCOUNT_GRANT_ENDED.into() } else { reason.to_string() }));
        if stopping {
            return;
        }
    }
}

/// The latest decoded picture, shared between the decode thread and the window that draws it.
#[derive(Default)]
pub struct Frame {
    pub stream: Option<MediaStreamId>,
    pub display: Option<DisplayGeometry>,
    pub width: usize,
    pub height: usize,
    /// Rows of `width * 4` bytes, top down.
    pub bgra: Vec<u8>,
    /// Counts pictures, so a reader can tell whether it has drawn this one.
    pub serial: u64,
}

/// Identifies the displayed coordinate space even when two monitors encode to the same video size.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct DisplayGeometry {
    pub id: u32,
    pub revision: u64,
    width: u32,
    height: u32,
}

impl DisplayGeometry {
    pub fn selected(displays: &[quietdesk_core::display::RemoteDisplayInfo], selected: Option<u32>, revision: u64) -> Option<Self> {
        displays.iter().find(|display| Some(display.id) == selected).map(|display| Self {
            id: display.id,
            width: display.width,
            height: display.height,
            revision,
        })
    }
}

impl Frame {
    fn update(&mut self, picture: Picture<'_>) {
        self.width = picture.width;
        self.height = picture.height;
        self.bgra.resize(self.width * self.height * 4, 0);
        nv12_to_bgra(picture.luma, picture.chroma, self.width, self.height, picture.color, &mut self.bgra);
    }

    fn present(&mut self, next: &mut Self) {
        next.serial = self.serial + 1;
        std::mem::swap(self, next);
    }
}

pub(super) fn open_clipboard(role: Role, enabled: bool) -> Option<SessionClipboard> {
    use super::clipboard_session::{NativeClipboard, storage_root};
    use super::clipboard_storage::WindowsStorage;

    let exchange = Exchange::with_storage(role, storage_root().ok()?, enabled, true, Arc::new(WindowsStorage)).ok()?;
    let owner = NativeClipboard::start(exchange.input.clone(), role == Role::Viewer).ok()?;
    Some(SessionClipboard::new(exchange, move |action| owner.action(action)))
}

/// Where a viewer session reports to. Called from the network and decode threads.
pub trait ViewerSink: Send + Sync + 'static {
    fn plays_audio(&self) -> bool {
        false
    }
    fn clipboard_preference(&self) -> Option<bool> {
        None
    }
    fn local_identity(&self) -> Option<&DeviceIdentity> {
        None
    }
    fn event(&self, event: ViewerEvent);
    fn tailnet_route(&self, _: Option<TailnetRoute>) {}
    fn account_route(&self, _: String) {}
    fn retry(&self, status: RetryStatus);
    /// `frame` holds a new picture.
    fn frame_ready(&self, stream: Option<MediaStreamId>);
}

struct WindowsViewer<S: ViewerSink> {
    packets: Arc<DecodeQueue>,
    sink: Arc<S>,
    display: Option<DisplayGeometry>,
    media_display: Option<DisplayGeometry>,
}

enum DecodeCommand {
    Packet { packet: VideoPacket, receipt: DecodeReceipt, first: bool, display: Option<DisplayGeometry> },
    Commit(MediaStreamId),
}

impl DecodeCommand {
    fn bytes(&self) -> usize {
        match self {
            Self::Packet { packet, .. } => packet.encoded_len(),
            Self::Commit(_) => 0,
        }
    }
}

#[derive(Default)]
struct DecodeQueueState {
    commands: VecDeque<DecodeCommand>,
    in_flight_bytes: usize,
    receiving: Option<MediaStreamId>,
    closed: bool,
}

struct DecodeQueue {
    state: Mutex<DecodeQueueState>,
    ready: Condvar,
    byte_limit: usize,
}

impl DecodeQueue {
    fn new(byte_limit: usize) -> Self {
        Self { state: Mutex::default(), ready: Condvar::new(), byte_limit }
    }

    fn receiving(&self, stream: Option<MediaStreamId>) {
        let mut state = self.state.lock().unwrap();
        if state.receiving != stream {
            state.receiving = stream;
            state.commands.retain(|command| matches!(command, DecodeCommand::Packet { receipt: DecodeReceipt::Legacy(_), .. }));
        }
    }

    fn send(&self, command: DecodeCommand) -> Result<()> {
        let mut state = self.state.lock().unwrap();
        if state.closed {
            return Err(DeskError::platform("视频解码已停止"));
        }
        // An opening commit shares the decoder thread with the negotiated frame window.
        if state.commands.len() == window::MAX_DYNAMIC_FRAMES + 1 {
            return Err(DeskError::platform("视频解码队列已满"));
        }
        if state.in_flight_bytes + state.commands.iter().map(DecodeCommand::bytes).sum::<usize>() + command.bytes() > self.byte_limit {
            return Err(DeskError::platform("视频解码字节队列已满"));
        }
        state.commands.push_back(command);
        self.ready.notify_one();
        Ok(())
    }

    fn recv(&self) -> Option<DecodeCommand> {
        let mut state = self.state.lock().unwrap();
        // The decoder finishes and drops the previous command before receiving the next one.
        state.in_flight_bytes = 0;
        let mut state = self.ready.wait_while(state, |state| state.commands.is_empty() && !state.closed).unwrap();
        let command = state.commands.pop_front()?;
        state.in_flight_bytes = command.bytes();
        Some(command)
    }

    /// Keep retirement ordered with the final frame swap and receipt, after decoding outside this lock.
    fn while_current<T>(&self, stream: MediaStreamId, apply: impl FnOnce() -> T) -> Option<T> {
        let state = self.state.lock().unwrap();
        (!state.closed && state.receiving == Some(stream)).then(apply)
    }

    fn close(&self) {
        let mut state = self.state.lock().unwrap();
        state.closed = true;
        state.commands.clear();
        self.ready.notify_one();
    }
}

impl<S: ViewerSink> Drop for WindowsViewer<S> {
    fn drop(&mut self) {
        self.packets.close();
    }
}

impl<S: ViewerSink> ViewerPlatform for WindowsViewer<S> {
    fn supports_audio_playback(&self) -> bool {
        self.sink.plays_audio()
    }
    fn start_audio_playback(&mut self, epoch: std::num::NonZeroU32, paused: bool) -> Result<quietdesk_core::audio_session::AudioPlayback> {
        super::audio::start_playback(epoch, paused)
    }
    fn open_clipboard(&mut self) -> Option<SessionClipboard> {
        open_clipboard(Role::Viewer, self.sink.clipboard_preference()?)
    }
    fn local_identity(&self) -> Option<&DeviceIdentity> {
        self.sink.local_identity()
    }
    fn video(&mut self, packet: VideoPacket) -> Result<()> {
        let receipt = DecodeReceipt::Legacy(packet.sequence);
        self.packets.send(DecodeCommand::Packet { packet, receipt, first: false, display: self.display })
    }

    fn media_receiving(&mut self, stream: Option<MediaStreamId>) {
        self.packets.receiving(stream);
    }

    fn media_video(&mut self, packet: VideoPacket, stream: MediaStreamId, first: bool) -> Result<()> {
        let receipt = DecodeReceipt::Media(stream, packet.sequence);
        if first {
            self.media_display = self.display;
        }
        self.packets.send(DecodeCommand::Packet { packet, receipt, first, display: self.media_display })
    }

    fn media_committed(&mut self, stream: MediaStreamId) -> Result<()> {
        self.packets.send(DecodeCommand::Commit(stream))
    }

    fn event(&mut self, event: ViewerEvent) {
        if let ViewerEvent::Displays { displays, selected, revision, .. } = &event {
            self.display = DisplayGeometry::selected(displays, *selected, *revision);
            if *revision == 0 && self.media_display.is_none() {
                self.media_display = self.display;
            }
        }
        self.sink.event(event);
    }
}

fn present_opening(
    packets: &DecodeQueue,
    frame: &Mutex<Frame>,
    candidate: &mut Option<MediaStreamId>,
    output: &mut Frame,
    stream: MediaStreamId,
) -> Result<bool> {
    let mut visible = frame.lock().unwrap();
    let applied = packets.while_current(stream, || -> Result<()> {
        candidate.take_if(|opening| *opening == stream).ok_or_else(|| DeskError::platform("媒体流缺少已解码的首帧"))?;
        visible.present(output);
        Ok(())
    });
    Ok(applied.transpose()?.is_some())
}

fn decode<S: ViewerSink>(packets: &DecodeQueue, acknowledgements: mpsc::UnboundedSender<DecodeReceipt>, frame: Arc<Mutex<Frame>>, sink: Arc<S>) -> Result<()> {
    let _com = Com::enter();
    let _media = MediaFoundation::start()?;
    let mut legacy_decoder = None;
    let mut legacy_display = None;
    let mut media_decoder = None;
    let mut pending = VecDeque::new();
    let mut candidate = None;
    let mut output = Frame::default();
    while let Some(command) = packets.recv() {
        let (packet, receipt, first, display) = match command {
            DecodeCommand::Packet { packet, receipt, first, display } => (packet, receipt, first, display),
            DecodeCommand::Commit(stream) => {
                if present_opening(packets, &frame, &mut candidate, &mut output, stream)? {
                    sink.event(ViewerEvent::MediaCommitted(stream));
                    sink.frame_ready(Some(stream));
                }
                continue;
            }
        };
        let stream = match receipt {
            DecodeReceipt::Legacy(_) => {
                if display != legacy_display {
                    legacy_decoder = None;
                    legacy_display = display;
                }
                let decoder = match &mut legacy_decoder {
                    Some(decoder) => decoder,
                    None => legacy_decoder.insert(H264Decoder::new()?),
                };
                decoder.decode(&packet.annex_b()?, &packet.sps, |picture| {
                    {
                        let mut visible = frame.lock().unwrap();
                        visible.stream = None;
                        visible.display = display;
                        visible.update(picture);
                        visible.serial += 1;
                    }
                    sink.frame_ready(None);
                })?;
                if acknowledgements.send(receipt).is_err() {
                    break;
                }
                continue;
            }
            DecodeReceipt::Media(stream, _) => stream,
        };

        let outcome = (|| {
            // A fresh MFT isolates the candidate from buffered pictures and timestamps of retired streams.
            if first {
                media_decoder = Some(H264Decoder::new()?);
                pending.clear();
                candidate = None;
            }
            let annex_b = packet.annex_b()?;
            let decoder = media_decoder.as_mut().expect("the media receiver starts each stream with its opening frame");
            // A buffering transform may need another copy of the same IDR to yield the first picture.
            let copies = if first { 3 } else { 1 };
            for _ in 0..copies {
                if packets.while_current(stream, || ()).is_none() {
                    return Ok(());
                }
                pending.push_back((decoder.next_sample_time(), receipt));
                decoder.decode(&annex_b, &packet.sps, |picture| {
                    let Some(time) = picture.sample_time else { return };
                    let Some(position) = pending.iter().position(|(tag, _)| *tag == time) else { return };
                    let (_, completed) = pending.remove(position).expect("a picture with this sample time is pending");
                    output.stream = Some(stream);
                    output.display = display;
                    output.update(picture);
                    if first {
                        packets.while_current(stream, || {
                            candidate = Some(stream);
                            // Later outputs for the same IDR copy have no separate receipt or visible frame.
                            pending.clear();
                            let _ = acknowledgements.send(completed);
                        });
                    } else {
                        let displayed = {
                            let mut visible = frame.lock().unwrap();
                            packets.while_current(stream, || {
                                visible.present(&mut output);
                                let _ = acknowledgements.send(completed);
                            })
                        };
                        if displayed.is_some() {
                            sink.frame_ready(Some(stream));
                        }
                    }
                })?;
                if !first || candidate.is_some() {
                    break;
                }
            }
            if first && candidate.is_none() { Err(DeskError::platform("H.264 解码器未能输出媒体关键帧")) } else { Ok(()) }
        })();
        if let Err(error) = outcome
            && packets.while_current(stream, || ()).is_some()
        {
            return Err(error);
        }
    }
    Ok(())
}

/// Connects to a host and runs the session until it ends. Pictures appear in `frame`.
pub async fn run_viewer<S: ViewerSink>(
    target: impl Into<ViewerTarget>,
    key: PairingKey,
    quality: StreamSettings,
    auto_reconnect: bool,
    controls: mpsc::UnboundedReceiver<ViewerControl>,
    frame: Arc<Mutex<Frame>>,
    sink: Arc<S>,
) -> ViewerEnd {
    run_prepared_viewer(target.into(), Some(key), quality, auto_reconnect, controls, frame, sink).await
}

pub(super) async fn run_prepared_viewer<S: ViewerSink>(
    target: ViewerTarget,
    key: Option<PairingKey>,
    quality: StreamSettings,
    auto_reconnect: bool,
    controls: mpsc::UnboundedReceiver<ViewerControl>,
    frame: Arc<Mutex<Frame>>,
    sink: Arc<S>,
) -> ViewerEnd {
    reliability::run(
        quality,
        auto_reconnect,
        controls,
        |status| sink.retry(status),
        || async { if let Some(key) = key.as_ref() { target.connect(key).await } else { target.connect_prepared(None).await } },
        |connection, attempt| {
            let attempt = match (connection.stream.get_ref().peer_addr(), connection.account.as_ref(), key.as_ref()) {
                (Ok(addr), Some(route), _) => attempt.with_trusted_auxiliary(addr, route.credential.id, route.credential.key.clone()).with_datagrams(addr),
                (Ok(addr), None, Some(key)) => attempt.with_auxiliary(addr, key.clone()).with_datagrams(addr),
                _ => attempt,
            };
            let (frame, sink) = (frame.clone(), sink.clone());
            async move {
                if let Some(route) = connection.account {
                    sink.account_route(route.label());
                    let session = viewer_session(connection.stream, connection.initial_hello, attempt, frame, sink.clone());
                    let invalid = async {
                        while route.valid() {
                            tokio::time::sleep(Duration::from_secs(1)).await;
                        }
                    };
                    let end = tokio::select! {
                        end = session => end,
                        () = invalid => super::account_routes::ViewerRoute::revoked_result(),
                    };
                    route.report(&end);
                    return end;
                }
                let Some((bridge, mut previous)) = connection.tailnet else {
                    sink.tailnet_route(None);
                    return viewer_session(connection.stream, connection.initial_hello, attempt, frame, sink).await;
                };
                sink.tailnet_route(Some(bridge.route(previous.clone())));
                let session = viewer_session(connection.stream, connection.initial_hello, attempt, frame, sink.clone());
                let updates = async {
                    loop {
                        tokio::time::sleep(std::time::Duration::from_secs(4)).await;
                        let current = bridge.peer_route().await;
                        if current != previous {
                            sink.tailnet_route(Some(bridge.route(current.clone())));
                            previous = current;
                        }
                    }
                };
                tokio::select! {
                    end = session => end,
                    () = updates => unreachable!("route updates stop when the session ends"),
                }
            }
        },
    )
    .await
}

async fn viewer_session<S: ViewerSink>(
    stream: tls::SecureStream,
    initial_hello: Option<quietdesk_core::wire::Message>,
    attempt: Attempt,
    frame: Arc<Mutex<Frame>>,
    sink: Arc<S>,
) -> ViewerEnd {
    let packets = Arc::new(DecodeQueue::new(window::MAX_BUFFERED_BYTES));
    let (acknowledgements, acknowledged) = mpsc::unbounded_channel();
    let (finished, decode_result) = tokio::sync::oneshot::channel();
    let (decode_queue, decode_sink) = (packets.clone(), sink.clone());
    let decoding = std::thread::Builder::new().name("decode".to_string()).spawn(move || {
        let result = decode(&decode_queue, acknowledgements, frame, decode_sink);
        decode_queue.close();
        if let Err(error) = &result {
            log::error!("decoding stopped: {error}");
        }
        let _ = finished.send(result);
    });
    if let Err(error) = decoding {
        return ViewerEnd { reason: format!("无法启动解码线程：{error}"), host_ended: false, retryable: false, local_stop: false };
    }
    let (peer, incoming) = peer::spawn_with_initial_message(stream, PeerConfig::default(), initial_hello);
    let mut platform = WindowsViewer { packets, sink, display: None, media_display: None };
    let mut end = attempt.run(peer.clone(), incoming, &mut platform, acknowledged).await;
    drop(platform);
    let (_, decode_result) = tokio::join!(peer.finished(), decode_result);
    if end.retryable
        && let Ok(Err(error)) = decode_result
    {
        end = error.into();
    }
    end
}

/// The runtime every session of this process runs on, on its own thread.
pub fn network_runtime() -> tokio::runtime::Handle {
    let (ready, started) = std::sync::mpsc::channel();
    std::thread::Builder::new()
        .name("network".to_string())
        .spawn(move || {
            let runtime = tokio::runtime::Builder::new_current_thread().enable_all().build().expect("the network runtime starts");
            ready.send(runtime.handle().clone()).expect("the caller waits for the runtime");
            runtime.block_on(std::future::pending::<()>());
        })
        .expect("the network thread starts");
    started.recv().expect("the network thread reports its runtime")
}

/// The name viewers see for this PC.
pub fn computer_name() -> String {
    std::env::var("COMPUTERNAME").ok().filter(|name| !name.is_empty()).unwrap_or_else(|| "Windows 电脑".to_string())
}

/// Where the log goes, and what the log must never contain: pairing codes, addresses, clipboard text or keys.
pub fn start_logging() {
    use flexi_logger::{Cleanup, Criterion, FileSpec, Logger, Naming};
    let directory = std::path::PathBuf::from(std::env::var_os("LOCALAPPDATA").unwrap_or_else(|| ".".into())).join("QuietDesk").join("logs");
    let started = Logger::try_with_str("info").and_then(|logger| {
        logger
            .log_to_file(FileSpec::default().directory(&directory).basename("quietdesk"))
            .rotate(Criterion::Size(2 * 1024 * 1024), Naming::Numbers, Cleanup::KeepLogFiles(3))
            .format_for_files(flexi_logger::detailed_format)
            .start()
    });
    match started {
        // The handle lives as long as the process; dropping it would stop the logger.
        Ok(handle) => std::mem::forget(handle),
        Err(error) => eprintln!("logging is unavailable: {error}"),
    }
    std::panic::set_hook(Box::new(|panic| log::error!("unexpected failure: {panic}")));
    log::info!("QuietDesk for Windows {} (build {})", env!("QUIETDESK_VERSION"), env!("QUIETDESK_BUILD_NUMBER"));
}

#[cfg(test)]
mod display_tests {
    use super::*;
    use quietdesk_core::display::RemoteDisplayInfo;
    use quietdesk_core::video::EncodedFrame;

    struct Silent;
    impl ViewerSink for Silent {
        fn event(&self, _: ViewerEvent) {}
        fn retry(&self, _: RetryStatus) {}
        fn frame_ready(&self, _: Option<MediaStreamId>) {}
    }

    #[test]
    fn replacing_a_decode_stream_releases_old_packets_and_keeps_the_last_picture_until_commit() {
        let packet = |sequence, len| VideoPacket::h264(sequence, EncodedFrame { sps: vec![], pps: vec![], avcc: vec![0; len] });
        let size = packet(1, 9).encoded_len();
        let queue = Arc::new(DecodeQueue::new(4 * size));
        let mut viewer = WindowsViewer { packets: queue.clone(), sink: Arc::new(Silent), display: None, media_display: None };
        let stream = MediaStreamId { session_id: Default::default(), transport_epoch: 1, codec_epoch: 1 };
        viewer.media_receiving(Some(stream));
        viewer.media_video(packet(1, 9), stream, true).unwrap();
        let in_flight = queue.recv().unwrap();
        viewer.video(packet(2, 9)).unwrap();
        viewer.media_committed(stream).unwrap();
        viewer.media_video(packet(3, 9), stream, false).unwrap();
        viewer.media_video(packet(4, 9), stream, false).unwrap();
        assert!(viewer.media_video(packet(5, 9), stream, false).is_err());

        let next = MediaStreamId { codec_epoch: 2, ..stream };
        viewer.media_receiving(None);
        viewer.media_receiving(Some(next));
        viewer.media_video(packet(6, 9 + size), next, true).unwrap();
        // The retired packet already inside the decoder still occupies memory.
        assert!(viewer.video(packet(7, 9)).is_err());
        let DecodeCommand::Packet { receipt: DecodeReceipt::Media(retired, 1), .. } = &in_flight else { panic!("expected an in-flight old keyframe") };
        let retired = *retired;
        assert!(queue.while_current(retired, || unreachable!("retired decodes cannot publish or acknowledge")).is_none());
        drop(in_flight);
        assert!(matches!(queue.recv(), Some(DecodeCommand::Packet { receipt: DecodeReceipt::Legacy(2), .. })));
        assert!(matches!(queue.recv(), Some(DecodeCommand::Packet { receipt: DecodeReceipt::Media(id, 6), first: true, .. }) if id == next));

        let frame = Mutex::new(Frame { stream: Some(stream), serial: 1, ..Frame::default() });
        let mut candidate = Some(next);
        let mut opening = Frame { stream: Some(next), ..Frame::default() };
        assert!(!present_opening(&queue, &frame, &mut candidate, &mut opening, retired).unwrap());
        {
            let visible = frame.lock().unwrap();
            assert_eq!((visible.stream, visible.serial), (Some(stream), 1));
        }
        viewer.media_committed(next).unwrap();
        let Some(DecodeCommand::Commit(committed)) = queue.recv() else { panic!("expected the current stream's commit") };
        assert!(present_opening(&queue, &frame, &mut candidate, &mut opening, committed).unwrap());
        let visible = frame.lock().unwrap();
        assert_eq!((visible.stream, visible.serial), (Some(next), 2));
    }

    #[test]
    fn a_late_packet_keeps_the_screen_that_opened_its_stream() {
        let queue = Arc::new(DecodeQueue::new(window::MAX_BUFFERED_BYTES));
        let mut viewer = WindowsViewer { packets: queue.clone(), sink: Arc::new(Silent), display: None, media_display: None };
        let displays = vec![RemoteDisplayInfo::new(8, "左", 1920, 1080, true), RemoteDisplayInfo::new(9, "右", 1920, 1080, false)];
        let selection = |id, revision| ViewerEvent::Displays { displays: displays.clone(), selected: Some(id), pending: None, error: None, revision };
        let packet = |sequence| VideoPacket::h264(sequence, EncodedFrame { sps: vec![], pps: vec![], avcc: vec![] });
        let first = MediaStreamId { session_id: Default::default(), transport_epoch: 1, codec_epoch: 1 };
        viewer.media_receiving(Some(first));
        viewer.event(selection(8, 0));
        viewer.media_video(packet(1), first, true).unwrap();
        viewer.event(selection(9, 1));
        viewer.media_video(packet(2), first, false).unwrap();
        for expected in [8, 8] {
            let DecodeCommand::Packet { display, .. } = queue.recv().unwrap() else { panic!("expected a packet") };
            assert_eq!(display.unwrap().id, expected);
        }
        let next = MediaStreamId { codec_epoch: 2, ..first };
        viewer.media_receiving(Some(next));
        viewer.media_video(packet(3), next, true).unwrap();
        let DecodeCommand::Packet { display, .. } = queue.recv().unwrap() else { panic!("expected the opening keyframe") };
        assert_eq!(display.unwrap().id, 9);
    }
}

#[cfg(test)]
mod datagram_tests {
    use quietdesk_core::datagram_transport::{DatagramEvent, host, viewer};
    use std::net::{Ipv4Addr, SocketAddr, UdpSocket};
    use std::time::Duration;
    use uuid::Uuid;

    #[test]
    fn viewer_handshakes_after_sending_to_unlistening_local_port() {
        let probe = UdpSocket::bind(SocketAddr::new(Ipv4Addr::LOCALHOST.into(), 0)).unwrap();
        let closed_addr = UdpSocket::bind(SocketAddr::new(Ipv4Addr::LOCALHOST.into(), 0)).unwrap().local_addr().unwrap();
        probe.set_read_timeout(Some(Duration::from_millis(150))).unwrap();
        let _ = probe.send_to(b"\x00", closed_addr);
        let mut buf = [0u8; 64];
        let probe_res = probe.recv_from(&mut buf);
        println!("wine/winsock closed-udp std recv probe: {probe_res:?}");

        let runtime = tokio::runtime::Builder::new_current_thread().enable_all().build().unwrap();
        runtime.block_on(async {
            let tokio_probe = tokio::net::UdpSocket::bind(SocketAddr::new(Ipv4Addr::UNSPECIFIED.into(), 0)).await.unwrap();
            let _ = tokio_probe.send_to(b"\x00", closed_addr).await;
            let mut tbuf = [0u8; 64];
            let tprobe_res = tokio::time::timeout(Duration::from_millis(150), tokio_probe.recv_from(&mut tbuf)).await;
            println!("wine/winsock closed-udp tokio recv probe: {tprobe_res:?}");

            let key = [0x5Au8; 32];
            let id = Uuid::new_v4();
            let mut completed = false;
            for _ in 0..3 {
                let addr = UdpSocket::bind(SocketAddr::new(Ipv4Addr::LOCALHOST.into(), 0)).unwrap().local_addr().unwrap();
                let mut client = viewer(addr, key, id).unwrap();
                tokio::time::sleep(Duration::from_millis(350)).await;
                let Ok(mut server) = host(addr, key, id) else {
                    continue;
                };
                let (a, b) = tokio::join!(
                    tokio::time::timeout(Duration::from_millis(2500), server.next()),
                    tokio::time::timeout(Duration::from_millis(2500), client.next()),
                );
                assert!(matches!((a, b), (Ok(DatagramEvent::Ready), Ok(DatagramEvent::Ready))));
                assert!(client.try_send(vec![42, 7]));
                let event = tokio::time::timeout(Duration::from_secs(1), server.next()).await.unwrap();
                assert!(matches!(event, DatagramEvent::Data(bytes) if bytes == [42, 7]));
                completed = true;
                break;
            }
            assert!(completed, "could not bind test listener after transient delay");
        });
    }
}

/// Checks real account admission and revocation in an isolated diagnostic process.
pub fn verify_account_host(origin: &str, password: &str) -> std::result::Result<(), String> {
    use crate::win::account::{Account, AccountSlot, Phase, ShareState};
    use quietdesk_core::account::{AccountBridge, ExchangeResult};
    use serde_json::json;

    if !origin.starts_with("http://127.0.0.1:") {
        return Err("账号检查需要独立回环服务".into());
    }
    let root = std::env::temp_dir().join(format!("QuietDesk-AccountSessionCheck-{}", uuid::Uuid::new_v4()));
    let result = (|| {
        let login = |role: &str| -> std::result::Result<Account, String> {
            let key = *PairingKey::generate().map_err(|error| error.to_string())?.bytes();
            let account =
                Account::new_in(root.join(role), key, format!("{role} fixture"), origin, true, ShareState::default(), None).map_err(|error| error.message)?;
            account.request("account.login.password", json!({"username":"fixture-account","password":password})).map_err(|error| error.message)?;
            account.wake();
            let deadline = std::time::Instant::now() + Duration::from_secs(25);
            while std::time::Instant::now() < deadline {
                if account.snapshot().is_some_and(|state| state.phase == Phase::LoggedIn) {
                    return Ok(account);
                }
                std::thread::sleep(Duration::from_millis(100));
            }
            account.stop();
            Err(format!("{role} 账号检查无法登录"))
        };
        let host = login("host")?;
        let viewer = login("viewer")?;
        let host_id = host.snapshot().expect("account logged in").device.uuid;
        let viewer_id = viewer.snapshot().expect("account logged in").device.uuid;
        let result = network_runtime().block_on(async {
            let (commands, receiver) = mpsc::unbounded_channel();
            let (events, mut event) = mpsc::unbounded_channel();
            let options = HostOptions {
                name: "Account fixture".into(),
                device_id: None,
                allow_control: false,
                clipboard: false,
                preferred: StreamSettings::new(1280, 30, 3),
                limit: StreamSettings::new(1280, 30, 3),
                modifiers: quietdesk_core::keymap::MacModifierMapping::CommandAsControl,
                preferred_display: None,
            };
            let activity = Arc::new(HostActivity::default());
            let host_task = tokio::spawn(serve_host_with_account(
                0,
                None,
                Arc::new(Mutex::new(options)),
                receiver,
                activity.clone(),
                AccountSlot::fixture(host.clone()),
                move |notice| {
                    let _ = events.send(notice);
                },
            ));
            let checked = async {
                let Some(HostNotice::Listening(listener)) = event.recv().await else {
                    return Err("账号被控检查没有启动监听".into());
                };
                let port = listener.local_addr().map_err(|error| error.to_string())?.port();
                host.request("account.host.set", json!({"sharing":true,"port":port,"udp":false,"lan":[]})).map_err(|error| error.message)?;
                drop(listener);
                let legacy = PairingKey::generate().map_err(|error| error.to_string())?;
                if tls::connect("127.0.0.1", port, &legacy).await.is_ok() {
                    return Err("无配对码的主机接受了旧 TLS 入口".into());
                }
                let exchange = || async {
                    let tcp = TcpStream::connect(("127.0.0.1", port)).await.map_err(|error| error.to_string())?;
                    let account = quietdesk_core::account_exchange::request_account(tcp, &viewer, host_id).await.map_err(|error| error.to_string())?;
                    match account {
                        ExchangeResult::Approved { credential, .. } => Ok(credential),
                        _ => Err("同账号握手未获授权".to_owned()),
                    }
                };
                let credential = exchange().await?;
                let connect = |credential: quietdesk_core::account::AccountCredential| async move {
                    let mut stream = tls::connect_trusted("127.0.0.1", port, credential.id, &credential.key).await.map_err(|error| error.to_string())?;
                    let _ = quietdesk_core::viewer::read_initial_hello(&mut stream).await.map_err(|error| error.to_string())?;
                    Ok::<_, String>(stream)
                };
                let stream = connect(credential.clone()).await?;
                if !activity.connected() {
                    return Err("账号会话没有进入已连接状态".into());
                }
                let second = exchange().await?;
                if second.id == credential.id || !activity.connected() {
                    return Err("已有会话期间的账号握手未正确独立完成".into());
                }
                host.request("account.settings.set", json!({"accountDirect":false})).map_err(|error| error.message)?;
                host.request("account.settings.set", json!({"accountDirect":true})).map_err(|error| error.message)?;
                while let Some(notice) = event.recv().await {
                    if let HostNotice::Ended(reason) = notice {
                        if reason != ACCOUNT_GRANT_ENDED {
                            return Err("关闭直连后未按撤销凭据结束会话".into());
                        }
                        break;
                    }
                }
                for old in [credential, second] {
                    if tls::connect_trusted("127.0.0.1", port, old.id, &old.key).await.is_ok() {
                        return Err("重新启用直连恢复了旧会话凭据".into());
                    }
                }
                drop(stream);
                let credential = exchange().await?;
                let stream = connect(credential.clone()).await?;
                host.request("account.devices.remove", json!({"uuid":viewer_id})).map_err(|error| error.message)?;
                let mut revoked = false;
                while let Some(notice) = event.recv().await {
                    if let HostNotice::Ended(reason) = notice {
                        revoked = reason == ACCOUNT_GRANT_ENDED;
                        break;
                    }
                }
                if !revoked || activity.connected() || tls::connect_trusted("127.0.0.1", port, credential.id, &credential.key).await.is_ok() {
                    return Err("已撤销设备仍可使用旧账号会话凭据".into());
                }
                drop(stream);
                Ok::<_, String>(())
            };
            let result = tokio::time::timeout(Duration::from_secs(35), checked).await.unwrap_or_else(|_| Err("账号被控撤销检查超时".into()));
            drop(commands);
            let _ = tokio::time::timeout(Duration::from_secs(5), host_task).await;
            result
        });
        viewer.stop();
        host.stop();
        result
    })();
    let cleanup = std::fs::remove_dir_all(root);
    match (result, cleanup) {
        (Err(error), _) => Err(error),
        (Ok(()), Err(error)) => Err(format!("无法清理隔离账号会话检查：{error}")),
        (Ok(()), Ok(())) => Ok(()),
    }
}
