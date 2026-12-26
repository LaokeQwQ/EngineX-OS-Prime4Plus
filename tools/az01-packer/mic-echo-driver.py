#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: #547, the official microphone echo of PRIME 4 G2 and SYSTEM ONE on the lead
deck's beat (tools/ui-mod/mic_echo_beat.h), in the real 64-bit Engine. Somebody clicks into the microphone while a song plays silently on deck 1, and the
repeats are looked up in what the sound card was given.

  SFX_CASES='look official beats move switch' SFX_DRIVER=$PWD/tools/az01-packer/mic-echo-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP24 RMZ2
  the official software: the same with SFX_STOCK=1 SFX_CASES='look official voice'

Run the case `drive` alone, first and once for a work directory: Engine analyses the songs, and the work directory keeps that drive for all other runs.

cases: look      Engine's own Mic FX is there; pictures of MIXER -> Microphone in four languages
       official  Slow, Med and Fast: the repeats at 90 and 128 BPM on the lead deck
       voice     the official speeds only, a voice with a tap on each of them: what the card was given is kept in voice.npy, to be compared with another run
       beats     1/4, 1/2, 3/4 and 1 at 90, 128 and 174 BPM, chosen with a finger on the row: at most 5 ms beside the beat
       move      another song leads while somebody speaks: the steepest bend of the sound, against a tap on another official speed; a deck that stops
       switch    MIC FX ON and MIC FX AMOUNT while a part of a beat is chosen; an official speed takes the beat back
       kept      the choice of the settings file, without a touch (SFX_SETTINGS='mic_echo_beats=0.5\\n'): on the beat, and lit on the page
