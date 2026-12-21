//! One native message loop. Rendering is always available during a nested
//! consent dialog, but state changes are serialized on the desktop controller.
use super::*;

struct WindowState {
    workspace: Rc<Workspace>,
    tray: tray::Tray,
    main: RefCell<Main>,
    pending: RefCell<VecDeque<(u32, WPARAM, LPARAM)>>,
}

fn queue_pending_event(pending: &mut VecDeque<(u32, WPARAM, LPARAM)>, message: u32, wparam: WPARAM, lparam: LPARAM) {
    // SetWindowText and list updates send synchronous non-zero notifications (EN_CHANGE, CBN_SELCHANGE, etc.).
    // Never replay those as user edits, while preserving BN_CLICKED / menu commands and coalesced timers.
    if message == WM_COMMAND {
        let notification = ((wparam.0 >> 16) & 0xFFFF) as u32;
        if notification != BN_CLICKED {
            return;
        }
    } else if message == WM_TIMER {
        pending.retain(|(kind, wp, _)| !(*kind == WM_TIMER && *wp == wparam));
    } else if matches!(message, WM_HOST_NOTICE | WM_DISPLAYCHANGE | WM_UPDATE_EVENT | WM_ACTIVATEAPP | WM_SETTINGS_CHANGED | WM_SETTINGS_CLOSED) {
        pending.retain(|(kind, _, _)| *kind != message);
    }
    pending.push_back((message, wparam, lparam));
}

impl WindowState {
    fn dispatch(&self, message: u32, wparam: WPARAM, lparam: LPARAM) {
        let Ok(mut main) = self.main.try_borrow_mut() else {
            queue_pending_event(&mut self.pending.borrow_mut(), message, wparam, lparam);
            return;
        };
        let mut event = Some((message, wparam, lparam));
        while let Some((message, wparam, lparam)) = event {
            let previous = self.workspace.page();
            main.dispatch_event(message, wparam, lparam);
            if self.workspace.page() != previous {
                main.leave_page(previous);
            }
            event = self.pending.borrow_mut().pop_front();
        }
        self.tray.refresh(main.account_share.sharing);
    }

    fn table_notification(&self, header: &NMHDR) -> bool {
        if header.idFrom != DEVICE_TABLE {
            return false;
        }
        match header.code {
            LVN_ITEMACTIVATE => self.dispatch(WM_COMMAND, WPARAM(DEVICE_TABLE), LPARAM(0)),
            LVN_ITEMCHANGED => {
                let selected = device_table::selected(header.hwndFrom).is_some();
                for id in [OPEN_DEVICE, FORGET] {
                    if let Ok(control) = unsafe { GetDlgItem(Some(self.workspace.window_handle()), id as i32) } {
                        let _ = unsafe { EnableWindow(control, selected) };
                    }
                }
            }
            _ => return false,
        }
        true
    }

