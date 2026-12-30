#!/usr/bin/env python3
"""Sandbox only (tidal-stems-sandbox.sh), never shipped: the DJ of the #513 run. It works the real Engine's screen through
tidal-stems-probe.qml with real touches, waits for what the screen, the decks and the stand-in TIDAL show, and writes PASS / FAIL lines.

Cases (all by default, in this order; each can run alone):
  rows       the swipe of a TIDAL row offers stock's actions and one Stems action, on both sides
  plain      load a TIDAL track, tap Stems on its row, watch the row until the render ends, load the track again: the deck has Stems
  version    the same for a track with a version and two artists, not loaded before
  encrypted  Stems on a track TIDAL sends encrypted: the notice, and its file is never asked for
  small      a track TIDAL sends as AAC in an MP4, which has no title: with its Stems the deck shows the song and its artist, not the file's name
  marks      the list shows which TIDAL tracks have Stems: the icon comes after the render, then what made them, in every list, only on
             those rows, and stays over a restart; the row is swiped and loaded as before
  loads      the same playlist, no Stems tapped: a TIDAL track loaded with Deezer open and a Deezer row loaded with TIDAL open, by touch and
             by what the LOAD button triggers, each put its own song on the deck (the file Engine plays is compared, not only the title)
  elsewhere  a playlist and the Prepare list holding a TIDAL track and a Deezer row: each gets its own song, whatever service is open
  player     the drive comes from another player: a row with that player's number plays its own song, found here by its name; one no service
             has, and one under an old number that is another song on this deck, say so, and nothing else loads
  delete     (only when named) Delete Stems on a held streamed song: the button, the question, the refusals while a deck holds it, what
             is left afterwards, Stems made again, and the same from the Web Console
  deletelists (only when named) the button on a search result and in the Prepare list, and a delete from the Prepare list
  deleteplanted (only when named) as delete, for the 64-bit boards: their sandbox renders no Stems, so a file stands for them
  twins      (only when named) two drives hold rows of two players under the same old numbers: this deck's own rows on CARD, the other
             player's on STICK. Own one first and other one first, on two decks: an own row plays its song, the other says where it is from
--js runs one expression in the probe and prints its value.
"""
import argparse
import glob
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request
import zlib

p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--port", type=int, default=9100)
p.add_argument("--js", help="run one expression in the probe and print its value")
p.add_argument("--board", default="")
p.add_argument("--root", default="", help="the sandbox's root directory")
p.add_argument("--out", default=".")
p.add_argument("cases", nargs="*")
a = p.parse_args()
BASE = "http://127.0.0.1:%d" % a.port


def http(path, body=None):
    with urllib.request.urlopen(urllib.request.Request(BASE + path, data=body.encode() if body is not None else None), timeout=70) as r:
        return json.load(r)


def js(code):
    v = http("/agent/run", code)
    if v.get("error"):
        raise RuntimeError("%s: %s" % (code[:80], v["error"]))
    return v.get("value")


if a.js:
    print(json.dumps(js(a.js), indent=1, ensure_ascii=False))
    sys.exit(0)

failures = 0


def say(kind, text, detail=""):
    global failures
    failures += kind == "FAIL"
    line = "%s %s %s%s" % (kind, a.board, text, " | " + str(detail) if detail != "" else "")
    print(line, flush=True)
    with open(a.out + "/results.txt", "a") as f:
        f.write(line + "\n")


def check(ok, text, detail=""):
    say("PASS" if ok else "FAIL", text, detail)
    return bool(ok)


def until(get, ok, seconds, every=0.4):
    end = time.time() + seconds
    while True:
        v = get()
        if ok(v) or time.time() > end:
            return v
        time.sleep(every)


def quote(s):
    return json.dumps(s)


def on_screen():
    return [t[0] for t in js("texts()")]


def shot(name):
    js("shot(%s)" % quote(name))
    until(lambda: js("shots.indexOf(%s) >= 0" % quote(name)), bool, 15)


def tap(text, seconds=15):
    return until(lambda: js("tapText(%s)" % quote(text)), lambda v: v == "tapped", seconds) == "tapped"


def asked(since=0):
    """The stand-in TIDAL's requests from number `since` on."""
    return http("/log?from=%d" % since)


def media(requests, track):
    return [r for r in requests if r["path"].startswith("/media/") and r["path"].endswith("track=%d" % track)]


def clear():
    """No dialog in the way: the first-start wizard, Engine's "No source drive available" and our notices."""
    js("dismiss()")
    for _ in range(4):
        time.sleep(0.4)
        if js("tapText('OK')") != "tapped" and js("tapText('Ok')") != "tapped":
            return


def open_service(name):
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryStreaming, 1)")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingPlaylists, 1)")
    js("root.scOpen(%s)" % quote(name))
    v = until(lambda: js("pack()"), lambda v: v["scope"] == name and not v["pending"] and v["provider"].upper() == "TIDAL", 20)
    clear()
    return v


def open_list(title, row):
    """Opens a playlist of the open service and waits for a row of it."""
    for _ in range(4):
        if tap(title, 10) and until(lambda: js("!!row(%s)" % quote(row)), bool, 8):
            return True
        clear()
    return False


def swipe(name, dx):
    """Swipes a row far enough for its buttons, and returns their labels once they stand still on the screen."""
    for _ in range(4):
        js("swipe(%s, %d)" % (quote(name), dx))
        v = until(lambda: js("actions(%s)" % quote(name)), lambda v: v and v["state"] == "SHOWS_BUTTON", 8)
        if v and v["state"] == "SHOWS_BUTTON":
            time.sleep(0.4)
            return v["labels"]
        js("close(%s)" % quote(name))  # a second swipe on an open row would carry it on to a load
        clear()
    return []


def tap_action(name, label):
    """Swipes a row and taps one of its buttons."""
    labels = swipe(name, -96)
    want = next((t for t in labels if t == label or (label == "deck" and t.startswith(("Deck", "Layer")))), None)
    if not want:
        return False
    # The deck bar can show the same words: the button is the one inside the row.
    return js("tap(find(o => o.text === %s && 'font' in o && shown(o), row(%s))[0])" % (quote(want), quote(name))) == "tapped"


def deck():
    return js("[1, 2, 3, 4].map(n => deck(n)).find(d => d.loaded) || deck(1)")


def load(name, want):
    if not tap_action(name, "deck"):
        return None
    v = until(deck, want, 30)
    return v


def back_to_list():
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    time.sleep(1)


def stems(name, seconds=240):
    """Taps Stems on a row, follows the row and Engine's queue to the end. Returns the states the row showed."""
    if not tap_action(name, "Stems"):
        say("FAIL", "%s: no Stems button to tap" % name)
        return []
    seen, end, started = [], time.time() + seconds, False
    while time.time() < end:
        v = js("({row: actions(%s), queue: queue()})" % quote(name))
        state = [t for t in (v["row"] or {"texts": []})["texts"] if t.startswith("Stems\u2026") or "%" in t or t == "Download failed"]
        if state and (not seen or seen[-1] != state[0]):
            seen.append(state[0])
        marks = v["queue"]["marks"]
        started = started or v["queue"]["total"] > 0
        started = started or bool(marks) and all(isinstance(m, int) for m in marks.values())  # queued, and over between two looks
        if state == ["Download failed"] or (started and v["queue"]["total"] == 0 and not any(m == "wait" for m in marks.values())):
            break
        if len(seen) == 2:
            shot("%s-row-%s" % (a.board, name.split()[0].lower()))
        time.sleep(0.5)
    return seen


def rendered(name, seen):
    check(any("%" in s for s in seen) and "Download failed" not in seen, "%s: the row shows its Stems on their way" % name, seen[:2] + ["..."] + seen[-2:])


def stemmed_after_load(name, number, title):
    v = load(name, lambda v: v["loaded"] and v["stemmed"] and v["song"].startswith(title))
    ok = bool(v and v["loaded"] and v["stemmed"] and v["song"].startswith(title))
    shot("%s-deck-%s" % (a.board, name.split()[0].lower()))
    check(ok, "%s: loaded again, the deck has its Stems" % name, v)


def case_rows():
    for side, dx in (("left", -96), ("right", 96)):
        labels = swipe("Plain Track", dx)
        shot("%s-swipe-%s" % (a.board, side))
        # Stock's own actions (a deck first; Prepare and Download on the left) stay, with one Stems action after them.
        check(len(labels) > 1 and labels[0].startswith(("Deck", "Layer")) and ("Prepare" in labels or side == "right") and labels[-1] == "Stems" and
              len([t for t in labels if "stem" in t.lower()]) == 1, "a TIDAL row's swipe, %s" % side, labels)
        js("close('Plain Track')")
        until(lambda: js("actions('Plain Track')"), lambda v: v and not v["state"], 5)


def case_plain():
    v = load("Plain Track", lambda v: v["loaded"] and str(v["uri"]).startswith("streaming:"))
    check(v and v["loaded"] and v["uri"] == "streaming://TIDAL/Track/77640617" and not v["stemmed"], "Plain Track streams from TIDAL, without Stems", v)
    back_to_list()
    n = len(asked())
    seen = stems("Plain Track")
    rendered("Plain Track", seen)
    got = asked(n)
    check(len(media(got, 77640617)) >= 1 and all(r["auth"] == "none" for r in media(got, 77640617)),
          "Plain Track: the file came from TIDAL's media host, which never saw the login", [r["path"] for r in got])
    stemmed_after_load("Plain Track", 77640617, "Plain Track")
    back_to_list()


def case_version():
    seen = stems("Versioned Track")
    rendered("Versioned Track", seen)
    stemmed_after_load("Versioned Track", 77640618, "Versioned Track")
    back_to_list()


def case_encrypted():
    n = len(asked())
    if not tap_action("Encrypted Track", "Stems"):
        say("FAIL", "Encrypted Track: no Stems button to tap")
        return
    found = until(on_screen, lambda t: any(s.startswith("TIDAL sends this track encrypted") for s in t), 20)
    shot("%s-encrypted" % a.board)
    check(any(s.startswith("TIDAL sends this track encrypted") for s in found), "Encrypted Track: the notice says why")
    got = asked(n)
    check(any("/77640619/playbackinfopostpaywall" in r["path"] for r in got) and not media(got, 77640619), "Encrypted Track: TIDAL was asked, its file was not",
          [r["path"].split("?")[0] for r in got])
    clear()


def case_small():
    rendered("Small File Track", stems("Small File Track"))
    v = load("Small File Track", lambda v: v["loaded"] and v["stemmed"])
    names = until(lambda: js("['SongName', 'ArtistName', 'AlbumName'].map(k => { const t = Planck.getProperty('/Engine/Deck1/Track/' + k); return t && t.translator ? String(t.translator.string) : null })"),
                  lambda n: n[0] == "Small File Track", 10)
    shot("%s-deck-small" % a.board)
    check(bool(v and v["loaded"] and v["stemmed"]) and names[:2] == ["Small File Track", "Mock Artist"], "Small File Track: with its Stems the deck shows its title and artist", [names, v])
    back_to_list()


def marked(name):
    return js("(() => { const r = row(%s); return !!r && find(o => o.objectName === 'StemsIcon', r).some(shown) })()" % quote(name))


