#!/usr/bin/env python3
"""Sandbox only, never shipped: #570, what a DJ can open and load on a unit without internet, in the real Engine (tidal-stems-sandbox.sh with
no-internet-world.sh). Real taps through tidal-stems-probe.qml; every case prints one line per step with the seconds it took.

  python3 tools/az01-packer/no-internet-driver.py --stick <work-dir>/cdj-stick      once: the CDJ's rekordbox stick (made here, no Pioneer file)
  go build -o <work-dir>/cdj-peer ./tools/prolink-interop/cdj-peer                  once
  TIDAL_WORLD=$PWD/tools/az01-packer/no-internet-world.sh TIDAL_DRIVER=$PWD/tools/az01-packer/no-internet-driver.py OFFLINE_NET=cable \\
      TIDAL_SETTINGS='prolink_share=1' TIDAL_CASES='cdj' bash tools/az01-packer/tidal-stems-sandbox.sh <work-dir> JP13

cases: cdj       the CDJ's stick opens and a song of it is on the deck
       wav       the same with a song that is a WAV
       other     a song of the CDJ while TIDAL is the source chosen
       webdav    the same for a WebDAV server of the DJ's own network (OFFLINE_NET=wifi or online)
       omni      OmniSource: the lists and songs of a drive, inside Deezer
       library   the Offline Library
       kinds     every kind of file from that server is on the deck and plays
       service   Deezer, which does need the internet: Engine's own answer stays (with OFFLINE_NET=online it opens)
       kept      with OFFLINE_NET=online: a Deezer song that is on the unit already still loads once the internet is gone
       lost      the CDJ is open while the internet goes away and comes back
       sorted    #579: the CDJ's list follows every choice of the sort menu, and turns round
       menu      #579: every entry of the menu of a CDJ's playlist by touch, both ways, with the mark, the column beside the title,
                 a restart of Engine, and the unit's own stick sorted by Date Added in between (OFFLINE_STICK)
       search    #580: the search on the CDJ's library, typed on the keyboard: title, artist, album and genre in any order and without
                 accents, nothing found, the sort menu on what was found, and a load from it
       first     the first tap of a finger on the CDJ's row of the SOURCE page, on a unit that has not been online since it was switched on
                 (OFFLINE_LOGIN says what sign-in Engine finds, OFFLINE_STATE what ConnMan says)
       film      the same, then as in the reporter's film: Wi-Fi on, a tap, Wi-Fi off, a tap; then a drive and the CDJ again
       back      from there to a drive and to the CDJ again
       later     OFFLINE_CABLE=later OFFLINE_STATE=idle: the unit is on, then the CDJ's cable is plugged in
       account   OFFLINE_LOGIN=tidal: the CDJ without internet, then the DJ's own TIDAL with it, still signed in
       tapped    a finger on Deezer and on TIDAL, which do need the internet: Engine's own message comes
       double    two taps in a row on the CDJ, and on Deezer: one message
       omnitap   TIDAL_SETTINGS='omni_source=1' and the stick of `omni`: TIDAL refuses, Deezer shows the drives' lists
       nas       as `first` for the WebDAV server (OFFLINE_NET=wifi)
"""
import json
import os
import re
import sys
import time
import unicodedata

HERE = os.path.dirname(os.path.abspath(__file__))
if "--stick" in sys.argv:
    from pathlib import Path
    sys.path.insert(0, os.path.join(HERE, "../shadow-twin"))
    from rb_stick import Spec, write_stick
    # Every entry of the sort menu gives an order of its own (#579, ORDERS below).
    write_stick(Path(sys.argv[sys.argv.index("--stick") + 1]), [
        Spec("cdj-one", "mp3", 124.0, 43.0, title="Cable One", folder="Contents", album="Night Drive", added="2025-06-10", genre="house", comment="b-side opener", year=2001, artist="Dana", key="8A", rating=3),
        Spec("cdj-two", "wav", 128.0, 41.0, title="Cable Two", folder="Contents", album="Morning", added="2026-02-02", genre="Ambient", comment="Zulu", year=1999, artist="Am\u00efr", key="5A", rating=4),
        Spec("cdj-three", "aiff", 126.0, 40.0, title="Cable Three", folder="Contents", album="Night Drive", added="2024-01-05", genre="Techno", comment="Alpha take", year=2020, artist="Cleo", key="2A", rating=2),
        Spec("cdj-four", "mp3", 100.0, 42.0, title="Zebra", folder="Contents", album="Savanna", added="2024-03-01", genre="Disco", comment="mellow", year=1987, artist="Bert", key="11A", rating=1)])
    sys.exit(0)
NET = os.environ.get("OFFLINE_NET", "cable")
# The hands and eyes of tidal-stems-driver.py: everything above its first case.
source = open(os.path.join(HERE, "tidal-stems-driver.py"), encoding="utf-8").read()
exec(compile(source[:source.index("\ndef case_rows")], "tidal-stems-driver.py", "exec"))


