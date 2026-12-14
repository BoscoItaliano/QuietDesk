use super::*;

impl Main {
    pub(super) fn refresh_id_connect(&mut self, state: Option<&crate::win::account::Snapshot>) {
        let signed_in = state.is_some_and(|state| state.phase == Phase::LoggedIn);
        unsafe {
            let _ = EnableWindow(self.item(ID_OPEN), signed_in);
        }
        if !signed_in {
            self.id_code_visible = false;
            self.account_ui.id_lists = None;
            self.account_ui.id_rows.clear();
            self.message(ID_ROSTER, LB_RESETCONTENT, 0, 0);
            self.set_text(ID_LIST_PRINCIPAL, "");
            self.set_text(ID_LIST_LABEL, "");
            self.account_ui.id_message.clear();
            for id in [ID_SECRET, ID_FIXED, ID_HOST_NID, ID_HOST_CODE] {
                self.set_text(id, "");
            }
            return;
        }
        let Some(state) = state else { return };
        let Some(id) = state.id_connect.as_ref() else {
            self.id_code_visible = false;
            self.set_text(ID_HOST_CODE, "");
            self.set_text(ID_HOST_NID, "");
            self.set_text(ID_HOST_STATUS, "账号内核暂未提供设备 ID 设置");
            self.workspace.hide_id_security();
            for control in [
                ID_COPY_NID,
                ID_TOGGLE_CODE,
                ID_COPY_CODE,
                ID_REFRESH,
                ID_PERMISSION,
                ID_VERIFY,
                ID_STYLE,
                ID_ROTATE,
                ID_SET_FIXED,
                ID_CLEAR_FIXED,
                ID_LOCK_AFTER,
                ID_MANAGE_LISTS,
                ID_POLICY_INFO,
            ] {
                unsafe {
                    let _ = EnableWindow(self.item(control), false);
                }
            }
            return;
        };
        let nid = DeviceId::parse(&state.device.nid.to_string()).ok();
        self.set_text(ID_HOST_NID, &nid.map_or_else(String::new, DeviceId::grouped));
        self.set_text(
            ID_HOST_CODE,
            if id.code.is_empty() {
                "—"
            } else if self.id_code_visible {
                &id.code
            } else {
                "••••••"
            },
        );
        self.set_text(ID_TOGGLE_CODE, if self.id_code_visible { "隐藏" } else { "显示" });
        let seconds = id.locked_until.saturating_sub(unix_time());
        let reason = if !id.available {
            id.reason.clone()
        } else if seconds > 0 {
            format!("已锁定 · {} 分 {} 秒后可重试", seconds / 60, seconds % 60)
        } else {
            String::new()
        };
        let policy_notice = state.notices.as_deref().unwrap_or_default().iter().rev().find(|notice| notice.kind == "idPolicy");
        let status = if !self.account_ui.id_message.is_empty() {
            self.account_ui.id_message.as_str()
        } else if !reason.is_empty() {
            &reason
        } else {
            policy_notice.map_or("", |notice| notice.text.as_str())
        };
        self.set_text(ID_HOST_STATUS, status);
        let fixed = if id.has_password { "已设置固定密码" } else { "固定密码未设置" };
        let fixed_status = id.min_fixed_password.map_or_else(|| fixed.to_owned(), |length| format!("{fixed} · 至少 {length} 位"));
        self.set_text(ID_FIXED_STATUS, &fixed_status);
        let can_set_fixed = id.allows_fixed_password.unwrap_or(true);
        for ((control, field, choices), selected) in ID_CHOICES.iter().zip([&id.permission, &id.verify, &id.code_style, &id.rotate]) {
            if *control != ID_PERMISSION {
                for (index, (value, _)) in choices.iter().enumerate() {
                    self.message(*control, CB_SETITEMDATA, index, isize::from(id.restriction(field, value).is_some()));
                }
            }
            let selection = choices.iter().position(|(key, _)| key == selected).unwrap_or(usize::MAX);
            self.message(*control, CB_SETCURSEL, selection, 0);
            unsafe {
                let _ = EnableWindow(self.item(*control), !self.account_ui.dirty);
            }
        }
        self.message(ID_LOCK_AFTER, BM_SETCHECK, usize::from(id.lock_after_session), 0);
        for (control, enabled) in [
            (ID_COPY_NID, nid.is_some()),
            (ID_TOGGLE_CODE, !id.code.is_empty()),
            (ID_COPY_CODE, !id.code.is_empty()),
            (ID_REFRESH, !self.account_ui.dirty),
            (ID_FIXED, can_set_fixed && !self.account_ui.dirty),
            (ID_SET_FIXED, can_set_fixed && !self.account_ui.dirty),
            (ID_CLEAR_FIXED, id.has_password && !self.account_ui.dirty),
            (ID_LOCK_AFTER, !self.account_ui.dirty),
            (ID_MANAGE_LISTS, id.list_mode.is_some() && !self.account_ui.dirty),
            (ID_POLICY_INFO, policy_notice.is_some() || !id.restrictions.is_empty() || id.min_fixed_password.is_some_and(|length| length > 8)),
        ] {
            unsafe {
                let _ = EnableWindow(self.item(control), enabled);
            }
        }
        if id.list_mode.is_none() {
            self.workspace.hide_id_security();
        }
        self.refresh_id_roster(state, id);
    }

