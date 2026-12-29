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
#
# POSIX sh + awk + psql only: postgres:17-alpine (30-migrate-job.yaml's wait-for-postgres image) carries
# all three; the migrate image is FROM scratch with /goose alone and cannot run this.
set -eu

DEFINERS='tappa_(opdefiner|resolver|identitydefiner|feedwriter|holdingdefiner)'

list() {
  # The glob sorts lexically, which is goose's order for zero-padded names.
  awk -v D="$DEFINERS" -v MODE="${2:-list}" -v FROM="${3:-0}" '
    function flush(   txt, s, re, stmt, n, r, name, m, late) {
      if (ver == "") return
      txt = body; hit = 0; late = (ver > FROM + 0)
      # (a) the file hands an object to a definer: the new owner must be one SET ROLE away.
      s = txt; re = "(^|[^a-z0-9_])owner[ \t]+to[ \t]+\"?" D "\"?([^a-z0-9_]|$)"
      while (match(s, re)) {
        m = substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH); hit = 1
        sub(/.*to[ \t]+"?/, "", m); match(m, /^[a-z0-9_]+/); m = substr(m, 1, RLENGTH)
        if (late) { mem[m] = 1; crt[m] = 1 }
      }
      # (b) the file changes an object a definer already owns: only its owner may.
      for (name in owner) {
        re = "(^|[^a-z0-9_])(replace|alter|drop|comment[ \t]+on|on)[ \t]+(function|procedure|table|view|sequence)[ \t]+(if[ \t]+exists[ \t]+)?(public[.])?\"?" name "\"?[ \t(;]"
        if (txt ~ re) { hit = 1; if (late) mem[owner[name]] = 1 }
      }
      if (hit && MODE == "list") print ver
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

check() {
  dsn=$1; versions=$2
  q() { PGOPTIONS='-c default_transaction_read_only=on' psql -X -q -A -t -v ON_ERROR_STOP=1 -d "$dsn" -c "$1"; }
  facts=$(q "SELECT r.rolsuper, current_user, pg_catalog.to_regclass('public.goose_db_version') IS NOT NULL FROM pg_catalog.pg_roles r WHERE r.rolname = current_user") \
    || { echo "migrate-definer-guard: STOP: could not read the migration role's facts; goose was not run." >&2; exit 3; }
  super=${facts%%|*}; rest=${facts#*|}; who=${rest%%|*}; has=${rest#*|}
  cur=0
  if [ "$has" = t ]; then
    cur=$(q "SELECT coalesce(max(version_id), 0) FROM public.goose_db_version WHERE is_applied") \
      || { echo "migrate-definer-guard: STOP: could not read goose_db_version; goose was not run." >&2; exit 3; }
  fi
  [ "$super" = t ] && exit 0
  pending=''
  for v in $versions; do [ "$v" -gt "$cur" ] && pending="$pending $v"; done
  [ -z "$pending" ] && exit 0
  echo "migrate-definer-guard: STOP: $who is not a superuser and pending migration(s)$pending change objects a definer role owns (42501 must be owner); goose was not run, nothing was changed." >&2
  exit 3
}

case "${1:-}" in
  list)  [ $# -eq 2 ] || { echo "usage: $0 list DIR" >&2; exit 2; }; list "$2" ;;
  roles) [ $# -eq 3 ] || { echo "usage: $0 roles DIR FROM" >&2; exit 2; }; list "$2" roles "$3" ;;
  check) [ $# -eq 3 ] || { echo "usage: $0 check DSN VERSIONS" >&2; exit 2; }; check "$2" "$3" ;;
  *)     echo "usage: $0 list DIR | check DSN VERSIONS | roles DIR FROM" >&2; exit 2 ;;
esac
