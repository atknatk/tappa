// Package checkin is the tap ORCHESTRATOR: the one place where a physical touch
// becomes a decided, recorded, permanent attendance record (M5-05).
//
// It is the wire M3 and M4 were built for. The policy engine, the ten
// guardrails and tap.Decide were all written, proven and left PURE — no database,
// no HTTP, no clock — which meant that until this package existed, not one real
// request had ever reached them. This is where the four evidences of CLAUDE.md §5
// are collected and handed over:
//
//	SUN     proof of MOMENT   the chip's CMAC (checked when the page was built)
//	                          AND the atomic counter advance, which happens HERE
//	session proof of PERSON   resolved at the request boundary (httpx.Identify)
//	IP      proof of PLACE    the tapped location's registered ranges
//	GPS     backup PLACE      read once, at the moment of the tap (§4.2)
//
// WHY IT IS NOT IN internal/handler AND NOT IN internal/domain/tap. §3 forbids a
// business rule or a query in a handler, and tap must stay PURE — its whole
// correctness proof rests on Decide being a function of one value, and importing
// pgx to fetch a shift would end that. So the orchestration lives between them:
// this package holds the SQL and the sequencing, tap holds the judgement, and the
// handler parses a form and renders a page.
//
// 🔴 THE THREE RED LINES THIS PACKAGE IS ANSWERABLE FOR:
//
//	§4.3  transactions is IMMUTABLE. There is exactly ONE statement in this
//	      package that writes it — InsertTransaction — and no UPDATE or DELETE of
//	      it anywhere. A `flag` is never later turned into an `ok`; approval is a
//	      row in another table (M6-04). (The package DOES insert elsewhere:
//	      audit_log, and the three policy tables when a tenant's baseline is
//	      materialised — policyset.go. None of them touches transactions.)
//
//	      ⚠️ AND SINCE 2026-08-10 THIS PACKAGE IS NO LONGER THE PRODUCT'S ONLY
//	      WRITER OF THAT TABLE. M6-08 added internal/domain/manual: a manager
//	      typing a record for somebody with no phone, and the checkout Q18 says
//	      the system will never invent for itself. The sentence above is still
//	      true as written — it is scoped to THIS package — but a reader who took
//	      it as "one writer in the product" would now be wrong, and that reading
//	      is the one it was written to support. What is still singular here: this
//	      is the only statement the TAP path writes, and the only one that may set
//	      tag_uid, ctr, sun_valid, source_ip, ip_match, gps_lat, gps_lng, gps_match
//	      or the four policy-decision columns. The other writer's statement has no
//	      parameter for any of them.
//
//	      🔴 "A REFUSED RECORD CARRIES NO DIRECTION" IS HELD BY FOUR THINGS, AND
//	      THIS PARAGRAPH NAMED ONLY THE WEAKEST OF THEM FOR ONE ROUND. insertParams
//	      below writes the direction from dec.Type, and internal/domain/tap only
//	      assigns one on ok/flag. That is the first barrier; there are three more:
//
//	        1. decide.go's `if` — and it is NOT a bare code invariant, it is the
//	           subject of internal/domain/tap's
//	           TestDecide_DirectionNilForNonRecordVerdicts (red in four sub-cases
//	           under mutation).
//	        2. The manual writer cannot express the shape at all: its verdict is a
//	           SQL literal, not a parameter (db/queries/transactions.sql).
//	        3. internal/domain/ledger's endpointState FAIL-SAFES an unrecognised or
//	           refused verdict to HoursAwaiting, so such a row would be quarantined
//	           and reported separately rather than paid.
//	        4. Migration 00014's transactions_refusal_has_no_direction — the SCHEMA
//	           now refuses it outright, VALIDATED.
//
//	      ⚠️ THIS BLOCK USED TO SAY THE OPPOSITE AND THE CORRECTION IS KEPT VISIBLE:
//	      it called the rule "a CODE invariant rather than a schema constraint",
//	      said "the database accepts verdict='reject' with type='in'", and cited a
//	      test name that no longer exists. All three were true before 00014 and are
//	      false after it; on a §4.3/§4.6 surface a stale sentence sends the next
//	      reader looking for a barrier in the wrong place. The live measurement is
//	      internal/handler's TestManualDB_TheSchemaREFUSESADirectedRefusalNow, which
//	      drives both refusals and five positive controls.
//	§4.4  The counter advance is ATOMIC and is the ONLY thing separating a fresh
//	      touch from a replay. It is one SQL statement with the comparison inside
//	      it; nothing in this package reads last_ctr and compares it in Go, and a
//	      test pins that the advance really goes through that statement rather
//	      than trusting the shape of this file (see counterAdvancer).
//	§4.6  A RECORD IS NEVER LOST. Every DECIDED tap ends in an INSERT, including
//	      every reject.
//
//	      ⚠️ THREE PATHS END WITHOUT ONE, and an earlier version of this header
//	      said "the one §5 exempts", which was wrong by two. They are:
//	        · §5 row 3, no session — there is no person to record against, and
//	          this package cannot even be reached (the handler answers it);
//	        · sys:tenant-mismatch — a REDIRECT, so the tap lands in neither
//	          tenant, which is the isolation outcome rather than a lost record
//	          (since M11 API-1b only for a tenant that is NOT a peer in one
//	          holding: a peer's plaque is the employer's record, with the site
//	          named in transactions.site_* -- ADR 0027 §5);
//	        · an unknown tag uid — no tag, no location, nothing to attribute a
//	          record to, so the attempt leaves an audit_log row instead.
//	      Every OTHER outcome is a row, and a failure to write one is surfaced
//	      loudly rather than swallowed.
//
//	      ⚠️ AND THE OTHER EDGE OF THE SAME RULE: `transactions` IS A WRITE
//	      BUDGET. Every accepted POST appends an undeletable row, so an
//	      authenticated caller can fill the table as fast as the shield allows —
//	      measured: one session, one minted context, 40 posts, 40 permanent rows;
//	      at the shipped budgets (300 per session and 3000 per address, each per
//	      ten minutes) that is roughly 43k rows per session and 432k per venue
//	      address per day. It is NOT forgery: every row is attributable and most
//	      of them would be `ignored` or `reject`, so this is noise and storage
//	      rather than fraud. It is written down because the M5-02 argument — that
//	      a protection must not become a cheaper attack than the endpoint it
//	      protects — was made about audit_log alone, and it applies here too. The
//	      fix is the one that also answers the 429 residual: a shared store with
//	      per-venue keying (M8).
package checkin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/geo"
	"github.com/atknatk/tappa/internal/policy"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/internal/sun"
)

