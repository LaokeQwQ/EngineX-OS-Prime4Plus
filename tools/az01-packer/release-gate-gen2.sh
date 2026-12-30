#!/bin/bash
# EngineX OS release gate for the second generation (Gen-2). Build host only, as root, never on a deck:
#   bash tools/az01-packer/release-gate-gen2.sh <previous release .img> <new .img> <new version> [work dir]
# For PRIME 4+ use PRIME4PLUS-<version>-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img.
# For a reroll pass GATE_RELEASE_TAG=v<version>-rN in addition to the numeric <new version>.
#
# The first-generation gate (release-gate.sh) unpacks the images' own rootfs. A Gen-2 deck keeps the official
# read-only rootfs: its *-Update.img is a 128-byte header and a /data bundle (build-data-bundle.py) that
# install.sh puts under /data/enginex and boot-activate.sh switches on at boot (systemd units written to /run,
# the stock engine script bind-mounted over with a launcher that preloads the hook). So the sandbox
# (unshare -m -n -p + chroot, armhf native on an aarch64 host with 32-bit EL0, AZ04 natively as 64-bit) is
# the OFFICIAL 5.4.0 rootfs of the model, extracted from the lab's stock image (GATE_STOCK_IMG or
# $ENGINEX_LAB/fw-5.4.0{,-gen2}/<PREFIX>-<base>-Update.img), mounted read-only, with a real ext4 /data.
#  0. static: both images (header, payload digest, SHA256SUMS, model, version, release tag, ELF machine of every
#     program = the stock Engine's), bundle scripts parse (sh -n); the new bundle is installed on a scratch /data
#     and activated, then the units it generated are audited against the stock rootfs (no hard Requires= on a
#     unit the stock base may drop, Wants/After targets and Exec* commands exist, script tools exist),
#     systemd-analyze verify of them is clean, dynamic programs resolve their libraries in the stock rootfs;
#  1. old: the previous release's image is installed the way the installer does (its install.sh), activated,
#     booted (stream-sync, guardian, edisksd + hook, stock engine script + hook). A local TLS GitHub mock
#     publishes the new release (signed by a throwaway key that replaces the embedded public key in the sandbox
#     copy of the suite, as in the Gen-1 gate); the deck finds it, verifies the signature, downloads the
#     image, checks the signed SHA-256 and installs the bundle itself (no stock updater is involved on Gen-2);
#  2. new: the same /data, rebooted: activation, version, UI pack and user data kept, a stock Engine run that
#     leaves a stale QML cache, then Engine + UI hook (patch / DSP counts, QML probe on AZ0x models that
#     reach their UI), a file from the streamed-Stems folder under /data gets its row in the deck's own library
#     (#451; "/" is read-only in every phase, as on a deck), daemons and WebUI endpoints, the next online update
#     offered, and the five refusals of #239 plus a tampered image (the installer is never run), then an abrupt
#     hard power cut;
#  3. boot2: second boot after the power cut on the same /data (running-sentinel, dirty QML cache purge,
#     settings and library persist, hooks, daemons, clean stop).
# GATE_BACK=1 also boots the previous image and returns to this one on that same data (gate-wayback.sh).
# Exit 0 only when every check passed. Evidence: <work dir>/results.txt and the logs next to it.
# Destructive deck paths are shimmed and logged, never run: systemctl, systemd-run, reboot, kexec,
# encrypt-fs.sh (fscrypt on /data), az01-update (and --erase-data in particular). CAP_SYS_TIME is dropped.
set -euo pipefail
export LC_ALL=C
SELF=$(realpath "$0")
REPO=$(cd "$(dirname "$SELF")/../.." && pwd)
TOOL=$REPO/tools/az01-packer/gen2_gate_tool.py
. "$REPO/rootfs-overlay/usr/libexec/enginex-migration"
. "$REPO/tools/az01-packer/elf-loader-audit.sh"
. "$REPO/tools/az01-packer/deck-root.sh"
. "$REPO/tools/az01-packer/gate-own-import.sh"
. "$REPO/tools/az01-packer/gate-wayback.sh"
PATH_DECK=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

pass() { echo "PASS $*" | tee -a "$W/results.txt"; }
note() { echo "INFO $*" | tee -a "$W/results.txt"; }
fail() { echo "FAIL $*" | tee -a "$W/results.txt"; }
check() { # <name> <command...>: PASS when the command succeeds
    local name=$1; shift
    if "$@" >> "$W/checks.log" 2>&1; then pass "$name"; else fail "$name"; fi
}
json() { # <file> <python expression over j>
    python3 -I -c 'import json,sys; j=json.load(open(sys.argv[1])); sys.exit(0 if eval(sys.argv[2]) else 1)' "$1" "$2"
}
# How many files the hook has for the language, however they stand on the disk (one folder, or English and its differences).
pack_files() { python3 -I "$REPO/tools/ui-mod/pack_delta.py" count "$1" "$LANG_PACK"; }
wait_for() { # <seconds> <command...>
    local end=$((SECONDS + $1)); shift
    until "$@" 2>/dev/null; do [ "$SECONDS" -lt "$end" ] || return 1; sleep 2; done
}
in_root() { chroot "$R" /usr/bin/env -i PATH=$PATH_DECK "$@"; }
check_single_resident_suite() {
    python3 -I - "$1/proc" "${QEMU_INTERP:-}" <<'PY'
import glob, os, sys
proc, qemu = sys.argv[1], sys.argv[2]
ss, extra = 0, []
for p in glob.glob(os.path.join(proc, '[0-9]*/cmdline')):
    try:
        args = [a for a in open(p, 'rb').read().split(b'\0') if a]
    except OSError:
        continue
    vals = [a.decode('utf-8', 'replace') for a in args]
    if qemu and vals and vals[0] == qemu:
        vals = vals[1:]
    head = [os.path.basename(v) for v in vals[:2]]
    if 'stream-sync' in head:
        ss += 1
    for leg in ('rb-bridge', 'enginex-deemixd'):
        if leg in head:
            extra.append(f'{p}:{vals[:3]}')
sys.exit(0 if ss == 1 and not extra else 1)
PY
}
prolink_udp_ports() {
    awk 'NR > 1 { n = split($2, a, ":"); p = toupper(a[n]); if (p == "C350" || p == "C351" || p == "C352") print p }' \
        "$1/proc/net/udp" "$1/proc/net/udp6" 2>/dev/null | sort -u | tr '\n' ' '
}
# TCP listeners of the sandbox's own network namespace (its /proc/net): is any of the hex ports (e.g. 1F90) in LISTEN?
tcp_listening() {
    awk -v ports="$*" 'BEGIN { n = split(ports, p, " "); for (i = 1; i <= n; i++) want[toupper(p[i])] = 1 }
        FNR > 1 && $4 == "0A" { m = split($2, a, ":"); if (toupper(a[m]) in want) found = 1 } END { exit !found }' \
        "$R/proc/net/tcp" "$R/proc/net/tcp6" 2>/dev/null
}
stream_sync_ports_free() { ! tcp_listening 1F90 46A8 1F91 19C3; }  # 8080 web, 18088 remote console (8081 before 5.4.0.6), 6595 embedded deemixd

# Outside systemd boot-activate.sh starts stream-sync (and sshd) itself: that is its chroot branch. On a deck systemd runs the
# unit instead, so stop that copy and let the unit's own start take :8080 / :18088 / :6595. Left running, it wins the bind, the
# unit's copy exits ("address already in use") and the "still running" check sees a dead pid.
stop_activator_stream_sync() {
    in_root /run/gate/pkill -TERM -f 'enginex-suite stream-sync --listen' || :
    check "$PHASE: the stream-sync boot-activate.sh started (no systemd here) is stopped before the unit's own start" \
        wait_for 30 stream_sync_ports_free
}

# The identity fixture is mandatory for every Gen-2 Engine. A missing or mismatched fixture leaves the stock Engine at
# TestApp, and the live-UI checks below must then FAIL instead of being reported as not covered.
set_engine_ui() { ENGINE_UI=1; }

# The stock QML cache one stock Engine run leaves on /data, which the EngineX boot must purge (the 5.3.0.1 deck kept the stock UI).
stock_qml_cached() { find "$W/datamnt" -name "$1" | grep -q .; }  # <cache file name>
stale_cache_seed() { # <cache file name>: 0 = a stock cache is on /data, 1 = nothing was cached (the purge is still exercised)
    local qmlc=$1
    if wait_for "$ENGINE_START" stock_qml_cached "$qmlc"; then
        pass "new: a stock Engine run cached StreamingServices.qml in /data (stale-cache seed)"
    else
        # A stock Engine that never compiled QML is a failure on the armhf models, not a stale cache. Plant the file anyway, so the
        # purge that follows is still exercised, but never report the planted file as the real thing.
        mkdir -p "$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml"
        printf 'stock-qml-cache\n' > "$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml/$qmlc"
        fail "new: the stock Engine run did not cache StreamingServices.qml in /data within ${ENGINE_START}s (a hand-planted file stands in, so the purge is still exercised)"
    fi
}

# The online update has installed: the bundle on /data is the new one. The version alone cannot tell on a same-version -rN
# re-release (old and new both carry <VERSION>), so the release tag and a changed SHA256SUMS decide as well.
update_installed() { # <SHA256SUMS digest of the bundle before the update>
    grep -qx "$NEWV" "$D/version.txt" && grep -qx "$NEWV" "$D/bundle/version.txt" &&
        grep -qx "$RELTAG" "$D/bundle/release-tag" && [ "$1" != "$(sha256sum < "$D/bundle/SHA256SUMS" 2>/dev/null)" ]
}
prolink_udp_50000_50002() { local p; p=$(prolink_udp_ports "$1"); grep -qw C350 <<< "$p" && grep -qw C352 <<< "$p"; }
prolink_udp_closed_and_clean() { [ -z "$(prolink_udp_ports "$1")" ] && [ ! -e "$1/tmp/enginex-prolink.json" ]; }

