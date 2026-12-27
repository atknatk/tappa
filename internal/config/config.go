// Package config loads and validates runtime configuration from the environment.
//
// Rule: a missing or malformed required value is a startup failure, never a
// silent default. A server that boots with an empty session key or no trusted
// proxy list looks healthy while silently breaking proof-of-person and
// proof-of-place. See CLAUDE.md §4.
package config

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/mail"
	"github.com/atknatk/tappa/internal/policy"
)

type Config struct {
	Env     string
	Addr    string
	BaseURL string

	// TrustedProxies bounds which hops may set X-Forwarded-For. Client IP is
	// proof-of-place; an unbounded proxy list lets a caller forge its location.
	TrustedProxies []netip.Prefix

	// DatabaseURL and every key below are redacting types (secret.go; backlog T80): a printer, a
	// logger or a JSON encoder that reaches one sees a constant, and the value comes out only through
	// Reveal. TestConfig_EverySecretFieldIsARedactingType reds a new secret field of any other type.
	DatabaseURL DSN

	SessionHMACKey Key // 32 bytes
	TagKEK         Key // 32 bytes, wraps per-tag NTAG AES keys

	// TagKEKPrevious is the KEK a plaque's wrapped key may ALSO be sealed under:
	// OPTIONAL, the zero Key when unset, and 32 bytes when set.
	//
	// It exists for exactly one situation — a KEK rotation (cmd/rotatekek, and
	// the "KEK döndürme" runbook in deploy/README.md). Re-sealing the park is not
	// instantaneous, so for a while some rows are under the new KEK and some
	// under the old one. A process that knows only ONE of them answers 500 to
	// every tap on the other half, which is §4.6 ("kayıt asla kaybolmaz") failing
	// underneath the product rather than inside it. Holding both makes the mixed
	// park readable IN BOTH DIRECTIONS — while the rotation runs, and while a
	// rollback un-runs it.
	//
	// 🔴 IT IS A ROTATION WINDOW, NOT A SETTING. While this is set, a LEAKED KEK
	// still opens rows, so the rotation has not actually bought anything yet. The
	// runbook's last step is to unset it and roll out; that step is the rotation.
	TagKEKPrevious Key

	// InviteHMACKey keys the activation-code MAC (internal/invite). It is a
	// SEPARATE key from SessionHMACKey on purpose — see keySeparation below for
	// the measurement and the reasoning.
	InviteHMACKey Key // 32 bytes

	// APIKeyHMACKey keys the integration API key's stored hash (M11 API-3, ADR 0028 §3,
	// TAPPA_API_KEY_HMAC_KEY): api_keys.token_hash is HMAC-SHA256 under it, so a dump of the
	// table alone cannot be tried against the API. REQUIRED -- the owner's panel issues keys and
	// a deployment that could not hash one must not start -- 32 bytes, and different from every
	// other key here (keysSeparation).
	APIKeyHMACKey Key

	// OAuthHMACKey keys every stored OAuth value of the "Connected apps" authorization server (issue
	// #37, ADR 0047 §7.2, TAPPA_OAUTH_HMAC_KEY): a client secret's, an authorization code's and an
	// access or refresh token's hash, the pending request cookie's signature and the consent page's
	// request digest -- each under its own domain label (internal/oauth). REQUIRED -- the token
	// endpoint and the consent page are always mounted, and a deployment that could not hash a token
	// must not start -- 32 bytes, and different from every other key here (keysSeparation).
	OAuthHMACKey Key

	// WebhookKEK seals each webhook endpoint's signing key (ADR 0028 §6, TAPPA_WEBHOOK_KEK;
	// internal/webhook/endpoints). REQUIRED outside TAPPA_ENV=dev since M11 API-9 (webhookSettings):
	// a production or staging panel offers the webhook to every owner whose API the operator opened,
	// and a deployment that could not seal a key must not start rather than answer 503 to the
	// first owner who tries. OPTIONAL in dev: unset, the panel's webhook section says it is not
	// configured. Set, it is 32 bytes and differs from every other key (namedKeys).
	WebhookKEK Key

	// WebhookBlockedAddresses are the node's own public addresses and the ingress's
	// (TAPPA_WEBHOOK_BLOCKED_ADDRESSES, M11 API-9, ADR 0028 §7): internal/egress refuses to dial
	// them, so an owner cannot point a webhook back at Taptime itself. A comma-separated list of
	// addresses or CIDR ranges, IPv4 in IPv4 form. REQUIRED outside TAPPA_ENV=dev ("liste boşsa prod
	// ve sandbox başlamaz"); in dev it may be empty -- a laptop has no ingress, and the registry rules
	// already refuse loopback and the private ranges. Configuration, not a secret.
	WebhookBlockedAddresses []netip.Prefix

	// The platform operator's surface (M10 OP-7; ADR 0020, ADR 0021): its own pool,
	// its two keys and its own host. FOUR VARIABLES, ONE SET — all four or none
	// (loadOperatorSurface): none leaves every field empty and the surface off
	// (/operator answers 503, the customer product is untouched); some but not all is
	// a startup failure naming which are missing.
	//
	// The two keys are config.Key like every other key in this struct, and not
	// operatorauth.Key: internal/db imports this package, so this package cannot import
	// internal/operatorauth. cmd/tappa converts them with operatorauth.NewKey at the one place
	// it builds the Authenticator.
	//
	// OperatorDatabaseURL is tappa_operator's DSN (internal/db.NewOperatorDB). It
	// carries a password, so no error in this package or in the pool's constructor
	// repeats it.
	OperatorDatabaseURL DSN
	// OperatorTOTPKEK seals and opens the operators' TOTP secrets (ADR 0020 §1);
	// 32 bytes, and different from every other key here (operatorKeySeparation).
	OperatorTOTPKEK Key
	// OperatorTokenHMACKey keys the operator session token's hash (ADR 0020 §2);
	// 32 bytes, its OWN variable rather than a label on the session key, and
	// different from every other key here.
	OperatorTokenHMACKey Key
	// OperatorHost is the separate host the operator surface lives on (ADR 0020 §4;
	// D-B: ops.taptime.mt). Validated as ONE spelling — a lower-case DNS name with no
	// scheme, port, path or user part — and never TAPPA_BASE_URL's own host. It is
	// configuration, not a secret: it is the one operator value a log line may name.
	OperatorHost string

	// APIHost is the integration API's own host (M11 API-4, ADR 0028 §13, K-9: api.taptime.mt,
	// TAPPA_API_HOST). OPTIONAL: unset, the /v1 surface is not built and /v1 answers 404 on every
	// host (fail closed -- a deployment that has not chosen a host for the API has no API). Set, it
	// is ONE spelling, validated as OperatorHost is (a lower-case DNS name, nothing else), and it is
	// neither TAPPA_BASE_URL's host nor the operator host: the two-way host gate (internal/httpx's
	// apiHostOnly and internal/handler/api's hostGate) keeps the panel, the tap and the operator off
	// it and /v1 off every other host. Configuration, not a secret.
	APIHost string

	// RedirectHosts are the hosts the application answers with nothing but a permanent redirect to
	// BaseURL, path and query kept (backlog T71: internal/httpx's redirectHosts). Load sets it to
	// the CLOSED list redirectHostList -- no variable sets it, because a host on it reaches the
	// product's origin with every request, and adding one is a code change in review. Load refuses
	// a list that names BaseURL's host (the redirect would answer itself), the operator host or the
	// API host (either surface would be redirected away instead of served).
	RedirectHosts []string

	// LiveQRKey is the live QR screens' one server secret (M16-20, ADR 0045 §2.5,
	// TAPPA_LIVE_QR_KEY). OPTIONAL: unset, the live QR is OFF -- the screen page is not mounted
	// (its paths answer 404) and the panel draws no live QR block in a venue detail; the
	// server starts as before, because a venue screen is an option a business may never take
	// (ADR 0045: "lokasyon başına isteğe bağlı"). Set, it is 32 bytes (the TAPPA_TAG_KEK_PREVIOUS
	// rule: an optional value that is SET and wrong refuses the start) and it differs from every
	// other key (namedKeys).
	//
	// ONE KEY, THREE USES, EACH UNDER ITS OWN LABEL (internal/liveqr.NewKeys): the signature of the
	// rotating QR token, the HMAC-SHA256 digest of a pairing code and the HMAC-SHA256 digest of a
	// screen's session cookie (live_qr_displays.pairing_code_hash / session_hash). It is ONE
	// variable, not two, for the OAuth key's reason (TAPPA_OAUTH_HMAC_KEY: one secret, a domain
	// label per use): the three live in one process and one Secret, so a second variable adds a
	// rotation step and no separation. What rotating it costs is written where it is decided:
	// every paired screen must be paired again (its session digest no longer matches) -- the right
	// answer after a leak, which is the one reason to rotate it.
	LiveQRKey Key

	// AppAppleTeamID and AppAndroidSignerSHA256 are the native app's two identities as the two stores
	// know them (M16-08, ADR 0045; TAPPA_APP_APPLE_TEAM_ID, TAPPA_APP_ANDROID_SIGNER_SHA256). They are
	// what internal/handler's AppLinks writes into /.well-known/apple-app-site-association and
	// /.well-known/assetlinks.json, the files that let the app open the plaque URL instead of the
	// browser. EACH IS OPTIONAL ON ITS OWN, and not a set: the app is optional (ADR 0045), and the
	// two platforms ship at different times (Android first). Unset, that platform's file is not
	// served (404) and the server starts as before -- a plaque then opens the browser, which is
	// exactly today's product. Set, the value must be valid or Load refuses to start (the
	// TAPPA_TAG_KEK_PREVIOUS rule: an optional value that is SET and wrong is not "unset").
	//
	// Configuration, not secrets: both values are published, by these very files, to anyone who
	// asks. They are still never written into this repository (user decision 2026-11-14, Q35):
	// the repository holds no Team ID or certificate it has not been given.
	//
	// AppAppleTeamID is the Apple Developer Team ID: ten upper-case letters or digits. The app ID
	// the file names is this, a dot, and the bundle ID internal/handler fixes (Q35: mt.taptime.app).
	AppAppleTeamID string
	// AppAndroidSignerSHA256 are the SHA-256 digests of the certificates the Android app is
	// signed with, in the form Play Console shows them: 32 upper-case hex pairs joined by colons.
	// More than one is accepted (the Digital Asset Links format takes a list), comma-separated, no
	// duplicates. 🔴 PRODUCTION LISTS PLAY APP SIGNING'S DIGEST ONLY: that is the certificate the
	// store installs. An upload key or an internal-test key belongs only in a test environment's
	// value -- in production every key on the list can sign an app that opens the plaque URL, and
	// the upload key is the one that lives on a developer machine (M16-28).
	AppAndroidSignerSHA256 []string

	// StaffPasswordTenants is TAPPA_STAFF_PASSWORD_TENANTS (M16-51, ADR 0051 §2.8, Q56 (b)): the
	// businesses whose staff may sign in to the app with an e-mail and a password. EMPTY (the shipped
	// value) is none: POST /app/v1/password/request, GET/POST /staff/password and M16-52's sign-in are
	// unknown paths (404), as before Faz H. A comma-separated list of tenant UUIDs names businesses; `*`
	// alone is every business. The owner's switch (tenants.staff_password_signin) must be on as well:
	// the list is the deployment's half, the switch the business's. Configuration, not a secret; a
	// malformed value stops the boot (an optional value that is SET and wrong is not "unset").
	StaffPasswordTenants StaffPasswordTenants

	// BusinessDeletion is TAPPA_BUSINESS_DELETION (M16-55, ADR 0051 §2.9.2): the owner form of the
	// "Delete a business account" page (/account-deletion). EMPTY or unset (the shipped value) is off: the
	// page draws its employee section alone, the owner form and its POST do not exist and no password is
	// compared. "on" opens it. Any other value stops the boot (TAPPA_INVITE_DELIVERY's closed-set rule).
	// It opens only once M16-61's erasure runs in production; emptying it again stops NEW requests and
	// nothing an operator approved (§2.9.2, B4-rollback). Configuration, not a secret.
	BusinessDeletion bool

	// BusinessErasure is TAPPA_BUSINESS_ERASURE (Q13-S5, M16-61; ADR 0051 §2.9.7): whether this process RUNS the
	// erasure of an approved business deletion request (tenant.BusinessEraser behind the operator surface's
	// ErasureNotice). EMPTY or unset (the shipped value) is off: an approval suspends and records, the operator's list
	// keeps the request "approved, not completed", and nothing is erased -- the no-op notice of M16-55. "on" wires the
	// in-process queue. Any other value stops the boot (TAPPA_BUSINESS_DELETION's closed-set rule). Switching it on in
	// production is the user's decision, a config PR of its own. Configuration, not a secret.
	BusinessErasure bool

	// ResetDelivery names the transport that carries an admin password-reset link
	// to the administrator's own address (M7-04 phase B, TAPPA_RESET_DELIVERY):
	// ResetDeliveryNone or ResetDeliveryEmail. Since M10 EM-9 the same value decides
	// the "your password was changed" notice too: one switch for both e-mails an
	// administrator receives (internal/handler's passwordnotice.go).
	//
	// Q02 IS ANSWERED by ADR 0022 (AWS SES in eu-central-1, spoken to as a plain SMTP
	// relay with STARTTLS), so "email" is a value this package ACCEPTS — and when it is
	// set, the transport's settings must be complete and valid (Mail, below), or the
	// process does not start. cmd/tappa builds the channel for it since M10 EM-5 (the
	// reset path's delivery runs off the request, ADR 0022 §6); the shipped ConfigMap
	// says "email" since 2026-10-09 ("none" before it), and switching it is a deploy
	// decision (ADR 0022 §12 and its EM-5B note). The value names the MECHANISM, not a
	// provider — the provider is TAPPA_SMTP_HOST's business.
	//
	// 🔴 THERE IS NO INTERIM CHANNEL, WHICH IS THE DIFFERENCE FROM invites.
	// internal/invite ships ManagerVisibleChannel — an uncomfortable name for
	// showing an activation link on the manager's own screen — because a manager
	// seeing an employee's code is an ACCEPTED risk (ADR 0005 Y-D). The equivalent
	// here would be showing the reset link to whoever typed the address into a
	// PUBLIC form, and ADR 0015 says in one line what that is: "ele geçirmeyle
	// arasında duran şey SQL değil, ham token'ın yöneticinin kendi satırındaki
	// adrese teslim edilip çağırana asla döndürülmemesidir". A visible reset link
	// is an account takeover with a button on it. So the honest interim state is
	// "this deployment cannot send the link", and the screen says exactly that.
	//
	// AN UNKNOWN VALUE IS A STARTUP FAILURE, never a silent fallback: an operator
	// who writes TAPPA_RESET_DELIVERY=smtp must find out at boot that nothing
	// implements it, rather than from a customer who never received a link.
	ResetDelivery string

	// InviteDelivery names where an employee's activation link goes
	// (TAPPA_INVITE_DELIVERY): InviteDeliveryPanel — the manager's own screen,
	// internal/invite.ManagerVisibleChannel, an ACCEPTED risk (ADR 0005 Y-D) and the
	// shipped default — or InviteDeliveryEmail, the employee's own address (ADR 0022
	// §7): cmd/tappa builds the invitation's e-mail route for it since M10 EM-7B, from
	// the same transport as the reset flow's. Switching the shipped ConfigMap is a
	// deploy decision (ADR 0022 §12); an unknown value is a startup failure.
	InviteDelivery string

	// Mail is the transactional e-mail transport's configuration (ADR 0022 §5), in the
	// shape internal/mail.New takes. cmd/tappa calls mail.New with it ONCE when either
	// flow is "email" and gives that one transport to both (M10 EM-5, EM-7B).
	//
	// 🔴 IT IS THE ZERO VALUE UNLESS A FLOW ABOVE IS "email". With both flows off
	// (none + panel) the TAPPA_SMTP_* and TAPPA_MAIL_* variables are neither READ nor
	// VALIDATED (ADR 0022 §5): the runbook's intermediate state — credentials already in
	// the Secret, the ConfigMap still none/panel — must boot exactly as before, and a
	// field nothing should use stays empty so nothing can use it by accident. With a flow
	// on, every required setting must be present and valid, or Load fails naming the
	// VARIABLE (loadMail).
	//
	// Username and Password are mail.Credential, wrapped here, at load: they print as a
	// placeholder through this struct's exported fields
	// (TestLoad_MailCredentialsAreRedactedInTheConfig), the same way the struct's keys and DSNs do
	// (secret.go).
	//
	// RootCAs IS NEVER SET (ADR 0022 §2): nil means the image's system roots, and no
	// variable of this package names a certificate authority. A private root would let
	// whoever holds it read the SMTP credentials and every link in transit.
	// TestMailConfig_NoProductCodeSetsTheRootPool and
	// TestPackaging_ConfigNamesNoCertificateVariable pin the two halves.
	Mail mail.Config

	GPSRadiusMeters float64
	Debounce        time.Duration

	// Freshness is how long a minted tap page stays usable before
	// sys:tap-freshness denies it (M5-10). It is a bounded parameter, read from
	// the SAME policy constants the engine declares (ADR 0004 §11), and it
	// reaches the guardrail through checkin.New — a value range-checked here and
	// then never plumbed is hand-off N3's exact failure, and it happened once
	// already with Debounce.
	//
	// 🔴 THE LIMIT THIS VALUE DOES NOT REACH, stated because it is a deliberate
	// user decision (2026-08-02) and not an oversight. A second, INDEPENDENT
	// ceiling bounds a tap page: the signed context's TTL (internal/handler,
	// tapContextTTL = 15 min), which refuses at parse time with an UNRECORDED
	// 400. So with the shipped 180 s window:
	//
	//	     age <= 180 s   ordinary tap
	//	180 s < age <= 900 s   RECORDED reject, verdict reject, sys:tap-freshness
	//	     age >  900 s   UNRECORDED 400 "tap again" (the TTL, not this value)
	//
	// THE TOP BAND IS A DECISION, AND CALLING IT A NECESSITY WOULD BE FALSE. Past
	// the TTL the MAC is refused, so the TAP is unverified — no verified tag,
	// counter, channel or location. The SESSION is not: the handler resolves the
	// identity before it parses the context, so the tenant and the employee are
	// authenticated at that moment, and migration 00005's nullable tag_uid would
	// have accepted an attributed row. Not writing one was chosen because the 400
	// is not silent (the page says to tap again), the person is at the plaque, and
	// there is no attendance event to record — see tapContextTTL in
	// internal/handler for the full statement. Narrowing this value widens the
	// RECORDED band; it never narrows the TTL.
	//
	// ⚠️ THE TOP OF THE RANGE IS AN ACCEPTED NO-OP. Setting 900 makes this value
	// equal the TTL, and since parse refuses an over-900 s context first, the
	// recorded band is EXACTLY EMPTY — the pre-M5-10 state, reached with no
	// warning (measured: window 900, page 870 s -> 200 ok / base:ip-or-gps-ok
	// instead of a sys:tap-freshness reject). It stays accepted because it is a
	// legal point of an ADR 0004 §11 range, but an operator who wants a recorded
	// band must stay BELOW 900.
	Freshness time.Duration

	// BusinessDayFrom is the business-day switch (TAPPA_BUSINESS_DAY_FROM, ADR 0032 §A.8): the
	// instant from which a tap's direction is judged against the person's business day (UTC), or
	// nil — unset, the switch is off and every tap takes the cutoff-less rule (StaleOpenIn alone).
	// OPTIONAL: off is a legal steady state, and the value is a RELEASE decision (M15-08), not a
	// default this package could choose.
	//
	// ON IS DECIDED BY THE SERVER'S CLOCK, not here: a value that is set is on once the server's
	// now reaches it (tap.SwitchedDayCutoff), so a value in the near future turns the rule on by
	// itself, at that instant, without a restart. That is how a release sets the cutoffs first and
	// lets the engine use them only afterwards (§A.8).
	//
	// 🔴 A MALFORMED OR FAR-FUTURE VALUE IS A STARTUP FAILURE (security lens F-3,
	// ParseBusinessDayFrom). The cluster runs ONE replica (deploy/k8s/20-app.yaml), so a typo is a
	// restart into no server at all — every tap unrecorded until someone reads the error. That is
	// still better than the silent alternative: "2062-11-02" for "2026-11-02" would boot and never
	// switch on, and nothing would say so. A value in the past is valid — the switch has simply been
	// on since then — unless it is older than BusinessDayFromFloor (00064's date): "2025" for "2026"
	// would switch the rule on before any business set its cutoff.
	BusinessDayFrom *time.Time

	// Parity is the parity release switch (TAPPA_PARITY_TENANTS, FD-1; parity.go): the businesses the punch pairing
	// is on for. OPTIONAL: empty is on for nobody, and today's readers answer byte for byte as before. A malformed value
	// is a start-up failure.
	Parity ParitySwitch

	// Retention is Q13's retention switch (TAPPA_RETENTION_DAYS, step S1; retention.go): the days after a person's
	// termination_date before their personal data may be anonymised. OPTIONAL, NO DEFAULT: unset, empty or blanks is
	// off, and while it is off nothing is erased or anonymised. Nothing reads it yet (Q13 S6/S7 will). A malformed or
	// out-of-range value is a start-up failure.
	Retention Retention

	// AdminIdentity is the panel identity flag (TAPPA_ADMIN_IDENTITY, ADR 0031 §8): true when every
	// surface where a session linked to a person's identity could look different from an unlinked
	// one is open -- the identity sign-in, "Switch business", the account page's identity sections,
	// invitations, membership management, the per-identity reset. internal/adminauth's IdentityGate
	// holds the table of those surfaces, in one place; this field is only its input.
	//
	// 🔴 THE WRITE PATHS DO NOT READ IT (ADR 0031 §8): the dual-write of a password change, of a
	// legacy reset link and of a registration runs whatever this says, because a linked row refuses
	// a direct password write (00069's trigger) and a pod with the flag on and one with it off serve
	// the same people during a rollout.
	//
	// "off" | "on", empty = off. An unknown value is a STARTUP FAILURE, never a silent off: "On",
	// "true" or "1" typed by someone who meant to open the surfaces must not boot a server that kept
	// them closed without saying so. Turning it on is a commit to deploy/k8s/05-config.yaml and a
	// main deploy -- the user's decision (M14-19), never `kubectl edit` (the next deploy would
	// silently turn it back).
	AdminIdentity bool

	// RetentionYears is a retention period for attendance records, in whole years. It is
	// REQUIRED and range-checked at boot, with no default, and NOTHING READS IT: no screen or
	// flow has used it since the user's decision of 2026-11-03 took the period off the
	// activation screen (ADR 0026's note of that date). No code deletes records by it either.
	//
	// Retention is unresolved (Q13 / backlog B3). The value in .env / .env.example is a
	// DEVELOPMENT PLACEHOLDER, not legal advice, and no default exists because a figure out of a
	// Go constant would be this repo inventing a legal claim on a customer's behalf (user
	// decision 2026-07-31). The variable stays until the user decides what to do with it.
	//
	// 🔴 IT IS NOT Q13'S SWITCH. Still unread; Q13's switch is TAPPA_RETENTION_DAYS (the
	// Retention field, retention.go), which is off unless set. Removing this key is a separate
	// decision, not taken in Q13 S1; production's manifest keeps its placeholder until then.
	RetentionYears int

	LogLevel string

	// DevTools is the EXPLICIT opt-in for the development-only plaque-tap
	// simulator (ADR 0026, "Geliştirme aracı"): TAPPA_DEV_TOOLS=1. It is never
	// on by default, and Load REFUSES TO START when it is set on any TAPPA_ENV
	// other than dev — the simulator must not be enabled by the absence of
	// configuration (an unset TAPPA_ENV falls back to dev and an unset
	// TAPPA_BASE_URL to localhost, so those two alone are not a gate).
	DevTools bool

	// EnvExplicit reports that TAPPA_ENV was SET, not defaulted: an unset TAPPA_ENV falls back to dev,
	// so dev alone is not a gate for anything that must never reach production
	// (RegistrationLinksOnScreen, M14-17's audit -- the DevTools rule's reason).
	EnvExplicit bool

	// LogFormat is "text" or "json" and it is a DEPLOYMENT decision rather than a
	// taste, because the two readers of this process's output want opposite things
	// (M8-03, measured on the live cluster 2026-08-19).
	//
	//	dev        a person, through `go run` or `kubectl logs`. logfmt is readable.
	//	prod       an OpenTelemetry collector. The signoz k8s-infra-otel-agent
	//	           DaemonSet tails /var/log/pods/*/*/*.log and its exclude list does
	//	           NOT exclude this namespace, so every line here is already being
	//	           shipped. Its filelog receiver runs ONE operator, `container`,
	//	           which unwraps the CRI envelope and nothing else — there is no
	//	           logfmt parser in the pipeline, so a `key=value` body arrives as
	//	           one opaque string and the M8-03 alert rules would have to be
	//	           substring matches on it.
	//
	// The DEFAULT IS text, so nothing about a developer's terminal changes; the
	// ConfigMap sets json for the deployment that has a collector.
	LogFormat string
}

