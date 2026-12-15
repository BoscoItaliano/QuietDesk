# Windows 桌面端重建决策

以全新安装为交付基线。目标是让一台 Windows 10 / 11 电脑能同时承担主控和被控，覆盖 x64 和 ARM64。使用现有跨端协议、设备身份、连接记录和 DPAPI 服务。验收关注当前各端的配对、授权、撤销和恢复，不要求旧版 Windows 客户端或旧数据迁移。

登录前连接与登录后保持原连接的方案见 [Windows 原生无人值守设计](windows-native-unattended.md)。这是待验证的独立功能，当前受管版的能力见[受管安装说明](windows-managed-installation.md)。

## 开源项目比较

GitHub 星标用于筛选活跃的开源参考项目。表中是 2026-12-14 调研页面显示的约数，不能代表装机量或延迟实测。

| 项目 | 页面星标 | 许可 | 值得采用的设计与限制 |
| --- | ---: | --- | --- |
| [RustDesk](https://github.com/rustdesk/rustdesk#file-structure) | 135k | AGPL-3.0 | Rust 核心分离连接、平台、输入和采集，桌面与移动端使用 Flutter。采用职责分离，保留本项目原有配对与中继。 |
| [Sunshine](https://github.com/SunshineStream/Sunshine) | 44.8k | GPL-3.0 | 被控侧支持多种硬件编码和软件路径。把编码器可用性当成运行时状态，处理运行中失效。 |
| [Moonlight Qt](https://github.com/moonlight-stream/moonlight-qt) | 20.2k | GPL-3.0 | 独立低延迟播放端。分开解码与呈现。其 Windows 构建依赖 Qt/MSVC，与本项目的交叉构建链不同。 |
| [FreeRDP](https://github.com/FreeRDP/FreeRDP) | 14.2k | Apache-2.0 | 适用于 RDP 互操作。切换协议会要求更改主机、账号授权和中继，无法直接接入 QuietDesk 客户端。 |

本项目继续使用 MIT。仅参考设计，未移植上述项目源码、图标或协议实现。

## 选择及边界

- **Rust、Tokio 和 windows-rs**。复用同一份 [quietdesk-core](../windows/core)，Android JNI 和 Linux 也链接该库。保留 TLS、媒体代次、UDP 验证与 TCP 回退。保留已有协助 SDK、受管服务、安装更新、账号及独立的 Windows 系统适配器。避免引入新的跨语言接口和随包运行时。
- **原生 Windows 工作区与 Direct2D 会话画布**。桌面窗口只有一个界面状态源。授权、账号、设备和设置走本机控件，避免在网页和隐藏窗口之间同步口令、设备索引和焦点。画布独立处理输入释放、缩放和呈现。
- **被控端**。采集线程独占 DXGI、D3D11 和编码器。遵守 [AcquireNextFrame 的错误语义](https://learn.microsoft.com/en-us/windows/win32/api/dxgi1_2/nf-dxgi1_2-idxgioutputduplication-acquirenextframe)，静止桌面超时允许等待，失效或切屏要重新验证目标。系统桌面不可用时停止输入和采集。硬件无输出时按有界策略恢复，不因无画面变化或对端无接收额度误判。
- **主控端**。用有界队列隔离网络和 [Media Foundation](https://learn.microsoft.com/en-us/windows/win32/medfound/h-264-video-decoder)。以会话和媒体代次验证解码回执，首帧在提交后可见，关闭连接后禁止旧线程更新画面。保留 H.264 基线，更高规格须由双端实际探测。
- **交付**。Rust 工具链及依赖锁定，沿用 llvm-mingw、双架构便携 ZIP 和 Inno Setup。保留原应用标识与设置目录。调试预览使用独立应用标识及临时数据目录。

## 代码入口

| 场景 | 入口 | 需要保持的行为 |
| --- | --- | --- |
| 工作区 | [窗口消息](../windows/app/src/win/ui/shell.rs) · [页面](../windows/app/src/win/workspace.rs) · [通知队列](../windows/app/src/native_inbox.rs) | 只有监听成功后才显示正在共享。不能把程序填入地址、端口时触发的同步通知当成用户编辑。 |
| 主控 | [连接](../windows/app/src/win/app/viewer/mod.rs) · [解码](../windows/app/src/win/app/viewer/decoder.rs) · [帧队列](../windows/app/src/playback.rs) · [重连窗口](../windows/app/src/win/canvas/reconnect.rs) | 旧画面可留作断线提示。新流解码首帧后仍需等待提交，过期解码结果不得再发布。 |
| 被控 | [监听与授权](../windows/app/src/win/app/host/mod.rs) · [采集](../windows/app/src/win/pipeline/worker.rs) · [编码](../windows/app/src/win/pipeline/encode.rs) | 切换屏幕前检验目标与编码器。切换失败时只有仍有效的原屏幕才可继续共享。 |
| 并发与恢复 | [运行时](../windows/app/src/session_runtime.rs) · [重连监督](../windows/core/src/reliability.rs) · [测试入口](development.md#windows-x64--arm64) | 进程共用网络线程池。主动结束、撤销授权、关闭自动重连均须尊重用户选择。 |

## 验收

1. 无桌面依赖的测试覆盖队列退役、积压、取消、首帧、硬编进度和认证失败。执行 `scripts/run-windows-interop-checks.sh` 检查 Rust 与 Swift 回环。
2. 两个 Windows 目标均编译桌面和诊断入口。隔离桌面上运行原生布局和媒体测试，核对配对、首次出帧、暂停、重连及取消。验证多种 DPI 下控件布局、键盘焦点与显示器丢失。
3. 校验归档、PE 架构、包内版本与校验和。两个架构都在无既有安装的独立目录验证安装、逐字节核对主程序与许可文件、卸载。虚拟显卡和 ARM 上模拟运行 x64 的结论分别记录。物理显卡、混合 DPI 多屏、真实弱网以及系统安全桌面仍需专项验证。
