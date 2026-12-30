#!/usr/bin/env python3
"""A playing deck keeps its song when a finger slips in the streaming downloads (#536), in the real Engine of any model.

    SHADOW_TWIN_WORK=<fresh> SHADOW_TWIN_BOARD=JP24 enginex-run sandbox -- python3 tools/shadow-twin/check_locked_deck.py

Two songs lie in the unit's download folder, the page "Offline Library" is opened, and its own buttons are pressed: with "Lock Playing
Deck" on a playing deck keeps its song and the stock hint appears, a deck at rest takes the new one, a tap on a row never takes a
playing deck, and with the lock off the button does what LOAD does. Then the last second (LAST=0 leaves it out): deck 1 is stopped, the page
gets the tap, and PLAY comes 20 to 1000 ms after our command. As long as Engine still imports the file (as from a slow stick, slow_import_fixture.c)
the song that was started stays; loads of the DJ's own, and one onto a deck that played at the tap with the lock off, go on as ever.
One JSON line a step; exit code 1 when a playing song was lost.

    ONLY_LAST=1                   the last second alone
    LOOK=1                        the hint in three languages: geometry, and pictures in <work>/A/tmp (a board that draws, JP07)
    ONLY_START=1 KEEP=1           start the unit and leave it up; then, with ATTACH=1 KEEP=1:
    EVAL='JSON.stringify(...)'    one question to the running screen: bv is the browser, qFind / qAll walk the items
"""
import json, os, sys, time
from argparse import Namespace
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
import twin
from check_link_ondemand import make_click_wav, wait_for
from check_rb_no_reanalysis import SIDE, Bench

SONGS = {"beatport-101.wav": 128.0, "beatport-102.wav": 124.0}
DELAYS = (20, 50, 200, 500, 1000)
RUN = int(time.time()) % 100000 # new names every time: a song Engine knows from an earlier run is not imported again
LAST = {**{f"beatport-{RUN}2{i}-slow1500.wav": 120.0 + i for i in range(9)}, **{f"beatport-{RUN}3{i}.wav": 100.0 + i for i in range(len(DELAYS))}}
# In Engine: PLAY so long after the command that reaches Engine's load property, and what the deck shows from then on.
WATCH = r"""import QtQuick 2.12
QtObject {
 id: lw
 property var rec: []
 property real t0: 0
 property int delay: -1
 property bool armed: false
 property var page: null
 function tr(p) { return Planck.getProperty(p).translator }
 function add(n, v) { var a = rec; a.push([Date.now() - t0, n, v === undefined ? "" : String(v)]); rec = a }
 function arm(ms) { rec = []; delay = ms; armed = true }
 function said() { if (!armed) return; armed = false; t0 = Date.now(); add("command"); if (delay >= 0) { play.interval = Math.max(1, delay); play.restart() } }
 property Timer play: Timer { onTriggered: { lw.add("PLAY"); lw.tr("/Engine/Deck1/Play").state = true } }
 property Connections a: Connections { target: lw.tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1"); function onUrlChanged() { lw.said() } }
 property Connections b: Connections { target: lw.tr("/Engine/Deck1/PlayState"); function onStateChanged() { lw.add("PlayState", target.state) } }
 property Connections c: Connections { target: lw.tr("/Engine/Deck1/Track/SongLoading"); function onStateChanged() { lw.add("SongLoading", target.state) } }
 property Connections d: Connections { target: lw.tr("/Engine/Deck1/Track/SongLoaded"); function onStateChanged() { lw.add("SongLoaded", target.state) } }
 property Connections e: Connections { target: lw.tr("/Engine/Deck1/NeedleDropSafetyHint"); function onStateChanged() { lw.add("hint", target.state) } }
 property Connections f: Connections { target: lw.page; function onScOfflineToastChanged() { if (target.scOfflineToast) lw.add("page", target.scOfflineToast.replace(/ /g, "_")) } }
}"""
FIND = """var qFind=function(o,t){if(!o)return null;if(t(o))return o;var c=o.children||[];for(var i=0;i<c.length;i++){var r=qFind(c[i],t);if(r)return r}return null};
var qAll=function(o,t,out){if(!o)return out;if(t(o))out.push(o);var c=o.children||[];for(var i=0;i<c.length;i++)qAll(c[i],t,out);return out};
var qTop=root;while(qTop.parent)qTop=qTop.parent;var bv=qFind(qTop,function(o){return typeof o.scOfflineLoadToDeck==='function'});"""


