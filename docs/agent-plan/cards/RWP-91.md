# RWP-91 开机盒、智能插座与硬件 KVM 集成

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-23](RWP-23.md)、[RWP-48](RWP-48.md)。

**仓库入口**　`account/kernel`、`server/internal/devices`、`Sources/QuietDeskCore/WakeOnLAN.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先选提供正式接口的硬件和测试样机，列供电、网关、固件和供应商帐号要求；分别处理代发 WoL、电源操作与带外视频，破坏性电源操作另行确认。

## 专项验收

1. 设备断电后能从硬件状态辨别是否上电；配对撤销、重复请求、局域网断开可复验。
2. KVM 只在有样机并验过视频与键鼠后标为可用。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

The default-disabled [test-device integration and acceptance notes](../wake-test-device.md)
document the signed receipt contract, isolated fixture, and hardware entry criteria.
