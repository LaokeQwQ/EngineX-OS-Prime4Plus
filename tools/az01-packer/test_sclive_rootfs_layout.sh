#!/bin/sh
set -eu
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(mktemp -d "${TMPDIR:-/tmp}/sclive-rootfs-layout.XXXXXX")
trap 'rm -rf "$ROOT"' EXIT
. "$HERE/sclive_rootfs_layout.sh"
sclive_prepare_rootfs_mounts "$ROOT/rootfs"
test -d "$ROOT/rootfs/data"
printf '%s\n' 'sclive rootfs layout: PASS'
