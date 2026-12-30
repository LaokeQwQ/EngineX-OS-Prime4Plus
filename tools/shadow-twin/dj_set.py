#!/usr/bin/env python3
"""A DJ set on two linked SC5000 (4 Decks, both layers): a program that plays like a DJ, and watches both players all the time.

A has a stick with an Engine library, B a rekordbox stick; both have a few files of their own. The program picks, from a
seed, what a DJ does next: it loads from its own or from the other player's stick, mixes in, gives MASTER over, works
pitch fader, jog wheel, cues, loops, jumps, slip, reverse and scratches, switches layers, and now and then a stick is
changed, the cable is out for ten seconds or a player starts again.

Checked without a break, one line (LEAD) for each deviation:
  position   each deck's line on its own player against the lane on the other one (check_follow.py), at rest and after each action
  beats      the distance of the beats of two synced decks, over minutes
  words      title, BPM, loop, cues, MASTER on both players
  loads      how long a load takes on both, and that nothing is analysed twice
  costs      processor time of Engine, stream-sync and the analyzer, the link's bytes, bytes written, longest screen stall

  SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/twin.py build --local
  SHADOW_TWIN_WORK=<same> enginex-run sandbox -- python3 tools/shadow-twin/dj_set.py --minutes 20 --seed 1
"""
from __future__ import annotations

import argparse
import collections
import contextlib
import json
import os
import random
import re
import shutil
import signal
import sqlite3
import struct
import subprocess
import sys
import threading
import time
import traceback
import unicodedata
import zlib
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from pathlib import Path

os.environ.setdefault("SHADOW_TWIN_NO_DRAW", "1")
os.environ["SHADOW_TWIN_ENV"] = (os.environ.get("SHADOW_TWIN_ENV", "") + " ENGINEX_BOOTVID=0").strip()
sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_follow as cf  # noqa: E402
import check_link_drop as cld  # noqa: E402
import check_link_ondemand as clo  # noqa: E402
import rb_stick  # noqa: E402
import twin  # noqa: E402

SIDES = ("A", "B")
OWN = {"A": (1, 3), "B": (2, 4)}
SIDE_OF = {1: "A", 3: "A", 2: "B", 4: "B"}
OTHER = {"A": "B", "B": "A"}
VOL = {"A": "STICKA", "B": "RBSTICKB"}
T0 = time.time()
LOG = None
STOCK = "--stock" in sys.argv  # the official screens: no pack, no service, every feature of the hook off
RAW_OFF = time.clock_gettime_ns(time.CLOCK_MONOTONIC_RAW) - time.time_ns()


def at(n: int) -> int:
    """A deck's number in its own Engine: in 4 Decks the two players have 1 and 3, 2 and 4; officially each has 1 and 2."""
    return n if not STOCK else 1 if n <= 2 else 2


def raw_of(ms: float) -> int:
    """A wall-clock time (ms) on the clock of the waveform lines."""
    return int(ms * 1e6) + time.clock_gettime_ns(time.CLOCK_MONOTONIC_RAW) - time.time_ns()


def say(kind: str, /, **kw) -> None:
    line = f"{time.time() - T0:8.1f} {kind} {json.dumps(kw, ensure_ascii=False)}"
    print(line, flush=True)
    if LOG:
        LOG.write(line + "\n")
        LOG.flush()


# ---------------------------------------------------------------------------------------------------------------- music

class Track:
    def __init__(self, name, codec, bpm, seconds, title, beat0=250.0, grid=True):
        self.name, self.codec, self.bpm, self.seconds, self.title, self.beat0, self.grid = name, codec, bpm, seconds, title, beat0, grid

    @property
    def file(self):
        return f"{self.name}.{rb_stick.CODECS[self.codec][0]}"


STICK_A = [
    Track("ana-128", "mp3", 128.0, 240, "Ana - Warm Up"),
    Track("bea-126", "wav", 126.0, 150, "Bea - Long Way Home"),
    Track("cat-174", "flac", 174.0, 200, "Cat - Break Point (VIP Mix)"),
    Track("dan-60", "m4a", 60.0, 180, "Dan - Slow Hands"),
    Track("eve-130", "wav", 130.0, 30, "Eve - Thirty Seconds"),
    Track("fay-noise", "mp3", 0, 150, "Fay - No Beat At All", grid=False),
    Track("gil-124", "mp3", 124.0, int(os.environ.get("DJ_LONG", "7200")), "Gil - Two Hour Mix"),
    Track("hal-127", "mp3", 127.0, 260, "Hal - Späti Übergang"),
]
STICK_B = [
    Track("ida-125", "mp3", 125.0, 230, "Ida - Night Train"),
    Track("jon-128", "wav", 128.0, 180, "Jon - Hold The Line"),
    Track("kim-200", "mp3", 200.0, 170, "Kim - Two Hundred"),
    Track("leo-122", "m4a", 122.0, 210, "Leo - Sunday"),
    Track("mia-132", "aiff", 132.0, 200, "Mia - Peak Time"),
    Track("ned-129", "flac", 129.0, 220, "Ned - Last Call"),
]
LOCAL = {"A": [Track("ola-128", "wav", 128.0, 120, "Ola - Inside A"), Track("pia-133", "mp3", 133.0, 190, "Pia - Inside A Too")],
         "B": [Track("quin-126", "mp3", 126.0, 200, "Quin - Inside B"), Track("rob-131", "wav", 131.0, 140, "Rob - Inside B Too")]}
# Streamed rows on A's stick: numbers of the stand-in for TIDAL (tidal-stems-mock.py), which has one song for all of them.
STREAMED = [Track("stream-1", "flac", 125.0, 150, "Mock Artist - Plain Track"), Track("stream-2", "flac", 125.0, 150, "Other Artist - Second Plain Track")]
STREAM_URI = {"stream-1": "streaming://TIDAL/Track/77640617", "stream-2": "streaming://TIDAL/Track/77640620"}
STREAM = "--stream" in sys.argv
ALL = {t.file: t for t in [*STICK_A, *STICK_B, *LOCAL["A"], *LOCAL["B"]]}


def make_audio(folder: Path, t: Track) -> None:
    out = folder / t.file
    if out.is_file():
        return
    ext, args = rb_stick.CODECS[t.codec]
    seconds = t.seconds
    if not t.grid:
        import numpy as np
        rng = np.random.default_rng(7)
        n = int(seconds * rb_stick.RATE)
        x = np.convolve(rng.standard_normal(n), np.ones(40) / 40, "same")
        pcm = (x / abs(x).max() * 0.7 * (0.6 + 0.4 * np.sin(2 * np.pi * np.arange(n) / rb_stick.RATE / 17.3))).astype(np.float32)
    else:
        beats = round(120 * t.bpm / 60) if seconds > 1000 else None  # a long mix is one piece over and over: whole beats
        piece = beats * 60 / t.bpm if beats else seconds
        pcm = rb_stick.synth(piece, t.bpm, t.beat0, seed=len(t.name) + int(t.bpm))
    import numpy as np
    raw = (np.repeat(pcm[:, None], 2, axis=1) * 32767).astype("<i2").tobytes()
    artist, _, song = t.title.partition(" - ")
    tmp = folder / f".tmp-{t.file}"
    base = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y"]
    fmt = ["-f", "s16le", "-ar", str(rb_stick.RATE), "-ac", "2"]
    meta = ["-metadata", f"title={song}", "-metadata", f"artist={artist}"]
    if seconds > 1000:
        piece_raw = folder / f".piece-{t.name}.raw"
        piece_raw.write_bytes(raw)
        subprocess.run([*base, *fmt, "-stream_loop", "-1", "-i", str(piece_raw), "-t", str(seconds), *meta, "-c:a", "libmp3lame", "-b:a", "128k", "-compression_level", "9", str(tmp)], check=True)
        piece_raw.unlink()
    else:
        subprocess.run([*base, *fmt, "-i", "-", *meta, *args, str(tmp)], input=raw, check=True)
    tmp.rename(out)


def make_music() -> None:
    folder = twin.WORK / "dj-music"
    folder.mkdir(exist_ok=True)
    with ThreadPoolExecutor(3) as pool:  # numpy and ffmpeg work outside the interpreter's lock
        list(pool.map(lambda t: make_audio(folder, t), [t for t in ALL.values() if t.file not in {b.file for b in STICK_B}]))
    if STREAM:
        make_audio(folder, STREAMED[0])
    (twin.WORK / "pristine").mkdir(exist_ok=True)
    img = twin.WORK / "pristine/STICKA.img"
    if not img.is_file():
        fill_image(img, "STICKA", 512, lambda root: [shutil.copyfile(folder / t.file, root / t.file) for t in STICK_A])
    img = twin.WORK / "pristine/RBSTICKB.img"
    if not img.is_file():
        content = twin.WORK / "rb-content"
        shutil.rmtree(content, ignore_errors=True)
        specs = [rb_stick.Spec(t.name, t.codec, t.bpm, t.seconds, t.beat0, title=t.title.partition(" - ")[2]) for t in STICK_B]
        rb_stick.write_stick(content, specs)
        fill_image(img, "RBSTICKB", 400, lambda root: shutil.copytree(content, root, dirs_exist_ok=True, copy_function=shutil.copyfile))
        shutil.rmtree(content)


def fill_image(img: Path, label: str, mb: int, fill) -> None:
    tmp = img.with_suffix(".new")
    tmp.unlink(missing_ok=True)
    subprocess.run(["truncate", "-s", f"{mb}M", str(tmp)], check=True)
    subprocess.run(["mkfs.vfat", "-F", "32", "-n", label[:11], str(tmp)], check=True, stdout=subprocess.DEVNULL)
    mnt = twin.WORK / f"fill-{label}"
    mnt.mkdir(exist_ok=True)
    subprocess.run(["mount", "-o", "loop", str(tmp), str(mnt)], check=True)
    try:
        fill(mnt)
    finally:
        subprocess.run(["umount", str(mnt)], check=True)
    tmp.rename(img)


def streamed_rows() -> None:
    """A playlist-less Engine library row for each streamed track, as Engine keeps them, on the image with A's library."""
    img, mnt = twin.WORK / "pristine/STICKA-library.img", twin.WORK / "fill-STICKA"
    mnt.mkdir(exist_ok=True)
    subprocess.run(["mount", "-o", "loop", str(img), str(mnt)], check=True)
    try:
        with closing(sqlite3.connect(mnt / "Engine Library/Database2/m.db")) as db, db:
            uuid = db.execute("SELECT uuid FROM Information").fetchone()[0]
            last = db.execute("SELECT max(id) FROM Track").fetchone()[0]
            for n, t in enumerate(STREAMED, 1):
                artist, _, title = t.title.partition(" - ")
                uri = STREAM_URI[t.name]
                if db.execute("SELECT 1 FROM Track WHERE path = ?", (uri,)).fetchone():
                    continue
                row = {"id": last + n, "playOrder": n, "length": t.seconds, "year": 0, "path": uri, "filename": title + ".temp", "title": title, "artist": artist, "key": -1,
                       "rating": 0, "isPlayed": 0, "isAnalyzed": 0, "isAvailable": 1, "isMetadataOfPackedTrackChanged": 0, "isPerfomanceDataOfPackedTrackChanged": 0,
                       "isMetadataImported": 1, "pdbImportKey": 0, "streamingSource": "Tidal", "uri": uri, "isBeatGridLocked": 0, "streamingFlags": 1, "explicitLyrics": 0,
                       "originDatabaseUuid": uuid, "originTrackId": last + n}
                db.execute(f"INSERT INTO Track({','.join(row)}) VALUES({','.join('?' * len(row))})", list(row.values()))
    finally:
        subprocess.run(["umount", str(mnt)], check=True)


PORT = 9100
_chroot_cmd = twin.ns_chroot_cmd


def _with_stand_in(side: str, inner: str) -> list[str]:
    if inner.startswith("exec /tmp/stream-sync "):
        inner += f" --tidal-api-url http://127.0.0.1:{PORT} --tidal-auth-url http://127.0.0.1:{PORT} --relay-url ''"
    return _chroot_cmd(side, inner)


if STREAM:
    twin.ns_chroot_cmd = _with_stand_in


def go_online(s: str) -> None:
    """A stand-in for TIDAL and for the network's manager in the player's own network, and an invented login."""
    sdir, tools = twin.WORK / s, twin.REPO / "tools/az01-packer"
    ns = ["ip", "netns", "exec", twin.SIDE_CFG[s]["netns"]]
    subprocess.Popen([*ns, sys.executable, "-I", str(tools / "tidal-stems-mock.py"), str(PORT), str(twin.WORK / "dj-music" / STREAMED[0].file), str(sdir / "logs/tidal.log"),
                      str(STREAMED[0].seconds)], stdout=subprocess.DEVNULL, stderr=open(sdir / "logs/mock.err", "w"))
    subprocess.Popen([sys.executable, "-I", str(tools / "fake-connman.py"), str(sdir / "run/dbus/system_bus_socket"), str(sdir / "logs/connman.log")],
                     stdout=subprocess.DEVNULL, stderr=open(sdir / "logs/connman.err", "w"))
    (sdir / "hosts").write_text("127.0.0.1 localhost\n127.0.0.1 ipv4.connman.inmusicbrands.com ipv6.connman.inmusicbrands.com\n")
    in_ns(s, "mount", "--bind", str(sdir / "hosts"), str(sdir / "root/etc/hosts"), check=False)
    login = {"provider": "TIDAL", "providerType": "TIDAL", "accessToken": "sandbox-access", "refreshToken": "sandbox-refresh"}
    (sdir / "data/StreamingAccounts.json").write_text(json.dumps({"TIDAL": json.dumps(login)}))
    conf = sdir / "data/enginex/ui/settings.conf"
    conf.write_text(conf.read_text() + "sources=tidal\nscope=tidal\n")


def in_ns(side: str, *cmd: str, check=True):
    return subprocess.run(["nsenter", "-t", str(twin.init_pid_of(side)), "-m", "--", *cmd], check=check, capture_output=True, text=True)


def plug(side: str) -> None:
    vol = VOL[side]
    point = twin.WORK / side / "root/media" / vol
    in_ns(side, "mkdir", "-p", str(point))
    if side == "A" and os.environ.get("GAP_STICK_MS"):
        in_ns(side, "mount", "-o", "utf8=1,shortname=mixed", slow_stick(twin.WORK / f"{vol}.img"), str(point))
    else:
        in_ns(side, "mount", "-o", "loop,utf8=1,shortname=mixed", str(twin.WORK / f"{vol}.img"), str(point))
    if vol.startswith("RB"):
        tmp = twin.WORK / side / "tmp"
        if not (tmp / "rb-bridge").is_symlink():
            shutil.copy2(twin.WORK / "bin/enginex-suite", tmp / "rb-bridge-bin")
            (tmp / "rb-bridge").symlink_to("rb-bridge-bin")
        r = subprocess.run(twin.ns_chroot_cmd(side, f"ENGINEX_HOOK_REMAINING_MS=17000 /tmp/rb-bridge --mount-path /media/{vol} 2>&1"), capture_output=True, text=True)
        if r.returncode:
            raise RuntimeError(f"rb-bridge: {r.stdout[-500:]}")


