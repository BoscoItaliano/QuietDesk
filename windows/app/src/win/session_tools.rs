use super::util::wide;
use quietdesk_core::session_chat::SessionChatEvent;
use quietdesk_core::session_permissions::{SessionPermission, SessionPermissionSnapshot};
use quietdesk_core::session_system_summary::{SessionSummaryFailure, SessionSummaryOutcome, SessionSystemSummary};
use quietdesk_core::session_tools::SessionToolEvent;
use windows::Win32::Foundation::{HINSTANCE, HWND, LPARAM, WPARAM};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::UI::Controls::EM_SETLIMITTEXT;
use windows::Win32::UI::WindowsAndMessaging::*;
use windows::core::{PCWSTR, w};

#[derive(Clone, Default)]
pub(super) struct ToolView {
    pub snapshot: Option<SessionPermissionSnapshot>,
    pub chat: bool,
    pub summary: bool,
    pub local_chat: bool,
    pub peer_chat: bool,
    last_text: Option<String>,
    facts: Option<SessionSystemSummary>,
}

impl ToolView {
    pub fn allowed(&self, permission: SessionPermission) -> bool {
        self.snapshot.is_some_and(|snapshot| snapshot.permissions().contains(permission))
    }

    pub fn apply(&mut self, event: SessionToolEvent) -> Option<String> {
        match event {
            SessionToolEvent::Permissions { snapshot, chat, summary } => {
                self.snapshot = Some(snapshot);
                self.chat = chat;
                self.summary = summary;
                if !self.allowed(SessionPermission::CHAT) {
                    self.local_chat = false;
                    self.peer_chat = false;
                    self.last_text = None;
                }
                if !self.allowed(SessionPermission::SYSTEM_SUMMARY) {
                    self.facts = None;
                }
                None
            }
            SessionToolEvent::LocalChatConsent(allowed) => {
                self.local_chat = allowed;
                if !allowed {
                    self.last_text = None;
                }
                None
            }
            SessionToolEvent::Chat(SessionChatEvent::PeerConsent(allowed)) => {
                self.peer_chat = allowed;
                Some(if allowed { "对端已开启聊天" } else { "对端已关闭聊天" }.into())
            }
            SessionToolEvent::Chat(SessionChatEvent::Text(text)) => {
                self.last_text = Some(text);
                Some("收到聊天消息 · 打开会话工具查看".into())
            }
            SessionToolEvent::Summary(result) => match result {
                Ok(summary) => {
                    let notice = summary_text(&summary);
                    self.facts = Some(summary);
                    Some(notice)
                }
                Err(SessionSummaryFailure::Denied) => Some("被控端未批准系统摘要".into()),
                Err(SessionSummaryFailure::Unavailable) => Some("被控端无法读取系统摘要".into()),
            },
            SessionToolEvent::Status(status) => Some(status),
            SessionToolEvent::Closed => {
                *self = Self::default();
                None
            }
        }
    }

    pub fn details(&self) -> String {
        let mut lines = Vec::new();
        if let Some(snapshot) = self.snapshot {
            let grants = snapshot.permissions();
            let active = [
                (SessionPermission::VIEW, "观看"),
                (SessionPermission::INPUT, "键鼠"),
                (SessionPermission::CLIPBOARD_TO_HOST, "发送剪贴板"),
                (SessionPermission::CLIPBOARD_TO_VIEWER, "接收剪贴板"),
                (SessionPermission::FILES_TO_HOST, "发送文件"),
                (SessionPermission::FILES_TO_VIEWER, "接收文件"),
                (SessionPermission::POWER, "电源操作"),
            ];
            let granted = active.into_iter().filter_map(|(required, label)| grants.contains(required).then_some(label)).collect::<Vec<_>>();
            lines.push(format!("已开放权限　{}", granted.join("、")));
        }
        if let Some(text) = &self.last_text {
            lines.push(format!("最新消息\n{}", text.replace('\0', "�")));
        }
        if let Some(facts) = &self.facts {
            lines.push(summary_text(facts));
        }
        lines.join("\n\n")
    }
}

fn summary_text(summary: &SessionSystemSummary) -> String {
    [
        summary.os_version.clone(),
        summary.architecture.clone(),
        summary.hardware_model.clone(),
        summary.logical_processors.map(|count| format!("{count} 个逻辑处理器")),
        summary.memory_mib.map(|mib| format!("{mib} MiB 内存")),
    ]
    .into_iter()
    .flatten()
    .collect::<Vec<_>>()
    .join(" · ")
}

