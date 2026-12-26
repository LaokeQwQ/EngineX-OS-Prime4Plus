"""A song is loaded on a deck that a control record drives: how long after Engine has it is it heard? By the sound at the output of the real Engine (#506).

    [LOAD=moved|many] [LOAD_MOST=<ms>] [SBX_PRELOAD=<stem-fx-slow.so>] SBX_NO_DRAW=1 SBX_REC_S=150 SBX_LIMIT=330 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-load-check.py \\
        tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

Since 5.4.0.5-r8 a new song stood silent for up to two seconds although the record ran: the page wanted to know first where the needle is (Track start), and its question to the
service was held. One session of all ways a song gets there: before the needle was ever down, while the record runs in the middle and near its edge, with Track start at 0 and at
10, with SLIP and Key Lock, just after the needle came down, while a hand holds the record, from a slow drive (SBX_PRELOAD: gcc -shared -fPIC of stem-fx-slow.c; every read of
these files waits 30 ms), and on two decks at once. Every song is a tone of its own from its first sample on. Engine's own word that it has the song is noted down with its time.
LOAD=moved: the one thing nobody can hear. The record stands, the needle is lifted from it and put down near its edge, where the track has to wait, with another song on the deck;
then the motor goes on. How much of the song is heard before the place is read, and does it start at the right moment afterwards? And the questions that the page asks the service
are counted: with no needle down, while a record runs, and while a deck waits for its Track start.
LOAD=many: 30 songs in a row while the record runs, each at another moment between two looks of the page. The page looks at a deck every 16 ms; a song that followed another faster than
that was not seen as a new one, so the platter was not touched for it, and Engine took 0.12 s instead of 0.02 until it was heard (5.4.0.5-r7 to r9: every fourth or so).
"""
import http.server
import os
import threading
import time
import urllib.parse
import urllib.request
import wave

import numpy as np
from dvs_ask import RATE, SECOND, UP, record_clock, steady

MOST = float(os.environ.get("LOAD_MOST") or 120)  # ms. most: a needle that comes down first has to be recognised (0.15 s), and a slow drive is one
TONES = {(1, 0): 900.0, (1, 1): 1400.0, (2, 0): 2100.0, (2, 1): 3100.0}
SLOW = bool(os.environ.get("SBX_PRELOAD"))


def tone(path, hz, seconds=100):
    x = 9000 * np.sin(2 * np.pi * hz * np.arange(int(seconds * RATE)) / RATE)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.repeat(x.astype("<i2"), 2).tobytes())


class Counter(http.server.BaseHTTPRequestHandler):
    """Between the page and the service: passes the page's questions on and counts them."""
    asked = []

    def do_GET(self):
        q = urllib.parse.urlparse(self.path).query
        Counter.asked.append((time.time(), bool(q)))
        try:
            with urllib.request.urlopen("http://127.0.0.1:8080/v1/enginex/dvs/status" + ("?" + q if q else ""), timeout=5) as r:
                b, last = r.read(), r.headers.get("X-DVS-Last")
            self.send_response(200); self.send_header("Content-Length", str(len(b)))
            if last:
                self.send_header("X-DVS-Last", last)
            self.end_headers(); self.wfile.write(b)
        except OSError:
            pass  # the page has taken it back

    def log_message(self, *a):
        pass


def ramp(up):
    n = int(up * RATE)
    return (np.arange(n) + 0.5) / n


class Session:
    def __init__(self, ask):
        self.ask, self.t, self.moves, self.other, self.does, self.cases, self.turn = ask, 0.0, [], [], [], [], {1: 0, 2: 0}

    def needle(self, start, *v):
        v = np.concatenate(v); self.moves.append((start, v)); self.t += len(v) / RATE

    def more(self, *v):
        """The same needle goes on."""
        start, before = self.moves[-1]; v = np.concatenate(v); self.moves[-1] = (start, np.concatenate([before, v])); self.t += len(v) / RATE

    def up(self, seconds):
        self.moves.append((UP, seconds)); self.t += seconds

    def do(self, at, what):
        self.does.append((at, what))

    def load(self, name, at, sounds=None, d=1, slow=False, room=2.4, **more):
        """sounds: s of the record from which on the song could be heard at the earliest, if that is not when Engine has it (a hand holds the record, the needle is up, Track start)."""
        self.turn[d] ^= 1; n = self.turn[d]
        self.does.append((at, lambda: self.put(d, n, slow)))
        self.cases.append(dict(name=name, at=at, sounds=sounds, d=d, hz=TONES[d, n], room=room, **more))

    def put(self, d, n, slow):
        self.ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/%s%d-%d.wav"' % (d, "stems-slow/" if slow else "tone-", d, n))


