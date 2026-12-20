use super::*;

impl Main {
    pub(super) fn refresh_machine_controls(&self) {
        let status = crate::managed::machine_status();
        let live = status.as_ref();
        let online = |status: &Value| status["machine"]["onlineUntil"].as_i64().is_some_and(|until| until > crate::win::account::unix_time());
        let text = match live {
            Some(status) if status["retired"] == true => "机器身份已撤销或解绑",
            Some(status) if online(status) && status["reportError"].is_object() => "机器租约尚有效 · 最近报告失败",
            Some(status) if online(status) => "已收到机器心跳",
            Some(status) if status["reportError"].is_object() => "机器心跳不可用",
            Some(status) if status["reservation"].is_object() => "已登记本机身份 · 等待确认或心跳",
            Some(status) if status["disabled"] == true => "本机机器身份已停用",
            Some(status) if status["error"].is_object() => "机器身份操作未完成",
            Some(_) => "机器身份未启用",
            None => "等待机器身份状态 · 首次安装可能需要重启 Windows",
        };
        let wake = live
            .and_then(|status| {
                status["wakeSite"].as_str().map(|site| {
                    let issue = status["wakeIssue"].as_str().unwrap_or("本机代发已配置");
                    format!(" · {issue}（{site}）")
                })
            })
            .unwrap_or_default();
        self.set_text(MACHINE_LOCAL, &format!("{text}{wake}"));
        let text = match DesktopLease::acquire().initial_status() {
            Err(wait) => wait.message(),
            Ok(()) if !self.account_share.sharing => "当前用户会话 · 桌面共享未开启",
            Ok(()) if self.settings.allow_control => "当前用户会话 · 桌面可共享 · 键鼠须经连接授权",
            Ok(()) => "当前用户会话 · 桌面可共享 · 键鼠已关闭",
        };
        self.set_text(MACHINE_DESKTOP, &format!("{text} · 强制条件访问和组织桌面数据规则暂不可用"));
        let snapshot = self.account.get().and_then(|account| account.snapshot());
        let member = snapshot.as_ref().and_then(|state| state.membership());
        let supported = snapshot.as_ref().is_some_and(|state| state.server.features.managed_machines);
        let ready = !self.account_ui.dirty && member.is_some() && supported;
        let result = self
            .machine_result
            .as_ref()
            .filter(|(owner, reply)| Some(owner) == member.as_ref() && self.text(MACHINE_ID).parse::<Uuid>().ok().is_some_and(|id| reply["id"] == json!(id)));
        let reserve = live.zip(snapshot.as_ref()).is_some_and(|(status, state)| {
            !status["retired"].as_bool().unwrap_or_default()
                && !status["machine"].is_object()
                && status["server"] == state.server.url
                && status["reservation"]["deviceUUID"] == json!(state.device.uuid)
        });
        let owner_status = if member.is_none() {
            "登录机器所在服务器的所有者账号。".into()
        } else if !supported {
            "当前账号服务器未启用机器登记。".into()
        } else if self.account_ui.dirty {
            "正在处理账号请求…".into()
        } else if let Some((_, reply)) = result {
            let presence = if reply["onlineUntil"].as_i64().is_some_and(|until| until > crate::win::account::unix_time()) {
                "机器在线"
            } else {
                "未收到有效机器心跳"
            };
            format!("{} · {} · 版本 {}", machine_state_label(&reply["state"]), presence, reply["version"])
        } else if let Some(error) = live.and_then(|status| status["error"]["message"].as_str()) {
            error.to_owned()
        } else {
            "提交本机登记，或输入已有机器 UUID 查询。".into()
        };
        self.set_text(MACHINE_OWNER, &owner_status);
        for (id, enabled) in [
            (MACHINE_RESERVE, ready && reserve),
            (MACHINE_DEVICE, member.is_some()),
            (MACHINE_DISABLE, live.is_some_and(|status| status["reservation"].is_object())),
            (MACHINE_LOOKUP, ready),
            (MACHINE_CONFIRM, ready && result.is_some_and(|(_, reply)| reply["state"] == "proved")),
            (MACHINE_REVOKE, ready && result.is_some_and(|(_, reply)| reply["state"] != "revoked")),
        ] {
            let _ = unsafe { EnableWindow(self.item(id), enabled) };
        }
    }

