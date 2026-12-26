#!/usr/bin/env bash
# Tappa -- the rollback drill on synthetic data (deploy/README.md, Faz F "Geri alma provası", the
# "CI provası" note under it; workflow .github/workflows/rollback-drill.yml).
#
# WHAT IT PROVES, in the order production would live it:
#   1. the OLD release (ROLLBACK_OLD_SHA, `main`'s tree, last migration ROLLBACK_OLD_LAST) is built and its
#      own migrations bring a fresh compose database to its version; the OLD release's own demo seed is
#      loaded there -- data written in the old shape, as production's is;
#   2. the NEW tree (this checkout) migrates that database to its head: every file above the old version,
#      each one counted against the files on disk;
#   3. the NEW binary starts, answers /readyz and records one NFC tap through the real path (GET /t ->
#      POST /api/checkin: sun.Verify, the atomic counter, tap.Decide, one transactions row);
#   4. while it runs, the rows the new code writes with NO actor are put in place, one of each kind, in
#      the new writers' column shape (see write_actorless_rows): an 'api' week lock and its unlock (00176),
#      an 'api' plan slice with its log entries (00178), an employee's own leave request (00180);
#   5. the NEW binary stops; the README's binary-rollback preconditions are run, cut out of the README
#      itself: Faz A steps 1 and 3 (00136's scope rows), Faz D's locked-week count per business (with a
#      positive control: 1 while the 'api' lock stands, 0 after its unlock) and Faz F's switch count;
#   6. the OLD binary starts against the SAME database, which is ahead of it; it answers /readyz, records
#      a tap (one more transactions row, counted as the owner), serves the panel (every /admin link
#      reachable from the dashboard, crawled) and the employee's own hours page without a 5xx, and logs
#      no ERROR line.
#
# WHAT IT DOES NOT PROVE: production's data volume and lock times, real plaques (the seed's keys are
# FAKE -- derived from a public label, test/fixtures/tagkeys.go), the rollout window itself (two binaries
# at once), /v1, webhooks and the operator surface under the old binary, TAPPA_ENV=prod (it runs dev:
# plain http on loopback). deploy/README.md says the same.
#
# THE ONE SHORTCUT: the employee's session row is written as the owner (sessions: tenant, employee,
# HMAC of a fresh token under this run's key) instead of walking the activation wizard. Activation writes
# no transactions row (ADR 0026), so nothing the drill measures goes around it; the tap itself is the
# product's own path. The tap's SUN MAC is computed with openssl from the seed's fake per-plaque key, the
# recipe test/fixtures/sun_vectors.json documents -- checked here first against that file's vector.
#
# SECRETS: none in this file. Every key the two binaries need is generated per run (openssl rand) into a
# mode-600 env file and never printed; the session token and the panel password travel in files, never on
# a command line or in the log. The panel password is the seed's documented dev-only one, read from the
# old tree's test/fixtures/ids.go at run time.
#
# NEEDS: docker (compose), go, make, git, openssl, python3, curl, awk; the app DSN in DATABASE_URL and the
# owner DSN the Makefile's migrate target reads (the workflow sets both, as ci.yml does).
set -euo pipefail
cd "$(dirname "$0")/.."
NEW=$PWD

OLD_SHA=${ROLLBACK_OLD_SHA:-95392f9e6d5274ded5033f8d1af0a7638d0dfeba}
OLD_LAST=${ROLLBACK_OLD_LAST:-117}
TAG_UID=${ROLLBACK_TAG_UID:-04AC7E55000601} # the seed's current St Julians plaque (test/fixtures/ids.go TagKFStJulians)
NEW_PORT=18080
OLD_PORT=18081
: "${DATABASE_URL:?DATABASE_URL (the application DSN) is required}"

say() { echo "rollback-drill: $*"; }
die() {
	echo "rollback-drill: FAILED: $*" >&2
	exit 1
}
for tool in docker go make git openssl python3 curl awk; do
	command -v "$tool" >/dev/null 2>&1 || die "'$tool' is not on PATH"
done

WORK=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/tappa-rollback-drill.XXXXXX")
chmod 700 "$WORK"
OLD=$WORK/old-release
ENVF=$WORK/server.env
T0=$(date +%s)
lap() { echo "rollback-drill: [$(($(date +%s) - T0)) s] $*"; }

