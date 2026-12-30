#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: Track Sound (#464) in the real Engine, Clean against Stock.

  python3 tools/az01-packer/track-sound-driver.py --songs <folder>
  SFX_NO_DRAW=1 SFX_SONGS=<folder> SFX_DRIVER=$PWD/tools/az01-packer/track-sound-driver.py SFX_CASES='sound loud moves' \\
      bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11

cases: sound   four tones at 0, +2 and -6 %: the level of each, and the strongest thing under 20 kHz that is not the tone
       loud    a hard-limited song: the highest sample, and how much of the sound stands at the limit
       moves   scratching, reverse, a loop, hot cue jumps, tempo, brake, with a low tone: what is heard above 6 kHz is a click.
               Where a move cuts the tone is chance: TRACK_MOVES=key-lock,jump hears only those, TRACK_ROUNDS times each way in turns, and the medians count
       loads   a hundred loads on every deck (TRACK_LOADS), song after song, with previews: how many places the hook has in use (its log)
       four    four decks with their Stems, Key Lock off, effects on, one deck scratched, TRACK_SECONDS each way: for a hook built with a trace
       stems   Key Lock on and the Stems, TRACK_STEMS_PCT (2 %): the pitch of the melody before a part is taken out, without it and with it back, and how far the song moves at those
               two presses; then the same song on two decks, one with a part out: how many samples deck 2 is behind. TRACK_WAYS (stock clean), TRACK_PAIR=0 leaves out the second deck
       ends    the last second of a song, one of a second and one of a twentieth, a stop and a start again: heard as long as with Stock, and the deck stops as it does
       loops   loops of 4 beats down to the shortest one (shorter than what the filter reads), forwards and backwards, TRACK_LOCKS=1 with Key Lock:
               Clean and Stock have to be heard at the same time, and the seam must not click more than Stock's does
       odd     files that are not what they say (WAV, MP3, FLAC and M4A broken off at two fifths, --songs makes them with ffmpeg), mono, a twentieth of a second,
               22 to 192 kHz: played up to where they really end, behind it and backwards from there, TRACK_LOCKS='0 1' without and with Key Lock
  and with Key Lock on:
       scan    #464, the whole range of a tempo fader, TRACK_SCAN='0.1 -0.1 ... 8 -8' %, TRACK_SCAN_RANGE (8; 50 for TRACK_SCAN='-20 -50 33'), TRACK_WAYS: a chord and two high tones (how far each is from its key in cents, by its phase,
               and what is there beside them), kicks (how much of their attack is left) and clicks (how far beside their place); then TRACK_LONG minutes (10) at +2 % with
               TRACK_LONG_WAYS (clean): the key, the place, ticks and blocks that came late. --songs makes scan-44100.wav; scan.jsonl has every number
       keylock two tones at 0, +2, -6 and +7.9 %, backwards as well: the strongest thing beside each. Clean has nothing within 80 dB, Stock has it 14 dB below
       middle  the tempo fader in its middle and as little beside it as a panel can say: the pitch of 1 kHz to a millionth, samples left out or played twice, and
               the strongest thing beside a tone of 7 kHz. TRACK_AT='8192 8193 ...' the fader's 14 bits (or '+0.05' %), TRACK_RANGE (4 %), TRACK_SONGS, TRACK_WAYS
       kmoves  the moves of above, and the choice changed in the middle of the sound
       beat    two decks in SYNC on the same beat, one with Key Lock and one without, at tempos of 0.02 to 16 % and with two songs of 127.93 and 126.31
               BPM: how far apart their beats are heard, TRACK_BEAT seconds each way (default 40; 300 shows that nothing adds up); then the leader moves
       same    two decks in SYNC at the same place of the same song, TRACK_SAME='1.5 -6' %, TRACK_LOCKS='0 1': how loud the two are together, against one of them, by
               band: +6 dB is the same sound twice, +3 dB two strangers; a minute after SYNC, then after a hot cue, a beat jump, and moves of the tempo;
               and how far deck 2 is behind for every second of it. TRACK_WAYS=official for a software without Track Sound; same.jsonl has all of it
       lead    the same two, the master's tempo moved by hand; then how evenly deck 2 plays while the master is paused, scratched, looped, in slip, or no longer the master
       double  LOAD pressed twice on deck 2 while a song plays on deck 1 (Instant Double), TRACK_ROUNDS times each: TRACK_LOCKS, TRACK_HELD='0 1' SYNC off or on before, TRACK_SAME
       doubles the same with SYNC off, out of a loop, in slip, after a beat jump, backwards and out of a paused deck: TRACK_PAIRS='1>2 2>1 3>1', TRACK_DOUBLES='plain loop slip', TRACK_LOCKS
       first   a low tone played from its very first sample: how often in ten seconds a sample is left out or played twice, TRACK_SAME in %, TRACK_WAYS
       look    only says, step by step, which song, tempo and grid the decks have while one is loaded and doubled, and what the libraries hold
Everything is written to results.txt as a line of its own; the log of the hook is in engine.log."""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
import numpy as np

TONES = (10000, 15000, 18000, 19000)
TRACK_CASES = ("sound", "loud", "moves", "loads", "four", "stems", "scan", "keylock", "middle", "kmoves", "beat", "same", "lead", "double", "doubles", "first", "look", "odd", "loops", "ends")


def songs(folder):
    import wave
    os.makedirs(folder, exist_ok=True)

    def write(name, sr, x):
        q = np.clip(np.round(x * 8388607.0), -8388608, 8388607).astype("<i4")
        b = np.frombuffer(np.repeat(q[:, None], 2, 1).tobytes(), np.uint8).reshape(-1, 4)[:, :3].tobytes()
        with wave.open("%s/%s.wav" % (folder, name), "wb") as w:
            w.setnchannels(2), w.setsampwidth(3), w.setframerate(sr), w.writeframes(b)

    def drums(sr, n, level):  # a tempo for the analysis: a thump twice a second
        t = np.arange(int(0.12 * sr)) / sr
        hit, x = level * np.sin(2 * np.pi * 60 * t) * np.exp(-30 * t), np.zeros(n)
        for at in range(0, n - len(hit), sr // 2):
            x[at:at + len(hit)] += hit
        return x
    for sr in (44100, 48000):
        x = []
        for hz in TONES:  # twelve seconds each, the first and the last thing quiet
            t = np.arange(12 * sr) / sr
            x.append(0.4 * np.sin(2 * np.pi * hz * t) * np.minimum(1, np.minimum(t, 12 - t) * 100))
        x = np.concatenate(x)
        write("tones-%d" % sr, sr, x + drums(sr, len(x), 0.2))
        # The time stretcher sets the phases of all it holds anew at every thump, which is no fault of a tone: 20 s for the analysis, then the tones alone.
        write("steady-%d" % sr, sr, np.concatenate([drums(sr, 20 * sr, 0.8), x[:24 * sr]]))
        t = np.arange(40 * sr) / sr  # for the case `middle`: 1 kHz, then 7 kHz
        write("middle-%d" % sr, sr, np.concatenate([drums(sr, 20 * sr, 0.8), 0.4 * np.sin(2 * np.pi * 1000 * t), 0.4 * np.sin(2 * np.pi * 7000 * t[:20 * sr])]))
    sr = 44100
    rng = np.random.default_rng(3)
    n = 60 * sr
    x = np.convolve(rng.standard_normal(n), np.sinc(np.arange(-40, 41) * 0.72) * np.hanning(81) * 0.72, "same") * 0.5 + drums(sr, n, 0.9)

    def true_peak(v):  # between the samples, eight places each
        f = np.fft.rfft(v)
        return 20 * np.log10(np.abs(np.fft.irfft(np.concatenate([f, np.zeros(len(v) * 4 - len(f) + 1)]), 8 * len(v))).max() * 8)
    write("extreme", sr, np.clip(2.5 * x, -1, 1))
    low_, high_ = 0.2, 2.5
    for _ in range(12):  # the highest a loud modern master has: +3.6 dB
        drive = (low_ + high_) / 2
        y = np.clip(drive * x[:20 * sr], -1, 1)
        low_, high_ = (drive, high_) if true_peak(y / np.abs(y).max()) < 3.6 else (low_, drive)
    y = np.clip(drive * x, -1, 1)
    print("the loud master: drive %.2f, true peak %+.1f dB in its first 20 s" % (drive, true_peak(y[:20 * sr])))
    write("master", sr, y / np.abs(y).max())
    t = np.arange(n) / sr
    write("low", sr, 0.4 * np.sin(2 * np.pi * 420 * t))
    minutes = float(os.environ.get("TRACK_MINUTES", "6"))
    for name, bpm, sr in (("beat128", 128, 44100), ("beat12793", 127.93, 44100), ("beat12631", 126.31, 44100), ("beat126-48", 126, 48000)):
        n = int(minutes * 60 * sr)
        x, t, m, bar = np.zeros(n + sr), np.arange(int(0.2 * sr)) / sr, chirp(sr), np.arange(int(0.4 * sr)) / sr
        kick = np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-14 * t)
        for k in range(int((minutes * 60 - 1) * bpm / 60)):
            i = int(round(k * 60 / bpm * sr))
            x[i:i + len(kick)] += 0.5 * kick
            x[i:i + len(m)] += 0.4 * m
            x[i:i + len(bar)] += 0.08 * np.sin(2 * np.pi * rng.choice([110, 131, 147, 165, 196]) * bar) * np.exp(-5 * bar)
        write(name, sr, x[:n])
    for sr in (44100, 48000):  # drums, hats, a voice of noise and chords, no two beats the same
        n = 200 * sr
        x, step, low_end = np.zeros(n + sr), 60 / 128 / 4 * sr, np.arange(int(0.25 * sr)) / sr
        for k in range(int(n / step)):
            i, noise = int(round(k * step)), rng.standard_normal(int(0.1 * sr))
            t = np.arange(len(noise)) / sr
            x[i:i + len(noise)] += (0.1 if k % 4 == 2 else 0.05) * np.diff(noise, prepend=0) * np.exp(-t * (30 if k % 4 == 2 else 80))
            if k % 4 == 0:
                x[i:i + len(low_end)] += 0.45 * np.sin(2 * np.pi * (52 * low_end + 60 / 28 * (1 - np.exp(-28 * low_end)))) * np.exp(-12 * low_end)
            if k % 8 == 4:
                x[i:i + len(noise)] += 0.12 * noise * np.exp(-t * 40)
            if k % 16 == 0:
                bar = np.arange(int(16 * step)) / sr
                for hz in 110 * 2 ** (rng.choice(24, 4, replace=False) / 12):
                    x[i:i + len(bar)] += sum(0.03 / h * np.sin(2 * np.pi * h * hz * bar[:len(x[i:i + len(bar)])] + rng.uniform(0, 6)) for h in range(1, 12)) * np.minimum(1, bar[:len(x[i:i + len(bar)])] * 50) * np.exp(-0.8 * bar[:len(x[i:i + len(bar)])])
        write("same-%d" % sr, sr, 0.8 * x[:n])
    write("scan-44100", 44100, scan_song(44100))


SCAN_TONES = (220.0, 277.183, 329.628, 7000.0, 11030.0)  # the case `scan`: a chord and two high tones,
SCAN_AT = {"tones": 20, "hits": 45, "long": 75}            # the seconds where each part of its song begins
SCAN_BEAT = 60 / 128                                      # 128 BPM: exactly 120 is what Engine shows of a song without a grid


def scan_kick(sr):
    t = np.arange(int(0.1 * sr)) / sr
    noise = np.random.default_rng(7).standard_normal(len(t)) * np.exp(-t * sr / 500)
    return (0.25 * noise + 0.5 * np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t))))) * np.exp(-14 * t)


def scan_song(sr):
    n = 700 * sr
    x = np.zeros(n)
    t = np.arange(int(0.12 * sr)) / sr
    thump = 0.8 * np.sin(2 * np.pi * 60 * t) * np.exp(-30 * t)
    beat = SCAN_BEAT * sr
    for k in range(int((SCAN_AT["tones"] * sr - len(thump)) / beat)):
        at = int(round(k * beat))
        x[at:at + len(thump)] += thump
    a, b = SCAN_AT["tones"] * sr, SCAN_AT["hits"] * sr
    t = np.arange(b - a) / sr
    x[a:b] = sum(0.12 * np.sin(2 * np.pi * hz * t + k) for k, hz in enumerate(SCAN_TONES))
    kick, mark = scan_kick(sr), 0.4 * chirp(sr)
    for k in range(int((SCAN_AT["long"] * sr - sr - b) / beat)):
        at, half = b + int(round(k * beat)), b + int(round((k + 0.5) * beat))
        x[at:at + len(kick)] += kick
        x[half:half + len(mark)] += mark
    a = SCAN_AT["long"] * sr
    x[a:] = 0.2 * np.sin(2 * np.pi * 1000 * np.arange(n - a) / sr)
    for k in range(int((n - sr - a) / beat)):
        at = a + int(round((k + 0.5) * beat))
        x[at:at + len(mark)] += mark
    return x


def chirp(sr):
    """The mark by which a beat is found again (sync-land-driver.py has the same)."""
    t = np.arange(int(0.006 * sr)) / sr
    return np.sin(2 * np.pi * (3000 * t + 500000 * t ** 2)) * np.hanning(len(t))


def marks(x, sr):
    """When the marked beats are heard, in ms."""
    m = chirp(sr)
    size = 1 << int(np.ceil(np.log2(len(x) + len(m))))
    f = np.fft.fft(x, size) * np.conj(np.fft.fft(m, size))
    f[size // 2 + 1:] = 0
    f[1:size // 2] *= 2
    e, out, i = np.abs(np.fft.ifft(f))[:len(x) - len(m)], [], 0
    top = e.max()
    while top > 1e-3 and i < len(e):
        if e[i] > top / 2:
            k = i + int(np.argmax(e[i:i + int(0.02 * sr)]))
            if 0 < k < len(e) - 1:
                b, c, d = e[k - 1:k + 2]
                out.append((k + 0.5 * (b - d) / (b - 2 * c + d)) / sr * 1000)
            i = k + int(0.2 * sr)
        else:
            i += 1
    return np.array(out)


def odd_songs(folder):
    """A tone of 1 kHz, 60 seconds; what is behind the 24th was never copied."""
    import subprocess
    tone = ["ffmpeg", "-nostdin", "-v", "error", "-y", "-f", "lavfi", "-i"]
    for name, rate, seconds, how in (("cut.wav", 44100, 60, ["-ac", "2"]), ("cut.mp3", 44100, 60, ["-ac", "2", "-q:a", "2"]), ("cut.flac", 44100, 60, ["-ac", "2"]),
                                     ("cut.m4a", 44100, 60, ["-ac", "2", "-b:a", "256k", "-movflags", "+faststart"]), ("mono.wav", 44100, 60, ["-ac", "1"]),
                                     ("mono.mp3", 44100, 60, ["-ac", "1"]), ("tiny.wav", 44100, 0.05, ["-ac", "2"]), ("second.wav", 44100, 1, ["-ac", "2"]),
                                     *(("rate%d.wav" % n, n, 60, ["-ac", "2"]) for n in (22050, 88200, 96000, 192000))):
        out = "%s/%s" % (folder, name)
        subprocess.run([*tone, "sine=f=1000:r=%d:d=%s" % (rate, seconds), "-filter:a", "volume=8dB", *how, out], check=True)
        if name.startswith("cut"):
            os.truncate(out, os.path.getsize(out) * 2 // 5)


if "--songs" in sys.argv:
    songs(sys.argv[sys.argv.index("--songs") + 1])
    odd_songs(sys.argv[sys.argv.index("--songs") + 1])
    sys.exit(0)

head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, the sound card's recording, the panel, loading with Stems
mine, sys.argv[1:] = sys.argv[1:], [x for x in sys.argv[1:] if x not in TRACK_CASES]  # that driver has other cases
exec(compile(head[:head.index("if not until(lambda: seen[0], bool, 150, 1):")], "stem-fx-driver.py", "exec"), globals())
a.cases = [x for x in mine if x in TRACK_CASES]
DECKS = (1, 2, 3, 4) if a.board in ("JC11", "JC11S", "JP21", "JP24") else (1, 2)


def put(path, kind, value):
    if not js("(function(){const t=tr(%s);if(!t)return 0;t.%s=%s;return 1})()" % (json.dumps(path), kind, json.dumps(value))):
        raise RuntimeError("no property " + path)


def tempo(d, pct):
    js("(function(){const r=tr('/Engine/Deck%d/SpeedRange');tr('/Engine/Deck%d/Speed').value=0.5+%s/(2*parseFloat(r.string));return 1})()" % (d, d, pct))


def sound(name):
    ui("trackSound=" + name)
    until(lambda: js("root.scTrackSound"), lambda v: v == name, 10)
    time.sleep(3)  # the hook reads settings.conf at its own pace, and makes its tables the first time


def load_song(name, d=1):
    path = "/Engine/Deck%d/" % d
    js("load(%s, %d)" % (json.dumps("/media/STICK/music/" + name), d))
    ok = until(lambda: js("[tr('%sTrack/FileName').string,tr('%sTrack/SongAnalyzed').state].join()" % (path, path)), lambda v: name.rsplit(".", 1)[0] in v and v.endswith("true"), 40, 0.3)
    put(path + "Track/KeyLock", "state", False)
    return ok


def started():
    """Engine has opened the drive's library and its jobs of the start are through: a load in that rush can lose the song's analysis."""
    until(lambda: open(os.path.join(a.out, "engine.log"), errors="replace").read().count("MigrationFinished"), lambda n: n >= 2, 90, 0.5)
    time.sleep(float(os.environ.get("TRACK_WAIT", "20")))


def in_library(name):
    """Whether the stick's library has the file, and whether it has its analysis."""
    import sqlite3
    try:
        c = sqlite3.connect("file:%s/media/STICK/Engine%%20Library/Database2/m.db?mode=ro" % a.root, uri=True, timeout=5)
        row = c.execute("SELECT isAnalyzed FROM Track WHERE path LIKE ?", ("%/" + name,)).fetchone()
        c.close()
    except sqlite3.Error:
        row = None
    return bool(row), bool(row and row[0])


