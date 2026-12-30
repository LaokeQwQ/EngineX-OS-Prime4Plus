#!/usr/bin/env python3
"""check_link_hiccup.py [--stock] [--rounds N]: two linked SC5000 with their real software, the network cable out for three seconds again and again. Do they still know each other?

Engine keeps about ten connections to the other player. When the whole player is gone (about five seconds) it closes them all and builds them again once it is back. When only
some of them end, it notes "service has disappeared, but Host is still connected" and never builds those again: both players then show MASTER, SYNC between them does nothing, and
MASTER cannot be moved any more (#606). A time limit on the connections (TCP_USER_TIMEOUT, ours from 5.4.0.3 to 5.4.0.5) ended single ones at the second lost packet, because
Linux counts such a limit from the mark of an older hiccup. So the cable is out more than once here, with more than the limit between two breaks.

After each break: how many of Engine's own connections each player has to the other one, whether MASTER can be handed over both ways with one holder at a time, whether the synced
deck has the tempo of the other, and every connection Engine wrote off. After a break that is longer than Engine waits for the other player (about five seconds) both have MASTER,
and SYNC has to be pressed again: the official software is the same, so that is told and not counted. A pair that stays apart after that SYNC is told with SPLIT; then the cable is
out for 15 seconds, SYNC is pressed, and it is told whether that brings them together again.

Run in a tree, on a build host as root:  python3 tools/shadow-twin/twin.py build --local && enginex-run sandbox -- python3 tools/shadow-twin/check_link_hiccup.py
Exit 0: never apart. With --stock the official software."""
import re
import subprocess
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
ROUNDS = 10
if "--rounds" in sys.argv:
    at = sys.argv.index("--rounds")
    ROUNDS = int(sys.argv[at + 1])
    del sys.argv[at:at + 2]
import dj_set as D  # noqa: E402

U, twin = D.U, D.twin
APART = 36  # seconds between the end of one break and the next: more than the old limit
RESULT = {"rounds": 0, "sync": 0, "apart": 0, "cured": 0}


def sockets(side, *what):
    pid = D.cld.engine_pid(side)
    return subprocess.run(["nsenter", "-t", str(pid), "-n", "ss", "-Htnp", *what], capture_output=True, text=True).stdout.splitlines()


def own(side):
    """The ports on which Engine itself (not its analyser, not our service) listens for the other player."""
    return {int(m[1]) for l in sockets(side, "-l") if '"EMain"' in l for m in [re.search(r":(\d+)\s", l)] if m}


def calls(side):
    """How many of the other player's own services this player's Engine is connected to."""
    ports = own("B" if side == "A" else "A")
    return len({int(m[1]) for l in sockets(side, "state", "established") if '"EMain"' in l for m in [re.search(r"\s\S+:\d+\s+\S+:(\d+)\s", l)] if m and int(m[1]) in ports})


def masters():
    return [n for n, s in ((1, "A"), (2, "B")) if U[s].js("return String(!!W.P('/Engine/Deck%d/DeckIsMaster').state)" % D.at(n)) == "true"]


def hand_over(n, side):
    """MASTER pressed on deck n: the holders after at most four seconds."""
    U[side].js("return W.press('/Engine/Deck%d/RequestMaster',120)" % D.at(n))
    end = time.time() + 4
    while time.time() < end and masters() != [n]:
        time.sleep(0.15)
    return masters()


def patient(side, code, tries=4):
    """An answer that a busy host is late with is asked for again: nothing here does harm twice."""
    for left in range(tries - 1, -1, -1):
        try:
            return U[side].js(code)
        except TimeoutError:
            if not left:
                raise
            print("         %s was late with an answer" % side, flush=True)


def tempo(n, side):
    return round(float(patient(side, "return String(W.P('/Engine/Deck%d/CurrentBPM').unnormalized)" % D.at(n))), 2)


def logs():
    return {s: (twin.WORK / s / "logs/engine.log").stat().st_size for s in "AB"}


