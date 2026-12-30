#!/usr/bin/env bash
# Tappa -- run the goose migrations under PRODUCTION's role layout.
#
#   migrate-prod-roles-check.sh [repro]  `make migrate-prod-roles-check`: the layout as it is, WITHOUT a
#                                        window -- a living reproduction of production's failure. Green
#                                        only when goose stops exactly as the deploy of 91dead3e did:
#                                        version 139, 00140, SQLSTATE 42501. Any other outcome is red --
#                                        goose passing (the reproduction no longer reproduces: the layout
#                                        or the migrations changed, so this step must be re-read), a stop
#                                        at another version, or another error.
#   migrate-prod-roles-check.sh variants `make migrate-prod-roles-variants`: the guard's proof, variant A
#                                        (the deploy's answer, ADR 0021's note of 2026-12-30: ADMIN once, a
#                                        self-opened window per run) with its five checks, a stop midway
#                                        and the negative cases, the deploy's own shape (J), and the ops
#                                        rollback of its ADMIN rows (REVOKE ... CASCADE, window closed and
#                                        left open: what CASCADE takes, what remains); red on any miss
#   migrate-prod-roles-check.sh opsblocks `make migrate-prod-roles-opsblocks`: the ops team's four SQL blocks
#                                        for variant A's one-time step (scripts/ops-a-blocks/, sha256-pinned),
#                                        run as ops will, order 1, 2, 3, 4, 1, on production's state of today;
#                                        red when a block misses its stated expectation
#
# WHY. CI's `make up` makes tappa_owner initdb's bootstrap SUPERUSER (docker-compose.yml POSTGRES_USER,
# scripts/db-init/01-roles.sql's header), so every migration CI runs is run by a superuser. Production
# is not: the deploy of 91dead3e (run 52374008909) applied 00122..00139 and stopped at
# 00140_show_the_operator_every_returned_person.sql:43 with
#   ERROR: must be owner of function op_read_tenant_billing (SQLSTATE 42501)
# A superuser owns everything; the 42501 says production's tappa_owner is not one. 00127's guard
# (rolsuper OR rolbypassrls) passed there, so it is BYPASSRLS. This file builds that layout in its own
# throwaway containers; it never touches `make up`'s database.
#
# THE ASSUMPTION about production, stated once: up to 00117 production migrated as a superuser (the
# old server); from 00118 on tappa_owner is NOSUPERUSER BYPASSRLS (the server it moved to on
# 2026-12-10), on a server shared with other databases. Definer-owned objects keep their owners.
#
# NEEDS: docker, openssl, awk, and GOOSE (the Makefile passes its pinned `go run ...goose@vX`).
set -euo pipefail

: "${GOOSE:?GOOSE is not set: run this through make, which passes the pinned goose of the Makefile}"
MODE="${1:-repro}"
# The stop that production measured (run 52374008909): the last version applied and the file and SQLSTATE
# it stopped on. A reproduction, not a hope: the step is green only while these three hold.
REPRO_REACHED=139
REPRO_FILE=00140_
REPRO_SQLSTATE=42501
IMAGE=postgres:17-alpine
SUPER_UNTIL=117
DEFINERS="tappa_opdefiner tappa_resolver tappa_identitydefiner tappa_feedwriter tappa_holdingdefiner"

say() { echo "prod-roles: $*"; }
die() { echo "prod-roles: FAILED: $*" >&2; exit 1; }
for tool in docker openssl awk; do
  command -v "$tool" >/dev/null 2>&1 || die "'$tool' is not on PATH"
done

NEWEST="$(for f in db/migrations/[0-9]*_*.sql; do b="${f##*/}"; echo "$((10#${b%%_*}))"; done | sort -n | tail -1)"
PENDING="$(for f in db/migrations/[0-9]*_*.sql; do b="${f##*/}"; v=$((10#${b%%_*})); [ "$v" -gt "$SUPER_UNTIL" ] && echo "$v"; done | sort -n | tr '\n' ' ')"
[ -n "$PENDING" ] || die "no migration above $SUPER_UNTIL in db/migrations"

# Per run, so a second checkout or agent on the same machine cannot collide.
RUN="pr$$$(openssl rand -hex 3)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/tappa-prodrole.XXXXXX")"
CONTAINERS=()
cleanup() {
  for c in "${CONTAINERS[@]}"; do docker rm -f -v "$c" >/dev/null 2>&1 || true; done
  rm -rf "$WORK"
}
trap cleanup EXIT
now() { printf '%s' "${EPOCHREALTIME:-$(date +%s)}"; }
secs() { awk -v a="$1" -v b="$2" 'BEGIN { printf "%.3f", b - a }'; }

# C, PORT and OWNER_URL name the current container. Passwords are generated per container and never
# printed: they open a container that lives for this script only.
C=''; PORT=''; OWNER_URL=''
as() { docker exec -i "$C" psql -X -q -v ON_ERROR_STOP=1 -U "$1" -d "${2:-tappa}"; }
ask() { docker exec "$C" psql -X -q -A -t -U postgres -d tappa -c "$1"; }
version() { ask 'SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied' 2>/dev/null || echo 0; }
lasterr() { grep -oE 'ERROR: .*' "$1" | tail -1 | cut -c1-400; }

# base NAME DEMOTE: a fresh container at 00117, migrated by a superuser tappa_owner as CI and the old
# server did; DEMOTE=1 then gives it production's attributes.
base() {
  C="tappa-prodrole-$RUN-$1"; CONTAINERS+=("$C")
  local super_pw owner_pw n=0
  super_pw="$(openssl rand -hex 16)"; owner_pw="$(openssl rand -hex 16)"
  POSTGRES_PASSWORD="$super_pw" docker run -d --name "$C" -p 127.0.0.1::5432 \
    -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD -e POSTGRES_DB=tappa -e TZ=UTC -e PGTZ=UTC \
    "$IMAGE" >/dev/null || die "could not start a container from $IMAGE"
  # TCP, not the socket: the entrypoint's temporary init server answers on the socket only.
  until docker exec "$C" pg_isready -q -h 127.0.0.1 -U postgres -d tappa >/dev/null 2>&1; do
    n=$((n + 1)); [ "$n" -le 120 ] || die "postgres did not accept TCP connections within 120 s"
    sleep 1
  done
  PORT="$(docker port "$C" 5432/tcp | awk -F: 'NR == 1 { print $NF }')"
  case "$PORT" in ''|*[!0-9]*) die "could not read the container's published port (got '$PORT')" ;; esac
  OWNER_URL="postgres://tappa_owner:$owner_pw@127.0.0.1:$PORT/tappa?sslmode=disable"

  # tappa_owner as CI and the old server had it: a superuser that owns the database.
  printf "CREATE ROLE tappa_owner LOGIN SUPERUSER PASSWORD '%s';\nALTER DATABASE tappa OWNER TO tappa_owner;\n" "$owner_pw" \
    | as postgres || die "could not create tappa_owner"
  # The init files as the postgres entrypoint runs them: psql -v ON_ERROR_STOP=1 as POSTGRES_USER,
  # which docker-compose.yml makes tappa_owner. 02-dev-only-password.sh only opens dev logins for
  # tappa_app and tappa_operator; no migration logs in as either, and production has its own.
  for f in scripts/db-init/01-roles.sql scripts/db-init/03-dev-production-default-acl.sql; do
    as tappa_owner <"$f" >/dev/null || die "could not apply $f as tappa_owner"
  done
  # Another database on the same server, as production's is shared: check (v) asks whether a window
  # reaches it. Owned by the bootstrap superuser, nothing granted, PUBLIC keeps its default CONNECT.
  as postgres <<<'CREATE DATABASE otherdb;' >/dev/null || die "could not create otherdb"
  as postgres otherdb <<<'CREATE TABLE other_rows (id int); INSERT INTO other_rows VALUES (1);' >/dev/null \
    || die "could not fill otherdb"

  $GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$SUPER_UNTIL" >"$WORK/$1-super.log" 2>&1 \
    || { cat "$WORK/$1-super.log" >&2; die "goose up-to $SUPER_UNTIL failed as a superuser"; }
  if [ "${2:-1}" = 1 ]; then
    # THE ASSUMPTION ABOUT PRODUCTION (see the header): NOSUPERUSER, BYPASSRLS. Measured, not guessed:
    # 00127's guard (rolsuper OR rolbypassrls) passed there, and 00140's 42501 "must be owner" can
    # only come from a role that is not a superuser.
    as postgres <<<'ALTER ROLE tappa_owner NOSUPERUSER BYPASSRLS;' || die "could not demote tappa_owner"
  fi
  say "[$1] at goose $(version); tappa_owner $(role_state)"
}

