# RWP-62 网页端文件、剪贴板与协作

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Web agent。**前置**　[RWP-61](RWP-61.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`server/web`、`Sources/QuietDeskCore/FileTransferProtocol.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 追加用户手势触发的文件选择/保存、剪贴板授权、声音、多屏选择、聊天与全屏；明确浏览器保留键。
2. 按能力判断和分块流控，避免整文件常驻内存。

## 专项验收

1. 文件中途取消、粘贴被拒、移动旋转及标签页切换不会误传内容。
2. 对未提供剪贴板 API 的浏览器保留手动文本入口。

**回归起点**　`scripts/run-relay-server-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
