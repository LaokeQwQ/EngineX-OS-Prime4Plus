"""Sandbox tests for hidden opt-in Gen-1 Turbo (DTBO overlays, boot.scr selection, crash fallback)."""
import importlib.util
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("gen1_turbo", Path(__file__).with_name("gen1_turbo.py"))
turbo = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(turbo)

STOCK_BOOT_SCR = """load ${devtype} ${devnum}:${distro_bootpart} ${kernel_addr_r} ${prefix}zImage || exit
load ${devtype} ${devnum}:${distro_bootpart} ${fdt_addr_r} ${prefix}${fdtfile} || exit

if test "${board_name}" = "az01b"
then
\tif load ${devtype} ${devnum}:${distro_bootpart} ${loadaddr} ${prefix}rk3288-az01b.dtbo
\tthen
\t\tfdt addr ${fdt_addr_r}
\t\tfdt resize
\t\tfdt apply ${loadaddr}
\tfi
fi

setenv bootargs "${bootargs} fsck.repair=yes"
bootz ${kernel_addr_r} - ${fdt_addr_r}
"""


def _make_dts(compat: str, opps: list[tuple[int, int]]) -> str:
    opp_blocks = "\n".join(
        f'\t\topp-{hz} {{\n\t\t\topp-hz = /bits/ 64 <{hz}>;\n\t\t\topp-microvolt = <{uv}>;\n\t\t}};'
        for hz, uv in opps
    )
    return (
        "/dts-v1/;\n"
        "/ {\n"
        f"\tcompatible = {compat};\n"
        "\topp-table-0 {\n"
        '\t\tcompatible = "operating-points-v2";\n'
        "\t\topp-shared;\n"
        f"{opp_blocks}\n"
        "\t};\n"
        "};\n"
    )


