# RWP-98 强验证、受管设备访问与数据外发规则

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-50](RWP-50.md)、[RWP-51](RWP-51.md)。

**仓库入口**　`server/internal/auth`、`server/internal/accounts`、`account/kernel`、`server/internal/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在现有 TOTP/设备批准上补选配 passkey/安全密钥、移动端本人确认、空闲锁定和敏感操作再次验证；按方向/内容类型约束文件与剪贴板，提供恢复途径。

## 专项验收

1. 冒名设备、重放挑战及丢失钥匙不能获得额外权限；同一文件从拖放、剪贴板和文件中心走相同授权，策略收紧影响已开会话。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
