# RWP-16 Authenticode、macOS 公证与交付身份

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-03](RWP-03.md)。

**仓库入口**　`scripts/package-windows-installer.py`、`scripts/sign.sh`、`build-app.sh`、`.github/workflows/release.yml`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分应用/安装器/驱动列出签名主体、签名顺序和时间戳；macOS 核对 Universal、嵌套签名、公证/装订、指定要求。
2. 测试签名与发布身份隔离。

## 专项验收

1. 用系统验证器检查干净 VM 上的安装、升级和篡改拒绝。
2. 无真实发布身份时交付接入和缺项，SmartScreen 信誉、驱动签名及 TCC 连续性分别记录。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