// Database is the narrow slice of *db.DB this package needs, declared HERE at
// the consumer (§7).
//
// TWO METHODS, AND THEY ARE DIFFERENT IN KIND. WithTenant runs everything under
// one tenant's row-level security. GetTagByUID is the exception ADR 0002 item 7
// carves out: a tap arrives carrying a uid and nothing else, so the tenant is
// what resolving it PRODUCES and there is no context to run it in. That is also
// exactly why RLS cannot be the tenant-isolation defence on this path and why
// sys:tenant-mismatch has to be fed (hand-off N5).
//
// GetLiveQRDisplayByID is the same exception for the live QR channel (M16-21, 00111):
// the screen a token names is resolved WITHOUT a tenant context, because in a holding
// the screen's tenant is not the session's (ADR 0027) and the screen's removal lives
// on its row, not in the token.
type Database interface {
	GetTagByUID(ctx context.Context, uid string) (db.ResolvedTag, error)
	GetLiveQRDisplayByID(ctx context.Context, displayID uuid.UUID) (db.ResolvedLiveQRDisplay, error)
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// AuditRecorder is the slice of audit.Recorder this package needs (§7).
type AuditRecorder interface {
	Record(ctx context.Context, e audit.Event) (uuid.UUID, error)
}

// counterAdvancer is the ONE query the replay guard needs, declared here at the
// consumer (§7) even though internal/sun declares an identical one — because
// what this package has to be able to prove is different from what that one
// proves.
//
// 🔴 IT EXISTS SO A TEST CAN PIN *WHICH STATEMENT THIS PATH ISSUES*, and the
// reason is a measured gap rather than a preference. internal/sun's contention
// test proves that sun.AdvanceCounter resolves N racers to exactly one winner;
// this package's tests prove that a tap ends in the right record. NEITHER of
// them proved that the tap path CALLS that function — so an audit rewrote the
// body below into a genuine read-then-compare-then-write TOCTOU and `make test
// -race` came back green across all thirteen packages. The same mutation with an
// 80 ms sleep produced "12 of 12 concurrent taps were SUN-valid": a real replay
// hole that the suite's timing simply could not see.
//
// Concurrency was the wrong thing to test for here. The atomicity is proven
// where the statement lives; what belongs at THIS layer is the wiring — that the
// advance goes through AdvanceTagCounter, once, with this tap's tenant, uid and
// counter. A seam makes that assertable without waiting on a race to happen.
type counterAdvancer interface {
	AdvanceTagCounter(ctx context.Context, arg store.AdvanceTagCounterParams) (store.AdvanceTagCounterRow, error)
}

// storeAdvancer is the production seam: it builds the tenant-scoped sqlc querier
// from the in-flight transaction. advance calls it through a FIELD rather than
// naming store.New directly, so a test can substitute a counting double; New
// wires this one, and a test asserts that it did (TestNew_WiresTheProductionAdvancer)
// so the seam cannot quietly become the place the real querier went missing.
func storeAdvancer(tx pgx.Tx) counterAdvancer { return store.New(tx) }

// holdingQuerier is the slice of ADR 0027 §2's closed list the tap path calls (M11
// API-1b), declared here at the consumer (§7): the second copy of §4.4's replay
// statement for a PEER's plaque, and the strict read of that plaque and its venue.
// Both run on the SESSION tenant's transaction -- the functions take the caller's
// tenant from app.tenant_id -- and there is no WithTenant(site) on this path (ADR
// 0016 §2): a peer's row is reached through these two calls and nothing else.
//
// SiteLocations is the live QR channel's peer question (M16-21): a screen has no
// plaque for holding_tap_site to name, so whether its tenant is a peer of the
// session's is asked the way the panel asks it of a venue -- holding_site_locations,
// strict, on the session's context -- and answered by the screen's venue being one
// of a peer's. It reads no evidence (K-39): a holding live QR tap is refused (Q43 b).
type holdingQuerier interface {
	HoldingAdvanceTagCounter(ctx context.Context, uid string, ctr uint32) (db.HoldingAdvance, error)
	TapSite(ctx context.Context, uid string) (db.HoldingSite, bool, error)
	SiteLocations(ctx context.Context) (map[uuid.UUID]db.HoldingSiteLocation, error)
}

// dbHolding is the production seam for holdingQuerier, a field for the reason
// storeAdvancer is one: a test pins that the holding advance goes through
// holding_advance_tag_counter and nothing else.
func dbHolding(tx pgx.Tx) holdingQuerier { return db.HoldingOn(tx) }

// recordHooks are points a test may stop a tap at, to stage a race DETERMINISTICALLY
// against a real database (ADR 0027 "Test edilecekler": "kanca ile kurulan yarış") --
// the plaque changing status between the resolve and the advance, the membership
// ending between the advance and the gather, between the decision and the write. All
// nil in production (New leaves them so); a nil hook is not called.
type recordHooks struct {
	afterResolve, afterAdvance, beforeWrite func(ctx context.Context)
	// betweenSiteWrites runs after the site gate's lock wait ran out and before the one
	// retry (insert).
	betweenSiteWrites func(ctx context.Context)
}

func (h recordHooks) call(f func(context.Context), ctx context.Context) {
	if f != nil {
		f(ctx)
	}
}

// Audit actions this package writes.
const (
	// ActionTapSecurityAlert is §5 row 4's "log the attempt and raise a security
	// alert", and the lost-tag alert beside it. It accompanies a `reject` that has
	// ALREADY been recorded in transactions, which is what bounds it: this action
	// writes at most one row per attendance row, so it is not a cheaper way to fill
	// an undeletable table than the endpoint itself is (the M5-02 lesson — a
	// protection's cost can be an attack on what it protects). An audit measured
	// the ratio: 40 rejected taps, 40 transactions, 40 audit rows, 1:1.
	//
	// ⚠️ THE OTHER ACTION BELOW IS NOT BOUNDED THE SAME WAY, so the two must not
	// share a sentence. ActionTapUnknownTag writes an audit row with NO transaction
	// beside it. What bounds that one is different: reaching it needs a signed
	// context naming a uid that no longer resolves — and this server minted that
	// context only after the tag DID resolve — on top of the tap rate limiter.
	ActionTapSecurityAlert = "tap.security_alert"
	// ActionTapUnknownTag records a signed context naming a uid that no longer
	// resolves. It cannot become an attendance record (no tag, no location), so
	// the trail is the only place it can leave a mark.
	ActionTapUnknownTag = "tap.unknown_tag"
)

// Errors this package returns. Each is a distinct sentinel so the HTTP layer can
// tell a caller mistake from an outage without reading strings.
var (
	// ErrUnknownTag reports that the tap's uid resolved to no tag. It is
	// sun.ErrUnknownTag re-used rather than a second sentinel for the same fact:
	// the tap page already maps it to "we don't know that plaque", and two
	// sentinels meaning one thing is how a caller ends up handling only one.
	ErrUnknownTag = sun.ErrUnknownTag

	// ErrEnteredByRequired is a `manual` record with no author. See Request.EnteredBy.
	ErrEnteredByRequired = errors.New("checkin: a manual record must name the manager who entered it")

	// ErrInvalidRequest is a malformed request from the caller's own code (a
	// missing session tenant, a missing employee) — a programming error at the
	// handler boundary, never something a person tapping can cause.
	ErrInvalidRequest = errors.New("checkin: invalid request")

	// ErrSiteMembershipEnded: a tap on a peer's plaque was decided while the two
	// tenants were peers, and by the INSERT the membership had ended -- the site gate
	// (migration 00043, holding_site_gate) refused the row. ADR 0027 §6 names this
	// race for the strict rows (QR, an NFC row whose counter was not advanced): the
	// answer is "try again", and the retry is decided not_peer -- a 403 with no
	// record. Nothing was written. It wraps the database's refusal.
	ErrSiteMembershipEnded = errors.New("checkin: the plaque's business left the group before the record was written")
)

// siteGateConstraint is the constraint name holding_site_gate refuses a row with (23514).
const siteGateConstraint = "holding_site_gate"

// siteFeedFunction is the holding trigger that projects a site row to the site (migration 00046,
// holding_feed) -- and, since 00049, writes both targets' feed events under the two counters'
// lock; its lock_timeout running out names it in the error's context.
const siteFeedFunction = "holding_feed"

// ownFeedFunction is the own-tenant feed trigger (migration 00049, punch_feed): it raises the
// tenant's feed counter, locked until commit, for an ok tap; its lock_timeout running out names it.
const ownFeedFunction = "punch_feed"

// sqlstateLockNotAvailable is lock_timeout running out (55P03) -- for a site row, the gate's
// 2-second wait on a membership row an operator's removal holds (migration 00043).
const sqlstateLockNotAvailable = "55P03"

// Service records taps. Dependencies are injected as struct fields (§7); there is
// no package-level state and no init magic.
type Service struct {
	data     Database
	trail    AuditRecorder
	policies policySets
	// gpsRadiusM is the tenant's proof-of-place ring in metres (config, bounded
	// 25..1000 by ADR 0004 §11 at startup).
	gpsRadiusM float64
	// debounce is the per-person window. It is carried into policy.Params, which
	// is where sys:person-debounce actually reads it — hand-off N3, which was
	// exactly this value being range-checked in config and then never reaching the
	// guardrail, so the shipped 60 s constant decided regardless of configuration.
	debounce time.Duration
	// businessDayFrom is the business-day switch (TAPPA_BUSINESS_DAY_FROM, ADR 0032 §A.8),
	// copied from config at New, nil when unset. gatherWith hands it to tap.SwitchedDayCutoff
	// with the SERVER's clock: off, the engine gets no cutoff (StaleOpenIn alone) and no row
	// carries a business day. tenant.Directory carries the same value for the GET /t prediction;
	// neither package imports the other.
	businessDayFrom *time.Time
	// advancer builds the querier the atomic advance runs on. Production is
	// storeAdvancer; a test substitutes a counting double to pin that this path
	// issues AdvanceTagCounter and nothing else (see counterAdvancer).
	advancer func(pgx.Tx) counterAdvancer
	// holding builds the querier of the peer-plaque path (M11 API-1b): production is
	// dbHolding.
	holding func(pgx.Tx) holdingQuerier
	// hooks are a test's stopping points (recordHooks); production leaves them nil.
	hooks recordHooks
	// now is injectable for tests; production leaves it nil and reads the clock.
	//
	// It is the only clock in the DECISION: tap.Decide never calls time.Now(), so
	// every elapsed value a verdict depends on — the debounce gap, the occurred_at
	// skew, the page age — is measured against this one reading. It is NOT the only
	// clock on the request PATH: the signed context has its own, for minting and
	// expiring (internal/handler/tapcontext.go). Saying otherwise would be a tidier
	// sentence than the code deserves.
	now func() time.Time
	log *slog.Logger
	// parity is the parity release switch (FD-1), handed in by UseWeekLockSwitch: the tap engine's step after the verdict
	// reads the week lock only where it is on (M17-47, weekfacts.go); nil, the step is off. weekRead is that read and
	// weekSavepoint opens the savepoint it runs in; a test substitutes either (the savepoint's own mutant, Kabul 10).
	parity        func(uuid.UUID) bool
	weekRead      weekFactsReader
	weekSavepoint weekSavepointOpener
	// work is K-19's set of tenants with work (ADR 0028 §6; internal/webhook's worker): a recorded
	// tap puts its tenant -- and a holding tap's site too -- into it after the commit. nil until
	// NoticeWorkTo; then never blocks.
	work WorkNoticer
}

// WorkNoticer is K-19's "tenants with work" set (internal/webhook.Worker), declared at the consumer
// (§7). Notice must not block.
type WorkNoticer interface {
	Notice(tenant uuid.UUID)
}

// NoticeWorkTo makes every RECORDED tap notice its tenant -- and, for a tap on a peer's plaque, the
// site's tenant as well (ADR 0028 §6: "holding punch'ında iki tenant da") -- to n, after the record
// committed. The webhook delivery and the invitation queue of those tenants then run without a scan
// across tenants (K-19). A tap that wrote nothing notices nobody. cmd/tappa wires it once.
func (s *Service) NoticeWorkTo(n WorkNoticer) { s.work = n }

// UseWeekLockSwitch hands the tap engine's week lock step its switch (M17-47, ADR 0054 D6): the switch the week
// lock's own writers ask, so a business whose weeks the connected system can lock is the business whose taps read the
// lock. cmd/tappa wires it once; unwired, the step is off and nothing is read.
func (s *Service) UseWeekLockSwitch(on func(uuid.UUID) bool) { s.parity = on }

// noticeWork is NoticeWorkTo's call, after a commit.
func (s *Service) noticeWork(tenant uuid.UUID, site *db.HoldingSite) {
	if s.work == nil {
		return
	}
	s.work.Notice(tenant)
	if site != nil {
		s.work.Notice(site.SiteTenantID)
	}
}

// New wires the service. Every dependency is required — a nil one on this path
// fails as a missing hour on a payslip, which is not a failure mode worth having.
func New(data Database, trail AuditRecorder, cfg *config.Config, log *slog.Logger) (*Service, error) {
	switch {
	case data == nil:
		return nil, errors.New("checkin: nil database")
	case trail == nil:
		return nil, errors.New("checkin: nil audit recorder")
	case cfg == nil:
		return nil, errors.New("checkin: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	// 🔴 HAND-OFF N3 CLOSED HERE. TAPPA_DEBOUNCE_SECONDS was range-checked at
	// startup and then went nowhere: policy.DefaultParams() hard-codes 60 s, so a
	// deployment that configured 120 got 60. Params carries the configured value
	// now, and Validate re-checks it against the SAME ADR 0004 §11 constants
	// config used — belt and braces, and a loud failure rather than a guardrail
	// quietly comparing against an out-of-range window.
	params := policy.DefaultParams()
	if cfg.Debounce > 0 {
		params.DebounceWindow = cfg.Debounce
	}
	// The same plumbing for the freshness window (M5-10). Until this line existed
	// the guardrail compared against policy.DefaultParams()'s 900 s, which EQUALS
	// the signed context's TTL — an empty band, so sys:tap-freshness could not
	// fire at all and every over-age page was an unrecorded 400. With the shipped
	// 180 s the band 180..900 s becomes a RECORDED reject, which is what §4.6
	// wants there. Falsified by
	// TestCheckinDB_ConfiguredFreshnessWindowReachesTheGuardrail: the DB harness
	// runs a NON-DEFAULT window on purpose, so deleting this line turns that test
	// red instead of leaving it green on a degenerate value (the M5-05 F3 lesson).
	//
	// 🔴 A ZERO IS AN ERROR HERE AND A FALLBACK TWO LINES UP, and the asymmetry is
	// the point rather than an inconsistency. Debounce's fallback (60 s) EQUALS
	// its shipped default, so a caller that omits it lands on shipped behaviour.
	// Freshness's fallback WAS DefaultParams()'s 900 s: the range MAXIMUM, and the
	// same number as the signed context's TTL — i.e. precisely the value at which
	// the recorded band is empty and sys:tap-freshness cannot fire at all. So the
	// omission was not a smaller window, it was the guardrail switched off.
	// MEASURED while the assignment below was still conditional, from an external
	// package: checkin.New(data, trail, &config.Config{/* no Freshness */}, log)
	// returned err == nil with an effective window of 15m0s, and TWO in-tree
	// callers were doing exactly that, one of them the harness behind
	// `make simulate-day`.
	//
	// ⚠️ WHAT CLOSES THAT HOLE IS THE NEXT TWO LINES, NOT THIS BLOCK, and an
	// earlier version of this comment implied otherwise. The assignment is
	// UNCONDITIONAL, so a zero reaches params.Validate(), which refuses it against
	// the same ADR 0004 §11 range config uses: delete the `if` and New still fails,
	// with "checkin: policy: freshness window = 0s is outside [60, 900] seconds".
	// This block earns its four lines on the MESSAGE alone — Validate can only
	// report an out-of-range window, which sends the reader hunting for a policy
	// bug, when the actual fault is an unset config field whose fallback history is
	// the paragraph above. TestNew_RefusesAZeroFreshnessWindow asserts that text,
	// so deleting the block is RED rather than green (measured, both ways).
	//
	// THE GUARD IS `<= 0` AND THE MESSAGE MUST NOT SAY "zero", because a NEGATIVE
	// value is reachable and an earlier wording printed "is zero" for it: with
	// TAPPA_FRESHNESS_SECONDS=NaN, config.floatEnvRange returns NaN (every NaN
	// comparison is false, so the range check passes — a known limit documented
	// there) and time.Duration(NaN * 1s) is the int64 MINIMUM, i.e.
	// -2562047h47m16.85s. Measured. This line is what fails that deployment closed,
	// so it is also the line whose text the operator reads; printing the actual
	// value is what turns "why is it zero, I set it" into "my value did not parse".
	if cfg.Freshness <= 0 {
		return nil, fmt.Errorf("checkin: config Freshness is not positive (%v); set it "+
			"(config.Load defaults it to 180s, and TAPPA_FRESHNESS_SECONDS=NaN lands here as a large "+
			"NEGATIVE duration) — falling back would silently run the 900s window, where "+
			"sys:tap-freshness cannot fire", cfg.Freshness)
	}
	params.FreshnessWindow = cfg.Freshness
	if err := params.Validate(); err != nil {
		return nil, fmt.Errorf("checkin: %w", err)
	}
	// The switch is COPIED: a caller holding the config cannot move a live service's switch by
	// writing through the pointer later.
	var businessDayFrom *time.Time
	if cfg.BusinessDayFrom != nil {
		v := *cfg.BusinessDayFrom
		businessDayFrom = &v
	}
	return &Service{
		data:            data,
		trail:           trail,
		advancer:        storeAdvancer,
		holding:         dbHolding,
		policies:        policySets{data: data, params: params, log: log, staleOnce: newOncePerTenant(staleNoticeTenants)},
		gpsRadiusM:      cfg.GPSRadiusMeters,
		debounce:        params.DebounceWindow,
		businessDayFrom: businessDayFrom,
		weekRead:        storeWeekFacts,
		weekSavepoint:   beginSavepoint,
		log:             log,
	}, nil
}

// Request is one tap, as the HTTP boundary resolved it. EVERY FIELD IS
// SERVER-DERIVED except OccurredAt, GPS and RequestedDirection, and each of those is
// named as client input where it is used.
type Request struct {
	// SessionTenantID and EmployeeID come from the session cookie (httpx.Identity)
	// — the "who". Both are required: a request without them is a caller bug, not
	// a session-less tap, because §5 row 3 is answered before this package is
	// reached (there is no way to verify a signed tap context without a session).
	SessionTenantID uuid.UUID
	EmployeeID      uuid.UUID

	// TagUID, Ctr, Channel, CMACVerified and TagTenantID all come from the SIGNED
	// tap context the page minted (internal/handler/tapcontext.go), so a client
	// cannot choose any of them.
	//
	// 🔴 Channel IN PARTICULAR (hand-off N2): it is derived by sun.Parse from
	// whether the URL carried ctr and cmac, on the server, at page-build time, and
	// then authenticated. A client that could declare channel=qr would shed
	// sys:sun-invalid and sys:tap-freshness — both are NFC-only — which is why the
	// value travels inside a MAC rather than in a form field.
	TagUID       string
	Ctr          uint32
	Channel      tap.Channel
	CMACVerified bool

	// DisplayID, TokenVerified and TokenExpiresAt are the LIVE QR half of the signed
	// context (Channel == tap.ChannelQRLive only, M16-21): the screen the token named,
	// whether the token verified when GET /q opened it, and the end of its own window.
	// TagUID is empty on that channel -- a screen is not a plaque -- and the screen is
	// RE-RESOLVED here from DisplayID, as the plaque is from TagUID, so a removal
	// between the page and the press is decided on the state of now.
	DisplayID      uuid.UUID
	TokenVerified  bool
	TokenExpiresAt time.Time

	// Client is which client wrote this tap (transactions.client, migration 00109,
	// ADR 0045 §2.4), SERVER-DERIVED: the HTTP handler that accepted the request
	// names it — the tap page's POST /api/checkin passes tap.ClientBrowser, the app's
	// /app/v1 will pass tap.ClientApp (M16-07). It is never read from the request.
	// The zero value records NULL ("no client"): a manual record, and the API
	// sandbox's simulated tap. insertParams forces NULL on the manual channel and on
	// any value outside tap.Clients (clientColumn).
	Client tap.Client
	// TagTenantID is what the TAG resolved to when the page was built. It is
	// compared against a FRESH resolve here, and the fresh one is what decides —
	// see Record.
	TagTenantID uuid.UUID

	// SourceIP is the resolved client address (httpx.ClientIP, bounded by the
	// trusted-proxy list). An invalid/zero address simply never matches a range.
	SourceIP netip.Addr

	// GPS is the coordinate read ONCE, at the moment of the tap, or nil (§4.2 —
	// never watched, never from the background). It is CLIENT INPUT: it is
	// validated at the HTTP boundary and, being backup evidence, a wrong or absent
	// one costs trust rather than the record.
	GPS *geo.Point

	// MockLocation is the native app's report that the position came from a mock
	// provider (ADR 0045 §2.4), or nil for no report. ONLY the app's /app/v1
	// handler sets it (M16-07); the browser's POST /api/checkin cannot read such a
	// flag and leaves it nil, which puts no key in the policy context and so
	// changes no browser outcome. It reaches tap.Input as is -- a client report,
	// read only in the direction that hurts the claimant (tap.Input.MockLocation).
	MockLocation *bool

	// PageIssuedAt is when GET /t minted the signed context — a SERVER clock
	// reading, authenticated, carried back by the browser. It feeds
	// sys:tap-freshness (guardrail #6), which an audit found INERT because
	// tap:pageAgeSeconds had no source anywhere in the product. Zero means "no page
	// behind this record" (a manual entry) and the guardrail then has nothing to
	// judge, which is correct rather than lenient: it is NFC-only.
	PageIssuedAt time.Time

	// OccurredAt is when the tap claims to have happened, or NIL for "the server
	// times this one" (the live case — nothing on the tap page sends a time).
	//
	// ⚠️ IT IS A POINTER BECAUSE THE ZERO VALUE IS A LEGAL DECLARATION. It used to
	// be a plain time.Time with the zero value meaning "not declared", and an audit
	// measured the collision: a client sending 0001-01-01T00:00:00Z landed exactly
	// on the sentinel, so its tap was accepted and stamped with the SERVER's clock,
	// while 0001-01-01T00:00:01Z — one second later — was rejected by
	// sys:occurred-at-bound. Nil cannot be typed into a form field, so the two
	// questions ("was a time declared" and "what was it") no longer share a value.
	//
	// 🔴 IT IS THE ONE UNVERIFIED CLIENT INPUT ON THIS PATH and the most important
	// field of the record (M5-05 trap K1): none of the four evidences carries a
	// clock, so a genuine 09:00 tap can declare 07:00 and claim two hours. The
	// ceiling is the sys:occurred-at-bound GUARDRAIL, which no tenant can switch
	// off; base:queued-window is the softer review threshold underneath it. Both
	// are fed from here through tap.Input.
	OccurredAt *time.Time

	// EnteredBy is the MANAGER who typed this record in, and it is REQUIRED when
	// Channel is manual — a manual record with no author is an attendance row
	// nobody is answerable for. It is refused rather than silently accepted (§7).
	//
	// The check lives here rather than in tap.Decide because Decide is pure and
	// returns no error, and because entered_by is a PROVENANCE field: it says
	// where a record came from, it is not evidence and it changes no verdict.
	// Nothing reaches this package with channel=manual today — the manual entry
	// screen is M6-04 — and the rule lives here rather than waiting for that
	// screen because the WRITE path is where it belongs. What that buys is
	// narrower than "M6-04 cannot arrive without it": a manual record written
	// THROUGH THIS SERVICE is checked, and M6-04 writing one another way would
	// not be. Nothing here can enforce that; the test is a net, not a fence.
	EnteredBy *uuid.UUID

	// RequestedDirection is the direction the person pressed on the tap screen (ADR
	// 0032 §B.3: the form's want, read by the HTTP boundary — every shape it cannot
	// read is nil there, not a refusal, in a body that parses), or nil for no request. CLIENT INPUT, and a
	// preference rather than evidence: it is handed to the engine INSIDE the person's
	// locked section (ADR 0006), where the engine computes its own direction D from the
	// facts read under that lock and records the request only where it differs
	// (Decision.DirectionSource). It changes no verdict, no trust score and nothing in
	// the policy context, and an undirected decision drops it.
	//
	// 🔴 ONLY WHILE THE BUSINESS-DAY SWITCH IS ON (ADR 0032 §B.5, security lens F-1).
	// Record hands it to the engine only when gather produced a cutoff — the output of
	// tap.SwitchedDayCutoff, the switch's one gate, read on the SERVER's clock. With the
	// switch off a chosen `out` would carry no business day: class (d), listed nowhere,
	// and the choice would vanish. So it is dropped and the engine's D is recorded, auto.
	RequestedDirection *tap.Type
}

// Outcome says what happened to a tap, in the caller's terms.
type Outcome string

const (
	// OutcomeRecorded: a transactions row was written. Result.Decision carries the
	// verdict, which may be any of ok / flag / reject / ignored.
	OutcomeRecorded Outcome = "recorded"
	// OutcomeActivation: §5 row 3 — no session, so the activation page and NO
	// record. It cannot arise from Record (a signed context cannot be verified
	// without a session), and exists so the handler and this package name the same
	// outcomes.
	OutcomeActivation Outcome = "activation"
	// OutcomeForeignTenant: sys:tenant-mismatch — this plaque belongs to another
	// organisation. It REDIRECTS, so no `transactions` row is written in EITHER
	// tenant and no manager sees another tenant's employee.
	//
	// SINCE M11 API-1b (ADR 0027 §5): only for an organisation that is NOT the
	// session's peer in one holding -- a peer's plaque is recorded at the employer.
	// For the non-peer the guarantee below is unchanged: holding_advance_tag_counter
	// answers not_peer in the statement that would have moved the counter, and moves
	// nothing.
	//
	// ⚠️ "WRITES NOTHING" IS WHAT THIS COMMENT USED TO SAY AND IT WAS FALSE, which
	// an audit measured: the advance ran before the decision, so a cross-tenant tap
	// moved the OTHER tenant's tags.last_ctr (900 -> 901) while leaving no row
	// anywhere. That is fixed (see advance), and the claim is now written to the
	// size of what is actually guaranteed:
	//
	//	no `transactions` row, in either tenant;
	//	no change to the FOREIGN tenant's state — its counter, its rows, nothing.
	//
	// What this path CAN still write is in the SESSION's OWN tenant: assembling the
	// decision Set materialises that tenant's managed baseline if it has none
	// (policyset.go). That is the caller's own policy layer, written under their
	// own context, and it happens because a decision cannot be reached without the
	// rules — but it is a write, so it is named here rather than covered by a
	// tidier sentence.
	//
	// It is a SEPARATE outcome from OutcomeActivation even though tap.Decide maps
	// both to RedirectActivation (the low-priority note M4-03 left behind): sending
	// somebody with a perfectly good session to an activation page would be a
	// nonsense instruction, and the two are told apart by the deciding sid.
	OutcomeForeignTenant Outcome = "foreign-tenant"
)

// Result is what Record concluded. It carries DOMAIN types only — the guarantee
// is the FIELD LIST below, not a rule somebody remembers: there is no field an
// internal/store row could travel in, so an HTTP response has nothing to render
// one from. Adding one would be the moment that stops being true.
type Result struct {
	Outcome  Outcome
	Decision tap.Decision
	// TransactionID is the recorded row, or uuid.Nil when nothing was recorded.
	TransactionID uuid.UUID
	// OccurredAt is the instant the record carries (§6: UTC).
	OccurredAt time.Time
	// LocationName is the TAPPED venue, for the confirmation screen. Empty when
	// the location could not be read in the session's tenant.
	LocationName string
	// Timezone is the tenant's IANA zone (Q01). It travels so the RENDER layer can
	// show a wall clock — everything below it, including OccurredAt above, is UTC
	// (§6: convert at render, never in storage or in the decision, which is where
	// overnight-shift bugs come from).
	Timezone string
	// SiteLogo is the SITE's logo for the confirmation screen of a tap on a peer's
	// plaque (ADR 0027 §10, K-1c: the plaque's business's brand; on this screen the
	// logo only, never the accent), or nil -- a same-tenant tap, a site with no logo,
	// or one VIES has not verified (holding_tap_site gives no digest then). It is
	// read in the record's own transaction, from the same holding_tap_site row the
	// decision's evidence came from, so the screen names the business the record does.
	SiteLogo *SiteLogo
	// DirectionSource is what the record's direction_source column holds (ADR 0032
	// §B.4, migration 00065): the decision's source on a directed nfc or qr record —
	// DirectionAuto or DirectionEmployee — and nil (NULL) on an undirected one, on a
	// manual one and when nothing was recorded. It is the value insertParams wrote, from
	// the same function (directionSourceColumn), so the screen and the row cannot
	// disagree about who chose.
	DirectionSource *tap.DirectionSource
	// BusinessType is the tenant's own category — one of the eight CHECK-
	// constrained values in migration 00001 ('restaurant', 'production', …). It
	// travels for ONE reason (M5-06): the confirmation screen ends with a brand
	// sentence that differs per kind of workplace, and picking it in the render
	// layer needs the category.
	//
	// IT IS NOT A DECISION INPUT and must not become one. Nothing in tap.Input
	// carries it, no policy reads it, and a rule that varied a verdict by business
	// type would belong in internal/policy as a tenant policy, not here.
	//
	// IT IS ALSO NOT AN IDENTITY. A category shared by every restaurant in the
	// system says nothing about WHICH tenant this is, so it does not widen what a
	// screen could disclose (§4.5/§4.7). Per-tenant editable copy is M9-04.
	BusinessType string
}

// SiteLogo is a peer business's logo as the confirmation screen draws it: the digest
// and box the logo route serves it by, the business's name as its alt, and the plaque's
// uid -- the logo route asks holding_logo for the logo of THAT plaque's business, in the
// session's context (internal/handler, brandlogo.go). No evidence, no id of the site.
type SiteLogo struct {
	SHA256       string
	Width        int
	Height       int
	BusinessName string
	TagUID       string
}

// Params returns the bounded guardrail windows this service DECIDES with (ADR
// 0004 §11): the person-debounce window, the tap freshness window and the
// occurred_at skew tolerance, as New resolved them from configuration.
//
// 🔴 IT EXISTS SO THE PANEL PRINTS THE WINDOWS THE ENGINE ACTUALLY HOLDS, NOT A
// SECOND CONSTRUCTION OF THEM. The Policies screen (M6-09) shows each bounded
// parameter with its range, and the alternative was for that screen to build a
// policy.Params from config the way New does — a second copy of the very wiring
// hand-off N3 was: TAPPA_DEBOUNCE_SECONDS was range-checked at startup and then
// went nowhere, so a deployment that configured 120 s ran 60 s and nothing said
// so. A screen that re-derived the value could disagree with the guardrail in
// exactly that silent way, and it would be the screen a customer trusts. Reading
// it off the deciding object cannot drift, because there is nothing to drift from.
//
// It is a VALUE COPY of a struct of three durations, so a caller cannot reach in
// and retune a live guardrail. It reports what the engine holds; it is not a way
// to change it, and there is deliberately no setter.
func (s *Service) Params() policy.Params { return s.policies.params }

// GPSRadiusM reports the proof-of-place ring this service compares against, for
// the reason Params exists: the Policies screen has to print the number the ENGINE
// uses, and re-reading TAPPA_GPS_RADIUS_M on the screen's side would be a second
// construction of the same wiring — the hand-off N3 defect one layer down.
//
// It is NOT part of policy.Params and must not be folded into it: that type is the
// bounded GUARDRAIL windows the guardrail closures compare against, and this radius
// is compared in tap.Decide through geo.WithinRadius. Putting it there would make
// the screen say a guardrail checks something no guardrail checks.
func (s *Service) GPSRadiusM() float64 { return s.gpsRadiusM }

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// Record runs one tap end to end: resolve, advance, gather, decide, write.
//
// THE ORDER IS THE M5-05 CARD'S AND IT IS LOAD-BEARING AT TWO POINTS.
//
//  1. THE TAG IS RE-RESOLVED, not taken from the signed context. Between opening
//     the page and pressing the button, a plaque can be marked lost or retired —
//     that is §5 row 1, and a stale status would record an `ok` for a plaque that
//     was reported stolen thirty seconds ago.
//  2. THE COUNTER IS ADVANCED BEFORE THE DECISION, and only after the CMAC has
//     been confirmed. Advancing first would let anyone push last_ctr forward with
//     rubbish CMACs and have every real tap rejected behind it (§4.4's DoS); not
//     advancing at all would record replays.
//
// 🔴 sun.Verify IS NOT CALLED, AND CALLING IT WOULD BREAK EVERY NFC TAP rather
// than being merely redundant — the difference matters, because "cannot" would
// suggest the compiler stops you and nothing does. The signed context deliberately does
// not carry the chip's CMAC (§4.7 — only the one-bit outcome of checking it
// crosses to the browser), so a Params built here would fail verifyMAC, report
// SUNValid=false, and never advance the counter: every NFC tap in the product
// would silently become a `flag`. The contract, stated identically in
// internal/sun/preview.go, internal/handler/tapcontext.go and the M5-05 card, is
// an AND of two halves:
//
//	SUN VALID == CMACVerified (established at page build, and it does not decay)
//	             AND the atomic advance succeeding (established only here)
//
// A caller that reads the first without doing the second records replays; one
// that does the second without reading the first records forgeries. Both halves
// are below, in that order.
//
// ⚠️ THE COUNTER IS SPENT BEFORE THE RECORD EXISTS, so ANY failure between the
// advance and the insert costs that press its evidence. Written out because it is
// a real window, not a theoretical one, and because an earlier version of this
// note described only ONE of its shapes (a cancelled request) when the audit had
// measured another.
//
// The window covers everything between step 2 and step 5 below:
//
//	· the client disconnects — ctx is the HTTP request's all the way through, so
//	  cancellation aborts the remaining queries;
//	· any database or infrastructure failure in gathering, deciding or inserting.
//	  Measured: with an employee id that will not resolve, `transactions` stays
//	  +0 while last_ctr has already gone 700 -> 701.
//
// WHAT BOUNDS IT TODAY: reaching the second shape needs an infrastructure fault
// rather than a caller's input — tappa_app cannot delete a tag or an employee
// (measured grants), so a caller cannot engineer the mid-flight failure.
//
// IT IS NOT A PERMANENT LOSS AND IT IS NOT SILENT. The counter only moved to a
// value the chip really emitted, so the next physical touch emits a higher one
// and is recorded; the failure is an ERROR log and the person is told "Nothing
// was recorded … Tap the plaque again in a moment." Detaching the write from
// cancellation would trade this for something worse — a request the client
// abandoned still recording attendance, indistinguishable from a real one — so it
// is left as it is and named here.
//
// 🔴 HOW WIDE THE WINDOW IS — MEASURED, AND IT IS NO LONGER "A FEW MILLISECONDS".
// An earlier version of this comment said exactly that, and ADR 0006's per-person
// advisory lock made it false: the window is now `advance` -> acquiring a pool
// connection -> WAITING FOR THIS PERSON'S LOCK -> INSERT, and the wait is bounded
// only by middleware.Timeout(30s) (internal/httpx/router.go). Measured two ways:
// holding that person's exact lock key from outside for 3 s left last_ctr at 701
// with zero rows for the whole 3 s (the tap completed 3.06 s after the POST); and
// self-contained, 50 simultaneous NFC POSTs by one person produced a worst case of
// 1.24 s. The loss shape is unchanged and still not silent — what changed is how
// long the gap can last, and pretending otherwise is the fourth absolute sentence
// this file has had measured out from under it.
func (s *Service) Record(ctx context.Context, req Request) (Result, error) {
	if err := req.validate(); err != nil {
		return Result{}, err
	}
	now := s.clock()
	occurredAt, fromClient := now, false
	if req.OccurredAt != nil {
		occurredAt, fromClient = req.OccurredAt.UTC(), true
	}

	// --- 1. Re-resolve the tag (context-less, ADR 0002 item 7) ----------------
	//
	// A LIVE QR TAP RESOLVES ITS SCREEN INSTEAD (M16-21): there is no plaque, so tagRow
	// stays the zero value -- no uid, no tenant -- and every step below that reads it
	// takes the screen's branch on the channel (advance never runs: it is NFC-only).
	if req.Channel == tap.ChannelQRLive {
		return s.recordLive(ctx, req, now, occurredAt, fromClient)
	}
	tagRow, err := s.data.GetTagByUID(ctx, req.TagUID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// NOT SWALLOWED (the M2 hand-off). A signed context names a uid that no
			// longer resolves, which cannot happen by accident: the context was
			// minted by this server after the tag DID resolve. There is no tag and
			// no location, so there is nothing to attribute an attendance record to
			// — but there IS a tenant (the session's), so unlike the anonymous case
			// internal/sun describes, the attempt can and does leave a trail.
			s.log.WarnContext(ctx, "checkin: signed context names a tag that no longer resolves",
				"tag_uid", req.TagUID, "employee_id", req.EmployeeID, "tenant_id", req.SessionTenantID)
			s.record(ctx, audit.Event{
				TenantID: req.SessionTenantID,
				Action:   ActionTapUnknownTag,
				Target:   req.TagUID,
				Detail:   unknownTagDetail{Channel: string(req.Channel)},
			})
			return Result{}, ErrUnknownTag
		}
		return Result{}, fmt.Errorf("checkin: resolve tag: %w", err)
	}
	if req.TagTenantID != uuid.Nil && req.TagTenantID != tagRow.TenantID {
		// The page said one owner and the database now says another. A tag does not
		// change hands today (no query moves one), so this is either a stale
		// context or something worse — either way the FRESH resolve is what decides
		// below, because it is the current truth and it is the value the isolation
		// guardrail must judge. Recorded as an anomaly rather than a refusal: a
		// refusal here would drop the tap, and §4.6 does not trade a record for an
		// oddity we can log.
		s.log.ErrorContext(ctx, "checkin: the tag changed tenant between the page and the tap",
			"tag_uid", req.TagUID, "context_tenant_id", req.TagTenantID, "resolved_tenant_id", tagRow.TenantID)
	}

	s.hooks.call(s.hooks.afterResolve, ctx)

	// --- 2. §4.4: the atomic advance -----------------------------------------
	adv, err := s.advance(ctx, req, tagRow)
	if err != nil {
		return Result{}, err
	}
	s.hooks.call(s.hooks.afterAdvance, ctx)

	// --- 3. THE SERIALISED SECTION: lock, gather, decide, write --------------
	//
	// 🔴 ONE TRANSACTION, AND THE LOCK IS ITS FIRST STATEMENT (ADR 0006, layer 4).
	// The debounce is a READ-THEN-DECIDE, and it used to lose the same way §4.4
	// says a counter check loses: gather and write were separate transactions, so
	// N simultaneous requests all read BEFORE any of them had written, every one
	// saw the same old predecessor, and not one of them was a duplicate. Measured,
	// -race, one employee: 50 simultaneous POSTs -> 51 counted rows, ZERO ignored,
	// in 0.41 s; TWO simultaneous POSTs were already enough.
	//
	// pg_advisory_xact_lock is TRANSACTION-SCOPED, so COMMIT or ROLLBACK releases
	// it and no error path can leak it. The key is derived from (tenant, employee),
	// so different people do not wait on EACH OTHER'S LOCK (measured: 30 people at
	// once, zero non-200s, every one counted, no slower than before the lock).
	//
	// 🔴 BUT THE LOCK DOES COST UNRELATED PEOPLE, and an earlier version of this
	// comment claimed the opposite ("no new denial-of-service surface is
	// attributable to the lock"). That was measured and it is FALSE. A waiter holds
	// its pool connection while it waits, so a flood aimed at ONE key parks
	// connections that do nothing: sampled pg_stat_activity showed up to 15 of the
	// 16 pooled connections in wait_event='advisory', against 0 for the same row
	// volume spread over separate keys. Other tenants' requests then queue at
	// pool.Begin. A clean A/B (flood 150, victim measured as a SINGLE shot at a
	// fixed 200 ms offset, fresh session each round, warmed tenant, 3 rounds):
	//
	//	one key       flood 1.91/1.38/1.45 s   uninvolved third party 1.60/1.05/1.14 s
	//	separate keys flood 0.372/0.370/0.370  uninvolved third party 0.178/0.178/0.176
	//
	// i.e. an unrelated person's single tap gets 6-9x slower. The ceilings are the
	// ByAddress budget (3000/10min) and middleware.Timeout(30s); no record is lost
	// in either arm (§4.6 holds).
	//
	// ⚠️ MEASURE IT THIS WAY OR NOT AT ALL. The earlier "no difference" reading was
	// an artefact: driving a one-key flood from a SINGLE session makes most requests
	// hit the BySession 300/10min limit and return 429 without ever touching the
	// lock (reproduced: a 200-request one-key flood finished in 40 ms, all rate
	// limited). Measuring the victim in a loop also pushes worst-of-N onto the slow
	// arm. One shot, fresh session, distinct sessions for the flood.
	//
	// A KEY COLLISION (two different people hashing to one 64-bit key) serialises
	// them. It cannot mix their data — every statement inside still carries its own
	// tenant_id filter and runs under RLS — but THE WAIT IS NOT MILLISECONDS. The
	// loser pays for the REMAINDER OF THE WHOLE LOCKED SECTION: measured, a session
	// holding the key for 2 s made a colliding session that arrived 0.4 s later
	// wait 1778.890 ms, and the third-party figures nine lines above
	// (1.60/1.05/1.14 s) are exactly the position a collided person sits in
	// permanently. Ceiling: middleware.Timeout(30s).
	//
	// (An earlier version of this line said "costs one of them milliseconds" — the
	// SIXTH absolute sentence this change had measured out from under it, and the
	// twin of one the sibling query file retracts by name.)
	//
	// WHAT IS DELIBERATELY OUTSIDE IT: the policy set is resolved ABOVE, because
	// materialising a tenant's baseline opens its own transaction and doing that
	// while holding a lock would nest two pool connections; the atomic counter
	// advance stays in step 2, in the TAG tenant's own context, exactly where §4.4
	// and the M5-05 audit put it. NOTHING inside the locked section does HTTP or
	// any other network work — tap.Decide is pure, and the only I/O is this
	// tenant's own reads and one INSERT.
	set := s.policies.forTenant(ctx, req.SessionTenantID)

	var (
		facts tapFacts
		dec   tap.Decision
		id    uuid.UUID
	)
	err = s.data.WithTenant(ctx, req.SessionTenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := store.New(tx).LockEmployeeForTap(ctx, store.LockEmployeeForTapParams{
			TenantID: req.SessionTenantID, EmployeeID: req.EmployeeID,
		}); e != nil {
			return fmt.Errorf("lock employee: %w", e)
		}

		// A PEER'S PLAQUE (M11 API-1b, ADR 0027 §5): its venue's evidence, shift and
		// brand come from holding_tap_site -- strict, in this locked transaction, on
		// the session's context -- and SameHolding from K-29's one source.
		site, sameHolding, err := s.peerSite(ctx, tx, req, tagRow, adv)
		if err != nil {
			return err
		}
		facts, err = s.gatherWith(ctx, tx, req, tappedWall(tagRow.LocationID), site, occurredAt, now)
		if err != nil {
			return err
		}
		facts.sameHolding = sameHolding
		// The plaque's status the decision reads: the holding advance's (taken at its
		// lock), else the strict site read's, else the resolver's.
		status := tagRow.Status
		switch {
		case adv.status != "":
			status = adv.status
		case site != nil:
			status = site.TagStatus
		}

		// --- 4. Decide (one pure call, no rules here) ------------------------
		in := tap.Input{
			Now:                  now,
			OccurredAt:           occurredAt,
			OccurredAtFromClient: fromClient,
			PageIssuedAt:         req.PageIssuedAt,
			Channel:              req.Channel,
			// The same value transactions.client records, so the policy context and
			// the column cannot disagree (clientColumn: nil on manual and on anything
			// outside tap.Clients).
			Client:       inputClient(req.Channel, req.Client),
			MockLocation: req.MockLocation,
			SUN:          tap.SUNResult{Valid: adv.sunValid, CtrGap: int(adv.gap)},
			Tag: &tap.Tag{
				Status:   tap.TagStatus(status),
				Location: tappedWall(tagRow.LocationID),
			},
			Employee:                    facts.employee,
			TagTenantID:                 &tagRow.TenantID,
			SessionTenantID:             &req.SessionTenantID,
			SameHolding:                 facts.sameHolding,
			SourceIP:                    req.SourceIP,
			LocationIPs:                 facts.locationIPs,
			GPS:                         req.GPS,
			LocationGPS:                 facts.locationGPS,
			GPSRadiusM:                  s.gpsRadiusM,
			LastForPerson:               facts.lastForPerson,
			SecondsSinceLastRecordedTap: facts.secondsSinceLastRecordedTap,
			LastOpenIn:                  facts.lastOpenIn,
			DayCutoff:                   facts.dayCutoff,
			Shift:                       facts.shift,
			Debounce:                    s.debounce,
			PolicySet:                   set,
		}
		// THE PERSON'S CHOICE, ONLY WHILE THE SWITCH IS ON (ADR 0032 §B.5, F-1). The gate
		// is not a second check of TAPPA_BUSINESS_DAY_FROM: facts.dayCutoff IS the one
		// gate's output (tap.SwitchedDayCutoff in gatherWith, on the server's clock), nil
		// while the switch is off or before its instant. The engine drops a request
		// without a business day too (resolveDirection: S nil), which also covers a cutoff
		// whose zone cannot be resolved; this line keeps the off-switch request from
		// reaching the engine at all, as tap.Input.RequestedDirection asks of its caller.
		// It is here, under the lock, so D and the choice are judged on the same facts.
		if facts.dayCutoff != nil {
			in.RequestedDirection = req.RequestedDirection
		}
		// M17-47 (ADR 0054 D6): the employer's week lock, for the engine's one step after the verdict -- under the
		// person lock, in a savepoint (weekfacts.go).
		in.WeekLock = s.weekFacts(ctx, tx, req.SessionTenantID, req.EmployeeID, occurredAt)
		dec = tap.Decide(in)

		// --- 5. Apply the decision -------------------------------------------
		if dec.Redirect != tap.RedirectNone {
			// The ONLY path that writes nothing (§4.6's single exception). The
			// transaction still commits — it wrote nothing to commit.
			return nil
		}
		s.hooks.call(s.hooks.beforeWrite, ctx)
		id, err = s.write(ctx, tx, req, tagRow, facts, dec, occurredAt)
		return err
	})
	if err != nil {
		// NEVER SWALLOWED (§7). The caller answers "try again" and the person taps
		// again; what must not happen is a screen that says "done" over a record
		// that does not exist.
		return Result{}, err
	}

	return s.conclude(ctx, req, concluded{
		dec: dec, id: id, facts: facts, occurredAt: occurredAt,
		wallTenant: tagRow.TenantID, ctrGap: adv.gap, tagUID: tagRow.UID,
	}), nil
}

// concluded is what a decided tap hands its conclusion: the decision, the record it
// wrote (uuid.Nil for none), the facts it was decided on, and the three plaque values the
// trail and the log name -- the wall's tenant, the counter gap and the uid (a live QR
// tap passes the screen's tenant, no gap and no uid).
type concluded struct {
	dec        tap.Decision
	id         uuid.UUID
	facts      tapFacts
	occurredAt time.Time
	wallTenant uuid.UUID
	ctrGap     int32
	tagUID     string
}

// conclude is everything after the record's transaction: the K-19 notice, the redirect's
// outcome, the security alert's trail row and log line, the one decision line, and the
// Result. It is shared by the plaque path and the live QR path (M16-21), so a live QR tap
// is concluded by the same lines in the same order -- evidence before message.
func (s *Service) conclude(ctx context.Context, req Request, c concluded) Result {
	dec, id, facts, occurredAt := c.dec, c.id, c.facts, c.occurredAt
	if id != uuid.Nil {
		// K-19: the record (and its feed event and delivery rows, written by the triggers in the same
		// transaction) is committed; the tenants it concerns have work.
		s.noticeWork(req.SessionTenantID, facts.site)
	}

	if dec.Redirect != tap.RedirectNone {
		// Which of the two redirects it is comes from the deciding sid, because
		// Decide maps both to RedirectActivation.
		out := Result{
			Outcome: OutcomeActivation, Decision: dec,
			OccurredAt: occurredAt, Timezone: facts.timezone,
			BusinessType: facts.businessType,
		}
		if dec.MatchedSid == sidTenantMismatch {
			out.Outcome = OutcomeForeignTenant
			s.log.WarnContext(ctx, "checkin: a session tapped another organisation's plaque; no record written",
				"tag_uid", req.TagUID, "display_id", req.DisplayID, "employee_id", req.EmployeeID,
				"session_tenant_id", req.SessionTenantID, "tag_tenant_id", c.wallTenant)
		}
		return out
	}

	if dec.Security {
		// §5 row 4: the attempt is rejected, RECORDED, and raised. The audit row
		// comes after the transaction row on purpose — the trail refers to a record
		// that exists.
		//
		// 🔴 AND IT IS NOW ALSO SAID OUT LOUD (M8-03). Until this line the ONLY place
		// a tap on a deactivated account left a mark an operator could see was a row
		// in audit_log — a table with no alerting attached to it, read by opening the
		// panel and looking. §5 row 4 calls this a "güvenlik uyarısı"; an entry
		// nobody is told about is not one. The audit row still carries the evidence;
		// this carries the notification.
		// 🔴 THE AUDIT ROW IS WRITTEN FIRST AND THE NOTIFICATION SECOND — the order
		// was the other way round for one round and it contradicted the sentence
		// two lines above (M8-03 round 4). The audit row is the EVIDENCE (§4.6) and
		// the log line is the notification about it; a panic between them must cost
		// the notification, never the record. With the shipped logger the hazard is
		// UNREACHABLE — slog does not panic on a write error — so this is hardening
		// rather than a live defect, and it is done because a slog.Handler CAN panic
		// (internal/httpx/requestlog.go had to contain exactly that, measured) and
		// this call, unlike that one, sits inside no recovery of its own.
		s.record(ctx, audit.Event{
			TenantID: req.SessionTenantID,
			Action:   ActionTapSecurityAlert,
			Target:   id.String(),
			Detail: securityAlertDetail{
				Sid:      dec.MatchedSid,
				Verdict:  string(dec.Verdict),
				Employee: req.EmployeeID.String(),
				TagUID:   req.TagUID,
			},
		})
		s.log.WarnContext(ctx, EventTapSecurityAlert,
			LogMatchedSid, dec.MatchedSid,
			LogVerdict, string(dec.Verdict),
			LogTenantID, req.SessionTenantID.String(),
			LogEmployeeID, req.EmployeeID.String(),
			LogTagUID, req.TagUID,
		)
	}

	// 🔴 ONE STRUCTURED RECORD PER DECIDED TAP (M8-03). Three of the six M8-03 alert
	// signals are computed from this ONE line (reject rate, flag queue, ctr gap); the
	// security signal comes from the EventTapSecurityAlert record above, the 5xx one
	// from httpx.EventHTTPRequest and the readiness one from
	// handler.EventReadinessLost — the alert rules and their thresholds are in
	// deploy/README.md, keyed on the constant names below.
	//
	// 🔴 IT COMES AFTER THE SECURITY BLOCK, AND THAT IS THE SAME RULE THE BLOCK
	// ABOVE STATES ABOUT ITSELF (M8-03 round 5). It used to run FIRST, which meant
	// a slog.Handler raising here cost the audit_log row entirely — by exactly the
	// mechanism the comment above already concedes ("a slog.Handler CAN panic"), two
	// statements away. Measured on the seeded end-to-end harness with a writer that
	// raises on this record: rows for tap_security_alert went 530 -> 530 before the
	// move and 530 -> 531 after it.
	//
	// The ATTENDANCE record was never at risk: db.WithTenant has already committed
	// the transaction by the time any of this runs, so what the order protects is the
	// security event's evidence, not the timesheet. Saying otherwise would overstate
	// it. Moving beats wrapping this call in a recover(): a recover adds a path that
	// swallows a panic the process should probably die on, and it would have to be
	// repeated at every log site, whereas ordering states one rule — everything that
	// writes EVIDENCE runs before anything that only writes a MESSAGE.
	// Pinned by TestSecurityAlert_TheDecisionLineComesAfterTheEvidence (structure)
	// and handler.TestSeedDB_APanickingLoggerCannotCostTheSecurityAuditRow (running).
	//
	// 🔴 IT WRITES NOTHING. The §4.6 trap in "make a signal observable" is to reach
	// for a row: `transactions` takes no UPDATE and no DELETE and `audit_log` is a
	// legal trail, so a counter maintained for a dashboard would be permanent
	// evidence that a dashboard invented. A log line is enough and is the only thing
	// this does.
	//
	// §4.7, ON EVERY FIELD: verdict/sid/layer/trust/channel are enums and integers;
	// ctr_gap is a COUNT of skipped reads, never the counter and never the CMAC; the
	// two ids are uuids. There is no coordinate here — the GPS the decision used
	// reached tap.Decide as a DISTANCE and the coordinate itself goes only to the
	// gps_lat/gps_lng columns (insertParams says the same thing about the same
	// values). geo.Point.LogValue would redact one if it ever arrived anyway.
	s.log.Log(ctx, decisionLevel(dec.Verdict), EventTapDecision,
		LogVerdict, string(dec.Verdict),
		LogChannel, string(req.Channel),
		LogMatchedSid, dec.MatchedSid,
		LogPolicyLayer, string(dec.Layer),
		LogTrust, dec.Trust,
		LogCtrGap, int(c.ctrGap),
		LogPractice, dec.Practice,
		LogTenantID, req.SessionTenantID.String(),
		LogEmployeeID, req.EmployeeID.String(),
	)

	return Result{
		Outcome:         OutcomeRecorded,
		Decision:        dec,
		TransactionID:   id,
		OccurredAt:      occurredAt,
		LocationName:    facts.locationName,
		Timezone:        facts.timezone,
		DirectionSource: directionSourceColumn(req.Channel, dec),
		BusinessType:    facts.businessType,
		SiteLogo:        siteLogoOf(facts.site, c.tagUID),
	}
}

// recordLive is Record for a LIVE QR tap (M16-21, ADR 0045 §2.5): resolve the screen,
// then the same serialised section -- lock, gather, decide, write -- and the same
// conclusion. What differs is only what stands where the plaque stood:
//
//	the plaque row            the SCREEN row, re-resolved from the context's screen id
//	                          (resolve_live_qr_display_by_id: tenant, venue, removal, the
//	                          venue's state) -- a screen removed between the page and the
//	                          press is §5 row 1's twin and is decided on the state of NOW;
//	the counter advance       none: a screen has no counter. The token's window and its
//	                          verification came in the signed context (GET /q opened it);
//	                          the brake is the per-person debounce, which spans channels;
//	the peer read             holding_site_locations (holdingQuerier.SiteLocations): the
//	                          screen's venue is one of a PEER's -> SameHolding, and Q43 (b)
//	                          refuses the tap with the site named; not a peer -> the
//	                          tenant-mismatch redirect, nothing written;
//	the record's wall         location_id = the screen's venue (own tenant), or the site
//	                          columns with site_tag_uid NULL (00112's third arm); tag_uid
//	                          and ctr NULL; sun_valid false (M16-19's hand-off).
//
// A token that did not verify, or whose screen this database does not hold, is decided
// with NO screen: sys:live-qr-unverified rejects it and the record is written at the
// session's tenant with no venue (Q39 (a): a reject, recorded for the identified person).
func (s *Service) recordLive(ctx context.Context, req Request, now, occurredAt time.Time, fromClient bool) (Result, error) {
	screen, verified, err := s.resolveScreen(ctx, req)
	if err != nil {
		return Result{}, err
	}
	var wallTenant uuid.UUID
	if screen != nil {
		wallTenant = screen.TenantID
		if req.TagTenantID != uuid.Nil && req.TagTenantID != screen.TenantID {
			// Record's own anomaly line, for the screen: a screen does not change hands.
			s.log.ErrorContext(ctx, "checkin: the live QR screen changed tenant between the page and the tap",
				"display_id", req.DisplayID, "context_tenant_id", req.TagTenantID, "resolved_tenant_id", screen.TenantID)
		}
	}
	s.hooks.call(s.hooks.afterResolve, ctx)

	set := s.policies.forTenant(ctx, req.SessionTenantID)
	var (
		facts tapFacts
		dec   tap.Decision
		id    uuid.UUID
	)
	err = s.data.WithTenant(ctx, req.SessionTenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := store.New(tx).LockEmployeeForTap(ctx, store.LockEmployeeForTapParams{
			TenantID: req.SessionTenantID, EmployeeID: req.EmployeeID,
		}); e != nil {
			return fmt.Errorf("lock employee: %w", e)
		}
		sameHolding, err := s.livePeer(ctx, tx, req, screen)
		if err != nil {
			return err
		}
		// The screen's venue is gathered like a plaque's wall, in the SESSION's tenant: the
		// employer's own venue resolves and its evidence decides; a peer's venue does not
		// resolve here (no row in this tenant) and needs none -- the tap is refused.
		wall := uuid.Nil
		if screen != nil {
			wall = screen.LocationID
		}
		facts, err = s.gatherWith(ctx, tx, req, wall, nil, occurredAt, now)
		if err != nil {
			return err
		}
		facts.sameHolding = sameHolding
		facts.screen = screen

		in := tap.Input{
			Now:                         now,
			OccurredAt:                  occurredAt,
			OccurredAtFromClient:        fromClient,
			PageIssuedAt:                req.PageIssuedAt,
			Channel:                     tap.ChannelQRLive,
			Client:                      inputClient(tap.ChannelQRLive, req.Client),
			MockLocation:                req.MockLocation,
			Token:                       &tap.LiveQRToken{Verified: verified, ExpiresAt: req.TokenExpiresAt},
			Employee:                    facts.employee,
			SessionTenantID:             &req.SessionTenantID,
			SameHolding:                 facts.sameHolding,
			SourceIP:                    req.SourceIP,
			LocationIPs:                 facts.locationIPs,
			GPS:                         req.GPS,
			LocationGPS:                 facts.locationGPS,
			GPSRadiusM:                  s.gpsRadiusM,
			LastForPerson:               facts.lastForPerson,
			SecondsSinceLastRecordedTap: facts.secondsSinceLastRecordedTap,
			LastOpenIn:                  facts.lastOpenIn,
			DayCutoff:                   facts.dayCutoff,
			Shift:                       facts.shift,
			Debounce:                    s.debounce,
			PolicySet:                   set,
		}
		if screen != nil {
			in.Screen = &tap.Screen{Status: screenStatus(*screen), Location: screen.LocationID}
			in.TagTenantID = &screen.TenantID
		}
		if facts.dayCutoff != nil {
			in.RequestedDirection = req.RequestedDirection
		}
		// M17-47 (ADR 0054 D6): the employer's week lock, for the engine's one step after the verdict -- under the
		// person lock, in a savepoint (weekfacts.go).
		in.WeekLock = s.weekFacts(ctx, tx, req.SessionTenantID, req.EmployeeID, occurredAt)
		dec = tap.Decide(in)
		if dec.Redirect != tap.RedirectNone {
			return nil
		}
		s.hooks.call(s.hooks.beforeWrite, ctx)
		id, err = s.write(ctx, tx, req, db.ResolvedTag{}, facts, dec, occurredAt)
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return s.conclude(ctx, req, concluded{
		dec: dec, id: id, facts: facts, occurredAt: occurredAt, wallTenant: wallTenant,
	}), nil
}

// resolveScreen re-resolves the screen a verified live QR context names, context-less
// (resolve_live_qr_display_by_id -- the plaque resolver's twin). It answers the screen
// and whether the token stays verified: a context whose token did not verify names no
// screen and is not looked up; a screen this database does not hold is NOT an error --
// the tap is decided unverified and RECORDED (§4.6), where the plaque path's unknown uid
// has no tenant to record against and this one has the session's. Only an infrastructure
// failure is an error.
func (s *Service) resolveScreen(ctx context.Context, req Request) (*db.ResolvedLiveQRDisplay, bool, error) {
	if !req.TokenVerified {
		return nil, false, nil
	}
	row, err := s.data.GetLiveQRDisplayByID(ctx, req.DisplayID)
	switch {
	case err == nil:
		return &row, true, nil
	case errors.Is(err, pgx.ErrNoRows):
		// A signed token naming a screen we do not hold: GET /q found it a moment ago, and
		// a screen row is never deleted, so this is a restore, another deployment's key,
		// or worse. Decided unverified -- a recorded reject -- and said.
		s.log.WarnContext(ctx, "checkin: a verified live QR context names a screen that no longer resolves",
			"display_id", req.DisplayID, "employee_id", req.EmployeeID, "tenant_id", req.SessionTenantID)
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("checkin: resolve live QR screen: %w", err)
	}
}

// screenStatus is a resolved screen's state for the decision: removed beats a switched-off
// venue (both refuse; the record names the more specific one).
func screenStatus(d db.ResolvedLiveQRDisplay) tap.ScreenStatus {
	switch {
	case d.RevokedAt != nil:
		return tap.ScreenRevoked
	case !d.LocationActive:
		return tap.ScreenLocationInactive
	default:
		return tap.ScreenActive
	}
}

// livePeer is K-29's SameHolding for a live QR screen of ANOTHER tenant, on the session's
// locked transaction: true when the screen's venue is one holding_site_locations lists
// for that tenant (a live, strict membership). For the session's own screen, and for no
// screen, it asks nothing.
func (s *Service) livePeer(ctx context.Context, tx pgx.Tx, req Request, screen *db.ResolvedLiveQRDisplay) (bool, error) {
	if screen == nil || screen.TenantID == req.SessionTenantID {
		return false, nil
	}
	if s.holding == nil {
		return false, errors.New("checkin: no holding querier wired")
	}
	venues, err := s.holding(tx).SiteLocations(ctx)
	if err != nil {
		return false, fmt.Errorf("checkin: read a peer's venues: %w", err)
	}
	v, ok := venues[screen.LocationID]
	return ok && v.SiteTenantID == screen.TenantID, nil
}

// peerSite is K-29's "SameHolding" and the site's row for a plaque of ANOTHER tenant
// (ADR 0027 §5), on the session tenant's locked transaction:
//
//	the holding advance ran         SameHolding is its answer (advanced, replay,
//	                                peer_inactive -> peers; not_peer -> not), and the
//	                                site is read for its evidence -- unless not_peer,
//	                                when no read of a plaque that is not ours is made;
//	it did not (QR, a CMAC that did  SameHolding is the strict holding_tap_site read:
//	not verify, a dead plaque)       a row -> peers, none -> not.
//
// An advanced tap whose read then finds nothing -- the membership ended between the
// advance and here -- stays a peer's tap with NO site evidence: decided (to flag, there
// being no evidence) and written, the gate's tolerant arm accepting it (K-29: "hata
// değil"). For the session's own plaque this returns (nil, false, nil).
func (s *Service) peerSite(ctx context.Context, tx pgx.Tx, req Request, tagRow db.ResolvedTag, adv advanceResult) (*db.HoldingSite, bool, error) {
	if tagRow.TenantID == req.SessionTenantID {
		return nil, false, nil
	}
	if adv.peer != nil && !*adv.peer {
		return nil, false, nil
	}
	if s.holding == nil {
		return nil, false, errors.New("checkin: no holding querier wired")
	}
	site, ok, err := s.holding(tx).TapSite(ctx, tagRow.UID)
	if err != nil {
		return nil, false, fmt.Errorf("checkin: read a peer's plaque: %w", err)
	}
	var out *db.HoldingSite
	if ok {
		out = &site
	}
	if adv.peer != nil {
		return out, *adv.peer, nil
	}
	return out, ok, nil
}

// siteLogoOf is the site's logo for the confirmation screen, or nil. holding_tap_site
// gives the four logo fields together or not at all (only for a business VIES verified).
func siteLogoOf(site *db.HoldingSite, uid string) *SiteLogo {
	if site == nil || site.LogoSHA256 == nil || site.LogoWidth == nil || site.LogoHeight == nil {
		return nil
	}
	l := &SiteLogo{SHA256: *site.LogoSHA256, Width: int(*site.LogoWidth), Height: int(*site.LogoHeight), TagUID: uid}
	if site.BusinessName != nil {
		l.BusinessName = *site.BusinessName
	}
	return l
}

// sidTenantMismatch is the guardrail whose redirect is NOT an activation
// redirect. It is written here rather than exported from internal/policy because
// this is a presentation distinction (which page to serve), not a policy one.
const sidTenantMismatch = "sys:tenant-mismatch"

// validate rejects a request its caller built wrong. These are programming
// errors at the handler boundary, not things a person tapping can cause (§7:
// external input is validated at the boundary, the domain sees valid data).
func (r Request) validate() error {
	switch {
	case r.SessionTenantID == uuid.Nil:
		// 🔴 THIS IS WHAT KEEPS sys:tenant-mismatch ALIVE. tap.Decide falls back to
		// a value-less presence marker when no session tenant is supplied, and on
		// that branch the isolation guardrail is inert. Refusing the request makes
		// the fallback unreachable from production rather than merely unlikely.
		return fmt.Errorf("%w: session tenant is required", ErrInvalidRequest)
	case r.EmployeeID == uuid.Nil:
		return fmt.Errorf("%w: employee is required", ErrInvalidRequest)
	case r.Channel == tap.ChannelManual && (r.EnteredBy == nil || *r.EnteredBy == uuid.Nil):
		return ErrEnteredByRequired
	case r.Channel == tap.ChannelQRLive:
		// A LIVE QR TAP NAMES A SCREEN, NOT A PLAQUE (M16-21). This line used to be
		// "every non-manual tap needs a tag", which refused every plaqueless live QR
		// request with ErrInvalidRequest -- a 500 and no record (§4.6; the M16-19
		// inventory's first Go row). The rule is now per channel: a live QR request
		// carries no plaque at all, and a verified token names its screen.
		if r.TagUID != "" {
			return fmt.Errorf("%w: a live QR tap names no plaque", ErrInvalidRequest)
		}
		if r.TokenVerified && r.DisplayID == uuid.Nil {
			return fmt.Errorf("%w: a verified live QR code names its screen", ErrInvalidRequest)
		}
		// 🔴 AND ITS EXPIRY (the M16-21 security review, R8). tap.Decide writes
		// tap:tokenOverdueSeconds only for a verified code WITH an expiry, and
		// sys:live-qr-expired never matches a missing key -- so a caller that verified the
		// code and forgot to carry its window would have every old photograph decided as a
		// fresh scan (`ok` with an IP). GET /q's context cannot say verified without an
		// expiry (parseLive refuses it); this closes the same door for any other caller
		// (M16-22's app path) rather than trusting it to remember.
		if r.TokenVerified && r.TokenExpiresAt.IsZero() {
			return fmt.Errorf("%w: a verified live QR code carries its expiry", ErrInvalidRequest)
		}
	case r.Channel != tap.ChannelManual && r.TagUID == "":
		return fmt.Errorf("%w: a tap needs a tag", ErrInvalidRequest)
	}
	return nil
}

// advance runs §4.4's replay guard and returns the SUN verdict.
//
// THE CONDITIONS ARE THE SAME THREE sun.Verify APPLIES, in the same order, and
// each removes a way to move a counter that must not move:
//
//	channel != nfc      a QR tap has no counter to advance, and a manual record
//	                    has no chip at all.
//	!CMACVerified       advancing on an unverified MAC is the §4.4 denial of
//	                    service: push last_ctr past the chip's real value with
//	                    rubbish and every genuine tap afterwards is a replay.
//	status != active    a retired or lost plaque is §5 row 1 and never reaches
//	                    cryptography or the counter (sun.Verify short-circuits at
//	                    the same point).
//
// A REPLAY IS NOT AN ERROR. ErrReplay means the counter did not advance — the
// tap is SUN-invalid and lands on §5 row 2 as a recorded reject. Only an
// infrastructure failure is returned as an error, because only that leaves us
// unable to say whether the counter moved.
//
// A PEER'S PLAQUE (M11 API-1b, ADR 0027 §5) goes to advanceAtAPeer instead -- the
// three conditions above hold for it unchanged.
func (s *Service) advance(ctx context.Context, req Request, tagRow db.ResolvedTag) (advanceResult, error) {
	if req.Channel != tap.ChannelNFC || !req.CMACVerified || tagRow.Status != string(tap.TagActive) {
		return advanceResult{}, nil
	}
	// 🔴 THE FOURTH CONDITION, ADDED AFTER AN AUDIT MEASURED THE THIRD ONE MISSING
	// IT: a session belonging to ANOTHER organisation must not move this tag's
	// counter. Measured before the fix — a tenant-B session tapping a tenant-A
	// plaque left A's last_ctr at 901 (from 900) with ZERO transactions and ZERO
	// audit rows in EITHER tenant, because the advance ran first, inside
	// WithTenant(tagRow.TenantID), i.e. under the OTHER tenant's RLS context. One
	// tenant changing another's row with no trace on either side is a §4.5
	// failure regardless of how small the value is.
	//
	// THE CONCRETE HARM IS NARROW BUT REAL, and worth stating rather than waving
	// at: the counter can only move to a value the chip genuinely emitted (the
	// context is signed and the CMAC was verified), so this is not free
	// advancement — it costs a physical touch of that plaque. What it buys is
	// SPENDING a counter value out from under tenant A: their employee, holding
	// an already-open tap page for that same read, now posts and is told their
	// tap is a replay — a recorded reject in place of a good check-in.
	//
	// WHY THE CHECK IS HERE AND NOT A DECISION. This is not a verdict, it is
	// SCOPE: "do not write into a tenant this request does not belong to", the
	// same class of rule as "a dead plaque never reaches cryptography". The
	// VERDICT for a cross-tenant tap is still sys:tenant-mismatch's, decided by
	// the policy engine below, and this function does not short-circuit it —
	// Decide still runs, still redirects, and still produces no record.
	//
	// 🔴 SINCE M11 API-1b THE OTHER TENANT'S PLAQUE IS NOT LEFT ALONE OUTRIGHT: it is
	// handed to advanceAtAPeer, whose ONE statement moves the counter only if the
	// plaque's tenant is a PEER of the session's in one holding, asked in that same
	// statement (holding_advance_tag_counter). For every other tenant -- the case
	// this paragraph measured -- that statement changes nothing and answers
	// not_peer, and the decision redirects as before: no row, no foreign state moved
	// (TestHoldingTap_OutsiderSessionOnAPeerPlaqueIsRefusedAndCounterUnchanged).
	if tagRow.TenantID != req.SessionTenantID {
		return s.advanceAtAPeer(ctx, req, tagRow)
	}
	var gap int32
	err := s.data.WithTenant(ctx, tagRow.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		// ONE STATEMENT, and the comparison lives inside it. Nothing here reads
		// last_ctr into Go and compares it — that is the TOCTOU §4.4 forbids by
		// name, and it is why db.ResolvedTag.LastCtr is deliberately never touched
		// on this path even though it is sitting right there in tagRow.
		gap, e = sun.AdvanceCounter(ctx, s.advancer(tx), tagRow.TenantID, tagRow.UID, req.Ctr)
		return e
	})
	switch {
	case err == nil:
		return advanceResult{sunValid: true, gap: gap}, nil
	case errors.Is(err, sun.ErrReplay):
		return advanceResult{}, nil
	default:
		return advanceResult{}, fmt.Errorf("checkin: advance counter: %w", err)
	}
}

// advanceResult is what the advance established.
type advanceResult struct {
	// sunValid is the second half of SUN validity: the counter really moved.
	sunValid bool
	// gap is the reads skipped since the last advance -- the SAME number on both paths:
	// store.AdvanceTagCounter's `t.last_ctr - prev.old_ctr - 1` for the session's own plaque,
	// holding_advance_tag_counter's identical expression for a peer's (migration 00045, the
	// user's decision K-1i), so base:ctr-gap-review judges a holding tap as it judges any tap.
	gap int32
	// peer is K-29's answer when the HOLDING statement ran: true for advanced, replay
	// and peer_inactive -- the two tenants are peers -- false for not_peer; nil when it
	// did not run (the gather's strict holding_tap_site answers then).
	peer *bool
	// status is the plaque's status AT THE HOLDING STATEMENT'S LOCK, "" otherwise. The
	// decision takes it over the resolver's, which an ordinary read made earlier
	// (ADR 0027 §5: a plaque that turned lost during the advance is decided lost).
	status string
}

// advanceAtAPeer is §4.4's advance for a plaque of ANOTHER tenant (M11 API-1b, ADR 0027
// §5, K-29): holding_advance_tag_counter, in the SESSION's tenant context -- the
// function asks whether the plaque's tenant is a peer of app.tenant_id, strictly
// (left_at > clock_timestamp()), in the same statement that locks and moves the
// counter, so a non-peer's plaque is never touched. Its four outcomes:
//
//	advanced        the counter moved: SUN valid, a peer, and the reads skipped since the
//	                last advance (ctr_gap -- migration 00045, the user's decision K-1i), the
//	                same number store.AdvanceTagCounter gives for an own plaque.
//	replay          a peer's active plaque whose counter did not go up: SUN invalid
//	                (§5 row 2's recorded reject, with the site named).
//	peer_inactive   a peer's plaque not active at the lock: SUN invalid, and the status
//	                of NOW decides (§5 row 1's recorded reject -- not a 403).
//	not_peer        not a peer: nothing moved, and the decision redirects (no record).
//
// Like the single-tenant statement, the comparison is inside the statement and nothing
// here compares a counter in Go.
func (s *Service) advanceAtAPeer(ctx context.Context, req Request, tagRow db.ResolvedTag) (advanceResult, error) {
	var out db.HoldingAdvance
	err := s.data.WithTenant(ctx, req.SessionTenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		out, e = s.holding(tx).HoldingAdvanceTagCounter(ctx, tagRow.UID, req.Ctr)
		return e
	})
	if err != nil {
		return advanceResult{}, fmt.Errorf("checkin: advance a peer's counter: %w", err)
	}
	peer := out.Outcome != db.HoldingNotPeer
	return advanceResult{sunValid: out.Outcome == db.HoldingAdvanced, gap: out.CtrGap, peer: &peer, status: out.TagStatus}, nil
}

