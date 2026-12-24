#!/bin/sh
# Tappa — prove that a RESTORED database is the database that was backed up, including
# the parts that are not rows. Run at the end of every restore; deploy/README.md's
# restore procedure calls it as its last step and does not consider the restore done
# until this exits 0.
#
#   usage:  PGPASSWORD=<owner pw> TAPPA_APP_PASSWORD=<app pw> \
#           scripts/pg-restore-verify.sh <dump.sql.gz> <dump.manifest>
#
# 🔴 WHY THIS FILE EXISTS: A RESTORE THAT LOADS EVERY ROW CAN STILL LOSE THE THINGS
# THAT MAKE THE ROWS SAFE, AND IT DOES SO SILENTLY. Measured on 2026-08-16 by
# restoring a real 2 118 896-row dump into a database built exactly the way
# deploy/k8s/10-postgres.yaml builds one — psql exit 0, zero lines on stderr, every
# table, every row, every policy, every trigger, every index present — and then
# comparing the privileges:
#
#   source database    45 table-level grants to non-owner roles
#   restored database  76      "        "     "   "     "        (31 EXTRA)
#
# THE MECHANISM, because it is not obvious and it will happen again to anyone who
# restores this schema by hand: scripts/db-init/01-roles.sql used to run ALTER DEFAULT
# PRIVILEGES ... GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO tappa_app at initdb.
# During a restore, every CREATE TABLE therefore grants all four automatically.
# pg_dump then emits the ACL it recorded — but it computes that ACL against
# PostgreSQL's BUILT-IN default (owner only), not against a default-privileges setting
# that exists only in the target, so it never emits the REVOKEs that would take the
# surplus away. The dump is right; the target was not empty of policy.
#
# 🔴 AND THE FIRST VERSION OF THIS COMMENT UNDERSTATED THE DAMAGE. It said "§4.3 is
# not breached, the trigger still refuses" and stopped there. A second audit measured
# further and it is worse than §4.3 — it reaches §4.4 and §4.7:
#
#   Two of the extra 31 are TABLE-LEVEL UPDATE and DELETE on public.tags, and tags has
#   no equivalent second belt: tags_counter_monotonic is BEFORE UPDATE only, and its
#   WHEN clause fires only if the new counter is strictly BELOW the old one — so it
#   never fires on INSERT at all. Run as tappa_app over TCP against a real restored
#   schema, on a plaque that has no transactions yet (transactions_tag_fk is
#   ON DELETE RESTRICT, so only those can be deleted):
#
#     A  ctr before                        5100
#     DELETE FROM tags WHERE uid=...    -> DELETE 1     (privilege came ONLY from the residue)
#     INSERT ... last_ctr 0             -> INSERT 0 1   (trigger cannot fire on INSERT)
#     C  ctr AFTER delete+reinsert         0
#     D  a REPLAYED ctr=7 now advances to  7
#     E  aes_key_ref is now                forged-key-ref
#
#   That is CLAUDE.md §4.4's replay protection reset to zero with a stolen tappa_app
#   credential — the exact threat model scripts/db-init/01-roles.sql names — plus §4.7:
#   a TABLE-level UPDATE overrides the column list, and the dump grants UPDATE on tags
#   for five columns that deliberately exclude aes_key_ref, so the wrapped AES keys
#   become writable. Measured has_column_privilege(tappa_app,tags,aes_key_ref,UPDATE):
#   false at the source, TRUE after a restore under the old default privileges.
#   (The trigger's predicate is quoted in prose rather than verbatim on purpose: it is
#   a counter comparison, scripts/redline-check.sh's R4 matches that shape line-locally
#   in scripts/, and a WARN nobody can act on is a WARN everybody learns to skip. Read
#   the real thing with `pg_get_triggerdef`.)
#
# ⚠️ THE PRODUCT STILL DID NOT VISIBLY BREAK, WHICH IS EXACTLY WHY THIS NEEDS A
# MACHINE. On public.transactions the UPDATE was still refused — by the
# transactions_no_mutation TRIGGER instead of by the privilege — so a human spot-check
# "can I tamper with a row? no" passes on a database that has lost a belt on one table
# and lost replay protection outright on another. The difference is only visible in
# the ERROR CODE, and this script asserts on the error code:
#   correct restore  ERROR: permission denied for table transactions        (42501)
#   damaged restore  ERROR: append-only table transactions: UPDATE is forbidden (P0001)
# Both are errors. Only one of them means the privilege is still gone.
#
# ✅ THE SEVERE HALF IS NOW CLOSED STRUCTURALLY, NOT BY INSTRUCTION.
# scripts/db-init/01-roles.sql's default privileges were narrowed to SELECT, INSERT
# (its own comment carries the measurement: the ONLY difference across a full fresh
# install with real goose is on goose_db_version, and `go test -race ./...` is green).
# The same replay chain against a database built that way stops at the first step:
# "ERROR: permission denied for table tags". What narrowing does NOT do is reach zero:
# a restore into a freshly-initialised pod still ends up with 5 extra table grants
# (SELECT/INSERT that the source withholds, including table-level SELECT on
# legal_documents, which overrides ITS column list). Narrowed init + the runbook's
# suspend step measures exactly 45/0/0. So both belts are kept, and this script is
# what makes either of them a fact rather than an instruction someone followed.
#
# POSIX sh: it has to run in postgres:17-alpine as well as on an operator's laptop.
set -eu

DUMP="${1:-}"
MANIFEST="${2:-}"
PGHOST="${PGHOST:-tappa-postgres}"
PGPORT="${PGPORT:-5432}"
PGUSER="${PGUSER:-tappa_owner}"
PGDATABASE="${PGDATABASE:-tappa}"
export PGHOST PGPORT PGUSER PGDATABASE

TMP="${TMPDIR:-/tmp}/pg-restore-verify.$$"
mkdir -p "$TMP"
trap 'rm -rf "$TMP"' EXIT INT TERM

fails=0
bad()  { echo "  FAIL  $*" >&2; fails=$((fails + 1)); }
ok()   { echo "  ok    $*"; }
note() { echo "  --    $*"; }
die()  { echo "pg-restore-verify: $*" >&2; exit 2; }

[ -n "$DUMP" ] && [ -n "$MANIFEST" ] \
  || die "usage: PGPASSWORD=<owner> TAPPA_APP_PASSWORD=<app> $0 <dump.sql.gz> <dump.manifest>"
[ -f "$DUMP" ]     || die "dump file '$DUMP' does not exist"
[ -f "$MANIFEST" ] || die "manifest '$MANIFEST' does not exist"
: "${PGPASSWORD:?PGPASSWORD (the tappa_owner password) is not set}"

# 🔴 THE APPLICATION PASSWORD IS MANDATORY AND THE REFUSAL IS DELIBERATE. The only
# probe that proves tenant isolation is one that connects the way the application
# connects: a TCP session authenticated as tappa_app. A superuser session with
# `SET ROLE tappa_app` gives the SAME row counts — measured here, 0 rows without the
# GUC — so it is a fair RLS probe, but it exercises neither pg_hba nor the credential,
# and this repository has already been burned once by a measurement taken over a
# loopback socket that libpq trusted. Weaker evidence presented as proof is worse than
# a refusal.
: "${TAPPA_APP_PASSWORD:?TAPPA_APP_PASSWORD is not set. The tenant-isolation probe must authenticate as tappa_app over TCP; a SET ROLE probe from the owner session reports the same row counts but tests neither pg_hba nor the credential, so it is not accepted here.}"

OWNER_PSQL="psql -X -q -A -t -v ON_ERROR_STOP=1"

echo "pg-restore-verify: $PGUSER@$PGHOST:$PGPORT/$PGDATABASE against $(basename "$DUMP")"

# =================================================================================
# 1. THE ARCHIVE ITSELF
# =================================================================================
m() { awk -v k="$1" '$1 == k { print $2; exit }' "$MANIFEST"; }
M_SHA="$(m sha256)"; M_FILE="$(m file)"; M_TABLES="$(m tables)"; M_POLICIES="$(m policies)"
M_FORCE="$(m rls_force)"; M_GOOSE="$(m goose_version)"; M_ROWS="$(m rows_total_dump)"
M_STARTED="$(m started_at)"
[ -n "$M_SHA" ] || die "manifest '$MANIFEST' has no sha256 line; it is not a tappa backup manifest"

case "$DUMP" in
  *.gz)
    gzip -t "$DUMP" || bad "gzip integrity check failed: the archive is corrupt"
    have="$(sha256sum "$DUMP" | awk '{print $1}')"
    ;;
  *) have="$(sha256sum "$DUMP" | awk '{print $1}')" ;;
esac
if [ "$have" = "$M_SHA" ]; then ok "sha256 matches the manifest"
else bad "sha256 mismatch: manifest says $M_SHA, file is $have (manifest is for $M_FILE)"; fi
note "backup instant (what this database has been rewound to): $M_STARTED"

