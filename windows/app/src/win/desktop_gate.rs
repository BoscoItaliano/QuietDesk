use quietdesk_core::messages::DesktopWait;
use tokio::sync::watch;

#[derive(Clone, Copy)]
pub(super) struct DesktopState {
    generation: u64,
    blocked: Option<DesktopWait>,
    last_block: DesktopWait,
}

impl DesktopState {
    pub(super) fn new() -> Self {
        Self { generation: 0, blocked: Some(DesktopWait::Unavailable), last_block: DesktopWait::Unavailable }
    }

    pub(super) fn observe(&mut self, blocked: Option<DesktopWait>) -> bool {
        let changed = self.blocked != blocked;
        if let Some(reason) = blocked
            && changed
        {
            self.generation += 1;
            self.last_block = reason;
        }
        self.blocked = blocked;
        changed
    }

    pub(super) fn authorize(self) -> Result<u64, DesktopWait> {
        self.blocked.map_or(Ok(self.generation), Err)
    }

    pub(super) fn check(self, authorized: u64) -> Result<(), DesktopWait> {
        if self.generation != authorized {
            return Err(self.blocked.unwrap_or(self.last_block));
        }
        self.authorize().map(drop)
    }

    /// The OS query may race a complete desktop switch. Do not hold a watch
    /// read lock across it, or publish a late failure against a newer desktop.
    pub(super) fn verify_live(state: &watch::Sender<Self>, authorized: u64, probe: impl FnOnce() -> Result<(), DesktopWait>) -> Result<(), DesktopWait> {
        state.borrow().check(authorized)?;
        if let Err(reason) = probe() {
            state.send_if_modified(|current| current.check(authorized).is_ok() && current.observe(Some(reason)));
            return Err(reason);
        }
        state.borrow().check(authorized)
    }

    /// An unlock or reconnect can be our only evidence of an interruption.
    /// Invalidate a still-active lease without replacing a known block reason.
    pub(super) fn interrupt_if_active(&mut self, reason: DesktopWait) -> bool {
        self.blocked.is_none() && self.observe(Some(reason))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn desktop() -> (DesktopState, u64) {
        let mut state = DesktopState::new();
        assert_eq!(state.authorize(), Err(DesktopWait::Unavailable));
        state.observe(None);
        (state, state.authorize().unwrap())
    }

    #[test]
    fn unlock_requires_a_new_lease_even_if_the_worker_missed_the_lock() {
        let (mut state, old) = desktop();
        state.observe(Some(DesktopWait::Locked));
        assert_eq!(state.authorize(), Err(DesktopWait::Locked));
        state.observe(None);
        assert_eq!(state.check(old), Err(DesktopWait::Locked));
        assert!(state.check(state.authorize().unwrap()).is_ok());
    }

    #[test]
    fn returning_from_the_protected_desktop_does_not_restore_the_lease() {
        let (mut state, old) = desktop();
        state.observe(Some(DesktopWait::Protected));
        assert_eq!(state.check(old), Err(DesktopWait::Protected));
        state.observe(None);
        assert_eq!(state.check(old), Err(DesktopWait::Protected));
    }

    #[test]
    fn user_switch_and_logoff_invalidate_the_previous_lease() {
        let (mut state, a) = desktop();
        state.observe(Some(DesktopWait::SessionChanged));
        assert_eq!(state.check(a), Err(DesktopWait::SessionChanged));
        state.observe(Some(DesktopWait::SignedOut));
        assert_eq!(state.authorize(), Err(DesktopWait::SignedOut));
        state.observe(None);
        assert_eq!(state.check(a), Err(DesktopWait::SignedOut));
    }

    #[test]
    fn shutdown_and_resume_fence_the_old_inputs() {
        let (mut state, old) = desktop();
        state.observe(Some(DesktopWait::SystemEnding));
        assert_eq!(state.check(old), Err(DesktopWait::SystemEnding));
        state.observe(Some(DesktopWait::Suspended));
        assert_eq!(state.authorize(), Err(DesktopWait::Suspended));
        state.observe(Some(DesktopWait::Resumed));
        state.observe(None);
        assert_eq!(state.check(old), Err(DesktopWait::Resumed));
    }

    #[test]
    fn successful_probe_cannot_revive_a_lease_after_a_complete_switch() {
        let (active, old) = desktop();
        let (state, _) = watch::channel(active);
        let result = DesktopState::verify_live(&state, old, || {
            state.send_if_modified(|s| s.observe(Some(DesktopWait::Protected)));
            state.send_if_modified(|s| s.observe(None));
            Ok(())
        });
        assert_eq!(result, Err(DesktopWait::Protected));
        let fresh = state.borrow().authorize().unwrap();
        assert_ne!(old, fresh);
        assert!(DesktopState::verify_live(&state, fresh, || Ok(())).is_ok());
    }

    #[test]
    fn stale_failed_probe_cannot_close_the_new_desktop() {
        let (active, old) = desktop();
        let (state, _) = watch::channel(active);
        let result = DesktopState::verify_live(&state, old, || {
            state.send_if_modified(|s| s.observe(Some(DesktopWait::Locked)));
            state.send_if_modified(|s| s.observe(None));
            Err(DesktopWait::Unavailable)
        });
        assert!(result.is_err());
        assert_eq!(state.borrow().check(old), Err(DesktopWait::Locked));
        assert!(state.borrow().authorize().is_ok());
    }

    #[test]
    fn failed_live_probe_blocks_peer_workers_and_skips_further_checks() {
        let (active, old) = desktop();
        let (state, mut observer) = watch::channel(active);
        let failure = Err(DesktopWait::Unavailable);
        assert_eq!(DesktopState::verify_live(&state, old, || failure), failure);
        assert!(observer.has_changed().unwrap());
        assert_eq!(observer.borrow_and_update().authorize(), Err(DesktopWait::Unavailable));
        assert_eq!(DesktopState::verify_live(&state, old, || panic!("stale lease queried the OS")), failure);
    }

    #[test]
    fn return_notification_alone_invalidates_without_overwriting_a_specific_reason() {
        let (mut state, old) = desktop();
        assert!(state.interrupt_if_active(DesktopWait::SessionChanged));
        assert!(!state.interrupt_if_active(DesktopWait::Protected));
        state.observe(None);
        assert_eq!(state.check(old), Err(DesktopWait::SessionChanged));
    }
}
