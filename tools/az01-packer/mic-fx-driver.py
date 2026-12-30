#!/usr/bin/env python3
"""Sandbox only (stem-fx-sandbox.sh with SFX_DRIVER), never shipped: #589, EngineX's Mic FX (tools/ui-mod/mic_fx.h) on the three Mixstreams, in the real
Engine. A voice-like sound goes into the sound card's microphone channel, and what Engine gives the card back is kept and compared, bit for bit where
nothing may change.

  SFX_CASES='config page sound routing talkover echo' SFX_DRIVER=$PWD/tools/az01-packer/mic-fx-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> NH08 NH10 NH08S

cases: config  what Engine says this unit's microphone is, and what the hook said at the start
       page    Settings > Mic in English and Chinese, with pictures
       sound   off twice (the same bytes), Reverb: the voice unchanged and at once with a tail behind it, amount, off again the same bytes;
               Engine's microphone level, EQ and on/off act on it as on the voice; the outputs that carry the microphone carry the effect
       routing Engine's "Send to Speakers" and "Send to Headphones": the effect goes with the voice
       talkover a tone as the music: as loud under the voice with the effect as without it
       echo    Echo: a click repeats at the chosen part of a beat of the lead deck, the voice before the first repeat unchanged
"""
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
head = open(os.path.join(HERE, "mic-echo-driver.py")).read()  # the probe, PASS and FAIL, songs, the microphone, the click and the lead deck
exec(compile(head[:head.index("def fx(code):")], "mic-echo-driver.py", "exec"), globals())

# The phrase of the comparisons: 0.1 s of nothing, a click, silence up to 0.3 s, a second of speech, then nothing while the tails are heard.
CLICK_AT = int(0.1 * RATE)


def phrase(listen=2.5):
    x = np.zeros(int((0.3 + 1.0 + listen) * RATE))
    x[CLICK_AT:CLICK_AT + len(chirp())] = 0.7 * chirp()
    at = int(0.3 * RATE)
    x[at:at + RATE] = voice(1.0)
    return x


def onset(y, above=1e-7):
    hit = np.flatnonzero(np.abs(y).max(axis=1) > above)
    return int(hit[0]) if len(hit) else None


def record(x=None, keep=None):
    """Main from the first sound of the microphone on (the click's first sample), or None when nothing came."""
    x = phrase() if x is None else x
    out, _ = say_into(x)
    i = onset(out)
    if keep:
        np.save(a.out + "/" + keep + ".npy", out)
    return None if i is None else out[i:]


def same(a_, b_, seconds):
    n = int(seconds * RATE)
    return a_ is not None and b_ is not None and len(a_) >= n and len(b_) >= n and np.array_equal(a_[:n], b_[:n])


def differ_at(a_, b_):
    """The first moment, in seconds, at which the two recordings are not the same bytes."""
    n = min(len(a_), len(b_))
    hit = np.flatnonzero(np.any(a_[:n] != b_[:n], axis=1))
    return round(int(hit[0]) / RATE, 4) if len(hit) else None


def rms(y, start, stop):
    z = y[int(start * RATE):int(stop * RATE)]
    return float(np.sqrt(np.mean(z ** 2))) if len(z) else 0.0


def loudest(y):
    return round(float(np.abs(y).max()), 4) if y is not None else 0


def lead(bpm):
    """The song with this tempo on deck 1, which leads; nobody hears it (mic-echo-driver.py's, for units with no Mixer Menu)."""
    tr("/Engine/Deck1/Play", False)
    js("(function(){const m=PlanckGUI.views.mixerMenu;if(m)m.hide();return 1})()")
    tr("/Client/Preferences/Profile/Application/BPMRange", 5 if bpm > 155 else 3, "index")  # the official setting, 98-195 or 78-155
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
    time.sleep(1.2)
    return check(abs(v - bpm) < 0.1, "%d BPM lead" % bpm, v)


def near(at, seconds, most=5.0):
    """The repeats are there at once, twice and so on the given time."""
    return len(at) >= 2 and all(abs(t - (i + 1) * seconds * 1000) <= most for i, t in enumerate(at))


def mic_fx(kind=None, amount=None, beats=None):
    args = [p + "=" + str(v) for p, v in (("micFx", kind), ("micFxAmount", amount), ("micFxBeats", beats)) if v is not None]
    js("root.scCall(%s)" % json.dumps("&".join(args)))
    want = a.root + "/data/enginex/ui/settings.conf"
    def conf():
        return open(want).read()
    ok = until(conf, lambda t: (kind is None or (("mic_fx=%s\n" % kind) in t if kind != "off" else "mic_fx=reverb" not in t and "mic_fx=echo" not in t)), 10, 0.2)
    time.sleep(1.5)  # the settings thread has read it and the wet level has glided
    return ok


