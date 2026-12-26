#!/usr/bin/env python3
"""The Mod "Open Decks Manager" on one model, in the real Engine, with a finger (#587).

    SHADOW_TWIN_WORK=/var/tmp/od-JP24 SHADOW_TWIN_BOARD=JP24 SHADOW_TWIN_CARD=card0 SHADOW_TWIN_PANEL=90 \
        python3 tools/shadow-twin/check_open_decks.py --pictures DIR docs/mods/packages/open-decks-1.1.0.tar.gz

What a DJ does with it: songs on two decks, the Mod on, Engine again, the manager from the clock, a name with Engine's keyboard up, four DJs, START, the bar with
the decks on the screen and in the browser, the warnings, Control Center, another start of Engine, UI Scale, and the Mod off again. A line says FAIL when
something in the bar lies on something else or outside, when a touch does nothing, when a name or the time is lost.
Exit code 1 when a line says FAIL."""
import json
import os
import re
import subprocess
import sys
import time
from contextlib import suppress
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.argv.insert(1, "--reuse") if os.environ.get("OD_REUSE") else None
import check_mod_screens  # noqa: E402
from PIL import Image  # noqa: E402
import check_track_screen as page  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import wait_for  # noqa: E402
from check_rb_no_reanalysis import squeeze  # noqa: E402

SIDE = check_mod_screens.SIDE
NAMES = ["Mia", "Nevaluoto & Friends b2b AEON", "DJ Zoë 小明", "The Very Long Name Of A Whole Crew"]
JS = """(() => {""" + page.HELP + """ %s })()"""
# Everything that is drawn in the bar at the top: [name, kind, text, box, belongs to the Mod or the clock]
BAR = """
 const bar = find(top, o => o.objectName === "TimeIndicator"), out = [];
 if (!bar) return JSON.stringify({why: "no clock on the screen", items: []});
 let strip = bar; while (strip.parent && strip.parent !== p && strip.width < p.width * 0.9) strip = strip.parent;
 const high = 60;
 const go = (o, mine, clip) => {
  if (!o || o.visible === false || o.opacity === 0) return;
  mine = mine || o === bar;
  const b = box(o);
  if (o.clip) clip = [Math.max(clip[0], b[0]), Math.max(clip[1], b[1]), Math.min(clip[2], b[2]), Math.min(clip[3], b[3])];
  const text = typeof o.text === "string" && o.text !== "" && o.font !== undefined && o.children.length < 3, image = o.source !== undefined && String(o.source) !== "" && o.paintedWidth !== undefined;
  const dot = mine && (o.objectName === "OpenDecks_Light");
  if ((text || image || dot) && b[2] > b[0] && b[3] > b[1] && b[1] < high) {
   const w = text ? Math.min(b[2] - b[0], o.paintedWidth !== undefined ? Math.ceil(o.paintedWidth) : 9999) : b[2] - b[0];
   const right = text && o.horizontalAlignment === Text.AlignRight, middle = text && o.horizontalAlignment === Text.AlignHCenter;
   const x0 = right ? b[2] - w : middle ? Math.round((b[0] + b[2] - w) / 2) : b[0];
   const r = [Math.max(x0, clip[0]), Math.max(b[1], clip[1]), Math.min(x0 + w, clip[2]), Math.min(b[3], clip[3])];
   if (r[2] - r[0] > 1 && r[3] - r[1] > 1) out.push([String(o.objectName || ""), text ? "text" : image ? "image" : "dot", text ? String(o.text) : String(o.source || "").split("/").pop(), r, !!mine, !!(text && o.truncated)]);
  }
  for (const c of Array.from(o.children || [])) go(c, mine, clip);
 };
 go(top, false, [0, 0, p.width, p.height]);
 const store = find(top, o => o.objectName === "OpenDecks_Store", true);
 return JSON.stringify({panel: [p.width, p.height], items: out.filter(i => i[3][3] <= high + 8), room: bar.room === undefined ? null : Math.round(bar.room), store: !!store});
"""
STORE = """
 const s = find(top, o => o.objectName === "OpenDecks_Store", true);
 if (!s) return JSON.stringify(null);
 %s
 return JSON.stringify({djs: s.djs, current: s.current, active: s.active, paused: s.paused, level: s.level, left: s.remainingSec, saved: s.saveState, status: s.statusText,
  panel: !!(s.panel && s.panel.visible), glow: s.border ? s.border.glow : null, blinks: !!(s.border && s.border.continuous)});
"""
# The manager: everything one can press or read in it, and what of that is outside the screen or lies on a neighbour.
PANEL = """
 const m = find(top, o => o.objectName === "OpenDecks_Panel", true);
 if (!m || !m.visible) return JSON.stringify({open: false});
 const keys = Qt.inputMethod.visible, out = [];
 const go = (o, clip) => {
  if (!o || o.visible === false) return;
  const b = box(o);
  if (o.clip) clip = [Math.max(clip[0], b[0]), Math.max(clip[1], b[1]), Math.min(clip[2], b[2]), Math.min(clip[3], b[3])];
  const name = String(o.objectName || "");
  if (/^OpenDecks_/.test(name) && !/_(Panel|Lineup|Row_.*|Progress|SaveState)$/.test(name)) {
   const seen = b[0] >= clip[0] - 1 && b[2] <= clip[2] + 1 && b[1] >= clip[1] - 1 && b[3] <= clip[3] + 1;
   if (b[1] < clip[3] && b[3] > clip[1]) out.push([name, b, seen, !!o.truncated]);
  }
  for (const c of Array.from(o.children || [])) go(c, clip);
 };
 go(m, box(m));
 return JSON.stringify({open: true, keys: keys, box: box(m), items: out});
"""


