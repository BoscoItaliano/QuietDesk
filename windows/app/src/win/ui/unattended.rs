use super::*;
use crate::win::windows_sign_in::{self as login, Approval, LocalProbe};
use std::sync::mpsc::{Receiver, TryRecvError};
use windows::Win32::UI::Shell::ShellExecuteW;

#[derive(Default)]
pub(super) struct Panel {
    probe: Option<Receiver<std::io::Result<LocalProbe>>>,
    pending: Option<(String, Instant)>,
}

impl Main {
    pub(super) fn selected_windows_login(&self) -> Option<login::Target> {
        let state = self.account.get()?.current_snapshot()?;
        if self.directory_member != Some((state.membership()?, state.directory_epoch)) {
            return None;
        }
        login::Target::selected(&state, self.account_selected(ACCOUNT_MINE)?, unix_time())
    }

    pub(super) fn request_windows_login(&mut self) {
        if self.account_ui.dirty || self.workspace.page() != Page::Devices {
            return;
        }
        let Some(account) = self.account.get() else { return };
        let Some(target) = self.selected_windows_login() else {
            return self.alert("请选择已发布有效登录入口的同账号 Windows 设备。");
        };
        let Some(_local) = self.host_activity.begin_account_consent() else {
            return self.alert("请先结束本机被控会话。");
        };
        self.account_ui.begin(account, "account.machines.manage", target.params(), Action::WindowsLogin(target, None));
        self.refresh_account_connect();
    }

    pub(super) fn handle_windows_login(&mut self, account: Account, target: login::Target, approved: Option<login::Destination>, reply: Option<Value>) {
        let selected =
            || self.workspace.page() == Page::Devices && !self.window_is_minimized_or_hidden() && self.account_selected(ACCOUNT_MINE) == Some(target.device);
        if !selected() {
            return;
        }
        let activity = self.host_activity.clone();
        let Some(_local) = activity.begin_account_consent() else {
            return self.alert("请先结束本机被控会话。");
        };
        let stale = "无法确认登录入口。请检查账号、机器绑定和网络，等待最新心跳后重试。";
        let Some(destination) = reply.and_then(|v| target.resolve(&v, unix_time())) else { return self.alert(stale) };
        if self.selected_windows_login().as_ref() != Some(&target) {
            return self.alert(stale);
        }
        if let Some(expect) = approved {
            if !expect.confirms(destination, unix_time()) {
                return self.alert("登录地址已改变或过期，请重新核对。");
            }
            if let Err(message) = crate::win::system_client::windows_login(destination.address) {
                self.alert(message);
            }
            return;
        }
        let prompt = format!(
            "要打开系统远程桌面登录设备 {} 吗？\n\n地址  {}\n\n仅在可信内网或 VPN 中继续。请先核对远程计算机证书，再在系统客户端中输入 Windows 凭据。如果地址或证书不符，请取消。登录可能锁定对方的本机桌面。",
            target.nid.grouped(),
            destination.address
        );
        if !self.confirm_account_action(&prompt) {
            return;
        }
        if !selected() || !target.current(&account) || !login::live(destination.until, unix_time()) {
            return self.alert(stale);
        }
        self.account_ui.begin(account, "account.machines.manage", target.params(), Action::WindowsLogin(target, Some(destination)));
    }

    pub(super) fn refresh_windows_sign_in(&self) {
        self.refresh_share_password();
        let busy = self.sign_in.probe.is_some() || self.sign_in.pending.is_some();
        let status = self.managed_install.then(crate::managed::machine_status).flatten();
        let summary = if self.sign_in.probe.is_some() {
            "正在检查本机远程桌面和网络…"
        } else if self.sign_in.pending.is_some() {
            "管理员请求已发起 · 等待受管服务回执…"
        } else if !self.managed_install {
            "普通版可使用地址直连 · 同账号登录入口需要受管版。"
        } else {
            match status.as_ref() {
                None => "等待受管服务状态 · 首次安装可能需要重启 Windows。",
                Some(status) => login::summary(status, crate::managed::service_running(), unix_time()),
            }
        };
        self.set_text(SIGN_IN_STATUS, summary);
        let _ = unsafe { EnableWindow(self.item(SIGN_IN_CHECK), !busy) };
        if self.managed_install {
            let enabled = status.as_ref().is_some_and(|v| v["windowsSignInEnabled"] == true && login::reservation(v).is_some());
            let _ = unsafe { EnableWindow(self.item(SIGN_IN_REMOVE), !busy && enabled) };
        }
    }