def engine_log():
    return open(a.out + "/engine.log", errors="replace").read()


def case_config():
    info = js("""JSON.stringify({device: Config.device.name, hasMic1: Config.audio.mic.hasMic1, hasMic2: Config.audio.mic.hasMic2, hasAuxMic2: Config.audio.mic.hasAuxMic2,
        hasMicSettings: Config.ui.preferences.hasMicSettings, hasMixerMenu: Config.ui.hasMixerMenu, inputEq: Config.audio.hasInputEqualizer,
        hardwareMicEq: Config.device.hasHardwareMicEqControl, speakers: Config.audio.hasSpeakerChannel, booth: Config.audio.hasBoothOutput,
        inputProcessing: Config.audio.hasInputProcessing, talkover: Config.audio.mic.hasMic1Talkover, recordInput: Config.audio.canRecordInput,
        attenuation: String(Config.audio.mic.attenuation), ownMicFx: !!PlanckGUI.views.micFx, board: root.scBoard, hasMicFx: root.scHasMicFx})""")
    info = json.loads(info)
    say("INFO", "the microphone, as Engine has it", info)
    check(info["hasMic1"] and not info["hasMic2"] and not info["hasAuxMic2"], "one microphone", info)
    check(not info["ownMicFx"], "Engine shows no microphone effect of its own here, so ours has nothing to hide behind", info["ownMicFx"])
    check(info["hasMicSettings"], "Settings has the Mic page", info["hasMicSettings"])
    check(info["hasMicFx"], "the Mic FX rows are offered", info["hasMicFx"])
    log = engine_log()
    for line in [l for l in log.splitlines() if "Mic FX" in l or "DSP guards" in l]:
        say("INFO", "the hook", line.strip())
    say("INFO", "patches applied at the start", log.count("engine-ui-hook: applied 0x"))
    check("Mic FX installed on the microphone inputs" in log, "the hook has its place in the mixer")


def mic_page():
    js("(PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings), 1)")
    time.sleep(1.5)

    def look():
        return js("""(function(){const bar=find(o=>o.objectName==='ControlCenter_SubTabBar'&&shown(o))[0];if(!bar)return -1;
            if(find(o=>o.text===root.scT('Mic FX')&&'font' in o&&shown(o)).length)return 1;bar.currentIndex=(bar.currentIndex+1)%8;return 0})()""")
    return until(look, lambda v: v == 1, 30, 1.2) == 1


def case_page():
    for lang in ("en", "zh-Hans"):
        js("root.scCall('lang=%s')" % lang)
        until(lambda: js("root.scLang"), lambda v: v == lang, 15)
        mic_fx(kind="echo")
        if not check(mic_page(), "%s: Settings, Mic has Mic FX" % lang):
            continue
        js("(function(){const f=PlanckGUI.views.controlCenter.currentFlickable,t=find(o=>o.text===root.scT('Mic FX')&&'font' in o&&shown(o))[0];"
           "f.contentY=Math.max(0,Math.min(f.contentHeight-f.height,f.contentY+t.mapToItem(scene,0,0).y-scene.height*0.3));return 1})()")
        time.sleep(1.2)
        words = js("[%s].map(t=>root.scT(t))" % ",".join(map(json.dumps, ("Mic FX", "Mic FX Amount", "Mic Echo Beats", "Mic 2 FX", "Mic 2 FX Amount"))))
        have = js("[%s].map(t=>find(o=>o.text===t&&'font' in o&&shown(o)).length)" % ",".join(map(json.dumps, words)))
        check(have == [1, 1, 1, 0, 0], "%s: the effect, its amount and its beats, nothing for a second microphone" % lang, list(zip(words, have)))
        js("shot('mic-%s')" % lang)
        time.sleep(1.5)
        js("(PlanckGUI.views.controlCenter.close(), 1)")
        time.sleep(1)
    js("root.scCall('lang=en')")
    mic_fx(kind="off")