SERVER_PID=
SERVER_LOG=
stop_server() { # stop the binary this script started, and require a clean exit
	local pid=$SERVER_PID rc=0
	[ -n "$pid" ] || return 0
	SERVER_PID=
	kill -TERM "$pid" 2>/dev/null || true
	wait "$pid" || rc=$?
	[ "$rc" -eq 0 ] || die "the server (pid $pid) exited with status $rc on SIGTERM; its log: $SERVER_LOG"
}
on_exit() {
	local rc=$?
	if [ -n "$SERVER_PID" ]; then
		kill -TERM "$SERVER_PID" 2>/dev/null || true
		wait "$SERVER_PID" 2>/dev/null || true
	fi
	if [ "$rc" -ne 0 ] && [ -n "$SERVER_LOG" ] && [ -f "$SERVER_LOG" ]; then
		# The product's logs carry no secret (CLAUDE.md §7); the tail is what explains a red run.
		echo "rollback-drill: the last server log lines ($SERVER_LOG):" >&2
		tail -n 60 "$SERVER_LOG" >&2 || true
	fi
}
trap on_exit EXIT

# The compose database (make up), read and written as the owner through the container's own psql, as
# scripts/seed.sh does: no host psql, no DSN on a command line.
PSQL=(docker compose -f "$NEW/docker-compose.yml" -p tappa exec -T db psql -X -q -At -v ON_ERROR_STOP=1 -U tappa_owner -d tappa)
sql() { "${PSQL[@]}" "$@"; }
one() { # one value: one() -c "SELECT ..."
	local v
	v=$(sql "$@") || die "a query failed: $*"
	printf '%s' "$v"
}

# field FILE NAME: the value of the first `name="NAME" value="..."` in an HTML page, &amp; decoded, no
# newline, on stdout. awk reads the file itself and exits 0 whatever it finds: no grep | head pipeline for
# pipefail to break (scripts/seed.sh's SIGPIPE note).
field() {
	awk -v n="$2" '{
		pat = "name=\"" n "\" value=\"[^\"]*\""
		if (match($0, pat)) {
			s = substr($0, RSTART, RLENGTH); sub(/^[^=]*="[^"]*" value="/, "", s); sub(/"$/, "", s)
			gsub(/&amp;/, "\\&", s); printf "%s", s; exit
		}
	}' "$1"
}

# readme_sql MARKER: the first ```sql block after the one line of deploy/README.md that starts with MARKER,
# before the next heading, with the fence's indentation taken off. Exit 3 unless the marker is on exactly one
# line and one block follows it: a reworded runbook stops the drill loudly instead of running something else
# (scripts/restore-chain-check.sh's rule).
readme_sql() {
	awk -v m="$1" '
		index($0, m) == 1 { seen++; armed = 1; next }
		inside && $0 == ind "```" { inside = 0; armed = 0; done++; next }
		inside { print substr($0, length(ind) + 1); next }
		armed && /^#/ { armed = 0 }
		armed && /^ *```sql$/ { ind = $0; sub(/```sql$/, "", ind); inside = 1 }
		END { if (seen != 1 || done != 1) exit 3 }' "$NEW/deploy/README.md"
}
cut_sql() { # var marker
	local text
	text=$(readme_sql "$2") || die "deploy/README.md: no single line starting with '$2' followed by one \`\`\`sql block -- the runbook was reworded; this drill runs the runbook's own text, so it stops here"
	[ -n "$text" ] || die "deploy/README.md: the block after '$2' is empty"
	printf -v "$1" '%s' "$text"
}

# ==================================================================================================
lap "0. the runbook's blocks, and the SUN recipe against its known vector"
# ==================================================================================================
cut_sql FAZ_A_COUNT '1. **Say — her satır'
cut_sql FAZ_A_VERIFY "3. **Doğrula (salt okuma), sonra binary'yi geri al.**"
cut_sql FAZ_D_COUNT '- [ ] Ölçüm sorgusu **0** okur.'
cut_sql FAZ_F_SWITCHES '**Anahtarların durumu — salt okuma sayımı.**'

