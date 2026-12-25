package handler

// headoffice_db_test.go -- M17-50 fix round 1: the domain layer's half of the owner's narrow exception (ADR 0052
// Ç2) where a REFUSED membership (unlinked_at set) is part of the case. tappa_app cannot write unlinked_at and
// internal/domain/review's fixtures write admin_users only as one plain INSERT (cmd/opadmin
// TestTablesLock_AdminRowsAreWrittenUnderTheHolder), so the cases live in this holder directory: every
// admin_users write below is the owner's, under holdPanelTablesLock. The decisions go through
// review.Reviewer.Record -- the domain -- and each refusal's trail row says which layer answered.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// hoWorld is one business with an owner who wrote a manual 'flag' record and sent it for review.
type hoWorld struct {
	t                     *testing.T
	ctx                   context.Context
	data                  *db.DB
	owner                 *pgx.Conn
	rv                    *review.Reviewer
	tenant, venue, o, rec uuid.UUID
	person                uuid.UUID
}

func newHOWorld(t *testing.T) *hoWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := review.NewReviewer(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &hoWorld{t: t, ctx: ctx, data: data, owner: owner, rv: rv, tenant: uuid.New()}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-50 head office', $2, 'restaurant', 'single')`,
		w.tenant, "VAT-M1750H-"+w.tenant.String())
	if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-50 venue') RETURNING id`, w.tenant).Scan(&w.venue); err != nil {
		t.Fatal(err)
	}
	w.o = w.admin("owner", false)
	person := uuid.New()
	w.person = person
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-50 Person', 'active', now())`,
		person, w.tenant, w.venue)
	if err := owner.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                               VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 20) RETURNING id`,
		w.tenant, person, w.venue, w.o).Scan(&w.rec); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *hoWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// admin writes an active membership in 'all' mode -- refused (unlinked_at set: the person's "this is not me")
// when refused is true -- as the owner, under the panel's tables lock.
func (w *hoWorld) admin(role string, refused bool) uuid.UUID {
	w.t.Helper()
	return w.adminIn(role, "all", refused)
}

// adminIn is admin in the given mode.
func (w *hoWorld) adminIn(role, mode string, refused bool) uuid.UUID {
	w.t.Helper()
	release := holdPanelTablesLock(w.t)
	defer release()
	id := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-50', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "ho-"+id.String()[:12]+"@example.test", ownerDigest, role, mode)
	if refused {
		w.exec(`UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, id)
		// A refused row left committed makes 00072's Down refuse (internal/db's walk-back tests): cleared at
		// the end, as apikeys_db_test.go's refuseMembership does.
		w.t.Cleanup(func() {
			release := holdPanelTablesLock(w.t)
			defer release()
			if _, err := w.owner.Exec(context.Background(), `UPDATE admin_users SET unlinked_at = NULL WHERE id = $1`, id); err != nil {
				w.t.Errorf("cleanup: clear the refusal: %v", err)
			}
		})
	}
	return id
}

// disable is the owner disabling a membership, under the panel's tables lock.
func (w *hoWorld) disable(id uuid.UUID) {
	w.t.Helper()
	release := holdPanelTablesLock(w.t)
	defer release()
	w.exec(`UPDATE admin_users SET status = 'disabled' WHERE id = $1`, id)
}

func (w *hoWorld) decide() error {
	return w.rv.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: w.rec, ReviewerID: w.o, Outcome: review.Approved, MayDecideManual: true})
}