def js(code): return twin.ev(SIDE, FIND + code)
def jsj(expr): return twin.evj(SIDE, FIND + f"JSON.stringify({expr})")
def deck(d): return jsj(f"[!!root.rtTr('/Engine/Deck{d}/PlayState').state, !!root.rtTr('/Engine/Deck{d}/Track/SongLoaded').state, String(root.rtTr('/Engine/Deck{d}/Track/FileName').string)]")
def song(d): return deck(d)[2]


def press(row, what):
    """A click on the row's own button (D1..D4) or on the row itself, through the MouseArea a finger hits."""
    js("root.rtTr('/GUI/ShowBrowseView').state=true;'open'") # Engine closes the browser after a load
    wait_for(lambda: jsj("bv.visible&&bv.scOfflineTracks.length>1"), timeout=10, interval=0.3, label="the page on the screen")
    return js(f"""var rows=qAll(qTop,function(o){{return o.trackItem!==undefined&&o.deckIds!==undefined&&o.visible}},[]);
var r=rows.filter(function(x){{return String(x.trackItem.path).indexOf('{row}')>=0}})[0];
if(!r)'no row of '+rows.length;else{{var a=qAll(r,function(o){{return typeof o.clicked==='function'&&o.pressed!==undefined}},[]);
var w={json.dumps(what)};var hit=a.filter(function(m){{if(w==='row')return m.parent===r;return m.parent&&m.parent!==r&&qAll(m.parent,function(t){{return t.text===w}},[]).length>0}})[0];
if(!hit)'no area '+w+' of '+a.length;else{{hit.clicked(null);'pressed '+w}}}}""")


WATCHER = "var lw=null;for(var li=0;li<root.data.length;li++)if(root.data[li]&&root.data[li].objectName==='lastSecond')lw=root.data[li];"
def watch(code): return js(WATCHER + code)


def put(name, play=False):
    """Deck 1 holds this song, stopped or playing."""
    js("root.rtTr('/Engine/Deck1/Play').state=false;Planck.getProperty('/Client/Librarian/AddToDatabaseAndLoadToDeck1').translator.url='file:///data/enginex/Stream/" + name + "';'put'")
    wait_for(lambda: deck(1)[1:] == [True, name] and not jsj("!!root.rtTr('/Engine/Deck1/Track/SongLoading').state"), timeout=30, interval=0.3, label=f"{name} on deck 1")
    time.sleep(0.6)
    if play:
        js("root.rtTr('/Engine/Deck1/Play').state=true;'play'")
        wait_for(lambda: deck(1)[0], timeout=10, interval=0.2, label="deck 1 plays")


def last(name, delay, how, wait=3.0):
    """The load of `name` onto deck 1 (how: JavaScript), PLAY `delay` ms after its command. -> what the deck showed, by name, and how it ended."""
    watch(f"lw.arm({delay});{how};'load'")
    wait_for(lambda: watch("String(!lw.armed)") == "true", timeout=20, interval=0.2, label="our command")
    time.sleep(wait + max(delay, 0) / 1000)
    first = {}
    for at, what, value in twin.evj(SIDE, FIND + WATCHER + "JSON.stringify(lw.rec)"): # a long line is broken at a blank: no value has one
        first.setdefault(what + ("=" + value if value else ""), round(at))
    return first, deck(1)