// tapFacts is everything the decision needs that lives in the tenant's own rows.
type tapFacts struct {
	employee    *tap.Employee
	locationIPs []netip.Prefix
	locationGPS *geo.Point
	// locationResolved says the tapped location was READABLE in this tenant. It is
	// its own flag rather than "locationName != ''" because a venue may legitimately
	// be named "" one day, and because what the write path needs to know is whether
	// the row exists — not whether it has a display name.
	locationResolved bool
	locationName     string
	timezone         string
	// businessType is carried for the RENDER layer only (Result.BusinessType).
	// It is deliberately not put into tap.Input.
	businessType string
	departmentID *uuid.UUID
	shift        *tap.Shift
	// shiftSource says which row shift came from (department or the tapped venue); it is
	// meaningful only while shift is non-nil and goes to transactions.shift_source with
	// it (00095, ADR 0042 — shiftColumns).
	shiftSource tap.ShiftSource
	// dayCutoff is the PERSON's resolved business-day cutoff in the employer's zone, or nil
	// while the business-day switch is off (tap.SwitchedDayCutoff, ADR 0032 §A.8).
	dayCutoff     *tap.DayCutoff
	lastForPerson *tap.Transaction
	lastOpenIn    *tap.Transaction
	// secondsSinceLastRecordedTap is how long ago this person's most recent nfc/qr
	// record was written, measured on the DATABASE clock — the one debounce leg no
	// caller can steer, and the one that survives lock contention (ADR 0006).
	secondsSinceLastRecordedTap *float64

	// site is a PEER's plaque, its venue and brand (holding_tap_site, M11 API-1b), or
	// nil -- the session's own plaque, or a peer's that the strict read no longer
	// returned. Its evidence is a server-side decision input only (K-39): never
	// logged, never rendered (db.HoldingSite redacts itself in both).
	site *db.HoldingSite
	// sameHolding is K-29's answer for a plaque of another tenant (peerSite), or for a
	// live QR screen of another tenant (livePeer).
	sameHolding bool
	// screen is the live QR screen the tap was made at (qr_live only, M16-21), nil for a
	// plaque tap and for a live QR token that did not verify. insertParams writes its
	// venue -- location_id, or the site columns for a peer's screen.
	screen *db.ResolvedLiveQRDisplay
}

