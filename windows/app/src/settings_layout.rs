//! Shared DPI-scaled geometry and hit-testing for the 4-tab Settings window.

use crate::shortcuts::ShortcutSettings;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum SettingsTab {
    General = 0,
    Security = 1,
    Keyboard = 2,
    Network = 3,
}

impl SettingsTab {
    pub const ALL: [Self; 4] = [Self::General, Self::Security, Self::Keyboard, Self::Network];

    pub fn label(self) -> &'static str {
        match self {
            Self::General => "常规",
            Self::Security => "安全",
            Self::Keyboard => "键盘",
            Self::Network => "网络",
        }
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug, Default)]
pub struct LayoutRect {
    pub left: i32,
    pub top: i32,
    pub right: i32,
    pub bottom: i32,
}

impl LayoutRect {
    pub const fn contains(&self, x: i32, y: i32) -> bool {
        x >= self.left && x < self.right && y >= self.top && y < self.bottom
    }

    pub const fn center(&self) -> (i32, i32) {
        ((self.left + self.right) / 2, (self.top + self.bottom) / 2)
    }

    pub const fn overlaps(&self, other: &Self) -> bool {
        self.left < other.right && other.left < self.right && self.top < other.bottom && other.top < self.bottom
    }
}

#[derive(Clone, PartialEq, Eq, Debug)]
pub enum SettingsAction {
    ToggleAutoLaunch,
    ToggleNetworkHud,
    ToggleClipboardSync,
    OpenReceiveDir,
    ToggleAutoCheckUpdates,
    CheckForUpdates,
    ToggleAutoInstallUpdates,
    ToggleAutoShare,
    TogglePreventSleep,
    ToggleDefaultViewOnly,
    TogglePrivacyCurtain,
    ToggleLockOnDisconnect,
    EditShortcut(usize),
    SetShortcut(usize, crate::shortcuts::ShortcutChord),
    ResetShortcuts,
    ToggleForwardSystemShortcuts,
    ToggleCapsForwarding,
    TogglePreferLanDirect,
    ToggleTailnet,
    ToggleSyncedRelay,
}

#[derive(Clone, Debug)]
pub struct ToggleRowSpec {
    pub row_rect: LayoutRect,
    pub switch_rect: LayoutRect,
    pub hit_rect: LayoutRect,
    pub action: SettingsAction,
}

#[derive(Clone, Debug)]
pub struct GeneralTabLayout {
    pub card1: LayoutRect,
    pub toggles: [ToggleRowSpec; 3],
    pub section_label_y: i32,
    pub card2: LayoutRect,
    pub receive_row: LayoutRect,
    pub open_dir_btn: LayoutRect,
    pub check_row: LayoutRect,
    pub auto_check_switch: LayoutRect,
    pub auto_check_hit: LayoutRect,
    pub check_updates_btn: LayoutRect,
    pub auto_install_row: ToggleRowSpec,
}

#[derive(Clone, Debug)]
pub struct SecurityTabLayout {
    pub card: LayoutRect,
    pub toggles: [ToggleRowSpec; 5],
}

#[derive(Clone, Debug)]
pub struct KeyboardTabLayout {
    pub section1_label_y: i32,
    pub shortcuts_card: LayoutRect,
    pub shortcut_rows: [(LayoutRect, LayoutRect); ShortcutSettings::COUNT],
    pub reset_btn: LayoutRect,
    pub hint_rect: LayoutRect,
    pub section2_label_y: i32,
    pub input_card: LayoutRect,
    pub toggles: [ToggleRowSpec; 2],
}

#[derive(Clone, Debug)]
pub struct NetworkTabLayout {
    pub card: LayoutRect,
    pub toggles: [ToggleRowSpec; 3],
}

pub fn scale_px(dpi: u32, value: i32) -> i32 {
    (value as f32 * dpi as f32 / 96.0).round() as i32
}

pub fn tab_bar_rects(client_width: i32, dpi: u32) -> [LayoutRect; 4] {
    let s = |v| scale_px(dpi, v);
    let tab_w = s(68);
    let tab_h = s(52);
    let gap = s(10);
    let total = 4 * tab_w + 3 * gap;
    let start_x = (client_width - total) / 2;
    let top = s(42);
    std::array::from_fn(|i| {
        let x = start_x + i as i32 * (tab_w + gap);
        LayoutRect { left: x, top, right: x + tab_w, bottom: top + tab_h }
    })
}

