#!/usr/bin/env python3
"""Sandbox only, never ships. #583: a Denon X1800 / X1850 as it behaves on the cable, for connect-mixer-sandbox.py.

Written after a public recording of a real one that meets an SC6000 (github.com/chrisle/stagelinq-pcap, SC6000/sc6000_boot_2022-09-03_01.pcap), not after
Engine's own -simulateMixer, which behaves like a player. What the recording shows, and what this program does the same way:
  - Its id begins with zeros. In StageLinQ the lower id calls the other, so a mixer always calls and is never called.
  - It asks the player 13 things, one every 50 ms (ASKS). The player asks for /Mixer/NumberOfChannels at once; that answer comes only after the
    player's last answer, the assignments follow, then it writes the player number and the faders into the player.
What the recording does not show is a player that leaves a question open. --rule says what has to be answered before this mixer tells its channels:
  colours  the colours of the player's two layers (PlayerJogColorA and B). The one reading that fits all the owner of #583 saw: with the 4-deck layout never,
           whoever is on first, because those two are the only questions left open there and nowhere else; with the official layout at once, although Engine
           never answers the questions about its decks when they come while it still starts
  answers  all 13
  open     nothing: it answers anybody at once
As long as it is on it remembers a player by its place on the cable (its address), not by its id: Engine takes a new id at every start, and in #583 the channels
lasted over a restart of the players all the same, and were lost with the mixer's.
The player number is written about a second after the call, whatever the rule (in the recording 0.14 s after the count).
The recording is of a first start only, with the mixer on already: it connects in the instant of the player's first announcement, takes the BeatInfo
stream at once and asks 0.1 s later. What a real mixer does when a player goes and comes back it does not show. This one guesses: when it hears a new id
or port it calls anew, takes the stream and asks everything again. A player that is called before it is ready sends one short message on the stream
(stop) and no beats; this one, like the recorded mixer, never takes the stream a second time on the same call.

    x1850_standin.py --ip 169.254.58.19 --log <file> [--rule colours|answers|open]      in the network namespace of the mixer
Commands, one a line on stdin: connect (the Engine Connect button is held), release, fader <channel> <0..1>, again (it hangs up and calls anew), state. Log: one JSON object a line.
"""
import argparse
import json
import select
import socket
import struct
import sys
import threading
import time

p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
p.add_argument("--ip", required=True)
p.add_argument("--log", required=True)
p.add_argument("--name", default="DN-X1850Prime")
p.add_argument("--rule", choices=("colours", "answers", "open"), default="colours")
p.add_argument("--channels", type=int, default=4)
a = p.parse_args()

TOKEN = bytes.fromhex("00000000000000008000000595041400")
ASKS = ["/Engine/Deck1/Track/CurrentBPM", "/Engine/Deck2/Track/CurrentBPM", "/Client/Preferences/PlayerJogColorA", "/Client/Preferences/PlayerJogColorB",
        "/Engine/Deck1/DeckIsMaster", "/Engine/Deck2/DeckIsMaster", "/Engine/Deck1/PlayState", "/Engine/Deck2/PlayState", "/Client/Preferences/LayerB",
        "/Engine/Sync/Network/MasterStatus", "/Engine/Deck1/Track/LoopEnableState", "/Engine/Deck2/Track/LoopEnableState", "/Engine/Master/MasterTempo"]
NEEDS = {"colours": ASKS[2:4], "answers": ASKS, "open": []}[a.rule]
SET, ASK, TELL = 0x7D1, 0x7D2, 0
lock = threading.RLock()
units = {}  # ip -> Unit, in the order they came
known = {}  # address -> the answers a player has given since this mixer was switched on
numbers = {}  # address -> its player number
assignment = {n: ("", 1) for n in range(1, a.channels + 1)}  # channel -> (address of the player, its layer: 1 = A, 2 = B)
faders = {n: 0.0 for n in range(1, a.channels + 1)}
began = time.time()
logfile = open(a.log, "a", buffering=1)


def log(what, **k):
    logfile.write(json.dumps({"t": round(time.time() - began, 2), "at": round(time.time(), 2), "what": what, **k}) + "\n")


