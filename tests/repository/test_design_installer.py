"""Verify the bundled language transform against the real pinned MSI, without installing it."""
import os
import hashlib
import json
from pathlib import Path
import shutil
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))
from prepare_design_preview import CACHE, MANIFEST, prepare
from design_installer_locale import Database, TEXT_COLUMNS


@unittest.skipUnless(os.name == "nt" and (CACHE / MANIFEST["msi"]["name"]).is_file(),
                     "requires the cached, pinned Windows MSI")
class DesignInstallerTests(unittest.TestCase):
    def test_bundle_contains_chinese_translation(self):
        files = prepare()
        self.assertIn("design-preview/zh-CN.mst", list(files))
        transform = files["design-preview/zh-CN.mst"]
        self.assertEqual(hashlib.sha256(transform).hexdigest(), MANIFEST["chineseTransform"]["sha256"])

    def test_translation_changes_only_display_columns(self):
        prepare()
        directory = ROOT / "_temp" / f"design-installer-tests-{os.getpid()}"
        directory.mkdir(parents=True, exist_ok=True)
        original = CACHE / MANIFEST["msi"]["name"]
        localized = directory / "applied.msi"
        shutil.copyfile(original, localized)
        with Database(localized, True) as db:
            db.check(db.api.MsiDatabaseApplyTransformW(db.handle, str(CACHE / "localization/zh-CN.mst"), 32))
            db.check(db.api.MsiDatabaseCommit(db.handle))
        with Database(original) as english, Database(localized) as chinese:
            self.assertEqual(english.rows("_Tables"), chinese.rows("_Tables"))
            for table in english.rows("_Tables"):
                name = table["Name"]
                before, after = english.rows(name), chinese.rows(name)
                self.assertEqual(len(before), len(after), name)
                allowed = TEXT_COLUMNS.get(name, [])
                if name == "TextStyle":
                    allowed = ["FaceName"]
                # Ignore only translated display cells; compare every behavioral cell.
                def unchanged(rows):
                    result = []
                    for row in rows:
                        result.append({k: v for k, v in row.items() if k not in allowed})
                    return sorted(json.dumps(row, sort_keys=True) for row in result)
                self.assertEqual(unchanged(before), unchanged(after), name)
            controls = {(r["Dialog_"], r["Control"]): r["Text"] for r in chinese.rows("Control")}
            self.assertEqual(controls["FormatsDlg", "PDF"], "PDF（仅缩略图）")
            self.assertIn("取消勾选", controls["FormatsDlg", "Description"])
            self.assertIn("更改", controls["MaintenanceTypeDlg", "ChangeButton"])
            self.assertIn("安装已取消", controls["UserExit", "Title"])
            self.assertEqual(dict((r["Property"], r["Value"]) for r in chinese.rows("Property"))["ProductLanguage"], "1033")


if __name__ == "__main__":
    unittest.main()
