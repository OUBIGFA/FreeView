"""Prepare the pinned, unmodified F3D Windows runtime without installing it.

Downloads stay in .local/f3d/<version>/. Extracts only runtime DLLs (excluding
F3DShellExtension.dll and CLI executables), OpenUSD plugin schemas, colormaps,
and upstream license notices into .local/f3d/<version>/runtime/.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = json.loads((ROOT / "internal/scene3d/f3d_components.json").read_text(encoding="utf-8"))
CACHE = ROOT / ".local/f3d" / MANIFEST["version"]
RUNTIME_DIR = CACHE / "runtime"
MARKER = RUNTIME_DIR / ".prepared.json"
EXCLUDED_BIN_FILES = {
    "f3d.exe",
    "f3d-console.exe",
    "f3dshellextension.dll",
}


def verify_archive(path, record):
    if not path.is_file() or path.stat().st_size != record["size"]:
        return False
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest().lower() == record["sha256"].lower()


def download_archive(dest, record):
    dest.parent.mkdir(parents=True, exist_ok=True)
    aria = os.environ.get("ARIA2_NEXT") or shutil.which("aria2-next")
    if aria:
        subprocess.run(
            [
                aria,
                "-d",
                str(dest.parent),
                "-o",
                dest.name,
                "-c",
                "--auto-file-renaming=false",
                "--allow-overwrite=true",
                record["url"],
            ],
            check=True,
        )
    else:
        req = urllib.request.Request(record["url"], headers={"User-Agent": "FreeView-Build"})
        with urllib.request.urlopen(req, timeout=180) as response, dest.open("wb") as out:
            shutil.copyfileobj(response, out)
    if not verify_archive(dest, record):
        raise RuntimeError(f"F3D archive checksum mismatch: {dest.name}")


def map_runtime_member(member_name, root_prefix):
    if not member_name.startswith(root_prefix) or member_name.endswith("/"):
        return None
    rel = member_name[len(root_prefix):]
    if rel.startswith("bin/"):
        rest = rel[len("bin/"):]
        if "/" not in rest:
            if rest.lower() in EXCLUDED_BIN_FILES or not rest.lower().endswith(".dll"):
                return None
            return rel
        if rest.startswith("usd/"):
            return rel
        return None
    if rel.startswith("share/f3d/colormaps/"):
        return "colormaps/" + rel[len("share/f3d/colormaps/"):]
    if rel.startswith("share/licenses/"):
        return "licenses/" + rel[len("share/licenses/"):]
    return None


def runtime_ready():
    if not MARKER.is_file():
        return False
    try:
        meta = json.loads(MARKER.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return False
    if meta.get("version") != MANIFEST["version"] or meta.get("sha256") != MANIFEST["archive"]["sha256"]:
        return False
    return all((RUNTIME_DIR / rel).is_file() for rel in MANIFEST["requiredFiles"])


def prepare():
    record = MANIFEST["archive"]
    archive = CACHE / record["name"]
    if not verify_archive(archive, record):
        download_archive(archive, record)
    if not runtime_ready():
        if RUNTIME_DIR.exists():
            shutil.rmtree(RUNTIME_DIR)
        RUNTIME_DIR.mkdir(parents=True, exist_ok=True)
        root_prefix = MANIFEST["rootDir"].rstrip("/") + "/"
        extracted = 0
        with zipfile.ZipFile(archive) as zf:
            for info in zf.infolist():
                mapped = map_runtime_member(info.filename, root_prefix)
                if mapped is None:
                    continue
                target = RUNTIME_DIR / mapped
                target.parent.mkdir(parents=True, exist_ok=True)
                with zf.open(info) as src, target.open("wb") as dst:
                    shutil.copyfileobj(src, dst)
                extracted += 1
        for rel in MANIFEST["requiredFiles"]:
            if not (RUNTIME_DIR / rel).is_file():
                raise RuntimeError(f"F3D runtime missing required file: {rel}")
        MARKER.write_text(
            json.dumps(
                {
                    "version": MANIFEST["version"],
                    "sha256": record["sha256"],
                    "files": extracted,
                },
                indent=2,
            )
            + "\n",
            encoding="utf-8",
            newline="\n",
        )
    return RUNTIME_DIR


def stage_into(stage_dir):
    runtime = prepare()
    target = Path(stage_dir) / "f3d"
    if target.exists():
        shutil.rmtree(target)
    shutil.copytree(runtime, target, ignore=shutil.ignore_patterns(".prepared.json"))
    for rel in MANIFEST["requiredFiles"]:
        if not (target / rel).is_file():
            raise RuntimeError(f"staged F3D runtime missing: {rel}")
    return target


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    runtime = prepare()
    if args.output:
        stage_into(args.output)
    count = sum(1 for p in runtime.rglob("*") if p.is_file() and p.name != ".prepared.json")
    print(f"Verified F3D {MANIFEST['version']} runtime: {count} files in {runtime}")
