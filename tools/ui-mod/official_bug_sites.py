#!/usr/bin/env python3
"""A new official version is out: which of the bugs in docs/OFFICIAL-BUGS.md are still in its code?

    python3 tools/ui-mod/official_bug_sites.py <known 5.4.0 Engine> <new Engine of the same processor> [-v]

Our repairs sit at known places of the 5.4.0 programs (engine_ui_hook.c). This looks for the official instructions of each place in the new program, without
the parts that move from build to build (branches, addresses). "same" says that inMusic has not touched the place: the bug is still there, and the address is
the one for the new row of the table. "changed" says how much is left: read those instructions (-v prints them: old, new) and run the entry's test before ours
is carried over or left out. It never proves that a bug is gone. Works backwards too: with an older Engine it says how long a bug has been there."""
import re
import struct
import sys
from pathlib import Path

import numpy as np

HOOK = Path(__file__).with_name("engine_ui_hook.c")
EDITS = {"5.4.0": "edits_540", "5.4.0-sclive4": "edits_540_sclive", "5.4.0-az04": "edits_az04"}
# checklist row, what the DJ notices, place (a field of the table, or feature and number of the edit), bytes to start before it, instructions to compare
PLACES = [
    (1143, "synced decks one sound block apart: the clock's step", "sync_step_fn", 0, 150),
    (1143, "synced decks one sound block apart: the clock is told", "sync_reset_fn", 0, 24),
    (1143, "synced decks one sound block apart: a deck asks", "sync_ask_fn", 0, 60),
    (1145, "songs not clean without Key Lock: the curve through 4 samples", "song_frame_fn", 0, 100),
    (1157, "same song on two decks like a flanger: a start with Key Lock", "keylock_begin_fn", 0, 100),
    (1158, "same song on two decks like a flanger: near enough for SYNC", "sync_near_at", 160, 40),
    (1164, "a deck with Key Lock skips a sample: a small change of its speed", "keylock_tempo_fn", 0, 60),
    (1144, "loudest hits missing in the large waveform", "wf_run_fn", 0, 400),
    (435, "auto loop leaves the beat: is the loop whole beats", "loop_mult_div_site", 64, 40),
    (435, "auto loop leaves the beat: the jump back", "sync_on_jump_site", 0, 24),
    (434, "recording stops, drive too slow: 4 seconds kept", "recorder_buf_site", 64, 40),
    (609, "Stop and Eject hang while recording", "recorder_writer_fn", 0, 107),
    (432, "Instant Double: false quality message, length", ("INSTANT_DOUBLE", 0), 128, 64),
    (432, "Instant Double: false quality message, position", ("INSTANT_DOUBLE", 1), 64, 40),
    (433, "Hide Title/Artist kills the Stems buttons", "hide_stemmed_site", 64, 40),
    (1013, "Stems pad late on a slow drive: a part is read", "ls_stem_read_fn", 0, 100),
    (1013, "Stems pad late on a slow drive: a place is kept", "ls_keep_fn", 0, 60),
    (436, "large waveform stays blank: its builder", "wf_start_fn", 0, 100),
    (436, "large waveform stays blank: its pieces", "wf_pop_fn", 0, 100),
    (710, "no 3-Band overview after RGB: analysis", "analyze_skip_site", 80, 40),
    (710, "no 3-Band overview after RGB: drawing", "ov_paint_site", 80, 40),
    (427, "cloned drive loses its overviews", "reset_uuid_fn", 0, 120),
    (1103, "new song counts as new again: tempo job", "tt_bpm_fn", 0, 150),
    (1103, "new song counts as new again: saving", "tt_task_fn", 0, 60),
    (1331, "cover gone at the second load: the job that makes it", "tt_cover_fn", 0, 200),
    (845, "unit restarts when a linked unit drops", ("LINK_TCP", 0), 0, 24),
    (1132, "start waits five seconds for the inputs", ("INPUT_WAIT", 0), 64, 40),
    (614, "mains brightness on battery: state at the start", "power_status_ctor_fn", 0, 60),
    (614, "mains brightness on battery: the change", "sbc_set_on_ac_power_fn", 0, 38),
]


