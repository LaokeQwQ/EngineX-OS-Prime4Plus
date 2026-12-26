# Sandbox only, never shipped (TIDAL_WORLD of tidal-stems-sandbox.sh): a unit whose only network has no internet (#570).
#   OFFLINE_NET=cable   nothing but a cable to a computed CDJ-3000 (tools/prolink-interop/cdj-peer): link-local addresses, no DHCP, no DNS
#   OFFLINE_NET=wifi    that cable, and a Wi-Fi with a router that leads nowhere: a default route and a DNS server that never answer
#   OFFLINE_NET=online  that Wi-Fi, and a real way out (what Engine asks for is the stand-in's)
#   OFFLINE_LOGIN=tidal (default) an invented TIDAL account of the DJ's own, saved by Engine in an earlier session
#   OFFLINE_LOGIN=none  the DJ has no TIDAL account in Engine
#   OFFLINE_LOGIN=own   Engine has our stand-in's sign-in, as engine-ui-guard puts it there at every start (what most units have)
#   OFFLINE_LOGIN=out   that sign-in without its tokens, as Engine leaves it when it signs out
#   OFFLINE_CABLE=later the cable is not plugged in yet; case `later` of the driver does it
#   OFFLINE_STICK=<dir>  the unit's own stick: a rekordbox stick (tools/shadow-twin/rb_stick.py) imported by rb-bridge
#   OFFLINE_STATE=idle  ConnMan's word for the network at the start (default ready: an address, but no internet)
# The Wi-Fi also holds a WebDAV server with an address of its own, 192.168.77.2. The CDJ's stick is <work-dir>/cdj-stick (no-internet-driver.py --stick).
net=${OFFLINE_NET:-cable}
unshare -n sleep 86400 &
peer=$!
sleep 0.3
in_peer() { nsenter --net="$R/proc/$peer/ns/net" "$@"; }
cable() { # name: one end here, one at the peer (ip finds a process by its number in /proc, and the sandbox's own is under $R)
    ip link add "$1" type veth peer name "p-$1"
    unshare -m sh -c "mount --bind '$R/proc' /proc && ip link set 'p-$1' netns $peer"
    in_peer ip link set "p-$1" name "$1"
}
cable eth0
in_peer ip link set lo up
in_peer ip addr add 169.254.20.2/16 brd + dev eth0
in_peer ip link set eth0 up
if [ "${OFFLINE_CABLE:-}" != later ]; then
    ip addr add 169.254.10.1/16 brd + dev eth0
    ip link set eth0 up
fi
nameserver=127.0.0.1 # ConnMan's own proxy, with nobody behind it: refused at once
if [ "$net" != cable ]; then
    cable wlan0
    in_peer ip addr add 192.168.77.2/24 brd + dev wlan0
    in_peer ip link set wlan0 up
    ip addr add 192.168.77.10/24 brd + dev wlan0
    ip link set wlan0 up
    ip neigh replace 192.168.77.1 lladdr 02:00:00:00:77:01 dev wlan0 nud permanent
    ip route add default via 192.168.77.1
    nameserver=192.168.77.1
    in_peer python3 -I "$HERE/no-internet-webdav.py" 192.168.77.2 9300 "$W/plain.flac" "$O/webdav.log" 2> "$O/webdav.err" &
    printf '{"protocol":"","url":"","enabled":false,"webdav":[{"id":"00112233445566778899aabbccddeeff","name":"Home","url":"http://192.168.77.2:9300/dav/","username":"dj","password":"dav-pass","enabled":true}]}' \
        > "$R/data/enginex/ui/nas.json"
    chmod 600 "$R/data/enginex/ui/nas.json"
fi
echo "nameserver $nameserver" > "$O/resolv.conf"
rm -f "$R/etc/resolv.conf"; cp "$O/resolv.conf" "$R/etc/resolv.conf"
if [ "$net" != online ]; then
    echo "${OFFLINE_STATE:-ready}" > "$O/network" # ready is ConnMan's word for an address without internet
    cat "$L/etc/hosts" > "$O/hosts" 2>/dev/null || echo '127.0.0.1 localhost' > "$O/hosts" # the page Engine checks is out of reach
    WORLD=http://no-internet.example:$PORT # no such name until the driver's network("online") gives it an address
fi
case ${OFFLINE_LOGIN:-tidal} in
    tidal) printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\",\\"accessToken\\":\\"sandbox-access\\",\\"refreshToken\\":\\"sandbox-refresh\\"}"\n}\n' > "$R/data/StreamingAccounts.json" ;;
    none) rm -f "$R/data/StreamingAccounts.json" ;;
    own) printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\",\\"accessToken\\":\\"enginex\\",\\"refreshToken\\":\\"enginex\\"}"\n}\n' > "$R/data/StreamingAccounts.json" ;;
    out) printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\"}"\n}\n' > "$R/data/StreamingAccounts.json" ;;
    *) echo "OFFLINE_LOGIN=$OFFLINE_LOGIN: tidal, own, out or none" >&2; exit 2 ;;
esac
if [ -n "${OFFLINE_STICK:-}" ]; then # a rekordbox stick the unit has in its own port, imported as EngineX does (#579)
    cp -a "$OFFLINE_STICK/." "$R/media/STICK/"
    chroot "$R" /mnt/ex/enginex-suite rb-bridge --mount-path /media/STICK >> "$O/rb-bridge.log" 2>&1 || true
fi
in_peer "$W/cdj-peer" -ip 169.254.20.2 -root "$W/cdj-stick" 2> "$O/cdj.log" &
sync_args+=(--embed-prolink=true --prolink-state-file /tmp/enginex-prolink.json)
[ -z "${OFFLINE_EXTRA:-}" ] || . "$OFFLINE_EXTRA" # one's own change of the world, for a trial
