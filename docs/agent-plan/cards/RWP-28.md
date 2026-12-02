# RWP-28 临时协助精简包与主控入口

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-27](RWP-27.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`windows/installer/QuietDesk.iss`、`Sources/QuietDesk/SharingView.swift`、`ios/QuietDeskMobile/MobileConnectionViews.swift`、`android/app`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先交付 Win 便携被控＋Mac 主控闭环，再交付 Mac 临时被控和移动端主控入口。
2. 求助者看到技术员、权限与常驻结束键，每次同意；结束退出并清除本次材料。

## 第一个可演示切片

- 求助端只需打开临时程序，看到协助码或收到的邀请、技术员身份、观看/控制范围和结束按钮。操作系统拒绝截屏时停在现场权限引导。
- 技术员在 Mac 桌面主控输入邀请，能看到“待现场同意”。求助端只同意观看时，主控键盘、剪贴板、文件动作分别受授权限制。
- 求助者中止后，双方都看到结束原因；重新打开应用发起全新临时身份。在一台从未装过 QuietDesk 的机器做一次，再在已有个人版的机器验证原配对没有被清除。

## 专项验收

1. 干净标准用户机器接收协助，拒绝/退出后再连失败；核查无服务、登录项和访客长期信任残留。
2. 区分包签名、macOS 系统授予的 TCC 与应用自己的会话授权。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