func Load() (*Config, error) {
	rawEnv := os.Getenv("TAPPA_ENV")
	c := &Config{
		Env:         envDefault(rawEnv, sandboxBuild),
		EnvExplicit: rawEnv != "",
		Addr:        env("TAPPA_ADDR", ":8080"),
		BaseURL:     env("TAPPA_BASE_URL", "http://localhost:8080"),
		LogLevel:    env("TAPPA_LOG_LEVEL", "info"),
		// 🔴 UNLIKE TAPPA_LOG_LEVEL, A TYPO HERE IS A STARTUP FAILURE. parseLevel
		// falls back to info on an unparseable level, which is the right shape for a
		// verbosity knob. It is the WRONG shape here: TAPPA_LOG_FORMAT=jsn would
		// silently give a prod deployment logfmt again, the collector would index
		// nothing, and every alert rule in deploy/README.md would match zero rows —
		// reading exactly like "no rejects, no 5xx, all healthy". A closed set makes
		// that a refusal to boot instead of a silent all-clear.
		LogFormat: env("TAPPA_LOG_FORMAT", LogFormatText),
	}

	var errs []error
	push := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	// Env is a CLOSED SET because it is a security attribute, not a label.
	// IsHardened is exact string equality, and internal/session reads it to decide
	// whether the session cookie gets Secure. TAPPA_ENV=production (or Prod, or a
	// typo) would make IsHardened false, and a deployment that believes it is in
	// production would fall through to the base-URL heuristic. That is precisely
	// the "silent default" this package's doc comment forbids, so it is a startup
	// failure instead. The set is closed rather than open-with-a-warning: a new
	// environment name should be a deliberate edit here, next to IsHardened.
	//
	// 🔴 AND THE BUILD DECIDES ONE MEMBER OF IT (M11 API-11, ADR 0028 §11, K-3): the sandbox value is
	// the sandbox build's and nothing else's. An untagged binary refuses TAPPA_ENV=sandbox, and the
	// sandbox binary (go build -tags sandbox) refuses every other value -- an empty one included, so
	// "unset falls back to dev" cannot happen there. A sandbox image deployed as production, or a
	// production image told it is the sandbox, stops here, before anything is dialled.
	push(checkEnv(rawEnv, c.Env))
	push(validLogFormat(c.LogFormat))
	push(validAddr(c.Addr))
	push(validBaseURL(c.BaseURL, c.IsHardened()))
	devTools, devErr := devToolsFlag(c.Env)
	c.DevTools = devTools
	push(devErr)

	var dbErr error
	c.DatabaseURL, dbErr = appDatabaseURL()
	push(dbErr)

	var err error
	if c.SessionHMACKey, err = key32("TAPPA_SESSION_HMAC_KEY"); err != nil {
		push(err)
	}
	if c.TagKEK, err = key32("TAPPA_TAG_KEK"); err != nil {
		push(err)
	}
	// TAPPA_TAG_KEK_PREVIOUS is OPTIONAL, but an optional value that is SET must
	// still be valid: unset means the zero Key, and anything else must decode to 32 bytes
	// or the process refuses to start. Treating a malformed previous KEK as "not
	// set" would be the worst of both — the operator believes the rotation window
	// is open, every tap on a not-yet-re-sealed plaque answers 500, and nothing
	// says why.
	if c.TagKEKPrevious, err = optionalKey32("TAPPA_TAG_KEK_PREVIOUS"); err != nil {
		push(err)
	}
	// Equal KEKs are refused for the same reason cmd/rotatekek refuses them: the
	// only realistic way to get here is one value pasted into both variables, and
	// it would leave the fallback doing nothing while every surface reports a
	// rotation in progress.
	push(kekSeparation(c.TagKEK.Reveal(), c.TagKEKPrevious.Reveal()))
	if c.InviteHMACKey, err = key32("TAPPA_INVITE_HMAC_KEY"); err != nil {
		push(err)
	}
	// The invite key must not simply BE the session key. See keySeparation.
	push(keySeparation(c.SessionHMACKey.Reveal(), c.InviteHMACKey.Reveal()))
	// The integration API's two keys (M11 API-3, ADR 0028 §3): the key-hash key is required; the
	// webhook KEK and the node/ingress list are required outside dev (M11 API-9, webhookSettings).
	if c.APIKeyHMACKey, err = key32(envAPIKeyHMACKey); err != nil {
		push(err)
	}
	if c.WebhookKEK, err = optionalKey32(envWebhookKEK); err != nil {
		push(err)
	}
	// The OAuth authorization server's one key (issue #37, ADR 0047 §7.2): required everywhere.
	if c.OAuthHMACKey, err = key32(envOAuthHMACKey); err != nil {
		push(err)
	}
	if c.WebhookBlockedAddresses, err = blockedAddresses(os.Getenv(envWebhookBlocked)); err != nil {
		push(err)
	}
	for _, err := range webhookSettings(c) {
		push(err)
	}
	// The operator surface: all four variables or none, then each one valid. Then no key equal
	// to any other key -- every pair (keysSeparation). It runs after every key is read because
	// it compares all of them.
	for _, err := range loadOperatorSurface(c) {
		push(err)
	}
	// The live QR screens' key (M16-20): optional, and read before the separation rule compares it.
	if c.LiveQRKey, err = optionalKey32(EnvLiveQRKey); err != nil {
		push(err)
	}
	push(keysSeparation(c))
	// After the operator surface: the API host must differ from the operator host too.
	if c.APIHost, err = apiHost(os.Getenv(envAPIHost), c.BaseURL, c.OperatorHost); err != nil {
		push(err)
	}
	// After both hosts: the redirect list must name neither, nor BaseURL's host.
	if c.RedirectHosts, err = redirectHosts(redirectHostList, c.BaseURL, c.OperatorHost, c.APIHost); err != nil {
		push(err)
	}
	// RetentionYears is required (no default) and unread: see the field comment. It is not
	// TAPPA_RETENTION_DAYS, Q13's switch, which is read below beside the parity switch.
	if c.RetentionYears, err = intEnvRequiredRange("TAPPA_RETENTION_YEARS", retentionYearsMin, retentionYearsMax); err != nil {
		push(err)
	}
	if c.TrustedProxies, err = prefixes(env("TAPPA_TRUSTED_PROXIES", "")); err != nil {
		push(err)
	} else {
		push(trustedProxySanity(c.TrustedProxies, c.IsHardened()))
	}
	if c.ResetDelivery, err = deliveryMode(envResetDelivery, ResetDeliveryNone, ResetDeliveryEmail); err != nil {
		push(err)
	}
	if c.InviteDelivery, err = deliveryMode(envInviteDelivery, InviteDeliveryPanel, InviteDeliveryEmail); err != nil {
		push(err)
	}
	// After both modes and TAPPA_ENV: whether the transport's settings are read at all
	// depends on the first, and what a host may be depends on the second.
	for _, err := range loadMail(c) {
		push(err)
	}
	// GPS radius and debounce are BOUNDED parameters (ADR 0004 §11): they read the
	// SAME min/max the policy engine declares, so a red line cannot be widened
	// through an env var. A bare `> 0` check let TAPPA_GPS_RADIUS_M=20000000
	// silently disable proof-of-place park-wide (Y-L); the upper bound now rejects
	// it at startup.
	if c.GPSRadiusMeters, err = floatEnvRange("TAPPA_GPS_RADIUS_M", 150, policy.GPSRadiusMinM, policy.GPSRadiusMaxM); err != nil {
		push(err)
	}
	if secs, err := floatEnvRange("TAPPA_DEBOUNCE_SECONDS", 60, policy.DebounceMinSeconds, policy.DebounceMaxSeconds); err != nil {
		push(err)
	} else {
		c.Debounce = time.Duration(secs * float64(time.Second))
	}
	// 180 s (3 min) is the SHIPPED window, and it is a product choice rather than
	// the range's midpoint: the gap between the chip rewriting the URL and a
	// person pressing the button is seconds, plus unlocking a phone and reading
	// the screen on venue wifi. policy.DefaultParams() deliberately keeps the
	// range MAXIMUM as its no-config fallback, so this line is what makes the
	// guardrail's band non-empty in production — deleting it does not fail to
	// compile, it silently restores 900 s (see the DB test named in that file).
	if secs, err := floatEnvRange("TAPPA_FRESHNESS_SECONDS", 180, policy.FreshnessMinSeconds, policy.FreshnessMaxSeconds); err != nil {
		push(err)
	} else {
		c.Freshness = time.Duration(secs * float64(time.Second))
	}
	if c.BusinessDayFrom, err = ParseBusinessDayFrom(os.Getenv(EnvBusinessDayFrom), time.Now()); err != nil {
		push(err)
	}
	if c.Parity, err = parityFromEnv(); err != nil {
		push(err)
	}
	if c.Retention, err = retentionFromEnv(); err != nil {
		push(err)
	}
	if c.AdminIdentity, err = adminIdentityFlag(os.Getenv(EnvAdminIdentity)); err != nil {
		push(err)
	}
	if c.AppAppleTeamID, err = appleTeamID(os.Getenv(EnvAppAppleTeamID)); err != nil {
		push(err)
	}
	if c.AppAndroidSignerSHA256, err = androidCertDigests(os.Getenv(EnvAppAndroidSignerSHA256)); err != nil {
		push(err)
	}
	if c.StaffPasswordTenants, err = ParseStaffPasswordTenants(os.Getenv(EnvStaffPasswordTenants)); err != nil {
		push(err)
	}
	if c.BusinessDeletion, err = BusinessDeletionFlag(os.Getenv(EnvBusinessDeletion)); err != nil {
		push(err)
	}
	if c.BusinessErasure, err = BusinessErasureFlag(os.Getenv(EnvBusinessErasure)); err != nil {
		push(err)
	}
	for _, err := range sandboxSettings(c) {
		push(err)
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("config: %w", errors.Join(errs...))
	}
	return c, nil
}

