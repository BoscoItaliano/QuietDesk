use super::account::{Account, Membership};
use super::account_lines::Login;
use quietdesk_core::account::{AccountBridge, AccountBridgeError};
use serde_json::{Value, json};
use std::cell::RefCell;
use std::sync::mpsc;
use std::thread;
use std::time::{Duration, Instant};
use uuid::Uuid;

pub(super) const NAV_ACCOUNT: usize = 1400;
pub(super) const ACCOUNT_STATUS: usize = 1401;
pub(super) const ACCOUNT_SERVER: usize = 1402;
pub(super) const ACCOUNT_PROBE: usize = 1403;
pub(super) const ACCOUNT_FINGERPRINT: usize = 1404;
pub(super) const ACCOUNT_PIN: usize = 1405;
pub(super) const ACCOUNT_USERNAME: usize = 1406;
pub(super) const ACCOUNT_PASSWORD: usize = 1407;
pub(super) const ACCOUNT_TOTP: usize = 1408;
pub(super) const ACCOUNT_LOGIN: usize = 1409;
pub(super) const ACCOUNT_LINK: usize = 1410;
pub(super) const ACCOUNT_LINK_LOGIN: usize = 1411;
pub(super) const ACCOUNT_CODE_LOGIN: usize = 1412;
pub(super) const ACCOUNT_CANCEL_LOGIN: usize = 1413;
pub(super) const ACCOUNT_CODE_STATUS: usize = 1414;
pub(super) const ACCOUNT_DEVICES: usize = 1415;
pub(super) const ACCOUNT_DEVICE_NAME: usize = 1416;
pub(super) const ACCOUNT_RENAME: usize = 1417;
pub(super) const ACCOUNT_REMOVE: usize = 1418;
pub(super) const ACCOUNT_ENROLL: usize = 1419;
pub(super) const ACCOUNT_CODE: usize = 1420;
pub(super) const ACCOUNT_LOOKUP: usize = 1421;
pub(super) const ACCOUNT_WEB: usize = 1422;
pub(super) const ACCOUNT_LOGOUT: usize = 1423;
pub(super) const ACCOUNT_MINE: usize = 1424;
pub(super) const ACCOUNT_CONNECT: usize = 1425;
pub(super) const ACCOUNT_BOOK_EDIT: usize = 1688;
pub(super) const ACCOUNT_BOOK_GROUPS: usize = 1689;
pub(super) const ACCOUNT_TEAM: usize = 1690;
pub(super) const ACCOUNT_DIRECT: usize = 1426;
pub(super) const ACCOUNT_CONFIRM_DIRECT: usize = 1427;
pub(super) const ACCOUNT_PORT_LABEL: usize = 1428;
pub(super) const ACCOUNT_PAIRING_LABEL: usize = 1429;
pub(super) const ACCOUNT_REGISTER: usize = 1430;
pub(super) const ACCOUNT_MAIL_STATUS: usize = 1432;
pub(super) const ACCOUNT_RESET: usize = 1431;
pub(super) const ACCOUNT_FILES: usize = 1433;
pub(super) const ACCOUNT_MAPPING: usize = 1434;
pub(super) const ACCOUNT_NOTES: usize = 1435;
pub(super) const ACCOUNT_WINDOWS_LOGIN: usize = 1436;
pub(super) const ID_OPEN: usize = 1440;
pub(super) const ID_OPEN_REASON: usize = 1441;
pub(super) const ID_TARGET: usize = 1442;
pub(super) const ID_SECRET: usize = 1443;
pub(super) const ID_CONNECT: usize = 1444;
pub(super) const ID_CANCEL: usize = 1445;
pub(super) const TAB_ID_SHARING: usize = 1446;
pub(super) const ID_HOST_NID: usize = 1447;
pub(super) const ID_HOST_CODE: usize = 1448;
pub(super) const ID_HOST_STATUS: usize = 1449;
pub(super) const ID_COPY_NID: usize = 1450;
pub(super) const ID_TOGGLE_CODE: usize = 1451;
pub(super) const ID_COPY_CODE: usize = 1452;
pub(super) const ID_REFRESH: usize = 1453;
pub(super) const ID_PERMISSION: usize = 1454;
pub(super) const ID_VERIFY: usize = 1455;
pub(super) const ID_STYLE: usize = 1456;
pub(super) const ID_ROTATE: usize = 1457;
pub(super) const ID_FIXED_STATUS: usize = 1458;
pub(super) const ID_FIXED: usize = 1459;
pub(super) const ID_SET_FIXED: usize = 1460;
pub(super) const ID_CLEAR_FIXED: usize = 1461;
pub(super) const ID_LOCK_AFTER: usize = 1462;
pub(super) const ID_MANAGE_LISTS: usize = 1663;
pub(super) const ID_POLICY_INFO: usize = 1664;
pub(super) const ID_LIST_MODE: usize = 1665;
pub(super) const ID_ROSTER_GROUP: usize = 1666;
pub(super) const ID_ROSTER: usize = 1667;
pub(super) const ID_LIST_PRINCIPAL: usize = 1668;
pub(super) const ID_LIST_LABEL: usize = 1669;
pub(super) const ID_LIST_ADD: usize = 1670;
pub(super) const ID_LIST_REMOVE: usize = 1671;
pub(super) const ID_VISIT_BLOCK: usize = 1673;
pub(super) const ID_VISIT_REPORT: usize = 1674;
pub(super) const ID_LIST_STATUS: usize = 1675;
pub(super) const ID_LIST_BACK: usize = 1676;
pub(super) const ID_ROSTER_HINT: usize = 1677;
pub(super) const ID_LIST_REFRESH: usize = 1678;