def pairs(seconds=1.0):
    """How loud every output pair is while somebody speaks."""
    x = voice(seconds)
    if os.path.exists(MIC + ".said"):
        os.unlink(MIC + ".said")
    with open(MIC + ".part", "wb") as f:
        f.write((x * 2 ** 28).astype("<i4").tobytes())
    start = frames()
    os.rename(MIC + ".part", MIC)
    until(lambda: os.path.exists(MIC + ".said"), bool, seconds * 2 + 20, 0.05)
    time.sleep(0.3)
    n = frames() - start
    return [round(float(np.abs(pcm(start, n, p)).max()), 4) for p in range(a.channels // 2)]


def mixer(path, value, field="state"):
    return tr("/Engine/Mixer/" + path, value, field)


def preference(name, value=None, field="value"):
    return tr("/Client/Preferences/" + name, value, field)


def settle(seconds=18):
    """Long enough for every tail to end: the hook then leaves Engine's own pointers alone."""
    time.sleep(seconds)


def case_sound():
    global main_pair
    mic_fx(kind="off")
    settle(3)
    levels = pairs()
    say("INFO", "what each output pair carries while somebody speaks (peak)", levels)
    main_pair = next(i for i, v in enumerate(levels) if v > max(levels) * 0.5)
    time.sleep(2)
    off = record(keep="off")
    time.sleep(2)
    again = record(keep="off2")
    if not check(same(off, again, 3.0), "off: the same words give the same bytes on Main", {"peak": loudest(off), "differ at s": None if off is None or again is None else differ_at(off, again)}):
        return

    mic_fx(kind="reverb", amount=50)
    time.sleep(2)
    wet = record(keep="reverb50")
    check(same(off, wet, 0.027), "reverb: the voice is unchanged and at once (the first 27 ms are the bytes of off)", differ_at(off, wet))
    d = differ_at(off, wet)
    check(d is not None and 0.027 <= d <= 0.04, "reverb: the first reflection after about 29 ms", d)
    tail_off, tail = rms(off, 1.35, 1.75), rms(wet, 1.35, 1.75)
    check(tail > 0.0005 and tail_off < tail / 30, "reverb: a tail behind the words, where off is silent", {"off": round(tail_off, 6), "reverb": round(tail, 6),
          "voice": round(rms(off, 0.2, 1.1), 5)})
    reverb_levels = pairs()
    settle(8)

    mic_fx(kind="reverb", amount=20)
    time.sleep(2)
    low = record(keep="reverb20")
    less = rms(low, 1.35, 1.75)
    check(0 < less < tail * 0.7, "reverb: amount 20 adds less than amount 50", {"20": round(less, 5), "50": round(tail, 5)})
    settle(8)

    say("INFO", "what each pair carries with reverb (peak)", reverb_levels)
    check([v > 1e-4 for v in levels] == [v > 1e-4 for v in reverb_levels], "the effect goes where the voice goes, to no other output", [levels, reverb_levels])

    mic_fx(kind="off")
    settle(8)
    gone = record(keep="off-again")
    check(same(off, gone, 3.0), "off again: bit for bit as before", differ_at(off, gone) if gone is not None else "nothing")

    # Engine's own on/off, level, EQ and talkover act on the voice with its effect, as on the voice alone.
    mic_fx(kind="reverb", amount=50)
    time.sleep(2)
    mixer("Mic1/Active", False)
    time.sleep(1.5)
    silent = pairs()
    check(max(silent) < 1e-4, "microphone switched off: no voice and no reverb on any output", silent)
    mixer("Mic1/Active", True)
    time.sleep(1.5)

    # Engine's level setting for the microphone, on the voice alone and with the reverb: the same on both, whatever this unit's Engine makes of it
    # (measured: on a Mixstream it changes nothing).
    mixer("Mic1/Volume/Level", 0.4, "value")
    time.sleep(1.5)
    quieter = record(keep="reverb50-level")
    mic_fx(kind="off")
    settle(8)
    quieter_dry = record(keep="off-level")
    mixer("Mic1/Volume/Level", 0.8, "value")
    time.sleep(1.5)
    dry_ratio = rms(quieter_dry, 0.2, 1.1) / rms(off, 0.2, 1.1)
    wet_ratio = rms(quieter, 1.35, 1.75) / rms(wet, 1.35, 1.75)
    check(abs(dry_ratio - wet_ratio) < 0.1, "Engine's microphone level setting does to the reverb what it does to the voice",
          {"voice, 0.4 against 0.8": round(dry_ratio, 3), "reverb, 0.4 against 0.8": round(wet_ratio, 3)})
    mic_fx(kind="reverb", amount=50)
    time.sleep(2)
    r_f = rms(wet, 1.35, 1.75)

    before = {k: preference(k) for k in ("Mic1EqLowGain", "Mic1EqMidGain", "Mic1EqHighGain")}
    say("INFO", "the microphone's EQ in Engine", before)
    if all(v is not None for v in before.values()):
        preference("Mic1EqHighGain", 0.0)
        preference("Mic1EqMidGain", 0.0)
        preference("Mic1EqLowGain", 0.0)
        time.sleep(2)
        cut = record(keep="reverb50-eqcut")
        r_c = rms(cut, 1.35, 1.75)
        check(r_c < r_f * 0.75, "Engine's microphone EQ turned down acts on the reverb, too", {"cut": round(r_c, 5), "flat": round(r_f, 5)})
        for k, v in before.items():
            preference(k, v)
        time.sleep(1.5)
        settle(8)
    mic_fx(kind="off")
    settle(8)
    back = record(keep="off-after-all")
    check(same(off, back, 3.0), "and off after all of that: bit for bit as at the start", differ_at(off, back) if back is not None else "nothing")


def case_routing():
    """Engine's own switches for where the microphone goes (the speakers of the unit, the headphones): the effect goes with the voice, and nowhere else."""
    mic_fx(kind="off")
    names = ("SendMicToSpeakers", "SendMicToHeadphones")
    before = {n: preference(n, field="state") for n in names}
    say("INFO", "where the microphone goes, as it stands", before)
    used = {}
    for speakers, phones in ((False, False), (True, False), (False, True)):
        for name, value in zip(names, (speakers, phones)):
            if before[name] is not None:
                preference(name, value, "state")
        time.sleep(1.5)
        plain = pairs()
        mic_fx(kind="reverb", amount=50)
        time.sleep(2)
        wet = pairs()
        mic_fx(kind="off")
        settle(8)
        used[speakers, phones] = [v > 1e-4 for v in plain]
        check([v > 1e-4 for v in plain] == [v > 1e-4 for v in wet] and any(used[speakers, phones]),
              "speakers %s, headphones %s: the reverb is on the outputs the voice is on" % ("on" if speakers else "off", "on" if phones else "off"),
              {"voice": plain, "with reverb": wet})
    if a.channels >= 8:  # the Pro Go's card: the speakers have outputs of their own
        check(used[True, False][2] and not used[False, False][2], "Send to Speakers takes voice and reverb to the speakers' outputs (5 and 6) and away again",
              [used[k] for k in used])
    else:
        say("INFO", "which outputs carry the voice in the three positions (a card of four: Main and headphones)", [used[k] for k in used])
    for name, value in before.items():
        if value is not None:
            preference(name, value, "state")


def case_talkover():
    """Engine's talkover on these units: the music under the voice is as loud with the effect as without it. A steady tone is the music, at a pitch the voice
    does not have, so that how loud it is can be read while somebody speaks."""
    mic_fx(kind="off")
    tone = a.root + "/media/STICK/music/tone.wav"
    if not os.path.exists(tone):
        x = (8000 * np.sin(2 * np.pi * 3000 * np.arange(60 * RATE) / RATE)).astype("<i2")
        with wave.open(tone, "wb") as w:
            w.setnchannels(2), w.setsampwidth(2), w.setframerate(RATE)
            w.writeframes(np.repeat(x, 2).tobytes())
    mixer("Channel1/Fader", 1.0, "value")
    mixer("Channel1/Volume/Level", 1.0, "value")
    tr("/Engine/Deck1/Play", False)
    js("(load('/media/STICK/music/tone.wav', 1), 1)")
    time.sleep(4)
    tr("/Engine/Deck1/Speed", 0.5, "value")
    tr("/Engine/Deck1/Play", True)
    time.sleep(3)
    say("INFO", "Engine's talkover here (its switch, whether the unit has one)", [js("!!tr('/Client/Preferences/MicTalkover')"), preference("MicTalkover", field="state"),
        js("Config.audio.mic.hasMic1Talkover")])
    preference("MicTalkover", True, "state")
    time.sleep(1.5)

    def amp(y, hz=3000.0):
        t = np.arange(len(y)) / RATE
        return float(2 * np.abs(np.mean(y[:, 0] * np.exp(-2j * np.pi * hz * t)))) if len(y) else 0.0

    def under_voice(tag):
        start = frames()
        time.sleep(1.0)
        alone = amp(pcm(start, frames() - start))
        x = 1.5 * voice(2.5)
        out, _ = say_into(x)
        during = amp(out[int(1.0 * RATE):int(2.0 * RATE)])
        time.sleep(4)
        say("INFO", "%s: the tone alone and under the voice" % tag, {"alone": round(alone, 4), "under": round(during, 4)})
        return during / max(alone, 1e-9)
    plain = under_voice("no effect")
    mic_fx(kind="reverb", amount=50)
    with_fx = under_voice("reverb")
    check(plain > 0 and abs(with_fx - plain) < 0.02, "the music under the voice is as loud with the effect as without it", {"no effect": round(plain, 4), "reverb": round(with_fx, 4)})
    preference("MicTalkover", False, "state")
    mic_fx(kind="off")
    tr("/Engine/Deck1/Play", False)
    mixer("Channel1/Fader", 0.0, "value")
    mixer("Channel1/Volume/Level", 0.0, "value")


def heard_of_fx():
    """The lead deck's tempo has settled and is where the audio side reads it."""
    want = lambda: tr("/Engine/Master/MasterTempo", field="unnormalized") or 0
    def said():
        p = a.root + "/run/enginex/mic-fx-bpm"
        return float(open(p).read() or 0) if os.path.exists(p) else 0
    until(lambda: abs(want() - said()) < 0.02, bool, 15, 0.1)
    time.sleep(1.0)
    return said()


def case_echo():
    mic_fx(kind="off")
    settle(3)
    for bpm, beats in ((90, "0.5"), (128, "0.5"), (128, "1"), (174, "0.25")):
        seconds = float(beats) * 60.0 / bpm
        if not lead(bpm):
            continue
        mixer("Channel1/Fader", 0.0, "value")
        dry = record()  # before the effect
        time.sleep(1.5)
        mic_fx(kind="echo", amount=60, beats=beats)
        heard = heard_of_fx()
        at, level = repeats(seconds)
        check(near(at, seconds, 5.0), "echo %s beat at %d BPM lead: a repeat every %.0f ms" % (beats, bpm, seconds * 1000), {"ms": at, "lead tempo heard": heard, "level": round(level, 3)})
        mic_fx(kind="off")
        settle(14)  # the click's repeats have ended; a new echo starts in empty memory
        mic_fx(kind="echo", amount=60, beats=beats)
        heard_of_fx()
        time.sleep(1.5)
        wet = record()
        check(same(dry, wet, seconds - 0.004), "echo: the voice is unchanged until the first repeat (%.0f ms, bit for bit)" % (seconds * 1000 - 4),
              {"first difference s": differ_at(dry, wet) if dry is not None and wet is not None else "nothing"})
        mic_fx(kind="off")
        settle(14)
        gone = record()
        check(same(dry, gone, 3.0), "echo off again: bit for bit", differ_at(dry, gone) if gone is not None and dry is not None else "nothing")
    seconds = 0.25 * 60 / 128
    lead(128)
    loud = {}
    for amount in (20, 90):
        mic_fx(kind="echo", amount=amount, beats="0.25")
        heard_of_fx()
        x = np.zeros(int(0.9 * RATE))
        x[CLICK_AT:CLICK_AT + len(chirp())] = 0.7 * chirp()
        e = envelope(say_into(x)[0][:, 0])
        first = int(np.argmax(e))
        k = first + int(seconds * RATE)
        loud[amount] = round(float(e[k - 200:k + 400].max() / e[first]), 4)
        mic_fx(kind="off")
        settle(12)
    check(loud[90] > loud[20] * 2, "the amount sets how much of the echo is heard (first repeat against the click)", loud)


if not until(lambda: seen[0], bool, 200, 1):
    say("FAIL", "Engine's UI did not come up")
    sys.exit(1)
time.sleep(2)
js("dismiss()")
until(lambda: os.path.exists(a.root + "/media/STICK/Engine Library/Database2/m.db"), bool, 90, 1)
os.makedirs(a.root + "/media/STICK/music", exist_ok=True)
for b in SONGS:
    if not os.path.exists(a.root + "/media/STICK/music/lead-%d.wav" % b):
        song(a.root + "/media/STICK/music/lead-%d.wav" % b, b)
for path, field, value in (("Channel1/Volume/Level", "value", 0.0), ("Channel1/Fader", "value", 0.0), ("Mic1/Active", "state", True), ("Mic1/Volume/Level", "value", 0.8), ("Output/Volume/Level", "value", 0.8)):
    tr("/Engine/Mixer/" + path, value, field)
time.sleep(2)

for name in a.cases or ["config", "page", "sound", "routing", "talkover", "echo"]:
    try:
        globals()["case_" + name]()
    except Exception as e:
        import traceback
        traceback.print_exc()
        say("FAIL", "case %s stopped" % name, "%s: %s" % (type(e).__name__, e))
say("INFO", "failures", failures)
sys.exit(1 if failures else 0)
