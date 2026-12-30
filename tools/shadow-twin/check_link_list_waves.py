#!/usr/bin/env python3
"""The small waveforms in the list of a rekordbox stick that is in another player (Engine Link).

Two players in the real Engine (SHADOW_TWIN_BOARD; JP13, two SC6000, is what was reported): a rekordbox 7 stick in A, B
opens it over the link. Checked:
  * B's rows have their small waveforms, how long after the list opened, and the same pixels as A's;
  * browsing wrote nothing to the stick (no file added, changed or gone but Engine's library itself, and no row filled);
  * with the RGB waveform style: whether B's rows have theirs, no .rgb file on the stick, and A's list keeps its own;
  * a LOAD on B ends loaded and analysed.
--big N: a stick of N songs instead, scrolled from top to bottom on B: the time until each screen has its titles and its
waveforms, the longest stop of either player's screen, and a LOAD on each player in the middle. Then --hang keeps the link
and drops only what is sent to A's EngineX service (a service that hangs), --cut takes the network away (Engine's own
reading of the list stops then, too: compare with a run of --old-b), and --pull takes the stick. --engine-stick: a stick with an Engine library and nothing of rekordbox's.

  SHADOW_TWIN_WORK=<fresh dir> SHADOW_TWIN_BOARD=JP13 enginex-run sandbox -- python3 tools/shadow-twin/check_link_list_waves.py
--reuse takes the suite, packs, hook and stick an earlier run of the work directory made. --old-a / --old-b <tree> give that
player the hook and service of another tree (an older EngineX, built there: <tree>/enginex-suite and the overlay's hook);
--expect-none asks for B's rows without waveforms (B on the code before, or A too old to answer).
"""
from __future__ import annotations

import argparse
import contextlib
import hashlib
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import time
from contextlib import closing
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import rb_stick
import twin
import check_rb_no_reanalysis as crn
from check_rb_browse import Browse, make_image, write_big
from check_link_ondemand import browse_rows, deck_info, list_sources, wait_for

_ready = crn.wait_ui_pack_ready
crn.wait_ui_pack_ready = lambda side, evj_fn=None: _ready(side, evj_fn=crn.console_ready if not twin.PLAYER else None)

VOL = "RBLIST"
SECONDS = 40
TITLES = ("Both Sizes", "Small Only", "Night Drive", "Harbour", "Copper", "Paper Moon", "Low Tide", "Long Way")

# The small waveform items on the screen, top to bottom.
FIND = r"""const found = []; const go = (it, d) => { if (!it || d > 60) return;
  if (it.objectName === "overview_tracklist") { if (it.width > 50) found.push(it); return }
  const c = it.children || []; for (let i = 0; i < c.length; i++) go(c[i], d + 1) }; go(root.parent || root, 0);
  found.sort((a, b) => a.mapToItem(null, 0, 0).y - b.mapToItem(null, 0, 0).y);
  const rows = found.filter(it => it.parent && it.parent.visible).slice(0, 8);"""
# Each row: has a small waveform.
ROWS = "(() => { %s return JSON.stringify(rows.map(it => it.hasValidData ? 1 : 0)) })()" % FIND
# Around row %d of the list: [titles there, rows with a waveform, rows on the screen].
PAGE = ("(() => { const m = Planck.librarianController.currentCollectionController.collectionModel; let titles = 1;"
        " for (let i = Math.max(0, %d - 5); i <= %d; i++) if (!String(m.data(m.index(i, 0), 257) || '')) titles = 0; " + FIND.replace("%", "%%") +
        " return JSON.stringify([titles, rows.filter(it => it.hasValidData).length, rows.length]) })()")
# The longest stop of the screen's own thread.
GAPS = ("(function(){ const t = Qt.createQmlObject('import QtQml; Timer{interval:40;repeat:true;running:true;property var f;onTriggered:if(f)f()}', root, 'llGaps');"
        " const w = {at: 0, gap: 0, over: 0, t: t}; t.f = function(){ const now = Date.now(); if (w.at) { const g = now - w.at; if (g > w.gap) w.gap = g;"
        " if (g > 300) w.over++ } w.at = now }; root.rtBench = w; return 'watching' })()")
