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
  twins      (only when named) two drives hold rows of two players under the same old numbers: this deck's own rows on CARD, the other
             player's on STICK. Own one first and other one first, on two decks: an own row plays its song, the other says where it is from
--js runs one expression in the probe and prints its value.
"""
import argparse
import glob
import json
import os
import sqlite3
import sys
import time
import urllib.request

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


CASES = {"gain": case_gain, "rows": case_rows, "plain": case_plain, "version": case_version, "encrypted": case_encrypted, "small": case_small, "marks": case_marks, "loads": case_loads, "elsewhere": case_elsewhere, "player": case_player, "twins": case_twins, "soak": case_soak}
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
        for name in a.cases or [n for n in CASES if n not in ("twins", "soak", "gain")]:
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
