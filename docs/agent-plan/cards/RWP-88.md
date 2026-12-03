# RWP-88 品牌化协助与嵌入式 SDK

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-27](RWP-27.md)、[RWP-53](RWP-53.md)。

**仓库入口**　`account/kernel/bridge`、`ios/QuietDeskMobile`、`android/app`、`.github/workflows/release.yml`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 配置品牌、部署地址、支持链接和受限功能档，签名清单固定组织标识；SDK 先做最小授权/状态/断开接口、版本契约及宿主示例。

## 专项验收

1. 两组织构建互不串配置；未经签名修改被拒，示例宿主可观察撤销并即时退场，支持旧 SDK。
2. 品牌包仍展示真实协助方与结束入口。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Deployment and host integration

See [signed assistance instances and macOS host SDK](../assist-brand-sdk.md) for the package inputs, v1 contract, example and rollback.

## Windows 便携求助端

解压整个 ZIP，从 `QuietDeskAssist.exe` 打开协助面板。带签名品牌的包固定组织和 HTTPS 服务器。服务端返回的组织和技术员分别显示在只读字段中，长名称可滚动查看。用户可在开始前主动打开签名的支持链接。只看配置仅提供观看选择，现场可拒绝或结束。普通包保留手填服务器和旧服务入口。Windows 便携面板和 macOS 求助程序都可集成到宿主应用。

产品基线为 `76fe3e6b`。打包脚本和 Windows 面板共用验证器。签名、有效期、组织或 HTTPS 地址校验失败时不会替换上一次成功的归档。运行中，品牌包在本机批准后收到无法确认组织归属的答复时结束邀请。恢复发行可重新分发仍有效、已批准的整套程序和清单。回收一项正在运行的协助可通过服务端撤销该邀请。[部署与回退](../assist-brand-sdk.md)

最终 x64 包已在隔离 Wine 中从普通界面验证旧服务、两组织隔离、支持链接和现场同意。批准回执缺少组织标识时，服务端轨迹为领取、批准请求、关闭，没有后续交接。实际账号服务另验了已领取租约在技术员离组后被撤销。隔离 TLS 中继将合成视频传到 Swift 观看端并解码。Windows 原包的真机桌面、物理输入及正式 Authenticode 仍待验。[验证包与复验索引](../../../outputs/agent-roadmap/base-76fe3e6b/README.md) · [Windows 普通入口](../../../outputs/agent-roadmap/base-76fe3e6b/evidence/windows-wine/验收记录.md)

最终提交在共享 Rust 会话逻辑中另跑了四个合成场景。观看端均收到 H.264 首个关键帧，只看会话全程零输入。控制模式在现场批准后记录一次按下，主动停止和续租失败均释放一次。续租失败约 3 秒后结束。此处使用合成捕获与内存传输。[合成媒体复验](../../../outputs/agent-roadmap/base-76fe3e6b/evidence/synthetic-final/README.md)

## Windows 宿主 SDK v1

Rust 宿主从已验证的便携包指定 `QuietDeskAssist.exe` 的绝对路径。每个 SDK 对象只拥有自己启动的面板。用户在宿主界面点协助时调用 `present()`，用 `status()` 读取有限的状态，用 `end()` 结束该实例。邀请码、技术员身份、共享同意及键鼠授权由原生面板处理。普通包和品牌包仍可直接启动。

产品提交 `15ad6e35` 处理了跨查询的迟到回复和关窗期间的确认。状态查询超过四秒返回 `Unknown`，随后可继续查询。结束请求会立即发送，最多等待八秒。`Ended` 表示本机共享已停止，服务端撤销可能稍后完成。宿主异常退出会关闭该实例的管道，面板收到 EOF 后走本地停止流程。品牌在空闲等待时到期也会报告 `Expired`。[Rust 接入与示例](../windows-assist-host-sdk.md)

最终 x64 示例与便携包在隔离 Wine 中验证了双实例、旧版拒绝、本机批准和拒绝、宿主退出、清单到期。实际 GUI 暂停时查询在 4.011 秒返回 `Unknown`，同一面板恢复后仍能创建邀请。ARM64 编译与静态验包、原生 Windows 现场验证分别记录。[宿主示例与验证包](../../../outputs/agent-roadmap/base-15ad6e35/README.md) · [最终界面实测](../../../outputs/agent-roadmap/base-15ad6e35/evidence/windows-hosted/验收记录.md)
