import hashlib
import importlib.util
from pathlib import Path
import re
import stat
import struct
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
import zipfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
SCRIPT = ROOT / "scripts" / "package-windows-installer.py"
spec = importlib.util.spec_from_file_location("package_windows_installer", SCRIPT)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def synthetic_pe(machine: int, subsystem: int = 2, pe32_plus: bool = True) -> bytes:
    mz = bytearray(0x80)
    mz[:2] = b"MZ"
    struct.pack_into("<I", mz, 0x3C, 0x80)
    coff = struct.pack("<HHIIIHH", machine, 1, 0, 0, 0, 0xF0 if pe32_plus else 0xE0, 0x0022)
    opt = bytearray(0xF0 if pe32_plus else 0xE0)
    struct.pack_into("<H", opt, 0, 0x20B if pe32_plus else 0x10B)
    struct.pack_into("<H", opt, 68, subsystem)
    return bytes(mz) + b"PE\x00\x00" + coff + bytes(opt) + b"\x00" * 64


class WindowsReleasePathTests(unittest.TestCase):
    def run_paths(self, directory, command):
        # Load only the packaging helpers, without installing cross-compilers.
        script = (ROOT / "scripts/windows-toolchain.sh").read_text()
        helpers = script[script.index("quietdesk_windows_arm64_unwind() {"):]
        return subprocess.run(["bash", "-eu", "-c", helpers + "\n" + command],
                              cwd=directory, capture_output=True, text=True)

    def test_arm64_maps_only_the_pinned_assertion_in_a_private_linker_input(self):
        with tempfile.TemporaryDirectory() as tmp:
            source = Path(tmp) / "aarch64-w64-mingw32/lib/libunwind.a"
            source.parent.mkdir(parents=True)
            original = b"/Users/runner/work/llvm-mingw/llvm-mingw/"
            mapped = b"/build/quietdesk/lib/llvm-mingw-20261104/"
            suffix = b"llvm-project/libunwind/src/Registers.hpp\0trailer"
            data = b"header\0" + original + suffix
            source.write_bytes(data)
            result = self.run_paths(tmp, """
                toolchain_directory="$PWD"
                toolchain_release=20261104
                CARGO_TARGET_DIR="$PWD/target"
                quietdesk_windows_release_paths arm64
                echo "${CARGO_TARGET_AARCH64_PC_WINDOWS_GNULLVM_RUSTFLAGS##* -Lnative=}"
            """)
            self.assertEqual(result.returncode, 0, result.stderr)
            linked = Path(result.stdout.strip()) / source.name
            self.assertEqual(source.read_bytes(), data)
            self.assertEqual(linked.read_bytes(), b"header\0" + mapped + suffix)
            self.assertEqual(linked.stat().st_size, len(data))

    def test_other_runner_and_local_paths_still_block_release(self):
        with tempfile.TemporaryDirectory() as tmp:
            exe = Path(tmp) / "QuietDesk.exe"
            for root in ("/Users/runner/work/QuietDesk", str(Path(tmp).resolve())):
                for codec in ("utf-8", "utf-16le"):
                    with self.subTest(root=root, codec=codec):
                        exe.write_bytes((root + "/source.rs").encode(codec))
                        result = self.run_paths(tmp, "quietdesk_verify_windows_paths QuietDesk.exe")
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn("contains a local build path", result.stderr)


class WindowsInstallerPackagingTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.work = Path(self.temporary.name)

    def tearDown(self):
        self.temporary.cleanup()

    def make_portable_zip(self, dist_dir: Path, version: str, arch: str, exe_bytes: bytes):
        dist_dir.mkdir(parents=True, exist_ok=True)
        zip_path = dist_dir / f"QuietDesk-{version}-Windows-{arch}.zip"
        with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            archive.writestr("QuietDesk.exe", exe_bytes)
            archive.writestr("LICENSE", "MIT\n")
            archive.writestr("THIRD-PARTY-OPUS.txt", "Opus\n")
        return zip_path

    def make_fake_iscc(self, stub_machine: int = 0x014C) -> Path:
        script = self.work / "fake-iscc.py"
        stub_hex = synthetic_pe(stub_machine, subsystem=2, pe32_plus=False).hex()
        script.write_text(
            "#!/usr/bin/env python3\n"
            "import hashlib, pathlib, sys\n"
            "defines = {}\n"
            "for arg in sys.argv[1:]:\n"
            "    if arg.startswith('/D') and '=' in arg:\n"
            "        k, v = arg[2:].split('=', 1)\n"
            "        defines[k] = v\n"
            "assert pathlib.Path(defines['BinaryPath']).is_file()\n"
            "suffix = '-Managed' if 'ManagedServicePath' in defines else ''\n"
            "if suffix:\n"
            "    assert defines['ManagedPublisher'] == 'A' * 40\n"
            "    for path, digest in [('BinaryPath', 'ManagedAppHash'), ('ManagedServicePath', 'ManagedServiceHash'), ('ManagedMachinePath', 'ManagedMachineHash')]:\n"
            "        assert hashlib.sha256(pathlib.Path(defines[path]).read_bytes()).hexdigest() == defines[digest]\n"
            "    assert any(arg.startswith('/Smanaged=') for arg in sys.argv[1:])\n"
            "out = pathlib.Path(defines['OutputDir']) / f\"QuietDesk-{defines['MyAppVersion']}-Windows-{defines['TargetArch']}{suffix}-Setup.exe\"\n"
            f"out.write_bytes(bytes.fromhex('{stub_hex}'))\n",
            encoding="utf-8",
        )
        script.chmod(script.stat().st_mode | stat.S_IXUSR)
        return script

    def test_inno_script_has_utf8_bom_and_both_architectures(self):
        iss = ROOT / "windows" / "installer" / "QuietDesk.iss"
        raw = iss.read_bytes()
        self.assertTrue(raw.startswith(b"\xef\xbb\xbf"))
        text = raw.decode("utf-8-sig")
        self.assertIn('TargetArch == "arm64"', text)
        self.assertIn("ArchitecturesInstallIn64BitMode=arm64", text)
        self.assertIn("ArchitecturesInstallIn64BitMode=x64compatible", text)
        self.assertIn("PrivilegesRequired=lowest", text)
        self.assertIn('Name: "desktopicon"', text)
        self.assertIn('Name: "autostart"', text)
        self.assertIn('ValueData: """{app}\\QuietDesk.exe"" --background"; Check: EnableAutostart', text)
        self.assertIn('if WizardSilent and not ExplicitTasks then', text)
        self.assertIn('(CurUninstallStep = usUninstall) and OwnsStartup', text)
        self.assertIn("RegQueryStringValue(HKCU, UserRunKey, 'QuietDesk', StartupCommand)", text)
        self.assertIn('CompareText(StartupCommand, ExpandConstant(\'"{app}\\QuietDesk-Managed.exe" --background\')) = 0', text)
        self.assertIn("RegDeleteValue(HKCU, UserRunKey, 'QuietDesk')", text)
        self.assertIn('Filename: "{app}\\QuietDesk.exe"; Description: "立即启动 QuietDesk"; Flags: nowait postinstall shellexec skipifsilent', text)

    def test_ordinary_setup_has_no_local_const_or_type_sections(self):
        script = (ROOT / "windows/installer/QuietDesk.iss").read_text(encoding="utf-8-sig")
        ordinary = script.split("[Code]", 2)[1]
        routines = re.split(r"(?im)^[ \t]*(?=(?:function|procedure)\b)", ordinary)[1:]
        self.assertTrue(routines)
        for routine in routines:
            declarations = re.split(r"(?im)^[ \t]*begin\b", routine, maxsplit=1)[0]
            with self.subTest(routine=routine.splitlines()[0]):
                self.assertNotRegex(declarations, r"(?im)^[ \t]*(?:const|type)[ \t]*$")

    def test_ordinary_setup_scopes_unattended_service_to_the_all_users_image(self):
        script = (ROOT / "windows/installer/QuietDesk.iss").read_text(encoding="utf-8-sig")
        ordinary = script.split("[Code]", 2)[1]
        owner = ordinary.split("function OwnsBootService", 1)[1].split("function ChangeBootService", 1)[0]
        self.assertIn("not IsAdminInstallMode", owner)
        self.assertIn(r"{commonpf}\QuietDesk\QuietDesk.exe", owner)
        self.assertIn(r"Services\QuietDeskUnattended', 'ImagePath'", owner)
        self.assertIn("not OwnsBootService(Image)", ordinary)
        prepare = ordinary.split("function PrepareToInstall", 1)[1].split("procedure CurStepChanged", 1)[0]
        self.assertIn("ChangeBootService(Image, False, False)", prepare)
        self.assertLess(prepare.index("DeleteFile(Image + '.unattended-backup')"),
                        prepare.index("CopyFileW(Image, Image + '.unattended-backup', True)"))
        for event in ("CurStepChanged", "DeinitializeSetup"):
            self.assertIn("ResumeBootService;", ordinary.split("procedure " + event, 1)[1].split("procedure ", 1)[0])
        cleanup = ordinary.split("procedure RemoveBootService", 1)[1].split("function OwnsStartup", 1)[0]
        self.assertLess(cleanup.index("if not IsAdminInstallMode then"), cleanup.index("--unattended-setup disable"))
        self.assertIn("if DirExists(State) and FileExists(Image) and", cleanup)
        self.assertIn(r"{commonpf}\QuietDesk\QuietDesk.exe", cleanup.split("--unattended-setup disable", 1)[0])
        self.assertNotIn("OwnsBootService", cleanup.split("--unattended-setup disable", 1)[0])
        self.assertIn("if OwnsBootService(Image) then\n    if not ChangeBootService(Image, False, True)", cleanup)
        self.assertIn("DeleteFile(Image + '.unattended-backup')", cleanup)
        self.assertLess(cleanup.index("ewWaitUntilTerminated"), cleanup.index("ChangeBootService(Image, False, True)"))
        self.assertIn("DelTree(State, True, True, True)", cleanup)

    def test_packages_x64_and_arm64_installers_and_checksums(self):
        dist = self.work / "dist"
        self.make_portable_zip(dist, "0.8.0", "x64", synthetic_pe(0x8664))
        self.make_portable_zip(dist, "0.8.0", "arm64", synthetic_pe(0xAA64))
        fake_iscc = self.make_fake_iscc()

        def write_windows_text(path, data, *, encoding):
            with path.open("w", encoding=encoding, newline="\r\n") as stream:
                return stream.write(data)

        with patch.object(Path, "write_text", write_windows_text):
            installers, checksum_file = module.build_installers(
                root=ROOT,
                dist_dir=dist,
                version="0.8.0",
                build=31,
                arches=("x64", "arm64"),
                iscc_path=fake_iscc,
            )
        self.assertEqual(
            [p.name for p in installers],
            ["QuietDesk-0.8.0-Windows-x64-Setup.exe", "QuietDesk-0.8.0-Windows-arm64-Setup.exe"],
        )
        checksum_bytes = checksum_file.read_bytes()
        self.assertNotIn(b"\r", checksum_bytes)
        self.assertTrue(checksum_bytes.endswith(b"\n"))
        lines = checksum_bytes.decode("utf-8").splitlines()
        self.assertEqual(len(lines), 4)
        recorded = {}
        for line in lines:
            digest, name = line.split("  ")
            recorded[name] = digest
            self.assertEqual(digest, hashlib.sha256((dist / name).read_bytes()).hexdigest())
        self.assertEqual(
            set(recorded),
            {
                "QuietDesk-0.8.0-Windows-arm64-Setup.exe",
                "QuietDesk-0.8.0-Windows-arm64.zip",
                "QuietDesk-0.8.0-Windows-x64-Setup.exe",
                "QuietDesk-0.8.0-Windows-x64.zip",
            },
        )

    def test_managed_build_signs_and_pins_all_payloads_and_keeps_portable_archive(self):
        dist = self.work / "dist"
        for arch, machine in module.EXPECTED_EXE_MACHINE.items():
            portable = self.make_portable_zip(dist, "0.8.0", arch, synthetic_pe(machine))
            service = dist / "managed-input" / arch / "QuietDeskManagedService.exe"
            service.parent.mkdir(parents=True)
            service.write_bytes(synthetic_pe(machine))
            service.with_name("QuietDeskMachine.exe").write_bytes(synthetic_pe(machine, subsystem=3))
        portable_before = portable.read_bytes()
        signing = Mock(thumbprint="A" * 40)
        signing.inno_argument.return_value = "/Smanaged=fixture $f"

        def simulate_authenticode(path, *_):
            path.write_bytes(path.read_bytes() + b"synthetic Authenticode")

        signing.sign_component.side_effect = simulate_authenticode
        signing.sign.side_effect = simulate_authenticode

        installers, checksums = module.build_installers(
            dist_dir=dist, version="0.8.0", build=31, iscc_path=self.make_fake_iscc(), managed_signing=signing,
        )
        self.assertEqual([p.name for p in installers], [
            "QuietDesk-0.8.0-Windows-x64-Managed-Setup.exe",
            "QuietDesk-0.8.0-Windows-arm64-Managed-Setup.exe",
        ])
        self.assertEqual([(call.args[0].name, call.args[1]) for call in signing.sign_component.call_args_list],
                         [("QuietDesk.exe", "0.8.0.31"), ("QuietDeskManagedService.exe", "0.8.0.31")] * 2)
        self.assertEqual([call.args[0].name for call in signing.verify.call_args_list], [p.name for p in installers])
        self.assertEqual([call.args[0].name for call in signing.sign.call_args_list], ["QuietDeskMachine.exe"] * 2)
        self.assertIn(installers[1].name, checksums.read_text())
        self.assertEqual(portable.read_bytes(), portable_before)

    def test_managed_build_rejects_mismatched_service_before_signing(self):
        dist = self.work / "dist"
        self.make_portable_zip(dist, "0.8.0", "arm64", synthetic_pe(0xAA64))
        service = dist / "managed-input" / "arm64" / "QuietDeskManagedService.exe"
        service.parent.mkdir(parents=True)
        service.write_bytes(synthetic_pe(0x8664))
        signing = Mock(thumbprint="A" * 40)
        with self.assertRaisesRegex(ValueError, "0xaa64"):
            module.build_installers(
                dist_dir=dist, version="0.8.0", build=31, arches=("arm64",),
                iscc_path=self.make_fake_iscc(), managed_signing=signing,
            )
        signing.sign_component.assert_not_called()

    def test_managed_package_is_not_written_when_setup_signature_verification_fails(self):
        dist = self.work / "dist"
        self.make_portable_zip(dist, "0.8.0", "x64", synthetic_pe(0x8664))
        service = dist / "managed-input" / "x64" / "QuietDeskManagedService.exe"
        service.parent.mkdir(parents=True)
        service.write_bytes(synthetic_pe(0x8664))
        service.with_name("QuietDeskMachine.exe").write_bytes(synthetic_pe(0x8664, subsystem=3))
        signing = Mock(thumbprint="A" * 40)
        signing.inno_argument.return_value = "/Smanaged=fixture $f"
        signing.verify.side_effect = ValueError("unexpected signer")

        with self.assertRaisesRegex(ValueError, "unexpected signer"):
            module.build_installers(
                dist_dir=dist, version="0.8.0", build=31, arches=("x64",),
                iscc_path=self.make_fake_iscc(), managed_signing=signing,
            )
        self.assertEqual(list(dist.glob("*-Managed-Setup.exe")), [])

    def test_formal_retry_after_timestamp_failure_preserves_unsigned_inputs(self):
        dist = self.work / "dist"
        inputs = {}
        for arch, machine in module.EXPECTED_EXE_MACHINE.items():
            source = self.make_portable_zip(dist, "0.8.0", arch, synthetic_pe(machine))
            inputs[source] = source.read_bytes()
        signer = module.AuthenticodeSigning(self.make_fake_iscc(), "A" * 40, "https://tsa.example.test")
        appends = []

        def fake_sign(path, version):
            self.assertEqual(version, "0.8.0.31")
            if failed and path.parent.name == "arm64":
                raise module.subprocess.CalledProcessError(2, "timestamp fixture")
            path.write_bytes(path.read_bytes() + b"fixture signed")
            appends.append(path.parent.name)

        options = dict(dist_dir=dist, version="0.8.0", build=31, iscc_path=signer.signtool, signing=signer)
        with patch.object(signer, "sign_component", side_effect=fake_sign), patch.object(signer, "verify"):
            failed = True
            with self.assertRaises(module.subprocess.CalledProcessError):
                module.build_installers(**options)
            self.assertEqual({p: p.read_bytes() for p in dist.iterdir()}, inputs)

            failed = False
            installers, checksums = module.build_installers(**options)
            self.assertEqual(len(installers), 2)
            self.assertEqual(appends, ["x64", "x64", "arm64"])
            for source in inputs:
                with zipfile.ZipFile(source) as archive:
                    self.assertTrue(archive.read("QuietDesk.exe").endswith(b"fixture signed"))
                self.assertIn(hashlib.sha256(source.read_bytes()).hexdigest(), checksums.read_text())
        self.assertEqual(signer.sign_args[-6:], ["/fd", "SHA256", "/tr", "https://tsa.example.test", "/td", "SHA256"])

    def test_rejects_mismatched_pe_architecture_or_console_subsystem(self):
        dist = self.work / "bad"
        self.make_portable_zip(dist, "0.8.0", "arm64", synthetic_pe(0x8664))
        fake_iscc = self.make_fake_iscc()
        with self.assertRaisesRegex(ValueError, "0xaa64"):
            module.build_installers(
                root=ROOT,
                dist_dir=dist,
                version="0.8.0",
                build=31,
                arches=("arm64",),
                iscc_path=fake_iscc,
            )
        console_exe = self.work / "console.exe"
        console_exe.write_bytes(synthetic_pe(0x8664, subsystem=3))
        with self.assertRaisesRegex(ValueError, "GUI subsystem"):
            module.validate_app_executable(console_exe, "x64")


if __name__ == "__main__":
    unittest.main()
