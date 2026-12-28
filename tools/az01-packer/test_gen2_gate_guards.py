"""Behavioural tests of the guards of release-gate-gen2.sh and of the sandbox identity fixture, each with mutants that must fail.

The gate script is a program, not a library, so the functions under test are cut out of it by name and run under bash with
stubbed `check` / `pass` / `fail` / `note`. Every guard is then exercised with the situation it exists for, and a table of
mutants (the guard weakened, inverted, deleted or commented out) has to make at least one of those situations fail. A test
that still passes on a mutant of its own guard would only be checking text.

The identity fixture is compiled natively with the host gcc and run on a small PIE test program whose build id, memory at the
patch site and path are those of the situation tested (Linux with gcc only; skipped elsewhere).
"""
import http.server
import io
import json
import os
import platform
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import unquote

HERE = Path(__file__).resolve().parent
SCRIPT = (HERE / 'release-gate-gen2.sh').read_text()
SCRIPT_GEN1 = (HERE / 'release-gate.sh').read_text()
OWN_IMPORT = (HERE / 'gate-own-import.sh').read_text()
FIXTURE = HERE / 'cc-fit-identity.c'
GEN1_MOCK = 'Cd1s/EngineX-OS'
GEN2_REPO = 'LaokeQwQ/EngineX-OS-Prime4Plus'


def shell_function(script, name):
    """The text of the top-level shell function `name`, one-line or multi-line."""
    lines = script.splitlines()
    for i, line in enumerate(lines):
        if re.match(r'%s\(\) \{' % re.escape(name), line):
            if re.search(r'\}\s*(#.*)?$', line) and line.count('{') == line.count('}'):
                return line
            for j in range(i + 1, len(lines)):
                if lines[j] == '}':
                    return '\n'.join(lines[i:j + 1])
    raise AssertionError('function %s not found in the gate script' % name)


def code_lines(text):
    """Lines of code: whole-line comments dropped, so a guard that is merely commented out is gone."""
    return [l for l in text.splitlines() if l.strip() and not l.lstrip().startswith('#')]


def mutate(script, old, new):
    assert script.count(old) == 1, 'mutation anchor found %d times: %s' % (script.count(old), old)
    return script.replace(old, new)


PRELUDE = r'''
set -u
RES=$OUT/results.txt; CALLS=$OUT/calls.txt; : > "$RES"; : > "$CALLS"
pass() { echo "PASS $*" >> "$RES"; }
note() { echo "INFO $*" >> "$RES"; }
fail() { echo "FAIL $*" >> "$RES"; }
check() { local n=$1; shift; if "$@" >/dev/null 2>&1; then pass "$n"; else fail "$n"; fi; }
wait_for() { shift; "$@" 2>/dev/null; }       # the gate's own wait_for polls; here one try says what the guard does
json() { return 1; }
curl() { return 1; }
check_single_resident_suite() { return 1; }
prolink_udp_ports() { :; }
in_root() { echo "in_root $*" >> "$CALLS"; }
'''

FUNCTIONS = ('engine_checks', 'set_engine_ui', 'stock_qml_cached', 'stale_cache_seed',
             'stop_activator_stream_sync', 'update_installed')

SCENARIOS = r'''
HOOK='engine-ui-hook: Engine 5.4.0-az04\nengine-ui-hook: applied 0x1 (4 bytes)\nengine-ui-hook: 21 DSP guards/transitions installed\nengine-ui-hook: SQLite open/open_v2 hooks installed\nengine-ui-hook: Color FX channel knobs installed\nengine-ui-hook: /data/enginex/ui/packs/zh-Hans: 6 files\n'
TESTAPP="${HOOK}Engine quit with reason: TestApp\nStarting test app.\nAborted\n"
CRASH="${HOOK}Crash with signal 11\nEngine quit with reason: SOFT RESET\n"
PARTIAL="${HOOK}SCPROBE splash|0|1|\nSCPROBE error|TypeError: undefined is not a function|\n"
TESTAPP_PROBE="${HOOK}SCPROBE splash|0|1|\nEngine quit with reason: TestApp\n"
FULL="${HOOK}SCPROBE splash|0|1|\nSCPROBE entry|S|Deezer|1|\nSCPROBE done|\n"
R=$OUT/R W=$OUT/W D=$OUT/D NEWV=5.4.0.3 LANG_PACK=zh-Hans PROFILE=5.4.0-az04 EXPECT_APPLIED=1 EXPECT_DSP=21 ENGINE_START=1 ENGINE_SECONDS=90
mkdir -p "$R" "$W" "$D/ui"
( : ) & DEAD=$!; wait $DEAD
declare -A pid
scenario() { # name AZ04 log engine-alive(1/0)
    : > "$RES"; printf '%b' "$3" > "$OUT/engine.log"; AZ04=$2
    pid[engine]=$DEAD; [ "$4" = 1 ] && pid[engine]=$$; pid[stream-sync]=$$; pid[boot-guardian]=$$
    ENGINE_UI=1; set_engine_ui "$OUT/engine.log"
    engine_checks new "$OUT/engine.log" 5 >/dev/null 2>&1
    echo "== $1 ui=$ENGINE_UI"; sed 's/^/ /' "$RES"
}
scenario armhf-dead-testapp 0 "$TESTAPP" 0
scenario az04-testapp 1 "$TESTAPP" 0
scenario az04-crash 1 "$CRASH" 0
scenario az04-partial-probe-error 1 "$PARTIAL" 0
scenario az04-testapp-with-probe-lines 1 "$TESTAPP_PROBE" 0
scenario az04-full-probe 1 "$FULL" 1
scenario armhf-full-probe 0 "$FULL" 1
'''

