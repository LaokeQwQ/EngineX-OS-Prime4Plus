#!/bin/bash
# Sandbox only, ARM build host as root: make Engine restart as a DJ would. The real 5.4.0 Engine of a board, with three USB drives
# that are put in, ejected and pulled at any moment (fake-edisksd.py), streaming services that answer late or not at all, and a
# seeded DJ who does what DJs do in the browser, 0 to 700 ms apart (browse-storm-probe.qml.inc). Memory of objects that are gone is
# poisoned (qobject-poison.c), so a use of one crashes at once and names the object, who ended it and the line that asked.
#   bash tools/az01-packer/browse-storm.sh <new-private-dir> <board> [seconds] [seed]
# STORM_UI=enginex (stock: the stock screens, no services; ultra). After a crash Engine starts again with another seed until the time is
# up, and the last 20 actions alone are played once to see whether they do it again. Also a finding: a screen that stands still for
# 5 s, a dialog that cannot be closed, a Control Center that no longer opens, memory that grows without end.
# STORM_REPLAY=<replay-N.json> plays only that file, STORM_REPLAY_TIMES times. STORM_PLAIN=1 leaves the memory as it is on a deck (for
# the rate a DJ meets, and for memory growth). STORM_DRIVES=<dir> keeps the drives for the next run. The builds: UIMONKEY_ROOTFS,
# UIMONKEY_PACKS, UIMONKEY_SUITE, UIMONKEY_HOOK as in ui-monkey.sh.
# STORM_SOAK=<rounds>: no storm but an evening, the same for every pack: a fixed round of about 25 things a DJ does in the browser, again and
# again in one Engine (browse-soak-probe.qml.inc), with the time of each, the collector's pauses and what is alive (ui-monkey-census.c).
# STORM_SOAK_ALL=1 adds the rekordbox stick and a streaming service (EngineX only), STORM_SOAK_ONLY=<kind,kind> keeps only those,
# STORM_SOAK_SKIP=<kind,kind> leaves some out (load, scroll.touch ...), to find which one makes something grow. STORM_SOAK_CLOSE=1 closes the filter before Search is left (released packs up to 5.4.0.4-r3 crash when it stays open).
# STORM_SOAK_HEAP=1 also counts malloc's blocks by size, STORM_SOAK_HEAP=<from>-<to> names who asked for those (ui-monkey-heap.c; slower).
# Give [seconds] room for it: a round takes about 25 s. Its report: browse_soak.py. Its drives are others: a STORM_DRIVES of its own.
# Output: <dir>/<ui>-storm/: runs.tsv, qt-N.tsv, crash-N.txt, replay-N.json, memory.tsv, shots/; the report on stdout, exit 1 on a finding.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
W=${1:?new private directory required} BOARD=${2:?board required}
export UIMONKEY_SECONDS=${3:-240} UIMONKEY_SEED=${4:-1}
exec bash "$here/ui-monkey.sh" "$W" "$BOARD" "${STORM_UI:-enginex}-storm"
