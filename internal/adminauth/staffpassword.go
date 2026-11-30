package adminauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

// THE STAFF APP PASSWORD (M16-51, ADR 0051 §2.2, §2.3; migration 00118).
//
// An employee of a business the sign-in is open to (TAPPA_STAFF_PASSWORD_TENANTS, and the owner's switch)
// sets an app password from an e-mailed link: ONE flow for the first password and for a forgotten one.
//
//   - REQUEST (POST /app/v1/password/request, unauthenticated): the address goes to 00118's resolver,
//     which names at most three people in the oldest businesses first; each is re-read in its own business
//     under that business's lock, and gets a link only if nothing changed, they hold no live link, and the
//     business's and the person's budgets allow it. The answer to the requester is the same whatever
//     happened (internal/handler).
//   - THE LINK carries the business's id and 32 random bytes; the database keeps only its HMAC, under a key
//     DERIVED from TAPPA_SESSION_HMAC_KEY (no new secret: deriveInviteKey's pattern, its own label -- so a
//     rotation of the session key kills every live link, an hour's worth at most). It lives an hour and
//     goes to the address the business stores.
//   - SET (POST /staff/password): the chosen password is checked and hashed BEFORE the link is looked up
//     (Resets.Consume's order: the bcrypt cost says nothing about whether a link exists), then ONE
//     transaction, under the business's invitation lock: the link spent, the person's other links revoked,
//     the digest written with the address it belongs to, and every pending invitation a password sign-in
//     issued cancelled -- so a code the old password bought cannot finish setting up a phone afterwards.
//
// WHAT NEVER LEAVES THIS FILE: the token (StaffPasswordToken cannot print itself), the password (only its
// digest goes to the database, which tappa_app cannot read back), the address (personal data -- no error
// and no log line carries it).

// The link's shape and life.
const (
	// StaffPasswordLinkTTL is how long a link works (ADR 0051 §2.3.4); 00118's CHECK refuses longer.
	StaffPasswordLinkTTL = time.Hour
	// StaffPasswordPath is where the link opens (internal/handler mounts it, env-gated); StaffPasswordParam
	// is its one query parameter.
	StaffPasswordPath  = "/staff/password"
	StaffPasswordParam = "t"

	staffTokenSecretBytes = 32
	// staffTokenLen is the base64url (unpadded) length of the business's 16 bytes and the 32 random ones.
	staffTokenLen     = 64
	staffLinkRedacted = "adminauth.StaffPasswordToken(redacted)"
	// staffLinkKeyLabel derives this flow's HMAC key from the session key, apart from every other link's
	// (admininvite.go:64, signupclaim.go:68 -- the label form the card names).
	staffLinkKeyLabel = "tappa/staff-password-link/v1/key-derivation"
)

// The link budgets (ADR 0051 §2.5), counted from the links themselves under the business's lock.
const (
	StaffLinkTenantHourLimit = 10
	StaffLinkTenantDayLimit  = 30
	StaffLinkPersonHourLimit = 1
	StaffLinkPersonDayLimit  = 3
)

// maxStaffEmailBytes bounds the address a request may carry before anything reads it (the column's own
// CHECK on the links is 254).
const maxStaffEmailBytes = 254

// Why a person the resolver named got no link. Fixed words: the handler logs them with ids, never the
// address.
const (
	StaffLinkSkipChanged      = "the person or the business changed since the resolver read it"
	StaffLinkSkipLive         = "the person already holds a live link"
	StaffLinkSkipTenantBudget = "the business's link budget is spent"
	StaffLinkSkipPersonBudget = "the person's link budget is spent"
	StaffLinkSkipProcess      = "this process's link budget is spent"
	StaffLinkSkipStalled      = "the business's lock could not be taken in time"
)

var (
	// ErrStaffLinkUnusable is every way a link cannot set a password: malformed, unknown, spent, revoked,
	// expired, its address no longer the person's, the person deactivated or their app sign-in revoked.
	// One error: the page is reachable without credentials (ErrResetUnusable's reason).
	ErrStaffLinkUnusable = errors.New("adminauth: the staff link cannot be used")
)

