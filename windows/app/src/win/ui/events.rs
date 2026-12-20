use super::*;

impl Main {
    pub(super) fn dispatch_event(&mut self, message: u32, wparam: WPARAM, lparam: LPARAM) {
        match message {
            WM_COMMAND => self.command(wparam.0 & 0xFFFF, ((wparam.0 >> 16) & 0xFFFF) as u32),
            WM_ACTIVATEAPP if wparam.0 != 0 => self.refresh_startup(),
            WM_HOST_NOTICE => self.drain_host_notices(),
            WM_POWERBROADCAST => self.refresh_host_power(),
            WM_UPDATE_EVENT => {
                let events = std::mem::take(&mut *self.updater.events.lock().unwrap());
                let mut should_save = false;
                let mut immediate_install = false;
                for event in events {
                    let (save, install_now) = self.updater.handle_worker_event(event, &mut self.settings);
                    should_save |= save;
                    immediate_install |= install_now;
                }
                if should_save {
                    self.save();
                }
                self.refresh_update_controls();
                if immediate_install {
                    self.trigger_manual_install();
                } else {
                    self.tick_updater();
                }
            }
            WM_TIMER if wparam.0 == TIMER_UPDATE_TICK => self.tick_updater(),
            WM_TIMER if wparam.0 == TIMER_TAILNET_TICK => {
                if self.notices.stranded() {
                    self.drain_host_notices();
                }
                for source in self.tailnet.tick() {
                    self.set_tailnet_enabled(source, false);
                }
                self.refresh_tailnet_controls();
                self.refresh_account();
                self.resume_sharing();
                self.refresh_privilege_status();
                self.poll_synced_relay_probe();
            }
            WM_DISPLAYCHANGE => {
                self.refresh_displays();
                if let Some(sharing) = &self.sharing {
                    let _ = sharing.send(HostCommand::RefreshDisplays);
                }
            }
            WM_CANVAS_RECORDS => self.remember_viewer_updates(wparam.0),
            WM_ID_SECRET_REQUIRED => {
                if let Some((_, nid, _)) =
                    self.viewers.iter().find(|(viewer, _)| viewer.window.0 as usize == wparam.0).and_then(|(_, history)| history.as_ref()?.account.as_ref())
                {
                    self.show_id_connection(Some(*nid));
                    let _ = unsafe { SetForegroundWindow(self.window) };
                }
            }
            WM_CANVAS_OPEN_DISPLAY => {
                if let Some((source, _)) = self.viewers.iter().find(|(viewer, _)| viewer.window.0 as usize == wparam.0)
                    && let Ok(id) = u32::try_from(lparam.0)
                {
                    match unsafe { canvas::open_display_window(source.window, id, &self.settings, self.auto_reconnect.subscribe()) } {
                        Ok(Some(window)) => {
                            self.viewers.push((window, None));
                            self.sync_controlled_banner();
                            self.updater.observe_remote_sessions(self.host_activity.connected(), self.viewers.len());
                            self.refresh_update_controls();
                        }
                        Ok(None) => {}
                        Err(error) => {
                            let message = wide(&format!("无法打开显示器窗口：{error}"));
                            unsafe { MessageBoxW(Some(self.window), PCWSTR(message.as_ptr()), w!("显示器"), MB_OK | MB_ICONWARNING) };
                        }
                    }
                }
            }
            WM_CANVAS_CLOSED => {
                self.remember_viewer_updates(wparam.0);
                self.viewers.retain(|(viewer, _)| viewer.window.0 as usize != wparam.0);
                self.sync_controlled_banner();
                self.updater.observe_remote_sessions(self.host_activity.connected(), self.viewers.len());
                self.refresh_update_controls();
            }
            WM_CAPS_PREFERENCE => {
                self.settings.caps_forwarding = wparam.0 != 0;
                self.save();
                self.sync_settings_window();
            }
            WM_HUD_PREFERENCE => {
                self.settings.show_network_hud = wparam.0 != 0;
                self.save();
                self.sync_settings_window();
            }
            WM_SETTINGS_CHANGED => self.apply_settings_window_changes(),
            WM_SETTINGS_CLOSED if self.settings_window.as_ref().is_some_and(|w| w.window_handle().0 as usize == wparam.0 || !w.is_open()) => {
                self.settings_window = None;
            }
            _ => {}
        }
    }

