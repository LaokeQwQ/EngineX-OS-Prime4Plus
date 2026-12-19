#!/bin/busybox sh
# init of the test VM (run-vm.sh): mount a small ext4, make a sparse stub, serve it with fan_lazy.
/bin/busybox mkdir -p /bin /sbin /proc /sys /dev /mnt
/bin/busybox --install -s /bin
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev
while read -r m; do insmod "/mod/$m" || echo "insmod $m failed"; done < /mod/order
echo "kernel: $(uname -r)"
fail() { echo "FAIL: $*"; poweroff -f; }
mount -o loop /stub.img /mnt || fail "mount ext4"
SIZE=$(stat -c %s /track.src)
truncate -s "$SIZE" /mnt/track.bin
echo "untouched" > /mnt/other.txt
echo "stub: $SIZE bytes, $(du -k /mnt/track.bin | cut -f1) KiB allocated"
/fan_lazy /mnt /mnt/track.bin /raw.img /map.txt /stats &
sleep 2
[ -d /proc/$! ] || fail "fan_lazy did not start (no pre-content support?)"

echo "== 1. read one 4 KiB block from the middle"
dd if=/mnt/track.bin bs=4096 skip=1000 count=1 2>/dev/null > /a
dd if=/track.src     bs=4096 skip=1000 count=1 2>/dev/null > /b
cmp -s /a /b || fail "middle block differs"
sync; echo "   ok; $(cat /stats); $(du -k /mnt/track.bin | cut -f1) KiB allocated of $((SIZE/1024))"
[ "$(du -k /mnt/track.bin | cut -f1)" -lt 1024 ] || fail "a 4 KiB read filled more than 1 MiB"

echo "== 2. read the whole file"
cmp -s /mnt/track.bin /track.src || fail "content differs"
F1=$(sed 's/.*filled=//' /stats)
echo "   ok, byte-exact; $(cat /stats)"
[ "$F1" = "$SIZE" ] || fail "filled $F1 of $SIZE"

echo "== 3. read it again: nothing is copied twice"
cmp -s /mnt/track.bin /track.src || fail "second read differs"
[ "$(sed 's/.*filled=//' /stats)" = "$F1" ] || fail "second read copied data again"
echo "   ok; $(cat /stats)"

echo "== 4. other files on the file system are not touched"
[ "$(cat /mnt/other.txt)" = untouched ] || fail "other file"
echo "   ok"
echo "PASS: sparse ext4 stub filled on demand from APFS extents through FAN_PRE_ACCESS, byte-exact."
poweroff -f