# --- the model: what differs between the armhf family and AZ04 ---
# BOARD is the device-tree board name; PRODUCT is its uppercase code. The armhf default is 33 edits,
# plus three AUX sites on JP21 or two Mixstream sites on NH08S/NH10. AZ04 has a separate 28-edit table: what the hook does
# for a rekordbox stick there (2026-12-22) wraps functions as on armhf, adds no edit and is checked by name.
model_setup() {
    case $PREFIX in
        SCLIVE4)          BOARD=jp21;  applied=37 ;;
        SCLIVE2)          BOARD=jp20;  applied=34 ;;
        PRIME4PLUS)       BOARD=jc11s; applied=37 ;;
        PRIMEGOPLUS)      BOARD=jp11s; applied=37 ;;
        MIXSTREAMPROPLUS) BOARD=nh08s; applied=36 ;;
        MIXSTREAMPROGO)   BOARD=nh10;  applied=36 ;;
        PRIME4G2)         BOARD=jp24;  applied=29 ;;
        SYSTEMONE)        BOARD=rmz2;  applied=29 ;;
        *) echo "$PREFIX is not a second-generation model" >&2; exit 2 ;;
    esac
    case $PREFIX in
        PRIME4G2|SYSTEMONE) AZ04=1 PROFILE=5.4.0-az04   VARLIB=system/var-lib  ELF_MACHINE=183 GOARCH_PROBE=arm64 ;;
        *)                  AZ04=0 PROFILE=5.4.0-sclive4 VARLIB=system/var/overlay/lib ELF_MACHINE=40 GOARCH_PROBE=arm ;;
    esac
    PRODUCT=$(tr 'a-z' 'A-Z' <<< "$BOARD")
    COMPAT=inmusic,$BOARD
}

# The suite embeds the release public key (#239). The gate cannot sign with the real private key, so the sandbox's
# copy of the binary (the bundle's bin/enginex-suite, in place on /data) gets the throwaway key in its place: the
# key is found by its base64 body (exactly once per embedded key, else this fails), every other byte stays as
# shipped. lenient: at least one listed key (a previous release may predate a rotation).
patch_release_key() { # [lenient]
    local suite=$W/datamnt/enginex/bundle/bin/enginex-suite
    [ -s "$suite" ] || { echo "no $suite"; return 1; }
    cp "$suite" "$suite.swap" || return 1
    python3 -I - "$suite.swap" "$W/signing/embedded.txt" "$SIGN_BODY" "${1:-strict}" <<'PY' || return 1
import sys
path, listing, new, mode = sys.argv[1:5]
data = open(path, 'rb').read()
new = new.encode()
swapped = 0
for line in open(listing):
    if not line.strip():
        continue
    body = line.split()[2].encode()
    if len(body) != len(new):
        sys.exit('key body lengths differ')
    n = data.count(body)
    if n == 0 and mode == 'lenient':
        continue
    if n != 1:
        sys.exit('the embedded release key is in the binary %d times, want 1' % n)
    data = data.replace(body, new)
    swapped += 1
if not swapped:
    sys.exit('none of the listed release keys is in the binary')
open(path, 'wb').write(data)
PY
    chmod 755 "$suite.swap" && mv -f "$suite.swap" "$suite"
}

# Which mock repository the deck asks: the named one, or without a name its own again. The deck saves its settings by itself while we write the
# same file (Engine's screen sends the playhead about a minute after the start), and a save that had read the file before us takes our line away
# or brings it back. So look again until it stays as we want it.
ask_repo() { # <settings.conf> [suffix of the mock repository]
    local want=${2:+github_repo=LaokeQwQ/EngineX-OS-Prime4Plus-$2} n
    for n in 1 2 3 4 5 6; do
        sed -i '\#^github_repo=LaokeQwQ/EngineX-OS-Prime4Plus-#d' "$1"
        [ -z "$want" ] || echo "$want" >> "$1"
        sleep 0.5
        [ "$(grep '^github_repo=LaokeQwQ/EngineX-OS-Prime4Plus-' "$1" || :)" != "$want" ] || return 0
    done
    return 1
}