# The SUN recipe of test/fixtures/sun_vectors.json ("_regenerate"): SV2 = 3CC300010080 || UID || reverse(ctr);
# K_ses = AES-CMAC(key, SV2); MAC = odd bytes of AES-CMAC(K_ses, empty). 🔴 FAKE KEYS ONLY: the key goes on
# openssl's command line, which is acceptable for the seed's keys (derived from a public label) and for nothing else.
unhex() {
	local h=$1 out=''
	while [ -n "$h" ]; do
		out+="\\x${h:0:2}"
		h=${h:2}
	done
	# shellcheck disable=SC2059 # the format is the bytes, built above from hex digits alone
	printf "$out"
}
cm() {
	if [ -z "$2" ]; then printf ''; else unhex "$2"; fi |
		openssl mac -macopt cipher:AES-128-CBC -macopt hexkey:"$1" CMAC | tr 'A-F' 'a-f'
}
sdmmac() { # key uid ctr_hex
	local c=$3 sk f o='' i
	sk=$(cm "$1" "3CC300010080$2${c:4:2}${c:2:2}${c:0:2}")
	f=$(cm "$sk" '')
	for i in 1 3 5 7 9 11 13 15; do o+=${f:$((i * 2)):2}; done
	printf '%s' "$o"
}
read -r V_KEY V_UID V_CTR V_MAC < <(python3 -I - "$NEW/test/fixtures/sun_vectors.json" <<'PY'
import json, sys
v = next(x for x in json.load(open(sys.argv[1]))["vectors"] if x["name"] == "valid_consecutive")
print(v["tag_key"], v["uid"], v["ctr_hex"], v["cmac"])
PY
)
[ "$(sdmmac "$V_KEY" "$V_UID" "$V_CTR")" = "$V_MAC" ] || die "openssl's SUN recipe does not reproduce sun_vectors.json's valid_consecutive"
SEED_LABEL=$(sed -n 's/^const SeedTagKeyLabel = "\(.*\)"$/\1/p' "$NEW/test/fixtures/tagkeys.go")
[ -n "$SEED_LABEL" ] || die "test/fixtures/tagkeys.go: SeedTagKeyLabel not found"
say "four runbook blocks cut out; the SUN recipe reproduces the known vector"

# ==================================================================================================
lap "1. the old release's tree ($OLD_SHA) and per-run keys"
# ==================================================================================================
git fetch --no-tags --quiet --depth=1 origin "$OLD_SHA"
git worktree add --quiet --detach "$OLD" "$OLD_SHA"
[ "$(git -C "$OLD" rev-parse HEAD)" = "$OLD_SHA" ] || die "the old worktree is not at $OLD_SHA"
old_last=$(ls "$OLD/db/migrations" | sed -n 's/^\([0-9]\{5\}\)_.*\.sql$/\1/p' | sort | tail -1)
[ "$((10#$old_last))" -eq "$OLD_LAST" ] || die "the old release's last migration is $old_last, want $OLD_LAST"
grep -q 'pressly/goose' "$OLD/go.mod" && die "the old release's go.mod names goose: its binary may read the schema version, which this drill assumes it does not"
OLD_PW=$WORK/panel-password
sed -n 's/^const AdminDevPassword = "\(.*\)"$/\1/p' "$OLD/test/fixtures/ids.go" | tr -d '\n' >"$OLD_PW"
[ -s "$OLD_PW" ] || die "the old tree's test/fixtures/ids.go names no AdminDevPassword"
chmod 600 "$OLD_PW"

(
	umask 077
	{
		echo "TAPPA_ENV=dev"
		echo "TAPPA_LOG_LEVEL=info"
		echo "TAPPA_RETENTION_YEARS=2"
		echo "DATABASE_URL=$DATABASE_URL"
		for k in TAPPA_SESSION_HMAC_KEY TAPPA_TAG_KEK TAPPA_INVITE_HMAC_KEY TAPPA_API_KEY_HMAC_KEY \
			TAPPA_OAUTH_HMAC_KEY TAPPA_WEBHOOK_KEK TAPPA_LIVE_QR_KEY; do
			echo "$k=$(openssl rand -base64 32)"
		done
	} >"$ENVF"
)
say "old tree at $OLD_SHA (last migration $old_last); $(grep -c '_KE[YK]=' "$ENVF") keys generated, none printed"