// gather reads the tenant-scoped evidence in ONE transaction -- one tenant context -- but NOT one snapshot: the
// transaction is READ COMMITTED (db.WithTenant's plain Begin), so each statement takes its own snapshot (T35;
// ledger.Screen's note). A shift committed between reading the employee and reading the location is seen by the later
// read; no defect from that has been measured.
//
// IT RUNS IN THE SESSION'S TENANT, not the tag's. For an ordinary tap they are
// the same. For a plaque belonging to another organisation they are not, and then
// the location read returns NO ROW — so the decision is never made on another
// tenant's evidence, and the record (which is not written on that path anyway)
// could not cite another tenant's location even if it were. Refusing such a tap
// is sys:tenant-mismatch's job, not this function's.
//
// THE TAPPED LOCATION COMES FROM THE FRESH TAG ROW, not from the signed context,
// for the same reason the status does: a plaque can be re-mounted, and the venue
// a tap is judged against must be where the plaque is NOW.
// tappedWall flattens the plaque's nullable wall for the decision engine, and it
// is a NAMED FUNCTION rather than two inline dereferences on purpose.
//
// 🔴 THE POINTER STOPS HERE, AND WHY IT STOPS HERE IS THE WHOLE COMMENT.
// db.ResolvedTag.LocationID is a *uuid.UUID because the DRIVER cannot report a SQL
// NULL any other way: measured on pgx v5.10.0, `SELECT NULL::uuid` into a
// uuid.UUID gives err=nil and uuid.Nil, so a plaque sitting in its box arrived
// looking like one mounted at "location zero" (M6-06 phase B closed that at the
// scan boundary). tap.Tag.Location stays FLAT because the decision engine reads it
// for exactly two things — building the `location/<id>` policy resource and
// comparing the tapped venue with the employee's home venue — and BOTH are
// unreachable for a plaque with no wall: §5 row 1 denies every status but `active`,
// and tags_active_requires_location (00013) forbids an active plaque from lacking a
// location. So the flattening is total by construction rather than by hope.
//
// ⚠️ WHAT uuid.Nil THEN MEANS DOWNSTREAM, stated because it is the value this
// function deliberately produces: GetLocationForTap finds no row, locationResolved
// stays false, no IP range and no coordinate reach the decision, and the tap is
// RECORDED without a location_id (§4.6) rather than dropped or crashed. That is the
// same path a plaque belonging to another tenant already takes.
func tappedWall(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// gather is gatherWith on the session tenant's own plaque, deciding the switch by this
// service's clock.
func (s *Service) gather(ctx context.Context, tx pgx.Tx, req Request, tappedLocationID uuid.UUID, at time.Time) (tapFacts, error) {
	return s.gatherWith(ctx, tx, req, tappedLocationID, nil, at, s.clock())
}

// gatherWith is gather with a PEER's plaque (M11 API-1b, ADR 0027 §5): when site is set the
// tapped venue's evidence -- its ranges, its coordinate, its shift, its name -- is the
// site's, from holding_tap_site, and the session tenant's own location read is not made
// (the venue is not this tenant's; it would find nothing). Everything about the PERSON --
// the employee, the department shift, the last tap, the debounce, the last open check-in --
// is the employer's, read by the same queries as any tap: the record is the employer's
// (K-1a), the debounce and the direction chain span both tenants' plaques (ADR 0027 §7).
//
// at is the instant the tap is decided at -- Record's occurredAt: the declared occurred_at if
// the client sent one, the server's now otherwise (ADR 0032 §A.4). The open check-in is the
// one open AT that instant (GetLastOpenTransaction's @at), so it is passed rather than read
// from a clock here: a zero value would bound the query below every row and turn every tap
// into an `in`.
//
// now is the SERVER's clock reading the decision is made at (Record's now). It, and never at,
// decides whether the business-day switch is on (ADR 0032 §A.8, security lens F-2): at is the
// client's to declare, and a backdated declaration must not take the old rule.
func (s *Service) gatherWith(ctx context.Context, tx pgx.Tx, req Request, tappedLocationID uuid.UUID, site *db.HoldingSite, at, now time.Time) (tapFacts, error) {
	var f tapFacts
	f.site = site
	err := func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)

		emp, err := q.GetEmployeeForTap(ctx, store.GetEmployeeForTapParams{
			TenantID: req.SessionTenantID, EmployeeID: req.EmployeeID,
		})
		if err != nil {
			// A session resolved to an employee that this tenant cannot see is not a
			// tap outcome, it is a broken invariant (the session row carries a
			// same-tenant FK to the employee). Surfaced, never guessed at.
			return fmt.Errorf("load employee: %w", err)
		}
		f.employee = &tap.Employee{
			Status:     tap.EmployeeStatus(emp.Status),
			Location:   emp.LocationID, // nil for an API-managed employee with no home venue (K-14)
			Department: emp.DepartmentID,
		}
		if emp.ActivatedAt != nil {
			f.employee.ActivatedAt = *emp.ActivatedAt
		}
		f.departmentID = emp.DepartmentID
		f.timezone = emp.TenantTimezone
		f.businessType = emp.TenantBusinessType
		// THE PERSON'S BUSINESS DAY (ADR 0032 §A.2), read BEFORE the plaque's branch is chosen
		// below, because it is the same answer on every plaque: the hierarchy person >
		// department > PROFILE branch > business is resolved in GetEmployeeForTap, in the
		// SESSION tenant — on a peer's plaque that is the EMPLOYER's hierarchy and the
		// employer's zone, never the site's (the direction chain is the person's and the
		// employer's, ADR 0027 §7). site.Timezone is for the venue's SHIFT only. And never the
		// TAPPED branch's cutoff either: a chain that moves between branches would otherwise
		// meet a different boundary at every plaque.
		//
		// THE ZONE IS THE EMPLOYER'S (emp.TenantTimezone), and no test can tell it from the site's
		// today: K-36 keeps a holding's members on one zone, so a mutation reading site.Timezone here
		// stays green. The employer's zone is the rule (ADR 0032 §A.2), not an accident of K-36.
		//
		// DATED SINCE M17-28 (ADR 0052 K2): exception › the person's history › department › branch ›
		// business, each on its own dated history, and the branch and the department are the
		// person's UNIT ON THE DAY (employee_unit_assignments), not the profile (choice 4; Q100 (a)).
		// GetEmployeeForTap's effective_day_cutoff is the columns' mirror and is no longer read here.
		// The read is in this transaction (an error is this read's error, as GetEmployeeForTap's is),
		// the switch is still tap.SwitchedDayCutoff's at the server's now, and a day that does not
		// resolve is "no business day" (the engine's nil), never an invented 05:00.
		f.dayCutoff, err = dayread.Cutoff(ctx, q, req.SessionTenantID, req.EmployeeID, emp.TenantTimezone,
			s.businessDayFrom, now, at, dayread.Tap)
		if err != nil {
			return fmt.Errorf("load the business day: %w", err)
		}

		// The TAPPED location — the venue whose IP, GPS and shift this tap is
		// matched against (§5), never the employee's profile location.
		if site != nil {
			// A peer's venue (ADR 0027 §5): the evidence is holding_tap_site's. A
			// plaque on no wall carries none -- the refusal is still decided and
			// written (§4.6).
			if site.LocationID != nil {
				f.locationIPs = site.StaticIPs()
				f.locationName = site.LocationName
				f.locationGPS = point(site.GPS())
				zone := site.Timezone
				if zone == "" {
					zone = emp.TenantTimezone
				}
				f.shift = shiftOf(site.ShiftStart, site.ShiftEnd, site.Overnight, zone)
				f.shiftSource = tap.ShiftSourceLocation
			}
			return s.gatherPerson(ctx, q, req, emp, at, &f)
		}
		loc, err := q.GetLocationForTap(ctx, store.GetLocationForTapParams{
			TenantID: req.SessionTenantID, ID: tappedLocationID,
		})
		switch {
		case err == nil:
			f.locationResolved = true
			f.locationIPs = loc.StaticIps
			f.locationName = loc.Name
			f.locationGPS = point(loc.GpsLat, loc.GpsLng)
			f.shift = shiftOf(loc.ShiftStart, loc.ShiftEnd, loc.Overnight, emp.TenantTimezone)
			f.shiftSource = tap.ShiftSourceLocation
		case errors.Is(err, pgx.ErrNoRows):
			// Another tenant's plaque, or a location this tenant cannot see. No IP
			// range, no coordinate, no shift: there is no evidence to judge against,
			// which is the honest state. sys:tenant-mismatch decides what happens.
		default:
			return fmt.Errorf("load tapped location: %w", err)
		}
		return s.gatherPerson(ctx, q, req, emp, at, &f)
	}(ctx, tx)
	if err != nil {
		return tapFacts{}, fmt.Errorf("checkin: gather: %w", err)
	}
	return f, nil
}

