package operator_test

// rig_test.go -- the operator surface on the SHIPPED router with a store that needs no
// database. The rig's requests go through httpx.NewRouter with an operator host configured
// (so both halves of the host gate are live), the real operatorauth.Authenticator and
// the real handlers; the Store is the fake part, and it answers the way 00026's
// definers answer (internal/db's ErrNoOperator / ErrOperatorRefused) for the arms these
// tests drive. What the database decides -- replay, the lock, the session
// predicate's clock, the enrollment token -- is op8_db_test.go's, against PostgreSQL.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/legal"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/operatorauth"
	"github.com/atknatk/tappa/internal/sun"
)

const (
	opHost   = "ops.taptime.mt"
	opOrigin = "https://ops.taptime.mt"
	opBase   = "https://taptime.mt"
	// custHost is the customer product's canonical host (TAPPA_BASE_URL's).
	custHost = "taptime.mt"
)

// fakeStore answers operatorauth.Store the way 00026's definers answer,
// operator.LegalStore the way 00027's do (OP-10), operator.TenantStore the way 00029's do
// (OP-11), operator.PlaqueStore the way 00030's does (OP-13), operator.AuditStore the way
// 00031's does (OP-14), operator.BillingStore the way 00032's does (OP-12),
// operator.VATStore the way 00034's do (OP-16), operator.HoldingStore the way 00042's do (M11
// API-1a) and operator.SuspensionStore the way 00063's do (OP-15 C), for the arms these tests
// drive, and COUNTS its calls by method -- "the resolver was
// not called" is a count of zero here.
type fakeStore struct {
	mu       sync.Mutex
	calls    map[string]int
	accounts map[string]db.OperatorAccount // ACTIVE accounts by address (tappa_operator's RLS shows active rows)
	byID     map[uuid.UUID]db.OperatorAccount
	events   []db.OperatorAuthEvent
	live     map[string]db.OperatorSession // session hash -> session
	tokens   map[uuid.UUID]string          // pending account -> its raw link token (unused)
	locked   map[uuid.UUID]bool            // accounts whose op_open_session the "database" refuses as locked
	fail     map[string]error              // method -> the error it returns instead
	// The legal screen's (OP-10): the versions, oldest first, as op_read_legal_versions
	// would list them newest first; the publications op_publish_legal took; the pages
	// LegalVersions was asked for.
	versions  []db.LegalVersion
	published []fakePublication
	pages     []db.LegalVersionsPage
	// beforePublish and afterPublish run inside PublishLegal, at its entry and after the
	// version is recorded -- a test's hook for a client that leaves (OP-10, round 2).
	beforePublish, afterPublish func()
	// afterVersions runs once LegalVersions has built its answer and released the fake's
	// lock -- a test's hook for another operator publishing between the screen's two
	// reads (OP-10, round 3). It may call PublishLegal.
	afterVersions func()
	// The tenant screens' (OP-11): the tenants op_read_tenants lists, in the order it
	// returns them (newest first -- a test puts them in that order); the overviews
	// op_read_tenant_detail returns, by id; the queries and the ids the screens asked for.
	tenants   []db.TenantSummary
	overviews map[uuid.UUID]db.TenantOverview
	queries   []db.TenantListQuery
	details   []uuid.UUID
	// matches, when set, replaces TenantList's matching rule -- a test that needs a full
	// page of results without the term in the tenants' names.
	matches func(term string, x db.TenantSummary) bool
	// The plaque screen's (OP-13): each tenant's inventory by id, and the ids the screen
	// asked for.
	inventories map[uuid.UUID]fakeInventory
	plaqueAsks  []uuid.UUID
	// The audit screen's (OP-14): the log, NEWEST FIRST (a test puts its entries in that
	// order; OperatorAudit puts each accepted view's own 'read' row at the head, as
	// op_begin_read commits it before op_read_audit reads), and the queries the screen asked.
	audit     []db.OperatorAuditEntry
	auditAsks []db.OperatorAuditQuery
	// The billing screen's (OP-12): each tenant's months by id, NEWEST FIRST across every
	// page (a test puts them in that order; page p is months [12(p-1), 12p)), and the asks.
	billing     map[uuid.UUID]fakeBilling
	billingAsks []fakeBillingAsk
	// The VAT screen's (OP-16): each tenant's number and verdict by id, the ids the screen
	// read, the writes it made, and the trace of the VAT flow -- every VAT store call and the
	// VIES call's start and end, in order (vatTrace), with the store calls that ENTERED while
	// VIES was being asked (vatOverlaps; fakeVIES sets asking).
	vats        map[uuid.UUID]fakeVAT
	vatReads    []uuid.UUID
	vatWrites   []fakeVATWrite
	vatTrace    []string
	vatOverlaps []string
	asking      bool
	// beforeVATRead runs inside TenantVAT before it checks its context -- a test's hook for a
	// client that leaves before the read.
	beforeVATRead func()
	// vatReadDeadlines is, for each TenantVAT call in order, how far its context's deadline was
	// once the hook had run (-1 for none).
	vatReadDeadlines []time.Duration
	// The holdings screen's (M11 API-1a): the holdings, NEWEST FIRST (a test puts them in that
	// order; CreateHolding puts a new one at the head), the businesses a membership can name, the
	// pages Holdings was asked for with their contexts' deadlines, the writes the screen made, and
	// the id the next CreateHolding hands out (a new one when Nil).
	holdings         []fakeHolding
	holdingTenants   map[uuid.UUID]fakeHoldingTenant
	holdingReads     []fakeHoldingRead
	holdingWrites    []fakeHoldingWrite
	nextHolding      uuid.UUID
	holdingClockTick int
	// The tenant overview's integration API (M11 API-13a): the peers whose code an enable may not
	// take (a holding's live members, by tenant), and the accepted writes in order.
	apiPeers  map[uuid.UUID][]uuid.UUID
	apiWrites []fakeAPIWrite
	// The RMS marks' (M17-42): the accepted writes in order, and the tick that makes each new
	// instant later than the last (a reopened feed moves its instant).
	rmsWrites []fakeRMSWrite
	rmsTick   int64
	// The suspension's (OP-15 C): every write the fake took past its refusals, in order, and a
	// hook that runs inside either write before it checks its context -- a test's hook for a
	// client that leaves before the write.
	suspensionWrites []fakeSuspensionWrite
	beforeSuspension func()
}

// fakeHolding is one holding as the fake holds it: its memberships in the order they were made.
type fakeHolding struct {
	id        uuid.UUID
	name      string
	createdAt time.Time
	members   []fakeMembership
}

// fakeMembership is one membership: a business, when it joined and -- ended -- when it left.
type fakeMembership struct {
	tenant uuid.UUID
	joined time.Time
	left   *time.Time
}

