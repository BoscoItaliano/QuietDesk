use super::util::wide;
use quietdesk_core::session_chat::SessionChatEvent;
use quietdesk_core::session_permissions::{SessionPermission, SessionPermissionSnapshot};
use quietdesk_core::session_recording::RecordingStatus;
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
    pub recording: bool,
    pub annotation: bool,
    pub pen: bool,
    pub touch: bool,
    pub talk_to_host: bool,
    pub talk_to_viewer: bool,
    pub recording_status: Option<RecordingStatus>,
    /// Host side only: the pairing-code file channel is open for this session.
    pub direct_files: bool,
    /// Host side only: the viewer these tools act on, as the worker named it.
    pub owner: Option<uuid::Uuid>,
    awaiting_finalize: bool,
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
            SessionToolEvent::Permissions { snapshot, chat, summary, recording, annotation, pen, touch, talk_to_host, talk_to_viewer } => {
                self.snapshot = Some(snapshot);
                self.chat = chat;
                self.summary = summary;
                self.recording = recording;
                self.annotation = annotation;
                self.pen = pen;
                self.touch = touch;
                self.talk_to_host = talk_to_host;
                self.talk_to_viewer = talk_to_viewer;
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
            SessionToolEvent::ChatSent(_) => None,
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
            SessionToolEvent::SummaryTimedOut => Some("系统摘要请求超时".into()),
            SessionToolEvent::Summary(result) => match result {
                Ok(summary) => {
                    let notice = summary_text(&summary);
                    self.facts = Some(summary);
                    Some(notice)
                }
                Err(SessionSummaryFailure::Denied) => Some("被控端未批准系统摘要".into()),
                Err(SessionSummaryFailure::Unavailable) => Some("被控端无法读取系统摘要".into()),
            },
            SessionToolEvent::Recording(status) => {
                let notice = match &status {
                    RecordingStatus::Requested { remote_audio, .. } => {
                        Some(if *remote_audio { "对方请求录制画面和远端声音" } else { "对方请求录制画面" }.into())
                    }
                    RecordingStatus::Waiting => Some("等待被控端批准录制".into()),
                    RecordingStatus::Denied => Some("被控端未批准录制".into()),
                    RecordingStatus::Approved => Some("录制已获批准".into()),
                    RecordingStatus::Writing { remote_audio } => Some(if *remote_audio { "正在录制画面和远端声音" } else { "正在录制画面" }.into()),
                    RecordingStatus::Stopped => Some("录制已停止".into()),
                    RecordingStatus::Saved { files, remote_audio } => {
                        Some(format!("已保存 {} 段{}录制", files.len(), if *remote_audio { "音画" } else { "画面" }))
                    }
                    RecordingStatus::Failed { files, error } => {
                        Some(if files.is_empty() { error.clone() } else { format!("{error} · 已保存 {} 段", files.len()) })
                    }
                };
                self.awaiting_finalize = match &status {
                    RecordingStatus::Approved | RecordingStatus::Writing { .. } => true,
                    RecordingStatus::Saved { .. } | RecordingStatus::Failed { .. } => false,
                    _ => self.awaiting_finalize,
                };
                self.recording_status = Some(status);
                notice
            }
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
        if self.direct_files {
            lines.push("已向持配对码的设备开放文件传输（仅限本机接收文件目录，本次会话结束即收回）".into());
        }
        if let Some(status) = &self.recording_status {
            match status {
                RecordingStatus::Requested { remote_audio, .. } => {
                    lines.push(if *remote_audio { "对方请求录制画面和远端声音" } else { "对方请求录制画面" }.into())
                }
                RecordingStatus::Saved { files, .. } | RecordingStatus::Failed { files, .. } => {
                    lines.extend(files.iter().map(|path| path.display().to_string()));
                    if let RecordingStatus::Failed { error, .. } = status {
                        lines.push(error.clone());
                    }
                }
                _ => {}
            }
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
    use windows::Win32::Foundation::HANDLE;
    use windows::Win32::System::LibraryLoader::{GetModuleHandleW, GetProcAddress};
    use windows::Win32::System::SystemInformation::*;
    use windows::Win32::System::Threading::{ALL_PROCESSOR_GROUPS, GetActiveProcessorCount, GetCurrentProcess};
    use windows::core::{BOOL, s};

    let mut memory = MEMORYSTATUSEX { dwLength: std::mem::size_of::<MEMORYSTATUSEX>() as u32, ..Default::default() };
    let memory_mib =
        unsafe { GlobalMemoryStatusEx(&mut memory) }.ok().and_then(|()| u32::try_from(memory.ullTotalPhys / (1024 * 1024)).ok()).filter(|mib| *mib > 0);
    let architecture = unsafe {
        type NativeMachine = unsafe extern "system" fn(HANDLE, *mut IMAGE_FILE_MACHINE, *mut IMAGE_FILE_MACHINE) -> BOOL;
        GetModuleHandleW(w!("kernel32.dll")).ok().and_then(|library| GetProcAddress(library, s!("IsWow64Process2"))).and_then(|query| {
            let query: NativeMachine = std::mem::transmute(query);
            let mut process = IMAGE_FILE_MACHINE_UNKNOWN;
            let mut native = IMAGE_FILE_MACHINE_UNKNOWN;
            query(GetCurrentProcess(), &mut process, &mut native).as_bool().then_some(native)
        })
    }
    .and_then(|native| match native {
        IMAGE_FILE_MACHINE_AMD64 => Some("x86-64".into()),
        IMAGE_FILE_MACHINE_ARM64 => Some("ARM64".into()),
        IMAGE_FILE_MACHINE_I386 => Some("x86".into()),
        _ => None,
    });
    let count = unsafe { GetActiveProcessorCount(ALL_PROCESSOR_GROUPS) };
    let logical_processors = (count > 0).then_some(count);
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
    pub fn recording_indicator(&self, viewer: bool) -> Option<&'static str> {
        match self.recording_status.as_ref()? {
            RecordingStatus::Requested { .. } => Some("录制申请待确认"),
            RecordingStatus::Waiting => Some("等待录制同意"),
            RecordingStatus::Approved if viewer => Some("录制已批准，等待首帧"),
            RecordingStatus::Approved => Some("已批准对方录制"),
            RecordingStatus::Writing { .. } => Some("正在录制"),
            RecordingStatus::Stopped if viewer && self.awaiting_finalize => Some("正在完成录制"),
            _ => None,
        }
    }

    pub fn viewer_command(&self, parent: HWND, audio_playing: bool) -> Option<quietdesk_core::session_tools::SessionToolCommand> {
        use quietdesk_core::session_tools::SessionToolCommand as Command;
        let mut choices = Vec::new();
        self.chat_choices(&mut choices);
        if self.summary && self.allowed(SessionPermission::SYSTEM_SUMMARY) {
            choices.push(("请求系统摘要", Choice::Summary));
        }
        match self.recording_status.as_ref() {
            Some(RecordingStatus::Waiting) => choices.push(("取消录制申请", Choice::StopRecording)),
            Some(RecordingStatus::Approved | RecordingStatus::Writing { .. }) => choices.push(("停止录制", Choice::StopRecording)),
            _ if !self.awaiting_finalize && self.recording && self.allowed(SessionPermission::RECORDING) => {
                choices.push(("录制画面…", Choice::StartRecording(false)));
                if audio_playing {
                    choices.push(("录制画面和远端声音…", Choice::StartRecording(true)));
                }
            }
            _ => {}
        }
        match self.pick(parent, &choices)? {
            Choice::ChatConsent(allow) => Some(Command::ChatConsent(allow)),
            Choice::ChatText => compose(parent).map(Command::ChatText),
            Choice::Summary => Some(Command::Summary),
            Choice::StopRecording => Some(Command::StopRecording),
            Choice::StartRecording(remote_audio) => {
                let path = super::util::save_destination(parent, w!("选择录制文件位置"), w!("QuietDesk-Recording.mp4"), w!("mp4"));
                match path {
                    Ok(path) => Some(Command::StartRecording { path, remote_audio }),
                    Err(error) if error.code().0 as u32 == 0x8007_04c7 => None,
                    Err(_) => {
                        unsafe { MessageBoxW(Some(parent), w!("无法打开系统文件选择器。"), w!("QuietDesk · 录制"), MB_OK | MB_ICONWARNING) };
                        None
                    }
                }
            }
            _ => None,
        }
    }

    /// Whether the host may open (`true`) or close the pairing-code file channel; nothing to offer without a viewer to open it for.
    fn direct_files_choice(&self) -> Option<bool> {
        if self.direct_files { Some(false) } else { self.owner.map(|_| true) }
    }

    pub fn host_command(&self, parent: HWND) -> Option<HostChoice> {
        use quietdesk_core::session_tools::HostToolCommand as Command;
        let mut choices = Vec::new();
        self.chat_choices(&mut choices);
        if let Some(allow) = self.direct_files_choice() {
            choices.push((if allow { "允许持配对码的设备在本次会话传输文件" } else { "收回文件传输权限" }, Choice::AllowDirectFiles(allow)));
        }
        if self.annotation {
            let allowed = self.allowed(SessionPermission::ANNOTATE);
            choices.push((if allowed { "收回画面标注权限" } else { "允许观看者标注画面" }, Choice::AllowAnnotation(!allowed)));
        }
        if self.allowed(SessionPermission::INPUT) {
            if self.pen {
                let allowed = self.allowed(SessionPermission::PEN);
                choices.push((if allowed { "收回压感笔权限" } else { "允许压感笔输入" }, Choice::AllowPen(!allowed)));
            }
            if self.touch {
                let allowed = self.allowed(SessionPermission::TOUCH);
                choices.push((if allowed { "收回多点触控权限" } else { "允许多点触控输入" }, Choice::AllowTouch(!allowed)));
            }
        }
        if self.talk_to_host {
            let allowed = self.allowed(SessionPermission::TALK_TO_HOST);
            choices.push((if allowed { "停止接收对方语音" } else { "允许对方按住 F8 说话" }, Choice::AllowTalkToHost(!allowed)));
        }
        if self.talk_to_viewer {
            let allowed = self.allowed(SessionPermission::TALK_TO_VIEWER);
            choices.push((if allowed { "关闭本机通话麦克风" } else { "允许本机按住 F8 说话" }, Choice::AllowTalkToViewer(!allowed)));
        }
        let summary_allowed = self.allowed(SessionPermission::SYSTEM_SUMMARY);
        if self.summary {
            let text = if summary_allowed { "收回系统摘要权限" } else { "允许对方请求系统摘要" };
            choices.push((text, Choice::Summary));
        }
        if self.allowed(SessionPermission::VIEW) {
            let allowed = self.allowed(SessionPermission::SCREENSHOT);
            choices.push((if allowed { "收回截图权限" } else { "允许对方在本次会话保存截图" }, Choice::AllowScreenshot(!allowed)));
        }
        if self.recording {
            let allowed = self.allowed(SessionPermission::RECORDING);
            let label = if allowed { "收回录制权限" } else { "允许对方申请录制" };
            choices.push((label, Choice::AllowRecording(!allowed)));
            match self.recording_status.as_ref() {
                Some(RecordingStatus::Requested { ticket, .. }) => {
                    choices.insert(0, ("同意本次录制", Choice::DecideRecording(*ticket, true)));
                    choices.insert(1, ("拒绝本次录制", Choice::DecideRecording(*ticket, false)));
                }
                Some(RecordingStatus::Approved) => choices.push(("停止对方录制", Choice::StopRecording)),
                _ => {}
            }
        }
        let command = match self.pick(parent, &choices)? {
            Choice::AllowDirectFiles(allow) => return Some(HostChoice::DirectFiles(allow)),
            Choice::ChatConsent(allow) => Some(Command::ChatConsent(allow)),
            Choice::ChatText => compose(parent).map(Command::ChatText),
            Choice::Summary => Some(Command::AllowSummary(!summary_allowed)),
            Choice::AllowAnnotation(allow) => Some(Command::AllowAnnotation(allow)),
            Choice::AllowPen(allow) => Some(Command::AllowPen(allow)),
            Choice::AllowTouch(allow) => Some(Command::AllowTouch(allow)),
            Choice::AllowTalkToHost(allow) => Some(Command::AllowTalkToHost(allow)),
            Choice::AllowTalkToViewer(allow) => Some(Command::AllowTalkToViewer(allow)),
            Choice::AllowRecording(allow) => Some(Command::AllowRecording(allow)),
            Choice::AllowScreenshot(allow) => Some(Command::AllowScreenshot(allow)),
            Choice::DecideRecording(ticket, allow) => Some(Command::DecideRecording(ticket, allow)),
            Choice::StopRecording => Some(Command::StopRecording),
            _ => None,
        };
        command.map(HostChoice::Tool)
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
        let mut detail = self.details();
        if choices.iter().any(|(_, choice)| matches!(choice, Choice::StartRecording(_))) {
            detail.push_str("\n\n录制需被控端同意。只保存选中的声音，录音不使用本机麦克风，独立光标不写入文件。");
        }
        if labels.is_empty() {
            let text = if detail.is_empty() { "当前连接未协商会话工具。".into() } else { detail };
            unsafe { MessageBoxW(Some(parent), PCWSTR(wide(&text).as_ptr()), w!("QuietDesk · 会话工具"), MB_OK | MB_ICONINFORMATION) };
            return None;
        }
        choose(parent, &detail, &labels).map(|index| choices[index].1)
    }
}

