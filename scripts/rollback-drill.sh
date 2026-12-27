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
#      an 'api' plan slice with its log entries (00178), an employee's own leave request (00180); and a
#      connected app's grant carrying the scopes 00167/00173/00175/00176/00177 added, which the old
#      release's Developers section reads;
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
say "Faz A steps 1 and 3: no 'locations' manager, invite or session (0 0 0); Faz D: 0 locked unit-weeks in every business; Faz F switches 0 / 0"

# ==================================================================================================
lap "7. the OLD binary on the migrated database: start, tap, panel, employee page, log"
# ==================================================================================================
[ "$(one -c "SELECT max(version_id) FROM goose_db_version WHERE is_applied")" -eq "$NEW_HEAD" ] || die "the database moved"
smtp_sink
start_server "$WORK/tappa-old" "$OLD_PORT" old
say "the old binary (last migration $OLD_LAST) started against a database at $NEW_HEAD"
tap "$OLD_PORT" old "$E_OLD"

# My hours on for the drill's business, the way the old release stores the owner's choice (95392f9e
# db/queries/tenants.sql SetTenantStaffHoursWeeks: NULL is off, else 1, 2, 4 or 13 weeks -- 00117's CHECK). Off,
# /me/hours is the router's 404 by design and measures nothing (the first two runs).
sql -c "UPDATE tenants SET staff_hours_weeks = 4 WHERE id = '$TENANT'" >/dev/null || die "the My hours switch could not be set"

# The panel, signed in as the business's owner (the seed's documented dev-only password). The landing page is read
# from the sign-in's own Location, never assumed: the first run (51983345290) asked for /admin/dashboard, which the
# old release does not route.
BASE=http://localhost:$OLD_PORT
JAR=$WORK/panel.cookies
one -c "SELECT email FROM admin_users WHERE id = '$OWNER_ID'" >"$WORK/owner-email"
[ -s "$WORK/owner-email" ] || die "the owner's sign-in address could not be read"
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

# ==================================================================================================
lap "8. the OLD binary's writes on the migrated database: an invitation accepted, a password reset, a clock-out"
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

sleep 5
kill -0 "$SERVER_PID" 2>/dev/null || die "the old binary died"
OLD_ERRORS=$(grep 'level=ERROR' "$SERVER_LOG" || true)
[ -z "$OLD_ERRORS" ] || {
	printf '%s\n' "$OLD_ERRORS" >&2
	die "the old binary logged ERROR lines against the migrated schema"
}
stop_server
say "the old binary logged no ERROR line and stopped cleanly"

lap "DONE: $N_FAZ migrations above $OLD_LAST applied over the old seed; the new binary and then the old one each recorded a tap on the database at $NEW_HEAD; the old one served $X of $Y pages and wrote an invitation's acceptance, a password reset with a sign-in, and a clock-out"
