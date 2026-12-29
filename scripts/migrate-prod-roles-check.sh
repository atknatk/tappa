#!/usr/bin/env bash
# Tappa -- run the goose migrations under PRODUCTION's role layout.
#
#   migrate-prod-roles-check.sh [red]    `make migrate-prod-roles-check`: the layout as it is; red while a
#                                        pending migration needs a superuser
#   migrate-prod-roles-check.sh variants `make migrate-prod-roles-variants`: the guard's proof and the
#                                        no-superuser fixes, measured; exits non-zero only when the guard
#                                        or the setup is wrong, never because a variant fails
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
dump_catalog() {
  ask "
SELECT 'nsp|' || n.nspname || '|' || pg_get_userbyid(n.nspowner) || '|' || coalesce(n.nspacl::text, '-')
  FROM pg_namespace n WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'rel|' || n.nspname || '.' || c.relname || '|' || c.relkind::text || '|' || pg_get_userbyid(c.relowner) || '|' || coalesce(c.relacl::text, '-')
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'col|' || n.nspname || '.' || c.relname || '.' || a.attname || '|' || a.attacl::text
  FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE a.attacl IS NOT NULL AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'proc|' || p.oid::regprocedure::text || '|' || pg_get_userbyid(p.proowner) || '|secdef=' || p.prosecdef || '|' || coalesce(p.proacl::text, '-')
  FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT 'type|' || n.nspname || '.' || t.typname || '|' || pg_get_userbyid(t.typowner)
  FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
 WHERE t.typtype IN ('d', 'e', 'r', 'm') AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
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

# 3. THE NO-SUPERUSER VARIANTS. Each starts from base N 1 and gets the five checks.
#   (i) full pass  (ii) catalog = reference  (iii) tappa_owner NOSUPERUSER BYPASSRLS, no membership
#   (iv) the window's wall clock  (v) whether the window reaches another database
report() { # NAME T0 T1 REACH
  local name=$1 i ii iii reached d
  reached="$(version)"
  if [ "$reached" -eq "$NEWEST" ]; then i="PASS ($SUPER_UNTIL -> $reached)"; else i="FAIL (stopped at $reached of $NEWEST)"; fi
  dump_catalog >"$WORK/$name.cat"
  d="$(diff "$WORK/ref.cat" "$WORK/$name.cat" | grep -E '^[<>]' || true)"
  if [ -z "$d" ]; then ii="PASS (0 lines)"; else ii="FAIL ($(printf '%s\n' "$d" | wc -l | tr -d ' ') lines)"; fi
  local st; st="$(role_state)"
  case "$st" in "rolsuper=false rolbypassrls=true memberships=none") iii="PASS ($st)" ;; *) iii="FAIL ($st)" ;; esac
  {
    echo "== $name"
    echo "  (i)   full pass: $i"
    echo "  (ii)  ownership and ACLs vs the reference: $ii"
    [ -z "$d" ] || printf '%s\n' "$d" | sed -n '1,40s/^/          /p'
    echo "  (iii) role state: $iii"
    echo "  (iv)  window: $(secs "$2" "$3") s"
    echo "  (v)   reaches outside tappa: $4"
  } | tee -a "$SUMMARY"
}
grant_members() { for r in $DEFINERS; do echo "GRANT $r TO tappa_owner WITH INHERIT TRUE, SET TRUE;"; done; }
revoke_members() { for r in $DEFINERS; do echo "REVOKE $r FROM tappa_owner;"; done; }
grant_create() { for r in $DEFINERS; do echo "GRANT CREATE ON SCHEMA public TO $r;"; done; }
revoke_create() { for r in $DEFINERS; do echo "REVOKE CREATE ON SCHEMA public FROM $r;"; done; }
self_grant() { for r in $DEFINERS; do echo "GRANT $r TO tappa_owner WITH INHERIT TRUE, SET TRUE GRANTED BY tappa_owner;"; done; }
self_revoke() { for r in $DEFINERS; do echo "REVOKE $r FROM tappa_owner GRANTED BY tappa_owner;"; done; }

