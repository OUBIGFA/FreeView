"""Collect original notices from the pinned upstream source and checked crate archives.

Usage: python tools/design_preview_notices.py --source <pinned checkout> --aria2 <aria2-next>
The source must match components.json. Downloads and caches stay local.
"""
import argparse
import hashlib
import io
from pathlib import Path
import subprocess
import tarfile
import tomllib
import urllib.request

from prepare_design_preview import ROOT, CACHE, MANIFEST

# A few published crate archives omit the repository-level license. Pin the
# originals to their crate VCS revision; simd_helpers explicitly licenses 0.1.0
# retroactively in the later clarification recorded below.
SUPPLEMENT = {
    "profiling": ("aclysma/profiling", "8271551172eb6fa4cba47369aedd93790c623df9", "LICENSE-MIT"),
    "profiling-procmacros": ("aclysma/profiling", "8271551172eb6fa4cba47369aedd93790c623df9", "LICENSE-MIT"),
    "simd_helpers": ("lu-zero/simd_helpers", "1f2abcdd342c33f85d9ccddeabc3e957583caa61", "LICENSE"),
    "zune-core": ("etemesi254/zune-image", "f8fbb123d5ed04441e8324a555bfcda0cb1bd28f", "LICENSE-ZLIB"),
    "zune-inflate": ("etemesi254/zune-image", "69502ce83fdfecdd0beefd677e2abb3781b29d98", "LICENSE-ZLIB"),
    "zune-jpeg": ("etemesi254/zune-image", "fa2c767a01d7d9373911d0bf63e0588553d67e0e", "LICENSE-ZLIB"),
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", required=True, type=Path)
    parser.add_argument("--aria2")
    args = parser.parse_args()
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=args.source, text=True).strip()
    if revision != MANIFEST["commit"]:
        raise RuntimeError("upstream checkout differs from pinned commit")
    packages = [p for p in tomllib.loads((args.source / "Cargo.lock").read_text(encoding="utf-8"))["package"] if "checksum" in p]
    cache = CACHE / "crates"
    cache.mkdir(parents=True, exist_ok=True)
    pending = []
    for package in packages:
        filename = f"{package['name']}-{package['version']}.crate"
        package["archive"] = cache / filename
        package["url"] = f"https://static.crates.io/crates/{package['name']}/{filename}"
        if not package["archive"].exists() or hashlib.sha256(package["archive"].read_bytes()).hexdigest() != package["checksum"]:
            pending.append(package)
    if args.aria2 and pending:
        listing = cache / "downloads.txt"
        listing.write_text("".join(f"{p['url']}\n  out={p['archive'].name}\n" for p in pending), encoding="utf-8")
        subprocess.run([args.aria2, "-i", str(listing), "-d", str(cache), "-j", "12", "--stream-max-connections=1", "--auto-file-renaming=false",
                        "--allow-overwrite=true", "--console-log-level=warn", "--summary-interval=0", "--download-result=hide"], check=True)
    else:
        for package in pending:
            with urllib.request.urlopen(package["url"], timeout=60) as response:
                package["archive"].write_bytes(response.read())
    notices = {}
    missing = []
    for package in packages:
        raw = package["archive"].read_bytes()
        if hashlib.sha256(raw).hexdigest() != package["checksum"]:
            raise RuntimeError(f"crate checksum mismatch: {package['name']}")
        count = 0
        with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as archive:
            for entry in archive.getmembers():
                name = Path(entry.name).name.upper()
                # Preserve upstream notices and patent grants; nothing is extracted to disk.
                if entry.isfile() and (name.startswith(("LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS")) or package["name"] == "r-efi" and name == "AUTHORS"):
                    raw_text = archive.extractfile(entry).read()
                    # This pinned patent grant uses Windows smart-quote bytes.
                    encoding = "cp1252" if entry.name == "rav1e-0.8.1/PATENTS" else "utf-8"
                    text = raw_text.decode(encoding).replace("\r\n", "\n").strip()
                    notices.setdefault(text, []).append(f"{package['name']} {package['version']} / {'/'.join(Path(entry.name).parts[1:])}")
                    count += 1
            if not count and package["name"] in SUPPLEMENT:
                repo, commit, filename = SUPPLEMENT[package["name"]]
                cached = cache / f"{package['name']}-{commit}-{filename}"
                if not cached.exists():
                    content = subprocess.check_output(["gh", "api", f"repos/{repo}/contents/{filename}?ref={commit}", "-H", "Accept: application/vnd.github.raw+json"])
                    cached.write_bytes(content)
                text = cached.read_text(encoding="utf-8").strip()
                if package["name"].startswith("zune-"):
                    source = archive.extractfile(f"{package['name']}-{package['version']}/src/lib.rs").read().decode("utf-8")
                    text = source.split("*/", 1)[0] + "*/\n\n" + text
                notices.setdefault(text, []).append(f"{package['name']} {package['version']} / https://github.com/{repo}/blob/{commit}/{filename}")
                count += 1
        if not count:
            missing.append(f"{package['name']} {package['version']}")
    if missing:
        raise RuntimeError("Crates without license files require review: " + ", ".join(missing))
    destination = ROOT / "third_party/licenses"
    header = (f"ai-psd-thumbnails v{MANIFEST['version']}\nSource commit: {revision}\n"
              "Original Rust dependency notices, a superset from the pinned Cargo.lock\n"
              "Crate archives were verified against Cargo.lock checksums\n\n")
    body = header + "\n\n".join("\n".join(owners) + "\n" + "=" * 72 + "\n" + text for text, owners in notices.items()) + "\n"
    (destination / "ai-psd-thumbnails-rust.txt").write_text("\n".join(line.rstrip() for line in body.splitlines()) + "\n", encoding="utf-8", newline="")
    paths = [args.source / "LICENSE", args.source / "third_party/LICENSE", *sorted((args.source / "third_party/licenses").iterdir())]
    body = header.replace("Original Rust dependency notices, a superset from the pinned Cargo.lock\nCrate archives were verified against Cargo.lock checksums", "Original project and bundled PDFium notices")
    body += "\n\n".join(str(p.relative_to(args.source)).replace("\\", "/") + "\n" + "=" * 72 + "\n" + p.read_text(encoding="cp1252" if p.name == "freetype.txt" else "utf-8") for p in paths if p.is_file())
    (destination / "ai-psd-thumbnails-pdfium.txt").write_text("\n".join(line.rstrip() for line in body.splitlines()) + "\n", encoding="utf-8", newline="")
    print(f"Collected original notices for {len(packages)} crates and bundled PDFium")


if __name__ == "__main__":
    main()
