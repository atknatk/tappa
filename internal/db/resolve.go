package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Tenant resolution (ADR 0002 madde 7) -- the ONLY lookups that run WITHOUT a
// tenant context, because the tenant is the RESULT of the lookup, not an input.
// They run context-less on the raw pool (NOT through WithTenant / not the
// tenant-scoped store): a tap arrives with only a tag uid or a session token
// hash, an activation with only an invite code, and none of the three carries a
// tenant. After these resolve, the caller reads the tenant off the result and
// runs everything else inside WithTenant.
//
// There are SEVEN of them (M5-02 added the invite one, M6-01 phase A the two admin
// ones, M7-04 phase A the password-reset one, M11 API-3 the API-key one; ADR 0002 madde 7
// was written when there were two and carries dated update notes). The count is not the guarantee -- the five
// normative constraints are, and each accessor here meets them: key-only input, a
// bounded result underwritten by a UNIQUE index rather than by the function body, a
// fixed column list with no SELECT * surface, EXECUTE granted to tappa_app alone with
// no cross-tenant SELECT on the tables, and no naive "show rows when the context is
// NULL" RLS branch anywhere. "There are already five" is not an argument for a sixth
// (the ADR says so in as many words); the sixth re-earns all five and
// TestResolvePasswordReset_SecurityDefinerProperties measures them in the live
// catalog. M16-03 (migration 00108) adds the device resolver, GetAppDeviceByID: its
// key is a device id rather than a secret hash -- the device id is not a credential,
// the signature over the nonce is (ADR 0045 §2.3) -- and TestAppDevicesCatalog
// measures the five for it. M16-19 (migration 00111) adds the three live QR screen
// resolvers -- the pairing code's digest, the screen session's digest, and the screen id
// a tap's signed token names (the cross-tenant one, resolve_tag_by_uid's twin) -- and
// TestLiveQRDisplaysCatalog measures the five for each.
//
// ONE OF THE FIVE CONSTRAINTS CHANGES SHAPE FOR GetAdminByEmail, and it is called
// out rather than glossed: constraint (ii) is "at most ONE row", which holds for
// the other four because their key is GLOBALLY unique. An admin email is unique
// only WITHIN a tenant (the same person may own two businesses -- the user decision
// behind migration 00011), so that lookup returns N rows. The bound is still
// structural, just different: at most one row PER TENANT, from the partial UNIQUE
// index (tenant_id, email), hence at most count(tenants) rows and never two rows
// with the same tenant_id.
//
// WHY HAND-WRITTEN (not sqlc-generated): sqlc v1.28 cannot type a call to a
// `RETURNS TABLE(...)` function -- explicit column lists error ("column does not
// exist") and `SELECT *` yields an untyped interface{}. Re-measured against
// 00011's resolve_admin_by_email in M6-01: identical behaviour. The resolve
// functions (00003/00004/00009/00011) must use RETURNS TABLE because they return a
// SUBSET of their table's columns, and applied migrations are immutable
// (CLAUDE.md section 6). The canonical SQL and the full measurement live in
// db/queries/resolve.sql; the const strings below mirror it verbatim -- keep them
// in sync by hand (the column contract is pinned by TestResolveColumns_MatchSchema,
// TestResolveInviteColumns_MatchSchema and TestResolveAdmin_SecurityDefinerProperties).
//
// STRUCTURAL CONTAINMENT (ADR 0002 madde 7): every query here calls a SECURITY
// DEFINER function owned by tappa_resolver (NOLOGIN, BYPASSRLS, NOSUPERUSER,
// column-level SELECT on exactly these seven tables, and on tenants (id, api_enabled_at)
// alone since 00051) -- NEVER public.tags / public.sessions / public.employee_invites /
// public.admin_users / public.admin_sessions / public.password_resets /
// public.api_keys / public.app_devices (00108) / public.live_qr_displays and
// public.locations (00111) directly. tappa_app holds EXECUTE on
// the functions but no
// cross-tenant SELECT on the tables, so the blast radius is those functions, not
// the whole DB. These accessors deliberately DO NOT call set_config: they establish
// no tenant context (they produce it), which is exactly the narrow resolver access
// the M1-07 pool.go note deferred to M1-08.

// ResolvedTag is the fixed column set returned by resolve_tag_by_uid: the state a
// tap needs to run SUN verification and set the tenant context. aes_key_ref is
// the KEK-WRAPPED key (CLAUDE.md section 4.7 -- useless without the KEK); last_ctr
// is state only and is NEVER compared read-then-write (the atomic advance is
// store.AdvanceTagCounter, section 4.4).
type ResolvedTag struct {
	UID      string
	TenantID uuid.UUID
	// LocationID is the wall this plaque is mounted at, or nil for a plaque that is
	// NOT MOUNTED (inventory/stock -- migration 00013's model).
	//
	// 🔴 IT IS A POINTER BECAUSE THE COLUMN IS NULLABLE AND THE DRIVER WILL NOT SAY
	// SO. Measured on the pinned driver (pgx v5.10.0): `SELECT NULL::uuid` scanned
	// into a uuid.UUID gives err=nil and the value
	// 00000000-0000-0000-0000-000000000000, while the same scan into [16]byte
	// FAILS. So with a flat uuid.UUID a stock plaque arrived here looking like a
	// plaque mounted at "location zero", and nothing anywhere could tell the two
	// apart. Of the five hand-written resolvers this is the ONLY struct with a
	// column that can be NULL, which is why it is the only one that needed this.
	//
	// ⚠️ IT WAS FLAT UNTIL M6-06 PHASE B AND THE COMMENT HERE CARRIED THE MEANING
	// INSTEAD -- "uuid.Nil here means NOT MOUNTED". That is the shape this
	// repository keeps paying for: a value that is silently valid, comparable and
	// wrong, with a paragraph asking the next reader to remember. The type now says
	// it, and a caller that wants a venue id has to decide what to do about nil.
	//
	// WHAT THE CHANGE DID NOT ALTER, measured rather than assumed: the tap path
	// behaves identically. A nil here reaches GetLocationForTap as "no location",
	// which answers no row, which the caller already handles as "no evidence to
	// judge against" -- and section 5 row 1 refuses the tap before that matters,
	// because sys:tag-not-active asks for `active` and every other status is denied.
	LocationID *uuid.UUID
	AESKeyRef  []byte
	LastCtr    int32
	Status     string
}