OPEN = "root.rtTr('/GUI/ShowBrowseView').state = true; PlanckGUI.views.browseViewController.showTrackOverview = true; 'open'"
SHUT = ("if (PlanckGUI.views.sourceScreenView && PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close();"
        "if (PlanckGUI.views.controlCenter) { PlanckGUI.views.controlCenter.close(); PlanckGUI.views.controlCenter.dragPosition = 0.0 } 'shut'")


class Check:
    def __init__(self, args):
        self.args = args
        self.failed: list[str] = []
        # What this model's screen holds of the list: a console's upright layout, without drawing, has room for six.
        self.rows = len(TITLES) if twin.PLAYER or os.environ.get("SHADOW_TWIN_CARD") else 6
        self.stuck: list[int] = []
        self.b = Browse(argparse.Namespace(style="3band", engine_env="", settle=0.5))
        self.b.build = twin.prepare_build_source(local=True)
        self.shots = twin.WORK / "out/list-waves"

    def expect(self, ok: bool, what: str) -> None:
        print(("  ok   " if ok else "  FAIL ") + what, flush=True)
        if not ok:
            self.failed.append(what)

    def stick_state(self) -> tuple[dict, int]:
        """Every file of the stick but Engine's library, by content; and the rows the library has an overview for."""
        out = self.b.in_ns("sh", "-c", f"cd /proc/{twin.init_pid_of('A')}/root 2>/dev/null; true", check=False)
        del out
        script = f"cd '{twin.WORK}/A/root/media/{VOL}' && find . -type f ! -name 'm.db*' -print0 | sort -z | xargs -0 sha256sum"
        listed = self.b.in_ns("sh", "-c", script).stdout
        files = {line.split("  ", 1)[1]: line.split()[0] for line in listed.splitlines() if "  " in line}
        copy = twin.WORK / "look.db"
        self.b.in_ns("cp", str(self.b.library(VOL)), str(copy), check=False)
        with closing(sqlite3.connect(copy)) as db:
            filled = db.execute("SELECT count(*) FROM PerformanceData WHERE overviewWaveFormData IS NOT NULL").fetchone()[0]
        copy.unlink()
        return files, filled

    def select(self, side: str) -> int:
        """The stick's source tapped on side; the number of rows of its list."""
        sources = wait_for(lambda: (s := list_sources(side)) and any(VOL in json.dumps(x) for x in s) and s, timeout=60, interval=0.5,
                           label=f"{side} sees the stick")
        index = next(x["i"] for x in sources if VOL in json.dumps(x))
        twin.ev(side, "const b = Planck.librarianController.browserSourceControllerPtr(); "
                      f"b.select(b.connectedSourceModel().index({index}, 0)); 'selected'", timeout=60)
        try:
            rows = wait_for(lambda: (r := browse_rows(side)) and r["n"] >= len(TITLES) and r, timeout=40, interval=0.3, label=f"{side}'s rows")
        except AssertionError:
            print(f"  {side}: the list is {json.dumps(browse_rows(side))[:300]}; the sources {json.dumps(list_sources(side))[:300]}", flush=True)
            raise
        self.who = rows["who"]
        return rows["n"]

    def shown(self, side: str, seconds: float = 10.0) -> tuple[list, float]:
        """The list opened on side: its rows' state once all have a waveform, or after seconds, and the time that took."""
        twin.ev(side, SHUT, timeout=60)
        twin.ev(side, OPEN, timeout=60)
        t0, got = time.monotonic(), []
        while True:
            got = twin.evj(side, ROWS, timeout=30)
            took = time.monotonic() - t0
            if len(got) == self.rows and all(got) or took >= seconds:
                return got, took
            time.sleep(0.15)

    def pictures(self, side: str, tag: str) -> list[str]:
        """Each row's small waveform drawn on its own, as a digest."""
        self.shots.mkdir(parents=True, exist_ok=True)
        out = []
        for i in range(len(twin.evj(side, ROWS))):
            name = f"{tag}-{side}-{i}.png"
            target = twin.WORK / side / "tmp" / name
            target.unlink(missing_ok=True)
            twin.ev(side, "(() => { %s rows[%d].grabToImage(function(r){ r.saveToFile('/tmp/%s') }); return 'grab' })()" % (FIND, i, name), timeout=60)
            wait_for(lambda: target.is_file() and target.read_bytes()[-8:] == b"IEND\xaeB`\x82", timeout=60, interval=0.1, label="a picture")
            out.append(hashlib.sha256(target.read_bytes()).hexdigest()[:16])
            shutil.move(target, self.shots / name)
        return out

    def screen(self, side: str, name: str) -> None:
        self.shots.mkdir(parents=True, exist_ok=True)
        target = twin.WORK / side / f"tmp/{name}.png"
        target.unlink(missing_ok=True)
        twin.ev(side, f"(root.parent || root).grabToImage(function(r){{ r.saveToFile('/tmp/{name}.png') }}); 'grab'", timeout=60)
        wait_for(lambda: target.is_file() and target.read_bytes()[-8:] == b"IEND\xaeB`\x82", timeout=60, interval=0.1, label="a screen")
        shutil.move(target, self.shots / f"{name}-{side}.png")

    def style(self, side: str, name: str) -> None:
        twin.ev(side, f'root.scWave = "{name}"; root.scCall("waveform={name}"); "style"')
        shown = 'JSON.stringify([root.scWave, Planck.getProperty("/Client/Preferences/Profile/Application/WaveformStyle").translator.index])'
        wait_for(lambda: twin.evj(side, shown) == [name, crn.STYLES[name]], timeout=20, interval=0.3, label=f"{side}: the {name} waveform")

    @staticmethod
    def mark_each_song(content: Path) -> None:
        """A gap in each song's overviews at a place of its own, so that a row drawn with another row's picture shows."""
        for path in sorted((content / "PIONEER/USBANLZ").rglob("ANLZ0000.*")):
            tag, width = {".2EX": (b"PWV6", 3), ".EXT": (b"PWV4", 6), ".DAT": (b"", 0)}[path.suffix.upper()]
            if not tag:
                continue
            body = bytearray(path.read_bytes())
            at = body.find(tag)
            head = int.from_bytes(body[at + 4:at + 8], "big")
            count = int.from_bytes(body[at + 16:at + 20], "big")
            song = int(path.parent.parent.name[1:], 16)
            start = (song - 1) * count // (len(TITLES) + 1)
            body[at + head + start * width:at + head + (start + count // 16) * width] = bytes(count // 16 * width)
            path.write_bytes(body)

    @contextlib.contextmanager
    def as_of(self, tree: Path | None):
        """While a player starts: the service (and, for the hook's files, the tree) it runs."""
        suite, build = twin.WORK / "bin/enginex-suite", self.b.build
        if not tree:
            yield build[0]
            return
        kept = twin.WORK / "bin/enginex-suite.new"
        shutil.copy2(suite, kept)
        shutil.copy2(tree / "enginex-suite", suite)
        self.b.build = (tree, build[1])
        try:
            yield tree
        finally:
            self.b.build = build
            shutil.copy2(kept, suite)

    def stick(self) -> Path:
        if self.args.big:
            image = twin.WORK / f"{VOL}-{self.args.big}.img"
            if not image.is_file():
                content = twin.WORK / "content-big"
                shutil.rmtree(content, ignore_errors=True)
                write_big(content, self.args.big)
                size = sum(f.stat().st_size + 8192 for f in content.rglob("*") if f.is_file()) >> 20
                make_image(self.b, VOL, content, size * 5 // 4 + 128).rename(image)
                shutil.rmtree(content)
            return image
        image = twin.WORK / f"{VOL}.img"
        if not self.args.reuse or not image.is_file():
            specs = [rb_stick.Spec(f"song{i}", "mp3", bpm=118 + 2 * i, seconds=SECONDS, title=t) for i, t in enumerate(TITLES, 1)]
            self.b.make_stick(VOL, specs, library="one", mb=128, alter=self.mark_each_song)
        return image

    def up(self) -> None:
        image = self.stick()
        used = twin.WORK / f"{VOL}-run.img"  # a fresh copy: an earlier run's LOAD filled rows
        subprocess.run(["cp", "--sparse=always", str(image), str(used)], check=True)
        twin.setup_network()
        for s in "AB":
            src = self.b.build[0]
            twin.write_instance_configs(s, "auto", *self.b.build)
            twin.start_namespace_holder(s, src)
        self.b.mount(VOL, used)
        with self.as_of(self.args.old_a):
            self.b.bridge(VOL)
        if self.args.engine_stick:  # what Engine DJ's own drive has: the library, nothing of rekordbox's
            self.b.in_ns("sh", "-c", f"cd '{twin.WORK}/A/root/media/{VOL}' && rm -rf PIONEER 'Engine Library/Database2/'.rb-bridge-*")
        with self.as_of(self.args.old_b) as src:
            twin.start_services("B", src)
        for s in "AB":
            subprocess.run(twin.ns_chroot_cmd(s, "touch /run/enginex-rbx-analysis-trace"), check=False)
        with self.as_of(self.args.old_a):
            self.b.start([VOL])
        if twin.PLAYER:
            twin.wait_engine_ready("B")
        else:  # a console has no role beside another one: its own screen says when it is ready
            crn.wait_ui_pack_ready("B")
        self.style("B", "3band")  # as A has it: the pictures are compared
        time.sleep(3)

    def asked(self) -> list[str]:
        """B's hook says one line a question about a row (the analysis trace)."""
        return [x for x in (twin.WORK / "B/logs/engine.log").read_text(errors="replace").splitlines() if "linked list row" in x]

    def screenful(self, side: str, at: int, seconds: float = 8.0) -> tuple[float, float | None]:
        """Row at of the list: the time until the screen there has its titles, and until it has its waveforms."""
        t0, titles = time.monotonic(), None
        twin.ev(side, f'root.rtTr("/Client/Librarian/{self.who}/CurrentIndex").unnormalized = {at}; "row"', timeout=60)
        while True:
            there, drawn, shown = twin.evj(side, PAGE % (at, at), timeout=60)
            took = time.monotonic() - t0
            if there and titles is None:
                titles = took
            none = self.args.expect_none and side == "B"  # that list is not expected to have them
            if titles is not None and (shown and drawn == shown or none):
                return titles, None if none else took
            if took >= seconds:
                if not none and len(self.stuck) < 4:  # which rows, for a look afterwards
                    self.stuck.append(at)
                    print(f"  {side} at row {at}: {twin.evj(side, ROWS, timeout=60)} after {seconds:.0f} s", flush=True)
                    self.screen(side, f"stuck-{at}")
                return titles if titles is not None else took, None

    def load(self, side: str, at: int, deck: int) -> float:
        twin.ev(side, f'root.rtTr("/Client/Librarian/{self.who}/CurrentIndex").unnormalized = {at}; "row"', timeout=60)
        time.sleep(0.3)
        was = deck_info(side, deck)["fn"]
        t0 = time.monotonic()
        twin.ev(side, f'root.rtPress("/Client/Librarian/LoadToDeck{deck}"); "load"', timeout=60)
        wait_for(lambda: (x := deck_info(side, deck)) and x["loaded"] and x["analyzed"] and not x["loading"] and x["fn"] != was, timeout=60,
                 interval=0.05, label=f"{side}'s LOAD")
        return time.monotonic() - t0

    def pages(self, side: str, positions: list[int], tag: str) -> None:
        titles, waves, missed = [], [], []
        for at in positions:
            t, w = self.screenful(side, at)
            titles.append(t)
            if w is None:
                missed.append(at)
            else:
                waves.append(w)

        def told(x: list) -> str:
            x = sorted(x)
            return f"median {x[len(x) // 2]:.2f} s, 9 of 10 under {x[len(x) * 9 // 10]:.2f} s, longest {x[-1]:.2f} s" if x else "none"

        gap = {s: twin.evj(s, "JSON.stringify([root.rtBench.gap, root.rtBench.over])", timeout=60) for s in "AB"}
        print(f"{tag}: {len(positions)} screens; titles {told(titles)}; waveforms {told(waves)}; without them {len(missed)} {missed[:8]};"
              f" longest stop of the screen [ms, over 300 ms]: {gap}", flush=True)
        if missed and waves and side == "B":  # gone and back again: what was not there when the screen first read it
            again = 0
            for at in missed:
                self.screenful(side, (at + 700) % self.total, 3.0)
                again += self.screenful(side, at, 4.0)[1] is not None
            print(f"{tag}: on a second visit {again} of {len(missed)} of those screens are complete", flush=True)
            self.expect(again == len(missed), f"{tag}: a row without its waveform has it at the next visit ({again} of {len(missed)})")
        if not self.args.expect_none and tag == "B scrolled":
            self.expect(len(missed) <= len(positions) // 20, f"{tag}: the screens have their waveforms ({len(missed)} without)")

    def run_big(self) -> None:
        self.up()
        if not twin.PLAYER:
            self.console_knows_its_link_id()
        n = self.select("B")
        self.select("A")
        a_rows = self.who
        n = self.total = self.select("B")
        twin.ev("B", SHUT, timeout=60)
        twin.ev("B", OPEN, timeout=60)
        for s in "AB":
            twin.ev(s, GAPS, timeout=60)
        time.sleep(1)
        print(f"B's list: {n} rows (A's is named {a_rows})", flush=True)
        step = max(8, n // 60)
        positions = list(range(7, n, step))
        half = len(positions) // 2
        files = self.stick_state()[1]
        # The stick's own player first, over the same screens: what a list with waveforms from the stick itself does.
        self.select("A")
        twin.ev("A", OPEN, timeout=60)
        self.pages("A", positions[:half], "A scrolled (its own stick)")
        self.select("B")
        twin.ev("B", OPEN, timeout=60)
        for s in "AB":
            twin.ev(s, GAPS, timeout=60)
        self.pages("B", positions[:half], "B scrolled")
        print(f"LOAD on B while it scrolls: {self.load('B', positions[half], 2):.2f} s", flush=True)
        twin.ev("B", OPEN, timeout=60)
        twin.ev("A", SHUT, timeout=60)
        twin.ev("A", OPEN, timeout=60)
        print(f"LOAD on A meanwhile: {self.load('A', 2, 1):.2f} s", flush=True)
        twin.ev("A", 'root.rtPress("/Engine/Deck1/Play"); "play"', timeout=60)
        twin.ev("A", GAPS, timeout=60)
        self.pages("B", positions[half:], "B scrolled, A playing")
        print(f"rows filled on the stick: {files} before, {self.stick_state()[1]} after", flush=True)
        if self.args.hang:  # Engine Link goes on, the other player's service takes the question and never answers
            net = f"ip netns exec {twin.SIDE_CFG['A']['netns']} iptables"
            rule = "INPUT -p tcp --dport 8080 -j DROP"
            twin.ev("B", OPEN, timeout=60)
            twin.ev("B", GAPS, timeout=60)
            asked = self.asked()
            twin.sh(f"{net} -I {rule}")
            try:
                # rows this run has not been at, so that nothing is kept of them
                self.pages("B", [p + step // 2 for p in positions[:20]], "B scrolled, A's service hangs")
            finally:
                twin.sh(f"{net} -D {rule}")
            new = self.asked()[len(asked):]
            gap = twin.evj("B", "JSON.stringify(root.rtBench.gap)", timeout=60)
            print(f"A's service hangs: {len(new)} questions in 20 screens: {[x.split('list row ')[1] for x in new[:8]]}", flush=True)
            self.expect(1 <= len(new) <= 10, f"the hung deck is left alone after two rows ({len(new)} questions)")
            self.expect(gap < 1500, f"B's screen never stood still for 1.5 s ({gap} ms)")
            time.sleep(6)
            self.pages("B", [p + step // 3 for p in positions[-12:]], "B scrolled, A's service back")
        if self.args.cut:  # the other player's cable, pulled in the middle of scrolling
            twin.ev("B", OPEN, timeout=60)
            twin.ev("B", GAPS, timeout=60)
            twin.sh(f"ip -n {twin.SIDE_CFG['A']['netns']} link set eth0 down")
            try:
                self.pages("B", [p + 3 for p in positions[:12]], "cable out")
            finally:
                twin.sh(f"ip -n {twin.SIDE_CFG['A']['netns']} link set eth0 up")
        if self.args.pull:
            twin.ev("B", OPEN, timeout=60)
            twin.ev("B", GAPS, timeout=60)
            self.b.in_ns("umount", "-l", str(twin.WORK / "A/root/media" / VOL), check=False)
            for at in positions[3:6]:
                twin.ev("B", f'root.rtTr("/Client/Librarian/{self.who}/CurrentIndex").unnormalized = {at + 5}; "row"', timeout=60)
                time.sleep(1.0)
                print(f"stick pulled: B's screen {twin.evj('B', ROWS, timeout=60)}", flush=True)
            print(f"  longest stop of B's screen: {twin.evj('B', 'JSON.stringify(root.rtBench.gap)', timeout=60)} ms", flush=True)
            self.screen("B", "pulled")

    def console_knows_its_link_id(self) -> None:
        """A console's screen tells its service the unit's Engine Link id with its settings poll, with no linked view of
        any kind on; without the id it would answer no linked deck, neither about a LOAD nor about its list."""
        link = twin.ev("A", '(root.scTr("/Network/NetworkId") || {string: ""}).string').strip().strip("{}").lower()
        t0, heard = time.monotonic(), False
        while not heard and time.monotonic() - t0 < 60:
            probe = subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG["B"]["netns"], "curl", "-s", "-i", "-m", "3",
                                    f"http://{twin.SIDE_CFG['A']['ip']}:8080/peer/rekordbox/track-file?owner={link}"], capture_output=True, text=True).stdout
            heard = "x-rb-status: owner" in probe.lower()
            time.sleep(0 if heard else 0.5)
        self.expect(heard, f"the stick's console knows its Engine Link id from its own screen ({time.monotonic() - t0:.1f} s)")

    def run_engine_stick(self) -> None:
        """An Engine library and nothing of rekordbox's: B's list is what A's is, and the other deck is not asked row by row."""
        self.up()
        self.select("B")
        got, took = self.shown("B", 6.0)
        self.select("A")
        own, _ = self.shown("A", 6.0)
        print(f"an Engine stick: B's rows {got}, A's {own}", flush=True)
        self.expect(got == own, "B's list is as A's")
        asked = [x for x in (twin.WORK / "B/logs/engine.log").read_text(errors="replace").splitlines() if "linked list row" in x]
        print("\n".join(x[:160] for x in asked[:6]), flush=True)
        self.expect(len(asked) <= 2, f"the deck with that stick is asked at most twice, not row by row ({len(asked)})")
        self.select("B")
        print(f"LOAD on B: {self.load('B', 2, 2):.2f} s", flush=True)

    def why_none(self) -> None:
        """The other player's Engine Link id and what its service says to the question that looks for it."""
        link = twin.ev("A", '(root.scTr("/Network/NetworkId") || {string: ""}).string').strip().strip("{}").lower()
        probe = subprocess.run(["ip", "netns", "exec", twin.SIDE_CFG["B"]["netns"], "curl", "-s", "-i", "-m", "3",
                                f"http://{twin.SIDE_CFG['A']['ip']}:8080/peer/rekordbox/track-file?owner={link}"], capture_output=True, text=True).stdout
        head = [x for x in probe.splitlines() if x.startswith(("HTTP", "X-Rb")) or x.startswith("{")]
        print(f"  A's Engine Link id is {link!r}; its service says: {head}", flush=True)

    def run(self) -> None:
        self.up()
        if not twin.PLAYER:
            self.console_knows_its_link_id()
        files, filled = self.stick_state()
        n = self.select("B")
        print(f"B's list of A's stick: {n} rows", flush=True)
        got, took = self.shown("B")
        print(f"B's rows after {took:.1f} s: {got}", flush=True)
        self.screen("B", "list")
        if not self.args.expect_none and got != [1] * self.rows:
            time.sleep(6)
            again, took2 = self.shown("B")
            print(f"  opened again 6 s later: {again} after {took2:.1f} s", flush=True)
            p = twin.WORK / "B/logs/stream-sync.log"
            print("\n".join("  " + x[:200] for x in p.read_text(errors="replace").splitlines() if "linked deck" in x), flush=True)
        if self.args.expect_none:
            self.expect(got == [0] * len(TITLES), f"B's rows have no waveform, as before {got}")
            twin.ev("B", OPEN, timeout=60)
            print(f"LOAD on B: {self.load('B', 2, 2):.2f} s", flush=True)
            asked = [x for x in (twin.WORK / "B/logs/engine.log").read_text(errors="replace").splitlines() if "linked list row" in x]
            print(f"questions about rows: {len(asked)}; " + " | ".join(x.split("list row ")[1] for x in asked[:4]), flush=True)
            self.expect(len(asked) <= 2, f"a deck that cannot answer is asked once or twice, not row by row ({len(asked)})")
            # An empty row is not empty for good: the LOAD above filled the third row in the library itself. Engine keeps the
            # rows of a short list it has read; what makes it read them again is tried one after the other.
            again, _ = self.shown("B", 5.0)
            how = "closed and opened"
            print(f"after that LOAD, the list {how}: {again}", flush=True)
            if not any(again):
                self.select("B")
                again, _ = self.shown("B", 5.0)
                how = "the drive tapped again"
                print(f"after that LOAD, {how}: {again}", flush=True)
            for role in ("bpm", "song"):
                if any(again):
                    break
                twin.ev("B", f'Planck.librarianController.collectionController.sortColumn("{role}", Qt.DescendingOrder, false); "sorted"')
                time.sleep(1.0)
                again, _ = self.shown("B", 5.0)
                how = f"sorted by {role}"
                print(f"after that LOAD, {how}: {again}", flush=True)
            self.expect(sum(again) == 1, f"the loaded song's row has its picture, the others still none ({how}): {again}")
            return
        else:
            if got != [1] * self.rows:
                self.why_none()
            self.expect(got == [1] * self.rows and took <= 3.0, f"every row of B's list has its waveform within 3 s ({took:.1f} s) {got}")
        linked = self.pictures("B", "3band")
        for s in "AB":
            p = twin.WORK / s / "logs/engine.log"
            print("\n".join(x[:200] for x in p.read_text(errors="replace").splitlines() if "linked list row" in x), flush=True)
        self.select("A")
        own, took = self.shown("A")
        self.expect(own == [1] * self.rows, f"A's own list has them {own}")
        self.screen("A", "list")
        mine = self.pictures("A", "3band")
        if self.args.quick:
            same = sum(x == y for x, y in zip(mine, linked))
            print(f"OPENING: {sum(got)} of {self.rows} rows drawn on B, {same} the same pictures as A's", flush=True)
            if not all(got):  # what brings an empty row of a list too short to scroll back
                time.sleep(3)
                again, _ = self.shown("B", 5.0)
                print(f"  the list closed and opened: {again}", flush=True)
                if not all(again):
                    self.select("B")
                    again, _ = self.shown("B", 5.0)
                    print(f"  the drive tapped again: {again}", flush=True)
                if not all(again):
                    twin.ev("B", 'Planck.librarianController.collectionController.sortColumn("bpm", Qt.DescendingOrder, false); "sorted"')
                    time.sleep(1.0)
                    again, _ = self.shown("B", 5.0)
                    print(f"  sorted by BPM: {again}", flush=True)
                if not all(again):  # the song of the first empty row loaded, then the list sorted again
                    print(f"  LOAD of row {again.index(0) + 1}: {self.load('B', again.index(0), 2):.2f} s", flush=True)
                    twin.ev("B", 'Planck.librarianController.collectionController.sortColumn("song", Qt.AscendingOrder, false); "sorted"')
                    time.sleep(1.0)
                    again, _ = self.shown("B", 5.0)
                    print(f"  after that LOAD, sorted by title: {again}", flush=True)
            return
        if not self.args.expect_none:
            same = sum(x == y for x, y in zip(mine, linked))
            self.expect(len(mine) == len(linked) == self.rows and same == self.rows, f"the same picture on both, row by row: {same} of {self.rows}")
        if not self.args.expect_none:  # the Denon style, chosen on both: the same rows, drawn the same
            for s in "AB":
                self.style(s, "denon")
            self.select("B")
            got, _ = self.shown("B", 8.0)
            theirs = self.pictures("B", "denon")
            self.screen("B", "denon")
            self.select("A")
            self.shown("A", 8.0)
            mine = self.pictures("A", "denon")
            same = sum(x == y for x, y in zip(mine, theirs))
            self.expect(got == [1] * self.rows and same == self.rows, f"Denon style: {same} of {self.rows} the same on both, B {got}")
            for s in "AB":
                self.style(s, "3band")

        after, after_filled = self.stick_state()
        changed = sorted(k for k in set(files) | set(after) if files.get(k) != after.get(k))
        self.expect(not changed and after_filled == filled, f"browsing wrote nothing to the stick: {changed}, filled rows {filled} then {after_filled}")

        # The RGB style: Engine asks for OverviewData/<library>/<id>.rgb, over the link from the other player's Engine.
        self.style("B", "rgb")
        self.select("B")
        got, took = self.shown("B", 8.0)
        print(f"RGB: B's rows after {took:.1f} s: {got}", flush=True)
        self.screen("B", "rgb")
        self.style("A", "rgb")
        self.select("A")
        own, _ = self.shown("A", 8.0)
        self.expect(own == [1] * self.rows, f"RGB: A's own list keeps its pictures {own}")
        self.screen("A", "rgb")
        made = self.b.in_ns("sh", "-c", f"find '{twin.WORK}/A/root/media/{VOL}' -name '*.rgb' -printf '%f %s\\n'").stdout.split("\n")
        made = [x for x in made if x]
        self.expect(not made, f"RGB: no .rgb file is made on the stick {made}")
        for s in "AB":
            self.style(s, "3band")

        self.select("B")
        got, _ = self.shown("B")
        twin.ev("B", f'root.rtTr("/Client/Librarian/{self.who}/CurrentIndex").unnormalized = 2; "row"', timeout=60)
        time.sleep(1.0)
        t0 = time.monotonic()
        twin.ev("B", 'root.rtPress("/Client/Librarian/LoadToDeck2"); "load"', timeout=60)
        d = wait_for(lambda: (x := deck_info("B", 2)) and x["loaded"] and x["analyzed"] and not x["loading"] and x, timeout=40, interval=0.05,
                     label="B's LOAD")
        print(f"LOAD on B: {d['fn']} loaded and analysed after {time.monotonic() - t0:.2f} s", flush=True)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--reuse", action="store_true")
    ap.add_argument("--quick", action="store_true", help="the first opening of B's list only, against A's: for counting")
    ap.add_argument("--keep", action="store_true", help="leave the sandbox up")
    ap.add_argument("--expect-none", action="store_true")
    ap.add_argument("--old-a", type=Path)
    ap.add_argument("--old-b", type=Path)
    ap.add_argument("--big", type=int, default=0, help="songs of a big stick, scrolled")
    ap.add_argument("--hang", action="store_true")
    ap.add_argument("--cut", action="store_true")
    ap.add_argument("--pull", action="store_true")
    ap.add_argument("--engine-stick", action="store_true")
    args = ap.parse_args()
    assert os.environ.get("SHADOW_TWIN_WORK"), "set a fresh SHADOW_TWIN_WORK"
    c = Check(args)
    twin.ensure_base_artifacts(*c.b.build, build_suite=not args.reuse, build_packs=not args.reuse, build_hook=not args.reuse)
    shutil.rmtree(c.shots, ignore_errors=True)
    try:
        c.run_big() if args.big else c.run_engine_stick() if args.engine_stick else c.run()
    finally:
        if not args.keep:
            twin.cmd_down(argparse.Namespace(), quiet=True)
    print("check_link_list_waves: " + ("FAIL " + "; ".join(c.failed) if c.failed else "PASS"), flush=True)
    return 1 if c.failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
