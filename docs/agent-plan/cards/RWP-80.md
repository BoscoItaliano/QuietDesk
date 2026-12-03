# RWP-80 RDP、VNC、SSH 与远程应用入口

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-39](RWP-39.md)。

**仓库入口**　`Sources/QuietDeskCore/PortMapping.swift`、`windows/core/src/port_mapping.rs`、`windows/app/src/win/workspace.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按协议分别连接用户已有服务，验证服务器身份并隔离凭据与会话选项。
2. 先由系统客户端交接做原型，再交付内嵌主控；RemoteApp 按支持的服务器和授权单列。

[系统客户端实现与验收说明](../rwp80-system-client-handoff.md)

## 专项验收

1. 三种测试主机逐项连通、拒绝未知身份，关闭释放监听；RemoteApp 能单窗启动/恢复。
2. 发起连接不会在目标机上开启新系统服务。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
