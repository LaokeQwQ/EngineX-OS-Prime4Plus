#!/usr/bin/env python3
"""Both release gates, and every new sandbox that runs the deck's Engine, run it with "/" read-only, as every deck does (#451).

From v5.4.0.3-r5 to v5.4.0.4-r3 the hook took the deck's own read-only "/" for a read-only stick, so no deck could add a file to its own library
and no streamed track ever got its Stems. Both release gates and all sandboxes were green, because their root file system was writable.
"""
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
TOOLS = HERE.parent
HELPER = HERE / 'deck-root.sh'

# Scripts whose root is still writable. This list only gets shorter: a new script calls deck_root_readonly. What these show about Engine's own
# library, or about anything that looks at how "/" is mounted, is not what a deck does.
STAND_IN = 'a stand-in program plays Engine (no library), and the test swaps that program while the units run'
TODO = 'not converted: made before the rule, not yet run with a read-only root'
DRIVES = 'a stand-in program plays Engine, and what is checked is how systemd leaves the drives behind, not Engine and not its library'
WRITABLE = {'az01-packer/pid1-stop-sandbox.sh': STAND_IN, 'az01-packer/power-off-sandbox.sh': DRIVES, 'shadow-twin/twin.py': TODO}
WRITABLE.update(('az01-packer/' + name, TODO) for name in (
    'boot-safety-sandbox.sh', 'browse-icon-sandbox.sh', 'cc-fit-sandbox.sh', 'cue-countdown-sandbox.sh', 'dvs-sandbox.sh',
    'fx-assign-badge-sandbox.sh', 'jog-scratch-sandbox.sh', 'layer-switch-sandbox.sh', 'mixstream-sandbox.sh', 'prime4_cdj_sandbox.sh',
    'restore-bpm-sandbox.sh', 'sclive-aux-sandbox.sh', 'shadow_render_sandbox.sh', 'share-decks-sandbox.sh', 'slot-icon-sandbox.sh',
    'stop-time-sandbox.sh', 'test_controller_qml_compile.sh', 'test_data_full_sandbox.sh', 'test_fx_selector_sandbox.sh',
    'test_search_fields_sandbox.sh', 'test_settings_click_restart_sandbox.sh', 'test_settings_click_sandbox.sh', 'tidal-stems-sandbox.sh',
))
# Fragments that another script writes into a sandbox of its own; the script that runs them is the one that is checked.
FRAGMENTS = {'az01-packer/settings-copy-guest.sh', 'az01-packer/sandbox-root.sh', 'az01-packer/deck-root.sh',
             'az01-packer/browse-storm-guest.sh'}  # the last one is read by ui-monkey.sh, whose root is mounted read-only

ROOT = r'''["']?\$(?:R|TARGET)["']?'''
CALL = re.compile(r'^(?!\s*#).*\bdeck_root_readonly "\$R"', re.M)
SOURCE = re.compile(r'^\s*\. "(?:\$REPO|\{REPO\})/tools/az01-packer/deck-root\.sh"$', re.M)
READONLY = re.compile(r'^\s*mount -o (?:loop,ro|remount,(?:ro,bind|bind,ro)) (?:"\$[A-Z_0-9]+(?:/[^"]*)?" )?%s$' % ROOT, re.M)
SHARED = re.compile(r'^\s*\. .*/sandbox-root\.sh"$', re.M)
STARTS = re.compile(r'^(?!\s*#).*(?:chroot "\$R" .*/usr/bin/dbus-daemon|in_root .*dbus-daemon|service /usr/Engine/Scripts/engine|/usr/Engine/Engine"? +"?[-$])', re.M)


def runs_engine(text):
    code = '\n'.join(l for l in text.splitlines() if not l.lstrip().startswith('#'))
    return 'chroot' in code and '/usr/Engine/' in code and 'mount' in code


def problem(text):
    """Why this script's Engine may run on a writable root, or None."""
    if SHARED.search(text):
        text = (HERE / 'sandbox-root.sh').read_text(encoding='utf-8')  # the set-up it shares makes the root
    call = CALL.search(text)
    if call:
        if not SOURCE.search(text, 0, call.start()):
            return 'deck_root_readonly is called before deck-root.sh is sourced'
        start = STARTS.search(text)
        if start and start.start() < call.start():
            return 'a program of the deck starts before deck_root_readonly: ' + start.group(0).strip()[:100]
        return None
    return None if READONLY.search(text) else 'never makes "$R" read-only'


def scripts():
    for path in sorted([*TOOLS.rglob('*.sh'), TOOLS / 'shadow-twin/twin.py']):
        name = path.relative_to(TOOLS).as_posix()
        if name not in FRAGMENTS and runs_engine(path.read_text(encoding='utf-8')):
            yield name, path.read_text(encoding='utf-8')


