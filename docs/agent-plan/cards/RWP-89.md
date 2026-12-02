# RWP-89 多区域中继与弱网运行指标

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　网络 agent。**前置**　[RWP-03](RWP-03.md)、[RWP-39](RWP-39.md)。

**仓库入口**　`relay`、`account/kernel/lines.go`、`Sources/QuietDeskCore/MediaPathPolicy.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 复用现有多线路和打洞；按地区、路径、拥塞与中继配额建探测/选择策略，保存实际选择理由。
2. 分别评估企业 PAC/系统代理、经批准的认证方式与必经代理策略。

## 专项验收

1. 两地区测试节点演练单区掉线、禁 UDP、对称 NAT、IPv6 和热点换网；对比首帧/重连分位、出口费用与配置漂移。
2. 无公网数据只报实验结论。

**回归起点**　`scripts/run-relay-connection-checks.sh`、`scripts/run-media-blackhole-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
