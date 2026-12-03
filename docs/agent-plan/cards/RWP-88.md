# RWP-88 品牌化协助与嵌入式 SDK

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-27](RWP-27.md)、[RWP-53](RWP-53.md)。

**仓库入口**　`account/kernel/bridge`、`ios/QuietDeskMobile`、`android/app`、`.github/workflows/release.yml`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 配置品牌、部署地址、支持链接和受限功能档，签名清单固定组织标识；SDK 先做最小授权/状态/断开接口、版本契约及宿主示例。

## 专项验收

1. 两组织构建互不串配置；未经签名修改被拒，示例宿主可观察撤销并即时退场，支持旧 SDK。
2. 品牌包仍展示真实协助方与结束入口。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Deployment and host integration

See [signed assistance instances and macOS host SDK](../assist-brand-sdk.md) for the package inputs, v1 contract, example and rollback.
