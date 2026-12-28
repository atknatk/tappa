#!/usr/bin/env bash
# Tappa -- the rollback drill on synthetic data (deploy/README.md, Faz F "Geri alma provası", the
# "CI provası" note under it; workflow .github/workflows/rollback-drill.yml).
#
# WHAT IT PROVES, in the order production would live it:
#   1. the OLD release (ROLLBACK_OLD_SHA, `main`'s tree, last migration ROLLBACK_OLD_LAST) is built and its
#      own migrations bring a fresh compose database to its version; the OLD release's own demo seed is
#      loaded there -- data written in the old shape, as production's is;
#   2. the NEW tree (this checkout) migrates that database to its head: every file above the old version,
#      each one counted against the files on disk -- over production's ops-role default ACL (scoped-access.sql's
#      ALTER DEFAULT PRIVILEGES), and 00189's result is measured: neither ops role reaches transaction_voids.reason or
#      business_deletion_requests.confirm_to, both read every other column (Q13 Parti 28);
#   3. the NEW binary starts, answers /readyz and records one NFC tap through the real path (GET /t ->
#      POST /api/checkin: sun.Verify, the atomic counter, tap.Decide, one transactions row);
#   4. while it runs, the rows the new code writes with NO actor are put in place, one of each kind, in
#      the new writers' column shape (see write_actorless_rows): an 'api' week lock and its unlock (00176),
#      an 'api' plan slice with its log entries (00178), an employee's own leave request (00180); and a
#      connected app's grant carrying the scopes 00167/00173/00175/00176/00177 added, which the old
#      release's Developers section reads; and the Q13 rows (00181-00187), one of each kind: an anonymised person,
#      (the new panel's own anonymise step), an app password with its links, a 'password' invitation, an open and an
#      approved business deletion request
#      (the owner's /account-deletion path, the operator's op_approve_business_deletion), an erased membership and
#      a linked row archived under the erasure source -- the README's two Q13 counts read 0 0 before and 1 1 after;
#   5. the NEW binary stops; the README's binary-rollback preconditions are run, cut out of the README
#      itself: Faz A steps 1 and 3 (00136's scope rows), Faz D's locked-week count per business (with a
#      positive control: 1 while the 'api' lock stands, 0 after its unlock) and Faz F's switch count;
#   6. the OLD binary starts against the SAME database, which is ahead of it; it answers /readyz, records
#      a tap (one more transactions row, counted as the owner) and serves the panel: a crawl of every /admin
#      link it can reach from where the sign-in lands (one sample per path and query key, no cap left with
#      links queued), then the old panel's FULL page list Y -- every GET route of the old router that renders a
#      page under /admin, classified against the router itself (Y, excluded with a reason, or outside /admin),
#      plus /me/hours with the business's My hours switch on (the old release's own column) -- each one
#      requested and required to answer 200 ("X of Y"); any 4xx or 5xx in the crawl fails the drill too. The
#      Developers section and the consent page must name the connected app. The mailed-link pages are in Y
#      with per-run tokens in the old release's own format (a live invitation row for /admin/invite, whose GET
#      reads the database); the excluded addresses are probed and must not answer a 5xx. It logs no ERROR line.
#      Both binaries run with TAPPA_ADMIN_IDENTITY=on, production's value (deploy/k8s/05-config.yaml).
#   7. the OLD binary WRITES on that database, each through its own pages and checked by status, by the rows read back
#      and by its log: (1) the invitation accepted with a new password (an active manager with an identity is born);
#      (2) its real reset request, the link mailed to the drill's loopback relay, spent with another new password, and a
#      sign-in with that password into the panel; (3) the same employee's second tap past the server-time debounce, so
#      its pair is 'in out'. A write the new schema refuses stops the drill as a ROLLBACK BLOCKER naming the rule.
#      Before the writes, its own pages over the Q13 rows (E4): each card 200, the suspended business's strip, its
#      Managers page with the erased membership, its write answered 403. After them, write (4): the ROLLBACK COST over
#      an anonymised row (E5) -- the old tree's employee writers inventoried, the two its panel offers run, and every
#      identifying column counted -- printed as named cost lines; since 00188 the two panel writes are REFUSED by the
#      schema (each a 500 whose log names SQLSTATE 23514 and the belt's sentence, never the posted value; 0 columns
#      written), and a write that gets through fails the drill; and write (5): the old re-invitation of the
#      'password'-invited person, its row's origin and what it does to that invitation, which fails the drill only on
#      a 5xx or an ERROR line.
#
# CI ONLY: the database is the dev compose project ("tappa": the Makefile's fixed -p, docker-compose.yml's
# container name tappa-db and host port 5432), so the drill refuses to run unless CI=true. A different
# project name alone would not help: the container name and the port would still collide with a
# developer's dev database.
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
# old tree's test/fixtures/ids.go at run time. The invitee's two passwords are generated per run into mode-600 files;
# the mailed reset link is read out of the relay's mode-600 message file into another, and none of them is printed.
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
[ "${CI:-}" = true ] || die "this drill runs in CI only (CI=true): it migrates and seeds the dev compose project 'tappa', which on a developer's machine is the dev database"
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
SINK_PID=
ERASER= # step 5's helper directory inside the checkout; on_exit removes it on a red run too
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
	if [ -n "$SINK_PID" ]; then
		kill -TERM "$SINK_PID" 2>/dev/null || true
		wait "$SINK_PID" 2>/dev/null || true
	fi
	if [ "$rc" -ne 0 ] && [ -f "$WORK/smtp.log" ]; then
		# The sink's own log: connections and message sizes, never a message or a credential.
		echo "rollback-drill: the drill relay's log:" >&2
		tail -n 40 "$WORK/smtp.log" >&2 || true
	fi
	if [ "$rc" -ne 0 ] && [ -n "$SERVER_LOG" ] && [ -f "$SERVER_LOG" ]; then
		# The product's logs carry no secret (CLAUDE.md §7); the tail is what explains a red run.
		echo "rollback-drill: the last server log lines ($SERVER_LOG):" >&2
		tail -n 60 "$SERVER_LOG" >&2 || true
	fi
	# The old tree's worktree and the work directory (per-run keys, the panel password, the session tokens)
	# go with the run, red or green. The pattern is mktemp's own, so an unset WORK removes nothing.
	if [ -d "$OLD" ]; then git -C "$NEW" worktree remove --force "$OLD" >/dev/null 2>&1 || true; fi
	case $ERASER in "$NEW"/_rollbackdrill) rm -rf -- "$ERASER" ;; esac
	case $WORK in */tappa-rollback-drill.??????) rm -rf -- "$WORK" ;; esac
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
# sql_quiet LABEL: stdin to psql as the owner, for the two writes whose input carries a credential (a token's
# hash, the wrapped plaque keys). psql's answer goes to a file and only the SQLSTATE is printed: a statement
# echoed into the log of a public repository's CI would carry what it wrote.
sql_quiet() {
	local err=$WORK/psql-quiet.err state
	if ! { printf '\\set VERBOSITY sqlstate\n'; cat; } | sql >/dev/null 2>"$err"; then
		state=$(awk '/ERROR:/ { print $NF; exit }' "$err")
		rm -f -- "$err"
		die "$1 was refused (SQLSTATE ${state:-unknown})"
	fi
	rm -f -- "$err"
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
cut_sql Q13_ANONYMISED '**Q13 sayımı 1 — anonimleştirilmiş kişiler (salt okuma).**'
cut_sql Q13_DELETIONS '**Q13 sayımı 2 — onaylı ve açık işletme silme talepleri (salt okuma).**'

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
say "six runbook blocks cut out; the SUN recipe reproduces the known vector"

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

# THE DRILL'S OWN MAIL RELAY (write 2 below: the old binary's real reset request mails its link, and a finished reset
# mails the "password changed" notice). The transport speaks STARTTLS only and verifies the relay against the system
# roots (ADR 0022 §2: RootCAs is never set), so the relay is a loopback sink (smtp_sink, step 7) with a per-run
# certificate for "localhost", signed by a per-run CA that exists only in $WORK; the env file (read by the two binaries
# and the seed's key loader, nothing else) points SSL_CERT_FILE at that CA. 🔴 DRILL ONLY: in a serving deployment that variable is the private root pool
# ADR 0022 §2 forbids, and cmd/tappa's TestPackaging_NothingMovesTheSystemRoots refuses it in the Dockerfile and the
# manifests. The CA's key never leaves $WORK and dies with the run.
TLSD=$WORK/tls
SMTP_PORT=2587
mkdir -m 700 "$TLSD"
(
	umask 077
	openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=Rollback drill CA" -keyout "$TLSD/ca.key" -out "$TLSD/ca.pem" \
		-addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign
	openssl req -newkey rsa:2048 -nodes -subj "/CN=localhost" -keyout "$TLSD/relay.key" -out "$TLSD/relay.csr"
	printf 'subjectAltName=DNS:localhost\nbasicConstraints=CA:FALSE\nextendedKeyUsage=serverAuth\n' >"$TLSD/relay.ext"
	openssl x509 -req -days 1 -in "$TLSD/relay.csr" -CA "$TLSD/ca.pem" -CAkey "$TLSD/ca.key" -CAcreateserial \
		-extfile "$TLSD/relay.ext" -out "$TLSD/relay.pem"
) >"$WORK/tls.log" 2>&1 || {
	cat "$WORK/tls.log" >&2
	die "the drill relay's certificate could not be made"
}
openssl verify -CAfile "$TLSD/ca.pem" "$TLSD/relay.pem" >/dev/null || die "the drill relay's certificate does not verify under its CA"

(
	umask 077
	{
		echo "TAPPA_ENV=dev"
		echo "TAPPA_LOG_LEVEL=info"
		echo "TAPPA_RETENTION_YEARS=2"
		echo "TAPPA_ADMIN_IDENTITY=on" # production's value (deploy/k8s/05-config.yaml): the gated panel pages mount
		# Reset links by e-mail, production's value: the reset pages are served only while a link can be delivered. The
		# relay is the drill's loopback sink (above); its account is per-run random and the sink accepts any. Invitations
		# stay on the panel channel (production: email), so no queued employee invitation sends.
		echo "TAPPA_RESET_DELIVERY=email"
		echo "TAPPA_SMTP_HOST=localhost"
		echo "TAPPA_SMTP_PORT=$SMTP_PORT"
		echo "TAPPA_SMTP_USERNAME=drill-$(openssl rand -hex 8)"
		echo "TAPPA_SMTP_PASSWORD=$(openssl rand -hex 24)"
		echo "TAPPA_MAIL_FROM=no-reply@example.invalid"
		echo "SSL_CERT_FILE=$TLSD/ca.pem"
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
) | sql_quiet "the old release's seed keys" || die "the old release's seed keys did not load"
TENANT=$(one -c "SELECT tenant_id FROM tags WHERE uid = '$TAG_UID' AND status = 'active' AND location_id IS NOT NULL")
[ -n "$TENANT" ] || die "the seed has no active, mounted plaque $TAG_UID"
LOCATION=$(one -c "SELECT location_id FROM tags WHERE uid = '$TAG_UID'")
say "database at $OLD_LAST with the old seed: $(one -c "SELECT count(*) FROM transactions") transactions, $(one -c "SELECT count(*) FROM employees") employees"
# PRODUCTION'S OPS-ROLE DEFAULT ACL (00189; ADR 0048, deploy/db/scoped-access.sql). Production carries the file's default
# privileges since 2026-11-17, so every table the new tree's migrations create is born with table-level SELECT for the two human
# ops roles -- 00147's transaction_voids and 00185's business_deletion_requests included. The compose database has the roles
# (scripts/db-init/01-roles.sql) and none of their grants, so the drill puts back the file's own line, here, before step 4:
# without it 00189 would meet roles that hold nothing and the drill would prove nothing about it.
one -c "SELECT count(*) FROM pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite')" | grep -qx 2 ||
	die "the compose database lacks tappa_readonly or tappa_readwrite (scripts/db-init/01-roles.sql creates both)"
sql -c "ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite" >/dev/null ||
	die "could not put production's ops-role default privileges in place"
say "production's ops-role default ACL in place (SELECT on new tables for tappa_readonly, tappa_readwrite), as before 00189's deploy"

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
# 00189 over that default ACL: neither ops role holds any verb on transaction_voids.reason or business_deletion_requests.confirm_to,
# both read every other column of the two tables, and -- the anti-vacuity -- the default ACL did reach a new table 00189 leaves
# alone (work_week_locks, 00161: table-level SELECT for both). Asked as the owner from the catalogue, then as each role.
if [ -n "$(sed -n '/^189$/p' "$WORK/files.txt")" ]; then
	OPS_REACH=$(one -c "SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		CROSS JOIN (VALUES ('public.transaction_voids', 'reason'), ('public.business_deletion_requests', 'confirm_to')) f(tab, col)
		CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) v(p)
		WHERE has_column_privilege(r.n, f.tab::regclass, f.col, v.p)")
	OPS_OTHER=$(one -c "SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		CROSS JOIN (VALUES ('public.transaction_voids', 'reason'), ('public.business_deletion_requests', 'confirm_to')) f(tab, col)
		JOIN pg_attribute a ON a.attrelid = f.tab::regclass AND a.attname <> f.col AND a.attnum > 0 AND NOT a.attisdropped
		WHERE NOT has_column_privilege(r.n, a.attrelid, a.attnum, 'SELECT')")
	OPS_CONTROL=$(one -c "SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		WHERE EXISTS (SELECT 1 FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) x
		               WHERE c.oid = 'public.work_week_locks'::regclass AND x.grantee = r.n::regrole AND x.privilege_type = 'SELECT')")
	[ "$OPS_CONTROL" = 2 ] || die "00189: the default ACL reached work_week_locks for $OPS_CONTROL of the two ops roles, want 2 -- the drill did not build production's shape"
	[ "$OPS_REACH" = 0 ] || die "00189: $OPS_REACH privileges of the two ops roles reach transaction_voids.reason or business_deletion_requests.confirm_to, want 0"
	[ "$OPS_OTHER" = 0 ] || die "00189: the two ops roles cannot read $OPS_OTHER other column(s) of the two tables, want 0"
	for role in tappa_readonly tappa_readwrite; do
		if sql -c "BEGIN; SET LOCAL ROLE $role; SELECT reason FROM public.transaction_voids LIMIT 0; ROLLBACK" >/dev/null 2>&1; then
			die "00189: $role read transaction_voids.reason"
		fi
		if sql -c "BEGIN; SET LOCAL ROLE $role; SELECT confirm_to FROM public.business_deletion_requests LIMIT 0; ROLLBACK" >/dev/null 2>&1; then
			die "00189: $role read business_deletion_requests.confirm_to"
		fi
		sql -c "BEGIN; SET LOCAL ROLE $role; SELECT id, voided_by, created_at FROM public.transaction_voids LIMIT 0;
			SELECT id, requested_at, completed_at FROM public.business_deletion_requests LIMIT 0; ROLLBACK" >/dev/null ||
			die "00189: $role cannot read the two tables' other columns"
	done
	say "00189: over production's default ACL the two ops roles hold 0 privileges on reason and confirm_to, read every other column of both tables, and the default ACL reached work_week_locks for both (control)"
else
	die "the new tree has no 00189 (Q13 Parti 28): the drill's ops-role step has nothing to measure"
fi

# ==================================================================================================
# the servers and the tap
# ==================================================================================================
start_server() { # binary port label [NAME=VALUE ...]: the extra settings go to this binary alone, not to the env file
	local bin=$1 port=$2 label=$3 i
	shift 3
	SERVER_LOG=$WORK/server-$label.log
	(
		exec env -i PATH="$PATH" HOME="$HOME" TZ=UTC TAPPA_ADDR="127.0.0.1:$port" TAPPA_BASE_URL="http://localhost:$port" "$@" \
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
		sql_quiet "the $label session row"
}

# smtp_sink: the drill's loopback relay (step 1's certificate), started before the old binary. It speaks just enough
# SMTP for internal/mail's client -- EHLO, STARTTLS (required), AUTH PLAIN (any account), MAIL, RCPT, DATA, QUIT -- and
# writes each message, as received, to its own mode-600 file in $MAILD. Its log ($WORK/smtp.log) names connections and
# message sizes only: never an address, a credential or a line of a message (the reset link is a §7 secret).
MAILD=$WORK/mail
smtp_sink() {
	mkdir -m 700 "$MAILD"
	python3 -I - "$SMTP_PORT" "$TLSD/relay.pem" "$TLSD/relay.key" "$MAILD" "$WORK/smtp.log" <<'PY' &
import os, socket, ssl, sys, threading
port, cert, key, maild, logf = int(sys.argv[1]), sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5]
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert, key)
lock = threading.Lock()
count = [0]
def log(msg):
    with lock:
        with open(logf, "a") as f:
            f.write(msg + "\n")
def serve(raw):
    conn, tls = raw, False
    rf = conn.makefile("rb")
    def say(line):
        conn.sendall(line.encode("ascii") + b"\r\n")
    try:
        say("220 localhost rollback-drill relay")
        while True:
            line = rf.readline(4096)
            if not line:
                return
            verb = line.strip().decode("ascii", "replace").upper()
            if verb.startswith("EHLO") or verb.startswith("HELO"):
                conn.sendall(b"250-localhost\r\n250 AUTH PLAIN\r\n" if tls else b"250-localhost\r\n250 STARTTLS\r\n")
            elif verb == "STARTTLS" and not tls:
                say("220 2.0.0 ready")
                conn = ctx.wrap_socket(raw, server_side=True)
                rf, tls = conn.makefile("rb"), True
                log("tls up")
            elif verb.startswith("AUTH PLAIN") and tls:
                say("235 2.7.0 accepted")
            elif verb.startswith("MAIL FROM:") or verb.startswith("RCPT TO:") or verb in ("RSET", "NOOP"):
                say("250 2.1.0 ok")
            elif verb == "DATA" and tls:
                say("354 end with <CRLF>.<CRLF>")
                body = []
                while True:
                    l = rf.readline(65536)
                    if not l or l == b".\r\n":
                        break
                    body.append(l[1:] if l.startswith(b"..") else l)
                with lock:
                    count[0] += 1
                    n = count[0]
                path = os.path.join(maild, "msg-%03d.eml" % n)
                fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
                os.write(fd, b"".join(body))
                os.close(fd)
                log("message %d: %d bytes" % (n, sum(len(b) for b in body)))
                say("250 2.0.0 Ok: queued as drill%d" % n)
            elif verb == "QUIT":
                say("221 2.0.0 bye")
                return
            else:
                say("502 5.5.2 not here")
    except Exception as e:  # the class only: an exception's text could carry what was being read
        log("connection failed: %s" % type(e).__name__)
    finally:
        try:
            conn.close()
        except Exception:
            pass
srv = socket.create_server(("127.0.0.1", port))
log("listening")
while True:
    c, _ = srv.accept()
    log("connection")
    threading.Thread(target=serve, args=(c,), daemon=True).start()
PY
	SINK_PID=$!
	local i
	for i in $(seq 1 20); do
		grep -qx listening "$WORK/smtp.log" 2>/dev/null && return 0
		kill -0 "$SINK_PID" 2>/dev/null || die "the drill relay exited during start-up"
		sleep 0.5
	done
	die "the drill relay did not start listening"
}
mail_count() { find "$MAILD" -name 'msg-*.eml' | wc -l | tr -d ' '; }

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

# location HEADERS: the path of a response's Location (scheme and host dropped), no newline.
location() { awk 'tolower($1) == "location:" { v = $2; sub(/\r$/, "", v); sub(/^https?:\/\/[^\/]*/, "", v); printf "%s", v; exit }' "$1"; }

# panel_signin BASE JAR EMAIL_FILE PASSWORD_FILE TENANT TAG: the panel's sign-in as a browser makes it (the page's csrf
# value, Origin, the cookie jar), through the business choice when it is drawn; prints the landing path. The landing is
# read from the sign-in's own Location, never assumed: the first run (51983345290) asked for /admin/dashboard, which the
# old release does not route. Call it as X=$(panel_signin ...): a refusal stops the drill.
panel_signin() {
	local base=$1 jar=$2 ef=$3 pf=$4 tid=$5 tag=$6 code landing
	curl -sS -c "$jar" -b "$jar" -o "$WORK/$tag-login.html" "$base/admin/login"
	field "$WORK/$tag-login.html" csrf >"$WORK/$tag-login.csrf"
	[ -s "$WORK/$tag-login.csrf" ] || die "$tag: the sign-in page has no csrf field"
	code=$(curl -sS -c "$jar" -b "$jar" -H "Origin: $base" -o /dev/null -D "$WORK/$tag-login.h" -w '%{http_code}' -X POST "$base/admin/login" \
		--data-urlencode csrf@"$WORK/$tag-login.csrf" --data-urlencode email@"$ef" --data-urlencode password@"$pf")
	[ "$code" = 303 ] || die "$tag: the panel's sign-in answered $code, want 303"
	landing=$(location "$WORK/$tag-login.h")
	if [ "${landing%%\?*}" = /admin/login/choose ]; then
		curl -sS -c "$jar" -b "$jar" -o "$WORK/$tag-choose.html" "$base/admin/login/choose"
		field "$WORK/$tag-choose.html" csrf >"$WORK/$tag-login.csrf"
		code=$(curl -sS -c "$jar" -b "$jar" -H "Origin: $base" -o /dev/null -D "$WORK/$tag-choose.h" -w '%{http_code}' -X POST "$base/admin/login/choose" \
			--data-urlencode csrf@"$WORK/$tag-login.csrf" --data-urlencode "tenant_id=$tid")
		[ "$code" = 303 ] || die "$tag: the panel's business choice answered $code, want 303"
		landing=$(location "$WORK/$tag-choose.h")
	fi
	case $landing in /admin/login*) die "$tag: the sign-in landed back on the sign-in ($landing)" ;; /admin*) ;; *) die "$tag: the sign-in did not land on a panel page (Location: ${landing:-none})" ;; esac
	printf '%s' "$landing"
}

