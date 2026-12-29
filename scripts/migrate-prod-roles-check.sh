#!/usr/bin/env bash
# Tappa -- run the goose migrations under PRODUCTION's role layout (`make migrate-prod-roles-check`).
#
# WHY. CI's `make up` makes tappa_owner initdb's bootstrap SUPERUSER (docker-compose.yml POSTGRES_USER,
# scripts/db-init/01-roles.sql's header), so every migration CI runs is run by a superuser. Production
# is not: the deploy of 91dead3e (run 52374008909) applied 00122..00139 and stopped at
# 00140_show_the_operator_every_returned_person.sql:43 with
#   ERROR: must be owner of function op_read_tenant_billing (SQLSTATE 42501)
# A superuser owns everything; the 42501 says production's tappa_owner is not one. 00127's guard
# (rolsuper OR rolbypassrls) passed there, so it is BYPASSRLS. This file builds that layout and
# migrates in it, in its own throwaway container; it never touches `make up`'s database.
#
# THE ASSUMPTION about production, stated once: up to 00117 production migrated as a superuser (the
# old server); from 00118 on tappa_owner is NOSUPERUSER BYPASSRLS (the server it moved to on
# 2026-12-10). Definer-owned objects created before that keep their definer owners.
#
# NEEDS: docker, openssl, awk, and GOOSE (the Makefile passes its pinned `go run ...goose@vX`).
set -euo pipefail

: "${GOOSE:?GOOSE is not set: run this through make migrate-prod-roles-check, which passes the pinned goose of the Makefile}"
IMAGE=postgres:17-alpine
SUPER_UNTIL=117

say() { echo "prod-roles: $*"; }
die() { echo "prod-roles: FAILED: $*" >&2; exit 1; }
for tool in docker openssl awk; do
  command -v "$tool" >/dev/null 2>&1 || die "'$tool' is not on PATH"
done

# The newest migration on disk, as goose numbers it.
NEWEST="$(ls db/migrations/ | awk -F_ '/^[0-9]+_.*\.sql$/ { v = $1 + 0; if (v > m) m = v } END { print m + 0 }')"
[ "$NEWEST" -gt "$SUPER_UNTIL" ] || die "no migration above $SUPER_UNTIL in db/migrations"

# Per run, so a second checkout or agent on the same machine cannot collide.
RUN="pr$$$(openssl rand -hex 3)"
C="tappa-prodrole-$RUN"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/tappa-prodrole.XXXXXX")"
cleanup() {
  docker rm -f -v "$C" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

# Generated per run and never printed: they open a container that lives for this script only.
SUPER_PW="$(openssl rand -hex 16)"
OWNER_PW="$(openssl rand -hex 16)"

# psql inside the container over its socket (trusted by the image's pg_hba), stdin as the script.
as() { docker exec -i "$C" psql -X -q -v ON_ERROR_STOP=1 -U "$1" -d tappa; }
version() { docker exec "$C" psql -X -q -A -t -U postgres -d tappa -c \
  'SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied' 2>/dev/null || echo 0; }

POSTGRES_PASSWORD="$SUPER_PW" docker run -d --name "$C" -p 127.0.0.1::5432 \
  -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD -e POSTGRES_DB=tappa -e TZ=UTC -e PGTZ=UTC \
  "$IMAGE" >/dev/null || die "could not start a container from $IMAGE"
# TCP, not the socket: the entrypoint's temporary init server answers on the socket only.
n=0
until docker exec "$C" pg_isready -q -h 127.0.0.1 -U postgres -d tappa >/dev/null 2>&1; do
  n=$((n + 1)); [ "$n" -le 120 ] || die "postgres did not accept TCP connections within 120 s"
  sleep 1
done
PORT="$(docker port "$C" 5432/tcp | awk -F: 'NR == 1 { print $NF }')"
case "$PORT" in ''|*[!0-9]*) die "could not read the container's published port (got '$PORT')" ;; esac
OWNER_URL="postgres://tappa_owner:$OWNER_PW@127.0.0.1:$PORT/tappa?sslmode=disable"

# 1. tappa_owner as CI and the old server had it: a superuser that owns the database.
as postgres <<SQL || die "could not create tappa_owner"
CREATE ROLE tappa_owner LOGIN SUPERUSER PASSWORD '$OWNER_PW';
ALTER DATABASE tappa OWNER TO tappa_owner;
SQL

# 2. The init files as the postgres entrypoint runs them: psql -v ON_ERROR_STOP=1 as POSTGRES_USER,
# which docker-compose.yml makes tappa_owner. 02-dev-only-password.sh only opens dev logins for
# tappa_app and tappa_operator; no migration logs in as either, and production has its own.
for f in scripts/db-init/01-roles.sql scripts/db-init/03-dev-production-default-acl.sql; do
  as tappa_owner <"$f" >/dev/null || die "could not apply $f as tappa_owner"
done

# 3. Up to 00117 as a superuser, as production did on the old server.
$GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$SUPER_UNTIL" >"$WORK/goose-super.log" 2>&1 \
  || { cat "$WORK/goose-super.log" >&2; die "goose up-to $SUPER_UNTIL failed as a superuser"; }
say "as a superuser: goose at $(version)"

# 4. THE ASSUMPTION ABOUT PRODUCTION (see the header): NOSUPERUSER, BYPASSRLS. Measured, not guessed:
# 00127's guard (rolsuper OR rolbypassrls) passed there, and 00140's 42501 "must be owner" can only
# come from a role that is not a superuser.
as postgres <<<'ALTER ROLE tappa_owner NOSUPERUSER BYPASSRLS;' || die "could not demote tappa_owner"
say "tappa_owner now: $(docker exec "$C" psql -X -q -A -t -U postgres -d tappa -c \
  "SELECT 'rolsuper=' || rolsuper || ' rolbypassrls=' || rolbypassrls FROM pg_roles WHERE rolname = 'tappa_owner'")"

# 5. The rest, as production runs it.
rc=0
$GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/goose.log" 2>&1 || rc=$?
cat "$WORK/goose.log"
reached="$(version)"
say "goose reached $reached (newest file: $NEWEST)"
[ "$rc" -eq 0 ] || die "goose up exited $rc under production's role layout, at version $reached"
[ "$reached" -eq "$NEWEST" ] || die "goose up exited 0 but stopped at $reached, not $NEWEST"
say "OK: every migration applies under production's role layout"
