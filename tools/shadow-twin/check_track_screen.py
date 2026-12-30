#!/usr/bin/env python3
"""Delete Stems on the screen of a held track, with a finger, in the real Engine (#545), and the line there that says what made them (discussion 554).

One player (side A of the twin) with the card of check_eject.py: the demo library of the newer models, whose songs have their Stems. A finger holds a
row of the list; the button has to stand beside the rating, whole, on the screen and clear of the stars. Then what it does: ask, take No for an
answer, take the Stems of this one song away, refuse a song that a deck holds, and be gone where there is nothing to delete. The card's Stems have
receipts of several makers, as the unit that made them keeps them: each song has to say its own, from the list and from a deck, also with Show Stems
Source off.

The wide screen: SHADOW_TWIN_BOARD=JP07 SHADOW_TWIN_PANEL=270 (JC11: 90) with --demo; the upright one of SYSTEM ONE: RMZ2, 180, SHADOW_TWIN_CARD=card0
and SHADOW_TWIN_HEADLESS=800x1280. The other second-generation models draw offscreen here, on a screen of 1280x800 (twin.py): no pictures.

    SHADOW_TWIN_WORK=/var/tmp/ts SHADOW_TWIN_BOARD=JP21 python3 tools/shadow-twin/check_track_screen.py [--pictures]
    ... --up       only start it, for the next runs:  --attach

--demo: the folder DemoDevice of another model's software for a unit whose own library has no Stems (first generation).
Exit code 1 when a line says FAIL."""
import argparse
import json
import os
import sqlite3
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

from PIL import Image

if "--pictures" in sys.argv:
    os.environ["SHADOW_TWIN_NO_DRAW"] = "0"  # before check_eject turns the drawing off
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import check_eject  # noqa: E402
import twin  # noqa: E402
from check_link_ondemand import browse_rows, wait_for  # noqa: E402
from check_rb_no_reanalysis import squeeze  # noqa: E402

SIDE, VOLUME = check_eject.SIDE, check_eject.VOLUME
HELP = """
 let n = 0;
 const find = (o, is, hidden) => {
  if (!o || n++ > 90000) return null;
  if (is(o)) return o;
  const c = o.children || [];
  for (let i = c.length - 1; i >= 0; i--) { const hit = c[i] && (hidden || c[i].visible !== false) ? find(c[i], is, hidden) : null; if (hit) return hit }
  return null;
 };
 const top = root.parent || root, p = root.transformed || top;
 const box = o => { if (!o) return null; const a = o.mapToItem(p, 0, 0), z = o.mapToItem(p, o.width, o.height);
  return [Math.min(a.x, z.x), Math.min(a.y, z.y), Math.max(a.x, z.x), Math.max(a.y, z.y)].map(Math.round) };
 const said = text => find(top, o => typeof o.text === "string" && o.visible && o.text === text && !(o.parent && o.parent.objectName === "TrackInfo_DeleteStems"));
"""
# The held track's screen as it lies on the panel.
LOOK = """(() => {""" + HELP + """
 const info = find(top, o => o.objectName === "Browser_TrackList_TrackInfo", true);
 if (!info) return JSON.stringify({open: false, why: "no such screen"});
 const button = find(info, o => o.objectName === "TrackInfo_DeleteStems", true), stars = [];
 const words = button && find(button, o => typeof o.text === "string", true);
 const all = o => { if (o && o.objectName === "TrackInfo_RatingStar") stars.push(box(o)); for (const c of o && o.children || []) all(c) };
 all(info);
 const made = find(info, o => o.objectName === "TrackInfo_StemsMadeText", true), cues = [];
 for (let i = 0; i < 8; i++) { const c = find(info, o => o.objectName === "TrackInfo_HotCue" + i); cues.push(c && c.visible ? box(c) : null) }
 return JSON.stringify({open: !!info.visible, song: String(info.trackData.song || ""), track: info.scStemsTrack ? String(info.scStemsTrack) : "", panel: [p.width, p.height],
  button: button && button.visible && info.visible ? box(button) : null, words: words ? String(words.text) : "", cut: !!(words && words.truncated), stars: stars,
  made: made && made.visible && info.visible ? String(made.text) : "", line: made && made.visible && info.visible ? box(made.parent) : null, short: !!(made && made.truncated),
  cues: cues.filter(c => c), comment: box(find(info, o => o.objectName === "TrackInfo_Comment", true))});
})()"""
FINGER = """(() => {""" + HELP + """
 if (!root.rtBench) root.rtBench = {look: null, notice: null};
 const f = root.rtBench.finger = root.rtBench.finger || Qt.createQmlObject("import QtTest; TestEvent {}", root, "tsFinger"), o = %s;
 if (!o) return JSON.stringify(false);
 const s = f.touchEvent(o);
 s.%s(0, o, o.width / 2, o.height / 2);
 s.commit();
 return JSON.stringify(true);
})()"""
ROW = 'find(top, o => o.objectName === "EmbeddedTracklistRowDelegate" && o.index === %d)'
BUTTON = 'find(top, o => o.objectName === "TrackInfo_DeleteStems")'
QUESTION = "Delete the Stems of this track? They are not analyzed again."
# engine, model, and what the screen says; None: no receipt, so it is the unit's own, or Engine DJ Desktop's when the file is named after another library.
MAKERS = [("htdemucs", "htdemucs_ft", "HTDemucs, high quality"), ("htdemucs", "htdemucs", "HTDemucs, standard quality"), ("hpss", "local-stft", "Deck, basic quality (HPSS)"),
          ("engine", "official", "Official (Engine)"), ("htdemucs", "mdx_extra", "HTDemucs mdx_extra"), None]
