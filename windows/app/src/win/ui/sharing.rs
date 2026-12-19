use super::*;

impl Main {
    pub(super) fn stop_sharing(&mut self, status: &str) {
        self.requested_share = None;
        self.share_recovery = None;
        self.clear_listener(status);
        self.remember_login_sharing();
    }

    pub(super) fn sharing_interrupted(&mut self, reason: &str) {
        let Some(recovery) = &mut self.share_recovery else {
            return self.stop_sharing(&format!("共享未开启：{reason}"));
        };
        let seconds = recovery.defer(Instant::now()).as_secs();
        log::info!("host listener will retry in {seconds}s");
        let status = if english() { format!("Retrying in {seconds}s · {reason}") } else { format!("{seconds} 秒后自动重试 · {reason}") };
        self.clear_listener(&status);
    }

    pub(super) fn clear_listener(&mut self, status: &str) {
        self.sharing = None;
        self.notices = Arc::default();
        self.viewer_name = None;
        self.file_grants.clear();
        self.workspace.set_file_grants_available(false);
        self.host_effects = Default::default();
        self.tailnet.share(None);
        self.account_share = ShareState::default();
        self.account.share(self.account_share.clone());
        self.set_text(HOST_PORT, &self.settings.port.to_string());
        self.active_display = None;
        self.refresh_displays();
        let keep_lock = self.requested_share.is_some() && self.end_lock.as_ref().is_some_and(|lock| lock.is_armed());
        if !keep_lock {
            self.end_lock = None;
            self.message(HOST_LOCK_NEXT, BM_SETCHECK, 0, 0);
        }
        let _ = unsafe { EnableWindow(self.item(HOST_LOCK_NEXT), self.requested_share.is_none() || keep_lock) };
        self.participants.clear();
        self.annotations.clear();
        self.extension_tools = Default::default();
        self.update_host_tool_indicator();
        self.set_text(HOST_STATUS, status);
        self.refresh_sharing_summary();
        self.sync_controlled_banner();
        self.updater.observe_remote_sessions(self.host_activity.connected(), self.viewers.len());
        self.refresh_update_controls();
    }

    pub(super) fn toggle_sharing(&mut self) {
        if self.requested_share.is_some() {
            return self.stop_sharing(L::not_sharing.text());
        }
        let lock_next_session = self.message(HOST_LOCK_NEXT, BM_GETCHECK, 0, 0) == 1;
        if lock_next_session && self.host_activity.connected() {
            return self.alert("请在当前会话结束后，再为下一次会话选择结束锁屏。");
        }
        let Ok(port) = self.text(HOST_PORT).parse::<u16>() else { return self.alert(L::port_invalid.text()) };
        if !self.shared_display_available() {
            return self.alert("上次选择的显示器已不可用，请重新选择后再开启共享。");
        }
        let member = self.account.get().and_then(|account| account.snapshot()).and_then(|state| state.membership());
        let (access, key) = if self.settings.host_code.is_none() && member.is_some() {
            (ShareAccess::Account(member), None)
        } else {
            let Some(key) = self.host_key() else { return };
            (ShareAccess::Pairing, Some(key))
        };
        self.settings.port = port;
        self.save();
        self.requested_share = Some(access);
        self.end_lock = lock_next_session.then(|| Arc::new(crate::win::session_effects::EndLock::new()));
        self.start_listener(key);
    }

    pub(super) fn shared_display_available(&mut self) -> bool {
        let Some(id) = self.settings.shared_display else { return true };
        self.refresh_displays();
        self.displays.iter().any(|display| display.id == id)
    }

    fn login_restore_blocked(&mut self, reason: L) {
        match reason {
            L::sharing_desktop_wait | L::login_unavailable if self.sharing.is_none() => self.set_text(HOST_STATUS, reason.text()),
            L::sharing_desktop_wait | L::login_unavailable => self.clear_listener(reason.text()),
            L::sharing_login_changed => {
                // Consent or identity changed outside this window. Do not
                // overwrite a more recent choice with our stale settings.
                self.requested_share = None;
                self.share_recovery = None;
                self.clear_listener(reason.text());
                self.refresh_startup();
            }
            _ => self.stop_sharing(reason.text()),
        }
    }

