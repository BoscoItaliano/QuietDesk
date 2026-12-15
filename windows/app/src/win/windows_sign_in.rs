//! Windows authenticates Remote Desktop connections. QuietDesk only publishes
//! an approved private listener and opens the OS client on explicit request.
use super::account::{Account, DirectoryDevice, Membership, Snapshot, unix_time};
use super::tailnet::{helper_root, spawn_helper};
use quietdesk_core::account::DeviceId;
use serde::Deserialize;
use serde_json::{Value, json};
use std::io::{self, Read};
use std::net::SocketAddrV4;
use std::time::{Duration, Instant};
use uuid::Uuid;

pub(super) fn endpoint(value: &str) -> Option<SocketAddrV4> {
    let address = value.parse::<SocketAddrV4>().ok()?;
    let ip = address.ip();
    let overlay = matches!(ip.octets(), [100, 64..=127, _, _]);
    (address.port() != 0 && (ip.is_private() || overlay) && address.to_string() == value).then_some(address)
}

pub(super) fn live(until: i64, now: i64) -> bool {
    until > now && until <= now.saturating_add(90)
}

pub(super) fn listed(peer: &DirectoryDevice, now: i64) -> Option<i64> {
    let machine = peer.managed_machine.as_ref()?;
    (!peer.local
        && peer.device.platform.eq_ignore_ascii_case("windows")
        && !machine.id.is_nil()
        && machine.version > 0
        && machine.online_role == "agent"
        && machine.windows_sign_in
        && live(machine.online_until, now))
    .then_some(machine.online_until)
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct Target {
    owner: Membership,
    epoch: u64,
    generation: u64,
    pub device: Uuid,
    pub nid: DeviceId,
    machine: Uuid,
    version: i64,
}

/// The first lookup is for display. Resolve a second time after the user confirms
/// so a withdrawn or reassigned address cannot be used from a stale dialog.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Destination {
    pub address: SocketAddrV4,
    pub until: i64,
}

impl Destination {
    pub fn confirms(self, fresh: Self, now: i64) -> bool {
        live(self.until, now) && live(fresh.until, now) && fresh.address == self.address
    }
}

impl Target {
    pub fn selected(state: &Snapshot, device: Uuid, now: i64) -> Option<Self> {
        if !state.server.reachable || !state.server.features.managed_machines || device.is_nil() || device == state.device.uuid {
            return None;
        }
        let peer = state.devices.iter().find(|p| p.device.uuid == device)?;
        listed(peer, now)?;
        let machine = peer.managed_machine.as_ref()?;
        let nid = peer.device.nid;
        if state.device.nid == u32::from(nid)
            || state
                .devices
                .iter()
                .filter(|p| p.device.uuid == device || p.device.nid == nid || p.managed_machine.as_ref().is_some_and(|m| m.id == machine.id))
                .count()
                != 1
        {
            return None;
        }
        Some(Self {
            owner: state.membership()?,
            epoch: state.directory_epoch,
            generation: state.helper_generation,
            device,
            nid,
            machine: machine.id,
            version: machine.version,
        })
    }

    pub fn current(&self, account: &Account) -> bool {
        account.current_snapshot().and_then(|s| Self::selected(&s, self.device, unix_time())).as_ref() == Some(self)
    }

    pub fn params(&self) -> Value {
        json!({"action":"windowsSignIn","id":self.machine, "version":self.version, "deviceUUID":self.device})
    }

    pub fn resolve(&self, reply: &Value, now: i64) -> Option<Destination> {
        let until = reply["onlineUntil"].as_i64()?;
        if reply["id"] != self.machine.to_string()
            || reply["deviceUUID"] != self.device.to_string()
            || reply["version"] != self.version
            || reply["state"] != "bound"
            || reply["windowsSignIn"] != true
            || reply["onlineRole"] != "agent"
            || !live(until, now)
        {
            return None;
        }
        Some(Destination { address: endpoint(reply["windowsSignInAddress"].as_str()?)?, until })
    }
}