# apply WHO FN: FN's statements one by one as WHO; a refusal is printed with its error, never fatal --
# which statement a role may run is what the variants measure.
apply() {
  local who=$1 line
  while IFS= read -r line; do
    printf '%s\n' "$line" | as "$who" >/dev/null 2>"$WORK/apply.err" || say "    refused as $who: $line -> $(lasterr "$WORK/apply.err")"
  done < <("$2")
}
# whole NAME: one `goose up`, its stop and error.
whole() {
  if $GOOSE -dir db/migrations postgres "$OWNER_URL" up >"$WORK/$1.log" 2>&1; then
    say "[$1] goose up: exit 0"
  else
    say "[$1] goose up stopped at $(version): $(lasterr "$WORK/$1.log")"
  fi
}
# stepped NAME ON_SQL_FN OFF_SQL_FN ROLE: one file at a time, with the privilege on; a refused file is
# retried with it off (the asserting files want no member). Stops when both refuse.
stepped() {
  local name=$1 on_fn=$2 off_fn=$3 who=$4 state=on e1 offs=''
  for v in $PENDING; do
    [ "$v" -gt "$(version)" ] || continue
    if $GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$v" >"$WORK/st.log" 2>&1; then continue; fi
    e1="$(lasterr "$WORK/st.log")"
    if [ "$state" = on ]; then apply "$who" "$off_fn"; state=off; else apply "$who" "$on_fn"; state=on; fi
    if $GOOSE -dir db/migrations postgres "$OWNER_URL" up-to "$v" >"$WORK/st.log" 2>&1; then
      offs="$offs $v(needed $state)"
    else
      say "[$name] $v refused in both states: on/off first: $e1 | then: $(lasterr "$WORK/st.log")"
      break
    fi
  done
  [ "$state" = off ] || apply "$who" "$off_fn"
  say "[$name] files that needed the other state:${offs:- none}; stopped at $(version)"
}

# (b1) ops grants membership in the definer roles around goose; nothing else.
base b1 1
t0=$(now); apply postgres grant_members; reach="$(probe tappa_owner)"
whole b1
apply postgres revoke_members; t1=$(now)
report "b1: membership window (ops grants and revokes)" "$t0" "$t1" "$reach"

# (b2) b1 plus the one-time ownership fix: the definer roles hold CREATE on public (ALTER ... OWNER TO
# needs the new owner to have CREATE on the schema). Kept after the window: it is the one-time fix.
base b2 1
apply postgres grant_create
t0=$(now); apply postgres grant_members; reach="$(probe tappa_owner)"
whole b2
apply postgres revoke_members; t1=$(now)
report "b2: membership window + definers CREATE on public (kept)" "$t0" "$t1" "$reach"

# (b3) b2, stepped: the membership is revoked around each file that refuses it.
base b3 1
apply postgres grant_create
both_on() { grant_members; }
both_off() { revoke_members; }
t0=$(now); apply postgres grant_members; reach="$(probe tappa_owner)"
stepped b3 both_on both_off postgres
t1=$(now)
report "b3: b2 stepped around the asserting files" "$t0" "$t1" "$reach"

# (b') THE ONE-TIME OPS BLOCK, run once by a superuser out of band: ADMIN on the definer roles, no
# INHERIT, no SET -- tappa_owner holds no privilege of theirs until it grants itself one. After it,
# every migrate Job runs with no superuser: tappa_owner grants itself membership and the definers
# CREATE on public for the window, and revokes both at the end.
OPS_BLOCK="$(for r in $DEFINERS; do echo "GRANT $r TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;"; done)"
self_on() { self_grant; grant_create; }
self_off() { self_revoke; revoke_create; }
for name in bp1 bp2; do
  base "$name" 1
  say "[$name] the one-time ops block:"; printf '%s\n' "$OPS_BLOCK" | sed 's/^/    /'
  printf '%s\n' "$OPS_BLOCK" | as postgres >/dev/null || die "the ops block failed"
  say "[$name] after the ops block, before any window: $(probe tappa_owner)"
  t0=$(now)
  apply tappa_owner self_on
  say "[$name] window open: $(role_state)"
  reach="$(probe tappa_owner)"
  if [ "$name" = bp1 ]; then
    whole bp1
    apply tappa_owner self_off
  else
    stepped bp2 self_on self_off tappa_owner
  fi
  t1=$(now)
  report "$([ "$name" = bp1 ] && echo "b'1: ADMIN once, self-granted window" || echo "b'2: b'1 stepped around the asserting files")" "$t0" "$t1" "$reach"
done

echo
say "summary"
cat "$SUMMARY"
[ "$BAD" -eq 0 ] || die "the guard is wrong (above)"
say "the guard is right; the variants are measured above"
