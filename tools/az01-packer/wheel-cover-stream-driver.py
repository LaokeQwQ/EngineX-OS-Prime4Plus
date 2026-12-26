#!/usr/bin/env python3
"""Sandbox only, never shipped: #584, the cover of streamed songs on the deck and for the jog wheel (what /Engine/Deck1/AlbumArt holds is what its display
draws), at the first LOAD and at later ones, in the real Engine.

  TIDAL_COVERS=1 TIDAL_WORLD=$PWD/tools/az01-packer/wheel-cover-world.sh TIDAL_DRIVER=$PWD/tools/az01-packer/wheel-cover-stream-driver.py SBX_NO_DRAW=1 \\
      [TIDAL_REPO=<checkout>] bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> JC11
COVER_TURNS=1 loads each song once: the first LOAD.
"""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
source = open(os.path.join(HERE, "tidal-stems-driver.py"), encoding="utf-8").read()
exec(compile(source[:source.index("\ndef case_rows")], "tidal-stems-driver.py", "exec"))
SONGS = ("Charted Track", "This Deck Song", "Another Deck Song")  # a PNG, a JPEG, a PNG larger than 512 KB

js("dismiss()")
open_service("deezer")
check(open_list("Mock Chart", SONGS[0]), "the list opens")
got, waited = {}, {}
for turn in range(int(os.environ.get("COVER_TURNS", "3"))):
    for name in SONGS:
        js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, list().pCurrentIndex.translator.unnormalized = row(%s).index, 1)" % quote(name))
        time.sleep(0.4)
        js("(Planck.getProperty('/Client/Librarian/LoadToDeck1').translator.state = true, 1)")
        until(lambda: js("deck(1)"), lambda v: v["loaded"] and v["song"] == name, 30)
        start = time.time()
        size = until(lambda: js("(prop('/Engine/Deck1/AlbumArt') || {}).size"), lambda n: n, 8)
        # Which picture it is: the size of the JPEG alone tells these three apart.
        got.setdefault(name, []).append(size)
        waited.setdefault(name, []).append(round(time.time() - start, 1))
        time.sleep(1.5)
for name in SONGS:
    check(all(got[name]) and len(set(got[name])) == 1, "%s: the jog wheel has its cover at every LOAD" % name, (got[name], "seconds after the title: %s" % waited[name]))
check(len({s for v in got.values() for s in v if s}) == len([v for v in got.values() if any(v)]), "no song has the cover of another one", got)
with open(a.out + "/covers.log") as f:
    say("INFO", "asked of the cover server", f.read().split("\n")[:-1])
db = a.root + "/data/AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/stm.db"
for base in (db, a.root + "/data/enginex/stream-save/Engine Library/Database2/stm.db", a.root + "/media/STICK/Engine Library/Database2/stm.db"):
    try:
        with sqlite3.connect("file:%s?mode=ro&immutable=1" % base, uri=True) as d:
            say("INFO", base.split("/root/")[-1], d.execute("SELECT t.title, t.albumArtId, typeof(a.hash), substr(CASE WHEN typeof(a.hash)='blob' THEN hex(a.hash) ELSE a.hash END, 1, 20), "
                                                            "length(a.albumArt) FROM Track t LEFT JOIN AlbumArt a ON a.id = t.albumArtId").fetchall())
    except sqlite3.Error as e:
        say("INFO", base.split("/root/")[-1], e)
sys.exit(1 if failures else 0)