def session(ask, choose):
    s = Session(ask); r = lambda seconds: steady(1.0, seconds); deck = lambda what, on: s.do(s.t, lambda: ask.js('tr("/Engine/Deck1/Track/%s").state = %s' % (what, "true" if on else "false")))
    s.load("the first song of the evening, then the first needle, in the middle", 0.3, sounds=2.5, most=250); s.up(2.5); s.needle(40, r(3.0))
    for name in ("the first record runs on, never lifted (1)", "(2)", "(3)"):
        s.load(name, s.t); s.more(r(2.6 if name != "(2)" else 0.9))
    s.up(0.8); s.needle(60, r(0.3)); s.load("0.3 s after the needle came down", s.t); s.more(r(2.6))
    s.load("the record runs in the middle", s.t); s.more(r(0.9)); s.load("another one 0.9 s later", s.t); s.more(r(2.6))
    deck("SlipMode", True); s.more(r(0.5)); s.load("with SLIP on", s.t); s.more(r(2.6)); deck("KeyLock", True); s.more(r(0.5)); s.load("with SLIP and Key Lock on", s.t); s.more(r(2.6))
    deck("SlipMode", False); s.more(r(0.5)); s.load("with Key Lock on", s.t); s.more(r(2.6)); deck("KeyLock", False)
    for up in (0.15, 0.08):
        s.more(ramp(0.04)[::-1], steady(0, 0.5)); s.load("a hand holds the record, and lets go after 2.8 s (%.0f ms)" % (up * 1000), s.t, sounds=s.t + 2.3, room=2.5, hand=True); s.more(steady(0, 2.3), ramp(up), r(2.4))
    s.up(0.8); s.needle(8, r(3.6)); s.load("near its edge, the track has begun", s.t); s.more(r(2.6)); s.up(0.8)
    s.needle(5, r(1.0)); s.load("near its edge, the track still waits: silence until 10 s", s.t, sounds=s.t + 4.0, waits=True); s.more(r(6.4)); s.up(0.8)
    if SLOW:
        s.needle(60, r(2.0)); s.load("from a slow drive", s.t, slow=True, room=5.5, most=1000); s.more(r(6.0))
    else:
        s.needle(60, r(1.0))
    s.other = [(UP, s.t), (30.0, None)]
    s.load("the other deck's first song, its needle comes down after it", s.t - 1.5, sounds=s.t, d=2, most=250); s.more(r(3.0))
    for k in (1, 2, 3):
        for d in (1, 2):
            s.load("songs exchanged on both decks at once (%d), deck %d" % (k, d), s.t, d=d)
        s.more(r(3.0))
    s.do(s.t, lambda: choose(0)); s.more(r(9.0)); s.up(0.8)
    s.needle(3, r(1.5)); s.load("Track start 0, near its edge", s.t); s.more(r(2.6)); s.load("Track start 0, once more", s.t); s.more(r(2.6)); s.up(0.5)
    return s


def many(ask, choose):
    s = Session(ask); s.load("the first song, before the needle", 0.3, sounds=1.5, most=250); s.up(1.5); s.needle(40, steady(1.0, 3.0)); s.other = [(UP, 30.0), (30.0, None)]
    ask.js('[1].forEach(n => { const t = tr("/Engine/Deck1/ExternalScratchWheelTouch"); t.stateChanged.connect(() => fz.push([Date.now(), t.state ? 101 : 102, 1])) }); 1')
    for k in range(30):
        s.load("in a row, %d" % (k + 1), s.t); s.more(steady(1.0, 1.9 + 0.0071 * k))
    s.up(0.5)
    return s


def onset(x, rate, hz, a, b):
    """s of the first sound of this tone between a and b, or None: its strength in pieces of 4 ms, one every ms."""
    n, step = int(0.004 * rate), int(0.001 * rate); i = np.arange(max(0, int(a * rate)), min(len(x) - n, int(b * rate)), step)
    if len(i) < 20:
        return None
    w = np.hanning(n) * np.exp(-2j * np.pi * hz * np.arange(n) / rate)
    # The other tones are 500 Hz away or more: a look over 20 ms tells them apart, the short one says when.
    m = int(0.02 * rate); v = np.hanning(m) * np.exp(-2j * np.pi * hz * np.arange(m) / rate)
    long = np.array([abs(np.dot(x[k:k + m], v[:len(x[k:k + m])])) / m for k in i]); short = np.array([abs(np.dot(x[k:k + n], w)) / n for k in i])
    full = np.percentile(long, 95)
    if full < 0.002:
        return None
    k = np.nonzero(long > 0.5 * full)[0]
    if not len(k):
        return None
    j = max(0, k[0] - 5); near = np.nonzero(short[j:j + 45] > 0.4 * np.percentile(short[k[0]:k[0] + 400], 90))[0]
    return (i[j + near[0]] if len(near) else i[k[0]]) / rate


