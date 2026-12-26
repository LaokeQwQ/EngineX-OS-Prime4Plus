"""Fifty songs onto a deck whose control record goes on turning, with Key Lock on (#333), in the real Engine: LOAD ("Lock Playing Deck" is off, so that none is refused), a tap on a song, Instant Double, and the deck emptied.

    [SBX_PRELOAD=<heap-guard.so>] [SBX_SLIP=1] SBX_ASK=tools/az01-packer/dvs-loads-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

Looks only for a living Engine with nothing new in its log, and that the deck follows its record at the end as it did at first (measured without SBX_PRELOAD). With SBX_PRELOAD (heap-guard.c) every
block of memory that is written to after it was freed is found as well. SBX_KEYLOCK=0: the same without Key Lock, to see what Engine says by itself.
SBX_SLIP=1: with SLIP on, a hand on the record every 4 s, and in every other round a roll pad or a hot cue is held when the song goes: something goes on underneath, and the song under it is gone (#506).
"""
import importlib.util
import os
import random
import re
import time

from dvs_ask import RATE, beats, steady

ROUNDS = int(os.environ.get("SBX_ROUNDS", "50"))


def run(ask):
    here = os.path.dirname(os.path.abspath(__file__))
    spec = importlib.util.spec_from_file_location("buttons", here + "/dvs-buttons-check.py")
    buttons = importlib.util.module_from_spec(spec); spec.loader.exec_module(buttons)
    d, o = ask.deck, 1 if ask.deck != 1 else 2
    p, rnd = "/Engine/Deck%d" % d, random.Random(333)
    for name, bpm in (("one", 120), ("two", 126)):
        beats(ask.root + "/data/music/%s.wav" % name, bpm, 180)
    put = lambda n, name: ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/%s.wav"' % (n, name))
    ready = 'opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state'
    put(o, "two"); put(d, "one"); ask.until((ready + " && " + ready) % (o, o, d, d), 90)
    ask.js('tr("%s").string = "Off"; tr("%s/Track/KeyLock").state = %s; tr("/Engine/Deck%d/Play").state = true' % (buttons.LOCK, p, "false" if os.environ.get("SBX_KEYLOCK") == "0" else "true", o))
    ask.check(ask.js(buttons.DEMO), "the demo tracks are in the list")
    ask.until("Planck.librarianController.currentCollectionController.collectionModel.rowCount() >= 2", 30)
    log = ask.work + "/engine.log"
    # (The AAC decoder complains about the demo tracks when they are searched, with and without Key Lock.)
    words = lambda: {re.sub(r"0x[0-9a-f]+|\d+", "#", line)[:110] for line in open(log, errors="replace") if re.search(r"\[(E|C|F)\]|assert|terminate|heap-guard|WROTE|NOT A BLOCK", line) and "[aac @" not in line}
    before, pid = words(), ask.engine()[0]
    if os.environ.get("SBX_PRELOAD"):
        ask.check("/tmp/first.so" in open("/proc/%d/maps" % pid).read(), "the heap guard is in the running Engine")
    slip = os.environ.get("SBX_SLIP") == "1"
    busy = (7 if slip else 3) * ROUNDS; speed = steady(1.04, 55 + busy)  # s; with pads held a round takes twice as long
    if slip:
        for t in range(6, busy, 4):
            speed[t * RATE:t * RATE + RATE // 2] = 0.0
    ask.record("serato_2a", [(20.0, speed)]); ask.start(); ask.at(3.0)
    ways = {
        "LOAD": lambda k: ask.js('tr("/GUI/ShowBrowseView").state = true; tr("/Client/Librarian/Collection/CurrentIndex").unnormalized = %d; press("/Client/Librarian/LoadToDeck%d")' % (k % 2, d)),
        "a tap": lambda k: put(d, ("one", "two")[k % 2]),
        "Instant Double": lambda k: ask.js('press("%s/InstantDouble/Sync")' % p),
        "emptied": lambda k: ask.js('press("%s/Track/Unload")' % p),
    }
    done, songs, names, under = dict.fromkeys(ways, 0), 0, 0, 0
    last = ""
    for k in range(ROUNDS):
        way = rnd.choices(list(ways), (4, 3, 3, 2))[0]
        held = [None, "Pads/Pad5/Action", None, "Track/QuickCue1"][k % 4] if slip else None
        if held:
            ask.js('tr("%s/Track/SlipMode").state = true; tr("%s/Pads/View").string = "ROLL"; tr("%s/%s").state = true' % (p, p, p, held)); time.sleep(rnd.choice((0.1, 0.6)))
        ways[way](k); done[way] += 1
        time.sleep(rnd.choice((0.05, 0.3, 1.0, 1.8, 2.5)))  # into a load, before the key is held, and after
        s = ask.js('[!!opt("%s/Track/SongLoaded").state, !!opt("%s/PlayState").state, String(opt("%s/Track/FileName").string)]' % (p, p, p))
        if held:
            under += bool(ask.js('(function () { const was = !!(opt("%s/Track/SlipModeActive") || {}).state; tr("%s/%s").state = false; return was })()' % (p, p, held)))
        songs += s[0]; names += s[0] and s[2] != last; last = s[2]
    ask.say("     " + ", ".join("%s %d times" % x for x in done.items()) + "; a song on the deck after %d of them, another one after %d" % (songs, names))
    ask.check(names > ROUNDS // 3, "songs came and went")
    ask.check(ask.heard() < busy + 10, "while the record turned: it is at %.0f s of %d" % (ask.heard(), 55 + busy))
    if slip:
        ask.js('tr("%s/Track/SlipMode").state = false' % p); ask.at(busy, 600)
        ask.say("     a pad was held in %d rounds; after the song had gone something still went on underneath in %d of them" % (ROUNDS // 2, under))
    ask.js('tr("%s/Play").state = false' % p)  # Instant Double of a deck that plays leaves PLAY on
    put(d, "one"); ask.until(ready % (d, d) + ' && String(opt("%s/Track/FileName").string).indexOf("one") >= 0' % p, 30)
    ask.seek(d, 20); time.sleep(3.0)
    deck = buttons.Deck(ask, d); rows = []
    for _ in range(9):
        rows.append(deck.place()); time.sleep(0.35)
    # The heap guard makes a 32-bit Engine too slow for its own sound: with Key Lock off as well the deck loses 0.2 s now and then. How it follows is for the run without.
    ask.check(rows[-1][1] - rows[0][1] > 0.5 and (bool(os.environ.get("SBX_PRELOAD")) or max(r[0] for r in rows) - min(r[0] for r in rows) < 0.3),
              "at the end it follows its record: so far from it %s; the track goes %.2f s in %.2f" % (" ".join("%.2f" % r[0] for r in rows), rows[-1][1] - rows[0][1], rows[-1][2] - rows[0][2]))
    ask.check(ask.engine()[0] == pid and pid, "the Engine that was started is still there")
    new = words() - before
    if os.environ.get("SBX_PRELOAD"):
        said = ask.root + "/tmp/heap-guard.txt"
        ask.check(not os.path.exists(said) or not os.path.getsize(said), "and the heap guard has nothing to report")
    ask.check(not new, "nothing new in its log" + "".join("\n              " + x for x in sorted(new)[:12]))
    ask.stop(3.0)
