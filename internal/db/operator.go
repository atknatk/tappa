package db

import (
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// The platform operator's database accessors (M10; ADR 0021 §2 vi, §4). Hand-written
// for the reason resolve.go gives -- sqlc v1.28 cannot type these calls -- and
// mirrored verbatim in db/queries/operator.sql, which is the canonical, `-- name:`-less
// document of every statement below.
//
// 🔴 WHERE THEY RUN: ON A tappa_operator CONNECTION, NEVER ON *DB. These are free
// functions over an OperatorConn rather than methods on the customer pool, and that
// is the structure, not a style: *DB is tappa_app's pool, which holds no EXECUTE on
// any op_* and no privilege on the four operator tables (00026), so a call through it
// fails loudly (42501) -- ADR 0021 §4's "iki DSN'in yer değiştirmesi iki yönde de
// gürültülü". The operator's own pool (db.OperatorDB) is OP-7's; it satisfies
// OperatorConn and delegates here. In tests the conn is a transaction that
// impersonates tappa_operator (SET LOCAL SESSION AUTHORIZATION), the identity
// PostgreSQL actually checks.
//
// NOTHING HERE CALLS set_config: no tenant context is produced or consumed (ADR 0021
// §3.6), and none of the five op_* born in 00026 touches a tenant table. The two reads
// 00029 adds (OP-11) and the one 00030 adds (OP-13) read tenant tables WITHOUT a tenant
// context: they cross the boundary as their BYPASSRLS owner, the one crossing ADR 0021
// permits, and their statements name the tenant themselves. 00031's read of the operator's
// own log (OP-14) reads one tenant column, the name of each tenant its page's rows name,
// by the value each row carries. 00034's write (OP-16) is the first that CHANGES a tenant --
// its VAT verdict, and a row in that tenant's audit_log -- and it too names the tenant in
// every statement rather than setting a context; so do 00063's two (OP-15), which suspend a
// tenant and lift the suspension.
//
// THREE RULES THE OP-7 CARD NAMED, KEPT HERE BECAUSE THE SQL NOW LIVES HERE
// (m10-platform.md, "Kabullere bağlananlar — OP-7" (b), (c), (d)):
//
//	(b) every value is a BOUND PARAMETER. The statements are package constants with
//	    $n placeholders and no quoted literal (TestOperatorSQL_OnlyBoundParameters reads
//	    them); a value spliced into SQL text would reach the server log through
//	    log_statement / the error STATEMENT whatever log_parameter_max_length says
//	    (ADR 0021 "Karar verilmedi", condition 2).
//	(c) a *pgconn.PgError is NEVER returned or wrapped. Its Detail carries row values
//	    (00026's own history: "Failing row contains (...)" held a digest and an
//	    envelope), so operatorErr keeps the SQLSTATE and drops the rest -- errors.As
//	    cannot reach a PgError through anything this file returns.
//	(d) the statements themselves, which the OP-7 card had and OP-6 needed first
//	    (the OP-6 card correction says why they moved).

// OperatorConn is the connection an operator statement runs on: tappa_operator's
// pool (OP-7) or a transaction impersonating it. *pgxpool.Pool, *pgx.Conn and pgx.Tx
// all satisfy it. Query is for the op_read_* functions, which return rows (OP-10).
type OperatorConn interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// ErrOperatorRefused is every op_* refusal: 00026 raises SQLSTATE 28000 for a dead
// session, a used or wrong token, a stale or poisoned TOTP step, a lock and a wrong
// status alike, with one message per function. Nothing else on these paths produces
// 28000, so a missing grant (42501) can never be mistaken for it.
var ErrOperatorRefused = errors.New("db: operator call refused")

// ErrNoOperator is the login lookup finding no ACTIVE operator. Pending, disabled and
// unknown are the same answer by construction: tappa_operator's only policy on
// platform_admins shows active rows (00026), and the statement filters on status as
// well (the belt; RLS is the braces).
var ErrNoOperator = errors.New("db: no active operator")

// OperatorAuthEvent is op_record_auth_event's CLOSED kind set (00026, ADR 0021 §1): the
// pre-session rows -- the five failures and, since 00031 (OP-14), OperatorPasswordOK. The
// database refuses any other value with 22023.
type OperatorAuthEvent string

const (
	OperatorLoginFailed      OperatorAuthEvent = "login_failed"
	OperatorUnknownEmail     OperatorAuthEvent = "unknown_email"
	OperatorTOTPFailed       OperatorAuthEvent = "totp_failed"
	OperatorLocked           OperatorAuthEvent = "locked"
	OperatorEnrollmentFailed OperatorAuthEvent = "enrollment_failed"
	// OperatorPasswordOK (00031): the password was accepted and the second factor is still
	// to come. Not a failure and not a success of the sign-in (that is op_open_session's
	// 'login' row). The database takes it by account id ONLY -- an address, or no id, is
	// 22023 -- and it moves no lock counter. Its writer is OP-14 phase C.
	OperatorPasswordOK OperatorAuthEvent = "password_ok"
)

// OperatorAccount is what the login needs of an ACTIVE operator: the digest to
// compare, the sealed TOTP secret to open, and the lock stamp to REPORT (the lock is
// DECIDED inside op_open_session's UPDATE -- ADR 0020 §3; nothing in Go reads this
// field to refuse anything).
//
// Both credentials travel wrapped: a bcrypt digest in a log is an offline cracking
// target (PasswordHash's own argument), and the envelope, though useless without
// TAPPA_OPERATOR_TOTP_KEK, is on ADR 0020 §5's never-log list.
type OperatorAccount struct {
	ID          uuid.UUID
	Digest      PasswordHash
	Sealed      SealedSecret
	LockedUntil *time.Time
}

// OperatorSession is op_touch_session's answer: the session and the operator it
// resolves to. Never the hash (ADR 0021 §1: the session's hash is seen by the definer
// and returned by nothing).
type OperatorSession struct {
	SessionID uuid.UUID
	AdminID   uuid.UUID
}

// The statements, mirrored in db/queries/operator.sql.
//
// The two lookups read the table directly: tappa_operator holds a column SELECT on
// platform_admins for exactly this (ADR 0021 §1, sınır 11), under one policy that
// shows active rows. `status = 'active'` is written AGAIN in the statement -- the
// belt beside RLS's braces (CLAUDE.md §4.5's shape, applied to a table no tenant
// owns) -- and the citext equality is schema-qualified so a pinned search_path cannot
// turn it case-sensitive (ADR 0002's M6-01 trap).
//
// ⚠️ The literal 'active' is the one quoted value in this file, and it is a constant
// of the schema, not a caller's value; TestOperatorSQL_OnlyBoundParameters names it.
const (
	operatorByEmailSQL = `SELECT id, password_hash, totp_secret_sealed, totp_locked_until
FROM public.platform_admins
WHERE email OPERATOR(public.=) $1::public.citext AND status = 'active'`

	operatorByIDSQL = `SELECT id, password_hash, totp_secret_sealed, totp_locked_until
FROM public.platform_admins
WHERE id = $1 AND status = 'active'`

	recordOperatorAuthEventSQL = `SELECT public.op_record_auth_event($1, $2, $3)`

	openOperatorSessionSQL = `SELECT public.op_open_session($1, $2, $3)`

	completeOperatorEnrollmentSQL = `SELECT public.op_complete_enrollment($1, $2, $3, $4, $5, $6)`

	touchOperatorSessionSQL = `SELECT session_id, admin_id FROM public.op_touch_session($1)`

	closeOperatorSessionSQL = `SELECT public.op_close_session($1)`

	// OP-10 (migration 00027). The read kind and its parameters are bound values like
	// everything else; $3 is the parameters' JSON text, cast on the server.
	beginOperatorReadSQL = `SELECT public.op_begin_read($1, $2, $3::jsonb)`

	readLegalVersionsSQL = `SELECT version_id, slug, published_at, body_bytes, publisher_kind,
       publisher_admin_id, publisher_name, is_current
FROM public.op_read_legal_versions($1, $2, $3, $4)`

	publishLegalSQL = `SELECT public.op_publish_legal($1, $2, $3)`

	// OP-11 (migration 00029). Phase one of both is beginOperatorReadSQL above. 00063 (OP-15)
	// added the suspension at the END of each row: suspended_at to the list, suspended_at and
	// suspension_reason to the overview.
	readTenantsSQL = `SELECT tenant_id, tenant_name, created_at, plan, suspended_at
FROM public.op_read_tenants($1, $2, $3, $4, $5)`

	// M11 API-13a (migration 00057): the API state at the end of the row; after it, 00063's
	// (OP-15) suspension, and after that 00166's (M17-42) two connected-business marks.
	readTenantDetailSQL = `SELECT tenant_id, tenant_name, created_at, plan, business_type,
       location_count, active_employee_count, active_plaque_count, active_admin_count,
       api_enabled_at, api_code,
       suspended_at, suspension_reason,
       rms_connected_at, feed_corrections_from
FROM public.op_read_tenant_detail($1, $2, $3)`

	// OP-13 (migration 00030). Phase one is beginOperatorReadSQL above.
	readTenantPlaquesSQL = `SELECT tenant_id, tenant_name, uid, status, location_id, location_name,
       encoded_at, created_at, retired_at, replaced_by, last_ctr, plaque_count
FROM public.op_read_tenant_plaques($1, $2, $3)`

	// OP-14 (migration 00031). Phase one is beginOperatorReadSQL above.
	readOperatorAuditSQL = `SELECT audit_id, at, kind, session_id, actor_admin_id, actor_name,
       target_admin_id, target_admin_name, target_tenant_id, target_tenant_name,
       target_scope, page_number, page_size, search_class, filter_kind, legal_slug,
       legal_bytes, detail_recognised
FROM public.op_read_audit($1, $2, $3, $4, $5)`
)

// maxOperatorEmailBytes is 00026's CHECK on platform_admins.email (254). A longer
// address cannot be an operator's, so it is answered without a round trip -- and
// without handing the server a megabyte to cast to citext.
const maxOperatorEmailBytes = 254

// storableAddress reports whether PostgreSQL can hold email as text at all: valid
// UTF-8 (the server encoding) and no NUL byte. Anything else cannot be an operator's
// address, and sending it is not a lookup but an error -- measured (OP-6 verification,
// 2026-09-30): "a\x00b@…" and "a\xffb@…" came back as SQLSTATE 22021, and the password
// step answered a database error with NO bcrypt and NO row, outside ADR 0020 §3's
// "same answer, same time" set. So such an address takes the over-long address's path:
// no round trip, ErrNoOperator, and the caller pays the dummy comparison and writes its
// unknown_email row like for any other unknown address.
func storableAddress(email string) bool {
	return utf8.ValidString(email) && !strings.ContainsRune(email, 0)
}

// OperatorByEmail is the login lookup: the ACTIVE operator with this address
// (case-insensitive), or ErrNoOperator.
func OperatorByEmail(ctx context.Context, c OperatorConn, email string) (OperatorAccount, error) {
	if email == "" || len(email) > maxOperatorEmailBytes || !storableAddress(email) {
		return OperatorAccount{}, ErrNoOperator
	}
	return scanOperator(c.QueryRow(ctx, operatorByEmailSQL, email), "operator by email")
}

// OperatorByID is the TOTP step's lookup: the account the signed login challenge
// names, if it is still ACTIVE.
func OperatorByID(ctx context.Context, c OperatorConn, id uuid.UUID) (OperatorAccount, error) {
	return scanOperator(c.QueryRow(ctx, operatorByIDSQL, id), "operator by id")
}

func scanOperator(row pgx.Row, what string) (OperatorAccount, error) {
	var (
		a      OperatorAccount
		digest *string
		sealed []byte
	)
	if err := row.Scan(&a.ID, &digest, &sealed, &a.LockedUntil); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OperatorAccount{}, ErrNoOperator
		}
		return OperatorAccount{}, operatorErr(what, err)
	}
	// 00026's CHECK makes an active row without both credentials unrepresentable;
	// should one ever appear it is treated as absent, so the caller takes the same
	// dummy-comparison path as for an unknown address.
	if digest == nil || len(sealed) == 0 {
		return OperatorAccount{}, ErrNoOperator
	}
	a.Digest = NewPasswordHash(*digest)
	a.Sealed = NewSealedSecret(sealed)
	clear(sealed)
	return a, nil
}

// RecordOperatorAuthEvent writes ONE pre-session row through op_record_auth_event (a
// failure, or OperatorPasswordOK). The address (if any) and the account id (if any) are
// only looked up by the definer; neither is stored (ADR 0021 §1). An empty email, one no
// operator can have (over-long or not storable as text) and uuid.Nil are sent as NULL.
func RecordOperatorAuthEvent(ctx context.Context, c OperatorConn, kind OperatorAuthEvent, email string, admin uuid.UUID) error {
	var e, a any
	if email != "" && len(email) <= maxOperatorEmailBytes && storableAddress(email) {
		e = email
	}
	if admin != uuid.Nil {
		a = admin
	}
	_, err := c.Exec(ctx, recordOperatorAuthEventSQL, string(kind), e, a)
	return operatorErr("record operator auth event", err)
}