fn make_toggle_row(dpi: u32, left: i32, right: i32, y: i32, h: i32, action: SettingsAction) -> ToggleRowSpec {
    let s = |v| scale_px(dpi, v);
    let sw_w = s(38);
    let sw_h = s(22);
    let sw_y = y + (h - sw_h) / 2;
    let switch_rect = LayoutRect { left: right - s(16) - sw_w, top: sw_y, right: right - s(16), bottom: sw_y + sw_h };
    let hit_rect = LayoutRect { left: right - s(62), top: y + s(4), right: right - s(10), bottom: y + h - s(4) };
    ToggleRowSpec { row_rect: LayoutRect { left, top: y, right, bottom: y + h }, switch_rect, hit_rect, action }
}

pub fn general_layout(client_width: i32, dpi: u32) -> GeneralTabLayout {
    let s = |v| scale_px(dpi, v);
    let sep_y = s(104);
    let pad = s(22);
    let left = pad;
    let right = client_width - pad;
    let y0 = sep_y + s(14);
    let row_h = s(54);
    let card1 = LayoutRect { left, top: y0, right, bottom: y0 + row_h * 3 };
    let toggles = [
        make_toggle_row(dpi, left, right, y0, row_h, SettingsAction::ToggleAutoLaunch),
        make_toggle_row(dpi, left, right, y0 + row_h, row_h, SettingsAction::ToggleNetworkHud),
        make_toggle_row(dpi, left, right, y0 + row_h * 2, row_h, SettingsAction::ToggleClipboardSync),
    ];
    let section_label_y = card1.bottom + s(14);
    let y2 = section_label_y + s(22);
    let card2 = LayoutRect { left, top: y2, right, bottom: y2 + row_h * 3 };
    let receive_row = LayoutRect { left, top: y2, right, bottom: y2 + row_h };
    let open_dir_btn = LayoutRect { left: right - s(98), top: y2 + s(13), right: right - s(16), bottom: y2 + row_h - s(13) };

    let y2b = y2 + row_h;
    let check_row = LayoutRect { left, top: y2b, right, bottom: y2b + row_h };
    let sw_w = s(38);
    let sw_h = s(22);
    let sw_x = right - s(98) - sw_w - s(10);
    let sw_y = y2b + (row_h - sw_h) / 2;
    let auto_check_switch = LayoutRect { left: sw_x, top: sw_y, right: sw_x + sw_w, bottom: sw_y + sw_h };
    let auto_check_hit = LayoutRect { left: sw_x - s(6), top: y2b + s(4), right: sw_x + sw_w + s(6), bottom: y2b + row_h - s(4) };
    let check_updates_btn = LayoutRect { left: right - s(88), top: y2b + s(13), right: right - s(16), bottom: y2b + row_h - s(13) };

    let auto_install_row = make_toggle_row(dpi, left, right, y2 + row_h * 2, row_h, SettingsAction::ToggleAutoInstallUpdates);
    GeneralTabLayout {
        card1,
        toggles,
        section_label_y,
        card2,
        receive_row,
        open_dir_btn,
        check_row,
        auto_check_switch,
        auto_check_hit,
        check_updates_btn,
        auto_install_row,
    }
}

pub fn security_layout(client_width: i32, dpi: u32) -> SecurityTabLayout {
    let s = |v| scale_px(dpi, v);
    let sep_y = s(104);
    let pad = s(22);
    let left = pad;
    let right = client_width - pad;
    let y0 = sep_y + s(16);
    let row_h = s(60);
    let card = LayoutRect { left, top: y0, right, bottom: y0 + row_h * 5 };
    let toggles = [
        make_toggle_row(dpi, left, right, y0, row_h, SettingsAction::ToggleAutoShare),
        make_toggle_row(dpi, left, right, y0 + row_h, row_h, SettingsAction::TogglePreventSleep),
        make_toggle_row(dpi, left, right, y0 + row_h * 2, row_h, SettingsAction::ToggleDefaultViewOnly),
        make_toggle_row(dpi, left, right, y0 + row_h * 3, row_h, SettingsAction::TogglePrivacyCurtain),
        make_toggle_row(dpi, left, right, y0 + row_h * 4, row_h, SettingsAction::ToggleLockOnDisconnect),
    ];
    SecurityTabLayout { card, toggles }
}

