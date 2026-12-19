#!/bin/bash
# Run the fanotify lazy-fill prototype (fan_lazy.c) in a throwaway QEMU VM, in the tools/buildhost
# container. A VM is needed because the Docker Desktop kernel has no CONFIG_FANOTIFY_ACCESS_PERMISSIONS;
# the AZ04 kernel (6.18.45-imb) has it. The VM runs Debian's trixie-backports arm64 kernel (>= 6.14).
#   usage: run-vm.sh <raw apfs image> <track.src> <plan.json>
set -euo pipefail
HERE=/src/prototypes/apfs-fanotify-lazy
RAW=$(readlink -f "$1"); SRC=$(readlink -f "$2"); PLAN=$(readlink -f "$3")
W=/work/tmp/fan-lazy; rm -rf "$W"; mkdir -p "$W/root/mod" "$W/k"; cd "$W"
echo "deb http://deb.debian.org/debian trixie-backports main" > /etc/apt/sources.list.d/bp.list
apt-get update -qq
apt-get install -y -qq --no-install-recommends qemu-system-arm busybox-static kmod cpio >/dev/null 2>&1
IMG=$(apt-cache depends linux-image-arm64/trixie-backports | awk '/Depends: linux-image-/{print $2; exit}')
KV=${IMG#linux-image-}
# Since Debian's 6.17 packaging the image is split into -binary (vmlinuz), -modules and -base (config).
for p in "linux-image-$KV" "linux-binary-$KV" "linux-modules-$KV" "linux-base-$KV"; do
    apt-get download -qq "$p" 2>/dev/null || true
done
for d in linux-*.deb; do dpkg-deb -x "$d" k; done
MODS=$(ls -d "k/usr/lib/modules/$KV" "k/lib/modules/$KV" 2>/dev/null | head -1 || true)
VMLINUZ=$(ls "$MODS/vmlinuz" "k/boot/vmlinuz-$KV" 2>/dev/null | head -1 || true)
CONFIG=$(ls "$MODS/config" "k/boot/config-$KV" 2>/dev/null | head -1 || true)
[ -n "$MODS" ] && [ -n "$VMLINUZ" ] || { echo "kernel package layout not understood" >&2; find k -maxdepth 3 >&2; exit 2; }
echo "VM kernel: $KV ($(grep FANOTIFY_ACCESS_PERMISSIONS "$CONFIG"))"

# ext4 and loop are modules in Debian's kernel: copy them with their dependencies, in load order.
BASE=${MODS%/lib/modules/*}
depmod -b "$BASE" "$KV"
: > root/mod/order
for top in loop ext4; do
    modprobe -d "$(cd "$BASE" && pwd)" -S "$KV" --show-depends "$top" | awk '$1=="insmod"{print $2}' | while read -r f; do
        n=$(basename "$f"); n=${n%.xz}
        [ -f "root/mod/$n" ] && continue
        case $f in *.xz) xz -dc "$f" > "root/mod/$n" ;; *) cp "$f" "root/mod/$n" ;; esac
        echo "$n" >> root/mod/order
    done
done

cc -O2 -static -o root/fan_lazy "$HERE/fan_lazy.c"
python3 -I -c "
import json, sys
for e in json.load(open(sys.argv[1]))['extents']: print(e['logical'], e['abs_byte_offset'], e['length'])" "$PLAN" > root/map.txt
truncate -s 64M root/stub.img
mke2fs -q -t ext4 -b 4096 root/stub.img
cp "$RAW" root/raw.img; cp "$SRC" root/track.src
mkdir -p root/bin; cp /bin/busybox root/bin/busybox
install -m 0755 "$HERE/vm-init.sh" root/init
(cd root && find . | cpio -o -H newc --quiet) > initrd.cpio

RAM=$(( $(stat -c %s initrd.cpio) / 1048576 * 3 + 768 ))
timeout 900 qemu-system-aarch64 -M virt -cpu max -m "$RAM" -nographic -no-reboot -nic none \
    -kernel "$VMLINUZ" -initrd initrd.cpio -append "console=ttyAMA0 quiet panic=-1" 2>&1 | tee vm.log | grep -Ev '^\s*$' | tail -40
grep -q '^PASS' vm.log