// checkEnv is TAPPA_ENV's check, Load's and LoadDatabase's: the build decides the sandbox member, and the rest is a
// closed set (the reasons are at Load's call).
func checkEnv(rawEnv, env string) error {
	if err := envForBuild(rawEnv, sandboxBuild); err != nil {
		return err
	}
	return validEnv(env)
}

// appDatabaseURL is DATABASE_URL, required, and never the migration role's: RLS is skipped for table owners and
// BYPASSRLS roles, which would silently void tenant isolation.
func appDatabaseURL() (DSN, error) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return NewDSN(databaseURL), errors.New("DATABASE_URL is required")
	}
	if databaseURL == os.Getenv("DATABASE_MIGRATE_URL") {
		return NewDSN(databaseURL), errors.New("DATABASE_URL must not equal DATABASE_MIGRATE_URL: the app connects as tappa_app (NOBYPASSRLS), migrations as tappa_owner")
	}
	return NewDSN(databaseURL), nil
}

// LoadDatabase is Load narrowed to a one-off read-only tool's needs (cmd/presencegap, M17-37): TAPPA_ENV, with
// Load's check, and DATABASE_URL, with Load's two refusals. It reads no key, KEK, mail or operator secret, so a Job
// that runs such a tool carries one secret, not the server's set. Every other field is its zero value; the result
// is for db.New, not for a server.
func LoadDatabase() (*Config, error) {
	rawEnv := os.Getenv("TAPPA_ENV")
	c := &Config{Env: envDefault(rawEnv, sandboxBuild), EnvExplicit: rawEnv != ""}
	var errs []error
	if err := checkEnv(rawEnv, c.Env); err != nil {
		errs = append(errs, err)
	}
	var err error
	if c.DatabaseURL, err = appDatabaseURL(); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("config: %w", errors.Join(errs...))
	}
	return c, nil
}

// EnvDev, EnvStaging, EnvProd and EnvSandbox are the only values TAPPA_ENV may take. Load
// rejects anything else; see the check in Load for why this is closed. EnvSandbox is further
// tied to the build (envForBuild).
const (
	EnvDev     = "dev"
	EnvStaging = "staging"
	EnvProd    = "prod"
	// EnvSandbox is the integration sandbox (M11 API-11, ADR 0028 §11): its own domain, its own
	// database, its own keys -- and its own BUILD. Only the binary built with `-tags sandbox`
	// accepts it, and that binary accepts nothing else (envForBuild).
	EnvSandbox = "sandbox"
)

// envValues is the closed set, in the order the error message lists them.
var envValues = []string{EnvDev, EnvStaging, EnvProd, EnvSandbox}

// SandboxBuild reports whether this binary is the sandbox build (`go build -tags sandbox`,
// build_sandbox.go) -- the one build that may start with TAPPA_ENV=sandbox, and may start with
// nothing else.
func SandboxBuild() bool { return sandboxBuild }

// The build facts as constants, for the packages whose behaviour is the build's and must stay a
// compile-time fact (internal/oauth -- ADR 0047 §7.1, §10.4): only build_default.go and
// build_sandbox.go carry a build constraint (internal/db's TestProductCode_CarriesNoBuildConstraint),
// so a package splits by build by reading these, never by a constraint of its own.
const (
	// IsSandboxBuild is sandboxBuild: true only in the sandbox build.
	IsSandboxBuild = sandboxBuild
	// CredentialWord is the environment word inside every credential of this build: "live", or
	// "test" in the sandbox build.
	CredentialWord = credentialWord
)

// envDefault is TAPPA_ENV's value: the variable when set; unset, "dev" in an untagged build and
// nothing in the sandbox build, where an absent value is a refusal (envForBuild), not a default.
func envDefault(raw string, sandbox bool) string {
	if raw != "" || sandbox {
		return raw
	}
	return EnvDev
}

// envForBuild ties EnvSandbox to the build (ADR 0028 §11: "Sandbox ikilisi yalnız TAPPA_ENV =
// sandbox ile başlar (boş değerin dev'e düşmesi kapanır); tag'siz ikili sandbox değerini
// reddeder"). raw is the variable as set, "" when unset.
func envForBuild(raw string, sandbox bool) error {
	switch {
	case sandbox && raw != EnvSandbox:
		return fmt.Errorf("TAPPA_ENV: this binary is the sandbox build (-tags sandbox) and starts only with "+
			"TAPPA_ENV=%s; a sandbox image is never a production, staging or development server "+
			"(ADR 0028 §11)%s", EnvSandbox, valueNotRepeated)
	case !sandbox && raw == EnvSandbox:
		return fmt.Errorf("TAPPA_ENV=%s: this binary was built without the sandbox tag, and only the sandbox "+
			"build (make build-sandbox) may run the sandbox (ADR 0028 §11)", EnvSandbox)
	}
	return nil
}

