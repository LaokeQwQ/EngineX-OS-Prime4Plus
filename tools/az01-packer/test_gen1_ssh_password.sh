#!/bin/bash
# #494: root password over SSH on a first-generation deck, end to end on the image's own read-only rootfs.
#
#   bash tools/az01-packer/test_gen1_ssh_password.sh <rootfs.ext2 of an unpacked Gen-1 *-Update.img> <armhf enginex-suite> <new work dir>
#
# Root only, on a build host that runs armhf natively. Everything runs in a private mount, network and PID
# namespace (no mount, address or process of the host is touched). The image's rootfs is mounted read-only
# as on a 5.3.0+ deck; /data, /run, /tmp, /dev and /sys are the sandbox's own. The console (the given
# enginex-suite, as stream-sync) sets the password, the key and the removal over its HTTP API; sshd is the
# image's own /usr/sbin/sshd, started with the command line of the drop-in the console wrote (no systemd
# in a chroot: a recording systemctl stands in), and with the sshd_config this tree's az01_packer.py
# ships (bound over the image's copy). The client logs in from outside the chroot with SSH_ASKPASS, no
# tty. The password is a throwaway one and never printed.
set -euo pipefail
if [ "${1:-}" = --inside ]; then
    shift
    ext2=$1 suite=$2 W=$3
    R=$W/root D=$W/data
    sshd_config=$W/sshd_config
    T=$W/transcript.txt
    step() { printf '%s\n' "$*" | tee -a "$T"; }
    fail() { step "FAIL: $*"; exit 1; }
    ip link set lo up
    mkdir -p "$R" "$D/enginex" "$W/shim" "$W/client"
    chmod 700 "$D/enginex"
    mount -o loop,ro "$ext2" "$R"
    ! touch "$R/etc/.enginex-494-rw" 2>/dev/null || fail "rootfs is writable"
    mount -t tmpfs -o mode=0755 tmpfs "$R/run"
    mount -t tmpfs -o mode=1777 tmpfs "$R/tmp"
    mount -t tmpfs -o mode=0755 tmpfs "$R/dev"
    for n in 'null 1 3' 'zero 1 5' 'random 1 8' 'urandom 1 9'; do
        set -- $n; mknod -m 666 "$R/dev/$1" c "$2" "$3"
    done
    mount -t proc proc "$R/proc"
    mount -t tmpfs -o mode=0755 tmpfs "$R/sys"
    mkdir -p "$R/sys/firmware/devicetree/base"
    printf 'inmusic,jp07\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
    mount --bind "$D" "$R/data"
    if ! cmp -s "$sshd_config" "$R/usr/share/enginex/sshd_config"; then
        mount --bind "$sshd_config" "$R/usr/share/enginex/sshd_config"
        mount -o remount,ro,bind "$R/usr/share/enginex/sshd_config"
        step "sshd_config: this tree's (differs from the image's: $(diff "$W/image-sshd_config" "$sshd_config" | grep '^[<>]' | tr '\n' ' '))"
    fi
    # A recording systemctl: the console's commands go to a log, nothing is started.
    mkdir -p "$R/run/shim"
    printf '#!/bin/sh\necho "systemctl $*" >> /run/shim/systemctl.log\n[ "$1" != is-active ] || { echo inactive; exit 3; }\nexit 0\n' > "$R/run/shim/systemctl"
    chmod 755 "$R/run/shim/systemctl"
    mkdir -p "$D/enginex/bin"
    cp "$suite" "$D/enginex/bin/stream-sync"
    chmod 755 "$D/enginex/bin/stream-sync"
    # The per-deck host key, made as enginex-prepare makes it.
    chroot "$R" /usr/bin/ssh-keygen -q -t ed25519 -N '' -f /data/enginex/ssh_host_ed25519_key
    printf '[127.0.0.1]:2222 %s\n' "$(cut -d' ' -f1,2 "$D/enginex/ssh_host_ed25519_key.pub")" > "$W/client/known_hosts"
    image_shadow=$(sha256sum "$R/etc/shadow" | cut -d' ' -f1)
    mkdir -p "$R/run/sshd"
    chroot "$R" /usr/sbin/sshd -D -e -f /usr/share/enginex/sshd_config -t > "$W/sshd-t.log" 2>&1 && [ ! -s "$W/sshd-t.log" ] ||
        { cat "$W/sshd-t.log"; fail "sshd -t of the image's key-only command line"; }
    step "sshd -t of the key-only command line (no password set): clean"

    console() {
        chroot "$R" /usr/bin/env -i PATH=/run/shim:/usr/sbin:/usr/bin:/sbin:/bin HOME=/data/enginex \
            /data/enginex/bin/stream-sync --listen :8080 --https-listen '' --state-dir /data/enginex/state \
            --relay-url '' --embed-prolink=false --disable-guard >> "$W/console.log" 2>&1 &
        console_pid=$!
        for _ in $(seq 1 300); do
            curl -sf http://127.0.0.1:8080/v1/enginex/ssh -o "$W/status.json" && return 0
            sleep 0.1
        done
        fail "the console did not answer"
    }
    post() { # <json file> <answer file>
        curl -sf -X POST -H 'Content-Type: application/json' --data-binary "@$1" http://127.0.0.1:8080/v1/enginex/ssh -o "$2" ||
            fail "POST $(basename "$1")"
    }
    dropin=$R/run/systemd/system/enginex-sshd.service.d/51-port.conf
    sshd_cmd() { sed -n 's/^ExecStart=\(\/.*\)/\1/p' "$dropin"; }
    sshd_start() {
        mkdir -p "$R/run/sshd"
        cmd=$(sshd_cmd)
        [ -n "$cmd" ] || fail "no sshd command in the drop-in"
        # sshd -t on exactly that command line must say nothing.
        chroot "$R" /bin/sh -c "$cmd -t" > "$W/sshd-t.log" 2>&1 || { cat "$W/sshd-t.log"; fail "sshd -t"; }
        [ ! -s "$W/sshd-t.log" ] || { cat "$W/sshd-t.log"; fail "sshd -t printed warnings"; }
        step "  sshd -t: clean"
        chroot "$R" /bin/sh -c "exec $cmd" >> "$W/sshd.log" 2>&1 &
        sshd_pid=$!
        for _ in $(seq 1 100); do
            ssh-keyscan -p 2222 -t ed25519 127.0.0.1 >/dev/null 2>&1 && return 0
            sleep 0.1
        done
        fail "sshd did not listen"
    }
    sshd_stop() { kill "$sshd_pid" 2>/dev/null || :; wait "$sshd_pid" 2>/dev/null || :; }
    printf '#!/bin/sh\ncat "$ENGINEX_494_PASSWORD_FILE"\n' > "$W/client/askpass"
    chmod 700 "$W/client/askpass"
    opts=(-F /dev/null -p 2222 -o "UserKnownHostsFile=$W/client/known_hosts" -o StrictHostKeyChecking=yes -o ConnectTimeout=5 -T)
    login_password() { # <password file>: prints what the deck answered
        ENGINEX_494_PASSWORD_FILE=$1 SSH_ASKPASS="$W/client/askpass" SSH_ASKPASS_REQUIRE=force DISPLAY=:494 \
            setsid -w ssh "${opts[@]}" -o PreferredAuthentications=password -o PubkeyAuthentication=no \
            -o NumberOfPasswordPrompts=1 root@127.0.0.1 'id -u; cat /etc/enginex/version.txt' </dev/null 2>> "$W/client.log"
    }
    login_key() {
        ssh "${opts[@]}" -o BatchMode=yes -o PreferredAuthentications=publickey -o PasswordAuthentication=no \
            -i "$W/client/id_test" root@127.0.0.1 'id -u; cat /etc/enginex/version.txt' </dev/null 2>> "$W/client.log"
    }
    expect_password() { # <label> <password file> ok|refused
        if out=$(login_password "$2"); then
            [ "$3" = ok ] || fail "$1: logged in"
            step "  $1: logged in as uid $(echo "$out" | sed -n 1p), deck version $(echo "$out" | sed -n 2p)"
        else
            [ "$3" = refused ] || { tail -n 3 "$W/client.log"; fail "$1: refused"; }
            step "  $1: refused ($(tail -n 1 "$W/client.log"))"
        fi
    }
    expect_key() { # <label> ok|refused
        if out=$(login_key); then
            [ "$2" = ok ] || fail "$1: logged in"
            step "  $1: logged in as uid $(echo "$out" | sed -n 1p), deck version $(echo "$out" | sed -n 2p)"
        else
            [ "$2" = refused ] || { tail -n 3 "$W/client.log"; fail "$1: refused"; }
            step "  $1: refused ($(tail -n 1 "$W/client.log"))"
        fi
    }
    shadow_is_store() { cmp -s "$R/etc/shadow" "$D/enginex/ssh-shadow"; }

    umask 077
    openssl rand -hex 24 > "$W/client/password"
    openssl rand -hex 24 > "$W/client/wrong"
    ssh-keygen -q -t ed25519 -N '' -f "$W/client/id_test"
    python3 -I - "$W/client" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
