#!/bin/bash
# Re-render documentation screenshots for EngineX OS using eglfs KMS on the build host.
#
# Usage:
#   bash tools/az01-packer/doc-shots.sh [UPDATE_IMG] [NEXT_VERSION] [OUT_DIR]
#
# Modes:
#   DOC_SHOT_ALL=1             Render all documentation screenshots (Console, Settings pages, Copy, About)
#   DOC_SHOT_CONSOLE=1         Take the Web Console pictures (clip-console.sh --pictures all), phone and laptop, in 3 languages
#   DOC_SHOT_SONGS=<dir>       Songs of clip_music.py --pack for the Web Console pictures (needed with DOC_SHOT_CONSOLE / DOC_SHOT_ALL)
#   DOC_SHOT_SETTINGS_PAGES=1  Render Settings -> Device (06b) and Services (13) in 3 languages
#                              (DOC_SHOT_PAGES="library" renders only Profile -> Library, written as 26-profile-library.png;
#                               DOC_SHOT_PAGES="analysis" renders the Analysis Engine row of Profile -> Library, written as
#                               30-profile-library-analysis-engine.png (use it with DOC_SHOT_SET_PROPS='{"scAnalyzer":"beatgridx"}');
#                               DOC_SHOT_PAGES="colorfx" renders Profile -> Playback on an all-in-one with the Color FX rows,
#                               written as 33-profile-playback-color-fx.png; use it with DOC_SHOT_BOARD=JC11;
#                               playback (16), layout (11), mixer (38), mic (39), stemsfx (40), tracksound (43) and dvs (no picture of the site): see the page list below)
#   DOC_SHOT_SETTINGS_COPY=1   Render Settings -> Copy (21b) in 3 languages
#   DOC_SHOT_PROFILES=1        Render Profile -> Playback (16) and Display (17) in 3 languages
#   DOC_SHOT_USB_PROFILE=1     Render the Load drive profile prompt (21a) in 3 languages
#   DOC_SHOT_SSQA=on|off|tap   Top bar with the SoundSwitch quick access on or off (one shot per language), or a tap on the button and
#                              a check that the stock SoundSwitch view opens; use DOC_SHOT_BOARD=JC11 and DOC_SHOT_PACKS="en zh-Hans"
#   DOC_SHOT_LIGHTING=on|off   With DOC_SHOT_SSQA=on: set the stock Engine Lighting switch before the shot (the quick access icon is shown only while it is on)
#   DOC_SHOT_EQ_BADGES=off|on  Status bar channel EQ/Stems mode badges (#463) with the setting off or on as Engine starts, then switched
#                              live twice the way the Settings row does it; a shot of each state (eq-badges-probe.qml; an all-in-one board)
#   DOC_SHOT_SCREENSAVER=settings|main  Start the stock screen saver (Settings > Device > Screen Saver Time preview) on Settings >
#                              About / Update or the main view, at DOC_SHOT_UI_SCALE; fails unless its dim layer covers the whole window
#                              (screensaver-probe.qml); with DOC_SHOT_STOCK_QRC=1 the same on stock
#   DOC_SHOT_LANG_SWITCH=zh-Hans:en  Switch the deck language on Settings > Device > Language (real touch), no restart, then start fresh
#                              in the new language; fails when any text of Settings > Device, the library views or Sources differs (lang_switch_compare.py)
#   DOC_SHOT_OVERLAP=1         Check only: every Layout / Profile / Settings list row in 4 languages; fails when
#                              options cover the label, each other or the screen edge (settings-overlap-probe.qml)
#   DOC_SHOT_GEN2              (set by itself for an official AZ0x image such as fw-5.4.0/SCLIVE4-5.4.0-Update.img) hook, identity fixture
#                              and suite come from this checkout; DOC_SHOT_SUITE is copied into the sandbox
#   DOC_SHOT_AZ04_HOOK         A native AArch64 hook already built on the GPU host. With JP24/RMZ2 this selects the
#                              AZ04 identity fixture compiler and stages that hook; armhf images keep the cross build.
#   DOC_SHOT_CUSTOM_PROBE      A QML probe to capture one real eglfs frame to DOC_SHOT_CUSTOM_OUT (Engine stops once it logs "CUSTOM-PROBE SHOT-SAVED").
#   DOC_SHOT_STOCK_ONLY        For an AZ04 stock comparison: stage only the sandbox identity fixture, no EngineX hook or UI pack.
#   DOC_SHOT_STOCK_QRC         Use the lab's unmodified 5.4.0 QRC tree as the staged UI pack; the sandbox hook remains only to
#                              preload the identity fixture and replace files with that stock QRC (safe-mode stock UI comparison).
#   DOC_SHOT_MOCK_VERSION      Bind this version into the stock rootfs for a release-bundle screenshot (for example 5.4.0.4).
#   DOC_SHOT_VIEW=4d           With DOC_SHOT_DECK_HEADER: the stock four-deck view (deck count 4) instead of two decks
#   DOC_SHOT_HDR_TITLES        With DOC_SHOT_DECK_HEADER: JSON [[title, artist], ...] per deck (default: four long pairs)
#   DOC_SHOT_HDR_FLOW=l2s      With DOC_SHOT_VIEW=4d: load every deck in the 2-deck view first, then switch to 4 decks, back to 2 and to 4
#                              again (headers created on loaded decks); default s2l switches first and loads after
#   DOC_SHOT_TRACK_DIR=dir     With a second-generation image: *.wav files copied to /data/music and the sandbox ALSA null card (tracks can load)
#   DOC_SHOT_BOARD=JC11        Board the sandbox reports (default JP07); use the image of the same board
#   DOC_SHOT_SPLASH=1          Keep Engine's boot splash and the startup film (default: -noSplashScreen, no film player)
#   DOC_SHOT_SCREEN_WIDTH / DOC_SHOT_SCREEN_HEIGHT   Screen size (default 1280x800); 800x1280 is the portrait SYSTEM ONE
#   DOC_SHOT_CONSOLE_HEIGHT=6600   Height in CSS pixels of the Web Console window (default 6600: the page is taller since the Stems Manager)
#   DOC_SHOT_CONSOLE_OPEN="libraryAnalyzeCard"   Web Console cards (<details id=...>) rendered opened
#   DOC_SHOT_CONSOLE_CLICK="stemsRefreshBtn"     Web Console buttons tapped after the page loaded
#   DOC_SHOT_STEMS_FIXTURE=1   A stick with Stems of EngineX, the deck and Desktop in the sandbox (doc-shots-stems-fixture.py)
#   DOC_SHOT_COLOR_FX=1        Write the Color FX ready heartbeat in the sandbox, as the hook does on an all-in-one, so the Color FX rows show
#   DOC_SHOT_SETTINGS_CONF     Extra lines for the sandbox's ui/settings.conf, separated by \n (for example "pioneer_fx=low_cut_echo"). stream-sync
#                              (the Web Console) reads them; the on-screen UI does not, see DOC_SHOT_SET_PROPS
#   DOC_SHOT_SET_PROPS         With DOC_SHOT_SETTINGS_PAGES: JSON object of UI state properties set just before the shot, for example
#                              '{"scColorFxAvailable":true,"scPioneerFx":"low_cut_echo"}' or '{"scAnalyzer":"beatgridx"}' (the sandbox UI is not signed in to stream-sync)
#   DOC_SHOT_MODS=dir          Mods as on the internal storage: its folders go to /data/enginex/mods, its mods-state.json says which are on
#   DOC_SHOT_UI_SCALE=110      Start with Layout -> UI Scale set to this percent (75-110)
#   DOC_SHOT_KEYBOARD=1        Render stock English, Russian Mod and Hebrew Mod keyboards
#   DOC_SHOT_PACKS="en es"     Languages the overlap check walks (default: en zh-Hans zh-Hant es)
#   DOC_SHOT_PAGE_SHOTS=1      With DOC_SHOT_OVERLAP=1 and DOC_SHOT_RAW_DIR: also save one screenshot of every page the check walks,
#                              in <language>-pages/ (for a person to look at; the pass or fail still comes from the probe)
#   (default)                  Render About & Update screenshots (06, 06c, shot-about-*)
#
# Arguments:
#   UPDATE_IMG    Path to SC5000-*-Update.img
#   NEXT_VERSION  Mock newer version for OTA screenshot (default: v5.4.0.2)
#   OUT_DIR       Repository root directory (default: repo root containing this script)
#
# Requirements:
#   - Runs on the build host (aarch64 with 32-bit EL0) as root
#   - /dev/dri/card0 available (virtio-gpu), or set DOC_SHOT_DRM_CARD (for example card1 on the build host)
#   - Memory limit per process <= 4G

set -euo pipefail

REPO=$(cd "$(dirname "$0")/../.." && pwd)
mapfile -t LEGACY_INPUTS < <(PYTHONPATH="$REPO/tools/az01-packer" python3 -c \
    'import legacy_names as legacy; print(legacy.DATA_DIR); print(legacy.IMAGE_DIR); print(legacy.LAB)')
DEFAULT_IMG="/var/tmp/enginex-release-5.4.0.1/SC5000-5.4.0.1-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img"
[ -f "$DEFAULT_IMG" ] || DEFAULT_IMG="/var/tmp/enginex-dryrun-5401/SC5000-5.4.0.1-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img"
IMG=${1:-$DEFAULT_IMG}
NEXTV=${2:-v5.4.0.2}
OUT_REPO=${3:-$REPO}

if [ "${1:-}" = "--render-one" ]; then
    # Internal worker in private mount namespace
    W=$2
    IMG_EXT2=$3
    LANG_PACK=$4
    LANG_SETTING=$5
    MOCK_TAG=$6
    OUT_PNG=$7

    mount --make-rprivate /
    ip link set lo up

    # 1. Start mock GitHub release server
    cat > "$W/mock/release.json" <<JSON
{
  "tag_name": "$MOCK_TAG",
  "html_url": "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/$MOCK_TAG",
  "assets": [
    {
      "name": "SC5000-5.4.0.1-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img",
      "browser_download_url": "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/download/$MOCK_TAG/SC5000-5.4.0.1-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img"
    }
  ]
}
JSON

    python3 -I - <<'PY' "$W/mock" "$W/tls/leaf.pem" "$W/tls/leaf.key" 2> "$W/mock.log" &
import http.server, os, ssl, sys
root = sys.argv[1]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.endswith('/releases/latest'):
            data = open(os.path.join(root, 'release.json'), 'rb').read()
            self.send_response(200); self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(data))); self.end_headers()
            self.wfile.write(data)
            return
        self.send_error(404)
    def log_message(self, fmt, *args): pass