# A deck refuses an update that does not verify: say why, install nothing (#239). Gen-2 installs the bundle
# itself, so "the installer never ran" is: no systemd-run / az01-update / reboot recorded, the bundle on /data
# unchanged, and no staged image or scratch directory left.
refusal() { # <suffix of the mock repo / release> <message the deck shows>
    local sfx=$1 msg=$2 ui=$W/datamnt/enginex/ui/settings.conf before after
    before=$(sha256sum < "$W/datamnt/enginex/bundle/SHA256SUMS")
    ask_repo "$ui" "$sfx" || :
    : > "$R/tmp/gate-shim.log"
    curl -sf http://127.0.0.1:8080/v1/enginex/update > "$W/$PHASE-$sfx-offer.json" || :
    check "$PHASE: the $sfx release is offered, so the refusal is the signature's" json "$W/$PHASE-$sfx-offer.json" \
        "j.get('updateAvailable') is True and j.get('latestVersion') == 'v$NEXTV-$sfx'"
    curl -sf "http://127.0.0.1:8080/v1/enginex/update?apply=1" > /dev/null || :
    settled() { curl -sf http://127.0.0.1:8080/v1/enginex/update > "$W/$PHASE-$sfx-result.json" 2>/dev/null && json "$W/$PHASE-$sfx-result.json" "not j.get('updating') and j.get('error')"; }
    wait_for 900 settled || :
    check "$PHASE: the $sfx release is refused: $msg" json "$W/$PHASE-$sfx-result.json" "j.get('error') == '$msg' and not j.get('updating')"
    after=$(sha256sum < "$W/datamnt/enginex/bundle/SHA256SUMS")
    check "$PHASE: the $sfx release: install.sh never ran, the bundle is unchanged, no image kept" \
        bash -c "! grep -qE 'systemd-run|az01-update|reboot|systemctl' '$R/tmp/gate-shim.log' && [ '$before' = '$after' ] &&
                 test ! -e '$W/datamnt/az01-update.img' && test ! -e '$W/datamnt/az01-update.img.part' &&
                 test -z \"\$(find '$W/datamnt/enginex' -maxdepth 1 \\( -name '.ota-bundle-*' -o -name '.install-*' \\) | head -1)\""
    ask_repo "$ui" || :
}

# One unit of the generated set (and its drop-ins), as systemd would run it.
UD=/run/systemd/system
run_unit() { # <unit name> [drop-in...]: ExecStart under the unit's Environment (stdout: the command's)
    local files=("$R$UD/$1") cmd
    local -a envs
    [ -e "${files[0]}" ] || files=("$R/lib/systemd/system/$1")
    shift
    local f; for f in "$@"; do [ -e "$f" ] && files+=("$f"); done
    mapfile -d '' envs < <(python3 -I "$TOOL" unit-env --root "$R" "${files[@]}")
    read -ra cmd <<< "$(python3 -I "$TOOL" unit-exec "${files[@]}" --key ExecStart | tail -1 | sed 's/^[-@+!:]*//')"
    # shellcheck disable=SC2086
    in_root ${RUN_EXTRA:-} "${envs[@]}" "${cmd[@]}"
}
unit_env_array() { mapfile -d '' "$1" < <(python3 -I "$TOOL" unit-env --root "$R" "${@:2}"); }

seed_realistic_data() {
    # Stock first boot leaves these Engine databases and account state on /data;
    # keep them beside the installed bundle so the gate exercises the same
    # replacement and rollback pressure as a used deck.  The larger media file
    # is EngineX-owned test content and is removed with the gate work directory.
    local e="$W/datamnt/AppDataUser/AIR Music Technology/Engine"
    mkdir -p "$e/Engine Library/Database2" "$e/.cache/qml" "$W/datamnt/Music"
    python3 -I - "$e/Engine Library/Database2" <<'PY'
import pathlib, sqlite3, sys
root = pathlib.Path(sys.argv[1])
for name, ddl in {
    'fsm.db': 'create table if not exists fsm (id integer primary key, path text)',
    'hm.db': 'create table if not exists History (id integer primary key, title text)',
}.items():
    db = sqlite3.connect(root / name)
    db.execute(ddl)
    db.commit()
    db.close()
PY
    printf '{}\n' > "$W/datamnt/StreamingAccounts.json"
    printf 'stock-qml-cache\n' > "$e/.cache/qml/stock.qmlc"
    dd if=/dev/zero of="$W/datamnt/Music/typical-user-track.flac" bs=1M count=8 status=none
}

# --- phase: one boot of the stock rootfs with /data, PID 1 of its own pid + mount namespace ---
phase() {
    local name=$1 R=$W/root
    PHASE=$name
    mount --make-rprivate /
    mount --bind "$W/stock" "$R"
    mount -o remount,ro,bind "$R"
    for d in tmp run dev sys media; do mount -t tmpfs tmpfs "$R/$d"; done
    if [ -d "$R/var/volatile" ]; then
        mount -t tmpfs tmpfs "$R/var/volatile"
        mkdir -p "$R/var/volatile/log" "$R/var/volatile/tmp" "$R/var/volatile/cache"
    fi
    for n in null zero full urandom random; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
    mkdir -p "$R/dev/pts" "$R/dev/shm" "$R/run/gate" "$R/sys/firmware/devicetree/base/chosen" \
        "$R/sys/devices/system/cpu" "$R/sys/devices/platform/ffb10000.efuse" "$R/sys/devices/platform/ffb40000.efuse" \
        "$R/media/az01-internal"
    printf '%s' "$PRODUCT" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
    printf 'enginex-gate-%s\n' "$PRODUCT" > "$R/sys/firmware/devicetree/base/serial-number"
    printf '1\n' > "$R/sys/firmware/devicetree/base/inmusic,az01-pcb-rev"
    printf 'r1\n' > "$R/sys/firmware/devicetree/base/inmusic,az01-pcb-suffix"
    printf '1\n' > "$R/sys/firmware/devicetree/base/inmusic,az05-pcb-rev"
    printf 'r1\n' > "$R/sys/firmware/devicetree/base/inmusic,az05-pcb-suffix"
    printf '1\n' > "$R/sys/firmware/devicetree/base/chosen/inmusic,internal-sd-fitted"
    printf 'enginex-gate\n' > "$R/sys/firmware/devicetree/base/chosen/u-boot,version"
    if [ "$AZ04" = 0 ]; then
        local second=az05
        [ "$PREFIX" = PRIME4PLUS ] && second=az01
        printf '%s\0inmusic,%s\0rockchip,rk3288\0' "$COMPAT" "$second" > "$R/sys/firmware/devicetree/base/compatible"
    else
        printf '%s\0rockchip,rk3588\0' "$COMPAT" > "$R/sys/firmware/devicetree/base/compatible"
    fi
    for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done
    mount --bind "$W/datamnt" "$R/data"
    mkdir -p "$W/datamnt/$VARLIB"
    mount --bind "$W/datamnt/$VARLIB" "$R/var/lib"
    mount --bind "$W/drive" "$R/media/az01-internal"
    mount --bind "$W/hosts" "$R$(chroot "$R" /bin/readlink -f /etc/hosts)"
    local bundle; bundle=$R$(chroot "$R" /bin/readlink -f /etc/ssl/certs/ca-certificates.crt)
    cat "$bundle" "$W/tls/ca.pem" > "$W/$name-ca.crt"
    mount --bind "$W/$name-ca.crt" "$bundle"
    # Deck-destructive commands: record and succeed.
    cp "$REPO/tools/az01-packer/gate-record.sh" "$R/run/gate/record"
    printf '#!/bin/sh\necho "SHIM $0 $*" >> /tmp/gate-shim.log\n' > "$R/run/gate/planck"
    printf '#!/bin/sh\necho "SHIM az01-update $*" >> /tmp/gate-shim.log\ncase " $* " in *" --erase-data "*) echo "SHIM refused $0 $*" >> /tmp/gate-shim.log; exit 1 ;; esac\nexit 0\n' > "$R/run/gate/az01-update"
    # The stock Engine may fork TestAppLauncher and the chroot's pkill must see those children through the
    # sandbox /proc.  Keep a narrow deck-side shim ahead of the stock pkill so cleanup cannot affect the host.
    cat > "$R/run/gate/pkill" <<'SH'
#!/bin/sh
[ "$2" = -f ] || exec /usr/bin/pkill "$@"
rc=1
for c in /proc/[0-9]*/cmdline; do
    pid=${c#/proc/}; pid=${pid%/cmdline}
    cmd=$(tr '\0' ' ' < "$c" 2>/dev/null) || continue
    [ "$pid" = "$$" ] || ! printf '%s\n' "${cmd% }" | grep -Eq -- "$3" || { kill "$1" "$pid" && rc=0; }
done
exit "$rc"
SH
    chmod 755 "$R/run/gate/"*
    mkdir -p "$W/frame" "$R/run/gate/frames"
    mount --bind "$W/frame" "$R/run/gate/frames"
    cp "$W/bin/gen2-identity.so" "$R/run/gate/gen2-identity.so"
    chmod 755 "$R/run/gate/gen2-identity.so"
    local p
    for p in /usr/sbin/kexec /usr/bin/systemctl /bin/systemctl /usr/bin/systemd-run /sbin/reboot /usr/Engine/Scripts/encrypt-fs.sh; do
        p=$(chroot "$R" /bin/readlink -f "$p") && [ -e "$R$p" ] && ! mountpoint -q "$R$p" && mount --bind "$R/run/gate/record" "$R$p" || :
    done
    [ -e "$R/usr/bin/planck-remote-screen" ] && mount --bind "$R/run/gate/planck" "$R/usr/bin/planck-remote-screen" || :  # the AZ04 base has none
    mount --bind "$R/run/gate/az01-update" "$R/usr/sbin/az01-update"
    # A real /proc (the suite's lock and work-directory checks read /proc/<pid>), but the boot scripts must not
    # tune the host: its sysctls and IRQs are covered by tmpfs, and /sys is empty but for the device tree.
    mount -t proc proc "$R/proc"
    mount -t tmpfs tmpfs "$R/proc/sys"
    mkdir -p "$R/proc/sys/net/core" "$R/proc/sys/net/ipv4" "$R/proc/sys/vm" "$R/proc/sys/fs"
    for k in net/core/rmem_max net/core/wmem_max net/core/somaxconn net/ipv4/tcp_rmem net/ipv4/tcp_wmem vm/swappiness fs/file-max; do
        echo 0 > "$R/proc/sys/$k"
    done
    # Engine aborts without the deck's serial IRQ ("No IRQ matching 'ttyS0'") and pins it to CPU 0.
    printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' > "$R/run/gate/interrupts"
    mount --bind "$R/run/gate/interrupts" "$R/proc/interrupts"
    mount -t tmpfs tmpfs "$R/proc/irq"
    mkdir "$R/proc/irq/41"
    printf 'f\n' > "$R/proc/irq/41/smp_affinity"
    printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"
    mkdir "$R/proc/irq/42"
    printf 'f\n' > "$R/proc/irq/42/smp_affinity"
    printf '0-3\n' > "$R/proc/irq/42/smp_affinity_list"
    mkdir "$R/proc/irq/43"
    printf 'f\n' > "$R/proc/irq/43/smp_affinity"
    printf '0-3\n' > "$R/proc/irq/43/smp_affinity_list"
    mkdir -p "$R/run/dbus" "$R/tmp"
    local B=/data/enginex/bundle
    check "$name: the root file system is read-only, as on a deck" deck_root_readonly "$R"

    case $name in
    old)
        # The installer's step: unpack the previous release's image and run its install.sh on a blank /data.
        mkdir -p "$R/tmp/old-install"
        tail -c +129 "$OLD_IMG" | tar -xzf - -C "$R/tmp/old-install"
        check "old: install.sh of $OLDV installs the bundle on a blank /data" in_root /bin/sh "/tmp/old-install/$(ls "$R/tmp/old-install")/install.sh"
        rm -rf "$R/tmp/old-install"
        check "old: version $OLDV installed" grep -qx "$OLDV" "$D/version.txt"
        # The isolated network serves only GitHub; keep the updater on its mock, including after a refusal.
        printf 'lang=%s\ngithub_mirror=off\n' "$LANG_PACK" > "$D/ui/settings.conf"
        # User data the update must keep: an SSH key, a setting, a state file, a track on /data.
        printf 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEngineXGateKeyOnlyNotARealKey000000 gate-key\n' > "$D/authorized_keys"
        mkdir -p "$D/state" "$W/datamnt/Music"
        echo gate > "$D/state/gate-marker"; echo track > "$W/datamnt/Music/user_track.flac"
        if old_verifies_signatures; then
            note "old: the previous release verifies update signatures: its updater is driven, with the sandbox key"
            check "old: the suite carries a release key (swapped for the throwaway key in this sandbox)" patch_release_key lenient
        else
            fail "old: the previous release predates signed updates; it cannot take a signed Gen-2 update here"
        fi
        ;;
    new)
        # What a deck does on its next boot: nothing to install, the bundle from the previous phase's OTA is on /data.
        check "new: version.txt is $NEWV" grep -qx "$NEWV" "$D/version.txt"
        check "new: bundle/version.txt is $NEWV" grep -qx "$NEWV" "$D/bundle/version.txt"
        check "new: bundle/release-tag is $RELTAG" grep -qx "$RELTAG" "$D/bundle/release-tag"
        check "new: .pack-version is $NEWV" grep -qx "$NEWV" "$D/ui/.pack-version"
        check "new: SSH key kept across the update" grep -q gate-key "$D/authorized_keys"
        check "new: settings, state and the user's track kept across the update" bash -c "grep -qx 'lang=$LANG_PACK' '$D/ui/settings.conf' && test -s '$D/state/gate-marker' && test -s '$W/datamnt/Music/user_track.flac'"
        check "new: the internal drive's Engine Library is mounted at /media/az01-internal" test -s "$R/media/az01-internal/Engine Library/Database2/m.db"
        check "new: the update left the install generation committed (.install-done or cleaned), no .install-old" test ! -e "$D/.install-old"
        check "new: the suite carries a release key (swapped for the throwaway key in this sandbox)" patch_release_key
        ;;
    back|forward)
        wayback_install || return 1
        ;;
    boot2)
        check "boot2: version.txt stays $NEWV" grep -qx "$NEWV" "$D/version.txt"
        check "boot2: .pack-version stays $NEWV" grep -qx "$NEWV" "$D/ui/.pack-version"
        check "boot2: SSH key preserved across power cut" grep -q gate-key "$D/authorized_keys"
        check "boot2: upfader_echo=1 persisted across power cut" grep -qx 'upfader_echo=1' "$D/ui/settings.conf"
        check "boot2: internal drive Engine Library intact across power cut" python3 -I -c 'import sqlite3,sys; sys.exit(0 if sqlite3.connect(sys.argv[1]).execute("select count(*) from Track").fetchone()[0] == 8 else 1)' "$R/media/az01-internal/Engine Library/Database2/m.db"
        check "boot2: the suite still carries the sandbox key" bash -c "grep -qaF '$SIGN_BODY' '$D/bundle/bin/enginex-suite'"
        ;;
    esac

    # Activation as the ALSA boot hook triggers it (the hook step itself is test_sclive4_bootstrap.sh stage 1):
    # units to /run, the stock engine script bind-mounted over with the launcher, drop-ins for engine and edisksd.
    check "$name: boot-activate.sh switches the bundle on" in_root "$B/boot-activate.sh"
    check "$name: the stock engine script is wrapped with engine-ui-guard launch" grep -Fq "$B/bin/engine-ui-guard launch /usr/Engine/Engine" "$R/usr/Engine/Scripts/engine"
    check "$name: the stream-sync, guardian and engine drop-in units exist" bash -c "test -s '$R$UD/enginex-stream-sync.service' && test -s '$R$UD/engine-guardian.service' && test -s '$R$UD/engine.service.d/99-enginex.conf'"
    check "$name: the update hook is preloaded for az01-update in the engine script" grep -Fq "LD_PRELOAD=\"/data/enginex/bundle/lib/libengine-ui-hook.so\" /usr/sbin/az01-update" "$R/usr/Engine/Scripts/engine"
    check "$name: the bundle is for this CPU (ELF machine $ELF_MACHINE) and so is the stock Engine" bash -c "
        [ \"\$(readelf -h '$R/usr/Engine/Engine' | sed -n 's/.*Machine: *//p')\" = '$ELF_NAME' ] &&
        [ \"\$(readelf -h '$R$B/bin/enginex-suite' | sed -n 's/.*Machine: *//p')\" = '$ELF_NAME' ]"
    local ui=$D/ui
    # --- boot: everything the units start, in the order systemd would ---
    local engine_dropin=$R$UD/engine.service.d/99-enginex.conf
    chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile >> "$W/$name-boot.log" 2>&1 || chroot "$R" /usr/bin/dbus-daemon --system --fork || :

    stop_activator_stream_sync
    declare -A pid
    run_unit enginex-stream-sync.service > "$W/$name-stream-sync.log" 2>&1 & pid[stream-sync]=$!
    run_unit engine-guardian.service > "$W/$name-boot-guardian.log" 2>&1 & pid[boot-guardian]=$!
    if [ "$name" = new ]; then
        # No udev here: edisksd quits after "Failed to get initial devices"; binding every symbol of the preloaded
        # hook at start is the check (the mount path is tools/edisksd-hook/test_edisksd_hook.c --mounts).
        RUN_EXTRA=LD_BIND_NOW=1 run_unit edisksd.service "$R$UD/edisksd.service.d/99-enginex.conf" > "$W/new-edisksd.log" 2>&1 &
        check "new: engine-guardian --watch (retired database watch) exits 0" in_root "$B/bin/engine-guardian" --watch
        check "new: perf-tune" in_root ENGINEX_PROC_ROOT=/proc ENGINEX_SYS_ROOT=/sys "$B/bin/enginex-perf-tune"
        check "new: 8 MiB TCP buffers" grep -qx '4096 131072 8388608' "$R/proc/sys/net/ipv4/tcp_rmem"
    fi
    local -a engine_env
    unit_env_array engine_env "$R$UD/engine.service.d/99-enginex.conf"
    engine_env=(HOME=/tmp/enginex-engine-home MESA_SHADER_CACHE_MAX_SIZE=32M QML_DISABLE_DISK_CACHE=1
        QT_QPA_PLATFORM=offscreen MALLOC_ARENA_MAX=1 LD_LIBRARY_PATH=/usr/qt/lib)
    local engine_preload="/run/gate/gen2-identity.so:$B/lib/libengine-ui-hook.so"
    local want=0
    if [ "$name" = new ]; then
        # The 5.3.0.1 deck kept the stock UI (2026-11-05): Engine 5.x once ran without the pack, and its forced QML
        # disk cache in /data outlived every later boot with it. Seed that cache with one stock run (safe-mode).
        : > "$ui/safe-mode"
        in_root "${engine_env[@]}" LD_PRELOAD="$engine_preload" /usr/Engine/Engine -d0 > "$W/new-stock-engine.log" 2>&1 &
        local stock=$! qmlc
        qmlc=$(printf '%s' :/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/StreamingServices.qml | sha1sum | cut -c1-40).qmlc
        ! stale_cache_seed "$qmlc" || sleep 20
        # The sandbox starts Engine through /usr/bin/env, so its full command line does not begin with
        # /usr/Engine/Engine.  Kill the exact process we started before the real Engine boot, otherwise
        # the second launch sees the stock display lock and exits with "another process running".
        kill -TERM "$stock" 2>/dev/null || :
        in_root /run/gate/pkill -TERM -f '(/usr/Engine/Engine|TestAppLauncher)' || :
        (sleep 60; in_root /run/gate/pkill -KILL -f '(/usr/Engine/Engine|TestAppLauncher)') & local reaper=$!
        wait "$stock" 2>/dev/null || :
        kill "$reaper" 2>/dev/null || :
        note "new: stale QML cache seeded: $(find "$W/datamnt" -name '*.qmlc' | wc -l) .qmlc files"
        # Engine's test launcher can leave a display guard under /tmp or /run after the parent exits.
        # Both trees are sandbox tmpfs mounts, so clear only lock-named files before the next boot.
        find "$R/tmp" "$R/run" -type f \( -name '*lock*' -o -name '*Lock*' \) -delete 2>/dev/null || :
        rm -f "$ui/safe-mode" "$ui/boot-count" "$ui/boot-token" "$R/tmp/engine_runguard.lock" "$R/tmp/engine-quit-reason"
        want=$(pack_files "$ui/packs")
        mkdir -p "$ui/packs/$LANG_PACK/Skins/Common/Items"
        cp "$REPO/tools/az01-packer/gate-ui-probe.qml" "$ui/packs/$LANG_PACK/Skins/Common/Items/QmlWarnings.qml"
        own_import_file "$W/datamnt"
    elif [ "$name" = boot2 ]; then
        want=$(pack_files "$ui/packs")
    fi
    if wayback_phase; then wayback_setup "$B/bin"; fi
    # engine.service's ExecStartPre, in order ("-" ones may fail).
    local line
    while IFS= read -r line; do
        local opt=0; case $line in -*) opt=1 ;; esac
        line=${line#[-@+!:]}
        # shellcheck disable=SC2086
        if in_root "${engine_env[@]}" $line >> "$W/$name-boot.log" 2>&1; then :; elif [ $opt = 0 ]; then fail "$name: ExecStartPre $line"; fi
    done < <(python3 -I "$TOOL" unit-exec "$engine_dropin" --key ExecStartPre)
    rm -f "$R/tmp/engine-quit-reason"
    if [ "$name" = new ]; then
        # #56: without a TIDAL account Engine 5.x opens the Engine DJ Profile login instead of the local gateway.
        check "new: engine-ui-guard pre left Engine a TIDAL account on a fresh /data (#56)" \
            python3 -I -c 'import json,sys; a=json.load(open(sys.argv[1])); sys.exit(json.loads(a["TIDAL"])["providerType"] != "TIDAL")' "$W/datamnt/StreamingAccounts.json"
    elif [ "$name" = boot2 ]; then
        check "boot2: engine-ui-guard purged dirty QML cache after power cut (#140)" \
            test ! -e "$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml/powercut-truncated.qmlc" -a ! -e "$ui/qml-cache/powercut-truncated.qmlc"
        check "boot2: healthy boot before power cut did not trigger safe-mode (#140)" \
            bash -c "test ! -e '$ui/safe-mode' && test \"\$(cat '$ui/boot-count')\" = 1"
        check "boot2: running-sentinel re-armed for second boot (#140)" test -e "$ui/running-sentinel"
    fi
    local svc_cmd
    read -ra svc_cmd <<< "$(python3 -I "$TOOL" unit-exec "$engine_dropin" --key ExecStart | tail -1 | sed 's/^[-@+!:]*//')"
    # ExecStart= is "<guard> service /usr/Engine/Scripts/runengine"; the sandbox runs the engine script itself,
    # as the Gen-1 gate does: runengine's setup-prerequisites.sh tunes the host.
    in_root "${engine_env[@]}" ENGINEX_UI_HOOK="$engine_preload" LD_PRELOAD="$engine_preload" \
        "${svc_cmd[0]}" service /usr/Engine/Scripts/engine "$PRODUCT" > "$W/$name-engine.log" 2>&1 & pid[engine]=$!
    check "$name: stream-sync listens on :8080" wait_for 120 curl -sf -o /dev/null http://127.0.0.1:8080/v1/enginex/ui
    local log=$W/$name-engine.log
    check "$name: UI hook loaded the $LANG_PACK pack" wait_for "$ENGINE_START" grep -aq "packs/$LANG_PACK: [0-9]* files" "$log"
    # A Mod brings copies of the screens of the version its author had. The new version has to know the screens of the one before, or
    # such a Mod loses what is new on them, or does not come up (tools/ui-mod/page_history.py, pkg/mods).
    if [ "$name" = old ]; then
        rm -rf "$W/old-pages"
        cp -a "$ui/packs/en" "$W/old-pages" || :
    elif [ "$name" = new ]; then
        check "new: the screens of $OLDV are known, a Mod made for it keeps working" \
            python3 -I "$REPO/tools/ui-mod/page_history.py" check "$ui/packs/pages.json.gz" "$ui/packs/en" "$W/old-pages"
    fi
    in_root "${engine_env[@]}" "$B/bin/engine-ui-guard" post >> "$W/$name-boot.log" 2>&1 || :
    if wayback_phase; then
        wayback_observe "$B/bin/engine-ui-guard"
        return
    fi
    local run_seconds=$ENGINE_SECONDS
    [ "$name" != boot2 ] || run_seconds=$BOOT2_SECONDS
    sleep "$run_seconds"
    # The probe's picture is there when Engine has drawn its next frame; on a busy host that can be later than run_seconds.
    [ "$name" = old ] || wait_for 60 grep -aq 'SCPROBE screenshot|' "$log" || :
    if [ "$name" != old ] && [ -s "$W/frame/enginex-gate-ui.png" ]; then
        cp "$W/frame/enginex-gate-ui.png" "$W/$name-engine.png"
    fi
    local ENGINE_UI=1
    set_engine_ui "$log"
    [ "$name" != new ] || : > "$W/new-engine-ui"
    if [ "$name" != old ]; then
        check "$name: EngineX generated private QML bytecode" \
            bash -c "find '$ui/qml-cache' -name '*.qmlc' -print -quit 2>/dev/null | grep -q ."
        check "$name: stock's shared QML cache contains no EngineX bytecode" \
            bash -c "! find '$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml' -name '*.qmlc' -print -quit 2>/dev/null | grep -q ."
    fi
    if [ "$name" = old ]; then
        check "old: the previous release's hook matched Engine $PROFILE" grep -aq "engine-ui-hook: Engine $PROFILE" "$log"
        check "old: the previous release's hook applied Engine patches" bash -c "test \"\$(grep -ac 'engine-ui-hook: applied 0x' '$log')\" -gt 0"
        check "old: no Engine crash" bash -c "! grep -aE 'Crash with|Unknown exit code' '$log'"
    fi

    if [ "$name" != old ]; then
        engine_checks "$name" "$log" "$want"
    fi
    if [ "$name" = new ]; then own_library_import "$log" "$W/datamnt"; fi
    if [ "$name" = new ]; then new_function_checks "$log"; fi

    if [ "$name" != old ]; then
        # This image must not be offered the release it was built for (a same-version re-release has the tag
        # v<version>-rN, newer than <version> alone).
        ask_repo "$D/ui/settings.conf" installed || :
        curl -sf http://127.0.0.1:8080/v1/enginex/update > "$W/$name-update-installed.json" || :
        ask_repo "$D/ui/settings.conf" || :
        check "$name: the installed release $RELTAG is not offered again" json "$W/$name-update-installed.json" \
            "j.get('currentVersion') == '$NEWV' and j.get('latestVersion') == '$RELTAG' and j.get('updateAvailable') is False"
    fi
    # The online update, exactly as Settings -> Update does it.
    local cur=$OLDV tag=$RELTAG asset
    [ "$name" = old ] || { cur=$NEWV; tag=v$NEXTV; }
    asset=$(cat "$W/mock/asset-$name")
    curl -sf http://127.0.0.1:8080/v1/enginex/update > "$W/$name-update.json" || :
    check "$name: /v1/enginex/update offers $tag over $cur" json "$W/$name-update.json" \
        "j.get('repo') == 'LaokeQwQ/EngineX-OS-Prime4Plus' and j.get('currentVersion') == '$cur' and j.get('latestVersion') == '$tag' and j.get('updateAvailable') is True and j.get('downloadUrl') == 'https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/$tag/$asset'"
    check "$name: Engine still running before the update" bash -c "! grep -aqE 'Crash with|SOFT RESET' '$log'"
    if [ "$name" = new ]; then
        # Releases the deck must refuse, each a mock release of its own (#239), and a tampered image.
        refusal unsigned 'update refused: this release is not signed'
        refusal badsig 'update refused: the release signature is not valid'
        refusal edited 'update refused: the release signature is not valid'
        refusal tampered 'update refused: the file does not match the signed checksum'
        refusal r3 'update refused: the signature is for a different release'
        curl -sf http://127.0.0.1:8080/v1/enginex/update > "$W/$name-update.json" || :
        check "$name: after the refusals the signed $tag is offered again" json "$W/$name-update.json" \
            "j.get('latestVersion') == '$tag' and j.get('updateAvailable') is True"
        cp "$R/tmp/gate-shim.log" "$W/new-shim.log" 2>/dev/null || :
        : > "$W/new-powercut.ready"
        sleep 300
        return
    fi
    : > "$R/tmp/gate-shim.log"
    local before_sum; before_sum=$(sha256sum < "$D/bundle/SHA256SUMS")
    curl -sf "http://127.0.0.1:8080/v1/enginex/update?apply=1" > "$W/$name-apply.json" || :
    if [ "$name" = old ]; then
        # Gen-2: the deck verifies the signature, downloads the image itself, compares its SHA-256 with the signed
        # list, unpacks the bundle and runs its install.sh; then it asks systemd to re-activate (shimmed).
        check "old: the signed update was verified, downloaded and installed (bundle replaced by $NEWV, release tag $RELTAG)" \
            wait_for "$UPDATE_TIMEOUT" update_installed "$before_sum"
        check "old: the new bundle is the signed one (release tag $RELTAG)" grep -qx "$RELTAG" "$D/bundle/release-tag"
        check "old: SHA256SUMS of the installed bundle changed and verifies" bash -c "[ '$before_sum' != \"\$(sha256sum < '$D/bundle/SHA256SUMS')\" ] && cd '$D/bundle' && grep -v ' bin/enginex-suite\$' SHA256SUMS | sha256sum -c --ignore-missing --quiet"
        check "old: the deck asked systemd to re-activate (shimmed systemd-run)" wait_for 60 grep -q 'systemd-run' "$R/tmp/gate-shim.log"
        check "old: no stock updater was involved (no az01-update, no UpdateFromUrl)" \
            bash -c "! grep -q 'az01-update\|planck-remote-screen' '$R/tmp/gate-shim.log' && ! grep -aq 'Starting update from url' '$log'"
        check "old: no image left on /data after the install" test ! -e "$W/datamnt/az01-update.img"
        check "old: the user's SSH key, settings, state and track survived the installation" bash -c "grep -q gate-key '$D/authorized_keys' && grep -qx 'lang=$LANG_PACK' '$D/ui/settings.conf' && test -s '$D/state/gate-marker' && test -s '$W/datamnt/Music/user_track.flac'"
        check "old: install.sh did not leave a scratch directory or a half swap" \
            bash -c "test -z \"\$(find '$D' -maxdepth 1 \\( -name '.ota-bundle-*' -o -name '.bundle.*' -o -name '.install-old' \\) | head -1)\""
        note "old: the tampered-image and bad-signature refusals are exercised by the new release's updater (new phase)"
    elif [ "$name" = boot2 ]; then
        check "boot2: the next online update is offered (signed v$NEXTV)" json "$W/boot2-update.json" "j.get('updateAvailable') is True"
        in_root "${engine_env[@]}" SERVICE_RESULT=success "$B/bin/engine-ui-guard" stop >> "$W/boot2-boot.log" 2>&1 || :
        check "boot2: clean stop clears running-sentinel (#140)" test ! -e "$ui/running-sentinel"
    fi
    cp "$R/tmp/gate-shim.log" "$W/$name-shim.log" 2>/dev/null || :
}

engine_checks() { # <phase> <engine log> <want pack files>
    local name=$1 log=$2 want=$3 files label
    check "$name: Engine hook matched Engine $PROFILE" grep -aq "engine-ui-hook: Engine $PROFILE" "$log"
    check "$name: $EXPECT_APPLIED Engine patches applied" test "$(grep -ac 'engine-ui-hook: applied 0x' "$log")" -eq "$EXPECT_APPLIED"
    check "$name: $EXPECT_DSP DSP guards installed" grep -aq "engine-ui-hook: $EXPECT_DSP DSP guards/transitions installed" "$log"
    check "$name: SQLite hooks installed" grep -aq 'engine-ui-hook: SQLite open/open_v2 hooks installed' "$log"
    # The rekordbox half of the hook redirects functions, so its parts are not among the edits counted above.
    local part
    for part in 'rekordbox analysis for streamed tracks enabled' 'rekordbox stage fill for drive tracks enabled' \
                'rekordbox browse SQLite hooks installed' 'rekordbox native row metadata enabled' \
                'Stems rows in the rekordbox folders enabled'; do
        check "$name: $part" grep -aqF "engine-ui-hook: $part" "$log"
    done
    check "$name: Color FX channel knobs installed (SweepFxControl slot patch)" grep -aqF 'engine-ui-hook: Color FX channel knobs installed' "$log"
    check "$name: no Engine crash" bash -c "! grep -aE 'Crash with|Unknown exit code' '$log'"
    check "$name: real Engine screenshot captured" test -s "$W/$name-engine.png"
    local v; for v in "${!pid[@]}"; do
        check "$name: $v still running after ${ENGINE_SECONDS}s" kill -0 "${pid[$v]}"
    done
    check "$name: single 3-in-1 stream-sync daemon running (0 standalone rb-bridge/deemixd)" check_single_resident_suite "$R"
    check "$name: Pro DJ Link UDP 50000-50002 closed when prolink_share=0" test -z "$(prolink_udp_ports "$R")"
    curl -sf http://127.0.0.1:6595/healthz > "$W/$name-deemixd.json" || :
    if [ "${GATE_DEEMIXD_LAZY:-0}" = 1 ] && [ ! -s "$W/$name-deemixd.json" ]; then
        note "$name: embedded deemixd is intentionally lazy; /healthz is deferred until first Deezer download"
    else
        check "$name: embedded deemixd /healthz" json "$W/$name-deemixd.json" "j.get('ok') is True"
    fi
    curl -sf http://127.0.0.1:8080/v1/enginex/ui > "$W/$name-ui.json" || :
    check "$name: GET /v1/enginex/ui reports $NEWV" json "$W/$name-ui.json" "j.get('version') == '$NEWV'"
    check "$name: render probe reported (Settings -> Services, About)" wait_for "$ENGINE_START" grep -aq 'SCPROBE done|' "$log"
        files=$(sed -n "s|.*packs/$LANG_PACK: \([0-9]*\) files.*|\1|p" "$log" | awk '{s += $1} END {print s + 0}')
        check "$name: UI hook replaced all $want pack files + the gate probe (got ${files:-0})" test "${files:-0}" -ge $((want + 1)) -a "$want" -gt 0
        check "$name: main UI acknowledged the current boot attempt without fallback (#140)" \
            wait_for "$ENGINE_START" bash -c 'test -s "$1/boot-ready" && cmp -s "$1/boot-token" "$1/boot-ready" && test ! -e "$1/safe-mode"' sh "$D/ui"
        check "$name: render probe ran without errors" bash -c "! grep -aq 'SCPROBE error|' '$log'"
        check "$name: boot splash unlocked and dismissed (#140)" grep -aqF 'SCPROBE splash|0|1|' "$log"
        check "$name: Source Demo Tracks and Sampler Content connect without freeze" grep -aqF 'SCPROBE demosource|1|1|' "$log"
        check "$name: TrackList artwork has a synchronous placeholder" grep -aqF 'SCPROBE trackart|1|1|' "$log"
        label=$(grep -ao 'SCPROBE entry|[^|]*|Deezer|1|' "$log" | head -1 | cut -d'|' -f2) || :
        check "$name: Settings -> Services -> Streaming shows the pack's Deezer row" test -n "$label"
        check "$name: Streaming shows stock SoundCloud once (#484)" test "$(grep -acF "SCPROBE entry|$label|SoundCloud|1|" "$log")" -eq 1
        check "$name: Streaming shows SoundCloud (EngineX) once (#484)" test "$(grep -acF "SCPROBE entry|$label|SoundCloud (EngineX)|1|" "$log")" -eq 1
        check "$name: Streaming shows Beatport once (stock row hidden)" test "$(grep -acF "SCPROBE entry|$label|Beatport|1|" "$log")" -eq 1
        check "$name: Streaming hides stock Tidal" bash -c "! grep -aqF 'SCPROBE entry|$label|Tidal|1|' '$log'"
        check "$name: About shows EngineX OS $NEWV" grep -aqF "SCPROBE version|EngineX OS $NEWV " "$log"
    check "$name: Engine finds that numbers too small to be normal count as zero (#506)" bash -c "! grep -aqF 'Flush to zero not applied' '$log'"
    check "$name: no QML load errors" bash -c "! grep -aE 'Type [A-Za-z_][A-Za-z0-9_]* unavailable|PropertyChanges does not support creating|state-specific objects|is not a type|is not installed|Cannot assign to non-existent|Expected token|Syntax error|QQmlComponent: Component is not ready|failed to load component|possible QQuickItem::polish\\(\\)|called polish\\(\\) inside updatePolish' '$log'"
}

new_function_checks() { # <engine log>
    local log=$1
    check "new: Settings -> Services has the Live Stream entry (#50)" grep -aqF 'SCPROBE tile|ControlCenter_LiveStream|1|' "$log" || :
        check "new: Control Center has the waveform style tile (#45)" grep -aqF 'SCPROBE tile|ControlCenter_WaveformStyle|1|' "$log" || :
        if [ "$AZ04" = 1 ]; then
            # AZ04 exposes transition FX through hardware controls. The software tile is
            # absent by design; the former console expectation was armhf-only.
            check "new: AZ04 hardware has no software Fader Echo tile (#52)" bash -c "grep -aqF 'SCPROBE tile|ControlCenter_StockFaderEcho|0|' '$log' && grep -aqF 'SCPROBE tile|ControlCenter_UpfaderEcho|0|' '$log'"
        else
            check "new: Control Center uses stock Fader Echo tile without duplicate on console $PRODUCT (#52)" bash -c "grep -aqF 'SCPROBE tile|ControlCenter_StockFaderEcho|1|' '$log' && grep -aqF 'SCPROBE tile|ControlCenter_UpfaderEcho|0|' '$log'" || :
        fi
        check "new: recording active + streaming selection: loads, no record block/abort (#206)" grep -aqF 'SCPROBE recstream|1|1|1|0|0|' "$log" || :
        check "new: Control Center fills uiContainer at UI Scale 75 %" grep -aq 'SCPROBE ccsize|75|[0-9x]*|[0-9x]*|1|' "$log" || :
        check "new: stock Engine Lighting defaults off on toggleable hardware" grep -aq 'SCPROBE lighting|1|0|\|SCPROBE lighting|0|1|' "$log" || :
        check "new: auto-analyze preference retained, automatic submission unavailable (#55)" grep -aqF 'SCPROBE analyze|boolean|false|' "$log" || :
        note "new: render probe: $(grep -ao 'SCPROBE [a-z]*|.*|' "$log" | grep -v 'SCPROBE done' | tr '\n' ' ')"
    check "new: OfflineAnalyzer uses SCHED_OTHER and nice 10 (#55)" bash -c "chroot '$R' /bin/sh -c 'cat /proc/[0-9]*/stat 2>/dev/null' | awk '\$2 == \"(OfflineAnalyzer)\" { n++; if (\$41 != 0 || \$19 != 10) bad = 1 } END { exit !(n && !bad) }'" || :
    check "new: edisksd starts with the hook preloaded (LD_BIND_NOW)" bash -c "grep -aq 'Loaded configuration' '$W/new-edisksd.log' && ! grep -aiE 'symbol lookup error|undefined symbol|cannot open shared object|cannot be preloaded' '$W/new-edisksd.log'"
    check "new: retired API namespace returns 404" test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080${legacy_api}/ui)" = 404
    curl -sf -X POST "http://127.0.0.1:8080/v1/enginex/ui?upfaderEcho=1" > "$W/new-ui-echo.json" || :
    check "new: POST /v1/enginex/ui?upfaderEcho=1 returns upfaderEcho: true" json "$W/new-ui-echo.json" "j.get('upfaderEcho') is True"
    curl -sf -X POST http://127.0.0.1:8080/au/oauth2/token > "$W/new-token.json" || :
    check "new: POST /au/oauth2/token (TIDAL gateway)" json "$W/new-token.json" "j.get('access_token')"
    check "new: Beatport is one of the deck's sources" json "$W/new-ui.json" "'beatport' in j.get('sources', [])"
    curl -sf -X POST "http://127.0.0.1:8080/v1/enginex/login?provider=beatport" > "$W/new-beatport-login.json" || :
    check "new: Beatport login flow starts" json "$W/new-beatport-login.json" "j.get('provider') == 'beatport' and '/m/beatport?t=' in j.get('target', '')"
    check "new: UI pack carries the Beatport source" grep -rqs 'id: "beatport"' "$D/ui/packs/$LANG_PACK" "$D/ui/packs/en"
    curl -sf -X POST "http://127.0.0.1:8080/v1/enginex/prolink?share=1" > "$W/new-prolink-on.json" || :
    check "new: embedded Pro DJ Link opens UDP 50000 and 50002 when prolink_share=1" wait_for 10 prolink_udp_50000_50002 "$R"
    printf '{"devices":[{"number":4,"name":"Stale Gate"}]}\n' > "$R/tmp/enginex-prolink.json"
    curl -sf -X POST "http://127.0.0.1:8080/v1/enginex/prolink?share=0" > "$W/new-prolink-off.json" || :
    check "new: embedded Pro DJ Link closes UDP 50000-50002 and cleans stale snapshot on prolink_share=0" wait_for 10 prolink_udp_closed_and_clean "$R"
    curl -sf -X POST -d '{"number":1,"name":"CDJ-3000","track_id":77,"bpm":128.0,"playing":true,"title":"Prolink Gate"}' http://127.0.0.1:8080/v1/enginex/prolink > "$W/new-prolink.json" || :
    check "new: Pro DJ Link loopback API syncs CDJ-3000 to Deck 3 (#51)" json "$W/new-prolink.json" "j.get('enabled') is True and j.get('decks', {}).get('3', {}).get('title') == 'Prolink Gate'"
    curl -sf -X POST "http://127.0.0.1:8080/v1/enginex/broadcast/metadata?artist=Denon&title=Prime" > "$W/new-broadcast.json" || :
    check "new: Icecast/Shoutcast broadcast API updates live track metadata (#50)" json "$W/new-broadcast.json" "j.get('currentTrack') == 'Denon - Prime'"
    cp "$W/bin/stems-probe" "$R/tmp/stems-probe"
    check "new: Stems handshake and render (stems-probe -> stems-processor)" \
        timeout 600 chroot "$R" /usr/bin/env -i PATH=$PATH_DECK HOME=/tmp /tmp/stems-probe -seconds 3 /data/enginex/bundle/bin/stems-processor
    cp -a "$W/usb" "$R/tmp/usb"
    check "new: rb-bridge converts a Rekordbox export" in_root /data/enginex/bundle/bin/rb-bridge --mount-path /tmp/usb
    check "new: Engine Library written with tracks" python3 -I -c 'import sqlite3,sys; sys.exit(0 if sqlite3.connect(sys.argv[1]).execute("select count(*) from Track").fetchone()[0] > 0 else 1)' "$R/tmp/usb/Engine Library/Database2/m.db"
    check "new: fsck.hfsplus runs" bash -c "chroot '$R' /data/enginex/bundle/bin/fsck.hfsplus 2>&1 | grep -qi usage"
    if [ "$AZ04" = 0 ]; then
        check "new: apfs-fuse runs (usage) in this userland" bash -c "chroot '$R' /data/enginex/bundle/bin/apfs-fuse 2>&1 | grep -q 'vol=N'"
        check "new: lklfuse is present and a 32-bit ARM executable" bash -c "readelf -h '$R/data/enginex/bundle/bin/lklfuse' | grep -q 'Machine:.*ARM'"
    fi
    check "new: UI-ready cleared the crash count while Engine stayed up (#140)" \
        bash -c 'test ! -e "$1/boot-count" && cmp -s "$1/boot-token" "$1/boot-ready"' sh "$D/ui"
    check "new: running-sentinel armed before power cut (#140)" test -e "$D/ui/running-sentinel"
}

