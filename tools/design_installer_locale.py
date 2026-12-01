"""Build a text-only Chinese MST for the pinned upstream MSI, without installing it.

Windows Installer applies this small transform to the original, verified package.
The cabinet, custom actions, format selection and registration remain upstream's.
"""
from contextlib import contextmanager
import ctypes as c
import hashlib
import json
from pathlib import Path
import re
import shutil

TRANSLATIONS = Path(__file__).with_name("design_installer_zh_CN.json")
# Only these display columns may change. Never translate conditions or identifiers.
TEXT_COLUMNS = {
    "Dialog": ["Title"], "Control": ["Text", "Help"], "RadioButton": ["Text", "Help"],
    "UIText": ["Text"], "LaunchCondition": ["Description"], "Feature": ["Title", "Description"],
}


class Database:
    """Small handle-owning wrapper for the Windows Installer database API."""
    def __init__(self, path, writable=False):
        self.api = c.WinDLL("msi")
        h, s, p = c.c_uint, c.c_wchar_p, c.POINTER(c.c_uint)
        for name, args in {
            "MsiOpenDatabaseW": [s, c.c_void_p, p],
            "MsiDatabaseOpenViewW": [h, s, p],
            "MsiRecordGetStringW": [h, h, s, p],
            "MsiRecordSetStringW": [h, h, s],
            "MsiRecordReadStream": [h, h, c.c_void_p, p],
            "MsiDatabaseImportW": [h, s, s],
            "MsiDatabaseGenerateTransformW": [h, h, s, c.c_int, c.c_int],
            "MsiCreateTransformSummaryInfoW": [h, h, s, c.c_int, c.c_int],
            "MsiDatabaseApplyTransformW": [h, s, c.c_int],
            "MsiGetSummaryInformationW": [h, s, h, p],
            "MsiSummaryInfoSetPropertyW": [h, h, h, c.c_int, c.c_void_p, s],
        }.items():
            getattr(self.api, name).argtypes = args
        self.handle = h()
        self.check(self.api.MsiOpenDatabaseW(str(path), 1 if writable else None, c.byref(self.handle)))

    @staticmethod
    def check(code):
        if code:
            raise RuntimeError(f"Windows Installer database error {code}")

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.api.MsiCloseHandle(self.handle)

    @contextmanager
    def view(self, query):
        view = c.c_uint()
        self.check(self.api.MsiDatabaseOpenViewW(self.handle, query, c.byref(view)))
        try:
            self.check(self.api.MsiViewExecute(view, 0))
            yield view
        finally:
            self.api.MsiCloseHandle(view)

    def records(self, view):
        while True:
            row = c.c_uint()
            code = self.api.MsiViewFetch(view, c.byref(row))
            if code == 259:  # ERROR_NO_MORE_ITEMS
                return
            self.check(code)
            try:
                yield row
            finally:
                self.api.MsiCloseHandle(row)

    def string(self, row, column):
        length = c.c_uint()
        code = self.api.MsiRecordGetStringW(row, column, None, c.byref(length))
        if code == 1804:  # Binary columns: compare contents without expanding payloads.
            digest = hashlib.sha256()
            while True:
                buffer, length = c.create_string_buffer(65536), c.c_uint(65536)
                self.check(self.api.MsiRecordReadStream(row, column, buffer, c.byref(length)))
                if not length.value:
                    return "sha256:" + digest.hexdigest()
                digest.update(buffer.raw[:length.value])
        if code not in (0, 234):
            self.check(code)
        length.value += 1
        value = c.create_unicode_buffer(length.value)
        self.check(self.api.MsiRecordGetStringW(row, column, value, c.byref(length)))
        return value.value

    def rows(self, table):
        with self.view(f"SELECT * FROM `{table}`") as view:
            columns = c.c_uint()
            self.check(self.api.MsiViewGetColumnInfo(view, 0, c.byref(columns)))
            try:
                names = [self.string(columns, i + 1) for i in range(self.api.MsiRecordGetFieldCount(columns))]
            finally:
                self.api.MsiCloseHandle(columns)
            return [dict(zip(names, [self.string(row, i + 1) for i in range(len(names))]))
                    for row in self.records(view)]