def load_known(name, d=1):
    """The song with its name and beat grid: from the library's list, as a DJ takes it. By its path, which is all the probe's load() has, a file comes without both and goes by
    120 BPM while its drive is the one that is browsed (EngineX browses the only drive by itself), and its double, a load from the library, by the real tempo."""
    there = lambda: js("tr('/Engine/Deck%d/Track/FileName').string" % d)
    known = lambda: (lambda v: v[0] == name and v[2] and abs((v[1] or 120) - 120) > 0.01)(
        js("[tr('/Engine/Deck%d/Track/FileName').string,+tr('/Engine/Deck%d/OriginalBPM').unnormalized,tr('/Engine/Deck%d/Track/SongAnalyzed').state]" % (d, d, d)))
    if not in_library(name)[1]:  # the library gets it with the other deck; while that has it, this one has the analysis at once
        load_any(name, 3 - d)
        until(lambda: in_library(name)[0], bool, 12, 0.3)
        time.sleep(4)
    if not there() and js("tr('/Engine/Deck%d/Track/SongLoaded').state" % d):
        load_any(os.environ.get("TRACK_OTHER", "low") + ".wav", d)  # a PRIME 4 G2 leaves a deck as it is when the list's song is the file it has already
    for n in range(8):
        have = browse()
        js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % (n % max(1, len(have))))
        time.sleep(0.4)
        js("(tr('/Client/Librarian/LoadToDeck%d').state = true, 1)" % d)
        if until(there, lambda v: v == name, 6, 0.3) == name and until(known, bool, 40, 0.3):
            js("(tr('/GUI/ShowBrowseView').state = false, 1)")
            return
    raise RuntimeError("%s has no beat grid on deck %d: %s" % (name, d, library_rows(name)))


def load_any(name, d):
    """Another song, no matter whether the deck knows its name."""
    js("(load(%s, %d), 1)" % (json.dumps("/media/STICK/music/" + name), d))
    time.sleep(0.5)
    until(lambda: js("tr('/Engine/Deck%d/Track/SongLoaded').state&&!tr('/Engine/Deck%d/Track/SongLoading').state" % (d, d)), bool, 15, 0.2)
    time.sleep(1)


def seconds_of(d=1):
    """How long the song on deck d is."""
    length, sr = js("[tr('/Engine/Deck%d/Track/TrackLength').unnormalized, tr('/Engine/Deck%d/Track/SampleRate').unnormalized || tr('/Engine/Deck%d/Track/SampleRate').value]" % (d, d, d))
    return float(length) / float(sr if (sr or 0) > 8000 else 44100)


def go_to(second, d=1):
    length, sr = js("[tr('/Engine/Deck%d/Track/TrackLength').unnormalized, tr('/Engine/Deck%d/Track/SampleRate').unnormalized || tr('/Engine/Deck%d/Track/SampleRate').value]" % (d, d, d))
    put("/Engine/Deck%d/Track/SetSongPosition" % d, "value", second * float(sr if (sr or 0) > 8000 else 44100) / float(length))


