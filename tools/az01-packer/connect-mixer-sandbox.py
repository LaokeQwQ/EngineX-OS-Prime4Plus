#!/usr/bin/env python3
"""Sandbox only, build host, never ships. #583: players and an X1850 on one network cable, and where a track that is previewed in the list is heard.

Every unit is a real Engine in stem-fx-sandbox.sh. The mixer is one too: Engine has a start option for it, -simulateMixer <channels> ("Simulates a
network mixer"). The mixer's faders are moved in its own state; the players show what they know of it. What each player gives to its two outputs is
recorded, so a case says where the preview was heard and not what the screen claims.

    enginex-run sandbox -- python3 tools/az01-packer/connect-mixer-sandbox.py <work-dir> [--players 1|2] [--stock] [--board JP13] [cases ...]

Cases: look (what a player knows of the mixer), preview (as it stands), check (PASS / FAIL for every situation of a preview, ours), page (the mixer opens its assignment page: is there anything to choose?),
assign (player 1: A on CH2, B on CH1; player 2: A on CH3, B on CH4, as in the report), faders (own ones up, one after the other), playing (Layer A plays), lost (does the mixer's answer come by itself, or when asked for again?), rule (where a preview goes, by the faders), cycle (the mixer is switched off and on in the middle of a set; the players
hang on its network switch, so they lose each other too), restart (the players' own software restarts, as after a changed setting or an update).
Whether the question is lost is a matter of chance: --rounds repeats cycle and restart and counts, --delay makes the cable slower.
--mixer real takes x1850_standin.py instead of Engine's own mixer: written after a recording of a real one (it calls the players, asks its own questions first,
writes the player number, keeps its id over a restart). Its cases say PASS or FAIL: `real` (what each player shows --watch seconds after switching on, then after the mixer alone was off and on), `again` (the players'
software restarts), `toggle` (the layout is changed with the mixer on, then the mixer restarts), `colours` (the mixer has each player's own two), `layers` (what it hears of a player's two layers), `volumes` (its faders arrive at them), `other` (what the other player hears of a player's decks), `rounds` (it asks everything --rounds times while both play), `quick` (the mixer is away for a moment only), `beat` (does the mixer get beats and every answer on the call it makes as a player starts, and on a later one),
`comeback` (the players are restarted one after the other, --restarts, with the mixer on all the time; after each, what it has heard since it last called them).
--first players leaves the mixer's network switch dead until the players have started, as it is when the mixer is off.
The work directory is stem-fx-sandbox.sh's: once prepared (SFX_PREPARE=1 ... stem-fx-sandbox.sh <work-dir> JP13) a run takes about two minutes.
Results in <work-dir>/connect.jsonl, one line per case.
"""
import argparse
import hashlib
import json
import os
import pathlib
import re
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.request

import numpy as np

HERE = pathlib.Path(__file__).resolve().parent
p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("work")
p.add_argument("--board", default="JP13")
p.add_argument("--players", type=int, default=1)
p.add_argument("--watch", default="5,30", help="seconds after which the case real looks at the players")
p.add_argument("--channels", type=int, default=4, help="of the mixer; 0 starts none")
p.add_argument("--mixer", choices=("engine", "real"), default="engine", help="Engine's own -simulateMixer, or the stand-in made after a real one's recording")
p.add_argument("--rule", choices=("colours", "answers", "open"), default="colours", help="of the stand-in: what a player has to answer before it is told the channels")
p.add_argument("--stock", action="store_true", help="the official software on the players (the mixer always runs it)")
p.add_argument("--settings", default="", help="more lines of settings.conf for the players, key=value,key=value")
p.add_argument("--roles", default="13,24", help="of player 1 and 2 in the 4-deck layout; auto: by the number Engine wrote down when it last ended, as on a unit")
p.add_argument("--layout", choices=("stock", "4decks"), default="stock", help="4decks: player 1 has decks 1 and 3, player 2 has 2 and 4, the others are silent copies")
p.add_argument("--restarts", default="p1:end,p2:end,p2:cut,p1:cut", help="of the case comeback: which player restarts, and how: end (its software ends by itself and writes down what it knows) or cut (its mains are pulled)")
p.add_argument("--rounds", type=int, default=1)
p.add_argument("--delay", type=int, default=0, help="ms, each way, of every cable")
p.add_argument("--first", choices=("together", "mixer", "players"), default="together", help="who is switched on first and has started when the others follow")
p.add_argument("--stick", help="the players' drive: a directory made by preview-sound-stick.py")
p.add_argument("--hold", action="store_true", help="after the cases, keep everything up until <work-dir>/stop exists")
p.add_argument("--js", help="<unit>:<expression>, asked of a held run")
p.add_argument("cases", nargs="*")
a = p.parse_args()
W = pathlib.Path(a.work).resolve()
KEY = "c583" + hashlib.sha256(str(W).encode()).hexdigest()[:4]
SWITCH = KEY + "sw"  # the mixer's network switch, in a network of its own: the host's firewall has no say on it
OUTPUTS, RATE = 4, 48000
ROLE = dict(zip(("p1", "p2"), a.roles.split(",")))
TONE = {"Wav One": 500, "Wav Two": 700, "Wav Three": 900, "Deck Song": 2500}  # preview-sound-stick.py


def sh(cmd, check=True):
    return subprocess.run(cmd, shell=True, check=check, capture_output=True, text=True)


