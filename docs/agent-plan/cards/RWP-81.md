# RWP-81 SAML、LDAP 与 SCIM 生命周期

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-52](RWP-52.md)。

**仓库入口**　`server/internal/auth`、`server/internal/accounts`、`server/internal/store`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按需求分三次交付：SAML 签名断言、TLS 目录绑定与组映射、SCIM Users/Groups 增量和停用。
2. 每种身份源以稳定标识关联，必要时本地 step-up。

## 专项验收

1. 两组织同邮箱不串号；签名轮换、目录证书过期、重复或乱序 SCIM、用户停用导致设备授权和现有会话被撤销。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