// fakeHoldingTenant is a business a membership can name: what op_read_holdings returns of it.
type fakeHoldingTenant struct {
	name, timezone string
	apiCode        *string
}

// fakeHoldingRead is one Holdings call the fake answered past its refusals: the page and how far
// its context's deadline was at entry (-1 for none).
type fakeHoldingRead struct {
	page     int32
	deadline time.Duration
}

// fakeHoldingWrite is one holding write the fake took past its refusals: the method, the session
// hash, the name (CreateHolding) or the two ids, and how far its context's deadline was at entry
// (-1 for none). A write on a cancelled context is refused with the context's error first, so a
// recorded write ran on a live one.
type fakeHoldingWrite struct {
	method, hash, name string
	holding, tenant    uuid.UUID
	deadline           time.Duration
}

// fakeHoldingClock is the time of the fake's first holding write; each later one is a minute
// after (the screen prints minutes).
var fakeHoldingClock = time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)

// fakeSuspensionWrite is one SuspendTenant or ReinstateTenant the fake took past its refusals:
// which (suspend or reinstate), the session hash, the tenant, the reason (suspend only) and how
// far its context's deadline was once the hook had run (-1 for none). A write whose context was
// cancelled is refused before it is recorded, as a statement on one does not run.
type fakeSuspensionWrite struct {
	method   string
	hash     string
	tenant   uuid.UUID
	reason   db.SuspensionReason
	deadline time.Duration
}

// fakeSuspensionClock is the time the fake's first suspension is stamped at; each later write a
// minute after (the overview prints minutes).
var fakeSuspensionClock = time.Date(2026, 10, 8, 9, 15, 0, 0, time.UTC)

// fakeVAT is one tenant's VAT record as the fake holds it. asTenant, when set, is the tenant
// id the read reports instead of the one asked for (a store that answers for another tenant).
type fakeVAT struct {
	name      string
	number    string
	verified  *bool
	checkedAt *time.Time
	asTenant  uuid.UUID
}

// fakeVATWrite is one RecordTenantVATCheck the fake took past its refusals: the session hash,
// the tenant, the number and the verdict it was handed, and how far its context's deadline
// was at entry (-1 for none).
type fakeVATWrite struct {
	hash     string
	tenant   uuid.UUID
	number   string
	valid    bool
	deadline time.Duration
}

// fakeVATClock is the time the fake's first recorded verdict is stamped at; each later one is a
// minute after (the screen prints minutes).
var fakeVATClock = time.Date(2026, 10, 7, 14, 3, 0, 0, time.UTC)

// fakeVIES is operator.VATChecker for the rig: it answers answer (the zero value is
// operator.VATAnswerUnknown), records the numbers it was asked about, whether its context was
// cancelled when it answered and how far its deadline was (-1 for none), marks the store's
// trace at its start and end
// (fakeStore.asking between them), holds the call for hold, and runs during while it is asked
// (a test's hook for a client that leaves).
type fakeVIES struct {
	mu        sync.Mutex
	store     *fakeStore
	answer    operator.VATAnswer
	hold      time.Duration
	during    func()
	asked     []string
	cancelled []bool
	deadlines []time.Duration
}

func (v *fakeVIES) CheckVAT(ctx context.Context, number string) operator.VATAnswer {
	v.mu.Lock()
	v.asked = append(v.asked, number)
	ans, hold, during := v.answer, v.hold, v.during
	v.mu.Unlock()
	v.store.mu.Lock()
	v.store.asking = true
	v.store.vatTrace = append(v.store.vatTrace, "vies>")
	v.store.mu.Unlock()
	if during != nil {
		during()
	}
	if hold > 0 {
		time.Sleep(hold)
	}
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	v.mu.Lock()
	v.cancelled = append(v.cancelled, ctx.Err() != nil)
	v.deadlines = append(v.deadlines, left)
	v.mu.Unlock()
	v.store.mu.Lock()
	v.store.asking = false
	v.store.vatTrace = append(v.store.vatTrace, "<vies")
	v.store.mu.Unlock()
	return ans
}

func (v *fakeVIES) askedFor() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.asked...)
}

func (v *fakeVIES) set(a operator.VATAnswer) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answer = a
}

// fakeBilling is one tenant's billing months as the fake holds them. asTenant and asPage,
// when set, are the tenant id and the page the read reports instead of the ones asked for (a
// store that answers for another tenant or another page).
type fakeBilling struct {
	name     string
	months   []db.TenantBillingMonth
	asTenant uuid.UUID
	asPage   int32
}

// fakeBillingAsk is one TenantBilling call the fake answered past its refusals.
type fakeBillingAsk struct {
	tenant uuid.UUID
	page   int32
}

// fakeInventory is one tenant's plaques as the fake holds them. Each plaque carries the
// two key columns the schema holds beside it (fakePlaque) -- KEPT here and never returned:
// db.TenantPlaque has no field for them, so TenantPlaques cannot hand them to the screen
// (TestPlaqueScreen_NoKeyReachesThePage puts key-shaped values in them and searches the
// page). total, when not zero, is the count the read reports (a tenant holding more
// plaques than the read returns); asTenant, when set, is the tenant id the read reports
// instead of the one asked for (a store that answers for another tenant).
type fakeInventory struct {
	name     string
	plaques  []fakePlaque
	total    int64
	asTenant uuid.UUID
}

type fakePlaque struct {
	db.TenantPlaque
	aesKeyRef, appKeyRef []byte
}

// fakePublication is one PublishLegal the fake took: the session hash, the document, the
// text and the version's publication time.
type fakePublication struct {
	hash, slug, body string
	at               time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		calls: map[string]int{}, accounts: map[string]db.OperatorAccount{}, byID: map[uuid.UUID]db.OperatorAccount{},
		live: map[string]db.OperatorSession{}, tokens: map[uuid.UUID]string{}, locked: map[uuid.UUID]bool{}, fail: map[string]error{},
		overviews: map[uuid.UUID]db.TenantOverview{}, inventories: map[uuid.UUID]fakeInventory{},
		billing: map[uuid.UUID]fakeBilling{}, vats: map[uuid.UUID]fakeVAT{}, holdingTenants: map[uuid.UUID]fakeHoldingTenant{},
	}
}

func (f *fakeStore) enter(m string) error {
	f.calls[m]++
	return f.fail[m]
}

// total sums the per-method counts.
func (f *fakeStore) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *fakeStore) count(m string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[m]
}

func (f *fakeStore) liveSessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.live)
}