old_verifies_signatures() {
    grep -aq 'SHA256SUMS.txt.sig' "$W/datamnt/enginex/bundle/bin/enginex-suite"
}

# --- audit phase: the new bundle on a scratch /data, activated, and what it generated audited ---
audit_phase() {
    local R=$W/root name=audit
    mount --make-rprivate /
    mount --bind "$W/stock" "$R"; mount -o remount,ro,bind "$R"
    for d in tmp run dev sys; do mount -t tmpfs tmpfs "$R/$d"; done
    mount -t tmpfs tmpfs "$R/data"
    mkdir -p "$R/data/$VARLIB" "$R/run/gate" "$R/sys/firmware/devicetree/base" "$R/media"
    mount --bind "$R/data/$VARLIB" "$R/var/lib"
    printf '%s' "$PRODUCT" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
    printf '%s\0rockchip,rk3288\0' "$COMPAT" > "$R/sys/firmware/devicetree/base/compatible"
    cp "$REPO/tools/az01-packer/gate-record.sh" "$R/run/gate/record"; chmod 755 "$R/run/gate/record"
    local p
    for p in /usr/sbin/kexec /usr/bin/systemctl /bin/systemctl /usr/bin/systemd-run /sbin/reboot /usr/Engine/Scripts/encrypt-fs.sh /usr/sbin/az01-update; do
        p=$(chroot "$R" /bin/readlink -f "$p") && [ -e "$R$p" ] && ! mountpoint -q "$R$p" && mount --bind "$R/run/gate/record" "$R$p" || :
    done
    mount -t proc proc "$R/proc"
    mount -t tmpfs tmpfs "$R/proc/sys"
    mkdir -p "$R/tmp/new-install" "$R/dev/pts"
    for n in null zero full urandom random; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
    tail -c +129 "$NEW_IMG" | tar -xzf - -C "$R/tmp/new-install"
    local top; top=$(ls "$R/tmp/new-install")
    # shellcheck disable=SC2046
    systemd-analyze verify --root="$R" --man=no engine.service edisksd.service > "$W/systemd-verify-before.txt" 2>&1 || :
    check "audit: install.sh of the new bundle installs on a blank /data" in_root /bin/sh "/tmp/new-install/$top/install.sh"
    check "audit: boot-activate.sh of the new bundle activates" in_root /data/enginex/bundle/boot-activate.sh
    local s
    for s in boot-activate.sh install.sh uninstall.sh; do
        check "audit: sh -n $s with the stock shell" chroot "$R" /bin/sh -n /data/enginex/bundle/$s
    done
    if python3 -I "$TOOL" audit "$R" > "$W/audit.txt" 2>&1
    then pass "audit: generated units, drop-ins and bundle scripts ($(tail -1 "$W/audit.txt"))"
    else fail "audit: generated units / scripts, see audit.txt"; grep '^FAIL' "$W/audit.txt" || :; fi
    cat "$W/audit.txt" | grep '^WARN' | head -20 | while IFS= read -r l; do note "audit: $l"; done || :
    local units='' u
    for u in $(cd "$R$UD" && ls -d *.service *.slice *.service.d 2>/dev/null); do units="$units ${u%.d}"; done
    # shellcheck disable=SC2086
    systemd-analyze verify --root="$R" --man=no $units > "$W/systemd-verify-after.txt" 2>&1 || :
    # What the stock base itself reports (its engine.service names a /usr/Engine/Scripts/cleanup that is not there)
    # is not ours: only lines the activation adds count.
    grep -vxFf "$W/systemd-verify-before.txt" "$W/systemd-verify-after.txt" > "$W/systemd-verify.txt" || :
    [ ! -s "$W/systemd-verify-before.txt" ] || note "audit: the stock base alone reports: $(tr '\n' ' ' < "$W/systemd-verify-before.txt")"
    check "audit: systemd-analyze verify of $(echo $units | wc -w) generated units adds nothing to the stock base's own output" test ! -s "$W/systemd-verify.txt"
    [ -s "$W/systemd-verify.txt" ] && head -20 "$W/systemd-verify.txt" || :
    # Libraries of every dynamic program of the bundle, against the stock rootfs.
    local interp rc f
    interp=$(readelf -l "$R/usr/Engine/Engine" | sed -n 's/.*interpreter: \(.*\)]/\1/p')
    for f in $(cd "$R/data/enginex/bundle" && find bin lib -type f); do
        rc=0; elf_loader_audit "$R" "$interp" "/data/enginex/bundle/$f" > "$W/ldd.txt" 2>&1 || rc=$?
        case $rc in
            0) pass "audit: libraries of bundle/$f resolve in the stock rootfs" ;;
            1) fail "audit: libraries of bundle/$f"; cat "$W/ldd.txt" ;;
        esac
    done
    check "audit: enginex-aacenc opens the stock AAC encoder" chroot "$R" /data/enginex/bundle/bin/enginex-aacenc --check
    check "audit: enginex-avdec opens the stock libav" chroot "$R" /data/enginex/bundle/bin/enginex-avdec --check
    check "audit: the activated engine script no longer forces 100 Mbps" bash -c "! grep -Eq 'az01-ethernet-speed[[:space:]]+100([^0-9]|\$)' '$R/usr/Engine/Scripts/engine'"
    check "audit: sh -n of the activated engine script" chroot "$R" /bin/sh -n /usr/Engine/Scripts/engine
}

