#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh, SFX_DRIVER): #593 with the owner's steps. The unit makes the Stems of a song of the card, no deck holds it,
the unit's screen shows Engine's Stems list (or the collection), and Recalculate is pressed in the Web Console (POST /api/stems/requests).
For On Deck and for Official (Engine): what the Console says in the end and what became of the Stems file.

    SFX_NO_DRAW=1 SFX_STICK_FS=exfat SFX_DRIVER=$PWD/tools/az01-packer/stems-recalc593-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11S

RECALC_TARGETS="official" runs one of them alone; SFX_REPO=<checkout> takes the hook, the pack and the service from other code."""
import glob
import json
import os
import sys
import time
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, PASS and FAIL
exec(compile(head[:head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())
CARD = a.root + "/media/STICK/Engine Library"


def console(path, body=None):
    code = open(a.root + "/data/enginex/state/access-token").read().strip()
    request = urllib.request.Request("http://127.0.0.1:8080" + path, data=None if body is None else json.dumps(body).encode(),
                                     headers={"Authorization": "Bearer " + code, "Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=90) as answer:
        return json.load(answer)


def files():
    """Name -> (where, when written)."""
    found = {}
    for where, folder in (("stems", CARD + "/Stems"), ("waiting", CARD + "/.enginex/stems-old"), ("ours", CARD + "/.enginex/stems")):
        for f in glob.glob(folder + "/*.stems*"):
            if f.endswith((".stems", ".stems.enginex")):
                found[os.path.basename(f)] = (where, os.stat(f).st_mtime_ns)
    return found


def screen(what):
    js("(tr('/GUI/ShowBrowseView').state = true, tapText('Playlists'))")
    time.sleep(1.0)
    js("tapText(%s)" % json.dumps(what))
    time.sleep(2.0)
    return js("[String(tr('/Client/Librarian/Collections').string), Planck.librarianController.collectionController.isCurrentCollectionStemslist, %s.length]" % ROWS)


def recalculate(target, shown, song):
    on = screen(shown)
    rows_ = console("/api/stems/files")["files"]
    row = [f for f in rows_ if f.get("filename") == song]
    if not check(len(row) == 1 and row[0].get("token"), "the Console lists the song", [f.get("filename") for f in rows_]):
        return
    row = row[0]
    before, started = files(), time.time()
    refs = {k: row.get(k) for k in ("libraryUuid", "trackId", "token")}
    posted = console("/api/stems/requests", {"action": "recalculate", "items": [refs]})
    say("INFO", "%s, %s on screen (%s): Recalculate posted" % (target, shown, on), json.dumps(posted)[:200])
    states, last = [], None
    while time.time() - started < 240:
        mine = [r for r in console("/api/stems/requests")["requests"] if r.get("trackId") == row["trackId"]]
        now = (mine[-1]["status"], mine[-1].get("reason", "")) if mine else ("none", "")
        if now != last:
            states.append([int(time.time() - started)] + list(now))
            last = now
        if now[0] in ("done", "failed", "skipped"):
            break
        time.sleep(1)
    end = time.time() + 90  # the new ones
    while last[0] == "done" and time.time() < end and files().get(song, ("", 0))[1] == before[song][1]:
        time.sleep(1)
    time.sleep(4)
    after = files()
    anew = after.get(song, ("", 0))[0] == "stems" and after[song][1] != before[song][1]
    others = {k: v for k, v in before.items() if k != song} == {k: v for k, v in after.items() if k != song}
    check(last[0] == "done" and anew and others, "%s, %s on screen: Recalculate makes the Stems anew" % (target, shown),
          "console %s | file %s, written anew: %s | other files untouched: %s | decks loaded %s" % (
              states, after.get(song, ("gone",))[0], anew, others, js("[deck(1).loaded, deck(2).loaded]")))


if not until(lambda: seen[0], bool, 150, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    time.sleep(2)
    js("dismiss()")
    until(lambda: os.path.exists(CARD + "/Database2/m.db"), bool, 90, 1)
    time.sleep(3)
    for n in (1, 2):
        js("importTrack('/media/STICK/music/parts-%d.wav')" % n)
        time.sleep(3)
    have = until(browse, lambda r: len(r) >= 2, 60, 2)
    for row_ in have[:2]:
        js("render(%s)" % json.dumps(row_[0]))
    until(files, lambda f: len(f) >= 2 and all(v[0] == "stems" for v in f.values()), 200, 2)
    time.sleep(8)
    made = files()
    if check(len(made) >= 2, "the unit has made the Stems of two songs", made):
        song = sorted(made)[0]
        for target in (os.environ.get("RECALC_TARGETS") or "local official").split():
            check(ui("stemsTarget=" + target), "Stems are made with " + target)
            time.sleep(6)  # the deck reads its settings
            recalculate(target, "Collection", song)
            time.sleep(8)
            recalculate(target, "Stems", song)
            time.sleep(8)
    check(os.path.exists(a.root + "/proc/%d" % a.engine), "Engine is still running")
except Exception as e:
    say("FAIL", "the run stopped", repr(e))
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
