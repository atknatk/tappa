// Package invite owns the activation code: minting it, delivering it through
// exactly one seam, and spending it to turn an 'invited' employee into an
// 'active' one who holds a session cookie (internal/session).
//
// WHAT THIS PACKAGE DOES NOT DO — and must not start doing:
//
//   - It does NOT render and does NOT speak HTTP. It returns facts and typed
//     errors; internal/handler decides what the employee is told. That split is
//     what keeps the "no oracle" rule (§4.7) checkable: this package
//     distinguishes expired from consumed from unknown FOR THE AUDIT TRAIL, and
//     the handler collapses all of them into one message FOR THE VISITOR.
//   - It does NOT issue sessions. Activation and session issuance are separate
//     transactions on purpose (see Activate); the caller sequences them.
//   - It reads NOTHING from the phone (§4.1). No attestation, no fingerprinting,
//     nothing derived from a person's body.
//
// §4.7: the raw code exists only as a Code (code.go) and leaves this package
// through ONE seam — Channel.DeliverInvite (channel.go). Nothing else can turn a
// Code back into a string.
package invite

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Database is the narrow slice of *db.DB this package needs, declared HERE at
// the consumer (CLAUDE.md §7).
//
// The two methods differ in kind, exactly as they do in internal/session:
//
//   - WithTenant runs the tenant-scoped reads and the consuming statement. Every
//     query it wraps carries an explicit tenant_id predicate on top of RLS (§4.5).
//   - GetInviteByCodeHash is the context-less lookup (ADR 0002 madde 7): an
//     activation link carries only a code, so the tenant is the RESULT.
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
	GetInviteByCodeHash(ctx context.Context, codeHash string) (db.ResolvedInvite, error)
}

// Sentinel outcomes.
//
// ⚠️ THESE ARE FOR THE AUDIT TRAIL, NOT FOR THE VISITOR. Telling a caller which
// of the four happened is an ORACLE: "expired" confirms the code once existed,
// "unknown" says it never did, and an attacker holding a shortened or guessed
// link learns which. internal/handler therefore renders ONE message and ONE
// status for all four, and a test asserts the bodies are byte-identical. Here
// the distinction is kept because §4.6 wants the trail to say WHY.
var (
	// ErrUnknownCode: the value is malformed, or its hash resolves to no row.
	// The returned Context is the ZERO value — there is no tenant, so the
	// attempt CANNOT be written to audit_log (db/queries/audit.sql states this
	// limit; it is not silently ignored, the caller logs it).
	ErrUnknownCode = errors.New("invite: unknown code")

	// ErrCodeExpired: the invite resolves but now() >= expires_at. The Context is
	// POPULATED (tenant + employee + invite id) so the caller can audit it.
	ErrCodeExpired = errors.New("invite: code expired")

	// ErrCodeUsed: the invite resolves but used_at is set — a replay, or the link
	// opened twice. Context POPULATED.
	ErrCodeUsed = errors.New("invite: code already used")

	// ErrCodeCancelled: the invitation resolves but was RETIRED without being used
	// — a newer invitation for the same employee replaced it (00012,
	// CancelPendingInvitesForEmployee). Context POPULATED.
	//
	// 🔴 IT IS ITS OWN SENTINEL RATHER THAN FOLDED INTO ErrCodeUsed, and the reason
	// is the investigation rather than the visitor: the visitor is told the same thing
	// either way (§4.7, no oracle), but "somebody replayed a spent code" and "somebody
	// opened a link that was superseded" are different events. The second is the one
	// this cancellation exists to make visible: before 00012 a stale link simply
	// WORKED, so an attempt to use one is now the first moment the trail can say a
	// superseded credential was presented.
	ErrCodeCancelled = errors.New("invite: code was cancelled")

	// ErrNotActivatable: the invite is fine but the employee is not activatable —
	// deactivated, or the consuming statement lost the race documented in
	// db/queries/invites.sql. Context POPULATED.
	//
	// PRECISION on the deactivated case: what refuses it is the EXISTS guard and
	// the status test inside ConsumeInviteAndActivate (db/queries/invites.sql),
	// not migration 00009 itself — the schema has no such constraint. The
	// guarantee is therefore "no path through the generated Querier can
	// reactivate a deactivated employee with a link", which is the scope
	// invites.sql states, and it is measured
	// (TestActivate_DeactivatedEmployeeDoesNotBurnTheCode). Hand-written SQL
	// outside the store is not bound by it.
	ErrNotActivatable = errors.New("invite: employee cannot be activated")

	// ErrConsentMissing: the invitation is otherwise usable, but the activation
	// was attempted WITHOUT the consent the wizard records — nobody agreed yet, or
	// a DIFFERENT browser agreed since (ADR 0026: the binding moves to the last
	// browser that consented). Context POPULATED. The consuming statement is what
	// refuses it; this label only says why, for audit_log.
	ErrConsentMissing = errors.New("invite: consent not recorded by this browser")

	// ErrSigninRevoked: the invitation is a PASSWORD SIGN-IN's (origin 'password') and the person's
	// app sign-in has been revoked since -- their own "Delete my account" (M16-52, ADR 0051 §2.4.5,
	// [B3-N-M2]). Context POPULATED. The consuming statement is what refuses it (and the lookup asks
	// first); this label only says why, for audit_log. The visitor is told what every other refusal
	// tells them. Only a new EMPLOYER invitation, spent at a plaque, lifts the revocation.
	ErrSigninRevoked = errors.New("invite: the person's app sign-in is revoked")
)

// TTL bounds and default for a new invitation.
//
// THE M5-02 CARD LEFT THIS TO PHASE B ON PURPOSE (00009: expires_at is NOT NULL
// and cannot be 'infinity', but a finite-yet-absurd year 9999 is still writable
// at the schema level — "that is a TTL policy question, and the TTL is phase B's
// decision"). This is that decision, made in Go rather than in a CHECK because
// a maximum TTL is a product rule that will move (a chain onboarding seasonal
// staff wants a longer window than one hiring a single person), and moving a
// CHECK costs a migration.
//
//   - defaultTTL = 7 days: long enough that a paper invitation handed out on
//     Monday still works on Sunday, short enough that a photographed link in a
//     WhatsApp group dies within a week.
//   - minTTL = 1 hour: below that the invitation is a practical joke — the
//     employee has not necessarily read their message yet.
//   - maxTTL = 30 days: the point past which "invitation" becomes "standing
//     credential". It is the number the schema deliberately did not pick.
//
// LIMIT, stated rather than claimed: this bound is enforced HERE, in the only Go
// path that inserts an invite, and NOT by the database. Hand-written SQL or a
// future query could still write a longer expiry; making it structural needs a
// bounded CHECK in a new migration (00009 says the same thing from its side).
const (
	defaultTTL = 7 * 24 * time.Hour
	minTTL     = time.Hour
	maxTTL     = 30 * 24 * time.Hour
)

