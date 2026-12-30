"""Check the actual offline design runtime without installing any extension."""
import hashlib
import os
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))
from prepare_design_preview import CACHE, MANIFEST, prepare


@unittest.skipUnless(os.name == "nt" and (CACHE / MANIFEST["msi"]["name"]).is_file(),
                     "requires the cached, pinned Windows MSI")
class DesignRuntimeTests(unittest.TestCase):
    def test_only_engine_and_extension_are_shipped(self):
        files = prepare()
        self.assertEqual(set(files), {"design-preview/" + f for f in
                                     ("thumb_viewer.dll", "pdfium.dll", "FreeViewDesign.dll")})
        for record in MANIFEST["files"]:
            data = files["design-preview/" + record["name"]]
            self.assertEqual(len(data), record["size"])
            self.assertEqual(hashlib.sha256(data).hexdigest(), record["sha256"])
        self.assertTrue(files["design-preview/FreeViewDesign.dll"].startswith(b"MZ"))