# --- inner: private mount + network namespace around all phases ---
inner() {
    check "sandbox: CAP_SYS_TIME dropped" python3 -I -c 'import re; s=open("/proc/self/status").read(); m={k:int(v,16) for k,v in re.findall(r"^(Cap(?:Inh|Prm|Eff|Bnd)):\s*([0-9a-f]+)", s, re.M)}; assert len(m)==4 and all(((v>>25)&1)==0 for v in m.values())'
    mount --make-rprivate /
    ip link set lo up
    mkdir -p "$W/stock" "$W/datamnt" "$W/root"
    mount -o loop,ro "$W/stock.ext" "$W/stock"
    mount -o loop "$W/data.img" "$W/datamnt"
    python3 -I "$W/mock/server.py" "$W/mock" "$W/tls/leaf.pem" "$W/tls/leaf.key" 2> "$W/mock.log" &
    # shellcheck disable=SC2064
    trap "kill $! 2>/dev/null" EXIT
    seed_realistic_data
    wait_for 30 curl -sf --cacert "$W/tls/ca.pem" --resolve api.github.com:443:127.0.0.1 \
        https://api.github.com/repos/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest -o /dev/null || { fail "TLS GitHub mock"; return; }

    check "stock: the base is official Engine $BASE ($(sed -n 's/^VERSION=//p' "$W/stock/etc/os-release" | tr -d '"'))" test -x "$W/stock/usr/Engine/Engine"
    check "stock: the stock Engine is ELF machine $ELF_MACHINE" bash -c "readelf -h '$W/stock/usr/Engine/Engine' | grep -q '$ELF_NAME'"
    local side
    for side in old new; do
        local img=$OLD_IMG; [ $side = new ] && img=$NEW_IMG
        python3 -I "$TOOL" image "$img" > "$W/$side-image.json" || fail "$side image reads"
        local v=$OLDV t=v$OLDV; [ $side = old ] || { v=$NEWV; t=$RELTAG; }
        check "$side image: header digest is the payload's, prefix $PREFIX, version $v" json "$W/$side-image.json" \
            "j['payload_sha256_ok'] and j['header']['prefix'] == '$PREFIX' and j['header']['version'] == '$v'"
        check "$side image: bundle model $PREFIX, version $v, every part in SHA256SUMS and intact" json "$W/$side-image.json" \
            "j['model'] == '$PREFIX' and j['version'] == '$v' and not j['manifest_mismatch'] and not j['unlisted']"
        check "$side image: every ELF in the bundle is machine $ELF_MACHINE (this CPU family)" json "$W/$side-image.json" \
            "j['elf_machines'] and all(m == $ELF_MACHINE for m in j['elf_machines'].values())"
    done
    check "new image: release tag is $RELTAG" json "$W/new-image.json" "j['release_tag'] == '$RELTAG'"

    unshare -m -p -f --kill-child "$SELF" --phase audit || fail "audit phase aborted"
    if [ "${GATE_BACK:-0}" = 1 ]; then
        if ! json "$W/old-image.json" "j.get('release_tag') == 'v5.4.0.5-r10'"; then
            fail "back: previous image is not v5.4.0.5-r10"
            return
        fi
        pass "old: verified v5.4.0.5-r10 before boot"
    fi
    unshare -m -p -f --kill-child "$SELF" --phase old || fail "old phase aborted"
    cp "$W/mock/release-new.json" "$W/mock/release.json"
    unshare -m -p -f --kill-child "$SELF" --phase new &
    local new_ns=$!
    while kill -0 "$new_ns" 2>/dev/null && [ ! -e "$W/new-powercut.ready" ]; do sleep 1; done
    if [ -e "$W/new-powercut.ready" ]; then
        kill -KILL "$new_ns" 2>/dev/null || :
        wait "$new_ns" 2>/dev/null || :
        pass "powercut: hard SIGKILL of running new namespace (no clean stop)"
    else
        wait "$new_ns" || fail "new phase aborted before power cut"
    fi
    check "powercut: running-sentinel survived unclean power cut (#140)" test -e "$D/ui/running-sentinel"
    mkdir -p "$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml" "$D/ui/qml-cache"
    printf 'truncated-qmlc' > "$W/datamnt/AppDataUser/AIR Music Technology/Engine/.cache/qml/powercut-truncated.qmlc"
    printf 'truncated-qmlc' > "$D/ui/qml-cache/powercut-truncated.qmlc"
    unshare -m -p -f --kill-child "$SELF" --phase boot2 || fail "boot2 phase aborted"
    [ "${GATE_BACK:-0}" != 1 ] || wayback_round_trip "$W/datamnt"
}

