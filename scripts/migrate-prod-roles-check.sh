#!/usr/bin/env bash
# Tappa -- run the goose migrations under PRODUCTION's role layout.
#
#   migrate-prod-roles-check.sh [red]    `make migrate-prod-roles-check`: the layout as it is; red while a
#                                        pending migration needs a superuser
#   migrate-prod-roles-check.sh variants `make migrate-prod-roles-variants`: the guard's proof, variant A
#                                        (experiment: ADMIN once, a self-opened window per run) with its
#                                        five checks, a stop midway and the negative cases; red on any miss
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
MODE="${1:-red}"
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

# ---------------------------------------------------------------------------------------------- red --
if [ "$MODE" = red ]; then
  base red 1
  rc=0
  $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/goose.log" 2>&1 || rc=$?
  cat "$WORK/goose.log"
  reached="$(version)"
  say "goose reached $reached (newest file: $NEWEST)"
  [ "$rc" -eq 0 ] || die "goose up exited $rc under production's role layout, at version $reached"
  [ "$reached" -eq "$NEWEST" ] || die "goose up exited 0 but stopped at $reached, not $NEWEST"
  say "OK: every migration applies under production's role layout"
  exit 0
fi
[ "$MODE" = variants ] || die "unknown mode '$MODE' (red | variants)"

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

# 3. VARIANT A (experiment): no superuser in any migrating session. A superuser runs OPS_BLOCK once, out of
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

echo
say "summary"
cat "$SUMMARY"
[ "$BAD" -eq 0 ] || die "a check above is FAIL"
say "variant A passes its five checks and every negative case is refused"
