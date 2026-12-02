use super::account::{AccountSlot, Membership, Snapshot};
use openssl::{memcmp, sha::Sha256};
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::pairing::PairingKey;
use quietdesk_core::relay::{
    RelayCredential, RelayEndpoint, RelayHostConfig, RelayHostRegistration, RelayNodeInspection, RelayPeerAssistMode, RelayTrust, RelayViewerBridge,
    RelayViewerConfig, inspect_relay_node, parse_access_key,
};
use quietdesk_core::tls::{self, SecureStream};
use quietdesk_core::viewer::read_initial_hello;
use quietdesk_core::wire::Message;
use serde::{Deserialize, Deserializer, Serialize};
use std::io;
use std::net::{Ipv4Addr, SocketAddr};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::net::{TcpListener, TcpStream};
use tokio::task::JoinHandle;
use uuid::Uuid;

const REFRESH: Duration = Duration::from_secs(1);

#[derive(Clone)]
pub(super) struct Node {
    pub id: String,
    pub name: String,
    pub endpoint: RelayEndpoint,
    access_key: [u8; 32],
    pin: Option<[u8; 32]>,
}

impl std::fmt::Debug for Node {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("SyncedRelayNode").finish_non_exhaustive()
    }
}

impl Node {
    fn trust(&self) -> RelayTrust {
        self.pin.map_or(RelayTrust::System, RelayTrust::Fingerprint)
    }

    fn credential(&self) -> RelayCredential {
        RelayCredential::AccessKey(self.access_key)
    }

    fn same_transport(&self, other: &Self) -> bool {
        self.id == other.id && self.endpoint == other.endpoint && self.pin == other.pin && memcmp::eq(&self.access_key, &other.access_key)
    }
}

pub(super) fn decode_nodes<'de, D: Deserializer<'de>>(deserializer: D) -> std::result::Result<Vec<Node>, D::Error> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct RelayConfig {
        id: String,
        name: String,
        address: String,
        access_key: String,
        #[serde(default, rename = "certSHA256")]
        fingerprint: Option<String>,
    }
    let configs = Option::<Vec<serde_json::Value>>::deserialize(deserializer)?.unwrap_or_default();
    let mut nodes: Vec<Node> = Vec::new();
    for config in configs.into_iter().take(8) {
        let Ok(config) = serde_json::from_value::<RelayConfig>(config) else { continue };
        let Ok(endpoint) = RelayEndpoint::parse(&config.address) else { continue };
        let Ok(access_key) = parse_access_key(&config.access_key) else { continue };
        let pin = match RelayTrust::from_fingerprint(config.fingerprint.as_deref()) {
            Ok(RelayTrust::System) => None,
            Ok(RelayTrust::Fingerprint(digest)) => Some(digest),
            _ => continue,
        };
        if nodes.iter().any(|node| node.id == config.id || node.endpoint == endpoint) {
            continue;
        }
        nodes.push(Node { id: config.id, name: config.name, endpoint, access_key, pin });
    }
    Ok(nodes)
}

pub(super) fn scope_identity(server: &str, account: Uuid) -> [u8; 32] {
    let mut hash = Sha256::new();
    hash.update(server.as_bytes());
    hash.update(&[0]);
    hash.update(account.hyphenated().to_string().as_bytes());
    hash.finish()
}

pub(super) fn owner_key(storage_key: &[u8; 32]) -> [u8; 32] {
    let mut hash = Sha256::new();
    hash.update(b"QuietDesk Windows synced relay owner v1\0");
    hash.update(storage_key);
    hash.finish()
}

#[derive(Clone, Debug, Eq, PartialEq, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct Reference {
    account: [u8; 32],
    node: String,
    pub device: Uuid,
}

impl Reference {
    pub fn new(account: [u8; 32], node: &Node, device: Uuid) -> Self {
        Self { account, node: node.id.clone(), device }
    }

    pub fn label(&self) -> String {
        format!("relay:{}", self.device.hyphenated())
    }

    pub fn for_device(&self, device: Uuid) -> Self {
        Self { device, ..self.clone() }
    }