pub fn keyboard_layout(client_width: i32, dpi: u32) -> KeyboardTabLayout {
    let s = |v| scale_px(dpi, v);
    let sep_y = s(104);
    let pad = s(22);
    let left = pad;
    let right = client_width - pad;
    let section1_label_y = sep_y + s(14);
    let y0 = section1_label_y + s(22);
    let row_h = s(40);
    let shortcuts_card = LayoutRect { left, top: y0, right, bottom: y0 + row_h * ShortcutSettings::COUNT as i32 + s(44) };
    let shortcut_rows = std::array::from_fn(|i| {
        let ry = y0 + i as i32 * row_h;
        let row = LayoutRect { left, top: ry, right, bottom: ry + row_h };
        let edit = LayoutRect { left: right - s(58), top: ry + s(7), right: right - s(14), bottom: ry + row_h - s(7) };
        (row, edit)
    });
    let reset_y = y0 + row_h * ShortcutSettings::COUNT as i32 + s(8);
    let reset_btn = LayoutRect { left: right - s(106), top: reset_y, right: right - s(14), bottom: reset_y + s(28) };
    let hint_rect = LayoutRect { left: left + s(16), top: reset_y, right: reset_btn.left - s(8), bottom: reset_y + s(28) };

    let section2_label_y = shortcuts_card.bottom + s(14);
    let y2 = section2_label_y + s(22);
    let row2_h = s(48);
    let input_card = LayoutRect { left, top: y2, right, bottom: y2 + row2_h * 2 };
    let toggles = [
        make_toggle_row(dpi, left, right, y2, row2_h, SettingsAction::ToggleForwardSystemShortcuts),
        make_toggle_row(dpi, left, right, y2 + row2_h, row2_h, SettingsAction::ToggleCapsForwarding),
    ];
    KeyboardTabLayout { section1_label_y, shortcuts_card, shortcut_rows, reset_btn, hint_rect, section2_label_y, input_card, toggles }
}

pub fn network_layout(client_width: i32, dpi: u32) -> NetworkTabLayout {
    let s = |v| scale_px(dpi, v);
    let sep_y = s(104);
    let pad = s(22);
    let left = pad;
    let right = client_width - pad;
    let y0 = sep_y + s(16);
    let row_h = s(60);
    let card = LayoutRect { left, top: y0, right, bottom: y0 + row_h * 3 };
    let toggles = [
        make_toggle_row(dpi, left, right, y0, row_h, SettingsAction::TogglePreferLanDirect),
        make_toggle_row(dpi, left, right, y0 + row_h, row_h, SettingsAction::ToggleTailnet),
        make_toggle_row(dpi, left, right, y0 + row_h * 2, row_h, SettingsAction::ToggleSyncedRelay),
    ];
    NetworkTabLayout { card, toggles }
}

pub fn hit_targets_for_tab(client_width: i32, dpi: u32, tab: SettingsTab) -> Vec<(LayoutRect, SettingsAction)> {
    match tab {
        SettingsTab::General => {
            let g = general_layout(client_width, dpi);
            let mut out = Vec::with_capacity(7);
            for t in g.toggles {
                out.push((t.hit_rect, t.action));
            }
            out.push((g.open_dir_btn, SettingsAction::OpenReceiveDir));
            out.push((g.auto_check_hit, SettingsAction::ToggleAutoCheckUpdates));
            out.push((g.check_updates_btn, SettingsAction::CheckForUpdates));
            out.push((g.auto_install_row.hit_rect, g.auto_install_row.action));
            out
        }
        SettingsTab::Security => security_layout(client_width, dpi).toggles.into_iter().map(|t| (t.hit_rect, t.action)).collect(),
        SettingsTab::Keyboard => {
            let k = keyboard_layout(client_width, dpi);
            let mut out = Vec::with_capacity(10);
            for (i, (_, edit)) in k.shortcut_rows.into_iter().enumerate() {
                out.push((edit, SettingsAction::EditShortcut(i)));
            }
            out.push((k.reset_btn, SettingsAction::ResetShortcuts));
            for t in k.toggles {
                out.push((t.hit_rect, t.action));
            }
            out
        }
        SettingsTab::Network => network_layout(client_width, dpi).toggles.into_iter().map(|t| (t.hit_rect, t.action)).collect(),
    }
}

pub fn hit_test_tab_content(client_width: i32, dpi: u32, tab: SettingsTab, x: i32, y: i32) -> Option<SettingsAction> {
    hit_targets_for_tab(client_width, dpi, tab).into_iter().find_map(|(rect, action)| rect.contains(x, y).then_some(action))
}

#[derive(Clone, Debug)]
pub struct ViewerTopBarLayout {
    pub name_right: i32,
    pub tabs: Vec<(usize, LayoutRect)>,
    pub add_btn: LayoutRect,
    pub net_pill: LayoutRect,
    pub mic_btn: LayoutRect,
    pub control_center: LayoutRect,
}

