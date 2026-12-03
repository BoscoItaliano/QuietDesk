# RWP-68 Windows、Android、Web 国际化

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-62](RWP-62.md)。

**仓库入口**　`windows/app/src/win/workspace.rs`、`android/app/src/main/res`、`server/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先整理原生界面和服务端模板文本，再给新增 Web 主控留同一键表；支持字体回退、键盘焦点、TalkBack、错误码本地化。
2. Web 主控资源在 62 交付后补验。

## 专项验收

1. 中文英文逐端完成连接、拒绝、退出；伪本地化长文案不截断安全选项，高对比和屏幕阅读器可区分仅看与控制。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

[Implementation and isolated acceptance record](../rwp68-localization-acceptance.md)