    pub(super) fn resume_sharing(&mut self) {
        if self.sharing.as_ref().is_some_and(UnboundedSender::is_closed) {
            // A terminal policy decision may already be queued before its window message is delivered.
            self.drain_host_notices();
            if self.sharing.is_some() {
                log::warn!("host listener worker exited unexpectedly");
                self.sharing_interrupted(L::listener_interrupted.text());
            }
            return;
        }
        if self.sharing.is_some() {
            return;
        }
        let Some(access) = &mut self.requested_share else { return };
        let snapshot = self.account.get().and_then(|account| account.current_snapshot());
        match access.account_ready(snapshot.as_deref()) {
            Err(reason) => return self.stop_sharing(reason.text()),
            Ok(false) => return self.set_text(HOST_STATUS, L::sharing_account_wait.text()),
            Ok(true) => {}
        }
        if self.share_recovery.as_ref().is_some_and(|recovery| Instant::now() < recovery.next_attempt) {
            return;
        }
        if !self.shared_display_available() {
            return self.set_text(HOST_STATUS, L::sharing_display_wait.text());
        }
        if let Some(login) = self.share_recovery.as_mut().and_then(|recovery| recovery.login.as_mut())
            && let Err(reason) = login.prepare(&self.account)
        {
            return self.login_restore_blocked(reason);
        }
        let key = if self.requested_share == Some(ShareAccess::Pairing) {
            // Restoring must never create a new pairing code or switch to a different authorization mode.
            let Some(key) = self.saved_host_key() else { return self.stop_sharing(L::code_unreadable.text()) };
            Some(key)
        } else {
            None
        };
        self.start_listener(key);
    }

    pub(super) fn start_listener(&mut self, key: Option<PairingKey>) {
        let port = self.settings.port;
        let options = HostOptions {
            name: computer_name(),
            device_id: self.local_identity.as_ref().map(|device| device.id),
            allow_control: self.settings.allow_control,
            clipboard: self.settings.clipboard,
            preferred: self.settings.quality_limit(),
            limit: self.settings.quality_limit(),
            modifiers: self.settings.mac_modifiers,
            preferred_display: self.settings.shared_display,
        };
        let (commands, queue) = unbounded_channel();
        self.notices = Arc::default();
        // A retiring listener must never keep an approval or an input
        // suspension alive, or wake a later listener using this same HWND.
        let (notices, window) = (Arc::downgrade(&self.notices), self.window.0 as isize);
        let notify = move |notice: HostNotice| {
            let Some(notices) = notices.upgrade() else { return };
            notices.send(
                notice,
                |previous, next| {
                    matches!(
                        (previous, next),
                        (HostNotice::Participants(_), HostNotice::Participants(_))
                            | (HostNotice::Session(HostEvent::Streaming(_)), HostNotice::Session(HostEvent::Streaming(_)))
                            | (HostNotice::Session(HostEvent::RoundTrip(_)), HostNotice::Session(HostEvent::RoundTrip(_)))
                    )
                },
                false,
                || unsafe { PostMessageW(Some(HWND(window as _)), WM_HOST_NOTICE, WPARAM(0), LPARAM(0)).is_ok() },
            );
        };
        // The isolated window integration test uses a real GUI listener.
        let address = if cfg!(test) { [127, 0, 0, 1] } else { [0; 4] };
        self.runtime.spawn(serve_host_with_account(
            std::net::SocketAddr::from((address, port)),
            key,
            Arc::new(Mutex::new(options)),
            queue,
            self.host_activity.clone(),
            self.account.clone(),
            self.end_lock.clone(),
            self.share_recovery.as_ref().and_then(|recovery| recovery.login.clone()),
            notify,
        ));
        let _ = unsafe { EnableWindow(self.item(HOST_LOCK_NEXT), self.end_lock.is_some()) };
        self.sharing = Some(commands);
        self.set_text(HOST_STATUS, L::starting_share.text());
        self.refresh_sharing_summary();
    }

