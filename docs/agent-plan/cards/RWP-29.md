# RWP-29 日常协助里程碑联调

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-19](RWP-19.md)、[RWP-20](RWP-20.md)、[RWP-21](RWP-21.md)、[RWP-22](RWP-22.md)、[RWP-25](RWP-25.md)、[RWP-26](RWP-26.md)、[RWP-28](RWP-28.md)。

**仓库入口**　`scripts/run-session-tools-checks.sh`、`scripts/run-file-transfer-checks.sh`、`docs/usage.md`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 从无账号求助者和已登记家庭设备两类真实入口分别走完连接、聊天、权限变更、录制、挂断和唤醒；记录失败在哪一步可恢复。

## 专项验收

1. 旧端回退、拒录、跨账号拒绝、撤回后活跃会话停止、同码两人争抢全部有证据；按客户端更新用户操作说明。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