def unplug(side: str) -> bool:
    gone = not in_ns(side, "umount", "-l", str(twin.WORK / side / "root/media" / VOL[side]), check=False).returncode
    if side == "A" and SLOW_STICK:
        drop_slow_stick()
    return gone


SLOW_STICK: dict = {}


def slow_stick(img: Path) -> str:
    """The stick's image behind a device that can be made slow (dm-delay), for GAP_STICK_MS."""
    name = f"gapstick-{os.getpid()}"
    loop = subprocess.run(["losetup", "-f", "--show", str(img)], check=True, capture_output=True, text=True).stdout.strip()
    sectors = subprocess.run(["blockdev", "--getsz", loop], check=True, capture_output=True, text=True).stdout.strip()
    subprocess.run(["dmsetup", "create", name, "--table", f"0 {sectors} delay {loop} 0 0"], check=True)
    SLOW_STICK.update(name=name, loop=loop, sectors=sectors)
    return f"/dev/mapper/{name}"


def stick_delay(ms: int) -> None:
    """Every request to the stick waits that long from now on."""
    s = SLOW_STICK
    subprocess.run(["dmsetup", "suspend", s["name"]], check=True)
    subprocess.run(["dmsetup", "load", s["name"], "--table", f"0 {s['sectors']} delay {s['loop']} 0 {ms}"], check=True)
    subprocess.run(["dmsetup", "resume", s["name"]], check=True)


def drop_slow_stick() -> None:
    subprocess.run(["dmsetup", "remove", "--retry", "--deferred", SLOW_STICK["name"]], check=False)
    subprocess.run(["losetup", "-d", SLOW_STICK["loop"]], check=False)
    SLOW_STICK.clear()


# ----------------------------------------------------------------------------------------------------- inside the Engine

WATCH = r"""(function(){
var W=root.rtBench; if(W&&W.t)W.t.destroy(); W=root.rtBench={id:Date.now(),seq:0,log:[],last:{},gap:0,at:0,n:0};
var T={}; var OWNS=%OWNS%, STOCK=%STOCK%, REAL=%REAL%;
W.P=function(p){var t=T[p]; if(t)return t; var q=Planck.getProperty(p); t=q?q.translator:null; if(t)T[p]=t; return t};
W.put=function(name,text){var x=new XMLHttpRequest();x.open("POST","http://127.0.0.1:%NOTES%/"+name);x.send(text+"~")};
// One timer, compiled once: Engine's QML keeps what createQmlObject compiles for as long as the program runs, and a press a second for a day would be
// measured as Engine's own growth (1,700 of them after five hours).
var TIMER=Qt.createQmlObject('import QtQml;Component{Timer{running:true;property var cb;onTriggered:cb()}}',root,'rtTimer');
W.every=function(ms,again,f){var k=TIMER.createObject(root,{interval:ms,repeat:again,cb:f});return k};
W.press=function(p,ms){var t=W.P(p);if(!t)return "no "+p;t.state=false;t.state=true;
 var k=W.every(ms||100,false,function(){t.state=false;k.destroy()});return "ok"};
W.ramp=function(p,to,ms){var t=W.P(p),from=t.value,n=0,N=Math.max(1,Math.round(ms/30));
 var k=W.every(30,true,function(){n++;t.value=from+(to-from)*n/N;if(n>=N){k.stop();k.destroy()}});return "ok"};
W.jog=function(d,ms,amp,touch){var b="/Engine/Deck"+d,t=W.P(b+"/ExternalScratchWheelTouch"),e=W.P(b+"/ExternalScratchWheelScratchEnable"),m=W.P(b+"/ExternalScratchWheelMove"),n=0,N=Math.round(ms/16),was=e?e.state:false;
 if(touch){e.state=true;t.state=true}
 var k=W.every(16,true,function(){n++;if(n>N){k.stop();if(touch){t.state=false;e.state=was}k.destroy();return}
 var v=touch?Math.round(Math.sin(n/8)*amp):amp;if(v>0)m.incValue(v,0,0,false,true,0);else if(v<0)m.decValue(-v,0,0,false,true,0)});return "ok"};
function s(p){var t=W.P(p);return t&&t.string!==undefined?String(t.string):""}
function b(p){var t=W.P(p);return t?!!t.state:false}
function u(p){var t=W.P(p);return t?Number(t.unnormalized):0}
function set(now,n,k,v){var i=n+k;if(W.last[i]!==v){W.last[i]=v;W.log.push([now,n,k,v])}}
W.t=Qt.createQmlObject('import QtQml;Timer{interval:40;repeat:true;running:true;property var f;onTriggered:if(f)f()}',root);
W.t.f=function(){try{
 var now=Date.now(); if(W.at){var g=now-W.at;if(g>W.gap)W.gap=g;if(g>400)W.log.push([now,0,"stall",g])} W.at=now; W.n++;
 for(var n=1;n<=4;n++){var own=OWNS.indexOf(n)>=0;if(STOCK&&!own)continue;var d="/Engine/Deck"+REAL[n];
  set(now,n,"L",b(d+"/Track/SongLoaded"));set(now,n,"G",b(d+"/Track/SongLoading"));set(now,n,"an",b(d+"/Track/SongAnalyzed"));
  set(now,n,"fn",s(d+"/Track/FileName"));set(now,n,"ma",b(d+"/DeckIsMaster"));set(now,n,"ps",b(d+"/PlayState"));
  set(now,n,"bpm",Math.round(u(d+"/CurrentBPM")*100)/100);
  if(W.n%5===n%5||own){set(now,n,"sy",s(d+"/SyncMode"));set(now,n,"ob",Math.round(u(d+"/OriginalBPM")*1000)/1000);
   var c="";for(var i=1;i<=8;i++){if(b(d+"/Track/QuickCue"+i+"Exists")){var q=W.P(d+"/Track/QuickCue"+i+"Position");c+=i+":"+Math.round((q?q.value:0)/441)+","}}set(now,n,"cues",c);
   var on=b(d+"/Track/LoopEnableState"),sr=Number((W.P(d+"/Track/SampleRate")||{}).value||0);set(now,n,"loop",on);set(now,n,"sr",sr);
   if(own)set(now,n,"ends",on&&sr>0?Math.round(Number(W.P(d+"/Track/CurrentLoopInPosition").value)/sr*1000)+"-"+Math.round(Number(W.P(d+"/Track/CurrentLoopOutPosition").value)/sr*1000):"");set(now,n,"title",s(d+"/Track/SongName"));set(now,n,"key",s(d+"/Track/CurrentKey"));set(now,n,"kl",b(d+"/Track/KeyLock"));}
  if(own){set(now,n,"slip",b(d+"/Track/SlipMode"))}
  else if(!STOCK){var a=root.scShadowAt[n],h=root.scShadowHead[n],v=root.scShadowDisplay?root.scShadowDisplay[n]:null;
   set(now,n,"ready",!!(a&&a.ready));set(now,n,"path",a&&a.path||"");set(now,n,"src",!!(a&&a.sourcePlaying));
   set(now,n,"hT",h?h.title:(v&&v.title?"~"+v.title:""));set(now,n,"hB",h&&h.liveBpm?Math.round(h.liveBpm*100)/100:v&&v.title?Math.round((v.currentBpm||0)*100)/100:0);set(now,n,"hM",h?!!h.master:!!(v&&v.master));set(now,n,"hS",h?!!h.sync:!!(v&&v.sync));set(now,n,"hL",!!(h&&h.loop));set(now,n,"hE",h&&h.loop?Math.round(h.loopIn||0)+"-"+Math.round(h.loopOut||0):"");
   set(now,n,"hK",h&&h.keyName||"");set(now,n,"dsp",!!(v&&(v.wave||v.waveform||v.detail||v.key)))}
 }
 if(W.n%10===0){set(now,0,"hosts",PlanckGUI.getHostModel().rowCount());set(now,0,"browse",b("/GUI/ShowBrowseView")||!!(PlanckGUI.views&&PlanckGUI.views.sourceScreenView&&PlanckGUI.views.sourceScreenView.visible));
  W.seq++;var l=W.log;W.log=[];W.put("w-"+W.id+"-"+W.seq+".json",JSON.stringify({g:W.gap,t:now,l:l}));W.gap=0}
}catch(e){W.err=String(e)+" "+e.lineNumber;W.put("err.txt",W.err)}};
return "watching"})()"""


# The watcher's notes go to a little server in the player's own network, which lays each one into a file. Until 2026-12-28 the screen wrote the
# files itself (PUT to file://): Qt 6.7 keeps 16 kB of every such request for good, at 2.6 notes a second 150 MB an hour, and a set of an hour
# seemed to show that the player's software grows without end.
NOTES_PORT = 9099
NOTES = r"""
import http.server, os, sys, threading, time
port, folder, parent = int(sys.argv[1]), sys.argv[2], os.getppid()
class Note(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def do_POST(self):
        name, text = os.path.basename(self.path), self.rfile.read(int(self.headers.get("Content-Length") or 0))
        with open(folder + "/." + name, "wb") as f: f.write(text)
        os.rename(folder + "/." + name, folder + "/" + name)
        self.send_response(200); self.send_header("Content-Length", "0"); self.end_headers()
    def log_message(self, *a): pass
class Server(http.server.ThreadingHTTPServer):
    allow_reuse_address = daemon_threads = True
def watch():
    while os.getppid() == parent: time.sleep(1)
    os._exit(0)
threading.Thread(target=watch, daemon=True).start()
Server(("127.0.0.1", port), Note).serve_forever()
"""


class Unit:
    """One player: a quick way to run a script in its Engine, and what its watcher has said."""

    def __init__(self, side: str):
        self.side, self.lock, self.n = side, threading.Lock(), 0
        self.dir = twin.WORK / side / "tmp/pair"
        self.v: dict[tuple[int, str], object] = {}
        self.since: dict[tuple[int, str], float] = {}
        self.hist: collections.deque = collections.deque(maxlen=20000)  # (ms, deck, key, value)
        self.stalls: list = []
        self.gaps: collections.deque = collections.deque(maxlen=4000)
        self.heard = 0.0
        self.up = False
        self.items: dict[int, cf.Item] = {}
        self.log_at = 0
        self.notes = None
        self.last = (0, 0)

    def js(self, code: str, timeout: float = 20.0) -> str:
        """Runs code (an expression or statements that end in one) with W at hand; its value as text."""
        with self.lock:
            self.n += 1
            name = f"r-{os.getpid()}-{self.n}"
            out = self.dir / name
            body = f"{name}\n(function(){{var W=root.rtBench;var r;try{{r=String((function(){{{code}}})())}}catch(e){{r='ERR '+e+' '+e.lineNumber}}W.put('{name}',r);return 'ok'}})()\n"
            f = twin.WORK / self.side / "tmp/ui-eval.js"
            tmp = f.with_suffix(".new")
            tmp.write_text(body)
            tmp.rename(f)
            end = time.time() + timeout
            while time.time() < end:
                if out.is_file():
                    text = out.read_text(errors="replace")
                    if text.endswith("~"):
                        out.unlink(missing_ok=True)
                        return text[:-1]
                time.sleep(0.02)
        raise TimeoutError(f"{self.side}: no answer to {code[:80]}")

    def j(self, code: str, timeout: float = 20.0):
        return json.loads(self.js(code, timeout))

    def start_watch(self) -> None:
        shutil.rmtree(self.dir, ignore_errors=True)
        self.dir.mkdir(parents=True)
        if not self.notes or self.notes.poll() is not None:
            self.notes = subprocess.Popen(["ip", "netns", "exec", twin.SIDE_CFG[self.side]["netns"], sys.executable, "-I", "-c", NOTES, str(NOTES_PORT), str(self.dir)],
                                          stdout=subprocess.DEVNULL, stderr=open(twin.WORK / self.side / "logs/notes.err", "w"))
            time.sleep(0.5)
        self.last = (0, 0)
        twin.ev(self.side, WATCH.replace("%NOTES%", str(NOTES_PORT)).replace("%OWNS%", json.dumps(OWN[self.side])).replace("%STOCK%", "true" if STOCK else "false").replace("%REAL%", json.dumps([0, *(at(n) for n in (1, 2, 3, 4))])), name="watch", timeout=30)
        self.items = {}
        self.v.clear()
        self.since.clear()
        self.heard = time.time()
        self.up = True

    def drain(self) -> int:
        files = sorted((tuple(int(x) for x in p.stem.split("-")[1:]), p) for p in self.dir.glob("w-*.json"))
        got = 0
        for at_, p in files:
            if at_[0] == self.last[0] and at_[1] > self.last[1] + 1:  # the one before is still on its way (they come over several connections)
                try:
                    if time.time() - p.stat().st_mtime < 2:
                        break
                except OSError:
                    break
            self.last = at_
            try:
                text = p.read_text(errors="replace")
            except OSError:
                break
            if not text.endswith("~"):
                break
            p.unlink(missing_ok=True)
            d = json.loads(text[:-1])
            self.gaps.append((d["t"], d["g"]))
            self.heard = time.time()
            for ms, n, k, v in d["l"]:
                if k == "stall":
                    self.stalls.append((ms, v))
                    continue
                self.v[(n, k)] = v
                self.since[(n, k)] = ms
                self.hist.append((ms, n, k, v))
                got += 1
        return got

    def get(self, n: int, k: str, default=None):
        return self.v.get((n, k), default)

    @staticmethod
    def alike(a: str, b: str) -> bool:
        return bool(a and b) and "".join(a.split()) == "".join(b.split())  # Engine's log is wrapped, which eats a space

    @staticmethod
    def names(file: str, t: Track) -> bool:
        """Whether a file name on a deck is t's: a copy and a streamed track go by the title."""
        return file == t.file or t.title.partition(" - ")[2] in unicodedata.normalize("NFC", file)

    def holds(self, n: int, t: Track) -> bool:
        song = t.title.partition(" - ")[2]
        return self.names(self.get(n, "fn", ""), t) or t in STREAMED and self.get(n, "title", "") == song

    def item(self, n: int):
        it = self.items.get(n)
        if it is None:
            it = self.items[n] = cf.Item(self.side, at(n))
        return it


U = {s: Unit(s) for s in SIDES}


# -------------------------------------------------------------------------------------------------------------- watching

class Lines(threading.Thread):
    """Reads, about 200 times a second, each real deck's line on its own player and its lane on the other."""

    def __init__(self):
        super().__init__(daemon=True)
        self.rows = {n: collections.deque(maxlen=6000) for n in (1, 2, 3, 4)}
        self.stop = self.pause = False

    def run(self):
        feeds = {s: cf.Feed(s) for s in SIDES}
        while not self.stop:
            if self.pause:
                feeds = {s: cf.Feed(s) for s in SIDES}
                time.sleep(0.2)
                continue
            for n in (1, 2, 3, 4):
                s = SIDE_OF[n]
                try:
                    if not U[s].up or n not in U[s].items:
                        continue
                    t = time.clock_gettime_ns(cf.RAW)
                    r = U[s].items[n].read()
                    c = feeds[OTHER[s]].read(n)
                    self.rows[n].append((t, r, c))
                except (OSError, ValueError, struct.error):
                    continue
            time.sleep(0.005)

    def window(self, n: int, since_ns: int, until_ns: int | None = None) -> list:
        return [r for r in list(self.rows[n]) if r[0] >= since_ns and (until_ns is None or r[0] <= until_ns)]


