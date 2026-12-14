//! Layout math for the connection center. The compact grid is in DIPs. Both
//! painted surfaces and native controls are anchored to the same grid.
pub(crate) struct HomeGrid {
    extra: i32,
    origin: i32,
}

impl HomeGrid {
    pub(crate) fn new(height: i32) -> Self {
        let spare = (height - 492).max(0);
        let extra = spare.min(188);
        Self { extra, origin: (spare - extra) / 4 }
    }

    /// Keep labels with their inputs. Give the extra height to the gaps
    /// between groups, so a maximized window still has short pointer travel.
    pub(crate) fn y(&self, row: i32) -> i32 {
        let weight = match row {
            ..=106 => 10,
            107..=129 => 18,
            130..=159 => 22,
            160..=203 => 30,
            204..=266 => 42,
            267..=328 => 57,
            329..=359 => 65,
            360..=419 => 81,
            420..=431 => 87,
            _ => 93,
        };
        self.origin + row + self.extra * weight / 100
    }

    /// Shared rows keep field labels, focus targets and card outlines in sync
    /// between the compact layout and a tall desktop window.
    pub(crate) fn sharing(&self, row: i32) -> i32 {
        let weight = match row {
            ..=144 => 3,
            145..=160 => 8,
            161..=177 => 11,
            178..=209 => 14,
            210..=224 => 18,
            225..=233 => 24,
            234..=264 => 29,
            265..=301 => 37,
            302..=364 => 50,
            365..=399 => 61,
            400..=431 => 71,
            432..=475 => 82,
            _ => 92,
        };
        self.origin + row + self.extra * weight / 100
    }

    /// Split a row without accumulating fractional pixels in the final slot.
    pub(crate) fn slot(width: i32, margin: i32, gap: i32, index: i32, count: i32) -> (i32, i32) {
        let span = (width - 2 * margin + gap).max(0);
        let left = margin + span * index / count;
        let right = margin + span * (index + 1) / count - gap;
        (left, (right - left).max(0))
    }

    pub(crate) fn form_width(available: i32) -> i32 {
        available * 59 / 100
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sharing_rows_do_not_collapse_at_intermediate_heights() {
        for height in 492..=1600 {
            let layout = HomeGrid::new(height);
            for row in 83..482 {
                assert!(layout.sharing(row) < layout.sharing(row + 1));
            }
            assert!(layout.sharing(482) <= height - 10);
            assert!(layout.sharing(445) + 29 < layout.sharing(482));
        }
    }

    #[test]
    fn card_controls_and_tools_fit_at_every_window_height() {
        for height in 492..=2160 {
            let grid = HomeGrid::new(height);
            let mut end = 34;
            for (row, size) in [
                (48, 33),
                (83, 22),
                (118, 1),
                (130, 29),
                (165, 32),
                (205, 20),
                (226, 34),
                (268, 20),
                (290, 34),
                (330, 26),
                (366, 38),
                (420, 1),
                (433, 1),
                (442, 32),
                (483, 1),
            ] {
                let start = grid.y(row);
                assert!(start >= end, "{row} at {height}");
                end = start + size;
            }
            assert!(end <= height);
        }
    }

    #[test]
    fn connection_modes_and_shortcuts_fill_their_track() {
        for page in 596..=1040 {
            let form = HomeGrid::form_width(page - 13);
            assert!(page - form - 13 >= 230);
            for (width, margin, n, minimum) in [(form, 16, 2, 145), (form, 16, 3, 97), (page, 8, 4, 138)] {
                let mut end = margin - 6;
                for i in 0..n {
                    let (x, w) = HomeGrid::slot(width, margin, 6, i, n);
                    assert_eq!(x, end + 6);
                    assert!(w >= minimum);
                    end = x + w;
                }
                assert_eq!(end, width - margin);
            }
        }
    }
}
