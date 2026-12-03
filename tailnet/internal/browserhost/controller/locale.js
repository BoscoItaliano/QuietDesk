const controllerMessages = {
    title: ["QuietDesk browser control", "QuietDesk 网页控制"],
    open_viewer: ["Open the view-only page", "打开仅观看页面"],
    viewer_title: ["QuietDesk viewing", "QuietDesk 仅观看"],
    viewer_help: ["Use the remote arrows to move and OK to select. Open the private invitation link or paste it below. Compare the entire fingerprint with the Mac.", "用遥控器方向键移动焦点，按确认键选择。打开私密邀请链接，或在下面粘贴邀请。请与 Mac 核对完整指纹。"],
    viewer_verified: ["I compared the entire fingerprint with the Mac.", "我已与 Mac 核对完整指纹。"],
    viewer_end: ["Stop viewing", "停止观看"],
    viewer_web_unavailable: ["Open this page in a browser with secure WebRTC support to watch the Mac.", "请使用支持安全 WebRTC 的浏览器打开此页面观看 Mac。"],
    invite_help: ["Scan the QR displayed on the Mac with your device’s camera and open it on this trusted controller, or paste the host’s private invitation below and compare the fingerprint.", "用设备相机扫描 Mac 上的二维码，并在此受信任的网页控制器打开。也可以在下方粘贴主机的私密邀请并核对指纹。"],
    invite: ["Invitation from the host", "主机邀请"],
    account_ticket: ["Account ticket from the browser directory", "浏览器接入目录签发的账号票据"],
    target: ["Target device", "目标设备"],
    fingerprint: ["Host fingerprint", "主机指纹"],
    verified: ["I scanned the QR on the Mac or compared this fingerprint with the Mac’s display.", "我已扫描 Mac 上的二维码，或已与 Mac 屏幕核对指纹。"],
    remember: ["Save this verified host on this controller.", "在此网页控制器保存已验证的主机。"],
    saved_hosts: ["Saved hosts", "已保存的主机"],
    host_identity: ["Host identity", "主机身份"],
    forget_host: ["Forget selected host", "移除所选主机"],
    turn: ["TURN allocation", "TURN 中继设置"],
    turn_url: ["TURN URL", "TURN 地址"],
    username: ["Username", "用户名"],
    password: ["Password", "密码"],
    connect: ["Connect", "连接"],
    end_session: ["End session", "结束会话"],
    waiting_invite: ["Waiting for a host invitation.", "等待主机邀请。"],
    session: ["Remote session", "远程会话"],
    play_sound: ["Play shared sound", "播放共享声音"],
    request_control: ["Request keyboard and mouse", "请求键盘和鼠标控制"],
    view_only: ["Switch to viewing only", "切换为仅查看"],
    shared_display: ["Shared display", "共享显示器"],
    switch_display: ["Switch display", "切换显示器"],
    zoom: ["Screen zoom", "屏幕缩放"],
    fit_width: ["Fit width", "适应宽度"],
    input_help: ["Focus the shared screen to send keyboard and mouse input. Escape and Tab leave the screen and release held inputs. F5, F11 and Command or Ctrl with L, N, R, T or W stay local. The browser or system may reserve other shortcuts.", "将焦点移到共享屏幕以发送键盘和鼠标输入。按 Escape 或 Tab 可离开屏幕并释放按住的键和按钮。F5、F11，以及 Command 或 Ctrl 与 L、N、R、T 或 W 的组合键保留在本机。浏览器或系统也可能保留其他快捷键。"],
    enter_fullscreen: ["Enter full screen", "进入全屏"],
    screen: ["Shared Mac screen", "Mac 共享屏幕"],
    chat: ["Chat", "聊天"],
    message: ["Message", "消息"],
    send_message: ["Send message", "发送消息"],
    clipboard: ["Clipboard text", "剪贴板文本"],
    text_to_send: ["Text to send", "待发送的文本"],
    read_clipboard: ["Read clipboard into draft", "读取剪贴板到草稿"],
    send_text: ["Send text", "发送文本"],
    received_text: ["Received text", "收到的文本"],
    copy_text: ["Copy received text", "复制收到的文本"],
    clipboard_manual: ["You can also paste or copy text manually in these fields.", "也可以在这些文本框中手动粘贴或复制。"],
    file_transfer: ["File transfer", "文件传输"],
    choose_file: ["Choose a file to send", "选择要发送的文件"],
    send_file: ["Send selected file", "发送所选文件"],
    save_file: ["Choose where to save", "选择保存位置"],
    cancel_transfer: ["Cancel transfer", "取消传输"],
    language: ["Language", "语言"],
    system_language: ["Browser language", "跟随浏览器"],
    trust_unavailable: ["This browser does not allow persistent host trust.", "此浏览器无法保存受信任的主机。"],
    invite_large: ["Invitation is too large.", "邀请过长。"],
    invite_invalid: ["Invitation is invalid, expired, or belongs to another controller origin.", "邀请无效、已过期或属于另一个网页控制器来源。"],
    host_saved: ["Saved host. Pair with a fresh invitation.", "主机已保存。请使用新的邀请配对。"],
    host_changed: ["Host identity changed. Compare the new fingerprint with the Mac before pairing.", "主机身份已变更。请先与 Mac 核对新指纹。"],
    verify_host: ["Verify the Mac’s fingerprint before pairing.", "请先核对 Mac 指纹，再配对。"],
    ice_ended: ["ICE gathering ended.", "ICE 网络路径收集已结束。"],
    session_ended: ["Session ended.", "会话已结束。"],
    unsupported_video: ["This browser does not offer H.264 for WebRTC. Use a browser with H.264 support.", "此浏览器的 WebRTC 不支持 H.264，请使用支持 H.264 的浏览器。"],
    pairing: ["Pairing…", "正在配对…"],
    session_expired: ["Session expired.", "会话已过期。"],
    view_not_approved: ["The connection ended before the host approved viewing.", "主机批准查看前，连接已结束。"],
    host_ended: ["Host ended the session.", "主机结束了会话。"],
    control_approved: ["Keyboard and mouse approved.", "已获准控制键盘和鼠标。"],
    click_approved: ["One click approved on the shared screen.", "已获准在共享屏幕上点击一次。"],
    viewing: ["Viewing.", "正在仅查看。"],
    waiting_view_approval: ["Paired. Waiting for host viewing approval.", "已配对。正在等待主机批准查看。"],
    webrtc_ended: ["WebRTC connection ended.", "WebRTC 连接已结束。"],
    signal_large: ["Signaling response too large.", "信令响应过大。"],
    identity_mismatch: ["Host identity or session binding did not match.", "主机身份或会话绑定不匹配。"],
    signature_invalid: ["Host identity signature is invalid.", "主机身份签名无效。"],
    verified_saved: ["Verified host saved.", "已保存验证过的主机。"],
    verified_unsaved: ["The host was verified for this session. Saving was unavailable.", "本次会话已验证主机，但无法保存。"],
    account_unavailable: ["Account signal unavailable or revoked.", "账号信令不可用或已撤销。"],
    trust_removed: ["Host trust removed.", "已移除主机信任。"],
    video_ready: ["H.264 ready", "H.264 已就绪"],
    video_failed: ["No decoded frame. Check browser H.264 support and the host connection.", "未解码出画面。请检查浏览器的 H.264 支持和主机连接。"],
    video_waiting: ["Waiting for a decoded H.264 frame", "等待 H.264 解码画面"],
    approval_waiting: ["Waiting for host approval", "等待主机批准"],
    audio_ready: ["ready to play", "可播放"],
    audio_playing: ["playing", "正在播放"],
    audio_waiting: ["waiting for host approval", "等待主机批准"],
    audio_unavailable: ["unavailable", "不可用"],
    input_ended: ["The input connection ended.", "输入连接已结束。"],
    clipboard_large: ["Clipboard text exceeds 4 KB. Paste a shorter selection manually.", "剪贴板文本超过 4 KB，请手动粘贴较短的内容。"],
    clipboard_review: ["Review the draft and select Send text to share it.", "请检查草稿，选择「发送文本」后才会共享。"],
    clipboard_read_denied: ["Clipboard access was denied. Paste text into the draft manually.", "无法读取剪贴板。请手动将文本粘贴到草稿。"],
    clipboard_copy_denied: ["Clipboard access was denied. Select and copy the received text manually.", "无法写入剪贴板。请选中收到的文本并手动复制。"],
    file_invalid: ["Choose a file with a valid name, up to 1 GiB.", "请选择文件名有效且大小不超过 1 GiB 的文件。"],
    file_save_denied: ["File save canceled or denied.", "文件保存已取消或被拒绝。"],
    file_canceled: ["Transfer canceled.", "传输已取消。"],
    file_remote_canceled: ["The Mac canceled the transfer.", "Mac 取消了传输。"],
    file_interrupted: ["Transfer interrupted.", "传输已中断。"],
    file_failed: ["Could not complete the file transfer.", "无法完成文件传输。"],
    control_pending: ["Waiting for host keyboard and mouse approval.", "等待主机批准键盘和鼠标控制。"],
    control_releasing: ["Switching to viewing only…", "正在切换为仅查看…"],
    mute_sound: ["Mute shared sound", "将共享声音静音"],
    sound_denied: ["The browser did not allow sound playback.", "浏览器未允许播放声音。"],
    fullscreen_denied: ["The browser did not allow full screen.", "浏览器未允许进入全屏。"],
    exit_fullscreen: ["Exit full screen", "退出全屏"],
    chat_mac: ["Mac: ", "Mac："],
    chat_you: ["You: ", "你："],
    signal_rejected: ["Account signal rejected ({0}).", "账号信令被拒绝（{0}）。"],
    offer_rejected: ["Host rejected the offer ({0}).", "主机拒绝了连接请求（{0}）。"],
    media_status: ["Video · {0} | Audio · {1}", "视频 · {0} | 音频 · {1}"],
    file_wait: ["Waiting for the Mac to accept {0}", "等待 Mac 接收 {0}"],
    file_choose_save: ["Choose where to save {0}", "选择 {0} 的保存位置"],
    file_receive: ["Receiving {0}", "正在接收 {0}"],
    file_offer: ["The Mac offers {0} ({1} bytes).", "Mac 请求发送 {0}（{1} 字节）。"],
    file_sending: ["Sending {0} · {1} bytes", "正在发送 {0} · {1} 字节"],
    file_receiving: ["Receiving {0} · {1} bytes", "正在接收 {0} · {1} 字节"],
    file_saving: ["Saving {0}", "正在保存 {0}"],
    file_saved: ["Saved {0}", "已保存 {0}"],
    file_remote_saved: ["The Mac saved {0}", "Mac 已保存 {0}"],
    connection_failed: ["Could not connect. Check the invitation and the host connection.", "无法连接。请检查邀请及主机网络连接。"],
};