STALE = r'''
R=$OUT/R W=$OUT/W ENGINE_START=1
qmlc=0123456789abcdef0123456789abcdef01234567.qmlc
cache="$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml"
stale() { # name AZ04 cached(1/0)
    rm -rf "$W"; mkdir -p "$W/datamnt"; : > "$RES"; AZ04=$2
    [ "$3" = 1 ] && { mkdir -p "$W/datamnt/x"; : > "$W/datamnt/x/$qmlc"; }
    stale_cache_seed "$qmlc"; rc=$?
    echo "== $1 rc=$rc planted=$([ -s "$cache/$qmlc" ] && echo 1 || echo 0)"; sed 's/^/ /' "$RES"
}
stale armhf-never-cached 0 0
stale armhf-cached 0 1
stale az04-never-cached 1 0
stale az04-cached 1 1
'''

STOP = r'''
PHASE=new
stream_sync_ports_free() { echo PORTS-WAITED >> "$CALLS"; return 0; }
stop_activator_stream_sync
echo "== stop"; sed 's/^/ /' "$CALLS"; sed 's/^/ /' "$RES"
'''

UPDATE = r'''
D=$OUT/D NEWV=5.4.0.3 RELTAG=v5.4.0.3-r2
upd() { # name version bundle-version release-tag sums-after
    rm -rf "$D"; mkdir -p "$D/bundle"; echo "$2" > "$D/version.txt"; echo "$3" > "$D/bundle/version.txt"
    echo "$4" > "$D/bundle/release-tag"; printf '%s' "$5" > "$D/bundle/SHA256SUMS"
    if update_installed "$BEFORE"; then echo "== $1 installed=1"; else echo "== $1 installed=0"; fi
}
BEFORE=$(printf 'sums-before' | sha256sum)
upd same-version-old-tag-old-sums 5.4.0.3 5.4.0.3 v5.4.0.3 sums-before
upd same-version-new-tag-old-sums 5.4.0.3 5.4.0.3 v5.4.0.3-r2 sums-before
upd same-version-old-tag-new-sums 5.4.0.3 5.4.0.3 v5.4.0.3 sums-after
upd new-bundle-old-data-version 5.4.0.2 5.4.0.3 v5.4.0.3-r2 sums-after
upd new-data-old-bundle-version 5.4.0.3 5.4.0.2 v5.4.0.3-r2 sums-after
upd all-new 5.4.0.3 5.4.0.3 v5.4.0.3-r2 sums-after
'''


def run_harness(script):
    """Everything the shell guards do, as {scenario: {...}} parsed from one bash run on `script`."""
    with tempfile.TemporaryDirectory() as out:
        body = '\n'.join(shell_function(script, n) for n in FUNCTIONS)
        prog = ('OUT=%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' % (out, PRELUDE, body, SCENARIOS, STALE, STOP, UPDATE, ''))
        r = subprocess.run(['bash', '-c', prog], capture_output=True, text=True, timeout=120)
        calls = Path(out, 'calls.txt').read_text() if Path(out, 'calls.txt').exists() else ''
    result, cur = {}, None
    for line in r.stdout.splitlines():
        if line.startswith('== '):
            parts = line[3:].split()
            cur = result.setdefault(parts[0], {'kv': dict(p.split('=') for p in parts[1:]), 'lines': []})
        elif cur is not None:
            cur['lines'].append(line.strip())
    result['_stderr'] = r.stderr
    result['_calls'] = calls
    return result


def has(sc, kind, text):
    return any(l.startswith(kind + ' ') and text in l for l in sc['lines'])


def problems(script):
    """What a correct gate script does in every situation; the list of what this one gets wrong."""
    bad = []
    try:
        res = run_harness(script)
    except AssertionError as e:  # a guard function deleted outright
        return ['harness: %s' % e]

    def expect(cond, what):
        if not cond:
            bad.append(what)

    def sc(name):
        return res.get(name) or {'kv': {}, 'lines': []}

    live = ('render probe reported', 'still running after')
    # --- the live-UI checks always apply after the mandatory identity fixture
    s = sc('armhf-dead-testapp')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'engine still running') and has(s, 'FAIL', 'render probe reported')
           and not has(s, 'INFO', 'not covered'), 'armhf with a dead Engine must FAIL its live-UI checks')
    s = sc('az04-testapp')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'engine still running') and has(s, 'FAIL', 'render probe reported')
           and not has(s, 'INFO', 'not covered'), 'AZ04 stopped at TestApp must FAIL its live-UI checks')
    s = sc('az04-crash')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'no Engine crash') and has(s, 'FAIL', 'engine still running')
           and has(s, 'FAIL', 'render probe reported'), 'an AZ04 crash (no TestApp quit) must FAIL')
    s = sc('az04-partial-probe-error')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'render probe reported') and has(s, 'FAIL', 'render probe ran without errors'),
           'an AZ04 probe that started and errored must FAIL')
    s = sc('az04-testapp-with-probe-lines')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'render probe reported'), 'any SCPROBE line keeps the AZ04 checks, even beside a TestApp quit')
    for name in ('az04-full-probe', 'armhf-full-probe'):
        s = sc(name)
        expect(s['kv'].get('ui') == '1' and has(s, 'PASS', 'render probe reported') and not has(s, 'FAIL', 'render probe')
               and not has(s, 'INFO', 'not covered'), '%s: a complete probe is checked and passes' % name)
    # --- stale_cache_seed
    s = sc('armhf-never-cached')
    expect(s['kv'].get('planted') == '1' and has(s, 'FAIL', 'did not cache StreamingServices.qml') and not has(s, 'PASS', 'stale'),
           'armhf: a stock Engine that cached nothing is a FAIL (the planted file only keeps the purge exercised)')
    s = sc('armhf-cached')
    expect(s['kv'].get('rc') == '0' and s['kv'].get('planted') == '0' and has(s, 'PASS', 'a stock Engine run cached')
           and not has(s, 'FAIL', 'cache'), 'armhf: a real stock cache passes and nothing is planted')
    s = sc('az04-never-cached')
    expect(s['kv'].get('planted') == '1' and has(s, 'FAIL', 'did not cache StreamingServices.qml'),
           'AZ04: a stock Engine that cached nothing is a FAIL')
    s = sc('az04-cached')
    expect(s['kv'].get('rc') == '0' and has(s, 'PASS', 'a stock Engine run cached'), 'AZ04 that did cache passes')
    # --- stop_activator_stream_sync
    s = sc('stop')
    calls = res['_calls']
    pat = re.search(r"in_root /run/gate/pkill -TERM -f (.+)", calls)
    sample = '/data/enginex/bundle/bin/enginex-suite stream-sync --listen :8080 --cpu 3'
    expect(bool(pat) and re.search(pat.group(1).strip("'"), sample) is not None, "the activator's stream-sync is signalled with a pattern that matches its command line")
    expect('PORTS-WAITED' in calls and has(s, 'PASS', "stopped before the unit's own start"), 'the ports are waited for before the unit starts its own copy')
    # --- update_installed
    for name, want in (('same-version-old-tag-old-sums', '0'), ('same-version-new-tag-old-sums', '0'), ('same-version-old-tag-new-sums', '0'),
                       ('new-bundle-old-data-version', '0'), ('new-data-old-bundle-version', '0'), ('all-new', '1')):
        expect(sc(name)['kv'].get('installed') == want, 'update_installed %s must be %s' % (name, want))
    return bad