    pub(super) fn show_id_policy(&self) {
        let Some(state) = self.account.get().and_then(|account| account.snapshot()) else { return };
        let Some(id) = state.id_connect.as_ref() else { return };
        let mut messages = Vec::new();
        if let Some(notice) = state.notices.as_deref().unwrap_or_default().iter().rev().find(|notice| notice.kind == "idPolicy") {
            messages.push(notice.text.clone());
        }
        if let Some(length) = id.min_fixed_password {
            messages.push(format!("固定密码至少 {length} 位。"));
        }
        for rule in &id.restrictions {
            if let Some((_, _, values)) = ID_CHOICES.iter().find(|(_, field, _)| *field == rule.field)
                && let Some((_, label)) = values.iter().find(|(value, _)| *value == rule.value)
            {
                messages.push(format!("{label} · {}", rule.reason));
            }
        }
        if !messages.is_empty() {
            self.alert(&messages.join("\n"));
        }
    }

    pub(super) fn roster_group(&self) -> RosterGroup {
        RosterGroup::from_index(self.message(ID_ROSTER_GROUP, CB_GETCURSEL, 0, 0))
    }

    pub(super) fn refresh_id_roster(&mut self, state: &Snapshot, id: &IdConnect) {
        if self.workspace.page() != Page::IdSecurity {
            return;
        }
        let owner = state.membership();
        if self.account_ui.id_lists.as_ref().map(|(owner, _)| owner) != owner.as_ref() {
            self.account_ui.id_lists = None;
        }
        let lists = self.account_ui.id_lists.as_ref().map(|(_, lists)| lists);
        if let Some(mode) = id.list_mode {
            self.message(ID_LIST_MODE, CB_SETCURSEL, lists.map_or(mode, |lists| lists.mode).index(), 0);
        }
        let now = unix_time();
        let group = self.roster_group();
        let rows: Vec<_> = match group {
            RosterGroup::Recent => id.recent_visitors.iter().map(|visitor| (RosterKey::Visit(visitor.id.clone()), visitor.description(now))).collect(),
            RosterGroup::List(name) => lists
                .into_iter()
                .flat_map(|lists| lists.entries(name))
                .map(|entry| (RosterKey::Entry(entry.principal.clone()), entry.description(now)))
                .collect(),
        };
        if rows != self.account_ui.id_rows {
            let index = self.message(ID_ROSTER, LB_GETCURSEL, 0, 0) as usize;
            let selected = self.account_ui.id_rows.get(index).and_then(|(key, _)| rows.iter().position(|(row, _)| row == key));
            let top = self.message(ID_ROSTER, LB_GETTOPINDEX, 0, 0).max(0) as usize;
            self.message(ID_ROSTER, LB_RESETCONTENT, 0, 0);
            for (_, row) in &rows {
                self.message(ID_ROSTER, LB_ADDSTRING, 0, wide(row).as_ptr() as isize);
            }
            self.message(ID_ROSTER, LB_SETCURSEL, selected.unwrap_or(usize::MAX), 0);
            self.message(ID_ROSTER, LB_SETTOPINDEX, top, 0);
            self.account_ui.id_rows = rows;
        }
        let recent = matches!(group, RosterGroup::Recent);
        let selected = self.message(ID_ROSTER, LB_GETCURSEL, 0, 0) >= 0;
        let ready = !self.account_ui.dirty && owner.is_some();
        let editable = ready && !recent && lists.is_some();
        self.set_text(ID_LIST_ADD, if recent { "添加到名单…" } else { "添加条目" });
        self.set_text(
            ID_ROSTER_HINT,
            if recent {
                if self.account_ui.id_rows.is_empty() { "暂无已验证的来访记录" } else { "选择一条来访记录" }
            } else {
                "左栏填写九位设备 ID 或账号 UUID，右栏为选填备注。"
            },
        );
        self.set_text(ID_LIST_STATUS, &self.account_ui.id_message);
        for (control, enabled) in [
            (ID_LIST_MODE, ready && lists.is_some()),
            (ID_LIST_REFRESH, ready),
            (ID_LIST_PRINCIPAL, editable),
            (ID_LIST_LABEL, editable),
            (ID_LIST_ADD, editable || ready && recent && selected),
            (ID_LIST_REMOVE, editable && selected),
            (ID_VISIT_BLOCK, ready && recent && selected),
            (ID_VISIT_REPORT, ready && recent && selected && state.server.features.reports),
        ] {
            let _ = unsafe { EnableWindow(self.item(control), enabled) };
        }
    }

