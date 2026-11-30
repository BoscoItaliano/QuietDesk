import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "package-server.py"
sys.path.insert(0, str(SCRIPT.parent))
spec = importlib.util.spec_from_file_location("package_server", SCRIPT)
package_server = importlib.util.module_from_spec(spec)
spec.loader.exec_module(package_server)


class ServerPackageTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.output = self.root / "output"
        self.output.mkdir()
        subprocess.run(["git", "-C", str(self.root), "init", "-q"], check=True)
        subprocess.run(["git", "-C", str(self.root), "-c", "user.name=Fixture",
                        "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-qm", "fixture"],
                       check=True)
        for path in package_server.DEPLOYMENT.values():
            member = self.root / path
            member.parent.mkdir(parents=True, exist_ok=True)
            member.write_text(member.name)
        (self.root / "server/deploy/linux/private.pem").write_text("local-only test data")
        self.binaries = {}
        for architecture, machine in package_server.MACHINES.items():
            header = bytearray(64)
            header[:7] = b"\x7fELF\x02\x01\x01"
            header[18:20] = machine.to_bytes(2, "little")
            self.binaries[architecture] = self.output / f"quietdesk-server-linux-{architecture}"
            self.binaries[architecture].write_bytes(header)

    def test_each_archive_contains_an_executable_and_checksum_manifest(self):
        amd64, arm64, checksum = package_server.package(self.root, self.output, "0.9.1", "go test toolchain")
        self.assertEqual(checksum.name, "SHA256SUMS-0.9.1-Server.txt")
        for architecture, archive in (("amd64", amd64), ("arm64", arm64)):
            digest = hashlib.sha256(archive.read_bytes()).hexdigest()
            self.assertIn(f"{digest}  {archive.name}", checksum.read_text().splitlines())
            prefix = archive.name.removesuffix(".tar.gz")
            with tarfile.open(archive) as contents:
                paths = {member.name for member in contents if member.isfile()}
                required = {"quietdesk-server", "quietdesk-server.service", "quietdesk-server.env.example", "README.md", "LICENSE"}
                self.assertEqual(paths, {f"{prefix}/{name}" for name in required | {"manifest.json"}})
                self.assertEqual(contents.getmember(f"{prefix}/quietdesk-server").mode, 0o755)
                manifest = json.load(contents.extractfile(f"{prefix}/manifest.json"))
                self.assertEqual(manifest["architecture"], architecture)
                self.assertEqual(manifest["version"], "0.9.1")
                self.assertTrue(manifest["revision"])
                for name in required:
                    self.assertEqual(manifest["sha256"][name], hashlib.sha256(
                        contents.extractfile(f"{prefix}/{name}").read()).hexdigest())

    def test_rejects_an_executable_for_the_wrong_architecture(self):
        self.binaries["amd64"].write_bytes(self.binaries["arm64"].read_bytes())
        with self.assertRaisesRegex(ValueError, "linux/amd64"):
            package_server.package(self.root, self.output, "0.9.1", "go test toolchain")
