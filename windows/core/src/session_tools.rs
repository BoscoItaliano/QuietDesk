use crate::capabilities::{SessionCapabilities, SessionCapability};
use crate::error::Result;
use crate::peer::PeerHandle;
use crate::session_chat::{SessionChat, SessionChatEvent};
use crate::session_permissions::{
    SessionPermission, SessionPermissionBinding, SessionPermissionGate, SessionPermissionMirror, SessionPermissionSnapshot, SessionPermissionTicket,
};
use crate::session_system_summary::{SessionSummaryFailure, SessionSummaryOutcome, SessionSystemSummaryQuery, SessionSystemSummaryRequest};
use crate::wire::{Message, MessageKind};
use std::time::Instant;
use uuid::Uuid;

pub const INTERACTIVE_CAPABILITIES: &[SessionCapability] =
    &[SessionCapability::SessionPermissions, SessionCapability::TextChat, SessionCapability::SystemSummary, SessionCapability::QualityPreset];

#[derive(Clone, Debug, PartialEq)]
pub enum SessionToolEvent {
    Permissions { snapshot: SessionPermissionSnapshot, chat: bool, summary: bool },
    Chat(SessionChatEvent),
    LocalChatConsent(bool),
    Summary(SessionSummaryOutcome),
    Status(String),
    Closed,
}

#[derive(Debug)]
pub enum SessionToolCommand {
    ChatConsent(bool),
    ChatText(String),
    Summary,
}

#[derive(Debug)]
pub enum HostToolCommand {
    ChatConsent(bool),
    ChatText(String),
    AllowSummary(bool),
}

pub(crate) struct HostTools {
    binding: SessionPermissionBinding,
    gate: SessionPermissionGate,
    chat: Option<SessionChat>,
    summary: bool,
    cached_summary: Option<SessionSummaryOutcome>,
}

fn grants(input: bool, clipboard: bool, summary: bool) -> SessionPermission {
    let mut grants = SessionPermission::VIEW | SessionPermission::CHAT;
    if input {
        grants = grants | SessionPermission::INPUT | SessionPermission::POWER;
    }
    if clipboard {
        grants = grants | SessionPermission::CLIPBOARD_TO_HOST | SessionPermission::CLIPBOARD_TO_VIEWER;
    }
    if summary {
        grants = grants | SessionPermission::SYSTEM_SUMMARY;
    }
    grants
}

impl HostTools {
    pub fn new(actor_id: String, target_id: String, input: bool, clipboard: bool) -> Self {
        let binding = SessionPermissionBinding { session_id: Uuid::new_v4(), actor_id, target_id };
        let gate = SessionPermissionGate::new(binding.clone(), grants(input, clipboard, false), None);
        Self { binding, gate, chat: None, summary: false, cached_summary: None }
    }

    pub fn negotiated(&mut self, caps: &SessionCapabilities) {
        self.chat = SessionChat::new(self.binding.session_id, caps);
    }

    pub fn snapshot(&self) -> SessionPermissionSnapshot {
        self.gate.snapshot()
    }

    pub fn event(&self, caps: &SessionCapabilities) -> SessionToolEvent {
        SessionToolEvent::Permissions { snapshot: self.snapshot(), chat: self.chat.is_some(), summary: caps.supports(SessionCapability::SystemSummary) }
    }

    pub fn update(&mut self, input: bool, clipboard: bool, summary: Option<bool>) {
        if let Some(summary) = summary {
            self.summary = summary;
        }
        self.gate.replace(grants(input, clipboard, self.summary));
    }

    pub fn authorize(&self, required: SessionPermission) -> Option<SessionPermissionTicket> {
        self.gate.authorize(required, &self.binding)
    }

    pub fn commit<T>(&self, ticket: &SessionPermissionTicket, required: SessionPermission, effect: impl FnOnce() -> T) -> Option<T> {
        self.gate.perform(ticket, required, effect)
    }

    fn perform<T>(&self, required: SessionPermission, effect: impl FnOnce() -> T) -> Option<T> {
        let ticket = self.gate.authorize(required, &self.binding)?;
        self.gate.perform(&ticket, required, effect)
    }

    pub fn receive_chat(&mut self, message: &Message) -> Result<Option<SessionToolEvent>> {
        let Some(chat) = &mut self.chat else { return Ok(None) };
        let event = chat.receive(message, Instant::now())?;
        if let Some(SessionChatEvent::Text(text)) = event {
            return Ok(self.perform(SessionPermission::CHAT, || SessionToolEvent::Chat(SessionChatEvent::Text(text))));
        }
        Ok(event.map(SessionToolEvent::Chat))
    }

