# RWP-64 新平台互通与可用性表

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-56](RWP-56.md)、[RWP-57](RWP-57.md)、[RWP-58](RWP-58.md)、[RWP-62](RWP-62.md)、[RWP-63](RWP-63.md)。

**仓库入口**　`scripts/run-mobile-interop-checks.sh`、`docs/mobile.md`、`docs/security.md`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 连接同一套新旧主机，对桌面 Linux、三种浏览器和 iOS 共享作端到端矩阵；逐格写现场同意、认证、权限、资源限制和测试版本。

## 专项验收

1. 每条标作支持的路径能连接、取消和断开；因桌面门户、证书或硬件未验的组合保留限制，附恢复操作。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