def written_off(since):
    """The streams Engine gave up since then: which, and with which error."""
    out = []
    for s in "AB":
        with open(twin.WORK / s / "logs/engine.log", errors="replace") as f:
            f.seek(since[s])
            name = "?"
            for l in f:
                m = re.search(r'name = "(\w+?)_stream', l)
                name = m[1] if m else name
                m = re.search(r"QAbstractSocket::(\w+?)Error", l)
                if m:
                    out.append("%s %s %s" % (s, name, m[1]))
    return out


def playing():
    """Both decks run on: a song near its end goes back to its start."""
    for n, s in ((1, "A"), (2, "B")):
        patient(s, "var p='/Engine/Deck%d/';if((W.P(p+'Track/PlayPosition').value||0)>0.6)W.P(p+'Track/SetSongPosition').value=0.05;"
                   "if(!W.P(p+'PlayState').state)W.P(p+'Play').state=true;return 'x'" % D.at(n))


def look():
    """(as it should be, what was seen)"""
    playing()
    time.sleep(1.5)
    links = (calls("A"), calls("B"))
    two, one = hand_over(2, "B"), hand_over(1, "A")
    time.sleep(1.0)
    beats = (tempo(1, "A"), tempo(2, "B"))
    good = all(now >= before for now, before in zip(links, HEALTHY)) and two == [2] and one == [1] and abs(beats[0] - beats[1]) < 0.05
    return good, "connections A to B %d of %d, B to A %d of %d; MASTER on 2 gives %s, on 1 gives %s; tempo %s and %s" % (
        links[0], HEALTHY[0], links[1], HEALTHY[1], two, one, *beats)


def cable(mode, seconds):
    D.cld.link(mode, up=False)
    time.sleep(seconds)
    D.cld.link(mode, up=True)


HEALTHY = (0, 0)


def hiccups(dj, w):
    global HEALTHY
    w.quiet_until = time.time() + 7200
    songs = [t for t in D.STICK_A if t.name in ("bea-126", "ana-128")]
    dj.load(1, songs[0], "STICKA", "browse")
    dj.load(2, songs[1], "STICKA", "browse")
    playing()
    hand_over(1, "A")
    dj.sync(2)
    time.sleep(12)
    HEALTHY = (calls("A"), calls("B"))
    good, seen = look()
    print("BEFORE", "official" if D.STOCK else "ours", "|", seen, "| ok" if good else "| NOT AS IT SHOULD BE", flush=True)
    if not good or max(HEALTHY) < 6:  # one of the two opens nearly all of them, eight as a rule
        print("RESULT the pair was not together before the first break: this run says nothing", flush=True)
        RESULT["apart"] = -1
        return
    for n in range(ROUNDS):
        mode, seconds = (("both", 10.0), ("down", 3.0), ("both", 3.0), ("down", 3.0))[n % 4]
        time.sleep(APART)
        playing()
        since = logs()
        cable(mode, seconds)
        time.sleep(20)
        good, seen = look()
        lost = written_off(since)
        RESULT["rounds"] += 1
        word = "TOGETHER"
        if not good:
            first = seen
            dj.sync(2)
            time.sleep(3)
            good, seen = look()
            word = "SYNC    " if good else "SPLIT   "
            seen += " (before SYNC was pressed again: %s)" % first
            RESULT["sync"] += good
        print("%s %2d cable out %4.1f s (%s) | %s | given up: %s" % (word, n + 1, seconds, mode, seen, ", ".join(sorted(set(lost))) or "none"), flush=True)
        if good:
            continue
        RESULT["apart"] += 1
        cable("both", 15.0)
        time.sleep(25)
        dj.sync(2)
        time.sleep(3)
        good, seen = look()
        RESULT["cured"] += good
        print("         after 15 s without the cable: %s | %s" % ("together again" if good else "STILL APART", seen), flush=True)
    print("RESULT %d breaks: SYNC had to be pressed again after %d, the pair stayed apart after %d, together again after a break of 15 s: %d" % (RESULT["rounds"], RESULT["sync"], RESULT["apart"],
                                                                                                                                                       RESULT["cured"]), flush=True)


if __name__ == "__main__":
    D.ONLY["hiccups"] = hiccups
    sys.argv += ["--only", "hiccups"]
    try:
        D.main()
    except SystemExit as e:
        if e.code not in (0, None):
            raise
    sys.exit(1 if RESULT["apart"] or not RESULT["rounds"] else 0)
