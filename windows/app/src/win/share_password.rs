//! An extra check for same-account QDAX on an unlocked user desktop.
//! Windows sign-in, pairing codes, visitor IDs and organization sessions never use it.
use super::account::Membership;
use super::settings::{protect, unprotect};
use quietdesk_core::unattended_password::{Attempts, Policy};
use std::collections::BTreeMap;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Instant;
use uuid::Uuid;

pub(super) type Passwords = BTreeMap<String, String>;

pub(super) fn scope(member: &Membership) -> String {
    // DPAPI scopes the verifier to the Windows user. Separate the account and server, too.
    member.relay_scope().iter().map(|b| format!("{b:02x}")).collect()
}

pub(super) fn seal(pin: &str, owner: &str) -> Option<String> {
    let policy = Policy::new(pin, owner)?;
    let mut data = serde_json::to_vec(&policy).ok()?;
    let encrypted = std::str::from_utf8(&data).ok().and_then(|s| protect(s).ok());
    data.fill(0);
    encrypted
}

#[derive(Default)]
pub(super) struct Registry(Mutex<Arc<Rules>>);

impl Registry {
    pub fn replace(&self, passwords: &Passwords) {
        let mut current = self.0.lock().unwrap();
        current.retired.store(true, Ordering::Release);
        *current = Arc::new(Rules { passwords: passwords.clone(), ..Rules::default() });
    }

    pub fn snapshot(&self) -> Arc<Rules> {
        self.0.lock().unwrap().clone()
    }
}

#[derive(Default)]
pub(super) struct Rules {
    passwords: Passwords,
    retired: AtomicBool,
    attempts: Mutex<Attempts>,
}

#[derive(Debug, PartialEq, Eq)]
pub(super) enum Check {
    Continue,
    ConfirmLocally,
    Deny,
    Reject(&'static str),
}

impl Rules {
    pub fn current(&self) -> bool {
        !self.retired.load(Ordering::Acquire)
    }

    /// Whether this account has a password at all. The unattended host never shares without one.
    pub fn protects(&self, member: &Membership) -> bool {
        self.current() && self.passwords.contains_key(&scope(member))
    }

    pub async fn authorize(self: &Arc<Self>, member: &Membership, peer: Uuid, pin: Option<String>) -> Check {
        let owner = scope(member);
        if !self.current() || peer.is_nil() {
            return Check::Deny;
        }
        let Some(encrypted) = self.passwords.get(&owner) else {
            return if pin.is_some_and(|p| !p.is_empty()) { Check::Deny } else { Check::Continue };
        };
        let Some(pin) = pin else {
            // Older viewers cannot receive a PIN challenge. They always need a person.
            return Check::ConfirmLocally;
        };
        if encrypted.len() > 4096 || pin.len() > 6 {
            return Check::Deny;
        }
        let encrypted = encrypted.clone();
        let rules = self.clone();
        // Keep DPAPI and PBKDF2 off the network threads. Count failed attempts
        // across reconnects, independent of the viewer's IP or transport.
        tokio::task::spawn_blocking(move || {
            let mut digits = pin.into_bytes();
            let mut attempts = match rules.attempts.lock() {
                Ok(lock) if rules.current() => lock,
                _ => return Check::Deny,
            };
            let Some(mut plain) = unprotect(&encrypted).map(String::into_bytes) else { return Check::Deny };
            let policy = serde_json::from_slice::<Policy>(&plain);
            plain.fill(0);
            let Ok(policy) = policy else { return Check::Deny };
            if policy.account != owner {
                return Check::Deny;
            }
            let result = attempts.verify(std::str::from_utf8(&digits).unwrap_or_default(), peer, &policy, Instant::now());
            digits.fill(0);
            if !rules.current() {
                return Check::Deny;
            }
            result.map_or(Check::Continue, Check::Reject)
        })
        .await
        .unwrap_or(Check::Deny)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use quietdesk_core::unattended_password::{PIN_INVALID, PIN_LOCKED, PIN_REQUIRED};

    #[tokio::test]
    async fn share_password_preserves_defaults_and_invalidates_old_rules() {
        let member = crate::win::account_lines::verification_snapshot().membership().unwrap();
        let registry = Registry::default();
        let current = registry.snapshot();
        let peer = Uuid::new_v4();
        assert_eq!(current.authorize(&member, peer, None).await, Check::Continue);
        assert_eq!(current.authorize(&member, peer, Some(String::new())).await, Check::Continue);
        registry.replace(&Passwords::from([(scope(&member), "bad".repeat(1500))]));
        assert!(!current.current());
        assert_eq!(current.authorize(&member, peer, None).await, Check::Deny);
        let protected = registry.snapshot();
        assert_eq!(protected.authorize(&member, peer, None).await, Check::ConfirmLocally);
        assert_eq!(protected.authorize(&member, peer, Some(String::new())).await, Check::Deny);
        let other = crate::win::account_lines::verification_snapshot().membership().unwrap();
        assert_eq!(protected.authorize(&other, peer, None).await, Check::Continue);
    }

    #[tokio::test]
    #[ignore = "isolated Windows DPAPI with random test data"]
    async fn share_password_native_verifier_scope_rotation_and_lockout() {
        assert_eq!(std::env::var("QUIETDESK_ISOLATED_DESKTOP_CHECK").as_deref(), Ok("1"));
        assert_ne!(env!("QUIETDESK_WINDOWS_APP_ID"), "QuietDesk.Windows");
        let member = crate::win::account_lines::verification_snapshot().membership().unwrap();
        let other = crate::win::account_lines::verification_snapshot().membership().unwrap();
        let owner = scope(&member);
        let n = Uuid::new_v4().as_u128() % 1_000_000;
        let pin = format!("{n:06}");
        let wrong = format!("{:06}", (n + 1) % 1_000_000);
        let mut settings = crate::win::settings::Settings::default();
        let sealed = seal(&pin, &owner).unwrap();
        settings.share_passwords.insert(owner.clone(), sealed.clone());
        let disk = serde_json::to_vec(&settings).unwrap();
        let restored: crate::win::settings::Settings = serde_json::from_slice(&disk).unwrap();
        let registry = Registry::default();
        registry.replace(&restored.share_passwords);
        let policy = registry.snapshot();
        let peer = Uuid::new_v4();
        assert_eq!(policy.authorize(&member, peer, Some(String::new())).await, Check::Reject(PIN_REQUIRED));
        assert_eq!(policy.authorize(&member, peer, Some(pin.clone())).await, Check::Continue);
        for _ in 0..5 {
            assert_eq!(policy.authorize(&member, peer, Some(wrong.clone())).await, Check::Reject(PIN_INVALID));
        }
        assert_eq!(policy.authorize(&member, peer, Some(pin.clone())).await, Check::Reject(PIN_LOCKED));
        assert_eq!(policy.authorize(&member, Uuid::new_v4(), Some(pin.clone())).await, Check::Continue);
        registry.replace(&Passwords::from([(scope(&other), sealed), (owner.clone(), seal(&wrong, &owner).unwrap())]));
        assert!(!policy.current());
        let rotated = registry.snapshot();
        assert_eq!(rotated.authorize(&other, peer, Some(pin.clone())).await, Check::Deny);
        assert_eq!(rotated.authorize(&member, peer, Some(pin)).await, Check::Reject(PIN_INVALID));
        assert_eq!(rotated.authorize(&member, peer, Some(wrong)).await, Check::Continue);
        registry.replace(&Passwords::default());
        assert!(!rotated.current());
    }
}