    pub(super) fn machine_command(&mut self, id: usize) {
        if id == MACHINE_DISABLE {
            if self.confirm_account_action("停用本机机器身份并移除本地凭据？如需永久撤销，请使用所有者账号撤销绑定。") && !crate::managed::disable(self.window)
            {
                self.alert("停用请求未启动。请由本机管理员确认 Windows 授权。");
            }
            return;
        }
        let Some(account) = self.account.get() else { return };
        let Some(state) = account.snapshot() else { return };
        let Some(member) = state.membership() else { return };
        if id == MACHINE_DEVICE {
            let details = wide(&format!("{}\n{}", state.server.url, state.device.uuid));
            self.modal_prompt_open.store(true, Ordering::Release);
            unsafe { MessageBoxW(Some(self.window), PCWSTR(details.as_ptr()), w!("本机账号设备 UUID"), MB_OK | MB_ICONINFORMATION) };
            self.modal_prompt_open.store(false, Ordering::Release);
            return;
        }
        let desktop = DesktopLease::acquire();
        if !state.server.features.managed_machines || self.account_ui.dirty || desktop.initial_status().is_err() {
            return;
        }
        let params = if id == MACHINE_RESERVE {
            let Some(status) = crate::managed::machine_status() else { return };
            if status["server"] != state.server.url || status["reservation"]["deviceUUID"] != json!(state.device.uuid) {
                return self.alert("登记请求与当前服务器或本机设备 UUID 不匹配。");
            }
            status["reservation"].clone()
        } else {
            let Ok(machine) = self.text(MACHINE_ID).parse::<Uuid>() else { return self.alert("请输入机器 UUID。") };
            if id == MACHINE_LOOKUP {
                json!({"action":"inspect","id":machine})
            } else {
                let Some((owner, reply)) = &self.machine_result else { return };
                if owner != &member || reply["id"] != json!(machine) {
                    return self.alert("请先查询此机器。");
                }
                let target = reply["deviceUUID"].as_str().unwrap_or("已解绑");
                let action = if id == MACHINE_CONFIRM { "confirm" } else { "revoke" };
                let prompt = if id == MACHINE_CONFIRM { "确认此机器的证明并建立绑定？" } else { "永久撤销此机器凭据？" };
                if !self.confirm_account_action(&format!("{prompt}\n\n机器 {machine}\n目标设备 {target}\n{}", machine_state_label(&reply["state"]))) {
                    return;
                }
                if desktop.check().is_err() {
                    return;
                }
                json!({"action":action,"id":machine,"version":reply["version"]})
            }
        };
        self.account_ui.begin(account, "account.machines.manage", params, Action::Machine(member));
        self.refresh_machine_controls();
    }

    pub(super) fn refresh_update_controls(&self) {
        if self.managed_install {
            self.set_text(UPDATE_STATUS, crate::managed::status_text());
            self.refresh_machine_controls();
            return;
        }
        self.set_text(UPDATE_STATUS, &self.updater.status_text);
        self.set_text(UPDATE_ACTION, self.updater.action_button_label(self.host_activity.connected()));
        let enabled = self.updater.config.enabled();
        let can_click_action = enabled && self.updater.state != crate::win::update::UpdaterState::Installing;
        unsafe {
            let _ = EnableWindow(self.item(UPDATE_ACTION), can_click_action);
            let _ = EnableWindow(self.item(AUTO_CHECK_UPDATES), enabled);
            let _ = EnableWindow(self.item(AUTO_INSTALL_UPDATES), enabled);
        }
        self.message(AUTO_CHECK_UPDATES, BM_SETCHECK, usize::from(self.settings.auto_check_updates), 0);
        self.message(AUTO_INSTALL_UPDATES, BM_SETCHECK, usize::from(self.settings.auto_install_updates), 0);
        self.sync_settings_window();
    }

    pub(super) fn refresh_tailnet_controls(&self) {
        for (source, [status, address_field, copy, login, disable, logout]) in [
            (TailnetSource::Official, [TAILSCALE_STATUS, TAILSCALE_ADDRESS, TAILSCALE_COPY, TAILSCALE_LOGIN, TAILSCALE_DISABLE, TAILSCALE_LOGOUT]),
            (TailnetSource::Custom, [HEADSCALE_STATUS, HEADSCALE_ADDRESS, HEADSCALE_COPY, HEADSCALE_LOGIN, HEADSCALE_DISABLE, HEADSCALE_LOGOUT]),
        ] {
            let address = self.tailnet.address(source);
            self.set_text(status, self.tailnet.status_line(source));
            if self.text(address_field) != address {
                self.set_text(address_field, address);
            }
            for (button, enabled) in [
                (copy, !address.is_empty()),
                (login, self.tailnet.can_login(source)),
                (disable, self.tailnet.can_disable(source)),
                (logout, self.tailnet.can_logout(source)),
            ] {
                let _ = unsafe { EnableWindow(self.item(button), enabled) };
            }
        }
        self.refresh_sharing_tailnet();
        self.sync_settings_window();
    }