def view():
    return js("({pack: pack(), signedIn: root.scLoggedIn, category: Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string,"
              " available: (() => { const m = Planck.librarianController.browserSourceControllerPtr().connectedSourceModel(); const o = [];"
              " for (let i = 0; i < m.rowCount(); i++) o.push(String(m.data(m.index(i, 0), root.scSourceNameRole))); return o })()})")


def press_load(name, deck_shows):
    """Loads a row by its button; the seconds count from the press to the deck having the song."""
    labels = swipe(name, -96)
    want = next((t for t in labels if t.startswith(("Deck", "Layer"))), None)
    t = time.time()
    if not want or js("tap(find(o => o.text === %s && 'font' in o && shown(o), row(%s))[0])" % (quote(want), quote(name))) != "tapped":
        return None, 0
    v = until(deck, lambda v: v["loaded"] and v["song"].startswith(deck_shows), 40, 0.1)
    return v, time.time() - t


def open_source(name, playlist, song, deck_shows):
    """Opens a source as its button does, one of its lists and one of its songs, and says how long each took."""
    t = time.time()
    v = until(lambda: js("({sources: root.scSources, signedIn: root.scLoggedIn})"), lambda v: any(re.match(name, s) for s in v["sources"]), 40)
    found = next((s for s in v["sources"] if re.match(name, s)), None)
    if not check(found, "%s is listed" % name, v):
        return None
    say("INFO", "%s: listed after %.1f s" % (found, time.time() - t), v)
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    t = time.time()
    js("root.scOpen(%s)" % quote(found))
    v = until(view, lambda v: v["category"] == "Streaming" and v["pack"]["provider"].upper() == "TIDAL" and v["pack"]["scope"] == found, 15)
    opened = v["category"] == "Streaming" and v["pack"]["provider"].upper() == "TIDAL"
    seen = until(on_screen, lambda s: any(re.search(playlist, x) for x in s), 25 if opened else 5)
    shot("%s-%s-%s-open" % (a.board, NET, found.split(":")[0]))
    say("INFO", "%s: on the screen" % found, seen[:40])
    title = next((x for x in seen if re.search(playlist, x)), None)
    if os.environ.get("OFFLINE_WATCH"):  # what Engine has of a streamed song while it loads
        os.system("(for i in $(seq 200); do ls -la '%s/data/inMusicTempFiles' '%s/tmp/inMusicTempFiles' 2>/dev/null; sleep 0.2; done) | sort | uniq > '%s/temp-files.txt' &" % (a.root, a.root, a.out))
    if not check(opened and title, "%s opens and shows its lists (%.1f s)" % (found, time.time() - t), {"view": v, "list": title}):
        return None
    t = time.time()
    if not check(open_list(title, song), "%s: the list opens" % found, title):
        shot("%s-%s-%s-list" % (a.board, NET, found.split(":")[0]))
        return None
    say("INFO", "%s: its songs after %.1f s" % (found, time.time() - t), [r["song"] for r in js("rows()")["rows"]])
    v, took = press_load(song, deck_shows)
    shot("%s-%s-%s-deck" % (a.board, NET, found.split(":")[0]))
    check(v and v["loaded"] and v["song"].startswith(deck_shows), "%s: %s is on the deck %.1f s after the press" % (found, song, took), v)
    return found


def carrier():
    """The provider our sources are shown in, as Engine has it now."""
    return js("({signedIn: (p => p ? !!p.loggedIn : null)(root.scTidalProvider()), chosen: root.scScope, waits: !!root.scSelectPending,"
              " page: !!PlanckGUI.views.sourceScreenView.visible, category: Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string,"
              " provider: String(Planck.librarianController.streamingInterfaceController.selectedProviderName || '')})")


def finger_on(name, wait=40, twice=False):
    """Opens the SOURCE page as its button does and taps a row there with a finger; twice: once more on the same place, whatever is there then."""
    js("(v => { if (!v.visible) v.onQuickSourceButtonClicked(); return 1 })(PlanckGUI.views.sourceScreenView)")
    row = "find(o => typeof o.text === 'string' && /%s/i.test(o.text) && 'font' in o && shown(o))[0]" % name
    seen = until(lambda: js("!!(%s)" % row), bool, wait)
    time.sleep(1)
    if not seen:
        return False
    if not twice:
        return js("tap(%s)" % row) == "tapped"
    at = js("(b => [b.x + b.w / 2, b.y + b.h / 2])(box(%s))" % row)
    return [js("at(%d, %d)" % tuple(at)) for _ in range(2)] == ["tapped"] * 2