# =================================================================================
# 2. THE CATALOG — shape, not just rows
# =================================================================================
cat_line="$($OWNER_PSQL -c "SELECT concat_ws(' ',
  (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r'),
  (SELECT count(*) FROM pg_policies WHERE schemaname='public'),
  (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r' AND c.relforcerowsecurity),
  (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r' AND c.relrowsecurity),
  (SELECT coalesce(max(version_id)::text,'none') FROM goose_db_version));")" \
  || die "cannot query $PGDATABASE as $PGUSER"
set -- $cat_line
db_tables="$1"; db_policies="$2"; db_force="$3"; db_enable="$4"; db_goose="$5"

[ "$db_tables"   = "$M_TABLES"   ] && ok "tables: $db_tables"                 || bad "tables: manifest $M_TABLES, database $db_tables"
[ "$db_policies" = "$M_POLICIES" ] && ok "row-level-security policies: $db_policies" || bad "policies: manifest $M_POLICIES, database $db_policies"
[ "$db_force"    = "$M_FORCE"    ] && ok "tables with FORCE ROW LEVEL SECURITY: $db_force" || bad "FORCE RLS: manifest $M_FORCE, database $db_force"
[ "$db_enable"   = "$db_force"   ] && ok "every FORCE table also has RLS enabled"  || bad "$db_enable tables have RLS enabled but $db_force have it FORCEd; §6 requires both"
[ "$db_goose"    = "$M_GOOSE"    ] && ok "goose schema version: $db_goose"     || bad "goose version: manifest $M_GOOSE, database $db_goose"

# Row counts, per table, exact. A restore is deterministic — unlike the backup, which
# races a live database — so anything other than equality here is a real difference.
countq="$($OWNER_PSQL -c "SELECT string_agg(format('SELECT %L AS t, count(*) AS n FROM public.%I', c.relname, c.relname), ' UNION ALL ') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r';")"
if [ -n "$countq" ]; then
  $OWNER_PSQL -F' ' -c "$countq" > "$TMP/db.counts"
else
  : > "$TMP/db.counts"
fi
awk '/^table /{print $2, $3}' "$MANIFEST" | sort > "$TMP/want.counts"
sort "$TMP/db.counts" > "$TMP/have.counts"
if cmp -s "$TMP/want.counts" "$TMP/have.counts"; then
  ok "row counts: all $db_tables tables match the manifest ($M_ROWS rows)"
else
  bad "row counts differ from the manifest:"
  diff "$TMP/want.counts" "$TMP/have.counts" | sed 's/^/        /' >&2 || true
fi

# =================================================================================
# 3. PRIVILEGES — the check that catches the ALTER DEFAULT PRIVILEGES residue
#
# EXPECTED comes from the dump, so the reference is the artifact being restored and
# not a list written by hand that would go stale with the next migration.
#
# 🔴 BOTH LEVELS ARE COMPARED, AND THE COLUMN LEVEL IS THE ONE THAT MATTERS MOST.
# An earlier version of this file skipped every parenthesised grant with the excuse
# that ALTER DEFAULT PRIVILEGES cannot create column grants. That is true about the
# MECHANISM and wrong about the EFFECT, and the audit that caught it counted the
# cost: of 91 `ON TABLE` GRANT lines in a real dump, 73 are column-level and were
# being ignored — including the only thing that keeps tappa_app away from a wrapped
# AES key. The dump grants UPDATE on tags for exactly five columns (location_id,
# last_ctr, status, retired_at, replaced_by) and `aes_key_ref` is deliberately not
# among them; a TABLE-level UPDATE overrides that restriction entirely, so a residue
# that adds table-level UPDATE makes aes_key_ref writable while every column-level
# check still looks correct.
#
# HOW THE TWO ARE MADE COMPARABLE: information_schema.column_privileges expands
# table-level grants into one row per column, so the expected set is built the same
# way — the dump's column grants, PLUS its table grants multiplied across that
# table's columns. Measured line shapes in a real dump: 18 table-level (explicit
# comma lists, zero `GRANT ALL ON TABLE`, zero WITH GRANT OPTION) and 73
# column-level, one column and one privilege per parenthesis. Each comma-separated
# token is classified on its own, so a mixed `GRANT SELECT,UPDATE(x)` would still be
# split correctly even though this schema does not currently produce one.
#
# ACTUAL excludes each table's OWNER, derived per table from pg_tables rather than
# assumed to be one name — the owner's privileges are implicit and pg_dump never
# emits GRANTs for them, so including them would report every table as "missing".
# =================================================================================
extract() {
  awk '
    /^GRANT .* ON TABLE public\./ {
      line = $0; sub(/;[ \t]*$/, "", line)
      i = index(line, " ON TABLE public.")
      privs = substr(line, 7, i - 7)
      rest  = substr(line, i + 17)
      j = index(rest, " TO ")
      tbl  = substr(rest, 1, j - 1)
      role = substr(rest, j + 4)
      gsub(/"/, "", tbl); gsub(/"/, "", role)
      n = split(privs, p, /,/)
      for (k = 1; k <= n; k++) {
        tok = p[k]; gsub(/^[ \t]+|[ \t]+$/, "", tok)
        if (tok == "") continue
        o = index(tok, "(")
        if (o == 0) { print "T", tbl, role, tok }
        else {
          priv = substr(tok, 1, o - 1)
          col  = substr(tok, o + 1, length(tok) - o - 1)
          gsub(/[ \t"]/, "", col); gsub(/[ \t]/, "", priv)
          print "C", tbl, role, col, priv
        }
      }
    }'
}
case "$DUMP" in
  *.gz) gzip -dc "$DUMP" | extract > "$TMP/all.grants" ;;
  *)    extract < "$DUMP"          > "$TMP/all.grants" ;;
esac
awk '$1=="T"{print $2, $3, $4}' "$TMP/all.grants" | sort -u > "$TMP/want.grants"
awk '$1=="C"{print $2, $3, $4, $5}' "$TMP/all.grants" | sort -u > "$TMP/want.colgrants.direct"

# 🔴 NOT `psql ... | sort -u > file`. On the left of a pipe `set -eu` is blind, so a
# psql that died would leave an EMPTY file and `comm` would then report every single
# grant the dump declares as "MISSING" — a confident, wrong, alarming diagnosis
# produced by a connection blip. Each query lands in a file whose status is checked,
# and sorting is a separate step.
psql_to() { # target-file, sql
  _t="$1"; shift
  $OWNER_PSQL -F' ' -c "$1" > "$_t.raw" || die "a catalog query failed against $PGDATABASE; nothing below can be trusted, so no verdict is issued"
  sort -u "$_t.raw" > "$_t"
}
psql_to "$TMP/have.grants" "SELECT g.table_name, g.grantee, g.privilege_type
  FROM information_schema.role_table_grants g
  JOIN pg_tables t ON t.schemaname = 'public' AND t.tablename = g.table_name
  WHERE g.table_schema = 'public' AND g.grantee <> t.tableowner AND g.grantee <> 'PUBLIC';"
psql_to "$TMP/columns" "SELECT table_name, column_name FROM information_schema.columns
  WHERE table_schema = 'public';"
# 🔴 THE SECOND ARM IS THE SYSTEM COLUMNS (T214). information_schema.column_privileges reads
# attnum > 0, and 00074 and 00078 grant SELECT (xmin) to tappa_identitydefiner, which pg_dump
# carries: without this arm every restore from goose 74 on reported those grants MISSING with
# the privilege in place, and a tool that cries on a correct database is one an operator learns
# to skip. Read from pg_attribute, so the grant is still compared rather than filtered out of
# the expected set: a lost one is `-`, one the dump does not have is `+`.
psql_to "$TMP/have.colgrants" "SELECT g.table_name, g.grantee, g.column_name, g.privilege_type
  FROM information_schema.column_privileges g
  JOIN pg_tables t ON t.schemaname = 'public' AND t.tablename = g.table_name
  WHERE g.table_schema = 'public' AND g.grantee <> t.tableowner AND g.grantee <> 'PUBLIC'
  UNION ALL
  SELECT c.relname, r.rolname, a.attname, x.privilege_type
  FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  CROSS JOIN LATERAL aclexplode(a.attacl) x
  JOIN pg_roles r ON r.oid = x.grantee
  WHERE n.nspname = 'public' AND a.attnum < 0 AND r.oid <> c.relowner;"

# Expand the dump's TABLE grants across that table's columns, then union with the
# dump's own column grants — the same shape information_schema reports.
#
# 🔴 ONLY THE COLUMN-GRANTABLE PRIVILEGES ARE EXPANDED, AND THIS FILTER IS A
# CORRECTION, NOT A PRECAUTION. The first version expanded all of them and produced
# 39 "column privileges the dump declares are MISSING" against a database that was
# byte-for-byte correct — because SQL has no column-level DELETE. Measured on this
# schema: information_schema.column_privileges only ever reports INSERT, REFERENCES,
# SELECT and UPDATE, while role_table_grants also carries DELETE, TRIGGER and
# TRUNCATE. A detector that cries about 39 impossible rows on a healthy restore is a
# detector an operator learns to skip, which is worse than not having one.
awk 'NR==FNR { cols[$1] = cols[$1] " " $2; next }
     $3 != "SELECT" && $3 != "INSERT" && $3 != "UPDATE" && $3 != "REFERENCES" { next }
     { n = split(cols[$1], c, " "); for (i = 1; i <= n; i++) if (c[i] != "") print $1, $2, c[i], $3 }' \
  "$TMP/columns" "$TMP/want.grants" > "$TMP/want.colgrants.expanded"
cat "$TMP/want.colgrants.direct" "$TMP/want.colgrants.expanded" | sort -u > "$TMP/want.colgrants"

report_grants() { # $1=label $2=want $3=have $4=marker-noun
  _extra="$(comm -13 "$2" "$3" | awk 'NF{n++} END{print n+0}')"
  _missing="$(comm -23 "$2" "$3" | awk 'NF{n++} END{print n+0}')"
  _want="$(awk 'NF{n++} END{print n+0}' "$2")"
  if [ "$_extra" -eq 0 ] && [ "$_missing" -eq 0 ]; then
    ok "$1: $_want grants, exactly the set the dump declares"
  else
    [ "$_extra" -eq 0 ] || {
      bad "$_extra $1 exist that the dump does NOT grant — this is the ALTER DEFAULT PRIVILEGES residue, and it is a privilege ESCALATION:"
      comm -13 "$2" "$3" | head -40 | sed 's/^/        + /' >&2
      [ "$_extra" -le 40 ] || echo "        ... and $(( _extra - 40 )) more" >&2
    }
    [ "$_missing" -eq 0 ] || {
      bad "$_missing $1 the dump declares are MISSING — the application will get 'permission denied':"
      comm -23 "$2" "$3" | head -40 | sed 's/^/        - /' >&2
      [ "$_missing" -le 40 ] || echo "        ... and $(( _missing - 40 )) more" >&2
    }
  fi
}
report_grants "table privileges"  "$TMP/want.grants"    "$TMP/have.grants"
report_grants "column privileges" "$TMP/want.colgrants" "$TMP/have.colgrants"

# =================================================================================
# 3b. SECURITY DEFINER AND THE ROLES BEHIND IT (T45) — the platform operator's op_*
#     functions are CLAUDE.md §4.5's one sanctioned way across the tenant boundary,
#     and what makes them bounded is NOT in any row or table grant: the owner
#     (tappa_opdefiner, not a superuser), search_path = pg_catalog, pg_temp, EXECUTE
#     to tappa_operator only, and the attributes and memberships of those roles.
#     Before this section, a restored goose-34 schema with any one of eight such
#     states — op_touch_session owned by the superuser, its search_path reset, EXECUTE
#     to PUBLIC, EXECUTE to tappa_app, SECURITY DEFINER dropped, tappa_operator
#     BYPASSRLS, tappa_opdefiner SUPERUSER, tappa_opdefiner a member of tappa_owner —
#     got an exit-0 PASS from this script, eight times out of eight (measured).
#
#     EXPECTED is the source catalog as scripts/pg-backup.sh read it (manifest
#     `function`/`role` lines); ACTUAL is the same two queries here. A difference in
#     either direction fails — the reference is the database that was backed up, not
#     a list in this file.
#     ⚠️ Login is not compared (a fresh-pod restore re-creates tappa_operator NOLOGIN by
#     design — deploy/README.md "Geri yüklemeden sonra (B YOLU, taze küme)").
# =================================================================================
# >>> T45 INVENTORY (byte-identical in pg-backup.sh and pg-restore-verify.sh) >>>
# Every function in public that is not an extension's: owner, SECURITY DEFINER,
# its SET clauses (search_path), and its EFFECTIVE ACL — a NULL proacl is spelled out
# with acldefault() so "default" and "explicitly equal to default" compare equal.
# The ACL entries are ordered COLLATE "C": source and restore target may sit on servers
# with different default collations (glibc or a managed service vs this musl image),
# and a locale that weighs '=' and '/' differently would order them differently.
# The quotes are ESCAPED because this SQL lives in a double-quoted shell string: written
# bare, the shell ate them and psql said 'collation "c" for encoding "UTF8" does not
# exist' (measured), which stopped the whole backup.
INV_FUNCTIONS_SQL="SELECT format('function %s(%s) owner=%s secdef=%s config=%s acl=%s',
    p.proname, pg_get_function_identity_arguments(p.oid), pg_get_userbyid(p.proowner), p.prosecdef,
    coalesce(array_to_string(p.proconfig, ';'), '-'),
    (SELECT string_agg(a::text, ',' ORDER BY a::text COLLATE \"C\") FROM unnest(coalesce(p.proacl, acldefault('f', p.proowner))) AS a))
  FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
 WHERE n.nspname = 'public'
   AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e');"
# Every role that owns, or is granted, something in public — derived, not listed. Login
# is deliberately NOT compared: a fresh-pod restore (B YOLU) re-creates tappa_operator
# NOLOGIN by design, and tappa_app gets LOGIN from 02-app-password.sh.
INV_ROLES_SQL="WITH r(oid) AS (
    SELECT c.relowner FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'
    UNION SELECT (aclexplode(c.relacl)).grantee FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'
    UNION SELECT (aclexplode(a.attacl)).grantee FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'
    UNION SELECT p.proowner FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public'
    UNION SELECT (aclexplode(p.proacl)).grantee FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public'
    UNION SELECT n.nspowner FROM pg_namespace n WHERE n.nspname = 'public'
    UNION SELECT (aclexplode(n.nspacl)).grantee FROM pg_namespace n WHERE n.nspname = 'public')
  SELECT format('role %s super=%s bypassrls=%s createrole=%s createdb=%s replication=%s inherit=%s member_of=%s members=%s',
    o.rolname, o.rolsuper, o.rolbypassrls, o.rolcreaterole, o.rolcreatedb, o.rolreplication, o.rolinherit,
    coalesce((SELECT string_agg(g.rolname, ',' ORDER BY g.rolname) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid WHERE m.member = o.oid), '-'),
    coalesce((SELECT string_agg(g.rolname, ',' ORDER BY g.rolname) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.member WHERE m.roleid = o.oid), '-'))
  FROM pg_roles o WHERE o.oid IN (SELECT oid FROM r);"
# <<< T45 INVENTORY <<<
# LC_ALL=C on BOTH sides: the manifest was sorted by nothing and this machine's locale
# is not the backup pod's, so the order has to be decided here, the same way twice.
inventory() { # label, manifest-prefix, sql
  _l="$1"; _p="$2"
  awk -v p="$_p" 'index($0, p " ") == 1' "$MANIFEST" | LC_ALL=C sort > "$TMP/want.$_p"
  $OWNER_PSQL -c "$3" > "$TMP/have.$_p.raw" \
    || die "the $_l inventory query failed against $PGDATABASE; no verdict is issued"
  LC_ALL=C sort "$TMP/have.$_p.raw" > "$TMP/have.$_p"
  _n="$(awk 'NF{n++} END{print n+0}' "$TMP/want.$_p")"
  if [ "$_n" -eq 0 ]; then
    bad "the manifest carries no '$_p' lines, so the $_l could NOT be compared. It was written by a scripts/pg-backup.sh older than T45; take a new backup (operator step 9(c)) rather than trusting this restore's $_l unchecked."
  elif cmp -s "$TMP/want.$_p" "$TMP/have.$_p"; then
    ok "$_l: all $_n identical to the source ($4)"
  else
    bad "$_l differ from the source — $5:"
    # comm and not diff: busybox diff (this image's) speaks only unified format.
    LC_ALL=C comm -23 "$TMP/want.$_p" "$TMP/have.$_p" | head -20 | sed 's/^/        source  /' >&2
    LC_ALL=C comm -13 "$TMP/want.$_p" "$TMP/have.$_p" | head -20 | sed 's/^/        restore /' >&2
  fi
}
inventory "functions" "function" "$INV_FUNCTIONS_SQL" \
  "owner, SECURITY DEFINER, search_path and EXECUTE" \
  "a SECURITY DEFINER function runs as its OWNER, so one owned by the superuser runs every caller's statement as superuser, a lost search_path lets a caller's objects shadow pg_catalog's, and EXECUTE to PUBLIC or tappa_app hands the operator's tenant-crossing door to every tenant session"
inventory "roles" "role" "$INV_ROLES_SQL" \
  "superuser, BYPASSRLS, CREATEROLE, CREATEDB, REPLICATION, INHERIT and memberships" \
  "roles are cluster objects pg_dump never carries, so these came from the TARGET's own init (scripts/db-init/01-roles.sql); a role that bypasses RLS or inherits the owner here is a tenant boundary the source did not have"

# =================================================================================
# 4. BEHAVIOUR, AS THE APPLICATION SEES IT — one TCP session authenticated as
#    tappa_app. Nothing here writes: the UPDATE and DELETE carry WHERE false, so even
#    if the privilege wrongly exists the statement touches no row, and the whole probe
#    runs inside a transaction that is rolled back.
# =================================================================================
tenant="$($OWNER_PSQL -c "SELECT tenant_id::text FROM public.transactions GROUP BY 1 ORDER BY count(*) DESC LIMIT 1;" 2>/dev/null || true)"

cat > "$TMP/probe.sql" <<'SQL'
\set ON_ERROR_STOP off
\set VERBOSITY terse
\pset format unaligned
\pset tuples_only on
SELECT 'PROBE-RAN';
SELECT 'NOGUC ' || count(*) FROM public.transactions;
SQL
# 🔴 SET LOCAL INSIDE A TRANSACTION, NEVER A BARE SET — CLAUDE.md §6, and
# scripts/redline-check.sh's R5 caught the first draft of this file doing it the
# wrong way. This session is a one-shot psql that exits immediately, so a bare SET
# could not have contaminated a pooled connection here; the rule is still followed
# because a probe that models the application should spell the tenant context the
# way the application spells it, and because a scanner that has to be argued with is
# a scanner that gets ignored.
if [ -n "$tenant" ]; then
  {
    echo "BEGIN;"
    printf "SET LOCAL app.tenant_id = '%s';\n" "$tenant"
    echo "SELECT 'GUC ' || count(*) FROM public.transactions;"
    echo "ROLLBACK;"
  } >> "$TMP/probe.sql"
fi
cat >> "$TMP/probe.sql" <<'SQL'
BEGIN;
UPDATE public.transactions SET note = note WHERE false;
ROLLBACK;
BEGIN;
DELETE FROM public.transactions WHERE false;
ROLLBACK;
SQL

PGPASSWORD="$TAPPA_APP_PASSWORD" psql -X -q -U tappa_app -d "$PGDATABASE" -h "$PGHOST" -p "$PGPORT" \
  -f "$TMP/probe.sql" > "$TMP/probe.out" 2> "$TMP/probe.err" || true

# 🔴 THE GUARD ASKS WHETHER THE PROBE RAN, NOT WHICH ERROR STRING CAME BACK — AND
# THAT IS A CORRECTION. The first version enumerated two strings ("password
# authentication failed", "role ... does not exist") and treated everything else as a
# successful session. Measured against a database where CONNECT had been revoked from
# tappa_app and PUBLIC, psql fails with `FATAL: permission denied for database
# "tappa"`, which is in neither string — so the script sailed past and announced
# "tappa_app sees <no answer> transaction rows ... FORCE row-level security is not in
# effect". A true statement about a session that never happened, pointing the operator
# at the tenant boundary while the real fault was a missing GRANT CONNECT. At 04:00,
# on the tool B YOLU makes mandatory, that sends someone to the wrong file.
#
# The structural form has no list to be incomplete: the probe prints a marker line as
# its first statement, so if that marker is absent the session did not run, whatever
# the reason — auth, CONNECT, pg_hba, DNS, a full disk. An enumerated guard can only
# ever recognise the failures its author had already seen.
# 🔴 THE MARKER IS `SELECT 'PROBE-RAN'` AND NOT THE FIRST REAL MEASUREMENT — A
# CORRECTION. The previous version keyed on the NOGUC line, which is
# `SELECT ... FROM public.transactions`: a marker that depends on the very thing being
# measured is not a structural guard. Measured — with SELECT revoked from tappa_app on
# public.transactions, the session OPENED, psql CONNECTED, and the script still said
# "produced no answer ... Fix the connection first", sending the operator at a network
# problem that did not exist. `SELECT 'PROBE-RAN'` touches no table, no policy and no
# privilege, so its absence means one thing only: the session did not run.
if ! grep -q '^PROBE-RAN$' "$TMP/probe.out"; then
  bad "the tappa_app session never ran, so NOTHING here was measured about tenant isolation or §4.3 — this is neither a pass nor an RLS finding. Fix the connection first. psql said: $(tr '\n' ' ' < "$TMP/probe.err" | cut -c1-300)"
elif ! grep -q '^NOGUC ' "$TMP/probe.out"; then
  bad "tappa_app connected but could not read public.transactions at all, so tenant isolation was NOT measured — this is a privilege or schema fault, not an RLS finding. psql said: $(tr '\n' ' ' < "$TMP/probe.err" | cut -c1-300)"
else
  noguc="$(awk '/^NOGUC /{print $2; exit}' "$TMP/probe.out")"
  guc="$(awk   '/^GUC /{print $2; exit}'   "$TMP/probe.out")"
  # The denominator is public.transactions' own count (the probe reads that table),
  # not the manifest's all-table total this line printed until T45.
  m_tx="$(awk '$1 == "table" && $2 == "transactions" { print $3; exit }' "$MANIFEST")"
  if [ "${noguc:-x}" = "0" ]; then ok "tenant isolation: tappa_app with no app.tenant_id sees 0 of ${m_tx:-?} transaction rows"
  else bad "tappa_app sees ${noguc:-<no answer>} transaction rows with NO app.tenant_id set — FORCE row-level security is not in effect"; fi

  if [ -z "$tenant" ]; then
    note "the restored database has no transactions, so the positive half of the isolation probe could not run. That is correct for a backup of a new installation and is NOT evidence that isolation works."
  elif [ "${guc:-0}" -gt 0 ] 2>/dev/null; then
    ok "tenant isolation: the same session with one tenant set sees $guc rows"
  else
    bad "with app.tenant_id set, tappa_app still sees ${guc:-0} rows — the policies are present but admit nothing, so the application would read an empty database"
  fi

  # 🔴 ASSERT WHICH ERROR, NOT MERELY THAT THERE WAS ONE. §4.3 is defended twice on
  # this table: tappa_app is not granted UPDATE/DELETE, AND transactions_no_mutation
  # raises on any attempt. A restore can drop the first without touching the second,
  # and then "can I tamper with a row? no" still answers no. So the probe is built to
  # see ONLY the privilege layer: `WHERE false` matches no row, and the trigger is
  # `BEFORE DELETE OR UPDATE ... FOR EACH ROW` (measured with pg_get_triggerdef), so
  # it cannot fire and cannot mask the answer. The three outcomes are distinct:
  #   42501 permission denied  -> both belts intact                         (correct)
  #   no error, 0 rows         -> the privilege belt is GONE; the trigger is
  #                               untouched and still refuses real writes   (degraded)
  #   anything else            -> unknown, and unknown is not a pass
  if grep -q 'permission denied for table transactions' "$TMP/probe.err"; then
    n_denied="$(awk '/permission denied for table transactions/{n++} END{print n+0}' "$TMP/probe.err")"
    [ "$n_denied" -ge 2 ] \
      && ok "§4.3: UPDATE and DELETE on transactions are both refused by PRIVILEGE (42501)" \
      || bad "only $n_denied of the 2 mutation probes was refused by privilege; read the probe's stderr"
  elif [ ! -s "$TMP/probe.err" ]; then
    bad "tappa_app HOLDS UPDATE/DELETE on public.transactions: both probes ran without error. §4.3 is not breached — transactions_no_mutation (BEFORE ... FOR EACH ROW) still refuses any statement that touches a row, and this probe deliberately touches none — but the privilege belt is gone and this database is one dropped trigger away from mutable attendance records. Cause: the restore skipped the step that suspends ALTER DEFAULT PRIVILEGES — deploy/README.md, 'Yedek ve geri yükleme', the step headed 'CANLI VERITABANININ USTUNE DEGIL, YANINA GERI YUKLE'. Re-run the restore; do not patch it by hand."
  else
    bad "the mutation probe returned something this script does not recognise, and an unrecognised answer is not a pass: $(tr '\n' ' ' < "$TMP/probe.err" | cut -c1-300)"
  fi
fi

# =================================================================================
# 5. APPEND-ONLY, THE OTHER HALF — TRUNCATE (migration 00021 part 1)
#
# Section 4 above proves the UPDATE/DELETE belt survived the restore. That was the
# whole checklist until 00021, and the checklist was a item short: TRUNCATE is
# neither UPDATE nor DELETE, so none of the triggers section 4 exercises has any
# say in it, and `TRUNCATE audit_log` as tappa_owner emptied section 4.3's own
# table. 00021 added six BEFORE TRUNCATE ... FOR EACH STATEMENT triggers, 00026 a
# seventh (operator_audit_log, the platform operator's append-only trail), 00046 an
# eighth (site_punches, a holding site's projection -- M11 API-1c), 00048 a ninth
# (punch_events, the integrators' punch feed -- M11 API-2), 00068 a tenth and an
# eleventh (punch_claims and punch_claim_decisions, an employee's claim of a missing
# half and the manager's decision -- M15-15), 00097 a twelfth (tenant_plan_history,
# the plan each billing month is priced under -- T27), 00127 a thirteenth
# (employee_unit_assignments, every employee's dated home unit -- M17-08), 00142 a
# fourteenth and a fifteenth (planned_shifts and shift_log, a unit's shift plan and its
# log -- M17-12), 00144 a sixteenth and a seventeenth (leave_records and leave_steps,
# a person's leave and its lifecycle -- M17-20), 00160 an eighteenth, a nineteenth and
# a twentieth (employee_day_cutoff_history, employee_day_cutoff_exceptions and
# day_cutoff_tier_history, the dated business day -- M17-28), 00147 a twenty-first
# (transaction_voids, a record's void -- M17-29) and 00161 a twenty-second, a
# twenty-third and a twenty-fourth (work_week_locks, work_week_lock_days and
# work_week_lock_people, a unit's week lock and its snapshot -- M17-31); a restore
# that lost them would pass every check above. The list below is not free text:
# cmd/tappa/scriptguards_test.go derives the append-only tables from db/migrations
# (every table bound to tappa_forbid_mutation) and fails if one is missing here.
#
# 🔴 THIS IS A CATALOG CHECK AND NOT A BEHAVIOURAL ONE, DELIBERATELY. Every other
# probe in this file is behavioural because it can be made harmless (WHERE false,
# ROLLBACK). A TRUNCATE cannot: it is DDL-ish, it ignores WHERE, and the one
# outcome this script must never risk is being the thing that empties a database
# somebody is in the middle of restoring. The trigger's BEHAVIOUR is proven where
# it is safe to prove -- internal/db/appendonly_truncate_test.go, against a
# development database -- and what a restore can plausibly lose is the OBJECT,
# which is exactly what a catalog read sees.
#
# 🔴 AND "THE OBJECT EXISTS" IS NOT THE SAME QUESTION AS "THE OBJECT FIRES". The
# first version of this check asked only whether a row was in pg_trigger, and an
# audit measured the consequence on a real table (every probe inside
# BEGIN ... ROLLBACK, so the rows survived the measurement):
#
#   ALTER TABLE audit_log DISABLE TRIGGER audit_log_no_truncate
#     -> the catalog row is STILL THERE, tgenabled = 'D'
#     -> TRUNCATE audit_log SUCCEEDED, rows_left = 0
#     -> and this section still printed "all 6 tables carry a guard"
#
# That is not a hypothetical state for a restore to be in: `pg_restore
# --disable-triggers` is the standard way to load data-only, it issues
# `ALTER TABLE ... DISABLE TRIGGER ALL` (measured: that is what sets 'D'), and a
# restore killed halfway through does not put it back. The operator would read
# PASS, put the database into service, and tappa_owner -- the identity every
# deploy authenticates as -- could then delete section 4.3's own evidence.
#
# TWO MORE STATES WERE MEASURED, AND BOTH ARE WHY THE PREDICATES BELOW ARE WHAT
# THEY ARE rather than the narrower `tgenabled <> 'D'`:
#
#   tgenabled = 'R'  (ALTER TABLE ... ENABLE REPLICA TRIGGER) -- a replica-only
#     trigger does NOT fire while session_replication_role is 'origin', which is
#     what every ordinary session and every deploy runs as. Measured on the
#     disposable copy: session_replication_role=origin, TRUNCATE SUCCEEDED,
#     rows_left = 0. So the accepted set is ('O','A') -- fires on origin -- and
#     not "anything but disabled".
#   the trigger bound to a DIFFERENT FUNCTION. A restore can keep the trigger and
#     lose or replace what it calls. Measured: a BEFORE TRUNCATE ... FOR EACH
#     STATEMENT trigger of the same NAME on the same table, bound to a no-op
#     function, is tgenabled='O' and TRUNCATE SUCCEEDED. The name proves nothing;
#     the function does, so tgfoid is resolved through pg_proc and compared.
#
# pg_proc IS JOINED RATHER THAN CASTING 'tappa_forbid_mutation'::regproc: if the
# function is the thing the restore lost, the cast raises and psql_to's `die`
# turns a FAILED CHECK into "no verdict", which is the wrong answer to "is the
# guard there". A join simply matches nothing, and nothing is reported as missing.
# =================================================================================
trunc_tables="transactions audit_log transaction_reviews billing_periods policy_versions legal_documents operator_audit_log site_punches punch_events punch_claims punch_claim_decisions tenant_plan_history employee_unit_assignments planned_shifts shift_log leave_records leave_steps transaction_voids employee_day_cutoff_history employee_day_cutoff_exceptions day_cutoff_tier_history work_week_locks work_week_lock_days work_week_lock_people"
psql_to "$TMP/have.truncguards" "SELECT c.relname
  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_proc p ON p.oid = g.tgfoid
  WHERE n.nspname = 'public' AND NOT g.tgisinternal
    AND (g.tgtype & 32) <> 0        -- TRUNCATE
    AND (g.tgtype & 2)  <> 0        -- BEFORE
    AND g.tgenabled IN ('O', 'A')   -- fires on origin: NOT 'D', NOT replica-only 'R'
    AND p.proname = 'tappa_forbid_mutation' AND p.pronamespace = 'public'::regnamespace;"
# The same triggers WITHOUT the two state predicates, so a failure can say WHY and
# not only WHICH: "the guard is gone" and "the guard is sitting there disabled"
# need different remedies from the operator.
psql_to "$TMP/have.truncstate" "SELECT c.relname || ' tgenabled=' || g.tgenabled::text || ' calls=' || p.oid::regprocedure::text
  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_proc p ON p.oid = g.tgfoid
  WHERE n.nspname = 'public' AND NOT g.tgisinternal
    AND (g.tgtype & 32) <> 0
    AND (g.tgtype & 2)  <> 0;"
missing=""
for t in $trunc_tables; do
  grep -qx "$t" "$TMP/have.truncguards" || missing="$missing $t"
done
if [ -z "$missing" ]; then
  ok "append-only: all 24 tables carry an ENABLED BEFORE TRUNCATE guard bound to tappa_forbid_mutation"
else
  bad "these append-only tables have NO BEFORE TRUNCATE guard THAT WOULD FIRE, so tappa_owner can empty them (and reach the others by CASCADE):$missing
        every BEFORE TRUNCATE trigger this database does have, with its state: $(tr '\n' ' ' < "$TMP/have.truncstate")
        tgenabled 'D' means a restore left ALTER TABLE ... DISABLE TRIGGER ALL in place; 'R' means the trigger only fires for a replica session, which a deploy is not."
fi

# The privilege belt for the same statement. tappa_app must not hold TRUNCATE on
# any of the twenty-four; db-init grants SELECT+INSERT and a restore is what re-widens
# privileges, which is the whole subject of section 3.
psql_to "$TMP/have.truncpriv" "SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND has_table_privilege('tappa_app', c.oid, 'TRUNCATE');"
if [ ! -s "$TMP/have.truncpriv" ]; then
  ok "append-only: tappa_app holds TRUNCATE on no table"
else
  bad "tappa_app holds the TRUNCATE privilege on: $(tr '\n' ' ' < "$TMP/have.truncpriv")"
fi

# =================================================================================
# 5a. A PRIVILEGE FLOOR THE DUMP DOES NOT SET (T215)
#
# Section 3 compares the privileges with the dump, so it cannot see what the dump itself
# carries or leaves out: a source that already granted tappa_app UPDATE on tags.aes_key_ref
# dumps that grant and restores it, and the two sides agree. Section 4's probe is the only
# absolute privilege check, and it reads public.transactions alone. So, whatever the dump says:
#
#   the default for tables tappa_owner creates in public gives tappa_app nothing beyond
#     SELECT, INSERT. That is 01-roles.sql's narrow default and what the runbook's narrowing
#     leaves (A YOLU 4, B YOLU B3: REVOKE UPDATE, DELETE); the dump's own last lines widen it
#     to arwd -- measured on a migrated goose-87 database, `tappa_app=arwd/tappa_owner`, the
#     production default 03-dev-production-default-acl.sql copies -- so a restore that skipped
#     or weakened the narrowing is refused here, by name. Until T215 nothing read pg_default_acl
#     and a narrowing reduced to REVOKE UPDATE passed (in review);
#   tappa_app may UPDATE neither wrapped key column of tags (aes_key_ref, app_key_ref: §4.7),
#     nor DELETE a tags row: a deleted plaque row takes its key with it and the chip is locked
#     for good (no migration grants it; live, 2026-11-07, read by the orchestrator: false);
#   tappa_app may neither UPDATE any column of nor DELETE from any append-only table but
#     transactions, which section 4 probes (measured at goose 87: false on all eleven; 00097's twelfth,
#     tenant_plan_history, false at goose 98; 00127's thirteenth, employee_unit_assignments, false at
#     goose 127 -- its migration's own last block refuses otherwise; 00142's fourteenth and fifteenth,
#     planned_shifts and shift_log, 00144's sixteenth and seventeenth, leave_records and leave_steps,
#     and 00160's eighteenth to twentieth, employee_day_cutoff_history, employee_day_cutoff_exceptions
#     and day_cutoff_tier_history, column-listed SELECT and INSERT alone -- the catalog test pins it;
#     00160's own last block refuses otherwise).
# Missing tables and columns (an older dump) match nothing rather than raise: to_regclass and
# pg_attribute, not a cast.
# =================================================================================
# floor_n counts the list the check reads, so the PASS sentence cannot name a number the list no longer has
# (it said "nineteen" over twenty-three).
floor_tables=""
floor_n=0
for t in $trunc_tables; do
  [ "$t" = transactions ] || { floor_tables="$floor_tables $t"; floor_n=$((floor_n + 1)); }
done
PRIV_FLOOR_SQL="SELECT 'default for new tables: ' || x.privilege_type
  FROM pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) x
  WHERE d.defaclrole = (SELECT oid FROM pg_roles WHERE rolname = 'tappa_owner')
    AND d.defaclobjtype = 'r'
    AND (d.defaclnamespace = 0 OR d.defaclnamespace = 'public'::regnamespace)
    AND x.grantee = (SELECT oid FROM pg_roles WHERE rolname = 'tappa_app')
    AND x.privilege_type NOT IN ('SELECT', 'INSERT')
  UNION ALL
  SELECT 'tags.' || a.attname || ' UPDATE'
  FROM pg_attribute a
  WHERE a.attrelid = to_regclass('public.tags') AND a.attname IN ('aes_key_ref', 'app_key_ref') AND NOT a.attisdropped
    AND has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE')
  UNION ALL
  SELECT 'tags DELETE' WHERE has_table_privilege('tappa_app', to_regclass('public.tags'), 'DELETE')
  UNION ALL
  SELECT s.t || ' ' || v.p
  FROM (SELECT t, to_regclass('public.' || t) AS r FROM unnest(string_to_array(btrim('$floor_tables'), ' ')) AS t) s
  CROSS JOIN (VALUES ('UPDATE'), ('DELETE')) AS v(p)
  WHERE s.r IS NOT NULL
    AND ((v.p = 'UPDATE' AND has_any_column_privilege('tappa_app', s.r, 'UPDATE'))
      OR (v.p = 'DELETE' AND has_table_privilege('tappa_app', s.r, 'DELETE')));"
psql_to "$TMP/have.privfloor" "$PRIV_FLOOR_SQL"
if [ ! -s "$TMP/have.privfloor" ]; then
  ok "privileges, whatever the dump says: the default for new tables gives tappa_app SELECT, INSERT at most; tappa_app may not UPDATE tags' key columns, DELETE a tags row or UPDATE/DELETE the other $floor_n append-only tables"
else
  bad "tappa_app holds, whatever the dump says: $(tr '\n' ';' < "$TMP/have.privfloor")
        'default for new tables' means the runbook's narrowing (A YOLU 4 / B YOLU B3: ALTER DEFAULT PRIVILEGES ... REVOKE UPDATE, DELETE ON TABLES FROM tappa_app) did not run or was weakened; anything else is a privilege the SOURCE already had -- this restore copied it faithfully, and it must not be in service either."
fi

# =================================================================================
# 5b. EVERY TRIGGER, NOT ONLY THE TRUNCATE GUARDS (T100)
#
# Section 5 reads the twenty BEFORE TRUNCATE guards and nothing else, and section 4's
# probes never fire a trigger (`WHERE false`, by design). So a restore that left a ROW
# trigger disabled passed: transactions_no_mutation, audit_log_no_mutation,
# tags_counter_monotonic, 00033's operator_audit_log_at_is_the_wall_clock (a row's `at`
# is the wall clock whoever writes it) -- `pg_restore --disable-triggers` killed halfway
# leaves each of them tgenabled 'D', and the catalog row is still there.
#
# TWO QUESTIONS, AND NEITHER HAS A LIST IN THIS FILE, so a trigger a later migration adds
# is checked the day it exists:
#
#   does every trigger in public fire?  ANY trigger not in ('O','A') fails, INTERNAL ONES
#     INCLUDED: DISABLE TRIGGER ALL on a table with no trigger of its own turns off only its
#     foreign keys' triggers, and a composite key like departments_location_fk is a tenant
#     belt. Section 5's measurements say why those two states: 'D' does not fire, and 'R'
#     does not fire for an ordinary session, which a deploy is. The schema has no trigger
#     that is meant to be off (none, internal ones included, measured at goose 87).
#   is it the trigger that was backed up?  EXPECTED is the dump's own CREATE TRIGGER lines
#     -- section 3's rule: the artifact being restored is the reference, so this works on
#     a backup older than this check -- and ACTUAL is pg_get_triggerdef, the function
#     pg_dump itself prints them with, under the empty search_path pg_dump itself uses
#     (so `public.` is spelled on both sides). Compared whole, so a lost WHEN clause and a
#     trigger bound to another function differ, in either direction.
#
# tgparentid = 0 in the second query: a partition's clone is not in a dump, its parent's
# trigger is. No table is partitioned today. The first query counts clones too.
#
# AND ONE FLOOR THE DUMP DOES NOT SET: both questions above trust the dump, so a source that
# had already lost a trigger compares equal to its restore and passes. Every table in
# trunc_tables must also carry an enabled BEFORE UPDATE OR DELETE row trigger bound to
# tappa_forbid_mutation, with no WHEN and no UPDATE OF (each would make it a guard in name,
# refusing nothing), and tags its counter trigger. trunc_tables is not free text
# (TestAppendOnlyTablesAreNamedByBothScripts derives it from db/migrations). The function is
# matched by name AND schema (T215): a same-named zz_sec.tappa_forbid_mutation that refuses
# nothing passed when only the name was read; section 5's TRUNCATE query carries the same pin.
# AND THE TWO GUARD FUNCTIONS' BODIES ARE FROM A CLOSED LIST (T224). A source whose own
# public.tappa_forbid_mutation was rewritten to refuse nothing dumps that body and restores it, so
# a dump-against-restore comparison sees two equal bodies: measured, a restore-chain source whose
# guard returned NEW/OLD and NULL (every UPDATE, DELETE and TRUNCATE let through) gave
# `pg-restore-verify: PASS`, exit 0. So GUARD_BODIES holds the sha256 of every body this product
# ever shipped for tappa_forbid_mutation (00005) and tappa_forbid_counter_rewind (00013), with its
# language, and a body that is not on it fails. A LIST, NOT ONE PIN: a migration that rewords a
# function ADDS its digest and keeps the old one, which every older backup still carries -- and the
# day it lands, `make restore-check` (CI, T215) restores a dump of the new body and is red until it
# does. Both functions are defined once today (measured at goose 99: neither is redefined after its
# first migration; 00061 only revokes EXECUTE), so the list is two lines and holds every backup
# since goose 13. What it does not hold: the body's other attributes (owner, SECURITY DEFINER,
# search_path, EXECUTE -- section 3b, against the dump), and an owner who rewrites a function and
# this file -- the owner's privilege is beyond any check here.
#
# THE MATCH IS ARMED BY pg_dump's OWN COMMENT LINE, so a COPY row that happens to start
# with the words CREATE TRIGGER is not taken for one (it could only have failed the
# restore, not passed it). cmd/tappa's TestRestoreVerify_TriggerGate runs this block with
# the database stubbed; internal/db's TestRestoreVerify_TriggerQueries runs the two
# queries, cut from this file, on PostgreSQL.
# =================================================================================
TRIGGERS_OFF_SQL="SELECT c.relname || '.' || g.tgname || ' tgenabled=' || g.tgenabled::text
  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public'
    AND g.tgenabled NOT IN ('O', 'A');"
FLOOR_ROW_GUARDS_SQL="SELECT c.relname
  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_proc p ON p.oid = g.tgfoid
  WHERE n.nspname = 'public' AND NOT g.tgisinternal
    AND (g.tgtype & 27) = 27        -- ROW, BEFORE, DELETE and UPDATE
    AND g.tgqual IS NULL AND g.tgattr::text = ''   -- every row, every column
    AND g.tgenabled IN ('O', 'A')
    AND p.proname = 'tappa_forbid_mutation' AND p.pronamespace = 'public'::regnamespace;"
FLOOR_COUNTER_SQL="SELECT count(*)
  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_proc p ON p.oid = g.tgfoid
  WHERE n.nspname = 'public' AND c.relname = 'tags' AND g.tgname = 'tags_counter_monotonic'
    AND g.tgenabled IN ('O', 'A')
    AND p.proname = 'tappa_forbid_counter_rewind' AND p.pronamespace = 'public'::regnamespace;"
GUARD_BODIES="tappa_forbid_mutation plpgsql b669ed5ab7cf32a29e780e666e0b7013e3a3017a3b5fd46574c83197e0ae26ff
tappa_forbid_counter_rewind plpgsql 1f19f489494252649e1ac87851b5c647cc5c69b471db6752efc41167a93543e8"
FLOOR_GUARD_BODIES_SQL="SELECT p.proname || ' ' || l.lanname || ' ' || encode(sha256(convert_to(p.prosrc, 'UTF8')), 'hex')
  FROM pg_proc p JOIN pg_language l ON l.oid = p.prolang
  WHERE p.pronamespace = 'public'::regnamespace AND p.pronargs = 0
    AND p.proname IN ('tappa_forbid_mutation', 'tappa_forbid_counter_rewind');"
TRIGGER_DEFS_SQL="SET search_path = ''; SELECT pg_catalog.pg_get_triggerdef(g.oid, false) || ';'
  FROM pg_catalog.pg_trigger g JOIN pg_catalog.pg_class c ON c.oid = g.tgrelid
  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND NOT g.tgisinternal AND g.tgparentid = 0;"
dump_triggers() {
  awk '/^-- Name: .*; Type: TRIGGER; Schema: public;/ { armed = 1; next }
       armed && /^CREATE (CONSTRAINT )?TRIGGER / { print; armed = 0 }'
}
case "$DUMP" in
  *.gz) gzip -dc "$DUMP" | dump_triggers > "$TMP/want.triggers.raw" ;;
  *)    dump_triggers < "$DUMP"          > "$TMP/want.triggers.raw" ;;
esac
LC_ALL=C sort "$TMP/want.triggers.raw" > "$TMP/want.triggers"
$OWNER_PSQL -c "$TRIGGER_DEFS_SQL" > "$TMP/have.triggers.raw" \
  || die "the trigger query failed against $PGDATABASE; no verdict is issued"
LC_ALL=C sort "$TMP/have.triggers.raw" > "$TMP/have.triggers"
$OWNER_PSQL -c "$TRIGGERS_OFF_SQL" > "$TMP/have.triggersoff" \
  || die "the trigger state query failed against $PGDATABASE; no verdict is issued"
n_want_triggers="$(awk 'NF{n++} END{print n+0}' "$TMP/want.triggers")"
if [ "$n_want_triggers" -eq 0 ]; then
  bad "the dump declares no trigger in public, so the triggers could NOT be compared. Every dump of this schema has them: this is not a dump to trust."
elif cmp -s "$TMP/want.triggers" "$TMP/have.triggers"; then
  ok "triggers: all $n_want_triggers the dump declares are here, definitions identical"
else
  bad "the triggers differ from the dump -- a lost append-only or counter trigger leaves the privilege belt alone:"
  LC_ALL=C comm -23 "$TMP/want.triggers" "$TMP/have.triggers" | head -20 | sed 's/^/        dump    /' >&2
  LC_ALL=C comm -13 "$TMP/want.triggers" "$TMP/have.triggers" | head -20 | sed 's/^/        restore /' >&2
fi
$OWNER_PSQL -c "$FLOOR_ROW_GUARDS_SQL" > "$TMP/have.rowguards" \
  || die "the row guard query failed against $PGDATABASE; no verdict is issued"
floor_counter="$($OWNER_PSQL -c "$FLOOR_COUNTER_SQL")" \
  || die "the counter trigger query failed against $PGDATABASE; no verdict is issued"
floor_missing=""
for t in $trunc_tables; do
  grep -qx "$t" "$TMP/have.rowguards" || floor_missing="$floor_missing $t"
done
if [ -z "$floor_missing" ] && [ "$floor_counter" = "1" ]; then
  ok "triggers: the append-only row guards and tags_counter_monotonic are here, whatever the dump says"
else
  bad "section 4.3's and 4.4's triggers are missing or off, whatever the dump says. Row guards missing:${floor_missing:- none}; tags_counter_monotonic present: $floor_counter of 1. If the dump agrees, they are not in the dump: it is older than their migrations or its source had lost them."
fi
$OWNER_PSQL -c "$FLOOR_GUARD_BODIES_SQL" > "$TMP/have.guardbodies" \
  || die "the guard body query failed against $PGDATABASE; no verdict is issued"
bodies_bad=""
for fn in tappa_forbid_mutation tappa_forbid_counter_rewind; do
  have_body="$(awk -v f="$fn" '$1 == f' "$TMP/have.guardbodies")"
  if [ -z "$have_body" ] || ! printf '%s\n' "$GUARD_BODIES" | grep -qxF -- "$have_body"; then
    bodies_bad="$bodies_bad public.$fn"
  fi
done
if [ -z "$bodies_bad" ]; then
  ok "triggers: the bodies of tappa_forbid_mutation and tappa_forbid_counter_rewind are ones this product shipped, whatever the dump says"
else
  bad "the guard functions' bodies are missing or not ones this product shipped, whatever the dump says:$bodies_bad. A body that refuses nothing keeps every trigger above in place and lets UPDATE, DELETE and TRUNCATE through. If a migration rewrote the function, add its new digest to GUARD_BODIES in scripts/pg-restore-verify.sh and keep the old one; otherwise the source's guard was rewritten and this database must not go into service. Read it with: SELECT pg_get_functiondef('public.tappa_forbid_mutation()'::regprocedure);"
fi
if [ -s "$TMP/have.triggersoff" ]; then
  bad "these triggers would NOT fire on an ordinary session: $(tr '\n' ' ' < "$TMP/have.triggersoff")
        tgenabled 'D' means a restore left ALTER TABLE ... DISABLE TRIGGER ALL in place; 'R' means the trigger only fires for a replica session, which a deploy is not. ALTER TABLE ... ENABLE TRIGGER ALL, then run this again."
else
  ok "triggers: every trigger in public fires on an ordinary session"
fi

# =================================================================================
# 6. THE PUNCH FEED'S COUNTERS (M11 API-2, ADR 0028 §5) — read from the restored data
#
# An integrator holds a cursor: the last `seq` of its tenant's feed it has read. A dump
# carries each tenant's counter (feed_counters.last_seq) as it was at the BACKUP; events
# written after it are gone from this database but NOT from the integrator's cursor. If
# the application wrote again from the dumped counter, the next events would reuse seqs
# the integrator has already passed -- and `seq > cursor` would skip them forever. So the
# restore runbook (deploy/README.md, A YOLU step 6 and B YOLU B4) moves every counter
# FEED_RESTORE_GAP ahead BEFORE the application starts, and this section refuses a
# database where that did not happen -- judged from the restored rows themselves and from
# the manifest's record of the DUMPED counters (scripts/pg-backup.sh 4c2):
#   * every tenant has a counter row: count(tenants) = count(feed_counters), and no tenant
#     lacks one;
#   * every counter stands at least FEED_RESTORE_GAP past its last restored event AND past
#     the value the DUMP held for it: last_seq >= dump.last_seq + FEED_RESTORE_GAP. The
#     second half is what proves the step ran on THIS restore (the API-2 security review's
#     D1, measured: a database restored and moved ahead once, backed up with no event
#     written since and restored again WITHOUT the step passed the first half alone);
#   * and every counter row has its dumped value in the manifest.
# A dump from before migration 00048 has no feed and this section says so and passes. The
# manifest's `feed_counters <n>` header says how many counter lines the dump gave -- 0 for a
# database with no tenant yet, which then passes (the API-2 review: without the header an empty
# database's manifest looked like an old one and was refused forever, a new backup included); a
# database with the feed and a manifest without the header (a pg-backup.sh older than this
# check) is refused, with the manual way to restore it in deploy/README.md; a header that does
# not match its lines is refused. internal/db's TestRestoreVerify_* run FEED_COUNTERS_SQL
# itself, cut from this file, against the states it must tell apart; cmd/tappa's
# TestRestoreVerify_FeedManifestGate runs the gate below with the database stubbed.
# =================================================================================
FEED_RESTORE_GAP=1000000
FEED_COUNTERS_SQL="SELECT concat_ws(' ',
    (SELECT count(*) FROM public.tenants),
    (SELECT count(*) FROM public.feed_counters),
    (SELECT count(*) FROM public.tenants s WHERE NOT EXISTS (SELECT 1 FROM public.feed_counters c WHERE c.tenant_id = s.id)),
    (SELECT count(*) FROM public.feed_counters c JOIN zz_feed_dumped d ON d.tenant_id = c.tenant_id
      WHERE c.last_seq < coalesce((SELECT max(p.seq) FROM public.punch_events p WHERE p.tenant_id = c.tenant_id), 0) + $FEED_RESTORE_GAP
         OR c.last_seq < d.last_seq + $FEED_RESTORE_GAP),
    (SELECT count(*) FROM public.feed_counters c WHERE NOT EXISTS (SELECT 1 FROM zz_feed_dumped d WHERE d.tenant_id = c.tenant_id)));"