    pub(super) fn talk_key(&mut self, down: bool, repeated: bool) -> bool {
        use quietdesk_core::{session_permissions::SessionPermission, session_tools::HostToolCommand};
        if down {
            let Some(snapshot) = self.extension_tools.snapshot.filter(|snapshot| snapshot.permissions().contains(SessionPermission::TALK_TO_VIEWER)) else {
                return false;
            };
            if !repeated
                && self.talk_pressed.is_none()
                && let Some(sharing) = &self.sharing
                && sharing.send(HostCommand::Tool(snapshot.session_id, HostToolCommand::TalkPressed(true))).is_ok()
            {
                self.talk_pressed = Some(snapshot.session_id);
            }
            true
        } else if let Some(id) = self.talk_pressed.take() {
            if let Some(sharing) = &self.sharing {
                let _ = sharing.send(HostCommand::Tool(id, HostToolCommand::TalkPressed(false)));
            }
            true
        } else {
            false
        }
    }

    pub(super) fn drain_host_notices(&mut self) {
        let source = Arc::downgrade(&self.notices);
        let Ok(notices) = self.notices.take() else {
            self.stop_sharing(L::inbox_overflow.text());
            return self.alert(L::inbox_overflow.text());
        };
        for notice in notices {
            if !source.ptr_eq(&Arc::downgrade(&self.notices)) {
                break;
            }
            self.host_notice(notice);
        }
    }

