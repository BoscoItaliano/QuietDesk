# RWP-53 批量部署与设备入组

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-16](RWP-16.md)、[RWP-47](RWP-47.md)、[RWP-50](RWP-50.md)。

**仓库入口**　`windows/installer`、`scripts/package-windows-installer.py`、`build-app.sh`、`server/deploy`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 交付 Windows 面向 Intune/GPO 的安装包或 MSI 与 macOS PKG/MDM 配置样例。
2. 短期受限登记凭据经保护的注入通道下发，安装回执记录版本和策略；区分预配置与用户须批准权限。

## 专项验收

1. 少量→分组→全量分批，重复安装不重复登记，过期令牌拒绝；检查进程参数、日志、包及源码无密钥，撤销后新装失败，回滚保留用户数据。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Deployment guide

See [managed enterprise deployment](../../../server/deploy/enterprise/README.md) for supported assignments, protected enrollment delivery, installation and enrollment checks, staged rollout, recovery, and physical acceptance gates.