def uuid(token):
    h = token.hex()
    return "{%s-%s-%s-%s-%s}" % (h[:8], h[8:12], h[12:16], h[16:20], h[20:])


def text(s):
    b = s.encode("utf-16-be")
    return struct.pack(">I", len(b)) + b


def exact(s, n):
    b = b""
    while len(b) < n:
        x = s.recv(n - len(b))
        if not x:
            raise ConnectionError("closed")
        b += x
    return b


class Unit:
    """One player this mixer has called."""

    def __init__(self, ip, port, token, name):
        self.ip, self.port, self.token, self.name = ip, port, token, name
        self.called = time.time()
        self.answers, self.wanted, self.sm, self.alive, self.answered_at, self.introduced = known.setdefault(ip, {}), [], None, True, None, False
        self.beat = None  # the line of BeatInfo
        self.beats = []  # [moves, tempo] of every entry of the last BeatInfo message
        self.beat_count, self.beat_at = 0, None  # BeatInfo messages on this call, and when the last came
        self.fresh = {}  # what the player has answered on this call alone: after it was restarted, its old answers say nothing
        self.send_lock = threading.Lock()

    def run(self):
        try:
            d = socket.create_connection((self.ip, self.port), 4, source_address=(a.ip, 0))
            d.sendall(struct.pack(">I", 2) + TOKEN)
            ports = {}
            d.settimeout(5)
            while "StateMap" not in ports or "BeatInfo" not in ports:
                k = struct.unpack(">I", exact(d, 4))[0]
                if k == 2:
                    exact(d, 16)
                elif k == 1:
                    exact(d, 40)
                elif k == 0:
                    exact(d, 16)
                    n = struct.unpack(">I", exact(d, 4))[0]
                    name = exact(d, n).decode("utf-16-be")
                    ports[name] = struct.unpack(">H", exact(d, 2))[0]
                else:
                    raise ConnectionError("unknown message %d" % k)
            d.settimeout(None)
            log("called", unit=self.ip, services=sorted(ports))
            threading.Thread(target=self.references, args=(d,), daemon=True).start()
            sm = socket.create_connection((self.ip, ports["StateMap"]), 4, source_address=(a.ip, 0))
            sm.sendall(struct.pack(">I", 0) + TOKEN + text("StateMap") + struct.pack(">H", 50011))
            beat = socket.create_connection((self.ip, ports["BeatInfo"]), 4, source_address=(a.ip, 0))
            beat.sendall(struct.pack(">I", 0) + TOKEN + text("BeatInfo") + struct.pack(">H", 50012) + bytes.fromhex("0000000400000000"))
            sm.settimeout(None)  # an idle player says nothing for a long time
            beat.settimeout(None)
            self.beat = beat
            threading.Thread(target=self.listen, args=(beat,), daemon=True).start()
            self.sm = sm
            threading.Thread(target=self.ask_all, daemon=True).start()
            while True:
                self.message(exact(sm, struct.unpack(">I", exact(sm, 4))[0]))
        except (OSError, ConnectionError) as e:
            log("gone", unit=self.ip, why=repr(e)[:120])
        finally:
            with lock:
                self.alive = False
                if units.get(self.ip) is self:
                    del units[self.ip]

    def references(self, d):
        try:
            while self.alive:
                d.sendall(struct.pack(">I", 1) + TOKEN + bytes(16) + struct.pack(">q", int((time.time() - began) * 1e9)))
                end = time.time() + 1
                while time.time() < end:
                    if select.select([d], [], [], max(0, end - time.time()))[0] and not d.recv(4096):
                        raise ConnectionError("closed")
        except (OSError, ConnectionError):
            self.close()

    def listen(self, s):
        """BeatInfo, about 30 times a second: tempo and place in the beat, one entry for each layer. The first two are what the mixer takes for Layers A and B."""
        places, seen = [], set()
        try:
            while True:
                b = exact(s, struct.unpack(">I", exact(s, 4))[0])
                if len(b) < 16:  # not a message of beats: a player that was asked while it started sends one first
                    log("beatinfo short", unit=self.ip, hex=b.hex(), after=round(time.time() - self.called, 2))
                    continue
                kind, _at, n = struct.unpack(">IqI", b[:16])
                if (kind, n) not in seen:
                    seen.add((kind, n))
                    log("beatinfo", unit=self.ip, kind=kind, decks=n, after=round(time.time() - self.called, 2))
                if kind != 2:
                    continue
                now = [struct.unpack(">ddd", b[16 + 24 * i:40 + 24 * i]) for i in range(n)]
                places = (places + [[x[0] for x in now]])[-6:]  # 0.2 s
                self.beats = [[len({p[i] for p in places if len(p) > i}) > 1, round(x[2], 1)] for i, x in enumerate(now)]
                self.beat_count, self.beat_at = self.beat_count + 1, time.time()
        except (OSError, ConnectionError, struct.error) as e:
            log("beatinfo ended", unit=self.ip, why=repr(e)[:80], after=round(time.time() - self.called, 2))

    def close(self):
        self.alive = False
        for line in (self.sm, self.beat):  # both: as long as the old one stands, a player sends BeatInfo there and not on the new one
            try:
                line and line.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    def send(self, kind, path, value=None):
        b = b"smaa" + struct.pack(">I", kind) + text(path) + (struct.pack(">I", 100) if value is None else text(json.dumps(value, separators=(",", ":"))))
        with self.send_lock:
            self.sm.sendall(struct.pack(">I", len(b)) + b)

    def ask_all(self):
        try:
            time.sleep(0.09)
            log("asking", unit=self.ip)
            for x in ASKS:
                self.send(ASK, x)
                time.sleep(0.05)
            log("asked all", unit=self.ip)
            time.sleep(0.2)
            with lock:
                self.check()
                numbers.setdefault(self.ip, next(n for n in range(1, 9) if n not in numbers.values()))
                self.send(SET, "/Client/Preferences/Player", {"string": str(numbers[self.ip]), "type": 4})
                log("numbered", unit=self.ip, number=numbers[self.ip])
        except OSError:
            pass

    def message(self, b):
        kind, n = struct.unpack(">II", b[4:12])
        path, rest = b[12:12 + n].decode("utf-16-be"), b[12 + n:]
        with lock:
            if kind == ASK:
                log("asked", unit=self.ip, path=path)
                self.wanted.append(path)
                if a.rule == "open" or self.introduced:
                    self.tell(path)
            elif kind == TELL:
                value = json.loads(rest[4:].decode("utf-16-be"))
                if path not in self.answers:
                    log("answer", unit=self.ip, path=path, value=value)
                self.answers[path] = value
                self.fresh[path] = value
                self.check()
            elif kind == SET and rest[:4] != b"\xff\xff\xff\xff":
                value = json.loads(rest[4:].decode("utf-16-be"))
                if path.startswith("/Mixer/ChannelAssignment"):
                    log("assigned", unit=self.ip, path=path, value=value)
                    who, _, layer = value.get("string", "").partition(",")
                    assignment[int(path[-1])] = (next((u.ip for u in units.values() if uuid(u.token) == who), ""), int(layer or 1))
                    everybody(path)

    def check(self):
        if self.answered_at is None and all(x in self.answers for x in NEEDS):
            self.answered_at = time.time()
            log("complete", unit=self.ip)
            threading.Timer(max(0.04, self.called + 0.9 - time.time()), self.introduce).start()  # not before its own questions are out

    def tell(self, path):
        if path == "/Mixer/NumberOfChannels":
            self.send(TELL, path, {"type": 10, "value": a.channels})
        elif path.startswith("/Mixer/ChannelAssignment") and int(path[-1]) in assignment:
            self.send(TELL, path, {"string": owner(int(path[-1])), "type": 8})
        elif path.startswith("/Mixer/CH"):
            self.send(TELL, path, {"type": 0, "value": faders[int(path[9])]})
        else:
            return
        log("told", unit=self.ip, path=path)

    def introduce(self):
        """All questions are answered: now the player hears of the channels and the faders."""
        with lock:
            self.introduced = True
            try:
                if not any(ip == self.ip for ip, _ in assignment.values()):  # Auto: the layers A meet in the middle
                    for first, second in ((2, 1), (3, 4)):
                        if first in assignment and not assignment[first][0] and not assignment.get(second, ("",))[0]:
                            assignment[first], assignment[second] = (self.ip, 1), (self.ip, 2)
                            break
                for x in list(dict.fromkeys(self.wanted)):
                    self.tell(x)
                for n, (ip, _) in assignment.items():  # the others hear its new id
                    if ip == self.ip:
                        everybody("/Mixer/ChannelAssignment%d" % n, self)
                self.volumes()
            except OSError:
                pass

    def volumes(self):
        for ch, (ip, layer) in assignment.items():
            if ip == self.ip:
                self.send(SET, "/Engine/Deck%d/ExternalMixerVolume" % layer, {"type": 0, "value": faders[ch]})