// ResolvedSession is the fixed column set returned by resolve_session_by_token_hash.
// RevokedAt is carried but NOT filtered -- the revocation decision lives in the
// domain (CLAUDE.md section 5), the data layer only carries the truth. Nil means
// the session is not revoked.
type ResolvedSession struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	RevokedAt  *time.Time
}

// ResolvedInvite is the fixed column set returned by resolve_invite_by_code_hash
// (migration 00009, M5-02): who an activation code belongs to, plus the two facts
// that decide whether it may still be used. ExpiresAt and UsedAt are CARRIED, not
// applied -- the resolver deliberately does not filter on them, so a consumed or
// expired invite still resolves and the caller can tell "replay" from "unknown
// code" instead of losing that distinction (00009 comment; the same principle as
// ResolvedSession.RevokedAt). UsedAt nil means not yet consumed.
//
// TOCTOU WARNING (CLAUDE.md section 4.4, the tags.last_ctr trap in another
// costume): UsedAt read here MUST NOT be compared and then written. Consumption
// is store.ConsumeInviteAndActivate -- one atomic UPDATE whose WHERE carries the
// state test. Reading UsedAt to decide whether to consume is a race that yields
// two activations for one code.
//
// ID IS FOR LOGGING AND JOINS, NOT FOR CONSUMING. Consumption is keyed by the CODE
// HASH on purpose (db/queries/invites.sql), so that possessing the code -- not
// merely knowing a row id, which any tenant-scoped caller can list -- is what
// consumes an invite. Nothing in this repo consumes by id; there is no such query.
//
// The invite CODE never appears in this struct: only its hash is an input, and
// not even the hash is returned (section 4.7).
type ResolvedInvite struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	ExpiresAt  time.Time
	UsedAt     *time.Time
	// CancelledAt is when this invitation was RETIRED WITHOUT BEING USED
	// (migration 00012), nil while it is still spendable.
	//
	// 🔴 IT IS A SECOND, INDEPENDENT FACT AND IS NEVER READ AS UsedAt. "Somebody
	// spent this code" and "this code was retired because a newer one was issued"
	// are different events with different investigations behind them, and
	// db/queries/invites.sql forbids collapsing them. Carried and NOT applied, for
	// the reason the paragraph above gives about ExpiresAt and UsedAt: a cancelled
	// invitation still RESOLVES, so a request carrying one can be told apart from an
	// unknown code and written to audit_log with a tenant to attribute it to.
	//
	// THE SAME TOCTOU WARNING APPLIES. Reading this and then deciding to consume is
	// the tags.last_ctr trap; the authority is ConsumeInviteAndActivate, whose WHERE
	// carries `cancelled_at IS NULL`.
	CancelledAt *time.Time
}

// ResolvedAdmin is one candidate identity for a login attempt: the columns
// resolve_admin_by_email returns (migration 00011). There may be SEVERAL of them
// for one email -- one per business the person is an admin of -- which is why
// GetAdminByEmail returns a slice and why the tenant PICKER exists.
//
// PasswordHash is the digest the caller compares the submitted password against.
// It is the only reason this lookup runs without a tenant context: there is no
// context to read it in until authentication has succeeded.
//
// IT IS NOT A string, and that is load-bearing rather than stylistic: it is the
// redacting PasswordHash type (passwordhash.go), the third application of the
// pattern internal/session.Token and internal/invite.Code already carry. As a bare
// string, six ordinary rendering paths printed the owner's digest verbatim
// (%+v · %v over a slice · %#v · fmt.Errorf · through an unexported field · slog),
// and a leaked digest is an OFFLINE cracking target with no rate limit and no
// revocation. The single way to read it in the clear is
// RevealForPasswordComparison, which greps to one intended call site: phase B's KDF
// comparison. Everything else -- every verb, slog, encoding/json, error wrapping --
// renders a placeholder (measured both ways in resolve_leak_external_test.go).
//
// Status is CARRIED, not applied: 'disabled' rows resolve like any other, and the
// caller decides. Refusing them here would make a disabled account indistinguishable
// from an unknown email at the point where the attempt should be attributable
// (section 4.6). The caller must still refuse them -- and identity_open_row_session refuses
// independently, in SQL, so forgetting fails closed.
//
// Deliberately absent: role (authorization, read in-context once the tenant is
// known), full_name, email (it is the input), created_at, last_login_at.
//
// ⚠️ THIS STRUCT IS NO LONGER VALUE-COMPARABLE IN THE USEFUL SENSE. PasswordHash
// holds a pointer, so `==` on two ResolvedAdmin values scanned from the SAME row is
// false. Consequences are fail-CLOSED (a false non-match) and nothing in this repo
// compares them; identity is decided on ID/TenantID, which are plain uuids.
type ResolvedAdmin struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	PasswordHash PasswordHash
	Status       string
	// IdentityID is the identity the row is linked to, nil for an unlinked row (00072's
	// resolve_admin_by_email, ADR 0031 §5.2's md.7 (iii) widening, T2): the identity sign-in's
	// legacy arm compares UNLINKED rows only, so the identity's own rows -- which carry its digest
	// -- do not fill the MaxCandidates window. A cross-tenant correlation key, not a secret: it
	// stays inside internal/adminauth and reaches no response, log or audit row.
	IdentityID *uuid.UUID
}