def questions(ask):
    """How many the page asks in a second: with and without a last answer in them."""
    url = ask.js('pack()["scDvsStatusUrl"]')
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 18998), Counter); server.daemon_threads = True
    threading.Thread(target=server.serve_forever, daemon=True).start()
    ask.js('pack()["scDvsStatusUrl"] = "http://127.0.0.1:18998/s"; quiet = true')
    d = ask.deck; ask.seek(d, 0); ask.js('tr("/Engine/Deck%d/Play").state = false' % d)
    ask.record("serato_2a", [(UP, 6.0), (40.0, steady(1, 8)), (UP, 1.0), (2.0, steady(1, 10)), (UP, 1.0)]); ask.record("traktor_a", [(UP, 26.0)], SECOND)
    ask.start(); marks = []
    for t in (2.0, 5.5, 8.0, 13.5, 16.0, 21.5, 22.1, 22.9):
        ask.at(t, 60); marks.append(time.time())
    ask.stop(0.5); ask.js('pack()["scDvsStatusUrl"] = "%s"; quiet = false' % url)
    out = []
    for name, a, b, most in (("no needle down", 0, 1, 1.5), ("the record runs", 2, 3, 6), ("a deck waits, more than a second to go", 4, 5, 9), ("a deck waits, its last second", 6, 7, 40)):
        n = sum(marks[a] <= t < marks[b] for t, _ in Counter.asked) / (marks[b] - marks[a]); out.append(n)
        ask.check(n <= most, "questions to the service, %s: %.1f a second" % (name, n))
    return out


def moved(ask, choose):
    s = Session(ask); r = lambda seconds: steady(1.0, seconds)
    s.load("", 0.2); s.up(1.0); marks = []
    for off, on in ((0.7, 0.7), (0.04, 0.7), (0.7, 0.25)):  # a motor that runs down, a hand; a motor that starts, a hand that lets go
        s.needle(40, r(3.0), ramp(off)[::-1], steady(0, 0.6)); s.do(s.t + 0.2, lambda k=len(marks): s.put(1, k % 2, False)); s.up(1.2)
        start = s.t + 1.0; s.needle(2, steady(0, 1.0), ramp(on), r(8.0 - on / 2 + 2.0)); marks.append((off, on, start, start + on + 8.0 - on / 2)); s.up(0.6)
    ask.record("serato_2a", s.moves + [(UP, 1.0)]); ask.record("traktor_a", [(UP, s.t)], SECOND)
    clock, over = [], threading.Event()

    def listen():
        while not over.is_set():
            clock.append((time.time(), ask.heard())); time.sleep(0.01)
    ask.js("watch(1)"); ask.start(); threading.Thread(target=listen, daemon=True).start()
    for at, what in sorted(s.does, key=lambda x: x[0]):
        ask.at(at, 200); what()
    ask.at(s.t + 0.3, 200)
    for _ in range(600):
        if os.path.exists(ask.root + "/tmp/feel.rec") and os.path.getsize(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    time.sleep(1.0); over.set(); rows = np.array([[x if x is not None else np.nan for x in y] for y in ask.js("watchEnd()")], float); ask.stop(1.0)
    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2)[:, 0] / 2.0 ** 31; rate = ask.input_rate()
    to_record = record_clock(ask.root + "/tmp/feel.rec.idx", rate); back = lambda t: int((t - (float(to_record(t)) - t)) * rate)
    n = int(0.004 * rate); loud = np.sqrt(np.convolve(rec ** 2, np.ones(n) / n, "same")); on_ = loud > 0.1 * np.percentile(loud, 95)
    for off, on, start, begins in marks:
        piece = on_[back(start - 0.02):back(begins - 0.3)]; ms = 1000 * piece.sum() / rate; at = np.nonzero(piece)[0]
        i = back(begins - 0.3); j = np.nonzero(on_[i:i + int(1.5 * rate)])[0]; first = 1000 * (j[0] / rate - 0.3) if len(j) else 9999.0
        t = clock_at(rows, clock, begins - 0.6)
        ask.check(ms < 250 and abs(first) < 120 and (t is None or abs(t) < 0.005), "needle moved on a record that stands (stopped in %.2f s, started in %.2f s): %3.0f ms are heard%s; before its start the track stands at %s; then its first sound %+.0f ms from the right moment"
                  % (off, on, ms, " from %.0f ms after the start on" % (1000 * at[0] / rate - 20) if len(at) else "", "?" if t is None else "%.3f s" % t, first))