    pub fn node<'a>(&self, member: &Membership, snapshot: &'a Snapshot) -> Option<&'a Node> {
        if member.relay_scope() != self.account {
            return None;
        }
        snapshot.relay_configs.iter().find(|node| node.id == self.node)
    }
}

#[derive(Clone)]
struct Selection {
    slot: AccountSlot,
    member: Membership,
    reference: Reference,
    node: Node,
}

fn unavailable() -> DeskError {
    DeskError::invalid("此账号中继节点已不可用，请登录原账号或重新选择节点。")
}

impl Selection {
    fn current(slot: AccountSlot, reference: Reference) -> Result<Self> {
        let snapshot = slot.get().and_then(|account| account.snapshot()).ok_or_else(unavailable)?;
        let member = snapshot.membership().ok_or_else(unavailable)?;
        let node = reference.node(&member, &snapshot).cloned().ok_or_else(unavailable)?;
        Ok(Self { slot, member, reference, node })
    }

    fn valid(&self) -> bool {
        self.slot.get().and_then(|account| account.snapshot()).is_some_and(|status| {
            status.membership().as_ref() == Some(&self.member) && status.relay_configs.iter().any(|current| self.node.same_transport(current))
        })
    }
}

pub(super) async fn probe(slot: AccountSlot, reference: Reference) -> Result<RelayNodeInspection> {
    let selected = Selection::current(slot, reference)?;
    let device = (!selected.reference.device.is_nil()).then_some(selected.reference.device);
    let result = inspect_relay_node(&selected.node.endpoint, &selected.node.credential(), &selected.node.trust(), device).await;
    if selected.valid() { result } else { Err(unavailable()) }
}

#[derive(Clone)]
pub(super) struct Target {
    config: RelayViewerConfig,
    selected: Option<Selection>,
}

impl Target {
    pub fn new(slot: AccountSlot, reference: Reference) -> Result<Self> {
        let selected = Selection::current(slot, reference)?;
        let config = Self::config(selected.node.endpoint.clone(), selected.node.credential(), selected.node.trust(), selected.reference.device);
        Ok(Self { config, selected: Some(selected) })
    }

    pub fn manual(address: &str, access_key: &str, fingerprint: &str, device: &str) -> Result<Self> {
        let endpoint = RelayEndpoint::parse(address.trim())?;
        let credential = RelayCredential::AccessKey(parse_access_key(access_key)?);
        let trust = RelayTrust::from_fingerprint(Some(fingerprint.trim()))?;
        let device =
            Uuid::parse_str(device.trim()).ok().filter(|device| !device.is_nil()).ok_or_else(|| DeskError::invalid("请输入被控端的中继设备标识（UUID）"))?;
        Ok(Self { config: Self::config(endpoint, credential, trust, device), selected: None })
    }

    fn config(endpoint: RelayEndpoint, credential: RelayCredential, trust: RelayTrust, device_id: Uuid) -> RelayViewerConfig {
        RelayViewerConfig { endpoint, credential, device_id, trust, udp_enabled: true, peer_assist: RelayPeerAssistMode::Automatic, on_peer_path: None }
    }

    pub fn label(&self) -> String {
        format!("relay:{}", self.config.device_id)
    }

    pub async fn connect(&self, key: &PairingKey) -> Result<(SecureStream, Message, Connection)> {
        if self.selected.as_ref().is_some_and(|selected| !selected.valid()) {
            return Err(unavailable());
        }
        let bridge = Arc::new(RelayViewerBridge::start(self.config.clone()).await?);
        let label = self
            .selected
            .as_ref()
            .map_or_else(|| format!("手动自托管中继 · {}", self.config.endpoint.address()), |selected| format!("账号自托管中继 · {}", selected.node.name));
        let connection = Connection { selected: self.selected.clone(), bridge, label };
        let connect = async {
            let tcp = connection.bridge.connect_tcp().await?;
            let mut stream = tls::connect_on(tcp, key).await?;
            let hello = read_initial_hello(&mut stream).await?;
            if connection.selected.as_ref().is_some_and(|selected| !selected.valid()) {
                return Err(unavailable());
            }
            Ok((stream, hello))
        };
        let (stream, hello) = tokio::select! {
            result = connect => result?,
            () = connection.withdrawn() => return Err(unavailable()),
        };
        Ok((stream, hello, connection))
    }
}

