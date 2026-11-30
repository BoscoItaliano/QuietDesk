use super::MobileHostInstance;
use crate::account_bridge::{self, AccountState, Kernel};
use crate::account_session::{IDSession, RouteKind};
use quietdesk_core::account::{
    AccountBridge, AccountBridgeError, AccountCredential, DecisionAction, ExchangeDecision,
    ExchangeMode, SessionId,
};
use quietdesk_core::account_exchange::{self, ExchangeError, HostExchangeResult};
use quietdesk_core::pairing::PairingKey;
use quietdesk_core::tls::{Acceptor, CredentialScope};
use serde_json::{Value, json};
use std::collections::{HashMap, VecDeque};
use std::net::IpAddr;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::net::TcpStream;
use tokio::sync::{oneshot, watch};
use tokio::time::Instant;
use uuid::Uuid;

const MAX_CREDENTIALS: usize = 256;
const MAX_LIFETIME_MS: u64 = 12 * 60 * 60 * 1000;

#[derive(Default)]
pub(super) struct Accounts {
    entries: Mutex<HashMap<Uuid, Arc<Grant>>>,
    approvals: Mutex<HashMap<Uuid, oneshot::Sender<bool>>>,
}

impl Accounts {
    pub(super) fn lookup(&self, id: Uuid) -> Option<Arc<Grant>> {
        self.entries
            .lock()
            .unwrap()
            .get(&id)
            .filter(|grant| grant.valid())
            .cloned()
    }

    pub(super) fn prune(&self) {
        self.entries
            .lock()
            .unwrap()
            .retain(|_, grant| grant.valid());
    }

    pub(super) fn decide(&self, id: Uuid, allow: bool) -> bool {
        self.approvals
            .lock()
            .unwrap()
            .remove(&id)
            .is_some_and(|decision| decision.send(allow).is_ok())
    }
}

struct Permission {
    states: watch::Receiver<AccountState>,
    peer: Uuid,
    access: Access,
}

enum Access {
    Account {
        epoch: u64,
        cutoff: i64,
        listed: bool,
    },
    Code {
        owner: (Uuid, u64),
        session: SessionId,
    },
}

impl Permission {
    fn new(states: watch::Receiver<AccountState>, peer: Uuid) -> Option<Self> {
        let (epoch, cutoff, listed) = {
            let state = states.borrow();
            (
                state.host_epoch()?,
                state.revocation_cutoff(peer),
                state.lists(peer),
            )
        };
        Some(Self {
            states,
            peer,
            access: Access::Account {
                epoch,
                cutoff,
                listed,
            },
        })
    }

    fn code(states: watch::Receiver<AccountState>, peer: Uuid, session: SessionId) -> Option<Self> {
        let owner = states.borrow().owner()?;
        let permission = Self {
            states,
            peer,
            access: Access::Code { owner, session },
        };
        let allowed = permission.valid_in(&permission.states.borrow());
        allowed.then_some(permission)
    }

    fn valid_in(&self, state: &AccountState) -> bool {
        match &self.access {
            Access::Account {
                epoch,
                cutoff,
                listed,
            } => {
                state.host_epoch() == Some(*epoch)
                    && state.revocation_cutoff(self.peer) <= *cutoff
                    && (!listed || state.lists(self.peer))
            }
            Access::Code { owner, session } => {
                state.owner() == Some(*owner) && state.id_sharing() && !state.ended(session)
            }
        }
    }

    async fn invalidated(&self) {
        let mut states = self.states.clone();
        let _ = states.wait_for(|state| !self.valid_in(state)).await;
    }
}

pub(super) struct Grant {
    pub(super) id: Uuid,
    pub(super) acceptor: Acceptor,
    pub(super) scope: CredentialScope,
    pub(super) peer_name: String,
    permission: Permission,
    expiry: Instant,
    code_route: Option<(Arc<Kernel>, RouteKind)>,
    code_started: AtomicBool,
}

impl Grant {
    pub(super) fn peer(&self) -> Uuid {
        self.permission.peer
    }

    pub(super) fn valid(&self) -> bool {
        Instant::now() < self.expiry && self.permission.valid_in(&self.permission.states.borrow())
    }

    pub(super) fn is_id(&self) -> bool {
        self.code_route.is_some()
    }

    pub(super) async fn begin_id(
        &self,
        route: Option<RouteKind>,
    ) -> quietdesk_core::error::Result<Option<IDSession>> {
        let (Some((kernel, expected)), Access::Code { owner, session }) =
            (&self.code_route, &self.permission.access)
        else {
            return Ok(None);
        };
        if route != Some(*expected) {
            return Err(quietdesk_core::DeskError::invalid(
                "设备 ID 会话线路与授权不匹配",
            ));
        }
        if self.code_started.swap(true, Ordering::AcqRel) {
            return Err(quietdesk_core::DeskError::invalid("本次设备 ID 授权已使用"));
        }
        let mut lease = IDSession::new(kernel.clone(), session.clone(), *owner);
        lease.begin("host", *expected).await?;
        Ok(Some(lease))
    }

