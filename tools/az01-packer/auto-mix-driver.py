#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: Auto Mix (#578) in the real Engine, measured in what the sound card was given.

  SFX_DRIVER=$PWD/tools/az01-packer/auto-mix-driver.py SFX_NO_DRAW=1 SFX_SECONDS=1500 AM_CASES='list' bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP13

Cases (AM_CASES, default "list"):
  watch   Continue by itself (Auto Mix off): when the next song starts, on which deck, what the end of the list does, and whether scrolling moves the row
  list    ten short songs one after the other: the beats of both songs in every transition (5 ms), the level (1.5 dB), clipping, the order, the end
  tempo   the same with the official Sync Mode on Tempo and on Bar, for three songs each: the beats fall together, and the setting stays
  touch   every touch in the middle of a transition: both decks back at their full level, nothing stopped
  rows    the three buttons in the Control Center and the rows of Playback, by real touch and as pictures in four languages (without SFX_NO_DRAW)
  back    the way back to the song's own tempo over 4, 8 and 16 bars of the song that is heard
  shut    a unit with a mixer: the faders of the free decks are down, or one goes down after the song was loaded: Continue plays that same song
  open    a unit that mixes in Engine: what the page says about a deck (it can be heard) against what comes out, for faders, crossfader, sides, reverse
  emptied deck 2 was emptied while it played: Engine would start the next song there by itself. It is not heard before the transition
  fresh   a song that has never been played: it is analysed while it plays, and still goes out with its sound and its bars
  mod     the Mod Automix DJ is on (JP11, installed by SFX_BEFORE, with auto_mix=1 in SFX_SETTINGS): ours keeps out of the way, and the Mod mixes
  night   AM_NIGHT songs (default 60) with Engine's memory before and after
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
plan:am.plan||null,next:am.next||null,mode:root.scContinueMode}})()""" % ",".join(map(str, DECKS))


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
    end = next((k for k in range(first, len(looks)) if any(d["plays"] and d["song"] == names[0] for d in looks[k]["decks"])), len(looks))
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
        i = next(k for k, d in enumerate(looks[-1]["decks"]) if d["song"] == pair[1] and d["plays"])
        way = [(v["now"], v["decks"][i]) for v in looks if v["decks"][i]["song"] == pair[1]]
        first = max(k for k, (_, d) in enumerate(way) if abs(d["speed"] - way[-1][1]["speed"]) > 0 and d["sync"] != "Off") if any(d["sync"] != "Off" for _, d in way) else 0
        moves = [k for k in range(first + 1, len(way)) if way[k][1]["speed"] != way[k - 1][1]["speed"]]
        beats = sum((way[k][0] - way[k - 1][0]) * (way[k][1]["bpm"] + way[k - 1][1]["bpm"]) / 2 / 60000 for k in range(moves[0], moves[-1] + 1))  # BeatNumber counts within a bar
        step = max(abs(way[k][1]["bpm"] / way[k - 1][1]["bpm"] - 1) * 100 for k in moves)
        say("INFO", what, "%.2f BPM to %.2f, own %.2f, %.1f beats, %.1f s, largest step between two looks %.3f %%" % (way[moves[0] - 1][1]["bpm"], way[-1][1]["bpm"], way[-1][1]["own"], beats, (way[moves[-1]][0] - way[moves[0]][0]) / 1000, step))
        check(abs(beats - 4 * bars) <= max(1.5, bars * 0.1), "%s: that many bars" % what, "%.1f beats" % beats)
        check(way[-1][1]["speed"] == 0.5 and abs(way[-1][1]["bpm"] - way[-1][1]["own"]) < 0.02, "%s: exactly its own tempo" % what, "%.3f of %.3f" % (way[-1][1]["bpm"], way[-1][1]["own"]))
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
    ("the filter of the new deck", "tr('/Engine/Mixer/Channel%(into)d/SweepFx/Value').value=0.6", "mixer"),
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
    texts = ("Auto Mix in Time", "Auto Mix Length", "Back to Own BPM")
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
            check(have == [1, 1, 1], "%s: the three settings under it" % lang, list(zip(words, have)))
            js("shot('rows-%s')" % lang)
            time.sleep(1.5)
            row = js("(function(){const r=%s[0];return find(o=>typeof o.text==='string'&&o.text!==''&&'font' in o&&shown(o),r).map(o=>{const b=box(o);return [o.text,b.x,b.w,Math.round(o.paintedWidth||0)]})})()" % ROW)
            say("INFO", "%s: the row Continue" % lang, row)
            mode(1)
            time.sleep(1)
            have = js("[%s].map(t=>find(o=>o.text===t&&'font' in o&&shown(o)).length)" % ",".join(map(json.dumps, words)))
            check(have == [0, 0, 0], "%s: with Continue alone they are gone" % lang, have)
        shut_center()
    ui("lang=en")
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
n0, t_ = frames(), time.time()
time.sleep(2)
RATE = min((44100, 48000), key=lambda r: abs(r - (frames() - n0) / (time.time() - t_)))
if a.board in ("JP24", "RMZ2"):
    RATE = 44100  # the 64-bit Engine calculates at this rate, whatever the sandbox's sound card clock (48000 there) makes of it
say("INFO", "the output runs at", RATE)
names_, ends_ = prepare(int(os.environ.get("AM_SONGS", str(len(SONGS)))))
for c_ in CASES:
    try:
        globals()["case_" + c_](names_, ends_)
    except Exception as e:  # noqa: BLE001  (the other cases still run)
        say("FAIL", "case %s stopped" % c_, "%s: %s" % (type(e).__name__, e))
        quiet_decks()
bad = [ln for ln in open(os.path.join(a.out, "engine.log"), errors="replace") if re.search(r"(TypeError|ReferenceError|Binding loop).*", ln) and "scAm" in ln]
check(not bad, "no complaint about our page in Engine's log", bad[:3])
sys.exit(1 if failures else 0)