pub fn compute_viewer_topbar(
    client_width: i32,
    dpi: u32,
    toolbar_height_dips: i32,
    host_name_chars: usize,
    display_char_counts: &[usize],
    active_display: usize,
) -> ViewerTopBarLayout {
    let px = |v: i32| scale_px(dpi, v);
    let h = px(toolbar_height_dips);
    let cc_w = px(92);
    let control_center = LayoutRect { left: client_width - px(12) - cc_w, top: px(6), right: client_width - px(12), bottom: h - px(6) };
    let mic_btn = LayoutRect { left: control_center.left - px(36), top: px(6), right: control_center.left - px(8), bottom: h - px(6) };
    let right_limit = (mic_btn.left - px(8)).max(px(40));
    let net_w = px(96);
    let add_w = px(26);

    let max_name_w = if display_char_counts.len() > 2 { px(120) } else { px(180) };
    let reserved_right = net_w + px(8) + add_w + px(6);
    let name_cap = (right_limit - reserved_right - px(42)).clamp(px(44), max_name_w);
    let name_w = (host_name_chars as i32 * px(8)).clamp(px(56).min(name_cap), name_cap);
    let name_right = px(14) + name_w;
    let tabs_start = name_right + px(28);
    let max_tabs_right = (right_limit - reserved_right).max(tabs_start);
    let avail_tabs_w = (max_tabs_right - tabs_start).max(0);

    let tab_gap = px(4);
    let min_tab_w = px(42);
    let n = display_char_counts.len();
    let mut tabs = Vec::new();
    let mut x = tabs_start;

    if n > 0 && avail_tabs_w >= min_tab_w {
        let max_count = ((avail_tabs_w + tab_gap) / (min_tab_w + tab_gap)).max(1) as usize;
        let visible_count = n.min(max_count);
        let active = active_display.min(n - 1);
        let start = if visible_count >= n { 0 } else { active.saturating_sub(visible_count - 1).min(n - visible_count) };
        let slice = &display_char_counts[start..start + visible_count];
        let desired: Vec<i32> = slice.iter().map(|&chars| (chars as i32 * px(10) + px(24)).clamp(px(74), px(128))).collect();
        let gaps_total = (visible_count as i32 - 1) * tab_gap;
        let desired_total: i32 = desired.iter().sum::<i32>() + gaps_total;
        let target_span = avail_tabs_w - gaps_total;

        if desired_total <= avail_tabs_w {
            for (offset, &tw) in desired.iter().enumerate() {
                tabs.push((start + offset, LayoutRect { left: x, top: px(6), right: x + tw, bottom: h - px(6) }));
                x += tw + tab_gap;
            }
        } else {
            let desired_only: i32 = desired.iter().sum::<i32>().max(1);
            let extra_pool = (target_span - visible_count as i32 * min_tab_w).max(0);
            let desired_extra_sum: i32 = desired.iter().map(|&w| (w - min_tab_w).max(0)).sum();
            let mut remaining = target_span;
            for (offset, &dw) in desired.iter().enumerate() {
                let tw = if offset + 1 == visible_count {
                    remaining.max(min_tab_w)
                } else if desired_extra_sum > 0 {
                    min_tab_w + extra_pool * (dw - min_tab_w).max(0) / desired_extra_sum
                } else {
                    target_span * dw / desired_only
                };
                tabs.push((start + offset, LayoutRect { left: x, top: px(6), right: x + tw, bottom: h - px(6) }));
                x += tw + tab_gap;
                remaining -= tw;
            }
        }
    }

    let add_left = x.min((right_limit - net_w - px(8) - add_w).max(px(14)));
    let add_btn = LayoutRect { left: add_left, top: px(7), right: add_left + add_w, bottom: h - px(7) };
    let net_left = (add_btn.right + px(6)).min((right_limit - net_w).max(add_btn.right + px(2)));
    let net_pill = LayoutRect { left: net_left, top: px(6), right: (net_left + net_w).min(right_limit), bottom: h - px(6) };

    ViewerTopBarLayout { name_right, tabs, add_btn, net_pill, mic_btn, control_center }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn security_toggles_follow_visual_order_and_hit_their_switches() {
        for dpi in [84, 96, 108, 120, 144, 192] {
            let width = scale_px(dpi, 520);
            let layout = security_layout(width, dpi);
            assert_eq!(layout.toggles[1].action, SettingsAction::TogglePreventSleep);
            let mut bottom = layout.card.top;
            for toggle in layout.toggles {
                assert!(toggle.row_rect.top >= bottom && toggle.row_rect.bottom <= layout.card.bottom);
                bottom = toggle.row_rect.bottom;
                let (x, y) = toggle.switch_rect.center();
                assert_eq!(hit_test_tab_content(width, dpi, SettingsTab::Security, x, y), Some(toggle.action));
            }
        }
    }

    #[test]
    fn every_visible_settings_control_hits_its_exact_action_across_all_dpis() {
        for dpi in [84, 96, 108, 120, 144, 192] {
            let width = scale_px(dpi, 520);
            let height = scale_px(dpi, 648);
            let tabs = tab_bar_rects(width, dpi);
            for i in 0..tabs.len() {
                assert!(tabs[i].right > tabs[i].left && tabs[i].bottom > tabs[i].top);
                for j in (i + 1)..tabs.len() {
                    assert!(!tabs[i].overlaps(&tabs[j]), "tabs {i} and {j} overlap at {dpi} dpi");
                }
            }

            let expected_counts = [(SettingsTab::General, 7), (SettingsTab::Security, 5), (SettingsTab::Keyboard, 10), (SettingsTab::Network, 3)];
            for (tab, expected_len) in expected_counts {
                let targets = hit_targets_for_tab(width, dpi, tab);
                assert_eq!(targets.len(), expected_len, "unexpected target count on {tab:?} at {dpi} dpi");
                for (i, (rect, action)) in targets.iter().enumerate() {
                    assert!(rect.left >= 0 && rect.right <= width && rect.top >= 0 && rect.bottom <= height, "{action:?} out of bounds at {dpi} dpi");
                    assert!(rect.right > rect.left && rect.bottom > rect.top, "{action:?} empty at {dpi} dpi");
                    for (other_rect, other_action) in &targets[(i + 1)..] {
                        assert!(!rect.overlaps(other_rect), "{action:?} overlaps {other_action:?} at {dpi} dpi");
                    }
                    let (cx, cy) = rect.center();
                    assert_eq!(hit_test_tab_content(width, dpi, tab, cx, cy).as_ref(), Some(action), "center of {action:?} missed at {dpi} dpi");
                }
            }

            // Also verify painted switch centers land inside their hit rects on General.
            let g = general_layout(width, dpi);
            for t in &g.toggles {
                let (cx, cy) = t.switch_rect.center();
                assert_eq!(hit_test_tab_content(width, dpi, SettingsTab::General, cx, cy).as_ref(), Some(&t.action));
            }
            let (acx, acy) = g.auto_check_switch.center();
            assert_eq!(hit_test_tab_content(width, dpi, SettingsTab::General, acx, acy), Some(SettingsAction::ToggleAutoCheckUpdates));
            let (aix, aiy) = g.auto_install_row.switch_rect.center();
            assert_eq!(hit_test_tab_content(width, dpi, SettingsTab::General, aix, aiy), Some(SettingsAction::ToggleAutoInstallUpdates));
        }
    }

    #[test]
    fn viewer_topbar_never_overlaps_network_pill_or_control_center_with_many_long_displays() {
        for dpi in [84, 96, 108, 120, 144, 192] {
            for width_dips in [640, 960, 1280] {
                let width = scale_px(dpi, width_dips);
                let long_names = [18usize; 6];
                let bar = compute_viewer_topbar(width, dpi, 40, 16, &long_names, 5);
                if width_dips >= 960 {
                    assert_eq!(bar.tabs.len(), 6, "all 6 display tabs should fit at {width_dips} DIPs ({dpi} dpi)");
                }
                assert!(bar.tabs.iter().any(|(idx, _)| *idx == 5), "active display 5 must stay visible");

                let mut ordered: Vec<LayoutRect> = bar.tabs.iter().map(|(_, r)| *r).collect();
                ordered.extend([bar.add_btn, bar.net_pill, bar.mic_btn, bar.control_center]);
                for i in 0..ordered.len() {
                    assert!(ordered[i].right > ordered[i].left);
                    assert!(ordered[i].right <= width);
                    for j in (i + 1)..ordered.len() {
                        assert!(
                            !ordered[i].overlaps(&ordered[j]),
                            "topbar element {i} ({:?}) overlaps {j} ({:?}) at {width_dips} DIPs / {dpi} dpi",
                            ordered[i],
                            ordered[j]
                        );
                    }
                }
            }
        }
    }
}
