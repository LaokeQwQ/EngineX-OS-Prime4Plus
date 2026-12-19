#!/usr/bin/env python3
"""Hidden opt-in Gen-1 Turbo (plain RK3288 -> inMusic -c OPPs) builder & verifier.

Generates per-model .dtbo overlays using ONLY the exact OPP entries shipped in
inMusic's own -c DTBs (never invented clocks or voltages), and a guarded U-Boot
boot.scr that keeps the default boot path unchanged unless the hidden lab flag
/data/enginex/turbo-enabled exists on the data partition.

Supported plain-RK3288 Gen-1 models (those with an official inMusic -c pair):
  - JP07 (SC5000), JP08 / JP08-revf (SC5000M), JP11 (PRIME GO),
    JP13 (SC6000), JP14 (SC6000M): +1704 MHz @ 1350 mV, +1800 MHz @ 1400 mV
  - JC11 (PRIME 4), JC16 (PRIME 2): +1800 MHz @ 1450 mV (no 1704 MHz step)

Explicitly refused:
  - NH08 (MIXSTREAM PRO): no inMusic -c DTB exists
  - Any RK3288-C DTB (already ships with -c OPPs)
  - Any Gen-2 / RK3588 DTB
"""

from __future__ import annotations

import argparse
import re
import shutil
import struct
import subprocess
import tempfile
from pathlib import Path

# Official inMusic plain-RK3288 -> -c OPP delta verified from 5.4.0 stock images.
# Each entry is (opp_hz, opp_microvolt).
EXPECTED_TURBO_OPPS: dict[str, list[tuple[int, int]]] = {
    "rk3288-az01-jp07.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jp08.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jp08-revf.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jp11.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jp13.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jp14.dtb": [(1704000000, 1350000), (1800000000, 1400000)],
    "rk3288-az01-jc11.dtb": [(1800000000, 1450000)],
    "rk3288-az01-jc16.dtb": [(1800000000, 1450000)],
}

TURBO_FLAG_PATH = "/enginex/turbo-enabled"

TURBO_BOOT_SNIPPET = """
# EngineX Gen-1 Turbo (hidden lab opt-in, Ultra mode only):
# Default boot path stays unchanged unless /enginex/turbo-enabled exists on the data partition.
if part number ${devtype} ${devnum} data enginex_data_part
then
\tif test -e ${devtype} ${devnum}:${enginex_data_part} /enginex/turbo-enabled
\tthen
\t\tif load ${devtype} ${devnum}:${distro_bootpart} ${loadaddr} ${prefix}${fdtfile}.turbo.dtbo
\t\tthen
\t\t\tfdt addr ${fdt_addr_r}
\t\t\tfdt resize
\t\t\tfdt apply ${loadaddr}
\t\tfi
\tfi
fi
"""


def parse_fdt_nodes(blob: bytes) -> dict[str, dict[str, bytes]]:
    """Minimal pure-Python FDT parser returning {path: {prop_name: raw_bytes}}."""
    if len(blob) < 40:
        raise ValueError("DTB too short")
    magic, totalsize, off_struct, off_strings, _, version = struct.unpack_from(">6I", blob, 0)
    if magic != 0xD00DFEED or version < 16 or totalsize > len(blob):
        raise ValueError(f"invalid FDT header (magic=0x{magic:x}, version={version})")

    def read_cstr(buf: bytes, pos: int) -> str:
        end = buf.index(b"\x00", pos)
        return buf[pos:end].decode("ascii", errors="replace")

    pos = off_struct
    stack: list[str] = []
    nodes: dict[str, dict[str, bytes]] = {}
    while pos + 4 <= len(blob):
        tok = struct.unpack_from(">I", blob, pos)[0]
        pos += 4
        if tok == 1:  # FDT_BEGIN_NODE
            end = blob.index(b"\x00", pos)
            name = blob[pos:end].decode("ascii", errors="replace")
            pos = (end + 4) & ~3
            stack.append(name)
            path = "/" + "/".join(p for p in stack if p)
            nodes.setdefault(path, {})
        elif tok == 2:  # FDT_END_NODE
            if stack:
                stack.pop()
        elif tok == 3:  # FDT_PROP
            plen, nameoff = struct.unpack_from(">II", blob, pos)
            pos += 8
            val = blob[pos : pos + plen]
            pos = (pos + plen + 3) & ~3
            pname = read_cstr(blob, off_strings + nameoff)
            path = "/" + "/".join(p for p in stack if p)
            nodes.setdefault(path, {})[pname] = val
        elif tok == 4:  # FDT_NOP
            continue
        elif tok == 9:  # FDT_END
            break
        else:
            raise ValueError(f"unexpected FDT token {tok}")
    return nodes


