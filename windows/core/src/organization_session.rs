use crate::account::{AccountBridge, ExchangeDecision};
use serde_json::json;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;
use tokio::sync::watch;
use tokio::time::Instant;
use uuid::Uuid;

pub struct OrganizationGrant {
    id: Uuid,
    bridge: Arc<dyn AccountBridge>,
    deadline: Instant,
    deny_control: bool,
    used: AtomicBool,
    closed: watch::Sender<bool>,
}

impl OrganizationGrant {
    pub fn new(decision: &ExchangeDecision, bridge: Arc<dyn AccountBridge>, deadline: Instant) -> Option<Arc<Self>> {
        let id = decision.organization_grant_id?;
        let policy = decision.policy.as_ref()?;
        if policy.require_watermark {
            return None;
        }
        Some(Arc::new(Self { id, bridge, deadline, deny_control: policy.deny_control, used: AtomicBool::new(false), closed: watch::channel(false).0 }))
    }

    pub fn deny_control(&self) -> bool {
        self.deny_control
    }

    pub fn valid(&self) -> bool {
        Instant::now() < self.deadline && !*self.closed.borrow()
    }

    pub fn begin(self: &Arc<Self>) -> Option<OrganizationSession> {
        if !self.valid() || self.used.swap(true, Ordering::AcqRel) {
            return None;
        }
        Some(OrganizationSession(self.clone()))
    }

    pub async fn invalidated(&self) {
        tokio::select! {
            _ = tokio::time::sleep_until(self.deadline) => {}
            _ = async { let _ = self.closed.subscribe().wait_for(|closed| *closed).await; } => {}
        }
    }

    pub fn watch(self: &Arc<Self>, credential: Uuid) {
        let grant = Arc::downgrade(self);
        let mut closed = self.closed.subscribe();
        tokio::spawn(async move {
            loop {
                tokio::select! {
                    _ = closed.wait_for(|closed| *closed) => return,
                    _ = tokio::time::sleep(Duration::from_secs(2)) => {}
                }
                let Some(bridge) = grant.upgrade().filter(|grant| grant.valid()).map(|grant| grant.bridge.clone()) else {
                    return;
                };
                let active = tokio::task::spawn_blocking(move || {
                    bridge.request("qdax.host.organizationActive", json!({"credential": credential})).is_ok_and(|reply| reply["ok"].as_bool() == Some(true))
                })
                .await
                .unwrap_or(false);
                if !active {
                    if let Some(grant) = grant.upgrade() {
                        grant.closed.send_replace(true);
                    }
                    return;
                }
            }
        });
    }
}

pub struct OrganizationSession(Arc<OrganizationGrant>);

impl Drop for OrganizationSession {
    fn drop(&mut self) {
        self.0.closed.send_replace(true);
        let id = self.0.id;
        let bridge = self.0.bridge.clone();
        tokio::task::spawn_blocking(move || {
            if let Err(error) = bridge.request("qdax.host.organizationEnded", json!({"id": id})) {
                log::warn!("organization session end report failed: {}", error.code);
            }
        });
    }
}
