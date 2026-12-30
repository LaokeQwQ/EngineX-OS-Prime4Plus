#!/bin/bash
# No root, real block device, mount, sysctl, or host service changes required.
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
export ENGINEX_MIGRATION=$ROOT/rootfs-overlay/usr/libexec/enginex-migration
. "$ENGINEX_MIGRATION"
TMP=$(mktemp -d "$ROOT/tests/.tmp.XXXXXX")
trap 'rm -rf -- "$TMP"' EXIT
STORAGE=$ROOT/rootfs-overlay/usr/local/bin/enginex-storage-mount
PERF=$ROOT/rootfs-overlay/usr/local/bin/enginex-perf-tune
mkdir -p "$TMP/bin"
cat > "$TMP/bin/mock" <<'MOCK'
#!/bin/bash
set -eu
tool=${0##*/}
printf '%s' "$tool" >> "$MOCK_ROOT/log"
printf ' <%s>' "$@" >> "$MOCK_ROOT/log"
printf '\n' >> "$MOCK_ROOT/log"
case $tool in
    blkid)
        dev=${@: -1}
        if [[ $* == *' UUID '* ]]; then
            cat "$MOCK_ROOT/uuid/${dev##*/}"
        else
            cat "$MOCK_ROOT/types/${dev##*/}" 2>/dev/null || exit 2
        fi ;;
    findmnt)
        if [[ $* == *' -S '* ]]; then
            dev=$3 col=3
            [[ $* != *OPTIONS* ]] || col=4
            awk -F '|' -v dev="$dev" -v col="$col" '$1==dev {print $col; found=1} END {exit !found}' "$MOCK_ROOT/mounts"
        else
            path=$5
            if [[ $path == "$ENGINEX_MEDIA_ROOT/enginex-sd-cache" ]]; then
                cat "$MOCK_ROOT/sd-type"
            else
                cat "$MOCK_ROOT/internal-type"
            fi
        fi ;;
    mountpoint)
        target=${@: -1}
        awk -F '|' -v target="$target" '$3==target {found=1} END {exit !found}' "$MOCK_ROOT/mounts" ;;
    mount)
        type= opts= dev= target=
        while (($#)); do
            case $1 in
                -t) type=$2; shift 2 ;;
                -o) opts=$2; shift 2 ;;
                *) if [[ -z $dev ]]; then dev=$1; else target=$1; fi; shift ;;
            esac
        done
        [[ ${MOCK_MOUNT_FAIL:-} != "$type" ]] || exit 32
        [[ ${MOCK_MOUNT_FAIL_TARGET:-} != "$target" ]] || exit 32
        printf '%s|%s|%s|%s\n' "$dev" "$type" "$target" "$opts" >> "$MOCK_ROOT/mounts"
        if [[ ${MOCK_APFS_LIBRARY:-0} == 1 && $type == apfs ]]; then
            mkdir -p "$target/Engine Library"
        fi
        if [[ ${MOCK_PDB:-0} == 1 && $type != apfs ]]; then
            export_dir=${MOCK_EXPORT_DIR:-PIONEER/rekordbox}
            mkdir -p "$target/$export_dir"
            touch "$target/$export_dir/${MOCK_EXPORT_NAME:-export.pdb}"
        fi
        if [[ ${MOCK_FAKE_EXPORT:-0} == 1 ]]; then
            mkdir -p "$target/other/data"
            touch "$target/other/data/export.pdb"
        fi
        if [[ ${MOCK_LIB_SYMLINK:-0} == 1 ]]; then
            ln -s "$MOCK_ROOT/outside" "$target/Engine Library"
        fi ;;
    umount)
        target=${@: -1}
        [[ ${MOCK_BUSY_TARGET:-} != "$target" ]] || exit 32
        awk -F '|' -v target="$target" '$3!=target' "$MOCK_ROOT/mounts" > "$MOCK_ROOT/mounts.new"
        mv "$MOCK_ROOT/mounts.new" "$MOCK_ROOT/mounts" ;;
    fsck.hfsplus) exit "${MOCK_FSCK_RC:-0}" ;;
    modprobe) [[ ${MOCK_MOD_FAIL:-} != "$1" ]] ;;
    taskset)
        if [[ $1 == -c ]]; then shift 2; exec "$@"; fi ;;
    rb-bridge)
        [[ -z ${MOCK_BRIDGE_SLEEP:-} ]] || sleep "$MOCK_BRIDGE_SLEEP"
        if [[ ${MOCK_ENGINE_DB:-0} == 1 ]]; then
            mkdir -p "$2/Engine Library/Database2"
            touch "$2/Engine Library/Database2/m.db"
        fi
        exit "${MOCK_BRIDGE_RC:-0}" ;;
    engine-guardian)
        [[ -z ${MOCK_GUARDIAN_SLEEP:-} ]] || sleep "$MOCK_GUARDIAN_SLEEP"
        exit "${MOCK_GUARDIAN_RC:-0}" ;;
    notify|chown|chrt) exit 0 ;;
    *) exit 127 ;;
esac
MOCK
chmod +x "$TMP/bin/mock"
for tool in blkid findmnt mountpoint mount umount fsck.hfsplus modprobe taskset rb-bridge engine-guardian notify chown chrt; do
    ln -s mock "$TMP/bin/$tool"
done
cat > "$TMP/bin/blocked-host-command" <<'MOCK'
#!/bin/sh
printf '%s\n' "$0 $*" >> "$HOST_COMMAND_LOG"
exit 1
MOCK
chmod +x "$TMP/bin/blocked-host-command"
for tool in systemctl pkill killall reboot ip; do
    ln -s blocked-host-command "$TMP/bin/$tool"
done
export HOST_COMMAND_LOG=$TMP/host-commands.log
: > "$HOST_COMMAND_LOG"
export PATH="$TMP/bin:$PATH"
count=0
fail() { printf 'FAIL: %s\n' "$*" >&2; tail -n 8 "$MOCK_ROOT/log" >&2; exit 1; }
ok() { count=$((count + 1)); printf 'ok %02d - %s\n' "$count" "$*"; }
has() { grep -Fq -- "$1" "$2" || fail "missing $1 in $2"; }
# engine-ui-guard watch in the background until the condition holds: a busy machine needs longer than any fixed time. Ten seconds at most.
watch_until() { # condition [NAME=value...]
    local condition=$1 watch i
    shift
    env "$@" sh "$GUARD" watch > /dev/null 2>&1 & watch=$!
    for ((i = 0; i < 100; i++)); do ! eval "$condition" || break; /bin/sleep .1; done
    kill "$watch" 2>/dev/null || :; wait "$watch" 2>/dev/null || :
}
lacks() { if grep -Fq -- "$1" "$2"; then fail "unexpected $1 in $2"; fi; }
expect_fail() { if "$@" > "$MOCK_ROOT/output" 2>&1; then fail "unexpected success: $*"; fi; }
run_storage() { sh "$STORAGE" "$@" > "$MOCK_ROOT/output" 2>&1; }
fixture() {
    export MOCK_ROOT=$TMP/case-$count
    mkdir -p "$MOCK_ROOT"/{types,uuid,sys/class/block,proc,media,internal,outside}
    export ENGINEX_SYS_ROOT=$MOCK_ROOT/sys ENGINEX_PROC_ROOT=$MOCK_ROOT/proc
    export ENGINEX_RUN_ROOT=$MOCK_ROOT/run ENGINEX_MEDIA_ROOT=$MOCK_ROOT/media
    export ENGINEX_INTERNAL_CACHE=$MOCK_ROOT/internal
    export ENGINEX_UI_DIR=$MOCK_ROOT/ui ENGINEX_PRIMARY_UI_DIR=$MOCK_ROOT/ui ENGINEX_LEGACY_UI_DIR=$MOCK_ROOT/legacy-ui
    export ENGINEX_ASSIGNMENT_DIR=$MOCK_ROOT/assignments ENGINEX_ASSIGNMENT_PATCHED=$MOCK_ROOT/patched
    export ENGINEX_STATE_DIR=$MOCK_ROOT/state ENGINEX_PLANCK_STATE=$MOCK_ROOT/planck.json
    export ENGINEX_ENGINE_GUARDIAN=$TMP/bin/engine-guardian
    export ENGINEX_RB_BRIDGE=$TMP/bin/rb-bridge ENGINEX_STORAGE_NOTIFY=$TMP/bin/notify
    : > "$MOCK_ROOT/log"
    : > "$MOCK_ROOT/mounts"
    printf 'ext4\n' > "$MOCK_ROOT/sd-type"
    printf 'ext4\n' > "$MOCK_ROOT/internal-type"
    unset MOCK_FSCK_RC MOCK_MOUNT_FAIL MOCK_MOD_FAIL MOCK_BUSY_TARGET MOCK_PDB MOCK_FAKE_EXPORT
    unset MOCK_MOUNT_FAIL_TARGET MOCK_APFS_LIBRARY
    unset MOCK_LIB_SYMLINK MOCK_BRIDGE_RC MOCK_BRIDGE_SLEEP ENGINEX_FRONT_SD_DEVICE
    unset ENGINEX_BRIDGE_TIMEOUT ENGINEX_GUARDIAN_TIMEOUT MOCK_ENGINE_DB MOCK_EXPORT_NAME MOCK_EXPORT_DIR MOCK_GUARDIAN_SLEEP MOCK_GUARDIAN_RC
}
device() {
    mkdir -p "$ENGINEX_SYS_ROOT/class/block/$1"
    printf '%s\n' "$2" > "$MOCK_ROOT/types/$1"
    printf '%s\n' "${3:-AABB-1234}" > "$MOCK_ROOT/uuid/$1"
}
sd_device() {
    device mmcblk1p1 "${1:-ext4}" SD-1234
    mkdir -p "$ENGINEX_SYS_ROOT/class/block/mmcblk1/device"
    printf 'SD\n' > "$ENGINEX_SYS_ROOT/class/block/mmcblk1/device/type"
}

fixture
device sda1 hfsplus
printf '/dev/sda1|hfsplus|%s/vivi|ro,nosuid\n' "$ENGINEX_MEDIA_ROOT" > "$MOCK_ROOT/mounts"
mkdir -p "$ENGINEX_MEDIA_ROOT/vivi/.PIONEER/rekordbox"; touch "$ENGINEX_MEDIA_ROOT/vivi/.PIONEER/rekordbox/export.pdb"
ACTION=add DEVNAME=/dev/sda1 run_storage
lacks 'mount ' "$MOCK_ROOT/log"
lacks 'fsck.hfsplus' "$MOCK_ROOT/log"
lacks 'rb-bridge ' "$MOCK_ROOT/log"
has 'read-only' "$MOCK_ROOT/output"
ok 'read-only HFS+ from edisksd is never remounted, checked or written'

fixture
device sda1 exfat
printf '/dev/sda1|exfat|%s/STICK|rw,nosuid\n' "$ENGINEX_MEDIA_ROOT" > "$MOCK_ROOT/mounts"
mkdir -p "$ENGINEX_MEDIA_ROOT/STICK/PIONEER/rekordbox"; touch "$ENGINEX_MEDIA_ROOT/STICK/PIONEER/rekordbox/export.pdb"
MOCK_ENGINE_DB=1 run_storage add /dev/sda1
lacks 'rb-bridge ' "$MOCK_ROOT/log"
lacks 'engine-guardian ' "$MOCK_ROOT/log"
lacks 'mount ' "$MOCK_ROOT/log"
has 'ready: /dev/sda1' "$MOCK_ROOT/output"
ok 'writable export is left to edisksd-hook; the worker never writes databases'

fixture
device sda1 vfat
ENGINEX_MOUNT_WAIT=0 run_storage add /dev/sda1
has 'not mounted by edisksd' "$MOCK_ROOT/output"
lacks 'rb-bridge ' "$MOCK_ROOT/log"
ok 'device not mounted by edisksd is left alone'

fixture
mkdir -p "$ENGINEX_SYS_ROOT/class/block/mmcblk0p7" "$ENGINEX_SYS_ROOT/class/block/mmcblk0/device"
printf 'MMC\n' > "$ENGINEX_SYS_ROOT/class/block/mmcblk0/device/type"
run_storage add /dev/mmcblk0p7
lacks 'findmnt' "$MOCK_ROOT/log"
expect_fail sh "$STORAGE" add /dev/../etc/passwd
expect_fail sh "$STORAGE" add /dev/sdz1x
run_storage --discover
ok 'internal eMMC, malformed devices and coldplug discovery are handled safely'

# BH-GC2-5: --discover also matched the whole disk of a partitioned stick (sda next
# to sda1) and waited the full ENGINEX_MOUNT_WAIT for edisksd to mount it, which it
# never does, holding the storage lock. A stick without partitions is still waited for.
fixture
device sda1 exfat
mkdir -p "$ENGINEX_SYS_ROOT/class/block/sda/sda1"
printf '/dev/sda1|exfat|%s/STICK|rw,nosuid\n' "$ENGINEX_MEDIA_ROOT" > "$MOCK_ROOT/mounts"
start=$(date +%s)
ENGINEX_MOUNT_WAIT=3 run_storage --discover
[[ $(( $(date +%s) - start )) -lt 2 ]] || fail 'discover waited for a partitioned whole disk'
has 'ready: /dev/sda1' "$MOCK_ROOT/output"
lacks 'not mounted by edisksd: /dev/sda' "$MOCK_ROOT/output"
mkdir -p "$ENGINEX_SYS_ROOT/class/block/sdb"
start=$(date +%s)
ENGINEX_MOUNT_WAIT=1 run_storage add /dev/sdb
[[ $(( $(date +%s) - start )) -ge 1 ]] || fail 'a whole disk without partitions must still be waited for'
has 'not mounted by edisksd: /dev/sdb' "$MOCK_ROOT/output"
ok 'coldplug discovery skips partitioned whole disks at once; a superfloppy stick is still waited for'

fixture
mkdir -p "$ENGINEX_PROC_ROOT/sys/"{vm,fs,net/core}
for knob in vm/swappiness vm/vfs_cache_pressure vm/dirty_background_ratio vm/dirty_ratio vm/dirty_background_bytes vm/dirty_bytes vm/dirty_expire_centisecs fs/file-max; do
    printf '99\n' > "$ENGINEX_PROC_ROOT/sys/$knob"
done
for cpu in 0 1 2 3; do
    dir=$ENGINEX_SYS_ROOT/devices/system/cpu/cpu$cpu/cpufreq
    mkdir -p "$dir"
    printf 'ondemand\n' > "$dir/scaling_governor"
    printf '1800000\n' > "$dir/cpuinfo_max_freq"
    printf '600000\n' > "$dir/scaling_min_freq"
    printf '1200000\n' > "$dir/scaling_max_freq"
done
gpu=$ENGINEX_SYS_ROOT/class/devfreq/ffa30000.gpu
mkdir -p "$gpu"
printf 'performance\n' > "$gpu/governor"
printf '100000000 200000000 300000000 400000000 600000000\n' > "$gpu/available_frequencies"
printf '600000000\n' > "$gpu/max_freq"
printf '600000000\n' > "$gpu/min_freq"
printf '100\n' > "$gpu/polling_interval"
for dev in sda sdb sdc sdd mmcblk1; do
    mkdir -p "$ENGINEX_SYS_ROOT/block/$dev/queue/iosched"
    printf '1\n' > "$ENGINEX_SYS_ROOT/block/$dev/queue/add_random"
    printf '1\n' > "$ENGINEX_SYS_ROOT/block/$dev/queue/rq_affinity"
    printf '0\n' > "$ENGINEX_SYS_ROOT/block/$dev/queue/rotational"
    printf '0\n' > "$ENGINEX_SYS_ROOT/block/$dev/queue/iosched/low_latency"
    printf '8\n' > "$ENGINEX_SYS_ROOT/block/$dev/queue/iosched/slice_idle"
done
for dev in sda sdb mmcblk1; do
    mkdir -p "$ENGINEX_SYS_ROOT/block/$dev/queue" "$ENGINEX_SYS_ROOT/block/$dev/bdi"
    printf '0\n' > "$ENGINEX_SYS_ROOT/block/$dev/bdi/strict_limit"
    printf '100\n' > "$ENGINEX_SYS_ROOT/block/$dev/bdi/max_ratio"
done
mkdir -p "$ENGINEX_SYS_ROOT/block/mmcblk1/device"
printf 'SD\n' > "$ENGINEX_SYS_ROOT/block/mmcblk1/device/type"
printf '[none] mq-deadline kyber\n' > "$ENGINEX_SYS_ROOT/block/sda/queue/scheduler"
printf '128\n' > "$ENGINEX_SYS_ROOT/block/sda/queue/read_ahead_kb"
printf '7812500000\n' > "$ENGINEX_SYS_ROOT/block/sdb/size"
printf '128\n' > "$ENGINEX_SYS_ROOT/block/sdb/queue/read_ahead_kb"
mkdir -p "$ENGINEX_SYS_ROOT/devices/platform/ff500000.usb/usb1/1-1/1-1.4/1-1.4:1.0/host0/target0:0:0/0:0:0:0"
printf '152d\n' > "$ENGINEX_SYS_ROOT/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idVendor"
printf '0578\n' > "$ENGINEX_SYS_ROOT/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idProduct"
ln -s "$ENGINEX_SYS_ROOT/devices/platform/ff500000.usb/usb1/1-1/1-1.4/1-1.4:1.0/host0/target0:0:0/0:0:0:0" "$ENGINEX_SYS_ROOT/block/sdc/device"
printf '500000000\n' > "$ENGINEX_SYS_ROOT/block/sdc/size"
printf '128\n' > "$ENGINEX_SYS_ROOT/block/sdc/queue/read_ahead_kb"
# sdd: spinning 2.5" HDD (rotational=1) on BFQ must NEVER receive slice_idle=0 or low_latency=1.
printf 'none mq-deadline [bfq]\n' > "$ENGINEX_SYS_ROOT/block/sdd/queue/scheduler"
printf '1\n' > "$ENGINEX_SYS_ROOT/block/sdd/queue/rotational"
printf '128\n' > "$ENGINEX_SYS_ROOT/block/sdd/queue/read_ahead_kb"
printf '[none]\n' > "$ENGINEX_SYS_ROOT/block/mmcblk1/queue/scheduler"
mkdir -p "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/iosched" "$ENGINEX_SYS_ROOT/block/mmcblk0/bdi" "$ENGINEX_SYS_ROOT/block/mmcblk0/device" "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand"
printf 'MMC\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/device/type"
printf '0\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/bdi/strict_limit"
printf '100\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/bdi/max_ratio"
printf 'none mq-deadline kyber [bfq]\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/scheduler"
printf '1\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/add_random"
printf '1\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/rq_affinity"
printf '0\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/rotational"
printf '0\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/iosched/low_latency"
printf '8\n' > "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/iosched/slice_idle"
for knob in up_threshold sampling_down_factor ignore_nice_load sampling_rate io_is_busy; do printf '0\n' > "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/$knob"; done
printf '10000\n' > "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate_min"
mkdir -p "$ENGINEX_SYS_ROOT/devices/virtual/workqueue"
printf '6\n' > "$ENGINEX_SYS_ROOT/devices/virtual/workqueue/cpumask"
printf ' CPU0 CPU1 CPU2 CPU3\n 42: 1 0 0 0 GIC i2s-audio\n 43: 0 1 0 0 GIC ehci\n' > "$ENGINEX_PROC_ROOT/interrupts"
printf ' 44: 0 1 0 0 GIC ffa30000.gpu\n 45: 0 1 0 0 GIC ehci_hcd\n 46: 0 1 0 0 GIC ffb20000\n' >> "$ENGINEX_PROC_ROOT/interrupts"
printf ' 144: 0 1 0 0 GIC ffa30000.gpu\n 145: 0 1 0 0 GIC ff540000\n 146: 0 1 0 0 GIC ffb20000\n' >> "$ENGINEX_PROC_ROOT/interrupts"
printf ' 51: 0 0 1 0 GIC ff650000.i2c\n 52: 0 1 0 0 GIC panfrost-gpu\n 53: 0 1 0 0 GIC ff940000.vop\n 54: 0 1 0 0 GIC panfrost-job\n 55: 0 0 1 0 GIC eth0\n 65: 0 0 1 0 GIC dw-mci\n' >> "$ENGINEX_PROC_ROOT/interrupts"
for irq in 42 43 44 45 46 51 52 53 54 55 65 144 145 146; do mkdir -p "$ENGINEX_PROC_ROOT/irq/$irq"; printf 'f\n' > "$ENGINEX_PROC_ROOT/irq/$irq/smp_affinity"; done
mkdir -p "$ENGINEX_PROC_ROOT/100/task/"{100,101,102} "$ENGINEX_PROC_ROOT/200"
ln -s /usr/Engine/Engine "$ENGINEX_PROC_ROOT/100/exe"
printf 'EMain\n' > "$ENGINEX_PROC_ROOT/100/comm"
printf '/usr/Engine/Engine\n' > "$ENGINEX_PROC_ROOT/100/cmdline"
printf 'irq/42-i2s\n' > "$ENGINEX_PROC_ROOT/200/comm"
mkdir -p "$ENGINEX_PROC_ROOT/100/task/"{103,104,105,106,107,108,109,110}
for tid in 100 101 102 103 104 105 106 107 108 109 110; do
    policy=0; name=GUI
    if [[ $tid == 101 ]]; then policy=1; name=AudioRT; fi
    if [[ $tid == 102 ]]; then name=AudioHelper; fi
    if [[ $tid == 103 ]]; then name=SceneGraph; fi
    if [[ $tid == 104 ]]; then name=Streamer2; fi
    if [[ $tid == 105 ]]; then name=EMain; fi
    if [[ $tid == 106 ]]; then policy=2; name=AudioRenderer3; fi
    if [[ $tid == 107 ]]; then name=J:I:Takingfreez; fi
    if [[ $tid == 108 ]]; then name=QQmlThread; fi
    if [[ $tid == 109 ]]; then name=TrackLoad1; fi
    if [[ $tid == 110 ]]; then name=AudioOut; fi # named before its RT policy is set
    if (( tid >= 103 )); then printf 'Cpus_allowed_list:\t1\n' > "$ENGINEX_PROC_ROOT/100/task/$tid/status"; fi
    if [[ $tid == 107 ]]; then printf 'Cpus_allowed_list:\t0-3\n' > "$ENGINEX_PROC_ROOT/100/task/$tid/status"; fi
    if [[ $tid == 108 || $tid == 109 ]]; then printf 'Cpus_allowed_list:\t2\n' > "$ENGINEX_PROC_ROOT/100/task/$tid/status"; fi
    printf '%s\n' "$name" > "$ENGINEX_PROC_ROOT/100/task/$tid/comm"
    {
        printf '%s (name with spaces) S' "$tid"
        for ((field=4; field<=40; field++)); do printf ' 0'; done
        printf ' %s\n' "$policy"
    } > "$ENGINEX_PROC_ROOT/100/task/$tid/stat"
done
# OfflineAnalyzer can inherit the GUI's single-CPU mask; include its child too.
mkdir -p "$ENGINEX_PROC_ROOT/300/task"
ln -s /usr/Engine/OfflineAnalyzer "$ENGINEX_PROC_ROOT/300/exe"
printf '/usr/Engine/OfflineAnalyzer\n' > "$ENGINEX_PROC_ROOT/300/cmdline"
cp -r "$ENGINEX_PROC_ROOT/100/task/105" "$ENGINEX_PROC_ROOT/300/task/300"
cp -r "$ENGINEX_PROC_ROOT/100/task/105" "$ENGINEX_PROC_ROOT/300/task/301"
for entry in '201 144-ffa3000' '202 145-ff54000' '203 99-eth0' '204 99-other' '205 146-ffb2000' '206 54-panfrost'; do
    read -r pid name <<< "$entry"
    mkdir -p "$ENGINEX_PROC_ROOT/$pid"
    printf 'irq/%s\n' "$name" > "$ENGINEX_PROC_ROOT/$pid/comm"
done
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
for cpu in 0 1 2 3; do
    has ondemand "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu$cpu/cpufreq/scaling_governor"
    has 1200000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu$cpu/cpufreq/scaling_min_freq"
done
has simple_ondemand "$gpu/governor"
has 300000000 "$gpu/min_freq"
has 20 "$gpu/polling_interval"
has 50 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/up_threshold"
has 10 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_down_factor"
has 30000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate"
has 1 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/io_is_busy"
has '[bfq]' "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/scheduler"
has 1 "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/iosched/low_latency"
has 0 "$ENGINEX_SYS_ROOT/block/mmcblk0/queue/iosched/slice_idle"
has '[bfq]' "$ENGINEX_SYS_ROOT/block/sdd/queue/scheduler"
has 0 "$ENGINEX_SYS_ROOT/block/sdd/queue/iosched/low_latency"
has 8 "$ENGINEX_SYS_ROOT/block/sdd/queue/iosched/slice_idle"
has 0 "$ENGINEX_SYS_ROOT/block/sda/queue/iosched/low_latency"
has 8 "$ENGINEX_SYS_ROOT/block/sda/queue/iosched/slice_idle"
for dev in sda sdb sdc sdd mmcblk0 mmcblk1; do
    has 0 "$ENGINEX_SYS_ROOT/block/$dev/queue/add_random"
    has 2 "$ENGINEX_SYS_ROOT/block/$dev/queue/rq_affinity"
done
has 10 "$ENGINEX_PROC_ROOT/sys/vm/swappiness"
has 50 "$ENGINEX_PROC_ROOT/sys/vm/vfs_cache_pressure"
has 51200 "$ENGINEX_PROC_ROOT/sys/vm/dirty_background_bytes"
has 16777216 "$ENGINEX_PROC_ROOT/sys/vm/dirty_bytes"
has 500 "$ENGINEX_PROC_ROOT/sys/vm/dirty_expire_centisecs"
has 99 "$ENGINEX_PROC_ROOT/sys/vm/dirty_background_ratio"
has 99 "$ENGINEX_PROC_ROOT/sys/vm/dirty_ratio"
has 1048576 "$ENGINEX_PROC_ROOT/sys/fs/file-max"
for dev in sda sdb mmcblk1; do
    has 1 "$ENGINEX_SYS_ROOT/block/$dev/bdi/strict_limit"
    has 15 "$ENGINEX_SYS_ROOT/block/$dev/bdi/max_ratio"
done
has 0 "$ENGINEX_SYS_ROOT/block/mmcblk0/bdi/strict_limit"
has 100 "$ENGINEX_SYS_ROOT/block/mmcblk0/bdi/max_ratio"
has "vm.dirty_background_bytes = 51200" "$ROOT/rootfs-overlay/etc/sysctl.d/90-enginex-perf.conf"
has "vm.dirty_bytes = 16777216" "$ROOT/rootfs-overlay/etc/sysctl.d/90-enginex-perf.conf"
lacks "vm.dirty_background_ratio" "$ROOT/rootfs-overlay/etc/sysctl.d/90-enginex-perf.conf"
lacks "vm.dirty_ratio" "$ROOT/rootfs-overlay/etc/sysctl.d/90-enginex-perf.conf"
has mq-deadline "$ENGINEX_SYS_ROOT/block/sda/queue/scheduler"
has 1024 "$ENGINEX_SYS_ROOT/block/sda/queue/read_ahead_kb"
has 2048 "$ENGINEX_SYS_ROOT/block/sdb/queue/read_ahead_kb"
has 2048 "$ENGINEX_SYS_ROOT/block/sdc/queue/read_ahead_kb"
has none "$ENGINEX_SYS_ROOT/block/mmcblk1/queue/scheduler"
# The env file only held the IRQ patterns and the sweep interval; both are gone.
lacks 'EnvironmentFile=-/etc/default/enginex-perf' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/60-ui-hook.conf"
has 'Environment=QT_LOGGING_CONF=/data/logging.ini' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/60-ui-hook.conf"
# #298 and the perf-slim decision: stock already places the audio DMA IRQ and one RT audio
# thread and one stream decoder per core; moving them made a playing deck stutter while another
# loaded. IRQs, IRQ threads, Engine's (and its analyzer's) threads and the workqueue mask stay as found.
has 6 "$ENGINEX_SYS_ROOT/devices/virtual/workqueue/cpumask"
for irq in 42 43 44 45 46 51 52 53 54 55 65 144 145 146; do has f "$ENGINEX_PROC_ROOT/irq/$irq/smp_affinity"; done
lacks 'taskset' "$MOCK_ROOT/log"
lacks 'chrt' "$MOCK_ROOT/log"
find "$ENGINEX_SYS_ROOT" "$ENGINEX_PROC_ROOT" -type f -exec sha256sum {} + | sort > "$MOCK_ROOT/before"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
find "$ENGINEX_SYS_ROOT" "$ENGINEX_PROC_ROOT" -type f -exec sha256sum {} + | sort > "$MOCK_ROOT/after"
cmp -s "$MOCK_ROOT/before" "$MOCK_ROOT/after" || fail 'performance tuning is not idempotent'
ok 'CPU/GPU clocks, sysctl, read-ahead and schedulers are set and idempotent; IRQs, IRQ threads, Engine threads and the workqueue mask are left to stock'

# Auto-BBR probing + low-bufferbloat TCP/UDP/multicast + loose rp_filter=2 across dual-homed NICs.
mkdir -p "$ENGINEX_PROC_ROOT/sys/net/ipv4/conf/"{all,default,eth0,wlan0,lo}
for knob in net/core/default_qdisc net/core/rmem_default net/core/wmem_default \
    net/ipv4/tcp_congestion_control net/ipv4/tcp_notsent_lowat net/ipv4/tcp_autocorking \
    net/ipv4/tcp_sack net/ipv4/tcp_dsack net/ipv4/tcp_window_scaling net/ipv4/tcp_timestamps \
    net/ipv4/tcp_rfc1337 net/ipv4/tcp_fin_timeout net/ipv4/tcp_keepalive_time \
    net/ipv4/tcp_keepalive_intvl net/ipv4/tcp_keepalive_probes net/ipv4/igmp_max_memberships; do
    printf '99\n' > "$ENGINEX_PROC_ROOT/sys/$knob"
done
for iface in all default eth0 wlan0 lo; do
    printf '1\n' > "$ENGINEX_PROC_ROOT/sys/net/ipv4/conf/$iface/rp_filter"
done
# Stock PRIME 4+ 5.4.0 signed kernel (cubic + reno only): fq_codel + cubic.
printf 'cubic reno\n' > "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_available_congestion_control"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has fq_codel "$ENGINEX_PROC_ROOT/sys/net/core/default_qdisc"
has cubic "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_congestion_control"
has 262144 "$ENGINEX_PROC_ROOT/sys/net/core/rmem_default"
has 262144 "$ENGINEX_PROC_ROOT/sys/net/core/wmem_default"
has 16384 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_notsent_lowat"
has 0 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_autocorking"
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_sack"
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_dsack"
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_window_scaling"
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_timestamps"
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_rfc1337"
has 15 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_fin_timeout"
has 60 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_keepalive_time"
has 10 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_keepalive_intvl"
has 6 "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_keepalive_probes"
has 64 "$ENGINEX_PROC_ROOT/sys/net/ipv4/igmp_max_memberships"
for iface in all default eth0 wlan0; do
    has 2 "$ENGINEX_PROC_ROOT/sys/net/ipv4/conf/$iface/rp_filter"