def phase_code(script):
    return code_lines(shell_function(script, 'phase'))


def wiring_problems(script):
    """phase() must call each guard, in the order that makes it mean something, with no comment standing in for a call."""
    code = phase_code(script)
    text = '\n'.join(code)
    bad = []

    def at(s):
        return next((i for i, l in enumerate(code) if s in l), None)

    def before(a, b, what):
        if at(a) is None or at(b) is None or at(a) >= at(b):
            bad.append(what)

    before('stop_activator_stream_sync', 'run_unit enginex-stream-sync.service >', "the activator's stream-sync is stopped before the unit starts its own")
    before('stale_cache_seed "$qmlc"', "in_root /run/gate/pkill -TERM -f '(/usr/Engine/Engine|TestAppLauncher)'", 'the stale cache is seeded before the stock Engine is stopped')
    before('set_engine_ui "$log"', 'engine_checks "$name"', 'ENGINE_UI is decided before the checks that use it')
    if 'wait_for "$UPDATE_TIMEOUT" update_installed "$before_sum"' not in text:
        bad.append('the update wait is update_installed with the digest taken before the update')
    for old in ("grep -aq 'SCPROBE done|' \"$log\"; then ENGINE_UI=0", "grep -qx '$NEWV' '$D/bundle/version.txt'\""):
        if old in text:
            bad.append('the old weaker condition is back: ' + old)
    return bad


class GuardBehaviourTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not shutil.which('bash'):
            raise unittest.SkipTest('needs bash')

    def test_every_guard_does_what_it_is_for(self):
        self.assertEqual(problems(SCRIPT), [])

    def test_phase_wires_the_guards_in_the_right_order(self):
        self.assertEqual(wiring_problems(SCRIPT), [])

    MUTANTS = (
        # The identity fixture must never regain an AZ04 exemption.
        ('UI checks deleted', '    check "$name: render probe reported (Settings -> Services, About)"', '    : # render probe omitted'),
        ('liveness check deleted', '        check "$name: $v still running after ${ENGINE_SECONDS}s" kill -0 "${pid[$v]}"', '        : # liveness omitted'),
        # stale_cache_seed
        ('planted cache reported as a pass', '        fail "new: the stock Engine run did not cache StreamingServices.qml',
         '        pass "new: the stock Engine run did not cache StreamingServices.qml'),
        ('planted cache not planted', '''        printf 'stock-qml-cache\\n' > ''', '''        : > /dev/null # '''),
        # stop_activator_stream_sync
        ('stream-sync stop deleted', "    in_root /run/gate/pkill -TERM -f 'enginex-suite stream-sync --listen' || :\n", '    :\n'),
        ('stream-sync stop commented out', "    in_root /run/gate/pkill -TERM -f 'enginex-suite stream-sync --listen' || :\n",
         "    : # in_root /run/gate/pkill -TERM -f 'enginex-suite stream-sync --listen' || :\n"),
        ('stream-sync stop with the wrong pattern', "pkill -TERM -f 'enginex-suite stream-sync --listen'", "pkill -TERM -f 'no-such-process-pattern'"),
        ('port wait deleted', '        wait_for 30 stream_sync_ports_free\n}', '        true\n}'),
        # update_installed
        ('update wait on the version only', '''        grep -qx "$RELTAG" "$D/bundle/release-tag" && [ "$1" != "$(sha256sum < "$D/bundle/SHA256SUMS" 2>/dev/null)" ]\n''', '    true\n'),
        ('update wait without the release tag', '''&&\n        grep -qx "$RELTAG" "$D/bundle/release-tag" && [ "$1"''', '''&&\n        [ "$1"'''),
        ('update wait without the changed sums', '''grep -qx "$RELTAG" "$D/bundle/release-tag" && [ "$1" != "$(sha256sum < "$D/bundle/SHA256SUMS" 2>/dev/null)" ]''',
         '''grep -qx "$RELTAG" "$D/bundle/release-tag"'''),
        ('update wait without the data version', '''    grep -qx "$NEWV" "$D/version.txt" && grep -qx "$NEWV" "$D/bundle/version.txt" &&''', '''    grep -qx "$NEWV" "$D/bundle/version.txt" &&'''),
    )

    def test_a_mutant_of_every_guard_fails_a_scenario(self):
        survivors = []
        for name, old, new in self.MUTANTS:
            if not problems(mutate(SCRIPT, old, new)):
                survivors.append(name)
        self.assertEqual(survivors, [], 'mutants that no scenario notices')

    def test_wiring_mutants_are_noticed(self):
        for name, old, new in (
                ('stop commented out', '    stop_activator_stream_sync\n', '    # stop_activator_stream_sync\n'),
                ('stop moved after the unit start', '    stop_activator_stream_sync\n', '    :\n'),
                ('set_engine_ui commented out', '    set_engine_ui "$log"\n', '    # set_engine_ui "$log"\n'),
                ('stale seed commented out', '        ! stale_cache_seed "$qmlc" || sleep 20\n', '        # ! stale_cache_seed "$qmlc" || sleep 20\n'),
                ('update wait back on versions', 'wait_for "$UPDATE_TIMEOUT" update_installed "$before_sum"',
                 'wait_for "$UPDATE_TIMEOUT" bash -c "grep -qx \'$NEWV\' \'$D/bundle/version.txt\'"')):
            self.assertTrue(wiring_problems(mutate(SCRIPT, old, new)), name)

    def test_az04_fader_echo_expectation_is_hardware_aware(self):
        fn = shell_function(SCRIPT, 'new_function_checks')
        with tempfile.TemporaryDirectory() as out:
            log = Path(out, 'engine.log')
            log.write_text(
                'SCPROBE tile|ControlCenter_StockFaderEcho|0|\n'
                'SCPROBE tile|ControlCenter_UpfaderEcho|0|\n'
            )
            prog = f'OUT={out!r}\n' + PRELUDE + '\n' + fn + f'''\nW={out!r}; R={out!r}; D={out!r}; RES={out!r}/results.txt; : > "$RES"
legacy_api=/legacy NEWV=5.4.0.4 LANG_PACK=en PROFILE=5.4.0-az04 EXPECT_APPLIED=27 EXPECT_DSP=21 ENGINE_START=1 ENGINE_SECONDS=1
AZ04=1 PRODUCT=JP24 PATH_DECK=/bin
mkdir -p "$R/tmp" "$R/bin"; : > "$R/bin/stems-probe"
new_function_checks {str(log)!r}
grep -q 'PASS new: AZ04 hardware has no software Fader Echo tile (#52)' "$RES"
! grep -q 'FAIL new: AZ04 hardware has no software Fader Echo tile (#52)' "$RES"
'''
            r = subprocess.run(['bash', '-c', prog], capture_output=True, text=True, timeout=30)
            self.assertEqual(r.returncode, 0, r.stderr + '\n' + Path(out, 'results.txt').read_text())


# --- a streamed track's file gets its row in the deck's own library (#451), both gates ----------------------------------
IMPORT_SCENARIOS = r'''
deck_root_is_readonly() { [ "$ROOT_RO" = 1 ]; }
library() { # <track path or - for none>: the m.db of a deck
    local dir="$DATA/AppDataUser/AIR Music Technology/Engine/Engine Library/Database2"
    mkdir -p "$dir"
    python3 -I - "$dir/m.db" "$1" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1]); db.execute('create table Track (id integer primary key, path text, filename text)')
db.execute('insert into Track (path) values (null)')
if sys.argv[2] != '-': db.execute('insert into Track (path, filename) values (?, ?)', (sys.argv[2], sys.argv[2].split('/')[-1]))
db.commit()
PY
}
scenario() { # name root-read-only probe-line track-path(none: no library)
    DATA=$OUT/$1; mkdir -p "$DATA"; ROOT_RO=$2 R=$OUT/R; : > "$RES"
    printf '%b' "$3" > "$OUT/engine.log"; [ "$4" = none ] || library "$4"
    own_library_import "$OUT/engine.log" "$DATA"
    echo "== $1"; sed 's/^/ /' "$RES"
}
ASKED='SCPROBE demosource|1|1|\nSCPROBE ownimport|1|\nSCPROBE done|\n'
scenario imported 1 "$ASKED" "../../../../$IMPORT_FILE"
scenario dropped 1 "$ASKED" -
scenario other-folder 1 "$ASKED" "../../../../enginex/Stream/${IMPORT_FILE##*/}"
scenario no-library 1 "$ASKED" none
scenario probe-silent 1 'SCPROBE done|\n' "../../../../$IMPORT_FILE"
scenario no-load-action 1 'SCPROBE ownimport|0|\n' "../../../../$IMPORT_FILE"
scenario writable-root 0 "$ASKED" "../../../../$IMPORT_FILE"
own_import_file "$OUT/file" && echo "== file bytes=$(wc -c < "$OUT/file/$IMPORT_FILE" | tr -d ' ') path=$(printf %s "$IMPORT_FILE" | tr ' ' '+')"
'''