def made_by(name):
    return js("(() => { const r = row(%s), l = r ? find(o => o.objectName === 'EngineX_StemsSource', r).filter(shown)[0] : null; return l ? String(l.text) : '' })()" % quote(name))


def case_marks():
    check(not marked("Second Plain Track") and not marked("Encrypted Track"), "marks: rows without Stems have no icon")
    if not marked("Plain Track"):
        rendered("Plain Track", stems("Plain Track"))
    began = time.time()
    check(until(lambda: marked("Plain Track"), bool, 60), "marks: the row has the Stems icon once its Stems exist")
    check(time.time() - began < 15, "marks: and that soon after the render", "%.1f s" % (time.time() - began))
    check(not marked("Second Plain Track") and not marked("Encrypted Track"), "marks: the other rows still have none")
    made = until(lambda: made_by("Plain Track"), bool, 75)  # read from the files on every drive, so it comes later than the icon
    check(made in ("Deck", "Engine", "HPSS") or made.startswith("HTDemucs"), "marks: the row names what made its Stems", made)
    shot("%s-marks" % a.board)
    labels = swipe("Plain Track", -96)
    check(len([t for t in labels if "stem" in t.lower()]) == 1 and labels[0].startswith(("Deck", "Layer")), "marks: the row is swiped as before", labels)
    js("close('Plain Track')")
    until(lambda: js("actions('Plain Track')"), lambda v: v and not v["state"], 5)
    stemmed_after_load("Plain Track", 77640617, "Plain Track")
    restart_engine()
    open_service("tidal")
    if check(open_list("Mock Set", "Plain Track"), "marks: after a restart TIDAL's playlist opens"):
        check(until(lambda: marked("Plain Track"), bool, 60) and not marked("Second Plain Track"), "marks: after a restart the icon is there again")
    # Another service's rows, and a local list with the same track in it.
    open_service("deezer")
    if check(open_list("Mock Chart", "Deezer Song"), "marks: Deezer's list opens"):
        time.sleep(1)
        check(not any(marked(n) for n in ("Deezer Song", "Charted Track")), "marks: Deezer's rows have no icon")
        seed((("Plain Track", "Mock Artist", "streaming://TIDAL/Track/77640617"), ("Plain Track", "Another Artist", "streaming://TIDAL/Track/77640699"),
              ("Second Plain Track", "Other Artist", "streaming://TIDAL/Track/77640620")), "Marked Set")
        v = open_local("CollectionNameCraylist", "Marked Set")
        got = until(lambda: js("rowItems().map(r => [String(r.modelData.song), String(r.modelData.artist), find(o => o.objectName === 'StemsIcon', r).some(shown)])"),
                    lambda g: any(r[2] for r in g), 45)
        shot("%s-marks-local" % a.board)
        check(sorted(got) == [["Plain Track", "Another Artist", False], ["Plain Track", "Mock Artist", True], ["Second Plain Track", "Other Artist", False]],
              "marks: in a playlist on the drive, with Deezer open, the same track has it, one of the same name does not", got)
    open_service("tidal")
    open_list("Mock Set", "Plain Track")


def seed_lists():
    """A playlist with a TIDAL track and the open Deezer list's rows."""
    deezer = {r["song"]: r["uri"] for r in js("rows()")["rows"]}
    seed((("Second Plain Track", "Other Artist", "streaming://TIDAL/Track/77640620"), ("Deezer Song", "Deezer Artist", deezer["Deezer Song"]),
          ("Charted Track", "Deezer Artist", deezer["Charted Track"])))


def seed(tracks, name="Local Set", drive="STICK", restart=True):
    """The DJ's drive gets a playlist of tracks, as Engine keeps them: all read streaming://TIDAL/Track/<number>. (Engine reads a drive
    once, so it starts again afterwards.) A track is 24 seconds long, as the stand-in's songs are, unless a fourth value says otherwise."""
    db = sqlite3.connect(a.root + "/media/%s/Engine Library/Database2/m.db" % drive, timeout=10)
    if db.execute("SELECT 1 FROM Playlist WHERE title = ?", (name,)).fetchone():
        db.close()
        return
    uuid = db.execute("SELECT uuid FROM Information").fetchone()[0]
    last = db.execute("SELECT max(coalesce(max(id), 0), coalesce(max(originTrackId), 0)) FROM Track").fetchone()[0]  # Engine keeps its streamed tracks here too
    ids = []
    for n, (title, artist, uri, *length) in enumerate(tracks, 1):
        have = db.execute("SELECT id FROM Track WHERE path = ?", (uri,)).fetchone()  # Engine has it here since the deck played it
        if have:
            ids.append(have[0])
            continue
        row = {"id": last + n, "playOrder": n, "length": length[0] if length else 24, "year": 0, "path": uri, "filename": title + ".temp", "title": title, "artist": artist, "key": -1, "rating": 0,
               "isPlayed": 0, "isAnalyzed": 0, "isAvailable": 1, "isMetadataOfPackedTrackChanged": 0, "isPerfomanceDataOfPackedTrackChanged": 0,
               "isMetadataImported": 1, "pdbImportKey": 0, "streamingSource": "Tidal", "uri": uri, "isBeatGridLocked": 0, "streamingFlags": 1, "explicitLyrics": 0,
               "originDatabaseUuid": uuid, "originTrackId": last + n}  # as Engine writes a streamed track; a list finds its tracks by this number
        ids.append(db.execute("INSERT INTO Track(%s) VALUES(%s)" % (",".join(row), ",".join("?" * len(row))), list(row.values())).lastrowid)
    playlist = db.execute("INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) "
                          "VALUES(?, 0, 1, 0, datetime('now'), 1)", (name,)).lastrowid
    following = 0
    for i in reversed(ids):
        following = db.execute("INSERT INTO PlaylistEntity(listId, trackId, databaseUuid, nextEntityId, membershipReference) VALUES(?, ?, ?, ?, 0)",
                               (playlist, i, uuid, following)).lastrowid
    db.commit()
    db.close()
    if restart:
        restart_engine()


def restart_engine():
    open(a.out + "/restart", "w").close()
    until(lambda: os.path.exists(a.out + "/restart"), lambda v: not v, 30)
    time.sleep(6)  # the old Engine's last question to the stand-in is over
    until(lambda: http("/agent/state")["up"], bool, 120, 1)
    clear()


def open_local(collection, title="", song="Second Plain Track"):
    # The stick comes a moment after Engine is up.
    until(lambda: js("(() => { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.model(); for (let i = 0; i < m.rowCount(); i++)"
       " if (/STICK/.test(String(m.data(m.index(i, 0), 257)))) { s.forceSelect(m.index(i, 0)); return 1 } return 0 })()"), bool, 15)
    time.sleep(1)
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryPlanck, 1)")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = %s, 1)" % collection)
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, 1)")
    if title:
        tap(title)
    return until(lambda: js("rows()"), lambda v: any(r["song"] == song for r in v["rows"]), 15)


def deezer_row_stays(where):
    """No Deezer account is real here, so its Stems end in a failure: what counts is that TIDAL is never asked for a song by its number."""
    n = len(asked())
    if not check(tap_action("Deezer Song", "Stems"), "%s: a Deezer row offers Stems" % where):
        return
    until(on_screen, lambda t: "Download failed" in t or any(s.startswith("No signed-in service") for s in t), 60)
    got = asked(n)
    check(not any("playbackinfo" in r["path"] or r["path"].startswith("/media/") for r in got), "%s: the Deezer row is not fetched from TIDAL" % where,
          [r["path"].split("?")[0] for r in got])
    clear()


def case_elsewhere():
    v = open_service("deezer")
    check(v["scope"] == "deezer" and v["loggedIn"], "Deezer is open, the TIDAL login is still on the deck", v)
    if not check(open_list("Mock Chart", "Deezer Song"), "Deezer's list opens"):
        return
    seed_lists()
    v = until(lambda: js("pack()"), lambda v: v["loaded"], 30)
    check(v["scope"] == "deezer" and v["loggedIn"], "after a restart Deezer is still the open service", v["scope"])
    v = open_local("CollectionNameCraylist", "Local Set")
    shot("%s-local-set" % a.board)
    if check(any(r["song"] == "Second Plain Track" for r in v["rows"]), "a playlist on the deck has both, Deezer open",
             [(r["song"], r["uri"], r["provider"]) for r in v["rows"]] + [v["collection"], v["category"]]):
        n = len(asked())
        rendered("Second Plain Track (a playlist, Deezer open)", stems("Second Plain Track"))
        got = asked(n)
        check(len(media(got, 77640620)) >= 1, "Second Plain Track: from TIDAL, by its number", [r["path"].split("?")[0] for r in got])
        stemmed_after_load("Second Plain Track", 77640620, "Second Plain Track")
        back_to_list()
        deezer_row_stays("a playlist, Deezer open")
    open_local("CollectionNameCraylist", "Local Set")
    check(tap_action("Deezer Song", "Prepare"), "a Deezer row of the playlist goes to the Prepare list")
    time.sleep(2)
    open_service("tidal")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNamePreparelist, 1)")  # what its sidebar button does
    v = until(lambda: js("rows()"), lambda v: any(r["song"] == "Deezer Song" for r in v["rows"]), 15)
    shot("%s-prepare" % a.board)
    if check(any(r["song"] == "Deezer Song" for r in v["rows"]), "the Prepare list beside TIDAL has it",
             [(r["song"], r["uri"]) for r in v["rows"]] + [v["collection"], v["category"], v["streaming"]]):
        deezer_row_stays("Prepare beside TIDAL")


def press_load(name):
    """The panel's LOAD button on a row: the row gets the focus, and the button's assignment triggers the deck's load."""
    js("(list().pCurrentIndex.translator.unnormalized = row(%s).index, 1)" % quote(name))
    time.sleep(0.5)
    js("(Planck.getProperty('/Client/Librarian/LoadToDeck1').translator.state = true, 1)")
    return True


def songs_on_the_deck():
    """The songs in the files Engine keeps of the streams it loaded."""
    known = {open("%s/../%s.flac" % (a.out, n), "rb").read(): n for n in ("plain", "deezer")}
    out = {}
    for f in glob.glob(a.root + "/data/downloads/**/*", recursive=True):
        if os.path.isfile(f):
            out[f] = known.get(open(f, "rb").read(), "?")
    return out


def loads_its_song(name, uri, song, where, service):
    """Loads a row by touch and by LOAD, and compares what Engine plays."""
    for how, press in (("touch", lambda n: tap_action(n, "deck")), ("LOAD", press_load)):
        n, before = len(asked()), songs_on_the_deck()
        check(press(name), "%s, %s: %s is pressed" % (where, how, name))
        v = until(deck, lambda v: v["loaded"] and v["song"] == name and v["uri"] == uri, 30)
        got = until(lambda: [s for f, s in songs_on_the_deck().items() if f not in before or how == "LOAD"], lambda s: song in s, 15)
        wrong = [s for s in got if s != song] if how == "touch" else []
        shot("%s-load-%s-%s" % (a.board, name.split()[0].lower(), how.lower()))
        check(v["loaded"] and v["song"] == name and v["uri"] == uri and not v["stemmed"], "%s, %s: %s is on the deck" % (where, how, name), v)
        check(song in got and not wrong, "%s, %s: it plays its own song" % (where, how), got)
        tidal = [r["path"].split("?")[0] for r in asked(n) if "/tracks/" in r["path"] or r["path"].startswith("/media/")]
        check(bool(tidal) == (song == "plain") or how == "LOAD" and not tidal, "%s, %s: TIDAL is asked for its own track only" % (where, how), tidal)
        check(js("root.scOwnService(1)") == service, "%s, %s: the deck shows %s's mark" % (where, how, service), js("root.scOwnService(1)"))
        back_to_list()