role_state() {
  ask "SELECT 'rolsuper=' || o.rolsuper || ' rolbypassrls=' || o.rolbypassrls || ' memberships=' ||
          coalesce((SELECT string_agg(r.rolname || '(admin=' || m.admin_option || ',inherit=' || m.inherit_option ||
                                      ',set=' || m.set_option || ',by=' || pg_get_userbyid(m.grantor) || ')', ' ' ORDER BY r.rolname)
                      FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid WHERE m.member = o.oid), 'none')
         FROM pg_roles o WHERE o.rolname = 'tappa_owner'"
}

# Every owner and ACL a migration can set, outside the system schemas. No OIDs: two containers differ there.
# Extension members are left out here and dumped by ext_members: a trusted extension (btree_gist, 00123)
# created by a non-superuser gives its objects to the bootstrap superuser, by a superuser to that superuser.
NOT_EXT="NOT EXISTS (SELECT 1 FROM pg_depend x WHERE x.objid = %s AND x.deptype = 'e')"
dump_catalog() {
  local nc np nt
  # shellcheck disable=SC2059 # NOT_EXT is the format
  nc="$(printf "$NOT_EXT" c.oid)"; np="$(printf "$NOT_EXT" p.oid)"; nt="$(printf "$NOT_EXT" t.oid)"
  ask "
SELECT 'nsp|' || n.nspname || '|' || pg_get_userbyid(n.nspowner) || '|' || coalesce(n.nspacl::text, '-')
  FROM pg_namespace n WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'rel|' || n.nspname || '.' || c.relname || '|' || c.relkind::text || '|' || pg_get_userbyid(c.relowner) || '|' || coalesce(c.relacl::text, '-')
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema' AND $nc
UNION ALL
SELECT 'col|' || n.nspname || '.' || c.relname || '.' || a.attname || '|' || a.attacl::text
  FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE a.attacl IS NOT NULL AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'proc|' || p.oid::regprocedure::text || '|' || pg_get_userbyid(p.proowner) || '|secdef=' || p.prosecdef || '|' || coalesce(p.proacl::text, '-')
  FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema' AND $np
UNION ALL
SELECT 'type|' || n.nspname || '.' || t.typname || '|' || pg_get_userbyid(t.typowner)
  FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
 WHERE t.typtype IN ('d', 'e', 'r', 'm') AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema' AND $nt
UNION ALL
SELECT 'defacl|' || pg_get_userbyid(d.defaclrole) || '|' || coalesce(n.nspname, '*') || '|' || d.defaclobjtype::text || '|' || d.defaclacl::text
  FROM pg_default_acl d LEFT JOIN pg_namespace n ON n.oid = d.defaclnamespace
UNION ALL
SELECT 'ext|' || e.extname || '|' || pg_get_userbyid(e.extowner) FROM pg_extension e
UNION ALL
SELECT 'evt|' || e.evtname || '|' || pg_get_userbyid(e.evtowner) FROM pg_event_trigger e
UNION ALL
SELECT 'db|' || d.datname || '|' || pg_get_userbyid(d.datdba) || '|' || coalesce(d.datacl::text, '-') FROM pg_database d WHERE d.datname = 'tappa'
ORDER BY 1"
}

# ext_members: the extension members' owners and ACLs, one line each, for check (ii) apart.
ext_members() {
  ask "
SELECT e.extname || '|' || pg_describe_object(d.classid, d.objid, 0) || '|' ||
       coalesce(pg_get_userbyid(coalesce(p.proowner, c.relowner, t.typowner)), '-') || '|' ||
       coalesce(p.proacl::text, c.relacl::text, t.typacl::text, '-')
  FROM pg_depend d JOIN pg_extension e ON e.oid = d.refobjid
  LEFT JOIN pg_proc p ON d.classid = 'pg_proc'::regclass AND p.oid = d.objid
  LEFT JOIN pg_class c ON d.classid = 'pg_class'::regclass AND c.oid = d.objid
  LEFT JOIN pg_type t ON d.classid = 'pg_type'::regclass AND t.oid = d.objid
 WHERE d.deptype = 'e' AND d.refclassid = 'pg_extension'::regclass
ORDER BY 1"
}

# probe WHO: can WHO read the other database's table right now? Check (v).
probe() {
  if docker exec "$C" psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$1" -d otherdb -c 'SELECT count(*) FROM other_rows' >/dev/null 2>"$WORK/probe.err"; then
    echo "yes: $1 read otherdb.other_rows"
  else
    echo "no: $(grep -oE 'ERROR: .*|FATAL: .*' "$WORK/probe.err" | head -1)"
  fi
}

# -------------------------------------------------------------------------------------------- repro --
if [ "$MODE" = repro ]; then
  base repro 1
  rc=0
  $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/goose.log" 2>&1 || rc=$?
  cat "$WORK/goose.log"
  reached="$(version)"
  say "goose reached $reached (newest file: $NEWEST), exit $rc"
  [ "$rc" -ne 0 ] || die "goose up PASSED without a window under production's role layout (version $reached): the reproduction of production's 42501 no longer reproduces -- the layout or the migrations changed; re-read this step and ADR 0021's note of 2026-12-30 before trusting it"
  [ "$reached" -eq "$REPRO_REACHED" ] || die "goose stopped at version $reached, not $REPRO_REACHED as production did: a different failure than the one reproduced -- $(lasterr "$WORK/goose.log")"
  stop="$(grep -E "ERROR ${REPRO_FILE}[^ ]*\.sql" "$WORK/goose.log" | tail -1 || true)"
  [ -n "$stop" ] || die "goose did not stop on ${REPRO_FILE}*.sql: a different failure than the one reproduced -- $(lasterr "$WORK/goose.log")"
  case "$stop" in
    *"(SQLSTATE $REPRO_SQLSTATE)"*) ;;
    *) die "goose stopped on ${REPRO_FILE}*.sql but not with SQLSTATE $REPRO_SQLSTATE: a different failure than the one reproduced -- $(lasterr "$WORK/goose.log")" ;;
  esac
  say "OK: production's failure reproduced -- without a window goose stops at $REPRO_REACHED, on ${REPRO_FILE}*.sql, SQLSTATE $REPRO_SQLSTATE (must be owner); the deploy's answer is variant A's window (make migrate-prod-roles-variants)"
  exit 0
fi
# ---------------------------------------------------------------------------------------- opsblocks --
# The ops team's four SQL blocks for variant A's one-time step (scripts/ops-a-blocks/blok1.sql .. blok4.sql),
# copied byte for byte from the file ops will run and pinned by sha256 below: a changed file runs nothing.
# They are run as ops will run them -- `psql -X -v ON_ERROR_STOP=1 < blokN.sql`, the file on stdin, by the
# bootstrap superuser (the stand-in for ops' admin session) -- in the order 1, 2, 3, 4, 1, on production's
# state as of today: 00117 as a superuser, then NOSUPERUSER BYPASSRLS, goose stopped at 139 on 00140 with
# 42501, no ADMIN row and no window. Each run's output is printed verbatim and checked against the block's
# stated expectation; any miss is red. A failing block is reported, never edited here.
if [ "$MODE" = opsblocks ]; then
  OPS_DIR=scripts/ops-a-blocks
  OPS_PINS="blok1 2d37a26ce7217cce041fb14c66ae9d79c484ccdf1e4b4ac14642b077a5219696
