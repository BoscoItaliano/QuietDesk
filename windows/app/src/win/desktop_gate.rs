use quietdesk_core::messages::DesktopWait;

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
}
