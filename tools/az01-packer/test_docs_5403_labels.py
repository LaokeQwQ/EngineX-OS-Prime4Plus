"""5.4.0.3 docs name only settings the deck actually shows (issue #3 of the docs check).

The menu paths and setting names in the READMEs, the website and the manual are checked
against the screen labels that tools/ui-mod/build_packs.py builds and their translations
in tools/ui-mod/i18n.tsv.
"""

import pathlib
import re
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
BUILD_PACKS = (REPO_ROOT / "tools/ui-mod/build_packs.py").read_text(encoding="utf-8")
CURRENT_DOCS = ("README.md", "README.zh-CN.md", "README.zh-TW.md", "docs/release-notes-5.4.0.3.md")


def i18n():
    rows = {}
    for line in (REPO_ROOT / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines():
        if line.startswith("#") or "\t" not in line:
            continue
        cols = line.split("\t")
        rows[cols[0]] = cols
    return rows


def website_current():
    # Everything before any archived history (or the full file when history is removed) describes the current screens.
    text = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
    return text[: text.index('id: "r2-official"')] if 'id: "r2-official"' in text else text


def manual_section2():
    text = (REPO_ROOT / "docs/manual/01-feature-inventory-and-ui-spec.md").read_text(encoding="utf-8")
    start = text.index("## 2. ")
    return text[start : text.index("\n## 3.", start)]


def fix_records():
    """docs/ISSUE-FIXES-5.4.0.3.md and the record of every later release (5.4.0.4, ...), oldest first."""
    def version(path):
        return tuple(int(x) for x in path.name[len("ISSUE-FIXES-"):-len(".md")].split("."))
    found = []
    for path in (REPO_ROOT / "docs").glob("ISSUE-FIXES-5.4.0.*.md"):
        try:
            v = version(path)
        except ValueError:
            continue
        if v >= (5, 4, 0, 3):
            found.append((v, path))
    return [path for _, path in sorted(found)]


def menu_leaves(text):
    for m in re.finditer(r"`([^`\n]*? → [^`\n]*)`", text):
        yield m.group(1), m.group(1).split("→")[-1].strip()


class Docs5403LabelsTest(unittest.TestCase):
    def docs(self):
        out = {name: (REPO_ROOT / name).read_text(encoding="utf-8") for name in CURRENT_DOCS}
        out["docs/site/content.js (current part)"] = website_current()
        out["manual section 2"] = manual_section2()
        return out

    def test_no_menu_path_ends_in_the_retired_color_fx_style_row(self):
        # Since 5.4.0.2 the row is "Global Color FX Style" (plus one "Color FX: <button>" row per button);
        # the screens no longer show a row called "Color FX Style" in any language.
        self.assertNotIn('text: "Color FX Style"', BUILD_PACKS)
        self.assertIn('text: "Global Color FX Style"', BUILD_PACKS)
        retired = set(i18n()["Color FX Style"][:3])
        for name, text in self.docs().items():
            for path, leaf in menu_leaves(text):
                self.assertNotIn(leaf, retired, f"{name}: `{path}` names a row the deck no longer shows")

    def test_5403_highlights_do_not_call_the_style_list_color_fx_style(self):
        retired = i18n()["Color FX Style"]
        for name, text in self.docs().items():
            for label in retired[:3]:
                self.assertNotIn(f"`{label}` 列表", text, name)
                self.assertNotIn(f"`{label}` 清單", text, name)
                self.assertNotIn(f"`{label}` list", text, name)

    def test_manual_lists_the_5403_settings_with_their_screen_names(self):
        sec2 = manual_section2()
        rows = i18n()
        self.assertNotIn('text: "Color FX Engine"', BUILD_PACKS)
        for label in ("Analysis Engine", "Color FX Button", "Global Color FX Style"):
            self.assertIn(f'text: "{label}"', BUILD_PACKS, label)
            self.assertIn(f"`{label}`", sec2, f"manual section 2 is missing {label}")
            for translation in rows[label][1:3]:
                self.assertIn(translation, sec2, f"manual section 2 is missing {translation}")
        self.assertIn("`official`", sec2)  # stemsTarget default (scStemsTarget: "official")

    def test_chinese_5403_highlights_use_the_chinese_screen_names(self):
        rows = i18n()
        for name, col in (("README.zh-CN.md", 1), ("README.zh-TW.md", 2)):
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            start = text.index("### 5.4.0.3")
            end = text.index("### 5.4.0.2") if "### 5.4.0.2" in text else text.index("\n---", start)
            section = text[start:end]
            for english in ("Hide Roll Triplets (1/4T, 1/2T)", "Sync Guard Tolerance", "Analyze"):
                label = rows[english][col].split("（")[0]
                self.assertIn(f"`{label}`", section, f"{name}: 5.4.0.3 highlights should name {english!r} as {label!r}")

    def test_no_pending_merge_marker_is_left_in_the_release_docs(self):
        # The docs lane wrote PENDING-MERGE(lane/...) markers for lanes that were not merged yet;
        # the final integration deletes each one once its lane is in. None may ship.
        for name in CURRENT_DOCS + ("docs/site/content.js", "docs/manual/01-feature-inventory-and-ui-spec.md"):
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            lines = [n for n, line in enumerate(text.splitlines(), 1) if "PENDING-MERGE" in line]
            self.assertEqual(lines, [], f"{name}: PENDING-MERGE marker left on line(s) {lines}")

    def test_analysis_engine_upgrade_and_fallback_wording_is_pinned(self):
        docs = self.docs()
        notes = docs["docs/release-notes-5.4.0.3.md"]
        site = docs["docs/site/content.js (current part)"]

        # An upgrade ignores the retired 5.4.0.2 switch. The DJ must opt in
        # again through Analysis Engine when BeatGridX is wanted.
        self.assertIn("starts on `Engine` after the upgrade (also if `AI Beatgrid` was on)", notes)
        self.assertIn("choose `BeatGridX` there to use it", notes)
        self.assertIn("升级后这里一律为 `Engine`（之前开过 `AI 节拍网格` 也一样）", site)
        self.assertIn("要使用 BeatGridX 请在这里选择 `BeatGridX`", site)
        self.assertIn("升級後這裡一律為 `Engine`（之前開過 `AI 節拍網格` 也一樣）", site)
        self.assertIn("要使用 BeatGridX 請在這裡選擇 `BeatGridX`", site)

        # BeatGridX gets one duration-scaled attempt. A timeout or failure is
        # followed by stock Engine analysis and may therefore take longer than
        # Engine alone; the old unconditional promise must not return.
        budget = "max(20 seconds, 10% of the estimated track length + 20 seconds)"
        self.assertIn(budget, notes)
        self.assertIn("the track can take longer than with Engine alone", notes)
        self.assertNotIn("you never wait longer than on stock", notes)
        self.assertIn("服务给 BeatGridX 一次分析预算：估算曲目时长的 10% 加 20 秒，最低 20 秒", site)
        self.assertIn("整首曲目可能比只用 Engine 更久", site)
        self.assertIn("服務給 BeatGridX 一次分析預算：估算曲目時長的 10% 加 20 秒，最低 20 秒", site)
        self.assertIn("整首曲目可能比只用 Engine 更久", site)
        self.assertIn("the service gives BeatGridX one budget of max(20 seconds, 10% of the estimated track length + 20 seconds)", site)
        self.assertIn("the track can take longer than with Engine alone", site)
        self.assertNotIn("you never wait longer than on stock", site)


    def test_release_notes_name_every_reason_the_stems_manager_keeps_a_row_without_actions(self):
        # The Console lists such rows with a stemsMgrBlock_<code> text and no Delete / Recalculate. The release notes
        # named only the twin-library case, so a DJ with a read-only stick or a twice-exported Desktop track saw rows
        # they could not change and no word on why in the notes.
        catalog = (REPO_ROOT / "internal/stems/catalog.go").read_text(encoding="utf-8")
        codes = set(re.findall(r'\bBlocked\w+\s*=\s*"(\w+)"', catalog))
        self.assertGreaterEqual(len(codes), 4, codes)
        phrases = {
            "twin_library": "same library ID",
            "linked_database": "link to another library",
            "read_only": "read-only drive",
            "drive_unverified": "drive the deck cannot identify",
            "audio_missing": "audio file is missing",
            "shared_origin": "two tracks of one library",
        }
        # Why a Stems file without a song is kept (#538) came after 5.4.0.3: the notes of the version that ships it explain
        # these, not 5.4.0.3's.
        later = {"leftover_name", "leftover_claimed", "leftover_unreadable", "leftover_preparing", "leftover_empty",
                 "leftover_in_use", "leftover_failed"}
        self.assertLessEqual(later, codes, "a code listed as later is not in the catalog")
        self.assertEqual(codes - later, set(phrases), "a new blocked-row code needs its phrase here and in the release notes")
        notes = (REPO_ROOT / "docs/release-notes-5.4.0.3.md").read_text(encoding="utf-8")
        bullet = next(line for line in notes.splitlines() if line.startswith("- **Stems Manager in the Web Console**"))
        for code, phrase in sorted(phrases.items()):
            self.assertIn(phrase, bullet, f"the Stems Manager note does not explain {code}")

    def test_fix_record_cites_every_new_regression_row(self):
        # Section 1 of the fix record maps each change to its checklist rows; rows 645 and 646 (the Stems Manager
        # review rounds) were walked in Appendix A but cited by no change.
        checklist = (REPO_ROOT / "docs/REGRESSION-CHECKLIST.md").read_text(encoding="utf-8")
        rows = sorted(int(n) for n in re.findall(r"(?m)^\| *(\d+) *\|", checklist))
        new_rows = [n for n in rows if n >= 600]
        self.assertTrue(new_rows)
        # Rows added after 5.4.0.3 shipped are cited by the record of the release that ships them
        # (docs/ISSUE-FIXES-5.4.0.4.md and later), with the same section 1 layout.
        cited = set()
        for record_path in fix_records():
            record = record_path.read_text(encoding="utf-8")
            section = record[record.index("## 1. ") : record.index("## 1b.")]
            for line in section.splitlines():
                cells = [c.strip() for c in line.split("|")]
                if len(cells) < 4 or not cells[1].startswith("**"):
                    continue
                for a, b in re.findall(r"(\d{3,})(?:\s*[–-]\s*(\d{3,}))?", cells[3]):
                    cited.update(range(int(a), int(b or a) + 1))
        self.assertEqual([n for n in new_rows if n not in cited], [], "checklist rows no change in section 1 cites")

if __name__ == "__main__":
    unittest.main()