LOADED = "This track is loaded on a deck. Eject it from every deck before deleting its Stems."
SAID = """(() => {""" + HELP + """ return JSON.stringify([%s].map(t => !!said(t))) })()"""


class Screen(check_eject.Eject):
    failed = 0

    def say(self, ok: bool, text: str, more="") -> bool:
        print(f"{'PASS' if ok else 'FAIL'} {text}{'' if ok else '  ' + json.dumps(more, ensure_ascii=False)}", flush=True)
        self.failed += not ok
        return ok

    def finger(self, what: str, held: float = 0.12) -> bool:
        if not twin.evj(SIDE, FINGER % (what, "press")):
            return False
        time.sleep(held)
        return twin.evj(SIDE, FINGER % (what, "release"))

    def said_on_screen(self, *texts: str) -> list[bool]:
        return twin.evj(SIDE, SAID % ", ".join(json.dumps(t) for t in texts))

    def look(self) -> dict:
        return twin.evj(SIDE, LOOK)

    def at(self, i: int) -> None:
        twin.ev(SIDE, f"root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/{browse_rows(SIDE)['who']}/CurrentIndex').unnormalized = {i}; 'at'")
        time.sleep(0.5)

    def hold(self, i: int) -> dict:
        self.at(i)
        got = {}
        for _ in range(3):  # a list that has just moved takes the first touch for a stop
            if self.finger(ROW % i, 1.3):
                time.sleep(0.4)
                got = self.look()
                if got["open"]:
                    return got
        return got

    def close(self) -> None:
        self.press("/GUI/CloseDialogs")
        wait_for(lambda: not self.look()["open"], timeout=8, interval=0.2, label="the screen is closed")

    def stems(self) -> set[str]:
        return set(self.in_ns("sh", "-c", f"cd '{twin.WORK / SIDE / 'root/media' / VOLUME}' && find . -name '*.stems'").stdout.split("\n")) - {""}

    def begin(self) -> None:
        if self.args.pictures:
            lens = twin.WORK / "bin/panel-shot.so"
            if not lens.is_file():
                subprocess.run([twin.CC, "-O2", "-shared", "-fPIC", "-Wall", "-Wextra", "-o", str(lens), str(HERE / "panel_shot.c"), "-ldl"], check=True)
            os.environ["SHADOW_TWIN_PRELOAD"] = str(lens)
        super().begin()

    def picture(self, name: str) -> None:
        """What the panel gets (panel_shot.c), turned back as the DJ sees it."""
        if not self.args.pictures:
            return
        tmp, path = twin.WORK / SIDE / "tmp", twin.WORK / "out" / f"{twin.BOARD}-{name}.png"
        raw = tmp / "panel-shot.rgba"
        raw.unlink(missing_ok=True)
        (tmp / "panel-shot.want").touch()
        twin.ev(SIDE, "root.transformed.opacity = 0.999; Qt.callLater(() => { root.transformed.opacity = 1 }); 'draw'")
        wait_for(raw.is_file, timeout=30, interval=0.05, label="a frame")
        data = raw.read_bytes()
        size = int.from_bytes(data[:4], "little"), int.from_bytes(data[4:8], "little")
        shot = Image.frombytes("RGBA", size, data[8:]).convert("RGB").transpose(Image.Transpose.FLIP_TOP_BOTTOM)
        path.parent.mkdir(exist_ok=True)
        shot.rotate(int(os.environ.get("SHADOW_TWIN_PANEL", "0")), expand=True).save(path)
        print("picture", path, flush=True)

    def receipts(self) -> dict[str, str]:
        """Every song of the card gets the next maker of the list. title -> what the screen has to say."""
        with closing(sqlite3.connect(f"file:{self.demo()}/Engine Library/Database2/m.db?mode=ro&immutable=1", uri=True)) as db:
            own = db.execute("SELECT lower(uuid) FROM Information").fetchone()[0]
            songs = db.execute("SELECT title, COALESCE(NULLIF(originTrackId, 0), id), lower(COALESCE(NULLIF(originDatabaseUuid, ''), ?)) FROM Track ORDER BY id", (own,)).fetchall()
        history, says = [], {}
        for i, (title, number, uuid) in enumerate(songs):
            maker = MAKERS[i % len(MAKERS)]
            says[squeeze(title[:40])] = maker[2] if maker else "Deck" if uuid == own else "Engine DJ Desktop"
            if maker:
                history.append({"identifier": f"{number} {uuid}", "engine": maker[0], "backend": maker[0], "model": maker[1], "target": "lan", "host": "studio", "completedAt": 0})
        state = twin.WORK / SIDE / "data/enginex/state"
        state.mkdir(parents=True, exist_ok=True)
        (state / "stems-render-history.json").write_text(json.dumps(history))
        return says

    def says(self, got: dict, what: str) -> None:
        """The line is this song's, whole, on the screen and clear of everything else there."""
        want = self.made[squeeze(got["song"][:40])]
        end = time.time() + 40  # the service looks through a card in the background, and the screen asks it every 15 s
        while squeeze(got["made"]) != squeeze(want) and time.time() < end:  # (the log that brings the answer loses a blank where it breaks a line)
            time.sleep(1)
            got = self.look()
        b, (w, h) = got.get("line"), got["panel"]
        clear = lambda o: not o or o[2] <= b[0] or o[0] >= b[2] or o[3] <= b[1] or o[1] >= b[3]  # noqa: E731
        self.say(squeeze(got["made"]) == squeeze(want) and bool(b) and b[0] >= 0 and b[1] >= 0 and b[2] <= w and b[3] <= h and not got["short"]
                 and all(clear(o) for o in [got["button"], got["comment"], *got["stars"], *got["cues"]]), f"{what}: {got['song']} says \"{want}\", whole and clear of the rest", got)

    def stand(self, got: dict, what: str) -> None:
        b, (w, h) = got.get("button"), got.get("panel", [0, 0])
        clear = b and got["stars"] and all(s[2] <= b[0] or s[0] >= b[2] or s[3] <= b[1] or s[1] >= b[3] for s in got["stars"])
        self.say(bool(b) and b[0] >= 0 and b[1] >= 0 and b[2] <= w and b[3] <= h and b[2] - b[0] >= 100 and b[3] - b[1] >= 40 and len(got["stars"]) == 5 and bool(clear) and not got["cut"],
                 f"{what}: the button stands on the screen, whole, clear of the stars", got)

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes = {}
        self.decks, self.other = ((1, 3), 2) if twin.BOARD in ("JP07", "JP13") else ((1, 2), 1)
        self.songs = []
        if not self.args.attach:
            self.up()
            if self.args.up:
                print("UP", flush=True)
                return 0
        self.songs = self.songs_of_card()
        self.made = self.receipts()
        if self.args.attach:
            self.new_card()
        else:
            self.plug()
        before = self.stems()
        assert len(before) >= 4, f"this library has {len(before)} songs with Stems: --demo"

        for i in range(len(MAKERS)):
            got = self.hold(i)
            if not i:
                print("     the screen is", got["panel"], "points", flush=True)
            if not i:
                self.stand(got, "the first song of the list")
            self.says(got, "held in the list")
            if i < 3:
                self.picture(f"track-made-{i}")
            self.close()
        show = "root.scShowStemsSource = %s; 'set'"
        twin.ev(SIDE, show % "false")
        self.says(self.hold(0), "with Show Stems Source off")
        self.close()
        twin.ev(SIDE, show % "true")
        for deck, song in zip(self.decks, (0, 1)):
            self.load(song, deck)
            twin.ev(SIDE, f"PlanckGUI.views.trackInfoViewController.openTrackInfoForDeckId({deck}); root.rtTr('/GUI/ShowTrackInfo').state = true; 'open'")
            time.sleep(1)
            got = self.look()
            self.says(got, f"the song on deck {deck}")
            self.say(not got["button"] and len(got["cues"]) == 8, "with the hot cue comments of the deck, and no Delete Stems", got)
            self.picture(f"track-deck-{deck}")
            self.close()
        self.unload()
        got = self.hold(1)
        self.say(got.get("open", False), "a held row opens the screen", got)
        self.stand(got, "a song with Stems")
        self.picture("track-screen")
        first = got.get("track")
        twin.ev(SIDE, f"root.rtTr('/Client/Librarian/{browse_rows(SIDE)['who']}/CurrentIndex').unnormalized = 2; 'next'")
        time.sleep(0.6)
        got = self.look()
        self.say(got["open"] and got["track"] not in ("", first), "turning on to the next song, the button is that song's", [first, got])

        self.finger(BUTTON)
        time.sleep(0.8)
        self.say(self.said_on_screen(QUESTION) == [True], "the button asks", self.look())
        self.picture("track-question")
        self.finger('said("Cancel")')
        time.sleep(1.5)
        got = self.look()
        self.say(self.said_on_screen(QUESTION) == [False] and self.stems() == before and got["open"] and got["button"], "Cancel takes nothing away, and the track's screen is there again",
                 [self.said_on_screen(QUESTION), len(before - self.stems()), got])

        self.finger(BUTTON)
        time.sleep(0.8)
        self.finger('said("Delete Stems")')
        try:
            wait_for(lambda: self.stems() != before, timeout=60, interval=0.4, label="the Stems are gone")
        except TimeoutError:
            pass
        time.sleep(1.5)
        left = self.stems()
        self.say(len(before - left) == 1 and not left - before, "Delete Stems takes away the Stems of this one song", sorted(before - left))
        got = self.look()
        self.say(not got["button"] and not got["made"], "and the button goes with them, and what made them", got)
        self.picture("track-deleted")
        for text in ("OK",):  # the message that it is done
            self.finger(f'said("{text}")')
        time.sleep(0.5)
        if self.look()["open"]:
            self.close()
        got = self.hold(2)
        self.say(got.get("open", False) and not got["button"] and not got["made"], "the same song has no button any more, and nothing made Stems for it", got)
        self.close()

        self.load(4, self.decks[0])
        rows = browse_rows(SIDE)["rows"]
        got = self.hold(next(r["i"] for r in rows if any(squeeze(v.partition(":")[2]) == squeeze(self.songs[4][0][:40]) for v in r["vals"])))
        self.finger(BUTTON)
        time.sleep(0.8)
        self.say(self.said_on_screen(QUESTION, LOADED) == [False, True] and self.stems() == left, "a song that a deck holds is refused with the reason", self.said_on_screen(QUESTION, LOADED))
        self.picture("track-loaded")
        self.finger('said("OK")')
        self.unload()
        time.sleep(1)
        self.say(self.stems() == left, "and in the end only that one file is gone", sorted(before - self.stems()))
        print("RESULT", "FAILED" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--demo", default="")
    ap.add_argument("--fs", default="exfat", choices=("exfat", "vfat"))
    ap.add_argument("--engine-env", default="")
    ap.add_argument("--pictures", action="store_true")
    ap.add_argument("--up", action="store_true")
    ap.add_argument("--attach", action="store_true")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    args = ap.parse_args()
    for name, value in {"card": "demo", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "", "states": "", "seconds": 150.0}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Screen(args)
    try:
        return b.run()
    finally:
        if not (args.attach or args.up):
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
