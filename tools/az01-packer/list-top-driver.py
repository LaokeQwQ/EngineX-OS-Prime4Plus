#!/usr/bin/env python3
"""Sandbox only, never shipped: #579, where a list stands after it was sorted, in the real Engine. Real taps on the sort buttons, the browse knob's own bytes.

  python3 tools/az01-packer/list-top-driver.py --stick <dir>          once: a rekordbox stick with 60 short songs (made here, no Pioneer file)
  a drive:  SFX_STICK=<dir> SFX_BEFORE='/mnt/ex/rb-bridge --mount-path /media/STICK' SFX_PANEL64=1 SFX_DRIVER=$PWD/tools/az01-packer/list-top-driver.py \\
                bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP13 JP21 RMZ2
  a CDJ:    <dir> as <work-dir>/cdj-stick, <work-dir>/cdj-peer as no-internet-driver.py says, then
            TIDAL_WORLD=$PWD/tools/az01-packer/no-internet-world.sh TIDAL_DRIVER=$PWD/tools/az01-packer/list-top-driver.py OFFLINE_NET=cable OFFLINE_LOGIN=own \\
                TIDAL_SETTINGS='prolink_share=1' bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> JP13
LIST_OLD=1: nothing is judged, the lines only say what happens (the official software with SFX_STOCK=1, or the code before)."""
import json
import os
import re
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
if "--stick" in sys.argv:
    from pathlib import Path
    sys.path.insert(0, os.path.join(HERE, "../shadow-twin"))
    from rb_stick import Spec, write_stick
    # Title, tempo and place in the list all go another way.
    write_stick(Path(sys.argv[sys.argv.index("--stick") + 1]), [
        Spec("song-%02d" % n, "wav", 90.0 + (n * 7) % 60, 6.0, title="Song %02d" % ((n * 23) % 60 + 1), folder="Contents") for n in range(60)])
    sys.exit(0)
CDJ = "TIDAL_CGROUP" in os.environ or "OFFLINE_NET" in os.environ
base = "tidal-stems-driver.py" if CDJ else "stem-fx-driver.py"
source = open(os.path.join(HERE, base), encoding="utf-8").read()
cut = "\ndef case_rows" if CDJ else "if not until(lambda: seen[0], bool, 150, 1):"
exec(compile(source[:source.index(cut)], base, "exec"))
OLD = os.environ.get("LIST_OLD") == "1"
KNOB = {"JP13": (0, 6), "JP07": (0, 6), "JP21": (15, 5), "NH08": (15, 5), "NH10": (15, 5), "RMZ2": (4, 0)}[a.board]
LIST = "find(o => o.objectName === 'Browser_TrackList')[0]"
wrong = 0


def judge(ok, text, detail=""):
    global wrong
    if OLD:
        say("INFO", ("as asked: " if ok else "not so: ") + text, detail)
    else:
        wrong += not ok
        check(ok, text, detail)


def turn(clicks):
    import urllib.request
    for _ in range(abs(clicks)):
        if CDJ:  # that sandbox has no panel: what JogOutput.qml does with the knob's bytes
            js("(Planck.getProperty('/Qml/ControlFocus/Index').translator.%sValue(%f, 1, 0, false, false, 0), 1)" % ("inc" if clicks > 0 else "dec", 1 / 63))
            continue
        urllib.request.urlopen("http://127.0.0.1:8098/cc?ch=%d&cc=%d&val=%d" % (KNOB[0], KNOB[1], 1 if clicks > 0 else 127), timeout=5).read()
        time.sleep(0.05)
    time.sleep(0.4)


def state():
    return js("(() => { const t = %s; if (!t) return null; const r = find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && shown(o), t).filter(o => box(o).y >= box(t).y - 40).sort((a, b) => a.index - b.index);"
              " return { y: Math.round(t.contentY), row: t.currentRowIndex, index: t.pCurrentIndex.translator.unnormalized, n: t.rowCount, first: r.length ? [r[0].index, String(r[0].modelData.song)] : null,"
              " here: (r.find(o => o.isCurrentRow) || { modelData: { song: '' } }).modelData.song, busy: !!t.updating } })()" % LIST)


def still(seconds=25 if CDJ else 12):
    """The list once nothing moves any more."""
    last, since, end = None, time.time(), time.time() + seconds
    while time.time() < end:
        v = state()
        if v != last:
            last, since = v, time.time()
        elif v and v["n"] and not v["busy"] and time.time() - since > (6 if CDJ else 0.9):
            break
        time.sleep(0.15)
    return last


def quiet():
    """What a list must not do by itself: put a song on a deck, or play one."""
    return js("[1, 2, 3, 4].map(n => { const p = Planck.getProperty('/Engine/Deck' + n + '/Track/SongLoaded'); return !!(p && p.translator && p.translator.state) })"
              ".concat([!!(%s.previewController && %s.previewController.isPreviewing)])" % (LIST, LIST))


def pick(row):
    until(lambda: js("!%s.scStaysTop" % LIST), bool, 6)
    js("(%s.pCurrentIndex.translator.unnormalized = %d, 1)" % (LIST, row))
    time.sleep(0.8)


def button(name):
    v = until(lambda: js("tap(find(o => o.objectName === %s && shown(o))[0])" % json.dumps(name)), lambda v: v == "tapped", 8)
    if v != "tapped":
        say("FAIL", "no button " + name)
    return v == "tapped"