    pub(super) fn build_settings_view(&self) -> crate::win::settings_window::SettingsViewState {
        let mut view = crate::win::settings_window::SettingsViewState::from_settings(&self.settings);
        view.auto_launch = self.startup.enabled();
        view.auto_launch_editable = self.startup.editable();
        view.auto_launch_subtitle = match self.startup {
            Startup::AllUsers => L::login_all.text(),
            Startup::OtherCopy => L::login_other.text(),
            Startup::Unavailable => L::login_unavailable.text(),
            _ => "登录 Windows 时自动在后台启动 QuietDesk",
        }
        .to_string();

        if self.managed_install {
            view.updates_enabled = false;
            view.check_updates_enabled = false;
            view.version_label = crate::managed::status_text().to_string();
        } else {
            let enabled = self.updater.config.enabled();
            view.updates_enabled = enabled;
            view.check_updates_enabled = enabled && self.updater.state != crate::win::update::UpdaterState::Installing;
            view.check_updates_label = self.updater.action_button_label(self.host_activity.connected()).to_string();
            if !self.updater.status_text.trim().is_empty() {
                view.version_label = self.updater.status_text.clone();
            }
        }

        let official_addr = self.tailnet.address(TailnetSource::Official);
        let custom_addr = self.tailnet.address(TailnetSource::Custom);
        if !official_addr.is_empty() {
            view.tailnet_subtitle = format!("官方 Tailscale 已连接 · {official_addr}");
        } else if !custom_addr.is_empty() {
            view.tailnet_subtitle = format!("Headscale 已连接 · {custom_addr}");
        } else if self.settings.tailscale_enabled {
            view.tailnet_subtitle = self.tailnet.status_line(TailnetSource::Official).to_string();
        } else if self.settings.headscale_enabled {
            view.tailnet_subtitle = self.tailnet.status_line(TailnetSource::Custom).to_string();
        }

        let has_relay_nodes = self.account_relay_state().is_some_and(|(_, state)| !state.relay_configs.is_empty());
        if self.requested_share.is_some() {
            view.synced_relay_editable = false;
            view.synced_relay_subtitle = "请先停止本机共享，再更改自托管中继被控登记".to_string();
        } else if !self.settings.synced_relay_enabled && (self.local_identity.is_none() || !has_relay_nodes) {
            view.synced_relay_editable = false;
            view.synced_relay_subtitle = "需登录已配置自托管中继节点的账号后才能启用".to_string();
        }
        view
    }

    pub(super) fn open_settings(&mut self, tab: crate::win::settings_window::SettingsTab) {
        let view = self.build_settings_view();
        if let Some(existing) = &self.settings_window
            && existing.is_open()
        {
            existing.focus_and_sync(view, Some(tab));
            return;
        }
        self.settings_window = crate::win::settings_window::SettingsWindow::open_or_focus(self.window, tab, view, WM_SETTINGS_CHANGED, WM_SETTINGS_CLOSED);
    }

    pub(super) fn sync_settings_window(&self) {
        if let Some(existing) = &self.settings_window
            && existing.is_open()
        {
            existing.sync_view(self.build_settings_view());
        }
    }

    pub(super) fn sync_viewer_preferences(&self) {
        for (viewer, _) in &self.viewers {
            viewer.apply_preferences(&self.settings);
        }
    }