// Manager is the invite lifecycle. Dependencies are injected as struct fields
// (§7): no package-level state, no init() magic, no singleton.
type Manager struct {
	data Database
	// hmacKey is Config.InviteHMACKey. A config.Key cannot be written to, so a
	// caller cannot change how codes hash, and it prints redacted (backlog T205).
	hmacKey config.Key
	// baseURL is the origin the activation link points at.
	baseURL string
	// now is injectable for tests only; production leaves it nil and reads the
	// wall clock. Expiry is ALSO enforced by the database inside
	// ConsumeInviteAndActivate (`now() < expires_at`), so a wrong clock here can
	// make this layer generous, never the database.
	now func() time.Time
}

// New builds a Manager. It refuses a wrong-sized HMAC key rather than degrading:
// an empty or short key still produces plausible-looking hex, so the failure
// would be invisible until someone noticed codes were forgeable.
func New(data Database, cfg *config.Config) (*Manager, error) {
	if data == nil {
		return nil, errors.New("invite: nil database")
	}
	if cfg == nil {
		return nil, errors.New("invite: nil config")
	}
	if cfg.InviteHMACKey.Len() != hmacKeyLen {
		return nil, fmt.Errorf("invite: hmac key must be %d bytes, got %d", hmacKeyLen, cfg.InviteHMACKey.Len())
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, errors.New("invite: base url is required to build an activation link")
	}
	return &Manager{
		data:    data,
		hmacKey: cfg.InviteHMACKey,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
	}, nil
}

func (m *Manager) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// Invite is one stored invitation. It carries NO code and NO hash: nothing
// outside this package needs either, and a struct without them cannot leak them
// through %+v or a structured log (§4.7).
type Invite struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	CreatedAt  time.Time
	ExpiresAt  time.Time
	// RetiredSiblings is how many of this employee's other invitations this one
	// retired. It is a COUNT rather than a list of ids because the only caller is a
	// screen telling a manager what just happened, and an id would be a handle to a
	// row they have no other use for.
	//
	// It is set only on a SUCCESSFUL issue-and-deliver; a failed delivery leaves it
	// zero rather than reporting a number nobody was shown.
	RetiredSiblings int
}

// IssueParams describes the invitation to create.
type IssueParams struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	// TTL is the validity window; zero means defaultTTL. Values outside
	// [minTTL, maxTTL] are REJECTED, not clamped (§7: no silent acceptance).
	TTL time.Duration
	// OnlyWithoutAddress is the e-mail mode's owner-only fallback (ADR 0022 §7, K3):
	// the link is shown on the panel ONLY for somebody with no address on file. It is
	// checked in the minting transaction, after the row is inserted, and a person who
	// has an address is refused with ErrHasAddress (nothing minted). It cannot be set
	// together with an EmailChannel. The panel mode never sets it.
	OnlyWithoutAddress bool
	// Origin says who asked for the code (00118's employee_invites.origin; M16-52, ADR 0051 §2.4.4):
	// OriginEmployer -- the zero value means it -- for a manager's press, the K-17 queue and the API;
	// OriginPassword for the invitation a staff password sign-in issues. Any other value is refused.
	// It changes nothing about the minting itself: the retiring rule below (every pending invitation
	// of the person, BOTH origins) is the same for both.
	Origin string
	// Gate, when set, runs inside the minting transaction right after LockTenantForInviteLimits and
	// before anything is retired or inserted; its error rolls the whole press back -- no row, no
	// retired sibling -- and is returned wrapped. The password path's gate counts that person's
	// password invitations (5 an hour) and re-asks, under the lock, whether the password it verified
	// still stands (adminauth). An OriginPassword invitation requires one.
	Gate func(ctx context.Context, q *store.Queries) error
}

// The invitation origins (00118's CHECK employee_invites_origin_known).
const (
	OriginEmployer = "employer"
	OriginPassword = "password"
)

// PasswordInviteTTL is a password sign-in's invitation's life (Q44 (a), ADR 0051 §2.4.4): a day.
const PasswordInviteTTL = 24 * time.Hour