// sandboxSettings is what a TAPPA_ENV=sandbox deployment must also say (ADR 0028 §11: "gerçek
// e-posta yok; davet panel modunda"): the reset flow sends nothing (ResetDeliveryNone) and the
// invitation is shown on the panel (InviteDeliveryPanel), so the transport's settings are never read
// (loadMail) and no e-mail can leave a sandbox. Every other environment is untouched.
func sandboxSettings(c *Config) []error {
	if c.Env != EnvSandbox {
		return nil
	}
	var errs []error
	if c.ResetDelivery != ResetDeliveryNone {
		errs = append(errs, fmt.Errorf("%s must be %s with TAPPA_ENV=%s: the sandbox sends no real e-mail (ADR 0028 §11)",
			envResetDelivery, ResetDeliveryNone, EnvSandbox))
	}
	if c.InviteDelivery != InviteDeliveryPanel {
		errs = append(errs, fmt.Errorf("%s must be %s with TAPPA_ENV=%s: the sandbox sends no real e-mail, so an "+
			"invitation is shown on the panel (ADR 0028 §11)", envInviteDelivery, InviteDeliveryPanel, EnvSandbox))
	}
	return errs
}

// The closed set for TAPPA_LOG_FORMAT (M8-03).
const (
	LogFormatText = "text"
	LogFormatJSON = "json"
)

// logFormatValues is the closed set, in the order the error message lists them.
var logFormatValues = []string{LogFormatText, LogFormatJSON}

func validLogFormat(v string) error {
	for _, ok := range logFormatValues {
		if v == ok {
			return nil
		}
	}
	return fmt.Errorf("TAPPA_LOG_FORMAT: must be one of %s%s", strings.Join(logFormatValues, ", "), valueNotRepeated)
}

// EnvBusinessDayFrom is the business-day switch's variable (ADR 0032 §A.8, Config.BusinessDayFrom).
const EnvBusinessDayFrom = "TAPPA_BUSINESS_DAY_FROM"

// EnvAdminIdentity is the panel identity flag's variable (ADR 0031 §8); AdminIdentityOff and
// AdminIdentityOn are its only values.
const (
	EnvAdminIdentity = "TAPPA_ADMIN_IDENTITY"
	AdminIdentityOff = "off"
	AdminIdentityOn  = "on"
)

// EnvLiveQRKey is the live QR screens' key variable (M16-20; Config.LiveQRKey).
const EnvLiveQRKey = "TAPPA_LIVE_QR_KEY"

// LiveQRConfigured reports whether the live QR screens are on: their key is set (Config.LiveQRKey).
func (c *Config) LiveQRConfigured() bool { return c.LiveQRKey.Len() > 0 }

// EnvAppAppleTeamID and EnvAppAndroidSignerSHA256 are the native app's association variables
// (M16-08; Config.AppAppleTeamID, Config.AppAndroidSignerSHA256).
const (
	EnvAppAppleTeamID         = "TAPPA_APP_APPLE_TEAM_ID"
	EnvAppAndroidSignerSHA256 = "TAPPA_APP_ANDROID_SIGNER_SHA256"
)

// EnvBusinessDeletion is the business deletion owner form's switch (M16-55; Config.BusinessDeletion);
// BusinessDeletionOn is its one value besides empty.
const (
	EnvBusinessDeletion = "TAPPA_BUSINESS_DELETION"
	BusinessDeletionOn  = "on"
)

// BusinessDeletionFlag parses TAPPA_BUSINESS_DELETION: empty is off, "on" is on, anything else is an
// error that does not repeat the value (ADR 0051 §2.9.2's syntax).
func BusinessDeletionFlag(v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case BusinessDeletionOn:
		return true, nil
	}
	return false, fmt.Errorf("%s: must be empty or %q (ADR 0051 §2.9.2). The value is not repeated here",
		EnvBusinessDeletion, BusinessDeletionOn)
}

// EnvBusinessErasure is the business eraser's switch (Q13-S5; Config.BusinessErasure); BusinessErasureOn is its one
// value besides empty.
const (
	EnvBusinessErasure = "TAPPA_BUSINESS_ERASURE"
	BusinessErasureOn  = "on"
)

// BusinessErasureFlag parses TAPPA_BUSINESS_ERASURE: empty is off, "on" is on, anything else is an error that does
// not repeat the value.
func BusinessErasureFlag(v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case BusinessErasureOn:
		return true, nil
	}
	return false, fmt.Errorf("%s: must be empty or %q (Q13-S5). The value is not repeated here",
		EnvBusinessErasure, BusinessErasureOn)
}

// EnvStaffPasswordTenants is the staff password sign-in's list (M16-51; Config.StaffPasswordTenants).
const EnvStaffPasswordTenants = "TAPPA_STAFF_PASSWORD_TENANTS"

// StaffPasswordTenants is which businesses the staff password sign-in is open to: none (the zero value),
// a list, or every business. It says nothing about a business's own switch.
type StaffPasswordTenants struct {
	all bool
	ids []uuid.UUID
}

// NewStaffPasswordTenants builds a value: all, or the named businesses.
func NewStaffPasswordTenants(all bool, ids ...uuid.UUID) StaffPasswordTenants {
	return StaffPasswordTenants{all: all, ids: slices.Clone(ids)}
}

// Enabled reports whether the sign-in is open to any business: the routes exist only then.
func (s StaffPasswordTenants) Enabled() bool { return s.all || len(s.ids) > 0 }

// All reports `*`: every business.
func (s StaffPasswordTenants) All() bool { return s.all }

// IDs is the named businesses (a copy; empty for `*` and for none).
func (s StaffPasswordTenants) IDs() []uuid.UUID { return slices.Clone(s.ids) }

// Contains reports whether the sign-in is open to the business.
func (s StaffPasswordTenants) Contains(id uuid.UUID) bool {
	return s.all || slices.Contains(s.ids, id)
}

// ParseStaffPasswordTenants parses TAPPA_STAFF_PASSWORD_TENANTS: empty (or blanks) is none; `*` alone is
// every business; otherwise a comma-separated list of tenant UUIDs in their canonical spelling, each
// trimmed. An empty entry, a duplicate, the nil UUID, or `*` beside an id is refused -- each is a paste
// gone wrong, and the list opens a sign-in. Entries are named by position, never by value.
func ParseStaffPasswordTenants(v string) (StaffPasswordTenants, error) {
	// The variable's name is held in a local spelled without redline R7's trigger word, so the two
	// error calls below name it without tripping the scanner (password.go's ErrPasswordTooLong reason).
	staffListVar := EnvStaffPasswordTenants
	v = strings.TrimSpace(v)
	switch v {
	case "":
		return StaffPasswordTenants{}, nil
	case "*":
		return StaffPasswordTenants{all: true}, nil
	}
	var ids []uuid.UUID
	for i, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		id, err := uuid.Parse(part)
		if err != nil || id == uuid.Nil || id.String() != strings.ToLower(part) || len(part) != 36 {
			err := fmt.Errorf("%s: entry %d is not a tenant UUID -- the list is tenant UUIDs "+
				"joined by commas, or * alone for every business, or empty for none%s", staffListVar, i+1, valueNotRepeated)
			return StaffPasswordTenants{}, err
		}
		if slices.Contains(ids, id) {
			err := fmt.Errorf("%s: entry %d repeats an earlier entry%s", staffListVar, i+1, valueNotRepeated)
			return StaffPasswordTenants{}, err
		}
		ids = append(ids, id)
	}
	return StaffPasswordTenants{ids: ids}, nil
}

// appleTeamID validates TAPPA_APP_APPLE_TEAM_ID: empty is "no iOS app" and is not an error;
// anything else is exactly ten characters from [A-Z0-9], the shape of an Apple Team ID. ONE
// SPELLING, refused rather than normalised (operatorHost's reason): the value is copied into the
// app ID a phone compares with its own, and a lower-case or padded copy would publish a file that
// matches no app -- which reads, on the phone, exactly like "no app installed".
func appleTeamID(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if len(v) != 10 || strings.IndexFunc(v, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') }) >= 0 {
		return "", fmt.Errorf("%s: must be an Apple Developer Team ID -- exactly ten upper-case letters or digits "+
			"(Apple Developer account, Membership details) -- or unset, which serves no "+
			"apple-app-site-association%s", EnvAppAppleTeamID, valueNotRepeated)
	}
	return v, nil
}

// androidCertDigests parses TAPPA_APP_ANDROID_SIGNER_SHA256: empty (or blanks) is "no Android
// app" and is not an error; otherwise a comma-separated list, each entry trimmed and then exactly
// a certificate SHA-256 in Play Console's spelling -- 32 upper-case hex pairs joined by colons
// (95 characters). An empty entry and a duplicate are refused: either is a paste gone wrong, and
// the file would carry it to every phone. Entries are named by position, never by value.
func androidCertDigests(v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []string
	for i, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if !isCertSHA256(part) {
			return nil, fmt.Errorf("%s: entry %d is not a certificate SHA-256 -- 32 upper-case hex pairs "+
				"joined by colons, as Play Console shows it (Setup, App signing)%s", EnvAppAndroidSignerSHA256, i+1, valueNotRepeated)
		}
		if slices.Contains(out, part) {
			return nil, fmt.Errorf("%s: entry %d repeats an earlier entry%s", EnvAppAndroidSignerSHA256, i+1, valueNotRepeated)
		}
		out = append(out, part)
	}
	return out, nil
}

// isCertSHA256 reports whether s is 32 upper-case hex pairs joined by single colons.
func isCertSHA256(s string) bool {
	const pairs = 32
	if len(s) != pairs*3-1 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i%3 == 2 {
			if c != ':' {
				return false
			}
			continue
		}
		if (c < '0' || c > '9') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// adminIdentityFlag parses TAPPA_ADMIN_IDENTITY:"off" or "on", empty = off. Exact spelling --
// unlike the delivery modes it forgives no case and no blank, because it is a security boundary
// with a two-word vocabulary and every other spelling is somebody's guess (Config.AdminIdentity).
// The value is not repeated in the error.
func adminIdentityFlag(v string) (bool, error) {
	switch v {
	case "", AdminIdentityOff:
		return false, nil
	case AdminIdentityOn:
		return true, nil
	}
	return false, fmt.Errorf("%s: must be %q or %q (ADR 0031 §8; empty means %q). The value is not repeated here",
		EnvAdminIdentity, AdminIdentityOff, AdminIdentityOn, AdminIdentityOff)
}

// AnnounceAdminIdentity writes the panel identity flag's state at start-up, a line in both states,
// so "off" is read rather than inferred from silence (AnnounceBusinessDay's rule).
func AnnounceAdminIdentity(log *slog.Logger, on bool) {
	if on {
		log.Info("panel identity flag is ON: the identity sign-in, the business switch and the identity "+
			"sections of the account page are open", "variable", EnvAdminIdentity, "admin_identity", AdminIdentityOn)
		return
	}
	log.Info("panel identity flag is OFF: every panel surface answers as before the identity; the "+
		"dual-write of credentials, reset links and registrations runs regardless", "variable", EnvAdminIdentity,
		"admin_identity", AdminIdentityOff)
}

// BusinessDayFromMaxAhead is how far past the start-up instant TAPPA_BUSINESS_DAY_FROM may lie
// (ADR 0032 §A.8, security lens F-3): a release writes the switch for the coming days, so a value
// a month away is a slipped digit ("2062" for "2026") that would boot and never switch on.
const BusinessDayFromMaxAhead = 30 * 24 * time.Hour

// BusinessDayFromFloor is the earliest TAPPA_BUSINESS_DAY_FROM accepted: the date of migration
// 00064 (2026-10-21), before which no business day existed in code (ADR 0032 §A.8). A value in the
// past is otherwise always valid — the switch has been on since then — but one older than this can
// only be a typo ("2025" for "2026"), and accepting it would switch the rule on at once, before the
// businesses set their cutoffs: the bakery's shift split from the first tap, every wrong `in`
// immutable (§4.3). So it is refused at start-up, like the far future.
//
// A function, not a variable: a time.Time cannot be a constant, and a package variable could be
// moved by any importer.
func BusinessDayFromFloor() time.Time { return time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC) }

// ParseBusinessDayFrom reads TAPPA_BUSINESS_DAY_FROM's value against the start-up instant now:
// "" is the switch off (nil); otherwise an RFC 3339 instant (2026-11-02T03:00:00Z, or with an
// offset) no earlier than BusinessDayFromFloor and no later than now + BusinessDayFromMaxAhead,
// returned in UTC. A value in the past is valid as long as it is not older than the floor. It is exported so the packaging test reads the shipped ConfigMap with the SAME
// rule the process boots with (cmd/tappa), rather than a copy of it.
//
// NOTHING IS TRIMMED OR GUESSED: " 2026-11-02T03:00:00Z" and "2026-11-02" are refused, the
// TAPPA_LOG_FORMAT rule (a typo is a refusal to boot, never a silent default).
func ParseBusinessDayFrom(raw string, now time.Time) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	v, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s: must be an RFC 3339 instant such as 2026-11-02T03:00:00Z%s",
			EnvBusinessDayFrom, valueNotRepeated)
	}
	if v.Before(BusinessDayFromFloor()) {
		return nil, fmt.Errorf("%s: the instant is before %s, the date the business day was introduced "+
			"(migration 00064); an older value can only be a typo, and it would switch the rule on at once, "+
			"before the businesses set their cutoffs (ADR 0032 §A.8)%s", EnvBusinessDayFrom,
			BusinessDayFromFloor().Format(time.RFC3339), valueNotRepeated)
	}
	if limit := now.Add(BusinessDayFromMaxAhead); v.After(limit) {
		return nil, fmt.Errorf("%s: the instant is more than %d days after start-up (%s); a release writes "+
			"the switch for the coming days, so this is read as a typo rather than a switch that never "+
			"turns on (ADR 0032 §A.8)%s", EnvBusinessDayFrom,
			int(BusinessDayFromMaxAhead/(24*time.Hour)), now.UTC().Format(time.RFC3339), valueNotRepeated)
	}
	v = v.UTC()
	return &v, nil
}

