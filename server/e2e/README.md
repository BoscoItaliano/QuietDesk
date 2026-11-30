# 原生 ID 连接测试夹具

WP‑26 至 WP‑29 的自动化检查可以共用真实账号服务与真实票据中继。服务只监听回环，TLS 两端使用测试证书，启动前实际执行中继身份和能力探测。账号、设备和会话仅存在于本次进程的临时数据库，客户端各自用正式内核接口登记设备。

```sh
mkdir -p work/idconnect-fixture
go -C server test -mod=readonly -c -o "$PWD/work/idconnect-fixture/id-fixture" ./e2e
QUIETDESK_IDCONNECT_FIXTURE=1 ./work/idconnect-fixture/id-fixture -test.run='^TestNativeIDConnectFixture$' -test.timeout=0
```

调用端启动进程时打开标准输入管道。第一行发送 JSON，字段为 `hostPassword`、`viewerPassword`、`lockoutPassword`。调用端为每种角色生成不同的合成密码，走私有管道，不回显输入。保持管道开启，测试结束时关闭输入并等待进程退出。也可发送 `SIGTERM`。Linux/Wine 可用同一测试入口交叉构建，例 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64`。

就绪时读取 stdout 第一行 JSON：

```json
{"type":"ready","origin":"<HTTPS origin>","fingerprint":"<account leaf SHA-256>","serverID":"<issuer>","accounts":{"host":"<username>","viewer":"<username>","lockout":"<username>"},"relay":{"node":"<node ID>","endpoint":"<TLS endpoint>","certSHA256":"<relay leaf SHA-256>"}}
```

`origin` 用于 `account.server.set`，并以 `fingerprint` 校验。`accounts.*` 返回用户名，密码由调用端保留。先用被控端完成共享和真实中继登记，再让主控端发起 ID 连接。锁定流程用独立主控账号，保留真实的账号与目标配额。就绪行之后的 Go 测试退出提示可忽略。

## 账号中继同步测试夹具

macOS 和移动端检查共用真实账号服务与使用接入码的自托管中继。两者只监听回环，使用测试 TLS 证书与临时数据库。

```sh
mkdir -p work/relay-sync-fixture
go -C server test -mod=readonly -c -o "$PWD/work/relay-sync-fixture/relay-sync-fixture" ./e2e
QUIETDESK_RELAY_SYNC_FIXTURE=1 ./work/relay-sync-fixture/relay-sync-fixture -test.run='^TestNativeRelaySyncFixture$' -test.timeout=0
```

调用端通过保持打开的 stdin 管道发送首行 `{"password":"<synthetic password>"}`。就绪时读取 stdout 首行 JSON。

```json
{"type":"ready","origin":"<account HTTPS origin>","fingerprint":"<account leaf SHA-256>","username":"fixture-relay-sync","endpoint":"<relay TLS endpoint>","certSHA256":"<relay leaf SHA-256>"}
```

用该账号信息通过正式内核接口登录。中继接入码由夹具生成，通过签名同步请求下发给设备。发送一行 `{"op":"delete"}` 删除同步配置，或发送 `{"op":"restore"}` 重新添加。操作提交后返回一行 `{"type":"ack","op":"<operation>"}`。重新添加时生成新的配置 ID，使用同一个测试中继及接入码。关闭 stdin 或发送 `SIGTERM` 后等待退出。
