use super::account::{Account, Membership, Snapshot};
use super::util::wide;
use quietdesk_core::account::SessionId;
use quietdesk_core::messages::device_display_name;
use serde::Deserialize;
use serde_json::{Value, json};
use std::sync::mpsc;
use windows::Win32::Foundation::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::{EM_SETLIMITTEXT, EM_SETREADONLY};
use windows::Win32::UI::Input::KeyboardAndMouse::EnableWindow;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::PCWSTR;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Scope {
    pub(super) member: Membership,
    epoch: u64,
    helper_generation: u64,
}

impl Scope {
    pub(super) fn from(state: &Snapshot) -> Option<Self> {
        state.server.features.session_notes.then_some(())?;
        Some(Self { member: state.membership()?, epoch: state.directory_epoch, helper_generation: state.helper_generation })
    }

    pub(super) fn current(&self, account: &Account) -> bool {
        account.current_snapshot().and_then(|state| Self::from(&state)).as_ref() == Some(self)
    }

    fn params(&self, action: &str, session: Option<&SessionId>, body: &str) -> Value {
        let mut params = serde_json::to_value(&self.member).expect("serializable membership");
        params["directoryEpoch"] = json!(self.epoch);
        params["request"] = json!({"action": action, "session": session.map_or("", SessionId::as_str), "body": body});
        params
    }

    pub(super) fn allow(&self, account: &Account, session: &SessionId) -> Result<(), String> {
        account.request_session_notes(self.helper_generation, self.params("allow", Some(session), "")).map(|_| ()).map_err(|error| error.message)
    }
}

#[derive(Clone, Debug)]
pub struct Offer {
    pub(super) label: String,
    pub(super) scope: Scope,
    pub(super) approve: tokio::sync::mpsc::Sender<()>,
    pub(super) input_suspended: std::sync::Arc<std::sync::Mutex<bool>>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Note {
    session: SessionId,
    device_name: String,
    device_nid: u32,
    direction: Direction,
    state: State,
    #[serde(default)]
    body: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "lowercase")]
enum Direction {
    Incoming,
    Outgoing,
}

#[derive(Deserialize)]
#[serde(rename_all = "lowercase")]
enum State {
    Allowed,
    Pending,
    Delivered,
}

impl Note {
    fn label(&self) -> String {
        let direction = match self.direction {
            Direction::Incoming => "来自",
            Direction::Outgoing => "发往",
        };
        let state = match (&self.direction, &self.state) {
            (Direction::Outgoing, State::Allowed) => "可写留言",
            (Direction::Incoming, State::Allowed) => "已授权",
            (Direction::Outgoing, State::Pending) => "等待对方打开",
            (Direction::Incoming, State::Pending) => "待打开",
            (_, State::Delivered) => "已打开",
        };
        format!("{direction} {} · {} · {state}", device_display_name(&self.device_name), self.device_nid)
    }

    fn primary(&self) -> Option<&'static str> {
        match (&self.direction, &self.state) {
            (Direction::Outgoing, State::Allowed) => Some("send"),
            (Direction::Incoming, State::Pending) => Some("open"),
            _ => None,
        }
    }

    fn remove(&self) -> &'static str {
        match self.state {
            State::Delivered => "delete",
            _ => "cancel",
        }
    }

    fn visible_body(&self) -> &str {
        match (&self.direction, &self.state) {
            (Direction::Incoming, State::Pending | State::Allowed) => "",
            _ => &self.body,
        }
    }
}

#[derive(Deserialize)]
struct Response {
    #[serde(default)]
    notes: Vec<Note>,
}

struct Mailbox {
    account: Account,
    scope: Scope,
    notes: Vec<Note>,
    selected: Option<usize>,
    pending: Option<(Operation, mpsc::Receiver<Result<Response, String>>)>,
}

enum Operation {
    List,
    Open,
    Send(String),
    Remove,
}

const ROWS: i32 = 551;
const BODY: i32 = 552;
const STATUS: i32 = 553;
const PRIMARY: i32 = 554;
const REMOVE: i32 = 555;
const REFRESH: i32 = 556;

pub(super) fn show(parent: HWND, account: Account) {
    let Some(scope) = account.current_snapshot().and_then(|state| Scope::from(&state)) else { return };
    let Ok(instance) = (unsafe { GetModuleHandleW(None) }) else { return };
    let mut mailbox = Mailbox { account, scope, notes: Vec::new(), selected: None, pending: None };
    unsafe {
        DialogBoxParamW(Some(instance.into()), PCWSTR(209usize as _), Some(parent), Some(dialog_proc), LPARAM(std::ptr::from_mut(&mut mailbox) as isize));
    }
}