    fn keyboard(&self, message: &MSG) -> bool {
        let window = self.workspace.window_handle();
        if unsafe { GetAncestor(message.hwnd, GA_ROOT) } != window {
            return false;
        }
        if matches!(message.message, WM_KEYDOWN | WM_KEYUP)
            && message.wParam.0 == usize::from(windows::Win32::UI::Input::KeyboardAndMouse::VK_F8.0)
            && self.main.try_borrow_mut().is_ok_and(|mut main| main.talk_key(message.message == WM_KEYDOWN, message.lParam.0 & (1 << 30) != 0))
        {
            return true;
        }
        if matches!(message.message, WM_KEYDOWN | WM_SYSKEYDOWN) && message.lParam.0 & (1 << 30) == 0 {
            use windows::Win32::UI::Input::KeyboardAndMouse::{GetKeyState, VK_CONTROL, VK_MENU, VK_SHIFT};
            let ctrl = unsafe { GetKeyState(i32::from(VK_CONTROL.0)) } < 0;
            let alt = unsafe { GetKeyState(i32::from(VK_MENU.0)) } < 0;
            let shift = unsafe { GetKeyState(i32::from(VK_SHIFT.0)) } < 0;
            let vk = (message.wParam.0 & 0xffff) as u16;
            let shortcut_cmd = self.main.try_borrow().ok().and_then(|main| {
                let s = &main.settings.shortcuts;
                if s.switch_device.matches_vk(ctrl, alt, shift, vk) {
                    Some(CYCLE_DEVICE)
                } else if s.connect_selected.matches_vk(ctrl, alt, shift, vk) {
                    Some(CONNECT_QUICK_SELECTED)
                } else if s.open_file_transfer.matches_vk(ctrl, alt, shift, vk) {
                    Some(ACCOUNT_FILES)
                } else {
                    None
                }
            });
            if let Some(cmd) = shortcut_cmd {
                self.dispatch(WM_COMMAND, WPARAM(cmd), LPARAM(0));
                return true;
            }
        }
        if message.message == WM_KEYDOWN && message.wParam.0 == VK_RETURN.0 as usize && unsafe { GetParent(message.hwnd) }.ok() == Some(window) {
            let field = unsafe { GetDlgCtrlID(message.hwnd) } as usize;
            let action = match field {
                ADDRESS | PORT | CODE => Some(CONNECT),
                MACHINE_ID => Some(MACHINE_LOOKUP),
                ID_TARGET | ID_SECRET => Some(ID_CONNECT),
                ACCOUNT_USERNAME | ACCOUNT_PASSWORD | ACCOUNT_TOTP => Some(ACCOUNT_LOGIN),
                RECENT => Some(RECENT | (LBN_DBLCLK as usize) << 16),
                DEVICE_TABLE => Some(DEVICE_TABLE),
                id if self.workspace.is_button(id) => Some(id),
                _ => None,
            };
            if let Some(command) = action {
                if message.lParam.0 & (1 << 30) == 0
                    && let Ok(control) = unsafe { GetDlgItem(Some(window), (command & 0xffff) as i32) }
                    && unsafe { IsWindowVisible(control).as_bool() && IsWindowEnabled(control).as_bool() }
                {
                    self.dispatch(WM_COMMAND, WPARAM(command), LPARAM(control.0 as isize));
                }
                return true;
            }
        }
        unsafe { IsDialogMessageW(window, message).as_bool() }
    }
}