class Watch:
    def __init__(self, lines: Lines):
        self.lines = lines
        self.acted = {n: 0.0 for n in (1, 2, 3, 4)}  # when this deck was last touched
        self.open: dict[str, float] = {}
        self.told: dict[str, float] = {}
        self.leads: collections.Counter = collections.Counter()
        self.first: dict[str, float] = {}
        self.steady = {n: [] for n in (1, 2, 3, 4)}
        self.beats: list = []
        self.grids: dict[str, tuple | None] = {}
        self.costs = {s: {} for s in SIDES}
        self.quiet_until = 0.0  # a cable pull or a restart is under way
        self.loads: list = []
        self.watching = {s: 0 for s in SIDES}
        self.jobs: collections.Counter = collections.Counter()
        self.judged: list = []
        self.had: dict = {}
        self.dumps: dict = {}
        self.last_act: dict = {}
        self.gone: dict = {}  # a copy that went while its deck seemed to keep the song: judged a moment later

    # -- words

    def rule(self, key: str, bad: bool, hold: float, /, **info) -> None:
        """A deviation that lasts longer than hold seconds is told once, and again with its length when it is over."""
        now = time.time()
        if not bad or now < self.quiet_until:
            if key in self.told:
                say("OVER", what=key, lasted_s=round(now - self.first[key], 1))
                self.told.pop(key)
            self.first.pop(key, None)
            return
        self.first.setdefault(key, now)
        if now - self.first[key] >= hold and key not in self.told:
            self.told[key] = now
            self.lead(key, **info)

    def lead(self, key: str, /, **info) -> None:
        if key.startswith("copy") and len(self.dumps) < 6 and key not in self.dumps:
            self.dumps[key] = None
            threading.Thread(target=self.dump, args=(key, int(key[4])), daemon=True).start()
        self.leads[re.sub(r"[0-9]", "#", key.split(":")[0])] += 1
        say("LEAD", what=key, **info)

    def dump(self, key: str, n: int) -> None:
        """What both players know about a lane that is not as its deck, three looks half a second apart."""
        o = OTHER[SIDE_OF[n]]
        for _ in range(3):
            try:
                state = U[o].js(f"""var g=function(p){{return root.scTr('/Engine/Deck{n}'+p)||{{}}}};return JSON.stringify({{at:root.scShadowAt[{n}]||null,head:root.scShadowHead[{n}]||null,L:g('/Track/SongLoaded').state,
                    G:g('/Track/SongLoading').state,an:g('/Track/SongAnalyzed').state,u1:g('/Unload').state,u2:g('/Track/Unload').state,fn:g('/Track/FileName').string,net:g('/Track/TrackNetworkPath').string,
                    ps:g('/PlayState').state,bpm:g('/CurrentBPM').unnormalized,ob:g('/OriginalBPM').unnormalized,sp:g('/Speed').value,br:root.scBrowserVisible(),dlg:root.dialogOpen,mask:root.scShadowEngineMask,
                    only:root.scShadowDisplayOnly,seen:Date.now()-(root.scShadowLive.seen||0)}},function(k,v){{return k==='nudgeMirror'||k==='scratchPosition'||k==='scratchMove'||k==='scratchMirror'?undefined:v}})""")
                say("STATE", what=key, side=o, engine=state[:1800])
            except Exception as e:
                say("STATE", what=key, side=o, error=repr(e)[:200])
            time.sleep(0.5)
        for s, path in ((o, "/v1/enginex/shadow"), (SIDE_OF[n], "/peer/decks")):
            r = subprocess.run(["nsenter", "-t", str(twin.init_pid_of(s)), "-n", "curl", "-s", "-m", "4", "http://127.0.0.1:8080" + path], capture_output=True, text=True).stdout
            try:
                say("STATE", what=key, side=s, service=[d for d in json.loads(r)["decks"] or [] if d.get("deck") == n])  # null: no lane left
            except (ValueError, KeyError):
                say("STATE", what=key, side=s, service=r[:300])

    def words(self) -> None:
        now = time.time()
        masters = [n for n in (1, 2, 3, 4) if U[SIDE_OF[n]].get(n, "ma")]
        playing = [n for n in (1, 2, 3, 4) if U[SIDE_OF[n]].get(n, "ps")]
        copies = [(s, n) for s in SIDES for n in (1, 2, 3, 4) if n not in OWN[s] and U[s].get(n, "ma")]
        self.rule("master: more than one", len(masters) > 1, 1.5, masters=masters, playing=playing)
        self.rule("master: a copy holds it", bool(copies), 0.5, copies=copies, masters=masters, playing=playing)
        self.rule("master: nobody while decks play", bool(playing) and not masters, 2.5, playing=playing)
        if STOCK:
            return
        for n in (1, 2, 3, 4):
            s, o = SIDE_OF[n], OTHER[SIDE_OF[n]]
            a, b = U[s], U[o]
            if not a.up or not b.up:
                self.had.pop(n, None)
                continue
            now_there = (a.get(n, "fn"), a.since.get((n, "fn")), bool(b.get(n, "ready")))
            before = self.had.get(n)
            if before and before[2] and not now_there[2] and before[:2] == now_there[:2] and a.get(n, "L") and not a.get(n, "G") and now > self.quiet_until and now * 1000 - (now_there[1] or 0) > 6000:
                self.gone.setdefault(n, (now, now_there[:2], {"track": now_there[0], "touched_s_ago": round(now - self.acted[n], 1), "last": self.last_act.get(n)}))
            # A deck's new song reaches this program up to half a second after the other player has let its copy go, so a
            # LOAD looked like a copy lost. It counts if the deck still has that song.
            if n in self.gone and now - self.gone[n][0] >= 1.5:
                _, song, info = self.gone.pop(n)
                if now_there[:2] == song:
                    self.lead(f"copy{n}: taken off and loaded again though its deck kept the track", **info)
            self.had[n] = now_there
            loaded, loading, browse = a.get(n, "L"), a.get(n, "G"), b.get(0, "browse")
            if loading:
                continue
            fn, sfn = a.get(n, "fn", ""), b.get(n, "fn", "")
            ready = b.get(n, "ready")
            same = fn == sfn or any(Unit.names(sfn, t) and a.holds(n, t) for t in [*ALL.values(), *STREAMED])
            title = a.get(n, "title", "")
            drawn = bool(not ready and b.get(n, "dsp") and any(Unit.names(fn, t) for t in STREAMED))  # Engine's own streamed track: no copy, the lane is drawn from what the source says
            if drawn and loaded:
                bpm = a.get(n, "bpm", 0)
                self.rule(f"copy{n}: title", b.get(n, "hT", "") != "~" + title, 1.5, title=title, shown=b.get(n, "hT"))
                self.rule(f"copy{n}: BPM", abs(b.get(n, "hB", 0) - bpm) > 0.05, 3.0, bpm=bpm, shown=b.get(n, "hB"))
                self.rule(f"copy{n}: MASTER lamp", bool(b.get(n, "hM")) != bool(a.get(n, "ma")), 1.5, master=a.get(n, "ma"), shown=b.get(n, "hM"))
                self.rule(f"copy{n}: not there", False, 5.0)
                continue
            self.rule(f"copy{n}: not there", bool(loaded and a.get(n, "an") and not ready and not browse), 5.0, track=fn, copy=sfn, title=b.get(n, "hT"))
            self.rule(f"copy{n}: another track", bool(loaded and ready and not same), 2.0, track=fn, copy=sfn)
            self.rule(f"copy{n}: still there", bool(not loaded and (ready or b.get(n, "L")) and not browse), 4.0, copy=sfn)
            if not (loaded and ready and same):
                continue
            self.rule(f"copy{n}: title", b.get(n, "hT", "") != title, 1.5, title=title, shown=b.get(n, "hT"))
            bpm = a.get(n, "bpm", 0)
            self.rule(f"copy{n}: BPM", abs(b.get(n, "hB", 0) - bpm) > 0.05, 3.0, bpm=bpm, shown=b.get(n, "hB"), deck_bpm=b.get(n, "bpm"))
            self.rule(f"copy{n}: BPM of the copy's own deck", abs(b.get(n, "bpm", 0) - bpm) > 0.11, 2.5, bpm=bpm, deck_bpm=b.get(n, "bpm"))
            self.rule(f"copy{n}: plays or not", bool(b.get(n, "src")) != bool(a.get(n, "ps")), 1.0, source=a.get(n, "ps"), copy=b.get(n, "src"))
            self.rule(f"copy{n}: cues", self.cues_differ(a.get(n, "cues", ""), b.get(n, "cues", "")), 2.5, cues=a.get(n, "cues"), shown=b.get(n, "cues"))
            self.rule(f"copy{n}: MASTER lamp", bool(b.get(n, "hM")) != bool(a.get(n, "ma")), 1.5, master=a.get(n, "ma"), shown=b.get(n, "hM"))
            self.rule(f"copy{n}: SYNC lamp", bool(b.get(n, "hS")) != (a.get(n, "sy", "Off") not in ("Off", "")), 1.5, sync=a.get(n, "sy"), shown=b.get(n, "hS"))
            self.rule(f"copy{n}: loop", bool(b.get(n, "hL")) != bool(a.get(n, "loop")) or self.ends_differ(a.get(n, "ends", ""), b.get(n, "hE", "")), 1.5,
                      loop=a.get(n, "ends"), shown=b.get(n, "hE"))
            self.rule(f"copy{n}: key", (b.get(n, "hK") or "-") != "-" and a.get(n, "key", "") != b.get(n, "hK"), 2.5, key=a.get(n, "key"), shown=b.get(n, "hK"))
        # both synced decks and the master run at one tempo
        lead = masters[0] if len(masters) == 1 else 0
        if lead and lead in playing:
            m = U[SIDE_OF[lead]].get(lead, "bpm", 0)
            for n in playing:
                sy = U[SIDE_OF[n]].get(n, "sy", "Off")
                mine = U[SIDE_OF[n]].get(n, "bpm", 0)
                if n == lead or sy in ("Off", "") or not m or not mine:
                    self.rule(f"sync{n}: tempo", False, 2.0)
                    continue
                off = min(abs(mine * k - m) for k in (0.5, 1, 2))
                self.rule(f"sync{n}: tempo", off > 0.06, 2.0, master=lead, master_bpm=m, bpm=mine, mode=sy)

    @staticmethod
    def cues_differ(a: str, b: str) -> bool:
        def parse(x):
            return {int(p.split(":")[0]): int(p.split(":")[1]) for p in x.split(",") if ":" in p}
        x, y = parse(a), parse(b)
        return x.keys() != y.keys() or any(abs(x[k] - y[k]) > 1 for k in x)

    @staticmethod
    def ends_differ(a: str, b: str) -> bool:
        return bool(a and b) and any(abs(float(x) - float(y)) > 3 for x, y in zip(a.split("-"), b.split("-")) if x and y)

    # -- lines

    def follow(self, seconds: float) -> None:
        """The lanes against their decks over the last seconds, for decks nobody touched."""
        now = time.time()
        if STOCK or now < self.quiet_until:
            return
        for n in (1, 2, 3, 4):
            a, b = U[SIDE_OF[n]], U[OTHER[SIDE_OF[n]]]
            if now - self.acted[n] < seconds + 2.5 or not (a.get(n, "L") and b.get(n, "ready")):
                continue
            since = max(a.since.get((n, "ps"), 0), a.since.get((n, "bpm"), 0), b.since.get((n, "ready"), 0)) / 1000
            if now - since < seconds + 1:
                continue
            rows = self.lines.window(n, time.clock_gettime_ns(cf.RAW) - int(seconds * 1e9))
            if len(rows) < 100:
                continue
            sr = a.get(n, "sr") or 44100
            errs = [e for _, e in cf.analyse(rows, rows[0][0], sr)]
            if len(errs) < 20:
                continue
            mags = sorted(abs(e) for e in errs)
            row = {"deck": n, "plays": a.get(n, "ps"), "n": len(errs), "mean": round(sum(errs) / len(errs), 2), "p95": round(mags[int(len(mags) * .95)], 2), "max": round(mags[-1], 1)}
            self.steady[n].append(row)
            if row["p95"] > 12:
                self.lead(f"lane{n}: off its deck at rest", **row, track=a.get(n, "fn"), sync=a.get(n, "sy"))

    def grid(self, fn: str):
        """Beat lines of a track, from a library that has it: [(sample, beat)]."""
        if self.grids.get(fn):
            return self.grids[fn]
        for s in SIDES:
            pid = twin.init_pid_of(s)
            root = Path(f"/proc/{pid}/root{twin.WORK / s / 'root'}")
            for db in [root / "media" / VOL[s] / "Engine Library/Database2/m.db", *(twin.WORK / s / "data").glob("**/Database2/m.db")]:
                try:
                    if not db.is_file():
                        continue
                    tmp = twin.WORK / f"grid-{s}.db"
                    shutil.copyfile(db, tmp)
                    with closing(sqlite3.connect(f"{tmp.as_uri()}?mode=ro&immutable=1", uri=True)) as c:
                        r = c.execute("SELECT p.beatData FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.filename=? AND length(p.beatData)>40 ORDER BY t.id DESC", (fn,)).fetchone()
                    if not r:
                        continue
                    raw = zlib.decompress(r[0][4:])
                    at, lists = 17, []
                    for _ in range(2):
                        k = struct.unpack_from(">Q", raw, at)[0]
                        at += 8
                        lists.append([struct.unpack_from("<dq", raw, at + 24 * i) for i in range(k)])
                        at += 24 * k
                    g = lists[1] or lists[0]
                    if len(g) >= 2 and g[-1][1] > g[0][1]:
                        self.grids[fn] = g
                        return g
                except (OSError, sqlite3.Error, struct.error, zlib.error):
                    continue
        return None

    @staticmethod
    def beat_at(g, pos: float) -> float:
        i = 0
        while i + 2 < len(g) and pos >= g[i + 1][0]:
            i += 1
        (p0, b0), (p1, b1) = g[i], g[i + 1]
        return b0 + (pos - p0) * (b1 - b0) / (p1 - p0)

    def air(self, seconds: float) -> None:
        """How far apart the beats of the master and of each deck in Sync are, in the air."""
        now = time.time()
        masters = [n for n in (1, 2, 3, 4) if U[SIDE_OF[n]].get(n, "ma") and U[SIDE_OF[n]].get(n, "ps")]
        if len(masters) != 1 or now < self.quiet_until:
            return
        m = masters[0]
        for n in (1, 2, 3, 4):
            a = U[SIDE_OF[n]]
            if n == m or not a.get(n, "ps") or a.get(n, "sy", "Off") in ("Off", ""):
                continue
            if min(now - self.acted[n], now - self.acted[m]) < seconds + 4 or now - max(a.since.get((n, "sy"), 0), a.since.get((n, "ps"), 0)) / 1000 < seconds + 3:
                continue
            fm, fnn = U[SIDE_OF[m]].get(m, "fn", ""), a.get(n, "fn", "")
            gm, gn = self.grid(fm), self.grid(fnn)
            if not gm or not gn or not ALL.get(fm, STICK_A[0]).grid or not ALL.get(fnn, STICK_A[0]).grid:
                continue
            t1 = time.clock_gettime_ns(cf.RAW)
            lm, ln = cf.Line(self.lines.window(m, t1 - int((seconds + 1) * 1e9))), cf.Line(self.lines.window(n, t1 - int((seconds + 1) * 1e9)))
            out = []
            bpm = U[SIDE_OF[m]].get(m, "bpm", 0) or 120
            ratio = min((0.5, 1, 2), key=lambda k: abs(a.get(n, "bpm", 0) * k - bpm))
            for i in range(int(seconds * 10)):
                t = t1 - int(5e8) - i * int(1e8)
                pm, pn = lm(t), ln(t)
                if pm is None or pn is None:
                    continue
                x = self.beat_at(gm, pm) / max(ratio, 1) - self.beat_at(gn, pn) * min(ratio, 1) if ratio != 1 else self.beat_at(gm, pm) - self.beat_at(gn, pn)
                x = (x + 0.5) % 1.0 - 0.5
                out.append(x * 60000 / bpm)
            if len(out) < 10:
                continue
            out.sort()
            row = {"master": m, "deck": n, "mode": a.get(n, "sy"), "mean": round(sum(out) / len(out), 1), "min": round(out[0], 1), "max": round(out[-1], 1), "bpm": bpm, "tracks": [fm, fnn]}
            self.beats.append((round(now - T0), row))
            say("BEATS", **row)
            if "eat" in str(row["mode"]) or "ar" in str(row["mode"]):
                if abs(row["mean"]) > 12:
                    self.lead(f"beats{n}: apart in Beat Sync", **row)

    # -- logs, costs

    BAD = re.compile(r"TypeError|ReferenceError|RangeError|SyntaxError|is not a function|Unable to assign|Cannot assign|QML \w+: |Binding loop|SQLITE_(CORRUPT|IOERR|FULL|MISUSE)|database disk image|Assertion|terminate called|Segmentation|failed to load component", re.I)

    def logs(self) -> None:
        for s in SIDES:
            p = twin.WORK / s / "logs/engine.log"
            try:
                with open(p, "rb") as f:
                    f.seek(U[s].log_at)
                    data = f.read()
            except OSError:
                continue
            cut = data.rfind(b"\n") + 1
            U[s].log_at += cut
            for ln in data[:cut].decode("utf-8", "replace").splitlines():
                if "SCEVAL" in ln:
                    continue
                m = re.search(r'Analyzed "([^"]+)" in ([0-9.]+)', ln)
                if m:
                    self.jobs[(s, m[1])] += 1
                    say("ANALYSED", side=s, track=m[1], line=ln[:220])
                    ours = bool(re.match(r"[0-9a-f]{40}\.", m[1])) or any(k == "fn" and n in OWN[s] and Unit.alike(v, m[1]) for ms, n, k, v in list(U[s].hist))
                    if not ours:
                        self.lead("analysis: a player worked out a track it only shows", side=s, track=m[1])
                    elif self.jobs[(s, m[1])] > 1:
                        self.lead("analysis: the same track worked out again", side=s, track=m[1], times=self.jobs[(s, m[1])])
                if self.BAD.search(ln) and "SplashScreen" not in ln and "Wizard.qml" not in ln:  # ours: no start-up film, the first-start pages closed
                    k = re.sub(r"[0-9]+", "#", ln)[:90]
                    self.seen = getattr(self, "seen", collections.Counter())
                    self.seen[k] += 1
                    if self.seen[k] <= 3 and not ("SQLITE_IOERR" in ln and time.time() < self.quiet_until):  # the other player's library went with the cable
                        self.lead("log", side=s, line=ln[:300])

    def cost(self) -> dict:
        out = {}
        hz = os.sysconf("SC_CLK_TCK")
        for s in SIDES:
            row = {}
            try:
                ns = subprocess.run(["cat", f"/proc/{twin.init_pid_of(s)}/net/dev"], capture_output=True, text=True).stdout
                f = next(x for x in ns.splitlines() if "eth0" in x).split(":")[1].split()
                row["rx"], row["tx"] = int(f[0]), int(f[8])
            except (OSError, StopIteration):
                pass
            for name, pid in (("engine", cld.engine_pid(s)), ("sync", sync_pid(s))):
                try:
                    st = Path(f"/proc/{pid}/stat").read_text()
                    st = st[st.rfind(")") + 2:].split()
                    row[name] = (int(st[11]) + int(st[12])) / hz
                    row[name + "_children"] = (int(st[13]) + int(st[14])) / hz
                    io = dict(x.split(": ") for x in Path(f"/proc/{pid}/io").read_text().splitlines())
                    row[name + "_wrote"] = int(io["write_bytes"])
                    row[name + "_syscalls_w"] = int(io["syscw"])
                    status = Path(f"/proc/{pid}/status").read_text()
                    row[name + "_rss"] = int(re.search(r"VmRSS:\s+(\d+)", status)[1])
                except (OSError, ValueError, IndexError, KeyError, TypeError):
                    pass
            out[s] = row
        return out