// OpenOperatorSession is op_open_session: advance the TOTP step, check the lock, and
// give birth to an MFA-stamped session and its 'login' row -- one statement. A
// refusal (replayed or stale step, lock, not active) is ErrOperatorRefused.
func OpenOperatorSession(ctx context.Context, c OperatorConn, admin uuid.UUID, sessionHash string, step int64) error {
	_, err := c.Exec(ctx, openOperatorSessionSQL, admin, sessionHash, step)
	return operatorErr("open operator session", err)
}

// CompleteOperatorEnrollment is op_complete_enrollment. rawToken is the enrollment
// token AS IT TRAVELLED in the link; the definer hashes it (keyless SHA-256 of its
// UTF-8 text, 00026) and consumes it in the same statement that writes the
// credentials and opens the first session. One refusal for every reason.
func CompleteOperatorEnrollment(ctx context.Context, c OperatorConn, admin uuid.UUID, rawToken, digest string,
	sealed []byte, step int64, sessionHash string) error {
	_, err := c.Exec(ctx, completeOperatorEnrollmentSQL, admin, rawToken, digest, sealed, step, sessionHash)
	return operatorErr("complete operator enrollment", err)
}

// TouchOperatorSession is THE session predicate (ADR 0021 §2 i): alive (8 h absolute,
// 30 min idle, both by the database's wall clock), MFA-stamped, not revoked, operator
// active -- and last_used_at advanced in the same statement. Anything else is
// ErrOperatorRefused.
func TouchOperatorSession(ctx context.Context, c OperatorConn, sessionHash string) (OperatorSession, error) {
	var s OperatorSession
	if err := c.QueryRow(ctx, touchOperatorSessionSQL, sessionHash).Scan(&s.SessionID, &s.AdminID); err != nil {
		return OperatorSession{}, operatorErr("touch operator session", err)
	}
	return s, nil
}

// CloseOperatorSession is op_close_session: revoke through the touch predicate and
// write the 'logout' row in one statement. A dead session is ErrOperatorRefused.
func CloseOperatorSession(ctx context.Context, c OperatorConn, sessionHash string) error {
	_, err := c.Exec(ctx, closeOperatorSessionSQL, sessionHash)
	return operatorErr("close operator session", err)
}

// ------------------------------------------------------------------ OP-10 --
//
// The legal texts on the operator's surface (migration 00027; ADR 0020 §7, ADR 0021
// §2 v). Two exported calls -- a version list and a publication -- and, unexported,
// the two phases the version list is made of. They are free functions over an
// OperatorConn like the seven above; since OP-10 phase B *OperatorDB delegates to the
// two exported ones, as internal/handler/operator's LegalStore (the /operator/legal
// screen's interface), and TestOperatorDB_IsTheStoreAndNothingMore derives that type's
// method set from LegalStore and operatorauth.Store.

// legalVersionsReadKind is op_begin_read's read kind for the version list -- the one
// value of operator_read_tickets_kind_check (00027).
const legalVersionsReadKind = "legal_versions"

// LegalVersionsPage is a page of the version list: Number from 1, Size 1..200 (ADR 0021
// §2 iii's ceiling). The database refuses anything else (op_begin_read, 22023) before
// writing a row; nothing here re-checks it, so the rule lives in one place.
type LegalVersionsPage struct {
	Number int32
	Size   int32
}

// LegalPublisherKind says who published a version, as op_read_legal_versions answers.
type LegalPublisherKind string

const (
	// LegalPublishedByOperator: published_by is a platform_admins.id (op_publish_legal).
	LegalPublishedByOperator LegalPublisherKind = "operator"
	// LegalPublishedByLegacy: any other row -- the M7-06 panel's (a customer admin's id,
	// or none) or one the owner wrote. ADR 0020 §7: the screen says "tenant admin
	// (legacy)". The customer admin's id is not returned.
	LegalPublishedByLegacy LegalPublisherKind = "legacy"
)

// LegalVersion is one row of op_read_legal_versions -- a fixed column list (ADR 0021
// §2 ii). BodyBytes is the stored text's length in BYTES (octet_length: a letter that
// UTF-8 writes in two bytes counts two -- measured on a Maltese text by
// TestOpReadLegalVersions_PagesAreCappedAndOrdered); the text itself is not part of the
// list.
type LegalVersion struct {
	ID          uuid.UUID
	Slug        string
	PublishedAt time.Time
	BodyBytes   int32
	PublishedBy LegalPublisherKind
	// PublisherID and PublisherName are the operator's for an operator row, nil for a
	// legacy one.
	PublisherID   *uuid.UUID
	PublisherName *string
	// Current: this is the version the public page serves (the newest of its slug).
	Current bool
}

// legalVersionsParams is the version list's parameter object as op_begin_read takes
// it: exactly these two keys (00027). The database rebuilds the object it hashes from
// the typed values, so this spelling is not what binds the ticket.
type legalVersionsParams struct {
	PageNumber int32 `json:"page_number"`
	PageSize   int32 `json:"page_size"`
}