type IdChoices = (usize, &'static str, &'static [(&'static str, &'static str)]);

pub(super) const ID_CHOICES: [IdChoices; 4] = [
    (
        ID_PERMISSION,
        "permission",
        &[("all", "同账号直连，其他人凭验证码"), ("confirm", "其他人验证后仍需本机同意"), ("accountOnly", "仅同账号设备"), ("none", "全部禁止")],
    ),
    (ID_VERIFY, "verify", &[("temp", "仅临时验证码"), ("fixed", "仅固定密码"), ("both", "两者皆可")]),
    (ID_STYLE, "codeStyle", &[("digits6", "6 位数字"), ("alnum6", "6 位字母数字"), ("alnum8", "8 位字母数字")]),
    (ID_ROTATE, "rotate", &[("manual", "手动"), ("afterSession", "每次远控结束后"), ("hourly", "每小时"), ("12h", "每 12 小时"), ("daily", "每日")]),
];

#[derive(Clone, Debug)]
pub(super) enum Action {
    Update,
    Team { owner: Membership, epoch: u64, organization: Option<(Uuid, String)> },
    Machine(Membership),
    WindowsLogin(super::windows_sign_in::Target, Option<super::windows_sign_in::Destination>),
    Telemetry(Membership),
    TeamRegister(Membership, u64),
    Wake(super::site_wake::Target, &'static str),
    IdSetting,
    IdLists { owner: Membership, updated: bool },
    IdReport(Membership),
    Probe(String),
    Enrollment,
    Lookup(String),
    Web,
    LineWeb(Membership),
    LineLogin(Login),
}

impl Action {
    fn is_id(&self) -> bool {
        matches!(self, Self::IdSetting | Self::IdLists { .. } | Self::IdReport(_))
    }
}

type Done = (Action, Result<Value, AccountBridgeError>);

pub(super) struct Ui {
    queue: mpsc::Sender<Done>,
    result: mpsc::Receiver<Done>,
    pub dirty: bool,
    pub revision: Option<(Uuid, u64)>,
    pub sign_in_expiry: Option<i64>,
    pub pin: Option<(String, String)>,
    pub rows: Vec<Uuid>,
    pub device_rows: Vec<Uuid>,
    pub line_rows: Vec<String>,
    pub line_page: usize,
    pub public_mode_options: Vec<super::account_lines::PublicModeOption>,
    pub line_login: Option<Login>,
    pub message: String,
    pub id_message: String,
    pub id_lists: Option<(Membership, super::account_id_ui::Lists)>,
    pub id_rows: Vec<(super::account_id_ui::RosterKey, String)>,
}

impl Default for Ui {
    fn default() -> Self {
        let (queue, result) = mpsc::channel();
        Self {
            queue,
            result,
            dirty: false,
            revision: None,
            sign_in_expiry: None,
            pin: None,
            rows: Vec::new(),
            device_rows: Vec::new(),
            line_rows: Vec::new(),
            line_page: 0,
            public_mode_options: Vec::new(),
            line_login: None,
            message: String::new(),
            id_message: String::new(),
            id_lists: None,
            id_rows: Vec::new(),
        }
    }
}

impl Ui {
    pub fn begin(&mut self, account: Account, operation: &'static str, params: Value, action: Action) {
        if self.dirty {
            return;
        }
        self.dirty = true;
        let id_action = action.is_id();
        if id_action {
            self.id_message = "正在更新设备 ID 设置…".into();
        } else {
            self.message = "正在处理账号请求…".into();
        }
        let queue = self.queue.clone();
        if thread::Builder::new()
            .name("quietdesk-account-command".into())
            .spawn(move || {
                let owner = match &action {
                    Action::IdLists { owner, .. }
                    | Action::IdReport(owner)
                    | Action::Machine(owner)
                    | Action::Telemetry(owner)
                    | Action::TeamRegister(owner, _)
                    | Action::Team { owner, .. } => Some(owner),
                    _ => None,
                };
                let stale_wake = matches!(&action, Action::Wake(target, _) if !target.current(&account));
                let stale_login = matches!(&action, Action::WindowsLogin(target, _) if !target.current(&account));
                let response = if stale_wake || stale_login || owner.is_some() && account.snapshot().and_then(|state| state.membership()).as_ref() != owner {
                    Err(AccountBridgeError { code: "not_logged_in".into(), message: "本机账号会话已更换".into() })
                } else {
                    match action {
                        Action::Team { .. } => team_pages(&account, params),
                        _ => account.request(operation, params),
                    }
                };
                let _ = queue.send((action, response));
                account.wake();
            })
            .is_err()
        {
            let target = if id_action { &mut self.id_message } else { &mut self.message };
            *target = "无法启动账号请求线程".into();
            self.dirty = false;
        }
    }

