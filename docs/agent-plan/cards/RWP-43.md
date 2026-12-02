# RWP-43 虚拟显示器与扩展屏

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-42](RWP-42.md)、[RWP-16](RWP-16.md)。

**仓库入口**　`windows/app/src/win/displays.rs`、`Sources/QuietDesk/Capture.swift`、`windows/installer`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

[Windows 本地验收入口、macOS 可行路径及回退](../rwp43-temporary-displays.md)

## 实施与交付

1. Windows 先做可卸载的签名显示组件与会话租约；macOS 验证当前公开接口和可分发性；分开做无头画布、镜像和把第二台设备当扩展屏。

## 专项验收

1. 物理无头重启、临时屏撤销、崩溃恢复不残留暗屏。
2. 用户能把窗口移到扩展屏；只完成其中一种模式时仅公布该模式。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