    fn apply_settings_window_changes(&mut self) {
        use crate::win::settings_window::SettingsAction;
        let Some(actions) = self.settings_window.as_ref().map(|w| w.drain_actions()) else { return };
        for action in actions {
            match action {
                SettingsAction::ToggleAutoLaunch => {
                    if self.startup.editable() {
                        self.set_startup(!self.startup.enabled());
                    } else {
                        let reason = match self.startup {
                            Startup::AllUsers => L::login_all.text(),
                            Startup::OtherCopy => L::login_other.text(),
                            _ => L::login_unavailable.text(),
                        };
                        self.alert(reason);
                    }
                }
                SettingsAction::ToggleNetworkHud => {
                    self.settings.show_network_hud = !self.settings.show_network_hud;
                    self.save();
                    self.sync_viewer_preferences();
                }
                SettingsAction::ToggleClipboardSync => {
                    self.settings.clipboard = !self.settings.clipboard;
                    self.message(ALLOW_CLIPBOARD, BM_SETCHECK, usize::from(self.settings.clipboard), 0);
                    if let Some(sharing) = &self.sharing {
                        let _ = sharing.send(HostCommand::Clipboard(self.settings.clipboard));
                    }
                    self.save();
                    self.sync_viewer_preferences();
                }
                SettingsAction::OpenReceiveDir => match crate::win::clipboard_session::received_files_directory() {
                    Ok(dir) => {
                        if let Err(err) = std::fs::create_dir_all(&dir) {
                            self.alert(&format!("无法创建接收文件目录：{err}"));
                        } else {
                            let dir_wide = wide(&dir.display().to_string());
                            let res = unsafe {
                                windows::Win32::UI::Shell::ShellExecuteW(
                                    Some(self.window),
                                    w!("open"),
                                    PCWSTR(dir_wide.as_ptr()),
                                    PCWSTR::null(),
                                    PCWSTR::null(),
                                    SW_SHOWNORMAL,
                                )
                            };
                            if res.0 as isize <= 32 {
                                self.alert("无法在资源管理器中打开接收文件目录。");
                            }
                        }
                    }
                    Err(err) => self.alert(&err.to_string()),
                },
                SettingsAction::ToggleAutoCheckUpdates => {
                    if self.managed_install {
                        self.alert(crate::managed::status_text());
                    } else if !self.updater.config.enabled() {
                        self.alert(&self.updater.status_text);
                    } else {
                        let enabled = !self.settings.auto_check_updates;
                        self.settings.auto_check_updates = enabled;
                        if !enabled && self.settings.auto_install_updates {
                            self.settings.auto_install_updates = false;
                        }
                        self.save();
                        self.refresh_update_controls();
                    }
                }
                SettingsAction::CheckForUpdates => {
                    if self.managed_install {
                        self.alert(crate::managed::status_text());
                    } else if !self.updater.config.enabled() {
                        self.alert(&self.updater.status_text);
                    } else {
                        self.command(UPDATE_ACTION, BN_CLICKED);
                    }
                }
                SettingsAction::ToggleAutoInstallUpdates => {
                    if self.managed_install {
                        self.alert(crate::managed::status_text());
                    } else if !self.updater.config.enabled() {
                        self.alert(&self.updater.status_text);
                    } else {
                        let enabled = !self.settings.auto_install_updates;
                        self.settings.auto_install_updates = enabled;
                        if enabled && !self.settings.auto_check_updates {
                            self.settings.auto_check_updates = true;
                        }
                        self.save();
                        if enabled && self.updater.manifest.is_none() && !self.updater.busy() && !self.host_activity.connected() && self.viewers.is_empty() {
                            self.updater.start_check(self.window, WM_UPDATE_EVENT, false);
                        }
                        self.tick_updater();
                    }
                }
                SettingsAction::TogglePreventSleep => {
                    self.settings.prevent_sleep_on_external_power = !self.settings.prevent_sleep_on_external_power;
                    self.refresh_host_power();
                    self.save();
                }
                SettingsAction::ToggleAutoShare => {
                    self.settings.auto_share = !self.settings.auto_share;
                    self.save();
                    if self.settings.auto_share && self.requested_share.is_none() && DesktopLease::acquire().initial_status().is_ok() {
                        let member = self.account.get().and_then(|a| a.snapshot()).and_then(|s| s.membership());
                        if self.settings.host_code.is_none() && member.is_some() {
                            self.requested_share = Some(ShareAccess::Account(member));
                            self.start_listener(None);
                        } else if let Some(key) = self.saved_host_key() {
                            self.requested_share = Some(ShareAccess::Pairing);
                            self.start_listener(Some(key));
                        }
                    }
                }
                SettingsAction::ToggleDefaultViewOnly => {
                    self.settings.default_view_only = !self.settings.default_view_only;
                    self.save();
                }
                SettingsAction::TogglePrivacyCurtain => {
                    self.settings.privacy_curtain = !self.settings.privacy_curtain;
                    self.host_activity.set_privacy_curtain(self.settings.privacy_curtain);
                    self.save();
                }
                SettingsAction::ToggleLockOnDisconnect => {
                    self.settings.lock_on_disconnect = !self.settings.lock_on_disconnect;
                    self.host_activity.set_lock_on_disconnect(self.settings.lock_on_disconnect);
                    self.save();
                }
                SettingsAction::EditShortcut(_) => {}
                SettingsAction::SetShortcut(idx, chord) => {
                    if self.settings.shortcuts.set(idx, chord).is_ok() {
                        self.save();
                        self.sync_viewer_preferences();
                    }
                }
                SettingsAction::ResetShortcuts => {
                    self.settings.shortcuts = Default::default();
                    self.save();
                    self.sync_viewer_preferences();
                }
                SettingsAction::ToggleForwardSystemShortcuts => {
                    self.settings.forward_system_shortcuts = !self.settings.forward_system_shortcuts;
                    self.save();
                    self.sync_viewer_preferences();
                }
                SettingsAction::ToggleCapsForwarding => {
                    self.settings.caps_forwarding = !self.settings.caps_forwarding;
                    self.save();
                    self.sync_viewer_preferences();
                }
                SettingsAction::TogglePreferLanDirect => {
                    self.settings.prefer_lan_direct = !self.settings.prefer_lan_direct;
                    crate::win::account_routes::set_prefer_lan_direct(self.settings.prefer_lan_direct);
                    if self.account_share.sharing {
                        self.account_share.lan = if self.settings.prefer_lan_direct { local_addresses() } else { Vec::new() };
                        self.account.share(self.account_share.clone());
                        self.refresh_sharing_summary();
                    }
                    self.save();
                }
                SettingsAction::ToggleTailnet => {
                    let active = self.settings.tailscale_enabled || self.settings.headscale_enabled;
                    if active {
                        if self.settings.tailscale_enabled {
                            self.tailnet.disable(TailnetSource::Official);
                            self.set_tailnet_enabled(TailnetSource::Official, false);
                        }
                        if self.settings.headscale_enabled {
                            self.tailnet.disable(TailnetSource::Custom);
                            self.set_tailnet_enabled(TailnetSource::Custom, false);
                        }
                        self.refresh_tailnet_controls();
                    } else {
                        let source = if !self.settings.headscale_control_url.is_empty() && self.tailnet.can_login(TailnetSource::Custom) {
                            TailnetSource::Custom
                        } else {
                            TailnetSource::Official
                        };
                        if self.tailnet.login(source) {
                            self.set_tailnet_enabled(source, true);
                        }
                        self.refresh_tailnet_controls();
                    }
                }
                SettingsAction::ToggleSyncedRelay => {
                    self.toggle_synced_relay_host(self.local_identity.as_ref().map(|d| d.id));
                }
            }
        }
        self.sync_settings_window();
    }

