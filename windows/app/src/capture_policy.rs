//! Capture decisions independent of COM and Win32. Count only samples submitted
//! to an encoder, never idle desktop ticks, pause time, or withheld frame credit.
use quietdesk_core::messages::StreamSettings;
use std::time::{Duration, Instant};

pub(crate) fn hardware_quality_vs_speed(width: u32, height: u32, rate: u32) -> u32 {
    let pixels_per_sec = (u64::from(width) * u64::from(height)).saturating_mul(u64::from(rate));
    if pixels_per_sec > 1920 * 1080 * 60 { 33 } else { 50 }
}

/// Keep the requested native setting when a smaller edge yields the same pixels.
pub(crate) fn encoder_candidates(settings: StreamSettings, source: (usize, usize)) -> Vec<((u32, u32), StreamSettings)> {
    let mut candidates = Vec::new();
    for edge in std::iter::once(settings.longest_edge).chain([3840, 2560, 1920, 1280].into_iter().filter(|edge| *edge < settings.longest_edge)) {
        let applied = StreamSettings { longest_edge: edge, ..settings };
        let size = applied.dimensions(source.0 as u32, source.1 as u32);
        if !candidates.iter().any(|(previous, _)| *previous == size) {
            candidates.push((size, applied));
        }
    }
    candidates
}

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

/// Media Foundation timestamps are measured in 100 ns units.
pub(crate) struct SampleClock {
    pub(crate) frame_duration: i64,
    last_submitted: Option<(Instant, i64)>,
    next_floor: i64,
}

impl SampleClock {
    pub(crate) fn new(rate: u32) -> Self {
        Self { frame_duration: 10_000_000 / i64::from(rate), last_submitted: None, next_floor: 0 }
    }

    pub(crate) fn first_frame(&self) -> bool {
        self.last_submitted.is_none() && self.next_floor == 0
    }

    pub(crate) fn submit(&mut self, now: Instant) -> i64 {
        let time = match self.last_submitted {
            None => self.next_floor,
            Some((at, prev)) => {
                let elapsed = now.saturating_duration_since(at).as_nanos().min(i64::MAX as u128) as i64 / 100;
                // Below 7 fps the nominal duration itself exceeds the credit cap.
                let max_step = (self.frame_duration * 8).min(1_500_000).max(self.frame_duration);
                prev.saturating_add(elapsed.clamp(self.frame_duration, max_step))
            }
        };
        self.last_submitted = Some((now, time));
        time
    }

    pub(crate) fn finish_probe(&mut self) {
        if let Some((_, time)) = self.last_submitted.take() {
            self.next_floor = time.saturating_add(self.frame_duration);
        }
    }
}

#[derive(Default)]
pub(crate) struct StaticRefinement {
    remaining: usize,
    due_at: Option<Instant>,
}

impl StaticRefinement {
    const DELAYS: [Duration; 3] = [Duration::from_millis(200), Duration::from_millis(250), Duration::from_millis(450)];

    pub(crate) fn note_change(&mut self, now: Instant) {
        self.remaining = Self::DELAYS.len();
        self.due_at = Some(now + Self::DELAYS[0]);
    }

    pub(crate) fn reset(&mut self) {
        *self = Self::default();
    }

    pub(crate) fn next_wait(&self, now: Instant) -> Option<Duration> {
        self.due_at.map(|due| due.saturating_duration_since(now))
    }

    pub(crate) fn poll_due(&mut self, now: Instant, pipeline_idle: bool) -> bool {
        if self.next_wait(now) != Some(Duration::ZERO) {
            return false;
        }
        if !pipeline_idle {
            self.due_at = Some(now + Duration::from_millis(50));
            return false;
        }
        self.remaining -= 1;
        self.due_at = Self::DELAYS.get(Self::DELAYS.len() - self.remaining).map(|delay| now + *delay);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hardware_speed_changes_above_full_hd_at_sixty_fps() {
        assert_eq!(hardware_quality_vs_speed(1280, 720, 60), 50);
        assert_eq!(hardware_quality_vs_speed(1920, 1080, 60), 50);
        assert_eq!(hardware_quality_vs_speed(1920, 1080, 61), 33);
        assert_eq!(hardware_quality_vs_speed(2560, 1440, 60), 33);
        assert_eq!(hardware_quality_vs_speed(3840, 2160, 15), 50);
        assert_eq!(hardware_quality_vs_speed(3840, 2160, 30), 33);
        assert_eq!(hardware_quality_vs_speed(3840, 2160, 60), 33);
    }

    #[test]
    fn encoder_sizes_keep_native_and_never_upscale_or_repeat() {
        let native = StreamSettings::new(8192, 60, 100);
        let candidates = encoder_candidates(native, (3840, 2160));
        assert_eq!(candidates[0], ((3840, 2160), native));
        assert_eq!(candidates.iter().map(|(size, _)| *size).collect::<Vec<_>>(), [(3840, 2160), (2560, 1440), (1920, 1080), (1280, 720)]);
        let capped = StreamSettings::new(1920, 60, 20);
        assert_eq!(encoder_candidates(capped, (2160, 3840))[0], ((1080, 1920), capped));
        assert_eq!(encoder_candidates(native, (1024, 768)), [((1024, 768), native)]);
    }

    #[test]
    fn sample_clock_bounds_elapsed_time_and_excludes_probe_latency() {
        let at = Instant::now();
        let mut clock = SampleClock::new(60);
        assert!(clock.first_frame());
        assert_eq!(clock.submit(at), 0);
        clock.finish_probe();
        assert!(!clock.first_frame());
        let now = at + Duration::from_secs(2);
        assert_eq!(clock.submit(now), 166_666);
        assert_eq!(clock.submit(now), 333_332);
        assert_eq!(clock.submit(now + Duration::from_millis(100)), 1_333_332);
        assert_eq!(clock.submit(now + Duration::from_secs(1)), 2_666_660);
        for (rate, step) in [(30, 1_500_000), (1, 10_000_000)] {
            let mut clock = SampleClock::new(rate);
            assert_eq!(clock.submit(at), 0);
            assert_eq!(clock.submit(now), step);
        }
    }

    #[test]
    fn refinement_defers_motion_and_backpressure_then_stops() {
        let start = Instant::now();
        let at = |ms| start + Duration::from_millis(ms);
        let mut state = StaticRefinement::default();
        assert_eq!(state.next_wait(start), None);
        state.note_change(start);
        state.note_change(at(100));
        assert_eq!(state.next_wait(at(200)), Some(Duration::from_millis(100)));
        assert!(!state.poll_due(at(299), true));
        assert!(!state.poll_due(at(300), false));
        assert!(!state.poll_due(at(349), true));
        for ms in [350, 600, 1050] {
            assert!(!state.poll_due(at(ms - 1), true));
            assert!(state.poll_due(at(ms), true));
        }
        assert_eq!(state.next_wait(at(1050)), None);
        assert!(!state.poll_due(at(2000), true));
        state.note_change(at(2100));
        state.reset();
        assert!(!state.poll_due(at(2500), true));
    }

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
