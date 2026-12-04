# SAML 企业网页登录

QuietDesk 支持由服务提供方发起的 SAML 2.0 登录。组织成员先通过普通组织邀请加入，再用本地密码登录，在「企业账号关联」选择 SAML 提供方。返回后用本地密码和已开启的两步验证确认关联。之后通过该提供方登录时需本地两步验证，QuietDesk 不采信 SAML 声明的 MFA 状态。关联按组织、IdP 实体、SP 实体和持久 NameID 建立。邮箱不参与账号查找。组织应保留可独立使用本地密码登录的应急管理员。

## 配置

账号服务使用 HTTPS。配置受信任反向代理时，由代理覆盖写入唯一的 `X-Forwarded-Proto: https` 并限制后端直连。给每个配置分配在 OIDC、SAML、LDAP 提供方中唯一的标识，并使用 HTTPS 格式的服务提供方实体 ID。将已通过可信渠道获得的 IdP 元数据保存为本地 XML。服务器从文件读取签名证书和 SSO 地址，不从网络发现元数据。

将下列示例保存为配置文件，用 `QUIETDESK_SERVER_SAML_CONFIG_FILE` 提供路径，再重启账号服务。

```json
[
  {
    "id": "example-saml",
    "name": "示例企业 SAML",
    "organization": "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa",
    "sp_entity_id": "https://account.example.test/saml/sp/example-saml",
    "idp_entity_id": "https://idp.example.test/metadata",
    "idp_metadata_file": "/run/quietdesk/idp-metadata.xml"
  }
]
```

在 IdP 中手动配置上面的 SP 实体 ID、ACS `https://account.example.test/saml/acs/example-saml`、HTTP-POST 回送和 Persistent NameID。IdP 应接收 HTTP-Redirect AuthnRequest，并签署 Assertion。QuietDesk 拒绝 SHA-1 签名。签名轮换时，更新本地元数据使新旧证书在重叠期均可验证，重启后用新证书验证登录，最后移除旧证书。元数据有效期和签名证书有效期均受验证。

暂未支持 IdP 发起流程、SP 请求签名、加密断言、SLO、自动元数据刷新、SP 元数据发布和生产 IdP 兼容性验收。停用时移除对应配置项并重启。该提供方的企业会话失效，本地账号流程可继续使用。永久解除关系可用账号关联页或撤销组织成员资格。