def sync_pid(side: str) -> int:
    try:
        todo = [int((twin.WORK / side / "sync.pid").read_text())]
    except (OSError, ValueError):
        return 0
    while todo:
        p = todo.pop()
        try:
            if "sync" in Path(f"/proc/{p}/cmdline").read_bytes().split(b"\0")[0].decode() and Path(f"/proc/{p}/exe").resolve().name.startswith(("shadow-twin-sync", "enginex-suite")):
                return p
        except OSError:
            pass
        todo += cld.children(p)
    return 0


# ------------------------------------------------------------------------------------------------------------- the DJ

class Dj:
    def __init__(self, rng: random.Random, w: Watch, args):
        self.r, self.w, self.args = rng, w, args
        self.count: collections.Counter = collections.Counter()
        self.browsing = False

    # what a hand does

    def do(self, n: int, what: str, code: str, judge: bool = True, watch: float = 2.2, hand: bool = False, **info) -> dict | None:
        s = SIDE_OF[n]
        self.count[what] += 1
        self.w.acted[n] = time.time() + watch
        self.w.last_act[n] = what
        t = time.clock_gettime_ns(cf.RAW)
        r = U[s].js(code + f";return 'ok'" if "return" not in code else code)
        say("DO", deck=n, what=what, at=U[s].get(n, "fn", ""), **({"r": r} if r != "ok" else {}), **info)
        if judge and not STOCK and U[OTHER[s]].get(n, "ready") and time.time() > self.w.quiet_until:
            time.sleep(watch)
            rows = self.w.lines.window(n, t - int(1.2e9))
            res = cf.judge("scratch" if hand else what, rows, t, U[s].get(n, "sr") or 44100, r)
            res["action"] = what
            res["deck"] = n
            res["browser"] = bool(U[s].get(0, "browse"))
            res.pop("eval", None)
            self.w.judged.append(res)
            bad = (res.get("longest_ms") or 0) > 150 or ((res.get("n") or 0) > 20 and res.get("lockframe") is None and not hand)
            say("LEAD" if bad else "LANE", what=f"lane{n}: {what}", **res)
            if bad:
                self.w.leads["lane#: after " + what] += 1
                keep = twin.WORK / "out" / f"lane-{int(time.time() - T0)}-{n}-{what}.json"
                keep.write_text(json.dumps({"action": what, "t_cmd": t, "rows": rows}))
            self.w.acted[n] = time.time()
            return res
        time.sleep(min(watch, 0.8))
        return None

    def play(self, n):
        self.do(n, "play", f"W.P('/Engine/Deck{at(n)}/Play').state=true")

    def pause(self, n):
        self.do(n, "pause", f"W.P('/Engine/Deck{at(n)}/Play').state=false")

    def loaded(self, n):
        return bool(U[SIDE_OF[n]].get(n, "L"))

    def playing(self, n):
        return bool(U[SIDE_OF[n]].get(n, "ps"))

    def embellish(self, n):
        """One thing a DJ does on a deck that plays."""
        d = f"/Engine/Deck{at(n)}"
        what = self.r.choices(
            ["cue-set", "cue-jump", "loop", "loop-move", "loop-half", "jump", "roll", "reverse", "censor", "scratch", "bend", "jog-bend", "fader", "keylock",
             "slip-scratch", "slip-loop", "cue-button", "pause-play", "manual-loop", "browsing"],
            [6, 9, 7, 4, 4, 8, 4, 4, 4, 9, 6, 6, 7, 3, 4, 4, 5, 6, 4, 0 if self.browsing else 5])[0]
        if what == "cue-set":
            free = [i for i in range(1, 9) if f"{i}:" not in (U[SIDE_OF[n]].get(n, "cues") or "")]
            if free:
                self.do(n, "cue-set", f"return W.press('{d}/Track/QuickCue{self.r.choice(free)}',80)", judge=False)
        elif what == "cue-jump":
            have = [i for i in range(1, 9) if f"{i}:" in (U[SIDE_OF[n]].get(n, "cues") or "")]
            if have:
                self.do(n, "cue-jump", f"return W.press('{d}/Track/QuickCue{self.r.choice(have)}',80)")
        elif what == "loop":
            self.do(n, "loop", f"return W.press('{d}/Track/AutoLoopEnable',80)", watch=3.5)
            time.sleep(self.r.uniform(0.5, 4))
            self.do(n, "loop-exit", f"return W.press('{d}/Track/AutoLoopEnable',80)")
        elif what == "manual-loop":
            self.do(n, "loop-in", f"return W.press('{d}/Track/LoopIn',80)", judge=False)
            time.sleep(self.r.uniform(1.0, 2.5))
            self.do(n, "loop-out", f"return W.press('{d}/Track/LoopOut',80)", watch=3.5)
            self.do(n, "loop-exit", f"return W.press('{d}/Track/AutoLoopEnable',80)")
        elif what == "loop-move":
            self.do(n, "loop", f"return W.press('{d}/Track/AutoLoopEnable',80)", judge=False)
            for _ in range(self.r.randint(1, 3)):
                self.do(n, "loop-move", f"return W.press('{d}/Track/ShiftLoop{self.r.choice(['Left', 'Right'])}',80)", watch=2.5)
            self.do(n, "loop-exit", f"return W.press('{d}/Track/AutoLoopEnable',80)")
        elif what == "loop-half":
            self.do(n, "loop", f"return W.press('{d}/Track/AutoLoopEnable',80)", judge=False)
            for _ in range(self.r.randint(1, 4)):
                v = self.r.choice(["inc", "dec", "dec"])
                self.do(n, "loop-" + v, f"W.P('{d}/Track/LoopHalveDouble').{v}Value(0.1,0,1,false,false)", watch=2.0)
            self.do(n, "loop-exit", f"return W.press('{d}/Track/AutoLoopEnable',80)")
        elif what == "jump":
            for _ in range(self.r.randint(1, 3)):
                self.do(n, "jump", f"return W.press('{d}/Track/BeatJump/Jump{self.r.choice(['Forward', 'Back'])}',60)", watch=1.6)
        elif what == "roll":
            self.do(n, "roll", f"var v=W.P('{d}/Pads/View'),i=v.entries.findIndex(function(x){{return /^(loop ?)?roll/i.test(x)}}),was=v.index;if(i<0)return 'no roll';v.index=i;"
                               f"var r=W.press('{d}/Pads/Pad{self.r.randint(2, 6)}/Action',{self.r.randint(500, 2000)});return r", watch=3.5)
        elif what in ("reverse", "censor"):
            self.do(n, what, f"return W.press('{d}/Track/{'Direction' if what == 'reverse' else 'Bleep'}',{self.r.randint(300, 1800)})", watch=3.5)
        elif what in ("scratch", "slip-scratch"):
            if what[0:4] == "slip":
                self.do(n, "slip-on", f"return W.press('{d}/Track/SlipMode',80)", judge=False)
            self.do(n, what, f"return W.jog({at(n)},{self.r.randint(500, 2500)},{self.r.randint(200, 1100)},true)", watch=4.0, hand=True)
            if what[0:4] == "slip":
                self.do(n, "slip-off", f"return W.press('{d}/Track/SlipMode',80)")
        elif what == "slip-loop":
            self.do(n, "slip-on", f"return W.press('{d}/Track/SlipMode',80)", judge=False)
            self.do(n, "loop", f"return W.press('{d}/Track/AutoLoopEnable',80)", judge=False)
            time.sleep(self.r.uniform(1, 3))
            self.do(n, "slip-loop-exit", f"return W.press('{d}/Track/AutoLoopEnable',80)")
            self.do(n, "slip-off", f"return W.press('{d}/Track/SlipMode',80)", judge=False)
        elif what == "bend":
            self.do(n, "bend", f"return W.press('{d}/Track/Nudge{self.r.choice(['Forward', 'Backward'])}',{self.r.randint(150, 900)})")
        elif what == "jog-bend":
            self.do(n, "jog-bend", f"return W.jog({at(n)},{self.r.randint(200, 900)},{self.r.choice([-1, 1]) * self.r.randint(20, 120)},false)", watch=2.5)
        elif what == "fader":
            self.do(n, "fader", f"return W.ramp('{d}/Speed',{0.5 + self.r.uniform(-0.3, 0.3):.4f},{self.r.randint(200, 2500)})", watch=4.0)
        elif what == "browsing":  # the browser covers this player's waveforms while the hand is on the deck
            s = SIDE_OF[n]
            U[s].js("W.P('/GUI/ShowBrowseView').state=true;return 'x'")
            say("DO", what="browser open", side=s)
            time.sleep(self.r.uniform(1, 4))
            self.browsing = True
            try:
                for _ in range(self.r.randint(1, 3)):
                    self.embellish(n)
            finally:
                self.browsing = False
                U[s].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
                say("DO", what="browser closed", side=s)
                time.sleep(1.0)
        elif what == "keylock":
            self.do(n, "keylock", f"return W.press('{d}/Track/KeyLock',80)", judge=False)
        elif what == "cue-button":
            self.do(n, "cue-button", f"return W.press('{d}/Track/CueAction',{self.r.randint(80, 1200)})")
            self.do(n, "play", f"W.P('{d}/Play').state=true")
        elif what == "pause-play":
            self.pause(n)
            time.sleep(self.r.uniform(0.2, 1.5))
            self.play(n)

    # what a DJ does with tracks

    def browse(self, s: str, vol: str):
        """Opens the source as a finger does; the rows it shows."""
        t0 = time.time()
        U[s].js(f"var b=Planck.librarianController.browserSourceControllerPtr(),m=b.connectedSourceModel();"
                f"for(var i=0;i<m.rowCount();i++){{for(var r=256;r<272;r++){{var v=m.data(m.index(i,0),r);if(v!==undefined&&String(v).indexOf('{vol}')>=0){{b.select(m.index(i,0));W.P('/GUI/ShowBrowseView').state=true;return 'at '+i}}}}}}return 'no source'")
        while time.time() - t0 < 20:
            b = U[s].j("var cc=Planck.librarianController.currentCollectionController,cm=cc?cc.collectionModel:null,n=cm?cm.rowCount():0,out=[];"
                       "for(var i=0;i<n&&i<40;i++){var v=[];for(var r=256;r<276;r++){try{var x=cm.data(cm.index(i,0),r);if(x!==undefined&&x!==null&&String(x)!=='')v.push(String(x).slice(0,60))}catch(e){}}out.push(v)}"
                       "return JSON.stringify({who:cc?cc.who():'',rows:out})")
            if any(any(t.file in x or t.title.partition(' - ')[2] in x for x in b["rows"]) for t in (STICK_A if vol == "STICKA" else STICK_B)):
                return b, round(time.time() - t0, 2)
            time.sleep(0.2)
        return None, None

    def load(self, n: int, t: Track, src: str, how: str) -> bool:
        """Puts t on deck n. src: STICKA, RBSTICKB or local; how: browse or direct."""
        s, o = SIDE_OF[n], OTHER[SIDE_OF[n]]
        self.count["load"] += 1
        was_playing = self.playing(n)
        song = t.title.partition(" - ")[2]
        rec = {"deck": n, "track": t.file, "src": src, "own_stick": src == VOL[s], "over": U[s].get(n, "fn") or None, "while_playing": was_playing}
        self.w.acted[n] = time.time() + 30
        if src == "local":
            code = f"W.P('/Client/Librarian/AddToDatabaseAndLoadToDeck{at(n)}').url='file:///data/music/{t.file}';return String(Date.now())"
        else:
            b, took = self.browse(s, src)
            if not b:
                self.w.lead("browse: the source shows no tracks", side=s, source=src)
                U[s].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
                return False
            rec["list_s"] = took
            row = next((i for i, v in enumerate(b["rows"]) if t.file in v or song in v), None)
            if row is None:
                self.w.lead("browse: a track is missing", side=s, source=src, track=t.file, rows=len(b["rows"]))
                U[s].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
                return False
            if was_playing:  # Lock Playing Deck is on by default: a DJ presses pause first, or has it off
                if self.r.random() < 0.5:
                    U[s].js(f"W.P('/Engine/Deck{at(n)}/Play').state=false")
                else:
                    U[s].js("Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string='Off';return 'x'")  # W.P's has no translator: the line threw, the lock stayed on, and Engine refused the song
            U[s].js(f"W.P('/Client/Librarian/{b['who']}/CurrentIndex').unnormalized={row};return 'x'")
            time.sleep(0.15)
            code = f"W.press('/Client/Librarian/LoadToDeck{at(n)}',100);return String(Date.now())"
        base = {k: U[x].since.get((n, k), 0) for x, k in ((s, "G"), (s, "fn"), (o, "ready"))}
        t0 = float(U[s].js(code))
        rec["t0"] = t0
        end = time.time() + 75
        done = shadow = False
        closed = src == "local"
        while time.time() < end and not (done and shadow):
            time.sleep(0.1)
            a, b2 = U[s], U[o]
            if not done and a.holds(n, t) and a.get(n, "L") and not a.get(n, "G") and max(a.since.get((n, "G"), 0), a.since.get((n, "fn"), 0), a.since.get((n, "L"), 0)) >= t0 - 50:
                rec["own_loaded_ms"] = round(max(a.since.get((n, "G"), 0), a.since.get((n, "fn"), 0)) - t0)
                done = True
                t_done = time.time()
            if not done and time.time() > t0 / 1000 + 6 and a.holds(n, t) and a.get(n, "L") and not a.get(n, "G"):
                done, rec["own_loaded_ms"], t_done = True, None, time.time()  # the same track again: nothing of it changed
            if done and not closed:
                closed = True
                U[s].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
            if done and STOCK:
                break
            if done and b2.get(n, "ready") and a.get(n, "an"):
                if b2.holds(n, t) and (b2.since.get((n, "ready"), 0) >= t0 or time.time() > t_done + 3):
                    shadow = True
            if done and not shadow and not STOCK and b2.get(0, "browse") and "browser_closed" not in rec and time.time() > t_done + 4:
                rec["browser_closed"] = True  # a player with its list open puts the copy on when the list is closed
                U[o].js("var v=PlanckGUI.views&&PlanckGUI.views.sourceScreenView;if(v&&v.visible)v.close();W.P('/GUI/ShowBrowseView').state=false;return 'x'")
                t_shut = time.time()
            if done and t in STREAMED and b2.get(n, "dsp") and b2.get(n, "hT", "") == "~" + (a.get(n, "title") or "?"):
                shadow = rec["drawn"] = True  # no copy of Engine's own streamed tracks
            if done and not shadow and time.time() > t_done + 45:
                break
        if not closed:
            U[s].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
        a, b2 = U[s], U[o]

        def first(u, k, pred):
            return next((round(ms - t0) for ms, d, kk, v in list(u.hist) if d == n and kk == k and ms >= t0 and pred(v)), None)
        rec["own_analysed_ms"] = first(a, "an", lambda v: v)
        if not STOCK:
            rec["copy_title_ms"] = first(b2, "hT", lambda v: v.lstrip("~") == (a.get(n, "title") or ""))
            rec["copy_file_ms"] = first(b2, "fn", lambda v: Unit.names(v, t))
            rec["copy_ready_ms"] = first(b2, "ready", lambda v: v)
        if rec.get("browser_closed"):
            rec["ready_after_closing_s"] = round(max(0.0, b2.since.get((n, "ready"), 0) / 1000 - t_shut), 2) if shadow and b2.get(n, "ready") else None
        rec["ok"] = done and (shadow or STOCK)
        self.w.loads.append(rec)
        say("LOAD", **rec)
        if not done:
            self.w.lead("load: the deck did not take the track", **rec)
        elif not shadow and not STOCK:
            self.w.lead("load: no copy on the other player", **rec, copy=b2.get(n, "fn"), ready=b2.get(n, "ready"), title=b2.get(n, "hT"), browse=b2.get(0, "browse"), hosts=b2.get(0, "hosts"))
        self.w.acted[n] = time.time()
        return done

    def pick(self, n: int, other_track: str | None = None):
        s = SIDE_OF[n]
        if other_track and self.r.random() < 0.12:
            for src, lst in (("STICKA", STICK_A), ("RBSTICKB", STICK_B)):
                for t in lst:
                    if t.file == other_track:
                        return t, src
        if STREAM and self.r.random() < 0.3:
            return self.r.choice(STREAMED), "STICKA"
        src = self.r.choices([VOL[s], VOL[OTHER[s]], "local"], [4, 4, 1.5])[0]
        lst = STICK_A if src == "STICKA" else STICK_B if src == "RBSTICKB" else LOCAL[s]
        weight = [0 if t is STICK_A[-1] and src == "STICKA" else (0.6 if "--long" in sys.argv else 0) if t.seconds > 1000 else 0.6 if t.seconds < 60 or not t.grid else 1.0 for t in lst]
        return self.r.choices(lst, weight)[0], src

    def master(self, n: int) -> None:
        """MASTER by hand: who has it afterwards."""
        self.do(n, "master", f"return W.press('/Engine/Deck{at(n)}/RequestMaster',120)", judge=False)
        end = time.time() + 4
        while time.time() < end:
            if U[SIDE_OF[n]].get(n, "ma") and sum(bool(U[SIDE_OF[k]].get(k, "ma")) for k in (1, 2, 3, 4)) == 1:
                return
            time.sleep(0.1)
        if self.playing(n):
            self.w.lead(f"master: deck {n} did not get it", masters=[k for k in (1, 2, 3, 4) if U[SIDE_OF[k]].get(k, "ma")], playing=[k for k in (1, 2, 3, 4) if self.playing(k)])

    def sync(self, n: int, on: bool = True) -> None:
        self.do(n, "sync" if on else "unsync", f"return W.press('/Engine/Deck{at(n)}/{'Sync' if on else 'UnSync'}',120)", watch=3.0)

    def layer(self, s: str) -> None:
        self.count["layer"] += 1
        r = U[s].js("var p=W.P('/GUI/Decks/Deck/Layer')||W.P(root.scLayerPath(root.scFourDeckRole));p.index=p.index?0:1;return p.string+' '+p.index")
        say("DO", what="layer", side=s, r=r)
        time.sleep(0.4)

    # disturbances

    def cable(self, mode: str, seconds: float) -> None:
        self.count["cable"] += 1
        say("DO", what="cable out", mode=mode, seconds=seconds)
        before = self.now()
        self.w.quiet_until = time.time() + 600
        cld.link(mode, up=False)
        t = time.time()
        gone: dict = {}
        while time.time() < t + seconds:
            time.sleep(0.2)
            for n in (1, 2, 3, 4):
                if not STOCK and before[n][0] and n not in gone and n in self.missing():
                    gone[n] = round(time.time() - t, 1)
        cld.link(mode, up=True)
        back = time.time()
        self.recover("cable", back, before, gone=gone, out_s=seconds, mode=mode)

    def missing(self) -> list:
        """The decks with a track whose lane is not there on the other player: a copy, or drawn for Engine's own streamed tracks."""
        out = []
        for n in (1, 2, 3, 4):
            a, b = U[SIDE_OF[n]], U[OTHER[SIDE_OF[n]]]
            drawn = any(a.holds(n, t) for t in STREAMED) and b.get(n, "dsp") and b.get(n, "hT", "") == "~" + (a.get(n, "title") or "?")
            if not STOCK and a.get(n, "L") and not b.get(n, "ready") and not drawn:
                out.append(n)
        return out

    def now(self) -> dict:
        """What each deck holds, whether it plays, and when its track ends."""
        out = {}
        for n in (1, 2, 3, 4):
            u = U[SIDE_OF[n]]
            t = next((t for t in [*ALL.values(), *STREAMED] if u.holds(n, t)), None)
            pos = float(u.js(f"return String(W.P('/Engine/Deck{at(n)}/Track/TrackPosition').unnormalized/44100)")) if t and self.playing(n) else 0
            out[n] = (u.get(n, "fn"), self.playing(n), time.time() + (t.seconds / max(0.5, (u.get(n, "bpm", 0) or t.bpm or 1) / (t.bpm or 1)) - pos if t else 1e9))
        return out

    def recover(self, what: str, back: float, before: dict, **info) -> None:
        """Until every deck that has a track has its lane again, and both players list each other."""
        t_hosts = t_copies = None
        while time.time() < back + 120:
            time.sleep(0.2)
            if t_hosts is None and all((U[s].get(0, "hosts") or 0) >= 1 for s in SIDES):
                t_hosts = round(time.time() - back, 1)
            miss = self.missing()
            if miss and t_hosts is not None and time.time() - back > 5 and not info.get("list_closed"):  # Engine opened its page of sources: its DJ closes it
                shut = [s for s in SIDES if U[s].get(0, "browse")]
                info["list_closed"] = shut or ["none"]
                for s in SIDES:
                    U[s].js("var v=PlanckGUI.views&&PlanckGUI.views.sourceScreenView;if(v&&v.visible)v.close();W.P('/GUI/ShowBrowseView').state=false;return 'x'")
            if t_hosts is not None and not miss and time.time() - back > 1:
                t_copies = round(time.time() - back, 1)
                break
        stopped = [n for n, (fn, ps, ends) in before.items() if ps and not self.playing(n) and SIDE_OF[n] != info.get("side") and time.time() < ends - 8]
        say("BACK", what=what, hosts_s=t_hosts, copies_s=t_copies, stopped=stopped, **info)
        if t_copies is None or t_copies > (12 if info.get("list_closed") else 8):
            self.w.lead(f"{what}: slow or no recovery", hosts_s=t_hosts, copies_s=t_copies, missing=self.missing(), **info)
        if stopped:
            self.w.lead(f"{what}: a deck stopped", decks=stopped, tracks=[before[n][0] for n in stopped], **info)
        self.w.quiet_until = time.time() + 3

    def reboot(self, s: str) -> None:
        self.count["restart"] += 1
        before = self.now()
        say("DO", what="restart", side=s)
        self.w.quiet_until = time.time() + 900
        U[s].up = False
        self.w.lines.pause = True
        time.sleep(0.3)
        cld.stop(s)
        cld.keep_log(s, "dj")
        time.sleep(3)
        t = time.time()
        start(s)
        U[s].log_at = 0
        watch_items(s)
        self.w.lines.pause = False
        self.recover("restart", time.time(), before, side=s, start_s=round(time.time() - t, 1))

    def stick(self, s: str) -> None:
        """A DJ changes a stick: its tracks are off all decks first."""
        self.count["stick"] += 1
        files = {t.file for t in (STICK_A if VOL[s] == "STICKA" else STICK_B)}
        for n in (1, 2, 3, 4):
            if U[SIDE_OF[n]].get(n, "fn") in files and self.loaded(n):
                if self.playing(n):
                    return
                U[SIDE_OF[n]].js(f"W.P('/Engine/Deck{at(n)}/Unload').state=true;return 'x'")
                self.w.acted[n] = time.time()
        time.sleep(1)
        ok = unplug(s)
        say("DO", what="stick out", side=s, ok=ok)
        time.sleep(self.r.uniform(4, 10))
        plug(s)
        t = time.time()
        say("DO", what="stick in", side=s)
        for u in SIDES:
            while time.time() < t + 40:
                names = U[u].js("var m=Planck.librarianController.browserSourceControllerPtr().connectedSourceModel(),o=[];for(var i=0;i<m.rowCount();i++)for(var r=256;r<272;r++){var v=m.data(m.index(i,0),r);if(v!==undefined)o.push(String(v))}return o.join('|')")
                if VOL[s] in names:
                    say("STICK", side=u, stick=VOL[s], seen_after_s=round(time.time() - t, 1))
                    break
                time.sleep(0.4)
            else:
                self.w.lead("stick: not seen again", side=u, stick=VOL[s])

    # the set

    def play_set(self, minutes: float) -> None:
        end = time.time() + minutes * 60
        live = 0
        while time.time() < end:
            free = [n for n in (1, 2, 3, 4) if not self.playing(n)] or [self.r.choice((1, 2, 3, 4))]
            prefer = [n for n in free if live and SIDE_OF[n] != SIDE_OF[live]] or free
            n = self.r.choice(prefer if self.r.random() < 0.75 else free)
            if self.r.random() < 0.06:
                n = live or n  # a load on the deck that plays
            t, src = self.pick(n, U[SIDE_OF[live]].get(live, "fn") if live else None)
            say("MIX", live=live, next=n, track=t.file, src=src)
            if n in (3, 4) or self.r.random() < 0.3:
                self.layer(SIDE_OF[n])
            if not self.load(n, t, src, "browse"):
                continue
            if self.r.random() < 0.4:
                self.do(n, "cue-set", f"return W.press('/Engine/Deck{at(n)}/Track/QuickCue{self.r.randint(1, 8)}',80)", judge=False)
            if self.r.random() < 0.35:
                self.do(n, "needle", f"W.P('/Engine/Deck{at(n)}/Track/SetSongPosition').value={self.r.uniform(0.02, 0.5):.4f}")
            self.play(n)
            others = [k for k in (1, 2, 3, 4) if k != n and self.playing(k)]
            if others:
                if self.r.random() < 0.65:
                    self.sync(n)
                else:  # by hand: fader to the tempo, then the wheel
                    m, me = U[SIDE_OF[others[0]]].get(others[0], "bpm", 0), U[SIDE_OF[n]].get(n, "ob", 0)
                    if m and me and 0.92 < m / me < 1.08:
                        self.do(n, "fader", f"var r=W.P('/Engine/Deck{at(n)}/SpeedRange'),p=parseFloat(r.string)/100;return W.ramp('/Engine/Deck{at(n)}/Speed',0.5+{m / me - 1}/(2*p),900)", watch=2.5)
                    self.do(n, "jog-bend", f"return W.jog({at(n)},400,{self.r.choice([-60, 60])},false)", watch=2.0)
            for _ in range(self.r.randint(1, 5)):
                if time.time() > end:
                    break
                k = self.r.choice([n, n, *others])
                if self.playing(k):
                    self.embellish(k)
                time.sleep(self.r.uniform(0.2, 2.5))
            if others:
                if self.r.random() < 0.8 and self.playing(n):
                    self.master(n)
                if self.r.random() < 0.6:
                    time.sleep(self.r.uniform(6, 16))  # both run on, nobody touches anything
                if self.r.random() < 0.3 and self.playing(n) and self.playing(others[0]):  # back and forth
                    self.master(others[0])
                    self.master(n)
                for k in others:
                    if self.playing(k):
                        self.pause(k)
                if U[SIDE_OF[n]].get(n, "sy", "Off") not in ("Off", "") and self.r.random() < 0.5:
                    self.sync(n, False)
            live = n
            time.sleep(self.r.uniform(2, 12))
            x = self.r.random()
            if x < self.args.cable:
                self.cable(self.r.choice(["both", "down"]), self.r.choice([3.0, 10.0]))
            elif x < self.args.cable + self.args.restart:
                self.reboot(OTHER[SIDE_OF[live]])
            elif x < self.args.cable + self.args.restart + self.args.stick:
                self.stick(self.r.choice(SIDES))


