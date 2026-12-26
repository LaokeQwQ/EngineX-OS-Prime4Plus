#!/usr/bin/env python3
"""cfx_diff.py: differential test driver for the ColorFX effects (python3 -I, standard library only).

  cfx_diff.py --corpus DIR [--manifest FILE] [--bin DIR] [--out DIR] [--case SUBSTR] [--effect NAME] [--keep]
  cfx_diff.py --make-stimuli DIR [--effects a,b] [--rates 44100,48000,96000] [--bin DIR]
  cfx_diff.py --make-synthetic DIR [--bin DIR]          (self-test corpus built from our own renders)

The corpus folder (also COLORFX_REF_DIR) holds a MANIFEST.json, the stimulus files and the reference captures. It stays outside
git and nothing is ever copied out of it: paths in the manifest resolve against it and are read in place. With no corpus the
differential step skips cleanly (exit 0). The manifest format is in DIFF-FORMAT.md next to this file.

Per case, per sample rate and per block size the driver renders with cfx_render, compares with cfx_compare (latency, first
sample, gain, RMS and peak residual, null test, tail, phase, cross-talk) and writes a per-effect report (markdown and JSON):
effect and parameter values, sample rate, block size, input corpus identifier, latency in samples, RMS and peak residual,
maximum tail residual, PASS/FAIL, and the reset and automation results.
Exit code: 0 when every case is ok (PASS, or its `expect` is met), 1 otherwise, 2 on usage or setup errors. """
import array
import hashlib
import json
import os
import struct
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
EFFECTS = ["filter", "crush", "echo", "dub_echo", "noise", "pitch", "reverb", "space", "sweep", "jet", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw"]
BLOCKS_SHORT = [1, 7, 64, 128, 512, 1024, 2048]


# ---------------------------------------------------------------- WAV (minimal, float32 out; PCM and float in)
def read_wav(path):
    with open(path, "rb") as f:
        b = f.read()
    if b[:4] != b"RIFF" or b[8:12] != b"WAVE":
        raise ValueError("not a WAV file: " + path)
    pos, fmt, data = 12, None, None
    while pos + 8 <= len(b):
        cid, clen = b[pos:pos + 4], struct.unpack("<I", b[pos + 4:pos + 8])[0]
        body = pos + 8
        if cid == b"fmt ":
            tag, ch, rate, _, _, bits = struct.unpack("<HHIIHH", b[body:body + 16])
            if tag == 0xFFFE and clen >= 40:
                tag = struct.unpack("<H", b[body + 24:body + 26])[0]
            fmt = (tag, ch, rate, bits)
        elif cid == b"data":
            data = b[body:body + min(clen, len(b) - body)]
            break
        pos = body + clen + (clen & 1)
    if fmt is None or data is None:
        raise ValueError("missing fmt or data chunk: " + path)
    tag, ch, rate, bits = fmt
    bps = bits // 8
    n = len(data) // (bps * ch)
    if tag == 3 and bits == 32:
        a = array.array("f"); a.frombytes(data[:n * ch * 4])
        if sys.byteorder == "big":
            a.byteswap()
        vals = list(a)
    elif tag == 1 and bits == 16:
        a = array.array("h"); a.frombytes(data[:n * ch * 2])
        if sys.byteorder == "big":
            a.byteswap()
        vals = [x / 32768.0 for x in a]
    elif tag == 1 and bits == 24:
        vals = []
        for i in range(n * ch):
            x = data[3 * i] | (data[3 * i + 1] << 8) | (data[3 * i + 2] << 16)
            vals.append((x - (1 << 24) if x & 0x800000 else x) / 8388608.0)
    elif tag == 1 and bits == 32:
        a = array.array("i"); a.frombytes(data[:n * ch * 4])
        vals = [x / 2147483648.0 for x in a]
    else:
        raise ValueError("unsupported WAV format %r in %s" % (fmt, path))
    return rate, ch, [vals[c::ch] for c in range(ch)]


def write_wav(path, rate, planes):
    ch, n = len(planes), len(planes[0])
    inter = array.array("f", [0.0]) * (n * ch)
    for c in range(ch):
        inter[c::ch] = array.array("f", planes[c])
    if sys.byteorder == "big":
        inter.byteswap()
    data = inter.tobytes()
    hdr = b"RIFF" + struct.pack("<I", 36 + len(data)) + b"WAVEfmt " + struct.pack("<IHHIIHH", 16, 3, ch, rate, rate * ch * 4, ch * 4, 32)
    with open(path, "wb") as f:
        f.write(hdr + b"data" + struct.pack("<I", len(data)) + data)


# ---------------------------------------------------------------- tools
class Tools:
    def __init__(self, bindir):
        self.render = os.path.join(bindir, "cfx_render")
        self.compare = os.path.join(bindir, "cfx_compare")
        for t in (self.render, self.compare):
            if not os.access(t, os.X_OK):
                raise SystemExit("cfx_diff: %s not found; build the harness first (sh harness/build.sh) or pass --bin DIR" % t)

    def run(self, argv):
        p = subprocess.run(argv, stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True)
        return p.returncode, p.stdout, p.stderr


def sha_short(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()[:12]


def fmt_param(v):
    return v if isinstance(v, str) else repr(float(v))


def render_args(case, rate, block, params_override=None):
    """cfx_render arguments of a case (no input, no output)."""
    a = ["--effect", case["effect"], "--rate", str(rate), "--channels", str(case.get("channels", 2)), "--block", str(block)]
    for k, v in sorted((case.get("params") or {}).items()):
        a += ["--set", "%s=%s" % (k, fmt_param(v))]
    if case.get("auto"):
        a += ["--auto", case["auto"]]
    for t in case.get("resets") or []:
        a += ["--reset-at", repr(float(t))]
    for s in case.get("rate_switches") or []:
        a += ["--rate-switch", "%s:%d" % (repr(float(s["at"])), int(s["rate"]))]
    if case.get("tail"):
        a += ["--tail", repr(float(case["tail"]))]
    if case.get("mute_ch") is not None:
        a += ["--mute-ch", str(case["mute_ch"])]
    return a


def first_auto_time(auto):
    best = None
    for seg in auto.split(";"):
        seg = seg.strip()
        if ":" not in seg:
            continue
        rest = seg.split(":", 1)[1]
        if rest.startswith("ramp:"):
            rest = rest[5:]
        for pt in rest.split(","):
            if "@" in pt:
                t = float(pt.split("@")[1])
                best = t if best is None else min(best, t)
    return best


def resolve(corpus, p, rate):
    p = p.replace("{rate}", str(rate))
    return p if os.path.isabs(p) else os.path.join(corpus, p)


def compare(tools, ref, ours, case, rate, input_path, tmp, tag, from_s=None):
    args = [tools.compare, ref, ours, "--quiet", "--json", os.path.join(tmp, tag + ".json")]
    if input_path:
        args += ["--input", input_path]
    if case.get("input_end") is not None:
        args += ["--input-end", repr(float(case["input_end"]))]
    if case.get("lag") is not None:
        args += ["--lag", str(int(case["lag"]))]
    if case.get("max_lag"):
        args += ["--max-lag", str(int(case["max_lag"]))]
    if case.get("xtalk_ch") is not None:
        args += ["--xtalk-ch", str(case["xtalk_ch"])]
    if case.get("freqs"):
        args += ["--freqs", ",".join(str(f) for f in case["freqs"])]
    for k, v in sorted((case.get("tolerances") or {}).items()):
        args += ["--thr", "%s=%s" % (k, v)]
    if from_s is not None:
        args += ["--from", repr(float(from_s))]
    rc, out, err = tools.run(args)
    if rc == 2:
        return {"result": "ERROR", "error": (err or out).strip()}
    with open(os.path.join(tmp, tag + ".json")) as f:
        return json.load(f)


def run_case(tools, corpus, case, tmp, corpus_id):
    rows = []
    rates = case.get("rates") or [case["rate"]]
    blocks = case.get("blocks") or [512]
    for rate in rates:
        inp = case.get("input")
        in_path = None
        in_args = []
        in_id = ""
        if isinstance(inp, dict):
            in_args = ["--gen", inp["gen"]]
            if inp.get("duration") is not None:
                in_args += ["--duration", repr(float(inp["duration"]))]
            in_id = "gen:" + inp["gen"]
        else:
            in_path = resolve(corpus, inp, rate)
            in_args = ["--in", in_path]
            in_id = os.path.basename(in_path) + "@" + (sha_short(in_path) if os.path.exists(in_path) else "missing")
        ref = resolve(corpus, case["reference"], rate)
        first = None
        for block in blocks:
            row = {"case": case["id"], "effect": case["effect"], "kind": case.get("kind", "plain"), "rate": rate, "block": block,
                   "channels": case.get("channels", 2), "params": case.get("params") or {}, "auto": case.get("auto"),
                   "resets": case.get("resets") or [], "rate_switches": case.get("rate_switches") or [],
                   "corpus": corpus_id, "input": in_id, "reference": os.path.basename(ref)}
            if not os.path.exists(ref) or (in_path and not os.path.exists(in_path)):
                row.update(result="ERROR", error="missing input or reference file")
                rows.append(row)
                continue
            out = os.path.join(tmp, "o-%s-%d-%d.wav" % (case["id"].replace("/", "_"), rate, block))
            rc, so, se = tools.run([tools.render] + render_args(case, rate, block) + in_args + ["--out", out, "--format", "float32", "--hash", "--quiet"])
            if rc != 0:
                row.update(result="ERROR", error=("cfx_render exit %d: %s" % (rc, se.strip()))[:300])
                rows.append(row)
                continue
            row["hash"] = so.split()[0].split("=")[1]
            if first is not None and row["hash"] == first["hash"]:
                row.update({k: v for k, v in first.items() if k not in ("block", "hash")})
                row["compare_reused"] = True
            else:
                m = compare(tools, ref, out, case, rate, in_path, tmp, "c")
                row["metrics"] = m
                row["result"] = m.get("result", "ERROR")
                if "error" in m:
                    row["error"] = m["error"]
                if case.get("resets"):
                    r = compare(tools, ref, out, case, rate, in_path, tmp, "cr", from_s=max(case["resets"]))
                    row["reset_result"] = r.get("result", "ERROR")
                    row["reset_window"] = {"from_s": max(case["resets"]), "null_db": r.get("null_db"), "peak_res": r.get("peak_res")}
                if case.get("auto"):
                    t0 = first_auto_time(case["auto"]) or 0.0
                    r = compare(tools, ref, out, case, rate, in_path, tmp, "ca", from_s=t0)
                    row["automation_result"] = r.get("result", "ERROR")
                    row["automation_window"] = {"from_s": t0, "null_db": r.get("null_db"), "peak_res": r.get("peak_res")}
                if case.get("rate_switches"):
                    t0 = min(float(s["at"]) for s in case["rate_switches"])
                    r = compare(tools, ref, out, case, rate, in_path, tmp, "cs", from_s=t0)
                    row["ratechange_result"] = r.get("result", "ERROR")
            if first is None:
                first = row
            row["block_invariant"] = row.get("hash") == first.get("hash")
            rows.append(row)
        # all blocks of this (case, rate) must have rendered the same samples
        if len(blocks) > 1:
            same = len({r.get("hash") for r in rows if r["case"] == case["id"] and r["rate"] == rate}) == 1
            for r in rows:
                if r["case"] == case["id"] and r["rate"] == rate:
                    r["block_invariant"] = same
    return rows


def row_pass(row):
    if row.get("result") != "PASS":
        return False
    for k in ("reset_result", "automation_result", "ratechange_result"):
        if row.get(k, "PASS") != "PASS":
            return False
    return row.get("block_invariant", True)


def check_expect(case, rows):
    """Evaluates case['expect'] (used by the synthetic self-test corpus) against the first row. Returns a list of failures."""
    ex, bad = case.get("expect"), []
    if not ex or not rows:
        return bad
    r, m = rows[0], rows[0].get("metrics") or {}
    want = ex.get("result")
    if want and (row_pass(r) if want == "PASS" else not row_pass(r)) is False:
        bad.append("result %s, expected %s" % ("PASS" if row_pass(r) else "FAIL", want))
    if "lag" in ex and (m.get("lag") is None or int(m["lag"]) != int(ex["lag"])):
        bad.append("lag %s, expected %s" % (m.get("lag"), ex["lag"]))
    for key in ("null_db", "gain_db", "tail_diff"):
        if key in ex:
            lo, hi = ex[key]
            v = m.get(key)
            if v is None or not (lo <= v <= hi):
                bad.append("%s %s outside [%s, %s]" % (key, v, lo, hi))
    for key in ("reset_result", "automation_result", "ratechange_result"):
        if key in ex and r.get(key) != ex[key]:
            bad.append("%s %s, expected %s" % (key, r.get(key), ex[key]))
    if "block_invariant" in ex and r.get("block_invariant") != ex["block_invariant"]:
        bad.append("block_invariant %s" % r.get("block_invariant"))
    return bad


def fnum(v, spec="%.3g"):
    return "-" if v is None else spec % v


def md_effect(effect, rows, corpus_id):
    L = ["# ColorFX differential report: %s" % effect, "", "Corpus: `%s`. Reference status: black-box captures; all numbers are measured against them." % corpus_id, ""]
    L.append("| case | rate | block | channels | parameters | input | latency (samples) | RMS res (dBFS) | peak res | max tail res | null (dB) | result | reset | automation |")
    L.append("| --- | ---: | ---: | ---: | --- | --- | ---: | ---: | ---: | ---: | ---: | --- | --- | --- |")
    for r in rows:
        m = r.get("metrics") or {}
        ps = ", ".join("%s=%s" % (k, v) for k, v in sorted(r["params"].items())) or "defaults"
        if r.get("auto"):
            ps += "; auto " + r["auto"]
        res = "PASS" if row_pass(r) else ("ERROR: " + r.get("error", "")[:60] if r.get("result") == "ERROR" else "FAIL")
        if r.get("block_invariant") is False:
            res += " (block-variant)"
        if r.get("case_ok") and not row_pass(r):
            res += " (expected)"
        L.append("| %s | %d | %d | %d | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |" % (
            r["case"], r["rate"], r["block"], r["channels"], ps, r["input"], fnum(m.get("lag_total"), "%.2f"), fnum(m.get("rms_res_dbfs"), "%.1f"),
            fnum(m.get("peak_res")), fnum(m.get("tail_res")), fnum(m.get("null_db"), "%.1f"), res,
            r.get("reset_result", "n/a") if r["resets"] else "n/a", r.get("automation_result", "n/a") if r.get("auto") else "n/a"))
    n_ok = sum(1 for r in rows if row_pass(r))
    L += ["", "%d of %d rows PASS." % (n_ok, len(rows)), ""]
    return "\n".join(L)


def cmd_run(args):
    corpus = args.get("corpus") or os.environ.get("COLORFX_REF_DIR")
    if not corpus:
        print("cfx_diff: SKIP: no capture corpus (give --corpus DIR or set COLORFX_REF_DIR); nothing to compare.")
        return 0
    if not os.path.isdir(corpus):
        print("cfx_diff: corpus folder not found: %s" % corpus, file=sys.stderr)
        return 2
    mpath = args.get("manifest") or os.path.join(corpus, "MANIFEST.json")
    if not os.path.exists(mpath):
        print("cfx_diff: no manifest at %s" % mpath, file=sys.stderr)
        return 2
    with open(mpath) as f:
        man = json.load(f)
    if man.get("format") != 1:
        print("cfx_diff: unsupported manifest format %r (expected 1)" % man.get("format"), file=sys.stderr)
        return 2
    tools = Tools(args["bin"])
    out = args.get("out") or os.path.join(os.getcwd(), "cfx-diff-report")
    os.makedirs(out, exist_ok=True)
    corpus_id = man.get("corpus_id", os.path.basename(os.path.abspath(corpus)))
    cases = [c for c in man["cases"] if (not args.get("case") or args["case"] in c["id"]) and (not args.get("effect") or c["effect"] == args["effect"])]
    all_rows, ok_all, per_effect, expect_notes = [], True, {}, []
    with tempfile.TemporaryDirectory(prefix="cfx-diff-") as tmp:
        for case in cases:
            rows = run_case(tools, corpus, case, tmp, corpus_id)
            bad = check_expect(case, rows)
            case_ok = (not bad) if case.get("expect") else all(row_pass(r) for r in rows)
            for r in rows:
                r["case_ok"] = case_ok
                if bad:
                    r["expect_failures"] = bad
            if not case_ok:
                ok_all = False
                expect_notes.append("%s: %s" % (case["id"], "; ".join(bad) if bad else "not PASS"))
            per_effect.setdefault(case["effect"], []).extend(rows)
            all_rows.extend(rows)
            print("%-4s %s (%d rows)" % ("ok" if case_ok else "FAIL", case["id"], len(rows)))
        if args.get("keep"):
            os.makedirs(os.path.join(out, "renders"), exist_ok=True)
            for fn in os.listdir(tmp):
                if fn.endswith(".wav"):
                    os.replace(os.path.join(tmp, fn), os.path.join(out, "renders", fn))
    summary = ["# ColorFX differential report", "", "Corpus `%s`, manifest `%s`. %d cases, %d rows." % (corpus_id, os.path.basename(mpath), len(cases), len(all_rows)), "",
               "| effect | rows | PASS | FAIL/ERROR |", "| --- | ---: | ---: | ---: |"]
    for eff in sorted(per_effect):
        rows = per_effect[eff]
        npass = sum(1 for r in rows if r.get("case_ok"))
        summary.append("| %s | %d | %d | %d |" % (eff, len(rows), npass, len(rows) - npass))
        with open(os.path.join(out, eff + ".md"), "w") as f:
            f.write(md_effect(eff, rows, corpus_id))
        with open(os.path.join(out, eff + ".json"), "w") as f:
            json.dump({"effect": eff, "corpus": corpus_id, "rows": rows}, f, indent=1, sort_keys=True)
    summary += ["", "Overall: %s" % ("PASS" if ok_all else "FAIL")]
    summary += ["", "Pending items: " + "; ".join(expect_notes)] if expect_notes else []
    with open(os.path.join(out, "REPORT.md"), "w") as f:
        f.write("\n".join(summary) + "\n")
    with open(os.path.join(out, "report.json"), "w") as f:
        json.dump({"corpus": corpus_id, "ok": ok_all, "rows": all_rows}, f, indent=1, sort_keys=True)
    print("report: %s (%s)" % (os.path.join(out, "REPORT.md"), "PASS" if ok_all else "FAIL"))
    return 0 if ok_all else 1


# ---------------------------------------------------------------- stimuli (the capture matrix as INPUT files)
def cmd_stimuli(args):
    tools = Tools(args["bin"])
    d = args["make_stimuli"]
    inp, ref = os.path.join(d, "in"), os.path.join(d, "ref")
    os.makedirs(inp, exist_ok=True)
    os.makedirs(ref, exist_ok=True)
    rates = [int(x) for x in (args.get("rates") or "44100,48000,96000").split(",")]
    effects = (args.get("effects") or ",".join(EFFECTS)).split(",")

    def gen(name, rate, spec, dur, tail, extra=()):
        p = os.path.join(inp, "%s-%d.wav" % (name, rate))
        rc, _, err = tools.run([tools.render, "--effect", "none", "--gen", spec, "--rate", str(rate), "--duration", str(dur), "--tail", str(tail),
                                "--format", "float32", "--quiet", "--out", p] + list(extra))
        if rc != 0:
            raise SystemExit("cfx_diff: stimulus %s failed: %s" % (name, err))
        return p

    for rate in rates:
        gen("impulse", rate, "impulse:0.1:0.5", 0.2, 8.0)
        gen("impulse-L", rate, "impulse:0.1:0.5", 0.2, 8.0, ["--mute-ch", "1"])
        gen("impulse-R", rate, "impulse:0.1:0.5", 0.2, 8.0, ["--mute-ch", "0"])
        gen("noise", rate, "noise:0.25", 3.0, 5.0)
        gen("noise-mono", rate, "noise:0.25", 3.0, 5.0, ["--channels", "1"])
        gen("sweep", rate, "sweep:0.5", 10.0, 5.0)
        gen("sine1k", rate, "sine:1000:0.5", 2.0, 4.0)
        gen("music", rate, "music", 8.0, 4.0)
        # burst: 1 s silence, 1 s noise, 5 s silence (resets during silence, active input, tail)
        body = gen("burst-body", rate, "noise:0.25", 1.0, 0.0)
        r, ch, planes = read_wav(body)
        z = lambda s: [0.0] * int(s * r)
        write_wav(os.path.join(inp, "burst-%d.wav" % rate), r, [z(1.0) + p + z(5.0) for p in planes])
        os.remove(body)
    cases = []
    for eff in effects:
        for rate in rates:
            base = {"effect": eff, "rate": rate, "channels": 2, "blocks": [512]}

            def add(cid, stim, **kw):
                c = dict(base)
                c.update(kw)
                c["id"] = "%s.%s.%d" % (eff, cid, rate)
                c["input"] = "in/%s-%d.wav" % (stim, rate)
                c["reference"] = "ref/%s.wav" % c["id"]
                cases.append(c)

            for ctl, v in (("centre", 0.5), ("min", 0.0), ("max", 1.0)):
                for stim in ("impulse", "noise", "sweep"):
                    add("%s-%s" % (stim, ctl), stim, params={"color": v, "param": 0.5}, kind="plain")
            add("noise-short-blocks", "noise", params={"color": 0.8, "param": 0.5}, blocks=BLOCKS_SHORT, kind="plain")
            add("mono-noise", "noise-mono", params={"color": 0.8, "param": 0.5}, channels=1, kind="plain")
            add("xtalk-L", "impulse-L", params={"color": 1.0, "param": 0.5}, xtalk_ch=0, kind="plain")
            add("xtalk-R", "impulse-R", params={"color": 1.0, "param": 0.5}, xtalk_ch=1, kind="plain")
            add("auto-through-centre", "music", params={"param": 0.5}, auto="color:ramp:0@0,1@4,0@8", kind="automation")
            add("reset-silence", "burst", params={"color": 0.8, "param": 0.5}, resets=[0.5], kind="reset")
            add("reset-active", "burst", params={"color": 0.8, "param": 0.5}, resets=[1.5], kind="reset")
            add("reset-tail", "burst", params={"color": 0.8, "param": 0.5}, resets=[2.5], kind="reset")
            if rate == 48000:
                for other in (44100, 96000):
                    add("rate-%d-to-%d" % (rate, other), "music", params={"color": 0.8, "param": 0.5}, rate_switches=[{"at": 3.0, "rate": other}], kind="ratechange")
    man = {"format": 1, "corpus_id": "REPLACE-WITH-CAPTURE-SET-NAME", "note": "Template: record each case's input through the original effect and store the result as the case's `reference` file "
           "(same rate, channels and length as the input, tail included), then run cfx_diff.py --corpus <this folder>.", "cases": cases}
    with open(os.path.join(d, "MANIFEST.template.json"), "w") as f:
        json.dump(man, f, indent=1)
    with open(os.path.join(d, "STIMULI.md"), "w") as f:
        f.write(STIMULI_MD % {"n": len(cases), "rates": ", ".join(str(r) for r in rates)})
    print("stimuli: %d input files in %s, %d cases in MANIFEST.template.json (rename it to MANIFEST.json once the ref/ files exist)" % (len(os.listdir(inp)), inp, len(cases)))
    return 0


STIMULI_MD = """# Capture matrix (inputs)

Record every case of MANIFEST.template.json: play `in/<stimulus>-<rate>.wav` through the original effect with the controls of the
case (`params`: color, param, hold ... normalised 0..1 or 8-bit codes such as `127c`), save the full output, tail included, at the same
rate, channel count and length as the file `reference` names (under `ref/`). Cases with `auto` need the colour moved along the ramp
`name:ramp:value@seconds,...` (linear, applied every millisecond); cases with `resets` need the effect reset at those times; cases with
`rate_switches` need the effect re-prepared at the new rate at that time while the same sample stream continues.

Stimuli (%(n)s cases at rates %(rates)s):
- impulse (0.5 at 0.1 s, 8 s tail), impulse-L / impulse-R (one channel only, for cross-talk), noise (3 s white, 5 s silence),
  noise-mono, sweep (20 Hz to Nyquist, log, 10 s, then 5 s silence), sine1k, music (8 s + 4 s silence), burst (1 s silence, 1 s noise, 5 s silence).
- controls: centre (0.5), min (0), max (1); short blocks list 1, 7, 64, 128, 512, 1024, 2048; automation 0 -> 1 -> 0 across the centre
  both ways; resets in silence (0.5 s), active input (1.5 s) and tail (2.5 s); rate switches 48000 to 44100 and to 96000 at 3 s.
Nothing here is ever copied into git; keep the folder outside the repository.
"""


# ---------------------------------------------------------------- synthetic self-test corpus
def cmd_synthetic(args):
    tools = Tools(args["bin"])
    d = args["make_synthetic"]
    for sub in ("in", "ref"):
        os.makedirs(os.path.join(d, sub), exist_ok=True)

    def sh(argv):
        rc, so, se = tools.run(argv)
        if rc != 0:
            raise SystemExit("cfx_diff: %s failed: %s" % (os.path.basename(argv[0]), se.strip()))
        return so

    cases = []

    def case(cid, ref, expect, **kw):
        c = {"id": cid, "effect": "_test", "rate": 48000, "channels": 2, "blocks": [512], "input": "in/music-{rate}.wav", "reference": ref, "expect": expect, "tail": 0.0}
        c.update(kw)
        cases.append(c)

    P = {"color": 0.7, "param": 0.6}
    for rate in (44100, 48000, 96000):
        inp = os.path.join(d, "in", "music-%d.wav" % rate)
        sh([tools.render, "--effect", "none", "--gen", "music", "--rate", str(rate), "--duration", "2", "--tail", "1.5", "--format", "float32", "--quiet", "--out", inp])
        sh([tools.render, "--effect", "_test", "--in", inp, "--rate", str(rate), "--set", "color=0.7", "--set", "param=0.6", "--format", "float32", "--quiet",
            "--out", os.path.join(d, "ref", "base-%d.wav" % rate)])
    base = os.path.join(d, "ref", "base-48000.wav")
    rate, ch, planes = read_wav(base)
    # gain error: reference is 0.9 x the render
    write_wav(os.path.join(d, "ref", "gain.wav"), rate, [[0.9 * x for x in p] for p in planes])
    # truncated tail: reference silent after 2.2 s (the input ends at 2.0 s)
    cut = int(2.2 * rate)
    write_wav(os.path.join(d, "ref", "trunc.wav"), rate, [p[:cut] + [0.0] * (len(p) - cut) for p in planes])
    # reset reference: the same render WITHOUT the reset (so a reset case against it must show a residual after the reset)
    sh([tools.render, "--effect", "_test", "--in", os.path.join(d, "in", "music-48000.wav"), "--set", "color=0.7", "--set", "param=0.6", "--set", "feedback=0.8",
        "--auto", "color:ramp:0.7@0,1@1.5", "--format", "float32", "--quiet", "--out", os.path.join(d, "ref", "noreset.wav")])
    sh([tools.render, "--effect", "_test", "--in", os.path.join(d, "in", "music-48000.wav"), "--set", "color=0.7", "--set", "param=0.6", "--set", "feedback=0.8",
        "--auto", "color:ramp:0.7@0,1@1.5", "--reset-at", "2.1", "--format", "float32", "--quiet", "--out", os.path.join(d, "ref", "withreset.wav")])
    sh([tools.render, "--effect", "_test", "--in", os.path.join(d, "in", "music-44100.wav"), "--rate", "44100", "--set", "color=0.7", "--set", "param=0.6", "--set", "feedback=0.8",
        "--rate-switch", "1.0:48000", "--format", "float32", "--quiet", "--out", os.path.join(d, "ref", "rateswitch.wav")])

    case("identical", "ref/base-{rate}.wav", {"result": "PASS", "lag": 0, "null_db": [-400, -250]}, params=P, rates=[44100, 48000, 96000])
    case("short-blocks", "ref/base-48000.wav", {"result": "PASS", "block_invariant": True}, params=P, blocks=BLOCKS_SHORT)
    case("delayed-17", "ref/base-48000.wav", {"result": "FAIL", "lag": 17}, params=dict(P, x0="17c"))
    case("gain-error", "ref/gain.wav", {"result": "FAIL", "lag": 0, "gain_db": [0.85, 0.98], "null_db": [-19.3, -18.9]}, params=P)
    case("other-parameter", "ref/base-48000.wav", {"result": "FAIL", "null_db": [-60, 0]}, params={"color": 0.7, "param": 0.2})
    case("truncated-tail", "ref/trunc.wav", {"result": "FAIL", "tail_diff": [0.02, 5.0]}, params=P, input_end=2.0)
    case("reset-matches", "ref/withreset.wav", {"result": "PASS", "reset_result": "PASS", "automation_result": "PASS", "null_db": [-400, -250]},
         params={"color": 0.7, "param": 0.6, "feedback": 0.8}, auto="color:ramp:0.7@0,1@1.5", resets=[2.1])
    case("reset-missing-in-ref", "ref/noreset.wav", {"result": "FAIL", "reset_result": "FAIL", "automation_result": "FAIL"},
         params={"color": 0.7, "param": 0.6, "feedback": 0.8}, auto="color:ramp:0.7@0,1@1.5", resets=[2.1])
    case("rate-switch-matches", "ref/rateswitch.wav", {"result": "PASS", "ratechange_result": "PASS", "null_db": [-400, -250]},
         params={"color": 0.7, "param": 0.6, "feedback": 0.8}, rate=44100, input="in/music-44100.wav", rate_switches=[{"at": 1.0, "rate": 48000}])
    man = {"format": 1, "corpus_id": "synthetic-selftest", "note": "built by cfx_diff.py --make-synthetic from our own renders of the harness test effect", "cases": cases}
    with open(os.path.join(d, "MANIFEST.json"), "w") as f:
        json.dump(man, f, indent=1)
    print("synthetic corpus: %d cases in %s" % (len(cases), d))
    return 0


def main(argv):
    args = {"bin": os.environ.get("CFX_BIN") or os.path.join(HERE, "build-native")}
    it = iter(argv)
    flags = {"--corpus": "corpus", "--manifest": "manifest", "--bin": "bin", "--out": "out", "--case": "case", "--effect": "effect", "--make-stimuli": "make_stimuli",
             "--make-synthetic": "make_synthetic", "--effects": "effects", "--rates": "rates"}
    try:
        for a in it:
            if a in flags:
                args[flags[a]] = next(it)
            elif a == "--keep":
                args["keep"] = True
            elif a in ("-h", "--help"):
                print(__doc__)
                return 0
            else:
                print("cfx_diff: unknown argument %s (try --help)" % a, file=sys.stderr)
                return 2
    except StopIteration:
        print("cfx_diff: missing value", file=sys.stderr)
        return 2
    if "make_stimuli" in args:
        return cmd_stimuli(args)
    if "make_synthetic" in args:
        return cmd_synthetic(args)
    return cmd_run(args)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