def last_second():
    watch(f"if(!lw){{lw=Qt.createQmlObject({json.dumps(WATCH)},root,'lastSecond');lw.objectName='lastSecond';root.data.push(lw)}}lw.page=bv;'watching'")
    lock = lambda on: js(f"Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string='{'On' if on else 'Off'}';'lock'")
    def tap(name): # what a tap on D1 calls
        return ("Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string=CollectionCategoryOfflineLibrary;root.rtTr('/GUI/ShowBrowseView').state=true;"
                f"bv.scOfflineLoadToDeck(1,bv.scOfflineTracks.filter(function(t){{return String(t.path).indexOf('{name}')>=0}})[0])")
    slow = iter(n for n in LAST if "slow" in n)
    lock(True)
    for ms in DELAYS:
        name = next(slow); put("beatport-101.wav")
        t, d = last(name, ms, tap(name))
        step(f"slow stick, PLAY {ms} ms after our command", d == [True, True, "beatport-101.wav"] and "SongLoading=true" not in t and "hint=true" in t and "hint=false" in t and "page=Pause_playback_to_enable" in t,
             deck1=d, events=t)
    for ms, name in zip(DELAYS, (n for n in LAST if "slow" not in n)): # whichever comes first
        put("beatport-101.wav")
        t, d = last(name, ms, tap(name), 4.0)
        kept = "SongLoading=true" not in t
        step(f"fast storage, PLAY {ms} ms after our command", d[1] and d[2] == ("beatport-101.wav" if kept else name) and kept == ("hint=true" in t) and (not kept or d[0]),
             kept=kept, landed=t.get("SongLoading=true"), play=t.get("PLAY"), deck1=d)
    name = next(slow); put("beatport-101.wav")
    t, d = last(name, -1, tap(name))
    step("nobody presses PLAY: the song is loaded", d == [False, True, name] and "hint=true" not in t, deck1=d, uri=jsj("String(root.rtTr('/Engine/Deck1/Track/TrackUri').string)"))
    name = next(slow); put("beatport-101.wav")
    t, d = last(name, 200, "Planck.getProperty('/Client/Librarian/AddToDatabaseAndLoadToDeck1').translator.url='file:///data/enginex/Stream/" + name + "'")
    step("the same file without our number (a drop on the deck): Engine's own business", d[2] == name, deck1=d)
    name = next(slow); put("beatport-101.wav")
    js("root.scRemoteBusy(1);'look'"); time.sleep(2) # a deck it has never looked at counts as moving for 1.5 s
    t, d = last(name, 200, "root.scRemoteUpdates=[];root.scRemoteActive=null;root.scRemoteExecute({id:'late',deck:1,file:'/data/enginex/Stream/" + name + "',path:'enginex/Stream/" + name + "'})")
    said = jsj("[root.scRemoteActive,root.scRemoteUpdates.concat(root.scRemoteSent)]")
    step("Remote Load, PLAY 200 ms after the command", d == [True, True, "beatport-101.wav"] and said == [None, [{"id": "late", "status": "rejected", "reason": "deck playing"}]], deck1=d, said=said, events=t)
    lock(False)
    name = next(slow); put("beatport-101.wav", play=True)
    t, d = last(name, -1, tap(name))
    step("lock off, the deck played at the tap: replaced, as with LOAD", d[2] == name and "hint=true" not in t, deck1=d, events=t)


b = Bench(Namespace(style="3band", engine_env=""))
if not os.environ.get("ATTACH"):
    b.build = twin.prepare_build_source(local=True)
    twin.ensure_base_artifacts(*b.build, build_suite=True, build_packs=True, build_hook=True)
    twin.setup_network()
    twin.write_instance_configs(SIDE, "auto", *b.build)
    twin.start_namespace_holder(SIDE, b.build[0])
    stream = twin.WORK / SIDE / "data/enginex/Stream"
    stream.mkdir(parents=True, exist_ok=True)
    for name, bpm in SONGS.items():
        make_click_wav(stream / name, 240.0, bpm)
    for old in (p for p in stream.glob("beatport-*.wav") if p.name not in SONGS):
        old.unlink()
    for name, bpm in LAST.items():
        make_click_wav(stream / name, 20.0, bpm)
    twin.sh(f'{twin.CC} -O2 -shared -fPIC -Wall -Wextra "{twin.HERE}/slow_import_fixture.c" -o "{twin.WORK}/bin/slow-import-fixture.so" -ldl')
os.environ["SHADOW_TWIN_PRELOAD"] = f"{twin.WORK}/bin/slow-import-fixture.so"
if os.environ.get("EVAL"): # one question to the running software
    print(twin.evj(SIDE, FIND + os.environ["EVAL"])); sys.exit(0)
bad = []


def step(name, ok, **more):
    print(json.dumps({"step": name, "ok": bool(ok), **more}), flush=True)
    if not ok:
        bad.append(name)


