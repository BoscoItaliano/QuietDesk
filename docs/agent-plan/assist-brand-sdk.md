# Signed assistance instances and portable host SDKs

The macOS portable assistance package uses the existing temporary guest, approval panel and relay lease. A branded package fixes the account HTTPS origin, server ID and organization UUID. On a shared server, the technician's account must belong to that organization at claim time and for every live renewal. The service supplies the organization and technician names shown in the approval panel. Membership loss revokes the invitation. The panel retains the live sharing status, local refusal and immediate local end action.

Use the server with the scoped assistance capability enabled and deploy the portable package through the managed distribution process. The brand manifest contains no enrollment credential. Existing RWP-53 managed enrollment delivery and receipts stay independent of the portable guest.

## Prepare a package

Create a manifest payload in UTF-8 JSON with these v1 fields.

| Field | Value |
|---|---|
| `version` | `1` |
| `organizationId` | Lowercase organization UUID from the target account service |
| `serverId` | The lowercase 32-digit server ID from `/api/v1/server/info` |
| `origin` | Target HTTPS origin without a path, query or credentials |
| `name` | Brand label, up to 48 characters |
| `supportURL` | Optional HTTPS support link |
| `logoPNG` | Optional Base64 PNG, up to 256 × 256 pixels and 24 KiB |
| `profile` | `view-only` or `view-and-control`. Control still requires the local button and OS permission |
| `expiresAt` | Unix seconds after which the package refuses assistance |

Sign the exact payload bytes with an Ed25519 release key using a separate, offline signing step. The envelope is a JSON object with standard Base64 strings `payload` and `signature`. Prepare a distinct trust JSON object with `organizationId` and `publicKey` as standard Base64 of the raw 32-byte Ed25519 public key. Keep the private signing key outside build inputs. The package builder embeds the trust object in the executable and seals the manifest as a resource. The application rejects a missing, changed, expired or mismatched manifest for a branded executable. Send both organizations through the build independently, using unique bundle IDs.

```sh
QUIETDESK_ASSIST_BRAND_MANIFEST=/absolute/path/to/signed-envelope.json \
QUIETDESK_ASSIST_BRAND_TRUST=/absolute/path/to/organization-trust.json \
QUIETDESK_ASSIST_BUNDLE_ID=com.example.support.assist \
QUIETDESK_ASSIST_SIGNING_IDENTITY='Your distribution identity' \
bash scripts/build-mac-assist.sh
```

The build checks the manifest, package signature, both macOS architectures and ZIP integrity. Use your normal distribution signing and notarization workflow for production. The standard build without these variables retains manual server entry and interoperates with legacy temporary-assistance servers. A branded build requires the updated service. Roll back a branded deployment by removing its portable app and distributing a previously approved package with a still-valid manifest. For a compromised manifest key, replace the trusted public key in a newly signed app. Disable temporary assistance on the server to recall active sessions while replacing affected packages.

## Build the Windows portable package

Use the same signed v1 envelope and per-organization trust JSON. Build each organization into a separate output directory. Distribute the archive as a unit and start `QuietDeskAssist.exe` from the extracted directory.

```sh
QUIETDESK_ASSIST_BRAND_MANIFEST=/absolute/path/to/signed-envelope.json \
QUIETDESK_ASSIST_BRAND_TRUST=/absolute/path/to/organization-trust.json \
QUIETDESK_WINDOWS_ASSIST_DIST_DIR=/absolute/path/to/brand-output \
bash scripts/build-windows-assist.sh x64
```

The packager stages the exact signed envelope and the two public trust fields after checking the signature, organization, expiry, URL and profile. It uses the same verifier as the Windows application. A failed preflight preserves the previously built ZIP. The executable embeds the public trust root and the expected envelope. At startup it verifies the adjacent `assist-brand.json` and checks that it belongs to this package.

The signed brand name appears in the title and on the panel. While idle, the user can explicitly open the optional signed HTTPS `supportURL`. Windows validates the optional `logoPNG` metadata. The HTTPS service is fixed. The service-reported organization and technician appear in separate scrollable, read-only fields. The sharing status and local stop button have their own space. `view-only` omits the input control action and rejects input permission changes in the session. Invitations and approval require local actions in the portable panel. Release distribution should preserve the provenance of both executables and the manifest.

Build without either brand variable to produce the standard portable guest. Its server field remains editable and works with services that support temporary assistance without organization scoping. Run the branded archive against the target service before distribution.

## Embed the macOS host SDK

Trust the provenance of the installed app and supply its bundle URL to `AssistanceHost`. The macOS Swift package product `QuietDeskAssistSDK` exposes version 1 and three typed calls.

- `present()` foregrounds the native panel. Starting assistance and granting consent both require an action in that panel.
- `status()` returns the current local invitation state. The host can observe denial, expiry, revocation and disconnection without receiving the code, access token or relay credentials. A newer state in the v1 contract appears as `unknown`.
- `end()` requests immediate local teardown. The existing guest close flow reports closure to the server, with its existing lease bounding an interrupted connection. Closing the host pipe also requests teardown. Once the app exits, the host reports `closed`.

The v1 mode uses a private pipe owned by the launching process. Installations predating the SDK can still run normally and the SDK rejects an app without the v1 declaration before launching it in host mode. v1's launch flag and calls must remain available to v1 hosts if a later contract is added.

Run the example with the path to an isolated installed assistance app.

```sh
swift run --package-path examples/assist-host assist-host /path/to/QuietDeskAssist.app
```

Branded portable guests use the existing temporary-assistance viewers. Validate production distribution identity, operating system permissions, and the target technician/client combination before rolling out.

For the Windows API and example, see the [Windows host SDK guide](windows-assist-host-sdk.md).