// gatherPerson is the half of the gather that is about the PERSON, read in the session's
// tenant whatever plaque was tapped: the department shift (which beats the venue's), the
// last tap, the server-clock debounce leg and the last open check-in.
func (s *Service) gatherPerson(ctx context.Context, q *store.Queries, req Request, emp store.GetEmployeeForTapRow, at time.Time, f *tapFacts) error {
	// The department shift BEATS the location shift when there is one (§5, Q17).
	if emp.DepartmentID != nil {
		dept, err := q.GetDepartmentShift(ctx, store.GetDepartmentShiftParams{
			TenantID: req.SessionTenantID, ID: *emp.DepartmentID,
		})
		switch {
		case err == nil:
			if sh := shiftOf(dept.ShiftStart, dept.ShiftEnd, dept.Overnight, emp.TenantTimezone); sh != nil {
				f.shift = sh
				f.shiftSource = tap.ShiftSourceDepartment
			}
		case errors.Is(err, pgx.ErrNoRows):
			// No department row visible: keep the location shift.
		default:
			return fmt.Errorf("load department shift: %w", err)
		}
	}

	// The person's own history: the debounce basis and the direction basis.
	last, err := q.GetLastTransactionForEmployee(ctx, store.GetLastTransactionForEmployeeParams{
		TenantID: req.SessionTenantID, EmployeeID: &req.EmployeeID,
	})
	switch {
	case err == nil:
		f.lastForPerson = transaction(last)
	case errors.Is(err, pgx.ErrNoRows):
		// First tap ever: nil never debounces (§4.6 — the safe zero value).
	default:
		return fmt.Errorf("load last tap: %w", err)
	}

	// THE SERVER-CLOCK LEG OF THE DEBOUNCE (ADR 0006), and it is a SEPARATE
	// query on purpose. The row above is chosen by ORDER BY occurred_at — a
	// client-declarable column — so a caller can steer which record is treated
	// as the predecessor as well as how far away it claims to be. This one is
	// ordered by created_at over the nfc/qr channels, so neither its value nor
	// its selection is reachable from a POST body.
	// The window is the SAME one the guardrail applies, so bounding the query
	// cannot change a decision: anything at or beyond it would have lost the
	// min() anyway. It runs inside the advisory lock, so an unbounded sort over
	// a flooded person's whole history would be paid while holding a pool
	// connection (ADR 0006).
	since, err := q.SecondsSinceLastRecordedTap(ctx, store.SecondsSinceLastRecordedTapParams{
		TenantID: req.SessionTenantID, EmployeeID: &req.EmployeeID,
		WindowSeconds: s.debounce.Seconds(),
	})
	switch {
	case err == nil:
		f.secondsSinceLastRecordedTap = &since
	case errors.Is(err, pgx.ErrNoRows):
		// No recorded tap: nil never debounces (§4.6's safe zero value).
	default:
		return fmt.Errorf("load last recorded tap: %w", err)
	}

	open, err := q.GetLastOpenTransaction(ctx, store.GetLastOpenTransactionParams{
		TenantID: req.SessionTenantID, EmployeeID: &req.EmployeeID, At: at,
	})
	switch {
	case err == nil:
		// A PRACTICE record never holds the chain open (§5, M4-04): a training
		// tap must not make the next real tap a checkout.
		//
		// 🔴 THE QUERY DECIDES THIS NOW, AND UNTIL M5-11 IT DID NOT (ADR 0008).
		// GetLastOpenTransaction used to be practice-neutral and this branch was
		// the whole enforcement — but it only ever saw ONE row, so discarding a
		// practice row meant NOT LOOKING AT THE ONE BENEATH IT. A practice row
		// that merely sorted newest hid a real, still-open check-in: the next
		// tap became an `in`, the entry never closed, and nothing said so.
		// `AND NOT t.practice` moved the question to where the ordering is.
		//
		// The check below therefore CANNOT be false today, and it stays anyway —
		// but be precise about WHY, because the tempting reason is the wrong one.
		// It is NOT a safety net for "someday the predicate gets dropped": that
		// cannot happen quietly. MEASURED (M5-11, second round) — replacing the
		// predicate with `AND TRUE` turns THREE named tests red across two
		// packages: TestGatherDB_APracticeRowDoesNotHideAnOlderOpenCheckIn (two
		// subtests), TestSeedDB_APracticeRowNeverHidesAnOlderOpenCheckIn, and
		// TestSeedDB_ADayAtKFStJulians ("Ivan's 02:10 tap = in, want out").
		//
		// The real reason is the PACKAGE BOUNDARY CONTRACT: tap.Input.LastOpenIn
		// is documented as the last open NON-PRACTICE check-in, and this line is
		// what a caller does to make that documented sentence true — the engine
		// is a pure function that cannot verify its own inputs. Unreachable code
		// that is CORRECTLY LABELLED is safer than reachable code that is
		// mislabelled, and this whole ADR exists because of the second kind (see
		// resolveDirection's old "primary enforcement" comment). It is NOT what
		// pins the fix — TestGatherDB_APracticeRowDoesNotHideAnOlderOpenCheckIn
		// is, and deleting this branch alone leaves the suite green (measured).
		if !open.Practice {
			f.lastOpenIn = transaction(open)
		}
	case errors.Is(err, pgx.ErrNoRows):
		// No open check-in: this tap is an `in`.
	default:
		return fmt.Errorf("load open check-in: %w", err)
	}
	return nil
}

