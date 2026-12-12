"""Build the pinned Iris sources as FreeView's optional, self-contained MSIX.

This only builds files. Installation, trust changes and Explorer restarts are
never build steps. MSVC/SDK discovery is cached locally, not in the repository.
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
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "third_party/iris-image"
CACHE = ROOT / ".local/image-conversion"
OUT = CACHE / "build"
# (archive, URL, SHA-256) of the pinned build inputs; downloads stay in CACHE.
WEBP = ("libwebp-1.6.0.tar.gz", "https://github.com/webmproject/libwebp/archive/refs/tags/v1.6.0.tar.gz",
        "93a852c2b3efafee3723efd4636de855b46f9fe1efddd607e1f42f60fc8f2136")
MOZJPEG = ("mozjpeg-4.1.5.tar.gz", "https://github.com/mozilla/mozjpeg/archive/refs/tags/v4.1.5.tar.gz",
           "9fcbb7171f6ac383f5b391175d6fb3acde5e64c4c4727274eade84ed0998fcc1")
NASM = ("nasm-3.02-win64.zip", "https://www.nasm.us/pub/nasm/releasebuilds/3.02/win64/nasm-3.02-win64.zip",
        "161d0bfaff53c2f9e9f3e69fd0672323ebabafd1268976a5cec11be92a19aee7")
RUSTUP = ("rustup-init.exe", "https://static.rust-lang.org/rustup/archive/1.29.3/x86_64-pc-windows-msvc/rustup-init.exe",
          "38027d51d69a5d05493627a0634dbea52d6cd793c8f072d2373d3f4163eec7db")
RUST = "1.100.1"
# Windows libraries the Rust standard library needs (rustc --print native-static-libs).
RUST_SYSTEM_LIBS = ["ntdll.lib", "userenv.lib", "ws2_32.lib", "dbghelp.lib", "synchronization.lib"]


def run(args, **kwargs):
    args = [str(a) for a in args]
    if "env" in kwargs and not Path(args[0]).is_absolute():
        args[0] = shutil.which(args[0], path=kwargs["env"].get("PATH")) or args[0]
    subprocess.run(args, check=True, **kwargs)


def toolchain():
    config = CACHE / "toolchain.json"
    paths = json.loads(config.read_text(encoding="utf-8")) if config.exists() else {}
    if not Path(paths.get("vcvars", "missing")).is_file():
        locator = Path(os.environ["ProgramFiles(x86)"]) / "Microsoft Visual Studio/Installer/vswhere.exe"
        install = subprocess.check_output([str(locator), "-latest", "-prerelease", "-products", "*", "-requires",
            "Microsoft.VisualStudio.Component.VC.Tools.x86.x64", "-property", "installationPath"], text=True).strip()
        paths["vcvars"] = str(Path(install) / "VC/Auxiliary/Build/vcvars64.bat")
    if not Path(paths["vcvars"]).is_file():
        raise RuntimeError("Visual C++ x64 build tools are required")
    config.write_text(json.dumps(paths, indent=2), encoding="utf-8")
    # Only import the build tool's environment into our child processes.
    data = subprocess.check_output(f'cmd /d /s /c ""{paths["vcvars"]}" >nul && set"', text=True)
    env = {key.upper(): value for key, value in os.environ.items()}
    for line in data.splitlines():
        if "=" in line and not line.startswith("="):
            key, value = line.split("=", 1)
            env[key.upper()] = value
    return env


def fetch(name, url, sha):
    archive = CACHE / name
    if not archive.exists():
        downloader = os.environ.get("ARIA2_NEXT") or json.loads((CACHE / "toolchain.json").read_text()).get("aria2") or shutil.which("aria2-next")
        if downloader:
            run([downloader, "-d", CACHE, "-o", archive.name, "--auto-file-renaming=false", url])
        else:
            with urllib.request.urlopen(url, timeout=60) as response, archive.open("wb") as target:
                shutil.copyfileobj(response, target)
    if hashlib.sha256(archive.read_bytes()).hexdigest() != sha:
        raise RuntimeError(f"{name} SHA-256 mismatch")
    return archive


def unpack(archive, name):
    folder = CACHE / name
    if not folder.exists():
        if archive.suffix == ".zip":
            with ZipFile(archive) as content:
                content.extractall(CACHE)
        else:
            with tarfile.open(archive) as tar:
                tar.extractall(CACHE, filter="data")
    return folder


def webp():
    return unpack(fetch(*WEBP), "libwebp-1.6.0")


def mozjpeg(env):
    """Builds the static mozjpeg library once; returns its include folders and .lib."""
    source = unpack(fetch(*MOZJPEG), "mozjpeg-4.1.5")
    nasm = unpack(fetch(*NASM), "nasm-3.02") / "nasm.exe"
    build = CACHE / "target-mozjpeg"
    lib = build / "jpeg-static.lib"
    if not lib.exists():
        # CMake and Ninja ship with Visual Studio; vcvars64.bat is <install>/VC/Auxiliary/Build.
        install = Path(json.loads((CACHE / "toolchain.json").read_text())["vcvars"]).parents[3]
        tools = install / "Common7/IDE/CommonExtensions/Microsoft/CMake"
        cmake_env = dict(env, PATH=os.pathsep.join([str(tools / "CMake/bin"), str(tools / "Ninja"), env["PATH"]]))
        run(["cmake", "-S", source, "-B", build, "-G", "Ninja", "-DCMAKE_BUILD_TYPE=Release",
             "-DCMAKE_POLICY_VERSION_MINIMUM=3.5", "-DCMAKE_MSVC_RUNTIME_LIBRARY=MultiThreaded",
             "-DENABLE_SHARED=0", "-DENABLE_STATIC=1", "-DPNG_SUPPORTED=0", "-DWITH_TURBOJPEG=0",
             "-DWITH_CRT_DLL=0", "-DREQUIRE_SIMD=1", f"-DCMAKE_ASM_NASM_COMPILER={nasm}"], env=cmake_env)
        run(["cmake", "--build", build, "--target", "jpeg-static"], env=cmake_env)
    return [source, build], lib


def rust_png(env):
    """Builds third_party/iris-image/png with a pinned local Rust toolchain."""
    home = CACHE / "rust"
    rust_env = dict(env, RUSTUP_HOME=str(home / "rustup"), CARGO_HOME=str(home / "cargo"))
    if not (home / "cargo/bin/rustup.exe").exists():
        run([fetch(*RUSTUP), "-y", "--no-modify-path", "--profile", "minimal", "--default-toolchain", RUST], env=rust_env)
    if not any((home / "rustup/toolchains").glob(f"{RUST}-*")):
        run([home / "cargo/bin/rustup.exe", "toolchain", "install", RUST, "--profile", "minimal"], env=rust_env)
    rust_env["CFLAGS_x86_64_pc_windows_msvc"] = "/std:c17"  # libdeflate uses C11 atomics.
    # Same static CRT and control flow guard as the C++ code.
    rust_env["RUSTFLAGS"] = "-C target-feature=+crt-static -C control-flow-guard"
    target = CACHE / "target-png"
    run([home / "cargo/bin/cargo.exe", f"+{RUST}", "build", "--release", "--locked", "--manifest-path",
         SOURCE / "png/Cargo.toml", "--target-dir", target], env=rust_env)
    return target / "release/freeview_png.lib"


def build(test=False):
    CACHE.mkdir(parents=True, exist_ok=True)
    OUT.mkdir(exist_ok=True)
    env, libsource = toolchain(), webp()
    jpeg_include, jpeg_lib = mozjpeg(env)
    png_lib = rust_png(env)
    inputs = sorted(p for p in SOURCE.rglob("*") if p.is_file() and
                    (p.suffix in {".cpp", ".h", ".rc", ".def", ".manifest", ".xml", ".rs", ".toml", ".lock"} or
                     p.name in {"LICENSE", "THIRD-PARTY-NOTICES.md"}))
    digest = hashlib.sha256(Path(__file__).read_bytes())
    for p in inputs:
        digest.update(p.relative_to(SOURCE).as_posix().encode())
        digest.update(p.read_bytes())
    digest.update((ROOT / "assets/branding/FreeView_logo.png").read_bytes())
    digest.update((ROOT / "LICENSE").read_bytes())
    stamp = OUT / "source.sha256"
    package = OUT / "FreeView.ImageConversion.msix"
    if not (stamp.exists() and stamp.read_text() == digest.hexdigest() and package.exists()):
        common = ["/nologo", "/c", "/O2", "/Gy", "/MT", "/guard:cf", "/utf-8", "/DNDEBUG",
                  "/DUNICODE", "/D_UNICODE", "/DNOMINMAX", "/D_WIN32_WINNT=0x0A00", "/DWINVER=0x0A00"]
        cpp = common + ["/std:c++20", "/EHsc", "/W4", "/WX", "/permissive-", "/sdl", "/MP2",
                        "/external:anglebrackets", "/external:W0", f"/I{libsource / 'src'}", f"/I{SOURCE / 'src'}",
                        *(f"/I{folder}" for folder in jpeg_include)]
        def objects(name, files, flags):
            dest = OUT / "obj" / name
            dest.mkdir(parents=True, exist_ok=True)
            run(["cl.exe", *flags, f"/Fo{dest}\\", *files], env=env, cwd=OUT)
            return [dest / (Path(p).stem + ".obj") for p in files]
        lib = OUT / "libwebp.lib"
        if not lib.exists():
            objs = []
            for group in ["sharpyuv", "src/dec", "src/dsp", "src/enc", "src/utils", "src/demux", "src/mux"]:
                objs += objects(group.replace("/", "-"), sorted((libsource / group).glob("*.c")),
                                common + ["/W0", "/MP2", f"/I{libsource}", f"/I{libsource / 'src'}"])
            run(["lib.exe", "/nologo", f"/OUT:{lib}", *objs], env=env)
        core = objects("core", sorted((SOURCE / "src/core").glob("*.cpp")), cpp)
        app = objects("app", sorted((SOURCE / "src/app").glob("*.cpp")), cpp)
        shell = objects("shell", [SOURCE / "src/shell/shell_extension.cpp", SOURCE / "src/core/formats.cpp"], cpp)
        tests = objects("tests", [SOURCE / "tests/tests.cpp"], cpp)
        # Reuse FreeView's own branding; the upstream artwork is not licensed.
        from PIL import Image
        with Image.open(ROOT / "assets/branding/FreeView_logo.png") as im:
            im.save(OUT / "FreeView.ico", sizes=[(16, 16), (32, 32), (48, 48), (256, 256)])
        run(["rc.exe", "/nologo", f"/I{OUT}", f"/fo{OUT / 'app.res'}", SOURCE / "src/app/Iris.rc"], env=env)
        run(["rc.exe", "/nologo", f"/fo{OUT / 'shell.res'}", SOURCE / "src/shell/IrisShell.rc"], env=env)
        link = ["link.exe", "/nologo", "/OPT:REF", "/OPT:ICF", "/guard:cf", "/DYNAMICBASE", "/NXCOMPAT", "/CETCOMPAT", "/MANIFEST:NO"]
        system = ["windowscodecs.lib", "ole32.lib", "shell32.lib", "shlwapi.lib", "user32.lib", "propsys.lib"]
        codecs = [lib, jpeg_lib, png_lib, *RUST_SYSTEM_LIBS]
        run([*link, "/SUBSYSTEM:WINDOWS", f"/OUT:{OUT / 'FreeViewConvert.exe'}", *app, OUT / "app.res", *core, *codecs, *system], env=env)
        run([*link, "/DLL", f"/DEF:{SOURCE / 'src/shell/IrisShell.def'}", f"/OUT:{OUT / 'FreeViewConvertShell.dll'}",
             *shell, OUT / "shell.res", "ole32.lib", "shell32.lib", "shlwapi.lib", "user32.lib", "runtimeobject.lib",
             "advapi32.lib"], env=env)  # advapi32: the menu reads FreeView's compression switch from HKCU
        run([*link, "/SUBSYSTEM:CONSOLE", f"/OUT:{OUT / 'ConversionTests.exe'}", *tests, *core, *codecs, *system, "advapi32.lib"], env=env)
        layout = OUT / "package"
        (layout / "Assets").mkdir(parents=True, exist_ok=True)
        for filename in ["FreeViewConvert.exe", "FreeViewConvertShell.dll"]:
            shutil.copyfile(OUT / filename, layout / filename)
        for filename in ["LICENSE", "THIRD-PARTY-NOTICES.md"]:
            shutil.copyfile(SOURCE / filename, layout / filename)
        # libimagequant is GPL-3.0-or-later, so the worker as a whole ships under FreeView's GPL-3.0.
        shutil.copyfile(ROOT / "LICENSE", layout / "COPYING")
        shutil.copyfile(SOURCE / "AppxManifest.xml", layout / "AppxManifest.xml")
        with Image.open(ROOT / "assets/branding/FreeView_logo.png") as im:
            for size in [44, 150]:
                im.resize((size, size), Image.Resampling.LANCZOS).save(layout / f"Assets/Logo{size}.png")
        run(["makeappx.exe", "pack", "/o", "/d", layout, "/p", package], env=env)
        stamp.write_text(digest.hexdigest(), encoding="ascii")
    if test:
        run([os.sys.executable, ROOT / "tools/run_private.py", OUT / "ConversionTests.exe", OUT / "FreeViewConvert.exe"])
    with ZipFile(package) as archive:
        for name in ["FreeViewConvert.exe", "FreeViewConvertShell.dll"]:
            if archive.read(name) != (OUT / name).read_bytes():
                raise RuntimeError(f"MSIX has a stale {name}")
        if archive.testzip() is not None:
            raise RuntimeError("MSIX checksum failure")
    return {"image-conversion/FreeView.ImageConversion.msix": package.read_bytes()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--test", action="store_true")
    args = parser.parse_args()
    build(args.test)