def case_loads():
    open_service("deezer")
    if not check(open_list("Mock Chart", "Charted Track"), "Deezer's list opens"):
        return
    seed_lists()
    uris = {r["song"]: r["uri"] for r in open_local("CollectionNameCraylist", "Local Set")["rows"]}
    if not check({"Second Plain Track", "Charted Track"} <= set(uris) and js("root.scScope") == "deezer", "a playlist has a TIDAL and a Deezer track, Deezer open", uris):
        return
    loads_its_song("Second Plain Track", uris["Second Plain Track"], "plain", "Deezer open", "tidal")
    v = open_service("tidal")
    check(v["scope"] == "tidal" and v["loggedIn"], "TIDAL is open and signed in", v["scope"])
    open_local("CollectionNameCraylist", "Local Set")
    loads_its_song("Charted Track", uris["Charted Track"], "deezer", "TIDAL open", "deezer")


def case_player():
    theirs, nowhere, old = ("streaming://TIDAL/Track/%d" % n for n in (1900000077, 1900000078, 58))
    busy = "streaming://TIDAL/Track/90000003"
    seed((("Plain Track", "Mock Artist", theirs), ("Nowhere Song", "Nobody", nowhere), ("Deck A Song", "Alice", old, 31), ("Busy Song", "Tina", busy)), "Other Player")
    uris = {"Plain Track": theirs, "Nowhere Song": nowhere, "Deck A Song": old, "Busy Song": busy}
    for service in ("deezer", "tidal"):
        open_service(service)
        js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryPlanck, 1)")
        v = until(lambda: open_local("CollectionNameCraylist", "Other Player", "Plain Track"), lambda v: any(r["song"] == "Nowhere Song" for r in v["rows"]), 20)
        if not check(any(r["song"] == "Nowhere Song" for r in v["rows"]), "%s open: the other player's playlist" % service, [(r["song"], r["uri"]) for r in v["rows"]]):
            return
        n = len(asked())
        check(tap_action("Plain Track", "deck"), "%s open: its row is loaded" % service)
        v = until(deck, lambda v: v["loaded"] and v["uri"] == theirs, 30)
        check(v["loaded"] and v["song"] == "Plain Track" and v["uri"] == theirs, "%s open: the row's song is on the deck" % service, v)
        check("plain" in until(lambda: list(songs_on_the_deck().values()), lambda s: "plain" in s, 15), "%s open: it plays that song" % service, list(songs_on_the_deck().values()))
        shot("%s-player-%s" % (a.board, service))
        back_to_list()
        for name in ("Nowhere Song", "Deck A Song"):
            check(tap_action(name, "deck"), "%s open: %s is loaded" % (service, name))
            said = until(on_screen, lambda t: any("added on another player" in s for s in t), 15)
            shot("%s-player-%s-%s" % (a.board, service, name.split()[0].lower()))
            check(any("added on another player" in s for s in said), "%s open: %s: the deck says where it is from" % (service, name), [s for s in said if len(s) > 25])
            check(deck()["song"] != name, "%s open: %s: nothing loads" % (service, name), deck())
            clear()
            back_to_list()
        # A refusal must not make Engine load another number, or write one over the DJ's row.
        check(tap_action("Busy Song", "deck"), "%s open: a track is loaded while TIDAL is busy" % service)
        time.sleep(8)
        check(not deck()["loaded"], "%s open: TIDAL is busy: nothing loads" % service, [deck(), [t for t in on_screen() if len(t) > 25]])
        clear()
        back_to_list()
        now = {r["song"]: r["uri"] for r in js("rows()")["rows"]}
        check(now == uris, "%s open: the rows of the playlist keep their numbers" % service, now)
        stray = [r["path"] for r in asked(n) if "/tracks/19000000" in r["path"] or "/tracks/58/" in r["path"]]
        check(not stray, "%s open: TIDAL is not asked for the other player's numbers" % service, stray)


def open_drive(drive, title, song):
    """Chooses the drive in Source and opens a playlist of it, as the DJ does."""
    for _ in range(3):
        js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
        for text in ("Source", drive, "Playlists", title):
            time.sleep(0.8)
            tap(text, 5)
        v = until(lambda: js("rows()"), lambda v: any(r["song"] == song for r in v["rows"]), 8)
        if any(r["song"] == song for r in v["rows"]):
            break
        clear()
    return {r["song"]: r["uri"] for r in v["rows"]}


def drive_row(drive, title):
    db = sqlite3.connect(a.root + "/media/%s/Engine Library/Database2/m.db" % drive, timeout=10)
    row = db.execute("SELECT t.id, t.uri, t.title, t.artist FROM Track t JOIN PlaylistEntity e ON e.trackId = t.id WHERE t.title = ?", (title,)).fetchall()
    db.close()
    return row


def load_to(n, name, how):
    if how == "touch":  # the row's own buttons: a player's goes to the deck of the layer on show, a console has one for each deck
        js("(() => { const p = Planck.getProperty('/GUI/Decks/Deck/Layer'); if (p && p.translator) p.translator.index = %d; return 1 })()" % (n - 1))
        time.sleep(0.5)
        for dx in (-96, 96):
            labels = swipe(name, dx)
            for text in labels:
                if text in ("Deck %d" % n, "Layer " + "AB"[n - 1]):
                    return js("tap(find(o => o.text === %s && 'font' in o && shown(o), row(%s))[0])" % (quote(text), quote(name))) == "tapped"
            js("close(%s)" % quote(name))
            time.sleep(1)
        say("INFO", "the row's buttons", labels)
        return False
    js("(list().pCurrentIndex.translator.unnormalized = row(%s).index, 1)" % quote(name))
    time.sleep(0.5)
    js("(Planck.getProperty('/Client/Librarian/LoadToDeck%d').translator.state = true, 1)" % n)
    return True