def first_tap(name, playlist, what, seconds=12):
    """One tap; what it led to."""
    before = carrier()
    tapped = finger_on(name)
    t = time.time()
    v = until(on_screen, lambda s: any(re.search(playlist, x) for x in s), seconds)
    took = time.time() - t
    shot("%s-%s-%s" % (a.board, NET, re.sub(r"\W+", "-", what)))
    ok = check(tapped and any(re.search(playlist, x) for x in v), "%s: a tap opens it (%.1f s)" % (what, took), {"before": before, "after": carrier()})
    if not ok:
        say("INFO", "%s: on the screen" % what, v[:30])
    return ok


INTERNET = "127.0.0.1 no-internet.example ipv4.connman.inmusicbrands.com\n"  # the services' stand-in and the page Engine checks


def network(word):
    """ConnMan's word for the network, and with "online" the internet itself (the unit's /etc/hosts, which is this very file)."""
    with open(a.out + "/hosts", "r+") as f:
        text = f.read().replace(INTERNET, "") + (INTERNET if word == "online" else "")
        f.seek(0)
        f.write(text)
        f.truncate()
    with open(a.out + "/network", "w") as f:
        f.write(word)
    time.sleep(6)


CDJ = r"CDJ-3000.*(Tracks|Matrix)"


def first_song(what, playlist, song):
    title = next((x for x in on_screen() if re.search(playlist, x)), None)
    if check(title and open_list(title, song), "%s: its list opens" % what, title):
        v, took = press_load(song, song)
        check(v and v["loaded"] and v["song"].startswith(song), "%s: %s is on the deck %.1f s after the press" % (what, song, took), v)


def case_first():
    if first_tap("^rekordbox", CDJ, "the CDJ, never online"):
        first_song("the CDJ, never online", CDJ, "Cable One")


def case_film():
    """What the film of #570 shows, tap for tap."""
    word = open(a.out + "/network").read().strip()
    case_first()
    network("online")
    if first_tap("^rekordbox", CDJ, "the CDJ, Wi-Fi on", 25):
        first_song("the CDJ, Wi-Fi on", CDJ, "Cable Two")
    network(word)
    if first_tap("^rekordbox", CDJ, "the CDJ, Wi-Fi off again"):
        first_song("the CDJ, Wi-Fi off again", CDJ, "Cable Three")
    drive_and_back()


def case_later():
    """OFFLINE_CABLE=later OFFLINE_STATE=idle: the unit has been on for a while when the CDJ's cable is plugged in."""
    time.sleep(20)
    check("rekordbox" not in js("root.scSources"), "no CDJ before the cable is in")
    os.system("ip addr add 169.254.10.1/16 brd + dev eth0; ip link set eth0 up")
    network("ready")
    if first_tap("^rekordbox", CDJ, "the CDJ, plugged in later"):
        first_song("the CDJ, plugged in later", CDJ, "Cable One")


def drive_and_back():
    """From the CDJ to a drive and back again, still without internet."""
    check(finger_on("^STICK$"), "a tap on the drive")
    v = until(carrier, lambda v: v["category"] == "Planck" and not v["page"], 10)
    check(v["category"] == "Planck", "the browser is on the drive", v)
    if first_tap("^rekordbox", CDJ, "the CDJ, after the drive"):
        first_song("the CDJ, after the drive", CDJ, "Cable Two")


def case_back():
    case_first()
    drive_and_back()


def case_account():
    """OFFLINE_LOGIN=tidal, a TIDAL account of the DJ's own: still signed in after the CDJ was used without internet."""
    stored = lambda: json.load(open(a.root + "/data/enginex/state/tidal-auth.json")).get("refreshToken", "")
    check(stored().startswith("sandbox-refresh"), "the DJ's account is on the unit")
    case_first()
    check(js("root.scTidalLoggedIn"), "the DJ's TIDAL account is known without internet")
    network("online")
    check(finger_on("^TIDAL$"), "a tap on TIDAL")
    seen = until(on_screen, lambda s: any(x == "Mock Set" for x in s), 25)
    shot("%s-%s-account" % (a.board, NET))
    check(any(x == "Mock Set" for x in seen) and js("root.scTidalLoggedIn && !root.scTidalSynthetic"), "the DJ's own TIDAL opens as soon as there is internet",
          {"now": carrier(), "screen": seen[:30]})
    check(stored().startswith("sandbox-refresh"), "with the account it had before")


def case_nas():
    if first_tap("^Home$|^House$", r"^House|Home", "the WebDAV server, never online"):
        say("INFO", "on the screen", on_screen()[:30])


NO_CONNECTION = "No network connection was detected."