    pub(super) fn host_notice(&mut self, notice: HostNotice) {
        if self.sharing.is_none() {
            return;
        }
        match notice {
            HostNotice::Approval(request) => self.show_connection_approval(request),
            HostNotice::AccountApproval(request) => self.show_account_approval(request),
            HostNotice::SessionNoteOffer(id, offer) => {
                self.note_offers.retain(|_, offer| !offer.approve.is_closed());
                if !offer.approve.is_closed() {
                    self.note_offers.insert(id, offer);
                }
            }
            HostNotice::SessionNoteResult(id, scope, result) => {
                if self.account.get().is_some_and(|account| scope.current(&account)) {
                    match result {
                        Ok(()) => {
                            self.note_offers.remove(&id);
                            self.update_session_status("已允许此设备在会话成功结束后投递一条留言。".into());
                        }
                        Err(error) => self.update_session_status(format!("无法授权会后留言：{error}")),
                    }
                }
            }
            HostNotice::MappingApproval { target, consent: _consent, reply } => {
                if !reply.is_closed() {
                    let host = target.host().parse::<std::net::IpAddr>().expect("validated mapping IP");
                    let address = std::net::SocketAddr::new(host, target.port());
                    let body = wide(&format!("同账号设备请求将 TCP 端口映射到本机 {address}。"));
                    let config = TASKDIALOGCONFIG {
                        cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
                        hwndParent: self.window,
                        dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
                        dwCommonButtons: TDCBF_YES_BUTTON | TDCBF_NO_BUTTON,
                        pszWindowTitle: w!("QuietDesk · TCP 端口映射"),
                        pszMainInstruction: w!("允许此端口映射？"),
                        pszContent: PCWSTR(body.as_ptr()),
                        nDefaultButton: IDNO.0,
                        pfCallback: Some(connection_approval_event),
                        lpCallbackData: std::ptr::from_ref(&reply) as isize,
                        ..Default::default()
                    };
                    let mut button = 0;
                    self.modal_prompt_open.store(true, Ordering::Release);
                    let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
                    self.modal_prompt_open.store(false, Ordering::Release);
                    let _ = reply.send(result.is_ok() && button == IDYES.0);
                }
            }
            HostNotice::DistributionApproval { request, peer, consent: _consent, reply } => {
                self.modal_prompt_open.store(true, Ordering::Release);
                let grant = crate::win::file_viewer::approve(self.window, request, peer, reply);
                self.modal_prompt_open.store(false, Ordering::Release);
                if let Some(grant) = grant {
                    self.file_grants.push(grant);
                    self.workspace.set_file_grants_available(true);
                }
            }
            HostNotice::UnattendedDistribution { request, peer, reply } => {
                if let Some(grant) = crate::win::file_viewer::approve_unattended(request, peer, reply) {
                    self.file_grants.push(grant);
                    self.workspace.set_file_grants_available(true);
                }
            }
            HostNotice::EffectsApproval { add, consent: _consent, reply } => {
                if !reply.is_closed() {
                    self.show_local_effects_approval(add, reply);
                }
            }
            HostNotice::ModeApproval { label, restoring, reply } => self.show_display_mode_approval(&label, restoring, reply),
            HostNotice::ModeStatus(status) => self.update_session_status(status),
            HostNotice::DirectFiles(open) => self.extension_tools.direct_files = open,
            HostNotice::Listening(listener) => {
                if let Some(login) = self.share_recovery.as_ref().and_then(|recovery| recovery.login.as_ref())
                    && let Err(reason) = login.check(&self.account)
                {
                    return self.login_restore_blocked(reason);
                }
                self.share_recovery = Some(ShareRecovery::ready());
                log::info!("host listener ready");
                let port = listener.local_addr().map_or(self.settings.port, |a| a.port());
                self.tailnet.share(Some(listener));
                let lan = if self.settings.prefer_lan_direct { local_addresses() } else { Vec::new() };
                self.account_share = ShareState { sharing: true, port, udp: false, lan };
                self.account.share(self.account_share.clone());
                self.remember_login_sharing();
                self.set_text(HOST_PORT, &port.to_string());
                let status = if english() {
                    format!("Waiting on port {port}. Allow access if Windows Firewall prompts you.")
                } else {
                    format!("等待连接 · 端口 {port}（首次共享时请在防火墙提示中允许访问）")
                };
                self.set_text(HOST_STATUS, &status);
            }
            HostNotice::MediaSocket(active, socket) => {
                self.account_share.udp = active && socket.local_addr().is_ok_and(|addr| addr.port() == self.account_share.port);
                self.account.share(self.account_share.clone());
                self.tailnet.media_socket(active, socket);
            }
            HostNotice::Failed(reason) => return self.stop_sharing(&format!("共享未开启：{reason}")),
            HostNotice::Interrupted(reason) => return self.sharing_interrupted(&reason),
            HostNotice::Connected(owner) => {
                self.viewer_name = None;
                self.extension_tools = Default::default();
                self.extension_tools.owner = Some(owner);
                self.update_host_tool_indicator();
                self.update_session_status(L::viewers_ready.text().into());
                self.sync_controlled_banner();
                self.updater.observe_remote_sessions(self.host_activity.connected(), self.viewers.len());
                self.refresh_update_controls();
            }
            HostNotice::Participants(participants) => {
                self.participants = participants;
                self.update_host_tool_indicator();
            }
            HostNotice::Session(HostEvent::ViewerIdentity(device)) => {
                self.viewer_name = Some(device.name);
                self.show_session_status();
                self.sync_controlled_banner();
            }
            HostNotice::Annotation(id, Some((bounds, points))) => {
                if self.annotations.get(&id).is_some_and(|overlay| overlay.bounds() != bounds) {
                    self.annotations.remove(&id);
                }
                match self.annotations.entry(id) {
                    std::collections::btree_map::Entry::Occupied(mut entry) => entry.get_mut().add(points),
                    std::collections::btree_map::Entry::Vacant(entry) => match crate::win::annotation::Overlay::open(bounds) {
                        Ok(overlay) => entry.insert(overlay).add(points),
                        Err(error) => self.update_session_status(format!("本机无法显示标注：{error}")),
                    },
                }
            }
            HostNotice::Annotation(id, None) => {
                self.annotations.remove(&id);
            }
            HostNotice::DisplayError(reason) => self.set_text(HOST_STATUS, &format!("无法读取显示器：{reason}")),
            HostNotice::Session(HostEvent::Streaming(stream)) => {
                self.update_session_status(format!("正在共享 · {} × {} · {}", stream.width, stream.height, stream.settings.summary()));
            }
            HostNotice::Session(HostEvent::Displays { displays, selected, error }) => {
                self.show_displays(displays, Some(selected));
                if let Some(error) = error {
                    self.update_session_status(format!("显示器切换失败：{error}"));
                }
            }
            HostNotice::Session(HostEvent::Effects(effects)) => {
                self.host_effects = effects;
                self.refresh_sharing_summary();
                self.show_session_status();
            }
            HostNotice::Session(HostEvent::LocalDisplaySelected(preference)) => {
                self.settings.shared_display = preference;
                if self.participants.is_empty() {
                    self.active_display = None;
                }
                self.save();
                self.refresh_displays();
            }
            HostNotice::Session(HostEvent::Tool(event)) => {
                if let Some(status) = self.extension_tools.apply(event) {
                    self.update_session_status(status);
                }
                self.update_host_tool_indicator();
            }
            HostNotice::Session(HostEvent::ClipboardStatus(status)) => self.update_session_status(status),
            HostNotice::Session(HostEvent::Paused(true)) => self.update_session_status("控制端已暂停画面，连接保持".into()),
            HostNotice::Session(_) => {}
            HostNotice::Ended(reason) => {
                self.talk_pressed = None;
                self.host_effects = Default::default();
                if self.end_lock.as_ref().is_some_and(|choice| !choice.is_armed()) {
                    self.message(HOST_LOCK_NEXT, BM_SETCHECK, 0, 0);
                    let _ = unsafe { EnableWindow(self.item(HOST_LOCK_NEXT), false) };
                    self.end_lock = None;
                }
                self.viewer_name = None;
                self.extension_tools = Default::default();
                self.update_host_tool_indicator();
                self.active_display = None;
                self.refresh_displays();
                self.set_text(HOST_STATUS, &format!("等待重新连接 · {reason}"));
                self.sync_controlled_banner();
                self.updater.observe_remote_sessions(self.host_activity.connected(), self.viewers.len());
                self.refresh_update_controls();
            }
        }
        self.refresh_sharing_summary();
    }

