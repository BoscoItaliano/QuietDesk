# RWP-41 协作与会话工具联调

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-32](RWP-32.md)、[RWP-34](RWP-34.md)、[RWP-35](RWP-35.md)、[RWP-36](RWP-36.md)、[RWP-37](RWP-37.md)、[RWP-38](RWP-38.md)、[RWP-39](RWP-39.md)、[RWP-40](RWP-40.md)。

**仓库入口**　`scripts/run-multi-session-checks.sh`、`scripts/run-input-checks.sh`、`scripts/run-session-data-checks.sh`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 组织一台主机、两个控制端和一台只看端，验证进入、操作交接、单人断开、录制告知、媒体与文件竞争资源。

## 专项验收

1. 逐端留存输入归属、轨道、权限变更及最后释放证据。
2. 慢链路/中继下无卡键或持续采集，跨会话数据隔离。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
