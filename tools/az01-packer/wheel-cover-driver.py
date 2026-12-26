#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh), never shipped: #584, the cover on the display in the jog wheel, at the first LOAD of a song and at later ones, in the
real Engine. The displays are controller-seq-fixture.c's; what they were sent is read by wheel_display.py.

  python3 tools/az01-packer/wheel-cover-songs.py <work-dir>/covers                                                  once
  SFX_DISPLAYS=1 SFX_NO_DRAW=1 SFX_SONGS=<work-dir>/covers SFX_DRIVER=$PWD/tools/az01-packer/wheel-cover-driver.py \\
      [SFX_STOCK=1 SFX_STOCK_KEEP='ui-packs alsa-timestamp src-mode dsp-guards'] bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11
A drive that was used and comes back: SFX_STICK=<board>/stick-after of that run, with SFX_BEFORE='ln -s enginex-suite
/mnt/ex/engine-guardian; /mnt/ex/engine-guardian --heal-mount /media/STICK' for what EngineX does when it is plugged in, and
SFX_CASES=again. SFX_STICK_FS=vfat|exfat|ext4 puts a real file system under the drive.
COVER_ONLY='a.mp3 b.flac' takes only these; on a drive that was used, SFX_COVERS=<work-dir>/covers says which songs are meant.
Cases (default: first files again):
  first   every song is loaded from the Folder view, as one that is new to the drive
  files   the same once more
  path    every song is loaded by its path (AddToDatabaseAndLoadToDeck1), as one that is new to the drive
  play    every song plays long enough to come into the drive's history
  again   every song of the library is loaded from its list
  refuse  the display refuses one piece of a cover: what stands on it then
Output: covers.tsv, one line for each LOAD: what the deck has, what the library has, what the display got and shows.
"""
import json
import os
import shutil
import sqlite3
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import wheel_display  # noqa: E402

source = open(os.path.join(HERE, "stem-fx-driver.py"), encoding="utf-8").read()
exec(compile(source[:source.index("\ndef stemmed_deck")], "stem-fx-driver.py", "exec"))
STICK = a.root + "/media/STICK"
LIBRARY = STICK + "/Engine Library/Database2/m.db"
DISPLAY = a.root + "/tmp/wheel-display.bin"
got_by = {}  # song: the pictures the display got for it, in the order of the loads
table = open(a.out + "/covers.tsv", "w")
print("case", "song", "deck_bytes", "touchscreen", "row", "hash", "in_row", "file", "file_kind", "sent", "sha", "ms", "shows", sep="\t", file=table)


def wheel():
    return wheel_display.read(DISPLAY).get(0, wheel_display.Wheel()) if os.path.exists(DISPLAY) else wheel_display.Wheel()


def on_deck():
    return js("(() => { const t = k => tr('/Engine/Deck1/' + k) || {}; const c = t('AlbumArt'); return {song: String(t('Track/SongName').string || ''),"
              " loaded: !!t('Track/SongLoaded').state, busy: !!t('Track/SongLoading').state, art: c.size === undefined ? -1 : c.size,"
              " touch: (() => { const d = (PlanckGUI.views.performanceViewController.deckController.deckViews || [])[0];"
              " return d && d.artistSongView ? String(d.artistSongView.albumArtPath || '') : '?' })()} })()")


def in_library(song):
    """What the drive's library says about the song's cover: row, hash, bytes in the row, the file's size and kind."""
    import base64
    db = sqlite3.connect("file:%s?mode=ro" % LIBRARY.replace("?", "%3f"), uri=True, timeout=5)
    try:
        r = db.execute("SELECT t.albumArtId, a.hash, typeof(a.hash), length(a.albumArt) FROM Track t LEFT JOIN AlbumArt a ON a.id = t.albumArtId "
                       "WHERE t.title = ? ORDER BY t.id DESC LIMIT 1", (song,)).fetchone()
    finally:
        db.close()
    if not r:
        return ["-"] * 5
    name = base64.urlsafe_b64encode(r[1]).decode().rstrip("=") if isinstance(r[1], bytes) else ""
    path, size, kind = STICK + "/Engine Library/Artwork/%s.jpg" % name, "-", "-"
    if name and os.path.exists(path):
        size = os.path.getsize(path)
        with open(path, "rb") as f:
            head = f.read(12)
        kind = "jpeg" if head[:2] == b"\xff\xd8" else "png" if head[:4] == b"\x89PNG" else "webp" if head[8:] == b"WEBP" else head[:4].hex()
    return [r[0], "%s:%s" % (r[2], r[1].hex()[:12] if isinstance(r[1], bytes) else r[1]), r[3], size, kind]


