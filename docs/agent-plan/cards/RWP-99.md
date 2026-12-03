# RWP-99 开放 API、产品 SDK 与用户授权的助手

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-51](RWP-51.md)、[RWP-88](RWP-88.md)。

**仓库入口**　`account/kernel/bridge`、`server/internal/web`、`server/internal/audit`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 交付版本化目录、测试沙箱和最小作用域。
2. 自动化先覆盖查询设备、说明诊断、发起需人批准的协助请求；经同意的工作摘要可回写外部工单。
3. 对供应商标注的 AI 增强画质另用离线素材评估。

## 专项验收

1. SDK 用户撤销后旧句柄失效；助手建议可拒绝，不能以建议取代用户批准，未选择上传时无外发。
2. 增强画质用文本、UI 和细节图人工对照并可关闭。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Integration contract and example

See [integration API and SDK v1](../integration-api-v1.md) for the endpoint catalog, device and approval scopes, loopback examples, migration and rollback.