    pub(super) fn show_local_effects_approval(&self, add: quietdesk_core::messages::SessionEffectsState, reply: tokio::sync::oneshot::Sender<bool>) {
        let (question, description) = match (add.muted, add.privacy) {
            (true, true) => (
                w!("允许本次共享开启静音和本机隐私屏？"),
                w!("请先播放持续声音以验证独立回传。本机隐私屏会显示共享状态和退出按钮。可取消控制或停止共享来撤销效果。"),
            ),
            (_, true) => (w!("允许本次共享开启本机隐私屏？"), w!("QuietDesk 会自测控制端是否仍能看到画面。本机隐私屏会标明正在共享，并提供退出按钮。")),
            _ => (w!("允许本次共享静音默认播放设备？"), w!("请先播放持续声音以验证独立回传。可取消控制或停止共享来撤销静音。")),
        };
        let config = TASKDIALOGCONFIG {
            cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
            dwCommonButtons: TDCBF_YES_BUTTON | TDCBF_NO_BUTTON,
            pszWindowTitle: w!("QuietDesk · 正在共享"),
            pszMainInstruction: question,
            pszContent: description,
            nDefaultButton: IDNO.0,
            pfCallback: Some(connection_approval_event),
            lpCallbackData: std::ptr::from_ref(&reply) as isize,
            ..Default::default()
        };
        let mut button = 0;
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        let _ = reply.send(result.is_ok() && button == IDYES.0);
    }

