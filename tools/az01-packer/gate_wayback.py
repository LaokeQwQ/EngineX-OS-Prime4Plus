"""Seed and compare only the private files of a release gate."""
import array
import hashlib
import json
import os
import re
import socket
import sqlite3
import sys
import zlib
from pathlib import Path

NEW = {"playlist_buttons": "1", "show_stems_source": "0", "auto_mix_style": "light", "auto_mix_range": "50"}
SHARED = {"auto_mix": "1", "auto_mix_bars": "8", "stems_eq_past": "only",
          "eq_mode_badges": "1", "stems_home": "enginex", "stems_computers": "all"}
OWN = "AppDataUser/AIR Music Technology/Engine/Engine Library"
DB = "Database2/m.db"
SONG = "enginex/Stream/Stems/gate-451/Gate Artist - Gate Import.wav"


def settings(path):
    values = {}
    for line in path.read_text().splitlines():
        if not line or line.startswith("#"):
            continue
        k, eq, v = line.partition("=")
        if not k or not eq or k in values:
            raise ValueError("malformed or repeated setting " + k)
        values[k] = v
    return values


def compare(expected, path):
    got = settings(path)
    changed = sorted(k for k in expected if got.get(k) != expected[k])
    if changed:
        raise ValueError("changed or missing " + ", ".join(changed))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def library(drive):
    with sqlite3.connect((drive / "Engine Library" / DB).as_uri() + "?mode=ro", uri=True) as db:
        if db.execute("pragma quick_check").fetchall() != [("ok",)]:
            raise ValueError("library integrity")
        return {name: db.execute(sql + " order by 1").fetchall() for name, sql in {
            "songs": "select id, path, title, artist, bpm, key from Track",
            "stars": "select id, rating from Track",
            "cues": "select trackId, hex(quickCues) from PerformanceData",
            "loops": "select trackId, hex(loops), activeOnLoadLoops from PerformanceData",
            "playlists": "select id, title, parentListId, nextListId from Playlist",
            "members": "select id, listId, trackId, databaseUuid, nextEntityId from PlaylistEntity"
        }.items()}


def row_difference(want, got):
    before = {r[0]: list(r) for r in want}
    after = {r[0]: list(r) for r in got}
    if len(before) != len(want) or len(after) != len(got):
        raise ValueError("duplicate library id")
    return sorted(k for k in before.keys() | after.keys() if before.get(k) != after.get(k))


def prepare(w, data):
    cfg = data / "enginex/ui/settings.conf"
    wanted = {**settings(cfg), **SHARED, **NEW}
    cfg.write_text("".join(f"{k}={v}\n" for k, v in wanted.items()))
    (w / "expected.json").write_text(json.dumps(wanted))
    # Only leave changes the probe without changing pack versions.
    (cfg.parent / "qml-cache/.warm").unlink(missing_ok=True)
    with sqlite3.connect((data / OWN / DB).as_uri() + "?mode=rw", uri=True) as db:
        [(track,)] = db.execute("select id from Track where path like ?", ("%/" + SONG,)).fetchall()
        (w / "stream-id").write_text(str(track))
        db.execute("insert or ignore into PerformanceData(trackId) values(?)", (track,))
        db.execute("update PerformanceData set quickCues=? where trackId=?", ((w / "cue.bin").read_bytes(), track))
    (w / "library.json").write_text(json.dumps(library(w / "drive")))
    (w / "login.digest").write_text(digest(data / "enginex/state/access-token"))


def splash(run):
    """Drain display commands in the private AZ04 /run until the boot ends."""
    with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as server:
        # The host work path can exceed the Linux socket path limit.
        os.chdir(run)
        server.bind("az0x-splash-control")
        server.listen()
        while True:
            conn, _ = server.accept()
            with conn:
                while packet := conn.recv(4096):
                    print(f"splash received {len(packet)} bytes", flush=True)


