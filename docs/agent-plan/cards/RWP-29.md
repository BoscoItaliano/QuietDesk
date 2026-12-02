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

## Scenario replay

Run the following from the repository root. Reuse an existing Cargo target by setting `QUIETDESK_WINDOWS_TARGET_DIR` and `CARGO_TARGET_DIR` to it. The tests create temporary local accounts. The Mac guest uses a separate signed fixture bundle with a synthetic frame and injected permission states.

```bash
export GOMAXPROCS=2 GOFLAGS=-p=2 CARGO_BUILD_JOBS=2 CMAKE_BUILD_PARALLEL_LEVEL=2
scripts/run-mac-assist-checks.sh
scripts/run-mobile-assistance-checks.sh apple
go -C server test ./e2e -run '^Test(WakeKernel|ManagedMachine|KernelsCompleteIDSession)' -count=1 -v
go -C server test ./internal/server -run '^Test(AssistAtomicClaimRestartAndConfirmationTimeout|AssistDenialRevocationAndAccountSwitch|AssistGuestCodeGuessLimit|AssistRelayUnavailableRetainsConfirmation|WakeRelayUsesSiteAndFreshTargetProof)$' -count=1 -v
scripts/run-mac-session-tools-checks.sh
scripts/run-mobile-session-tools-checks.sh
(cd windows && cargo test --locked -p quietdesk-core --test session_tools_interop)
scripts/run-windows-recording-checks.sh
```

| Scenario | Expected evidence |
| --- | --- |
| Guest support | A guest or technician can start the invitation. Two signed technician accounts race for the same code. The winner must wait for local permission and approval before receiving a relay handoff. The other account cannot obtain handoff or close the active invitation. The Swift viewer decodes the synthetic frame, and input starts only after separate consent. Withdrawal releases held keys. Screen permission withdrawal, normal end and a lost account lease stop the active connection. After the lost lease, a fresh invitation can connect. |
| Family device | The owner enrolls a target and proxy, recovers from an unregistered wake request, and receives a send receipt. Repeating the request returns the same job. Wake is confirmed only after the target's own signed heartbeat. A second account cannot request or inspect the wake job. Once sharing is available, the two same-account devices can select one another as ordinary hosts, and the other account cannot select the target through the same-account route. |
| Ordinary session tools | The Windows and Android core fixtures exchange chat and permission updates in both viewer/host directions. A denied request leaves both recording backends idle. The Apple session-tools check covers legacy capability fallback, denial, approval, withdrawal, storage failure and playback decode. The Windows recording check separately decodes the saved H.264 and HEVC segments and checks recovery of completed media after a write failure. |

The family account fixture exercises signed routing and the wake state machine with synthetic addresses and a simulated send receipt. The ordinary session-tools and recording fixtures provide the media and consent evidence. Device acceptance still needs a continuous run from the native family directory through wake, connection, live input, chat, recording, withdrawal and disconnect, including a physical target waking from sleep. Repeat on native Windows, Mac and Android hosts with the appropriate viewer, including iPhone and iPad, and with an installed legacy peer. For guest support, verify native Windows and Mac consent surfaces and OS permission changes on the intended hardware.

See the [guest and family instructions](../../usage.md#无账号临时协助), [Windows controls](../../windows.md#会话工具与站点唤醒) and [mobile controls](../../mobile.md#聊天与录制). The scenario changes are confined to tests and documentation and can be reverted together without changing runtime behavior or stored accounts.
