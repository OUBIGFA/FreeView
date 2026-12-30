"""Prepare the pinned, unmodified ai-psd-thumbnails runtime without installing it.

Downloads stay in .local. Windows Installer only reads the embedded cabinet;
expand.exe extracts it, so preparation never registers a shell extension.
"""
import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import urllib.request

from prepare_image_conversion import run, toolchain

ROOT = Path(__file__).resolve().parents[1]
MANIFEST = json.loads((ROOT / "internal/designpreview/components.json").read_text(encoding="utf-8"))
CACHE = ROOT / ".local/design-preview" / MANIFEST["version"]


def verify(path, record):
    return (path.is_file() and path.stat().st_size == record["size"]
            and hashlib.sha256(path.read_bytes()).hexdigest() == record["sha256"])


def extract_cabinet(msi, cabinet):
    api = ctypes.WinDLL("msi")
    handle = ctypes.c_uint
    db, view, row = handle(), handle(), handle()
    api.MsiOpenDatabaseW.argtypes = [ctypes.c_wchar_p, ctypes.c_void_p, ctypes.POINTER(handle)]
    api.MsiDatabaseOpenViewW.argtypes = [handle, ctypes.c_wchar_p, ctypes.POINTER(handle)]
    api.MsiRecordReadStream.argtypes = [handle, ctypes.c_uint, ctypes.c_void_p, ctypes.POINTER(ctypes.c_uint)]
    def check(code):
        if code:
            raise RuntimeError(f"Windows Installer read failed: {code}")
    try:
        check(api.MsiOpenDatabaseW(str(msi), None, ctypes.byref(db)))
        check(api.MsiDatabaseOpenViewW(db, "SELECT `Data` FROM `_Streams` WHERE `Name`='cab1.cab'", ctypes.byref(view)))
        check(api.MsiViewExecute(view, 0))
        check(api.MsiViewFetch(view, ctypes.byref(row)))
        with cabinet.open("wb") as out:
            while True:
                buffer, size = ctypes.create_string_buffer(65536), ctypes.c_uint(65536)
                check(api.MsiRecordReadStream(row, 1, buffer, ctypes.byref(size)))
                if not size.value:
                    break
                out.write(buffer.raw[:size.value])
    finally:
        for value in (row, view, db):
            if value.value:
                api.MsiCloseHandle(value)


def prepare():
    CACHE.mkdir(parents=True, exist_ok=True)
    record = MANIFEST["msi"]
    msi = CACHE / record["name"]
    if not verify(msi, record):
        # aria2-next is preferred when available; builders elsewhere use HTTPS.
        aria = os.environ.get("ARIA2_NEXT") or shutil.which("aria2-next")
        if aria:
            subprocess.run([aria, "-d", str(CACHE), "-o", msi.name,
                            "--auto-file-renaming=false", "--allow-overwrite=true", record["url"]], check=True)
        else:
            with urllib.request.urlopen(record["url"], timeout=60) as response, msi.open("wb") as out:
                shutil.copyfileobj(response, out)
        if not verify(msi, record):
            raise RuntimeError("ai-psd-thumbnails MSI checksum mismatch")
    if not all(verify(CACHE / f["name"], f) for f in MANIFEST["files"]):
        cabinet = CACHE / "runtime.cab"
        extract_cabinet(msi, cabinet)
        subprocess.run([str(Path(os.environ["SystemRoot"]) / "System32/expand.exe"),
                        "-F:*", str(cabinet), str(CACHE)], check=True, capture_output=True)
        for f in MANIFEST["files"]:
            extracted = CACHE / f["cabinetName"]
            if not verify(extracted, f):
                raise RuntimeError(f"runtime checksum mismatch: {f['name']}")
            shutil.copyfile(extracted, CACHE / f["name"])
    # Give FreeView its own COM identities so a standalone installation and
    # unselected formats keep using their existing handlers.
    bridge = CACHE / "FreeViewDesign.dll"
    run(["cl.exe", "/nologo", "/O2", "/MT", "/LD", "/W4", "/WX", "/EHsc", ROOT / "tools/design_shell.c",
         ROOT / "tools/design_stream.cpp", "shlwapi.lib", "uuid.lib",
         "/link", "/Brepro", f"/OUT:{bridge}"], env=toolchain(), cwd=CACHE)
    files = {"design-preview/" + f["name"]: (CACHE / f["name"]).read_bytes() for f in MANIFEST["files"]}
    files["design-preview/" + bridge.name] = bridge.read_bytes()
    return files


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    files = prepare()
    if args.output:
        for name, data in files.items():
            target = args.output / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
    print(f"Verified ai-psd-thumbnails {MANIFEST['version']}: {len(files)} files")
