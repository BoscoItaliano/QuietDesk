use super::account::{Account, Membership};
use super::account_id_ui::pick_option;
use super::util::wide;
use quietdesk_core::account::{AccountBridge, AccountBridgeError};
use serde_json::{Value, json};
use std::sync::mpsc;
use std::time::{Duration, Instant};
use uuid::Uuid;
use windows::Win32::Foundation::{HWND, LPARAM, WPARAM};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::PCWSTR;

type Reply = Result<Value, AccountBridgeError>;

#[derive(Default)]
pub(super) struct Directory {
    owner: Option<(Membership, u64)>,
    pub view: Value,
    pub issue: String,
    scheduled: Option<Instant>,
    receiver: Option<mpsc::Receiver<Reply>>,
    online: bool,
}

impl Directory {
    pub fn reconcile(&mut self, account: &Account, owner: Option<(Membership, u64)>, online: bool) -> bool {
        let changed = self.owner != owner;
        if changed {
            *self = Self { owner, ..Default::default() };
        }
        if self.owner.is_none() {
            return changed;
        }
        let reconnected = online && !self.online;
        self.online = online;
        let mut received = false;
        if let Some(receiver) = &self.receiver {
            match receiver.try_recv() {
                Ok(result) => {
                    self.receiver = None;
                    match result {
                        Ok(view) => {
                            self.issue = view["issue"].as_str().unwrap_or_default().to_owned();
                            received = self.view != view;
                            self.view = view;
                        }
                        Err(error) => {
                            self.issue = error.message;
                            received = true;
                        }
                    }
                }
                Err(mpsc::TryRecvError::Disconnected) => self.receiver = None,
                Err(mpsc::TryRecvError::Empty) => return changed,
            }
        }
        if reconnected || self.scheduled.is_none_or(|time| online && time <= Instant::now()) {
            self.scheduled = Some(Instant::now() + Duration::from_secs(15));
            self.begin(account, if online { "directory.book.sync" } else { "directory.book.read" }, json!({}));
        }
        received || changed
    }

    fn begin(&mut self, account: &Account, op: &'static str, mut params: Value) {
        let (sender, receiver) = mpsc::channel();
        let owner = self.owner.clone();
        let Some((_, epoch)) = owner.as_ref() else { return };
        params["epoch"] = json!(epoch);
        let account = account.clone();
        self.receiver = Some(receiver);
        if std::thread::Builder::new()
            .name("quietdesk-device-directory".into())
            .spawn(move || {
                if account.snapshot().and_then(|state| state.membership().map(|member| (member, state.directory_epoch))) == owner {
                    let reply = account.request(op, params).and_then(|mut view| {
                        if let Some(file) = view["cacheFile"].as_str() {
                            let mut cache = account.read_directory_cache(file)?;
                            for key in ["cursor", "entries", "drafts"] {
                                view[key] = cache[key].take();
                            }
                        }
                        Ok(view)
                    });
                    let _ = sender.send(reply);
                }
                account.wake();
            })
            .is_err()
        {
            self.issue = "无法启动地址簿请求".into();
            self.receiver = None;
        }
    }

    pub fn entry(&self, kind: &str, id: Uuid) -> &Value {
        &self.view["entries"][format!("{kind}:{id}")]
    }

    pub fn value(&self, kind: &str, id: Uuid) -> &Value {
        let entry = self.entry(kind, id);
        if entry["deleted"] == true { &Value::Null } else { &entry["value"] }
    }

    fn draft(&self, kind: &str, id: Uuid) -> &Value {
        &self.view["drafts"][format!("{kind}:{id}")]
    }

    pub fn details(&self, kind: &str, id: Uuid) -> String {
        let value = self.value(kind, id);
        let mut labels = Vec::new();
        if kind == "machine"
            && let Some(alias) = value["alias"].as_str()
        {
            labels.push(alias);
        }
        if let Some(group) = value["groupID"].as_str().and_then(|id| id.parse().ok())
            && let Some(name) = self.value("group", group)["name"].as_str()
        {
            labels.push(name);
        }
        labels.extend(tags(value));
        let draft = self.draft(kind, id);
        if draft["conflict"].is_object() {
            labels.push("待处理冲突");
        } else if draft.is_object() {
            labels.push("待同步");
        }
        labels.join(" · ")
    }

    pub fn available(&self) -> bool {
        self.view["token"].is_string()
    }

    pub fn busy(&self) -> bool {
        self.receiver.is_some()
    }