def refused(name, what, twice=False):
    """A tap on a service that needs the internet: Engine's message was not there before it, comes after it, once, and is gone after its OK."""
    clear()
    if not check(NO_CONNECTION not in on_screen(), "%s: no message is up before the tap" % what) or not check(finger_on(name, twice=twice), "%s: the row is tapped" % what):
        return
    t = time.time()
    seen = until(on_screen, lambda s: NO_CONNECTION in s, 25)
    took = time.time() - t
    if twice:
        time.sleep(2)  # a second message would come now
        seen = on_screen()
    shot("%s-%s-tapped-%s" % (a.board, NET, re.sub(r"\W+", "-", what)))
    if check(seen.count(NO_CONNECTION) == 1, "%s: Engine says that there is no connection (%.1f s)" % (what, took), {"now": carrier(), "screen": seen[:30]}):
        check(tap("Ok") and NO_CONNECTION not in until(on_screen, lambda s: NO_CONNECTION not in s, 5), "%s: its OK closes it, and there is no second one" % what)
    clear()


def case_tapped():
    for name in ("Deezer", "TIDAL"):
        refused("^%s$" % name, name)


def case_double():
    """Two taps in a row, as an impatient DJ does."""
    before = carrier()
    check(finger_on("^rekordbox", twice=True), "two taps on the CDJ")
    seen = until(on_screen, lambda s: any(re.search(CDJ, x) for x in s), 12)
    time.sleep(3)
    check(any(re.search(CDJ, x) for x in seen) and any(re.search(CDJ, x) for x in on_screen()), "the CDJ is open after two taps, and stays", {"before": before, "after": carrier()})
    refused("^Deezer$", "Deezer, two taps", twice=True)


def case_omnitap():
    """OmniSource on (as for `omni`): a finger on a service without internet. TIDAL has no drives in it and says so; the others show the drives' lists."""
    refused("^TIDAL$", "TIDAL, OmniSource")
    if not check(finger_on("^Deezer$"), "Deezer, OmniSource: the row is tapped"):
        return
    t, last, drives, slowest = time.time(), None, None, 0
    while time.time() - t < 15:
        asked_at = time.time()
        seen = on_screen()
        slowest = max(slowest, time.time() - asked_at)
        at = time.time() - t
        drives = drives if drives is not None or not any(x.startswith("[USB") for x in seen) else at
        now = [x for i, x in enumerate(seen) if x not in seen[:i] and not re.match(r"\d\d:\d\d|Layer|Deck", x)]
        if now != last:
            say("INFO", "Deezer, OmniSource: %.1f s" % at, now)
            last = now
        time.sleep(0.3)
    shot("%s-%s-omnitap-Deezer" % (a.board, NET))
    limit = 5 if NET == "cable" else 13  # on dead Wi-Fi Deezer's name is looked for first, 10 s
    check(drives is not None and drives < limit and slowest < 2, "Deezer, OmniSource: the drive's lists are there after %s, slowest answer %.1f s"
          % ("15 s: never" if drives is None else "%.1f s" % drives, slowest), carrier())
    refused("^TIDAL$", "TIDAL from there, OmniSource")


def case_cdj():
    open_source("rekordbox$", r"CDJ-3000.*(Tracks|Matrix)", "Cable One", "Cable One")


def case_wav():
    """The CDJ's other songs, a WAV and an AIFF: played, not only named."""
    if not open_source("rekordbox$", r"CDJ-3000.*(Tracks|Matrix)", "Cable Two", "Cable Two"):
        return
    for name in ("Cable Two", "Cable Three"):
        if name != "Cable Two":
            back_to_list()
            v, took = press_load(name, name)
            check(v and v["loaded"] and v["song"] == name, "%s is on the deck %.1f s after the press" % (name, took), v)
        js("(prop('/Engine/Deck1/Play').state = true, 1)")
        time.sleep(2)
        at = [js("[prop('/Engine/Deck1/Track/RemainingTime'), prop('/Engine/Deck1/Track/ElapsedTime')].map(p => p ? Number(p.normalized !== undefined ? p.unnormalized : p.value) : null)") for _ in range(2) if not time.sleep(1)]
        state = js("(prop('/Engine/Deck1/PlayState') || {}).state")
        check(state, "%s plays" % name, {"state": state, "time": at})
        js("(prop('/Engine/Deck1/Play').state = false, 1)")
        time.sleep(1)


def case_other():
    """A song of the CDJ loads while TIDAL is the source chosen, as from History or a playlist: the song decides, not what is open."""
    found = open_source("rekordbox$", r"CDJ-3000.*(Tracks|Matrix)", "Cable One", "Cable One")
    if not found:
        return
    back_to_list()
    if js("!!row('Cable Two')") or open_list(until(on_screen, lambda s: any(re.search(r"CDJ-3000.*Tracks", x) for x in s), 5) and "CDJ-3000 #3 USB / Tracks", "Cable Two"):
        with open(a.root + "/data/enginex/ui/settings.conf") as f:
            text = f.read()
        with open(a.root + "/data/enginex/ui/settings.conf", "w") as f:
            f.write(re.sub(r"(?m)^scope=.*$", "scope=tidal", text))
        time.sleep(1)
        v, took = press_load("Cable Two", "Cable Two")
        shot("%s-%s-other" % (a.board, NET))
        check(v and v["loaded"] and v["song"] == "Cable Two", "a CDJ's song loads while another source is chosen (%.1f s)" % took, {"deck": v, "screen": on_screen()[:12]})