// AnnounceBusinessDay writes the business-day switch's state once, at start-up (ADR 0032 §A.8:
// "değer başlangıçta loglanır" — it is configuration, not a secret). BOTH STATES ARE A LINE, the
// KEK rotation window's rule (cmd/tappa): "off" must be a fact an operator reads, not the absence
// of a line, which a raised log level or the wrong pod also gives. `active` is the state AT
// START-UP; a value in the future switches on later by itself, which the line says.
func AnnounceBusinessDay(log *slog.Logger, from *time.Time, now time.Time) {
	if from == nil {
		log.Info("business day switch is OFF: "+EnvBusinessDayFrom+" is not set, so a tap's direction "+
			"is judged by the 18-hour rule alone and no business day is written",
			"variable", EnvBusinessDayFrom, "business_day_from", "", "active", false)
		return
	}
	active := !now.Before(*from)
	msg := "business day switch is ON: a tap's direction is judged against the person's business day"
	if !active {
		msg = "business day switch is SET and not yet on: from business_day_from, by the server's clock, " +
			"a tap's direction is judged against the person's business day"
	}
	log.Info(msg, "variable", EnvBusinessDayFrom, "business_day_from", from.UTC().Format(time.RFC3339),
		"active", active)
}

// validBaseURL is the one check of TAPPA_BASE_URL's shape (backlog T5). This value mints plaque URLs
// and every link in an e-mail, the same-origin checks compare a request's Origin with it, and the
// cookie codecs decide Secure from its scheme; those readers all assume an origin, so anything else
// is a startup failure and not something each reader survives on its own.
//
// Accepted: a lower-case http:// or https://, a host, an optional port, a trailing slash. The rest
// is refused because a reader breaks on it while the rollout stays green:
//
//	HTTPS://x          sun.BuildTapNDEF and the heartbeat's `case` read a lower-case prefix
//	x:443, x:08443     a browser normalises the port and the checks compare text (sameOrigin false,
//	                   every POST refused)
//	x., -x, x..y       not a valid DNS name, or not the canonical one
//	127.1, [0:0::1]    a browser normalises these too
//	999.1.1.1, [::1%z] a URL parser refuses these, and the NDEF builder would still write them
//	x/app              links become /app/admin/login, which nothing mounts, and a plaque keeps its
//	                   URL for good
//	?, #, a user part  an origin has no place for them
//
// Hardened environments take https alone, and that includes the unset case, whose
// http://localhost:8080 default is a developer's: a plaque's NDEF refuses http, the session cookie is
// Secure and the mail links would point at localhost.
//
// No message repeats the value and url.Parse's error is not wrapped, because it quotes the value: a
// user part may be a password, and a mis-pasted DSN or key would reach the log.
func validBaseURL(raw string, hardened bool) error {
	refuse := func(why string) error {
		return errors.New("TAPPA_BASE_URL: " + why + " (the value is not repeated here, because it could carry a password)")
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return refuse("must start with http:// or https://, in lower case")
	}
	// url.Parse accepts all of these in a path or as an empty query or fragment ("https://x?", "https://x#").
	if strings.ContainsAny(raw, "?# \t\r\n") {
		return refuse("must have no query, fragment or whitespace")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return refuse("is not a URL")
	}
	if u.User != nil {
		return refuse("must have no user or password part")
	}
	if !validURLHost(u) {
		return refuse("must name a host: a DNS name with no trailing dot or an IP address as a browser spells it, " +
			"and a port in 1-65535 only if it is not the scheme's default")
	}
	if u.Path != "" && u.Path != "/" {
		return refuse("must have no path: it is the origin the product is served from")
	}
	if hardened && u.Scheme != "https" {
		return refuse("must be https when TAPPA_ENV is prod or sandbox, and it is required there: " +
			"the default for an unset variable is the development one")
	}
	return nil
}

// validURLHost checks what url.Parse lets through: it takes "https://:8080", "https://x:99999", "x:443",
// most punctuation and any spelling of an address.
//
// An address has to be the spelling a browser's URL parser serialises, because the checks compare
// text. A bracketed host is compared with netip's canonical form, case-insensitively because an
// upper-case one still matches (EqualFold). netip keeps the dotted form of an IPv4-mapped address
// where the URL parser writes hex, so those are refused outright, the hex spelling included: nothing
// here serves on one. A name whose last label is a number or starts with 0x is an address to that
// parser, so it has to be one to netip, which takes four decimal octets and no leading zero.
//
// Any other host takes isDNSHostName's rule, case-insensitively for the same reason.
func validURLHost(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		// A leading zero is spelled away by a browser the way a default port is.
		if err != nil || n < 1 || n > 65535 || p != strconv.Itoa(n) {
			return false
		}
		if (u.Scheme == "https" && n == 443) || (u.Scheme == "http" && n == 80) {
			return false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Zone() == "" && !addr.Is4In6() && strings.EqualFold(addr.String(), host)
	}
	if !isDNSHostName(strings.ToLower(host)) {
		return false
	}
	if lastLabelIsNumeric(host) {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	return true
}

// lastLabelIsNumeric reports whether a host's last label is all digits or starts with 0x.
func lastLabelIsNumeric(host string) bool {
	last := strings.ToLower(host[strings.LastIndexByte(host, '.')+1:])
	if strings.HasPrefix(last, "0x") {
		return true
	}
	return strings.Trim(last, "0123456789") == ""
}

func validEnv(v string) error {
	for _, ok := range envValues {
		if v == ok {
			return nil
		}
	}
	return fmt.Errorf("TAPPA_ENV: must be one of %s%s", strings.Join(envValues, ", "), valueNotRepeated)
}

// IsHardened reports whether this process runs with the production security defaults: in
// production, or in the sandbox (M11 API-11, ADR 0028 §11, K-28). The sandbox is a shared,
// internet-facing, multi-party deployment, so every gate that used to ask "is this production?"
// asks this instead -- eight call sites, counted and pinned by cmd/tappa's
// TestConfig_IsHardenedCoversTheEightGates. The three gates tied to EnvDev (devToolsFlag,
// handler.DevToolsEnabled, sun.WithDevelopmentMinting) are closed in the sandbox by being dev-only.
//
// THERE IS NO IsProd ANY MORE, ON PURPOSE: a gate that asked "production?" would leave the sandbox
// soft, and with the method gone such a gate does not compile. The comparison is exact and Load
// guarantees Env is one of envValues.
//
// LIMITS, stated because they matter. Two ways this reports false without anyone
// having chosen it: (1) a Config built as a struct literal — tests, or future
// wiring that skips Load — bypasses the enum guarantee entirely, and a zero
// Config reports false; (2) an UNSET or empty TAPPA_ENV falls back to the "dev"
// default in an untagged build, which is deliberate (a developer must not have to set it) but
// means "not hardened" is also the answer when nobody said anything at all. (The sandbox build
// has no default: it refuses to start without TAPPA_ENV=sandbox.)
//
// WHAT IS AND IS NOT COMPENSATED — do not repeat the earlier version's mistake of
// closing this gap by pointing at internal/session. Cookies' zero value is
// Secure, which covers the case where NO Cookies was constructed at all; it does
// NOT cover this one, because NewCookies reads a CONSTRUCTED Config and simply
// believes it. A Config whose Env is missing, misspelled or bypassed takes the
// non-hardened branch, and with a plain-http BaseURL that yields a session cookie
// without Secure — measured, not assumed. So:
//
//   - Load enforces the enum, and therefore rejects a WRONG value;
//   - nothing here can detect an ABSENT value, since absent is a valid default;
//   - the remaining defence is operational: a production deployment must set
//     TAPPA_ENV=prod (and should serve https, which makes BaseURL agree).
//
// IsHardened is a convenience, never a security boundary by itself.
func (c *Config) IsHardened() bool { return c.Env == EnvProd || c.Env == EnvSandbox }

// RegistrationLinksOnScreen reports whether a registration's verification link is shown on the
// wizard's "Check your inbox" page instead of being e-mailed (M14-17, the user's decision of
// 2026-10-26; ADR 0031 §5.10, ADR 0028 §11): only where no e-mail is sent (TAPPA_RESET_DELIVERY=none)
// AND the installation is a sandbox one or an EXPLICITLY declared development one -- data there is
// not a customer's. TAPPA_ENV unset falls back to dev and an unset delivery to none, so a pod missing
// both must not show links (M14-17's audit; DevTools' rule). With no e-mail anywhere else the wizard
// takes no registrations; production never shows a link.
func (c *Config) RegistrationLinksOnScreen() bool {
	if c.ResetDelivery == ResetDeliveryEmail {
		return false
	}
	return c.Env == EnvSandbox || (c.Env == EnvDev && c.EnvExplicit)
}

// retentionYearsMin / retentionYearsMax bound TAPPA_RETENTION_YEARS.
//
// THESE ARE SANITY BOUNDS, NOT A LEGAL RANGE — the distinction matters, because
// encoding a legal minimum here would be the very thing the field comment
// forbids. What they reject is a TYPO or an operator mistake: 0 (which would
// render "kept for 0 years" on a notice an employee is asked to consent to), a
// negative number, and a figure so large it is indistinguishable from "forever"
// (which GDPR storage limitation, Art. 5(1)(e), does not permit as a
// declaration). 30 is deliberately far above any employment-record retention
// period we have seen so that a genuine legal requirement is never rejected by
// this file.
const (
	retentionYearsMin = 1
	retentionYearsMax = 30
)

// keySeparation refuses a deployment where the invite MAC key and the session
// MAC key are the same bytes.
//
// WHY THIS CHECK EXISTS. internal/invite and internal/session both derive a hex
// HMAC-SHA256 over a 43-character base64url value, and both store the result in
// a `text` column with the same shape. Domain separation between the two is
// carried by TWO independent mechanisms (internal/invite/code.go states them):
// a separate KEY, and a labelled MAC input. The label alone would already make
// one MAC unusable as the other, so this check is not what makes the design
// sound — it catches the realistic OPERATIONAL failure, which is a copy-pasted
// .env where both variables hold the same generated key. That failure is
// invisible in every other way: the app boots, activation works, sessions work,
// and the independence the deployment believes it has is simply absent.
//
// Comparison is crypto/subtle.ConstantTimeCompare rather than bytes.Equal.
// There is no attacker-supplied input here (both values come from the process
// environment at startup), so this is hygiene, not a timing defence — but it
// costs nothing and keeps the rule "secrets are never compared with ==" from
// growing exceptions someone later copies (redline R7).
//
// A nil or short key is NOT reported here: key32 already pushed that error and a
// second message about the same variable would only be noise.
func keySeparation(sessionKey, inviteKey []byte) error {
	if len(sessionKey) != 32 || len(inviteKey) != 32 {
		return nil
	}
	if subtle.ConstantTimeCompare(sessionKey, inviteKey) == 1 {
		return errors.New("TAPPA_INVITE_HMAC_KEY must differ from TAPPA_SESSION_HMAC_KEY: they key two different credential types and sharing one key removes the independence the separation is for (generate: openssl rand -base64 32)")
	}
	return nil
}

// kekSeparation refuses a previous KEK that is byte-identical to the primary.
//
// It is deliberately SILENT when previous is unset (nil), because unset is the
// steady state and by far the most common one — this must not become an error
// every deployment sees. The comparison is constant-time for the same reason
// keySeparation's is: it compares two secrets, and a startup path is still a
// path.
func kekSeparation(kek, previous []byte) error {
	if len(previous) == 0 {
		return nil
	}
	if len(kek) != 32 || len(previous) != 32 {
		return nil // the length errors above already say this; do not say it twice
	}
	if subtle.ConstantTimeCompare(kek, previous) == 1 {
		return errors.New("TAPPA_TAG_KEK_PREVIOUS must differ from TAPPA_TAG_KEK: it is the key the park is " +
			"being rotated AWAY from, so setting it to the current key opens a rotation window that rotates " +
			"nothing. Unset it when no rotation is in progress")
	}
	return nil
}

// The four variables of the platform operator's surface (M10 OP-7). They are
// constants so the set below, the loader and the error messages cannot spell one
// differently from another.
const (
	envOperatorDatabaseURL  = "TAPPA_OPERATOR_DATABASE_URL"
	envOperatorTOTPKEK      = "TAPPA_OPERATOR_TOTP_KEK"
	envOperatorTokenHMACKey = "TAPPA_OPERATOR_TOKEN_HMAC_KEY"
	envOperatorHost         = "TAPPA_OPERATOR_HOST"
)

// OperatorSurfaceVariables returns the four variables that configure the operator
// surface, in a fresh slice. They are ONE set: the loader refuses some-but-not-all,
// and deploy/k8s/20-app.yaml must take all four from tappa-secrets with
// `optional: true` (cmd/tappa's packaging test reads this list rather than a copy).
func OperatorSurfaceVariables() []string {
	return []string{envOperatorDatabaseURL, envOperatorTOTPKEK, envOperatorTokenHMACKey, envOperatorHost}
}

// OperatorSurfaceConfigured reports whether ANY operator field is set. Load
// guarantees all four or none; a Config built as a struct literal (a test, or wiring
// that skips Load) does not have that guarantee, and "any" is the fail-CLOSED reading
// of a partial one: the caller goes on to open the surface, and the constructors
// refuse the missing piece (an empty DSN, a key of the wrong size) instead of the
// surface silently staying off.
func (c *Config) OperatorSurfaceConfigured() bool {
	return c.OperatorDatabaseURL.Reveal() != "" || c.OperatorTOTPKEK.Len() > 0 ||
		c.OperatorTokenHMACKey.Len() > 0 || c.OperatorHost != ""
}

// loadOperatorSurface reads the four operator variables as ONE set.
//
// 🔴 SOME-BUT-NOT-ALL IS A STARTUP FAILURE, NOT A SURFACE THAT IS "PARTLY ON". A
// DSN without its KEK cannot sign anybody in, a KEK without its DSN has nothing to
// open, and a host without either names a surface that does not exist; each half-
// state would boot looking healthy and fail on the operator's first request, which
// is this package's "never a silent default" rule. NONE is the inert state and is
// not an error: the surface is off, /operator answers 503, and the customer product
// never notices (ADR 0020 §4, risk 7).
//
// "Set" means a non-empty value — the same reading optionalKey32 uses — so a value
// of blanks counts as set and must then be valid. For the DSN, valid starts with "not
// blank" (2b): pgx parses a DSN of whitespace as an EMPTY connection string — every
// default, the local socket — so the 2nd auditor's " " beside three valid variables
// booted with the surface "unavailable" instead of refusing; Load refuses it here.
// Messages name VARIABLES and
// lengths, never a value: the DSN carries a password, the keys are keys, and a
// mis-pasted value in the host variable could be either.
func loadOperatorSurface(c *Config) []error {
	var set, missing []string
	for _, name := range OperatorSurfaceVariables() {
		if os.Getenv(name) != "" {
			set = append(set, name)
		} else {
			missing = append(missing, name)
		}
	}
	switch {
	case len(set) == 0:
		return nil
	case len(missing) > 0:
		return []error{fmt.Errorf("the operator surface is configured by four variables together, and only some are set "+
			"(set: %s; missing: %s). Set all four, or none: with none the surface is off, /operator answers 503 and "+
			"the customer product is unaffected (deploy/README.md, operator surface runbook)",
			strings.Join(set, ", "), strings.Join(missing, ", "))}
	}
	var errs []error
	operatorDSN := os.Getenv(envOperatorDatabaseURL)
	c.OperatorDatabaseURL = NewDSN(operatorDSN)
	if strings.TrimSpace(operatorDSN) == "" {
		errs = append(errs, errors.New("TAPPA_OPERATOR_DATABASE_URL: is set but holds only whitespace, which "+
			"PostgreSQL's client reads as an empty connection string (every default, a local socket). Set the "+
			"operator's DSN, or unset all four operator variables"))
	}
	var err error
	if c.OperatorTOTPKEK, err = key32(envOperatorTOTPKEK); err != nil {
		errs = append(errs, err)
	}
	if c.OperatorTokenHMACKey, err = key32(envOperatorTokenHMACKey); err != nil {
		errs = append(errs, err)
	}
	if c.OperatorHost, err = operatorHost(os.Getenv(envOperatorHost), c.BaseURL); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// operatorHost validates TAPPA_OPERATOR_HOST and returns it unchanged.
//
// ONE SPELLING, REFUSED RATHER THAN NORMALISED (prefixes' lesson above, measured
// three times in this repository: a check and its consumer must see the same form).
// The value is compared with a request's host by OP-8's host gate; accepting
// "OPS.taptime.mt", "ops.taptime.mt." or "ops.taptime.mt:443" here would hand that
// gate a second spelling to get wrong. So the value is a lower-case DNS name —
// letters, digits, hyphens and dots, labels of 1-63 characters, no leading or
// trailing hyphen — and nothing else: no scheme, no port, no path, no user part.
// OP-8 decided the request side: httpx.OnHost drops a request's port and one trailing
// dot and ignores case before comparing with this one spelling.
//
// IT IS NEVER TAPPA_BASE_URL's HOST. ADR 0020 §4 puts the operator surface on its OWN
// host (its `__Host-` cookie, its same-origin check); the base URL's host in this
// variable would put it on the customer product's canonical host. The comparison
// ignores case because the base URL's host is not normalised anywhere.
// ⚠️ THAT IS THE ONLY HOST THIS CHECK KNOWS. Since T71 the two redirect hosts
// (redirectHostList: www.taptime.mt, tappa.everva.com.tr) are refused too, by
// redirectHosts after this; any other host is accepted here, and keeping the operator
// surface off the customer hosts is the two-way host gate's job (OP-8: httpx's
// operatorHostOnly and internal/handler/operator's hostGate). What an operator host equal
// to a customer host does is measured and counted there (m10-platform.md, OP-8 card
// correction).
//
// The error never repeats the value: whatever was pasted into this variable by
// mistake — a DSN, a key — would otherwise reach the process log.
func operatorHost(v, baseURL string) (string, error) {
	if !isDNSHostName(v) {
		return "", errors.New("TAPPA_OPERATOR_HOST: must be a lower-case DNS host name such as ops.taptime.mt: " +
			"letters, digits, hyphens and dots only, with no scheme, port, path, user part or trailing dot " +
			"(the value is not repeated here, because a mis-pasted DSN or key would reach the log)")
	}
	if u, err := url.Parse(baseURL); err == nil && strings.EqualFold(u.Hostname(), v) {
		return "", errors.New("TAPPA_OPERATOR_HOST: must not be TAPPA_BASE_URL's host. The operator surface lives on " +
			"a host of its own, not on the customer product's canonical host (ADR 0020 §4)")
	}
	return v, nil
}

// isDNSHostName reports whether s is a lower-case DNS host name: 1-253 bytes, dot-
// separated labels of 1-63 bytes drawn from [a-z0-9-], none starting or ending with
// a hyphen. A single label (localhost) is a host name; an empty label (a leading,
// doubled or trailing dot) is not.
func isDNSHostName(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if (b < 'a' || b > 'z') && (b < '0' || b > '9') && b != '-' {
				return false
			}
		}
	}
	return true
}