// write appends the record. ONE INSERT, no UPDATE, ever (§4.3).
//
// EVERY DECIDED TAP LANDS HERE — ok, flag, reject and ignored alike. §4.6 is not
// "record the good ones": a reject is the outcome the record matters MOST for,
// because it is the one somebody will dispute.
func (s *Service) write(ctx context.Context, tx pgx.Tx, req Request, tagRow db.ResolvedTag, f tapFacts, dec tap.Decision, occurredAt time.Time) (uuid.UUID, error) {
	params, err := s.insertParams(req, tagRow, f, dec, occurredAt)
	if err != nil {
		return uuid.Nil, err
	}
	row, err := s.insert(ctx, tx, params)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == siteGateConstraint {
			// ADR 0027 §6's named race (a strict row whose membership ended between the
			// decision and this INSERT): nothing written, "try again".
			return uuid.Nil, fmt.Errorf("%w: %w", ErrSiteMembershipEnded, err)
		}
		return uuid.Nil, fmt.Errorf("checkin: record tap: %w", err)
	}
	return row.ID, nil
}

// insert is the INSERT -- and for a row that names a site, the INSERT in a savepoint, made a
// SECOND time when the first ran out the site gate's lock wait (the security review's DÜŞÜK-1,
// ADR 0027 §13). holding_site_gate takes the two membership rows FOR SHARE with lock_timeout 2s;
// an operator's op_remove_holding_member that holds KM's row longer than that made the INSERT
// fail with 55P03, and that failure took the whole tap: a 500, and for an NFC tap whose counter
// had already advanced the record was lost -- the person's retry is decided not_peer, no row
// (§4.6).
//
// WHAT THE RETRY RESCUES, AND WHAT IT DOES NOT. A removal that commits inside the first 2 s never
// reaches it: the first attempt's gate reads the committed left_at and decides. The retry is for a
// removal that holds the row between 2 and 4 s -- op_remove_holding_member is one UPDATE and up
// to three INSERTs (two audit_log rows, one operator_audit_log row), and any of those INSERTs can
// itself wait (behind a migration's DDL on those tables, say) with the membership row still
// locked. The second attempt then reads the removal committed: the gate's tolerant arm accepts an
// advanced NFC row, and a refusal on either channel, within the 60-second window; a strict row
// (QR, an unadvanced NFC) is refused 23514 -- ErrSiteMembershipEnded, "tap again", nothing lost
// that was ever owed. A row held through the second wait too sends the error up as before: the
// cost ADR 0027 §13 names. A TABLE lock on holding_members does not reach this wait on the tap
// path (measured): the gather read the table in this same transaction, and a backend already
// holding a lock on a table is granted ahead of a queued ACCESS EXCLUSIVE; one taken before the
// transaction stalls the gather instead, which has no lock_timeout. Nothing else is retried, and
// a row without a site never meets the gate's wait, so it has no savepoint.
//
// AND THE SAME FOR THE PROJECTION'S WAIT (M11 API-1c; the review's E-ORTA-1). holding_feed, the
// AFTER trigger of the same INSERT, writes the site's site_punches row under its own lock_timeout
// 2s: a lock on site_punches (a reader queued behind a migration's ALTER, VACUUM FULL, a hand's
// LOCK) or on the SITE's tenants row (the projection's key to it, KEY SHARE, against a FOR UPDATE
// there) made the INSERT fail 55P03 and the advanced tap's record was lost exactly like the gate's
// -- measured on the product path. Its 55P03 (holding_feed in the context) gets the same one
// retry, in the same savepoint; a hold through both waits is the named cost (ADR 0027 §13).
//
// AND THE SAME FOR THE FEED COUNTER'S WAIT (M11 API-2, ADR 0028 §5; ADR 0027 §13 item 23). An ok
// tap's AFTER trigger -- punch_feed for a row without a site, holding_feed for a site row -- raises
// its tenant's feed counter, whose row lock is held until the writer commits, under lock_timeout
// 2s. A transaction that holds that row longer (a stuck writer, a hand's FOR UPDATE) made the
// INSERT fail 55P03 and the advanced tap's record was lost: the gate's class again. A row that can
// meet that wait -- a site row, or one punch_feed writes an event for (ok, nfc or qr, not
// practice) -- is written in a savepoint and once more on punch_feed's 55P03 too; every other row
// returns from both feed triggers before any lock and is written plainly.
func (s *Service) insert(ctx context.Context, tx pgx.Tx, params store.InsertTransactionParams) (store.Transaction, error) {
	if params.SiteTenantID == nil && !feedEligible(params) {
		return store.New(tx).InsertTransaction(ctx, params)
	}
	for attempt := 1; ; attempt++ {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return store.Transaction{}, fmt.Errorf("checkin: savepoint for a site row: %w", err)
		}
		row, err := store.New(sp).InsertTransaction(ctx, params)
		if err == nil {
			if err := sp.Commit(ctx); err != nil {
				return store.Transaction{}, fmt.Errorf("checkin: release the site row's savepoint: %w", err)
			}
			return row, nil
		}
		if rbErr := sp.Rollback(ctx); rbErr != nil {
			return store.Transaction{}, errors.Join(err, fmt.Errorf("checkin: roll back the site row's savepoint: %w", rbErr))
		}
		var pg *pgconn.PgError
		if attempt > 1 || !errors.As(err, &pg) || pg.Code != sqlstateLockNotAvailable ||
			(!strings.Contains(pg.Where, siteGateConstraint) && !strings.Contains(pg.Where, siteFeedFunction) &&
				!strings.Contains(pg.Where, ownFeedFunction)) {
			return store.Transaction{}, err
		}
		s.log.WarnContext(ctx, "checkin: a record's lock wait ran out (the site gate's, the projection's or a feed counter's); writing the record once more",
			"employee_id", params.EmployeeID, "session_tenant_id", params.TenantID,
			"in_projection", strings.Contains(pg.Where, siteFeedFunction),
			"in_own_feed", strings.Contains(pg.Where, ownFeedFunction))
		s.hooks.call(s.hooks.betweenSiteWrites, ctx)
	}
}