pub(super) struct Connection {
    selected: Option<Selection>,
    pub bridge: Arc<RelayViewerBridge>,
    pub label: String,
}

impl Connection {
    pub async fn withdrawn(&self) {
        let Some(selected) = &self.selected else {
            return std::future::pending().await;
        };
        while selected.valid() {
            tokio::time::sleep(REFRESH).await;
        }
        self.bridge.stop();
    }
}

struct Registration {
    member: Membership,
    node: Node,
    relay: Arc<RelayHostRegistration>,
}

impl Registration {
    fn valid(&self, member: &Membership, nodes: &[Node]) -> bool {
        &self.member == member && nodes.iter().any(|node| node.same_transport(&self.node))
    }
}

impl Drop for Registration {
    fn drop(&mut self) {
        self.relay.stop();
    }
}

pub(super) struct HostRelay {
    slot: AccountSlot,
    listener: TcpListener,
    active: Arc<Mutex<Vec<Registration>>>,
    task: JoinHandle<()>,
}

impl HostRelay {
    pub async fn open(slot: AccountSlot, device: Uuid, share_port: u16) -> io::Result<Self> {
        let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).await?;
        let port = listener.local_addr()?.port();
        let active = Arc::new(Mutex::new(Vec::new()));
        let task = tokio::spawn(reconcile(slot.clone(), device, share_port, port, active.clone()));
        Ok(Self { slot, listener, active, task })
    }

    pub async fn accept(&self) -> io::Result<TcpStream> {
        Ok(self.listener.accept().await?.0)
    }

    pub fn registration_for(&self, peer: SocketAddr) -> Option<Arc<RelayHostRegistration>> {
        let snapshot = self.slot.get()?.snapshot()?;
        let member = snapshot.membership()?;
        self.active
            .lock()
            .unwrap()
            .iter()
            .find(|entry| entry.relay.owns_local_endpoint(peer) && entry.valid(&member, &snapshot.relay_configs))
            .map(|entry| entry.relay.clone())
    }
}

impl Drop for HostRelay {
    fn drop(&mut self) {
        self.task.abort();
        self.active.lock().unwrap().clear();
    }
}

async fn reconcile(slot: AccountSlot, device: Uuid, share_port: u16, port: u16, active: Arc<Mutex<Vec<Registration>>>) {
    let mut ticks = tokio::time::interval(REFRESH);
    ticks.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
    loop {
        ticks.tick().await;
        let current = slot.get().and_then(|account| account.snapshot().map(|snapshot| (snapshot, account.synced_relay_owner())));
        let mut registrations = active.lock().unwrap();
        let Some((snapshot, owner_key)) = current.filter(|_| slot.synced_relay_enabled() && slot.sharing_on(share_port)) else {
            registrations.clear();
            continue;
        };
        let Some(member) = snapshot.membership() else {
            registrations.clear();
            continue;
        };
        registrations.retain(|entry| entry.valid(&member, &snapshot.relay_configs));
        for node in &snapshot.relay_configs {
            if registrations.iter().any(|entry| entry.node.id == node.id) {
                continue;
            }
            let relay = RelayHostRegistration::start(RelayHostConfig {
                endpoint: node.endpoint.clone(),
                credential: node.credential(),
                device_id: device,
                owner_key,
                local_port: port,
                trust: node.trust(),
                peer_assist: RelayPeerAssistMode::Automatic,
                on_status: None,
                on_peer_path: None,
            });
            registrations.push(Registration { member: member.clone(), node: node.clone(), relay: Arc::new(relay) });
        }
    }
}