def loudest_pair(x):
    return int(np.argmax([np.abs(x[:, 2 * k]).max() for k in range(x.shape[1] // 2)]))


def take(seconds):
    at, count = frames(), int(seconds * RATE)
    until(frames, lambda n: n >= at + count, seconds * 20 + 20, 0.05)
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
    return x[:, 2 * loudest_pair(x)]


def spectrum(x):
    w = np.kaiser(len(x), 16)
    return np.abs(np.fft.rfft(x * w)) * 2 / w.sum()


def case_sound():
    for song in ("tones-44100", "tones-48000"):
        load_song(song + ".wav")
        for pct, bent in ((0, 0), (0, 1), (2, 0), (-6, 0)):
            line = []
            for name in ("stock", "clean"):
                sound(name)
                for k, hz in enumerate(TONES):
                    tempo(1, pct)
                    go_to(12 * k + 2)
                    play()
                    time.sleep(0.5)
                    if bent:  # bent and let go again: at 0 % the deck stands between two samples of the song from now on
                        tempo(1, 1 + 0.0313 * k)
                        time.sleep(0.3)
                        tempo(1, 0)
                        time.sleep(0.3)
                    x = take(1.5)
                    s, bin_ = spectrum(x), RATE / len(x)
                    f = hz * (1 + pct / 100.0)
                    at = int(round(f / bin_))
                    tone = at - 60 + int(np.argmax(s[at - 60:at + 61]))
                    rest = s.copy()
                    rest[:int(3000 / bin_)] = 0  # the drums
                    rest[tone - 40:tone + 41] = 0
                    rest[int(20000 / bin_):] = 0
                    worst = int(np.argmax(rest))
                    line.append("%s %d Hz: %.2f dB, beside it %.1f dB at %d Hz" % (name, hz, 20 * np.log10(s[tone] / 0.4), 20 * np.log10(rest[worst] / s[tone] + 1e-12), worst * bin_))
            say("INFO", "%s at %+d %%%s" % (song, pct, " after a bend" if bent else ""), "; ".join(line))
        play(False)
    tempo(1, 0)


def case_loud():
    for song, pct in (("master", 0), ("master", 2), ("master", 6), ("extreme", 0)):
        load_song(song + ".wav")
        for name, lock in (("stock", False), ("clean", False), ("stock", True)):  # with Key Lock on 5.4.0 converts the song's rate cleanly by itself
            sound(name)
            put("/Engine/Deck1/Track/KeyLock", "state", lock)
            tempo(1, pct)
            go_to(5)
            play()
            time.sleep(0.5)
            x = np.abs(take(4))
            top = x.max()
            say("INFO", "%s song at %+d %%, %s%s" % (song, pct, name, ", Key Lock on" if lock else ""), "highest sample %.3f of full level (%.2f dB), at or over 0.999: %d of %d, median of the highest 1000 %.3f" %
                (top, 20 * np.log10(top), int((x >= 0.999).sum()), len(x), float(np.median(np.sort(x)[-1000:]))))
    put("/Engine/Deck1/Track/KeyLock", "state", False)
    play(False)


def case_moves(key_lock=False):
    load_song("low.wav")
    put("/Engine/Deck1/Track/KeyLock", "state", key_lock)
    tempo(1, 2 if key_lock else 0)
    got = {}

    def wheel():
        put("/Engine/Deck1/ExternalScratchWheelScratchEnable", "state", True)
        put("/Engine/Deck1/ExternalScratchWheelTouch", "state", True)
        for i in range(60):
            js("(tr('/Engine/Deck1/ExternalScratchWheelMove').%sValue(120,0,0,false,true,0),1)" % ("inc" if i // 6 % 2 else "dec"))
        put("/Engine/Deck1/ExternalScratchWheelTouch", "state", False)
    moves = {
        "nothing": lambda: time.sleep(1.0),
        "scratch": wheel,
        "tempo": lambda: [(tempo(1, z), time.sleep(0.1)) for z in (1, 3, 6, 3, -2, -6, 0)],
        "reverse": lambda: [(put("/Engine/Deck1/Track/Bleep", "state", v), time.sleep(0.2)) for v in (True, False) * 8],
        "stop and start": lambda: [(put("/Engine/Deck1/Play", "state", v), time.sleep(0.2)) for v in (False, True) * 10],  # where the tone is cut is chance: often
        "jump": lambda: [(go_to(10 + 0.7301 * i), time.sleep(0.3)) for i in range(12)],
        "key lock": lambda: [(put("/Engine/Deck1/Track/KeyLock", "state", v), time.sleep(0.4)) for v in (True, False) * 5],  # as above: often
    }
    if key_lock:
        moves["Track Sound"] = lambda: [(ui("trackSound=" + n), time.sleep(0.9)) for n in ("stock" if js("root.scTrackSound") == "clean" else "clean", js("root.scTrackSound"))]
    only = os.environ.get("TRACK_MOVES")
    moves = {m: do for m, do in moves.items() if not only or m.replace(" ", "-") in only.split(",")}
    for name in ("stock", "clean") * int(os.environ.get("TRACK_ROUNDS", 1)):
        sound(name)
        for move, do in moves.items():
            put("/Engine/Deck1/Track/KeyLock", "state", key_lock)
            tempo(1, 2 if key_lock else 0)
            go_to(5)
            play()
            time.sleep(0.6)
            box = []
            t = threading.Thread(target=lambda: box.append(take(5.0)))
            t.start()
            time.sleep(0.3)
            do()
            t.join()
            x = box[0]
            s = np.abs(np.fft.rfft(x * np.hanning(len(x)))) * 2 / len(x)
            high = float(np.sqrt((s[int(6000 * len(x) / RATE):] ** 2).sum()))
            silent = int((np.abs(x) < 1e-7).sum())
            got.setdefault((name, move), []).append(high)
            say("INFO", "%s, %s" % (move, name), "above 6 kHz %.1f dB, highest sample %.3f, silent samples %d" % (20 * np.log10(high + 1e-12), np.abs(x).max(), silent))
    for move in moves:
        heard = {n: np.sort(got[n, move]) for n in ("clean", "stock")}
        check(np.median(heard["clean"]) <= max(2 * np.median(heard["stock"]), 1e-5), "%s: no clicks of its own" % move,
              ", ".join("%s %.1f dB (%.1f to %.1f)" % ((n,) + tuple(20 * np.log10(v + 1e-12) for v in (np.median(h), h[0], h[-1]))) for n, h in heard.items()))
    play(False)


def log_lines(text):
    with open(a.out + "/engine.log", errors="replace") as f:
        return [l.strip() for l in f if text in l]


def preview():
    """A second of the song under the cursor of the list, in the headphones. 1: it played."""
    if not js("!!Config.audio.hasPreview"):  # the players have no headphones of their own
        return 0
    browse()
    js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = 1, 1)")
    time.sleep(0.5)
    js("(Planck.librarianController.previewController.togglePreview(), 1)")
    ok = until(lambda: js("Planck.librarianController.previewController.isPlaying"), bool, 5)
    time.sleep(1)
    js("(Planck.librarianController.previewController.stopPreview(), 1)")
    return bool(ok)


def case_loads():
    sound("clean")
    names = sorted(n for n in os.listdir(a.root + "/media/STICK/music") if n.endswith(".wav"))
    count = int(os.environ.get("TRACK_LOADS", "100"))
    for d in DECKS:
        put("/Engine/Deck%d/Track/KeyLock" % d, "state", False)
    previews = 0
    for i in range(count):
        for d in DECKS:
            js("load(%s, %d)" % (json.dumps("/media/STICK/music/" + names[(i + d) % len(names)]), d))
            time.sleep(0.25)
            js("(tr('/Engine/Deck%d/Play').state = true, tr('/Engine/Deck%d/Track/KeyLock').state = false, 1)" % (d, d))
        time.sleep(0.35)
        if i % 10 == 0:
            try:
                previews += preview()
            except RuntimeError as e:
                say("INFO", "no preview", repr(e)[:160])
        for d in DECKS:
            js("(tr('/Engine/Deck%d/Play').state = false, 1)" % d)
    say("INFO", "%d loads on each of %d decks, %d previews" % (count, len(DECKS), previews), log_lines("places in use")[-2:])
    check(os.path.exists(a.root + "/proc/%d" % a.engine), "Engine is still running")


def case_four():
    """The most a unit can be asked for. The hook prints its callback times by itself (a build with a trace)."""
    if not stemmed_deck():
        return
    for d in list(DECKS)[1:]:
        for _ in range(4):
            have = browse()
            at = [i for i, r in enumerate(have) if r[1] == 3][0]
            js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % at)
            time.sleep(0.3)
            js("(tr('/Client/Librarian/LoadToDeck%d').state = true, 1)" % d)
            v = until(lambda: js("deck(%d)" % d), lambda v: v["stemmed"] and v["loaded"], 8, 0.3)
            if v["stemmed"]:
                break
        check(v["stemmed"], "deck %d has the track with its Stems" % d)
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    for d in DECKS:
        put("/Engine/Deck%d/Track/KeyLock" % d, "state", False)
        tempo(d, (1.7, -2.3, 3.1, -4.2)[d - 1])
        put("/Engine/Deck%d/Play" % d, "state", True)
        put("/Engine/Deck%d/Pads/View" % d, "string", "STEMS")
        time.sleep(0.5)
        for v in (True, False):  # one part out: now the deck plays its Stems, eight channels
            put("/Engine/Deck%d/Pads/Pad1/Action" % d, "state", v)
        time.sleep(0.3)
        say("INFO", "parts of deck %d that are heard" % d, js("[1,2,3,4].map(n => { const t = tr('/Engine/Deck%d/Pads/Pad' + n + '/BackgroundActive'); return !!(t && t.state) })" % d))
    for u in (1, 2):
        try:
            js("(tr('/Engine/Mixer/DJFxUnit%d/EffectIndex').unnormalized = %d, 1)" % (u, 78 * u))
            js("([1,2,3,4].map(n => { const t = tr('/Engine/Mixer/Channel' + n + '/FxSlot%d'); if (t) t.state = true }), 1)" % u)
            for v in (127, 0):
                urllib.request.urlopen("http://127.0.0.1:8098/note?ch=%d&note=6&vel=%d" % (5 + u, v), timeout=5).read()
            time.sleep(0.3)
            say("INFO", "effect unit %d is on" % u, js("get('/Engine/Mixer/DJFxUnit%d/Active')" % u))
        except Exception as e:
            say("INFO", "no effect unit %d" % u, repr(e)[:120])
    seconds = float(os.environ.get("TRACK_SECONDS", "20"))
    for name in ("stock", "clean", "stock", "clean"):
        sound(name)
        time.sleep(3)
        for how in ("play", "scratch"):
            mark = len(log_lines("callback"))
            end = time.time() + seconds
            if how == "scratch":
                put("/Engine/Deck1/ExternalScratchWheelScratchEnable", "state", True)
                put("/Engine/Deck1/ExternalScratchWheelTouch", "state", True)
            i = 0
            while time.time() < end:
                if how == "scratch":
                    js("(tr('/Engine/Deck1/ExternalScratchWheelMove').%sValue(260,0,0,false,true,0),1)" % ("inc" if i // 9 % 2 else "dec"))
                else:
                    time.sleep(0.2)
                i += 1
            put("/Engine/Deck1/ExternalScratchWheelTouch", "state", False)
            for l in log_lines("callback")[mark + 1:]:
                say("INFO", "%s, %s" % (name, how), l.split("engine-ui-hook: ")[-1])
    say("INFO", "readers", log_lines("places in use")[-1:])


def tone_path(x, hz, win=0.04, hop=0.01):
    """A steady tone over time, through a window so long that no other tone reaches it: its pitch in Hz, how far beside its even way it is at each step, in samples, and how loud."""
    n, h = int(RATE * win), int(RATE * hop)
    w = np.hanning(n)
    carried = np.exp(-2j * np.pi * hz * np.arange(len(x)) / RATE) * x
    z = np.array([np.dot(carried[i:i + n], w) for i in range(0, len(x) - n, h)]) * 2 / w.sum()
    turn, t = np.unwrap(np.angle(z)), np.arange(len(z)) * h / RATE
    k, b = np.polyfit(t, turn, 1)
    is_ = hz + k / (2 * np.pi)
    return is_, (turn - k * t - b) / (2 * np.pi * is_) * RATE, np.abs(z)


def hits_apart(one, two, reach=3000):
    """How many samples `two` is behind `one`, by the 5 kHz hits of the drums: their loudness over time, which unlike the tones does not come round again within a beat."""
    def loud_of(x):
        s, f = np.fft.fft(x), np.fft.fftfreq(len(x), 1 / RATE)
        s[(f < 4000) | (f > 6000)] = 0
        e = np.abs(np.fft.ifft(2 * s))
        return e - e.mean()
    a_, b_ = loud_of(one), loud_of(two)
    c = np.fft.irfft(np.conj(np.fft.rfft(a_, 2 * len(a_))) * np.fft.rfft(b_, 2 * len(b_)))
    c = np.concatenate([c[-reach:], c[:reach + 1]])
    k = int(np.argmax(c))
    u, v, w = c[k - 1:k + 2]
    return k - reach + 0.5 * (u - w) / (u - 2 * v + w)


def stems_deck(d):
    """The test track with its Stems on deck d, from the list."""
    for _ in range(4):
        have = rows() or browse()
        at = [i for i, r in enumerate(have) if r[1] == 3][0]
        js("(find(o => o.objectName === 'Browser_TrackList')[0].pCurrentIndex.translator.unnormalized = %d, 1)" % at)
        time.sleep(0.3)
        js("(tr('/Client/Librarian/LoadToDeck%d').state = true, 1)" % d)
        v = until(lambda: js("deck(%d)" % d), lambda v: v["stemmed"] and v["loaded"], 8, 0.3)
        if v["stemmed"]:
            break
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    return check(v["stemmed"], "deck %d has the track with its Stems" % d, v)


def part_pad(d, pad, on):
    js("(tr('/Engine/Deck%d/Pads/View').string = 'STEMS', 1)" % d)
    for v in (True, False):
        put("/Engine/Deck%d/Pads/Pad%d/Action" % (d, pad), "state", v)
        time.sleep(0.05)
    time.sleep(0.3)
    heard = js("(function(){const t=tr('/Engine/Deck%d/Pads/Pad%d/BackgroundActive');return !!(t&&t.state)})()" % (d, pad))
    check(heard == on, "deck %d, pad %d: the part is %s" % (d, pad, "heard" if on else "out"), heard)


def case_stems():
    """Key Lock on a deck that plays its Stems (#464). As soon as a part is out, Engine plays the eight channels of the Stems through another stretcher than the whole
    track: that one has to be in the same key, and nothing may move when it changes."""
    if not stemmed_deck():
        return
    pct = float(os.environ.get("TRACK_STEMS_PCT", "2"))
    js("(tr('/GUI/ShowBrowseView').state = false, 1)")
    put("/Engine/Deck1/Track/KeyLock", "state", True)
    for name in os.environ.get("TRACK_WAYS", "stock clean").split():
        if name != "official":
            sound(name)
        tempo(1, pct)
        play(False)
        go_to(10)
        play()
        time.sleep(3)
        begin, marks_ = frames(), []
        for on in (False, True):
            time.sleep(6)
            marks_.append(frames() - begin)
            part_pad(1, 1, on)  # pad 1: the voice
        time.sleep(6)
        x = pcm(begin, frames() - begin)[:, 0]
        keep("stems-%s" % name, begin, len(x))
        a1, a2 = marks_
        parts = (("the whole track", 0.2, a1 / RATE - 0.1), ("the voice out", a1 / RATE + 1.0, a2 / RATE - 0.1), ("all parts back", a2 / RATE + 1.0, len(x) / RATE - 0.1))
        text = "%s, Key Lock on, %+.3g %%" % (name, pct)
        for what, from_, to in parts:
            y = x[int(from_ * RATE):int(to * RATE)]
            hz, off, level_ = tone_path(y, 523)
            voice = tone_path(y, 1400)[2]
            cents = 1200 * np.log2(hz / 523)
            detail = "523 Hz is %.4f Hz (%+.3f cents), %.2f samples to and fro, level %.4f; the voice at %.4f" % (hz, cents, np.ptp(off), np.median(level_), voice.max())
            if name == "clean":
                check(abs(cents) < 0.05 and np.ptp(off) < 4, "%s, %s: in the key" % (text, what), detail)
            else:
                say("INFO", "%s, %s" % (text, what), detail)
        hz, off, level_ = tone_path(x, 523)
        for k, at in enumerate(marks_):
            near = off[max(0, int((at / RATE - 0.3) * 100)):int((at / RATE + 1.0) * 100)]
            apart = float(np.median(near[-20:]) - np.median(near[:20]))
            dip = float(level_[max(0, int((at / RATE - 0.3) * 100)):int((at / RATE + 1.0) * 100)].min() / np.median(level_))
            detail = "the melody is %+.2f samples beside before and after, at most %.2f to and fro, never below %.2f of its level" % (apart, np.ptp(near), dip)
            if name == "clean":
                check(abs(apart) < 1.0 and np.ptp(near) < 4 and dip > 0.9, "%s, the pad %s: the song goes on" % (text, ("takes the voice out", "brings it back")[k]), detail)
            else:
                say("INFO", "%s, the pad %s" % (text, ("takes the voice out", "brings it back")[k]), detail)
        play(False)
    if os.environ.get("TRACK_PAIR", "1") == "0":
        return
    route(1, 2)
    if not stems_deck(2):
        return
    js("(function(){for(const p of ['/Engine/Deck1/Quantize','/Engine/Deck2/Quantize','/Engine/Master/QuantizeEnabled','/Client/Preferences/Profile/Application/QuantizeToGrid']){"
       "const t=tr(p);if(t&&t.state!==undefined)t.state=true}return 1})()")
    for name in os.environ.get("TRACK_WAYS", "stock clean").split():
        if name != "official":
            sound(name)
        same_start(pct, True, True, 20)
        time.sleep(3)
        got = []
        for on, what in ((None, "both whole"), (False, "deck 2 without the voice"), (True, "both whole again")):
            if on is not None:
                part_pad(2, 1, on)
                time.sleep(1.5)
            one, two = two_decks(6)
            each = [hits_apart(one[i:i + 2 * RATE], two[i:i + 2 * RATE]) for i in range(0, 5 * RATE, RATE)]
            got.append(float(np.median(each)))
            say("INFO", "%s, two decks, %s" % (name, what), "deck 2 is %+.2f samples behind, %.2f to and fro" % (got[-1], np.ptp(each)))
        if name == "clean":
            check(max(got) - min(got) < 1.5, "%s, two decks with one song stay together while a part is out" % name, got)
        for d in (1, 2):
            put("/Engine/Deck%d/Play" % d, "state", False)


def pitch_exact(x, hz):
    """The frequency of a steady tone near hz, to a millionth: the spectrum for a first value, then the phase of two pieces that are further and further apart."""
    size = 1 << 20
    s = np.abs(np.fft.rfft(x * np.hanning(len(x)), size))
    at, reach = int(round(hz * size / RATE)), int(hz * 0.006 * size / RATE) + int(1.5 * size / RATE)
    k = at - reach + int(np.argmax(s[at - reach:at + reach + 1]))
    u, v, w = np.log(s[k - 1:k + 2] + 1e-30)
    hz = (k + 0.5 * (u - w) / (u - 2 * v + w)) * RATE / size
    for span in (len(x) // 8, len(x) // 4, len(x) // 2):
        win, t = np.hanning(span), np.arange(2 * span) / RATE
        turned = x[:2 * span] * np.exp(-2j * np.pi * hz * t)
        a_, b_ = np.dot(turned[:span], win), np.dot(turned[span:], win)
        hz += np.angle(b_ * np.conj(a_)) / (2 * np.pi) * RATE / span
    return hz


def beside_of(x, tones):
    """Each tone's pitch in cents from where it should be; then for the chord and for the two high tones apart: all that is there beside them in dB under them, and the
    strongest single line of that, in dB under the loudest of them.
    The frequencies are fitted together with the levels: a thousandth of a hertz beside would already leave 35 dB of one tone."""
    found = np.array([pitch_exact(x, hz) for hz in tones])
    t = (np.arange(len(x)) - len(x) / 2) / RATE
    w = np.sqrt(np.hanning(len(x)))
    for _ in range(5):
        basis = np.stack([f(2 * np.pi * hz * t) for hz in found for f in (np.cos, np.sin)], 1)
        fit = np.linalg.lstsq(basis * w[:, None], x * w, rcond=None)[0]
        slope = np.stack([2 * np.pi * t * (-fit[2 * i] * basis[:, 2 * i + 1] + fit[2 * i + 1] * basis[:, 2 * i]) for i in range(len(tones))], 1)
        more = np.linalg.lstsq(np.concatenate([basis, slope], 1) * w[:, None], x * w, rcond=None)[0]
        found += more[2 * len(tones):]
    basis = np.stack([f(2 * np.pi * hz * t) for hz in found for f in (np.cos, np.sin)], 1)
    fit = np.linalg.lstsq(basis * w[:, None], x * w, rcond=None)[0]
    rest, loud = x - basis @ fit, np.hypot(fit[0::2], fit[1::2])
    f, left = np.fft.rfftfreq(len(x), 1 / RATE), np.abs(np.fft.rfft(rest * w)) ** 2
    line = spectrum(rest)
    bands = []
    for low_, high_, of in ((30, 2000, range(3)), (2000, 20000, range(3, len(tones)))):  # the chord, and the two high tones
        here = (f >= low_) & (f < high_)
        tone = sum(np.sum((basis[:, 2 * i:2 * i + 2] @ fit[2 * i:2 * i + 2] * w) ** 2) for i in of)
        all_ = 10 * np.log10(2 * left[here].sum() / len(x) / tone + 1e-20)
        worst = 20 * np.log10(line[int(low_ * len(x) / RATE):int(high_ * len(x) / RATE)].max() / max(loud[i] for i in of) + 1e-12)
        bands.append((float(all_), float(worst)))
    return [1200 * np.log2(v / hz) for v, hz in zip(found, tones)], bands[0], bands[1]


def on_a_line(times, step):
    """Clicks that come every `step` seconds: how far the step they really come in is from that, in millionths, and how far beside their even way they are, in samples."""
    times = np.asarray(times)
    k = np.round((times - times[0]) / step)
    a_, b_ = np.polyfit(k, times, 1)
    return (a_ / step - 1) * 1e6, (times - a_ * k - b_) * RATE


def attacks(x, times, speed):
    """The kicks of the song that stand half a beat in front of these clicks: how much of the energy of their first 60 ms is in the attack, its first 2 ms, against the song's own,
    in dB, and what is heard of them from 12 to 2 ms before their time, against that attack."""
    src = scan_kick(44100)
    as_played = np.interp(np.arange(int(0.06 * RATE)) / RATE, np.arange(len(src)) / 44100, src)
    short = np.concatenate([np.zeros(int(0.012 * RATE)), as_played[:int(0.012 * RATE)]])

    def of(v, sr):  # the energy of the first 2 ms of the attack, its change from sample to sample, and of the first 60 ms
        return np.sum(np.diff(v[:int(0.002 * sr) + 1]) ** 2) * sr, np.sum(v[1:int(0.06 * sr) + 1] ** 2) / sr
    want_first, want_all = of(np.concatenate([[0], src]), 44100)
    got, early = [], []
    for when in times:
        at = int(round((when - SCAN_BEAT / 2 / speed) * RATE)) - int(0.012 * RATE)
        lo = at - int(0.006 * RATE)
        if lo < 0 or at + int(0.09 * RATE) >= len(x):
            continue
        c = np.correlate(x[lo:at + len(short) + int(0.006 * RATE)], short, "valid")
        on = lo + int(np.argmax(c)) + int(0.012 * RATE)
        first, all_ = of(x[on - 1:on + int(0.07 * RATE)], RATE)
        gain = all_ / want_all
        before = np.diff(x[on - int(0.012 * RATE):on - int(0.002 * RATE)])
        got.append(10 * np.log10(first / (want_first * gain) + 1e-20))
        early.append(10 * np.log10(np.sum(before ** 2) * RATE / (want_first * gain) + 1e-20))
    return (float(np.mean(got)), float(min(got)), float(max(got)), float(max(early))) if got else (0.0, 0.0, 0.0, 0.0)


def scan_point(name, pct):
    speed = 1 + pct / 100
    tempo(1, pct)
    go_to(SCAN_AT["tones"] + 2)
    play()
    time.sleep(0.8)
    began = frames()
    cents, chord, high = beside_of(take(4.0), SCAN_TONES)
    if os.environ.get("TRACK_KEEP"):
        keep("scan-tones-%s-%g" % (name, pct), began, frames() - began)
    go_to(SCAN_AT["hits"] + 1)
    time.sleep(0.8)
    y = take(4.5)
    times = [v / 1000 for v in marks(y, RATE)]
    ppm, off = on_a_line(times, SCAN_BEAT / speed)
    mean, least, most, early = attacks(y, times, speed)
    return {"way": name, "tempo": pct, "cents": [round(float(v), 4) for v in cents], "chord": [round(v, 1) for v in chord], "high": [round(v, 1) for v in high], "attack": [round(mean, 2), round(least, 2), round(most, 2)],
            "early": round(early, 1), "clicks": len(times), "ppm": round(float(ppm), 1), "off": round(float(np.abs(off).max()), 2)}


def blocks_late(since):
    """Blocks that the sandbox's sound card got more than 50 ms after their time: it begins its clock anew then."""
    rec = np.fromfile(PCM + ".t", dtype="<u8")
    rec = rec[:len(rec) // 3 * 3].reshape(-1, 3).astype(np.int64)
    rec = rec[rec[:, 0] >= since]
    step = np.diff(rec[:, 2]) - rec[1:, 1] * 1000000000 // RATE
    return int((step > 1000000).sum()), len(rec)


def scan_long(name, pct, minutes):
    speed = 1 + pct / 100
    tempo(1, pct)
    go_to(SCAN_AT["long"] + 1)
    play()
    time.sleep(1.5)
    begin, count, piece, edge = frames(), int(minutes * 60 * RATE), 20 * RATE, RATE // 10  # each piece is read with a tenth of a second on both sides: a click can lie on its edge
    until(frames, lambda n: n >= begin + count + edge, minutes * 90 + 60, 2)
    win, hop = int(0.04 * RATE), RATE // 100
    w, turns, times, done = np.hanning(win), [], [], 0
    mark, top, missed = chirp(RATE), 0.0, 0
    step, reach = SCAN_BEAT / speed, int(0.02 * RATE)
    while done + piece <= count:
        x = pcm(begin + done - edge, piece + 2 * edge)[:, 0]
        carried = np.exp(-2j * np.pi * 1000 * (np.arange(piece + win) + done) / RATE) * x[edge:edge + piece + win]
        turns.append(np.angle(np.array([np.dot(carried[i:i + win], w) for i in range(0, piece, hop)])))
        size = 1 << int(np.ceil(np.log2(len(x) + len(mark))))
        f = np.fft.fft(x, size) * np.conj(np.fft.fft(mark, size))
        f[size // 2 + 1:] = 0
        f[:int(2500 * size / RATE)] = 0  # the tone under the clicks would pull at where they are found
        f[1:size // 2] *= 2
        e = np.abs(np.fft.ifft(f))[:len(x)]
        if not times:
            first = int(np.argmax(e[edge:edge + 2 * RATE] > e[edge:edge + 2 * RATE].max() / 2)) + edge
            times.append((first + int(np.argmax(e[first:first + reach])) - edge) / RATE)
            top = float(e[edge:edge + 2 * RATE].max())
        while True:  # each one where it is due after the one before
            due = int(round((times[-1] + step) * RATE)) - done + edge
            if due >= edge + piece:
                break
            k_ = due - reach + int(np.argmax(e[due - reach:due + reach]))
            u, v, z = e[k_ - 1:k_ + 2]
            if v > top / 5:
                times.append((done + k_ - edge + 0.5 * (u - z) / (u - 2 * v + z)) / RATE)
            else:
                times.append(times[-1] + step)
                missed += 1
        done += piece
    turn = np.unwrap(np.concatenate(turns))
    t = np.arange(len(turn)) * hop / RATE
    k, b = np.polyfit(t, turn, 1)
    hz = 1000 + k / (2 * np.pi)
    beside = (turn - k * t - b) / (2 * np.pi * hz) * RATE
    ticks = int((np.abs(beside[4:] - beside[:-4]) > 0.7).sum())
    ppm, off = on_a_line(times, SCAN_BEAT / speed)
    late, blocks = blocks_late(begin)
    return {"way": name, "tempo": pct, "long": round(done / RATE), "cents": round(float(1200 * np.log2(hz / 1000)), 5), "wander": round(float(np.abs(beside).max()), 2), "ticks": ticks,
            "clicks": len(times), "missed": missed, "ppm": round(float(ppm), 2), "off": round(float(np.abs(off).max()), 2),
            "off_at": round(times[int(np.abs(off).argmax())] - times[0], 1), "beyond4": int((np.abs(off) > 4).sum()), "late": late, "blocks": blocks}


def scan_note(row):
    with open(os.path.join(a.out, "scan.jsonl"), "a") as f:
        f.write(json.dumps(row) + "\n")


def case_scan():
    """Key Lock over the whole range of a tempo fader, as the official software has it and with Clean (#464)."""
    started()
    load_known("scan-44100.wav", 1)
    put("/Engine/Deck1/Track/KeyLock", "state", True)
    js("(tr('/Engine/Deck1/SpeedRange').string = %s, 1)" % json.dumps(os.environ.get("TRACK_SCAN_RANGE", "8")))
    tempos = [float(v) for v in os.environ.get("TRACK_SCAN", "0.1 -0.1 0.5 -0.5 1 -1 2 -2 4 -4 8 -8").split()]
    for name in os.environ.get("TRACK_WAYS", "stock clean").split():
        sound(name)
        for pct in tempos:
            row = scan_point(name, pct)
            scan_note(row)
            cents = max(row["cents"], key=abs)
            text = "%s, Key Lock on, %+.1f %%" % (name, pct)
            detail = "at most %+.4f cents from the key (%s); beside the chord %.1f dB (one line %.1f), beside the high tones %.1f dB (one line %.1f); kick's attack %+.2f dB (%+.2f to %+.2f), before it %.1f dB; %d clicks, at most %.2f samples beside (%+.1f ppm)" % (
                cents, " ".join("%+.3f" % v for v in row["cents"]), *row["chord"], *row["high"], *row["attack"], row["early"], row["clicks"], row["off"], row["ppm"])
            if name == "clean":
                wide = abs(pct) > 10  # so far out the stretcher itself puts a click further from its place, and at -50 % five of them are heard
                check(abs(cents) < 0.05 and row["high"][0] < -55 and (wide or (row["clicks"] >= 6 and row["off"] < 3)), text, detail)
            else:
                say("INFO", text, detail)
        say("INFO", "scan, %s done" % name)
    minutes = float(os.environ.get("TRACK_LONG", "10"))
    for name in os.environ.get("TRACK_LONG_WAYS", "clean").split() if minutes > 0 else []:
        sound(name)
        row = scan_long(name, 2.0, minutes)
        scan_note(row)
        text = "%s, Key Lock on, +2 %%, %d s of play" % (name, row["long"])
        if name == "clean":  # where its clicks lie is only told: on a tone the stretcher itself puts a click up to a quarter of a ms elsewhere, with Stock as well
            check(abs(row["cents"]) < 0.01 and row["ticks"] == 0 and row["missed"] == 0 and row["late"] == 0, text, json.dumps(row))
        else:
            say("INFO", text, json.dumps(row))
        guard = log_lines("the clean track sound:")
        check(not guard, "%s, %d s of play: the time guard did not step back and the card had no gap" % (name, row["long"]), guard[-3:])
    play(False)
    put("/Engine/Deck1/Track/KeyLock", "state", False)
    tempo(1, 0)


def case_keylock():
    """A tone at a changed tempo with Key Lock on. The official time stretcher ends in a curve through four samples: a second tone 84 Hz beside the real
    one (keylock_curve.h)."""
    for song in ("steady-44100", "steady-48000"):
        load_song(song + ".wav")
        put("/Engine/Deck1/Track/KeyLock", "state", True)
        for pct, back in ((0, False), (2, False), (-6, False), (7.9, False), (2, True)):
            line, worst_clean = [], -200.0
            for name in ("stock", "clean"):
                sound(name)
                for k, hz in enumerate(TONES[:2]):
                    tempo(1, pct)
                    go_to(20 + 12 * k + (6 if back else 2))
                    play()
                    time.sleep(0.5)
                    if back:
                        put("/Engine/Deck1/Track/Bleep", "state", True)
                        time.sleep(0.5)
                    x = take(2.0 if back else 3.5)
                    if back:
                        put("/Engine/Deck1/Track/Bleep", "state", False)
                    # Half a second at a time: on a busy host the sound card misses a block now and then, and the piece with the gap says nothing about the tone.
                    got = []
                    for piece in np.array_split(x, int(2 * len(x) / RATE)):
                        s, bin_ = spectrum(piece), RATE / len(piece)
                        at = int(round(hz / bin_))
                        tone = at - 20 + int(np.argmax(s[at - 20:at + 21]))
                        rest = s.copy()
                        rest[:int(3000 / bin_)] = 0
                        rest[tone - 20:tone + 21] = 0
                        rest[int(20000 / bin_):] = 0
                        worst = int(np.argmax(rest))
                        got.append((20 * np.log10(rest[worst] / s[tone] + 1e-12), 20 * np.log10(s[tone] / 0.4), tone * bin_, worst * bin_))
                    got.sort()
                    beside, loud, tone, worst = got[len(got) // 2]
                    if name == "clean":
                        worst_clean = max(worst_clean, beside)
                    line.append("%s %d Hz: %.0f Hz, %.2f dB, beside it %.1f dB at %d Hz (best and worst half second %.1f, %.1f)" % (name, hz, tone, loud, beside, worst, got[0][0], got[-1][0]))
            text = "%s, Key Lock on, %+.1f %%%s" % (song, pct, ", backwards" if back else "")
            check(worst_clean < (-55 if back else -70), text + ": one tone, not two", "; ".join(line))
        play(False)
    tempo(1, 0)
    check(log_lines("decks with key lock are read through"), "the hook has the end of the time stretcher")


def tone_of(x, hz):
    """The pitch of a tone near hz, and where its sound jumps by a part of a sample and more: (Hz, [seconds]). In steps of 10 ms, which are whole waves of 1 kHz."""
    n = RATE // 100
    x = x[:len(x) // n * n]
    z = (x * np.exp(-2j * np.pi * hz * np.arange(len(x)) / RATE)).reshape(-1, n).mean(1)
    step = np.angle(z[1:] * np.conj(z[:-1]))
    usual = np.median(step)
    odd = np.flatnonzero(np.abs(step - usual) > 0.3 * 2 * np.pi * hz / RATE)
    jumps = [int(i) for k, i in enumerate(odd) if k == 0 or i - odd[k - 1] > 3]
    calm = np.ones(len(step), bool)
    calm[odd] = False
    return hz + float(step[calm].mean()) * 100 / (2 * np.pi), [round((i + 1) / 100, 2) for i in jumps]


def case_middle():
    """Key Lock on and the tempo fader in the middle, or a hair beside it. Engine takes the fader's 14 bits two by two: in a range of 8 % they are 0.002 % apart, -0.0005 % at 8191 and
    8192 and +0.0015 % at 8193 and 8194, in a range of 4 % half of that. Nearer to 0 than 0.001 % is 0 for a deck with Key Lock."""
    seconds, lock = float(os.environ.get("TRACK_SECONDS", "10")), os.environ.get("TRACK_LOCKS", "1") != "0"  # without Key Lock the pitch is the deck's speed
    for song in os.environ.get("TRACK_SONGS", "middle-44100 middle-48000").split():
        load_song(song + ".wav")
        put("/Engine/Deck1/Track/KeyLock", "state", lock)
        js("(tr('/Engine/Deck1/SpeedRange').string = %s, 1)" % json.dumps(os.environ.get("TRACK_RANGE", "4")))
        for at in os.environ.get("TRACK_AT", "8192 8193 8196 +0.05").split():
            for name in os.environ.get("TRACK_WAYS", "stock clean").split():
                if name != "official":
                    sound(name)
                play(False)
                if at[0] in "+-":
                    tempo(1, float(at))
                else:
                    js("(tr('/Engine/Deck1/Speed').value = %s / 16383, 1)" % at)
                speed = js("[tr('/Engine/Deck1/Speed').value, tr('/Engine/Deck1/SpeedRange').string, tr('/Engine/Deck1/Speed').string]")
                go_to(21)
                play()
                time.sleep(1.5)
                hz, jumps = tone_of(take(seconds), 1000)
                go_to(62)
                time.sleep(1.0)
                x = take(3)
                s, bin_ = spectrum(x), RATE / len(x)
                peak = int(round(7000 / bin_)) - 60
                peak += int(np.argmax(s[peak:peak + 121]))
                rest = s.copy()
                rest[:int(3000 / bin_)] = 0
                rest[peak - 40:peak + 41] = 0
                worst = int(np.argmax(rest[:int(20000 / bin_)]))
                off = (hz / 1000 - 1) * 1e6
                text = "%s, Key Lock %s, fader at %s, %s" % (song, "on" if lock else "off", at, name)
                detail = "1 kHz is %.4f Hz (%+.1f millionths), %d jumps in %d s %s; beside 7 kHz %.1f dB at %d Hz; the fader says %s" % (
                    hz, off, len(jumps), seconds, jumps[:8], 20 * np.log10(rest[worst] / s[peak] + 1e-12), worst * bin_, speed)
                check(-10 < off < 1000 and not jumps and rest[worst] < 1e-4 * s[peak], text, detail) if lock and name == "clean" else say("INFO", text, detail)
        play(False)
    put("/Engine/Deck1/Track/KeyLock", "state", False)
    js("(tr('/Engine/Deck1/SpeedRange').string = '8', 1)")
    tempo(1, 0)


BEAT_PAIR = 2 if a.board in ("JP20", "JP21", "JC11", "JC11S") else 1  # the output pair that carries deck 2: the headphones, or a player's second layer


def case_beat():
    """Deck 1 leads without Key Lock: what is heard there is Engine's own place. Deck 2 follows it in SYNC, with Key Lock."""
    if a.board not in ("JP07", "JP08", "JP13", "JP14"):
        for path, field, value in (("Channel1/PFL", "state", False), ("Channel2/PFL", "state", True), ("Channel1/Fader", "value", 1.0), ("Channel2/Fader", "value", 0.0),
                                   ("Channel1/Volume/Level", "value", 1.0), ("Channel2/Volume/Level", "value", 0.0), ("Cue/CueMix/Blend", "value", 0.0),
                                   ("Cue/Volume/Level", "value", 0.7), ("Output/Volume/Level", "value", 0.7), ("Crossfader", "value", 0.5)):
            try:
                put("/Engine/Mixer/" + path, field, value)
            except RuntimeError as e:
                say("INFO", "mixer", repr(e)[:120])
    seconds, window = float(os.environ.get("TRACK_BEAT", "40")), 5.0

    def tap_(path):
        put(path, "state", True)
        time.sleep(0.1)
        put(path, "state", False)

    def apart(n, begin=None):
        """The beats of deck 2 after those of deck 1 in ms, in n pieces of 5 s, as they are played."""
        out, at = [], frames() if begin is None else begin
        for i in range(n):
            count = int(window * RATE)
            until(frames, lambda f: f >= at + count, window * 20 + 20, 0.1)
            with open(PCM, "rb") as f:
                f.seek(at * 4 * a.channels)
                x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
            one, two = marks(x[:, 0], RATE), marks(x[:, 2 * BEAT_PAIR], RATE)
            if len(one) > 2 and len(two) > 2:
                d = np.array([two[np.argmin(np.abs(two - t))] - t for t in one[1:-1]])
                out.append((float(np.median(d)), float(np.abs(d - np.median(d)).max())))
            at += count
        return out

    pairs = os.environ.get("TRACK_BEATS", "beat128:beat128:2 beat128:beat128:-6 beat128:beat128:0.02 beat128:beat128:7.9 beat12793:beat12631:0 beat126-48:beat126-48:2").split()
    for pair in pairs:
        lead, follow, pct = pair.split(":")
        load_song(lead + ".wav", 1), load_song(follow + ".wav", 2)
        for name in os.environ.get("TRACK_WAYS", "stock clean").split():
            sound(name)
            for d, lock in ((1, False), (2, True)):
                put("/Engine/Deck%d/Play" % d, "state", False)
                put("/Engine/Deck%d/Track/KeyLock" % d, "state", lock)
                go_to(4, d)
            tempo(1, float(pct))
            time.sleep(0.5)
            put("/Engine/Deck1/Play", "state", True)
            tap_("/Engine/Deck1/RequestMaster")
            put("/Engine/Deck2/Play", "state", True)
            time.sleep(0.5)
            tap_("/Engine/Deck2/Sync")
            time.sleep(4)
            got = apart(max(2, int(seconds / window)))
            text = "%s, leader %s %+.2f %%, follower %s with Key Lock" % (name, lead, float(pct), follow)
            if not got:
                check(False, text, "no beats heard")
                continue
            mid, n = np.array([g[0] for g in got]), max(1, len(got) // 5)
            detail = "first fifth %+.3f ms, last fifth %+.3f, all between %+.3f and %+.3f, a single beat up to %.3f off; Engine says %s" % (
                np.median(mid[:n]), np.median(mid[-n:]), mid.min(), mid.max(), max(g[1] for g in got), js("[1,2].map(d=>tr('/Engine/Deck'+d+'/CurrentBPM').string||tr('/Engine/Deck'+d+'/CurrentBPM').unnormalized).join()"))
            if name == "clean":
                check(abs(np.median(mid[:n]) - np.median(mid[-n:])) < 0.1 and mid.max() - mid.min() < 0.15, text + ": the beat stays", detail)
            else:
                say("INFO", text, detail)
            if pair == pairs[0]:  # the leader's tempo is moved by hand
                begin = frames()
                for i in range(60):
                    tempo(1, float(pct) + 3 * np.sin(i / 5.0))
                    time.sleep(0.1)
                tempo(1, float(pct))
                time.sleep(1)
                moved = apart(1, begin)
                rest = apart(2)
                turns = []
                for lock in (False, True, False, True):  # and Key Lock is switched while it plays
                    put("/Engine/Deck2/Track/KeyLock", "state", lock)
                    time.sleep(2.5)
                    turns += [round(g[0], 3) for g in apart(1)]
                say("INFO", name + ", Key Lock of deck 2 off, on, off, on", "%s ms" % turns)
                say("INFO", name + ", the leader's tempo moves by +-3 %", "while it moves %s, after it %s (ms, and the furthest single beat)" % ([tuple(round(v, 3) for v in g) for g in moved], [tuple(round(v, 3) for v in g) for g in rest]))
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)
    tempo(1, 0)


SAME_BANDS = ((85, 120), (900, 1100), (2700, 3300), (7200, 8800), (11000, 13000))


def together(one, two):
    """Two decks with the same song: how loud they are together, over one of them, by band and for every 0.2 s; the same when the second is laid on the first,
    in dB for each band; and the place of the second for every second, in samples behind the first."""
    n, look = len(one) // RATE * RATE, RATE // 5
    one, two = one[:n], two[:n]
    f, a_, b_ = np.fft.rfftfreq(n, 1 / RATE), np.fft.rfft(one), np.fft.rfft(two)

    def behind(x, y, reach):
        size = 2 * len(x)
        g = np.fft.rfftfreq(size, 1 / RATE)
        c = np.fft.irfft(np.conj(np.fft.rfft(x, size)) * np.fft.rfft(y, size) * (g > 300) * (g < 12000), 8 * size)
        c = np.concatenate([c[-8 * reach:], c[:8 * reach + 1]])
        return (int(np.argmax(c)) - 8 * reach) / 8

    more = behind(one[:10 * RATE], two[:10 * RATE], 2400)
    near = int(round(more))
    track = [near + behind(one[i:i + RATE], two[i + near:i + near + RATE], 200) for i in range(max(0, -near), n - RATE - abs(near), RATE)]

    def levels(b2):
        rows = []
        for lo, hi in SAME_BANDS:
            band = (f >= lo) * (f < hi)
            u, v = np.fft.irfft(a_ * band, n), np.fft.irfft(b2 * band, n)
            v *= np.sqrt(np.mean(u ** 2) / max(np.mean(v ** 2), 1e-20))
            rows.append([10 * np.log10(2 * np.sum((u[i:i + look] + v[i:i + look]) ** 2) / max(np.sum(u[i:i + look] ** 2 + v[i:i + look] ** 2), 1e-20) + 1e-9) for i in range(0, n - look + 1, look)])
        return np.array(rows)
    return levels(b_), [float(10 * np.log10(np.mean(10 ** (r / 10)))) for r in levels(b_ * np.exp(2j * np.pi * f * more / RATE))], track


def route(one, two):
    """Consoles: deck `one` in the main output, deck `two` in the headphones; both go through the same mixer. A player has a pair of outputs for each layer."""
    if a.board in ("JP07", "JP08", "JP13", "JP14"):
        return
    rows = [("Channel%d/%s" % (n, path), field, value) for n in (1, 2, 3, 4) for path, field, value in
            (("PFL", "state", n == two), ("Fader", "value", float(n == one)), ("Volume/Level", "value", float(n == one)))]
    for path, field, value in rows + [("Cue/CueMix/Blend", "value", 0.0), ("Cue/Volume/Level", "value", 0.7), ("Output/Volume/Level", "value", 0.7), ("Crossfader", "value", 0.5)]:
        try:
            put("/Engine/Mixer/" + path, field, value)
        except RuntimeError as e:
            if "Channel3" not in path and "Channel4" not in path:
                say("INFO", "mixer", repr(e)[:120])


def same_begin(both=True):
    """Two decks with the same song, each on a pair of outputs of its own; Quantize on. both: deck 2 gets it, too."""
    route(1, 2)
    js("(function(){for(const p of ['/Engine/Deck1/Quantize','/Engine/Deck2/Quantize','/Engine/Master/QuantizeEnabled','/Client/Preferences/Profile/Application/QuantizeToGrid']){"
       "const t=tr(p);if(t&&t.state!==undefined)t.state=true}return 1})()")
    song = os.environ.get("TRACK_SONG", "same-44100")
    started()
    load_known(song + ".wav", 1)
    if both:
        load_known(song + ".wav", 2)


def tap(path):
    put(path, "state", True)
    time.sleep(0.1)
    put(path, "state", False)


def on_both(path):
    """In one moment: Quantize lets the two go at the same beat."""
    js("(function(){for(const d of [1,2]){const t=tr('/Engine/Deck'+d+'/Track/%s');t.state=true;later(80,\"tr('/Engine/Deck\"+d+\"/Track/%s').state=false\")}return 1})()" % (path, path))


def same_place():
    """Deck 2 goes to where deck 1 is, and SYNC, pressed anew, puts it on the beat."""
    rate = 48000 if "48000" in os.environ.get("TRACK_SONG", "") else 44100
    for _ in range(8):
        js("(function(){const p=tr('/Engine/Deck1/Track/TrackPosition').unnormalized+%d,l=tr('/Engine/Deck1/Track/TrackLength').unnormalized;tr('/Engine/Deck2/Track/SetSongPosition').value=p/l;return 1})()" % int(0.02 * rate))
        time.sleep(0.3)
        tap("/Engine/Deck2/UnSync")
        time.sleep(0.2)
        tap("/Engine/Deck2/Sync")
        time.sleep(2)
        one, two = (float(v) for v in str(js("[1,2].map(d=>tr('/Engine/Deck'+d+'/Track/TrackPosition').unnormalized).join()")).split(","))
        if abs(two - one) < 0.12 * rate:
            return
    say("INFO", "same", "deck 2 is not beside deck 1: %.0f and %.0f" % (one, two))


def same_start(pct, lock_1, lock_2, second=4):
    for d, lock in ((1, lock_1), (2, lock_2)):
        put("/Engine/Deck%d/Play" % d, "state", False)
        put("/Engine/Deck%d/Track/KeyLock" % d, "state", lock)
        go_to(second, d)
    tempo(1, pct)
    time.sleep(0.5)
    put("/Engine/Deck1/Play", "state", True)
    tap("/Engine/Deck1/RequestMaster")
    put("/Engine/Deck2/Play", "state", True)
    time.sleep(0.5)
    same_place()


def two_decks(seconds):
    at, count = frames(), int(seconds * RATE)
    until(frames, lambda n: n >= at + count, seconds * 20 + 20, 0.1)
    with open(PCM, "rb") as f:
        f.seek(at * 4 * a.channels)
        x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
    return x[:, 0].copy(), x[:, 2 * BEAT_PAIR].copy()


def same_look(text, seconds, floor=None):
    rows, laid, track = together(*two_decks(seconds))
    mean = [float(10 * np.log10(np.mean(10 ** (r / 10)))) for r in rows]
    low, moves = [float(np.percentile(r, 5)) for r in rows], [float(np.sqrt(np.mean(np.diff(r) ** 2))) for r in rows]
    with open(os.path.join(a.out, "same.jsonl"), "a") as f:
        f.write(json.dumps({"what": text, "mean": mean, "low": low, "moves": moves, "laid": laid, "track": track}) + "\n")
    detail = "together over one, at 100 Hz, 1, 3, 8, 12 kHz: mean %s, lowest 5 %% %s, from look to look %s dB; deck 2 %+.2f samples behind, %.2f to and fro; laid on deck 1 %s dB" % (
        *[" ".join("%+.1f" % v for v in w) for w in (mean, low, moves)], np.median(track), np.ptp(track), " ".join("%+.2f" % v for v in laid))
    if floor is None:
        say("INFO", text, detail)
    else:
        check(min(mean) > floor, text, detail)


def case_same():
    same_begin()
    cue, long_ = False, float(os.environ.get("TRACK_BEAT", "60"))
    for name in os.environ.get("TRACK_WAYS", "stock clean").split():  # `official`: a software that has no Track Sound
        if name != "official":
            sound(name)
        for lock in [bool(int(v)) for v in os.environ.get("TRACK_LOCKS", "0 1").split()]:
            for pct in [float(v) for v in os.environ.get("TRACK_SAME", "1.5 -6").split()]:
                same_start(pct, lock, lock)
                floor, text = 5.5 if name == "clean" else None, "%s, two decks %s Key Lock, %+.1f %%, " % (name, "with" if lock else "without", pct)
                same_look(text + "SYNC pressed", long_, floor)
                if js("tr('/Engine/Deck1/Track/QuickCue1')?1:0"):
                    if not cue:  # the first time it is set
                        cue = True
                        on_both("QuickCue1")
                        time.sleep(3)
                    on_both("QuickCue1")
                    time.sleep(4)
                    same_look(text + "after a hot cue", 12, floor)
                if js("tr('/Engine/Deck1/Track/BeatJump/JumpForward')?1:0"):
                    tap("/Engine/Deck1/Track/BeatJump/JumpForward")
                    time.sleep(1.5)
                    tap("/Engine/Deck2/Track/BeatJump/JumpForward")
                    time.sleep(2.5)
                    same_look(text + "after a beat jump of the leader, then deck 2", 12, floor)
                for i in range(60):
                    tempo(1, pct + 3 * np.sin(i / 5.0))
                    time.sleep(0.1)
                tempo(1, pct)
                time.sleep(2.5)
                same_look(text + "after the tempo has moved by +-3 %", 12, floor)
        if name == "clean" and lock:  # and the choice is made while they play
            sound("stock"), sound("clean")
            time.sleep(1)
            same_look(text + "Track Sound to Stock and back", 8, floor)
    if "mixed" in os.environ.get("TRACK_ALSO", ""):  # one with Key Lock, one without
        for locks in ((True, False), (False, True)):
            same_start(1.5, *locks)
            same_look("one deck with Key Lock (%s), one without, +1.5 %%" % ("the leader" if locks[0] else "deck 2"), 20)
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)
    tempo(1, 0)


def pace(x, pct):
    """How evenly a deck without Key Lock plays the song at a tempo it is to have: for every twentieth of a second, how many samples it is beside a straight line."""
    import wave
    with wave.open("%s/media/STICK/music/%s.wav" % (a.root, os.environ.get("TRACK_SONG", "same-44100")), "rb") as w:
        sr, n = w.getframerate(), w.getnframes()
        raw = np.frombuffer(w.readframes(n), np.uint8).reshape(-1, 6)[:, :3]
    q = (raw[:, 0].astype(np.int32) | raw[:, 1].astype(np.int32) << 8 | raw[:, 2].astype(np.int32) << 16)
    q = np.where(q >= 1 << 23, q - (1 << 24), q) / 8388608.0
    way = (1 + pct / 100) * sr / RATE
    y = np.interp(np.arange(int(len(q) / way)) * way, np.arange(len(q)), q)
    m = RATE
    size = 1 << int(np.ceil(np.log2(len(y) + m)))
    c = np.fft.irfft(np.fft.rfft(y, size) * np.conj(np.fft.rfft(x[:m], size)), size)
    begin, piece, got, now = int(np.argmax(c[:len(y) - m])), RATE // 20, [], 0
    for i in range(0, len(x) - piece, piece):
        at = begin + i + now
        if at < 300 or at + piece + 300 > len(y):
            break
        k = np.correlate(y[at - 200:at + piece + 200], x[i:i + piece], "valid")
        j = int(np.argmax(k))
        part = 0.5 * (k[j - 1] - k[j + 1]) / (k[j - 1] - 2 * k[j] + k[j + 1]) if 0 < j < len(k) - 1 else 0
        got.append(now + j - 200 + part)
        now += j - 200
    return np.array(got)


def case_lead():
    """The master's tempo is moved by hand, small steps and large ones, and the two are the same sound again; and a master that is paused, scratched, looped or
    changed does not pull the other deck about."""
    same_begin()
    if os.environ.get("TRACK_WAYS", "clean") != "official":
        sound("clean")
    for lock in [bool(int(v)) for v in os.environ.get("TRACK_LOCKS", "0 1").split()]:
        same_start(1.5, lock, lock)
        text = "two decks %s Key Lock, " % ("with" if lock else "without")
        for what, steps in (("five small steps of the master's tempo", [(1.5 + 0.1 * i, 0.5) for i in range(1, 6)]), ("+3 % and back", [(4.5, 1.5), (1.5, 0.1)]),
                            ("-3 % and back", [(-1.5, 1.5), (1.5, 0.1)]), ("moved up slowly and left there", [(1.5 + 0.05 * i, 0.05) for i in range(1, 41)])):
            for pct, wait in steps:
                tempo(1, pct)
                time.sleep(wait)
            time.sleep(2)
            same_look(text + what, 20, 5.5)
    path = "/Engine/Deck1/"

    def scratch():
        put(path + "ExternalScratchWheelScratchEnable", "state", True)
        put(path + "ExternalScratchWheelTouch", "state", True)
        for i in range(60):
            js("(tr('%sExternalScratchWheelMove').%sValue(120,0,0,false,true,0),1)" % (path, "inc" if i // 6 % 2 else "dec"))
        put(path + "ExternalScratchWheelTouch", "state", False)

    def loop(size):
        put(path + "Track/AutoLoopIndex", "index", size)
        tap(path + "Track/AutoLoopEnable")
        time.sleep(6)
        tap(path + "Track/AutoLoopEnable")

    def slip():
        put(path + "Track/SlipMode", "state", True)
        time.sleep(0.2)
        tap(path + "Track/BeatJump/JumpForward")
        time.sleep(3)
        put(path + "Track/SlipMode", "state", False)

    for what, do in (("nothing", lambda: time.sleep(6)), ("paused and on again", lambda: (put(path + "Play", "state", False), time.sleep(5), put(path + "Play", "state", True))),
                     ("scratched", lambda: (scratch(), scratch())), ("in a loop of an eighth", lambda: loop(2)), ("in the shortest loop", lambda: loop(0)), ("in slip", slip),
                     ("no longer the master", lambda: (tap("/Engine/Deck2/RequestMaster"), time.sleep(3), tap(path + "RequestMaster"), time.sleep(3)))):
        same_start(1.5, False, False)
        box = []
        t = threading.Thread(target=lambda: box.append(two_decks(10)))
        t.start()
        time.sleep(1)
        try:
            do()
        except RuntimeError as e:
            say("INFO", "the master " + what, repr(e)[:120])
        t.join()
        got = pace(box[0][1], 1.5)
        goes = np.diff(got)
        say("INFO", "deck 2 while the master is %s" % what, "in 10 s it goes from %+.2f to %+.2f samples beside its own straight line; the most in a twentieth of a second %.2f samples (%.3f %%), %d times more than a tenth of a sample" % (
            got[0], got[-1], np.abs(goes).max(), np.abs(goes).max() / (RATE / 20) * 100, int((np.abs(goes) > 0.1).sum())))
        with open(os.path.join(a.out, "lead.jsonl"), "a") as f:
            f.write(json.dumps({"what": what, "track": [round(float(v), 3) for v in got]}) + "\n")
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)
    tempo(1, 0)


def deck_state(d):
    """What Engine says of a deck: song, playing, Key Lock, tempo, and whether SYNC holds it."""
    return js("(function(){const g=(p,k)=>{const t=tr('/Engine/Deck%d/'+p);return t?t[k]:null};return {song:g('Track/FileName','string'),plays:g('Play','state'),lock:g('Track/KeyLock','state'),"
              "speed:g('Speed','value'),at:g('Track/TrackPosition','unnormalized'),sync:(function(){try{const c=PlanckGUI.deck[%d].syncInfoViewController;return [c.showSyncActiveColor,c.syncLeadEnabled]}catch(e){return String(e).slice(0,60)}})()}})()" % (d, d - 1))


def beside(times=6, every=1.0):
    """Where both decks are, read in one moment, several times: how far deck 2 is from deck 1 in ms of the song, and how much further it goes in a second."""
    got = []
    for _ in range(times):
        v = [float(x) for x in str(js("[tr('/Engine/Deck1/Track/TrackPosition').unnormalized,tr('/Engine/Deck2/Track/TrackPosition').unnormalized,"
                                      "(tr('/Engine/Deck1/OriginalBPM')||{unnormalized:0}).unnormalized,(tr('/Engine/Deck2/OriginalBPM')||{unnormalized:0}).unnormalized].join()")).split(",")]
        got.append(((v[1] - v[0]) / 44.1, v[2], v[3], v[0] / 44100))
        time.sleep(every)
    return "deck 2 from deck 1 " + " ".join("%+.0f" % g[0] for g in got) + " ms; the song has %.4f BPM on deck 1 and %.4f on deck 2; deck 1 went %.2f s" % (got[-1][1], got[-1][2], got[-1][3] - got[0][3])


def case_double():
    """Instant Double: a song plays on deck 1, LOAD is pressed twice on deck 2, which then plays the same song from the same place. Is it the same sound? With and without
    Key Lock (TRACK_LOCKS), with SYNC on or off before (TRACK_HELD), at several tempos (TRACK_SAME), TRACK_ROUNDS times each. Deck 1's song has been analysed before; when both decks
    analyse a new song at the same moment one of them can end without a beat grid, and SYNC then goes by 120 BPM (official as well)."""
    same_begin(False)
    way, song, rounds = os.environ.get("TRACK_WAYS", "clean"), os.environ.get("TRACK_SONG", "same-44100"), int(os.environ.get("TRACK_ROUNDS", "3"))
    if way != "official":
        sound(way)
    for lock in [bool(int(v)) for v in os.environ.get("TRACK_LOCKS", "0 1").split()]:
        for held in [bool(int(v)) for v in os.environ.get("TRACK_HELD", "1").split()]:
            for pct in [float(v) for v in os.environ.get("TRACK_SAME", "0 1.5 -3").split()]:
                text, got = "%s, Instant Double %s Key Lock, SYNC %s, %+.1f %%" % (way, "with" if lock else "without", "on" if held else "off", pct), []
                for r in range(rounds):
                    for d in (1, 2):
                        put("/Engine/Deck%d/Play" % d, "state", False)
                        tap("/Engine/Deck%d/UnSync" % d)
                    load_any(os.environ.get("TRACK_OTHER", "low") + ".wav", 2)
                    for d in (1, 2):
                        put("/Engine/Deck%d/Track/KeyLock" % d, "state", lock)
                    tempo(1, pct), tempo(2, pct)
                    go_to(4 + 7.3 * r)
                    time.sleep(0.3)
                    put("/Engine/Deck1/Play", "state", True)
                    if held:
                        tap("/Engine/Deck1/RequestMaster"), tap("/Engine/Deck1/Sync"), tap("/Engine/Deck2/Sync")
                    time.sleep(1.37)
                    tap("/Engine/Deck2/InstantDouble/Sync")
                    if not until(lambda: deck_state(2), lambda v: song in (v["song"] or "") and v["plays"], 15, 0.1):
                        say("FAIL", text, "deck 2 did not get the song")
                        continue
                    time.sleep(2)
                    rows, laid, track = together(*two_decks(6))
                    got.append(([float(10 * np.log10(np.mean(10 ** (x / 10)))) for x in rows], [float(np.percentile(x, 5)) for x in rows],
                                [float(np.sqrt(np.mean(np.diff(x) ** 2))) for x in rows], float(np.median(track))))
                    with open(os.path.join(a.out, "double.jsonl"), "a") as f:
                        f.write(json.dumps({"what": text, "round": r, "mean": got[-1][0], "low": got[-1][1], "moves": got[-1][2], "laid": laid, "track": track}) + "\n")
                if not got:
                    continue
                show = lambda v: " ".join("%+.1f" % x for x in v)
                detail = "%d times; together over one, at 100 Hz, 1, 3, 8, 12 kHz: mean %s, the lowest 5 %% of the worst time %s, moves from look to look by up to %s dB; deck 2 %s samples behind; %s" % (
                    len(got), show(np.mean([g[0] for g in got], 0)), show(np.min([g[1] for g in got], 0)), " ".join("%.1f" % x for x in np.max([g[2] for g in got], 0)),
                    " ".join("%+.2f" % g[3] for g in got), beside(2, 0.5))
                check(min(min(g[0]) for g in got) > 5.5, text, detail) if way == "clean" else say("INFO", text, detail)
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)
    tempo(1, 0)


def case_doubles():
    """Instant Double out of the states a DJ can be in: which deck, a loop, backwards, slip, a paused deck. What the second deck does then, and how many samples it is behind."""
    song, other = os.environ.get("TRACK_SONG", "same-44100"), os.environ.get("TRACK_OTHER", "low") + ".wav"
    same_begin(False)
    load_known(song + ".wav", 2)  # the library has it from here on
    way = os.environ.get("TRACK_WAYS", "clean")
    if way != "official":
        sound(way)
    look = lambda d: js("(function(){const e=q=>tr('/Engine/Deck%d/'+q)||{};return {plays:e('PlayState').state,backwards:e('Track/Direction').state,loop:e('Track/LoopEnableState').state,"
                        "slip:e('Track/SlipModeActive').state,at:+(+e('Track/TrackPosition').unnormalized).toFixed(1),bpm:+(+e('CurrentBPM').unnormalized).toFixed(3)}})()" % d)

    def loop(size):
        def do(d):
            put("/Engine/Deck%d/Track/AutoLoopIndex" % d, "index", size)
            tap("/Engine/Deck%d/Track/AutoLoopEnable" % d)
        return do

    def slip(d):
        put("/Engine/Deck%d/Track/SlipMode" % d, "state", True)
        time.sleep(0.2)
        tap("/Engine/Deck%d/Track/BeatJump/JumpForward" % d)

    def backwards(d):
        put("/Engine/Deck%d/Track/Direction" % d, "state", not js("tr('/Engine/Deck%d/Track/Direction').state" % d))
    cases = {"plain": None, "loop": loop(5), "slip": slip, "jumped": lambda d: tap("/Engine/Deck%d/Track/BeatJump/JumpForward" % d), "backwards": backwards, "paused": None}
    for src, dst in [tuple(int(v) for v in w.split(">")) for w in os.environ.get("TRACK_PAIRS", "1>2 2>1").split()]:
        route(src, dst)
        # the double may take any deck that has a song: only the one it is to come from keeps its own
        js("(function(){for(const d of [1,2,3,4]){const t=tr('/Engine/Deck'+d+'/Play');if(t&&t.state!==undefined)t.state=false;const u=tr('/Engine/Deck'+d+'/Track/Unload');"
           "if(d!==%d&&u&&u.state!==undefined){u.state=true;u.state=false}}return 1})()" % src)
        time.sleep(1.5)
        for lock in [bool(int(v)) for v in os.environ.get("TRACK_LOCKS", "0").split()]:
            for what in os.environ.get("TRACK_DOUBLES", " ".join(cases)).split():
                for d in (src, dst):
                    put("/Engine/Deck%d/Play" % d, "state", False)
                    tap("/Engine/Deck%d/UnSync" % d)
                    put("/Engine/Deck%d/Track/SlipMode" % d, "state", False)
                    if js("tr('/Engine/Deck%d/Track/LoopEnableState').state" % d):
                        tap("/Engine/Deck%d/Track/AutoLoopEnable" % d)
                load_any(other, dst)
                if js("tr('/Engine/Deck%d/Track/FileName').string" % src) != song + ".wav":
                    load_known(song + ".wav", src)
                    load_any(other, dst)
                for d in (src, dst):
                    put("/Engine/Deck%d/Track/KeyLock" % d, "state", lock)
                    tempo(d, 1.5)
                go_to(14.3, src)
                time.sleep(0.3)
                if what != "paused":
                    put("/Engine/Deck%d/Play" % src, "state", True)
                time.sleep(1.1)
                if cases[what]:
                    cases[what](src)
                time.sleep(0.53)
                tap("/Engine/Deck%d/InstantDouble/Sync" % dst)
                text = "%s, Instant Double from deck %d to %d, %s%s, SYNC off, +1.5 %%" % (way, src, dst, what, ", with Key Lock" if lock else "")
                if not until(lambda: deck_state(dst), lambda v: song in (v["song"] or ""), 15, 0.1):
                    say("FAIL", text, "deck %d did not get the song" % dst)
                    continue
                time.sleep(1.5)
                one, two = look(src), look(dst)
                if what == "paused":  # it stands where the other one stands
                    check(not two["plays"] and abs(one["at"] - two["at"]) < 2, text, "%s | %s" % (one, two))
                    continue
                if what == "backwards":  # the second deck plays forwards, as officially
                    say("INFO", text, "%s | %s" % (one, two))
                    backwards(src)
                    continue
                x, y = two_decks(3)
                if src > dst and a.board in ("JP07", "JP08", "JP13", "JP14"):
                    x, y = y, x
                rows, laid, track = together(x, y)
                mean = [float(10 * np.log10(np.mean(10 ** (r / 10)))) for r in rows]
                detail = "%+.2f samples behind; together over one, at 100 Hz, 1, 3, 8, 12 kHz: %s | %s | %s" % (float(np.median(track)), " ".join("%+.1f" % v for v in mean), one, two)
                check(min(mean) > 5.5 and one["loop"] == two["loop"], text, detail) if way == "clean" else say("INFO", text, detail)
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)


def library_rows(name):
    """What the libraries on the drive and in the unit have about a file."""
    import glob
    import sqlite3
    out = []
    for db in glob.glob(a.root + "/media/STICK/**/m.db", recursive=True) + glob.glob(a.root + "/data/**/m.db", recursive=True):
        try:
            c = sqlite3.connect("file:%s?mode=ro" % db.replace(" ", "%20"), uri=True, timeout=5)
            rows = c.execute("SELECT id, path, filename, title, bpm, bpmAnalyzed, isAnalyzed, length FROM Track WHERE path LIKE ?", ("%" + name,)).fetchall()
            n = c.execute("SELECT COUNT(*) FROM Track").fetchone()[0]
            c.close()
        except Exception as e:
            rows, n = repr(e)[:120], -1
        out.append("%s has %s tracks: %s" % (db[len(a.root):].replace("/Engine Library/Database2/m.db", ""), n, rows))
    return " || ".join(out)


def case_look():
    """Which song, tempo and grid the decks have, step by step, while one is loaded, another beside it and then doubled. Only looks."""
    def show(what):
        say("INFO", what, js("[1,2].map(d=>{const g=(p,k)=>{const t=tr('/Engine/Deck'+d+'/'+p);return t?t[k]:null};return ['deck '+d,g('Track/FileName','string'),g('Track/SongName','string'),'loaded '+g('Track/SongLoaded','state'),"
                             "'analysed '+g('Track/SongAnalyzed','state'),'original '+(+g('OriginalBPM','unnormalized')).toFixed(3),'now '+(+g('CurrentBPM','unnormalized')).toFixed(3),'speed '+(+g('Speed','value')).toFixed(5),"
                             "'range '+g('SpeedRange','string'),'sync '+g('SyncMode','string'),'master '+g('DeckIsMaster','state'),'plays '+g('Play','state')].join(' ')}).concat(['master tempo '+(+(tr('/Engine/Master/MasterTempo')||{}).unnormalized).toFixed(3)]).join(' | ')"))
    song = os.environ.get("TRACK_SONG", "same-44100") + ".wav"
    started()
    show("before")
    if os.environ.get("TRACK_KNOWN", "1") == "1":
        load_known(song, 1)
    else:
        say("INFO", "load on deck 1", load_song(song, 1))
    show("deck 1 has the song"); say("INFO", "library", library_rows(song))
    if os.environ.get("TRACK_OTHER", "low") != "-":
        say("INFO", "load on deck 2", load_song(os.environ.get("TRACK_OTHER", "low") + ".wav", 2)); show("deck 2 has another song")
    put("/Engine/Deck1/Play", "state", True); time.sleep(1); show("deck 1 plays")
    if os.environ.get("TRACK_HELD", "1") == "1":
        tap("/Engine/Deck1/RequestMaster"), tap("/Engine/Deck1/Sync"), tap("/Engine/Deck2/Sync"); time.sleep(0.7); show("SYNC on both")
    tap("/Engine/Deck2/InstantDouble/Sync")
    for i in range(8):
        time.sleep(0.4); show("double +%.1f s" % (0.4 * (i + 1))); say("INFO", "beside", beside(2, 0.2))
    say("INFO", "beside", beside(4, 0.5))
    for d in (1, 2):
        put("/Engine/Deck%d/Play" % d, "state", False)


def case_odd():
    """Engine reads such a song in single frames, and there it answers with silence behind the real end. Whatever reads it in blocks has to hold there as well."""
    alive = lambda: os.path.exists(a.root + "/proc/%d" % a.engine)
    only = os.environ.get("TRACK_ODD", "")
    names = [n for n in sorted(os.listdir(a.root + "/media/STICK/music")) if n.split(".")[0] in ("cut", "mono", "tiny", "second", "rate22050", "rate88200", "rate96000", "rate192000") and only in n]
    for lock in [bool(int(x)) for x in os.environ.get("TRACK_LOCKS", "0 1").split()]:
        for name in names:
            line = []
            for how in ("stock", "clean"):
                sound(how)
                load_song(name)
                put("/Engine/Deck1/Track/KeyLock", "state", lock)
                tempo(1, 1.7)
                length = seconds_of()
                spots = {"at 10 s": 10, "over the real end": 22.5, "behind it": 40, "the last second": max(length - 1.5, 0)} if length > 5 else {"all": 0}
                for what, second in spots.items():
                    if second < length:
                        go_to(second)
                    play()
                    time.sleep(0.3)
                    x = take(2.5)
                    if what in ("behind it", "over the real end"):
                        put("/Engine/Deck1/Track/Bleep", "state", True)
                        time.sleep(0.7)
                        put("/Engine/Deck1/Track/Bleep", "state", False)
                    play(False)
                    s, bin_ = spectrum(x), RATE / len(x)
                    top = int(np.argmax(s))
                    line.append("%s, %s: %.0f Hz %.1f dB, highest %.3f" % (how, what, top * bin_, 20 * np.log10(s[top] + 1e-9), np.abs(x).max()))
                    if not alive():
                        check(False, "%s (%.1f s), Key Lock %s: Engine is still running" % (name, length, "on" if lock else "off"), "; ".join(line))
                        return
            check(True, "%s (%.1f s), Key Lock %s: Engine is still running" % (name, length, "on" if lock else "off"), "; ".join(line))


def case_first():
    """A low tone played from its very first sample with Key Lock on: how often in ten seconds a sample is left out or played twice. What a clean tone of this pitch is not, sample by sample."""
    load_song("low.wav")
    put("/Engine/Deck1/Track/KeyLock", "state", True)
    ways = os.environ.get("TRACK_WAYS", "stock clean").split()
    for pct in [float(v) for v in os.environ.get("TRACK_SAME", "1.5 2 -3 0.7").split()]:
        for name in ways:
            if name != "official":
                sound(name)
            play(False)
            tempo(1, pct)
            go_to(0)
            time.sleep(0.5)
            at, count = frames(), int(12 * RATE)
            play()
            until(frames, lambda n: n >= at + count, 260, 0.1)
            with open(PCM, "rb") as f:
                f.seek(at * 4 * a.channels)
                x = np.frombuffer(f.read(count * 4 * a.channels), dtype="<i4").reshape(-1, a.channels) / 2147483648.0
            x = x[:, 2 * loudest_pair(x)]
            begins = int(np.argmax(np.abs(x) > 1e-4)) + RATE // 5  # what the start itself does is another matter
            x, w = x[begins:begins + 10 * RATE], 2 * np.pi * 420 / RATE
            rest = np.abs(x[2:] - 2 * np.cos(w) * x[1:-1] + x[:-2]) / (np.abs(x).max() * w)  # one sample left out is 1
            hits = np.flatnonzero(rest > 0.2)
            ticks = [int(h) for i, h in enumerate(hits) if i == 0 or h - hits[i - 1] > 40]
            text = "%s, Key Lock, from the very first sample, %+.1f %%" % (name, pct)
            detail = "%d ticks in ten seconds, at %s s; the largest %.2f, between them %.4f" % (len(ticks), " ".join("%.2f" % (t / RATE + 0.2) for t in ticks[:12]), rest.max(), np.percentile(rest, 99.9))
            check(not ticks, text, detail) if name == "clean" else say("INFO", text, detail)
    play(False)
    put("/Engine/Deck1/Track/KeyLock", "state", False)
    tempo(1, 0)


def case_loops():
    """The deck jumps at every seam, a hundred times a second in the shortest loop, and each time the filter has to have the song on both sides of it."""
    load_song("master.wav")
    path = "/Engine/Deck1/Track/"
    lock = os.environ.get("TRACK_LOCKS", "0") == "1"
    put(path + "KeyLock", "state", lock)
    say("INFO", "loop size", js("tr('%sAutoLoopIndex').index" % path))
    for pct in (3.1,):
        for back in (False, True):
            for size in (0, 2, 4, 7):
                heard = {}
                for how in ("stock", "clean", "stock", "clean"):
                    sound(how)
                    tempo(1, pct)
                    play(False)
                    put(path + "AutoLoopIndex", "index", size)
                    go_to(20)
                    time.sleep(0.4)
                    js("(tr('%sAutoLoopEnable').state = true, tr('%sAutoLoopEnable').state = false, 1)" % (path, path))
                    if back:
                        put(path + "Bleep", "state", True)
                    play()
                    time.sleep(0.6)
                    x = take(1.5)
                    on = js("tr('%sLoopEnableState').state" % path)
                    play(False)
                    if back:
                        put(path + "Bleep", "state", False)
                    if js("tr('%sLoopEnableState').state" % path):
                        js("(tr('%sAutoLoopEnable').state = true, tr('%sAutoLoopEnable').state = false, 1)" % (path, path))
                    s = np.abs(np.fft.rfft(x * np.hanning(len(x)))) ** 2
                    f = np.fft.rfftfreq(len(x), 1 / RATE)
                    c = np.fft.irfft(np.abs(np.fft.rfft(x - x.mean(), 2 * len(x))) ** 2)[int(0.002 * RATE):int(1.2 * RATE)]
                    first = int(np.argmax(c > 0.9 * c.max()))  # the first round that is as alike as any later one
                    first += int(np.argmax(c[first:first + int(0.001 * RATE)]))
                    heard[how] = [on, round((first + int(0.002 * RATE)) * 1000 / RATE, 2), round(float(10 * np.log10(s[f > 14000].sum() / s.sum() + 1e-12)), 2), round(float(10 * np.log10(np.mean(x ** 2) + 1e-12)), 2), int((np.abs(x) < 1e-7).sum())]
                a_, b_ = heard["stock"], heard["clean"]
                check(b_[0] == a_[0] and abs(b_[1] - a_[1]) < 0.1 and abs(b_[3] - a_[3]) < 1 and b_[4] <= a_[4] + 32, "loop size %d, Key Lock %s, %+.1f %%%s" % (size, "on" if lock else "off", pct, ", backwards" if back else ""),
                      "in the loop, its length in ms, above 14 kHz in dB, level in dB, silent samples: stock %s, clean %s" % (a_, b_))


def case_ends():
    """With Key Lock on the clean way has 30 samples of the song still to come at any time: they must be heard at its end, and the deck must not wait for them."""
    path = "/Engine/Deck1/"

    def heard(x):
        at = np.flatnonzero(np.abs(x) > 2e-4)
        return (0.0, 0.0) if not len(at) else (float((at[-1] - at[0]) * 1000 / RATE), 20 * float(np.log10(np.sqrt(np.mean(x[at[0]:at[-1] + 1] ** 2)) + 1e-9)))
    for lock in [bool(int(x)) for x in os.environ.get("TRACK_LOCKS", "1 0").split()]:
        for name in ("rate96000.wav", "second.wav", "tiny.wav", "low.wav"):
            for pct in (2,):
                got = {"stock": [], "clean": []}
                for how in ("stock", "clean") * 3:
                    sound(how)
                    load_song(name)
                    put(path + "Track/KeyLock", "state", lock)
                    tempo(1, pct)
                    length = seconds_of()
                    if length > 5:
                        go_to(length - 1.2)
                    time.sleep(0.3)
                    box = []
                    t = threading.Thread(target=lambda: box.append(take(2.6)))
                    t.start()
                    time.sleep(0.3)
                    play()
                    t.join()
                    long, level = heard(box[0])
                    got[how].append((round(long, 2), round(level, 2), js("tr('%sPlay').state" % path), round(js("tr('%sTrack/PlayPosition').value" % path) or 0, 5)))
                    play(False)
                a_, b_ = ([sorted(v)[1] for v in zip(*[(x[0], x[1]) for x in got[n]])] for n in ("stock", "clean"))
                check(a_[0] > 30 and abs(a_[0] - b_[0]) < 6 and abs(a_[1] - b_[1]) < 0.5 and {x[2:] for x in got["stock"]} == {x[2:] for x in got["clean"]},
                      "the end of %s, Key Lock %s, %+d %%" % (name, "on" if lock else "off", pct), "ms heard, dB, plays on, place: stock %s, clean %s" % (got["stock"], got["clean"]))


ORDER = {"ends": case_ends, "odd": case_odd, "loops": case_loops, "keylock": case_keylock, "middle": case_middle, "kmoves": lambda: case_moves(True), "beat": case_beat, "same": case_same, "lead": case_lead, "double": case_double, "doubles": case_doubles, "first": case_first, "look": case_look, "sound": case_sound, "loud": case_loud, "moves": case_moves, "loads": case_loads, "four": case_four, "stems": case_stems, "scan": case_scan}
if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
until(lambda: os.path.exists(PCM), bool, 60, 0.5)
RATE = rate = 48000 if a.board in ("JP07", "JP13") else 44100  # what Engine works at; the sandbox's card may run a little faster than that
for name in a.cases or ["sound", "loud", "moves"]:
    began = time.time()
    try:
        ORDER[name]()
    except Exception as e:
        say("FAIL", "case %s stopped" % name, repr(e)[:300])
    say("INFO", "case %s took %d s" % (name, time.time() - began))
for l in log_lines("decks without key lock") + log_lines("the clean track sound"):
    say("INFO", "log", l[-160:])
sys.exit(1 if failures else 0)
