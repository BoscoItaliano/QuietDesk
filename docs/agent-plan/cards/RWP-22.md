# RWP-22 Android 会话工具

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-15](RWP-15.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`android/app/src/main/java/local/quietdesk/mobile/session`、`android/rust-jni`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 原生端订阅协商与撤销，绑定聊天、录制、预设、摘要和动作结果；通过系统文件选择器保存，进程重建后查真实会话状态。

## 专项验收

1. 旋转、通知结束、前台权限失效、保存目录撤回可恢复；拒录无输出，界面所示权限和被控端执行一致。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