    pub fn edit(&mut self, parent: HWND, account: &Account, kind: &str, id: Uuid) {
        let Some(token) = self.view["token"].as_str() else { return };
        if self.busy() {
            return;
        }
        let entry = self.entry(kind, id);
        let draft = self.draft(kind, id);
        let base;
        let mut resolve = "";
        let mut value = Value::Null;
        if draft.is_object() {
            let conflict = &draft["conflict"];
            if conflict.is_object() {
                base = conflict;
                let prompt = format!("服务器资料已更新\n服务器：{}\n我的草稿：{}", summary(conflict), summary(&draft["write"]));
                let Some(action) = choose(parent, &prompt, &["使用服务器资料", "覆盖服务器资料", "合并我修改的字段"]) else { return };
                resolve = ["discard", "overwrite", "merge"][action];
            } else {
                base = entry;
                if choose(parent, "草稿等待同步", &["撤销草稿"]).is_none() {
                    return;
                }
                resolve = "discard";
            }
        } else {
            base = entry;
            let current = self.value(kind, id);
            let group = kind == "group";
            if entry["version"].as_i64().unwrap_or_default() > 0 && entry["deleted"] != true {
                let remove = if group { "删除分组" } else { "清除资料" };
                let Some(action) = choose(parent, "地址簿资料", &["编辑资料", remove]) else { return };
                if action == 0 {
                    let Some(fields) = self.fields(parent, group, current) else { return };
                    value = fields;
                }
            } else {
                let Some(fields) = self.fields(parent, group, current) else { return };
                value = fields;
            }
        }
        let params = json!({
            "token":token, "ref":{"kind":kind,"id":id}, "baseVersion":base["version"].as_i64().unwrap_or_default(),
            "base":base["value"], "value":value, "resolve":resolve,
        });
        self.begin(account, "directory.book.edit", params);
        self.scheduled = Some(Instant::now());
    }

    pub fn groups(&mut self, parent: HWND, account: &Account, live: impl Iterator<Item = (Uuid, Option<Uuid>)>) {
        use std::collections::BTreeSet;
        let mut refs = BTreeSet::new();
        for key in ["entries", "drafts"] {
            if let Some(objects) = self.view[key].as_object() {
                refs.extend(objects.keys().cloned());
            }
        }
        for (personal, machine) in live {
            refs.remove(&format!("personal:{personal}"));
            if let Some(machine) = machine {
                refs.remove(&format!("machine:{machine}"));
            }
        }
        let mut choices = vec![("group", Uuid::new_v4())];
        let mut labels = vec!["新建分组".to_owned()];
        for key in &refs {
            let Some((kind, id)) = key.split_once(':').and_then(|(kind, id)| Some((kind, id.parse().ok()?))) else { continue };
            if self.entry(kind, id)["deleted"] == true && !self.draft(kind, id).is_object() {
                continue;
            }
            let value = self.value(kind, id);
            let title = value[if kind == "group" { "name" } else { "alias" }].as_str().map(str::to_owned).unwrap_or_else(|| id.to_string());
            let offline = if kind == "group" { "" } else { " · 不在当前目录" };
            let detail = self.details(kind, id);
            labels.push(if detail.is_empty() { format!("{title}{offline}") } else { format!("{title}{offline} · {detail}") });
            choices.push((kind, id));
        }
        if let Some(index) = choose(parent, "地址簿与分组", &labels.iter().map(String::as_str).collect::<Vec<_>>()) {
            let (kind, id) = choices[index];
            self.edit(parent, account, kind, id);
        }
    }

    fn fields(&self, parent: HWND, group: bool, current: &Value) -> Option<Value> {
        let mut fields = Fields {
            group,
            title: if group { "分组名称" } else { "设备别名" },
            name: current[if group { "name" } else { "alias" }].as_str().unwrap_or_default().to_owned(),
            tags: tags(current).collect::<Vec<_>>().join("\r\n"),
            pinned: current["pinned"] == true,
        };
        run_editor(parent, &mut fields)?;
        if group {
            return Some(json!({"name":fields.name}));
        }
        let group_id = current["groupID"].as_str().unwrap_or_default();
        let groups = self.view["entries"]
            .as_object()
            .into_iter()
            .flat_map(|entries| entries.values())
            .filter(|entry| entry["ref"]["kind"] == "group" && entry["deleted"] != true)
            .filter_map(|entry| Some((entry["ref"]["id"].as_str()?, entry["value"]["name"].as_str()?)))
            .collect::<Vec<_>>();
        let mut labels = vec!["保留当前分组", "未分组"];
        labels.extend(groups.iter().map(|(_, name)| *name));
        let selected = choose(parent, "选择设备分组", &labels)?;
        let group_id = match selected {
            0 => group_id,
            1 => "",
            index => groups[index - 2].0,
        };
        let tags = fields.tags.lines().map(str::trim).filter(|tag| !tag.is_empty()).collect::<Vec<_>>();
        Some(json!({"alias":fields.name,"tags":tags,"pinned":fields.pinned,"groupID":group_id}))
    }
}