# ==================================================================================================
lap "2. build both binaries the way the Makefile builds them (make tools build: gen + css + go build)"
# ==================================================================================================
make -C "$NEW" tools build >"$WORK/build-new.log" 2>&1 || {
	tail -n 40 "$WORK/build-new.log" >&2
	die "the new tree does not build"
}
make -C "$OLD" tools build >"$WORK/build-old.log" 2>&1 || {
	tail -n 40 "$WORK/build-old.log" >&2
	die "the old release does not build"
}
cp "$NEW/bin/tappa" "$WORK/tappa-new"
cp "$OLD/bin/tappa" "$WORK/tappa-old"
say "built: new $(git -C "$NEW" rev-parse --short HEAD), old $(git -C "$OLD" rev-parse --short HEAD)"

# ==================================================================================================
lap "3. the database: the old release's migrations, then the old release's seed"
# ==================================================================================================
make -C "$NEW" up
make -C "$OLD" migrate >"$WORK/migrate-old.log" 2>&1 || {
	tail -n 40 "$WORK/migrate-old.log" >&2
	die "the old release's migrations failed on a fresh database"
}
[ "$(one -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")" -eq "$OLD_LAST" ] ||
	die "after the old release's migrations the database is not at $OLD_LAST"
# scripts/seed.sh's two steps, with the old tree's files: the fixture as the owner, then its plaque keys
# wrapped under this run's KEK by the old tree's own seedkeys.
sql <"$OLD/test/fixtures/seed.sql" >/dev/null || die "the old release's seed did not load"
(
	set -a
	. "$ENVF"
	set +a
	cd "$OLD"
	go run ./test/fixtures/seedkeys
) | sql >/dev/null || die "the old release's seed keys did not load"
TENANT=$(one -c "SELECT tenant_id FROM tags WHERE uid = '$TAG_UID' AND status = 'active' AND location_id IS NOT NULL")
[ -n "$TENANT" ] || die "the seed has no active, mounted plaque $TAG_UID"
LOCATION=$(one -c "SELECT location_id FROM tags WHERE uid = '$TAG_UID'")
say "database at $OLD_LAST with the old seed: $(one -c "SELECT count(*) FROM transactions") transactions, $(one -c "SELECT count(*) FROM employees") employees"

# ==================================================================================================
lap "4. the new tree's migrations: every file above $OLD_LAST"
# ==================================================================================================
make -C "$NEW" migrate >"$WORK/migrate-new.log" 2>&1 || {
	tail -n 60 "$WORK/migrate-new.log" >&2
	die "the new tree's migrations failed over the old release's data"
}
ls "$NEW/db/migrations" | sed -n 's/^\([0-9]\{5\}\)_.*\.sql$/\1/p' | awk -v o="$OLD_LAST" '$1 + 0 > o { print $1 + 0 }' | sort -n >"$WORK/files.txt"
one -c "SELECT version_id FROM goose_db_version WHERE is_applied AND version_id > $OLD_LAST GROUP BY version_id ORDER BY version_id" >"$WORK/applied.txt"
echo >>"$WORK/applied.txt"
sed -i.bak '/^$/d' "$WORK/applied.txt"
diff "$WORK/files.txt" "$WORK/applied.txt" >/dev/null || {
	diff "$WORK/files.txt" "$WORK/applied.txt" >&2 || true
	die "the applied versions above $OLD_LAST are not the files on disk (files < > applied)"
}
NEW_HEAD=$(tail -1 "$WORK/files.txt")
N_FAZ=$(wc -l <"$WORK/files.txt" | tr -d ' ')
[ "$(one -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")" -eq "$NEW_HEAD" ] || die "the database is not at the new head $NEW_HEAD"
say "applied $N_FAZ migrations above $OLD_LAST ($(head -1 "$WORK/files.txt")..$NEW_HEAD), each one a file on disk"

# ==================================================================================================
# the servers and the tap
# ==================================================================================================
start_server() { # binary port label
	local bin=$1 port=$2 label=$3 i
	SERVER_LOG=$WORK/server-$label.log
	(
		exec env -i PATH="$PATH" HOME="$HOME" TZ=UTC TAPPA_ADDR="127.0.0.1:$port" TAPPA_BASE_URL="http://localhost:$port" \
			bash -c 'set -a; . "$1"; set +a; exec "$2"' _ "$ENVF" "$bin"
	) >"$SERVER_LOG" 2>&1 &
	SERVER_PID=$!
	for i in $(seq 1 60); do
		if ! kill -0 "$SERVER_PID" 2>/dev/null; then
			wait "$SERVER_PID" || true
			SERVER_PID=
			die "the $label binary exited during start-up (log above)"
		fi
		if [ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$port/readyz" || true)" = 200 ]; then
			say "the $label binary answers /readyz 200 after ${i}s"
			return 0
		fi
		sleep 1
	done
	die "the $label binary did not answer /readyz 200 within 60 s"
}

