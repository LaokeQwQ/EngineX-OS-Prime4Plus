#!/usr/bin/env python3
"""Sandbox only, never shipped: #475, from the LOAD button to the song on the deck, for songs of a stick, in the real Engine
(tidal-stems-sandbox.sh with the stick of preview-sound-sandbox.sh). One line per song and round, then the medians, in ms from the press:
title (the deck names the song), loaded (Engine says it can be played), grid (tempo and waveform data are there). Songs are read from the
stick each time: what the host has of them in memory is dropped before the press.

  TIDAL_STICK=<work-dir>/stick.img TIDAL_STICK_BPS=10000000 TIDAL_DRIVER=$PWD/tools/az01-packer/stick-load-driver.py SBX_NO_DRAW=1 \\
      TIDAL_REPO=<checkout> [TIDAL_STOCK=1 TIDAL_WORLD=<file that writes hook-disable.conf>] bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> JP21
LOAD_ROUNDS (default 3), LOAD_SONGS ('Wav One|Mp3 One|...'), LOAD_KEEP=1 keeps the memory, as for a song that was loaded before.
LOAD_SLOW=3.2 gives each thread of Engine that fraction of a processor, as slow as a unit's (a quota on the whole of it does not slow one thread).
Case "stems" makes the Stems of a song once and leaves the file in <board>/made.stems.
"""
import glob
import json
import os
import statistics
import sys
import threading
import time

HERE = os.path.dirname(os.path.abspath(__file__))
source = open(os.path.join(HERE, "tidal-stems-driver.py"), encoding="utf-8").read()
exec(compile(source[:source.index("\ndef case_rows")], "tidal-stems-driver.py", "exec"))
SONGS = (os.environ.get("LOAD_SONGS") or "Wav One|Mp3 One|Flac Big|M4a One|Flac New|Mp3 Two").split("|")
STICK = a.root + "/media/STICK"

WATCH = r"""(() => {
  const w = {t: Qt.createQmlObject('import QtQml; Timer { interval: 4; repeat: true }', probe, 'watch'), at: {}, slow: 0, last: 0, song: '', from: 0}
  const p = k => (Planck.getProperty('/Engine/Deck1/Track/' + k) || {}).translator || {}
  w.t.triggered.connect(() => {
    const now = Date.now()
    if (w.last) w.slow = Math.max(w.slow, now - w.last)
    w.last = now
    const note = (k, v) => { if (v && w.at[k] === undefined) w.at[k] = now - w.from }
    const busy = !!p('SongLoading').state || !p('SongLoaded').state
    note('begins', busy)
    if (w.at.begins === undefined) return
    const own = String(p('SongName').string || '') === w.song
    note('title', own)
    note('loaded', own && !!p('SongLoaded').state && !busy)
    note('grid', own && !!p('SongLoaded').state && !!p('SongAnalyzed').state && !busy)
  })
  w.press = song => {
    w.song = song; w.at = {}; w.slow = 0; w.last = 0; w.from = Date.now(); w.t.start()
    Planck.getProperty('/Client/Librarian/LoadToDeck1').translator.state = true
    return 1
  }
  tools.watch = w
  return 1
})()"""


def slow_down(k):
    """Every thread of Engine, also those that come later, gets a millisecond of every k. In the group that caps the stick, so that cap stays."""
    group, proc = os.environ["TIDAL_CGROUP"], a.root + "/proc"
    with open(a.out + "/cgroup.txt", "w") as f:
        f.write(group)

    def put(path, text):
        with open(path, "w") as f:
            f.write(text)
    engine = next(int(p) for p in os.listdir(proc) if p.isdigit() and os.path.exists("%s/%s/cmdline" % (proc, p))
                  and open("%s/%s/cmdline" % (proc, p), "rb").read().startswith(b"/usr/Engine/Engine"))
    done = set()

    def more():
        while os.path.isdir("%s/%d/task" % (proc, engine)):
            for t in os.listdir("%s/%d/task" % (proc, engine)):
                if t not in done:
                    done.add(t)
                    d = "%s/t%s" % (group, t)
                    try:
                        os.mkdir(d)
                        put(d + "/cgroup.type", "threaded")
                        if len(done) == 1:
                            put(group + "/cgroup.subtree_control", "+cpu")
                        put(d + "/cpu.max", "1000 %d" % (1000 * k))
                        put(d + "/cgroup.threads", t)
                    except OSError as e:
                        if e.errno not in (2, 3):
                            say("INFO", "a thread keeps its speed", repr(e))
            time.sleep(0.02)
    threading.Thread(target=more, daemon=True).start()
    time.sleep(2)
    say("INFO", "threads slowed by %g" % k, len(done))


