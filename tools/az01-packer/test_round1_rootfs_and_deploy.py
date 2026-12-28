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
            # JMicron JMS578 internal SATA bay (152d:0578) must get 2048 KiB read-ahead even when < 1 TB.
            usb_dev = sys_root / 'devices/platform/ff500000.usb/usb1/1-1/1-1.4'
            scsi_dev = usb_dev / '1-1.4:1.0/host0/target0:0:0/0:0:0:0'
            scsi_dev.mkdir(parents=True)
            (usb_dev / 'idVendor').write_text('152d\n')
            (usb_dev / 'idProduct').write_text('0578\n')
            (sys_root / 'block/sda/queue').mkdir(parents=True)
            (sys_root / 'block/sda/device').symlink_to(scsi_dev)
            (sys_root / 'block/sda/size').write_text('500000000\n')
            (sys_root / 'block/sda/queue/read_ahead_kb').write_text('128\n')
            (sys_root / 'class/thermal/thermal_zone0').mkdir(parents=True)
            (sys_root / 'class/thermal/thermal_zone0/type').write_text('reserve-thermal\n')
            (sys_root / 'class/thermal/thermal_zone0/temp').write_text('99000\n')
            (sys_root / 'class/thermal/thermal_zone0/policy').write_text('user_space\n')
            (sys_root / 'class/thermal/thermal_zone1').mkdir(parents=True)
            (sys_root / 'class/thermal/thermal_zone1/type').write_text('cpu-thermal\n')
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('65000\n')
            (sys_root / 'class/thermal/thermal_zone1/policy').write_text('user_space\n')
            (sys_root / 'class/thermal/thermal_zone2').mkdir(parents=True)
            (sys_root / 'class/thermal/thermal_zone2/type').write_text('gpu-thermal\n')
            (sys_root / 'class/thermal/thermal_zone2/temp').write_text('60000\n')
            (sys_root / 'class/thermal/thermal_zone2/policy').write_text('user_space\n')
            gpu = sys_root / 'class/devfreq/ffa30000.gpu'
            gpu.mkdir(parents=True)
            (gpu / 'governor').write_text('performance\n')
            (gpu / 'available_frequencies').write_text('100000000 200000000 300000000 400000000\n')
            (gpu / 'min_freq').write_text('400000000\n')
            proc_root = root / 'proc'
            proc_root.mkdir()

            # PATH without iw or enginex-suite-exec so only sibling enginex-suite is available.
            clean_bin = root / 'clean-bin'
            clean_bin.mkdir()
            for cmd in ('sh', 'cat', 'printf', 'dirname', 'mkdir', 'tr', 'sort', 'awk', 'readlink'):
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
            # reserve-thermal at 99C must be ignored: GPU stays at 300 MHz (mains:balanced:none:cool).
            r = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune')],
                               env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(iw_log.read_text().splitlines(), ['iw dev wlan0 set power_save off'])
            self.assertEqual((sys_root / 'block/sda/queue/read_ahead_kb').read_text().strip(), '2048')
            self.assertEqual((gpu / 'min_freq').read_text().strip(), '300000000')
            self.assertEqual((root / 'state').read_text().strip(), 'mains:balanced:none:cool')

            # Thermal hysteresis on cpu-thermal: >85C drops GPU floor to 100 MHz, 82C holds hot, <=80C restores 300 MHz.
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('86000\n')
            r2 = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune'), '--if-changed'],
                                env=env, capture_output=True, text=True)
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertEqual((gpu / 'min_freq').read_text().strip(), '100000000')
            self.assertEqual((root / 'state').read_text().strip(), 'mains:balanced:none:hot')

            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('82000\n')
            r3 = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune'), '--if-changed'],
                                env=env, capture_output=True, text=True)
            self.assertEqual(r3.returncode, 0, r3.stderr)
            self.assertEqual((gpu / 'min_freq').read_text().strip(), '100000000')
            self.assertEqual((root / 'state').read_text().strip(), 'mains:balanced:none:hot')

            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('80000\n')
            r4 = subprocess.run(['sh', str(bundle_bin / 'enginex-perf-tune'), '--if-changed'],
                                env=env, capture_output=True, text=True)
            self.assertEqual(r4.returncode, 0, r4.stderr)
            self.assertEqual((gpu / 'min_freq').read_text().strip(), '300000000')
            self.assertEqual((root / 'state').read_text().strip(), 'mains:balanced:none:cool')

            # Safe-mode entry via engine-ui-guard fallback restores step_wise on cpu-thermal/gpu-thermal (skips reserve-thermal).
            r_fb = subprocess.run(
                ['sh', str(UI_GUARD), 'fallback', 'ui-ready-timeout'],
                env={**os.environ, 'ENGINEX_MIGRATION': str(MIGRATION), 'ENGINEX_SYS_ROOT': str(sys_root),
                     'ENGINEX_UI_DIR': str(root / 'ui'), 'ENGINEX_PRIMARY_UI_DIR': str(root / 'ui'),
                     'ENGINEX_TIMESYNCD_DROPIN': str(root / 'no-ntp.conf'),
                     'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'), 'ENGINEX_GUARD_RUN_DIR': str(root / 'guard-run')},
                capture_output=True, text=True,
            )
            self.assertEqual(r_fb.returncode, 0, r_fb.stderr)
            self.assertEqual((sys_root / 'class/thermal/thermal_zone1/policy').read_text().strip(), 'step_wise')
            self.assertEqual((sys_root / 'class/thermal/thermal_zone2/policy').read_text().strip(), 'step_wise')
            self.assertEqual((sys_root / 'class/thermal/thermal_zone0/policy').read_text().strip(), 'user_space')

    def test_perf_tune_profiles_and_thermal_pullback(self):
        with tempfile.TemporaryDirectory(prefix='r1-perfprof-') as td:
            root = Path(td)
            sys_root = root / 'sys'
            proc_root = root / 'proc'
            ui_dir = root / 'ui'
            proc_root.mkdir()
            ui_dir.mkdir()
            for cpu in range(4):
                cdir = sys_root / f'devices/system/cpu/cpu{cpu}/cpufreq'
                cdir.mkdir(parents=True)
                (cdir / 'scaling_governor').write_text('powersave\n')
                (cdir / 'scaling_min_freq').write_text('600000\n')
            od = sys_root / 'devices/system/cpu/cpufreq/ondemand'
            od.mkdir(parents=True)
            for knob in ('up_threshold', 'sampling_down_factor', 'ignore_nice_load'):
                (od / knob).write_text('0\n')
            gpu = sys_root / 'class/devfreq/ffa30000.gpu'
            gpu.mkdir(parents=True)
            (gpu / 'governor').write_text('performance\n')
            (gpu / 'available_frequencies').write_text('100000000 200000000 300000000 400000000 600000000\n')
            (gpu / 'min_freq').write_text('600000000\n')
            (sys_root / 'class/thermal/thermal_zone0').mkdir(parents=True)
            (sys_root / 'class/thermal/thermal_zone0/type').write_text('reserve-thermal\n')
            (sys_root / 'class/thermal/thermal_zone0/temp').write_text('99000\n')
            (sys_root / 'class/thermal/thermal_zone1').mkdir(parents=True)
            (sys_root / 'class/thermal/thermal_zone1/type').write_text('cpu-thermal\n')
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('60000\n')

            env = {
                **os.environ,
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_PROC_ROOT': str(proc_root),
                'ENGINEX_UI_DIR': str(ui_dir),
                'ENGINEX_PRIMARY_UI_DIR': str(ui_dir),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_POWER_STATE_FILE': str(root / 'state'),
                'ENGINEX_SCHED_MODE_FILE': str(root / 'sched-mode'),
            }

            def run_tune(*args):
                r = subprocess.run(['sh', str(PERF_TUNE), *args], env=env, capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, r.stderr)

            def check(cpu_min, up, down, gpu_min, state):
                for cpu in range(4):
                    cdir = sys_root / f'devices/system/cpu/cpu{cpu}/cpufreq'
                    self.assertEqual((cdir / 'scaling_governor').read_text().strip(), 'ondemand')
                    self.assertEqual((cdir / 'scaling_min_freq').read_text().strip(), str(cpu_min))
                self.assertEqual((od / 'up_threshold').read_text().strip(), str(up))
                self.assertEqual((od / 'sampling_down_factor').read_text().strip(), str(down))
                self.assertEqual((od / 'ignore_nice_load').read_text().strip(), '1')
                self.assertEqual((gpu / 'governor').read_text().strip(), 'simple_ondemand')
                self.assertEqual((gpu / 'min_freq').read_text().strip(), str(gpu_min))
                self.assertEqual((root / 'state').read_text().strip(), state)

            # Deliberately unordered OPPs: choose the lowest supported clock
            # at/above the floor, without spawning tr | sort | awk.
            (gpu / 'available_frequencies').write_text('600000000 100000000 400000000 200000000 300000000\n')
            # 1. Default balanced (and invalid values fall back to balanced).
            (ui_dir / 'settings.conf').write_text('perf_profile=bogus\n')
            run_tune()
            check(1200000, 50, 10, 300000000, 'mains:balanced:none:cool')

            # A same-source transition is clock-only. The first run applied
            # the full profile; unrelated sysctls must not be rewritten.
            vm = proc_root / 'sys/vm/swappiness'
            vm.parent.mkdir(parents=True, exist_ok=True)
            vm.write_text('77\n')
            # 2. Switch to cool via --if-changed.
            (ui_dir / 'settings.conf').write_text('perf_profile=cool\n')
            run_tune('--if-changed')
            check(816000, 65, 8, 200000000, 'mains:cool:none:cool')

            # 3. Switch to performance via --if-changed: 1.416 GHz CPU floor, 400 MHz GPU floor.
            (ui_dir / 'settings.conf').write_text('perf_profile=performance\n')
            run_tune('--if-changed')
            check(1416000, 35, 15, 400000000, 'mains:performance:none:cool')

            # 4. Performance thermal floor pullback: above 82C (83C), CPU floor pulls down to 1.2 GHz even with --if-changed.
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('83000\n')
            run_tune('--if-changed')
            check(1200000, 35, 15, 400000000, 'mains:performance:none:cool')

            # 5. Above 85C (86C): thermal=hot drops GPU floor to 100 MHz and keeps CPU at 1.2 GHz.
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('86000\n')
            run_tune('--if-changed')
            check(1200000, 35, 15, 100000000, 'mains:performance:none:hot')

            # 6. Cool back to 79C: restores performance 1.416 GHz CPU & 400 MHz GPU floors.
            (sys_root / 'class/thermal/thermal_zone1/temp').write_text('79000\n')
            run_tune('--if-changed')
            check(1416000, 35, 15, 400000000, 'mains:performance:none:cool')

            # 7. autoSched dynamic scheduling tiers when perf_profile=balanced.
            (ui_dir / 'settings.conf').write_text('perf_profile=balanced\nauto_sched=1\n')
            (root / 'sched-mode').write_text('boost\n')
            run_tune('--if-changed')
            check(1416000, 35, 15, 400000000, 'mains:balanced:boost:cool')
            (root / 'sched-mode').write_text('active\n')
            run_tune('--if-changed')
            check(1200000, 45, 12, 300000000, 'mains:balanced:active:cool')
            (root / 'sched-mode').write_text('idle\n')
            run_tune('--if-changed')
            check(1008000, 55, 8, 200000000, 'mains:balanced:idle:cool')
            (root / 'sched-mode').write_text('thermal\n')
            run_tune('--if-changed')
            check(816000, 65, 8, 200000000, 'mains:balanced:thermal:cool')
            (ui_dir / 'settings.conf').write_text('perf_profile=balanced\nauto_sched=0\n')
            run_tune('--if-changed')
            check(1200000, 50, 10, 300000000, 'mains:balanced:none:cool')
            self.assertEqual(vm.read_text(), '77\n')

            # 8. Governor, manual profile and hot tier outrank each other
            # explicitly. Disabled or overridden auto tiers may not leak in.
            (root / 'sched-mode').write_text('boost\n')
            (ui_dir / 'settings.conf').write_text('performance_mode=ultra\nperf_profile=  cool   # manual\n')
            run_tune('--if-changed')
            check(816000, 65, 8, 200000000, 'mains:cool:none:cool:ultra:dyn:none')
            (ui_dir / 'settings.conf').write_text('performance_mode=ultra\nperf_profile=balanced\n')
            run_tune('--if-changed')
            self.assertEqual((gpu / 'governor').read_text().strip(), 'performance')
            (root / 'sched-mode').write_text('thermal\n')
            run_tune('--if-changed')
            check(816000, 65, 8, 200000000, 'mains:balanced:thermal:cool:ultra:dyn:none')

            # 9. Unplugging must still run full tuning and suppress Ultra
            # and boost; plugging back in reapplies the mains profile.
            ps = sys_root / 'class/power_supply/bat'
            ps.mkdir(parents=True)
            (ps / 'type').write_text('Battery\n')
            (ps / 'status').write_text('Discharging\n')
            (root / 'sched-mode').write_text('boost\n')
            run_tune('--if-changed')
            check(816000, 80, 2, 100000000, 'battery:cool:ultra:dyn:none')
            self.assertEqual(vm.read_text(), '10\n')
            vm.write_text('77\n')
            (ps / 'status').write_text('Charging\n')
            (ui_dir / 'settings.conf').write_text('perf_profile=balanced\nauto_sched=1\n')
            run_tune('--if-changed')
            check(1416000, 35, 15, 400000000, 'mains:balanced:boost:cool')
            self.assertEqual(vm.read_text(), '10\n')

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
repo=$1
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
        # Namespace root may not traverse the CI runner's private checkout. Stage the
        # unmodified test inputs before unshare, without changing checkout permissions.
        with tempfile.TemporaryDirectory(prefix='r1-relay-', dir='/tmp') as td:
            for src in (MIGRATION, RELAY_MIGRATE, RELAY_MIGRATE.with_name('install.sh'),
                        RELAY_MIGRATE.with_name('enginex-relay.service')):
                dst = Path(td) / src.relative_to(REPO)
                dst.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(src, dst)
            r = subprocess.run(['unshare', '-r', '-m', '-n', '--propagation', 'private',
                                'bash', '-c', script, 'relay-test', td],
                               cwd=td, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_engine_ui_guard_clean_boot_qml_cache_and_corrupt_gui_state(self):
        with tempfile.TemporaryDirectory(prefix='r1-postflash-') as td:
            root = Path(td)
            ui = root / 'ui'
            state_dir = root / 'state'
            engine_data = root / 'engine-data'
            guard_run = root / 'guard-run'
            ui.mkdir()
            state_dir.mkdir()
            engine_data.mkdir()
            (ui / 'settings.conf').write_text('engine_lighting=1\n')
            (ui / '.pack-id').write_text('pack-v2\n')

            env = {
                **os.environ,
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_UI_DIR': str(ui),
                'ENGINEX_PRIMARY_UI_DIR': str(ui),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_STATE_DIR': str(state_dir),
                'ENGINEX_ENGINE_DATA_DIR': str(engine_data),
                'ENGINEX_GUARD_RUN_DIR': str(guard_run),
                'ENGINEX_GUARD_PRE_MARK': str(root / 'pre-mark'),
                'ENGINEX_STREAMING_ACCOUNTS': str(root / 'StreamingAccounts.json'),
            }

            # 1. Clean boot (no running-sentinel, no last-crash) with mismatched .warm MUST wipe qml-cache.
            qcache = ui / 'qml-cache'
            qcache.mkdir()
            (qcache / 'old.qmlc').write_bytes(b'Q' * 256)
            (qcache / '.warm').write_text('pack-v1\n')
            # Corrupt truncated PlanckGuiState.json MUST be backed up and recreated cleanly.
            gui = state_dir / 'PlanckGuiState.json'
            gui.write_text('{"data":{"GUI":{"broken": ')

            r = subprocess.run(['sh', str(UI_GUARD), 'pre'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(qcache.exists(), 'clean boot must wipe qml-cache when .warm != .pack-id')
            self.assertTrue((state_dir / 'PlanckGuiState.json.corrupt').is_file())
            self.assertEqual((state_dir / 'PlanckGuiState.json.corrupt').read_text(), '{"data":{"GUI":{"broken": ')
            self.assertIn('"SoundSwitchViewEnabled":{"state":true,"type":1}', gui.read_text())

            # 2. Clean boot with missing .warm when .pack-id exists MUST also wipe qml-cache.
            (ui / 'running-sentinel').unlink(missing_ok=True)
            qcache.mkdir()
            (qcache / 'unsealed.qmlc').write_bytes(b'U' * 256)
            # 0-byte PlanckGuiState.json is also recovered cleanly.
            gui.write_text('')
            r2 = subprocess.run(['sh', str(UI_GUARD), 'pre'], env=env, capture_output=True, text=True)
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertFalse(qcache.exists(), 'clean boot must wipe unsealed qml-cache when .warm is missing')
            self.assertIn('"SoundSwitchViewEnabled":{"state":true,"type":1}', gui.read_text())

            # 3. Clean boot with matching .warm == .pack-id KEEPS warm qml-cache intact.
            (ui / 'running-sentinel').unlink(missing_ok=True)
            qcache.mkdir()
            (qcache / 'fresh.qmlc').write_bytes(b'F' * 256)
            (qcache / '.warm').write_text('pack-v2\n')
            r3 = subprocess.run(['sh', str(UI_GUARD), 'pre'], env=env, capture_output=True, text=True)
            self.assertEqual(r3.returncode, 0, r3.stderr)
            self.assertTrue((qcache / 'fresh.qmlc').is_file(), 'matching .warm == .pack-id must be kept on clean boot')

    def test_guard_safe_mode_reverts_ntp_and_read_state_var_handles_no_newline(self):
        with tempfile.TemporaryDirectory(prefix='r2-guard-') as td:
            root = Path(td)
            ui = root / 'ui'
            run_ui = root / 'run-ui'
            sys_root = root / 'sys'
            ui.mkdir()
            run_ui.mkdir()
            sys_root.mkdir()
            ntp_dropin = root / '10-enginex-ntp.conf'
            ntp_dropin.write_text('[Time]\nNTP=ntp.aliyun.com\n')
            pid1 = root / 'pid1-comm'
            pid1.write_text('systemd\n')
            bin_dir = root / 'bin'
            bin_dir.mkdir()
            sc_log = root / 'systemctl.log'
            sc = bin_dir / 'systemctl'
            sc.write_text(f'#!/bin/sh\necho "$*" >> "{sc_log}"\n')
            sc.chmod(0o755)
            env = {
                **os.environ,
                'PATH': f"{bin_dir}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_UI_DIR': str(ui),
                'ENGINEX_PRIMARY_UI_DIR': str(ui),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_GUARD_RUN_DIR': str(run_ui),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_TIMESYNCD_DROPIN': str(ntp_dropin),
                'ENGINEX_PID1_COMM': str(pid1),
            }
            r = subprocess.run(['sh', str(UI_GUARD), 'fallback', 'ui-ready-timeout'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(ntp_dropin.exists(), 'fallback/quarantine must remove 10-enginex-ntp.conf')
            self.assertIn('restart --no-block systemd-timesyncd.service', sc_log.read_text())

            # read_state_var must preserve value when state file has EOF without trailing newline.
            (ui / 'no-nl').write_bytes(b'token-without-newline')
            (sys_root / 'sys-no-nl').write_bytes(b'87000')
            probe = (
                f'. "{MIGRATION}"\n'
                f'UI="{ui}"; run_ui="{run_ui}"\n'
                + '\n'.join(
                    line for line in UI_GUARD.read_text().splitlines()[37:108]
                    if not line.startswith('read_thermal_state_var')
                )
            )
            # Extract just read_sys_var and read_state_var cleanly and test both under /bin/sh.
            guard_src = UI_GUARD.read_text()
            fn_sys = guard_src[guard_src.index('read_sys_var() {'):guard_src.index('read_thermal_state_var() {')]
            fn_state = guard_src[guard_src.index('read_state_var() {'):guard_src.index('has_marker() {')]
            r2 = subprocess.run(
                ['sh', '-c', f'UI="{ui}"; run_ui="{run_ui}"\n{fn_sys}\n{fn_state}\nread_state_var no-nl v1; read_sys_var "{sys_root}/sys-no-nl" v2; printf "%s|%s\\n" "$v1" "$v2"'],
                capture_output=True, text=True,
            )
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertEqual(r2.stdout.strip(), 'token-without-newline|87000')

    def test_debloat_preserves_stock_irq_affinity_and_worker_cleans_up_tunnel(self):
        with tempfile.TemporaryDirectory(prefix='r2-debloat-worker-') as td:
            root = Path(td)
            # 1. enginex-debloat --root must not move ehci_hcd/ff540000/eth0 IRQs onto CPU 2.
            fake_root = root / 'root'
            scripts = fake_root / 'usr/Engine/Scripts'
            scripts.mkdir(parents=True)
            (fake_root / 'etc').mkdir()
            prereq = scripts / 'setup-prerequisites.sh'
            stock_prereq = (
                '#!/bin/sh\n'
                'set-irq-affinity.sh ffb20000 3\n'
                'set-irq-affinity.sh ffa30000 1\n'
                'set-irq-affinity.sh ehci_hcd 1\n'
                'set-irq-affinity.sh ff540000 1\n'
                'set-irq-affinity.sh eth0 1\n'
            )
            prereq.write_text(stock_prereq)
            r = subprocess.run(
                ['sh', str(REPO / 'rootfs-overlay/usr/local/bin/enginex-debloat'), '--root', str(fake_root)],
                env={**os.environ, 'ENGINEX_MIGRATION': str(MIGRATION)},
                capture_output=True, text=True,
            )
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(prereq.read_text(), stock_prereq, 'enginex-debloat must leave stock setup-prerequisites.sh IRQs intact')

            # 2. run-home-worker.sh --with-tunnel must kill the background tunnel process when stemsd exits.
            stems_dir = root / 'stems'
            stems_dir.mkdir()
            shutil.copy2(REPO / 'tools/stems/run-home-worker.sh', stems_dir / 'run-home-worker.sh')
            (stems_dir / 'worker.py').write_text('# stub\n')
            venv_bin = root / 'stems-home/venv/bin'
            venv_bin.mkdir(parents=True)
            py = venv_bin / 'python3'
            py.write_text(
                '#!/bin/sh\n'
                'case "$*" in *--print-backend*) echo hpss; exit 0 ;; *token_hex*) echo deadbeef0123456789abcdef01234567; exit 0 ;; esac\n'
                'exit 0\n'
            )
            py.chmod(0o755)
            tunnel_pid_file = root / 'tunnel.pid'
            relay = stems_dir / 'enginex-relay'
            relay.write_text(f'#!/bin/sh\necho $$ > "{tunnel_pid_file}"\nexec sleep 30\n')
            relay.chmod(0o755)
            stemsd = stems_dir / 'enginex-stemsd'
            stemsd.write_text('#!/bin/sh\nsleep 0.2\nexit 0\n')
            stemsd.chmod(0o755)
            env = {
                **os.environ,
                'ENGINEX_STEMS_HOME': str(root / 'stems-home'),
                'ENGINEX_STEMSD': str(stemsd),
                'ENGINEX_RELAY': str(relay),
            }
            rw = subprocess.run(['sh', str(stems_dir / 'run-home-worker.sh'), '--with-tunnel', 'hpss'], env=env, capture_output=True, text=True)
            self.assertEqual(rw.returncode, 0, rw.stderr)
            self.assertTrue(tunnel_pid_file.is_file(), 'relay tunnel never started')
            tpid = int(tunnel_pid_file.read_text().strip())
            # Give the killed sleep process a brief moment to be reaped.
            dead = False
            for _ in range(30):
                try:
                    os.kill(tpid, 0)
                except ProcessLookupError:
                    dead = True
                    break
                time.sleep(0.05)
            if not dead:
                try:
                    os.kill(tpid, 9)
                except OSError:
                    pass
            self.assertTrue(dead, f'run-home-worker.sh orphaned background tunnel pid {tpid}')

    def test_build_prime4plus_options_and_multistream_xz_extractor(self):
        script_txt = (REPO / 'tools/az01-packer/build-prime4plus.sh').read_text()
        self.assertIn('--build-fs-helpers)', script_txt)
        self.assertIn('--require-aacenc)', script_txt)
        self.assertIn('--lklfuse "$LKLFUSE" --require-lklfuse', script_txt)
        self.assertIn('lzma.open(reader, \'rb\')', script_txt)
        self.assertIn('--apfs-fuse "$APFS_FUSE_PATH"', (REPO / 'tools/az01-packer/build-release.sh').read_text())

        # Verify the embedded BoundedHashReader + lzma.open extractor handles multi-stream XZ and rejects truncated XZ.
        import hashlib, lzma, re
        m = re.search(r"python3 -I - \"\$FW_IMG\" \"\$WORK/rootfs\.ext2\" <<'PY'\n([\s\S]*?)\nPY", script_txt)
        self.assertIsNotNone(m)
        ns = {'__name__': '__test__'}
        class_code = m.group(1).split('img_path, out_path =')[0]
        exec(class_code, ns)
        BoundedHashReader = ns['BoundedHashReader']

        # Concatenated two-stream XZ must decompress BOTH streams completely!
        part1, part2 = b'A' * 4096, b'B' * 4096
        multi_xz = lzma.compress(part1) + lzma.compress(part2)
        with tempfile.TemporaryDirectory(prefix='r2-xz-') as td:
            p = Path(td) / 'blob.bin'
            p.write_bytes(b'HDR' + multi_xz + b'TAIL')
            with p.open('rb') as f:
                f.seek(3)
                h = hashlib.sha256()
                head = f.read(6)
                h.update(head)
                rdr = BoundedHashReader(f, len(multi_xz) - len(head), h, prefix=head)
                with lzma.open(rdr, 'rb') as xf:
                    got = xf.read()
                rdr.drain()
            self.assertEqual(got, part1 + part2)
            self.assertEqual(h.hexdigest(), hashlib.sha256(multi_xz).hexdigest())

            # Truncated XZ must raise LZMAError instead of silently writing truncated output.
            trunc = multi_xz[:-10]
            p2 = Path(td) / 'trunc.bin'
            p2.write_bytes(trunc)
            with p2.open('rb') as f:
                h2 = hashlib.sha256()
                head2 = f.read(6)
                h2.update(head2)
                rdr2 = BoundedHashReader(f, len(trunc) - len(head2), h2, prefix=head2)
                with self.assertRaises((lzma.LZMAError, EOFError)):
                    with lzma.open(rdr2, 'rb') as xf:
                        xf.read()

        # Round 3 P1 #2: build-prime4plus.sh must chmod 0755 "$WORK" "$WORK/tree" before extract_qrc.py --tree.
        chmod_idx = script_txt.find('chmod 0755 "$WORK" "$WORK/tree"')
        extract_idx = script_txt.find('extract_qrc.py --tree "$WORK/tree"')
        self.assertGreater(chmod_idx, 0, 'missing chmod 0755 "$WORK" "$WORK/tree" in build-prime4plus.sh')
        self.assertGreater(extract_idx, chmod_idx, 'chmod 0755 must run before extract_qrc.py --tree')

        import importlib.util
        eq_spec = importlib.util.spec_from_file_location('extract_qrc_test', REPO / 'tools/ui-mod/extract_qrc.py')
        eq = importlib.util.module_from_spec(eq_spec)
        eq_spec.loader.exec_module(eq)
        with tempfile.TemporaryDirectory(prefix='r3-qrc-perm-') as td:
            work = Path(td) / 'work'
            tree = work / 'tree'
            tree.mkdir(parents=True)
            os.chmod(td, 0o755)
            os.chmod(work, 0o700)
            os.chmod(tree, 0o755)
            with self.assertRaises(SystemExit) as cm:
                eq.check_nobody_traverse(tree, 65534, 65534)
            self.assertIn('not traversable by nobody', str(cm.exception))
            os.chmod(work, 0o755)
            eq.check_nobody_traverse(tree, 65534, 65534)

    def test_guard_thermal_warm_hysteresis_and_live_perf_pullback(self):
        """Round 3 P2 #4: read_thermal_state_var supports cool -> warm (83C) -> hot (86C) -> warm (80C) -> cool (78C),
        triggering enginex-perf-tune --if-changed live in performance mode between 82C and 85C."""
        guard_src = UI_GUARD.read_text()
        fn_sys = guard_src[guard_src.index('read_sys_var() {'):guard_src.index('read_thermal_state_var() {')]
        fn_therm = guard_src[guard_src.index('read_thermal_state_var() {'):guard_src.index('# Safe-mode returns hardware fan control')]
        with tempfile.TemporaryDirectory(prefix='r3-therm-') as td:
            root = Path(td)
            sys_root = root / 'sys'
            proc_root = root / 'proc'
            ui_dir = root / 'ui'
            run_ui = root / 'guard-run'
            proc_root.mkdir()
            ui_dir.mkdir()
            run_ui.mkdir()

            z0 = sys_root / 'class/thermal/thermal_zone0'
            z1 = sys_root / 'class/thermal/thermal_zone1'
            z0.mkdir(parents=True)
            z1.mkdir(parents=True)
            (z0 / 'type').write_text('reserve-thermal\n')
            (z0 / 'temp').write_text('99000\n')
            (z1 / 'type').write_text('cpu-thermal\n')
            (z1 / 'temp').write_text('70000\n')

            # 1. Verify full state machine sequence directly in /bin/sh.
            seq_script = (
                f'watch_sys="{sys_root}"\n'
                f'{fn_sys}\n{fn_therm}\n'
                'st=""\n'
                'for t in 70000 81999 82000 83000 80000 84999 85000 86000 81000 80000 78000 83000 79000; do\n'
                f'  printf "%s\\n" "$t" > "{z1}/temp"\n'
                '  read_thermal_state_var st "$st"\n'
                '  printf "%s:%s " "$t" "$st"\n'
                'done\n'
            )
            r = subprocess.run(['sh', '-c', seq_script], capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(
                r.stdout.strip(),
                '70000:cool 81999:cool 82000:warm 83000:warm 80000:warm 84999:warm 85000:hot 86000:hot 81000:hot 80000:warm 78000:cool 83000:warm 79000:cool',
            )

            # 2. Live engine-ui-guard watch + real enginex-perf-tune in performance mode:
            #    83C (cool->warm) pulls CPU floor 1416000->1200000; 86C (warm->hot) drops GPU to 100MHz;
            #    80C (hot->warm) restores GPU 400MHz; 78C (warm->cool) restores CPU floor 1416000.
            for cpu in range(4):
                cdir = sys_root / f'devices/system/cpu/cpu{cpu}/cpufreq'
                cdir.mkdir(parents=True)
                (cdir / 'scaling_governor').write_text('ondemand\n')
                (cdir / 'scaling_min_freq').write_text('1416000\n')
            od = sys_root / 'devices/system/cpu/cpufreq/ondemand'
            od.mkdir(parents=True)
            for knob in ('up_threshold', 'sampling_down_factor', 'ignore_nice_load'):
                (od / knob).write_text('0\n')
            gpu = sys_root / 'class/devfreq/ffa30000.gpu'
            gpu.mkdir(parents=True)
            (gpu / 'governor').write_text('simple_ondemand\n')
            (gpu / 'available_frequencies').write_text('100000000 200000000 300000000 400000000\n')
            (gpu / 'min_freq').write_text('400000000\n')
            (ui_dir / 'settings.conf').write_text('perf_profile=performance\n')
            (ui_dir / 'boot-token').write_text('tok-1\n')
            (ui_dir / 'boot-ready').write_text('tok-1\n')
            (ui_dir / 'boot-stage').write_text('engine-start\n')
            (z1 / 'temp').write_text('70000\n')

            calls_log = root / 'perf-calls.log'
            perf_wrap = root / 'perf-wrap.sh'
            perf_wrap.write_text(
                f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{calls_log}"\nexec sh "{PERF_TUNE}" "$@"\n'
            )
            perf_wrap.chmod(0o755)
            uptime = root / 'uptime'
            uptime.write_text('100.00 100.00\n')

            env = {
                **os.environ,
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_PROC_ROOT': str(proc_root),
                'ENGINEX_UI_DIR': str(ui_dir),
                'ENGINEX_PRIMARY_UI_DIR': str(ui_dir),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_GUARD_RUN_DIR': str(run_ui),
                'ENGINEX_POWER_STATE_FILE': str(root / 'power-state'),
                'ENGINEX_BOOT_UPTIME': str(uptime),
                'ENGINEX_BOOT_POLL_INTERVAL': '0.1',
                'ENGINEX_BOOT_IDLE_POLL_INTERVAL': '0.1',
                'ENGINEX_PERF_TUNE': str(perf_wrap),
                'ENGINEX_ENGINE_GUARDIAN': '/bin/true',
            }
            # Prime initial performance profile at 70C.
            r0 = subprocess.run(['sh', str(PERF_TUNE)], env=env, capture_output=True, text=True)
            self.assertEqual(r0.returncode, 0, r0.stderr)
            self.assertEqual((sys_root / 'devices/system/cpu/cpu0/cpufreq/scaling_min_freq').read_text().strip(), '1416000')
            self.assertEqual((gpu / 'min_freq').read_text().strip(), '400000000')

            watch = subprocess.Popen(['sh', str(UI_GUARD), 'watch'], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            try:
                def wait_for(path, expected, timeout=3.0):
                    deadline = time.monotonic() + timeout
                    while time.monotonic() < deadline:
                        if path.exists() and path.read_text().strip() == expected:
                            return
                        time.sleep(0.05)
                    self.fail(f'{path} stayed {path.read_text().strip()!r}, want {expected!r}')

                def wait_calls(expected, timeout=3.0):
                    deadline = time.monotonic() + timeout
                    while time.monotonic() < deadline:
                        n = len(calls_log.read_text().splitlines()) if calls_log.exists() else 0
                        if n >= expected:
                            return n
                        time.sleep(0.05)
                    n = len(calls_log.read_text().splitlines()) if calls_log.exists() else 0
                    self.fail(f'perf-tune call count stayed {n}, want {expected}')

                def set_temp(mc):
                    # Atomic replace mirrors real sysfs virtual reads (avoids O_TRUNC empty-file race with watch).
                    tmp = z1 / '.temp.tmp'
                    tmp.write_text(f'{mc}\n')
                    os.replace(tmp, z1 / 'temp')

                # Wait until watch finishes its first loop tick at 70C (recording boot-stage=ui-ready).
                wait_for(ui_dir / 'boot-stage', 'ui-ready')

                # 70C -> 83C (cool -> warm): pulls CPU floor down to 1200000 live!
                set_temp(83000)
                wait_for(sys_root / 'devices/system/cpu/cpu0/cpufreq/scaling_min_freq', '1200000')
                self.assertEqual((gpu / 'min_freq').read_text().strip(), '400000000')
                self.assertEqual(wait_calls(1), 1)

                # 83C -> 80C (stays warm due to >79C hysteresis): zero extra forks, CPU floor stays 1200000.
                set_temp(80000)
                time.sleep(0.35)
                self.assertEqual(len(calls_log.read_text().splitlines()), 1)
                self.assertEqual((sys_root / 'devices/system/cpu/cpu0/cpufreq/scaling_min_freq').read_text().strip(), '1200000')

                # 80C -> 86C (warm -> hot): drops GPU floor to 100MHz.
                set_temp(86000)
                wait_for(gpu / 'min_freq', '100000000')
                self.assertEqual((sys_root / 'devices/system/cpu/cpu0/cpufreq/scaling_min_freq').read_text().strip(), '1200000')
                self.assertEqual(wait_calls(2), 2)

                # 86C -> 80C (hot -> warm): restores GPU floor to 400MHz.
                set_temp(80000)
                wait_for(gpu / 'min_freq', '400000000')
                self.assertEqual(wait_calls(3), 3)

                # 80C -> 78C (warm -> cool): triggers warm->cool transition and keeps 1416000 CPU floor.
                set_temp(78000)
                self.assertEqual(wait_calls(4), 4)
                wait_for(sys_root / 'devices/system/cpu/cpu0/cpufreq/scaling_min_freq', '1416000')

                # Steady cool state must not spawn extra perf-tune calls.
                time.sleep(0.35)
                self.assertEqual(len(calls_log.read_text().splitlines()), 4, 'steady-state watch must not fork perf-tune')
            finally:
                watch.terminate()
                try:
                    watch.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    watch.kill()
                    watch.wait()

    def test_perf_tune_p4p_deep_tuning_sampling_clamp_vm_net_and_bfq_rotational(self):
        """PRIME 4+ (JC11S) deep tuning: CPU sampling_rate (clamped to sampling_rate_min) & io_is_busy,
        Mali-T760 polling_interval, 32-bit ARM lowmem/writeback & network sysctls, and block queue /
        non-rotational BFQ tuning (skipping spinning HDD rotational=1 and non-BFQ devices)."""
        with tempfile.TemporaryDirectory(prefix='p4p-deep-tune-') as td:
            root = Path(td)
            sys_root = root / 'sys'
            proc_root = root / 'proc'
            ui_dir = root / 'ui'
            ui_dir.mkdir()

            for cpu in range(4):
                cdir = sys_root / f'devices/system/cpu/cpu{cpu}/cpufreq'
                cdir.mkdir(parents=True)
                (cdir / 'scaling_governor').write_text('powersave\n')
                (cdir / 'scaling_min_freq').write_text('600000\n')
            od = sys_root / 'devices/system/cpu/cpufreq/ondemand'
            od.mkdir(parents=True)
            for knob in ('up_threshold', 'sampling_down_factor', 'ignore_nice_load', 'sampling_rate', 'io_is_busy'):
                (od / knob).write_text('0\n')
            (od / 'sampling_rate_min').write_text('10000\n')

            gpu = sys_root / 'class/devfreq/ffa30000.gpu'
            gpu.mkdir(parents=True)
            (gpu / 'governor').write_text('performance\n')
            (gpu / 'available_frequencies').write_text('100000000 200000000 300000000 400000000 600000000\n')
            (gpu / 'min_freq').write_text('600000000\n')
            (gpu / 'polling_interval').write_text('100\n')

            # VM, FS, and network sysctl knobs.
            for rel in (
                'sys/vm/swappiness', 'sys/vm/vfs_cache_pressure', 'sys/vm/dirty_background_ratio',
                'sys/vm/dirty_ratio', 'sys/vm/dirty_bytes', 'sys/vm/dirty_background_bytes',
                'sys/vm/min_free_kbytes', 'sys/vm/watermark_scale_factor',
                'sys/vm/dirty_writeback_centisecs', 'sys/vm/dirty_expire_centisecs', 'sys/fs/file-max',
                'sys/net/core/rmem_max', 'sys/net/core/wmem_max', 'sys/net/core/netdev_max_backlog',
                'sys/net/core/optmem_max', 'sys/net/core/default_qdisc',
                'sys/net/ipv4/tcp_rmem', 'sys/net/ipv4/tcp_wmem', 'sys/net/ipv4/tcp_fastopen',
                'sys/net/ipv4/tcp_slow_start_after_idle', 'sys/net/ipv4/tcp_mtu_probing', 'sys/net/ipv4/tcp_tw_reuse',
            ):
                p = proc_root / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text('99\n')

            # Block devices:
            # - sda: SSD (rotational=0) on [bfq] -> add_random=0, rq_affinity=2, low_latency=1, slice_idle=0
            # - sdb: spinning 2.5" HDD (rotational=1) on [bfq] -> add_random=0, rq_affinity=2, iosched UNTOUCHED!
            # - sdc: SSD (rotational=0) on [mq-deadline] -> add_random=0, rq_affinity=2, iosched UNTOUCHED!
            # - mmcblk1: SD card (rotational=0) on [bfq] -> add_random=0, rq_affinity=2, low_latency=1, slice_idle=0
            block_specs = {
                'sda': ('none mq-deadline [bfq]\n', '0\n'),
                'sdb': ('none mq-deadline [bfq]\n', '1\n'),
                'sdc': ('none [mq-deadline] bfq\n', '0\n'),
                'mmcblk1': ('none mq-deadline [bfq]\n', '0\n'),
            }
            for dev, (sched, rot) in block_specs.items():
                q = sys_root / f'block/{dev}/queue'
                (q / 'iosched').mkdir(parents=True)
                (q / 'read_ahead_kb').write_text('128\n')
                (q / 'add_random').write_text('1\n')
                (q / 'rq_affinity').write_text('1\n')
                (q / 'scheduler').write_text(sched)
                (q / 'rotational').write_text(rot)
                (q / 'iosched/low_latency').write_text('0\n')
                (q / 'iosched/slice_idle').write_text('8\n')

            # Ensure IRQ affinity & workqueue cpumask stay untouched (#298).
            (sys_root / 'devices/virtual/workqueue').mkdir(parents=True)
            (sys_root / 'devices/virtual/workqueue/cpumask').write_text('6\n')
            (proc_root / 'irq/42').mkdir(parents=True)
            (proc_root / 'irq/42/smp_affinity').write_text('8\n')

            env = {
                **os.environ,
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_PROC_ROOT': str(proc_root),
                'ENGINEX_UI_DIR': str(ui_dir),
                'ENGINEX_PRIMARY_UI_DIR': str(ui_dir),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_POWER_STATE_FILE': str(root / 'state'),
            }

            def run_tune(*args):
                r = subprocess.run(['sh', str(PERF_TUNE), *args], env=env, capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(r.stderr, '', f'quiet knobs must not log warnings: {r.stderr}')

            # 1. Balanced profile (default)
            run_tune()
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '30000')
            self.assertEqual((od / 'io_is_busy').read_text().strip(), '1')
            self.assertEqual((gpu / 'polling_interval').read_text().strip(), '20')

            # VM + Network sysctls
            expected_proc = {
                'sys/vm/swappiness': '10',
                'sys/vm/vfs_cache_pressure': '50',
                # A ratio write would silently turn off the upstream byte caps.
                'sys/vm/dirty_background_ratio': '99',
                'sys/vm/dirty_ratio': '99',
                'sys/vm/dirty_background_bytes': '51200',
                'sys/vm/dirty_bytes': '16777216',
                'sys/vm/min_free_kbytes': '32768',
                'sys/vm/watermark_scale_factor': '100',
                'sys/vm/dirty_writeback_centisecs': '200',
                'sys/vm/dirty_expire_centisecs': '500',
                'sys/fs/file-max': '1048576',
                'sys/net/core/rmem_max': '8388608',
                'sys/net/core/wmem_max': '8388608',
                'sys/net/core/netdev_max_backlog': '4096',
                'sys/net/core/optmem_max': '65536',
                'sys/net/core/default_qdisc': 'fq_codel',
                'sys/net/ipv4/tcp_rmem': '4096 131072 8388608',
                'sys/net/ipv4/tcp_wmem': '4096 65536 8388608',
                'sys/net/ipv4/tcp_fastopen': '3',
                'sys/net/ipv4/tcp_slow_start_after_idle': '0',
                'sys/net/ipv4/tcp_mtu_probing': '1',
                'sys/net/ipv4/tcp_tw_reuse': '1',
            }
            for rel, want in expected_proc.items():
                self.assertEqual((proc_root / rel).read_text().strip(), want, rel)

            # Block queue & BFQ non-rotational safety
            for dev in block_specs:
                q = sys_root / f'block/{dev}/queue'
                self.assertEqual((q / 'add_random').read_text().strip(), '0', dev)
                self.assertEqual((q / 'rq_affinity').read_text().strip(), '2', dev)
            for flash_bfq in ('sda', 'mmcblk1'):
                q = sys_root / f'block/{flash_bfq}/queue'
                self.assertEqual((q / 'iosched/low_latency').read_text().strip(), '1', flash_bfq)
                self.assertEqual((q / 'iosched/slice_idle').read_text().strip(), '0', flash_bfq)
            # Spinning HDD (rotational=1) and non-BFQ SSD MUST NOT get slice_idle=0 or low_latency=1!
            for untouched in ('sdb', 'sdc'):
                q = sys_root / f'block/{untouched}/queue'
                self.assertEqual((q / 'iosched/low_latency').read_text().strip(), '0', untouched)
                self.assertEqual((q / 'iosched/slice_idle').read_text().strip(), '8', untouched)
            self.assertEqual((sys_root / 'devices/virtual/workqueue/cpumask').read_text().strip(), '6')
            self.assertEqual((proc_root / 'irq/42/smp_affinity').read_text().strip(), '8')

            # 2. Performance profile
            (ui_dir / 'settings.conf').write_text('perf_profile=performance\n')
            run_tune('--if-changed')
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '20000')
            self.assertEqual((od / 'io_is_busy').read_text().strip(), '1')
            self.assertEqual((gpu / 'polling_interval').read_text().strip(), '16')

            # 3. Cool profile
            (ui_dir / 'settings.conf').write_text('perf_profile=cool\n')
            run_tune('--if-changed')
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '50000')
            self.assertEqual((od / 'io_is_busy').read_text().strip(), '0')
            self.assertEqual((gpu / 'polling_interval').read_text().strip(), '80')

            # 4. sampling_rate_min clamp: when kernel minimum is 40000 us, performance & balanced clamp to 40000, cool stays 50000.
            (od / 'sampling_rate_min').write_text('40000\n')
            (ui_dir / 'settings.conf').write_text('perf_profile=performance\n')
            run_tune()
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '40000')
            (ui_dir / 'settings.conf').write_text('perf_profile=balanced\n')
            run_tune()
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '40000')
            (ui_dir / 'settings.conf').write_text('perf_profile=cool\n')
            run_tune()
            self.assertEqual((od / 'sampling_rate').read_text().strip(), '50000')

    def test_perf_tune_auto_bbr_low_bufferbloat_and_rp_filter(self):
        """Auto-BBR probes tcp_available_congestion_control (bbr -> fq+bbr; cubic/reno -> fq_codel+cubic),
        sets low-bufferbloat TCP/multicast knobs (tcp_notsent_lowat=16384, tcp_autocorking=0,
        igmp_max_memberships=64), and enables loose rp_filter=2 on all/default/eth0/wlan0."""
        with tempfile.TemporaryDirectory(prefix='p4p-bbr-net-') as td:
            root = Path(td)
            sys_root = root / 'sys'
            proc_root = root / 'proc'
            ui_dir = root / 'ui'
            sys_root.mkdir()
            ui_dir.mkdir()

            knobs = (
                'sys/net/core/rmem_default',
                'sys/net/core/wmem_default',
                'sys/net/core/rmem_max',
                'sys/net/core/wmem_max',
                'sys/net/core/default_qdisc',
                'sys/net/ipv4/tcp_congestion_control',
                'sys/net/ipv4/tcp_available_congestion_control',
                'sys/net/ipv4/tcp_notsent_lowat',
                'sys/net/ipv4/tcp_autocorking',
                'sys/net/ipv4/tcp_sack',
                'sys/net/ipv4/tcp_dsack',
                'sys/net/ipv4/tcp_window_scaling',
                'sys/net/ipv4/tcp_timestamps',
                'sys/net/ipv4/tcp_rfc1337',
                'sys/net/ipv4/tcp_fin_timeout',
                'sys/net/ipv4/tcp_keepalive_time',
                'sys/net/ipv4/tcp_keepalive_intvl',
                'sys/net/ipv4/tcp_keepalive_probes',
                'sys/net/ipv4/igmp_max_memberships',
                'sys/net/ipv4/conf/all/rp_filter',
                'sys/net/ipv4/conf/default/rp_filter',
                'sys/net/ipv4/conf/eth0/rp_filter',
                'sys/net/ipv4/conf/wlan0/rp_filter',
                'sys/net/ipv4/conf/lo/rp_filter',
            )
            for rel in knobs:
                p = proc_root / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text('1\n')

            env = {
                **os.environ,
                'ENGINEX_MIGRATION': str(MIGRATION),
                'ENGINEX_SYS_ROOT': str(sys_root),
                'ENGINEX_PROC_ROOT': str(proc_root),
                'ENGINEX_UI_DIR': str(ui_dir),
                'ENGINEX_PRIMARY_UI_DIR': str(ui_dir),
                'ENGINEX_LEGACY_UI_DIR': str(root / 'legacy-ui'),
                'ENGINEX_POWER_STATE_FILE': str(root / 'state'),
            }

            def run_tune():
                r = subprocess.run(['sh', str(PERF_TUNE)], env=env, capture_output=True, text=True)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(r.stderr, '', f'quiet net knobs must not emit warnings: {r.stderr}')

            # 1. Stock PRIME 4+ 5.4.0 signed kernel (cubic + reno only): fq_codel + cubic.
            (proc_root / 'sys/net/ipv4/tcp_available_congestion_control').write_text('cubic reno\n')
            run_tune()
            expected_common = {
                'sys/net/core/rmem_default': '262144',
                'sys/net/core/wmem_default': '262144',
                'sys/net/ipv4/tcp_notsent_lowat': '16384',
                'sys/net/ipv4/tcp_autocorking': '0',
                'sys/net/ipv4/tcp_sack': '1',
                'sys/net/ipv4/tcp_dsack': '1',
                'sys/net/ipv4/tcp_window_scaling': '1',
                'sys/net/ipv4/tcp_timestamps': '1',
                'sys/net/ipv4/tcp_rfc1337': '1',
                'sys/net/ipv4/tcp_fin_timeout': '15',
                'sys/net/ipv4/tcp_keepalive_time': '60',
                'sys/net/ipv4/tcp_keepalive_intvl': '10',
                'sys/net/ipv4/tcp_keepalive_probes': '6',
                'sys/net/ipv4/igmp_max_memberships': '64',
                'sys/net/ipv4/conf/all/rp_filter': '2',
                'sys/net/ipv4/conf/default/rp_filter': '2',
                'sys/net/ipv4/conf/eth0/rp_filter': '2',
                'sys/net/ipv4/conf/wlan0/rp_filter': '2',
                'sys/net/ipv4/conf/lo/rp_filter': '1',
            }
            for rel, want in expected_common.items():
                self.assertEqual((proc_root / rel).read_text().strip(), want, rel)
            self.assertEqual((proc_root / 'sys/net/core/default_qdisc').read_text().strip(), 'fq_codel')
            self.assertEqual((proc_root / 'sys/net/ipv4/tcp_congestion_control').read_text().strip(), 'cubic')

            # 2. BBR-capable kernel (cubic reno bbr): auto-switches to fq + bbr.
            (proc_root / 'sys/net/ipv4/tcp_available_congestion_control').write_text('cubic reno bbr\n')
            run_tune()
            self.assertEqual((proc_root / 'sys/net/core/default_qdisc').read_text().strip(), 'fq')
            self.assertEqual((proc_root / 'sys/net/ipv4/tcp_congestion_control').read_text().strip(), 'bbr')

            # 3. Reno-only kernel (neither bbr nor cubic): fq_codel, leaves tcp_congestion_control untouched.
            (proc_root / 'sys/net/ipv4/tcp_available_congestion_control').write_text('reno\n')
            (proc_root / 'sys/net/ipv4/tcp_congestion_control').write_text('reno\n')
            run_tune()
            self.assertEqual((proc_root / 'sys/net/core/default_qdisc').read_text().strip(), 'fq_codel')
            self.assertEqual((proc_root / 'sys/net/ipv4/tcp_congestion_control').read_text().strip(), 'reno')


if __name__ == '__main__':
    unittest.main()
