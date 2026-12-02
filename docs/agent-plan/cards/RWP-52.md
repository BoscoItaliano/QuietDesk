# RWP-52 企业 OIDC 登录

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-47](RWP-47.md)。

**仓库入口**　`server/internal/auth`、`server/internal/accounts`、`server/internal/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 绑定受信任发行方与 subject，实施 PKCE、state、nonce 和签名/受众/时间验证；支持密钥轮换、本地应急管理员与显式账号关联。
2. 以认证等级证据决定是否需本地二次验证。

## 专项验收

1. 同邮箱不同 IdP 不合并；错误回调、密钥轮换、IdP 故障、未证实 MFA、管理员回退逐项测试。
2. 原账号登录和恢复码不受影响。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