/// What the person sharing this PC picked in the session tools.
pub enum HostChoice {
    Tool(quietdesk_core::session_tools::HostToolCommand),
    /// Open or close the pairing-code file channel for this session.
    DirectFiles(bool),
}

#[derive(Clone, Copy)]
enum Choice {
    AllowDirectFiles(bool),
    ChatConsent(bool),
    ChatText,
    Summary,
    StartRecording(bool),
    StopRecording,
    AllowRecording(bool),
    AllowScreenshot(bool),
    AllowAnnotation(bool),
    AllowPen(bool),
    AllowTouch(bool),
    AllowTalkToHost(bool),
    AllowTalkToViewer(bool),
    DecideRecording(quietdesk_core::recording_consent::RecordingTicket, bool),
}

#[cfg(test)]
mod tests {
    use super::ToolView;

    #[test]
    fn file_transfer_is_offered_only_with_a_viewer_to_open_it_for() {
        let mut view = ToolView::default();
        assert_eq!(view.direct_files_choice(), None);
        view.owner = Some(uuid::Uuid::new_v4());
        assert_eq!(view.direct_files_choice(), Some(true));
        view.direct_files = true;
        assert_eq!(view.direct_files_choice(), Some(false));
        // A grant that is still open can always be closed.
        view.owner = None;
        assert_eq!(view.direct_files_choice(), Some(false));
    }
}