unsafe extern "system" fn window_procedure(window: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    unsafe {
        let default = || DefWindowProcW(window, message, wparam, lparam);
        let Some(state) = (GetWindowLongPtrW(window, GWLP_USERDATA) as *const WindowState).as_ref() else { return default() };
        let view = &state.workspace;
        if state.tray.explorer_restarted(message) {
            if let Ok(main) = state.main.try_borrow() {
                state.tray.refresh(main.account_share.sharing);
            }
            return LRESULT(0);
        }
        if ((message == WM_ACTIVATE && wparam.0 as u16 == WA_INACTIVE as u16) || matches!(message, WM_ENTERMENULOOP | WM_CANCELMODE | WM_CLOSE))
            && let Ok(mut main) = state.main.try_borrow_mut()
        {
            main.talk_key(false, false);
            if message == WM_CLOSE {
                main.hide_secrets();
            }
        }
        match message {
            WM_CLOSE => state.tray.hide(),
            WM_POWERBROADCAST
                if matches!(wparam.0 as u32, PBT_APMPOWERSTATUSCHANGE | PBT_APMRESUMEAUTOMATIC | PBT_APMRESUMESUSPEND | PBT_APMRESUMECRITICAL) =>
            {
                state.dispatch(message, wparam, LPARAM(0));
                return LRESULT(1);
            }
            tray::REOPEN => state.tray.open(),
            tray::CALLBACK if IsWindowEnabled(window).as_bool() => state.tray.click(lparam),
            tray::CALLBACK => {
                let _ = SetForegroundWindow(GetLastActivePopup(window));
            }
            WM_SYSCOMMAND if wparam.0 & 0xfff0 == tray::EXIT => PostQuitMessage(0),
            WM_ENDSESSION if wparam.0 != 0 => {
                crate::win::crash_report::normal_exit();
                state.tray.remove();
                return default();
            }
            WM_NCCALCSIZE => {
                if let Some(res) = crate::win::workspace_style::handle_nccalcsize(window, wparam, lparam) {
                    return res;
                }
                return default();
            }
            WM_NCHITTEST => {
                let rects = view.interactive_titlebar_rects();
                if let Some(res) = crate::win::workspace_style::hit_test_custom_frame(window, lparam, view.titlebar_height(), &rects) {
                    return res;
                }
                return default();
            }
            WM_MOUSEMOVE => {
                let point = POINT { x: lparam.0 as i16 as i32, y: (lparam.0 >> 16) as i16 as i32 };
                let hovered = match view.hit_test_chrome(point) {
                    Some(MainChromeAction::Caption(c)) => Some(c),
                    _ => None,
                };
                view.set_hovered_caption(hovered);
                return default();
            }
            WM_PAINT => view.paint(),
            WM_ERASEBKGND => return LRESULT(1),
            WM_DRAWITEM if lparam.0 != 0 && view.draw_item(&*(lparam.0 as *const DRAWITEMSTRUCT)) => return LRESULT(1),
            WM_CTLCOLORSTATIC | WM_CTLCOLOREDIT | WM_CTLCOLORLISTBOX | WM_CTLCOLORBTN => return view.control_colors(HDC(wparam.0 as _), HWND(lparam.0 as _)),
            WM_LBUTTONDOWN => {
                let point = POINT { x: lparam.0 as i16 as i32, y: (lparam.0 >> 16) as i16 as i32 };
                if let Some(action) = view.hit_test_chrome(point) {
                    match action {
                        MainChromeAction::Caption(crate::win::workspace_style::CaptionButton::Minimize) => {
                            let _ = ShowWindow(window, SW_MINIMIZE);
                        }
                        MainChromeAction::Caption(crate::win::workspace_style::CaptionButton::Maximize) => {
                            let _ = ShowWindow(window, if IsZoomed(window).as_bool() { SW_RESTORE } else { SW_MAXIMIZE });
                        }
                        MainChromeAction::Caption(crate::win::workspace_style::CaptionButton::Close) => {
                            let _ = PostMessageW(Some(window), WM_CLOSE, WPARAM(0), LPARAM(0));
                        }
                        MainChromeAction::TopMoreMenu => {
                            state.dispatch(WM_COMMAND, WPARAM(DETAIL_MENU), LPARAM(0));
                        }
                        MainChromeAction::TopFiles | MainChromeAction::QuickFileTransfer => {
                            state.dispatch(WM_COMMAND, WPARAM(ACCOUNT_FILES), LPARAM(0));
                        }
                        MainChromeAction::TopNotifications => {
                            state.dispatch(WM_COMMAND, WPARAM(NAV_SHARING), LPARAM(0));
                        }
                        MainChromeAction::TopAccount => {
                            state.dispatch(WM_COMMAND, WPARAM(NAV_ACCOUNT), LPARAM(0));
                        }
                        MainChromeAction::TopSettings => {
                            state.dispatch(WM_COMMAND, WPARAM(OPEN_SETTINGS_WINDOW), LPARAM(0));
                        }
                        MainChromeAction::DisconnectControlled => {
                            if let Ok(mut main) = state.main.try_borrow_mut() {
                                main.disconnect_all_sessions();
                            }
                        }
                        MainChromeAction::ToggleBanner => {
                            view.toggle_banner_collapsed();
                        }
                        MainChromeAction::QuickViewOnly => {
                            state.dispatch(WM_COMMAND, WPARAM(DETAIL_CONNECT_VIEW_ONLY), LPARAM(0));
                        }
                        MainChromeAction::QuickPortMapping => {
                            state.dispatch(WM_COMMAND, WPARAM(ACCOUNT_MAPPING), LPARAM(0));
                        }
                        MainChromeAction::ToggleMoreTools => {
                            view.set_more_tools_open(!view.is_more_tools_open());
                        }
                        MainChromeAction::CloseMoreTools => {
                            view.set_more_tools_open(false);
                        }
                        MainChromeAction::MoreTool(idx) => {
                            view.set_more_tools_open(false);
                            let cmd = match idx {
                                1 => Some(LAN_DISCOVER),
                                2 => Some(ID_OPEN),
                                3 => Some(LAN_WAKE),
                                5 => Some(DETAIL_OPTIONS),
                                6 => Some(NEW_CONNECTION),
                                7 => Some(DETAIL_READY),
                                _ => None,
                            };
                            if let Some(cmd) = cmd {
                                state.dispatch(WM_COMMAND, WPARAM(cmd), LPARAM(0));
                            }
                        }
                    }
                    return LRESULT(0);
                }
                if !view.frame_click(point, wparam) {
                    return default();
                }
            }
            WM_SETCURSOR if wparam.0 == window.0 as usize && lparam.0 as u16 as u32 == HTCLIENT && view.frame_cursor() => return LRESULT(1),
            WM_SIZE if wparam.0 != SIZE_MINIMIZED as usize => view.layout(),
            WM_GETMINMAXINFO if lparam.0 != 0 => {
                let result = default();
                view.min_size(&mut *(lparam.0 as *mut MINMAXINFO));
                return result;
            }
            WM_DPICHANGED if lparam.0 != 0 => view.dpi_changed((wparam.0 & 0xffff) as u32, &*(lparam.0 as *const RECT)),
            WM_EXITSIZEMOVE => view.fit_work_area(),
            WM_DISPLAYCHANGE => {
                view.fit_work_area();
                state.dispatch(message, wparam, lparam);
            }
            WM_SETTINGCHANGE | WM_SYSCOLORCHANGE | WM_THEMECHANGED => {
                if message == WM_SETTINGCHANGE {
                    view.fit_work_area();
                }
                view.refresh_palette();
                return default();
            }
            WM_NOTIFY if lparam.0 != 0 && state.table_notification(&*(lparam.0 as *const NMHDR)) => {}
            WM_NCDESTROY => {
                SetWindowLongPtrW(window, GWLP_USERDATA, 0);
                return default();
            }
            WM_DESTROY => {
                if let Ok(mut main) = state.main.try_borrow_mut()
                    && let Some(settings) = main.settings_window.take()
                {
                    settings.close();
                }
                state.tray.remove();
                let _ = KillTimer(Some(window), TIMER_UPDATE_TICK);
                let _ = KillTimer(Some(window), TIMER_TAILNET_TICK);
                PostQuitMessage(0);
            }
            WM_COMMAND
            | WM_ACTIVATEAPP
            | WM_HOST_NOTICE
            | WM_UPDATE_EVENT
            | WM_SETTINGS_CHANGED
            | WM_SETTINGS_CLOSED
            | WM_TIMER
            | WM_CANVAS_RECORDS
            | WM_CANVAS_OPEN_DISPLAY
            | WM_CANVAS_CLOSED
            | WM_CAPS_PREFERENCE
            | WM_HUD_PREFERENCE
            | WM_ID_SECRET_REQUIRED => state.dispatch(message, wparam, lparam),
            _ => return default(),
        }
        LRESULT(0)
    }
}