// StaffPasswordToken is a raw link token in transit. The zero value is safe to hold and to print.
type StaffPasswordToken struct{ v *string }

var (
	_ fmt.Formatter          = StaffPasswordToken{}
	_ fmt.Stringer           = StaffPasswordToken{}
	_ fmt.GoStringer         = StaffPasswordToken{}
	_ slog.LogValuer         = StaffPasswordToken{}
	_ encoding.TextMarshaler = StaffPasswordToken{}
)

// ParseStaffPasswordToken wraps an untrusted string (the value out of a link). It does not validate.
func ParseStaffPasswordToken(v string) StaffPasswordToken { return StaffPasswordToken{v: &v} }

func (t StaffPasswordToken) reveal() string {
	if t.v == nil {
		return ""
	}
	return *t.v
}

// Format redacts every verb.
func (StaffPasswordToken) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(staffLinkRedacted)) }

// String redacts.
func (StaffPasswordToken) String() string { return staffLinkRedacted }

// GoString redacts.
func (StaffPasswordToken) GoString() string { return staffLinkRedacted }

// LogValue redacts.
func (StaffPasswordToken) LogValue() slog.Value { return slog.StringValue(staffLinkRedacted) }

// MarshalText redacts.
func (StaffPasswordToken) MarshalText() ([]byte, error) { return []byte(staffLinkRedacted), nil }

// newStaffPasswordToken draws a token for a business: its id, then the secret.
func newStaffPasswordToken(tenantID uuid.UUID) (StaffPasswordToken, error) {
	b := make([]byte, 16+staffTokenSecretBytes)
	copy(b, tenantID[:])
	if _, err := rand.Read(b[16:]); err != nil {
		return StaffPasswordToken{}, fmt.Errorf("adminauth: read randomness: %w", err)
	}
	return ParseStaffPasswordToken(base64.RawURLEncoding.EncodeToString(b)), nil
}

// open reads a token: the business it names and the 64-hex HMAC employee_password_links.token_hash
// stores. A junk value is refused here, before any database work.
func (t StaffPasswordToken) open(key []byte) (uuid.UUID, string, error) {
	if len(key) != hmacKeyLen {
		return uuid.Nil, "", fmt.Errorf("adminauth: hmac key must be %d bytes, got %d", hmacKeyLen, len(key))
	}
	v := t.reveal()
	if len(v) != staffTokenLen {
		return uuid.Nil, "", ErrStaffLinkUnusable
	}
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || len(raw) != 16+staffTokenSecretBytes {
		return uuid.Nil, "", ErrStaffLinkUnusable
	}
	tenantID, err := uuid.FromBytes(raw[:16])
	if err != nil || tenantID == uuid.Nil {
		return uuid.Nil, "", ErrStaffLinkUnusable
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(v)) // hash writes never fail (documented)
	return tenantID, hex.EncodeToString(mac.Sum(nil)), nil
}

func deriveStaffLinkKey(sessionKey []byte) ([]byte, error) {
	if len(sessionKey) != hmacKeyLen {
		return nil, fmt.Errorf("adminauth: hmac key must be %d bytes, got %d", hmacKeyLen, len(sessionKey))
	}
	m := hmac.New(sha256.New, sessionKey)
	_, _ = m.Write([]byte(staffLinkKeyLabel)) // hash writes never fail (documented)
	return m.Sum(nil), nil
}