blok2 d92bd45b1f1904f9144f3fd1f1907663aa1405f31072b9e2904a4dd5d3130789
blok3 545d22d3467ce833cffe56a87da8f664df380191da1658105839e47ca2beedc8
blok4 ad73cab1f3e90a300d5f242a658e9dc8b2f48e04a606f1b6a93773fb87fe7ff5"
  sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{ print $1 }'; }
  while read -r b want; do
    got="$(sha "$OPS_DIR/$b.sql")" || die "could not read $OPS_DIR/$b.sql"
    [ "$got" = "$want" ] || die "$OPS_DIR/$b.sql: sha256 $got, pinned $want -- the block is not the one ops will run; nothing was run"
    say "$b.sql sha256 $got (pinned)"
  done <<<"$OPS_PINS"

  base ops 1
  rc=0
  $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/goose.log" 2>&1 || rc=$?
  reached="$(version)"
  stop="$(grep -E "ERROR ${REPRO_FILE}[^ ]*\.sql" "$WORK/goose.log" | tail -1 || true)"
  case "$rc:$reached:$stop" in
    0:*) cat "$WORK/goose.log"; die "goose up passed without a window: this is not production's state" ;;
    *:"$REPRO_REACHED":*"(SQLSTATE $REPRO_SQLSTATE)"*) ;;
    *) cat "$WORK/goose.log"; die "goose stopped at $reached, not at $REPRO_REACHED on ${REPRO_FILE}*.sql with $REPRO_SQLSTATE: not production's state -- $(lasterr "$WORK/goose.log")" ;;
  esac
  say "production's state: goose at $reached, stopped on ${REPRO_FILE}*.sql with SQLSTATE $REPRO_SQLSTATE; tappa_owner $(role_state)"

  # sets FILE: psql's aligned result sets in FILE, one line each: "<rows>\t<row>;<row>...", every cell
  # trimmed and the cells joined by "|". A set is a header, a dashed rule, its rows and the "(n rows)" line.
  sets() {
    awk '
      function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
      function norm(l,   n, a, i, o) { n = split(l, a, "|"); o = trim(a[1]); for (i = 2; i <= n; i++) o = o "|" trim(a[i]); return o }
      inset && /^\([0-9]+ rows?\)$/ { n = $0; gsub(/[^0-9]/, "", n); print n "\t" rows; inset = 0; rows = ""; next }
      inset { rows = rows (rows == "" ? "" : ";") norm($0); next }
      /^-+(\+-+)*$/ { inset = 1; rows = ""; next }
    ' "$1"
  }
  # set_of FILE I: the I-th result set (1-based); set_rows / set_body split it.
  set_of() { sets "$1" | sed -n "${2}p"; }
  last_set() { sets "$1" | tail -n "$2" | head -1; }
  all_rows_match() { # "<rows>\t<body>" N REGEX: exactly N rows, each matching REGEX
    local n body r; n="${1%%$'\t'*}"; body="${1#*$'\t'}"
    [ "$n" = "$2" ] || return 1
    [ "$n" = 0 ] && return 0
    while IFS= read -r r; do printf '%s\n' "$r" | grep -Eq "$3" || return 1; done < <(tr ';' '\n' <<<"$body")
  }
  has_line() { grep -qx "$2" "$1"; }

  OPS_SUMMARY="$WORK/ops-summary"; : >"$OPS_SUMMARY"
  OPS_BAD=0
  # run_block LABEL FILE: run FILE as ops will, print its output verbatim, record exit/WARNING/ERROR.
  run_block() {
    local label=$1 f=$2 out="$WORK/$1.out"
    R_RC=0
    docker exec -i "$C" psql -X -v ON_ERROR_STOP=1 -U postgres -d tappa <"$f" >"$out" 2>&1 || R_RC=$?
    R_OUT="$out"
    R_W="$(grep -c 'WARNING:' "$out" || true)"; R_E="$(grep -c 'ERROR:' "$out" || true)"
    echo "prod-roles: ===== $label: psql -X -v ON_ERROR_STOP=1 < $f -- output (stdout+stderr), verbatim:"
    cat "$out"
    echo "prod-roles: ===== $label: exit $R_RC, WARNING $R_W, ERROR $R_E"
  }
  # verdict LABEL OK REASONS: one PASS/FAIL line and one summary line.
  verdict() {
    if [ "$2" = yes ]; then say "PASS $1"; else say "FAIL $1: $3"; OPS_BAD=1; fi
    printf '%s: exit %s, WARNING %s, ERROR %s, expectation held: %s%s\n' "$1" "$R_RC" "$R_W" "$R_E" "$2" \
      "$([ "$2" = yes ] || printf ' (%s)' "$3")" >>"$OPS_SUMMARY"
  }
  check_blok1() {
    local why='' s1
    s1="$(set_of "$R_OUT" 1)"
    [ "$R_RC" = 0 ] || why="$why exit $R_RC;"
    [ "$R_E" = 0 ] || why="$why $R_E ERROR;"
    all_rows_match "$s1" 1 '^tappa\|(5432)?\|5432\|[^|]*\|(1[6-9]|[2-9][0-9])[0-9]{4}\|f$' \
      || why="$why first row is '${s1#*$'\t'}', not tappa | empty-or-5432 | 5432 | <cluster> | >=160000 | f;"
    all_rows_match "$(set_of "$R_OUT" 2)" 1 '^[^|]+\|t$' || why="$why current_user is not a superuser ($(set_of "$R_OUT" 2));"
    all_rows_match "$(set_of "$R_OUT" 3)" 6 '^tappa_[a-z]+$' || why="$why not the six roles ($(set_of "$R_OUT" 3));"
    all_rows_match "$(set_of "$R_OUT" 4)" 0 '' || why="$why tappa_owner's memberships are not 0 rows ($(set_of "$R_OUT" 4));"
    all_rows_match "$(set_of "$R_OUT" 5)" 0 '' || why="$why CREATE on public is not 0 rows ($(set_of "$R_OUT" 5));"
    all_rows_match "$(set_of "$R_OUT" 6)" 1 '^0$' || why="$why PUBLIC's CREATE count is not 0 ($(set_of "$R_OUT" 6));"
    [ -z "$why" ] && echo yes || echo "no:$why"
  }
  check_blok2() {
    local why=''
    [ "$R_RC" = 0 ] || why="$why exit $R_RC;"; [ "$R_W" = 0 ] || why="$why $R_W WARNING;"; [ "$R_E" = 0 ] || why="$why $R_E ERROR;"
    has_line "$R_OUT" COMMIT || why="$why no COMMIT;"
    all_rows_match "$(last_set "$R_OUT" 1)" 5 '^tappa_[a-z]+\|t\|f\|f$' || why="$why final SELECT is '$(last_set "$R_OUT" 1)', not 5 rows t,f,f;"
    [ -z "$why" ] && echo yes || echo "no:$why"
  }
  check_blok3() {
    local why=''
    [ "$R_RC" = 0 ] || why="$why exit $R_RC;"; [ "$R_W" = 0 ] || why="$why $R_W WARNING;"; [ "$R_E" = 0 ] || why="$why $R_E ERROR;"
    all_rows_match "$(set_of "$R_OUT" 1)" 1 '^tappa\|5432$' || why="$why target is '$(set_of "$R_OUT" 1)';"
    all_rows_match "$(set_of "$R_OUT" 2)" 1 '^tappa_owner$' || why="$why current_user is '$(set_of "$R_OUT" 2)', not tappa_owner;"
    all_rows_match "$(set_of "$R_OUT" 3)" 5 '^tappa_[a-z]+\|t$' || why="$why has_schema_privilege rows are '$(set_of "$R_OUT" 3)', not 5 t;"
    has_line "$R_OUT" ROLLBACK || why="$why no ROLLBACK;"
    all_rows_match "$(set_of "$R_OUT" 4)" 5 '^tappa_[a-z]+\|t\|f\|f$' || why="$why after ROLLBACK '$(set_of "$R_OUT" 4)', not 5 rows t,f,f;"
    all_rows_match "$(set_of "$R_OUT" 5)" 0 '' || why="$why last query '$(set_of "$R_OUT" 5)', not 0 rows;"
    [ -z "$why" ] && echo yes || echo "no:$why"
  }
  check_blok4() {
    local why=''
    [ "$R_RC" = 0 ] || why="$why exit $R_RC;"; [ "$R_E" = 0 ] || why="$why $R_E ERROR;"
    has_line "$R_OUT" COMMIT || why="$why no COMMIT;"
    all_rows_match "$(last_set "$R_OUT" 2)" 0 '' || why="$why memberships '$(last_set "$R_OUT" 2)', not 0 rows;"
    all_rows_match "$(last_set "$R_OUT" 1)" 0 '' || why="$why CREATE on public '$(last_set "$R_OUT" 1)', not 0 rows;"
    [ -z "$why" ] && echo yes || echo "no:$why"
  }
  for step in "1:blok1" "2:blok2" "3:blok3" "4:blok4" "5:blok1"; do
    n="${step%%:*}"; b="${step#*:}"; label="run $n ($b)"
    run_block "run$n-$b" "$OPS_DIR/$b.sql"
    v="$(check_"$b")"
    if [ "$v" = yes ]; then verdict "$label" yes ''; else verdict "$label" no "${v#no:}"; fi
  done

  CLUSTER_NAME="$(set_of "$WORK/run1-blok1.out" 1 | cut -f2 | cut -d'|' -f4)"
  echo
  say "summary (ops format)"
  cat "$OPS_SUMMARY"
  say "cluster_name: '${CLUSTER_NAME}'"
  say "PostgreSQL: $(ask "SELECT split_part(version(), ' on ', 1)")"
  [ "$OPS_BAD" -eq 0 ] || die "a block's expectation above is FAIL"
  say "the four ops blocks hold their stated expectations, in the order 1, 2, 3, 4, 1"
  exit 0