def dtb_compatible(nodes: dict[str, dict[str, bytes]]) -> list[str]:
    raw = nodes.get("/", {}).get("compatible", b"")
    return [s for s in raw.decode("ascii", errors="replace").split("\x00") if s]


def extract_cpu_opps(nodes: dict[str, dict[str, bytes]], table_path: str = "/opp-table-0") -> list[tuple[int, int]]:
    prefix = table_path.rstrip("/") + "/opp-"
    opps: list[tuple[int, int]] = []
    for path, props in nodes.items():
        if not path.startswith(prefix) or "/" in path[len(prefix) :]:
            continue
        hz_raw = props.get("opp-hz", b"")
        uv_raw = props.get("opp-microvolt", b"")
        if len(hz_raw) == 8 and len(uv_raw) >= 4:
            hz = struct.unpack_from(">Q", hz_raw, 0)[0]
            uv = struct.unpack_from(">I", uv_raw, 0)[0]
            opps.append((hz, uv))
    opps.sort()
    return opps


def paired_c_dtb_name(plain_name: str) -> str:
    if "-c." in plain_name or "-c-" in plain_name:
        raise ValueError(f"{plain_name} is already an RK3288-C DTB")
    if plain_name.endswith("-revf.dtb"):
        return plain_name.replace("-revf.dtb", "-c-revf.dtb")
    if plain_name.endswith(".dtb"):
        return plain_name[:-4] + "-c.dtb"
    raise ValueError(f"not a .dtb file: {plain_name}")


def render_turbo_dts(extra_opps: list[tuple[int, int]], target_path: str = "/opp-table-0") -> str:
    if not extra_opps:
        raise ValueError("no extra OPPs to emit")
    blocks = []
    for hz, uv in sorted(extra_opps):
        if hz <= 1608000000 or hz > 1800000000:
            raise ValueError(f"refusing out-of-range OPP clock {hz} Hz")
        if uv < 1200000 or uv > 1450000:
            raise ValueError(f"refusing out-of-range OPP voltage {uv} uV")
        blocks.append(
            f"\t\t\topp-{hz} {{\n"
            f"\t\t\t\topp-hz = /bits/ 64 <{hz}>;\n"
            f"\t\t\t\topp-microvolt = <{uv}>;\n"
            f"\t\t\t}};"
        )
    body = "\n\n".join(blocks)
    return (
        "/dts-v1/;\n"
        "/plugin/;\n\n"
        "/ {\n"
        "\tfragment@0 {\n"
        f'\t\ttarget-path = "{target_path}";\n'
        "\t\t__overlay__ {\n"
        f"{body}\n"
        "\t\t};\n"
        "\t};\n"
        "};\n"
    )