func (w *hoWorld) trail(action string) []map[string]any {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT detail FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 ORDER BY at`, w.tenant, action, w.rec.String())
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			w.t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(raw, &m); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// TestReviewDomain_ARefusedMembershipAndTheOwnersNarrowException (the card's #24, the domain layer):
//   - a second owner whose link was refused cannot sign in, so is no other approver: the owner's own entry is
//     decided under the exception (self_reviewed_own_entry);
//   - an 'all' manager whose link was refused still counts (unlinked_at is unread -- the named cost): the same
//     decision is ErrFourEyes, refused by the DOMAIN (its trail row's layer), nothing written;
//   - the owner disables that manager: the exception opens and the decision passes.
func TestReviewDomain_ARefusedMembershipAndTheOwnersNarrowException(t *testing.T) {
	t.Run("a refused second owner", func(t *testing.T) {
		w := newHOWorld(t)
		w.admin("owner", true)
		if err := w.decide(); err != nil {
			t.Fatalf("the owner's own entry beside a refused second owner: %v, want the exception", err)
		}
		if rows := w.trail(review.Action); len(rows) != 1 || rows[0]["self_reviewed_own_entry"] != true {
			t.Errorf("review.recorded: %v, want self_reviewed_own_entry", rows)
		}
	})
	t.Run("a refused all manager, then disabled", func(t *testing.T) {
		w := newHOWorld(t)
		m := w.admin("manager", true)
		if err := w.decide(); !errors.Is(err, review.ErrFourEyes) {
			t.Fatalf("the owner's own entry beside a refused 'all' manager: %v, want ErrFourEyes", err)
		}
		rows := w.trail(review.ActionRefused)
		if len(rows) != 1 || rows[0]["reason"] != "own_entry" || rows[0]["layer"] != "domain" {
			t.Fatalf("review.refused: %v, want one (own_entry, domain)", rows)
		}
		if n := len(w.trail(review.Action)); n != 0 {
			t.Fatalf("%d decisions recorded for a refused attempt", n)
		}
		w.disable(m)
		if err := w.decide(); err != nil {
			t.Fatalf("the owner disabled the refused manager: %v, want the exception", err)
		}
		if rows := w.trail(review.Action); len(rows) != 1 || rows[0]["self_reviewed_own_entry"] != true {
			t.Errorf("review.recorded: %v, want self_reviewed_own_entry", rows)
		}
	})
}

// recordingQueue is the real ledger.Reader with what the handler read from it kept.
type recordingQueue struct {
	*ledger.Reader
	mu      sync.Mutex
	queues  []ledger.QueuePage
	pending []ledger.Pending
}

func (q *recordingQueue) Queue(ctx context.Context, tenantID uuid.UUID, class ledger.ChannelClass, view permission.View, after *ledger.Cursor) (ledger.QueuePage, error) {
	p, err := q.Reader.Queue(ctx, tenantID, class, view, after)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queues = append(q.queues, p)
	return p, err
}

func (q *recordingQueue) Pending(ctx context.Context, tenantID uuid.UUID, class ledger.ChannelClass, view permission.View) (ledger.Pending, error) {
	p, err := q.Reader.Pending(ctx, tenantID, class, view)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, p)
	return p, err
}

// TestReviewQueueDB_ABranchSessionReadsTheTapFlagsAndNotTheManualOnes (the card's "Kanal ayrımı SQL'de", through
// the handler and the real database): a branch manager's session ('locations') opens the review section; the queue
// and the badge it reads hold the business's flagged nfc and qr_live records and not its pending manual record.
// CONTROL: an owner's session reads all three, in the queue and in the badge.
func TestReviewQueueDB_ABranchSessionReadsTheTapFlagsAndNotTheManualOnes(t *testing.T) {
	w := newHOWorld(t)
	branch := w.adminIn("manager", "locations", false)
	b := make([]byte, 7)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	uid := strings.ToUpper(hex.EncodeToString(b))
	if err := fixtures.LoadPlaque(w.ctx, w.owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: w.venue}); err != nil {
		t.Fatalf("a plaque: %v", err)
	}
	var nfc, live uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, verdict, channel, type, sun_valid, ctr)
	                                   VALUES ($1, $2, $3, $4, now() - interval '5 hours', 'flag', 'nfc', 'in', true, 2) RETURNING id`,
		w.tenant, w.person, w.venue, uid).Scan(&nfc); err != nil {
		t.Fatal(err)
	}
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                                   VALUES ($1, $2, $3, now() - interval '4 hours', 'flag', 'qr_live', 'in') RETURNING id`,
		w.tenant, w.person, w.venue).Scan(&live); err != nil {
		t.Fatal(err)
	}
	reader, err := ledger.NewReader(w.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who    string
		role   string
		mode   permission.Mode
		as     uuid.UUID
		manual bool
		places []uuid.UUID
	}{
		{"a branch manager", "manager", permission.ModeLocations, branch, false, []uuid.UUID{w.venue}},
		{"CONTROL: the owner", "owner", permission.ModeAll, w.o, true, nil},
	} {
		t.Run(c.who, func(t *testing.T) {
			admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
				return adminauth.Resolved{SessionID: panelTestSession, TenantID: w.tenant, AdminUserID: c.as,
					Role: c.role, FullName: "M17-50", Scope: permission.Scope{Mode: c.mode, Locations: c.places}}, nil
			}}
			// M17-04: a branch manager reads its chosen branch (the world's venue) and nothing without one.
			var opts []AdminAuthOption
			if c.mode == permission.ModeLocations {
				opts = append(opts, PanelPreferences(&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: w.venue}}}))
			}
			rq := &recordingQueue{Reader: reader}
			h, err := NewAdminAuth(admins, &fakeTrail{}, reader, rq, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{}, &fakePlaques{},
				&fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(), newFakeBrandWriter(), nil,
				&fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), opts...)
			if err != nil {
				t.Fatal(err)
			}
			r := chi.NewRouter()
			h.Mount(r)
			registerPanel(r, h)
			br := newBrowser(t, r)
			br.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
			if res := br.do(http.MethodGet, reviewHref, nil); res.Code != http.StatusOK {
				t.Fatalf("GET answered %d", res.Code)
			}
			rq.mu.Lock()
			defer rq.mu.Unlock()
			if len(rq.queues) != 1 || len(rq.pending) == 0 {
				t.Fatalf("the handler read %d queue(s) and %d badge(s), want 1 and at least 1", len(rq.queues), len(rq.pending))
			}
			in := func(id uuid.UUID) bool {
				return slices.ContainsFunc(rq.queues[0].Records, func(r ledger.Record) bool { return r.ID == id })
			}
			if !in(nfc) || !in(live) {
				t.Errorf("the queue shows the nfc record %v and the qr_live record %v, want both", in(nfc), in(live))
			}
			if in(w.rec) != c.manual {
				t.Errorf("the queue shows the pending manual record: %v, want %v", in(w.rec), c.manual)
			}
			want := 2
			if c.manual {
				want = 3
			}
			for _, p := range rq.pending {
				if p.N != want {
					t.Errorf("the badge counts %d, want %d", p.N, want)
				}
			}
		})
	}
}