# form_action FILE PATH: the action of the first form posting to PATH in a panel page -- PATH and its query, which
# carries the form binding (?tb=, ADR 0031 §5.5) -- with &amp; decoded, no newline; nothing when no such form is drawn.
form_action() {
	awk -v p="$2" '{
		pat = "action=\"" p "\\?[^\"]*\""
		if (match($0, pat)) { s = substr($0, RSTART + 8, RLENGTH - 9); gsub(/&amp;/, "\\&", s); printf "%s", s; exit }
	}' "$1"
}
# binding FILE: the first form binding (tb=) in a panel page, no newline. A binding is useless without the session's raw
# cookie (ADR 0031 §5.5 note 2); it is still never printed.
binding() { awk '{ if (match($0, /[?;]tb=[A-Za-z0-9_-]+/)) { printf "%s", substr($0, RSTART + 4, RLENGTH - 4); exit } }' "$1"; }

# Two people who have no record yet, so the person debounce (§5 row 5) cannot make either tap 'ignored'.
mapfile -t PEOPLE < <(one -c "SELECT e.id FROM employees e
  WHERE e.tenant_id = '$TENANT' AND e.status = 'active' AND e.activated_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM transactions x WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id)
  ORDER BY e.id LIMIT 2")
[ "${#PEOPLE[@]}" -eq 2 ] || die "the seed has fewer than two active employees without a record in the plaque's business"
E_NEW=${PEOPLE[0]}
E_OLD=${PEOPLE[1]}

