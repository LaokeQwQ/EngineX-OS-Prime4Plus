#!/usr/bin/env python3
import struct
import sys
from collections import Counter

MAGIC = b"Qspt1WmJOL"

def packets(path):
    with open(path, "rb") as f:
        f.read(24)
        while True:
            hdr = f.read(16)
            if len(hdr) != 16:
                return
            _, _, size, _ = struct.unpack("=IIII", hdr)
            frame = f.read(size)
            if len(frame) < 14 + 20:
                continue
            ip = frame[14:]
            if ip[9] != 17:
                continue
            ihl = (ip[0] & 15) * 4
            udp = ip[ihl:]
            if len(udp) < 8:
                continue
            yield udp[8:]

path = sys.argv[1]
counts = Counter()
sync = []
for p in packets(path):
    if len(p) >= 11 and p[:10] == MAGIC:
        counts[p[10]] += 1
        if p[10] == 0x2a and len(p) >= 0x2c:
            sync.append((p[0x21], p[0x27], struct.unpack(">I", p[0x28:0x2c])[0]))
print("packet_types=" + ",".join(f"0x{k:02x}:{v}" for k, v in sorted(counts.items())))
print("sync_control=" + repr(sync))
