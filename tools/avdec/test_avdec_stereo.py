#!/usr/bin/env python3
"""Test of the enginex-avdec stereo modes (--stereo, --framed-stereo) and of the mono modes they must not change.

The helper loads the stock libav 58/56/3 of an Engine OS image, so the test needs them:

  AVDEC='qemu-arm -L /usr/arm-linux-gnueabihf /abs/enginex-avdec' \\
  LD_LIBRARY_PATH=<dir with libavformat.so.58 libavcodec.so.58 libavutil.so.56 libswresample.so.3> \\
  [AVDEC_OLD='... the helper built from the previous source, for the byte-for-byte check'] \\
  python3 -I tools/avdec/test_avdec_stereo.py

Without AVDEC (or without the libs) it exits 0 with a SKIP line. Fixtures are 16-bit WAV files written here
(WAVE_FORMAT_EXTENSIBLE with a channel mask for 5.1), so nothing else is needed.
"""
import math
import os
import shlex
import struct
import subprocess
import sys
import tempfile

SR = 44100
FRAMES = SR  # 1 s


def wav(channels, mask, data_by_ch, sr=SR):
    n = len(data_by_ch[0])
    pcm = bytearray()
    for i in range(n):
        for c in range(channels):
            pcm += struct.pack("<h", int(round(max(-1.0, min(1.0, data_by_ch[c][i])) * 32767)))
    if mask is None:
        fmt = struct.pack("<HHIIHH", 1, channels, sr, sr * channels * 2, channels * 2, 16)
    else:
        guid = b"\x01\x00\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"
        fmt = struct.pack("<HHIIHHHHI", 0xFFFE, channels, sr, sr * channels * 2, channels * 2, 16, 22, 16, mask) + guid
    body = b"WAVE" + b"fmt " + struct.pack("<I", len(fmt)) + fmt + b"data" + struct.pack("<I", len(pcm)) + bytes(pcm)
    return b"RIFF" + struct.pack("<I", len(body)) + body


def sine(freq, amp, n=FRAMES, sr=SR):
    return [amp * math.sin(2 * math.pi * freq * i / sr) for i in range(n)]


def silent(n=FRAMES):
    return [0.0] * n