    pub(super) async fn invalidated(&self) {
        tokio::select! {
            _ = tokio::time::sleep_until(self.expiry) => {},
            _ = self.permission.invalidated() => {},
        }
    }
}

struct TimedBridge {
    kernel: Arc<Kernel>,
    step_started: Mutex<Instant>,
}

impl AccountBridge for TimedBridge {
    fn request(&self, operation: &str, params: Value) -> Result<Value, AccountBridgeError> {
        if operation == "qdax.host.step" {
            *self.step_started.lock().unwrap() = Instant::now();
        }
        self.kernel.request(operation, params)
    }
}

struct PendingApproval<'a> {
    instance: &'a MobileHostInstance,
    id: Uuid,
}

impl Drop for PendingApproval<'_> {
    fn drop(&mut self) {
        self.instance
            .accounts
            .approvals
            .lock()
            .unwrap()
            .remove(&self.id);
        self.instance
            .emit(json!({ "event": "accountApprovalDismissed", "id": self.id }));
    }
}

async fn confirm(
    instance: &MobileHostInstance,
    decision: &ExchangeDecision,
    permission: &Permission,
) -> bool {
    let id = Uuid::new_v4();
    let (respond, answer) = oneshot::channel();
    instance
        .accounts
        .approvals
        .lock()
        .unwrap()
        .insert(id, respond);
    let _pending = PendingApproval { instance, id };
    let mut event = json!({
        "event": "accountApproval",
        "id": id,
        "viewerId": decision.peer.device.uuid,
        "deviceId": decision.peer.device.nid,
        "deviceName": decision.peer.device.name,
        "mode": decision.mode,
        "account": decision.peer.account,
    });
    if let (Access::Code { session, .. }, Some(account_id)) =
        (&permission.access, decision.peer.account_id)
    {
        event["visitor"] = json!({
            "accountID": account_id,
            "deviceID": decision.peer.device.nid,
            "session": session,
        });
    }
    instance.emit(event);
    tokio::select! {
        reply = answer => reply.unwrap_or(false),
        _ = permission.invalidated() => false,
    }
}

struct Registration<'a> {
    accounts: &'a Accounts,
    tentative: Option<Uuid>,
}

impl Drop for Registration<'_> {
    fn drop(&mut self) {
        if let Some(id) = self.tentative {
            self.accounts.entries.lock().unwrap().remove(&id);
        }
    }
}

pub(super) async fn serve(
    instance: Arc<MobileHostInstance>,
    stream: TcpStream,
    route: Option<RouteKind>,
) {
    let Ok(kernel) = account_bridge::active() else {
        return;
    };
    let bridge = TimedBridge {
        kernel,
        step_started: Mutex::new(Instant::now()),
    };
    let mut registration = Registration {
        accounts: &instance.accounts,
        tentative: None,
    };
    let result = account_exchange::serve(stream, &bridge, |decision| {
        let registration = &mut registration;
        let instance = &instance;
        let bridge = &bridge;
        async move {
            let elapsed_from = *bridge.step_started.lock().unwrap();
            let Some(expiry) = decision
                .expires_in_ms
                .filter(|duration| (1..=MAX_LIFETIME_MS).contains(duration))
                .map(|duration| elapsed_from + Duration::from_millis(duration))
            else {
                return Err(ExchangeError::InvalidReply);
            };
            let _ = bridge.kernel.refresh_state();
            let peer = decision.peer.device.uuid;
            let (permission, code_route) =
                match (decision.mode, decision.scope, decision.session.clone()) {
                    (ExchangeMode::Account, CredentialScope::Full, None) => {
                        (Permission::new(bridge.kernel.states(), peer), None)
                    }
                    (ExchangeMode::Code, CredentialScope::Desktop, Some(session))
                        if decision.peer.account_id.is_some() =>
                    {
                        let Some(route) = route else { return Ok(None) };
                        (
                            Permission::code(bridge.kernel.states(), peer, session),
                            Some((bridge.kernel.clone(), route)),
                        )
                    }
                    _ => return Err(ExchangeError::InvalidReply),
                };
            let Some(permission) = permission else {
                return Ok(None);
            };
            if decision.action == DecisionAction::Confirm
                && !confirm(instance, &decision, &permission).await
            {
                return Ok(None);
            }
            if expiry <= Instant::now() || !permission.valid_in(&permission.states.borrow()) {
                return Ok(None);
            }
            let id = Uuid::new_v4();
            let key = PairingKey::generate().map_err(|_| ExchangeError::InvalidReply)?;
            let acceptor =
                Acceptor::new_trusted(id, &key).map_err(|_| ExchangeError::InvalidReply)?;
            let mut entries = registration.accounts.entries.lock().unwrap();
            if entries.len() >= MAX_CREDENTIALS {
                return Ok(None);
            }
            entries.insert(
                id,
                Arc::new(Grant {
                    id,
                    acceptor,
                    scope: decision.scope,
                    peer_name: decision.peer.device.name,
                    permission,
                    expiry,
                    code_route,
                    code_started: AtomicBool::new(false),
                }),
            );
            registration.tentative = Some(id);
            Ok(Some(AccountCredential {
                id,
                key,
                scope: decision.scope,
                exp: decision.exp,
                persistent: false,
            }))
        }
    })
    .await;
    if matches!(result, Ok(HostExchangeResult::Approved)) {
        registration.tentative = None;
    }
}