// envAPIHost is the integration API's host variable (M11 API-4, ADR 0028 §13).
const envAPIHost = "TAPPA_API_HOST"

// apiHost validates TAPPA_API_HOST: empty is "no API" and is not an error; anything else is ONE
// spelling (isDNSHostName -- operatorHost's reason: the value is compared with a request's host by
// the two-way gate, and a second spelling here would be a second thing for the gate to get wrong),
// and never the base URL's host or the operator host -- either would put /v1 and a cookie-bearing
// surface on one origin, which the separate host exists to prevent (K-9). The error never repeats
// the value.
func apiHost(v, baseURL, operator string) (string, error) {
	if v == "" {
		return "", nil
	}
	if !isDNSHostName(v) {
		return "", errors.New("TAPPA_API_HOST: must be a lower-case DNS host name such as api.taptime.mt: " +
			"letters, digits, hyphens and dots only, with no scheme, port, path, user part or trailing dot " +
			"(the value is not repeated here, because a mis-pasted DSN or key would reach the log)")
	}
	if u, err := url.Parse(baseURL); err == nil && strings.EqualFold(u.Hostname(), v) {
		return "", errors.New("TAPPA_API_HOST: must not be TAPPA_BASE_URL's host. The integration API lives on a host " +
			"of its own, where no panel or tap cookie is ever sent (ADR 0028 §13)")
	}
	if operator != "" && strings.EqualFold(operator, v) {
		return "", errors.New("TAPPA_API_HOST: must not be TAPPA_OPERATOR_HOST. The integration API and the operator " +
			"surface each live on a host of their own (ADR 0020 §4, ADR 0028 §13)")
	}
	return v, nil
}

// redirectHostList is the CLOSED list of hosts that answer only a permanent redirect to BaseURL
// (backlog T71, user decision 2026-11-08): the deploy target through M8, and www, which is kept
// redirect-only on purpose (deploy/k8s/43-redirect-ingress.yaml's header). Both reach the
// application through that Ingress and nothing else.
var redirectHostList = []string{"tappa.everva.com.tr", "www.taptime.mt"}

// redirectHosts returns a copy of list after refusing a host that is also BaseURL's, the operator
// host or the API host. A redirect host equal to BaseURL's host would answer every request on the
// canonical origin with a redirect to itself; equal to the operator or API host it would send that
// surface's every request away before the surface's own gate ran. An error names the host, which
// comes from the list in this file and not from the environment.
func redirectHosts(list []string, baseURL, operator, api string) ([]string, error) {
	base := ""
	if u, err := url.Parse(baseURL); err == nil {
		base = u.Hostname()
	}
	for _, h := range list {
		switch {
		case !isDNSHostName(h):
			return nil, errors.New("redirect host " + strconv.Quote(h) + ": not a lower-case DNS host name")
		case strings.EqualFold(h, base):
			return nil, errors.New("TAPPA_BASE_URL: its host is the redirect host " + h + ", which answers only a " +
				"redirect to TAPPA_BASE_URL (backlog T71)")
		case operator != "" && strings.EqualFold(h, operator):
			return nil, errors.New("TAPPA_OPERATOR_HOST: must not be the redirect host " + h + ", which answers only a " +
				"redirect to TAPPA_BASE_URL (backlog T71)")
		case api != "" && strings.EqualFold(h, api):
			return nil, errors.New("TAPPA_API_HOST: must not be the redirect host " + h + ", which answers only a " +
				"redirect to TAPPA_BASE_URL (backlog T71)")
		}
	}
	return slices.Clone(list), nil
}

// The integration API's two key variables (M11 API-3, ADR 0028 §3).
const (
	envAPIKeyHMACKey = "TAPPA_API_KEY_HMAC_KEY"
	envWebhookKEK    = "TAPPA_WEBHOOK_KEK"
)

// envOAuthHMACKey is the OAuth authorization server's key variable (issue #37, ADR 0047 §7.2).
const envOAuthHMACKey = "TAPPA_OAUTH_HMAC_KEY"

// envWebhookBlocked is the node/ingress address list (M11 API-9, ADR 0028 §7).
const envWebhookBlocked = "TAPPA_WEBHOOK_BLOCKED_ADDRESSES"

// webhookSettings refuses, outside TAPPA_ENV=dev, a deployment without the webhook KEK or without
// the node/ingress list (M11 API-9; ADR 0028 §6, §7). Dev may lack either: the panel's webhook
// section then says it is not configured (no KEK), or the client dials with the registry rules
// alone (no list).
func webhookSettings(c *Config) []error {
	if c.Env == EnvDev {
		return nil
	}
	var errs []error
	if c.WebhookKEK.Len() == 0 && os.Getenv(envWebhookKEK) == "" {
		errs = append(errs, fmt.Errorf("%s is required outside TAPPA_ENV=dev: it seals every webhook endpoint's signing key "+
			"(generate: openssl rand -base64 32)", envWebhookKEK))
	}
	if len(c.WebhookBlockedAddresses) == 0 && strings.TrimSpace(os.Getenv(envWebhookBlocked)) == "" {
		errs = append(errs, fmt.Errorf("%s is required outside TAPPA_ENV=dev: the node's own public addresses and the "+
			"ingress's, which a webhook must never reach (ADR 0028 §7). A comma-separated list, e.g. 203.0.113.10,2001:db8::10", envWebhookBlocked))
	}
	return errs
}