def build_turbo_overlay(plain_dtb: Path, c_dtb: Path, out_dtbo: Path, *, verify_overlay: bool = True) -> list[tuple[int, int]]:
    plain_nodes = parse_fdt_nodes(plain_dtb.read_bytes())
    c_nodes = parse_fdt_nodes(c_dtb.read_bytes())
    p_compat = dtb_compatible(plain_nodes)
    c_compat = dtb_compatible(c_nodes)

    if "rockchip,rk3288" not in p_compat or "rockchip,rk3288-c" in p_compat or "rockchip,rk3588" in p_compat:
        raise ValueError(f"{plain_dtb.name}: not a plain RK3288 DTB ({p_compat})")
    if "inmusic,nh08" in p_compat:
        raise ValueError(f"{plain_dtb.name}: Mixstream Pro (NH08) has no official -c OPP table")
    if "rockchip,rk3288-c" not in c_compat:
        raise ValueError(f"{c_dtb.name}: paired DTB is not rockchip,rk3288-c ({c_compat})")
    if "/opp-table-0" not in plain_nodes or "/opp-table-0" not in c_nodes:
        raise ValueError(f"{plain_dtb.name}: missing /opp-table-0")

    plain_opps = extract_cpu_opps(plain_nodes)
    c_opps = extract_cpu_opps(c_nodes)
    plain_set = set(plain_opps)
    extra = [opp for opp in c_opps if opp not in plain_set]
    if not extra:
        raise ValueError(f"{plain_dtb.name}: no additional OPPs in {c_dtb.name}")
    if plain_dtb.name in EXPECTED_TURBO_OPPS and extra != EXPECTED_TURBO_OPPS[plain_dtb.name]:
        raise ValueError(
            f"{plain_dtb.name}: OPP delta {extra} does not match expected {EXPECTED_TURBO_OPPS[plain_dtb.name]}"
        )

    dts_text = render_turbo_dts(extra)
    out_dtbo.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        tmp_path = Path(tmp)
        dts_path = tmp_path / "turbo.dts"
        dts_path.write_text(dts_text, encoding="utf-8")
        subprocess.run(
            ["dtc", "-@", "-I", "dts", "-O", "dtb", "-o", str(out_dtbo), str(dts_path)],
            check=True,
            capture_output=True,
            text=True,
        )
        if verify_overlay:
            fdtoverlay = shutil.which("fdtoverlay")
            if not fdtoverlay:
                raise RuntimeError("fdtoverlay not found; cannot verify DTBO application")
            merged = tmp_path / "merged.dtb"
            subprocess.run(
                [fdtoverlay, "-i", str(plain_dtb), "-o", str(merged), str(out_dtbo)],
                check=True,
                capture_output=True,
                text=True,
            )
            merged_nodes = parse_fdt_nodes(merged.read_bytes())
            merged_opps = extract_cpu_opps(merged_nodes)
            if merged_opps != c_opps:
                raise RuntimeError(f"merged OPPs {merged_opps} != inMusic -c OPPs {c_opps}")
            merged_compat = dtb_compatible(merged_nodes)
            if "rockchip,rk3288-c" in merged_compat:
                raise RuntimeError("merged DTB must keep honest plain rockchip,rk3288 compatible")
    return extra


def extract_uimg_script(uimg_bytes: bytes) -> str:
    """Extract raw script payload from a U-Boot legacy script .uimg (64-byte header + 8-byte size/0)."""
    if len(uimg_bytes) < 72:
        raise ValueError("boot.scr.uimg too short")
    magic = struct.unpack_from(">I", uimg_bytes, 0)[0]
    if magic != 0x27051956:
        raise ValueError(f"invalid uImage magic 0x{magic:x}")
    img_type = uimg_bytes[30]
    if img_type != 6:  # IH_TYPE_SCRIPT
        raise ValueError(f"not a U-Boot script image (type={img_type})")
    script_len = struct.unpack_from(">I", uimg_bytes, 64)[0]
    payload = uimg_bytes[72 : 72 + script_len]
    return payload.decode("ascii")


def render_boot_script(stock_script: str) -> str:
    """Insert hidden Gen-1 Turbo overlay check right before bootz/setenv bootargs.

    The default boot path (no /enginex/turbo-enabled flag) executes identically to stock.
    """
    if TURBO_FLAG_PATH in stock_script:
        return stock_script
    anchor = re.search(r"(?m)^(setenv bootargs |bootz )", stock_script)
    if anchor is None:
        raise ValueError("stock boot.scr has no setenv bootargs / bootz anchor")
    return stock_script[: anchor.start()] + TURBO_BOOT_SNIPPET.lstrip("\n") + "\n" + stock_script[anchor.start() :]


def compile_boot_uimg(script_text: str, out_uimg: Path) -> None:
    out_uimg.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        src = Path(tmp) / "boot.scr"
        src.write_text(script_text, encoding="utf-8")
        subprocess.run(
            ["mkimage", "-C", "none", "-A", "arm", "-T", "script", "-d", str(src), str(out_uimg)],
            check=True,
            capture_output=True,
            text=True,
        )


