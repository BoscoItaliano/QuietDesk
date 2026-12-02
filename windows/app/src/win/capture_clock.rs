use std::time::{Duration, Instant};

pub(super) struct CaptureCadence {
    interval: Duration,
    due: Instant,
}

impl CaptureCadence {
    pub(super) fn new(now: Instant, fps: u32) -> Self {
        Self { interval: Duration::from_secs_f64(1.0 / f64::from(fps)), due: now }
    }

    pub(super) fn resume(&mut self, now: Instant) {
        self.due = now;
    }

    pub(super) fn wait(&self, now: Instant) -> Duration {
        self.due.saturating_duration_since(now)
    }

    pub(super) fn take_slot(&mut self, now: Instant) -> bool {
        let Some(late) = now.checked_duration_since(self.due) else { return false };
        // Preserve cadence through small wake-up jitter and skip the backlog after a stall.
        self.due = if late <= self.interval / 4 { self.due + self.interval } else { now + self.interval };
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cadence_does_not_compound_wake_jitter_or_replay_missed_slots() {
        let start = Instant::now();
        for fps in [60, 90, 120] {
            let mut cadence = CaptureCadence::new(start, fps);
            let interval = cadence.interval;
            let jitter = Duration::from_micros(350);
            for slot in 0..fps {
                let due = start + interval * slot;
                assert!(cadence.take_slot(due + jitter));
                assert!(!cadence.take_slot(due + jitter * 2));
                assert_eq!(cadence.wait(due + jitter), interval - jitter);
            }
            let resumed = start + Duration::from_secs(2);
            assert!(cadence.take_slot(resumed));
            assert!(!cadence.take_slot(resumed + jitter));
            assert!(cadence.take_slot(resumed + interval));
            cadence.resume(resumed);
            assert!(cadence.take_slot(resumed));
        }
    }
}