case ${1:-} in
--inner) model_setup; ELF_NAME=$([ "$ELF_MACHINE" = 183 ] && echo AArch64 || echo ARM); inner; exit 0 ;;
--phase) model_setup; ELF_NAME=$([ "$ELF_MACHINE" = 183 ] && echo AArch64 || echo ARM)
         if [ "$2" = audit ]; then audit_phase; else phase "$2"; fi; exit 0 ;;
esac

[ $# -ge 3 ] || { sed -n '2,3p' "$SELF" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "run as root on the build host" >&2; exit 2; }
QEMU_INTERP=
if grep -qs '^enabled' /proc/sys/fs/binfmt_misc/qemu-arm; then
    grep -qs '^flags:.*F' /proc/sys/fs/binfmt_misc/qemu-arm || { echo "qemu-arm binfmt needs the F flag" >&2; exit 2; }
    QEMU_INTERP=$(sed -n 's/^interpreter //p' /proc/sys/fs/binfmt_misc/qemu-arm)
else
    case $(uname -m) in aarch64|arm*) ;; *) echo "needs an ARM host or qemu-arm binfmt with the F flag" >&2; exit 2 ;; esac
fi
for t in python3 openssl curl unshare chroot ip readelf realpath systemd-analyze setpriv xz sha256sum mkfs.ext4 truncate; do command -v $t >/dev/null || { echo "missing $t" >&2; exit 2; }; done
OLD_IMG=$(realpath "$1"); NEW_IMG=$(realpath "$2"); NEWV=$3
W=$(realpath -m "${4:-$(mktemp -d /var/tmp/enginex-gate2.XXXXXX)}")
[ ! -e "$W/results.txt" ] || { echo "$W was used before; give a new work dir" >&2; exit 2; }
NEW_NAME=$(basename "$NEW_IMG"); OLD_NAME=$(basename "$OLD_IMG")
[[ $NEW_NAME =~ ^([A-Z0-9]+)-$NEWV-EngineX-OS-(.*)-([A-Z]+[0-9]+S?)(-r[0-9]{2})?-Update\.img$ ]] || { echo "unexpected new image name $NEW_NAME" >&2; exit 2; }
PREFIX=${BASH_REMATCH[1]} MODEL=${BASH_REMATCH[2]} PRODUCT_FROM_NAME=${BASH_REMATCH[3]}
[[ $OLD_NAME =~ ^$PREFIX-([0-9.]+)-EngineX-OS-.*-$PRODUCT_FROM_NAME(-r[0-9]{2})?-Update\.img$ ]] || { echo "old image must be the same model: $OLD_NAME" >&2; exit 2; }
OLDV=${BASH_REMATCH[1]}
model_setup
[ "$PRODUCT" = "$PRODUCT_FROM_NAME" ] || { echo "$NEW_NAME names board $PRODUCT_FROM_NAME, $PREFIX is $PRODUCT" >&2; exit 2; }
ELF_NAME=$([ "$ELF_MACHINE" = 183 ] && echo AArch64 || echo ARM)
NEXTV=${NEWV%.*}.$(( ${NEWV##*.} + 1 ))
RELTAG=${GATE_RELEASE_TAG:-v$NEWV}
BASE=$(cut -d. -f1-3 <<< "$NEWV")
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
STOCK_IMG=${GATE_STOCK_IMG:-}
if [ -z "$STOCK_IMG" ]; then
    for d in "$ENGINEX_LAB/fw-$BASE-gen2" "$ENGINEX_LAB/fw-$BASE"; do
        [ -f "$d/$PREFIX-$BASE-Update.img" ] && { STOCK_IMG=$d/$PREFIX-$BASE-Update.img; break; }
    done
fi
[ -f "$STOCK_IMG" ] || { echo "no stock $PREFIX-$BASE-Update.img in $ENGINEX_LAB (set GATE_STOCK_IMG)" >&2; exit 2; }
D=$W/datamnt/enginex
export W D REPO TOOL OLDV NEWV NEXTV RELTAG PREFIX QEMU_INTERP NEW_IMG OLD_IMG BASE
export LANG_PACK=${GATE_LANG:-zh-Hans} ENGINE_START=${GATE_ENGINE_START:-300} ENGINE_SECONDS=${GATE_ENGINE_SECONDS:-90}
export BOOT2_SECONDS=${GATE_BOOT2_SECONDS:-30} UPDATE_TIMEOUT=${GATE_UPDATE_TIMEOUT:-900}
export EXPECT_APPLIED=${GATE_EXPECT_APPLIED:-$applied} EXPECT_DSP=${GATE_EXPECT_DSP:-21}
mkdir -p "$W/bin" "$W/tls" "$W/mock/assets"
: > "$W/results.txt"
echo "gate2: $OLD_NAME -> $NEW_NAME as $RELTAG (next $NEXTV) on stock $(basename "$STOCK_IMG"), work $W"

# The official rootfs of the model: the "rootfs" PART record of the stock image, xz or zstd compressed ext4.
python3 -I - "$REPO/tools/az01-packer" "$STOCK_IMG" "$W/stock.raw" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
import az0x_packer as az
img, out = sys.argv[2:4]
head = open(img, 'rb').read(az.HEADER_SIZE)
rec = [r for r in az.parse_header(head)['records'] if r['name'] == 'rootfs'][0]
with open(img, 'rb') as f, open(out, 'wb') as o:
    f.seek(rec['offset'])
    left = rec['size']
    while left:
        b = f.read(min(left, 1 << 24)); o.write(b); left -= len(b)
PY
case $(head -c 4 "$W/stock.raw" | od -An -tx1 | tr -d ' ') in
    fd377a58) xz -dc "$W/stock.raw" > "$W/stock.ext" ;;
    28b52ffd) zstd -dc "$W/stock.raw" > "$W/stock.ext" ;;
    *) mv "$W/stock.raw" "$W/stock.ext" ;;
