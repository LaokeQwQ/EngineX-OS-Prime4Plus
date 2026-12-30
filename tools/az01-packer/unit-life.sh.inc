# Sandbox only, sourced by fx-led-sandbox.sh inside its namespaces when FXLED_STARTS is set: several starts of Engine in one unit.
# Uses its R, W, arm, REPO, BOARD, KIND, preload, platform, ctl_env, drive and suite.
# engine.service as a deck has it: ExecStartPre=engine-ui-guard pre, ExecStart=... engine-ui-guard launch Engine (the vendor script's
# one call), ExecStopPost=engine-ui-guard stop, and engine-guardian.service's `engine-ui-guard watch` beside it.
G=/tmp/guard
mkdir -p "$R$G"
cp "$REPO/rootfs-overlay/etc/enginex/engine-ui-guard" "$REPO/rootfs-overlay/usr/libexec/enginex-migration" "$R$G/"
genv=(/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/enginex-engine-home XDG_CACHE_HOME=/data/enginex/cache/engine
    ENGINEX_UI_HOOK="$preload" ENGINEX_MIGRATION="$G/enginex-migration" ENGINEX_RB_BRIDGE=/bin/true ENGINEX_MODS_OVERLAY=/bin/true
    ENGINEX_ENGINE_GUARDIAN=/bin/true ENGINEX_PERF_TUNE=/bin/true)
