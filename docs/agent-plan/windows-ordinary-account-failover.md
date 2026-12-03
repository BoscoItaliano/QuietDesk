# Windows ordinary account route failover

The Windows device-list connection builds an account target and opens it without a pairing key. The check enters through `ViewerTarget::account(...).connect_prepared(None)`, obtains the real account kernel's `mode: account` route plan, and verifies that both advertised LAN addresses belong to the same device UUID and device ID. The host uses native Windows QDAX admission and trusted TLS. A synthetic display subscription and reply supply application data after authentication with a different selected-display ID on each listener.

The test uses a fresh Wine prefix and the real pinned HTTPS account service backed by a temporary SQLite database. The two test addresses, `198.18.0.1` and `198.18.0.2`, are on the loopback interface of a Docker `--network none` namespace. One fictitious account owns the viewer and host. A second fictitious account tests QDAX rejection. The proxy and all credentials are local and disposable.

Run with the existing Wine image and shared Windows build cache:

```sh
QUIETDESK_WINDOWS_TOOLCHAIN_DIR=/path/to/work/toolchains \
QUIETDESK_WINDOWS_TARGET_DIR=/path/to/work/windows-build/target \
scripts/run-windows-account-failover-check.sh
```

The account-synced relay check uses its own paired transport and access-key relay fixture. Its results are recorded independently of this ordinary same-account QDAX check. Coverage here includes LAN route candidates and synthetic display data in Wine. Physical Windows desktops, capture and video decode, Tailscale routes, and platform relay routes require separate runs.

The separate Wine relay-sync recheck at `79af2c8d` passed signed configuration, pinned pairing, two-node outage and recovery, proxy failure, cancellation, and live withdrawal. That run exercised the account-synced relay path. The ordinary-account check above publishes its candidates through the signed device directory and authenticates using the same-account QDAX exchange.

## Observed Wine run

The x64 release check built from `04675417` plus the acceptance changes and exited successfully in the existing isolated QEMU Wine image.

| Check | Observed result |
| --- | --- |
| Initial ordinary account connection | Candidate A returned its synthetic display state after 433 ms. Diagnostic `局域网直连 · 配置顺序`. |
| Loss and fallback | The active transport stopped 29 ms after listener A was withdrawn. Reconnecting the same target reached candidate B, completed QDAX and trusted TLS, and returned B's display state after 264 ms from reconnect and 295 ms from the outage. Diagnostic `局域网直连 · 其他线路连接失败`. |
| Identity and account | A mismatched saved UUID failed before any dial. The foreign-account viewer rejected the host proof with `账号握手验证失败` and received no session credential. |
| Required HTTP CONNECT proxy | The proxy observed CONNECT for both authorized candidates and returned HTTP 502. The available backup listener received zero direct connections during the proxy check. Diagnostic `代理隧道连接失败，请检查代理地址、代理端 DNS 和目标访问规则`. |
| Cancel during a pending CONNECT | The socket closed after 4 ms. The native reconnect supervisor stopped with one connect invocation and no further proxy or backup attempts during the 1250 ms observation period. |

The recovery attempt reopened the same in-memory account target after the fixture observed loss. The recovery timings cover the connection entry and display data exchange. The cancellation case separately drives the native reconnect supervisor.