feed_present="$($OWNER_PSQL -c "SELECT to_regclass('public.feed_counters') IS NOT NULL AND to_regclass('public.punch_events') IS NOT NULL;")" \
  || die "a catalog query failed against $PGDATABASE; no verdict is issued"
if [ "$feed_present" != "t" ]; then
  note "no punch feed in this database (a dump older than migration 00048): no counter to check"
elif ! grep -q '^feed_counters ' "$MANIFEST"; then
  bad "the database has the punch feed and the manifest carries no 'feed_counters' header, so it cannot be told whether the counters were moved ahead on THIS restore. It was written by a scripts/pg-backup.sh older than M11 API-2: take a new backup, or -- that backup being the only one -- follow deploy/README.md 'Eski manifest'li yedek' (move the counters ahead by hand and record it)."
else
  # Every manifest line is checked before it becomes SQL: a uuid and a non-negative integer,
  # nothing else (the manifest is a file an operator handles; it is not trusted text); and the
  # header's count is the count of lines (a cut manifest is not a smaller database).
  bad_lines="$(awk '$1 == "feed_counter" && !($2 ~ /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/ && $3 ~ /^[0-9]+$/ && NF == 3) {n++}
                    $1 == "feed_counters" { h++; if (!($2 ~ /^[0-9]+$/ && NF == 2)) n++ } END {print (h == 1 ? n + 0 : n + 1)}' "$MANIFEST")"
  f_header="$(awk '$1 == "feed_counters" { print $2; exit }' "$MANIFEST")"
  f_lines="$(awk '$1 == "feed_counter" {n++} END {print n+0}' "$MANIFEST")"
  if [ "$bad_lines" != "0" ]; then
    bad "$bad_lines 'feed_counter'/'feed_counters' lines of the manifest are not '<uuid> <integer>' / one '<integer>' header; the counters were not compared"
  elif [ "$f_header" != "$f_lines" ]; then
    bad "the manifest's 'feed_counters' header says $f_header counter lines and it carries $f_lines; the counters were not compared"
  else
    {
      echo "CREATE TEMP TABLE zz_feed_dumped (tenant_id uuid PRIMARY KEY, last_seq bigint NOT NULL);"
      awk '$1 == "feed_counter" { printf "INSERT INTO zz_feed_dumped VALUES (%c%s%c, %s);\n", 39, $2, 39, $3 }' "$MANIFEST"
      echo "$FEED_COUNTERS_SQL"
    } > "$TMP/feed.sql"
    # Not `psql | tail`: on the left of a pipe `set -eu` is blind (section 3's note).
    $OWNER_PSQL -f "$TMP/feed.sql" > "$TMP/feed.out" \
      || die "the feed counter query failed against $PGDATABASE; no verdict is issued"
    feed_line="$(tail -n 1 "$TMP/feed.out")"
    set -- $feed_line
    f_tenants="$1"; f_counters="$2"; f_missing="$3"; f_behind="$4"; f_undumped="$5"
    if [ "$f_tenants" = "$f_counters" ] && [ "$f_missing" = "0" ] && [ "$f_undumped" = "0" ]; then
      ok "punch feed: all $f_tenants tenants have a counter row, each with its dumped value in the manifest"
    else
      bad "punch feed: $f_tenants tenants, $f_counters counter rows, $f_missing tenants without one, $f_undumped counter rows with no dumped value in the manifest"
    fi
    if [ "$f_behind" = "0" ]; then
      ok "punch feed: every counter stands at least $FEED_RESTORE_GAP past its dumped value and its last restored event"
    else
      bad "punch feed: $f_behind counters stand less than $FEED_RESTORE_GAP past their dumped value or their last restored event, so the next events would reuse seqs an integrator may already have read and its cursor would skip them. Move them ahead BEFORE the application writes (deploy/README.md, 'Yedek ve geri yükleme' — the feed counter step): UPDATE public.feed_counters SET last_seq = last_seq + $FEED_RESTORE_GAP;"
    fi
  fi