    pub(super) fn confirm_direct_files(&self, expired: &dyn Fn() -> bool) -> bool {
        let consent = LocalHardwareConsent { expired };
        let config = TASKDIALOGCONFIG {
            cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
            dwCommonButtons: TDCBF_YES_BUTTON | TDCBF_NO_BUTTON,
            pszWindowTitle: w!("QuietDesk · 文件传输"),
            pszMainInstruction: w!("允许持配对码的设备在本次会话传输文件？"),
            pszContent: w!("对方可在“接收文件”目录中上传、下载文件，会话结束或收回后失效。
请用本机的键盘或鼠标确认；远程输入无法同意。"),
            nDefaultButton: IDNO.0,
            pfCallback: Some(local_hardware_approval_event),
            lpCallbackData: std::ptr::from_ref(&consent) as isize,
            ..Default::default()
        };
        let mut button = 0;
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        result.is_ok() && button == IDYES.0
    }

    pub(super) fn show_display_mode_approval(&self, label: &str, restoring: bool, reply: tokio::sync::oneshot::Sender<bool>) {
        if reply.is_closed() || DesktopLease::acquire().initial_status().is_err() {
            return;
        }
        let text = if restoring { wide(label) } else { wide(&format!("{label}。最多 30 分钟，会影响使用此显示器的所有会话。")) };
        let consent = LocalHardwareConsent { expired: &|| reply.is_closed() };
        let config = TASKDIALOGCONFIG {
            cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
            dwCommonButtons: TDCBF_YES_BUTTON | TDCBF_NO_BUTTON,
            pszWindowTitle: w!("QuietDesk · 本机显示模式"),
            pszMainInstruction: if restoring { w!("恢复原显示模式？") } else { w!("临时更改正在共享的显示器？") },
            pszContent: PCWSTR(text.as_ptr()),
            nDefaultButton: IDNO.0,
            pfCallback: Some(local_hardware_approval_event),
            lpCallbackData: std::ptr::from_ref(&consent) as isize,
            ..Default::default()
        };
        let mut button = 0;
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        let _ = reply.send(result.is_ok() && button == IDYES.0);
    }

    pub(super) fn show_connection_approval(&self, request: ConnectionApproval) {
        if request.reply.is_closed() {
            return;
        }
        let address = request.address.map_or_else(|| L::unknown_source.text().into(), |address| address.ip().to_string());
        let body = wide(&if crate::win::localization::english() {
            format!(
                "Controller: {} ({address})\nComparison code: {}\n\nCompare the code with the controller’s screen. Approval lets this device connect directly next time.",
                request.name, request.comparison_code
            )
        } else {
            format!(
                "控制端：{}（{address}）\n核对数字：{}\n\n请和控制端核对屏幕上显示的数字。同意后，此设备下次可直接连接。",
                request.name, request.comparison_code
            )
        });
        let buttons = [
            TASKDIALOG_BUTTON { nButtonID: IDYES.0, pszButtonText: L::approve.wide() },
            TASKDIALOG_BUTTON { nButtonID: IDNO.0, pszButtonText: L::deny.wide() },
        ];
        let config = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
            cButtons: buttons.len() as u32,
            pButtons: buttons.as_ptr(),
            pszWindowTitle: L::connection_request.wide(),
            pszMainInstruction: L::approve_prompt.wide(),
            pszContent: PCWSTR(body.as_ptr()),
            nDefaultButton: IDNO.0,
            pfCallback: Some(connection_approval_event),
            lpCallbackData: std::ptr::from_ref(&request.reply) as isize,
            ..Default::default()
        };
        let mut button = 0;
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        let _ = request.reply.send(result.is_ok() && button == IDYES.0);
    }