def simulate_boot_script(
    script_text: str,
    env: dict[str, str],
    boot_files: set[str],
    data_files: set[str],
    *,
    has_data_part: bool = True,
) -> dict[str, object]:
    """Deterministic U-Boot hush evaluator for Gen-1 boot.scr verification in sandbox."""
    vars_map = dict(env)
    applied_overlays: list[str] = []
    loaded_dtb = ""
    loaded_kernel = ""
    last_overlay = ""
    booted = False

    def expand(s: str) -> str:
        return re.sub(r"\$\{(\w+)\}", lambda m: vars_map.get(m.group(1), ""), s)

    cond_stack: list[bool] = []

    def active() -> bool:
        return all(cond_stack)

    for raw_line in script_text.splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or line == "then":
            continue
        if line == "fi":
            if not cond_stack:
                raise ValueError("unmatched fi")
            cond_stack.pop()
            continue
        if line.startswith("if "):
            if not active():
                cond_stack.append(False)
                continue
            expr = line[3:].strip()
            ok = False
            m_eq = re.fullmatch(r'test\s+"([^"]*)"\s*=\s*"([^"]*)"', expr)
            m_part = re.fullmatch(r"part\s+number\s+\S+\s+\S+\s+(\S+)\s+(\w+)", expr)
            m_exists = re.fullmatch(r"test\s+-e\s+\S+\s+(\S+)\s+(\S+)", expr)
            m_load = re.fullmatch(r"load\s+\S+\s+(\S+)\s+(\S+)\s+(\S+)", expr)
            if m_eq:
                ok = expand(m_eq.group(1)) == expand(m_eq.group(2))
            elif m_part:
                part_name, out_var = expand(m_part.group(1)), m_part.group(2)
                if part_name == "data" and has_data_part:
                    vars_map[out_var] = "5"
                    ok = True
            elif m_exists:
                devpart, fpath = expand(m_exists.group(1)), expand(m_exists.group(2))
                ok = devpart.endswith(":5") and fpath in data_files
            elif m_load:
                _, addr, fpath = expand(m_load.group(1)), expand(m_load.group(2)), expand(m_load.group(3))
                if fpath in boot_files:
                    ok = True
                    if addr == vars_map.get("loadaddr", "${loadaddr}"):
                        last_overlay = fpath
            else:
                raise ValueError(f"unsupported U-Boot condition: {expr}")
            cond_stack.append(ok)
            continue
        if not active():
            continue
        stmt = line.split("||")[0].strip()
        m_load = re.fullmatch(r"load\s+\S+\s+\S+\s+(\S+)\s+(\S+)", stmt)
        if m_load:
            addr, fpath = expand(m_load.group(1)), expand(m_load.group(2))
            if fpath not in boot_files:
                return {"booted": False, "error": f"missing {fpath}"}
            if addr == vars_map.get("kernel_addr_r"):
                loaded_kernel = fpath
            elif addr == vars_map.get("fdt_addr_r"):
                loaded_dtb = fpath
        elif stmt.startswith("fdt apply "):
            if not last_overlay:
                raise ValueError("fdt apply without loaded overlay")
            applied_overlays.append(last_overlay)
            last_overlay = ""
        elif stmt.startswith("bootz "):
            booted = True
    if cond_stack:
        raise ValueError("unclosed if block")
    return {
        "booted": booted,
        "kernel": loaded_kernel,
        "dtb": loaded_dtb,
        "applied_overlays": applied_overlays,
    }


def main() -> int:
    ap = argparse.ArgumentParser(description="Build Gen-1 Turbo DTBO overlays and guarded boot.scr.uimg")
    ap.add_argument("--boot-dir", type=Path, required=True, help="Directory containing stock Gen-1 /boot DTBs and boot.scr.uimg")
    ap.add_argument("--out-dir", type=Path, required=True, help="Output directory for *.dtb.turbo.dtbo and boot.scr.uimg")
    ap.add_argument("--no-verify", action="store_true", help="Skip fdtoverlay verification")
    args = ap.parse_args()

    built: dict[str, list[tuple[int, int]]] = {}
    for plain_name in sorted(EXPECTED_TURBO_OPPS):
        plain_dtb = args.boot_dir / plain_name
        if not plain_dtb.is_file():
            continue
        c_dtb = args.boot_dir / paired_c_dtb_name(plain_name)
        if not c_dtb.is_file():
            continue
        out_dtbo = args.out_dir / f"{plain_name}.turbo.dtbo"
        opps = build_turbo_overlay(plain_dtb, c_dtb, out_dtbo, verify_overlay=not args.no_verify)
        built[plain_name] = opps
        print(f"OK {out_dtbo.name}: {[(hz // 1_000_000, uv // 1000) for hz, uv in opps]}")

    if not built:
        raise SystemExit(f"no eligible plain/-c Gen-1 DTB pairs found in {args.boot_dir}")

    stock_uimg = args.boot_dir / "boot.scr.uimg"
    if stock_uimg.is_file():
        stock_scr = extract_uimg_script(stock_uimg.read_bytes())
        turbo_scr = render_boot_script(stock_scr)
        (args.out_dir / "boot.scr").write_text(turbo_scr, encoding="utf-8")
        compile_boot_uimg(turbo_scr, args.out_dir / "boot.scr.uimg")
        print(f"OK boot.scr.uimg ({len(turbo_scr)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
