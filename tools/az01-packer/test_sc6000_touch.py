import os
from pathlib import Path
import subprocess
import tempfile
import unittest


OVERLAY = Path(__file__).resolve().parents[2] / "rootfs-overlay"
SCRIPT = OVERLAY / "usr/libexec/enginex-sc6000-touch"
FAILED_VERSION = "ili2117 4-0026: Failed to get firmware version, err: -5\n"
FAILED_READ = "ili2117 4-0026: error read touch data: -6\n"
RESET = "ili2117 4-0026: resetting touch IC\n"
FAILED = FAILED_VERSION + FAILED_READ + RESET
SUCCESS = "ili2117 4-0026: ILI2117 vendor 0x00 firmware version 2.0\n"
IDLE_IRQ = " 55: 1 0 0 0 rockchip_gpio_irq 6 Edge ili2118\n"


class Sc6000TouchTest(unittest.TestCase):
    def setUp(self):
        fixture = tempfile.TemporaryDirectory()
        self.addCleanup(fixture.cleanup)
        self.root = Path(fixture.name).resolve()
        self.device = self.root / "sys/bus/i2c/devices/4-0026"
        self.driver = self.root / "sys/bus/i2c/drivers/ili2117"
        for directory in (self.device, self.driver, self.root / "proc/device-tree",
                          self.root / "bin", self.root / "run"):
            directory.mkdir(parents=True)
        self.compatible = self.root / "proc/device-tree/compatible"
        self.compatible.write_bytes(b"inmusic,jp13\0inmusic,az01\0rockchip,rk3288\0")
        self.log = self.root / "kernel-log"
        self.log.write_text(FAILED)
        self.irq = self.root / "proc/interrupts"
        self.irq.write_text(IDLE_IRQ)
        (self.device / "name").write_text("ili2118\n")
        (self.device / "driver").symlink_to(self.driver)
        self.unbind = self.driver / "unbind"
        self.bind = self.driver / "bind"
        self.unbind.touch()
        self.bind.touch()
        self.env = dict(os.environ, PATH=str(self.root / "bin") + ":" + os.defpath,
                        FIXTURE=str(self.root), DRIVER=str(self.driver), NODE=str(self.device))
        # Model sysfs detaching after "unbind" and linking the driver after "bind".
        for name, body in {
            "dmesg": 'cat "$FIXTURE/kernel-log"',
            "pidof": 'test "$1" = Engine && test -f "$FIXTURE/engine-running"',
            "sleep": """
                test "$1" = 1 && test "$(cat "$DRIVER/unbind")" = 4-0026 || exit 2
                unlink "$NODE/driver"
                if test -f "$FIXTURE/interrupt"; then kill -TERM "$PPID"; fi
            """,
            "readlink": """
                if [ ! -L "$NODE/driver" ] && [ "$(cat "$DRIVER/bind")" = 4-0026 ] &&
                   [ ! -f "$FIXTURE/refuse-bind" ]; then ln -s "$DRIVER" "$NODE/driver"; fi
                exec /usr/bin/readlink "$@"
            """,
        }.items():
            exe = self.root / "bin" / name
            exe.write_text("#!/bin/sh\n" + body + "\n")
            exe.chmod(0o755)

    def invoke(self, check=True):
        return subprocess.run([SCRIPT, self.root], env=self.env, check=check, capture_output=True)

    def assert_skipped(self):
        self.invoke()
        self.assertEqual(self.unbind.read_bytes(), b"")
        self.assertEqual(self.bind.read_bytes(), b"")

    def test_scoped_recovery(self):
        self.invoke()
        self.assertEqual(self.unbind.read_text(), "4-0026")
        self.assertEqual(self.bind.read_text(), "4-0026")
        self.assertEqual((self.device / "driver").resolve(), self.driver)

    def test_requires_full_error_sequence_and_quiet_irq(self):
        for log, irq in (
            ("", IDLE_IRQ), (SUCCESS, IDLE_IRQ), (FAILED + SUCCESS, IDLE_IRQ),
            (FAILED_VERSION + RESET, IDLE_IRQ), (RESET + FAILED_READ + FAILED_VERSION, IDLE_IRQ),
            (FAILED.replace("4-0026", "5-0026"), IDLE_IRQ), (FAILED, ""), (FAILED, IDLE_IRQ * 2),
            (FAILED, " 55: 1 0 3 0 rockchip_gpio_irq 6 Edge ili2118\n"),
        ):
            with self.subTest(log=log, irq=irq):
                self.log.write_text(log)
                self.irq.write_text(irq)
                self.assert_skipped()

    def test_requires_jp13_and_the_bound_controller(self):
        self.compatible.write_bytes(b"inmusic,jp14\0inmusic,az01\0")
        self.assert_skipped()
        self.compatible.write_bytes(b"inmusic,jp13\0")
        (self.device / "name").write_text("different-controller\n")
        self.assert_skipped()
        (self.device / "name").write_text("ili2118\n")
        (self.device / "driver").unlink()
        (self.device / "driver").symlink_to(self.root)
        self.assert_skipped()

    def test_running_engine_skips(self):
        (self.root / "engine-running").touch()
        self.assert_skipped()

    def test_interruption_restores_binding(self):
        (self.root / "interrupt").touch()
        self.assertNotEqual(self.invoke(check=False).returncode, 0)
        self.assertEqual(self.bind.read_text(), "4-0026")

    def test_failed_probe_is_not_repeated_this_boot(self):
        (self.root / "refuse-bind").touch()
        self.assertNotEqual(self.invoke(check=False).returncode, 0)
        # Another service start in the same boot, with the original error still
        # visible in dmesg and the device attached again.
        (self.device / "driver").symlink_to(self.driver)
        self.unbind.write_bytes(b"")
        self.bind.write_bytes(b"")
        self.assert_skipped()

    def test_precedes_engine_once(self):
        units = OVERLAY / "etc/systemd/system"
        unit = (units / "enginex-sc6000-touch.service").read_text()
        dropin = (units / "engine.service.d/55-touch-startup.conf").read_text()
        self.assertIn("Wants=enginex-sc6000-touch.service", dropin)
        self.assertIn("After=enginex-sc6000-touch.service", dropin)
        self.assertIn("After=touch-fw-update.service", unit)
        self.assertIn("Before=engine.service", unit)
        self.assertIn("Type=oneshot", unit)
        self.assertIn("RemainAfterExit=yes", unit)
        self.assertIn("ExecStart=/usr/libexec/enginex-sc6000-touch", unit)


if __name__ == "__main__":
    unittest.main()