# ------------------------------------------------------------------------------------------------------------- one thing alone

def only_stream_cue(dj: Dj, w: Watch) -> None:
    """Hot cues on a streamed track: its lane on the other player stays as it is."""
    dj.load(1, STREAMED[0], "STICKA", "browse")
    dj.play(1)
    time.sleep(8)
    first = (U["B"].get(1, "path"), U["B"].since.get((1, "path")))
    for i in (1, 2, 3):
        dj.do(1, "cue-set", f"return W.press('/Engine/Deck{at(1)}/Track/QuickCue{i}',80)", judge=False)
        time.sleep(9)
    now = (U["B"].get(1, "path"), U["B"].since.get((1, "path")))
    changes = [(round((ms - first[1]) / 1000, 1), k, v) for ms, n, k, v in list(U["B"].hist) if n == 1 and k in ("path", "ready", "L", "G") and ms > first[1]]
    say("ONLY", name="stream-cue", same_path=first[0] == now[0], cues=U["A"].get(1, "cues"), shown=U["B"].get(1, "cues"), changes=changes)


def only_eject(dj: Dj, w: Watch) -> None:
    """A track is taken off a deck at different moments of its load: the lane on the other player empties too."""
    def put(t: Track) -> None:
        U["A"].js(f"W.P('/Client/Librarian/AddToDatabaseAndLoadToDeck{at(3)}').url='file:///media/STICKA/{t.file}';return 'x'")

    def lane() -> dict:
        return U["B"].j("var g=function(p){return (root.scTr('/Engine/Deck3'+p)||{})};return JSON.stringify({L:!!g('/Track/SongLoaded').state,G:!!g('/Track/SongLoading').state,"
                        "fn:g('/Track/FileName').string,u1:!!g('/Unload').state,u2:!!g('/Track/Unload').state,at:root.scShadowAt[3]?root.scShadowAt[3].path||'-':null})")

    first, second = STICK_A[1], STICK_A[4]
    for wait in (None, 0.0, 0.3, 0.6, 1.0, 1.5, 2.0, 3.0):
        put(first)
        end = time.time() + 30
        while time.time() < end and not (U["B"].get(3, "ready") and U["B"].holds(3, first)):
            time.sleep(0.1)
        time.sleep(1.5)
        if wait is not None:
            put(second)
            time.sleep(wait)
        before = lane()
        U["A"].js(f"W.P('/Engine/Deck{at(3)}/Unload').state=true;return 'x'")
        t = time.time()
        while time.time() < t + 6 and U["B"].get(3, "L"):
            time.sleep(0.1)
        gone = None if U["B"].get(3, "L") else round(time.time() - t, 1)
        time.sleep(1.5)
        say("EJECT", second_load_s_before=wait, empty_after_s=gone, before=before, after=lane(), a_loaded=U["A"].get(3, "L"))
        if U["A"].get(3, "L"):
            U["A"].js(f"W.P('/Engine/Deck{at(3)}/Unload').state=true;return 'x'")
            time.sleep(2)