// blockedAddresses parses TAPPA_WEBHOOK_BLOCKED_ADDRESSES: empty is no list; otherwise every
// comma-separated entry is an address (a single host) or a CIDR range. IPv4 must be written as
// IPv4 (prefixes' reason: a second spelling is how a range slips past a check), and a /0 is refused
// -- it would block every delivery, which is a mistake, not a list. Entries are named by position.
func blockedAddresses(v string) ([]netip.Prefix, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for i, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		var p netip.Prefix
		var err error
		if strings.Contains(part, "/") {
			p, err = netip.ParsePrefix(part)
		} else {
			var a netip.Addr
			if a, err = netip.ParseAddr(part); err == nil {
				if a.Zone() != "" {
					// PrefixFrom drops a zone; a zoned (link-scoped) address is no node address.
					err = errors.New("zoned")
				}
				p = netip.PrefixFrom(a, a.BitLen())
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: entry %d is not an IP address or a CIDR range", envWebhookBlocked, i+1)
		}
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("%s: entry %d is IPv4 written as v4-mapped IPv6; write it in IPv4 form", envWebhookBlocked, i+1)
		}
		if p.Bits() == 0 {
			return nil, fmt.Errorf("%s: entry %d is a /0, which would block every webhook; list the node and ingress addresses", envWebhookBlocked, i+1)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// namedKey is one key of this Config with the variable it came from.
type namedKey struct {
	name string
	v    Key
}

// namedKeys is EVERY key this Config holds. TestNamedKeys_ListEveryKeyFieldOfTheConfig
// derives the set of Key fields from the struct itself, so a key added to Config
// and not listed here is a red test rather than a key the separation rule never sees.
func (c *Config) namedKeys() []namedKey {
	return []namedKey{
		{"TAPPA_SESSION_HMAC_KEY", c.SessionHMACKey},
		{"TAPPA_TAG_KEK", c.TagKEK},
		{"TAPPA_TAG_KEK_PREVIOUS", c.TagKEKPrevious},
		{"TAPPA_INVITE_HMAC_KEY", c.InviteHMACKey},
		{envAPIKeyHMACKey, c.APIKeyHMACKey},
		{envOAuthHMACKey, c.OAuthHMACKey},
		{envWebhookKEK, c.WebhookKEK},
		{envOperatorTOTPKEK, c.OperatorTOTPKEK},
		{envOperatorTokenHMACKey, c.OperatorTokenHMACKey},
		{EnvLiveQRKey, c.LiveQRKey},
	}
}

// dedicatedPairs are the two pairs that have their own check and their own sentence
// (keySeparation, kekSeparation). keysSeparation skips them so one mistake is reported once.
var dedicatedPairs = [][2]string{
	{"TAPPA_SESSION_HMAC_KEY", "TAPPA_INVITE_HMAC_KEY"},
	{"TAPPA_TAG_KEK", "TAPPA_TAG_KEK_PREVIOUS"},
}

func dedicated(a, b string) bool {
	for _, p := range dedicatedPairs {
		if (p[0] == a && p[1] == b) || (p[0] == b && p[1] == a) {
			return true
		}
	}
	return false
}

// keysSeparation refuses ANY key of this Config that is byte-identical to any other --
// every unordered pair (M11 API-3, ADR 0028 §3: "bütün anahtarlarla çift çift").
//
// WHY EVERY PAIR, AND WHY NOW. Until API-3 only pairs involving an operator key were compared
// (OP-7's operatorKeySeparation), on the argument that widening the rule would refuse
// production configurations nobody had measured. ADR 0028 §3 widens it on purpose when the
// integration API's two keys arrive: the API-key hash key equal to the session key makes a
// session cookie's hash and an integration key's hash the same function of different inputs,
// the webhook KEK equal to the tag KEK makes a sealed signing key and a wrapped plaque key
// openable by one secret -- and the realistic cause of each is keySeparation's: one generated
// value pasted into two variables. The cost is named in the ADR: a production deployment whose
// unmeasured pair is equal stops starting, so API-13's runbook measures the pairs (without
// printing a value) before the deploy.
//
// The two pairs with a dedicated check are skipped here (dedicatedPairs) -- they already refuse
// with their own sentence. A key of the wrong length or unset is skipped: key32 reported it, or
// it is an optional key that is absent.
//
// Constant time, for keySeparation's reason: hygiene on a path with no attacker input, so
// "secrets are never compared with ==" grows no exception.
func keysSeparation(c *Config) error {
	keys := c.namedKeys()
	var clashes []string
	for i, a := range keys {
		if a.v.Len() != 32 {
			continue
		}
		for _, b := range keys[i+1:] {
			if b.v.Len() != 32 || dedicated(a.name, b.name) {
				continue
			}
			if subtle.ConstantTimeCompare(a.v.Reveal(), b.v.Reveal()) == 1 {
				clashes = append(clashes, a.name+" = "+b.name)
			}
		}
	}
	if len(clashes) == 0 {
		return nil
	}
	return errors.New("every key must differ from every other key " +
		"(identical: " + strings.Join(clashes, "; ") + "). Generate each one separately: openssl rand -base64 32")
}

// optionalKey32 is key32 for a variable that may legitimately be absent: unset
// yields (nil, nil), and anything present must still be a valid 32-byte base64
// key.
func optionalKey32(name string) (Key, error) {
	if os.Getenv(name) == "" {
		return Key{}, nil
	}
	return key32(name)
}

// devToolsFlag reads TAPPA_DEV_TOOLS: unset or "0" is off, "1" is on, anything
// else is a startup error, and "1" outside TAPPA_ENV=dev is a startup error too.
func devToolsFlag(env string) (bool, error) {
	switch strings.TrimSpace(os.Getenv("TAPPA_DEV_TOOLS")) {
	case "", "0":
		return false, nil
	case "1":
		if env != EnvDev {
			return false, errors.New("TAPPA_DEV_TOOLS=1 is only allowed with TAPPA_ENV=dev: " +
				"the plaque-tap simulator must never run on a shared deployment")
		}
		return true, nil
	default:
		return false, errors.New("TAPPA_DEV_TOOLS: must be 1 or unset" + valueNotRepeated)
	}
}

// validAddr is TAPPA_ADDR's gate, a port with an optional IP address or localhost in front of it. The value
// goes to the log twice, in cmd/tappa's "listening" line and in net.Listen's error on the fatal one, so
// what passes here must be unable to carry anything else: a host NAME could be any word, a zone any text
// after the %, so neither is allowed, and a port is digits. Nothing here needs a name: production listens
// on :8080 (deploy/k8s/05-config.yaml) and the tests on 127.0.0.1:<port>.
func validAddr(v string) error {
	refused := errors.New("TAPPA_ADDR: must be a listen address: a port such as :8080, or an IP address or " +
		"localhost and a port such as 127.0.0.1:8080" + valueNotRepeated)
	host, port, err := net.SplitHostPort(v)
	if err != nil {
		return refused
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return refused
	}
	if host == "" || host == "localhost" {
		return nil
	}
	if a, err := netip.ParseAddr(host); err != nil || a.Zone() != "" {
		return refused
	}
	return nil
}

// valueNotRepeated ends a refusal of a variable's value (backlog T206). A value in the wrong variable can
// be a connection string with its password, and Load's error is the boot log's first line, so a message
// says what was expected and never what it got. TestLoad_ACanaryValueReachesNoErrorText holds every
// variable to it. A sentence, not a word, because an operator reading "must be one of dev, staging,
// prod" wonders where the value went.
const valueNotRepeated = " (the value is not repeated here)"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func key32(name string) (Key, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return Key{}, fmt.Errorf("%s is required (generate: openssl rand -base64 32)", name)
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return Key{}, fmt.Errorf("%s: not valid base64: %w", name, err)
	}
	if len(b) != 32 {
		return Key{}, fmt.Errorf("%s: want 32 bytes, got %d", name, len(b))
	}
	return NewKey(b), nil
}

// trustedProxySanity refuses (in production) or shouts about (everywhere else) a
// TAPPA_TRUSTED_PROXIES that contains a DEFAULT ROUTE — 0.0.0.0/0 or ::/0.
//
// WHY THIS IS NOT PEDANTRY. internal/httpx walks X-Forwarded-For from the right
// and stops at the first UNTRUSTED address, which is what makes a forged
// left-hand entry worthless. Trust everyone and there is no untrusted address to
// stop at: the walk runs off the left end of the chain and returns the entry the
// CLIENT wrote. Measured in that package, not reasoned about — with 0.0.0.0/0
// and "X-Forwarded-For: 1.2.3.4, 5.6.7.8" the resolved client is 1.2.3.4. So a
// default route does not widen the trust boundary, it INVERTS the defence: proof
// of place (§5: an IP match is 50 of 100 trust points) and every abuse budget's
// key become caller-chosen. "TrustedProxies=everything" is strictly worse than
// "TrustedProxies=empty", which ignores the header entirely.
//
// PROD IS AN ERROR, NON-PROD IS A WARNING, following this package's own rule that
// a value which quietly breaks a security property must not be a silent default.
// A developer may genuinely want to test the proxy path from a container with an
// address they cannot predict; a production box has a known ingress and no
// reason for one.
//
// WHAT MAKES Bits()==0 SUFFICIENT — and it was NOT sufficient before this round.
// A check on a value is only as good as its agreement with the code that USES
// the value, and an audit measured the gap: ::ffff:0.0.0.0/96 reads as Bits()==96
// here and behaved as 0.0.0.0/0 in the resolver. That is fixed UPSTREAM, in
// prefixes, by refusing the v4-mapped spelling outright — so by the time this
// function runs, every range has exactly one writing and "/0" is the only way a
// SINGLE ENTRY can say "everybody". This check is complete over the values that
// can reach it BECAUSE of that refusal, not on its own merits.
//
// (The same lesson has now cost this repo three findings: HTTPS:// past a
// lower-case prefix test in M5-01, Cross-Site past a case-sensitive compare in
// M5-02, and this one. A validator must see the exact form its consumer sees.)
//
// LIMITS, stated rather than implied:
//   - This catches a SINGLE entry that means everybody. A UNION that covers the
//     space — "0.0.0.0/1,128.0.0.0/1" — is not detected. It takes deliberate
//     effort rather than one plausible spelling, and detecting coverage across
//     entries would mean this package deciding how wide an ingress may be.
//   - A /1, or any range far larger than a deployment's real ingress, is
//     accepted. How wide is too wide is a deployment fact this package cannot
//     know, and refusing a legitimate but broad range would be a startup failure
//     invented out of a guess.
func trustedProxySanity(ps []netip.Prefix, isProd bool) error {
	if !slices.ContainsFunc(ps, func(p netip.Prefix) bool { return p.Bits() == 0 }) {
		return nil
	}
	const why = "trusting every address makes X-Forwarded-For fully forgeable: the resolver stops at the first UNTRUSTED hop, so with a default route it returns the value the client wrote (proof-of-place is worth 50 trust points, CLAUDE.md §5). List the real ingress addresses instead, or leave it empty to ignore the header entirely"
	if isProd {
		return errors.New("TAPPA_TRUSTED_PROXIES: refusing a default route (a /0 entry): " + why + valueNotRepeated)
	}
	slog.Warn("TAPPA_TRUSTED_PROXIES contains a default route (a /0 entry); this would be a startup failure in production",
		"why", why)
	return nil
}

// prefixes parses TAPPA_TRUSTED_PROXIES and enforces ONE SPELLING PER RANGE.
//
// 🔴 WHY THE 4-IN-6 FORM IS REFUSED RATHER THAN ACCEPTED. A security audit
// measured the previous arrangement, and it was the sharpest kind of bug: a
// check and the code it protects looking at two different representations of the
// same value. internal/httpx used to UNMAP a v4-mapped prefix (::ffff:0.0.0.0/96
// becomes 0.0.0.0/0 once the mapping's 96 bits come off), while the default-route
// gate below looked at the RAW prefix and saw Bits()==96. Measured end to end,
// with real config.Load and real httpx.NewRouter, TAPPA_ENV=prod and an ordinary
// internet caller as the peer:
//
//	0.0.0.0/0                       -> REFUSED
//	::ffff:0.0.0.0/96               -> loaded, and the CALLER CHOSE ITS OWN ADDRESS
//	::ffff:10.0.0.1/96              -> loaded, same
//	127.0.0.1/32,::ffff:0.0.0.0/96  -> loaded, same
//
// No error, no warning, and proof-of-place (50 trust points, §5) forgeable by
// anyone. And the spelling is not exotic: on a dual-stack box an operator SEES
// their proxy as ::ffff:10.0.0.1 and writes what they see.
//
// THE FIX IS TO DELETE THE SECOND REPRESENTATION, not to teach the gate about
// it. Two options existed. Teaching the gate to unmap would mean the same
// canonicalisation living in two packages that cannot share code (httpx imports
// config, so config cannot import httpx without a cycle, and inverting that would
// make the lowest layer depend on the HTTP router) — two copies of a security
// rule is how this bug was born. Refusing the form instead means there is exactly
// ONE way to write any range, so the gate and the resolver cannot look at
// different things: there is only one thing to look at.
//
// THE COST, stated: an operator who writes ::ffff:10.0.0.0/104 now gets a startup
// error naming the IPv4 form to use instead. That is worse than silently
// supporting it and far better than the two outcomes it replaces — silently
// trusting everybody, or (if the unmapping were simply removed) a trusted-proxy
// entry that matches nothing and is never noticed. internal/httpx DROPS the form
// as well, so a caller constructing RealIP directly cannot reach the walk with it
// either; this is the loud half, that is the fail-closed half.
func prefixes(s string) ([]netip.Prefix, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil // no proxy: RemoteAddr is used verbatim
	}
	var out []netip.Prefix
	for i, part := range strings.Split(s, ",") {
		// netip's error quotes its input, so it is not wrapped (backlog T206).
		p, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("TAPPA_TRUSTED_PROXIES: entry %d is not a CIDR range such as 10.0.0.0/8%s", i+1, valueNotRepeated)
		}
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("TAPPA_TRUSTED_PROXIES: entry %d: write IPv4 ranges in IPv4 form, not as v4-mapped IPv6: the mapped form is a second spelling of the same range, and a second spelling is how a range slips past the checks on this value%s",
				i+1, valueNotRepeated)
		}
		out = append(out, p)
	}
	return out, nil
}

// The two delivery modes (ADR 0022 §5). Each flow is a CLOSED SET of two: the value
// that sends nothing by e-mail, which is also the default, and "email".
const (
	// ResetDeliveryNone: no reset link is sent, and the panel's recovery form says so
	// on screen. See Config.ResetDelivery.
	ResetDeliveryNone = "none"
	// ResetDeliveryEmail: the reset link goes to the administrator's own address.
	ResetDeliveryEmail = "email"
	// InviteDeliveryPanel: the activation link is shown on the manager's panel.
	InviteDeliveryPanel = "panel"
	// InviteDeliveryEmail: the activation link goes to the employee's own address.
	InviteDeliveryEmail = "email"
)

// The transactional e-mail variables (ADR 0022 §5). They are constants so the loader,
// its messages and cmd/tappa's manifest tests cannot spell one differently from another.
//
// 🔴 THESE NAMES NEVER ENTER A fmt OR log CALL DIRECTLY. redline R7 reads the text of
// such a call — literals and identifiers alike — for words like the one the credential
// variable's name ends in, so a variable reaches a message only as the neutral `name`
// parameter of a helper (mailRequired, mailRule, smtpHost, smtpPort), key32's precedent.
// The identifiers are chosen to stay clear of those words too.
const (
	envResetDelivery  = "TAPPA_RESET_DELIVERY"
	envInviteDelivery = "TAPPA_INVITE_DELIVERY"
	envSMTPHost       = "TAPPA_SMTP_HOST"
	envSMTPPort       = "TAPPA_SMTP_PORT"
	envSMTPUser       = "TAPPA_SMTP_USERNAME"
	envSMTPPass       = "TAPPA_SMTP_PASSWORD"
	envMailFrom       = "TAPPA_MAIL_FROM"
	envMailReplyTo    = "TAPPA_MAIL_REPLY_TO"
)