    pub(super) fn run_id_list_command(&mut self, owner: &Membership, operation: &'static str, params: serde_json::Value, updated: bool) {
        if let Some(account) = self.account.get() {
            self.account_ui.begin(account, operation, params, Action::IdLists { owner: owner.clone(), updated });
        }
    }

    pub(super) fn report_id_visitor(&mut self, owner: &Membership, id: &SessionId, name: &str) {
        if self.account_ui.dirty
            || !self
                .account
                .get()
                .and_then(|account| account.snapshot())
                .is_some_and(|state| state.membership().as_ref() == Some(owner) && state.server.features.reports)
        {
            return;
        }
        self.modal_prompt_open.store(true, Ordering::Release);
        let choice = account_id_ui::pick_option(self.window, w!("QuietDesk · 设备 ID"), w!("选择举报原因"), &REPORT_REASONS.map(|(_, label)| label));
        self.modal_prompt_open.store(false, Ordering::Release);
        if let Some(choice) = choice {
            let (reason, label) = REPORT_REASONS[choice];
            if self.confirm_account_action(&format!("以「{label}」为由举报「{name}」的本次来访吗？"))
                && let Some(account) = self.account.get()
            {
                self.account_ui.begin(account, "report.submit", json!({"session":id,"reason":reason}), Action::IdReport(owner.clone()));
            }
        }
    }

    pub(super) fn id_roster_command(&mut self, control: usize) {
        let Some(state) = self.account.get().and_then(|account| account.snapshot()) else { return };
        let Some(owner) = state.membership() else { return };
        let Some(id) = state.id_connect.as_ref().filter(|id| id.list_mode.is_some()) else { return };
        match control {
            ID_MANAGE_LISTS | ID_LIST_REFRESH => {
                self.workspace.select(Page::IdSecurity);
                self.run_id_list_command(&owner, "idconnect.lists", json!({}), false);
            }
            ID_ROSTER_GROUP => {
                self.account_ui.id_rows.clear();
                self.message(ID_ROSTER, LB_RESETCONTENT, 0, 0);
            }
            _ if self.account_ui.dirty => return,
            ID_LIST_MODE => {
                let choice = self.message(ID_LIST_MODE, CB_GETCURSEL, 0, 0) as usize;
                if let Some(mode) = ListMode::ALL.get(choice) {
                    self.run_id_list_command(&owner, "idconnect.list.mode", json!({"mode":mode}), true);
                }
            }
            _ => {
                let selected = self.message(ID_ROSTER, LB_GETCURSEL, 0, 0) as usize;
                let row = self.account_ui.id_rows.get(selected).map(|(key, _)| key.clone());
                match self.roster_group() {
                    RosterGroup::List(list) => {
                        let (operation, principal, label) = match (control, row) {
                            (ID_LIST_ADD, _) => {
                                let Some(principal) = Principal::parse(&self.raw_text(ID_LIST_PRINCIPAL)) else {
                                    return self.alert("请输入有效的九位设备 ID 或账号 UUID。");
                                };
                                ("idconnect.list.add", principal, Some(self.text(ID_LIST_LABEL)))
                            }
                            (ID_LIST_REMOVE, Some(RosterKey::Entry(principal))) => ("idconnect.list.remove", principal, None),
                            _ => return,
                        };
                        self.run_id_list_command(&owner, operation, json!(ListChange { list, principal: &principal, label: label.as_deref() }), true);
                    }
                    RosterGroup::Recent => {
                        let Some(RosterKey::Visit(session)) = row else { return };
                        let Some(visit) = id.recent_visitors.iter().find(|visit| visit.id == session) else { return };
                        match control {
                            ID_VISIT_BLOCK => self.run_id_list_command(&owner, "idconnect.list.blockVisit", account_id_ui::block_visit(&session), true),
                            ID_VISIT_REPORT => self.report_id_visitor(&owner, &session, &visit.device_name),
                            ID_LIST_ADD => {
                                self.modal_prompt_open.store(true, Ordering::Release);
                                let selection = account_id_ui::pick_option(
                                    self.window,
                                    w!("QuietDesk · 设备 ID"),
                                    w!("选择名单与加入方式"),
                                    &["将该设备加入黑名单", "将该账号加入黑名单", "将该设备加入白名单", "将该账号加入白名单"],
                                );
                                self.modal_prompt_open.store(false, Ordering::Release);
                                if let Some(index) = selection {
                                    let list = if index < 2 { ListName::Blacklist } else { ListName::Whitelist };
                                    let (principal, label) = if index % 2 == 0 {
                                        (Principal::Device { id: visit.device_id }, visit.device_name.as_str())
                                    } else {
                                        (Principal::Account { id: visit.account_id }, visit.account_name.as_str())
                                    };
                                    self.run_id_list_command(
                                        &owner,
                                        "idconnect.list.add",
                                        json!(ListChange { list, principal: &principal, label: Some(label) }),
                                        true,
                                    );
                                }
                            }
                            _ => return,
                        }
                    }
                }
            }
        }
        self.refresh_id_roster(&state, id);
    }

