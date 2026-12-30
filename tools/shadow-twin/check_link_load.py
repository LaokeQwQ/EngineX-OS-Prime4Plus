#!/usr/bin/env python3
"""link-load.py NAME...  (P0-7) player B loads the songs of a rekordbox stick in player A over the cable; the stick has the given name on the network
("CARD (USB 2)" as on a real unit, "CARD" as in the sandboxes until now). For each song: seconds until it is there and ready, did rekordbox's own data
come, did Engine read the song over the network for an analysis of its own? A pair that is up (check_eject.py --up --pair --card rekordbox)."""
import argparse, json, os, re, subprocess, sys, time, urllib.parse
T = os.getcwd()
sys.path[:0] = [T + "/tools/shadow-twin", T + "/tools/az01-packer"]
import check_eject as ce
from check_eject import twin, SIDE, VOLUME, wait_for, browse_rows, squeeze
from pathlib import Path
a = argparse.Namespace(card="rekordbox", fs="exfat", demo="", drive=[], stock="", seconds=150.0, states="idle", engine_env="", pair=True, same_name=False, mount_hook="", attach=True, restart=False)
b = ce.Eject(a); b.build = twin.prepare_build_source(local=True)
b.songs = b.songs_of_card()
LIMIT = int(os.environ.get('SONGS', '8'))
MODEL = "Planck.librarianController.browserSourceControllerPtr().connectedSourceModel()"
def drives(side):
    got = twin.evj(side, "(() => { const m = %s, out = []; for (let i = 0; i < m.rowCount(); i++) out.push(escape(String(m.data(m.index(i, 0), 257)))); return JSON.stringify(out) })()" % MODEL)
    return [(i, urllib.parse.unquote(v)) for i, v in enumerate(got) if "CARD" in v]
def log(side): return (twin.WORK / side / "logs/engine.log").read_text(errors="replace")
def deck(n=2):
    return twin.evj("B", "(() => { const t = p => root.rtTr('/Engine/Deck%d/' + p) || {}; return JSON.stringify([!!t('Track/SongLoaded').state, !!t('Track/SongAnalyzed').state, String(t('Track/FileName').string || ''), t('OriginalBPM').unnormalized || 0]) })()" % n)
for name in sys.argv[1:]:
    try: b.tell("pull")
    except subprocess.CalledProcessError: pass
    wait_for(lambda: not drives("B"), timeout=20, interval=0.4, label="gone on B")
    # The previous sandbox is torn down by the bench before the next card is attached.
    time.sleep(0.5)
    os.environ["EJECT_LABEL"] = name
    b.make_card(); b.service(twin.WORK / "drives" / f"{VOLUME}.img"); b.tell("plug")
    wait_for(lambda: drives("B"), timeout=40, interval=0.4, label="on B"); time.sleep(4)
    i, path = drives("B")[0]
    twin.ev("B", "const b = Planck.librarianController.browserSourceControllerPtr(); b.select(b.connectedSourceModel().index(%d, 0)); root.rtTr('/GUI/ShowBrowseView').state = true; 'x'" % i)
    shown = wait_for(lambda: (r := browse_rows("B")) and r["n"] >= len(b.songs) and r, timeout=40, interval=0.4, label="the songs on B")
    print("== on the network:", path.split("/", 3)[-1], flush=True)
    own = came = 0
    for title, file in b.songs[:LIMIT]:
        fn = Path(file).name
        at = next(r["i"] for r in shown["rows"] if any(squeeze(v.partition(":")[2]) == squeeze(title[:40]) for v in r["vals"]))
        before = len(log("B")); t0 = time.time()
        twin.ev("B", "root.rtTr('/Engine/Deck2/Play').state = false; root.rtTr('/GUI/ShowBrowseView').state = true; root.rtTr('/Client/Librarian/%s/CurrentIndex').unnormalized = %d; 'at'" % (shown["who"], at))
        time.sleep(0.2)
        twin.ev("B", ce.PRESS % "/Client/Librarian/LoadToDeck2")
        try:
            d = wait_for(lambda: (d := deck()) and d[0] and squeeze(d[2]) == squeeze(fn) and d, timeout=60, interval=0.2, label="loaded"); t1 = round(time.time() - t0, 1)
            d = wait_for(lambda: (d := deck()) and d[1] and d, timeout=90, interval=0.2, label="ready"); t2 = round(time.time() - t0, 1)
        except AssertionError as e: print("  ", title, "FAIL", str(e)[:80], flush=True); continue
        time.sleep(3)
        new = log("B")[before:]
        ana = re.findall(r'Analyzed "%s" in ([\d.]+)' % re.escape(fn), new)
        wave = re.findall(r"(rekordbox waveform[^\n]*?blocks)", new); no = re.findall(r"(ondemand fetch failed|did not come[^\n]{0,40})", new)
        own += bool(ana); came += any(len(set(re.findall(r'(\d+) of (\d+) blocks', w)[0])) == 1 for w in wave)  # all of its blocks, not merely a line that says how many
        print("   %-6s loaded %4.1f s, ready %4.1f s, %6.2f BPM | %s | own analysis over the network: %s %s" % (title, t1, t2, d[3], wave[-1] if wave else "no waveform of rekordbox's", ana or "none", no[:1] or ""), flush=True)
    print("== %s: %d of %d songs came with rekordbox's waveform, %d were analysed anew over the network" % (name, came, min(LIMIT, len(b.songs)), own), flush=True)
