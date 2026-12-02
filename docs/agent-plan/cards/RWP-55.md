# RWP-55 Linux 工程、打包与账号内核接入

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Linux agent。**前置**　[RWP-01](RWP-01.md)。

**仓库入口**　`windows/core/Cargo.toml`、`account/kernel/bridge`、`scripts/build-server.sh`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先把 Rust 协议核心对 Windows 专属调用隔离；建立独立 Linux 客户端目标、账户桥和可重复构建。
2. 先验证 Debian/Ubuntu x86_64，再列 Fedora 与 arm64 实测。

## 专项验收

1. 干净发行版安装、启动、升级、卸载，离线局域网登录入口可用；现有 account/relay Linux 服务包与客户端能独立安装。

**回归起点**　`windows/core/Cargo.toml`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