def run(cmd, *args):
    p = subprocess.run(shlex.split(cmd) + list(args), stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    return p.returncode, p.stdout, p.stderr


def f32(b):
    return struct.unpack("<%df" % (len(b) // 4), b)


fails = []


def check(ok, what):
    print(("ok   " if ok else "FAIL ") + what)
    if not ok:
        fails.append(what)


def main():
    avdec = os.environ.get("AVDEC", "")
    if not avdec:
        print("SKIP: set AVDEC to run the enginex-avdec stereo test")
        return 0
    rc, _, err = run(avdec, "--check")
    if rc != 0:
        print("SKIP: the stock libav 58/56/3 does not load (%s)" % err.decode().strip())
        return 0
    old = os.environ.get("AVDEC_OLD", "")
    tmp = tempfile.mkdtemp(prefix="avdec-stereo-")
    p = {}
    left, right = sine(440, 0.5), sine(1000, 0.25)
    p["stereo"] = os.path.join(tmp, "stereo.wav")
    open(p["stereo"], "wb").write(wav(2, None, [left, right]))
    p["mono"] = os.path.join(tmp, "mono.wav")
    open(p["mono"], "wb").write(wav(1, None, [left]))

    # --- stereo source: real channels, interleaved, length ---
    rc, out, _ = run(avdec, "--stereo", p["stereo"], "0")
    s = f32(out)
    check(rc == 0 and len(s) == 2 * FRAMES, "stereo: 2 channels x %d frames (got %d floats, rc=%d)" % (FRAMES, len(s), rc))
    dl = max(abs(s[2 * i] - left[i]) for i in range(FRAMES))
    dr = max(abs(s[2 * i + 1] - right[i]) for i in range(FRAMES))
    check(dl < 1e-3 and dr < 1e-3, "stereo: L and R are the source channels (max diff %.2g / %.2g)" % (dl, dr))

    # --- framed-stereo: 40-byte EXA3 header and same payload for >=2ch ---
    rc, fout, _ = run(avdec, "--framed-stereo", p["stereo"])
    check(rc == 0 and fout[:4] == b"EXA3" and fout[40:] == out, "framed-stereo: EXA3 40-byte header then the same PCM as --stereo")
    sr_h, ch_h, bits_h = struct.unpack("<III", fout[4:16])
    (total_h,) = struct.unpack("<Q", fout[32:40])
    check(sr_h == SR and ch_h == 2 and bits_h == 16 and fout[16:19] == b"pcm" and total_h == FRAMES, "framed-stereo: sr=%d src channels=%d bits=%d codec=%r total=%d" % (sr_h, ch_h, bits_h, fout[16:32].rstrip(b"\0"), total_h))

    # --- framed-stereo on mono: 40-byte EXA3 header (channels=1) then 1-ch full-level PCM ---
    rc, fm_st, _ = run(avdec, "--framed-stereo", p["mono"], "0")
    ms = f32(fm_st[40:])
    dm = max((abs(ms[i] - left[i]) for i in range(FRAMES)), default=1.0)
    check(rc == 0 and fm_st[:4] == b"EXA3" and struct.unpack("<I", fm_st[8:12])[0] == 1 and len(ms) == FRAMES and dm < 1e-3, "framed-stereo mono: EXA3 1-ch full level (frames %d, max diff %.2g)" % (len(ms), dm))

    # --- worker mode: EXW1 handshake + stereo & mono requests ---
    req_st = b"REQ1" + struct.pack("<III", 1, 0, len(p["stereo"].encode())) + p["stereo"].encode()
    req_mo = b"REQ1" + struct.pack("<III", 0, 0, len(p["mono"].encode())) + p["mono"].encode()
    wp = subprocess.run(shlex.split(avdec) + ["--worker"], input=req_st + req_mo, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    check(wp.returncode == 0 and wp.stdout[:8] == b"EXW1\x01\x00\x00\x00", "worker: EXW1 ready handshake (rc=%d)" % wp.returncode)

    # --- resample ---
    rc, r48, _ = run(avdec, "--stereo", p["stereo"], "48000")
    n48 = len(f32(r48)) // 2
    check(rc == 0 and abs(n48 - 48000) <= 8, "stereo with sr=48000: %d frames (want about 48000)" % n48)

    # --- mono source: L = R = the sample, full level ---
    rc, out, _ = run(avdec, "--stereo", p["mono"], "0")
    s = f32(out)
    mono_frames = len(s) // 2
    same = all(s[2 * i] == s[2 * i + 1] for i in range(mono_frames))
    d = max(abs(s[2 * i] - left[i]) for i in range(mono_frames))
    check(rc == 0 and mono_frames == FRAMES and same and d < 1e-3, "mono: L == R == sample at full level (frames %d, max diff %.2g)" % (mono_frames, d))

    # --- 5.1 downmix (FL FR FC LFE BL BR, mask 0x3F) ---
    def six(**kw):
        ch = [silent() for _ in range(6)]
        for name, i in (("fl", 0), ("fr", 1), ("fc", 2), ("lfe", 3), ("bl", 4), ("br", 5)):
            if name in kw:
                ch[i] = kw[name]
        path = os.path.join(tmp, "six-%s.wav" % "-".join(sorted(kw)))
        open(path, "wb").write(wav(6, 0x3F, ch))
        return path

    def lr(path):
        rc, o, _ = run(avdec, "--stereo", path, "0")
        v = f32(o)
        L, R = v[0::2], v[1::2]
        return rc, len(L), max(map(abs, L), default=0.0), max(map(abs, R), default=0.0), L, R

    x = sine(1000, 0.5)
    rc, n, pl, pr, _, _ = lr(six(fl=x))
    check(rc == 0 and n == FRAMES and pl > 0.1 and pr < 1e-4, "5.1: FL only -> L only (peaks %.3f / %.5f)" % (pl, pr))
    rc, n, pl, pr, _, _ = lr(six(fr=x))
    check(rc == 0 and pl < 1e-4 and pr > 0.1, "5.1: FR only -> R only (peaks %.5f / %.3f)" % (pl, pr))
    rc, n, pl, pr, L, R = lr(six(fc=x))
    check(rc == 0 and pl > 0.1 and max(abs(a - b) for a, b in zip(L, R)) < 1e-6, "5.1: FC -> equal on L and R (peak %.3f)" % pl)
    rc, n, pl, pr, _, _ = lr(six(lfe=x))
    check(rc == 0 and pl < 1e-4 and pr < 1e-4, "5.1: LFE alone is not in the stereo mix (peaks %.5f / %.5f)" % (pl, pr))
    rc, n, pl, pr, _, _ = lr(six(bl=x))
    check(rc == 0 and pl > 0.05 and pr < 1e-4, "5.1: back left -> L only (peaks %.3f / %.5f)" % (pl, pr))
    rc, n, pl, pr, _, _ = lr(six(fl=x, fr=x, fc=x, bl=x, br=x))
    check(rc == 0 and 0.5 < max(pl, pr) < 2.0, "5.1: all channels loud: sane level (float, may pass 1.0 for in-phase content; peak %.3f)" % max(pl, pr))

    # --- the mono modes are unchanged ---
    rc, m, _ = run(avdec, p["stereo"], "0")
    mv = f32(m)
    check(rc == 0 and len(mv) == FRAMES and max(map(abs, mv)) > 0.1, "mono mode: mono mix, %d samples" % len(mv))
    rc, fm, _ = run(avdec, "--framed", p["stereo"])
    check(rc == 0 and fm[:4] == b"EXA2" and len(fm) == 40 + 4 * FRAMES, "--framed: EXA2 40-byte header, mono payload")
    rc, bad, _ = run(avdec, "--stereo")
    check(rc == 2, "--stereo without a path: usage error (rc=%d)" % rc)
    rc, bad, _ = run(avdec, "--stereo", p["stereo"], "123")
    check(rc == 2, "--stereo with an invalid rate: rc=2 (rc=%d)" % rc)

    if old:
        for args in ((p["stereo"], "0"), (p["stereo"], "22050"), (p["stereo"],), (p["mono"], "48000"), ("--framed", p["stereo"]), ("--framed", p["mono"], "32000"), ("--probe", p["stereo"])):
            a = run(avdec, *args)
            b = run(old, *args)
            check(a[:2] == b[:2], "byte for byte as the previous helper: %s" % " ".join(os.path.basename(x) for x in args))

    for f in os.listdir(tmp):
        os.unlink(os.path.join(tmp, f))
    os.rmdir(tmp)
    if fails:
        print("%d check(s) failed" % len(fails))
        return 1
    print("all checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