    pub fn command_chat(&mut self, command: HostToolCommand, peer: &PeerHandle) -> Result<Option<SessionToolEvent>> {
        let Some(chat) = &mut self.chat else { return Ok(None) };
        match command {
            HostToolCommand::ChatConsent(allow) => {
                peer.send(&chat.set_consent(allow)?)?;
                Ok(Some(SessionToolEvent::LocalChatConsent(allow)))
            }
            HostToolCommand::ChatText(text) => {
                let required = SessionPermission::CHAT;
                let packet =
                    self.gate.authorize(required, &self.binding).and_then(|ticket| self.gate.perform(&ticket, required, || send_chat(chat, &text, peer)));
                Ok(packet.unwrap_or_else(|| Some(SessionToolEvent::Status("当前会话未开放聊天".into()))))
            }
            HostToolCommand::AllowSummary(_) => unreachable!("handled by the host policy owner"),
        }
    }

    pub fn summary(&mut self, message: &Message, caps: &SessionCapabilities, collect: impl FnOnce() -> SessionSummaryOutcome, peer: &PeerHandle) -> Result<()> {
        if !caps.supports(SessionCapability::SystemSummary) {
            return Ok(());
        }
        let request = SessionSystemSummaryRequest::receive(message, self.binding.session_id, caps)?;
        let required = SessionPermission::SYSTEM_SUMMARY;
        let Some(ticket) = self.gate.authorize(required, &self.binding) else {
            return peer.send(&request.reply(Err(SessionSummaryFailure::Denied))?);
        };
        let facts = self.cached_summary.get_or_insert_with(collect);
        if let Some(result) = self.gate.perform(&ticket, required, || peer.send(&request.reply(facts.clone())?)) {
            result
        } else {
            peer.send(&request.reply(Err(SessionSummaryFailure::Denied))?)
        }
    }
}

#[derive(Default)]
pub(crate) struct ViewerTools {
    mirror: SessionPermissionMirror,
    chat: Option<SessionChat>,
    summary: Option<SessionSystemSummaryQuery>,
}

impl ViewerTools {
    pub fn allowed(&self, permission: SessionPermission) -> bool {
        self.mirror.snapshot().is_some_and(|snapshot| snapshot.permissions().contains(permission))
    }

    pub fn receive(&mut self, message: Message, caps: &SessionCapabilities, peer: &PeerHandle) -> Result<Option<SessionToolEvent>> {
        let result = match message.kind {
            MessageKind::SessionPermissions if caps.supports(SessionCapability::SessionPermissions) => {
                let initial = self.mirror.snapshot().is_none();
                let removed = self.mirror.receive(&message, caps)?;
                let snapshot = self.mirror.snapshot().unwrap();
                if initial {
                    self.chat = SessionChat::new(snapshot.session_id, caps);
                    self.summary = SessionSystemSummaryQuery::new(snapshot.session_id, caps);
                }
                if removed.contains(SessionPermission::CHAT)
                    && let Some(chat) = &mut self.chat
                {
                    chat.reset_consent();
                    peer.send(&chat.set_consent(false)?)?;
                }
                if removed.contains(SessionPermission::SYSTEM_SUMMARY)
                    && let Some(summary) = &mut self.summary
                {
                    summary.cancel();
                }
                Some(SessionToolEvent::Permissions { snapshot, chat: self.chat.is_some(), summary: self.summary.is_some() })
            }
            MessageKind::SessionChat => {
                let allowed = self.allowed(SessionPermission::CHAT);
                match &mut self.chat {
                    Some(chat) => chat
                        .receive(&message, Instant::now())?
                        .filter(|event| allowed || matches!(event, SessionChatEvent::PeerConsent(_)))
                        .map(SessionToolEvent::Chat),
                    None => None,
                }
            }
            MessageKind::SessionSystemSummaryResult => match &mut self.summary {
                Some(summary) => summary.receive(&message, Instant::now())?.map(SessionToolEvent::Summary),
                None => None,
            },
            _ => None,
        };
        Ok(result)
    }