// IssueAndDeliver mints a code, stores its hash and hands the activation link to
// ch. It is the ONLY exported way to create an invitation, and it deliberately
// does NOT return the code.
//
// WHY THE CODE IS NOT RETURNED. If it were, every caller would hold a raw
// credential and the "one egress" claim in code.go would be false — the value
// would flow into handlers, templates and logs at each caller's discretion.
// Routing it through a Channel makes delivery a NAMED, greppable seam, which is
// what the Q02 migration needs: when the invite stops going to the manager's
// screen and starts going to the employee's own inbox, exactly one
// implementation changes and no call site does (docs/adr/0005 Y-D).
//
// ORDER OF EFFECTS: the row is committed BEFORE delivery is attempted. A
// delivered code that was never stored would be unusable and unexplainable; a
// stored code that failed to deliver is visible in the panel as an outstanding
// invitation (ListPendingInvitesForEmployee) and can simply be reissued. The
// error is returned, never swallowed (§7), and it names the invite id rather
// than anything about the code.
//
// 🔴 ISSUING RETIRES THE EMPLOYEE'S OTHER PENDING INVITATIONS (user decision,
// 2026-08-08), in the SAME transaction and BEFORE the new row is inserted. Until
// that decision this function left them alive, and the consequence was measured
// end to end over HTTP rather than argued: two presses of the panel's button
// produced two simultaneously valid links; activating with the newer one left the
// older PENDING; and the older one still activated afterwards — down the
// SECOND-DEVICE path, which revokes the real employee's sessions and issues one to
// whoever opened it. That is an account takeover that needs no malicious manager,
// only "the first link did not arrive, press it again".
//
// ⚠️ IT IS A CANCELLATION, NOT A CONSUMPTION. The statement writes cancelled_at
// (migration 00012) and never used_at, because "retired" and "spent" are different
// answers to an investigator and db/queries/invites.sql forbids conflating them.
//
// WHAT THIS DOES NOT DO: it does not retire invitations of OTHER employees, and it
// does not touch consumed ones. The window it leaves is the ordinary one — a
// concurrent activation racing this transaction — and that race is settled by the
// consuming statement, not here: it re-reads cancelled_at inside its own WHERE.
func (m *Manager) IssueAndDeliver(ctx context.Context, p IssueParams, ch Channel) (Invite, error) {
	if p.TenantID == uuid.Nil || p.EmployeeID == uuid.Nil {
		return Invite{}, errors.New("invite: issue: tenant and employee are required")
	}
	if ch == nil {
		return Invite{}, errors.New("invite: issue: a delivery channel is required")
	}
	ttl := p.TTL
	if ttl == 0 {
		ttl = defaultTTL
	}
	if ttl < minTTL || ttl > maxTTL {
		return Invite{}, fmt.Errorf("invite: issue: ttl must be within [%s, %s], got %s", minTTL, maxTTL, ttl)
	}
	origin := p.Origin
	switch origin {
	case "":
		origin = OriginEmployer
	case OriginEmployer:
	case OriginPassword:
		if p.Gate == nil {
			return Invite{}, errors.New("invite: issue: a password sign-in's invitation needs its gate")
		}
	default:
		return Invite{}, errors.New("invite: issue: unknown origin")
	}

	code, err := newCode()
	if err != nil {
		return Invite{}, fmt.Errorf("invite: issue: %w", err)
	}
	hash, err := code.hash(m.hmacKey.Reveal())
	if err != nil {
		return Invite{}, fmt.Errorf("invite: issue: %w", err)
	}

	// THE E-MAIL ROUTE (M10 EM-7B) IS THE ONE CHANNEL THE TRANSACTION KNOWS ABOUT, and
	// it adds two steps to it and changes nothing else: the issuing limits are counted
	// FIRST, under the business's lock (checkLimits); and the address is read LAST,
	// after CreateInvite, with its four refusals (readRecipient) and then the
	// per-mailbox cap's question (M10 EM-7C, ErrRecipientCapped). A refusal of either
	// rolls the whole transaction back — no row, no retired sibling — and is recorded
	// afterwards as invite.email_refused. Every other channel takes exactly the
	// transaction below without those steps.
	mailCh, toOwnAddress := ch.(*EmailChannel)
	if toOwnAddress && p.OnlyWithoutAddress {
		return Invite{}, errors.New("invite: issue: an e-mailed invitation cannot be the no-address fallback")
	}
	if origin == OriginPassword && (toOwnAddress || p.OnlyWithoutAddress) {
		// The code goes back to the person who just proved their password (the app's answer), never
		// to a mailbox or a manager's screen.
		return Invite{}, errors.New("invite: issue: a password sign-in's invitation is answered to the app alone")
	}

	var row store.CreateInviteRow
	var retired int
	var to Recipient
	err = m.data.WithTenant(ctx, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if toOwnAddress {
			if e := checkLimits(ctx, q, p); e != nil {
				return e
			}
		}
		// THE CALLER'S GATE (M16-52): after the business's invitation lock -- checkLimits took it on
		// the e-mail route, it is taken here on every other -- and before anything is retired, so a
		// refusal leaves the person's earlier invitations exactly as they were.
		if p.Gate != nil {
			if !toOwnAddress {
				if e := q.LockTenantForInviteLimits(ctx, p.TenantID); e != nil {
					return fmt.Errorf("lock the limits: %w", e)
				}
			}
			if e := p.Gate(ctx, q); e != nil {
				return e
			}
		}
		// 🔴 THE OLD INVITATIONS ARE RETIRED IN THE SAME TRANSACTION AS THE NEW ONE,
		// and the ordering is the whole point: cancel first, then insert. The reverse
		// would let the cancelling statement catch the row that was just created and
		// retire the code this call is about to hand out.
		//
		// WHY IT SHARES A TRANSACTION rather than running beside it: "a new invitation
		// exists" and "the previous ones are dead" must be one fact. If the cancel
		// committed and the insert failed, the employee would be left with nothing and
		// a manager would have to issue again; if the insert committed and the cancel
		// failed, the takeover window this closes would simply reopen, silently.
		ids, e := q.CancelPendingInvitesForEmployee(ctx, store.CancelPendingInvitesForEmployeeParams{
			TenantID:   p.TenantID,
			EmployeeID: p.EmployeeID,
		})
		if e != nil {
			return e
		}
		retired = len(ids)
		row, e = q.CreateInvite(ctx, store.CreateInviteParams{
			TenantID:   p.TenantID,
			EmployeeID: p.EmployeeID,
			CodeHash:   hash,
			ExpiresAt:  m.clock().Add(ttl),
			Origin:     &origin,
		})
		if e != nil {
			return e
		}
		// 🔴 AFTER CreateInvite, NOT BEFORE IT (ADR 0022's EM-6 note, counted limit 1):
		// the insert's foreign-key check holds FOR KEY SHARE on the employee row, so an
		// address change either committed before this read (and is what it reads) or
		// waits for this transaction and then retires the invitation it minted.
		switch {
		case toOwnAddress:
			to, e = readRecipient(ctx, q, p)
			// THE PER-MAILBOX CAP IS ASKED HERE, STILL INSIDE THE TRANSACTION (M10 EM-7C,
			// K7C-5): a full mailbox rolls the press back like any refusal — no row, no
			// retired sibling, the earlier link still alive. After the four address
			// refusals, because "this is not an address we can send to" is the truer
			// sentence when both hold. FOR THIS BUSINESS ONLY (EM-7C round 3): another
			// business's invitations to the same inbox never decide this press.
			if e == nil && mailCh.sink.RecipientCapped(p.TenantID, to.Address) {
				e = ErrRecipientCapped
			}
		case p.OnlyWithoutAddress:
			e = requireNoAddress(ctx, q, p)
		}
		return e
	})
	if err != nil {
		if reason, refused := RefusalReason(err); refused && toOwnAddress {
			// A REFUSAL WHOSE ROW COULD NOT BE WRITTEN IS STILL THE REFUSAL: both errors
			// travel, so the caller tells the manager why nothing was sent (the sentinel)
			// and logs that the trail is missing the row (ErrNotRecorded). Returning the
			// write error alone turned a refusal into an unexplained 500.
			if rerr := mailCh.refused(ctx, p, reason); rerr != nil {
				return Invite{}, fmt.Errorf("invite: issue: %w", errors.Join(err, rerr))
			}
		}
		return Invite{}, fmt.Errorf("invite: issue: %w", err)
	}

	inv := Invite{
		ID:         row.ID,
		TenantID:   row.TenantID,
		EmployeeID: row.EmployeeID,
		CreatedAt:  row.CreatedAt,
		ExpiresAt:  row.ExpiresAt,
	}
	if err := ch.DeliverInvite(ctx, Delivery{
		Invite:        inv,
		ActivationURL: m.activationURL(code),
		Recipient:     to,
	}); err != nil {
		return inv, fmt.Errorf("invite: deliver %s: %w", inv.ID, err)
	}
	inv.RetiredSiblings = retired
	return inv, nil
}