esac
rm -f "$W/stock.raw"
DATA_BYTES=2G
if [ "$AZ04" = 1 ]; then
    # PRIME 4 G2 and SYSTEM ONE both report mmcblk0p12 = 21,812,719 KiB
    # (22,336,224,256 bytes; 5,453,179 4 KiB blocks).
    DATA_BYTES=${GATE_AZ04_DATA_BYTES:-22336224256}
fi
truncate -s "$DATA_BYTES" "$W/data.img"; mkfs.ext4 -F -q -L az01-data "$W/data.img"
note "sandbox: realistic /data image size ${DATA_BYTES} bytes (AZ04 partition when applicable)"

# Host-side helpers: a stems-probe for the deck's CPU, the Rekordbox fixture, and the internal Engine library.
[ -r /etc/profile.d/buildtools.sh ] && . /etc/profile.d/buildtools.sh
if [ "$AZ04" = 0 ]; then
    command -v arm-linux-gnueabihf-gcc >/dev/null || { echo "missing arm-linux-gnueabihf-gcc for the Gen-2 identity fixture" >&2; exit 2; }
    arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC \
        -o "$W/bin/gen2-identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
else
    command -v gcc >/dev/null || { echo "missing gcc for the AZ04 Gen-2 identity fixture" >&2; exit 2; }
    gcc -O2 -Wall -Wextra -Werror -shared -fPIC \
        -o "$W/bin/gen2-identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