def case_soak():
    """An evening of streamed tracks (TIDAL_LOADS, 60): three songs in turn on two playing decks; what Engine holds is measured every ten
    loads (ui-soak-trace.c, <board>/soak.tsv; ui_soak_report.py prints the slopes). Needs TIDAL_TRACE=1."""
    loads = int(os.environ.get("TIDAL_LOADS", 60))
    open_service("deezer")
    if not check(open_list("Mock Chart", "Charted Track"), "Deezer's list opens"):
        return
    seed_lists()
    songs = ["Second Plain Track", "Deezer Song", "Charted Track"]
    if not check(set(songs) <= {r["song"] for r in open_local("CollectionNameCraylist", "Local Set")["rows"]}, "the playlist has the three songs"):
        return
    with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "ui-soak-helpers.js")) as f:
        js("(tools.soak = " + f.read().split("*/")[-1] + ", 1)")

    def measure(label):
        js("(prop('/GUI/ShowBrowseView').state = false, dismiss(), 1)")
        time.sleep(1.5)
        js("tools.soak.gc(%s)" % (label if label.isdigit() else 0))
        time.sleep(0.7)
        js("tools.soak.snap('%s')" % label)

    measure("start")
    missed = 0
    for n in range(loads):
        d, name = 1 + n % 2, songs[(n + n // 2) % len(songs)]
        js("tools.soak.lag(%d, 'rest')" % n)
        js("(prop('/GUI/ShowBrowseView').state = true, prop('/Engine/Deck%d/Play').state = false, 1)" % d)
        if not until(lambda: js("!!row(%s)" % quote(name)), bool, 10):
            clear()
            open_local("CollectionNameCraylist", "Local Set")
        js("(list().pCurrentIndex.translator.unnormalized = row(%s).index, 1)" % quote(name))
        time.sleep(0.4)
        js("tools.soak.watch(%d, %d, %s)" % (n, d, quote("streamed")))
        js("(prop('/Client/Librarian/LoadToDeck%d').state = true, 1)" % d)
        if until(lambda: js("tools.soak.busy()"), lambda v: not v, 40):
            missed += 1
            say("INFO", "load %d, %s, did not end" % (n, name), [js("deck(%d)" % d), [t for t in on_screen() if len(t) > 25]])
            clear()
            if len(songs) > 2:
                songs.remove(name)  # a service this sandbox has no downloader for
        js("(prop('/Engine/Deck%d/Play').state = true, prop('/GUI/ShowBrowseView').state = false, 1)" % d)
        time.sleep(1.5)
        js("tools.soak.lag(%d, 'load')" % n)
        if n % 10 == 9:
            measure(str(n + 1))
    check(missed <= loads // 10, "the loads end", "%d of %d did not" % (missed, loads))
    js("([1, 2].forEach(d => prop('/Engine/Deck' + d + '/Play').state = false), 1)")
    time.sleep(20)
    measure("end")
    js("tools.soak.trim()")


def case_twins():
    old = "streaming://TIDAL/Track/%d"
    own = {58: "This Deck Song", 59: "Another Deck Song"}
    theirs = {58: ("Plain Track", "Mock Artist"), 59: ("Second Plain Track", "Other Artist")}
    # Before the other player's stick is there: the row plays under its old number, and the DJ sets a hot cue on it.
    open_service("deezer")
    seed([(own[n], "Bob", old % n) for n in own], "Own List", "CARD")
    cue = "[1, 2].map(d => ['Exists', 'Position', 'Name'].map(k => { const t = prop('/Engine/Deck' + d + '/Track/QuickCue1' + k); return t ? (k === 'Exists' ? t.state : k === 'Name' ? t.string : Math.round(t.value)) : null }))[1]"
    open_drive("CARD", "Own List", own[59])
    load_to(2, own[59], "LOAD")
    v = until(lambda: js("deck(2)"), lambda v: v["loaded"], 45)
    check(v["loaded"] and v["uri"] == old % 59, "with no other song under its number, the own row keeps it", v)
    js("(prop('/Engine/Deck2/Track/QuickCue1SetPosition').value = 123456, 1)")
    time.sleep(1)
    js("(prop('/Engine/Deck2/Track/QuickCue1Name').string = 'MY CUE', 1)")
    time.sleep(3)
    set_cue = js(cue)
    check(set_cue[0] and set_cue[2] == "MY CUE", "a hot cue is set on it", set_cue)
    seed([theirs[n] + (old % n,) for n in theirs], "Stick List")
    before = {n: drive_row("CARD", own[n]) for n in own}

    def load_own(n, d, how):
        have, since = songs_on_the_deck(), len(asked())
        uris = open_drive("CARD", "Own List", own[n])
        check(load_to(d, own[n], how), "deck %d, %s: its own row %s (%s) is loaded" % (d, how, own[n], uris.get(own[n])))
        v = until(lambda: js("deck(%d)" % d), lambda v: v["loaded"] and v["song"] == own[n], 45)
        shot("%s-twins-own-%d-%d" % (a.board, n, d))
        check(v["loaded"] and v["song"] == own[n], "deck %d, %s: the own row is on the deck" % (d, how), v)
        number = int(str(v["uri"]).rsplit("/", 1)[-1] or 0)
        check(number >= 1900000000, "deck %d, %s: under a number of its own, so Engine keeps no file under the old one" % (d, how), v["uri"])
        got = [s for f, s in songs_on_the_deck().items() if f not in have]
        check("deezer" in songs_on_the_deck().values() and "plain" not in got, "deck %d, %s: it plays this player's song" % (d, how), got)
        check(not [r for r in asked(since) if "/tracks/" in r["path"]], "deck %d, %s: TIDAL is not asked for it" % (d, how))
        return number

    def load_theirs(n, d, how, held):
        name, have = theirs[n][0], songs_on_the_deck()
        open_drive("STICK", "Stick List", name)
        check(load_to(d, name, how), "deck %d, %s: the other player's row %s is loaded" % (d, how, name))
        said = until(on_screen, lambda t: any("added on another player" in s for s in t), 20)
        shot("%s-twins-theirs-%d-%d" % (a.board, n, d))
        check(any("added on another player" in s for s in said), "deck %d, %s: the deck says where %s is from" % (d, how, name), [s for s in said if len(s) > 25])
        time.sleep(3)
        clear()
        check(js("deck(%d)" % d) == held, "deck %d, %s: nothing else loads" % (d, how), js("deck(%d)" % d))
        check(songs_on_the_deck() == have, "deck %d, %s: no file came" % (d, how), songs_on_the_deck())
        check(drive_row("STICK", name)[0][1:] == (old % n,) + theirs[n], "%s: the other player's row is as it was" % name, drive_row("STICK", name))

    empty = js("deck(2)")
    number = load_own(58, 1, "LOAD")
    load_theirs(58, 2, "LOAD", empty)
    held = js("deck(1)")
    check(held["song"] == own[58], "deck 1 still has its song", held)
    load_theirs(59, 2, "touch", empty)
    second = load_own(59, 2, "touch")
    check(js(cue) == set_cue, "the row has its hot cue under the new number", js(cue))
    check(second != number, "the two songs have two numbers", [number, second])
    check(load_own(58, 1, "LOAD") == number, "the row that has its new number loads again under it")
    for n in own:
        now = drive_row("CARD", own[n])
        say("INFO", "the own row on the drive", [before[n], now])
        check(len(now) == 1 and now[0][0] == before[n][0][0] and now[0][2:] == before[n][0][2:], "%s: still one row of its playlist, with its name" % own[n], now)
    kept = songs_on_the_deck()
    restart_engine()
    say("INFO", "the files Engine keeps, before and after its restart", [kept, songs_on_the_deck()])
    check(load_own(58, 1, "LOAD") == number, "after a restart of Engine the row loads under its new number")


def gain(n):
    """What deck n's header says about its Track Gain: the console's state, and the badges that can be seen."""
    return js("(() => ({status: root.scTrackGainStatus[%d] || null, "
              "badges: find(o => o.objectName === 'EngineX_TrackGainBadge' && o.tg && shown(o)).map(o => [o.tg.state, o.tg.text])}))()" % n)


def case_gain():
    """#470: Track Gain on Load of a streamed track (needs TIDAL_SETTINGS='track_gain=-3'). The header flashes while the track is measured, then
    shows the gain; the next load has it at once. The songs here are short, so the flashing can be over between two looks: INFO, not a check."""
    for service, title, name in (("deezer", "Mock Chart", "Charted Track"), ("tidal", "Mock Set", "Plain Track")):
        open_service(service)
        if not check(open_list(title, name), "gain: %s's list opens" % service):
            continue
        v = load(name, lambda v: v["loaded"] and v["song"] == name)
        if not check(bool(v and v["loaded"] and v["song"] == name), "gain: %s: the track is on the deck" % name, v):
            continue
        n, seen, end = v.get("n", 1), [], time.time() + 60
        while time.time() < end:
            g = gain(n)
            now = [(g["status"] or {}).get("state"), (g["status"] or {}).get("reason"), g["badges"][:1]]
            if not seen or seen[-1] != now:
                seen.append(now)
            if now[0] == "measured" and now[2]:
                break
            time.sleep(0.2)
        shot("%s-gain-%s" % (a.board, service))
        say("INFO", "gain: %s: what the header went through" % name, seen)
        check(seen[-1][0] == "measured" and seen[-1][2] and seen[-1][2][0][1].endswith(" dB"), "gain: %s: the header shows the gain of a streamed track" % name, seen[-1])
        back_to_list()


# --- #470: what a DJ has prepared on a streamed song ---------------------------------------------------------------------
# Positions in samples, odd on purpose: a cue that lands near is not a cue that lands right.
PREP_HOT = [[i + 1, 30011 + i * 120007, name, color] for i, (name, color) in enumerate(
    zip("Intro Verse Chorus Drop Break Build Outro Mix".split(),
        "#ffff0000 #ffff8800 #ffffee00 #ff33cc33 #ff00cccc #ff3366ff #ff9933ff #ffff33aa".split()))]
PREP_LOOPS = [[1, 0.20, 0.25, "Loop A", "#ff33cc33"], [3, 0.57, 0.65, "Loop B", "#ffff8800"]]  # parts of the song
PREP_CUE = 0.3137


def unpack(b):
    return zlib.decompress(b[4:]) if b and len(b) > 4 else b""


def quick_cues(b):
    raw = unpack(b)
    if not raw:
        return None
    n, at, hot = struct.unpack(">q", raw[:8])[0], 8, []
    for i in range(n):
        size = raw[at]
        name = raw[at + 1:at + 1 + size].decode("utf-8", "replace")
        at += 1 + size
        pos = struct.unpack(">d", raw[at:at + 8])[0]
        if pos != -1:
            hot.append([i + 1, pos, name, "#" + raw[at + 8:at + 12].hex()])
        at += 12
    main, set_, first = struct.unpack(">d?d", raw[at:at + 17])
    return {"hot": hot, "cue": main, "cueSet": set_, "firstCue": first}


def saved_loops(b):
    if not b:
        return None
    n, at, out = struct.unpack("<q", b[:8])[0], 8, []
    for i in range(n):
        size = b[at]
        name = b[at + 1:at + 1 + size].decode("utf-8", "replace")
        at += 1 + size
        start, end, has_start, has_end = struct.unpack("<dd??", b[at:at + 18])
        if has_start or has_end:
            out.append([i + 1, start, end, name, "#" + b[at + 18:at + 22].hex()])
        at += 22
    return out


def beat_grid(b):
    """The sample rate, the length, and the two grids Engine keeps: its own and the DJ's (position, beat, beats to the next)."""
    raw = unpack(b)
    if not raw:
        return None
    rate, samples = struct.unpack(">dd", raw[:16])
    at, grids = 17, []
    for _ in range(2):
        n = struct.unpack(">q", raw[at:at + 8])[0]
        at += 8
        grids.append([list(struct.unpack("<dqi", raw[at + 24 * i:at + 24 * i + 20])) for i in range(n)])
        at += 24 * n
    return {"rate": rate, "samples": samples, "set": raw[16], "own": grids[0], "dj": grids[1]}


def track_data(b):
    raw = unpack(b)
    return list(struct.unpack(">dq", raw[:16])) if raw else None


def library_rows():
    """Every track of every library Engine has in the sandbox (read only), with its performance data."""
    out = []
    for f in sorted(glob.glob(a.root + "/data/**/Database2/*.db", recursive=True) + glob.glob(a.root + "/media/*/Engine Library/Database2/*.db")):
        if os.path.basename(f) not in ("m.db", "stm.db"):
            continue
        try:
            db = sqlite3.connect("file:%s?mode=ro" % urllib.parse.quote(f), uri=True, timeout=10)
            cur = db.execute("SELECT t.id, t.path, t.uri, t.title, t.isAnalyzed, t.isBeatGridLocked, p.trackData, p.beatData, p.quickCues, p.loops, t.lastEditTime "
                             "FROM Track t LEFT JOIN PerformanceData p ON p.trackId = t.id")
            for i, path, uri, title, analyzed, locked, td, bd, qc, lp, edit in cur.fetchall():
                out.append({"lib": f[len(a.root):].replace("/data/AppDataUser/AIR Music Technology/Engine", "/engine"), "id": i, "path": path, "uri": uri, "edit": edit,
                            "title": title, "analyzed": analyzed, "locked": locked, "track": track_data(td), "grid": beat_grid(bd),
                            "cues": quick_cues(qc), "loops": saved_loops(lp)})
            db.close()
        except sqlite3.Error as e:
            say("INFO", "library not read", [f[len(a.root):], str(e)])
    return out


def print_rows(label):
    for r in library_rows():
        g, c = r["grid"], r["cues"]
        print("ROW", label, json.dumps({"lib": r["lib"], "id": r["id"], "path": r["path"], "uri": r["uri"], "analyzed": r["analyzed"], "locked": r["locked"],
                                        "track": r["track"], "grid": g and {"set": g["set"], "own": g["own"][:2], "dj": g["dj"][:2]},
                                        "cues": c, "loops": r["loops"]}), flush=True)


def on_deck(n=1):
    """The hot cues, loops and cue point deck n shows."""
    return js("""(() => { const g = p => { const t = Planck.getProperty('/Engine/Deck%d/Track/' + p); return t && t.translator };
        const eight = [1, 2, 3, 4, 5, 6, 7, 8], at = p => Math.round(g(p).value * 1000) / 1000;
        return { hot: eight.filter(i => g('QuickCue' + i + 'Exists').state).map(i => [i, at('QuickCue' + i + 'Position'), g('QuickCue' + i + 'Name').string, String(g('QuickCue' + i + 'Color').color)]),
                 loops: eight.filter(i => g('LoopRegionFilled' + i).state).map(i => [i, at('LoopRegionInPosition' + i), at('LoopRegionOutPosition' + i), g('LoopRegionName' + i).string, String(g('LoopRegion' + i + 'Color').color)]),
                 cue: at('CuePosition') } })()""" % n)


def put(n, prop, field, value):
    js("(Planck.getProperty('/Engine/Deck%d/Track/%s').translator.%s = %s, 1)" % (n, prop, field, json.dumps(value)))


def press(n, prop):
    put(n, prop, "state", True)
    time.sleep(0.15)
    put(n, prop, "state", False)
    time.sleep(0.5)


def seek(n, part):
    put(n, "SetSongPosition", "value", part)
    time.sleep(0.8)


def prepare_deck(n=1, hot=PREP_HOT, loops=PREP_LOOPS, cue=PREP_CUE, nudge=5):
    """As the DJ prepares a song on a paused deck: hot cues with names and colours, saved loops (LOOP IN, LOOP OUT, an empty loop pad),
    the cue point (CUE), and the grid moved."""
    for i, pos, name, color in hot:
        put(n, "QuickCue%dSetPosition" % i, "value", pos)
        time.sleep(0.2)
        put(n, "QuickCue%dName" % i, "string", name)
        put(n, "QuickCue%dColor" % i, "color", color)
    for i, start, end, name, color in loops:
        seek(n, start)
        press(n, "LoopIn")
        seek(n, end)
        press(n, "LoopOut")
        press(n, "LoopRegionActivate%d" % i)
        put(n, "LoopRegionName%d" % i, "string", name)
        put(n, "LoopRegion%dColor" % i, "color", color)
        time.sleep(0.3)
    if cue is not None:
        seek(n, cue)
        press(n, "CueAction")
    for _ in range(nudge):
        press(n, "OffsetPhaseForward")


PLAIN_URI = "streaming://TIDAL/Track/77640617"


def prepared_song(service="tidal", title="Mock Set", name="Plain Track"):
    """A streamed song on deck 1, analysed, then prepared by the DJ: (what the deck shows, the row's song id), or (None, None)."""
    if service != "tidal":
        open_service(service)
        if not check(open_list(title, name), "cues: %s's list opens" % service):
            return None, None
    v = load(name, lambda v: v["loaded"] and v["song"] == name and str(v["uri"]).startswith("streaming:"))
    if not check(bool(v and v["loaded"] and v["song"] == name and str(v["uri"]).startswith("streaming:")), "cues: %s streams from %s" % (name, service), v):
        return None, None
    uri = v["uri"]
    until(lambda: streamed_row(uri), bool, 45)
    time.sleep(3)
    fresh = on_deck()
    prepare_deck()
    time.sleep(3)
    set_ = on_deck()
    check([h[:2] for h in set_["hot"]] == [h[:2] for h in PREP_HOT] and len(set_["loops"]) == len(PREP_LOOPS) and set_["cue"] != fresh["cue"],
          "cues: the streamed song is prepared", [fresh, set_])
    print_rows("prepared")
    return set_, uri


def stemmed_again(name, wait=8):
    v = load(name, lambda v: v["loaded"] and v["stemmed"])
    time.sleep(wait)
    check(bool(v and v["loaded"] and v["stemmed"]), "cues: loaded again, the deck has its Stems", v)
    return v


def first_load_with_all(when, set_):
    got = on_deck()
    check(got["hot"] == set_["hot"], "%s: the eight hot cues are there, with names and colours" % when, got["hot"])
    check(got["loops"] == set_["loops"], "%s: the saved loops are there" % when, got["loops"])
    check(got["cue"] == set_["cue"], "%s: the cue point is where the DJ put it" % when, [got["cue"], set_["cue"]])


def turn_off():
    """Turn Off: Engine writes what it holds and ends; then the rows are read, and it starts again."""
    try:
        js("(Planck.quit(QuitReasons.Poweroff, true), 1)")
    except Exception:
        pass  # it can end before it answers
    gone = until(lambda: http("/agent/state")["up"], lambda up: not up, 60, 1)
    time.sleep(3)
    check(not gone, "cues: Turn Off ends Engine")


def case_cues():
    """#470: the streamed song is prepared, gets its Stems, and is loaded from the same playlist again: all of it is there, at the first load,
    after a restart and after Turn Off. What the DJ then changes on the copy stays, also when everything is deleted there."""
    set_, uri = prepared_song()
    if not set_:
        return
    shot("%s-cues-streamed" % a.board)
    back_to_list()
    rendered("Plain Track", stems("Plain Track"))
    print_rows("after-stems")
    stemmed_again("Plain Track", 6)
    shot("%s-cues-stemmed" % a.board)
    print_rows("loaded-again")
    first_load_with_all("cues", set_)
    first = streamed_row(uri)
    # Engine analyses and saves on its own time: the row and the deck again once it has had it.
    time.sleep(25)
    same_work("cues: a while later", set_, first)
    restart_engine()
    open_service("tidal")
    if not check(open_list("Mock Set", "Plain Track"), "cues: after a restart of Engine the playlist opens"):
        return
    stemmed_again("Plain Track")
    same_work("cues: after a restart", set_, first)
    # The DJ changes the copy: it keeps its own from then on, whatever the streamed row holds.
    put(1, "QuickCue1SetPosition", "value", 55555)
    time.sleep(3)
    changed = on_deck()
    check(changed["hot"][0][1] == 55555, "cues: a hot cue is moved on the copy", changed["hot"][0])
    back_to_list()
    stemmed_again("Plain Track")
    check(on_deck() == changed, "cues: loaded from the streamed row again, the copy keeps what was changed on it", on_deck())
    for i in range(1, 9):
        press(1, "DeleteQuickCue%d" % i)
    for i, *_ in PREP_LOOPS:
        press(1, "LoopRegionDelete%d" % i)
    time.sleep(3)
    emptied = on_deck()
    check(not emptied["hot"] and not emptied["loops"], "cues: every hot cue and loop is deleted on the copy", emptied)
    back_to_list()
    stemmed_again("Plain Track")
    check(on_deck()["hot"] == [] and on_deck()["loops"] == [], "cues: deleted on the copy, they do not come back", on_deck())
    turn_off()
    row = copy_row()
    check(bool(row and row["cues"] and not row["cues"]["hot"] and not row["loops"] and row["grid"] and row["grid"]["dj"] == first["grid"]["dj"]),
          "cues: after Turn Off the copy's row is as the DJ left it", row and [row["cues"], row["loops"], row["grid"] and row["grid"]["dj"][:2]])
    print_rows("turned-off")
    open(a.out + "/restart", "w").close()
    until(lambda: http("/agent/state")["up"], bool, 120, 1)


def case_cuesoff():
    """#470: Turn Off right after the first load with Stems: the row in the library holds everything."""
    set_, uri = prepared_song()
    if not set_:
        return
    back_to_list()
    rendered("Plain Track", stems("Plain Track"))
    stemmed_again("Plain Track")
    first_load_with_all("cues", set_)
    first = streamed_row(uri)
    turn_off()
    row = copy_row()
    places = lambda r: ([h[:4] for h in r["cues"]["hot"]], r["cues"]["cue"], [x[:4] for x in r["loops"]], r["grid"]["dj"], r["grid"]["own"])
    check(bool(row and first and places(row) == places(first)), "cues: after Turn Off the copy's row holds it all, and the grid as the DJ moved it",
          row and [row["cues"], row["loops"], row["grid"]["dj"][:2]])
    print_rows("turned-off")
    open(a.out + "/restart", "w").close()
    until(lambda: http("/agent/state")["up"], bool, 120, 1)


def case_cueslist():
    """#470: the same, taken from the service's Stems list instead of the playlist. (With the DJ's own TIDAL sign-in the lists under TIDAL are
    TIDAL's: EngineX's Stems lists stand under its own services, so this is Deezer's.)"""
    set_, uri = prepared_song("deezer", "Mock Chart", "Charted Track")
    if not set_:
        return
    back_to_list()
    rendered("Charted Track", stems("Charted Track"))
    open_service("tidal")
    open_service("deezer")
    if not check(open_list("Stems", "Charted Track"), "cues: Deezer's Stems list opens"):
        return
    stemmed_again("Charted Track")
    shot("%s-cues-stemslist" % a.board)
    first_load_with_all("cues, from the Stems list", set_)
    print_rows("from-stems-list")


def case_cuesshift():
    """#470: the file the Stems are made of starts 1105 samples later in the song than what Engine streams (another encoder's lead-in, a cut):
    only comparing the sound can tell. That is made slow on purpose once (the screen counts as browsed, which the comparison waits for): the
    deck has its answer at once and the first load has the Stems and no cues; at the next one every cue, loop and grid marker of the copy
    stands exactly 1105 samples earlier."""
    set_, uri = prepared_song()
    if not set_:
        return
    cut, shifted = 1105, a.out + "/shifted.flac"
    subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", a.out + "/../plain.flac", "-af", "atrim=start_sample=%d,asetpts=PTS-STARTPTS" % cut,
                    "-c:a", "flac", shifted], check=True)
    back_to_list()
    http("/agent/media?file=" + urllib.parse.quote(shifted))
    rendered("Plain Track", stems("Plain Track"))
    http("/agent/media?file=")
    first = streamed_row(uri)
    stop = threading.Event()

    def browsing():
        while not stop.is_set():
            urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8080/v1/enginex/ui-busy?kind=browse", method="POST"), timeout=10).close()
            stop.wait(0.5)

    screen = threading.Thread(target=browsing, daemon=True)
    screen.start()
    began = time.time()
    urllib.request.urlopen("http://127.0.0.1:8080/v1/enginex/stems/local?uri=" + urllib.parse.quote(uri, safe=""), timeout=60).close()
    took = time.time() - began
    check(took < 3, "cues, a slow comparison: the answer does not wait for it", "%.2f s" % took)
    stemmed_again("Plain Track")
    check(on_deck()["hot"] == [] and on_deck()["loops"] == [], "cues, a slow comparison: the first load has the Stems and no cues yet", on_deck())
    stop.set()
    screen.join()
    time.sleep(25)  # the comparison runs now, behind the decks
    back_to_list()
    stemmed_again("Plain Track")
    say("INFO", "cues: the streamed row's edit time before the first load and after the second", [first["edit"], (streamed_row(uri) or {}).get("edit")])
    got = on_deck()
    moved = {"hot": [[i, p - cut, n, c] for i, p, n, c in set_["hot"]], "loops": [[i, x - cut, y - cut, n, c] for i, x, y, n, c in set_["loops"]],
             "cue": set_["cue"] - cut}
    near = lambda x, y: len(x) == len(y) and all(u[0] == v[0] and u[-2:] == v[-2:] and all(abs(p - q) < 0.01 for p, q in zip(u[1:-2], v[1:-2])) for u, v in zip(x, y))
    check(near(got["hot"], moved["hot"]) if got["hot"] else False, "cues, a shifted copy: the hot cues stand %d samples earlier, on the same sound" % cut, got["hot"])
    check(near(got["loops"], moved["loops"]) if got["loops"] else False, "cues, a shifted copy: so do the saved loops", got["loops"])
    check(abs(got["cue"] - moved["cue"]) < 0.01, "cues, a shifted copy: and the cue point", [got["cue"], moved["cue"]])
    row = copy_row()
    want = [[p - cut, b, n] for p, b, n in first["grid"]["dj"]]
    check(bool(row and row["grid"]) and len(row["grid"]["dj"]) == len(want) and all(abs(x[0] - y[0]) < 0.01 and x[1:] == y[1:] for x, y in zip(row["grid"]["dj"], want)),
          "cues, a shifted copy: and the DJ's grid", [row and row["grid"]["dj"], want])
    say("INFO", "cues, a shifted copy: the lengths", [first["track"], row and row["track"]])
    print_rows("shifted")


def case_cuesfile():
    """#470 on a 64-bit unit: the bench's stand-in renderer does not start there ("Failed to mount stems processor image"), so a file of Stems
    is put where Engine would have written it. What is shown is the load of the copy and the hook that fills its row."""
    set_, uri = prepared_song()
    if not set_:
        return
    first = streamed_row(uri)
    back_to_list()
    if not check(tap_action("Plain Track", "Stems"), "cues: Stems is tapped"):
        return
    row = until(copy_row, bool, 90, 1)
    if not check(bool(row), "cues: the copy is imported for its Stems"):
        return
    lib = a.root + "/data/AppDataUser/AIR Music Technology/Engine/Engine Library"
    db = sqlite3.connect("file:%s?mode=ro" % urllib.parse.quote(lib + "/Database2/m.db"), uri=True, timeout=10)
    library = db.execute("SELECT lower(uuid) FROM Information").fetchone()[0]
    db.close()
    os.makedirs(lib + "/Stems", exist_ok=True)
    with open("%s/Stems/%d %s.stems" % (lib, row["id"], library), "wb") as f:
        f.write(os.urandom(4096))
    time.sleep(10)
    clear()
    back_to_list()
    v = load("Plain Track", lambda v: v["loaded"] and not str(v["uri"]).startswith("streaming:"))
    time.sleep(8)
    check(bool(v and v["loaded"] and not str(v["uri"]).startswith("streaming:")), "cues: the file with the Stems is on the deck", v)
    shot("%s-cues-file" % a.board)
    first_load_with_all("cues", set_)
    with open(a.out + "/engine.log", errors="replace") as f:
        said = [l.strip() for l in f if "stems cues for track" in l]
    check(any(l.endswith("filled") for l in said), "cues: the hook says it filled the row", said)
    time.sleep(25)
    same_work("cues: a while later", set_, first)
    print_rows("file")


def case_cuessame():
    """#470: what a place on the stream is on the copy. Engine analyses both itself (nothing is prepared, so nothing is carried) and must count
    the same samples and lay the same grid: TIDAL's smaller size is AAC, whose start the MP4's edit list sets, and the tagged copy keeps it."""
    name = "Small File Track"
    v = load(name, lambda v: v["loaded"] and v["song"] == name and str(v["uri"]).startswith("streaming:"))
    if not check(bool(v and v["loaded"] and v["song"] == name), "cues: %s streams from TIDAL" % name, v):
        return
    uri = v["uri"]
    until(lambda: streamed_row(uri), bool, 45)
    time.sleep(3)
    first = streamed_row(uri)
    back_to_list()
    rendered(name, stems(name))
    stemmed_again(name, 8)
    time.sleep(20)
    row = copy_row()
    check(bool(first and row and row["track"] and row["grid"]) and row["track"] == first["track"] and row["grid"]["own"] == first["grid"]["own"],
          "cues: Engine counts the same samples in the AAC stream and in its copy with Stems, and lays the same grid",
          [first and [first["track"], first["grid"]["own"]], row and [row["path"], row["track"], row["grid"] and row["grid"]["own"]]])


def case_cuesgw():
    """#470: a row of a service behind EngineX's gateway (Deezer's stand-in)."""
    set_, uri = prepared_song("deezer", "Mock Chart", "Charted Track")
    if not set_:
        return
    back_to_list()
    rendered("Charted Track", stems("Charted Track"))
    stemmed_again("Charted Track")
    shot("%s-cues-deezer" % a.board)
    first_load_with_all("cues, a Deezer row", set_)
    print_rows("deezer")


def case_cuesold():
    """#470: the Stems were made before this version (TIDAL_REPO=<the older checkout> runs the older one first), then the deck is updated
    (TIDAL_NEW=<folder with this version's enginex-suite and libengine-ui-hook.so>): the first load brings the DJ's work over."""
    new = os.environ.get("TIDAL_NEW")
    if not check(bool(new), "cues: TIDAL_NEW names this version's programs"):
        return
    set_, uri = prepared_song()
    if not set_:
        return
    back_to_list()
    rendered("Plain Track", stems("Plain Track"))
    stemmed_again("Plain Track")
    check(on_deck()["hot"] == [], "cues: with the older version the copy has no hot cues", on_deck())
    time.sleep(20)  # Engine's own analysis of the copy
    for name in ("enginex-suite", "libengine-ui-hook.so"):
        os.remove("%s/mnt/ex/%s" % (a.root, name))
        shutil.copy2("%s/%s" % (new, name), "%s/mnt/ex/%s" % (a.root, name))
    open(a.out + "/restart-deck", "w").close()
    until(lambda: os.path.exists(a.out + "/restart-deck") or os.path.exists(a.out + "/restart"), lambda v: not v, 40)
    time.sleep(6)
    until(lambda: http("/agent/state")["up"], bool, 120, 1)
    clear()
    open_service("tidal")
    if not check(open_list("Mock Set", "Plain Track"), "cues: after the update the playlist opens"):
        return
    stemmed_again("Plain Track")
    shot("%s-cues-updated" % a.board)
    first_load_with_all("cues, Stems of before the update", set_)
    print_rows("updated")


def streamed_row(uri=PLAIN_URI):
    return next((r for r in library_rows() if r["uri"] == uri and r["grid"]), None)


def copy_row():
    return next((r for r in library_rows() if "/Stream/" in str(r["path"])), None)


def same_work(when, set_, first):
    """Deck 1 and the copy's row hold what was prepared: every hot cue and loop, the cue point, and the grid as the DJ moved it."""
    got, row = on_deck(), copy_row()
    check(got == set_, "%s: the deck shows all that was prepared" % when, [got, set_])
    places = lambda r: ([h[:2] for h in r["cues"]["hot"]], r["cues"]["cue"], [x[:3] for x in r["loops"]], r["grid"]["dj"], r["grid"]["own"])
    check(bool(row and row["cues"] and row["grid"] and first) and places(row) == places(first),
          "%s: the copy's row holds it too, and the grid as the DJ moved it" % when, row and [row["cues"], row["loops"], row["grid"] and row["grid"]["dj"][:2]])


def library():
    return a.root + "/data/AppDataUser/AIR Music Technology/Engine/Engine Library"


def stems_files():
    return sorted(os.path.basename(f) for f in glob.glob(glob.escape(library()) + "/Stems/*.stems"))


def stems_lists():
    """What stream-sync has in the services' Stems lists: (scope, title)."""
    try:
        with open(a.root + "/data/enginex/state/streaming-stems.json") as f:
            return sorted((scope, e["track"].get("title", "")) for scope, entries in json.load(f).items() for e in entries)
    except FileNotFoundError:
        return []


def library_state():
    db = sqlite3.connect(library() + "/Database2/m.db", timeout=10)
    try:
        return {"integrity": db.execute("PRAGMA integrity_check").fetchone()[0],
                "rows": db.execute("SELECT count(*) FROM Track WHERE path NOT LIKE 'streaming://%'").fetchone()[0]}
    finally:
        db.close()


def held_screen():
    return js("(() => { const i = find(o => o.objectName === 'Browser_TrackList_TrackInfo')[0]; if (!i) return null;"
              " const b = find(o => o.objectName === 'TrackInfo_DeleteStems' && o.visible, i)[0];"
              " return {song: String(i.trackData.song || ''), button: b && shown(b) ? box(b) : null, screen: [scene.width, scene.height]} })()")


def hold(name):
    """A finger rests on the row until its screen is there."""
    for _ in range(3):
        js("(() => { const r = row(%s), b = box(r); press(scene, b.x + 0.3 * b.w, b.y + b.h / 2); return 1 })()" % quote(name))
        time.sleep(1.3)
        js("release()")
        v = until(held_screen, bool, 4)
        if v:
            time.sleep(1.5)  # the answer whether this song has Stems
            return held_screen()
        clear()
    return None


def close_screen():
    js("(Planck.getProperty('/GUI/CloseDialogs').translator.state = true, 1)")
    until(held_screen, lambda v: not v, 8)


def tap_delete():
    return js("(() => { const b = find(o => o.objectName === 'TrackInfo_DeleteStems' && o.visible)[0]; return b ? tap(b) : 'no button' })()") == "tapped"


def answer(text):
    """Taps the question's own button (the held screen has the same words on its button)."""
    return until(lambda: js("(() => { const inside = o => { for (let p = o; p; p = p.parent) if (p.objectName === 'TrackInfo_DeleteStems') return true; return false };"
                            " const hit = find(o => o.text === %s && 'font' in o && shown(o) && !inside(o))[0]; return hit ? tap(hit) : '' })()" % quote(text)),
                 lambda v: v == "tapped", 15) == "tapped"


def said(text, seconds=15):
    return any(s.startswith(text) for s in until(on_screen, lambda t: any(s.startswith(text) for s in t), seconds))


def refused(name, how):
    before = stems_files()
    v = hold(name)
    if not check(bool(v and v["button"]), "delete: %s: the button is there while %s" % (name, how), v):
        return
    tap_delete()
    check(said("This track is loaded on a deck"), "delete: %s: refused while %s" % (name, how), on_screen()[-6:])
    shot("%s-refused" % a.board)
    check(stems_files() == before, "delete: %s: and its Stems stay" % name, [before, stems_files()])
    clear()
    close_screen()


def another_song_on_the_deck(service, list_title, name):
    """Takes `name` off the deck: TIDAL's second song, the one with a file for certain, and back to the service's list."""
    open_service("tidal")
    open_list("Mock Set", "Second Plain Track")
    load("Second Plain Track", lambda v: v["loaded"] and v["song"] == "Second Plain Track")
    back_to_list()
    open_service(service)
    open_list(list_title, name)


def delete_on_screen(service, list_title, name, other):
    """One song of a service: held, asked, refused while on a deck, deleted, everything that follows, and made again."""
    open_service(service)
    if not check(open_list(list_title, name), "delete: %s's list opens" % service):
        return
    # On the deck as the service streams it, then its Stems are made: the deck keeps the stream.
    v = load(name, lambda v: v["loaded"] and str(v["uri"]).startswith("streaming:") and v["song"] == name)
    check(bool(v and str(v["uri"]).startswith("streaming:")), "delete: %s streams on the deck" % name, v)
    back_to_list()
    rendered(name, stems(name))
    check(until(lambda: marked(name), bool, 60), "delete: %s: the row has the Stems icon" % name)
    v = hold(other)
    check(bool(v) and not v["button"], "delete: %s, without Stems, has no button" % other, v)
    close_screen()
    refused(name, "the deck streams the song")
    stemmed_after_load(name, 0, name)
    back_to_list()
    refused(name, "the deck holds the copy with the Stems")
    another_song_on_the_deck(service, list_title, name)
    files, lists, lib = stems_files(), stems_lists(), library_state()
    v = hold(name)
    ok = bool(v and v["button"])
    if ok:
        b, (w, h) = v["button"], v["screen"]
        ok = b["x"] >= 0 and b["y"] >= 0 and b["x"] + b["w"] <= w and b["y"] + b["h"] <= h and b["w"] >= 100 and b["h"] >= 40
    shot("%s-held-%s" % (a.board, service))
    if not check(ok, "delete: %s: Delete Stems stands on the held song's screen" % name, v):
        close_screen()
        return
    tap_delete()
    check(said("Delete the Stems of this track?"), "delete: %s: it asks first" % name, on_screen()[-6:])
    shot("%s-question-%s" % (a.board, service))
    answer("Cancel")
    time.sleep(2)
    check(stems_files() == files, "delete: %s: Cancel keeps them" % name, [files, stems_files()])
    if not held_screen():
        hold(name)
    tap_delete()
    check(answer("Delete Stems"), "delete: %s: and the answer is yes" % name)
    gone = until(stems_files, lambda f: len(f) == len(files) - 1, 40)
    check(len(gone) == len(files) - 1, "delete: %s: its Stems file is gone, and only that one" % name, [files, gone])
    now = until(stems_lists, lambda v: len(v) == len(lists) - 1, 30)
    check(len(now) == len(lists) - 1 and not any(t == name for _, t in now), "delete: %s: and it left the service's Stems list" % name, [lists, now])
    after = library_state()
    check(after == lib and after["integrity"] == "ok", "delete: %s: the library is whole, its rows are as before" % name, [lib, after])
    v = until(held_screen, lambda v: not v or not v["button"], 15)
    check(not v or not v["button"], "delete: %s: the button is gone from the open screen" % name, v)
    shot("%s-deleted-%s" % (a.board, service))
    clear()
    close_screen()
    check(until(lambda: marked(name), lambda v: not v, 30) is False, "delete: %s: the icon is gone from the list" % name)
    shot("%s-list-after-%s" % (a.board, service))
    v = load(name, lambda v: v["loaded"] and v["song"] == name)
    time.sleep(3)  # where a swap would come
    v = deck()
    check(v["loaded"] and str(v["uri"]).startswith("streaming:") and not v["stemmed"], "delete: %s plays from the service again, without Stems" % name, v)
    back_to_list()
    check(stems_files() == gone, "delete: %s: nothing made the Stems again by itself" % name, [gone, stems_files()])
    another_song_on_the_deck(service, list_title, name)
    rendered(name + " (made again)", stems(name))
    check(until(lambda: marked(name), bool, 60), "delete: %s: made again, the icon is back" % name)
    stemmed_after_load(name, 0, name)
    back_to_list()
    another_song_on_the_deck(service, list_title, name)
    if service != "tidal":  # TIDAL with the DJ's own login shows the account's playlists only: no Stems list of ours
        stems_list_swipe(service, list_title, name, other)


def stems_list_swipe(service, list_title, name, other):
    """The service's own Stems list: Delete Stems stands to the right of a stemmed row, and does what the held screen's button does."""
    open_service(service)
    if not check(open_list("Stems", name), "delete: %s's own Stems list opens" % service):
        return
    check(until(lambda: marked(name), bool, 60), "delete: %s: its row there has the icon" % name)
    path = js("root.scStreamingLists ? String(root.scStreamingLists.currentListPath).split('\\u0001') : null")
    files, lists = stems_files(), stems_lists()
    labels = swipe(name, 96)
    shot("%s-swipe-%s" % (a.board, service))
    if not check(bool(labels) and labels[-1] == "Delete Stems" and "Stems" not in labels, "delete: %s: swiped right, the row offers Delete Stems" % name, [labels, path]):
        js("close(%s)" % quote(name))
        return
    js("tap(find(o => o.text === 'Delete Stems' && 'font' in o && shown(o), row(%s))[0])" % quote(name))
    check(said("Delete the Stems of this track?"), "delete: %s: the swipe asks first" % name, on_screen()[-6:])
    check(answer("Delete Stems"), "delete: %s: and the answer is yes" % name)
    gone = until(stems_files, lambda f: len(f) == len(files) - 1, 40)
    now = until(stems_lists, lambda v: not any(t == name for _, t in v), 30)
    check(len(gone) == len(files) - 1 and not any(t == name for _, t in now), "delete: %s: the swipe's delete removes the Stems and the list's entry" % name,
          [files, gone, lists, now])
    clear()
    # The playlist the song stands in offers no such thing on a swipe.
    open_list(list_title, name)
    labels = swipe(name, 96)
    check("Delete Stems" not in labels, "delete: %s: in a playlist the swipe is as before" % name, labels)
    js("close(%s)" % quote(name))
    another_song_on_the_deck(service, list_title, name)
    rendered(name + " (made once more)", stems(name))
    check(until(lambda: marked(name), bool, 60), "delete: %s: made once more, the icon is back" % name)


def console(path, body=None):
    with open(a.root + "/data/enginex/state/access-token") as h:
        token = h.read().strip()
    req = urllib.request.Request("http://127.0.0.1:8080" + path, data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Authorization": "Bearer %s" % token, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=60) as r:
        return json.load(r)


def delete_from_console(name):
    """The Web Console's Delete Stems on the copy's row: the deck removes, and the song leaves its service's Stems list."""
    before, lists = stems_files(), stems_lists()
    try:
        rows = [f for f in console("/api/stems/files")["files"] if f.get("title") == name and f.get("token")]
        if not check(len(rows) == 1, "delete: the Web Console lists the Stems of %s" % name, rows):
            return
        console("/api/stems/requests", {"action": "delete", "items": [{"libraryUuid": rows[0]["libraryUuid"], "trackId": rows[0]["trackId"], "token": rows[0]["token"]}]})
    except Exception as e:
        check(False, "delete: the Web Console takes the request", repr(e))
        return
    gone = until(stems_files, lambda f: len(f) == len(before) - 1, 60)
    now = until(stems_lists, lambda v: not any(t == name for _, t in v), 30)
    check(len(gone) == len(before) - 1 and not any(t == name for _, t in now), "delete: Delete Stems of the Web Console takes %s off its service's list too" % name,
          [before, gone, lists, now])


def case_delete():
    """#545: Delete Stems for a held streamed song, of TIDAL's own login and of an EngineX service."""
    delete_on_screen("tidal", "Mock Set", "Plain Track", "Second Plain Track")
    delete_on_screen("deezer", "Mock Chart", "Charted Track", "Deezer Song")
    delete_from_console("Charted Track")


def held_button(name, where):
    v = hold(name)
    ok = bool(v and v["button"])
    shot("%s-held-%s" % (a.board, where.split()[0].lower()))
    check(ok, "lists: %s: Delete Stems on the held song" % where, v)
    close_screen()
    return ok


def case_deletelists():
    """#545: the button in the other lists a streamed song stands in: a search and the Prepare list, and a delete from there. History is
    not here: the sandbox records no session."""
    open_service("tidal")
    if not check(open_list("Mock Set", "Plain Track"), "lists: TIDAL's playlist opens"):
        return
    if not marked("Plain Track"):
        rendered("Plain Track", stems("Plain Track"))
    check(until(lambda: marked("Plain Track"), bool, 60), "lists: Plain Track has its Stems")
    check(tap_action("Plain Track", "Prepare"), "lists: Plain Track goes to the Prepare list")
    time.sleep(2)
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingSearch, 1)")
    time.sleep(2)
    # Typed into the search field, as the on-screen keyboard does: setting the property alone searches nothing.
    how = js("(() => { const f = find(o => 'placeholderText' in o && 'text' in o && shown(o))[0]; if (!f) return 'no field'; f.forceActiveFocus(); f.text = 'Track'; return 'typed' })()")
    if until(lambda: js("!!row('Plain Track')"), bool, 20):
        check(until(lambda: marked("Plain Track"), bool, 30), "lists: a search result of it has the icon")
        held_button("Plain Track", "search result")
    else:
        say("INFO", "lists: no search results in this run", [how, js("rows()")["collection"]])
    open_service("tidal")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNamePreparelist, 1)")
    if not check(until(lambda: js("!!row('Plain Track')"), bool, 20), "lists: the Prepare list has it", js("rows()")):
        return
    check(until(lambda: marked("Plain Track"), bool, 30), "lists: with the icon")
    if not held_button("Plain Track", "Prepare list"):
        return
    files, lists = stems_files(), stems_lists()
    hold("Plain Track")
    tap_delete()
    check(answer("Delete Stems"), "lists: Prepare list: asked and answered")
    gone = until(stems_files, lambda f: len(f) == len(files) - 1, 40)
    now = until(stems_lists, lambda v: not any(t == "Plain Track" for _, t in v), 30)
    check(len(gone) == len(files) - 1 and not any(t == "Plain Track" for _, t in now), "lists: Prepare list: the Stems are gone", [files, gone, lists, now])
    clear()
    close_screen()
    check(until(lambda: marked("Plain Track"), lambda v: not v, 30) is False, "lists: Prepare list: and the icon")
    shot("%s-prepare-after" % a.board)


