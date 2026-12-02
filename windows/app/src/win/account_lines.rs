use super::account::{Line, Membership, Notice, Snapshot};
use super::tailnet::normalized_control_url;

pub(super) const TAB_ACCOUNT_LINES: usize = 1470;
pub(super) const LINE_WEB: usize = 1471;
pub(super) const LINE_PAGE_STATUS: usize = 1472;
pub(super) const LINE_PUBLIC_MODE: usize = 1473;
pub(super) const LINE_PREV: usize = 1474;
pub(super) const LINE_NEXT: usize = 1475;
pub(super) const LINE_ROWS: usize = 3;
const LINE_BASE: usize = 1480;
const FIELDS: usize = 7;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[repr(usize)]
pub(super) enum Field {
    Name,
    Status,
    Detail,
    Toggle,
    Copy,
    Login,
    Dismiss,
}

pub(super) fn control(row: usize, field: Field) -> usize {
    LINE_BASE + row * FIELDS + field as usize
}

pub(super) fn command(id: usize) -> Option<(usize, Field)> {
    let index = id.checked_sub(LINE_BASE)?;
    let row = index / FIELDS;
    if row >= LINE_ROWS {
        return None;
    }
    let field = match index % FIELDS {
        3 => Field::Toggle,
        4 => Field::Copy,
        5 => Field::Login,
        6 => Field::Dismiss,
        _ => return None,
    };
    Some((row, field))
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(super) struct Visibility {
    pub row: bool,
    pub copy: bool,
    pub login: bool,
    pub dismiss: bool,
}

impl Visibility {
    pub fn shows(self, id: usize) -> bool {
        self.row
            && match command(id).map(|(_, field)| field) {
                Some(Field::Copy) => self.copy,
                Some(Field::Login) => self.login,
                Some(Field::Dismiss) => self.dismiss,
                _ => true,
            }
    }
}

pub(super) fn eligible_for_browser(line: &Line) -> bool {
    line.enabled && line.enrollment == "interactive" && line.state == "needsLogin"
}

pub(super) fn visibility(line: &Line, snapshot: &Snapshot) -> Visibility {
    Visibility { row: true, copy: !line.ip.is_empty(), login: eligible_for_browser(line), dismiss: notice(line, snapshot).is_some() }
}

pub(super) fn notice<'a>(line: &Line, snapshot: &'a Snapshot) -> Option<&'a Notice> {
    snapshot.notices.as_deref()?.iter().find(|notice| notice.kind == "lineExpiring" && notice.line == line.id)
}

pub(super) fn title(line: &Line) -> String {
    let kind = match line.kind.as_str() {
        "platform" => "公共网络",
        "headscale" => "自建 Headscale",
        "tailscale" => "官方 Tailscale",
        _ => "账号线路",
    };
    if line.name == kind { kind.into() } else { format!("{} · {kind}", line.name) }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct PublicModeOption {
    pub label: String,
    pub mode: String,
    pub fixed_node_id: String,
}

pub(super) fn public_mode_options(snapshot: &Snapshot) -> (Vec<PublicModeOption>, usize, bool) {
    let Some(policy) = &snapshot.public_network else {
        return (Vec::new(), 0, false);
    };
    let nodes: Vec<&Line> = snapshot.lines.iter().filter(|line| line.kind == "platform" && !line.node_id.is_empty()).collect();
    if nodes.is_empty() {
        return (Vec::new(), 0, false);
    }
    let locked_suffix = if policy.allow_client_override { "" } else { "（管理员锁定）" };
    let mut options = Vec::with_capacity(nodes.len() + 2);
    options
        .push(PublicModeOption { label: format!("公共节点：自动（双端择优）{locked_suffix}"), mode: "auto".into(), fixed_node_id: String::new() });
    let mut selected = 0usize;
    for node in nodes {
        let mut label = format!("公共节点：固定 · {}", node.name);
        if node.latency_ms > 0 {
            use std::fmt::Write as _;
            let _ = write!(label, " ({} ms)", node.latency_ms);
        } else if node.state == "unavailable" {
            label.push_str(" (不可用)");
        }
        if !policy.allow_client_override && policy.mode == "fixed" && policy.fixed_node_id == node.node_id {
            label.push_str(locked_suffix);
        }
        if policy.mode == "fixed" && policy.fixed_node_id == node.node_id {
            selected = options.len();
        }
        options.push(PublicModeOption { label, mode: "fixed".into(), fixed_node_id: node.node_id.clone() });
    }
    if policy.overridden && policy.allow_client_override {
        options.push(PublicModeOption { label: "恢复服务默认模式".into(), mode: String::new(), fixed_node_id: String::new() });
    }
    (options, selected, policy.allow_client_override)
}

pub(super) fn status(line: &Line) -> String {
    let state = match line.state.as_str() {
        "running" => "运行中",
        "needsLogin" => "等待登录",
        "needsApproval" => "等待管理员批准",
        "starting" => "正在启动",
        "disabled" => "已停用",
        "unavailable" => "不可用",
        "error" => "线路错误",
        _ => "等待状态",
    };
    let address = if line.ip.is_empty() { "组网地址未分配" } else { &line.ip };
    if line.latency_ms > 0 {
        format!("{state} · {address} · 延迟 {} ms · 对端 {}", line.latency_ms, line.peers)
    } else {
        format!("{state} · {address} · 对端 {}", line.peers)
    }
}

pub(super) fn detail(line: &Line, snapshot: &Snapshot, manual_control: Option<&str>) -> String {
    let mut details = Vec::new();
    if let Some(policy) = &snapshot.public_network
        && policy.mode == "fixed"
        && !line.node_id.is_empty()
        && policy.fixed_node_id == line.node_id
    {
        details.push("当前已固定使用此公共节点");
    }
    if !line.message.is_empty() {
        details.push(line.message.as_str());
    }
    if !line.control_url.is_empty() && manual_control.is_some_and(|manual| normalized_control_url(&line.control_url).is_ok_and(|control| control == manual)) {
        details.push("手动 Headscale 与此线路使用同一控制服务器。两者独立运行，可停用手动节点。");
    }
    if let Some(expiry) = notice(line, snapshot) {
        details.push(&expiry.text);
    }
    details.join("\n")
}

#[derive(Clone, Debug)]
pub(super) struct Login {
    membership: Membership,
    pub line: String,
    control_url: String,
}

pub(super) enum Browser<'a> {
    Waiting,
    Open { address: &'a str, control_url: &'a str },
    Done,
}