def reverse():
    button("Browser_TrackList_SortMenuSortOrderButton")


def by(column):
    if button("Browser_TrackList_SortMenuButton"):
        time.sleep(0.8)
        button("SortMenu_Button_" + column)
        time.sleep(0.4)


def picture(name):
    if os.environ.get("SFX_NO_DRAW") != "1" and os.environ.get("SBX_NO_DRAW") != "1":
        js("shot(%s)" % json.dumps("%s-%s" % (a.board, name)))
        time.sleep(0.8)


def walk(where):
    """One list, sorted in every way a DJ has."""
    was = quiet()
    js("(Planck.getProperty('/Qml/ControlFocus/FocusArea').translator.string = 'Tracklist', 1)")  # as after a tap on a song; in the tree of playlists the knob turns there
    pick(0)
    v0 = still()
    say("INFO", where + ": the list", v0)
    if not v0 or v0["n"] < 20:
        return check(False, where + ": a list long enough", v0)
    picture(where.replace(" ", "-") + "-1-before")
    top = lambda v: v["y"] < 46 and v["row"] == v["index"] == 0 and v["first"][0] == 0
    reverse()
    v1 = still()
    picture(where.replace(" ", "-") + "-2-turned-round")
    judge(top(v1) and v1["first"][1] != v0["first"][1], where + ": turned round at its top, it shows its new first song, selected", v1)
    judge(js("Planck.getProperty('/Qml/ControlFocus/FocusArea').translator.string") == "Tracklist", where + ": the knob is still the list's")
    turn(2)
    v = still()
    judge(v["row"] == v["index"] == 2 and v["y"] < 46, where + ": the knob goes on from there", v)
    pick(0)
    still()
    reverse()
    v = still()
    judge(top(v) and v["first"][1] == v0["first"][1], where + ": and back", v)
    if by("BPM") is None:
        v = still()
        judge(top(v), where + ": by another column", v)
        picture(where.replace(" ", "-") + "-3-bpm")
        by("Title")
        judge(top(still()), where + ": by the title", state())
    pick(3)
    reverse()
    v = still()
    judge(top(v), where + ": the fourth song selected, the list at its top", v)
    pick(0)
    still()
    reverse(), time.sleep(0.25), reverse()
    v = still()
    judge(top(v), where + ": turned round twice in a moment", v)
    if not CDJ:  # a list that is read again is empty for a moment, and the knob of an empty list is the tree's: Engine's own way
        pick(0), still()
        reverse(), time.sleep(0.2)
        turn(3)
        v = still()
        judge(v["row"] == v["index"] and v["row"] <= 3 and v["y"] < 46, where + ": the knob right after the tap", v)
    # Further down the list it is as before: the song counts, not the place.
    pick(25)
    v2 = still()
    reverse()
    v3 = still()
    picture(where.replace(" ", "-") + "-4-further-down")
    say("PASS" if v3["here"] == v2["here"] and v3["row"] == v3["index"] else "INFO" if OLD or CDJ else "FAIL", where + ": further down it follows the song that is selected", [v2, v3])
    pick(0), still()
    check(quiet() == was, where + ": no song was loaded or played by it", quiet())
    return True


if CDJ:
    if not until(lambda: http("/agent/state")["up"], bool, 120, 1):
        say("FAIL", "Engine's UI did not come up")
        sys.exit(1)
    clear()
    until(lambda: js("root.scUiLoaded"), bool, 30)
    until(lambda: js("Planck.librarianController.devicesController.getCurrentDevicePath()"), lambda v: v.endswith("STICK"), 20)
    time.sleep(3)
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("root.scOpen('rekordbox')")
    title = next((x for x in until(on_screen, lambda s: any(re.search("CDJ-3000.*(Tracks|Matrix)", x) for x in s), 40) if re.search("CDJ-3000.*(Tracks|Matrix)", x)), None)
    check(title and open_list(title, "Song"), "the CDJ's list opens", title)
    time.sleep(3)
    walk("a CDJ")
else:
    if not until(lambda: seen[0], bool, 150, 1):
        say("FAIL", "Engine's UI did not come up")
        sys.exit(1)
    until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
    time.sleep(2)
    js("dismiss()")
    js("(tr('/GUI/ShowBrowseView').state = true, tapText('Playlists'))")
    time.sleep(1)
    say("INFO", "on the screen", js("texts().map(t => t[0]).slice(0, 50)"))
    if "Search" in os.environ.get("LIST_CASES", "Search"):
        js("(tr('/Client/Librarian/SearchBoxOpen').state = true, 1)"), time.sleep(1.5)
        js("(tr('/Client/Librarian/Collection/Search').string = 'Song', 1)"), time.sleep(2.5)
        walk("a search")
        js("(tr('/Client/Librarian/SearchBoxOpen').state = false, 1)"), time.sleep(1.5)
    for name, what in (("Collection", "the collection"), ("Matrix", "a playlist")):
        if name in os.environ.get("LIST_CASES", "Collection Matrix").split():
            check(js("tapText(%s)" % json.dumps(name)) == "tapped", what + " opens")
            time.sleep(1.5)
            walk(what)
sys.exit(1 if any(" FAIL" in x or x.startswith("FAIL") for x in open(a.out + "/results.txt")) else 0)