    pub fn command(&mut self, command: SessionToolCommand, peer: &PeerHandle) -> Result<Option<SessionToolEvent>> {
        let now = Instant::now();
        let result = match command {
            SessionToolCommand::ChatConsent(allow) if !allow || self.allowed(SessionPermission::CHAT) => {
                if let Some(chat) = &mut self.chat {
                    peer.send(&chat.set_consent(allow)?)?;
                    Some(SessionToolEvent::LocalChatConsent(allow))
                } else {
                    None
                }
            }
            SessionToolCommand::ChatText(text) if self.allowed(SessionPermission::CHAT) => self.chat.as_mut().and_then(|chat| send_chat(chat, &text, peer)),
            SessionToolCommand::Summary if self.allowed(SessionPermission::SYSTEM_SUMMARY) => {
                if let Some(query) = &mut self.summary
                    && let Some(message) = query.request(Uuid::new_v4(), now)?
                {
                    peer.send(&message)?;
                    Some(SessionToolEvent::Status("等待系统摘要…".into()))
                } else {
                    None
                }
            }
            _ => Some(SessionToolEvent::Status("当前会话未开放此工具".into())),
        };
        Ok(result)
    }

    pub fn deadline(&self) -> Option<Instant> {
        self.summary.as_ref().and_then(SessionSystemSummaryQuery::deadline)
    }

    pub fn expire_summary(&mut self) -> Option<SessionToolEvent> {
        self.summary.as_mut()?.expire(Instant::now()).then(|| SessionToolEvent::Status("系统摘要请求超时".into()))
    }
}

