#!/bin/sh
# Tappa -- the pre-goose guard for a migration role that is not a superuser.
#
# WHY. A NOSUPERUSER tappa_owner cannot CREATE OR REPLACE, ALTER, DROP or GRANT on an object a definer
# role owns, nor hand an object to one ("must be owner", 42501). The deploy of 91dead3e learnt that in
# the middle of `goose up` (00140). This stops BEFORE goose, with one line, and changes nothing.
#
#   migrate-definer-guard.sh list DIR            the goose versions in DIR whose Up touches an object a
#                                                definer role owns (static: OWNER TO lines, in goose order)
#   migrate-definer-guard.sh check DSN VERSIONS  exit 3 with one line when the DSN's role is not a superuser
#                                                and one of VERSIONS is above the database's goose version
#   migrate-definer-guard.sh roles DIR FROM      for the files above version FROM, two lines: `member R...`
#                                                (definer roles whose objects they touch: a window's
#                                                membership) and `create R...` (roles they hand an object to:
#                                                OWNER TO needs the new owner's CREATE on the schema)
#   migrate-definer-guard.sh table DIR           the static reading as a table, one line per version in `list`:
#                                                `VERSION member R... create R...` (that file's own roles)
#   migrate-definer-guard.sh pending DSN TABLE   `roles` for the versions of TABLE above the database's goose
#                                                version; both lists empty when the DSN's role is a superuser
#   migrate-definer-guard.sh check-window DSN TABLE
#                                                exit 3 with one line when the DSN's role is not a superuser,
#                                                a version of TABLE is pending and the window does not cover
#                                                it: a member role it cannot use and SET to, or a create role
#                                                without CREATE on public
#
# POSIX sh + awk + psql only: postgres:17-alpine (30-migrate-job.yaml's wait-for-postgres image) carries
# all three; the migrate image is FROM scratch with /goose alone and cannot run this.
#
# WHY A TABLE (deploy). The migration Job's pod cannot read db/migrations: the migrate image has no shell and
# the directory (about 3.7 MB) does not fit a ConfigMap (1 MiB). The static reading depends on the files only,
# so deploy.yml runs `table` on the runner, from the commit verify-image.sh proved the migrate image carries,
# and ships the result beside this script; only "which of them are pending" needs the database, in the pod.
#
# A NAMED LIMIT OF THE STATIC READING (b), kept on purpose. (b) recognises a change to a definer-owned object by
# an object-type keyword: REPLACE/ALTER/DROP/COMMENT ON/ON FUNCTION|PROCEDURE|TABLE|VIEW|SEQUENCE name. Statements
# that need the object's ownership WITHOUT such a keyword -- CREATE INDEX/POLICY/TRIGGER ... ON t, GRANT ... ON t
# without TABLE, COMMENT ON COLUMN t.c -- are not read. Widening the pattern is not cheap to make exact (an over-
# match is a version in the table that needs nothing). CI does not close this limit: `make
# migrate-prod-roles-variants` compares the table's SET OF VERSIONS with what it measures file by file in
# production's role layout, not each version's set of roles (its window runs open the union of the pending
# files' roles), so a file listed for one definer but needing a second one it does not name is not caught there,
# and it can reach main. What makes a miss acceptable is that
# its failure path is safe: goose stops on that file with 42501 inside the file's own transaction -- nothing of
# it is applied, the schema stays at the previous version -- and deploy.yml's close step closes the window all
# the same (and the alarm step turns the run red).
set -eu

DEFINERS='tappa_(opdefiner|resolver|identitydefiner|feedwriter|holdingdefiner)'