class OpenDecks(check_mod_screens.Screens):
    taken = 0

    def tour(self, name: str) -> None:
        self.args.pictures, keep = None, self.args.pictures
        super().tour(name)
        self.args.pictures = keep

    def js(self, body: str, timeout: float = 15.0):
        return twin.evj(SIDE, JS % body, timeout=timeout)

    def store(self, do: str = ""):
        return self.js(STORE % do)

    def finger(self, what: str, held: float = 0.12) -> bool:
        if not twin.evj(SIDE, page.FINGER % (what, "press")):
            return False
        time.sleep(held)
        return twin.evj(SIDE, page.FINGER % (what, "release"))

    def tap(self, name: str, held: float = 0.12) -> bool:
        return self.finger(f'find(top, o => o.objectName === "{name}")', held)

    def picture(self, name: str) -> None:
        """What the panel gets (panel_shot.c), turned back as the DJ sees it."""
        if not self.args.pictures:
            return
        self.taken += 1
        tmp = twin.WORK / SIDE / "tmp"
        raw = tmp / "panel-shot.rgba"
        raw.unlink(missing_ok=True)
        (tmp / "panel-shot.want").touch()
        twin.ev(SIDE, "root.transformed.opacity = 0.999; Qt.callLater(() => { root.transformed.opacity = 1 }); 'draw'")
        wait_for(raw.is_file, timeout=30, interval=0.05, label="a frame")
        data = raw.read_bytes()
        size = int.from_bytes(data[:4], "little"), int.from_bytes(data[4:8], "little")
        picture = Image.frombytes("RGBA", size, data[8:]).convert("RGB").transpose(Image.Transpose.FLIP_TOP_BOTTOM)
        picture.rotate(int(os.environ.get("SHADOW_TWIN_PANEL", "0")), expand=True).save(self.args.pictures / f"{twin.BOARD}-{self.taken:02d}-{name}.png")

    def bar(self, what: str) -> dict:
        """Nothing in the bar lies on anything else, and nothing is outside."""
        got = self.js(BAR)
        w = (got.get("panel") or [0])[0]
        mine = [i for i in got["items"] if i[4]]
        other = [i for i in got["items"] if not i[4]]
        hit = [[a[0] or a[2], b[0] or b[2], a[3], b[3]] for a in mine for b in other
               if a[3][0] < b[3][2] - 1 and b[3][0] < a[3][2] - 1 and a[3][1] < b[3][3] - 1 and b[3][1] < a[3][3] - 1]
        out = [i for i in mine if i[3][0] < 0 or i[3][2] > w]
        texts = [i[2] + ("…" if i[5] else "") for i in mine if i[1] == "text"]
        self.say(bool(mine) and not hit and not out, f"{what}: the bar is tidy: {' | '.join(texts)} (room {got.get('room')})", {"lies on": hit, "outside": out, "items": got["items"]})
        print("       ", " ".join(f"{i[0] or i[1]}{'*' if i[4] else ''}[{i[2][:24]}]@{i[3][0]}-{i[3][2]},{i[3][1]}-{i[3][3]}" for i in got["items"]), flush=True)
        return got

    def shows(self, got: dict, view: str) -> None:
        """Who is on and how long is left; the time comes first where there is little room."""
        said = {i[0]: i[2] for i in got["items"] if i[4]}
        time_left, name = said.get("OpenDecks_Time", ""), said.get("OpenDecks_Text", "")
        self.say(bool(re.fullmatch(r"2\d:\d\d|30:00", time_left)), f"{view}: the bar says how long is left: {time_left!r}, and who is on: {name!r}", got["items"])

    def manager(self, what: str) -> dict:
        got = self.js(PANEL)
        bad = [i for i in got.get("items", []) if not i[2]]
        # Rows at the edge of a list that can be moved are cut; that is no fault.
        rows = ("OpenDecks_RowName", "OpenDecks_Shorter", "OpenDecks_RowMin", "OpenDecks_Longer", "OpenDecks_Up", "OpenDecks_Down", "OpenDecks_Delete")
        self.say(got.get("open", False) and not [i for i in bad if i[0] not in rows], f"{what}: the manager is open and nothing of it is cut off", bad or got)
        return got

    def view(self, name: str) -> None:
        if name == "browse":
            twin.ev(SIDE, "if (PlanckGUI.views.controlCenter) PlanckGUI.views.controlCenter.close(); root.rtTr('/GUI/ShowBrowseView').state = true; 'browse'")
        else:
            twin.switch_view_one(SIDE, name)
        time.sleep(1.5)

    def busy(self, seconds: float = 20.0) -> float:
        """Processor time of Engine's screen threads, in percent of one core."""
        pid = self.engine()[0]

        def ticks() -> int:
            total = 0
            for t in Path(f"/proc/{pid}/task").iterdir():
                with suppress(OSError):
                    name = (t / "comm").read_text().strip()
                    if name.startswith(("Engine", "EMain", "QSG", "SceneGraph", "QQml")) or t.name == pid:
                        f = (t / "stat").read_text().rpartition(")")[2].split()
                        total += int(f[11]) + int(f[12])
            return total
        a, t = ticks(), time.time()
        time.sleep(seconds)
        return round((ticks() - a) / os.sysconf("SC_CLK_TCK") / (time.time() - t) * 100, 1)

    def check(self, name: str, mods: list[str], plain: dict[str, int]) -> None:
        super_switch = self.switch
        # SYSTEM ONE has no clock while the list is open, and it has two decks.
        views = ("2deck",) if twin.BOARD == "RMZ2" else ("2deck", "4deck", "browse")
        for view in views:
            self.view(view)
            self.bar(f"without the Mod, {view}")
        self.view("2deck")
        decks = (1, 3) if twin.BOARD in ("JP07", "JP13") else (1, 2)
        for d in decks:
            self.play(d)
        before = self.busy()
        super_switch(mods[0], True)
        have = {m["id"]: m for m in json.loads(self.console("GET", "/v1/enginex/mods"))["mods"]}[mods[0]]
        print("     ", json.dumps({k: have.get(k) for k in ("version", "carried", "hiddenBy", "quarantined", "running", "runtimeStatus")}, ensure_ascii=False), flush=True)
        self.say(not (have.get("carried") or {}).get("asIs") and not have.get("hiddenBy") and not have.get("quarantined"), "every screen of the Mod is fitted to this version", have)
        self.say(True, f"Engine comes up with the Mod ({self.restart():.0f} s)")
        self.plug()
        for i, d in enumerate(decks):
            self.load(i, d)
            self.play(d)
        self.view("2deck")
        got = self.bar("empty lineup, two decks")
        self.say(got.get("store", False), "the Mod's store is there", got)
        self.picture("deck-empty")

        # --- the manager, from the clock, with a finger
        self.say(self.tap("OpenDecks_ClockTap"), "the clock can be touched")
        self.opened("a touch on the clock opens the manager")
        self.manager("empty")
        self.picture("manager-empty")
        self.say(self.tap("OpenDecks_NameField"), "the field for the name can be touched")
        wait_for(lambda: self.js("return JSON.stringify(Qt.inputMethod.visible)"), timeout=8, label="the keyboard")
        time.sleep(1.2)
        got = self.manager("with the keyboard")
        field = next((i[1] for i in got["items"] if i[0] == "OpenDecks_NameField"), None)
        self.say(bool(field) and field[3] <= got["box"][3], "the field stands above the keyboard", got)
        self.picture("manager-keyboard")
        for n, text in enumerate(NAMES):
            self.js(f'const f = find(top, o => o.objectName === "OpenDecks_NameField"); f.setText({json.dumps(text)}); return JSON.stringify(1)')
            if n == 2:
                self.picture("manager-typing")
            self.say(self.tap("OpenDecks_Add"), f"Add: {text}")
            time.sleep(0.5)
        s = self.store()
        self.say(self.names(s) == [squeeze(n) for n in NAMES], "the four names are in the lineup", s)
        self.js("Qt.inputMethod.hide(); return JSON.stringify(1)")
        time.sleep(1.0)
        self.manager("with four DJs")
        self.picture("manager-lineup")
        self.say(self.tap("OpenDecks_StartPause"), "START can be touched")
        time.sleep(1.2)
        s = self.store()
        self.say(s["active"] and s["current"] == 0 and 1790 <= s["left"] <= 1800, "the set of the first DJ runs", s)
        self.say(self.tap("OpenDecks_Next"), "Next DJ can be touched")
        time.sleep(1.0)
        s = self.store()
        self.say(s["active"] and s["current"] == 1, "the second DJ is on", s)
        self.manager("running")
        self.picture("manager-running")
        self.say(self.tap("OpenDecks_Close"), "Close can be touched")
        time.sleep(0.6)
        self.say(not self.store()["panel"], "the manager is closed", self.store())

        # --- the bar while it runs
        for view in views:
            self.view(view)
            self.shows(self.bar(f"running, {view}"), view)
            self.picture(f"running-{view}")
        self.view("2deck")
        after = self.busy()
        print(f"      Engine's screen, two decks playing: {before} % of one core without the Mod, {after} % with a set that runs", flush=True)
        self.say(self.tap("OpenDecks_IndicatorTap"), "the line in the bar can be touched")
        self.opened("a touch on the line opens the manager")
        twin.ev(SIDE, "PlanckGUI.views.controlCenter.open(); 'cc'")
        time.sleep(1.5)
        self.say(not self.store()["panel"], "Control Center puts the manager away", self.store())
        self.view("cc")
        self.picture("control-center")
        twin.ev(SIDE, "PlanckGUI.views.controlCenter.close(); 'closed'")
        time.sleep(1.0)

        # --- the warnings
        self.store("s.debugOffsetMs = 26 * 60000;")
        time.sleep(0.35)
        self.picture("amber")
        time.sleep(1.0)
        s = self.store()
        self.say(s["level"] == "amber", "five minutes left: amber", s)
        self.store("s.debugOffsetMs = 31 * 60000;")
        time.sleep(1.2)
        s = self.store()
        self.say(s["level"] == "over" and s["blinks"], "over: the edge blinks", s)
        self.bar("over")
        self.picture("over")
        self.store("s.debugOffsetMs = 0;")
        time.sleep(0.8)
        s = self.store()
        self.say(s["level"] == "green" and s["saved"] == "saved", "back in time, and it is saved", s)

        # --- Engine again: the lineup and the running set are still there
        self.restart()
        time.sleep(2.0)
        wait_for(lambda: (self.store() or {}).get("saved") == "saved", timeout=20, label="the lineup is read again")
        s2 = self.store()
        self.say(self.names(s2) == [squeeze(n) for n in NAMES] and s2["active"] and s2["current"] == 1 and s2["left"] <= s["left"], "after another start of Engine the set still runs", s2)
        for scale in (75, 110):
            twin.ev(SIDE, f"root.scCall('uiScale={scale}'); 'scale'")
            time.sleep(3.0)
            for view in views[::2]:
                self.view(view)
                self.shows(self.bar(f"UI Scale {scale} %, {view}"), view)
                if view == "2deck":
                    self.picture(f"scale{scale}-deck")
            self.view("2deck")
            self.tap("OpenDecks_ClockTap")
            time.sleep(1.0)
            self.manager(f"UI Scale {scale} %")
            self.picture(f"scale{scale}-manager")
            self.tap("OpenDecks_Close")
        twin.ev(SIDE, "root.scCall('uiScale=100'); 'scale'")
        time.sleep(2.0)
        new = {k: n for k, n in self.complaints().items() if k not in plain}
        broken = [k for k in new if check_mod_screens.BROKEN.search(k)]
        self.say(not broken, "every page can be loaded", broken)
        for k, n in sorted(new.items()):
            print(f"     new with the Mod ({n}x): {k}", flush=True)

        # --- off again
        super_switch(mods[0], False)
        self.restart()
        self.view("2deck")
        got = self.js(BAR)
        self.say(not got["store"] and not [i for i in got["items"] if i[0].startswith("OpenDecks")], "off: nothing of the Mod is left on the screen", got)

    @staticmethod
    def names(store: dict) -> list[str]:  # (the bench's answers lose a space where a line of the log is wrapped)
        return [squeeze(d["name"]) for d in store["djs"]]

    def begin(self) -> None:
        lens = twin.WORK / "bin/panel-shot.so"
        if not lens.is_file():
            subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-Wall", "-Wextra", "-o", str(lens), str(HERE / "panel_shot.c"), "-ldl"], check=True)
        os.environ["SHADOW_TWIN_PRELOAD"] = str(lens)
        super().begin()

    def opened(self, what: str) -> None:
        try:
            wait_for(lambda: (self.store() or {}).get("panel"), timeout=6, interval=0.3, label="the manager")
            ok = True
        except (TimeoutError, RuntimeError, AssertionError):
            ok = False
        time.sleep(0.6)
        self.say(ok, what, self.store())


check_mod_screens.Screens = OpenDecks
if __name__ == "__main__":
    sys.exit(check_mod_screens.main())
