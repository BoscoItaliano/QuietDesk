use super::*;
use quietdesk_core::account::AccountBridge;

impl Main {
    pub(super) fn refresh_telemetry(&self, account: Option<&Account>) {
        let state = account.and_then(Account::current_snapshot).filter(|s| s.membership().is_some());
        let supported = state.as_ref().is_some_and(|s| s.server.features.client_incidents);
        let revision = state.as_ref().map_or("", |s| &s.telemetry_revision);
        let enabled = !revision.is_empty();
        self.message(TELEMETRY, BM_SETCHECK, usize::from(enabled), 0);
        let _ = unsafe { EnableWindow(self.item(TELEMETRY), (enabled || supported) && !self.account_ui.dirty) };
        let message = if !supported {
            L::telemetry_wait
        } else if enabled {
            L::telemetry_on
        } else {
            L::telemetry_off
        };
        self.set_text(TELEMETRY_STATUS, message.text());
        let reachable = supported && state.as_ref().is_some_and(|s| s.server.reachable);
        if let Some(account) = account
            && let Some(incident) = crate::win::crash_report::observe_consent(revision, reachable && !self.account_ui.dirty)
        {
            let account = account.clone();
            let payload = json!({"revision":revision,"incident":incident});
            // One bounded attempt per incident. The bridge rechecks consent,
            // membership and the server feature before sending anything.
            let _ = std::thread::Builder::new().name("quietdesk-incident".into()).spawn(move || {
                let _ = account.request("account.telemetry.send", payload);
            });
        } else if account.is_none() {
            crate::win::crash_report::observe_consent("", false);
        }
    }

    pub(super) fn toggle_telemetry(&mut self) {
        let Some(account) = self.account.get() else {
            self.refresh_telemetry(None);
            return;
        };
        let Some(state) = account.current_snapshot() else {
            self.refresh_telemetry(None);
            return;
        };
        let Some(owner) = state.membership() else {
            self.refresh_telemetry(None);
            return;
        };
        let Some(profile) = state.account.as_ref() else { return };
        let enable = state.telemetry_revision.is_empty();
        self.message(TELEMETRY, BM_SETCHECK, usize::from(!enable), 0);
        if self.account_ui.dirty || enable && !state.server.features.client_incidents {
            return;
        }
        if enable {
            let Some(_consent) = self.host_activity.begin_account_consent() else {
                return self.alert("请先结束本机被控会话，再决定是否发送故障统计。");
            };
            if DesktopLease::acquire().initial_status().is_err() {
                return self.alert("请在本机 Windows 桌面完成确认。");
            }
            let prompt = if english() {
                format!(
                    "Enable failure reports on this device for {}?\n\nFuture connection failures and the last incident after a restart may send version, build, architecture, role, stage, error category and a numeric code location to the signed-in account server. The server authenticates this device and keeps daily counts for 14 days. No raw logs, screen content, clipboard, keys or connection targets are sent. You can turn this off at any time.",
                    state.server.url
                )
            } else {
                format!(
                    "允许本设备向 {} 发送故障统计？\n\n只发送今后的连接故障及重启后发现的最近一次异常。字段包括版本、构建号、架构、角色、阶段、错误分类和代码位置编号。\n\n服务器会验证设备身份，按日汇总并保留 14 天。不上传原始日志、屏幕、剪贴板、按键或连接地址。可随时关闭。",
                    state.server.url
                )
            };
            if !self.confirm_account_action(&prompt) {
                return;
            }
        }
        let params =
            json!({"enabled":enable,"server":state.server.url,"accountID":profile.id,"deviceUUID":state.device.uuid,"revision":state.telemetry_revision});
        self.account_ui.begin(account, "account.telemetry.set", params, Action::Telemetry(owner));
        let _ = unsafe { EnableWindow(self.item(TELEMETRY), false) };
    }
}