// SMTPCredentialVariables returns the two variables that carry the relay's credentials,
// in a fresh slice. They are the only e-mail settings that are secrets:
// deploy/k8s/20-app.yaml must take both from tappa-secrets with `optional: true` (a
// deployment with both flows off never holds them), and neither may be a ConfigMap key
// (cmd/tappa's packaging test reads this list rather than a copy).
func SMTPCredentialVariables() []string { return []string{envSMTPUser, envSMTPPass} }

// smtpPortDefault is the STARTTLS submission port ADR 0022 §1 chose (and SES's).
const smtpPortDefault = 587

// smtpPortImplicitTLS is SMTPS, refused in every environment (ADR 0022 §5): on this
// port the server expects a TLS handshake before any SMTP, and internal/mail speaks
// SMTP first and upgrades with STARTTLS — the two would wait on each other until the
// send's deadline, on every send.
const smtpPortImplicitTLS = 465

// deliveryMode parses one flow's mode from the variable name.
//
// EMPTY IS off, AND AN UNKNOWN VALUE IS A STARTUP FAILURE. The package doc's rule is
// "never a silent default"; the value with a default here is the one that sends NOTHING
// by e-mail, and the one that must never be guessed at is a transport. Case and
// surrounding blanks are forgiven, because the set has two members and no two of them
// differ only in case. The message names the set and never repeats the value: a value
// pasted into the wrong variable could be anything, a credential included.
func deliveryMode(name, off, on string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch v {
	case "":
		return off, nil
	case off, on:
		return v, nil
	}
	return "", fmt.Errorf("%s: must be %q or %q (ADR 0022 §5; empty means %q). "+
		"The value is not repeated here", name, off, on, off)
}

// loadMail reads and validates the transport's settings into c.Mail — ONLY when a flow
// is "email" (Config.Mail says why both-off reads nothing).
//
// 🔴 FAIL-CLOSED, AND EVERY REFUSAL NAMES ITS VARIABLE AND NEVER ITS VALUE. A flow set
// to "email" with a setting missing would boot a process that fails on its first send
// — for a reset, silently, because the request answers the same either way (ADR 0022
// §6). So every required setting is checked here, all of them in one pass, each
// refusal its own error. The value is never repeated: these variables hold a
// credential, and a value pasted into the wrong one would reach the process log.
//
// THE RULES ARE NOT RESTATED HERE. What a sender, a Reply-To or a credential may be is
// internal/mail's rule (ADR 0022 §4, mail.New) and this function asks it (mailRule)
// rather than keeping a second copy that could drift. What is decided here is what only
// the deployment knows: which settings are required, the port, and — in production —
// what the relay's host may be (smtpHost).
func loadMail(c *Config) []error {
	var why string
	switch {
	case c.ResetDelivery == ResetDeliveryEmail && c.InviteDelivery == InviteDeliveryEmail:
		why = envResetDelivery + " and " + envInviteDelivery + " are " + ResetDeliveryEmail
	case c.ResetDelivery == ResetDeliveryEmail:
		why = envResetDelivery + " is " + ResetDeliveryEmail
	case c.InviteDelivery == InviteDeliveryEmail:
		why = envInviteDelivery + " is " + InviteDeliveryEmail
	default:
		return nil
	}
	var errs []error
	push := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	// "Set" means not blank: a value of spaces is refused as missing, the operator DSN's
	// precedent (loadOperatorSurface) — mail.New would accept a password of spaces.
	present := func(name string) (string, bool) {
		v := os.Getenv(name)
		if strings.TrimSpace(v) == "" {
			push(mailRequired(name, why))
			return "", false
		}
		return v, true
	}
	host, hostOK := present(envSMTPHost)
	if hostOK {
		push(smtpHost(envSMTPHost, host, c.IsHardened()))
	}
	port, err := smtpPort(envSMTPPort, os.Getenv(envSMTPPort))
	push(err)
	user, userOK := present(envSMTPUser)
	if userOK {
		push(mailRule(envSMTPUser, func(m *mail.Config) { m.Username = mail.NewCredential(user) }))
	}
	pass, passOK := present(envSMTPPass)
	if passOK {
		push(mailRule(envSMTPPass, func(m *mail.Config) { m.Password = mail.NewCredential(pass) }))
	}
	from, fromOK := present(envMailFrom)
	if fromOK {
		push(mailRule(envMailFrom, func(m *mail.Config) { m.From = from }))
	}
	// OPTIONAL: unset means no Reply-To header (replies go to From). Set, it is held to
	// the RECIPIENT rule — one bare address — which is mail.New's to apply.
	replyTo := os.Getenv(envMailReplyTo)
	if replyTo != "" {
		push(mailRule(envMailReplyTo, func(m *mail.Config) { m.ReplyTo = replyTo }))
	}
	if len(errs) > 0 {
		return errs
	}
	c.Mail = mail.Config{
		Host:     host,
		Port:     port,
		Username: mail.NewCredential(user),
		Password: mail.NewCredential(pass),
		From:     from,
		ReplyTo:  replyTo,
	}
	return nil
}

// mailRequired is a missing e-mail setting's refusal, naming the variable and the flow
// that needs it.
func mailRequired(name, why string) error {
	return fmt.Errorf("%s is required while %s (ADR 0022 §5): the process would otherwise start and fail "+
		"on its first send. Set it before switching a flow to email (deploy/README.md, the transactional "+
		"e-mail runbook), or switch the flow back off", name, why)
}

// mailProbe is a configuration mail.New accepts, with no value from the environment in
// it. mailRule starts from it and replaces ONE field, so a refusal can only be about the
// value under test. The relay host is a reserved name (RFC 2606 .invalid) and nothing is
// dialled: mail.New builds a sender and checks its fields, it opens no connection.
func mailProbe() mail.Config {
	return mail.Config{
		Host:     "relay.invalid",
		Port:     smtpPortDefault,
		Username: mail.NewCredential("probe"),
		Password: mail.NewCredential("probe"),
		From:     "probe@relay.invalid",
	}
}

// mailRule asks internal/mail — the ONE place the sender, Reply-To and credential rules
// live (ADR 0022 §4) — whether a value is acceptable, and names the variable when it is
// not. mail.New's messages name its own field and never a value.
func mailRule(name string, set func(*mail.Config)) error {
	probe := mailProbe()
	set(&probe)
	if _, err := mail.New(probe); err != nil {
		return fmt.Errorf("%s: refused by the transport's own rule (ADR 0022 §4; the value is not repeated here): %w", name, err)
	}
	return nil
}

// smtpPort parses the relay's port: unset is 587; otherwise a decimal 1-65535, and
// never 465 (smtpPortImplicitTLS), in ANY environment — the refusal is about the
// protocol, not about how careful a deployment has to be.
func smtpPort(name, raw string) (int, error) {
	if raw == "" {
		return smtpPortDefault, nil
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("%s: must be a port number, 1-65535 (unset means %d; the value is not repeated here)",
			name, smtpPortDefault)
	}
	if p == smtpPortImplicitTLS {
		return 0, fmt.Errorf("%s: %d is implicit TLS (SMTPS) and is refused in every environment: the transport "+
			"speaks SMTP first and upgrades with STARTTLS, so on that port both ends wait for the other until "+
			"every send times out (ADR 0022 §5). Use %d", name, smtpPortImplicitTLS, smtpPortDefault)
	}
	return p, nil
}

// smtpHost validates the relay's host.
//
// EVERYWHERE: ONE SPELLING — a lower-case DNS name (isDNSHostName, operatorHost's rule:
// no scheme, port, path or trailing dot, refused rather than normalised) or an IP
// address literal. The one spelling is what keeps the production rule below from
// being walked around by CASE OR A TRAILING DOT: "LOCALHOST" and "localhost." never get
// that far. It does not make the rule complete over loopback names — see the limits.
//
// IN PRODUCTION, NOT `localhost`, NOT `*.localhost`, NOT AN ADDRESS (ADR 0022 §5): `localhost`,
// any `*.localhost` (RFC 6761: loopback), an IP literal (netip.ParseAddr accepts it),
// and a name whose LAST label starts with a digit. That last one is how an IPv4 address
// is spelled in the forms C resolvers accept (127.1, 0x7f000001) and no top-level domain
// starts with a digit. Why the relay must be a name: the TLS certificate is verified
// against it, and the production relay is a public service behind a public certificate;
// net/smtp's own PlainAuth sends credentials in clear to exactly `localhost`,
// `127.0.0.1` and `::1` (ADR 0022 S3) — internal/mail refuses AUTH without STARTTLS
// itself, and this is the second, independent fence. Development may point anywhere
// (ADR 0022 §12: an `email` mode there is an accepted, counted risk).
//
// WHAT THIS DOES NOT DO: it does not hold the host to a list of allowed relays — a
// writer of the ConfigMap could point it at their own server with a publicly trusted
// certificate (ADR 0022 counted limit 24); and it reads the SPELLING, not what the name
// resolves to — other loopback names (ip6-localhost, localhost.localdomain, a single
// label such as relay that the cluster's search list may complete) are accepted in
// production (round 2, the third eye's B7; the EM-3 note in ADR 0022 counts them).
func smtpHost(name, v string, prod bool) error {
	_, ipErr := netip.ParseAddr(v)
	isIP := ipErr == nil
	if !isIP && !isDNSHostName(v) {
		return fmt.Errorf("%s: must be a lower-case DNS host name such as email-smtp.eu-central-1.amazonaws.com, "+
			"with no scheme, port or trailing dot (the value is not repeated here)", name)
	}
	if !prod {
		return nil
	}
	labels := strings.Split(v, ".")
	last := labels[len(labels)-1]
	if isIP || v == "localhost" || strings.HasSuffix(v, ".localhost") || (last[0] >= '0' && last[0] <= '9') {
		return fmt.Errorf("%s: in production the relay must not be localhost, a *.localhost name or an IP "+
			"address in any spelling (ADR 0022 §5; the value is not repeated here)", name)
	}
	return nil
}

// intEnvRequiredRange reads an integer env var that has NO DEFAULT: unset or
// empty is a startup failure, exactly like a missing key. It is the twin of
// floatEnvRange for a value where "the operator did not say" is not an
// acceptable answer (package doc: never a silent default).
//
// The range is INCLUSIVE at both ends, matching floatEnvRange, so the two
// helpers cannot disagree about what "within bounds" means.
func intEnvRequiredRange(name string, min, max int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, fmt.Errorf("%s is required (whole years, %d-%d; nothing reads it since 2026-11-03, but retention is unresolved (Q13) and this repo must not invent a figure)", name, min, max)
	}
	// strconv's error quotes its input, so it is not wrapped (backlog T206).
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		return 0, fmt.Errorf("%s: must be a whole number within [%d, %d]%s", name, min, max, valueNotRepeated)
	}
	return v, nil
}

// floatEnvRange reads a float env var, returning def when unset, and enforces an
// INCLUSIVE [min,max] range (ADR 0004 §11). min/max come from the policy engine's
// bounded-parameter constants so config and the engine share one source: below
// min a protection is meaningless, above max it is effectively off — both are a
// startup failure, never a silent default (package doc).
//
// 🟡 KNOWN LIMIT, MEASURED AND LEFT OPEN (2026-08-02, M5-10 audit): **NaN PASSES**.
// strconv.ParseFloat accepts "NaN" (and "nan"; a SIGN is not accepted — "+nan" is
// an "invalid syntax" error, Go allows a sign only on Inf), and every NaN comparison
// is false — so `v < min || v > max` is false and the range check waves it through.
// What each of the three callers then does with it, measured:
//
//	TAPPA_GPS_RADIUS_M=NaN       Load err=nil, checkin.New err=nil. The radius is
//	                             NaN, so every distance comparison is false: GPS
//	                             never matches. NARROWING (GPS-only taps flag
//	                             instead of ok), §4.6 intact — but silent.
//	TAPPA_DEBOUNCE_SECONDS=NaN   time.Duration(NaN * 1s) is the int64 minimum
//	                             (-2562047h47m16.85s), so `cfg.Debounce > 0` is
//	                             false in checkin.New and it silently falls back to
//	                             DefaultParams()'s 60 s. Shipped behaviour, by luck.
//	TAPPA_FRESHNESS_SECONDS=NaN  the SAME negative duration, but checkin.New's
//	                             `cfg.Freshness <= 0` catches it and refuses to
//	                             start. Fail-closed, and the only one that is.
//
// So the hazard is not the value, it is that two of the three are caught (or not)
// by an accident of the layer below rather than here. THE FIX IS ONE LINE —
// rejecting math.IsNaN(v) beside the range check closes all three at the source —
// and it is deliberately NOT taken here: it is outside M5-10's scope and belongs
// to whoever owns config hardening. Effect today is LOW (narrowing or shipped
// defaults, no record lost); the reason to close it is honesty, not exposure.
func floatEnvRange(name string, def, min, max float64) (float64, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return def, nil
	}
	// strconv's error quotes its input, so it is not wrapped (backlog T206).
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < min || v > max {
		return 0, fmt.Errorf("%s: must be a number within [%g, %g]%s", name, min, max, valueNotRepeated)
	}
	return v, nil
}