// feedEligible is K-4's entry rule as the own-tenant feed trigger applies it to a row without a
// site (migration 00049, punch_feed; since 00112 the live QR channel too -- Q38 (a)): an ok tap on
// nfc, qr or qr_live that is not practice -- the one row that trigger takes its tenant's counter
// lock for. TestFeedEligible_IsPunchFeedsEntryRule holds it to the installed trigger.
func feedEligible(p store.InsertTransactionParams) bool {
	return p.Verdict == string(tap.VerdictOK) &&
		(p.Channel == string(tap.ChannelNFC) || p.Channel == string(tap.ChannelQR) || p.Channel == string(tap.ChannelQRLive)) &&
		!p.Practice
}

// insertParams maps a Decision onto the record's columns.
//
// 🔴 FIDELITY IS THE WHOLE JOB HERE (hand-off N4). Migration 0008's consistency
// CHECK and composite FK only protect §4.6 if this mapping is faithful:
//
//	guardrail / default  policy_version_id NULL, matched_sid names the rule
//	                     ("sys:..." for a guardrail, "default" for the built-in
//	                     fallback — matched_sid is what tells them apart, since
//	                     both carry layer=guardrail).
//	baseline / tenant    policy_version_id present and resolvable in THIS tenant.
//
// Anything else is refused by the database rather than written wrong, and a
// refusal is a lost record. Decision carries exactly these shapes, so the mapping
// below is a straight copy — the danger was never the copy, it was inventing a
// value (a uuid.Nil version id) on the way.
//
// §4.7: policy_context carries a GPS DISTANCE IN METRES, never a coordinate,
// because the map it comes from never held one. The coordinate itself goes into
// gps_lat/gps_lng, which is a database column and not a log line.
func (s *Service) insertParams(req Request, tagRow db.ResolvedTag, f tapFacts, dec tap.Decision, occurredAt time.Time) (store.InsertTransactionParams, error) {
	snapshot, err := json.Marshal(dec.PolicyContext)
	if err != nil {
		// Never silently dropped: the snapshot is what makes a past verdict
		// replayable, and migration 0008 says it can never be back-filled.
		return store.InsertTransactionParams{}, fmt.Errorf("checkin: marshal policy context: %w", err)
	}

	p := store.InsertTransactionParams{
		TenantID:   req.SessionTenantID,
		EmployeeID: &req.EmployeeID,
		OccurredAt: occurredAt,
		Verdict:    string(dec.Verdict),
		Channel:    string(req.Channel),
		EnteredBy:  req.EnteredBy,
		Practice:   dec.Practice,
		// transactions.queued is the APPROVAL queue (migration 00005: flag -> true),
		// NOT the offline queue. The policy key tap:queued means the other thing and
		// is derived from the occurred_at skew; the two are kept apart deliberately.
		Queued:          dec.Verdict == tap.VerdictFlag,
		IpMatch:         &dec.IPMatch,
		GpsMatch:        &dec.GPSMatch,
		PolicyVersionID: dec.PolicyVersionID,
		MatchedSid:      strPtr(dec.MatchedSid),
		PolicyLayer:     strPtr(string(dec.Layer)),
		PolicyContext:   snapshot,
	}
	// THE FROZEN BUSINESS DAY (ADR 0032 §A.5, migration 00064): written for a DIRECTED nfc/qr
	// decision only, and forced NULL here — in code — for everything else, because the column's
	// CHECK (business_day_start IS NULL OR type IS NOT NULL) is the SECOND safety: a slip that
	// reached it would refuse the INSERT with 23514 and lose the record (§4.6).
	//
	//	undirected (reject, ignored)  no direction, so no business day to freeze. Decide does not
	//	                              set one there today; this line does not rely on it.
	//	manual                        a manager's row is not a tap (§A.6 reads it as S NULL —
	//	                              class (d) as an out, the correction's (e) as a predecessor);
	//	                              Record still accepts the channel (validate), so it is
	//	                              refused here rather than assumed unreachable.
	//
	// The value is the engine's S(at), present only while the switch is on: with it off
	// Decision.BusinessDayStart is nil and the row is NULL, like every row before 00064.
	if dec.Type != nil && tapChannel(req.Channel) {
		p.BusinessDayStart = dec.BusinessDayStart
	}
	// WHO CHOSE THE DIRECTION (ADR 0032 §B.4, migration 00065): the engine's answer
	// (dec.DirectionSource -- 'employee' exactly when the recorded direction differs from the D
	// it computed under the person's lock, 'auto' otherwise) on a DIRECTED nfc/qr record, NULL
	// on everything else, by the same rule and for the same reason as the business day above
	// (00065's CHECK direction_source IS NULL OR type IS NOT NULL is the second safety). Every
	// directed nfc/qr row this binary writes carries a value; the NULL on such a row means
	// "written before M15-11" (tap.RecordedDirectionSource reads it as the engine's choice).
	if src := directionSourceColumn(req.Channel, dec); src != nil {
		v := string(*src)
		p.DirectionSource = &v
	}
	// THE SHIFT THIS TAP WAS JUDGED AGAINST (T152, migration 00095, ADR 0042), frozen so a
	// later edit of the venue's or department's hours does not rewrite this week's late count.
	// Same rule as the two columns above: a DIRECTED nfc/qr decision only.
	shiftColumns(&p, req.Channel, dec, f)
	// WHICH CLIENT WROTE THE TAP (M16-04, migration 00109, ADR 0045 §2.4): the handler's
	// server-derived answer, on every nfc/qr row whatever its verdict -- a refused or ignored
	// tap was written by a client too. NULL on the manual channel and for a value 00109's CHECKs
	// do not admit (clientColumn).
	p.Client = clientColumn(req.Channel, req.Client)
	// sun_valid is THREE-STATE and the third state is the point (migration 00005:
	// "NULL = not evaluated for this channel"). An NFC or QR tap really was
	// judged — false on a QR arrival is the M5-08 criterion and a fact, not an
	// omission — but SUN is MEANINGLESS for a manual record: there is no chip, so
	// writing false would say "we checked and it failed" about a check that never
	// applied. The value comes from the frozen snapshot rather than from a second
	// parameter, so the column and the tap:sunValid the guardrails saw are the
	// same value and cannot disagree.
	if req.Channel != tap.ChannelManual {
		p.SunValid = boolPtr(dec.PolicyContext[policy.CtxTapSunValid])
	}
	if req.Channel == tap.ChannelQRLive {
		// 🔴 FALSE ON A LIVE QR ROW, WHATEVER THE CONTEXT SAYS (M16-19's hand-off). The
		// holding gate's tolerant arm and the site's two refusal keys (00112) take a live QR
		// row's sun_valid to be NOT TRUE, and nothing in the schema forces it: a true here
		// would send a holding refusal down the strict arm -- 23514 at a membership end,
		// the record lost -- and onto the site's "real refusal once" key. tap.Decide already
		// writes false; this does not rely on it. False, not NULL: the channel WAS judged
		// for a SUN and has none, exactly a static QR's false.
		no := false
		p.SunValid = &no
	}
	if trust := dec.Trust; trust >= 0 {
		t := int16(trust) //nolint:gosec // 20..100 by construction (§5), asserted in the domain tests
		p.Trust = &t
	}
	if dec.Type != nil {
		t := string(*dec.Type)
		p.Type = &t
	}
	if dec.Note != "" {
		n := dec.Note
		p.Note = &n
	}
	if req.SourceIP.IsValid() {
		ip := req.SourceIP.Unmap()
		p.SourceIp = &ip
	}
	if req.Channel == tap.ChannelQRLive {
		liveWall(&p, req, f)
	} else if req.Channel != tap.ChannelManual {
		uid := tagRow.UID
		if tagRow.TenantID != req.SessionTenantID {
			// A PEER'S PLAQUE (M11 API-1b, ADR 0027 §4, K-30): the row is the employer's
			// and names the site in its own columns -- never in tag_uid / location_id,
			// which a CHECK keeps off a site row (and the composite key would refuse).
			// The venue is the strict read's, NULL when the plaque has no wall or the
			// read found nothing (an advanced tap whose membership ended -- the gate's
			// tolerant arm still takes the row).
			site := tagRow.TenantID
			p.SiteTenantID, p.SiteTagUid = &site, &uid
			if f.site != nil && f.site.LocationID != nil {
				venue := *f.site.LocationID
				p.SiteLocationID = &venue
			}
		} else {
			p.TagUid = &uid
		}
	}
	if req.Channel == tap.ChannelNFC {
		// A QR arrival has no chip counter and a manual record has no chip. Writing
		// 0 would say "read number zero", which is a different claim from "there was
		// no counter".
		c := int32(req.Ctr) //nolint:gosec // 24-bit chip counter (sun.Params), always inside int32
		p.Ctr = &c
	}
	// location_id is written ONLY when the tapped location RESOLVED inside this
	// tenant (f.locationResolved). The composite FK (location_id, tenant_id) would
	// refuse a foreign one anyway — and a refused INSERT is a lost record, so the
	// belt is here and the braces are in the schema.
	if req.Channel != tap.ChannelQRLive && f.locationResolved && tagRow.LocationID != nil {
		// THE SECOND CONDITION IS BELT, NOT BRACES, and it is written out because the
		// two facts have different sources: locationResolved says GetLocationForTap
		// found a row, and the pointer says the plaque had a wall at all. They cannot
		// disagree — a nil wall resolves to nothing — but the belt costs one comparison
		// and removes any need for the reader to prove that.
		p.LocationID = tagRow.LocationID
	}
	p.DepartmentID = f.departmentID
	if req.GPS != nil {
		lat, err := numeric(req.GPS.Lat)
		if err != nil {
			return store.InsertTransactionParams{}, err
		}
		lng, err := numeric(req.GPS.Lng)
		if err != nil {
			return store.InsertTransactionParams{}, err
		}
		p.GpsLat, p.GpsLng = lat, lng
	}
	return p, nil
}

