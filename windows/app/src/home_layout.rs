//! Layout math for the connection center. The compact grid is in DIPs. Both
//! painted surfaces and native controls are anchored to the same grid.
pub(crate) const MINIMUM_CLIENT: (i32, i32) = (832, 492);

/// Keep the requested text scale whenever the whole form fits. On a short
/// desktop reduce it in eighth steps, so a one-pixel resize rarely recreates
/// the control fonts. At 87.5% the compact form also fits an 800 px screen.
#[cfg(test)]
pub(crate) fn workspace_dpi(native: u32, width: i32, height: i32) -> u32 {
    workspace_dpi_for_minimum(native, width, height, MINIMUM_CLIENT.1)
}

pub(crate) fn workspace_dpi_for_minimum(native: u32, width: i32, height: i32, min_height_dips: i32) -> u32 {
    let limit = |pixels: i32, dips: i32| ((i64::from(pixels.max(0)) * 96 + 47) / i64::from(dips.max(1))) as u32;
    let available = limit(width, MINIMUM_CLIENT.0).min(limit(height, min_height_dips));
    if available >= native { native } else { (available / 12 * 12).max(84).min(native) }
}

/// Resolves which row in `row_indices` should be selected after replacing the device table.
/// On `ManageRecords`, preserves the user's current `table_selection` whenever that record still exists,
/// falling back to `detail_selection` only when `table_selection` is absent or stale.
pub(crate) fn resolve_device_table_row(
    managing: bool,
    table_selection: Option<usize>,
    detail_selection: Option<usize>,
    row_indices: &[usize],
) -> Option<usize> {
    let find_row = |record_idx: usize| row_indices.iter().position(|&row| row == record_idx);
    if managing && let Some(row) = table_selection.and_then(find_row) {
        return Some(row);
    }
    detail_selection.and_then(find_row)
}

pub(crate) struct HomeGrid {
    extra: i32,
    origin: i32,
    pub(crate) banner: i32,
}

impl HomeGrid {
    pub(crate) fn new(height: i32) -> Self {
        let spare = (height - MINIMUM_CLIENT.1).max(0);
        let extra = spare.min(188);
        Self { extra, origin: (spare - extra) / 4, banner: 0 }
    }

    /// Use surplus height for the ID shortcut without squeezing the address
    /// and pairing controls on a small display.
    pub(crate) fn connection(height: i32) -> Self {
        let spare = height - MINIMUM_CLIENT.1;
        let banner = if spare >= 118 { (spare - 8).min(272) } else { 0 };
        Self { banner, ..Self::new(height - banner) }
    }

