"""Run a native test process on a private desktop, retaining its exit status.

The desktop is never switched to. Inherited stdout/stderr are redirected to an
owned temporary file so GUI-subsystem children cannot show on the user's screen.
"""
import ctypes as c
from ctypes import wintypes as w
import os
from pathlib import Path
import subprocess
import sys
import tempfile


class Startup(c.Structure):
    _fields_ = [("cb", w.DWORD), ("reserved", w.LPWSTR), ("desktop", w.LPWSTR), ("title", w.LPWSTR),
                *[(x, w.DWORD) for x in ("x", "y", "width", "height", "cols", "rows", "fill", "flags")],
                ("show", w.WORD), ("reserved2", w.WORD), ("reserved3", c.c_void_p),
                ("stdin", w.HANDLE), ("stdout", w.HANDLE), ("stderr", w.HANDLE)]


class Process(c.Structure):
    _fields_ = [("process", w.HANDLE), ("thread", w.HANDLE), ("pid", w.DWORD), ("tid", w.DWORD)]


def main(args):
    import msvcrt
    user, kernel = c.WinDLL("user32", use_last_error=True), c.WinDLL("kernel32", use_last_error=True)
    user.CreateDesktopW.argtypes = [w.LPCWSTR, c.c_void_p, c.c_void_p, w.DWORD, w.DWORD, c.c_void_p]
    user.CreateDesktopW.restype = w.HANDLE
    user.CloseDesktop.argtypes = [w.HANDLE]
    kernel.CreateProcessW.argtypes = [w.LPCWSTR, w.LPWSTR, c.c_void_p, c.c_void_p, w.BOOL, w.DWORD,
                                     c.c_void_p, w.LPCWSTR, c.POINTER(Startup), c.POINTER(Process)]
    kernel.WaitForSingleObject.argtypes = [w.HANDLE, w.DWORD]
    kernel.GetExitCodeProcess.argtypes = [w.HANDLE, c.POINTER(w.DWORD)]
    kernel.CloseHandle.argtypes = [w.HANDLE]
    kernel.TerminateProcess.argtypes = [w.HANDLE, w.UINT]
    name = f"FreeViewConversionTest-{os.getpid()}"
    desktop = user.CreateDesktopW(name, None, None, 0, 0x10000000, None)
    if not desktop:
        raise c.WinError(c.get_last_error())
    # Python's temporary file is removed by its owner on normal/error exit.
    folder = Path(__file__).resolve().parents[1] / "_temp" / "native-tests"
    folder.mkdir(parents=True, exist_ok=True)
    os.environ["TEMP"] = str(folder)
    os.environ["TMP"] = str(folder)
    try:
        with tempfile.TemporaryFile(dir=folder) as output, open(os.devnull, "rb") as source:
            out_handle, in_handle = msvcrt.get_osfhandle(output.fileno()), msvcrt.get_osfhandle(source.fileno())
            os.set_handle_inheritable(out_handle, True)
            os.set_handle_inheritable(in_handle, True)
            si = Startup(cb=c.sizeof(Startup), desktop=name, flags=0x100, stdin=in_handle, stdout=out_handle, stderr=out_handle)
            pi = Process()
            if not kernel.CreateProcessW(None, c.create_unicode_buffer(subprocess.list2cmdline(args)), None, None,
                                         True, 0x08000000, None, None, c.byref(si), c.byref(pi)):
                raise c.WinError(c.get_last_error())
            try:
                if kernel.WaitForSingleObject(pi.process, 180000) != 0:
                    kernel.TerminateProcess(pi.process, 1)
                    raise TimeoutError("Native tests exceeded 180 seconds")
                code = w.DWORD()
                if not kernel.GetExitCodeProcess(pi.process, c.byref(code)):
                    raise c.WinError(c.get_last_error())
            finally:
                kernel.CloseHandle(pi.thread)
                kernel.CloseHandle(pi.process)
            output.seek(0)
            print(output.read().decode("utf-8", errors="replace"))
            return code.value
    finally:
        user.CloseDesktop(desktop)


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
