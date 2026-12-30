#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: Auto Mix (#578) in the real Engine, measured in what the sound card was given.

  SFX_DRIVER=$PWD/tools/az01-packer/auto-mix-driver.py SFX_NO_DRAW=1 SFX_SECONDS=1500 AM_CASES='list' bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP13

Cases (AM_CASES, default "list"):
  watch   Continue by itself (Auto Mix off): when the next song starts, on which deck, what the end of the list does, and whether scrolling moves the row
  list    ten short songs one after the other: the beats of both songs in every transition (5 ms), the level (1.5 dB), clipping, the order, the end
  tempo   the same with the official Sync Mode on Tempo and on Bar, for three songs each: the beats fall together, and the setting stays
  touch   every touch in the middle of a transition: both decks back at their full level, nothing stopped
  played  what is played over a mix and does not end it: the Sweep FX knobs of every channel, the effect their buttons choose, the crossfader
  rows    the three buttons in the Control Center and the rows of Playback, by real touch and as pictures in four languages (without SFX_NO_DRAW)
  back    the way back to the song's own tempo over 4, 8 and 16 bars of the song that is heard
  starts  PLAY on a deck with SYNC, again and again: do its beats fall on those of the deck that plays, with SYNC lit before and pressed after the jump?
  before  a unit with two decks, chosen in the middle of a set: the song that was mixed out before is still on the other deck, and the next one comes in there
  lit     the DJ has lit SYNC on every deck before the first song (#590): in time, SYNC stays lit, and the tempo goes back all the same
  shut    a unit with a mixer: the faders of the free decks are down, or one goes down after the song was loaded: Continue plays that same song
  why     a fader or the crossfader keeps the next song from being heard: the screen says which one, in time, and it is mixed in once that is done
  open    a unit that mixes in Engine: what the page says about a deck (it can be heard) against what comes out, for faders, crossfader, sides, reverse
  emptied deck 2 was emptied while it played: Engine would start the next song there by itself. It is not heard before the transition
  fresh   a song that has never been played: it is analysed while it plays, and still goes out with its sound and its bars
  mod     the Mod Automix DJ is on (JP11, installed by SFX_BEFORE, with auto_mix=1 in SFX_SETTINGS): ours keeps out of the way, and the Mod mixes
  prepared  a song the DJ has on the free deck, or our next one moved by hand, comes in from there, and the list goes on behind it
  light   Auto Mix Style EQ Light: how far each bass is down, before and after the middle, from the recording
  range   Auto Mix Range with songs of 100 and 126 BPM: As the Deck, ±50 %, ±50 % with the way back off
  night   AM_NIGHT songs (default 60) with Engine's memory before and after
  cued    a song loaded and moved while Auto Mix is off, then Auto Mix chosen: it comes in from there; one not moved, from its beginning
  headphones  (mixer units) the next song is played for 65 s with its fader down: it has not been played, and it is the next one
  hand    the DJ takes the tempo in the first second after a mix (the real pitch fader on the PRIME 4, else a write as the screen's)
  broken  the playing song is paused just before the mix: the song that waited has its own tempo again
  handset a wide mix, a tempo set by hand, another song loaded: the tempo stays
  eq      Auto Mix Style EQ, Key Lock off and on (AM_KEYLOCK='0 1'), AM_BARS bars (8): two songs whose bass, mids and highs are tones of their own, so
          each part of each song is read beat by beat out of the sum of the outputs; the beat on which the basses change hands, the first kick of the
          new song, the level; one picture for each run (<board>/eq-*.png)
  eqstems the same style from a track with its Stems, its bass Stem out, into another song
AM_STYLE=eq runs any other case with that style.
Every song has its own mark on each beat (two kinds in turn), so both are found in the sum of the outputs."""
import os
import sqlite3
import subprocess
import sys
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, the sound card's recording, PASS and FAIL
exec(compile(head[:head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())

CASES = os.environ.get("AM_CASES", "list").split()
PLAYER = a.board in ("JP07", "JP08", "JP13", "JP14")
FOUR = a.board in ("JC11", "JC11S", "JP21", "JP24", "RMZ2")
DECKS = (1, 2, 3, 4) if FOUR else (1, 2)
# Tempo and length of the songs, in the order of the list: it stands by tempo, and Engine counts 174 as 87. From 124 to 135 no pitch fader reaches: a plain fade.
SONGS = [(174, 72), (90, 74), (96, 70), (101, 68), (108, 64), (116, 60), (120, 62), (124, 70), (135, 66), (140, 65)]
SLOWLY = os.environ.get("AM_SLOWLY") == "1"  # every song from its beginning to its end
TONES = ((95.0, 700.0, 6000.0), (65.0, 1100.0, 8000.0))  # case eq: bass, mids and highs of the song that goes and of the one that comes
TAIL = 3.0  # seconds of silence at the end of a file: the transition has to end with the sound, not with the file
STICK = a.root + "/media/STICK"


def mark(kind, sr):
    t = np.arange(int(0.008 * sr)) / sr
    lo = (2500, 7500)[kind]
    return np.sin(2 * np.pi * (lo * t + 200000 * t ** 2)) * np.hanning(len(t))


def song(path, n, bpm, seconds):
    """A steady beat for Engine's analysis: a kick and a mark on each beat, a bass note and a bed of noise, at the same level from the first bar to the last."""
    sr = 44100
    rng = np.random.default_rng(n + 1)
    x, beat = np.zeros(int(seconds * sr)), 60.0 / bpm
    t = np.arange(int(0.18 * sr)) / sr
    kick = np.sin(2 * np.pi * (50 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-16 * t)
    note = np.arange(int(0.9 * beat * sr)) / sr
    first = 0.25
    beats = int((seconds - TAIL - first) / beat / 4) * 4
    m = mark(n % 2, sr)
    for k in range(beats):
        i = int(round((first + k * beat) * sr))
        x[i:i + len(kick)] += (0.75 if k % 4 == 0 else 0.6) * kick
        x[i:i + len(m)] += 0.35 * m
        x[i:i + len(note)] += 0.18 * np.sin(2 * np.pi * rng.choice([82, 98, 110, 123]) * note) * np.minimum(1, (note[-1] - note) * 40)
    a0, a1 = int(first * sr), int((first + beats * beat) * sr)
    x[a0:a1] += 0.05 * rng.standard_normal(a1 - a0)
    with wave.open(path, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr)
        w.writeframes(np.repeat((x / np.abs(x).max() * 23000).astype("<i2"), 2).tobytes())
    return first, first + beats * beat


def tone_song(path, which, bpm, seconds):
    """For the case eq: a kick and a mark on each beat, and three tones of the song's own that sound all the way through."""
    sr = 44100
    x, beat = np.zeros(int(seconds * sr)), 60.0 / bpm
    t = np.arange(int(0.18 * sr)) / sr
    kick = np.sin(2 * np.pi * (50 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-24 * t)
    first = 0.25
    beats = int((seconds - TAIL - first) / beat / 4) * 4
    m = mark(which, sr)
    for k in range(beats):
        i = int(round((first + k * beat) * sr))
        x[i:i + len(kick)] += (0.45 if k % 4 == 0 else 0.36) * kick
        x[i:i + len(m)] += 0.12 * m
    a0, a1 = int(first * sr), int((first + beats * beat) * sr)
    u = np.arange(a1 - a0) / sr
    for hz, level in zip(TONES[which], (0.16, 0.08, 0.05)):
        x[a0:a1] += level * np.sin(2 * np.pi * hz * u)
    with wave.open(path, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr)
        w.writeframes(np.repeat((x * 28000).astype("<i2"), 2).tobytes())
    return first, first + beats * beat


def tr(path, value=None, field="state"):
    p = json.dumps(path)
    if value is not None:
        js("(function(){const t=tr(%s);if(t)t.%s=%s;return 1})()" % (p, field, json.dumps(value)))
    return js("(function(){const t=tr(%s);return t?t.%s:null})()" % (p, field))


def tap(path):
    js("(function(){const t=tr(%s);if(!t)return 0;t.state=true;later(80,%s);return 1})()" % (json.dumps(path), json.dumps("tr('%s').state=false" % path)))


LOOK = """(function(){const d=n=>{const g=k=>tr('/Engine/Deck'+n+'/'+k)||{};return {song:String(g('Track/FileName').string||''),plays:!!g('PlayState').state,
pos:(g('Track/TrackPosition').unnormalized||0)/44100,len:(g('Track/TrackLength').unnormalized||0)/44100,bpm:g('CurrentBPM').unnormalized||0,own:g('OriginalBPM').unnormalized||0,
beat:g('BeatNumber').unnormalized||0,sync:String(g('SyncMode').string||''),master:!!g('DeckIsMaster').state,speed:g('Speed').value,soft:g('Speed').softValue,
loading:!!g('Track/SongLoading').state,analyzed:!!g('Track/SongAnalyzed').state}};
const am=root.scAm||{};return {now:Date.now(),decks:[%s].map(d),phase:String(am.phase||''),out:am.out||0,into:am.into||0,why:String(am.why||''),inTime:!!am.inTime,glide:!!am.glide,
plan:am.plan||null,next:am.next||null,mode:root.scContinueMode,said:root.scAmWhyShown?String(root.scAmWhy):""}})()""" % ",".join(map(str, DECKS))


class Watch(threading.Thread):
    """Looks at the decks all the time and notes with every look how much the sound card had been given."""
    def __init__(self):
        super().__init__(daemon=True)
        self.looks, self.stop, self.error = [], False, ""

    def run(self):
        while not self.stop:
            f = frames()
            try:
                v = js(LOOK)
            except RuntimeError as e:
                self.error = str(e)
                time.sleep(0.5)
                continue
            v["frames"] = (f + frames()) // 2
            self.looks.append(v)
            time.sleep(0.08)

    def last(self):
        return self.looks[-1] if self.looks else None

    def wait(self, what, seconds):
        end, seen_ = time.time() + seconds, max(0, len(self.looks) - 1)
        while time.time() < end:
            while seen_ < len(self.looks):
                if what(self.looks[seen_]):
                    return self.looks[seen_]
                seen_ += 1
            time.sleep(0.05)
        return None


def spans(looks, key="song"):
    """Which song played on which deck from when to when: [song, deck, first frame, last frame, first look, last look]."""
    out, open_ = [], {}
    for v in looks:
        for i, d in enumerate(v["decks"]):
            k = open_.get(i)
            if k and (not d["plays"] or d["song"] != k[0]):
                open_.pop(i)
                k = None
            if d["plays"] and d["song"] and not k:
                open_[i] = k = [d["song"], DECKS[i], v["frames"], v["frames"], v, v]
                out.append(k)
            elif k:
                k[3], k[5] = v["frames"], v
    return out


def heard(start, count):
    """All that the outputs play, mono. A player gives each layer an output of its own; a console mixes on its first one (loudest pair)."""
    with open(PCM, "rb") as f:
        f.seek(max(0, start) * 4 * a.channels)
        x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
    if PLAYER:
        return x[:, 0] + x[:, 2], x
    return x[:, 0], x


def echo(x, sr, kind):
    """How much each place of the sound looks like the mark of the songs of this kind."""
    m = mark(kind, sr)
    size = 1 << int(np.ceil(np.log2(len(x) + len(m))))
    f = np.fft.fft(x, size) * np.conj(np.fft.fft(m, size))
    f[size // 2 + 1:] = 0
    f[1:size // 2] *= 2
    return np.abs(np.fft.ifft(f))[:len(x) - len(m)]


def apart(x, sr, kinds, beat, start, end):
    """How far the beats of the song that goes are from those of the song that comes, in ms, one number per beat. Where each song has its beats is
    found over all of them together, so that a real difference is seen and a single noise is not; then every beat is measured where it stands out."""
    old, new = echo(x, sr, kinds[0]), echo(x, sr, kinds[1])
    a, size, n = int((start + 0.15 * (end - start)) * sr), int(beat * sr), int(0.75 * (end - start) / beat)

    def fold(e, shift=0):
        return sum((lambda w: np.minimum(w / np.median(w), 200))(e[a + shift + int(k * beat * sr):][:size]) for k in range(n))
    at = int(np.argmax(fold(new)))
    near = fold(old, at - size // 4)[:size // 2]
    d, out, w_ = int(np.argmax(near)) - size // 4, [], int(0.015 * sr)
    for k in range(n):
        i = a + at + int(k * beat * sr)
        one, two = new[i - w_:i + w_], old[i + d - w_:i + d + w_]
        if one.max() > 6 * np.median(new[i - size // 2:i + size // 2]) and two.max() > 6 * np.median(old[i - size // 2:i + size // 2]):
            out.append(1000.0 * (d + int(np.argmax(two)) - int(np.argmax(one))) / sr)
    return out


def levels(x, sr, beat, start, end):
    """The level of whole bars in the transition against the song before it and the one after it, in dB: lowest and highest."""
    win = int(4 * beat * sr)
    y = x[int(0.5 * sr):]
    rms = np.array([np.sqrt(np.mean(y[k:k + win] ** 2)) for k in range(0, len(y) - win, win // 8)])
    at = np.arange(len(rms)) * (win // 8) / sr + 0.5
    before, after = np.median(rms[at + win / sr < start]), np.median(rms[at > end + 0.3])
    inside = rms[(at > start - win / sr) & (at < end)]
    return 20 * np.log10(inside.min() / min(before, after)), 20 * np.log10(inside.max() / max(before, after))


def prepare(count=len(SONGS)):
    """The songs on the stick and in its library, analysed, in the order of their numbers; a stick that has them already is used as it is."""
    os.makedirs(STICK + "/music", exist_ok=True)
    names, ends = [], {}
    for n in range(count):
        bpm, seconds = SONGS[n % len(SONGS)]
        name = "am-%02d-%d.wav" % (n + 1, bpm)
        ends[name] = song(STICK + "/music/" + name, n, bpm, seconds)
        names.append(name)

    def rows_():
        try:
            c = sqlite3.connect("file:%s/Engine%%20Library/Database2/m.db?mode=ro" % STICK, uri=True, timeout=5)
            v = {os.path.basename(p_): (i, bool(z)) for i, p_, z in c.execute("SELECT id, path, isAnalyzed FROM Track WHERE path LIKE '%am-%'")}
            c.close()
            return v
        except sqlite3.Error:
            return {}
    # Into the library first, then from the list to a deck: by its path a deck takes a song before the library has it, and the analysis of a short one is lost.
    for name in names:
        if name not in rows_():
            js("importTrack(%s)" % json.dumps("/media/STICK/music/" + name))
            until(rows_, lambda v: name in v, 15, 0.2)
    for k in range(4 * count):
        have = rows_()
        left = [n for n in names if not have.get(n, (0, False))[1]]
        if not left:
            break
        browse()
        name, d = left[k % len(left)], DECKS[k % 2]
        if row_to(name):
            tap("/Client/Librarian/LoadToDeck%d" % d)
            until(lambda: rows_().get(name, (0, False))[1], bool, 12, 0.3)
    time.sleep(2)
    have = rows_()
    if check(all(have.get(n, (0, False))[1] for n in names), "%d songs are in the library, analysed" % count, [n for n in names if not have.get(n, (0, False))[1]]):
        open(a.out + "/stick.ok", "w").close()  # the sandbox keeps this drive for the next runs
    browse()
    shown_ = [n for n in map(os.path.basename, list_rows()) if n in names]
    check(shown_ == names, "the list stands in the order of the songs", shown_)
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    quiet_decks()
    return names, ends


def list_rows():
    """The names of the list that is shown, by its model."""
    return js("(function(){const l=find(o=>o.objectName==='Browser_TrackList')[0];if(!l)return [];const m=l.currentListModel||l.model,out=[];"
              "for(let i=0;i<m.rowCount();i++)out.push(String(m.data(m.index(i,0),283)||''));return out})()") or []


def row_to(name):
    have = [os.path.basename(p_) for p_ in list_rows()]
    if name not in have:
        return False
    js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % have.index(name))
    time.sleep(0.5)
    return True


def begin(name, d=1):
    """The song from the list on deck d, as a DJ takes it, and PLAY."""
    for _ in range(6):
        browse()
        if row_to(name):
            tap("/Client/Librarian/LoadToDeck%d" % d)
            if until(lambda: tr("/Engine/Deck%d/Track/FileName" % d, field="string"), lambda v: v == name, 8, 0.3) == name:
                break
    until(lambda: js("[tr('/Engine/Deck%d/Track/SongAnalyzed').state,!tr('/Engine/Deck%d/Track/SongLoading').state].join()" % (d, d)), lambda v: v == "true,true", 20, 0.3)
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    tr("/Engine/Deck%d/Play" % d, True)


def console():
    if PLAYER:
        return
    for d in DECKS:
        for path, field, value in (("Volume/Level", "value", 1.0), ("Fader", "value", 1.0), ("PFL", "state", False)):
            tr("/Engine/Mixer/Channel%d/%s" % (d, path), value, field)
    for path, field, value in (("Output/Volume/Level", "value", 0.7), ("CrossfaderPosition", "value", 0.5), ("Crossfader", "value", 0.5)):
        tr("/Engine/Mixer/" + path, value, field)


def mode(m):
    """0 Off, 1 Continue, 2 Auto Mix: as a finger on the row does it."""
    js("(root.scContinueChoose(%d), 1)" % m)
    return until(lambda: js("root.scContinueMode"), lambda v: v == m, 10, 0.2) == m


def quiet_decks():
    """All stand and are empty: Continue passes over a song that is on a deck."""
    for d in DECKS:
        tr("/Engine/Deck%d/Play" % d, False)
    time.sleep(0.6)
    for d in DECKS:
        js("(root.scPress('/Engine/Deck%d/Unload'), 1)" % d)
    time.sleep(1)


def hurry(v, state, most=14.0):
    """A song that has played alone for some seconds goes on shortly before its transition, so that ten songs take five minutes."""
    on = [(DECKS[i], d) for i, d in enumerate(v["decks"]) if d["plays"]]
    if v["phase"] not in ("wait", "load", "ready") or len(on) != 1 or not v["plan"]:
        state["song"] = ""
        return False
    d, x = on[0]
    if state.get("song") != x["song"]:
        state.update(song=x["song"], since=time.time(), done=False)
    to = v["plan"]["fromMs"] / 1000 - most
    if state["done"] or time.time() - state["since"] < 6 or v["plan"]["lengthMs"] / 1000 - x["len"] > 1:
        return False
    state["done"] = True
    if to > x["pos"] + 1:
        tr("/Engine/Deck%d/Track/SetSongPosition" % d, to / x["len"], "value")
    return True


# --------------------------------------------------------------------------------------------------------------------------------------------------


def tone_at(x, sr, hz):
    """The strongest tone within 4 % of hz in this piece (the tempo moves a song's tones with it)."""
    w = np.hanning(len(x))
    t = np.arange(len(x)) / sr
    return max(2 * abs(np.sum(x * w * np.exp(-2j * np.pi * f * t))) / w.sum() for f in np.linspace(hz * 0.96, hz * 1.04, 33))


def six_tones(x, sr, at, model=False):
    """The two songs' six tones in this piece by least squares: they are known to the hertz, so a piece of 30 ms is enough. Their amplitudes, or with
    model=True the fitted waves themselves, one column a tone, as functions of the frame."""
    hzs = TONES[0] + TONES[1]

    def basis(i, n):
        u = (i + np.arange(n)) / sr
        return np.column_stack([f(2 * np.pi * hz * u) for hz in hzs for f in (np.sin, np.cos)])
    c = np.linalg.lstsq(basis(at, len(x)), x, rcond=None)[0]
    if model:
        return lambda i, n: (basis(i, n) * c).reshape(n, 6, 2).sum(axis=2)
    return np.hypot(c[0::2], c[1::2])


def swap_off(x, sr, at, before, after):
    """How far from the frame `at` the basses changed hands, in ms: pieces of 30 ms that end at it or before (no kick, no mark in them) against the
    same pieces of a model in which the change (the two gates of auto_mix_eq.h, 20 ms long) ends so much later or earlier. before, after: frames
    of a quiet stretch with the old bass alone and with the new one alone."""
    n = int(0.03 * sr)
    old, new = six_tones(x[before:before + n * 4], sr, before, True), six_tones(x[after:after + n * 4], sr, after, True)
    ends = [at - int(k * 0.002 * sr) for k in range(0, 26)]
    heard_ = np.array([six_tones(x[e - n:e], sr, e - n)[[0, 3]] for e in ends])
    mids = [1, 2, 4, 5]

    def gate(t, coming):  # t: seconds after the end of the crossing
        w = np.clip(t / 0.02 + 1 if coming else -t / 0.02, 0, 1)
        return (w * (2 - w)) ** 4
    best = None
    for tau in np.arange(-0.04, 0.0401, 0.001):
        model_ = []
        for e in ends:
            i = e - n
            t = (i + np.arange(n) - at) / sr - tau
            a_, b_ = old(i, n), new(i, n)
            y = a_[:, 0] * gate(t, False) + b_[:, 3] * gate(t, True) + a_[:, mids[:2]].sum(axis=1) + b_[:, mids[2:]].sum(axis=1)
            model_.append(six_tones(y, sr, i)[[0, 3]])
        err = float(((np.array(model_) - heard_) ** 2).sum())
        if best is None or err < best[0]:
            best = (err, 1000 * tau, float(np.sqrt(err / heard_.size) / max(heard_.max(), 1e-9)))
    return best[1], best[2]


def marks_phase(x, sr, beat, kinds):
    """Where the beats stand in this recording: the offset in frames of the marks of both songs, found over all of them together."""
    e = echo(x, sr, kinds[0]) + echo(x, sr, kinds[1])
    size = int(beat * sr)
    n = len(e) // size - 1
    fold = sum(np.minimum(e[int(k * beat * sr):][:size] / np.median(e), 200) for k in range(n))
    return int(np.argmax(fold))


def low_passed(x, sr, hz=150):
    f = np.fft.rfft(x)
    f[int(hz * len(x) / sr):] = 0
    return np.fft.irfft(f, len(x))


def picture(path, rows, start, end, swap, title):
    """rows: per beat (bass, mids, highs of the song that goes, then of the one that comes), dB against the song alone."""
    from PIL import Image, ImageDraw
    w, h, left = 1000, 190, 60
    img = Image.new("RGB", (w + left + 20, 3 * h + 60), "white")
    d = ImageDraw.Draw(img)
    d.text((left, 8), title + "    red: the song that goes, blue: the song that comes; grey lines: start and end of the transition, black: the swap beat", fill="black")
    step = w / max(1, len(rows) - 1)
    for part, name in enumerate(("bass", "mids", "highs")):
        top = 30 + part * (h + 10)
        d.rectangle([left, top, left + w, top + h], outline="black")
        d.text((8, top + h // 2), name, fill="black")
        for db_ in (0, -6, -20, -40):
            y = top + 8 + (-db_) * (h - 16) / 40
            d.line([left, y, left + w, y], fill=(225, 225, 225))
            d.text((left - 28, y - 6), "%d" % db_, fill="gray")
        for k, colour in ((start, "gray"), (end, "gray"), (swap, "black")):
            d.line([left + k * step, top, left + k * step, top + h], fill=colour)
        for song_, colour in ((0, (200, 30, 30)), (1, (30, 60, 200))):
            pts = [(left + k * step, top + 8 + min(40, max(-3, -r[song_ * 3 + part])) * (h - 16) / 40) for k, r in enumerate(rows)]
            d.line(pts, fill=colour, width=2)
    img.save(path)


def eq_songs():
    """Two songs of the case eq on the drive, analysed; their names begin with zz so that the built-in test tracks stand before them."""
    out = []
    for which in (0, 1):
        name = "zz-eq-%d.wav" % (which + 1)
        tone_song(STICK + "/music/" + name, which, 120, 64)
        out.append(name)
    for name in out:
        js("importTrack(%s)" % json.dumps("/media/STICK/music/" + name))
    time.sleep(2)
    for k, name in enumerate(out):  # analysed by loading each once, each on a deck of its own
        d = DECKS[k]
        js("(load(%s,%d), 1)" % (json.dumps("/media/STICK/music/" + name), d))
        v = until(lambda: js("[!!tr('/Engine/Deck%d/Track/SongAnalyzed').state, tr('/Engine/Deck%d/OriginalBPM').unnormalized || 0]" % (d, d)),
                  lambda v: v[0] and abs(v[1] - 120) < 0.2, 40, 0.5)
        check(v[0] and abs(v[1] - 120) < 0.2, "%s is analysed" % name, v)
    time.sleep(2)
    browse()
    have = [os.path.basename(p_) for p_ in list_rows()]
    say("INFO", "the list", have)
    quiet_decks()
    return out


def read_eq(w, v_first, v_last, what, keylock, bars):
    """The transition in the recording, part by part and beat by beat."""
    sr = RATE
    beat = 60.0 / 120
    lead, tail = 8, 10  # beats before and behind it
    begin_, end_ = v_first["frames"], v_last["frames"]
    a0 = begin_ - int(lead * beat * sr)
    mono, x = heard(a0, end_ - a0 + int(tail * beat * sr))
    phase = marks_phase(mono, sr, beat, (0, 1))
    onsets = [phase + int(k * beat * sr) for k in range(int((len(mono) - phase) / (beat * sr)))]
    n = len(onsets) - 1
    raw = []
    for k in range(n):
        piece = mono[onsets[k] + int(0.24 * sr):onsets[k] + int(0.48 * sr)]
        raw.append([tone_at(piece, sr, hz) for hz in TONES[0] + TONES[1]])
    raw = np.array(raw) + 1e-9
    # the beat on which the fade began: the first one that begins with the transition
    s = int(round((begin_ - a0 - phase) / (beat * sr)))
    e = int(round((end_ - a0 - phase) / (beat * sr)))
    alone = np.r_[np.median(raw[1:max(2, s - 1), :3], axis=0), np.median(raw[min(n - 3, e + 2):, 3:], axis=0)]
    rows = 20 * np.log10(raw / alone)
    mid = s + bars * 2
    title = "%s Auto Mix Style EQ, %d bars, Key Lock %s, %s" % (a.board, bars, "on" if keylock else "off", what)
    picture("%s/eq-%s-kl%d.png" % (a.out, what.split()[0], keylock), rows.tolist(), s, e, mid, title)
    np.savez_compressed("%s/eq-%s-kl%d.npz" % (a.out, what.split()[0], keylock), mono=mono.astype("f4"), sr=sr, rows=rows, start=s, end=e, mid=mid, onsets=onsets)
    say("INFO", title + ": dB of bass/mids/highs of the song that goes | that comes, by bar from the start",
        "; ".join("bar %d: %s | %s" % (b, "/".join("%.0f" % max(-60, q) for q in rows[s + 4 * b:s + 4 * b + 4, :3].mean(axis=0)),
                                       "/".join("%.0f" % max(-60, q) for q in rows[s + 4 * b:s + 4 * b + 4, 3:].mean(axis=0))) for b in range(-1, bars + 1)))
    A, B = rows[:, :3], rows[:, 3:]
    check((A[1:s - 1] > -1.5).all() and (B[1:s - 1] < -40).all() and (B[e + 2:n] > -1.5).all() and (A[e + 2:n] < -40).all(), "%s: before it the old song alone, after it the new one" % title)
    first_high = next((k for k in range(s, n) if B[k, 2] > -12), 999)
    first_mid = next((k for k in range(s, n) if B[k, 1] > -12), 999)
    check(first_high < first_mid, "%s: the highs of the new song come in before its mids" % title, "beats %d and %d of the transition" % (first_high - s, first_mid - s))
    swap = next((k for k in range(s, n) if B[k, 0] > -3), 999)
    check(swap == mid, "%s: its bass is there from the bar line in the middle" % title, "beat %d, the middle is %d" % (swap - s, mid - s))
    check((A[mid:n, 0] < -24).all() and (B[1:mid - 1, 0] < -24).all(), "%s: the old bass is out from there, the new one out until there" % title,
          [round(float(A[mid:n, 0].max()), 1), round(float(B[1:mid - 1, 0].max()), 1)])
    check(not ((A[:, 0] > -6) & (B[:, 0] > -6)).any(), "%s: the two basses are never both above half" % title)
    check((np.maximum(A[1:n, 0], B[1:n, 0]) > -1.5).all(), "%s: never a beat without a bass" % title, round(float(np.maximum(A[1:n, 0], B[1:n, 0]).min()), 1))
    gone = next((k for k in range(mid, n) if A[k, 1] < -20), 999)
    check(gone > mid and next((k for k in range(mid, n) if A[k, 2] < -20), 999) >= gone, "%s: the old mids and highs go out after the swap, the highs last" % title)
    # When the basses cross, against the mark of that bar line.
    at = onsets[mid]
    off, misfit = swap_off(mono, sr, at, onsets[mid - 2] + int(0.3 * sr), onsets[mid + 2] + int(0.3 * sr))
    say("INFO", "%s: the basses change hands" % title, "%+.0f ms from the mark of the bar line (misfit %.1f %%)" % (off, 100 * misfit))
    check(abs(off) <= 10, "%s: on the bar line" % title, "%+.0f ms" % off)
    # the first kick of the new song, below 150 Hz, against its kicks when it plays alone (first beat of a bar, too)
    lp = low_passed(mono, sr)
    kick = lambda k: float(np.abs(lp[onsets[k]:onsets[k] + int(0.09 * sr)]).max())
    later = [kick(k) for k in range(mid, n - 1, 4) if k > e + 1]
    d_kick = 20 * np.log10(kick(mid) / np.median(later)) if later else 99
    check(abs(d_kick) < 1.0, "%s: the first kick of the new song there is whole" % title, "%+.2f dB beside its kicks alone" % d_kick)
    low, high = levels(mono, sr, beat, (begin_ - a0) / sr, (end_ - a0) / sr)
    top = float(np.abs(x[:, :4] if PLAYER else x[:, :2]).max())
    check(low > -1.6 and high < 1.6 and top < 0.999, "%s: no hole, no bump, nothing cut off" % title, "%.2f to %+.2f dB, loudest sample %.3f" % (low, high, top))


def run_eq(what, first, keylock, bars):
    """One transition from `first` with the style EQ; returns the looks at its beginning and end."""
    quiet_decks()
    console()
    for d in DECKS:
        tr("/Engine/Deck%d/Track/KeyLock" % d, keylock)
    w = Watch()
    w.start()
    begin(first, 1)
    for d in DECKS:
        tr("/Engine/Deck%d/Track/KeyLock" % d, keylock)
    time.sleep(2)
    v = w.wait(lambda v: v["plan"] and v["decks"][0]["plays"], 20)
    if v:
        tr("/Engine/Deck1/Track/SetSongPosition", max(0.0, (v["plan"]["fromMs"] / 1000 - 14) / v["decks"][0]["len"]), "value")
    v = w.wait(lambda v: v["phase"] == "mix", 60)
    one = v
    end = w.wait(lambda q: q["phase"] in ("close", "wait") and one and q["now"] > one["now"] + 1000, bars * 2 + 30) if v else None
    time.sleep(7)
    w.stop = True
    last = [q for q in w.looks if q["phase"] == "mix"]
    say("INFO", "%s, Key Lock %d: the transition" % (what, keylock), one and ["in time", one["inTime"], "Key Lock", [bool(tr("/Engine/Deck%d/Track/KeyLock" % d)) for d in (1, 2)], "why", one["why"]])
    if not check(v and end and one["inTime"] and last, "%s, Key Lock %d: a transition on the beat runs" % (what, keylock), (w.last() or {}).get("why")):
        return None
    ms = one["plan"]["toMs"] - one["plan"]["fromMs"]
    return one, dict(one, frames=one["frames"] + int(ms / 1000 * RATE)), w


def case_eq(names, ends):
    check(mode(2), "Auto Mix is chosen")
    bars = int(os.environ.get("AM_BARS", "8"))
    for q in ("autoMixSync=1", "autoMixStyle=eq", "autoMixBars=%d" % bars, "autoMixReturn=0"):
        ui(q)
    two = eq_songs()
    for keylock in [int(k) for k in os.environ.get("AM_KEYLOCK", "0 1").split()]:
        r = run_eq("tones", two[0], bool(keylock), bars)
        if r:
            read_eq(r[2], r[0], r[1], "tones", keylock, bars)
    quiet_decks()


def case_eqstems(names, ends):
    """A track with its Stems, the bass Stem out, goes; a song comes in. What the hook gets and what comes out."""
    check(mode(0), "Auto Mix off while the Stems are made")
    if not stemmed_deck():
        return
    built_in = str(tr("/Engine/Deck1/Track/FileName", field="string"))
    quiet_decks()
    two = eq_songs()
    check(mode(2), "Auto Mix is chosen")
    for q in ("autoMixSync=1", "autoMixStyle=eq", "autoMixBars=4", "autoMixReturn=0"):
        ui(q)
    quiet_decks()
    console()
    w = Watch()
    w.start()
    begin(built_in, 1)
    browse()
    row_to(two[0])  # NextTrack takes the song the browser stands on
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    v = until(lambda: js("deck(1)"), lambda v: v["loaded"], 10, 0.3)
    say("INFO", "goes", [built_in, v.get("stemmed"), v.get("bpm")])
    time.sleep(2)
    pads_mode("STEMS")  # the bass out as a DJ does it: the third pad of the Stems pad mode
    press(3)
    heard_ = until(lambda: js("parts()"), lambda v: v == [True, True, False, True], 8, 0.3)
    check(heard_ == [True, True, False, True], "the bass Stem is out on the deck that plays", heard_)
    v = w.wait(lambda v: v["plan"] and v["decks"][0]["plays"], 20)
    if v:
        tr("/Engine/Deck1/Track/SetSongPosition", max(0.0, (v["plan"]["fromMs"] / 1000 - 8) / v["decks"][0]["len"]), "value")
    one = w.wait(lambda v: v["phase"] == "mix", 60)
    time.sleep(14)
    w.stop = True
    if check(one and one["inTime"], "from a track with its Stems, one part out: a transition on the beat", (w.last() or {}).get("why")):
        sr = RATE
        ms = one["plan"]["toMs"] - one["plan"]["fromMs"]
        a0 = one["frames"] - 4 * sr
        mono, x = heard(a0, int(ms / 1000 * sr) + 9 * sr)
        span = (4.0, 4.0 + ms / 1000)
        level_ = lambda t, hz: round(20 * np.log10(tone_at(mono[int(t * sr):int((t + 0.4) * sr)], sr, hz) + 1e-9))
        times = (1.0, 2.5, span[0] + 1.0)  # before the transition and at its start: the new song's bass (95 Hz) is not there yet
        say("INFO", "the built-in track's bass (100 Hz, out), melody (523 Hz) and voice (1400 Hz) before and at the start", [[level_(t, hz) for hz in (100.0, 523.0, 1400.0)] for t in times])
        check(all(level_(t, 100.0) < level_(t, 523.0) - 20 for t in times), "the part that is out stays out, before the transition and in it", [level_(t, 100.0) for t in times])
        mid = span[0] + ms / 2000
        say("INFO", "the new song's bass (95 Hz) and mids (700 Hz) in the last bar before the middle, after it, and at the end",
            [[level_(t, hz) for hz in (95.0, 700.0)] for t in (mid - 1.0, mid + 0.6, span[1] + 1.0)])
        # Over a whole bar: a short window says 2 to 3 dB more or less with where the kick falls in it.
        bar_ = lambda t: round(20 * np.log10(tone_at(mono[int(t * sr):int((t + 2.0) * sr)], sr, 95.0) + 1e-9), 1)
        got = [bar_(mid + 0.5), bar_(span[1] + 0.5)]
        check(level_(mid - 1.0, 95.0) < level_(span[1] + 1.0, 95.0) - 24 and abs(got[0] - got[1]) <= 1, "the new song's bass comes in the middle, whole", got)
        check(float(np.abs(x[:, :4] if PLAYER else x[:, :2]).max()) < 0.999, "nothing cut off")
        np.savez_compressed("%s/eqstems.npz" % a.out, mono=mono.astype("f4"), sr=sr, span=span)
    quiet_decks()


def case_watch(names, ends):
    """What the official Continue does. INFO lines: they are for the plan, nothing is judged."""
    mode(1)
    w = Watch()
    w.start()
    begin(names[0])
    # 6 s before its end, twice; before the second end the DJ scrolls in the list
    for k in range(3):
        d0 = w.wait(lambda v: any(x["plays"] and x["len"] > 0 for x in v["decks"]), 20)
        tr("/Engine/Deck1/Track/SetSongPosition", 1 - 6.0 / d0["decks"][0]["len"], "value")
        if k == 1:
            browse()
            time.sleep(0.5)
            row_to(names[7])
            js("(tr('/GUI/ShowBrowseView').state = false, 1)")
            say("INFO", "the browser stands on", names[7])
        if k == 2:
            browse()
            row_to(names[-1])
            tap("/Client/Librarian/LoadToDeck1")
            time.sleep(6)
            tr("/Engine/Deck1/Play", True)
            time.sleep(1)
            tr("/Engine/Deck1/Track/SetSongPosition", 0.93, "value")
        old = w.last()["decks"][0]["song"]
        gone = w.wait(lambda v: v["decks"][0]["song"] != old and v["decks"][0]["plays"], 25)
        looks = [v for v in w.looks if v["decks"][0]["song"] == old and v["decks"][0]["plays"]]
        end = looks[-1] if looks else None
        say("INFO", "after %s" % old, "%s, %s ms after the last look at the old one (%.2f of %.2f s)" % (gone["decks"][0]["song"] if gone else "nothing",
            gone["now"] - end["now"] if gone and end else "-", end["decks"][0]["pos"] if end else 0, end["decks"][0]["len"] if end else 0))
        time.sleep(2)
    begin(names[-1])
    d0 = w.wait(lambda v: v["decks"][0]["plays"] and v["decks"][0]["song"] == names[-1], 20)
    tr("/Engine/Deck1/Track/SetSongPosition", 1 - 6.0 / d0["decks"][0]["len"], "value")
    gone = w.wait(lambda v: v["decks"][0]["song"] != names[-1] and v["decks"][0]["plays"], 12)
    say("INFO", "after the last song of the list", gone["decks"][0]["song"] if gone else "nothing")
    # NextTrack on the other deck while this one plays
    on = w.last()["decks"][0]["song"]
    tap("/Engine/Deck2/Track/NextTrack")
    time.sleep(6)
    v = w.last()
    say("INFO", "NextTrack on deck 2 while deck 1 plays %s" % on, "%s, plays %s" % (v["decks"][1]["song"], v["decks"][1]["plays"]))
    tap("/Engine/Deck2/Track/NextTrack")
    time.sleep(6)
    say("INFO", "and once more", w.last()["decks"][1]["song"])
    w.stop = True
    quiet_decks()


def transitions(looks):
    """[(song that goes, its deck, song that comes, its deck, first look, last look with both)]"""
    out, was = [], None
    for v in looks:
        on = v["phase"] == "mix"
        if on and not was:
            was = [v, v]
        elif on:
            was[1] = v
        elif was:
            out.append(was)
            was = None
    return out


def judge(names, ends, looks, mixes):
    sr = RATE
    order = []
    for k in spans(looks):
        if not order or order[-1] != k[0]:
            order.append(k[0])
    check(order == names[:len(order)] and len(order) == len(names), "every song of the list once, in its order", order if order != names else "")
    most_apart, lows, highs, tops = [], [], [], []
    for one, two in mixes:
        i, j = DECKS.index(one["out"]), DECKS.index(one["into"])
        s_out, s_in = one["decks"][i]["song"], one["decks"][j]["song"]
        what = "%s to %s" % (s_out, s_in)
        begin_, end_ = one["frames"], two["frames"]
        mono, x = heard(begin_ - 4 * sr, end_ - begin_ + 8 * sr)
        tops.append(float(np.abs(x[:, :4] if PLAYER else x[:, :2]).max()))
        kinds = names.index(s_out) % 2, names.index(s_in) % 2
        span = (4.0, 4.0 + (end_ - begin_) / sr)
        beat = 60.0 / max(60, two["decks"][j]["bpm"] or 120)
        np.savez_compressed("%s/mix-%s-%s.npz" % (a.out, s_out[3:5], s_in[3:5]), x=mono.astype("f4"), sr=sr, kinds=kinds, span=span, beat=beat, in_time=one["inTime"])
        if one["inTime"] and kinds[0] != kinds[1]:
            off = apart(mono, sr, kinds, beat, *span)
            worst = max(map(abs, off)) if off else 999
            most_apart.append(worst)
            check(len(off) >= 4 and worst < 5, "%s: the beats fall together" % what, "%d beats, %.2f ms at the most" % (len(off), worst))
        low, high = levels(mono, sr, beat, *span)
        lows.append(low), highs.append(high)
        check(low > -1.6 and high < 1.6, "%s: no hole and no bump" % what, "%.2f to %+.2f dB, %.1f s, in time %s" % (low, high, (end_ - begin_) / sr, one["inTime"]))
        # it ends with the sound of the old song
        gone = two["decks"][i]["pos"]
        check(abs(gone - ends[s_out][1]) < 60 / 87 * 4 + 0.3, "%s: over with the sound of the old one" % what, "at %.2f s, the sound ends at %.2f s, the file at %.2f s" % (gone, ends[s_out][1], two["decks"][i]["len"]))
    if mixes:
        say("INFO", "%d transitions" % len(mixes), "beats %.2f ms apart at the most, level %.2f to %+.2f dB, loudest sample %.3f" % (max(most_apart or [0]), min(lows), max(highs), max(tops)))
        check(max(tops) < 0.999, "no sample is cut off", "%.3f" % max(tops))


def case_list(names, ends, keep=True):
    check(mode(2), "Auto Mix is chosen")
    for q in ("autoMixSync=1", "autoMixBars=%s" % os.environ.get("AM_BARS", "4"), "autoMixReturn=1"):
        ui(q)
    time.sleep(1)
    w = Watch()
    w.start()
    begin(names[0])
    t0 = time.time()
    last, state, end = None, {}, t0 + sum(x for _, x in (SONGS * 9)[:len(names)]) + 120
    while time.time() < end:
        v = w.last()
        if v:
            on = [d["song"] for d in v["decks"] if d["plays"]]
            last = last or (v if names[-1] in on else None)
            if last and names[-1] not in on:  # the end of the list: the same as with Continue (case watch), it begins again
                break
            if not SLOWLY and names[0] not in on and names[1] not in on:  # the first two are heard to the end: one full way back to the own tempo
                hurry(v, state)
        time.sleep(0.1)
    check(last, "the last song plays", "" if last else (w.last() or {}).get("why"))
    time.sleep(3)
    w.stop = True
    looks = w.looks
    say("INFO", "the list took", "%.0f s, %d looks" % (time.time() - t0, len(looks)))
    v = looks[-1]
    say("INFO", "after the last song", [(d["song"], d["plays"]) for d in v["decks"]])
    first = next((k for k, v in enumerate(looks) if any(d["plays"] and d["song"] == names[-1] for d in v["decks"])), len(looks) - 1)
    # In a list of two songs the first one still plays while the last one comes in: the list has begun again only when it comes back after it had gone.
    has_first = lambda k: any(d["plays"] and d["song"] == names[0] for d in looks[k]["decks"])
    gone = next((k for k in range(first, len(looks)) if not has_first(k)), len(looks))
    end = next((k for k in range(gone, len(looks)) if has_first(k)), len(looks))
    mixes = [m for m in transitions(looks[:end])]
    with open(a.out + "/looks.json", "w") as f:
        json.dump(looks, f)
    judge(names, ends, looks[:end], mixes[:len(names) - 1])
    check(len(mixes) >= len(names) - 1, "a transition between every two songs", "%d of %d" % (len(mixes), len(names) - 1))
    speeds = [d["speed"] for v in looks[-5:] for d in v["decks"] if d["plays"]]
    say("INFO", "Speed of what plays now", speeds[:1])
    quiet_decks()


def case_tempo(names, ends):
    pref = "/Client/Preferences/Profile/Application/SyncMode"
    was = tr(pref, field="index")
    kinds_ = js("Array.from(tr(%s).entries||[])" % json.dumps(pref))
    say("INFO", "Sync Mode", [tr(pref, field="string"), kinds_])
    check(mode(2), "Auto Mix is chosen")
    three = names[5:8]  # 116, 120 and 124: within reach of each other also when a song is cut short before its own tempo is back
    for q in ("autoMixSync=1", "autoMixBars=4", "autoMixReturn=1"):
        ui(q)
    for index in [kinds_.index(k) for k in ("Tempo", "Bar")]:
        tr(pref, index, "index")
        time.sleep(1)
        w = Watch()
        w.start()
        begin(three[0])
        state, end = {}, time.time() + 200
        while time.time() < end:
            v = w.last()
            if v and v["phase"] == "wait" and any(d["plays"] and d["song"] == three[2] for d in v["decks"]):
                break
            if v:
                hurry(v, state)
            time.sleep(0.1)
        time.sleep(3)
        w.stop = True
        mixes = transitions(w.looks)
        check(len(mixes) == 2 and all(m[0]["inTime"] for m in mixes), "Sync Mode %s: two transitions in time" % kinds_[index], [(m[0]["inTime"], m[0]["why"]) for m in mixes])
        judge(three, ends, w.looks, mixes)
        check(tr(pref, field="index") == index, "Sync Mode %s: the setting is what it was" % kinds_[index], tr(pref, field="index"))
        quiet_decks()
    tr(pref, was, "index")


def case_prepared(names, ends):
    """The song that is ready on the free deck is the next one, from where the DJ has left it: first one that they take from the list themselves,
    then our own next one, moved by hand."""
    check(mode(2), "Auto Mix is chosen")
    for q in ("autoMixSync=1", "autoMixBars=4", "autoMixReturn=1"):
        ui(q)
    place = 20.2  # seconds into the song that comes in
    for what, first, theirs, then in (("the DJ's own song", names[6], names[5], names[7]), ("our next song, moved by hand", names[6], names[7], None)):
        time.sleep(1)
        w = Watch()
        w.start()
        begin(first)
        deck2 = lambda: (w.last() or {"decks": [{}, {}]})["decks"][1]
        if then:
            browse()
            if row_to(theirs):
                tap("/Client/Librarian/LoadToDeck2")
        else:
            until(lambda: (w.last() or {}).get("phase"), lambda v: v == "ready", 60, 0.3)
        until(lambda: deck2().get("song") == theirs and not deck2().get("loading") and deck2().get("analyzed"), bool, 30, 0.3)
        js("(tr('/GUI/ShowBrowseView').state = false, 1)")
        time.sleep(2)
        js("(tr('/Engine/Deck2/Track/SetSongPosition').value = %f, 1)" % (place / deck2()["len"]))
        time.sleep(1)
        check(deck2().get("song") == theirs and abs(deck2().get("pos", 0) - place) < 0.3, "%s: it is on deck 2 at %s s" % (what, place), [deck2().get("song"), deck2().get("pos")])
        time.sleep(9)  # hands off
        state, end = {}, time.time() + 160
        need = 2 if then else 1
        while time.time() < end:
            v = w.last()
            if v and v["phase"] == "wait" and len(transitions(w.looks)) >= need:
                break
            if v:
                hurry(v, state)
            time.sleep(0.1)
        time.sleep(2)
        w.stop = True
        mixes = transitions(w.looks)
        with open(a.out + "/looks-prepared-%d.json" % (1 if then else 2), "w") as f:
            json.dump(w.looks, f)
        if not check(mixes, "%s: there is a transition" % what, (w.last() or {}).get("why")):
            quiet_decks()
            continue
        one, two = mixes[0]
        x = one["decks"][1]
        bpm = SONGS[names.index(theirs)][0]
        beat = 60.0 / bpm
        on = 0.25 + np.ceil((place - 0.04 - 0.25) / beat) * beat  # the first beat at the place or behind it
        check(one["into"] == 2 and x["song"] == theirs and one["inTime"], "%s: it comes in, in time" % what, [one["into"], x["song"], one["inTime"], one["why"]])
        check(-0.1 < x["pos"] - on < 1.5, "%s: from where it was left" % what, "at %.2f s with the first look, the beat behind the place is at %.2f s" % (x["pos"], on))
        check(all(v["decks"][1]["song"] == theirs for v in w.looks[w.looks.index(one):w.looks.index(two)]), "%s: nothing is loaded over it" % what)
        mono, _ = heard(one["frames"] - 4 * RATE, two["frames"] - one["frames"] + 8 * RATE)
        kinds = names.index(first) % 2, names.index(theirs) % 2
        if kinds[0] != kinds[1]:
            heard_beat = 60.0 / max(60, two["decks"][1]["bpm"] or bpm)  # at the tempo both run at
            off = apart(mono, RATE, kinds, heard_beat, 4.0, 4.0 + (two["frames"] - one["frames"]) / RATE)
            worst = max(map(abs, off)) if off else 999
            check(len(off) >= 4 and worst < 5, "%s: the beats fall together" % what, "%d beats, %.2f ms at the most" % (len(off), worst))
        if then:
            after = mixes[1][0] if len(mixes) > 1 else None
            got = after["decks"][DECKS.index(after["into"])]["song"] if after else None
            check(got == then, "%s: the list goes on behind it" % what, got)
        quiet_decks()
        for d_ in DECKS:  # no SYNC and no tempo of this round in the next one
            js("(root.scPress('/Engine/Deck%d/UnSync'), 1)" % d_)
            tr("/Engine/Deck%d/Speed" % d_, 0.5, "value")


def case_light(names, ends):
    """Auto Mix Style EQ Light: the fade, with 6 dB off the bass of the song that does not have it; read from the recording, with Key Lock on."""
    check(mode(2), "Auto Mix is chosen")
    bars = int(os.environ.get("AM_BARS", "8"))
    for q in ("autoMixSync=1", "autoMixStyle=light", "autoMixBars=%d" % bars, "autoMixReturn=0"):
        ui(q)
    two = eq_songs()
    r = run_eq("tones", two[0], True, bars)
    if r:
        sr, beat = RATE, 0.5
        a0 = r[0]["frames"] - 8 * int(beat * sr)
        mono, _ = heard(a0, r[1]["frames"] - a0 + 12 * int(beat * sr))
        phase = marks_phase(mono, sr, beat, (0, 1))
        onsets = [phase + int(k * beat * sr) for k in range(int((len(mono) - phase) / (beat * sr)) - 1)]
        raw = np.array([[tone_at(mono[i + int(0.24 * sr):i + int(0.48 * sr)], sr, hz) for hz in TONES[0] + TONES[1]] for i in onsets]) + 1e-9
        s, e = (int(round((v["frames"] - a0 - phase) / (beat * sr))) for v in (r[0], r[1]))
        alone = np.r_[np.median(raw[1:max(2, s - 1), :3], axis=0), np.median(raw[e + 2:, 3:], axis=0)]
        rows = 20 * np.log10(raw / alone)
        mid = s + bars * 2
        before, after = slice(s + (mid - s) // 2, mid - 1), slice(mid + 1, mid + (e - mid) // 2)
        old, new = rows[:, 0] - rows[:, 1], rows[:, 3] - rows[:, 4]  # each song's bass beside its mids
        got = [float(np.median(v[p])) for v in (old, new) for p in (before, after)]
        say("INFO", "EQ Light, %d bars: each bass beside its mids, before and after the middle: old %.1f, %.1f dB; new %.1f, %.1f dB" % ((bars,) + tuple(got)))
        check(abs(got[0]) < 1 and abs(got[1] + 6) < 1, "EQ Light: the old song's bass is whole until the middle and 6 dB down after it", got[:2])
        check(abs(got[2] + 6) < 1 and abs(got[3]) < 1, "EQ Light: the new song's bass is 6 dB down until the middle and whole after it", got[2:])
        win = int(4 * beat * sr)
        rms = lambda k: float(np.sqrt(np.mean(mono[onsets[k]:onsets[k] + win] ** 2)))
        one, two_ = float(np.median([rms(k) for k in range(1, s - 4)])), float(np.median([rms(k) for k in range(e + 1, len(onsets) - 4)]))
        inside = [rms(k) for k in range(s, e - 3)]
        low, high = 20 * np.log10(min(inside) / min(one, two_)), 20 * np.log10(max(inside) / max(one, two_))
        check(low > -1.6 and high < 1.2, "EQ Light: a bar stays beside one song alone", "%.2f to %+.2f dB" % (low, high))
        np.savez_compressed("%s/light.npz" % a.out, mono=mono.astype("f4"), sr=sr, rows=rows, start=s, end=e, mid=mid)
    quiet_decks()


def case_range(names, ends):
    """Auto Mix Range (#590): 100 and 126 BPM, which a deck's 8 % never reach. As the Deck, ±50 %, and ±50 % with Back to Own BPM off."""
    pair = []
    for n, bpm in ((30, 100), (31, 126)):
        name = "am-%d-%d.wav" % (n, bpm)
        pair.append(name)
        song(STICK + "/music/" + name, n, bpm, 75)
        js("importTrack(%s)" % json.dumps("/media/STICK/music/" + name))
    time.sleep(4)
    for name, d in zip(pair, (1, 2)):
        browse()
        if row_to(name):
            tap("/Client/Librarian/LoadToDeck%d" % d)
        until(lambda: tr("/Engine/Deck%d/OriginalBPM" % d, field="unnormalized"), lambda v: v, 40, 0.5)
        time.sleep(3)
    say("INFO", "the two songs", [tr("/Engine/Deck%d/OriginalBPM" % d, field="unnormalized") for d in (1, 2)])
    quiet_decks()
    check(mode(2), "Auto Mix is chosen")
    look = lambda: js("[String(tr('/Engine/Deck2/SpeedRange').string),tr('/Engine/Deck2/Speed').value,tr('/Engine/Deck2/CurrentBPM').unnormalized]")
    for what, asked in (("As the Deck", "autoMixRange=deck&autoMixReturn=1&autoMixReturnBars=8"), ("±50 %", "autoMixRange=50&autoMixReturn=1&autoMixReturnBars=8"),
                        ("±50 %, way back off", "autoMixRange=50&autoMixReturn=0")):
        for q in ("autoMixSync=1", "autoMixStyle=fade", "autoMixBars=4"):
            ui(q)
        ui(asked)
        for d in DECKS:
            js("(root.scPress('/Engine/Deck%d/UnSync'), 1)" % d)
            tr("/Engine/Deck%d/Speed" % d, 0.5, "value")
        time.sleep(1)
        w = Watch()
        w.start()
        begin(pair[0])
        browse()
        if row_to(pair[1]):
            tap("/Client/Librarian/LoadToDeck2")
        until(lambda: tr("/Engine/Deck2/Track/SongAnalyzed") and tr("/Engine/Deck2/OriginalBPM", field="unnormalized"), lambda v: v, 30, 0.3)
        js("(tr('/GUI/ShowBrowseView').state = false, 1)")
        time.sleep(1)
        tr("/Engine/Deck2/Speed", 0.7, "value")  # the DJ's own pitch on the deck that comes in, +3.2 %
        time.sleep(9)
        was = look()
        state, seen, end = {}, [], time.time() + 150
        while time.time() < end:
            v = w.last()
            if v:
                seen.append((v["phase"], v["glide"]) + tuple(look()))
                done = v["phase"] not in ("mix", "close") and len(transitions(w.looks)) >= 1
                if done and (what != "±50 %" or not v["glide"] and seen[-1][2] == "8"):
                    break
                hurry(v, state)
            time.sleep(0.1)
        time.sleep(1)
        after = look()
        w.stop = True
        mixes = transitions(w.looks)
        with open(a.out + "/range-%d.json" % len(what), "w") as f:
            json.dump({"was": was, "after": after, "seen": seen}, f)
        if not check(mixes, "Range %s: there is a transition" % what, (w.last() or {}).get("why")):
            quiet_decks()
            continue
        one, two = mixes[0]
        mixed = [q for q in seen if q[0] == "mix"]
        say("INFO", "Range %s: deck 2 before, in the mix, after (range, Speed, BPM)" % what, [was, mixed[len(mixed) // 2][2:] if mixed else None, after])
        if what == "As the Deck":
            check(not one["inTime"] and mixed and all(q[2] == "8" for q in mixed) and after[0] == "8", "Range %s: a plain fade, the deck's range untouched" % what, [one["inTime"], after])
        else:
            check(one["inTime"] and mixed and all(q[2] == "50" and abs(q[4] - 100) < 0.3 for q in mixed), "Range %s: in time, at 100 BPM in a range of 50" % what,
                  [one["inTime"], one["why"], mixed[-1][2:] if mixed else None])
            mono, _ = heard(one["frames"] - 4 * RATE, two["frames"] - one["frames"] + 8 * RATE)
            off = apart(mono, RATE, (0, 1), 60.0 / 100, 4.0, 4.0 + (two["frames"] - one["frames"]) / RATE)
            worst = max(map(abs, off)) if off else 999
            check(len(off) >= 4 and worst < 5, "Range %s: the recorded beats fall together" % what, "%d beats, %.2f ms at the most" % (len(off), worst))
        if what == "±50 %":
            first = next((k for k, q in enumerate(seen) if q[0] == "mix"), 0)
            upto = next((k for k in range(first, len(seen)) if seen[k][2] == "8"), len(seen) - 1)
            back = [q[4] for q in seen[first:upto + 1]]  # from the mix to the range that is theirs again
            step = max((abs(b - a_) for a_, b in zip(back, back[1:])), default=999)
            check(len(back) > 20 and step < 1.5, "Range %s: the way back without a jump" % what, "%d looks, %.2f BPM from one to the next at the most" % (len(back), step))
            check(after[0] == "8" and abs(after[2] - 126) < 0.1 and abs(after[1] - 0.5) < 0.001, "Range %s: the deck has its own range again, at its own tempo" % what, after)
        if what == "±50 %, way back off":
            check(after[0] == "50" and abs(after[2] - 100) < 0.3, "Range %s: the tempo stays, and the wide range with it" % what, after)
            tr("/Engine/Deck2/Play", False)
            time.sleep(1)
            js("(root.scPress('/Engine/Deck2/Unload'), 1)")
            time.sleep(3)
            gone = look()
            check(gone[0] == "8" and abs(gone[1] - 0.7) < 0.002, "Range %s: emptied, it has its own range and the DJ's pitch again" % what, gone)
        quiet_decks()
    for d in DECKS:
        tr("/Engine/Deck%d/Speed" % d, 0.5, "value")


def case_back(names, ends):
    check(mode(2), "Auto Mix is chosen")
    for bars, pair in ((4, names[1:3]), (8, names[1:3]), (16, names[1:3]), (4, [names[8], names[9]])):
        for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=%d" % bars):
            ui(q)
        time.sleep(1)
        what = "%s to %s, %d bars" % (pair[0], pair[1], bars)
        w = Watch()
        w.start()
        begin(pair[0])
        state, end, went = {}, time.time() + 170, None
        while time.time() < end and not went:
            v = w.last()
            if v:
                state["mixed"] = state.get("mixed") or v["phase"] in ("mix", "close")
                if not state["mixed"]:  # only the first song goes on to its end: the next transition would take the tempo over
                    hurry(v, state)
                went = next((k for k in range(1, len(w.looks)) if w.looks[k - 1]["glide"] and not w.looks[k]["glide"]), None)
            time.sleep(0.1)
        time.sleep(1)
        w.stop = True
        if not check(went, "%s: the tempo came back" % what, "" if went else (w.last() or {}).get("why")):
            quiet_decks()
            continue
        looks = w.looks[:went + 1]
        i = next((k for k, d in enumerate(looks[-1]["decks"]) if d["song"] == pair[1] and d["plays"]), None)
        if not check(i is not None, "%s: the new song plays when the way back ends" % what, "" if i is not None else
                     [(went - k, q["phase"], q["why"], q["glide"], [(d["song"][3:8], d["plays"], round(d["pos"], 1)) for d in q["decks"][:2]]) for k, q in list(enumerate(looks))[-30::3] + [(0, looks[0])]]):
            quiet_decks()
            continue
        way = [(v["now"], v["decks"][i]) for v in looks if v["decks"][i]["song"] == pair[1]]
        first = max(k for k, (_, d) in enumerate(way) if abs(d["speed"] - way[-1][1]["speed"]) > 0 and d["sync"] != "Off") if any(d["sync"] != "Off" for _, d in way) else 0
        moves = [k for k in range(first + 1, len(way)) if way[k][1]["speed"] != way[k - 1][1]["speed"]]
        beats = sum((way[k][0] - way[k - 1][0]) * (way[k][1]["bpm"] + way[k - 1][1]["bpm"]) / 2 / 60000 for k in range(moves[0], moves[-1] + 1))  # BeatNumber counts within a bar
        step = max(abs(way[k][1]["bpm"] / way[k - 1][1]["bpm"] - 1) * 100 for k in moves)
        say("INFO", what, "%.2f BPM to %.2f, own %.2f, %.1f beats, %.1f s, largest step between two looks %.3f %%" % (way[moves[0] - 1][1]["bpm"], way[-1][1]["bpm"], way[-1][1]["own"], beats, (way[moves[-1]][0] - way[moves[0]][0]) / 1000, step))
        check(abs(beats - 4 * bars) <= max(1.5, bars * 0.1), "%s: that many bars" % what, "%.1f beats" % beats)
        check(way[-1][1]["speed"] == 0.5 and abs(way[-1][1]["bpm"] - way[-1][1]["own"]) < 0.02, "%s: exactly its own tempo" % what, "%.3f of %.3f" % (way[-1][1]["bpm"], way[-1][1]["own"]))
        quiet_decks()


def case_before(names, ends):
    """A set by hand on a unit with two decks (#590): a song on deck 1, then one on deck 2, deck 1 stopped with its song still on it. Now Auto Mix is chosen."""
    mode(0)
    for q in ("autoMixSync=1", "autoMixBars=4", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    begin(names[0], 1)  # 72 s long
    time.sleep(63)
    begin(names[4], 2)
    time.sleep(1.5)
    tr("/Engine/Deck1/Play", False)
    time.sleep(1)
    say("INFO", "before Auto Mix is chosen", js("[1,2].map(d=>String(tr('/Engine/Deck'+d+'/Track/FileName').string)+' '+tr('/Engine/Deck'+d+'/PlayState').state)"))
    check(mode(2), "Auto Mix is chosen")
    w = Watch()
    w.start()
    mix = w.wait(lambda v: v["phase"] == "mix", 75)
    check(mix and mix["into"] == 1 and mix["decks"][0]["song"] == names[5], "the next song comes in on the deck of the song that was played before",
          (mix or w.last())["decks"] if not mix or mix["into"] != 1 else "%s, in time %s" % (mix["decks"][0]["song"], mix["inTime"]))
    w.stop = True
    quiet_decks()


def case_lit(names, ends):
    check(mode(2), "Auto Mix is chosen")
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    three = names[5:8]  # 116, 120 and 124
    w = Watch()
    w.start()
    begin(three[0])
    for d in DECKS:
        if tr("/Engine/Deck%d/SyncMode" % d, field="string") == "Off":
            tap("/Engine/Deck%d/Sync" % d)
    time.sleep(1)
    lit = [d for d in DECKS if tr("/Engine/Deck%d/SyncMode" % d, field="string") != "Off"]  # Engine lights it on a deck with a song only
    say("INFO", "SYNC is lit before the first transition on deck", lit)
    state, end = {}, time.time() + 240
    while time.time() < end:
        v = w.last()
        if v and v["phase"] in ("wait", "load", "ready") and not v["glide"] and any(d["plays"] and d["song"] == three[2] and d["pos"] > 25 for d in v["decks"]):
            break
        # The DJ moves the song that plays by its waveform to shortly before its transition, once the next one stands ready; the second time while the tempo goes back.
        on = [d for d in v["decks"] if d["plays"]] if v else []
        if v and v["phase"] == "ready" and v["plan"] and len(on) == 1 and on[0]["song"] != three[2] and state.get("song") != on[0]["song"]:
            state["glides"] = state.get("glides", 0) + v["glide"]
            if on[0]["song"] == three[0] or state["glides"] > 15:
                state.update(song=on[0]["song"], glides=0)
                tr("/Engine/Deck%d/Track/SetSongPosition" % DECKS[v["decks"].index(on[0])], (v["plan"]["fromMs"] / 1000 - 14.37) / on[0]["len"], "value")
        time.sleep(0.1)
    w.stop = True
    looks, ways = w.looks, []
    mixes = transitions(looks)
    check(len(mixes) == 2 and all(m[0]["inTime"] for m in mixes), "SYNC lit: two transitions in time", [(m[0]["inTime"], m[0]["why"]) for m in mixes])
    for one, two in mixes:
        i, j, beside = DECKS.index(one["out"]), DECKS.index(one["into"]), []
        for v in looks[looks.index(one) + 6:looks.index(two)]:  # the first half second is Engine's to find the beat
            if v["decks"][i]["plays"] and v["decks"][j]["plays"]:
                x = (v["decks"][j]["beat"] - v["decks"][i]["beat"]) % 1.0
                beside.append(round(x - 1 if x > 0.5 else x, 3))
        check(len(beside) > 10 and max(map(abs, beside)) < 0.04, "SYNC lit: %s lies on the beat of %s" % (one["decks"][j]["song"], one["decks"][i]["song"]), beside[:3] + beside[-3:])
    for song_ in three[1:]:
        alone = [(d["bpm"], d["own"], d["sync"], d["speed"], i + 1) for v in looks for i, d in enumerate(v["decks"]) if d["song"] == song_ and d["plays"] and sum(x["plays"] for x in v["decks"]) == 1]
        say("INFO", "%s, alone: first and last look" % song_, [alone[0], alone[-1]] if alone else "")
        check(alone and abs(alone[-1][0] - alone[-1][1]) < 0.02, "SYNC lit: %s is back at its own tempo" % song_, alone[-1] if alone else "")
        check(alone and (alone[-1][2] != "Off") == (alone[-1][4] in lit), "SYNC is as the DJ has left it on %s" % song_, alone[-1] if alone else "")
        ways.append(alone[-1][4] in lit if alone else None)
    check(True in ways, "one of them came in on a deck with SYNC lit", ways)
    quiet_decks()
    for d in DECKS:
        if tr("/Engine/Deck%d/SyncMode" % d, field="string") != "Off":
            tap("/Engine/Deck%d/UnSync" % d)


def case_starts(names, ends):
    """PLAY on a deck with SYNC, as Auto Mix presses it: how do its beats lie beside those of the deck that plays? AM_STARTS times each: with SYNC lit all the
    time (lit), with SYNC pressed after the jump to the first beat (pressed), lit and the song that plays moved by its waveform meanwhile (moved), and the
    same with SYNC pressed once more after it (moved-pressed). glided: the song that plays is moved while it goes back to its own tempo, as after a
    transition; then the same with SYNC pressed once more (glided-pressed), and off and on again (glided-relit), which is what Auto Mix does. Engine holds
    a deck with SYNC on a clock and not on the song that plays (sync_phase.h)."""
    mode(0)
    begin(names[6], 2)  # 120, leads
    browse()
    if row_to(names[7]):  # 124
        tap("/Client/Librarian/LoadToDeck1")
    until(lambda: tr("/Engine/Deck1/Track/FileName", field="string"), lambda v: v == names[7], 10, 0.3)
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    time.sleep(1)
    look = """(function(){const g=(n,k)=>tr('/Engine/Deck'+n+'/'+k)||{};return [Date.now(),g(1,'BeatNumber').unnormalized,g(2,'BeatNumber').unnormalized,(g(1,'Track/TrackPosition').unnormalized||0)/44100,
(g(2,'Track/TrackPosition').unnormalized||0)/44100,!!g(1,'PlayState').state,!!g(2,'PlayState').state,g(1,'SyncMode').string,g(1,'CurrentBPM').unnormalized]})()"""
    length = tr("/Engine/Deck1/Track/TrackLength", field="unnormalized") / 44100
    length2 = tr("/Engine/Deck2/Track/TrackLength", field="unnormalized") / 44100
    ways = os.environ.get("AM_WAYS", "lit pressed moved moved-pressed").split()
    n, off, dark = int(os.environ.get("AM_STARTS", "20")), {w: [] for w in ways}, 0
    for k in range(len(ways) * n):
        how = ways[k % len(ways)]
        if js(look)[4] > length2 - 14:
            tr("/Engine/Deck2/Track/SetSongPosition", 5.0 / length2, "value")
            time.sleep(1.5)
        if how != "pressed" and js(look)[7] == "Off":
            tap("/Engine/Deck1/Sync")
            time.sleep(0.6)
        if how == "pressed" and js(look)[7] != "Off":
            tap("/Engine/Deck1/UnSync")
            time.sleep(0.4)
        tr("/Engine/Deck1/Track/SetSongPosition", 0.252 / length, "value")
        if how == "pressed":
            tap("/Engine/Deck1/Sync")
        if how.startswith("moved"):  # as in Auto Mix: the next song is there and stands, and the DJ moves the one that plays; the place of the next one is set once more
            time.sleep(0.8)
            tr("/Engine/Deck2/Track/SetSongPosition", (8.0 + k * 0.37 % 9) / length2, "value")
            time.sleep(1)
            tr("/Engine/Deck1/Track/SetSongPosition", 0.252 / length, "value")
            if how == "moved-pressed":
                tap("/Engine/Deck1/Sync")
        if how.startswith("glided"):
            for i in range(41):  # as the page does it: a step each tenth of a second
                tr("/Engine/Deck2/Speed", 0.46 + 0.001 * i, "value")
                if i == 20:
                    tr("/Engine/Deck2/Track/SetSongPosition", (8.0 + k * 0.37 % 9) / length2, "value")
                time.sleep(0.06)
            time.sleep(0.5)
            tr("/Engine/Deck1/Track/SetSongPosition", 0.252 / length, "value")
            if how == "glided-pressed":
                tap("/Engine/Deck1/Sync")
            if how == "glided-relit":
                tap("/Engine/Deck1/UnSync")
                until(lambda: js(look)[7], lambda v: v == "Off", 2, 0.05)
                tap("/Engine/Deck1/Sync")
        time.sleep(1.2)
        if k // len(ways) % 2 == 0:  # on a bar of the song that plays, as Auto Mix does it
            until(lambda: js(look), lambda v: v[2] % 4 < 0.25, 3, 0.02)
        before = js(look)
        tr("/Engine/Deck1/Play", True)
        time.sleep(0.9)
        v = js(look)
        x = (v[1] - v[2]) % 1.0
        x = x - 1 if x > 0.5 else x
        off[how].append(x)
        dark += how != "pressed" and v[7] == "Off"
        if abs(x) > 0.02:
            say("INFO", "start %d (%s): %.3f of a beat beside it" % (k, how, x), "before %s, after %s" % (before, v))
        tr("/Engine/Deck1/Play", False)
        time.sleep(0.5)
    for how, xs in off.items():
        bad = [round(x, 3) for x in xs if abs(x) > 0.02]
        check(not bad, "SYNC %s: %d starts lie on the beat" % (how, len(xs)), bad)
    check(not dark, "SYNC that is lit stays lit", dark)
    quiet_decks()


TOUCH = [
    ("PLAY on the old deck", "tr('/Engine/Deck%(out)d/Play').state=false", "stops"),
    ("PLAY on the new deck", "tr('/Engine/Deck%(into)d/Play').state=false", "stops"),
    ("a hot cue on the old deck", "tr('/Engine/Deck%(out)d/Track/SetSongPosition').value=0.3", ""),
    ("a jump on the new deck", "tr('/Engine/Deck%(into)d/Track/SetSongPosition').value=0.5", ""),
    ("SYNC on the new deck", "root.scPress('/Engine/Deck%(into)d/'+(tr('/Engine/Deck%(into)d/SyncMode').string==='Off'?'Sync':'UnSync'))", ""),
    ("Key Lock on the new deck", "(function(){const t=tr('/Engine/Deck%(into)d/Track/KeyLock');t.state=!t.state;return 1})()", ""),
    ("a loop on the old deck", "root.scPress('/Engine/Deck%(out)d/Track/AutoLoopEnable')", ""),
    ("SYNC on the old deck", "root.scPress('/Engine/Deck%(out)d/'+(tr('/Engine/Deck%(out)d/SyncMode').string==='Off'?'Sync':'UnSync'))", ""),
    ("the platter of the new deck", "tr('/Engine/Deck%(into)d/ExternalScratchWheelTouch').state=true", "platter"),
    ("the fader of the old deck", "tr('/Engine/Mixer/Channel%(out)d/Volume/Level').value=0.8", "mixer"),
    ("the EQ of the new deck", "tr('/Engine/Mixer/Channel%(into)d/Equalizer/EqLow').value=0.4", "mixer"),
    ("the new deck is emptied", "root.scPress('/Engine/Deck%(into)d/Unload')", "load"),
    ("LOAD on the new deck", "load('/media/STICK/music/%(other)s', %(into)d)", "load"),
]


def feed():
    """What the hook says about each deck: [(kind, gain)] (struct sc_am_told)."""
    import struct
    try:
        b = open(a.root + "/run/enginex/auto-mix", "rb").read()
    except OSError:
        return []
    return [struct.unpack_from("<IIfI", b, 128 + 16 * d)[1:3] for d in range(4)]


def case_touch(names, ends):
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=8")
    w = Watch()
    w.start()
    only = os.environ.get("AM_TOUCH")
    for k, (what, code, kind) in enumerate(TOUCH):
        if (kind == "mixer" and PLAYER) or (only and only not in what):
            continue
        quiet_decks()
        console()
        begin(names[k % 4], 1)
        time.sleep(1.5)
        v = w.last()["decks"][0]
        tr("/Engine/Deck1/Track/SetSongPosition", max(0.0, 1 - 30.0 / max(31, v["len"])), "value")
        v = w.wait(lambda v: v["phase"] == "mix", 60)
        if not check(v, "%s: a transition runs" % what, "" if v else [[q[n] for n in ("phase", "out", "into", "why")] + [(d["song"], round(d["pos"], 1), d["plays"]) for d in q["decks"]] for q in w.looks[-700::60]]):
            continue
        time.sleep(4)
        v = w.last()
        if not check(v["phase"] == "mix", "%s: it still runs before the touch" % what, "" if v["phase"] == "mix" else
                     [(round((q["now"] - v["now"]) / 1000, 1), q["phase"], q["why"], [(d["song"][3:8], d["plays"], round(d["pos"], 2), d["sync"]) for d in q["decks"][:2]]) for q in w.looks[-70::4]]):
            continue
        f0 = frames()
        js("(function(){%s;return 1})()" % (code % {"out": v["out"], "into": v["into"], "other": names[8]}))
        t0 = time.time()
        after = w.wait(lambda q: q["phase"] == "wait", 5)
        took = time.time() - t0
        time.sleep(0.35)
        told, q = feed(), w.last()
        i, j = DECKS.index(v["out"]), DECKS.index(v["into"])
        back = [round(told[v[n] - 1][1], 3) for n in ("out", "into")] if told else None
        check(after and took < 1.0, "%s: Auto Mix lets go" % what, "%.2f s, %s" % (took, (after or {}).get("why")))
        check(back == [1.0, 1.0], "%s: both decks at their full level" % what, back)
        plays = q["decks"][i]["plays"], q["decks"][j]["plays"]
        want = (True, True) if kind != "stops" else (("Deck%(out)d" not in code), ("Deck%(into)d" not in code))
        if kind in ("load", "platter"):  # what Engine itself does with the new deck: the old song plays on in any case
            plays, want = plays[:1], (True,)
        check(plays == want, "%s: nothing else is stopped" % what, plays)
        steep = [float(np.abs(np.diff(heard(f, RATE)[0])).max()) for f in (f0 - RATE - RATE // 4, f0 - RATE // 10)]
        loud = kind in ("", "mixer") and not re.search("jump|cue|loop|filter|EQ", what)  # there Engine itself cuts or bends nothing in the sound
        (check if loud else lambda ok, t, d: say("INFO", t, d))(steep[1] < 2.2 * steep[0] + 0.01, "%s: no click" % what, "steepest step %.3f in the second before, %.3f in the one with the touch" % tuple(steep))
        tr("/Engine/Deck%d/ExternalScratchWheelTouch" % v["into"], False)
        time.sleep(1)
    w.stop = True
    quiet_decks()


def case_played(names, ends):
    """The Sweep FX (their knobs, and the effect that one of their buttons chooses) and the crossfader: before a transition, in the middle of it and after it.
    It goes on as if nothing had happened."""
    if PLAYER:
        return
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=4")

    def knobs(v):
        for d in DECKS:
            tr("/Engine/Mixer/Channel%d/SweepFx/Value" % d, v, "value")

    def button(k):
        for d in DECKS:
            tr("/Engine/Mixer/Channel%d/SweepFx/Type" % d, k, "unnormalized")

    was = tr("/Engine/Mixer/Channel1/SweepFx/Type", field="unnormalized")
    say("INFO", "the Sweep FX of channel 1: type, knob", [was, tr("/Engine/Mixer/Channel1/SweepFx/Value", field="value")])
    PLAYS = [("the Sweep FX knobs of every channel", lambda k: knobs((0.62, 0.38, 0.55)[k])),
             ("the Sweep FX buttons", lambda k: button((1, 2, 3)[k])),
             ("the crossfader", lambda k: tr("/Engine/Mixer/CrossfaderPosition", (0.3, 0.72, 0.5)[k], "value"))]
    for n, (what, do) in enumerate(PLAYS):
        quiet_decks()
        console()
        knobs(0.5)
        w = Watch()
        w.start()
        begin(names[n], 1)
        time.sleep(1.5)
        v = w.last()["decks"][0]
        tr("/Engine/Deck1/Track/SetSongPosition", max(0.0, 1 - 30.0 / max(31, v["len"])), "value")
        v = w.wait(lambda v: v["phase"] == "ready", 40)
        if not check(v, "%s before it: the next song is there" % what, (w.last() or {}).get("why")):
            w.stop = True
            continue
        do(0)
        v = w.wait(lambda v: v["phase"] == "mix", 45)
        if not check(v, "%s before it: a transition runs" % what, (w.last() or {}).get("why")):
            w.stop = True
            continue
        time.sleep(1.5)
        do(1)
        time.sleep(1.2)
        q, told = w.last(), feed()
        gains = [round(told[q[k] - 1][1], 2) for k in ("out", "into")] if q["phase"] == "mix" and told else None
        check(q["phase"] == "mix" and gains and max(gains) < 1.0, "%s in the middle: it goes on" % what, [q["phase"], q["why"], gains])
        after = w.wait(lambda q: q["phase"] == "wait", 25)
        do(2)
        time.sleep(1.5)
        q = w.last()
        i, j = DECKS.index(v["out"]), DECKS.index(v["into"])
        check(after and not after["why"] and not q["decks"][i]["plays"] and q["decks"][j]["plays"], "%s: the transition comes to its end, the old song stops, the new one plays" % what,
              [(after or {}).get("why"), [(d["song"][3:8], d["plays"]) for d in q["decks"]]])
        w.stop = True
    knobs(0.5)
    button(was)
    quiet_decks()
    console()


def case_shut(names, ends):
    if PLAYER:
        return
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=2")

    def fader(d, v):
        tr("/Engine/Mixer/Channel%d/Volume/Level" % d, v, "value")
    for late in (False, True):
        what = "the fader goes down when the song is there" if late else "every free deck's fader is down"
        quiet_decks()
        console()
        for d in DECKS[1:]:
            fader(d, 1.0 if late else 0.0)
        time.sleep(9)  # a fader is a hand: the deck is left alone for 8 s
        w = Watch()
        w.start()
        begin(names[2], 1)
        time.sleep(1)
        tr("/Engine/Deck1/Track/SetSongPosition", 1 - 26.0 / w.last()["decks"][0]["len"], "value")
        if late:
            v = w.wait(lambda v: v["phase"] == "ready", 15)
            if not check(v, "%s: it is there" % what, (w.last() or {}).get("why")):
                continue
            time.sleep(1.5)
            fader(v["into"], 0.0)
        v = w.wait(lambda v: v["decks"][0]["plays"] and v["decks"][0]["song"] not in ("", names[2]), 45)
        w.stop = True
        check(v and v["decks"][0]["song"] == names[3], "%s: the next song plays on the same deck" % what, v and [(d["song"], d["plays"]) for d in v["decks"]])
        check(not any(q["phase"] == "mix" for q in w.looks), "%s: no transition" % what, sorted({(q["phase"], q["why"]) for q in w.looks}))
    quiet_decks()
    console()


def case_why(names, ends):
    """A closed fader is named on the screen in time, for ten seconds or until it is up, and then the next song is mixed in after all."""
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=2")

    def shown():
        return js("find(o=>o.objectName==='EngineX_AutoMixWhyBanner'&&o.visible).length")

    def story():
        """What happened, one line for every change: seconds, phase, why, what is said, the decks."""
        out, was, t0 = [], None, w.looks[0]["now"] if w.looks else 0
        for q in w.looks:
            k = (q["phase"], q["why"], q["said"], q["into"], tuple((d["song"][:8], d["plays"]) for d in q["decks"]))
            if k != was:
                out.append("%.1f %s" % ((q["now"] - t0) / 1000, [q["phase"], q["why"], q["said"][:22], q["into"], ["%s%s@%.0f" % (d["song"][3:8], "+" if d["plays"] else "", d["pos"]) for d in q["decks"]]]))
                was = k
        return out

    def play_to(name, left):
        begin(name, 1)
        time.sleep(1)
        tr("/Engine/Deck1/Track/SetSongPosition", 1 - left / w.last()["decks"][0]["len"], "value")
    if PLAYER:  # it knows nothing of the mixer beside it, and has nothing to say about it
        quiet_decks()
        w = Watch()
        w.start()
        play_to(names[2], 45)
        v = w.wait(lambda v: v["phase"] == "mix", 60)
        w.stop = True
        check(v, "a player mixes", (w.last() or {}).get("why"))
        check(not any(q["said"] for q in w.looks), "a player says nothing about faders", next((q["said"] for q in w.looks if q["said"]), ""))
        quiet_decks()
        return
    sends = [(d, k, bool(tr("/Engine/Mixer/Channel%d/Crossfader/%s" % (d, k)))) for d in DECKS for k in ("SendLeft", "SendRight")]
    for what, words in (("fader", "Auto Mix: raise the fader of Deck 2"), ("crossfader", "Auto Mix: move the crossfader toward Deck 2")):
        quiet_decks()
        console()
        for d in DECKS[1:]:
            if what == "fader":
                tr("/Engine/Mixer/Channel%d/Volume/Level" % d, 0.0, "value")
            else:
                tr("/Engine/Mixer/Channel%d/Crossfader/SendLeft" % d, False)
                tr("/Engine/Mixer/Channel%d/Crossfader/SendRight" % d, True)
        if what == "crossfader":
            tr("/Engine/Mixer/CrossfaderPosition", 0.0, "value")
        time.sleep(9)
        w = Watch()
        w.start()
        play_to(names[2], 45)
        v = w.wait(lambda v: v["said"], 25)
        left = v and v["plan"] and (v["plan"]["fromMs"] / 1000 - v["decks"][0]["pos"])
        if check(v and v["said"] == words and left and left > 20, "%s: the DJ is told in time" % what, v and [v["said"], left and "%.0f s before the transition" % left, v["why"]] or sorted({(q["phase"], q["why"]) for q in w.looks})):
            seen_now = until(shown, bool, 3, 0.2)
            check(seen_now, "%s: the line stands on the screen" % what, js("[root.scAmWhyShown, root.scAutoMixOn, String(root.scAmWhy), root.messageBoxOpen, find(o=>o.objectName==='EngineX_AutoMixWhyBanner').length].join()"))
            if os.environ.get("AM_PICTURES"):  # drawn by the processor on a build host: that holds everything up for seconds, and the song ends meanwhile
                js("shot('why-%s'); 1" % what)
            time.sleep(1.5)
            if what == "fader":
                tr("/Engine/Mixer/Channel2/Volume/Level", 1.0, "value")
            else:
                tr("/Engine/Mixer/CrossfaderPosition", 0.5, "value")
            check(w.wait(lambda v: not v["said"], 2), "%s: the line goes when it is done" % what)
            v = w.wait(lambda v: v["phase"] == "mix", 45)
            check(v and v["into"] == 2, "%s: the next song is mixed in on deck 2" % what, v and [d["song"] for d in v["decks"]] or "")
            if not v:
                for line in story():
                    say("INFO", what, line)
        w.stop = True
        for d, k, on in sends:
            tr("/Engine/Mixer/Channel%d/Crossfader/%s" % (d, k), on)
    quiet_decks()
    console()


def case_open(names, ends):
    if PLAYER:
        return
    mode(0)
    quiet_decks()
    console()
    begin(names[7], 2)
    tr("/Engine/Deck2/Track/SetSongPosition", 0.1, "value")
    ch = "/Engine/Mixer/Channel2/"
    was = [tr(ch + "Crossfader/" + k) for k in ("SendLeft", "SendRight")]
    say("INFO", "channel 2 stands on", ["left", was[0], "right", was[1], "reverse", js("(function(){const t=tr('%sVolume/Reverse');return t?!!t.state:null})()" % ch)])
    wrong, loudest = [], 0.0
    for side in ("Left", "Right", ""):
        for k in ("Left", "Right"):
            tr(ch + "Crossfader/Send" + k, k == side)
        for reverse in (False, True):
            tr(ch + "Volume/Reverse", reverse)
            for cross in (False, True):
                tr("/Engine/Mixer/CrossfaderReverse", cross)
                for level, x_ in ((1.0, 0.5), (0.0, 0.5), (1.0, 0.0), (1.0, 1.0), (0.0, 0.0)):
                    tr(ch + "Volume/Level", level, "value")
                    tr("/Engine/Mixer/CrossfaderPosition", x_, "value")
                    time.sleep(0.45)
                    y, _ = heard(frames() - int(0.3 * RATE), int(0.3 * RATE))
                    rms, says = float(np.sqrt(np.mean(y ** 2))), js("root.scAmOpen(2)")
                    loudest = max(loudest, rms)
                    wrong.append((side or "neither", "reverse" if reverse else "", "cross reverse" if cross else "", level, x_, round(rms, 5), says))
    bad = [w for w in wrong if (w[5] > 0.05 * loudest) != w[6]]
    check(loudest > 0.001 and not bad, "a deck that the page calls open is heard, and no other", bad or "%d positions" % len(wrong))
    tr(ch + "Volume/Reverse", False), tr("/Engine/Mixer/CrossfaderReverse", False)
    for k, v in zip(("SendLeft", "SendRight"), was):
        tr(ch + "Crossfader/" + k, bool(v))
    quiet_decks()
    console()


def case_emptied(names, ends):
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=2")
    quiet_decks()
    console()
    for d in DECKS[2:]:  # four decks: only deck 2 is free
        tr("/Engine/Mixer/Channel%d/Volume/Level" % d, 0.0, "value")
    begin(names[8], 2)
    time.sleep(1.5)
    t0 = time.time()
    js("(root.scPress('/Engine/Deck2/Unload'), 1)")
    gone = until(lambda: tr("/Engine/Deck2/Track/SongLoaded"), lambda v: not v, 8, 0.1)
    say("INFO", "deck 2 after it was emptied", ["loaded", gone, "plays", tr("/Engine/Deck2/PlayState"), "%.1f s" % (time.time() - t0)])
    if gone:  # an SC LIVE 4 keeps a deck that plays: its song is the DJ's own then, and stays
        return quiet_decks()
    tr("/Engine/Deck2/Play", False)
    w = Watch()
    w.start()
    begin(names[2], 1)
    time.sleep(1)
    tr("/Engine/Deck1/Track/SetSongPosition", 1 - 30.0 / w.last()["decks"][0]["len"], "value")
    v = w.wait(lambda v: v["phase"] == "ready", 25)
    if check(v, "the next song is there", (w.last() or {}).get("why")):
        i = DECKS.index(v["into"])
        time.sleep(1.5)
        x, _ = heard(v["frames"] - 4 * RATE, 5 * RATE)
        alone, _ = heard(v["frames"] - 9 * RATE, 5 * RATE)  # the old song by itself: it leaves a trace in the search for the other one, too
        q = w.last()
        check(v["into"] == 2 and q["phase"] == "ready" and not q["decks"][i]["plays"] and q["decks"][i]["pos"] < 1, "it waits at its beginning", (v["into"], q["phase"], q["decks"][i]["pos"]))
        m = w.wait(lambda v: v["phase"] == "mix", 30)
        end = m and w.wait(lambda v: v["phase"] == "wait", 30)
        check(end and end["decks"][i]["plays"] and end["decks"][i]["song"] == names[3], "and comes in with the transition", end and end["why"])
        time.sleep(3)
        full, _ = heard(frames() - 2 * RATE, 2 * RATE)
        loud = [float(np.percentile(echo(y, RATE, 1), 99.95)) for y in (x, alone, full)]
        check(loud[0] < 1.3 * loud[1] < 0.4 * loud[2], "nothing of it was heard while it was loaded", "its beats %.3f, %.3f with the old song alone, %.3f when it plays" % tuple(loud))
        plays = [q["frames"] for q in w.looks if q["phase"] == "load" and q["decks"][i]["plays"]]
        say("INFO", "Engine had started it by itself", "%d looks" % len(plays))
    w.stop = True
    quiet_decks()
    console()


def case_fresh(names, ends):
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=4")
    quiet_decks()
    console()
    name = "am-99-118.wav"
    end = song(STICK + "/music/" + name, 20, 118, 75)[1]
    w = Watch()
    w.start()
    js("(load(%s, 1), 1)" % json.dumps("/media/STICK/music/" + name))  # by its path, as from a folder; the library makes its row now
    until(lambda: tr("/Engine/Deck1/Track/SongLoaded"), bool, 15, 0.1)
    tr("/Engine/Deck1/Play", True)
    time.sleep(14)
    v = w.last()
    say("INFO", "a new song after 14 s", [v["decks"][0]["song"], v["decks"][0]["analyzed"], v["plan"] and v["plan"]["known"]])
    tr("/Engine/Deck1/Track/SetSongPosition", 40.0 / 75, "value")
    m = w.wait(lambda v: v["phase"] == "mix", 50)
    p_ = (m or w.last())["plan"] or {}
    check(m and p_.get("known") and p_.get("beat") and abs(p_["toMs"] / 1000 - end) < 2.4, "a new song goes out with its own last bar", {"plan": p_, "its sound ends": end, "why": (m or w.last())["why"]})
    w.stop = True
    quiet_decks()


ROW = "find(o => o.objectName === 'EngineX_Continue')"


def playback_page():
    """Profile, Playback, with our rows in the middle of the screen."""
    def look():
        return js("""(function(){const cc=PlanckGUI.views.controlCenter,bar=find(o=>o.objectName==='ControlCenter_SubTabBar')[0];
            if(!cc.isOpen||!bar){cc.openTab(ControlCenterTabNameUserProfile);return -1}
            if(%s.length)return 1;bar.currentIndex=(bar.currentIndex+1)%%8;return 0})()""" % ROW)
    if until(look, lambda v: v == 1, 30, 1) != 1:
        return False
    js("(function(){const f=PlanckGUI.views.controlCenter.currentFlickable,y=%s[0].mapToItem(scene,0,0).y;"
       "f.contentY=Math.max(0,Math.min(f.contentHeight-f.height,f.contentY+y-scene.height*0.3));return 1})()" % ROW)
    time.sleep(1)
    return True


def shut_center():
    js("(PlanckGUI.views.controlCenter.close(), 1)")
    time.sleep(1)


def case_rows(names, ends):
    texts = ("Auto Mix in Time", "Auto Mix Length", "Auto Mix Style", "Back to Own BPM")
    ui("autoMixStyle=eq&autoMixBars=16&autoMixReturn=1&autoMixReturnBars=auto")  # the new choices, and the longest words of them
    mode(0)
    for lang in ("en", "zh-Hans", "zh-Hant", "es"):
        ui("lang=" + lang)
        check(until(lambda: js("root.scLang"), lambda v: v == lang, 15) == lang, "%s: the language" % lang)
        js("(PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameControlCenter), 1)")
        time.sleep(1.5)
        seen_ = []
        for k in (1, 2, 0, 2):  # a finger on each of the three
            js("tap(find(o => o.objectName === 'ControlCenter_Continue_%d')[0])" % k)
            seen_.append(until(lambda: js("root.scContinueMode"), lambda v: v == k, 8))
            time.sleep(0.4)  # the finger has gone again
        check(seen_ == [1, 2, 0, 2], "%s: a finger on Continue, Auto Mix, Off, Auto Mix" % lang, seen_)
        cut = js("find(o=>String(o.objectName).startsWith('ControlCenter_Continue_')).map(b=>find(o=>typeof o.text==='string'&&'font' in o,b)[0])"
                 ".map(t=>[t.text,Math.round(t.paintedWidth),Math.round(t.width),t.fontInfo.pixelSize])")
        check(cut and all(c[1] <= c[2] + 1 and c[3] >= 11 for c in cut), "%s: the words fit on the three buttons" % lang, cut)
        js("shot('tile-%s')" % lang)
        time.sleep(1.5)
        shut_center()
        if check(playback_page(), "%s: Profile, Playback has the rows" % lang):
            words = js("[%s].map(t=>root.scT(t))" % ",".join(map(json.dumps, texts)))
            have = js("[%s].map(t=>find(o=>o.text===t&&'font' in o&&shown(o)).length)" % ",".join(map(json.dumps, words)))
            check(have == [1, 1, 1, 1], "%s: the four settings under it" % lang, list(zip(words, have)))
            cut = js("[%s].map(t=>{const l=find(o=>o.text===t&&'font' in o&&shown(o))[0],r=l&&l.parent.parent;return r?find(o=>typeof o.text==='string'&&o.text!==''&&'font' in o&&shown(o),r).map(o=>[o.text,Math.round(o.paintedWidth||0),Math.round(o.width),!!o.truncated]):[]})" % ",".join(map(json.dumps, words)))
            check(cut and all(not c[3] and c[1] <= c[2] + 1 for r_ in cut for c in r_), "%s: every word of those rows fits" % lang, cut)
            js("shot('rows-%s')" % lang)
            time.sleep(1.5)
            row = js("(function(){const r=%s[0];return find(o=>typeof o.text==='string'&&o.text!==''&&'font' in o&&shown(o),r).map(o=>{const b=box(o);return [o.text,b.x,b.w,Math.round(o.paintedWidth||0)]})})()" % ROW)
            say("INFO", "%s: the row Continue" % lang, row)
            mode(1)
            time.sleep(1)
            have = js("[%s].map(t=>find(o=>o.text===t&&'font' in o&&shown(o)).length)" % ",".join(map(json.dumps, words)))
            check(have == [0, 0, 0, 0], "%s: with Continue alone they are gone" % lang, have)
        shut_center()
    ui("lang=en")
    ui("autoMixStyle=fade&autoMixBars=4&autoMixReturnBars=16")
    mode(0)
    ui("autoMix=1")  # as the Web Console sends it, with Continue off on the unit: Auto Mix stands on it
    v = until(lambda: js("[root.scContinueMode, root.scAmContinue.state]"), lambda v: v == [2, True], 10)
    check(v == [2, True], "chosen in the Web Console it switches Continue on, too", v)
    ui("autoMix=0")
    v = until(lambda: js("[root.scContinueMode, root.scAmContinue.state]"), lambda v: v == [1, True], 10)
    check(v == [1, True], "and off there leaves Continue", v)
    mode(0)


def case_mod(names, ends):
    v = until(lambda: js("[root.scAutoMixMod, root.scAutoMix]"), lambda v: v == [True, True], 20)
    check(v == [True, True], "the Mod is on, and Auto Mix is still in the settings", v)
    js("(root.scAmContinue.state = true, 1)")
    time.sleep(1)
    check(js("[root.scContinueMode, root.scAutoMixOn]") == [1, False], "ours is off: the unit's choice is Continue", js("[root.scContinueMode, root.scAutoMixOn]"))
    js("(root.scContinueChoose(2), 1)")
    time.sleep(1)
    check(js("root.scContinueMode") == 1, "and it cannot be chosen")
    if check(playback_page(), "Profile, Playback has the row"):
        row = js("(function(){const r=%s[0];return [Array.from(r.values), find(o=>o.objectName==='EngineX_AutoMixHint').map(o=>o.text)]})()" % ROW)
        check(row[0] == ["Off", "Continue"] and row[1] and "Automix DJ" in row[1][0], "the row says so", row)
        js("shot('mod-row')")
        time.sleep(1.5)
    shut_center()
    begin(names[7], 2)
    tr("/Engine/Deck2/Play", False)
    begin(names[6], 1)
    console()
    time.sleep(3)
    say("INFO", "open its panel", js("tap(find(o => o.objectName === 'AutomixDJ')[0])"))
    time.sleep(1.5)
    on = until(lambda: js("texts().map(t => t[0]).filter(t => /(ON|OFF)$/.test(t))"), bool, 5)
    say("INFO", "its switch", [on, js("tapText('%s')" % (on[0] if on else "OFF"))])
    time.sleep(1.5)
    say("INFO", "MIX NOW", js("tapText('MIX NOW')"))
    w = Watch()
    w.start()
    both = w.wait(lambda v: v["decks"][0]["plays"] and v["decks"][1]["plays"], 40)
    after = w.wait(lambda v: not v["decks"][0]["plays"] and v["decks"][1]["plays"], 60)
    check(both and after, "the Mod mixes from deck 1 to deck 2", js("(find(o => o.objectName === 'AutomixDJ')[0]||{visible:0}).visible"))
    w.stop = True
    check(all(v["phase"] == "wait" for v in w.looks), "ours has done nothing", sorted({v["phase"] for v in w.looks}))
    check(not feed() or all(k == 0 for k, _ in feed()), "and the hook was asked for nothing", feed())
    js("shot('mod-after')")
    time.sleep(1.5)
    quiet_decks()


def memory():
    """Engine's own memory in MB."""
    for p_ in os.listdir(a.root + "/proc"):
        if p_.isdigit():
            try:
                if os.readlink(a.root + "/proc/%s/exe" % p_).endswith("/Engine"):
                    s_ = open(a.root + "/proc/%s/status" % p_).read()
                    return int(re.search(r"RssAnon:\s+(\d+)", s_).group(1)) / 1024
            except OSError:
                pass
    return 0.0


def case_night(names, ends):
    """Many songs: every one is cut short by a jump to shortly before its transition, so an hour of music takes minutes."""
    count = int(os.environ.get("AM_NIGHT", "60"))
    check(mode(2), "Auto Mix is chosen")
    ui("autoMixBars=2")
    w = Watch()
    w.start()
    begin(names[0])
    done, rss, t0, state, most = 0, [], time.time(), {}, float(os.environ.get("AM_NIGHT_JUMP", "8"))
    while done < count and time.time() - t0 < count * 45:
        v = w.last()
        if v and hurry(v, state, most):
            done += 1
            rss.append(memory())
            old = (frames() - 60 * RATE) * 4 * a.channels // 1048576  # the recording lies in the host's memory: only its last minute is kept
            if old > 0:
                subprocess.run(["fallocate", "-p", "-o", "0", "-l", "%dMiB" % old, PCM], check=False)
        time.sleep(0.2)
    w.stop = True
    mixes = transitions(w.looks)
    mixed = {(m[0]["decks"][DECKS.index(m[0]["into"])]["song"], m[0]["frames"]) for m in mixes}
    for k in spans(w.looks)[1:]:  # what did not come in with a transition, and what the page said and did in the 20 s before
        if not any(song_ == k[0] and abs(f - k[2]) < 3 * RATE for song_, f in mixed):
            before = [q for q in w.looks if k[2] - 20 * RATE < q["frames"] <= k[2]]
            steps = []
            for q in before:
                x = [q["phase"], q["why"], q["into"]]
                if not steps or steps[-1][1:] != x:
                    steps.append([round((q["frames"] - k[2]) / RATE, 1)] + x)
            say("INFO", "Continue brought %s on deck %d" % (k[0], k[1]), steps)
    check(done >= count and len(mixes) >= count - 2, "%d songs one after the other" % count, "%d songs, %d transitions, %.0f s" % (done, len(mixes), time.time() - t0))
    if len(rss) > 20:
        third = len(rss) // 3
        early, late = float(np.median(rss[third:2 * third])), float(np.median(rss[2 * third:]))
        check(late - early < 12, "Engine's memory does not grow", "%.0f MB after the first third, %.0f MB in the last" % (early, late))
    if os.path.exists(PCM):
        say("INFO", "recorded", "%.0f s" % (frames() / RATE))
    quiet_decks()


# ---- what a DJ does around a transition: songs of 150 s, long enough to listen to one for a minute beside the other -------------------------------
PITCH_FADER = {"JC11": (5, 0x1F, 0x4B)}  # deck 2's pitch fader on the panel: MIDI channel, upper and lower CC (the board's Controller_Assignments.qml)


def long_song(n, bpm, seconds=150):
    name = "am-%d-%d.wav" % (n, bpm)
    if not os.path.exists(STICK + "/music/" + name):
        song(STICK + "/music/" + name, n, bpm, seconds)
        js("importTrack(%s)" % json.dumps("/media/STICK/music/" + name))
        time.sleep(3)
    return name


def onto(name, d=2):
    """The song from the list on that deck, analysed, and the browser shut."""
    for _ in range(6):
        browse()
        if row_to(name):
            tap("/Client/Librarian/LoadToDeck%d" % d)
            if until(lambda: tr("/Engine/Deck%d/Track/FileName" % d, field="string"), lambda v: v == name, 8, 0.3) == name:
                break
    until(lambda: js("[tr('/Engine/Deck%d/Track/SongAnalyzed').state,!tr('/Engine/Deck%d/Track/SongLoading').state].join()" % (d, d)), lambda v: v == "true,true", 40, 0.3)
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")


def deck(d):
    """[seconds, Speed.value, Speed.softValue, SyncMode, BPM, SpeedRange, plays] of a deck."""
    return js("(function(){const g=k=>tr('/Engine/Deck%d/'+k)||{};return [(g('Track/TrackPosition').unnormalized||0)/44100,g('Speed').value,g('Speed').softValue,"
              "String(g('SyncMode').string),g('CurrentBPM').unnormalized,String(g('SpeedRange').string),!!g('PlayState').state]})()" % d)


def place(d, seconds):
    js("(function(){const g=k=>tr('/Engine/Deck%d/'+k);g('Track/SetSongPosition').value=%f*44100/g('Track/TrackLength').unnormalized;return 1})()" % (d, seconds))


def panel_fader(value):
    """Deck 2's pitch fader on the panel stands at value (0 to 1, as Speed counts it)."""
    ch, upper, lower = PITCH_FADER[a.board]
    v = int(round(value * 16383))
    for cc, val in ((upper, v >> 7), (lower, v & 127)):
        urllib.request.urlopen("http://127.0.0.1:8098/cc?ch=%d&cc=%d&val=%d" % (ch, cc, val), timeout=5).read()


def fader_move(frm, to):
    for k in range(1, 13):
        panel_fader(frm + (to - frm) * k / 12)
        time.sleep(0.02)


def fresh_decks():
    """Empty, at their own tempo, SYNC dark. A case that ends in the middle of a mix has taken it over, and SYNC is the DJ's then: it is put out while the
    song is still on the deck, for UnSync does nothing on an emptied one."""
    for d in DECKS:
        tr("/Engine/Deck%d/Play" % d, False)
    time.sleep(1.5)
    for d in DECKS:
        if deck(d)[3] != "Off":
            js("(root.scPress('/Engine/Deck%d/UnSync'), 1)" % d)
    time.sleep(1)
    quiet_decks()
    if a.board in PITCH_FADER:  # the panel's fader stays where the last case left it, and a unit has one position
        fader_move(deck(2)[2], 0.5)
        time.sleep(0.5)
    for d in DECKS:
        tr("/Engine/Deck%d/Speed" % d, 0.5, "value")
    time.sleep(1)


def dark():
    lit = [d for d in (1, 2) if deck(d)[3] != "Off"]
    check(not lit, "no SYNC is lit before this mix", lit)


def to_the_mix(w, seconds=150, most=8.0):
    """The playing song goes on shortly before its transition; the first look with both songs heard."""
    state, end = {}, time.time() + seconds
    while time.time() < end:
        v = w.last()
        if v:
            if v["phase"] in ("mix", "close"):
                return v
            hurry(v, state, most)
        time.sleep(0.1)
    return None


def case_cued(names, ends):
    """A song loaded and put in place while Auto Mix is off, then Auto Mix is chosen (#606)."""
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    one = long_song(50, 96)
    for what, two, move in (("cued at 30 s", long_song(51, 96), 30.13), ("not moved", long_song(51, 96), None), ("a new song, cued at 30 s", None, 30.13)):
        mode(0)
        fresh_decks()
        two = two or long_song(53, 96)  # made now: Engine has never analysed it
        begin(one)
        onto(two)
        time.sleep(3)
        say("INFO", "%s: where the load left it, ms" % what, js("[root.scAmBefore[2].place]"))
        if move:
            place(2, move)
        time.sleep(8)
        check(mode(2), "Auto Mix is chosen")
        w = Watch()
        w.start()
        v = to_the_mix(w)
        w.stop = True
        x = v["decks"][1] if v else {}
        want = 30.25 if move else 0.25  # 96 BPM, the first beat at 0.25 s: the first one at or behind the place
        check(v and v["into"] == 2 and x["song"] == two and v["inTime"] and -0.1 < x["pos"] - want < 1.5, "cued, %s: it comes in from %.2f s" % (what, want),
              [v and v["into"], x.get("song"), x.get("pos"), v and v["inTime"], (w.last() or {}).get("why"), v and (v["next"] or {}).get("inMs")])
    fresh_decks()


def case_headphones(names, ends):
    """The next song listened to for 65 s with its fader down has not been played (#606)."""
    if PLAYER:
        say("INFO", "headphones: a player does not know the mixer's faders")
        return
    mode(2)
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    fresh_decks()
    one, two = long_song(54, 96, 180), long_song(51, 96)
    w = Watch()
    w.start()
    begin(one)
    tr("/Engine/Mixer/Channel2/Volume/Level", 0.0, "value")
    onto(two)
    tr("/Engine/Deck2/Play", True)
    time.sleep(65)
    tr("/Engine/Deck2/Play", False)
    time.sleep(1)
    book = js("(function(){const b=root.scAmBefore[2];return [b.ms,b.heard,b.shut,root.scAmWasPlayed(2,b.song)]})()")
    check(book[0] >= 60000 and book[3] is False, "headphones: 65 s with the fader down is not played", "[ms, heard, shut, played] %s" % book)
    tr("/Engine/Mixer/Channel2/Volume/Level", 1.0, "value")
    v = to_the_mix(w)
    w.stop = True
    check(v and v["into"] == 2 and v["decks"][1]["song"] == two, "headphones: that song is the next one", [v and v["decks"][1]["song"], (w.last() or {}).get("why")])
    fresh_decks()


def case_hand(names, ends):
    """A hand on the pitch fader right after a mix (#606): the tempo is the DJ's."""
    mode(2)
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    one, two = long_song(50, 96), long_song(52, 101)
    panel = a.board in PITCH_FADER
    for after in (None, 0.0, 0.5):  # None: hands off, the way back as ever, also with a fader that the panel has reported
        fresh_decks()
        if panel:  # the panel has said where the fader stands, as a unit's does at its start
            fader_move(0.45, 0.5)
            time.sleep(0.5)
        w = Watch()
        w.start()
        begin(one)
        onto(two)
        dark()
        state, end, v = {}, time.time() + 150, None
        while time.time() < end:
            v = w.last()
            if v and v["glide"]:
                break
            if v:
                hurry(v, state, 8.0)
            time.sleep(0.02)
        if after is None:
            before = deck(2)
            back = until(lambda: deck(2), lambda x: abs(x[1] - 0.5) < 0.0005, 30, 0.3)
            w.stop = True
            check(abs(before[1] - 0.5) > 0.02 and abs(back[1] - 0.5) < 0.0005 and abs(back[4] - 101) < 0.05, "hand, hands off: back at its own 101 BPM",
                  "[Speed, softValue, BPM] after the mix %s, then %s" % ([before[1], before[2], before[4]], [back[1], back[2], back[4]]))
            continue
        time.sleep(after)
        before = deck(2)
        theirs = max(0.0, before[1] - 0.06)
        if panel:
            fader_move(0.5, theirs)
        else:
            tr("/Engine/Deck2/Speed", theirs, "value")
        time.sleep(0.3)
        set_ = deck(2)
        time.sleep(9)
        later_ = deck(2)
        w.stop = True
        say("INFO", "hand, %.1f s after the mix: deck 2 before, set, 9 s later [s, value, softValue, sync, bpm, range, plays]" % after, [before, set_, later_])
        check(abs(set_[1] - before[1]) > 0.02 and abs(later_[1] - set_[1]) < 0.001, "hand, %.1f s after the mix: the DJ's tempo stays" % after,
              "%s: %.3f BPM set, %.3f nine seconds later" % ("the pitch fader" if panel else "a write as the screen's", set_[4], later_[4]))
    fresh_decks()


def case_broken(names, ends):
    """Paused just before the mix (#606): the song that waited has its own tempo again."""
    mode(2)
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=4"):
        ui(q)
    one, two = long_song(50, 96), long_song(52, 101)
    for after in (0.0, 0.5):
        fresh_decks()
        w = Watch()
        w.start()
        begin(one)
        onto(two)
        dark()
        state, end, lit = {}, time.time() + 150, None
        while time.time() < end:
            v = w.last()
            if v and v["phase"] == "armed" and v["decks"][1]["sync"] != "Off":
                lit = v
                break
            if v:
                hurry(v, state, 8.0)
            time.sleep(0.02)
        time.sleep(after)
        noted = js("(function(){const p=root.scAmPitch[2];return p?[p.was,p.now]:null})()")
        tr("/Engine/Deck1/Play", False)
        time.sleep(3)
        stood = deck(2)
        tr("/Engine/Deck2/Play", True)
        time.sleep(1)
        played = deck(2)
        w.stop = True
        say("INFO", "broken off %.1f s after SYNC: [was, what SYNC put there], deck 2 afterwards, after PLAY" % after, [noted, stood, played])
        check(lit and abs(lit["decks"][1]["bpm"] - 96) < 0.1 and stood[3] == "Off" and abs(stood[1] - 0.5) < 0.001 and abs(played[4] - 101) < 0.1,
              "broken off %.1f s after SYNC: the waiting song plays at its own 101 BPM" % after, "%.3f BPM in the mix's set-up, %.3f now" % (lit["decks"][1]["bpm"] if lit else 0, played[4]))
    fresh_decks()


def case_handset(names, ends):
    """A tempo set by hand after a wide mix (#606) is still there when the next song is loaded."""
    mode(2)
    for q in ("autoMixSync=1", "autoMixBars=2", "autoMixReturn=1&autoMixReturnBars=16", "autoMixRange=50"):
        ui(q)
    one, two, three = long_song(55, 100), long_song(56, 126), long_song(57, 122, 90)
    panel = a.board in PITCH_FADER
    fresh_decks()
    if panel:
        fader_move(0.45, 0.5)
        time.sleep(0.5)
    w = Watch()
    w.start()
    begin(one)
    onto(two)
    dark()
    state, end = {}, time.time() + 150
    while time.time() < end:
        v = w.last()
        if v and v["glide"] and v["phase"] not in ("mix", "close"):
            break
        if v:
            hurry(v, state, 8.0)
        time.sleep(0.05)
    time.sleep(3)
    tr("/Engine/Deck2/Play", False)
    time.sleep(0.6)
    before = deck(2)
    theirs = 0.65  # +15 % of 50
    if panel:  # from where it stands, past the tempo (soft takeover), on to +15 %
        fader_move(0.5, max(0.0, before[1] - 0.05))
        fader_move(max(0.0, before[1] - 0.05), theirs)
    else:
        tr("/Engine/Deck2/Speed", theirs, "value")
    time.sleep(1)
    set_ = deck(2)
    onto(three)
    time.sleep(2)
    loaded = deck(2)
    tr("/Engine/Deck2/Play", True)
    time.sleep(1)
    played = deck(2)
    w.stop = True
    say("INFO", "set by hand after a wide mix: deck 2 on the way back, set, the next song, playing [s, value, softValue, sync, bpm, range, plays]", [before, set_, loaded, played])
    check(before[5] == "50" and abs(set_[1] - theirs) < 0.01 and abs(loaded[1] - set_[1]) < 0.001 and abs(played[4] - 122 * (1 + (set_[1] - 0.5))) < 0.2,
          "the tempo set by hand stays for the next song", "%.3f BPM set, the 122 BPM song plays at %.3f" % (set_[4], played[4]))
    ui("autoMixRange=deck")
    fresh_decks()


if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(STICK + "/Engine Library/Database2/m.db"), bool, 60, 1)
until(lambda: open(os.path.join(a.out, "engine.log"), errors="replace").read().count("MigrationFinished"), lambda n: n >= 2, 60, 0.5)
if a.board == "RMZ2":
    for d_ in DECKS:
        tr("/Engine/Deck%d/ExternalPlatterMotorOn" % d_, False)
console()
until(lambda: os.path.exists(PCM), bool, 60, 0.5)  # the sound card's recording begins with Engine's first block, on a busy host after its screen
n0, t_ = frames(), time.time()
time.sleep(2)
RATE = min((44100, 48000), key=lambda r: abs(r - (frames() - n0) / (time.time() - t_)))
if a.board in ("JP24", "RMZ2"):
    RATE = 44100  # the 64-bit Engine calculates at this rate, whatever the sandbox's sound card clock (48000 there) makes of it
say("INFO", "the output runs at", RATE)
names_, ends_ = prepare(int(os.environ.get("AM_SONGS", str(len(SONGS))))) if set(CASES) - {"eq", "eqstems", "rows", "light", "range", "cued", "headphones", "hand", "broken", "handset"} else ([], {})
if os.environ.get("AM_STYLE"):
    ui("autoMixStyle=%s" % os.environ["AM_STYLE"])
for c_ in CASES:
    try:
        globals()["case_" + c_](names_, ends_)
    except Exception as e:  # noqa: BLE001  (the other cases still run)
        say("FAIL", "case %s stopped" % c_, "%s: %s" % (type(e).__name__, e))
        quiet_decks()
bad = [ln for ln in open(os.path.join(a.out, "engine.log"), errors="replace") if re.search(r"(TypeError|ReferenceError|Binding loop).*", ln) and "scAm" in ln]
check(not bad, "no complaint about our page in Engine's log", bad[:3])
sys.exit(1 if failures else 0)