class Gen1TurboTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("dtc") and shutil.which("fdtoverlay"), "dtc and fdtoverlay required")
    def test_dtbo_builds_applies_and_matches_inmusic_c_opps(self):
        base_opps = [(126000000, 900000), (1200000000, 1100000), (1608000000, 1350000)]
        jp07_c_opps = base_opps + [(1704000000, 1350000), (1800000000, 1400000)]
        jc11_c_opps = base_opps + [(1800000000, 1450000)]

        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            for plain_name, c_name, compat, c_opps, want_delta in [
                ("rk3288-az01-jp07.dtb", "rk3288-az01-jp07-c.dtb", '"inmusic,jp07", "rockchip,rk3288"', jp07_c_opps, [(1704000000, 1350000), (1800000000, 1400000)]),
                ("rk3288-az01-jc11.dtb", "rk3288-az01-jc11-c.dtb", '"inmusic,jc11", "rockchip,rk3288"', jc11_c_opps, [(1800000000, 1450000)]),
            ]:
                p_dts = t / (plain_name + ".dts")
                c_dts = t / (c_name + ".dts")
                p_dtb = t / plain_name
                c_dtb = t / c_name
                p_dts.write_text(_make_dts(compat, base_opps), encoding="utf-8")
                c_dts.write_text(_make_dts(compat.replace('"rockchip,rk3288"', '"rockchip,rk3288-c", "rockchip,rk3288"'), c_opps), encoding="utf-8")
                subprocess.run(["dtc", "-I", "dts", "-O", "dtb", "-o", str(p_dtb), str(p_dts)], check=True, capture_output=True)
                subprocess.run(["dtc", "-I", "dts", "-O", "dtb", "-o", str(c_dtb), str(c_dts)], check=True, capture_output=True)

                out_dtbo = t / f"{plain_name}.turbo.dtbo"
                delta = turbo.build_turbo_overlay(p_dtb, c_dtb, out_dtbo, verify_overlay=True)
                self.assertEqual(delta, want_delta)
                self.assertTrue(out_dtbo.is_file())

            # NH08 (Mixstream Pro) and already -c DTBs must be refused.
            nh_dts = t / "nh08.dts"
            nh_dtb = t / "rk3288-az05-nh08.dtb"
            nh_dts.write_text(_make_dts('"inmusic,nh08", "rockchip,rk3288"', base_opps), encoding="utf-8")
            subprocess.run(["dtc", "-I", "dts", "-O", "dtb", "-o", str(nh_dtb), str(nh_dts)], check=True, capture_output=True)
            with self.assertRaises(ValueError):
                turbo.build_turbo_overlay(nh_dtb, t / "rk3288-az01-jp07-c.dtb", t / "nh.dtbo")
            with self.assertRaises(ValueError):
                turbo.build_turbo_overlay(t / "rk3288-az01-jp07-c.dtb", t / "rk3288-az01-jp07-c.dtb", t / "c.dtbo")

    def test_boot_script_selects_overlay_only_when_flag_present(self):
        script = turbo.render_boot_script(STOCK_BOOT_SCR)
        boot_files = {
            "/boot/zImage",
            "/boot/rk3288-az01-jp07.dtb",
            "/boot/rk3288-az01-jp07.dtb.turbo.dtbo",
            "/boot/rk3288-az01-jp07-c.dtb",
            "/boot/rk3288-az05-nh08.dtb",
        }
        base_env = {
            "devtype": "mmc",
            "devnum": "0",
            "distro_bootpart": "2",
            "kernel_addr_r": "0x02000000",
            "fdt_addr_r": "0x01f00000",
            "loadaddr": "0x03000000",
            "prefix": "/boot/",
            "board_name": "az01",
            "fdtfile": "rk3288-az01-jp07.dtb",
        }

        # 1. Default boot (no flag): zero turbo overlay applied, identical to stock.
        r_default = turbo.simulate_boot_script(script, base_env, boot_files, set())
        self.assertTrue(r_default["booted"])
        self.assertEqual(r_default["dtb"], "/boot/rk3288-az01-jp07.dtb")
        self.assertEqual(r_default["applied_overlays"], [])

        # 2. Hidden flag set on plain JP07: turbo overlay applied.
        r_turbo = turbo.simulate_boot_script(script, base_env, boot_files, {turbo.TURBO_FLAG_PATH})
        self.assertTrue(r_turbo["booted"])
        self.assertEqual(r_turbo["applied_overlays"], ["/boot/rk3288-az01-jp07.dtb.turbo.dtbo"])

        # 3. Flag set on already -c board or NH08: no turbo overlay exists -> stock DTB booted safely.
        for fdt in ("rk3288-az01-jp07-c.dtb", "rk3288-az05-nh08.dtb"):
            env_other = dict(base_env, fdtfile=fdt)
            r_other = turbo.simulate_boot_script(script, env_other, boot_files, {turbo.TURBO_FLAG_PATH})
            self.assertTrue(r_other["booted"])
            self.assertEqual(r_other["applied_overlays"], [])

        # 4. Data partition unavailable: fails closed to stock DTB.
        r_nodata = turbo.simulate_boot_script(script, base_env, boot_files, {turbo.TURBO_FLAG_PATH}, has_data_part=False)
        self.assertTrue(r_nodata["booted"])
        self.assertEqual(r_nodata["applied_overlays"], [])

        # 5. If mkimage is installed, verify boot.scr.uimg compiles and round-trips cleanly.
        if shutil.which("mkimage"):
            with tempfile.TemporaryDirectory() as tmp:
                uimg = Path(tmp) / "boot.scr.uimg"
                turbo.compile_boot_uimg(script, uimg)
                extracted = turbo.extract_uimg_script(uimg.read_bytes())
                self.assertEqual(extracted, script)

    def test_turbo_stress_script_syntax_and_dry_run(self):
        stress = REPO / "tools/diagnose/turbo-stress.sh"
        subprocess.run(["sh", "-n", str(stress)], check=True)
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            sys_root = t / "sys"
            proc_root = t / "proc"
            log_dir = t / "logs"
            cpu0 = sys_root / "devices/system/cpu/cpu0/cpufreq"
            cpu0.mkdir(parents=True)
            (cpu0 / "scaling_governor").write_text("performance\n", encoding="utf-8")
            (cpu0 / "scaling_min_freq").write_text("1608000\n", encoding="utf-8")
            (cpu0 / "scaling_max_freq").write_text("1800000\n", encoding="utf-8")
            (cpu0 / "scaling_cur_freq").write_text("1704000\n", encoding="utf-8")
            (cpu0 / "scaling_available_frequencies").write_text("1200000 1608000 1704000 1800000\n", encoding="utf-8")
            tz = sys_root / "class/thermal/thermal_zone0"
            tz.mkdir(parents=True)
            (tz / "temp").write_text("72000\n", encoding="utf-8")
            proc_root.mkdir(parents=True)
            env = {
                "PATH": "/usr/bin:/bin",
                "ENGINEX_SYS_ROOT": str(sys_root),
                "ENGINEX_PROC_ROOT": str(proc_root),
            }
            res = subprocess.run(
                ["sh", str(stress), "--duration-sec", "10", "--sample-sec", "5", "--clocks", "1608 1704 1800", "--log-dir", str(log_dir), "--dry-run"],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("CLOCK 1608 MHz: PASS", res.stdout)
            self.assertIn("CLOCK 1704 MHz: PASS", res.stdout)
            self.assertIn("CLOCK 1800 MHz: PASS", res.stdout)
            summaries = list(log_dir.glob("*/summary.txt"))
            self.assertEqual(len(summaries), 1)
            self.assertEqual(len(list(summaries[0].parent.glob("clock-*mhz.csv"))), 3)


if __name__ == "__main__":
    unittest.main()
