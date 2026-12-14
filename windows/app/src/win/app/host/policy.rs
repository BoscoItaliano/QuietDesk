//! Renew organization access for the same membership, directory epoch and policy lease.
use super::HostNotice;
use crate::managed_host_access::{Access, LEASE};
use tokio::time::Instant;
use uuid::Uuid;

const REQUIRED: &str = "组织要求强制准入或桌面数据策略，当前 Windows 客户端已停止共享";
const UNVERIFIED: &str = "组织主机绑定或策略无法验证，请检查账号登录和服务器连接";

#[derive(Clone, PartialEq, Eq)]
pub(super) struct PolicyIdentity {
    membership: crate::win::account::Membership,
    pub(super) epoch: u64,
}

pub(super) fn policy_identity(account: &crate::win::account::Account) -> Option<PolicyIdentity> {
    let state = account.current_snapshot()?;
    Some(PolicyIdentity { membership: state.membership()?, epoch: state.directory_epoch })
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum PolicyFailure {
    Required,
    Unverified,
    Unavailable,
}

impl PolicyFailure {
    // Only a missing snapshot or a renewal for the same membership can be retried.
    pub(super) fn renewal(snapshot: Option<&crate::win::account::Snapshot>, previous: Option<&PolicyIdentity>) -> Self {
        let Some(state) = snapshot else { return Self::Unavailable };
        if state.phase == crate::win::account::Phase::LoggingIn {
            return Self::Unavailable;
        }
        match state.membership() {
            Some(member) if previous.is_none_or(|old| old.membership == member) => Self::Unavailable,
            _ => Self::Unverified,
        }
    }

    pub(super) fn notice(self) -> HostNotice {
        log::info!("organization host verification stopped sharing: {self:?}");
        match self {
            Self::Required => HostNotice::Failed(REQUIRED.into()),
            Self::Unverified => HostNotice::Failed(UNVERIFIED.into()),
            Self::Unavailable => HostNotice::Interrupted(UNVERIFIED.into()),
        }
    }
}

#[derive(serde::Deserialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct HostPolicy {
    organization_id: Option<Uuid>,
    #[serde(default)]
    detached: bool,
    #[serde(default)]
    revision: u64,
    required: bool,
}

pub(super) async fn fetch_host_policy(account: crate::win::account::Account, epoch: u64) -> Option<HostPolicy> {
    use quietdesk_core::account::AccountBridge;
    tokio::time::timeout(
        LEASE,
        tokio::task::spawn_blocking(move || {
            let reply = account.request("account.organization.hostAccess", serde_json::json!({"directoryEpoch":epoch})).ok()?;
            serde_json::from_value(reply).ok()
        }),
    )
    .await
    .ok()?
    .ok()?
}

pub(super) fn apply_host_policy(access: &mut Access<Instant>, identity: &PolicyIdentity, policy: HostPolicy, started: Instant) -> Option<PolicyFailure> {
    let binding = serde_json::to_vec(&identity.membership).expect("serializable account binding");
    let applied = access.apply(&binding, policy.organization_id.is_some(), policy.detached, policy.required, started);
    if applied.is_err() {
        log::warn!("could not retain the local organization host binding");
    }
    if policy.required {
        log::info!("organization host policy revision {} requires an unsupported policy", policy.revision);
        Some(PolicyFailure::Required)
    } else if applied.is_err() || access.bound() && access.deadline().is_none() {
        Some(PolicyFailure::Unverified)
    } else if !access.permits(Instant::now()) {
        Some(PolicyFailure::Unavailable)
    } else {
        None
    }
}

#[cfg(test)]
#[test]
fn host_policy_retries_require_fresh_authorization_for_the_same_membership() {
    use crate::win::account::{Phase, Profile, Snapshot};

    let mut state = Snapshot::default();
    state.phase = Phase::LoggedIn;
    state.account = Some(Profile { id: Uuid::new_v4(), username: "user".into(), name: "User".into() });
    let identity = PolicyIdentity { membership: state.membership().unwrap(), epoch: 1 };
    let renewal = |snapshot: Option<&Snapshot>| PolicyFailure::renewal(snapshot, Some(&identity));
    assert_eq!(renewal(None), PolicyFailure::Unavailable);
    assert_eq!(renewal(Some(&state)), PolicyFailure::Unavailable);
    for phase in [Phase::LoggedOut, Phase::Suspended] {
        state.phase = phase;
        assert_eq!(renewal(Some(&state)), PolicyFailure::Unverified);
    }
    state.phase = Phase::LoggedIn;
    state.account.as_mut().unwrap().id = Uuid::new_v4();
    assert_eq!(renewal(Some(&state)), PolicyFailure::Unverified);

    let mut access = Access::new(None);
    let policy = |required, detached| HostPolicy { organization_id: Some(Uuid::new_v4()), detached, revision: 1, required };
    let now = Instant::now();
    assert_eq!(apply_host_policy(&mut access, &identity, policy(true, false), now), Some(PolicyFailure::Required));
    assert!(!access.permits(now));
    assert_eq!(apply_host_policy(&mut access, &identity, policy(false, false), now - LEASE), Some(PolicyFailure::Unavailable));
    assert!(!access.permits(now));
    assert_eq!(apply_host_policy(&mut access, &identity, policy(false, false), now), None);
    assert!(access.permits(now));
    assert_eq!(apply_host_policy(&mut access, &identity, policy(false, true), now), Some(PolicyFailure::Unverified));
    assert!(!access.permits(now));
    assert!(matches!(PolicyFailure::Required.notice(), HostNotice::Failed(_)));
    assert!(matches!(PolicyFailure::Unverified.notice(), HostNotice::Failed(_)));
    assert!(matches!(PolicyFailure::Unavailable.notice(), HostNotice::Interrupted(_)));
}