def owner(channel):
    """Who has a channel, as the mixer says it: "<id>,<layer>"."""
    ip, layer = assignment[channel]
    return (uuid(units[ip].token) if ip in units else "") + ",%d" % layer


def everybody(path, but=None):
    for u in list(units.values()):
        if u is not but and path in u.wanted and u.introduced:
            try:
                u.tell(path)
            except OSError:
                pass


def announce(sock):
    b = b"airD" + TOKEN + text(a.name) + text("DISCOVERER_HOWDY_") + text("JM08") + text("1.00") + struct.pack(">H", 50010)
    while True:
        try:
            sock.sendto(b, ("169.254.255.255", 51337))
        except OSError as e:
            log("announce", error=repr(e)[:80])
        time.sleep(1)


def hear(sock):
    while True:
        b, (ip, _) = sock.recvfrom(4096)
        if b[:4] != b"airD" or ip == a.ip:
            continue
        i, f = 20, []
        for _ in range(4):
            n = struct.unpack(">I", b[i:i + 4])[0]
            f.append(b[i + 4:i + 4 + n].decode("utf-16-be"))
            i += 4 + n
        name, action, software, _version = f
        port = struct.unpack(">H", b[i:i + 2])[0]
        if software in ("OfflineAnalyzer", "JM08") or not port:
            continue
        with lock:
            u = units.get(ip)
            if action == "DISCOVERER_EXIT_":
                if u:
                    u.close()
            elif u is None or (u.port, u.token) != (port, b[4:20]):
                if u:
                    u.close()
                log("heard", unit=ip, name=name, software=software)
                units[ip] = u = Unit(ip, port, b[4:20], name)
                threading.Thread(target=u.run, daemon=True).start()


