#!/usr/bin/env python3
"""A playing deck keeps its song when a finger slips in the streaming downloads (#536), in the real Engine of any model.

    SHADOW_TWIN_WORK=<fresh> SHADOW_TWIN_BOARD=JP24 enginex-run sandbox -- python3 tools/shadow-twin/check_locked_deck.py

Two songs lie in the unit's download folder, the page "Offline Library" is opened, and its own buttons are pressed: with "Lock Playing
Deck" on a playing deck keeps its song and the stock hint appears, a deck at rest takes the new one, a tap on a row never takes a
playing deck, and with the lock off the button does what LOAD does. One JSON line a step; exit code 1 when a playing song was lost.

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
    print(json.dumps({"engine": twin.BOARD, "decks": jsj("root.scDeckList()"), "tracks": jsj("bv.scOfflineTracks.map(function(t){return t.path})")}), flush=True)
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
    log = b.engine_log()
    step("no script error of the page", "scOffline" not in "\n".join(l for l in log.splitlines() if "Error" in l), errors=[l[:200] for l in log.splitlines() if "scOffline" in l and "Error" in l][:3])
finally:
    if not os.environ.get("KEEP"):
        b.stop()
        twin.cmd_down(Namespace(), quiet=True)
sys.exit(1 if bad else 0)
