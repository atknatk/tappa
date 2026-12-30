#!/bin/sh
# Tappa -- the migration window of variant A as the deploy runs it (ADR 0021, note of 2026-12-30).
#
#   sh migrate-window-job.sh open    30-migrate-job.yaml's init container `migrate-window`: opens the window for the
#                                    definer-touching migrations still pending (scripts/migrate-window.sh open, whose
#                                    refusal of a window left open is alarm layer c); nothing pending opens nothing
#   sh migrate-window-job.sh guard   30-migrate-job.yaml's init container `definer-guard`, after `open` and before
#                                    goose: exit 3 with one line when the window does not cover what is pending
#                                    (scripts/migrate-definer-guard.sh check-window)
#   sh migrate-window-job.sh close   31-migrate-window-close-job.yaml, run by deploy.yml after every migration Job
#                                    (`if: always()`): takes every window grant back; exit 3 unless it is closed
#
# Every file it reads sits beside it in the tappa-migrate-window ConfigMap that deploy.yml builds from this
# commit: scripts/migrate-window.sh, scripts/migrate-definer-guard.sh and definers.table (`migrate-definer-guard.sh
# table db/migrations`, run on the runner: the pod cannot read db/migrations).
#
# 🔴 THE PASSWORD NEVER BECOMES AN ARGUMENT (CLAUDE.md §4.7). The owner DSN arrives in TAPPA_MIGRATE_DSN (the
# secretKeyRef of 30-migrate-job.yaml's goose container). The two scripts take a DSN argument and hand it
# to psql's -d, so the DSN is split here exactly as 36-db-role-check-job.yaml splits it -- libpq's URI rule: the
# userinfo ends at the FIRST '@' and must hold a ':' -- into the URI without the password (the argument) and the
# password, percent-decoded by awk from stdin, in PGPASSWORD. The DSN variable is unset before any psql runs.
# Nothing here prints the DSN, the password or the URI.
# Exit codes: 64 the DSN could not be split, 65 the database never answered pg_isready, 2 a usage error, otherwise
# the called script's (3 = STOP, nothing changed or the window is not closed).
#
# POSIX sh + awk + psql + pg_isready (postgres:17-alpine). No bashisms.
set -eu

here=$(dirname "$0")
mode=${1:-}
case $mode in
  open|guard|close) ;;
  *) echo "usage: $0 open | guard | close" >&2; exit 2 ;;
esac

dsn=${TAPPA_MIGRATE_DSN:-}
case $dsn in
  postgres://*) scheme=postgres ;;
  postgresql://*) scheme=postgresql ;;
  *) echo "migrate-window: the owner DSN is not a postgres:// URI; nothing was done" >&2; exit 64 ;;
esac
rest=${dsn#*://}
case $rest in
  *@*) ;;
  *) echo "migrate-window: the owner DSN carries no user and password; nothing was done" >&2; exit 64 ;;
esac
userinfo=${rest%%@*}
target=${rest#*@}
case $userinfo in
  */* | *'?'*) echo "migrate-window: the owner DSN's first '@' is not in its userinfo; nothing was done" >&2; exit 64 ;;
  ?*:?*) ;;
  *) echo "migrate-window: the owner DSN carries no user or no password; nothing was done" >&2; exit 64 ;;
esac
case $target in
  *password=*) echo "migrate-window: the owner DSN carries a password parameter; it would be an argument, so nothing was done" >&2; exit 64 ;;
esac
user=${userinfo%%:*}
if ! PGPASSWORD=$(printf '%s' "${userinfo#*:}" | awk '
  BEGIN { h = "0123456789abcdef"; bad = 0 }
  {
    if (NR > 1) bad = 1
    s = $0; o = ""
    while (length(s) > 0 && !bad) {
      c = substr(s, 1, 1)
      if (c != "%") { o = o c; s = substr(s, 2) }
      else if (length(s) < 3) { bad = 1 }
      else {
        a = index(h, tolower(substr(s, 2, 1))); b = index(h, tolower(substr(s, 3, 1)))
        if (a == 0 || b == 0 || (a == 1 && b == 1)) { bad = 1 }
        else { o = o sprintf("%c", (a - 1) * 16 + b - 1); s = substr(s, 4) }
      }
    }
  }
  END { if (bad || NR != 1) exit 1; printf "%s", o }'); then
  echo "migrate-window: the owner DSN's password is not valid percent-encoding; nothing was done" >&2
  exit 64
fi
export PGPASSWORD
conn="$scheme://$user@$target"
unset dsn rest userinfo TAPPA_MIGRATE_DSN

# The close Job has no wait-for-postgres of its own; in the migration Job this answers at once.
tries=0
until pg_isready -d "$conn" -t 3 >/dev/null 2>&1; do
  tries=$((tries + 1))
  if [ "$tries" -ge 20 ]; then
    echo "migrate-window: the database did not answer pg_isready in 20 tries; nothing was done" >&2
    exit 65
  fi
  sleep 2
done

case $mode in
  open)
    roles=$(sh "$here/migrate-definer-guard.sh" pending "$conn" "$here/definers.table")
    members=$(printf '%s\n' "$roles" | sed -n 's/^member *//p')
    creates=$(printf '%s\n' "$roles" | sed -n 's/^create *//p')
    sh "$here/migrate-window.sh" open "$conn" "$members" "$creates"
    echo "migrate-window: open (membership: '${members}', CREATE on public: '${creates}')"
    ;;
  guard)
    sh "$here/migrate-definer-guard.sh" check-window "$conn" "$here/definers.table"
    ;;
  close)
    sh "$here/migrate-window.sh" close "$conn"
    echo "migrate-window: closed (tappa_owner holds no INHERIT/SET membership in a definer role; no definer role holds CREATE on public)"
    ;;
esac
