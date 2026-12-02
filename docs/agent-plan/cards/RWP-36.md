# RWP-36 iPad Pencil、移动标注与对讲

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-02](RWP-02.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`ios/QuietDeskMobile/MobileInputMapper.swift`、`ios/QuietDeskMobile/MobileInteractiveOverlayView.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 保留旧触控鼠标映射，用户切换后才发送原生触点或笔事件；在 iPad 采集压力和倾角，处理双击工具与方向转换；绑定标注、麦克风授权。

## 专项验收

1. 有笔/无笔各测，横竖屏和键盘盖组合可画同一点。
2. 电话打断或拔耳机后不会自动打开已静音麦克风。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
