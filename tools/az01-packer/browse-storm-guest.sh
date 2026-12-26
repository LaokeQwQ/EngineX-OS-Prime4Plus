# Sandbox only, read by ui-monkey.sh for its *-storm arms (see browse-storm.sh): what the storm needs around the Engine.
storm_mock=9100 storm_control=9101 storm_here=$REPO/tools/az01-packer

storm_build() { # outside the sandbox: the library that finds dead objects, the drives (kept in STORM_DRIVES when it is set) and a song
    $cc $flags -fno-omit-frame-pointer -o "$W/poison.so" "$storm_here/qobject-poison.c" -ldl -lpthread
    $cc $flags -o "$W/census.so" "$storm_here/ui-monkey-census.c" -ldl -lpthread
    $cc $flags -funwind-tables -o "$W/heap.so" "$storm_here/ui-monkey-heap.c" -ldl -lpthread
    local d=${STORM_DRIVES:-$W/drives}
    if [ ! -f "$d/ready" ]; then # two runs may make them at the same time, each its own; the first one is kept
        local made=$d
        d=$d.$$
        rm -rf "$d.part"
        mkdir -p "$d.part/BIG" "$d.part/RB" "$d.part/SMALL"
        # The stock Demo library gives the schema: Engine's own, whatever version the image is.
        debugfs -R "dump \"/usr/Engine/Content/DemoDevice/Engine Library/Database2/m.db\" $d.part/demo.db" "$W/rootfs.ext2" 2> /dev/null
        python3 -I "$storm_here/browse-storm-drives.py" "$d.part/demo.db" "$d.part" "$REPO/tools/shadow-twin" ${STORM_SOAK:+soak}
        ffmpeg -loglevel error -y -f lavfi -i 'sine=frequency=330:duration=24' -ac 2 -ar 44100 -c:a flac "$d.part/song.flac"
        for n in BIG RB SMALL; do
            truncate -s $(($(du -sm "$d.part/$n" | cut -f1) + 40))M "$d.part/$n.img"
            mkfs.vfat -F 32 -n "$n" "$d.part/$n.img" > /dev/null
            unshare -m sh -c 'mount --make-rprivate / && mkdir "$1.mnt" && mount -o loop "$1.img" "$1.mnt" && cp -r "$1/." "$1.mnt/" && umount "$1.mnt" && rmdir "$1.mnt"' sh "$d.part/$n"
            rm -rf "${d:?}.part/$n"
        done
        : > "$d.part/ready"
        if [ -e "$made/ready" ]; then rm -rf "$d.part"; else mv -T "$d.part" "$made"; fi
        d=$made
    fi
    [ "$d" = "$W/drives" ] || ln -sfn "$d" "$W/drives"
}

storm_services() { # inside, before stream-sync starts: the services' stand-in, the network and the disk service
    mkdir -p "$O/drives" "$R/data/enginex/state" "$R/data/enginex/Stream" "$R/media"
    mount -t tmpfs tmpfs "$R/media"
    TIDAL_LIST_ROWS=600 python3 -I "$storm_here/tidal-stems-mock.py" $storm_mock "$W/drives/song.flac" "$O/services.log" 24 2> "$O/services.err" &
    python3 -I "$storm_here/fake-connman.py" "$R/run/dbus/system_bus_socket" "$O/connman.log" 2> "$O/connman.err" &
    { cat "$R/etc/hosts" 2> /dev/null || true; echo '127.0.0.1 ipv4.connman.inmusicbrands.com ipv6.connman.inmusicbrands.com'; } > "$O/hosts"
    mount --bind "$O/hosts" "$R/etc/hosts"
    local prepare=()
    if [ "$ui" != stock ]; then # as the edisksd hook does before Engine sees a rekordbox drive
        ln -s enginex-suite "$R/tmp/rb-bridge"
        prepare=(--prepare /tmp/rb-bridge)
        printf 'sources=tidal,deezer\nscope=tidal\n' >> "$R/data/enginex/ui/settings.conf"
        # Invented logins; nothing leaves the sandbox.
        python3 -I -c 'import json, sys; print(json.dumps({"TIDAL": json.dumps({"provider": "TIDAL", "providerType": "TIDAL", "accessToken": "sandbox-access", "refreshToken": "sandbox-refresh"})}))' > "$R/data/StreamingAccounts.json"
        printf '{"UserID":"513","ARL":"%s"}\n' "$(printf 'a5%.0s' $(seq 96))" > "$R/data/enginex/state/deezer-owner.json"
        suite_args=(--state-dir /data/enginex/state)
        # A released stream-sync may be older than these switches; its services then stay offline.
        if grep -aq tidal-api-url "$W/enginex-suite"; then
            suite_args+=(--downloads /data/enginex/Stream --relay-url "" --tidal-api-url "http://127.0.0.1:$storm_mock" --tidal-auth-url "http://127.0.0.1:$storm_mock"
                --deezer-url "http://127.0.0.1:$storm_mock/deezer" --deezer-gateway-url "http://127.0.0.1:$storm_mock/deezer/gw")
        fi
    fi
    python3 -I "$storm_here/fake-edisksd.py" "$R/run/dbus/system_bus_socket" "$R" "$O/drives" $storm_control "${prepare[@]}" \
        BIG="$W/drives/BIG.img" RB="$W/drives/RB.img" SMALL="$W/drives/SMALL.img" 2> "$O/edisksd.err" &
    cp "$W/poison.so" "$W/census.so" "$W/heap.so" "$R/tmp/lib/"
    mkdir "$R/tmp/storm"; mount --bind "$O" "$R/tmp/storm" # the logs can be read from outside while it runs
}