impl Main {
    fn hide_secrets(&mut self) {
        if self.host_code_visible {
            self.host_code_visible = false;
            self.refresh_host_code();
        }
        if self.id_code_visible {
            self.id_code_visible = false;
            let state = self.account.get().and_then(|account| account.snapshot());
            self.refresh_id_connect(state.as_deref());
        }
    }

    fn leave_page(&mut self, previous: Page) {
        self.hide_secrets();
        let clear: &[usize] = match previous {
            Page::Account => &[ACCOUNT_PASSWORD, ACCOUNT_TOTP, ACCOUNT_LINK],
            Page::IdConnect => &[ID_SECRET],
            Page::IdSharing => &[ID_FIXED],
            _ => &[],
        };
        for field in clear {
            self.set_text(*field, "");
        }
    }
}

/// Runs until an explicit quit, update or Windows sign-out.
pub fn run() {
    let apartment = unsafe { windows::Win32::System::Ole::OleInitialize(None) };
    if let Err(error) = unsafe { run_window() } {
        log::error!("the main window could not be created: {error}");
        unsafe { MessageBoxW(None, PCWSTR(wide(&format!("QuietDesk 无法启动：{error}")).as_ptr()), w!("QuietDesk"), MB_OK | MB_ICONERROR) };
    }
    if apartment.is_ok() {
        unsafe { windows::Win32::System::Ole::OleUninitialize() };
    }
    crate::win::crash_report::normal_exit();
}