// ResolvedPasswordReset is the fixed column set returned by
// resolve_password_reset_by_token_hash (migration 00019, M7-04): whose reset link
// this is, and the three facts that decide whether it may still be spent.
//
// THE SIXTH CONTEXT-LESS LOOKUP, and it exists for the same reason as the other
// five: a reset LINK carries only a token, so the tenant is the RESULT. Measured as
// tappa_app with no context, a direct SELECT on password_resets by token_hash returns
// 0 rows (FORCE RLS, fail-closed) -- without the resolver the flow cannot exist. The
// rejected alternative (put the tenant id in the link) is argued in 00019: a URL
// parameter that decides which tenant's RLS context a request runs in is a parameter
// the attacker chooses.
//
// ExpiresAt, UsedAt and CancelledAt are CARRIED, not applied -- the 00003
// sessions.revoked_at principle. A resolver that hid a spent or expired reset would
// answer "unknown token" for a token that really exists, and the caller could not tell
// a REPLAY from a typo, at exactly the moment an account-takeover attempt would be
// visible (section 4.6). Nil UsedAt means unspent; nil CancelledAt means not
// superseded.
//
// TOCTOU WARNING (section 4.4, the tags.last_ctr trap in another costume): UsedAt read
// here MUST NOT be compared and then written. Consumption is
// store.ConsumePasswordResetAndSetPassword -- one atomic statement whose WHERE carries
// the state test.
//
// ID IS FOR LOGGING AND JOINS, NOT FOR CONSUMING. Consumption is keyed by the TOKEN
// HASH on purpose (db/queries/passwordresets.sql), so that possessing the token -- not
// merely knowing a row id, which any tenant-scoped caller can list -- is what spends a
// reset. Nothing in this repo consumes by id; there is no such query.
//
// The reset TOKEN never appears in this struct: only its hash is an input, and not
// even the hash is returned (section 4.7).
type ResolvedPasswordReset struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	AdminUserID uuid.UUID
	ExpiresAt   time.Time
	UsedAt      *time.Time
	CancelledAt *time.Time
}

// ResolvedAPIKey is the fixed column set returned by resolve_api_key_by_hash (migration
// 00051, M11 API-3, ADR 0028 §3): whose integration key this is, and the two facts that decide
// whether a request carrying it may proceed.
//
// THE SEVENTH CONTEXT-LESS LOOKUP, and it exists for the reason the other six do: a request to
// the integration API carries only `Authorization: Bearer <key>`, so the tenant is the RESULT.
// It earns ADR 0002 md.7's five constraints itself (TestApiKeysCatalog measures them): key-only
// input (the hash), at most one row (api_keys.token_hash is globally UNIQUE and tenants is joined
// by its primary key), these four columns and no others, EXECUTE to tappa_app alone, and the
// standard NULLIF policy on the table.
//
// CARRIED, NOT APPLIED -- the 00003 sessions.revoked_at principle. RevokedAt non-nil means the
// owner revoked the key (401); APIEnabledAt nil means the operator has not opened, or has closed,
// this tenant's integration API (K-22, 403). internal/apikey decides, on every request, with no
// cache: a revocation or a closing is in force on the very next request.
//
// tappa_resolver reads tenants.api_enabled_at for this and nothing else of tenants -- (id,
// api_enabled_at) is its whole reach there (00051).
//
// Neither the key nor its hash is in this struct: the hash is the input and is not returned.
type ResolvedAPIKey struct {
	TenantID     uuid.UUID
	KeyID        uuid.UUID
	RevokedAt    *time.Time
	APIEnabledAt *time.Time
}

// ResolvedAppDevice is the fixed column set returned by resolve_app_device_by_id (migration
// 00108, M16-03, ADR 0045 §2.3): whose native-app device this is, the public key its requests are
// signed with, and whether it was revoked.
//
// A CONTEXT-LESS LOOKUP for the reason the others are: a signed app request carries a device id
// and no bearer token and no tenant, so the tenant is the RESULT. It earns ADR 0002 md.7's five
// constraints itself (TestAppDevicesCatalog measures them): the device id as the only input, at
// most one row (the primary key), these five columns and no others, EXECUTE to tappa_app alone,
// and the standard NULLIF policy on the table.
//
// CARRIED, NOT APPLIED (internal/session/manager.go's rule): RevokedAt non-nil is §5 row 3's twin
// -- the caller answers 401 / re-activation and writes no record. A DEACTIVATED person's device is
// not revoked and resolves normally; §5 row 4 comes from employees.status under the tenant context.
// The two are never turned into each other (§4.6).
//
// PublicKey is the raw uncompressed P-256 point (65 bytes, 0x04 || X || Y; 00108's CHECK). It is
// public, but it is not logged (M16-25's list) and nothing but the verifier should hold it.
type ResolvedAppDevice struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	PublicKey  []byte
	RevokedAt  *time.Time
}