# mint_session LABEL EMPLOYEE: a session row for the employee (the one shortcut, header), the token into
# $WORK/LABEL.cookie as a curl config line. The HMAC key is read from the env file by python, never argv.
mint_session() {
	local label=$1 emp=$2 hash
	python3 -I - "$ENVF" "$WORK/$label.cookie" "$WORK/$label.hash" <<'PY'
import base64, hashlib, hmac, os, secrets, sys
env = dict(l.rstrip("\n").split("=", 1) for l in open(sys.argv[1]) if "=" in l)
key = base64.b64decode(env["TAPPA_SESSION_HMAC_KEY"])
tok = base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode()
for path, v in ((sys.argv[2], 'header = "Cookie: tappa_session=%s"\n' % tok),
                (sys.argv[3], hmac.new(key, tok.encode(), hashlib.sha256).hexdigest())):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.write(fd, v.encode())
    os.close(fd)
PY
	hash=$(cat "$WORK/$label.hash")
	printf "INSERT INTO sessions (tenant_id, employee_id, token_hash) VALUES ('%s', '%s', '%s');\n" "$TENANT" "$emp" "$hash" |
		sql >/dev/null || die "the $label session row was refused"
}

# tap PORT LABEL EMPLOYEE: one NFC tap through GET /t and POST /api/checkin; one more transactions row.
tap() {
	local port=$1 label=$2 emp=$3 base last ctr mac key code before after mine verdict
	base=http://localhost:$port
	mint_session "$label" "$emp"
	last=$(one -c "SELECT last_ctr FROM tags WHERE uid = '$TAG_UID'")
	ctr=$(printf '%06X' $((last + 1)))
	key=$(printf '%s' "$SEED_LABEL$TAG_UID" | openssl dgst -sha256 -r | cut -c1-32)
	mac=$(sdmmac "$key" "$TAG_UID" "$ctr")
	before=$(one -c "SELECT count(*) FROM transactions")
	code=$(curl -sS -K "$WORK/$label.cookie" -o "$WORK/$label.tap.html" -w '%{http_code}' "$base/t?tag=$TAG_UID&ctr=$ctr&cmac=$mac")
	[ "$code" = 200 ] || die "$label: GET /t answered $code, want 200 (the tap page)"
	field "$WORK/$label.tap.html" ctx >"$WORK/$label.ctx"
	[ -s "$WORK/$label.ctx" ] || die "$label: the tap page carries no signed context (no ctx field): it is not the tap screen"
	code=$(curl -sS -K "$WORK/$label.cookie" -o "$WORK/$label.result.html" -w '%{http_code}' -X POST "$base/api/checkin" --data-urlencode "ctx@$WORK/$label.ctx")
	case $code in 2?? | 303) ;; *) die "$label: POST /api/checkin answered $code" ;; esac
	after=$(one -c "SELECT count(*) FROM transactions")
	[ "$after" -eq $((before + 1)) ] || die "$label: transactions went $before -> $after, want exactly one more"
	mine=$(one -c "SELECT count(*) FROM transactions WHERE tenant_id = '$TENANT' AND employee_id = '$emp' AND tag_uid = '$TAG_UID' AND ctr = $((last + 1)) AND channel = 'nfc' AND sun_valid")
	[ "$mine" -eq 1 ] || die "$label: the new row is not this employee's NFC tap at counter $((last + 1)) with a valid SUN"
	[ "$(one -c "SELECT last_ctr FROM tags WHERE uid = '$TAG_UID'")" -eq $((last + 1)) ] || die "$label: the plaque's counter did not advance"
	verdict=$(one -c "SELECT verdict || ' ' || type FROM transactions WHERE tenant_id = '$TENANT' AND employee_id = '$emp' AND ctr = $((last + 1))")
	say "$label tap recorded: transactions $before -> $after (verdict, direction: $verdict; counter $last -> $((last + 1)))"
}

