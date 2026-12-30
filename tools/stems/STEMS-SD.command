#!/bin/sh
# EngineX Stems for macOS, by Andrea Piccione: the Stems of the songs on an SD card or USB drive in this computer.
PATH="/Library/Frameworks/Python.framework/Versions/Current/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
export PATH
SCRIPT=$(cd "$(dirname "$0")" && pwd)/run-home-worker.command
if [ ! -f "$SCRIPT" ]; then # copied somewhere else: the newest installer for this Mac in Downloads, on the Desktop or in Documents
  ARCHS=amd64
  if [ "$(uname -m)" = arm64 ] || [ "$(uname -m)" = aarch64 ] || [ "$(/usr/sbin/sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then ARCHS="arm64 amd64"; fi
  for ARCH in $ARCHS; do
    SCRIPT=$(ls -t "$HOME"/Downloads/EngineX-Installer-*-macos-"$ARCH"*/stems/run-home-worker.command "$HOME"/Downloads/EngineX-Installer-*-macos-"$ARCH"*/*/stems/run-home-worker.command \
      "$HOME"/Desktop/EngineX-Installer-*-macos-"$ARCH"*/stems/run-home-worker.command "$HOME"/Desktop/EngineX-Installer-*-macos-"$ARCH"*/*/stems/run-home-worker.command \
      "$HOME"/Documents/EngineX-Installer-*-macos-"$ARCH"*/stems/run-home-worker.command "$HOME"/Documents/EngineX-Installer-*-macos-"$ARCH"*/*/stems/run-home-worker.command 2>/dev/null | head -n 1)
    [ -n "$SCRIPT" ] && break
  done
fi
if [ -z "$SCRIPT" ]; then
  echo "The EngineX installer for macOS was not found in Downloads, on the Desktop or in Documents."
  echo "Download it from enginexdj.com, extract it there, then try again."
  printf "Press Enter to close..."
  read answer || true
  exit 1
fi
echo "EngineX Stems: $SCRIPT"
echo
DRIVE=
for V in /Volumes/*; do [ ! -d "$V/Engine Library" ] || DRIVE=$V; done
if [ -z "$DRIVE" ]; then
  printf "Put the SD card or USB drive with your Engine library into this Mac, wait until the Finder shows it, then press Enter: "
  read answer || true
fi
echo "Choose the drive, then all songs or only some playlists."
echo "Keep this window open, the lid open and the power connected. The screen may go dark. Ctrl+C ends it, the next start goes on from there."
echo "Eject the card or drive in the Finder before you take it out."
echo
exec /usr/bin/caffeinate -i -s /bin/sh "$SCRIPT" --drive-only