// activationURL builds the link the employee opens. This and Delivery are the
// only places a raw code becomes a string outside code.go.
//
// The code travels as a QUERY PARAMETER and is url-escaped even though base64url
// needs no escaping: relying on "this alphabet happens to be safe" is how an
// encoding change becomes a broken link.
func (m *Manager) activationURL(c Code) string {
	q := url.Values{}
	q.Set("code", c.reveal())
	return m.baseURL + "/activate?" + q.Encode()
}

// Context is what a valid code resolves to: everything the activation page must
// render, plus the ids the caller needs to audit and to consume.
//
// It carries NO code and NO hash.
type Context struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	InviteID   uuid.UUID
	// LocationID is the employee's HOME venue, or uuid.Nil for an API-managed
	// employee who has none (K-14, migration 00037); LocationName is then "".
	LocationID uuid.UUID
	// FullName is the employee's name ("Hello Maria"), TenantName the employer's
	// — the GDPR Art. 13 data controller.
	FullName   string
	TenantName string
	// LocationName and WiFiSSID drive the Wi-Fi step (Q14). WiFiSSID is "" when
	// the location has no network to show (locations.wifi_ssid IS NULL, migration
	// 00010) — NOT an error: the step simply renders without a name and the
	// employee falls back to the GPS path on later taps.
	LocationName string
	WiFiSSID     string
	// Status is employees.status at read time: 'invited' for a first activation,
	// 'active' for a second device.
	Status    string
	ExpiresAt time.Time
	// Origin is the invitation's origin (OriginEmployer / OriginPassword), filled by Lookup (and so
	// by RecordConsent) and by a consumption; "" where no invitation was read (ActivationContext).
	// 🔴 A PASSWORD SIGN-IN'S LOOKUP CARRIES NO VENUE NAME AND NO NETWORK (ADR 0051 §2.4.6, [B2-O5]):
	// LocationName and WiFiSSID are left empty -- before a plaque is touched, a password alone must not
	// tell anybody where the person works or what the venue's Wi-Fi is called. The employer's name
	// stays: it is the data controller the consent screen must name (GDPR Art. 13).
	Origin string
}

// SecondDevice reports whether this activation replaces an existing one — an
// already-active employee presenting a valid, unused invitation.
func (c Context) SecondDevice() bool { return c.Status == statusActive }

// FirstActivation reports whether this is the employee's first ever activation
// (still 'invited'). The page greets the two cases differently: a first
// activation is a welcome, a second one is a warning that the other phone is
// about to be signed out.
func (c Context) FirstActivation() bool { return c.Status == statusInvited }

// employees.status values this package cares about. The full set and its CHECK
// live in migration 00003.
const (
	statusInvited     = "invited"
	statusActive      = "active"
	statusDeactivated = "deactivated"
)

// Lookup resolves a code to its activation context WITHOUT consuming anything.
// It backs GET /activate.
//
// OUTCOMES — the second component of the pair matters as much as the first:
//
//	(Context{...}, nil)                usable now
//	(Context{...}, ErrCodeExpired)     resolved, past expiry — Context POPULATED
//	(Context{...}, ErrCodeUsed)        resolved, already consumed — POPULATED
//	(Context{...}, ErrNotActivatable)  resolved, employee deactivated — POPULATED
//	(Context{},    ErrUnknownCode)     nothing to attribute — ZERO
//	(Context{},    other error)        the database failed; NOT "unknown code"
//
// WHY THE POPULATED CONTEXT ON FAILURE — this is the same contract
// session.Verify makes when it returns ErrRevoked, and for the same reason
// (§4.6): the caller must be able to write the failed attempt to audit_log, and
// it cannot do that without a tenant. Returning a zero Context with the error
// would silently discard every replayed-code attempt.
//
// ⚠️ WHAT LOOKUP IS NOT: it is NOT the authority on whether an activation may
// proceed. Its used/expired tests are a READ, and a read-then-write over the
// same state is the tags.last_ctr TOCTOU in another costume (§4.4,
// internal/db/resolve.go says so at the resolver). The authority is Activate,
// whose single statement carries the state test in its WHERE.
func (m *Manager) Lookup(ctx context.Context, c Code) (Context, error) {
	_, res, err := m.resolve(ctx, c)
	if err != nil {
		return Context{}, err
	}

	out := Context{
		TenantID:   res.TenantID,
		EmployeeID: res.EmployeeID,
		InviteID:   res.ID,
		ExpiresAt:  res.ExpiresAt,
	}

	// Load the employee and venue facts FIRST, so even a failed lookup returns a
	// context rich enough to audit and (for an expired code) to greet by name.
	full, facts, err := m.activationContext(ctx, res.TenantID, res.EmployeeID, res.ID)
	if err != nil {
		return out, err
	}
	full.InviteID = out.InviteID
	full.ExpiresAt = out.ExpiresAt
	out = full
	out.Origin = facts.Origin
	if out.Origin == OriginPassword {
		// ADR 0051 §2.4.6: no venue and no network before the plaque (Context.Origin's note).
		out.LocationName, out.WiFiSSID = "", ""
	}

	// Order is deliberate: consumed beats cancelled beats expired. A code that was
	// USED is a replay whatever else is true of it; a code that was CANCELLED and has
	// since expired is more interestingly a superseded link than an old one.
	if res.UsedAt != nil {
		return out, ErrCodeUsed
	}
	if res.CancelledAt != nil {
		return out, ErrCodeCancelled
	}
	if !m.clock().Before(res.ExpiresAt) {
		return out, ErrCodeExpired
	}
	if out.Status == statusDeactivated {
		return out, ErrNotActivatable
	}
	if out.Origin == OriginPassword && facts.SigninRevoked {
		return out, ErrSigninRevoked
	}
	return out, nil
}