    pub fn poll(&mut self) -> Option<Done> {
        let reply = self.result.try_recv().ok()?;
        self.dirty = false;
        let target = if reply.0.is_id() { &mut self.id_message } else { &mut self.message };
        *target = reply.1.as_ref().err().map(|error| error.message.clone()).unwrap_or_default();
        Some(reply)
    }
}

fn team_pages(account: &Account, mut params: Value) -> Result<Value, AccountBridgeError> {
    let mut entries = Vec::new();
    let mut revision = None;
    loop {
        let mut page = account.request("account.organization.list", params.clone())?;
        let current_revision = page["organization"]["revision"].as_i64();
        if revision.is_some() && revision != current_revision {
            return Err(AccountBridgeError { code: "conflict".into(), message: "团队目录已更新，请重新选择".into() });
        }
        revision = current_revision;
        let Value::Array(rows) = page["entries"].take() else {
            return Err(AccountBridgeError { code: "internal".into(), message: "团队目录响应无效".into() });
        };
        entries.extend(rows);
        let Some(next) = page["next"].as_str().filter(|next| !next.is_empty()) else {
            return Ok(json!({"entries":entries, "revision":revision}));
        };
        params["after"] = Value::String(next.to_owned());
    }
}

pub(super) fn watch_team(account: &Account, organization: Uuid, epoch: u64, revision: i64) -> impl Fn() -> bool + use<> {
    let next = RefCell::new(Instant::now() + Duration::from_secs(5));
    let pending: RefCell<Option<mpsc::Receiver<bool>>> = RefCell::new(None);
    let account = account.clone();
    let valid = RefCell::new(true);
    move || {
        if !*valid.borrow() {
            return false;
        }
        let mut pending = pending.borrow_mut();
        if let Some(reply) = &*pending {
            match reply.try_recv() {
                Ok(true) => *pending = None,
                Err(mpsc::TryRecvError::Empty) => return true,
                _ => {
                    *valid.borrow_mut() = false;
                    return false;
                }
            }
        }
        let now = Instant::now();
        if now >= *next.borrow() {
            *next.borrow_mut() = now + Duration::from_secs(5);
            let (send, receive) = mpsc::channel();
            let account = account.clone();
            if thread::Builder::new()
                .name("quietdesk-team-scope".into())
                .spawn(move || {
                    let result = account.request(
                        "account.organization.list",
                        json!({
                            "organizationId":organization, "directoryEpoch":epoch, "view":"team-devices"
                        }),
                    );
                    let _ = send.send(result.is_ok_and(|page| page["organization"]["revision"].as_i64() == Some(revision)));
                })
                .is_ok()
            {
                *pending = Some(receive);
            } else {
                *valid.borrow_mut() = false;
                return false;
            }
        }
        true
    }
}