done
has 1 "$ENGINEX_PROC_ROOT/sys/net/ipv4/conf/lo/rp_filter"
# Kernel with tcp_bbr available: auto-enables fq + bbr.
printf 'cubic reno bbr\n' > "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_available_congestion_control"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has fq "$ENGINEX_PROC_ROOT/sys/net/core/default_qdisc"
has bbr "$ENGINEX_PROC_ROOT/sys/net/ipv4/tcp_congestion_control"
ok 'Auto-BBR selects fq+bbr when tcp_bbr is available and fq_codel+cubic otherwise, with low-bufferbloat TCP, igmp_max_memberships=64, and rp_filter=2'

# No thread sweeper any more: the script leaves nothing running behind Engine.
printf '#!/bin/sh\ntouch "$MOCK_ROOT/slept"\n' > "$TMP/bin/sleep"
chmod +x "$TMP/bin/sleep"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
unlink "$TMP/bin/sleep"
[[ ! -e $MOCK_ROOT/slept ]] || fail 'perf-tune started a delayed or periodic job'
lacks 'taskset' "$MOCK_ROOT/log"
ok 'perf-tune starts no background thread sweeper'

# reserve-thermal must be ignored; a hot cpu-thermal zone drops GPU min_freq to its lowest clock.
mkdir -p "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone0" "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1"
printf 'reserve-thermal\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone0/type"
printf '99000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone0/temp"
printf 'cpu-thermal\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/type"
printf '65000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 300000000 "$gpu/min_freq"
printf '90000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 100000000 "$gpu/min_freq"
# perf_profile: performance (1416000 / 400MHz, pulling CPU floor to 1200000 at 82C) and cool (816000 / 200MHz).
mkdir -p "$ENGINEX_UI_DIR"
printf '65000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
printf 'perf_profile=performance\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 1416000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
has 35 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/up_threshold"
has 15 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_down_factor"
has 20000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate"
has 1 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/io_is_busy"
has 400000000 "$gpu/min_freq"
has 16 "$gpu/polling_interval"
printf '83000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 1200000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
printf '65000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
printf 'perf_profile=cool\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 816000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
has 65 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/up_threshold"
has 8 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_down_factor"
has 50000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate"
has 0 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/io_is_busy"
has 200000000 "$gpu/min_freq"
has 80 "$gpu/polling_interval"
# sampling_rate_min clamp: 35000 clamps performance/balanced to 35000 while cool stays 50000.
printf '35000\n' > "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate_min"
printf 'perf_profile=performance\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 35000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate"
printf 'perf_profile=cool\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 50000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate"
printf '10000\n' > "$ENGINEX_SYS_ROOT/devices/system/cpu/cpufreq/ondemand/sampling_rate_min"
rm -f "$ENGINEX_UI_DIR/settings.conf"
ok 'reserve-thermal is ignored, perf_profile knobs apply with >=82C pullback, and a hot cpu-thermal zone keeps the lowest GPU clock'

# Auto dynamic scheduler tiers (boost/active/idle/thermal) when perf_profile=balanced & auto_sched!=0, without disabling the upstream recording writeback cap.
printf '51200\n' > "$ENGINEX_PROC_ROOT/sys/vm/dirty_background_bytes"
printf '1048576\n' > "$ENGINEX_PROC_ROOT/sys/vm/dirty_bytes"
printf 'balanced\n' > "$MOCK_ROOT/dummy" && rm -f "$MOCK_ROOT/dummy"
printf 'boost\n' > "$MOCK_ROOT/sched-mode"
printf '65000\n' > "$ENGINEX_SYS_ROOT/class/thermal/thermal_zone1/temp"
ENGINEX_SCHED_MODE_FILE="$MOCK_ROOT/sched-mode" sh "$PERF" > "$MOCK_ROOT/output" 2>&1
[[ $(<"$ENGINEX_PROC_ROOT/sys/vm/dirty_background_bytes") == 51200 ]] || fail 'lost writeback background threshold'
[[ $(<"$ENGINEX_PROC_ROOT/sys/vm/dirty_bytes") == 16777216 ]] || fail 'lost recording writeback cap'
has 1416000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
has 400000000 "$gpu/min_freq"
printf 'idle\n' > "$MOCK_ROOT/sched-mode"
ENGINEX_SCHED_MODE_FILE="$MOCK_ROOT/sched-mode" sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 1008000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
has 200000000 "$gpu/min_freq"
printf 'thermal\n' > "$MOCK_ROOT/sched-mode"
ENGINEX_SCHED_MODE_FILE="$MOCK_ROOT/sched-mode" sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 816000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
# auto_sched=0 ignores sched-mode and stays balanced (1200000).
printf 'auto_sched=0\n' > "$ENGINEX_UI_DIR/settings.conf"
printf 'boost\n' > "$MOCK_ROOT/sched-mode"
ENGINEX_SCHED_MODE_FILE="$MOCK_ROOT/sched-mode" sh "$PERF" > "$MOCK_ROOT/output" 2>&1
has 1200000 "$ENGINEX_SYS_ROOT/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
rm -f "$ENGINEX_UI_DIR/settings.conf" "$MOCK_ROOT/sched-mode"
ok 'recording writeback caps preserved and auto_sched dynamic sched-mode tiers apply when enabled'

rm "$gpu/governor"
ln -s /dev/full "$gpu/governor"
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
ok 'an unwritable sysfs knob is nonfatal'

fixture
sh "$PERF" > "$MOCK_ROOT/output" 2>&1
ok 'missing cpufreq, GPU and block facilities are nonfatal'

for service in enginex-storage-discover.service enginex-storage@.service \
    rb-bridge.service.d/50-enginex-background.conf \
    stream-sync.service.d/50-enginex-background.conf ssh.service.d/50-enginex-background.conf \
    sshd.service.d/50-enginex-background.conf; do
    file=$ROOT/rootfs-overlay/etc/systemd/system/$service
    has 'CPUAffinity=2' "$file"
    has 'CPUWeight=10' "$file"
    has 'IOWeight=10' "$file"
done
has 'AllowedCPUs=2' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-background.slice"
has 'CPUWeight=10' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-background.slice"
has 'IOWeight=10' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-background.slice"
has 'MemoryHigh=160M' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-background.slice"
has 'MemoryMax=240M' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-background.slice"
has 'CPUAffinity=2' "$ROOT/rootfs-overlay/etc/systemd/system/engine-guardian.service"
has 'LimitCORE=0' "$ROOT/rootfs-overlay/etc/systemd/system/engine-guardian.service"
has 'LimitCORE=0' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
has 'OOMScoreAdjust=-900' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
has 'OOMScoreAdjust=800' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
has 'OOMScoreAdjust=800' "$ROOT/rootfs-overlay/etc/systemd/system/rb-bridge.service"
has 'Environment=GOMEMLIMIT=48MiB' "$ROOT/rootfs-overlay/etc/systemd/system/rb-bridge.service"
has 'Environment=GOGC=50' "$ROOT/rootfs-overlay/etc/systemd/system/rb-bridge.service"
has 'OOMScoreAdjust=900' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-deemixd.service"
has 'Storage=volatile' "$ROOT/rootfs-overlay/etc/systemd/journald.conf.d/enginex.conf"
has 'RuntimeMaxUse=16M' "$ROOT/rootfs-overlay/etc/systemd/journald.conf.d/enginex.conf"
# Gen-1 still has battery decks. The Gen-2 /data activation script must
# instead remove obsolete power helpers from AC-only PRIME 4+ deployments.
has 'ENV{SYSTEMD_WANTS}+="enginex-power-profile.service"' "$ROOT/rootfs-overlay/etc/udev/rules.d/65-enginex-power.rules"
has 'ExecStart=/usr/local/bin/enginex-perf-tune --if-changed' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-power-profile.service"
bundle_builder=$ROOT/tools/az01-packer/build-data-bundle.py
has 'rm -f "$udev_dir/65-enginex-power.rules"' "$bundle_builder"
has 'rm -f /run/systemd/system/enginex-rb-bridge.service /run/systemd/system/enginex-deemixd.service /run/systemd/system/enginex-power-profile.service' "$bundle_builder"
lacks 'rootfs-overlay/etc/udev/rules.d/65-enginex-power.rules' "$bundle_builder"
lacks 'rootfs-overlay/etc/systemd/system/enginex-power-profile.service' "$bundle_builder"
for service in enginex-storage-discover.service enginex-storage@.service; do
    file=$ROOT/rootfs-overlay/etc/systemd/system/$service
    has 'Nice=19' "$file"
    has 'IOSchedulingClass=idle' "$file"
done
debloat_unit=$ROOT/rootfs-overlay/etc/systemd/system/enginex-debloat.service
has 'CPUAffinity=2' "$debloat_unit"
has 'Nice=10' "$debloat_unit"
has 'IOSchedulingClass=best-effort' "$debloat_unit"
has 'IOSchedulingPriority=7' "$debloat_unit"
has 'IMPORT{builtin}="blkid"' "$ROOT/rootfs-overlay/etc/udev/rules.d/60-enginex-storage.rules"
lacks 'UDISKS_IGNORE' "$ROOT/rootfs-overlay/etc/udev/rules.d/60-enginex-storage.rules"
lacks ', RUN+=' "$ROOT/rootfs-overlay/etc/udev/rules.d/60-enginex-storage.rules"
[[ -f $ROOT/rootfs-overlay/etc/udev/rules.d/61-enginex-sd-highspeed.rules ]] || fail 'missing 61-enginex-sd-highspeed.rules'
has 'ENV{SYSTEMD_WANTS}+="enginex-sd-highspeed.service"' "$ROOT/rootfs-overlay/etc/udev/rules.d/61-enginex-sd-highspeed.rules"
lacks 'RUN+=' "$ROOT/rootfs-overlay/etc/udev/rules.d/61-enginex-sd-highspeed.rules"
[[ -f $ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules ]] || fail 'missing 66-enginex-block-tune.rules'
has 'ATTRS{idVendor}=="152d", ATTRS{idProduct}=="0578"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'ATTR{queue/read_ahead_kb}="2048"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'TEST=="queue/add_random", ATTR{queue/add_random}="0"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'TEST=="queue/rq_affinity", ATTR{queue/rq_affinity}="2"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'ATTR{queue/rotational}=="0", TEST=="queue/iosched/low_latency", ATTR{queue/iosched/low_latency}="1"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'ATTR{queue/rotational}=="0", TEST=="queue/iosched/slice_idle", ATTR{queue/iosched/slice_idle}="0"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'ATTR{power/control}="on"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'ATTR{power/autosuspend_delay_ms}="-1"' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
lacks 'RUN+=' "$ROOT/rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules"
has 'Restart=always' "$ROOT/rootfs-overlay/etc/systemd/system/rb-bridge.service"
ok 'PRIME 4+ CPU 2 background isolation, LimitCORE=0, volatile journald, and systemd/block-tune udev rules are installed'

# rb-bridge and deemixd can be switched off in the console (hook-disable.conf). deemixd
# does not depend on gateway: the console's Deezer jobs use it directly. systemd skips a
# unit whose ExecCondition exits 1 (systemd >= 243; SC LIVE 4 5.3.0 has 255; an older
# systemd ignores the line with a warning and the service runs as before the switch).
FEATURE_ON=$ROOT/rootfs-overlay/usr/local/bin/enginex-feature-on
has 'ExecCondition=/usr/local/bin/enginex-feature-on rb-bridge' "$ROOT/rootfs-overlay/etc/systemd/system/rb-bridge.service"
has 'ExecCondition=/usr/local/bin/enginex-feature-on deemixd' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-deemixd.service"
[[ -x $FEATURE_ON ]] || fail 'enginex-feature-on must be executable'
FEATURE_DIR=$(mktemp -d)
ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" rb-bridge || fail 'no hook-disable.conf: every service runs'
printf '# all on\nstems, zoom30\n' > "$FEATURE_DIR/hook-disable.conf"
ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" rb-bridge || fail 'rb-bridge not named: it runs'
printf 'stems\nrb-bridge   # no Pro DJ Link\n' > "$FEATURE_DIR/hook-disable.conf"
! ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" rb-bridge || fail 'rb-bridge named: it must not run'
grep -q 'enginex-feature-on deemixd gateway' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-deemixd.service" && fail 'deemixd must not wait for gateway'
printf 'zoom30,gateway\n' > "$FEATURE_DIR/hook-disable.conf"
ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" deemixd || fail 'gateway off: deemixd still runs'
printf 'deemixd\n' > "$FEATURE_DIR/hook-disable.conf"
! ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" deemixd || fail 'deemixd named: it must not run'
printf '# rb-bridge\nxrb-bridge\n' > "$FEATURE_DIR/hook-disable.conf"
ENGINEX_CUSTOM=$FEATURE_DIR sh "$FEATURE_ON" rb-bridge || fail 'a comment or another name does not count'
rm -rf "$FEATURE_DIR"
ok 'rb-bridge and deemixd follow hook-disable.conf'

for script in "$STORAGE" "$PERF" "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" "$ROOT/rootfs-overlay/usr/local/bin/enginex-feature-on" "$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard" "$ROOT/rootfs-overlay/usr/local/bin/enginex-sd-highspeed"; do
    [[ $(head -n 1 "$script") == '#!/bin/sh' ]] || fail "$script must use /bin/sh (no bash on Engine OS)"
    if command -v busybox >/dev/null; then busybox sh -n "$script" || fail "busybox sh syntax: $script"; else sh -n "$script"; fi
done

# Gen-1 images carry the overlay, so the guard's default path is a shipped file. A Gen-2 bundle has no
# /usr/libexec: its guard runs from bin/ and finds the script beside itself.
[[ -x $ROOT/rootfs-overlay/usr/libexec/enginex-migration ]] || fail 'the migration script must ship where the guard looks first'
has '${ENGINEX_MIGRATION:-/usr/libexec/enginex-migration}' "$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard"
mkdir -p "$TMP/bundle/bin"
cp "$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard" "$TMP/bundle/bin/"
printf 'echo sibling\nexit 0\n' > "$TMP/bundle/bin/enginex-migration"
[[ $(ENGINEX_MIGRATION=$TMP/none sh "$TMP/bundle/bin/engine-ui-guard") == sibling ]] || fail 'a Gen-2 bundle guard must find the migration script beside it'
ok 'device scripts run under /bin/sh; engine-ui-guard finds the migration script at /usr/libexec (Gen-1) or beside itself (Gen-2 bundle)'

# Gen-2 bundles put rb-bridge and stream-sync in bin/ beside engine-ui-guard and pass them through
# the engine.service drop-in; pre and launch must invoke those bundle programs, not /usr/local/bin.
bg="$TMP/bundle-guard"
mkdir -p "$bg/bin" "$bg/ui" "$bg/settings-copy" "$bg/data/Engine Library/Database2"
cp "$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard" "$bg/bin/"
cp "$ROOT/rootfs-overlay/usr/libexec/enginex-migration" "$bg/bin/"
cat > "$bg/bin/rb-bridge" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$BUNDLE_GUARD_RB_LOG"
SH
cat > "$bg/bin/stream-sync" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$BUNDLE_GUARD_SS_LOG"
SH
printf '#!/bin/sh\nexit 0\n' > "$bg/bin/engine-guardian"
chmod +x "$bg/bin/"*
printf '{"id":"test","action":"apply"}\n' > "$bg/settings-copy/operation.json"
env BUNDLE_GUARD_RB_LOG="$bg/rb-bridge.log" \
    ENGINEX_MIGRATION="$TMP/none" \
    ENGINEX_UI_DIR="$bg/ui" \
    ENGINEX_PRIMARY_UI_DIR="$bg/ui" \
    ENGINEX_LEGACY_UI_DIR="$bg/legacy" \
    ENGINEX_ENGINE_DATA_DIR="$bg/data" \
    ENGINEX_STREAMING_ACCOUNTS="$bg/accounts.json" \
    ENGINEX_QUIT_REASON_FILE="$bg/reason" \
    ENGINEX_ASSIGNMENT_DIR="$bg/assignments" \
    ENGINEX_ASSIGNMENT_PATCHED="$bg/patched" \
    ENGINEX_CUSTOM="$bg/custom" \
    ENGINEX_STATE_DIR="$bg/state" \
    ENGINEX_PLANCK_STATE="$bg/planck.json" \
    ENGINEX_GUARD_PRE_MARK="$bg/pre-mark" \
    ENGINEX_ENGINE_GUARDIAN="$bg/bin/engine-guardian" \
    ENGINEX_RB_BRIDGE="$bg/bin/rb-bridge" \
    ENGINEX_STREAM_SYNC="$bg/bin/stream-sync" \
    sh "$bg/bin/engine-ui-guard" pre >/dev/null 2>&1
[[ -s $bg/rb-bridge.log && $(cat "$bg/rb-bridge.log") == "--prune-rgb-overviews $bg/data/Engine Library/Database2" ]] ||
    fail 'a Gen-2 bundle guard pre must invoke ENGINEX_RB_BRIDGE with the library Database2 path'
env BUNDLE_GUARD_SS_LOG="$bg/stream-sync.log" \
    ENGINEX_MIGRATION="$TMP/none" \
    ENGINEX_UI_DIR="$bg/ui" \
    ENGINEX_PRIMARY_UI_DIR="$bg/ui" \
    ENGINEX_LEGACY_UI_DIR="$bg/legacy" \
    ENGINEX_ENGINE_DATA_DIR="$bg/data" \
    ENGINEX_STREAMING_ACCOUNTS="$bg/accounts.json" \
    ENGINEX_QUIT_REASON_FILE="$bg/reason" \
    ENGINEX_ASSIGNMENT_DIR="$bg/assignments" \
    ENGINEX_ASSIGNMENT_PATCHED="$bg/patched" \
    ENGINEX_CUSTOM="$bg/custom" \
    ENGINEX_STATE_DIR="$bg/state" \
    ENGINEX_PLANCK_STATE="$bg/planck.json" \
    ENGINEX_GUARD_PRE_MARK="$bg/pre-mark" \
    ENGINEX_UI_HOOK=/nonexistent/test-only-hook.so \
    ENGINEX_ENGINE_GUARDIAN="$bg/bin/engine-guardian" \
    ENGINEX_RB_BRIDGE="$bg/bin/rb-bridge" \
    ENGINEX_STREAM_SYNC="$bg/bin/stream-sync" \
    sh "$bg/bin/engine-ui-guard" launch /bin/true >/dev/null 2>&1
[[ -s $bg/stream-sync.log && $(cat "$bg/stream-sync.log") == "--settings-copy-prestart" ]] ||
    fail 'a Gen-2 bundle guard launch must invoke ENGINEX_STREAM_SYNC for --settings-copy-prestart'
ok 'Gen-2 bundle engine-ui-guard invokes ENGINEX_RB_BRIDGE in pre and ENGINEX_STREAM_SYNC in launch'

# #309: copying the full overlay must leave a stock iw and its full command set in charge.
iw_root=$TMP/iw-stock
mkdir -p "$iw_root/usr/sbin"
printf '#!/bin/sh\nprintf "stock iw: %%s\\n" "$*"\n' > "$iw_root/usr/sbin/iw"
chmod 755 "$iw_root/usr/sbin/iw"
cp -a "$ROOT/rootfs-overlay/." "$iw_root/"
for subcommand in link scan; do
    result=$(PATH="$iw_root/usr/local/bin:$iw_root/usr/bin:$iw_root/usr/sbin:$iw_root/bin:$iw_root/sbin" iw dev wlan0 "$subcommand")
    [[ $result == "stock iw: dev wlan0 $subcommand" ]] || fail 'overlay shadows stock iw'
done
ok 'overlay does not shadow stock iw'

