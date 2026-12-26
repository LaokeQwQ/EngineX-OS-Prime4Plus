#!/usr/bin/env python3
"""Glide to Original Tempo in the real Engine, with a finger on the pitch value (#581): how the tempo comes back, and when it must not move.

One player (side A of the twin) with the card of check_eject.py (the official demo library). A finger holds the pitch value of a deck's header for a
good second. What is written down every 25 ms on the screen: the deck's speed and tempo. Checked: nothing with the switch off; every pitch value on every
layout takes the finger; a constant rate per bar at every rate, in steps nobody hears, ending at exactly 0 %; a tap, another song and the pitch fader
stop it; the deck that others follow stays; a deck that follows lets go of Sync first; a deck under a control record stays.

    SHADOW_TWIN_WORK=/var/tmp/gl SHADOW_TWIN_BOARD=JP21 SHADOW_TWIN_PANEL=270 python3 tools/shadow-twin/check_glide.py [--demo FOLDER] [--pictures]
Without SHADOW_TWIN_PANEL the screen is upright, which only SYSTEM ONE is (180): another header is drawn there.
Exit code 1 when a line says FAIL."""
import argparse
import json
import math
import os
import subprocess
import sys
import time
from contextlib import suppress
from pathlib import Path

if "--pictures" in sys.argv:
    os.environ["SHADOW_TWIN_NO_DRAW"] = "0"  # before check_eject turns the drawing off
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import twin  # noqa: E402
from check_link_ondemand import wait_for  # noqa: E402
from check_track_screen import HELP, Screen  # noqa: E402

SIDE = "A"
DECK_OF = "(o => { for (let p = o; p; p = p.parent) { if (p.scRecordDeck > 0) return p.scRecordDeck; if (p.scDeckIdx > 0) return p.scDeckIdx } return 0 })"
VALUE = "find(top, o => o.objectName === 'Deck_SpeedInfo_PitchValue' && o.width > 0 && " + DECK_OF + "(o) === %d)"
VALUES = """(() => {""" + HELP + """ const out = {};
 const go = o => { if (!o || o.visible === false || o.opacity === 0) return;
  if (o.objectName === "Deck_SpeedInfo_PitchValue" && o.width > 0) { const d = """ + DECK_OF + """(o); (out[d] = out[d] || []).push([o.text, ...box(o)]) }
  for (const c of o.children || []) go(c) };
 go(top); return JSON.stringify({at: out, panel: [p.width, p.height]}) })()"""
LAYOUTS = ("2deck", "4deck", "vertical", "1", "2", "3", "4", "5")
WATCH = """(() => {
 const b = root.rtBench = root.rtBench || {look: null, notice: null};
 if (b.glide) { b.glide.stop(); b.glide.destroy() }
 const t = b.glide = Qt.createQmlObject("import QtQuick; Timer { interval: 25; repeat: true; property var seen: [] }", root, "glideWatch"), d = "/Engine/Deck%(d)d/";
 const speed = root.rtTr(d + "Speed"), bpm = root.rtTr(d + "CurrentBPM"), sync = root.rtTr(d + "SyncMode");
 t.triggered.connect(() => { t.seen.push([Date.now(), speed.value, bpm.unnormalized, sync.string === "Off", root.scGlideActive(%(d)d)]) });
 t.start();
 return "watching";
})()"""
DECK = """JSON.stringify((d => ({speed: root.rtTr(d + "Speed").value, fader: root.rtTr(d + "Speed").softValue, bpm: root.rtTr(d + "CurrentBPM").unnormalized,
 own: root.rtTr(d + "OriginalBPM").unnormalized, sync: root.rtTr(d + "SyncMode").string, lead: !!root.rtTr(d + "DeckIsMaster").state, glides: root.scGlideActive(%(d)d),
 plays: !!root.rtTr(d + "PlayState").state}))("/Engine/Deck%(d)d/"))"""