// StaffPasswordDatabase is the narrow slice of *db.DB this flow needs, declared at the consumer (§7).
type StaffPasswordDatabase interface {
	ResolveStaffPasswordTargets(ctx context.Context, email string, tenants []uuid.UUID, all bool) ([]db.StaffPasswordTarget, error)
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

var _ StaffPasswordDatabase = (*db.DB)(nil)

// StaffPasswords requests links and sets passwords. Dependencies are struct fields (§7).
type StaffPasswords struct {
	data    StaffPasswordDatabase
	linkKey config.Key
	scope   config.StaffPasswordTenants
	ttl     time.Duration
	// digest is bcrypt (Hash) in production; a field for the tests' sake (Resets.digest's reason).
	digest func(password string) (string, error)
	// gate is the process-wide ceiling on password work (workgate.go, backlog T86).
	gate *WorkGate
}

// NewStaffPasswords builds the flow; it refuses a wrong-sized key.
func NewStaffPasswords(data StaffPasswordDatabase, cfg *config.Config, opts ...Option) (*StaffPasswords, error) {
	if data == nil {
		return nil, errors.New("adminauth: nil database")
	}
	if cfg == nil {
		return nil, errors.New("adminauth: nil config")
	}
	key, err := deriveStaffLinkKey(cfg.SessionHMACKey.Reveal())
	if err != nil {
		return nil, err
	}
	return &StaffPasswords{data: data, linkKey: config.NewKey(key), scope: cfg.StaffPasswordTenants,
		ttl: StaffPasswordLinkTTL, digest: Hash, gate: gateOf(opts)}, nil
}

// Enabled reports whether the sign-in is open to any business (TAPPA_STAFF_PASSWORD_TENANTS non-empty):
// the three routes exist only then.
func (s *StaffPasswords) Enabled() bool { return s.scope.Enabled() }

// StaffLinkGrant is one link just minted: the token (it cannot print itself), where it goes and what the
// e-mail may say. Recipient is the address the business stores -- never the request's spelling.
type StaffLinkGrant struct {
	LinkID, TenantID, EmployeeID uuid.UUID
	Token                        StaffPasswordToken
	Recipient                    string
	ExpiresAt                    time.Time
	// EmployeeName and BusinessName may be printed only for a VIES-verified business (BusinessVerified;
	// ADR 0051 §2.3.6 -- internal/handler's letter gates them again).
	EmployeeName, BusinessName string
	BusinessVerified           bool
}

// Link renders the link (never logged, never stored, handed to the one recipient).
func (g StaffLinkGrant) Link(baseURL string) string {
	return strings.TrimRight(baseURL, "/") + StaffPasswordPath + "?" + StaffPasswordParam + "=" + g.Token.reveal()
}

// StaffLinkSkip is a person the resolver named who got no link, and why (a StaffLinkSkip* constant).
type StaffLinkSkip struct {
	TenantID, EmployeeID uuid.UUID
	Reason               string
}

// StaffLinkRequest is what one request did: the links minted and the people skipped.
type StaffLinkRequest struct {
	Grants  []StaffLinkGrant
	Skipped []StaffLinkSkip
}

// StaffLinkAdmit is the caller's in-memory budget for one mint (the process's 100 an hour, ADR 0051 §2.5),
// asked LAST, after every database gate, inside the minting transaction. ok false: no link. settle is
// called once the transaction is over -- kept true when the link committed, false when it rolled back (the
// unit goes back: a mint that did not happen spends nothing).
type StaffLinkAdmit func() (settle func(kept bool), ok bool)

// staffLinkLockWait bounds the wait for one business's lock: behind it, the request skips that person
// rather than hold the requester past the answer's band.
const staffLinkLockWait = 150 * time.Millisecond

// RequestLinks mints a link for each person the address belongs to who may have one. An unknown address,
// a malformed one and an address with nobody to send to are the same empty answer; only a database
// failure is an error.
func (s *StaffPasswords) RequestLinks(ctx context.Context, email string, admit StaffLinkAdmit) (StaffLinkRequest, error) {
	var out StaffLinkRequest
	email = strings.TrimSpace(email)
	if !s.scope.Enabled() || email == "" || len(email) > maxStaffEmailBytes || !strings.Contains(email, "@") {
		return out, nil
	}
	targets, err := s.data.ResolveStaffPasswordTargets(ctx, email, s.scope.IDs(), s.scope.All())
	if err != nil {
		return out, fmt.Errorf("adminauth: request staff links: %w", err)
	}
	for _, t := range targets {
		g, skip, err := s.mint(ctx, t, email, admit)
		switch {
		case err != nil:
			return out, fmt.Errorf("adminauth: request staff links: %w", err)
		case skip != "":
			out.Skipped = append(out.Skipped, StaffLinkSkip{TenantID: t.TenantID, EmployeeID: t.EmployeeID, Reason: skip})
		default:
			out.Grants = append(out.Grants, g)
		}
	}
	return out, nil
}

// mint is one person's turn, in their business's own transaction.
func (s *StaffPasswords) mint(ctx context.Context, t db.StaffPasswordTarget, email string, admit StaffLinkAdmit) (StaffLinkGrant, string, error) {
	var (
		g      StaffLinkGrant
		skip   string
		settle func(bool)
	)
	err := s.data.WithTenant(ctx, t.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := db.BoundLockWaits(ctx, tx, staffLinkLockWait); e != nil {
			return e
		}
		q := store.New(tx)
		if e := q.LockTenantForStaffPasswordLimits(ctx, t.TenantID); e != nil {
			if db.LockWaitExpired(e) {
				skip = StaffLinkSkipStalled
				return errStaffSkip
			}
			return e
		}
		row, e := q.GetStaffPasswordTarget(ctx, store.GetStaffPasswordTargetParams{TenantID: t.TenantID, EmployeeID: t.EmployeeID, Email: email})
		if errors.Is(e, pgx.ErrNoRows) {
			skip = StaffLinkSkipChanged
			return errStaffSkip
		}
		if e != nil {
			return e
		}
		live, e := q.HasLiveStaffPasswordLink(ctx, store.HasLiveStaffPasswordLinkParams{TenantID: t.TenantID, EmployeeID: t.EmployeeID})
		if e != nil {
			return e
		}
		if live {
			skip = StaffLinkSkipLive
			return errStaffSkip
		}
		biz, e := q.CountStaffPasswordLinksForTenant(ctx, t.TenantID)
		if e != nil {
			return e
		}
		if biz.LastHour >= StaffLinkTenantHourLimit || biz.LastDay >= StaffLinkTenantDayLimit {
			skip = StaffLinkSkipTenantBudget
			return errStaffSkip
		}
		person, e := q.CountStaffPasswordLinksForEmployee(ctx, store.CountStaffPasswordLinksForEmployeeParams{TenantID: t.TenantID, EmployeeID: t.EmployeeID})
		if e != nil {
			return e
		}
		if person.LastHour >= StaffLinkPersonHourLimit || person.LastDay >= StaffLinkPersonDayLimit {
			skip = StaffLinkSkipPersonBudget
			return errStaffSkip
		}
		if admit != nil {
			var ok bool
			if settle, ok = admit(); !ok {
				skip = StaffLinkSkipProcess
				return errStaffSkip
			}
		}
		if _, e := q.RevokeExpiredStaffPasswordLinks(ctx, store.RevokeExpiredStaffPasswordLinksParams{TenantID: t.TenantID, EmployeeID: t.EmployeeID}); e != nil {
			return e
		}
		token, e := newStaffPasswordToken(t.TenantID)
		if e != nil {
			return e
		}
		_, hash, e := token.open(s.linkKey.Reveal())
		if e != nil {
			return e
		}
		link, e := q.CreateStaffPasswordLink(ctx, store.CreateStaffPasswordLinkParams{
			TokenHash: hash, TtlSeconds: int32(s.ttl / time.Second), TenantID: t.TenantID, EmployeeID: t.EmployeeID,
		})
		if e != nil {
			return e
		}
		g = StaffLinkGrant{
			LinkID: link.ID, TenantID: t.TenantID, EmployeeID: t.EmployeeID, Token: token,
			Recipient: link.LinkEmail, ExpiresAt: link.ExpiresAt,
			EmployeeName: row.FullName, BusinessName: row.BusinessName,
			BusinessVerified: row.VatVerified != nil && *row.VatVerified,
		}
		return nil
	})
	if settle != nil {
		settle(err == nil)
	}
	if errors.Is(err, errStaffSkip) {
		return StaffLinkGrant{}, skip, nil
	}
	if err != nil {
		return StaffLinkGrant{}, "", err
	}
	return g, "", nil
}