def import_problems(script):
    """What gate-own-import.sh must say in every situation; the list of what this text gets wrong."""
    with tempfile.TemporaryDirectory() as out:
        r = subprocess.run(['bash', '-c', 'OUT=%s\n%s\n%s\n%s\n' % (out, PRELUDE, script, IMPORT_SCENARIOS)], capture_output=True, text=True, timeout=120)
    res, cur = {}, None
    for line in r.stdout.splitlines():
        if line.startswith('== '):
            parts = line[3:].split()
            cur = res.setdefault(parts[0], {'kv': dict(p.split('=') for p in parts[1:]), 'lines': []})
        elif cur is not None:
            cur['lines'].append(line.strip())
    root, asked, row = 'read-only while Engine ran', 'probe asked Engine to import', "row in the deck's own library (#451)"
    bad = []
    for name, failing in (('imported', ()), ('dropped', (row,)), ('other-folder', (row,)), ('no-library', (row,)),
                          ('probe-silent', (asked,)), ('no-load-action', (asked,)), ('writable-root', (root,))):
        sc = res.get(name) or {'lines': []}
        for text in (root, asked, row):
            want = 'FAIL' if text in failing else 'PASS'
            if not has(sc, want, text):
                bad.append('%s: want %s for "%s"' % (name, want, text))
    asked_for = re.search(r'url = "file://(/data/[^"#]+)#enginex-import-only=', (HERE / 'gate-ui-probe.qml').read_text())
    made = (res.get('file') or {'kv': {}})['kv']
    if int(made.get('bytes', 0)) < 100000 or not asked_for or unquote(asked_for.group(1)) != '/data/' + made.get('path', '').replace('+', ' '):
        bad.append('the gate makes the file the probe asks Engine to import')
    return bad


def import_wiring_problems(script):
    """phase() makes the root read-only before the deck's first program, puts the file there before Engine starts, and looks for the row."""
    code = phase_code(script)
    bad = []

    def at(*alternatives):
        return next((i for i, l in enumerate(code) if any(a in l for a in alternatives)), None)

    readonly = at('check "$name: the root file system is read-only, as on a deck" deck_root_readonly "$R"')
    program = next((i for i, l in enumerate(code) if re.search(r'(^|[ (])in_root ', l)), None)
    made, engine, looked = at('own_import_file "$W/data'), at('service /usr/Engine/Scripts/engine "$PRODUCT"'), at('own_library_import "$log" "$W/data')
    if readonly is None or program is None or readonly > program:
        bad.append("the root is made read-only before the deck's first program runs")
    if made is None or engine is None or made > engine:
        bad.append('the file to import is there before Engine starts')
    if looked is None or engine is None or looked < engine:
        bad.append('the row is looked for after Engine ran')
    for name in ('deck-root.sh', 'gate-own-import.sh'):
        if '. "$REPO/tools/az01-packer/%s"' % name not in code_lines(script):
            bad.append('%s is sourced' % name)
    return bad


class OwnImportGuardTests(unittest.TestCase):
    GATES = (('release-gate.sh', SCRIPT_GEN1), ('release-gate-gen2.sh', SCRIPT))
    MUTANTS = (
        ('row check deleted', '    check "new: Engine gave the streamed track\'s file its row in the deck\'s own library (#451)" wait_for 60 own_import_row "$2"\n', ''),
        ('row check always true', 'wait_for 60 own_import_row "$2"', 'true'),
        ('any track of that name counts', "path.endswith('/' + sys.argv[2])", "path.endswith(sys.argv[2].split('/')[-1])"),
        ('any track counts', "path.endswith('/' + sys.argv[2])", 'path'),
        ('probe check deleted', "wait_for 60 grep -aqF 'SCPROBE ownimport|1|' \"$1\"", 'true'),
        ('an unasked import counts as asked', "'SCPROBE ownimport|1|'", "'SCPROBE ownimport|'"),
        ('root check deleted', 'deck_root_is_readonly "$R"', 'true'),
        ('another file than the probe asks for', 'Gate Import.wav', 'Gate Other.wav'),
    )
    WIRING_MUTANTS = (
        ('read-only root commented out', '    check "$name: the root file system is read-only, as on a deck" deck_root_readonly "$R"\n',
         '    # check "$name: the root file system is read-only, as on a deck" deck_root_readonly "$R"\n'),
        ('helper not sourced', '. "$REPO/tools/az01-packer/deck-root.sh"\n', '\n'),
        ('row never looked for', 'own_library_import "$log" "$W/data', ': "$log" "$W/data'),
        ('file never made', 'own_import_file "$W/data', ': "$W/data'),
    )

    @classmethod
    def setUpClass(cls):
        if not shutil.which('bash'):
            raise unittest.SkipTest('needs bash')

    def test_an_import_that_adds_no_row_fails_the_gate(self):
        self.assertEqual(import_problems(OWN_IMPORT), [])

    def test_a_mutant_of_every_import_check_fails_a_scenario(self):
        survivors = [name for name, old, new in self.MUTANTS if not import_problems(mutate(OWN_IMPORT, old, new))]
        self.assertEqual(survivors, [], 'mutants that no scenario notices')

    def test_both_gates_run_engine_on_a_read_only_root_and_look_for_the_row(self):
        for name, script in self.GATES:
            self.assertEqual(import_wiring_problems(script), [], name)
            for mutant, old, new in self.WIRING_MUTANTS:
                self.assertTrue(import_wiring_problems(mutate(script, old, new)), '%s: %s' % (name, mutant))


# --- the sandbox identity fixture, run for real -------------------------------------------------------------------------
ID_530 = 'b946c3b8d99d32998c8197d5dc905a6bddaa5d2f'
ID_540 = '1e672e735deaef5f96f66a89bd0c22fc7942f47a'
ID_AZ04 = 'aa7f6cc4b06396d69a498e5e0228649ad58f9729'
ID_NONE = '00' * 19 + '01'