class Glide(Screen):
    def ask(self, method: str, path: str, body=None, whole: bool = False) -> str:
        if not whole:
            return super().ask(method, path, body)
        return subprocess.run(["nsenter", "-t", str(twin.init_pid_of(SIDE)), "-n", "--", "curl", "-s", "-X", method, f"http://127.0.0.1:8080{path}"], capture_output=True, text=True).stdout

    def deck(self, d: int) -> dict:
        return twin.evj(SIDE, DECK % {"d": d})

    def speed(self, d: int, value: float) -> dict:
        # The fader of the unit is there too: once something has set softValue, the glide's own steps no longer move it, as on a real one.
        twin.ev(SIDE, f"(() => {{ const t = root.rtTr('/Engine/Deck{d}/Speed'); t.softValue = {value}; t.value = {value} }})(); 'speed'")
        time.sleep(0.6)
        return self.deck(d)

    def switch(self, **what) -> None:
        self.ask("POST", "/v1/enginex/ui?" + "&".join(f"{k}={v}" for k, v in what.items()))
        want = {k: (str(v).lower() == "true" if k == "glideToOriginal" else float(v)) for k, v in what.items()}
        wait_for(lambda: twin.evj(SIDE, "JSON.stringify({glideToOriginal: root.scGlideToOriginal, glideRate: root.scGlideRate})").items() >= want.items(), timeout=15, label=f"the screen knows {what}")

    def hold_value(self, d: int, held: float = 1.35) -> bool:
        return self.finger(VALUE % d, held)

    def seen(self) -> list:
        return twin.evj(SIDE, "JSON.stringify(root.rtBench.glide.seen)")

    def glide(self, d: int, value: float, rate: float, what: str) -> None:
        """Hold, and look at the whole way back."""
        before = self.speed(d, value)
        twin.ev(SIDE, WATCH % {"d": d})
        self.say(self.hold_value(d) and before["bpm"] > 0, f"{what}: the pitch value takes the finger", before)
        limit = 240 / rate * abs(math.log(before["bpm"] / before["own"])) if before["bpm"] and before["own"] else 0
        end = time.monotonic() + limit + 8
        while time.monotonic() < end and (self.deck(d)["glides"] or not self.seen() or not any(r[4] for r in self.seen())):
            time.sleep(0.3)
        time.sleep(0.4)
        rows, now = self.seen(), self.deck(d)
        on = [i for i, r in enumerate(rows) if r[4]]
        if not self.say(bool(on) and now["speed"] == 0.5 and abs(now["bpm"] - now["own"]) < 0.02, f"{what}: ends at exactly its own tempo", now):
            return
        way = rows[on[0]:on[-1] + 2]
        took = (way[-1][0] - way[0][0]) / 1000
        self.say(abs(took - limit) <= 0.06 * limit + 0.4, f"{what}: from {before['bpm']:.2f} to {now['own']:.2f} BPM in {took:.1f} s, {rate} BPM per bar is {limit:.1f} s", [took, limit])
        steps = [(b[2] - a[2]) for a, b in zip(way, way[1:])]
        down = before["bpm"] > now["own"]
        wrong = [s for s in steps if (s > 1e-3 if down else s < -1e-3)]
        self.say(not wrong and max(map(abs, steps)) <= max(0.15, rate * 0.13), f"{what}: always the same way, largest step {max(map(abs, steps)):.3f} BPM", wrong[:5])

    def layouts(self) -> None:
        """Hold and tap each pitch value a DJ can see, in every layout."""
        for view in LAYOUTS:
            try:
                twin.switch_view_one(SIDE, view)
            except (TimeoutError, RuntimeError) as e:
                print(f"     no layout {view}: {str(e)[:120]}", flush=True)
                continue
            time.sleep(1.5)
            seen = twin.evj(SIDE, VALUES)
            print(f"     {view}: {json.dumps(seen)}", flush=True)
            if self.args.pictures:
                print("picture", twin.grab_one(SIDE, f"glide-{view}")[0], flush=True)
            w, h = seen["panel"]
            for d in (int(k) for k, at in seen["at"].items() if int(k) in self.loaded and any(x[3] <= w and x[4] <= h for x in at)):
                self.speed(d, 0.75)
                got = self.hold_value(d)
                time.sleep(0.3)
                on = self.deck(d)
                self.finger(VALUE % d)
                time.sleep(0.3)
                off = self.deck(d)
                self.say(bool(got) and on["glides"] and not off["glides"], f"{view}: deck {d}, hold and tap", [got, on, off])
            for d in self.loaded:
                self.speed(d, 0.5)
        twin.switch_view_one(SIDE, self.home)
        time.sleep(1.5)

    def stays(self, d: int, what: str, held: float = 1.35) -> None:
        before = self.deck(d)
        got = self.hold_value(d, held)
        time.sleep(1.2)
        now = self.deck(d)
        self.say(got and not now["glides"] and abs(now["speed"] - before["speed"]) < 1e-6 and now["sync"] == before["sync"], what, [got, before, now])

    def run(self) -> int:
        self.build = twin.prepare_build_source(local=True)
        self.sizes, self.songs = {}, []
        if not self.args.attach:
            self.up()
        self.songs = self.songs_of_card()
        self.decks = (1, 3) if twin.BOARD in ("JP07", "JP13") else (1, 2)
        a, b = self.decks
        if self.args.attach:
            self.new_card()
        else:
            self.plug()
        self.loaded = (1, 2, 3, 4) if twin.BOARD in ("JP21", "JP24", "JC11", "JC11S") else self.decks
        for i, d in enumerate(self.loaded):
            self.load(i, d)
        for d in self.decks:
            self.play(d)
        self.home = "4deck" if twin.BOARD in ("JP07", "JP13") else "2deck"  # a player's second layer has a pitch value of its own only there
        twin.switch_view_one(SIDE, self.home)
        time.sleep(1.5)
        self.speed(a, 0.7)
        self.stays(a, "off as delivered: holding the value does nothing")
        self.switch(glideToOriginal="true", glideRate=5)
        time.sleep(0.5)
        if not self.args.attach:  # a deck whose fader has not moved since switch-on: Engine's softValue follows what is written
            twin.ev(SIDE, f"root.rtTr('/Engine/Deck{b}/Speed').value = 0.7; 'speed'")
            time.sleep(0.6)
            before = self.deck(b)
            self.hold_value(b)
            with suppress(AssertionError):
                wait_for(lambda: (d := self.deck(b)) and not d["glides"] and d["speed"] == 0.5, timeout=20, interval=0.4, label="its own tempo")
            now = self.deck(b)
            self.say(before["fader"] == before["speed"] and now["speed"] == 0.5, f"deck {b}, its fader not moved yet: glides all the way", [before, now])
        self.switch(glideRate=1)
        self.layouts()
        self.glide(a, 0.72, 1, f"deck {a} faster")
        self.switch(glideRate=5)
        self.glide(a, 0.2, 5, f"deck {a} slower, 5 per bar")
        self.switch(glideRate=0.5)
        self.glide(b, 0.53, 0.5, f"deck {b}, half a BPM per bar")
        self.switch(glideRate=10)  # #578: songs that are far from their own tempo
        self.glide(a, 0.95, 10, f"deck {a} faster, 10 per bar")
        self.switch(glideRate=15)
        self.glide(a, 0.05, 15, f"deck {a} slower, 15 per bar")
        self.switch(glideRate=0.5)  # what follows needs time to be stopped
        if self.args.pictures:
            self.speed(a, 0.75)
            self.hold_value(a)
            print("picture", twin.grab_one(SIDE, "glide")[0], flush=True)

        # what stops it
        self.speed(a, 0.8)
        self.hold_value(a)
        time.sleep(1.0)
        on = self.deck(a)
        self.finger(VALUE % a)
        time.sleep(0.4)
        off = self.deck(a)
        time.sleep(0.8)
        still = self.deck(a)
        self.say(on["glides"] and not off["glides"] and still["speed"] == off["speed"] and 0.5 < off["speed"] < 0.8, "a tap stops it where it is", [on, off, still])
        self.speed(a, 0.8)
        self.hold_value(a)
        time.sleep(0.8)
        on = self.deck(a)
        self.load(5, a)
        wait_for(lambda: self.deck(a)["bpm"] > 0, timeout=20, label="the new song's tempo")
        now = self.deck(a)
        self.say(on["glides"] and not now["glides"], "another song on the deck: it is over", [on, now])
        self.play(a)

        # the pitch fader: the DJ's hand wins, and the deck stays there
        self.speed(a, 0.8)
        self.hold_value(a)
        time.sleep(0.8)
        on = self.deck(a)
        self.speed(a, 0.3)
        now = self.deck(a)
        self.say(on["glides"] and not now["glides"] and abs(now["speed"] - 0.3) < 1e-3, "the pitch fader stops it, the deck has the fader's tempo", [on, now])

        # Sync, with the other deck's song: two songs that are too far apart in tempo do not sync, and each model's demo songs are others
        self.load(1, a)
        wait_for(lambda: self.deck(a)["bpm"] > 0, timeout=20, label="the song's tempo")
        self.play(a)
        self.speed(a, 0.5)
        self.press(f"/Engine/Deck{a}/RequestMaster")
        time.sleep(0.6)
        self.play(b, False)  # SYSTEM ONE takes SYNC on a playing deck only with its motor platters, which the sandbox has not: the official program too
        time.sleep(0.4)
        self.press(f"/Engine/Deck{b}/Sync")
        time.sleep(1.2)
        self.play(b)
        time.sleep(0.6)
        self.speed(a, 0.65)
        lead, follows = self.deck(a), self.deck(b)
        if self.say(lead["lead"] and follows["sync"] != "Off", f"deck {b} follows deck {a}", [lead, follows]):
            self.stays(a, "the deck that another one follows stays at its tempo")
            twin.ev(SIDE, WATCH % {"d": b})
            self.switch(glideRate=5)
            self.hold_value(b)
            wait_for(lambda: self.deck(b)["glides"] is False and any(r[4] for r in self.seen()), timeout=60, interval=0.3, label="the follower's glide is over")
            time.sleep(0.4)
            f, l = self.deck(b), self.deck(a)
            self.say(f["sync"] == "Off" and f["speed"] == 0.5 and abs(f["bpm"] - f["own"]) < 0.02, "the deck that follows lets go of Sync and glides to its own tempo", f)
            self.say(abs(l["speed"] - lead["speed"]) < 1e-6, "and the other one keeps its own", [lead, l])
        # a control record: only where there is an input for one
        self.speed(a, 0.7)
        if '"dvs":true' in self.ask("GET", "/v1/enginex/ui", whole=True).replace(" ", ""):
            self.ask("POST", f"/v1/enginex/ui?dvsDeck{a}=auto")
            wait_for(lambda: twin.evj(SIDE, f"JSON.stringify(!!root.scDvsOn[{a}])"), timeout=20, label="DVS is on")
            self.stays(a, "a deck under a control record belongs to the turntable")
            self.ask("POST", f"/v1/enginex/ui?dvsDeck{a}=off")
            wait_for(lambda: twin.evj(SIDE, f"JSON.stringify(!root.scDvsOn[{a}])"), timeout=20, label="DVS is off")
        self.switch(glideToOriginal="false")
        self.stays(a, "switched off again: nothing")
        for d in self.decks:
            self.play(d, False)
        print("RESULT", "FAILED" if self.failed else "all passed", flush=True)
        return 1 if self.failed else 0


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--pictures", action="store_true")
    ap.add_argument("--demo", default="", help="the folder DemoDevice of another model's software")
    ap.add_argument("--reuse", action="store_true", help="take what an earlier run of this work directory built")
    ap.add_argument("--attach", action="store_true", help="the unit is up already (check_track_screen.py --up) and stays so")
    args = ap.parse_args()
    for name, value in {"card": "demo", "drive": [], "same_name": False, "pair": False, "stock": "", "mount_hook": "", "states": "", "seconds": 150.0, "fs": "exfat", "engine_env": "", "up": False}.items():
        setattr(args, name, value)
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    b = Glide(args)
    try:
        return b.run()
    finally:
        if not args.attach:
            twin.cmd_down(argparse.Namespace(clean=False, purge=False))


if __name__ == "__main__":
    sys.exit(main())