impl Mailbox {
    fn request(&mut self, dialog: HWND, action: &'static str, body: &str) {
        if self.pending.is_some() || !self.scope.current(&self.account) {
            return;
        }
        let session = self.selected.map(|index| self.notes[index].session.clone());
        let params = self.scope.params(action, session.as_ref().filter(|_| action != "list"), body);
        let operation = match action {
            "list" => Operation::List,
            "open" => Operation::Open,
            "send" => Operation::Send(body.to_owned()),
            _ => Operation::Remove,
        };
        let (tx, rx) = mpsc::channel();
        let account = self.account.clone();
        let generation = self.scope.helper_generation;
        let work = std::thread::Builder::new().name("quietdesk-session-notes".into()).spawn(move || {
            let reply = account
                .request_session_notes(generation, params)
                .map_err(|error| error.message)
                .and_then(|reply| serde_json::from_value(reply).map_err(|_| "无法读取会后留言。".into()));
            let _ = tx.send(reply);
        });
        if work.is_ok() {
            self.pending = Some((operation, rx));
            text(dialog, STATUS, "正在处理…");
            self.controls(dialog);
        } else {
            text(dialog, STATUS, "无法启动留言请求。");
        }
    }

    fn controls(&self, dialog: HWND) {
        let note = self.selected.map(|index| &self.notes[index]);
        let primary = note.and_then(Note::primary);
        text(dialog, PRIMARY, if primary == Some("open") { "打开留言" } else { "投递至此设备" });
        text(dialog, REMOVE, if note.is_some_and(|note| note.remove() == "delete") { "删除双方记录" } else { "撤回留言或授权" });
        let idle = self.pending.is_none();
        unsafe {
            for (id, enabled) in [(ROWS, idle), (REFRESH, idle), (PRIMARY, idle && primary.is_some()), (REMOVE, idle && note.is_some())] {
                if let Ok(item) = GetDlgItem(Some(dialog), id) {
                    let _ = EnableWindow(item, enabled);
                }
            }
            SendDlgItemMessageW(dialog, BODY, EM_SETREADONLY, WPARAM((!idle || primary != Some("send")) as usize), LPARAM(0));
        }
    }

    fn select(&mut self, dialog: HWND, index: Option<usize>) {
        self.selected = index;
        let body = index.map_or("", |index| self.notes[index].visible_body());
        text(dialog, BODY, &body.replace("\r\n", "\n").replace('\n', "\r\n"));
        self.controls(dialog);
    }

    fn poll(&mut self, dialog: HWND) {
        let Some((_, pending)) = &self.pending else { return };
        let result = match pending.try_recv() {
            Ok(result) => result,
            Err(mpsc::TryRecvError::Empty) => return,
            Err(mpsc::TryRecvError::Disconnected) => Err("留言请求中断，请刷新。".into()),
        };
        let Some((operation, _)) = self.pending.take() else { return };
        match result {
            Ok(reply) => {
                let previous = self.selected.map(|index| self.notes[index].session.clone());
                match operation {
                    Operation::List => self.notes = reply.notes,
                    Operation::Open => {
                        if let Some(opened) = reply.notes.into_iter().next()
                            && let Some(index) = self.selected
                            && self.notes[index].session == opened.session
                        {
                            self.notes[index] = opened;
                        }
                    }
                    Operation::Send(body) => {
                        if let Some(index) = self.selected {
                            self.notes[index].state = State::Pending;
                            self.notes[index].body = body;
                        }
                    }
                    Operation::Remove => {
                        if let Some(index) = self.selected {
                            self.notes.remove(index);
                        }
                    }
                }
                unsafe { SendDlgItemMessageW(dialog, ROWS, LB_RESETCONTENT, WPARAM(0), LPARAM(0)) };
                for note in &self.notes {
                    let label = wide(&note.label());
                    unsafe { SendDlgItemMessageW(dialog, ROWS, LB_ADDSTRING, WPARAM(0), LPARAM(label.as_ptr() as isize)) };
                }
                let index = previous.and_then(|session| self.notes.iter().position(|note| note.session == session));
                if let Some(index) = index {
                    unsafe { SendDlgItemMessageW(dialog, ROWS, LB_SETCURSEL, WPARAM(index), LPARAM(0)) };
                }
                self.select(dialog, index);
                text(dialog, STATUS, if self.notes.is_empty() { "暂无会后留言。" } else { "" });
            }
            Err(error) => {
                text(dialog, STATUS, &error);
                self.controls(dialog);
            }
        }
    }
}

fn text(dialog: HWND, id: i32, value: &str) {
    let _ = unsafe { SetDlgItemTextW(dialog, id, PCWSTR(wide(value).as_ptr())) };
}