#[derive(Deserialize)]
pub(super) struct LocalProbe {
    pub state: String,
    #[serde(default)]
    pub options: Vec<Network>,
}

#[derive(Deserialize)]
pub(super) struct Network {
    pub binding: String,
    pub interface: String,
    pub address: String,
}

fn decode_probe(data: &[u8]) -> io::Result<LocalProbe> {
    let result: LocalProbe = serde_json::from_slice(data)?;
    if result.options.len() > 16
        || (result.state == "ready") == result.options.is_empty()
        || result.options.iter().any(|n| {
            n.interface.is_empty()
                || n.interface.len() > 512
                || n.interface.chars().any(|c| c.is_control() || matches!(c,'\u{202a}'..='\u{202e}'|'\u{2066}'..='\u{2069}'))
                || n.binding.len() != 64
                || !n.binding.bytes().all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase())
                || endpoint(&n.address).is_none()
                || result.options.iter().filter(|other| other.binding == n.binding).count() != 1
        })
    {
        return Err(io::Error::other("invalid local sign-in status"));
    }
    Ok(result)
}

pub(super) fn probe() -> io::Result<LocalProbe> {
    let mut child = spawn_helper(&helper_root()?, |cmd| {
        cmd.arg("--windows-sign-in-status");
    })?;
    drop(child.stdin.take());
    let output = child.stdout.take().ok_or_else(|| io::Error::other("no probe output"))?;
    let reader = std::thread::Builder::new().name("quietdesk-probe-output".into()).spawn(move || {
        let mut bytes = Vec::new();
        output.take(32769).read_to_end(&mut bytes)?;
        if bytes.len() > 32768 {
            return Err(io::Error::other("oversized probe result"));
        }
        decode_probe(&bytes)
    });
    let deadline = Instant::now() + Duration::from_secs(8);
    while reader.is_ok() && Instant::now() < deadline {
        match child.try_wait() {
            Ok(Some(exit)) if exit.success() => return reader?.join().map_err(|_| io::Error::other("probe stopped"))?,
            Ok(None) => std::thread::sleep(Duration::from_millis(40)),
            _ => break,
        }
    }
    let _ = child.kill();
    let _ = child.wait();
    Err(io::Error::other("probe failed"))
}

#[derive(Debug, PartialEq, Eq)]
pub(super) struct Approval {
    pub machine: Uuid,
    pub version: i64,
    member: super::account::Membership,
    epoch: u64,
}

pub(super) fn reservation(status: &Value) -> Option<Uuid> {
    Uuid::parse_str(status["reservation"]["id"].as_str()?).ok().filter(|u| !u.is_nil())
}

pub(super) fn approval(status: &Value, account: &Snapshot) -> Option<Approval> {
    let machine = reservation(status)?;
    let m = &status["machine"];
    let version = m["version"].as_i64()?;
    let member = account.membership()?;
    (account.server.features.managed_machines
        && status["server"] == account.server.url
        && status["reservation"]["deviceUUID"] == account.device.uuid.to_string()
        && status["retired"] != true
        && status["disabled"] != true
        && status["reportError"].is_null()
        && m["id"] == machine.to_string()
        && m["state"] == "bound"
        && version > 0
        && m["canPublishWindowsSignIn"] == true
        && m["onlineRole"] == "agent"
        && live(m["onlineUntil"].as_i64()?, unix_time()))
    .then_some(Approval { machine, version, member, epoch: account.directory_epoch })
}

