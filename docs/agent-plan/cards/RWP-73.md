# RWP-73 跨设备屏幕墙与只读监看

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-48](RWP-48.md)。

**仓库入口**　`Sources/QuietDesk/Sessions.swift`、`windows/app/src/win/device_table.rs`、`account/kernel`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 一个授权清单选择多台目标，开按预算缩放的只读缩略流；限制并发与帧率，后台暂停，可一键进入独立授权的单机控制会话。

## 专项验收

1. 4/16 台各测资源和新鲜度；离线卡片显示最后更新时间，撤权立即清图。
2. 点 A 必须只进入 A，多屏同机不计作多设备。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
