# QuietDesk integration API and SDK v1

An organization administrator can issue a credential for one managed device from **My Organizations → Product Integrations**. Enter the managed device ID from the organization device directory and select the required scopes. The console displays the secret once. Store it on the integration backend and send it as `Authorization: Bearer <secret>` over HTTPS. QuietDesk stores only its digest. The device custodian can review requests in the same console.

## Endpoint catalog

All paths below are relative to `/api/v1/integrations/organizations/{organizationId}/devices/{deviceId}`. IDs use canonical lowercase UUIDs. Requests use JSON and reject query parameters. Responses use JSON with `Cache-Control: no-store`.

| Method and path | Scope | Request | Successful response fields |
|---|---|---|---|
| `GET` device path | `devices:read` | | `id`, `online` |
| `POST /assistance` | `assist:create` | `Idempotency-Key` header containing a UUID, plus JSON containing only `reason` | `id`, `expiresAt` |
| `GET /assistance/{id}` | `assist:read` | | `id`, `deviceId`, `reason`, `state`, `expiresAt` |
| `DELETE /assistance/{id}` | `assist:revoke` | | Same status fields, with `state` set to `revoked` |

Online status reflects the managed device's current account-service heartbeat. The two reason codes are `connectivity` and `guided-review`. Free text, diagnostic uploads and arbitrary operation fields are outside the API contract. Status and revoke scopes apply to requests created with the same credential. Select those scopes at issuance if the integration needs to observe or cancel its requests.

A request starts as `pending`. The current device custodian can choose `approved` or `rejected` after signing in to the console. The caller can revoke a pending or approved request with the revoke scope. The custodian can also revoke an approval. Approval records consent to continue the conversation. A person starts any subsequent remote session separately through the native QuietDesk flow, where the existing participant approval and OS permissions apply. The integration API returns no session handles, invite codes, connection details, or OS permissions. The [RWP-88 signed assistance host](assist-brand-sdk.md) remains available for native presentation, observation and end actions.

A same-key retry with the same reason returns the same receipt, including after a decision. Reusing the idempotency key with a different reason returns HTTP 409. A repeated revoke succeeds without creating another audit event. The other terminal state transitions return 409. Event records for issuance, revocation, creation and human decisions appear in the tenant's existing RWP-51 audit, with actor, result, timestamp and correlation ID. Polling reads generate no audit events.

A credential can run for 1–60 minutes. Requests expire with it. QuietDesk returns 403 for a wrong scope, wrong credential tenant or device, expired or revoked authorization. A missing request or a request belonging to another credential returns 404 when the credential can otherwise access the route. Invalid payloads return 400. A tenant can retain ten unexpired credentials, including explicitly revoked credentials. Each credential can create 32 distinct requests. Existing server retention removes expired credentials and their requests. Detaching or releasing a device invalidates the credential and removes its requests. Backup restore clears integration credentials and requests in the restored database. Reissue credentials after restoring. Tenant audit events follow the existing audit retention policy.

These endpoints are additive to the existing v1 account API. Earlier servers return `404 not_found` for the integration paths. The SDK treats that as an unavailable operation and leaves the existing account and native assistance protocols in place. Clients should ignore additive response fields and present unrecognized states without assuming approval. Roll back by revoking active integration credentials and routing integrations away from these endpoints. If a database downgrade is required, follow the normal restore procedure with the pre-upgrade snapshot from schema 38.

## Disposable example

Register two fictional accounts on a disposable loopback deployment, assign a synthetic managed device to the fictional organization, and issue a temporary credential. Use only the scopes required by each step. The launcher prompts for the secret or reads `QUIETDESK_DEMO_TOKEN` from its environment. Send no real identifiers or data to this fixture.

```sh
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" device
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" submit "$MUTATION"
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" status "$REQUEST"
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" revoke "$REQUEST"
```

Use a fresh canonical UUID for `MUTATION` and the returned receipt ID for `REQUEST`. Between submit and status, sign in as the device custodian to review the request. Use the same mutation ID for a transport retry. For a production integration, the Python standard-library client in `examples/integration-v1/quietdesk_v1.py` also accepts HTTPS origins and refuses redirects.

The offline assistant example offers a suggestion from one explicitly selected fictional observation. It accepts only two local fixtures, makes no network calls and uses no terminal or device tools. The operator may decline the proposed summary or confirm writing it to a fictional ticket in memory. The same consent step can be used by an integrator before copying a summary into their ticketing system.

```sh
python3 examples/integration-v1/assistant_demo.py --allow-fixture stale-heartbeat
```

## Vendor image enhancement

The repository provides no vendor-labelled AI enhancement candidate for this feature. Accuracy and switching behavior therefore remain unverified. A candidate can be evaluated offline using a fixed synthetic desktop with small text, interface controls and fine details. Compare the same frames with the option disabled and enabled, reviewing text legibility, invented glyphs, outlines, pattern artifacts and whether disabling restores baseline output. This API adds no enhancement setting or image data path.