pw = (p/'password').read_text().strip()
(p/'set.json').write_text(json.dumps({'enabled': True, 'port': 2222, 'password': pw}))
(p/'key.json').write_text(json.dumps({'authorizedKey': (p/'id_test.pub').read_text()}))
(p/'clear.json').write_text(json.dumps({'clearPassword': True}))
PY
    umask 022

    step "1. A fresh deck: no key, no password, no SSH drop-in."
    console
    grep -q '"hasPassword":false' "$W/status.json" && grep -q '"canClearPassword":true' "$W/status.json" || fail "fresh status: $(cat "$W/status.json")"
    [ ! -e "$dropin" ] && [ ! -e "$D/enginex/ssh-shadow" ] && [ ! -e "$D/enginex/authorized_keys" ] || fail "fresh deck has SSH settings"
    step "  status: $(cat "$W/status.json")"

    step "2. Set a password (port 2222) in the console, no key stored."
    post "$W/client/set.json" "$W/set-answer.json"
    grep -q '"hasPassword":true' "$W/set-answer.json" || fail "set: $(cat "$W/set-answer.json")"
    step "  answer: $(cat "$W/set-answer.json")"
    [ "$(stat -c %a "$D/enginex/ssh-shadow")" = 600 ] && grep -q '^root:\$6\$' "$D/enginex/ssh-shadow" || fail "store"
    ! grep -qF "$(cat "$W/client/password")" "$D/enginex/ssh-shadow" "$W/console.log" "$D/enginex/state/ssh-config.json" || fail "password in plain text"
    ! grep -q '\$6\$' "$W/console.log" "$D/enginex/state/ssh-config.json" || fail "hash logged or in the settings"
    step "  store: /data/enginex/ssh-shadow mode $(stat -c %a "$D/enginex/ssh-shadow"), root:\$6\$<masked>; no password or hash in the log or settings"
    shadow_is_store || fail "/etc/shadow is not the stored one"
    step "  /etc/shadow (read-only rootfs) now shows the stored password: bind mount in place"
    grep -q 'ConditionFileNotEmpty=|/data/enginex/ssh-shadow' "$dropin" || fail "drop-in condition"
    step "  drop-in (/run, /etc is read-only):"; sed 's/^/    /' "$dropin" | tee -a "$T"
    grep -q '^systemctl restart enginex-sshd$' "$R/run/shim/systemctl.log" && ! grep -qE 'systemctl (restart|start|unmask) sshd$' "$R/run/shim/systemctl.log" ||
        fail "console commands: $(cat "$R/run/shim/systemctl.log")"
    step "  console ran: $(tr '\n' ';' < "$R/run/shim/systemctl.log")"
    sshd_start
    expect_password "right password" "$W/client/password" ok
    expect_password "wrong password" "$W/client/wrong" refused

    step "3. Add a public key: key and password both log in."
    : > "$R/run/shim/systemctl.log"
    post "$W/client/key.json" "$W/key-answer.json"
    grep -q '"hasAuthorizedKey":true' "$W/key-answer.json" || fail "key: $(cat "$W/key-answer.json")"
    expect_key "key" ok
    expect_password "right password beside the key" "$W/client/password" ok

    step "4. Reboot: sshd, the bind mount, /run and the console start again from nothing."
    sshd_stop
    kill "$console_pid"; wait "$console_pid" 2>/dev/null || :
    while umount "$R/etc/shadow" 2>/dev/null; do :; done
    umount "$R/run"; mount -t tmpfs -o mode=0755 tmpfs "$R/run"
    mkdir -p "$R/run/shim"; printf '#!/bin/sh\necho "systemctl $*" >> /run/shim/systemctl.log\n[ "$1" != is-active ] || { echo inactive; exit 3; }\nexit 0\n' > "$R/run/shim/systemctl"; chmod 755 "$R/run/shim/systemctl"
    ! shadow_is_store && [ ! -e "$dropin" ] || fail "reboot simulation"
    console
    for _ in $(seq 1 100); do [ -e "$dropin" ] && shadow_is_store && break; sleep 0.1; done
    [ -e "$dropin" ] && shadow_is_store || fail "RestoreSSH did not bring the password back"
    grep -q '^systemctl restart enginex-sshd$' "$R/run/shim/systemctl.log" || fail "RestoreSSH: $(cat "$R/run/shim/systemctl.log")"
    step "  RestoreSSH: drop-in and /etc/shadow back; ran: $(tr '\n' ';' < "$R/run/shim/systemctl.log")"
    sshd_start
    expect_password "right password after the reboot" "$W/client/password" ok
    expect_password "wrong password after the reboot" "$W/client/wrong" refused
    expect_key "key after the reboot" ok

    step "5. Remove the password: the key still logs in, the password does not."
    post "$W/client/clear.json" "$W/clear-answer.json"
    grep -q '"hasPassword":false' "$W/clear-answer.json" || fail "clear: $(cat "$W/clear-answer.json")"
    step "  answer: $(cat "$W/clear-answer.json")"
    [ ! -e "$D/enginex/ssh-shadow" ] || fail "store left"
    [ "$(sha256sum "$R/etc/shadow" | cut -d' ' -f1)" = "$image_shadow" ] || fail "/etc/shadow is not the image's again"
    ! grep -qE 'Password|Condition' "$dropin" || fail "password still in the drop-in"
    step "  store removed, /etc/shadow is the image's again, drop-in: $(sshd_cmd)"
    sshd_stop; sshd_start
    expect_password "right password after removal" "$W/client/password" refused
    expect_key "key after removal" ok
    sshd_stop

    step "6. Start conditions as systemd evaluates them (the image's line, then the drop-in's)."
    c_image="ConditionFileNotEmpty=$D/enginex/authorized_keys"
    c_pw=("ConditionFileNotEmpty=" "ConditionFileNotEmpty=|$D/enginex/authorized_keys" "ConditionFileNotEmpty=|$D/enginex/ssh-shadow")
    mv "$D/enginex/authorized_keys" "$W/authorized_keys.away"
    systemd-analyze condition "$c_image" >/dev/null 2>&1 && fail "no key, no password: SSH would start"
    step "  no key, no password (image only): does not start"
    cp "$W/client/password" "$D/enginex/ssh-shadow"
    systemd-analyze condition "$c_image" "${c_pw[@]}" >/dev/null 2>&1 || fail "password only: SSH would not start"
    step "  password only (drop-in): starts"
    rm -f "$D/enginex/ssh-shadow"
    systemd-analyze condition "$c_image" "${c_pw[@]}" >/dev/null 2>&1 && fail "drop-in without a key or password: SSH would start"
    step "  drop-in, but neither key nor password: does not start"
    mv "$W/authorized_keys.away" "$D/enginex/authorized_keys"
    systemd-analyze condition "$c_image" >/dev/null 2>&1 || fail "key only: SSH would not start"
    step "  key only (image): starts"

    ! touch "$R/etc/.enginex-494-rw" 2>/dev/null || fail "rootfs became writable"
    ! grep -qF "$(cat "$W/client/password")" "$W/console.log" "$W/sshd.log" "$T" || fail "password in a log"
    kill "$console_pid" 2>/dev/null || :; wait "$console_pid" 2>/dev/null || :
    step "PASS: Gen-1 SSH password (#494): set, login, wrong refused, key beside it, reboot restore, removal"
    exit 0
fi

[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 2; }
[ $# = 3 ] || { sed -n 4p "$0" >&2; exit 2; }
ext2=$(readlink -f "$1") suite=$(readlink -f "$2") W=$3
[ -f "$ext2" ] && [ -x "$suite" ] || { echo "missing rootfs.ext2 or suite" >&2; exit 2; }
[ ! -e "$W" ] || { echo "work dir exists: $W" >&2; exit 2; }
mkdir -p "$W"; W=$(readlink -f "$W")
# The sshd_config the next image ships, and the one in this image (read without mounting it).
python3 -I - "$(dirname "$(readlink -f "$0")")" "$W/sshd_config" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
import az01_packer
open(sys.argv[2], 'wb').write(az01_packer.SSHD_CONFIG)
PY
debugfs -R 'cat /usr/share/enginex/sshd_config' "$ext2" > "$W/image-sshd_config" 2>/dev/null
status=0
unshare -m -n -p -f --propagation private bash "$0" --inside "$ext2" "$suite" "$W" || status=$?
# The namespace is gone: every mount of the sandbox went with it.
if findmnt -rn -o TARGET | grep -q "^$W"; then echo "mounts left under $W" >&2; exit 1; fi
exit $status