def state():
    return {"assignment": {n: owner(n) for n in assignment}, "units": {ip: {"number": numbers.get(ip), "id": uuid(u.token), "open": [x for x in ASKS if x not in u.answers],
                                                     "answers": u.answers, "beats": u.beats, "fresh": u.fresh, "unanswered": [x for x in ASKS if x not in u.fresh],
                                                     "called_at": u.called, "beat_count": u.beat_count, "beat_age": None if u.beat_at is None else round(time.time() - u.beat_at, 2), "colours": [u.answers.get(x, {}).get("color") for x in ASKS[2:4]], "asked_channels": u.wanted.count("/Mixer/NumberOfChannels")} for ip, u in units.items()}}


def main():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
    s.bind(("", 51337))
    threading.Thread(target=announce, args=(s,), daemon=True).start()
    threading.Thread(target=hear, args=(s,), daemon=True).start()
    log("on", rule=a.rule)
    for line in sys.stdin:
        w = line.split()
        with lock:
            if w[:1] in (["connect"], ["release"]):  # it opens and closes the players' assignment page
                for u in list(units.values()):
                    try:
                        u.send(SET, "/Client/EngineConnect/StartConnectTo", {"string": uuid(TOKEN) if w[0] == "connect" else "", "type": 8})
                    except (OSError, AttributeError):
                        pass
                print(json.dumps(sorted(units)), flush=True)
            elif w[:1] == ["fader"]:
                faders[int(w[1])] = float(w[2])
                everybody("/Mixer/CH%sfaderPosition" % w[1])
                for u in list(units.values()):
                    if u.introduced:
                        u.volumes()
                print("{}", flush=True)
            elif w[:1] == ["again"]:  # hangs up; it calls again with the next greeting and asks everything anew
                for u in list(units.values()):
                    u.close()
                known.clear()
                print("{}", flush=True)
            elif w[:1] == ["state"]:
                print(json.dumps(state()), flush=True)


if __name__ == "__main__":
    main()
