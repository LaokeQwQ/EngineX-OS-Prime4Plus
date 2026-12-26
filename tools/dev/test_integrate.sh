#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin"
cat > "$TMP/bin/remote-build" <<'MOCK'
#!/usr/bin/env bash
set -eu
cmd=
while (($#)); do
    case $1 in
        --name|--fetch) shift 2 ;;
        --clean) shift ;;
        --) shift; cmd=$1; break ;;
        *) shift ;;
    esac
done
printf '%s\n' "$cmd" >> "${FAKE_REMOTE_LOG:?}"
if [[ ${FAKE_FAIL_TARGETED:-0} == 1 && $cmd == *"go test -race"* && $cmd == *pkg/webui* ]]; then exit 42; fi
if [[ ${FAKE_FAIL_SHADOW:-0} == 1 && $cmd == *"check_instant_analysis.py"* ]]; then exit 43; fi
if [[ ${FAKE_FAIL_RB:-0} == 1 && $cmd == *"check_rb_no_reanalysis.py"* ]]; then exit 44; fi
if [[ ${FAKE_FAIL_STORM:-0} == 1 && $cmd == *"browse-storm-short.sh"* ]]; then exit 46; fi
if [[ ${FAKE_FAIL_LINKED:-0} == 1 && $cmd == *"check_load_times.py"* ]]; then exit 45; fi
MOCK
cat > "$TMP/bin/sshctl" <<'MOCK'
#!/bin/sh
exit 0
MOCK
chmod +x "$TMP/bin/remote-build" "$TMP/bin/sshctl"

new_repo() {
    local name=$1
    rm -rf "$TMP/$name" "$TMP/$name.git"
    git init --bare -q "$TMP/$name.git"
    git clone -q "$TMP/$name.git" "$TMP/$name"
    git -C "$TMP/$name" config user.name test
    git -C "$TMP/$name" config user.email test@example.invalid
    mkdir -p "$TMP/$name/docs" "$TMP/$name/pkg/webui" "$TMP/$name/tools/dev"
    printf '# checklist\n\n| # | Behaviour |\n| --- | --- |\n| 1 | base |\n' > "$TMP/$name/docs/REGRESSION-CHECKLIST.md"
    printf 'base\n' > "$TMP/$name/shared.txt"
    printf 'docs/REGRESSION-CHECKLIST.md merge=union\n' > "$TMP/$name/.gitattributes"
    git -C "$TMP/$name" add .
    git -C "$TMP/$name" commit -qm base
    git -C "$TMP/$name" switch -q -c agent/5306-integration
    git -C "$TMP/$name" push -qu origin HEAD:agent/5306-integration
    printf '%s\n' "$TMP/$name"
}
run_integrate() {
    local repo=$1
    shift
    FAKE_REMOTE_LOG="$TMP/remote.log" PATH="$TMP/bin:$PATH" SSHCTL="$TMP/bin/sshctl" REMOTE_BUILD_BIN="$TMP/bin/remote-build" \
        ENGINEX_BUILD_HOSTS=local ENGINEX_SKIP_HOST_PROBE=1 GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$TMP/empty.gitconfig" bash -c 'cd "$1" && exec "$2" "${@:3}" --into agent/5306-integration' bash "$repo" "$ROOT/tools/dev/integrate.sh" "$@"
}

clean_repo=$(new_repo clean)
git -C "$clean_repo" switch -q -c feature-clean
printf 'clean merge\n' > "$clean_repo/clean.txt"
git -C "$clean_repo" add clean.txt && git -C "$clean_repo" commit -qm clean
 git -C "$clean_repo" push -qu origin feature-clean