def translated(value, messages):
    # MSI font references and property substitutions must stay literal.
    prefix = re.match(r"^\{\\[^}]+\}", value)
    font = prefix.group() if prefix else ""
    text = value[len(font):]
    if text in messages:
        return font + messages[text]
    if (not text or text in {"AI", "PSD", "PSB", "EPS", "SVG", "PDF", "GB", "KB", "MB"}
            or text.startswith("WixUI_") or re.fullmatch(r"\[[A-Z_]+\]|(?:\{\d+\})+", text)):
        return value
    raise ValueError(f"Missing Chinese installer translation: {value!r}")


def build_transform(msi, directory):
    directory.mkdir(parents=True, exist_ok=True)
    localized, transform = directory / "localized.msi", directory / "zh-CN.mst"
    shutil.copyfile(msi, localized)
    messages = json.loads(TRANSLATIONS.read_text(encoding="utf-8"))
    # Switch the database code page before writing any Chinese text.
    codepage = directory / "codepage.idt"
    codepage.write_bytes(b"\r\n\r\n936\t_ForceCodepage\r\n")
    with Database(localized, True) as db:
        db.check(db.api.MsiDatabaseImportW(db.handle, str(directory), codepage.name))
        for table, text_columns in TEXT_COLUMNS.items():
            with db.view(f"SELECT * FROM `{table}`") as view:
                names = list(db.rows(table)[0])
                for row in db.records(view):
                    for name in text_columns:
                        column = names.index(name) + 1
                        old = db.string(row, column)
                        key = db.string(row, names.index("Key") + 1) if table == "UIText" else ""
                        new = messages[key] if key in messages else translated(old, messages)
                        if new != old:
                            db.check(db.api.MsiRecordSetStringW(row, column, new))
                    db.check(db.api.MsiViewModify(view, 2, row))  # MSIMODIFY_UPDATE
        # Keep ProductLanguage as part of the installed product's identity.
        # Changing it makes an existing 0.4.0 installation reject maintenance
        # with error 1638; the transform localizes authored UI only.
        with db.view("UPDATE `TextStyle` SET `FaceName`='Microsoft YaHei UI'"):
            pass
        summary = c.c_uint()
        db.check(db.api.MsiGetSummaryInformationW(db.handle, None, 2, c.byref(summary)))
        try:
            db.check(db.api.MsiSummaryInfoSetPropertyW(summary, 1, 2, 936, None, None))
            db.check(db.api.MsiSummaryInfoSetPropertyW(summary, 7, 30, 0, None, "x64;1033"))
            db.check(db.api.MsiSummaryInfoPersist(summary))
        finally:
            db.api.MsiCloseHandle(summary)
        db.check(db.api.MsiDatabaseCommit(db.handle))
        with Database(msi) as original:
            db.check(db.api.MsiDatabaseGenerateTransformW(db.handle, original.handle, str(transform), 0, 0))
            # Permit the required code-page change, validate the original ProductCode.
            db.check(db.api.MsiCreateTransformSummaryInfoW(db.handle, original.handle, str(transform), 32, 2))
    normalize_storage_time(transform)
    return transform.read_bytes()


def normalize_storage_time(path):
    """Clear OLE's build-time stamp through IStorage so the MST has a stable digest."""
    ole = c.OleDLL("ole32")
    ole.StgOpenStorage.argtypes = [c.c_wchar_p, c.c_void_p, c.c_uint, c.c_void_p,
                                  c.c_uint, c.POINTER(c.c_void_p)]
    ole.CoInitialize(None)
    storage = c.c_void_p()
    try:
        ole.StgOpenStorage(str(path), None, 0x12, None, 0, c.byref(storage))
        vtable = c.cast(storage, c.POINTER(c.POINTER(c.c_void_p))).contents
        try:
            zero = c.c_ulonglong(0)
            set_times = c.WINFUNCTYPE(c.c_long, c.c_void_p, c.c_wchar_p,
                                     c.c_void_p, c.c_void_p, c.c_void_p)(vtable[14])
            Database.check(set_times(storage, None, c.byref(zero), c.byref(zero), c.byref(zero)))
            Database.check(c.WINFUNCTYPE(c.c_long, c.c_void_p, c.c_uint)(vtable[9])(storage, 0))
        finally:
            c.WINFUNCTYPE(c.c_uint, c.c_void_p)(vtable[2])(storage)
    finally:
        ole.CoUninitialize()
