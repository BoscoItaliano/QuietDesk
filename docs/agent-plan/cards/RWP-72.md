# RWP-72 限定应用/窗口的远程协助

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-28](RWP-28.md)。

**仓库入口**　`Sources/QuietDesk/Capture.swift`、`windows/app/src/win/capture.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 系统选择器绑定指定窗口；验证子窗口、弹窗、遮挡、最小化、跨屏及焦点切换。
2. 先交付窗口观看，能证明输入限制在目标窗口后再开放控制；支持已批准应用快捷启动。

## 专项验收

1. 将聊天软件覆盖一半桌面，主控只见允许内容；关闭窗口即停止，绝不自动扩为全桌面，点击其他应用被拒。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Mac 受助者的已登记 App 快捷入口

macOS 15.2 或更新版本的受助者可在临时协助面板点「登记本机 App…」，选择本机磁盘上能显示普通窗口的签名 App。面板只保留一个登记，可更换、移除，或通过退出求助程序清除。记录包括实际路径、bundle ID 及所有可执行架构的签名标识。若文件移动或签名变化，需要重新登记。

核对技术员后，点击「打开已登记的 App 并选窗…」。程序通过 Launch Services 打开所登记的安装位置，再由现场用户在系统选择器确认该进程的一个窗口。选错应用、取消、窗口或进程失效，都会结束该次操作。两种品牌包均沿用单窗口仅观看。macOS 14.2–15.1 保留手动选窗，主屏幕共享仍使用自己的现场批准。用户可继续使用已在本机打开的 App。

`5ffb9c09` 新增入口，`90c50568` 完善 Universal 签名校验并保留主线程响应，`ca6bd627` 将窗口所有者、技术员与迟到的选择回调绑定到原邀请。已验证同名同 ID 的不同安装、已运行的登记 App、Rosetta 下实际运行的 x86_64 切片、非原生切片变化、旧邀请结束后开始新邀请，以及来源丢失后不再批准。原生 WindowServer 专项只查询合成窗口的明确窗口 ID 和 PID。完全遮挡时窗口仍有效，关闭后保留窗口对象的三轮测试中，首次观察到不可用为 269–276 毫秒。此数值是查询结果变化的时间。[签名、邀请与回环](../../../outputs/agent-roadmap/base-ca6bd627/evidence/final-assist-regression.log) · [窗口存活实测](../../../outputs/agent-roadmap/rwp-72/macos-shortcut/window-server-lifetime.md) · [Rosetta 运行记录](../../../outputs/agent-roadmap/base-ca6bd627/evidence/rosetta.log)

普通、Alpha 仅观看、Beta 支持单独请求键鼠三种面板与合成回环共 12 项通过。三包均验证了两个架构、签名、版本、归档及品牌配置。系统选择器真实选取、实际捕获、旧系统和 Intel 实机仍待现场验收。可从面板移除登记，或使用先前 `15ad6e35` 的求助包恢复旧入口。无需迁移服务端或设备数据。[最终验证包](../../../outputs/agent-roadmap/base-ca6bd627/README.md) · [三种面板验收](../../../outputs/agent-roadmap/base-ca6bd627/evidence/panel-retest/复验记录.md)

## Windows 便携求助端的已登记应用

`ffd5da75` 加入普通及品牌求助端的登记、替换、打开和移除入口。`264f4bcd` 在启动前复核文件身份及 SHA-256，选窗时复核启动实例和窗口归属。重复窗口标题显示位置，位置也无法区分时可移动窗口再刷新。现场须单独确认窗口。选窗取消、窗口失效和邀请结束会终止该操作。

Windows x64 和 ARM64 均通过 Release 配置的严格 Clippy 检查。x64 Wine 专项在审批参数整理前通过 13 项，涉及文件身份、窗口区分和 SDK 生命周期。新提交的两架构最终包、普通及两种品牌最终包的原生界面、WGC 真实像素与窗口退出仍待复验。[本次交接](../roadmap-review-handoff.md)