mkdir -p "$R/tmp/enginex-engine-home" "$R/data/enginex/cache/engine"
set -f
starts=($FXLED_STARTS)
set +f
watch=
# The children of one of our processes, by the sandbox's own /proc: this shell sits in a PID namespace of its own but sees the host's
# /proc, so pgrep here would name other people's processes.
children() {
    awk -v parent="$1" '{ line = $0; sub(/^.*\) /, "", line); split(line, f, " "); if (f[2] == parent) print $1 }' \
        "$R"/proc/[0-9]*/stat 2>/dev/null || true
}
start_suite() { # stream-sync, as fx-led-sandbox.sh starts it: a service of its own, which a restart of Engine leaves running
    chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home /tmp/enginex-suite stream-sync \
        --listen :8080 --disable-guard --embed-prolink=false --state-dir /tmp/home/state >> "$W/$arm/stream-sync.log" 2>&1 &
    suite=$!
    for _ in $(seq 100); do (exec 3<>/dev/tcp/127.0.0.1/8080) 2>/dev/null && break; sleep 0.2; done
}
start_watch() {
    chroot "$R" "${genv[@]}" /bin/sh "$G/engine-ui-guard" watch >> "$W/$arm/guard.log" 2>&1 &
    watch=$!
}
stop_watch() { [ -z "$watch" ] || { kill -TERM "$watch" 2>/dev/null || true; wait "$watch" 2>/dev/null || true; watch=; }; }
note() { echo "UNIT $(date +%T.%N) $*" >> "$W/$arm/guard.log"; }
# What a power cut takes: the bound button files, /run and /tmp's own files. The sandbox's programs in /tmp stay.
power_cut_leftovers() {
    local f
    for f in "$R"/usr/Engine/AssignmentFiles/PresetAssignmentFiles/*/*.qml; do
        ! mountpoint -q "$f" || umount "$f"
    done
    find "$R/run" -mindepth 1 -maxdepth 1 ! -name dbus -exec rm -rf {} +
    rm -rf "$R/tmp/engine-quit-reason" "$R/tmp/engine_runguard.lock" "$R/tmp/enginex-engine-home"
    mkdir -p "$R/tmp/enginex-engine-home"
}
# The other players' sound cards have the SC5000's name; with another one Engine opens none, and no song gets onto a deck.
case $BOARD in JP08 | JP13 | JP14) FXLED_CARD=${FXLED_CARD:-JP07} ;; esac
start_watch
n=0
while [ "$n" -lt "${#starts[@]}" ]; do
    how=${starts[$n]%%:*} plan=${starts[$n]#*:}
    next=${starts[$((n + 1))]:-end}
    next=${next%%:*}
    n=$((n + 1))
    [ "$next" != setting ] || plan=$plan,quit
    # Songs of its own for every start: what one start stored in a song (hot cues, loops) is not what the next one is judged by.
    cp "$R/data/music/fxled-a.wav" "$R/data/music/s$n-a.wav"
    cp "$R/data/music/fxled-b.wav" "$R/data/music/s$n-b.wav"
    plan=$plan,songs=s$n
    note "start $n ($how, plan $plan)"
    # role=<13|24|12|34|1|2|3|4|auto|off> in the plan is the DJ's setting for this start: off is Show Linked Player off.
    case ",$plan," in
        *,role=*)
            role=${plan##*role=}; role=${role%%,*}
            sed -i '/^four_deck_/d' "$R/data/enginex/ui/settings.conf"
            if [ "$role" != off ]; then
                printf 'four_deck_waveform=1\n' >> "$R/data/enginex/ui/settings.conf"
                [ "$role" = auto ] || printf 'four_deck_role=%s\n' "$role" >> "$R/data/enginex/ui/settings.conf"
                plan=$plan,linked
            fi ;;
    esac
    plan=$plan,done # the probe refuses a plan that did not come whole
    chroot "$R" "${genv[@]}" /bin/sh "$G/engine-ui-guard" pre >> "$W/$arm/guard.log" 2>&1 || note "pre failed $?"
    note "role=$(cat "$R/run/enginex-assignments/role" 2>/dev/null) bound=$(grep -c "$R/usr/Engine/AssignmentFiles" /proc/self/mountinfo || true)"
    chroot "$R" "${genv[@]}" LD_LIBRARY_PATH=/usr/qt/lib QT_QPA_PLATFORM="$platform" QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
        SBX_CARD="${FXLED_CARD:-$BOARD}" SBX_OUT="${FXLED_OUT:-8}" SBX_IN="${FXLED_IN:-$([ "$KIND" = az04 ] && echo 6 || echo 2)}" SBX_CLOCK_HZ=48000 \
        QT_LOGGING_RULES="${FXLED_LOGGING_RULES:-}" CTLSEQ_TRACE="/tmp/trace-$n.log" CTLSEQ_PLAN="$plan" "${ctl_env[@]}" \
        /bin/sh "$G/engine-ui-guard" launch /usr/Engine/Engine -d0 -loggerOptions "Type, Message" ${FXLED_ENGINE_ARGS:-} "${drive[@]}" > "$W/$arm/engine-$n.log" 2>&1 &
    launch=$!
    waited=0 ended= acked=
    while kill -0 "$launch" 2>/dev/null; do
        if grep -aq '^\[W\] RK END|' "$W/$arm/engine-$n.log" 2>/dev/null; then ended=1; break; fi
        # A start the screen never acknowledged would count as a crash at the next one: say so, and acknowledge it here.
        if [ -z "$acked" ] && grep -aq '^\[W\] RK BEGIN|' "$W/$arm/engine-$n.log" 2>/dev/null; then
            acked=1
            token=$(cat "$R/data/enginex/ui/boot-token" 2>/dev/null || true)
            if [ "$(cat "$R/data/enginex/ui/boot-ready" 2>/dev/null || true)" = "$token" ]; then
                note "start $n: acknowledged by the screen"
            elif [ -n "$token" ]; then
                chroot "$R" "${genv[@]}" /bin/sh "$G/engine-ui-guard" ready "$token" || true
                note "start $n: acknowledged by the bench"
            fi
        fi
        sleep 0.25
        waited=$((waited + 1))
        [ "$waited" -lt $((4 * ${FXLED_SECONDS:-400})) ] || { note "start $n did not end in time"; break; }
    done
    case $next in
        setting) # Engine quits by itself, as after a changed setting of ours
            for _ in $(seq 120); do kill -0 "$launch" 2>/dev/null || break; sleep 0.25; done ;;
    esac
    if [ "$next" = kill ]; then
        engine=$(children "$launch")
        [ -z "$engine" ] || kill -KILL $engine 2>/dev/null || true
        kill -KILL "$launch" 2>/dev/null || true
    elif kill -0 "$launch" 2>/dev/null; then
        [ "$next" != setting ] || note "start $n: Engine did not quit on its own"
        [ -n "$ended" ] || note "start $n: the probe did not end"
        engine=$(children "$launch")
        kill -TERM "$launch" 2>/dev/null || true
        for _ in $(seq 80); do kill -0 "$launch" 2>/dev/null || break; sleep 0.25; done
        if kill -0 "$launch" 2>/dev/null; then
            note "start $n: Engine did not stop in 20 s"
            [ -z "$engine" ] || kill -KILL $engine 2>/dev/null || true
            kill -KILL "$launch" 2>/dev/null || true
        fi
    fi
    rc=0
    wait "$launch" 2>/dev/null || rc=$?
    note "start $n ended with $rc, quit reason $(cat "$R/tmp/engine-quit-reason" 2>/dev/null || echo none)"
    cp "$R/tmp/trace-$n.log" "$W/$arm/trace-$n.log" 2>/dev/null || : > "$W/$arm/trace-$n.log"
    if [ "$next" = kill ]; then
        stop_watch
        [ -z "$suite" ] || { kill -KILL "$suite" 2>/dev/null; wait "$suite" 2>/dev/null || true; }
        power_cut_leftovers
        [ -z "$suite" ] || start_suite
        start_watch
    else
        chroot "$R" "${genv[@]}" SERVICE_RESULT=success /bin/sh "$G/engine-ui-guard" stop >> "$W/$arm/guard.log" 2>&1 || true
    fi
    grep -aq 'RK ERROR|panel never initialised' "$W/$arm/engine-$n.log" 2>/dev/null && { note "stopping: no panel"; break; } || true
done
stop_watch
cp "$R/data/AppDataUser/AIR Music Technology/Engine/State/PlanckClientState.json" "$W/$arm/PlanckClientState.json" 2>/dev/null || true
