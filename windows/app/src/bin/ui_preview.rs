//! Strictly isolated GUI preview harness for capturing Windows UI alignment screenshots.
//! Contains synthetic preview data ONLY inside this standalone binary; never linked into QuietDesk.exe.

#[cfg(not(windows))]
fn main() {}

#[cfg(windows)]
fn main() {
    windows_preview::run();
}

#[cfg(windows)]
mod windows_preview {
    use quietdesk_windows::win::settings::Settings;
    use quietdesk_windows::win::settings_window::{SettingsTab, SettingsViewState, paint_settings_window};
    use quietdesk_windows::win::workspace_style::{FontRole, NavigationIcon, Surface, TextTone, Theme};
    use std::fs::{self, File};
    use std::io::BufWriter;
    use std::path::Path;
    use windows::Win32::Foundation::{COLORREF, HWND, LPARAM, LRESULT, RECT, WPARAM};
    use windows::Win32::Graphics::Gdi::*;
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::*;
    use windows::core::w;

    const fn rgb(hex: u32) -> COLORREF {
        COLORREF(((hex & 0xFF) << 16) | (hex & 0xFF00) | ((hex >> 16) & 0xFF))
    }

    fn draw_text(dc: HDC, theme: &Theme, role: FontRole, tone: TextTone, rect: RECT, text: &str, flags: DRAW_TEXT_FORMAT) {
        draw_text_color(dc, theme, role, theme.color(tone), rect, text, flags);
    }

    fn draw_text_color(dc: HDC, theme: &Theme, role: FontRole, color: COLORREF, rect: RECT, text: &str, flags: DRAW_TEXT_FORMAT) {
        let mut wide: Vec<u16> = text.encode_utf16().collect();
        let mut r = rect;
        unsafe {
            let saved = SaveDC(dc);
            SelectObject(dc, theme.font(role).into());
            SetTextColor(dc, color);
            SetBkMode(dc, TRANSPARENT);
            DrawTextW(dc, &mut wide, &mut r, flags | DT_NOPREFIX);
            let _ = RestoreDC(dc, saved);
        }
    }

    fn draw_alpha_rect(dc: HDC, rect: RECT, r: u8, g: u8, b: u8, alpha: u8) {
        unsafe {
            let w = (rect.right - rect.left).max(1);
            let h = (rect.bottom - rect.top).max(1);
            let mem = CreateCompatibleDC(Some(dc));
            let info = BITMAPINFO {
                bmiHeader: BITMAPINFOHEADER {
                    biSize: size_of::<BITMAPINFOHEADER>() as u32,
                    biWidth: 1,
                    biHeight: -1,
                    biPlanes: 1,
                    biBitCount: 32,
                    biCompression: BI_RGB.0,
                    ..Default::default()
                },
                ..Default::default()
            };
            let mut bits: *mut std::ffi::c_void = std::ptr::null_mut();
            let bmp = CreateDIBSection(Some(mem), &info, DIB_RGB_COLORS, &mut bits, None, 0).unwrap();
            if !bits.is_null() {
                let a = alpha as u32;
                let pr = ((r as u32 * a) / 255) as u8;
                let pg = ((g as u32 * a) / 255) as u8;
                let pb = ((b as u32 * a) / 255) as u8;
                let pixel = std::slice::from_raw_parts_mut(bits as *mut u8, 4);
                pixel[0] = pb;
                pixel[1] = pg;
                pixel[2] = pr;
                pixel[3] = alpha;
            }
            let old = SelectObject(mem, bmp.into());
            let bf = BLENDFUNCTION { BlendOp: AC_SRC_OVER as u8, BlendFlags: 0, SourceConstantAlpha: 255, AlphaFormat: AC_SRC_ALPHA as u8 };
            let _ = AlphaBlend(dc, rect.left, rect.top, w, h, mem, 0, 0, 1, 1, bf);
            SelectObject(mem, old);
            let _ = DeleteObject(bmp.into());
            let _ = DeleteDC(mem);
        }
    }

    fn draw_main_window(dc: HDC, client: RECT, theme: &Theme, show_banner: bool, show_more_tools: bool) {
        let s = |v: i32| theme.scale(v);
        theme.fill(dc, &client, Surface::Canvas);
        let sb_w = s(228);
        theme.draw_sidebar_flush(dc, sb_w, client.bottom);

        // Sidebar top: 我的设备 collapsible header
        let hdr_y = s(18);
        theme.draw_icon(dc, NavigationIcon::Computer, s(18), hdr_y + s(3), theme.color(TextTone::Secondary));
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: s(40), top: hdr_y, right: sb_w - s(36), bottom: hdr_y + s(22) },
            "我的设备",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_icon(dc, NavigationIcon::ChevronUp, sb_w - s(28), hdr_y + s(4), theme.color(TextTone::Muted));

        // Sidebar devices
        let devices = [("XIAOK", true, true), ("MacBook-Pro", true, false), ("Studio-Linux", false, false)];
        let mut y = s(52);
        for (name, online, selected) in devices {
            let row = RECT { left: s(10), top: y, right: sb_w - s(10), bottom: y + s(40) };
            if selected {
                theme.draw_round_box(dc, &row, 8, theme.sidebar_selection_color(), theme.sidebar_selection_color());
            }
            let cy = (row.top + row.bottom) / 2;
            if online {
                theme.dot(dc, row.left + s(11), cy, s(6), theme.online_dot_color());
            } else {
                theme.dot(dc, row.left + s(11), cy, s(6), rgb(0xC7C7CC));
            }
            let tile = RECT { left: row.left + s(22), top: cy - s(12), right: row.left + s(46), bottom: cy + s(12) };
            let tile_bg = if online { theme.primary_color() } else { rgb(0x8E8E93) };
            theme.draw_round_box(dc, &tile, 6, tile_bg, tile_bg);
            theme.draw_icon(dc, NavigationIcon::Computer, tile.left + s(5), tile.top + s(5), rgb(0xFFFFFF));
            draw_text(
                dc,
                theme,
                if selected { FontRole::Emphasis } else { FontRole::Body },
                if online { TextTone::Ink } else { TextTone::Muted },
                RECT { left: tile.right + s(10), top: row.top, right: row.right - s(8), bottom: row.bottom },
                name,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
            );
            y += s(44);
        }