try:
    if not os.environ.get("ATTACH"):
        b.start([])
    if os.environ.get("LOOK"): # the hint on the page, in three languages: geometry and a picture
        js("Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string=CollectionCategoryOfflineLibrary;'open'")
        wait_for(lambda: jsj("bv?bv.scOfflineTracks.length:-1") >= 2, timeout=40, interval=0.5, label="two songs in the downloads")
        for lang in ("es", "en", "zh-Hans"):
            js(f"root.scCall('lang={lang}');'lang'"); time.sleep(7)
            js("root.rtTr('/GUI/ShowBrowseView').state=true;bv.scOfflineShowToast(root.scT('Pause playback to enable'));'hint'"); time.sleep(0.5)
            print(json.dumps({"lang": lang, "hint": jsj("bv.scOfflineToast"), "header": jsj("""(function(){var p=qAll(bv,function(o){return o.text===bv.scOfflineToast},[])[0].parent,r=p.parent;
return [Math.round(r.width),(r.children||[]).map(function(c){return [Math.round(c.x),Math.round(c.width),Math.round(c.height),c.visible]})]})()""")}, ensure_ascii=False), flush=True)
            target = twin.WORK / SIDE / f"tmp/hint-{lang}.png"
            js(f"(root.parent||root).grabToImage(function(r){{r.saveToFile('/tmp/hint-{lang}.png')}});'grab'")
            wait_for(lambda: target.is_file() and target.read_bytes()[-8:] == b"IEND\xaeB`\x82", timeout=15, interval=0.2, label="the picture")
        os._exit(0)
    if os.environ.get("ONLY_START"):
        print("started"); os._exit(0)
    js("Planck.getProperty('/Client/Librarian/CollectionCategories').translator.string=CollectionCategoryOfflineLibrary;root.rtTr('/GUI/ShowBrowseView').state=true;'open'")
    wait_for(lambda: jsj("bv?bv.scOfflineTracks.length:-1") >= 2, timeout=40, interval=0.5, label="two songs in the downloads")
    js("for(var n=1;n<=4;n++)root.rtTr('/Engine/Deck'+n+'/Play').state=false;Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string='Off';'rest'")
    print(json.dumps({"engine": twin.BOARD, "decks": jsj("root.scDeckList()"), "tracks": jsj("bv.scOfflineTracks.length")}), flush=True)
    if os.environ.get("ONLY_LAST"):
        last_second()
        raise SystemExit
    said = press("beatport-101", "D1")
    wait_for(lambda: deck(1)[1] and song(1) == "beatport-101.wav", timeout=40, interval=0.4, label="song 101 on deck 1")
    js("root.rtTr('/Engine/Deck1/Play').state=true;'play'")
    wait_for(lambda: deck(1)[0], timeout=10, interval=0.2, label="deck 1 plays")
    js("Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string='On';'lock'")
    time.sleep(1)
    lock = jsj("Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string")
    said = press("beatport-102", "D1")
    time.sleep(0.4)
    toast = jsj("bv.scOfflineToast")
    time.sleep(5)
    now = deck(1)
    step("lock on, deck 1 plays 101, tap on D1 of 102", now[0] and song(1) == "beatport-101.wav", tap=said, lock=lock, deck1=now, toast=toast)
    if song(1) == "beatport-101.wav" and now[0]:
        said = press("beatport-102", "D2")
        time.sleep(5)
        step("tap on D2: a deck at rest takes it", song(2) == "beatport-102.wav" and song(1) == "beatport-101.wav", tap=said, deck1=deck(1), deck2=deck(2), toast=jsj("bv.scOfflineToast"))
    else: # lost: put 101 back and play it, for the next step
        press("beatport-101", "D1"); time.sleep(5); js("root.rtTr('/Engine/Deck1/Play').state=true;'play'"); time.sleep(1)
    said = press("beatport-102", "row")
    time.sleep(5)
    step("a tap on the row of 102 while deck 1 plays", song(1) == "beatport-101.wav" and deck(1)[0], tap=said, deck1=deck(1), deck2=deck(2), toast=jsj("bv.scOfflineToast"))
    js("Planck.getProperty('/Client/Preferences/Profile/Application/LockPlayingDeck').translator.string='Off';'unlock'")
    time.sleep(1)
    if song(1) == "beatport-101.wav":
        said = press("beatport-102", "D1")
        time.sleep(6)
        step("lock off: D1 replaces the song, as LOAD does", song(1) == "beatport-102.wav", tap=said, deck1=deck(1))
    if os.environ.get("LAST") != "0":
        last_second()
    log = b.engine_log()
    step("no script error of the page", "scOffline" not in "\n".join(l for l in log.splitlines() if "Error" in l), errors=[l[:200] for l in log.splitlines() if "scOffline" in l and "Error" in l][:3])
except SystemExit:
    pass
finally:
    if not os.environ.get("KEEP"):
        b.stop()
        twin.cmd_down(Namespace(), quiet=True)
sys.exit(1 if bad else 0)
