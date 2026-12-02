# RWP-05 可选的 Windows 受管安装与服务生命周期

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-03](RWP-03.md)。

**仓库入口**　`windows/installer/QuietDesk.iss`、`windows/app/src/win`、`scripts/package-windows-installer.py`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 为管理员显式选择的每机安装设计受限服务，只负责状态和签名组件生命周期；普通桌面逻辑在用户会话。
2. 分离安装、停止、故障恢复和卸载，限定本机 IPC 身份与操作清单。

[Managed installation, packaging and isolated acceptance](../../windows-managed-installation.md)

## 专项验收

1. 隔离 Win10/11 下普通账户无法改变机器设置。
2. 便携和现有按用户安装可共存或提示冲突；服务停止、重启、卸载各有可见状态。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