        // Sidebar bottom fixed items (with 本机共享 preserved!)
        let bottom_h = s(36);
        let bottom_start = client.bottom - bottom_h * 4 - s(14);
        theme.fill(dc, &RECT { left: s(12), top: bottom_start - s(8), right: sb_w - s(12), bottom: bottom_start - s(7) }, Surface::Hairline);
        let bottom_items: [(NavigationIcon, &str, Option<&str>); 4] = [
            (NavigationIcon::Devices, "全部设备", None),
            (NavigationIcon::Sharing, "本机共享", Some("已开启")),
            (NavigationIcon::Network, "网络与线路", None),
            (NavigationIcon::Account, "账号", None),
        ];
        for (i, (icon, label, badge)) in bottom_items.iter().enumerate() {
            let ry = bottom_start + i as i32 * bottom_h;
            let cy = ry + bottom_h / 2;
            theme.draw_icon(dc, *icon, s(18), cy - s(7), theme.color(TextTone::Secondary));
            draw_text(
                dc,
                theme,
                FontRole::Body,
                TextTone::Ink,
                RECT { left: s(42), top: ry, right: sb_w - s(64), bottom: ry + bottom_h },
                label,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            if let Some(st) = badge {
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    TextTone::Emerald,
                    RECT { left: sb_w - s(62), top: ry, right: sb_w - s(14), bottom: ry + bottom_h },
                    st,
                    DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
                );
            }
        }

