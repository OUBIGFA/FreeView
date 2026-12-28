"""Prepare the pinned Windows engine for local tests and the installer."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PATCH = ROOT / "third_party/nsgo-windows.patch"
MODULE = "github.com/nsgo-dev/nsgo"


def build_flags():
    env = dict(os.environ, GOWORK="off", GOFLAGS="")
    module = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", MODULE], cwd=ROOT, env=env))
    version = module["Version"]
    if version != "v0.7.0":
        raise RuntimeError(f"Review {PATCH.name} for nsgo {version}")
    mod, sums = ROOT / "go.mod", ROOT / "go.sum"
    key = hashlib.sha256(PATCH.read_bytes() + module["Sum"].encode() +
                         mod.read_bytes() + sums.read_bytes()).hexdigest()[:16]
    base = ROOT / ".local" / "nsgo-startup" / key
    local = base / "freeview.mod"
    flags = f'"-modfile={local}"'
    inherited = os.environ.get("GOFLAGS", "")
    if inherited:
        flags = inherited if flags in inherited else f"{inherited} {flags}"
    if local.is_file():
        return flags
    # Work only on a private copy. Never write to the shared Go module cache.
    engine = base / "nsgo"
    prefix = f"{MODULE}@{version}/"
    with zipfile.ZipFile(module["Zip"]) as archive:
        for entry in archive.infolist():
            if entry.is_dir() or not entry.filename.startswith(prefix):
                continue
            target = engine / entry.filename[len(prefix):]
            target.parent.mkdir(parents=True, exist_ok=True)
            with archive.open(entry) as source, target.open("wb") as dest:
                shutil.copyfileobj(source, dest)
    # The context-free diff is tied to the exact module archive verified by go.sum.
    subprocess.run(["git", "apply", "--unidiff-zero", "--directory=" + engine.relative_to(ROOT).as_posix(),
                    PATCH], cwd=ROOT, check=True)
    # Keep the app's module graph. Workspace mode also pulls in a legacy
    # cloud.google.com/go that conflicts with the nsgo CLI's metadata module.
    shutil.copyfile(sums, local.with_suffix(".sum"))
    pending = base / "prepare.mod"
    shutil.copyfile(mod, pending)
    subprocess.run(["go", "mod", "edit", f"-modfile={pending}",
                    f"-replace={MODULE}=./{engine.relative_to(ROOT).as_posix()}"],
                   cwd=ROOT, env=env, check=True)
    pending.replace(local)
    return flags


if __name__ == "__main__":
    print(build_flags())
