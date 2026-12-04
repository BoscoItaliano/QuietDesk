import subprocess
import tempfile
import unittest
from pathlib import Path


BUILD_SCRIPT = Path(__file__).resolve().parents[1] / "build-android.sh"


class AndroidPackageTests(unittest.TestCase):
    def test_verified_apk_signer_is_pinned_across_build_tools_versions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            verifier = root / "apksigner"
            verifier.write_text('#!/bin/sh\ncat "$3"\n')
            verifier.chmod(0o755)
            transcript = root / "signatures"
            signer = "ab" * 32
            stamp = "cd" * 32

            def verify(output, expected):
                transcript.write_text(output)
                return subprocess.run(
                    ["bash", "-c", 'source "$1"; verify_apk_signature "$2" "$3" "$4"',
                     "check", str(BUILD_SCRIPT), str(verifier), str(transcript), expected],
                    capture_output=True,
                ).returncode

            for label in ("Signer #1", "V3.0 Signer:"):
                with self.subTest(label=label):
                    output = (f"{label} certificate SHA-256 digest: {signer}\n"
                              f"{label} public key SHA-256 digest: {stamp}\n"
                              f"Source Stamp Signer certificate SHA-256 digest: {stamp}\n")
                    self.assertEqual(verify(output, signer), 0)
                    self.assertNotEqual(verify(output, stamp), 0)
                    self.assertNotEqual(verify(output + f"Signer #2 certificate SHA-256 digest: {stamp}\n", signer), 0)

            verifier.write_text('#!/bin/sh\ncat "$3"\nexit 1\n')
            self.assertNotEqual(verify(output, signer), 0)