        // Right top single-row minimal bar
        let topbar_h = s(48);
        theme.fill(dc, &RECT { left: sb_w, top: topbar_h, right: client.right, bottom: topbar_h + 1 }, Surface::Hairline);
        let pill = RECT { left: sb_w + s(24), top: s(12), right: sb_w + s(84), bottom: s(36) };
        theme.draw_online_pill(dc, &pill, true, "在线");
        draw_text(
            dc,
            theme,
            FontRole::SectionTitle,
            TextTone::Ink,
            RECT { left: pill.right + s(12), top: 0, right: pill.right + s(140), bottom: topbar_h },
            "XIAOK",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_icon(dc, NavigationIcon::MoreVertical, pill.right + s(78), s(17), theme.color(TextTone::Muted));

        // Topbar right: 4 borderless icons + Windows 11 caption buttons
        theme.draw_caption_buttons(dc, &client, None, false, true, Surface::Canvas);
        let cap_w = s(126);
        let icons = [NavigationIcon::Folder, NavigationIcon::Bell, NavigationIcon::Account, NavigationIcon::Menu];
        for (i, icon) in icons.iter().enumerate() {
            let ix = client.right - cap_w - s(16) - (3 - i) as i32 * s(34) - s(20);
            let iy = s(16);
            theme.draw_icon(dc, *icon, ix, iy, theme.color(TextTone::Secondary));
            if i == 1 && show_banner {
                theme.dot(dc, ix + s(14), iy + s(2), s(6), theme.primary_color());
            }
        }

        let mut content_top = topbar_h + s(24);
        // Optional light-blue controlled banner
        if show_banner {
            let banner = RECT { left: sb_w, top: topbar_h + 1, right: client.right, bottom: topbar_h + s(41) };
            let (bg, border) = theme.banner_colors();
            theme.draw_solid_rect(dc, &banner, bg);
            theme.draw_solid_rect(dc, &RECT { left: banner.left, top: banner.bottom - 1, right: banner.right, bottom: banner.bottom }, border);
            let cy = (banner.top + banner.bottom) / 2;
            theme.draw_icon(dc, NavigationIcon::Computer, banner.left + s(24), cy - s(7), theme.primary_color());
            draw_text_color(
                dc,
                theme,
                FontRole::Emphasis,
                theme.primary_color(),
                RECT { left: banner.left + s(48), top: banner.top, right: banner.right - s(180), bottom: banner.bottom },
                "被控中 · 本机正在控制此电脑 · MacBook-Pro",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            let disc = RECT { left: banner.right - s(156), top: banner.top + s(7), right: banner.right - s(48), bottom: banner.bottom - s(7) };
            theme.draw_round_box(dc, &disc, 6, theme.surface_color(Surface::Card), border);
            draw_text(dc, theme, FontRole::Small, TextTone::Ink, disc, "断开所有远控", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
            theme.draw_icon(dc, NavigationIcon::ChevronDown, banner.right - s(32), cy - s(7), theme.color(TextTone::Secondary));
            content_top = banner.bottom + s(20);
        }

        // Hero preview card + seamless 5-slot quick action bar
        let pad_x = s(36);
        let card_l = sb_w + pad_x;
        let card_r = client.right - pad_x;
        let hero_h = s(318);
        let bar_h = s(50);
        let outer = RECT { left: card_l, top: content_top, right: card_r, bottom: content_top + hero_h + bar_h };
        theme.draw_round_box(dc, &outer, 14, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        let art = RECT { left: card_l + 1, top: content_top + 1, right: card_r - 1, bottom: content_top + hero_h };
        theme.draw_device_art(dc, &art, 12);
        // Centered translucent pill: 进入桌面 →
        let pill_w = s(148);
        let pill_h = s(42);
        let enter = RECT {
            left: (art.left + art.right - pill_w) / 2,
            top: (art.top + art.bottom - pill_h) / 2,
            right: (art.left + art.right + pill_w) / 2,
            bottom: (art.top + art.bottom + pill_h) / 2,
        };
        theme.draw_translucent_pill(dc, &enter, "进入桌面  →", false);

        // Seamless 5-slot action bar
        let bar_top = content_top + hero_h;
        theme.fill(dc, &RECT { left: card_l + 1, top: bar_top, right: card_r - 1, bottom: bar_top + 1 }, Surface::Hairline);
        let slots: [(NavigationIcon, &str); 5] = [
            (NavigationIcon::Folder, "文件传输"),
            (NavigationIcon::PlayBox, "观看模式"),
            (NavigationIcon::Terminal, "终端"),
            (NavigationIcon::Network, "端口映射"),
            (NavigationIcon::Devices, ""),
        ];
        let slot_w = (card_r - card_l) / 5;
        for (i, (icon, label)) in slots.iter().enumerate() {
            let sl = card_l + i as i32 * slot_w;
            let sr = if i == 4 { card_r } else { sl + slot_w };
            if i > 0 {
                theme.fill(dc, &RECT { left: sl, top: bar_top + s(12), right: sl + 1, bottom: bar_top + bar_h - s(12) }, Surface::Hairline);
            }
            let cy = bar_top + bar_h / 2;
            if label.is_empty() {
                theme.draw_icon(dc, *icon, (sl + sr - s(15)) / 2, cy - s(7), theme.color(TextTone::Secondary));
            } else {
                let cx = (sl + sr) / 2;
                theme.draw_icon(dc, *icon, cx - s(38), cy - s(7), theme.color(TextTone::Secondary));
                draw_text(
                    dc,
                    theme,
                    FontRole::Body,
                    TextTone::Ink,
                    RECT { left: cx - s(18), top: bar_top, right: sr - s(6), bottom: bar_top + bar_h },
                    label,
                    DT_LEFT | DT_SINGLELINE | DT_VCENTER,
                );
            }
        }

        // 应用快速启动 section
        let ql_title_y = outer.bottom + s(24);
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: card_l, top: ql_title_y, right: card_r, bottom: ql_title_y + s(22) },
            "应用快速启动",
            DT_LEFT | DT_SINGLELINE,
        );
        let ql_card = RECT { left: card_l, top: ql_title_y + s(30), right: card_r, bottom: (ql_title_y + s(112)).min(client.bottom - s(18)) };
        theme.draw_dashed_card(dc, &ql_card, 12);
        let qcx = (ql_card.left + ql_card.right) / 2;
        let qcy = (ql_card.top + ql_card.bottom) / 2;
        let plus_r = RECT { left: qcx - s(14), top: qcy - s(24), right: qcx + s(14), bottom: qcy + s(4) };
        theme.draw_round_box(dc, &plus_r, 14, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
        theme.draw_icon(dc, NavigationIcon::Add, qcx - s(7), qcy - s(17), theme.color(TextTone::Secondary));
        draw_text(
            dc,
            theme,
            FontRole::Small,
            TextTone::Muted,
            RECT { left: qcx - s(40), top: qcy + s(8), right: qcx + s(40), bottom: qcy + s(26) },
            "添加",
            DT_CENTER | DT_SINGLELINE,
        );

        // Optional 2-column "更多工具" modal overlay
        if show_more_tools {
            draw_alpha_rect(dc, client, 18, 20, 24, 90);
            let mw = s(490);
            let mh = s(386);
            let modal = RECT {
                left: (client.right - mw) / 2,
                top: (client.bottom - mh) / 2 + s(12),
                right: (client.right + mw) / 2,
                bottom: (client.bottom + mh) / 2 + s(12),
            };
            theme.draw_round_box(dc, &modal, 14, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            let pad = s(20);
            draw_text(
                dc,
                theme,
                FontRole::SectionTitle,
                TextTone::Ink,
                RECT { left: modal.left + pad, top: modal.top + s(16), right: modal.right - pad, bottom: modal.top + s(40) },
                "更多工具",
                DT_LEFT | DT_SINGLELINE,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: modal.left + pad, top: modal.top + s(40), right: modal.right - pad, bottom: modal.top + s(58) },
                "XIAOK · 所有远控扩展与网络诊断工具",
                DT_LEFT | DT_SINGLELINE,
            );

            let tools: [(NavigationIcon, &str, &str); 8] = [
                (NavigationIcon::Devices, "屏幕墙", "同时监看多台设备画面"),
                (NavigationIcon::Wifi, "局域网扫描", "发现同网段在线主机"),
                (NavigationIcon::Account, "设备 ID 连接", "输入 9 位设备 ID 快速连接"),
                (NavigationIcon::Wake, "远程唤醒 (WOL)", "发送魔术包唤醒局域网主机"),
                (NavigationIcon::Speed, "线路测速", "检测直连与中继链路延迟"),
                (NavigationIcon::Options, "连接选项", "调整画质、编解码与输入模式"),
                (NavigationIcon::Add, "新建连接", "手动填写地址与端口连接"),
                (NavigationIcon::Ready, "连接前就绪状态", "检查远端权限与可用状态"),
            ];
            let gap = s(10);
            let col_w = (modal.right - modal.left - 2 * pad - gap) / 2;
            let row_h = s(56);
            let sy = modal.top + s(68);
            let (kfill, kink) = theme.keycap_colors();
            for (i, (icon, title, desc)) in tools.iter().enumerate() {
                let col = (i % 2) as i32;
                let row = (i / 2) as i32;
                let r = RECT {
                    left: modal.left + pad + col * (col_w + gap),
                    top: sy + row * (row_h + gap),
                    right: modal.left + pad + col * (col_w + gap) + col_w,
                    bottom: sy + row * (row_h + gap) + row_h,
                };
                theme.draw_round_box(dc, &r, 10, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
                let badge = RECT { left: r.left + s(10), top: r.top + s(13), right: r.left + s(40), bottom: r.top + s(43) };
                theme.draw_round_box(dc, &badge, 8, kfill, kfill);
                theme.draw_icon(dc, *icon, badge.left + s(8), badge.top + s(8), kink);
                draw_text(
                    dc,
                    theme,
                    FontRole::Emphasis,
                    TextTone::Ink,
                    RECT { left: badge.right + s(10), top: r.top + s(10), right: r.right - s(8), bottom: r.top + s(28) },
                    title,
                    DT_LEFT | DT_SINGLELINE | DT_END_ELLIPSIS,
                );
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    TextTone::Muted,
                    RECT { left: badge.right + s(10), top: r.top + s(28), right: r.right - s(8), bottom: r.bottom - s(8) },
                    desc,
                    DT_LEFT | DT_SINGLELINE | DT_END_ELLIPSIS,
                );
            }
            let fy = modal.bottom - s(52);
            theme.fill(dc, &RECT { left: modal.left, top: fy, right: modal.right, bottom: fy + 1 }, Surface::Hairline);
            let close = RECT { left: modal.right - s(86), top: modal.bottom - s(42), right: modal.right - s(20), bottom: modal.bottom - s(12) };
            theme.draw_round_box(dc, &close, 7, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
            draw_text(dc, theme, FontRole::Body, TextTone::Ink, close, "关闭", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
        }
    }

    fn draw_remote_session(dc: HDC, client: RECT, theme: &Theme, show_hud: bool, show_control_center: bool, show_network_popover: bool) {
        let s = |v: i32| theme.scale(v);
        let bar_h = s(40);
        // Top integrated multi-display tab titlebar
        theme.fill(dc, &RECT { left: 0, top: 0, right: client.right, bottom: bar_h }, Surface::Toolbar);
        theme.fill(dc, &RECT { left: 0, top: bar_h, right: client.right, bottom: bar_h + 1 }, Surface::Hairline);

        // Left: device name + encryption shield
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: s(16), top: 0, right: s(80), bottom: bar_h },
            "XIAOK",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_icon(dc, NavigationIcon::Shield, s(68), s(13), theme.color(TextTone::Emerald));

        // Display tabs: [显示屏 1] (active white pill) [显示屏 2] [+]
        let tab1 = RECT { left: s(96), top: s(6), right: s(194), bottom: bar_h - s(6) };
        theme.draw_round_box(dc, &tab1, 7, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        theme.draw_icon(dc, NavigationIcon::Computer, tab1.left + s(10), tab1.top + s(7), theme.color(TextTone::Ink));
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: tab1.left + s(30), top: tab1.top, right: tab1.right - s(8), bottom: tab1.bottom },
            "显示屏 1",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );

        let tab2 = RECT { left: tab1.right + s(6), top: s(6), right: tab1.right + s(102), bottom: bar_h - s(6) };
        theme.draw_icon(dc, NavigationIcon::Computer, tab2.left + s(10), tab2.top + s(7), theme.color(TextTone::Muted));
        draw_text(
            dc,
            theme,
            FontRole::Body,
            TextTone::Secondary,
            RECT { left: tab2.left + s(30), top: tab2.top, right: tab2.right - s(6), bottom: tab2.bottom },
            "显示屏 2",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );

        let plus = RECT { left: tab2.right + s(4), top: s(8), right: tab2.right + s(28), bottom: bar_h - s(8) };
        theme.draw_icon(dc, NavigationIcon::Add, plus.left + s(5), plus.top + s(5), theme.color(TextTone::Secondary));

        // Green 4-bar signal + monospace timer 00:00:34
        let sig_x = plus.right + s(12);
        let sig_pill = RECT { left: sig_x, top: s(6), right: sig_x + s(96), bottom: bar_h - s(6) };
        if show_network_popover {
            theme.draw_round_box(dc, &sig_pill, 7, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        }
        theme.draw_signal_bars(dc, sig_pill.left + s(8), sig_pill.top + s(7), 4, theme.online_dot_color());
        draw_text(
            dc,
            theme,
            FontRole::Small,
            TextTone::Ink,
            RECT { left: sig_pill.left + s(30), top: sig_pill.top, right: sig_pill.right - s(6), bottom: sig_pill.bottom },
            "00:00:34",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );

        // Right: Mic + 控制中心 pill + Windows 11 caption buttons
        theme.draw_caption_buttons(dc, &client, None, false, true, Surface::Toolbar);
        let cap_w = s(126);
        let cc_btn = RECT { left: client.right - cap_w - s(106), top: s(6), right: client.right - cap_w - s(12), bottom: bar_h - s(6) };
        theme.draw_round_box(dc, &cc_btn, 7, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        theme.draw_icon(dc, NavigationIcon::Sliders, cc_btn.left + s(10), cc_btn.top + s(7), theme.color(TextTone::Ink));
        draw_text(
            dc,
            theme,
            FontRole::Body,
            TextTone::Ink,
            RECT { left: cc_btn.left + s(30), top: cc_btn.top, right: cc_btn.right - s(6), bottom: cc_btn.bottom },
            "控制中心",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_icon(dc, NavigationIcon::Mic, cc_btn.left - s(28), s(13), theme.color(TextTone::Secondary));

        // Remote desktop viewport (NO bottom 30px status bar!)
        let vp = RECT { left: 0, top: bar_h + 1, right: client.right, bottom: client.bottom };
        theme.draw_device_art(dc, &vp, 0);
        // Subtle simulated remote desktop window & taskbar inside viewport
        let win_r = RECT { left: vp.left + s(72), top: vp.top + s(46), right: vp.right - s(220), bottom: vp.bottom - s(92) };
        theme.draw_round_box(dc, &win_r, 10, rgb(0xFFFFFF), rgb(0xD8DCE4));
        theme.draw_solid_rect(dc, &RECT { left: win_r.left + 1, top: win_r.top + 1, right: win_r.right - 1, bottom: win_r.top + s(32) }, rgb(0xF3F4F6));
        draw_text(
            dc,
            theme,
            FontRole::Small,
            TextTone::Secondary,
            RECT { left: win_r.left + s(14), top: win_r.top, right: win_r.right - s(14), bottom: win_r.top + s(32) },
            "工作区 — Visual Studio Code (远端主机 XIAOK)",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        draw_text_color(
            dc,
            theme,
            FontRole::Code,
            rgb(0x1D1D1F),
            RECT { left: win_r.left + s(20), top: win_r.top + s(48), right: win_r.right - s(20), bottom: win_r.top + s(76) },
            "fn connect_peer(route: Route) -> Result<Session>",
            DT_LEFT | DT_SINGLELINE,
        );
        draw_text_color(
            dc,
            theme,
            FontRole::Small,
            rgb(0x53555B),
            RECT { left: win_r.left + s(20), top: win_r.top + s(80), right: win_r.right - s(20), bottom: win_r.top + s(106) },
            "// 已建立端到端加密直连通道 · HEVC 4:4:4 60 fps",
            DT_LEFT | DT_SINGLELINE,
        );

        // Simulated remote Windows 11 taskbar at bottom of remote screen
        let tb = RECT { left: vp.left, top: vp.bottom - s(36), right: vp.right, bottom: vp.bottom };
        draw_alpha_rect(dc, tb, 240, 244, 250, 225);
        let tb_cx = (tb.left + tb.right) / 2;
        for i in -2..=2 {
            let ir = RECT { left: tb_cx + i * s(30) - s(9), top: tb.top + s(9), right: tb_cx + i * s(30) + s(9), bottom: tb.bottom - s(9) };
            let col = match i {
                -2 => rgb(0x0078D4),
                -1 => rgb(0xE8A838),
                0 => rgb(0x0965C9),
                1 => rgb(0x28C65C),
                _ => rgb(0x6E6E73),
            };
            theme.draw_round_box(dc, &ir, 4, col, col);
        }

        // Bottom-right transparent monospace HUD (above remote taskbar!)
        if show_hud {
            let lines = ["00:00:34", "UDP LAN", "60 fps", "4.2 Mbps", "2 ms", "2560×1440", "0.0% 丢包", "30 Mbps"];
            let hud_w = s(134);
            let line_h = s(17);
            let hud_h = s(16) + line_h * lines.len() as i32;
            let hud = RECT { left: vp.right - s(16) - hud_w, top: tb.top - s(14) - hud_h, right: vp.right - s(16), bottom: tb.top - s(14) };
            draw_alpha_rect(dc, hud, 20, 20, 23, 198);
            for (i, line) in lines.iter().enumerate() {
                let lr = RECT {
                    left: hud.left + s(12),
                    top: hud.top + s(8) + i as i32 * line_h,
                    right: hud.right - s(10),
                    bottom: hud.top + s(8) + (i as i32 + 1) * line_h,
                };
                draw_text_color(dc, theme, FontRole::Small, rgb(0xF5F5F7), lr, line, DT_LEFT | DT_SINGLELINE | DT_VCENTER);
            }
        }

        // Optional 2x2 Network Metrics Popover
        if show_network_popover {
            let pw = s(296);
            let ph = s(248);
            let pop = RECT { left: sig_pill.left, top: bar_h + s(6), right: sig_pill.left + pw, bottom: bar_h + s(6) + ph };
            theme.draw_round_box(dc, &pop, 12, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            theme.draw_signal_bars(dc, pop.left + s(16), pop.top + s(16), 4, theme.online_dot_color());
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                TextTone::Ink,
                RECT { left: pop.left + s(38), top: pop.top + s(12), right: pop.right - s(80), bottom: pop.top + s(34) },
                "当前网络流畅",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Emerald,
                RECT { left: pop.right - s(80), top: pop.top + s(12), right: pop.right - s(16), bottom: pop.top + s(34) },
                "直连 LAN",
                DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
            );

            let tiles = [("延迟", "2 ms"), ("帧率", "60 fps"), ("实时速率", "4.2 Mbps"), ("丢包率", "0.0%")];
            let pad = s(14);
            let gap = s(8);
            let tw = (pw - 2 * pad - gap) / 2;
            let th = s(50);
            let ty = pop.top + s(44);
            for (i, (k, v)) in tiles.iter().enumerate() {
                let col = (i % 2) as i32;
                let row = (i / 2) as i32;
                let r = RECT {
                    left: pop.left + pad + col * (tw + gap),
                    top: ty + row * (th + gap),
                    right: pop.left + pad + col * (tw + gap) + tw,
                    bottom: ty + row * (th + gap) + th,
                };
                theme.draw_round_box(dc, &r, 8, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Inset));
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    TextTone::Muted,
                    RECT { left: r.left + s(10), top: r.top + s(6), right: r.right - s(8), bottom: r.top + s(22) },
                    k,
                    DT_LEFT | DT_SINGLELINE,
                );
                draw_text(
                    dc,
                    theme,
                    FontRole::Emphasis,
                    TextTone::Ink,
                    RECT { left: r.left + s(10), top: r.top + s(23), right: r.right - s(8), bottom: r.bottom - s(6) },
                    v,
                    DT_LEFT | DT_SINGLELINE,
                );
            }
            let info_y = ty + 2 * th + gap + s(10);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: pop.left + pad, top: info_y, right: pop.right - pad, bottom: info_y + s(18) },
                "UDP 视频 · 2560×1440 · 原画 HEVC 4:4:4",
                DT_LEFT | DT_SINGLELINE,
            );
            let sep_y = info_y + s(24);
            theme.fill(dc, &RECT { left: pop.left + pad, top: sep_y, right: pop.right - pad, bottom: sep_y + 1 }, Surface::Hairline);
            let sw_row_y = sep_y + s(8);
            draw_text(
                dc,
                theme,
                FontRole::Body,
                TextTone::Ink,
                RECT { left: pop.left + pad, top: sw_row_y, right: pop.right - s(64), bottom: sw_row_y + s(26) },
                "右下角悬浮展示状态信息",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            theme.draw_toggle_switch(
                dc,
                &RECT { left: pop.right - pad - s(36), top: sw_row_y + s(3), right: pop.right - pad, bottom: sw_row_y + s(23) },
                true,
                true,
            );
            let link_y = sw_row_y + s(30);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Accent,
                RECT { left: pop.left + pad, top: link_y, right: pop.right - pad, bottom: link_y + s(20) },
                "查看详细数据  >",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
        }

        // Optional Control Center 7-category cascading menu
        if show_control_center {
            let mw = s(248);
            let row_h = s(32);
            let mh = s(12) + row_h * 11 + s(26);
            let menu = RECT { left: cc_btn.right - mw, top: bar_h + s(6), right: cc_btn.right, bottom: bar_h + s(6) + mh };
            theme.draw_round_box(dc, &menu, 12, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));

            enum Entry {
                Item(NavigationIcon, &'static str, &'static str, bool, bool),
                Sep,
            }
            let entries = [
                Entry::Item(NavigationIcon::Computer, "显示屏 1", "", true, false),
                Entry::Item(NavigationIcon::SwitchScreen, "切换下一个屏幕", "Ctrl+Alt+N", false, false),
                Entry::Sep,
                Entry::Item(NavigationIcon::Options, "画质", "", true, false),
                Entry::Item(NavigationIcon::Devices, "窗口", "", true, false),
                Entry::Item(NavigationIcon::Sound, "声音", "", true, false),
                Entry::Item(NavigationIcon::Shield, "安全", "", true, false),
                Entry::Item(NavigationIcon::Keyboard, "外设", "", true, false),
                Entry::Item(NavigationIcon::Folder, "工具", "", true, false),
                Entry::Item(NavigationIcon::More, "更多", "", true, false),
                Entry::Sep,
                Entry::Item(NavigationIcon::FullScreen, "进入全屏", "Ctrl+Alt+Enter", false, false),
                Entry::Item(NavigationIcon::ExitDoor, "退出远控", "", false, true),
            ];
            let mut cy = menu.top + s(8);
            for entry in entries {
                match entry {
                    Entry::Sep => {
                        cy += s(4);
                        theme.fill(dc, &RECT { left: menu.left + s(12), top: cy, right: menu.right - s(12), bottom: cy + 1 }, Surface::Hairline);
                        cy += s(6);
                    }
                    Entry::Item(icon, label, shortcut, has_sub, danger) => {
                        let fg = if danger { theme.danger_color() } else { theme.color(TextTone::Ink) };
                        let ic = if danger { theme.danger_color() } else { theme.color(TextTone::Secondary) };
                        theme.draw_icon(dc, icon, menu.left + s(14), cy + s(9), ic);
                        draw_text_color(
                            dc,
                            theme,
                            FontRole::Body,
                            fg,
                            RECT { left: menu.left + s(38), top: cy, right: menu.right - s(86), bottom: cy + row_h },
                            label,
                            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
                        );
                        if has_sub {
                            theme.draw_icon(dc, NavigationIcon::ChevronRight, menu.right - s(22), cy + s(9), theme.color(TextTone::Muted));
                        } else if !shortcut.is_empty() {
                            draw_text(
                                dc,
                                theme,
                                FontRole::Small,
                                TextTone::Muted,
                                RECT { left: menu.right - s(92), top: cy, right: menu.right - s(14), bottom: cy + row_h },
                                shortcut,
                                DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
                            );
                        }
                        cy += row_h;
                    }
                }
            }
        }
    }

    fn draw_file_transfer(dc: HDC, client: RECT, theme: &Theme) {
        let s = |v: i32| theme.scale(v);
        theme.fill(dc, &client, Surface::Canvas);
        // Custom titlebar
        let title_h = s(38);
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: s(16), top: 0, right: s(240), bottom: title_h },
            "文件传输 · XIAOK",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_caption_buttons(dc, &client, None, false, true, Surface::Canvas);
        theme.fill(dc, &RECT { left: 0, top: title_h, right: client.right, bottom: title_h + 1 }, Surface::Hairline);

        // Action bar
        let ab_top = title_h + s(10);
        let ab_h = s(38);
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: s(20), top: ab_top, right: s(180), bottom: ab_top + ab_h },
            "DESKTOP-WIN11",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        let local_pill = RECT { left: s(156), top: ab_top + s(8), right: s(200), bottom: ab_top + s(30) };
        theme.draw_status_pill(dc, &local_pill, "本机", theme.surface_color(Surface::Inset), theme.color(TextTone::Secondary), None);

        let cx = client.right / 2;
        let send_r = RECT { left: cx - s(96), top: ab_top + s(5), right: cx - s(6), bottom: ab_top + s(33) };
        theme.draw_round_box(dc, &send_r, 7, theme.primary_color(), theme.primary_color());
        draw_text_color(dc, theme, FontRole::Small, rgb(0xFFFFFF), send_r, "发送  →", DT_CENTER | DT_SINGLELINE | DT_VCENTER);
        let send_l = RECT { left: cx + s(6), top: ab_top + s(5), right: cx + s(96), bottom: ab_top + s(33) };
        theme.draw_round_box(dc, &send_l, 7, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
        draw_text(dc, theme, FontRole::Small, TextTone::Ink, send_l, "←  发送", DT_CENTER | DT_SINGLELINE | DT_VCENTER);

        let remote_pill = RECT { left: client.right - s(66), top: ab_top + s(8), right: client.right - s(20), bottom: ab_top + s(30) };
        theme.draw_status_pill(dc, &remote_pill, "远端", theme.emerald_fill_color(), theme.color(TextTone::Emerald), None);
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: client.right - s(160), top: ab_top, right: remote_pill.left - s(10), bottom: ab_top + ab_h },
            "XIAOK",
            DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
        );