# ==================================================================================================
lap "5. the NEW binary: start, tap, the actorless rows, the Q13 rows, stop"
# ==================================================================================================
# The relay first: the owner's deletion request below mails its receipt through it (the old binary's reset mails too).
# Two settings for the NEW binary alone, on its command line in this drill and nowhere else (DRILL-ONLY: never in a
# manifest, .env.example or the env file the old binary also reads; the old release has neither setting):
#   TAPPA_BUSINESS_DELETION=on  opens /account-deletion's owner form (its shipped value is off), the path the two
#                               deletion requests below are made through;
#   TAPPA_RETENTION_DAYS=30     sets the retention period (config.Retention; production keeps it unset while the Q13
#                               legal gate is closed), which opens the person card's "anonymise" step -- the path (a)
#                               below is made through. 30 is any period: the card's step reads only that one is set.
smtp_sink
start_server "$WORK/tappa-new" "$NEW_PORT" new TAPPA_BUSINESS_DELETION=on TAPPA_RETENTION_DAYS=30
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
# A CONNECTED APP'S GRANT WITH THE SCOPES THE OLD RELEASE DOES NOT KNOW (00167 employment:write, 00173 shifts:read,
# 00175 leave:read, 00176 weeks:write, 00177 shifts:write; punches:read is one it knows). The old release's
# Developers section lists the business's grants (95392f9e db/queries/oauth.sql ListConnectedApps) and names each
# app through resolve_oauth_client. Column sets: the app is op_register_oauth_client's INSERT (00177, its latest body; its operator a
# platform_admins row, 'disabled' so it carries no credential), the grant InsertOAuthGrant's (db/queries/oauth.sql,
# §5.2 step 7), approved by the owner the drill signs in as. The secret hash is random bytes: no secret hashes to it.
OWNER_ID=$(one -c "SELECT id FROM admin_users WHERE tenant_id = '$TENANT' AND role = 'owner' AND status = 'active' ORDER BY created_at, id LIMIT 1")
[ -n "$OWNER_ID" ] || die "the business has no active owner"
DRILL_APP="Rollback drill app"
APP_SCOPES='{employment:write,leave:read,punches:read,shifts:read,shifts:write,weeks:write}'
sql >/dev/null <<SQL || die "the connected app's grant (the new scope set) was refused"
BEGIN;
INSERT INTO platform_admins (email, display_name, status)
VALUES ('rollback-drill-operator@example.invalid', 'Rollback drill operator', 'disabled')
RETURNING id AS operator_id \gset
INSERT INTO oauth_clients (name, redirect_uris, allowed_scopes, secret_hash, secret_hint, created_by)
VALUES ('$DRILL_APP', '{https://drill.example.invalid/callback}', '$APP_SCOPES', '$(openssl rand -hex 32)', 'tt_cs_test_drll', :'operator_id')
RETURNING id AS client_id \gset
INSERT INTO oauth_grants (tenant_id, client_id, scopes, created_by)
VALUES ('$TENANT', :'client_id', '$APP_SCOPES', '$OWNER_ID');
COMMIT;
SQL
say "a connected app's grant with scopes $APP_SCOPES, approved by the business's owner"
ACTORLESS=$(one -c "SELECT (SELECT count(*) FROM work_week_locks WHERE actor_id IS NULL) || ' ' ||
  (SELECT count(*) FROM planned_shifts WHERE created_by IS NULL) || ' ' ||
  (SELECT count(*) FROM shift_log WHERE created_by IS NULL) || ' ' ||
  (SELECT count(*) FROM leave_records WHERE created_by IS NULL)")
[ "$ACTORLESS" = "2 1 2 1" ] || die "the actorless rows are not what was written (week locks, plan slices, plan log, leave): $ACTORLESS"
say "actorless rows in place -- work_week_locks 2 (lock + unlock), planned_shifts 1, shift_log 2, leave_records 1"

# THE Q13 ROWS (00181-00187; docs/legal/q13-gate-draft.md §3, E2), one of each kind, while the new binary runs. The
# README's two Q13 counts read 0 0 first (the negative control) and 1 1 once the rows stand (step 6, the positive one).
# Each kind is made by the product's own path where the drill can drive one, otherwise in its writer's column shape as
# the owner (the actorless rows' rule above):
#   (a) anonymised person   an archived person of the plaque's business is first given what the step must cut: personal
#                           details (00123), an app password and two app links (00182, one spent, one live), a live tap
#                           session and a pending invitation (cutOldBonds revokes and cancels them). Then the REAL step:
#                           the business's owner, signed in to the new panel, opens the person card's "anonymise" page
#                           and posts it with the person's name typed (POST /admin/employees/card/anonymise;
#                           tenant.Staff.Anonymise). Read back: the row, the cut bonds and the product's own
#                           employee.anonymised audit row with its counts.
#   (b) app password        the business's staff_password_signin switch on (00182, off by DEFAULT), an active person's
#                           employee_passwords row (a bcrypt digest of discarded random bytes, pgcrypto's cost 4 --
#                           the CHECK's floor) and two employee_password_links rows (one spent, one live), in the
#                           grant's column lists (INSERT, then used_at alone).
#   (c) 'password' invite   an employee_invites row with origin 'password' (00182; its writer, M16-52, has not landed)
#                           for an invited person, InsertInvite's four columns plus origin.
#   (d) deletion requests   the REAL owner path: GET and POST /account-deletion on the new binary (the owner's proof
#                           with the seed's password, then the business and its typed name) -- open in the plaque's
#                           business, and in the seed's second business the same request then the OPERATOR's
#                           approval, op_approve_business_deletion called as tappa_operator with an operator session
#                           (an active platform_admins row and an MFA-stamped platform_sessions row, written as the owner
#                           -- the drill has no operator sign-in; the existing operator row above is 'disabled'). The
#                           approval suspends the second business (customer_request).
#   (e) erased membership   a head-office manager of the second business with an identity linked to it (the owner's
#                           test fixtures' shape, aiIdentity / aiLink), erased by identity_erase_member as tappa_app in
#                           that business's context (S3's tests), the row's full_name then 'Deleted person' (ADR 0051
#                           B6-M2: tappa_app writes it after the call).
#   (f) 'erasure' archive   an employee row of the second business LINKED to that manager by the new binary's own
#                           panel (POST /admin/account/managers/link as the owner), then archived by store's
#                           DeactivateEmployee after tenant.MarkErasureSource bound the transaction to the approved
#                           request (00187) -- the eraser's one source writer, called from a Go file the drill writes
#                           into the checkout for this one run and removes (the source's name may not appear in this
#                           script: redline R5d). (e) and (f) are one transaction, the S5 eraser's order: the archive,
#                           then the membership.
q13_counts() { # the README's two Q13 counts, "anonymised approved_open"
	local a b
	a=$(printf '%s\n' "$Q13_ANONYMISED" | sql) || die "Q13 count 1 (anonymised people) failed"
	b=$(printf '%s\n' "$Q13_DELETIONS" | sql) || die "Q13 count 2 (approved, open deletion requests) failed"
	printf '%s %s' "$a" "$b"
}
[ "$(q13_counts)" = "0 0" ] || die "the Q13 counts do not read 0 0 before the drill writes a Q13 row (negative control): $(q13_counts)"
[ "$(one -c "SELECT count(*) FROM tenants")" -eq 2 ] || die "the old seed does not hold exactly two businesses"
T2=$(one -c "SELECT id FROM tenants WHERE id <> '$TENANT'")
T2_OWNER=$(one -c "SELECT id FROM admin_users WHERE tenant_id = '$T2' AND role = 'owner' AND status = 'active' ORDER BY created_at, id LIMIT 1")
[ -n "$T2_OWNER" ] || die "the second business has no active owner"
one -c "SELECT email FROM admin_users WHERE id = '$OWNER_ID'" >"$WORK/owner-email"
one -c "SELECT email FROM admin_users WHERE id = '$T2_OWNER'" >"$WORK/t2-owner-email"
[ -s "$WORK/owner-email" ] && [ -s "$WORK/t2-owner-email" ] || die "an owner's sign-in address could not be read"
P_ANON=$(one -c "SELECT id FROM employees WHERE tenant_id = '$TENANT' AND status = 'deactivated' AND anonymised_at IS NULL AND admin_user_id IS NULL ORDER BY id LIMIT 1")
P_PW=$(one -c "SELECT id FROM employees WHERE tenant_id = '$TENANT' AND status = 'active' AND id NOT IN ('$E_NEW', '$E_OLD') ORDER BY id LIMIT 1")
P_INV=$(one -c "SELECT id FROM employees WHERE tenant_id = '$TENANT' AND status = 'invited' ORDER BY id LIMIT 1")
P_LINK=$(one -c "SELECT id FROM employees WHERE tenant_id = '$T2' AND status = 'active' AND admin_user_id IS NULL ORDER BY id LIMIT 1")
[ -n "$P_ANON" ] && [ -n "$P_PW" ] && [ -n "$P_INV" ] && [ -n "$P_LINK" ] ||
	die "the old seed lacks a person the Q13 rows need (archived '$P_ANON', active '$P_PW', invited '$P_INV', second business '$P_LINK')"

# (a) the anonymised person: first what the step finds -- personal details, an app password, a spent and a live link,
# a pending invitation (InsertInvite's columns) -- then a live tap session (mint_session, the drill's one shortcut) ...
sql >/dev/null <<SQL || die "(a) the archived person's personal details, app password, links and invitation were refused"
BEGIN;
INSERT INTO employee_personal_details (tenant_id, employee_id, nickname, phone_primary)
VALUES ('$TENANT', '$P_ANON', 'Drill', '+356 0000 0001');
INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email)
VALUES ('$TENANT', '$P_ANON', crypt(encode(gen_random_bytes(18), 'hex'), gen_salt('bf', 4)), 'rollback-drill-anon@example.invalid');
INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
VALUES ('$TENANT', '$P_ANON', encode(gen_random_bytes(32), 'hex'), 'rollback-drill-anon@example.invalid', now() + interval '1 hour')
RETURNING id AS spent_link \gset
UPDATE employee_password_links SET used_at = now() WHERE tenant_id = '$TENANT' AND id = :'spent_link';
INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
VALUES ('$TENANT', '$P_ANON', encode(gen_random_bytes(32), 'hex'), 'rollback-drill-anon@example.invalid', now() + interval '1 hour');
INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at)
VALUES ('$TENANT', '$P_ANON', encode(gen_random_bytes(32), 'hex'), now() + interval '1 day');
COMMIT;
SQL
mint_session anon "$P_ANON"
A_PRE=$(one -c "SELECT (SELECT count(*) FROM sessions WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON' AND revoked_at IS NULL) || ' ' ||
    (SELECT count(*) FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON' AND used_at IS NULL AND cancelled_at IS NULL AND expires_at > now())")
[ "$A_PRE" = "1 1" ] || die "(a) before the step the person holds '$A_PRE' live sessions and pending invitations, want '1 1'"
A_NAME=$(one -c "SELECT full_name FROM employees WHERE tenant_id = '$TENANT' AND id = '$P_ANON'")
[ -n "$A_NAME" ] || die "(a) the archived person has no name to type"
printf '%s' "$A_NAME" >"$WORK/anon-name"
# ... then the step itself, the owner's press on the new panel.
NEWBASE=http://localhost:$NEW_PORT
NJ1=$WORK/new-t1.cookies
landing=$(panel_signin "$NEWBASE" "$NJ1" "$WORK/owner-email" "$OLD_PW" "$TENANT" new-t1)
code=$(curl -sS -c "$NJ1" -b "$NJ1" -o "$WORK/new-anon.html" -w '%{http_code}' "$NEWBASE/admin/employees/card/anonymise?id=$P_ANON") || code=000
[ "$code" = 200 ] || die "(a) the new panel's anonymise page answered $code, want 200 (TAPPA_RETENTION_DAYS opens it)"
form_action "$WORK/new-anon.html" /admin/employees/card/anonymise >"$WORK/new-anon.action"
[ -s "$WORK/new-anon.action" ] || die "(a) the new panel's anonymise page draws no bound form"
code=$(curl -sS -c "$NJ1" -b "$NJ1" -H "Origin: $NEWBASE" -o /dev/null -D "$WORK/new-anon.h" -w '%{http_code}' -X POST \
	"$NEWBASE$(cat "$WORK/new-anon.action")" --data-urlencode "id=$P_ANON" --data-urlencode confirm_name@"$WORK/anon-name") || code=000
case $(location "$WORK/new-anon.h") in *done=anonymised*) ;; *) code="$code to '$(location "$WORK/new-anon.h")'" ;; esac
[ "$code" = 303 ] || die "(a) the new panel's anonymisation answered $code, want 303 to the card with done=anonymised"
A_STATE=$(one -c "SELECT (e.anonymised_at IS NOT NULL) || ' ' || e.status || ' ' || (e.full_name = 'Anonymised person') || ' ' ||
    (e.email IS NULL AND e.employee_code IS NULL AND e.first_name IS NULL AND e.last_name IS NULL) || ' ' ||
    (SELECT count(*) FROM employee_passwords x WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id) || ' ' ||
    (SELECT count(*) FROM employee_password_links x WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id) || ' ' ||
    (SELECT count(*) FROM employee_personal_details p WHERE p.tenant_id = e.tenant_id AND p.employee_id = e.id
        AND p.nickname IS NULL AND p.phone_primary IS NULL)
  FROM employees e WHERE e.tenant_id = '$TENANT' AND e.id = '$P_ANON'")
[ "$A_STATE" = "true deactivated true true 0 0 1" ] || die "(a) the anonymised person reads back '$A_STATE', want 'true deactivated true true 0 0 1' (marked, archived, placeholder, identifiers cleared, no app password, no app link, personal details kept and cleared)"
# cutOldBonds' effects and the product's own trail row (anonymiseDetail's counts): one row, by the owner.
A_BONDS=$(one -c "SELECT (SELECT count(*) FROM sessions WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON' AND revoked_at IS NULL) || ' ' ||
    (SELECT count(*) FROM sessions WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON' AND revoked_at IS NOT NULL) || ' ' ||
    (SELECT count(*) FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON' AND cancelled_at IS NOT NULL)")
[ "$A_BONDS" = "0 1 1" ] || die "(a) after the step the person's sessions and invitations read '$A_BONDS', want '0 1 1' (no live session, one revoked, one invitation cancelled)"
A_AUDIT=$(one -c "SELECT count(*) || ' ' || coalesce(min(actor_id::text), '-') || ' ' ||
    coalesce(min((detail->>'sessions_revoked') || '/' || (detail->>'invites_cancelled') || '/' ||
                 (detail->>'staff_passwords_removed') || '/' || (detail->>'staff_password_links_removed')), '-') || ' ' ||
    coalesce(min((detail->'fields' ? 'full_name')::text || '/' || (detail->'fields' ? 'phone_primary')::text), '-')
  FROM audit_log WHERE tenant_id = '$TENANT' AND action = 'employee.anonymised' AND target = '$P_ANON'")
[ "$A_AUDIT" = "1 $OWNER_ID 1/1/1/2 true/true" ] || die "(a) the product's employee.anonymised row reads '$A_AUDIT', want '1 $OWNER_ID 1/1/1/2 true/true' (one row by the owner: 1 session revoked, 1 invitation cancelled, 1 app password and 2 links removed; full_name and phone_primary among its fields)"

# (b) an app password and two links of an active person, the business's switch on.
sql >/dev/null <<SQL || die "(b) the app password and its links (00182) were refused"
BEGIN;
UPDATE tenants SET staff_password_signin = true WHERE id = '$TENANT';
INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email)
VALUES ('$TENANT', '$P_PW', crypt(encode(gen_random_bytes(18), 'hex'), gen_salt('bf', 4)), 'rollback-drill-staff@example.invalid');
INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
VALUES ('$TENANT', '$P_PW', encode(gen_random_bytes(32), 'hex'), 'rollback-drill-staff@example.invalid', now() + interval '1 hour')
RETURNING id AS spent_link \gset
UPDATE employee_password_links SET used_at = now() WHERE tenant_id = '$TENANT' AND id = :'spent_link';
INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
VALUES ('$TENANT', '$P_PW', encode(gen_random_bytes(32), 'hex'), 'rollback-drill-staff@example.invalid', now() + interval '1 hour');
COMMIT;
SQL
# (c) a 'password' invitation of an invited person.
sql >/dev/null <<SQL || die "(c) the 'password' invitation (00182) was refused"
INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, origin)
VALUES ('$TENANT', '$P_INV', encode(gen_random_bytes(32), 'hex'), now() + interval '1 day', 'password');
SQL

# (e)'s manager, before (f)'s link: a head-office manager (scope_mode 'all', so Faz A's 'locations' count stays 0) with an
# identity linked to it. The two digests are bcrypt-SHAPED fillers no password hashes to (the tests' opFakeDigest).
sql >/dev/null <<SQL || die "(e) the second business's manager and identity were refused"
BEGIN;
INSERT INTO admin_identities (email, password_hash)
VALUES ('rollback-drill-erased@example.invalid', '\$2a\$12\$' || repeat('d', 53))
RETURNING id AS identity_id \gset
INSERT INTO admin_users (tenant_id, full_name, email, password_hash, role, status, scope_mode)
VALUES ('$T2', 'Rollback drill manager', 'rollback-drill-erased@example.invalid', '\$2a\$12\$' || repeat('d', 53), 'manager', 'active', 'all')
RETURNING id AS member_id \gset
UPDATE admin_users SET identity_id = :'identity_id', linked_via = 'backfill', linked_at = now() WHERE tenant_id = '$T2' AND id = :'member_id';
COMMIT;
SQL
T2_MEMBER=$(one -c "SELECT id FROM admin_users WHERE tenant_id = '$T2' AND email = 'rollback-drill-erased@example.invalid'")
[ -n "$T2_MEMBER" ] || die "(e) the second business's manager is not there"

# (f)'s link, by the new binary's own panel: the second business's owner signs in, reads the Managers page (its form
# binding) and posts the link with the confirmation.
NJ=$WORK/new-t2.cookies
landing=$(panel_signin "$NEWBASE" "$NJ" "$WORK/t2-owner-email" "$OLD_PW" "$T2" new-t2)
code=$(curl -sS -c "$NJ" -b "$NJ" -o "$WORK/new-managers.html" -w '%{http_code}' "$NEWBASE/admin/account/managers") || code=000
[ "$code" = 200 ] || die "(f) the new binary's Managers page answered $code to the second business's owner, want 200"
binding "$WORK/new-managers.html" >"$WORK/new-managers.tb"
[ -s "$WORK/new-managers.tb" ] || die "(f) the new binary's Managers page carries no form binding"
code=$(curl -sS -c "$NJ" -b "$NJ" -H "Origin: $NEWBASE" -o /dev/null -D "$WORK/new-link.h" -w '%{http_code}' -X POST \
	"$NEWBASE/admin/account/managers/link?tb=$(cat "$WORK/new-managers.tb")" \
	--data-urlencode "employee_id=$P_LINK" --data-urlencode "member_id=$T2_MEMBER" --data-urlencode confirm=yes) || code=000
[ "$code" = 303 ] || die "(f) the new binary's link answered $code, want 303"
[ "$(one -c "SELECT count(*) FROM employees WHERE tenant_id = '$T2' AND id = '$P_LINK' AND admin_user_id = '$T2_MEMBER'")" -eq 1 ] ||
	die "(f) the link did not land (303 to '$(location "$WORK/new-link.h")')"

# (d) the deletion requests, the owner's real path: GET /account-deletion (the step cookie, its csrf), step 1 (the
# owner's address and the seed's password), step 2 (the business and its name, typed as the page asks).
ask_deletion() { # TAG EMAIL_FILE TENANT OWNER
	local tag=$1 ef=$2 tid=$3 owner=$4 dj=$WORK/$1-deletion.jar code
	code=$(curl -sS -c "$dj" -b "$dj" -o "$WORK/$tag-del1.html" -w '%{http_code}' "$NEWBASE/account-deletion") || code=000
	[ "$code" = 200 ] || die "(d) $tag: GET /account-deletion answered $code, want 200"
	field "$WORK/$tag-del1.html" csrf >"$WORK/$tag-del1.csrf"
	[ -s "$WORK/$tag-del1.csrf" ] || die "(d) $tag: /account-deletion draws no owner form (TAPPA_BUSINESS_DELETION=on did not open it)"
	code=$(curl -sS -c "$dj" -b "$dj" -H "Origin: $NEWBASE" -o "$WORK/$tag-del2.html" -w '%{http_code}' -X POST "$NEWBASE/account-deletion" \
		--data-urlencode csrf@"$WORK/$tag-del1.csrf" --data-urlencode step=1 \
		--data-urlencode email@"$ef" --data-urlencode password@"$OLD_PW") || code=000
	[ "$code" = 200 ] || die "(d) $tag: the owner's proof (step 1) answered $code, want 200"
	grep -qF "$tid" "$WORK/$tag-del2.html" || die "(d) $tag: step 1 does not offer the business"
	field "$WORK/$tag-del2.html" csrf >"$WORK/$tag-del2.csrf"
	[ -s "$WORK/$tag-del2.csrf" ] || die "(d) $tag: step 1's page carries no csrf value"
	one -c "SELECT name FROM tenants WHERE id = '$tid'" >"$WORK/$tag-del.name"
	code=$(curl -sS -c "$dj" -b "$dj" -H "Origin: $NEWBASE" -o "$WORK/$tag-del3.html" -w '%{http_code}' -X POST "$NEWBASE/account-deletion" \
		--data-urlencode csrf@"$WORK/$tag-del2.csrf" --data-urlencode step=2 \
		--data-urlencode "tenant=$tid" --data-urlencode name@"$WORK/$tag-del.name") || code=000
	[ "$code" = 200 ] || die "(d) $tag: the request (step 2) answered $code, want 200"
	[ "$(one -c "SELECT count(*) FROM business_deletion_requests WHERE tenant_id = '$tid' AND requested_by = '$owner'
	    AND approved_at IS NULL AND completed_at IS NULL AND cancelled_at IS NULL")" -eq 1 ] ||
		die "(d) $tag: the request answered 200 but no open request of the business is there"
}
ask_deletion t1 "$WORK/owner-email" "$TENANT" "$OWNER_ID"
ask_deletion t2 "$WORK/t2-owner-email" "$T2" "$T2_OWNER"
T2_REQUEST=$(one -c "SELECT id FROM business_deletion_requests WHERE tenant_id = '$T2'")
# The operator's approval. The session's token hash is what op_touch_session matches on, so it is the session's
# credential here: it is made in SQL, travels only inside psql, and sql_quiet prints nothing but a refusal's SQLSTATE.
sql_quiet "(d) the operator's approval of the second business's request" <<SQL
BEGIN;
INSERT INTO platform_admins (email, display_name, status, password_hash, totp_secret_sealed)
VALUES ('rollback-drill-approver@example.invalid', 'Rollback drill approver', 'active', '\$2a\$12\$' || repeat('o', 53), decode(repeat('5a', 48), 'hex'))
RETURNING id AS approver_id \gset
SELECT encode(gen_random_bytes(32), 'hex') AS session_hash \gset
INSERT INTO platform_sessions (admin_id, token_hash, mfa_verified_at) VALUES (:'approver_id', :'session_hash', clock_timestamp());
SET LOCAL ROLE tappa_operator;
SELECT public.op_approve_business_deletion(:'session_hash', '$T2'::uuid, '$T2_REQUEST'::uuid);
COMMIT;
SQL
D_STATE=$(one -c "SELECT (SELECT count(*) FROM business_deletion_requests WHERE tenant_id = '$TENANT' AND approved_at IS NULL AND completed_at IS NULL AND cancelled_at IS NULL)
    || ' ' || (SELECT count(*) FROM business_deletion_requests WHERE tenant_id = '$T2' AND approved_at IS NOT NULL AND completed_at IS NULL AND cancelled_at IS NULL)
    || ' ' || (SELECT coalesce(suspension_reason, 'none') FROM tenants WHERE id = '$T2')
    || ' ' || (SELECT (suspended_at IS NULL) FROM tenants WHERE id = '$TENANT')
    || ' ' || (SELECT count(*) FROM operator_audit_log WHERE kind = 'business_deletion_approved' AND target_tenant_id = '$T2')")
[ "$D_STATE" = "1 1 customer_request true 1" ] || die "(d) the requests read back '$D_STATE', want '1 1 customer_request true 1' (an open request, an approved one suspending its business for customer_request, the plaque's business not suspended, one operator row)"

# (f) and (e) in one transaction, the S5 eraser's order: tenant.MarkErasureSource bound to the approved request, the
# linked row archived by store's DeactivateEmployee, identity_erase_member for the manager, then its full_name. The Go
# file goes into the checkout (internal/ is importable from inside the module only) under a name the go tool's ./...
# never matches, runs once with the application DSN (tappa_app, as the eraser would) and is removed after it (on_exit
# removes it on a red run).
ERASER=$NEW/_rollbackdrill
mkdir -m 700 "$ERASER"
cat >"$ERASER/erasure.go" <<'GO'
// Rollback drill helper, written by scripts/rollback-drill.sh for one run and removed with it: the business eraser's
// two writes on one approved, open deletion request -- the archive of a linked employee row (00187) and the erasure of
// one membership (00186) -- in the eraser's own transaction, through the product's own setter and statements.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "rollback drill eraser:", err)
		os.Exit(1)
	}
}

func run() (err error) {
	if len(os.Args) != 5 {
		return errors.New("usage: erasure TENANT REQUEST EMPLOYEE MEMBER")
	}
	var ids [4]uuid.UUID
	for i, a := range os.Args[1:] {
		if ids[i], err = uuid.Parse(a); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	business, request, employee, member := ids[0], ids[1], ids[2], ids[3]
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return errors.New("connect to the database (DATABASE_URL) failed")
	}
	defer func() {
		if cerr := conn.Close(ctx); cerr != nil && err == nil {
			err = fmt.Errorf("close: %w", cerr)
		}
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if rerr := tx.Rollback(ctx); rerr != nil && !errors.Is(rerr, pgx.ErrTxClosed) && err == nil {
			err = fmt.Errorf("rollback: %w", rerr)
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, business.String()); err != nil {
		return fmt.Errorf("tenant context: %w", err)
	}
	if err := tenant.MarkErasureSource(ctx, tx, request); err != nil {
		return fmt.Errorf("the erasure source: %w", err)
	}
	if _, err := store.New(tx).DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: business, ID: employee}); err != nil {
		return fmt.Errorf("archive the linked row: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT public.identity_erase_member($1, $2)`, business, member); err != nil {
		return fmt.Errorf("erase the membership: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE admin_users SET full_name = 'Deleted person' WHERE tenant_id = $1 AND id = $2`, business, member); err != nil {
		return fmt.Errorf("the membership's name: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
GO
(cd "$NEW" && go run ./_rollbackdrill/erasure.go "$T2" "$T2_REQUEST" "$P_LINK" "$T2_MEMBER") ||
	die "(e)/(f) the eraser's transaction was refused (the line above says which write)"
rm -rf -- "$ERASER"
ERASER=
E_STATE=$(one -c "SELECT (SELECT e.status || ' ' || (e.admin_user_id = '$T2_MEMBER') || ' ' || (e.termination_date IS NOT NULL)
        FROM employees e WHERE e.tenant_id = '$T2' AND e.id = '$P_LINK')
    || ' ' || (SELECT a.status || ' ' || (a.email = 'deleted-' || a.id::text || '@deleted.invalid') || ' ' || (a.full_name = 'Deleted person')
               || ' ' || (a.unlinked_at IS NOT NULL) FROM admin_users a WHERE a.tenant_id = '$T2' AND a.id = '$T2_MEMBER')
    || ' ' || (SELECT (i.email = 'deleted-' || i.id::text || '@deleted.invalid') FROM admin_identities i
               JOIN admin_users a ON a.identity_id = i.id WHERE a.tenant_id = '$T2' AND a.id = '$T2_MEMBER')
    || ' ' || (SELECT count(*) FROM audit_log WHERE tenant_id = '$T2' AND action = 'admin.erased' AND target = '$T2_MEMBER')")
[ "$E_STATE" = "deactivated true true disabled true true true true 1" ] ||
	die "(e)/(f) the eraser's rows read back '$E_STATE', want 'deactivated true true disabled true true true true 1'"
[ "$(q13_counts)" = "1 1" ] || die "the Q13 counts do not read 1 1 once the rows stand (positive control): $(q13_counts)"
say "Q13 rows in place -- (a) a person anonymised by the new panel's own step (POST /admin/employees/card/anonymise, 303): its app password and both links removed, personal details cleared, its tap session revoked and its invitation cancelled, the product's employee.anonymised row by the owner; (b) an app password with a spent and a live link, the switch on; (c) a 'password' invitation; (d) an open deletion request (owner path) and an approved one (owner path + op_approve_business_deletion), that business suspended for customer_request; (e) a membership erased by identity_erase_member, its identity too; (f) a linked row (linked by the new panel) archived under the erasure source; the README's Q13 counts 0 0 before, 1 1 after"
[ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$NEW_PORT/readyz")" = 200 ] || die "the new binary stopped answering /readyz"
NEW_ERRORS=$(grep -c 'level=ERROR' "$SERVER_LOG" || true)
[ "$NEW_ERRORS" -eq 0 ] || {
	grep 'level=ERROR' "$SERVER_LOG" >&2 || true
	die "the new binary logged $NEW_ERRORS ERROR lines on its own schema"
}
stop_server
say "the new binary logged no ERROR line and stopped cleanly"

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
# Q13's two counts are not gates that must read 0: each one that is not 0 names a rollback cost the operator accepts
# (deploy/README.md, the drill section). Here they must read what step 5 wrote: one anonymised person, one approved and
# open deletion request.
Q13_GATE=$(q13_counts)
[ "$Q13_GATE" = "1 1" ] || die "the Q13 counts do not read 1 1 before the rollback: $Q13_GATE"
say "Faz A steps 1 and 3: no 'locations' manager, invite or session (0 0 0); Faz D: 0 locked unit-weeks in every business; Faz F switches 0 / 0; Q13 counts: anonymised ${Q13_GATE% *}, approved and open deletion requests ${Q13_GATE#* } (each a named rollback cost)"

# ==================================================================================================
lap "7. the OLD binary on the migrated database: start, tap, panel, employee page, log"
# ==================================================================================================
[ "$(one -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")" -eq "$NEW_HEAD" ] || die "the database moved"
start_server "$WORK/tappa-old" "$OLD_PORT" old
say "the old binary (last migration $OLD_LAST) started against a database at $NEW_HEAD"
tap "$OLD_PORT" old "$E_OLD"

# My hours on for the drill's business, the way the old release stores the owner's choice (95392f9e
# db/queries/tenants.sql SetTenantStaffHoursWeeks: NULL is off, else 1, 2, 4 or 13 weeks -- 00117's CHECK). Off,
# /me/hours is the router's 404 by design and measures nothing (the first two runs).
sql -c "UPDATE tenants SET staff_hours_weeks = 4 WHERE id = '$TENANT'" >/dev/null || die "the My hours switch could not be set"

# The panel, signed in as the business's owner (the seed's documented dev-only password; panel_signin).
BASE=http://localhost:$OLD_PORT
JAR=$WORK/panel.cookies
LANDING=$(panel_signin "$BASE" "$JAR" "$WORK/owner-email" "$OLD_PW" "$TENANT" old-t1)
say "the old panel's sign-in lands on $LANDING"

# THE CRAWL: every /admin link reachable from the landing page, GET only (sign-out and sign-in pages left out).
# One sample per path and query key: a link is queued when its path has not been seen bare (no query) or when one
# of its query keys has not been sampled on that path -- thirty /admin/employees?manage=<id> are one page, not
# thirty (the second run's 80 requests were 15 paths). A redirect inside the panel queues its target; one to the
# sign-in is a lost session and fails the drill. The cap is a runaway guard: hitting it with links still queued
# fails the drill rather than calling a partial crawl complete.
CAP=400
: >"$WORK/queue"
: >"$WORK/sampled"
: >"$WORK/crawl"
enqueue() {
	local link=$1 path=${1%%\?*} keys k new=0
	case $link in *logout* | *signout* | /admin/login*) return 0 ;; esac
	keys=-
	if [ "$path" != "$link" ]; then
		keys=$(printf '%s' "${link#*\?}" | tr '&' '\n' | sed 's/=.*//' | awk 'NF' | sort -u)
		[ -n "$keys" ] || keys=-
	fi
	while read -r k; do grep -qxF "$path $k" "$WORK/sampled" || new=1; done <<<"$keys"
	[ "$new" = 1 ] || return 0
	while read -r k; do printf '%s %s\n' "$path" "$k"; done <<<"$keys" >>"$WORK/sampled"
	printf '%s\n' "$link" >>"$WORK/queue"
}
enqueue "$LANDING"
enqueue /admin
n=0
while :; do
	p=$(sed -n "$((n + 1))p" "$WORK/queue")
	[ -n "$p" ] || break
	[ "$n" -lt "$CAP" ] || die "the crawl reached its cap of $CAP pages with links still queued: it did not finish"
	n=$((n + 1))
	code=$(curl -sS -c "$JAR" -b "$JAR" -o "$WORK/page.html" -D "$WORK/page.h" -w '%{http_code}' "$BASE$p") || code=000
	printf '%s %s\n' "$code" "$p" >>"$WORK/crawl"
	case $code in
	200) ;;
	30?)
		loc=$(location "$WORK/page.h")
		case $loc in
		/admin/login*) die "the crawl lost its session at $p (redirected to the sign-in)" ;;
		/admin*) enqueue "$loc" ;;
		esac
		continue
		;;
	*) continue ;;
	esac
	awk '{ while (match($0, /href="\/admin[^"#]*/)) { print substr($0, RSTART + 6, RLENGTH - 6); $0 = substr($0, RSTART + RLENGTH) } }' \
		"$WORK/page.html" | sed 's/&amp;/\&/g' | sort -u >"$WORK/links"
	while read -r link; do enqueue "$link"; done <"$WORK/links"