def clock_at(rows, clock, at):
    """Where the track stood when the unit had heard so many seconds of the record (the page's own reading)."""
    if not len(clock) or not len(rows):
        return None
    wall = np.interp(at, [h for _, h in clock], [w for w, _ in clock]); i = int(np.argmin(np.abs(rows[:, 5] / 1000 - wall)))
    return float(rows[i, 0]) if abs(rows[i, 5] / 1000 - wall) < 0.3 else None


def run(ask):
    d, mode = ask.deck, "auto"
    for (n, k), hz in TONES.items():
        for name in ("tone-", "stems-slow/"):
            tone(ask.root + "/data/music/%s%d-%d.wav" % (name, n, k), hz)
    choose = lambda n: ask.settings(dvs_deck1=mode, dvs_deck2=mode, dvs_start1=n, dvs_start2=n)
    choose(10)
    if SLOW:
        with open(ask.root + "/tmp/slow.txt", "w") as f:
            f.write("30\n")
    ask.js('fz = []; [1, 2].forEach(n => { const t = tr("/Engine/Deck" + n + "/Track/SongLoaded"); t.stateChanged.connect(() => fz.push([Date.now(), n, !!t.state])) }); 1')
    if os.environ.get("LOAD") == "moved":
        moved(ask, choose)
        return questions(ask)
    s = (many if os.environ.get("LOAD") == "many" else session)(ask, choose)
    ask.record("serato_2a", s.moves + [(UP, 1.0)])
    ask.record("traktor_a", [s.other[0], (30.0, steady(1.0, s.t - s.other[0][1] - 0.5)), (UP, 0.5)], SECOND)
    clock, over = [], threading.Event()

    def listen():
        while not over.is_set():
            clock.append((time.time(), ask.heard())); time.sleep(0.003)
    ask.start(); threading.Thread(target=listen, daemon=True).start()
    for at, what in sorted(s.does, key=lambda x: x[0]):
        ask.at(at, 200); what()
    ask.at(s.t + 0.3, 200)
    for _ in range(600):  # the recording is written when the whole record has been heard
        if os.path.exists(ask.root + "/tmp/feel.rec") and os.path.getsize(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    time.sleep(1.0); over.set(); has = np.array(ask.js("fz"), float); ask.stop(1.0)
    clock = np.array(clock); wall = lambda t: float(np.interp(t, clock[:, 0], clock[:, 1]))
    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2)[:, 0] / 2.0 ** 31; rate = ask.input_rate()
    to_record = record_clock(ask.root + "/tmp/feel.rec.idx", rate); there = [(wall(t / 1000), int(n)) for t, n, on in has if on]
    ask.say("heard %.1f s, the host moved the clock by %.0f ms, Engine had %d songs" % (len(rec) / rate, to_record.moved * 1000, len(there)))
    x, back = rec, lambda t: t - (float(to_record(t)) - t)
    late = []
    for c in s.cases:
        got = [t for t, n in there if n == c["d"] and c["at"] - 0.05 < t < c["at"] + c["room"] + 1.0]
        if not got:
            ask.check(False, "%s: Engine never had it" % c["name"]); continue
        since = max(got[0], c["sounds"] or 0.0); end = max(since + 2.3, c["at"] + c["room"]) if not c["sounds"] else since + 2.3
        first = onset(x, rate, c["hz"], back(got[0]), back(end))
        if c.get("hand") and first is not None:  # it begins at no speed, so not with its own pitch: by its loudness, the other deck is silent
            i, j = int(back(since - 0.02) * rate), int(back(end) * rate); n = int(0.004 * rate); loud = np.sqrt(np.convolve(x[i:j] ** 2, np.ones(n) / n, "same"))
            first = (i + int(np.argmax(loud > 0.3 * np.percentile(loud, 90)))) / rate
        ms = 1000 * (float(to_record(first)) - since) if first is not None else 9999.0
        late.append((c["name"], ms, 1000 * (got[0] - c["at"])))
        ask.check(ms < c.get("most", MOST) and (not c.get("waits") or ms > -40), "%-75s heard %5.0f ms later (it took %.0f ms to load)" % (c["name"], ms, 1000 * (got[0] - c["at"])))
    ask.say("RESULT " + " ".join("%.0f" % ms for _, ms, _ in late))
    if os.environ.get("LOAD") == "many":
        ms = np.array([m for _, m, _ in late[1:]]); on = [t for t, n, _ in has if n == 101]; songs = [t for t, n, up in has if n == 1 and up][1:]
        ask.say("the page touches the platter for the new song after %s ms" % " ".join("%.0f" % min([t - h for t in on if t >= h - 60] or [9999]) for h in songs))
        ask.check((ms > 60).sum() == 0, "30 songs in a row: heard after %.0f ms at the median, %.0f at the most; %d later than 60 ms" % (np.median(ms), ms.max(), (ms > 60).sum()))