PROGRAM = r'''
#include <stdint.h>
#include <stdio.h>
#include <string.h>
/* The three patch sites as the fixture sees them, each in a page of its own. */
__attribute__((section(".site53"), aligned(4096), used)) const volatile uint32_t site53[1024] = {[(0x3a6794 - 0x3a6000) / 4] = W53_0, [(0x3a6794 - 0x3a6000) / 4 + 1] = W53_1};
__attribute__((section(".site54"), aligned(4096), used)) const volatile uint32_t site54[1024] = {[(0x3d6df4 - 0x3d6000) / 4] = W54_0, [(0x3d6df4 - 0x3d6000) / 4 + 1] = W54_1};
__attribute__((section(".site04"), aligned(4096), used)) const volatile uint32_t site04[1024] = {[(0x5814e0 - 0x581000) / 4] = W04_0, [(0x5814e0 - 0x581000) / 4 + 1] = W04_1};
static void report(const char *tag, const volatile uint32_t *p) {
    char perms[8] = "?", line[512];
    FILE *m = fopen("/proc/self/maps", "r");
    while (m && fgets(line, sizeof line, m)) {
        unsigned long lo, hi;
        char pr[8];
        if (sscanf(line, "%lx-%lx %7s", &lo, &hi, pr) == 3 && (unsigned long)p >= lo && (unsigned long)p < hi) strcpy(perms, pr);
    }
    if (m) fclose(m);
    printf("%s %08x %08x %s\n", tag, (unsigned)p[0], (unsigned)p[1], perms);
}
int main(void) {
    report("site53", site53 + (0x3a6794 - 0x3a6000) / 4);
    report("site54", site54 + (0x3d6df4 - 0x3d6000) / 4);
    report("site04", site04 + (0x5814e0 - 0x581000) / 4);
    return 0;
}
'''


@unittest.skipUnless(platform.system() == 'Linux' and (shutil.which('gcc') or shutil.which('cc')), 'needs Linux and a native C compiler')
class IdentityFixtureBehaviourTests(unittest.TestCase):
    """cc-fit-identity.c preloaded into a PIE whose build id and bytes at the sites are chosen per test."""
    CC = shutil.which('gcc') or shutil.which('cc')
    ORIG_530 = (0xe16d42f4, 0xe3031e54)
    ORIG_540 = (0xe16d42f4, 0xe3011971)
    ORIG_AZ04 = (0xd503233f, 0xd10643ff)
    PATCHED = (0xe3a00001, 0xe12fff1e)
    PATCHED_AZ04 = (0x52800020, 0xd65f03c0)

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.exe = os.path.join(cls.tmp.name, 'Engine')
        cls.so = {}

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def build_fixture(self, source=None, path=None):
        key = (source, path)
        if key not in self.so:
            src = Path(self.tmp.name, 'fixture%d.c' % len(self.so))
            src.write_text(source if source is not None else FIXTURE.read_text())
            out = os.path.join(self.tmp.name, 'fixture%d.so' % len(self.so))
            r = subprocess.run([self.CC, '-O2', '-Wall', '-Wextra', '-Werror', '-shared', '-fPIC',
                                '-DCC_FIT_ENGINE_PATH="%s"' % (path or self.exe), '-o', out, str(src)], capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.so[key] = out
        return self.so[key]

    def run_program(self, build_id, w53, w54, w04=None, source=None, path=None):
        if w04 is None:
            w04 = self.ORIG_AZ04
        prog = Path(self.tmp.name, 'prog.c')
        prog.write_text(PROGRAM)
        defs = ['-DW53_0=0x%x' % w53[0], '-DW53_1=0x%x' % w53[1], '-DW54_0=0x%x' % w54[0], '-DW54_1=0x%x' % w54[1],
                '-DW04_0=0x%x' % w04[0], '-DW04_1=0x%x' % w04[1]]
        r = subprocess.run([self.CC, '-O1', '-pie', '-fPIE', *defs, '-Wl,-z,max-page-size=4096',
                            '-Wl,--section-start=.site53=0x3a6000', '-Wl,--section-start=.site54=0x3d6000', '-Wl,--section-start=.site04=0x581000',
                            '-Wl,--build-id=0x' + build_id, '-o', self.exe, str(prog)], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        r = subprocess.run([self.exe], capture_output=True, text=True, timeout=30,
                           env={'LD_PRELOAD': self.build_fixture(source, path)})
        words = {l.split()[0]: (int(l.split()[1], 16), int(l.split()[2], 16), l.split()[3]) for l in r.stdout.splitlines()}
        return r.returncode, words, r.stderr

    def test_the_program_without_the_fixture_is_untouched(self):
        # control: the test program itself, no LD_PRELOAD (a path that never matches)
        rc, words, _ = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, path='/nonexistent/Engine')
        self.assertEqual((rc, words['site54'][:2], words['site53'][:2]), (0, self.ORIG_540, self.ORIG_530))
        self.assertEqual(words['site04'][:2], self.ORIG_AZ04)

    def test_known_build_is_patched_and_its_page_is_read_execute_again(self):
        for build_id, site, orig, patched in ((ID_530, 'site53', self.ORIG_530, self.PATCHED),
                                              (ID_540, 'site54', self.ORIG_540, self.PATCHED),
                                              (ID_AZ04, 'site04', self.ORIG_AZ04, self.PATCHED_AZ04)):
            rc, words, err = self.run_program(build_id, self.ORIG_530, self.ORIG_540)
            self.assertEqual(rc, 0, err)
            self.assertEqual(words[site][:2], patched, site)
            self.assertEqual(words[site][2][:3], 'r-x', 'the page must be restored to read+execute, not left writable: ' + words[site][2])
            other = [x for x in ('site53', 'site54', 'site04') if x != site]
            self.assertTrue(all(words[x][:2] not in (self.PATCHED, self.PATCHED_AZ04) for x in other), 'the other build sites must not be touched')

    def test_unknown_build_exits_127_and_patches_nothing(self):
        rc, words, err = self.run_program(ID_NONE, self.ORIG_530, self.ORIG_540)
        self.assertEqual(rc, 127)
        self.assertIn('no table entry', err)
        self.assertEqual(words, {})  # it never reached main

    def test_a_site_whose_original_instructions_differ_exits_127_untouched(self):
        for second in (self.ORIG_530[1] ^ 1, 0):
            rc, words, err = self.run_program(ID_540, self.ORIG_530, (self.ORIG_540[0], second))
            self.assertEqual(rc, 127, err)
            self.assertIn('original instructions differ', err)
        # and the 5.3.0 words at the 5.4.0 site (a table whose sites were swapped) must be refused as well
        rc, _, err = self.run_program(ID_540, self.ORIG_530, self.ORIG_530)
        self.assertEqual(rc, 127, err)
        for second in (self.ORIG_AZ04[1] ^ 1, 0):
            rc, words, err = self.run_program(ID_AZ04, self.ORIG_530, self.ORIG_540, (self.ORIG_AZ04[0], second))
            self.assertEqual(rc, 127, err)
            self.assertIn('original instructions differ', err)
        rc, _, err = self.run_program(ID_AZ04, self.ORIG_530, self.ORIG_540, self.ORIG_540)
        self.assertEqual(rc, 127, err)

    def test_another_executable_is_left_alone(self):
        rc, words, err = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, path='/usr/Engine/Engine')
        self.assertEqual((rc, words['site54'][:2], words['site53'][:2], words['site04'][:2]), (0, self.ORIG_540, self.ORIG_530, self.ORIG_AZ04), err)

    MUTANTS = (
        ('unknown-build exit deleted', 'if (!base || !found) refuse("no table entry for this Engine build id");', ''),
        ('original-instruction check deleted', 'if (memcmp(at, found->expected, sizeof found->expected)) refuse("the original instructions differ at the site");', ''),
        ('page left writable', 'if (mprotect(start, page, PROT_READ | PROT_EXEC)) refuse("mprotect back to read-execute failed");', ''),
        ('path check deleted', 'if (strcmp(exe, CC_FIT_ENGINE_PATH)) return;', ''),
        ('5.4.0 build skipped again', '    dl_iterate_phdr(identify, NULL);\n', '    dl_iterate_phdr(identify, NULL);\n    if (found && found->site == 0x3d6df4) return;\n'),
        ('5.4.0 site wrong', '0x3d6df4, {0xe16d42f4, 0xe3011971}', '0x3a6794, {0xe16d42f4, 0xe3011971}'),
        ('AZ04 build skipped again', '    dl_iterate_phdr(identify, NULL);\n', '    dl_iterate_phdr(identify, NULL);\n    if (found && found->site == 0x5814e0) return;\n'),
        ('AZ04 site wrong', '0x5814e0, {0xd503233f, 0xd10643ff}', '0x3d6df4, {0xd503233f, 0xd10643ff}'),
    )

    def test_a_mutant_of_every_refusal_is_noticed(self):
        survivors = []
        for name, old, new in self.MUTANTS:
            src = FIXTURE.read_text()
            self.assertEqual(src.count(old), 1, name)
            mutant = src.replace(old, new)
            outcomes = []
            cases = ((ID_NONE, self.ORIG_530, self.ORIG_540, self.ORIG_AZ04),
                     (ID_540, self.ORIG_530, (self.ORIG_540[0], 0), self.ORIG_AZ04),
                     (ID_540, self.ORIG_530, self.ORIG_540, self.ORIG_AZ04),
                     (ID_530, self.ORIG_530, self.ORIG_540, self.ORIG_AZ04),
                     (ID_AZ04, self.ORIG_530, self.ORIG_540, self.ORIG_AZ04),
                     (ID_AZ04, self.ORIG_530, self.ORIG_540, (self.ORIG_AZ04[0], 0)))
            for args in cases:
                try:
                    rc, words, _ = self.run_program(*args, source=mutant)
                except (AssertionError, subprocess.SubprocessError):
                    outcomes.append(None)
                    continue
                outcomes.append((rc, words))
            other = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, source=mutant, path='/usr/Engine/Engine')
            good = [self.run_program(*a)[:2] for a in cases]
            good_other = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, path='/usr/Engine/Engine')[:2]
            if outcomes == [tuple(g) for g in good] and other[:2] == good_other:
                survivors.append(name)
        self.assertEqual(survivors, [], 'mutants the fixture tests do not notice')