    pub(super) fn remember_viewer_updates(&mut self, window: usize) {
        let Some((viewer, _)) = self.viewers.iter().find(|(viewer, _)| viewer.window.0 as usize == window) else { return };
        for update in viewer.take_record_updates() {
            match update {
                RecordUpdate::Connected(host) => self.remember_viewer(window, host),
                RecordUpdate::Quality { peer, scenario } => self.remember_video_preset(window, peer, scenario.map(|scenario| scenario.id().to_owned())),
            }
        }
    }

    pub(super) fn remember_video_preset(&mut self, window: usize, peer: Uuid, preset: Option<String>) {
        let Some(history) = self.viewers.iter_mut().find_map(|(viewer, history)| (viewer.window.0 as usize == window).then_some(history.as_mut()).flatten())
        else {
            return;
        };
        if !history.confirmed || history.connection.device_id != Some(peer) {
            return;
        }
        let Some(index) = self.settings.connections.iter().position(|record| same_saved_record(record, &history.connection)) else {
            return;
        };
        let record = &mut self.settings.connections[index];
        if record.video_preset_id == preset {
            return;
        }
        let previous = std::mem::replace(&mut record.video_preset_id, preset.clone());
        if let Err(error) = self.settings.save() {
            self.settings.connections[index].video_preset_id = previous;
            self.alert(&error.to_string());
            return;
        }
        history.connection.video_preset_id = preset;
    }

