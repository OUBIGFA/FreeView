"""Render MSI dialogs on a private desktop, without running any install actions.

Usage: python tests/desktop/design-installer.py --output <ignored-directory>
Requires the pinned MSI cache, the generated MST and Pillow.
"""
import argparse
import ctypes as c
from ctypes import wintypes as w
from pathlib import Path
import shutil
import subprocess
import sys
import time

from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))
from design_installer_locale import Database
from prepare_design_preview import CACHE, MANIFEST, prepare


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--child", action="store_true", help=argparse.SUPPRESS)
    args = parser.parse_args()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)

    user, gdi, kernel = c.WinDLL("user32"), c.WinDLL("gdi32"), c.WinDLL("kernel32")
    callback_type = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)
    for api, name, signature, result in [
        (user, "CreateDesktopW", [w.LPCWSTR, c.c_void_p, c.c_void_p, w.DWORD, w.DWORD, c.c_void_p], w.HANDLE),
        (user, "GetThreadDesktop", [w.DWORD], w.HANDLE),
        (user, "SetThreadDesktop", [w.HANDLE], w.BOOL),
        (user, "CloseDesktop", [w.HANDLE], w.BOOL),
        (user, "EnumDesktopWindows", [w.HANDLE, callback_type, w.LPARAM], w.BOOL),
        (user, "GetWindowThreadProcessId", [w.HWND, c.POINTER(w.DWORD)], w.DWORD),
        (user, "IsWindowVisible", [w.HWND], w.BOOL),
        (user, "GetClientRect", [w.HWND, c.POINTER(w.RECT)], w.BOOL),
        (user, "GetDC", [w.HWND], w.HDC),
        (user, "ReleaseDC", [w.HWND, w.HDC], c.c_int),
        (user, "PrintWindow", [w.HWND, w.HDC, w.UINT], w.BOOL),
        (user, "GetClassNameW", [w.HWND, w.LPWSTR, c.c_int], c.c_int),
        (gdi, "CreateCompatibleDC", [w.HDC], w.HDC),
        (gdi, "CreateCompatibleBitmap", [w.HDC, c.c_int, c.c_int], w.HBITMAP),
        (gdi, "SelectObject", [w.HDC, w.HANDLE], w.HANDLE),
        (gdi, "GetDIBits", [w.HDC, w.HBITMAP, w.UINT, w.UINT, c.c_void_p, c.c_void_p, w.UINT], c.c_int),
        (gdi, "DeleteObject", [w.HANDLE], w.BOOL),
        (gdi, "DeleteDC", [w.HDC], w.BOOL),
    ]:
        getattr(api, name).argtypes, getattr(api, name).restype = signature, result
    if not args.child:
        # The process must start on the private desktop: MSI creates its own UI
        # thread, so moving only Python's main thread would not isolate it.
        class Startup(c.Structure):
            _fields_ = [("cb", w.DWORD), ("reserved", w.LPWSTR), ("desktop", w.LPWSTR),
                        ("title", w.LPWSTR), ("geometry", w.DWORD * 7), ("show", w.WORD),
                        ("reservedSize", w.WORD), ("reservedBytes", c.c_void_p), ("handles", w.HANDLE * 3)]
        class Process(c.Structure):
            _fields_ = [("process", w.HANDLE), ("thread", w.HANDLE), ("pid", w.DWORD), ("tid", w.DWORD)]
        kernel.CreateProcessW.argtypes = [w.LPCWSTR, w.LPWSTR, c.c_void_p, c.c_void_p, w.BOOL,
                                         w.DWORD, c.c_void_p, w.LPCWSTR, c.POINTER(Startup), c.POINTER(Process)]
        kernel.WaitForSingleObject.argtypes = [w.HANDLE, w.DWORD]
        kernel.GetExitCodeProcess.argtypes = [w.HANDLE, c.POINTER(w.DWORD)]
        kernel.TerminateProcess.argtypes = [w.HANDLE, w.UINT]
        kernel.CloseHandle.argtypes = [w.HANDLE]
        name = f"freeview-msi-preview-{kernel.GetCurrentProcessId()}"
        private = user.CreateDesktopW(name, None, None, 0, 0x10000000, None)
        if not private:
            raise c.WinError()
        startup, process = Startup(), Process()
        startup.cb, startup.desktop = c.sizeof(startup), name
        command = c.create_unicode_buffer(subprocess.list2cmdline([sys.executable, "-X", "utf8", __file__, "--child", "--output", str(output)]))
        try:
            if not kernel.CreateProcessW(None, command, None, None, False, 0, None, None, c.byref(startup), c.byref(process)):
                raise c.WinError()
            try:
                if kernel.WaitForSingleObject(process.process, 45000) != 0:
                    kernel.TerminateProcess(process.process, 1)
                    raise RuntimeError("MSI preview timed out")
                code = w.DWORD()
                if not kernel.GetExitCodeProcess(process.process, c.byref(code)):
                    raise c.WinError()
                if code.value:
                    raise RuntimeError(f"MSI preview failed: {code.value}")
            finally:
                kernel.CloseHandle(process.thread)
                kernel.CloseHandle(process.process)
        finally:
            user.CloseDesktop(private)
        return

    desktop = user.GetThreadDesktop(kernel.GetCurrentThreadId())
    prepare()
    source = CACHE / MANIFEST["msi"]["name"]
    translated = output / "zh-CN.msi"
    shutil.copyfile(source, translated)
    with Database(translated, True) as db:
        db.check(db.api.MsiDatabaseApplyTransformW(db.handle, str(CACHE / "localization/zh-CN.mst"), 32))
        db.check(db.api.MsiDatabaseCommit(db.handle))

    def capture(path):
        found = []
        @callback_type
        def visit(hwnd, _):
            pid = w.DWORD()
            user.GetWindowThreadProcessId(hwnd, c.byref(pid))
            classname = c.create_unicode_buffer(128)
            user.GetClassNameW(hwnd, classname, len(classname))
            if pid.value == kernel.GetCurrentProcessId() and user.IsWindowVisible(hwnd) and classname.value == "MsiDialogCloseClass":
                found.append(hwnd)
            return True
        user.EnumDesktopWindows(desktop, visit, 0)
        if len(found) != 1:
            raise RuntimeError(f"expected one preview dialog, got {len(found)}")
        hwnd, rect = found[0], w.RECT()
        user.GetClientRect(hwnd, c.byref(rect))
        width, height = rect.right, rect.bottom
        dc = user.GetDC(hwnd)
        memory = gdi.CreateCompatibleDC(dc)
        bitmap = gdi.CreateCompatibleBitmap(dc, width, height)
        previous = gdi.SelectObject(memory, bitmap)
        try:
            if not user.PrintWindow(hwnd, memory, 3):
                raise c.WinError()
            # BITMAPINFOHEADER: top-down BGRA pixels, no palette.
            import struct
            info = c.create_string_buffer(struct.pack("<IiiHHIIiiII", 40, width, -height, 1, 32, 0, width * height * 4, 0, 0, 0, 0))
            pixels = c.create_string_buffer(width * height * 4)
            gdi.SelectObject(memory, previous)
            if gdi.GetDIBits(dc, bitmap, 0, height, pixels, info, 0) != height:
                raise c.WinError()
            Image.frombytes("RGB", (width, height), pixels.raw, "raw", "BGRX").save(path)
        finally:
            gdi.SelectObject(memory, previous)
            gdi.DeleteObject(bitmap)
            gdi.DeleteDC(memory)
            user.ReleaseDC(hwnd, dc)

    for language, package in [("en", source), ("zh-CN", translated)]:
        with Database(package) as db:
            db.api.MsiPreviewDialogW.argtypes = [c.c_uint, c.c_wchar_p]
            for dialog in ("WelcomeDlg", "FormatsDlg", "VerifyReadyDlg", "MaintenanceTypeDlg", "CancelDlg", "ExitDialog"):
                preview = c.c_uint()
                db.check(db.api.MsiEnableUIPreview(db.handle, c.byref(preview)))
                try:
                    db.check(db.api.MsiPreviewDialogW(preview, dialog))
                    deadline = time.monotonic() + 0.2
                    while time.monotonic() < deadline:
                        message = w.MSG()
                        while user.PeekMessageW(c.byref(message), None, 0, 0, 1):
                            user.TranslateMessage(c.byref(message))
                            user.DispatchMessageW(c.byref(message))
                        time.sleep(0.01)
                    capture(output / f"{language}-{dialog}.png")
                    print(language, dialog, "rendered", flush=True)
                finally:
                    db.api.MsiCloseHandle(preview)


if __name__ == "__main__":
    main()
