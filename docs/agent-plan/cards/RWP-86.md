# RWP-86 终端备份、按文件恢复与安全产品集成

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-51](RWP-51.md)、[RWP-84](RWP-84.md)。

**仓库入口**　`server/internal/store`、`server/internal/outbound`、`server/internal/retention`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将客户端备份与服务自身数据库备份分开；先选有授权的存储/EDR/MDM 供应商，独立连接器提供设备状态、备份范围、恢复到新位置、审计与租户隔离，逐个验收。

首个本机连接器的启用、恢复和回退步骤见[受管 macOS 文件备份](../managed-file-backup.md)。

## 专项验收

1. 真实沙箱从已删除的测试文件恢复并核对哈希；演练供应商不可用、撤销连接、过期快照。
2. 第三方告警只按供应商确认状态展示。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
