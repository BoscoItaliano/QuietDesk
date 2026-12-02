# RWP-35 Win32 标注、通话、压感与触摸

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-31](RWP-31.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`windows/app/src/win/canvas.rs`、`windows/app/src/win/audio.rs`、`windows/app/src/win/inject.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将画布、麦克风与笔/触控数据接入现有会话；多指接触绑定显示器，区分观看标记与系统输入，焦点丢失时统一抬起。

## 专项验收

1. 在触摸应用与绘图软件分别验证双指缩放、压力曲线和抬笔。
2. 撤销输入后语音/观看仍按各自授权工作。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
