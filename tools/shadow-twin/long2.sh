#!/bin/bash
# long2.sh <name> <ref> <minutes> <seed> [more dj_set options]: two linked SC5000, a DJ set without a restart of a unit, with a look at what grows
. /etc/profile.d/buildtools.sh
D=${SOAK_DIR:?a folder of your own: tree/ is a clone, runs/ gets the results}; N=$1 REF=$2 MIN=$3 SEED=$4; shift 4
export TMPDIR=$D/tmp ENGINEX_LAB="${ENGINEX_LAB:?the folder with the official images}" SHADOW_TWIN_WORK=$D/long-$N TWIN_TREE=$D/long-tree-$N SHADOW_TWIN_BOARD=JP07
mkdir -p $D/tmp $D/runs; cd $D/tree || exit 1
git fetch -q origin test/next11-1; git worktree prune; [ -d $TWIN_TREE ] || git worktree add -q -f --detach $TWIN_TREE $REF || exit 1
cd $TWIN_TREE; echo "tree $(git log --oneline -1)" > $D/runs/long-$N.out
nice -n 5 python3 tools/shadow-twin/twin.py build --local > $D/runs/long-$N-build.txt 2>&1; echo "build rc=$?" >> $D/runs/long-$N.out
# not through enginex-run: a run of a day would keep the host lock, and one job that wants the host alone would then stop everybody
export ENGINEX_RUN_HELD=1
nice -n 5 taskset -c ${LONG_CORES:-0,1} bash -c "python3 tools/shadow-twin/dj_set.py --minutes $MIN --seed $SEED --restart 0 $* > $D/runs/long-$N-set.txt 2>&1 & p=\$!; python3 tools/shadow-twin/longwatch.py $SHADOW_TWIN_WORK $D/runs/long-$N.tsv \$p 60 2>> $D/runs/long-$N.out & wait \$p; echo set rc=\$? >> $D/runs/long-$N.out"
echo "ended $(date -u +%T)" >> $D/runs/long-$N.out
