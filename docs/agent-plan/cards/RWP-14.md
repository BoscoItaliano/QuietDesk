# RWP-14 macOS 重启后可达性与登录态交接

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-04](RWP-04.md)、[RWP-13](RWP-13.md)。

[Managed Mac lifecycle, setup and acceptance matrix](../managed-mac-lifecycle.md)

**仓库入口**　`Sources/QuietDesk/LaunchSettings.swift`、`Sources/QuietDesk/PermissionGuide.swift`、`build-app.sh`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先在隔离 Mac 对普通锁屏、已注销、重启后登录前、FileVault 预启动作独立验证。
2. 采用受支持的服务管理与本地管理员登记，区分在线心跳、可看和可控，用户会话恢复时重新读取 TCC 实际状态。

## 专项验收

1. Intel 和 Apple 芯片分别测升级、撤销授权、首次解锁和换用户。
2. 无法采集的状态展示“等待现场解锁/批准”；权限恢复后无重复共享和凭据泄露。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