impl Login {
    pub fn new(membership: Membership, line: &Line) -> Self {
        Self { membership, line: line.id.clone(), control_url: line.control_url.clone() }
    }

    pub fn browser<'a>(&self, snapshot: &'a Snapshot) -> Browser<'a> {
        if snapshot.membership().as_ref() != Some(&self.membership) {
            return Browser::Done;
        }
        let Some(line) = snapshot.lines.iter().find(|line| line.id == self.line && line.control_url == self.control_url) else {
            return Browser::Done;
        };
        if !line.enabled || line.enrollment != "interactive" {
            return Browser::Done;
        }
        if eligible_for_browser(line) && !line.auth_url.is_empty() {
            return Browser::Open { address: &line.auth_url, control_url: &line.control_url };
        }
        if matches!(line.state.as_str(), "needsLogin" | "starting") { Browser::Waiting } else { Browser::Done }
    }
}

pub(super) fn verification_snapshot() -> Snapshot {
    use serde_json::json;
    use uuid::Uuid;

    serde_json::from_value(json!({
        "rev": 1, "phase": "loggedIn",
        "server": {"url": "https://account.example", "webURL": "https://account.example", "name": "合成服务", "reachable": true, "registration": "closed"},
        "login": {"stage": ""},
        "account": {"id": Uuid::new_v4(), "displayName": "合成测试账号", "username": "fixture"},
        "device": {"uuid": Uuid::new_v4(), "name": "合成测试设备", "nid": 123456789},
        "settings": {"accountDirect": true, "confirmAccountDirect": false},
        "lines": [
            {"id":"platform","kind":"platform","name":"公共网络","state":"unavailable","enabled":true,
             "message":"公共网络容量已满，其余线路不受影响。"},
            {"id":"ln_local0000000","kind":"headscale","name":"办公室","state":"needsLogin","enabled":true,
             "enrollment":"interactive","message":"等待网页登录","controlURL":"https://headscale.example"},
            {"id":"ln_official0000","kind":"tailscale","name":"家中","state":"running","enabled":true,
             "enrollment":"shared_key","message":"","ip":"100.64.0.12","peers":2}
        ],
        "notices": [{"id":"notice-fixture","type":"lineExpiring","text":"共享密钥即将到期","line":"ln_official0000"}]
    }))
    .expect("synthetic account snapshot")
}

pub(super) fn verify_browser_and_presentation(state: &Snapshot) -> Result<(), String> {
    let line = &state.lines[1];
    let login = Login::new(state.membership().ok_or("fixture membership missing")?, line);
    if !matches!(login.browser(state), Browser::Waiting)
        || !detail(line, state, Some("https://headscale.example")).contains("同一控制服务器")
        || detail(line, state, Some("https://another.example")).contains("同一控制服务器")
        || !status(&state.lines[2]).contains("运行中 · 100.64.0.12 · 对端 2")
        || !detail(&state.lines[0], state, None).contains("公共网络容量已满")
        || notice(&state.lines[2], state).is_none()
    {
        return Err("synthetic account line presentation did not match its snapshot".into());
    }
    let mut later = state.clone();
    later.lines[1].auth_url = "https://headscale.example/register/fixture".into();
    if !matches!(login.browser(&later), Browser::Open { address: "https://headscale.example/register/fixture", .. }) {
        return Err("queued browser login did not use the later snapshot".into());
    }
    later.lines[1].control_url = "https://another.example".into();
    if !matches!(login.browser(&later), Browser::Done) {
        return Err("queued login survived a changed control server".into());
    }
    later.lines[1].control_url = line.control_url.clone();
    later.account = None;
    if !matches!(login.browser(&later), Browser::Done) {
        return Err("queued login survived logout".into());
    }
    Ok(())
}
