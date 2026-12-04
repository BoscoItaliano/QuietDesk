# SCIM 组织目录同步

服务端可为组织启用 SCIM Users 和 Groups。同步与已有 OIDC 企业登录配合使用。组织邀请、用户本地登录及企业账号关联继续由原有流程处理。配置前请保留一个可独立使用本地密码登录的组织所有者，并验证其应急登录。

## 配置

1. 为每个组织配置一个 SCIM 租户条目，关联同一组织中已加载的 OIDC 提供方。SCIM 的 User `externalId` 必须是该提供方为同一客户端发给 QuietDesk 的稳定 `sub`，注意 pairwise subject 的客户端范围。邮箱和用户名仅作目录属性。[企业 OIDC 配置](../guides/enterprise-oidc.md)
2. 为每个组织单独生成 32 字节随机值并编码为 64 个十六进制字符。将该值作为供应方的 Bearer 凭据，对这 64 个字符计算 SHA-256（处理时不附加换行）。只把十六进制摘要写进配置。配置文件设为 `0600`，通过 `QUIETDESK_SERVER_SCIM_CONFIG_FILE` 提供路径，变更后重启账号服务。容器部署可通过覆盖文件只读挂载并传入该变量。

   ```json
   [
     {
       "organization_id": "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa",
       "oidc_provider": "organization-oidc-provider-id",
       "token_sha256": "<64 hexadecimal characters>"
     }
   ]
   ```
3. 在供应方设置目录 URL 为 `https://<account-server>/scim/v2/<organization-id>`。该服务要求后端 TLS，或由现有受信任反向代理覆盖写入唯一的 `X-Forwarded-Proto: https`。代理应拒绝外网明文访问，后端监听端口仅向代理开放，代理访问日志应剔除授权头、请求体和查询串。轮换时替换组织对应的摘要并重启。
4. 用独立测试组织验证查询、增量、停用流程。预先推送的用户在成员接受现有组织邀请并完成本地密码确认和 OIDC 关联后绑定；已有同租户、同 Issuer、同 Client ID、同 subject 的成员可直接绑定。组织所有者及管理员使用独立账号。受管理成员转让所有权或升任管理员会被拒绝。

## 资源行为

- `GET /ServiceProviderConfig`、`GET /Users` 和 `GET /Groups`。列表支持分页，每页最多 100 条。筛选支持 `externalId eq "..."`，另支持 User 的 `userName` 或 Group 的 `displayName` 等值筛选。资源支持按服务端 ID 读取。
- `POST` 要求核心 schema 和稳定、非空的 `externalId`。Users 要求 `userName`，默认 `active=true`。Groups 要求 `displayName`，`members` 以同一租户的 SCIM User ID 表示。重复创建相同版本时返回同一 ID，内容发生冲突返回 409。
- `PUT`、`PATCH` 和首次 `DELETE` 使用服务端当前的 `ETag` 作为 `If-Match`。过期版本返回 412，客户端应重新获取状态并核对仍需执行的变更。响应丢失时读取最新状态即可确认是否已提交。PATCH 支持更改用户名称和 active、更改组名称及追加、替换或删除成员。支持通过 `members[value eq "<id>"]` 移除单个成员。组成员仅供目录同步使用，设备分组和访问策略继续由组织管理。
- `active=false` 会在一个事务内删除绑定账号的组织成员资格，撤销其组织授权，并通过既有外键级联终止该组织的企业网页登录。客户端按原有限期授权和主机续租检查停止受管会话。个人账号和其他组织授权继续可用。显式使用当前版本恢复为 active 后，重新发组织邀请并由成员完成企业账号关联。
- `DELETE` 停用并隐藏资源。删除用户会清理目录组中的引用。稳定标识保留为墓碑，防止重放创建。已删除资源的重复 DELETE 返回成功。组织删除会清理该组织的目录数据。未支持批量操作、嵌套组、密码同步和通用 SCIM 扩展。IdP 兼容性需单独验证，尤其是要求 Schema/ResourceTypes 发现或无法传送 If-Match 的实现。
- 审计记录租户、内部资源 ID、操作和结果。Bearers、用户名、原始稳定标识以及成员列表不进入审计。

## 回退

先关闭供应方同步，移除 SCIM 配置变量并重启当前服务器，接口随即卸载。停用和资源墓碑继续生效。需要恢复某个成员时，应恢复该目录用户有效状态，并用普通邀请、账户确认和设备授权流程重新加入。回到旧二进制时，先停机并选择旧版本支持的数据库快照和对应主密钥。恢复旧快照会丢失之后的变更，也可能重新引入旧成员资格。开放网络及供应方同步前，对照当前目录重放撤权并轮换租户 Bearer。
