# RWP-17 桌面可接入性与发行验收

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-05](RWP-05.md)、[RWP-06](RWP-06.md)、[RWP-07](RWP-07.md)、[RWP-08](RWP-08.md)、[RWP-09](RWP-09.md)、[RWP-11](RWP-11.md)、[RWP-12](RWP-12.md)、[RWP-14](RWP-14.md)、[RWP-15](RWP-15.md)、[RWP-16](RWP-16.md)。

**仓库入口**　`docs/windows.md`、`docs/mobile.md`、`scripts/run-connection-recovery-checks.sh`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 组装 Windows 普通版/受管版、两类 Mac、Android 被控及旧主控，执行重启、权限撤销、更新中断和跨平台画质场景。

## 专项验收

1. 发布每个状态可达性表、实际文件签名和未覆盖组合。
2. 出现撤销后仍能控制、错误身份或回滚失败即停止该候选。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**验收记录**　[桌面状态矩阵与现场操作步骤](../rwp-17-desktop-acceptance.md)。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
