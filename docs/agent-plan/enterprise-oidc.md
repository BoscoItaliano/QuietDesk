# Enterprise OIDC web login

## Operator setup

Keep at least one local superadmin with working password, TOTP if required by policy, and offline recovery codes. Test that admin's regular login before enabling enterprise login.

1. Set the server's `--public-url` or `QUIETDESK_SERVER_PUBLIC_URL` to its public HTTPS origin. Use the same origin in account-service settings and preserve the path and query at the reverse proxy.
2. Register a confidential OpenID Connect client with authorization code flow, S256 PKCE, and discovery. Register the exact callback `https://desk.example.com/oidc/callback/corporate`, where `corporate` is the provider ID in the example below. The callback URI contains the provider ID, so register a separate exact URI for each provider and avoid URI wildcards.
3. Put the client secret in a private regular file owned by the server account with mode `0600`. Keep the configuration and client secret outside the repository and include only the secret's server-side path in the configuration. For containers, mount both files read-only and set the environment variable on the account-service container.
4. Point `QUIETDESK_SERVER_OIDC_CONFIG_FILE` at the JSON file and restart the account service. Each entry belongs to an existing QuietDesk organization. Use the exact issuer URL in discovery, including any tenant path and trailing slash. Use the organization ID from its QuietDesk URL. Discovery, token, and signing-key requests require a trusted HTTPS certificate.

```json
[
  {
    "id": "corporate",
    "name": "Example Company",
    "organization": "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa",
    "issuer": "https://id.example.com/realms/corporate",
    "client_id": "quietdesk-web",
    "client_secret_file": "/run/quietdesk/oidc-corporate.secret",
    "mfa_acr": []
  }
]
```

A missing configuration variable or an empty array disables enterprise login. A malformed local configuration prevents startup and reports a sanitized configuration error. Identity-provider discovery is deferred until login or linking, so a provider outage does not block startup or local login. Keep provider IDs stable and use a distinct entry per issuer and organization. Update the secret file and restart to rotate the client secret. New sign-in attempts retrieve the current public signing keys from the provider.

## Linking and authentication

- Sign in locally and open **Account security → Manage enterprise account links**. Choose the provider, follow its link and authenticate, and confirm the link with the current local password and, if enabled, a local dynamic code or recovery code. Enterprise sign-in uses only an existing link for the configured organization, issuer, subject, and client ID. Email claims have no effect on linking, account creation, or organization membership.
- Only active platform users who are members of exactly one organization can link and sign in through that organization. Platform administrators and users who belong to multiple organizations use local sign-in. An enterprise web session is limited to its organization. Creating or joining an organization, enrolling native devices and issuing organization management tokens require a local login. Unlinking or losing membership revokes dependent enterprise web sessions. Adding a second membership or changing the platform role also revokes those sessions.
- An empty `mfa_acr` always requires local TOTP or a one-time recovery code for enterprise sign-in. Users without an enrolled factor first sign in with their local credentials and enable two-step verification. Before adding an exact ACR value to the array, verify that the issuer asserts that value only after successful MFA for the configured client and users. QuietDesk requests that class and a maximum age of five minutes and requires a signed matching ACR and fresh `auth_time` to satisfy the login factor. A provider's `amr` claim alone carries no local trust. The service's required local-enrollment policy still applies.
- In the service and reverse-proxy logs, record the callback route without the query string. The query includes the authorization code and state. The application audit records account and organization IDs for link, unlink, and enterprise login events. It omits ID tokens, secrets, and external subjects.

## Recovery and rollback

Use the ordinary login form for the local emergency administrator during an outage. To disable enterprise access, remove the provider entry or unset the configuration variable and restart. The browser rejects sessions for missing provider configurations. Remove affected links from Account security if their existing sessions and bindings should be permanently revoked before enabling the same provider again. Membership changes that revoke access also revoke the corresponding web sessions. Keep existing links when rotating just the secret. When migrating to a different client ID, remove affected links and explicitly link again.

Migration 026 is additive. Take a verified database backup with `quietdesk-server backup --out /private/quietdesk-before-oidc.db` using the deployment's normal data directory and master key settings. Preserve the original master key separately. For a binary rollback to the previous schema, stop the service and preserve a snapshot of the current database. Restore the pre-026 snapshot using the current [offline restore procedure](../../server/README.md#在线数据库备份和停机恢复) and matching deployment settings before starting the older binary. This drops changes made after the snapshot. Disable the feature by configuration if those changes need to be retained. The migrator also creates a pre-migration database copy beside the database when upgrading an existing deployment.

## Automated verification

Run the HTTPS fixture and account/server regressions from the repository root.

```sh
GOMAXPROCS=2 GOFLAGS=-p=2 go -C server test ./internal/server -run '^TestWebEnterpriseOIDC$' -count=1 -v
GOCACHE="$(go env GOCACHE)" GOMAXPROCS=2 GOFLAGS=-p=2 scripts/run-account-go-checks.sh
```

The fixture uses the real account-server web handlers, a temporary migrated SQLite database, a loopback HTTPS authorization server and JWKS endpoint, and generated signing keys. It checks explicit linking and unlinking, different issuers with matching email and subject, organization fencing, state and callback provider matching, one-time callbacks, S256 PKCE, nonce, issuer, audience, authorized party, expiry, future issuance, wrong signatures, signing-key rotation, insufficient and stale MFA evidence, local recovery-code reuse prevention, and the local emergency administrator during provider outage. It uses synthetic accounts and no SMTP. The test does not certify any production identity provider, external proxy, or native client.
