#!/bin/bash
# Sandbox only, build host, never ships: films the Web Console on a phone (390 x 844 CSS pixels, two screen pixels each) for the website and
# the READMEs, and takes the pictures of it. The page and the service behind it are the real ones of this checkout; the streaming account is
# clip_service.py with our songs, the drive GIGS and its Stems are made by doc-shots-stems-fixture.py from the same songs.
#
#   bash tools/az01-packer/clip-console.sh <enginex-suite for this host> <songs folder, see clip_service.py> <out dir> [arguments of clip_console.py]
#
#   ... <out dir>                      the film: <out dir>/f/*.png, 30 a second, and its web files <out dir>/console.{mp4,webp,jpg}
#   ... <out dir> --pictures all       every picture of the website, phone and laptop, three languages, in one go: <out dir>/<language>/*.png
#   ... <out dir> --pictures 14,35     only these
#
#   CLIP_FONTS=<dir>   fonts of a phone (Roboto), used where the page asks for the system's own font
#   CLIP_TAG=v5.4.0.5-r2   the release the pictures are taken for (as the image's own release-tag file)
#   CLIP_MODS='<package> ...'   Mods that are installed and switched on first (default: three of docs/mods/packages)
#
# Needs root, chromium (or chromium-headless-shell), python3 with websockets, openssl, ffmpeg for the film. Everything runs in mount, network and PID namespaces of its own: the host's /data,
# /etc/enginex and /media are not touched, and there is no way out to the internet.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
if [ "${1:-}" != --inner ]; then
    suite=$(realpath "${1:?enginex-suite required}") songs=$(realpath "${2:?songs folder required}") out=$(realpath -m "${3:?out dir required}")
    shift 3
    mkdir -p "$out"
    exec unshare -m -n -p -u -i -f --kill-child bash "$0" --inner "$suite" "$songs" "$out" "$@"
fi
suite=$2 songs=$3 out=$4
shift 4
mods=${CLIP_MODS:-$(ls "$HERE"/../../docs/mods/packages/{sampler-sequencer,cpu-ram-monitor,keyboard-russian}-*.tar.gz)}
mount --make-rprivate /
mount -t proc proc /proc
hostname prime4
ip link set lo up
ip link add d0 type dummy; ip addr add 192.168.1.50/24 dev d0; ip link set d0 up
new=/tmp/clip-console-root
mkdir -p "$new"
mount -t tmpfs tmpfs "$new"
mkdir -p "$new"/{up,wk,root}
mount -t overlay overlay -o "lowerdir=/,upperdir=$new/up,workdir=$new/wk" "$new/root"
R=$new/root
for d in proc dev sys; do mount --rbind "/$d" "$R/$d"; done
mkdir -p "$R$out" "$R$songs" "$R/data" "$R/media" "$R/etc/enginex"
mount --bind "$out" "$R$out"; mount --bind -o ro "$songs" "$R$songs"
for d in data media tmp run sys/firmware; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/sys/firmware/devicetree/base" "$R/data/enginex/ui" "$R/data/enginex/state" "$R/media/GIGS" "$R/tmp/fake"
[ -z "${CLIP_TAG:-}" ] || printf '%s\n' "$CLIP_TAG" > "$R/etc/enginex/release-tag"
mount -t tmpfs -o size=58g tmpfs "$R/media/GIGS"
mkdir "$R/media/GIGS/Music"
mount --bind -o ro "$songs/tracks" "$R/media/GIGS/Music"
python3 -I "$HERE/doc-shots-stems-fixture.py" "$R" GIGS "$songs"
printf JC11 > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,jc11\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
cp "$HERE/../../rootfs-overlay/etc/enginex/version.txt" "$R/etc/enginex/version.txt"
printf 'lang=en\nsources=tidal,netease,spotify,deezer,soundcloud,beatport,applemusic\nknown=tidal,netease,spotify,deezer,soundcloud,beatport,applemusic\nscope=soundcloud\nanalysis_engine=beatgridx\n' > "$R/data/enginex/ui/settings.conf"
printf '{"UserID":5405001,"Username":"Harbour Nights"}' > "$R/data/enginex/state/soundcloud-owner.json"
printf '{"enabled":true,"slots":"after-grid","program":"serato"}' > "$R/data/enginex/ui/traktor-import.json" # the import page as a Serato user leaves it (#591)
# Machine commands are stand-ins: the page must never reach the host's.
for c in reboot poweroff shutdown systemctl kexec timedatectl hwclock rfkill iw connmanctl bluetoothctl busctl; do
    printf '#!/bin/sh\nexit 0\n' > "$R/tmp/fake/$c"; chmod 755 "$R/tmp/fake/$c"
