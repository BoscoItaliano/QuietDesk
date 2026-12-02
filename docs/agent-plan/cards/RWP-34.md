# RWP-34 Mac 标注、通话与数位笔

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-02](RWP-02.md)、[RWP-30](RWP-30.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`Sources/QuietDesk/RemoteCanvas.swift`、`Sources/QuietDesk/RemoteAudioStream.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分开渲染本机和远端标注，处理窗口缩放；选择真实麦克风并显示状态，系统声音独立开关。
2. 用公开输入能力按设备探测笔支持。

## 专项验收

1. 两台 Mac 验证图层坐标、画笔与只看权限、扬声器回声及耳机热插拔。
2. 画图软件实际收到压力时才标记压感可用。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