    pub(super) fn refresh_sharing_tailnet(&self) {
        let summary = [TailnetSource::Official, TailnetSource::Custom]
            .into_iter()
            .filter_map(|source| {
                let address = self.tailnet.address(source);
                (!address.is_empty()).then(|| format!("{} · {address}", source.title()))
            })
            .collect::<Vec<_>>()
            .join("\r\n");
        self.set_text(SHARING_TAILNET, &summary);
        self.workspace.show_sharing_tailnet(!summary.is_empty());
    }

    pub(super) fn set_tailnet_enabled(&mut self, source: TailnetSource, enabled: bool) {
        let saved = match source {
            TailnetSource::Official => &mut self.settings.tailscale_enabled,
            TailnetSource::Custom => &mut self.settings.headscale_enabled,
        };
        if *saved != enabled {
            *saved = enabled;
            self.save();
        }
    }

    pub(super) fn window_is_minimized_or_hidden(&self) -> bool {
        unsafe { IsIconic(self.window).as_bool() || !IsWindowVisible(self.window).as_bool() }
    }

    pub(super) fn finish_for_update_restart(&mut self) {
        self.requested_share = None;
        self.refresh_host_power();
        self.share_recovery = None;
        self.tailnet.share(None);
        self.sharing = None;
        unsafe {
            let _ = KillTimer(Some(self.window), TIMER_UPDATE_TICK);
            PostQuitMessage(0);
        }
    }

    pub(super) fn update_context(&self) -> crate::win::update::WindowUpdateContext {
        crate::win::update::WindowUpdateContext {
            has_host_connection: self.host_activity.connected(),
            viewer_count: self.viewers.len(),
            has_blocking_prompt: self.modal_prompt_open.load(Ordering::Acquire),
            is_sharing_enabled: self.requested_share.is_some(),
            window_minimized_or_hidden: self.window_is_minimized_or_hidden(),
        }
    }

    pub(super) fn trigger_manual_install(&mut self) {
        if self.host_activity.connected() {
            return self.alert("这台电脑正被远程控制。为避免远端失联，请先停止共享或等待会话结束后安装更新。");
        }
        if !self.viewers.is_empty() || !self.settings.auto_install_updates {
            let mut prompt = String::from("QuietDesk 将退出、安装更新并自动重新启动。");
            if !self.viewers.is_empty() {
                prompt.push_str("\n当前打开的远程控制窗口将会断开。");
            }
            if self.requested_share.is_some() {
                prompt.push_str("\n重启后会自动恢复本机共享。");
            }
            self.modal_prompt_open.store(true, Ordering::Release);
            let choice =
                unsafe { MessageBoxW(Some(self.window), PCWSTR(wide(&prompt).as_ptr()), w!("安装更新并重新启动"), MB_OKCANCEL | MB_ICONQUESTION) };
            self.modal_prompt_open.store(false, Ordering::Release);
            if choice != IDOK {
                return;
            }
        }
        let mut ctx = self.update_context();
        ctx.window_minimized_or_hidden = false;
        match self.updater.execute_install(false, ctx, &self.host_activity) {
            Ok(true) => self.finish_for_update_restart(),
            Ok(false) => self.refresh_update_controls(),
            Err(err) => {
                self.refresh_update_controls();
                self.alert(&err);
            }
        }
    }