fi
[ "$MODE" = variants ] || die "unknown mode '$MODE' (repro | variants | opsblocks)"

# ----------------------------------------------------------------------------------------- variants --
BAD=0
SUMMARY="$WORK/summary"; : >"$SUMMARY"
guard() { docker exec "$C" sh /tmp/guard.sh "$@"; }
ship_guard() {
  docker cp scripts/migrate-definer-guard.sh "$C:/tmp/guard.sh" >/dev/null
  docker cp db/migrations "$C:/tmp/migrations" >/dev/null
}
# The guard dials as tappa_owner over the socket; the role's attributes, not the auth, are its question.
GUARD_DSN='postgresql:///tappa?user=tappa_owner&host=/var/run/postgresql'

# 1. THE REFERENCE: superuser throughout, as CI migrates. Only this throwaway container; check (ii)'s
# yardstick. The guard must stay silent here.
base ref 0
ship_guard
LIST="$(guard list /tmp/migrations | tr '\n' ' ')"
if guard check "$GUARD_DSN" "$LIST" 2>"$WORK/guard-ref.err"; then
  say "guard, superuser layout at $SUPER_UNTIL: silent (exit 0)"
else
  say "GUARD WRONG: it fired for a superuser: $(cat "$WORK/guard-ref.err")"; BAD=1
fi
$GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/ref.log" 2>&1 || { tail -5 "$WORK/ref.log" >&2; die "the reference did not migrate"; }
[ "$(version)" -eq "$NEWEST" ] || die "the reference stopped at $(version)"
dump_catalog >"$WORK/ref.cat"
ext_members >"$WORK/ref.ext"
say "reference at $(version): $(wc -l <"$WORK/ref.cat") catalog lines"

# 2. GROUND TRUTH, file by file: which pending file fails for a NOSUPERUSER BYPASSRLS tappa_owner when
# everything before it is in place. A failed file is applied by a superuser so the next one can be
# asked; goose runs each file in its own transaction, so the failed attempt left nothing.
base perfile 1
ship_guard
rc=0; guard check "$GUARD_DSN" "$LIST" 2>"$WORK/guard-red.err" || rc=$?
if [ "$rc" -eq 3 ] && [ "$(wc -l <"$WORK/guard-red.err")" -eq 1 ] && [ "$(version)" -eq "$SUPER_UNTIL" ]; then
  say "guard, production layout at $SUPER_UNTIL: fired (exit 3), nothing changed: $(cat "$WORK/guard-red.err")"
else
  say "GUARD WRONG: exit $rc in production's layout, goose at $(version): $(cat "$WORK/guard-red.err")"; BAD=1
fi
NEEDS=''
for v in $PENDING; do
  if ! $GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$v" >"$WORK/pf.log" 2>&1; then
    NEEDS="$NEEDS $v"
    say "  $v needs more than NOSUPERUSER BYPASSRLS: $(lasterr "$WORK/pf.log")"
    as postgres <<<'ALTER ROLE tappa_owner SUPERUSER;'
    $GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$v" >"$WORK/pf.log" 2>&1 || { tail -5 "$WORK/pf.log" >&2; die "$v failed as a superuser too"; }
    as postgres <<<'ALTER ROLE tappa_owner NOSUPERUSER;'
  fi
done
WANT="$(for v in $LIST; do [ "$v" -gt "$SUPER_UNTIL" ] && printf ' %s' "$v"; done)"
say "measured files that need more:$NEEDS"
say "the guard's static list above $SUPER_UNTIL:$WANT"
if [ "$NEEDS" = "$WANT" ]; then say "guard list = measured set (precise)"; else say "GUARD LIST DIFFERS from the measured set"; BAD=1; fi

# 3. VARIANT A (the deploy's path, ADR 0021's note of 2026-12-30): no superuser in any migrating session. A superuser runs OPS_BLOCK once, out of
# band; each run, tappa_owner opens its own window (scripts/migrate-window.sh), runs goose, and a trap closes
# it. 00166 and 00185 admit exactly those two tappa_owner rows and nothing else.
ship_window() { ship_guard; docker cp scripts/migrate-window.sh "$C:/tmp/window.sh" >/dev/null; }
OPS_BLOCK="$(for r in $DEFINERS; do echo "GRANT $r TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;"; done)"
ops_block() { printf '%s\n' "$OPS_BLOCK" | as postgres >/dev/null || die "the ops block failed"; }
ops_unblock() { for r in $DEFINERS; do echo "REVOKE $r FROM tappa_owner;"; done | as postgres >/dev/null || die "the ops revoke failed"; }
FIVE_ADMIN="$(for r in $(printf '%s\n' $DEFINERS | sort); do printf '%s<-tappa_owner(admin=true,inherit=false,set=false,by=postgres) ' "$r"; done)"
FIVE_ADMIN="${FIVE_ADMIN% }"
DEF_IN="$(for r in $DEFINERS; do printf "'%s', " "$r"; done)"; DEF_IN="${DEF_IN%, }"
auth_rows() {
  ask "SELECT coalesce(string_agg(r.rolname || '<-' || u.rolname || '(admin=' || m.admin_option || ',inherit=' || m.inherit_option ||
                                  ',set=' || m.set_option || ',by=' || pg_get_userbyid(m.grantor) || ')', ' ' ORDER BY r.rolname, u.rolname), 'none')
         FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles u ON u.oid = m.member
        WHERE u.rolname = 'tappa_owner' OR r.rolname IN ($DEF_IN) OR u.rolname IN ($DEF_IN)"
}

# window NAME DIR GOOSE_ARGS...: the shape a migrate Job would run -- open, goose, close in a trap that runs
# whatever goose does. The roles come from the guard's static reading of the files still pending.
W_RC=0; W_T0=0; W_T1=0
window() {
  local name=$1 dir=$2 roles members creates; shift 2
  roles="$(guard roles /tmp/migrations "$(version)")"
  members="$(sed -n 's/^member *//p' <<<"$roles")"; creates="$(sed -n 's/^create *//p' <<<"$roles")"
  W_RC=0; W_T0=$(now)
  (
    trap 'docker exec "$C" sh /tmp/window.sh close "$GUARD_DSN" >"$WORK/$name-close.err" 2>&1; echo $? >"$WORK/$name-close.rc"' EXIT
    docker exec "$C" sh /tmp/window.sh open "$GUARD_DSN" "$members" "$creates" || exit 3
    probe tappa_owner >"$WORK/$name-reach"
    $GOOSE -dir "$dir" postgres "$OWNER_URL" "$@" >"$WORK/$name.log" 2>&1
  ) || W_RC=$?
  W_T1=$(now)
  say "[$name] window: member '$members', create '$creates'; goose exit $W_RC; close exit $(cat "$WORK/$name-close.rc") $(cat "$WORK/$name-close.err")"
  [ "$W_RC" -eq 0 ] || say "[$name] goose: $(lasterr "$WORK/$name.log")"
}

