# LDAP 企业网页登录

此功能支持 LDAPS 直连目录。每个配置归属一个 QuietDesk 组织。指定的目录组映射到该组织的企业登录资格。用户继续走组织邀请、本地账号确认及两步验证；目录组不授予组织管理员角色、设备分组权限或远程会话授权。保留可独立用本地密码登录的应急管理员。

## 配置

1. 设置 HTTPS 账号服务。若由反向代理终止 TLS，由受信任的代理覆盖写入唯一的 `X-Forwarded-Proto: https`，限制后端直连并禁止请求体进入代理日志。
2. 配置只读目录查询账号，允许其读取用户子树的 `uid`、`entryUUID`，以及登录组的 `member` 匹配。用户条目须匹配 `objectClass=person`，组为 `groupOfNames`。登录组填写 1 至 16 个完整 DN，用户直接属于其中任一组即可。服务随后用用户 DN 及用户输入的密码建立绑定。目录密码不得作为本地 QuietDesk 密码。
3. 将目录 CA 的 PEM 文件、权限为 `0600` 的查询账号密码文件及下列 JSON 挂载到服务端。通过 `QUIETDESK_SERVER_LDAP_CONFIG_FILE` 提供 JSON 路径并重启账号服务。客户端使用所配 CA 验证服务器证书和主机名，最低 TLS 版本为 1.2。省略端口时使用 636。

```json
[
  {
    "id": "example-directory",
    "name": "示例企业目录",
    "organization": "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa",
    "url": "ldaps://ldap.example.test:636",
    "ca_file": "/run/quietdesk/directory-ca.pem",
    "bind_dn": "cn=lookup,dc=example,dc=test",
    "bind_password_file": "/run/quietdesk/directory-bind-password",
    "users_base_dn": "ou=people,dc=example,dc=test",
    "login_group_dns": ["cn=quietdesk,ou=groups,dc=example,dc=test"]
  }
]
```

用户在「企业账号关联」选择目录，在通过 LDAPS 验证后用本地密码和已启用的两步验证确认。关联使用该租户的提供方、目录服务器及搜索根和 `entryUUID`。用户名、DN 和邮箱不作为关联键。之后的每次 LDAP 登录都重新验证目录密码和组资格，并要求本地两步验证。

此配置使用单个目录地址、直接组成员、标准 `uid`/ `entryUUID`，暂未支持 StartTLS、嵌套组、转介、多地址故障切换、AD `objectGUID` 或生产目录兼容性验证。目录组变化在下次登录时生效。需要立即撤销已登录账号的组织访问时，使用组织成员移除流程。停用整个 LDAP 提供方可移除配置项并重启，已有该提供方的企业会话失效，本地账号流程可继续使用。