// LegalVersions is the two-phase read of ADR 0021 §2 v for the version list: phase one
// (op_begin_read) writes the read's audit row and a ticket and must COMMIT; phase two
// (op_read_legal_versions) consumes the ticket and returns the rows.
//
// 🔴 TWO TRANSACTIONS, AND THE CONNECTION DECIDES WHETHER THEY ARE TWO. On the pool
// (*pgxpool.Pool, which is how *OperatorDB holds its connection) each statement is an
// implicit transaction of its own, so phase one has committed before phase two starts
// -- measured on a pool built by the production constructor:
// TestLegalVersions_OnThePoolTheTwoPhasesAreTwoTransactions. On a pgx.Tx both phases
// run in the caller's transaction and the database refuses phase two (the ticket's
// transaction has not committed), which comes back as ErrOperatorRefused -- measured in
// the same test. ADR 0021 §4: "ikisini tek transaction'da birleştiren bir erişimci
// yazılamaz -- veritabanı zaten reddeder".
func LegalVersions(ctx context.Context, c OperatorConn, sessionHash string, page LegalVersionsPage) ([]LegalVersion, error) {
	params, err := json.Marshal(legalVersionsParams{PageNumber: page.Number, PageSize: page.Size})
	if err != nil {
		return nil, fmt.Errorf("db: legal versions: encode the page: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, legalVersionsReadKind, params)
	if err != nil {
		return nil, err
	}
	return readLegalVersions(ctx, c, sessionHash, t, page)
}

// PublishLegal is op_publish_legal: one new version of one document and its
// 'legal_publish' audit row, in one statement. The publisher is the operator the
// session resolves to; there is no parameter for it. A dead session is
// ErrOperatorRefused; a document the database will not take (a slug outside the closed
// set, a blank body, more than 256 KiB) is a database error carrying SQLSTATE 22023.
// The caller refreshes the public snapshot afterwards (internal/domain/legal.Store.Refresh
// -- ADR 0020 §7, one replica).
func PublishLegal(ctx context.Context, c OperatorConn, sessionHash, slug, body string) error {
	_, err := c.Exec(ctx, publishLegalSQL, sessionHash, slug, body)
	return operatorErr("publish legal document", err)
}

// beginOperatorRead is op_begin_read: the RAW ticket of a read whose audit row the
// statement wrote. kind is a read kind (00027's closed set) and params that kind's
// parameter object as JSON.
func beginOperatorRead(ctx context.Context, c OperatorConn, sessionHash, kind string, params []byte) (readTicket, error) {
	var raw string
	if err := c.QueryRow(ctx, beginOperatorReadSQL, sessionHash, kind, string(params)).Scan(&raw); err != nil {
		return readTicket{}, operatorErr("begin operator read", err)
	}
	return readTicket{v: &raw}, nil
}

// readLegalVersions is op_read_legal_versions: consume the ticket (bound to the session,
// the read kind and these page values), then the page of versions.
func readLegalVersions(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, page LegalVersionsPage) ([]LegalVersion, error) {
	rows, err := c.Query(ctx, readLegalVersionsSQL, sessionHash, t.reveal(), page.Number, page.Size)
	if err != nil {
		return nil, operatorErr("read legal versions", err)
	}
	defer rows.Close()
	var out []LegalVersion
	for rows.Next() {
		var (
			v    LegalVersion
			kind string
		)
		if err := rows.Scan(&v.ID, &v.Slug, &v.PublishedAt, &v.BodyBytes, &kind,
			&v.PublisherID, &v.PublisherName, &v.Current); err != nil {
			return nil, operatorErr("read legal versions", err)
		}
		v.PublishedBy = LegalPublisherKind(kind)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read legal versions", err)
	}
	return out, nil
}

// ------------------------------------------------------------------ OP-11 --
//
// The tenant list (with its search) and one tenant's overview on the operator's surface
// (migration 00029; ADR 0021 §2 v, §3.2). Two exported two-phase reads in LegalVersions'
// shape -- free functions over an OperatorConn; since OP-11 phase B *OperatorDB delegates
// to both, as internal/handler/operator's TenantStore (the /operator/tenants screens'
// interface), and TestOperatorDB_IsTheStoreAndNothingMore derives that type's method set
// from TenantStore, LegalStore and operatorauth.Store.
//
// These are the first operator reads of TENANT data, and inside the two functions no
// row level security applies (their owner is BYPASSRLS): what keeps one tenant's rows
// out of another's overview is the tenant filter each statement of
// op_read_tenant_detail carries, and what limits the list is its fixed column list and
// the 200-row ceiling (00029 section 4).

// The read kinds of 00029 -- members of operator_read_tickets_kind_check.
const (
	tenantsReadKind      = "tenants"
	tenantDetailReadKind = "tenant_detail"
)

// MaxTenantSearchRunes is the tenant list's bound on the search term, in characters
// (00029: the longest thing the term can usefully be is an e-mail address). TenantList
// refuses a longer term itself, before a round trip; op_begin_read refuses it again
// (SQLSTATE 22023) for a caller that is not TenantList. The two copies are held equal
// by TestTenantList_TheSearchTermMeetsTheSameBoundInGoAndSQL.
const MaxTenantSearchRunes = 254

// ErrTenantSearchRefused is TenantList's answer for a search term it will not send: one
// PostgreSQL cannot hold as text at all (invalid UTF-8, a NUL character -- it would fail
// inside the statement with an encoding error, 22021 or 22P05, not with op_begin_read's
// own refusal, and no name or address can contain it) or one longer than
// MaxTenantSearchRunes characters. It is decided here, without a round trip. For the long
// term the reason is the server's statement log: where statements are logged with their
// parameters (the development database, log_statement = all -- the OP-11 A security
// review measured it there) sending the term writes it to that log in full, only for
// op_begin_read to refuse it. (By the same mechanism a term within the bound reaches that
// log in development -- an inference from that measurement, the log was not read here;
// production logs no statements -- ADR 0021, "Karar verilmedi".) No row is written
// (nothing was read).
var ErrTenantSearchRefused = errors.New("db: tenant search term refused")

// ErrNoSuchTenant is TenantDetail's answer when the id names no tenant. It is NOT a
// refusal: phase one has committed the 'read' row naming that id before phase two looked
// (00029 section 4.2), so the trail already holds the attempt.
var ErrNoSuchTenant = errors.New("db: no such tenant")

// TenantListQuery is a page of the tenant list. Search is matched against a tenant's
// name (case-insensitive substring, metacharacter-free), an admin's address (exact,
// case-insensitive; only for a term containing '@') and the tenant's id (a whole
// hyphenated uuid); "" lists every tenant. The read's audit row records the term's class
// -- none, text, address or id -- never the term (00029 section 3). Number from 1, Size
// 1..200; Search at most MaxTenantSearchRunes characters. The database refuses any other
// page (op_begin_read, 22023) before writing a row.
type TenantListQuery struct {
	Search string
	Number int32
	Size   int32
}

// TenantSummary is one row of op_read_tenants -- a fixed column list (ADR 0021 §2 ii):
// what tells one tenant from another in a list, nothing more. Newest first.
type TenantSummary struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
	Plan      string
	// SuspendedAt (00063, OP-15) is when the tenant's suspension began, or nil when it is not
	// suspended -- the list's chip (ADR 0025 §5, K15-3). The reason is the overview's.
	SuspendedAt *time.Time
}

// TenantOverview is op_read_tenant_detail's row: the tenant's identity for the banner of
// its screens (ADR 0020 §9) and four counts of what is live -- not the tenant's data.
// tenants.structure is deliberately not in it: nothing reads that column after sign-up
// (internal/handler's TestSignupStructure_DecidesNothingAfterSignUp), the operator's
// overview included.
type TenantOverview struct {
	ID           uuid.UUID
	Name         string
	CreatedAt    time.Time
	Plan         string
	BusinessType string
	// Locations counts every location; the other three count rows whose status is
	// 'active' (employees, plaques, panel accounts).
	Locations       int64
	ActiveEmployees int64
	ActivePlaques   int64
	ActiveAdmins    int64
	// The integration API's state (K-22; migration 00057, M11 API-13a): APIEnabledAt is the
	// instant it was first opened and nil while it is closed (op_disable_tenant_api clears it, a
	// later enable takes a new instant); APICode is the spec's `company` label, nil until the
	// first enable and KEPT by a disable (punches still carry it).
	APIEnabledAt *time.Time
	APICode      *string
	// The suspension (00063, OP-15; ADR 0025 §1): SuspendedAt is when it began (the first
	// suspending call's wall clock) and SuspensionReason its code -- nil and "" for a tenant
	// that is not suspended (00063's CHECK makes the two set or unset together). The code is
	// carried VERBATIM: a code this build does not know reads SuspensionReason.Known() false,
	// never as a neighbour; its words are the screen's.
	SuspendedAt      *time.Time
	SuspensionReason SuspensionReason
	// The connected business (00166, M17-42; ADR 0054): RMSConnectedAt is when the operator first
	// marked the business connected to its RMS, nil while it is not; FeedCorrectionsFrom is when its
	// versioned void feed was opened, nil while the feed is closed. The database keeps the second nil
	// while the first is (tenants_feed_corrections_need_rms).
	RMSConnectedAt      *time.Time
	FeedCorrectionsFrom *time.Time
}

// tenantsParams and tenantDetailParams are the two kinds' parameter objects as
// op_begin_read takes them: exactly these keys (00029). The database rebuilds the object
// it hashes from the typed values, so this spelling does not bind the ticket.
type tenantsParams struct {
	PageNumber int32  `json:"page_number"`
	PageSize   int32  `json:"page_size"`
	Query      string `json:"query"`
}

type tenantDetailParams struct {
	TenantID uuid.UUID `json:"tenant_id"`
}

// storableText reports whether PostgreSQL can hold s as text: valid UTF-8 (the server
// encoding) and no NUL. storableAddress's rule, for a search term.
func storableText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// TenantList is the two-phase read of the tenant list: op_begin_read writes the read's
// 'read' row -- the page and the term's class, never the term -- and a ticket bound to the
// session and to every parameter; op_read_tenants consumes it and returns the page. As
// with LegalVersions, the two phases are two transactions only on a pool; on a pgx.Tx the
// database refuses phase two and this returns ErrOperatorRefused. A dead session is
// ErrOperatorRefused; a term it will not send is ErrTenantSearchRefused; a page outside
// the database's bounds is a database error carrying 22023.
func TenantList(ctx context.Context, c OperatorConn, sessionHash string, q TenantListQuery) ([]TenantSummary, error) {
	if !storableText(q.Search) || utf8.RuneCountInString(q.Search) > MaxTenantSearchRunes {
		return nil, ErrTenantSearchRefused
	}
	params, err := json.Marshal(tenantsParams{PageNumber: q.Number, PageSize: q.Size, Query: q.Search})
	if err != nil {
		return nil, fmt.Errorf("db: tenant list: encode the page: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, tenantsReadKind, params)
	if err != nil {
		return nil, err
	}
	return readTenants(ctx, c, sessionHash, t, q)
}

// TenantDetail is the two-phase read of one tenant's overview. An id that names no
// tenant is ErrNoSuchTenant -- after the 'read' row naming it has committed. A dead
// session is ErrOperatorRefused (and so is a pgx.Tx, as for TenantList).
func TenantDetail(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID) (TenantOverview, error) {
	params, err := json.Marshal(tenantDetailParams{TenantID: tenantID})
	if err != nil {
		return TenantOverview{}, fmt.Errorf("db: tenant detail: encode the parameters: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, tenantDetailReadKind, params)
	if err != nil {
		return TenantOverview{}, err
	}
	return readTenantDetail(ctx, c, sessionHash, t, tenantID)
}

// readTenants is op_read_tenants: consume the ticket (bound to the session, the kind,
// the term and the page), then the page of tenants.
func readTenants(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, q TenantListQuery) ([]TenantSummary, error) {
	rows, err := c.Query(ctx, readTenantsSQL, sessionHash, t.reveal(), q.Search, q.Number, q.Size)
	if err != nil {
		return nil, operatorErr("read tenants", err)
	}
	defer rows.Close()
	var out []TenantSummary
	for rows.Next() {
		var s TenantSummary
		if err := rows.Scan(&s.ID, &s.Name, &s.CreatedAt, &s.Plan, &s.SuspendedAt); err != nil {
			return nil, operatorErr("read tenants", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read tenants", err)
	}
	return out, nil
}

// readTenantDetail is op_read_tenant_detail: consume the ticket (bound to the session,
// the kind and the tenant id), then the overview -- one row, or none for an unknown id.
func readTenantDetail(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, tenantID uuid.UUID) (TenantOverview, error) {
	var o TenantOverview
	var reason *string
	err := c.QueryRow(ctx, readTenantDetailSQL, sessionHash, t.reveal(), tenantID).Scan(
		&o.ID, &o.Name, &o.CreatedAt, &o.Plan, &o.BusinessType,
		&o.Locations, &o.ActiveEmployees, &o.ActivePlaques, &o.ActiveAdmins, &o.APIEnabledAt, &o.APICode,
		&o.SuspendedAt, &reason, &o.RMSConnectedAt, &o.FeedCorrectionsFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return TenantOverview{}, ErrNoSuchTenant
	}
	if err != nil {
		return TenantOverview{}, operatorErr("read tenant detail", err)
	}
	if reason != nil {
		o.SuspensionReason = SuspensionReason(*reason)
	}
	return o, nil
}

// ------------------------------------------------------------------ OP-13 --
//
// One tenant's plaque inventory on the operator's surface (migration 00030; ADR 0021 §2 v,
// §3.2; CLAUDE.md §4.7). One exported two-phase read in TenantDetail's shape -- a free
// function over an OperatorConn; since OP-13 phase B *OperatorDB delegates to it, as
// internal/handler/operator's PlaqueStore (the /operator/tenants/{id}/plaques screen's
// interface), and TestOperatorDB_IsTheStoreAndNothingMore derives that type's method set
// from PlaqueStore too.
//
// Inside op_read_tenant_plaques no row level security applies (its owner is BYPASSRLS):
// what keeps another tenant's plaques out is the tenant filter on each of its three table
// references, and what keeps the plaque KEYS out is the definer's column grant -- it holds
// no SELECT on aes_key_ref or app_key_ref; the forms measured to fail (42501) are listed in
// ADR 0021's "OP-13 uygulama notu", PART I -- a changed function body among those that fail
// on that grant. Three of the listed forms, the writes' RETURNING *, do not isolate it: they
// need a write privilege on tags too, which the definer does not hold either, and each of
// the two missing grants refuses them on its own (measured). No field below carries a key,
// a key's presence or anything computed from one.

// tenantPlaquesReadKind is 00030's read kind -- a member of operator_read_tickets_kind_check.
const tenantPlaquesReadKind = "tenant_plaques"

// MaxTenantPlaques is op_read_tenant_plaques' row ceiling: the body's LIMIT 200 (ADR 0021
// §2 iii). There is no paging (OP-13 decision K13-2); TenantPlaqueInventory.Total says how
// many plaques the tenant holds in all.
const MaxTenantPlaques = 200

// TenantPlaqueInventory is the one read's three answers: the tenant -- its name for the
// header of the screen (ADR 0020 §9) --, the fact that it exists (an id that names no tenant
// is ErrNoSuchTenant, never an empty inventory), and its plaques: the first
// MaxTenantPlaques of them in the tenant's own list order (stock first, then by uid) and
// Total, every plaque it holds, counted by the same statement.
type TenantPlaqueInventory struct {
	TenantID   uuid.UUID
	TenantName string
	Total      int64
	Plaques    []TenantPlaque
}

// Truncated reports whether the tenant holds more plaques than the read returned.
func (i TenantPlaqueInventory) Truncated() bool { return i.Total > int64(len(i.Plaques)) }

// TenantPlaque is one plaque: the columns of the tenant's own list (db/queries/tags.sql
// ListTagsForTenant) and the name of the location it is mounted at. Status is the
// database's value VERBATIM -- the function maps nothing -- and Shape is the closed reading
// of it.
type TenantPlaque struct {
	UID          string
	Status       string
	LocationID   *uuid.UUID
	LocationName *string
	// EncodedAt is the one record that the chip took its keys (ADR 0017 §5.1 step 9); nil
	// means the encode was never recorded.
	EncodedAt  *time.Time
	CreatedAt  time.Time
	RetiredAt  *time.Time
	ReplacedBy *string
	// LastCtr is the chip's read counter as last accepted. Read here, never written: the
	// advance is AdvanceTagCounter's one conditional statement (CLAUDE.md §4.4).
	LastCtr int32
}

// PlaqueShape is a plaque's state read from status, encoded_at and location together.
type PlaqueShape string

// The shapes. Six name the states the schema allows (tags_status_check's four values,
// the two in-service ones split by the encode stamp); PlaqueUnrecognised is everything
// else.
const (
	// PlaqueOnAWall: active, mounted, encode recorded.
	PlaqueOnAWall PlaqueShape = "on_a_wall"
	// PlaqueOnAWallNeverEncoded: active and mounted with NO encode stamp -- the A-1 shape
	// (backlog T75): the plaque takes taps although nothing records that it ever received
	// its keys.
	PlaqueOnAWallNeverEncoded PlaqueShape = "on_a_wall_never_encoded"
	// PlaqueInStock: unassigned (no wall), encode recorded -- ready to mount.
	PlaqueInStock PlaqueShape = "in_stock"
	// PlaqueInStockNotEncoded: unassigned with no encode stamp -- the panel refuses to
	// mount it (migration 00025).
	PlaqueInStockNotEncoded PlaqueShape = "in_stock_not_encoded"
	// PlaqueRetired: replaced; taps reject (ReplacedBy names the successor, if any).
	PlaqueRetired PlaqueShape = "retired"
	// PlaqueLost: reported lost; taps reject.
	PlaqueLost PlaqueShape = "lost"
	// PlaqueUnrecognised: a status the mapping does not name, or a combination the schema
	// forbids (an active or retired plaque with no location, an unassigned one with a
	// location). FAIL-CLOSED: such a row is neither dropped nor read as a neighbouring
	// state -- it is this, for the screen to show as unrecognised.
	PlaqueUnrecognised PlaqueShape = "unrecognised"
)

// Shape is the closed mapping. The status comparison is exact (no case folding, no
// trimming): the database's CHECK writes the four values in lower case, and anything
// else is not one of them.
func (p TenantPlaque) Shape() PlaqueShape {
	mounted := p.LocationID != nil
	switch p.Status {
	case "active":
		switch {
		case !mounted:
			return PlaqueUnrecognised
		case p.EncodedAt == nil:
			return PlaqueOnAWallNeverEncoded
		default:
			return PlaqueOnAWall
		}
	case "unassigned":
		switch {
		case mounted:
			return PlaqueUnrecognised
		case p.EncodedAt == nil:
			return PlaqueInStockNotEncoded
		default:
			return PlaqueInStock
		}
	case "retired":
		if !mounted {
			return PlaqueUnrecognised
		}
		return PlaqueRetired
	case "lost":
		return PlaqueLost
	}
	return PlaqueUnrecognised
}

// TenantPlaques is the two-phase read of one tenant's plaque inventory: op_begin_read
// writes the read's 'read' row (target_scope 'tenant_plaques', the tenant named) and a
// ticket bound to the session and the tenant; op_read_tenant_plaques consumes it and
// returns the inventory. An id that names no tenant is ErrNoSuchTenant -- after the 'read'
// row naming it has committed. A dead session is ErrOperatorRefused, and so is a pgx.Tx (the
// two phases are two transactions only on a pool, as for TenantList).
func TenantPlaques(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID) (TenantPlaqueInventory, error) {
	// The parameter object is the overview's, {tenant_id}: 00030 gives the kind 00029's
	// tenant_detail branch, and the KIND is what tells the two reads' tickets apart.
	params, err := json.Marshal(tenantDetailParams{TenantID: tenantID})
	if err != nil {
		return TenantPlaqueInventory{}, fmt.Errorf("db: tenant plaques: encode the parameters: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, tenantPlaquesReadKind, params)
	if err != nil {
		return TenantPlaqueInventory{}, err
	}
	return readTenantPlaques(ctx, c, sessionHash, t, tenantID)
}

// errPlaqueOfAnotherTenant is readTenantPlaques' refusal of a row that names another tenant
// than the one asked for. The statement cannot produce one (`t.id = p_tenant_id`); this is
// the Go side's copy of that filter, so a regression in the SQL is an error here rather
// than another tenant's plaques on the screen.
var errPlaqueOfAnotherTenant = errors.New("db: read tenant plaques: a row names another tenant")

// readTenantPlaques is op_read_tenant_plaques: consume the ticket (bound to the session, the
// kind and the tenant id), then the inventory -- zero rows for an unknown id, one row with
// no plaque for a tenant without plaques, otherwise one row per plaque (at most
// MaxTenantPlaques), every row carrying the tenant and the total.
func readTenantPlaques(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, tenantID uuid.UUID) (TenantPlaqueInventory, error) {
	rows, err := c.Query(ctx, readTenantPlaquesSQL, sessionHash, t.reveal(), tenantID)
	if err != nil {
		return TenantPlaqueInventory{}, operatorErr("read tenant plaques", err)
	}
	defer rows.Close()
	var (
		inv  TenantPlaqueInventory
		seen bool
	)
	for rows.Next() {
		// The plaque columns are NULL on the one row of a tenant without plaques (the
		// LEFT JOIN), so they scan into pointers whatever the column's own nullability.
		var (
			id          uuid.UUID
			name        string
			uid, status *string
			p           TenantPlaque
			createdAt   *time.Time
			lastCtr     *int32
			total       int64
		)
		if err := rows.Scan(&id, &name, &uid, &status, &p.LocationID, &p.LocationName,
			&p.EncodedAt, &createdAt, &p.RetiredAt, &p.ReplacedBy, &lastCtr, &total); err != nil {
			return TenantPlaqueInventory{}, operatorErr("read tenant plaques", err)
		}
		if id != tenantID {
			return TenantPlaqueInventory{}, errPlaqueOfAnotherTenant
		}
		seen = true
		inv.TenantID, inv.TenantName, inv.Total = id, name, total
		if uid == nil {
			continue
		}
		// A missing status stays "" -- which Shape reads as unrecognised (fail-closed) --
		// rather than becoming any status.
		p.UID, p.Status, p.CreatedAt, p.LastCtr = *uid, valueOr(status), valueOr(createdAt), valueOr(lastCtr)
		inv.Plaques = append(inv.Plaques, p)
	}
	if err := rows.Err(); err != nil {
		return TenantPlaqueInventory{}, operatorErr("read tenant plaques", err)
	}
	if !seen {
		return TenantPlaqueInventory{}, ErrNoSuchTenant
	}
	return inv, nil
}

// valueOr is *p, or T's zero value for nil.
func valueOr[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// ------------------------------------------------------------------ OP-14 --
//
// The operator's own audit log on the operator's surface (migration 00031; ADR 0020 §5, ADR
// 0021 §1, §2 v). One exported two-phase read in TenantList's shape -- a free function over
// an OperatorConn; since OP-14 phase B *OperatorDB delegates to it, as
// internal/handler/operator's AuditStore (the /operator/audit screen's interface), and
// TestOperatorDB_IsTheStoreAndNothingMore derives that type's method set from AuditStore too.
//
// tappa_operator holds no SELECT on operator_audit_log: the only way to read it is this
// read, and every read of it is itself a 'read' row, committed before a row is returned. The
// rows' detail is never returned raw: op_read_audit reads a CLOSED list of shapes out of it
// (search class, filter, legal slug and byte length -- values of closed sets or a bounded
// integer) and marks every other shape unrecognised -- so a value a writer put into detail
// by mistake has no field below to arrive in.

// operatorAuditReadKind is 00031's read kind -- a member of operator_read_tickets_kind_check.
const operatorAuditReadKind = "operator_audit"

// OperatorAuditKind is a kind of operator_audit_log row: the closed set of
// operator_audit_log_kind_check. The schema's CHECK, op_begin_read's filter list,
// op_read_audit's filter shape and OperatorAuditKinds are four copies of one set, held equal
// by TestOperatorAuditKinds_TheSchemaTheFunctionsAndTheGoListAgree (each against the
// database) and TestOperatorAuditKinds_TheTypedConstantsAreTheList (the constants of this
// type, type-checked, against the list).
type OperatorAuditKind string

// The kinds, in the CHECK's order: the six pre-session ones (no session, no actor) first.
const (
	OperatorAuditLoginFailed      OperatorAuditKind = "login_failed"
	OperatorAuditUnknownEmail     OperatorAuditKind = "unknown_email"
	OperatorAuditTOTPFailed       OperatorAuditKind = "totp_failed"
	OperatorAuditLocked           OperatorAuditKind = "locked"
	OperatorAuditEnrollmentFailed OperatorAuditKind = "enrollment_failed"
	OperatorAuditPasswordOK       OperatorAuditKind = "password_ok"
	OperatorAuditLogin            OperatorAuditKind = "login"
	OperatorAuditEnrollment       OperatorAuditKind = "enrollment"
	OperatorAuditLogout           OperatorAuditKind = "logout"
	OperatorAuditRead             OperatorAuditKind = "read"
	OperatorAuditLegalPublish     OperatorAuditKind = "legal_publish"
)

// operatorAuditKinds is the closed set, one array; OperatorAuditKinds hands out copies.
var operatorAuditKinds = [...]OperatorAuditKind{
	OperatorAuditLoginFailed, OperatorAuditUnknownEmail, OperatorAuditTOTPFailed,
	OperatorAuditLocked, OperatorAuditEnrollmentFailed, OperatorAuditPasswordOK,
	OperatorAuditLogin, OperatorAuditEnrollment, OperatorAuditLogout, OperatorAuditRead,
	OperatorAuditLegalPublish,
	OperatorAuditOperatorCreated, OperatorAuditOperatorMFAReset, OperatorAuditOperatorDisabled,
	OperatorAuditTenantVATChecked,
	OperatorAuditTenantAPIEnabled, OperatorAuditTenantAPIDisabled,
	OperatorAuditHoldingCreated, OperatorAuditHoldingMemberAdded, OperatorAuditHoldingMemberRemoved,
	OperatorAuditTenantSuspended, OperatorAuditTenantReinstated,
	OperatorAuditOAuthClientRegistered, OperatorAuditOAuthClientSecretRotated,
	OperatorAuditOAuthClientRedirectsChanged, OperatorAuditOAuthClientDisabled,
	OperatorAuditRMSConnectedSet, OperatorAuditRMSConnectedCleared,
	OperatorAuditFeedCorrectionsOpened, OperatorAuditFeedCorrectionsClosed,
	OperatorAuditOAuthClientScopesChanged,
}

// OperatorAuditKinds returns the closed set of audit kinds, in the CHECK's order -- a fresh
// slice the caller may keep.
func OperatorAuditKinds() []OperatorAuditKind {
	out := make([]OperatorAuditKind, len(operatorAuditKinds))
	copy(out, operatorAuditKinds[:])
	return out
}

// Known reports whether k is a member of the closed set. The comparison is exact -- no case
// folding, no trimming: the CHECK writes the kinds in lower case and anything else is not
// one of them.
func (k OperatorAuditKind) Known() bool {
	for _, m := range operatorAuditKinds {
		if k == m {
			return true
		}
	}
	return false
}

// ----------------------------------------------------------------- OP-14 D --
//
// The platform owner's three cmd/opadmin actions (migration 00033; ADR 0020 §5's one named
// exception to "every audit row comes from a definer"): the SQL opadmin generates and
// tappa_owner applies writes ONE row per action in the same DO block that changes the account.
// No function here writes them and no op_* can -- op_record_auth_event's closed set does not
// name them, and tappa_operator holds no INSERT on the log -- so these constants are what the
// read and the screen name, not what this package sends.

// The owner kinds, in the CHECK's order (after legal_publish). Each row names the account by
// its id (target_admin_id) and carries nothing else: no session, no actor, no tenant, no scope,
// no page, detail {} -- operator_audit_log_actor_shape's third arm.
const (
	OperatorAuditOperatorCreated  OperatorAuditKind = "operator_created"
	OperatorAuditOperatorMFAReset OperatorAuditKind = "operator_mfa_reset"
	OperatorAuditOperatorDisabled OperatorAuditKind = "operator_disabled"
)

// ByOwner reports whether k is one of the three kinds the platform owner's opadmin SQL writes:
// the kinds of actor_shape's third arm, which TestOperatorAuditKinds_TheSchemaTheFunctionsAndTheGoListAgree
// holds equal to this answer for every kind the CHECK names. A row of such a kind was written
// under no operator session -- by the database's owner, outside the operator surface.
func (k OperatorAuditKind) ByOwner() bool {
	switch k {
	case OperatorAuditOperatorCreated, OperatorAuditOperatorMFAReset, OperatorAuditOperatorDisabled:
		return true
	}
	return false
}

// MaxOperatorAuditPage is the last page the log can be read at (00031: op_begin_read refuses
// a later one with 22023, and op_read_audit's OFFSET is bounded by it). The log only grows and
// a page is OFFSET (page-1) x size over it; an older row is reached through the kind filter.
const MaxOperatorAuditPage = 1000

// ErrOperatorAuditFilterRefused is OperatorAudit's answer for a kind filter that is neither
// empty nor a member of the closed set. It is decided here, without a round trip (the
// database would refuse it with 22023 as well) -- the value has no business in a statement.
// No row is written (nothing was read).
var ErrOperatorAuditFilterRefused = errors.New("db: operator audit filter refused")

// OperatorAuditQuery is a page of the log. Kind is "" for every kind, or one member of the
// closed set; Number from 1 to MaxOperatorAuditPage; Size 1..200. The read's own audit row
// records the filter (the kind, or "all") and the page -- both values of closed sets or plain
// integers. The database refuses any other page (op_begin_read, 22023) before writing a row.
type OperatorAuditQuery struct {
	Kind   OperatorAuditKind
	Number int32
	Size   int32
}

// OperatorAuditEntry is one row of op_read_audit -- a fixed column list (ADR 0021 §2 ii),
// newest first. What a field does NOT carry matters as much as what it does:
//   - Kind is the row's kind VERBATIM (OperatorAuditKind(e.Kind).Known() says whether this
//     build names it -- a later migration's kind reads as unknown, never as a neighbour);
//   - SessionID is the operator session's id, not its hash (no op_* takes an id);
//   - ActorName, TargetAdminName and TargetTenantName are names other tables hold (an
//     operator's display name, a tenant's name) -- free text, for the screen to escape;
//   - Scope is the read kind of a 'read' row, and only when it is one op_read_audit names;
//   - SearchClass, FilterKind, LegalSlug and LegalBytes are what the closed list of detail
//     shapes reads out, and only when DetailRecognised; the detail itself is never returned.
type OperatorAuditEntry struct {
	ID               uuid.UUID
	At               time.Time
	Kind             string
	SessionID        *uuid.UUID
	ActorID          *uuid.UUID
	ActorName        *string
	TargetAdminID    *uuid.UUID
	TargetAdminName  *string
	TargetTenantID   *uuid.UUID
	TargetTenantName *string
	Scope            *string
	PageNumber       *int32
	PageSize         *int32
	SearchClass      *string
	FilterKind       *string
	LegalSlug        *string
	LegalBytes       *int32
	// DetailRecognised: the row's (kind, scope, detail) is a shape on op_read_audit's closed
	// list. false is FAIL-CLOSED: the detail is not shown, the row still is.
	DetailRecognised bool
}

// operatorAuditParams is the read's parameter object as op_begin_read takes it: exactly these
// keys (00031). The database rebuilds the object it hashes from the typed values, so this
// spelling does not bind the ticket.
type operatorAuditParams struct {
	Kind       string `json:"kind"`
	PageNumber int32  `json:"page_number"`
	PageSize   int32  `json:"page_size"`
}

// OperatorAudit is the two-phase read of the operator's own log: op_begin_read writes the
// read's 'read' row (scope 'operator_audit', the page, the filter) and a ticket bound to the
// session, the filter and the page; op_read_audit consumes it and returns the page. As with
// TenantList, the two phases are two transactions only on a pool; on a pgx.Tx the database
// refuses phase two and this returns ErrOperatorRefused. A dead session is
// ErrOperatorRefused; a filter outside the set is ErrOperatorAuditFilterRefused; a page
// outside the database's bounds is a database error carrying 22023.
func OperatorAudit(ctx context.Context, c OperatorConn, sessionHash string, q OperatorAuditQuery) ([]OperatorAuditEntry, error) {
	if q.Kind != "" && !q.Kind.Known() {
		return nil, ErrOperatorAuditFilterRefused
	}
	params, err := json.Marshal(operatorAuditParams{Kind: string(q.Kind), PageNumber: q.Number, PageSize: q.Size})
	if err != nil {
		return nil, fmt.Errorf("db: operator audit: encode the page: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, operatorAuditReadKind, params)
	if err != nil {
		return nil, err
	}
	return readOperatorAudit(ctx, c, sessionHash, t, q)
}

// readOperatorAudit is op_read_audit: consume the ticket (bound to the session, the kind
// filter and the page), then the page of the log.
func readOperatorAudit(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, q OperatorAuditQuery) ([]OperatorAuditEntry, error) {
	rows, err := c.Query(ctx, readOperatorAuditSQL, sessionHash, t.reveal(), string(q.Kind), q.Number, q.Size)
	if err != nil {
		return nil, operatorErr("read operator audit", err)
	}
	defer rows.Close()
	var out []OperatorAuditEntry
	for rows.Next() {
		var e OperatorAuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.SessionID, &e.ActorID, &e.ActorName,
			&e.TargetAdminID, &e.TargetAdminName, &e.TargetTenantID, &e.TargetTenantName,
			&e.Scope, &e.PageNumber, &e.PageSize, &e.SearchClass, &e.FilterKind, &e.LegalSlug,
			&e.LegalBytes, &e.DetailRecognised); err != nil {
			return nil, operatorErr("read operator audit", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read operator audit", err)
	}
	return out, nil
}

// ------------------------------------------------------------------ OP-12 --
//
// One tenant's billing months on the operator's surface (migration 00032; ADR 0021 §2 v,
// §3.2; CLAUDE.md §4.6, §6). One exported two-phase read in TenantPlaques' shape -- a free
// function over an OperatorConn; it hands its readTicket from phase one to phase two (the
// type's comment lists it). The screen and *OperatorDB's method are OP-12 phase B.
//
// 🔴 THE FIGURES ARE THE TENANT'S OWN. op_read_tenant_billing is a third copy of the glue
// around 00016's five billing functions (db/queries/billing.sql's Preview and Close are the
// other two), compared with the tenant's path month by month, on its fixtures, by
// TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure (the month the tenant is in, at
// instants that test does not run at, is TestOpReadTenantBilling_TheNewestMonthIsTheZonesAtAnyInstant's;
// migration 00032's header names the limit). Nothing here computes a figure.
//
// 🔴 MONEY STAYS A DECIMAL. UnitPrice and AmountDue are pgtype.Numeric -- a big.Int mantissa
// and a decimal exponent, exact -- and leave this package that way: package db cannot import
// internal/domain/billing (billing imports db), so turning them into billing.Money
// (MoneyFromNumeric) is the caller's. MoneyFromNumeric refuses MORE than two decimal places
// and accepts fewer: a value whose scale was lost (1.5, or a zero, which pgx carries as 0 x
// 10^0) converts without complaint, so it is no scale barrier -- the scale is pinned in SQL
// (TestOpReadTenantBilling_MoneyIsNumericAtScaleTwo; ADR 0021's OP-12 note, L4). No float64 is
// produced here and nothing here multiplies.

// tenantBillingReadKind is 00032's read kind -- a member of operator_read_tickets_kind_check.
const tenantBillingReadKind = "tenant_billing"

// The page: TenantBillingMonthsPerPage of the tenant's local months, newest first, pages 1 to
// MaxTenantBillingPage (00032: op_begin_read refuses any other page with 22023 and
// op_read_tenant_billing bounds the page in its body as well). Five pages of twelve are sixty
// months -- the tenant's own history depth, internal/domain/billing HistoryCap (held equal by
// TestTenantBilling_FivePagesOfTwelveAreTheTenantsHistoryCap, from outside the package).
const (
	MaxTenantBillingPage       = 5
	TenantBillingMonthsPerPage = 12
)

// readTenantBillingSQL is phase two; phase one is beginOperatorReadSQL. Mirrored in
// db/queries/operator.sql.
const readTenantBillingSQL = `SELECT tenant_id, tenant_name, period_month, after_signup, frozen, period_from,
       period_to, period_timezone, plan, first_chargeable_month, free_period, employee_count,
       unstamped_employees, unit_price, currency, amount_due, closed_at, period_has_ended
FROM public.op_read_tenant_billing($1, $2, $3, $4)`

// 🔴 PHASE TWO CARRIES ITS OWN STATEMENT TIMEOUT (OP-12 phase B; ADR 0021's OP-12 note, L5).
// The operator's pool sets none (the server's is 0) and the read was measured taking seconds
// on a large roster, so without a bound a slow read holds a connection and the operator's
// request for as long as it runs. Phase two therefore runs in a transaction of its own whose
// first statement is tenantBillingStatementTimeoutSQL: LOCAL, so it ends with that
// transaction and never reaches the next user of the pooled connection. A read past it is
// SQLSTATE 57014, which operatorErr turns into a plain database error -- the screen's 503,
// never a page of zero amounts -- and the rollback undoes the ticket's consumption with
// everything else phase two did; the 'read' row phase one committed stays.
//
// TenantBillingReadTimeout is that bound as a Go value; the statement spells the same number
// in milliseconds (SET takes no parameter, and the statements carry no quoted literal --
// TestOperatorSQL_OnlyBoundParameters). TestTenantBilling_TheStatementSpellsTheReadTimeout
// holds the two equal. WHY 15 SECONDS, arithmetic rather than taste:
//
//	the slowest read measured (L5: dev's largest roster, twelve live months)  6.1 s
//	x 2 headroom                                                              12.2 s  <= 15 s
//	the request's own deadline (httpx.RequestTimeout)                          30 s
//	/ 2: the bound fires first, with room for the session predicate, phase one
//	and the render, so a slow read is the database's 57014 and the screen's
//	designed 503 -- not the router's deadline                                 15 s
//
// 15 s is the largest number under the second line and clears the first; the handler's test
// holds 2 x TenantBillingReadTimeout <= httpx.RequestTimeout
// (TestBillingRead_TheBoundFiresBeforeTheRequestDeadline). Production rosters count tens, and a
// read of them is milliseconds.
const (
	tenantBillingStatementTimeoutSQL = `SET LOCAL statement_timeout = 15000`
	TenantBillingReadTimeout         = 15 * time.Second
)

// operatorTxConn is an OperatorConn that can open a transaction -- *pgxpool.Pool, *pgx.Conn
// and pgx.Tx each are one (on a pgx.Tx, Begin is a savepoint). TenantBilling's phase two needs
// a transaction of its own for its SET LOCAL.
type operatorTxConn interface {
	OperatorConn
	Begin(ctx context.Context) (pgx.Tx, error)
}

// errBillingNeedsATransaction is TenantBilling's refusal of a connection that cannot open a
// transaction, answered BEFORE phase one: a read that could not bound its second phase does
// not write the 'read' row of the first.
var errBillingNeedsATransaction = errors.New("db: tenant billing: the connection cannot open a transaction for the read's time bound")

// TenantBillingTimeline is the one read's three answers: the tenant -- its name for the
// header of the screen (ADR 0020 §9) --, the fact that it exists (an id that names no tenant
// is ErrNoSuchTenant, never an empty timeline), and a page of its months: exactly
// TenantBillingMonthsPerPage of them, newest first.
type TenantBillingTimeline struct {
	TenantID   uuid.UUID
	TenantName string
	Page       int32
	Months     []TenantBillingMonth
}

// TenantBillingMonth is one local month of the tenant. It is one of three things, and the two
// booleans say which -- the figures mean something different in each:
//   - Frozen: the month was closed. Every figure was READ from the frozen row and none was
//     recomputed; ClosedAt is when; FirstChargeableMonth is not valid (a frozen row keeps the
//     decision, Free, not the rule); AfterSignup and HasEnded are true.
//   - !Frozen && AfterSignup: a live preview -- the tenant's own PreviewBillingPeriod
//     arithmetic over today's roster and price. Currency is nil (a live month has no frozen
//     currency: the caller's default applies); HasEnded says whether the month is over, so
//     !Frozen && *HasEnded is a month that ended and was not closed.
//   - !AfterSignup: before the business signed up. EVERY figure is nil or not valid -- never
//     a zero invoice (CLAUDE.md §4.6, the money form).
//
// UnstampedEmployees is the count of the tenant's employee rows whose status disagrees with
// their lifecycle stamps; when it is above zero EmployeeCount is a floor (migration 00016 says
// why). No employee is named or listed: the read returns counts only.
type TenantBillingMonth struct {
	Month                pgtype.Date
	AfterSignup          bool
	Frozen               bool
	From, To             *time.Time
	Zone                 *string
	Plan                 *string
	FirstChargeableMonth pgtype.Date
	Free                 *bool
	EmployeeCount        *int32
	UnstampedEmployees   *int32
	UnitPrice            pgtype.Numeric
	Currency             *string
	AmountDue            pgtype.Numeric
	ClosedAt             *time.Time
	HasEnded             *bool
}

// tenantBillingParams is the read's parameter object as op_begin_read takes it: exactly these
// keys (00032). The database rebuilds the object it hashes from the typed values, so this
// spelling does not bind the ticket.
type tenantBillingParams struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	PageNumber int32     `json:"page_number"`
}

// TenantBilling is the two-phase read of one tenant's billing months: op_begin_read writes the
// read's 'read' row (target_scope 'tenant_billing', the tenant named, the page) and a ticket
// bound to the session, the tenant and the page; op_read_tenant_billing consumes it and
// returns the page. An id that names no tenant is ErrNoSuchTenant -- after the 'read' row
// naming it has committed. A dead session is ErrOperatorRefused, and so is a pgx.Tx (the two
// phases are two transactions only on a pool, as for TenantList); a page outside
// 1..MaxTenantBillingPage is a database error carrying 22023. Phase two runs in a transaction
// of its own under TenantBillingReadTimeout (above): a read past it is a database error
// carrying 57014, its ticket left unconsumed. A connection that cannot open that transaction
// is refused before phase one (errBillingNeedsATransaction).
func TenantBilling(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, page int32) (TenantBillingTimeline, error) {
	tc, ok := c.(operatorTxConn)
	if !ok {
		return TenantBillingTimeline{}, errBillingNeedsATransaction
	}
	params, err := json.Marshal(tenantBillingParams{TenantID: tenantID, PageNumber: page})
	if err != nil {
		return TenantBillingTimeline{}, fmt.Errorf("db: tenant billing: encode the parameters: %w", err)
	}
	t, err := beginOperatorRead(ctx, tc, sessionHash, tenantBillingReadKind, params)
	if err != nil {
		return TenantBillingTimeline{}, err
	}
	return readTenantBilling(ctx, tc, sessionHash, t, tenantID, page)
}

// errBillingOfAnotherTenant is readTenantBilling's refusal of a row that names another tenant
// than the one asked for. The statement cannot produce one (`t.id = p_tenant_id`); this is the
// Go side's copy of that filter, so a regression in the SQL is an error here rather than
// another tenant's invoice on the screen.
var errBillingOfAnotherTenant = errors.New("db: read tenant billing: a row names another tenant")

// readTenantBilling is op_read_tenant_billing: consume the ticket (bound to the session, the
// kind, the tenant id and the page), then the page -- zero rows for an unknown id, otherwise
// one row per month, every row carrying the tenant. It runs in a transaction of its own
// (Begin: on a pool a connection's transaction, on a pgx.Tx a savepoint) whose first
// statement is tenantBillingStatementTimeoutSQL; the transaction is committed once the rows
// are read -- an unknown id included, so its ticket is consumed as on any read -- and rolled
// back on every error.
func readTenantBilling(ctx context.Context, c operatorTxConn, sessionHash string, t readTicket, tenantID uuid.UUID, page int32) (TenantBillingTimeline, error) {
	tx, err := c.Begin(ctx)
	if err != nil {
		return TenantBillingTimeline{}, operatorErr("read tenant billing", err)
	}
	tl, err := scanTenantBilling(ctx, tx, sessionHash, t, tenantID, page)
	if err != nil && !errors.Is(err, ErrNoSuchTenant) {
		// The read's own error is the answer; a failed rollback only adds that the connection
		// is broken, which the pool discards.
		if rerr := tx.Rollback(ctx); rerr != nil && !errors.Is(rerr, pgx.ErrTxClosed) {
			return TenantBillingTimeline{}, fmt.Errorf("%w (and the rollback: %w)", err, operatorErr("read tenant billing", rerr))
		}
		return TenantBillingTimeline{}, err
	}
	if cerr := tx.Commit(ctx); cerr != nil {
		return TenantBillingTimeline{}, operatorErr("read tenant billing", cerr)
	}
	return tl, err
}

// scanTenantBilling is phase two's two statements on the read's own transaction: the time
// bound, then the read and its scan.
func scanTenantBilling(ctx context.Context, tx pgx.Tx, sessionHash string, t readTicket, tenantID uuid.UUID, page int32) (TenantBillingTimeline, error) {
	if _, err := tx.Exec(ctx, tenantBillingStatementTimeoutSQL); err != nil {
		return TenantBillingTimeline{}, operatorErr("read tenant billing", err)
	}
	rows, err := tx.Query(ctx, readTenantBillingSQL, sessionHash, t.reveal(), tenantID, page)
	if err != nil {
		return TenantBillingTimeline{}, operatorErr("read tenant billing", err)
	}
	defer rows.Close()
	tl := TenantBillingTimeline{Page: page}
	for rows.Next() {
		var (
			id   uuid.UUID
			name string
			m    TenantBillingMonth
		)
		if err := rows.Scan(&id, &name, &m.Month, &m.AfterSignup, &m.Frozen, &m.From, &m.To, &m.Zone,
			&m.Plan, &m.FirstChargeableMonth, &m.Free, &m.EmployeeCount, &m.UnstampedEmployees,
			&m.UnitPrice, &m.Currency, &m.AmountDue, &m.ClosedAt, &m.HasEnded); err != nil {
			return TenantBillingTimeline{}, operatorErr("read tenant billing", err)
		}
		if id != tenantID {
			return TenantBillingTimeline{}, errBillingOfAnotherTenant
		}
		tl.TenantID, tl.TenantName = id, name
		tl.Months = append(tl.Months, m)
	}
	if err := rows.Err(); err != nil {
		return TenantBillingTimeline{}, operatorErr("read tenant billing", err)
	}
	if len(tl.Months) == 0 {
		return TenantBillingTimeline{}, ErrNoSuchTenant
	}
	return tl, nil
}

// ------------------------------------------------------------------ OP-16 --
//
// One tenant's VAT number and verdict on the operator's surface, and the operator's record of
// a VIES re-check (migration 00034; ADR 0021 §2 v, §3.2, §3.3, §3.4 -- K6 and B14; CLAUDE.md
// §4.5, §4.6). A two-phase read in TenantPlaques' shape, and the FIRST operator write that
// changes a tenant: RecordTenantVATCheck writes the tenant's verdict, a row in that tenant's
// audit_log and a row in the operator's log in ONE call. The screen, the VIES call and
// *OperatorDB's methods are OP-16 phase B.
//
// 🔴 A VERDICT, NEVER AN OUTAGE. The write takes a bool: there is no way to send "VIES did not
// answer" through it, and the database refuses a NULL verdict as well (22023, nothing written --
// 00034's second copy of the rule). What to do on an outage is the caller's: nothing.
//
// The VAT number travels as a plain string (it is a public register's key, not a credential),
// and it stays out of the process log all the same -- the orchestrator's K16-4: no function here
// logs, and 00034 puts it in no message, LOG line or audit detail.

// tenantVATReadKind is 00034's read kind -- a member of operator_read_tickets_kind_check.
const tenantVATReadKind = "tenant_vat"

// OperatorAuditTenantVATChecked (00034, CHECK order: after the owner kinds) is the operator's
// row of every accepted RecordTenantVATCheck call -- the session, the operator, the tenant, and
// nothing else (operator_audit_log_tenant_write_shape). Whether a verdict CHANGED is the
// tenant's own audit_log row ('tenant.vat_rechecked'), which the call writes only when the
// tenant and its number matched.
const OperatorAuditTenantVATChecked OperatorAuditKind = "tenant_vat_checked"

// The two kinds of migration 00039 (M11 API-1, K-22; CHECK order: after tenant_vat_checked):
// the operator's row of every accepted op_enable_tenant_api / op_disable_tenant_api call -- the
// session, the operator, the tenant and nothing else (operator_audit_log_tenant_write_shape).
// The tenant's own audit_log row ('tenant.api_enabled' / 'tenant.api_disabled') is the one
// that says the tenant was changed; it is written only for a tenant that exists. Since M11
// API-13a the operator's tenant overview calls the two functions (EnableTenantAPI and
// DisableTenantAPI below; *OperatorDB delegates to each as internal/handler/operator's
// TenantStore) and reads their effect back through TenantDetail (00057).
const (
	OperatorAuditTenantAPIEnabled  OperatorAuditKind = "tenant_api_enabled"
	OperatorAuditTenantAPIDisabled OperatorAuditKind = "tenant_api_disabled"
)

// The two writes of K-22 (migration 00039, 00042's enable). Mirrored in db/queries/operator.sql.
const (
	enableTenantAPISQL  = `SELECT public.op_enable_tenant_api($1, $2, $3)`
	disableTenantAPISQL = `SELECT public.op_disable_tenant_api($1, $2)`
)

// APICodePattern is op_enable_tenant_api's rule for a code -- and 00038's CHECK on tenants.api_code
// -- ^[A-Z][A-Z0-9]{1,15}$: a capital letter, then 1 to 15 capitals or digits. A code outside it is
// refused with 22023 before anything is read. The operator screen checks the same rule at its
// boundary (TestOperatorAPI_TheCodeRuleIsTheDatabases).
const APICodePattern = `^[A-Z][A-Z0-9]{1,15}$`

// EnableTenantAPI is op_enable_tenant_api: the tenant's API opens (api_enabled_at keeps its first
// opening instant, or takes the wall clock) and its code becomes code -- when the tenant exists and,
// in a holding, no live peer (or one within its 60-second exit window) carries the code -- with the
// tenant's 'tenant.api_enabled' audit row; and, whatever it found, the operator's
// 'tenant_api_enabled' row. nil does NOT say the API was opened (ADR 0021 §2 v 7): read it back
// with TenantDetail. A code outside APICodePattern is a database error carrying SQLSTATE 22023 and
// nothing is written; a dead session is ErrOperatorRefused.
func EnableTenantAPI(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, code string) error {
	_, err := c.Exec(ctx, enableTenantAPISQL, sessionHash, tenantID, code)
	return operatorErr("enable tenant api", err)
}

// DisableTenantAPI is op_disable_tenant_api: the tenant's API closes (api_enabled_at becomes NULL,
// the code is kept), with the tenant's 'tenant.api_disabled' row when the tenant exists and the
// operator's 'tenant_api_disabled' row on every accepted call. nil does not say it closed anything.
func DisableTenantAPI(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID) error {
	_, err := c.Exec(ctx, disableTenantAPISQL, sessionHash, tenantID)
	return operatorErr("disable tenant api", err)
}

// The two statements; phase one of the read is beginOperatorReadSQL. Mirrored in
// db/queries/operator.sql.
const (
	readTenantVATSQL = `SELECT tenant_id, tenant_name, vat_number, vat_verified, vat_checked_at
FROM public.op_read_tenant_vat($1, $2, $3)`

	recordTenantVATCheckSQL = `SELECT public.op_record_vat_check($1, $2, $3, $4)`
)

// TenantVATStatus is op_read_tenant_vat's row: the tenant -- its name for the header of the
// screen (ADR 0020 §9) --, its VAT number, and the verdict on it in 00017's four states:
// CheckedAt nil (never asked); CheckedAt set and Verified nil (asked, no answer -- written only
// by sign-up, never by RecordTenantVATCheck); Verified true (VIES confirmed the number); Verified
// false (VIES answered: not a valid number). Nothing else of the tenant.
type TenantVATStatus struct {
	TenantID   uuid.UUID
	TenantName string
	Number     string
	Verified   *bool
	CheckedAt  *time.Time
}

// TenantVAT is the two-phase read of one tenant's VAT number and verdict: op_begin_read writes
// the read's 'read' row (target_scope 'tenant_vat', the tenant named, no page, detail {}) and a
// ticket bound to the session and the tenant; op_read_tenant_vat consumes it and returns the
// row. An id that names no tenant is ErrNoSuchTenant -- after the 'read' row naming it has
// committed. A dead session is ErrOperatorRefused, and so is a pgx.Tx (the two phases are two
// transactions only on a pool, as for TenantList).
func TenantVAT(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID) (TenantVATStatus, error) {
	// The parameter object is the overview's, {tenant_id}: 00034 gives the kind 00029's
	// tenant_detail branch, and the KIND is what tells the three reads' tickets apart.
	params, err := json.Marshal(tenantDetailParams{TenantID: tenantID})
	if err != nil {
		return TenantVATStatus{}, fmt.Errorf("db: tenant vat: encode the parameters: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, tenantVATReadKind, params)
	if err != nil {
		return TenantVATStatus{}, err
	}
	return readTenantVAT(ctx, c, sessionHash, t, tenantID)
}

// errVATOfAnotherTenant is readTenantVAT's refusal of a row that names another tenant than the
// one asked for. The statement cannot produce one (`t.id = p_tenant_id`); this is the Go side's
// copy of that filter, so a regression in the SQL is an error here rather than another tenant's
// number on the screen.
var errVATOfAnotherTenant = errors.New("db: read tenant vat: a row names another tenant")

// readTenantVAT is op_read_tenant_vat: consume the ticket (bound to the session, the kind and
// the tenant id), then the row -- or none for an unknown id.
func readTenantVAT(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, tenantID uuid.UUID) (TenantVATStatus, error) {
	var s TenantVATStatus
	err := c.QueryRow(ctx, readTenantVATSQL, sessionHash, t.reveal(), tenantID).Scan(
		&s.TenantID, &s.TenantName, &s.Number, &s.Verified, &s.CheckedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TenantVATStatus{}, ErrNoSuchTenant
	}
	if err != nil {
		return TenantVATStatus{}, operatorErr("read tenant vat", err)
	}
	if s.TenantID != tenantID {
		return TenantVATStatus{}, errVATOfAnotherTenant
	}
	return s, nil
}

// RecordTenantVATCheck is op_record_vat_check: the operator records VIES's verdict on number
// for one tenant -- valid true or false; there is no third value. In one call the database
//   - sets the tenant's verdict and its time (the wall clock) -- but only if the tenant exists
//     AND its number is still number, the one the operator read and sent to VIES;
//   - when it did, writes the tenant's own audit_log row: 'tenant.vat_rechecked', the operator
//     as actor, the verdict before and after with their times (UTC), no number;
//   - writes the operator's 'tenant_vat_checked' row naming the tenant, whatever it found.
//
// The call is BOUND TO A COMMITTED READ: unless this session read this tenant through TenantVAT
// (its first phase committed before this call's transaction), it is refused with SQLSTATE 22023
// and touches nothing -- OP-16 B's flow (TenantVAT, VIES outside the database, then this call)
// meets the binding by construction.
//
// The answer does not say which of those happened (ADR 0021 §2 v 7): nil for every tenant state,
// a mismatched number and an unknown tenant alike; a dead session is ErrOperatorRefused; any
// other failure is a database error carrying its SQLSTATE and nothing else. One exception is
// counted (ADR 0021's OP-16 note, LV3): while another transaction holds an existing tenant's row
// the call waits, whatever the number, and a lock_timeout on c turns the wait into 55P03. To see
// the result, read it (TenantVAT).
func RecordTenantVATCheck(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, number string, valid bool) error {
	_, err := c.Exec(ctx, recordTenantVATCheckSQL, sessionHash, tenantID, number, valid)
	return operatorErr("record tenant vat check", err)
}

// --------------------------------------------------------------- M11 API-1a --
//
// Holdings on the operator's surface (migration 00042; ADR 0027 §1, ADR 0021 §2 v): the three
// writers of a holding's membership -- op_create_holding, op_add_holding_member,
// op_remove_holding_member -- and their one read, op_read_holdings. Free functions over an
// OperatorConn in the shape of the sections above; *OperatorDB delegates to each, as
// internal/handler/operator's HoldingStore (the /operator/holdings screen's interface).
//
// 🔴 THE WRITES SAY NOTHING ABOUT WHAT THEY FOUND (ADR 0021 §2 v 7, B14). AddHoldingMember
// answers nil when it added the tenant AND when the database refused it -- an unknown holding
// or tenant, a membership the tenant still has (live, or ended less than 60 seconds ago), a
// timezone that is not the holding's (K-36), an API code a member already carries --, and
// RemoveHoldingMember answers nil whether there was a live membership to end or not. Each call
// leaves the operator's row either way, and the tenants' rows only when something changed.
// What happened is read back with Holdings, a two-phase audited read.

// holdingsReadKind is 00042's read kind -- a member of operator_read_tickets_kind_check. Its
// parameter object is the paged lists' {page_number, page_size} (legalVersionsParams' shape).
const holdingsReadKind = "holdings"

// The three kinds of migration 00042 (CHECK order: after tenant_api_disabled): the operator's
// row of every accepted call of the three writers. Each names the holding in its detail
// ({"holding_id": "<uuid>"}) and nothing else; the two membership kinds name their tenant, and
// holding_created names none (operator_audit_log_holding_write_shape). The tenants' own rows --
// 'tenant.holding_joined' / 'tenant.holding_member_joined' / 'tenant.holding_left' /
// 'tenant.holding_member_left' -- are the ones that say a membership changed.
const (
	OperatorAuditHoldingCreated       OperatorAuditKind = "holding_created"
	OperatorAuditHoldingMemberAdded   OperatorAuditKind = "holding_member_added"
	OperatorAuditHoldingMemberRemoved OperatorAuditKind = "holding_member_removed"
)

// The four statements; phase one of the read is beginOperatorReadSQL. Mirrored in
// db/queries/operator.sql.
const (
	createHoldingSQL       = `SELECT public.op_create_holding($1, $2)`
	addHoldingMemberSQL    = `SELECT public.op_add_holding_member($1, $2, $3)`
	removeHoldingMemberSQL = `SELECT public.op_remove_holding_member($1, $2, $3)`
	readHoldingsSQL        = `SELECT holding_id, holding_name, holding_created_at, member_tenant_id, member_name,
       member_timezone, member_api_code, joined_at, left_at
FROM public.op_read_holdings($1, $2, $3, $4)`
)

// The holdings page: HoldingsPerPage rows (one per membership, and one per holding without
// any), pages from 1. op_begin_read refuses a page size outside 1..200 with 22023 and
// op_read_holdings bounds it in its body as well.
const HoldingsPerPage = 200

// MaxHoldingNameRunes is holdings_name_shape's length bound (00041): a name is trimmed, 1 to
// 120 characters, with no control character -- op_create_holding refuses any other with 22023
// before it writes.
const MaxHoldingNameRunes = 120

// HoldingRow is one row of op_read_holdings -- a fixed column list (ADR 0021 §2 ii). The
// member columns are all nil for a holding that has never had a member; otherwise they are one
// membership, live (LeftAt nil) or ended. Of the member tenant only what explains a membership
// the operator expected and does not see: its name, its timezone (K-36) and its API code (the
// code rule) -- nothing else of the tenant.
type HoldingRow struct {
	HoldingID        uuid.UUID
	HoldingName      string
	HoldingCreatedAt time.Time
	MemberTenantID   *uuid.UUID
	MemberName       *string
	MemberTimezone   *string
	MemberAPICode    *string
	JoinedAt         *time.Time
	LeftAt           *time.Time
}

// Holdings is the two-phase read of ADR 0021 §2 v for the holdings and their memberships:
// op_begin_read writes the read's 'read' row (target_scope 'holdings', the page, no tenant,
// detail {}) and a ticket bound to the session and the page; op_read_holdings consumes it and
// returns the page, newest holding first, a holding's live memberships before its ended ones.
// page counts from 1. A dead session is ErrOperatorRefused, and so is a pgx.Tx (the two phases
// are two transactions only on a pool, as for TenantList).
func Holdings(ctx context.Context, c OperatorConn, sessionHash string, page int32) ([]HoldingRow, error) {
	params, err := json.Marshal(legalVersionsParams{PageNumber: page, PageSize: HoldingsPerPage})
	if err != nil {
		return nil, fmt.Errorf("db: holdings: encode the page: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, holdingsReadKind, params)
	if err != nil {
		return nil, err
	}
	return readHoldings(ctx, c, sessionHash, t, page)
}

// readHoldings is op_read_holdings: consume the ticket (bound to the session, the kind and the
// page), then the page.
func readHoldings(ctx context.Context, c OperatorConn, sessionHash string, t readTicket, page int32) ([]HoldingRow, error) {
	rows, err := c.Query(ctx, readHoldingsSQL, sessionHash, t.reveal(), page, int32(HoldingsPerPage))
	if err != nil {
		return nil, operatorErr("read holdings", err)
	}
	defer rows.Close()
	var out []HoldingRow
	for rows.Next() {
		var r HoldingRow
		if err := rows.Scan(&r.HoldingID, &r.HoldingName, &r.HoldingCreatedAt, &r.MemberTenantID, &r.MemberName,
			&r.MemberTimezone, &r.MemberAPICode, &r.JoinedAt, &r.LeftAt); err != nil {
			return nil, operatorErr("read holdings", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read holdings", err)
	}
	return out, nil
}

// CreateHolding is op_create_holding: an empty holding named name, and the operator's
// 'holding_created' row naming it, in one statement. The answer is the new holding's id. A
// name outside holdings_name_shape is a database error carrying SQLSTATE 22023 and nothing is
// written; a dead session is ErrOperatorRefused.
func CreateHolding(ctx context.Context, c OperatorConn, sessionHash, name string) (uuid.UUID, error) {
	var id uuid.UUID
	if err := c.QueryRow(ctx, createHoldingSQL, sessionHash, name).Scan(&id); err != nil {
		return uuid.Nil, operatorErr("create holding", err)
	}
	return id, nil
}

// AddHoldingMember is op_add_holding_member: the tenant joins the holding -- when the database
// finds every rule met -- with the tenants' rows (the joining tenant's and every other live
// member's) and, whatever it found, the operator's row. nil does NOT say the tenant was added
// (the section's comment); read it back with Holdings. A dead session is ErrOperatorRefused;
// any other failure is a database error carrying its SQLSTATE and nothing else.
func AddHoldingMember(ctx context.Context, c OperatorConn, sessionHash string, holdingID, tenantID uuid.UUID) error {
	_, err := c.Exec(ctx, addHoldingMemberSQL, sessionHash, holdingID, tenantID)
	return operatorErr("add holding member", err)
}

// RemoveHoldingMember is op_remove_holding_member: the tenant's live membership of the holding
// ends now, by the database's clock -- when there is one -- with the tenants' rows (the leaving
// tenant's and every remaining member's) and, whatever it found, the operator's row. For 60
// seconds after it ends, a tap that was already under way may still land on either side (ADR
// 0027 §6); the tenant cannot rejoin any holding until they are over. nil does not say a
// membership ended; read it back with Holdings.
func RemoveHoldingMember(ctx context.Context, c OperatorConn, sessionHash string, holdingID, tenantID uuid.UUID) error {
	_, err := c.Exec(ctx, removeHoldingMemberSQL, sessionHash, holdingID, tenantID)
	return operatorErr("remove holding member", err)
}

// ------------------------------------------------------------------ OP-15 --
//
// Suspending a tenant and lifting the suspension (migration 00063; ADR 0025 §1-§2, ADR 0021 §2 v
// 7, §3). Two one-statement writes in RecordTenantVATCheck's shape -- free functions over an
// OperatorConn, one Exec each, so each is the caller's ONE statement and its three writes (the
// tenant's two columns, the tenant's own audit_log row, the operator's row) commit together or
// not at all. The screen and *OperatorDB's methods are OP-15 phase C; the panel's gate that READS
// the suspension is phase B.
//
// 🔴 NOTHING HERE TELLS WHAT THE TENANT HELD. Both return nil for a suspended tenant, one that
// is not, and an id that names no tenant alike (ADR 0021 §2 v 7; B14): there is no "already
// suspended". The result is read back through TenantDetail (the overview's two columns) -- the
// PRG the operator screen follows. A dead session is ErrOperatorRefused; any other failure is a
// database error carrying its SQLSTATE and nothing else. One exception is counted (ADR 0025
// limit 5): while another transaction holds an existing tenant's row the call waits, and a
// lock_timeout on c turns the wait into 55P03.

// The operator's two kinds (00063, CHECK order: after holding_member_removed). Each is written on
// EVERY accepted call -- whether the tenant exists and whatever it held -- naming the session, the
// operator and the tenant and nothing else (operator_audit_log_tenant_write_shape). What changed
// is the tenant's own audit_log row ('tenant.suspended' / 'tenant.reinstated'), which a call
// writes only for a tenant that exists.
const (
	OperatorAuditTenantSuspended  OperatorAuditKind = "tenant_suspended"
	OperatorAuditTenantReinstated OperatorAuditKind = "tenant_reinstated"
)

// SuspensionReason is a suspension's code: the CLOSED set of tenants_suspension_reason_check
// (00063; ADR 0025 §1, the orchestrator's K15-1). No free text: the tenant reads the reason's
// sentence and its code enters the tenant's append-only audit_log. The set has five copies -- the
// CHECK, op_suspend_tenant's refusal, SuspensionReasons below, the panel's sentences (phase B)
// and the operator's labels (phase C) -- held equal by
// TestOperator00063_TheReasonSetIsOneSetInEveryCopy (each phase adds its copy there).
type SuspensionReason string

// The reasons, in the CHECK's order.
const (
	SuspensionNonPayment      SuspensionReason = "non_payment"
	SuspensionTermsBreach     SuspensionReason = "terms_breach"
	SuspensionSecurityHold    SuspensionReason = "security_hold"
	SuspensionCustomerRequest SuspensionReason = "customer_request"
)

// suspensionReasons is the closed set, one array; SuspensionReasons hands out copies.
var suspensionReasons = [...]SuspensionReason{
	SuspensionNonPayment, SuspensionTermsBreach, SuspensionSecurityHold, SuspensionCustomerRequest,
}

// SuspensionReasons returns the closed set of reasons, in the CHECK's order -- a fresh slice the
// caller may keep.
func SuspensionReasons() []SuspensionReason {
	out := make([]SuspensionReason, len(suspensionReasons))
	copy(out, suspensionReasons[:])
	return out
}

// Known reports whether r is a member of the closed set. The comparison is exact -- no case
// folding, no trimming: the CHECK holds the codes in lower case and anything else is not one.
func (r SuspensionReason) Known() bool {
	for _, m := range suspensionReasons {
		if r == m {
			return true
		}
	}
	return false
}

// ErrSuspensionReasonRefused is SuspendTenant's answer for a reason outside the closed set. It
// is decided here, without a round trip (the database refuses it too, with 22023 and no write)
// -- the value has no business in a statement. Nothing is written.
var ErrSuspensionReasonRefused = errors.New("db: suspension reason refused")

// The two statements. Mirrored in db/queries/operator.sql.
const (
	suspendTenantSQL = `SELECT public.op_suspend_tenant($1, $2, $3)`

	reinstateTenantSQL = `SELECT public.op_reinstate_tenant($1, $2)`
)

// SuspendTenant is op_suspend_tenant: the operator suspends one tenant for reason. In one call
// the database
//   - for a tenant that exists, after locking its row: sets suspended_at -- KEEPING the time of a
//     suspension already in force (the first suspension's wall clock) -- and the reason (replaced),
//     and writes the tenant's own audit_log row: 'tenant.suspended', the operator as actor,
//     {"actor_kind": "operator", "reason": <code>}, `at` the call's one wall-clock read;
//   - on every accepted call: the operator's 'tenant_suspended' row naming the tenant.
//
// A reason outside the closed set is ErrSuspensionReasonRefused, before a round trip.
func SuspendTenant(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, reason SuspensionReason) error {
	if !reason.Known() {
		return ErrSuspensionReasonRefused
	}
	_, err := c.Exec(ctx, suspendTenantSQL, sessionHash, tenantID, string(reason))
	return operatorErr("suspend tenant", err)
}

// ReinstateTenant is op_reinstate_tenant: the operator lifts one tenant's suspension. For a tenant
// that exists the call clears both columns and writes the tenant's 'tenant.reinstated' row
// ({"actor_kind": "operator"}) -- whether or not it was suspended (the row says the action was
// applied); on every accepted call the operator's 'tenant_reinstated' row.
func ReinstateTenant(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID) error {
	_, err := c.Exec(ctx, reinstateTenantSQL, sessionHash, tenantID)
	return operatorErr("reinstate tenant", err)
}

// ----------------------------------------------------------------- M17-42 --
//
// The connected business's two operator-set facts (migration 00166; ADR 0054, ADR 0021 §2 v 7):
// tenants.rms_connected_at (the business takes its units and employment fields from its RMS) and
// tenants.feed_corrections_from (the versioned void feed is open). Two one-statement writes in
// SuspendTenant's shape; the tenants CHECK tenants_feed_corrections_need_rms keeps the feed shut on
// a business that is not connected, for every writer.
//
// 🔴 NOTHING HERE TELLS WHAT THE TENANT HELD. Both return nil for a business that is connected,
// one that is not, and an id that names no business alike. The two rules the writes obey -- the
// feed opens only on a connected business, the connection clears only while the feed is closed --
// are a write that does not happen, not an error: the result is read back through TenantDetail
// (RMSConnectedAt, FeedCorrectionsFrom). A dead session is ErrOperatorRefused; any other failure is
// a database error carrying its SQLSTATE and nothing else.

// The operator's four kinds (00166, CHECK order: after oauth_client_disabled). Each is written on
// EVERY accepted call -- whether the business exists and whatever it held -- naming the session, the
// operator and the business and nothing else (operator_audit_log_rms_shape). What changed is the
// business's own audit_log row ('tenant.rms_connected_set', 'tenant.rms_connected_cleared',
// 'tenant.feed_corrections_opened', 'tenant.feed_corrections_closed'), written only when the
// business's row was written.
const (
	OperatorAuditRMSConnectedSet       OperatorAuditKind = "rms_connected_set"
	OperatorAuditRMSConnectedCleared   OperatorAuditKind = "rms_connected_cleared"
	OperatorAuditFeedCorrectionsOpened OperatorAuditKind = "feed_corrections_opened"
	OperatorAuditFeedCorrectionsClosed OperatorAuditKind = "feed_corrections_closed"
)

// The two statements. Mirrored in db/queries/operator.sql.
const (
	setRMSConnectedSQL = `SELECT public.op_set_rms_connected($1, $2, $3)`

	setFeedCorrectionsSQL = `SELECT public.op_set_feed_corrections($1, $2, $3)`
)

// SetRMSConnected is op_set_rms_connected: on marks the business connected to its RMS (keeping the
// first instant of a mark already set), off clears the mark -- but only while the business's
// correction feed is closed. Whenever the business's row is written, its own audit_log row too
// ({"actor_kind": "operator"}); on every accepted call the operator's 'rms_connected_set' /
// 'rms_connected_cleared' row.
func SetRMSConnected(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, on bool) error {
	_, err := c.Exec(ctx, setRMSConnectedSQL, sessionHash, tenantID, on)
	return operatorErr("set rms connected", err)
}

// SetFeedCorrections is op_set_feed_corrections: on opens the business's versioned void feed -- but
// only on a business marked connected; an open feed keeps its instant, a closed one takes the call's
// (re-opening moves the instant) -- and off closes it. The business's own audit_log row whenever its
// row is written; on every accepted call the operator's 'feed_corrections_opened' /
// 'feed_corrections_closed' row.
func SetFeedCorrections(ctx context.Context, c OperatorConn, sessionHash string, tenantID uuid.UUID, on bool) error {
	_, err := c.Exec(ctx, setFeedCorrectionsSQL, sessionHash, tenantID, on)
	return operatorErr("set feed corrections", err)
}

// readTicket is op_begin_read's answer: the RAW read ticket, which CLAUDE.md §7 and ADR
// 0021 §3.5 put on the never-log list (raw or hashed). The type is unexported and no
// exported function takes or returns it -- LegalVersions, TenantList, TenantDetail,
// TenantPlaques, OperatorAudit, TenantBilling and TenantVAT each hand it from their phase one to their phase two --
// and it is the SealedSecret pattern all the same: the five redacting methods, and the
// value behind a *string (SealedSecret's comment says why a *string and not a byte slice).
// Through fmt's verbs, slog and encoding/json it prints the placeholder
// (TestReadTicket_PrintsOnlyThePlaceholder's matrix).
type readTicket struct{ v *string }

const ticketRedacted = "db.readTicket(redacted)"

var (
	_ fmt.Formatter          = readTicket{}
	_ fmt.Stringer           = readTicket{}
	_ fmt.GoStringer         = readTicket{}
	_ slog.LogValuer         = readTicket{}
	_ encoding.TextMarshaler = readTicket{}
)

// reveal is the one reader: the raw ticket for op_read_*, or "" for the zero value
// (which no ticket hash matches -- the fail-closed direction).
func (t readTicket) reveal() string {
	if t.v == nil {
		return ""
	}
	return *t.v
}

func (readTicket) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(ticketRedacted)) }
func (readTicket) String() string               { return ticketRedacted }
func (readTicket) GoString() string             { return ticketRedacted }
func (readTicket) LogValue() slog.Value         { return slog.StringValue(ticketRedacted) }
func (readTicket) MarshalText() ([]byte, error) { return []byte(ticketRedacted), nil }

// operatorErr is rule (c): a PostgreSQL error leaves this file as ITS SQLSTATE ONLY.
// 28000 becomes ErrOperatorRefused; any other SQLSTATE becomes a fresh error naming
// the call and the code -- NOT wrapping the *pgconn.PgError, whose Detail, Where and
// ConstraintName are exactly what 00026 took pains to keep off the wire. Errors that
// are not PostgreSQL's (a cancelled context, a broken connection) carry no row value
// and are wrapped so errors.Is(context.Canceled) still works -- through quietErr, because a
// connection the pool has to open after it started fails as pgconn's ConnectError, whose
// text names the role, the database and the address (backlog T208, classerr.go).
func operatorErr(what string, err error) error {
	if err == nil {
		return nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.Code == "28000" {
			return ErrOperatorRefused
		}
		return fmt.Errorf("db: %s: database error (SQLSTATE %s)", what, pg.Code)
	}
	return fmt.Errorf("db: %s: %w", what, quietErr(err))
}

// SealedSecret is platform_admins.totp_secret_sealed in transit: the AES-256-GCM
// envelope of an operator's TOTP secret (internal/sun.Seal, AAD = the account id).
// It is PasswordHash's pattern -- the five redacting methods plus the bytes behind a
// *string -- because the envelope is on ADR 0020 §5's never-log list: useless
// without TAPPA_OPERATOR_TOTP_KEK, and a RCE that has the process has the KEK too
// (ADR 0020 risk 3), so a logged envelope is one step from a logged secret.
//
// WHY *string AND NOT *[]byte (OP-6 verification, 7th round, the 6th auditor
// measured): fmt reaches no method of a value held in a caller's UNEXPORTED field and
// prints it by reflection; for a verb a pointer does not take (%s %q %e %f %t %c %U)
// fmt's badVerb opens the pointer ONCE and a *[]byte opens to the bytes -- the
// envelope printed. A *string is not opened (fmt opens a pointer to an array, a slice,
// a struct or a map only), so it prints an address. The first version held *[]byte.
//
// The placeholder differs from PasswordHash's so the two cannot vouch for each other
// in a leak test that greps for one of them.
type SealedSecret struct{ v *string }

const envelopeRedacted = "db.SealedSecret(redacted)"

var (
	_ fmt.Formatter          = SealedSecret{}
	_ fmt.Stringer           = SealedSecret{}
	_ fmt.GoStringer         = SealedSecret{}
	_ slog.LogValuer         = SealedSecret{}
	_ encoding.TextMarshaler = SealedSecret{}
)

// NewSealedSecret wraps a COPY of b; the caller's slice is not aliased.
func NewSealedSecret(b []byte) SealedSecret {
	c := string(b)
	return SealedSecret{v: &c}
}

// RevealForOpen returns a copy of the envelope for internal/sun.Open, or nil for the
// zero value (which then fails to open -- the fail-closed direction). The one reader.
func (s SealedSecret) RevealForOpen() []byte {
	if s.v == nil {
		return nil
	}
	return []byte(*s.v)
}

// Format, String, GoString, LogValue, MarshalText: every path that reaches a method
// emits the placeholder (PasswordHash's comments give the path each one covers); the
// paths that reach none print the *string's address (operatorauth's leak test drives
// the matrix).
func (SealedSecret) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(envelopeRedacted)) }
func (SealedSecret) String() string               { return envelopeRedacted }
func (SealedSecret) GoString() string             { return envelopeRedacted }
func (SealedSecret) LogValue() slog.Value         { return slog.StringValue(envelopeRedacted) }
func (SealedSecret) MarshalText() ([]byte, error) { return []byte(envelopeRedacted), nil }

// ------------------------------------------------------------- issue #37 --
//
// The OAuth app registry's operator surface (migration 00107; ADR 0047 §10.1-§10.2, ADR 0021 §2).
// Four one-phase writes in CreateHolding's shape -- free functions over an OperatorConn, one
// statement each, so the change and the operator's row commit together or not at all -- and the
// two-phase read in Holdings' shape. The operator screen is internal/handler/operator's apps.go (ADR 0047 §10.3).
//
// 🔴 THE SECRET NEVER ENTERS THIS PACKAGE. The caller mints it, HMACs it under
// TAPPA_OAUTH_HMAC_KEY and shows it once (ADR 0047 §7.2, §10.2); these functions take the hex hash
// and the hint. Neither the hash nor any argument reaches an error: operatorErr carries the
// SQLSTATE and nothing else.
//
// 🔴 NOTHING HERE TELLS WHAT THE REGISTRY HELD. Rotate, SetRedirects and Disable return nil for an
// app that exists, one that is disabled and an id that names nothing alike (ADR 0021 §2 v 7); the
// result is read back with OAuthClients. A refused argument -- a name, a redirect list, a scope
// set, a hash or a hint the rules refuse -- is a database error carrying SQLSTATE 22023, and
// nothing is written; a dead session is ErrOperatorRefused.

// oauthClientsReadKind is 00107's read kind -- a member of operator_read_tickets_kind_check. Its
// parameter object is the paged lists' {page_number, page_size} (legalVersionsParams' shape).
const oauthClientsReadKind = "oauth_clients"

// The four kinds of migration 00107 (CHECK order: after tenant_reinstated): the operator's row of
// every accepted call of the four registry writers. Each names the app in its detail
// ({"client_id": "<uuid>"}) and nothing else -- no tenant (operator_audit_log_oauth_client_shape).
const (
	OperatorAuditOAuthClientRegistered       OperatorAuditKind = "oauth_client_registered"
	OperatorAuditOAuthClientSecretRotated    OperatorAuditKind = "oauth_client_secret_rotated"
	OperatorAuditOAuthClientRedirectsChanged OperatorAuditKind = "oauth_client_redirects_changed"
	OperatorAuditOAuthClientDisabled         OperatorAuditKind = "oauth_client_disabled"
)

// OperatorAuditOAuthClientScopesChanged is migration 00167's kind (M17-43 S4; CHECK order: after
// oauth_client_disabled): the row of every accepted op_set_oauth_client_scopes call. Its detail is the app's id and
// the allowed set before (null when no live app has the id) and after
// (operator_audit_log_oauth_client_scopes_shape) -- no tenant.
const OperatorAuditOAuthClientScopesChanged OperatorAuditKind = "oauth_client_scopes_changed"

// The five statements; phase one of the read is beginOperatorReadSQL. Mirrored in
// db/queries/operator.sql.
const (
	registerOAuthClientSQL     = `SELECT public.op_register_oauth_client($1, $2, $3, $4, $5, $6)`
	rotateOAuthClientSecretSQL = `SELECT public.op_rotate_oauth_client_secret($1, $2, $3, $4)`
	setOAuthClientRedirectsSQL = `SELECT public.op_set_oauth_client_redirects($1, $2, $3)`
	disableOAuthClientSQL      = `SELECT public.op_disable_oauth_client($1, $2)`
	setOAuthClientScopesSQL    = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`
	readOAuthClientsSQL        = `SELECT client_id, name, redirect_uris, allowed_scopes, secret_hint, secret_rotated_at,
       created_at, created_by, created_by_name, disabled_at
FROM public.op_read_oauth_clients($1, $2, $3, $4)`
)

// OAuthClientsPerPage is the registry page's size; op_begin_read refuses one outside 1..200 and
// op_read_oauth_clients bounds it in its body as well.
const OAuthClientsPerPage = 200

// OAuthClientRow is one row of op_read_oauth_clients -- a fixed column list (ADR 0021 §2 ii). The
// secret's hash is never in it; SecretHint is what the screen shows.
type OAuthClientRow struct {
	ClientID        uuid.UUID
	Name            string
	RedirectURIs    []string
	AllowedScopes   []string
	SecretHint      string
	SecretRotatedAt *time.Time
	CreatedAt       time.Time
	CreatedBy       uuid.UUID
	CreatedByName   *string
	DisabledAt      *time.Time
}

// RegisterOAuthClient is op_register_oauth_client: a new app and the operator's
// 'oauth_client_registered' row naming it, in one statement. The answer is the new app's id (its
// public client_id is "app_" + the id). Scopes are stored sorted and without repeats.
func RegisterOAuthClient(ctx context.Context, c OperatorConn, sessionHash, name string, redirectURIs, scopes []string,
	secretHash, secretHint string) (uuid.UUID, error) {
	var id uuid.UUID
	if err := c.QueryRow(ctx, registerOAuthClientSQL, sessionHash, name, redirectURIs, scopes, secretHash, secretHint).Scan(&id); err != nil {
		return uuid.Nil, operatorErr("register oauth client", err)
	}
	return id, nil
}

// RotateOAuthClientSecret is op_rotate_oauth_client_secret: the app's secret is replaced -- the old
// one is refused from the next request on -- unless the app is disabled; the operator's row on every
// accepted call. Issued tokens are not touched.
func RotateOAuthClientSecret(ctx context.Context, c OperatorConn, sessionHash string, clientID uuid.UUID, secretHash, secretHint string) error {
	_, err := c.Exec(ctx, rotateOAuthClientSecretSQL, sessionHash, clientID, secretHash, secretHint)
	return operatorErr("rotate oauth client secret", err)
}

// SetOAuthClientRedirects is op_set_oauth_client_redirects: the app's whole redirect list is
// replaced unless the app is disabled; the operator's row on every accepted call.
func SetOAuthClientRedirects(ctx context.Context, c OperatorConn, sessionHash string, clientID uuid.UUID, redirectURIs []string) error {
	_, err := c.Exec(ctx, setOAuthClientRedirectsSQL, sessionHash, clientID, redirectURIs)
	return operatorErr("set oauth client redirects", err)
}

// SetOAuthClientScopes is op_set_oauth_client_scopes (00167, M17-43 S4): the app's whole allowed set is replaced
// within the closed set unless the app is disabled; the operator's row, naming the sets before and after, on every
// accepted call. No grant or token is written: a widening reaches only a later consent, a narrowing is refused on
// every old token at once (the token resolver cuts a token's scopes to its app's live set). Granting a scope to an
// app in production is the USER's word, not this function's.
func SetOAuthClientScopes(ctx context.Context, c OperatorConn, sessionHash string, clientID uuid.UUID, scopes []string) error {
	_, err := c.Exec(ctx, setOAuthClientScopesSQL, sessionHash, clientID, scopes)
	return operatorErr("set oauth client scopes", err)
}

// DisableOAuthClient is op_disable_oauth_client: the app is closed for every business, one way;
// the operator's row on every accepted call. No tenant row is written: every grant of the app stops
// resolving through the token resolver's client_disabled_at.
func DisableOAuthClient(ctx context.Context, c OperatorConn, sessionHash string, clientID uuid.UUID) error {
	_, err := c.Exec(ctx, disableOAuthClientSQL, sessionHash, clientID)
	return operatorErr("disable oauth client", err)
}

// OAuthClients is the two-phase read of ADR 0021 §2 v for the registry: op_begin_read writes the
// read's 'read' row (target_scope 'oauth_clients', the page, no tenant, detail {}) and a ticket bound
// to the session and the page; op_read_oauth_clients consumes it and returns the page, newest app
// first. page counts from 1. A dead session is ErrOperatorRefused, and so is a pgx.Tx (the two phases
// are two transactions only on a pool, as for Holdings).
func OAuthClients(ctx context.Context, c OperatorConn, sessionHash string, page int32) ([]OAuthClientRow, error) {
	params, err := json.Marshal(legalVersionsParams{PageNumber: page, PageSize: OAuthClientsPerPage})
	if err != nil {
		return nil, fmt.Errorf("db: oauth clients: encode the page: %w", err)
	}
	t, err := beginOperatorRead(ctx, c, sessionHash, oauthClientsReadKind, params)
	if err != nil {
		return nil, err
	}
	rows, err := c.Query(ctx, readOAuthClientsSQL, sessionHash, t.reveal(), page, int32(OAuthClientsPerPage))
	if err != nil {
		return nil, operatorErr("read oauth clients", err)
	}
	defer rows.Close()
	var out []OAuthClientRow
	for rows.Next() {
		var r OAuthClientRow
		if err := rows.Scan(&r.ClientID, &r.Name, &r.RedirectURIs, &r.AllowedScopes, &r.SecretHint, &r.SecretRotatedAt,
			&r.CreatedAt, &r.CreatedBy, &r.CreatedByName, &r.DisabledAt); err != nil {
			return nil, operatorErr("read oauth clients", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read oauth clients", err)
	}
	return out, nil
}