class DecksRootRuleTests(unittest.TestCase):
    def test_no_unlisted_script_runs_engine_on_a_writable_root(self):
        found = dict(scripts())
        self.assertGreater(len(found), 25, 'the search for scripts that run Engine finds too few')
        for must in ('release-gate.sh', 'release-gate-gen2.sh', 'doc-shots.sh', 'boot-safety-sandbox.sh', 'dvs-sandbox.sh'):
            self.assertIn('az01-packer/' + must, found)
        for gate in ('release-gate.sh', 'release-gate-gen2.sh'):
            self.assertNotIn('az01-packer/' + gate, WRITABLE)
        self.assertIn('shadow-twin/twin.py', found)
        bad = {n: problem(t) for n, t in found.items() if n not in WRITABLE and problem(t)}
        self.assertEqual(bad, {}, 'source deck-root.sh and call deck_root_readonly "$R" as the last step before the first program of the deck')

    def test_the_exceptions_are_still_needed(self):
        found = dict(scripts())
        for name in WRITABLE:
            if name not in found:
                continue  # a script another branch adds or has removed
            self.assertIsNotNone(problem(found[name]), name + ' has a read-only root now: take it off the list')

    def test_the_rule_notices_a_writable_root(self):
        good = ('mount -o loop "$W/rootfs.ext2" "$R"\n. "$REPO/tools/az01-packer/deck-root.sh"\ndeck_root_readonly "$R"\n'
                'chroot "$R" /usr/bin/dbus-daemon --system\nchroot "$R" /usr/Engine/Engine -d0\n')
        self.assertIsNone(problem(good))
        self.assertIsNone(problem('mount -o loop,ro "$W/rootfs.ext2" "$R"\nchroot "$R" /usr/Engine/Engine -d0\n'))
        for bad in (good.replace('deck_root_readonly', '# deck_root_readonly'), good.replace('. "$REPO', '# . "$REPO'),
                    good.replace('deck_root_readonly "$R"\n', '') + 'deck_root_readonly "$R"\n',
                    good.replace('. "$REPO/tools/az01-packer/deck-root.sh"\ndeck_root_readonly "$R"\n', ''),
                    'mount -o loop,ro "$W/rootfs.ext2" "$L"\nmount -t overlay overlay -o "lowerdir=$L" "$R"\nchroot "$R" /usr/Engine/Engine -d0\n'):
            self.assertIsNotNone(problem(bad), bad)


@unittest.skipUnless(shutil.which('unshare') and shutil.which('findmnt') and hasattr(os, 'geteuid') and os.geteuid() == 0, 'needs Linux and root')
class DeckRootTests(unittest.TestCase):
    """deck_root_readonly on a real file system, in a mount namespace of its own."""

    PREPARE = '''set -eu
mount --make-rprivate /
T=$1; R=$T/root; mkdir -p "$R"
mount -t tmpfs tmpfs "$R"
mkdir -p "$R"/etc "$R"/usr "$R"/data "$R"/tmp "$R"/run "$R"/var/lib/dbus "$R"/var/cache "$R"/var/volatile "$R"/srv "$R"/media
echo id > "$R/var/lib/dbus/machine-id"; ln -s volatile/log "$R/var/log"
. "$2"
wr() { if ( : > "$R$1/probe" ) 2>/dev/null; then rm -f "$R$1/probe"; echo "$1 writable"; else echo "$1 read-only"; fi; }
'''

    def run_bash(self, body):
        with tempfile.TemporaryDirectory() as tmp:
            r = subprocess.run(['unshare', '-m', 'bash', '-c', self.PREPARE + body, 'x', tmp, str(HELPER)], capture_output=True, text=True, timeout=60)
        return r.returncode, r.stdout.splitlines(), r.stderr

    REPORT = 'for p in "" /etc /usr /var /data /tmp /run /var/lib /var/cache /var/volatile /srv /media; do wr "$p"; done\ncat "$R/var/lib/dbus/machine-id"\n'
    EXPECTED = [' read-only', '/etc read-only', '/usr read-only', '/var read-only'] + [
        p + ' writable' for p in ('/data', '/tmp', '/run', '/var/lib', '/var/cache', '/var/volatile', '/srv', '/media')] + ['id']

    def test_only_the_decks_writable_directories_can_be_written(self):
        rc, out, err = self.run_bash('mount -t tmpfs tmpfs "$R/data"; mount -t tmpfs tmpfs "$R/tmp"\ndeck_root_readonly "$R"\n' + self.REPORT)
        self.assertEqual((rc, out), (0, self.EXPECTED), err)

    def test_the_file_a_deck_could_not_write_fails_with_erofs(self):
        rc, out, err = self.run_bash('deck_root_readonly "$R"\npython3 -I -c "import os,sys; print(bool(os.statvfs(sys.argv[1]).f_flag & os.ST_RDONLY), '
                                     'bool(os.statvfs(sys.argv[1]+\'/data\').f_flag & os.ST_RDONLY))" "$R"\n')
        self.assertEqual((rc, out), (0, ['True False']), err)  # what the hook of #451 asked

    def test_an_image_mounted_read_only_gets_the_same_writable_directories(self):
        rc, out, err = self.run_bash('mount -o remount,ro "$R"; mount -t tmpfs tmpfs "$R/data"\ndeck_root_readonly "$R"\n' + self.REPORT)
        self.assertEqual((rc, out), (0, self.EXPECTED), err)

    def test_a_read_only_image_without_data_is_refused(self):
        rc, _, err = self.run_bash('mount -o remount,ro "$R"\ndeck_root_readonly "$R"\necho reached\n')
        self.assertNotEqual(rc, 0)
        self.assertIn('mount /data before', err)

    def test_a_mount_the_sandbox_made_itself_is_kept(self):
        rc, out, err = self.run_bash('mkdir "$R/etc/own"; mount -t tmpfs tmpfs "$R/etc/own"; echo x > "$R/etc/own/f"\n'
                                     'deck_root_readonly "$R"\nwr /etc; wr /etc/own; cat "$R/etc/own/f"\n')
        self.assertEqual((rc, out), (0, ['/etc read-only', '/etc/own writable', 'x']), err)

    def test_twice_is_the_same_as_once(self):
        rc, out, err = self.run_bash('mount -t tmpfs tmpfs "$R/data"\ndeck_root_readonly "$R"; deck_root_readonly "$R"\n' + self.REPORT)
        self.assertEqual((rc, out), (0, self.EXPECTED), err)


if __name__ == '__main__':
    unittest.main()