// ResolvedLiveQRPairing is the fixed column set returned by
// resolve_live_qr_display_by_pairing_code_hash (migration 00111, M16-19, ADR 0045 §2.5): which screen
// is waiting for this pairing code, at which location of which tenant, until when, and whether it was
// revoked. A screen page's pairing request carries a code and no tenant, so the tenant is the RESULT.
//
// CARRIED, NOT APPLIED: an expired or revoked screen resolves; the pairing itself is ONE statement
// under the resolved tenant (store.ConsumeLiveQRDisplayPairing), whose WHERE refuses both.
type ResolvedLiveQRPairing struct {
	ID               uuid.UUID
	TenantID         uuid.UUID
	LocationID       uuid.UUID
	PairingExpiresAt time.Time
	RevokedAt        *time.Time
}

// ResolvedLiveQRSession is the fixed column set returned by resolve_live_qr_display_by_session_hash
// (migration 00111): the paired screen behind a screen page's session cookie. RevokedAt non-nil is a
// revoked screen -- its page stops showing a code (M16-20 decides).
type ResolvedLiveQRSession struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	LocationID uuid.UUID
	RevokedAt  *time.Time
}

// ResolvedLiveQRDisplay is the fixed column set returned by resolve_live_qr_display_by_id (migration
// 00111): the screen a live QR tap's signed token names -- its tenant, its location, its revocation and
// whether the location is active. It is resolve_tag_by_uid's twin for a tap without a plaque, and like
// it it reads another tenant's row: in a holding (ADR 0027) the session's tenant is not the screen's.
//
// CARRIED, NOT APPLIED: a revoked screen or an inactive location is §5 row 1's twin, decided -- and
// recorded (§4.6) -- by M16-21's guardrail, not here.
type ResolvedLiveQRDisplay struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	LocationID     uuid.UUID
	RevokedAt      *time.Time
	LocationActive bool
}

// ResolvedAdminSession is the fixed column set returned by
// resolve_admin_session_by_token_hash (migration 00011): the twin of
// ResolvedSession over the SEPARATE admin table. An employee cookie can never
// resolve here and an admin cookie can never resolve through
// resolve_session_by_token_hash -- two tables, two functions (M1-11).
//
// RevokedAt is carried but NOT filtered, exactly like ResolvedSession.RevokedAt:
// the caller must be able to tell a revoked session (an event worth auditing) from
// an unknown token (noise). Nil means live. Since 00085 it is the session's END,
// revoked or past AdminSessionLifetime (GetAdminSessionByTokenHash). The
// authoritative liveness test is store.TouchAdminSession, which additionally
// refuses a disabled admin.
type ResolvedAdminSession struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	AdminUserID uuid.UUID
	RevokedAt   *time.Time
}

// The SQL constants mirror db/queries/resolve.sql verbatim. Real Postgres expands
// the RETURNS TABLE columns for these explicit column lists (proven live); only
// sqlc's analyzer cannot -- hence hand-written.
const getTagByUIDSQL = `SELECT uid, tenant_id, location_id, aes_key_ref, last_ctr, status
FROM resolve_tag_by_uid($1)`

const getEmployeeBySessionHashSQL = `SELECT id, tenant_id, employee_id, revoked_at
FROM resolve_session_by_token_hash($1)`

const getInviteByCodeHashSQL = `SELECT id, tenant_id, employee_id, expires_at, used_at, cancelled_at
FROM resolve_invite_by_code_hash($1)`

// $1::citext is EXPLICIT, not required -- the earlier comment here claimed the cast
// was necessary and the claim was measured false. Mutation: this const was changed
// to a bare $1 and the whole internal/db package stayed GREEN (every
// TestGetAdminByEmail_* case included), because pgx sends an untyped text parameter
// and Postgres coerces it to the function's citext parameter itself. The cast is
// kept as hygiene: it states at the call site which type the argument is read as,
// and it keeps a future overload or a change in driver type inference from quietly
// selecting a different one. The case-insensitive comparison happens INSIDE the
// function, where the citext operator is schema-qualified (00011).
const getAdminByEmailSQL = `SELECT id, tenant_id, password_hash, status, identity_id
FROM resolve_admin_by_email($1::citext)`

const getAdminSessionByTokenHashSQL = `SELECT id, tenant_id, admin_user_id, revoked_at
FROM resolve_admin_session_by_token_hash($1)`

// AdminSessionLifetime is how long a PANEL session lives, counted from its PASSWORD PROOF
// (admin_sessions.authenticated_at) -- ABSOLUTE, not idle: use does not extend it (T183, ADR 0035,
// the user's decision of 2026-10-31; OWASP's absolute session timeout). A switch of business births a
// new row but copies the proof, so it does NOT start a new lifetime; its cookie gets the time left.
// A session with no proof on record (NULL) has ended (ADR 0031 §5.1, fail-closed).
//
// It is the Go side's one copy of the number. The database's copy is the literal
// `interval '12 hours'` in migration 00085's sixteen bodies and in db/queries/admins.sql's
// TouchAdminSession, ListAdminSessionsForAdmin and GetAdminSessionSecondsLeft;
// adminsessionlifetime_test.go pins every one of those paths to this constant at the one-second
// boundary, and internal/adminauth pins the cookie's Max-Age to it. Changing it is therefore a
// migration as well as this line.
const AdminSessionLifetime = 12 * time.Hour

