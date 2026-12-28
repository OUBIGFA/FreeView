"""Link FreeView's display decoder against the existing pinned libwebp build."""

from prepare_image_conversion import OUT, ROOT, compile_objects, run, toolchain, webp


def display_resources():
    env = toolchain()
    out = OUT / "display"
    dll = out / "FreeViewWebP.dll"
    obj = compile_objects(env, out, [ROOT / "tools/display_webp.c"],
                          ["/nologo", "/c", "/O2", "/MT", "/W4", "/WX", "/guard:cf",
                           "/utf-8", "/std:c11", f"/I{webp() / 'src'}"])
    run(["link.exe", "/nologo", "/DLL", "/OPT:REF", "/OPT:ICF", "/guard:cf", "/DYNAMICBASE",
         "/NXCOMPAT", "/CETCOMPAT", f"/OUT:{dll}", *obj, OUT / "libwebp.lib"], env=env, cwd=out)
    return {dll.name: dll.read_bytes()}


if __name__ == "__main__":
    display_resources()
