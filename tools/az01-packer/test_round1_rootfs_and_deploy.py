#!/usr/bin/env python3
"""Regression tests for Round 1 rootfs-overlay and deploy fixes."""
import os
import shutil
import subprocess
import tempfile
import time
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
PERF_TUNE = REPO / 'rootfs-overlay/usr/local/bin/enginex-perf-tune'
SD_HS = REPO / 'rootfs-overlay/usr/local/bin/enginex-sd-highspeed'
UI_GUARD = REPO / 'rootfs-overlay/etc/enginex/engine-ui-guard'
MIGRATION = REPO / 'rootfs-overlay/usr/libexec/enginex-migration'
USB_AUDIO = REPO / 'rootfs-overlay/usr/sbin/enginex-usb-audio'
STORAGE = REPO / 'rootfs-overlay/usr/local/bin/enginex-storage-mount'
RELAY_MIGRATE = REPO / 'deploy/relay-host/migrate.sh'


class Round1RootfsAndDeployTests(unittest.TestCase):
    def test_perf_tune_set_wifi_ps_falls_back_to_gen2_sibling_suite(self):
        with tempfile.TemporaryDirectory(prefix='r1-perftune-') as td:
            root = Path(td)
            bundle_bin = root / 'bundle/bin'
            bundle_bin.mkdir(parents=True)
            shutil.copy2(PERF_TUNE, bundle_bin / 'enginex-perf-tune')
            shutil.copy2(MIGRATION, bundle_bin / 'enginex-migration')
            iw_log = root / 'iw.log'
            suite = bundle_bin / 'enginex-suite'
            suite.write_text(f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{iw_log}"\n')
            suite.chmod(0o755)

            sys_root = root / 'sys'
            (sys_root / 'class/net/wlan0').mkdir(parents=True)
            (sys_root / 'class/power_supply/BAT0').mkdir(parents=True)
            (sys_root / 'class/power_supply/BAT0/type').write_text('Battery\n')
            (sys_root / 'class/power_supply/BAT0/status').write_text('Discharging\n')
            proc_root = root / 'proc'
            proc_root.mkdir()

            # PATH without iw or enginex-suite-exec so only sibling enginex-suite is available.
            clean_bin = root / 'clean-bin'
            clean_bin.mkdir()
            for cmd in ('sh', 'cat', 'printf', 'dirname', 'mkdir', 'tr', 'sort', 'awk'):
                found = shutil.which(cmd)
                if found:
                    (clean_bin / cmd).symlink_to(found)
            env = {
                'PATH': str(clean_bin),
                'ENGINEX_MIGRATION': str(root / 'missing-migration'),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_PROC_ROOT': str(proc_root),
                'ENGINEX_UI_DIR': str(root / 'ui'),
                'ENGINEX_PRIMARY_UI_DIR': str(root / 'ui'),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_POWER_STATE_FILE': str(root / 'state'),
            }
            r = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune')],
                               env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(iw_log.read_text().splitlines(), ['iw dev wlan0 set power_save on'])

            # Switch to mains -> power_save off.
            (sys_root / 'class/power_supply/BAT0/status').write_text('Full\n')
            (sys_root / 'class/power_supply/AC').mkdir(parents=True)
            (sys_root / 'class/power_supply/AC/type').write_text('Mains\n')
            (sys_root / 'class/power_supply/AC/online').write_text('1\n')
            r2 = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune')],
                                env=env, capture_output=True, text=True)
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertEqual(iw_log.read_text().splitlines(), [
                'iw dev wlan0 set power_save on',
                'iw dev wlan0 set power_save off',
            ])

    def _sdhs_setup(self, root: Path):
        for sub in ('sys/class/mmc_host/mmc1/device', 'sys/bus/mmc/devices/mmc1:aaaa/block/mmcblk1',
                    'sys/bus/mmc/devices/mmc1:aaaa/power', 'dbg/mmc1', 'dev', 'run', 'ui', 'dt/mmc@ff0c0000', 'bin'):
            (root / sub).mkdir(parents=True, exist_ok=True)
        (root / 'dt/mmc@ff0c0000/cd-gpios').write_bytes(b'')
        (root / 'sys/class/mmc_host/mmc1/device/of_node').symlink_to(root / 'dt/mmc@ff0c0000')
        (root / 'dbg/mmc1/caps').write_text('0x80000001\n')
        (root / 'dbg/mmc1/ios').write_text('timing spec:\t0 (legacy)\n')
        (root / 'sys/bus/mmc/devices/mmc1:aaaa/type').write_text('SD\n')
        (root / 'dev/mmcblk1').write_bytes(b'\x00' * 8192)
        (root / 'compatible').write_text('inmusic,jp07\x00rockchip,rk3288\x00')
        (root / 'ui/settings.conf').write_text('sd_high_speed=1\n')
        dmesg = root / 'bin/dmesg'
        dmesg.write_text('#!/bin/sh\ncat "$SDHS_DMESG"\n')
        dmesg.chmod(0o755)
        return {
            'PATH': f"{root / 'bin'}:{os.environ.get('PATH', '/usr/bin:/bin')}",
            'ENGINEX_MIGRATION': str(MIGRATION),
            'ENGINEX_SYS_ROOT': str(root / 'sys'),
            'ENGINEX_DEBUGFS_ROOT': str(root / 'dbg'),
            'ENGINEX_DEV_ROOT': str(root / 'dev'),
            'ENGINEX_RUN_ROOT': str(root / 'run'),
            'ENGINEX_UI_DIR': str(root / 'ui'),
            'ENGINEX_DT_COMPAT': str(root / 'compatible'),
            'ENGINEX_DMESG_CMD': str(dmesg),
            'ENGINEX_MMC_AUTOSUSPEND_WAIT': '0',
            'ENGINEX_MMC_SETTLE_WAIT': '0',
            'SDHS_DMESG': str(root / 'dmesg.log'),
        }

    def test_sd_highspeed_dmesg_ring_wrap_and_busy_card_defer(self):
        # 1. Ring-buffer wrap: before has 3 lines, after ALSO has 3 lines (oldest dropped, new mmc error added).
        with tempfile.TemporaryDirectory(prefix='r1-sdhs-wrap-') as td:
            root = Path(td)
            env = self._sdhs_setup(root)
            (root / 'dmesg.log').write_text(
                '[   10.000001] boot line 1\n'
                '[   11.000002] boot line 2\n'
                '[   12.000003] boot line 3\n'
            )
            dd_mock = root / 'bin/dd'
            dd_mock.write_text(
                '#!/bin/sh\n'
                'if grep -qx 0x80000085 "$SDHS_CAP" 2>/dev/null; then\n'
                '  printf "[   11.000002] boot line 2\\n[   12.000003] boot line 3\\n[   15.000004] mmc1: error -110 whilst initialising SD card\\n" > "$SDHS_DMESG"\n'
                'fi\n'
                'exec /bin/dd "$@"\n'
            )
            dd_mock.chmod(0o755)
            env['SDHS_CAP'] = str(root / 'dbg/mmc1/caps')
            r = subprocess.run(['sh', str(SD_HS), 'apply', '1'], env=env, capture_output=True, text=True)
            self.assertNotEqual(r.returncode, 0, 'ring-wrapped mmc error must be detected and reverted')
            self.assertEqual((root / 'dbg/mmc1/caps').read_text().strip(), '0x80000001')
            self.assertEqual((root / 'run/sd-highspeed.state').read_text().strip(), 'error')

        # 2. Old pre-existing mmc error before PM cycle must NOT false-trigger even if buffer shrinks.
        with tempfile.TemporaryDirectory(prefix='r1-sdhs-olderr-') as td:
            root = Path(td)
            env = self._sdhs_setup(root)
            (root / 'dmesg.log').write_text(
                '[   10.000001] mmc1: old error from earlier stick\n'
                '[   11.000002] unrelated line\n'
                '[   12.000003] ready\n'
            )
            dd_mock = root / 'bin/dd'
            dd_mock.write_text(
                '#!/bin/sh\n'
                'if grep -qx 0x80000085 "$SDHS_CAP" 2>/dev/null; then\n'
                '  printf "[   10.000001] mmc1: old error from earlier stick\\n[   12.000003] ready\\n" > "$SDHS_DMESG"\n'
                '  printf "timing spec:\\t2 (sd high-speed)\\n" > "$SDHS_IOS"\n'
                'fi\n'
                'exec /bin/dd "$@"\n'
            )
            dd_mock.chmod(0o755)
            env['SDHS_CAP'] = str(root / 'dbg/mmc1/caps')
            env['SDHS_IOS'] = str(root / 'dbg/mmc1/ios')
            r = subprocess.run(['sh', str(SD_HS), 'boot'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual((root / 'run/sd-highspeed.state').read_text().strip(), 'active')

        # 3. Card stays runtime_status=active without entering high-speed -> deferred (NOT active/boot-done).
        with tempfile.TemporaryDirectory(prefix='r1-sdhs-busy-') as td:
            root = Path(td)
            env = self._sdhs_setup(root)
            (root / 'dmesg.log').write_text('')
            (root / 'sys/bus/mmc/devices/mmc1:aaaa/power/runtime_status').write_text('active\n')
            r = subprocess.run(['sh', str(SD_HS), 'boot'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual((root / 'run/sd-highspeed.state').read_text().strip(), 'deferred')
            self.assertTrue((root / 'run/sd-highspeed.deferred').is_file())
            self.assertFalse((root / 'run/sd-highspeed.boot-done').exists())

    def test_engine_ui_guard_skips_cp_when_unchanged_and_guards_awk_truncation(self):
        with tempfile.TemporaryDirectory(prefix='r1-guard-') as td:
            root = Path(td)
            ui = root / 'ui'
            state = root / 'state'
            ui.mkdir()
            state.mkdir()
            (ui / 'settings.conf').write_text('four_deck_waveform=1\nengine_lighting=1\n')
            gui_json = (
                '{\n'
                '  "data": {"GUI": {"childorder": ["SoundSwitchViewEnabled", "ShowLayerB"], '
                '"children": {"SoundSwitchViewEnabled": {"state": true, "type": 1}, '
                '"ShowLayerB": {"state": true, "type": 1}}, "type": "Node"}}\n'
                '}\n'
            )
            (state / 'PlanckGuiState.json').write_text(gui_json)
            (state / 'PlanckClientState.json').write_text(
                '{\n  "PlayerColor3": {"color": "#ff02c63e"},\n  "PlayerColor4": {"color": "#ff02c63e"}\n}\n'
            )

            # Spy on cp so any unnecessary cp -p on unchanged files fails.
            spy_bin = root / 'bin'
            spy_bin.mkdir()
            cp_log = root / 'cp.log'
            real_cp = shutil.which('cp')
            (spy_bin / 'cp').write_text(f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{cp_log}"\nexec "{real_cp}" "$@"\n')
            (spy_bin / 'cp').chmod(0o755)

            env = {
                **os.environ,
                'PATH': f"{spy_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_UI_DIR': str(ui),
                'ENGINEX_PRIMARY_UI_DIR': str(ui),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy'),
                'ENGINEX_STATE_DIR': str(state),
                'ENGINEX_PLANCK_STATE': str(state / 'PlanckClientState.json'),
                'ENGINEX_ASSIGNMENT_DIR': str(root / 'no-assign'),
                'ENGINEX_ASSIGNMENT_PATCHED': str(root / 'patched'),
                'ENGINEX_ENGINE_GUARDIAN': str(root / 'no-guardian'),
                'ENGINEX_STREAMING_ACCOUNTS': str(root / 'no-accounts.json'),
            }
            r = subprocess.run(['sh', str(UI_GUARD), 'settings'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(cp_log.exists(), f'cp should not run when state files are unchanged: {cp_log.read_text() if cp_log.exists() else ""}')

            # Simulate BusyBox awk exiting 0 with truncated output when stdout is a file (not pipe).
            (ui / 'settings.conf').write_text('four_deck_waveform=1\nengine_lighting=0\n')
            (state / 'PlanckGuiState.json').write_text(gui_json)
            real_awk = shutil.which('awk')
            trunc_bin = root / 'trunc-bin'
            trunc_bin.mkdir()
            (trunc_bin / 'awk').write_text(
                '#!/bin/sh\n'
                f'out=$("{real_awk}" "$@")\n'
                'rc=$?\n'
                'if [ -t 1 ] || [ -p /dev/stdout ]; then\n'
                '  printf "%s\\n" "$out"\n'
                'else\n'
                '  printf "%s" "$out" | head -c 20\n'
                'fi\n'
                'exit 0\n'
            )
            (trunc_bin / 'awk').chmod(0o755)
            env_trunc = {**env, 'PATH': f"{trunc_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}"}
            r2 = subprocess.run(['sh', str(UI_GUARD), 'settings'], env=env_trunc, capture_output=True, text=True)
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertEqual((state / 'PlanckGuiState.json').read_text(), gui_json)
            self.assertFalse((state / 'PlanckGuiState.json.tmp').exists())

    def test_usb_audio_uac2_playback_attrs_bind_failures_and_alsaloop_detach(self):
        with tempfile.TemporaryDirectory(prefix='r1-usbaudio-') as td:
            root = Path(td)
            cfg = root / 'configfs'
            udc = root / 'udc'
            (cfg / 'usb_gadget').mkdir(parents=True)
            (udc / 'fe800000.usb').mkdir(parents=True)
            env = {
                **os.environ,
                'ENGINEX_CONFIGFS': str(cfg),
                'ENGINEX_UDC_CLASS': str(udc),
                'ENGINEX_USB_AUDIO_PIDFILE': str(root / 'usb.pid'),
            }
            r = subprocess.run(['sh', str(USB_AUDIO), 'enable-uac2', '96000'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            fn = cfg / 'usb_gadget/enginex_uac2/functions/uac2.usb0'
            for attr, val in (('c_chmask', '3'), ('c_srate', '96000'), ('c_ssize', '3'),
                              ('p_chmask', '3'), ('p_srate', '96000'), ('p_ssize', '3')):
                self.assertEqual((fn / attr).read_text().strip(), val, attr)

            # Idempotent re-enable at same rate succeeds; changing rate updates both c_srate and p_srate.
            r_same = subprocess.run(['sh', str(USB_AUDIO), 'enable-uac2', '96000'], env=env, capture_output=True, text=True)
            self.assertEqual(r_same.returncode, 0, r_same.stderr)
            r_44 = subprocess.run(['sh', str(USB_AUDIO), 'enable-uac2', '44100'], env=env, capture_output=True, text=True)
            self.assertEqual(r_44.returncode, 0, r_44.stderr)
            self.assertEqual((fn / 'c_srate').read_text().strip(), '44100')
            self.assertEqual((fn / 'p_srate').read_text().strip(), '44100')

            # Empty UDC directory must fail nonzero.
            empty_udc = root / 'empty-udc'
            empty_udc.mkdir()
            r_no_udc = subprocess.run(['sh', str(USB_AUDIO), 'enable-uac2', '48000'],
                                      env={**env, 'ENGINEX_UDC_CLASS': str(empty_udc)},
                                      capture_output=True, text=True)
            self.assertNotEqual(r_no_udc.returncode, 0)

            # Empty UDC readback (simulating /dev/null or rejected kernel bind) must fail nonzero.
            udc_file = cfg / 'usb_gadget/enginex_uac2/UDC'
            udc_file.unlink()
            udc_file.symlink_to('/dev/null')
            r_empty = subprocess.run(['sh', str(USB_AUDIO), 'enable-uac2', '48000'], env=env, capture_output=True, text=True)
            self.assertNotEqual(r_empty.returncode, 0)

            # route-dac must detach alsaloop stdio so caller pipe returns immediately instead of hanging.
            fake_bin = root / 'bin'
            fake_bin.mkdir()
            (fake_bin / 'alsaloop').write_text('#!/bin/sh\nsleep 30\n')
            (fake_bin / 'alsaloop').chmod(0o755)
            t0 = time.monotonic()
            r_route = subprocess.run(
                ['sh', str(USB_AUDIO), 'route-dac', 'hw:2,0'],
                env={**env, 'PATH': f"{fake_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}"},
                capture_output=True, text=True, timeout=5,
            )
            elapsed = time.monotonic() - t0
            self.assertEqual(r_route.returncode, 0, r_route.stderr)
            self.assertLess(elapsed, 3.0)
            # Clean up background fake alsaloop.
            pid_file = root / 'usb.pid'
            if pid_file.is_file():
                pid = int(pid_file.read_text().strip())
                try:
                    os.kill(pid, 15)
                except ProcessLookupError:
                    pass

    def test_storage_mount_skips_unformatted_gpt_partition_without_waiting(self):
        with tempfile.TemporaryDirectory(prefix='r1-storage-') as td:
            root = Path(td)
            fake_bin = root / 'bin'
            fake_bin.mkdir()
            (fake_bin / 'blkid').write_text(
                '#!/bin/sh\n'
                'case "$*" in *sda1) exit 2 ;; *sda2) printf "swap\\n" ;; *sda3) printf "exfat\\n" ;; esac\n'
            )
            (fake_bin / 'findmnt').write_text(
                '#!/bin/sh\n'
                'case "$*" in *sda3*) printf "/media/SSD\\n"; exit 0 ;; esac\n'
                'exit 1\n'
            )
            for p in (fake_bin / 'blkid', fake_bin / 'findmnt'):
                p.chmod(0o755)
            env = {
                **os.environ,
                'PATH': f"{fake_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                'ENGINEX_SYS_ROOT': str(root / 'sys'),
                'ENGINEX_RUN_ROOT': str(root / 'run'),
                'ENGINEX_MOUNT_WAIT': '5',
            }
            t0 = time.monotonic()
            r1 = subprocess.run(['sh', str(STORAGE), 'add', '/dev/sda1'], env=env, capture_output=True, text=True)
            r2 = subprocess.run(['sh', str(STORAGE), 'add', '/dev/sda2'], env=env, capture_output=True, text=True)
            elapsed = time.monotonic() - t0
            self.assertEqual(r1.returncode, 0, r1.stderr)
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertLess(elapsed, 2.0, 'MSR/swap partitions must skip immediately without waiting ENGINEX_MOUNT_WAIT')
            self.assertIn('skipping unsupported filesystem (none): /dev/sda1', r1.stderr)
            self.assertIn('skipping unsupported filesystem (swap): /dev/sda2', r2.stderr)

            r3 = subprocess.run(['sh', str(STORAGE), 'add', '/dev/sda3'], env=env, capture_output=True, text=True)
            self.assertEqual(r3.returncode, 0, r3.stderr)
            self.assertIn('ready: /dev/sda3 at /media/SSD', r3.stderr)

    def test_relay_migrate_dynamic_user_uses_private_state_dir(self):
        # Verify migrate.sh places DynamicUser=yes state in /var/lib/private/enginex-relay
        # and links /var/lib/enginex-relay -> private/enginex-relay end-to-end in a private mount ns.
        text = RELAY_MIGRATE.read_text()
        self.assertIn('private_current=/var/lib/private/enginex-relay', text)
        self.assertIn('ln -s private/enginex-relay "$current"', text)
        if not shutil.which('unshare'):
            return
        probe = subprocess.run(['unshare', '-r', '-m', '-n', '--propagation', 'private', 'true'],
                               capture_output=True, text=True)
        if probe.returncode != 0:
            return
        script = f'''set -euo pipefail
repo="{REPO}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -dR /etc/alternatives "$tmp/alternatives"
for d in /etc /var/lib /usr/local/bin /opt; do mount -t tmpfs tmpfs "$d"; done
mv "$tmp/alternatives" /etc/alternatives
mkdir -p /etc/systemd/system "$tmp/bin"
printf '#!/bin/sh\\nexit 0\\n' > "$tmp/bin/systemctl"
printf '#!/bin/sh\\nprintf "{{\\"ok\\":true}}\\\\n"\\n' > "$tmp/bin/curl"
printf '#!/bin/sh\\nexit 0\\n' > "$tmp/relay"
chmod +x "$tmp/bin"/* "$tmp/relay"
export PATH="$tmp/bin:/usr/bin:/bin"
. "$repo/rootfs-overlay/usr/libexec/enginex-migration"
. "$repo/deploy/relay-host/migrate.sh"

mkdir -p "/var/lib/private/$legacy_unit-relay"
printf 'dynamic-secret\\n' > "/var/lib/private/$legacy_unit-relay/config.json"
ln -s "private/$legacy_unit-relay" "$legacy_relay_state"
sh "$repo/deploy/relay-host/install.sh" "$tmp/relay" >/dev/null
test -d /var/lib/private/enginex-relay
test -L /var/lib/enginex-relay
test "$(readlink /var/lib/enginex-relay)" = "private/enginex-relay"
grep -qx 'dynamic-secret' /var/lib/enginex-relay/config.json
sh "$repo/deploy/relay-host/install.sh" "$tmp/relay" >/dev/null
'''
        r = subprocess.run(['unshare', '-r', '-m', '-n', '--propagation', 'private', 'bash', '-c', script],
                           capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)


if __name__ == '__main__':
    unittest.main()