fi

# =================================================================================
# 7. THE PLAN HISTORY AGREES WITH THE PLAN (T27, migrations 00097/00098, ADR 0043 §3)
#
# A month is billed under tappa_plan_in_force, read from tenant_plan_history; tenants.plan is the
# plan TODAY. The tenants trigger keeps the two in step on every plan change -- unless something
# bypassed it: the owner with session_replication_role = replica, ALTER TABLE ... DISABLE TRIGGER,
# or a restore left with triggers off (section 5b's 'D'). Then the history's latest row names
# another plan than tenants.plan, every month from then on is billed under the stale one, and the
# next real change writes from there. So, whatever the dump says: for every tenant the plan in
# force NOW is its current plan. A tenant with no history row passes by construction (the reader
# falls back to tenants.plan) -- and that is the written limit: a bypassed change on such a tenant
# leaves no trace here, and its next change dates the bypassed plan from signup (ADR 0043 §3).
#
# WHY HERE: a restore is the one routine moment the whole database is read as the owner before it
# goes into service, and section 5a's rule applies -- a flaw the SOURCE already had is copied
# faithfully and must not be put into service either. A live check is the same query
# (ADR 0043 §3). A dump older than 00097 has no history: noted, passes.
# internal/db's TestRestoreVerify_PlanHistoryQuery runs PLAN_HISTORY_SQL, cut from this file.
# =================================================================================
PLAN_HISTORY_SQL="SELECT count(*) FROM public.tenants t
  WHERE public.tappa_plan_in_force(t.id, clock_timestamp(), t.plan) IS DISTINCT FROM t.plan;"