def audio(w, path, phase):
    # The ALSA fixture writes signed 32-bit samples. Require sustained output,
    # not a single nonzero sample at startup.
    peak = loud = 0
    with path.open("rb") as fp:
        while block := fp.read(256 * 1024):
            samples = array.array("i", block)
            high = max(map(abs, samples))
            peak = max(peak, high)
            if high > 2**20:
                loud += sum(abs(s) > 2**20 for s in samples)
    record(w, phase, loud > 1000, f"PCM peak={peak} samples_above_-66dB={loud}")


def record(w, phase, ok, what):
    line = ("PASS" if ok else "FAIL") + f" {phase}: {what}"
    print(line, flush=True)
    with (w / "results.txt").open("a") as out:
        print(line, file=out)


def errors(log):
    pattern = (r"Type \w+ unavailable|PropertyChanges does not support creating|state-specific objects|"
               r"is not a type|is not installed|Cannot assign to non-existent|Expected token|Syntax error|"
               r"QQmlComponent: Component is not ready|failed to load component|possible QQuickItem::polish|"
               r"called polish\(\) inside updatePolish|ReferenceError:|TypeError:|SyntaxError:")
    return set(re.findall(r"(?:\S+\.qml:\d+:\s*)?(?:" + pattern + r")[^\n]*", log))


def check_boot(w, phase, data):
    def check(ok, what):
        record(w, phase, ok, what)

    back = phase == "back"
    version = os.environ["OLDV" if back else "NEWV"]
    tag = "v5.4.0.5-r10" if back else os.environ["RELTAG"]
    rev = tag.removeprefix("v" + version).lstrip("-")
    d = data / "enginex"
    root = d / "bundle" if (d / "bundle").is_dir() else w / ("old" if back else "new") / "etc/enginex"
    installed = (d / "version.txt").read_text().strip()
    actual = (root / "release-tag").read_text().strip()
    check((installed, actual) == (version, tag), f"installed {installed} tag {actual}")
    ui = json.loads((w / f"{phase}-ui.json").read_text())
    check(ui.get("version") == version and ui.get("release", "") == rev,
          f"console version={ui.get('version')} release={ui.get('release', '')}")
    # Check what the version actually read as well as the bytes on disk.
    expected = {"autoMix": True, "autoMixBars": "8", "eqModeBadges": True, "stemsHome": "enginex",
                "stemsEqPast": "only", "stemsComputers": "all", "upfaderEcho": True}
    if not back:
        newer = dict(playlistButtons=True, showStemsSource=False, autoMixStyle="light", autoMixRange="50")
        # Candidate 1 has none of these controls. Report that explicitly and
        # still require every key on disk. Compare every field the UI offered.
        first = json.loads((w / "leave-ui.json").read_text())
        for key, value in newer.items():
            if key in first or key in ui:
                expected[key] = value
            else:
                print(f"INFO {phase}: {key} unavailable in UI, disk check only")
    for key, value in expected.items():
        check(ui.get(key) == value, f"UI {key}={ui.get(key)}")
    log = (w / f"{phase}-engine.log").read_text(errors="replace")
    reference = (w / ("old-engine.log" if back else "boot2-engine.log")).read_text(errors="replace")
    about = re.findall(r"WAY About\|([^|]*)\|", log)
    expect = ("EngineX OS " + version + " " + rev).rstrip()
    check(any(v == expect or v.startswith(expect + " ·") for v in about), f"About {about}")
    count = log.count("engine-ui-hook: applied 0x")
    baseline = reference.count("engine-ui-hook: applied 0x")
    check(count == baseline > 0, f"hook patches {count} baseline {baseline}")
    added = sorted(errors(log) - errors(reference))
    check(not added, f"new QML errors {len(added)} {str(added)[:250]}")
    crashes = re.findall(r"Crash with|SOFT RESET|Unknown exit code|WAY error\|[^|\n]*", log)
    check(not crashes, f"crash or probe errors {crashes}")
    check("mount SET" in (w / f"{phase}-card.log").read_text(), "Engine requested card SET")
    check("WAY A|true|Craylist|8|" in log, "Playlist Bank A " + str(re.findall(r"WAY A\|[^\n]*?\|[^\n]*?\|[^\n]*?\|", log)))
    check(bool(re.search(r"WAY load\|true\|[^\n]*(?:gate-451/|Gate Import)", log)), "kept stream " + str(re.findall(r"WAY load\|[^|]*\|[^|]*\|", log)))
    pos = [float(x) for x in re.findall(r"WAY play\|true\|([0-9.]+)\|", log)]
    check(len(pos) >= 2 and max(pos) > min(pos), f"deck 1 position {pos}")