// resolve hashes the code and runs the context-less lookup. It returns the hash
// as well, so the consuming statement re-uses the value that was just matched
// rather than deriving it a second time.
//
// The hash is a §4.7 secret in its own right (a bearer credential: hash →
// resolver → tenant → consumption, 00009), so it stays a local string inside
// this package and never enters a struct field, an error or a log line.
func (m *Manager) resolve(ctx context.Context, c Code) (string, db.ResolvedInvite, error) {
	hash, err := c.hash(m.hmacKey.Reveal())
	if err != nil {
		if errors.Is(err, errMalformed) {
			// A value that cannot be one of ours is indistinguishable from an
			// unknown one for the caller. Mapped, not swallowed — and NOT
			// wrapped, so the value can never travel inside an error string.
			return "", db.ResolvedInvite{}, ErrUnknownCode
		}
		return "", db.ResolvedInvite{}, fmt.Errorf("invite: %w", err)
	}
	res, err := m.data.GetInviteByCodeHash(ctx, hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", db.ResolvedInvite{}, ErrUnknownCode
		}
		// A database failure is NOT "unknown code": collapsing it would turn an
		// outage into a stream of "your link is invalid" pages with no trail.
		return "", db.ResolvedInvite{}, fmt.Errorf("invite: resolve: %w", err)
	}
	return hash, res, nil
}

// ActivationContext assembles everything the activation screens display about an
// employee — WITHOUT a code. It backs two callers: Lookup (which has just
// resolved a code) and the confirmation page, which identifies the visitor by
// their brand-new session cookie instead.
//
// Both reads run in ONE transaction, so the venue named on the page belongs to
// the employee row that was just read rather than to a snapshot taken a moment
// later. The invite half of the Context (InviteID, ExpiresAt) is left zero: this
// function knows nothing about codes, which is precisely why the confirmation
// page can use it.
//
// §4.5: both queries carry an explicit tenant_id predicate on top of RLS, and the
// location id is the one the EMPLOYEE ROW gave us — never a client-supplied
// value, which is the intent db/queries/locations.sql asks callers to honour.
func (m *Manager) ActivationContext(ctx context.Context, tenantID, employeeID uuid.UUID) (Context, error) {
	out, _, err := m.activationContext(ctx, tenantID, employeeID, uuid.Nil)
	return out, err
}

// activationContext is ActivationContext's body; with an invitation id it also reads that
// invitation's facts (GetInviteActivationFacts) in the SAME transaction -- Lookup's origin and the
// revocation label.
func (m *Manager) activationContext(ctx context.Context, tenantID, employeeID, inviteID uuid.UUID) (Context, store.GetInviteActivationFactsRow, error) {
	var facts store.GetInviteActivationFactsRow
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return Context{}, facts, errors.New("invite: activation context: tenant and employee are required")
	}
	out := Context{TenantID: tenantID, EmployeeID: employeeID}
	err := m.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if inviteID != uuid.Nil {
			var err error
			if facts, err = q.GetInviteActivationFacts(ctx, store.GetInviteActivationFactsParams{TenantID: tenantID, InviteID: inviteID}); err != nil {
				return fmt.Errorf("load invitation: %w", err)
			}
		}
		emp, err := q.GetEmployeeActivationContext(ctx, store.GetEmployeeActivationContextParams{
			TenantID:   tenantID,
			EmployeeID: employeeID,
		})
		if err != nil {
			return fmt.Errorf("load employee: %w", err)
		}
		out.FullName = emp.FullName
		out.TenantName = emp.TenantName
		out.Status = emp.Status
		if emp.LocationID == nil {
			// K-14 (migration 00037): an API-managed employee may have no home venue.
			// There is then no venue to name and no network to show; the Wi-Fi step
			// renders without one, which is its "no SSID" state already.
			return nil
		}
		out.LocationID = *emp.LocationID

		venue, err := q.GetLocationWiFi(ctx, store.GetLocationWiFiParams{
			TenantID: tenantID,
			ID:       *emp.LocationID,
		})
		if err != nil {
			return fmt.Errorf("load venue: %w", err)
		}
		out.LocationName = venue.Name
		if venue.WifiSsid != nil {
			out.WiFiSSID = *venue.WifiSsid
		}
		return nil
	})
	if err != nil {
		return out, facts, fmt.Errorf("invite: activation context: %w", err)
	}
	return out, facts, nil
}

// RecordConsent stores the employee's agreement to the activation notice on the
// invitation, bound to the browser that gave it (ADR 0026). It backs the wizard's
// POST /api/activate.
//
// IT CONSUMES NOTHING AND ACTIVATES NOBODY. The invitation stays usable, the
// employee keeps their status and no session exists afterwards; activation is the
// first NFC tap's job (Activate). What it does change is who CAN complete that
// tap: only a request carrying b.
//
// Outcomes mirror Lookup: (Context, nil) on success; a populated Context with
// ErrCodeUsed / ErrCodeCancelled / ErrCodeExpired / ErrNotActivatable when the
// statement matched nothing; ErrUnknownCode with a zero Context.
func (m *Manager) RecordConsent(ctx context.Context, c Code, b Binding) (Context, error) {
	ictx, err := m.Lookup(ctx, c)
	if err != nil {
		return ictx, err
	}
	hash, _, err := m.resolve(ctx, c)
	if err != nil {
		return ictx, err
	}
	bindingHash, err := b.hash(m.hmacKey.Reveal())
	if err != nil {
		// The handler mints the binding itself, so a malformed one is a bug in
		// this process, not something a visitor did.
		return ictx, fmt.Errorf("invite: consent: binding: %w", err)
	}
	err = m.data.WithTenant(ctx, ictx.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := store.New(tx).RecordInviteConsent(ctx, store.RecordInviteConsentParams{
			ConsentBindingHash: bindingHash,
			CodeHash:           hash,
			TenantID:           ictx.TenantID,
		})
		return e
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Lookup said usable a moment ago and the statement disagreed: the
			// invitation was spent, retired or expired in between, or the
			// employee was deactivated. Re-read so the trail names which.
			if again, lerr := m.Lookup(ctx, c); lerr != nil {
				return again, lerr
			}
			return ictx, ErrNotActivatable
		}
		return ictx, fmt.Errorf("invite: consent: %w", err)
	}
	return ictx, nil
}

// Activation is a completed activation: who was activated, where they work, and
// which invitation paid for it.
type Activation struct {
	Context
	// SecondDeviceReplaced is true when the employee was ALREADY active before
	// this activation — a new phone (or an attacker with the link). The caller
	// must revoke the older sessions; see the decision note on Activate.
	SecondDeviceReplaced bool
	// AppDevicesRevoked is how many of the person's native-app devices the consuming
	// transaction revoked (Q40 (a), the user's decision of 2026-11-14: one "who"
	// credential per person -- a browser activation signs the app out, an app
	// activation signs the browser out). Zero for a person who had none.
	AppDevicesRevoked int
	// SiblingsCancelled is how many of the person's OTHER pending invitations -- either origin -- the
	// consuming transaction retired (M16-52, ADR 0051 §2.4.5, [B-Y1]): a phone set up with one code
	// leaves no second code alive, so an employer's older link cannot set up a second phone after a
	// password sign-in did, nor a password code after the employer's link did.
	SiblingsCancelled int
}