func (f *fakeStore) OperatorByEmail(_ context.Context, email string) (db.OperatorAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("OperatorByEmail"); err != nil {
		return db.OperatorAccount{}, err
	}
	a, ok := f.accounts[strings.ToLower(email)]
	if !ok {
		return db.OperatorAccount{}, db.ErrNoOperator
	}
	return a, nil
}

func (f *fakeStore) OperatorByID(_ context.Context, id uuid.UUID) (db.OperatorAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("OperatorByID"); err != nil {
		return db.OperatorAccount{}, err
	}
	a, ok := f.byID[id]
	if !ok {
		return db.OperatorAccount{}, db.ErrNoOperator
	}
	return a, nil
}

func (f *fakeStore) RecordOperatorAuthEvent(_ context.Context, kind db.OperatorAuthEvent, _ string, _ uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("RecordOperatorAuthEvent"); err != nil {
		return err
	}
	f.events = append(f.events, kind)
	return nil
}

func (f *fakeStore) OpenOperatorSession(_ context.Context, admin uuid.UUID, h string, _ int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("OpenOperatorSession"); err != nil {
		return err
	}
	if f.locked[admin] {
		return db.ErrOperatorRefused
	}
	f.live[h] = db.OperatorSession{SessionID: uuid.New(), AdminID: admin}
	return nil
}

func (f *fakeStore) CompleteOperatorEnrollment(_ context.Context, admin uuid.UUID, raw, _ string, _ []byte, _ int64, h string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("CompleteOperatorEnrollment"); err != nil {
		return err
	}
	want, ok := f.tokens[admin]
	if !ok || want != raw {
		return db.ErrOperatorRefused
	}
	delete(f.tokens, admin)
	f.live[h] = db.OperatorSession{SessionID: uuid.New(), AdminID: admin}
	return nil
}

func (f *fakeStore) TouchOperatorSession(_ context.Context, h string) (db.OperatorSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("TouchOperatorSession"); err != nil {
		return db.OperatorSession{}, err
	}
	s, ok := f.live[h]
	if !ok {
		return db.OperatorSession{}, db.ErrOperatorRefused
	}
	return s, nil
}

func (f *fakeStore) CloseOperatorSession(ctx context.Context, h string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("CloseOperatorSession"); err != nil {
		return err
	}
	// As the real statement does: a test of a client that left cannot see the detach otherwise.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("db: close operator session: %w", err)
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	delete(f.live, h)
	return nil
}

// LegalVersions answers as op_begin_read + op_read_legal_versions do: a dead session is
// ErrOperatorRefused; otherwise the versions newest first, at most page.Size.
func (f *fakeStore) LegalVersions(_ context.Context, h string, page db.LegalVersionsPage) ([]db.LegalVersion, error) {
	out, hook, err := f.legalVersions(h, page)
	if err == nil && hook != nil {
		hook()
	}
	return out, err
}

func (f *fakeStore) legalVersions(h string, page db.LegalVersionsPage) ([]db.LegalVersion, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("LegalVersions"); err != nil {
		return nil, nil, err
	}
	if _, ok := f.live[h]; !ok {
		return nil, nil, db.ErrOperatorRefused
	}
	f.pages = append(f.pages, page)
	var out []db.LegalVersion
	for i := len(f.versions) - 1; i >= 0 && len(out) < int(page.Size); i-- {
		out = append(out, f.versions[i])
	}
	return out, f.afterVersions, nil
}