def case_webdav():
    open_source("webdav:", r"^House|Home", "Home Song", "Home Song")


def case_omni():
    """OmniSource (TIDAL_SETTINGS='omni_source=1', TIDAL_STICK the one of preview-sound-sandbox.sh): a service opens for the lists of the drives in it."""
    t = time.time()
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("root.scOpen('deezer')")
    seen = until(on_screen, lambda s: any(x.endswith("] Tones") for x in s), 40)
    title = next((x for x in seen if x.endswith("] Tones")), "")
    shot("%s-%s-omni" % (a.board, NET))
    if check(title and view()["pack"]["provider"].upper() == "TIDAL", "OmniSource shows the drive's lists (%.1f s)" % (time.time() - t), seen[:30]) and \
            check(open_list(title, "Wav Three"), "a list of the drive opens in it"):
        v, took = press_load("Wav Three", "Wav Three")
        check(v and v["loaded"] and str(v["uri"]).startswith("streaming:"), "its song is on the deck %.1f s after the press" % took, v)


def case_library():
    """The Offline Library opens; what is in it is on this unit."""
    js("(Planck.getProperty('/GUI/ShowBrowseView').translator.state = true, Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryOfflineLibrary, 1)")
    v = until(lambda: js("find(o => o.scOfflineActive !== undefined).map(o => ({on: o.scOfflineActive, busy: o.scOfflineLoading, bad: o.scOfflineError, services: o.scOfflineServices.length}))"),
              lambda v: v and v[0]["on"] and not v[0]["busy"], 15)
    shot("%s-%s-library" % (a.board, NET))
    check(v and v[0]["on"] and not v[0]["bad"], "the Offline Library opens", {"state": v, "screen": on_screen()[:20]})


def case_kinds():
    """Every kind of file from that server is on the deck and plays."""
    if not open_source("webdav:", r"^Kinds", "Mp3 Song", "Mp3 Song"):
        return
    for name in ("Aac Song", "Alac Song", "Vorbis Song", "Wav Song", "Deep Wav", "Aiff Song"):
        back_to_list()
        v, took = press_load(name, name)
        js("(prop('/Engine/Deck1/Play').state = true, 1)")
        time.sleep(1.5)
        plays = js("(prop('/Engine/Deck1/PlayState') || {}).state")
        check(v and v["loaded"] and v["song"] == name and plays, "%s is on the deck and plays (%.1f s)" % (name, took), {"deck": v, "plays": plays})
        js("(prop('/Engine/Deck1/Play').state = false, 1)")
        clear()


def case_service():
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("root.scOpen('deezer')")
    v = until(view, lambda v: v["category"] == "Streaming" and v["pack"]["provider"].upper() == "TIDAL", 10)
    seen = until(on_screen, lambda s: any(t.startswith("No network connection") for t in s), 5) if NET != "online" else on_screen()
    shot("%s-%s-deezer" % (a.board, NET))
    if NET == "online":
        check(v["category"] == "Streaming", "Deezer opens with internet", v)
    else:
        check(any(t.startswith("No network connection") for t in seen), "Deezer: Engine says there is no connection", {"view": v, "screen": seen[:30]})
    clear()


def case_kept():
    """A song of a service that is on this unit already loads without internet, from a list that was opened before the internet went."""
    open_service("deezer")
    if not check(open_list("Mock Chart", "Charted Track"), "Deezer's list opens with internet", on_screen()[:40]):
        return
    with open(a.out + "/network", "w") as f:
        f.write("ready")
    time.sleep(3)
    v, took = press_load("Charted Track", "Charted Track")
    check(v and v["loaded"], "a song that is on the unit loads after the internet went", {"deck": v, "screen": on_screen()[:30]})


def case_lost():
    if not open_source("rekordbox$", r"CDJ-3000.*(Tracks|Matrix)", "Cable One", "Cable One"):
        return
    for state in ("ready", "online", "ready"):
        with open(a.out + "/network", "w") as f:
            f.write(state)
        time.sleep(6)
        back_to_list()
        name = "Cable Two" if state == "ready" else "Cable One"
        v, took = press_load(name, name)
        check(v and v["loaded"], "the CDJ stays open when the network turns %s" % state, {"deck": v, "view": view()})
        shot("%s-%s-lost-%s" % (a.board, NET, state))


