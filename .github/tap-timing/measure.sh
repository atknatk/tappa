#!/usr/bin/env bash
# MEASUREMENT BRANCH ONLY (m17-tap-timing) -- never landed.
#
# Why: batch 23's CI (run 51989486666, attempt 1) failed
# TestWorklockDB_ATapIsWrittenWhileTheWeekIsLockedOrBeingLocked with "a tap waited 2.374150956s" against
# its 2 s ceiling; the rerun passed. Before the ceiling is touched, the same tap is timed on the new
# code, on the commit the test was born in, and -- through a test that exists on every version -- on main.
#
#   prepare             check out B1 and main beside the workspace, apply the Logf patches
#   fresh <dir>         a fresh database from <dir>'s own db-init, migrations and seed (as ci.yml)
#   iso <label> <dir>   the timed tests, alone (-p 1, -count=5, -v, -race as `make test`)
#   load <dir>          `make test`'s whole suite in the background, the worklock test in rounds beside it
#   summary             the table, into the job summary
set -euo pipefail

NEW_BASE=cb45e35f163471907a27d68b502b768d818064f7  # the shared branch's tip
B1=078f266c064ee195f2344fcdcf8e694067075988        # the commit the worklock test was born in
MAIN=95392f9e6d5274ded5033f8d1af0a7638d0dfeba      # main
LOGS="$RUNNER_TEMP/tap-timing-logs"
PATCHES="$GITHUB_WORKSPACE/.github/tap-timing"
WL_RUN='^TestWorklockDB_ATapIsWrittenWhileTheWeekIsLockedOrBeingLocked$'
CI_RUN='^TestRecordDB_TheOpenCheckInIsReadAtTheDeclaredInstant$'
mkdir -p "$LOGS"

prepare() {
  cd "$GITHUB_WORKSPACE"
  for sha in "$NEW_BASE" "$B1" "$MAIN"; do
    git cat-file -e "$sha^{commit}" 2>/dev/null || git fetch --no-tags origin "$sha"
  done
  git merge-base --is-ancestor "$NEW_BASE" HEAD
  echo "new = $NEW_BASE + this branch's measurement commits; what they change:"
  git diff --stat "$NEW_BASE" HEAD
  git worktree add --detach "$RUNNER_TEMP/src-b1" "$B1"
  git -C "$RUNNER_TEMP/src-b1" apply -v "$PATCHES/worklock-logf.patch" "$PATCHES/declaredat-logf.patch"
  git worktree add --detach "$RUNNER_TEMP/src-main" "$MAIN"
  git -C "$RUNNER_TEMP/src-main" apply -v "$PATCHES/declaredat-logf.patch"
  git -C "$RUNNER_TEMP/src-b1" diff --stat
  git -C "$RUNNER_TEMP/src-main" diff --stat
}

fresh() {
  local dir=$1
  # One compose project for every version (docker-compose.yml names it `tappa`); the volume goes with it.
  docker compose -f "$GITHUB_WORKSPACE/docker-compose.yml" -p tappa down -v || true
  cd "$dir"
  make up
  make migrate
  make seed
}

# timed <logfile> <go test args...>: runs one go test, keeps its exit status in <logfile>.exit.
timed() {
  local log=$1
  shift
  local status=0
  GITHUB_STEP_SUMMARY= go test "$@" > "$log" 2>&1 || status=$?
  echo "$status" > "$log.exit"
  grep -E '(tap|seed|record [0-9]+) took |^(--- |FAIL|ok|PASS)' "$log" || true
  echo "exit $status ($log)"
}

iso() {
  local label=$1 dir=$2
  cd "$dir"
  if [ -f internal/domain/worklock/worklock_db_test.go ]; then
    timed "$LOGS/$label-iso-worklock.log" -race -count=5 -p 1 -timeout=10m -v -run "$WL_RUN" ./internal/domain/worklock/
  fi
  timed "$LOGS/$label-iso-checkin.log" -race -count=5 -p 1 -timeout=10m -v -run "$CI_RUN" ./internal/domain/checkin/
}

