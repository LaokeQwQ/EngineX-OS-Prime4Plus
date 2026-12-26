#!/bin/bash
# #494 HOSTKEY: a second-generation deck serves an SSH host key of its own, not the firmware's shared one.
#
#   bash tools/az01-packer/test_gen2_ssh_hostkey.sh <stock Gen-2 rootfs image (ext4, cut out of the *-Update.img)> <new work dir>
#
# Root only, on a build host that runs the model's programs natively (armhf models and the AZ04 aarch64
# ones). Everything runs in a private mount, network and PID namespace on the read-only stock rootfs. The
# ssh_host_key function boot-activate.sh ships (build-data-bundle.py SSH_HOST_KEY) runs in the chroot on
# fresh /data directories; the stock /usr/sbin/sshd with its stock config serves the key, and a client
# outside the chroot reads and checks it:
#   - two fresh /data give two different host keys, neither the firmware's;
#   - a client that logs in (UpdateHostKeys=yes) learns no other key, so not the firmware's;
#   - the key stays the same after a reboot;
#   - when no key can be made (/data read-only), sshd still starts, on the firmware key.
set -euo pipefail
if [ "${1:-}" = --inside ]; then
    shift
    ext=$1 W=$2
    R=$W/root
    T=$W/transcript.txt
    step() { printf '%s\n' "$*" | tee -a "$T"; }
    fail() { step "FAIL: $*"; exit 1; }
    ip link set lo up
    mkdir -p "$R" "$W/c"
    mount -o loop,ro "$ext" "$R"
    ! touch "$R/etc/.enginex-494-rw" 2>/dev/null || fail "rootfs is writable"
    mount -t tmpfs -o mode=0755 tmpfs "$R/run"
    mount -t tmpfs -o mode=1777 tmpfs "$R/tmp"
    mount -t tmpfs -o mode=0755 tmpfs "$R/dev"
    for n in 'null 1 3' 'zero 1 5' 'random 1 8' 'urandom 1 9'; do
        set -- $n; mknod -m 666 "$R/dev/$1" c "$2" "$3"
    done
    mount -t proc proc "$R/proc"
    cp "$W/hostkey.sh" "$R/run/hostkey.sh"
    stock=/etc/ssh/ssh_host_ed25519_key
    firmware=$(ssh-keygen -lf "$R$stock.pub" | awk '{print $2}')
    step "model: $(cat "$W/model"), $(chroot "$R" /usr/sbin/sshd -V 2>&1 | head -n 1), firmware host key $firmware"
    ssh-keygen -q -t ed25519 -N '' -f "$W/c/id"
    opts=(-F /dev/null -p 2222 -o StrictHostKeyChecking=yes -o UpdateHostKeys=yes -o BatchMode=yes -o ConnectTimeout=5 -T -i "$W/c/id")

    use_data() { # <n>: a fresh /data, or the same one again
        while umount "$R$stock" 2>/dev/null; do :; done
        while umount "$R$stock.pub" 2>/dev/null; do :; done
        ! mountpoint -q "$R/data" || umount "$R/data"
        mkdir -p "$W/data$1/enginex"
        chmod 700 "$W/data$1/enginex"
        cp "$W/c/id.pub" "$W/data$1/enginex/authorized_keys"
        mount --bind "$W/data$1" "$R/data"
    }
    activate() { chroot "$R" /bin/sh -c ". /run/hostkey.sh; ssh_host_key /data/enginex $stock"; }
    sshd_start() {
        mkdir -p "$R/run/sshd" "$R/var/run/sshd" 2>/dev/null || :
        chroot "$R" /usr/sbin/sshd -D -e -p 2222 -o AuthorizedKeysFile=/data/enginex/authorized_keys >> "$W/sshd.log" 2>&1 &
        sshd_pid=$!
        for _ in $(seq 1 100); do ssh-keyscan -p 2222 127.0.0.1 >/dev/null 2>&1 && return 0; sleep 0.1; done
        fail "sshd did not listen"
    }
    sshd_stop() { kill "$sshd_pid" 2>/dev/null || :; wait "$sshd_pid" 2>/dev/null || :; }
    served() { ssh-keyscan -p 2222 -t ed25519 127.0.0.1 2>/dev/null | ssh-keygen -lf - | awk '{print $2}'; }
    login() { # <label>: with only the served key in known_hosts; the client must learn nothing else
        ssh-keyscan -p 2222 -t ed25519 127.0.0.1 2>/dev/null > "$W/c/kh"
        before=$(sha256sum < "$W/c/kh")
        ssh "${opts[@]}" -o UserKnownHostsFile="$W/c/kh" root@127.0.0.1 true </dev/null 2> "$W/c/client.err" ||
            { cat "$W/c/client.err"; fail "$1: key login"; }
        ! grep -qiE 'learned new hostkey|duplicated' "$W/c/client.err" || { cat "$W/c/client.err"; fail "$1: the client learned another key"; }
        [ "$(sha256sum < "$W/c/kh")" = "$before" ] || fail "$1: known_hosts changed: $(ssh-keygen -lf "$W/c/kh" | awk '{print $2}' | tr '\n' ' ')"
        step "  $1: key login ok; the client learned no other host key"
    }

    step "1. First fresh /data"
    use_data 1
    activate || fail "ssh_host_key"
    [ "$(stat -c %a "$W/data1/enginex/ssh_host_ed25519_key")" = 600 ] || fail "key mode"
    sshd_start
    fp1=$(served)
    [ "$fp1" = "$(ssh-keygen -lf "$W/data1/enginex/ssh_host_ed25519_key.pub" | awk '{print $2}')" ] || fail "served $fp1 is not the key in /data"
    [ "$fp1" != "$firmware" ] || fail "served the firmware key"
    step "  served $fp1 (/data/enginex/ssh_host_ed25519_key, mode 600)"
    login "first /data"
    sshd_stop

    step "2. Second fresh /data"
    use_data 2
    activate || fail "ssh_host_key"
    sshd_start
    fp2=$(served)
    [ "$fp2" = "$(ssh-keygen -lf "$W/data2/enginex/ssh_host_ed25519_key.pub" | awk '{print $2}')" ] || fail "served $fp2 is not the key in /data"
    step "  served $fp2"
    [ "$fp2" != "$fp1" ] && [ "$fp2" != "$firmware" ] || fail "two /data, keys $fp1 and $fp2 (firmware $firmware)"
    step "  two fresh /data: two different keys, neither the firmware's"
    login "second /data"
    sshd_stop

    step "3. Reboot on the second /data: the key stays"
    use_data 2
    activate || fail "ssh_host_key"
    sshd_start
    [ "$(served)" = "$fp2" ] || fail "the key changed across a reboot"
    step "  served $(served) again"
    sshd_stop

    step "4. No key can be made (/data read-only): SSH still starts, on the firmware key"
    use_data 3
    mount -o remount,ro,bind "$R/data"
    if activate; then fail "ssh_host_key reported a key on a read-only /data"; fi
    sshd_start
    [ "$(served)" = "$firmware" ] || fail "fallback served $(served)"
    step "  served $(served) (the firmware's, as before this change)"
    sshd_stop
    ! touch "$R/etc/.enginex-494-rw" 2>/dev/null || fail "rootfs became writable"
    step "PASS: Gen-2 per-deck SSH host key on $(cat "$W/model")"
    exit 0
fi

[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 2; }
[ $# = 2 ] || { sed -n 4p "$0" >&2; exit 2; }
ext=$(readlink -f "$1") W=$2
[ -f "$ext" ] || { echo "missing rootfs image" >&2; exit 2; }
[ ! -e "$W" ] || { echo "work dir exists: $W" >&2; exit 2; }
mkdir -p "$W"; W=$(readlink -f "$W")
basename "$ext" > "$W/model"
# The function exactly as boot-activate.sh ships it.
python3 -I - "$(dirname "$(readlink -f "$0")")" "$W/hostkey.sh" <<'PY'
import importlib.util, sys
sys.path.insert(0, sys.argv[1])
spec = importlib.util.spec_from_file_location('bdb', sys.argv[1] + '/build-data-bundle.py')
bdb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bdb)
assert bdb.SSH_HOST_KEY in bdb.BOOT_ACTIVATE
open(sys.argv[2], 'w').write(bdb.SSH_HOST_KEY + '\n')
PY
status=0
unshare -m -n -p -f --propagation private bash "$0" --inside "$ext" "$W" || status=$?
if findmnt -rn -o TARGET | grep -q "^$W"; then echo "mounts left under $W" >&2; exit 1; fi
exit $status