def case_sorted():
    """#579: before, the list stayed as the CDJ has it, whatever was chosen."""
    order = lambda: [r["song"] for r in js("rows()")["rows"]]
    until(lambda: js("root.scSources"), lambda v: "rekordbox" in v, 40)
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("(root.scQueueSortSave('playOrder', 'asc', false), 1)")
    js("root.scOpen('rekordbox')")
    seen = until(on_screen, lambda s: any(re.search(r"CDJ-3000.*Tracks", x) for x in s), 25)
    title = next((x for x in seen if re.search(r"CDJ-3000.*Tracks", x)), None)
    if not check(title and open_list(title, "Cable One"), "the CDJ's list is open", title):
        return
    was = until(order, lambda s: len(s) == 4, 10)
    say("INFO", "as the CDJ has it", was)
    by_name, by_tempo = ["Cable One", "Cable Three", "Cable Two", "Zebra"], ["Zebra", "Cable One", "Cable Three", "Cable Two"]
    for role, way, want in (("title", "asc", by_name), ("title", "desc", by_name[::-1]), ("bpm", "asc", by_tempo), ("bpm", "desc", by_tempo[::-1]), ("playOrder", "asc", was), ("playOrder", "desc", was[::-1])):
        t = time.time()
        js("(root.scQueueSortSave(%s, %s, true), 1)" % (quote(role), quote(way)))
        got = until(order, lambda s: s == want, 12)
        shot("%s-%s-sorted-%s-%s" % (a.board, NET, role, way))
        check(got == want, "sorted by %s, %s: %.1f s" % (role, way, time.time() - t), got)


# Ascending order of the CDJ's playlist by each entry: 1, 2, 3 and Z are Cable One, Two, Three and Zebra.
ORDERS = {"Title": "132Z", "BPM": "Z132", "Artist": "2Z31", "Key": "321Z", "Rating": "Z312", "Length": "32Z1",
          "Year": "Z213", "Date Added": "3Z12", "Genre": "2Z13", "Comment": "31Z2", "Play Order": "123Z"}
SONGS = {"1": "Cable One", "2": "Cable Two", "3": "Cable Three", "Z": "Zebra"}
COLUMN = {"Year": ["1987", "1999", "2001", "2020"], "Date Added": ["05/01/2024", "01/03/2024", "10/06/2025", "02/02/2026"],
          "Genre": ["Ambient", "Disco", "house", "Techno"], "Comment": ["Alpha take", "b-side opener", "mellow", "Zulu"]}
NAMED = "find(o => o.objectName === %s && shown(o))[0]"


def press(name):
    return js("(() => { const b = %s; return b ? tap(b) : 'none' })()" % (NAMED % quote(name)))


def listed():
    return [r["song"] for r in js("rows()")["rows"]]


def beside():
    """What the column beside each title shows, in the list's order."""
    return js("rowItems().map(r => { const c = find(o => o.objectName === 'sortRole_tracklist' && o.visible, r)[0]; return c ? String(c.displayData) : '' })")


def sorts():
    """The sort menu's entries and the one it marks, by opening it; the menu stays open."""
    press("Browser_TrackList_SortMenuButton")
    return until(lambda: js("find(o => String(o.objectName).indexOf('SortMenu_Button_') === 0 && shown(o) && o.visible)"
                            ".map(o => ({name: String(o.text), active: !!o.active}))"), bool, 10)


def shut(marked):
    """Closes the menu by the entry it already marks (or the first one): nothing changes by that."""
    press("SortMenu_Button_" + marked)
    until(lambda: js("!%s" % (NAMED % quote("SortMenu_Button_Title"))), bool, 10)


def marked():
    v = sorts()
    on = [e["name"] for e in v if e["active"]]
    return v, on


def settled(want):
    got = until(listed, lambda s: s == want, 12)
    time.sleep(0.6)
    return listed()


def open_cdj_list():
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryStreaming, 1)")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingPlaylists, 1)")
    js("root.scOpen('rekordbox')")
    seen = until(on_screen, lambda s: any(re.search(r"CDJ-3000.*Matrix", x) for x in s), 30)
    title = next((x for x in seen if re.search(r"CDJ-3000.*Matrix", x)), None)
    return check(title and open_list(title, "Cable One"), "the CDJ's playlist is open", title)


def restart_engine():
    open(a.out + "/restart", "w").close()
    until(lambda: not os.path.exists(a.out + "/restart"), bool, 60)
    time.sleep(8)

    def loaded():
        try:
            return js("root.scUiLoaded && root.scSources.indexOf('rekordbox') >= 0")
        except Exception:
            return False
    check(until(loaded, bool, 120, 2), "Engine is up again")
    clear()
    time.sleep(3)