// PublishLegal answers as op_publish_legal does: a cancelled context is its error (a
// statement on a cancelled context does not run); a dead session is ErrOperatorRefused;
// otherwise the version is appended, published by the session's operator, and the
// document's previous version stops being current.
func (f *fakeStore) PublishLegal(ctx context.Context, h, slug, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.beforePublish != nil {
		f.beforePublish()
	}
	if err := f.enter("PublishLegal"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s, ok := f.live[h]
	if !ok {
		return db.ErrOperatorRefused
	}
	// A minute apart: the screen prints times to the minute, so two versions' times are
	// told apart on the page (the behind warning's LiveAt is measured that way).
	at := time.Unix(1_900_000_000+60*int64(len(f.versions)), 0).UTC()
	f.published = append(f.published, fakePublication{hash: h, slug: slug, body: body, at: at})
	for i := range f.versions {
		if f.versions[i].Slug == slug {
			f.versions[i].Current = false
		}
	}
	admin, name := s.AdminID, "Fake Operator "+s.AdminID.String()[:4]
	f.versions = append(f.versions, db.LegalVersion{
		ID: uuid.New(), Slug: slug, PublishedAt: at,
		BodyBytes: int32(len(body)), PublishedBy: db.LegalPublishedByOperator, PublisherID: &admin, PublisherName: &name,
		Current: true,
	})
	if f.afterPublish != nil {
		f.afterPublish()
	}
	return nil
}

// TenantList answers as op_begin_read + op_read_tenants do, through internal/db's
// TenantList: a term internal/db will not send (invalid UTF-8, a NUL, more than
// db.MaxTenantSearchRunes characters) is ErrTenantSearchRefused -- the call COUNTED, so a
// screen that leaves the refusal to internal/db is seen calling the store; a dead session
// is ErrOperatorRefused; otherwise the tenants whose name holds the term (case aside),
// whose id is the term, or all of them for "", paged by Number and Size. (The address
// branch is the database's: internal/db's tests measure it.)
func (f *fakeStore) TenantList(_ context.Context, h string, q db.TenantListQuery) ([]db.TenantSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("TenantList"); err != nil {
		return nil, err
	}
	if !utf8.ValidString(q.Search) || strings.ContainsRune(q.Search, 0) || utf8.RuneCountInString(q.Search) > db.MaxTenantSearchRunes {
		return nil, db.ErrTenantSearchRefused
	}
	if _, ok := f.live[h]; !ok {
		return nil, db.ErrOperatorRefused
	}
	f.queries = append(f.queries, q)
	var found []db.TenantSummary
	for _, x := range f.tenants {
		switch {
		case f.matches != nil:
			if f.matches(q.Search, x) {
				found = append(found, x)
			}
		case q.Search == "" || strings.Contains(strings.ToLower(x.Name), strings.ToLower(q.Search)) || x.ID.String() == strings.ToLower(q.Search):
			found = append(found, x)
		}
	}
	from := int(q.Number-1) * int(q.Size)
	if from >= len(found) {
		return nil, nil
	}
	return found[from:min(from+int(q.Size), len(found))], nil
}

// TenantDetail answers as op_begin_read + op_read_tenant_detail do: a dead session is
// ErrOperatorRefused; an id the fake holds no overview for is ErrNoSuchTenant.
func (f *fakeStore) TenantDetail(_ context.Context, h string, id uuid.UUID) (db.TenantOverview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("TenantDetail"); err != nil {
		return db.TenantOverview{}, err
	}
	if _, ok := f.live[h]; !ok {
		return db.TenantOverview{}, db.ErrOperatorRefused
	}
	f.details = append(f.details, id)
	o, ok := f.overviews[id]
	if !ok {
		return db.TenantOverview{}, db.ErrNoSuchTenant
	}
	return o, nil
}

// EnableTenantAPI answers as op_enable_tenant_api does (00039, 00042): the write's refusals (a
// failure a test set, a cancelled context, a dead session), then -- nil either way -- the overview's
// API opened under code (its first opening instant kept) only when the fake holds the tenant and no
// tenant in apiPeers[tenant] carries the code. Every accepted call is recorded in apiWrites.
func (f *fakeStore) EnableTenantAPI(ctx context.Context, h string, id uuid.UUID, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.apiWrite(ctx, "EnableTenantAPI", h, id, code); err != nil {
		return err
	}
	o, ok := f.overviews[id]
	if !ok {
		return nil
	}
	for _, peer := range f.apiPeers[id] {
		if p, ok := f.overviews[peer]; ok && p.APICode != nil && *p.APICode == code {
			return nil
		}
	}
	if o.APIEnabledAt == nil {
		at := time.Unix(1_900_000_000, 0).UTC()
		o.APIEnabledAt = &at
	}
	c := code
	o.APICode = &c
	f.overviews[id] = o
	return nil
}

// DisableTenantAPI answers as op_disable_tenant_api does: the write's refusals, then the API closed
// and the code kept, when the fake holds the tenant.
func (f *fakeStore) DisableTenantAPI(ctx context.Context, h string, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.apiWrite(ctx, "DisableTenantAPI", h, id, ""); err != nil {
		return err
	}
	if o, ok := f.overviews[id]; ok {
		o.APIEnabledAt = nil
		f.overviews[id] = o
	}
	return nil
}

// apiWrite is the two API writes' common entry: the call count, a failure a test set, the
// context, the session; an accepted call is recorded.
func (f *fakeStore) apiWrite(ctx context.Context, m, h string, id uuid.UUID, code string) error {
	if err := f.enter(m); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	f.apiWrites = append(f.apiWrites, fakeAPIWrite{method: m, tenant: id, code: code, deadline: deadlineOf(ctx)})
	return nil
}

// SetRMSConnected answers as op_set_rms_connected does (00166): the write's refusals, then -- nil
// either way -- on marks the business connected (a mark already there keeps its instant), off
// clears the mark only while the correction feed is closed. A business the fake does not hold is
// the same nil.
func (f *fakeStore) SetRMSConnected(ctx context.Context, h string, id uuid.UUID, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.rmsWrite(ctx, "SetRMSConnected", h, id, on); err != nil {
		return err
	}
	o, ok := f.overviews[id]
	if !ok {
		return nil
	}
	switch {
	case on && o.RMSConnectedAt == nil:
		o.RMSConnectedAt = f.rmsInstant()
	case !on && o.FeedCorrectionsFrom == nil:
		o.RMSConnectedAt = nil
	}
	f.overviews[id] = o
	return nil
}

// SetFeedCorrections answers as op_set_feed_corrections does (00166): the write's refusals, then
// on opens the feed only on a business marked connected (an open feed keeps its instant), off
// closes it.
func (f *fakeStore) SetFeedCorrections(ctx context.Context, h string, id uuid.UUID, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.rmsWrite(ctx, "SetFeedCorrections", h, id, on); err != nil {
		return err
	}
	o, ok := f.overviews[id]
	if !ok {
		return nil
	}
	switch {
	case on && o.RMSConnectedAt != nil && o.FeedCorrectionsFrom == nil:
		o.FeedCorrectionsFrom = f.rmsInstant()
	case !on:
		o.FeedCorrectionsFrom = nil
	}
	f.overviews[id] = o
	return nil
}

// rmsInstant is a new instant, later than every one before it. Under f.mu.
func (f *fakeStore) rmsInstant() *time.Time {
	f.rmsTick++
	at := time.Unix(1_900_000_000+60*f.rmsTick, 0).UTC()
	return &at
}

// rmsWrite is the two RMS writes' common entry: the call count, a failure a test set, the
// context, the session; an accepted call is recorded.
func (f *fakeStore) rmsWrite(ctx context.Context, m, h string, id uuid.UUID, on bool) error {
	if err := f.enter(m); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	f.rmsWrites = append(f.rmsWrites, fakeRMSWrite{method: m, tenant: id, on: on, deadline: deadlineOf(ctx)})
	return nil
}

// fakeRMSWrite is one accepted RMS write: which, for whom, on or off and how far its context's
// deadline was.
type fakeRMSWrite struct {
	method   string
	tenant   uuid.UUID
	on       bool
	deadline time.Duration
}

// fakeAPIWrite is one accepted API write: which, for whom, the code (enable only) and how far its
// context's deadline was.
type fakeAPIWrite struct {
	method   string
	tenant   uuid.UUID
	code     string
	deadline time.Duration
}

// TenantPlaques answers as op_begin_read + op_read_tenant_plaques do: a dead session is
// ErrOperatorRefused; an id the fake holds no inventory for is ErrNoSuchTenant; otherwise
// the tenant's name, its first db.MaxTenantPlaques plaques in the order the fake holds them
// (a test puts them in the list's order) and the total -- the plaque fields only, never the
// key columns beside them.
func (f *fakeStore) TenantPlaques(_ context.Context, h string, id uuid.UUID) (db.TenantPlaqueInventory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("TenantPlaques"); err != nil {
		return db.TenantPlaqueInventory{}, err
	}
	if _, ok := f.live[h]; !ok {
		return db.TenantPlaqueInventory{}, db.ErrOperatorRefused
	}
	f.plaqueAsks = append(f.plaqueAsks, id)
	x, ok := f.inventories[id]
	if !ok {
		return db.TenantPlaqueInventory{}, db.ErrNoSuchTenant
	}
	inv := db.TenantPlaqueInventory{TenantID: id, TenantName: x.name, Total: int64(len(x.plaques))}
	if x.total != 0 {
		inv.Total = x.total
	}
	if x.asTenant != uuid.Nil {
		inv.TenantID = x.asTenant
	}
	for i, p := range x.plaques {
		if i == db.MaxTenantPlaques {
			break
		}
		inv.Plaques = append(inv.Plaques, p.TenantPlaque)
	}
	return inv, nil
}

// fakeAuditStart is the time of the fake log's first own-read row; each later one is a
// second after the one before, so a view's own row is the newest of the log a test seeds
// (the seeded rows are dated before it).
var fakeAuditStart = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

// OperatorAudit answers as op_begin_read + op_read_audit do, through internal/db's
// OperatorAudit: a kind outside db.OperatorAuditKinds is ErrOperatorAuditFilterRefused --
// the call COUNTED, so a screen that leaves the refusal to internal/db is seen calling the
// store; a page outside 1..db.MaxOperatorAuditPage or a size outside 1..200 is the
// database's refusal (op_begin_read's 22023: errFakePageRefused); a dead session is
// ErrOperatorRefused; otherwise the view's own 'read' row (scope
// operator_audit, the page, the filter -- "all" or the kind --, by the session's operator)
// goes to the head of the log, and the page of the log filtered to the kind is returned,
// newest first.
func (f *fakeStore) OperatorAudit(_ context.Context, h string, q db.OperatorAuditQuery) ([]db.OperatorAuditEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("OperatorAudit"); err != nil {
		return nil, err
	}
	if q.Kind != "" && !q.Kind.Known() {
		return nil, db.ErrOperatorAuditFilterRefused
	}
	if q.Number < 1 || q.Number > db.MaxOperatorAuditPage || q.Size < 1 || q.Size > 200 {
		return nil, errFakePageRefused
	}
	s, ok := f.live[h]
	if !ok {
		return nil, db.ErrOperatorRefused
	}
	f.auditAsks = append(f.auditAsks, q)
	sid, admin, name := s.SessionID, s.AdminID, "Fake Operator "+s.AdminID.String()[:4]
	scope, filter, number, size := "operator_audit", "all", q.Number, q.Size
	if q.Kind != "" {
		filter = string(q.Kind)
	}
	own := db.OperatorAuditEntry{ID: uuid.New(), At: fakeAuditStart.Add(time.Duration(len(f.auditAsks)) * time.Second),
		Kind: string(db.OperatorAuditRead), SessionID: &sid, ActorID: &admin, ActorName: &name, Scope: &scope,
		PageNumber: &number, PageSize: &size, FilterKind: &filter, DetailRecognised: true}
	f.audit = append([]db.OperatorAuditEntry{own}, f.audit...)
	var found []db.OperatorAuditEntry
	for _, e := range f.audit {
		if q.Kind == "" || e.Kind == string(q.Kind) {
			found = append(found, e)
		}
	}
	from := int(q.Number-1) * int(q.Size)
	if from >= len(found) {
		return nil, nil
	}
	return found[from:min(from+int(q.Size), len(found))], nil
}

// TenantBilling answers as op_begin_read + op_read_tenant_billing do, through internal/db's
// TenantBilling: a page outside 1..db.MaxTenantBillingPage is the database's refusal
// (op_begin_read's 22023: errFakeBillingPageRefused) -- the call COUNTED, so a screen that
// leaves the bound to the database is seen calling the store; a dead session is
// ErrOperatorRefused; an id the fake holds no months for is ErrNoSuchTenant; otherwise the
// tenant's name and the page's months (db.TenantBillingMonthsPerPage of them when the fake
// holds that many -- fewer when a test seeded fewer).
func (f *fakeStore) TenantBilling(_ context.Context, h string, id uuid.UUID, page int32) (db.TenantBillingTimeline, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("TenantBilling"); err != nil {
		return db.TenantBillingTimeline{}, err
	}
	if page < 1 || page > db.MaxTenantBillingPage {
		return db.TenantBillingTimeline{}, errFakeBillingPageRefused
	}
	if _, ok := f.live[h]; !ok {
		return db.TenantBillingTimeline{}, db.ErrOperatorRefused
	}
	f.billingAsks = append(f.billingAsks, fakeBillingAsk{tenant: id, page: page})
	x, ok := f.billing[id]
	if !ok {
		return db.TenantBillingTimeline{}, db.ErrNoSuchTenant
	}
	tl := db.TenantBillingTimeline{TenantID: id, TenantName: x.name, Page: page}
	if x.asTenant != uuid.Nil {
		tl.TenantID = x.asTenant
	}
	if x.asPage != 0 {
		tl.Page = x.asPage
	}
	from := int(page-1) * db.TenantBillingMonthsPerPage
	if from < len(x.months) {
		tl.Months = append(tl.Months, x.months[from:min(from+db.TenantBillingMonthsPerPage, len(x.months))]...)
	}
	return tl, nil
}

// vatEnter is the VAT store calls' common entry, under f.mu: the trace, the overlap with an
// ask of VIES, and the method's count and injected failure.
func (f *fakeStore) vatEnter(m string) error {
	f.vatTrace = append(f.vatTrace, m)
	if f.asking {
		f.vatOverlaps = append(f.vatOverlaps, m+" entered while VIES was being asked")
	}
	return f.enter(m)
}

// TenantVAT answers as op_begin_read + op_read_tenant_vat do: a cancelled context is its error
// (a statement on a cancelled context does not run); a dead session is ErrOperatorRefused; an id
// the fake holds no record for is ErrNoSuchTenant; otherwise the tenant's name, number and
// verdict. Each call records its context's deadline (vatReadDeadlines).
func (f *fakeStore) TenantVAT(ctx context.Context, h string, id uuid.UUID) (db.TenantVATStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.vatEnter("TenantVAT"); err != nil {
		return db.TenantVATStatus{}, err
	}
	if f.beforeVATRead != nil {
		f.beforeVATRead()
	}
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	f.vatReadDeadlines = append(f.vatReadDeadlines, left)
	if err := ctx.Err(); err != nil {
		return db.TenantVATStatus{}, err
	}
	if _, ok := f.live[h]; !ok {
		return db.TenantVATStatus{}, db.ErrOperatorRefused
	}
	f.vatReads = append(f.vatReads, id)
	x, ok := f.vats[id]
	if !ok {
		return db.TenantVATStatus{}, db.ErrNoSuchTenant
	}
	st := db.TenantVATStatus{TenantID: id, TenantName: x.name, Number: x.number, Verified: x.verified, CheckedAt: x.checkedAt}
	if x.asTenant != uuid.Nil {
		st.TenantID = x.asTenant
	}
	return st, nil
}

// RecordTenantVATCheck answers as op_record_vat_check does: a cancelled context is its error
// (a statement on a cancelled context does not run); a dead session is ErrOperatorRefused;
// otherwise the write is recorded and -- only when the tenant exists and its number is the one
// handed over -- the verdict and its time replace the record's (nil either way, as 00034).
func (f *fakeStore) RecordTenantVATCheck(ctx context.Context, h string, id uuid.UUID, number string, valid bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.vatEnter("RecordTenantVATCheck"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	f.vatWrites = append(f.vatWrites, fakeVATWrite{hash: h, tenant: id, number: number, valid: valid, deadline: left})
	if x, ok := f.vats[id]; ok && x.number == number {
		v, at := valid, fakeVATClock.Add(time.Duration(len(f.vatWrites)-1)*time.Minute)
		x.verified, x.checkedAt = &v, &at
		f.vats[id] = x
	}
	return nil
}

// holdingTick is the fake's wall clock for one holding write, under f.mu.
func (f *fakeStore) holdingTick() time.Time {
	t := fakeHoldingClock.Add(time.Duration(f.holdingClockTick) * time.Minute)
	f.holdingClockTick++
	return t
}

// deadlineOf is how far ctx's deadline is (-1 for none).
func deadlineOf(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		return time.Until(d)
	}
	return -1
}

// Holdings answers as op_begin_read + op_read_holdings do: a cancelled context is its error (a
// statement on a cancelled context does not run); a dead session is ErrOperatorRefused; otherwise
// a page of db.HoldingsPerPage rows -- each holding in the order the fake holds them (newest
// first), its live memberships first, then its ended ones, each newest first, and one row with no
// member for a holding that never had one.
func (f *fakeStore) Holdings(ctx context.Context, h string, page int32) ([]db.HoldingRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("Holdings"); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, ok := f.live[h]; !ok {
		return nil, db.ErrOperatorRefused
	}
	f.holdingReads = append(f.holdingReads, fakeHoldingRead{page: page, deadline: deadlineOf(ctx)})
	var all []db.HoldingRow
	for _, x := range f.holdings {
		if len(x.members) == 0 {
			all = append(all, db.HoldingRow{HoldingID: x.id, HoldingName: x.name, HoldingCreatedAt: x.createdAt})
			continue
		}
		ms := append([]fakeMembership(nil), x.members...)
		sort.SliceStable(ms, func(i, j int) bool {
			if (ms[i].left == nil) != (ms[j].left == nil) {
				return ms[i].left == nil
			}
			return ms[i].joined.After(ms[j].joined)
		})
		for _, m := range ms {
			row := db.HoldingRow{HoldingID: x.id, HoldingName: x.name, HoldingCreatedAt: x.createdAt}
			tenant, joined := m.tenant, m.joined
			row.MemberTenantID, row.JoinedAt, row.LeftAt = &tenant, &joined, m.left
			if t, ok := f.holdingTenants[m.tenant]; ok {
				name, zone := t.name, t.timezone
				row.MemberName, row.MemberTimezone, row.MemberAPICode = &name, &zone, t.apiCode
			}
			all = append(all, row)
		}
	}
	from := int(page-1) * db.HoldingsPerPage
	if page < 1 || from >= len(all) {
		return nil, nil
	}
	return all[from:min(from+db.HoldingsPerPage, len(all))], nil
}

// holdingWrite is the three writes' common entry, under f.mu: the method's count and injected
// failure, a cancelled context (a statement on it does not run), a dead session, then the record.
func (f *fakeStore) holdingWrite(ctx context.Context, m, h, name string, holding, tenant uuid.UUID) error {
	if err := f.enter(m); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	f.holdingWrites = append(f.holdingWrites, fakeHoldingWrite{method: m, hash: h, name: name, holding: holding, tenant: tenant,
		deadline: deadlineOf(ctx)})
	return nil
}

// CreateHolding answers as op_create_holding does: the write's refusals (holdingWrite), then a new
// empty holding at the head of the list -- nextHolding's id when a test set one.
func (f *fakeStore) CreateHolding(ctx context.Context, h, name string) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.holdingWrite(ctx, "CreateHolding", h, name, uuid.Nil, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	id := f.nextHolding
	if id == uuid.Nil {
		id = uuid.New()
	}
	f.nextHolding = uuid.Nil
	f.holdings = append([]fakeHolding{{id: id, name: name, createdAt: f.holdingTick()}}, f.holdings...)
	return id, nil
}

// AddHoldingMember answers as op_add_holding_member does: the write's refusals, then -- nil either
// way -- a new live membership only when the holding and the business exist, the business has no
// live membership anywhere, its timezone is every live member's and no live member carries its
// API code (the 60-second exit window is the database's, measured against it in
// holdings_db_test.go).
func (f *fakeStore) AddHoldingMember(ctx context.Context, h string, holding, tenant uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.holdingWrite(ctx, "AddHoldingMember", h, "", holding, tenant); err != nil {
		return err
	}
	t, known := f.holdingTenants[tenant]
	at := -1
	for i, x := range f.holdings {
		for _, m := range x.members {
			if m.tenant == tenant && m.left == nil {
				return nil
			}
		}
		if x.id == holding {
			at = i
		}
	}
	if !known || at < 0 {
		return nil
	}
	for _, m := range f.holdings[at].members {
		if m.left != nil {
			continue
		}
		peer := f.holdingTenants[m.tenant]
		if peer.timezone != t.timezone || (peer.apiCode != nil && t.apiCode != nil && *peer.apiCode == *t.apiCode) {
			return nil
		}
	}
	f.holdings[at].members = append(f.holdings[at].members, fakeMembership{tenant: tenant, joined: f.holdingTick()})
	return nil
}

// RemoveHoldingMember answers as op_remove_holding_member does: the write's refusals, then -- nil
// either way -- the business's live membership of the holding, if there is one, ends now.
func (f *fakeStore) RemoveHoldingMember(ctx context.Context, h string, holding, tenant uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.holdingWrite(ctx, "RemoveHoldingMember", h, "", holding, tenant); err != nil {
		return err
	}
	for i, x := range f.holdings {
		if x.id != holding {
			continue
		}
		for j, m := range x.members {
			if m.tenant == tenant && m.left == nil {
				left := f.holdingTick()
				f.holdings[i].members[j].left = &left
			}
		}
	}
	return nil
}

// SuspendTenant answers as op_suspend_tenant does: a reason outside the closed set is
// ErrSuspensionReasonRefused before anything (internal/db's own refusal, no round trip -- the call
// COUNTED, so a screen that leaves the refusal to internal/db is seen calling the store); a
// cancelled context is its error (a statement on a cancelled context does not run); a dead session
// is ErrOperatorRefused; otherwise the write is recorded and -- only for a tenant the fake holds
// an overview or a list row for -- the suspension is set: the first suspension's time kept, the
// reason replaced (K15-4). nil whatever the tenant held, an unknown id included (B14).
func (f *fakeStore) SuspendTenant(ctx context.Context, h string, id uuid.UUID, reason db.SuspensionReason) error {
	return f.suspensionWrite(ctx, "SuspendTenant", h, id, reason)
}

// ReinstateTenant answers as op_reinstate_tenant does: SuspendTenant's refusals, then both columns
// cleared for a tenant the fake holds; nil whatever it held.
func (f *fakeStore) ReinstateTenant(ctx context.Context, h string, id uuid.UUID) error {
	return f.suspensionWrite(ctx, "ReinstateTenant", h, id, "")
}

func (f *fakeStore) suspensionWrite(ctx context.Context, m, h string, id uuid.UUID, reason db.SuspensionReason) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter(m); err != nil {
		return err
	}
	if m == "SuspendTenant" && !reason.Known() {
		return db.ErrSuspensionReasonRefused
	}
	if f.beforeSuspension != nil {
		f.beforeSuspension()
	}
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := f.live[h]; !ok {
		return db.ErrOperatorRefused
	}
	f.suspensionWrites = append(f.suspensionWrites, fakeSuspensionWrite{method: m, hash: h, tenant: id, reason: reason, deadline: left})
	at := fakeSuspensionClock.Add(time.Duration(len(f.suspensionWrites)-1) * time.Minute)
	set := func(cur *time.Time) *time.Time {
		switch {
		case m == "ReinstateTenant":
			return nil
		case cur != nil:
			return cur
		default:
			return &at
		}
	}
	if o, ok := f.overviews[id]; ok {
		o.SuspendedAt = set(o.SuspendedAt)
		o.SuspensionReason = reason
		f.overviews[id] = o
	}
	for i := range f.tenants {
		if f.tenants[i].ID == id {
			f.tenants[i].SuspendedAt = set(f.tenants[i].SuspendedAt)
		}
	}
	return nil
}