def plant_stems(before):
    """A 64-bit sandbox renders no Stems (the unit's signed processor is in no image): once Engine has the copy as a track, a file is put where
    its Stems would be. What is shown with it is the screen, the question, Engine's removal and what is left; not a render."""
    def copy_row():
        db = sqlite3.connect(library() + "/Database2/m.db", timeout=10)
        try:
            uuid = db.execute("SELECT uuid FROM Information").fetchone()[0]
            ids = [r[0] for r in db.execute("SELECT id FROM Track WHERE path LIKE '%Stream/Stems/%' ORDER BY id")]
            return uuid, [i for i in ids if i not in before]
        finally:
            db.close()
    uuid, ids = until(copy_row, lambda v: v[1], 90)
    if not ids:
        return ""
    time.sleep(15)  # the render that cannot run has given up
    name = "%d %s.stems" % (ids[-1], uuid)
    os.makedirs(library() + "/Stems", exist_ok=True)
    with open(library() + "/Stems/" + name, "wb") as f:
        f.write(bytes(1 << 20))
    return name


def copy_rows():
    db = sqlite3.connect(library() + "/Database2/m.db", timeout=10)
    try:
        return [r[0] for r in db.execute("SELECT id FROM Track WHERE path LIKE '%Stream/Stems/%'")]
    finally:
        db.close()