def only_stream_lane(dj: Dj, w: Watch) -> None:
    """A track of the DJ's own TIDAL account on A beside a track of B's stick: both lanes on B, with pictures (SHADOW_TWIN_NO_DRAW=0)."""
    U["A"].js("var b=Planck.librarianController.browserSourceControllerPtr(),m=b.connectedSourceModel();return 'x'")
    dj.load(1, STREAMED[0], "STICKA", "browse")
    dj.load(3, STICK_B[0], "RBSTICKB", "browse")
    U["A"].js(f"W.press('/Engine/Deck{at(1)}/Track/QuickCue1',80);W.P('/Engine/Deck{at(1)}/Track/SetSongPosition').value=0.3;return 'x'")
    dj.play(1)
    time.sleep(3)
    U["A"].js(f"return W.press('/Engine/Deck{at(1)}/Track/QuickCue2',80)")
    time.sleep(3)
    for s in ("B", "A"):
        try:
            say("SHOT", side=s, file=str(twin.grab_one(s, "stream-lane")[1]))
        except Exception as e:
            say("SHOT", side=s, error=repr(e)[:200])
    v = U["B"].j("var d=root.scShadowDisplay[1];return JSON.stringify(d?{title:d.title,artist:d.artist,bpm:d.bpm,cur:d.currentBpm,pos:d.positionMs,loading:d.loading,playing:d.playing,cues:d.cues,detail:d.displayDetail,key:d.key,"
                 "service:d.service,keys:Object.keys(d).join()}:null)")
    say("ONLY", name="stream-lane", lane=v, mask=U["B"].js("return root.scShadowEngineMask"))
    rows = []
    for _ in range(20):  # how the lane moves beside its deck
        a, b = U["A"].j(f"var p=W.P('/Engine/Deck{at(1)}/Track/TrackPosition');return JSON.stringify([Date.now(),p.unnormalized/44.1])"), U["B"].j(
            "var d=root.scShadowDisplay[1];return JSON.stringify([Date.now(),d?root.scShadowPosition(d,Date.now()):null])")
        if b[1] is not None:
            rows.append(round(b[1] - a[1] - (b[0] - a[0])))
        time.sleep(0.2)
    say("ONLY", name="stream-lane", lane_minus_deck_ms=rows)
    only_stream_other(dj, w)


def only_stream_other(dj: Dj, w: Watch) -> None:
    """The other way round: B plays it from A's stick, so only A's library has the row of the track that A shows."""
    with ThreadPoolExecutor(1) as pool:
        count = pool.submit(lambda: [asked("B", 30) for _ in range(3)])
        dj.load(2, STREAMED[0], "STICKA", "browse")
        for u in U.values():
            u.js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
        say("SHOT", side="A", analysed=U["B"].get(2, "an"), file=str(twin.grab_one("A", "stream-lane-early")[1]))
        dj.play(2)
        say("ONLY", name="stream-lane", way="B plays from A's stick", asked_each_30_s=count.result())
    say("ONLY", name="stream-lane", way="B plays from A's stick", lane=U["A"].j("var d=root.scShadowDisplay[2];return JSON.stringify(d?{title:d.title,cur:d.currentBpm,pos:Math.round(root.scShadowPosition(d,Date.now())),playing:d.playing,"
                                                                                "loading:d.loading,error:d.error,meta:d.meta?{title:d.meta.title,beats:(d.meta.beats||[]).length}:null}:null)"),
        deck_ms=U["B"].j(f"return Math.round(W.P('/Engine/Deck{at(2)}/Track/TrackPosition').unnormalized/44.1)"), service=ask_deck("A", 2))
    for s in SIDES:
        say("SHOT", side=s, file=str(twin.grab_one(s, "stream-lane-other")[1]))


ASKED = r"""import collections,json,re,socket,sys,time
s=socket.socket(socket.AF_PACKET,socket.SOCK_RAW,socket.ntohs(3));s.settimeout(.5);end=time.time()+float(sys.argv[1]);n=collections.Counter()
while time.time()<end:
    try:b,a=s.recvfrom(65535)
    except socket.timeout:continue
    if a[2]==4 or b[12:14]!=b"\x08\x00" or b[23]!=6 or socket.inet_ntoa(b[26:30])!=sys.argv[2]:continue
    i=14+(b[14]&15)*4;m=re.match(rb"(GET|POST) (/[^? ]*)",b[i+(b[i+12]>>4)*4:])
    if m:n[m[1].decode()+" "+m[2].decode()]+=1
print(json.dumps(n))"""


def asked(side: str, seconds: float) -> dict:
    """What the other player asks this one's service for, by path."""
    ns, ip = twin.SIDE_CFG[side]["netns"], {"A": "192.168.100.1", "B": "192.168.100.2"}[OTHER[side]]
    r = subprocess.run(["ip", "netns", "exec", ns, "python3", "-c", ASKED, str(seconds), ip], capture_output=True, text=True, check=True)
    return dict(sorted(json.loads(r.stdout).items()))


def only_mixed(dj: Dj, w: Watch) -> None:
    """A streamed track without a file on A while B runs another release (DJ_OTHER_B): what B's lane shows and how often it asks.
    First with A's service of this build, then with the other release's on A too, as it is before either is updated."""
    look = ("var a=root.scShadowAt&&root.scShadowAt[1]||null,d=root.scShadowDisplay&&root.scShadowDisplay[1]||null,h=root.scShadowHead&&root.scShadowHead[1]||null,b=function(p){return !!(W.P('/Engine/Deck1'+p)||{}).state};"
            "return JSON.stringify({at:a?{path:a.path,ready:a.ready,loading:a.loading,error:a.error,progress:a.progress}:null,display:d?{title:d.title,loading:d.loading,error:d.error,detail:d.displayDetail,meta:d.meta?{beats:(d.meta.beats||[]).length,detail:d.meta.detail}:null,pos:Math.round(root.scShadowPosition(d,Date.now()))}:null,"
            "head:h?{title:h.title,bpm:h.liveBpm}:null,loaded:b('/Track/SongLoaded'),loading:b('/Track/SongLoading')})")
    U["B"].js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
    for name, suite in (("this build", twin.WORK / "bin/enginex-suite"), ("the other release", suite_of("B"))):
        U["A"].js(f"W.P('/Engine/Deck{at(1)}/Play').state=false;W.P('/Engine/Deck{at(1)}/Unload').state=true;return 'x'")
        shutil.copy2(suite, twin.WORK / "A/tmp/x-suite")
        (twin.WORK / "A/tmp/x-suite").replace(twin.WORK / "A/tmp/shadow-twin-sync")
        clo.restart_stream_sync("A")
        time.sleep(8)
        with ThreadPoolExecutor(1) as pool:  # from before the load on: a copy is asked for at once or never
            count = pool.submit(asked, "A", 60)
            dj.load(1, STREAMED[0], "STICKA", "browse")
            U["A"].js(f"W.P('/Engine/Deck{at(1)}/Track/SetSongPosition').value=0.02;W.P('/Engine/Deck{at(1)}/Play').state=true;return 'x'")
            n = count.result()
        say("ONLY", name="mixed", sender=name, asked_per_minute=n, lane=U["B"].j(look), deck_ms=U["A"].j(f"return Math.round(W.P('/Engine/Deck{at(1)}/Track/TrackPosition').unnormalized/44.1)"),
            service=ask_deck("B", 1))
        try:
            say("SHOT", side="B", file=str(twin.grab_one("B", "mixed-" + name.replace(" ", "-"))[1]))
        except Exception as e:
            say("SHOT", side="B", error=repr(e)[:200])


def ask_deck(side: str, n: int) -> list:
    """What this player's own service tells its screen about a deck."""
    try:
        d = json.loads(subprocess.run(["nsenter", "-t", str(twin.init_pid_of(side)), "-n", "curl", "-s", "-m", "4", "http://127.0.0.1:8080/v1/enginex/shadow"], capture_output=True, text=True).stdout)
        return [x for x in d.get("decks", []) if x.get("deck") == n]
    except Exception as e:
        return [repr(e)[:120]]


def only_late_load(dj: Dj, w: Watch) -> None:
    """The source lets its track go while the other player's Engine is still loading the copy: the lane empties all the same."""
    U["A"].js(f"W.P('/Engine/Deck{at(3)}/Unload').state=true;return 'x'")
    time.sleep(3)
    files = [t for t in LOCAL["B"]]
    stuck = 0
    for i in range(24):
        t = files[i % 2]
        wait = dj.r.uniform(0, 0.6)
        time.sleep(wait)
        t0 = float(U["B"].js(f"root.scTr('/Client/Librarian/AddToDatabaseAndLoadToDeck3').url='file:///data/music/{t.file}';return String(Date.now())"))
        time.sleep(3.0)
        rows = [(round(ms - t0), k, v) for ms, n, k, v in list(U["B"].hist) if n == 3 and k in ("L", "G", "fn") and ms >= t0 - 10]
        left = U["B"].get(3, "L")
        if left:
            stuck += 1
        say("LATE", i=i, left=left, rows=rows, state=U["B"].j("var g=function(p){return (root.scTr('/Engine/Deck3'+p)||{})};return JSON.stringify({L:!!g('/Track/SongLoaded').state,u1:!!g('/Unload').state,"
                                                             "u2:!!g('/Track/Unload').state,at:root.scShadowAt[3]||null})"))
        if left:
            time.sleep(6)
            still = U["B"].get(3, "L")
            say("STUCK", after_s=9, still=still)
            if still:  # what helps: the event let go first?
                U["B"].js("root.scTr('/Engine/Deck3/Track/Unload').state=false;return 'x'")
                time.sleep(2.5)
                say("STUCK", after="Track/Unload let go", still=U["B"].get(3, "L"))
                if U["B"].get(3, "L"):
                    U["B"].js(f"root.scTr('/Client/Librarian/AddToDatabaseAndLoadToDeck3').url='file:///data/music/{files[(i + 1) % 2].file}';return 'x'")
                    time.sleep(3)
                    say("STUCK", after="another load", still=U["B"].get(3, "L"))
    say("ONLY", name="late-load", tries=24, stuck=stuck)


