use crate::Result;
use quietdesk_core::account::AccountBridge;
use serde_json::{Value, json};

fn valid_revision(text: &str) -> bool {
    text.len() == 32
        && text
            .bytes()
            .all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase())
}

pub(super) fn command(args: &[&str], bridge: &dyn AccountBridge) -> Result<()> {
    let state = bridge.request("account.state", json!({}))?;
    let server = &state["server"];
    let origin = server["url"]
        .as_str()
        .filter(|v| !v.is_empty())
        .ok_or("请先配置账号服务器")?;
    let account = &state["account"]["id"];
    let device = &state["device"]["uuid"];
    if state["phase"] != "loggedIn" || !account.is_string() || !device.is_string() {
        return Err("请先登录账号".into());
    }
    let revision = match state.get("telemetryRevision") {
        None => "",
        Some(Value::String(v)) if valid_revision(v) => v,
        _ => return Err("无法确认本机授权状态".into()),
    };
    let supported = server["features"]["clientIncidents"] == true;
    let enabled = !revision.is_empty();
    let next = match args {
        [] | ["status"] => {
            println!(
                "{}",
                json!({"server":origin, "enabled":enabled, "supported":supported})
            );
            println!("故障统计默认关闭。开启后，设备签名会向当前账号服务器标识本机。");
            println!("仅上报版本、平台、架构、角色、阶段和故障分类，按天汇总保留 14 天。");
            println!("不发送画面、输入、剪贴板、连接地址或原始日志。");
            return Ok(());
        }
        ["on", expected] if *expected != origin => {
            return Err("账号服务器地址已变化，请重新核对".into());
        }
        ["on", _] if !supported => return Err("当前账号服务器未提供故障统计".into()),
        ["on", _] => true,
        ["off"] => false,
        _ => return Err(crate::INVALID.into()),
    };
    if enabled != next {
        let reply = bridge.request(
            "account.telemetry.set",
            json!({
                "enabled":next, "server":origin, "accountID":account,
                "deviceUUID":device, "revision":revision
            }),
        )?;
        let confirmed = match reply.get("revision") {
            None => !next && reply.is_object(),
            Some(Value::String(v)) => {
                if next {
                    valid_revision(v)
                } else {
                    v.is_empty()
                }
            }
            _ => false,
        };
        if !confirmed {
            return Err("未能确认故障统计设置，请重新检查".into());
        }
    }
    println!("{}", json!({"enabled":next}));
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use quietdesk_core::account::AccountBridgeError;
    use std::sync::Mutex;

    struct Fixture {
        state: Value,
        writes: Mutex<Vec<Value>>,
        reply: Value,
    }

    impl AccountBridge for Fixture {
        fn request(
            &self,
            operation: &str,
            params: Value,
        ) -> std::result::Result<Value, AccountBridgeError> {
            match operation {
                "account.state" => Ok(self.state.clone()),
                "account.telemetry.set" => {
                    self.writes.lock().unwrap().push(params);
                    Ok(self.reply.clone())
                }
                _ => panic!("unexpected operation"),
            }
        }
    }

    #[test]
    fn telemetry_only_writes_for_the_reviewed_server_and_current_local_preference() {
        let origin = "https://account.example";
        let marker = "a".repeat(32);
        let mut fixture = Fixture {
            state: json!({"phase":"loggedIn","account":{"id":"owner"},"device":{"uuid":"viewer"},
                "server":{"url":origin,"features":{"clientIncidents":true}}}),
            writes: Mutex::default(),
            reply: json!({"revision":marker}),
        };
        command(&[], &fixture).unwrap();
        command(&["off"], &fixture).unwrap();
        assert!(command(&["on"], &fixture).is_err());
        assert!(command(&["on", "https://other.example"], &fixture).is_err());
        assert!(fixture.writes.lock().unwrap().is_empty());
        command(&["on", origin], &fixture).unwrap();
        assert_eq!(
            fixture.writes.lock().unwrap()[0],
            json!({"server":origin,"accountID":"owner","deviceUUID":"viewer","revision":"","enabled":true})
        );
        fixture.state["server"]["features"] = json!({});
        assert!(command(&["on", origin], &fixture).is_err());
        fixture.state["telemetryRevision"] = json!(marker);
        assert!(command(&["off"], &fixture).is_err());
        fixture.reply = json!({});
        command(&["off"], &fixture).unwrap();
        assert_eq!(
            fixture.writes.lock().unwrap().last().unwrap()["revision"],
            marker
        );
        fixture.state["phase"] = json!("loggedOut");
        assert!(command(&["off"], &fixture).is_err());
    }
}