const getPasswordResetByTokenHashSQL = `SELECT id, tenant_id, admin_user_id, expires_at, used_at, cancelled_at
FROM resolve_password_reset_by_token_hash($1)`

const getAPIKeyByHashSQL = `SELECT tenant_id, key_id, revoked_at, api_enabled_at
FROM resolve_api_key_by_hash($1)`

const getAppDeviceByIDSQL = `SELECT id, tenant_id, employee_id, public_key, revoked_at
FROM resolve_app_device_by_id($1)`

const getLiveQRDisplayByPairingCodeHashSQL = `SELECT id, tenant_id, location_id, pairing_expires_at, revoked_at
FROM resolve_live_qr_display_by_pairing_code_hash($1)`

const getLiveQRDisplayBySessionHashSQL = `SELECT id, tenant_id, location_id, revoked_at
FROM resolve_live_qr_display_by_session_hash($1)`

const getLiveQRDisplayByIDSQL = `SELECT id, tenant_id, location_id, revoked_at, location_active
FROM resolve_live_qr_display_by_id($1)`

// GetTagByUID resolves a wall-plaque uid to its tag WITHOUT a tenant context.
// Returns pgx.ErrNoRows when the uid is unknown (the caller rejects the tap).
// uid is the 14-hex-char NTAG 424 DNA UID.
//
// On a sandbox pool a uid outside the virtual range is refused before the query
// (ErrRealPlaqueRefused, which is pgx.ErrNoRows to errors.Is -- virtualtags.go).
func (d *DB) GetTagByUID(ctx context.Context, uid string) (ResolvedTag, error) {
	if err := d.AdmitTagUID(uid); err != nil {
		return ResolvedTag{}, fmt.Errorf("db: resolve tag by uid: %w", err)
	}
	return scanResolvedTag(d.quiet().QueryRow(ctx, getTagByUIDSQL, uid))
}

// GetTagByUIDOn is GetTagByUID on a transaction the caller already holds -- the same door first
// (AdmitTagUID: on a sandbox pool a uid outside the virtual range is refused before the query), the
// same definer, the same columns. Its one caller is the sandbox's simulated tap (M11 API-11 fix 1),
// which runs its whole path -- the claim, the plaque, the advance, the record and the ledger's
// result -- in the /v1 write runner's ONE transaction: a resolve on the pool from inside that
// transaction would hold one connection while waiting for a second, and N such requests on a pool
// of N connections wait for each other until the request timeout (measured: internal/sandbox's
// TestSandbox_SimulationsHoldOneConnectionEach). The definer establishes no tenant context and
// reads none, so the caller's app.tenant_id changes nothing it returns; an uncommitted plaque of
// the same transaction is visible to it, as any statement of a transaction sees its own writes.
func (d *DB) GetTagByUIDOn(ctx context.Context, tx pgx.Tx, uid string) (ResolvedTag, error) {
	if err := d.AdmitTagUID(uid); err != nil {
		return ResolvedTag{}, fmt.Errorf("db: resolve tag by uid: %w", err)
	}
	return scanResolvedTag(tx.QueryRow(ctx, getTagByUIDSQL, uid))
}

func scanResolvedTag(row pgx.Row) (ResolvedTag, error) {
	var t ResolvedTag
	if err := row.Scan(&t.UID, &t.TenantID, &t.LocationID, &t.AESKeyRef, &t.LastCtr, &t.Status); err != nil {
		// Wrap for context but keep it unwrappable so callers can errors.Is it
		// against pgx.ErrNoRows (unknown tag -> reject).
		return ResolvedTag{}, fmt.Errorf("db: resolve tag by uid: %w", err)
	}
	return t, nil
}

// GetEmployeeBySessionHash resolves a session token hash to its session (id,
// tenant, employee, revocation) WITHOUT a tenant context. Returns pgx.ErrNoRows
// when the hash is unknown (the caller shows the activation page, writes nothing).
func (d *DB) GetEmployeeBySessionHash(ctx context.Context, tokenHash string) (ResolvedSession, error) {
	var s ResolvedSession
	err := d.quiet().QueryRow(ctx, getEmployeeBySessionHashSQL, tokenHash).Scan(
		&s.ID, &s.TenantID, &s.EmployeeID, &s.RevokedAt,
	)
	if err != nil {
		// Message deliberately omits the word "token" and never the value: the
		// hash argument is not interpolated, and %w wraps only the DB error.
		return ResolvedSession{}, fmt.Errorf("db: resolve session by hash: %w", err)
	}
	return s, nil
}