// fakeTexts is operator.LegalTexts: the snapshot (seeded by a test, or filled by a
// refresh) and its refresh, which reads the fake store's publications -- the newest per
// document wins, as ListPublishedLegalDocuments does, with the version's own time. A
// refresh on a cancelled context fails with the context's error, as a query would; each
// refresh records whether its context carried a deadline and how far off it was.
type fakeTexts struct {
	mu        sync.Mutex
	store     *fakeStore
	docs      map[string]legal.Doc
	refreshes int
	fail      error           // Refresh returns it instead of reading
	deadlines []time.Duration // per refresh: time left to the context's deadline, -1 for none
	// beforeRefresh runs inside Refresh before it reads the store -- a test's hook for a
	// publication landing between the screen's list read and its heal (round 3). It may
	// call the store's PublishLegal.
	beforeRefresh func()
}

func newFakeTexts(store *fakeStore) *fakeTexts {
	return &fakeTexts{store: store, docs: map[string]legal.Doc{}}
}

func (t *fakeTexts) Published() map[string]legal.Doc {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]legal.Doc, len(t.docs))
	for k, v := range t.docs {
		out[k] = v
	}
	return out
}

func (t *fakeTexts) Refresh(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refreshes++
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	t.deadlines = append(t.deadlines, left)
	if err := ctx.Err(); err != nil {
		return err
	}
	if t.fail != nil {
		return t.fail
	}
	if t.beforeRefresh != nil {
		t.beforeRefresh()
	}
	t.store.mu.Lock()
	pubs := append([]fakePublication(nil), t.store.published...)
	t.store.mu.Unlock()
	for _, p := range pubs {
		t.docs[p.slug] = legal.Doc{Slug: p.slug, Body: p.body, PublishedAt: p.at, Paragraphs: legal.Paragraphs(p.body)}
	}
	return nil
}