    pub(super) fn show_authorized_devices(&self) {
        let store = match ApprovedConnections::for_account() {
            Ok(store) => store,
            Err(error) => return self.alert(&error.to_string()),
        };
        let viewers = match store.viewers() {
            Ok(viewers) => viewers,
            Err(error) => return self.alert(&error.to_string()),
        };
        if viewers.is_empty() {
            return self.alert("还没有通过此电脑确认的设备。");
        }
        let labels: Vec<_> = viewers.iter().map(|viewer| wide(&format!("{}（{}）", viewer.name, &viewer.id.simple().to_string()[..8]))).collect();
        let choices: Vec<_> = labels
            .iter()
            .enumerate()
            .map(|(index, label)| TASKDIALOG_BUTTON { nButtonID: 1000 + index as i32, pszButtonText: PCWSTR(label.as_ptr()) })
            .collect();
        let revoke = TASKDIALOG_BUTTON { nButtonID: IDYES.0, pszButtonText: w!("撤销信任") };
        let config = TASKDIALOGCONFIG {
            cbSize: std::mem::size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_NO_DEFAULT_RADIO_BUTTON,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            pszWindowTitle: w!("QuietDesk · 已授权设备"),
            pszMainInstruction: w!("选择要撤销信任的设备"),
            pszContent: w!("撤销后，该设备下次连接需要重新确认。"),
            cButtons: 1,
            pButtons: &revoke,
            nDefaultButton: IDCANCEL.0,
            cRadioButtons: choices.len() as u32,
            pRadioButtons: choices.as_ptr(),
            ..Default::default()
        };
        let (mut button, mut selection) = (0, 0);
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), Some(&mut selection), None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        if result.is_ok()
            && button == IDYES.0
            && selection >= 1000
            && let Some(viewer) = viewers.get((selection - 1000) as usize)
            && let Err(error) = store.revoke(viewer.id)
        {
            self.alert(&error.to_string());
        }
    }

    pub(super) fn participant_menu(&self) -> bool {
        let Ok(menu) = (unsafe { CreatePopupMenu() }) else { return false };
        let participants = self.participants.clone();
        let account = self.account.get();
        let notes =
            |id| self.note_offers.get(&id).filter(|offer| !offer.approve.is_closed() && account.as_ref().is_some_and(|account| offer.scope.current(account)));
        let action = unsafe {
            let mut anchor = RECT::default();
            let _ = AppendMenuW(menu, MF_STRING, 1, w!("会话工具…"));
            if participants.iter().any(|viewer| viewer.controls) {
                let _ = AppendMenuW(menu, MF_STRING, 2, w!("临时匹配或恢复本机显示模式…"));
            }
            for (index, viewer) in participants.iter().enumerate() {
                let base = 10 + index * 3;
                let role = if viewer.controls { "键鼠控制" } else { "仅观看" };
                let header = wide(&format!("{}（{}）", viewer.name.replace('&', "&&"), role));
                let _ = AppendMenuW(menu, MF_SEPARATOR, 0, None);
                let _ = AppendMenuW(menu, MF_STRING | MF_GRAYED, 0, PCWSTR(header.as_ptr()));
                let access = if viewer.controls { w!("降为仅观看") } else { w!("交接键鼠控制") };
                let flags = if self.settings.allow_control && !viewer.deny_control { MF_STRING } else { MF_STRING | MF_GRAYED };
                let _ = AppendMenuW(menu, flags, base, access);
                let _ = AppendMenuW(menu, MF_STRING, base + 1, w!("移除观看者"));
                if notes(viewer.id).is_some() {
                    let _ = AppendMenuW(menu, MF_STRING, base + 2, w!("允许本次会后留言…"));
                }
            }
            self.modal_prompt_open.store(true, Ordering::Release);
            let selected = if GetWindowRect(self.item(HOST_SESSION_TOOLS), &mut anchor).is_ok() {
                TrackPopupMenu(menu, TPM_RETURNCMD | TPM_NONOTIFY, anchor.left, anchor.bottom, None, self.window, None).0 as usize
            } else {
                0
            };
            self.modal_prompt_open.store(false, Ordering::Release);
            let _ = DestroyMenu(menu);
            selected
        };
        if action == 2
            && let Some(sharing) = &self.sharing
        {
            let _ = sharing.send(HostCommand::MatchLocalDisplay);
        }
        if let Some(index) = action.checked_sub(10)
            && let Some(viewer) = participants.get(index / 3)
            && let Some(sharing) = &self.sharing
        {
            if index % 3 == 2 {
                if let Some(offer) = notes(viewer.id)
                    && let Some(_consent) = crate::win::app::acquire_local_consent(&offer.input_suspended)
                {
                    let expired = || notes(viewer.id).is_none();
                    let consent = LocalHardwareConsent { expired: &expired };
                    let prompt = wide(&format!("允许 {} 在本次会话成功结束后向本机投递一条留言？", offer.label));
                    let config = TASKDIALOGCONFIG {
                        cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
                        hwndParent: self.window,
                        dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_CALLBACK_TIMER,
                        dwCommonButtons: TDCBF_YES_BUTTON | TDCBF_NO_BUTTON,
                        pszWindowTitle: w!("QuietDesk · 会后留言"),
                        pszMainInstruction: PCWSTR(prompt.as_ptr()),
                        nDefaultButton: IDNO.0,
                        pfCallback: Some(local_hardware_approval_event),
                        lpCallbackData: std::ptr::from_ref(&consent) as isize,
                        ..Default::default()
                    };
                    let mut button = 0;
                    self.modal_prompt_open.store(true, Ordering::Release);
                    let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), None, None) };
                    self.modal_prompt_open.store(false, Ordering::Release);
                    if result.is_ok() && button == IDYES.0 && !expired() {
                        let _ = offer.approve.try_send(());
                    }
                }
                return false;
            }
            let action = if index % 3 == 1 {
                ParticipantAction::Remove
            } else if viewer.controls {
                ParticipantAction::ViewOnly
            } else {
                ParticipantAction::GrantInput
            };
            let _ = sharing.send(HostCommand::Participant(viewer.id, action));
        }
        action == 1
    }

    pub(super) fn update_host_tool_indicator(&self) {
        use quietdesk_core::session_recording::RecordingStatus;
        let button = match self.extension_tools.recording_status {
            Some(RecordingStatus::Requested { .. }) => "录制申请…",
            Some(RecordingStatus::Approved) => "录制已授权",
            _ => "会话工具",
        };
        let label = if self.participants.len() < 2 { button.to_owned() } else { format!("会话（{}）", self.participants.len()) };
        self.set_text(HOST_SESSION_TOOLS, &label);
        let title = match self.extension_tools.recording_indicator(false) {
            Some(indicator) => format!("QuietDesk {} · {indicator}", env!("QUIETDESK_VERSION")),
            None => format!("QuietDesk {}", env!("QUIETDESK_VERSION")),
        };
        let _ = unsafe { SetWindowTextW(self.window, PCWSTR(wide(&title).as_ptr())) };
    }

    pub(super) fn update_session_status(&mut self, text: String) {
        self.session_status = text;
        self.show_session_status();
    }

    pub(super) fn sync_controlled_banner(&self) {
        if self.host_activity.connected() || self.viewer_name.is_some() {
            self.workspace.set_controlled_peer(Some(self.viewer_name.clone().unwrap_or_default()));
        } else if let Some((_, history)) = self.viewers.first() {
            let peer = history
                .as_ref()
                .map(|h| {
                    let name = h.connection.name.trim();
                    if name.is_empty() { h.connection.address.clone() } else { name.to_string() }
                })
                .unwrap_or_else(|| "远端主机".to_string());
            self.workspace.set_controlled_peer(Some(peer));
        } else {
            self.workspace.set_controlled_peer(None);
        }
    }

    pub(super) fn disconnect_all_sessions(&mut self) {
        if self.requested_share.is_some() || self.sharing.is_some() {
            self.stop_sharing(L::not_sharing.text());
        }
        let windows: Vec<HWND> = self.viewers.iter().map(|(viewer, _)| viewer.window).collect();
        for hwnd in windows {
            let _ = unsafe { PostMessageW(Some(hwnd), WM_CLOSE, WPARAM(0), LPARAM(0)) };
        }
        self.viewers.clear();
        self.sync_controlled_banner();
    }

    pub(super) fn show_session_status(&self) {
        let text = &self.session_status;
        if let Some(name) = &self.viewer_name {
            self.set_text(HOST_STATUS, &format!("{text} · {name}"));
        } else {
            self.set_text(HOST_STATUS, text);
        }
    }
}
