"""Exercise FinPNG and the actual conversion worker on a private desktop."""

from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, PngImagePlugin


def check(worker, folder):
    source = folder / "透明 动画.apng"
    frames = []
    for x in (10, 20, 30):
        frame = Image.new("RGBA", (256, 128), (117, 13, 13, 255))
        ImageDraw.Draw(frame).rectangle((x, 10, x + 33, 40), fill=(255, 255, 255, 128))
        frames.append(frame)
    metadata = PngImagePlugin.PngInfo()
    metadata.add_text("Comment", "FreeView test")
    frames[0].save(source, format="PNG", save_all=True, append_images=frames[1:], duration=[120, 230, 410],
                   loop=2, compress_level=0, pnginfo=metadata, dpi=(96, 150))
    original = source.read_bytes()
    expected = folder / "reference.png"
    subprocess.run([worker.with_name("finpng.exe"), "-o2", "--verify", "--quiet", source, "--out", expected],
                   check=True, timeout=30)
    result = source.with_suffix(".png")
    args = ["convert", "png", "--compress", source]
    # An isolated worker with no sibling CLI must report failure. An engine
    # elsewhere (including the current directory) must never be used.
    isolated = folder / worker.name
    shutil.copyfile(worker, isolated)
    failed = subprocess.run([isolated, *args], cwd=worker.parent, timeout=30)
    assert failed.returncode == 1 and not result.exists() and source.read_bytes() == original
    subprocess.run([worker, *args], check=True, timeout=30)
    assert result.read_bytes() == expected.read_bytes() and result.stat().st_size < len(original)
    assert source.read_bytes() == original
    with Image.open(source) as before, Image.open(result) as after:
        assert before.n_frames == after.n_frames == 3
        assert before.info["loop"] == after.info["loop"] == 2
        assert before.info["dpi"] == after.info["dpi"]
        for i in range(before.n_frames):
            before.seek(i)
            after.seek(i)
            assert before.info["duration"] == after.info["duration"]
            assert before.convert("RGBA").tobytes() == after.convert("RGBA").tobytes()
        assert after.text["Comment"] == "FreeView test"
    print("FinPNG CLI match, APNG frames, timing, metadata and missing-engine handling passed")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        check(Path(sys.argv[1]).resolve(), Path(directory))