"""
import os
import sys
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "stem-fx-driver.py")).read()  # the probe, the sound card's recording, PASS and FAIL
exec(compile(head[:head.index("for name in a.cases:")], "stem-fx-driver.py", "exec"), globals())
loads = open(os.path.join(HERE, "track-sound-driver.py")).read()  # a song from the library's list, with its beat grid: by its path it would go by 120 BPM
exec(compile(loads[loads.index("def started():"):loads.index("def seconds_of(")], "track-sound-driver.py", "exec"), globals())
os.environ.setdefault("TRACK_OTHER", "other")
library_rows = in_library

STOCK = os.environ.get("SFX_STOCK") == "1"
SONGS, MIC, RATE = (90, 128, 174), a.root + "/tmp/mic.raw", 44100
PARTS_OF_A_BEAT = {"1/4": 0.25, "1/2": 0.5, "3/4": 0.75, "1": 1.0}


def song(path, bpm, seconds=100):
    """A steady beat for Engine's analysis; long, because Engine loses an analysis that is done before the deck has the song."""
    sr = 44100
    x, t = np.zeros(seconds * sr, dtype=np.float32), np.arange(int(0.2 * sr)) / sr
    kick, noise = np.sin(2 * np.pi * (52 * t + 60 / 28 * (1 - np.exp(-28 * t)))) * np.exp(-14 * t), np.random.default_rng(bpm)
    for k in range(int((seconds - 1) * bpm / 60)):
        i, bar = int(round(k * 60 / bpm * sr)), np.arange(int(0.3 * sr)) / sr
        x[i:i + len(kick)] += 0.6 * kick
        x[i:i + len(bar)] += 0.12 * np.sin(2 * np.pi * noise.choice([110, 131, 147, 165, 196]) * bar) * np.exp(-5 * bar)
    with wave.open(path, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(sr)
        w.writeframes(np.repeat((x / np.abs(x).max() * 26000).astype("<i2"), 2).tobytes())


def tr(path, value=None, field="state"):
    q = json.dumps(path)
    if value is not None:
        js("(function(){const t=tr(%s);if(t)t.%s=%s;return 1})()" % (q, field, json.dumps(value)))
    return js("(function(){const t=tr(%s);return t?t.%s:null})()" % (q, field))


def chirp():
    t = np.arange(int(0.006 * RATE)) / RATE
    return np.sin(2 * np.pi * (1500 * t + 200000 * t ** 2)) * np.hanning(len(t))


def voice(seconds):
    """Spoken-like: a tone with its overtones that comes and goes in syllables."""
    t = np.arange(int(seconds * RATE)) / RATE
    return (0.5 - 0.5 * np.cos(2 * np.pi * 3.1 * t)) * (np.sin(2 * np.pi * 170 * t) + 0.5 * np.sin(2 * np.pi * 340 * t + 1) + 0.3 * np.sin(2 * np.pi * 1020 * t + 2)) * 0.25


def say_into(x, during=None):
    """What Main plays from the first block of the microphone on, for as long as x lasts."""
    if os.path.exists(MIC + ".said"):
        os.unlink(MIC + ".said")
    with open(MIC + ".part", "wb") as f:
        f.write((x * 2 ** 28).astype("<i4").tobytes())  # quiet enough for the microphone level and the echo on top of it
    from_ = frames()
    os.rename(MIC + ".part", MIC)
    if during:
        during()
    until(lambda: os.path.exists(MIC + ".said"), bool, len(x) / RATE * 1.5 + 20, 0.05)
    end = frames()
    time.sleep(0.15)
    return pcm(from_, frames() - from_), end - from_


def envelope(x):
    """How much of the click is at every sample, whatever its phase."""
    m, size = chirp(), 1 << int(np.ceil(np.log2(len(x) + 400)))
    f = np.fft.fft(x, size) * np.conj(np.fft.fft(m, size))
    f[size // 2 + 1:] = 0
    f[1:size // 2] *= 2
    return np.abs(np.fft.ifft(f))[:len(x) - len(m)]


def repeats(seconds, listen=3.2):
    """A click into the microphone: when its repeats come after it, in ms; the first ones, as many as are clearly there."""
    n = int((seconds * listen + 0.5) * RATE)
    x = np.zeros(n)
    x[2205:2205 + len(chirp())] = 0.7 * chirp()
    out, _ = say_into(x)
    e = envelope(out[:, 0])
    first = int(np.argmax(e))  # the microphone itself is the loudest
    found, i = [], first + int(0.03 * RATE)
    while i < min(len(e), first + int(seconds * listen * RATE)) and len(found) < 3:
        if e[i] > e[first] * 0.03:
            k = i + int(np.argmax(e[i:i + int(0.012 * RATE)]))
            found.append(round((k - first) / RATE * 1000, 2))
            i = k + int(0.03 * RATE)
        else:
            i += 1
    return found, float(e[first])


def bend(x):
    return float(np.abs(np.diff(x[:, 0], 2)).max())


def fx(code):
    return js("(function(){const v=PlanckGUI.views.micFx;%s})()" % code)


def knob(on=None, amount=None):
    """MIC FX ON and MIC FX AMOUNT, where the unit's button and knob write them."""
    if on is not None:
        tr("/Client/Preferences/MicFxEnabled", on)
    if amount is not None:
        tr("/Client/Preferences/MicFxAmount", amount, "value")
    time.sleep(0.2)
    return [tr("/Client/Preferences/MicFxEnabled"), tr("/Client/Preferences/MicFxAmount", field="value")]  # the page does not show them on units that have the button and the knob


def speed(name):
    fx("v.setMicFxSpeed(0,%d);return 1" % ["Slow", "Med", "Fast"].index(name))
    time.sleep(0.3)


def lead(bpm):
    """The song with this tempo on deck 1, which leads; nobody hears it."""
    tr("/Engine/Deck1/Play", False)
    js("(PlanckGUI.views.mixerMenu.hide(), 1)")  # the song list is behind it
    tr("/Client/Preferences/Profile/Application/BPMRange", 5 if bpm > 155 else 3, "index")  # the official setting, 98-195 or 78-155: or 174 BPM go by 87
    time.sleep(0.5)
    try:
        load_known("lead-%d.wav" % bpm)
    except RuntimeError as e:
        say("FAIL", "the song with %d BPM" % bpm, e)
        return False
    tr("/Engine/Deck1/Speed", 0.5, "value")
    tr("/Engine/Deck1/Play", True)
    js("(function(){const t=tr('/Engine/Deck1/RequestMaster');if(t){t.state=true;later(80,\"tr('/Engine/Deck1/RequestMaster').state=false\")}return 1})()")
    v = until(lambda: tr("/Engine/Master/MasterTempo", field="unnormalized") or 0, lambda v: abs(v - bpm) < 0.1, 10)
    time.sleep(1.2)  # the tempo has settled, and the audio side has heard of it
    return check(abs(v - bpm) < 0.1, "%d BPM lead" % bpm, v)


def open_page():
    js("(function(){const m=PlanckGUI.views.mixerMenu;for(let i=0;i<m.pages.length;i++)if(String(m.pages[i].type)==='Microphone')m.tabIndex=i;m.show();return m.pages.length})()")
    time.sleep(1)
    js("(function(){const f=find(o=>o.objectName==='MixerMenuMicrophonePage'&&shown(o))[0];if(!f)return 0;f.contentY=Math.max(0,f.contentHeight-f.height);return 1})()")
    time.sleep(0.4)


def row(name="EngineX_MicEchoBeats"):
    """A row of the page: its title, its buttons, which are lit, and where they are."""
    return js("(function(){const e=find(o=>o.objectName===%s&&o.active)[0];if(!e)return null;const b=box(e),l=find(o=>'font' in o&&'horizontalAlignment' in o&&o.text&&shown(o)&&o.parent===e.item)[0];"
              "return {row:[Math.round(b.x),Math.round(e.width)],label:l?[l.text,Math.round(box(l).x+l.width)]:null,buttons:find(o=>o.objectName==='ListEntryButton'&&shown(o),e).map(o=>[o.text,!!o.down,Math.round(box(o).x),Math.round(o.width)])}})()" % json.dumps(name))


SPEED = "MicFxSpeedEntry"  # the official row


def lit():
    return [b[0] for r in (row(SPEED), row()) if r for b in r["buttons"] if b[1]]


def fits(r):
    return r["label"] and min(b[2] for b in r["buttons"]) - r["label"][1] >= 8 and max(b[2] + b[3] for b in r["buttons"]) <= r["row"][0] + r["row"][1] + 1


def heard_of():
    """The lead deck's tempo has settled and is where the audio side reads it. On a unit that takes half a second, on a busy host longer."""
    want = lambda: tr("/Engine/Master/MasterTempo", field="unnormalized") or 0
    said = lambda: float(open(a.root + "/run/enginex/mic-fx-bpm").read() or 0) if os.path.exists(a.root + "/run/enginex/mic-fx-bpm") else 0
    until(lambda: abs(want() - said()) < 0.02, bool, 15, 0.1)
    time.sleep(0.6)


def touch(text):
    v = js("tap(find(o=>o.objectName==='ListEntryButton'&&o.text===%s&&shown(o),find(o=>o.objectName===%s&&o.active)[0])[0])" % (json.dumps(text), json.dumps("EngineX_MicEchoBeats" if text in PARTS_OF_A_BEAT else SPEED)))
    time.sleep(1.2)
    if text in PARTS_OF_A_BEAT:
        heard_of()
    return v


def near(at, seconds, most=5.0):
    return len(at) >= 2 and all(abs(t - (i + 1) * seconds * 1000) <= most for i, t in enumerate(at))


def case_look():
    v = fx("return v?{on:v.micFxEnabled,name:v.micFxEffectName,names:v.micFxEffectNames,with:v.micFxEffectsWithSpeed,speeds:v.micFxSpeeds,all:v.micFxAvailableSpeeds('Echo'),amount:v.micFxAmount}:null")
    check(v and list(v["all"]) == ["Slow", "Med", "Fast"] and knob()[0], "Engine's own Mic FX is there, and on", {"view": v, "button, knob": knob()})
    open_page()
    js("shot('mic-page')")
    official, ours = row(SPEED), row()
    say("INFO", "the rows", [official, ours])
    check(official and [b[0] for b in official["buttons"]] == ["Slow", "Med", "Fast"], "the official row has its own speeds alone", official and official["buttons"])
    check((ours is None) if STOCK else ours and [b[0] for b in ours["buttons"]] == list(PARTS_OF_A_BEAT), "the row of beats", ours and ours["buttons"])
    check(lit() == ["Med"], "Med is lit, as before", lit())
    if STOCK:
        return
    for lang, title, beats, slow in (("zh-Hans", "Echo 速度", "Echo 拍数", "慢"), ("zh-Hant", "Echo 速度", "Echo 拍數", "慢"), ("es", "Velocidad del eco", "Beats del eco", "Lento"), ("en", "Echo Speed", "Echo Beats", "Slow")):
        js("root.scCall('lang=%s')" % lang)
        said = lambda r: bool(r[0] and r[1] and r[0]["label"] and r[1]["label"]) and [r[0]["label"][0], r[1]["label"][0], r[0]["buttons"][0][0]] == [title, beats, slow]
        r = until(lambda: (row(SPEED), row()), said, 10, 0.5)
        check(said(r) and fits(r[0]) and fits(r[1]), "both rows speak %s and fit" % lang, r)
        js("shot('mic-%s')" % lang)
        time.sleep(0.5)


def case_official():
    for bpm in (90, 128):
        if not lead(bpm):
            continue
        for name, seconds in (("Slow", 1.0), ("Med", 0.5), ("Fast", 0.25)):
            speed(name)
            at, level = repeats(seconds)
            check(near(at, seconds, 1.0), "official %s with %d BPM on the lead deck: always %d ms" % (name, bpm, seconds * 1000), {"ms": at, "level": round(level, 3)})


def case_voice():
    speed("Med")
    time.sleep(6)
    out, _ = say_into(np.concatenate([voice(4.0), np.zeros(RATE // 2)]))
    np.save(a.out + "/voice.npy", out)
    say("INFO", "a voice with the official speed is kept", {"frames": len(out), "loudest": round(float(np.abs(out).max()), 4)})


def case_drive():
    for bpm in SONGS:
        lead(bpm)


def case_beats():
    for bpm in SONGS:
        if not lead(bpm):
            continue
        open_page()
        for text, part in PARTS_OF_A_BEAT.items():
            touch(text)
            at, level = repeats(part * 60 / bpm)
            check(near(at, part * 60 / bpm) and lit() == [text], "%s of a beat at %d BPM: every %.2f ms" % (text, bpm, part * 60000 / bpm), {"ms": at, "lit": lit(), "level": round(level, 3)})


def case_move():
    lead(128)
    open_page()
    touch("Med")
    x = voice(7)
    out, _ = say_into(x, lambda: (time.sleep(2.5), touch("Fast"), time.sleep(1), touch("Slow")))
    official = bend(out)
    touch("1/2")
    time.sleep(1)
    out, _ = say_into(x, lambda: (time.sleep(2.0), tr("/Engine/Deck1/Speed", 0.62, "value"), time.sleep(1.5), tr("/Engine/Deck1/Speed", 0.4, "value")))
    ours = bend(out)
    check(ours <= official * 1.15, "the lead deck's tempo changes while somebody speaks: no step in the sound", {"steepest bend": round(ours, 5), "a tap on another official speed": round(official, 5), "tempo": tr("/Engine/Master/MasterTempo", field="unnormalized")})
    time.sleep(1)
    bpm = tr("/Engine/Master/MasterTempo", field="unnormalized")
    at, _ = repeats(30 / bpm)
    check(near(at, 30 / bpm), "and the repeats are on the new beat: %.2f BPM" % bpm, at)
    tr("/Engine/Deck1/Play", False)
    time.sleep(3)
    at, _ = repeats(30 / bpm)
    check(near(at, 30 / bpm), "no deck plays: the last tempo stays", at)


def case_switch():
    lead(128)
    open_page()
    touch("1/2")
    say("INFO", "the button and the knob", knob(on=False))
    time.sleep(3)
    at, level = repeats(30 / 128)
    check(not at and level > 0, "MIC FX off: the microphone alone", {"ms": at, "level": round(level, 3)})
    knob(on=True)
    time.sleep(1)
    loud = {}
    for amount in (0.3, 0.9):
        knob(amount=amount)
        time.sleep(1)
        x = np.zeros(int(0.9 * RATE))
        x[2205:2205 + len(chirp())] = 0.7 * chirp()
        e = envelope(say_into(x)[0][:, 0])
        first = int(np.argmax(e))
        loud[amount] = round(float(e[first + 10000:first + 10700].max()), 4)
        time.sleep(1.5)
    check(loud[0.9] > loud[0.3] * 1.5, "MIC FX AMOUNT still sets how much of the echo is heard", loud)
    touch("Fast")
    at, _ = repeats(0.25)
    conf = open(a.root + "/data/enginex/ui/settings.conf").read()
    check(near(at, 0.25, 1.0) and lit() == ["Fast"] and "mic_echo_beats" not in conf, "an official speed takes the beat back", {"ms": at, "lit": lit()})
    touch("3/4")
    conf = open(a.root + "/data/enginex/ui/settings.conf").read()
    check("mic_echo_beats=0.75" in conf, "the choice is kept in the settings file")


def case_kept():
    lead(128)
    at, _ = repeats(30 / 128)
    check(near(at, 30 / 128), "the choice of the settings file, without a touch", at)
    open_page()
    check(lit() == ["1/2"], "it is lit on the page", lit())
    js("shot('mic-kept')")
    time.sleep(1)


if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 60, 1)
if a.board == "RMZ2":
    tr("/Engine/Deck1/ExternalPlatterMotorOn", False)  # there are no platters here
os.makedirs(a.root + "/media/STICK/music", exist_ok=True)
for b in SONGS:
    if not os.path.exists(a.root + "/media/STICK/music/lead-%d.wav" % b):
        song(a.root + "/media/STICK/music/lead-%d.wav" % b, b)
for path, field, value in (("Channel1/Volume/Level", "value", 0.0), ("Channel1/Fader", "value", 0.0), ("Mic1/Active", "state", True), ("Mic1/Volume/Level", "value", 0.8), ("Output/Volume/Level", "value", 0.8)):
    tr("/Engine/Mixer/" + path, value, field)
if fx("return !!v"):
    fx("v.setMicFxEffectName('Echo');v.setMicFxSecondaryParam(0,0.6);return 1")
    knob(on=True, amount=0.7)
time.sleep(1)
for name in a.cases or ["look", "official", "beats", "move", "switch"]:
    globals()["case_" + name]()
if all(in_library("lead-%d.wav" % b)[1] for b in SONGS):
    open(a.out + "/stick.ok", "w").close()  # the sandbox keeps this drive for the next runs
sys.exit(1 if failures else 0)
