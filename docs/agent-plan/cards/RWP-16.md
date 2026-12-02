# RWP-16 Authenticode、macOS 公证与交付身份

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　发行 agent。**前置**　[RWP-03](RWP-03.md)。

**仓库入口**　`scripts/package-windows-installer.py`、`scripts/sign.sh`、`build-app.sh`、`.github/workflows/release.yml`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分应用/安装器/驱动列出签名主体、签名顺序和时间戳；macOS 核对 Universal、嵌套签名、公证/装订、指定要求。
2. 测试签名与发布身份隔离。

## 专项验收

1. 用系统验证器检查干净 VM 上的安装、升级和篡改拒绝。
2. 无真实发布身份时交付接入和缺项，SmartScreen 信誉、驱动签名及 TCC 连续性分别记录。

**回归起点**　`scripts/tests/test_windows_package.py`、`scripts/tests/test_package.py`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Distribution configuration

| Asset | Publisher and signing order | Release condition |
| --- | --- | --- |
| Windows standard x64/ARM64 Setup and portable ZIP | The selected Windows store certificate signs the versioned app first. Inno Setup signs the uninstaller and Setup with the same leaf. The portable ZIP contains the same signed app. Each signature uses SHA-256 and an RFC 3161 timestamp. | Standard names and update assets apply in both configurations. Without a signing runner, the workflow builds the existing unsigned packages. |
| Windows managed x64/ARM64 Setup | The selected leaf signs the versioned app and service before Inno signs the uninstaller and Setup. The installer retains its distinct product identity and administrative installation. | Published after signing and verification on the selected signing runner. The existing local managed signing flags also work independently. |
| Windows Assist x64/ARM64 ZIP | The selected leaf signs the Assist app and console helper before ZIP creation. | Published after both payloads verify for the target architecture. |
| macOS main and Assist Universal ZIP, main Universal DMG | Developer ID Application signs each nested helper before its bundle with hardened runtime and secure timestamps. A successful notarization is followed by stapling the app and creating the download ZIP. The signed DMG is submitted and stapled separately. | Published after the leaf, Apple requirements, both slices, timestamps, tickets and system assessments verify. The standalone main app uses manual updates. |
| Existing macOS Universal ZIP, DMG and source ZIP | The original build, signer selection, first-install helper and update feed apply. The source ZIP contains tracked source and release metadata. | Available through the original release path. |

For Windows, leave `QUIETDESK_WINDOWS_SIGNING_RUNNER` unset to use the default hosted runner. Enable it with a label unique to a dedicated, clean Windows x64 signing runner restricted to the release job. Provision Git, GitHub CLI, Python, Inno Setup 6 and the Windows SDK. Set `QUIETDESK_WINDOWS_SIGNTOOL` to the SDK executable path, `QUIETDESK_WINDOWS_SIGNER` to the CurrentUser certificate thumbprint, and `QUIETDESK_WINDOWS_TIMESTAMP_URL` to an HTTPS RFC 3161 endpoint. Provision the publicly trusted certificate and its signing provider outside this repository. The signing runner needs the provider and timestamp endpoint online and standard Windows trust roots. Set up the runner with an isolated install account and a fresh workspace. [Microsoft SignTool](https://learn.microsoft.com/en-us/windows/win32/seccrypto/signtool)

For macOS, set `QUIETDESK_MACOS_NOTARIZE=true` to opt in. The release job expects `QUIETDESK_DEVELOPER_ID_P12_BASE64` and `QUIETDESK_DEVELOPER_ID_P12_PASSWORD` in repository secrets and the exact 40-digit leaf fingerprint in `QUIETDESK_DEVELOPER_ID_LEAF_SHA1`. Supply a team App Store Connect API key in `QUIETDESK_NOTARY_KEY_BASE64` and set `QUIETDESK_NOTARY_KEY_ID` and `QUIETDESK_NOTARY_ISSUER`. Allow outbound Apple signing and notarization endpoints. Budget for Apple Developer Program membership and the extra build, signing and notarization time. [Apple enrollment](https://developer.apple.com/programs/enroll/) · [Apple notarization workflow](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow/)

An enabled signing path stops publication if its configuration, signing or verification fails. Fix the signing provider, credentials or timestamp service and rerun the affected job. The Apple submission ID is available in the log for diagnosing a timeout or rejection. To return to the baseline release path, disable the corresponding opt-in and start a new workflow before publication. If an earlier attempt uploaded an incomplete draft, review its assets before resuming or replacing that draft.

## Acceptance boundaries

- **Code signing** uses platform trust, the configured leaf and signatures over final payloads. Validate first install, signed upgrade and tamper refusal on clean Windows x64/ARM64 and macOS Apple silicon/Intel systems before enabling the production paths. Local test fixtures cover packaging failure and retry. The macOS fixture also uses the native verifier for ad hoc identity and tampered code.
- **Windows embedded Tailnet helper** is part of the signed main executable at distribution time. The runtime-extracted helper has no independent Authenticode signature. Validate its execution separately on systems with application-control policies.
- **Update manifest signing** continues to use its existing key and covers the final default distribution bytes. The Developer ID assets have separate names and checksums.
- **Driver signing** requires a separate Microsoft Hardware Dev Center and the applicable attestation or WHCP route when a driver is introduced. The managed installer packages a user-mode service. [Microsoft driver signing requirements](https://learn.microsoft.com/en-us/windows-hardware/drivers/dashboard/code-signing-reqs)
- **SmartScreen** is a reputation check on downloaded Windows files and publisher history. Measure it independently with public downloads after the real identity is provisioned. [Microsoft SmartScreen reputation](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation)
- **TCC** continuity requires testing real signed upgrades with previously granted permissions. Compare the designated requirements across builds and across a manual switch to Developer ID. The new signer may require fresh permissions.