    pub(super) fn remember_viewer(&mut self, window: usize, host: canvas::ConnectedHost) {
        let mut selection = self.selected().map(|index| self.settings.connections[index].clone());
        let managed_selection = (self.workspace.page() == Page::ManageRecords)
            .then(|| self.table_selection().and_then(|idx| self.settings.connections.get(idx).cloned()))
            .flatten();
        let Some(history) = self.viewers.iter_mut().find_map(|(viewer, history)| (viewer.window.0 as usize == window).then_some(history.as_mut()).flatten())
        else {
            return;
        };
        if let Some((member, _, remember)) = history.account.as_ref() {
            if *remember
                && !history.confirmed
                && let Some(account) = host.account
            {
                if !account.device.name.is_empty() {
                    history.connection.name = account.device.name;
                }
                let peer = account.device.uuid;
                history.connection.device_id = Some(peer);
                let trust = if let Some(credential) = account.trust.as_ref() {
                    match SavedIdTrust::store(member.clone(), peer, credential) {
                        Ok(trust) => Some(trust),
                        Err(error) => {
                            self.alert(&error.to_string());
                            return;
                        }
                    }
                } else {
                    self.settings
                        .connections
                        .iter()
                        .find(|known| known.address == history.connection.address && known.device_id == Some(peer))
                        .and_then(|known| known.id_trust.as_ref())
                        .filter(|trust| trust.matches(member, peer))
                        .cloned()
                };
                history.connection.id_trust = trust;
                let previous = self.settings.connections.clone();
                self.settings.remember(history.connection.clone());
                if let Err(error) = self.settings.save() {
                    self.settings.connections = previous;
                    self.alert(&error.to_string());
                    return;
                }
                history.confirmed = true;
                self.refresh_recent(selection.as_ref());
                self.restore_managed_table_selection(managed_selection.as_ref());
            }
            return;
        }
        let mut connection = history.connection.clone();
        let route_changed = connection.tailnet_source != host.tailnet_source || connection.tailnet_control_url != host.tailnet_control_url;
        if history.confirmed && !route_changed && connection.device_id == host.id {
            return;
        }

        let known = if history.confirmed { Some(&history.connection) } else { history.previous.as_ref() };
        let index = known.and_then(|known| self.settings.connections.iter().position(|record| same_saved_record(record, known)));
        // QuietDesk must not recreate a device the user removed during an existing session.
        if history.confirmed && index.is_none() {
            return;
        }
        connection.name = host.name;
        connection.device_id = host.id;
        connection.tailnet_source = host.tailnet_source;
        connection.tailnet_control_url = host.tailnet_control_url;
        connection.video_preset_id = None;

        let selected_previous = selection.as_ref().filter(|selected| index.is_some_and(|index| same_saved_record(selected, &self.settings.connections[index])));
        let previous_records = self.settings.connections.clone();
        if let Some(index) = index
            && host.id.is_some()
            && self.settings.connections[index].device_id == host.id
        {
            connection.video_preset_id = self.settings.connections.remove(index).video_preset_id;
        }
        self.settings.remember(connection);
        if let Err(error) = self.settings.save() {
            self.settings.connections = previous_records;
            self.alert(&error.to_string());
            return;
        }
        history.confirmed = true;
        history.connection = self.settings.connections[0].clone();
        history.previous = None;
        if selected_previous.is_some_and(|selected| self.settings.connections.iter().all(|record| !same_saved_record(selected, record))) {
            selection = Some(history.connection.clone());
        }
        self.refresh_recent(selection.as_ref());
        self.restore_managed_table_selection(managed_selection.as_ref());
    }

    fn restore_managed_table_selection(&self, wanted: Option<&Connection>) {
        if self.workspace.page() != Page::ManageRecords {
            return;
        }
        let Some(wanted) = wanted else { return };
        let Some(record_idx) = self.settings.connections.iter().position(|conn| same_saved_record(conn, wanted)) else { return };
        let row = self.table_records.borrow().iter().position(|&idx| idx == record_idx);
        if row.is_some() {
            device_table::select(self.item(DEVICE_TABLE), row);
            self.set_record_actions_enabled(true);
        }
    }
}
