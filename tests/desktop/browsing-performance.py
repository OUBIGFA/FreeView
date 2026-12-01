"""Compare prebuilt FreeView executables on a private Windows desktop.

Usage: python tests/desktop/browsing-performance.py --driver <deskrun.exe>
       --before <old.exe> --after <new.exe> --output <ignored-work-folder>
Requires Pillow. All fixtures, profiles, scripts and results stay in output.
PrintWindow polling measures observed rendered pixels, including capture and
frame scheduling overhead; it is not a GPU presentation timestamp.
"""

import argparse
import json
import os
from pathlib import Path
import random
import re
import statistics
import subprocess

from PIL import Image, ImageDraw


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("driver", "before", "after", "output"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--runs", type=int, default=3)
    parser.add_argument("--size", type=int, nargs=2, default=(6000, 4000), metavar=("WIDTH", "HEIGHT"))
    parser.add_argument("--quality", type=int, default=88)
    parser.add_argument("--reuse-fixtures", action="store_true")
    args = parser.parse_args()
    root = args.output.resolve()
    photos = root / "photos"
    photos.mkdir(parents=True, exist_ok=True)
    rng = random.Random(20261201)
    colors = []
    for i in range(10):
        path = photos / f"{i:02}.jpg"
        w, h = args.size
        if not args.reuse_fixtures or not path.exists():
            img = Image.frombytes("RGB", (w, h), rng.randbytes(w * h * 3))
            ImageDraw.Draw(img).rectangle((w // 3, h // 4, 2 * w // 3, 3 * h // 4), fill=(20 + 20 * i, 40, 200 - 15 * i))
            img.save(path, quality=args.quality)
        with Image.open(path) as decoded:
            if decoded.size != tuple(args.size):
                raise ValueError(f"Fixture dimensions do not match: {path}")
            colors.append(bytes(decoded.getpixel((w // 2, h // 2))).hex())
    profile = root / "profile" / "FreeView"
    profile.mkdir(parents=True, exist_ok=True)
    (profile / "config.yaml").write_text("multiple_windows: true\nremember_window: false\n", encoding="utf-8")
    env = dict(os.environ, APPDATA=str(profile.parent))

    def key(vk, index):
        return f"keypixel {vk} 550 390 {colors[index]} 3000\n"

    step = "post 0x100 0x27 0\npost 0x101 0x27 0\n"

    results = []
    for trial in range(args.runs):
        for kind in ("rapid", "return", "cold", "idle"):
            if kind == "rapid":
                actions = "".join(key("0x27", i) + "sleep 180\n" for i in range(1, 10))
            elif kind == "return":
                actions = "".join(key("0x27", i) + "sleep 900\n" for i in range(1, 4))
                actions += key("0x24", 0) + "sleep 100\n" + key("0x27", 1) + "sleep 100\n" + key("0x27", 2) + "sleep 100\n"
            elif kind == "cold":
                # Jump beyond both neighbors without waiting for intermediate
                # images. These files were not in FreeView's decoded cache.
                actions = step * 3 + key("0x27", 4)
                actions += "sleep 120\n" + step * 3 + key("0x27", 8)
            else:
                # Pause across the one-second memory-release timer as well.
                actions = "".join(key("0x27", i) + "sleep 1200\n" for i in range(1, 7))
            script = root / f"{kind}.txt"
            script.write_text("sleep 1800\nmem\n" + actions + "sleep 1600\nmem\nresponsive main\npost 0x10 0 0\nsleep 1000\nalive false\n", encoding="utf-8")
            for name in ("before", "after"):
                run = subprocess.run([str(args.driver.resolve()), str(script), str(getattr(args, name).resolve()), str(photos / "00.jpg")],
                                     cwd=root, env=env, text=True, encoding="utf-8", capture_output=True, timeout=45)
                print(name, kind, trial, run.stdout, run.stderr, flush=True)
                if run.returncode:
                    raise SystemExit(run.returncode)
                results.append({"version": name, "kind": kind, "trial": trial,
                                "visible_ms": int(re.search(r"visible after (\d+) ms", run.stdout)[1]),
                                "steps_ms": [int(v) / 1000 for v in re.findall(r"keypixel \S+ \S+ (\d+) us", run.stdout)],
                                "output": run.stdout})
                (root / "results.json").write_text(json.dumps(results, indent=2), encoding="utf-8")
    for kind in ("rapid", "return", "cold", "idle"):
        for name in ("before", "after"):
            values = [v for r in results if r["kind"] == kind and r["version"] == name
                      for v in (r["steps_ms"][3:] if kind == "return" else r["steps_ms"])]
            print(kind, name, "median_ms", statistics.median(values), "max_ms", max(values))


if __name__ == "__main__":
    main()