class Prime4PlusReleaseTests(unittest.TestCase):
    def test_jc11s_armhf_image_and_release_url(self):
        tag = 'v5.4.0.5-r11'
        image = 'PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img'
        code = '\n'.join(['set -eu', shell_function(SCRIPT, 'model_setup'), shell_function(SCRIPT, 'asset_json'),
                          'PREFIX=PRIME4PLUS; model_setup', 'echo "$PRODUCT $COMPAT $GOARCH_PROBE $ELF_MACHINE"',
                          'asset_json "$1" "$2"'])
        board, asset = subprocess.check_output(['bash', '-c', code, 'gate', tag, image], text=True).splitlines()
        self.assertEqual(board, 'JC11S inmusic,jc11s arm 40')
        url = f'https://github.com/{GEN2_REPO}/releases/download/{tag}/{image}'
        self.assertEqual(json.loads(asset), {'name': image, 'browser_download_url': url})

    def test_only_the_fork_serves_the_mock_release(self):
        # Exercise the gate's real request handler without sockets or TLS fixtures.
        server = SCRIPT.split('cat > "$W/mock/server.py"', 1)[1]
        handler = server[server.index('class H('):server.index('\nsrv = ')]
        with tempfile.TemporaryDirectory() as directory:
            scope = dict(http=http, os=os, re=re, json=json, root=directory)
            exec(handler, scope)

            def get(path):
                reply = SimpleNamespace(path=path, send_error=lambda code: code, wfile=io.BytesIO(),
                                        send_response=lambda code: self.assertEqual(code, 200),
                                        send_header=lambda *args: None, end_headers=lambda: None)
                return scope['H'].reply(reply, True) or reply.wfile.getvalue().decode()

            # All the refusal cases have their own repository. Metadata must point
            # to that same repository, otherwise the updater refuses it too soon.
            for suffix in ('', '-installed', '-unsigned', '-badsig', '-edited', '-tampered', '-r3'):
                tag = 'v1' + suffix
                folder = Path(directory, 'assets', tag)
                folder.mkdir(parents=True)
                root = f'https://github.com/{GEN2_REPO}/releases/'
                names = ('test.img',) if suffix == '-unsigned' else ('test.img', 'SHA256SUMS.txt')
                for name in names:
                    (folder / name).write_text(f'{tag}/{name}')
                assets = [{'name': name, 'browser_download_url': f'{root}download/{tag}/{name}'} for name in names]
                release = dict(tag_name=tag, html_url=f'{root}tag/{tag}', assets=assets)
                filename = 'release-old.json' if suffix == '-installed' else f'release{suffix}.json'
                Path(directory, filename).write_text(json.dumps(release))

                repo = GEN2_REPO + suffix
                data = json.loads(get(f'/repos/{repo}/releases/latest'))
                self.assertEqual(data['html_url'], f'https://github.com/{repo}/releases/tag/{tag}')
                self.assertEqual(data['tag_name'], tag)
                self.assertEqual([a['name'] for a in data['assets']], list(names))
                for asset in data['assets']:
                    name = asset['name']
                    path = f'/{repo}/releases/download/{tag}/{name}'
                    self.assertEqual(asset['browser_download_url'], 'https://github.com' + path)
                    self.assertEqual(get(path), f'{tag}/{name}')
                    if suffix:
                        self.assertEqual(get(f'/{repo}/releases/download/v1/{name}'), 404)
                        self.assertEqual(get(f'/{GEN2_REPO}/releases/download/{tag}/{name}'), 404)
            self.assertEqual(get(f'/repos/{GEN1_MOCK}/releases/latest'), 404)
            self.assertEqual(get(f'/{GEN1_MOCK}/releases/download/v1/test.img'), 404)
            self.assertEqual(get(f'/repos/{GEN2_REPO}-old/releases/latest'), 404)
            self.assertEqual(get(f'/{GEN2_REPO}-unsigned/releases/download/v1-unsigned/SHA256SUMS.txt'), 404)