// GetInviteByCodeHash resolves an activation code hash to its invite (id, tenant,
// employee, expiry, consumption) WITHOUT a tenant context -- an activation link
// carries only a code, so the tenant is the RESULT. Returns pgx.ErrNoRows when the
// hash is unknown.
//
// It answers "whose invite is this and what state is it in", NOT "may this
// activation proceed". The caller establishes the tenant context from the result
// and then calls store.ConsumeInviteAndActivate, whose single atomic UPDATE is the only thing
// that may conclude the code was still usable (section 4.4 shape).
func (d *DB) GetInviteByCodeHash(ctx context.Context, codeHash string) (ResolvedInvite, error) {
	var i ResolvedInvite
	err := d.quiet().QueryRow(ctx, getInviteByCodeHashSQL, codeHash).Scan(
		&i.ID, &i.TenantID, &i.EmployeeID, &i.ExpiresAt, &i.UsedAt, &i.CancelledAt,
	)
	if err != nil {
		// The message names neither the code nor its hash: the argument is not
		// interpolated and %w wraps only the DB error (section 4.7).
		return ResolvedInvite{}, fmt.Errorf("db: resolve invite by hash: %w", err)
	}
	return i, nil
}

// GetAdminByEmail resolves a panel login email to EVERY admin identity registered
// under it, across tenants, WITHOUT a tenant context -- one login page, one email,
// and the tenant is the RESULT (migration 00011, the user decision of 2026-08-02).
//
// It returns a SLICE, not a row, and that is the whole design: an email registered
// in two businesses yields two candidates, and the caller -- after verifying the
// password -- either proceeds (exactly one match) or renders the "which business?"
// picker. An empty slice and a nil error mean "no such email"; unlike the other
// four resolvers this is NOT pgx.ErrNoRows, because zero is an ordinary cardinality
// for a set-returning lookup.
//
// OBLIGATIONS THIS FUNCTION CANNOT DISCHARGE, stated where the caller will see
// them. They are the M6-01 phase B handler's, and the canonical numbered list is
// 00011's "PHASE B OBLIGATION"; four of its five are about THIS function and are
// repeated below with 00011's numbers. (Obligation 3 -- rate limiting and an
// audit_log row for failures -- is a property of the endpoint, not of this lookup,
// so it is named there and not here.)
//
//   - OBLIGATION 1 -- EMAIL ENUMERATION. The empty slice is an oracle: it answers
//     "is this address registered?" without a password. The HTTP layer must make
//     the three outcomes -- unknown email, wrong password, disabled admin --
//     indistinguishable in status, body and wording.
//   - OBLIGATION 2 -- TIMING. When this returns nothing, the caller must still
//     perform a DUMMY bcrypt comparison against a fixed hash. bcrypt is deliberately
//     slow; skipping it answers the same question the body refused to, in
//     milliseconds.
//   - OBLIGATION 4 -- COST AMPLIFICATION, a DoS bound and not a timing one. The
//     slice length is the number of bcrypt comparisons
//     the caller is about to run, and the expensive half is entirely on the
//     caller's side. Measured: an address planted in 500 tenants resolves 500 rows
//     in ~0.9-1.2 ms warm (2.8 ms cold) -- the database is NOT the bottleneck --
//     while a cost-10 bcrypt comparison is ~60-100 ms. One unauthenticated
//     POST /login therefore buys ~30-50 s of CPU: ~500x amplification off a single
//     credential-less request. Not reachable today (no application path creates a
//     tenant: no CreateTenant/InsertTenant query exists, and the only INSERT INTO
//     tenants lives in test/fixtures/seed.sql and test helpers), but M7-02's
//     sign-up wizard is PUBLIC and RLS does not stop a tenant
//     from writing ANY email into its OWN admin_users, so from M7-02 the attacker
//     controls the row count. The handler must bound the work: cap the candidates
//     one request will verify, stop at the first match, or require email
//     verification before an admin row is resolvable -- chosen in phase B against
//     phase B's own measurement, not decided here or in 00011. READ THIS TOGETHER
//     WITH OBLIGATION 5: one of those three options collides with it.
//   - OBLIGATION 5 -- CANDIDATE <-> PASSWORD BINDING. THE SESSION IS ISSUED ONLY TO
//     THE CANDIDATE WHOSE HASH MATCHED, AND THE PICKER OFFERS ONLY MATCHED
//     CANDIDATES. This is the heaviest obligation on the list and the only one that
//     is a cross-tenant AUTHENTICATION BYPASS (section 4.5) rather than an
//     enumeration or a DoS bound, and NOTHING in the data layer can enforce it:
//     this function returns a SET, and identity_open_row_session never sees a password --
//     all it requires is that (admin_user_id, tenant_id) be internally consistent,
//     and the pair a picker hands back IS a consistent pair of real database values,
//     so every other guard is satisfied.
//     THE ATTACK, from M7-02 on: the attacker signs up their own tenant through the
//     public wizard and writes the VICTIM'S EMAIL plus a password THEY know into
//     their OWN admin_users (RLS permits it -- it is their tenant). Logging in with
//     that email resolves TWO candidates; the password matches THEIR row; a picker
//     that lists both then offers the victim's business, and choosing it issues a
//     session in the victim's tenant. Measured live on this schema:
//     "only AttackerCo's hash verified, picker offers VictimCo" ->
//     INSERT ... WHERE a.id=<attacker admin> AND a.tenant_id=<VICTIM> AND
//     a.status='active' -> INSERT 0 1, i.e. a session stamped with the VICTIM's
//     tenant; every subsequent request then passes TouchAdminSession -> UPDATE 1,
//     role=owner, full_name='Victim Owner'.
//     ⚠️ TENSION WITH OBLIGATION 4, WRITTEN DOWN BECAUSE THE TWO PULL OPPOSITE WAYS
//     AND NOBODY HAD SAID SO: "stop at the first match" reduces the bcrypt DoS, but
//     implemented as "stop at the first match AND show every candidate in the
//     picker" it IS this bypass exactly. The two obligations must be read together:
//     whatever bounds the work, the set the picker offers must never be wider than
//     the set whose hash actually verified.
//
// The email is not logged here and is not interpolated into any error.
func (d *DB) GetAdminByEmail(ctx context.Context, email string) ([]ResolvedAdmin, error) {
	rows, err := d.quiet().Query(ctx, getAdminByEmailSQL, email)
	if err != nil {
		return nil, fmt.Errorf("db: resolve admin by email: %w", err)
	}
	defer rows.Close()

	// Non-nil empty slice: "no admin" is a normal answer here, and a caller must not
	// have to distinguish nil from empty to get it right.
	admins := []ResolvedAdmin{}
	for rows.Next() {
		// The digest is scanned into a local and wrapped, rather than scanned
		// straight into the field: the redacting type's storage is a pointer to an
		// unexported field, so it is not a scan target, and going through
		// NewPasswordHash keeps ONE constructor for the wrapped form. The
		// constructor copies its argument, so the per-iteration reuse of `digest`
		// does not alias every row onto one string.
		var (
			a      ResolvedAdmin
			digest string
		)
		if err := rows.Scan(&a.ID, &a.TenantID, &digest, &a.Status, &a.IdentityID); err != nil {
			return nil, fmt.Errorf("db: resolve admin by email: scan: %w", err)
		}
		a.PasswordHash = NewPasswordHash(digest)
		admins = append(admins, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: resolve admin by email: %w", err)
	}
	return admins, nil
}

// GetAdminSessionByTokenHash resolves a PANEL cookie's token hash to its session
// (id, tenant, admin, revocation) WITHOUT a tenant context -- every panel request
// arrives with only a cookie, so the tenant is the RESULT here too. Returns
// pgx.ErrNoRows when the hash is unknown (the caller redirects to the login page
// and writes nothing).
//
// It answers "whose session is this and is it revoked", NOT "may this request
// proceed". The caller establishes the tenant context from the result and then
// calls store.TouchAdminSession, which is the authority: it refuses a revoked
// session AND a session whose admin is no longer active, in one statement, under
// RLS.
//
// REVOKEDAT IS THE SESSION'S END (migration 00085, ADR 0035): its revocation, or --
// when nobody revoked it -- the moment AdminSessionLifetime from its password proof
// ran out, once that is past (now() for a session with no proof on record).
// Returned, not filtered, so the caller's one test (non-nil:
// refuse) covers both, and so did the binary before 00085's.
//
// An EMPLOYEE session token cannot resolve here: it is a row in a different table
// reached by a different function (M1-11). That separation is why an employee
// cookie can never reach the panel.
func (d *DB) GetAdminSessionByTokenHash(ctx context.Context, tokenHash string) (ResolvedAdminSession, error) {
	var s ResolvedAdminSession
	err := d.quiet().QueryRow(ctx, getAdminSessionByTokenHashSQL, tokenHash).Scan(
		&s.ID, &s.TenantID, &s.AdminUserID, &s.RevokedAt,
	)
	if err != nil {
		// Neither the token nor its hash is named: the argument is not interpolated
		// and %w wraps only the DB error (section 4.7).
		return ResolvedAdminSession{}, fmt.Errorf("db: resolve admin session by hash: %w", err)
	}
	return s, nil
}

// GetPasswordResetByTokenHash resolves an admin password-reset token hash to its row
// (id, tenant, admin, expiry, consumption, supersession) WITHOUT a tenant context --
// a reset link carries only a token, so the tenant is the RESULT. Returns
// pgx.ErrNoRows when the hash is unknown (the caller shows the same page it shows for
// a spent link and writes nothing that names the token).
//
// It answers "whose reset link is this and what state is it in", NOT "may this reset
// proceed". The caller establishes the tenant context from the result and then calls
// store.ConsumePasswordResetAndSetPassword, whose single atomic statement is the only
// thing that may conclude the token was still spendable (section 4.4's shape).
//
// AN ADMIN SESSION COOKIE CANNOT RESOLVE HERE AND A RESET TOKEN CANNOT RESOLVE AS A
// SESSION: the two are rows in different tables reached by different functions, and
// their hashes are computed under DIFFERENT derived keys (internal/adminauth's
// resetTokenKeyLabel), so the same 43-character string produces two different hashes.
// TestResetAndSessionHashes_Differ pins that.
func (d *DB) GetPasswordResetByTokenHash(ctx context.Context, tokenHash string) (ResolvedPasswordReset, error) {
	var r ResolvedPasswordReset
	err := d.quiet().QueryRow(ctx, getPasswordResetByTokenHashSQL, tokenHash).Scan(
		&r.ID, &r.TenantID, &r.AdminUserID, &r.ExpiresAt, &r.UsedAt, &r.CancelledAt,
	)
	if err != nil {
		// Neither the token nor its hash is named: the argument is not interpolated
		// and %w wraps only the DB error (section 4.7).
		//
		// ⚠️ THE WORDING IS CONSTRAINED BY THE SCANNER AND THAT IS WORKING AS INTENDED.
		// This message read "resolve password reset by hash" first and
		// scripts/redline-check.sh R7 FAILED the tree on it -- the rule matches a
		// `password`-shaped argument anywhere inside a fmt/slog call, deliberately
		// bluntly, because loosening the pattern is how the net rots (M0-07). The line
		// leaked nothing; it is reworded rather than exempted, which is the direction
		// this repository has chosen every time.
		return ResolvedPasswordReset{}, fmt.Errorf("db: resolve reset by hash: %w", err)
	}
	return r, nil
}

// GetAPIKeyByHash resolves an integration key's hash to its key (tenant, id, revocation) and the
// tenant's API gate, WITHOUT a tenant context. Returns pgx.ErrNoRows when the hash is unknown
// (the caller answers 401 and writes nothing that names the key).
//
// It answers "whose key is this and what state is it in", NOT "may this request proceed" --
// internal/apikey.Authenticator.Resolve decides that from the result.
func (d *DB) GetAPIKeyByHash(ctx context.Context, tokenHash string) (ResolvedAPIKey, error) {
	var k ResolvedAPIKey
	err := d.quiet().QueryRow(ctx, getAPIKeyByHashSQL, tokenHash).Scan(
		&k.TenantID, &k.KeyID, &k.RevokedAt, &k.APIEnabledAt,
	)
	if err != nil {
		// Neither the key nor its hash is named: the argument is not interpolated and %w
		// wraps only the DB error (section 4.7).
		return ResolvedAPIKey{}, fmt.Errorf("db: resolve integration credential by hash: %w", err)
	}
	return k, nil
}

// GetAppDeviceByID resolves a native-app device id to its device (tenant, employee, public key,
// revocation) WITHOUT a tenant context. Returns pgx.ErrNoRows when the id is unknown (the caller
// answers 401 and writes no record).
//
// It answers "whose device is this and what key signs for it", NOT "may this request proceed":
// internal/appdevice (M16-05) verifies the signature with the key, and the single-use nonce is
// consumed afterwards under the resolved tenant's context (store.ConsumeAppRequestNonce).
func (d *DB) GetAppDeviceByID(ctx context.Context, deviceID uuid.UUID) (ResolvedAppDevice, error) {
	var a ResolvedAppDevice
	err := d.quiet().QueryRow(ctx, getAppDeviceByIDSQL, deviceID).Scan(
		&a.ID, &a.TenantID, &a.EmployeeID, &a.PublicKey, &a.RevokedAt,
	)
	if err != nil {
		// The argument is not interpolated and %w wraps only the DB error.
		return ResolvedAppDevice{}, fmt.Errorf("db: resolve app device: %w", err)
	}
	return a, nil
}

// GetLiveQRDisplayByPairingCodeHash resolves a live QR screen's pairing-code digest to the screen
// waiting for it, WITHOUT a tenant context. Returns pgx.ErrNoRows when no screen waits for it (an
// unknown or already consumed code -- the caller refuses the code and writes nothing that names it).
func (d *DB) GetLiveQRDisplayByPairingCodeHash(ctx context.Context, codeHash string) (ResolvedLiveQRPairing, error) {
	var p ResolvedLiveQRPairing
	err := d.quiet().QueryRow(ctx, getLiveQRDisplayByPairingCodeHashSQL, codeHash).Scan(
		&p.ID, &p.TenantID, &p.LocationID, &p.PairingExpiresAt, &p.RevokedAt,
	)
	if err != nil {
		// The argument is not interpolated and %w wraps only the DB error (§7).
		return ResolvedLiveQRPairing{}, fmt.Errorf("db: resolve live QR screen pairing: %w", err)
	}
	return p, nil
}

// GetLiveQRDisplayBySessionHash resolves a screen page's session digest to its paired screen,
// WITHOUT a tenant context. Returns pgx.ErrNoRows when the digest is unknown.
func (d *DB) GetLiveQRDisplayBySessionHash(ctx context.Context, sessionHash string) (ResolvedLiveQRSession, error) {
	var s ResolvedLiveQRSession
	err := d.quiet().QueryRow(ctx, getLiveQRDisplayBySessionHashSQL, sessionHash).Scan(
		&s.ID, &s.TenantID, &s.LocationID, &s.RevokedAt,
	)
	if err != nil {
		// The argument is not interpolated and %w wraps only the DB error (§7).
		return ResolvedLiveQRSession{}, fmt.Errorf("db: resolve live QR screen: %w", err)
	}
	return s, nil
}

// GetLiveQRDisplayByID resolves the screen a live QR tap's signed token names, WITHOUT a tenant
// context and across tenants (a holding peer's employee at this screen -- ADR 0027). Returns
// pgx.ErrNoRows when the id is unknown.
//
// It answers "whose screen, where, revoked or not, at an active location or not", NOT "may this tap
// be counted": M16-21's engine decides from the result and the token's own check.
func (d *DB) GetLiveQRDisplayByID(ctx context.Context, displayID uuid.UUID) (ResolvedLiveQRDisplay, error) {
	var r ResolvedLiveQRDisplay
	err := d.quiet().QueryRow(ctx, getLiveQRDisplayByIDSQL, displayID).Scan(
		&r.ID, &r.TenantID, &r.LocationID, &r.RevokedAt, &r.LocationActive,
	)
	if err != nil {
		// The argument is not interpolated and %w wraps only the DB error.
		return ResolvedLiveQRDisplay{}, fmt.Errorf("db: resolve live QR screen by id: %w", err)
	}
	return r, nil
}
