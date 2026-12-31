"""Build six self-contained ACOGB archives. Never include the build directory or local state."""
import argparse
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import time
import zipfile

ROOT = Path(__file__).resolve().parent.parent
DIST = ROOT / "internal" / "console" / "dist"
OUTPUT = ROOT / "release"
EPOCH = int(os.environ.get("SOURCE_DATE_EPOCH", time.time()))
DOCUMENTS = (
    "README.md", "LICENSE", "AGENTS.md", "docs/install.md", "docs/operations.md",
    "docs/privacy.md", "docs/extensions.md", "docs/en.md", "docs/verification.md",
    "docs/requirements.md", "docs/bridge.md", "docs/bridge-room.png", "examples/bridge.mjs",
    "docs/setup.png", "docs/discord-invite.png", "docs/dashboard.png",
)


def go(env, *args):
    return subprocess.check_output(["go", *args], env=env, cwd=ROOT, text=True).strip()


def notices(env):
    goroot = Path(go(env, "env", "GOROOT"))
    texts = ["Third-party software in ACOGB", go(env, "env", "GOVERSION"),
             (goroot / "LICENSE").read_text()]
    template = '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}{{end}}'
    modules = go(env, "list", "-deps", "-f", template, "./cmd/acogb")
    for line in sorted(set(modules.splitlines())):
        if not line:
            continue
        name, version, directory = line.split(" ", 2)
        files = sorted(p for p in Path(directory).iterdir() if p.is_file() and
                       p.name.upper().startswith(("LICENSE", "COPYING", "NOTICE")))
        if not files:
            raise RuntimeError(f"Missing license for {name}")
        texts.append(f"{name} {version}")
        for path in files:
            texts.extend([path.name, path.read_text()])
    jose = ROOT / "node_modules" / "jose"
    texts.extend(["jose " + json.loads((jose / "package.json").read_text())["version"],
                  (jose / "LICENSE.md").read_text(), (DIST / "web-licenses.txt").read_text(),
                  (DIST / "pretendard-license.txt").read_text()])
    return "\n\n".join(texts).encode()


def archive(path, files, windows):
    if windows:
        with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as output:
            for name, data in files.items():
                entry = zipfile.ZipInfo(name, time.gmtime(EPOCH)[:6])
                entry.external_attr = 0o100644 << 16
                output.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)
        with zipfile.ZipFile(path) as check:
            if check.testzip() or check.namelist() != list(files):
                raise RuntimeError("ZIP verification failed")
    else:
        with path.open("wb") as raw, gzip.GzipFile(
                filename="", fileobj=raw, mode="wb", compresslevel=6, mtime=EPOCH) as gz:
            with tarfile.open(mode="w", fileobj=gz) as output:
                for name, data in files.items():
                    entry = tarfile.TarInfo(name)
                    entry.size = len(data)
                    entry.mode = 0o755 if name == "acogb" else 0o644
                    entry.mtime = EPOCH
                    output.addfile(entry, io.BytesIO(data))
        with tarfile.open(path) as check:
            if check.getnames() != list(files) or check.getmember("acogb").mode != 0o755:
                raise RuntimeError("tar verification failed")


def main(version):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z0-9.-]+)?", version):
        raise SystemExit("Use a version such as v0.1.0-alpha.1")
    for path in (DIST / "index.html", DIST.parent / "bundle" / "dashboard.mjs",
                 DIST.parent / "bundle" / "monitor.mjs"):
        if not path.is_file():
            raise SystemExit("Run npm run build before packaging")
    docs = {name: (ROOT / name).read_bytes() for name in DOCUMENTS}
    OUTPUT.mkdir(exist_ok=True)
    hashes = []
    with tempfile.TemporaryDirectory(dir=OUTPUT) as staging:
        stage = Path(staging)
        for system in ("linux", "darwin", "windows"):
            windows = system == "windows"
            for arch in ("amd64", "arm64"):
                name = f"acogb-{version}-{system}-{arch}" + (".zip" if windows else ".tar.gz")
                print("Building", name, flush=True)
                exe = "acogb.exe" if windows else "acogb"
                env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0")
                go(env, "build", "-mod=readonly", "-buildvcs=false", "-trimpath",
                   "-ldflags", f"-s -w -X main.version={version}", "-o", str(stage / exe), "./cmd/acogb")
                files = {exe: (stage / exe).read_bytes(), **docs, "THIRD_PARTY_NOTICES.txt": notices(env)}
                archive(stage / name, files, windows)
                hashes.append(hashlib.sha256((stage / name).read_bytes()).hexdigest() + "  " + name)
        (stage / "SHA256SUMS").write_text("\n".join(sorted(hashes)) + "\n")
        for line in hashes:
            name = line.split("  ")[1]
            (stage / name).replace(OUTPUT / name)
        (stage / "SHA256SUMS").replace(OUTPUT / "SHA256SUMS")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    main(parser.parse_args().version)
