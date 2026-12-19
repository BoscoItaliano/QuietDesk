use super::*;

impl Main {
    pub(super) fn dispatch_event(&mut self, message: u32, wparam: WPARAM, lparam: LPARAM) {
        match message {
            WM_COMMAND => self.command(wparam.0 & 0xFFFF, ((wparam.0 >> 16) & 0xFFFF) as u32),
            WM_ACTIVATEAPP if wparam.0 != 0 => self.refresh_startup(),
            WM_HOST_NOTICE => self.drain_host_notices(),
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
            WM_SETTINGS_CHANGED => self.apply_settings_window_changes(),
            WM_SETTINGS_CLOSED if self.settings_window.as_ref().is_some_and(|w| w.window_handle().0 as usize == wparam.0 || !w.is_open()) => {
                self.settings_window = None;
            }
            _ => {}
        }
    }

    pub(super) fn open_settings(&mut self, tab: crate::win::settings_window::SettingsTab) {
        let view = crate::win::settings_window::SettingsViewState::from_settings(&self.settings);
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
            existing.sync_view(crate::win::settings_window::SettingsViewState::from_settings(&self.settings));
        }
    }

    fn apply_settings_window_changes(&mut self) {
        let Some(dirty) = self.settings_window.as_ref().and_then(|w| w.take_dirty_view()) else { return };
        dirty.apply_to(&mut self.settings);
        self.save();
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
    }
}