def forget():
    """The stick's files leave the host's memory, so the next read comes from the stick."""
    if os.environ.get("LOAD_KEEP"):
        return
    for f in glob.glob(STICK + "/**/*", recursive=True):
        if os.path.isfile(f) and not f.endswith((".db", "-wal", "-shm", "-journal")):
            fd = os.open(f, os.O_RDONLY)
            os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
            os.close(fd)


def open_stick():
    """The stick's playlist, on screen. Engine takes a drive only when it comes from another one (preview-sound-driver.py)."""
    pick = ("(() => { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.model(); for (let i = 0; i < m.rowCount(); i++)"
            " if (/%s$/.test(String(m.data(m.index(i, 0), 257)))) { s.select(m.index(i, 0)); return 1 } return 0 })()")
    for name in ("SamplerDemoDevice", "STICK"):
        for _ in range(3):
            js(pick % name)
            if until(lambda: js("Planck.librarianController.devicesController.getCurrentDevicePath()"), lambda v: v.endswith(name), 8).endswith(name):
                break
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
    js("tapText('Tones')")
    return until(lambda: js("rowItems().map(r => String(r.modelData.song))"), lambda v: SONGS[0] in v, 20)


def focus(song):
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
    at = js("(() => { const c = Planck.librarianController.collectionController, m = c.collectionModel; for (let i = 0; i < m.rowCount(); i++)"
            " if (String(m.data(m.index(i, 0), 257)) === %s) { list().pCurrentIndex.translator.unnormalized = i; return i } return -1 })()" % quote(song))
    time.sleep(0.6)
    return at


def case_load():
    took = {}
    js(WATCH)
    for n in range(int(os.environ.get("LOAD_ROUNDS") or 3)):
        for song in SONGS:
            if focus(song) < 0:
                say("FAIL", "%s is not on the stick" % song)
                continue
            forget()
            js("tools.watch.press(%s)" % quote(song))
            v = until(lambda: js("({at: tools.watch.at, slow: tools.watch.slow, stems: deck(1).stemmed})"), lambda v: "grid" in v["at"], 25, 0.2)
            js("(tools.watch.t.stop(), 1)")
            say("INFO", "%s, round %d" % (song, n + 1), v)
            took.setdefault(song, []).append(v["at"])
            time.sleep(1.2)
    for song, rounds in took.items():
        line = {k: round(statistics.median(r.get(k, 99999) for r in rounds)) for k in ("begins", "title", "loaded", "grid")}
        say("PASS" if line["loaded"] < 99999 else "FAIL", "LOAD %s" % song, line)


def case_stems():
    song = SONGS[0]
    focus(song)
    seen = stems(song, 200)
    found = until(lambda: [f for f in glob.glob(STICK + "/Engine Library/Stems/*") if os.path.getsize(f) > 100000], bool, 30, 2)
    if check(found, "the Stems of %s are made" % song, seen[-3:]):
        with open(found[0], "rb") as f, open(a.out + "/made.stems", "wb") as g:
            g.write(f.read())
        with open(a.out + "/made.name", "w") as g:
            g.write(os.path.basename(found[0]))


if not until(lambda: http("/agent/state")["up"], bool, 120, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    clear()
    rows = open_stick()
    say("INFO", "the stick", rows)
    if os.environ.get("LOAD_SLOW"):
        slow_down(float(os.environ["LOAD_SLOW"]))
    time.sleep(3)
    for name in a.cases or ["load"]:
        {"load": case_load, "stems": case_stems}[name]()
except Exception as e:
    say("FAIL", "the run stopped", repr(e))
sys.exit(1 if failures else 0)