// liveWall writes a live QR record's wall (M16-21): never a plaque (tag_uid and ctr stay
// NULL -- a screen is not one), and the screen's venue in the column its tenant decides:
//
//	the session's own screen       location_id, when the venue resolved in this tenant (the
//	                               composite key would refuse anything else -- a lost record)
//	a PEER's screen (Q43 (b))      site_tenant_id + site_location_id, site_tag_uid NULL --
//	                               00112's third arm of transactions_site_by_channel; the
//	                               decision is the refusal, and the site sees it as `refused`
//	no screen (token unverified)   nothing: the reject names no venue (Q39 (a))
//
// The site columns are written ONLY for a peer (f.sameHolding): a screen of a tenant
// outside the holding never reaches the write (sys:tenant-mismatch redirects), and if it
// did, naming it would be refused by the site gate and lose the record.
func liveWall(p *store.InsertTransactionParams, req Request, f tapFacts) {
	if f.screen == nil {
		return
	}
	venue := f.screen.LocationID
	if f.screen.TenantID == req.SessionTenantID {
		if f.locationResolved {
			p.LocationID = &venue
		}
		return
	}
	if f.sameHolding {
		site := f.screen.TenantID
		p.SiteTenantID, p.SiteLocationID = &site, &venue
	}
}

// tapChannel reports whether ch is a TAP channel -- a person at a plaque or a screen: nfc,
// qr and since M16-21 qr_live (00112 admits it in every closed set). manual is the one
// channel that is not. The four columns that belong to a tap -- the frozen business day,
// the direction's source, the shift snapshot and the client -- are written on these and
// nowhere else; before qr_live they each spelled "nfc or qr" and would have written a
// live QR row without any of them (the M16-19 inventory's Go rows).
func tapChannel(ch tap.Channel) bool {
	return ch == tap.ChannelNFC || ch == tap.ChannelQR || ch == tap.ChannelQRLive
}

// shiftColumns writes transactions.shift_* (migration 00095, ADR 0042): the shift the engine
// was handed (f.shift — the department's when it has one, otherwise the TAPPED venue's, §5/Q17)
// and where it came from, on a DIRECTED nfc/qr decision:
//
//	a shift was resolved          its source, start, end, overnight and zone
//	no shift was resolved         shift_source 'none', the four values NULL — "judged against
//	                              no shift", which the report keeps as not measured
//	undirected (reject, ignored)  all NULL: nothing was judged for lateness
//	manual                        all NULL: a manager's row declares an occurred_at that may
//	                              precede the last edit of the shift, so the shift in force when
//	                              it is TYPED is not evidence of the one in force when it happened;
//	                              the report measures it against today's and says so
//
// The shape is forced here; 00095's CHECK (transactions_shift_snapshot_shape) is the second
// safety, and a slip that reached it would lose the record with 23514 (§4.6). So a source this
// function does not know is written as no snapshot at all rather than risked.
//
// What is copied is exactly Input.Shift, so the stored snapshot and the engine's own
// Decision.MinutesLate are computed from the same value (the report reproduces it).
func shiftColumns(p *store.InsertTransactionParams, channel tap.Channel, dec tap.Decision, f tapFacts) {
	if dec.Type == nil || !tapChannel(channel) {
		return
	}
	if f.shift == nil {
		none := string(tap.ShiftSourceNone)
		p.ShiftSource = &none
		return
	}
	switch f.shiftSource {
	case tap.ShiftSourceDepartment, tap.ShiftSourceLocation:
	default:
		return
	}
	src, overnight, zone := string(f.shiftSource), f.shift.Overnight, f.shift.Timezone
	p.ShiftSource, p.ShiftOvernight, p.ShiftTimezone = &src, &overnight, &zone
	p.ShiftStart = pgtype.Time{Microseconds: f.shift.Start.Microseconds(), Valid: true}
	p.ShiftEnd = pgtype.Time{Microseconds: f.shift.End.Microseconds(), Valid: true}
}

// directionSourceColumn is transactions.direction_source for a decision (ADR 0032 §B.4):
//
//	directed (ok, flag) nfc or qr  the decision's source, auto or employee
//	undirected (reject, ignored)   nil: no direction, so nobody chose one
//	manual                         nil: the direction is the manager's, which the channel and
//	                               entered_by already say (there is no 'manager' value)
//
// A source outside the two the column admits is nil too, never written: 00065's CHECK would
// refuse it with 23514 and the record would be lost (§4.6). Decide gives every directed
// decision one of the two (tap's TestDecide_ tests); this does not rely on it.
func directionSourceColumn(channel tap.Channel, dec tap.Decision) *tap.DirectionSource {
	if dec.Type == nil || !tapChannel(channel) {
		return nil
	}
	switch src := dec.DirectionSource; src {
	case tap.DirectionAuto, tap.DirectionEmployee:
		return &src
	}
	return nil
}

// clientColumn is transactions.client for a request (M16-04, migration 00109):
//
//	nfc or qr, a known client   the handler's server-derived value, browser or app
//	manual                      nil: a manager's record is not a tap, no client touched a plaque
//	                            (00109's transactions_manual_has_no_client is the second safety)
//	the zero value              nil: no client recorded (the API sandbox's simulated tap)
//
// A value outside tap.Clients is nil too, never written: 00109's transactions_client_is_known
// would refuse it with 23514 and the record would be lost (§4.6). The handlers pass a constant; this does not rely
// on it. Unlike the business day and the direction source it does not depend on the decision:
// a refused or ignored tap still came through a client.
func clientColumn(channel tap.Channel, client tap.Client) *string {
	if !tapChannel(channel) {
		return nil
	}
	switch client {
	case tap.ClientBrowser, tap.ClientApp:
		v := string(client)
		return &v
	}
	return nil
}

// inputClient is clientColumn's answer as a tap.Client, the zero value for its nil.
func inputClient(channel tap.Channel, client tap.Client) tap.Client {
	if c := clientColumn(channel, client); c != nil {
		return tap.Client(*c)
	}
	return ""
}

// record appends an audit event, never failing the tap over it.
//
// The attendance record is already written by the time this runs, so a failure
// here costs a line in the trail and not an hour on a payslip — but it is LOGGED
// AS AN ERROR rather than swallowed (§7), because a trail that is not being
// written means §4.6 is not being kept even when the record is. The msg is
// audit.EventWriteFailed, which M8-03 rule 9 pages on (T282: it was a literal of its
// own, "checkin: audit write failed", and no rule read it).
func (s *Service) record(ctx context.Context, e audit.Event) {
	ctx, cancel := audit.Detached(ctx) // T284 (a): the tapper leaving does not take the row with it
	defer cancel()
	if _, err := s.trail.Record(ctx, e); err != nil {
		s.log.ErrorContext(ctx, audit.EventWriteFailed, "action", e.Action, "err", err)
	}
}

// Typed audit details, hand-written per event with known fields — internal/audit's
// rule, and the reason no secret can reach the trail: there is no field for one.
type (
	securityAlertDetail struct {
		Sid      string `json:"sid"`
		Verdict  string `json:"verdict"`
		Employee string `json:"employee_id"`
		TagUID   string `json:"tag_uid"`
	}
	unknownTagDetail struct {
		Channel string `json:"channel"`
	}
)

// --- small mappers -----------------------------------------------------------

// transaction maps a stored row onto the pure domain shape the decision reads.
// It carries only what direction and debounce need; verdict, tenant and location
// stay in the store layer.
func transaction(t store.Transaction) *tap.Transaction {
	out := &tap.Transaction{
		ID:         t.ID,
		OccurredAt: t.OccurredAt,
		Practice:   t.Practice,
	}
	if t.Type != nil {
		out.Direction = tap.Type(*t.Type)
	}
	return out
}

// shiftOf turns a location's or department's stored shift into the domain shape,
// or nil when there is none.
//
// nil MEANS "LATENESS IS NOT COMPUTED", which is different from "on time" — the
// distinction tap.Decide keeps by making MinutesLate a pointer. A half-filled
// shift (a start with no end) is also nil: migration 00002's shift_pair CHECK
// refuses that shape anyway, and guessing an end would invent a wall clock.
func shiftOf(start, end pgtype.Time, overnight bool, timezone string) *tap.Shift {
	if !start.Valid || !end.Valid {
		return nil
	}
	return &tap.Shift{
		Start:     time.Duration(start.Microseconds) * time.Microsecond,
		End:       time.Duration(end.Microseconds) * time.Microsecond,
		Overnight: overnight,
		Timezone:  timezone,
	}
}

// point turns a stored numeric coordinate pair into a domain point, or nil when
// either half is absent (a location with no registered coordinate).
func point(lat, lng pgtype.Numeric) *geo.Point {
	if !lat.Valid || !lng.Valid {
		return nil
	}
	latF, err := lat.Float64Value()
	if err != nil || !latF.Valid {
		return nil
	}
	lngF, err := lng.Float64Value()
	if err != nil || !lngF.Valid {
		return nil
	}
	return &geo.Point{Lat: latF.Float64, Lng: lngF.Float64}
}

// numeric renders a coordinate for the numeric(9,6) columns.
//
// It goes through a DECIMAL STRING rather than a float parameter: the column has
// six decimal places, which is the ~11 cm resolution a coordinate is stored at,
// and handing pgx a float64 leaves the rounding to two layers that disagree about
// it. Six places is also exactly what a valid coordinate needs (three integer
// digits at most), so nothing is lost.
func numeric(v float64) (pgtype.Numeric, error) {
	var n pgtype.Numeric
	if err := n.Scan(strconv.FormatFloat(v, 'f', 6, 64)); err != nil {
		return pgtype.Numeric{}, fmt.Errorf("checkin: coordinate is not storable: %w", err)
	}
	return n, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// boolPtr reads a bool out of the frozen policy context. It reads the SNAPSHOT
// rather than taking sun validity as a second parameter so that the sun_valid
// COLUMN and the tap:sunValid the guardrails saw can never disagree — they are
// the same value, read from the same map.
func boolPtr(v any) *bool {
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}