pub(super) fn system_summary() -> SessionSummaryOutcome {
    use windows::Win32::System::SystemInformation::*;
    let mut info = SYSTEM_INFO::default();
    let mut memory = MEMORYSTATUSEX { dwLength: std::mem::size_of::<MEMORYSTATUSEX>() as u32, ..Default::default() };
    unsafe { GetNativeSystemInfo(&mut info) };
    let memory_mib =
        unsafe { GlobalMemoryStatusEx(&mut memory) }.ok().and_then(|()| u32::try_from(memory.ullTotalPhys / (1024 * 1024)).ok()).filter(|mib| *mib > 0);
    let architecture = match unsafe { info.Anonymous.Anonymous.wProcessorArchitecture } {
        PROCESSOR_ARCHITECTURE_AMD64 => Some("x86-64".into()),
        PROCESSOR_ARCHITECTURE_ARM64 => Some("ARM64".into()),
        PROCESSOR_ARCHITECTURE_INTEL => Some("x86".into()),
        _ => None,
    };
    let logical_processors = (info.dwNumberOfProcessors > 0).then_some(info.dwNumberOfProcessors);
    if architecture.is_none() && logical_processors.is_none() && memory_mib.is_none() {
        return Err(SessionSummaryFailure::Unavailable);
    }
    Ok(SessionSystemSummary { architecture, logical_processors, memory_mib, ..Default::default() })
}

pub(super) fn choose(parent: HWND, details: &str, labels: &[&str]) -> Option<usize> {
    let details = wide(details);
    super::account_id_ui::pick_option(parent, w!("QuietDesk · 会话工具"), PCWSTR(details.as_ptr()), labels)
}

pub(super) fn compose(parent: HWND) -> Option<String> {
    let mut text = String::new();
    let instance = unsafe { GetModuleHandleW(None) }.ok()?;
    let result = unsafe {
        DialogBoxParamW(Some(HINSTANCE(instance.0)), PCWSTR(205usize as _), Some(parent), Some(compose_proc), LPARAM((&mut text as *mut String) as isize))
    };
    (result == IDOK.0 as isize).then_some(text)
}

unsafe extern "system" fn compose_proc(dialog: HWND, message: u32, wparam: WPARAM, lparam: LPARAM) -> isize {
    unsafe {
        match message {
            WM_INITDIALOG => {
                SetWindowLongPtrW(dialog, GWLP_USERDATA, lparam.0);
                SendDlgItemMessageW(dialog, 501, EM_SETLIMITTEXT, WPARAM(1024), LPARAM(0));
                1
            }
            WM_COMMAND if wparam.0 as u16 == IDOK.0 as u16 => {
                let mut buffer = [0u16; 1025];
                let len = GetDlgItemTextW(dialog, 501, &mut buffer) as usize;
                *(GetWindowLongPtrW(dialog, GWLP_USERDATA) as *mut String) = String::from_utf16_lossy(&buffer[..len]);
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

impl ToolView {
    pub fn viewer_command(&self, parent: HWND) -> Option<quietdesk_core::session_tools::SessionToolCommand> {
        use quietdesk_core::session_tools::SessionToolCommand as Command;
        let mut choices = Vec::new();
        self.chat_choices(&mut choices);
        if self.summary && self.allowed(SessionPermission::SYSTEM_SUMMARY) {
            choices.push(("请求系统摘要", Choice::Summary));
        }
        match self.pick(parent, &choices)? {
            Choice::ChatConsent(allow) => Some(Command::ChatConsent(allow)),
            Choice::ChatText => compose(parent).map(Command::ChatText),
            Choice::Summary => Some(Command::Summary),
        }
    }

    pub fn host_command(&self, parent: HWND) -> Option<quietdesk_core::session_tools::HostToolCommand> {
        use quietdesk_core::session_tools::HostToolCommand as Command;
        let mut choices = Vec::new();
        self.chat_choices(&mut choices);
        let summary_allowed = self.allowed(SessionPermission::SYSTEM_SUMMARY);
        if self.summary {
            let text = if summary_allowed { "收回系统摘要权限" } else { "允许对方请求系统摘要" };
            choices.push((text, Choice::Summary));
        }
        match self.pick(parent, &choices)? {
            Choice::ChatConsent(allow) => Some(Command::ChatConsent(allow)),
            Choice::ChatText => compose(parent).map(Command::ChatText),
            Choice::Summary => Some(Command::AllowSummary(!summary_allowed)),
        }
    }

    fn chat_choices(&self, choices: &mut Vec<(&str, Choice)>) {
        if self.chat && self.allowed(SessionPermission::CHAT) {
            let text = if self.local_chat { "关闭聊天" } else { "开启聊天" };
            choices.push((text, Choice::ChatConsent(!self.local_chat)));
            if self.local_chat && self.peer_chat {
                choices.push(("发送聊天消息…", Choice::ChatText));
            }
        }
    }

    fn pick(&self, parent: HWND, choices: &[(&str, Choice)]) -> Option<Choice> {
        let labels = choices.iter().map(|(label, _)| *label).collect::<Vec<_>>();
        let detail = self.details();
        if labels.is_empty() {
            let text = if detail.is_empty() { "当前连接未协商会话工具。".into() } else { detail };
            unsafe { MessageBoxW(Some(parent), PCWSTR(wide(&text).as_ptr()), w!("QuietDesk · 会话工具"), MB_OK | MB_ICONINFORMATION) };
            return None;
        }
        choose(parent, &detail, &labels).map(|index| choices[index].1)
    }
}

#[derive(Clone, Copy)]
enum Choice {
    ChatConsent(bool),
    ChatText,
    Summary,
}