// put seeds the snapshot with a published text (a test whose subject is the read).
func (t *fakeTexts) put(slug, body string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.docs[slug] = legal.Doc{Slug: slug, Body: body, PublishedAt: time.Date(2026, 8, 14, 9, 30, 0, 0, time.UTC),
		Paragraphs: legal.Paragraphs(body)}
}

func (t *fakeTexts) refreshCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.refreshes
}

// fixture is an active operator the fake store knows: its address, its password (a
// bcrypt at the MINIMUM cost -- these tests are about text and order, not time; the
// cost is operatorauth's pin and 00026's CHECK) and its TOTP key, sealed under the rig's
// KEK with the account id as AAD, exactly as enrollment stores it.
type fixture struct {
	id       uuid.UUID
	email    string
	password string
	key      []byte
}

// rig is one Authenticator + one Surface on the shipped router. Building it costs one
// cost-12 bcrypt (operatorauth.New's dummy digest) -- about 3 s under -race on the
// development machine (measured 2026-10-02) -- so tests share a rig across their
// subtests where the budgets allow.
type rig struct {
	t     *testing.T
	store *fakeStore
	apps  *fakeApps // the app registry's store (issue #37, apps_test.go)
	// deletions and erasure are the business deletion requests' store and notice (M16-55, deletions_test.go).
	deletions *fakeDeletions
	erasure   *fakeErasure
	vies      *fakeVIES
	texts     *fakeTexts
	auth      *operatorauth.Authenticator
	surface   *operator.Surface
	h         http.Handler
	kek       []byte
	now       time.Time
	logs      *bytes.Buffer // the process log and the access log, both handlers, Debug (newRigAt: its level)
}

func randBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// fanout writes each record to each handler -- the shipped text AND JSON handlers at
// Debug, so a test reads what either production format would carry.
type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	for _, h := range f {
		if err := h.Handle(ctx, r.Clone()); err != nil {
			return err
		}
	}
	return nil
}

func (f fanout) WithAttrs(as []slog.Attr) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithAttrs(as)
	}
	return out
}

func (f fanout) WithGroup(n string) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithGroup(n)
	}
	return out
}

// debugCapture is cmd/tappa's logger shape (httpx.WithRequestID around the handler)
// with BOTH shipped formats at Debug, into w.
func debugCapture(w io.Writer) *slog.Logger { return captureAt(w, slog.LevelDebug) }

// captureAt is debugCapture at level -- slog.LevelInfo is production's
// (deploy/k8s/05-config.yaml: TAPPA_LOG_LEVEL "info").
func captureAt(w io.Writer, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	return slog.New(httpx.WithRequestID(fanout{slog.NewTextHandler(w, opts), slog.NewJSONHandler(w, opts)}))
}

func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigAt(t, slog.LevelDebug)
}

// lockedWriter serialises the writes of the rig's two log handlers (text and JSON, each
// with its own lock) into one buffer, so requests the rig serves CONCURRENTLY
// (TestReadBudget_ConcurrentReadsOfOneSessionStopAtTheLimit) write their access records
// without a data race. A test reads the buffer when no request is in flight.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// newRigAt is newRig with its process and access log at level.
func newRigAt(t *testing.T, level slog.Level) *rig {
	t.Helper()
	g := &rig{t: t, store: newFakeStore(), apps: &fakeApps{}, deletions: &fakeDeletions{}, erasure: &fakeErasure{}, kek: randBytes(t, 32), now: time.Unix(1_900_000_005, 0), logs: &bytes.Buffer{}}
	g.texts = newFakeTexts(g.store)
	g.vies = &fakeVIES{store: g.store}
	log := captureAt(&lockedWriter{w: g.logs}, level)
	auth, err := operatorauth.New(g.store, operatorauth.Config{
		TOTPKEK: operatorauth.NewKey(g.kek), TokenHMACKey: operatorauth.NewKey(randBytes(t, 32)),
		Now: func() time.Time { return g.now }, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := operator.New(auth, g.store, g.store, g.store, g.store, g.store, g.store, g.store, g.store, g.apps, g.deletions, testSecrets, g.vies, g.texts, g.erasure, opHost, opBase,
		log)
	if err != nil {
		t.Fatal(err)
	}
	g.auth, g.surface = auth, s
	g.h = httpx.NewRouter(&config.Config{OperatorHost: opHost, BaseURL: opBase}, log, customer{}, s)
	return g
}

// active adds an active operator to the fake store.
func (g *rig) active() fixture {
	g.t.Helper()
	f := fixture{id: uuid.New(), password: "op8 fixture passphrase", key: randBytes(g.t, 20)}
	f.email = "op8-" + f.id.String()[:8] + "@example.test"
	digest, err := bcrypt.GenerateFromPassword([]byte(f.password), bcrypt.MinCost)
	if err != nil {
		g.t.Fatal(err)
	}
	sealed, err := sun.Seal(g.kek, f.id[:], f.key)
	if err != nil {
		g.t.Fatal(err)
	}
	acc := db.OperatorAccount{ID: f.id, Digest: db.NewPasswordHash(string(digest)), Sealed: db.NewSealedSecret(sealed)}
	g.store.mu.Lock()
	g.store.accounts[strings.ToLower(f.email)] = acc
	g.store.byID[f.id] = acc
	g.store.mu.Unlock()
	return f
}

// totpAt is RFC 6238's code for key at t (HMAC-SHA1, 6 digits, 30 s) -- computed here,
// independently of operatorauth's own implementation.
func totpAt(key []byte, t time.Time) string {
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], uint64(t.Unix()/30))
	m := hmac.New(sha1.New, key)
	_, _ = m.Write(c[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off])&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])
	out := []byte("000000")
	n := bin % 1_000_000
	for i := 5; i >= 0; i-- {
		out[i] = byte('0' + n%10)
		n /= 10
	}
	return string(out)
}

