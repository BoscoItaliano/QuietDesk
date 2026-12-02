# RWP-07 机器身份、可见性和撤销

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-04](RWP-04.md)、[RWP-06](RWP-06.md)。

**仓库入口**　`windows/app/src/win/account_host.rs`、`windows/app/src/win/approved_connections.rs`、`account/kernel`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将机器共享作为独立选项；设置页显示管理员、当前会话、有效策略与停止入口。
2. 用系统保护存储保存机器身份；恢复用户桌面时重新检查授权。

## 专项验收

1. 同机两用户不能借用对方信任。
2. 撤销机器后重启仍拒绝；关闭机器共享，旧的用户级配对仍按原流程工作。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
