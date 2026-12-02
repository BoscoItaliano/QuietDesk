//! Selection over a snapshot of modes accepted by the display driver.

#[derive(Debug, Clone, Copy, Eq, PartialEq, Ord, PartialOrd)]
pub struct DisplayMode {
    pub width: u32,
    pub height: u32,
    pub refresh_hz: Option<u32>,
}

pub(crate) fn matching_mode(modes: &[DisplayMode], current: DisplayMode, edge: u32, fps: u32, fixed_layout: bool) -> Option<DisplayMode> {
    let aspect = f64::from(current.width) / f64::from(current.height);
    modes
        .iter()
        .copied()
        .filter(|mode| {
            let candidate_aspect = f64::from(mode.width) / f64::from(mode.height);
            (candidate_aspect / aspect - 1.).abs() < 0.01
                && mode.width.max(mode.height) >= edge
                && (!fixed_layout || (mode.width, mode.height) == (current.width, current.height))
                && mode.refresh_hz.is_some_and(|hz| hz >= fps)
        })
        .min_by_key(|mode| (mode.width.max(mode.height), *mode != current, mode.refresh_hz, *mode))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unavailable_output_has_no_candidate() {
        let current = DisplayMode { width: 3840, height: 2160, refresh_hz: Some(60) };
        assert_eq!(matching_mode(&[], current, 1920, 30, false), None);
    }

    #[test]
    fn mode_selection_keeps_physical_pixels_and_layout() {
        let desktop = DisplayMode { width: 3840, height: 2160, refresh_hz: Some(60) };
        let smaller = DisplayMode { width: 1920, height: 1080, refresh_hz: Some(60) };
        let unknown = DisplayMode { refresh_hz: None, ..smaller };
        let supported = [desktop, unknown, smaller];
        assert_eq!(matching_mode(&supported, desktop, 1920, 60, false), Some(smaller));
        assert_eq!(matching_mode(&supported, desktop, 1920, 60, true), Some(desktop));
        assert_eq!(matching_mode(&supported, desktop, 1920, 120, false), None);
    }
}
