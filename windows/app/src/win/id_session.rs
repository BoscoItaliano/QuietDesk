use super::account::{Account, Membership};
use quietdesk_core::account::{AccountBridge, SessionId};
use quietdesk_core::error::{DeskError, Result};
use serde_json::json;
use std::time::Instant;

pub(super) struct IdSession {
    account: Account,
    member: Membership,
    id: SessionId,
    started: Option<Instant>,
    result: Option<&'static str>,
}

impl IdSession {
    pub fn new(account: Account, member: Membership, id: SessionId) -> Self {
        Self { account, member, id, started: None, result: Some("failed") }
    }

    pub fn id(&self) -> &SessionId {
        &self.id
    }

    pub fn valid(&self) -> bool {
        self.account
            .snapshot()
            .is_some_and(|state| state.membership().as_ref() == Some(&self.member) && !state.ended_sessions.iter().any(|ended| ended == self.id.as_str()))
    }

    pub fn lock_after_session(&self) -> bool {
        self.account
            .snapshot()
            .is_some_and(|state| state.membership().as_ref() == Some(&self.member) && state.id_connect.as_ref().is_some_and(|id| id.lock_after_session))
    }

    pub async fn begin(&mut self, role: &'static str, route: &'static str) -> Result<()> {
        let account = self.account.clone();
        let params = json!({"session": self.id, "role": role, "route": route});
        tokio::task::spawn_blocking(move || account.request("session.begin", params))
            .await
            .map_err(|_| DeskError::platform("无法启动账号会话"))?
            .map_err(|error| DeskError::Network(error.message))?;
        self.started = Some(Instant::now());
        Ok(())
    }

    pub fn disarm(mut self) {
        self.result = None;
    }

    pub fn set_result(&mut self, result: &'static str) {
        self.result = Some(result);
    }
}

impl Drop for IdSession {
    fn drop(&mut self) {
        let Some(result) = self.result else { return };
        let account = self.account.clone();
        let member = self.member.clone();
        let params = json!({"session":self.id, "result":result, "seconds":self.started.map_or(0, |start| start.elapsed().as_secs())});
        let _ = std::thread::Builder::new().name("quietdesk-id-end".into()).spawn(move || {
            if account.snapshot().and_then(|state| state.membership()).as_ref() == Some(&member) {
                let _ = account.request("session.end", params);
                account.wake();
            }
        });
    }
}