unsafe extern "system" fn dialog_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        if message == WM_INITDIALOG {
            SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
            let mailbox = &mut *(lparam.0 as *mut Mailbox);
            SendDlgItemMessageW(dialog, BODY, EM_SETLIMITTEXT, WPARAM(2048), LPARAM(0));
            SetTimer(Some(dialog), 1, 200, None);
            mailbox.request(dialog, "list", "");
            mailbox.controls(dialog);
            return 1;
        }
        let Some(mailbox) = (GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut Mailbox).as_mut() else { return 0 };
        let id = (wparam.0 as u16) as i32;
        if message == WM_CLOSE || message == WM_COMMAND && id == IDCANCEL.0 {
            let _ = EndDialog(dialog, IDCANCEL.0 as isize);
            return 1;
        }
        if matches!(message, WM_TIMER | WM_COMMAND) && !mailbox.scope.current(&mailbox.account) {
            let _ = EndDialog(dialog, IDCANCEL.0 as isize);
            return 1;
        }
        match message {
            WM_TIMER => mailbox.poll(dialog),
            WM_COMMAND if mailbox.pending.is_none() => match id {
                REFRESH => mailbox.request(dialog, "list", ""),
                ROWS if (wparam.0 >> 16) as u32 == LBN_SELCHANGE => {
                    let index = SendDlgItemMessageW(dialog, ROWS, LB_GETCURSEL, WPARAM(0), LPARAM(0)).0 as usize;
                    mailbox.select(dialog, (index < mailbox.notes.len()).then_some(index));
                }
                PRIMARY | REMOVE => {
                    let Some(note) = mailbox.selected.map(|index| &mailbox.notes[index]) else { return 0 };
                    if id == REMOVE {
                        mailbox.request(dialog, note.remove(), "");
                    } else if let Some(action) = note.primary() {
                        let mut buffer = [0; 2049];
                        let len = if action == "send" { GetDlgItemTextW(dialog, BODY, &mut buffer) as usize } else { 0 };
                        let body = String::from_utf16_lossy(&buffer[..len]).replace("\r\n", "\n");
                        let body = body.trim();
                        if action == "send" && (body.is_empty() || body.len() > 2048) {
                            text(dialog, STATUS, "请输入留言，最多 2048 字节。");
                        } else {
                            mailbox.request(dialog, action, body);
                        }
                    }
                }
                _ => return 0,
            },
            _ => return 0,
        }
        1
    }
}

#[cfg(test)]
mod tests {
    use super::super::account::{Phase, Profile};
    use super::*;
    use uuid::Uuid;

    #[test]
    fn mailbox_dialog_has_native_controls() {
        unsafe extern "system" fn inspect(dialog: HWND, message: u32, _: WPARAM, _: LPARAM) -> isize {
            if message != WM_INITDIALOG {
                return 0;
            }
            let found = [ROWS, BODY, STATUS, PRIMARY, REMOVE, REFRESH].into_iter().all(|id| unsafe { GetDlgItem(Some(dialog), id).is_ok() });
            let mut title = [0u16; 32];
            let mut close = [0u16; 16];
            let title_len = unsafe { GetWindowTextW(dialog, &mut title) } as usize;
            let close_len = unsafe { GetDlgItemTextW(dialog, IDCANCEL.0, &mut close) } as usize;
            let labels_match = title[..title_len].iter().copied().eq("会后留言".encode_utf16()) && close[..close_len].iter().copied().eq("关闭".encode_utf16());
            let _ = unsafe { EndDialog(dialog, isize::from(found && labels_match)) };
            1
        }

        let module = unsafe { GetModuleHandleW(None) }.unwrap();
        let result = unsafe { DialogBoxParamW(Some(module.into()), PCWSTR(209usize as _), None, Some(inspect), LPARAM(0)) };
        assert_eq!(result, 1);
    }

    #[test]
    fn notes_bind_to_login_and_helper_and_require_open_for_incoming_body() {
        let mut snapshot = Snapshot::default();
        snapshot.phase = Phase::LoggedIn;
        snapshot.server.url = "https://fixture.invalid".into();
        snapshot.account = Some(Profile { id: Uuid::from_u128(1), username: "fixture".into(), name: "Fixture".into() });
        snapshot.device.uuid = Uuid::from_u128(2);
        snapshot.directory_epoch = 42;
        snapshot.helper_generation = 7;
        assert!(Scope::from(&snapshot).is_none());
        snapshot.server.features.session_notes = true;
        let scope = Scope::from(&snapshot).unwrap();
        snapshot.directory_epoch += 1;
        assert_ne!(Scope::from(&snapshot), Some(scope.clone()));
        snapshot.directory_epoch -= 1;
        snapshot.helper_generation += 1;
        assert_ne!(Scope::from(&snapshot), Some(scope.clone()));

        let mut note: Note = serde_json::from_value(json!({
            "session":"s_AAAAAAAAAAAAAAAAAAAAAA", "deviceName":"Fixture", "deviceNid":123456789,
            "direction":"incoming", "state":"pending", "body":"synthetic bytes"
        }))
        .unwrap();
        assert_eq!(note.primary(), Some("open"));
        assert_eq!(note.visible_body(), "");
        let params = scope.params("open", Some(&note.session), "");
        assert_eq!(params["account"], Uuid::from_u128(1).to_string());
        assert_eq!(params["device"], Uuid::from_u128(2).to_string());
        assert_eq!(params["server"], "https://fixture.invalid");
        assert_eq!(params["directoryEpoch"], 42);
        assert_eq!(params["request"]["session"], note.session.as_str());

        note.state = State::Delivered;
        assert_eq!(note.primary(), None);
        assert_eq!(note.visible_body(), "synthetic bytes");
        assert_eq!(note.remove(), "delete");
    }
}
