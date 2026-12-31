"""Windows association contracts of the generated Inno Setup installer."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import uuid
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))
import build_installer as installer

ISCC = installer.INNO_DIR / "app" / "ISCC.exe"


def old_nsgo_id(app_id, extension):
    digest = hashlib.sha256(f"{app_id}.{extension}".encode()).hexdigest()
    return f"{app_id}.File.{digest[:16]}"


class InstallerAssociations(unittest.TestCase):
    def test_keep_shipped_ids_when_extensions_move(self):
        app_id = installer.setting("id")
        entries = installer.file_type_entries(app_id)
        ids = {label: prog_id for prog_id, label, _ in entries}
        for label, seed in (("Image", "jpg"), ("Comic archive", "zip"),
                            ("Design preview", "ai"), ("3D scene", "glb")):
            self.assertEqual(ids[label], old_nsgo_id(app_id, seed))
        # Prepending glb to the old blend list once changed the ID for every 3D file.
        lines = ["file_types:"]
        for _, label, exts in entries:
            lines.extend([f"  - name: {label}", f"    extensions: [{', '.join(reversed(exts))}]"])
        (ROOT / "_temp").mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=ROOT / "_temp") as tmp, patch.object(installer, "APP", Path(tmp)):
            (Path(tmp) / "nsgo.yaml").write_text("\n".join(lines), encoding="utf-8", newline="")
            reordered = installer.file_type_entries(app_id)
        self.assertEqual(ids, {label: prog_id for prog_id, label, _ in reordered})

    @unittest.skipUnless(os.name == "nt" and ISCC.is_file(), "requires the cached Inno Setup compiler")
    def test_upgrade_retires_only_our_old_recommendations(self):
        import ctypes
        import winreg

        app_id = installer.setting("id")
        test_id = uuid.uuid4().hex
        prefix = rf"Software\FreeView\Tests\{test_id}"
        (ROOT / "_temp").mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=ROOT / "_temp") as tmp:
            folder = Path(tmp)
            exe = folder / "FreeView.exe"
            exe.touch()
            # Compile only the generated registry and code sections. Redirect
            # every registry path into a disposable, non-association subtree.
            script = installer.render_iss("FreeView", app_id, "1", "Test", folder, folder, "test", folder / "none.ico")
            registry = script[script.index("[Registry]"):script.index("[Run]")]
            code = script[script.index("[Code]"):]
            fixture = f"""[Setup]
AppName=FreeView association test
AppVersion=1
DefaultDirName={folder}
OutputDir={folder}
OutputBaseFilename=test
PrivilegesRequired=lowest
ArchitecturesInstallIn64BitMode=x64compatible
Uninstallable=no
UsePreviousAppDir=no
[CustomMessages]
ViewerDescription=Test
"""
            source = folder / "test.iss"
            source.write_text(fixture + (registry + code).replace("Software\\", prefix + "\\"),
                              encoding="utf-8-sig", newline="\r\n")
            subprocess.run([ISCC, "/Q", source], check=True)

            def cleanup():
                with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\FreeView\Tests",
                                    0, winreg.KEY_ALL_ACCESS) as parent:
                    self.assertEqual(ctypes.windll.advapi32.RegDeleteTreeW(ctypes.c_void_p(int(parent)), test_id), 0)

            with winreg.CreateKey(winreg.HKEY_CURRENT_USER, prefix) as key:
                self.addCleanup(cleanup)

                def write(path, name, data):
                    with winreg.CreateKey(key, path) as k:
                        winreg.SetValueEx(k, name, 0, winreg.REG_SZ, data)

                def read(path, name):
                    with winreg.OpenKey(key, path) as k:
                        return winreg.QueryValueEx(k, name)[0]

                old_scene = app_id + ".3DScene"
                previous = {".blend": [old_scene, old_nsgo_id(app_id, "blend")],
                            ".jpg": [app_id + ".Image"], ".zip": [app_id + ".ComicArchive"]}
                command = r"Classes\{}\shell\open\command"
                choices = r"Classes\{}\OpenWithProgids"
                alias = folder / ".." / folder.name / exe.name
                for ext, handlers in previous.items():
                    for handler in handlers:
                        write(command.format(handler), "", f'"{alias}" "%1"')
                        write(choices.format(ext), handler, "")
                old_design = app_id + ".DesignPreview"
                other = f'"{folder / "other" / exe.name}" "%1"'
                write(command.format(old_design), "", other)
                write(choices.format(".pdf"), old_design, "")
                write(choices.format(".blend"), "Blender", "")
                write(choices.format(".blend1"), old_scene, "custom")
                for _ in range(2):
                    subprocess.run([sys.executable, ROOT / "tools/run_private.py", folder / "test.exe",
                                    "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART"], check=True)
                    for ext, handlers in previous.items():
                        current = read(app_id + r"\Capabilities\FileAssociations", ext)
                        self.assertEqual(read(choices.format(ext), current), "")
                        for handler in handlers:
                            with self.assertRaises(FileNotFoundError):
                                read(choices.format(ext), handler)
                            self.assertEqual(read(command.format(handler), ""), f'"{exe}" "%1"')
                    self.assertEqual(read(choices.format(".blend"), "Blender"), "")
                    self.assertEqual(read(choices.format(".blend1"), old_scene), "custom")
                    self.assertEqual(read(choices.format(".pdf"), old_design), "")
                    self.assertEqual(read(command.format(old_design), ""), other)