// errStaffSkip rolls a turn back without an error to report: skip says why.
var errStaffSkip = errors.New("adminauth: staff link skipped")

// Withdraw deletes a link that could not be handed to its sender (WithdrawStaffPasswordLink): the
// business's and the person's link budgets get it back, so the person may ask again at once.
func (s *StaffPasswords) Withdraw(ctx context.Context, g StaffLinkGrant) error {
	err := s.data.WithTenant(ctx, g.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := store.New(tx).WithdrawStaffPasswordLink(ctx, store.WithdrawStaffPasswordLinkParams{TenantID: g.TenantID, ID: g.LinkID})
		return e
	})
	if err != nil {
		return fmt.Errorf("adminauth: withdraw a staff link: %w", err)
	}
	return nil
}

// StaffPasswordSet is a password just set: whose, by which link, and how many pending invitations of a
// password sign-in it cancelled.
type StaffPasswordSet struct {
	TenantID, EmployeeID, LinkID uuid.UUID
	CancelledInvites             int
}

// StaffLinkRefusal is a link that resolved in its business but could not be used: the facts for the
// trail (the page shows one sentence whatever they are).
type StaffLinkRefusal struct {
	TenantID, EmployeeID, LinkID uuid.UUID
	// Reason is fixed words: spent, revoked or expired; the address changed; the person not allowed.
	Reason string
}