    pub(super) fn windows_sign_in_command(&mut self, id: usize) {
        if self.sign_in.probe.is_some() || self.sign_in.pending.is_some() {
            return;
        }
        if id == SIGN_IN_CHECK {
            let (tx, rx) = std::sync::mpsc::channel();
            if std::thread::Builder::new()
                .name("quietdesk-rdp-status".into())
                .spawn(move || {
                    let _ = tx.send(login::probe());
                })
                .is_err()
            {
                return self.alert("无法启动远程桌面检查。");
            }
            self.sign_in.probe = Some(rx);
            self.refresh_windows_sign_in();
            return;
        }
        let activity = self.host_activity.clone();
        let Some(_local) = activity.begin_account_consent() else { return self.alert("请先结束本机被控会话，再在本机操作。") };
        if DesktopLease::acquire().initial_status().is_err() {
            return self.alert("请在本机 Windows 桌面操作。");
        }
        if id == SIGN_IN_SETTINGS {
            if unsafe { ShellExecuteW(Some(self.window), w!("open"), w!("ms-settings:remotedesktop"), None, None, SW_SHOWNORMAL) }.0 as isize <= 32 {
                self.alert("请在 Windows 设置的「系统 → 远程桌面」中检查。");
            }
            return;
        }
        let message = "停止向同账号设备发布 Windows 登录地址？\n\n已发布的地址最多 90 秒后过期。此操作不会关闭系统远程桌面、退出 Windows 或结束现有连接。若要禁止远程登录，请在 Windows 设置中关闭远程桌面。";
        if id == SIGN_IN_REMOVE
            && self.managed_install
            && let Some(machine) = crate::managed::machine_status().as_ref().and_then(login::reservation)
            && self.confirm_account_action(message)
        {
            self.submit_sign_in(machine, None);
        }
    }

    fn submit_sign_in(&mut self, machine: Uuid, network: Option<(i64, &str)>) {
        let Some(receipt) = crate::managed::windows_sign_in(self.window, machine, network) else {
            return self.alert("未提交更改。请检查管理员确认和受管安装。");
        };
        self.sign_in.pending = Some((receipt, Instant::now()));
        self.refresh_windows_sign_in();
    }

    pub(super) fn poll_windows_sign_in(&mut self) {
        if let Some((id, start)) = &self.sign_in.pending {
            let status = crate::managed::machine_status();
            let done = status.as_ref().is_some_and(|s| s["command"] == *id);
            if !done && start.elapsed() < Duration::from_secs(30) {
                return;
            }
            self.sign_in.pending = None;
            self.refresh_windows_sign_in();
            if self.workspace.page() == Page::Background {
                if !done {
                    self.alert("暂未收到本次请求的回执。请检查受管服务是否运行，稍后查看实际发布状态。");
                } else if status.is_some_and(|s| s["error"].is_object()) {
                    self.alert("受管服务未能应用本次请求。请检查机器绑定、网络和最近一次心跳后重试。");
                }
            }
        }
        let Some(probe) = self.sign_in.probe.as_ref() else { return };
        let result = match probe.try_recv() {
            Err(TryRecvError::Empty) => return,
            other => other.ok().and_then(Result::ok),
        };
        self.sign_in.probe = None;
        self.refresh_windows_sign_in();
        if self.workspace.page() != Page::Background || self.window_is_minimized_or_hidden() {
            return;
        }
        let Some(result) = result else { return self.alert("检查失败。请确认内置辅助程序可用，稍后重试。") };
        if result.state != "ready" {
            return self.alert(probe_message(&result.state));
        }
        let activity = self.host_activity.clone();
        let Some(_local) = activity.begin_account_consent() else { return self.alert("请结束本机被控会话后再检查网络地址。") };
        if DesktopLease::acquire().initial_status().is_err() {
            return self.alert("请在本机 Windows 桌面完成确认。");
        }
        let approved = self.sign_in_approval();
        let Some(target) = approved else {
            let addresses = result.options.iter().map(|net| format!("{}    {}", net.address, net.interface)).collect::<Vec<_>>().join("\n");
            let hint = if self.managed_install {
                "要发布登录入口，请在「设置 → 软件更新 → 受管机器」绑定本机，用所有者账号登录并等待受管服务心跳。仅个人设备支持。"
            } else {
                "要从同账号设备列表发起 Windows 登录，请安装受管版并绑定本机。"
            };
            return self.alert(&format!("系统远程桌面已监听，网络级别身份验证已启用。\n\n{addresses}\n\n在同一内网或 VPN 中使用 RDP 连接上述地址。防火墙、账号权限及开机时的网络可用性仍需验证。请勿向公网开放端口。\n\n{hint}"));
        };
        self.modal_prompt_open.store(true, Ordering::Release);
        let selection = choose(self.window, &target, &result);
        self.modal_prompt_open.store(false, Ordering::Release);
        let Some(net) = selection.and_then(|index| result.options.get(index)) else {
            return;
        };
        if self.sign_in_approval().as_ref() != Some(&target) || DesktopLease::acquire().initial_status().is_err() {
            return self.alert("当前账号、桌面或机器绑定已变化。请重新检查。");
        }
        self.submit_sign_in(target.machine, Some((target.version, &net.binding)));
    }