pub(super) fn summary(status: &Value, running: bool, now: i64) -> &'static str {
    if !running {
        return "受管服务未运行或状态不可用 · 无法确认发布状态";
    }
    if status["retired"] == true || status["disabled"] == true {
        return "机器身份已停用，请先重新登记。";
    }
    if reservation(status).is_none() {
        return "尚未登记 · 请在「设置 → 软件更新 → 受管机器」绑定本机。";
    }
    let m = &status["machine"];
    let listed = m["windowsSignIn"] == true && m["onlineRole"] == "agent" && m["state"] == "bound" && live(m["onlineUntil"].as_i64().unwrap_or_default(), now);
    if status["windowsSignInEnabled"] != true {
        if listed {
            return "已停止发布 · 等待服务器上的旧入口到期";
        }
        if m["state"] != "bound" {
            return "未发布 · 请先完成本机绑定并等待心跳。";
        }
        if m["canPublishWindowsSignIn"] != true {
            return "未发布 · 需要支持此功能的服务器和个人受管设备。";
        }
        return "未发布登录入口 · 请先检查本机条件。";
    }
    match status["windowsSignInState"].as_str() {
        Some("ready") if status["reportError"].is_object() => "本机已授权 · 最近一次服务器报告失败",
        Some("ready") if listed => "已发布登录入口 · 同账号设备可请求地址",
        Some("ready") => "本机已授权 · 等待服务器确认",
        Some("networkChanged") => "暂停发布 · 网络或端口已变化，请重新选择。",
        Some("nla") => "暂停发布 · 需启用网络级别身份验证（NLA）。",
        Some("disabled" | "policy") => "暂停发布 · 系统远程桌面已关闭或受策略限制。",
        Some("network") => "暂停发布 · 未找到可用的内网地址。",
        _ => "本机已授权 · 登录条件待检查",
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn viewer() -> (Snapshot, Uuid, Value) {
        let mut state = crate::win::account_lines::verification_snapshot();
        state.server.features.managed_machines = true;
        let uuid = Uuid::new_v4();
        let machine = json!({"id":Uuid::new_v4(),"version":12,"onlineUntil":160,"onlineRole":"agent","windowsSignIn":true});
        state.devices.push(
            serde_json::from_value(json!({
                "uuid":uuid,"nid":987654321,"name":"Test","platform":"Windows","self":false,
                "status":"offline","lastSeen":0,"managedMachine":machine
            }))
            .unwrap(),
        );
        let mut reply = machine;
        reply["state"] = json!("bound");
        reply["deviceUUID"] = json!(uuid);
        reply["windowsSignInAddress"] = json!("192.168.4.1:3389");
        (state, uuid, reply)
    }

    #[test]
    fn windows_sign_in_uses_an_unambiguous_personal_agent_even_without_a_user_desktop() {
        let (state, uuid, reply) = viewer();
        let target = Target::selected(&state, uuid, 100).unwrap();
        assert_eq!(target.params(), json!({"id":reply["id"],"deviceUUID":uuid,"version":12,"action":"windowsSignIn"}));
        assert!(Target::selected(&state, uuid, 160).is_none());
        assert!(Target::selected(&state, uuid, 69).is_none());
        for i in 0..12 {
            let mut s = state.clone();
            match i {
                0 => s.device.uuid = uuid,
                1 => s.devices[0].local = true,
                2 => s.devices[0].device.platform = "linux".into(),
                3 => s.server.reachable = false,
                4 => s.server.features.managed_machines = false,
                5 => s.devices[0].managed_machine = None,
                6 => s.devices[0].managed_machine.as_mut().unwrap().windows_sign_in = false,
                7 => s.devices.push(s.devices[0].clone()),
                8 => s.devices[0].managed_machine.as_mut().unwrap().version += 1,
                9 => s.helper_generation += 1,
                10 => s.directory_epoch += 1,
                _ => s.account.as_mut().unwrap().id = Uuid::new_v4(),
            }
            assert_ne!(Target::selected(&s, uuid, 100).as_ref(), Some(&target));
        }
        let old: super::super::account::ManagedMachine = serde_json::from_value(json!({"id":reply["id"]})).unwrap();
        assert!(!old.windows_sign_in);
    }

    #[test]
    fn windows_sign_in_revalidates_the_confirmed_address_and_lease() {
        let (state, uuid, reply) = viewer();
        let target = Target::selected(&state, uuid, 100).unwrap();
        let approved = target.resolve(&reply, 100).unwrap();
        for (key, value) in [
            ("id", json!(Uuid::new_v4())),
            ("deviceUUID", json!(state.device.uuid)),
            ("version", json!(11)),
            ("state", json!("revoked")),
            ("onlineUntil", json!(100)),
            ("onlineUntil", json!(191)),
            ("onlineRole", json!("host")),
            ("windowsSignIn", json!(false)),
            ("windowsSignInAddress", json!("192.168.4.1:3389 /admin")),
            ("windowsSignInAddress", json!("0.0.0.0:8")),
        ] {
            let mut bad = reply.clone();
            bad[key] = value;
            assert!(target.resolve(&bad, 100).is_none(), "{key}");
        }
        let mut renewed = reply;
        renewed["onlineUntil"] = json!(180);
        let fresh = target.resolve(&renewed, 120).unwrap();
        assert!(approved.confirms(fresh, 120));
        assert!(!approved.confirms(fresh, 160));
        renewed["windowsSignInAddress"] = json!("192.168.4.2:3389");
        assert!(!approved.confirms(target.resolve(&renewed, 120).unwrap(), 120));
    }

    #[test]
    fn windows_sign_in_requires_fresh_owner_and_approved_network() {
        let mut account = crate::win::account_lines::verification_snapshot();
        account.server.features.managed_machines = true;
        let id = Uuid::new_v4();
        let now = unix_time();
        let s = json!({"server":account.server.url,"reservation":{"id":id,"deviceUUID":account.device.uuid},
            "machine":{"id":id,"version":1,"onlineRole":"agent","state":"bound","onlineUntil":now+60,
            "windowsSignIn":true,"canPublishWindowsSignIn":true},"windowsSignInEnabled":true,"windowsSignInState":"ready"});
        let a = approval(&s, &account).unwrap();
        assert_eq!(a.machine, id);
        assert!(summary(&s, true, now).starts_with("已发布"));
        assert!(!summary(&s, true, now + 60).starts_with("已发布"));
        assert!(!summary(&s, false, now).starts_with("已发布"));
        for (key, value) in [
            ("id", json!(Uuid::new_v4())),
            ("version", json!(0)),
            ("onlineRole", json!("host")),
            ("onlineUntil", json!(now)),
            ("onlineUntil", json!(now + 999)),
            ("canPublishWindowsSignIn", json!(false)),
        ] {
            let mut bad = s.clone();
            bad["machine"][key] = value;
            assert!(approval(&bad, &account).is_none());
        }
        account.device.uuid = Uuid::new_v4();
        assert!(approval(&s, &account).is_none());
        assert_eq!(reservation(&s), Some(id));
    }

    #[test]
    fn windows_sign_in_probe_uses_exact_private_socket_and_binding() {
        let mut candidate = json!({"state":"ready","options":[{"interface":"LAN","address":"10.0.1.5:3390","binding":"a".repeat(64)}]});
        assert!(decode_probe(candidate.to_string().as_bytes()).is_ok());
        for value in ["", "localhost:3389", "10.0.1.1:0", "127.0.0.1:88", "10.0.1.5:3389 /admin", "10.0.1.5:080", "100.128.0.1:23", "8.8.8.8:53", "[::1]:3389"]
        {
            assert!(endpoint(value).is_none(), "{value}");
        }
        assert!(endpoint("100.64.0.1:65535").is_some());
        candidate["options"][0]["interface"] = json!("LAN\nextra");
        assert!(decode_probe(candidate.to_string().as_bytes()).is_err());
    }

    #[test]
    #[ignore = "requires the verified embedded helper on an isolated Windows desktop"]
    fn windows_sign_in_local_probe_is_read_only() {
        assert_eq!(std::env::var("QUIETDESK_ISOLATED_DESKTOP_CHECK").as_deref(), Ok("1"));
        assert_ne!(env!("QUIETDESK_WINDOWS_APP_ID"), "QuietDesk.Windows");
        let s = probe().unwrap();
        assert!(matches!(s.state.as_str(), "ready" | "home" | "unknown" | "disabled" | "policy" | "service" | "nla" | "network" | "listener"));
        println!("probe status {}", s.state);
    }
}
