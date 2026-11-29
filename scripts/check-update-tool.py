#!/usr/bin/env python3
"""Exercise update publishing with disposable keys and synthetic metadata only."""

import argparse
import base64
import json
import os
from pathlib import Path
import plistlib
import stat
import subprocess
import tempfile


def check(tool, work):
    work.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="quietdesk-update-key-") as keys_directory, tempfile.TemporaryDirectory(prefix="fixtures-", dir=work) as fixture_directory:
        keys = Path(keys_directory)
        fixture = Path(fixture_directory)
        known_secrets = []

        def run(*arguments, secret=None, succeeds=True):
            environment = dict(os.environ)
            environment.pop("QUIETDESK_UPDATE_SIGNING_KEY", None)
            if secret is not None:
                environment["QUIETDESK_UPDATE_SIGNING_KEY"] = secret
            result = subprocess.run([str(tool), *map(str, arguments)], capture_output=True, text=True, env=environment)
            output = result.stdout + result.stderr
            if any(value in output for value in known_secrets):
                raise AssertionError("Tool exposed a signing key")
            if (result.returncode == 0) != succeeds:
                raise AssertionError(f"Unexpected exit status for {arguments[0]}: {output}")
            return result.stdout

        public_keys = []
        for name in ("signing", "wrong"):
            path = keys / name
            output = run("generate-key", "--out", path)
            public_keys.append(json.loads(output))
            if stat.S_IMODE(path.stat().st_mode) != 0o600:
                raise AssertionError("Generated private key permissions are not 0600")
            known_secrets.append(path.read_text().strip())
            if known_secrets[-1] in output or set(public_keys[-1]) != {"id", "key"}:
                raise AssertionError("Key generation output was not limited to the public key and ID")
        root = Path(__file__).resolve().parents[1]
        rejected_path = root / "work" / "rejected-update-key"
        run("generate-key", "--out", rejected_path, succeeds=False)
        if rejected_path.exists():
            raise AssertionError("Generated a private key inside the repository")
        config = fixture / "feed.json"
        config.write_text(json.dumps({"publicKeys": []}))
        run("check-key", "--config", config)
        config.write_text(json.dumps({"publicKeys": [public_keys[0]]}))
        run("check-key", "--config", config, succeeds=False)
        run("check-key", "--config", config, secret=known_secrets[1], succeeds=False)
        run("check-key", "--config", config, secret=known_secrets[0])
        app = fixture / "QuietDesk.app"
        (app / "Contents").mkdir(parents=True)
        metadata = {"CFBundleIdentifier": "local.quietdesk.checks.updater", "CFBundleShortVersionString": "0.8.0",
                    "CFBundleVersion": "31", "LSMinimumSystemVersion": "14.0", "QuietDeskBuildRevision": "",
                    "QuietDeskUpdateFeedURL": "http://127.0.0.1:1/QuietDesk-update.json", "QuietDeskUpdatePublicKeys": [public_keys[0]]}
        plist = app / "Contents/Info.plist"
        plist.write_bytes(plistlib.dumps(metadata))
        archive = fixture / "QuietDesk-0.8.0-macOS-universal.zip"
        archive.write_bytes(b"Synthetic archive bytes for release-signing checks\n")
        notes = fixture / "notes.txt"
        notes.write_text("说" * 4_100)
        manifest = fixture / "QuietDesk-update.json"
        run("sign", "--app", app, "--archive", archive, "--tag", "v0.8.0", "--repository", "nXiaoK/QuietDesk",
            "--notes-file", notes, "--out", manifest, secret=known_secrets[0])
        verify_arguments = ("verify", "--app", app, "--archive", archive, "--manifest", manifest)
        run(*verify_arguments)
        original = manifest.read_bytes()
        envelope = json.loads(original)
        payload = json.loads(base64.b64decode(envelope["payload"]))
        if len(payload["notes"]) != 4_000:
            raise AssertionError("Release notes were not limited to 4000 characters")
        payload["build"] += 1
        envelope["payload"] = base64.b64encode(json.dumps(payload).encode()).decode()
        manifest.write_text(json.dumps(envelope))
        run(*verify_arguments, succeeds=False)
        manifest.write_bytes(original)
        archive.write_bytes(archive.read_bytes() + b"tampered")
        run(*verify_arguments, succeeds=False)
        archive.write_bytes(b"Synthetic archive bytes for release-signing checks\n")
        metadata["CFBundleVersion"] = "32"
        plist.write_bytes(plistlib.dumps(metadata))
        run(*verify_arguments, succeeds=False)

        win_config = fixture / "win-feed.json"
        win_config.write_text(
            json.dumps(
                {
                    "feedURL": "https://github.com/nXiaoK/QuietDesk/releases/latest/download/QuietDesk-update.json",
                    "publicKeys": [public_keys[0]],
                }
            )
        )
        x64_zip = fixture / "QuietDesk-0.8.0-Windows-x64.zip"
        x64_setup = fixture / "QuietDesk-0.8.0-Windows-x64-Setup.exe"
        arm64_zip = fixture / "QuietDesk-0.8.0-Windows-arm64.zip"
        arm64_setup = fixture / "QuietDesk-0.8.0-Windows-arm64-Setup.exe"
        x64_zip.write_bytes(b"Synthetic Windows x64 portable zip\n")
        x64_setup.write_bytes(b"Synthetic Windows x64 setup exe\n")
        arm64_zip.write_bytes(b"Synthetic Windows arm64 portable zip\n")
        arm64_setup.write_bytes(b"Synthetic Windows arm64 setup exe\n")
        win_manifest = fixture / "QuietDesk-windows-update.json"
        run(
            "sign-windows",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--revision", "a" * 40,
            "--tag", "v0.8.0",
            "--repository", "nXiaoK/QuietDesk",
            "--x64-zip", x64_zip,
            "--x64-installer", x64_setup,
            "--arm64-zip", arm64_zip,
            "--arm64-installer", arm64_setup,
            "--notes-file", notes,
            "--out", win_manifest,
            secret=known_secrets[0],
        )
        win_verify = (
            "verify-windows",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--revision", "a" * 40,
            "--repository", "nXiaoK/QuietDesk",
            "--x64-zip", x64_zip,
            "--x64-installer", x64_setup,
            "--arm64-zip", arm64_zip,
            "--arm64-installer", arm64_setup,
            "--manifest", win_manifest,
        )
        run(*win_verify)
        # Missing installer when --require-installers defaults to true must fail.
        run(
            "sign-windows",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--tag", "v0.8.0",
            "--repository", "nXiaoK/QuietDesk",
            "--x64-zip", x64_zip,
            "--arm64-zip", arm64_zip,
            "--out", fixture / "rejected-win.json",
            secret=known_secrets[0],
            succeeds=False,
        )
        arm64_setup.write_bytes(arm64_setup.read_bytes() + b"tampered")
        run(*win_verify, succeeds=False)

        ios_ipa = fixture / "QuietDesk-0.8.0-iOS-unsigned.ipa"
        ios_ipa.write_bytes(b"PK\x03\x04Synthetic iOS unsigned IPA\n")
        ios_manifest = fixture / "QuietDesk-ios-update.json"
        run(
            "sign-ios",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--revision", "b" * 40,
            "--tag", "v0.8.0",
            "--repository", "nXiaoK/QuietDesk",
            "--ipa", ios_ipa,
            "--notes-file", notes,
            "--out", ios_manifest,
            secret=known_secrets[0],
        )
        ios_verify = (
            "verify-ios",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--repository", "nXiaoK/QuietDesk",
            "--ipa", ios_ipa,
            "--manifest", ios_manifest,
        )
        run(*ios_verify)

        and_arm64 = fixture / "QuietDesk-0.8.0-Android-arm64-v8a.apk"
        and_uni = fixture / "QuietDesk-0.8.0-Android-universal.apk"
        and_arm64.write_bytes(b"PK\x03\x04Synthetic Android arm64 APK\n")
        and_uni.write_bytes(b"PK\x03\x04Synthetic Android universal APK\n")
        and_manifest = fixture / "QuietDesk-android-update.json"
        run(
            "sign-android",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--revision", "c" * 40,
            "--tag", "v0.8.0",
            "--repository", "nXiaoK/QuietDesk",
            "--arm64-apk", and_arm64,
            "--universal-apk", and_uni,
            "--notes-file", notes,
            "--out", and_manifest,
            secret=known_secrets[0],
        )
        and_verify = (
            "verify-android",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--repository", "nXiaoK/QuietDesk",
            "--arm64-apk", and_arm64,
            "--universal-apk", and_uni,
            "--manifest", and_manifest,
        )
        run(*and_verify)
        # Cross-OS domain separation: iOS manifest must fail verify-android and vice versa.
        run(
            "verify-android",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--repository", "nXiaoK/QuietDesk",
            "--arm64-apk", and_arm64,
            "--universal-apk", and_uni,
            "--manifest", ios_manifest,
            succeeds=False,
        )
        run(
            "verify-ios",
            "--config", win_config,
            "--version", "0.8.0",
            "--build", "31",
            "--repository", "nXiaoK/QuietDesk",
            "--ipa", ios_ipa,
            "--manifest", and_manifest,
            succeeds=False,
        )
        and_arm64.write_bytes(and_arm64.read_bytes() + b"tampered")
        run(*and_verify, succeeds=False)
    print("Update publishing checks passed (temporary keys, synthetic metadata).")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tool", type=Path, required=True)
    parser.add_argument("--work", type=Path, required=True)
    arguments = parser.parse_args()
    check(arguments.tool.resolve(), arguments.work.resolve())


if __name__ == "__main__":
    main()