    pub(super) fn show_update_notes(&mut self) {
        if let Some(url) = self.updater.manual_release_url.clone() {
            if let Err(err) = crate::win::update::open_verified_release_url(&url) {
                self.alert(&err);
            }
            return;
        }
        if let Some(manifest) = self.updater.manifest.clone() {
            let notes = manifest.notes.as_deref().filter(|s| !s.trim().is_empty()).unwrap_or(L::no_update_notes.text());
            let (version, build, published) = (&manifest.version, manifest.build, &manifest.published_at);
            let body = if english() {
                format!(
                    "New version: {version} (Build {build})\nPublished: {published}\n\n{notes}\n\nChoose Yes to open the GitHub release, No to skip this version, or Cancel to close."
                )
            } else {
                format!(
                    "新版本：{version}（Build {build}）\n发布时间：{published}\n\n{notes}\n\n点击“是”在浏览器查看 GitHub Release，“否”跳过此版本自动提醒，“取消”关闭窗口。"
                )
            };
            self.modal_prompt_open.store(true, Ordering::Release);
            let choice =
                unsafe { MessageBoxW(Some(self.window), PCWSTR(wide(&body).as_ptr()), L::update_notes_title.wide(), MB_YESNOCANCEL | MB_ICONINFORMATION) };
            self.modal_prompt_open.store(false, Ordering::Release);
            if choice == IDYES {
                if let Err(err) = crate::win::update::open_verified_release_url(&manifest.release_notes_url) {
                    self.alert(&err);
                }
            } else if choice == IDNO && !self.updater.busy() {
                self.settings.skipped_update_version = Some(manifest.version);
                self.save();
                self.updater.manifest = None;
                self.updater.state = crate::win::update::UpdaterState::Idle;
                let version = &self.updater.config.current_version;
                self.updater.status_text =
                    if english() { format!("Version skipped · Current version {version}") } else { format!("已跳过该版本 · 当前版本 {version}") };
                self.refresh_update_controls();
            }
            return;
        }
        let version = &self.updater.config.current_version;
        let build = self.updater.config.current_build;
        let arch = self.updater.config.arch.map_or("unknown", |a| a.as_str());
        let summary = if english() {
            format!(
                "Current version: {version} (Build {build} · {arch})\nUpdates are verified with an embedded Ed25519 public key and SHA-256.\nWhen automatic installation is enabled, QuietDesk downloads, installs, and restarts only when no remote control session is active. Sharing resumes after restart if it was already on."
            )
        } else {
            format!(
                "当前版本：{version}（Build {build} · {arch}）\n更新校验：内置 Ed25519 公钥验签 + SHA-256 完整性校验\n自动更新规则：开启“非远程控制空闲时自动下载并安装”后，仅在未控制其他电脑且未被其他电脑控制时后台下载、替换并自动重启（原已开启的本机共享会在重启后自动恢复）。"
            )
        };
        self.modal_prompt_open.store(true, Ordering::Release);
        unsafe {
            MessageBoxW(Some(self.window), PCWSTR(wide(&summary).as_ptr()), L::update_notes_title.wide(), MB_OK | MB_ICONINFORMATION);
        }
        self.modal_prompt_open.store(false, Ordering::Release);
    }

    pub(super) fn tick_updater(&mut self) {
        if self.managed_install {
            if self.workspace.page() == Page::Updates {
                self.refresh_update_controls();
            }
            return;
        }
        let ctx = self.update_context();
        if self.updater.tick(self.window, WM_UPDATE_EVENT, &self.settings, ctx, &self.host_activity) {
            self.finish_for_update_restart();
        } else {
            self.refresh_update_controls();
        }
    }

    pub(super) fn choose_language(&mut self) {
        let options = [
            TASKDIALOG_BUTTON { nButtonID: 1, pszButtonText: L::system_language.wide() },
            TASKDIALOG_BUTTON { nButtonID: 2, pszButtonText: w!("简体中文") },
            TASKDIALOG_BUTTON { nButtonID: 3, pszButtonText: w!("English") },
        ];
        let apply = [TASKDIALOG_BUTTON { nButtonID: IDOK.0, pszButtonText: L::apply.wide() }];
        let config = TASKDIALOGCONFIG {
            cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
            hwndParent: self.window,
            dwFlags: TDF_ALLOW_DIALOG_CANCELLATION,
            dwCommonButtons: TDCBF_CANCEL_BUTTON,
            pszWindowTitle: L::language_title.wide(),
            pszMainInstruction: L::language_prompt.wide(),
            cButtons: apply.len() as u32,
            pButtons: apply.as_ptr(),
            cRadioButtons: options.len() as u32,
            pRadioButtons: options.as_ptr(),
            nDefaultRadioButton: match self.settings.language.as_str() {
                "zh-CN" => 2,
                "en" => 3,
                _ => 1,
            },
            ..Default::default()
        };
        let mut button = 0;
        let mut option = 0;
        self.modal_prompt_open.store(true, Ordering::Release);
        let result = unsafe { TaskDialogIndirect(&config, Some(&mut button), Some(&mut option), None) };
        self.modal_prompt_open.store(false, Ordering::Release);
        if result.is_err() || button != IDOK.0 {
            return;
        }
        let language = match option {
            2 => "zh-CN",
            3 => "en",
            _ => "",
        };
        if self.settings.language == language {
            return;
        }
        let previous = std::mem::replace(&mut self.settings.language, language.to_owned());
        if let Err(error) = self.settings.save() {
            self.settings.language = previous;
            self.alert(&error.to_string());
            return;
        }
        unsafe { MessageBoxW(Some(self.window), L::language_restart.wide(), L::language_title.wide(), MB_OK | MB_ICONINFORMATION) };
    }

    pub(super) fn save(&self) {
        if let Err(error) = self.settings.save() {
            self.alert(&error.to_string());
        }
    }

