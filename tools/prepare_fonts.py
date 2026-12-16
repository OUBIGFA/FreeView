"""Prepare and verify FreeView's process-private static UI font subsets.

Fonts are subset by Unicode role (digits: Google Sans Code, Latin/UI symbols:
Google Sans, CJK: Noto Sans SC), renamed to private family names so they never
collide with system fonts, and repaired so OS/2.usWeightClass and STAT.wght
match exactly (notably Google Sans SemiBold 600) to prevent synthetic bolding.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import sys

from fontTools import subset
from fontTools.ttLib import TTFont
from fontTools.ttLib.tables import otTables

ROOT = Path(__file__).resolve().parents[1]
MANIFEST_PATH = ROOT / "third_party/fonts/manifest.json"
LOCAL_SOURCES = ROOT / ".local/fonts/sources"


def digits_unicodes():
    return list(range(0x0030, 0x003A))


def latin_unicodes():
    chars = set()
    # Basic Latin + Latin-1 Supplement + Latin Extended-A
    chars.update(range(0x0020, 0x007F))
    chars.update(range(0x00A0, 0x0180))
    # General Punctuation, Currency, Arrows, Math/UI symbols
    chars.update(range(0x2000, 0x2070))
    chars.update(range(0x2190, 0x2200))
    chars.update({0x20AC, 0x2122, 0x2212, 0x221E, 0x2248, 0x2260, 0x2264, 0x2265,
                  0x2303, 0x2318, 0x2325, 0x232B, 0x238B, 0x23CE, 0x2423, 0x25CB,
                  0x25CF, 0x2713, 0x2715, 0x21E7})
    # Exclude ASCII digits so Google Sans Code always wins for 0-9.
    chars.difference_update(digits_unicodes())
    return sorted(chars)


def cjk_unicodes(root=ROOT):
    chars = set()
    for high in range(0xB0, 0xF8):
        for low in range(0xA1, 0xFF):
            try:
                chars.add(ord(bytes([high, low]).decode("gb2312")))
            except UnicodeDecodeError:
                pass
    for first, last in ((0x3000, 0x303F), (0xFF00, 0xFFEF)):
        chars.update(range(first, last + 1))
    for locale in sorted((root / "cmd/freeview/locales").glob("*.yaml")):
        for ch in locale.read_text(encoding="utf-8"):
            code = ord(ch)
            if code >= 0x2E80:
                chars.add(code)
    # Keep ASCII digits and Latin strictly out of the CJK face.
    chars.difference_update(range(0x0000, 0x0080))
    return sorted(chars)


def unicodes_for_role(role, root=ROOT):
    if role == "digits":
        return digits_unicodes()
    if role == "latin":
        return latin_unicodes()
    if role == "cjk":
        return cjk_unicodes(root)
    raise ValueError(f"unknown font role: {role}")


def set_name_record(name_table, name_id, value):
    name_table.setName(value, name_id, 3, 1, 0x0409)
    name_table.setName(value, name_id, 1, 0, 0)


def fix_names_and_weights(font, family, postscript, weight, style):
    os2 = font["OS/2"]
    head = font["head"]
    name_table = font["name"]

    os2.usWeightClass = weight
    # Preserve USE_TYPO_METRICS (bit 7) and WWS (bit 8); set exact RIBBI bits.
    fs = os2.fsSelection & ~0x0061  # clear ITALIC (0x01), BOLD (0x20), REGULAR (0x40)
    if weight == 700:
        fs |= 0x0020
        head.macStyle = (head.macStyle & ~0x0003) | 0x0001
        ribbi_family, ribbi_subfamily = family, "Bold"
    elif weight == 400:
        fs |= 0x0040
        head.macStyle &= ~0x0003
        ribbi_family, ribbi_subfamily = family, "Regular"
    else:
        fs |= 0x0040
        head.macStyle &= ~0x0003
        ribbi_family, ribbi_subfamily = f"{family} {style}", "Regular"
    os2.fsSelection = fs

    # Remove conflicting legacy name IDs we are rewriting across platforms.
    for nid in (1, 2, 3, 4, 6, 16, 17, 21, 22, 25):
        name_table.names = [r for r in name_table.names if r.nameID != nid]

    ps_name = f"{postscript}-{style}"
    full_name = f"{family} {style}" if style != "Regular" else f"{family} Regular"
    set_name_record(name_table, 1, ribbi_family)
    set_name_record(name_table, 2, ribbi_subfamily)
    set_name_record(name_table, 3, f"FreeView:{ps_name}")
    set_name_record(name_table, 4, full_name)
    set_name_record(name_table, 6, ps_name)
    set_name_record(name_table, 16, family)
    set_name_record(name_table, 17, style)
    set_name_record(name_table, 21, family)
    set_name_record(name_table, 22, style)

    ensure_stat_wght(font, weight, style)


def ensure_stat_wght(font, weight, style):
    if "STAT" not in font:
        raise ValueError("font has no STAT table")
    stat = font["STAT"].table
    axes = stat.DesignAxisRecord.Axis if stat.DesignAxisRecord else []
    wght_idx = next((idx for idx, axis in enumerate(axes) if axis.AxisTag == "wght"), None)
    if wght_idx is None:
        raise ValueError("STAT table has no wght axis")
    if stat.AxisValueArray is None:
        stat.AxisValueArray = otTables.AxisValueArray()
        stat.AxisValueArray.AxisValue = []

    values = stat.AxisValueArray.AxisValue
    matched = False
    for av in values:
        if av.Format in (1, 2, 3) and av.AxisIndex == wght_idx:
            if av.Format == 2:
                av.NominalValue = float(weight)
            else:
                av.Value = float(weight)
            av.Flags = 0x0002 if weight == 400 else 0
            matched = True
        elif av.Format in (1, 2, 3):
            # Static subsets have fixed non-weight axes; mark them elidable so
            # DirectWrite keeps the WWS family name equal to nameID 16/21.
            av.Flags |= 0x0002
    if not matched:
        style_name_id = font["name"].addName(style, platforms=((3, 1, 0x0409), (1, 0, 0)))
        av = otTables.AxisValue()
        av.Format = 1
        av.AxisIndex = wght_idx
        av.Flags = 0x0002 if weight == 400 else 0
        av.ValueNameID = style_name_id
        av.Value = float(weight)
        values.append(av)
    stat.AxisValueCount = len(values)


def verify_output_font(path, expected_family, expected_weight, role):
    font = TTFont(path)
    os2 = font["OS/2"]
    if os2.usWeightClass != expected_weight:
        raise ValueError(f"{path}: OS/2.usWeightClass={os2.usWeightClass}, want {expected_weight}")
    if "STAT" not in font:
        raise ValueError(f"{path}: missing STAT table")
    stat = font["STAT"].table
    axes = stat.DesignAxisRecord.Axis if stat.DesignAxisRecord else []
    wght_idx = next((idx for idx, axis in enumerate(axes) if axis.AxisTag == "wght"), None)
    if wght_idx is None:
        raise ValueError(f"{path}: STAT missing wght axis")
    wght_values = []
    for av in (stat.AxisValueArray.AxisValue if stat.AxisValueArray else []):
        if av.Format in (1, 3) and av.AxisIndex == wght_idx:
            wght_values.append(float(av.Value))
        elif av.Format == 2 and av.AxisIndex == wght_idx:
            wght_values.append(float(av.NominalValue))
    if float(expected_weight) not in wght_values:
        raise ValueError(f"{path}: STAT.wght={wght_values}, want {expected_weight}")
    n16 = font["name"].getName(16, 3, 1, 0x0409)
    if n16 is None or n16.toUnicode() != expected_family:
        raise ValueError(f"{path}: typographic family={n16}, want {expected_family}")
    cmap = set(font.getBestCmap().keys())
    if role == "digits":
        if cmap != set(digits_unicodes()):
            raise ValueError(f"{path}: digits cmap mismatch ({len(cmap)} glyphs)")
    elif role == "latin":
        if cmap & set(digits_unicodes()):
            raise ValueError(f"{path}: latin font unexpectedly contains digits")
        if not {ord("A"), ord("T"), ord("F"), ord("y")}.issubset(cmap):
            raise ValueError(f"{path}: latin font missing basic Latin glyphs")
    elif role == "cjk":
        if cmap & set(range(0x0020, 0x007F)):
            raise ValueError(f"{path}: cjk font unexpectedly contains ASCII")
        if not {ord("设"), ord("置"), ord("图"), ord("片")}.issubset(cmap):
            raise ValueError(f"{path}: cjk font missing basic CJK glyphs")


def resolve_source_root(explicit=None):
    candidates = []
    if explicit:
        candidates.append(Path(explicit))
    if env := os.environ.get("FREEVIEW_FONT_SOURCE"):
        candidates.append(Path(env))
    candidates.append(LOCAL_SOURCES)
    for cand in candidates:
        if cand.is_dir():
            return cand
    return None


def subset_and_fix(source_path, target_path, entry, root=ROOT):
    options = subset.Options()
    options.layout_features = ["*"]
    options.name_IDs = ["*"]
    options.name_legacy = True
    options.name_languages = ["*"]
    options.hinting = True
    options.recalc_timestamp = False
    font = subset.load_font(str(source_path), options)
    subsetter = subset.Subsetter(options)
    subsetter.populate(unicodes=unicodes_for_role(entry["role"], root))
    subsetter.subset(font)
    fix_names_and_weights(font, entry["family"], entry["postscript"], entry["weight"], entry["style"])
    target_path.parent.mkdir(parents=True, exist_ok=True)
    subset.save_font(font, str(target_path), options)
    verify_output_font(target_path, entry["family"], entry["weight"], entry["role"])


def prepare(source_root=None, root=ROOT, build_embedded=False, rebuild_cjk=False):
    manifest = json.loads((root / "third_party/fonts/manifest.json").read_text(encoding="utf-8"))
    embedded_dir = root / manifest["embeddedDir"]
    cjk_dir = root / manifest["cjkOutputDir"]
    cjk_dir.mkdir(parents=True, exist_ok=True)

    cjk_entries = [entry for entry in manifest["fonts"] if entry["role"] == "cjk"]
    embedded_entries = [entry for entry in manifest["fonts"] if entry["role"] != "cjk"]
    src_root = resolve_source_root(source_root)

    if build_embedded:
        if src_root is None:
            raise RuntimeError("Provide --source or FREEVIEW_FONT_SOURCE containing the pinned source fonts")
        for entry in embedded_entries:
            src = src_root / entry["source"]
            if not src.is_file() or hashlib.sha256(src.read_bytes()).hexdigest() != entry["sourceSha256"]:
                raise RuntimeError(f"Source font missing or checksum mismatch: {src}")
            subset_and_fix(src, embedded_dir / entry["output"], entry, root)
    else:
        for entry in embedded_entries:
            verify_output_font(embedded_dir / entry["output"], entry["family"], entry["weight"], entry["role"])

    stamp_path = cjk_dir / "source.sha256"
    wanted_stamp = "\n".join(f"{e['sourceSha256']}  {e['output']}" for e in cjk_entries) + "\n"
    need_cjk = (not stamp_path.is_file() or stamp_path.read_text(encoding="utf-8") != wanted_stamp
                or rebuild_cjk or not all((cjk_dir / e["output"]).is_file() for e in cjk_entries))
    if need_cjk:
        if src_root is None:
            raise RuntimeError("CJK subset fonts not cached in .local/fonts/noto-sans-sc; provide --source or FREEVIEW_FONT_SOURCE")
        for entry in cjk_entries:
            src = src_root / entry["source"]
            if not src.is_file() or hashlib.sha256(src.read_bytes()).hexdigest() != entry["sourceSha256"]:
                raise RuntimeError(f"Source font missing or checksum mismatch: {src}")
            subset_and_fix(src, cjk_dir / entry["output"], entry, root)
        stamp_path.write_text(wanted_stamp, encoding="utf-8", newline="\n")
    else:
        for entry in cjk_entries:
            verify_output_font(cjk_dir / entry["output"], entry["family"], entry["weight"], entry["role"])

    return {"fonts/noto-sans-sc/" + entry["output"]: (cjk_dir / entry["output"]).read_bytes()
            for entry in cjk_entries}


def all_resources(source_root=None, root=ROOT):
    """Return all 12 static UI font files mapped to their installer resource paths."""
    resources = prepare(source_root=source_root, root=root, build_embedded=False)
    manifest = json.loads((root / "third_party/fonts/manifest.json").read_text(encoding="utf-8"))
    embedded_dir = root / manifest["embeddedDir"]
    for entry in manifest["fonts"]:
        if entry["role"] != "cjk":
            resources["fonts/" + entry["output"]] = (embedded_dir / entry["output"]).read_bytes()
    return resources


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, help="directory containing Google_Sans, Google_Sans_Code and Noto_Sans_SC")
    parser.add_argument("--rebuild-embedded", action="store_true", help="regenerate embedded Digits/Latin TTFs in cmd/freeview/fonts")
    parser.add_argument("--rebuild-cjk", action="store_true", help="regenerate cached CJK subset TTFs in .local/fonts/noto-sans-sc")
    parser.add_argument("--verify", action="store_true", help="verify all prepared embedded and CJK font outputs")
    args = parser.parse_args()
    cjk = prepare(source_root=args.source, build_embedded=args.rebuild_embedded, rebuild_cjk=args.rebuild_cjk)
    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    print(f"Verified {len(manifest['fonts'])} static UI fonts ({len(cjk)} CJK resource files)")
    for entry in manifest["fonts"]:
        if entry["role"] != "cjk":
            path = ROOT / manifest["embeddedDir"] / entry["output"]
            data = path.read_bytes()
            print(f"  {path.relative_to(ROOT).as_posix()}  {len(data)} bytes  sha256 {hashlib.sha256(data).hexdigest()}")


if __name__ == "__main__":
    main()
