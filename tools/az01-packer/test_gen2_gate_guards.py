"""Behavioural tests of the guards of release-gate-gen2.sh and of the sandbox identity fixture, each with mutants that must fail.

The gate script is a program, not a library, so the functions under test are cut out of it by name and run under bash with
stubbed `check` / `pass` / `fail` / `note`. Every guard is then exercised with the situation it exists for, and a table of
mutants (the guard weakened, inverted, deleted or commented out) has to make at least one of those situations fail. A test
that still passes on a mutant of its own guard would only be checking text.

The identity fixture is compiled natively with the host gcc and run on a small PIE test program whose build id, memory at the
patch site and path are those of the situation tested (Linux with gcc only; skipped elsewhere).
"""
import os
import platform
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCRIPT = (HERE / 'release-gate-gen2.sh').read_text()
FIXTURE = HERE / 'cc-fit-identity.c'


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

FUNCTIONS = ('engine_checks', 'engine_ui_reached', 'set_engine_ui', 'stock_qml_cached', 'stale_cache_seed',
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
    # --- engine_ui_reached / the live-UI checks
    s = sc('armhf-dead-testapp')
    expect(s['kv'].get('ui') == '1' and has(s, 'FAIL', 'engine still running') and has(s, 'FAIL', 'render probe reported')
           and not has(s, 'INFO', 'not covered'), 'armhf with a dead Engine must FAIL its live-UI checks')
    s = sc('az04-testapp')
    expect(s['kv'].get('ui') == '0' and has(s, 'INFO', 'liveness is not covered') and has(s, 'INFO', 'rendered screens are not')
           and not any(has(s, 'FAIL', t) for t in live), 'AZ04 stopped at TestApp with no probe line is reported as not covered, not failed')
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
    expect(s['kv'].get('rc') == '1' and s['kv'].get('planted') == '0' and has(s, 'INFO', 'AZ04 stock Engine never reached its UI')
           and not any(l.startswith(('PASS', 'FAIL')) for l in s['lines']), 'AZ04: nothing planted, reported as not covered')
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
        # engine_ui_reached and its wiring
        ('AZ04 condition dropped', '    [ "$AZ04" = 1 ] || return 0\n', '    :\n'),
        ('probe line test inverted (&& -> ||)', '''    grep -aq 'SCPROBE' "$1" && return 0\n''', '''    grep -aq 'SCPROBE' "$1" || return 0\n'''),
        ('probe line test deleted', '''    grep -aq 'SCPROBE' "$1" && return 0\n''', '    :\n'),
        ('TestApp test inverted (|| -> &&)', '''    grep -aq 'Engine quit with reason: TestApp' "$1" || return 0\n''',
         '''    grep -aq 'Engine quit with reason: TestApp' "$1" && return 0\n'''),
        ('TestApp test deleted', '''    grep -aq 'Engine quit with reason: TestApp' "$1" || return 0\n''', '    :\n'),
        ('TestApp test negated', '''    grep -aq 'Engine quit with reason: TestApp' "$1" || return 0\n''',
         '''    ! grep -aq 'Engine quit with reason: TestApp' "$1" || return 0\n'''),
        ('set_engine_ui inverted', 'if engine_ui_reached "$1"; then', 'if ! engine_ui_reached "$1"; then'),
        ('probe block keyed on AZ04 again', '''    if [ "$ENGINE_UI" = 1 ]; then\n        check "$name: render probe reported''',
         '''    if [ "$AZ04" = 0 ]; then\n        check "$name: render probe reported'''),
        ('liveness exemption for every phase', '''        [ "$v" != engine ] || [ "$ENGINE_UI" = 1 ] || {''', '''        [ "$v" != engine ] || [ "$ENGINE_UI" = 7 ] || {'''),
        ('liveness exemption always on', '''        [ "$v" != engine ] || [ "$ENGINE_UI" = 1 ] || {''', '''        [ "$v" != engine ] || {'''),
        # stale_cache_seed
        ('planted cache reported as a pass', '        fail "new: the stock Engine run did not cache StreamingServices.qml',
         '        pass "new: the stock Engine run did not cache StreamingServices.qml'),
        ('planted cache not planted', '''        printf 'stock-qml-cache\\n' > ''', '''        : > /dev/null # '''),
        ('AZ04 skip applied to armhf', '    if [ "$AZ04" = 1 ] && ! wait_for', '    if [ "$AZ04" = 0 ] && ! wait_for'),
        ('AZ04 skip dropped', '    if [ "$AZ04" = 1 ] && ! wait_for "${GATE_AZ04_STOCK_WAIT:-60}" stock_qml_cached "$qmlc"; then',
         '    if false; then'),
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


# --- the sandbox identity fixture, run for real -------------------------------------------------------------------------
ID_530 = 'b946c3b8d99d32998c8197d5dc905a6bddaa5d2f'
ID_540 = '1e672e735deaef5f96f66a89bd0c22fc7942f47a'
ID_NONE = '00' * 19 + '01'

PROGRAM = r'''
#include <stdint.h>
#include <stdio.h>
#include <string.h>
/* The two patch sites as the fixture sees them: PIE base + 0x3a6794 and + 0x3d6df4, each in a page of its own. */
__attribute__((section(".site53"), aligned(4096), used)) const volatile uint32_t site53[1024] = {[(0x3a6794 - 0x3a6000) / 4] = W53_0, [(0x3a6794 - 0x3a6000) / 4 + 1] = W53_1};
__attribute__((section(".site54"), aligned(4096), used)) const volatile uint32_t site54[1024] = {[(0x3d6df4 - 0x3d6000) / 4] = W54_0, [(0x3d6df4 - 0x3d6000) / 4 + 1] = W54_1};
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
    return 0;
}
'''


@unittest.skipUnless(platform.system() == 'Linux' and (shutil.which('gcc') or shutil.which('cc')), 'needs Linux and a native C compiler')
class IdentityFixtureBehaviourTests(unittest.TestCase):
    """cc-fit-identity.c preloaded into a PIE whose build id and bytes at the sites are chosen per test."""
    CC = shutil.which('gcc') or shutil.which('cc')
    ORIG_530 = (0xe16d42f4, 0xe3031e54)
    ORIG_540 = (0xe16d42f4, 0xe3011971)
    PATCHED = (0xe3a00001, 0xe12fff1e)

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

    def run_program(self, build_id, w53, w54, source=None, path=None):
        prog = Path(self.tmp.name, 'prog.c')
        prog.write_text(PROGRAM)
        defs = ['-DW53_0=0x%x' % w53[0], '-DW53_1=0x%x' % w53[1], '-DW54_0=0x%x' % w54[0], '-DW54_1=0x%x' % w54[1]]
        r = subprocess.run([self.CC, '-O1', '-pie', '-fPIE', *defs, '-Wl,-z,max-page-size=4096',
                            '-Wl,--section-start=.site53=0x3a6000', '-Wl,--section-start=.site54=0x3d6000',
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

    def test_known_build_is_patched_and_its_page_is_read_execute_again(self):
        for build_id, site, orig in ((ID_530, 'site53', self.ORIG_530), (ID_540, 'site54', self.ORIG_540)):
            rc, words, err = self.run_program(build_id, self.ORIG_530, self.ORIG_540)
            self.assertEqual(rc, 0, err)
            self.assertEqual(words[site][:2], self.PATCHED, site)
            self.assertEqual(words[site][2][:3], 'r-x', 'the page must be restored to read+execute, not left writable: ' + words[site][2])
            other = 'site54' if site == 'site53' else 'site53'
            self.assertNotEqual(words[other][:2], self.PATCHED, 'the other build\'s site must not be touched')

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

    def test_another_executable_is_left_alone(self):
        rc, words, err = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, path='/usr/Engine/Engine')
        self.assertEqual((rc, words['site54'][:2], words['site53'][:2]), (0, self.ORIG_540, self.ORIG_530), err)

    MUTANTS = (
        ('unknown-build exit deleted', 'if (!base || !found) refuse("no table entry for this Engine build id");', ''),
        ('original-instruction check deleted', 'if (memcmp(at, found->expected, sizeof found->expected)) refuse("the original instructions differ at the site");', ''),
        ('page left writable', 'if (mprotect(start, page, PROT_READ | PROT_EXEC)) refuse("mprotect back to read-execute failed");', ''),
        ('path check deleted', 'if (strcmp(exe, CC_FIT_ENGINE_PATH)) return;', ''),
        ('5.4.0 build skipped again', '    dl_iterate_phdr(identify, NULL);\n', '    dl_iterate_phdr(identify, NULL);\n    if (found && found->site == 0x3d6df4) return;\n'),
        ('5.4.0 site wrong', '0x3d6df4, {0xe16d42f4, 0xe3011971}', '0x3a6794, {0xe16d42f4, 0xe3011971}'),
    )

    def test_a_mutant_of_every_refusal_is_noticed(self):
        survivors = []
        for name, old, new in self.MUTANTS:
            src = FIXTURE.read_text()
            self.assertEqual(src.count(old), 1, name)
            mutant = src.replace(old, new)
            outcomes = []
            for args in ((ID_NONE, self.ORIG_530, self.ORIG_540), (ID_540, self.ORIG_530, (self.ORIG_540[0], 0)),
                         (ID_540, self.ORIG_530, self.ORIG_540), (ID_530, self.ORIG_530, self.ORIG_540)):
                try:
                    rc, words, _ = self.run_program(*args, source=mutant)
                except (AssertionError, subprocess.SubprocessError):
                    outcomes.append(None)
                    continue
                outcomes.append((rc, words))
            other = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, source=mutant, path='/usr/Engine/Engine')
            good = [self.run_program(*a)[:2] for a in ((ID_NONE, self.ORIG_530, self.ORIG_540), (ID_540, self.ORIG_530, (self.ORIG_540[0], 0)),
                                                       (ID_540, self.ORIG_530, self.ORIG_540), (ID_530, self.ORIG_530, self.ORIG_540))]
            good_other = self.run_program(ID_540, self.ORIG_530, self.ORIG_540, path='/usr/Engine/Engine')[:2]
            if outcomes == [tuple(g) for g in good] and other[:2] == good_other:
                survivors.append(name)
        self.assertEqual(survivors, [], 'mutants the fixture tests do not notice')


if __name__ == '__main__':
    unittest.main()