def loaded(case, song, before):
    """Waits for the song and for a display that has been quiet for longer than Engine waits for a piece (3 s), and writes the line."""
    v = until(on_deck, lambda v: v["loaded"] and not v["busy"] and (song is None or v["song"] == song) and v["song"] != "", 25, 0.1)
    end = time.time() + (12 if os.path.exists(DISPLAY) else 0)
    last = (-1, -1)
    still = time.time()
    while time.time() < end:
        w = wheel()
        now = (len(w.covers), w.covers[-1]["pieces"] if w.covers else 0, w.cover())
        if now != last:
            last, still = now, time.time()
        if time.time() - still > 3.5:
            break
        time.sleep(0.15)
    v = on_deck()
    w = wheel()
    sent = w.covers[before:]
    sha = sent[-1]["sum"].hexdigest()[:12] if sent else "-"
    ms = "%.0f" % ((sent[-1]["end"] - sent[-1]["at"]) * 1000) if sent else "-"
    print(case, v["song"], v["art"], v["touch"] or "-", *in_library(v["song"]), len(sent), sha, ms, w.cover(), sep="\t", file=table, flush=True)
    got_by.setdefault(v["song"], []).append((("none" if not w.cover() else sha) if os.path.exists(DISPLAY) else "%d bytes" % v["art"] if v["art"] else "none", v["art"], "none" if v["touch"] in ("", "?", "qrc:/AlbumArtPlaceholder.png") else "cover"))
    return v


def open_files():
    """The Folder view, in the drive's folder with the songs: where a song that is new to the drive is loaded from."""
    js("(tr('/GUI/ShowBrowseView').state = true, tapText('Folder'))")
    time.sleep(1)
    for _ in range(5):
        js("tapText('music')")
        if until(rows, bool, 4):
            break
    return sorted(os.listdir(STICK + "/music"), key=str.lower)