suite_share=$TMP/suite-share suite_dir=$TMP/suite-bin
mkdir -p "$suite_share"
printf '#!/bin/sh\necho image-1 "$@"\n' | gzip -c > "$suite_share/enginex-suite.gz"
run_suite() { ENGINEX_SUITE_SHARE=$suite_share ENGINEX_SUITE_DIR=$suite_dir sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" x; }
[[ $(run_suite) == 'image-1 x' ]] || fail 'suite archive is unpacked on first start'
printf '#!/bin/sh\necho hand "$@"\n' > "$suite_dir/enginex-suite"
touch -t 200001010000 "$suite_dir/enginex-suite"
[[ $(run_suite) == 'hand x' ]] || fail 'a hand-deployed suite survives restarts of the same image'
printf '#!/bin/sh\necho image-2 "$@"\n' | gzip -c > "$suite_share/enginex-suite.gz"
touch -t 200001010000 "$suite_share/enginex-suite.gz"
touch "$suite_dir/enginex-deemixd" "$suite_dir/stems-processor" "$suite_dir/enginex-suite.prev" "$suite_dir/enginex-suite.pre-x" "$suite_dir/drmgrab"
[[ $(run_suite) == 'image-2 x' ]] || fail 'a new image archive replaces the suite even with an older mtime'
[[ ! -e $suite_dir/enginex-deemixd && ! -e $suite_dir/stems-processor && ! -e $suite_dir/enginex-suite.prev && ! -e $suite_dir/enginex-suite.pre-x && -e $suite_dir/drmgrab ]] ||
    fail 'a new image removes the replaced standalone binaries and backups only'
ok 'suite binary follows the image archive content, not mtime'
# Snapshot an interrupted A -> B install immediately after renaming the binary.
# If the next boot goes back to image A, B must never match A's archive id.
(
    export turn="$TMP/suite-turn"
    export real_mv="$(command -v mv)"
    export ENGINEX_SUITE_RAM_DIR="$turn/ram"
    suite_dir=$turn/bin
    mkdir -p "$turn/wrap" "$turn/new"
    [[ $(run_suite) == 'image-2 x' ]] || fail 'seed suite for rollback'
    previous=$suite_share
    suite_share=$turn/new
    printf '#!/bin/sh\necho next "$@"\n' | gzip -c > "$suite_share/enginex-suite.gz"
    cat > "$turn/wrap/mv" <<'SH'
#!/bin/sh
set -eu
if [ "$#" -eq 3 ] && [ "$3" = "$turn/bin/enginex-suite" ]; then
    [ "$mode" != fail ] || exit 1
    "$real_mv" "$@"
    cp -a "$turn/bin" "$turn/interrupt"
    exit 0
fi
exec "$real_mv" "$@"
SH
    chmod +x "$turn/wrap/mv"
    # A failed binary rename must leave the previous pair intact and run B from RAM.
    old_id=$(cat "$suite_dir/enginex-suite.id")
    [[ $(mode=fail PATH="$turn/wrap:$PATH" run_suite 2>"$turn/err") == 'next x' ]] ||
        fail 'failed suite rename did not run the RAM fallback'
    [[ $("$suite_dir/enginex-suite" x) == 'image-2 x' && $(cat "$suite_dir/enginex-suite.id") == "$old_id" ]] ||
        fail 'failed suite rename disturbed the old binary/id pair'
    export ENGINEX_SUITE_RAM_DIR="$turn/next-ram"
    [[ $(mode=snapshot PATH="$turn/wrap:$PATH" run_suite) == 'next x' ]] || fail 'new suite did not launch'
    suite_dir=$turn/interrupt
    suite_share=$previous
    [[ $("$suite_dir/enginex-suite" x) == 'next x' ]] || fail 'fixture missed the suite rename'
    interrupted_id=$(cat "$suite_dir/enginex-suite.id" 2>/dev/null || :)
    got=$(run_suite)
    [[ $got == 'image-2 x' ]] || fail "rollback launched the wrong suite: $got"
    [[ $interrupted_id != "$old_id" ]] || fail 'legacy rollback would accept the wrong suite'
    [[ $(cat "$suite_dir/enginex-suite.id") == "$old_id" ]] || fail 'rollback left stale suite id'
)
ok 'suite binary and archive id agree after interrupted upgrade and rollback'
# #234: the first start after an update from 5.3.0.4 (the legacy suite in the same /data bin dir)
# removes the old-named suite, its id and temporaries, and leaves only the new one.
printf '#!/bin/sh\necho image-3 "$@"\n' | gzip -c > "$suite_share/enginex-suite.gz"
printf '#!/bin/sh\necho old\n' > "$suite_dir/$legacy_suite"
printf 'old-id\n' > "$suite_dir/$legacy_suite.id"
touch "$suite_dir/$legacy_suite.123.tmp" "$suite_dir/$legacy_deemix"
[[ $(run_suite) == 'image-3 x' ]] || fail 'the renamed suite is unpacked next to an old-named one'
for f in "$legacy_suite" "$legacy_suite.id" "$legacy_suite.123.tmp" "$legacy_deemix"; do
    [[ ! -e $suite_dir/$f ]] || fail "update from an older release leaves $f in the suite dir"
done
[[ -x $suite_dir/enginex-suite && -e $suite_dir/drmgrab ]] || fail 'old-name cleanup removed the new suite or a foreign file'
ok 'suite unpack removes the binaries an older release unpacked under its old name (#234)'
# /data takes no more data. The programs of this image run from memory, what is installed stays as it was,
# and that is said once. The room a unit cannot get is simulated by a gzip that fails when it is to write into the
# installed directory (ENOSPC for that directory only: the copy in memory is made on the same host disk).
ram_dir=$TMP/suite-ram suite_full=$TMP/suite-full
mkdir -p "$suite_full/bin"
real_gzip=$(command -v gzip)
cat > "$suite_full/bin/gzip" <<SH
#!/bin/sh
case \$(readlink /proc/\$\$/fd/1) in "$suite_dir"/*) echo 'gzip: write error: No space left on device' >&2; exit 1 ;; esac
exec $real_gzip "\$@"
SH
chmod +x "$suite_full/bin/gzip"
printf '#!/bin/sh\necho image-4 "$@"\n' | gzip -c > "$suite_share/enginex-suite.gz"
run_full() { PATH=$suite_full/bin:$PATH ENGINEX_SUITE_RAM_DIR=$ram_dir ENGINEX_SUITE_SHARE=$suite_share ENGINEX_SUITE_DIR=$suite_dir sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" x; }
installed=$(cat "$suite_dir/enginex-suite"); installed_id=$(cat "$suite_dir/enginex-suite.id")
[[ $(run_full 2> "$TMP/suite-full.err") == 'image-4 x' ]] || fail 'a suite that cannot be unpacked for want of room must run from memory'
[[ $(grep -c 'no room on internal storage' "$TMP/suite-full.err") == 1 ]] || fail 'running from memory must be said once'
[[ $(cat "$suite_dir/enginex-suite") == "$installed" && $(cat "$suite_dir/enginex-suite.id") == "$installed_id" ]] ||
    fail 'the installed suite must stay as it is when there is no room for the new one'
[[ -z $(ls "$suite_dir"/enginex-suite.*.tmp 2> /dev/null) ]] || fail 'the failed unpack left its temporary behind'
[[ $(run_full 2> "$TMP/suite-full2.err") == 'image-4 x' && ! -s $TMP/suite-full2.err ]] || fail 'the next unit starts from the copy in memory, silently, without another write to /data'
# three services of one boot start at the same moment: one says it, none leaves a temporary, none writes it twice into memory
ram_dir=$TMP/suite-ram2
for n in 1 2 3; do run_full 2> "$TMP/suite-par$n.err" > "$TMP/suite-par$n.out" & done
wait
[[ $(cat "$TMP"/suite-par?.err | grep -c 'no room on internal storage') == 1 && $(cat "$TMP"/suite-par?.out | grep -c '^image-4 x$') == 3 ]] ||
    fail 'three simultaneous starts with no room on /data must all run, and say it once'
[[ -z $(ls "$suite_dir"/enginex-suite.*.tmp 2> /dev/null) ]] || fail 'simultaneous failed unpacks left a temporary behind'
[[ $(run_suite) == 'image-4 x' && -x $suite_dir/enginex-suite && $(cat "$suite_dir/enginex-suite.id") != "$installed_id" ]] || fail 'with room again the suite is installed as before'
ok 'a suite that cannot be unpacked for want of room runs from memory, the installed one stays, said once'

(
    suite_side=$TMP/suite-side suite_side_bin=$TMP/suite-side-bin suite_side_tools=$TMP/suite-side-tools
    mkdir -p "$suite_side" "$suite_side_bin" "$suite_side_tools"
    # Build two valid concatenated-member .gz archives of identical length, first 4 KiB, and last 4 KiB,
    # differing only in middle bytes, to verify full-archive SHA-256 defeats partial-slice sidecar trust (P1-1).
    python3 - "$suite_side/a1.gz" "$suite_side/a2.gz" <<'PY'
import sys, zlib

def gz_member(raw: bytes) -> bytes:
    c = zlib.compressobj(level=0, wbits=16 + zlib.MAX_WBITS)
    return c.compress(raw) + c.flush()

head = gz_member(b"#!/bin/sh\n# " + b"H" * 5000 + b"\n")
mid1 = gz_member(b'echo middle-v1 "$@"\n')
mid2 = gz_member(b'echo middle-v2 "$@"\n')
tail = gz_member(b"# " + b"T" * 5000 + b"\n")
a1 = head + mid1 + tail
a2 = head + mid2 + tail
assert len(a1) == len(a2) > 8192, (len(a1), len(a2))
assert a1[:4096] == a2[:4096]
assert a1[-4096:] == a2[-4096:]
assert a1 != a2
open(sys.argv[1], "wb").write(a1)
open(sys.argv[2], "wb").write(a2)
PY
    cp "$suite_side/a1.gz" "$suite_side/enginex-suite.gz"
    _full=$(sha256sum < "$suite_side/enginex-suite.gz" | cut -d' ' -f1)
    _sz=$(stat -c '%s' "$suite_side/enginex-suite.gz")
    _edge=$({ dd if="$suite_side/enginex-suite.gz" bs=4096 count=1 2>/dev/null; tail -c 4096 "$suite_side/enginex-suite.gz" 2>/dev/null; } | sha256sum | cut -d' ' -f1)
    printf '%s %s %s\n' "$_full" "$_sz" "$_edge" > "$suite_side/enginex-suite.gz.sha256"
    touch -d '2026-01-02 00:00:00Z' "$suite_side/enginex-suite.gz"
    touch -d '2026-01-01 00:00:00Z' "$suite_side/enginex-suite.gz.sha256"
    _real_sha=$(command -v sha256sum)
    _real_gzip=$(command -v gzip)
    cat > "$suite_side_tools/sha256sum" <<SH
#!/bin/sh
_tmp=\$(mktemp)
cat > "\$_tmp"
wc -c < "\$_tmp" >> "$suite_side/sha.sizes"
"$_real_sha" < "\$_tmp"
rm -f "\$_tmp"
SH
    cat > "$suite_side_tools/gzip" <<SH
#!/bin/sh
printf '1\n' >> "$suite_side/gzip.calls"
exec "$_real_gzip" "\$@"
SH
    chmod +x "$suite_side_tools/sha256sum" "$suite_side_tools/gzip"
    out=$(PATH="$suite_side_tools:$PATH" ENGINEX_SUITE_SHARE=$suite_side ENGINEX_SUITE_DIR=$suite_side_bin sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" y)
    [[ $out == 'middle-v1 y' ]] || fail 'enginex-suite-exec failed on initial archive'
    out=$(PATH="$suite_side_tools:$PATH" ENGINEX_SUITE_SHARE=$suite_side ENGINEX_SUITE_DIR=$suite_side_bin sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" z)
    [[ $out == 'middle-v1 z' ]] || fail 'enginex-suite-exec failed on cached warm run'
    [[ $(wc -l < "$suite_side/gzip.calls") == 1 ]] || fail 'warm run unexpectedly re-extracted unchanged archive'
    while IFS= read -r _n; do
        [[ $_n -eq $_sz ]] || fail "enginex-suite-exec hashed $_n bytes instead of complete $_sz-byte archive"
    done < "$suite_side/sha.sizes"
    # Replace ONLY middle bytes keeping identical size, identical head/tail 4 KiB, older mtime, and stale .sha256 sidecar.
    cp "$suite_side/a2.gz" "$suite_side/enginex-suite.gz"
    touch -d '2025-12-31 00:00:00Z' "$suite_side/enginex-suite.gz"
    out=$(PATH="$suite_side_tools:$PATH" ENGINEX_SUITE_SHARE=$suite_side ENGINEX_SUITE_DIR=$suite_side_bin sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" w)
    [[ $out == 'middle-v2 w' ]] || fail 'enginex-suite-exec trusted stale sidecar across middle-byte replacement'
    [[ $(wc -l < "$suite_side/gzip.calls") == 2 ]] || fail 'middle-byte tamper did not trigger re-extraction'
    [[ $(cat "$suite_side_bin/enginex-suite.id") == $(sha256sum < "$suite_side/a2.gz" | cut -d' ' -f1) ]] ||
        fail 'enginex-suite.id was not updated to replacement full SHA-256'
)
ok 'enginex-suite-exec hashes full archive SHA-256 and catches middle-byte tampering despite stale sidecar'

fixture
expect_fail env TARGET_CONFIG= TARGET_SYMVERS= bash "$ROOT/kernel-modules/build_modules.sh" modules
has 'TARGET_CONFIG' "$MOCK_ROOT/output"
expect_fail env EXPECTED_RELEASE=6.6.119-rt TARGET_CONFIG= TARGET_SYMVERS= bash "$ROOT/kernel-modules/build_modules.sh" modules
has '6.18.57-az01' "$MOCK_ROOT/output"
expect_fail env QEMU_ZIMAGE= HFSPLUSX_KO= KERNEL_SRC= FSCK_HFSPLUS=/nonexistent bash "$ROOT/kernel-modules/test_hfsplusx_qemu.sh"
ok 'module build and QEMU harness refuse missing or stale ABI inputs before building'
debloat_root=$TMP/debloat-root
mkdir -p "$debloat_root/etc"
printf '127.0.0.1 localhost\n0.0.0.0 inmusicbrands.com\n' > "$debloat_root/etc/hosts"
sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --root "$debloat_root"
sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --root "$debloat_root"
lacks '0.0.0.0 inmusicbrands.com' "$debloat_root/etc/hosts"
lacks 'address=/inmusicbrands.com/' "$debloat_root/etc/dnsmasq.d/enginex-telemetry.conf"
has '0.0.0.0 telemetry.inmusicbrands.com' "$debloat_root/etc/hosts"
has 'address=/logstash.inmusicbrands.com/0.0.0.0' "$debloat_root/etc/dnsmasq.d/enginex-telemetry.conf"
[[ $(grep -c 'logstash.inmusicbrands.com' "$debloat_root/etc/hosts") == 1 ]] || fail 'hosts entries duplicated'
has 'EnableOnlineCheck = true' "$debloat_root/etc/connman/main.conf"
has 'OnlineCheckIPv4URL = http://ipv4.connman.inmusicbrands.com/' "$debloat_root/etc/connman/main.conf"
has 'PreferredTechnologies=wifi,ethernet' "$debloat_root/etc/connman/main.conf"
has 'CONNMAN_DISCOVER_RETRIES=5' "$debloat_root/etc/systemd/system/connman.service.d/disable_dhcp_retries.conf"
has '[ntfs3]' "$debloat_root/etc/edisksd/main.conf"
lacks '[hfsplus]' "$debloat_root/etc/edisksd/main.conf"
# #60: Bluetooth stays on for every board (JC11, JC16, JP07, JP13); nothing masks it.
grep -Eq '^ +rfkill unblock bluetooth \|\| :' "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" || fail 'debloat no longer unblocks Bluetooth'
# #326: Wi-Fi follows the stored choice; Bluetooth is always unblocked.
radio_tmp=$(mktemp -d)
mkdir -p "$radio_tmp/bin"
printf '#!/bin/sh\necho "$*" >> "$RFKILL_LOG"\n' > "$radio_tmp/bin/rfkill"; chmod +x "$radio_tmp/bin/rfkill"
sed -n '/# radios-begin/,/# radios-end/p' "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" > "$radio_tmp/radios.sh"
grep -q 'rfkill unblock bluetooth' "$radio_tmp/radios.sh" || fail 'radio block markers missing in enginex-debloat'
radio_case() { # <name> <settings content or "-" for no file> <expected log, one command per line>
    : > "$radio_tmp/log"; rm -f "$radio_tmp/settings"
    [ "$2" = - ] || printf '%b' "$2" > "$radio_tmp/settings"
    PATH="$radio_tmp/bin:$PATH" RFKILL_LOG="$radio_tmp/log" ENGINEX_CONNMAN_SETTINGS="$radio_tmp/settings" sh -eu "$radio_tmp/radios.sh"
    [ "$(cat "$radio_tmp/log")" = "$(printf '%b' "$3")" ] || fail "#326 radios, case $1: got: $(tr '\n' ';' < "$radio_tmp/log")"
}
radio_case 'nothing stored' - 'unblock bluetooth\nunblock wifi'
radio_case 'stored on' '[WiFi]\nEnable=true\n' 'unblock bluetooth\nunblock wifi'
radio_case 'stored off' '[global]\nOfflineMode=false\n\n[WiFi]\nEnable=false\nTethering=false\n\n[Wired]\nEnable=true\n' 'unblock bluetooth'
radio_case 'off belongs to another section' '[Wired]\nEnable=false\n\n[WiFi]\nEnable=true\n' 'unblock bluetooth\nunblock wifi'
rm -rf "$radio_tmp"
if grep -rEil 'bluetooth' "$debloat_root/etc/systemd" | grep -q .; then fail 'debloat touches a Bluetooth unit'; fi
# #298: stock places the IRQs and their threads; debloat's runtime pass must not move them.
for knob in smp_affinity taskset chrt; do lacks "$knob" "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat"; done
for module in btbcm hci_uart; do
    if grep -qx "$module" "$ROOT/rootfs-overlay/etc/modules-load.d/enginex-filesystems.conf"; then fail "$module must not be force-loaded"; fi
done
has 'feature_disable=0x82004' "$ROOT/rootfs-overlay/usr/lib/modprobe.d/brcmfmac.conf"
ok 'stock connman online check, read-only HFS+, rootfs brcmfmac options'

# 5.3.0.5-beta1: the brcmfmac workaround is the BCM4339's (SDIO 02d0:4335 or 02d0:4339, the
# SC5000's chip). Only a chip the SDIO IDs show is another Broadcom/Cypress one loads as stock
# (the Gen-1 images also ship BCM43455 and BCM43456 firmware); with no readable ID it stays on.
brcm_conf=$ROOT/rootfs-overlay/usr/lib/modprobe.d/brcmfmac.conf
if grep -Eq '^[[:space:]]*options[[:space:]]+brcmfmac([[:space:]]|$)' "$brcm_conf"; then fail 'brcmfmac options reach every Wi-Fi chip'; fi
brcm_install=$(sed -n 's/^install brcmfmac //p' "$brcm_conf")
[[ -n $brcm_install ]] || fail 'brcmfmac has no install command'
printf '#!/bin/sh\necho "$*"\n' > "$TMP/brcm-modprobe"; chmod +x "$TMP/brcm-modprobe"
brcm_sdio=$TMP/brcm-sdio
brcm_run() { # the modprobe call the install command makes, with $brcm_sdio as /sys/bus/sdio/devices
    local cmd=${brcm_install//\/sys\/bus\/sdio\/devices/$brcm_sdio}
    cmd=${cmd//\/sbin\/modprobe/$TMP/brcm-modprobe}
    sh -c "${cmd//\$CMDLINE_OPTS/$brcm_opts}"
}
brcm_fixture() { # vendor device ... of the SDIO functions
    local i=0
    rm -rf "$brcm_sdio"; mkdir -p "$brcm_sdio"
    while (($#)); do
        i=$((i + 1)); mkdir -p "$brcm_sdio/mmc2:0001:$i"
        printf '%s\n' "$1" > "$brcm_sdio/mmc2:0001:$i/vendor"; printf '%s\n' "$2" > "$brcm_sdio/mmc2:0001:$i/device"; shift 2
    done
}
brcm_load() { brcm_fixture "$@"; brcm_run; }
brcm_fixed='--ignore-install brcmfmac feature_disable=0x82004' brcm_stock='--ignore-install brcmfmac' brcm_opts=
[[ $(brcm_load 0x02d0 0x4335 0x02d0 0x4335 0x02d0 0x4335) == "$brcm_fixed" ]] || fail 'BCM4339 (SDIO 4335) lost its brcmfmac workaround'
[[ $(brcm_load 0x02d0 0x4339) == "$brcm_fixed" ]] || fail 'BCM4339 (SDIO 4339) lost its brcmfmac workaround'
[[ $(brcm_load 0x02d0 0x4345 0x02d0 0x4345) == "$brcm_stock" ]] || fail 'BCM43455/43456 (SDIO 4345) must load brcmfmac as stock'
[[ $(brcm_load 0x02d0 0xa9bf) == "$brcm_stock" ]] || fail 'BCM43455 (SDIO a9bf) must load brcmfmac as stock'
[[ $(brcm_load 0x04b4 0x4335) == "$brcm_stock" ]] || fail 'a Cypress-vendor chip must load brcmfmac as stock'
# Fail-safe: without a readable Broadcom/Cypress ID the chip may be the BCM4339, so the workaround stays.
[[ $(brcm_load) == "$brcm_fixed" ]] || fail 'no SDIO function must keep the brcmfmac workaround'
rm -rf "$brcm_sdio"
[[ $(brcm_run) == "$brcm_fixed" ]] || fail 'no SDIO bus must keep the brcmfmac workaround'
[[ $(brcm_load 0x024c 0xb723) == "$brcm_fixed" ]] || fail 'a non-Broadcom SDIO function alone must keep the brcmfmac workaround'
brcm_fixture 0x02d0 0x4345; rm "$brcm_sdio/mmc2:0001:1/vendor"
[[ $(brcm_run) == "$brcm_fixed" ]] || fail 'a missing SDIO vendor ID must keep the brcmfmac workaround'
brcm_fixture 0x02d0 0x4345; : > "$brcm_sdio/mmc2:0001:1/device"
[[ $(brcm_run) == "$brcm_fixed" ]] || fail 'an empty SDIO device ID must keep the brcmfmac workaround'
brcm_fixture 0x02d0 0x4345; rm "$brcm_sdio/mmc2:0001:1/device"; mkdir "$brcm_sdio/mmc2:0001:1/device"
[[ $(brcm_run) == "$brcm_fixed" ]] || fail 'an unreadable SDIO device ID must keep the brcmfmac workaround'
brcm_fixture 0x02d0 0x4345; mkdir "$brcm_sdio/mmc2:0001:2"
[[ $(brcm_run) == "$brcm_stock" ]] || fail 'an identified BCM4345 must load as stock beside an unreadable function'
brcm_opts='debug=1'
[[ $(brcm_load 0x02d0 0x4335) == "$brcm_fixed debug=1" ]] || fail 'brcmfmac options from the command line lost on BCM4339'
[[ $(brcm_load 0x02d0 0x4345) == "$brcm_stock debug=1" ]] || fail 'brcmfmac options from the command line lost on other chips'
[[ $(brcm_load) == "$brcm_fixed debug=1" ]] || fail 'brcmfmac options from the command line lost without a chip ID'
ok 'brcmfmac workaround on BCM4339 and whenever no chip is identified, stock only on an identified other chip'

GUARD=$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard
export ENGINEX_TIMESYNCD_DROPIN=$TMP/guard-timesyncd.conf

# ---- S3: keep the exact boot records and SQLite reserve checks with fewer forks ----
(
    a=$TMP/s3-attempt
    mkdir -p "$a/bin" "$a/ui"
    export S3_FORKS=$a/forks
    printf '123.45 67.89\n' > "$a/uptime"
    printf 'stale\n' > "$a/ui/boot-token"
    for tool in cat cut mkdir mv rm; do
        printf '#!/bin/sh\nprintf "%%s\\n" "%s" >> "$S3_FORKS"\nexec "%s" "$@"\n' \
            "$tool" "$(command -v "$tool")" > "$a/bin/$tool"
        chmod +x "$a/bin/$tool"
    done
    sed -n '/^record() {/,/^}/p; /^clear_marker() {/,/^}/p; /^uptime_seconds() {.*}$/p; /^uptime_seconds() {$/,/^}/p; /^begin_attempt() {/,/^}/p' "$GUARD" > "$a/helpers"
    run_attempt() {
        PATH="$a/bin:$PATH" UI="$1" run_ui="$a/run" ENGINEX_BOOT_UPTIME="$a/uptime" \
            ENGINEX_QUIT_REASON_FILE="$a/absent-quit" sh -ec '. "$1"; begin_attempt' sh "$a/helpers"
    }
    for mode in warm cold; do
        : > "$S3_FORKS"
        ui=$a/ui
        [[ $mode == warm ]] || ui=$a/new-ui
        run_attempt "$ui" || fail 'begin_attempt failed'
        [[ $(<"$ui/boot-started") == 123 && $(<"$ui/boot-stage") == engine-start ]] || fail 'boot state changed'
        grep -Eq '^[0-9a-f-]{36}-[0-9]+-123$' "$ui/boot-token" || fail 'boot attempt token changed'
        want=0
        [[ $mode == warm ]] || want=1
        actual=$(grep -cx mkdir "$S3_FORKS" || :)
        [[ $actual == "$want" && $(grep -cx mv "$S3_FORKS" || :) == 3 ]] || fail "$mode begin_attempt: expected $want mkdir and 3 mv, saw $(tr '\n' ' ' < "$S3_FORKS")"
        if grep -Eq '^(cat|cut|rm)$' "$S3_FORKS"; then fail "$mode begin_attempt forked cat, cut or rm for an absent file"; fi
    done
) || fail 'S3 begin_attempt regression'
ok 'S3 begin_attempt writes the same three atomic records with no warm mkdir, cat, cut, or absent-file rm'
(
    a=$TMP/s3-reserve
    db=$a/Database2
    mkdir -p "$a/bin" "$db"
    export S3_FORKS=$a/forks
    printf 'v1\n' > "$db/.enginex-mp3-grid-stamp"
    python3 - "$db" <<'PY'
import pathlib, sys
root = pathlib.Path(sys.argv[1])
for name in ('m.db', *(f'other{i}.db' for i in range(8))):
    header = bytearray(4096)
    header[:21] = b'SQLite format 3\x00\x10\x00\x01\x01\x00'
    if name == 'other6.db':
        header[16:20] = b'\x80\xff\x0a\x01'
    (root / name).write_bytes(header)
PY
    for tool in dd od; do
        printf '#!/bin/sh\nprintf "%%s\\n" "%s" >> "$S3_FORKS"\nexec "%s" "$@"\n' \
            "$tool" "$(command -v "$tool")" > "$a/bin/$tool"
        chmod +x "$a/bin/$tool"
    done
    # Some build hosts have no hexdump. Model its two formats, and count every call.
    cat > "$a/bin/hexdump" <<'PY'
#!/usr/bin/env python3
import os, pathlib, sys
with open(os.environ['S3_FORKS'], 'a') as log:
    log.write('hexdump\n')
if sys.argv[1:5] == ['-s', '20', '-n', '1']:
    sys.stdout.write(pathlib.Path(sys.argv[-1]).read_bytes()[20:21].hex())
elif sys.argv[1:] == ['-ve', '21/1 "%02x" "\\n"']:
    data = sys.stdin.buffer.read()
    for i in range(0, len(data), 21):
        print(data[i:i+21].hex())
else:
    sys.exit(2)
PY
    chmod +x "$a/bin/hexdump"
    sed -n '/^db_reserve_zero() {/,/^}/p; /^db_all_reserve_zero() {/,/^}/p; /^mp3_guard_fp() {/,/^}/p' "$GUARD" > "$a/helpers"
    fp() { PATH="$a/bin:$PATH" LC_ALL=C.UTF-8 "$1" -ec '. "$1"; mp3_guard_fp "$2" fixture-mdb' sh "$a/helpers" "$db"; }
    stats=$(stat -c '%i:%s:%Y:%n' "$db"/*.db | LC_ALL=C sort | sha256sum)
    stamp=$(stat -c '%i:%s:%Y' "$db/.enginex-mp3-grid-stamp")
    expected="$db|fixture-mdb|$stamp|${stats%% *}"
    for shell in dash bash; do
        cp "$db/other7.db" "$a/other7-original"
        : > "$S3_FORKS"
        actual=$(fp "$shell") || fail "$shell: all nine reserve bytes are zero"
        [[ $actual == "$expected" ]] || fail "$shell: MP3 fingerprint changed"
        want=0
        [[ $shell != dash ]] || want=1
        n=$(grep -cx hexdump "$S3_FORKS" || :)
        [[ $n == "$want" ]] || fail "$shell: expected $want hexdump calls, saw $n"
        if grep -Eq '^(dd|od)$' "$S3_FORKS"; then fail "$shell: per-file reserve check was not batched"; fi
        for value in 16 10 255 short; do
            python3 - "$db/other7.db" "$a/other7-original" "$value" <<'PY'
import pathlib, sys
out, original = map(pathlib.Path, sys.argv[1:3])
b = bytearray(original.read_bytes())
if sys.argv[3] == 'short':
    b = b[:20]
else:
    b[20] = int(sys.argv[3])
out.write_bytes(b)
PY
            if fp "$shell" >/dev/null; then fail "$shell: accepted a bad header ($value)"; fi
        done
        cp "$a/other7-original" "$db/other7.db"
        # Restoring the fixture can change stat's mtime; compare the new, exact fingerprint next time.
        stats=$(stat -c '%i:%s:%Y:%n' "$db"/*.db | LC_ALL=C sort | sha256sum)
        expected="$db|fixture-mdb|$stamp|${stats%% *}"
    done
) || fail 'S3 reserve-byte regression'
ok 'S3 checks nine reserve bytes with one hexdump on dash or only builtins on bash, rejecting non-zero and short headers'

export ENGINEX_UI_DIR=$TMP/ui-guard ENGINEX_STREAMING_ACCOUNTS=$TMP/StreamingAccounts.json
export ENGINEX_ENGINE_DATA_DIR=$TMP/engine-data ENGINEX_GUARD_PRE_MARK=$TMP/guard-pre-mark
# #56: every start leaves Engine a TIDAL account entry (valid JSON, other accounts
# kept) unless TIDAL itself is the selected service.
tidal_entry() { python3 -c 'import json,sys; a=json.load(open(sys.argv[1])); d=json.loads(a["TIDAL"]); assert d["providerType"] == "TIDAL" and d.get("accessToken") == "enginex" and d.get("refreshToken") == "enginex"; print(len(a))' "$ENGINEX_STREAMING_ACCOUNTS"; }
sh "$GUARD" pre; [[ $(tidal_entry) == 1 ]] || fail 'guard must create the TIDAL account entry with non-SSO tokens (#159)'
printf '{\n    "SoundCloud": "{\\"provider\\":\\"SoundCloud\\"}"\n}\n' > "$ENGINEX_STREAMING_ACCOUNTS"
sh "$GUARD" pre; [[ $(tidal_entry) == 2 ]] || fail 'guard must add TIDAL beside other accounts'
printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\"}"\n}\n' > "$ENGINEX_STREAMING_ACCOUNTS"
sh "$GUARD" pre; [[ $(tidal_entry) == 1 ]] || fail 'guard must upgrade legacy tokenless TIDAL entry (#159)'
cp "$ENGINEX_STREAMING_ACCOUNTS" "$TMP/accounts.before"; sh "$GUARD" pre
cmp -s "$TMP/accounts.before" "$ENGINEX_STREAMING_ACCOUNTS" || fail 'guard must leave an existing TIDAL entry alone'
# Account keys are JSON members, not lines. A compact legacy TIDAL login can
# share a line with other saved providers, including another accessToken.
python3 - "$GUARD" "$ENGINEX_STREAMING_ACCOUNTS" <<'PY'
import json, pathlib, subprocess, sys
guard, accounts = sys.argv[1], pathlib.Path(sys.argv[2])
legacy = json.dumps({'provider': 'TIDAL', 'providerType': 'TIDAL'})
saved = json.dumps({'provider': 'TIDAL', 'accessToken': 'preserve', 'refreshToken': 'preserve'})
other = json.dumps({'displayName': 'A, "B" } {', 'provider': 'Other'})
for values in (
        {'TIDAL': legacy, 'Other': other},
        {'Other': saved, 'TIDAL': legacy},
        {'Other': other, 'TIDAL': saved},
        {'Other': other, 'TIDAL': json.dumps({'refreshToken': 'keep'})},
        {'Other': {'TIDAL': 'keep'}, 'TIDAL': legacy}):
    for separator in (':', ':\n '):
        original = json.dumps(values, separators=(',', separator))
        accounts.write_text(original)
        accounts.chmod(0o600)
        for _ in range(2):
            subprocess.run(['sh', guard, 'pre'], check=True)
            updated = json.loads(accounts.read_text())
            assert accounts.stat().st_mode & 0o777 == 0o600
            assert not list(accounts.parent.glob(accounts.name + ".tmp*"))
            assert updated.keys() == values.keys() and updated['Other'] == values['Other']
            if values['TIDAL'] != legacy:
                assert accounts.read_text() == original
            else:
                entry = json.loads(updated['TIDAL'])
                assert entry['accessToken'] == entry['refreshToken'] == 'enginex'
PY
ok 'a TIDAL upgrade preserves adjacent logins, split values and existing tokens'
# #451: a PRIME 4 G2 boots the stock Engine first. With network up it sent the stand-in tokens to TIDAL's
# servers, was refused ("401 ... Triggering logout") and signed the account out: the tokens are emptied.
# pre must give them back (and say so); a real token stays.
rm -f "$ENGINEX_UI_DIR/.tidal-parked"; printf 'scope=beatport\n' > "$ENGINEX_UI_DIR/settings.conf"
for emptied in '\"accessToken\":\"\",\"refreshToken\":\"\"' '\"accessToken\":null,\"refreshToken\":null' '\"refreshToken\":\"\",\"accessToken\":\"\",\"expiresIn\":0'; do
    printf '{\n    "Other": "{\\"accessToken\\":\\"keep-other\\"}",\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\",%s}"\n}\n' "$emptied" > "$ENGINEX_STREAMING_ACCOUNTS"
    out=$(sh "$GUARD" pre 2>&1)
    [[ $(tidal_entry) == 2 ]] || fail "#451: a TIDAL stand-in Engine signed out ($emptied) must get its tokens back"
    grep -q 'keep-other' "$ENGINEX_STREAMING_ACCOUNTS" || fail '#451: restoring the stand-in lost another login'
    [[ $out == *'engine-ui-guard: TIDAL stand-in for the EngineX services had no tokens (Engine signed it out); restored'* ]] || fail "#451: the restore is not logged: $out"
done
printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"accessToken\\":\\"\\",\\"refreshToken\\":\\"real-refresh\\"}"\n}\n' > "$ENGINEX_STREAMING_ACCOUNTS"
cp "$ENGINEX_STREAMING_ACCOUNTS" "$TMP/accounts.before"; out=$(sh "$GUARD" pre 2>&1)
cmp -s "$TMP/accounts.before" "$ENGINEX_STREAMING_ACCOUNTS" || fail '#451: a TIDAL login with a real refresh token must be kept'
[[ $out != *'TIDAL stand-in'* ]] || fail '#451: a kept login must not be reported as restored'
ok '#451: a TIDAL stand-in the stock Engine signed out (emptied tokens) is restored at the next start and logged'
# #451: at a power-off or reboot the stand-in loses its tokens, so the next boot's stock Engine has nothing to send;
# the next pre gives them back without calling it a sign-out. A restart keeps them, a real TIDAL login is never parked.
rm -f "$ENGINEX_STREAMING_ACCOUNTS"; sh "$GUARD" pre 2>/dev/null; [[ $(tidal_entry) == 1 && -e $ENGINEX_GUARD_PRE_MARK ]] || fail '#451: pre must seed the stand-in and leave its boot mark'
for reason in Poweroff Reboot; do
    echo "$reason" > "$TMP/quit-451"
    ENGINEX_QUIT_REASON_FILE=$TMP/quit-451 SERVICE_RESULT=success sh "$GUARD" stop
    python3 -c 'import json,sys; d=json.loads(json.load(open(sys.argv[1]))["TIDAL"]); assert d == {"provider": "TIDAL", "providerType": "TIDAL"}, d' "$ENGINEX_STREAMING_ACCOUNTS" || fail "#451: $reason must park the stand-in without tokens"
    [[ -e $ENGINEX_UI_DIR/.tidal-parked ]] || fail "#451: $reason must mark the parked stand-in"
    out=$(sh "$GUARD" pre 2>&1)
    [[ $(tidal_entry) == 1 ]] || fail "#451: the next start must give the parked stand-in its tokens back ($reason)"
    [[ ! -e $ENGINEX_UI_DIR/.tidal-parked && $out != *'TIDAL stand-in'* ]] || fail "#451: a parked stand-in reported as signed out: $out"
done
rm -f "$TMP/quit-451"; cp "$ENGINEX_STREAMING_ACCOUNTS" "$TMP/accounts.before"
ENGINEX_QUIT_REASON_FILE=$TMP/quit-451 SERVICE_RESULT=success sh "$GUARD" stop
cmp -s "$TMP/accounts.before" "$ENGINEX_STREAMING_ACCOUNTS" || fail '#451: an Engine restart must keep the stand-in tokens'
printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"accessToken\\":\\"real-access\\",\\"refreshToken\\":\\"real-refresh\\"}"\n}\n' > "$ENGINEX_STREAMING_ACCOUNTS"
cp "$ENGINEX_STREAMING_ACCOUNTS" "$TMP/accounts.before"; echo Poweroff > "$TMP/quit-451"
ENGINEX_QUIT_REASON_FILE=$TMP/quit-451 SERVICE_RESULT=success sh "$GUARD" stop
cmp -s "$TMP/accounts.before" "$ENGINEX_STREAMING_ACCOUNTS" && [[ ! -e $ENGINEX_UI_DIR/.tidal-parked ]] || fail '#451: a real TIDAL login must not be parked'
rm -f "$TMP/quit-451" "$ENGINEX_UI_DIR/settings.conf"
ok '#451: shutdown parks the TIDAL stand-in without tokens, the next start restores it quietly, real logins untouched'
rm "$ENGINEX_STREAMING_ACCOUNTS"; mkdir -p "$ENGINEX_UI_DIR"; echo scope=tidal > "$ENGINEX_UI_DIR/settings.conf"
sh "$GUARD" pre; [[ ! -e $ENGINEX_STREAMING_ACCOUNTS ]] || fail 'guard must not touch accounts while TIDAL is selected'
# #224: disabled TIDAL cannot retain stale upstream routing across boot.
printf 'scope=tidal\nsources=spotify,netease\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$GUARD" pre
! grep -qx 'scope=tidal' "$ENGINEX_UI_DIR/settings.conf" || fail 'disabled TIDAL retained stale scope'
grep -qx 'scope=' "$ENGINEX_UI_DIR/settings.conf" || fail 'disabled TIDAL must clear scope without falling back'
[[ $(tidal_entry) == 1 ]] || fail 'disabled TIDAL must seed the gateway account'
# Guard must never rewrite settings.conf on restart when scope is already valid (even with TIDAL off),
# and must clear any disabled switchable service while preserving dynamic rekordbox.
for valid_scope in deezer rekordbox ""; do
    printf 'scope=%s\nsources=deezer\n' "$valid_scope" > "$ENGINEX_UI_DIR/settings.conf"
    touch -d '2020-01-01 00:00:00Z' "$ENGINEX_UI_DIR/settings.conf"
    before_mtime=$(stat -c %Y "$ENGINEX_UI_DIR/settings.conf")
    sh "$GUARD" pre
    after_mtime=$(stat -c %Y "$ENGINEX_UI_DIR/settings.conf")
    [[ "$before_mtime" == "$after_mtime" ]] || fail "guard rewrote settings.conf on restart for valid scope=$valid_scope"
    grep -qx "scope=$valid_scope" "$ENGINEX_UI_DIR/settings.conf" || fail "guard lost valid scope=$valid_scope"
done
printf 'scope=netease\nsources=deezer\n' > "$ENGINEX_UI_DIR/settings.conf"
sh "$GUARD" pre
! grep -qx 'scope=netease' "$ENGINEX_UI_DIR/settings.conf" || fail 'disabled netease retained stale scope'
grep -qx 'scope=' "$ENGINEX_UI_DIR/settings.conf" || fail 'disabled netease must clear scope to empty'
# internal-heal: the console can switch off the internal library check at Engine start.
printf '#!/bin/sh\necho "$*" >> "%s"\n' "$TMP/heal.log" > "$TMP/guardian-stub"; chmod +x "$TMP/guardian-stub"
heal_pre() { rm -f "$TMP/heal.log"; ENGINEX_ENGINE_GUARDIAN=$TMP/guardian-stub ENGINEX_CUSTOM=$TMP/heal-custom sh "$GUARD" pre; }
mkdir -p "$TMP/heal-custom"
heal_pre; grep -q -- '--normalize-reserve' "$TMP/heal.log" 2>/dev/null || fail 'guard must check the internal library at Engine start'
printf '# internal-heal  # left on\nstems\n' > "$TMP/heal-custom/hook-disable.conf"
heal_pre; grep -q -- '--normalize-reserve' "$TMP/heal.log" 2>/dev/null || fail 'a commented internal-heal must keep the library check'
printf 'stems,internal-heal  # off\n' > "$TMP/heal-custom/hook-disable.conf"
heal_pre; [[ ! -e $TMP/heal.log ]] || fail 'internal-heal off in hook-disable.conf must skip the library check'
has 'Wants=stream-sync.service' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/60-ui-hook.conf"
has 'After=stream-sync.service' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/60-ui-hook.conf"
rm -rf "$ENGINEX_UI_DIR"
for _ in 1 2 3; do SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre; done
[[ ! -e $ENGINEX_UI_DIR/safe-mode && $(cat "$ENGINEX_UI_DIR/boot-count") == 1 ]] || fail 'clean restarts must not reach safe-mode'
for result in signal core-dump exit-code; do SERVICE_RESULT=$result sh "$GUARD" stop; sh "$GUARD" pre; done
[[ -e $ENGINEX_UI_DIR/safe-mode ]] || fail 'three crashed starts must enter safe-mode'
# #140: a corrupt Qt QML cache must not survive a crash, safe-mode or a hung/hard-powered-off start (boot-token left).
SERVICE_RESULT=signal sh "$GUARD" stop; mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"; sh "$GUARD" pre
[[ ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml && ! -e $ENGINEX_UI_DIR/qml-cache ]] || fail 'a crashed start must clear both QML disk caches'
rm -f "$ENGINEX_UI_DIR"/*; mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"; sh "$GUARD" pre
[[ -d $ENGINEX_UI_DIR/qml-cache && ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml ]] || fail 'a clean start must keep EngineX bytecode and drop the legacy shared cache before stock handback'
sh "$GUARD" post; mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"; sh "$GUARD" pre
[[ ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml && ! -e $ENGINEX_UI_DIR/qml-cache && $(cat "$ENGINEX_UI_DIR/boot-count") == 2 ]] || fail 'a leftover boot-token must count as a crash and clear both QML caches'
# #140: power cut after a healthy start (no stop hook, no boot-token) still drops the cache but is no crash.
rm -f "$ENGINEX_UI_DIR"/*; sh "$GUARD" pre; mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"; sh "$GUARD" pre
[[ ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml && ! -e $ENGINEX_UI_DIR/qml-cache && $(cat "$ENGINEX_UI_DIR/boot-count") == 1 ]] || fail 'a start without a stop hook must clear both QML caches without counting a crash'
# BH-F52-4: a second-generation boot starts the stock Engine, and boot-activate restarts it into the
# hooked one. That clean stop of an instance that never ran `pre` this boot must leave the previous
# boot's evidence (an unacknowledged start, a running-sentinel left by a power cut) for `pre`.
rm -rf "$ENGINEX_UI_DIR"; mkdir -p "$ENGINEX_UI_DIR/qml-cache" "$ENGINEX_ENGINE_DATA_DIR/.cache/qml"
echo tok > "$ENGINEX_UI_DIR/boot-token"; : > "$ENGINEX_UI_DIR/running-sentinel"
echo 2 > "$ENGINEX_UI_DIR/boot-failures"; date +%s > "$ENGINEX_UI_DIR/boot-window"
rm -f "$ENGINEX_GUARD_PRE_MARK"   # a new boot
SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre
[[ -e $ENGINEX_UI_DIR/safe-mode && ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml && ! -e $ENGINEX_UI_DIR/qml-cache ]] ||
    fail 'the stock Engine stop before the hooked start must not erase the last boot crash evidence (BH-F52-4)'
rm -f "$ENGINEX_UI_DIR"/*; SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre   # this boot's own clean restart
[[ ! -e $ENGINEX_UI_DIR/safe-mode && $(cat "$ENGINEX_UI_DIR/boot-count") == 1 ]] || fail 'a clean restart after pre must still reset the state'
ok 'a second-generation boot keeps the last boot crash and power-cut evidence across the stock Engine handover (BH-F52-4)'
# /data refuses the guard's data writes (a full disk still lets an empty file be made, so a crash is still marked).
# The failure counter and the safe-mode marker are kept in the run-time directory for this boot, with the same meaning.
# The refusal is simulated by an mv that fails for files in the guard's directory (the guard writes through a temporary).
guard_full=$TMP/guard-full guard_run=$TMP/guard-run
mkdir -p "$guard_full/bin"
real_mv=$(command -v mv)
cat > "$guard_full/bin/mv" <<SH
#!/bin/sh
case "\$*" in *"$ENGINEX_UI_DIR"/*) echo 'mv: no space left on device' >&2; exit 1 ;; esac
exec $real_mv "\$@"
SH
chmod +x "$guard_full/bin/mv"
gfull() { PATH=$guard_full/bin:$PATH ENGINEX_GUARD_RUN_DIR=$guard_run sh "$GUARD" "$@"; }
rm -rf "$ENGINEX_UI_DIR" "$guard_run"
for result in signal core-dump exit-code; do SERVICE_RESULT=$result gfull stop; gfull pre; done
[[ ! -e $ENGINEX_UI_DIR/safe-mode && ! -e $ENGINEX_UI_DIR/boot-failures ]] || fail 'the test must not reach the persistent place'
[[ -e $guard_run/safe-mode && $(cat "$guard_run/boot-failures") == 3 ]] || fail 'with /data full the failure counter and the safe-mode marker must be kept in the run-time directory'
ENGINEX_DEBLOAT=/bin/false gfull runtime || fail 'the next start of this boot must see the run-time safe-mode marker (no runtime step)'
SERVICE_RESULT=success gfull stop
[[ ! -e $guard_run/boot-failures && ! -e $guard_run/boot-window ]] || fail 'a clean stop must clear the run-time counter too'
rm -rf "$ENGINEX_UI_DIR" "$guard_run"
for result in signal core-dump exit-code; do SERVICE_RESULT=$result sh "$GUARD" stop; sh "$GUARD" pre; done
[[ -e $ENGINEX_UI_DIR/safe-mode && ! -e $guard_run/safe-mode ]] || fail 'with room the safe-mode marker stays where it always was'
ok 'the guard keeps its failure counter and safe-mode marker in the run-time directory when /data takes no more data'
# The DJ's sign-ins in StreamingAccounts.json are replaced only by a whole copy. A write that cannot be finished is simulated by
# a file size limit (EFBIG stands in for ENOSPC): 0 leaves an empty copy, 3 KiB a copy cut after 3072 bytes. Both branches of the
# guard: no TIDAL entry (add) and a TIDAL entry without a token (retoken). BusyBox awk says 0 for output it could not write; an
# awk that does the same stands in for it. The DJ's own entry is the last one, so a cut copy has lost it.
acct_seed() { # <add|retoken>
    {
        printf '{\n'
        [[ $1 != retoken ]] || printf '    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\"}",\n'
        for i in $(seq 1 18); do printf '    "Filler%s": "{\\"note\\":\\"%0250d\\"}",\n' "$i" 0; done
        printf '    "Deezer": "{\\"accessToken\\":\\"dj-own-token\\"}"\n}\n'
    } > "$ENGINEX_STREAMING_ACCOUNTS"
}
mkdir -p "$TMP/awk-says-0"
real_awk=$(command -v awk)
printf '#!/bin/sh\n%s "$@"\nexit 0\n' "$real_awk" > "$TMP/awk-says-0/awk"; chmod +x "$TMP/awk-says-0/awk"
for kind in add retoken; do
    for limit in 0 3; do
        rm -rf "$ENGINEX_UI_DIR"; acct_seed "$kind"; cp "$ENGINEX_STREAMING_ACCOUNTS" "$TMP/accounts.seed"
        ( trap '' XFSZ; ulimit -f "$limit"; PATH=$TMP/awk-says-0:$PATH exec sh "$GUARD" pre ) > /dev/null 2>&1 || :
        cmp -s "$TMP/accounts.seed" "$ENGINEX_STREAMING_ACCOUNTS" ||
            fail "the guard must keep StreamingAccounts.json as it is when its copy is not whole (branch $kind, size limit $limit KiB)"
        [[ ! -e $ENGINEX_STREAMING_ACCOUNTS.tmp ]] || fail "the guard left its temporary copy (branch $kind, size limit $limit KiB)"
    done
done
ok 'the guard replaces the DJ sign-ins only with a whole copy: an empty or a cut copy leaves them as they are, in both branches'
rm -rf "$ENGINEX_UI_DIR" "$guard_run"; SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre   # the state the next tests expect
# BH-GF3-6: the UAC2 gadget offers the computer the sample rate chosen in the Web Console (it was
# always 48000), also when the gadget already exists; an unsupported rate is refused.
USB_AUDIO=$ROOT/rootfs-overlay/usr/sbin/enginex-usb-audio
mkdir -p "$TMP/configfs/usb_gadget" "$TMP/udc/fe800000.usb"
usb_audio() { ENGINEX_CONFIGFS=$TMP/configfs ENGINEX_UDC_CLASS=$TMP/udc sh "$USB_AUDIO" "$@" >/dev/null; }
srate=$TMP/configfs/usb_gadget/enginex_uac2/functions/uac2.usb0/c_srate
usb_audio enable-uac2 96000; [[ $(cat "$srate") == 96000 && $(cat "$TMP/configfs/usb_gadget/enginex_uac2/UDC") == fe800000.usb ]] ||
    fail 'enable-uac2 must set the chosen sample rate and bind the gadget'
usb_audio enable-uac2 44100; [[ $(cat "$srate") == 44100 ]] || fail 'enable-uac2 must change the rate of an existing gadget'
usb_audio enable-uac2; [[ $(cat "$srate") == 48000 ]] || fail 'enable-uac2 without a rate keeps the 48000 default'
! usb_audio enable-uac2 12345 2>/dev/null || fail 'enable-uac2 must refuse an unsupported rate'
ok 'the USB-B audio gadget offers the sample rate chosen in the Web Console (BH-GF3-6)'
SERVICE_RESULT=success sh "$GUARD" stop; mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"; sh "$GUARD" pre
[[ -d $ENGINEX_UI_DIR/qml-cache && ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml ]] || fail 'a clean stop must keep EngineX bytecode and leave no legacy shared cache'
# #140: the healthy timer leaves the token when Engine is gone, so the next pre counts a crash.
ENGINEX_UI_HEALTHY_AFTER=1 ENGINEX_UI_ALIVE_CMD=false sh "$GUARD" post; sleep 1.5
[[ -e $ENGINEX_UI_DIR/boot-token ]] || fail 'a dead Engine must not clear boot-token'
# #140: a hung engine-guardian must not block Engine start.
if command -v timeout >/dev/null; then
    printf '#!/bin/sh\nsleep 60\n' > "$TMP/slow-guardian"; chmod +x "$TMP/slow-guardian"
    start=$SECONDS; ENGINEX_ENGINE_GUARDIAN=$TMP/slow-guardian sh "$GUARD" pre
    (( SECONDS - start < 20 )) || fail 'guard pre must time out a hung engine-guardian'
fi
# #246: engine-ui-guard pre must pass --normalize-reserve and --fix-mp3-grids to engine-guardian.
printf '#!/bin/sh\nprintf "%%s\\n" "$*" > "%s/guardian-pre.args"\n' "$TMP" > "$TMP/record-guardian"; chmod +x "$TMP/record-guardian"
ENGINEX_ENGINE_GUARDIAN=$TMP/record-guardian sh "$GUARD" pre
grep -Fq -- "--normalize-reserve --fix-mp3-grids" "$TMP/guardian-pre.args" || fail 'guard pre must pass --normalize-reserve --fix-mp3-grids to engine-guardian'
# #7: a crashed start's timer must not reset the streak of the starts after it.
rm -f "$ENGINEX_UI_DIR"/*
export ENGINEX_UI_HEALTHY_AFTER=1 ENGINEX_UI_ALIVE_CMD=true
sh "$GUARD" pre; sh "$GUARD" post
SERVICE_RESULT=signal sh "$GUARD" stop; sh "$GUARD" pre
sleep 1.5
[[ $(cat "$ENGINEX_UI_DIR/boot-count") == 2 ]] || fail 'stale timer reset the crash streak'
sh "$GUARD" post; sleep 1.5
[[ -e $ENGINEX_UI_DIR/boot-count ]] || fail 'uptime alone must not clear a boot without UI readiness'
token=$(cat "$ENGINEX_UI_DIR/boot-token")
sh "$GUARD" ready "$token"
watch_until '[[ ! -e $ENGINEX_UI_DIR/boot-count ]]' ENGINEX_BOOT_POLL_INTERVAL=.1
[[ ! -e $ENGINEX_UI_DIR/boot-count ]] || fail 'only the current UI-ready attempt may clear boot-count'
# #140 (b82197b): a power cut after a UI-ready start leaves running-sentinel; the second boot
# purges the possibly truncated QML cache and is no crash.
[[ -e $ENGINEX_UI_DIR/running-sentinel ]] || fail 'healthy start before power cut must keep running-sentinel'
mkdir -p "$ENGINEX_ENGINE_DATA_DIR/.cache/qml" "$ENGINEX_UI_DIR/qml-cache"
printf truncated > "$ENGINEX_ENGINE_DATA_DIR/.cache/qml/powercut.qmlc"
printf corrupt > "$ENGINEX_UI_DIR/qml-cache/powercut.qmlc"
sh "$GUARD" pre
[[ ! -e $ENGINEX_ENGINE_DATA_DIR/.cache/qml && ! -e $ENGINEX_UI_DIR/qml-cache && ! -e $ENGINEX_UI_DIR/safe-mode && $(cat "$ENGINEX_UI_DIR/boot-count") == 1 && -e $ENGINEX_UI_DIR/running-sentinel ]] ||
    fail 'second boot after healthy power cut must purge .cache/qml without entering safe-mode'
has '--phase boot2' "$ROOT/tools/az01-packer/release-gate.sh"
has 'boot2: main UI acknowledged the current boot attempt' "$ROOT/tools/az01-packer/release-gate.sh"
unset ENGINEX_UI_HEALTHY_AFTER ENGINEX_UI_ALIVE_CMD

# Boot speed opt: warm-sealed qml-cache survives a healthy power cut (while purging newer/truncated/temp files)
# and verified/stamped internal Database2 checks skip redundant Go invocations cleanly.
(
    warm_root=$TMP/warm-qml
    mkdir -p "$warm_root/ui" "$warm_root/engine" "$warm_root/run" "$warm_root/state" "$warm_root/assign" "$warm_root/patched"
    export ENGINEX_UI_DIR=$warm_root/ui ENGINEX_PRIMARY_UI_DIR=$warm_root/ui ENGINEX_LEGACY_UI_DIR=$warm_root/ui \
        ENGINEX_ENGINE_DATA_DIR=$warm_root/engine ENGINEX_GUARD_PRE_MARK=$warm_root/pre-mark \
        ENGINEX_GUARD_RUN_DIR=$warm_root/run ENGINEX_STATE_DIR=$warm_root/state \
        ENGINEX_PLANCK_STATE=$warm_root/state/PlanckClientState.json ENGINEX_STREAMING_ACCOUNTS=$warm_root/accounts.json \
        ENGINEX_ASSIGNMENT_DIR=$warm_root/assign ENGINEX_ASSIGNMENT_PATCHED=$warm_root/patched \
        ENGINEX_RB_BRIDGE=/bin/true ENGINEX_ENGINE_GUARDIAN=/bin/true ENGINEX_BOOT_POLL_INTERVAL=.1
    printf 'pack-a\n' > "$warm_root/ui/.pack-id"
    sh "$GUARD" pre
    sh "$GUARD" post
    mkdir -p "$warm_root/ui/qml-cache"
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/good.qmlc"
    tok=$(cat "$warm_root/ui/boot-token")
    sh "$GUARD" ready "$tok"
    watch_until '[[ -s $warm_root/ui/qml-cache/.warm ]]'
    [[ -f $warm_root/ui/qml-cache/.warm && $(cat "$warm_root/ui/qml-cache/.warm") == pack-a ]] ||
        fail 'watch did not seal warm qml-cache on ui-ready'
    # Healthy power cut: stop hook never ran, running-sentinel remains, no boot-token.
    rm -f "$warm_root/ui/boot-token" "$warm_root/ui/boot-ready"
    printf 'short' > "$warm_root/ui/qml-cache/trunc.qmlc"
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/post.qmlc"
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/scratch.qmlc.tmp"
    touch -d '2026-01-01 00:00:00Z' "$warm_root/ui/qml-cache/good.qmlc"
    touch -d '2026-01-02 00:00:00Z' "$warm_root/ui/qml-cache/.warm"
    touch -d '2026-01-03 00:00:00Z' "$warm_root/ui/qml-cache/post.qmlc"
    sh "$GUARD" pre
    [[ -f $warm_root/ui/qml-cache/good.qmlc && -f $warm_root/ui/qml-cache/.warm ]] ||
        fail 'healthy power cut wiped sealed warm qml-cache'
    [[ ! -e $warm_root/ui/qml-cache/trunc.qmlc && ! -e $warm_root/ui/qml-cache/post.qmlc && ! -e $warm_root/ui/qml-cache/scratch.qmlc.tmp ]] ||
        fail 'healthy power cut kept truncated, post-seal or temp qml-cache files'
    # Clean stop after ui-ready refreshes .warm so post-boot/lazy .qmlc files survive future power cuts.
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/lazy.qmlc"
    touch -d '2026-01-03 00:00:00Z' "$warm_root/ui/qml-cache/lazy.qmlc"
    printf 'ui-ready\n' > "$warm_root/ui/boot-stage"
    touch "$warm_root/pre-mark"
    SERVICE_RESULT=success sh "$GUARD" stop
    # Simulate subsequent healthy power cut: lazy.qmlc must now survive while a newer unsealed file is purged.
    printf '' > "$warm_root/ui/running-sentinel"
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/unsealed.qmlc"
    touch -d '2099-01-01 00:00:00Z' "$warm_root/ui/qml-cache/unsealed.qmlc"
    sh "$GUARD" pre
    [[ -f $warm_root/ui/qml-cache/lazy.qmlc && ! -e $warm_root/ui/qml-cache/unsealed.qmlc ]] ||
        fail 'clean-stop warm refresh did not preserve sealed lazy.qmlc or purge post-seal file'
    # Pack change must still invalidate sealed warm cache.
    printf 'pack-b\n' > "$warm_root/ui/.pack-id"
    sh "$GUARD" pre
    [[ ! -e $warm_root/ui/qml-cache ]] || fail 'pack update did not invalidate sealed warm qml-cache'
    # Crash must still drop sealed cache.
    mkdir -p "$warm_root/ui/qml-cache"
    printf '%0200d' 0 > "$warm_root/ui/qml-cache/good.qmlc"
    printf 'pack-b\n' > "$warm_root/ui/qml-cache/.warm"
    SERVICE_RESULT=signal sh "$GUARD" stop
    sh "$GUARD" pre
    [[ ! -e $warm_root/ui/qml-cache ]] || fail 'crash kept warm-sealed qml-cache'

    # #421: a clean stop must not mask a pack change or an unsealed cache.
    # Unlike the power-cut cases, there is no running-sentinel to force cleanup.
    qml=$warm_root/ui/qml-cache
    for seal in pack-a unsealed pack-b; do
        SERVICE_RESULT=success sh "$GUARD" stop
        [[ ! -e $warm_root/ui/running-sentinel && ! -e $warm_root/ui/last-crash ]] ||
            fail '#421: expected a clean stop before checking the QML cache'
        mkdir -p "$qml"
        printf '%0200d' 0 > "$qml/warm.qmlc"
        if [[ $seal != unsealed ]]; then printf '%s\n' "$seal" > "$qml/.warm"; fi
        printf '1 2 0\n' > "$warm_root/ui/fx-selector.request"
        printf '1 2 0\n' > "$warm_root/ui/fx-selector.ack"
        sh "$GUARD" pre
        [[ ! -e $warm_root/ui/fx-selector.request && ! -e $warm_root/ui/fx-selector.ack ]] ||
            fail "#421: clean start with $seal left an orphaned FX selector handshake"
        if [[ $seal == pack-b ]]; then
            [[ -f $qml/warm.qmlc && $(cat "$qml/.warm") == pack-b ]] ||
                fail '#421: clean start with a matching pack must keep sealed QML bytecode'
        else
            [[ ! -e $qml ]] || fail "#421: clean start with $seal must purge the QML cache for pack-b"
        fi
    done
)
ok 'warm-sealed qml-cache survives healthy power cuts while purging untrusted files, pack updates and crashes'

(
    skip_root=$TMP/db-skip
    db2="$skip_root/engine/Engine Library/Database2"
    mkdir -p "$skip_root/ui" "$db2/OverviewData/u1" "$skip_root/run" "$skip_root/state" "$skip_root/assign" "$skip_root/patched"
    # Valid minimal 100-byte SQLite header with reserve byte (offset 20) == 0.
    python3 -c 'import sys; hdr=bytearray(100); hdr[:16]=b"SQLite format 3\x00"; open(sys.argv[1],"wb").write(hdr)' "$db2/m.db"
    cp "$db2/m.db" "$db2/p.db"
    printf 'v1 candidates=0 corrected=0 unchanged=0 skipped=0\n' > "$db2/.enginex-mp3-grid-stamp"
    printf '{"uuid":"u1","mdb_size":100,"mdb_mod_time":0,"files":{}}\n' > "$db2/.rb-bridge-rgb-verified"
    printf '0123456789abcdef' > "$db2/OverviewData/u1/1.rgb"
    touch -d '2026-01-01 00:00:00Z' "$db2/m.db" "$db2/OverviewData/u1/1.rgb"
    touch -d '2026-01-02 00:00:00Z' "$db2/.rb-bridge-rgb-verified"
    printf '#!/bin/sh\necho "$*" >> "%s/rb.log"\n' "$skip_root" > "$skip_root/rb-stub"
    printf '#!/bin/sh\necho "$*" >> "%s/gd.log"\n' "$skip_root" > "$skip_root/gd-stub"
    chmod +x "$skip_root/rb-stub" "$skip_root/gd-stub"
    export ENGINEX_UI_DIR=$skip_root/ui ENGINEX_PRIMARY_UI_DIR=$skip_root/ui ENGINEX_LEGACY_UI_DIR=$skip_root/ui \
        ENGINEX_ENGINE_DATA_DIR=$skip_root/engine ENGINEX_GUARD_PRE_MARK=$skip_root/pre-mark \
        ENGINEX_GUARD_RUN_DIR=$skip_root/run ENGINEX_STATE_DIR=$skip_root/state \
        ENGINEX_PLANCK_STATE=$skip_root/state/PlanckClientState.json ENGINEX_STREAMING_ACCOUNTS=$skip_root/accounts.json \
        ENGINEX_ASSIGNMENT_DIR=$skip_root/assign ENGINEX_ASSIGNMENT_PATCHED=$skip_root/patched \
        ENGINEX_RB_BRIDGE=$skip_root/rb-stub ENGINEX_ENGINE_GUARDIAN=$skip_root/gd-stub
    # First run builds identity-bound fingerprints (.rgb-prune-fp / .mp3-guard-fp); second skips both.
    sh "$GUARD" pre
    [[ -s $skip_root/rb.log && -s $skip_root/gd.log ]] ||
        fail 'initial run without bound fingerprints must run rb-bridge and engine-guardian'
    rm -f "$skip_root/rb.log" "$skip_root/gd.log"
    sh "$GUARD" pre
    [[ ! -s $skip_root/rb.log && ! -s $skip_root/gd.log ]] ||
        fail 'clean verified internal Database2 invoked rb-bridge or engine-guardian unexpectedly'
    # P1 #1: Mutating m.db change counter (bytes 24..27) + restoring an OLDER mtime (RTC rollback) must invoke rb-bridge AND engine-guardian.
    python3 -c 'import sys; b=bytearray(open(sys.argv[1],"rb").read()); b[24]=9; open(sys.argv[1],"wb").write(b)' "$db2/m.db"
    touch -d '2025-01-01 00:00:00Z' "$db2/m.db"
    sh "$GUARD" pre
    [[ -s $skip_root/rb.log && -s $skip_root/gd.log ]] || fail 'mutated m.db with older mtime skipped rb-bridge or engine-guardian'
    rm -f "$skip_root/rb.log" "$skip_root/gd.log"
    sh "$GUARD" pre
    [[ ! -s $skip_root/rb.log && ! -s $skip_root/gd.log ]] || fail 'second clean run after re-seal did not skip'
    # #505: edits queued while Engine had the internal library open (enginex-pending.json, e.g. the
    # Traktor import of streamed NAS rows) are applied by engine-guardian's heal: a queue must run it
    # even though m.db has not changed; once the queue is gone the run is skipped again.
    printf '{"traktor":[]}\n' > "$db2/enginex-pending.json"
    sh "$GUARD" pre
    [[ -s $skip_root/gd.log ]] || fail 'a queued edit for the internal library did not run engine-guardian'
    rm -f "$skip_root/gd.log" "$skip_root/rb.log" "$db2/enginex-pending.json"
    sh "$GUARD" pre
    [[ ! -s $skip_root/gd.log ]] || fail 'engine-guardian ran again after the queue was applied'
    rm -f "$skip_root/gd.log" "$skip_root/rb.log"
    # P1 #1: Replacing .rgb file with older mtime must invoke rb-bridge.
    rm -f "$db2/OverviewData/u1/1.rgb"
    printf 'replacement-rgb-v2' > "$db2/OverviewData/u1/1.rgb"
    touch -d '2025-01-01 00:00:00Z' "$db2/OverviewData/u1/1.rgb"
    sh "$GUARD" pre
    [[ -s $skip_root/rb.log ]] || fail 'replaced .rgb with older mtime skipped rb-bridge'
    rm -f "$skip_root/rb.log"
    # P1 #2: Replacing m.db with older mtime while keeping v1 mp3 grid stamp must invoke engine-guardian.
    python3 -c 'import sys; hdr=bytearray(100); hdr[:16]=b"SQLite format 3\x00"; hdr[40]=42; open(sys.argv[1],"wb").write(hdr)' "$db2/m.db.new"
    mv "$db2/m.db.new" "$db2/m.db"
    touch -d '2025-01-01 00:00:00Z' "$db2/m.db"
    sh "$GUARD" pre
    [[ -s $skip_root/gd.log ]] || fail 'replaced m.db with kept v1 stamp skipped engine-guardian'
    rm -f "$skip_root/gd.log" "$skip_root/rb.log"
    # Non-zero reserve byte in sibling DB must invoke engine-guardian.
    python3 -c 'import sys; b=bytearray(open(sys.argv[1],"rb").read()); b[20]=7; open(sys.argv[1],"wb").write(b)' "$db2/p.db"
    sh "$GUARD" pre
    [[ -s $skip_root/gd.log ]] || fail 'non-zero reserve byte skipped engine-guardian'
    rm -f "$skip_root/gd.log"
    python3 -c 'import sys; b=bytearray(open(sys.argv[1],"rb").read()); b[20]=0; open(sys.argv[1],"wb").write(b)' "$db2/p.db"
    # Missing MP3 grid stamp must invoke engine-guardian.
    rm -f "$db2/.enginex-mp3-grid-stamp"
    sh "$GUARD" pre
    [[ -s $skip_root/gd.log ]] || fail 'missing mp3 grid stamp skipped engine-guardian'
)
ok 'engine-ui-guard pre fast-skips identity-bound internal Database2 and runs on RTC rollback, DB swap, or dirty state'
# Quit reasons the stock script exits 0 after: the guard must restart Engine unless
# the system is already rebooting (FactoryReset when az01-update --erase-data worked).
mkdir -p "$TMP/guard-bin"
cat > "$TMP/guard-bin/systemctl" <<'MOCK'
#!/bin/sh
echo "$*" >> "$GUARD_LOG"
[ "$1" != is-system-running ] || echo "$GUARD_STATE"
MOCK
chmod +x "$TMP/guard-bin/systemctl"
export ENGINEX_QUIT_REASON_FILE=$TMP/quit-reason GUARD_LOG=$TMP/guard-log
for case in 'FactoryReset running 1' 'FactoryReset degraded 1' 'FactoryReset stopping 0' 'UpdateFromFile running 1' 'UpdateFromFile stopping 0' 'UpdateFromUrl running 0' 'AnalyticsChange stopping 1' 'Poweroff running 0' ' running 0'; do
    set -- $case; [[ $# == 3 ]] || set -- '' "$@"
    [[ -z $1 ]] && rm -f "$ENGINEX_QUIT_REASON_FILE" || echo "$1" > "$ENGINEX_QUIT_REASON_FILE"
    : > "$GUARD_LOG"
    GUARD_STATE=$2 SERVICE_RESULT=success PATH=$TMP/guard-bin:$PATH sh "$GUARD" stop
    started=$(grep -c '^start --no-block engine.service$' "$GUARD_LOG" || :)
    [[ $started == "$3" ]] || fail "guard stop reason='$1' state=$2 started=$started want $3"
    if [[ $3 == 1 && -e $ENGINEX_QUIT_REASON_FILE ]]; then fail "guard must consume quit reason $1"; fi
done
unset ENGINEX_QUIT_REASON_FILE GUARD_LOG
# The hidden save drive must not replace stock Demo content. Redirect only the
# external content directory in this copy; the launch logic runs unchanged.
sed "s|/usr/Engine/Content/DemoDevice|$TMP/stock-demo|g" "$GUARD" > "$TMP/demo-guard"
chmod +x "$TMP/demo-guard"
printf '#!/bin/sh\nprintf "%%s\\n" "$@" > "$DEMO_ARGS"\n' > "$TMP/demo-engine"
chmod +x "$TMP/demo-engine"
for content in present missing blocked; do
    demo_root=$TMP/demo-$content
    mkdir -p "$demo_root/ui"
    rm -rf "$TMP/stock-demo"
    [[ $content == missing ]] || mkdir "$TMP/stock-demo"
    [[ $content != blocked ]] || : > "$demo_root/stream-save"
    DEMO_ARGS=$demo_root/args ENGINEX_PRIMARY_UI_DIR=$demo_root/ui ENGINEX_UI_DIR=$demo_root/ui \
        sh "$TMP/demo-guard" launch "$TMP/demo-engine" -d0 2> "$demo_root/launch.err"
    has '-d0' "$demo_root/args"
    if [[ $content == blocked ]]; then
        lacks '-extraDriveDir=' "$demo_root/args"
    else
        has "-extraDriveDir=$demo_root/stream-save" "$demo_root/args"
    fi
    if [[ $content == present ]]; then
        has "-demoDriveDir=$TMP/stock-demo" "$demo_root/args"
    else
        lacks '-demoDriveDir=' "$demo_root/args"
    fi
done
ok 'the streaming save drive retains stock Demo content when present and preserves the launch without it'
# #311: uploads to internal storage get a drive of their own where the deck lists none for /data.
drop_case() { # <name> <internal mount, "" = none>: launches with <name>/enginex/ui as the UI folder
    local root=$TMP/drop-$1
    mkdir -p "$root/enginex/ui"
    DEMO_ARGS=$root/args ENGINEX_PRIMARY_UI_DIR=$root/enginex/ui ENGINEX_UI_DIR=$root/enginex/ui \
        ENGINEX_INTERNAL_MOUNT=${2:-$TMP/no-such-mount} sh "$TMP/demo-guard" launch "$TMP/demo-engine" -d0 2> "$root/launch.err"
    has "-extraDriveDir=$root/enginex/stream-save" "$root/args"
}
rm -rf "$TMP/stock-demo"; mkdir "$TMP/stock-demo"
drop_case none ''
lacks 'Wi-Fi Drop' "$TMP/drop-none/args"
mkdir -p "$TMP/drop-uploaded/Wi-Fi Drop"
drop_case uploaded ''
has "-extraDriveDir=$TMP/drop-uploaded/Wi-Fi Drop" "$TMP/drop-uploaded/args"
[[ $(grep -c '^-demoDriveDir=' "$TMP/drop-uploaded/args") == 1 ]] || fail 'stock Demo content once beside two extra drives'
# /data already mounted as the internal drive (-ef: the same folder): Engine lists it, so no second drive.
mkdir -p "$TMP/drop-bound/Wi-Fi Drop"
drop_case bound "$TMP/drop-bound"
lacks 'Wi-Fi Drop' "$TMP/drop-bound/args"
mkdir -p "$TMP/drop-link" "$TMP/elsewhere"
ln -s "$TMP/elsewhere" "$TMP/drop-link/Wi-Fi Drop"
drop_case link ''
lacks 'Wi-Fi Drop' "$TMP/drop-link/args"
ok 'an internal-storage upload folder is a drive only where the deck lists no internal source (#311)'
# #49: in the 4-deck layout the guard binds, per start, a player's assignment file for
# its role (bindings only: the assignment loader rejects handlers); off, the stock file.
assign=$TMP/assign; mkdir -p "$assign/JP07" "$assign/JP13" "$TMP/ui-roles"
printf 'import airAssignments 1.0\nMidiAssignment {\n    objectName: "SC5000 Controller Assignment"\n    Layer {\n        note: 11\n        midiChannel: globalConfig.midiChannel\n    }\n    DeckAssignmentConfig {\n        id: deckConfig\n        midiChannel: 1\n    }\n}\n' > "$assign/JP07/JP07_Controller_Assignments.qml"
printf 'Item {}\n' > "$assign/JP13/JP13_Controller_Assignments.qml"
cat > "$TMP/guard-bin/mount" <<'MOCK'
#!/bin/sh
echo "mount $*" >> "$GUARD_LOG"; echo "$3" >> "$GUARD_LOG.bound"
MOCK
cat > "$TMP/guard-bin/umount" <<'MOCK'
#!/bin/sh
echo "umount $*" >> "$GUARD_LOG"; grep -vxF "$1" "$GUARD_LOG.bound" > "$GUARD_LOG.tmp"; mv "$GUARD_LOG.tmp" "$GUARD_LOG.bound"
MOCK
cat > "$TMP/guard-bin/mountpoint" <<'MOCK'
#!/bin/sh
grep -qxF "$2" "$GUARD_LOG.bound" 2>/dev/null
MOCK
chmod +x "$TMP/guard-bin/mount" "$TMP/guard-bin/umount" "$TMP/guard-bin/mountpoint"
printf '{\n  "Player": {\n    "string": "2",\n    "type": 4\n  }\n}\n' > "$TMP/planck-state.json"
export GUARD_LOG=$TMP/guard-log ENGINEX_ASSIGNMENT_DIR=$assign ENGINEX_ASSIGNMENT_PATCHED=$TMP/assign-patched ENGINEX_PLANCK_STATE=$TMP/planck-state.json
j=$TMP/assign-patched/JP07_Controller_Assignments.qml
role_case() { # <four_deck_role or ""> <resolved role> <group in the name binding> <LAYER: stock|own|none>
    printf 'four_deck_waveform=1\n%s\n' "${1:+four_deck_role=$1}" > "$TMP/ui-roles/settings.conf"
    ENGINEX_UI_DIR=$TMP/ui-roles PATH=$TMP/guard-bin:$PATH sh "$GUARD" pre
    [[ $(cat "$TMP/assign-patched/role") == "$2" ]] || fail "role '$1' resolved to $(cat "$TMP/assign-patched/role"), want $2"
    [[ $(grep -c '^mount --bind' "$GUARD_LOG") == 1 ]] || fail "role '$1': want exactly one bind"
    grep -A2 '^        id: deckConfig$' "$j" | grep -q "name: Config.device.isPlayer ? \"\" : $3" || fail "role '$1': name binding"
    # #263: the motorized platter (stock Motorized.qml: decks 1 and 2) is told the decks of this role, layer A first;
    # a property of deckConfig, so the file still loads with stock QML (safe-mode keeps the bind).
    case $2 in 24|2) decks='[2, 4]' ;; 12) decks='[1, 2]' ;; 34) decks='[3, 4]' ;; 3) decks='[3, 1]' ;; 4) decks='[4, 2]' ;; *) decks='[1, 3]' ;; esac
    grep -A4 '^        id: deckConfig$' "$j" | grep -qxF "        readonly property var scDecks: (Config.device.isPlayer ? [1, 2] : $decks)" || fail "role '$1': the platter's decks, want $decks"
    lacks '    decks:' "$j"
    case $4 in
    stock) has '    Layer {' "$j"; lacks 'ValueNoteAssignment' "$j" ;;
    own) lacks '    Layer {' "$j"; has 'path: "/GUI/Decks/DeckLeft/Layer"' "$j"; has 'note: 11' "$j"; has 'import Planck 1.0' "$j" ;;
    none) lacks '    Layer {' "$j"; lacks 'ValueNoteAssignment' "$j" ;;
    esac
    if grep -q '^ *on[A-Z][A-Za-z]*:' "$j"; then fail "role '$1': handlers break the assignment loader"; fi
    : > "$GUARD_LOG"
}
: > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
stock_mt=$(stat -c %Y "$assign/JP07/JP07_Controller_Assignments.qml")
role_case 13 13 '"Left"' stock
mt_13_a=$(stat -c %Y "$j")
# Simulated reboot (fresh tmpfs patched dir + distinct wall clock): same role must keep identical mtime for Qt .qmlc cache hit.
rm -rf "$TMP/assign-patched" "$GUARD_LOG.bound"; sleep 1
role_case 13 13 '"Left"' stock
mt_13_b=$(stat -c %Y "$j")
[[ $mt_13_a == "$mt_13_b" ]] || fail "4-deck assignment mtime drifted across reboot ($mt_13_a vs $mt_13_b)"
[[ $mt_13_a != "$stock_mt" ]] || fail "4-deck assignment mtime must differ from stock file ($stock_mt)"
role_case 24 24 '"Right"' stock
mt_24=$(stat -c %Y "$j")
[[ $mt_24 != "$mt_13_a" ]] || fail "4-deck role switch (13->24) must change assignment mtime ($mt_13_a)"
[[ $mt_24 != "$stock_mt" ]] || fail "4-deck role 24 mtime must differ from stock file ($stock_mt)"
role_case 12 12 'Planck.getProperty' own
role_case 34 34 'Planck.getProperty' own
role_case 1 1 '"Left"' none
role_case 2 2 '"Right"' none
role_case 3 3 '"Left"' none
role_case 4 4 '"Right"' none
# FOOLPROOF (#49/#123): auto maps odd Player -> 13, even -> 24, with or without any paired-player file; never 12
player_state() { printf '{\n  "Player": {\n    "string": "%s",\n    "type": 4\n  }\n}\n' "$1" > "$TMP/planck-state.json"; }
export ENGINEX_PAIRED_PLAYER=$TMP/paired-player
for paired in absent present; do
    rm -f "$TMP/paired-player"; [[ $paired == absent ]] || touch "$TMP/paired-player"
    for mode in '' auto; do
        player_state 1; role_case "$mode" 13 '"Left"' stock
        player_state 2; role_case "$mode" 24 '"Right"' stock
    done
done
rm -f "$TMP/paired-player"
unset ENGINEX_PAIRED_PLAYER
[[ ! -e $TMP/assign-patched/JP13_Controller_Assignments.qml ]] || fail 'an unpatchable file must not be bound'
printf 'lang=en\n' > "$TMP/ui-roles/settings.conf"
ENGINEX_UI_DIR=$TMP/ui-roles PATH=$TMP/guard-bin:$PATH sh "$GUARD" pre
has "umount $assign/JP07/JP07_Controller_Assignments.qml" "$GUARD_LOG"
if grep -q '^mount --bind' "$GUARD_LOG"; then fail 'the 4-deck layout off must leave the stock assignment files'; fi
# Non-player boards (all-in-ones / Gen-2 / AZ04) keep writing $patched/role for #160 without bind-mounting player assignment QMLs.
printf 'four_deck_waveform=1\nfour_deck_role=12\n' > "$TMP/ui-roles/settings.conf"
for board in JC11 JP24 RMZ2; do
    printf '%s\n' "$board" > "$TMP/board-pcode"
    : > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
    ENGINEX_PRODUCT_CODE_FILE=$TMP/board-pcode ENGINEX_UI_DIR=$TMP/ui-roles PATH=$TMP/guard-bin:$PATH sh "$GUARD" pre
    [[ $(cat "$TMP/assign-patched/role") == 12 ]] || fail "$board did not record role"
    if grep -q '^mount --bind' "$GUARD_LOG"; then fail "$board unexpectedly bind-mounted JP07/08/13/14 assignments"; fi
done
printf 'lang=en\n' > "$TMP/ui-roles/settings.conf"
# Settings copy refreshes derived controls without replaying recovery or recoloring.
mkdir -p "$TMP/ui-copy/qml-cache" "$TMP/copy-state"
printf 'engine_lighting=1\nfour_deck_waveform=1\nfour_deck_role=24\n' > "$TMP/ui-copy/settings.conf"
printf 'keep\n' > "$TMP/ui-copy/qml-cache/keep"
printf 'copy-token\n' > "$TMP/ui-copy/boot-token"
printf '7\n' > "$TMP/ui-copy/boot-count"
cat > "$TMP/copy-state/PlanckClientState.json" <<'JSON'
{
 "PlayerColor3": {
  "color": "#ff000000"
 }
}
JSON
printf '{"data":{"GUI":{"childorder":["SoundSwitchViewEnabled"],"children":{"SoundSwitchViewEnabled":{"state":false,"type":1}},"type":"Node"}}}\n' > "$TMP/copy-state/PlanckGuiState.json"
printf 'JC11S\n' > "$TMP/board-pcode"
: > "$GUARD_LOG"
ENGINEX_PRODUCT_CODE_FILE=$TMP/board-pcode ENGINEX_UI_DIR=$TMP/ui-copy ENGINEX_STATE_DIR=$TMP/copy-state ENGINEX_ASSIGNMENT_DIR=$TMP/assign PATH=$TMP/guard-bin:$PATH sh "$GUARD" settings
has '"color": "#ff000000"' "$TMP/copy-state/PlanckClientState.json"
[[ $(cat "$TMP/assign-patched/role") == 24 ]] || fail 'settings copy lost the receiver role'
has '"state":true' "$TMP/copy-state/PlanckGuiState.json"
[[ ! -s $GUARD_LOG ]] || fail 'engine-ui-guard unexpectedly mounted Gen-1 player assignment QML'
[[ $(cat "$TMP/ui-copy/boot-token") == copy-token && $(cat "$TMP/ui-copy/boot-count") == 7 && -f $TMP/ui-copy/qml-cache/keep ]] || fail 'settings refresh replayed crash recovery'
printf 'engine_lighting=0\n' > "$TMP/ui-copy/settings.conf"
cp "$TMP/copy-state/PlanckGuiState.json" "$TMP/copy-state/before"
touch "$TMP/ui-copy/safe-mode"
: > "$GUARD_LOG"
ENGINEX_UI_DIR=$TMP/ui-copy ENGINEX_STATE_DIR=$TMP/copy-state ENGINEX_ASSIGNMENT_DIR=$TMP/assign PATH=$TMP/guard-bin:$PATH sh "$GUARD" settings
cmp -s "$TMP/copy-state/before" "$TMP/copy-state/PlanckGuiState.json" || fail 'settings refresh changed safe-mode state'
[[ ! -s $GUARD_LOG ]] || fail 'settings refresh changed safe-mode assignments'
ok 'settings copy refresh preserves colors, role, recovery counters and safe-mode state'
# A short positive write can also replace Planck state. Bound the awk write
# only, not the copy preserving the mode. Model BusyBox returning success.
(
    d=$TMP/planck-write
    mkdir -p "$d"/{bin,state,ui}
    export ENGINEX_UI_DIR=$d/ui ENGINEX_STATE_DIR=$d/state ENGINEX_GUARD_RUN_DIR=$d/run
    export ENGINEX_ASSIGNMENT_DIR=$d/assign ENGINEX_ASSIGNMENT_PATCHED=$d/patched
    export ENGINEX_PRODUCT_CODE_FILE=$d/none REAL_AWK
    REAL_AWK=$(command -v awk)
    cat > "$d/bin/awk" <<'SH'
#!/bin/bash
trap '' XFSZ
ulimit -f 3
"$REAL_AWK" "$@"
exit 0
SH
    chmod +x "$d/bin/awk"
    printf 'engine_lighting=1\nfour_deck_waveform=1\nfour_deck_role=24\n' > "$d/ui/settings.conf"
    printf '{"data":{"GUI":{"childorder":[],"children":{}},"extra":"台%08000d"}}\n' 0 > "$d/state/PlanckGuiState.json"
    printf '{"data":{"ShowLayerB":{"state":false},"extra":"台%08000d"}}\n' 0 > "$d/state/PlanckClientState.json"
    cp "$d"/state/*.json "$d/"
    # Run the fault under Bash so an ash builtin cannot bypass the awk shim.
    PATH="$d/bin:$PATH" bash "$GUARD" settings >/dev/null 2>&1
    for f in PlanckGuiState.json PlanckClientState.json; do
        cmp -s "$d/$f" "$d/state/$f" || fail "short write replaced $f"
        [[ ! -e "$d/state/$f.tmp" ]] || fail "stale $f temporary"
    done
    sh "$GUARD" settings
    python3 - "$d/state" <<'PY'
import json, pathlib, sys
for kind in ('Gui', 'Client'):
    data = json.loads((pathlib.Path(sys.argv[1]) / f'Planck{kind}State.json').read_text())['data']
    assert data['extra'] == '台' + '0' * 8000
    assert (data['GUI']['children']['SoundSwitchViewEnabled'] if kind == 'Gui' else data['ShowLayerB'])['state'] is True
PY
)
ok 'short writes preserve Planck state, and both state edits retry cleanly'
# #506: on a PRIME 4 every start gets the two mixer files with CUE in step (test_cue_light.py looks into them), and safe mode gets the official ones.
cue_code=$TMP/jc11-code cue_dir=$TMP/assign-cue; printf 'JC11\0' > "$cue_code"; mkdir -p "$cue_dir/JC11"
printf '    function sysExToIntList(x) {\n    }\n                Planck.getProperty("/Engine/Deck%%1/PFL".arg(j + 1)).translator.state = state\n' > "$cue_dir/JC11/JC11_Mixer_Device.qml"
printf '                    Planck.getProperty("/Engine/Deck%%1/PFL".arg(index + 1)).translator.state = Boolean(value)\n    Component.onCompleted: {\n    }\n' > "$cue_dir/JC11/JC11_Mixer_Assignments.qml"
cue_known=$(cat "$cue_dir/JC11/JC11_Mixer_Device.qml" | sha256sum | cut -d' ' -f1)" "$(cat "$cue_dir/JC11/JC11_Mixer_Assignments.qml" | sha256sum | cut -d' ' -f1)
cue_pre() { ENGINEX_MIXER_CUE_KNOWN=$cue_known ENGINEX_PRODUCT_CODE_FILE=$cue_code ENGINEX_ASSIGNMENT_DIR=$cue_dir ENGINEX_ASSIGNMENT_PATCHED=$TMP/cue-patched ENGINEX_UI_DIR=$1 PATH=$TMP/guard-bin:$PATH sh "$GUARD" pre; }
mkdir -p "$TMP/ui-cue" "$TMP/ui-cue-safe"; : > "$TMP/ui-cue-safe/safe-mode"
: > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
cue_pre "$TMP/ui-cue"
[[ $(grep -c '^mount --bind .*/JC11_Mixer_' "$GUARD_LOG") == 2 ]] || fail '#506: a PRIME 4 needs both mixer files bound at the start'
has 'scCueAnswer(cueInfo)' "$TMP/cue-patched/JC11_Mixer_Device.qml"
# JC11S keeps its own CUE mixer pair, even with a four-deck role and player resources installed.
(
    cue_code=$TMP/jc11s-code
    printf 'JC11S\0' > "$cue_code"
    mkdir -p "$cue_dir/JC11S" "$TMP/ui-cue-plus"
    cp -R "$assign/JP07" "$cue_dir/"
    for part in Device Assignments; do
        cp "$cue_dir/JC11/JC11_Mixer_$part.qml" "$cue_dir/JC11S/JC11S_Mixer_$part.qml"
    done
    printf 'four_deck_waveform=1\nfour_deck_role=12\n' > "$TMP/ui-cue-plus/settings.conf"
    : > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
    cue_pre "$TMP/ui-cue-plus"
    [[ $(grep -c '^mount --bind ' "$GUARD_LOG") == 2 ]] || fail '#506: PRIME 4+ must only bind its mixer pair'
    for part in Device Assignments; do
        qml=JC11S_Mixer_$part.qml
        grep -Fxq "mount --bind $TMP/cue-patched/$qml $cue_dir/JC11S/$qml" "$GUARD_LOG" ||
            fail "#506: PRIME 4+ missing mixer bind for $qml"
    done
    has 'scCueAnswer(cueInfo)' "$TMP/cue-patched/JC11S_Mixer_Device.qml"
    has 'device.scCueCheck()' "$TMP/cue-patched/JC11S_Mixer_Assignments.qml"
)
: > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
cue_pre "$TMP/ui-cue-safe"
lacks 'JC11_Mixer_' "$GUARD_LOG"
printf '// a later official version\n' >> "$cue_dir/JC11/JC11_Mixer_Assignments.qml"
: > "$GUARD_LOG"; rm -f "$GUARD_LOG.bound"
cue_pre "$TMP/ui-cue" 2> "$TMP/cue.err"
lacks 'JC11_Mixer_' "$GUARD_LOG"
[[ $(grep -c 'is not the one we know' "$TMP/cue.err") == 1 ]] || fail '#506: a mixer file we do not know is left alone, and that is said once'
ok '#506: the CUE lights of a PRIME 4: both mixer files are bound at a start, none in safe mode, none where one is not a file we know'

unset GUARD_LOG ENGINEX_ASSIGNMENT_DIR ENGINEX_ASSIGNMENT_PATCHED ENGINEX_PLANCK_STATE
has 'ExecStopPost=-/etc/enginex/engine-ui-guard stop' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
has 'ExecStopPost=-/etc/enginex/engine-ui-guard stop' "$debloat_root/etc/systemd/system/engine.service.d/override.conf"
for conf in "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf" "$debloat_root/etc/systemd/system/engine.service.d/override.conf"; do
    has 'OOMScoreAdjust=-900' "$conf"
    has 'Environment=HOME=/tmp/enginex-engine-home' "$conf"
    has "command -v connmanctl >/dev/null || exit 0" "$conf"
    # systemd must not give up before the guard has ended a crash loop: its limit twice (with the Mods, without them) and the start in safe mode.
    limit=$(sed -n 's/^failures=${ENGINEX_BOOT_CRASH_LIMIT:-\([0-9]*\)}$/\1/p' "$GUARD")
    burst=$(sed -n '/^\[Unit\]/,/^\[Service\]/s/^StartLimitBurst=//p' "$conf")
    [[ $burst -ge $((2 * limit + 1)) ]] || fail "systemd gives up after ${burst:-5} starts of Engine, the guard needs $((2 * limit + 1)): $conf"
done
has 'ENGINEX_BOOT_TIMEOUT:-180' "$GUARD"
has 'ENGINEX_BOOT_CRASH_LIMIT:-3' "$GUARD"
has 'ENGINEX_BOOT_CRASH_WINDOW:-300' "$GUARD"
# An update image on an HFS+ stick is reached through edisksd-hook's view (a tmpfs of binds over
# /media/<volume>), where the stock updater cannot find the stick's root. The stock update-from-file
# step runs `update-file` first, which hands it the same file below the view's backing mount, also in
# safe-mode (where `launch` execs stock Engine). Links stand in for the mounts (-ef: device+inode).
# A symlink below the top level, or a `..`, that leads off the stick is left as Engine wrote it;
# a `..` that stays on the stick gets the resolved path.
hfs=$(cd "$TMP" && pwd -P)/hfs-update
export ENGINEX_UI_DIR=$hfs/ui ENGINEX_HFS_VIEWS=$hfs/views ENGINEX_UPDATE_FILE_PATH=$hfs/update-file-path
mkdir -p "$hfs/ui" "$hfs/views/view-a/backing/Firmware" "$hfs/media/VOL/Engine Library" "$hfs/fat"
: > "$hfs/views/view-a/backing/X-Update.img"; : > "$hfs/views/view-a/backing/Firmware/Y-Update.img"
ln -s "$hfs/media/VOL" "$hfs/views/view-a/view"
ln "$hfs/views/view-a/backing/X-Update.img" "$hfs/media/VOL/X-Update.img"
ln -s "$hfs/views/view-a/backing/Firmware" "$hfs/media/VOL/Firmware"
: > "$hfs/media/VOL/Engine Library/Z-Update.img"; : > "$hfs/fat/W-Update.img"
mkdir "$hfs/views/view-a/outside"; : > "$hfs/views/view-a/outside/V-Update.img"
ln -s "$hfs/views/view-a/outside/V-Update.img" "$hfs/views/view-a/backing/Firmware/evil-Update.img"
ln -s "$hfs/views/view-a/outside" "$hfs/views/view-a/backing/Firmware/off"
while IFS='|' read -r mode path want; do
    rm -f "$hfs/ui/safe-mode"; [ "$mode" = normal ] || : > "$hfs/ui/safe-mode"
    printf %s "$hfs/$path" > "$ENGINEX_UPDATE_FILE_PATH"
    sh "$GUARD" update-file < /dev/null 2>/dev/null
    [[ $(cat "$ENGINEX_UPDATE_FILE_PATH") == "$hfs/$want" ]] || fail "guard update-file ($mode) $path: update file $(cat "$ENGINEX_UPDATE_FILE_PATH"), want $hfs/$want"
done <<'CASES'
normal|media/VOL/X-Update.img|views/view-a/backing/X-Update.img
normal|media/VOL/Firmware/Y-Update.img|views/view-a/backing/Firmware/Y-Update.img
safe-mode|media/VOL/X-Update.img|views/view-a/backing/X-Update.img
normal|media/VOL/Engine Library/Z-Update.img|media/VOL/Engine Library/Z-Update.img
normal|fat/W-Update.img|fat/W-Update.img
normal|media/VOL/Firmware/evil-Update.img|media/VOL/Firmware/evil-Update.img
normal|media/VOL/Firmware/off/V-Update.img|media/VOL/Firmware/off/V-Update.img
normal|media/VOL/Firmware/../../outside/V-Update.img|media/VOL/Firmware/../../outside/V-Update.img
normal|media/VOL/Firmware/../X-Update.img|views/view-a/backing/X-Update.img
CASES
# An in-place upgrade can leave a view mounted under the previous release's /run name.
printf %s "$hfs/media/VOL/X-Update.img" > "$ENGINEX_UPDATE_FILE_PATH"
ENGINEX_HFS_VIEWS=$hfs/absent ENGINEX_LEGACY_HFS_VIEWS=$hfs/views sh "$GUARD" update-file
[[ $(cat "$ENGINEX_UPDATE_FILE_PATH") == "$hfs/views/view-a/backing/X-Update.img" ]] || fail 'guard lost an HFS view mounted before the rename'
rm -f "$hfs/ui/safe-mode" "$ENGINEX_UPDATE_FILE_PATH"
sh "$GUARD" update-file < /dev/null || fail 'guard update-file without a chosen file failed'
[ ! -e "$ENGINEX_UPDATE_FILE_PATH" ] || fail 'guard update-file without a chosen file wrote one'
unset ENGINEX_UI_DIR ENGINEX_HFS_VIEWS ENGINEX_UPDATE_FILE_PATH
ok 'UI guard: deliberate restarts reset the boot count, crashes still reach safe-mode, failed FactoryReset and UpdateFromFile restart Engine, the stock update-from-file step gets an image on an HFS+ stick on the stick'"'"'s own mount, also in safe-mode'

lacks '"/GUI/Scripted/ZoomIn"' "$ROOT/tools/ui-mod/build_packs.py"
lacks 'BrowseEncoder.qml' "$ROOT/tools/ui-mod/build_packs.py"
ok 'browse encoder: stock zoom steps and stock hold actions'

# #148: About shows the LAN stems renderer.
has 'scLanStems' "$ROOT/tools/ui-mod/build_packs.py"
has 'lanStems' "$ROOT/pkg/webui/ui_settings.go"
ok 'About shows the LAN stems renderer'

# #146: on-screen previous/next track only on PRIME GO / Mixstream (no physical Track Skip keys).
has 'scNoSkipKeys' "$ROOT/tools/ui-mod/build_packs.py"
has 'NH08S' "$ROOT/tools/ui-mod/build_packs.py"
has 'scNoSkipKeys && !scPlaysOn' "$ROOT/tools/ui-mod/build_packs.py"
has '/Track/${modelData.n}' "$ROOT/tools/ui-mod/build_packs.py"
ok 'on-screen track skip buttons only on models without physical keys'

# PRIME 4+ (JC11S) Gen-2 bundle wiring: CPU 2 isolation, LimitCORE=0, volatile journald, apfs-fuse/usb-audio, block-tune udev.
BDB=$ROOT/tools/az01-packer/build-data-bundle.py
has 'AllowedCPUs=2' "$BDB"
has 'MemoryHigh=160M' "$BDB"
has 'MemoryMax=240M' "$BDB"
has 'CPUAffinity=2' "$BDB"
has '--cpu 2' "$BDB"
has 'LimitCORE=0' "$BDB"
has 'OOMScoreAdjust=-900' "$BDB"
has 'OOMScoreAdjust=800' "$BDB"
has 'Storage=volatile' "$BDB"
has 'RuntimeMaxUse=16M' "$BDB"
has 'CONNMAN_DISCOVER_RETRIES=5' "$BDB"
has '--apfs-fuse' "$BDB"
has '--usb-audio' "$BDB"
has 'bin/apfs-fuse' "$BDB"
has 'bin/enginex-usb-audio' "$BDB"
has '66-enginex-block-tune.rules' "$BDB"
has '61-enginex-sd-highspeed.rules' "$BDB"
[[ -x $ROOT/tools/az01-packer/build-prime4plus.sh ]] || fail 'missing executable tools/az01-packer/build-prime4plus.sh'
sh -n "$ROOT/tools/az01-packer/build-prime4plus.sh" || fail 'syntax error in build-prime4plus.sh'
ok 'PRIME 4+ Gen-2 bundle wires CPU 2 isolation, LimitCORE=0, volatile journald, apfs-fuse/usb-audio, hotplug block-tune udev, and build-prime4plus.sh'

# Time sync & timezone persistence: mainland-China + global NTP drop-in, etc-reset survival, Gen1 & Gen2 parity.
NTP_CONF=$ROOT/rootfs-overlay/etc/systemd/timesyncd.conf.d/10-enginex-ntp.conf
[[ -f $NTP_CONF ]] || fail "missing $NTP_CONF"
has "[Time]" "$NTP_CONF"
has "NTP=" "$NTP_CONF"
has "NTP=ntp.aliyun.com ntp1.aliyun.com ntp.tencent.com ntp.ntsc.ac.cn cn.ntp.org.cn ntp.tuna.tsinghua.edu.cn" "$NTP_CONF"
has "FallbackNTP=" "$NTP_CONF"
has "FallbackNTP=time.apple.com" "$NTP_CONF"
cmp -s "$NTP_CONF" "$debloat_root/etc/systemd/timesyncd.conf.d/10-enginex-ntp.conf" ||
    fail "enginex-debloat --root timesyncd drop-in differs from rootfs-overlay"
python3 -I - "$ROOT" "$TMP" <<'PY'
import importlib.util, subprocess, sys
from pathlib import Path
repo, tmp = Path(sys.argv[1]), Path(sys.argv[2])
spec = importlib.util.spec_from_file_location("az01_packer", repo / "tools/az01-packer/az01_packer.py")
az = importlib.util.module_from_spec(spec); spec.loader.exec_module(az)
etc_files = sorted(p.relative_to(repo / "rootfs-overlay/etc").as_posix()
                   for p in (repo / "rootfs-overlay/etc").rglob("*") if p.is_file())
assert "systemd/timesyncd.conf.d/10-enginex-ntp.conf" in etc_files
data_dir = tmp / "etc-reset-ntp"
upper = data_dir / "system/etc/overlay"
lower = tmp / "lower-etc"
(lower / "systemd/timesyncd.conf.d").mkdir(parents=True, exist_ok=True)
want = (repo / "rootfs-overlay/etc/systemd/timesyncd.conf.d/10-enginex-ntp.conf").read_text()
(lower / "systemd/timesyncd.conf.d/10-enginex-ntp.conf").write_text(want)
for stale in ("systemd/timesyncd.conf", "systemd/timesyncd.conf.d/10-enginex-ntp.conf", "systemd/timesyncd.conf.d/99-stale.conf"):
    (upper / stale).parent.mkdir(parents=True, exist_ok=True)
    (upper / stale).write_text("[Time]\nFallbackNTP=time1.google.com\n")
script = az.etc_reset("5.3.0.4-test", etc_files).replace(b"/data", str(data_dir).encode())
r = subprocess.run(["sh", "-s"], input=script, capture_output=True)
assert r.returncode == 0, r.stderr.decode()
assert not (upper / "systemd/timesyncd.conf").exists()
assert not (upper / "systemd/timesyncd.conf.d").exists()
assert (lower / "systemd/timesyncd.conf.d/10-enginex-ntp.conf").read_text() == want

bspec = importlib.util.spec_from_file_location("build_data_bundle", repo / "tools/az01-packer/build-data-bundle.py")
bdb = importlib.util.module_from_spec(bspec); bspec.loader.exec_module(bdb)
ba = bdb.BOOT_ACTIVATE.replace("@MIGRATE_IF_DEFAULT@", bdb.MIGRATE_IF_DEFAULT).replace("@TIMESYNCD_DROPIN@", want)
assert "/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf" in ba
assert want in ba
assert 'noblock="$noblock systemd-timesyncd.service"' in ba
assert 'systemctl restart --no-block $noblock' in ba
assert "/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf" in bdb.UNINSTALL
PY
SEED_CONF=$ROOT/rootfs-overlay/usr/lib/systemd/system/systemd-timesyncd.service.d/10-enginex-seed.conf
SEED_BIN=$ROOT/rootfs-overlay/usr/libexec/enginex-timesync-seed
[[ -f $SEED_CONF ]] || fail "missing $SEED_CONF"
[[ -x $SEED_BIN ]] || fail "missing executable $SEED_BIN"
has "TimeoutStartSec=15s" "$SEED_CONF"
has "ExecStartPre=-+/usr/libexec/enginex-timesync-seed" "$SEED_CONF"
lacks 'timesync_persist' "$ROOT/tools/ui-mod/engine_ui_hook.c"
lacks 'persist_monotonic_clock' "$ROOT/tools/ui-mod/engine_ui_hook.c"
has 'onSystemTimeZoneSetSucceeded' "$ROOT/tools/ui-mod/build_packs.py"
has 'watchPersistentClock' "$ROOT/internal/cli/streamsync.go"
ok "timesyncd drop-in, etc-reset survival, Gen1/Gen2 parity and TZ/clock persistence unit checks"

# BH2-A3-9: route-dac stops the alsaloop it started and nothing else; the recorded
# PID may long belong to another process (alsaloop ends when the DAC is unplugged).
USB_AUDIO=$ROOT/rootfs-overlay/usr/sbin/enginex-usb-audio
usb_pid=$TMP/usb-audio.pid
mkdir -p "$TMP/usb-audio"
# Two idle processes, one of them named alsaloop; both end by themselves within a minute.
for helper in alsaloop bystander; do
    printf '#!/bin/sh\ni=0\nwhile [ $i -lt 60 ]; do /bin/sleep 1; i=$((i + 1)); done\n' > "$TMP/usb-audio/$helper"
    chmod +x "$TMP/usb-audio/$helper"
done
"$TMP/usb-audio/bystander" > /dev/null 2>&1 < /dev/null & bystander=$!
"$TMP/usb-audio/alsaloop" > /dev/null 2>&1 < /dev/null & routed=$!
usb_fail() { kill "$bystander" "$routed" 2>/dev/null || :; fail "$@"; }
usb_audio() { ENGINEX_USB_AUDIO_PIDFILE=$usb_pid sh "$USB_AUDIO" "$@" > "$TMP/usb-audio/out" 2>&1 || usb_fail "enginex-usb-audio $* failed"; }
for _ in 1 2 3 4 5 6 7 8 9 10; do [[ $(cat "/proc/$routed/comm" 2>/dev/null) == alsaloop ]] && break; /bin/sleep 0.1; done
echo "$bystander" > "$usb_pid"
usb_audio status
grep -Fq 'DAC Routing: inactive (stale PID)' "$TMP/usb-audio/out" || usb_fail 'status takes another process for its alsaloop'
echo "$bystander" > "$usb_pid"
usb_audio route-dac stop
kill -0 "$bystander" 2>/dev/null || usb_fail 'route-dac stop ended a process that is not its alsaloop'
[[ ! -e $usb_pid ]] || usb_fail 'route-dac stop kept a stale PID file'
echo "$routed" > "$usb_pid"
usb_audio status
grep -Fq "DAC Routing: active (PID $routed)" "$TMP/usb-audio/out" || usb_fail 'status does not see its own alsaloop'
usb_audio route-dac stop
for _ in 1 2 3 4 5 6 7 8 9 10; do kill -0 "$routed" 2>/dev/null || break; /bin/sleep 0.1; done
! kill -0 "$routed" 2>/dev/null || usb_fail 'route-dac stop left its own alsaloop running'
kill "$bystander" 2>/dev/null || :
wait "$bystander" "$routed" 2>/dev/null || :
has 'PIDFILE="${ENGINEX_USB_AUDIO_PIDFILE:-/run/enginex-usb-audio.pid}"' "$USB_AUDIO"
ok 'USB DAC routing: only its own alsaloop is stopped, a reused PID is left alone, PID file under /run'

cmp -s "$ROOT/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$ROOT/rootfs-overlay/usr/local/lib/enginex/libengine-ui-hook.so" ||
    fail 'both libengine-ui-hook.so copies in rootfs-overlay must match'
if command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1 && command -v arm-linux-gnueabihf-strip >/dev/null 2>&1 && command -v arm-linux-gnueabihf-readelf >/dev/null 2>&1; then
    OUT=$TMP/libengine-ui-hook.so sh "$ROOT/tools/ui-mod/build.sh"
    cmp -s "$TMP/libengine-ui-hook.so" "$ROOT/rootfs-overlay/etc/enginex/libengine-ui-hook.so" ||
        fail 'rootfs-overlay libengine-ui-hook.so is out of sync with tools/ui-mod/engine_ui_hook.c'
    OUT=$TMP/libedisksd-hook.so sh "$ROOT/tools/edisksd-hook/build.sh"
    cmp -s "$TMP/libedisksd-hook.so" "$ROOT/rootfs-overlay/etc/enginex/libedisksd-hook.so" ||
        fail 'rootfs-overlay libedisksd-hook.so is out of sync with tools/edisksd-hook/edisksd_hook.c'
    ok 'committed 32-bit hooks in rootfs-overlay match fresh source builds byte-for-byte'
fi

SD_HS=$ROOT/rootfs-overlay/usr/local/bin/enginex-sd-highspeed
[[ -x $SD_HS ]] || fail "missing executable $SD_HS"
# Boot ordering in Gen-1 systemd: runs before edisksd, engine and enginex-storage-discover.
SD_HS_UNIT=$ROOT/rootfs-overlay/etc/systemd/system/enginex-sd-highspeed.service
[[ -f $SD_HS_UNIT ]] || fail "missing $SD_HS_UNIT"
[[ -L $ROOT/rootfs-overlay/etc/systemd/system/multi-user.target.wants/enginex-sd-highspeed.service ]] ||
    fail "enginex-sd-highspeed.service not enabled in multi-user.target.wants"
has 'Before=edisksd.service engine.service enginex-storage-discover.service' "$SD_HS_UNIT"
has 'enginex-sd-highspeed.service' "$ROOT/rootfs-overlay/etc/systemd/system/edisksd.service.d/50-enginex-hook.conf"
has 'enginex-sd-highspeed.service' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
has 'enginex-sd-highspeed.service' "$debloat_root/etc/systemd/system/engine.service.d/override.conf"

sdhs_fixture() {
    sd_root=$TMP/sdhs-case-$count
    rm -rf "$sd_root"
    mkdir -p "$sd_root"/{sys/class/mmc_host,sys/class/block,sys/bus/mmc/devices,dbg,dev,run,ui,dt,bin}
    # eMMC (mmc0: ff0f0000, non-removable + broken-cd)
    mkdir -p "$sd_root/dt/mmc@ff0f0000" "$sd_root/sys/class/mmc_host/mmc0/device" "$sd_root/dbg/mmc0"
    : > "$sd_root/dt/mmc@ff0f0000/non-removable"
    : > "$sd_root/dt/mmc@ff0f0000/broken-cd"
    ln -s "$sd_root/dt/mmc@ff0f0000" "$sd_root/sys/class/mmc_host/mmc0/device/of_node"
    printf '0x4000000f\n' > "$sd_root/dbg/mmc0/caps"
    printf 'timing spec:\t9 (mmc HS200)\n' > "$sd_root/dbg/mmc0/ios"
    # SD slot (mmc1: ff0c0000, cd-gpios)
    mkdir -p "$sd_root/dt/mmc@ff0c0000" "$sd_root/sys/class/mmc_host/mmc1/device" "$sd_root/dbg/mmc1"
    : > "$sd_root/dt/mmc@ff0c0000/cd-gpios"
    ln -s "$sd_root/dt/mmc@ff0c0000" "$sd_root/sys/class/mmc_host/mmc1/device/of_node"
    printf '0x80000001\n' > "$sd_root/dbg/mmc1/caps"
    printf 'timing spec:\t0 (legacy)\n' > "$sd_root/dbg/mmc1/ios"
    # SDIO Wi-Fi (mmc2: ff0d0000, SDIO card)
    mkdir -p "$sd_root/dt/mmc@ff0d0000" "$sd_root/sys/class/mmc_host/mmc2/device" "$sd_root/sys/class/mmc_host/mmc2/mmc2:0001" "$sd_root/dbg/mmc2"
    : > "$sd_root/dt/mmc@ff0d0000/non-removable"
    ln -s "$sd_root/dt/mmc@ff0d0000" "$sd_root/sys/class/mmc_host/mmc2/device/of_node"
    printf 'SDIO\n' > "$sd_root/sys/class/mmc_host/mmc2/mmc2:0001/type"
    printf '0x40000001\n' > "$sd_root/dbg/mmc2/caps"
    printf 'timing spec:\t2 (sd high-speed)\n' > "$sd_root/dbg/mmc2/ios"
    # Inserted SD card + fake raw device (read-only verification)
    mkdir -p "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/block/mmcblk1" "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/power"
    printf 'SD\n' > "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/type"
    printf 'auto\n' > "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/power/control"
    printf '3000\n' > "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/power/autosuspend_delay_ms"
    dd if=/dev/zero of="$sd_root/dev/mmcblk1" bs=4096 count=2 2>/dev/null
    sha256sum "$sd_root/dev/mmcblk1" > "$sd_root/dev/mmcblk1.sha"
    printf 'inmusic,jp07\0rockchip,rk3288\0' > "$sd_root/compatible"
    : > "$sd_root/dmesg.log"
    cat > "$sd_root/bin/dmesg" <<'MOCK'
#!/bin/sh
cat "$SDHS_DMESG"
MOCK
    cat > "$sd_root/bin/curl" <<'MOCK'
#!/bin/sh
printf '%s' "${SDHS_CLOCK_JSON:-{\"clockApi\":true,\"decks\":[]}}"
MOCK
    chmod +x "$sd_root/bin/dmesg" "$sd_root/bin/curl"
}
run_sdhs() {
    PATH="$sd_root/bin:$PATH" \
    ENGINEX_SYS_ROOT="$sd_root/sys" \
    ENGINEX_DEBUGFS_ROOT="$sd_root/dbg" \
    ENGINEX_DEV_ROOT="$sd_root/dev" \
    ENGINEX_RUN_ROOT="$sd_root/run" \
    ENGINEX_UI_DIR="$sd_root/ui" \
    ENGINEX_DT_COMPAT="$sd_root/compatible" \
    ENGINEX_DMESG_CMD="$sd_root/bin/dmesg" \
    ENGINEX_CLOCK_URL="http://127.0.0.1:8080/v1/enginex/clock" \
    ENGINEX_MMC_AUTOSUSPEND_WAIT=0 \
    ENGINEX_MMC_SETTLE_WAIT=0 \
    SDHS_DMESG="$sd_root/dmesg.log" \
    sh "$SD_HS" "$@"
}

# 1. Off by default and 0x4 already clear -> never touches caps.
sdhs_fixture
chmod 0444 "$sd_root/dbg/mmc1/caps"
run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'Off mode changed mmc1 caps'
[[ $(cat "$sd_root/dbg/mmc0/caps") == 0x4000000f && $(cat "$sd_root/dbg/mmc2/caps") == 0x40000001 ]] || fail 'Off mode touched eMMC/SDIO'
[[ $(cat "$sd_root/run/sd-highspeed.state") == off ]] || fail 'Off mode state mismatch'
ok 'enginex-sd-highspeed: Off with 0x4 clear does not write caps'

# 2. On -> sets 0x4 keeping bit 31 and other bits, runs PM cycle (0x80 set then cleared), leaves card intact.
sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
: > "$sd_root/caps.history"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
for a; do
    case $a in if=*)
        dev=${a#if=}
        [ -e "$dev" ] || exit 1
        printf '%s\n' "$dev" >> "$SDHS_READS" ;;
    esac
done
if [ -n "${SDHS_PM_NEW_IOS:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_NEW_IOS" > "$SDHS_IOS"
fi
if [ -n "${SDHS_PM_DMESG_ERR:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_DMESG_ERR" >> "$SDHS_DMESG"
fi
if [ "${SDHS_PM_VANISH:-0}" = 1 ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    rm -rf "$SDHS_CARD" "$SDHS_BLK"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" SDHS_READS="$sd_root/reads.log" \
SDHS_IOS="$sd_root/dbg/mmc1/ios" SDHS_PM_NEW_IOS="$(printf 'timing spec:\t2 (sd high-speed)')" \
    run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 ]] || fail "caps got $(cat "$sd_root/dbg/mmc1/caps"), want 0x80000005"
[[ $(cat "$sd_root/dbg/mmc0/caps") == 0x4000000f && $(cat "$sd_root/dbg/mmc2/caps") == 0x40000001 ]] || fail 'touched eMMC/SDIO caps'
has '0x80000085' "$sd_root/caps.history"
[[ $(wc -l < "$sd_root/reads.log") -ge 2 ]] || fail 'missing wake + post-suspend reads'
sha256sum -c "$sd_root/dev/mmcblk1.sha" >/dev/null || fail 'block device was modified'
[[ $(cat "$sd_root/run/sd-highspeed.state") == active ]] || fail 'On mode state mismatch'
ok 'enginex-sd-highspeed: On sets 0x4 keeping other bits, runs PM re-init read-only, selects SD host only'

# 3. Fallback host selection by cd-gpios when of_node path does not name ff0c0000.
sdhs_fixture
rm "$sd_root/sys/class/mmc_host/mmc1/device/of_node"
mv "$sd_root/dt/mmc@ff0c0000" "$sd_root/dt/mmc-external-sd"
ln -s "$sd_root/dt/mmc-external-sd" "$sd_root/sys/class/mmc_host/mmc1/device/of_node"
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 && $(cat "$sd_root/dbg/mmc0/caps") == 0x4000000f ]] || fail 'cd-gpios fallback missed mmc1'
ok 'enginex-sd-highspeed: cd-gpios fallback picks removable SD slot and skips eMMC/SDIO'

# 4. Revert on dmesg mmc error and on vanished card.
sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if [ -n "${SDHS_PM_DMESG_ERR:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_DMESG_ERR" >> "$SDHS_DMESG"
fi
if [ "${SDHS_PM_VANISH:-0}" = 1 ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    rm -rf "$SDHS_CARD" "$SDHS_BLK"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
if SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" \
   SDHS_PM_DMESG_ERR='mmc1: error -110 whilst initialising SD card' run_sdhs apply 1 2>/dev/null; then
    fail 'apply 1 must fail when dmesg reports mmc error'
fi
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail "did not revert caps after dmesg error: $(cat "$sd_root/dbg/mmc1/caps")"
[[ $(cat "$sd_root/run/sd-highspeed.state") == error ]] || fail 'error state not written after dmesg error'

sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if [ "${SDHS_PM_VANISH:-0}" = 1 ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    rm -rf "$SDHS_CARD" "$SDHS_BLK"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
if SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" \
   SDHS_PM_VANISH=1 SDHS_CARD="$sd_root/sys/bus/mmc/devices/mmc1:aaaa" SDHS_BLK="$sd_root/dev/mmcblk1" \
   run_sdhs apply 1 2>/dev/null; then
    fail 'apply 1 must fail when card vanishes'
fi
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'did not revert caps after card vanished'
ok 'enginex-sd-highspeed: reverts caps to original value on mmc dmesg error or card disappearance'

# 5. Playing guard: when /v1/enginex/clock reports playing:true, sets 0x4 only, no 0x80/reads, sets deferred state.
sdhs_fixture
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
echo "dd should not run while playing" >&2
exit 99
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CLOCK_JSON='{"clockApi":true,"decks":[{"deck":1,"playing":true}]}' run_sdhs apply 1
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 ]] || fail 'playing guard did not set 0x4 in caps'
[[ $(cat "$sd_root/run/sd-highspeed.state") == deferred ]] || fail 'playing guard did not write deferred state'
ok 'enginex-sd-highspeed: playing guard applies 0x4 only and records deferred state'

# 6. Turn Off when 0x4 was set clears 0x4 keeping other bits; non-RK3288 board is skipped.
sdhs_fixture
printf '0x80000005\n' > "$sd_root/dbg/mmc1/caps"
printf 'timing spec:\t2 (sd high-speed)\n' > "$sd_root/dbg/mmc1/ios"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if grep -qx '0x80000081' "$SDHS_HIST" 2>/dev/null; then
    printf 'timing spec:\t0 (legacy)\n' > "$SDHS_IOS"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" SDHS_IOS="$sd_root/dbg/mmc1/ios" \
    run_sdhs apply 0
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'apply 0 did not clear 0x4 preserving bit 31'

sdhs_fixture
printf 'inmusic,jp24\0rockchip,rk3588\0' > "$sd_root/compatible"
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'RK3588 board should not be touched'

sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
: > "$sd_root/ui/safe-mode"
chmod 0444 "$sd_root/dbg/mmc1/caps"
run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'safe-mode boot should not enable 0x4'
ok 'enginex-sd-highspeed: apply 0 clears 0x4, safe-mode boots stock, and non-RK3288 boards are skipped'

# Redundant boot calls in the same boot must fast-exit once settled, while early boot with
# missing host or missing card retries cleanly when host/card enumerates late (P1 #3).
lacks 'RemainAfterExit=' "$SD_HS_UNIT"
sdhs_fixture
run_sdhs boot
rm -rf "$sd_root/sys/class/mmc_host/mmc1"
run_sdhs boot
[[ $(cat "$sd_root/run/sd-highspeed.state") == off && -f $sd_root/run/sd-highspeed.boot-done ]] ||
    fail 'redundant sd-highspeed boot did not keep settled off state'

# Early boot with sd_high_speed=1 and missing card records armed (no boot-done), then late card arrival runs PM cycle.
sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
rm -rf "$sd_root/sys/bus/mmc/devices/mmc1:aaaa" "$sd_root/dev/mmcblk1"
run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 ]] || fail 'no-card early boot did not set 0x4 caps'
[[ $(cat "$sd_root/run/sd-highspeed.state") == armed && ! -e $sd_root/run/sd-highspeed.boot-done ]] ||
    fail 'no-card early boot wrongly marked boot-done instead of armed'
mkdir -p "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/block/mmcblk1" "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/power"
printf 'SD\n' > "$sd_root/sys/bus/mmc/devices/mmc1:aaaa/type"
dd if=/dev/zero of="$sd_root/dev/mmcblk1" bs=4096 count=2 2>/dev/null
: > "$sd_root/caps.history"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if [ -n "${SDHS_PM_NEW_IOS:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_NEW_IOS" > "$SDHS_IOS"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" SDHS_IOS="$sd_root/dbg/mmc1/ios" \
SDHS_PM_NEW_IOS="$(printf 'timing spec:\t2 (sd high-speed)')" run_sdhs boot
has '0x80000085' "$sd_root/caps.history"
[[ $(cat "$sd_root/run/sd-highspeed.state") == active && -f $sd_root/run/sd-highspeed.boot-done ]] ||
    fail 'late SD card retry did not activate high-speed mode'
: > "$sd_root/caps.history"
chmod 0444 "$sd_root/dbg/mmc1/caps"
run_sdhs boot
[[ ! -s $sd_root/caps.history ]] || fail 'settled active state did not fast-exit'

# Early boot with NO mmc_host at all does not record settled state, allowing late host+card udev retry.
sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
mv "$sd_root/sys/class/mmc_host/mmc1" "$sd_root/mmc1.late"
run_sdhs boot
[[ ! -e $sd_root/run/sd-highspeed.state && ! -e $sd_root/run/sd-highspeed.boot-done ]] ||
    fail 'missing mmc_host wrongly marked settled state'
mv "$sd_root/mmc1.late" "$sd_root/sys/class/mmc_host/mmc1"
: > "$sd_root/caps.history"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if [ -n "${SDHS_PM_NEW_IOS:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_NEW_IOS" > "$SDHS_IOS"
fi
exec /bin/dd "$@"
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" SDHS_IOS="$sd_root/dbg/mmc1/ios" \
SDHS_PM_NEW_IOS="$(printf 'timing spec:\t2 (sd high-speed)')" run_sdhs boot
has '0x80000085' "$sd_root/caps.history"
[[ $(cat "$sd_root/run/sd-highspeed.state") == active && -f $sd_root/run/sd-highspeed.boot-done ]] ||
    fail 'late mmc_host retry failed to activate high-speed mode'
# Late card arrival while UI is ready and playing must defer PM re-init cleanly.
sdhs_fixture
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
printf 'ui-ready\n' > "$sd_root/ui/boot-stage"
cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
echo "dd should not run on late udev boot while playing" >&2
exit 99
MOCK
chmod +x "$sd_root/bin/dd"
SDHS_CLOCK_JSON='{"clockApi":true,"decks":[{"deck":1,"playing":true}]}' run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 && $(cat "$sd_root/run/sd-highspeed.state") == deferred ]] ||
    fail 'late boot retry did not defer while deck playing after ui-ready'
ok 'enginex-sd-highspeed: redundant boot fast-exits once settled while late mmc_host/card enumeration retries cleanly'

# engine-ui-guard falls back to RAM when /data cannot record boot state.
sdhs_fixture
mkdir -p "$sd_root/run/guard"
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
printf 'engine-start\n' > "$sd_root/ui/boot-stage"
printf 'ui-ready\n' > "$sd_root/run/guard/boot-stage"
printf '#!/bin/sh\nexit 99\n' > "$sd_root/bin/dd"; chmod +x "$sd_root/bin/dd"
ENGINEX_GUARD_RUN_DIR="$sd_root/run/guard" SDHS_CLOCK_JSON='{"clockApi":true,"decks":[{"deck":1,"playing":true}]}' \
    run_sdhs boot || fail 'RAM ui-ready ignored: SD power cycle attempted during playback'
[[ $(cat "$sd_root/run/sd-highspeed.state") == deferred && -s $sd_root/run/sd-highspeed.deferred ]] ||
    fail 'RAM ui-ready did not defer SD re-init while playing'
sdhs_fixture
mkdir -p "$sd_root/run/guard"
printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
: > "$sd_root/run/guard/safe-mode"
ENGINEX_GUARD_RUN_DIR="$sd_root/run/guard" run_sdhs boot
[[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 && $(cat "$sd_root/run/sd-highspeed.state") == off ]] ||
    fail 'RAM safe-mode did not suppress the SD high-speed preference'
ok 'enginex-sd-highspeed: respect RAM ui-ready and safe-mode when /data cannot save boot state'

# Gen-1 systemd critical path does not block stream-sync/deemixd/Engine on network.target or udev-settle.
lacks 'network.target' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
lacks 'network.target' "$ROOT/rootfs-overlay/etc/systemd/system/enginex-deemixd.service"
grep -Eq '^After=.*enginex-prepare\.service' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service" || fail 'stream-sync missing After=enginex-prepare.service'
lacks 'systemd-udev-settle.service' "$SD_HS_UNIT"
ok 'Gen-1 stream-sync, deemixd and sd-highspeed do not block engine.service on network.target or udev-settle'

# All-model deterministic boot-path matrix: verify every Gen-1, Gen-2, and AZ04 model in the repo's
# authoritative catalogs (az01_packer.MODELS + build-data-bundle.PREFIXES) across sd-highspeed routing/skip,
# engine-ui-guard non-player vs player assignment mounts + SQLite/RGB/MP3 fingerprint lifecycle, and
# (for Gen-1) enginex-suite-exec cold/warm/middle-byte tamper re-extraction.
(
    mm=$TMP/model-matrix
    # Provide all six real assignment targets. A partial tree would exercise the
    # guard's fallback and could let another player's controller satisfy the test.
    mkdir -p "$mm/bin"
    for board in JP07 JP08 JP13 JP14; do
        mkdir -p "$mm/assign/$board"
        printf 'import airAssignments 1.0\nMidiAssignment {\n    objectName: "%s Controller Assignment"\n    Layer {\n        note: 11\n        midiChannel: globalConfig.midiChannel\n    }\n    DeckAssignmentConfig {\n        id: deckConfig\n        midiChannel: 1\n    }\n}\n' "$board" > "$mm/assign/$board/${board}_Controller_Assignments.qml"
    done
    for board in JP07 JP13; do
        printf 'Item { property string p: "/GUI/Decks/Deck/ActiveDeck" }\n' > "$mm/assign/$board/${board}_Display_Assignments.qml"
    done
    cat > "$mm/bin/mount" <<'MOCK'
#!/bin/sh
echo "mount $*" >> "$MM_LOG"; echo "$3" >> "$MM_LOG.bound"
MOCK
    cat > "$mm/bin/umount" <<'MOCK'
#!/bin/sh
echo "umount $*" >> "$MM_LOG"; grep -vxF "$1" "$MM_LOG.bound" > "$MM_LOG.tmp" 2>/dev/null || :; mv "$MM_LOG.tmp" "$MM_LOG.bound"
MOCK
    cat > "$mm/bin/mountpoint" <<'MOCK'
#!/bin/sh
grep -qxF "$2" "$MM_LOG.bound" 2>/dev/null
MOCK
    chmod +x "$mm/bin/mount" "$mm/bin/umount" "$mm/bin/mountpoint"
    printf '{\n  "Player": {\n    "string": "2",\n    "type": 4\n  }\n}\n' > "$mm/planck.json"

    cat > "$mm/cases.txt" <<'EOF'
gen1|SC5000|JP07|inmusic,jp07|rk3288|player
gen1|SC5000M|JP08|inmusic,jp08|rk3288|player
gen1|PRIMEGO|JP11|inmusic,jp11|rk3288|nonplayer
gen1|SC6000|JP13|inmusic,jp13|rk3288|player
gen1|SC6000M|JP14|inmusic,jp14|rk3288|player
gen1|PRIME4|JC11|inmusic,jc11|rk3288|nonplayer
gen1|PRIME2|JC16|inmusic,jc16|rk3288|nonplayer
gen1|MIXSTREAMPRO|NH08|inmusic,nh08|rk3288|nonplayer
gen2|SCLIVE4|JP21|inmusic,jp21|rk3288|nonplayer
gen2|SCLIVE2|JP20|inmusic,jp20|rk3288|nonplayer
gen2|PRIME4PLUS|JC11S|inmusic,jc11s|rk3288|nonplayer
gen2|PRIMEGOPLUS|JP11S|inmusic,jp11s|rk3288|nonplayer
gen2|MIXSTREAMPROPLUS|NH08S|inmusic,nh08s|rk3288|nonplayer
gen2|MIXSTREAMPROGO|NH10|inmusic,nh10|rk3288|nonplayer
gen2|PRIME4G2|JP24|inmusic,jp24|rk3588|nonplayer
gen2|SYSTEMONE|RMZ2|inmusic,rmz2|rk3588|nonplayer
EOF
    python3 -I - "$ROOT" "$mm/cases.txt" <<'PY' || fail 'model matrix drifted from authoritative repo catalog'
import importlib.util, sys
from pathlib import Path
repo, cases_path = Path(sys.argv[1]), Path(sys.argv[2])
def load_mod(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod
az = load_mod('az01_packer', repo / 'tools/az01-packer/az01_packer.py')
bdb = load_mod('build_data_bundle', repo / 'tools/az01-packer/build-data-bundle.py')
rows = [line.split('|') for line in cases_path.read_text().splitlines() if line.strip()]
g1 = {c: (code, name.replace(' ', '')) for gen, name, code, c, _, _ in rows if gen == 'gen1'}
assert {k: (v[0], v[1].replace(' ', '')) for k, v in az.MODELS.items()} == g1, (az.MODELS, g1)
g2 = {m: (code, soc) for gen, m, code, _, soc, _ in rows if gen == 'gen2'}
assert set(g2) == set(bdb.PREFIXES), (set(g2), set(bdb.PREFIXES))
for m, (code, soc) in g2.items():
    assert bdb.MODEL_NAMES[m].endswith('-' + code), (m, code, bdb.MODEL_NAMES[m])
    assert soc == ('rk3588' if m in bdb.AZ04 else 'rk3288'), (m, soc)
PY

    python3 - "$mm/a1.gz" "$mm/a2.gz" <<'PY'
import sys, zlib
def gz_member(raw: bytes) -> bytes:
    c = zlib.compressobj(level=0, wbits=16 + zlib.MAX_WBITS)
    return c.compress(raw) + c.flush()
head = gz_member(b"#!/bin/sh\n# " + b"H" * 5000 + b"\n")
tail = gz_member(b"# " + b"T" * 5000 + b"\n")
open(sys.argv[1], "wb").write(head + gz_member(b'echo m-v1 "$@"\n') + tail)
open(sys.argv[2], "wb").write(head + gz_member(b'echo m-v2 "$@"\n') + tail)
PY

    model_count=0
    while IFS='|' read -r gen model code compat soc role_kind; do
        [[ -n $model ]] || continue
        model_count=$((model_count + 1))

        # 1. enginex-sd-highspeed boot behavior across all 16 models.
        sdhs_fixture
        printf '%s\0rockchip,%s\0' "$compat" "$soc" > "$sd_root/compatible"
        if [[ $soc == rk3588 ]]; then
            printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
            chmod 0444 "$sd_root/dbg/mmc1/caps"
            run_sdhs boot
            [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 && $(cat "$sd_root/run/sd-highspeed.state") == skip && -f $sd_root/run/sd-highspeed.boot-done ]] ||
                fail "model $model ($code): RK3588 sd-highspeed did not skip cleanly"
            run_sdhs boot
            [[ $(cat "$sd_root/run/sd-highspeed.state") == skip ]] || fail "model $model ($code): repeat RK3588 boot failed"
        else
            run_sdhs boot
            [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 && $(cat "$sd_root/run/sd-highspeed.state") == off && -f $sd_root/run/sd-highspeed.boot-done ]] ||
                fail "model $model ($code): RK3288 off boot mismatch"
            rm -rf "$sd_root/run"/*
            printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
            cat > "$sd_root/bin/dd" <<'MOCK'
#!/bin/sh
cat "$SDHS_CAP" >> "$SDHS_HIST"
if [ -n "${SDHS_PM_NEW_IOS:-}" ] && grep -qx '0x80000085' "$SDHS_HIST" 2>/dev/null; then
    printf '%s\n' "$SDHS_PM_NEW_IOS" > "$SDHS_IOS"
fi
exec /bin/dd "$@"
MOCK
            chmod +x "$sd_root/bin/dd"
            SDHS_CAP="$sd_root/dbg/mmc1/caps" SDHS_HIST="$sd_root/caps.history" SDHS_IOS="$sd_root/dbg/mmc1/ios" \
            SDHS_PM_NEW_IOS="$(printf 'timing spec:\t2 (sd high-speed)')" run_sdhs boot
            [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000005 && $(cat "$sd_root/run/sd-highspeed.state") == active && -f $sd_root/run/sd-highspeed.boot-done ]] ||
                fail "model $model ($code): RK3288 high-speed activation failed"
            : > "$sd_root/caps.history"; chmod 0444 "$sd_root/dbg/mmc1/caps"
            run_sdhs boot
            [[ ! -s $sd_root/caps.history ]] || fail "model $model ($code): settled active boot did not fast-exit"
        fi

        # 2. engine-ui-guard pre: role/assignment handling + DB/RGB/MP3 fingerprint fast-skip & invalidation.
        mc=$mm/case-$code
        db2="$mc/engine/Engine Library/Database2"
        mkdir -p "$mc/ui" "$db2/OverviewData/u1" "$mc/run" "$mc/state" "$mc/patched"
        printf '%s\n' "$code" > "$mc/pcode"
        printf 'four_deck_waveform=1\nfour_deck_role=12\n' > "$mc/ui/settings.conf"
        python3 -c 'import sys; hdr=bytearray(100); hdr[:16]=b"SQLite format 3\x00"; open(sys.argv[1],"wb").write(hdr)' "$db2/m.db"
        printf 'v1\n' > "$db2/.enginex-mp3-grid-stamp"
        printf '{"uuid":"u1","mdb_size":100,"mdb_mod_time":0,"files":{}}\n' > "$db2/.rb-bridge-rgb-verified"
        printf '0123456789abcdef' > "$db2/OverviewData/u1/1.rgb"
        touch -d '2026-01-01 00:00:00Z' "$db2/m.db" "$db2/OverviewData/u1/1.rgb"
        touch -d '2026-01-02 00:00:00Z' "$db2/.rb-bridge-rgb-verified"
        printf '#!/bin/sh\necho "$*" >> "%s/rb.log"\n' "$mc" > "$mc/rb-stub"
        printf '#!/bin/sh\necho "$*" >> "%s/gd.log"\n' "$mc" > "$mc/gd-stub"
        chmod +x "$mc/rb-stub" "$mc/gd-stub"
        : > "$mc/guard.log"; rm -f "$mc/guard.log.bound"
        run_mm_guard() {
            MM_LOG=$mc/guard.log \
            ENGINEX_PRODUCT_CODE_FILE=$mc/pcode ENGINEX_UI_DIR=$mc/ui ENGINEX_PRIMARY_UI_DIR=$mc/ui ENGINEX_LEGACY_UI_DIR=$mc/ui \
            ENGINEX_ENGINE_DATA_DIR=$mc/engine ENGINEX_GUARD_PRE_MARK=$mc/pre-mark ENGINEX_GUARD_RUN_DIR=$mc/run \
            ENGINEX_STATE_DIR=$mc/state ENGINEX_PLANCK_STATE=$mm/planck.json ENGINEX_STREAMING_ACCOUNTS=$mc/accounts.json \
            ENGINEX_ASSIGNMENT_DIR=$mm/assign ENGINEX_ASSIGNMENT_PATCHED=$mc/patched \
            ENGINEX_RB_BRIDGE=$mc/rb-stub ENGINEX_ENGINE_GUARDIAN=$mc/gd-stub \
            PATH=$mm/bin:$PATH sh "$GUARD" pre
        }
        run_mm_guard
        [[ $(cat "$mc/patched/role") == 12 ]] || fail "model $model ($code): did not record role=12"
        if [[ $role_kind == player ]]; then
            case $code in
                JP07|JP08) display=JP07 ;;
                JP13|JP14) display=JP13 ;;
                *) fail "player $model ($code): no expected display assignment" ;;
            esac
            [[ $(grep -c '^mount --bind ' "$mc/guard.log") == 2 ]] ||
                fail "player $model ($code): expected exactly one controller and one display bind"
            for qml in "$mm/assign/$code/${code}_Controller_Assignments.qml" "$mm/assign/$display/${display}_Display_Assignments.qml"; do
                patched=$mc/patched/${qml##*/}
                grep -Fxq "mount --bind $patched $qml" "$mc/guard.log" ||
                    fail "player $model ($code): wrong assignment bind for $qml"
                has 'EngineX #49: 4-deck role 12' "$patched"
            done
        else
            [[ $role_kind == nonplayer ]] || fail "model $model ($code): unknown assignment role $role_kind"
            if grep -q '^mount --bind ' "$mc/guard.log"; then fail "non-player $model ($code): bound player assignment QML"; fi
        fi
        cp "$mc/guard.log" "$mc/cold-binds.log"
        [[ -s $mc/rb.log && -s $mc/gd.log && -s $mc/ui/.rgb-prune-fp && -s $mc/ui/.mp3-guard-fp ]] ||
            fail "model $model ($code): initial run did not run tools and write bound fingerprints"
        : > "$mc/rb.log"; : > "$mc/gd.log"
        run_mm_guard
        [[ ! -s $mc/rb.log && ! -s $mc/gd.log ]] || fail "model $model ($code): warm run did not fast-skip"
        cmp -s "$mc/cold-binds.log" "$mc/guard.log" || fail "model $model ($code): warm run changed assignment mounts"
        python3 -c 'import sys; b=bytearray(open(sys.argv[1],"rb").read()); b[24]=7; open(sys.argv[1],"wb").write(b)' "$db2/m.db"
        touch -d '2025-01-01 00:00:00Z' "$db2/m.db"
        run_mm_guard
        [[ -s $mc/rb.log && -s $mc/gd.log ]] || fail "model $model ($code): mutated older-mtime m.db did not re-trigger"

        # 3. Gen-1 suite unpack / warm skip / middle-byte tamper check per Gen-1 model.
        if [[ $gen == gen1 ]]; then
            ms=$mc/share mb=$mc/suite-bin
            mkdir -p "$ms" "$mb"
            cp "$mm/a1.gz" "$ms/enginex-suite.gz"
            [[ $(ENGINEX_SUITE_SHARE=$ms ENGINEX_SUITE_DIR=$mb sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" "$code") == "m-v1 $code" ]] ||
                fail "model $model ($code): suite cold unpack failed"
            id1=$(cat "$mb/enginex-suite.id")
            [[ $(ENGINEX_SUITE_SHARE=$ms ENGINEX_SUITE_DIR=$mb sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" "$code") == "m-v1 $code" ]] ||
                fail "model $model ($code): suite warm skip failed"
            cp "$mm/a2.gz" "$ms/enginex-suite.gz"
            touch -d '2025-12-31 00:00:00Z' "$ms/enginex-suite.gz"
            [[ $(ENGINEX_SUITE_SHARE=$ms ENGINEX_SUITE_DIR=$mb sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" "$code") == "m-v2 $code" ]] ||
                fail "model $model ($code): suite middle-byte tamper re-unpack failed"
            [[ $(cat "$mb/enginex-suite.id") != "$id1" ]] || fail "model $model ($code): suite.id did not rotate"
        fi
    done < "$mm/cases.txt"
    [[ $model_count -eq 16 ]] || fail "expected 16 models in matrix, ran $model_count"
)
ok 'all-model deterministic boot matrix passed across all 16 Gen-1, Gen-2, and AZ04 models'

[[ -L $ROOT/rootfs-overlay/etc/systemd/system/multi-user.target.wants/stream-sync.service ]] ||
    fail 'stream-sync.service must be enabled in multi-user.target.wants'
[[ ! -e $ROOT/rootfs-overlay/etc/systemd/system/multi-user.target.wants/rb-bridge.service ]] ||
    fail 'rb-bridge.service must not be enabled as a separate daemon (now inside stream-sync)'
[[ ! -e $ROOT/rootfs-overlay/etc/systemd/system/multi-user.target.wants/enginex-deemixd.service ]] ||
    fail 'enginex-deemixd.service must not be enabled as a separate daemon (now inside stream-sync)'
has 'Environment=GOMEMLIMIT=48MiB' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
has 'Environment=GOGC=50' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
has 'EnvironmentFile=-/data/enginex/cloud.env' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
lacks 'enginex-deemixd.service' "$ROOT/rootfs-overlay/etc/systemd/system/stream-sync.service"
ok '3-in-1 stream-sync systemd unit enables memory limits and CPU 2 isolation without separate rb-bridge/deemixd daemons'

# Round 3 P1 #3: ENOSPC safe-mode marker in ENGINEX_GUARD_RUN_DIR/safe-mode (without $UI/safe-mode)
# must gate enginex-perf-tune, enginex-sd-highspeed, and enginex-debloat --apply-runtime.
(
    sm=$TMP/enospc-safe-mode
    mkdir -p "$sm/ui" "$sm/guard-run" "$sm/sys/devices/system/cpu/cpu0/cpufreq" "$sm/sys/class/devfreq/ffa30000.gpu" "$sm/proc/sys/vm" "$sm/bin"
    : > "$sm/guard-run/safe-mode"
    printf 'powersave\n' > "$sm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"
    printf '600000\n' > "$sm/sys/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
    printf 'performance\n' > "$sm/sys/class/devfreq/ffa30000.gpu/governor"
    printf '100000000 300000000 600000000\n' > "$sm/sys/class/devfreq/ffa30000.gpu/available_frequencies"
    printf '600000000\n' > "$sm/sys/class/devfreq/ffa30000.gpu/min_freq"
    printf '60\n' > "$sm/proc/sys/vm/swappiness"
    ENGINEX_SYS_ROOT=$sm/sys ENGINEX_PROC_ROOT=$sm/proc \
    ENGINEX_UI_DIR=$sm/ui ENGINEX_PRIMARY_UI_DIR=$sm/ui ENGINEX_LEGACY_UI_DIR=$sm/legacy \
    ENGINEX_GUARD_RUN_DIR=$sm/guard-run \
    ENGINEX_POWER_STATE_FILE=$sm/power-state \
        sh "$PERF" > "$sm/perf.out" 2>&1
    [[ $(cat "$sm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor") == powersave ]] || fail 'perf-tune overrode CPU governor during ENOSPC safe-mode'
    [[ $(cat "$sm/sys/devices/system/cpu/cpu0/cpufreq/scaling_min_freq") == 600000 ]] || fail 'perf-tune overrode CPU min_freq during ENOSPC safe-mode'
    [[ $(cat "$sm/sys/class/devfreq/ffa30000.gpu/min_freq") == 600000000 ]] || fail 'perf-tune overrode GPU min_freq during ENOSPC safe-mode'
    [[ $(cat "$sm/proc/sys/vm/swappiness") == 60 ]] || fail 'perf-tune overrode vm.swappiness during ENOSPC safe-mode'

    sdhs_fixture
    printf 'sd_high_speed=1\n' > "$sd_root/ui/settings.conf"
    mkdir -p "$sd_root/guard-run"
    : > "$sd_root/guard-run/safe-mode"
    chmod 0444 "$sd_root/dbg/mmc1/caps"
    ENGINEX_GUARD_RUN_DIR="$sd_root/guard-run" run_sdhs boot
    [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 ]] || fail 'sd-highspeed enabled 0x4 during ENOSPC safe-mode'

    printf '#!/bin/sh\necho "rfkill $*" >> "%s/debloat.log"\n' "$sm" > "$sm/bin/rfkill"
    printf '#!/bin/sh\necho "eth $*" >> "%s/debloat.log"\n' "$sm" > "$sm/bin/az01-ethernet-speed"
    chmod +x "$sm/bin/rfkill" "$sm/bin/az01-ethernet-speed"
    : > "$sm/debloat.log"
    PATH="$sm/bin:$PATH" ENGINEX_UI_DIR=$sm/ui ENGINEX_PRIMARY_UI_DIR=$sm/ui ENGINEX_LEGACY_UI_DIR=$sm/legacy \
    ENGINEX_GUARD_RUN_DIR=$sm/guard-run \
        sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --apply-runtime
    [[ $(cat "$sm/debloat.log") == 'rfkill unblock wifi' ]] ||
        fail "debloat --apply-runtime did not stop in ENOSPC safe-mode: $(cat "$sm/debloat.log")"
)
ok 'ENOSPC safe-mode marker (ENGINEX_GUARD_RUN_DIR/safe-mode) gates perf-tune, sd-highspeed, and debloat --apply-runtime'

# Boot-speed contracts (hardened, zero-power-spike, zero-ordering-risk):
# persistent XDG_CACHE_HOME (without DefaultDependencies=no), crash/mismatch cache & .pack.bin purge,
# and board-scoped assignment binds (JP08 shares JP07 display).
(
    bs=$TMP/boot-speed-checks
    mkdir -p "$bs/etc"
    sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --root "$bs"
    has 'Environment=XDG_CACHE_HOME=/data/enginex/cache/engine' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
    has 'ExecStartPre=-/bin/mkdir -p -m 0700 /data/enginex/cache/engine' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
    lacks 'DefaultDependencies=no' "$ROOT/rootfs-overlay/etc/systemd/system/engine.service.d/override.conf"
    has 'Environment=XDG_CACHE_HOME=/data/enginex/cache/engine' "$bs/etc/systemd/system/engine.service.d/override.conf"
    lacks 'DefaultDependencies=no' "$bs/etc/systemd/system/engine.service.d/override.conf"
    # JP08 (SC5000M) must bind JP08 controller + shared JP07 display without touching JP13/JP14.
    mkdir -p "$bs/assign/JP07" "$bs/assign/JP08" "$bs/assign/JP13" "$bs/bin" "$bs/data/ui/packs/en" "$bs/data/cache/engine" "$bs/engine" "$bs/run" "$bs/state" "$bs/patched"
    printf 'import airAssignments 1.0\nMidiAssignment {\n    DeckAssignmentConfig {\n        id: deckConfig\n    }\n}\n' > "$bs/assign/JP08/JP08_Controller_Assignments.qml"
    printf 'Item { property string p: "/GUI/Decks/Deck/ActiveDeck" }\n' > "$bs/assign/JP07/JP07_Display_Assignments.qml"
    printf 'import airAssignments 1.0\nMidiAssignment {\n    DeckAssignmentConfig {\n        id: deckConfig\n    }\n}\n' > "$bs/assign/JP13/JP13_Controller_Assignments.qml"
    printf 'JP08\n' > "$bs/pcode"
    printf 'four_deck_waveform=1\nfour_deck_role=13\n' > "$bs/data/ui/settings.conf"
    printf 'pack-ok\n' > "$bs/data/ui/.pack-id"
    mkdir -p "$bs/data/ui/qml-cache"
    printf 'pack-ok\n' > "$bs/data/ui/qml-cache/.warm"
    printf 'XPK1' > "$bs/data/ui/packs/en/.pack.bin"
    printf 'orphan' > "$bs/data/ui/packs/en/.pack.bin.tmp.12345"
    printf 'shader' > "$bs/data/cache/engine/s.bin"
    cat > "$bs/bin/mount" <<'MOCK'
#!/bin/sh
echo "mount $*" >> "$BS_LOG"; echo "$3" >> "$BS_LOG.bound"
MOCK
    cat > "$bs/bin/umount" <<'MOCK'
#!/bin/sh
echo "umount $*" >> "$BS_LOG"
MOCK
    cat > "$bs/bin/mountpoint" <<'MOCK'
#!/bin/sh
grep -qxF "$2" "$BS_LOG.bound" 2>/dev/null
MOCK
    chmod +x "$bs/bin/mount" "$bs/bin/umount" "$bs/bin/mountpoint"
    : > "$bs/mount.log"
    run_bs_guard() {
        BS_LOG=$bs/mount.log ENGINEX_PRODUCT_CODE_FILE=$bs/pcode ENGINEX_UI_DIR=$bs/data/ui ENGINEX_PRIMARY_UI_DIR=$bs/data/ui \
            ENGINEX_LEGACY_UI_DIR=$bs/data/ui ENGINEX_ENGINE_DATA_DIR=$bs/engine ENGINEX_GUARD_PRE_MARK=$bs/pre-mark \
            ENGINEX_GUARD_RUN_DIR=$bs/run ENGINEX_STATE_DIR=$bs/state ENGINEX_STREAMING_ACCOUNTS=$bs/accounts.json \
            ENGINEX_ASSIGNMENT_DIR=$bs/assign ENGINEX_ASSIGNMENT_PATCHED=$bs/patched \
            ENGINEX_RB_BRIDGE=/bin/true ENGINEX_ENGINE_GUARDIAN=/bin/true PATH=$bs/bin:$PATH sh "$GUARD" "$@"
    }
    SERVICE_RESULT=success run_bs_guard stop
    run_bs_guard pre
    grep -q 'JP08_Controller_Assignments.qml' "$bs/mount.log" || fail 'JP08 did not bind JP08_Controller_Assignments.qml'
    grep -q 'JP07_Display_Assignments.qml' "$bs/mount.log" || fail 'JP08 did not bind shared JP07_Display_Assignments.qml'
    ! grep -q 'JP13_Controller_Assignments.qml' "$bs/mount.log" || fail 'JP08 unnecessarily bound JP13_Controller_Assignments.qml'
    [[ -f $bs/data/ui/packs/en/.pack.bin && ! -e $bs/data/ui/packs/en/.pack.bin.tmp.12345 && -f $bs/data/cache/engine/s.bin ]] ||
        fail 'clean warm boot must preserve .pack.bin and XDG_CACHE_HOME while reaping stale .pack.bin.tmp.*'
    # Crash must purge .pack.bin and persistent XDG_CACHE_HOME contents and recreate the cache dir cleanly.
    SERVICE_RESULT=signal run_bs_guard stop
    run_bs_guard pre
    [[ ! -e $bs/data/ui/packs/en/.pack.bin && ! -e $bs/data/cache/engine/s.bin && -d $bs/data/cache/engine ]] ||
        fail 'crash start must purge .pack.bin and XDG_CACHE_HOME and recreate cache dir'
    # Legacy $UI fallback must still derive engine_cache from primary_ui and purge/recreate it.
    mkdir -p "$bs/legacy-ui" "$bs/data/cache/engine"
    printf 'shader2' > "$bs/data/cache/engine/s2.bin"
    : > "$bs/legacy-ui/last-crash"
    ENGINEX_PRIMARY_UI_DIR=$bs/data/missing/ui ENGINEX_LEGACY_UI_DIR=$bs/legacy-ui ENGINEX_ENGINE_DATA_DIR=$bs/engine \
        ENGINEX_GUARD_PRE_MARK=$bs/pre-mark-leg ENGINEX_GUARD_RUN_DIR=$bs/run ENGINEX_STATE_DIR=$bs/state \
        ENGINEX_STREAMING_ACCOUNTS=$bs/accounts.json ENGINEX_ASSIGNMENT_DIR=$bs/assign ENGINEX_ASSIGNMENT_PATCHED=$bs/patched \
        ENGINEX_RB_BRIDGE=/bin/true ENGINEX_ENGINE_GUARDIAN=/bin/true ENGINEX_ENGINE_CACHE_DIR=$bs/data/cache/engine \
        sh "$GUARD" pre
    [[ ! -e $bs/data/cache/engine/s2.bin && -d $bs/data/cache/engine ]] ||
        fail 'legacy UI fallback must still purge and recreate engine cache'
)
ok 'boot-speed contracts: persistent XDG_CACHE_HOME (stock ordering), crash/mismatch cache+.pack.bin purge, board-scoped assignment binds'

# F6 regression: enginex-suite-exec owns the suite-bin marker (including /data-full RAM fallback),
# and engine-ui-guard honors the marker without pointing at a stale /data binary.
(
    f6=$TMP/f6-suite
    mkdir -p "$f6/share" "$f6/data-bin" "$f6/ram-bin" "$f6/run" "$f6/bin" "$f6/ui" "$f6/engine/Engine Library/Database2/OverviewData" "$f6/state" "$f6/assign" "$f6/patched"
    : > "$f6/engine/Engine Library/Database2/m.db"
    # Install a stale binary on /data that must NOT be executed when /data is full.
    printf '#!/bin/sh\necho "STALE-DATA $*" >> "%s"\n' "$f6/invoked.log" > "$f6/data-bin/enginex-suite"
    chmod +x "$f6/data-bin/enginex-suite"
    printf 'old-id\n' > "$f6/data-bin/enginex-suite.id"
    # Fresh suite archive in share logs RAM-NEW when executed.
    printf '#!/bin/sh\necho "FRESH-SUITE $*" >> "%s"\n' "$f6/invoked.log" | gzip -c > "$f6/share/enginex-suite.gz"
    # Simulate /data out-of-space on write under data-bin (gzip fails when writing inside data-bin).
    real_gzip=$(command -v gzip)
    cat > "$f6/bin/gzip" <<SH
#!/bin/sh
case \$PWD in "$f6/data-bin"*) exit 1 ;; esac
for arg in "\$@"; do :; done
if [ -e "$f6/data-bin/.unpack.lock" ] && [ ! -e "$f6/ram-bin/.no-room" ]; then
    exit 1
fi
exec $real_gzip "\$@"
SH
    chmod +x "$f6/bin/gzip"
    # 1. /data full -> enginex-suite-exec falls back to RAM and writes RAM path to ENGINEX_SUITE_BIN_MARKER.
    PATH=$f6/bin:$PATH ENGINEX_SUITE_SHARE=$f6/share ENGINEX_SUITE_DIR=$f6/data-bin \
        ENGINEX_SUITE_RAM_DIR=$f6/ram-bin ENGINEX_SUITE_BIN_MARKER=$f6/run/suite-bin \
        sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" probe 2>/dev/null
    [[ $(cat "$f6/run/suite-bin") == "$f6/ram-bin/enginex-suite" ]] ||
        fail "suite-bin marker did not record RAM fallback path: $(cat "$f6/run/suite-bin" 2>/dev/null)"
    # 2. engine-ui-guard pre invokes the RAM binary via marker and never runs stale /data binary.
    : > "$f6/invoked.log"
    env -u ENGINEX_RB_BRIDGE -u ENGINEX_ENGINE_GUARDIAN \
        ENGINEX_UI_DIR=$f6/ui ENGINEX_PRIMARY_UI_DIR=$f6/ui ENGINEX_LEGACY_UI_DIR=$f6/ui \
        ENGINEX_ENGINE_DATA_DIR=$f6/engine ENGINEX_GUARD_PRE_MARK=$f6/pre-mark \
        ENGINEX_GUARD_RUN_DIR=$f6/run ENGINEX_STATE_DIR=$f6/state ENGINEX_STREAMING_ACCOUNTS=$f6/accounts.json \
        ENGINEX_ASSIGNMENT_DIR=$f6/assign ENGINEX_ASSIGNMENT_PATCHED=$f6/patched \
        ENGINEX_SUITE_DIR=$f6/data-bin ENGINEX_SUITE_RAM_DIR=$f6/ram-bin \
        ENGINEX_SUITE_BIN_MARKER=$f6/run/suite-bin \
        sh "$GUARD" pre
    grep -q 'FRESH-SUITE rb-bridge' "$f6/invoked.log" || fail "guard pre did not use RAM suite marker for rb-bridge: $(cat "$f6/invoked.log")"
    grep -q 'FRESH-SUITE engine-guardian' "$f6/invoked.log" || fail "guard pre did not use RAM suite marker for engine-guardian: $(cat "$f6/invoked.log")"
    ! grep -q 'STALE-DATA' "$f6/invoked.log" || fail "guard pre executed stale /data suite binary during RAM fallback"
    # 3. Normal /data unpack (with room) updates marker to /data path.
    rm -rf "$f6/ram-bin" "$f6/run/suite-bin"
    ENGINEX_SUITE_SHARE=$f6/share ENGINEX_SUITE_DIR=$f6/data-bin \
        ENGINEX_SUITE_RAM_DIR=$f6/ram-bin ENGINEX_SUITE_BIN_MARKER=$f6/run/suite-bin \
        sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec" probe2
    [[ $(cat "$f6/run/suite-bin") == "$f6/data-bin/enginex-suite" ]] ||
        fail "suite-bin marker did not record /data path on normal unpack"
)
ok 'enginex-suite-exec atomically records verified suite-bin marker (including /data-full RAM fallback) and guard honors it'

# ---- Boot Phase 2B: within-boot suite verification cache, warm-boot fork trims, background priorities ----
# enginex-suite-exec: stream-sync, rb-bridge, deemixd and engine-guardian start together; the full SHA-256 of the
# read-only archive is computed once per boot (tmpfs cache keyed on the archive's identity, taken under a lock).
(
    vc=$TMP/suite-verify exe=$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec
    mkdir -p "$vc/share" "$vc/tools" "$vc/data-bin" "$vc/ram-bin" "$vc/run"
    printf '#!/bin/sh\necho vc-v1 "$@"\n' | gzip -nc > "$vc/share/enginex-suite.gz"
    real_sha=$(command -v sha256sum)
    cat > "$vc/tools/sha256sum" <<SH
#!/bin/sh
printf 'hash\n' >> "$vc/sha.calls"
sleep 0.3
exec $real_sha "\$@"
SH
    chmod +x "$vc/tools/sha256sum"
    calls() { if [[ -f $vc/sha.calls ]]; then wc -l < "$vc/sha.calls"; else echo 0; fi; }
    run_vc() { PATH=$vc/tools:$PATH ENGINEX_SUITE_SHARE=$vc/share ENGINEX_SUITE_DIR=$vc/data-bin ENGINEX_SUITE_RAM_DIR=$vc/ram-bin \
        ENGINEX_SUITE_VERIFY_DIR=${VC_VERIFY_DIR:-$vc/run} ENGINEX_SUITE_BIN_MARKER=$vc/marker sh "$exe" "$@"; }
    want=$(sha256sum < "$vc/share/enginex-suite.gz" | cut -d' ' -f1)
    # Four services at the same moment on a cold tmpfs: one hash of the whole archive, four correct starts.
    for n in 1 2 3 4; do run_vc "s$n" > "$vc/out$n" 2> "$vc/err$n" & done
    wait
    for n in 1 2 3 4; do
        [[ $(cat "$vc/out$n") == "vc-v1 s$n" && ! -s $vc/err$n ]] || fail "concurrent suite start $n failed: $(cat "$vc/out$n" "$vc/err$n")"
    done
    [[ $(calls) == 1 ]] || fail "four concurrent enginex-suite-exec starts hashed the archive $(calls) times, not once"
    [[ $(awk '{ print $NF }' "$vc/run/suite-verified") == "$want" ]] || fail 'the verified-archive cache does not hold the archive full SHA-256'
    [[ $(cat "$vc/data-bin/enginex-suite.id") == "$want" ]] || fail 'the suite id on /data is not the full archive SHA-256'
    run_vc again > "$vc/out" && [[ $(cat "$vc/out") == 'vc-v1 again' && $(calls) == 1 ]] || fail 'a later start in the same boot hashed the archive again'
    # The archive changes (same size, same mtime, other bytes): the cached digest must not be used for it.
    printf '#!/bin/sh\necho vc-v2 "$@"\n' | gzip -nc > "$vc/share/new.gz"
    [[ $(stat -c %s "$vc/share/new.gz") == $(stat -c %s "$vc/share/enginex-suite.gz") ]] || fail 'fixture: replacement archive must have the same size'
    touch -r "$vc/share/enginex-suite.gz" "$vc/share/new.gz"
    mv -f "$vc/share/new.gz" "$vc/share/enginex-suite.gz"
    [[ $(run_vc changed) == 'vc-v2 changed' && $(calls) == 2 ]] || fail 'a replaced archive was started with the cached digest of the old one'
    [[ $(awk '{ print $NF }' "$vc/run/suite-verified") == $(sha256sum < "$vc/share/enginex-suite.gz" | cut -d' ' -f1) ]] || fail 'the cache was not renewed for the replaced archive'
    # The same bytes rewritten in place with the mtime put back (only the ctime moves) are hashed again too.
    cp "$vc/share/enginex-suite.gz" "$vc/share/copy.gz"
    touch -r "$vc/share/enginex-suite.gz" "$vc/share/copy.gz"
    cat "$vc/share/copy.gz" > "$vc/share/enginex-suite.gz"; touch -r "$vc/share/copy.gz" "$vc/share/enginex-suite.gz"
    [[ $(run_vc inplace) == 'vc-v2 inplace' && $(calls) == 3 ]] || fail 'an archive rewritten in place kept the old cached digest'
    # A cache line for another identity is ignored, and nothing on /data is trusted instead of the archive.
    printf 'x:y:z:a:b %s\n' "$(printf 'a%.0s' $(seq 64))" > "$vc/run/suite-verified"
    printf '#!/bin/sh\necho planted "$@"\n' > "$vc/data-bin/enginex-suite"
    printf '%s\n' "$(printf 'a%.0s' $(seq 64))" > "$vc/data-bin/enginex-suite.id"
    [[ $(run_vc foreign) == 'vc-v2 foreign' && $(calls) == 4 ]] || fail 'a cache line of another archive, or a planted /data id, was trusted'
    # No usable tmpfs (a file where the directory should be): every start hashes, as before.
    : > "$vc/not-a-dir"
    VC_VERIFY_DIR=$vc/not-a-dir run_vc a > /dev/null; VC_VERIFY_DIR=$vc/not-a-dir run_vc b > /dev/null
    [[ $(calls) == 6 ]] || fail 'without a writable tmpfs each start must hash the archive itself'
    # /data takes no more data and three services start at once: one hash, one start from memory each, one notice.
    rm -rf "$vc/data-bin" "$vc/run" "$vc/ram-bin" "$vc/sha.calls"; mkdir -p "$vc/data-bin" "$vc/run"
    real_gzip=$(command -v gzip)
    cat > "$vc/tools/gzip" <<SH
#!/bin/sh
case \$(readlink /proc/\$\$/fd/1) in "$vc/data-bin"/*) echo 'gzip: write error: No space left on device' >&2; exit 1 ;; esac
exec $real_gzip "\$@"
SH
    chmod +x "$vc/tools/gzip"
    for n in 1 2 3; do run_vc "m$n" > "$vc/out$n" 2> "$vc/err$n" & done
    wait
    for n in 1 2 3; do [[ $(cat "$vc/out$n") == "vc-v2 m$n" ]] || fail "RAM-fallback start $n: $(cat "$vc/out$n" "$vc/err$n")"; done
    [[ $(calls) == 1 ]] || fail "three RAM-fallback starts hashed the archive $(calls) times"
    [[ $(cat "$vc/err1" "$vc/err2" "$vc/err3" | grep -c 'no room on internal storage') == 1 ]] || fail 'the memory fallback must be announced exactly once'
    [[ $(cat "$vc/marker") == "$vc/ram-bin/enginex-suite" ]] || fail 'the verified-suite marker must name the RAM copy when /data is full'
)
has 'VERIFY_DIR=/run/enginex' "$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec"
ok 'enginex-suite-exec hashes the read-only archive once per boot for concurrent services, renews the cache when the archive changes, never trusts /data, and keeps the RAM fallback'

# engine-ui-guard pre: a warm boot (nothing changed) runs no du, date, rm, cat, sed or tr;
# the 48 MiB cache cap is measured by `watch` once the UI is ready and the next `pre` purges.
(
    wb=$TMP/phase2b-guard
    db2="$wb/engine/Engine Library/Database2"
    mkdir -p "$wb/ui" "$db2/OverviewData/u1" "$wb/run" "$wb/state" "$wb/assign" "$wb/patched" "$wb/cache" "$wb/shim"
    python3 -c 'import sys; hdr=bytearray(4096); hdr[:16]=b"SQLite format 3\x00"; open(sys.argv[1],"wb").write(hdr)' "$db2/m.db"
    cp "$db2/m.db" "$db2/p.db"
    printf 'v1 candidates=0 corrected=0 unchanged=0 skipped=0\n' > "$db2/.enginex-mp3-grid-stamp"
    printf '{}\n' > "$db2/.rb-bridge-rgb-verified"
    printf '0123456789abcdef' > "$db2/OverviewData/u1/1.rgb"
    printf 'pack-w\n' > "$wb/ui/.pack-id"
    printf '{\n    "TIDAL": "{\\"accessToken\\":\\"enginex\\"}"\n}\n' > "$wb/accounts.json"
    printf '#!/bin/sh\necho "$*" >> "%s/rb.log"\n' "$wb" > "$wb/rb-stub"
    printf '#!/bin/sh\necho "$*" >> "%s/gd.log"\n' "$wb" > "$wb/gd-stub"
    chmod +x "$wb/rb-stub" "$wb/gd-stub"
    for tool in du date rm cat sed tr; do
        real=$(command -v "$tool")
        printf '#!/bin/sh\nprintf "%s\\n" >> "%s/forks.log"\nexec %s "$@"\n' "$tool" "$wb" "$real" > "$wb/shim/$tool"
        chmod +x "$wb/shim/$tool"
    done
    export ENGINEX_UI_DIR=$wb/ui ENGINEX_PRIMARY_UI_DIR=$wb/ui ENGINEX_LEGACY_UI_DIR=$wb/ui \
        ENGINEX_ENGINE_DATA_DIR=$wb/engine ENGINEX_GUARD_PRE_MARK=$wb/pre-mark ENGINEX_GUARD_RUN_DIR=$wb/run \
        ENGINEX_STATE_DIR=$wb/state ENGINEX_STREAMING_ACCOUNTS=$wb/accounts.json ENGINEX_ASSIGNMENT_DIR=$wb/assign \
        ENGINEX_ASSIGNMENT_PATCHED=$wb/patched ENGINEX_RB_BRIDGE=$wb/rb-stub ENGINEX_ENGINE_GUARDIAN=$wb/gd-stub \
        ENGINEX_ENGINE_CACHE_DIR=$wb/cache ENGINEX_CUSTOM=$wb/custom ENGINEX_BOOT_POLL_INTERVAL=.1
    sh "$GUARD" pre; sh "$GUARD" post
    [[ -s $wb/rb.log && -s $wb/gd.log ]] || fail 'the first boot must run the prune and the guardian and seal their fingerprints'
    SERVICE_RESULT=success sh "$GUARD" stop
    rm -f "$wb/rb.log" "$wb/gd.log" "$wb/forks.log"
    cp -p "$wb/accounts.json" "$wb/accounts.before"
    PATH=$wb/shim:$PATH sh "$GUARD" pre
    [[ ! -e $wb/rb.log && ! -e $wb/gd.log ]] || fail 'a warm boot ran rb-bridge or engine-guardian'
    [[ ! -e $wb/forks.log ]] || fail "a warm boot still forks: $(sort "$wb/forks.log" | uniq -c | tr '\n' ' ')"
    cmp -s "$wb/accounts.json" "$wb/accounts.before" || fail 'a warm boot rewrote the sign-ins'
    # Same warm boot with a console switch file present: no sed/tr/cat/grep pipeline for feature_off.
    mkdir -p "$wb/custom"; printf '# switches\nsso\n' > "$wb/custom/hook-disable.conf"
    SERVICE_RESULT=success sh "$GUARD" stop; rm -f "$wb/forks.log"
    PATH=$wb/shim:$PATH sh "$GUARD" pre
    [[ ! -e $wb/forks.log && ! -e $wb/rb.log && ! -e $wb/gd.log ]] || fail 'feature_off forks again on a warm boot'
    rm -rf "$wb/custom"
    # A changed library is still seen (the fast paths did not turn the fingerprints blind).
    SERVICE_RESULT=success sh "$GUARD" stop
    python3 -c 'import sys; b=bytearray(open(sys.argv[1],"rb").read()); b[24]=7; open(sys.argv[1],"wb").write(b)' "$db2/m.db"
    sh "$GUARD" pre
    [[ -s $wb/gd.log && -s $wb/rb.log ]] || fail 'a changed m.db no longer reaches rb-bridge and engine-guardian after the m.db fingerprint was reused'
    rm -f "$wb/rb.log" "$wb/gd.log"
    SERVICE_RESULT=success sh "$GUARD" stop
    # Cache cap: pre never walks the cache; watch measures it once at UI-ready; the next pre purges it.
    mkdir -p "$wb/cache"; printf shader > "$wb/cache/s.bin"
    sh "$GUARD" pre; sh "$GUARD" post
    token=$(cat "$wb/ui/boot-token"); sh "$GUARD" ready "$token"
    printf '#!/bin/sh\nprintf "10\\t%%s\\n" "$2"\n' > "$wb/shim/du"
    PATH=$wb/shim:$PATH sh "$GUARD" watch > /dev/null 2>&1 & w=$!; sleep .6; kill "$w" 2>/dev/null || :; wait "$w" 2>/dev/null || :
    [[ ! -e $wb/ui/engine-cache-oversize && -f $wb/cache/s.bin ]] || fail 'a cache under the cap must be left alone'
    SERVICE_RESULT=success sh "$GUARD" stop
    sh "$GUARD" pre; sh "$GUARD" post; token=$(cat "$wb/ui/boot-token"); sh "$GUARD" ready "$token"
    printf '#!/bin/sh\nprintf "60000\\t%%s\\n" "$2"\n' > "$wb/shim/du"
    watch_until '[[ -e $wb/ui/engine-cache-oversize ]]' PATH="$wb/shim:$PATH"
    [[ -e $wb/ui/engine-cache-oversize && -f $wb/cache/s.bin ]] || fail 'watch must mark an oversize cache and leave the live cache in place'
    SERVICE_RESULT=success sh "$GUARD" stop; rm -f "$wb/forks.log"
    PATH=$wb/shim:$PATH sh "$GUARD" pre
    [[ ! -e $wb/ui/engine-cache-oversize && ! -e $wb/cache/s.bin && -d $wb/cache ]] || fail 'the next pre must purge the oversize cache before Engine opens it, and clear the marker'
    ! grep -qx du "$wb/forks.log" 2>/dev/null || fail 'pre ran du'
    # Crashes, safe-mode and a changed pack still purge synchronously in pre (no marker needed).
    printf shader > "$wb/cache/s.bin"; SERVICE_RESULT=signal sh "$GUARD" stop; sh "$GUARD" pre
    [[ ! -e $wb/cache/s.bin ]] || fail 'a crash must still purge the persistent cache in pre'
)
ok 'engine-ui-guard pre: a warm boot forks no du/date/rm/cat/sed/tr, keeps its fingerprints honest, and the 48 MiB cache cap moved to watch (purge next pre)'

# feature_off without forks equals the old sed | tr | grep -qx pipeline on every spelling.
(
    fo=$TMP/feature-off.sh fc=$TMP/feature-off-custom
    mkdir -p "$fc"
    sed -n '/^feature_off() {/,/^}/p' "$GUARD" > "$fo"
    old_feature_off() { # the pipeline it replaced, without pipefail as in the guard: grep -q leaves at the first match, which can break tr's pipe
        local conf=$fc/hook-disable.conf
        [[ -f $conf ]] && ( set +o pipefail; sed 's/#.*//' "$conf" | tr ',\t\r ' '\n\n\n\n' | grep -qx "$1" )
    }
    new_feature_off() { ENGINEX_CUSTOM=$fc sh -c '. "$1"; feature_off "$2"; rc=$?; case $- in *f*) echo "noglob left on" >&2; exit 99 ;; esac; exit $rc' sh "$fo" "$1"; }
    rm -f "$fc/hook-disable.conf"
    if new_feature_off sso; then fail 'feature_off must be false without hook-disable.conf'; fi
    cases=(
        'internal-heal,gateway'
        '# sso\ngateway\n'
        'ui-packs # trailing comment\nsso\r\n'
        'a b\tc,,d\r\ne\n'
        '*\n'
        'gateway-extra\n'
        '  sso  \n'
        '#sso\n'
        'sso'
    )
    for c in "${cases[@]}"; do
        printf "$c" > "$fc/hook-disable.conf"
        for name in sso gateway internal-heal ui-packs a b c d e gateway-extra '*'; do
            want=1; if old_feature_off "$name"; then want=0; fi
            got=1; if new_feature_off "$name"; then got=0; fi
            [[ $want == "$got" ]] || fail "feature_off '$name' differs from the old pipeline for conf: $c (old=$want new=$got)"
        done
    done
    # A name that is a glob must not match files in the working directory.
    printf '*\n' > "$fc/hook-disable.conf"; : > "$fc/gateway"
    if (cd "$fc" && ENGINEX_CUSTOM=$fc sh -c '. "$1"; feature_off gateway' sh "$fo"); then fail 'feature_off expanded a glob against the working directory'; fi
)
ok 'engine-ui-guard feature_off (no forks) matches the sed | tr | grep -qx pipeline for comments, commas, CR, tabs and globs'

# enginex-sd-highspeed: the default (off) boot on RK3288 does its work with builtins; only flock and the state rename fork.
(
    sdhs_fixture
    for tool in readlink cat tr grep rm sed awk date mkdir dd; do
        real=$(command -v "$tool") || continue
        printf '#!/bin/sh\nprintf "%s\\n" >> "%s/forks.log"\nexec %s "$@"\n' "$tool" "$sd_root" "$real" > "$sd_root/bin/$tool"
        chmod +x "$sd_root/bin/$tool"
    done
    run_sdhs boot
    [[ $(cat "$sd_root/run/sd-highspeed.state") == off && -f $sd_root/run/sd-highspeed.boot-done ]] || fail 'default boot did not settle off'
    [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 && $(cat "$sd_root/dbg/mmc0/caps") == 0x4000000f && $(cat "$sd_root/dbg/mmc2/caps") == 0x40000001 ]] || fail 'default boot wrote caps'
    [[ ! -e $sd_root/forks.log ]] || fail "default sd-highspeed boot forks: $(tr '\n' ' ' < "$sd_root/forks.log")"
    # An explicit zero in the settings file behaves the same.
    printf 'sd_high_speed=0\nother=1\n' > "$sd_root/ui/settings.conf"; rm -rf "$sd_root/run"/*
    run_sdhs boot
    [[ $(cat "$sd_root/run/sd-highspeed.state") == off && ! -e $sd_root/forks.log ]] || fail 'sd_high_speed=0 boot forks or did not settle off'
    # Off with 0x4 set on the SD slot still clears it, and eMMC / SDIO caps stay untouched.
    printf '0x80000005\n' > "$sd_root/dbg/mmc1/caps"; rm -rf "$sd_root/run"/*
    run_sdhs boot
    [[ $(cat "$sd_root/dbg/mmc1/caps") == 0x80000001 && $(cat "$sd_root/run/sd-highspeed.state") == off ]] || fail 'Off boot did not clear 0x4 on the SD slot'
    [[ $(cat "$sd_root/dbg/mmc0/caps") == 0x4000000f && $(cat "$sd_root/dbg/mmc2/caps") == 0x40000001 ]] || fail 'Off boot touched eMMC or SDIO caps'
    # RK3588 boards are still skipped (state skip).
    sdhs_fixture; printf 'inmusic,jp24\0rockchip,rk3588\0' > "$sd_root/compatible"
    run_sdhs boot
    [[ $(cat "$sd_root/run/sd-highspeed.state") == skip && -f $sd_root/run/sd-highspeed.boot-done ]] || fail 'RK3588 compat string no longer skips'
)
ok 'enginex-sd-highspeed: default boot settles off with builtins only (flock and the state rename are the only forks), still clears a set 0x4 on the SD slot and skips RK3588'

# EngineX-only background helpers keep their low priority; no ordering or dependency changes were made.
(
    units=$ROOT/rootfs-overlay/etc/systemd/system
    has 'Nice=15' "$units/enginex-perf-tune.service"
    has 'IOSchedulingClass=best-effort' "$units/enginex-perf-tune.service"
    has 'IOSchedulingPriority=7' "$units/enginex-perf-tune.service"
    has 'After=local-fs.target enginex-prepare.service' "$units/enginex-perf-tune.service"
    for u in rb-bridge enginex-deemixd stream-sync; do
        has 'Nice=19' "$units/$u.service"
        has 'IOSchedulingClass=idle' "$units/$u.service"
    done
    has 'Nice=10' "$units/enginex-debloat.service"
    has 'After=engine.service enginex-prepare.service' "$units/enginex-debloat.service"
    has 'ExecStart=/usr/local/bin/enginex-debloat --apply-runtime' "$units/enginex-debloat.service"
    # engine.service still runs the runtime pass before Engine (enginex-debloat's override.conf); the unit repeats it after the vendor prerequisites (#309).
    has 'ExecStartPre=/etc/enginex/engine-ui-guard runtime' "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat"
    if grep -rq 'DefaultDependencies=no' "$ROOT/rootfs-overlay/etc/systemd"; then fail 'a unit set DefaultDependencies=no'; fi
)
ok 'background helpers keep Nice/IO priority; perf-tune joins them; ordering unchanged; no DefaultDependencies=no'

# ---- Boot Phase 2B r2: db_reserve_zero on a BusyBox whose od has no -j/-N, read_state_var without a trailing newline ----
(
    rz=$TMP/reserve-zero
    mkdir -p "$rz/hexbin" "$rz/nohexbin"
    sed -n '/^db_reserve_zero() {/,/^}/p' "$GUARD" > "$rz/fn.sh"
    python3 -c 'import sys; h=bytearray(4096); h[:16]=b"SQLite format 3\x00"; open(sys.argv[1],"wb").write(h)' "$rz/zero.db"
    python3 -c 'import sys; h=bytearray(4096); h[:16]=b"SQLite format 3\x00"; h[20]=16; open(sys.argv[1],"wb").write(h)' "$rz/res16.db"
    printf 'short' > "$rz/short.db"
    real_od=$(command -v od) real_dd=$(command -v dd) real_sh=$(command -v sh)
    # BusyBox v1.36.1-like od: no -j / -N.
    for d in hexbin nohexbin; do
        cat > "$rz/$d/od" <<SH
#!/bin/sh
printf 'od\n' >> "$rz/forks.log"
for a in "\$@"; do case \$a in -j|-N) echo "od: invalid option -- '\${a#-}'" >&2; exit 1 ;; esac; done
exec $real_od "\$@"
SH
        cat > "$rz/$d/dd" <<SH
#!/bin/sh
printf 'dd\n' >> "$rz/forks.log"
exec $real_dd "\$@"
SH
        chmod +x "$rz/$d/od" "$rz/$d/dd"
    done
    # hexdump -s 20 -n 1 -e '1/1 "%02x"' printed through od (the host may lack hexdump).
    cat > "$rz/hexbin/hexdump" <<SH
#!/bin/sh
printf 'hexdump\n' >> "$rz/forks.log"
[ "\$1 \$2 \$3 \$4" = "-s 20 -n 1" ] || exit 2
f=\$(eval echo "\\\${\$#}")
$real_od -An -tx1 -j 20 -N 1 "\$f" | tr -d ' \n'
SH
    chmod +x "$rz/hexbin/hexdump"
    chk() { PATH=$1 "$real_sh" -c '. "$1"; db_reserve_zero "$2"' sh "$rz/fn.sh" "$2"; }
    rm -f "$rz/forks.log"
    chk "$rz/hexbin:/usr/bin:/bin" "$rz/zero.db" || fail 'reserve byte 0 not recognised through hexdump'
    if chk "$rz/hexbin:/usr/bin:/bin" "$rz/res16.db"; then fail 'a non-zero reserve byte passed through hexdump'; fi
    if chk "$rz/hexbin:/usr/bin:/bin" "$rz/short.db"; then fail 'a file shorter than 21 bytes passed'; fi
    [[ $(sort "$rz/forks.log" | uniq -c | tr -s ' ' | tr '\n' ';') == ' 3 hexdump;' || $(sort "$rz/forks.log" | uniq -c | tr -s ' ' | tr '\n' ';') == '3 hexdump;' ]] ||
        fail "with hexdump present db_reserve_zero must use one hexdump per file and no od/dd: $(tr '\n' ' ' < "$rz/forks.log")"
    # No hexdump: od -j/-N is tried (rejected here) and dd | od answers the same.
    rm -f "$rz/forks.log"
    ln -sf "$real_sh" "$rz/nohexbin/sh"; for t in tr; do ln -sf "$(command -v $t)" "$rz/nohexbin/$t"; done
    chk "$rz/nohexbin" "$rz/zero.db" || fail 'dd | od fallback did not recognise a zero reserve byte'
    if chk "$rz/nohexbin" "$rz/res16.db"; then fail 'dd | od fallback passed a non-zero reserve byte'; fi
    grep -qx dd "$rz/forks.log" || fail 'without hexdump the dd | od fallback must run'
)
(
    rs=$TMP/read-state
    mkdir -p "$rs/ui" "$rs/run"
    sed -n '/^read_state_var() {/,/^}/p' "$GUARD" > "$rs/fn.sh"
    rsv() { sh -c 'UI=$1; run_ui=$2; . "$3"; read_state_var "$4" v; printf "[%s]" "$v"' sh "$rs/ui" "$rs/run" "$rs/fn.sh" "$1"; }
    printf 7 > "$rs/ui/boot-failures"
    [[ $(rsv boot-failures) == '[7]' ]] || fail 'a state file without a trailing newline must still be read'
    printf '7\n' > "$rs/ui/boot-failures"
    [[ $(rsv boot-failures) == '[7]' ]] || fail 'a newline-terminated state file must be read'
    : > "$rs/ui/boot-failures"
    [[ $(rsv boot-failures) == '[]' ]] || fail 'an empty state file must read as empty'
    printf 'tok' > "$rs/run/boot-failures"; printf '9\n' > "$rs/ui/boot-failures"
    [[ $(rsv boot-failures) == '[tok]' ]] || fail 'the run-time copy must win over /data and be read without a newline'
    [[ $(rsv nothing-here) == '[]' ]] || fail 'a missing state file must read as empty'
)
ok 'db_reserve_zero uses one hexdump per DB when present (never dd), falls back to dd | od without it; read_state_var reads files without a trailing newline'

# enginex-suite-exec r2: symlinked archive keys on its target, a lock file that cannot be opened is silent, no cut on the hash path.
(
    sl=$TMP/suite-verify-r2 exe=$ROOT/rootfs-overlay/usr/local/bin/enginex-suite-exec
    mkdir -p "$sl/share" "$sl/real" "$sl/tools" "$sl/run"
    printf '#!/bin/sh\necho sl-v1 "$@"\n' | gzip -nc > "$sl/real/a.gz"
    ln -s ../real/a.gz "$sl/share/enginex-suite.gz"
    real_sha=$(command -v sha256sum) real_cut=$(command -v cut)
    printf '#!/bin/sh\necho hash >> "%s/sha.calls"\nexec %s "$@"\n' "$sl" "$real_sha" > "$sl/tools/sha256sum"
    printf '#!/bin/sh\necho cut >> "%s/cut.calls"\nexec %s "$@"\n' "$sl" "$real_cut" > "$sl/tools/cut"
    chmod +x "$sl/tools/sha256sum" "$sl/tools/cut"
    calls() { if [[ -f $sl/sha.calls ]]; then wc -l < "$sl/sha.calls"; else echo 0; fi; }
    run_sl() { PATH=$sl/tools:$PATH ENGINEX_SUITE_SHARE=$sl/share ENGINEX_SUITE_DIR=$sl/bin ENGINEX_SUITE_RAM_DIR=$sl/ram \
        ENGINEX_SUITE_VERIFY_DIR=$sl/run ENGINEX_SUITE_BIN_MARKER= sh "$exe" "$@"; }
    [[ $(run_sl a 2> "$sl/err") == 'sl-v1 a' && ! -s $sl/err && $(calls) == 1 ]] || fail 'symlinked archive: first start'
    [[ $(run_sl b) == 'sl-v1 b' && $(calls) == 1 ]] || fail 'symlinked archive: warm start must use the cache'
    # Same size and mtime, other bytes, written through the link target: the key follows the target (stat -L).
    printf '#!/bin/sh\necho sl-v2 "$@"\n' | gzip -nc > "$sl/real/b.gz"
    touch -r "$sl/real/a.gz" "$sl/real/b.gz"; cat "$sl/real/b.gz" > "$sl/real/a.gz"; touch -r "$sl/real/b.gz" "$sl/real/a.gz"
    [[ $(run_sl c) == 'sl-v2 c' && $(calls) == 2 ]] || fail 'a symlinked archive changed behind the link kept the old cached digest'
    # A lock file that cannot be opened (a directory in its place): quiet fallback to hashing.
    rm -rf "$sl/run" "$sl/bin" "$sl/sha.calls"; mkdir -p "$sl/run/suite-verified.lock"
    [[ $(run_sl d 2> "$sl/err") == 'sl-v2 d' && ! -s $sl/err && $(calls) -ge 1 ]] || fail "lock open failure must fall back silently: $(cat "$sl/err")"
    [[ ! -e $sl/cut.calls ]] || fail 'enginex-suite-exec forks cut on the hash path'
)
ok 'enginex-suite-exec keys a symlinked archive on its target, falls back silently when the lock cannot be opened, and forks no cut'

# Performance mode runtime behavior (Standard/Club/Minimal/Ultra), Gen-1 Turbo <80 C cap,
# Turbo crash/unclean fallback, Ultra Bluetooth block & reversible SoundSwitch disable.
(
    pm=$TMP/perf-modes
    mkdir -p "$pm/ui" "$pm/sys/devices/system/cpu/cpu0/cpufreq" "$pm/sys/class/thermal/thermal_zone0" \
        "$pm/sys/class/devfreq/ffa30000.gpu" "$pm/proc/sys/vm" "$pm/proc/sys/fs" "$pm/state" "$pm/bin"
    printf 'ondemand\n' > "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"
    printf '1200000\n' > "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"
    printf '1800000\n' > "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"
    printf '1800000\n' > "$pm/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq"
    printf '100000000 200000000 300000000 400000000 600000000\n' > "$pm/sys/class/devfreq/ffa30000.gpu/available_frequencies"
    printf 'simple_ondemand\n' > "$pm/sys/class/devfreq/ffa30000.gpu/governor"
    printf '300000000\n' > "$pm/sys/class/devfreq/ffa30000.gpu/min_freq"
    printf '68000\n' > "$pm/sys/class/thermal/thermal_zone0/temp"
    printf 'inmusic,jp07\0inmusic,az01\0rockchip,rk3288\0' > "$pm/compat"

    run_pm_perf() {
        ENGINEX_UI_DIR=$pm/ui ENGINEX_SYS_ROOT=$pm/sys ENGINEX_PROC_ROOT=$pm/proc \
            ENGINEX_DT_COMPAT_FILE=$pm/compat ENGINEX_POWER_STATE_FILE=$pm/power-state \
            ENGINEX_TURBO_FLAG=$pm/turbo-enabled sh "$PERF" "$@" >/dev/null 2>&1
    }

    # 1. Ultra cool on mains with Turbo DTB: performance governor + 1800 MHz uncapped.
    printf 'performance_mode=ultra\n' > "$pm/ui/settings.conf"
    : > "$pm/turbo-enabled"
    run_pm_perf
    has performance "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"
    has performance "$pm/sys/class/devfreq/ffa30000.gpu/governor"
    has 1800000 "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"

    # 2. At >=80 C in Ultra: Turbo caps scaling_max_freq to 1608000 and drops to safe ondemand >80 C.
    printf '81000\n' > "$pm/sys/class/thermal/thermal_zone0/temp"
    run_pm_perf
    has 1608000 "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"
    has ondemand "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"

    # 3. Hysteresis: at 77 C stays capped; at 74 C uncovers 1800 MHz again.
    printf '77000\n' > "$pm/sys/class/thermal/thermal_zone0/temp"
    run_pm_perf
    has 1608000 "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"
    printf '74000\n' > "$pm/sys/class/thermal/thermal_zone0/temp"
    run_pm_perf
    has 1800000 "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"

    # 4. Standard mode caps plain-RK3288 Turbo to 1608 MHz even when cool.
    printf 'performance_mode=standard\n' > "$pm/ui/settings.conf"
    run_pm_perf
    has 1608000 "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"
    has ondemand "$pm/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"

    # 5. engine-ui-guard pre: Ultra forces SoundSwitchViewEnabled=false reversibly, skips fake TIDAL,
    #    and clears turbo-enabled on crash / unclean boot.
    printf 'engine_lighting=1\nperformance_mode=ultra\n' > "$pm/ui/settings.conf"
    : > "$pm/turbo-enabled"
    : > "$pm/ui/running-sentinel"  # simulates unclean power-off
    mkdir -p "$pm/ui/qml-cache"
    : > "$pm/ui/qml-cache/stale.qmlc"
    ENGINEX_UI_DIR=$pm/ui ENGINEX_PRIMARY_UI_DIR=$pm/ui ENGINEX_STATE_DIR=$pm/state \
        ENGINEX_STREAMING_ACCOUNTS=$pm/accounts.json ENGINEX_ENGINE_DATA_DIR=$pm/edata \
        ENGINEX_TURBO_FLAG=$pm/turbo-enabled ENGINEX_RB_BRIDGE=/bin/true \
        ENGINEX_ENGINE_GUARDIAN=/bin/true ENGINEX_GUARD_PRE_MARK=$pm/pre-mark \
        sh "$GUARD" pre >/dev/null 2>&1
    [[ ! -e $pm/turbo-enabled ]] || fail 'turbo-enabled must be cleared on unclean boot'
    has unclean-boot "$pm/ui/turbo-fallback-reason"
    has '"SoundSwitchViewEnabled":{"state":false' "$pm/state/PlanckGuiState.json"
    [[ ! -e $pm/accounts.json ]] || fail 'Ultra must not inject fake TIDAL StreamingAccounts.json'
    [[ ! -e $pm/ui/qml-cache/stale.qmlc ]] || fail 'switching into Ultra must purge qml-cache'

    # Returning to Standard restores SoundSwitchViewEnabled=true from untouched engine_lighting=1.
    rm -f "$pm/ui/running-sentinel"
    printf 'engine_lighting=1\nperformance_mode=standard\n' > "$pm/ui/settings.conf"
    ENGINEX_UI_DIR=$pm/ui ENGINEX_PRIMARY_UI_DIR=$pm/ui ENGINEX_STATE_DIR=$pm/state \
        ENGINEX_STREAMING_ACCOUNTS=$pm/accounts.json ENGINEX_ENGINE_DATA_DIR=$pm/edata \
        ENGINEX_TURBO_FLAG=$pm/turbo-enabled ENGINEX_RB_BRIDGE=/bin/true \
        ENGINEX_ENGINE_GUARDIAN=/bin/true ENGINEX_GUARD_PRE_MARK=$pm/pre-mark \
        sh "$GUARD" pre >/dev/null 2>&1
    has '"SoundSwitchViewEnabled":{"state":true' "$pm/state/PlanckGuiState.json"
    has '"TIDAL"' "$pm/accounts.json"

    # 6. enginex-debloat --apply-runtime blocks Bluetooth in Ultra and unblocks in Standard.
    printf '#!/bin/sh\necho "$*" >> "%s/rfkill.log"\n' "$pm" > "$pm/bin/rfkill"
    chmod +x "$pm/bin/rfkill"
    printf 'performance_mode=ultra\n' > "$pm/ui/settings.conf"
    PATH=$pm/bin:$PATH ENGINEX_UI_DIR=$pm/ui ENGINEX_CONNMAN_SETTINGS=$pm/none \
        sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --apply-runtime >/dev/null 2>&1
    has 'block bluetooth' "$pm/rfkill.log"
    rm -f "$pm/rfkill.log"
    printf 'performance_mode=standard\n' > "$pm/ui/settings.conf"
    PATH=$pm/bin:$PATH ENGINEX_UI_DIR=$pm/ui ENGINEX_CONNMAN_SETTINGS=$pm/none \
        sh "$ROOT/rootfs-overlay/usr/local/bin/enginex-debloat" --apply-runtime >/dev/null 2>&1
    has 'unblock bluetooth' "$pm/rfkill.log"
)
ok 'Performance modes (Minimal/Ultra governors, Gen-1 Turbo <80 C cap + crash fallback, Ultra Bluetooth/SoundSwitch/TIDAL gating) verified'

# The second-generation models run at the official full clock on mains, in every mode; the first generation keeps the clock that
# follows the load. Fails before: the six 32-bit ones (SC LIVE 4 and 2, PRIME 4+, PRIME GO+, Mixstream Pro+ and Pro Go) came down to
# 1.2 GHz in Standard and Club since 5.3.0.5-r2; the kernel of the two 64-bit ones has no such governor and stayed where it was.
(
    fc=$TMP/full-clock
    cpu=$fc/sys/devices/system/cpu/cpu3/cpufreq
    od=$fc/sys/devices/system/cpu/cpufreq/ondemand
    unit() { # <board> <mode> <millidegrees> [battery status]: a fresh unit as its kernel starts it, then the script once
        rm -rf "$fc"; mkdir -p "$fc/ui" "$od" "$fc/sys/class/thermal/thermal_zone0" "$fc/sys/class/power_supply/ac" "$fc/proc"
        local c
        for c in 0 1 2 3; do
            mkdir -p "$fc/sys/devices/system/cpu/cpu$c/cpufreq"
            printf 'performance\n' > "$fc/sys/devices/system/cpu/cpu$c/cpufreq/scaling_governor"
            printf '126000\n' > "$fc/sys/devices/system/cpu/cpu$c/cpufreq/scaling_min_freq"
            printf '1608000\n' | tee "$fc/sys/devices/system/cpu/cpu$c/cpufreq/scaling_max_freq" > "$fc/sys/devices/system/cpu/cpu$c/cpufreq/cpuinfo_max_freq"
        done
        printf '95\n' > "$od/up_threshold"
        printf 'inmusic,%s\0inmusic,az05\0rockchip,rk3288\0' "$1" > "$fc/compat"
        printf 'performance_mode=%s\n' "$2" > "$fc/ui/settings.conf"
        printf 'Mains\n' > "$fc/sys/class/power_supply/ac/type"
        printf '%s\n' "$([ -n "${4:-}" ] && echo 0 || echo 1)" > "$fc/sys/class/power_supply/ac/online"
        if [ -n "${4:-}" ]; then
            mkdir -p "$fc/sys/class/power_supply/bat"
            printf 'Battery\n' > "$fc/sys/class/power_supply/bat/type"
            printf '%s\n' "$4" > "$fc/sys/class/power_supply/bat/status"
        fi
        at "$3"
    }
    at() { # <millidegrees>
        printf '%s\n' "$1" > "$fc/sys/class/thermal/thermal_zone0/temp"
        ENGINEX_UI_DIR=$fc/ui ENGINEX_SYS_ROOT=$fc/sys ENGINEX_PROC_ROOT=$fc/proc ENGINEX_DT_COMPAT_FILE=$fc/compat \
            ENGINEX_POWER_STATE_FILE=$fc/state sh "$PERF" --if-changed > /dev/null 2>&1
    }
    says() { printf '%s %s %s' "$(cat "$cpu/scaling_governor")" "$(cat "$cpu/scaling_min_freq")" "$(cat "$od/up_threshold")"; }
    for board in jp21 jp20 jc11s jp11s nh08s nh10 jp24 rmz2; do
        for mode in standard club minimal ultra; do
            unit "$board" "$mode" 65000
            [[ $(says) == 'performance 126000 95' ]] || fail "$board in $mode must keep the official clock: $(says)"
        done
        unit "$board" standard 81000
        [[ $(says) == 'ondemand 1200000 50' ]] || fail "$board above 80 C must follow the load: $(says)"
        at 74000
        [[ $(cat "$cpu/scaling_governor") == performance ]] || fail "$board must be back at the official clock when it is cool: $(says)"
    done
    for board in jp11s nh10; do # the two with a battery
        unit "$board" standard 60000 Discharging
        [[ $(says) == 'ondemand 816000 80' ]] || fail "$board on its battery must save it: $(says)"
        printf 'Charging\n' > "$fc/sys/class/power_supply/bat/status"; printf '1\n' > "$fc/sys/class/power_supply/ac/online"
        at 60000
        [[ $(cat "$cpu/scaling_governor") == performance ]] || fail "$board back on mains must have the official clock: $(says)"
    done
    for board in jp07 jp08 jp11 jp13 jp14 jc11 jc16 nh08; do
        for mode in standard club; do
            unit "$board" "$mode" 65000
            [[ $(says) == 'ondemand 1200000 50' ]] || fail "$board in $mode keeps the clock that follows the load: $(says)"
        done
        unit "$board" ultra 65000
        [[ $(cat "$cpu/scaling_governor") == performance ]] || fail "$board in ultra: $(says)"
    done
)
ok 'the second-generation models run at the official full clock on mains in every mode; the first generation, a battery and heat are as before'

python3 -m unittest discover -s "$ROOT/sim/qengine" -p test_smoke.py >/dev/null
[[ ! -s $HOST_COMMAND_LOG ]] || fail "unexpected host command: $(cat "$HOST_COMMAND_LOG")"
ok 'host systemctl, pkill, killall, reboot and ip were never called'
printf 'PASS: %d tests (mocked storage and hardware; no privileged operations)\n' "$count"