unsafe fn run_window() -> windows::core::Result<()> {
    unsafe {
        let background = std::env::args_os().nth(1).is_some_and(|arg| arg == startup::BACKGROUND);
        let class_name = concat!(env!("QUIETDESK_WINDOWS_APP_ID"), ".Main");
        let Some(_instance_lock) = tray::Instance::acquire(class_name, background)? else { return Ok(()) };
        let class_name = wide(class_name);
        let class = PCWSTR(class_name.as_ptr());
        start_logging();
        let instance: HINSTANCE = GetModuleHandleW(None)?.into();
        let definition = WNDCLASSEXW {
            cbSize: size_of::<WNDCLASSEXW>() as u32,
            lpfnWndProc: Some(window_procedure),
            hInstance: instance,
            hIcon: LoadIconW(Some(instance), PCWSTR(1 as _)).unwrap_or_default(),
            hCursor: LoadCursorW(None, IDC_ARROW)?,
            lpszClassName: class,
            ..Default::default()
        };
        if RegisterClassExW(&definition) == 0 {
            return Err(windows::core::Error::from_thread());
        }
        let dpi = GetDpiForSystem();
        let frame = window_frame(dpi, 1056, 662);
        let title = wide(&format!("QuietDesk {}", env!("QUIETDESK_VERSION")));
        let window = CreateWindowExW(
            WINDOW_EX_STYLE(0),
            class,
            PCWSTR(title.as_ptr()),
            FRAME_STYLE,
            CW_USEDEFAULT,
            CW_USEDEFAULT,
            frame.right - frame.left,
            frame.bottom - frame.top,
            None,
            None,
            Some(instance),
            None,
        )?;
        let settings = Settings::load();
        crate::win::localization::initialize(&settings.language);
        crate::win::outbound_proxy::install(&settings);
        crate::win::account_routes::set_prefer_lan_direct(settings.prefer_lan_direct);
        let managed_install = crate::managed::is_managed_app();
        let mut updater = crate::win::update::WindowUpdater::new();
        let post_update_options = if managed_install {
            updater.config.public_keys.clear();
            None
        } else {
            updater.apply_startup_result()
        };
        let dpi = GetDpiForWindow(window);
        fit_initial_window(window, dpi, (1056, 662), crate::home_layout::MINIMUM_CLIENT);
        let workspace = match Workspace::new(window, dpi, settings.port, &updater.status_text, managed_install) {
            Ok(workspace) => {
                workspace.enable_custom_chrome(true);
                Rc::new(workspace)
            }
            Err(error) => {
                let _ = DestroyWindow(window);
                return Err(error);
            }
        };
        let host_activity = Arc::new(HostActivity::default());
        host_activity.set_lock_on_disconnect(settings.lock_on_disconnect);
        host_activity.set_privacy_curtain(settings.privacy_curtain);
        let mut main = Main {
            window,
            workspace: workspace.clone(),
            local_identity: local_device_id().map(|id| DeviceIdentity { id, name: device_display_name(&computer_name()) }),
            viewer_name: None,
            extension_tools: Default::default(),
            annotations: Default::default(),
            talk_pressed: None,
            participants: Vec::new(),
            note_offers: Default::default(),
            session_status: String::new(),
            host_effects: Default::default(),
            auto_reconnect: watch::Sender::new(settings.auto_reconnect),
            settings,
            displays: Vec::new(),
            active_display: None,
            selected_record: Cell::new(None),
            adopting_invitation: Cell::new(false),
            draft_tailnet: RefCell::new(None),
            draft_synced_relay: RefCell::new(None),
            synced_probe: None,
            table_records: RefCell::new(Vec::new()),
            host_code_visible: false,
            id_code_visible: false,
            host_activity,
            modal_prompt_open: AtomicBool::new(false),
            runtime: network_runtime(),
            requested_share: None,
            host_power: Default::default(),
            share_recovery: None,
            sharing: None,
            listener_options: None,
            end_lock: None,
            notices: Arc::default(),
            file_grants: Vec::new(),
            viewers: Vec::new(),
            updater,
            managed_install,
            startup: Startup::Off,
            machine_result: None,
            tailnet: TailnetPanel::default(),
            account: AccountSlot::for_gui(),
            account_ui: crate::win::account_ui::Ui::default(),
            directory: Default::default(),
            directory_member: None,
            account_share: ShareState::default(),
            settings_window: None,
        };
        main.account.share_passwords().replace(&main.settings.share_passwords);
        main.initialize_controls();
        let resume_source = ResumeSource::for_launch(
            managed_install,
            background,
            main.startup,
            post_update_options.as_ref().is_some_and(|options| options.resume_host_sharing),
        );
        if let Some(access) = ShareAccess::resume(&main.settings, main.local_identity.as_ref().map(|device| device.id), resume_source)
            && let Some(recovery) = ShareRecovery::for_launch(resume_source, &main.settings)
        {
            main.requested_share = Some(access);
            main.share_recovery = Some(recovery);
            let _ = EnableWindow(main.item(HOST_LOCK_NEXT), false);
        } else if main.settings.auto_share && DesktopLease::acquire().initial_status().is_ok() {
            let auto_access = if main.settings.host_code.is_none() && main.settings.account_configured {
                Some(ShareAccess::Account(None))
            } else if main.saved_host_key().is_some() {
                Some(ShareAccess::Pairing)
            } else {
                None
            };
            if let Some(access) = auto_access {
                main.requested_share = Some(access);
                main.share_recovery = Some(ShareRecovery::ready());
                let _ = EnableWindow(main.item(HOST_LOCK_NEXT), false);
            }
        }
        if main.settings.account_configured || matches!(main.requested_share, Some(ShareAccess::Account(_))) {
            main.ensure_account();
        }

        let state = Box::new(WindowState { workspace, tray: tray::Tray::new(window, definition.hIcon), main: RefCell::new(main), pending: RefCell::default() });
        SetWindowLongPtrW(window, GWLP_USERDATA, std::ptr::from_ref(state.as_ref()) as isize);
        let _ = SetWindowPos(window, None, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER | SWP_FRAMECHANGED);
        if SetTimer(Some(window), TIMER_UPDATE_TICK, 5000, None) == 0 || SetTimer(Some(window), TIMER_TAILNET_TICK, 750, None) == 0 {
            let error = windows::core::Error::from_thread();
            let _ = DestroyWindow(window);
            return Err(error);
        }
        {
            let mut main = state.main.borrow_mut();
            main.refresh_sharing_summary();
            main.resume_sharing();
        }
        let minimize = background || post_update_options.is_some_and(|options| options.minimize_on_launch);
        let in_tray = state.tray.refresh(state.main.borrow().account_share.sharing);
        if !minimize || !in_tray {
            let _ = ShowWindow(window, if minimize { SW_SHOWMINNOACTIVE } else { SW_SHOW });
        }
        if !minimize && GetActiveWindow() == window {
            let _ = SetFocus(Some(state.main.borrow().item(ADDRESS)));
        }
        let mut msg = MSG::default();
        while GetMessageW(&mut msg, None, 0, 0).0 > 0 {
            if state.keyboard(&msg) || canvas::dialog_message(&msg) {
                continue;
            }
            let _ = TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
        if IsWindow(Some(window)).as_bool() {
            let _ = DestroyWindow(window);
        }
        let mut main = state.main.into_inner();
        main.host_power.refresh(false, main.settings.prevent_sleep_on_external_power);
        main.tailnet.share(None);
        main.sharing = None;
        main.updater.shutdown();
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn deferred_dispatch_preserves_click_commands_and_timers_while_filtering_edit_reentrancy() {
        let mut pending = VecDeque::new();
        queue_pending_event(&mut pending, WM_COMMAND, WPARAM(NAV_SHARING), LPARAM(0));
        let en_change = WPARAM(ADDRESS | ((EN_CHANGE as usize) << 16));
        queue_pending_event(&mut pending, WM_COMMAND, en_change, LPARAM(0));
        queue_pending_event(&mut pending, WM_TIMER, WPARAM(TIMER_TAILNET_TICK), LPARAM(0));
        queue_pending_event(&mut pending, WM_TIMER, WPARAM(TIMER_UPDATE_TICK), LPARAM(0));
        queue_pending_event(&mut pending, WM_TIMER, WPARAM(TIMER_TAILNET_TICK), LPARAM(1));
        queue_pending_event(&mut pending, WM_HOST_NOTICE, WPARAM(0), LPARAM(0));
        queue_pending_event(&mut pending, WM_HOST_NOTICE, WPARAM(0), LPARAM(1));

        let items: Vec<_> = pending.into_iter().map(|(msg, wp, lp)| (msg, wp.0, lp.0)).collect();
        assert_eq!(items, vec![(WM_COMMAND, NAV_SHARING, 0), (WM_TIMER, TIMER_UPDATE_TICK, 0), (WM_TIMER, TIMER_TAILNET_TICK, 1), (WM_HOST_NOTICE, 0, 1),]);
    }
}