// The refusal reasons a resolved link can carry.
const (
	StaffLinkRefusedDead    = "the link was used, revoked or has expired"
	StaffLinkRefusedAddress = "the address the link went to is no longer the employee's"
	StaffLinkRefusedPerson  = "the employee is deactivated or their app sign-in is revoked"
)

// SetPassword spends a link and sets the person's app password. The password is checked first (a policy
// error: CheckStaffPassword's), then hashed inside the work gate (ErrBusy: nothing was looked up), and
// only then is the link looked up -- so a known and an unknown link cost the same. Every unusable link is
// ErrStaffLinkUnusable; when it resolved in its business the refusal's facts come back beside it.
func (s *StaffPasswords) SetPassword(ctx context.Context, t StaffPasswordToken, chosen string) (StaffPasswordSet, *StaffLinkRefusal, error) {
	tenantID, hash, err := t.open(s.linkKey.Reveal())
	if err != nil {
		return StaffPasswordSet{}, nil, ErrStaffLinkUnusable
	}
	if err := CheckStaffPassword(chosen); err != nil {
		return StaffPasswordSet{}, nil, err
	}
	release, err := s.gate.enter(ctx)
	if err != nil {
		return StaffPasswordSet{}, nil, err
	}
	digest, err := s.digest(chosen)
	release()
	if err != nil {
		return StaffPasswordSet{}, nil, fmt.Errorf("adminauth: set a staff app sign-in: %w", err)
	}
	var (
		set     = StaffPasswordSet{TenantID: tenantID}
		refusal *StaffLinkRefusal
	)
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		// The invitation lock (ADR 0051 §2.3.5, [A2-A18]): M16-52's password invitation is issued under it,
		// so a concurrent issue either finishes first and is cancelled below, or comes after and sees the
		// new digest.
		if e := q.LockTenantForInviteLimits(ctx, tenantID); e != nil {
			return e
		}
		link, e := q.GetStaffPasswordLinkForUse(ctx, store.GetStaffPasswordLinkForUseParams{TenantID: tenantID, TokenHash: hash})
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrStaffLinkUnusable
		}
		if e != nil {
			return e
		}
		refuse := func(reason string) error {
			refusal = &StaffLinkRefusal{TenantID: tenantID, EmployeeID: link.EmployeeID, LinkID: link.ID, Reason: reason}
			return ErrStaffLinkUnusable
		}
		switch {
		case !link.Live:
			return refuse(StaffLinkRefusedDead)
		case !link.AddressHolds:
			return refuse(StaffLinkRefusedAddress)
		case !link.PersonAllowed:
			return refuse(StaffLinkRefusedPerson)
		}
		if _, e := q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: tenantID, ID: link.ID}); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return refuse(StaffLinkRefusedDead)
			}
			return e
		}
		if _, e := q.RevokeOtherStaffPasswordLinks(ctx, store.RevokeOtherStaffPasswordLinksParams{
			TenantID: tenantID, EmployeeID: link.EmployeeID, KeepID: link.ID,
		}); e != nil {
			return e
		}
		// The digest is bound to the address the LINK went to (link_email), never a fresh read of the
		// employee's address: a change committed since the check above leaves a dead password, not one
		// bound to the new address ([B2-H2]; db/queries/staffpasswords.sql).
		n, e := q.UpdateEmployeePassword(ctx, store.UpdateEmployeePasswordParams{Digest: digest, TenantID: tenantID, EmployeeID: link.EmployeeID, LinkID: link.ID})
		if e != nil {
			return e
		}
		if n == 0 {
			if n, e = q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: digest, TenantID: tenantID, EmployeeID: link.EmployeeID, LinkID: link.ID}); e != nil {
				return e
			}
		}
		if n != 1 {
			return fmt.Errorf("write the digest: %d rows, want 1", n)
		}
		cancelled, e := q.CancelPendingPasswordInvitesForEmployee(ctx, store.CancelPendingPasswordInvitesForEmployeeParams{
			TenantID: tenantID, EmployeeID: link.EmployeeID,
		})
		if e != nil {
			return e
		}
		set.EmployeeID, set.LinkID, set.CancelledInvites = link.EmployeeID, link.ID, len(cancelled)
		return nil
	})
	switch {
	case errors.Is(err, ErrStaffLinkUnusable):
		return StaffPasswordSet{}, refusal, ErrStaffLinkUnusable
	case err != nil:
		return StaffPasswordSet{}, nil, fmt.Errorf("adminauth: set a staff app sign-in: %w", err)
	}
	return set, nil, nil
}

