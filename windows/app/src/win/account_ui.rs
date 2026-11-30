use super::account::Account;
use quietdesk_core::account::{AccountBridge, AccountBridgeError};
use serde_json::Value;
use std::sync::mpsc;
use std::thread;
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
pub(super) const ACCOUNT_DIRECT: usize = 1426;
pub(super) const ACCOUNT_CONFIRM_DIRECT: usize = 1427;
pub(super) const ACCOUNT_PORT_LABEL: usize = 1428;
pub(super) const ACCOUNT_PAIRING_LABEL: usize = 1429;
pub(super) const ACCOUNT_REGISTER: usize = 1430;
pub(super) const ACCOUNT_RESET: usize = 1431;

#[derive(Clone, Debug)]
pub(super) enum Action {
    Update,
    Probe(String),
    Enrollment,
    Lookup(String),
    Web,
}

type Done = (Action, Result<Value, AccountBridgeError>);

pub(super) struct Ui {
    queue: mpsc::Sender<Done>,
    result: mpsc::Receiver<Done>,
    pub dirty: bool,
    pub revision: Option<(Uuid, u64)>,
    pub pin: Option<(String, String)>,
    pub rows: Vec<Uuid>,
    pub device_rows: Vec<Uuid>,
    pub message: String,
}

impl Default for Ui {
    fn default() -> Self {
        let (queue, result) = mpsc::channel();
        Self { queue, result, dirty: false, revision: None, pin: None, rows: Vec::new(), device_rows: Vec::new(), message: String::new() }
    }
}

impl Ui {
    pub fn begin(&mut self, account: Account, operation: &'static str, params: Value, action: Action) {
        if self.dirty {
            return;
        }
        self.dirty = true;
        self.message = "正在处理账号请求…".into();
        let queue = self.queue.clone();
        if thread::Builder::new()
            .name("quietdesk-account-command".into())
            .spawn(move || {
                let response = account.request(operation, params);
                account.wake();
                let _ = queue.send((action, response));
            })
            .is_err()
        {
            self.message = "无法启动账号请求线程".into();
            self.dirty = false;
        }
    }

    pub fn poll(&mut self) -> Option<Done> {
        let reply = self.result.try_recv().ok()?;
        self.dirty = false;
        self.message = reply.1.as_ref().err().map(|error| error.message.clone()).unwrap_or_default();
        Some(reply)
    }
}
