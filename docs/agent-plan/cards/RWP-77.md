# RWP-77 USB、智能卡、扫描仪与串口重定向

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-16](RWP-16.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`windows/installer`、`windows/core/src/auxiliary.rs`、`Sources/QuietDeskCore/Transport.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先建每设备类别的系统 API、驱动发行与兼容性清单；优先一个测试扫描仪或串口。
2. 智能卡、安全密钥优先厂商/系统高层操作和现场确认；导出私钥不属于接口。

## 专项验收

1. 每类设备分别在真实远端应用跑一次事务。
2. 拒绝、占用、热拔、超时和断线释放可证；USB 存储不能通过其他类别获得访问。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

**Implementation evidence** · [macOS serial bridge, reproduction and device matrix](../../../protocol/SessionSerialBridge.md)
