"""Build the pinned Iris sources as FreeView's optional, self-contained MSIX.

This only builds files. Installation, trust changes and Explorer restarts are
never build steps. MSVC/SDK discovery is cached locally, not in the repository.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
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
# jpegli publishes no tagged releases (libjxl dropped it after v0.11), so it is
# pinned to a main-branch commit, built with the Highway and libjpeg-turbo
# revisions that commit's deps.sh and submodules name.
JPEGLI_COMMIT = "c7d342c25d3587ac0110c915989ad94f414b6c8d"
HIGHWAY_COMMIT = "271a9a0ed9de1232d9117f1572c3fe28f8542ec1"  # v1.3.1-snapshot
TURBO_COMMIT = "8ecba3647edb6dd940463fedf38ca33a8e2a73d1"  # libjpeg-turbo 2.1.5.1, public headers only
JPEGLI = (f"jpegli-{JPEGLI_COMMIT[:12]}.tar.gz", f"https://github.com/google/jpegli/archive/{JPEGLI_COMMIT}.tar.gz",
          "ba9ffab3d55b75c853c385b01ec1b1537845263267ca3094f3ecc8e86c5d0c32")
HIGHWAY = (f"highway-{HIGHWAY_COMMIT[:12]}.tar.gz", f"https://github.com/google/highway/archive/{HIGHWAY_COMMIT}.tar.gz",
           "c42bcfe44d100223ea0043acb3da6de703103ca44bfb1d46b577c90939177f5f")
TURBO = (f"libjpeg-turbo-{TURBO_COMMIT[:12]}.tar.gz",
         f"https://github.com/libjpeg-turbo/libjpeg-turbo/archive/{TURBO_COMMIT}.tar.gz",
         "ed729127097af5000bfeddc6b3e679c4363bb1618ebfc07efb6b47f576471b4b")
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


def compile_objects(env, dest, files, flags):
    dest.mkdir(parents=True, exist_ok=True)
    run(["cl.exe", *flags, f"/Fo{dest}\\", *files], env=env, cwd=dest)
    return [dest / (Path(p).stem + ".obj") for p in files]


def jpegli(env):
    """Builds jpegli with Highway once as one static library; returns its include folders and .lib.

    jpegli's CMake project also configures its tools, color management and
    test dependencies, so only the library target's inputs are compiled here:
    the sources jpegli_lists.cmake names, Highway's runtime-dispatch library
    and the jconfig.h that lib/jpegli.cmake generates.
    """
    source = unpack(fetch(*JPEGLI), f"jpegli-{JPEGLI_COMMIT}")
    highway = unpack(fetch(*HIGHWAY), f"highway-{HIGHWAY_COMMIT}")
    turbo = unpack(fetch(*TURBO), f"libjpeg-turbo-{TURBO_COMMIT}")
    build = CACHE / f"target-jpegli-{JPEGLI_COMMIT[:12]}"
    lib = build / "jpegli.lib"
    headers = build / "include/jpegli"
    if not lib.exists():
        headers.mkdir(parents=True, exist_ok=True)
        for name in ["jpeglib.h", "jmorecfg.h"]:
            shutil.copyfile(turbo / name, headers / name)
        # configure_file() with jpegli.cmake's values: the libjpeg 6.2 API with
        # 8-bit samples and memory source/destination; other options stay off.
        # libjpeg-turbo's Windows template also makes `boolean` unsigned char
        # as rpcndr.h does, so jpegli and code that includes windows.h agree
        # on the layout of the libjpeg structs.
        values = {"JPEG_LIB_VERSION": "62", "BITS_IN_JSAMPLE": "8", "MEM_SRCDST_SUPPORTED": "1"}
        config = (turbo / "win/jconfig.h.in").read_text(encoding="utf-8")
        config = re.sub(r"#cmakedefine (\w+)( 1)?", lambda m: f"#define {m[1]} 1" if m[1] in values else f"/* #undef {m[1]} */", config)
        (headers / "jconfig.h").write_text(re.sub(r"@(\w+)@", lambda m: values.get(m[1], ""), config), encoding="utf-8")
        lists = (source / "lib/jpegli_lists.cmake").read_text(encoding="utf-8")
        block = re.search(r"set\(JPEGLI_INTERNAL_JPEGLI_SOURCES\n(.*?)\)", lists, re.S)[1]
        jpegli_sources = [source / "lib" / name for name in re.findall(r"^\s*(\S+\.cc)\s*$", block, re.M)]
        # Highway's HWY_SOURCES (CMakeLists.txt) without the contrib modules.
        hwy_sources = [highway / "hwy" / f"{name}.cc" for name in
                       ["abort", "aligned_allocator", "nanobenchmark", "per_target", "perf_counters", "print",
                        "profiler", "targets", "timer"]]
        flags = ["/nologo", "/c", "/O2", "/Gy", "/MT", "/guard:cf", "/utf-8", "/DNDEBUG", "/std:c++17", "/EHsc",
                 "/W0", "/MP", "/DHWY_STATIC_DEFINE", "/D_CRT_SECURE_NO_WARNINGS", "/DNOMINMAX",
                 f"/I{source}", f"/I{highway}", f"/I{headers}"]
        objs = compile_objects(env, build / "obj-hwy", hwy_sources, flags)
        objs += compile_objects(env, build / "obj-jpegli", jpegli_sources, flags)
        run(["lib.exe", "/nologo", f"/OUT:{lib}", *objs], env=env)
    return [source, headers], lib


def package_version(digest):
    """MSIX identity version for one set of component sources.

    Windows replaces a registered package only when the version differs, and
    FreeView offers an update when the registered version is not the bundled
    one. Two 16-bit parts of the source digest give every changed component a
    new version while rebuilds of the same sources keep theirs.
    """
    value = int(digest[:8], 16)
    return f"1.0.{value >> 16}.{value & 0xFFFF}"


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
    jpeg_include, jpeg_lib = jpegli(env)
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
    version = package_version(digest.hexdigest())
    if not (stamp.exists() and stamp.read_text() == digest.hexdigest() and package.exists()):
        common = ["/nologo", "/c", "/O2", "/Gy", "/MT", "/guard:cf", "/utf-8", "/DNDEBUG",
                  "/DUNICODE", "/D_UNICODE", "/DNOMINMAX", "/D_WIN32_WINNT=0x0A00", "/DWINVER=0x0A00"]
        # jpegli's headers are included with quotes, so they are marked external by folder.
        cpp = common + ["/std:c++20", "/EHsc", "/W4", "/WX", "/permissive-", "/sdl", "/MP2",
                        "/external:anglebrackets", "/external:W0", f"/I{libsource / 'src'}", f"/I{SOURCE / 'src'}",
                        *(f"/external:I{folder}" for folder in jpeg_include)]
        def objects(name, files, flags):
            return compile_objects(env, OUT / "obj" / name, files, flags)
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
        manifest, count = re.subn(r'(<Identity\b[^>]*?\bVersion=")[^"]*"', rf'\g<1>{version}"',
                                  (SOURCE / "AppxManifest.xml").read_text(encoding="utf-8"))
        if count != 1:
            raise RuntimeError("AppxManifest.xml needs exactly one Identity Version")
        (layout / "AppxManifest.xml").write_text(manifest, encoding="utf-8", newline="")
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
        if f'Version="{version}"' not in archive.read("AppxManifest.xml").decode("utf-8"):
            raise RuntimeError("MSIX does not carry the version of its sources")
        if archive.testzip() is not None:
            raise RuntimeError("MSIX checksum failure")
    return {"image-conversion/FreeView.ImageConversion.msix": package.read_bytes()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--test", action="store_true")
    args = parser.parse_args()
    build(args.test)
