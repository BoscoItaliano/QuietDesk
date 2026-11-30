# Caps Lock 转发、输入源与前台焦点

这里描述 macOS 控制端的 Caps Lock 监听与 macOS 宿主的输入源确认。Windows 有自己的键盘映射、IME 与回执路径。手机软键盘提交文本走协商后的 `typeTextV1`，不依赖 Mac 控制端的 HID 监听。平台入口见 [Windows 实施状态](windows-plan.md) 与 [移动端实施状态](mobile-plan.md)。

## 控制端监听

- macOS 控制端启用 Caps Lock 转发后，需要本机辅助功能与输入监控实际有效，且监听已启动、会话允许输入、远端支持输入动作、画布聚焦。HID 只观察 Caps Lock 元素，事件 tap 在满足条件时拦截本地的对应键。
- 松手时判断手势。短于 0.6 秒请求切换中英文输入源，长按 0.6 秒或以上请求切换大写。大写打开后的短按先解除大写。失焦、释放控制或权限失效会使未完成的手势失效。
- 事件 tap 被系统判定超时会先清除按键状态，再检查当前权限并尝试重新启用同一个有效 tap。用户禁用、权限失效或恢复失败走停止和状态提示。重新进入可控制状态或手动重新检测可按既有入口重启监听。系统勾选与监听实际运行状态可分别查看。源码见 [CapsLockMonitor.swift](../Sources/QuietDesk/CapsLockMonitor.swift) 和 [Keyboard.swift](../Sources/QuietDeskCore/Keyboard.swift)。

## 被控 Mac 如何确认

曾有苹果简体拼音显示已被选中、前台文本框仍键入英文的现象。历史 `fd476f4` 等待 TIS 目标 ID，`1344dc8` 追加前台应用输入上下文恢复。

1. 从启用的源选择中文或 ASCII 输入源。调用 TIS 选择后，以约 20 ms 间隔最多观察 25 次，要求两次连续得到目标 ID。
2. 切入中文时，保存选择前的前台应用。若前台属于其他进程，短暂激活 QuietDesk 1×1 透明窗口，等待它实际取得键盘焦点，在约八轮主运行循环等待后恢复原应用。激活与恢复各最多观察 25 轮。原应用已是 QuietDesk 时无需暂时换焦点，切回 ASCII 时也不做这步。
3. 实际看见原应用重新占有前台并关闭临时窗口后，再要求输入源 ID 连续两次匹配。宿主完成这一流程后回输入状态。输入源确认位于可靠控制消息的处理顺序内，随后到的按键等待该操作完成。媒体使用哪种路径不影响这层顺序。

若本地用户切到第三个应用，终止此次刷新并尊重用户选择。恢复失败、焦点被抢占或系统改回输入源时，不回成功。需要重新获得输入位置时释放已记录的输入并要求明确在远端画面点击，鼠标移动不会解除保护。释放控制、断线、暂停、权限变化会取消或失效在途确认，避免旧任务影响新会话。

实现见 [InputSources.swift](../Sources/QuietDesk/InputSources.swift)、[InputSourceContext.swift](../Sources/QuietDesk/InputSourceContext.swift)、[InputInjector 所在文件](../Sources/QuietDesk/Capture.swift) 和 [权限流程](permission-flow.md)。输入源 ID 与前台焦点的确认只覆盖系统可以观测的状态，第三方输入法内部切换和候选词要在真实文本框判断。

## 验证

[Caps Lock 检查](../scripts/run-caps-lock-checks.sh) 与 [输入检查](../scripts/run-input-checks.sh) 使用假输入源、假事件、假前台应用和回环，覆盖监听恢复、切换确认、超时、撤销、第三方应用抢占和随后按键顺序。历史独立 AppKit 预览验证透明窗口取焦、原测试应用恢复和临时窗口关闭。

物理双机需要在真实文本框从 ASCII 短按切入简体拼音，立即键入 `nihao` 检查候选，再检查切回 ASCII、长按大写、跨应用/空间、权限撤销、UDP/TCP 及物理键盘。历史检查与本机预览没有执行这套输入法双机验收。参见 [构建与检查记录](../BUILD-AND-CHECKS.md)。