// DeviceParams is the native-app device an app activation creates (ActivateDevice).
// PublicKey is the raw uncompressed P-256 point the request's signature was ALREADY
// verified under (appdevice.VerifyActivation) -- the proof of possession comes before
// this package is reached, and CreateAppDevice only after it (the M16-03 review).
type DeviceParams struct {
	Platform  string
	PublicKey []byte
	// Label is the coarse label ("iPhone"), or nil.
	Label *string
}

// DeviceActivation is a completed APP activation: the Activation, the device it
// created, and the browser sessions it revoked.
type DeviceActivation struct {
	Activation
	DeviceID        uuid.UUID
	SessionsRevoked int
}

// ErrDeviceKeyTaken: the app activation's key is already registered -- live or
// revoked, in any business (00108's global app_devices_key_digest_key). NOTHING was
// consumed: the 23505 rolled the whole transaction back, the invitation and the
// person's other credentials included. The app generates a NEW key pair and binds
// again (the M16-03 review: "yeni anahtar üret").
var ErrDeviceKeyTaken = errors.New("invite: this device key is already registered")

// Activate spends the code and flips the employee to 'active'. Since ADR 0026 it
// backs the FIRST NFC TAP (GET /t with a pending activation), not the consent
// form: the form only records consent (RecordConsent), and b must be the binding
// that consent was recorded with, or nothing is consumed (ErrConsentMissing).
//
// THE WHOLE OPERATION IS ONE SQL STATEMENT (store.ConsumeInviteAndActivate), so
// "this employee was activated" IMPLIES "an invitation was consumed for them",
// and N concurrent requests carrying the SAME code produce EXACTLY ONE winner
// (§4.4 shape; the reasoning is in db/queries/invites.sql and the N-goroutine
// proof lives in internal/db/invites_test.go and internal/handler).
//
// WHAT THIS FUNCTION DOES NOT DO, on purpose:
//
//   - It does NOT revoke the old sessions of a second device. It REPORTS the
//     situation (SecondDeviceReplaced) and the caller acts, because revocation
//     is a separate transaction and ordering it wrongly is destructive: revoking
//     AFTER issuing kills the session just issued (RevokeAllForEmployee kills
//     every live session of the employee, including the new one). The caller
//     must revoke FIRST, then issue.
//   - It does NOT issue the session. Same reason: separate transaction, and the
//     session layer owns that.
//
// ERROR CLASSIFICATION IS A BEST-EFFORT LABEL, NOT AN AUTHORITY. The consuming
// statement returns "0 rows" for used, expired and not-activatable alike (that
// collapse is deliberate — see invites.sql, it denies the caller an oracle). So
// when it returns nothing, this function classifies the failure from the facts
// the resolver already returned, purely so audit_log can say WHY. The visitor is
// told the same thing either way.
//
// 🔴 Q40 (a) -- THE BROWSER HALF (the user's decision of 2026-11-14): the consuming
// transaction also revokes every live native-app device of the person
// (RevokeAppDevicesForEmployee), so "activated in this browser" implies "no app
// device of theirs is live" -- one "who" credential per person. It is in the SAME
// transaction as the consumption, so a rolled-back activation revokes nothing.
// Deactivation still revokes nothing (2026-08-07): this runs only on a consumption,
// and the consuming statement refuses a deactivated person.
func (m *Manager) Activate(ctx context.Context, c Code, b Binding) (Activation, error) {
	return m.activateBrowser(ctx, c, b, nil)
}

// activateBrowser is Activate's body. first, when set, runs inside the transaction right after the
// consuming statement and before the app devices are revoked (ActivateApproved's collection,
// M16-23); its error rolls everything back. ONE body for both browser consumptions, so Q40 (a)'s
// revocation cannot be dropped from one of them alone (M16-23 audit DÜŞÜK-3).
func (m *Manager) activateBrowser(ctx context.Context, c Code, b Binding,
	first func(context.Context, *store.Queries, *Activation) error) (Activation, error) {
	return m.consume(ctx, c, b, func(ctx context.Context, q *store.Queries, out *Activation) error {
		if first != nil {
			if e := first(ctx, q, out); e != nil {
				return e
			}
		}
		ids, e := q.RevokeAppDevicesForEmployee(ctx, store.RevokeAppDevicesForEmployeeParams{
			TenantID: out.TenantID, EmployeeID: out.EmployeeID,
		})
		if e != nil {
			return fmt.Errorf("invite: revoke the app devices: %w", e)
		}
		out.AppDevicesRevoked = len(ids)
		return nil
	})
}

// ConsentBound reports whether the invitation's recorded consent belongs to b -- a READ that
// consumes nothing. It backs the app activation's non-advancing pre-check (M16-07 review): a
// request whose key never bound (or whose binding moved) is refused BEFORE sun.Verify advances the
// plaque's counter. It is not the gate: the consuming statement re-checks the binding in its own
// WHERE, so a "true" that went stale a moment later is still refused there. An unusable code or a
// malformed binding is simply false; a database failure is an error.
func (m *Manager) ConsentBound(ctx context.Context, c Code, b Binding) (bool, error) {
	hash, res, err := m.resolve(ctx, c)
	if errors.Is(err, ErrUnknownCode) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	bindingHash, err := b.hash(m.hmacKey.Reveal())
	if errors.Is(err, errMalformed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("invite: consent bound: %w", err)
	}
	var matches bool
	err = m.data.WithTenant(ctx, res.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		matches, e = store.New(tx).InviteConsentMatches(ctx, store.InviteConsentMatchesParams{
			ConsentBindingHash: bindingHash, CodeHash: hash, TenantID: res.TenantID,
		})
		return e
	})
	if err != nil {
		return false, fmt.Errorf("invite: consent bound: %w", err)
	}
	return matches, nil
}