plan_present="$($OWNER_PSQL -c "SELECT to_regclass('public.tenant_plan_history') IS NOT NULL AND to_regprocedure('public.tappa_plan_in_force(uuid, timestamptz, text)') IS NOT NULL;")" \
  || die "a catalog query failed against $PGDATABASE; no verdict is issued"
if [ "$plan_present" != "t" ]; then
  note "no plan history in this database (a dump older than migration 00097): nothing to compare"
else
  plan_stale="$($OWNER_PSQL -c "$PLAN_HISTORY_SQL")" \
    || die "the plan history query failed against $PGDATABASE; no verdict is issued"
  if [ "$plan_stale" = "0" ]; then
    ok "plan history: every tenant's plan in force now is its current plan"
  else
    bad "plan history: $plan_stale tenants' latest plan history row names another plan than tenants.plan, so their months would be billed under a plan they no longer have. A plan change bypassed the tenants_plan_history trigger (session_replication_role = replica, DISABLE TRIGGER) in the source or here; decide each tenant's history by hand (ADR 0043 §3) before this database goes into service."
  fi
fi

echo
if [ "$fails" -eq 0 ]; then
  # THE SENTENCE CLAIMS WHAT WAS MEASURED AND NOT ONE WORD MORE. Section 4 sees the
  # UPDATE/DELETE PRIVILEGE (deliberately: `WHERE false`, so the trigger cannot fire
  # and cannot mask the answer) and sections 5 and 5b read the triggers out of the
  # catalog, including whether they would fire. None of them executes a TRUNCATE or
  # fires a trigger, so "the guards are present and would fire" is the claim, not
  # "TRUNCATE was tried and refused" -- that one is internal/db/appendonly_truncate_test.go's.
  echo "pg-restore-verify: PASS — the restored database matches $(basename "$DUMP") in rows, schema, policies, BOTH table- and column-level privileges, every function's owner/SECURITY DEFINER/search_path/EXECUTE and the attributes of every role behind them, the UPDATE/DELETE privilege belt, a narrow default for new tables and no tappa_app write on tags' key columns or the append-only tables whatever the dump says, an enabled TRUNCATE guard on each of the twenty-four append-only tables, every trigger the dump declares with its definition and enabled, the two guard functions' bodies ones this product shipped, where the database carries the punch feed, a counter for every tenant moved past its last restored event, and, where it carries the plan history, every tenant's plan in force agreeing with its current plan."
  exit 0
fi
echo "pg-restore-verify: $fails CHECK(S) FAILED — do not put this database into service." >&2
exit 1
