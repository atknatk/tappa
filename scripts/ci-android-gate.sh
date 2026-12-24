#!/usr/bin/env bash
# ci-android-gate.sh -- does this ci run need the Android JVM tests? (CI efficiency P2, 2026-12-21)
#
# ci.yml's `android` job runs the staff app's (mobile/android) and the relay's (android/) JVM tests.
# Measured over 24 h (2026-12-20/21): 42 android jobs, ~95 job-minutes, and not one push touched
# a file those tests read. This gate lets the job skip its STEPS (never the job: the check still
# reports, green) when nothing they read changed.
#
# WHAT THE TESTS READ is more than their own trees: both pin server files as a contract --
# mobile/android/app/build.gradle.kts's `serverFiles` map ("taptime.*" to "<repo path>": Go
# handlers, templ templates, test/fixtures/appdevice_vectors.json) and the relay's declared test
# inputs (`rootProject.file("../<repo path>")`); the staff app also reads mobile/ios's copy. The
# pin lists are read from the two Gradle files on every run, so a file added to a test's inputs
# is a trigger without editing this script (ContractPinTest holds the relay's list to what it
# reads; the staff app reads only by the properties the map sets).
#
# WHAT IS COMPARED: the branch's whole change since its merge base with the integration branch
# (or main), NOT the push's `before`. A push's run can be cancelled by the next push to the same
# branch (ci.yml's concurrency); comparing with `before` would let a mobile change ride under a
# later docs-only push untested. The merge base also makes a branch's first push and a force-push
# ordinary cases. A pull request compares with its base sha.
#
# FAILS OPEN: any doubt -- the integration branch or main, an unknown event, no merge base, a git
# error, a pin list that reads short -- is run=true. The integration branch and main ALWAYS run
# the full set (the gate before anything reaches main stays whole).
#
# Inputs (env): GATE_INTEGRATION (branch name), GATE_REF (github.ref_name), GATE_EVENT
# (github.event_name), GATE_PR_BASE (the pull request's base sha; empty on push), GATE_HEAD
# (default HEAD). Output: `run=true|false` and a `reason:` line on stdout; `run=...` appended to
# $GITHUB_OUTPUT when set. Exit 0 either way.
set -uo pipefail

integration=${GATE_INTEGRATION:-}
ref=${GATE_REF:-}
event=${GATE_EVENT:-}
pr_base=${GATE_PR_BASE:-}
head=${GATE_HEAD:-HEAD}

say() {
  echo "run=$1"
  echo "reason: $2"
  if [ -n "${GITHUB_OUTPUT:-}" ]; then
    echo "run=$1" >>"$GITHUB_OUTPUT"
  fi
  exit 0
}

[ -n "$integration" ] || say true "no integration branch named"

if [ "$ref" = main ] || [ "$ref" = "$integration" ]; then
  say true "$ref always runs the full set"
fi

case "$event" in
push)
  base=""
  for candidate in "refs/remotes/origin/$integration" refs/remotes/origin/main; do
    if git rev-parse --verify --quiet "$candidate^{commit}" >/dev/null; then
      base=$(git merge-base "$candidate" "$head" 2>/dev/null) && break
      base=""
    fi
  done
  [ -n "$base" ] || say true "no merge base with origin/$integration or origin/main"
  ;;
pull_request)
  [ -n "$pr_base" ] || say true "a pull request without a base sha"
  base=$(git merge-base "$pr_base" "$head" 2>/dev/null) || say true "no merge base with the pull request's base"
  ;;
*)
  say true "event '$event' is not gated"
  ;;
esac

# --no-renames: rename detection lists only a renamed file's NEW path, so a pinned file renamed away (or a
# file moved out of mobile/) would read as an unpinned addition. Without it both sides are listed. -z and
# quotePath=false: a path with a non-ASCII byte is listed as itself, not "\303\274"-quoted (which no pin
# or prefix matches). NULs do not survive $(...), so the list goes through a file.
list=$(mktemp) || say true "mktemp failed"
trap 'rm -f "$list"' EXIT
git -c core.quotePath=false diff --no-renames --name-only -z "$base" "$head" >"$list" ||
  say true "git diff $base failed"

app_pins=$(grep -oE '"taptime\.[A-Za-z0-9_.]+" to "[^"]+"' mobile/android/app/build.gradle.kts 2>/dev/null |
  sed -E 's/.* to "([^"]+)"$/\1/')
relay_pins=$(grep -oE 'rootProject\.file\("\.\./[^"]+"\)' android/app/build.gradle.kts 2>/dev/null |
  sed -E 's/^rootProject\.file\("\.\.\/([^"]+)"\)$/\1/')
# Anti-vacuity: the lists held 18 and 6 entries when this was written. A list that reads shorter
# than a floor means the Gradle file's shape moved under the pattern -- run rather than guess. The
# floor is a backstop only: the test parses both lists on its own and runs the gate on every entry
# (TestCIAndroidGate_EveryPinRunsTheTests), so a pin this pattern misses is a red test, not a skip.
app_n=$(printf '%s\n' "$app_pins" | grep -c .)
relay_n=$(printf '%s\n' "$relay_pins" | grep -c .)
if [ "$app_n" -lt 10 ] || [ "$relay_n" -lt 3 ]; then
  say true "the pin lists read short ($app_n staff app, $relay_n relay)"
fi
pins=$(printf '%s\n%s\n' "$app_pins" "$relay_pins")

# Opened before the loop: a redirection that fails on `done` skips the loop and would fall through
# to run=false.
exec 3<"$list" || say true "cannot read the list"
while IFS= read -r -d '' f <&3; do
  [ -n "$f" ] || continue
  case "$f" in
  android/* | mobile/* | test/fixtures/* | .github/workflows/ci.yml | scripts/ci-android-gate.sh)
    say true "changed: $f"
    ;;
  esac
  # A here-string, NOT `printf '%s\n' "$pins" | grep -qxF`: under pipefail that pipeline was a race.
  # bash writes the printf builtin's output one line per write(2), grep -q exits at its first match,
  # and a printf still writing then dies of SIGPIPE -- the pipeline's status is 141, the `if` read it
  # as no match and a pinned file fell through to run=false (CI 51491852252, result.templ, pin 10 of
  # 24; measured in ubuntu:24.04's bash 5.2 under load, 2026-12-24: 1 in 20000). The shell writes a
  # here-string before grep starts, so nothing is left writing when grep exits early. grep's three
  # answers are read apart: an error is doubt, and doubt runs.
  grep -qxF -- "$f" <<<"$pins"
  case $? in
  0) say true "changed, read by a JVM test: $f" ;;
  1) ;;
  *) say true "could not match $f against the pin lists" ;;
  esac
done

say false "nothing the Android JVM tests read changed since $base"
