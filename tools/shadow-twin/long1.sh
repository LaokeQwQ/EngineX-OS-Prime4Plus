#!/bin/bash
# long1.sh <name> <board> <minutes> <seed>: an all-in-one with four decks, a DJ on its own panel, for so long; every step is judged by its sound
. /etc/profile.d/buildtools.sh
D=${SOAK_DIR:?a folder of your own: tree/ is a clone, runs/ gets the results}; N=$1 B=$2 MIN=$3 SEED=$4; T=$D/long-tree-gig; W=$D/gig-$N
export TMPDIR=$D/tmp ENGINEX_LAB="${ENGINEX_LAB:?the folder with the official images}" SFX_DRIVER=$T/tools/az01-packer/gig-driver.py SFX_STICK=$D/gig/stick SFX_NO_DRAW=1 SFX_SECONDS=$((MIN * 60 + 1200)) SFX_CASES="setup long:$SEED:$MIN" ENGINEX_RUN_HELD=1
cd $T || exit 1; echo "tree $(git log --oneline -1) | $(git status --short | tr '\n' ' ')" > $D/runs/long-$N.out
SFX_PREPARE=1 bash tools/az01-packer/stem-fx-sandbox.sh $W $B >> $D/runs/long-$N.out 2>&1 || exit 1
nice -n 5 taskset -c ${LONG_CORES:-0,1} bash tools/az01-packer/stem-fx-sandbox.sh $W $B >> $D/runs/long-$N.out 2>&1; echo "ended rc=$? $(date -u +%T)" >> $D/runs/long-$N.out