# Two people who have no record yet, so the person debounce (§5 row 5) cannot make either tap 'ignored'.
mapfile -t PEOPLE < <(one -c "SELECT e.id FROM employees e
  WHERE e.tenant_id = '$TENANT' AND e.status = 'active' AND e.activated_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM transactions x WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id)
  ORDER BY e.id LIMIT 2")
[ "${#PEOPLE[@]}" -eq 2 ] || die "the seed has fewer than two active employees without a record in the plaque's business"
E_NEW=${PEOPLE[0]}
E_OLD=${PEOPLE[1]}

# ==================================================================================================
lap "5. the NEW binary: start, tap, the actorless rows, stop"
# ==================================================================================================
start_server "$WORK/tappa-new" "$NEW_PORT" new
tap "$NEW_PORT" new "$E_NEW"

# THE ROWS THE NEW CODE WRITES WITHOUT AN ACTOR, one of each kind, in the new writers' column shape (the
# coordinator's addition: 00176, 00178 and 00180 drop NOT NULL on an actor column). Written as the owner:
# the product's writers run inside a /v1 write or an employee's request with switches (parity, the RMS
# connection, an API key) this drill does not turn on. The column lists are the writers' own; the one column
# added is `source`, which the product never names because its DEFAULT reads the /v1 runner's marker -- the
# value written here is the one that DEFAULT gives inside a /v1 write ('api'). The owner role passes the
# tappa_app-only belts; every CHECK, FK and every-role trigger still runs.
#   week lock   db/queries/worklock.sql InsertWorkWeekLock (internal/domain/worklock/lock.go), actor_id NULL,
#               source 'api' (00176 work_week_locks_panel_names_an_actor); no snapshot rows (an empty unit's lock)
#   plan slice  db/queries/apishifts.sql InsertAPIReplaceDaysEntry -> InsertAPIPlannedShift -> InsertAPIShiftLogChild
#               (internal/domain/shifts/replace.go, connected.go), created_by NULL, source 'api' (00178)
#   leave       db/queries/leave.sql InsertLeaveRequest (internal/domain/leave/request.go): origin 'employee',
#               born 'pending', created_by NULL, requester_link NULL (00180)
faz_d_count() { # TENANT -> the README's locked unit-week count for that business
	local out
	out=$(printf '%s\n' "$FAZ_D_COUNT" | sql -v tenant_id="$1") || die "Faz D's count block failed for a business"
	[ "${out%%$'\n'*}" = "the business is found" ] || die "Faz D's count block did not find the business"
	printf '%s\n' "${out##*$'\n'}"
}
LOCK_WEEK=$(one -c "SELECT (date_trunc('week', now() AT TIME ZONE 'UTC')::date - 28)::text")
PLAN_DAY=$(one -c "SELECT (date_trunc('week', now() AT TIME ZONE 'UTC')::date + 15)::text")
LEAVE_DAY=$(one -c "SELECT (date_trunc('week', now() AT TIME ZONE 'UTC')::date + 22)::text")
[ "$(faz_d_count "$TENANT")" -eq 0 ] || die "a week is already locked before the drill locks one"
sql >/dev/null <<SQL || die "the 'api' week lock (00176 shape) was refused"
INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
VALUES ('$TENANT', '$LOCATION', NULL, '$LOCK_WEEK', 'lock', NULL, 'api');
SQL
[ "$(faz_d_count "$TENANT")" -eq 1 ] || die "Faz D's count does not read the 'api' lock (positive control: want 1)"
sql >/dev/null <<SQL || die "the 'api' week unlock (00176 shape) was refused"
INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
VALUES ('$TENANT', '$LOCATION', NULL, '$LOCK_WEEK', 'unlock', NULL, 'api');
SQL
[ "$(faz_d_count "$TENANT")" -eq 0 ] || die "Faz D's count does not read 0 after the unlock"
sql >/dev/null <<SQL || die "the 'api' plan slice (00178 shape) was refused"
BEGIN;
INSERT INTO shift_log (tenant_id, kind, location_id, department_id, source)
VALUES ('$TENANT', 'replace_days', '$LOCATION', NULL, 'api')
RETURNING id AS parent_id \gset
INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, source)
VALUES ('$TENANT', '$E_NEW', '$LOCATION', NULL, '$PLAN_DAY', '09:00', '17:00', 'api')
RETURNING id AS shift_id \gset
INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, source)
VALUES ('$TENANT', :'parent_id', 'created', '$LOCATION', NULL, :'shift_id', 'api');
COMMIT;
SQL
sql >/dev/null <<SQL || die "the employee's leave request (00180 shape) was refused"
INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, requester_link)
VALUES ('$TENANT', '$E_NEW', 'annual', '$LEAVE_DAY', '$LEAVE_DAY', 'pending', 'employee', NULL);
SQL
ACTORLESS=$(one -c "SELECT (SELECT count(*) FROM work_week_locks WHERE actor_id IS NULL) || ' ' ||
  (SELECT count(*) FROM planned_shifts WHERE created_by IS NULL) || ' ' ||
  (SELECT count(*) FROM shift_log WHERE created_by IS NULL) || ' ' ||
  (SELECT count(*) FROM leave_records WHERE created_by IS NULL)")
[ "$ACTORLESS" = "2 1 2 1" ] || die "the actorless rows are not what was written (week locks, plan slices, plan log, leave): $ACTORLESS"
say "actorless rows in place -- work_week_locks 2 (lock + unlock), planned_shifts 1, shift_log 2, leave_records 1"
[ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$NEW_PORT/readyz")" = 200 ] || die "the new binary stopped answering /readyz"
NEW_ERRORS=$(grep -c 'level=ERROR' "$SERVER_LOG" || true)
stop_server
say "the new binary stopped cleanly ($NEW_ERRORS ERROR log lines)"

# ==================================================================================================
lap "6. the README's binary-rollback preconditions, cut out of the README"
# ==================================================================================================
out=$(printf '%s\n' "$FAZ_A_COUNT" | sql) || die "Faz A step 1 failed"
[ -z "$out" ] || die "Faz A step 1: there are 'locations' managers ($out); step 2 would have to run first"
out=$(printf '%s\n' "$FAZ_A_VERIFY" | sql) || die "Faz A step 3 failed"
[ "$(printf '%s' "$out" | tr '\n' ' ')" = "0 0 0" ] || die "Faz A step 3 does not read 0 0 0: $(printf '%s' "$out" | tr '\n' ' ')"
for t in $(one -c "SELECT id FROM tenants ORDER BY id"); do
	[ "$(faz_d_count "$t")" -eq 0 ] || die "Faz D: a business has a locked unit-week; unlock before the rollback"
done
out=$(printf '%s\n' "$FAZ_F_SWITCHES" | sql) || die "Faz F's switch count failed"
[ "$out" = "0|0" ] || die "Faz F's switch count does not read 0 / 0: $out"
say "Faz A steps 1 and 3: no 'locations' manager, invite or session (0 0 0); Faz D: 0 locked unit-weeks in every business; Faz F switches 0 / 0"

# ==================================================================================================
lap "7. the OLD binary on the migrated database: start, tap, panel, employee page, log"
# ==================================================================================================
[ "$(one -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")" -eq "$NEW_HEAD" ] || die "the database moved"
start_server "$WORK/tappa-old" "$OLD_PORT" old
say "the old binary (last migration $OLD_LAST) started against a database at $NEW_HEAD"
tap "$OLD_PORT" old "$E_OLD"

# The panel, signed in as the business's owner (the seed's documented dev-only password), and every /admin page
# linked from the page the sign-in lands on and from the pages those link to (GET only; sign-out and sign-in pages
# are left out). The landing page is read from the sign-in's own Location, never assumed: the first run (51983345290)
# asked for /admin/dashboard, which the old release does not route.
BASE=http://localhost:$OLD_PORT
JAR=$WORK/panel.cookies
one -c "SELECT email FROM admin_users WHERE tenant_id = '$TENANT' AND role = 'owner' AND status = 'active' ORDER BY created_at, id LIMIT 1" >"$WORK/owner-email"
[ -s "$WORK/owner-email" ] || die "the business has no active owner to sign in as"
curl -sS -c "$JAR" -b "$JAR" -o "$WORK/login.html" "$BASE/admin/login"
field "$WORK/login.html" csrf >"$WORK/csrf"
[ -s "$WORK/csrf" ] || die "the old sign-in page has no csrf field"
code=$(curl -sS -c "$JAR" -b "$JAR" -H "Origin: $BASE" -o "$WORK/login2.html" -D "$WORK/login2.h" -w '%{http_code}' -X POST "$BASE/admin/login" \
	--data-urlencode csrf@"$WORK/csrf" --data-urlencode email@"$WORK/owner-email" --data-urlencode password@"$OLD_PW")
[ "$code" = 303 ] || die "the old panel's sign-in answered $code, want 303"
# location HEADERS: the path of a response's Location (scheme and host dropped), no newline.
location() { awk 'tolower($1) == "location:" { v = $2; sub(/\r$/, "", v); sub(/^https?:\/\/[^\/]*/, "", v); printf "%s", v; exit }' "$1"; }
LANDING=$(location "$WORK/login2.h")
if [ "${LANDING%%\?*}" = /admin/login/choose ]; then
	curl -sS -c "$JAR" -b "$JAR" -o "$WORK/choose.html" "$BASE/admin/login/choose"
	field "$WORK/choose.html" csrf >"$WORK/csrf"
	code=$(curl -sS -c "$JAR" -b "$JAR" -H "Origin: $BASE" -o /dev/null -D "$WORK/choose.h" -w '%{http_code}' -X POST "$BASE/admin/login/choose" \
		--data-urlencode csrf@"$WORK/csrf" --data-urlencode "tenant_id=$TENANT")
	[ "$code" = 303 ] || die "the old panel's business choice answered $code, want 303"
	LANDING=$(location "$WORK/choose.h")
fi
case $LANDING in /admin*) ;; *) die "the old panel's sign-in did not land on a panel page (Location: ${LANDING:-none})" ;; esac
say "the old panel's sign-in lands on $LANDING"
printf '%s\n/admin\n' "$LANDING" | awk '!seen[$0]++' >"$WORK/queue"
: >"$WORK/seen"
: >"$WORK/crawl"
n=0
while [ "$n" -lt 80 ]; do
	p=$(sed -n "$((n + 1))p" "$WORK/queue")
	[ -n "$p" ] || break
	n=$((n + 1))
	code=$(curl -sS -c "$JAR" -b "$JAR" -o "$WORK/page.html" -w '%{http_code}' "$BASE$p" || echo 000)
	printf '%s %s\n' "$code" "$p" >>"$WORK/crawl"
	[ "$code" = 200 ] || continue
	awk '{ while (match($0, /href="\/admin[^"#]*/)) { print substr($0, RSTART + 6, RLENGTH - 6); $0 = substr($0, RSTART + RLENGTH) } }' \
		"$WORK/page.html" | sed 's/&amp;/\&/g' | sort -u | while read -r link; do
		case $link in *logout* | *signout* | /admin/login*) continue ;; esac
		grep -qxF "$link" "$WORK/queue" || printf '%s\n' "$link" >>"$WORK/queue"
	done