fi
(cd "$REPO" && GOOS=linux GOARCH=$GOARCH_PROBE GOARM=7 CGO_ENABLED=0 go build -trimpath -o "$W/bin/stems-probe" ./cmd/stems-probe)
(cd "$REPO" && ENGINEX_GATE_EXPORT=$W/usb go test -count=1 -run '^TestGateExport$' ./internal/testfixture >/dev/null)
(cd "$REPO" && ENGINEX_GATE_LIBRARY=$W/drive go test -count=1 -run '^TestGateLibrary$' ./internal/testlibrary >/dev/null)

# A throwaway CA for the GitHub mock; only the sandboxes trust it.
(cd "$W/tls" &&
 openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=enginex-gate-ca -keyout ca.key -out ca.pem \
     -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign,cRLSign 2>/dev/null &&
 openssl req -newkey rsa:2048 -nodes -subj /CN=github.com -keyout leaf.key -out leaf.csr 2>/dev/null &&
 printf 'subjectAltName=DNS:github.com,DNS:api.github.com\nextendedKeyUsage=serverAuth\n' > leaf.ext &&
 openssl x509 -req -in leaf.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -out leaf.pem -extfile leaf.ext 2>/dev/null)
printf '127.0.0.1 localhost\n127.0.0.1 api.github.com github.com\n' > "$W/hosts"
# Throwaway release keys (#239): the first signs the mock releases, the second is "someone else".
mkdir -p "$W/signing"
(umask 077; openssl genpkey -algorithm ed25519 -out "$W/signing/release.key" 2>/dev/null; openssl genpkey -algorithm ed25519 -out "$W/signing/other.key" 2>/dev/null)
openssl pkey -in "$W/signing/release.key" -pubout -out "$W/signing/release.pub" 2>/dev/null
SIGN_BODY=$(grep -v '^-----' "$W/signing/release.pub" | tr -d '\n')
(cd "$REPO" && CGO_ENABLED=0 go build -trimpath -o "$W/bin/enginex-sign" ./cmd/enginex-sign)
if "$W/bin/enginex-sign" --list-keys > "$W/signing/embedded.txt" 2> "$W/signing/embedded.err"; then
    pass "release key: $(wc -l < "$W/signing/embedded.txt") trusted public key(s) embedded in internal/releasesig/keys.go"
else
    fail "release key: $(cat "$W/signing/embedded.err")"
fi
IMG_SHA=$(sha256sum "$NEW_IMG" | cut -d' ' -f1)
export SIGN_BODY IMG_SHA
asset_json() { printf '{"name":"%s","browser_download_url":"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/%s/%s"}' "$2" "$1" "$2"; }
release() { # <file> <tag> <asset name> <image file> [unsigned|<key file>] [edit] [<tag the list is for>]: GitHub's releases/latest answer
    local d=$W/mock/assets/$2 assets key=${5:-$W/signing/release.key} listtag=${7:-$2}
    mkdir -p "$d"
    ln -sf "$4" "$d/$3"
    assets=$(asset_json "$2" "$3")
    if [ "$key" != unsigned ]; then
        printf '%s\n' "$listtag" > "$d/RELEASE-TAG.txt"
        { printf '%s  %s\n' "$IMG_SHA" "$3"; printf '%s  RELEASE-TAG.txt\n' "$(sha256sum < "$d/RELEASE-TAG.txt" | cut -d' ' -f1)"; } > "$d/SHA256SUMS.txt"
        printf '%s\n' "$2" > "$d/RELEASE-TAG.txt"
        ENGINEX_RELEASE_KEY=$key "$W/bin/enginex-sign" --allow-untrusted "$d/SHA256SUMS.txt" > /dev/null
        [ "${6:-}" != edit ] || printf '%s  %s\n' "$(printf x | sha256sum | cut -d' ' -f1)" extra-file.bin >> "$d/SHA256SUMS.txt"
        assets="$assets,$(asset_json "$2" SHA256SUMS.txt),$(asset_json "$2" SHA256SUMS.txt.sig),$(asset_json "$2" RELEASE-TAG.txt)"
    fi
    printf '{"tag_name":"%s","html_url":"https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/%s","assets":[%s]}\n' "$2" "$2" "$assets" > "$1"
}
release "$W/mock/release-old.json" "$RELTAG" "$NEW_NAME" "$NEW_IMG"
echo "$NEW_NAME" > "$W/mock/asset-old"
cp "$W/mock/release-old.json" "$W/mock/release.json"
NEXT_NAME=$PREFIX-$NEXTV-EngineX-OS-$MODEL-$PRODUCT-Update.img
release "$W/mock/release-new.json" "v$NEXTV" "$NEXT_NAME" "$NEW_IMG"
echo "$NEXT_NAME" > "$W/mock/asset-new"
cp "$W/mock/asset-new" "$W/mock/asset-boot2"
# Releases the new image must refuse: not signed, signed by another key, list edited after signing, an image with
# one byte changed under a correct signature, a genuine list of another revision under this tag.
python3 -I -c 'import shutil,sys; shutil.copyfile(sys.argv[1], sys.argv[2]); f=open(sys.argv[2], "r+b"); n=f.seek(0, 2)//2; f.seek(n); b=f.read(1); f.seek(n); f.write(bytes([b[0]^0xff]))' \
    "$NEW_IMG" "$W/mock/corrupt-Update.img"
release "$W/mock/release-unsigned.json" "v$NEXTV-unsigned" "$NEXT_NAME" "$NEW_IMG" unsigned
release "$W/mock/release-badsig.json" "v$NEXTV-badsig" "$NEXT_NAME" "$NEW_IMG" "$W/signing/other.key"
release "$W/mock/release-edited.json" "v$NEXTV-edited" "$NEXT_NAME" "$NEW_IMG" "$W/signing/release.key" edit
release "$W/mock/release-tampered.json" "v$NEXTV-tampered" "$NEXT_NAME" "$W/mock/corrupt-Update.img"
release "$W/mock/release-r3.json" "v$NEXTV-r3" "$NEXT_NAME" "$NEW_IMG" "$W/signing/release.key" signed "v$NEXTV-r1"
cat > "$W/mock/server.py" <<'PY'
import http.server, json, os, re, ssl, sys
root = sys.argv[1]
class H(http.server.BaseHTTPRequestHandler):
    def reply(self, body):
        # A catch-all here would hide a regression to a different default repository.
        repo = 'LaokeQwQ/EngineX-OS-Prime4Plus'
        request = self.path.split('?', 1)[0]
        suffix = r'(-(?:installed|unsigned|badsig|edited|tampered|r3))?'
        base = re.escape(repo) + suffix + '/releases/'
        api = re.fullmatch('/repos/' + base + 'latest', request)
        download = re.fullmatch('/' + base + r'download/([^/]+)/([^/]+)', request)
        if not api and not download:
            return self.send_error(404)
        sfx = (api or download).group(1) or ''
        name = 'release-old.json' if sfx == '-installed' else f'release{sfx}.json'
        if not os.path.isfile(os.path.join(root, name)):
            return self.send_error(404)
        with open(os.path.join(root, name), 'rb') as f:
            release = json.load(f)
        if api:
            # The updater verifies that the metadata and every asset belong to
            # the requested repository before it checks the signed manifest.
            data = json.dumps(release).replace(f'https://github.com/{repo}/releases/',
                                               f'https://github.com/{repo}{sfx}/releases/').encode()
            self.send_response(200); self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(data))); self.end_headers()
            if body: self.wfile.write(data)
            return
        tag, fname = download.group(2, 3)
        if tag != release['tag_name'] or not any(a['name'] == fname for a in release['assets']):
            return self.send_error(404)
        path = os.path.join(root, 'assets', tag, fname)
        if not os.path.isfile(path):
            return self.send_error(404)
        self.send_response(200); self.send_header('Content-Type', 'application/octet-stream')
        self.send_header('Content-Length', str(os.path.getsize(path))); self.end_headers()
        if body:
            with open(path, 'rb') as f:
                while chunk := f.read(1 << 20):
                    self.wfile.write(chunk)
    def do_GET(self): self.reply(True)
    def do_HEAD(self): self.reply(False)
    def log_message(self, fmt, *args): sys.stderr.write('mock: ' + fmt % args + '\n')
srv = http.server.ThreadingHTTPServer(('127.0.0.1', 443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(sys.argv[2], sys.argv[3])
srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
srv.serve_forever()
PY

clock0=$(python3 -I -c 'import time; print(f"{time.time():.3f} {time.monotonic():.3f}")')
setpriv --inh-caps=-sys_time --bounding-set=-sys_time unshare -m -n --kill-child "$SELF" --inner || fail "inner namespace aborted"
clock1=$(python3 -I -c 'import time; print(f"{time.time():.3f} {time.monotonic():.3f}")')
check "sandbox: host CLOCK_REALTIME undisturbed (<= 2 s drift vs monotonic)" python3 -I -c 'import sys; w0,m0=map(float,sys.argv[1].split()); w1,m1=map(float,sys.argv[2].split()); sys.exit(0 if abs((w1-w0)-(m1-m0)) <= 2.0 else 1)' "$clock0" "$clock1"
n=$(grep -c '^FAIL' "$W/results.txt" || :)
p=$(grep -c '^PASS' "$W/results.txt" || :)
echo "gate2: $p PASS, $n FAIL (evidence in $W)"
[ "$n" = 0 ]