def deleteplanted_one(service, list_title, name, other):
    open_service(service)
    if not check(open_list(list_title, name), "delete: %s's list opens" % service):
        return
    v = load(name, lambda v: v["loaded"] and str(v["uri"]).startswith("streaming:") and v["song"] == name)
    check(bool(v and str(v["uri"]).startswith("streaming:")), "delete: %s streams on the deck" % name, v)
    back_to_list()
    before = copy_rows()
    if not check(tap_action(name, "Stems"), "delete: %s: Stems tapped" % name):
        return
    planted = plant_stems(before)
    clear()
    if not check(planted, "delete: %s: Engine has the copy as a track (its Stems file is planted)" % name):
        return
    check(until(lambda: marked(name), bool, 60), "delete: %s: the row has the Stems icon" % name)
    v = hold(other)
    check(bool(v) and not v["button"], "delete: %s, without Stems, has no button" % other, v)
    close_screen()
    refused(name, "the deck streams the song")
    another_song_on_the_deck(service, list_title, name)
    files, lists, lib = stems_files(), stems_lists(), library_state()
    v = hold(name)
    ok = bool(v and v["button"])
    if ok:
        b, (w, h) = v["button"], v["screen"]
        ok = b["x"] >= 0 and b["y"] >= 0 and b["x"] + b["w"] <= w and b["y"] + b["h"] <= h and b["w"] >= 100 and b["h"] >= 40
    shot("%s-held-%s" % (a.board, service))
    if not check(ok, "delete: %s: Delete Stems stands on the held song's screen" % name, v):
        close_screen()
        return
    tap_delete()
    check(said("Delete the Stems of this track?"), "delete: %s: it asks first" % name, on_screen()[-6:])
    shot("%s-question-%s" % (a.board, service))
    answer("Cancel")
    time.sleep(2)
    check(stems_files() == files, "delete: %s: Cancel keeps them" % name, [files, stems_files()])
    if not held_screen():
        hold(name)
    tap_delete()
    check(answer("Delete Stems"), "delete: %s: and the answer is yes" % name)
    gone = until(stems_files, lambda f: planted not in f, 60)
    check(planted not in gone and len(gone) == len(files) - 1, "delete: %s: Engine removed its Stems file, and only that one" % name, [files, gone])
    now = until(stems_lists, lambda v: len(v) == len(lists) - 1, 30)
    check(len(now) == len(lists) - 1 and not any(t == name for _, t in now), "delete: %s: and it left the service's Stems list" % name, [lists, now])
    after = library_state()
    check(after == lib and after["integrity"] == "ok", "delete: %s: the library is whole, its rows are as before" % name, [lib, after])
    v = until(held_screen, lambda v: not v or not v["button"], 15)
    check(not v or not v["button"], "delete: %s: the button is gone from the open screen" % name, v)
    clear()
    close_screen()
    check(until(lambda: marked(name), lambda v: not v, 30) is False, "delete: %s: the icon is gone from the list" % name)
    shot("%s-list-after-%s" % (a.board, service))
    load(name, lambda v: v["loaded"] and v["song"] == name)
    time.sleep(3)
    v = deck()
    check(v["loaded"] and str(v["uri"]).startswith("streaming:") and not v["stemmed"], "delete: %s plays from the service again, without Stems" % name, v)
    back_to_list()
    another_song_on_the_deck(service, list_title, name)