#[derive(Default)]
pub(super) struct Admission {
    sources: HashMap<IpAddr, VecDeque<Instant>>,
}

impl Admission {
    pub(super) fn allow(&mut self, source: IpAddr, now: Instant) -> bool {
        let window = Duration::from_secs(10);
        self.sources.retain(|_, attempts| {
            while attempts
                .front()
                .is_some_and(|at| now.duration_since(*at) >= window)
            {
                attempts.pop_front();
            }
            !attempts.is_empty()
        });
        if self.sources.len() >= 256 && !self.sources.contains_key(&source) {
            return false;
        }
        let attempts = self.sources.entry(source).or_default();
        if attempts.len() >= 3 {
            return false;
        }
        attempts.push_back(now);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn account_exchange_limit_expires_per_source() {
        let mut admission = Admission::default();
        let source = "192.0.2.2".parse().unwrap();
        let other = "192.0.2.3".parse().unwrap();
        let now = Instant::now();
        for _ in 0..3 {
            assert!(admission.allow(source, now));
        }
        assert!(!admission.allow(source, now + Duration::from_secs(9)));
        assert!(admission.allow(other, now));
        assert!(admission.allow(source, now + Duration::from_secs(10)));
    }

    #[tokio::test]
    async fn missing_offline_peer_keeps_permission_until_expiry_or_explicit_revocation() {
        let account = Uuid::new_v4();
        let peer = Uuid::new_v4();
        let signed_in = |revoked| {
            serde_json::from_value::<AccountState>(json!({
                "rev": 2, "phase": "loggedIn", "account": { "id": account },
                "settings": { "accountDirect": true }, "revoked": revoked
            }))
            .unwrap()
        };
        let (updates, states) = watch::channel(signed_in(vec![]));
        let permission = Permission::new(states.clone(), peer).unwrap();
        assert!(permission.valid_in(&states.borrow()));

        let id = Uuid::new_v4();
        let expired = Grant {
            id,
            acceptor: Acceptor::new_trusted(id, &PairingKey::generate().unwrap()).unwrap(),
            scope: CredentialScope::Full,
            peer_name: "Synthetic offline peer".into(),
            permission,
            expiry: Instant::now(),
            code_route: None,
            code_started: AtomicBool::new(false),
        };
        assert!(!expired.valid());
        expired.invalidated().await;
        assert!(expired.permission.valid_in(&states.borrow()));

        updates.send(signed_in(vec![peer])).unwrap();
        expired.permission.invalidated().await;
        assert!(!expired.permission.valid_in(&states.borrow()));
    }

    #[tokio::test]
    async fn a_second_revocation_invalidates_a_grant_even_if_the_peer_rejoins_before_polling() {
        let account = Uuid::new_v4();
        let peer = Uuid::new_v4();
        let snapshot = |cutoff| {
            serde_json::from_value::<AccountState>(json!({
                "rev": cutoff, "phase": "loggedIn", "account": { "id": account },
                "devices": [{ "uuid": peer, "nid": 123456789 }],
                "settings": { "accountDirect": true },
                "revoked": [peer], "revokedAt": { (peer.to_string()): cutoff }
            }))
            .unwrap()
        };
        let (updates, states) = watch::channel(snapshot(100));
        let old = Permission::new(states.clone(), peer).unwrap();
        assert!(old.valid_in(&states.borrow()));
        updates.send(snapshot(200)).unwrap();
        old.invalidated().await;
        assert!(!old.valid_in(&states.borrow()));
        assert!(
            Permission::new(states.clone(), peer)
                .unwrap()
                .valid_in(&states.borrow())
        );
    }
}