done
echo "rollback-drill: the crawl, per path (requests, then statuses):"
awk '{ p = $2; sub(/\?.*/, "", p); n[p]++; c[p] = c[p] (c[p] ? "," : "") $1 } END { for (p in n) printf "  %3d  %-44s %s\n", n[p], p, c[p] }' "$WORK/crawl" | sort -k2
PATHS=$(awk '{ p = $2; sub(/\?.*/, "", p); print p }' "$WORK/crawl" | sort -u | wc -l | tr -d ' ')

# THE OLD PANEL'S PAGE LIST (Y): every GET route the old release registers that renders a page under /admin, plus the
# employee's /me/hours, read from the old tree's own router (95392f9e internal/handler/*.go: every r.Get / .Get(
# registration, by the name it registers). Each name is put in exactly one of three classes below and the union must
# be the old router's set, so a route this list does not classify stops the drill instead of going unvisited:
#   Y         requested by the drill, each required to answer 200 (Y_MAP gives each name's address)
#   EXCLUDED  under /admin but not requestable as a page here, each with its reason (printed in the report); each is
#             still probed without what it needs and must not answer a 5xx
#   OUTSIDE   not under /admin (the tap surface, activation, sign-up, marketing, health, app links, assets)
Y_MAP=(
	"s.Href /admin" "s.Href /admin/account" "s.Href /admin/anomalies" "s.Href /admin/api-keys" "s.Href /admin/billing"
	"s.Href /admin/employees" "s.Href /admin/group" "s.Href /admin/locations" "s.Href /admin/policies"
	"s.Href /admin/reports" "s.Href /admin/review"
	"claimsHref /admin/review/claims" "connectedAppsHref /admin/api-keys/apps" "docketFragmentPath /admin/dockets"
	"reportsCSVHref /admin/reports.csv" "manualEntryHref /admin/records/new" "policyVersionHref /admin/policies/version"
	"billingCSVHref /admin/billing.csv" "adminSwitchHref /admin/switch" "managersHref /admin/account/managers"
	"accountLinkBusinessesHref /admin/account/link-businesses" "oauthAuthorizeHref /admin/oauth/authorize"
	"oauthContinueHref /admin/oauth/authorize/continue" "adminLoginPath /admin/login" "adminResetPath /admin/reset"
	"adminResetNewPath /admin/reset/new" "adminInvitePath /admin/invite" "emailUndoPath /admin/undo-email-change"
	"verifyLinkPath /admin/verify-email" "emailChangeLandingPath /admin/change-email" "linkLandingPath /admin/link-businesses"
	"MyHoursPath /me/hours"
)
EXCLUDED_NAMES='"/admin/login/choose" adminLogoRoute plaqueEncodeBusinessHref signupConfirmPath'
OUTSIDE_NAMES='"/" "/activate" ActivationApprovalPath ActivationApprovalStatusPath ActivationCompletePath ActivationStatusPath
AppleAppSiteAssociationPath AssetLinksPath LiveQRPath LiveScreenCodePath LiveScreenPath TapPath activationLogoRoute apiGuidePath
apiGuideTRPath brandThemeRoute forProductionPath forRestaurantsPath page.Path pricingPath productPath readyPath securityPath
signupAccountPath signupPath signupPlacesPath signupSentPath sub(AppMePath) tapLogoRoute'
EXCLUDED_WHY=(
	"/admin/login/choose            drawn only between a password check and the business choice of a person with several businesses; the drill's owner has one and lands on /admin (the sign-in above follows it when it appears)"
	"/admin/signup/confirm          needs a live sign-up draft (admin_signup_claims, an identity table written only by identity_open_signup_claim, with the draft in the sign-up's own encoding): not a cheap synthetic row"
	"/admin/plaques/encode/business not a page: the encode relay app's JSON read (Origin-checked)"
	"/admin/brand/logo/{sha}        an asset: a stored logo's image, by its digest (the seed stores no logo)"
)
# The probes: each excluded address, requested without what it needs, must answer without a 5xx (the "invalid link"
# or "not here" answer); a redirect's target is printed beside it. A probe proves only that the gate in front of the
# address answers -- not that the handler behind it works on this schema. The logo is asked twice: signed out, and with
# the owner's session (the handler itself answers: 404 for a digest nothing stores). The encode read is NOT asked with
# its Origin: past the same-origin gate, a dev deployment has no encode relay (cmd/tappa/main.go: encode.NewStore refuses
# a base URL that is not https, so the route answers its named 503 by design) -- run 52085545905 measured that 503, which
# says nothing about the schema. mode path.
PROBES=(
	"signed-out /admin/login/choose" "signed-out /admin/signup/confirm"
	"panel-raw /admin/plaques/encode/business"
	"signed-out /admin/brand/logo/0000000000000000000000000000000000000000000000000000000000000000"
	"panel-raw /admin/brand/logo/0000000000000000000000000000000000000000000000000000000000000000"
)
Y_NAMES=$(printf '%s\n' "${Y_MAP[@]}" | awk '{ print $1 }' | LC_ALL=C sort -u | tr '\n' ' ')
# shellcheck disable=SC2086 # the names are words; none carries a glob character
names_want=$(printf '%s\n' $Y_NAMES $EXCLUDED_NAMES $OUTSIDE_NAMES | LC_ALL=C sort -u | tr '\n' ' ')
names_got=$(find "$OLD/internal/handler" -maxdepth 1 -name '*.go' ! -name '*_test.go' -exec cat {} + |
	grep -E '(^|[^A-Za-z0-9_])r\.Get\(|\)\.Get\(|^[[:space:]]+Get\(' | grep -vE 'Query\(\)\.Get|Header\.Get|Form\.Get' |
	sed -n 's/^.*Get(\([^,]*\),.*$/\1/p' | LC_ALL=C sort -u | tr '\n' ' ')