# checks WINDOW TITLE WANT_VERSION WANT_AUTH: the five checks of variant A after the window WINDOW; any miss
# sets BAD. A brace group with a redirect, not a pipe: `ok` must be this shell's.
checks() {
  local name=$1 title=$2 want=$3 auth=$4 reached d rows super open crt reach ok=PASS
  reached="$(version)"
  {
    echo "== $title"
    if [ "$reached" -eq "$want" ]; then echo "  (i)   version: PASS ($reached)"; else echo "  (i)   version: FAIL ($reached, want $want)"; ok=FAIL; fi
    if [ "$want" -eq "$NEWEST" ]; then
      dump_catalog >"$WORK/$name.cat"
      d="$(diff "$WORK/ref.cat" "$WORK/$name.cat" | grep -E '^[<>]' || true)"
      if [ -z "$d" ]; then echo "  (ii)  owners and ACLs vs the reference: PASS (0 lines)"
      else echo "  (ii)  owners and ACLs vs the reference: FAIL ($(printf '%s\n' "$d" | wc -l | tr -d ' ') lines)"; printf '%s\n' "$d" | sed -n '1,40s/^/          /p'; ok=FAIL; fi
      # The extension members apart: they may differ from the reference only in their owner, the bootstrap
      # superuser instead of tappa_owner (production's state since 00123 ran there as a non-superuser).
      ext_members >"$WORK/$name.ext"
      local en ed
      en="$(diff "$WORK/ref.ext" "$WORK/$name.ext" | grep -c '^>' || true)"
      # Both sides normalised: plpgsql's members are the bootstrap superuser's in both.
      ed="$(diff <(sed 's/|postgres|/|tappa_owner|/' "$WORK/ref.ext") <(sed 's/|postgres|/|tappa_owner|/' "$WORK/$name.ext") | grep -E '^[<>]' || true)"
      if [ -z "$ed" ]; then echo "  (ii') extension members: PASS ($en of $(wc -l <"$WORK/$name.ext" | tr -d ' ') differ, each only in owner tappa_owner -> postgres)"
      else echo "  (ii') extension members: FAIL (a difference other than the owner)"; printf '%s\n' "$ed" | sed -n '1,20s/^/          /p'; ok=FAIL; fi
    else
      echo "  (ii)  owners and ACLs: not compared (the run stops at $want on purpose)"
    fi
    rows="$(auth_rows)"
    if [ "$rows" = "$auth" ]; then echo "  pg_auth_members: PASS ($rows)"; else echo "  pg_auth_members: FAIL ($rows; want $auth)"; ok=FAIL; fi
    super="$(ask "SELECT rolsuper FROM pg_roles WHERE rolname = 'tappa_owner'")"
    open="$(ask "SELECT count(*) FROM pg_auth_members m WHERE m.member = 'tappa_owner'::regrole AND (m.inherit_option OR m.set_option)")"
    crt="$(ask "SELECT count(*) FROM pg_roles r WHERE r.rolname IN ($DEF_IN) AND has_schema_privilege(r.oid, 'public', 'CREATE')")"
    if [ "$super" = f ] && [ "$open" = 0 ] && [ "$crt" = 0 ]; then echo "  (iii) role state: PASS (rolsuper=f, INHERIT/SET rows 0, definers with CREATE on public 0)"
    else echo "  (iii) role state: FAIL (rolsuper=$super, INHERIT/SET rows $open, definers with CREATE on public $crt)"; ok=FAIL; fi
    echo "  (iv)  window: $(secs "$W_T0" "$W_T1") s"
    reach="$(cat "$WORK/$name-reach" 2>/dev/null || echo 'not probed')"
    case "$reach" in no:*) echo "  (v)   reaches outside tappa: $reach" ;; *) echo "  (v)   reaches outside tappa: FAIL $reach"; ok=FAIL ;; esac
    echo "  => $ok"
  } >"$WORK/$name.rep"
  cat "$WORK/$name.rep"; cat "$WORK/$name.rep" >>"$SUMMARY"
  [ "$ok" = PASS ] || BAD=1
}

# red CASE NAME WANT_VERSION PATTERN: a negative case -- goose must have stopped at WANT_VERSION with 55000 and
# PATTERN in its error.
red() {
  local e; e="$(lasterr "$WORK/$2.log")"
  if [ "$W_RC" -ne 0 ] && [ "$(version)" -eq "$3" ] && grep -q -- "$4" <<<"$e" && grep -q 'SQLSTATE 55000' <<<"$e"; then
    say "PASS: $1 (stopped at $3: $e)" | tee -a "$SUMMARY"
  else
    say "FAIL: $1 (goose exit $W_RC at $(version), want a 55000 stop at $3 naming '$4': $e)" | tee -a "$SUMMARY"; BAD=1
  fi
}

# A: the one-time ops block, then one window to the tip.
base A 1
ship_window
say "[A] the one-time ops block, run by a superuser out of band:"; printf '%s\n' "$OPS_BLOCK" | sed 's/^/    /'
ops_block
window A db/migrations up
checks A "A: ADMIN once, one window to the tip" "$NEWEST" "$FIVE_ADMIN"
# A window left open: the next open refuses it, and close clears it.
docker exec "$C" sh /tmp/window.sh open "$GUARD_DSN" tappa_opdefiner '' || die "could not open a window to leave open"
if docker exec "$C" sh /tmp/window.sh open "$GUARD_DSN" tappa_opdefiner '' 2>"$WORK/left.err"; then
  say "FAIL: window open refuses a window left open (it opened)" | tee -a "$SUMMARY"; BAD=1
else
  say "PASS: window open refuses a window left open ($(cat "$WORK/left.err"))" | tee -a "$SUMMARY"
fi
docker exec "$C" sh /tmp/window.sh close "$GUARD_DSN" || { say "FAIL: close after the leftover"; BAD=1; }

