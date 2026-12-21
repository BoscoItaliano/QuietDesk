use super::*;

impl Main {
    pub(super) fn ensure_account(&mut self) -> Option<Account> {
        if let Some(account) = self.account.get() {
            return Some(account);
        }
        let result = self.settings.account_key().map_err(|error| error.to_string()).and_then(|mut key| {
            let result = self
                .account
                .start(key, device_display_name(&computer_name()), self.local_identity.as_ref().map(|device| device.id))
                .map_err(|error| error.message);
            key.fill(0);
            result
        });
        match result {
            Ok(account) => {
                self.set_text(ACCOUNT_SERVER, env!("QUIETDESK_ACCOUNT_SERVER"));
                Some(account)
            }
            Err(error) => {
                self.account_ui.message = error;
                self.set_text(ACCOUNT_STATUS, &self.account_ui.message);
                None
            }
        }
    }

    pub(super) fn account_selected(&self, list: usize) -> Option<Uuid> {
        let index: usize = self.message(list, LB_GETCURSEL, 0, 0).try_into().ok()?;
        let rows = if list == ACCOUNT_MINE { &self.account_ui.rows } else { &self.account_ui.device_rows };
        rows.get(index).copied()
    }

    pub(super) fn refresh_account_connect(&self) {
        let wanted = self.account_selected(ACCOUNT_MINE);
        let ready = self
            .account
            .get()
            .and_then(|account| account.snapshot())
            .is_some_and(|state| state.devices.iter().any(|peer| Some(peer.device.uuid) == wanted && peer.status == DeviceStatus::Connectable));
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_CONNECT), ready) };
        let book_ready = self.directory.available() && !self.directory.busy();
        let machine_actions = self.account.get().and_then(|account| account.current_snapshot()).is_some_and(|state| {
            state.devices.iter().any(|peer| {
                Some(peer.device.uuid) == wanted
                    && peer.managed_machine.is_some()
                    && (state.server.features.wake_relay || crate::win::boot_check::Target::from_device(&state, peer, unix_time()).is_some())
            })
        });
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_BOOK_EDIT), (book_ready || machine_actions) && wanted.is_some()) };
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_BOOK_GROUPS), book_ready) };
        let snapshot = self.account.get().and_then(|account| account.snapshot());
        let signed_in = snapshot.as_ref().and_then(|s| s.membership()).is_some();
        let account_dev = self.account_selected(ACCOUNT_DEVICES);
        let mapping_ready = !self.account_ui.dirty
            && signed_in
            && snapshot
                .as_ref()
                .is_some_and(|s| s.devices.iter().any(|peer| Some(peer.device.uuid) == account_dev && !peer.local && peer.status == DeviceStatus::Connectable));
        let files_ready = !self.account_ui.dirty && (signed_in || !self.file_grants.is_empty());
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_FILES), files_ready) };
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_MAPPING), mapping_ready) };
        self.workspace.set_detail_account_tools_available(self.detail_account_peer_uuid().is_some());
    }

    pub(super) fn refresh_account(&mut self) {
        let Some(account) = self.account.get() else {
            self.account_ui.boot_check = None;
            self.refresh_telemetry(None);
            self.refresh_id_connect(None);
            self.refresh_account_connect();
            return;
        };
        account.foreground(!self.window_is_minimized_or_hidden());
        if self.account_share.sharing {
            let lan = if self.settings.prefer_lan_direct { local_addresses() } else { Vec::new() };
            if lan != self.account_share.lan {
                self.account_share.lan = lan;
                self.account.share(self.account_share.clone());
            }
        }
        let account_reply = self.account_ui.poll();
        self.refresh_telemetry(Some(&account));
        if let Some((Action::IdReport(owner) | Action::Machine(owner) | Action::Telemetry(owner), Err(error))) = &account_reply
            && account.snapshot().and_then(|state| state.membership()).as_ref() == Some(owner)
        {
            self.alert(&error.message);
        }
        if let Some((Action::Wake(target, _), Err(error))) = &account_reply
            && target.current(&account)
        {
            self.alert(&error.message);
        }
        if let Some((Action::Team { owner, epoch, .. } | Action::TeamRegister(owner, epoch), Err(error))) = &account_reply
            && account.snapshot().is_some_and(|state| state.directory_epoch == *epoch && state.membership().as_ref() == Some(owner))
        {
            self.alert(&error.message);
        }
        if let Some((action, Ok(reply))) = account_reply {
            match action {
                Action::Update | Action::IdSetting | Action::Telemetry(_) => {}
                Action::Team { owner, epoch, organization } => {
                    self.show_team_directory(account.clone(), owner, epoch, organization, reply);
                }
                Action::TeamRegister(owner, epoch) => {
                    if account.snapshot().is_some_and(|state| state.directory_epoch == epoch && state.membership().as_ref() == Some(&owner)) {
                        self.alert("本机已加入团队目录。共享桌面时，团队连接仍需本机批准。");
                    }
                }
                Action::Wake(target, action) => {
                    if target.current(&account) {
                        self.modal_prompt_open.store(true, Ordering::Release);
                        let choice = target.show(self.window, &reply, action);
                        self.modal_prompt_open.store(false, Ordering::Release);
                        if let Some((action, params)) = choice {
                            target.request(&mut self.account_ui, account.clone(), action, params);
                        }
                    }
                }
                Action::Machine(owner) => {
                    if account.snapshot().and_then(|state| state.membership()).as_ref() == Some(&owner) {
                        if let Some(id) = reply["id"].as_str() {
                            self.set_text(MACHINE_ID, id);
                        }
                        self.machine_result = Some((owner, reply));
                    }
                    self.refresh_machine_controls();
                }
                Action::IdLists { owner, updated } => {
                    if account.snapshot().and_then(|state| state.membership()).as_ref() == Some(&owner) {
                        match serde_json::from_value::<Lists>(reply) {
                            Ok(lists) => {
                                self.account_ui.id_lists = Some((owner, lists));
                                if updated {
                                    self.account_ui.id_message = "名单已更新".into();
                                }
                            }
                            Err(_) => self.account_ui.id_message = "无法读取账号内核返回的名单".into(),
                        }
                    }
                }
                Action::IdReport(owner) => {
                    if account.snapshot().and_then(|state| state.membership()).as_ref() == Some(&owner) {
                        self.account_ui.id_message = "举报已提交".into();
                        self.alert("举报已提交。");
                    }
                }
                Action::Probe(url) => {
                    self.account_ui.pin = reply["fingerprint"].as_str().filter(|_| reply["needsPin"] == true).map(|fingerprint| (url, fingerprint.to_owned()));
                    self.account_ui.message = if self.account_ui.pin.is_some() {
                        "请与管理员核对指纹，再选择「确认指纹」。".into()
                    } else {
                        "账号服务器已验证。".into()
                    };
                }
                Action::Enrollment => {
                    if let Some(link) = reply["link"].as_str() {
                        match QrMatrix::encode_bytes(link.as_bytes()) {
                            Ok(matrix) => {
                                let seconds = reply["expiresAt"].as_i64().unwrap_or_else(unix_time).saturating_sub(unix_time());
                                qr_dialog::show_modal(
                                    self.window,
                                    vec![qr_dialog::QrEndpointOption {
                                        label: format!("添加设备 · 登录链接有效期 {} 秒", seconds.max(0)),
                                        text: link.to_owned(),
                                        matrix,
                                    }],
                                );
                            }
                            Err(error) => self.alert(&error.to_string()),
                        }
                    }
                }
                Action::Lookup(code) => {
                    let device = &reply["device"];
                    if let Some(name) = device["name"].as_str() {
                        let details = format!(
                            "将{}加入本账号吗？\n平台：{}\n型号：{}\n来源地址：{}",
                            name,
                            device["platform"].as_str().unwrap_or("未知"),
                            device["model"].as_str().unwrap_or(""),
                            device["ip"].as_str().unwrap_or("未知")
                        );
                        let approve = self.confirm_account_action(&details);
                        self.account_ui.begin(account.clone(), "account.enroll.approve", json!({"userCode":code, "approve":approve}), Action::Update);
                    }
                }
                Action::LineLogin(login) => self.account_ui.line_login = Some(login),
                Action::Web | Action::LineWeb(_) => {
                    if let Some(url) = reply["url"].as_str()
                        && let Some(snapshot) = account.snapshot()
                        && !matches!(action, Action::LineWeb(ref owner) if snapshot.membership().as_ref() != Some(owner))
                    {
                        let base = if snapshot.server.web_url.is_empty() { &snapshot.server.url } else { &snapshot.server.web_url };
                        if let Err(error) = crate::win::tailnet::open_auth(url, base) {
                            self.alert(&error);
                        }
                    }
                }
            }
        }
        let Some(state) = account.snapshot() else {
            self.account_ui.boot_check = None;
            let error = account.error().unwrap_or_else(|| "正在启动账号辅助程序…".into());
            self.set_text(ACCOUNT_STATUS, &error);
            self.refresh_id_connect(None);
            return;
        };
        let member = state.membership();
        if self.machine_result.as_ref().is_some_and(|(owner, _)| Some(owner) != member.as_ref()) {
            self.machine_result = None;
            self.set_text(MACHINE_ID, "");
        }
        let signed_in = member.is_some();
        self.workspace.show_account(signed_in);
        self.refresh_account_lines(&state, account.error().as_deref());
        self.refresh_id_connect(Some(&state));
        let configured = !state.server.url.is_empty();
        if self.settings.account_configured != configured {
            self.settings.account_configured = configured;
            self.save();
        }
        if let Some(ShareAccess::Account(expected)) = &self.requested_share
            && self.sharing.is_some()
            && (member.is_none() || member != *expected)
        {
            self.stop_sharing(L::sharing_account_ended.text());
        }
        let revision = Some((state.device.uuid, state.rev));
        let directory_member = member.clone().map(|member| (member, state.directory_epoch));
        let scope_changed = self.directory_member != directory_member;
        self.directory_member = directory_member.clone();
        let book_changed = self.directory.reconcile(&account, directory_member.filter(|_| state.server.features.address_book), state.server.reachable);
        let now = unix_time();
        let probe_changed = crate::win::boot_check::Check::refresh(&mut self.account_ui.boot_check, &state, now);
        if probe_changed
            || scope_changed
            || book_changed
            || self.account_ui.revision != revision
            || self.account_ui.next_service_expiry.is_some_and(|end| now >= end)
        {
            self.account_ui.next_service_expiry = state.devices.iter().filter_map(|peer| peer.boot_service_until(now)).min();
            let first_snapshot = self.account_ui.revision.is_none();
            self.account_ui.revision = revision;
            self.refresh_host_code();
            if configured && (first_snapshot || self.text(ACCOUNT_SERVER).is_empty()) {
                self.set_text(ACCOUNT_SERVER, &state.server.url);
            }
            for (list, omit_self) in [(ACCOUNT_MINE, true), (ACCOUNT_DEVICES, false)] {
                let selected = if scope_changed { None } else { self.account_selected(list) };
                self.message(list, LB_RESETCONTENT, 0, 0);
                let mut rows = Vec::new();
                let mut drawn = Vec::new();
                if signed_in {
                    let mut peers = state.devices.iter().filter(|peer| !omit_self || (!peer.local && peer.represented_by.is_none())).collect::<Vec<_>>();
                    if omit_self {
                        peers.sort_by_key(|peer| self.directory.value("personal", peer.device.uuid)["pinned"] != true);
                    }
                    for peer in peers {
                        let service = peer.boot_service_until(now).is_some();
                        let status = if service && peer.status == DeviceStatus::Offline { L::boot_desktop_offline.text() } else { peer.status.label() };
                        let offline = if peer.windows_unattended {
                            format!(" · {}", L::boot_access.text().trim_end_matches('…'))
                        } else if service {
                            let label =
                                self.account_ui.boot_check.as_ref().and_then(|check| check.label(peer.device.uuid)).unwrap_or_else(|| L::boot_service.text());
                            format!(" · {label}")
                        } else if peer.status == DeviceStatus::Offline && peer.last_seen > 0 {
                            format!(" · 最后在线于 {} 分钟前", unix_time().saturating_sub(peer.last_seen).max(0) / 60)
                        } else {
                            String::new()
                        };
                        let record = self.settings.connections.iter().find(|record| peer.matches_saved_device_id(record.device_id));
                        let alias = self.directory.value("personal", peer.device.uuid)["alias"].as_str().filter(|text| !text.is_empty());
                        let details = if omit_self { self.directory.details("personal", peer.device.uuid) } else { String::new() };
                        let managed = peer
                            .managed_machine
                            .as_ref()
                            .filter(|_| omit_self)
                            .map(|machine| self.directory.details("machine", machine.id))
                            .unwrap_or_default();
                        let label = format!(
                            "{} · {} · {} · {}{}{}{}{}",
                            if omit_self { alias.unwrap_or(&peer.device.name) } else { &peer.device.name },
                            peer.device.platform,
                            peer.device.nid.grouped(),
                            status,
                            offline,
                            if record.is_some() { " · 已有连接记录" } else { "" },
                            if details.is_empty() { String::new() } else { format!(" · {details}") },
                            if managed.is_empty() { String::new() } else { format!(" · 受管机器 {managed}") }
                        );
                        self.message(list, LB_ADDSTRING, 0, wide(&label).as_ptr() as isize);
                        rows.push(peer.device.uuid);
                        let name = if omit_self { alias.unwrap_or(&peer.device.name) } else { &peer.device.name };
                        let after_status = label[name.len()..].split_once(&format!(" · {status}")).map_or("", |(_, rest)| rest);
                        drawn.push(DeviceRow {
                            name: name.into(),
                            detail: format!("{} · {}{after_status}", peer.device.platform, peer.device.nid.grouped()),
                            status: status.into(),
                            tone: match peer.status {
                                DeviceStatus::Connectable => Some(TextTone::Emerald),
                                DeviceStatus::Offline => None,
                                _ => Some(TextTone::Amber),
                            },
                            local: peer.local,
                            handheld: ["ios", "android"].contains(&peer.device.platform.to_ascii_lowercase().as_str()),
                        });
                    }
                }
                let row = selected.and_then(|id| {
                    let visible = if omit_self { state.devices.iter().find(|p| p.device.uuid == id).and_then(|p| p.represented_by) } else { None };
                    rows.iter().position(|row| *row == visible.unwrap_or(id))
                });
                self.workspace.set_account_rows(list, drawn);
                self.message(list, LB_SETCURSEL, row.unwrap_or(usize::MAX), 0);
                if omit_self {
                    self.account_ui.rows = rows;
                } else {
                    self.account_ui.device_rows = rows;
                }
            }
            self.refresh_device_list();
        }
        self.message(ACCOUNT_DIRECT, BM_SETCHECK, usize::from(state.settings.account_direct), 0);
        self.message(ACCOUNT_CONFIRM_DIRECT, BM_SETCHECK, usize::from(state.settings.confirm_account_direct), 0);
        let title = if let Some(profile) = &state.account {
            format!("{}（{}） · {} · 设备 ID {}", profile.name, profile.username, state.device.name, state.device.nid)
        } else if state.phase == Phase::Suspended {
            "账号已停用".into()
        } else if !state.server.name.is_empty() {
            format!("{} · {}", state.server.name, state.server.url)
        } else {
            "登录后可直接连接同一账号下已开启共享的设备。".into()
        };
        let helper_error = account.error();
        let network_error = (configured && !state.server.reachable).then_some("无法连接账号服务，已登录的设备仍可互连。");
        let details = helper_error
            .as_deref()
            .or_else(|| (!self.account_ui.message.is_empty()).then_some(self.account_ui.message.as_str()))
            .or_else(|| state.login.error.as_ref().map(|error| error.message.as_str()))
            .or_else(|| {
                state.notices.as_deref().unwrap_or_default().iter().rev().find(|notice| notice.kind == "deviceApproval").map(|notice| notice.text.as_str())
            })
            .or(network_error)
            .map_or_else(
                || {
                    state
                        .lines
                        .iter()
                        .find(|line| line.id == "platform")
                        .map(|line| if line.message.is_empty() { format!("{} · {}", line.name, line.state) } else { line.message.clone() })
                        .unwrap_or_default()
                },
                str::to_owned,
            );
        self.set_text(ACCOUNT_STATUS, &format!("{title}\n{details}"));
        let fingerprint = self.account_ui.pin.as_ref().map_or("如服务器使用自签证书，指纹会显示在这里。", |(_, fingerprint)| fingerprint);
        self.set_text(ACCOUNT_FINGERPRINT, fingerprint);
        let code = if state.login.stage == "deviceCode" {
            format!("设备码 {} · 剩余 {} 秒\n请在已登录的账号页面输入设备码。", state.login.code, state.login.expiry.saturating_sub(unix_time()).max(0))
        } else if !state.login.message.is_empty() && state.login.expiry > 0 {
            format!("{} · 剩余 {} 秒", state.login.message, state.login.expiry.saturating_sub(unix_time()).max(0))
        } else {
            state.login.message.clone()
        };
        self.set_text(ACCOUNT_CODE_STATUS, &code);
        for id in [
            ACCOUNT_PROBE,
            ACCOUNT_LOGIN,
            ACCOUNT_LINK_LOGIN,
            ACCOUNT_CODE_LOGIN,
            ACCOUNT_RENAME,
            ACCOUNT_REMOVE,
            ACCOUNT_ENROLL,
            ACCOUNT_LOOKUP,
            ACCOUNT_WEB,
            ACCOUNT_LOGOUT,
            ACCOUNT_DIRECT,
            ACCOUNT_CONFIRM_DIRECT,
        ] {
            let _ = unsafe { EnableWindow(self.item(id), !self.account_ui.dirty) };
        }
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_PIN), self.account_ui.pin.is_some() && !self.account_ui.dirty) };
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_REGISTER), !state.server.web_url.is_empty() && state.server.registration != "closed") };
        self.set_text(
            ACCOUNT_MAIL_STATUS,
            if state.server.reachable && state.server.features.mail_configured == Some(false) {
                "邮件服务未配置，无法发送验证码或重置邮件。"
            } else {
                ""
            },
        );
        self.set_text(ACCOUNT_RESET, if state.login.web_url.is_empty() { "忘记密码" } else { "开启两步验证" });
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_RESET), !state.login.web_url.is_empty() || !state.server.web_url.is_empty()) };
        let notes = crate::win::session_notes::Scope::from(&state).is_some();
        let _ = unsafe { EnableWindow(self.item(ACCOUNT_NOTES), notes) };
        self.refresh_account_connect();
        self.refresh_share_password();
    }
}