// ActivateDevice is the APP activation (ADR 0045 §2.3, M16-07): Activate's consumption
// -- the same statement, the same binding rule, the same classification -- and, IN THE
// SAME TRANSACTION, Q40 (a)'s app half and the device's birth:
//
//	consume       the code and the binding the app's bind recorded (one statement)
//	sessions      every live browser session of the person is revoked
//	              (RevokeSessionsForEmployee): one "who" credential per person
//	app devices   every live app device of the person is revoked too -- a new phone
//	              replaces the old one, as ADR 0026's second device does
//	device        CreateAppDevice: the new device, born ACTIVE (00108)
//
// One transaction, so either all of it happened or none: a 23505 on the key
// (ErrDeviceKeyTaken) rolls the consumption back with the revocations, and the person
// keeps the credentials they had. Order inside it is load-bearing twice:
//
//   - the revocations run BEFORE the insert, so the new device is not among the revoked;
//   - the LOCK ORDER is M16-09's for a sign-out that reaches both credential types --
//     sessions, then devices, then nonces (RevokeAppDevicesForEmployee takes the device rows
//     and then deletes their nonces in the same statement) -- so an activation that swaps the
//     credential type and a manager's "Sign out their phones" for the same person queue on
//     the same first row instead of each holding what the other waits for (main-session
//     decision, 2026-11-14). The consumption before them locks the invitation and the
//     employee row, which a sign-out does not write.
//
// The caller has verified the request's signature under d.PublicKey before calling
// (appdevice.VerifyActivation); this function does not see a signature.
func (m *Manager) ActivateDevice(ctx context.Context, c Code, b Binding, d DeviceParams) (DeviceActivation, error) {
	return m.activateDevice(ctx, c, b, d, nil)
}

// activateDevice is ActivateDevice's body. first, when set, runs inside the transaction right after
// the consuming statement and before the revocations (ActivateDeviceApproved's collection, M16-23);
// its error rolls everything back like any other continuation error.
func (m *Manager) activateDevice(ctx context.Context, c Code, b Binding, d DeviceParams,
	first func(context.Context, *store.Queries, *Activation) error) (DeviceActivation, error) {
	var (
		deviceID uuid.UUID
		sessions int
	)
	act, err := m.consume(ctx, c, b, func(ctx context.Context, q *store.Queries, out *Activation) error {
		if first != nil {
			if e := first(ctx, q, out); e != nil {
				return e
			}
		}
		sids, e := q.RevokeSessionsForEmployee(ctx, store.RevokeSessionsForEmployeeParams{
			TenantID: out.TenantID, EmployeeID: out.EmployeeID,
		})
		if e != nil {
			return fmt.Errorf("invite: revoke the sessions: %w", e)
		}
		sessions = len(sids)
		ids, e := q.RevokeAppDevicesForEmployee(ctx, store.RevokeAppDevicesForEmployeeParams{
			TenantID: out.TenantID, EmployeeID: out.EmployeeID,
		})
		if e != nil {
			return fmt.Errorf("invite: revoke the app devices: %w", e)
		}
		out.AppDevicesRevoked = len(ids)
		row, e := q.CreateAppDevice(ctx, store.CreateAppDeviceParams{
			TenantID:    out.TenantID,
			EmployeeID:  out.EmployeeID,
			Platform:    d.Platform,
			PublicKey:   d.PublicKey,
			DeviceLabel: d.Label,
		})
		if e != nil {
			var pg *pgconn.PgError
			if errors.As(e, &pg) && pg.Code == "23505" && pg.ConstraintName == "app_devices_key_digest_key" {
				return ErrDeviceKeyTaken
			}
			return fmt.Errorf("invite: create the app device: %w", e)
		}
		deviceID = row.ID
		return nil
	})
	if err != nil {
		return DeviceActivation{Activation: act}, err
	}
	return DeviceActivation{Activation: act, DeviceID: deviceID, SessionsRevoked: sessions}, nil
}

// afterConsumeError marks an error returned by consume's continuation, so it is never
// mistaken for the consuming statement's "0 rows" (pgx.ErrNoRows) and classified as a
// refused code.
type afterConsumeError struct{ err error }

func (e afterConsumeError) Error() string { return e.err.Error() }
func (e afterConsumeError) Unwrap() error { return e.err }

