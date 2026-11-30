#!/usr/bin/env python3
"""Package the Linux account server and standalone deployment files."""

import argparse
from hashlib import sha256
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
from tempfile import TemporaryDirectory

from version import ROOT, configuration, git, parse_version


DEPLOYMENT = {
    "README.md": "server/deploy/linux/README.md",
    "quietdesk-server.service": "server/deploy/linux/quietdesk-server.service",
    "quietdesk-server.env.example": "server/deploy/linux/quietdesk-server.env.example",
    "LICENSE": "LICENSE",
}
MACHINES = {"amd64": 0x3E, "arm64": 0xB7}


def digest(path):
    hashed = sha256()
    with path.open("rb") as current_file:
        for chunk in iter(lambda: current_file.read(1024 * 1024), b""):
            hashed.update(chunk)
    return hashed.hexdigest()


def verify_binary(binary, architecture):
    with binary.open("rb") as current_file:
        header = current_file.read(64)
    if (len(header) != 64 or header[:7] != b"\x7fELF\x02\x01\x01"
            or int.from_bytes(header[18:20], "little") != MACHINES[architecture]):
        raise ValueError(f"Expected a linux/{architecture} executable: {binary.name}")


def package(root, output, version, toolchain):
    parse_version(version)
    revision = git(root, "rev-parse", "HEAD")
    dirty = bool(git(root, "status", "--porcelain", "--untracked-files=normal"))
    scratch = root / "work"
    scratch.mkdir(exist_ok=True)
    archives = []
    for architecture in MACHINES:
        binary = output / f"quietdesk-server-linux-{architecture}"
        files = {"quietdesk-server": binary}
        files.update({name: root / member for name, member in DEPLOYMENT.items()})
        for source in files.values():
            if source.is_symlink() or not source.is_file():
                raise ValueError(f"Package input must be a regular file: {source.name}")
        verify_binary(binary, architecture)
        prefix = f"QuietDesk-Server-{version}-linux-{architecture}"
        archive = output / f"{prefix}.tar.gz"
        with TemporaryDirectory(prefix="server-package-", dir=scratch) as staging:
            folder = Path(staging) / prefix
            folder.mkdir()
            for name, source in files.items():
                target = folder / name
                shutil.copyfile(source, target)
                target.chmod(0o755 if name == "quietdesk-server" else 0o644)
            manifest = {
                "version": version, "os": "linux", "architecture": architecture,
                "revision": revision, "workingTreeDirty": dirty, "toolchain": toolchain,
                "sha256": {name: digest(folder / name) for name in sorted(files)},
            }
            (folder / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
            with tarfile.open(archive, "w:gz") as bundle:
                bundle.add(folder, arcname=prefix)
        with tarfile.open(archive) as bundle:
            expected = {prefix, *(f"{prefix}/{name}" for name in [*files, "manifest.json"])}
            if set(bundle.getnames()) != expected or any(not (item.isfile() or item.isdir()) for item in bundle):
                raise ValueError("Unexpected server package contents")
        archives.append(archive)
    checksum = output / f"SHA256SUMS-{version}-Server.txt"
    checksum.write_text("".join(f"{digest(archive)}  {archive.name}\n" for archive in archives))
    return [*archives, checksum]


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    version = os.environ.get("QUIETDESK_VERSION") or configuration(ROOT)["version"]
    toolchain = subprocess.check_output(["go", "version"], text=True).strip()
    for artifact in package(ROOT, args.output.resolve(), version, toolchain):
        print(artifact)