/// Checks the signed account snapshot and native pairing path using disposable loopback services.
pub fn verify_relay_sync(manifest: &str, password: &str, withdraw_config: impl FnOnce() -> std::result::Result<(), String>) -> std::result::Result<(), String> {
    use super::account::{Account, ShareState};
    use super::app::{HostActivity, HostNotice, network_runtime, serve_host_with_account};
    use quietdesk_core::account::AccountBridge;
    use quietdesk_core::host::HostOptions;
    use quietdesk_core::keymap::MacModifierMapping;
    use quietdesk_core::messages::{Hello, StreamSettings};
    use serde_json::json;
    use tokio::sync::mpsc;

    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Fixture {
        origin: String,
        fingerprint: String,
        username: String,
        endpoint: String,
        #[serde(rename = "certSHA256")]
        pin: String,
    }

    let fixture: Fixture = serde_json::from_str(manifest).map_err(|_| "invalid relay sync fixture manifest")?;
    let endpoint = RelayEndpoint::parse(&fixture.endpoint).map_err(|error| error.to_string())?;
    if !fixture.origin.starts_with("https://127.0.0.1:") || endpoint.host != "127.0.0.1" {
        return Err("relay sync check requires isolated loopback services".into());
    }
    let pin = RelayTrust::from_fingerprint(Some(&fixture.pin)).map_err(|error| error.to_string())?;
    let root = std::env::temp_dir().join(format!("QuietDesk-RelaySyncCheck-{}", Uuid::new_v4()));
    let result = network_runtime().block_on(async {
        let device = Uuid::new_v4();
        let login = |role: &'static str, native_id| {
            let root = &root;
            let fixture = &fixture;
            async move {
                let key = *PairingKey::generate().map_err(|error| error.to_string())?.bytes();
                let account = Account::new_in(root.join(role), key, format!("Synthetic {role}"), "", false, ShareState::default(), native_id)
                    .map_err(|_| "could not start isolated account helper")?;
                account
                    .request("account.server.set", json!({"url":fixture.origin,"fingerprint":fixture.fingerprint}))
                    .map_err(|_| "could not pin fixture account service")?;
                account
                    .request("account.login.password", json!({"username":fixture.username,"password":password}))
                    .map_err(|_| "could not log in to fixture account")?;
                account.wake();
                let status = tokio::time::timeout(Duration::from_secs(25), async {
                    loop {
                        if let Some(status) = account.snapshot()
                            && status.membership().is_some()
                            && status.relay_configs.len() == 1
                        {
                            break status;
                        }
                        tokio::time::sleep(Duration::from_millis(100)).await;
                    }
                })
                .await;
                if let Ok(status) = status {
                    Ok::<_, String>((account, status))
                } else {
                    account.stop();
                    Err(format!("{role} did not receive the signed relay configuration"))
                }
            }
        };
        let (host, host_status) = login("host", Some(device)).await?;
        let (viewer, status) = match login("viewer", None).await {
            Ok(value) => value,
            Err(error) => {
                host.stop();
                return Err(error);
            }
        };
        let checked = async {
            let node = &status.relay_configs[0];
            let pin_matches = matches!((node.trust(), pin), (RelayTrust::Fingerprint(left), RelayTrust::Fingerprint(right)) if left == right);
            if node.endpoint != endpoint || !pin_matches {
                return Err("signed relay configuration did not match the fixture address and certificate".into());
            }
            let member = status.membership().ok_or("missing signed-in membership")?;
            let reference = Reference::new(member.relay_scope(), node, device);
            let viewer_slot = AccountSlot::fixture(viewer.clone());
            let host_slot = AccountSlot::fixture(host.clone());
            if probe(viewer_slot.clone(), reference.clone()).await.map_err(|error| error.to_string())?.device_online != Some(false) {
                return Err("relay reported a registration before native opt-in and sharing".into());
            }
            let mut incorrect_pin = node.pin.unwrap_or_default();
            incorrect_pin[0] ^= 1;
            if inspect_relay_node(&node.endpoint, &node.credential(), &RelayTrust::Fingerprint(incorrect_pin), Some(device)).await.is_ok() {
                return Err("relay accepted a different leaf certificate pin".into());
            }
            host_slot.set_synced_relay_enabled(true);
            let pairing = PairingKey::generate().map_err(|error| error.to_string())?;
            let (commands, queue) = mpsc::unbounded_channel();
            let (events, mut event) = mpsc::unbounded_channel();
            let options = HostOptions {
                name: "Synthetic Windows synced relay host".into(),
                device_id: Some(device),
                allow_control: false,
                clipboard: false,
                preferred: StreamSettings::new(1280, 30, 3),
                limit: StreamSettings::new(1280, 30, 3),
                modifiers: MacModifierMapping::CommandAsControl,
                preferred_display: None,
            };
            let activity = Arc::new(HostActivity::default());
            let host_task = tokio::spawn(serve_host_with_account(
                0,
                Some(pairing.clone()),
                Arc::new(Mutex::new(options)),
                queue,
                activity.clone(),
                host_slot.clone(),
                None,
                move |notice| {
                    let _ = events.send(notice);
                },
            ));
            let transfer = async {
                let Some(HostNotice::Listening(listener)) = event.recv().await else {
                    return Err("Windows did not start sharing".into());
                };
                let port = listener.local_addr().map_err(|error| error.to_string())?.port();
                drop(listener);
                host_slot.share(ShareState { sharing: true, port, udp: false, lan: Vec::new() });
                loop {
                    let state = probe(viewer_slot.clone(), reference.clone()).await.map_err(|error| error.to_string())?;
                    if state.device_online == Some(true) {
                        break;
                    }
                    tokio::time::sleep(Duration::from_millis(150)).await;
                }
                let target = Target::new(viewer_slot.clone(), reference).map_err(|error| error.to_string())?;
                let access_only = RelayViewerBridge::start(target.config.clone()).await.map_err(|error| error.to_string())?;
                let raw = access_only.connect_tcp().await.map_err(|error| error.to_string())?;
                if quietdesk_core::account_exchange::request_account(raw, &viewer, host_status.device.uuid).await.is_ok() {
                    return Err("access-key relay accepted an account exchange".into());
                }
                drop(access_only);
                let bad_pairing = PairingKey::generate().map_err(|error| error.to_string())?;
                if target.connect(&bad_pairing).await.is_ok() {
                    return Err("relay access key bypassed Windows pairing-code admission".into());
                }
                let (mut stream, message, live) = target.connect(&pairing).await.map_err(|error| error.to_string())?;
                let hello: Hello = message.read_json().map_err(|error| error.to_string())?;
                if !activity.connected() || hello.device_id != Some(device) {
                    return Err("the paired stream did not enter the expected Windows host".into());
                }
                withdraw_config()?;
                live.withdrawn().await;
                if !matches!(target.connect(&pairing).await, Err(DeskError::Invalid(_))) {
                    return Err("old connection reference survived config deletion".into());
                }
                // The real relay must close the paired circuit after live removal.
                while let Ok(Some(_)) = quietdesk_core::wire::read_message(&mut stream).await {}
                Ok(())
            };
            let outcome = tokio::time::timeout(Duration::from_secs(55), transfer).await;
            drop(commands);
            let _ = host_task.await;
            outcome.map_err(|_| "relay sync session or withdrawal timed out")?
        }
        .await;
        viewer.stop();
        host.stop();
        checked
    });
    let _ = std::fs::remove_dir_all(root);
    result
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn manual_relay_uses_the_supplied_leaf_pin_and_target_without_an_account() {
        let key = "73".repeat(32);
        let pin = "5a".repeat(32);
        let device = Uuid::new_v4();
        let address = "tls://127.0.0.1:19443";
        let target = Target::manual(address, &key, &pin, &device.to_string()).unwrap();
        assert!(target.selected.is_none());
        assert_eq!(target.config.device_id, device);
        assert!(matches!(target.config.trust, RelayTrust::Fingerprint(digest) if digest == [0x5a; 32]));
        assert!(Target::manual(address, &key, "incomplete", &device.to_string()).is_err());
        assert!(Target::manual(address, &key, &pin, &Uuid::nil().to_string()).is_err());
    }

    #[tokio::test]
    async fn manual_relay_rejects_a_different_leaf_before_sending_credentials() {
        use openssl::asn1::Asn1Time;
        use openssl::hash::MessageDigest;
        use openssl::pkey::PKey;
        use openssl::rsa::Rsa;
        use openssl::ssl::{SslAcceptor, SslMethod};
        use openssl::x509::{X509, X509NameBuilder};
        use std::io::Read;

        let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).await.unwrap();
        let address = format!("tls://{}", listener.local_addr().unwrap());
        let key = PKey::from_rsa(Rsa::generate(2048).unwrap()).unwrap();
        let mut name = X509NameBuilder::new().unwrap();
        name.append_entry_by_text("CN", "SYNTHETIC").unwrap();
        let name = name.build();
        let mut cert = X509::builder().unwrap();
        cert.set_subject_name(&name).unwrap();
        cert.set_issuer_name(&name).unwrap();
        cert.set_pubkey(&key).unwrap();
        cert.set_not_before(&Asn1Time::days_from_now(0).unwrap()).unwrap();
        cert.set_not_after(&Asn1Time::days_from_now(1).unwrap()).unwrap();
        cert.sign(&key, MessageDigest::sha256()).unwrap();
        let mut acceptor = SslAcceptor::mozilla_intermediate_v5(SslMethod::tls()).unwrap();
        acceptor.set_private_key(&key).unwrap();
        acceptor.set_certificate(&cert.build()).unwrap();
        acceptor.set_num_tickets(0).unwrap();
        let acceptor = acceptor.build();

        let target = Target::manual(&address, &"73".repeat(32), &"5a".repeat(32), &Uuid::new_v4().to_string()).unwrap();
        let pairing = PairingKey::generate().unwrap();
        let peer = async {
            let (tcp, _) = listener.accept().await.unwrap();
            let tcp = tcp.into_std().unwrap();
            tokio::task::spawn_blocking(move || {
                tcp.set_nonblocking(false).unwrap();
                tcp.set_read_timeout(Some(Duration::from_secs(3))).unwrap();
                let mut stream = acceptor.accept(tcp).unwrap();
                assert!(!matches!(stream.read(&mut [0]), Ok(n) if n > 0));
            })
            .await
            .unwrap();
        };
        let (result, ()) = tokio::time::timeout(Duration::from_secs(8), async { tokio::join!(target.connect(&pairing), peer) }).await.unwrap();
        assert!(matches!(result, Err(DeskError::Pairing(reason)) if reason.contains("指纹")));
    }

    #[test]
    fn missing_config_field_and_invalid_pin_keep_relay_unavailable() {
        assert!(super::super::account_lines::verification_snapshot().relay_configs.is_empty());
        #[derive(Deserialize)]
        struct Configs(#[serde(deserialize_with = "decode_nodes")] Vec<Node>);
        let key = "73".repeat(32);
        let configs: Configs = serde_json::from_value(json!([
            {"id":"invalid", "name":"Bad pin", "address":"tls://relay.example:443", "accessKey":key, "certSHA256":"malformed"},
            {"id":"valid", "name":"Public CA", "address":"tls://relay.example:443", "accessKey":key}
        ]))
        .unwrap();
        assert_eq!(configs.0.len(), 1);
        assert!(matches!(configs.0[0].trust(), RelayTrust::System));
        assert!(!format!("{:?}", configs.0).contains(&key));
    }

    #[test]
    fn saved_reference_rechecks_account_and_current_node_without_storing_access_key() {
        let mut status = super::super::account_lines::verification_snapshot();
        let member = status.membership().unwrap();
        let node = Node {
            id: "rc_fixtureNode".into(),
            name: "Fixture".into(),
            endpoint: RelayEndpoint::parse("tls://relay.example:443").unwrap(),
            access_key: [0x73; 32],
            pin: Some([0x5a; 32]),
        };
        let reference = Reference::new(member.relay_scope(), &node, Uuid::new_v4());
        status.relay_configs.push(node);
        assert!(reference.node(&member, &status).is_some());
        let serialized = serde_json::to_value(&reference).unwrap();
        let fields = serialized.as_object().unwrap();
        assert_eq!(fields.len(), 3);
        assert!(fields.contains_key("account") && fields.contains_key("node") && fields.contains_key("device"));
        status.account.as_mut().unwrap().id = Uuid::new_v4();
        assert!(reference.node(&status.membership().unwrap(), &status).is_none());
        status.relay_configs.clear();
        assert!(reference.node(&member, &status).is_none());
    }
}