def load_row(i, d=1):
    js("(tr('/GUI/ShowBrowseView').state = true, find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % i)
    time.sleep(0.25)
    js("(tr('/Client/Librarian/LoadToDeck%d').state = true, 1)" % d)


def title(name):
    return " ".join(w.capitalize() for w in name.rsplit(".", 1)[0].split("~")[0].split("-"))  # "png~3.mp3" is the third copy of a song


OWN = sorted(os.listdir(os.environ.get("SFX_COVERS") or os.environ["SFX_SONGS"]))
ONLY = os.environ.get("COVER_ONLY", "").split()
OWN = [n for n in OWN if not ONLY or n in ONLY]


def from_files(case):
    """Every row of the folder. A song without a title moves to the end of the list once Engine knows it: the songs count, not their order."""
    names = open_files()
    want = {title(n) for n in OWN}
    for i in [names.index(n) for n in OWN] if ONLY else range(len(names)):
        before, was = len(wheel().covers), on_deck()["song"]
        load_row(i)
        until(on_deck, lambda v: v["busy"] or v["song"] != was, 5, 0.05)
        want.discard(loaded(case, title(names[i]) if case == "first" and names[i] in OWN else None, before)["song"])
    check(not want, "%s: every song was on the deck" % case, sorted(want))


def case_first():
    until(lambda: os.path.exists(LIBRARY), bool, 60, 1)
    time.sleep(2)
    from_files("first")


def case_path():
    """By its path, as the Web Console and a linked player's copy are loaded. The deck knows no title then: only the library counts."""
    until(lambda: os.path.exists(LIBRARY), bool, 60, 1)
    time.sleep(4)
    for name in OWN:
        js("(() => { const u = tr('/Client/Librarian/AddToDatabaseAndLoadToDeck1'); u.url = ''; u.url = 'file:///media/STICK/music/%s'; return 1 })()" % name)
        time.sleep(2.5)
    for name in OWN:
        got = in_library(title(name))
        print("path", title(name), "-", "-", *got, "-", "-", "-", "-", sep="\t", file=table, flush=True)
        none = title(name) in ("None", "Flac None")
        check(got[4] == ("-" if none else "jpeg"), "path: %s: the library has its cover" % title(name), got)


def case_files():
    from_files("files")


def case_play():
    """Four songs at a time play long enough to come into the history (40 s)."""
    names = open_files()
    for k in range(0, len(OWN), 4):
        for d, name in enumerate(OWN[k:k + 4], 1):
            load_row(names.index(name), d)
            until(lambda: js("deck(%d)" % d), lambda v: v["loaded"], 10)
        time.sleep(1)
        js("([1, 2, 3, 4].forEach(d => { tr('/Engine/Deck' + d + '/Play').state = true }), 1)")
        time.sleep(44)
        js("([1, 2, 3, 4].forEach(d => { tr('/Engine/Deck' + d + '/Play').state = false }), 1)")
        open_files()


def case_again():
    """From the library's own list, not from the files."""
    until(lambda: os.path.exists(LIBRARY), bool, 60, 1)
    time.sleep(2)
    browse()
    db = sqlite3.connect("file:%s?mode=ro" % LIBRARY, uri=True)
    n = db.execute("SELECT count(*) FROM Track").fetchone()[0]
    db.close()
    for i in range(n):
        before, was = len(wheel().covers), on_deck()["song"]
        load_row(i)
        until(on_deck, lambda v: v["busy"] or v["song"] != was, 5, 0.05)
        loaded("again", None, before)


def case_refuse():
    import urllib.request
    for name, n in (("jpeg-500.mp3", 0), ("png.mp3", 3), ("jpeg-1400.mp3", 0)):
        before = len(wheel().covers)
        if n:
            urllib.request.urlopen("http://127.0.0.1:8098/display?refuse=%d" % n, timeout=5).read()
        js("load(%s, 1)" % json.dumps("/media/STICK/music/" + name))
        loaded("refuse%d" % n, None, before)


def judge():
    """Every LOAD of a song shows the picture its first one showed, and no two songs the same."""
    owner = {}
    for song, got in sorted(got_by.items()):
        pictures = {g[0] for g in got}
        check(len({g[2] for g in got}) == 1, "%s: the touchscreen has the same at every LOAD" % song, got)
        want_none = song in ("None", "Flac None") or song.lower().startswith(("other", "parts"))
        check(len(pictures) == 1 and (("none" in pictures) == want_none), "%s: the deck and the wheel have its cover at every LOAD" % song, got)
        for p in pictures - {"none", "-"}:
            check(owner.setdefault(p, song) == song, "%s: the cover is its own" % song, "%s has it too" % owner[p] if owner[p] != song else p)


js("dismiss()")
time.sleep(2)
js("dismiss()")
w = wheel()
if os.environ.get("SFX_DISPLAYS", "0") == "1":
    check(bool(w.changes), "the display in the jog wheel is taken into use", w.changes)
try:
    for c in a.cases or ["first", "files", "again"]:
        {"first": case_first, "files": case_files, "path": case_path, "play": case_play, "again": case_again, "refuse": case_refuse}[c]()
    if a.cases != ["refuse"]:
        judge()
finally:
    table.close()
    shutil.rmtree(a.out + "/stick-after", ignore_errors=True)
    shutil.copytree(STICK, a.out + "/stick-after", copy_function=shutil.copy, dirs_exist_ok=True)
sys.exit(1 if failures else 0)