def case_menu():
    if not open_cdj_list():
        return
    time.sleep(2)
    v, on = marked()
    names = [e["name"] for e in v]
    check(sorted(names) == sorted(ORDERS), "the menu has the entries of a stick in the unit", names)
    check(on == ["Play Order"], "a freshly opened playlist marks Play Order", on)
    shot("menu579-first")
    shut("Play Order")
    for entry, order in ORDERS.items():
        want = [SONGS[c] for c in order]
        sorts()
        t = time.time()
        press("SortMenu_Button_" + entry)
        got = settled(want)
        check(got == want, "%s, ascending: %.1f s" % (entry, time.time() - t), got)
        if entry in COLUMN:
            cells = until(beside, lambda c: c == COLUMN[entry], 6)
            check(cells == COLUMN[entry], "%s: the column beside the titles" % entry, cells)
            shot("menu579-%s-list" % entry.replace(" ", ""))
        t = time.time()
        press("Browser_TrackList_SortMenuSortOrderButton")
        got = settled(want[::-1])
        check(got == want[::-1], "%s, descending: %.1f s" % (entry, time.time() - t), got)
        if entry in COLUMN:
            cells = until(beside, lambda c: c == COLUMN[entry][::-1], 6)
            check(cells == COLUMN[entry][::-1], "%s turned round: the column" % entry, cells)
        v, on = marked()
        check(on == [entry], "%s: the menu marks it" % entry, on)
        shot("menu579-%s-menu" % entry.replace(" ", ""))
        shut(entry)
        settled(want[::-1])
        press("Browser_TrackList_SortMenuSortOrderButton")
        settled(want)

    # A restart: the choice, its mark and its column are what they were.
    sorts(), press("SortMenu_Button_Date Added")
    settled([SONGS[c] for c in ORDERS["Date Added"]])
    press("Browser_TrackList_SortMenuSortOrderButton")
    want = [SONGS[c] for c in ORDERS["Date Added"]][::-1]
    settled(want)
    restart_engine()
    if not open_cdj_list():
        return
    got = settled(want)
    check(got == want, "after a restart the list is newest first", got)
    cells = until(beside, lambda c: c == COLUMN["Date Added"][::-1], 8)
    check(cells == COLUMN["Date Added"][::-1], "after a restart: the column", cells)
    v, on = marked()
    check(on == ["Date Added"], "after a restart the menu marks Date Added", on)
    shot("menu579-restart-menu")
    shut("Date Added")

    # The unit's own stick sorted by Date Added, another choice on the CDJ, and back and forth.
    sorts(), press("SortMenu_Button_Genre")
    settled([SONGS[c] for c in ORDERS["Genre"]])
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryPlanck, 1)")
    time.sleep(2)
    if not check(tap("Matrix") and until(lambda: any(s.startswith("Own") for s in listed()), bool, 15), "the playlist of the unit's own stick opens", listed()):
        return
    time.sleep(1)
    v, on = marked()
    say("INFO", "the unit's own list marks", on)
    press("SortMenu_Button_Date Added")
    time.sleep(2)
    v, on = marked()
    check(on == ["Date Added"], "the unit's own list marks Date Added", on)
    shut("Date Added")
    if not open_cdj_list():
        return
    want = [SONGS[c] for c in ORDERS["Genre"]][::-1]  # the order was left turned round
    got = settled(want)
    v, on = marked()
    check(got == want and on == ["Genre"], "back on the CDJ: its own choice, and marked", {"list": got, "mark": on})
    shut("Genre")
    press("Browser_TrackList_SortMenuSortOrderButton")
    got = settled(want[::-1])
    check(got == want[::-1], "the arrow turns the CDJ's choice, not the drive's", got)
    with open(a.root + "/data/enginex/ui/settings.conf") as f:
        saved = [line.strip() for line in f if line.startswith("stream_sort")]
    check(saved == ["stream_sort_role=genre"], "what is saved is the CDJ's choice", saved)


BOX = "String((find(o => 'cursorVisible' in o && 'selectByMouse' in o && shown(o))[0] || {text: ''}).text)"


def box():
    return js(BOX)


def key(ch):
    """One key of the on-screen keyboard. The space bar and backspace carry no text: by their place on a 1280x800 screen."""
    if ch == " ":
        return js("at(575, 750)")
    if ch == "\b":
        return js("at(1213, 501)")
    return "tapped" if js("tapText(%s)" % quote(ch)) == "tapped" else js("tapText(%s)" % quote(ch.upper()))


def plain(text):
    return "".join(c for c in unicodedata.normalize("NFKD", text) if not unicodedata.combining(c)).lower()


def typing(text):
    """Types until the box holds one letter more for each. On a busy host a tap is held long enough to give an accented
    letter: one the search folds stays, another one (a stroke through it) is typed again."""
    for ch in text:
        had = len(box())
        for _ in range(4):
            key(ch)
            now = until(box, lambda v: len(v) != had, 5, 0.15)
            if len(now) == had:
                continue
            if plain(now[had:]) == ch:
                break
            key("\b")
            until(box, lambda v: len(v) == had, 5, 0.15)
    return box()