[ "$names_got" = "$names_want" ] || {
	# shellcheck disable=SC2086
	diff <(printf '%s\n' $names_want) <(printf '%s\n' $names_got) >&2 || true
	die "the old release's router registers GETs the page list does not classify (want < > old router)"
}
# Y_MAP's addresses are not taken on trust: every name but s.Href (checked against PanelSections below) is resolved in
# the old tree itself -- its `name = "..." + other` declarations, and mustSectionHref(pages.TabX) through PanelSections'
# Href -- and must give exactly the address Y_MAP pairs it with.
printf '%s\n' "${Y_MAP[@]}" | awk '$1 != "s.Href"' >"$WORK/y-map.txt"
python3 -I - "$OLD" "$WORK/y-map.txt" <<'PY' || die "Y_MAP pairs a name with an address the old tree does not give it (above)"
import os, re, sys
root = sys.argv[1]
defs = {}
pat = re.compile(r'^\s*(?:const\s+|var\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*(?:string\s*)?=\s*((?:"[^"\\]*"|[A-Za-z_][A-Za-z0-9_.]*)(?:\s*\+\s*(?:"[^"\\]*"|[A-Za-z_][A-Za-z0-9_.]*))*)\s*(?://.*)?$')
for d in ("internal", "web"):
    for dp, _, fs in os.walk(os.path.join(root, d)):
        for f in fs:
            if not f.endswith(".go") or f.endswith("_test.go"):
                continue
            for line in open(os.path.join(dp, f), encoding="utf-8"):
                m = pat.match(line)
                if m:
                    defs.setdefault(m.group(1), set()).add(m.group(2))
tabs = {}
for line in open(os.path.join(root, "web/templates/pages/adminview.go"), encoding="utf-8"):
    m = re.search(r'Tab: (Tab[A-Za-z]+), .*Href: "(/admin[^"]*)"', line)
    if m:
        tabs[m.group(1)] = m.group(2)
sect = re.compile(r'^\s*(?:var\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*mustSectionHref\(pages\.(Tab[A-Za-z]+)\)')
for dp, _, fs in os.walk(os.path.join(root, "internal/handler")):
    for f in fs:
        if f.endswith(".go") and not f.endswith("_test.go"):
            for line in open(os.path.join(dp, f), encoding="utf-8"):
                m = sect.match(line)
                if m and m.group(2) in tabs:
                    defs.setdefault(m.group(1), set()).add('"%s"' % tabs[m.group(2)])
def resolve(name, depth=0):
    name = name.split(".")[-1]
    if depth > 10 or name not in defs or len(defs[name]) != 1:
        return None
    out = ""
    for tok in re.split(r'\s*\+\s*', next(iter(defs[name]))):
        if tok.startswith('"'):
            out += tok[1:-1]
        else:
            v = resolve(tok, depth + 1)
            if v is None:
                return None
            out += v
    return out
bad = 0
for line in open(sys.argv[2]):
    name, want = line.split()
    got = resolve(name)
    if got != want:
        print("%s: the old tree gives %s, the page list says %s" % (name, got, want))
        bad = 1
sys.exit(bad)
PY
# s.Href is the eleven PanelSections; mountSections' (dashboard.go) registrations are checked against the old tree too.
want_sections="/admin /admin/account /admin/anomalies /admin/api-keys /admin/billing /admin/employees /admin/group /admin/locations /admin/policies /admin/reports /admin/review"
got_sections=$(sed -n 's/^.*Tab: Tab[A-Za-z]*, .*Href: "\(\/admin[^"]*\)".*$/\1/p' "$OLD/web/templates/pages/adminview.go" | LC_ALL=C sort -u | tr '\n' ' ')
[ "$got_sections" = "$want_sections " ] || die "the old release's PanelSections are not the page list's eleven: $got_sections"
[ "$(printf '%s\n' "${Y_MAP[@]}" | awk '$1 == "s.Href" { print $2 }' | LC_ALL=C sort -u | tr '\n' ' ')" = "$want_sections " ] ||
	die "Y_MAP's s.Href addresses are not the eleven PanelSections"
want_mounts="accountLinkBusinessesHref adminSwitchHref billingCSVHref claimsHref connectedAppsHref docketFragmentPath managersHref manualEntryHref policyVersionHref reportsCSVHref s.Href "
got_mounts=$(awk '/^func \(a \*AdminAuth\) mountSections/,/^}/' "$OLD/internal/handler/dashboard.go" | sed -n 's/^.*\.Get(\([A-Za-z.]*\),.*$/\1/p' | LC_ALL=C sort -u | tr '\n' ' ')
[ "$got_mounts" = "$want_mounts" ] || die "the old release's mountSections registers GETs the page list does not name: $got_mounts"
POLICY_VERSION=$(awk -F'?' '$1 == "/admin/policies/version" { print; exit }' "$WORK/queue")
[ -n "$POLICY_VERSION" ] || die "the crawl never reached a stored policy version (/admin/policies/version?policy=&no=)"
# The consent page needs an authorization request (ADR 0047 §4.1 V1-V7): the drill's app, its registered URI, a scope
# the old release knows, a fresh S256 challenge (43 base64url characters) and a state. The front door
# (/oauth/authorize) only 303s here with the same query; the page is requested directly and never followed, since a
# refused request redirects to the app's (unresolvable) registered URI.
CLIENT_ID=$(one -c "SELECT id FROM oauth_clients WHERE name = '$DRILL_APP'")
CHALLENGE=$(openssl rand 32 | openssl base64 -A | tr '+/' '-_' | tr -d '=')
[ "${#CHALLENGE}" -eq 43 ] || die "the PKCE challenge is not 43 characters"
AUTHZ_QUERY="response_type=code&client_id=app_$CLIENT_ID&redirect_uri=https%3A%2F%2Fdrill.example.invalid%2Fcallback&scope=punches%3Aread&state=rollback-drill&code_challenge=$CHALLENGE&code_challenge_method=S256"

# THE MAILED-LINK PAGES, with per-run tokens in the old release's own format: 32 random bytes, base64url without
# padding (43 characters -- adminauth's ResetToken and InviteToken shape). Each token lives in a mode-600 file and
# travels to curl from that file (-G --data-urlencode t@FILE); none is printed, and no request URL is printed either.
#   /admin/invite              the ONE of them whose GET reads the database (AdminInvites.Usable -> resolve_admin_invite):
#                              a live invitation row is written as the owner in the old release's own shape (95392f9e
#                              db/queries/admininvites.sql InsertAdminInvite's columns; token_hash = hex HMAC-SHA256 of the
#                              token under HMAC-SHA256(TAPPA_SESSION_HMAC_KEY, "tappa/admin-invite/v1/key-derivation"),
#                              adminauth/admininvite.go deriveInviteKey and hash), and its page must draw the form, not
#                              the dead-link state
#   /admin/reset/new           NewPage "MAKES NO DATABASE QUERY AND THAT IS DELIBERATE" (adminreset.go): the form is drawn
#                              for any well-shaped value, so a well-shaped per-run token is the request a real link makes;
#                              served only while a reset link can be delivered (TAPPA_RESET_DELIVERY=email)
#   /admin/undo-email-change   the same: the GET reads nothing and draws the undo form for a well-shaped value
#   /admin/verify-email,       R19 landings: a short cookie and a 303 to the account page (or the link-businesses page),
#   /admin/change-email,       nothing verified or spent by the GET; the 303 must go to the page itself (a refusal
#   /admin/link-businesses     carries ?problem=), and that page must answer 200
python3 -I - "$ENVF" "$WORK" <<'PY' || die "the per-run link tokens could not be made"
import base64, hashlib, hmac, os, secrets, sys
env = dict(l.rstrip("\n").split("=", 1) for l in open(sys.argv[1]) if "=" in l)
def put(name, value):
    fd = os.open(os.path.join(sys.argv[2], name), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.write(fd, value.encode())
    os.close(fd)
for name in ("reset", "invite", "undo", "verify", "change", "link"):
    put(name + ".tok", base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode())
session_key = base64.b64decode(env["TAPPA_SESSION_HMAC_KEY"])
invite_key = hmac.new(session_key, b"tappa/admin-invite/v1/key-derivation", hashlib.sha256).digest()
token = open(os.path.join(sys.argv[2], "invite.tok")).read()
put("invite.hash", hmac.new(invite_key, token.encode(), hashlib.sha256).hexdigest())
PY
printf "INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
VALUES ('%s', 'rollback-drill-invitee@example.invalid', 'Rollback drill invitee', 'manager', '%s', '%s', now() + interval '1 day');\n" \
	"$TENANT" "$(cat "$WORK/invite.hash")" "$OWNER_ID" | sql_quiet "the drill's manager invitation"

# mode path [token target]: panel = the owner's session, redirects followed and only connectedAppsHref's known one
# allowed; consent = the owner's session, never followed; signed-out = no cookie; employee = the employee's tap session;
# token = a fresh cookie jar, the token from its file, the handler's one 303 to the clean address followed;
# landing = the owner's session, the token from its file, the 303 checked and its target requested.
Y_PAGES=(
	"panel /admin" "panel /admin/account" "panel /admin/anomalies" "panel /admin/api-keys" "panel /admin/billing"
	"panel /admin/employees" "panel /admin/group" "panel /admin/locations" "panel /admin/policies" "panel /admin/reports"
	"panel /admin/review" "panel /admin/review/claims" "panel /admin/api-keys/apps" "panel /admin/dockets"
	"panel /admin/reports.csv" "panel /admin/records/new?id=$E_OLD" "panel $POLICY_VERSION" "panel /admin/billing.csv"
	"panel /admin/switch" "panel /admin/account/managers" "panel /admin/account/link-businesses"
	"consent /admin/oauth/authorize?$AUTHZ_QUERY" "consent /admin/oauth/authorize/continue"
	"signed-out /admin/login" "signed-out /admin/reset"
	"token /admin/reset/new reset" "token /admin/invite invite" "token /admin/undo-email-change undo"
	"landing /admin/verify-email verify /admin/account" "landing /admin/change-email change /admin/account"
	"landing /admin/link-businesses link /admin/account/link-businesses"
	"employee /me/hours"
)
# D-b: every Y name's address is one of the requested pages.
for m in "${Y_MAP[@]}"; do
	p=${m#* }
	printf '%s\n' "${Y_PAGES[@]}" | awk -v p="$p" '{ q = $2; sub(/\?.*/, "", q); if (q == p) f = 1 } END { exit !f }' ||
		die "the page list maps ${m%% *} to $p, which no request covers"
done
: >"$WORK/pages"
i=0
for e in "${Y_PAGES[@]}"; do
	i=$((i + 1))
	read -r mode u tok target <<<"$e"
	path=${u%%\?*}
	final=$path
	page=$WORK/page-$i.html
	case $mode in
	panel)
		out=$(curl -sS -L -c "$JAR" -b "$JAR" -o "$page" -w '%{http_code} %{url_effective}' "$BASE$u") || out="000 $BASE$u"
		code=${out%% *}
		final=${out#* }
		final=${final#"$BASE"}
		final=${final%%[?#]*}
		if [ "$final" != "$path" ] && ! { [ "$path" = /admin/api-keys/apps ] && [ "$final" = /admin/api-keys ]; }; then
			code="$code(redirected)"
		fi
		;;
	consent) code=$(curl -sS -c "$JAR" -b "$JAR" -o "$page" -w '%{http_code}' "$BASE$u") || code=000 ;;
	signed-out) code=$(curl -sS -o "$page" -w '%{http_code}' "$BASE$u") || code=000 ;;
	employee) code=$(curl -sS -K "$WORK/old.cookie" -o "$page" -w '%{http_code}' "$BASE$u") || code=000 ;;
	token)
		jar=$WORK/token-$i.jar
		out=$(curl -sS -G -L -c "$jar" -b "$jar" -o "$page" -w '%{http_code} %{url_effective}' --data-urlencode "t@$WORK/$tok.tok" "$BASE$u") || out="000 -"
		code=${out%% *}
		final=${out#* }
		final=${final#"$BASE"}
		final=${final%%[?#]*}
		[ "$final" = "$path" ] || code="$code(ended elsewhere)"
		;;
	landing)
		code=$(curl -sS -G -c "$JAR" -b "$JAR" -o /dev/null -D "$WORK/landing.h" -w '%{http_code}' --data-urlencode "t@$WORK/$tok.tok" "$BASE$u") || code=000
		loc=$(location "$WORK/landing.h")
		if [ "$code" = 303 ] && [ "$loc" = "$target" ]; then
			code=$(curl -sS -c "$JAR" -b "$JAR" -o "$page" -w '%{http_code}' "$BASE$target") || code=000
			final=$target
		else
			code="$code(landing went to ${loc%%\?*}${loc:+?...})"
		fi
		;;
	esac
	crawled=no
	awk -v p="$path" '$1 == "200" { q = $2; sub(/\?.*/, "", q); if (q == p) f = 1 } END { exit !f }' "$WORK/crawl" && crawled=yes
	if [ "$final" = "$path" ]; then shown=$path; else shown="$path -> $final"; fi
	printf '%s %-10s crawl:%-3s %s\n' "$code" "$mode" "$crawled" "$shown" >>"$WORK/pages"
	case $path in
	/admin/api-keys) cp "$page" "$WORK/developers.html" ;;
	/admin/oauth/authorize) cp "$page" "$WORK/consent.html" ;;
	/admin/reset/new) cp "$page" "$WORK/resetnew.html" ;;
	/admin/invite) cp "$page" "$WORK/invite.html" ;;
	/admin/undo-email-change) cp "$page" "$WORK/undo.html" ;;
	/me/hours) cp "$page" "$WORK/myhours.html" ;;
	esac
done
: >"$WORK/probes"
for e in "${PROBES[@]}"; do
	read -r mode u <<<"$e"
	: >"$WORK/probe.h"
	case $mode in
	signed-out) code=$(curl -sS -o /dev/null -D "$WORK/probe.h" -w '%{http_code}' "$BASE$u") || code=000 ;;
	panel-raw) code=$(curl -sS -c "$JAR" -b "$JAR" -o /dev/null -D "$WORK/probe.h" -w '%{http_code}' "$BASE$u") || code=000 ;;
	esac
	loc=$(location "$WORK/probe.h")
	printf '%s %-12s %s%s\n' "$code" "$mode" "${u%/0000*}" "${loc:+ -> ${loc%%\?*}}" >>"$WORK/probes"
