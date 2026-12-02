# RWP-38 授权的交互式终端

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)。

**仓库入口**　`Sources/QuietDeskCore/PortMapping.swift`、`windows/core/src/port_mapping.rs`、`Sources/QuietDesk/SessionToolsView.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 提供连接设备所有者明确启用的用户级终端入口；优先对接已配置的系统终端服务与系统身份验证。
2. 终端单独授权、现场可见、可关闭；绑定目标、会话与超时，控制台只记起止。

## 专项验收

1. 普通文件/观看凭据请求被拒；撤销、关窗、网络中断能释放会话；UTF-8、窗口尺寸和返回码正确，诊断包无终端内容。
2. 系统服务无命令执行接口。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
