# RWP-39 HTTP CONNECT、SOCKS5 与线路诊断

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　网络 agent。**前置**　[RWP-03](RWP-03.md)。

**仓库入口**　`account/kernel/routes.go`、`Sources/QuietDeskCore/RelayTLSChannel.swift`、`windows/core/src/relay`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按账号控制面、中继、直连分开配置，代理凭据存系统凭据库；代理内继续验证端点身份，标明本地或远程 DNS。

## 专项验收

1. 自建测试代理覆盖认证成功/失败、IPv6、407、断线、被替换证书。
2. 配置必经代理时不会静默绕行。

**回归起点**　`scripts/run-relay-connection-checks.sh`、`scripts/run-media-blackhole-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