        // Dual-pane file browser cards
        let panes_top = ab_top + ab_h + s(10);
        let panes_bottom = client.bottom - s(134);
        let gap = s(14);
        let pane_w = (client.right - s(40) - gap) / 2;

        let draw_pane = |left: i32, path: &str, rows: &[(&str, bool, &str, &str)]| {
            let card = RECT { left, top: panes_top, right: left + pane_w, bottom: panes_bottom };
            theme.draw_round_box(dc, &card, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
            // Nav icons + path bar
            let nav_y = card.top + s(10);
            theme.draw_icon(dc, NavigationIcon::ArrowLeft, card.left + s(12), nav_y + s(5), theme.color(TextTone::Secondary));
            theme.draw_icon(dc, NavigationIcon::ArrowUp, card.left + s(34), nav_y + s(5), theme.color(TextTone::Secondary));
            theme.draw_icon(dc, NavigationIcon::Refresh, card.left + s(56), nav_y + s(5), theme.color(TextTone::Secondary));
            let path_r = RECT { left: card.left + s(80), top: nav_y, right: card.right - s(12), bottom: nav_y + s(26) };
            theme.draw_round_box(dc, &path_r, 6, theme.surface_color(Surface::Inset), theme.surface_color(Surface::Hairline));
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Secondary,
                RECT { left: path_r.left + s(8), top: path_r.top, right: path_r.right - s(8), bottom: path_r.bottom },
                path,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
            );
            let hdr_y = nav_y + s(34);
            theme.fill(dc, &RECT { left: card.left, top: hdr_y, right: card.right, bottom: hdr_y + 1 }, Surface::Hairline);
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: card.left + s(14), top: hdr_y + s(4), right: card.left + s(180), bottom: hdr_y + s(24) },
                "名称",
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: card.right - s(150), top: hdr_y + s(4), right: card.right - s(76), bottom: hdr_y + s(24) },
                "修改日期",
                DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: card.right - s(72), top: hdr_y + s(4), right: card.right - s(14), bottom: hdr_y + s(24) },
                "大小",
                DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
            );
            let list_y = hdr_y + s(26);
            theme.fill(dc, &RECT { left: card.left, top: list_y, right: card.right, bottom: list_y + 1 }, Surface::Hairline);
            let rh = s(34);
            for (i, (name, is_dir, date, size)) in rows.iter().enumerate() {
                let ry = list_y + s(4) + i as i32 * rh;
                if i == 1 {
                    theme.draw_round_box(
                        dc,
                        &RECT { left: card.left + s(6), top: ry, right: card.right - s(6), bottom: ry + rh - s(2) },
                        6,
                        theme.sidebar_selection_color(),
                        theme.sidebar_selection_color(),
                    );
                }
                let ic = if *is_dir { NavigationIcon::Folder } else { NavigationIcon::File };
                let ic_col = if *is_dir { theme.primary_color() } else { theme.color(TextTone::Secondary) };
                theme.draw_icon(dc, ic, card.left + s(14), ry + s(9), ic_col);
                draw_text(
                    dc,
                    theme,
                    FontRole::Body,
                    TextTone::Ink,
                    RECT { left: card.left + s(36), top: ry, right: card.right - s(154), bottom: ry + rh },
                    name,
                    DT_LEFT | DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS,
                );
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    TextTone::Muted,
                    RECT { left: card.right - s(150), top: ry, right: card.right - s(76), bottom: ry + rh },
                    date,
                    DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
                );
                draw_text(
                    dc,
                    theme,
                    FontRole::Small,
                    TextTone::Muted,
                    RECT { left: card.right - s(72), top: ry, right: card.right - s(14), bottom: ry + rh },
                    size,
                    DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
                );
            }
        };

        draw_pane(
            s(20),
            "C:\\Users\\Administrator\\Documents",
            &[
                ("项目文档", true, "今天 14:20", "--"),
                ("QuietDesk-Release-Notes.pdf", false, "今天 13:05", "4.8 MB"),
                ("设计规范_2026.fig", false, "昨天 19:42", "28.4 MB"),
                ("截图归档", true, "12月15日", "--"),
                ("network_trace.pcap", false, "12月14日", "12.1 MB"),
            ],
        );
        draw_pane(
            s(20) + pane_w + gap,
            "D:\\Workspace\\QuietDesk",
            &[
                ("builds", true, "今天 16:08", "--"),
                ("QuietDesk-Setup-x64.exe", false, "今天 15:52", "18.6 MB"),
                ("session_recording.mp4", false, "今天 11:30", "64.2 MB"),
                ("configs", true, "昨天 22:10", "--"),
                ("benchmark_report.csv", false, "12月12日", "842 KB"),
            ],
        );

        // Bottom transfer list card
        let tl_card = RECT { left: s(20), top: panes_bottom + s(12), right: client.right - s(20), bottom: client.bottom - s(16) };
        theme.draw_round_box(dc, &tl_card, 10, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: tl_card.left + s(14), top: tl_card.top + s(8), right: tl_card.left + s(140), bottom: tl_card.top + s(32) },
            "传输列表",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        draw_text(
            dc,
            theme,
            FontRole::Small,
            TextTone::Accent,
            RECT { left: tl_card.right - s(120), top: tl_card.top + s(8), right: tl_card.right - s(14), bottom: tl_card.top + s(32) },
            "清除完结任务",
            DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.fill(dc, &RECT { left: tl_card.left, top: tl_card.top + s(36), right: tl_card.right, bottom: tl_card.top + s(37) }, Surface::Hairline);

        let r1 = tl_card.top + s(44);
        theme.draw_icon(dc, NavigationIcon::CheckCircle, tl_card.left + s(16), r1 + s(7), theme.online_dot_color());
        draw_text(
            dc,
            theme,
            FontRole::Body,
            TextTone::Ink,
            RECT { left: tl_card.left + s(38), top: r1, right: tl_card.left + s(300), bottom: r1 + s(28) },
            "QuietDesk-Setup-x64.exe",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        let dir_pill = RECT { left: tl_card.left + s(310), top: r1 + s(4), right: tl_card.left + s(396), bottom: r1 + s(24) };
        theme.draw_status_pill(dc, &dir_pill, "远端 → 本机", theme.surface_color(Surface::Inset), theme.color(TextTone::Secondary), None);
        let ok_pill = RECT { left: tl_card.right - s(156), top: r1 + s(4), right: tl_card.right - s(94), bottom: r1 + s(24) };
        theme.draw_status_pill(dc, &ok_pill, "已接收", theme.emerald_fill_color(), theme.color(TextTone::Emerald), None);
        draw_text(
            dc,
            theme,
            FontRole::Small,
            TextTone::Muted,
            RECT { left: tl_card.right - s(88), top: r1, right: tl_card.right - s(14), bottom: r1 + s(28) },
            "18.6 MB",
            DT_RIGHT | DT_SINGLELINE | DT_VCENTER,
        );
    }

    fn draw_port_mapping(dc: HDC, client: RECT, theme: &Theme) {
        let s = |v: i32| theme.scale(v);
        theme.fill(dc, &client, Surface::Canvas);
        // Titlebar
        let title_h = s(38);
        draw_text(
            dc,
            theme,
            FontRole::Emphasis,
            TextTone::Ink,
            RECT { left: s(16), top: 0, right: s(240), bottom: title_h },
            "端口映射 · XIAOK",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        theme.draw_caption_buttons(dc, &client, None, false, false, Surface::Canvas);
        theme.fill(dc, &RECT { left: 0, top: title_h, right: client.right, bottom: title_h + 1 }, Surface::Hairline);

        // Header row
        let hdr_top = title_h + s(16);
        draw_text(
            dc,
            theme,
            FontRole::SectionTitle,
            TextTone::Ink,
            RECT { left: s(24), top: hdr_top, right: s(110), bottom: hdr_top + s(32) },
            "XIAOK",
            DT_LEFT | DT_SINGLELINE | DT_VCENTER,
        );
        let conn_pill = RECT { left: s(96), top: hdr_top + s(5), right: s(166), bottom: hdr_top + s(27) };
        theme.draw_status_pill(dc, &conn_pill, "已连接", theme.emerald_fill_color(), theme.color(TextTone::Emerald), Some(theme.online_dot_color()));
        let add_btn = RECT { left: client.right - s(124), top: hdr_top, right: client.right - s(24), bottom: hdr_top + s(32) };
        theme.draw_round_box(dc, &add_btn, 8, theme.primary_color(), theme.primary_color());
        draw_text_color(dc, theme, FontRole::Small, rgb(0xFFFFFF), add_btn, "+ 添加规则", DT_CENTER | DT_SINGLELINE | DT_VCENTER);

        // Rounded table card
        let card = RECT { left: s(24), top: hdr_top + s(48), right: client.right - s(24), bottom: client.bottom - s(24) };
        theme.draw_round_box(dc, &card, 12, theme.surface_color(Surface::Card), theme.surface_color(Surface::Hairline));
        let cols = [
            (s(16), s(130), "名称"),
            (s(146), s(96), "本地端口"),
            (s(246), s(116), "目标地址"),
            (s(366), s(82), "目标端口"),
            (s(452), s(96), "状态"),
            (s(552), s(82), "操作"),
        ];
        let th_h = s(38);
        for (x, w, label) in cols {
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Muted,
                RECT { left: card.left + x, top: card.top, right: card.left + x + w, bottom: card.top + th_h },
                label,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
        }
        theme.fill(dc, &RECT { left: card.left, top: card.top + th_h, right: card.right, bottom: card.top + th_h + 1 }, Surface::Hairline);

        let rules = [
            ("Web 开发预览", "127.0.0.1:5173", "127.0.0.1", "5173", true),
            ("PostgreSQL", "127.0.0.1:15432", "127.0.0.1", "5432", true),
            ("SSH 调试隧道", "127.0.0.1:2222", "192.168.1.20", "22", false),
            ("Redis 缓存", "127.0.0.1:16379", "127.0.0.1", "6379", true),
        ];
        let rh = s(52);
        for (i, (name, lport, host, tport, running)) in rules.iter().enumerate() {
            let ry = card.top + th_h + 1 + i as i32 * rh;
            if i > 0 {
                theme.fill(dc, &RECT { left: card.left + s(16), top: ry, right: card.right - s(16), bottom: ry + 1 }, Surface::Hairline);
            }
            draw_text(
                dc,
                theme,
                FontRole::Emphasis,
                TextTone::Ink,
                RECT { left: card.left + cols[0].0, top: ry, right: card.left + cols[0].0 + cols[0].1, bottom: ry + rh },
                name,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Secondary,
                RECT { left: card.left + cols[1].0, top: ry, right: card.left + cols[1].0 + cols[1].1, bottom: ry + rh },
                lport,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Secondary,
                RECT { left: card.left + cols[2].0, top: ry, right: card.left + cols[2].0 + cols[2].1, bottom: ry + rh },
                host,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            draw_text(
                dc,
                theme,
                FontRole::Small,
                TextTone::Secondary,
                RECT { left: card.left + cols[3].0, top: ry, right: card.left + cols[3].0 + cols[3].1, bottom: ry + rh },
                tport,
                DT_LEFT | DT_SINGLELINE | DT_VCENTER,
            );
            let st_pill = RECT { left: card.left + cols[4].0, top: ry + s(15), right: card.left + cols[4].0 + s(72), bottom: ry + s(37) };
            if *running {
                theme.draw_status_pill(dc, &st_pill, "运行中", theme.emerald_fill_color(), theme.color(TextTone::Emerald), Some(theme.online_dot_color()));
            } else {
                theme.draw_status_pill(dc, &st_pill, "已停用", theme.surface_color(Surface::Inset), theme.color(TextTone::Muted), Some(rgb(0xAEAEB2)));
            }
            let sw = RECT { left: card.left + cols[5].0, top: ry + s(15), right: card.left + cols[5].0 + s(38), bottom: ry + s(37) };
            theme.draw_toggle_switch(dc, &sw, *running, true);
        }
    }

    unsafe extern "system" fn preview_wnd_proc(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
        unsafe { DefWindowProcW(window, message, wparam, lparam) }
    }

    fn capture_window_png<F: Fn(HDC, RECT, &Theme)>(path: &Path, dip_w: i32, dip_h: i32, dpi: u32, paint_fn: F) {
        let theme = Theme::new(dpi);
        let w = theme.scale(dip_w);
        let h = theme.scale(dip_h);

        unsafe {
            let instance = GetModuleHandleW(None).unwrap();
            let class = w!("QuietDeskPreviewWindow");
            let wc = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                lpfnWndProc: Some(preview_wnd_proc),
                hInstance: instance.into(),
                lpszClassName: class,
                ..Default::default()
            };
            let _ = RegisterClassExW(&wc);
            // Real native Win32 popup window on the desktop with DWM rounded corners
            let hwnd = CreateWindowExW(
                WINDOW_EX_STYLE(0),
                class,
                w!("QuietDesk UI Preview"),
                WS_POPUP | WS_VISIBLE,
                80,
                60,
                w,
                h,
                None,
                None,
                Some(instance.into()),
                None,
            )
            .unwrap();
            theme.apply_window_frame(hwnd);

            let screen_dc = GetDC(Some(hwnd));
            let mem_dc = CreateCompatibleDC(Some(screen_dc));
            let info = BITMAPINFO {
                bmiHeader: BITMAPINFOHEADER {
                    biSize: size_of::<BITMAPINFOHEADER>() as u32,
                    biWidth: w,
                    biHeight: -h,
                    biPlanes: 1,
                    biBitCount: 32,
                    biCompression: BI_RGB.0,
                    ..Default::default()
                },
                ..Default::default()
            };
            let mut bits: *mut std::ffi::c_void = std::ptr::null_mut();
            let bmp = CreateDIBSection(Some(mem_dc), &info, DIB_RGB_COLORS, &mut bits, None, 0).unwrap();
            let old = SelectObject(mem_dc, bmp.into());

            let client = RECT { left: 0, top: 0, right: w, bottom: h };
            paint_fn(mem_dc, client, &theme);
            // Present to the live desktop window too
            let _ = BitBlt(screen_dc, 0, 0, w, h, Some(mem_dc), 0, 0, SRCCOPY);
            let _ = GdiFlush();

            let src = std::slice::from_raw_parts(bits as *const u8, (w * h * 4) as usize);
            let mut rgba = vec![0u8; (w * h * 4) as usize];
            for i in 0..(w * h) as usize {
                rgba[i * 4] = src[i * 4 + 2];
                rgba[i * 4 + 1] = src[i * 4 + 1];
                rgba[i * 4 + 2] = src[i * 4];
                rgba[i * 4 + 3] = 255;
            }

            let file = File::create(path).unwrap();
            let mut encoder = png::Encoder::new(BufWriter::new(file), w as u32, h as u32);
            encoder.set_color(png::ColorType::Rgba);
            encoder.set_depth(png::BitDepth::Eight);
            let mut writer = encoder.write_header().unwrap();
            writer.write_image_data(&rgba).unwrap();

            SelectObject(mem_dc, old);
            let _ = DeleteObject(bmp.into());
            let _ = DeleteDC(mem_dc);
            let _ = ReleaseDC(Some(hwnd), screen_dc);
            let _ = DestroyWindow(hwnd);
        }
    }

    pub fn run() {
        let out_dir = std::env::args().nth(1).unwrap_or_else(|| r"C:\Users\Administrator\repos\QuietDesk\outputs\windows-ui-preview".to_string());
        let out = Path::new(&out_dir);
        fs::create_dir_all(out).unwrap();
        let dpi = 144; // 150% HiDPI crisp Windows rendering

        capture_window_png(&out.join("01_win_main_window.png"), 1060, 660, dpi, |dc, client, theme| {
            draw_main_window(dc, client, theme, false, false);
        });
        capture_window_png(&out.join("02_win_banner_and_more_tools.png"), 1060, 660, dpi, |dc, client, theme| {
            draw_main_window(dc, client, theme, true, true);
        });
        capture_window_png(&out.join("03_win_remote_session_window.png"), 1120, 680, dpi, |dc, client, theme| {
            draw_remote_session(dc, client, theme, true, false, false);
        });
        capture_window_png(&out.join("04_win_control_center_menu.png"), 1120, 680, dpi, |dc, client, theme| {
            draw_remote_session(dc, client, theme, true, true, false);
        });
        capture_window_png(&out.join("05_win_network_metrics_popover.png"), 1120, 680, dpi, |dc, client, theme| {
            draw_remote_session(dc, client, theme, true, false, true);
        });

        let settings = Settings::default();
        for (filename, tab, h) in [
            ("06a_win_settings_general.png", SettingsTab::General, 530),
            ("06b_win_settings_security.png", SettingsTab::Security, 430),
            ("06c_win_settings_keyboard.png", SettingsTab::Keyboard, 648),
        ] {
            let mut view = SettingsViewState::from_settings(&settings);
            view.tab = tab;
            capture_window_png(&out.join(filename), 520, h, dpi, |dc, client, theme| {
                paint_settings_window(dc, client, theme, &view, None);
            });
        }

        capture_window_png(&out.join("07a_win_file_transfer.png"), 920, 600, dpi, |dc, client, theme| {
            draw_file_transfer(dc, client, theme);
        });
        capture_window_png(&out.join("07b_win_port_mapping.png"), 690, 400, dpi, |dc, client, theme| {
            draw_port_mapping(dc, client, theme);
        });

        println!("Generated all 10 Windows UI preview screenshots in {}", out.display());
    }
}
