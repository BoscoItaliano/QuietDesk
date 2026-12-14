//! Capture decisions independent of COM and Win32. Count only samples submitted
//! to an encoder, never idle desktop ticks, pause time, or withheld frame credit.
use std::time::{Duration, Instant};

#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Progress {
    Continue,
    Restart,
    Stop,
}

#[derive(Default)]
pub(crate) struct EncoderProgress {
    unanswered: u8,
    retried: bool,
}

impl EncoderProgress {
    pub(crate) fn submitted(&mut self, usable_output: bool, refused_idrs: u32) -> Progress {
        if usable_output {
            *self = Self::default();
            return Progress::Continue;
        }
        self.unanswered = self.unanswered.saturating_add(1);
        if self.unanswered < 12 && refused_idrs < 3 {
            return Progress::Continue;
        }
        self.unanswered = 0;
        if std::mem::replace(&mut self.retried, true) { Progress::Stop } else { Progress::Restart }
    }
}

/// Repeated DXGI errors on an unchanged desktop shouldn't force every new
/// stream through the same driver. A new desktop session gets a new policy.
#[derive(Default)]
pub(crate) struct Recovery {
    fault: Option<(u32, Instant)>,
    fallback: Option<(u32, Instant)>,
}

impl Recovery {
    pub(crate) fn lost(&mut self, display: u32, now: Instant) {
        if self.fault.is_some_and(|(id, at)| id == display && now.saturating_duration_since(at) < Duration::from_secs(5)) {
            self.fallback = Some((display, now + Duration::from_secs(30)));
        }
        self.fault = Some((display, now));
    }

    pub(crate) fn prefer_gdi(&self, display: u32, now: Instant) -> bool {
        self.fallback.is_some_and(|(id, until)| id == display && now < until)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn stalled_software_transform_has_one_retry_then_stops() {
        let mut watch = EncoderProgress::default();
        for last in [Progress::Restart, Progress::Stop] {
            for _ in 1..12 {
                assert_eq!(watch.submitted(false, 0), Progress::Continue);
            }
            assert_eq!(watch.submitted(false, 0), last);
        }
    }

    #[test]
    fn queued_idr_restores_the_recovery_budget() {
        let mut watch = EncoderProgress::default();
        assert_eq!(watch.submitted(false, 3), Progress::Restart);
        assert_eq!(watch.submitted(true, 0), Progress::Continue);
        assert_eq!(watch.submitted(false, 3), Progress::Restart);
    }

    #[test]
    fn driver_fallback_is_scoped_to_the_same_display_and_expires() {
        let start = Instant::now();
        let mut policy = Recovery::default();
        policy.lost(7, start);
        policy.lost(5, start);
        assert!(!policy.prefer_gdi(5, start));
        policy.lost(5, start + Duration::from_secs(8));
        assert!(!policy.prefer_gdi(5, start + Duration::from_secs(9)));
        policy.lost(5, start + Duration::from_secs(9));
        assert!(policy.prefer_gdi(5, start + Duration::from_secs(9)));
        assert!(!policy.prefer_gdi(7, start + Duration::from_secs(9)));
        assert!(!policy.prefer_gdi(5, start + Duration::from_secs(39)));
    }
}