def open_search():
    press("StatusBar_SearchButton")
    until(lambda: js("!!find(o => o.text === 'q' || o.text === 'Q')[0]"), bool, 15)
    time.sleep(1)


def empty_box():
    for _ in range(40):
        if not box():
            return
        had = len(box())
        key("\b")
        until(box, lambda v: len(v) != had, 5, 0.15)


def found(names, seconds=12):
    got = until(listed, lambda s: sorted(s) == sorted(names), seconds, 0.2)
    time.sleep(0.5)
    return listed()


def case_search():
    js("Planck.getProperty('/GUI/ShowBrowseView').translator.state = true")
    js("(Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string = CollectionCategoryStreaming, 1)")
    js("(Planck.getProperty('/Client/Librarian/Collections').translator.string = CollectionNameStreamingPlaylists, 1)")
    js("root.scOpen('rekordbox')")
    until(on_screen, lambda s: any(re.search(r"CDJ-3000.*Matrix", x) for x in s), 30)
    clear()
    open_search()
    for query, names in (("cab", ["Cable One", "Cable Three", "Cable Two"]),
                         ("three cab", ["Cable Three"]),
                         ("amir", ["Cable Two"]),
                         ("night drive", ["Cable One", "Cable Three"]),
                         ("disco", ["Zebra"]),
                         ("dana night", ["Cable One"])):
        empty_box()
        head, last = query[:-1], query[-1]
        typing(head)
        t = time.time()
        typed = typing(last)
        got = found(names)
        check(sorted(got) == sorted(names), "%r typed: %s, %.1f s after the last key" % (query, names, time.time() - t), {"box": typed, "found": got})
        shot("search580-%s" % query.replace(" ", "-"))
    empty_box()
    typed = typing("qqq")
    v = until(on_screen, lambda s: "No Tracks Found" in s, 10)
    time.sleep(1.5)
    check("No Tracks Found" in on_screen() and listed() == [], "nothing found says so", {"box": typed, "rows": listed()})
    shot("search580-nothing")

    # The sort menu on what was found.
    empty_box()
    typing("cable")
    got = found(["Cable One", "Cable Three", "Cable Two"])
    check(got == ["Cable One", "Cable Three", "Cable Two"], "without a choice, by title", got)
    js("at(1178, 750)")  # the keyboard's own key to put it away
    time.sleep(1.5)
    v, on = marked()
    names = [e["name"] for e in v]
    check(all(n in names for n in ("Year", "Date Added", "Genre", "Comment")), "the menu on a search has the four", names)
    press("SortMenu_Button_Date Added")
    want = ["Cable Three", "Cable One", "Cable Two"]
    got = until(listed, lambda s: s == want, 12)
    check(got == want, "found, by date added", got)
    cells = until(beside, lambda c: c == ["05/01/2024", "10/06/2025", "02/02/2026"], 6)
    check(cells == ["05/01/2024", "10/06/2025", "02/02/2026"], "found, by date added: the column", cells)
    press("Browser_TrackList_SortMenuSortOrderButton")
    got = until(listed, lambda s: s == want[::-1], 12)
    check(got == want[::-1], "found, newest first", got)
    v, on = marked()
    check(on == ["Date Added"], "the menu marks it", on)
    shot("search580-menu")
    shut("Date Added")
    shot("search580-sorted")

    # A result loads as a row of a list does.
    v, took = press_load("Cable Two", "Cable Two")
    shot("search580-loaded")
    check(v and v["loaded"] and v["song"] == "Cable Two", "a result loads: on the deck %.1f s after the press" % took, v)


CASES = {"search": case_search, "menu": case_menu, "sorted": case_sorted, "cdj": case_cdj, "wav": case_wav, "other": case_other, "webdav": case_webdav, "omni": case_omni, "library": case_library, "kinds": case_kinds, "service": case_service, "kept": case_kept, "lost": case_lost,
         "first": case_first, "film": case_film, "back": case_back, "later": case_later, "account": case_account, "nas": case_nas, "tapped": case_tapped, "double": case_double, "omnitap": case_omnitap}
if not until(lambda: http("/agent/state")["up"], bool, 120, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
try:
    clear()
    until(lambda: js("root.scUiLoaded"), bool, 30)
    # Engine opens the drive it has just found by itself, and closes the SOURCE page with it. A DJ taps after that.
    until(lambda: js("Planck.librarianController.devicesController.getCurrentDevicePath()"), lambda v: v.endswith("STICK"), 20)
    time.sleep(3)
    say("INFO", "at the start", view())
    for name in a.cases or ["cdj"]:
        CASES[name]()
except Exception as e:
    say("FAIL", "the run stopped", repr(e))
print("%d failure(s)" % failures)
sys.exit(1 if failures else 0)
