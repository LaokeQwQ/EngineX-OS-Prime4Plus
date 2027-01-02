#!/bin/sh
# Usage: sh tools/az01-packer/build-installer.sh <VERSION> <OUT_DIR>
# Writes the 4 EngineX-Installer-<VERSION>[-rNN]-<platform> archives into OUT_DIR (the revision of a same-version
# re-release is taken from OUT_DIR/RELEASE-TAG.txt, as in the names of the images) with the
# flat layout shipped since 5.3.0.3: launcher + enginex-installer[.exe] + az01_packer.py
# + explicit legacy helpers and dependency notices. Zips are written with Python (no `zip` on
# the build host) so the executable bits survive for macOS users.
set -eu
V=$1
OUT=$(cd "$2" && pwd)
N=$V
TAG=
if [ -f "$OUT/RELEASE-TAG.txt" ]; then
	TAG=$(cat "$OUT/RELEASE-TAG.txt")
	N=$TAG
	case $N in
	"v$V") N=$V ;;
	"v$V-r"[1-9]|"v$V-r"[1-9][0-9]) N=$V-r$(printf %02d "${N#"v$V-r"}") ;;
	*) echo "$OUT holds $N, not version $V" >&2; exit 2 ;;
	esac
fi
ldflags="-X main.installerVersion=$V"
if [ "${PRIME4PLUS_INSTALLER:-0}" = 1 ]; then
	[ -n "$TAG" ] || { echo "PRIME 4+ installer requires RELEASE-TAG.txt" >&2; exit 2; }
	ldflags="$ldflags -X main.primeInstallerTag=$TAG"