    /// The action strip and four information rows must stay reachable even
    /// when the work area is both short and wide.
    pub(crate) fn device_height(width: i32, height: i32) -> i32 {
        (width * 2 / 5).min(height - 98 - 232).max(0)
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
        self.origin + row + self.extra * weight / 100 + if row >= 118 { self.banner } else { 0 }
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

    /// Distribute a row across `N` controls so every item receives at least its `minimum` width
    /// when `width` permits, splitting any surplus evenly and keeping exact `gap` spacing.
    pub(crate) fn proportional_slots<const N: usize>(width: i32, margin: i32, gap: i32, minimums: [i32; N]) -> [(i32, i32); N] {
        if N == 0 {
            return [(margin, 0); N];
        }
        let total_gaps = gap * (N as i32 - 1);
        let usable = (width - 2 * margin - total_gaps).max(0);
        let min_sum: i32 = minimums.iter().map(|&m| m.max(1)).sum();
        let mut out = [(0, 0); N];
        let mut cursor = margin;
        let mut allocated = 0;
        let surplus = usable - min_sum;
        let mut acc_min = 0;
        for i in 0..N {
            let m = minimums[i].max(1);
            acc_min += m;
            let target_end = if i + 1 == N {
                usable
            } else if surplus >= 0 {
                acc_min + surplus * (i as i32 + 1) / N as i32
            } else {
                (i64::from(usable) * i64::from(acc_min) / i64::from(min_sum.max(1))) as i32
            };
            let w = (target_end - allocated).max(0);
            out[i] = (cursor, w);
            cursor += w + gap;
            allocated = target_end;
        }
        out
    }

    pub(crate) fn form_width(available: i32) -> i32 {
        available * 59 / 100
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn high_scale_on_a_small_desktop_fits_without_shrinking_roomy_desktops() {
        assert_eq!(workspace_dpi(192, 1248, 786), 144);
        assert_eq!(workspace_dpi(192, 1664, 984), 192);
        assert_eq!(workspace_dpi(153, 1900, 1020), 153);
        assert_eq!(workspace_dpi(96, 782, 524), 84);
        for native in [96, 120, 144, 168, 192, 240, 288] {
            for (width, height) in (728..=3000).map(|width| (width, 1800)).chain((431..=1800).map(|height| (3000, height))) {
                let dpi = workspace_dpi(native, width, height);
                assert!(dpi <= native);
                assert!((MINIMUM_CLIENT.0 * dpi as i32 + 48) / 96 <= width);
                assert!((MINIMUM_CLIENT.1 * dpi as i32 + 48) / 96 <= height);
            }
        }
    }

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
            let grid = HomeGrid::connection(height);
            if grid.banner > 0 {
                assert!(grid.y(118) - grid.y(106) >= 110);
            }
            for width in [596, 660, 820, 1040] {
                let preview = HomeGrid::device_height(width, height);
                assert!((162..=width * 2 / 5).contains(&preview));
                assert!(98 + preview + 216 < height);
            }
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

    #[test]
    fn manage_records_refresh_preserves_table_selection_and_falls_back_when_removed() {
        let rows = [0usize, 1, 2];
        // User selected row 1 in ManageRecords while detail_selection is still Some(0): must stay Some(1).
        assert_eq!(resolve_device_table_row(true, Some(1), Some(0), &rows), Some(1));
        // On non-ManageRecords pages, detail_selection drives the table row.
        assert_eq!(resolve_device_table_row(false, Some(1), Some(0), &rows), Some(0));
        // If record 2 was removed, falls back cleanly to detail_selection or None.
        assert_eq!(resolve_device_table_row(true, Some(2), Some(0), &[0, 1]), Some(0));
        assert_eq!(resolve_device_table_row(true, Some(2), None, &[0, 1]), None);
    }

    #[test]
    fn proportional_connection_tool_slots_fit_lan_discover_across_all_dpi_scales() {
        for dpi in [84u32, 96, 108, 120, 132, 144, 156, 168, 180, 192, 216, 240] {
            let scale = |v: i32| (v as f32 * dpi as f32 / 96.0).round() as i32;
            let page_w = scale(596);
            let margin = scale(8);
            let gap = scale(6);
            let pad = scale(20);
            // Worst-case measured widths (including 84->108, 108->139, 120->154 from Windows DirectWrite/GDI)
            let lan_discover_text = match dpi {
                84 => 108,
                108 => 139,
                120 => 154,
                _ => scale(124),
            };
            let zh_needed = [lan_discover_text + pad, scale(92) + pad, scale(78) + pad, scale(108) + pad];
            let en_needed = [scale(84) + pad, scale(108) + pad, scale(112) + pad, scale(88) + pad];

            for needed in [zh_needed, en_needed] {
                let slots = HomeGrid::proportional_slots(page_w, margin, gap, needed);
                let mut prev_end = margin - gap;
                for (i, &(left, w)) in slots.iter().enumerate() {
                    assert_eq!(left, prev_end + gap, "gap mismatch at slot {i} ({dpi} dpi)");
                    assert!(w >= needed[i], "slot {i} width {w} < needed {} at {dpi} dpi", needed[i]);
                    prev_end = left + w;
                }
                assert_eq!(prev_end, page_w - margin, "slots must end at right margin at {dpi} dpi");
            }
        }
    }
}