storm_ask() { python3 -I -c 'import sys, urllib.request; print(urllib.request.urlopen(sys.argv[1], timeout=40).read().decode())' "http://127.0.0.1:$storm_control$1" >> "$O/control.log" 2>&1 || true; }

storm_probe() { # seed seconds [replay file]
    local p
    cat "$storm_here/browse-storm-probe.qml.inc" "$storm_here/browse-soak-probe.qml.inc" > "$O/probe.inc"
    for p in "$R"/data/enginex/ui/packs/*; do
        [ -d "$p/Skins/Common/Items" ] || continue
        python3 -I "$storm_here/browse_storm.py" probe "$storm_here/ui-monkey-probe.qml" "$O/probe.inc" "$p/Skins/Common/Items/QmlWarnings.qml" \
            "${3:-}" BOARD="$BOARD" UI="$ui" MODE=storm SEED="$1" SECONDS="$2" BURST=0 PAGES= SHOTS=0 LOADS=0 SOAK="${STORM_SOAK:-0}" SOAKALL="${STORM_SOAK_ALL:-0}" SOAKONLY="${STORM_SOAK_ONLY:-}" SOAKCLOSE="${STORM_SOAK_CLOSE:-0}" SOAKSKIP="${STORM_SOAK_SKIP:-}"
        rm -f "$p/.pack.bin" # the hook keeps the pack it read in here
    done
}

storm_run() { # Engine again and again until the time is up; after a crash its last actions alone, once for every kind of crash
    local end=$((SECONDS + ${UIMONKEY_SECONDS:-240})) begin=$SECONDS seed=${UIMONKEY_SEED:-1} n=0 kind=storm replay='' left engine rc why rss size old quiet now
    local -A seen=()
    echo -e 'seconds\trun\tkB\tload' > "$O/memory.tsv"
    [ -z "${STORM_REPLAY:-}" ] || { kind=replay replay=$STORM_REPLAY; }
    while :; do
        left=$((end - SECONDS))
        [ "$kind" = replay ] || [ "$left" -ge 40 ] || break
        [ "$n" -lt 200 ] || break
        n=$((n + 1))
        for d in BIG RB SMALL; do storm_ask "/pull?d=$d"; done
        storm_ask "/plug?d=BIG"
        storm_probe "$seed" "$left" "$replay"
        rm -f "$R/tmp/engine-quit-reason"
        # A boot attempt, as engine.service makes one: the screens say once that they are up. Without it they ask every second for good.
        printf 'storm-%s\n' "$n" > "$R/data/enginex/ui/boot-token"
        local env=(UIMONKEY_LOG=/tmp/storm/qt-$n.tsv UIMONKEY_CRASH=/tmp/storm/crash-$n.txt MALLOC_ARENA_MAX=1)
        local libs=${preload/qtlog.so:/qtlog.so:/tmp/lib/poison.so:}
        if [ -n "${STORM_SOAK:-}" ]; then # an evening: memory as on a deck, and what grows is counted
            libs=${libs/poison.so/census.so}
            env+=(UIMONKEY_MARKS=/tmp/storm/marks-$n.tsv QT_LOGGING_RULES='qt.qml.gc.statistics.debug=true')
            libs=${libs/\/tmp\/lib\/gone.so:/} # its notes cost most where most objects end
            [ -z "${STORM_SOAK_HEAP:-}" ] || { libs=/tmp/lib/heap.so:$libs; env+=("UIMONKEY_HEAP=$STORM_SOAK_HEAP"); }
            ulimit -l unlimited # Engine locks all its memory, what it will ask for later included
        elif [ "${STORM_PLAIN:-0}" != 1 ]; then env+=(UIMK_POISON=1 MALLOC_PERTURB_=165); fi
        # shellcheck disable=SC2086
        $drop chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib LD_PRELOAD="$libs" \
            QT_QPA_PLATFORM=offscreen:configfile=/tmp/lib/screen.json QML_DISABLE_DISK_CACHE=1 ENGINEX_BOOTVID=0 "${env[@]}" \
            SBX_CARD="${UIMONKEY_CARD:-$card}" SBX_OUT="${UIMONKEY_OUT:-$outs}" SBX_IN=$ins SBX_CLOCK_HZ=48000 CTLSEQ_TRACE=/dev/null CTLSEQ_IDENTITY="${CTLSEQ_IDENTITY:-}" \
            /usr/Engine/Engine -d0 -noSplashScreen > "$O/engine-$n.log" 2>&1 &
        engine=$!
        rc=0 why=exit old=-1 quiet=$SECONDS now=$SECONDS
        while kill -0 "$engine" 2> /dev/null; do
            sleep 1
            rss=$(awk '/^VmRSS/{print $2}' "$R/proc/$engine/status" 2> /dev/null || true)
            [ -z "$rss" ] || printf '%s\t%s\t%s\t%s\n' "$((SECONDS - begin))" "$n" "$rss" "$(cut -d' ' -f1 /proc/loadavg)" >> "$O/memory.tsv"
            size=$(stat -c %s "$O/qt-$n.tsv" 2> /dev/null || echo 0)
            [ "$size" = "$old" ] || { old=$size quiet=$SECONDS; }
            if grep -aq 'UIMK DONE|' "$O/qt-$n.tsv" 2> /dev/null; then why=done
            elif [ $((SECONDS - quiet)) -gt 60 ]; then why=hang
            elif [ $((SECONDS - now)) -gt $((${left#-} + 240)) ]; then why=timeout
            elif [ -n "$rss" ] && [ "$rss" -gt 3000000 ]; then why=memory
            else continue; fi
            if [ "$why" = hang ]; then # where every thread stands
                timeout 60 gdb -p "$engine" -batch -ex 'set sysroot '"$R" -ex 'thread apply all bt 25' > "$O/hang-$n.txt" 2>&1 || true
            fi
            kill -KILL "$engine" 2> /dev/null || true
            break
        done
        wait "$engine" || rc=$?
        cp "$R"/tmp/uimk-shots/*.png "$O/shots/" 2> /dev/null || true
        printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$n" "$kind" "$seed" "$why" "$rc" "$((SECONDS - now))" "$(cat "$R/tmp/engine-quit-reason" 2> /dev/null | tr '\n' ' ' || true)" >> "$O/runs.tsv"
        [ -z "${STORM_SOAK:-}" ] || break # one Engine for the whole evening
        # A crash or a hang: its kind, and its last actions again (once for each kind).
        local sign
        sign=$(python3 -I "$storm_here/browse_storm.py" sign "$O" "$n")
        if [ "$kind" = storm ] && [ -n "$sign" ] && [ -z "${seen[$sign]:-}" ] && [ "${STORM_NO_REPLAY:-0}" != 1 ]; then
            seen[$sign]=1
            replay=$O/replay-$n.json kind=replay
            python3 -I "$storm_here/browse_storm.py" actions "$O/qt-$n.tsv" "${STORM_LAST:-20}" > "$replay"
            continue
        fi
        [ -z "${STORM_REPLAY:-}" ] || [ "$n" -lt "${STORM_REPLAY_TIMES:-1}" ] || break
        [ -z "${STORM_REPLAY:-}" ] || continue
        kind=storm replay='' seed=$((seed + 1000))
    done
    cp "$R/tmp/blocked.log" "$O/" 2> /dev/null || true
    rm -f "$O"/drives/*.img
    # The stand-ins hold the sandbox's name spaces.
    # shellcheck disable=SC2046
    kill $(jobs -p) 2> /dev/null || true
}