fi
cd "$(dirname "$0")/../.."
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
for t in linux-amd64 macos-amd64 macos-arm64 windows-amd64; do
	os=${t%-*}
	arch=${t#*-}
	goos=$os
	[ "$os" = macos ] && goos=darwin
	exe=enginex-installer
	stemsd=enginex-stemsd
	if [ "$os" = windows ]; then
		exe=enginex-installer.exe
		stemsd=enginex-stemsd.exe
	fi
	d=$W/$t
	mkdir -p "$d/stems" "$d/third_party"
	CGO_ENABLED=0 GOOS=$goos GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o "$d/$exe" ./cmd/enginex-installer
	CGO_ENABLED=0 GOOS=$goos GOARCH=$arch go build -trimpath -o "$d/stems/$stemsd" ./cmd/enginex-stemsd
	# legacy_names.py: both Python helpers import it at start and stop without it.
	cp tools/az01-packer/az01_packer.py tools/az01-packer/legacy_names.py tools/az01-packer/host-install-userdata.py tools/az01-packer/host-install-fastboot.sh "$d/"
	cp -R third_party/installer "$d/third_party/"
	cp tools/stems/worker.py tools/stems/engine_aac.py tools/stems/drive_stems.py tools/stems/official.py tools/stems/run-home-worker.sh tools/stems/run-home-worker.command tools/stems/run-home-worker.ps1 tools/stems/run-home-worker.bat tools/stems/README.md "$d/stems/"
	chmod 644 "$d/az01_packer.py" "$d/legacy_names.py" "$d/stems/worker.py" "$d/stems/engine_aac.py" "$d/stems/drive_stems.py" "$d/stems/official.py" "$d/stems/run-home-worker.ps1" "$d/stems/run-home-worker.bat" "$d/stems/README.md"
	chmod 755 "$d/stems/run-home-worker.command"
	if [ "$os" != windows ]; then # asks for everything that Stems for a drive need (jacekruf, #597); it is a bash script
		cp tools/stems/start-stems.sh "$d/stems/"
		chmod 755 "$d/stems/start-stems.sh"
	fi
	chmod 755 "$d/$exe" "$d/host-install-userdata.py" "$d/host-install-fastboot.sh" "$d/stems/$stemsd" "$d/stems/run-home-worker.sh"
	# Every launcher passes its arguments on (--uninstall, --image, --key...: BH-G2-8).
	case $os in
	linux)
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexec ./enginex-installer "$@"\n' >"$d/install-enginex.sh"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexec ./enginex-installer --detect\n' >"$d/Detect-EngineX.sh"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexec ./enginex-installer --restore-stock "$@"\n' >"$d/Restore-Official-Firmware.sh"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexec ./enginex-installer --gui "$@"\n' >"$d/enginex-installer-gui.sh"
		chmod 755 "$d/Detect-EngineX.sh" "$d/install-enginex.sh" "$d/Restore-Official-Firmware.sh" "$d/enginex-installer-gui.sh"
		tar --owner=0 --group=0 -C "$d" -czf "$OUT/EngineX-Installer-$N-$t.tar.gz" .
		continue
		;;
	macos)
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexport ENGINEX_LAUNCHER=1\n./enginex-installer "$@"\nrc=$?\nif [ -t 0 ]; then printf "Press Enter to close..."; read answer; fi\nexit "$rc"\n' >"$d/Install-EngineX.command"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexport ENGINEX_LAUNCHER=1\n./enginex-installer --detect\nrc=$?\nif [ -t 0 ]; then printf "Press Enter to close..."; read answer; fi\nexit "$rc"\n' >"$d/Detect-EngineX.command"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexport ENGINEX_LAUNCHER=1\n./enginex-installer --restore-stock "$@"\nrc=$?\nif [ -t 0 ]; then printf "Press Enter to close..."; read answer; fi\nexit "$rc"\n' >"$d/Restore-Official-Firmware.command"
		printf '#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexport ENGINEX_LAUNCHER=1\n./enginex-installer --gui "$@"\n' >"$d/EngineX-Installer-GUI.command"
		chmod 755 "$d/Detect-EngineX.command" "$d/Install-EngineX.command" "$d/Restore-Official-Firmware.command" "$d/EngineX-Installer-GUI.command"
		mkdir "$d/stems/icons"
		for n in LAN SD REMOTE; do # one double-click for each way to make Stems, with its picture (Andrea Piccione, discussion 554)
			cp "tools/stems/STEMS-$n.command" "$d/stems/"
			cp "tools/stems/icons/STEMS-$n.png" "$d/stems/icons/"
			chmod 755 "$d/stems/STEMS-$n.command"
			chmod 644 "$d/stems/icons/STEMS-$n.png"
		done
		;;
	windows)
		printf '@echo off\r\nsetlocal\r\nset "ENGINEX_LAUNCHER=1"\r\ncd /d "%%~dp0" || exit /b 1\r\nenginex-installer.exe %%*\r\nset "rc=%%errorlevel%%"\r\npause\r\nexit /b %%rc%%\r\n' >"$d/Install-EngineX.bat"
		printf '@echo off\r\nsetlocal\r\nset "ENGINEX_LAUNCHER=1"\r\ncd /d "%%~dp0" || exit /b 1\r\nenginex-installer.exe --detect\r\nset "rc=%%errorlevel%%"\r\npause\r\nexit /b %%rc%%\r\n' >"$d/Detect-EngineX.bat"
		printf '@echo off\r\nsetlocal\r\nset "ENGINEX_LAUNCHER=1"\r\ncd /d "%%~dp0" || exit /b 1\r\nenginex-installer.exe --restore-stock %%*\r\nset "rc=%%errorlevel%%"\r\npause\r\nexit /b %%rc%%\r\n' >"$d/Restore-Official-Firmware.bat"
		printf '@echo off\r\nsetlocal\r\nset "ENGINEX_LAUNCHER=1"\r\ncd /d "%%~dp0" || exit /b 1\r\nenginex-installer.exe --gui %%*\r\nset "rc=%%errorlevel%%"\r\npause\r\nexit /b %%rc%%\r\n' >"$d/EngineX-Installer-GUI.bat"
		chmod 644 "$d/Detect-EngineX.bat" "$d/Install-EngineX.bat" "$d/Restore-Official-Firmware.bat" "$d/EngineX-Installer-GUI.bat"
		;;
	esac
	python3 -I - "$d" "$OUT/EngineX-Installer-$N-$t.zip" <<'EOF'
import os, sys, zipfile
src, dst = sys.argv[1:]
with zipfile.ZipFile(dst, "w", zipfile.ZIP_DEFLATED) as z:
    for root, dirs, files in os.walk(src):
        dirs.sort()
        for name in sorted(files):
            full = os.path.join(root, name)
            rel = os.path.relpath(full, src).replace(os.sep, "/")
            info = zipfile.ZipInfo.from_file(full, rel)  # keeps the mode bits
            info.compress_type = zipfile.ZIP_DEFLATED
            with open(full, "rb") as f:
                z.writestr(info, f.read())
EOF
done
(
	cd "$OUT"
	set --
	for f in *-Update.img PRIME4PLUS-"$V"-EngineX-OS-Data-Bundle.tar.gz EngineX-Installer-"$N"-* RELEASE-TAG.txt; do
		[ -e "$f" ] && set -- "$@" "$f"
	done
	sha256sum "$@" > SHA256SUMS.txt
	# This is the list that is published and signed (sign-release.sh, #239); an older signature is for older bytes.
	rm -f SHA256SUMS.txt.sig
)
ls -l "$OUT"/EngineX-Installer-"$N"-*
