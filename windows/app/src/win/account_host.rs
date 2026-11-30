use super::account::{Account, AccountSlot, Membership};
use quietdesk_core::PairingKey;
use quietdesk_core::account::{AccountBridge, AccountBridgeError, AccountCredential, DecisionAction, ExchangeMode};
use quietdesk_core::account_exchange::{self, ExchangeError};
use quietdesk_core::error::{DeskError, Result};
use quietdesk_core::tls::CredentialScope;
use serde_json::Value;
use std::collections::{HashMap, VecDeque};
use std::net::IpAddr;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::net::TcpStream;
use tokio::sync::oneshot;
use tokio::time::Instant;
use uuid::Uuid;

const MAX_GRANT_MS: u64 = 12 * 60 * 60 * 1000;

pub struct Approval {
    pub name: String,
    pub nid: String,
    pub reply: oneshot::Sender<bool>,
}

impl std::fmt::Debug for Approval {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("AccountApproval").finish_non_exhaustive()
    }
}

struct Grant {
    credential: AccountCredential,
    account: Account,
    membership: Membership,
    peer: Uuid,
    cutoff: i64,
    epoch: u64,
    deadline: Instant,
}

struct PendingGrant<'a> {
    grants: &'a Mutex<Vec<Grant>>,
    id: Option<Uuid>,
}

impl Drop for PendingGrant<'_> {
    fn drop(&mut self) {
        if let Some(id) = self.id {
            self.grants.lock().unwrap().retain(|grant| grant.credential.id != id);
        }
    }
}

struct TimedBridge<'a> {
    account: &'a Account,
    host_step: Mutex<Instant>,
}

impl AccountBridge for TimedBridge<'_> {
    fn request(&self, operation: &str, params: Value) -> std::result::Result<Value, AccountBridgeError> {
        if operation == "qdax.host.step" {
            *self.host_step.lock().unwrap() = Instant::now();
        }
        self.account.request(operation, params)
    }
}

#[derive(Clone)]
pub(super) struct Host {
    slot: AccountSlot,
    grants: Arc<Mutex<Vec<Grant>>>,
    attempts: Arc<Mutex<HashMap<IpAddr, VecDeque<Instant>>>>,
}

impl Host {
    pub fn new(slot: AccountSlot) -> Self {
        Self { slot, grants: Arc::default(), attempts: Arc::default() }
    }

    pub fn lookup(&self, id: Uuid) -> Option<PairingKey> {
        let mut grants = self.grants.lock().unwrap();
        grants.retain(valid);
        grants.iter().find(|grant| grant.credential.id == id).map(|grant| grant.credential.key.clone())
    }

    fn admit(&self, source: IpAddr) -> bool {
        let now = Instant::now();
        let window = Duration::from_secs(10);
        let mut sources = self.attempts.lock().unwrap();
        sources.retain(|_, attempts| {
            attempts.retain(|time| now.duration_since(*time) < window);
            !attempts.is_empty()
        });
        if sources.len() >= 128 && !sources.contains_key(&source) {
            return false;
        }
        let attempts = sources.entry(source).or_default();
        if attempts.len() >= 3 {
            return false;
        }
        attempts.push_back(now);
        true
    }

    pub async fn exchange(&self, tcp: TcpStream, notify: impl Fn(Approval)) -> Result<()> {
        if !self.admit(tcp.peer_addr()?.ip()) {
            return Err(DeskError::invalid("账号连接请求过于频繁"));
        }
        let account = self.slot.get().ok_or_else(|| DeskError::invalid("本机未登录账号"))?;
        let state = account.snapshot().ok_or_else(|| DeskError::invalid("本机未登录账号"))?;
        let membership = state.membership().ok_or_else(|| DeskError::invalid("本机未登录账号"))?;
        let epoch = account.host_epoch();
        let mut pending = PendingGrant { grants: &self.grants, id: None };
        let issued_id = &mut pending.id;
        let callback_account = account.clone();
        let bridge = TimedBridge { account: &account, host_step: Mutex::new(Instant::now()) };
        let exchange_clock = &bridge.host_step;
        let exchanged = account_exchange::serve(tcp, &bridge, |decision| async move {
            let Some(ms) = decision.expires_in_ms.filter(|ms| (1..=MAX_GRANT_MS).contains(ms)) else {
                return Ok(None);
            };
            let deadline = *exchange_clock.lock().unwrap() + Duration::from_millis(ms);
            if decision.mode != ExchangeMode::Account || !decision.peer.same_account || decision.scope != CredentialScope::Full {
                return Ok(None);
            }
            if decision.action == DecisionAction::Confirm {
                let (reply, answer) = oneshot::channel();
                notify(Approval { name: decision.peer.device.name.clone(), nid: decision.peer.device.nid.grouped(), reply });
                if answer.await != Ok(true) {
                    return Ok(None);
                }
            }
            let peer = decision.peer.device.uuid;
            let mut grants = self.grants.lock().unwrap();
            grants.retain(valid);
            let grant = Grant {
                credential: AccountCredential {
                    id: Uuid::new_v4(),
                    key: PairingKey::generate().map_err(|_| ExchangeError::InvalidReply)?,
                    scope: decision.scope,
                    exp: decision.exp,
                    persistent: false,
                },
                account: callback_account,
                membership,
                peer,
                cutoff: state.revocation_cutoff(peer),
                epoch,
                deadline,
            };
            if !valid(&grant) || grants.len() >= 128 {
                return Ok(None);
            }
            let credential = grant.credential.clone();
            *issued_id = Some(credential.id);
            grants.push(grant);
            Ok(Some(credential))
        })
        .await;
        if matches!(exchanged, Ok(account_exchange::HostExchangeResult::Approved)) {
            pending.id = None;
        }
        exchanged.map(|_| ()).map_err(|_| DeskError::invalid("账号握手失败"))
    }
}

fn valid(grant: &Grant) -> bool {
    grant.deadline > Instant::now()
        && grant.epoch == grant.account.host_epoch()
        && grant.account.snapshot().is_some_and(|state| {
            state.settings.account_direct && state.membership().as_ref() == Some(&grant.membership) && state.revocation_cutoff(grant.peer) <= grant.cutoff
        })
}