done
Y=${#Y_PAGES[@]}
X=$(awk '$1 == "200"' "$WORK/pages" | wc -l | tr -d ' ')
REACHED=$(awk '$3 == "crawl:yes"' "$WORK/pages" | wc -l | tr -d ' ')
echo "rollback-drill: the old panel's pages, $X of $Y answered 200 ($REACHED of them also reached by the crawl):"
sed 's/^/  /' "$WORK/pages"
echo "rollback-drill: excluded from the page list, with the reason:"
printf '  %s\n' "${EXCLUDED_WHY[@]}"
echo "rollback-drill: the excluded addresses, probed without what they need (no 5xx):"
sed 's/^/  /' "$WORK/probes"
[ "$X" -eq "$Y" ] || die "the old binary answered 200 on $X of $Y pages: $(awk '$1 != "200"' "$WORK/pages" | tr '\n' ';')"
FIVE=$(awk '$1 !~ /^[1-4][0-9][0-9]$/' "$WORK/probes")
[ -z "$FIVE" ] || die "an excluded address answered a 5xx or nothing: $(printf '%s' "$FIVE" | tr '\n' ';')"
# The pages that read what the new release wrote, or that a rollback night needs, read for their content too.
grep -qF "$DRILL_APP" "$WORK/developers.html" || die "the old Developers section does not list the connected app written under the new scope set"
grep -qF "$DRILL_APP" "$WORK/consent.html" || die "the old consent page does not name the app whose registry row carries the new scopes"
grep -qF 'name="password_confirm"' "$WORK/resetnew.html" || die "/admin/reset/new does not draw the new-password form"
grep -qF 'name="password_confirm"' "$WORK/invite.html" || die "/admin/invite does not draw the acceptance form for a live invitation"
grep -qF 'name="csrf"' "$WORK/undo.html" && grep -qF 'Undo the email change</h1>' "$WORK/undo.html" ||
	die "/admin/undo-email-change does not draw the undo form (its csrf field and its heading)"
grep -qF 'Open this on the phone you clock in with.' "$WORK/myhours.html" && die "/me/hours answered the signed-out page: the employee's session was not recognised"
grep -qF '>Counted</span>' "$WORK/myhours.html" || die "/me/hours does not draw the week (its Counted total is missing)"

BAD=$(awk '$1 !~ /^(200|30[12378])$/' "$WORK/crawl")
[ -z "$BAD" ] || die "the old binary answered a 4xx, a 5xx or nothing on /admin pages: $(printf '%s' "$BAD" | tr '\n' ';')"
say "old panel: $X of $Y pages 200 (the full GET page list of the old router, ${#EXCLUDED_WHY[@]} excluded with reasons and probed without a 5xx); crawl $n requests over $PATHS distinct paths, every one 200 or an in-panel redirect; the connected app listed and named on the consent page; reset, invitation and undo forms drawn; /me/hours 200 with the week"

# THE Q13 ROWS ON THE OLD PANEL (E4). The old release has no Q13 route, so the question is whether its OWN pages serve
# the Q13 rows -- 200, the row drawn, no ERROR line -- and nothing else is asked of them here (E5 below writes).
# The plaque's business: the anonymised person's card, the app-password person's, the 'password'-invited person's.
# The second business (suspended by the approval): its owner's sign-in, the panel's home with the suspension strip, the
# Managers page listing the erased membership by its placeholder address, the erasure-archived row's card, and a write
# (the owner's email change on that row) answered by the suspension gate (403 "Changes are paused").
mark=$(wc -l <"$SERVER_LOG" | tr -d ' ')
q13_page() { # JAR PATH OUT LABEL: GET PATH, which must answer 200
	local code
	code=$(curl -sS -c "$1" -b "$1" -o "$3" -w '%{http_code}' "$BASE$2") || code=000
	[ "$code" = 200 ] || die "Q13 on the old panel: $4 ($2) answered $code, want 200"
	printf '%s %s\n' "$code" "$4" >>"$WORK/q13-pages"
}
: >"$WORK/q13-pages"
q13_page "$JAR" "/admin/employees?manage=$P_ANON" "$WORK/q13-anon.html" "(a) the anonymised person's card"
grep -qF 'Anonymised person' "$WORK/q13-anon.html" || die "Q13 on the old panel: the anonymised person's card does not draw the placeholder name"
grep -qF 'No address on file.' "$WORK/q13-anon.html" || die "Q13 on the old panel: the anonymised person's card shows an address"
ANON_EMAIL_FORM=$(form_action "$WORK/q13-anon.html" /admin/employees/email)
ANON_REF_FORM=$(form_action "$WORK/q13-anon.html" /admin/employees/external-ref)
# name_of ID: the person's full_name; an empty one would make the grep below match any page, so it stops the drill.
name_of() {
	local n
	n=$(one -c "SELECT full_name FROM employees WHERE tenant_id = '$TENANT' AND id = '$1'")
	[ -n "$n" ] || die "Q13 on the old panel: person $1 has no name to look for"
	printf '%s' "$n"
}
q13_page "$JAR" "/admin/employees?manage=$P_PW" "$WORK/q13-pw.html" "(b) the staff sign-in person's card"
PW_NAME=$(name_of "$P_PW")
grep -qF "$PW_NAME" "$WORK/q13-pw.html" || die "Q13 on the old panel: the staff sign-in person's card does not draw the name"
q13_page "$JAR" "/admin/employees?manage=$P_INV" "$WORK/q13-inv.html" "(c) the staff sign-in invitee's card"
INV_NAME=$(name_of "$P_INV")
grep -qF "$INV_NAME" "$WORK/q13-inv.html" || die "Q13 on the old panel: the invited person's card does not draw the name"
q13_page "$JAR" "/admin/employees" "$WORK/q13-roster.html" "(d) the open request's business, the staff list"
OJ=$WORK/old-t2.cookies
T2_LANDING=$(panel_signin "$BASE" "$OJ" "$WORK/t2-owner-email" "$OLD_PW" "$T2" old-t2)
q13_page "$OJ" "/admin" "$WORK/q13-t2-home.html" "(d) the suspended business's home"
grep -qF 'Changes are paused' "$WORK/q13-t2-home.html" || die "Q13 on the old panel: the suspended business's home draws no suspension strip"
q13_page "$OJ" "/admin/account/managers" "$WORK/q13-t2-managers.html" "(e) the suspended business's Managers page"
grep -qF "deleted-$T2_MEMBER@deleted.invalid" "$WORK/q13-t2-managers.html" || die "Q13 on the old panel: the Managers page does not list the erased membership by its placeholder address"
q13_page "$OJ" "/admin/employees?manage=$P_LINK" "$WORK/q13-t2-card.html" "(f) the erasure-archived row's card"
binding "$WORK/q13-t2-card.html" >"$WORK/q13-t2.tb"
[ -s "$WORK/q13-t2.tb" ] || die "Q13 on the old panel: the suspended business's card carries no form binding"
code=$(curl -sS -c "$OJ" -b "$OJ" -H "Origin: $BASE" -o "$WORK/q13-t2-write.html" -w '%{http_code}' -X POST \
	"$BASE/admin/employees/email?tb=$(cat "$WORK/q13-t2.tb")" \
	--data-urlencode "id=$P_LINK" --data-urlencode email=rollback-drill-paused@example.invalid) || code=000
[ "$code" = 403 ] && grep -qF 'Changes are paused' "$WORK/q13-t2-write.html" ||
	die "Q13 on the old panel: the suspended business's email change answered $code, want 403 'Changes are paused'"
[ "$(one -c "SELECT count(*) FROM employees WHERE id = '$P_LINK' AND email = 'rollback-drill-paused@example.invalid'")" -eq 0 ] ||
	die "Q13 on the old panel: the suspended business's email change answered 403 and wrote the address anyway"
printf '403 (d) the suspended business'"'"'s write 1 (POST /admin/employees/email on the erasure-archived row), "Changes are paused", nothing written\n' >>"$WORK/q13-pages"
# The second write: the old Managers page's Enable on the erased membership (membersEnableHref, owner-only) -- the one
# old write that could bring an erased row back to 'active'. The suspension gate must answer it too.
code=$(curl -sS -c "$OJ" -b "$OJ" -H "Origin: $BASE" -o "$WORK/q13-t2-enable.html" -w '%{http_code}' -X POST \
	"$BASE/admin/account/managers/enable?tb=$(cat "$WORK/q13-t2.tb")" --data-urlencode "member_id=$T2_MEMBER") || code=000
[ "$code" = 403 ] && grep -qF 'Changes are paused' "$WORK/q13-t2-enable.html" ||
	die "Q13 on the old panel: the suspended business's Enable of the erased membership answered $code, want 403 'Changes are paused'"
[ "$(one -c "SELECT status FROM admin_users WHERE tenant_id = '$T2' AND id = '$T2_MEMBER'")" = disabled ] ||
	die "Q13 on the old panel: the suspended business's Enable answered 403 and the erased membership is no longer disabled"
printf '403 (e) the suspended business'"'"'s write 2 (POST /admin/account/managers/enable on the erased membership), "Changes are paused", still disabled\n' >>"$WORK/q13-pages"
Q13_ERR=$(tail -n +"$((mark + 1))" "$SERVER_LOG" | grep 'level=ERROR' || true)
[ -z "$Q13_ERR" ] || {
	printf '%s\n' "$Q13_ERR" >&2
	die "Q13 on the old panel: the old binary logged ERROR lines serving the Q13 rows"
}
echo "rollback-drill: the Q13 rows on the old panel (the second business's owner landed on $T2_LANDING):"
sed 's/^/  /' "$WORK/q13-pages"
say "Q13 on the old panel: $(grep -c '^200 ' "$WORK/q13-pages") pages 200 over the Q13 rows (the anonymised card with its placeholder and no address, the staff sign-in person's and invitee's cards, the suspended business's home with its strip, its Managers page with the erased membership, the erasure-archived card), the suspended business's two writes (an email change, the erased membership's Enable) 403 'Changes are paused', no ERROR line"

# ==================================================================================================
lap "8. the OLD binary's writes on the migrated database: an invitation accepted, a password reset, a clock-out, the rollback cost over an anonymised row, a re-invitation"
# ==================================================================================================
# Each write is the old binary's own path, driven through its pages as a browser would (Origin, the synchronizer
# value read from the page, the link cookie the page set). After each: its status, the rows read back, and no ERROR
# line in the server log since the write began. A write the new schema refuses (a NOT NULL, CHECK, trigger or belt of
# 00118+) is NOT worked around: blocked() prints the log lines, the SQLSTATE and the constraint or trigger named in
# them, and stops the drill with ROLLBACK BLOCKER -- deploy/README.md's drill section then records the path and the rule.
log_mark() { wc -l <"$SERVER_LOG" | tr -d ' '; }
errors_since() { tail -n +"$(($1 + 1))" "$SERVER_LOG" | grep 'level=ERROR' || true; }
blocked() { # label mark why
	local lines states names
	lines=$(errors_since "$2")
	[ -z "$lines" ] || printf '%s\n' "$lines" >&2
	states=$(printf '%s\n' "$lines" | grep -oE 'SQLSTATE [0-9A-Z]{5}' | sort -u | tr '\n' ' ' || true)
	# The rule's name: a constraint's quoted name, or the snake_case identifier a trigger or function RAISE opens its
	# message with (00122/00126/00133's bodies: "name: sentence") -- every identifier of three or more words is listed.
	names=$(printf '%s\n' "$lines" | { grep -oE '(constraint|trigger|function) \\?"[A-Za-z0-9_]+\\?"|[a-z][a-z0-9]*(_[a-z0-9]+){2,}' || true; } |
		tr -d '\\' | sort -u | tr '\n' ' ')
	[ -n "$lines" ] || set -- "$1" "$2" "$3 (no ERROR line in the server log: the drill's own request may be at fault, read the lines above)"
	die "ROLLBACK BLOCKER -- $1: $3; ${states:-no SQLSTATE in the server log}${names:+; names: $names}"
}
clean_since() { # label mark
	[ -z "$(errors_since "$2")" ] || blocked "$1" "$2" "the old binary logged ERROR lines"
}
INVITEE=rollback-drill-invitee@example.invalid
python3 -I - "$WORK" <<'PY' || die "the invitee's passwords could not be made"
import os, secrets, sys
for name in ("invitee-pw1", "invitee-pw2"):
    fd = os.open(os.path.join(sys.argv[1], name), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.write(fd, secrets.token_urlsafe(18).encode())
    os.close(fd)
PY

# WRITE 1 -- the invitation (the live row the page list opened) accepted with a new password: GET ?t= sets the link
# cookie and 303s to the bare page, whose acceptance form carries the synchronizer value; POST mode=new.
mark=$(log_mark)
IJ=$WORK/invitee.jar
out=$(curl -sS -G -L -c "$IJ" -b "$IJ" -o "$WORK/w1-form.html" -w '%{http_code}' --data-urlencode "t@$WORK/invite.tok" "$BASE/admin/invite") || out=000
[ "$out" = 200 ] || blocked "write 1" "$mark" "the invitation page answered $out"
field "$WORK/w1-form.html" csrf >"$WORK/w1.csrf"
[ -s "$WORK/w1.csrf" ] || blocked "write 1" "$mark" "the invitation page carries no csrf value (not the acceptance form)"
code=$(curl -sS -c "$IJ" -b "$IJ" -H "Origin: $BASE" -o "$WORK/w1-done.html" -w '%{http_code}' -X POST "$BASE/admin/invite" \
	--data-urlencode csrf@"$WORK/w1.csrf" --data-urlencode mode=new \
	--data-urlencode password@"$WORK/invitee-pw1" --data-urlencode password_confirm@"$WORK/invitee-pw1") || code=000
case $code in 5?? | 000) blocked "write 1 (POST /admin/invite, mode=new)" "$mark" "the old binary answered $code" ;; esac
[ "$code" = 200 ] || blocked "write 1" "$mark" "the acceptance answered $code, want 200"
grep -qF "You're in</h1>" "$WORK/w1-done.html" || blocked "write 1 (POST /admin/invite, mode=new)" "$mark" "the acceptance did not draw the accepted page"
clean_since "write 1 (POST /admin/invite, mode=new)" "$mark"
W1=$(one -c "SELECT (i.used_at IS NOT NULL) || ' ' || u.status || ' ' || u.role || ' ' || (u.identity_id IS NOT NULL) || ' ' ||
    (SELECT count(*) FROM admin_identities a WHERE a.id = u.identity_id) || ' ' || u.scope_mode
  FROM admin_invites i JOIN admin_users u ON u.tenant_id = i.tenant_id AND u.email = i.email
  WHERE i.tenant_id = '$TENANT' AND i.email = '$INVITEE'")
case $W1 in "true active manager true 1 "*) ;; *) blocked "write 1" "$mark" "the rows read back are not an invitation used and an active manager with an identity: '${W1:-no row}'" ;; esac
say "write 1: the invitation accepted with a new password (200, \"You're in\"); read back: invite used, admin user active manager with an identity (scope_mode '${W1##* }': 00136's DEFAULT -- the leak deploy/README.md's Faz A names; production rollback forbids this write by its operational rule)"

# WRITE 2 -- the old binary's REAL reset request: POST /admin/reset mints the identity's link (identity_open_reset) and
# its outbox mails it to the drill relay; the link's token is read out of that message into a mode-600 file. Then the
# link's page and POST /admin/reset/new with a new password (identity_consume_reset), and a sign-in with it.
mark=$(log_mark)
RJ=$WORK/reset.jar
mails=$(mail_count)
code=$(curl -sS -c "$RJ" -b "$RJ" -o "$WORK/w2-req.html" -w '%{http_code}' "$BASE/admin/reset") || code=000
[ "$code" = 200 ] || blocked "write 2" "$mark" "the reset request page answered $code"
field "$WORK/w2-req.html" csrf >"$WORK/w2.csrf"
[ -s "$WORK/w2.csrf" ] || blocked "write 2" "$mark" "the reset request page carries no csrf value"
code=$(curl -sS -c "$RJ" -b "$RJ" -H "Origin: $BASE" -o "$WORK/w2-sent.html" -w '%{http_code}' -X POST "$BASE/admin/reset" \
	--data-urlencode csrf@"$WORK/w2.csrf" --data-urlencode "email=$INVITEE") || code=000
case $code in 5?? | 000) blocked "write 2 (POST /admin/reset)" "$mark" "the old binary answered $code" ;; esac
[ "$code" = 200 ] && grep -qF 'Check your email</h1>' "$WORK/w2-sent.html" || blocked "write 2" "$mark" "the reset request answered $code without the sent page"
for i in $(seq 1 30); do
	[ "$(mail_count)" -gt "$mails" ] && break
	sleep 1
done
[ "$(mail_count)" -gt "$mails" ] || blocked "write 2 (POST /admin/reset)" "$mark" "no reset message reached the drill relay within 30 s"
python3 -I - "$MAILD" "$WORK/reset-mail.tok" <<'PY' || blocked "write 2 (POST /admin/reset)" "$mark" "the relay's message carries no reset link"
import email, glob, os, re, sys, urllib.parse
from email import policy
tok = None
for p in sorted(glob.glob(os.path.join(sys.argv[1], "msg-*.eml"))):
    m = email.message_from_bytes(open(p, "rb").read(), policy=policy.default)
    for part in m.walk():
        if part.get_content_type() == "text/plain":
            hit = re.search(r'/admin/reset/new\?t=([^\s"<>&]+)', part.get_content())
            if hit:
                tok = urllib.parse.unquote(hit.group(1))
if not tok:
    sys.exit(1)
