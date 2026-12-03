# RWP-68 localization acceptance

## Language selection

- Windows uses Settings → Privacy → Language. The app reads the Windows display language when System language is selected. Changes take effect at the next launch. Simplified Chinese is the compatibility fallback.
- Android uses Settings → Language. Android 13 and later also expose the choice through system per-app language settings. Android 10–12 store the explicit choice in app preferences. A qualified Chinese resource table keeps an explicit Chinese choice ahead of the secondary English locale. The unqualified table preserves the Simplified Chinese fallback.
- The browser controller stores its choice on the controller origin. It follows the browser’s preferred languages by default and uses English when the list contains no supported language. Change the setting before pairing. The account browser directory uses its page-level selector and preserves it across ticket issue and revocation. Its automatic fallback is Simplified Chinese.

## Evidence

| Surface | Isolated verification | Evidence |
| --- | --- | --- |
| Web account directory | Current Go server fixtures covered ticket issue, revocation, a locale override and a weighted browser preference. The template preserved an escaped mixed-script device name. | `outputs/rwp68/server.log` |
| Browser controller | Headless Chrome 158 and Playwright WebKit 27.2 connected to the synthetic native host and decoded H.264 over TURN. Chrome exercised pending viewing, both languages, refusal before viewing, keyboard end and focus return. A 320 px viewport used 200% text scaling, forced colors and expanded Chinese button text. | `outputs/rwp68/browser.log` |
| Windows workspace | The x64 and ARM64 build and ZIP integrity checks passed. The x64 Win32 workspace opened under isolated Wine at 192 DPI in both languages. The fixture checked the native names and tab stops for Connect, Start sharing and the control checkbox, including its multiline style. The Rust core suite verified the existing wire and refusal behavior. | `outputs/rwp68/windows-packages.log`, `outputs/rwp68/final-check.log`, `outputs/rwp68/wine-locale.log`, `outputs/rwp68/interop-final.log` |
| Android | Local test-signing produced an arm64 APK with a separate app ID. AAPT and Java 17 compiled the locale resources. An isolated Android 15 arm64 AVD at 320 × 640 and font scale 2.0 exercised the app’s locale selector, both language variants of host approval refusal and stop sharing, the MediaProjection permission refusal, and both languages of the controller’s comparison, authenticated denial, and return path. The Chinese controller reopened the device record created in English. The host fixture preserved a mixed-script device name. | `outputs/rwp68/android-build.log`, `outputs/rwp68/android-apk-verify.log`, `outputs/rwp68/android-ui.log` |
| Session tools | The existing session tools check passed 14 cases. | `outputs/rwp68/session-tools.log` |

## Remaining acceptance

Windows Narrator and real Windows hosts are pending. Wine coverage includes workspace labels and tab-stop styles. Confirmation dialogs still need a screen-reader run. Dedicated temporary-assistance tools and non-core settings can still show legacy copy. Physical Android clients, full bilingual remote desktop sessions and older Android versions remain pending. The Android emulator checks inspect accessibility nodes. TalkBack spoken output remains pending. The browser tests used automation accessibility roles and Playwright’s engines. VoiceOver, NVDA, installed Safari, and end-to-end assistive-technology reading order remain pending.

## Rollback

Select System language on each client to remove the explicit preference. For a source rollback, revert the Android change before reverting the Windows change because Android uses the core access error codes introduced with Windows. The Web commit can be reverted independently. Existing records, device names, and wire payloads retain their formats.
