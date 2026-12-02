# RWP-46 手柄映射、多人和反馈

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-16](RWP-16.md)。

**仓库入口**　`windows/core/src/input.rs`、`ios/QuietDeskMobile/MobileInputMapper.swift`、`windows/app/src/win/inject.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 设备按会话和玩家槽位登记；先实现按键、轴、死区与热插拔，再验证可分发的 Windows 虚拟设备和支持的震动回传。

## 专项验收

1. 游戏内实测两个手柄不串位。
2. 拔线、断网、撤销全部归零，反馈只回所属手柄；按平台记录控制器型号与发行签名。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
