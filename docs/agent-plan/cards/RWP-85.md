# RWP-85 受管补丁与软件分发

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-53](RWP-53.md)、[RWP-84](RWP-84.md)。

**仓库入口**　`server/internal/updater`、`server/internal/devices`、`server/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 受管组织选择可信签名目录、目标组与维护窗口，先预检、试点、分批、观察再扩大；列每个包的回退方式和需重启提示，操作仅限批准的软件包。

## 专项验收

1. 错误签名/版本不可安装，离线跳过并续跑；试点失败停止下一组，同包重复调度只安装一次，无法回退的补丁先显式告知。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Implementation

The first supported combination is the Windows QuietDesk Managed Setup. See the [managed rollouts guide](../../../server/deploy/enterprise/README.md#quietdesk-managed-windows-rollouts) for the approval, endpoint preflight, maintenance window and recovery workflow.