fn send_chat(chat: &mut SessionChat, text: &str, peer: &PeerHandle) -> Option<SessionToolEvent> {
    match chat.send(text, Instant::now()) {
        Ok(Some(message)) => peer.send(&message).err().map(|error| SessionToolEvent::Status(error.to_string())),
        Ok(None) => Some(SessionToolEvent::Status("请等待双方开启聊天，或稍后再发".into())),
        Err(error) => Some(SessionToolEvent::Status(error.to_string())),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::host::{self, FrameSink, HostCommand, HostEvent, HostOptions, HostPlatform};
    use crate::input::InjectOp;
    use crate::keymap::MacModifierMapping;
    use crate::messages::{DesktopActionRequest, DesktopActionResult, DesktopPowerOutcome, RemoteDesktopAction, StreamSettings, VideoStreamState};
    use crate::peer::{self, PeerConfig, PeerEvent};
    use std::time::Duration;
    use tokio::sync::mpsc;

    struct Host {
        power_submissions: usize,
        collections: usize,
        sink: Option<FrameSink>,
    }

    impl HostPlatform for Host {
        fn session_capabilities(&self) -> &[SessionCapability] {
            &[SessionCapability::SessionPermissions, SessionCapability::SystemSummary, SessionCapability::PowerActionOutcome]
        }

        fn session_tool_binding(&self) -> Option<(String, String)> {
            Some(("synthetic-viewer".into(), "synthetic-host".into()))
        }

        fn display_size(&mut self) -> Result<(u32, u32)> {
            Ok((640, 360))
        }

        async fn configure(&mut self, settings: StreamSettings, sink: FrameSink) -> Result<VideoStreamState> {
            self.sink = Some(sink);
            Ok(VideoStreamState { width: 640, height: 360, settings })
        }

        async fn request_key_frame(&mut self) -> Result<()> {
            Ok(())
        }

        async fn set_paused(&mut self, _: bool) -> Result<()> {
            Ok(())
        }

        fn inject(&mut self, _: &[InjectOp]) -> bool {
            true
        }

        fn clipboard_text(&mut self) -> Option<String> {
            None
        }

        fn set_clipboard_text(&mut self, _: &str) -> Result<()> {
            Ok(())
        }

        fn stop(&mut self) {}

        fn supports_desktop_actions(&self) -> bool {
            true
        }

        fn supports_system_action(&self, _: RemoteDesktopAction) -> bool {
            true
        }

        fn desktop_action(&mut self, _: RemoteDesktopAction) -> Result<()> {
            self.power_submissions += 1;
            Ok(())
        }

        fn system_summary(&mut self) -> SessionSummaryOutcome {
            self.collections += 1;
            Ok(crate::session_system_summary::SessionSystemSummary { logical_processors: Some(4), ..Default::default() })
        }
    }

    async fn next(input: &mut mpsc::Receiver<PeerEvent>, kind: MessageKind) -> Message {
        loop {
            match input.recv().await.unwrap() {
                PeerEvent::Message(message) if message.kind == kind => return message,
                PeerEvent::Closed(reason) => panic!("session ended early: {reason}"),
                _ => {}
            }
        }
    }

    #[tokio::test]
    async fn a_view_only_connection_can_request_summary_only_after_local_grant_and_cannot_submit_power() {
        let (left, right) = tokio::io::duplex(8192);
        let (host_peer, incoming) = peer::spawn(left, PeerConfig::default());
        let (viewer, mut replies) = peer::spawn(right, PeerConfig::default());
        let (commands, host_commands) = mpsc::unbounded_channel();
        let (notices, mut events) = mpsc::unbounded_channel();
        let mut host = Host { power_submissions: 0, collections: 0, sink: None };
        let settings = StreamSettings::new(1920, 30, 8);
        let options = HostOptions {
            name: "synthetic".into(),
            device_id: None,
            allow_control: false,
            clipboard: false,
            preferred: settings,
            limit: settings,
            modifiers: MacModifierMapping::Standard,
            preferred_display: None,
        };
        let exchange = async {
            next(&mut replies, MessageKind::Hello).await;
            let mut caps = SessionCapabilities::viewer(
                true,
                &[SessionCapability::SessionPermissions, SessionCapability::SystemSummary, SessionCapability::PowerActionOutcome],
            );
            viewer.send(&caps.initial_offer().unwrap()).unwrap();
            caps.receive(&next(&mut replies, MessageKind::CapabilityOffer).await.payload).unwrap();
            let mut mirror = SessionPermissionMirror::default();
            mirror.receive(&next(&mut replies, MessageKind::SessionPermissions).await, &caps).unwrap();
            let session = mirror.snapshot().unwrap();
            assert_eq!(session.permissions().contains(SessionPermission::POWER), false);

            let mut summary = SessionSystemSummaryQuery::new(session.session_id, &caps).unwrap();
            let query = |summary: &mut SessionSystemSummaryQuery| {
                viewer.send(&summary.request(Uuid::new_v4(), Instant::now()).unwrap().unwrap()).unwrap();
            };
            query(&mut summary);
            let refused = summary.receive(&next(&mut replies, MessageKind::SessionSystemSummaryResult).await, Instant::now()).unwrap();
            assert_eq!(refused, Some(Err(SessionSummaryFailure::Denied)));

            // Wait for the stream so the final action gate, rather than media startup, decides.
            while !matches!(events.recv().await.unwrap(), HostEvent::Streaming(_)) {}
            let power = DesktopActionRequest { id: Uuid::new_v4(), action: RemoteDesktopAction::RestartSystem };
            viewer.send(&Message::json(MessageKind::DesktopActionRequest, &power).unwrap()).unwrap();
            let result: DesktopActionResult = next(&mut replies, MessageKind::DesktopActionResult).await.read_json().unwrap();
            assert_eq!(result.negotiated_power_outcome(&power, &caps), Some(DesktopPowerOutcome::Denied));

            commands.send(HostCommand::Tool(session.session_id, HostToolCommand::AllowSummary(true))).unwrap();
            mirror.receive(&next(&mut replies, MessageKind::SessionPermissions).await, &caps).unwrap();
            query(&mut summary);
            let granted = summary.receive(&next(&mut replies, MessageKind::SessionSystemSummaryResult).await, Instant::now()).unwrap();
            assert_eq!(granted.unwrap().unwrap().logical_processors, Some(4));
            commands.send(HostCommand::Tool(session.session_id, HostToolCommand::AllowSummary(false))).unwrap();
            mirror.receive(&next(&mut replies, MessageKind::SessionPermissions).await, &caps).unwrap();
            query(&mut summary);
            let withdrawn = summary.receive(&next(&mut replies, MessageKind::SessionSystemSummaryResult).await, Instant::now()).unwrap();
            assert_eq!(withdrawn, Some(Err(SessionSummaryFailure::Denied)));
            commands.send(HostCommand::End).unwrap();
        };
        tokio::time::timeout(Duration::from_secs(3), async {
            tokio::join!(
                host::run(host_peer, incoming, &mut host, options, host_commands, |event| {
                    let _ = notices.send(event);
                }),
                exchange
            )
        })
        .await
        .unwrap();
        assert_eq!(host.power_submissions, 0);
        assert_eq!(host.collections, 1);
    }
}