// StaffNoticeRecipient is whom a person notice goes to, read when it is sent: the address the business
// stores now ("" when there is none), the person's name and the business's, and its VIES verdict. Timezone
// is the business's zone name, read only for an administrator's notice (NoticeAdmin).
type StaffNoticeRecipient struct {
	Email, EmployeeName, BusinessName string
	BusinessVerified                  bool
	Timezone                          string
}

// NoticeAdmin reads a person notice's recipient when the person is an ADMINISTRATOR of the business (the
// business deletion receipt, M16-55): the row's address now, the business's name, VIES verdict and zone. No
// person's name is read (the letter names none). A row that is gone is pgx.ErrNoRows, wrapped.
func (s *StaffPasswords) NoticeAdmin(ctx context.Context, tenantID, adminUserID uuid.UUID) (StaffNoticeRecipient, error) {
	var out StaffNoticeRecipient
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		row, e := store.New(tx).GetAdminNoticeRecipient(ctx, store.GetAdminNoticeRecipientParams{TenantID: tenantID, AdminUserID: adminUserID})
		if e != nil {
			return e
		}
		out = StaffNoticeRecipient{BusinessName: row.BusinessName, BusinessVerified: row.VatVerified != nil && *row.VatVerified,
			Timezone: row.Timezone}
		if row.Email != nil {
			out.Email = *row.Email
		}
		return nil
	})
	if err != nil {
		return StaffNoticeRecipient{}, fmt.Errorf("adminauth: read an administrator notice's recipient: %w", err)
	}
	return out, nil
}

// NoticePerson reads a person notice's recipient inside their business (internal/handler's
// personNotices). A person who is gone is pgx.ErrNoRows, wrapped.
func (s *StaffPasswords) NoticePerson(ctx context.Context, tenantID, employeeID uuid.UUID) (StaffNoticeRecipient, error) {
	var out StaffNoticeRecipient
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		row, e := store.New(tx).GetStaffNoticeRecipient(ctx, store.GetStaffNoticeRecipientParams{TenantID: tenantID, EmployeeID: employeeID})
		if e != nil {
			return e
		}
		out = StaffNoticeRecipient{Email: row.Email, EmployeeName: row.FullName, BusinessName: row.BusinessName,
			BusinessVerified: row.VatVerified != nil && *row.VatVerified}
		return nil
	})
	if err != nil {
		return StaffNoticeRecipient{}, fmt.Errorf("adminauth: read a person notice's recipient: %w", err)
	}
	return out, nil
}