load() {
  local dir=$1
  cd "$dir"
  # `make test`'s command (Makefile: go test -race -count=1 -timeout=30m ./...), with -v so the suite's own
  # worklock iteration prints its line too -- that iteration is the CI failure's exact condition.
  local t0
  t0=$(date +%s)
  ( status=0; GITHUB_STEP_SUMMARY= go test -race -count=1 -timeout=30m -v ./... > "$LOGS/new-load-suite.log" 2>&1 || status=$?
    echo "$status" > "$LOGS/new-load-suite.log.exit"; echo "$(( $(date +%s) - t0 ))" > "$LOGS/new-load-suite.secs" ) &
  local bg=$!
  sleep 60
  local round=1
  # Run 51999254441 stopped at 8 rounds 20 s apart, i.e. at 229 s of a 2413 s suite -- the compile phase, before most
  # database packages ran. Now the rounds go on, a minute apart, until the suite ends.
  while kill -0 "$bg" 2>/dev/null && [ "$round" -le 80 ]; do
    echo "$(( $(date +%s) - t0 ))" > "$LOGS/new-load-r$round.start"
    echo "round $round starts $(cat "$LOGS/new-load-r$round.start") s into the suite"
    timed "$LOGS/new-load-r$round.log" -race -count=5 -timeout=10m -v -run "$WL_RUN" ./internal/domain/worklock/
    round=$((round + 1))
    sleep 60
  done
  wait "$bg" || true
  echo "suite exit $(cat "$LOGS/new-load-suite.log.exit") after $(cat "$LOGS/new-load-suite.secs") s"
  grep -E '(tap|seed|record [0-9]+) took |^(FAIL|ok)[[:space:]]|^--- FAIL' "$LOGS/new-load-suite.log" || true
}

# values <file> <regex>: the durations a log printed for one measure, in milliseconds, in order.
values() {
  [ -f "$1" ] || return 0
  { grep -oE "$2 [^ ]+" "$1" || true; } | awk '{ print $NF }' | awk '
    function ms(v,  m) {
      if (v ~ /^[0-9]+m[0-9.]+s$/) { m = v; sub(/m.*/, "", m); sub(/^[0-9]+m/, "", v); sub(/s$/, "", v); return m * 60000 + v * 1000 }
      if (v ~ /ms$/) { sub(/ms$/, "", v); return v + 0 }
      if (v ~ /µs$/ || v ~ /us$/) { sub(/(µs|us)$/, "", v); return v / 1000 }
      if (v ~ /ns$/) { sub(/ns$/, "", v); return v / 1000000 }
      if (v ~ /s$/) { sub(/s$/, "", v); return v * 1000 }
      return -1
    }
    { printf "%.1f\n", ms($1) }'
}

median() {
  sort -n | awk '{ a[NR] = $1 } END { if (NR == 0) { print "-"; exit } if (NR % 2) printf "%.1f", a[(NR + 1) / 2]; else printf "%.1f", (a[NR / 2] + a[NR / 2 + 1]) / 2 }'
}

row() {
  local version=$1 measure=$2 mode=$3 file=$4 regex=$5 vals status
  vals=$(values "$file" "$regex")
  status=$(cat "$file.exit" 2>/dev/null || echo "?")
  [ -n "$vals" ] || { echo "| $version | $measure | $mode | (none) | 0 | - | - | $status |"; return 0; }
  local shown
  if [ "$(echo "$vals" | wc -l)" -gt 10 ]; then
    shown="largest five: $(echo "$vals" | sort -n | tail -5 | paste -sd, - | sed 's/,/, /g')"
  else
    shown=$(echo "$vals" | paste -sd, - | sed 's/,/, /g')
  fi
  echo "| $version | $measure | $mode | $shown | $(echo "$vals" | wc -l | tr -d ' ') | $(echo "$vals" | median) | $(echo "$vals" | sort -n | tail -1) | $status |"
}