srv = http.server.ThreadingHTTPServer(('127.0.0.1', 443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(sys.argv[2], sys.argv[3])
srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
srv.serve_forever()
PY
    MOCK_PID=$!
    trap 'kill "$MOCK_PID" 2>/dev/null || true' EXIT

    # 2. Mount rootfs
    R=$W/root
    rm -rf "$R"
    mkdir -p "$R"
    mount -o loop,ro "$IMG_EXT2" "$R"

    for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
    mount -t tmpfs tmpfs "$R/var"
    mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache" "$R/var/lib/dbus"
    ln -sf volatile/tmp "$R/var/tmp"
    ln -sf volatile/log "$R/var/log"
    ln -sf ../run "$R/var/run"
    ln -sf ../run/lock "$R/var/lock"
    printf "1234567890abcdef1234567890abcdef\n" > "$R/var/lib/dbus/machine-id"

    # Dev nodes & DRI
    mkdir -p "$R/dev/dri" "$R/dev/shm" "$R/dev/pts"
    for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
    mount --bind /dev/dri "$R/dev/dri"

    # Sysfs
    for d in class devices bus; do
        mkdir -p "$R/sys/$d"
        mount --bind "/sys/$d" "$R/sys/$d"
        mount -o remount,bind,ro "$R/sys/$d"
    done
    mkdir -p "$R/sys/firmware/devicetree/base"
    BOARD=${DOC_SHOT_BOARD:-JP07}
    printf '%s' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
    printf 'inmusic,%s\0rockchip,rk3288\0' "$(echo "$BOARD" | tr 'A-Z' 'a-z')" > "$R/sys/firmware/devicetree/base/compatible"

    # Procfs & interrupts
    mount -t proc -o ro proc "$R/proc"
    mount --bind "$W/interrupts" "$R/proc/interrupts"
    mount -t tmpfs tmpfs "$R/proc/irq"
    irq_names='41:ttyS0'
    case "$BOARD" in
        JP24|RMZ2) irq_names='41:ttyS0 42:dwc3 43:fea10000.dma-controller' ;;
    esac
    for spec in $irq_names; do
        n=${spec%%:*}
        mkdir -p "$R/proc/irq/$n"
        printf 'f\n' > "$R/proc/irq/$n/smp_affinity"
        printf '0-3\n' > "$R/proc/irq/$n/smp_affinity_list"
    done

    # Network / hosts & TLS trust
    mount --bind "$W/hosts" "$R/etc/hosts"
    if [ -n "${DOC_SHOT_MOCK_VERSION:-}" ] && [ -f "$R/etc/enginex/version.txt" ]; then
        printf '%s\n' "$DOC_SHOT_MOCK_VERSION" > "$W/mock-version.txt"
        mount --bind "$W/mock-version.txt" "$R/etc/enginex/version.txt"
    fi
    bundle=$R$(chroot "$R" /bin/readlink -f /etc/ssl/certs/ca-certificates.crt)
    cat "$bundle" "$W/tls/ca.pem" > "$W/ca.crt"
    mount --bind "$W/ca.crt" "$bundle"

    # ScreenConfiguration.json binding
    mount --bind "$W/ScreenConfiguration.json" "$R/usr/Engine/ScreenConfiguration/Default/ScreenConfiguration.json"
    if [ -d "$R/usr/Engine/ScreenConfiguration/$BOARD" ]; then
        touch "$R/usr/Engine/ScreenConfiguration/$BOARD/ScreenConfiguration.json" 2>/dev/null || true
        mount --bind "$W/ScreenConfiguration.json" "$R/usr/Engine/ScreenConfiguration/$BOARD/ScreenConfiguration.json" || true
    fi

    # D-Bus
    mkdir -p "$R/run/dbus"
    chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile

    # /data setup
    mkdir -p "$R/data/enginex/ui/packs"
    ln -sf enginex "$R${LEGACY_INPUTS[0]}"
    if [ "${DOC_SHOT_STOCK_ONLY:-0}" = 1 ]; then
        mkdir -p "$R/data/enginex/ui/packs/$LANG_PACK/Skins/Common/Items"
    elif [ "${DOC_SHOT_STOCK_UI:-0}" = 1 ]; then
        mkdir -p "$R/data/enginex/ui/packs/$LANG_PACK"  # stock track list: the pack holds only the probe below
    else
        cp -a "$W/packs/$LANG_PACK" "$R/data/enginex/ui/packs/"
        [ ! -d "$W/packs/icons" ] || cp -a "$W/packs/icons" "$R/data/enginex/ui/"
    fi
    if [ -f "$W/probe.qml" ]; then
        mkdir -p "$R/data/enginex/ui/packs/$LANG_PACK/Skins/Common/Items"
        cp "$W/probe.qml" "$R/data/enginex/ui/packs/$LANG_PACK/Skins/Common/Items/QmlWarnings.qml"
    fi

    printf 'lang=%s\n' "$LANG_SETTING" > "$R/data/enginex/ui/settings.conf"
    if [ "${DOC_SHOT_KEYBOARD:-0}" = 1 ]; then
        mkdir -p "$R/data/enginex/ui/keyboard_layouts"
        cp -a "$W/keyboard_layouts/$DOC_SHOT_KEYBOARD_STATE" "$R/data/enginex/ui/keyboard_layouts/"
        if [ "$DOC_SHOT_KEYBOARD_STATE" != en_US ]; then
            mkdir -p "$R/data/enginex/ui/mods-keyboard-overlay"
            printf 'keyboard_layouts/%s/main.qml\nkeyboard_layouts/%s/numbers.qml\nkeyboard_layouts/%s/symbols.qml\n' "$DOC_SHOT_KEYBOARD_STATE" "$DOC_SHOT_KEYBOARD_STATE" "$DOC_SHOT_KEYBOARD_STATE" > "$R/data/enginex/ui/mods-keyboard-overlay/manifest"
            if [ "$DOC_SHOT_KEYBOARD_STATE" = he_IL ]; then
                cp "$W/keyboard_layouts/he_IL/NotoSansHebrew-Regular.ttf" "$R/data/enginex/ui/keyboard_layouts/he_IL/"
            fi
        fi
    fi
    [ -z "${DOC_SHOT_UI_SCALE:-}" ] || printf 'ui_scale=%s\n' "$DOC_SHOT_UI_SCALE" >> "$R/data/enginex/ui/settings.conf"
    if [ -n "${DOC_SHOT_MODS:-}" ]; then
        cp -r "$DOC_SHOT_MODS" "$R/data/enginex/mods"
        mv "$R/data/enginex/mods/mods-state.json" "$R/data/enginex/ui/mods-state.json"
    fi
    [ -z "${DOC_SHOT_SETTINGS_CONF:-}" ] || printf '%b\n' "$DOC_SHOT_SETTINGS_CONF" >> "$R/data/enginex/ui/settings.conf"
    if [ "${DOC_SHOT_COLOR_FX:-0}" = 1 ]; then
        # The hook of an all-in-one rewrites this file once a second while the channel knobs can play Color FX; stream-sync reads it.
        ( while :; do printf 'armhf-cfx-v1\n' > "$R/run/enginex-colorfx.ready"; sleep 0.5; done ) &
    fi
    printf '{\n    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\",\\"accessToken\\":\\"enginex\\",\\"refreshToken\\":\\"enginex\\"}"\n}\n' > "$R/data/StreamingAccounts.json"

    # Console shots: serve the console of the suite built from this checkout.
    if [ -n "${DOC_SHOT_SUITE:-}" ] && [ "${DOC_SHOT_GEN2:-0}" != 1 ]; then
        mount --bind "$DOC_SHOT_SUITE" "$R/usr/local/bin/stream-sync"
    fi

    # Web Console Stems Manager: a stick with Stems made by EngineX, by the deck and by Engine DJ Desktop (DOC_SHOT_STEMS_FIXTURE=1)
    if [ "${DOC_SHOT_STEMS_FIXTURE:-0}" = 1 ]; then
        [ -d "$R/media" ] || { echo "FAIL: the image has no /media" >&2; exit 1; }
        mount -t tmpfs tmpfs "$R/media"
        python3 -I "$REPO/tools/az01-packer/doc-shots-stems-fixture.py" "$R"
    fi

    # The sandbox ALSA null card's output channels: a player's 4, an all-in-one's mixer 8 (as layer-switch-sandbox.sh); with 4 an
    # all-in-one's Engine never finishes loading a track.
    case "${DOC_SHOT_BOARD:-JP07}" in JP07|JP08|JP13|JP14) SBX_OUTS=4 ;; *) SBX_OUTS=8 ;; esac
    SBX_OUTS=${DOC_SHOT_SBX_OUT:-$SBX_OUTS}
    # The card name the device manager matches: PRIME 4 (JC11) names its card "PRIME 4 Audio" (as dvs-sandbox.sh); with the board code
    # Engine finds no audio device there and never loads a track.
    case "${DOC_SHOT_BOARD:-JP07}" in JC11) SBX_CARDNAME="PRIME 4 Audio" ;; *) SBX_CARDNAME=${DOC_SHOT_BOARD:-JP07} ;; esac
    SBX_CARDNAME=${DOC_SHOT_SBX_CARD:-$SBX_CARDNAME}

    # Second-generation model (DOC_SHOT_GEN2): the stock rootfs has no hook, no suite and no identity; stage them in a tmpfs.
    PRELOAD=/etc/enginex/libengine-ui-hook.so
    SYNC_BIN=/usr/local/bin/stream-sync
    if [ "${DOC_SHOT_GEN2:-0}" = 1 ]; then
        [ -d "$R/mnt" ] || { echo "FAIL: the image has no /mnt" >&2; exit 1; }
        mount -t tmpfs tmpfs "$R/mnt"
        mkdir -p "$R/mnt/gen2"
        cp "$W/gen2/gen2-identity.so" "$R/mnt/gen2/"
        if [ "${DOC_SHOT_STOCK_ONLY:-0}" != 1 ]; then
            cp "$W/gen2/libengine-ui-hook.so" "$R/mnt/gen2/"
            PRELOAD=/mnt/gen2/gen2-identity.so:/mnt/gen2/libengine-ui-hook.so
        else
            PRELOAD=/mnt/gen2/gen2-identity.so
        fi
        # The sandbox ALSA null card goes into the sandbox too (it was only named on LD_PRELOAD: no audio card, no track loaded)
        [ ! -f "$W/gen2/alsa-null-fixture.so" ] || { cp "$W/gen2/alsa-null-fixture.so" "$R/mnt/gen2/"; PRELOAD=$PRELOAD:/mnt/gen2/alsa-null-fixture.so; }
        [ -z "${DOC_SHOT_SUITE:-}" ] || { cp "$DOC_SHOT_SUITE" "$R/mnt/gen2/stream-sync"; chmod 755 "$R/mnt/gen2/stream-sync"; SYNC_BIN=/mnt/gen2/stream-sync; }
    fi

    # Tracks and the sandbox ALSA null card (DOC_SHOT_DECK_HEADER): staged for first-generation images too
    if [ -n "${DOC_SHOT_TRACK_DIR:-}" ]; then
        mkdir -p "$R/data/music"; cp "$DOC_SHOT_TRACK_DIR"/*.wav "$R/data/music/"
        if [ "${DOC_SHOT_GEN2:-0}" != 1 ] && [ -f "$W/gen2/alsa-null-fixture.so" ]; then
            cp "$W/gen2/alsa-null-fixture.so" "$R/tmp/alsa-null-fixture.so"; PRELOAD=$PRELOAD:/tmp/alsa-null-fixture.so
        fi
    fi

    # Start stream-sync
    mkdir -p "$R/tmp/home"
    [ "${DOC_SHOT_PAGE_SHOTS:-0}" != 1 ] || mkdir -p "$R/tmp/probe-shots"
    chroot "$R" $SYNC_BIN --listen :8080 --cpu 3 > "$W/stream-sync.log" 2>&1 &
    SYNC_PID=$!

    # Wait for stream-sync to be ready
    for i in $(seq 1 40); do
        if curl -sf http://127.0.0.1:8080/v1/enginex/ui >/dev/null 2>&1; then
            break
        fi
        sleep 0.1
    done

    if [ -n "${DOC_SHOT_CONSOLE_LANG:-}" ]; then
        # A tiny proxy adds the console access code (read from the sandbox, never printed);
        # headless Chromium shares this network namespace and shoots a tall window.
        TOKEN_FILE=$(find "$R/tmp/home" "$R/root" "$R/data" -maxdepth 4 -name access-token 2>/dev/null | head -1)
        [ -n "$TOKEN_FILE" ] || { echo "FAIL: no console access code in the sandbox" >&2; exit 1; }
        python3 -I - "$TOKEN_FILE" <<'PY' 2> "$W/console-proxy.log" &
import http.client, http.server, os, socketserver, sys
code = open(sys.argv[1], encoding="utf-8").read().strip()
# DOC_SHOT_CONSOLE_OPEN="id1,id2": console cards (<details id=...>) shown opened, as after a tap on their title
opened = [i for i in os.environ.get("DOC_SHOT_CONSOLE_OPEN", "").split(",") if i.strip()]
# DOC_SHOT_CONSOLE_CLICK="id": console buttons tapped 2.5 s after the page loaded (stemsRefreshBtn lists the Stems)
clicked = [i for i in os.environ.get("DOC_SHOT_CONSOLE_CLICK", "").split(",") if i.strip()]
# DOC_SHOT_CONSOLE_JS: a script run 2.5 s after the page loaded (for example choosing a Performance Mode level to show its dialog)
extra_js = os.environ.get("DOC_SHOT_CONSOLE_JS", "")
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        c = http.client.HTTPConnection("127.0.0.1", 8080, timeout=20)
        c.request("GET", self.path, headers={"Cookie": "stream_sync=" + code})
        r = c.getresponse(); body = r.read()
        if (opened or clicked or extra_js) and r.getheader("Content-Type", "").startswith("text/html"):
            script = ("<script>addEventListener('load',()=>{for(const id of %s){const d=document.getElementById(id);if(d)d.open=true}"
                      "setTimeout(()=>{for(const id of %s){const b=document.getElementById(id);if(b)b.click()}%s},2500)})</script>"
                      % (repr(opened), repr(clicked), ";" + extra_js if extra_js else ""))
            body = body.replace(b"</html>", script.encode() + b"</html>", 1)   # the console page has no </body>
        self.send_response(r.status)
        for k, v in r.getheaders():
            if k.lower() not in ("transfer-encoding", "connection", "content-length", "set-cookie"):
                self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers(); self.wfile.write(body)
    do_HEAD = do_GET
    def log_message(self, *a): pass
class S(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
S(("127.0.0.1", 18080), H).serve_forever()
PY
        PROXY_PID=$!
        sleep 1
        timeout 90 chromium-headless-shell --no-sandbox --disable-gpu --hide-scrollbars             --user-data-dir="$W/chrome-$DOC_SHOT_CONSOLE_LANG" --force-device-scale-factor=2             --window-size=1280,${DOC_SHOT_CONSOLE_HEIGHT:-6600} --virtual-time-budget=12000             --screenshot="$OUT_PNG" "http://127.0.0.1:18080/?lang=$DOC_SHOT_CONSOLE_LANG" > "$W/chromium.log" 2>&1 || true
        kill "$PROXY_PID" "$SYNC_PID" "$MOCK_PID" 2>/dev/null || true
        trap - EXIT
        [ -s "$OUT_PNG" ] || { echo "FAIL: $OUT_PNG not generated" >&2; exit 1; }
        echo "PASS: $OUT_PNG rendered successfully"
        exit 0
    fi

    # Shots and probes want the decks, not the start picture or its film: render without them (stock -noSplashScreen, no film player)
    # unless DOC_SHOT_SPLASH=1.
    SPLASH_ARGS=-noSplashScreen SPLASH_ENV=ENGINEX_BOOTVID=0
    [ "${DOC_SHOT_SPLASH:-0}" != 1 ] || SPLASH_ARGS= SPLASH_ENV=
    # Run Engine (in overlap mode stop promptly once the probe writes /tmp/shot.png, since Qt.quit() has no receiver in Engine 5.4.0)
    if [ "${DOC_SHOT_OVERLAP:-0}" = 1 ] || [ "${DOC_SHOT_TAP_PREVIEW:-0}" = 1 ] || [ -n "${DOC_SHOT_SSQA:-}" ] || [ "${DOC_SHOT_DECK_HEADER:-0}" = 1 ] || [ -n "${DOC_SHOT_EQ_BADGES:-}" ] || [ -n "${DOC_SHOT_LANG_SWITCH:-}" ] || [ -n "${DOC_SHOT_CUSTOM_PROBE:-}" ] || [ -n "${DOC_SHOT_SCREENSAVER:-}" ]; then
        timeout --kill-after=5s "${DOC_SHOT_ENGINE_TIMEOUT:-35}s" chroot "$R" /usr/bin/env -i \
            PATH=/usr/bin:/bin:/usr/sbin:/sbin \
            HOME=/tmp/home \
            LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib \
            LD_PRELOAD=$PRELOAD \
            "SBX_CARD=$SBX_CARDNAME" SBX_OUT=$SBX_OUTS SBX_IN=2 SBX_CLOCK_HZ=48000 SBX_HEADLESS_VSYNC=1 \
            QT_QPA_PLATFORM=eglfs \
            QT_QPA_EGLFS_INTEGRATION=eglfs_kms \
            LIBGL_ALWAYS_SOFTWARE=1 \
            QML_DISABLE_DISK_CACHE=1 \
            MALLOC_ARENA_MAX=1 \
            $SPLASH_ENV /usr/Engine/Engine -d0 $SPLASH_ARGS > "$W/engine-$LANG_SETTING.log" 2>&1 &
        ENG_PID=$!
        while kill -0 "$ENG_PID" 2>/dev/null; do
            if [ -s "$R/tmp/shot.png" ] && grep -aEq '((OVERLAP|TAPPV|SSQA|EQBADGE|LANGSW|CUSTOM|SCRSAVER)-PROBE|DECKHDR) SHOT-SAVED' "$W/engine-$LANG_SETTING.log" 2>/dev/null; then
                sleep 0.5
                kill "$ENG_PID" 2>/dev/null || true
                break
            fi
            sleep 0.5
        done
        wait "$ENG_PID" 2>/dev/null || true
    else
        timeout --kill-after=5s "${DOC_SHOT_ENGINE_TIMEOUT:-35}s" chroot "$R" /usr/bin/env -i             PATH=/usr/bin:/bin:/usr/sbin:/sbin             HOME=/tmp/home             LD_LIBRARY_PATH=/usr/lib:/usr/qt/lib             LD_PRELOAD=$PRELOAD             "SBX_CARD=$SBX_CARDNAME" SBX_OUT=$SBX_OUTS SBX_IN=2 SBX_CLOCK_HZ=48000 SBX_HEADLESS_VSYNC=1             QT_QPA_PLATFORM=eglfs             QT_QPA_EGLFS_INTEGRATION=eglfs_kms             LIBGL_ALWAYS_SOFTWARE=1             QML_DISABLE_DISK_CACHE=1             MALLOC_ARENA_MAX=1             $SPLASH_ENV /usr/Engine/Engine -d0 $SPLASH_ARGS > "$W/engine-$LANG_SETTING.log" 2>&1 || true
    fi

    kill "$SYNC_PID" 2>/dev/null || true
    kill "$MOCK_PID" 2>/dev/null || true
    trap - EXIT

    if [ -d "$R/tmp/probe-shots" ]; then
        rm -rf "$(dirname "$OUT_PNG")/$LANG_PACK-pages"
        cp -r "$R/tmp/probe-shots" "$(dirname "$OUT_PNG")/$LANG_PACK-pages"
    fi
    if [ -f "$R/tmp/shot.png" ]; then
        cp "$R/tmp/shot.png" "$OUT_PNG"
        echo "PASS: $OUT_PNG rendered successfully"
    else
        echo "FAIL: $OUT_PNG not generated" >&2
        exit 1
    fi
    exit 0
fi

# Main host entrypoint
[ "$(uname -m)" = "aarch64" ] || { echo "Error: an aarch64 build host is required" >&2; exit 1; }
[ -e "$IMG" ] || { echo "Error: image file $IMG not found" >&2; exit 1; }

W=/var/tmp/doc-shots-work-$$
mkdir -p "$W/tls" "$W/mock" "$W/packs" "$W/raw"
if [ "${DOC_SHOT_KEEP_WORK:-0}" = 1 ]; then
    trap ':' EXIT
else
    trap 'rm -rf "$W" 2>/dev/null || true' EXIT
fi

echo "==> Unpacking image $IMG..."
if [ "$(dd if="$IMG" bs=1 count=4 2>/dev/null)" = "AZ0x" ]
then
    # DOC_SHOT_GEN2=1: the official image of a second-generation model (its rootfs stays stock; EngineX only adds the UI hook and
    # the UI pack under /data on a real deck). The hook and a sandbox-only identity fixture come from this checkout.
    python3 - "$REPO" "$IMG" "$W/image" <<'PY'
import gzip, importlib.util, lzma, subprocess, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
with open(image, 'rb') as f:
    head = f.read(az0x.HEADER_SIZE)
    r = next(r for r in az0x.parse_header(head)['records'] if r['name'] == 'rootfs')
    f.seek(r['offset']); payload = f.read(r['size'])
out.mkdir(parents=True)
if payload.startswith(b'\xfd7zXZ\0'): data = lzma.decompress(payload)
elif payload.startswith(b'\x28\xb5\x2f\xfd'): data = subprocess.run(['zstd', '-dc'], input=payload, capture_output=True, check=True).stdout
elif payload.startswith(b'\x1f\x8b'): data = gzip.decompress(payload)
else: data = payload
(out/'rootfs.ext2').write_bytes(data)
PY
    export DOC_SHOT_GEN2=1
elif [ "$(dd if="$IMG" bs=1 count=8 2>/dev/null)" = "ENGINEX_" ]
then
    python3 - "$REPO" "$IMG" "$W/image" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
repo, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location('az0x', repo/'tools/az01-packer/az0x_packer.py')
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)['records'] if r['name'] == 'rootfs')
payload = b[r['offset']:r['offset']+r['size']]
out.mkdir(parents=True)
(out/'rootfs.ext2').write_bytes((lzma.decompress if payload.startswith(b'\xfd7zXZ\0') else gzip.decompress)(payload))
PY
else
    python3 "$REPO/tools/az01-packer/az01_packer.py" unpack "$IMG" --output "$W/image" > "$W/unpack.json"
fi
if [ "${DOC_SHOT_GEN2:-0}" = 1 ]; then
    mkdir -p "$W/gen2"
    if [ "${DOC_SHOT_STOCK_ONLY:-0}" = 1 ]; then
        gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/gen2/gen2-identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
    elif [ -n "${DOC_SHOT_AZ04_HOOK:-}" ]; then
        gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/gen2/gen2-identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
        [ -s "$DOC_SHOT_AZ04_HOOK" ] || { echo "Error: DOC_SHOT_AZ04_HOOK is not a file" >&2; exit 1; }
        cp "$DOC_SHOT_AZ04_HOOK" "$W/gen2/libengine-ui-hook.so"
    else
        command -v arm-linux-gnueabihf-gcc >/dev/null || { echo "Error: arm-linux-gnueabihf-gcc is required for a second-generation model" >&2; exit 1; }
        arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/gen2/gen2-identity.so" "$REPO/tools/az01-packer/cc-fit-identity.c"
        cp "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$W/gen2/libengine-ui-hook.so"
    fi
    # Engine only loads and plays tracks with an audio card: the sandbox-only ALSA null card (DOC_SHOT_TRACK_DIR)
    if [ -n "${DOC_SHOT_TRACK_DIR:-}" ]; then
        arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/gen2/alsa-null-fixture.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    fi
fi
IMG_EXT2=$W/image/rootfs.ext2
[ -f "$IMG_EXT2" ] || { echo "Error: unpacked rootfs.ext2 not found" >&2; exit 1; }

# /etc/enginex since 5.3.0.5 (#234); use the migration reader for older images.
CURR_VERSION=$(debugfs -R "cat /etc/enginex/version.txt" "$IMG_EXT2" 2>/dev/null | grep -E '^[0-9]' | head -1 || true)
[ -n "$CURR_VERSION" ] || CURR_VERSION=$(debugfs -R "cat ${LEGACY_INPUTS[1]}/version.txt" "$IMG_EXT2" 2>/dev/null | grep -E '^[0-9]' | head -1 || true)
[ -n "$CURR_VERSION" ] || CURR_VERSION=$(cat "$REPO/rootfs-overlay/etc/enginex/version.txt" 2>/dev/null || echo 5.4.0.3)
echo "Detected current version in image: $CURR_VERSION (mock next: $NEXTV)"

echo "==> Building language packs..."
QRC_SRC="${LEGACY_INPUTS[2]}/5.4.0/qrc"
python3 "$REPO/tools/ui-mod/build_packs.py" --release --qrc "$QRC_SRC" --out "$W/packs" > "$W/packs.log"
if [ "${DOC_SHOT_STOCK_QRC:-0}" = 1 ]; then
    rm -rf "$W/packs/en"
    cp -a "$QRC_SRC" "$W/packs/en"
fi
if [ "${DOC_SHOT_KEYBOARD:-0}" = 1 ]; then
    mkdir -p "$W/keyboard_layouts"
    cp -a "$REPO/tools/ui-mod/keyboard_layouts/en_US" "$W/keyboard_layouts/"
    cp -a "$REPO/docs/mods/src/keyboard-russian/keyboard_layouts/ru_RU" "$W/keyboard_layouts/"
    cp -a "$REPO/docs/mods/src/keyboard-hebrew/keyboard_layouts/he_IL" "$W/keyboard_layouts/"
fi

# Setup shared fixtures
(cd "$W/tls" &&
 openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=mock-ca -keyout ca.key -out ca.pem      -addext basicConstraints=critical,CA:true -addext keyUsage=critical,keyCertSign,cRLSign 2>/dev/null &&
 openssl req -newkey rsa:2048 -nodes -subj /CN=github.com -keyout leaf.key -out leaf.csr 2>/dev/null &&
 printf 'subjectAltName=DNS:github.com,DNS:api.github.com
extendedKeyUsage=serverAuth
' > leaf.ext &&
 openssl x509 -req -in leaf.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -out leaf.pem -extfile leaf.ext 2>/dev/null)

printf '127.0.0.1 localhost
127.0.0.1 api.github.com github.com
' > "$W/hosts"
if [ "${DOC_SHOT_BOARD:-JP07}" = JP24 ] || [ "${DOC_SHOT_BOARD:-JP07}" = RMZ2 ]; then
    printf '           CPU0
 41:        100     GICv2  32 Level     ttyS0
 42:        100     GICv2  32 Level     dwc3
 43:        100     GICv2  32 Level     fea10000.dma-controller
' > "$W/interrupts"
else
    printf '           CPU0
 41:        100     GICv2  32 Level     ttyS0
' > "$W/interrupts"
fi

DRM_CARD=${DOC_SHOT_DRM_CARD:-card0}
SCREEN_WIDTH=${DOC_SHOT_SCREEN_WIDTH:-1280}
SCREEN_HEIGHT=${DOC_SHOT_SCREEN_HEIGHT:-800}
cat > "$W/ScreenConfiguration.json" <<JSON
{
	"device": "/dev/dri/$DRM_CARD",
	"headless": "${SCREEN_WIDTH}x${SCREEN_HEIGHT}",
	"hwcursor": false
}
JSON

if [ -z "${DOC_SHOT_SUITE:-}" ] && [ -x /var/tmp/enginex-suite-5305 ]; then
    export DOC_SHOT_SUITE=/var/tmp/enginex-suite-5305
fi

if [ -n "${DOC_SHOT_CUSTOM_PROBE:-}" ]; then
    [ -s "$DOC_SHOT_CUSTOM_PROBE" ] || { echo "Error: DOC_SHOT_CUSTOM_PROBE is not a file" >&2; exit 1; }
    [ -n "${DOC_SHOT_CUSTOM_OUT:-}" ] || { echo "Error: DOC_SHOT_CUSTOM_OUT is required with DOC_SHOT_CUSTOM_PROBE" >&2; exit 1; }
    cp "$DOC_SHOT_CUSTOM_PROBE" "$W/probe.qml"
    pack=${DOC_SHOT_CUSTOM_PACK:-en}
    language=${DOC_SHOT_CUSTOM_LANG:-$pack}
    status=0
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-custom.png" || status=$?
    [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/engine-$pack.log" "$W/stream-sync.log" "$DOC_SHOT_RAW_DIR"/ || true; [ ! -d "$W/raw/$pack-pages" ] || cp -r "$W/raw/$pack-pages" "$DOC_SHOT_RAW_DIR"/; }
    [ "$status" = 0 ] || exit "$status"
    mkdir -p "$(dirname "$DOC_SHOT_CUSTOM_OUT")"
    cp "$W/raw/$language-custom.png" "$DOC_SHOT_CUSTOM_OUT"
    echo "Updated: $DOC_SHOT_CUSTOM_OUT"
    exit 0
fi

if [ "${DOC_SHOT_OVERLAP:-0}" = 1 ]; then
    echo "==> Checking Control Center list rows for overlap (${DOC_SHOT_BOARD:-JP07})..."
    cp "$REPO/tools/az01-packer/settings-overlap-probe.qml" "$W/probe.qml"
    [ "${DOC_SHOT_PAGE_SHOTS:-0}" != 1 ] || sed -i 's/property bool pageShots: false/property bool pageShots: true/' "$W/probe.qml"
    status=0
    for pack in ${DOC_SHOT_PACKS:-en zh-Hans zh-Hant es}; do
        DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-240} unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$pack-overlap.png" || status=1
        grep -a 'OVERLAP-PROBE' "$W/engine-$pack.log" | sed "s/^/$pack: /" || true
        # A pass needs the summary with no failure and every page covered: a drawer lost mid-page, or a page not looked at down to its
        # end, is counted in uncovered (and in bad), never left out of the summary.
        grep -aEq 'OVERLAP-PROBE DONE rows=[1-9][0-9]* bad=0 uncovered=0 ' "$W/engine-$pack.log" || status=1
        ! grep -aq 'OVERLAP-PROBE FAIL' "$W/engine-$pack.log" || status=1
        ! grep -aq 'OVERLAP-PROBE UNCOVERED' "$W/engine-$pack.log" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$pack-overlap.png" "$W/engine-$pack.log" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true; rm -rf "$DOC_SHOT_RAW_DIR/$pack-pages"; [ ! -d "$W/raw/$pack-pages" ] || cp -r "$W/raw/$pack-pages" "$DOC_SHOT_RAW_DIR/$pack-pages"; }
    done
    [ "$status" = 0 ] && echo "PASS: no list row overlaps" || echo "FAIL: list rows overlap (lines above)"
    exit "$status"
fi

# Tap waveform to preview on the real Engine's browser (sandbox-only probe, never shipped), with real touch events: stock (a pack
# holding only the probe), the setting off, then on. DOC_SHOT_TAP_PREVIEW_MODES="stock off on" picks the runs; every run needs
# its TAPPV DONE line with fails=0 and the mode's own PASS lines. A second-generation image needs DOC_SHOT_SUITE (the setting
# reaches the pack through stream-sync).
if [ "${DOC_SHOT_TAP_PREVIEW:-0}" = 1 ]; then
    echo "==> Tap waveform to preview on the real browser (${DOC_SHOT_BOARD:-JP07})..."
    status=0
    for mode in ${DOC_SHOT_TAP_PREVIEW_MODES:-stock off on}; do
        sed -e "s/@MODE@/$mode/" -e "s/@BOARD@/${DOC_SHOT_BOARD:-JP07}/" "$REPO/tools/az01-packer/tap-preview-probe.qml" > "$W/probe.qml"
        conf=; [ "$mode" != on ] || conf="tap_waveform_preview=1"
        stock=0; [ "$mode" != stock ] || stock=1
        DOC_SHOT_STOCK_UI=$stock DOC_SHOT_SETTINGS_CONF="$conf" DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-300} \
            unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "v$CURR_VERSION" "$W/raw/tap-$mode.png" || status=1
        grep -a 'TAPPV' "$W/engine-en.log" | sed "s/^/$mode: /" || true
        grep -aEq 'TAPPV DONE passes=[1-9][0-9]* fails=0\|' "$W/engine-en.log" || status=1
        ! grep -aq 'TAPPV FAIL' "$W/engine-en.log" || status=1
        ! grep -aq 'QML Error' "$W/engine-en.log" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/tap-$mode.png" "$DOC_SHOT_RAW_DIR/" 2>/dev/null || true; cp "$W/engine-en.log" "$DOC_SHOT_RAW_DIR/engine-tap-$mode.log" 2>/dev/null || true; }
    done
    [ "$status" = 0 ] && echo "PASS: tap waveform to preview" || echo "FAIL: tap waveform to preview (lines above)"
    exit "$status"
fi

# Deck language switched on the deck (DOC_SHOT_LANG_SWITCH=<from>:<to>, default zh-Hans:en): Engine starts with the <from> pack and
# lang=<from>; lang-switch-probe.qml opens the library, taps <to> on Settings > Device > Language with a real touch event (stream-sync
# saves lang=, as on a deck) and, with no Engine restart, walks Settings > Device, the library views and the source screen, listing every
# text on screen (TXT). A second Engine then starts fresh in <to> (pack and lang=<to>, as after a restart) and the probe walks the same
# views. lang_switch_compare.py is the gate: every view's texts must be the same in both runs; it lists each differing string.
# Pass also needs LANGSW-PROBE DONE switched=true lang=<to> fails=0 in the switch run, fails=0 in the fresh run and no QML error.
# STALE lines (texts the dictionaries place in another language) are diagnostics only. <from> equal to <to> runs only the fresh start.
# Shots: DOC_SHOT_RAW_DIR/<from>-<to>-pages/ (switch) and <to>-<to>-pages/ (fresh), logs engine-langswitch-<from>-<to>.log.
if [ -n "${DOC_SHOT_LANG_SWITCH:-}" ]; then
    pair=${DOC_SHOT_LANG_SWITCH}
    [ "$pair" != 1 ] || pair=zh-Hans:en
    from=${pair%%:*}; to=${pair#*:}
    for l in "$from" "$to"; do
        case "$l" in en|zh-Hans|zh-Hant|es) ;; *) echo "Error: DOC_SHOT_LANG_SWITCH languages are en, zh-Hans, zh-Hant or es" >&2; exit 1 ;; esac
    done
    status=0
    lang_run() { # <pack and lang at start> <probe from> : one Engine run of the probe
        sed -e "s/@FROM@/$2/" -e "s/@TO@/$to/" -e "s/@BOARD@/${DOC_SHOT_BOARD:-JP07}/" "$REPO/tools/az01-packer/lang-switch-probe.qml" > "$W/probe.qml"
        DOC_SHOT_PAGE_SHOTS=1 DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-300} \
            unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$1" "$1" "v$CURR_VERSION" "$W/raw/$2-langswitch-$to.png" || status=1
        grep -a 'LANGSW-PROBE' "$W/engine-$1.log" | grep -av 'LANGSW-PROBE TXT' | cut -c1-200 || true
        ! grep -aq 'LANGSW-PROBE FAIL' "$W/engine-$1.log" || status=1
        ! grep -aEq 'is not a type|Type [A-Za-z]+ unavailable|QML Error|ReferenceError|TypeError' "$W/engine-$1.log" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$2-langswitch-$to.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true
            rm -rf "$DOC_SHOT_RAW_DIR/$2-$to-pages"; cp -r "$W/raw/$1-pages" "$DOC_SHOT_RAW_DIR/$2-$to-pages" 2>/dev/null || true
            cp "$W/engine-$1.log" "$DOC_SHOT_RAW_DIR/engine-langswitch-$2-$to.log" 2>/dev/null || true; }
    }
    if [ "$from" != "$to" ]; then
        echo "==> Deck language $from -> $to without a restart (${DOC_SHOT_BOARD:-JP07})..."
        lang_run "$from" "$from"
        grep -aEq "LANGSW-PROBE DONE switched=true touched=true lang=$to stale=[0-9]+ fails=0 " "$W/engine-$from.log" || status=1
    fi
    echo "==> Fresh start in $to, as after a restart (${DOC_SHOT_BOARD:-JP07})..."
    lang_run "$to" "$to"
    grep -aEq "LANGSW-PROBE DONE switched=false touched=false lang=$to stale=[0-9]+ fails=0 " "$W/engine-$to.log" || status=1
    if [ "$from" != "$to" ]; then
        python3 -I "$REPO/tools/az01-packer/lang_switch_compare.py" "$W/engine-$from.log" "$W/engine-$to.log" "$to" | tee "$W/langswitch-compare.txt" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || cp "$W/langswitch-compare.txt" "$DOC_SHOT_RAW_DIR/langswitch-compare-$from-$to.txt" 2>/dev/null || true
    fi
    [ "$status" = 0 ] && echo "PASS: deck language $from -> $to" || echo "FAIL: deck language $from -> $to (lines above)"
    exit "$status"
fi

# Channel EQ/Stems mode badges (#463, DOC_SHOT_EQ_BADGES=off|on: the setting as Engine starts). The probe reads the status bar's
# badge grid on the player view, switches the setting with the Settings row's own call (stream-sync; give DOC_SHOT_SUITE on an image
# whose stream-sync predates eq_mode_badges), reads it again, switches it back and reads it a third time, with no Engine restart.
# Pass needs EQBADGE-PROBE DONE fails=0 and no QML error; the three states are saved in DOC_SHOT_RAW_DIR/en-pages/.
if [ -n "${DOC_SHOT_EQ_BADGES:-}" ]; then
    echo "==> Channel EQ/Stems mode badges, setting $DOC_SHOT_EQ_BADGES at start (${DOC_SHOT_BOARD:-JP07})..."
    case "$DOC_SHOT_EQ_BADGES" in
        on) conf="eq_mode_badges=1" ;;
        off) conf= ;;
        *) echo "Error: DOC_SHOT_EQ_BADGES is on or off" >&2; exit 1 ;;
    esac
    sed "s/@START@/$DOC_SHOT_EQ_BADGES/" "$REPO/tools/az01-packer/eq-badges-probe.qml" > "$W/probe.qml"
    status=0
    DOC_SHOT_PAGE_SHOTS=1 DOC_SHOT_SETTINGS_CONF="$conf" DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-120} \
        unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "v$CURR_VERSION" "$W/raw/en-eqbadges-$DOC_SHOT_EQ_BADGES.png" || status=1
    grep -a 'EQBADGE-PROBE' "$W/engine-en.log" | cut -c1-220 || true
    grep -aq 'EQBADGE-PROBE DONE fails=0' "$W/engine-en.log" || status=1
    ! grep -aq 'EQBADGE-PROBE FAIL' "$W/engine-en.log" || status=1
    ! grep -aEq 'is not a type|Type [A-Za-z]+ unavailable|QML Error|ReferenceError|TypeError' "$W/engine-en.log" || status=1
    [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/en-eqbadges-$DOC_SHOT_EQ_BADGES.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true
        cp -r "$W/raw/en-pages" "$DOC_SHOT_RAW_DIR/en-pages-$DOC_SHOT_EQ_BADGES" 2>/dev/null || true
        cp "$W/engine-en.log" "$DOC_SHOT_RAW_DIR/engine-en-eqbadges-$DOC_SHOT_EQ_BADGES.log" 2>/dev/null || true; }
    [ "$status" = 0 ] && echo "PASS: EQ/Stems mode badges $DOC_SHOT_EQ_BADGES" || echo "FAIL: EQ/Stems mode badges $DOC_SHOT_EQ_BADGES"
    exit "$status"
fi

# Stock screen saver at a UI Scale (#510, DOC_SHOT_SCREENSAVER=settings|main with DOC_SHOT_UI_SCALE): the probe starts the stock
# screen saver as Settings > Device > Screen Saver Time previews it and logs where its dim layer lands in the window. Passes when the
# dim layer covers the whole window, the frame is saved and no QML type fails.
if [ -n "${DOC_SHOT_SCREENSAVER:-}" ]; then
    echo "==> Stock screen saver on the $DOC_SHOT_SCREENSAVER view at UI Scale ${DOC_SHOT_UI_SCALE:-100} (${DOC_SHOT_BOARD:-JP07})..."
    case "$DOC_SHOT_SCREENSAVER" in
        settings|main) ;;
        *) echo "Error: DOC_SHOT_SCREENSAVER is settings or main" >&2; exit 1 ;;
    esac
    sed -e "s/@VIEW@/$DOC_SHOT_SCREENSAVER/" -e "s/@SCALE@/$((${DOC_SHOT_UI_SCALE:-0}))/" "$REPO/tools/az01-packer/screensaver-probe.qml" > "$W/probe.qml"
    run="screensaver-$DOC_SHOT_SCREENSAVER-s${DOC_SHOT_UI_SCALE:-100}"
    status=0
    DOC_SHOT_PAGE_SHOTS=1 DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-90} \
        unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "v$CURR_VERSION" "$W/raw/en-$run.png" || status=1
    grep -a 'SCRSAVER-PROBE' "$W/engine-en.log" | sed 's/^.*SCRSAVER-PROBE/SCRSAVER-PROBE/' | cut -c1-110 || true
    grep -aq 'SCRSAVER-PROBE PASS' "$W/engine-en.log" || status=1
    ! grep -aq 'SCRSAVER-PROBE FAIL' "$W/engine-en.log" || status=1
    grep -aq 'SCRSAVER-PROBE SHOT-SAVED' "$W/engine-en.log" || status=1
    ! grep -aEq 'is not a type|Type [A-Za-z]+ unavailable|QML Error' "$W/engine-en.log" || status=1
    # The frame itself: along each screen edge and in the middle, what was not dark before the screen saver must be dimmed (stock:
    # 60 % of its background colour on top, about 0.4 of the brightness). The edge bands are 16 px, inside the 20 px band UI Scale
    # 95 % left bright; a band with too few lit pixels is not measured, and a view dark along every edge is reported, not failed.
    python3 -I - "$W/raw/en-pages/before.png" "$W/raw/en-$run.png" <<'PY' || status=1
import sys
from PIL import Image
before, after = (Image.open(p).convert("L") for p in sys.argv[1:3])
w, h = before.size
pb, pa = before.load(), after.load()
def ratio(x0, y0, x1, y1):
    lit = [(pb[x, y], pa[x, y]) for y in range(y0, y1) for x in range(x0, x1) if pb[x, y] > 24]
    return None if len(lit) < 20 else sum(a for _, a in lit) / sum(b for b, _ in lit)
strips = {"top": (0, 0, w, 16), "bottom": (0, h - 16, w, h), "left": (0, 0, 16, h), "right": (w - 16, 0, w, h),
          "middle": (w // 4, h // 4, 3 * w // 4, 3 * h // 4)}
got = {k: ratio(*b) for k, b in strips.items()}
print("SCRSAVER-PIXELS " + " ".join(f"{k}={'n/a' if v is None else f'{v:.2f}'}" for k, v in got.items()))
if all(v is None for k, v in got.items() if k != "middle"):
    print("SCRSAVER-PIXELS WARN: the view is dark along every edge, only the probe's rect is checked there")
bad = [k for k, v in got.items() if v is not None and v > 0.6]
sys.exit(1 if bad or got["middle"] is None else 0)
PY
    [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/en-$run.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true
        cp "$W/raw/en-pages/before.png" "$DOC_SHOT_RAW_DIR/en-$run-before.png" 2>/dev/null || true
        cp "$W/engine-en.log" "$DOC_SHOT_RAW_DIR/engine-en-$run.log" 2>/dev/null || true; }
    [ "$status" = 0 ] && echo "PASS: the screen saver covers the screen ($run)" || echo "FAIL: the screen saver does not cover the screen ($run)"
    exit "$status"
fi

# Top-bar SoundSwitch quick access (DOC_SHOT_SSQA=on|off|tap): one screenshot of the player view with the option on or off,
# or (tap) a tap on the button and a check that the stock SoundSwitch view opens. Pass needs SSQA-PROBE SHOT-SAVED, no QML error
# and, for on and tap, a visible button (a board with a dedicated lighting control, or without SoundSwitch, shows none by design).
if [ -n "${DOC_SHOT_SSQA:-}" ]; then
    echo "==> Rendering the top bar with SoundSwitch quick access $DOC_SHOT_SSQA (${DOC_SHOT_BOARD:-JP07})..."
    case "$DOC_SHOT_SSQA" in
        on|tap) props='{"scSoundSwitchQuickAccess":true}' ;;
        off) props='{"scSoundSwitchQuickAccess":false}' ;;
        *) echo "Error: DOC_SHOT_SSQA is on, off or tap" >&2; exit 1 ;;
    esac
    tap=false; [ "$DOC_SHOT_SSQA" != tap ] || tap=true
    # The button is shown only while Engine Lighting is on (as the stock Control Center tile): a tap check turns it on first.
    [ "$DOC_SHOT_SSQA" != tap ] || export DOC_SHOT_LIGHTING=${DOC_SHOT_LIGHTING:-on}
    python3 -I - "$REPO/tools/az01-packer/soundswitch-quickaccess-probe.qml" "$W/probe.qml" "$props" "$tap" "${DOC_SHOT_LIGHTING:-}" <<'PY'
import json, sys
src, dst, props, tap, lighting = sys.argv[1:]
json.loads(props)
assert lighting in ("", "on", "off")
open(dst, "w", encoding="utf-8").write(open(src, encoding="utf-8").read().replace("@SETPROPS@", props).replace("@TAP@", tap).replace("@LIGHTING@", lighting))
PY
    status=0
    for pack in ${DOC_SHOT_PACKS:-en zh-Hans}; do
        DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-120} unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$pack-ssqa-$DOC_SHOT_SSQA.png" || status=1
        grep -a 'SSQA-PROBE' "$W/engine-$pack.log" | sed "s/^/$pack: /" | cut -c1-200 || true
        grep -aq 'SSQA-PROBE SHOT-SAVED' "$W/engine-$pack.log" || status=1
        ! grep -aEq 'is not a type|Type [A-Za-z]+ unavailable|QML Error|ReferenceError|TypeError' "$W/engine-$pack.log" || status=1
        case "$DOC_SHOT_SSQA" in
            on) if [ "${DOC_SHOT_LIGHTING:-}" = off ]; then
                    # Engine Lighting off: like the stock Control Center tile, no button (and the probe saw it, hidden)
                    ! grep -aq 'SSQA-PROBE tick=[0-9]* button=[a-z]* visible=true' "$W/engine-$pack.log" || status=1
                    grep -aq 'SSQA-PROBE tick=[0-9]* button=present visible=false.*lightingOn=false' "$W/engine-$pack.log" || status=1
                else
                    grep -aq 'SSQA-PROBE tick=[0-9]* button=present visible=true.*lightingOn=true' "$W/engine-$pack.log" || status=1
                fi ;;
            off) ! grep -aq 'SSQA-PROBE tick=[0-9]* button=[a-z]* visible=true' "$W/engine-$pack.log" || status=1 ;;
            tap) grep -aq 'SSQA-PROBE TAP before=false' "$W/engine-$pack.log" && grep -aq 'SSQA-PROBE TAP after=true' "$W/engine-$pack.log" || status=1 ;;
        esac
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$pack-ssqa-$DOC_SHOT_SSQA.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true; cp "$W/engine-$pack.log" "$DOC_SHOT_RAW_DIR/engine-$pack-ssqa-$DOC_SHOT_SSQA.log" 2>/dev/null || true; }
    done
    [ "$status" = 0 ] && echo "PASS: SoundSwitch quick access $DOC_SHOT_SSQA" || echo "FAIL: SoundSwitch quick access $DOC_SHOT_SSQA"
    exit "$status"
fi

# Deck headers at a UI Scale with a long title and artist loaded on every deck (DOC_SHOT_DECK_HEADER=1, DOC_SHOT_DECKS=2|4,
# DOC_SHOT_UI_SCALE=75..110, DOC_SHOT_SCREEN_WIDTH/HEIGHT of the model). Passes when the screen is saved and no QML type fails;
# the title widths are in the DECKHDR log lines, the picture is for a person (and a test reads the lines).
if [ "${DOC_SHOT_DECK_HEADER:-0}" = 1 ]; then
    echo "==> Deck headers ${DOC_SHOT_BOARD:-JP07} at UI Scale ${DOC_SHOT_UI_SCALE:-100} with ${DOC_SHOT_DECKS:-2} decks loaded..."
    export DOC_SHOT_TRACK_DIR=${DOC_SHOT_TRACK_DIR:-$W/tracks}
    [ -d "$DOC_SHOT_TRACK_DIR" ] || python3 -I "$REPO/tools/az01-packer/deck-header-fixture.py" "$DOC_SHOT_TRACK_DIR"
    # Engine only loads and plays tracks with an audio card: the sandbox-only ALSA null card (staged by --render-one)
    mkdir -p "$W/gen2"
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/gen2/alsa-null-fixture.so" "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl
    DECKHDR_PROPS=${DOC_SHOT_SET_PROPS:-}; [ -n "$DECKHDR_PROPS" ] || DECKHDR_PROPS='{}'
    # DOC_SHOT_UI_SCALES="110 105 100" and DOC_SHOT_VIEWS="2d 4d": one render per scale and view from the same packs and rootfs
    # (default: DOC_SHOT_UI_SCALE and DOC_SHOT_VIEW). Each run's shot and log keep the scale and view in their names.
    status=0
    for DECKHDR_VIEW in ${DOC_SHOT_VIEWS:-${DOC_SHOT_VIEW:-2d}}; do
    export DECKHDR_VIEW
        python3 -I - "$REPO/tools/az01-packer/deck-header-probe.qml" "$W/probe.qml" "$DOC_SHOT_TRACK_DIR" "${DOC_SHOT_DECKS:-2}" "$DECKHDR_PROPS" <<'PY'
import json, sys
from pathlib import Path
src, dst, tracks, decks, props = sys.argv[1:]
json.loads(props)
files = ["file:///data/music/" + p.name for p in sorted(Path(tracks).glob("hdr-*.wav"))]
assert len(files) >= int(decks)
titles = __import__("os").environ.get("DOC_SHOT_HDR_TITLES") or "null"
pairs = json.loads(titles)
assert pairs is None or (len(pairs) >= int(decks) and all(len(p) == 2 and all(isinstance(x, str) for x in p) for p in pairs)), "DOC_SHOT_HDR_TITLES: [[title, artist], ...] per deck"
flow = __import__("os").environ.get("DOC_SHOT_HDR_FLOW", "s2l")
assert flow in ("s2l", "l2s"), "DOC_SHOT_HDR_FLOW: s2l or l2s"
open(dst, "w", encoding="utf-8").write(open(src, encoding="utf-8").read().replace("@TRACKS@", json.dumps(files)).replace("@DECKS@", decks).replace("@SETPROPS@", props).replace("@TITLES@", json.dumps(pairs)).replace("@FLOW@", flow).replace("@VIEW@", __import__("os").environ["DECKHDR_VIEW"]).replace("@DUMP@", "true" if __import__("os").environ.get("DOC_SHOT_DUMP") else "false"))
PY
    for DECKHDR_SCALE in ${DOC_SHOT_UI_SCALES:-${DOC_SHOT_UI_SCALE:-default}}; do
    run="$DECKHDR_VIEW-s$DECKHDR_SCALE"
    [ "$DECKHDR_SCALE" = default ] && unset DOC_SHOT_UI_SCALE || export DOC_SHOT_UI_SCALE=$DECKHDR_SCALE
    for pack in ${DOC_SHOT_PACKS:-en}; do
        echo "==> Deck headers $run ($pack)"
        DOC_SHOT_ENGINE_TIMEOUT=${DOC_SHOT_ENGINE_TIMEOUT:-360} unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$pack-deckhdr.png" || status=1
        grep -a 'DECKHDR' "$W/engine-$pack.log" | grep -v 'tick=\|names deck' | sed "s/^/$pack $run: /" | cut -c1-400 || true
        grep -aq 'DECKHDR SHOT-SAVED' "$W/engine-$pack.log" || status=1
        # A header whose deck never loaded has no second row: nothing was checked, so the render fails (the JC11 sandbox sometimes loads no track).
        ! grep -aq 'DECKHDR loaded=false' "$W/engine-$pack.log" || { echo "FAIL: $run: the decks did not load, the headers were not checked"; status=1; }
        ! grep -aEq 'DECKHDR [a-z0-9-]+ FIT d[0-9]+ FAIL' "$W/engine-$pack.log" || status=1
        # Every header item inside its header, unclipped, not overlapping (HDR lines; DOC_SHOT_HDR_ITEMS=0 reports without failing).
        [ "${DOC_SHOT_HDR_ITEMS:-1}" = 0 ] || ! grep -aEq 'DECKHDR [a-z0-9-]+ HDR d[0-9]+ [A-Za-z]+ FAIL' "$W/engine-$pack.log" || status=1
        ! grep -aEq 'is not a type|Type [A-Za-z]+ unavailable|ReferenceError|TypeError' "$W/engine-$pack.log" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$pack-deckhdr.png" "$DOC_SHOT_RAW_DIR/$pack-deckhdr-$run.png" 2>/dev/null || true; cp "$W/engine-$pack.log" "$DOC_SHOT_RAW_DIR/engine-$pack-deckhdr-$run.log" 2>/dev/null || true; }
    done
    done
    done
    [ "$status" = 0 ] && echo "PASS: deck headers rendered" || echo "FAIL: deck headers"
    exit "$status"
fi

if [ "${DOC_SHOT_KEYBOARD:-0}" = 1 ]; then
    echo "==> Rendering keyboard layouts..."
    status=0
    for state in en_US ru_RU he_IL; do
        sed "s/@KEYBOARD_STATE@/$state/g" "$REPO/tools/az01-packer/keyboard-shot-probe.qml" > "$W/probe.qml"
        DOC_SHOT_KEYBOARD_STATE=$state DOC_SHOT_SETTINGS_CONF="keyboard_layout=$state" \
            unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "v$CURR_VERSION" "$W/raw/keyboard-$state.png" || status=1
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/keyboard-$state.png" "$DOC_SHOT_RAW_DIR/" 2>/dev/null || true; cp "$W/engine-en.log" "$DOC_SHOT_RAW_DIR/engine-$state.log" 2>/dev/null || true; }
        grep -aq 'KEYBOARD-PROBE PASS' "$W/engine-en.log" || status=1
        ! grep -aq 'QML Error' "$W/engine-en.log" || status=1
    done
    [ "$status" = 0 ] && echo "PASS: keyboard layouts rendered" || echo "FAIL: keyboard layouts" >&2
    exit "$status"
fi

# Web Console (14, 15, 24b, 35, 36, 37, 42) in the three languages, phone and laptop: clip-console.sh takes them from the real page and the real
# service, with our own songs. DOC_SHOT_SUITE is the enginex-suite built from this checkout, so the page is the one this release ships.
if [ "${DOC_SHOT_ALL:-0}" = 1 ] || [ "${DOC_SHOT_CONSOLE:-0}" = 1 ]; then
    : "${DOC_SHOT_SUITE:?set DOC_SHOT_SUITE to the enginex-suite binary built from this checkout}"
    : "${DOC_SHOT_SONGS:?set DOC_SHOT_SONGS to the songs folder that clip_music.py --pack made}"
    export DOC_SHOT_SUITE
    echo "==> Rendering Web Console screenshots..."
    bash "$(dirname "$0")/clip-console.sh" "$DOC_SHOT_SUITE" "$DOC_SHOT_SONGS" "$W/console-pictures" --pictures all
    [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp -r "$W/console-pictures"/{en,zh-CN,zh-TW} "$DOC_SHOT_RAW_DIR"/; }
    python3 "$(dirname "$0")/../site/console_pictures.py" "$W/console-pictures" "$OUT_REPO"
    [ "${DOC_SHOT_ALL:-0}" = 1 ] || exit 0
fi

# Settings -> Device and Settings -> Services in the three languages (06b, 13).
if [ "${DOC_SHOT_ALL:-0}" = 1 ] || [ "${DOC_SHOT_SETTINGS_PAGES:-0}" = 1 ]; then
    echo "==> Rendering Settings pages screenshots (06b, 13)..."
    for spec in ${DOC_SHOT_PACKS_SPECS:-en:en zh-Hans:zh-CN zh-Hant:zh-TW}; do
        pack=${spec%%:*}; language=${spec#*:}
        for page in ${DOC_SHOT_PAGES:-device services}; do
            cctab=ControlCenterTabNameSettings
            if [ "$page" = device ]; then
                tabs='["Device", "设备", "裝置"]'; rows='["High-speed SD card", "高速 SD 卡模式"]'
            elif [ "$page" = library ]; then
                # Profile -> Library with the Stems Processing row under Show Stems List (DOC_SHOT_PAGES=library)
                cctab=ControlCenterTabNameUserProfile
                tabs='["Library", "曲库", "曲庫"]'; rows='["Stems Processing", "Stems 分轨方式", "Stems 分軌方式"]'
            elif [ "$page" = analysis ]; then
                # Profile -> Library, the Analysis Engine row and its grey note (DOC_SHOT_SET_PROPS='{"scAnalyzer":"beatgridx"}')
                cctab=ControlCenterTabNameUserProfile
                tabs='["Library", "曲库", "曲庫"]'; rows='["Analysis Engine", "分析引擎", "Motor de análisis"]'
            elif [ "$page" = colorfx ]; then
                # Profile -> Playback with the Color FX rows (DOC_SHOT_COLOR_FX=1, DOC_SHOT_SET_PROPS='{"scColorFxAvailable":true,"scPioneerFx":"low_cut_echo"}'):
                # centre the Global Color FX Style row, which lists the new styles after the classic ones.
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["Global Color FX Style", "全局 Color FX 风格", "全域 Color FX 風格", "Estilo Color FX global"]'
            elif [ "$page" = playback ]; then
                # Profile -> Playback around the Track Gain on Load row (16)
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["Track Gain on Load", "载入曲目增益", "載入曲目增益"]'
            elif [ "$page" = tracksound ]; then
                # Profile -> Playback, the Track Sound row (43)
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["Track Sound", "曲目声音", "曲目聲音", "Sonido del track"]'
            elif [ "$page" = dvs ]; then
                # Profile -> Playback, the DVS rows (an SC LIVE 4 image, DOC_SHOT_BOARD=JP21, DOC_SHOT_SET_PROPS='{"scDvsDeck1":"auto","scDvsDeck2":"auto","scDvsMissing":"oneonly"}')
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["DVS Deck 2", "DVS 碟轨 2", "DVS 碟軌 2"]'
            elif [ "$page" = stemsfx ]; then
                # Profile -> Playback, the Stems FX Pads row and its note (DOC_SHOT_BOARD=JC11, DOC_SHOT_SET_PROPS='{"scStemsFx":true}')
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["Stems FX Pads", "分轨效果打击垫", "分軌效果打擊墊"]'
            elif [ "$page" = mixer ]; then
                # Settings -> Mixer with the own Output EQ (DOC_SHOT_BOARD=JC11, DOC_SHOT_SET_PROPS='{"scOutputEq":true}')
                tabs='["Mixer", "混音台", "混音器"]'; rows='["Output EQ High", "输出 EQ 高频", "輸出 EQ 高頻"]'
            elif [ "$page" = mic ]; then
                # Settings -> Mic with the own Mic FX (an SC LIVE image, DOC_SHOT_BOARD=JP21, DOC_SHOT_SET_PROPS='{"scMicFx":"echo"}')
                tabs='["Mic", "Mic / Aux", "麦克风", "麦克风 / Aux", "麥克風", "麥克風 / Aux"]'; rows='["Mic Echo Beats", "麦克风回声拍数", "麥克風回聲拍數"]'
            elif [ "$page" = layout ]; then
                # Layout -> ENGINEX VIEW PRESET (11); that page has no sub-tabs
                cctab=ControlCenterTabNameLayout
                tabs='[]'; rows='["UI Scale", "界面缩放", "介面縮放"]'
            elif [ "$page" = layer ]; then
                # Profile -> Playback on a player: the Layer A / B Output stepper rows
                cctab=ControlCenterTabNameUserProfile
                tabs='["Playback", "播放", "Reproducción"]'; rows='["Layer A Output", "Layer A 输出模式", "Layer A 輸出模式", "Salida Layer A"]'
            elif [ "$page" = servicestop ]; then
                # Settings -> Services scrolled to its first rows: the Performance Mode paused line sits above them (use DOC_SHOT_SET_PROPS='{"scPerformanceMode":"club"}')
                tabs='["Services", "服务", "服務"]'; rows='["Streaming Quality", "流媒体音质", "串流音質", "Calidad de streaming"]'
            else
                tabs='["Services", "服务", "服務"]'; rows='["Remote Load (LAN API)", "远程加载（局域网 API）", "遠端載入（區域網路 API）"]'
            fi
            props=${DOC_SHOT_SET_PROPS:-}; [ -n "$props" ] || props='{}'
            python3 -I - "$REPO/tools/az01-packer/settings-pages-shot.qml" "$W/probe.qml" "$cctab" "$tabs" "$rows" "$props" <<'PY'
import json, sys
src, dst, cctab, tabs, rows, props = sys.argv[1:]
json.loads(props)    # a JSON object, nothing else reaches the QML
open(dst, "w", encoding="utf-8").write(open(src, encoding="utf-8").read().replace("@CCTAB@", cctab).replace("@TABS@", tabs).replace("@ROWS@", rows).replace("@SETPROPS@", props))
PY
            unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-$page.png"
            [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$language-$page.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true
                cp "$W/engine-$pack.log" "$DOC_SHOT_RAW_DIR/engine-$pack-$page.log" 2>/dev/null || true; }
        done
    done
    python3 - "$W/raw" "$OUT_REPO" <<'PY'
from pathlib import Path
from PIL import Image
import sys
raw, repo = map(Path, sys.argv[1:])
languages = [n for n in ('en', 'zh-CN', 'zh-TW') if any(raw.glob(n + '-*.png'))]
for language in languages:
    for page, name in (('device', '06b-preferences-device.png'), ('services', '13-preferences-services.png'),
                       ('library', '26-profile-library.png'), ('analysis', '30-profile-library-analysis-engine.png'),
                       ('colorfx', '33-profile-playback-color-fx.png'), ('playback', '16-profile-playback.png'),
                       ('layout', '11-layout-manager.png'), ('mixer', '38-settings-mixer-output-eq.png'),
                       ('mic', '39-settings-mic-fx.png'), ('stemsfx', '40-profile-playback-stems-fx.png'),
                       ('tracksound', '43-profile-playback-track-sound.png')):
        if not (raw/f'{language}-{page}.png').exists():
            continue    # DOC_SHOT_PAGES asked for fewer pages
        out = repo/'docs/assets/screenshots'/language/name
        out.parent.mkdir(parents=True, exist_ok=True)
        Image.open(raw/f'{language}-{page}.png').convert('RGB').save(out)
        print(f"Updated: {out}")
PY
    [ "${DOC_SHOT_ALL:-0}" = 1 ] || exit 0
fi

if [ "${DOC_SHOT_ALL:-0}" = 1 ] || [ "${DOC_SHOT_SETTINGS_COPY:-0}" = 1 ]; then
    echo "==> Rendering Settings Copy screenshots (21b)..."
    cp "$REPO/tools/az01-packer/settings-copy-shot.qml" "$W/probe.qml"
    for spec in en:en zh-Hans:zh-CN zh-Hant:zh-TW; do
        pack=${spec%%:*}; language=${spec#*:}
        unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-copy.png"
    done
    python3 - "$W/raw" "$OUT_REPO" <<'PY'
from pathlib import Path
from PIL import Image
import sys
raw, repo = map(Path, sys.argv[1:])
for language in ('en', 'zh-CN', 'zh-TW'):
    out = repo/'docs/assets/screenshots'/language/'21b-settings-copy.png'
    out.parent.mkdir(parents=True, exist_ok=True)
    Image.open(raw/(language+'-copy.png')).convert('RGB').resize((900,562), Image.Resampling.LANCZOS).save(out)
    print(f"Updated: {out}")
PY
    [ "${DOC_SHOT_ALL:-0}" = 1 ] || exit 0
fi

if [ "${DOC_SHOT_PROFILES:-0}" = 1 ]; then
    echo "==> Rendering Profile pages screenshots (16, 17)..."
    for page in playback display; do
        index=0
        [ "$page" = display ] && index=2
        cat > "$W/probe.qml" <<QML
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int opened: 0
    property int selected: 0
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            probe.walk(win, function(o) {
                if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            })
            if (!probe.opened) {
                try { PlanckGUI.views.controlCenter.openTab("Profile") } catch (e) {}
            }
            if (!probe.selected && probe.tick >= 2) {
                probe.walk(win, function(o) {
                    if (o.objectName === "ControlCenter_SubTabBar" && o.visible) {
                        o.currentIndex = $index
                        probe.opened = probe.tick
                        probe.selected = probe.tick
                    }
                })
            }
            if (probe.selected && probe.tick >= probe.selected + 3) {
                probe.walk(win, function(o) {
                    if (typeof o.contentY === "number" && typeof o.originY === "number" && o.visible && o.height > 300) {
                        o.contentY = o.originY
                    }
                })
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
            }
        }
    }
}
QML
        for spec in en:en zh-Hans:zh-CN zh-Hant:zh-TW; do
            pack=${spec%%:*}; language=${spec#*:}
            unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-profile-$page.png"
        done
    done
    python3 - "$W/raw" "$OUT_REPO" <<'PY'
from pathlib import Path
from PIL import Image
import sys
raw, repo = map(Path, sys.argv[1:])
for language in ('en', 'zh-CN', 'zh-TW'):
    for page, name in (('playback', '16-profile-playback.png'), ('display', '17-profile-display.png')):
        out = repo/'docs/assets/screenshots'/language/name
        out.parent.mkdir(parents=True, exist_ok=True)
        Image.open(raw/f'{language}-profile-{page}.png').convert('RGB').save(out)
        print(f"Updated: {out}")
PY
    exit 0
fi

if [ "${DOC_SHOT_PERF_CONFIRM:-0}" = 1 ]; then
    echo "==> Probing the Performance Mode confirm (${DOC_SHOT_PERF_MODE:-club})..."
    if [ "${DOC_SHOT_PERF_MODE:-club}" = stems ]; then cp "$REPO/tools/az01-packer/perf-paused-probe.qml" "$W/probe.qml"
    else sed "s/@MODE@/${DOC_SHOT_PERF_MODE:-club}/g; s/@AFTER@/${DOC_SHOT_PERF_AFTER:-0}/g" "$REPO/tools/az01-packer/perf-confirm-probe.qml" > "$W/probe.qml"; fi
    for spec in ${DOC_SHOT_PERF_LANGS:-en:en zh-Hans:zh-CN}; do
        pack=${spec%%:*}; language=${spec#*:}
        unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-perf-${DOC_SHOT_PERF_MODE:-club}${DOC_SHOT_PERF_AFTER:+-after}.png"
        [ -z "${DOC_SHOT_RAW_DIR:-}" ] || { mkdir -p "$DOC_SHOT_RAW_DIR"; cp "$W/raw/$language-perf-${DOC_SHOT_PERF_MODE:-club}${DOC_SHOT_PERF_AFTER:+-after}.png" "$DOC_SHOT_RAW_DIR"/ 2>/dev/null || true
            grep -a "PERFUI\|QML\|qrc:\|TypeError\|ReferenceError" "$W/engine-$pack.log" > "$DOC_SHOT_RAW_DIR/engine-$pack-perf-${DOC_SHOT_PERF_MODE:-club}${DOC_SHOT_PERF_AFTER:+-after}.log" 2>/dev/null || true; }
    done
    exit 0
fi

if [ "${DOC_SHOT_USB_PROFILE:-0}" = 1 ]; then
    echo "==> Rendering USB profile import prompt (21a)..."
    cat > "$W/probe.qml" <<'QML'
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property bool posted: false
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            if (!probe.posted && probe.tick >= 4) {
                const p = Planck.getProperty("/Client/Preferences/Profile/ShowLoadDialog")
                if (p && p.translator) {
                    p.translator.state = true
                    probe.posted = true
                }
            }
            if (probe.posted && probe.tick >= 8)
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
        }
    }
}
QML
    for spec in en:en zh-Hans:zh-CN zh-Hant:zh-TW; do
        pack=${spec%%:*}; language=${spec#*:}
        DOC_SHOT_SCREEN_WIDTH=800 DOC_SHOT_SCREEN_HEIGHT=800 unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" "$pack" "$pack" "v$CURR_VERSION" "$W/raw/$language-usb-profile.png"
    done
    python3 - "$W/raw" "$OUT_REPO" <<'PY'
from pathlib import Path
from PIL import Image
import sys
raw, repo = map(Path, sys.argv[1:])
for language in ('en', 'zh-CN', 'zh-TW'):
    out = repo/'docs/assets/screenshots'/language/'21a-usb-profile-import.png'
    out.parent.mkdir(parents=True, exist_ok=True)
    Image.open(raw/f'{language}-usb-profile.png').convert('RGB').save(out)
    print(f"Updated: {out}")
PY
    exit 0
fi

if [ "${DOC_SHOT_ALL:-0}" = 1 ] || [ "${DOC_SHOT_CONSOLE:-0}" = 0 -a "${DOC_SHOT_SETTINGS_PAGES:-0}" = 0 -a "${DOC_SHOT_SETTINGS_COPY:-0}" = 0 ]; then
    echo "==> Rendering About & Update screenshots (06, 06c, shot-about-*)..."
    cat > "$W/probe.qml" <<'QML'
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false

    Timer {
        id: runTimer
        interval: 1000
        repeat: true
        running: true
        property int tick: 0
        property int switchedAtTick: 0
        property bool shotTaken: false

        onTriggered: {
            tick++
            try {
                if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
                if (PlanckGUI.views.onBoardingController) {
                    PlanckGUI.views.onBoardingController.close()
                    if (typeof PlanckGUI.views.onBoardingController.onIgnoreOnBoarding === "function") {
                        PlanckGUI.views.onBoardingController.onIgnoreOnBoarding()
                    }
                }
                if (PlanckGUI.views.prompts && typeof PlanckGUI.views.prompts.drop === "function") {
                    PlanckGUI.views.prompts.drop("StemsDownload")
                }
                if (PlanckGUI.views.sourceScreenView && typeof PlanckGUI.views.sourceScreenView.close === "function") {
                    PlanckGUI.views.sourceScreenView.close()
                }
                let pClose = Planck.getProperty("/GUI/CloseDialogs")
                if (pClose && pClose.translator) pClose.translator.state = true
                let pWifi = Planck.getProperty("/GUI/ShowWifiView")
                if (pWifi && pWifi.translator) pWifi.translator.state = false

                let win = probe.Window.window ? probe.Window.window.contentItem : null
                if (!win) return

                function dismissPopups(o) {
                    if (!o) return
                    if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                    if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
                    if (o.view && typeof o.view.onDismissed === "function") {
                        if (o.notifier && o.notifier.close) o.notifier.close()
                        o.view.onDismissed()
                    }
                    if (o.children) {
                        for (let i = 0; i < o.children.length; i++) dismissPopups(o.children[i])
                    }
                }
                dismissPopups(win)

                try {
                    PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings)
                } catch (e) {}

                function switchVisibleSubTab(o) {
                    if (!o || switchedAtTick > 0) return
                    if (o.objectName === "ControlCenter_SubTabBar" && o.visible) {
                        let tv = o.parent
                        if (tv && tv.tabs && tv.tabs.count > 0) {
                            let targetIdx = tv.tabs.count - 1
                            for (let i = 0; i < tv.tabs.count; i++) {
                                let t = tv.tabs.get(i)
                                let d = t ? t.display : ""
                                if (d.indexOf("About") >= 0 || d.indexOf("关于") >= 0 || d.indexOf("關於") >= 0 || d.indexOf("Acerca") >= 0) {
                                    targetIdx = i
                                    break
                                }
                            }
                            o.currentIndex = targetIdx
                            switchedAtTick = tick
                            return
                        }
                    }
                    if (o.children) {
                        for (let i = 0; i < o.children.length; i++) switchVisibleSubTab(o.children[i])
                    }
                }
                if (switchedAtTick === 0) switchVisibleSubTab(win)

                function triggerUpdate(o) {
                    if (!o) return
                    if (typeof o.scCheckUpdate === "function") o.scCheckUpdate()
                    if (o.children) {
                        for (let i = 0; i < o.children.length; i++) triggerUpdate(o.children[i])
                    }
                }
                if (switchedAtTick > 0 && tick === switchedAtTick + 1) triggerUpdate(win)

                // Wait 4 seconds after tab switch for update check & UI settling
                if (switchedAtTick > 0 && (tick - switchedAtTick >= 4) && !shotTaken) {
                    shotTaken = true
                    runTimer.running = false
                    win.grabToImage(function(result) {
                        result.saveToFile("/tmp/shot.png")
                        Qt.quit()
                    })
                }
            } catch (err) {}
        }
    }
}
QML

    echo "==> Rendering English (up-to-date & OTA)..."
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "v$CURR_VERSION" "$W/raw/en-about-version.png"
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" en en "$NEXTV" "$W/raw/en-about-ota.png"

    echo "==> Rendering Simplified Chinese (up-to-date & OTA)..."
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" zh-Hans zh-Hans "v$CURR_VERSION" "$W/raw/zh-CN-about-version.png"
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" zh-Hans zh-Hans "$NEXTV" "$W/raw/zh-CN-about-ota.png"

    echo "==> Rendering Traditional Chinese (up-to-date & OTA)..."
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" zh-Hant zh-Hant "v$CURR_VERSION" "$W/raw/zh-TW-about-version.png"
    unshare -m -n -p -f --kill-child bash "$0" --render-one "$W" "$IMG_EXT2" zh-Hant zh-Hant "$NEXTV" "$W/raw/zh-TW-about-ota.png"

    echo "==> Resizing and saving screenshots to repository..."
    python3 - <<PY "$W/raw" "$OUT_REPO"
import os, sys
from PIL import Image

raw_dir = sys.argv[1]
repo_root = sys.argv[2]

def save_image(src, dst, size=None, mode='RGB'):
    im = Image.open(src)
    if mode == 'RGB' and im.mode == 'RGBA':
        bg = Image.new('RGB', im.size, (0, 0, 0))
        bg.paste(im, mask=im.split()[3])
        im = bg
    elif mode == 'RGBA' and im.mode != 'RGBA':
        im = im.convert('RGBA')
    elif mode == 'RGB' and im.mode != 'RGB':
        im = im.convert('RGB')
    if size is not None and im.size != size:
        im = im.resize(size, Image.Resampling.LANCZOS)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    im.save(dst, format='PNG', optimize=True)
    print(f"Updated: {dst} ({im.size[0]}x{im.size[1]} {im.mode})")

# 1. shot-about-version.png (1280x800 RGBA)
save_image(os.path.join(raw_dir, 'en-about-version.png'),
           os.path.join(repo_root, 'docs/site/assets/shots/shot-about-version.png'),
           size=(1280, 800), mode='RGBA')

# 2. shot-about-ota.png (1280x800 RGBA)
save_image(os.path.join(raw_dir, 'en-about-ota.png'),
           os.path.join(repo_root, 'docs/site/assets/shots/shot-about-ota.png'),
           size=(1280, 800), mode='RGBA')

# 3. 06c-about-version.png (en, zh-CN, zh-TW, 1280x800 RGB)
for lang, fname in (('en', 'en-about-version.png'),
                    ('zh-CN', 'zh-CN-about-version.png'),
                    ('zh-TW', 'zh-TW-about-version.png')):
    save_image(os.path.join(raw_dir, fname),
               os.path.join(repo_root, f'docs/assets/screenshots/{lang}/06c-about-version.png'),
               size=(1280, 800), mode='RGB')

# 4. 06-preferences-enginex-github-update.png (en, zh-CN, zh-TW, 1280x800 RGB)
for lang, fname in (('en', 'en-about-ota.png'),
                    ('zh-CN', 'zh-CN-about-ota.png'),
                    ('zh-TW', 'zh-TW-about-ota.png')):
    save_image(os.path.join(raw_dir, fname),
               os.path.join(repo_root, f'docs/assets/screenshots/{lang}/06-preferences-enginex-github-update.png'),
               size=(1280, 800), mode='RGB')
PY
    echo "==> All About & Update screenshots successfully rendered and saved!"
fi