    pub(super) fn refresh_startup(&mut self) {
        self.startup = Startup::current();
        let hint = match self.startup {
            Startup::AllUsers => L::login_all,
            Startup::OtherCopy => L::login_other,
            Startup::Unavailable => L::login_unavailable,
            _ => L::login_hint,
        };
        self.set_text(LOGIN_HINT, hint.text());
        self.message(LOGIN_START, BM_SETCHECK, usize::from(self.startup.enabled()), 0);
        let _ = unsafe { EnableWindow(self.item(LOGIN_START), self.startup.editable()) };
        self.sync_settings_window();
    }

    pub(super) fn set_startup(&mut self, enabled: bool) {
        let result = startup::set(enabled);
        self.refresh_startup();
        if let Err(error) = result {
            let message = if english() { "Could not change Windows startup" } else { "无法更改 Windows 登录自启" };
            self.alert(&format!("{message} · {error}"));
        } else if !enabled && self.requested_share.is_some() && self.sharing.is_none() {
            self.stop_sharing(L::not_sharing.text());
        } else {
            self.remember_login_sharing();
        }
    }

    pub(super) fn remember_login_sharing(&mut self) {
        if self.startup == Startup::Unavailable && self.requested_share.is_some() {
            return;
        }
        let saved = if self.startup.enabled() && self.account_share.sharing {
            self.local_identity.as_ref().and_then(|device| self.requested_share.as_ref()?.for_login(device.id))
        } else {
            None
        };
        let consent = if self.managed_install { &mut self.settings.managed_login_sharing } else { &mut self.settings.login_sharing };
        if *consent != saved {
            *consent = saved;
            self.save();
        }
    }

    pub(super) fn show_displays(&mut self, displays: Vec<RemoteDisplayInfo>, selected: Option<u32>) {
        self.displays = displays;
        self.active_display = selected;
        self.refresh_display_choices();
    }

    pub(super) fn refresh_display_choices(&self) {
        self.refresh_home_access();
        let choices = shared_display_choices(&self.displays, self.active_display, self.settings.shared_display);
        for id in [SHARED_DISPLAY, SHARING_DISPLAY] {
            self.message(id, CB_RESETCONTENT, 0, 0);
            for (index, choice) in choices.iter().enumerate() {
                self.message(id, CB_ADDSTRING, 0, wide(&choice.label).as_ptr() as isize);
                if choice.selected {
                    self.message(id, CB_SETCURSEL, index, 0);
                }
            }
            let _ = unsafe { EnableWindow(self.item(id), !choices.is_empty()) };
        }
    }

    pub(super) fn refresh_displays(&mut self) {
        match displays::available(self.active_display.or(self.settings.shared_display)) {
            Ok(displays) => self.show_displays(displays, self.active_display),
            Err(error) => {
                self.show_displays(Vec::new(), None);
                self.set_text(HOST_STATUS, &format!("无法读取显示器：{error}"));
            }
        }
    }

    pub(super) fn select_shared_display(&mut self, selected: Option<u32>) {
        self.refresh_displays();
        if self.displays.is_empty() || selected.is_some_and(|id| !self.displays.iter().any(|display| display.id == id)) {
            return self.alert("所选显示器当前不可用，请重新选择共享显示器。");
        }
        if let Some(sharing) = &self.sharing {
            if sharing.send(HostCommand::SelectDisplay(selected)).is_err() {
                self.alert("共享已结束，无法切换显示器。");
            }
        } else {
            self.settings.shared_display = selected;
            self.save();
            self.refresh_display_choices();
        }
    }

    pub(super) fn saved_host_key(&self) -> Option<PairingKey> {
        self.settings.host_code.as_deref().and_then(unprotect).and_then(|code| PairingKey::parse(&code).ok())
    }

    pub(super) fn host_key(&mut self) -> Option<PairingKey> {
        if let Some(key) = self.saved_host_key() {
            return Some(key);
        }
        if self.settings.host_code.is_some() {
            // A stored code that cannot be read is not replaced silently: other machines still hold it.
            self.alert("已保存的配对码无法读取（可能来自其他 Windows 账户）。点“重新生成”可换用新的配对码。");
            return None;
        }
        self.new_host_key()
    }

    pub(super) fn new_host_key(&mut self) -> Option<PairingKey> {
        let created = PairingKey::generate().and_then(|key| Ok((protect(&key.code())?, key)));
        match created {
            Ok((stored, key)) => {
                self.settings.host_code = Some(stored);
                self.save();
                self.host_code_visible = false;
                self.refresh_host_code();
                Some(key)
            }
            Err(error) => {
                self.alert(&error.to_string());
                None
            }
        }
    }
}