done
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=clip -addext 'subjectAltName=DNS:i1.sndcdn.com' -keyout "$R/tmp/key.pem" -out "$R/tmp/cert.pem" 2>/dev/null
printf '127.0.0.1 localhost i1.sndcdn.com ipv4.connman.inmusicbrands.com\n' > "$R/tmp/hosts"
mount --bind "$R/tmp/hosts" "$R/etc/hosts"
cp "$suite" "$R/tmp/enginex-suite"
if [ -n "${CLIP_FONTS:-}" ]; then
    cp -r "$CLIP_FONTS" "$R/tmp/fonts"
    printf '<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig><include>/etc/fonts/fonts.conf</include><dir>/tmp/fonts</dir>%s</fontconfig>' \
        "$(for f in system-ui sans-serif; do printf '<match target="pattern"><test name="family"><string>%s</string></test><edit name="family" mode="prepend" binding="strong"><string>Roboto</string></edit></match>' $f; done)" > "$R/tmp/fonts.conf"
fi
in_root() { chroot "$R" /usr/bin/env -i PATH=/tmp/fake:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp LANG=C.UTF-8 SSL_CERT_FILE=/tmp/cert.pem ${CLIP_FONTS:+FONTCONFIG_FILE=/tmp/fonts.conf} "$@"; }
cp "$HERE/clip_service.py" "$HERE/clip_console.py" "$R/tmp/"
for m in $mods; do cp "$m" "$R/tmp/"; done
in_root python3 /tmp/clip_service.py 9130 "$songs" "$out/service.log" /tmp/cert.pem /tmp/key.pem 2> "$out/service.err" &
in_root setpriv --bounding-set=-sys_time,-sys_boot,-sys_module,-sys_rawio -- /tmp/enginex-suite stream-sync --listen :8080 --https-listen "" --access-token clip-code-0001 \
    --state-dir /data/enginex/state --database "/media/GIGS/Engine Library/Database2/m.db" --downloads /media/GIGS/EngineX --cpu 3 --relay-url "" --soundcloud-url http://127.0.0.1:9130/sc > "$out/stream-sync.log" 2>&1 &
for _ in $(seq 200); do ! curl -s -o /dev/null http://127.0.0.1:8080/ || break; sleep 0.1; done
post() { curl -sS --fail-with-body -b stream_sync=clip-code-0001 "$@" > "$out/mod.log" || { echo "Mod $m refused:"; cat "$out/mod.log"; exit 1; }; }
for m in $mods; do
    id=$(basename "$m" | sed 's/-[0-9][0-9.]*\.tar\.gz$//')
    post -H 'Content-Type: application/gzip' --data-binary "@$m" http://127.0.0.1:8080/api/mods/upload
    post -H 'Content-Type: application/json' -d "{\"id\":\"$id\",\"enabled\":true}" http://127.0.0.1:8080/api/mods
done
rc=0
in_root python3 /tmp/clip_console.py --url http://192.168.1.50:8080 --token clip-code-0001 --out "$out" "$@" || rc=$?
case " $* " in *" --pictures "*|*" --look "*) exit $rc ;; esac
[ "$rc" = 0 ] || exit "$rc"
fps=$({ printf '%s\n' "$@" | grep -A1 -x -e --fps || :; } | tail -1) # the web files: no sound; the page is flat colour, so quality is fixed instead of size
ff="ffmpeg -hide_banner -loglevel error -nostdin -y -framerate ${fps:-30}"
$ff -i "$out/f/%05d.png" -c:v libx264 -preset slow -crf 20 -profile:v high -pix_fmt yuv420p -vf scale=out_color_matrix=bt709:out_range=tv \
    -colorspace bt709 -color_primaries bt709 -color_trc bt709 -movflags +faststart "$out/console.mp4"
$ff -i "$out/f/%05d.png" -vf fps=12,scale=390:-2:flags=lanczos -c:v libwebp_anim -lossless 0 -quality 66 -compression_level 4 -loop 0 "$out/console.webp"
$ff -i "$out/f/00020.png" -q:v 3 "$out/console.jpg"
$ff -i "$out/f/%05d.png" -vf "fps=2,scale=195:-1,tile=10x4" -frames:v 1 "$out/console-sheet.png"
ls -l "$out"/console.* | awk '{ print $5, $9 }'