list() {
  # The glob sorts lexically, which is goose's order for zero-padded names.
  awk -v D="$DEFINERS" -v MODE="${2:-list}" -v FROM="${3:-0}" '
    function flush(   txt, s, re, stmt, n, r, name, m, late, line) {
      if (ver == "") return
      txt = body; hit = 0; late = (ver > FROM + 0); split("", fm); split("", fc)
      # (a) the file hands an object to a definer: the new owner must be one SET ROLE away.
      s = txt; re = "(^|[^a-z0-9_])owner[ \t]+to[ \t]+\"?" D "\"?([^a-z0-9_]|$)"
      while (match(s, re)) {
        m = substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH); hit = 1
        sub(/.*to[ \t]+"?/, "", m); match(m, /^[a-z0-9_]+/); m = substr(m, 1, RLENGTH)
        fm[m] = 1; fc[m] = 1
        if (late) { mem[m] = 1; crt[m] = 1 }
      }
      # (b) the file changes an object a definer already owns: only its owner may.
      for (name in owner) {
        re = "(^|[^a-z0-9_])(replace|alter|drop|comment[ \t]+on|on)[ \t]+(function|procedure|table|view|sequence)[ \t]+(if[ \t]+exists[ \t]+)?(public[.])?\"?" name "\"?[ \t(;]"
        if (txt ~ re) { hit = 1; fm[owner[name]] = 1; if (late) mem[owner[name]] = 1 }
      }
      if (hit && MODE == "list") print ver
      if (hit && MODE == "table") {
        line = ver " member"; for (r in fm) line = line " " r
        line = line " create"; for (r in fc) line = line " " r
        print line
      }
      # The owner map after this file.
      s = txt
      re = "alter[ \t]+(function|procedure|table|view|sequence)[ \t]+(public[.])?\"?[a-z0-9_]+\"?[^;]*owner[ \t]+to[ \t]+\"?[a-z0-9_]+"
      while (match(s, re)) {
        stmt = substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH)
        n = stmt; sub(/^alter[ \t]+[a-z]+[ \t]+/, "", n); sub(/^public[.]/, "", n); gsub(/"/, "", n)
        match(n, /^[a-z0-9_]+/); name = substr(n, 1, RLENGTH)
        r = stmt; sub(/.*owner[ \t]+to[ \t]+/, "", r); gsub(/"/, "", r)
        if (r ~ ("^" D "$")) owner[name] = r; else delete owner[name]
      }
    }
    FNR == 1 { flush(); f = FILENAME; sub(/.*\//, "", f); ver = f; sub(/_.*/, "", ver); ver = ver + 0; body = " "; down = 0 }
    {
      l = tolower($0)
      if (l ~ /^[ \t]*--[ \t]*\+goose[ \t]+down/) down = 1
      if (down) next
      sub(/--.*/, "", l)
      body = body " " l
    }
    END {
      flush()
      if (MODE == "roles") {
        line = "member"; for (r in mem) line = line " " r; print line
        line = "create"; for (r in crt) line = line " " r; print line
      }
    }
  ' "$1"/[0-9]*.sql
}

# facts DSN: super, who and cur -- the DSN's role's rolsuper, its name and the database's goose version (0 before
# goose's table exists). Read-only; any failure is a STOP.
facts() {
  dsn=$1
  row=$(q "SELECT r.rolsuper, current_user, pg_catalog.to_regclass('public.goose_db_version') IS NOT NULL FROM pg_catalog.pg_roles r WHERE r.rolname = current_user") \
    || { echo "migrate-definer-guard: STOP: could not read the migration role's facts; goose was not run." >&2; exit 3; }
  super=${row%%|*}; rest=${row#*|}; who=${rest%%|*}; has=${rest#*|}
  cur=0
  if [ "$has" = t ]; then
    cur=$(q "SELECT coalesce(max(version_id), 0) FROM public.goose_db_version WHERE is_applied") \
      || { echo "migrate-definer-guard: STOP: could not read goose_db_version; goose was not run." >&2; exit 3; }
  fi
  case $super in t|f) ;; *) echo "migrate-definer-guard: STOP: could not read the migration role's facts; goose was not run." >&2; exit 3 ;; esac
  case $cur in ''|*[!0-9]*) echo "migrate-definer-guard: STOP: could not read goose_db_version; goose was not run." >&2; exit 3 ;; esac
}
q() { PGOPTIONS='-c default_transaction_read_only=on' psql -X -q -A -t -v ON_ERROR_STOP=1 -d "$dsn" -c "$1"; }

check() {
  dsn=$1; versions=$2
  facts "$dsn"
  [ "$super" = t ] && exit 0
  pending=''
  for v in $versions; do [ "$v" -gt "$cur" ] && pending="$pending $v"; done
  [ -z "$pending" ] && exit 0
  echo "migrate-definer-guard: STOP: $who is not a superuser and pending migration(s)$pending change objects a definer role owns (42501 must be owner); goose was not run, nothing was changed." >&2
  exit 3
}

# need TABLE FROM: `member R...` and `create R...` for the versions of TABLE above FROM. A line that is not
# `VERSION member R... create R...` with definer role names only is a STOP: the names reach a GRANT.
need() {
  awk -v FROM="$2" -v D="^$DEFINERS\$" '
    { ok = ($1 ~ /^[0-9]+$/ && $2 == "member"); m = 1
      for (i = 3; ok && i <= NF; i++) { if ($i == "create" && m == 1) { m = 2; continue } if ($i !~ D) ok = 0 }
      if (!ok || m != 2) { bad = 1; exit }
      if ($1 + 0 <= FROM + 0) next
      m = 1
      for (i = 3; i <= NF; i++) { if ($i == "create") { m = 2; continue } if (m == 1) mem[$i] = 1; else crt[$i] = 1 } }
    END {
      if (bad) exit 3
      line = "member"; for (r in mem) line = line " " r; print line
      line = "create"; for (r in crt) line = line " " r; print line
    }' "$1" || { echo "migrate-definer-guard: STOP: the table $1 is not this script's table; goose was not run." >&2; exit 3; }
}

pending() {
  dsn=$1; table=$2
  [ -r "$table" ] || { echo "migrate-definer-guard: STOP: no table at $table; goose was not run." >&2; exit 3; }
  facts "$dsn"
  if [ "$super" = t ]; then printf 'member\ncreate\n'; return 0; fi
  need "$table" "$cur"
}

check_window() {
  dsn=$1; table=$2
  [ -r "$table" ] || { echo "migrate-definer-guard: STOP: no table at $table; goose was not run." >&2; exit 3; }
  facts "$dsn"
  [ "$super" = t ] && exit 0
  pend=$(awk -v C="$cur" '$1 + 0 > C + 0 { printf " %s", $1 }' "$table")
  [ -z "$pend" ] && exit 0
  roles=$(need "$table" "$cur")
  members=$(printf '%s\n' "$roles" | sed -n 's/^member *//p'); creates=$(printf '%s\n' "$roles" | sed -n 's/^create *//p')
  missing=''
  # USAGE is what an owner check asks of a member (its privileges, so INHERIT); SET is what OWNER TO asks.
  for r in $members; do
    got=$(q "SELECT pg_catalog.pg_has_role(current_user, '$r', 'USAGE') AND pg_catalog.pg_has_role(current_user, '$r', 'SET')") \
      || { echo "migrate-definer-guard: STOP: could not read $who's membership in $r; goose was not run." >&2; exit 3; }
    [ "$got" = t ] || missing="$missing member:$r"
  done
  for r in $creates; do
    got=$(q "SELECT pg_catalog.has_schema_privilege('$r', 'public', 'CREATE')") \
      || { echo "migrate-definer-guard: STOP: could not read $r's CREATE on public; goose was not run." >&2; exit 3; }
    [ "$got" = t ] || missing="$missing create:$r"
  done
  if [ -n "$missing" ]; then
    echo "migrate-definer-guard: STOP: $who is not a superuser, pending migration(s)$pend change objects a definer role owns, and the migration window does not cover them (missing$missing); goose was not run, nothing was changed." >&2
    exit 3
  fi
  echo "migrate-definer-guard: the migration window covers pending migration(s)$pend"
}

case "${1:-}" in
  list)  [ $# -eq 2 ] || { echo "usage: $0 list DIR" >&2; exit 2; }; list "$2" ;;
  roles) [ $# -eq 3 ] || { echo "usage: $0 roles DIR FROM" >&2; exit 2; }; list "$2" roles "$3" ;;
  table) [ $# -eq 2 ] || { echo "usage: $0 table DIR" >&2; exit 2; }; list "$2" table ;;
  check) [ $# -eq 3 ] || { echo "usage: $0 check DSN VERSIONS" >&2; exit 2; }; check "$2" "$3" ;;
  pending) [ $# -eq 3 ] || { echo "usage: $0 pending DSN TABLE" >&2; exit 2; }; pending "$2" "$3" ;;
  check-window) [ $# -eq 3 ] || { echo "usage: $0 check-window DSN TABLE" >&2; exit 2; }; check_window "$2" "$3" ;;
  *)     echo "usage: $0 list DIR | check DSN VERSIONS | roles DIR FROM | table DIR | pending DSN TABLE | check-window DSN TABLE" >&2; exit 2 ;;
esac