done
code=$(curl -sS -K "$WORK/old.cookie" -o /dev/null -w '%{http_code}' "$BASE/me/hours")
printf '%s %s\n' "$code" "/me/hours (the employee's own page)" >>"$WORK/crawl"
cat "$WORK/crawl"
FIVE=$(awk '$1 >= 500 || $1 == "000"' "$WORK/crawl")
[ -z "$FIVE" ] || die "the old binary answered a 5xx (or no answer) on: $FIVE"
OK_PAGES=$(awk '$1 == 200' "$WORK/crawl" | wc -l | tr -d ' ')
[ "$OK_PAGES" -ge 5 ] || die "only $OK_PAGES pages answered 200: the sign-in did not reach the panel, so the crawl proves nothing"
say "old panel crawl: $n /admin pages + /me/hours, $OK_PAGES answered 200, no 5xx"

sleep 5
kill -0 "$SERVER_PID" 2>/dev/null || die "the old binary died"
OLD_ERRORS=$(grep 'level=ERROR' "$SERVER_LOG" || true)
[ -z "$OLD_ERRORS" ] || {
	printf '%s\n' "$OLD_ERRORS" >&2
	die "the old binary logged ERROR lines against the migrated schema"
}
stop_server
say "the old binary logged no ERROR line and stopped cleanly"

lap "DONE: $N_FAZ migrations above $OLD_LAST applied over the old seed; the new binary and then the old one each recorded a tap on the database at $NEW_HEAD"
