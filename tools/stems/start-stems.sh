#!/usr/bin/env bash
# EngineX Interactive Stems Launcher, by jacekruf (#597): asks for everything that run-home-worker.sh takes for a drive in this computer, so nobody has to
# type a long command. For Linux and macOS, in a terminal: ./start-stems.sh
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail
unset CDPATH

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
WORKER="$HERE/run-home-worker.sh"
for f in "$WORKER" "$HERE/drive_stems.py"; do
    [[ -f "$f" ]] || { echo "Error: $(basename "$f") was not found in:"; echo "$HERE"; exit 1; }
done
if [[ ! -t 0 || ! -t 1 ]]; then
    echo "Please run this script in an interactive Terminal window."
    exit 1
fi

# TAB completes folder names
set -o emacs
bind '"\C-i": complete'
bind 'set completion-ignore-case on'

cancelled() { echo; echo "Cancelled. Nothing was started."; exit 0; }

# choose <question> <how many>: the number in REPLY. Ctrl+D ends it all.
choose() {
    while true; do
        read -r -p "$1 [1-$2]: " || cancelled
        [[ "$REPLY" =~ ^[0-9]$ ]] && (( REPLY >= 1 && REPLY <= $2 )) && return 0
        echo "Please type a number from 1 to $2."
    done
}

ask_yes_no() {
    while true; do
        read -r -p "$1 [y/n]: " || cancelled
        case "$REPLY" in
            [yY]|[yY][eE][sS]) return 0 ;;
            [nN]|[nN][oO]) return 1 ;;
            *) echo "Please answer y or n." ;;
        esac
    done
}

# read_drive <question>: a folder that is there, in REPLY.
read_drive() {
    local q='["'"'"']' plain before slashes
    while true; do
        echo "Press TAB for folder completion."
        IFS= read -e -r -p "$1" || cancelled
        # Quotes around it, as a file manager pastes a path; one space behind a folder dragged into Terminal; "~"; and TAB's backslashes.
        if [[ "$REPLY" =~ ^$q.*$q\ *$ ]]; then
            REPLY="${REPLY%"${REPLY##*[![:space:]]}"}"; REPLY="${REPLY:1:${#REPLY}-2}"
        elif [[ ! -d "$REPLY" && "$REPLY" == *" " ]]; then
            before="${REPLY% }"; slashes="${before##*[!\\]}"
            (( ${#slashes} % 2 == 1 )) || REPLY="$before"
        fi
        [[ "$REPLY" != "~" && "$REPLY" != "~/"* ]] || REPLY="$HOME${REPLY:1}"
        plain="$(printf '%s\n' "$REPLY" | sed 's/\\\(.\)/\1/g')"
        [[ -d "$REPLY" ]] || REPLY="$plain"
        if [[ -n "$REPLY" && -d "$REPLY" ]]; then
            REPLY="$(cd -- "$REPLY" && pwd -P)"
            return 0
        fi
        echo "There is no such folder: ${REPLY:-(nothing typed)}"
        echo
    done
}

clear 2>/dev/null || true
echo "=========================================="
echo "       EngineX Stems Launcher"
echo "=========================================="
echo
echo "[1] Generate Stems"
echo "[2] List / analyze playlists only"
echo "[3] Copy Stems from another drive"
echo
choose "Choose an action" 3
ACTION="$REPLY"

echo
echo "TARGET DRIVE"
echo "------------"
read_drive "Enter the path to your Engine DJ drive: "
DRIVE="$REPLY"

if [[ "$ACTION" == 2 ]]; then
    echo
    echo "Analyzing playlists and Stems on:"
    echo "$DRIVE"
    echo
    exec bash "$WORKER" --drive "$DRIVE" --list
fi

if [[ "$ACTION" == 3 ]]; then
    echo
    echo "SOURCE DRIVE"
    echo "------------"
    read_drive "Enter the path to the drive that has the Stems: "
    SOURCE="$REPLY"
    if [[ "$DRIVE" == "$SOURCE" ]]; then
        echo "Source and target drives must be different."
        exit 1
    fi
    echo
    echo "Target: $DRIVE"
    echo "Source: $SOURCE"
    echo
    ask_yes_no "Continue with these settings?" || cancelled
    exec bash "$WORKER" --drive "$DRIVE" --join "$SOURCE"
fi

ENGINES=(auto torch)
echo
echo "PROCESSING ENGINE"
echo "-----------------"
echo "[1] Auto"
echo "[2] PyTorch"
if [[ "$(uname -s)" == "Darwin" && "$(uname -m)" == "arm64" ]]; then # MLX is for Apple Silicon only
    ENGINES+=(mlx)
    echo "[3] MLX (Apple Silicon)"
fi
echo
choose "Choose engine" "${#ENGINES[@]}"
ENGINE="${ENGINES[REPLY - 1]}"

echo
echo "STEMS QUALITY"
echo "-------------"
echo "[1] Standard"
echo "[2] High (takes about four times as long)"
echo
choose "Choose quality" 2
ARGS=(--drive "$DRIVE" --engine "$ENGINE")
BETTER=No
if [[ "$REPLY" == 2 ]]; then
    QUALITY=high
    ARGS+=(--quality high --high-quality)
    echo
    echo "EXISTING STEMS"
    echo "--------------"
    if ask_yes_no "Also make High Stems for tracks that already have other Stems?"; then
        BETTER=Yes
        ARGS+=(--better)
    fi
else
    QUALITY=standard
    ARGS+=(--quality standard)
fi

echo
echo "PLAYLISTS"
echo "---------"
echo "Reading playlists from the selected drive..."
echo
bash "$WORKER" --drive "$DRIVE" --engine "$ENGINE" --list
echo
echo "Type the numbers of the playlists, separated by commas."
echo "Leave empty to process all songs."
echo
while true; do
    read -r -p "Playlists: " PLAYLISTS || cancelled
    [[ ! "$PLAYLISTS" =~ ^[0-9,\;\ ]*$ ]] || break
    echo "Use the numbers from the list above, for example 12,15."
done
[[ ! "$PLAYLISTS" =~ [0-9] ]] || ARGS+=(--playlists "$PLAYLISTS")
[[ "$PLAYLISTS" =~ [0-9] ]] || PLAYLISTS=All

PARTS=(1/1 1/2 2/2 1/3 2/3 3/3)
echo
echo "PROCESSING PART"
echo "---------------"
echo "Several computers can share a library: give each one another part."
echo
echo "[1] All of it"
echo "[2] First half"
echo "[3] Second half"
echo "[4] First third"
echo "[5] Second third"
echo "[6] Last third"
echo
choose "Choose processing part" 6
PART="${PARTS[REPLY - 1]}"
ARGS+=(--part "$PART")

echo
echo "=========================================="
echo "             JOB SUMMARY"
echo "=========================================="
echo
echo "Target drive:       $DRIVE"
echo "Processing engine:  $ENGINE"
echo "Quality:            $QUALITY"
echo "Also other Stems:   $BETTER"
echo "Playlists:          $PLAYLISTS"
echo "Processing part:    $PART"
echo
echo "The Stems are saved in:"
echo "$DRIVE/Engine Library/.enginex/stems/"
echo
ask_yes_no "Continue with these settings?" || cancelled

echo
echo "Starting EngineX Stems processing..."
echo
exec bash "$WORKER" "${ARGS[@]}"
