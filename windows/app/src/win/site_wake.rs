use super::account::{Account, Membership};
use super::account_ui::{Action, Ui};
use super::device_directory::{choose, prompt};
use serde_json::{Value, json};
use uuid::Uuid;
use windows::Win32::Foundation::HWND;

#[derive(Clone, Debug)]
pub(super) struct Target {
    pub owner: Membership,
    pub epoch: u64,
    pub machine: Uuid,
    pub name: String,
}

impl Target {
    pub fn current(&self, account: &Account) -> bool {
        account
            .snapshot()
            .is_some_and(|state| state.directory_epoch == self.epoch && state.server.features.wake_relay && state.membership().as_ref() == Some(&self.owner))
    }

    pub fn request(&self, ui: &mut Ui, account: Account, action: &'static str, mut params: Value) {
        params["action"] = json!(action);
        params["machine"] = json!(self.machine);
        params["epoch"] = json!(self.epoch);
        ui.begin(account, "directory.wake", params, Action::Wake(self.clone(), action));
    }

    pub fn show(&self, parent: HWND, reply: &Value, action: &str) -> Option<(&'static str, Value)> {
        if action == "list" {
            return self.configure(parent, reply);
        }
        if matches!(action, "site" | "register" | "unregister") {
            let status = reply["status"].as_str().filter(|text| !text.is_empty()).unwrap_or("站点设置已保存");
            choose(parent, status, &["返回站点唤醒"])?;
            return Some(("inspect", json!({})));
        }
        let waiting = matches!(reply["job"]["state"].as_str(), Some("pending" | "claimed" | "sent"));
        let status = reply["status"].as_str().unwrap_or("通过已授权的同站点代理唤醒");
        let title = format!("{} · 站点唤醒\n{status}", self.name);
        let labels = if waiting { &["刷新状态", "取消等待", "站点设置"][..] } else { &["请求唤醒", "站点设置"][..] };
        let index = choose(parent, &title, labels)?;
        let action = if waiting { ["inspect", "cancel", "list"][index] } else { ["create", "list"][index] };
        Some((action, json!({})))
    }

    fn configure(&self, parent: HWND, reply: &Value) -> Option<(&'static str, Value)> {
        let member = reply["members"].as_array().into_iter().flatten().find(|item| item["machine"] == json!(self.machine));
        let empty = Value::Null;
        let member = member.unwrap_or(&empty);
        let site = member["site"].as_str().unwrap_or_default();
        let mac = member["mac"].as_str().unwrap_or_default();
        let status = if site.is_empty() { "尚未加入站点".into() } else { format!("站点 {site}") };
        let mut options = vec!["加入已有站点", "建立新站点", "移出站点"];
        if !site.is_empty() {
            options.push("授权同站点代理与登记网卡");
        }
        if !mac.is_empty() {
            options.push("撤销唤醒授权");
        }
        match choose(parent, &status, &options)? {
            0 => Some(("site", json!({"site":prompt(parent, "已有站点 UUID", site)?}))),
            1 => Some(("site", json!({"site":Uuid::new_v4()}))),
            2 => Some(("site", json!({}))),
            3 => {
                let proxy = prompt(parent, "已配置代发的同站点机器 UUID", member["proxy"].as_str().unwrap_or_default())?;
                let mac = prompt(parent, "目标网卡 MAC 地址", mac)?;
                Some(("register", json!({"site":site,"proxy":proxy,"mac":mac})))
            }
            4 => Some(("unregister", json!({}))),
            _ => None,
        }
    }
}