class Engine:
    def __init__(self, path):
        f = self.file = Path(path).read_bytes()
        self.wide = f[4] == 2
        form, size, at, count = ("<IIQQQQIIQQ", 64, struct.unpack_from("<Q", f, 0x28)[0], 0x3C) if self.wide else ("<10I", 40, struct.unpack_from("<I", f, 0x20)[0], 0x30)
        n, names = struct.unpack_from("<HH", f, count)
        sections = [struct.unpack_from(form, f, at + i * size) for i in range(n)]
        by_name = {f[sections[names][4] + s[0]:f.index(b"\0", sections[names][4] + s[0])]: s for s in sections}
        text, note = by_name[b".text"], by_name[b".note.gnu.build-id"]
        self.start, self.words = text[3], np.frombuffer(f, dtype="<u4", offset=text[4], count=text[5] // 4)
        self.id = f[note[4] + 16:note[4] + note[5]]

    def at(self, address):
        return (address - self.start) // 4

    def behind_thunk(self, address):
        """A second base class's entry only corrects `this` and jumps: the function behind it."""
        a, b = (int(w) for w in self.words[self.at(address):self.at(address) + 2])
        if self.wide and (a & 0xFF8003FF, b >> 26) == (0xD1000000, 5):
            return address + 4 + (((b & 0x3FFFFFF) ^ 0x2000000) - 0x2000000) * 4
        if not self.wide and (a >> 12, b >> 24) == (0xE2400, 0xEA):
            return address + 12 + (((b & 0xFFFFFF) ^ 0x800000) - 0x800000) * 4
        return address


def fixed(w, wide):
    """The bits of each instruction that stay the same from build to build."""
    m = np.full(len(w), 0xFFFFFFFF, dtype=np.uint32)
    if wide:
        m[(w & 0x7C000000) == 0x14000000] = 0xFC000000  # b, bl
        m[(w & 0x9F000000) == 0x90000000] = 0x9F00001F  # adrp
        m[(w & 0x3B000000) == 0x18000000] = 0xFF00001F  # ldr, literal
        for i in np.flatnonzero((w & 0x9F000000) == 0x90000000):  # what is added to the page it gives
            for k in range(i + 1, min(i + 6, len(w))):
                if (w[k] >> 5) & 31 == w[i] & 31 and ((w[k] & 0x3B000000) == 0x39000000 or (w[k] & 0x7F800000) == 0x11000000):
                    m[k] = 0xFFC003FF
                    break
    else:
        m[(w & 0x0E000000) == 0x0A000000] = 0xFF000000  # b, bl
        m[(w & 0x0F7F0000) == 0x051F0000] = 0xFFFFF000  # ldr, literal
        m[(w & 0x0F3F0F00) == 0x0D1F0B00] = 0xFFFFFF00  # vldr, literal
        m[(w & 0x0F7F00F0) == 0x014F00D0] = 0xFFFFF0F0  # ldrd, literal
    return m


def numbers(w, wide):
    """The bits of each instruction that hold a number: where in an object or on the stack something lies, or a constant."""
    m = np.zeros(len(w), dtype=np.uint32)
    if wide:
        m[((w & 0x3B000000) == 0x39000000) | ((w & 0x1F000000) == 0x11000000)] = 0x003FFC00  # ldr, str, add, sub
        m[(w & 0x3A000000) == 0x28000000] = 0x003F8000  # ldp, stp
        m[(w & 0x3B200000) == 0x38000000] = 0x001FF000  # ldur, stur
    else:
        m[((w & 0x0E000000) == 0x04000000) | ((w & 0x0E000000) == 0x02000000)] = 0xFFF  # ldr, str; with a constant
        m[(w & 0x0E400090) == 0x00400090] = 0xF0F  # ldrd, strd, ldrh
        m[(w & 0x0E000E00) == 0x0C000A00] = 0xFF  # vldr, vstr
    return m


def find(known, new, address, n):
    """(instructions that are the same at the best place, that place, the same for the best place elsewhere)"""
    want = known.words[known.at(address):known.at(address) + n]
    m, have = fixed(want, known.wide), new.words
    ends = len(have) - n
    rough = np.zeros(ends, dtype=np.int8)
    full = np.flatnonzero(m == 0xFFFFFFFF)
    for k in full[np.linspace(0, len(full) - 1, min(16, len(full))).astype(int)]:
        rough += have[k:ends + k] == want[k]
    score = lambda i: int((((have[i:i + n] ^ want) & m) == 0).sum())
    best = sorted(((score(i), int(i)) for i in np.argpartition(rough, -60)[-60:]), reverse=True)
    return best[0][0], new.start + 4 * best[0][1], next((s for s, i in best if abs(i - best[0][1]) > 8), 0)


def places(engine):
    """The addresses of the known program: its row of engine_builds and its list of edits, by build ID."""
    c = HOOK.read_text()
    rows = {}
    for r in re.finditer(r'^    \{(?:\.name = )?"(5[^"]*)",\s*(?:\.\w+ = )?"((?:\\x[0-9a-f]{2}){20})"', c, re.M):
        rows[bytes.fromhex(r[2].replace("\\x", ""))] = r
    r = rows.get(engine.id)
    if not r or r[1] not in EDITS:
        sys.exit("the first Engine must be one of the 5.4.0 programs that the hook knows")
    name, row = r[1], c[r.start():]
    row = row[:re.search(r'\n    \{(?:\.name = )?"5|\n\};', row[1:]).start() + 1]
    edits = c[c.index("struct engine_edit %s[]" % EDITS[name]):]
    edits = re.findall(r"^    \{0x([0-9a-f]+)u,(?:[^{]|\{(?!0x))*?HF_(\w+)", edits[:edits.index("\n};")], re.M)

    def where(place):
        if isinstance(place, str):
            f = re.search(r"\.%s = 0x([0-9a-f]+)" % place, row)
            return int(f[1], 16) if f else 0
        own = [int(a, 16) for a, feature in edits if feature == place[0]]
        return own[place[1]] if len(own) > place[1] else 0
    return name, where


def flush_zero(engine):
    """No place, but a missing one: Engine tests at its start whether numbers too small to be normal count as zero, and nothing in the program makes them."""
    if b"Flush to zero not applied" not in engine.file:
        return "Engine no longer has its warning: read what its start does now"
    w = engine.words
    sets = int(((w & 0xFFFFFFE0) == 0xD51B4400).sum()) if engine.wide else int(((w & 0x0FFF0FFF) == 0x0EE10A10).sum())  # msr fpcr; vmsr fpscr
    return "%d instructions that set it: read them" % sets if sets else "warned of, and nothing in the program sets it: the bug is still there"


def unordered_writes(engine):
    """No place of ours: Engine's own file layer tells SQLite that the system writes in the order it was asked to (SQLITE_IOCAP_SEQUENTIAL), so that SQLite
    never syncs the rollback journal. What says so is one small function that answers 0xc00."""
    if b"NetworkVirtualFilesystem" not in engine.file:
        return "Engine no longer names its file layer: read how it opens a library now"
    code = [0xD503245F, 0x52818000, 0xD65F03C0] if engine.wide else [0xE52DB004, 0xE3A00B03, 0xE28DB000, 0xE28BD000, 0xE49DB004, 0xE12FFF1E]
    w = engine.words
    found = np.ones(len(w) - len(code) + 1, dtype=bool)
    for k, word in enumerate(code):
        found &= w[k:len(found) + k] == word
    if found.any():
        return "its file layer still says so: the bug is still there"
    return "the function that said so is not there: trace the order of a commit, then cut it"


def song_numbers(engine):
    """A line of an official screen, not a place in the code: the list hands a ticked song on by a number that a script cannot hold exactly."""
    if b"uniqueID: row.modelData.trackId" in engine.file:
        return "Select.qml still hands the row's number on: the bug is still there"
    return "that line is gone: read Select.qml, then tick songs at library number 40 with the official screens"


# checklist row, what the DJ notices, how the whole program is asked
WHOLE = [
    (506, "silence costs more than music: flush to zero", flush_zero),
    (465, "a drive pulled while its library is written: no journal", unordered_writes),
    (1483, "fifth insertion: a neighbour of the ticked song is taken", song_numbers),
]


def main():
    more = "-v" in sys.argv
    if len(sys.argv) != 3 + more:
        sys.exit(__doc__)
    known, new = Engine(sys.argv[1]), Engine(sys.argv[2])
    if known.wide != new.wide:
        sys.exit("one Engine is for 32 bit, the other for 64 bit")
    name, where = places(known)
    print("places of %s in %s" % (name, sys.argv[2]))
    for row, what, place, before, n in PLACES:
        a = where(place)
        if not a:
            print("  row %-4d %-58s not in this program" % (row, what))
            continue
        a = known.behind_thunk(a) - before
        same, at, other = find(known, new, a, n)
        old, now = known.words[known.at(a):known.at(a) + n], new.words[new.at(at):new.at(at) + n]
        differ = (old ^ now) & fixed(old, known.wide)
        if same == n:
            say = "same: the bug is still there"
        elif not (differ & ~numbers(old, known.wide)).any():
            say = "same but for %d numbers: still there, unless one of them is the repair" % (n - same)
        elif same * 10 >= n * 8 and same > other * 3 // 2:
            say = "nearly the same: read the %d that differ" % (n - same)
        else:
            say = "changed: read it, run the test"
        print("  row %-4d %-58s %3d of %3d at %#x (elsewhere %d)  %s" % (row, what, same, n, at + before, other, say), flush=True)
        if more and same < n:
            print("           " + " ".join("+%#x:%08x>%08x" % (4 * k, old[k], now[k]) for k in np.flatnonzero(differ)))
    for row, what, ask in WHOLE:
        print("  row #%-3d %-57s %s" % (row, what, ask(new)))


if __name__ == "__main__":
    main()