fd = os.open(sys.argv[2], os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
os.write(fd, tok.encode())
os.close(fd)
PY
LIVE=$(one -c "SELECT count(*) FROM admin_identity_resets r JOIN admin_users u ON u.identity_id = r.identity_id
  WHERE u.tenant_id = '$TENANT' AND u.email = '$INVITEE' AND r.used_at IS NULL AND r.cancelled_at IS NULL AND r.expires_at > now()")
[ "$LIVE" -eq 1 ] || blocked "write 2" "$mark" "the identity holds $LIVE live reset links after the request, want 1"
out=$(curl -sS -G -L -c "$RJ" -b "$RJ" -o "$WORK/w2-new.html" -w '%{http_code}' --data-urlencode "t@$WORK/reset-mail.tok" "$BASE/admin/reset/new") || out=000
[ "$out" = 200 ] && grep -qF 'Set a new password</h1>' "$WORK/w2-new.html" || blocked "write 2" "$mark" "the mailed link's page answered $out without the new-password form"
field "$WORK/w2-new.html" csrf >"$WORK/w2.csrf2"
[ -s "$WORK/w2.csrf2" ] || blocked "write 2" "$mark" "the new-password page carries no csrf value"
code=$(curl -sS -c "$RJ" -b "$RJ" -H "Origin: $BASE" -o /dev/null -D "$WORK/w2-submit.h" -w '%{http_code}' -X POST "$BASE/admin/reset/new" \
	--data-urlencode csrf@"$WORK/w2.csrf2" \
	--data-urlencode password@"$WORK/invitee-pw2" --data-urlencode password_confirm@"$WORK/invitee-pw2") || code=000
case $code in 5?? | 000) blocked "write 2 (POST /admin/reset/new)" "$mark" "the old binary answered $code" ;; esac
[ "$code" = 303 ] && [ "$(location "$WORK/w2-submit.h")" = "/admin/login?recovered=1" ] ||
	blocked "write 2 (POST /admin/reset/new)" "$mark" "the reset answered $code to '$(location "$WORK/w2-submit.h")', want 303 to /admin/login?recovered=1"
USED=$(one -c "SELECT count(*) FROM admin_identity_resets r JOIN admin_users u ON u.identity_id = r.identity_id
  WHERE u.tenant_id = '$TENANT' AND u.email = '$INVITEE' AND r.used_at IS NOT NULL")
[ "$USED" -eq 1 ] || blocked "write 2" "$mark" "$USED of the identity's reset links are spent, want 1"
# The sign-in with the NEW password (the invitation's password is the other file, so a 303 here is the reset's digest).
LJ=$WORK/invitee-login.jar
curl -sS -c "$LJ" -b "$LJ" -o "$WORK/w2-login.html" "$BASE/admin/login"
field "$WORK/w2-login.html" csrf >"$WORK/w2.csrf3"
[ -s "$WORK/w2.csrf3" ] || blocked "write 2" "$mark" "the sign-in page carries no csrf value"
printf '%s' "$INVITEE" >"$WORK/invitee-email"
code=$(curl -sS -c "$LJ" -b "$LJ" -H "Origin: $BASE" -o /dev/null -D "$WORK/w2-login.h" -w '%{http_code}' -X POST "$BASE/admin/login" \
	--data-urlencode csrf@"$WORK/w2.csrf3" --data-urlencode email@"$WORK/invitee-email" --data-urlencode password@"$WORK/invitee-pw2") || code=000
case $code in 5?? | 000) blocked "write 2 (POST /admin/login, the new password)" "$mark" "the old binary answered $code" ;; esac
landing=$(location "$WORK/w2-login.h")
[ "$code" = 303 ] && case $landing in /admin/login*) false ;; /admin*) true ;; *) false ;; esac ||
	blocked "write 2" "$mark" "the sign-in with the new password answered $code to '${landing:-nothing}', want 303 into the panel"
awk '!/^#/ || /^#HttpOnly_/' "$LJ" | grep -q 'tappa_admin_session' || blocked "write 2" "$mark" "the sign-in set no panel session cookie"
code=$(curl -sS -c "$LJ" -b "$LJ" -o "$WORK/w2-admin.html" -w '%{http_code}' "$BASE/admin") || code=000
[ "$code" = 200 ] || blocked "write 2" "$mark" "/admin with the invitee's new session answered $code, want 200"
for i in $(seq 1 20); do # the "password changed" notice goes out after the reset; wait for it, briefly
	[ "$(mail_count)" -ge $((mails + 2)) ] && break
	sleep 1
done
clean_since "write 2 (reset request, reset, sign-in)" "$mark"
say "write 2: the real reset request (200, \"Check your email\"; the link mailed to the drill relay), the link spent with a new password (303 /admin/login?recovered=1), the sign-in with it (303 $landing, a panel session, /admin 200); read back: 1 identity reset link minted and spent; the relay received $(($(mail_count) - mails)) messages"

# WRITE 3 -- the clock-out: the same employee's second tap, so the old binary's pair is one 'in' and one 'out'. The
# person debounce (§5 row 5) measures SERVER time (ADR 0006): the distance is the smaller of the declared gap and the
# database's own record age (clock_timestamp() - created_at), so no declared time can satisfy it -- only time passing.
# The drill waits only what the writes above have not already spent: until the database says the first row is 62 s old.
mark=$(log_mark)
age=$(one -c "SELECT floor(extract(epoch FROM clock_timestamp() - max(created_at)))::int FROM transactions
  WHERE tenant_id = '$TENANT' AND employee_id = '$E_OLD' AND channel = 'nfc'")
WAITED=0
if [ "$age" -lt 62 ]; then
	WAITED=$((62 - age))
	sleep "$WAITED"
fi
# In a subshell, so that its own refusals (the tap page, the check-in, the row read back) reach blocked() too.
( tap "$OLD_PORT" old2 "$E_OLD" ) || blocked "write 3 (the clock-out tap)" "$mark" "the tap was not recorded (the line above says where)"
clean_since "write 3 (the clock-out tap)" "$mark"
PAIR=$(one -c "SELECT string_agg(type, ' ' ORDER BY created_at) FROM transactions WHERE tenant_id = '$TENANT' AND employee_id = '$E_OLD'")
[ "$PAIR" = "in out" ] || blocked "write 3" "$mark" "the old binary's two taps are '$PAIR', want 'in out'"
say "write 3: the clock-out recorded -- the employee's rows are 'in out' (the first tap ${age} s old when the drill reached write 3; waited ${WAITED} s more for the 60 s server-time debounce)"

# WRITE 4 -- THE ROLLBACK COST OVER AN ANONYMISED ROW (E5; docs/legal/q13-gate-draft.md §3). A NAMED COST, NOT A
# FAILURE: the old release does not know anonymised_at, so whatever of its writers reaches an archived row would write
# over the placeholder. 00181 guards the mark alone; 00188 (BEFORE UPDATE OF email, external_ref) refuses an address
# and a reference on a marked row for every role: 23514, CONSTRAINT employees_anonymised_identifiers_stay_cleared.
# Runs 52149782440, 52150964192, 52157292074 and 52162298996 (without 00188) measured email 1, external_ref 1. The drill
# measures it in three parts, E5(1)-E5(3) (the numbering deploy/README.md and docs/legal/q13-gate-draft.md use):
#   1. the inventory -- every UPDATE employees statement of the old tree's queries, the columns it sets, and whether it
#      tests status (read from the old checkout, not from this comment);
#   2. the old /v1's only writer of names and the staff code (UpdateEmployeeNamesFromAPI) is reached through two
#      lookups and one lock; each lookup must carry status <> 'deactivated' in the old tree and the Go after the lock
#      must refuse a deactivated row, or the drill says it cannot call that writer unreachable (run 52149782440 read
#      the lock's SQL alone and called it reachable: the refusal is in changeAPIEmployee);
#   3. the two writers the old panel offers on an archived person's card, run on the anonymised row as its owner: the
#      address (POST /admin/employees/email) and the integration reference (POST /admin/employees/external-ref) --
#      then every identifying column read back against its value before the writes, one count per column. Each write
#      must answer 500 (the old handler's default branch: it does not know the belt's name), its ERROR lines must be
#      the handler's line carrying SQLSTATE 23514 and the belt's sentence plus the access record's status=500, and no
#      line may carry the posted address or reference. pgconn's error text is severity, message and SQLSTATE: the old
#      log cannot name the constraint, so the name is read from the database by replaying the same column write as
#      the owner in a rolled-back transaction (psql VERBOSITY verbose prints CONSTRAINT NAME).
# Parts 1 and 2 and the other columns fail only where every other write fails (a 5xx, an ERROR line: blocked()); a
# panel write that is not refused, or an address or reference written, fails the drill: 00188's belt did not hold.
mark=$(log_mark)
python3 -I - "$OLD/db/queries" >"$WORK/e5-inventory" <<'PY' || blocked "write 4 (the old tree's inventory)" "$mark" "the old tree's queries could not be read"
import glob, os, re, sys
for path in sorted(glob.glob(os.path.join(sys.argv[1], "*.sql"))):
    name = None
    text = open(path, encoding="utf-8").read()
    for chunk in re.split(r"(?m)^-- name: ", text)[1:]:
        name = chunk.split()[0]
        body = "\n".join(re.sub(r"--.*$", "", l) for l in chunk.splitlines()[1:])
        for m in re.finditer(r"(?is)\bUPDATE\s+employees\b(?:\s+(?:AS\s+)?e)?\s+SET\s+(.*?)(?:\bFROM\b|\bWHERE\b)(.*?)(?:;|\Z)", body):
            cols = sorted(set(re.findall(r"(?:^|,)\s*(?:e\.)?([a-z_]+)\s*=", m.group(1))))
            status = "tests status" if re.search(r"\bstatus\b", m.group(2)) else "NO status test"
            print(f"{os.path.basename(path)} {name}: SET {', '.join(cols)} -- {status}")
PY
[ -s "$WORK/e5-inventory" ] || blocked "write 4 (the old tree's inventory)" "$mark" "no UPDATE employees statement found in the old tree"
: >"$WORK/e5-lookups"
for n in GetLiveEmployeeByExternalRef FindLinkableEmployeeByEmail; do
	# To a file first, then grep: no awk | grep -q pipeline for pipefail to break (field()'s note).
	awk -v n="$n" '/^-- name:/ { p = ($3 == n) } p && !/^[[:space:]]*--/' "$OLD/db/queries/employees.sql" >"$WORK/e5-lookup.sql"
	[ -s "$WORK/e5-lookup.sql" ] || blocked "write 4 (the old tree's inventory)" "$mark" "the old tree has no $n query"
	if grep -q "status <> 'deactivated'" "$WORK/e5-lookup.sql"; then
		printf '%s: status <> %s\n' "$n" "'deactivated'" >>"$WORK/e5-lookups"
	else
		printf '%s: NO status test\n' "$n" >>"$WORK/e5-lookups"
	fi
done
# The lock the writer runs under reads status and does not filter on it: the Go after it refuses a deactivated row
# (95392f9e internal/domain/tenant/staffapi.go, changeAPIEmployee). Read there, as the lookups are read above.
awk '/case locked\.Status == statusDeactivated:$/ { getline; print; exit }' "$OLD/internal/domain/tenant/staffapi.go" >"$WORK/e5-lock.go"
if grep -q 'return out, ErrEmployeeChangedConcurrently' "$WORK/e5-lock.go"; then
	printf 'LockEmployeeForAPI: reads status; changeAPIEmployee refuses a deactivated row (ErrEmployeeChangedConcurrently)\n' >>"$WORK/e5-lookups"
else
	printf 'LockEmployeeForAPI: NO status test (changeAPIEmployee does not refuse a deactivated row)\n' >>"$WORK/e5-lookups"
fi
API_REACH=yes
grep -q 'NO status test' "$WORK/e5-lookups" || API_REACH=no
# grep finds nothing in the old tree by design: its exit 1 must not end the drill under pipefail.
PD_OLD=$({ grep -rl 'employee_personal_details' "$OLD/db" "$OLD/internal" 2>/dev/null || true; } | wc -l | tr -d ' ')

E5_FIELDS="full_name first_name last_name email employee_code role external_ref admin_user_id"
e5_row() { # the anonymised row's identifying columns, one "column value" line each (<null> for NULL)
	local f v
	for f in $E5_FIELDS; do
		# coalesce makes NULL a word, so an empty value is a missing row: comparing two of those would count nothing.
		v=$(one -c "SELECT coalesce($f::text, '<null>') FROM employees WHERE tenant_id = '$TENANT' AND id = '$P_ANON'")
		[ -n "$v" ] || die "write 4: the anonymised row's $f reads empty (no row)"
		printf '%s %s\n' "$f" "$v"
	done
}
e5_row >"$WORK/e5-before"
code=$(curl -sS -c "$JAR" -b "$JAR" -o "$WORK/e5-card.html" -w '%{http_code}' "$BASE/admin/employees?manage=$P_ANON") || code=000
[ "$code" = 200 ] || blocked "write 4" "$mark" "the anonymised person's card answered $code"
binding "$WORK/e5-card.html" >"$WORK/e5.tb"
[ -s "$WORK/e5.tb" ] || blocked "write 4" "$mark" "the anonymised person's card carries no form binding"
E5_EMAIL=rollback-drill-anon-back@example.invalid
E5_REF=DRILL-ANON-REF
# The ERROR lines the two refusals are expected to leave; the end-of-run scan of the old log reads every other line.
: >"$WORK/e5-expected-errors"
# e5_refused LABEL MARK CODE PAGE SENTENCE: one old panel write on the anonymised row, refused by 00188. The answer is
# 500 with the old generic page (its default branch: the old release does not know the belt's name). Since MARK the
# log holds the handler's ERROR line with SQLSTATE 23514 and the belt's own sentence, and otherwise only the access
# record's status=500; no line since MARK carries the posted address or reference. A write that is not refused
# (303) fails the drill: the belt did not hold.
e5_refused() {
	local label=$1 mark=$2 code=$3 page=$4 sentence=$5 lines other
	case $code in
	500) ;;
	000 | 5??) blocked "write 4 ($label)" "$mark" "the old binary answered $code, want 500 (00188's refusal through the old handler's default branch)" ;;
	4??) die "write 4 ($label): the write was refused before reaching the database (HTTP $code), want 500 from 00188's belt" ;;
	*) die "write 4 ($label): the old binary answered $code, want 500 -- 00188 did not refuse the write (the belt did not hold)" ;;
	esac
	grep -qF 'We could not save that' "$page" || die "write 4 ($label): the 500 does not draw the old binary's write-failed page"
	lines=$(errors_since "$mark")
	printf '%s\n' "$lines" | grep -F 'SQLSTATE 23514' | grep -qF "$sentence" || {
		printf '%s\n' "$lines" >&2
		die "write 4 ($label): no ERROR line since the write carries SQLSTATE 23514 and the belt's sentence '$sentence'"
	}
	# Only the handler's line with this belt's own sentence and the access record are expected: another 23514 line, or
	# an access record of another status, is unexpected. (No "msg=http\.request .*(^| )status=500": the space after
	# request is the only one before status=500, so that pattern never matched -- run 52278001910.)
	other=$(printf '%s\n' "$lines" | awk -v s="$sentence" '!(index($0, "SQLSTATE 23514") && index($0, s))' |
		{ grep -vE 'msg=http\.request( .*)? status=500( |$)' || true; })
	[ -z "$other" ] || {
		printf '%s\n' "$other" >&2
		die "write 4 ($label): the refusal logged ERROR lines besides the handler's line and the access record"
	}
	if tail -n +"$((mark + 1))" "$SERVER_LOG" | grep -qF -e "$E5_EMAIL" -e "$E5_REF"; then
		die "write 4 ($label): a server log line since the write carries the posted address or reference (CLAUDE.md §7)"
	fi
	printf '%s\n' "$lines" >>"$WORK/e5-expected-errors"
}
mark_w=$(log_mark)
code=$(curl -sS -c "$JAR" -b "$JAR" -H "Origin: $BASE" -o "$WORK/e5-email.html" -D "$WORK/e5-email.h" -w '%{http_code}' -X POST \
	"$BASE/admin/employees/email?tb=$(cat "$WORK/e5.tb")" --data-urlencode "id=$P_ANON" --data-urlencode "email=$E5_EMAIL") || code=000