pub(super) fn choose(parent: HWND, prompt: &str, labels: &[&str]) -> Option<usize> {
    pick_option(parent, windows::core::w!("QuietDesk"), PCWSTR(wide(prompt).as_ptr()), labels)
}

fn tags(value: &Value) -> impl Iterator<Item = &str> {
    value["tags"].as_array().into_iter().flatten().filter_map(Value::as_str)
}

fn summary(entry: &Value) -> String {
    if entry["delete"] == true || entry["deleted"] == true {
        return "已删除".into();
    }
    let value = &entry["value"];
    let title = value["name"].as_str().or(value["alias"].as_str()).unwrap_or("默认名称");
    format!(
        "{title} · {} · {} · {}",
        value["groupID"].as_str().unwrap_or("未分组"),
        tags(value).collect::<Vec<_>>().join("、"),
        if value["pinned"] == true { "置顶" } else { "未置顶" }
    )
}

struct Fields {
    group: bool,
    title: &'static str,
    name: String,
    tags: String,
    pinned: bool,
}

pub(super) fn prompt(parent: HWND, title: &'static str, initial: &str) -> Option<String> {
    let mut fields = Fields { title, group: true, name: initial.to_owned(), tags: String::new(), pinned: false };
    run_editor(parent, &mut fields)?;
    Some(fields.name)
}

fn run_editor(parent: HWND, fields: &mut Fields) -> Option<()> {
    let instance = unsafe { GetModuleHandleW(None) }.ok()?;
    let result =
        unsafe { DialogBoxParamW(Some(instance.into()), PCWSTR(206usize as _), Some(parent), Some(edit_proc), LPARAM(std::ptr::from_mut(fields) as isize)) };
    (result == IDOK.0 as isize).then_some(())
}

unsafe extern "system" fn edit_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                let fields = &*(lparam.0 as *const Fields);
                let _ = SetWindowTextW(dialog, PCWSTR(wide(fields.title).as_ptr()));
                let _ = SetDlgItemTextW(dialog, 510, PCWSTR(wide(fields.title).as_ptr()));
                let _ = SetDlgItemTextW(dialog, 501, PCWSTR(wide(&fields.name).as_ptr()));
                let _ = SetDlgItemTextW(dialog, 502, PCWSTR(wide(&fields.tags).as_ptr()));
                use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
                SendDlgItemMessageW(dialog, 501, EM_SETLIMITTEXT, WPARAM(128), LPARAM(0));
                SendDlgItemMessageW(dialog, 502, EM_SETLIMITTEXT, WPARAM(2080), LPARAM(0));
                SendDlgItemMessageW(dialog, 503, BM_SETCHECK, WPARAM(usize::from(fields.pinned)), LPARAM(0));
                if fields.group {
                    for id in [511, 502, 503] {
                        if let Ok(item) = GetDlgItem(Some(dialog), id) {
                            let _ = ShowWindow(item, SW_HIDE);
                        }
                    }
                }
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let fields = &mut *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut Fields);
                let text = |id| {
                    let mut buffer = [0; 2081];
                    let len = GetDlgItemTextW(dialog, id, &mut buffer) as usize;
                    String::from_utf16_lossy(&buffer[..len]).trim().to_owned()
                };
                fields.name = text(501);
                fields.tags = text(502);
                fields.pinned = SendDlgItemMessageW(dialog, 503, BM_GETCHECK, WPARAM(0), LPARAM(0)).0 == 1;
                let _ = EndDialog(dialog, IDOK.0 as isize);
                1
            }
            WM_CLOSE | WM_COMMAND if message == WM_CLOSE || wparam.0 as u16 == IDCANCEL.0 as u16 => {
                let _ = EndDialog(dialog, IDCANCEL.0 as isize);
                1
            }
            _ => 0,
        }
    }
}