def check_data(w, phase, data):
    def check(ok, what):
        record(w, phase, ok, what)

    cfg = data / "enginex/ui/settings.conf"
    expected = json.loads((w / "expected.json").read_text())
    shared = {k: v for k, v in expected.items() if k not in NEW}
    if phase == "leave":
        broken = w / "damaged.conf"
        broken.write_text("lang=damaged\n")
        try:
            compare(shared, broken)
        except ValueError as exc:
            check(True, f"damaged settings.conf control returned FAIL ({exc})")
        else:
            check(False, "damaged settings accepted")
    try:
        compare(shared, cfg)
        got = settings(cfg)
    except ValueError as exc:
        check(False, f"settings.conf {exc}")
        got = {}
    for k, val in expected.items():
        v = got.get(k)
        check(v == val or (phase == "back" and k in NEW and v is None),
              f"setting {k}={v if v is not None else 'dropped'}")
    orig = json.loads((w / "library.json").read_text())
    current = library(w / "drive")
    for name, rows in current.items():
        diff = row_difference(orig[name], rows)
        full = name not in ("stars", "cues", "loops") or all(r[1] for r in rows)
        check(full and rows and not diff, f"library {name} rows={len(rows)} changed={diff}")
    track = int((w / "stream-id").read_text())
    with sqlite3.connect((data / OWN / DB).as_uri() + "?mode=ro", uri=True) as db:
        cue = db.execute("select quickCues from PerformanceData where trackId=?", (track,)).fetchone()
        # Engine recompresses the cue block when the deck plays the track.
        content = zlib.decompress(cue[0][4:]) if cue and cue[0] else b""
        expected_cue = zlib.decompress((w / "cue.bin").read_bytes()[4:])
        check(content == expected_cue, f"kept stream {track} cue data {len(content)} bytes")
    files = {"audio": data / SONG, "access code": data / "enginex/state/access-token",
             "SSH key": data / ("enginex/authorized_keys" if (data / "enginex/bundle").is_dir()
                                 else "enginex/ssh_host_ed25519_key.pub")}
    check(digest(files["access code"]) == (w / "login.digest").read_text(), "Web Console access code kept since boot2")
    stems = list((data / OWN).rglob(f"{track} *.stems"))
    check(len(stems) == 1, f"kept stream Stems files={len(stems)}")
    for base in [w / "drive/.enginex-backup", w / "stick/.enginex-backup"]:
        for p in base.rglob("*"):
            if p.is_file():
                files[str(p.relative_to(w))] = p
    check("drive/.enginex-backup/verified" in files and any(k.startswith("drive/.enginex-backup/db/") for k in files),
          "verified marker and healing snapshot")
    pdb = Path("PIONEER/rekordbox/export.pdb")
    files["export.pdb"] = w / "stick" / pdb
    check(digest(w / "usb" / pdb) != digest(files["export.pdb"]), "export.pdb changed after rating edit")
    for stem in stems:
        files[str(stem.relative_to(data))] = stem
    values = {k: digest(p) for k, p in files.items() if p.is_file() and p.stat().st_size}
    baseline = w / "files.json"
    if phase == "leave":
        baseline.write_text(json.dumps(values))
    before = json.loads(baseline.read_text())
    for key in sorted(set(files) | set(before)):
        check(key in values and values[key] == before.get(key), f"{key} present and identical")


if __name__ == "__main__":
    work, action, path = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
    if action == "prepare":
        prepare(work, path)
    elif action == "splash":
        splash(path)
    elif action == "audio":
        audio(work, path, sys.argv[4])
    else:
        check_boot(work, action, path)
        check_data(work, action, path)