E5_EMAIL_ANSWER="$code $(location "$WORK/e5-email.h")"
e5_refused "POST /admin/employees/email on the anonymised row" "$mark_w" "$code" "$WORK/e5-email.html" \
	"an anonymised person's address is never written again"
mark_w=$(log_mark)
code=$(curl -sS -c "$JAR" -b "$JAR" -H "Origin: $BASE" -o "$WORK/e5-ref.html" -D "$WORK/e5-ref.h" -w '%{http_code}' -X POST \
	"$BASE/admin/employees/external-ref?tb=$(cat "$WORK/e5.tb")" --data-urlencode "id=$P_ANON" --data-urlencode "external_ref=$E5_REF") || code=000
E5_REF_ANSWER="$code $(location "$WORK/e5-ref.h")"
e5_refused "POST /admin/employees/external-ref on the anonymised row" "$mark_w" "$code" "$WORK/e5-ref.html" \
	"an anonymised person's external reference is never written again"
e5_row >"$WORK/e5-after"
# The belt's name. pgconn's error text is severity, message and SQLSTATE, so the old log cannot carry it: the same
# column write is replayed here as the owner (the belt fires for every role), psql's verbose error read for its
# CONSTRAINT NAME field (psql prefixes the first line with psql:<stdin>:N: when it reads stdin), and the
# transaction never commits (ON_ERROR_STOP ends the session inside it; ROLLBACK if not).
e5_belt_name() { # column value
	{ printf '\\set VERBOSITY verbose\nBEGIN;\nUPDATE employees SET %s = %s WHERE tenant_id = %s AND id = %s;\nROLLBACK;\n' \
		"$1" "'$2'" "'$TENANT'" "'$P_ANON'" | sql 2>&1 >/dev/null || true; } |
		awk '/ERROR: +23514: / { s = 1 } /CONSTRAINT NAME:/ { n = $NF } END { if (s) printf "%s", n }'
}
E5_BELT="$(e5_belt_name email "$E5_EMAIL") $(e5_belt_name external_ref "$E5_REF")"
[ "$E5_BELT" = "employees_anonymised_identifiers_stay_cleared employees_anonymised_identifiers_stay_cleared" ] ||
	die "write 4: the database's replay of the two writes names '$E5_BELT', want 23514 employees_anonymised_identifiers_stay_cleared for each (00188)"
E5_MARK=$(one -c "SELECT (anonymised_at IS NOT NULL) || ' ' || status FROM employees WHERE tenant_id = '$TENANT' AND id = '$P_ANON'")
E5_PD=$(one -c "SELECT count(*) FILTER (WHERE nickname IS NOT NULL OR gender IS NOT NULL OR birth_date IS NOT NULL OR nationality IS NOT NULL
    OR id_card_number IS NOT NULL OR passport_number IS NOT NULL OR address IS NOT NULL OR phone_primary IS NOT NULL
    OR phone_secondary IS NOT NULL OR greeting_language IS NOT NULL) FROM employee_personal_details WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON'")
E5_PW=$(one -c "SELECT (SELECT count(*) FROM employee_passwords WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON') + (SELECT count(*) FROM employee_password_links WHERE tenant_id = '$TENANT' AND employee_id = '$P_ANON')")
E5_WRITTEN=0
echo "rollback-drill: the old tree's UPDATE employees statements (write 4, part 1):"
sed 's/^/  /' "$WORK/e5-inventory"
echo "rollback-drill: the old /v1's lookups before its names-and-code writer (part 2):"
sed 's/^/  /' "$WORK/e5-lookups"
echo "rollback-drill: the old panel's two writes on the anonymised row (part 3): the card draws the address form: $([ -n "$ANON_EMAIL_FORM" ] && echo yes || echo no), the reference form: $([ -n "$ANON_REF_FORM" ] && echo yes || echo no); POST /admin/employees/email answered $E5_EMAIL_ANSWER; POST /admin/employees/external-ref answered $E5_REF_ANSWER; each logged SQLSTATE 23514 with the belt's sentence and no posted value; the database names the refusal $(echo "$E5_BELT" | cut -d' ' -f1) for both"
# Every explanation below is read from the old tree (parts 1 and 2) or printed as "not shown"; none is a fixed claim.
# stmt_test NAME: the inventory's word for one statement ("tests status", "NO status test", or "not in the old tree").
stmt_test() { awk -v n="$1" '$2 == n ":" { sub(/.* -- /, ""); print; f = 1; exit } END { if (!f) print "not in the old tree" }' "$WORK/e5-inventory"; }
# setters COLUMN: the old statements whose SET list names COLUMN, comma-separated ("" for none).
setters() { awk -v c="$1" '{ line = $0; sub(/^[^ ]+ /, "", line); name = line; sub(/:.*/, "", name); set = line; sub(/^[^:]*: SET /, "", set); sub(/ -- .*/, "", set);
	n = split(set, cols, ", "); for (i = 1; i <= n; i++) if (cols[i] == c) { out = out (out ? "," : "") name } } END { printf "%s", out }' "$WORK/e5-inventory"; }
# The counts deploy/README.md records: 0 for every column since 00188 (runs 52149782440, 52150964192, 52157292074 and
# 52162298996, before 00188, measured email 1, external_ref 1). Another count prints a DIFFERS line; on email or external_ref the
# drill then fails as well (below): the belt did not hold.
e5_expected() { echo 0; }
E5_DIFFERS=0
for f in $E5_FIELDS; do
	b=$(awk -v f="$f" '$1 == f { $1 = ""; sub(/^ /, ""); print }' "$WORK/e5-before")
	a=$(awk -v f="$f" '$1 == f { $1 = ""; sub(/^ /, ""); print }' "$WORK/e5-after")
	n=0
	[ "$a" = "$b" ] || n=1
	E5_WRITTEN=$((E5_WRITTEN + n))
	who=$(setters "$f")
	case $f in
	email) how="POST /admin/employees/email (owner; SetEmployeeEmail: $(stmt_test SetEmployeeEmail)) -- refused by 00188: $E5_EMAIL_ANSWER, SQLSTATE 23514" ;;
	external_ref) how="POST /admin/employees/external-ref (owner; SetEmployeeExternalRef: $(stmt_test SetEmployeeExternalRef)) -- refused by 00188: $E5_REF_ANSWER, SQLSTATE 23514" ;;
	full_name | first_name | last_name | employee_code)
		if [ "$API_REACH" = no ]; then how="only ${who:-no old statement} (/v1), whose two lookups skip an archived row and whose lock refuses one (part 2): unreachable"
		else how="${who:-no old statement} (/v1): part 2 found a way past the status tests, REACHABLE -- not run"; fi ;;
	*) if [ -z "$who" ]; then how="no old UPDATE sets it (part 1)"; else how="old statement(s) $who set it (part 1) -- not run"; fi ;;
	esac
	echo "ROLLBACK COST (named, not a failure): $f -- $n row(s) written back over the anonymised row -- $how"
	if [ "$n" != "$(e5_expected "$f")" ]; then
		E5_DIFFERS=$((E5_DIFFERS + 1))
		echo "ROLLBACK COST DIFFERS FROM deploy/README.md: $f -- measured $n, the README records $(e5_expected "$f") -- update the README's Q13 measurement"
		case $f in email | external_ref) E5_BELT_BROKEN="${E5_BELT_BROKEN:+$E5_BELT_BROKEN, }$f" ;; esac
	fi
done
[ -z "${E5_BELT_BROKEN:-}" ] || die "write 4: the old panel wrote $E5_BELT_BROKEN over the anonymised row although 00188 refused the request -- the belt did not hold"
if [ "$PD_OLD" -eq 0 ]; then
	pd_how="the old tree names employee_personal_details in 0 files: no old route writes it"
else
	pd_how="the old tree names employee_personal_details in $PD_OLD file(s): its writers are NOT inventoried here -- not shown"
fi
echo "ROLLBACK COST (named, not a failure): personal details (phone, address, nickname, birth date, gender, nationality, id card, passport, greeting language) -- $E5_PD row(s) with a value -- $pd_how"
PW_OLD=$({ grep -rlE 'employee_passwords|employee_password_links' "$OLD/db" "$OLD/internal" 2>/dev/null || true; } | wc -l | tr -d ' ')
if [ "$PW_OLD" -eq 0 ]; then pw_how="the old tree names neither table in any file: it has no writer of them"
else pw_how="the old tree names them in $PW_OLD file(s) -- not shown"; fi
echo "ROLLBACK COST (named, not a failure): app password and links -- $E5_PW row(s) -- $pw_how"
# The archive holds if every old statement that sets status tests it (part 1).
ST_UNTESTED=$(awk '/SET ([a-z_]+, )*status(,| --)/ && /NO status test/' "$WORK/e5-inventory" | wc -l | tr -d ' ')
if [ "$ST_UNTESTED" -eq 0 ]; then mark_how="00181's trigger keeps the mark; every old statement that sets status tests it (part 1): $(setters status | tr ',' ' ')"
else mark_how="00181's trigger keeps the mark; $ST_UNTESTED old statement(s) set status without testing it (part 1) -- not run"; fi
echo "ROLLBACK COST (named, not a failure): the anonymised mark and the archive -- '$E5_MARK' ($mark_how)"
[ "$E5_MARK" = "true deactivated" ] || blocked "write 4" "$mark" "the anonymised row lost its mark or its archive: '$E5_MARK'"
[ "$E5_PW" -eq 0 ] || blocked "write 4" "$mark" "the anonymised row holds $E5_PW app password or link rows after the old binary's writes"
say "write 4: the rollback cost over an anonymised row, measured -- $E5_WRITTEN of the $(echo $E5_FIELDS | wc -w | tr -d ' ') identifying columns written back by the old panel (email: POST /admin/employees/email $E5_EMAIL_ANSWER; external_ref: POST /admin/employees/external-ref $E5_REF_ANSWER; both refused by 00188, 23514 $(echo "$E5_BELT" | cut -d' ' -f1)), names and staff code reachable via /v1: $API_REACH, personal details $E5_PD, app credentials $E5_PW, the mark kept ('$E5_MARK'); $E5_DIFFERS column(s) differ from the README; a named cost, not a failure"

# WRITE 5 -- THE OLD BINARY'S RE-INVITATION OF THE 'password'-INVITED PERSON (E5's write 5). The old release issues an
# invitation with its own InsertInvite, which names no origin: the new schema's DEFAULT (00182) writes 'employer' and
# 00183's CHECK admits it. Its issuer also retires the person's pending invitations (95392f9e
# internal/invite, RetiredSiblings) -- and the (c) row is one. Both are measured and printed; a cost is a named line,
# not a failure (blocked() only on a 5xx or an ERROR line).
mark=$(log_mark)
W5_BEFORE=$(one -c "SELECT count(*) FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_INV'")
W5_PW_ID=$(one -c "SELECT id FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_INV' AND origin = 'password'")
[ -n "$W5_PW_ID" ] || blocked "write 5" "$mark" "the (c) 'password' invitation is not there before the re-invitation"
code=$(curl -sS -c "$JAR" -b "$JAR" -o "$WORK/w5-card.html" -w '%{http_code}' "$BASE/admin/employees?manage=$P_INV") || code=000
[ "$code" = 200 ] || blocked "write 5" "$mark" "the invited person's card answered $code"
W5_FORM=$(form_action "$WORK/w5-card.html" /admin/employees/invite)
binding "$WORK/w5-card.html" >"$WORK/w5.tb"
[ -s "$WORK/w5.tb" ] || blocked "write 5" "$mark" "the invited person's card carries no form binding"
code=$(curl -sS -c "$JAR" -b "$JAR" -H "Origin: $BASE" -o "$WORK/w5-done.html" -D "$WORK/w5.h" -w '%{http_code}' -X POST \
	"$BASE/admin/employees/invite?tb=$(cat "$WORK/w5.tb")" --data-urlencode "id=$P_INV") || code=000
case $code in 5?? | 000) blocked "write 5 (POST /admin/employees/invite)" "$mark" "the old binary answered $code" ;; esac
W5_LOC=$(location "$WORK/w5.h")
W5_ANSWER="$code${W5_LOC:+ ${W5_LOC%%\?*}}"
clean_since "write 5 (POST /admin/employees/invite)" "$mark"
W5_AFTER=$(one -c "SELECT count(*) FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_INV'")
W5_NEW=$(one -c "SELECT coalesce((SELECT origin || ' ' || (used_at IS NULL AND cancelled_at IS NULL AND expires_at > now())
    FROM employee_invites WHERE tenant_id = '$TENANT' AND employee_id = '$P_INV' AND id <> '$W5_PW_ID'
    ORDER BY created_at DESC, id DESC LIMIT 1), 'none')")
W5_PW=$(one -c "SELECT origin || ' ' || (cancelled_at IS NOT NULL) || ' ' || (used_at IS NOT NULL) FROM employee_invites WHERE tenant_id = '$TENANT' AND id = '$W5_PW_ID'")
echo "rollback-drill: write 5: the card draws the invite form: $([ -n "$W5_FORM" ] && echo yes || echo no); POST /admin/employees/invite answered $W5_ANSWER; the person's invitations $W5_BEFORE -> $W5_AFTER"
case $W5_NEW in
"employer true") echo "rollback-drill: write 5: the old binary's invitation reads origin 'employer', live (00182's DEFAULT; 00183's CHECK admits it)" ;;
none) echo "ROLLBACK COST DIFFERS: write 5 -- the old binary answered $W5_ANSWER and wrote no invitation row" ;;
*) echo "ROLLBACK COST DIFFERS: write 5 -- the old binary's invitation reads '$W5_NEW', want 'employer true' (origin, live)" ;;
esac
case $W5_PW in
"password true false") W5_COST=1
	echo "ROLLBACK COST (named, not a failure): the 'password' invitation -- 1 row cancelled by the old re-invitation (its pending siblings are retired); it keeps origin 'password' -- the person's staff sign-in invitation stops working and the new one is the employer's" ;;
"password false false") W5_COST=0
	echo "ROLLBACK COST (named, not a failure): the 'password' invitation -- 0 rows changed; it stays pending beside the old binary's invitation" ;;
*) W5_COST=-
	echo "ROLLBACK COST DIFFERS: the 'password' invitation reads '$W5_PW' after the old re-invitation (origin, cancelled, used)" ;;
esac
say "write 5: the old binary's re-invitation ($W5_ANSWER) -- new row '${W5_NEW}', the 'password' row '${W5_PW}' (origin, cancelled, used); a named cost, not a failure"

sleep 5
kill -0 "$SERVER_PID" 2>/dev/null || die "the old binary died"
# Write 4's two refusals are the only ERROR lines expected (e5_refused read each one); every other line fails.
OLD_ERRORS=$({ grep 'level=ERROR' "$SERVER_LOG" || true; } | { grep -vxFf "$WORK/e5-expected-errors" || true; })
[ -z "$OLD_ERRORS" ] || {
	printf '%s\n' "$OLD_ERRORS" >&2
	die "the old binary logged ERROR lines against the migrated schema"
}
stop_server
say "the old binary logged no ERROR line beyond write 4's two expected refusals ($(wc -l <"$WORK/e5-expected-errors" | tr -d ' ') lines) and stopped cleanly"

lap "DONE: $N_FAZ migrations above $OLD_LAST applied over the old seed; the new binary and then the old one each recorded a tap on the database at $NEW_HEAD; the old one served $X of $Y pages and the Q13 rows' pages, and wrote an invitation's acceptance, a password reset with a sign-in, a clock-out, the named rollback cost over an anonymised row ($E5_WRITTEN identifying columns written back; the address and the reference refused by 00188) and a re-invitation over a 'password' invitation ($W5_COST cancelled)"