# R. THE OPS ROLLBACK of variant A -- the runbook's ten lines (deploy/README.md, "Migration penceresi"), measured
# here as they are handed to ops: first the five REVOKE ... CASCADE lines, the one-time ADMIN rows taken back with
# CASCADE, run by a superuser as ops would, on A at the tip with its window closed. The only change it may make
# to the catalog is the five ADMIN rows going; anything else CASCADE takes with them is printed and is a FAIL.
# Then the same five lines with a window left open (R2): what remains is recorded, and when CREATE on public
# remains, the runbook's other five lines (REVOKE CREATE ON SCHEMA public) are measured after them.
OPS_ROLLBACK="$(for r in $DEFINERS; do echo "REVOKE $r FROM tappa_owner CASCADE;"; done)"
OPS_CREATE_ADD="$(for r in $DEFINERS; do echo "REVOKE CREATE ON SCHEMA public FROM $r;"; done)"
# The runbook's two verification queries, verbatim; both must return no row.
VERIFY_Q1="SELECT r.rolname FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid WHERE m.member = 'tappa_owner'::regrole AND r.rolname LIKE 'tappa\_%';"
VERIFY_Q2="SELECT n FROM unnest(ARRAY['tappa_opdefiner','tappa_resolver','tappa_identitydefiner','tappa_feedwriter','tappa_holdingdefiner']) AS n WHERE has_schema_privilege(n, 'public', 'CREATE');"
# snapshot: dump_catalog plus the extension members, every pg_auth_members row a tappa_ role is on either side
# of, and the tappa_ roles' attributes -- one line each, so two snapshots compare line by line.
snapshot() {
  dump_catalog
  ext_members | sed 's/^/extm|/'
  ask "SELECT 'auth|' || r.rolname || '<-' || u.rolname || '(admin=' || m.admin_option || ',inherit=' || m.inherit_option ||
              ',set=' || m.set_option || ',by=' || pg_get_userbyid(m.grantor) || ')'
         FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles u ON u.oid = m.member
        WHERE r.rolname LIKE 'tappa\_%' OR u.rolname LIKE 'tappa\_%' ORDER BY 1"
  ask "SELECT 'role|' || rolname || '|super=' || rolsuper || '|bypassrls=' || rolbypassrls || '|login=' || rolcanlogin ||
              '|inherit=' || rolinherit || '|createrole=' || rolcreaterole || '|createdb=' || rolcreatedb
         FROM pg_roles WHERE rolname LIKE 'tappa\_%' ORDER BY 1"
}
# lines TAG TEXT: each line of TEXT in its own psql as the bootstrap superuser, as an ops session would paste
# them; prints exit code and output per line. L_ERR counts the lines that exited non-zero, L_WARN the WARNINGs.
L_ERR=0; L_WARN=0
lines() {
  local tag=$1 l out rc; L_ERR=0; L_WARN=0
  while IFS= read -r l; do
    rc=0; out="$(docker exec "$C" psql -X -v ON_ERROR_STOP=1 -U postgres -d tappa -c "$l" 2>&1 </dev/null)" || rc=$?
    say "[$tag] $l -> exit $rc: $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-300)"
    [ "$rc" -eq 0 ] || L_ERR=$((L_ERR + 1))
    L_WARN=$((L_WARN + $(printf '%s\n' "$out" | grep -c 'WARNING' || true)))
  done <<<"$2"
}
# verify: the two verification queries; V1/V2 their row counts, V1R/V2R their rows.
V1=0; V2=0; V1R=''; V2R=''
verify() {
  V1R="$(ask "$VERIFY_Q1" | tr '\n' ' ')"; V2R="$(ask "$VERIFY_Q2" | tr '\n' ' ')"
  V1="$(wc -w <<<"$V1R" | tr -d ' ')"; V2="$(wc -w <<<"$V2R" | tr -d ' ')"
}
# smoke: the migration role and the app's roles still work -- goose as tappa_owner, a table and two definer
# functions (a resolver's and a holding definer's) as their grantee tappa_app.
smoke() {
  local rc q out
  rc=0; $GOOSE -dir db/migrations postgres "$OWNER_URL" status >"$WORK/smoke-status.log" 2>&1 || rc=$?
  echo "goose status as tappa_owner: exit $rc"
  rc=0; $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/smoke-up.log" 2>&1 || rc=$?
  echo "goose up (nothing pending) as tappa_owner: exit $rc, version $(version)"
  for q in "SELECT count(*) FROM public.tenants" \
           "SELECT count(*) FROM public.resolve_session_by_token_hash('x')" \
           "SELECT count(*) FROM public.holding_group()"; do
    rc=0
    out="$(docker exec "$C" psql -X -q -A -t -v ON_ERROR_STOP=1 -U postgres -d tappa -c 'SET ROLE tappa_app' \
             -c "SELECT set_config('app.tenant_id', '00000000-0000-0000-0000-000000000001', false)" -c "$q" 2>&1)" || rc=$?
    echo "tappa_app: $q -> exit $rc ($(printf '%s' "$out" | tail -1 | cut -c1-200))"
  done
}
smoke_ok() { ! grep -qv 'exit 0' "$1"; }

# R on A: at the tip, window closed, the five ADMIN rows in place.
say "[R] the ops rollback, run by a superuser out of band:"; printf '%s\n' "$OPS_ROLLBACK" | sed 's/^/    /'
smoke >"$WORK/R-smoke-before"
snapshot | LC_ALL=C sort >"$WORK/R-before.snap"
verify; v_before="$V1 and $V2"
lines R "$OPS_ROLLBACK"; r_err=$L_ERR
verify; r_v1=$V1; r_v2=$V2; r_v1r=$V1R; r_v2r=$V2R
snapshot | LC_ALL=C sort >"$WORK/R-after.snap"
for r in $DEFINERS; do echo "auth|$r<-tappa_owner(admin=true,inherit=false,set=false,by=postgres)"; done | LC_ALL=C sort >"$WORK/R-expect"
LC_ALL=C comm -23 "$WORK/R-before.snap" "$WORK/R-after.snap" >"$WORK/R-gone"
LC_ALL=C comm -13 "$WORK/R-before.snap" "$WORK/R-after.snap" >"$WORK/R-new"
LC_ALL=C comm -23 "$WORK/R-gone" "$WORK/R-expect" >"$WORK/R-extra"
LC_ALL=C comm -13 "$WORK/R-gone" "$WORK/R-expect" >"$WORK/R-missing"
lines R-again "$OPS_ROLLBACK"; a_err=$L_ERR; a_warn=$L_WARN
snapshot | LC_ALL=C sort >"$WORK/R-again.snap"
smoke >"$WORK/R-smoke-after"
{
  echo "== R: the ops rollback (REVOKE <role> FROM tappa_owner CASCADE x5) on A at the tip, window closed"
  if [ "$r_err" -eq 0 ]; then echo "  (r1) five revoke lines: PASS (5 of 5 exit 0)"; else echo "  (r1) five revoke lines: FAIL ($r_err exited non-zero)"; fi
  if [ "$r_v1" = 0 ] && [ "$r_v2" = 0 ]; then echo "  (r2) verification queries: PASS (0 and 0 rows; before the revoke $v_before)"
  else echo "  (r2) verification queries: FAIL ($r_v1 rows: '$r_v1r'; $r_v2 rows: '$r_v2r')"; fi
  if [ ! -s "$WORK/R-extra" ] && [ ! -s "$WORK/R-new" ] && [ ! -s "$WORK/R-missing" ]; then
    echo "  (r3) catalog before/after: PASS (only the five ADMIN rows went; $(wc -l <"$WORK/R-before.snap" | tr -d ' ') lines compared)"
  else
    echo "  (r3) catalog before/after: FAIL (gone beyond the five ADMIN rows: $(wc -l <"$WORK/R-extra" | tr -d ' '); new: $(wc -l <"$WORK/R-new" | tr -d ' '); ADMIN rows still there: $(wc -l <"$WORK/R-missing" | tr -d ' '))"
    sed 's/^/          gone: /' "$WORK/R-extra"; sed 's/^/          new:  /' "$WORK/R-new"; sed 's/^/          kept: /' "$WORK/R-missing"
  fi
  if [ "$a_err" -eq 0 ] && cmp -s "$WORK/R-after.snap" "$WORK/R-again.snap"; then
    echo "  (r4) the five lines a second time: INFO idempotent (5 of 5 exit 0, $a_warn WARNING lines, catalog unchanged)"
  else
    echo "  (r4) the five lines a second time: INFO NOT idempotent ($a_err exited non-zero, $a_warn WARNING lines; catalog unchanged: $(cmp -s "$WORK/R-after.snap" "$WORK/R-again.snap" && echo yes || echo no))"
  fi
  if smoke_ok "$WORK/R-smoke-after" && cmp -s "$WORK/R-smoke-before" "$WORK/R-smoke-after"; then
    echo "  (r5) the roles after the rollback: PASS (same as before it)"; sed 's/^/          /' "$WORK/R-smoke-after"
  else
    echo "  (r5) the roles after the rollback: FAIL"; sed 's/^/          before: /' "$WORK/R-smoke-before"; sed 's/^/          after:  /' "$WORK/R-smoke-after"
  fi
} >"$WORK/R.rep"
cat "$WORK/R.rep"; cat "$WORK/R.rep" >>"$SUMMARY"
grep -q '^  (r[1235]) .*: FAIL' "$WORK/R.rep" && BAD=1