// wrongCodeAt is a six-digit code valid at no step of the window around t.
func wrongCodeAt(key []byte, t time.Time) string {
	valid := map[string]bool{}
	for d := -1; d <= 1; d++ {
		valid[totpAt(key, t.Add(time.Duration(d*30)*time.Second))] = true
	}
	for c := 0; ; c++ {
		if s := fmt.Sprintf("%06d", c); !valid[s] {
			return s
		}
	}
}

// req is one request through the rig's router.
type req struct {
	method, host, path string
	form               url.Values
	raw                string            // a form body sent as written, instead of form's encoding (OP-15 C: one that does not parse)
	origin             string            // "" = no Origin header
	header             map[string]string // extra headers
	cookies            []*http.Cookie
	cookieLine         string          // a SECOND Cookie header line, after the cookies' own
	remote             string          // "" = 192.0.2.10:4000
	ctx                context.Context // nil = the request's own
}

func (g *rig) do(r req) *httptest.ResponseRecorder {
	g.t.Helper()
	var body io.Reader
	switch {
	case r.raw != "":
		body = strings.NewReader(r.raw)
	case r.form != nil:
		body = strings.NewReader(r.form.Encode())
	}
	hr := httptest.NewRequest(r.method, "http://"+r.host+r.path, body)
	hr.Host = r.host
	if r.form != nil || r.raw != "" {
		hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	for _, c := range r.cookies {
		hr.AddCookie(c)
	}
	if r.cookieLine != "" {
		hr.Header.Add("Cookie", r.cookieLine)
	}
	hr.RemoteAddr = "192.0.2.10:4000"
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	if r.ctx != nil {
		hr = hr.WithContext(r.ctx)
	}
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, hr)
	return w
}

// post is a same-origin form POST on the operator host.
func (g *rig) post(path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	g.t.Helper()
	return g.do(req{method: http.MethodPost, host: opHost, path: path, form: form, origin: opOrigin, cookies: cookies})
}

// get is a same-origin GET on the operator host.
func (g *rig) get(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	g.t.Helper()
	return g.do(req{method: http.MethodGet, host: opHost, path: path, cookies: cookies,
		header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
}

// cookie returns the Set-Cookie of name on w, or nil.
func cookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// signIn drives the password and TOTP steps for f and returns the live session cookie.
func (g *rig) signIn(f fixture) *http.Cookie {
	g.t.Helper()
	return g.signInAs(f.email, f.password, f.key, g.now)
}

// signInAs is signIn with the code computed at codeTime (a step of the window the
// Authenticator accepts at its own clock).
func (g *rig) signInAs(email, password string, key []byte, codeTime time.Time) *http.Cookie {
	g.t.Helper()
	w := g.post("/operator/login", url.Values{"email": {email}, "password": {password}})
	ch := cookie(w, operatorauth.ChallengeCookieName)
	if w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/operator/login/totp" || ch == nil {
		g.t.Fatalf("sign-in: password step = %d %q, challenge %v", w.Code, w.Result().Header.Get("Location"), ch != nil)
	}
	w = g.post("/operator/login/totp", url.Values{"code": {totpAt(key, codeTime)}}, ch)
	sc := cookie(w, operatorauth.SessionCookieName)
	if w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/operator" || sc == nil || sc.Value == "" {
		g.t.Fatalf("sign-in: code step = %d %q, session cookie %v", w.Code, w.Result().Header.Get("Location"), sc != nil)
	}
	return sc
}

var errFakeDB = errors.New("fake: the database is unreachable")

// errFakePageRefused is the fake's answer for an audit page the database refuses
// (op_begin_read: SQLSTATE 22023).
var errFakePageRefused = errors.New("fake: db: read operator audit: SQLSTATE 22023")

// errFakeBillingPageRefused is the fake's answer for a billing page the database refuses
// (op_begin_read: SQLSTATE 22023); errFakeBillingTimeout its answer for a read past the
// read's own time bound (db.TenantBillingReadTimeout: SQLSTATE 57014), in internal/db's
// spelling of a database error.
var (
	errFakeBillingPageRefused = errors.New("fake: db: begin operator read: database error (SQLSTATE 22023)")
	errFakeBillingTimeout     = errors.New("fake: db: read tenant billing: database error (SQLSTATE 57014)")
)