@unittest.skipUnless(platform.system() == 'Linux', 'GNU sed, as on the build host')
class AskRepoTests(unittest.TestCase):
    """2026-12-24, JP07: Engine's screen saved the playhead in the same twentieth of a second in which the gate took its mock repository out of
    settings.conf again. The save had read the file before, so the line came back and the next checks asked the wrong repository."""

    # stream-sync saves like this: it reads the file, changes something, and puts a new one in its place
    SAVE = 'late_save() { local old; old=$(cat "$1"); sleep 0.2; printf \'%s\\nplayhead=0.33\\n\' "$old" > "$1.new"; mv "$1.new" "$1"; }\n'
    START = 'printf \'lang=en\\nquality=flac\\n\' > conf\n'
    BACK = START + 'echo github_repo={repo}-installed >> conf\nlate_save conf & sleep 0.05\nask_repo conf; echo "rc=$?" > rc; wait\n'
    AWAY = START + 'late_save conf & sleep 0.05\nask_repo conf unsigned; echo "rc=$?" > rc; wait\n'

    def outcome(self, function, steps):
        with tempfile.TemporaryDirectory() as d:
            subprocess.run(['bash', '-c', 'set -u\n' + self.SAVE + function + '\n' + steps], cwd=d, check=True, timeout=30)
            return Path(d, 'rc').read_text().strip(), Path(d, 'conf').read_text().split()

    def test_a_save_in_between_neither_brings_the_line_back_nor_takes_it_away(self):
        for script, repo in ((SCRIPT_GEN1, GEN1_MOCK), (SCRIPT, GEN2_REPO)):
            function = shell_function(script, 'ask_repo')
            self.assertEqual(self.outcome(function, self.BACK.format(repo=repo)),
                             ('rc=0', ['lang=en', 'quality=flac', 'playhead=0.33']))
            rc, conf = self.outcome(function, self.AWAY)
            self.assertEqual((rc, sorted(conf)),
                             ('rc=0', [f'github_repo={repo}-unsigned', 'lang=en', 'playhead=0.33', 'quality=flac']))

    def test_looking_once_is_not_enough(self):
        for script, repo in ((SCRIPT_GEN1, GEN1_MOCK), (SCRIPT, GEN2_REPO)):
            once = mutate(shell_function(script, 'ask_repo'), 'for n in 1 2 3 4 5 6; do', 'for n in 1; do')
            self.assertIn(f'github_repo={repo}-installed', self.outcome(once, self.BACK.format(repo=repo))[1])
            self.assertNotIn(f'github_repo={repo}-unsigned', self.outcome(once, self.AWAY)[1])

    def test_both_gates_change_the_repository_in_no_other_way(self):
        self.assertEqual(shell_function(SCRIPT_GEN1, 'ask_repo').replace(GEN1_MOCK, GEN2_REPO),
                         shell_function(SCRIPT, 'ask_repo'))
        for script in (SCRIPT_GEN1, SCRIPT):
            rest = [l for l in code_lines(script.replace(shell_function(script, 'ask_repo'), '')) if 'github_repo=' in l]
            self.assertEqual(rest, [])
            self.assertEqual(len(re.findall(r'^ +ask_repo ', script, re.M)), 4)


if __name__ == '__main__':
    unittest.main()