# R2: a fresh container to the tip through a closed window, then a window left open -- every definer a member
# and every definer given CREATE on public, the widest a window opens -- and ops runs the five lines without a close.
base R2 1
ship_window
ops_block
window R2 db/migrations up
[ "$(version)" -eq "$NEWEST" ] || die "R2 did not reach the tip"
docker exec "$C" sh /tmp/window.sh open "$GUARD_DSN" "$DEFINERS" "$DEFINERS" || die "could not open the window R2 leaves open"
pub_acl() { ask "SELECT coalesce(nspacl::text, '-') FROM pg_namespace WHERE nspname = 'public'"; }
o_rows="$(auth_rows)"; o_acl="$(pub_acl)"
lines R2 "$OPS_ROLLBACK"; o_err=$L_ERR
verify; o_v1=$V1; o_v2=$V2; o_v1r=$V1R; o_v2r=$V2R
t_rows="$(auth_rows)"; t_acl="$(pub_acl)"
add=''
if [ "$o_v2" != 0 ]; then
  lines R2-add "$OPS_CREATE_ADD"; add_err=$L_ERR
  verify; add_v1=$V1; add_v2=$V2; add_v1r=$V1R; add_v2r=$V2R
  lines R2-add-again "$OPS_CREATE_ADD"; add_again_err=$L_ERR; add_again_warn=$L_WARN
  add=yes
fi
snapshot | LC_ALL=C sort >"$WORK/R2-after.snap"
r2d="$(diff "$WORK/R-after.snap" "$WORK/R2-after.snap" | grep -E '^[<>]' || true)"
{
  echo "== R2: the same five lines with a window left open (all five definers: INHERIT/SET row by tappa_owner, CREATE on public)"
  echo "  (o1) open state: pg_auth_members $o_rows"
  echo "       public's ACL: $o_acl"
  if [ "$o_err" -eq 0 ]; then echo "  (o2) five revoke lines: PASS (5 of 5 exit 0)"; else echo "  (o2) five revoke lines: FAIL ($o_err exited non-zero)"; fi
  echo "  (o3) what remains after the runbook's first five lines: pg_auth_members $t_rows"
  echo "       public's ACL: $t_acl"
  if [ "$o_v1" = 0 ] && [ "$o_v2" = 0 ]; then echo "  (o3) verification queries: INFO complete (0 and 0 rows)"
  else echo "  (o3) verification queries: INFO INCOMPLETE ($o_v1 rows: '$o_v1r'; $o_v2 rows: '$o_v2r')"; fi
  if [ -n "$add" ]; then
    echo "  (o4) the runbook's other five lines (REVOKE CREATE ON SCHEMA public):"; printf '%s\n' "$OPS_CREATE_ADD" | sed 's/^/          /'
    if [ "$add_err" -eq 0 ] && [ "$add_v1" = 0 ] && [ "$add_v2" = 0 ]; then echo "  (o4) all ten lines: PASS (5 of 5 exit 0; verification 0 and 0 rows)"
    else echo "  (o4) all ten lines: FAIL ($add_err exited non-zero; $add_v1 rows: '$add_v1r'; $add_v2 rows: '$add_v2r')"; fi
    echo "  (o5) the other five lines a second time: INFO $add_again_err exited non-zero, $add_again_warn WARNING lines"
  else
    echo "  (o4) the runbook's other five lines: nothing to take (CREATE on public did not remain)"
  fi
  if [ -z "$r2d" ]; then echo "  (o6) catalog after R2 = catalog after R: PASS (0 lines)"
  else echo "  (o6) catalog after R2 = catalog after R: FAIL ($(printf '%s\n' "$r2d" | wc -l | tr -d ' ') lines)"; printf '%s\n' "$r2d" | sed -n '1,40s/^/          /p'; fi
} >"$WORK/R2.rep"
cat "$WORK/R2.rep"; cat "$WORK/R2.rep" >>"$SUMMARY"
grep -q '^  (o[246]) .*: FAIL' "$WORK/R2.rep" && BAD=1

