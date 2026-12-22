"""Prepare the pinned, unmodified Three.js runtime for offline 3D previews.

Downloads stay in .local/three/<version>/. Extracts only the minimal Three.js
ES modules, official 3D loaders, WASM geometry/texture decoders, and license
notices listed in internal/scene3d/three_components.json into
.local/three/<version>/runtime/.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = json.loads((ROOT / "internal/scene3d/three_components.json").read_text(encoding="utf-8"))
CACHE = ROOT / ".local/three" / MANIFEST["version"]
RUNTIME_DIR = CACHE / "runtime"
MARKER = RUNTIME_DIR / ".prepared.json"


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
        raise RuntimeError(f"Three.js archive checksum mismatch: {dest.name}")


def runtime_ready():
    if not MARKER.is_file():
        return False
    try:
        meta = json.loads(MARKER.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return False
    if meta.get("version") != MANIFEST["version"] or meta.get("sha256") != MANIFEST["archive"]["sha256"]:
        return False
    if meta.get("files") != len(MANIFEST["runtimeFiles"]):
        return False
    return all((RUNTIME_DIR / rel).is_file() for rel in MANIFEST["runtimeFiles"])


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
        wanted = set(MANIFEST["runtimeFiles"])
        extracted = set()
        with tarfile.open(archive, "r:gz") as tf:
            for member in tf.getmembers():
                if not member.isfile() or not member.name.startswith(root_prefix):
                    continue
                rel = member.name[len(root_prefix):]
                if rel not in wanted:
                    continue
                target = RUNTIME_DIR / rel
                target.parent.mkdir(parents=True, exist_ok=True)
                src = tf.extractfile(member)
                if src is None:
                    continue
                with src, target.open("wb") as dst:
                    shutil.copyfileobj(src, dst)
                extracted.add(rel)
        missing = sorted(wanted - extracted)
        if missing:
            raise RuntimeError(f"Three.js archive missing runtime files: {missing}")
        for rel in MANIFEST["requiredFiles"]:
            if not (RUNTIME_DIR / rel).is_file():
                raise RuntimeError(f"Three.js runtime missing required file: {rel}")
        MARKER.write_text(
            json.dumps(
                {
                    "version": MANIFEST["version"],
                    "sha256": record["sha256"],
                    "files": len(extracted),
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
    target = Path(stage_dir) / "three"
    if target.exists():
        shutil.rmtree(target)
    shutil.copytree(runtime, target, ignore=shutil.ignore_patterns(".prepared.json"))
    for rel in MANIFEST["requiredFiles"]:
        if not (target / rel).is_file():
            raise RuntimeError(f"staged Three.js runtime missing: {rel}")
    return target


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    runtime = prepare()
    if args.output:
        stage_into(args.output)
    files = [p for p in runtime.rglob("*") if p.is_file() and p.name != ".prepared.json"]
    total_bytes = sum(p.stat().st_size for p in files)
    print(f"Verified Three.js {MANIFEST['version']} ({MANIFEST['release']}) runtime: {len(files)} files ({total_bytes} bytes) in {runtime}")