def only_rush(dj: Dj, w: Watch) -> None:
    """New tracks one after the other on both layers, each as soon as the last one is worked out, then both decks emptied: as a
    DJ who looks for a track. The other player's lanes are empty in the end, each time."""
    music, stuck = twin.WORK / "A/data/music", 0
    for r in range(5):
        def deck_run(n: int) -> None:
            for i in range(4):
                f = f"rush-{r}-{n}-{i}.wav"
                shutil.copyfile(twin.WORK / "dj-music/eve-130.wav", music / f)
                U["A"].js(f"W.P('/Client/Librarian/AddToDatabaseAndLoadToDeck{at(n)}').url='file:///data/music/{f}';return 'x'")
                end = time.time() + 20
                while time.time() < end and not (U["A"].get(n, "fn") == f and U["A"].get(n, "an") and not U["A"].get(n, "G")):
                    time.sleep(0.05)
                time.sleep(dj.r.uniform(0, 0.8))
            U["A"].js(f"W.P('/Engine/Deck{at(n)}/Unload').state=true;return 'x'")
        w.acted[1] = w.acted[3] = time.time() + 60
        with ThreadPoolExecutor(2) as pool:
            list(pool.map(deck_run, (1, 3)))
        t = time.time()
        while time.time() < t + 8 and (U["B"].get(1, "L") or U["B"].get(3, "L")):
            time.sleep(0.1)
        left = {n: U["B"].get(n, "fn") for n in (1, 3) if U["B"].get(n, "L")}
        say("RUSH", round=r, empty_after_s=None if left else round(time.time() - t, 1), left=left)
        if left:
            stuck += 1
            for n in left:
                w.dump(f"copy{n}: stuck", n)
        for f in music.glob(f"rush-{r}-*"):
            f.unlink()
    say("ONLY", name="rush", rounds=5, stuck=stuck)


def only_lock(dj: Dj, w: Watch) -> None:
    """Lock Playing Deck on and off: does LOAD from the list replace a song that plays, and how soon after the setting was changed?"""
    P = "Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck')"  # W.P's has no translator: setting its string throws, and the lock stays on
    read = f"var p={P},t=p.translator;return JSON.stringify({{state:p.state,un:p.unnormalized,norm:p.normalized,str:p.string,tstr:t?t.string:null,idx:t?t.index:null}})"
    a, songs, k = U["A"], [t for t in STICK_A if t.file.split("-")[0] in ("ana", "bea", "dan", "fay", "mia", "eve", "gus", "cal")][:4], 0
    say("ONLY", name="lock", at_the_start=a.j(read), songs=[t.file for t in songs])

    def list_load(t: Track, before: str = "", wait: float = 0.0) -> dict:
        b, _ = dj.browse("A", "STICKA")
        song = t.title.partition(" - ")[2]
        row = next(i for i, v in enumerate(b["rows"]) if t.file in v or song in v)
        if before:
            a.js(before + ";return 'x'")
        said = a.j(read)
        time.sleep(wait)
        a.js(f"W.P('/Client/Librarian/{b['who']}/CurrentIndex').unnormalized={row};return 'x'")
        time.sleep(0.15)
        t0 = time.time()
        a.js(f"W.press('/Client/Librarian/LoadToDeck{at(1)}',100);return 'x'")
        while time.time() < t0 + 7 and not (a.holds(1, t) and a.get(1, "L") and not a.get(1, "G")):
            time.sleep(0.05)
        took = a.holds(1, t) and a.get(1, "L")
        r = {"took": bool(took), "s": round(time.time() - t0, 2), "setting": said, "deck_plays": dj.playing(1), "holds": a.get(1, "fn"), "row": row}
        a.js("W.P('/GUI/ShowBrowseView').state=false;return 'x'")
        return r

    w.acted[1] = time.time() + 600
    a.js(f"W.P('/Engine/Deck{at(1)}/Play').state=false")
    say("LOCK", step="deck at rest", **list_load(songs[0]))
    for lock, wait in (("Off", 0.0), ("Off", 2.0), ("On", 2.0), ("Off", 0.0), ("Off", 5.0), ("On", 0.0), ("Off", 1.0)):
        a.js(f"W.P('/Engine/Deck{at(1)}/Play').state=true;return 'x'")
        time.sleep(1.5)
        k += 1
        say("LOCK", step=f"lock {lock}, {wait} s later", plays=dj.playing(1), **list_load(songs[k % len(songs)], P + f".translator.string='{lock}'", wait))
    say("ONLY", name="lock", done=True)


