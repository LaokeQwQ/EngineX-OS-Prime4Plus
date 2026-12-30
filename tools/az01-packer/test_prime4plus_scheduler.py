"""Exercise the real PRIME 4+ clock transitions without touching host hardware."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


OVERLAY = Path(__file__).resolve().parents[2] / 'rootfs-overlay'
TUNE = OVERLAY / 'usr/local/bin/enginex-perf-tune'
GUARD = OVERLAY / 'etc/enginex/engine-ui-guard'


class Prime4PlusScheduler(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = self.root = Path(tmp.name)
        self.ui, self.run = root / 'ui', root / 'guard'
        self.cpu = root / 'sys/devices/system/cpu/cpu0/cpufreq'
        self.gpu = root / 'sys/class/devfreq/ffa30000.gpu'
        zone = root / 'sys/class/thermal/thermal_zone1'
        for d in (self.cpu, self.gpu, zone, self.ui, self.run, root / 'proc'):
            d.mkdir(parents=True)
        (root / 'compat').write_bytes(b'inmusic,jc11s\0inmusic,az05\0rockchip,rk3288\0')
        self.gov = self.cpu / 'scaling_governor'
        self.gov.write_text('ondemand\n')
        (self.cpu / 'scaling_min_freq').write_text('126000\n')
        (self.gpu / 'governor').write_text('simple_ondemand\n')
        (self.gpu / 'available_frequencies').write_text('400000000 100000000 300000000 200000000\n')
        self.floor = self.gpu / 'min_freq'
        self.floor.write_text('0\n')
        self.temp = zone / 'temp'
        self.temp.write_text('65000\n')
        (zone / 'type').write_text('cpu-thermal\n')
        self.sched = root / 'sched-mode'
        self.env = {
            'PATH': os.environ['PATH'],
            'ENGINEX_MIGRATION': str(OVERLAY / 'usr/libexec/enginex-migration'),
            'ENGINEX_SYS_ROOT': str(root / 'sys'),
            'ENGINEX_PROC_ROOT': str(root / 'proc'),
            'ENGINEX_UI_DIR': str(self.ui),
            'ENGINEX_GUARD_RUN_DIR': str(self.run),
            'ENGINEX_DT_COMPAT_FILE': str(root / 'compat'),
            'ENGINEX_SCHED_MODE_FILE': str(self.sched),
            'ENGINEX_LEGACY_CLUB_PATH': str(root / 'no-club'),
            'ENGINEX_POWER_STATE_FILE': str(root / 'state'),
        }

    def tune(self, governor, gpu_min):
        subprocess.run(['sh', str(TUNE), '--if-changed'], env=self.env, check=True, timeout=10)
        self.assertEqual(self.gov.read_text().strip(), governor)
        self.assertEqual(self.floor.read_text().strip(), str(gpu_min))

    def test_auto_keeps_stock_cpu_and_switches_gpu(self):
        self.sched.write_text('idle\n')
        self.tune('performance', 200000000)
        self.sched.write_text('boost\n')
        self.tune('performance', 400000000)
        self.assertEqual((self.cpu / 'scaling_min_freq').read_text().strip(), '126000')
        # The stock governor ignores scaling_min_freq. Do not keep rewriting
        # the GPU to chase an ondemand CPU floor which will never be applied.
        self.floor.write_text('42\n')
        self.tune('performance', 42)
        self.sched.write_text('thermal\n')
        self.tune('ondemand', 200000000)
        self.assertEqual((self.cpu / 'scaling_min_freq').read_text().strip(), '816000')

    def test_sensor_failure_does_not_release_hot_clamp(self):
        self.temp.write_text('86000\n')
        self.tune('ondemand', 100000000)
        self.temp.write_text('unavailable\n')
        self.tune('ondemand', 100000000)
        self.temp.write_text('81000\n')
        self.tune('ondemand', 100000000)
        self.temp.write_text('80000\n')
        self.tune('ondemand', 300000000)
        self.temp.write_text('79999\n')
        self.tune('performance', 300000000)

    def test_effective_profile_after_full_disk(self):
        primary, fallback = self.ui / 'settings.conf', self.run / 'settings.conf'
        primary.write_text('perf_profile=balanced\n')
        fallback.write_text('perf_profile=cool\n')
        os.utime(primary, (1000, 1000))
        os.utime(fallback, (900, 900))
        self.tune('performance', 300000000)
        os.utime(fallback, (1100, 1100))
        self.tune('ondemand', 200000000)
        self.sched.write_text('boost\n')
        fallback.write_text('auto_sched=fAlSe\n')
        self.tune('performance', 300000000)
        fallback.unlink()
        self.tune('performance', 400000000)

    def test_live_watch_switches_at_80_without_waiting_for_82(self):
        self.tune('performance', 300000000)
        for name, value in [('boot-ready', 'ok'), ('boot-token', 'ok'), ('boot-stage', 'ui-ready')]:
            (self.ui / name).write_text(value + '\n')
        (self.root / 'uptime').write_text('500.00 10.00\n')
        wrapper = self.root / 'tune'
        wrapper.write_text('#!/bin/sh\necho "$1" >> "$CALLS"\nexec sh "$TUNE" "$@"\n')
        wrapper.chmod(0o755)
        env = dict(self.env, ENGINEX_PERF_TUNE=str(wrapper), ENGINEX_BOOT_UPTIME=str(self.root / 'uptime'),
                   ENGINEX_COMPUTER_MODE_RUN=str(self.root / 'no-computer-mode'),
                   TUNE=str(TUNE), GUARD=str(GUARD), TEMPFILE=str(self.temp),
                   CPU_GOV=str(self.gov), CALLS=str(self.root / 'calls'))
        # Drive exactly one turn per sample, without wall-clock waits or
        # racing a background process writing sysfs between assertions.
        script = r"""
            turn=0
            sleep() {
                IFS= read -r current < "$CPU_GOV"
                printf '%s\n' "$current"
                turn=$((turn + 1))
                case $turn in
                    1) sample=79999 ;;
                    2) sample=80000 ;;
                    3) sample=81000 ;;
                    4) sample=79500 ;;
                    *) exit 0 ;;
                esac
                printf '%s\n' "$sample" > "$TEMPFILE"
            }
            . "$GUARD"
        """
        r = subprocess.run(['sh', '-c', script, 'guard', 'watch'], env=env, text=True,
                           capture_output=True, check=True, timeout=10)
        self.assertEqual(r.stdout.splitlines(),
                         ['performance', 'performance', 'ondemand', 'ondemand', 'performance'], r.stderr)
        self.assertEqual((self.root / 'calls').read_text().splitlines(), ['--if-changed'] * 2)