class Unit:
    """One Engine in a network of its own, on the common bridge."""

    def __init__(self, name, number, stock, args="", host="SC6000"):
        self.host = host
        self.name, self.ns, self.ip = name, KEY + name, "169.254.58.%d" % (10 + number)
        self.dir = W / (a.board + "-" + name)
        self.env = {**os.environ, "SFX_NETNS": self.ns, "SFX_UNIT": str(number), "SFX_TAG": "-" + name, "SFX_HOLD": "1", "SFX_NO_DRAW": "1",
                    "SFX_STOCK": "1" if stock else "0", "SFX_ARGS": args, "SFX_SECONDS": "900", "SFX_PPM": str(number * 7)}
        if a.stick:
            self.env["SFX_STICK"] = a.stick
        if a.mixer == "real":
            self.env["SFX_KEEP"] = str(W / ("keep-" + name))
        self.proc = None
        self.layout(a.layout)

    def layout(self, layout):
        """From the next start on: what engine-ui-guard finds out before each start on a unit."""
        self.role = ROLE[self.name] if layout == "4decks" and self.name in ROLE else ""
        if self.role == "auto":  # as engine-ui-guard has it: the number Engine wrote down when it last ended, 1 on a new unit
            state = W / ("keep-" + self.name) / "data/AIR Music Technology/Engine/State/PlanckClientState.json"
            number = re.search(r'"Player": \{[^}]*?"string": "(\d*)"', state.read_text(), re.S) if state.is_file() else None
            self.role = "24" if number and int(number[1] or 1) % 2 == 0 else "13"
        self.env.pop("SFX_BEFORE", None)
        self.env.pop("SFX_SETTINGS", None)
        if self.role:
            self.env["SFX_BEFORE"] = "mkdir -p /run/enginex-assignments; printf %%s %s > /run/enginex-assignments/role" % self.role
            self.env["SFX_SETTINGS"] = "four_deck_waveform=1\\nfour_deck_role=%s\\n" % self.role + "".join(x + "\\n" for x in a.settings.split(",") if x)

    def cable(self):
        sh("ip netns add %s" % self.ns)
        sh("ip link add name port-%s netns %s type veth peer name eth0 netns %s && ip -n %s link set port-%s master sw0 up" % (self.name, SWITCH, self.ns, SWITCH, self.name))
        sh("ip -n %s link set eth0 address 02:58:00:00:00:%02x" % (self.ns, int(self.ip.rsplit(".", 1)[1])))  # the same card after a power cut
        sh("ip -n %s addr add %s/16 brd 169.254.255.255 dev eth0 && ip -n %s link set eth0 up" % (self.ns, self.ip, self.ns))
        sh("ip -n %s route add default dev eth0" % self.ns)
        if a.delay:
            sh("tc -n %s qdisc add dev eth0 root netem delay %dms" % (self.ns, a.delay))

    def pids(self, engine=False):
        """Everything that runs in this unit's network, or its Engine alone."""
        found = [int(x) for x in sh("ip netns pids %s" % self.ns, check=False).stdout.split()]
        if engine:
            found = [x for x in found if sh("readlink /proc/%d/exe" % x, check=False).stdout.strip().endswith("/usr/Engine/Engine")]
        return found

    def leave(self):
        """The software restarts as after a changed setting: Engine writes down what it knows (its id, its number) and ends by itself."""
        try:
            self.js("(later(300, 'Planck.quit(QuitReasons.AnalyticsChange, true)'), 1)")
            self.proc.wait(timeout=40)
        except (RuntimeError, subprocess.TimeoutExpired):
            print("INFO %s did not end by itself" % self.name, flush=True)
            self.stop()
        bad = re.findall(r"Aborted|Segmentation fault|Bus error|Illegal instruction", (W / ("unit-%s.log" % self.name)).read_text(errors="replace"))
        print("INFO %s ended %s" % (self.name, "badly: " + ", ".join(bad) if bad else "well"), flush=True)

    def stop(self, power_cut=False):
        """The Engine ends as a service stop ends it, or everything at once."""
        for x in self.pids(engine=not power_cut):
            try:
                os.kill(x, signal.SIGKILL if power_cut else signal.SIGTERM)
            except ProcessLookupError:
                pass
        try:
            self.proc.wait(timeout=30)
        except subprocess.TimeoutExpired:
            for x in self.pids():
                os.kill(x, signal.SIGKILL)
            self.proc.wait(timeout=30)

    def cut(self):
        """The mains are pulled: the cable is dead first, so nobody hears a goodbye and no line is closed, then everything is gone at once."""
        sh("ip -n %s link set port-%s down" % (SWITCH, self.name))
        self.stop(power_cut=True)
        sh("ip netns del %s" % self.ns)
        sh("ip -n %s link del port-%s" % (SWITCH, self.name), check=False)
        time.sleep(3)
        self.engine = None
        self.cable()

    def start(self):
        log = open(W / ("unit-%s.log" % self.name), "w")
        # a unit announces itself by its host name, and a player knows a mixer by it
        self.proc = subprocess.Popen(["unshare", "--uts", "sh", "-c", 'hostname "$1"; shift; exec bash "$@"', "sh", self.host, str(HERE / "stem-fx-sandbox.sh"), str(W), a.board], env=self.env, stdout=log, stderr=log, start_new_session=True)

    def js(self, code):
        """The value of an expression in this unit's screen."""
        box = {}

        def ask():
            try:
                with open("/run/netns/" + self.ns) as f:
                    os.setns(f.fileno(), os.CLONE_NEWNET)  # this thread only
                with urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:9120/run", data=code.encode()), timeout=70) as r:
                    box.update(json.load(r))
            except Exception as e:
                box["error"] = repr(e)
        t = threading.Thread(target=ask)
        t.start()
        t.join()
        if box.get("error"):
            raise RuntimeError("%s: %s: %s" % (self.name, code[:90], box["error"]))
        return box.get("value")

    def get(self, *paths):
        return dict(zip(paths, self.js("%s.map(get)" % json.dumps(paths))))

    def pcm(self):
        """The recording lies in the unit's own mounts: seen through its Engine."""
        if not getattr(self, "engine", None) or not os.path.exists("/proc/%d" % self.engine):
            self.engine = self.pids(engine=True)[0]
        return "/proc/%d/root/tmp/pcm.raw" % self.engine

    def frames(self):
        return os.path.getsize(self.pcm()) // (4 * OUTPUTS)

    def heard(self, start, seconds, hz):
        """How loud a tone is on each output pair, in dB of full scale."""
        n = int(RATE * seconds)
        with open(self.pcm(), "rb") as f:
            f.seek(start * 4 * OUTPUTS)
            x = np.frombuffer(f.read(n * 4 * OUTPUTS), dtype="<i4").reshape(-1, OUTPUTS).astype(np.float64) / 2147483648.0
        w = np.hanning(len(x))
        # the card may be opened at twice the rate its clock runs at here: the tone is where it is
        level = np.max([np.abs((np.exp(-2j * np.pi * hz * np.arange(len(x)) / r) * w) @ x) * 2 / w.sum() for r in (RATE, 2 * RATE)], axis=0)
        return [round(20 * float(np.log10(max(level[2 * i:2 * i + 2].max(), 1e-6))), 1) for i in range(OUTPUTS // 2)]


class RealMixer(Unit):
    """x1850_standin.py in a network of its own; as in the real one, the switch between the players lives and dies with it."""

    def start(self):
        sh("ip -n %s link set sw0 up" % SWITCH)
        self.proc = subprocess.Popen(["ip", "netns", "exec", self.ns, "python3", "-I", str(HERE / "x1850_standin.py"), "--ip", self.ip, "--name", self.host, "--rule", a.rule,
                                      "--channels", str(a.channels), "--log", str(W / "standin.jsonl")], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, start_new_session=True)

    def stop(self, power_cut=True):
        if power_cut and self.proc and self.proc.poll() is None:
            sh("ip -n %s link set sw0 down" % SWITCH)
        self.proc.kill()
        self.proc.wait()

    def ask(self, line):
        self.proc.stdin.write(line + "\n")
        self.proc.stdin.flush()
        return json.loads(self.proc.stdout.readline())


def until(get, ok, seconds, every=0.3):
    end = time.time() + seconds
    while True:
        try:
            v = get()
        except RuntimeError:
            v = None
        if v is not None and ok(v):
            return v
        if time.time() > end:
            return v
        time.sleep(every)


def both(units, f):
    """The same for several units at once."""
    out, ts = {}, []
    for u in units:
        t = threading.Thread(target=lambda u=u: out.__setitem__(u.name, f(u)))
        t.start()
        ts.append(t)
    for t in ts:
        t.join()
    return out


# --- what a DJ does ------------------------------------------------------------------------------------------------------------------------

WATCH = """(function () {
    if (probe.shots.wired) return 1
    const pc = Planck.librarianController.previewController
    probe.shots.wired = 1; probe.shots.no = []
    pc.rejected.connect(function (r) { probe.shots.no.push(String(r)) })
    return 1 })()"""
KNOWS = """(function () { const e = Planck.engineConnect; return { channels: e.numberOfMixerChannels, mixer: String(e.mixerUuid),
    page: get('/Client/EngineConnect/StartConnectTo'), uuid: get('/Client/EngineConnect/MixerUuid'), me: get('/Network/NetworkId'),
    isPlayer: Config.device.isPlayer, decks: Config.audio.numberOfDecks, role: typeof root.scFourDeckRole === 'string' ? root.scFourDeckRole : null,
    fader: [1, 2, 3, 4].map(function (n) { return get('/Engine/Deck' + n + '/ExternalMixerVolume') }), deckFader: [1, 2, 3, 4].map(function (n) { return get('/Engine/Deck' + n + '/DeckFaderVolume') }),
    left: get('/GUI/Decks/DeckLeft/Layer'), right: get('/GUI/Decks/DeckRight/Layer'),
    safety: get('/Client/Librarian/Preview/Safety/Deck'), active: get('/GUI/Decks/Deck/ActiveDeck'), layer: get('/GUI/Decks/Deck/Layer'),
    head: get('/Engine/Mixer/HeadphoneChannel/Preview'), preview: get('/Client/Librarian/Preview/Enabled') } })()"""


def ready(u):
    if isinstance(u, RealMixer):
        return True
    up = until(lambda: u.js("1") or u.proc.poll(), lambda v: v is not None, 120, 1) if u.proc.poll() is None else None
    up = up and u.proc.poll() is None
    if not up:
        return False
    time.sleep(2)
    u.js("dismiss()")
    u.js(WATCH)
    return True


def open_list(u):
    pick = ("(() => { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.model(); for (let i = 0; i < m.rowCount(); i++)"
            " if (/%s$/.test(String(m.data(m.index(i, 0), 257)))) { s.select(m.index(i, 0)); return 1 } return 0 })()")
    for name in ("SamplerDemoDevice", "STICK"):
        u.js(pick % name)
        until(lambda: u.js("Planck.librarianController.devicesController.getCurrentDevicePath()"), lambda v: v.endswith(name), 8)
    u.js("(tr('/GUI/ShowBrowseView').state = true, tapText('Tones'))")
    return until(lambda: u.js("find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && shown(o)).length"), lambda n: n > 3, 15)


ROW = """(function (title) {
    const list = find(o => o.objectName === 'Browser_TrackList')[0]
    const row = find(o => o.objectName === 'EmbeddedTracklistRowDelegate' && find(t => t.text === title && 'font' in t, o).length, list)[0]
    return [list, row] })"""


def preview(u, title, seconds=1.0):
    """Selects a track and presses its headphone. Returns how loud its tone is on each output, and why it was refused, if it was."""
    u.js("(probe.shots.no = [], (function () { const r = %s(%s); if (!r[1]) return 'no row'; r[1].forceActiveFocus(); r[0].currentRowIndex = r[1].index; return 'ok' })())" % (ROW, json.dumps(title)))
    time.sleep(0.4)
    did = u.js("(function () { const r = %s(%s); const b = find(o => o.objectName === 'Preview_Button', r[1])[0]; if (!b) return 'no button'; b.pressed(); return 'pressed' })()" % (ROW, json.dumps(title)))
    time.sleep(1.5)
    at = u.frames()
    time.sleep(seconds + 0.3)
    out = {"did": did, "plays": u.js("Planck.librarianController.previewController.isPlaying"), "refused": u.js("probe.shots.no"),
           "safety": u.get("/Client/Librarian/Preview/Safety/Deck"), "dB": u.heard(at, seconds, TONE[title])}
    u.js("(Planck.librarianController.previewController.stopPreview(), 1)")
    time.sleep(0.3)
    return out


LAYERS = ("/GUI/Decks/Deck/Layer", "/GUI/Decks/DeckLeft/Layer", "/GUI/Decks/DeckRight/Layer")


def layer(u, n):
    """The layer the player's panel and list belong to: 1 = A, 2 = B. In the 4-deck layout each half of the screen has one."""
    u.js("%s.forEach(function (p) { const t = tr(p); if (t && t.index !== undefined) t.index = %d })" % (json.dumps(LAYERS), n - 1))
    time.sleep(0.5)
    return u.get(*LAYERS)


def fader(mixer, ch, v):
    return mixer.js("(function () { const t = tr('/Mixer/CH%dfaderPosition'); if (!t) return null; t.unnormalized = %s; return get('/Mixer/CH%dfaderPosition') })()" % (ch, v, ch))


def say(case, **what):
    line = json.dumps({"case": case, "software": "official" if a.stock else "ours", "layout": a.layout, "first": a.first, **what}, ensure_ascii=False)
    print(line, flush=True)
    with open(W / "connect.jsonl", "a") as f:
        f.write(line + "\n")


def case_look(players, mixer):
    say("look", players=both(players, lambda u: u.js(KNOWS)),
        mixer=mixer and mixer.get("/Network/NetworkId", "/Mixer/NumberOfChannels", *["/Mixer/CH%dfaderPosition" % n for n in (1, 2, 3, 4)],
                                  *["/Mixer/ChannelAssignment%d" % n for n in (1, 2, 3, 4)]))


def case_preview(players, mixer, note="as it stands"):
    for n in (1, 2):
        at = both(players, lambda u: layer(u, n))
        say("preview", note=note, layer="AB"[n - 1], at=at, heard=both(players, lambda u: preview(u, "Wav Two")))


def mixer_id(mixer):
    return mixer.get("/Network/NetworkId")["/Network/NetworkId"]["string"]


def case_page(players, mixer):
    """The mixer's Engine Connect button is held: it writes its own id into StartConnectTo of the players."""
    both(players, lambda u: u.js("(tr('/Client/EngineConnect/StartConnectTo').string = %s, 1)" % json.dumps(mixer_id(mixer))))
    time.sleep(3)
    say("page", shown=both(players, lambda u: u.js("find(o => /^[1-4]$|^None$/.test(o.text) && 'font' in o && shown(o)).map(o => o.text)")), players=both(players, lambda u: u.js(KNOWS)))


CHANNELS = {"p1": (2, 1), "p2": (3, 4)}


def case_assign(players, mixer):
    put = """(function (mixer, ch, layer) { const p = Planck.getProperty('/RemoteState/' + mixer + '/RemoteProperties/Mixer/ChannelAssignment' + ch)
        if (!p || !p.translator) return 'nothing there'
        p.translator.string = Planck.engineConnect.generateChannelAssignmentString(tr('/Network/NetworkId').string, layer); return 'written' })"""
    case_lost(players, mixer)
    me = mixer_id(mixer)
    did = both(players, lambda u: [u.js("%s(%s, %d, %d)" % (put, json.dumps(me), ch, n + 1)) for n, ch in enumerate(CHANNELS[u.name])])
    time.sleep(1.5)
    say("assign", did=did)
    case_look(players, mixer)
    case_preview(players, mixer, "assigned, all faders down")


def case_faders(players, mixer):
    for up in ("A", "B", "both"):
        for u in players:
            for n, ch in enumerate(CHANNELS[u.name]):
                fader(mixer, ch, 1 if up in ("AB"[n], "both") else 0)
        time.sleep(1)
        case_look(players, mixer)
        case_preview(players, mixer, "fader up: " + up)
    for ch in (1, 2, 3, 4):
        fader(mixer, ch, 0)


def case_playing(players, mixer):
    both(players, lambda u: u.js("load('/media/STICK/Music/deck-song.wav', 1)"))
    both(players, lambda u: until(lambda: u.js("deck(1)"), lambda v: v["loaded"], 30, 0.5))
    both(players, lambda u: u.js("(tr('/Engine/Deck1/Play').state = true, 1)"))
    time.sleep(1.5)
    at = {u.name: u.frames() for u in players}
    time.sleep(1.3)
    say("playing", deck1={u.name: u.heard(at[u.name], 1.0, TONE["Deck Song"]) for u in players})
    both(players, open_list)
    case_preview(players, mixer, "Layer A plays")
    both(players, lambda u: u.js("(tr('/Engine/Deck1/Play').state = false, 1)"))


def answered(players, seconds=30):
    """How long each player took to know the mixer's channels, or None: the assignment page is empty then."""
    def one(u):
        t = time.time()
        v = until(lambda: u.js("Planck.engineConnect.numberOfMixerChannels"), lambda n: n > 0, seconds, 0.25)
        return round(time.time() - t, 1) if v else None
    return both(players, one)


def case_cycle(players, mixer):
    for n in range(a.rounds):
        sh("ip -n %s link set sw0 down" % SWITCH)  # the switch is in the mixer
        mixer.stop(power_cut=True)
        time.sleep(8)
        gone = both(players, lambda u: u.js(KNOWS))
        sh("ip -n %s link set sw0 up" % SWITCH)
        mixer.start()
        up = ready(mixer)
        say("cycle", round=n + 1, mixer_up=up, while_off={k: [v["uuid"], v["channels"]] for k, v in gone.items()})
        case_lost(players, mixer)
    case_page(players, mixer)
    case_preview(players, mixer, "after the mixer was off and on")


def case_restart(players, mixer):
    for n in range(a.rounds):
        for u in players:
            u.stop()
            u.start()
        up = both(players, ready)
        say("restart", round=n + 1, up=up)
        case_lost(players, mixer)
    both(players, open_list)
    case_page(players, mixer)
    case_preview(players, mixer, "after the players' restart")


def ask_again(u):
    """What cures an empty assignment page: the question is taken back and asked anew."""
    u.js("(function () { const m = tr('/Client/EngineConnect/MixerUuid').string; if (!m) return 0; ['Unregister', 'Register'].forEach(function (k) {"
         " const t = tr('/RemoteState/' + m + '/' + k); t.string = ''; t.string = '/Mixer/NumberOfChannels' }); return 1 })()")


def case_lost(players, mixer):
    """Does the player get the mixer's channels by itself, and if not, when it asks again?"""
    by_itself = answered(players, 10)
    late = [u for u in players if by_itself[u.name] is None]
    for u in late:
        ask_again(u)
    say("lost", mixer_known=both(players, lambda u: u.get("/Client/EngineConnect/MixerUuid")["/Client/EngineConnect/MixerUuid"]["string"] == mixer_id(mixer)),
        seconds=by_itself, asked_again=answered(late, 5) if late else {})


def case_rule(players, mixer):
    """Where a preview goes, by the faders the player has been told of (a real mixer writes them into ExternalMixerVolume)."""
    decks = {u.name: [int(d) for d in ROLE[u.name]] if a.layout == "4decks" else [1, 2] for u in players}
    for up in ("none", "A", "B", "both"):
        def tell(u):
            for n, d in enumerate(decks[u.name]):
                u.js("(tr('/Engine/Deck%d/ExternalMixerVolume').value = %d, 1)" % (d, up in ("AB"[n], "both")))
        both(players, tell)
        case_preview(players, mixer, "faders up: " + up)
    both(players, lambda u: [u.js("(tr('/Engine/Deck%d/ExternalMixerVolume').value = 0, 1)" % d) for d in decks[u.name]])


SAFETY = "/Client/Librarian/Preview/Safety/Deck"


def case_check(players, mixer):
    """Every situation a preview can start or go on in, by what both outputs play: PASS or FAIL. Ours only; the faders need a mixer."""
    res = {u.name: [] for u in players}

    def one(u):
        own = [int(d) for d in u.role] if u.role else [1, 2]
        layers = (0, 1) if len(own) > 1 else (0,)
        js = u.js
        row = "(function () { const r = %s('%%s'); r[1].forceActiveFocus(); r[0].currentRowIndex = r[1].index; return 1 })()" % ROW
        press = "(find(o => o.objectName === 'Preview_Button', %s('%%s')[1])[0].pressed(), 1)" % ROW
        busy = [False, False]

        def result(ok, text, detail):
            res[u.name].append(bool(ok))
            print("%s %s role %s: %s | %s" % ("PASS" if ok else "FAIL", u.name, u.role or "stock", text, detail), flush=True)

        def on(n):
            if len(own) > 1:
                js("%s.forEach(function (p) { const t = tr(p); if (t && t.index !== undefined) t.index = %d })" % (json.dumps(LAYERS), n))
                time.sleep(0.2)

        def start(title, wait=0.9):
            js("(probe.shots.no = [], 1)")
            js(row % title)
            time.sleep(0.25)
            at = u.frames()
            js(press % title)
            time.sleep(wait)
            return at

        def now(title, seconds=0.5):
            at = u.frames()
            time.sleep(seconds + 0.25)
            return [v > -40 for v in u.heard(at, seconds, TONE[title])]

        def loud(at, seconds):
            """ms of any sound on each output from a frame on"""
            n = int(RATE * seconds)
            with open(u.pcm(), "rb") as f:
                f.seek(at * 4 * OUTPUTS)
                x = np.abs(np.frombuffer(f.read(n * 4 * OUTPUTS), dtype="<i4").reshape(-1, OUTPUTS).astype(np.int64))
            x = x[:len(x) // 48 * 48].reshape(-1, 48, OUTPUTS).max(1) > 1 << 20
            return [int(x[:, 2 * i:2 * i + 2].any(1).sum()) for i in range(OUTPUTS // 2)]

        def stop():
            js("(Planck.librarianController.previewController.stopPreview(), 1)")
            time.sleep(0.25)

        def play(n, yes):
            js("(tr('/Engine/Deck%d/Play').state = %s, 1)" % (own[n], "true" if yes else "false"))
            busy[n] = yes
            time.sleep(0.4)

        def faders(a_up, b_up):
            js("(tr('/Engine/Deck1/ExternalMixerVolume').value = %s, tr('/Engine/Deck2/ExternalMixerVolume').value = %s, 1)" % (a_up, b_up))
            time.sleep(0.1)

        def want(n, up=(0, 0)):
            """The output a preview belongs on when the list is on layer n; None: refused."""
            return next((k for k in ([n, 1 - n] if len(own) > 1 else [0]) if not busy[k] and up[k] < 0.1), None)

        def expect(text, n, up=(0, 0), title="Wav Two"):
            on(n)
            start(title)
            got, k = now(title), want(n, up)
            why = js("probe.shots.no")
            stop()
            result(got == [k == 0, k == 1] and (k is not None or len(why) == 1), "%s, list on Layer %s" % (text, "AB"[n]),
                   "heard on %s, meant %s%s" % ([x for x, g in zip("AB", got) if g], "refused" if k is None else "AB"[k], ", said " + str(why) if why else ""))

        # the first sound, and song after song
        for n in layers:
            on(n)
            ms = loud(start("Wav Two", 1.2), 1.0)
            result(ms[n] > 300 and ms[1 - n] == 0, "idle, list on Layer %s: from the first sample" % "AB"[n], "ms on A, B: %s" % ms)
            at = u.frames()
            for t in ("Wav One", "Wav Three", "Wav Two", "Wav One"):
                start(t, 0.15)
            time.sleep(0.8)
            ms = loud(at, 1.8)
            result(ms[n] > 300 and ms[1 - n] == 0 and now("Wav One")[n], "four songs quickly", "ms on A, B: %s" % ms)
            stop()
        if len(own) > 1:
            on(0)
            start("Wav Two")
            at = u.frames()
            on(1)
            time.sleep(0.6)
            ms, still = loud(at, 0.6), now("Wav Two")
            start("Wav One")
            result(ms[1] == 0 and still == [True, False] and now("Wav One") == [False, True], "the layer changes meanwhile: goes on where it is, the next song on the new layer", "ms %s" % ms)
            stop()
        # decks that play
        for n in layers:
            js("load('/media/STICK/Music/deck-song.wav', %d)" % own[n])
        until(lambda: [js("deck(%d)" % own[n])["loaded"] for n in layers], all, 30, 0.4)
        open_list(u)
        for n in layers:
            on(n)
            start("Wav Two")
            was = now("Wav Two")
            play(n, True)
            time.sleep(0.2)
            result(was[n] and now("Wav Two") == [False, False], "PLAY on the preview's own deck ends it", "before %s" % was)
            for k in layers:
                expect("Layer %s plays" % "AB"[n], k)
            play(n, False)
        if len(own) > 1:
            play(0, True)
            play(1, True)
            for k in layers:
                expect("both layers play", k)
            play(0, False)
            play(1, False)
        # a mixer is there, and tells of its faders: by layer (Engine's own mixer does not send them, so they are put where a mixer writes them)
        if not mixer:
            return
        result(js("Planck.engineConnect.numberOfMixerChannels") == 4, "the mixer's channels are known", "")
        for up in ((0, 0), (1, 0), (0, 1), (1, 1)):
            faders(*up)
            for k in layers:
                expect("faders A, B at %s" % (up,), k, up)
        for n in layers:
            faders(0, 0)
            on(n)
            start("Wav Two")
            was = now("Wav Two")
            faders(*((1, 0) if n == 0 else (0, 1)))
            time.sleep(0.2)
            result(was[n] and now("Wav Two") == [False, False], "the fader of Layer %s goes up meanwhile: it ends" % "AB"[n], "before %s" % was)
        faders(0, 0)
    errors = both(players, lambda u: _guard(one, u))
    say("check", role={u.name: u.role for u in players}, passed={k: sum(v) for k, v in res.items()}, failed={k: v.count(False) for k, v in res.items()},
        broke={k: v for k, v in errors.items() if v})


def _guard(f, u):
    try:
        f(u)
    except Exception as e:
        return repr(e)[:300]


SHOWN = """(function () { const e = Planck.engineConnect, m = String(e.mixerUuid), p = get('/Client/Preferences/Player'), at = function (n) {
        const q = Planck.getProperty('/RemoteState/' + m + '/RemoteProperties/Mixer/ChannelAssignment' + n); if (!q || !q.translator || !q.translator.string) return null
        return JSON.parse(q.translator.string).string }
    return { mixer: m !== '', channels: e.numberOfMixerChannels, number: p && p.string, assigned: m ? [1, 2, 3, 4].map(at) : [], page: (get('/Client/EngineConnect/StartConnectTo') || {}).string !== '',
        role: typeof root.scFourDeckRole === 'string' ? root.scFourDeckRole : null, conflict: root.scRoleConflict || 0,
        buttons: find(o => o.objectName === 'EngineConnectLayer' || /^[1-4]$|^None$/.test(o.text) && 'font' in o && shown(o)).map(o => o.text) } })()"""


def watch(players, mixer, note, seconds=None):
    """What each player shows, some seconds after something happened. Returns whether all of them have the mixer's channels, and each its own two."""
    t0, good = time.time(), False
    for s in seconds or [int(x) for x in a.watch.split(",")]:
        time.sleep(max(0, t0 + s - time.time()))
        now = both(players, lambda u: u.js(SHOWN))
        ids = {u.name: u.js("get('/Network/NetworkId').string") for u in players}
        for v in now.values():
            v["assigned"] = [next((x.replace(i, n) for n, i in ids.items() if x and i in x), x) for x in v["assigned"]]
        called = {u["id"]: u for u in mixer.ask("state")["units"].values()} if mixer.proc.poll() is None else {}
        good = all(v["channels"] == a.channels and {n + ",1", n + ",2"} <= set(v["assigned"]) for n, v in now.items())
        say("real", note=note, after=s, channels_known=good, players=now, mixer={"open questions": {n: called[i]["open"] if i in called else "not called" for n, i in ids.items()},
                                                                                "colours": {n: called[i]["colours"] if i in called else None for n, i in ids.items()}})
    return good


def verdict(ok, text):
    print("%s %s, %s: %s" % ("PASS" if ok else "FAIL", "official" if a.stock else "ours", a.layout, text), flush=True)


def case_real(players, mixer):
    """What each player shows of a mixer that behaves like a real one, then its Engine Connect button is held, then it is switched off and on alone."""
    verdict(watch(players, mixer, "switched on, first " + a.first), "switched on, %s first: every player has its channels" % a.first)
    mixer.ask("connect")
    watch(players, mixer, "Engine Connect held", (3,))
    mixer.ask("release")
    mixer.stop()
    watch(players, mixer, "the mixer is off", (12,))
    mixer.start()
    verdict(watch(players, mixer, "the mixer is on again"), "the mixer was off and on")


def restart(players, layout=None):
    for u in players:
        u.leave()
        u.layout(layout or a.layout)
        u.start()
    return both(players, ready)


def case_again(players, mixer):
    """The players' own software restarts, one after the other, as after a setting or an update; the mixer stays on."""
    restart(players)
    verdict(watch(players, mixer, "the players were restarted"), "the players were restarted")


def case_toggle(players, mixer):
    """What the owner of #583 found by hand: channels chosen with the layout off are still there when it is switched on, until the mixer restarts."""
    for layout in ("stock", "4decks"):
        restart(players, layout)
        verdict(watch(players, mixer, "layout now: " + layout), "layout changed to " + layout)
    mixer.stop()
    time.sleep(15)
    mixer.start()
    verdict(watch(players, mixer, "then the mixer was off and on"), "then the mixer was off and on")


def case_quick(players, mixer):
    """The mixer is away for a moment only. Engine does not notice, keeps what it knew and never asks again (the official software as well)."""
    for away in (4, 8, 12, 16):
        mixer.stop()
        time.sleep(away)
        mixer.start()
        time.sleep(8)
        asked = {u["id"]: u["asked_channels"] for u in mixer.ask("state")["units"].values()}
        ids = {u.name: u.js("get('/Network/NetworkId').string") for u in players}
        say("quick", away=away, asked_again={n: asked.get(i, 0) for n, i in ids.items()}, players=both(players, lambda u: u.js(SHOWN)))


OWN = """(function () { const n = tr('/Client/Preferences/Player').string, own = root.scFourDeckRole || '12'
    return ['A', 'B'].map(function (l, i) { return [String(tr('/Client/Preferences/Profile/Application/PlayerColor' + n + l).color), String(tr('/Engine/Deck' + own[own.length > 1 ? i : 0] + '/Color').color)] }) })()"""


def case_colours(players, mixer):
    """The mixer has the colours of each player's own two layers, also after the DJ has chosen others."""
    def look(text):
        time.sleep(1.5)
        want, told = both(players, lambda u: u.js(OWN)), mixer.ask("state")["units"]
        for u in players:
            got = [str(c)[-6:] for c in next(x["colours"] for ip, x in told.items() if ip == u.ip)]
            verdict([w[-6:] for w, _ in want[u.name]] == got == [d[-6:] for _, d in want[u.name]], "%s, %s: colours chosen and on the decks %s, the mixer has %s" % (u.name, text, want[u.name], got))
    look("as switched on")
    for new in (("#ff8800", "#8800ff"), ("#00ffaa", "#ff0055")):
        both(players, lambda u: u.js("(function () { const n = tr('/Client/Preferences/Player').string; ['A', 'B'].forEach(function (l, i) { tr('/Client/Preferences/Profile/Application/PlayerColor' + n + l).color = %s[i] }); return 1 })()" % json.dumps(new)))
        look("changed to %s and %s" % new)


def facts(u, mixer, key="answers"):
    """[plays, tempo, loop, leads] of a player's Layers A and B: on its decks, and as the mixer has heard of Deck1 and Deck2; [plays, tempo] of every entry of its BeatInfo."""
    own = [int(d) for d in u.role] if u.role else [1, 2]
    real = u.js("%s.map(function (d) { const g = p => tr('/Engine/Deck' + d + '/' + p); return [g('PlayState').state, Math.round(g('Track/CurrentBPM').unnormalized * 10) / 10,"
                " g('Track/LoopEnableState').state, g('DeckIsMaster').state] })" % json.dumps(own))
    told = mixer_hears(u, mixer)
    x = told.get(key) or {}
    get = lambda n, p: x.get("/Engine/Deck%d/%s" % (n, p), {})
    mix = [[get(n, "PlayState").get("state"), round(get(n, "Track/CurrentBPM").get("value", 0), 1), get(n, "Track/LoopEnableState").get("state"), get(n, "DeckIsMaster").get("state")] for n in (1, 2)]
    return real, mix, told.get("beats")


def mixer_hears(u, mixer):
    return next((v for ip, v in mixer.ask("state")["units"].items() if ip == u.ip), {"beats": None})


def heard_right(real, mix, beats):
    """Both ways the mixer hears of the layers say what the layers do."""
    return real == mix and beats == [v[:2] for v in real]


SONGS = {0: ("deck-song.wav", 0.2), 1: ("wav-two.wav", 0.9)}  # layer -> song and place of the pitch fader: two tempos


def play(u, layer, yes=True, load=True):
    d = ([int(x) for x in u.role] if u.role else [1, 2])[layer]
    if yes and load:
        u.js("load('/media/STICK/Music/%s', %d)" % (SONGS[layer][0], d))
        until(lambda: u.js("deck(%d)" % d), lambda v: v["loaded"], 30, 0.5)
    u.js("(function () { const t = tr('/Engine/Deck%d/Speed'); t.softValue = t.value = %s; tr('/Engine/Deck%d/Play').state = %s; return 1 })()" % (d, SONGS[layer][1], d, "true" if yes else "false"))


def case_layers(players, mixer):
    """What the mixer knows as Deck1 and Deck2 of a player are its Layers A and B: its effects run by their tempo. Its questions of the start are too early for the decks (Engine
    drops them, the official software as well, when the mixer was on first), so it asks once more here; BeatInfo comes without a question."""
    mixer.ask("again")
    time.sleep(4)
    for u in players:
        for n in (0, 1):
            play(u, n)
            time.sleep(4)
            real, mix, beats = facts(u, mixer)
            verdict(heard_right(real, mix, beats), "%s, Layer %s plays: layers A, B are [plays, tempo, loop, leads] %s, the mixer hears %s and by BeatInfo [plays, tempo] %s" % (u.name, "AB"[n], real, mix, beats))
            play(u, n, False)
            time.sleep(2)


def case_other(players, mixer):
    """What the other player hears of the same decks, by the same two ways as the mixer: every deck as it is, under its own number. Its silent copies follow that."""
    def told(v, i):
        at = "[1, 2, 3, 4].map(n => tr('/Engine/BeatInfoSenderControl/%s/PositionInSamples' + n).value)" % i
        first = v.js(at)
        time.sleep(0.5)
        plays = v.js("[1, 2, 3, 4].map(function (n) { const t = tr('/RemoteState/%s/RemoteProperties/Engine/Deck' + n + '/PlayState'); return t && t.string ? JSON.parse(t.string).state : null })" % i)
        return plays, [x != y for x, y in zip(first, v.js(at))]
    for u, v in (players, players[::-1]):
        i = u.js("get('/Network/NetworkId').string")
        v.js("(tr('/Engine/BeatInfoSenderControl/%s/Enabled').state = true, 1)" % i)
        for n in (1, 2, 3, 4):  # one a time, as our screens do it
            v.js("(tr('/RemoteState/%s/Register').string = '/Engine/Deck%d/PlayState', 1)" % (i, n))
        for n in (0, 1):
            play(u, n)
            time.sleep(3)
            real = u.js("[1, 2, 3, 4].map(n => tr('/Engine/Deck' + n + '/PlayState').state)")
            plays, moves = told(v, i)
            verdict(any(real) and real == plays == moves, "%s, Layer %s plays: its decks 1 to 4 play %s, %s hears %s and by BeatInfo %s" % (u.name, "AB"[n], real, v.name, plays, moves))
            play(u, n, False)
            time.sleep(1)


def case_volumes(players, mixer):
    """What the mixer writes into a player, the faders of its Layers A and B, still arrives where our screens take it from, on the player it belongs to alone."""
    def shown():
        time.sleep(1)
        return both(players, lambda u: [round(v, 2) for v in (u.js("root.scFaders") or u.js("[1, 2].map(n => tr('/Engine/Deck' + n + '/ExternalMixerVolume').value)"))])
    given = mixer.ask("state")["assignment"]
    ids = {u.js("get('/Network/NetworkId').string"): u.name for u in players}
    for ch, whose in sorted(given.items()):
        who, layer = next((n for i, n in ids.items() if i in whose), None), int(whose[-1])
        mixer.ask("fader %s 0.7" % ch)
        got = shown()
        verdict(got == {u.name: [0.7 if (u.name, n) == (who, layer) else 0.0 for n in (1, 2)] for u in players}, "fader %s is up, it is %s of %s: faders of layers A, B %s" % (ch, "Layer " + "AB"[layer - 1], who, got))
        mixer.ask("fader %s 0" % ch)
    verdict(set(map(tuple, shown().values())) == {(0.0, 0.0)}, "all faders are down")


def frozen(u):
    """Engine's own freeze checker, and whether the screen answers at once."""
    t = time.time()
    u.js("1")
    return len(re.findall("probes have frozen", (u.dir / "engine.log").read_text(errors="replace"))), round(time.time() - t, 1)


def case_rounds(players, mixer):
    """The mixer asks all its questions again and again: both players play, songs are loaded, the mixer is switched off and on. Nobody may stand still."""
    good = 0
    for n in range(a.rounds):
        if n % 4 == 0:
            both(players, lambda u: play(u, 0))
        if n % 4 == 2:
            both(players, lambda u: play(u, 1))  # a LOAD on the other layer while the first one plays
        if n % 5 == 4:
            mixer.stop()
            time.sleep(14)
            mixer.start()
        else:
            mixer.ask("again")
        until(lambda: all(len(v["answers"]) >= 13 for v in mixer.ask("state")["units"].values()) and len(mixer.ask("state")["units"]) == len(players), bool, 20, 0.5)
        time.sleep(2)
        got = {u.name: facts(u, mixer) for u in players}
        still = both(players, frozen)
        ok = all(heard_right(*v) for v in got.values()) and all(v[0] == 0 for v in still.values())
        good += ok
        if not ok:
            print("  round %d: layers, what the mixer hears and its BeatInfo %s, frozen and seconds %s" % (n + 1, got, still), flush=True)
    verdict(good == a.rounds, "%d of %d rounds of questions, both playing, with loads and the mixer off and on: right, and nobody stood still" % (good, a.rounds))


def case_beat(players, mixer):
    """Whether the mixer gets BeatInfo at all: on the call it made while the players started, and on one it makes when they have."""
    for note in ("the call made as the players started", "a call made later"):
        if note == "a call made later":
            mixer.ask("again")
        time.sleep(15)
        for u in players:
            told = mixer_hears(u, mixer)
            age = told.get("beat_age")
            verdict(age is not None and age < 2, "%s, %s: %s BeatInfo messages, the last %s s ago; questions without an answer: %d" % (u.name, note, told.get("beat_count"), age, len(told.get("unanswered", []))))


def case_comeback(players, mixer):
    """#583: the players are restarted one after the other while the mixer stays on. After each, what the mixer has heard of both players' two layers since it
    called them last: by its questions, and by BeatInfo, with two songs of clearly different tempo."""
    def look(note):
        for u in players:
            for n in (0, 1):
                play(u, n)
                time.sleep(4)
                real, mix, beats = facts(u, mixer, "fresh")
                told = mixer_hears(u, mixer)
                say("comeback", note=note, unit=u.name, layer="AB"[n], role=u.role, number=u.js("get('/Client/Preferences/Player').string"), layers=real, by_questions=mix,
                    by_beatinfo=beats, unanswered=told.get("unanswered"), beat_age=told.get("beat_age"), beats=told.get("beat_count"))
                fresh = told.get("beat_age") is not None and told["beat_age"] < 2
                verdict(fresh and beats == [v[:2] for v in real], "%s: %s, Layer %s plays: layers A, B [plays, tempo] %s, BeatInfo says %s%s" % (note, u.name, "AB"[n], [v[:2] for v in real], beats, "" if fresh else " (no message for %s s)" % told.get("beat_age")))
                verdict(real == mix, "%s: %s, Layer %s: by its questions since the call %s" % (note, u.name, "AB"[n], mix))
                play(u, n, False)
                time.sleep(1)

    look("first start")
    for step in a.restarts.split(","):
        name, how = step.split(":")
        u = next(x for x in players if x.name == name)
        since = time.time()
        u.cut() if how == "cut" else u.leave()
        u.layout(a.layout)
        u.start()
        if not ready(u):
            return say("comeback", error=name + " did not start again")
        open_list(u)
        t = until(lambda: mixer_hears(u, mixer).get("called_at", 0), lambda v: v > since, 90, 1)
        time.sleep(5)
        print("INFO %s restarted (%s): %s by the mixer" % (name, how, "called again" if t and t > since else "NOT called again"), flush=True)
        look("%s restarted (%s)" % (name, how))


# --- two players and no mixer (--channels 0) ------------------------------------------------------------------------------------------------

LINKED = """(function () { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.connectedSourceModel(), out = []
    for (let i = 0; i < m.rowCount(); i++) { const v = []; for (let r = 256; r <= 272; r++) { const x = m.data(m.index(i, 0), r); v.push(x === undefined || x === null ? '' : String(x).slice(0, 80)) } out.push(v) }
    return out })()"""


def lines_between(u, v):
    """Engine Link: the lines u's Engine holds to v's (our own service's port does not count)."""
    out = [x.split() for x in sh("ip netns exec %s ss -tnH state established" % u.ns, check=False).stdout.splitlines()]
    return [(f[2].rsplit(":", 1)[1], f[3].rsplit(":", 1)[1]) for f in out if len(f) >= 4 and v.ip in f[3] and not f[2].endswith(":8080") and not f[3].endswith(":8080")]


def quietly(f):
    try:
        return f()
    except (RuntimeError, TypeError, ValueError, IndexError):
        return None


def lists(u):
    return (quietly(lambda: u.js("PlanckGUI.getHostModel().rowCount()")) or 0) >= 1


def numbers_and_roles(players):
    return {u.name: [u.js("get('/Client/Preferences/Player').string"), u.role or "-"] for u in players}


def restart_both(players, fresh=False):
    both(players, lambda u: u.leave())
    for u in players:
        if fresh:
            shutil.rmtree(W / ("keep-" + u.name), ignore_errors=True)
        u.layout(a.layout)
    for u in players:
        u.start()
    return both(players, ready)


def case_numbers(players, mixer):
    """Both players switched on in the same moment, three times: two new ones, then both again with what they wrote down, then two new ones."""
    def look(note):
        t0 = time.time()
        both_list = until(lambda: all(lists(u) for u in players), bool, 90, 1)
        t = round(time.time() - t0, 1)
        time.sleep(25)
        say("numbers", note=note, both_list_the_other=bool(both_list), after_s=t, number_and_role=numbers_and_roles(players))
    look("two new players, on in the same moment")
    restart_both(players)
    look("both off and on in the same moment")
    restart_both(players, fresh=True)
    look("two new players again")


def net_id(u):
    return u.js("get('/Network/NetworkId').string").strip("{}")


def has_drive_of(u, peer):
    """Whether u's source list has the other unit's drive."""
    return any(r[1].startswith("net://%s/" % peer) for r in quietly(lambda: u.js(LINKED)) or [])


def load_from(u, peer, title, deck):
    """A song of the other unit's drive, chosen in its list and loaded."""
    u.js("(function () { const s = Planck.librarianController.browserSourceControllerPtr(), m = s.connectedSourceModel(); for (let i = 0; i < m.rowCount(); i++)"
         " if (String(m.data(m.index(i, 0), 257)).indexOf('net://%s/') === 0) { s.select(m.index(i, 0)); tr('/GUI/ShowBrowseView').state = true; return 1 } return 0 })()" % peer)
    listed = "[Planck.librarianController.currentCollectionController.collectionModel.rowCount(), Planck.librarianController.devicesController.getCurrentDevicePath()]"
    until(lambda: quietly(lambda: u.js(listed)), lambda v: v and v[0] >= 8 and peer in v[1], 30)
    press = "tr('/Client/Librarian/LoadToDeck%d').state = " % deck
    u.js("(function () { const c = Planck.librarianController.currentCollectionController, m = c.collectionModel; for (let i = 0; i < m.rowCount(); i++)"
         " if (String(m.data(m.index(i, 0), 257)) === %s) tr('/Client/Librarian/' + c.who() + '/CurrentIndex').unnormalized = i;"
         " %sfalse; later(150, %s); later(350, %s); return 1 })()" % (json.dumps(title), press, json.dumps(press + "true"), json.dumps(press + "false")))
    ok = lambda v: bool(v and v[0] and ("net://%s/" % peer) in v[1])
    return ok(until(lambda: quietly(lambda: u.js("[deck(%d).loaded, get('/Engine/Deck%d/Track/TrackNetworkPath').string]" % (deck, deck))), ok, 30))


def on_deck(u, d):
    """[a song is on it, it plays, its tempo] of one deck as this unit's screen has it."""
    return quietly(lambda: u.js("[tr('/Engine/Deck%d/Track/SongLoaded').state, tr('/Engine/Deck%d/PlayState').state, Math.round(tr('/Engine/Deck%d/Track/CurrentBPM').unnormalized * 10) / 10]" % (d, d, d)))


def case_link(players, mixer):
    """No mixer, roles 13 and 24. B plays and leads; A is restarted, by a proper end and with its mains pulled: how long until each unit lists the other's drive,
    A has loaded from B's and SYNC on A follows B. (The silent copies of Show Linked Player do not run in this bench: tools/shadow-twin is the one for them.)"""
    A, B = players
    b_is = "[get('/Client/Preferences/Player').string, root.scFourDeckRole, tr('/Engine/Deck2/PlayState').state, tr('/Engine/Deck2/DeckIsMaster').state]"
    press = lambda u, path: u.js("(function () { const p = %s; tr(p).state = false; later(200, %s); later(400, %s); return 1 })()"
                                 % (json.dumps(path), json.dumps("tr('%s').state = true" % path), json.dumps("tr('%s').state = false" % path)))

    def b_plays():
        B.js("load('/media/STICK/Music/flac-big.flac', 2)")  # four minutes long
        until(lambda: B.js("deck(2)"), lambda v: v["loaded"] and v["analyzed"], 60, 0.5)
        B.js("(function () { const t = tr('/Engine/Deck2/Speed'); t.softValue = t.value = 0.9; tr('/Engine/Deck2/Play').state = true; return 1 })()")  # its own tempo
        until(lambda: on_deck(B, 2), lambda v: v and v[1], 20)
        time.sleep(1)
        if not B.js("tr('/Engine/Deck2/DeckIsMaster').state"):
            press(B, "/Engine/Deck2/RequestMaster")
            time.sleep(1.5)

    def everything(note, t0):
        got, seen = {}, {}
        t = lambda: round(time.time() - t0, 1)
        first = lambda name, yes: got.setdefault(name, t()) if yes else None
        up = loading = False
        while time.time() - t0 < 170:
            first("first_line", bool(lines_between(A, B)))
            if not up and quietly(lambda: A.js("1")):
                first("a_screen", True)
                up = True
                time.sleep(2)
                A.js("dismiss()")
                A.js(WATCH)
            if up:
                a_id, b_id = quietly(lambda: net_id(A)), quietly(lambda: net_id(B))
                first("a_lists_b", bool(b_id) and has_drive_of(A, b_id))
                first("b_lists_a", bool(a_id) and has_drive_of(B, a_id))
                mine, a1 = on_deck(B, 2), on_deck(A, 1)
                if "a_lists_b" in got and not loading:
                    loading = True
                    if load_from(A, b_id, "Mp3 One", 1):
                        first("a_loaded_from_b", True)
                        until(lambda: quietly(lambda: A.js("deck(1)")), lambda v: v and v["analyzed"], 30, 0.5)
                        continue
                if "a_loaded_from_b" in got and a1 and not a1[1] and "a_plays" not in got:
                    A.js("(tr('/Engine/Deck1/Play').state = true, 1)")
                first("a_plays", bool("a_loaded_from_b" in got and a1 and a1[1]))
                if "a_plays" in got and "sync" not in got:
                    if "sync_pressed" not in seen:
                        seen["sync_pressed"], seen["before"] = time.time(), [a1, mine]
                        press(A, "/Engine/Deck1/Sync")
                    else:
                        a1, mine = on_deck(A, 1), on_deck(B, 2)
                        first("sync", bool(a1 and mine and a1[1] and mine[1] and abs(a1[2] - mine[2]) < 0.15))
                if "sync" in got and "b_lists_a" in got:
                    break
            time.sleep(0.3)
        state = B.js(b_is)
        say("link", note=note, seconds_after_A_started=got, tempo_of_a_and_b_before_sync=seen.get("before"), after=[on_deck(A, 1), on_deck(B, 2)], b_number_role_plays_leads=state)
        need = ("a_lists_b", "b_lists_a", "a_loaded_from_b", "a_plays", "sync")
        before = seen.get("before")
        told_apart = bool(before and before[0] and before[1] and abs(before[0][2] - before[1][2]) > 1)
        verdict(all(k in got for k in need) and told_apart and state == baseline, "%s: missing %s; tempos of A and B before SYNC %s; B's number, role, plays, leads %s (before %s); seconds after A's Engine started: %s"
                % (note, [k for k in need if k not in got] or "nothing", before and [before[0][2], before[1][2]], state, baseline, got))
        A.js("(tr('/Engine/Deck1/Play').state = false, 1)")

    until(lambda: has_drive_of(A, net_id(B)) and has_drive_of(B, net_id(A)), bool, 90, 1)
    time.sleep(5)
    b_plays()
    time.sleep(8)
    baseline = B.js(b_is)
    print("INFO before any restart: B's number, role, plays, leads %s" % baseline, flush=True)
    for how in ("end", "cut"):
        b_plays()
        A.cut() if how == "cut" else A.leave()
        A.layout(a.layout)
        t0 = time.time()
        A.start()
        everything("A restarted (%s)" % how, t0)
        log = (A.dir / "engine.log").read_text(errors="replace")
        print("INFO %s: %s" % (how, "; ".join(re.findall("EngineX connect: (this player announced.*)", log)) or "no announcement held back"), flush=True)


CASES = {"link": case_link, "numbers": case_numbers, "beat": case_beat, "comeback": case_comeback, "rounds": case_rounds, "other": case_other, "volumes": case_volumes, "layers": case_layers, "real": case_real, "again": case_again, "toggle": case_toggle, "quick": case_quick, "colours": case_colours, "check": case_check, "lost": case_lost, "rule": case_rule, "cycle": case_cycle, "restart": case_restart, "look": case_look, "preview": case_preview, "page": case_page, "assign": case_assign, "faders": case_faders, "playing": case_playing}


def main():
    if a.js:
        name, code = a.js.split(":", 1)
        print(json.dumps(Unit(name, 1, True).js(code), ensure_ascii=False, indent=1))
        return 0
    players = [Unit("p%d" % (n + 1), n + 1, a.stock) for n in range(a.players)]
    mixer = (RealMixer("mx", 9, True, host="DN-X1850Prime") if a.mixer == "real" else Unit("mx", 9, True, "-simulateMixer %d" % a.channels, "DN-X1850Prime")) if a.channels else None
    units = players + ([mixer] if mixer else [])
    (W / "stop").unlink(missing_ok=True)
    (W / "connect.jsonl").unlink(missing_ok=True)
    (W / "standin.jsonl").unlink(missing_ok=True)
    try:
        sh("ip netns add %s && ip -n %s link add name sw0 type bridge && ip -n %s link set sw0 %s" % (SWITCH, SWITCH, SWITCH, "down" if mixer and a.first == "players" else "up"))
        for u in units:
            shutil.rmtree(u.dir, ignore_errors=True)
            shutil.rmtree(W / ("keep-" + u.name), ignore_errors=True)
            u.cable()
        groups = {"together": [units], "mixer": [[mixer], players], "players": [players, [mixer]]}[a.first] if mixer else [units]
        up = {}
        for g in groups:
            sh("ip -n %s link set sw0 %s" % (SWITCH, "up" if not mixer or mixer in g or mixer.proc else "down"))
            for u in g:
                u.start()
            up.update(both(g, ready))
        say("up", up=up)
        if not all(up.values()):
            return 1
        both(players, open_list)
        for c in a.cases or ["look", "preview", "page", "assign", "faders", "playing", "cycle", "restart"]:
            try:
                CASES[c](players, mixer)
            except Exception as e:
                say(c, error=repr(e))
        while a.hold and not (W / "stop").exists():
            time.sleep(1)
        return 0
    finally:
        for u in units:
            if u.proc and u.proc.poll() is None:
                shutil.copy(u.dir / "engine.log", W / ("engine-%s.log" % u.name)) if (u.dir / "engine.log").is_file() else None
                u.stop(power_cut=True)
            sh("ip netns del %s" % u.ns, check=False)
        sh("ip netns del %s" % SWITCH, check=False)


if __name__ == "__main__":
    sys.exit(main())