def only_copy_gap(dj: Dj, w: Watch) -> None:
    """A deck of A plays and B shows it. Its lane there has to stay: (1) while A's screen is held up for set times, as by a long
    job on it (GAP_HOLDS, ms), with A's audio playing on; (2) while songs are loaded on A's other deck again and again (GAP_LOADS
    of them, from the stick and, with --stream, from the stand-in for TIDAL). With the loads: GAP_LOAD_HOLD=2500 holds A's screen
    that long at each; GAP_SLOW=3.2 with GAP_SLOWPY=<a script that slows a process's threads> makes A's Engine and service slower;
    GAP_STICK_MS=30 makes every request to A's stick wait. GAP_BOTH=1: B plays too and loads at the same moment as A.
    GAP_BLIPS="down:1,both:3" first takes the link out that long. Last, the other deck is ejected GAP_EJECTS times."""
    a, b = U["A"], U["B"]

    def lane_changes(since_ms: float) -> list:
        """(ms, ready) of B's copy of deck 1, from since_ms on."""
        return [(ms, v) for ms, n, k, v in list(b.hist) if n == 1 and k == "ready" and ms >= since_ms]

    def wait_lane(seconds: float = 40) -> bool:
        end = time.time() + seconds
        while time.time() < end and not (b.get(1, "ready") and dj.playing(1)):
            time.sleep(0.1)
        return bool(b.get(1, "ready"))

    def hold_screen(ms: int) -> float:
        """A's screen does nothing for that long, starting at once; when it began (ms)."""
        return float(a.js("var k=Qt.createQmlObject('import QtQml;Timer{interval:20;running:true;property var cb;onTriggered:{cb();destroy()}}',root);"
                          f"k.cb=function(){{var t=Date.now();while(Date.now()-t<{ms}){{}}}};return String(Date.now()+20)", timeout=60))

    w.acted[1] = w.acted[3] = time.time() + 10 ** 6  # this script judges by itself
    dj.load(1, STICK_A[0], "STICKA", "browse")
    dj.play(1)
    seeked = time.time()
    if not wait_lane():
        say("GAP", failed="no copy of the playing deck")
        return
    time.sleep(2)
    for hold in [int(x) for x in os.environ.get("GAP_HOLDS", "1500,2500,3500,5000,9000").split(",") if x]:
        wait_lane()
        time.sleep(1.5)
        t0 = hold_screen(hold)
        time.sleep(hold / 1000 + 10)
        rows = lane_changes(t0)
        off = [round(ms - t0) for ms, v in rows if not v]
        on = [round(ms - t0) for ms, v in rows if v]
        say("HOLD", screen_held_ms=hold, lane_taken_off_after_ms=off[0] if off else None, back_after_ms=on[0] if off and on else None, deck_plays=dj.playing(1))

    blips = [x.split(":") for x in os.environ.get("GAP_BLIPS", "").split(",") if x]  # "down:1,both:3": the link out that long
    both = bool(os.environ.get("GAP_BOTH"))  # B plays too, and loads on its other deck at the moment A does
    if blips or both:
        w.acted[2] = w.acted[4] = time.time() + 10 ** 6
        dj.load(2, STICK_B[0], "RBSTICKB", "browse")
        dj.play(2)
    for mode, seconds in blips:
        end = time.time() + 40
        while time.time() < end and not (b.get(1, "ready") and a.get(2, "ready")):
            time.sleep(0.1)
        time.sleep(3)
        before = (len(a.stalls), len(b.stalls))
        w.quiet_until = time.time() + 600
        t0 = time.time() * 1000
        cld.link(mode, up=False)
        time.sleep(float(seconds))
        cld.link(mode, up=True)
        time.sleep(14)
        w.quiet_until = 0.0
        out = {}
        for name, u, n in (("a_deck1_on_b", b, 1), ("b_deck2_on_a", a, 2)):
            rows = [(ms, v) for ms, d, k, v in list(u.hist) if d == n and k == "ready" and ms >= t0]
            out[name] = [(round(ms - t0), bool(v)) for ms, v in rows]
        say("BLIP", mode=mode, out_s=float(seconds), lane_changes=out, a_stalls_from_ms=[(round(ms - g - t0), g) for ms, g in a.stalls[before[0]:]],
            b_stalls_from_ms=[(round(ms - g - t0), g) for ms, g in b.stalls[before[1]:]])
    slowers, stop = [], twin.WORK / "out/slow-stop"
    stop.unlink(missing_ok=True)
    if os.environ.get("GAP_SLOW"):
        for pid in (p for s in (SIDES if both else ("A",)) for p in (cld.engine_pid(s), sync_pid(s))):
            if pid:
                slowers.append(subprocess.Popen([sys.executable, os.environ["GAP_SLOWPY"], str(pid), os.environ["GAP_SLOW"], str(stop)]))
        time.sleep(1)
    songs = [t for t in STICK_A[1:] if t.file.split("-")[0] in ("bea", "cat", "dan", "fay", "eve", "hal")]
    taken, taken_b, done, longest = 0, 0, 0, 0
    stick_ms, load_hold = int(os.environ.get("GAP_STICK_MS") or 0), int(os.environ.get("GAP_LOAD_HOLD") or 0)
    if stick_ms:
        stick_delay(stick_ms)
    try:
        for i in range(int(os.environ.get("GAP_LOADS", "20"))):
            if time.time() - seeked > 100 or not dj.playing(1):
                a.js(f"W.P('/Engine/Deck{at(1)}/Track/SetSongPosition').value=0.02;W.P('/Engine/Deck{at(1)}/Play').state=true;return 'x'")
                seeked = time.time()
            if not wait_lane():
                say("GAP", failed="the lane of the playing deck did not come back", load=i)
                break
            t, src = (STREAMED[(i // 3) % 2], "STICKA") if STREAM and i % 3 == 2 else (songs[i % len(songs)], "STICKA")
            if stick_ms:  # a song that was not read for a while: nothing of the stick's files is in memory
                in_ns("A", "sh", "-c", f"find {twin.WORK / 'A/root/media/STICKA'} -type f -exec dd if={{}} iflag=nocache count=0 status=none \\;", check=False)
            stalls_before = len(a.stalls)
            since = float(a.js("return String(Date.now())", timeout=60))
            if both:  # each screen then has its own load and the copy of the other's, as when two DJs load at once
                if not dj.playing(2) or i % 25 == 0:
                    b.js(f"W.P('/Engine/Deck{at(2)}/Track/SetSongPosition').value=0.02;W.P('/Engine/Deck{at(2)}/Play').state=true;return 'x'")
                end = time.time() + 40
                while time.time() < end and not a.get(2, "ready"):
                    time.sleep(0.1)
                theirs = STICK_B[1 + i % (len(STICK_B) - 1)]
                stalls_b = len(b.stalls)
                with ThreadPoolExecutor(2) as pool:
                    list(pool.map(lambda x: dj.load(*x), ((3, t, src, "browse"), (4, theirs, "RBSTICKB", "browse"))))
                time.sleep(1.5)
                gone = [(round(ms - since), bool(v)) for ms, n, k, v in list(a.hist) if n == 2 and k == "ready" and ms >= since]
                if any(not v for _, v in gone):
                    taken_b += 1
                    say("TAKEN-B", load=i, lane_of_b_on_a=gone)
                longest = max([longest, *[g for _, g in b.stalls[stalls_b:]]])
            else:
                dj.load(3, t, src, "browse")
            if load_hold:  # a long job on the screen with the load: GAP_LOAD_HOLD ms
                hold_screen(load_hold)
                time.sleep(load_hold / 1000 + 1)
            time.sleep(1.5)
            done += 1
            stalls = [g for _, g in a.stalls[stalls_before:]]
            longest = max([longest, *stalls])
            rows = lane_changes(since)
            off = [round(ms - since) for ms, v in rows if not v]
            if off:
                taken += 1
                say("TAKEN", load=i, track=t.file, after_ms_from_load_start=off[0], back=[round(ms - since) for ms, v in rows if v][:1], a_stalls_ms=stalls)
            else:
                say("KEPT", load=i, track=t.file, a_stalls_ms=stalls)
    finally:
        if stick_ms:
            stick_delay(0)
        stop.write_text("stop")
        for p in slowers:
            p.wait(timeout=30)
    emptied = []  # a deck that really loses its song: how soon its lane on B is empty
    for i in range(int(os.environ.get("GAP_EJECTS", "5"))):
        dj.load(3, songs[i % len(songs)], "STICKA", "browse")
        time.sleep(1.5)
        t = time.time()
        a.js(f"W.P('/Engine/Deck{at(3)}/Unload').state=true;return 'x'")
        while time.time() < t + 8 and b.get(3, "L"):
            time.sleep(0.05)
        emptied.append(None if b.get(3, "L") else round(time.time() - t, 2))
    say("ONLY", name="copy-gap", loads=done, lane_taken_off=taken, lane_of_b_taken_off=taken_b if both else None, longest_screen_stall_ms=longest, slow=os.environ.get("GAP_SLOW"), stick_ms=stick_ms or None,
        load_hold_ms=load_hold or None, ejected_lane_empty_after_s=emptied)


def only_beats_sync(dj: Dj, w: Watch) -> None:
    """Beat Sync after a loop-roll on deck 3, with a second SYNC cure after a long separation."""
    first, second = STICK_A[0], STICK_A[1]
    rows = []
    for round_no in range(5):
        dj.load(3, first, "STICKA", "browse")
        dj.load(4, second, "STICKA", "browse")
        dj.play(3)
        dj.master(3)
        time.sleep(1.0)
        dj.do(3, "loop-roll", "var v=W.P('/Engine/Deck3/Pads/View'),i=v.entries.findIndex(function(x){return /^(loop ?)?roll/i.test(x)});if(i<0)return 'no roll';v.index=i;return W.press('/Engine/Deck3/Pads/Pad3/Action',1200)", watch=2.0)
        dj.play(4)
        dj.sync(4)
        time.sleep(60.0)
        before = U["B"].j("var a=root.scShadowDisplay&&root.scShadowDisplay[3],b=root.scShadowDisplay&&root.scShadowDisplay[4];return JSON.stringify({a:a?root.scShadowPosition(a,Date.now()):null,b:b?root.scShadowPosition(b,Date.now()):null})")
        dj.sync(4)
        t = time.time()
        time.sleep(2.0)
        after = U["B"].j("var a=root.scShadowDisplay&&root.scShadowDisplay[3],b=root.scShadowDisplay&&root.scShadowDisplay[4];return JSON.stringify({a:a?root.scShadowPosition(a,Date.now()):null,b:b?root.scShadowPosition(b,Date.now()):null})")
        rows.append({"round": round_no, "before": before, "after": after, "cure_s": round(time.time()-t, 1)})
    say("ONLY", name="beats-sync-apart", rounds=5, rows=rows, cure="second SYNC after 60 s")


ONLY = {"beats-sync": only_beats_sync, "lock": only_lock, "stream-cue": only_stream_cue, "eject": only_eject, "late-load": only_late_load, "rush": only_rush, "stream-lane": only_stream_lane, "stream-other": only_stream_other, "mixed": only_mixed,
        "copy-gap": only_copy_gap}


# ------------------------------------------------------------------------------------------------------------------ main

SRC: list = []


STARTING = threading.Lock()


def suite_of(s: str) -> Path:
    """The service a player starts: this build's, or another release's (DJ_OTHER_A / DJ_OTHER_B)."""
    other = os.environ.get("DJ_OTHER_" + s)
    return Path(other) / "enginex-suite" if other else twin.WORK / "bin/enginex-suite"


def start(s: str) -> None:
    """DJ_OTHER_A / DJ_OTHER_B: a folder with another release for that player (rootfs-overlay/etc/enginex, enginex-suite, packs/en)."""
    other = os.environ.get("DJ_OTHER_" + s)
    if STOCK:
        start_stock(s)
    elif other:
        packs, ours, kept = twin.WORK / s / "data/enginex/ui/packs/en", twin.WORK / "bin/enginex-suite", twin.WORK / "bin/enginex-suite.this"
        shutil.rmtree(packs, ignore_errors=True)
        shutil.copytree(Path(other) / "packs/en", packs)
        with STARTING:  # both players start at once, and both take their service from this one place
            ours.rename(kept)
            try:
                shutil.copy2(suite_of(s), ours)
                clo.start_side_custom(s, Path(other), extra_args=f"-extraDriveDir=/media/{VOL[s]}")
            finally:
                kept.replace(ours)
        clo.wait_ui_pack_ready(s, max_wait=300)
    else:
        with STARTING if os.environ.get("DJ_OTHER_" + OTHER[s]) else contextlib.nullcontext():
            clo.start_side_custom(s, SRC[0], extra_args=f"-extraDriveDir=/media/{VOL[s]}")
        clo.wait_ui_pack_ready(s, max_wait=300)
    U[s].start_watch()
    time.sleep(1.0)
    U[s].drain()


PROBE = """import QtQuick
import Planck 1.0
import PlanckGUI 1.0
Item {
    id: root
    property var rtBench: null
    function rtTr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
%s}
"""


def start_stock(s: str) -> None:
    """Engine alone: the pack holds only the probe, and of the hook only what the stand-in sound card needs is on."""
    sdir = twin.WORK / s
    sys.path.insert(0, str(twin.REPO / "tools/ui-mod"))
    import build_packs
    pack = sdir / "data/enginex/ui/packs/en"
    shutil.rmtree(pack.parent, ignore_errors=True)
    probe = (twin.REPO / "tools/az01-packer/ui-monkey-probe.qml").read_text()
    head = "".join(ln + "\n" for ln in probe.splitlines() if ln.startswith(("import ", "pragma ")))
    body = PROBE.split("Item {", 1)[1] % build_packs.DEV_HARNESS.replace("interval: 500", "interval: 100")
    (pack / "Skins/Common/Items").mkdir(parents=True)
    (pack / "Skins/Common/Items/QmlWarnings.qml").write_text(head + "Item {" + body)
    features = re.findall(r'^ *X\([A-Z0-9_]*, "([a-z0-9-]*)"', (twin.REPO / "tools/ui-mod/hook_features.h").read_text(), re.M)
    (sdir / "data/enginex/hook-disable.conf").write_text("".join(f + "\n" for f in features if f not in ("ui-packs", "alsa-timestamp", "src-mode", "dsp-guards")))
    (sdir / "data/enginex/ui/settings.conf").write_text("lang=en\n")
    for f in ("libengine-ui-hook.so",):
        shutil.copy2(SRC[0] / "rootfs-overlay/etc/enginex" / f, sdir / "tmp" / f)
        subprocess.run(twin.ns_chroot_cmd(s, f"cp -f /tmp/{f} /etc/enginex/{f}"), check=True)
    shutil.copy2(twin.WORK / "bin/alsa-null-fixture.so", sdir / "tmp/alsa-null-fixture.so")
    (sdir / "tmp/home").mkdir(parents=True, exist_ok=True)
    (sdir / "tmp/ui-eval.js").write_text("noop\nvoid 0;\n")
    eng = subprocess.Popen(twin.ns_chroot_cmd(s, twin.engine_command(sdir, "", f"-noSplashScreen -extraDriveDir=/media/{VOL[s]}")),
                           stdout=open(sdir / "logs/engine.log", "w"), stderr=subprocess.STDOUT)
    (sdir / "engine.pid").write_text(str(eng.pid))
    end = time.time() + 240
    while time.time() < end:
        try:
            twin.ev(s, "PlanckGUI.views.onBoardingController ? (PlanckGUI.views.onBoardingController.close(), 'closed') : 'none'", name="up", timeout=5)
            break
        except (TimeoutError, RuntimeError):
            if not cld.engine_pid(s):
                raise RuntimeError(f"{s}: the official Engine ended: {cld.log_text(s)[-600:]}")
    time.sleep(6)


def watch_items(s: str) -> None:
    for n in OWN[s]:
        for _ in range(20):
            try:
                U[s].item(n)
                break
            except Exception:  # the lane is not built yet
                time.sleep(0.5)


def bring_up() -> None:
    src, ver = twin.prepare_build_source(ref=None, fetch=False, local=True)
    SRC.append(src)
    twin.cmd_down(argparse.Namespace(clean=False), quiet=True)
    twin.ensure_base_artifacts(src, ver, build_suite=False, build_packs=False, build_hook=False)
    make_music()
    made = twin.WORK / "pristine/STICKA-library.img"
    subprocess.run(["cp", "--sparse=always", str(made if made.is_file() else twin.WORK / "pristine/STICKA.img"), str(twin.WORK / "STICKA.img")], check=True)
    done = twin.WORK / "pristine/RBSTICKB-library.img"
    subprocess.run(["cp", "--sparse=always", str(done if done.is_file() else twin.WORK / "pristine/RBSTICKB.img"), str(twin.WORK / "RBSTICKB.img")], check=True)
    twin.setup_network(delay_ms=float(os.environ.get("PAIR_DELAY", "0.3")), jitter_ms=0.1)
    for s in SIDES:
        for p in (twin.WORK / s / "data").glob("AppDataUser"):  # a fresh player each time
            shutil.rmtree(p, ignore_errors=True)
        shutil.rmtree(twin.WORK / s / "data/enginex", ignore_errors=True)
        twin.write_instance_configs(s, "auto", src, ver)
        twin.start_namespace_holder(s, src)
        if STREAM:
            go_online(s)
        for t in LOCAL[s]:
            shutil.copy2(twin.WORK / "dj-music" / t.file, twin.WORK / s / "data/music" / t.file)
        plug(s)
        if s == "B" and not done.is_file():  # once: the library as the import leaves it, which a deck runs in the background
            r = subprocess.run(twin.ns_chroot_cmd(s, f"GOMAXPROCS=1 /tmp/rb-bridge --import-path /media/{VOL[s]} 2>&1"), capture_output=True, text=True)
            say("IMPORT", rc=r.returncode, end=r.stdout[-300:])
            in_ns(s, "umount", str(twin.WORK / s / "root/media" / VOL[s]))
            plug(s)
            in_ns(s, "umount", str(twin.WORK / s / "root/media" / VOL[s]))
            subprocess.run(["cp", "--sparse=always", str(twin.WORK / "RBSTICKB.img"), str(done)], check=True)
            plug(s)
    twin.both(start)
    for s in SIDES:
        watch_items(s)
    say("UP", commit=ver["commit"], hosts={s: U[s].get(0, "hosts") for s in SIDES})


def prepare_library(w: Watch) -> None:
    """A's stick gets its Engine library, once for all runs: every track but one has been analysed at home."""
    made = twin.WORK / "pristine/STICKA-library.img"
    if made.is_file():
        return
    def work_out(job) -> None:
        deck, tracks = job
        for t in tracks:
            U["A"].js(f"W.P('/Client/Librarian/AddToDatabaseAndLoadToDeck{deck}').url='file:///media/STICKA/{t.file}';return 'x'")
            end = time.time() + 120
            while time.time() < end:
                time.sleep(0.2)
                if U["A"].holds(deck, t) and U["A"].get(deck, "an") and not U["A"].get(deck, "G"):
                    break
            else:
                w.lead("prepare: not analysed", track=t.file)
    known = [t for t in STICK_A[:-1] if t.seconds < 1000]
    with ThreadPoolExecutor(2) as pool:  # Engine runs two analyzers
        list(pool.map(work_out, ((1, known[::2]), (3, known[1::2]))))
    U["A"].js("W.P('/Engine/Deck3/Unload').state=true;return 'x'")
    U["A"].js("W.P('/Engine/Deck1/Unload').state=true;return 'x'")
    time.sleep(3)
    U["A"].up = False
    cld.stop("A")
    in_ns("A", "umount", str(twin.WORK / "A/root/media/STICKA"))
    subprocess.run(["cp", "--sparse=always", str(twin.WORK / "STICKA.img"), str(made)], check=True)
    streamed_rows()
    subprocess.run(["cp", "--sparse=always", str(made), str(twin.WORK / "STICKA.img")], check=True)
    plug("A")
    start("A")
    U["A"].log_at = 0
    watch_items("A")


def main() -> None:
    global LOG
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--minutes", type=float, default=20)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--cable", type=float, default=0.12, help="chance of a cable pull after each mix")
    ap.add_argument("--restart", type=float, default=0.05)
    ap.add_argument("--stick", type=float, default=0.08)
    ap.add_argument("--keep", action="store_true", help="leave the players running")
    ap.add_argument("--long", action="store_true", help="the two-hour track too (its analysis takes minutes)")
    ap.add_argument("--only", choices=tuple(ONLY), help="one thing instead of a set")
    ap.add_argument("--stream", action="store_true", help="streamed tracks too: both players are signed in to a stand-in for TIDAL")
    ap.add_argument("--stock", action="store_true", help="the same set with the official software")
    ap.add_argument("--attach", action="store_true", help="use the players that run")
    args = ap.parse_args()
    if not os.environ.get("SHADOW_TWIN_WORK"):
        raise SystemExit("set SHADOW_TWIN_WORK")
    signal.signal(signal.SIGTERM, lambda *_: (_ for _ in ()).throw(KeyboardInterrupt()))  # stopped from outside: tidy up
    (twin.WORK / "out").mkdir(parents=True, exist_ok=True)
    LOG = open(twin.WORK / "out" / f"dj-{args.seed}-{int(time.time())}.log", "w")
    lines = Lines()
    w = Watch(lines)
    stop = threading.Event()

    def keep_watch():
        last_follow = last_cost = last_air = time.time()
        before = None
        while not stop.is_set():
            time.sleep(0.15)
            try:
                for s in SIDES:
                    if U[s].up:
                        U[s].drain()
                        if not cld.engine_pid(s):
                            U[s].up = False
                            w.lead("ENGINE GONE", side=s, tail=cld.log_text(s)[-1500:])
                        elif not sync_pid(s) and not STOCK:
                            w.rule(f"{s}: stream-sync gone", True, 3.0, tail=(twin.WORK / s / "logs/stream-sync.log").read_text(errors="replace")[-1200:])
                        elif time.time() - U[s].heard > 6 and time.time() > w.quiet_until:
                            w.rule(f"{s}: screen does not answer", True, 0.0, silent_s=round(time.time() - U[s].heard, 1))
                        else:
                            w.rule(f"{s}: screen does not answer", False, 0.0)
                w.words()
                now = time.time()
                if now - last_follow >= 5:
                    last_follow = now
                    w.follow(5)
                    w.logs()
                if now - last_air >= 6:
                    last_air = now
                    w.air(5)
                if now - last_cost >= 60:
                    c = w.cost()
                    if before:
                        dt = now - last_cost
                        out = {}
                        for s in SIDES:
                            x, y = before[s], c[s]
                            out[s] = {k: round((y[k] - x[k]) / dt * (100 if k in ("engine", "sync", "engine_children", "sync_children") else 1 / 1024), 1) for k in y if k in x and not k.endswith(("rss", "syscalls_w"))}
                            out[s]["rss_mb"] = [round(y.get(k, 0) / 1024) for k in ("engine_rss", "sync_rss")]
                            recent = [g for t, g in U[s].gaps if t > (now - dt) * 1000]
                            out[s]["stall_ms"] = max(recent, default=None)
                            out[s]["stalls"] = sum(1 for t, g in U[s].stalls if t > (now - dt) * 1000)
                        say("COST", load=os.getloadavg()[0], **out)
                    before, last_cost = c, now
            except Exception as e:  # the watch goes on
                w.leads["watch error"] += 1
                if w.leads["watch error"] < 5:
                    say("WATCH-ERROR", error=repr(e), at=traceback.format_exc()[-600:])
                time.sleep(1)

    try:
        if args.attach:
            SRC.append(twin.REPO)
            for s in SIDES:
                U[s].log_at = (twin.WORK / s / "logs/engine.log").stat().st_size
                U[s].start_watch()
                watch_items(s)
            time.sleep(1.5)
            for s in SIDES:
                U[s].drain()
        else:
            bring_up()
        threading.Thread(target=keep_watch, daemon=True).start()
        lines.start()
        if not args.attach:
            w.quiet_until = time.time() + 900
            prepare_library(w)
            w.quiet_until = 0.0
        say("SET", seed=args.seed, minutes=args.minutes)
        dj = Dj(random.Random(args.seed), w, args)
        until = time.time() + (0 if args.only else args.minutes * 60)
        if args.only:
            ONLY[args.only](dj, w)
        while time.time() < until:
            try:
                dj.play_set((until - time.time()) / 60)
            except (TimeoutError, OSError, ValueError, RuntimeError, AssertionError) as e:
                say("DJ-ERROR", error=repr(e), at=traceback.format_exc()[-800:])
                for s in SIDES:
                    if not cld.engine_pid(s):
                        dj.reboot(s)
        time.sleep(3)
        report(w, dj)
    finally:
        stop.set()
        lines.stop = True
        if not args.keep:
            for s in SIDES:
                try:
                    unplug(s)
                except Exception:
                    pass
            twin.cmd_down(argparse.Namespace(clean=False), quiet=True)


def report(w: Watch, dj: Dj) -> None:
    say("ACTIONS", **dict(dj.count))
    for n in (1, 2, 3, 4):
        rows = w.steady[n]
        if rows:
            p = sorted(r["p95"] for r in rows)
            say("STEADY", deck=n, windows=len(rows), p95_median=p[len(p) // 2], p95_worst=p[-1])
    by = collections.defaultdict(list)
    for r in w.judged:
        by[r["action"]].append(r)
    for k, v in sorted(by.items()):
        f = sorted(r["lockframe"] for r in v if r.get("lockframe") is not None)
        say("AFTER", action=k, n=len(v), within_a_frame_ms=[f[len(f) // 2], f[-1]] if f else None, never=sum(1 for r in v if r.get("lockframe") is None and (r.get("n") or 0) > 20),
            longest_off_ms=max((r.get("longest_ms") or 0 for r in v), default=None))
    ok = [r for r in w.loads if r.get("copy_ready_ms")]
    for name, sel in (("own stick", lambda r: r["own_stick"]), ("other's stick", lambda r: r["src"] != "local" and not r["own_stick"]), ("inside", lambda r: r["src"] == "local")):
        v = [r for r in ok if sel(r)]
        if v:
            med = {k: sorted(r[k] for r in v if r.get(k) is not None) for k in ("own_loaded_ms", "copy_title_ms", "copy_ready_ms")}
            say("LOADS", kind=name, n=len(v), **{k: [x[len(x) // 2], x[-1]] for k, x in med.items() if x})
    say("JOBS", **{f"{s}:{t}": c for (s, t), c in w.jobs.items()})
    say("LEADS", **dict(w.leads))


if __name__ == "__main__":
    main()