def case_deleteplanted():
    """#545 on the 64-bit boards, where no sandbox can render Stems."""
    deleteplanted_one("tidal", "Mock Set", "Plain Track", "Second Plain Track")
    deleteplanted_one("deezer", "Mock Chart", "Charted Track", "Deezer Song")


def statements_waiting():
    """What waits for the hook: a name starting "u-" is a streamed row's."""
    return sorted(os.path.basename(p) for p in glob.glob(a.root + "/data/enginex/state/stems-carry/*") if os.path.basename(p) != "any")


def sync_said(text):
    with open(a.out + "/stream-sync.log", errors="replace") as f:
        return [l.strip() for l in f if text in l]


def restart_deck():
    """stream-sync and Engine start again, as after the unit is switched on."""
    open(a.out + "/restart-deck", "w").close()
    until(lambda: os.path.exists(a.out + "/restart-deck") or os.path.exists(a.out + "/restart"), lambda v: not v, 60)
    time.sleep(6)
    until(lambda: http("/agent/state")["up"], bool, 120, 1)
    clear()


def playlist(name="Plain Track"):
    open_service("tidal")
    open_list("Mock Set", name)


def on_layer(n, name, stemmed, uri=""):
    """Loads a row to deck n and waits for it: with its Stems (stemmed) or as the stream."""
    want = lambda v: bool(v and v["loaded"] and v["song"] == name and v["stemmed"] == stemmed)
    sent = load_to(n, name, "touch")
    v = until(lambda: js("deck(%d)" % n), want, 40)
    check(sent and want(v), "cuesback: deck %d has %s %s" % (n, name, "with its Stems" if stemmed else "as TIDAL streams it"), v)
    time.sleep(5)