    fn sign_in_approval(&self) -> Option<Approval> {
        if !self.managed_install || !crate::managed::service_running() {
            return None;
        }
        let status = crate::managed::machine_status()?;
        let state = self.account.get()?.current_snapshot()?;
        login::approval(&status, &state)
    }
}

fn probe_message(code: &str) -> &'static str {
    match code {
        "home" => "Windows 家庭版无法作为系统远程桌面主机。可开启登录后后台启动，恢复已授权的 QuietDesk 共享。",
        "disabled" => "系统远程桌面未开启。请在「系统远程桌面」中启用并保留网络级别身份验证（NLA），再重新检查。仅限可信内网或 VPN。",
        "policy" => "组织策略限制了远程桌面。请联系 Windows 管理员。",
        "nla" => "请在系统远程桌面设置中要求网络级别身份验证（NLA），再重新检查。",
        "network" => "未找到可绑定的内网 IPv4 地址。请确认可信内网或开机可用的 VPN 已连接。",
        "service" | "listener" => "尚未确认 Windows 远程桌面服务正在监听。请检查服务和端口，一个网络接口仅支持一个可用的内网地址。",
        _ => "未能确认远程桌面的实际状态。请检查 Windows 版本、系统设置和权限。",
    }
}

fn choose(parent: HWND, target: &Approval, probe: &LocalProbe) -> Option<usize> {
    let content = wide(&format!(
        "机器 {}（版本 {}）\n\n开机后，受管服务将向账号服务器发送所选网络的内网地址和端口。同账号的其他设备可请求此地址，再由 Windows 验证登录。地址随该网络的 DHCP 更新。\n\n仅限可信内网或开机可用的 VPN。请勿向公网开放端口。停止普通共享不会关闭此入口。Windows 登录可能锁定本机桌面。",
        target.machine, target.version
    ));
    let labels: Vec<_> = probe.options.iter().map(|n| wide(&format!("{}  ·  {}", n.address, n.interface))).collect();
    let options: Vec<_> =
        labels.iter().enumerate().map(|(i, label)| TASKDIALOG_BUTTON { nButtonID: 1000 + i as i32, pszButtonText: PCWSTR(label.as_ptr()) }).collect();
    let confirm = TASKDIALOG_BUTTON { nButtonID: 100, pszButtonText: w!("管理员确认并发布…") };
    let config = TASKDIALOGCONFIG {
        cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
        hwndParent: parent,
        dwFlags: TDF_ALLOW_DIALOG_CANCELLATION | TDF_NO_DEFAULT_RADIO_BUTTON,
        dwCommonButtons: TDCBF_CANCEL_BUTTON,
        pszWindowTitle: w!("QuietDesk · Windows 无人值守"),
        pszMainInstruction: w!("选择本机允许发布的 Windows 登录地址"),
        pszContent: PCWSTR(content.as_ptr()),
        cButtons: 1,
        pButtons: &confirm,
        nDefaultButton: IDCANCEL.0,
        cRadioButtons: options.len() as u32,
        pRadioButtons: options.as_ptr(),
        ..Default::default()
    };
    let (mut button, mut option) = (0, 0);
    unsafe { TaskDialogIndirect(&config, Some(&mut button), Some(&mut option), None) }.ok()?;
    if button != 100 {
        return None;
    }
    usize::try_from(option.checked_sub(1000)?).ok().filter(|i| *i < options.len())
}