    pub(super) fn id_setting(&mut self, control: usize) {
        let Some(account) = self.account.get() else { return };
        let state = account.snapshot();
        let Some(snapshot) = state.as_ref().filter(|state| state.phase == Phase::LoggedIn) else { return };
        let Some(id) = snapshot.id_connect.as_ref() else { return };
        match control {
            ID_COPY_NID | ID_COPY_CODE => {
                let text = if control == ID_COPY_NID {
                    DeviceId::parse(&snapshot.device.nid.to_string()).ok().map(DeviceId::grouped)
                } else {
                    Some(id.code.clone()).filter(|code| !code.is_empty())
                };
                if let Some(text) = text
                    && let Err(error) = clipboard::set_text(&text)
                {
                    self.alert(&error.to_string());
                }
                return;
            }
            ID_TOGGLE_CODE => {
                self.id_code_visible = !self.id_code_visible;
                self.refresh_id_connect(Some(snapshot));
                return;
            }
            _ => {}
        }
        if self.account_ui.dirty {
            return;
        }
        let (operation, params) = match control {
            ID_REFRESH => ("idconnect.refreshCode", json!({})),
            ID_SET_FIXED => {
                if id.allows_fixed_password == Some(false) {
                    return;
                }
                let password = self.raw_text(ID_FIXED);
                self.set_text(ID_FIXED, "");
                if password.trim().is_empty() {
                    return self.alert("请输入要设置的固定密码。");
                }
                ("idconnect.setPassword", json!({"password":password}))
            }
            ID_CLEAR_FIXED => {
                self.set_text(ID_FIXED, "");
                ("idconnect.setPassword", json!({"password":""}))
            }
            ID_LOCK_AFTER => ("idconnect.set", json!({"lockAfterSession": self.message(ID_LOCK_AFTER, BM_GETCHECK, 0, 0) == 1})),
            _ => {
                let Some((_, key, values)) = ID_CHOICES.iter().find(|(item, _, _)| *item == control) else { return };
                let Some((value, _)) = values.get(self.message(control, CB_GETCURSEL, 0, 0) as usize) else { return };
                if id.restriction(key, value).is_some() {
                    self.refresh_id_connect(Some(snapshot));
                    return;
                }
                ("idconnect.set", json!({(*key): value}))
            }
        };
        self.account_ui.begin(account, operation, params, Action::IdSetting);
    }

    pub(super) fn confirm_account_action(&self, text: &str) -> bool {
        self.modal_prompt_open.store(true, Ordering::Release);
        let decision =
            unsafe { MessageBoxW(Some(self.window), PCWSTR(wide(text).as_ptr()), w!("QuietDesk · 账号"), MB_YESNO | MB_ICONQUESTION | MB_DEFBUTTON2) };
        self.modal_prompt_open.store(false, Ordering::Release);
        decision == IDYES
    }

    pub(super) fn show_id_connection(&self, nid: Option<DeviceId>) {
        if !self.account.get().and_then(|account| account.snapshot()).is_some_and(|state| state.phase == Phase::LoggedIn) {
            return self.alert("请先登录账号。");
        }
        self.workspace.select(Page::IdConnect);
        self.set_text(ID_TARGET, &nid.map_or_else(String::new, DeviceId::grouped));
        self.set_text(ID_SECRET, "");
        let _ = unsafe { SetFocus(Some(self.item(if nid.is_some() { ID_SECRET } else { ID_TARGET }))) };
    }

    pub(super) fn connect_by_id(&mut self) {
        let nid = match DeviceId::parse(&self.text(ID_TARGET)) {
            Ok(nid) => nid,
            Err(error) => return self.alert(&error.to_string()),
        };
        let raw = self.raw_text(ID_SECRET);
        self.set_text(ID_SECRET, "");
        self.open_id_device(nid, true, (!raw.trim().is_empty()).then_some(raw));
    }
}