def delete_stems(name="Plain Track"):
    """Delete Stems on the held song's screen, as the DJ does, with other songs on the decks."""
    for n in (2, 1):
        playlist("Second Plain Track")
        if js("deck(%d)" % n)["loaded"]:
            load_to(n, "Second Plain Track", "touch")
            until(lambda: js("deck(%d)" % n)["song"], lambda s: s == "Second Plain Track", 30)
        back_to_list()
    playlist(name)
    files = stems_files()
    v = hold(name)
    ok = bool(v and v["button"]) and tap_delete() and answer("Delete Stems")
    gone = until(stems_files, lambda f: len(f) == len(files) - 1, 40)
    check(ok and len(gone) == len(files) - 1, "cuesback: Delete Stems takes the song's Stems", [files, gone, v])
    clear()
    close_screen()
    time.sleep(5)  # the deck reports it, and the way back is looked at


def moved_cue(n, slot, pos, where):
    put(n, "QuickCue%dSetPosition" % slot, "value", pos)
    time.sleep(3)
    got = on_deck(n)
    check(any(h[0] == slot and h[1] == pos for h in got["hot"]), "cuesback: hot cue %d is moved on %s" % (slot, where), got["hot"])
    return got


def case_cuesback():
    """#470, after the first carry: the work follows the song from the row it leaves. Cues on the stream, Stems, two cues changed on the
    copy, Delete Stems: the stream has the changed ones at its next load. One changed there, Stems made again: the copy has it too. Again on
    the copy, Delete Stems, Turn Off and a new start: the stream has it. Changed on both between two carries (the stream on deck 1 from
    before the Stems, the copy on deck 2): neither is overwritten."""
    set_, uri = prepared_song()
    if not set_:
        return
    grid = lambda r: r and r["grid"] and r["grid"]["dj"]
    mine = grid(streamed_row(uri))
    back_to_list()
    rendered("Plain Track", stems("Plain Track"))
    stemmed_again("Plain Track", 12)
    first_load_with_all("cuesback", set_)
    say("INFO", "cuesback: the DJ's grid on the stream, and on the copy once Engine has had it", [mine and mine[0], (grid(copy_row()) or [None])[0]])
    moved_cue(1, 1, 55555, "the copy")
    changed = moved_cue(1, 2, 222222, "the copy")
    print_rows("copy-changed")
    delete_stems()
    waiting = until(statements_waiting, bool, 30)
    check(len(waiting) == 1 and waiting[0].startswith("u-"), "cuesback: the copy's work waits for the streamed row", [waiting, sync_said("stems cues")[-3:]])
    playlist()
    on_layer(1, "Plain Track", False)
    got = on_deck()
    shot("%s-cuesback-stream" % a.board)
    print_rows("stream-again")
    check(got == changed, "cuesback: the streamed song has the cues changed on the copy, and the rest as they were", [got, changed])
    check(grid(streamed_row(uri)) == mine, "cuesback: and its corrected grid, whatever Engine made of the copy's", [mine, grid(streamed_row(uri))])
    check(not statements_waiting(), "cuesback: filled once, nothing waits", statements_waiting())

    on_stream = moved_cue(1, 3, 333333, "the streamed song")
    playlist("Second Plain Track")
    on_layer(1, "Second Plain Track", False)
    back_to_list()
    playlist()
    rendered("Plain Track (again)", stems("Plain Track"))
    on_layer(1, "Plain Track", True)
    got = on_deck()
    shot("%s-cuesback-stemmed" % a.board)
    check(got == on_stream, "cuesback: the Stems made again: the copy has the cue changed on the stream", [got, on_stream])

    on_copy = moved_cue(1, 6, 666666, "the copy")
    delete_stems()
    waiting = until(statements_waiting, bool, 30)
    check(len(waiting) == 1 and waiting[0].startswith("u-"), "cuesback: again the copy's work waits for the streamed row", [waiting, sync_said("stems cues")[-3:]])
    turn_off()
    check(statements_waiting() == waiting, "cuesback: it still waits after Turn Off", statements_waiting())
    restart_deck()
    playlist()
    on_layer(1, "Plain Track", False)
    check(on_deck() == on_copy, "cuesback: after a new start the streamed song has the cue changed on the copy", [on_deck(), on_copy])
    check(not statements_waiting(), "cuesback: and nothing waits", statements_waiting())
    check(grid(streamed_row(uri)) == mine, "cuesback: after the second way back the corrected grid is still there", [mine, grid(streamed_row(uri))])
    with open(a.out + "/engine.log", errors="replace") as f:
        said = [l.strip() for l in f if "stems cues for track" in l]
    check(any(l.endswith("filled") for l in said), "cuesback: the hook of the new start filled the row", said)

    # Both sides change between two carries. A stream stands on a deck while its song has Stems only if it was loaded before they were made.
    back_to_list()
    playlist()
    rendered("Plain Track (a third time)", stems("Plain Track"))
    playlist()
    on_layer(2, "Plain Track", True)
    v = js("deck(1)")
    check(str(v["uri"]).startswith("streaming:") and v["song"] == "Plain Track", "cuesback: deck 1 still holds the stream", v)
    check(on_deck(2) == on_copy, "cuesback: deck 2 has the copy as it was", [on_deck(2), on_copy])
    copy_mine = moved_cue(2, 4, 444444, "the copy on deck 2")
    stream_mine = moved_cue(1, 5, 555555, "the stream on deck 1")
    said = len(sync_said("both the streamed song and its copy"))
    back_to_list()
    delete_stems()
    check(not statements_waiting(), "cuesback, both changed: nothing goes back to the stream", statements_waiting())
    check(len(sync_said("both the streamed song and its copy")) > said, "cuesback, both changed: and a line says so", sync_said("stems cues")[-3:])
    playlist()
    on_layer(1, "Plain Track", False)
    check(on_deck() == stream_mine, "cuesback, both changed: the streamed song keeps its own", [on_deck(), stream_mine])
    back_to_list()
    playlist("Second Plain Track")
    on_layer(1, "Second Plain Track", False)
    back_to_list()
    playlist()
    rendered("Plain Track (a fourth time)", stems("Plain Track"))
    on_layer(1, "Plain Track", True)
    check(on_deck() == copy_mine, "cuesback, both changed: the copy keeps its own", [on_deck(), copy_mine])
    print_rows("both-changed")


CASES = {"cues": case_cues, "cuesback": case_cuesback, "cuessame": case_cuessame, "cuesfile": case_cuesfile, "cuesshift": case_cuesshift, "cuesoff": case_cuesoff, "cueslist": case_cueslist, "cuesgw": case_cuesgw,
         "cuesold": case_cuesold, "gain": case_gain, "rows": case_rows, "plain": case_plain, "version": case_version, "encrypted": case_encrypted,
         "small": case_small, "marks": case_marks, "loads": case_loads, "elsewhere": case_elsewhere, "player": case_player, "twins": case_twins,
         "soak": case_soak, "delete": case_delete, "deletelists": case_deletelists, "deleteplanted": case_deleteplanted}
for name in a.cases:
    if name not in CASES:
        sys.exit("unknown case " + name)

if not until(lambda: http("/agent/state")["up"], bool, 120, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    clear()
    v = open_service("tidal")
    check(v["scope"] == "tidal" and v["loggedIn"] and not v["synthetic"], "Engine is signed in to TIDAL through the gateway", v)
    if check(open_list("Mock Set", "Plain Track"), "TIDAL's playlist opens"):
        for r in js("rows()")["rows"]:
            say("INFO", "row", [r["song"], r["artist"], r["length"], r["uri"]])
        for name in a.cases or [n for n in CASES if n not in ("twins", "soak", "gain") and not n.startswith(("cues", "delete"))]:
            CASES[name]()
    stray = [r for r in asked() if r["auth"] == "other"]
    check(not stray, "every request to TIDAL carried the DJ's own login or none", stray[:3])
except Exception as e:  # a board that hangs or crashes is a FAIL with its reason, not a traceback in a log nobody reads
    say("FAIL", "the run stopped", repr(e))
    try:
        shot("%s-stopped" % a.board)
    except Exception:
        pass
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