// consume is Activate's body, shared with ActivateDevice: the resolver, the label read,
// the ONE consuming statement, the retirement of the person's other invitations, and then -- in the
// same transaction, only after a row was consumed -- the caller's continuation. A continuation error
// rolls the whole transaction back (the invitation survives) and is returned as is.
//
// 🔴 EVERY COMPLETION PATH PASSES THROUGH HERE, AND THE SIBLINGS DIE HERE (M16-52, ADR 0051 §2.4.5,
// [B-Y1]). Right after ConsumeInviteAndActivate, in the same transaction, CancelPendingInvitesForEmployee
// retires every OTHER spendable invitation of the person, whatever its origin: the browser's plaque and
// live QR (Activate), a manager's approval (ActivateApproved), the app's (ActivateDevice,
// ActivateDeviceApproved) -- all of them are consume. TestConsume_EveryCompletionRetiresTheSiblings
// (H52-n) reads this package to hold it: consume is the only caller of the consuming statement, and it
// calls the retirement after it. The consuming statement itself refuses a password sign-in's code while
// the person's app sign-in is revoked, and clears that revocation when it spends an employer's code.
//
// A DEADLOCK IS RETRIED AS A WHOLE (consumeAttempts). The retirement locks the person's other pending
// invitations after the consumption locked this one; a manager's press for the same person locks them
// the other way round (IssueAndDeliver cancels first), so the two can meet in a cycle Postgres breaks by
// aborting one. Nothing of an aborted attempt committed, so it runs again.
func (m *Manager) consume(ctx context.Context, c Code, b Binding, after func(ctx context.Context, q *store.Queries, out *Activation) error) (Activation, error) {
	hash, res, err := m.resolve(ctx, c)
	if err != nil {
		return Activation{}, err
	}
	// A binding that cannot be one of ours is not an attack worth a distinct
	// answer: it simply cannot match, so it is classified like a missing consent
	// rather than surfaced as an internal error.
	bindingHash, bErr := b.hash(m.hmacKey.Reveal())
	if bErr != nil && !errors.Is(bErr, errMalformed) {
		return Activation{}, fmt.Errorf("invite: activate: %w", bErr)
	}

	var (
		out            Activation
		consumed       store.ConsumeInviteAndActivateRow
		priorStatus    string
		facts          store.GetInviteActivationFactsRow
		consentMatched bool
	)
	for attempt := 1; ; attempt++ {
		out = Activation{Context: Context{
			TenantID:   res.TenantID,
			EmployeeID: res.EmployeeID,
			InviteID:   res.ID,
			ExpiresAt:  res.ExpiresAt,
		}}
		consentMatched = false
		err = m.data.WithTenant(ctx, res.TenantID, func(ctx context.Context, tx pgx.Tx) error {
			q := store.New(tx)
			// The prior status is read INSIDE the same transaction as the
			// consumption, so it describes the row the statement is about to act on.
			// It is not a gate: it decides only whether the caller revokes older
			// sessions afterwards. A concurrent change between this read and the
			// UPDATE can at worst cause an unnecessary revocation, which is
			// fail-closed (the employee re-activates or taps again).
			emp, e := q.GetEmployeeActivationContext(ctx, store.GetEmployeeActivationContextParams{
				TenantID:   res.TenantID,
				EmployeeID: res.EmployeeID,
			})
			if e != nil {
				return fmt.Errorf("invite: load employee: %w", e)
			}
			priorStatus = emp.Status
			out.FullName = emp.FullName
			out.TenantName = emp.TenantName
			// K-14: no home venue means no venue to name (ActivationContext's note).
			if emp.LocationID != nil {
				out.LocationID = *emp.LocationID

				venue, e := q.GetLocationWiFi(ctx, store.GetLocationWiFiParams{
					TenantID: res.TenantID,
					ID:       *emp.LocationID,
				})
				if e != nil {
					return fmt.Errorf("invite: load venue: %w", e)
				}
				out.LocationName = venue.Name
				if venue.WifiSsid != nil {
					out.WiFiSSID = *venue.WifiSsid
				}
			}
			// LABEL ONLY, like the consent read below: the invitation's origin and whether the person's
			// app sign-in is revoked (ErrSigninRevoked). The consuming statement is the gate.
			if facts, e = q.GetInviteActivationFacts(ctx, store.GetInviteActivationFactsParams{
				TenantID: res.TenantID, InviteID: res.ID,
			}); e != nil {
				return fmt.Errorf("invite: load invitation: %w", e)
			}
			out.Origin = facts.Origin

			// LABEL ONLY, read before the consumption in the same transaction: whether
			// the consent on the row belongs to this binding. Nothing branches on it
			// before the UPDATE — the UPDATE's own WHERE is the gate (ADR 0026).
			if bindingHash != "" {
				consentMatched, e = q.InviteConsentMatches(ctx, store.InviteConsentMatchesParams{
					ConsentBindingHash: bindingHash,
					CodeHash:           hash,
					TenantID:           res.TenantID,
				})
				if e != nil {
					return fmt.Errorf("invite: read consent: %w", e)
				}
			}
			if bindingHash == "" {
				// No usable binding: nothing can match, and the statement is not run
				// with an empty hash (which the shape CHECK would make unmatchable
				// anyway). Rolled back like any other refusal.
				return pgx.ErrNoRows
			}

			consumed, e = q.ConsumeInviteAndActivate(ctx, store.ConsumeInviteAndActivateParams{
				TenantID:           res.TenantID,
				CodeHash:           hash,
				ConsentBindingHash: bindingHash,
			})
			// The error is PROPAGATED, never swallowed. db/queries/invites.sql spells
			// out why: a caller that swallows it and commits spends the code in the
			// one narrow race the file documents. Propagating rolls the transaction
			// back and the invitation survives.
			if e != nil {
				return e
			}
			// THE SIBLINGS, right after the consumption and in its transaction (this function's note).
			// The spent invitation is not among them: its used_at is set.
			siblings, e := q.CancelPendingInvitesForEmployee(ctx, store.CancelPendingInvitesForEmployeeParams{
				TenantID:   res.TenantID,
				EmployeeID: res.EmployeeID,
			})
			if e != nil {
				return afterConsumeError{err: fmt.Errorf("invite: retire the other invitations: %w", e)}
			}
			out.SiblingsCancelled = len(siblings)
			if after != nil {
				if e := after(ctx, q, &out); e != nil {
					return afterConsumeError{err: e}
				}
			}
			return nil
		})
		if !isDeadlock(err) || attempt == consumeAttempts {
			break
		}
	}
	var ae afterConsumeError
	if errors.As(err, &ae) {
		if errors.Is(ae.err, ErrDeviceKeyTaken) {
			return out, ErrDeviceKeyTaken
		}
		return out, fmt.Errorf("invite: activate: %w", ae.err)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			out.Status = priorStatus
			return out, m.classify(res, priorStatus, consentMatched, facts)
		}
		return out, fmt.Errorf("invite: activate: %w", err)
	}

	out.Status = consumed.Status
	out.FullName = consumed.FullName
	out.LocationID = uuid.Nil
	if consumed.LocationID != nil {
		out.LocationID = *consumed.LocationID
	}
	out.InviteID = consumed.InviteID
	out.Origin = consumed.Origin
	out.SecondDeviceReplaced = priorStatus == statusActive
	return out, nil
}

// consumeAttempts bounds consume's deadlock retries (tenant.SignOutPhones' number).
const consumeAttempts = 3

// isDeadlock reports a 40P01 anywhere in err's chain.
func isDeadlock(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40P01"
}

// classify labels a failed consumption for the audit trail. See Activate.
//
// The order is "what would a reader most want to know": a replayed code is
// reported as a replay even if it has since expired, because the replay is the
// interesting event. priorStatus is the status read inside the same transaction,
// so it distinguishes the ordinary refusal (a deactivated employee, which
// migration 00009 blocks structurally) from the residual race in invites.sql —
// the two produce the same error but not the same story, and only the second one
// should ever make anybody worry.
func (m *Manager) classify(res db.ResolvedInvite, priorStatus string, consentMatched bool, facts store.GetInviteActivationFactsRow) error {
	switch {
	case res.UsedAt != nil:
		return ErrCodeUsed
	case res.CancelledAt != nil:
		// A SUPERSEDED LINK. Same order as Lookup's, and the same reason: this is the
		// label an investigator wants, because it is the only signal that a retired
		// credential was presented at all.
		return ErrCodeCancelled
	case !m.clock().Before(res.ExpiresAt):
		return ErrCodeExpired
	case priorStatus == statusDeactivated:
		return ErrNotActivatable
	case facts.Origin == OriginPassword && facts.SigninRevoked:
		// A password sign-in's code after the person's "Delete my account" (M16-52): the consuming
		// statement refused it. After the deactivation, which is the graver story.
		return ErrSigninRevoked
	case !consentMatched:
		// Usable invitation, activatable employee, but no consent from THIS
		// browser (ADR 0026). Checked after the employee's state because a
		// deactivated person's refusal is the more important story.
		return ErrConsentMissing
	default:
		// Usable invite, activatable employee, and still zero rows: the
		// deactivation-mid-statement window documented in db/queries/invites.sql.
		return ErrNotActivatable
	}
}
