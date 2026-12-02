# RWP-12 Windows 主控工具与线路入口补差

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-01](RWP-01.md)。

**仓库入口**　`windows/app/src/win/relay_dialog.rs`、`windows/app/src/win/account_synced_relay.rs`、`windows/core/src/port_mapping.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐一走通手动/账号中继、局域网发现、WoL、模拟键入、锁屏与电源菜单；复用已工作的同步中继、文件和目标审批，补缺失入口。

## 专项验收

1. 同一目标用两种身份各连一次。
2. 无能力时按钮解释原因，电源取消无动作；错误证书被拒，端口映射仍按具体目标审批。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