# A, stopped midway: a throwaway file after 00168 (in a copy of the directory only) raises; the trap closes the
# window, the schema stays at 00168, and the next run with the real directory completes.
base M 1
ship_window
ops_block
mkdir "$WORK/midway"; cp db/migrations/*.sql "$WORK/midway/"
printf '%s\n' '-- +goose Up' '-- +goose StatementBegin' "DO \$\$ BEGIN RAISE EXCEPTION 'ci: a stop in the middle of the run'; END \$\$;" \
  '-- +goose StatementEnd' '-- +goose Down' 'SELECT 1;' >"$WORK/midway/00169_ci_stop_in_the_middle.sql"
window M "$WORK/midway" up
checks M "A stopped midway (injected failure after 00168)" 168 "$FIVE_ADMIN"
window M2 db/migrations up
checks M2 "A after the midway stop: the next run" "$NEWEST" "$FIVE_ADMIN"

# Question 1: the ADMIN rows opened and closed by ops around each deploy (two deploys).
base P 1
ship_window
t_ops=$(now); ops_block; window P1 db/migrations up-to 168; ops_unblock; t_ops1=$(now)
say "[P] deploy 1: ops session $(secs "$t_ops" "$t_ops1") s; pg_auth_members after it: $(auth_rows)"
t_ops=$(now); ops_block; window P2 db/migrations up; ops_unblock; t_ops1=$(now)
say "[P] deploy 2: ops session $(secs "$t_ops" "$t_ops1") s"
checks P2 "Q1: ADMIN opened and closed by ops for each deploy (window and goose of deploy 2)" "$NEWEST" none

# Question 2: what the narrowed checks still refuse.
base N1 1; ship_window; ops_block
as postgres <<<'GRANT tappa_opdefiner TO tappa_app;' >/dev/null
window N1 db/migrations up
red "narrowed member check still refuses a real member (00166, tappa_app in tappa_opdefiner)" N1 165 'tappa_opdefiner has members'

base N2 1; ship_window
for r in $DEFINERS; do echo "GRANT $r TO tappa_owner WITH INHERIT TRUE, SET TRUE;"; done | as postgres >/dev/null
W_RC=0; $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/N2.log" 2>&1 || W_RC=$?
red "narrowed member check still refuses a tappa_owner INHERIT/SET row an ops superuser granted (b1)" N2 165 'tappa_opdefiner has members'

base N3 1; ship_window; ops_block
as postgres <<<'GRANT tappa_app TO tappa_opdefiner;' >/dev/null
window N3 db/migrations up
red "narrowed check still refuses tappa_opdefiner being a member of another role (00166)" N3 165 'tappa_opdefiner is a member of another role'

base N4 1; ship_window; ops_block
window N4a db/migrations up-to 184
as postgres <<<'GRANT tappa_opdefiner TO tappa_app;' >/dev/null
window N4 db/migrations up
red "narrowed member check still refuses a real member (00185, tappa_app in tappa_opdefiner)" N4 184 'with no member and a member of nothing'

# J: the deploy's own shape (.github/workflows/deploy.yml, deploy/k8s/30-migrate-job.yaml and
# 31-migrate-window-close-job.yaml). The table is built on THIS host, as deploy.yml builds it on the runner -- the
# runner's awk, not the container's busybox one --, and the Job's three steps run through
# scripts/migrate-window-job.sh with the owner DSN in the environment, over TCP with its password, as the pod does.
# (j1) the table equals the in-container static reading; (j2) the guard stops before the window opens; (j3) open,
# guard, goose, then close as the deploy's `if: always()` step does -- the five checks; (j4) the next deploy with
# nothing pending; (j5) a window left open: the Job's open refuses it, the backup's query (alarm layer b) sees it, the
# close Job closes it and the query sees nothing; (j6) the same for CREATE on public left alone; (j7) a membership in
# an unrelated role is not a window.
norm() { while read -r k rest; do printf '%s %s\n' "$k" "$(printf '%s\n' $rest | sort | tr '\n' ' ')"; done; }
jpass() { say "PASS: $*" | tee -a "$SUMMARY"; }
jfail() { say "FAIL: $*" | tee -a "$SUMMARY"; BAD=1; }
TABLE_HOST="$WORK/definers.table"
sh scripts/migrate-definer-guard.sh table db/migrations >"$TABLE_HOST" || die "the table could not be built on this host"
WINDOW_LEFT_SQL="$(sed -n 's/^WINDOW_LEFT_SQL="\(.*\)"$/\1/p' scripts/pg-backup.sh)"
[ -n "$WINDOW_LEFT_SQL" ] || die "scripts/pg-backup.sh carries no WINDOW_LEFT_SQL=\"...\" line"
base J 1
ship_window
ops_block
docker exec "$C" mkdir -p /tmp/w
for f in migrate-window.sh migrate-definer-guard.sh migrate-window-job.sh; do docker cp "scripts/$f" "$C:/tmp/w/$f" >/dev/null; done
docker cp "$TABLE_HOST" "$C:/tmp/w/definers.table" >/dev/null
J_DSN="${OWNER_URL/@127.0.0.1:$PORT\//@127.0.0.1:5432/}"
job() { TAPPA_MIGRATE_DSN="$J_DSN" docker exec -e TAPPA_MIGRATE_DSN "$C" sh /tmp/w/migrate-window-job.sh "$@"; }
# (j1)
h_list="$(awk '{ printf " %s", $1 }' "$TABLE_HOST")"; c_list="$(guard list /tmp/migrations | awk '{ printf " %s", $1 }')"
if [ -n "$h_list" ] && [ "$h_list" = "$c_list" ]; then jpass "(j1) the host-built table's versions equal the container's list"
else jfail "(j1) the host-built table's versions ($h_list) differ from the container's list ($c_list)"; fi
h_need="$(guard pending "$GUARD_DSN" /tmp/w/definers.table | norm)"; c_need="$(guard roles /tmp/migrations "$(version)" | norm)"
if [ "$h_need" = "$c_need" ]; then jpass "(j1) the table's roles above $(version) equal the container's roles: $(tr '\n' ';' <<<"$h_need")"
else jfail "(j1) the table's roles above $(version) ($(tr '\n' ';' <<<"$h_need")) differ from the container's ($(tr '\n' ';' <<<"$c_need"))"; fi
# (j2)
rc=0; job guard >"$WORK/J-guard0.out" 2>"$WORK/J-guard0.err" || rc=$?
if [ "$rc" -eq 3 ] && [ "$(wc -l <"$WORK/J-guard0.err")" -eq 1 ] && [ "$(version)" -eq "$SUPER_UNTIL" ]; then jpass "(j2) the Job's guard stops before the window opens: $(cat "$WORK/J-guard0.err")"
else jfail "(j2) the Job's guard before the window: exit $rc at $(version): $(cat "$WORK/J-guard0.err")"; fi
# (j3)
W_RC=0; W_T0=$(now)
(
  job open >"$WORK/J-open.out" 2>&1 || exit 3
  probe tappa_owner >"$WORK/J-reach"
  job guard >"$WORK/J-guard.out" 2>&1 || exit 3
  $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/J.log" 2>&1
) || W_RC=$?
j_close=0; job close >"$WORK/J-close.out" 2>&1 || j_close=$?
W_T1=$(now)
say "[J] open: $(cat "$WORK/J-open.out"); guard: $(cat "$WORK/J-guard.out" 2>/dev/null); goose exit $W_RC; close exit $j_close: $(cat "$WORK/J-close.out")"
[ "$W_RC" -eq 0 ] || say "[J] goose: $(lasterr "$WORK/J.log")"
[ "$j_close" -eq 0 ] || jfail "(j3) the close Job's step exited $j_close"
checks J "J: the deploy's shape -- the Job's open and guard, goose, the close step" "$NEWEST" "$FIVE_ADMIN"
# (j4)
rc=0; { job open && job guard && job close; } >"$WORK/J4.out" 2>&1 || rc=$?
if [ "$rc" -eq 0 ] && [ "$(auth_rows)" = "$FIVE_ADMIN" ]; then jpass "(j4) the next deploy with nothing pending: open, guard and close exit 0, only the ADMIN rows remain"
else jfail "(j4) the next deploy with nothing pending: exit $rc, pg_auth_members $(auth_rows): $(tr '\n' ' ' <"$WORK/J4.out")"; fi
# (j5)
docker exec "$C" sh /tmp/w/migrate-window.sh open "$GUARD_DSN" tappa_opdefiner tappa_opdefiner || die "could not leave a window open in J"
left="$(ask "$WINDOW_LEFT_SQL")"
rc=0; job open >"$WORK/J5.out" 2>&1 || rc=$?
if [ "$rc" -eq 3 ]; then jpass "(j5) the Job's open refuses a window left open (alarm layer c): $(cat "$WORK/J5.out")"
else jfail "(j5) the Job's open over a window left open exited $rc: $(cat "$WORK/J5.out")"; fi
if [ "$left" = "create:tappa_opdefiner member:tappa_opdefiner" ]; then jpass "(j5) the backup's query sees the window left open (alarm layer b): '$left'"
else jfail "(j5) the backup's query over a window left open answered '$left'"; fi
rc=0; job close >"$WORK/J5c.out" 2>&1 || rc=$?
after="$(ask "$WINDOW_LEFT_SQL")"
if [ "$rc" -eq 0 ] && [ -z "$after" ] && [ "$(auth_rows)" = "$FIVE_ADMIN" ]; then jpass "(j5) the close Job closes it and the backup's query then answers nothing"
else jfail "(j5) close exit $rc, the backup's query '$after', pg_auth_members $(auth_rows)"; fi
# (j6) the window's other half left behind alone: a definer still holding CREATE on public, no member row.
as postgres <<<'GRANT CREATE ON SCHEMA public TO tappa_resolver;' >/dev/null || die "could not leave CREATE on public in J"
left="$(ask "$WINDOW_LEFT_SQL")"
rc=0; job open >"$WORK/J6.out" 2>&1 || rc=$?
if [ "$rc" -eq 3 ] && grep -q 'CREATE on public' "$WORK/J6.out" && [ "$left" = "create:tappa_resolver" ]; then
  jpass "(j6) a definer's CREATE on public left alone: the Job's open refuses it and the backup's query names it: $(cat "$WORK/J6.out")"
else jfail "(j6) CREATE on public left alone: open exit $rc ($(cat "$WORK/J6.out")), the backup's query '$left'"; fi
rc=0; job close >"$WORK/J6c.out" 2>&1 || rc=$?
after="$(ask "$WINDOW_LEFT_SQL")"
if [ "$rc" -eq 0 ] && [ -z "$after" ]; then jpass "(j6) the close Job takes it back"
else jfail "(j6) close exit $rc, the backup's query '$after'"; fi
# (j7) a membership that is not the window's: tappa_owner holding INHERIT/SET in an unrelated role (pg_monitor) blocks
# neither open nor close, close leaves it alone, and the backup's query does not count it.
as postgres <<<'GRANT pg_monitor TO tappa_owner WITH INHERIT TRUE, SET TRUE;' >/dev/null || die "could not grant pg_monitor in J"
left="$(ask "$WINDOW_LEFT_SQL")"
rc=0; { job open && job guard && job close; } >"$WORK/J7.out" 2>&1 || rc=$?
mon="$(ask "SELECT count(*) FROM pg_auth_members m WHERE m.roleid = 'pg_monitor'::regrole AND m.member = 'tappa_owner'::regrole AND m.inherit_option AND m.set_option")"
if [ "$rc" -eq 0 ] && [ -z "$left" ] && [ "$mon" = 1 ]; then
  jpass "(j7) an INHERIT/SET row in pg_monitor blocks neither open nor close, close keeps it, the backup's query ignores it"
else jfail "(j7) with pg_monitor: open/guard/close exit $rc ($(tr '\n' ' ' <"$WORK/J7.out")), the backup's query '$left', pg_monitor rows $mon"; fi
as postgres <<<'REVOKE pg_monitor FROM tappa_owner;' >/dev/null || die "could not revoke pg_monitor in J"
[ "$(auth_rows)" = "$FIVE_ADMIN" ] || jfail "(j7) after the probe pg_auth_members is $(auth_rows), not the five ADMIN rows"

echo
say "summary"
cat "$SUMMARY"
[ "$BAD" -eq 0 ] || die "a check above is FAIL"
say "variant A passes its five checks, every negative case is refused, the ops rollback took only its ADMIN rows and the deploy's shape (J) holds"