before=$(git -C "$clean_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
run_integrate "$clean_repo" feature-clean
grep -Fq "go test -race -timeout 30m" "$TMP/remote.log"
after=$(git -C "$clean_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before != "$after" ]]
git -C "$clean_repo" fetch -q origin agent/5306-integration
git -C "$clean_repo" show origin/agent/5306-integration:clean.txt >/dev/null

duplicate_repo=$(new_repo duplicate)
git -C "$duplicate_repo" switch -q -c target-rows
printf '| 2 | target row | row 1 |\n' >> "$duplicate_repo/docs/REGRESSION-CHECKLIST.md"
printf 'package webui\n\nfunc TargetChecklistFixture() {}\n' > "$duplicate_repo/pkg/webui/target_rows.go"
git -C "$duplicate_repo" add docs/REGRESSION-CHECKLIST.md pkg/webui/target_rows.go && git -C "$duplicate_repo" commit -qm target-row
git -C "$duplicate_repo" push -qu origin HEAD:agent/5306-integration
base=$(git -C "$duplicate_repo" rev-parse HEAD~1)
git -C "$duplicate_repo" switch -q -c feature-row "$base"
mkdir -p "$duplicate_repo/pkg/webui"
printf '| 2 | branch row | row 2 |\n' >> "$duplicate_repo/docs/REGRESSION-CHECKLIST.md"
printf 'package webui\n\nfunc BranchChecklistFixture() {}\n' > "$duplicate_repo/pkg/webui/branch_rows.go"
git -C "$duplicate_repo" add docs/REGRESSION-CHECKLIST.md pkg/webui/branch_rows.go && git -C "$duplicate_repo" commit -qm feature-row
git -C "$duplicate_repo" push -qu origin feature-row
run_integrate "$duplicate_repo" feature-row
git -C "$duplicate_repo" fetch -q origin agent/5306-integration
git -C "$duplicate_repo" show origin/agent/5306-integration:docs/REGRESSION-CHECKLIST.md | grep -Fq '| 3 | branch row | row 3 |'
git -C "$duplicate_repo" show origin/agent/5306-integration:pkg/webui/target_rows.go >/dev/null
git -C "$duplicate_repo" show origin/agent/5306-integration:pkg/webui/branch_rows.go >/dev/null

conflict_repo=$(new_repo conflict)
git -C "$conflict_repo" switch -q -c target-change
printf 'target line\n' > "$conflict_repo/shared.txt"
git -C "$conflict_repo" add shared.txt && git -C "$conflict_repo" commit -qm target-change
 git -C "$conflict_repo" push -qu origin HEAD:agent/5306-integration
base=$(git -C "$conflict_repo" rev-parse HEAD~1)
git -C "$conflict_repo" switch -q -c feature-loss "$base"
printf 'branch line\n' > "$conflict_repo/shared.txt"
git -C "$conflict_repo" add shared.txt && git -C "$conflict_repo" commit -qm feature-loss
 git -C "$conflict_repo" push -qu origin feature-loss
before=$(git -C "$conflict_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if run_integrate "$conflict_repo" feature-loss; then echo 'conflict merge unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$conflict_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]

fail_repo=$(new_repo targeted)
git -C "$fail_repo" switch -q -c feature-fail
printf 'package webui\n\nfunc FailingLaneFixture() {}\n' > "$fail_repo/pkg/webui/integrate_fixture.go"
git -C "$fail_repo" add pkg/webui/integrate_fixture.go && git -C "$fail_repo" commit -qm targeted-failure
 git -C "$fail_repo" push -qu origin feature-fail
before=$(git -C "$fail_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if FAKE_FAIL_TARGETED=1 run_integrate "$fail_repo" feature-fail; then echo 'targeted failure unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$fail_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]

shadow_repo=$(new_repo shadow)
git -C "$shadow_repo" switch -q -c feature-shadow
printf 'package webui\n\nfunc ShadowLaneFixture() {}\n' > "$shadow_repo/pkg/webui/shadow_fixture.go"
git -C "$shadow_repo" add pkg/webui/shadow_fixture.go && git -C "$shadow_repo" commit -qm shadow-fixture
git -C "$shadow_repo" push -qu origin feature-shadow
: > "$TMP/remote.log"
before=$(git -C "$shadow_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if FAKE_FAIL_SHADOW=1 run_integrate "$shadow_repo" feature-shadow; then echo 'shadow instant check failure unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$shadow_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]
grep -Fq "tools/shadow-twin/check_instant_analysis.py" "$TMP/remote.log"
: > "$TMP/remote.log"
run_integrate "$shadow_repo" feature-shadow
grep -Fq "tools/shadow-twin/check_instant_analysis.py" "$TMP/remote.log"

rb_repo=$(new_repo rbwave)
git -C "$rb_repo" switch -q -c feature-rbwave
mkdir -p "$rb_repo/pkg/bridge"
printf 'package bridge\n\nfunc OnDemandFixture() {}\n' > "$rb_repo/pkg/bridge/apply_fixture.go"
git -C "$rb_repo" add pkg/bridge/apply_fixture.go && git -C "$rb_repo" commit -qm rbwave-fixture
git -C "$rb_repo" push -qu origin feature-rbwave
before=$(git -C "$rb_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if FAKE_FAIL_RB=1 run_integrate "$rb_repo" feature-rbwave; then echo 'rekordbox re-analysis check failure unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$rb_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]
: > "$TMP/remote.log"
run_integrate "$rb_repo" feature-rbwave
grep -Fq "tools/shadow-twin/check_rb_no_reanalysis.py" "$TMP/remote.log"
if grep -Fq "check_load_times.py" "$TMP/remote.log"; then echo 'the two-player check ran for a change of the bridge alone' >&2; exit 1; fi

linked_repo=$(new_repo rblinked)
git -C "$linked_repo" switch -q -c feature-rblinked
printf 'package webui\n\nfunc RekordboxFixture() {}\n' > "$linked_repo/pkg/webui/rekordbox_fixture.go"
git -C "$linked_repo" add pkg/webui/rekordbox_fixture.go && git -C "$linked_repo" commit -qm rblinked-fixture
git -C "$linked_repo" push -qu origin feature-rblinked
before=$(git -C "$linked_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if FAKE_FAIL_LINKED=1 run_integrate "$linked_repo" feature-rblinked; then echo 'two-player waveform check failure unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$linked_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]
: > "$TMP/remote.log"
run_integrate "$linked_repo" feature-rblinked
grep -Fq "tools/shadow-twin/check_load_times.py --groups sticks --waves-only" "$TMP/remote.log"
if grep -Fq "browse-storm" "$TMP/remote.log"; then echo 'the storm ran for a change of the web side alone' >&2; exit 1; fi

storm_repo=$(new_repo storm)
git -C "$storm_repo" switch -q -c feature-storm
mkdir -p "$storm_repo/tools/ui-mod"
printf '// fixture\n' > "$storm_repo/tools/ui-mod/storm_fixture.qml"
git -C "$storm_repo" add tools/ui-mod/storm_fixture.qml && git -C "$storm_repo" commit -qm storm-fixture
git -C "$storm_repo" push -qu origin feature-storm
before=$(git -C "$storm_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
if FAKE_FAIL_STORM=1 run_integrate "$storm_repo" feature-storm; then echo 'a storm that crashed Engine unexpectedly passed' >&2; exit 1; fi
after=$(git -C "$storm_repo" ls-remote origin refs/heads/agent/5306-integration | cut -f1)
[[ $before == "$after" ]]
: > "$TMP/remote.log"
run_integrate "$storm_repo" feature-storm
grep -Fq "tools/dev/browse-storm-short.sh" "$TMP/remote.log"
printf 'integrate.sh clean merge, refused conflict, refused targeted failure, and the four real-Engine check tests passed\n'