summary() {
  {
    echo "## Tap timing (measurement branch m17-tap-timing; values in ms)"
    echo
    echo "new = ${NEW_BASE:0:8} (shared tip) · B1 = ${B1:0:8} (the worklock test's first commit) · main = ${MAIN:0:8}. Every run -race, as \`make test\`."
    echo "Each version on its own fresh database (its own db-init, migrations, seed), one after another on this runner."
    echo
    echo "| version | measure | mode | values | n | median | max | go test exit |"
    echo "|---|---|---|---|---|---|---|---|"
    for v in new b1 main; do
      case $v in new) name="new ${NEW_BASE:0:8}" ;; b1) name="B1 ${B1:0:8}" ;; main) name="main ${MAIN:0:8}" ;; esac
      [ -f "$LOGS/$v-iso-worklock.log" ] && row "$name" "worklock tap (raw INSERT behind the locker's key)" "alone, -p 1" "$LOGS/$v-iso-worklock.log" "tap took"
      row "$name" "B2: checkin.Record, ctr 101 (declared)" "alone, -p 1" "$LOGS/$v-iso-checkin.log" "record 101 took"
      row "$name" "B2: checkin.Record, ctr 102 (live)" "alone, -p 1" "$LOGS/$v-iso-checkin.log" "record 102 took"
      row "$name" "B2: owner INSERT x2 into transactions (seed)" "alone, -p 1" "$LOGS/$v-iso-checkin.log" "seed took"
    done
    local rounds first last
    rounds=$(ls "$LOGS"/new-load-r*.log 2>/dev/null | wc -l | tr -d ' ')
    if [ "$rounds" -gt 0 ]; then
      cat "$LOGS"/new-load-r*.log > "$LOGS/new-load-all.log"
      cat "$LOGS"/new-load-r*.log.exit | sort -n | tail -1 > "$LOGS/new-load-all.log.exit"
      first=$(cat "$LOGS"/new-load-r*.start | sort -n | head -1)
      last=$(cat "$LOGS"/new-load-r*.start | sort -n | tail -1)
      row "new ${NEW_BASE:0:8}" "worklock tap" "beside make test, all $rounds rounds (from $first s to $last s)" "$LOGS/new-load-all.log" "tap took"
      for f in "$LOGS"/new-load-r*.log; do
        r=${f##*-r}; r=${r%.log}
        if values "$f" "tap took" | awk '$1 > 50 { hit = 1 } END { exit !hit }'; then
          row "new ${NEW_BASE:0:8}" "worklock tap" "round $r only (a value > 50 ms), from $(cat "${f%.log}.start") s" "$f" "tap took"
        fi
      done
    fi
    row "new ${NEW_BASE:0:8}" "worklock tap" "inside make test's own run" "$LOGS/new-load-suite.log" "tap took"
    row "new ${NEW_BASE:0:8}" "B2: checkin.Record, ctr 101" "inside make test's own run" "$LOGS/new-load-suite.log" "record 101 took"
    row "new ${NEW_BASE:0:8}" "B2: checkin.Record, ctr 102" "inside make test's own run" "$LOGS/new-load-suite.log" "record 102 took"
    echo
    echo "make test (background) exit $(cat "$LOGS/new-load-suite.log.exit" 2>/dev/null || echo '?') after $(cat "$LOGS/new-load-suite.secs" 2>/dev/null || echo '?') s. Its failures (no rg, no app.css and the like on this job are expected):"
    echo
    { grep -E '^--- FAIL|^FAIL[[:space:]]' "$LOGS/new-load-suite.log" 2>/dev/null || true; } | head -40 | sed 's/^/    /'
  } | tee -a "$GITHUB_STEP_SUMMARY"
}

cmd=$1
shift
"$cmd" "$@"
