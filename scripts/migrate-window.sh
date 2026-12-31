#!/bin/sh
# Tappa -- the migration window of variant A (ADR 0021, note of 2026-12-30). Wired into the deploy: the init
# container migrate-window of 30-migrate-job.yaml opens it, 31-migrate-window-close-job.yaml closes it, both
# through scripts/migrate-window-job.sh.
#
# WHY. A NOSUPERUSER tappa_owner cannot change a definer-owned object (42501 must be owner). Variant A:
# a superuser, once and out of band, gives tappa_owner ADMIN on the definer roles with no INHERIT and no
# SET (it holds none of their privileges); for each migration run tappa_owner itself opens a window --
# INHERIT + SET membership in the roles whose objects the pending files touch, CREATE on public for the
# roles they hand an object to -- runs goose, and closes it. Nothing here needs a superuser.
#
#   migrate-window.sh open  DSN "MEMBER ROLES" "CREATE ROLES"
#   migrate-window.sh close DSN
#
# `open` refuses (exit 3, nothing changed) when a window is already open: an INHERIT/SET row of tappa_owner in
# one of the five definer roles, or one of them holding CREATE on public, outside a run means an earlier close
# did not happen. Memberships in other roles (pg_monitor, say) are not the window's and are left alone. `close` takes every window grant back, whatever
# list opened it, and exits 3 unless tappa_owner then holds no INHERIT/SET membership in a definer role
# and no definer role holds CREATE on public. Both are idempotent.
#
# POSIX sh + psql only (postgres:17-alpine, the migrate Job's wait-for-postgres image).
set -eu

DEFINERS='tappa_opdefiner tappa_resolver tappa_identitydefiner tappa_feedwriter tappa_holdingdefiner'
IN="'tappa_opdefiner', 'tappa_resolver', 'tappa_identitydefiner', 'tappa_feedwriter', 'tappa_holdingdefiner'"

q() { psql -X -q -A -t -v ON_ERROR_STOP=1 -d "$1" -c "$2"; }
open_rows() { q "$1" "SELECT coalesce(string_agg(r.rolname, ' ' ORDER BY r.rolname), '') FROM pg_catalog.pg_auth_members m
                       JOIN pg_catalog.pg_roles r ON r.oid = m.roleid
                      WHERE m.member = 'tappa_owner'::pg_catalog.regrole AND r.rolname IN ($IN)
                        AND (m.inherit_option OR m.set_option)"; }
creators() { q "$1" "SELECT coalesce(string_agg(r.rolname, ' ' ORDER BY r.rolname), '') FROM pg_catalog.pg_roles r
                      WHERE r.rolname IN ($IN) AND pg_catalog.has_schema_privilege(r.oid, 'public', 'CREATE')"; }

open() {
  dsn=$1; members=$2; creates=$3
  left=$(open_rows "$dsn") && crt=$(creators "$dsn") \
    || { echo "migrate-window: STOP: could not read the window's state; nothing changed." >&2; exit 3; }
  if [ -n "$left" ]; then
    echo "migrate-window: STOP: tappa_owner already holds INHERIT/SET membership in $left: a window was left open; close it first. Nothing changed." >&2
    exit 3
  fi
  # The window's other half left behind: a definer that can still create in public is as open as a member row.
  if [ -n "$crt" ]; then
    echo "migrate-window: STOP: $crt already holds CREATE on public: a window was left open; close it first. Nothing changed." >&2
    exit 3
  fi
  sql=''
  for r in $members; do sql="$sql GRANT $r TO tappa_owner WITH INHERIT TRUE, SET TRUE GRANTED BY tappa_owner;"; done
  for r in $creates; do sql="$sql GRANT CREATE ON SCHEMA public TO $r;"; done
  [ -n "$sql" ] || exit 0
  # One transaction: a refused grant leaves no half-open window.
  psql -X -q -v ON_ERROR_STOP=1 -1 -d "$dsn" -c "$sql" \
    || { echo "migrate-window: STOP: the window did not open; nothing changed." >&2; exit 3; }
}

close() {
  dsn=$1
  # One statement per transaction, none fatal: a revoke of a grant that is not there is a WARNING, and one
  # refusal must not keep the others from running. The read-back below is the verdict.
  set --
  for r in $DEFINERS; do
    set -- "$@" -c "REVOKE $r FROM tappa_owner GRANTED BY tappa_owner" -c "REVOKE CREATE ON SCHEMA public FROM $r"
  done
  psql -X -q -d "$dsn" "$@" >/dev/null 2>&1 || true
  left=$(open_rows "$dsn") && crt=$(creators "$dsn") \
    || { echo "migrate-window: STOP: could not read the window's state after closing it." >&2; exit 3; }
  if [ -n "$left" ] || [ -n "$crt" ]; then
    echo "migrate-window: STOP: the window is not closed: INHERIT/SET membership in '${left}', CREATE on public for '${crt}'." >&2
    exit 3
  fi
}

case "${1:-}" in
  open)  [ $# -eq 4 ] || { echo "usage: $0 open DSN MEMBERS CREATES" >&2; exit 2; }; open "$2" "$3" "$4" ;;
  close) [ $# -eq 2 ] || { echo "usage: $0 close DSN" >&2; exit 2; }; close "$2" ;;
  *)     echo "usage: $0 open DSN MEMBERS CREATES | close DSN" >&2; exit 2 ;;
esac