class ControllerError extends Error {}

const languageSelect = document.getElementById("language");
const controllerLanguages = ["system", "en", "zh-CN"];
try {
    const saved = localStorage.getItem("quietdesk-controller-language");
    if (controllerLanguages.includes(saved)) languageSelect.value = saved;
} catch {}

function controllerLanguage() {
    if (languageSelect.value !== "system") return languageSelect.value;
    for (const locale of navigator.languages) {
        const base = locale.toLowerCase().split("-")[0];
        if (base === "zh") return "zh-CN";
        if (base === "en") return "en";
    }
    return "en";
}

function t(key, ...args) {
    const messages = controllerMessages[key];
    return messages[controllerLanguage() === "zh-CN" ? 1 : 0]
        .replace(/\{(\d+)\}/g, (_, i) => args[i]);
}

function localizeController() {
    document.documentElement.lang = controllerLanguage();
    document.title = t("title");
    for (const node of document.querySelectorAll("[data-text]")) node.textContent = t(node.dataset.text);
    for (const node of document.querySelectorAll("[data-label]")) node.setAttribute("aria-label", t(node.dataset.label));
}
languageSelect.addEventListener("change", () => {
    try { localStorage.setItem("quietdesk-controller-language", languageSelect.value); } catch {}
    localizeController();
});
localizeController();
