package manual

// verdict_db_test.go -- M17-50 on real Postgres: the manual record's verdict as Record writes it, the partner
// venue's gates, the refusal trail (ADR 0037 §4, §10 criterion 5) and the ledger's three states of a pending
// manual record (ADR 0037 §9 question 2 (a): awaiting while it waits, worked once approved, not counted once
// rejected).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/fixtures"
)

// admin adds a login of KM: role and mode ("locations" narrows an 'all' manager; no actor needed), active or not.
func (w *manualWorld) admin(role, mode, status string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	if mode == "" {
		mode = "all"
	}
	// One plain INSERT of a fresh row, the mode in it (cmd/opadmin TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-50', $3, $4, $5, $6, $7)`,
		id, w.km, "m1750-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, status, mode)
	if mode == "locations" {
		scopeTo(w.t, w.ctx, w.owner, w.km, id, w.employee)
	}
	return id
}

// person adds a KM employee at the same home as w.employee, linked to admin when admin is not uuid.Nil.
func (w *manualWorld) person(linkTo uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	// Born linked, as the business's owner (M17-51: 00135 refuses a link no owner wrote, the carry aside).
	var link *uuid.UUID
	if linkTo != uuid.Nil {
		link = &linkTo
	}
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	// 00135's born arm (M17-51 round 1): a row born linked is the carry or an owner's act -- this business's owner
	// marks the transaction first.
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1::uuid::text, true),
	        set_config('tappa.admin_actor', (SELECT id::text FROM admin_users WHERE tenant_id = $1::uuid AND role = 'owner'
	                                          AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1), true)`, w.km); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, admin_user_id)
	        SELECT $1, tenant_id, location_id, 'M17-50 Person', 'active', now(), $3 FROM employees WHERE id = $2`, id, w.employee, link); err != nil {
		w.t.Fatalf("a linked person: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *manualWorld) manualRowsOf(person uuid.UUID) int64 {
	return w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND employee_id = $2 AND channel = 'manual'`, w.km, person)
}

func (w *manualWorld) trailOf(action string, target uuid.UUID) []map[string]any {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT detail FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 ORDER BY at`, w.km, action, target.String())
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
	return out
}

func (w *manualWorld) verdictOf(id uuid.UUID) (verdict string, queued bool) {
	w.t.Helper()
	if err := w.owner.QueryRow(w.ctx, `SELECT verdict, queued FROM transactions WHERE id = $1`, id).Scan(&verdict, &queued); err != nil {
		w.t.Fatal(err)
	}
	return verdict, queued
}

// TestManualVerdictDB_HeadOfficeWritesOkTheRestWaits: Record writes the rule's verdict (queued with it): an owner's
// and a head-office manager's record 'ok' as before; a branch manager's, a "send for review" and a linked
// manager's own record 'flag'; a linked owner's own record 'ok' with self_decided in its trail row, and no other
// record's trail row carries the stamp. A writer that is no active membership of the business is refused and
// nothing is written (the trigger's belt is managerlink_test's).
func TestManualVerdictDB_HeadOfficeWritesOkTheRestWaits(t *testing.T) {
	w := newManualWorld(t)
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	disabled := w.admin("manager", "all", "disabled")
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	tests := []struct {
		name    string
		by      uuid.UUID
		person  uuid.UUID
		hold    bool
		verdict string
		self    bool
	}{
		{"an owner", w.kmAdmin, w.person(uuid.Nil), false, "ok", false},
		{"a head-office manager", head, w.person(uuid.Nil), false, "ok", false},
		{"a branch manager", branch, w.person(uuid.Nil), false, "flag", false},
		{"an owner sends it for review", w.kmAdmin, w.person(uuid.Nil), true, "flag", false},
		{"a head-office manager sends it for review", head, w.person(uuid.Nil), true, "flag", false},
		{"a linked head-office manager's own record", head, w.person(head), false, "flag", false},
		{"a linked branch manager's own record", branch, w.person(branch), false, "flag", false},
		{"a linked owner's own record", w.kmAdmin, w.person(w.kmAdmin), false, "ok", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: tc.person, EnteredBy: tc.by, Direction: In, At: at, HoldForReview: tc.hold})
			if err != nil {
				t.Fatalf("Record: %v", err)
			}
			verdict, queued := w.verdictOf(rec.ID)
			if verdict != tc.verdict || queued != (tc.verdict == "flag") || rec.Verdict != tc.verdict || rec.SelfDecided != tc.self {
				t.Errorf("written %s queued=%v (answered %s, self %v), want %s queued=%v self %v", verdict, queued, rec.Verdict, rec.SelfDecided,
					tc.verdict, tc.verdict == "flag", tc.self)
			}
			trail := w.trailOf(Action, tc.person)
			if len(trail) != 1 {
				t.Fatalf("%d record.entered rows, want 1", len(trail))
			}
			if got, _ := trail[0]["self_decided"].(bool); got != tc.self {
				t.Errorf("record.entered self_decided = %v, want %v (detail %v)", trail[0]["self_decided"], tc.self, trail[0])
			}
			if got, _ := trail[0]["held_for_review"].(bool); got != tc.hold {
				t.Errorf("record.entered held_for_review = %v, want %v", trail[0]["held_for_review"], tc.hold)
			}
		})
	}
	for _, c := range []struct {
		name string
		by   uuid.UUID
	}{{"a disabled manager", disabled}, {"no membership", uuid.New()}} {
		p := w.person(uuid.Nil)
		if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: p, EnteredBy: c.by, Direction: In, At: at}); !errors.Is(err, ErrWriterUnresolved) {
			t.Errorf("%s writes: %v, want ErrWriterUnresolved", c.name, err)
		}
		if n := w.manualRowsOf(p); n != 0 {
			t.Errorf("%s: %d records written", c.name, n)
		}
	}
}

// TestManualVerdictDB_APartnerVenueIsOkOrNothing (open topic 16 -> (a)): at KF's venue a branch manager's record
// and a "send for review" are refused; a linked head-office manager's own record is refused, nothing written, and
// the attempt leaves exactly one record.entry_refused row (written after the rollback, naming the person, the
// direction, the instant, the path, the domain layer, and no note); CONTROLS: the same manager's record of
// another passes 'ok', and a linked owner's own record passes 'ok' with self_decided.
func TestManualVerdictDB_APartnerVenueIsOkOrNothing(t *testing.T) {
	w := newManualWorld(t)
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	entry := func(person, by uuid.UUID, hold bool) Entry {
		return Entry{TenantID: w.km, EmployeeID: person, EnteredBy: by, Direction: Out, At: at, SiteLocationID: w.kfVenue,
			HoldForReview: hold, Note: "a note the trail must not carry"}
	}
	for _, c := range []struct {
		name   string
		e      Entry
		want   error
		trails int
	}{
		{"a branch manager", entry(w.person(uuid.Nil), branch, false), ErrBranchAtPartnerVenue, 0},
		{"a head-office manager sends it for review", entry(w.person(uuid.Nil), head, true), ErrNoHoldAtPartnerVenue, 0},
		{"an owner sends it for review", entry(w.person(uuid.Nil), w.kmAdmin, true), ErrNoHoldAtPartnerVenue, 0},
		{"a linked head-office manager's own record", entry(w.person(head), head, false), ErrOwnRecordAtPartnerVenue, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := w.rec.Record(w.ctx, c.e); !errors.Is(err, c.want) {
				t.Fatalf("Record: %v, want %v", err, c.want)
			}
			if n := w.manualRowsOf(c.e.EmployeeID); n != 0 {
				t.Errorf("%d records written", n)
			}
			refused := w.trailOf(ActionEntryRefused, c.e.EmployeeID)
			if len(refused) != c.trails {
				t.Fatalf("%d %s rows, want %d", len(refused), ActionEntryRefused, c.trails)
			}
			for _, d := range refused {
				if d["employee_id"] != c.e.EmployeeID.String() || d["direction"] != "out" || d["occurred_at"] != at.UTC().Format(time.RFC3339) ||
					d["path"] != "manual" || d["reason"] != "own_record_partner_venue" || d["layer"] != "domain" {
					t.Errorf("the refusal row's detail: %v", d)
				}
				if raw, _ := json.Marshal(d); strings.Contains(string(raw), "a note") {
					t.Errorf("the refusal row carries the note: %s", raw)
				}
			}
			if n := len(w.trailOf(Action, c.e.EmployeeID)); n != 0 {
				t.Errorf("%d record.entered rows for a refused record", n)
			}
		})
	}
	t.Run("CONTROL: the head-office manager's record of another", func(t *testing.T) {
		p := w.person(uuid.Nil)
		rec, err := w.rec.Record(w.ctx, entry(p, head, false))
		if err != nil || rec.Verdict != "ok" || rec.SelfDecided {
			t.Fatalf("Record: %+v %v, want ok", rec, err)
		}
	})
	t.Run("CONTROL: a linked owner's own record", func(t *testing.T) {
		p := w.person(w.kmAdmin)
		rec, err := w.rec.Record(w.ctx, entry(p, w.kmAdmin, false))
		if err != nil || rec.Verdict != "ok" || !rec.SelfDecided {
			t.Fatalf("Record: %+v %v, want ok and self_decided", rec, err)
		}
		trail := w.trailOf(Action, p)
		if len(trail) != 1 || trail[0]["self_decided"] != true || trail[0]["partner_venue"] != true {
			t.Errorf("record.entered: %v, want one row with self_decided and partner_venue", trail)
		}
	})
}

// TestManualVerdictDB_TheTriggersRefusalIsMappedAndTrailedAsTheDatabases: the domain's partner gate bypassed (the
// package-internal write path called directly), 00133's trigger refuses a linked head-office manager's own record
// at a partner's venue; the refusal maps by name to ErrOwnRecordAtPartnerVenue marked as the database's, nothing
// is written, and the refusal trail written from it says layer "database" -- one row.
func TestManualVerdictDB_TheTriggersRefusalIsMappedAndTrailedAsTheDatabases(t *testing.T) {
	w := newManualWorld(t)
	head := w.admin("manager", "all", "active")
	p := w.person(head)
	e := Entry{TenantID: w.km, EmployeeID: p, EnteredBy: head, Direction: In, At: time.Now().Add(-2 * time.Hour).Truncate(time.Minute), SiteLocationID: w.kfVenue}
	var out Recorded
	err := w.rec.data.WithTenant(w.ctx, w.km, func(ctx context.Context, tx pgx.Tx) error {
		return w.rec.recordAtPartner(ctx, tx, e, false, &out)
	})
	var db refusedByDatabase
	if !errors.Is(err, ErrOwnRecordAtPartnerVenue) || !errors.As(err, &db) {
		t.Fatalf("the direct write: %v, want ErrOwnRecordAtPartnerVenue from the database", err)
	}
	w.rec.trailRefusal(w.ctx, e, err)
	refused := w.trailOf(ActionEntryRefused, p)
	if len(refused) != 1 || refused[0]["layer"] != "database" {
		t.Errorf("the refusal rows: %v, want one with layer database", refused)
	}
	if n := w.manualRowsOf(p); n != 0 {
		t.Errorf("%d records written", n)
	}
}

// TestManualVerdictDB_APendingRecordAwaitsIsWorkedOnceApprovedAndUncountedOnceRejected measures ADR 0037 §9
// question 2 (a)'s three states on the record this card makes possible: an owner's 'ok' check-in and a branch
// manager's 'flag' checkout two hours later. While it waits it is in the queue and the badge's count of the
// "both" and "manual" classes and not of the tap class (nor of an unknown class), and the week's report holds the two hours as Awaiting, not Worked; an approval makes
// them Worked; in a second world a rejection makes them Refused, never Worked.
func TestManualVerdictDB_APendingRecordAwaitsIsWorkedOnceApprovedAndUncountedOnceRejected(t *testing.T) {
	for _, outcome := range []review.Outcome{review.Approved, review.Rejected} {
		t.Run(string(outcome), func(t *testing.T) {
			w := newManualWorld(t)
			branch := w.admin("manager", "locations", "active")
			head := w.admin("manager", "all", "active")
			var tz string
			if err := w.owner.QueryRow(w.ctx, `SELECT timezone FROM tenants WHERE id = $1`, w.km).Scan(&tz); err != nil {
				t.Fatal(err)
			}
			zone, err := time.LoadLocation(tz)
			if err != nil {
				t.Fatal(err)
			}
			in := time.Now().Add(-26 * time.Hour).Truncate(time.Hour)
			out := in.Add(2 * time.Hour)
			if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: w.employee, EnteredBy: w.kmAdmin, Direction: In, At: in}); err != nil {
				t.Fatal(err)
			}
			pending, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: w.employee, EnteredBy: branch, Direction: Out, At: out})
			if err != nil || pending.Verdict != "flag" {
				t.Fatalf("the branch manager's checkout: %+v %v, want flag", pending, err)
			}
			reader, err := ledger.NewReader(w.rec.data, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			for class, want := range map[ledger.ChannelClass]bool{ledger.ChannelsBoth: true, ledger.ChannelsManual: true, ledger.ChannelsTap: false, "": false} {
				q, err := reader.Queue(w.ctx, w.km, class, permission.ViewAll(), nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := slices.ContainsFunc(q.Records, func(r ledger.Record) bool { return r.ID == pending.ID }); got != want {
					t.Errorf("the %q queue shows the pending manual record: %v, want %v", class, got, want)
				}
			}
			// The badge's count (CountPendingFlagged) takes the same class: the pending manual record is one
			// for both and manual, none for the tap class (the world's only flag).
			for class, want := range map[ledger.ChannelClass]int{ledger.ChannelsBoth: 1, ledger.ChannelsManual: 1, ledger.ChannelsTap: 0, "": 0} {
				p, err := reader.Pending(w.ctx, w.km, class, permission.ViewAll())
				if err != nil {
					t.Fatal(err)
				}
				if p.N != want {
					t.Errorf("the %q badge counts %d pending flags, want %d", class, p.N, want)
				}
			}
			day := ledger.ReportFilter{View: permission.ViewAll(), Day: workweek.DateIn(in, zone)}
			hours, err := reader.Hours(w.ctx, w.km, day)
			if err != nil {
				t.Fatal(err)
			}
			if hours.Totals.Worked != 0 || hours.Totals.Awaiting != 2*time.Hour {
				t.Errorf("while it waits: worked %v awaiting %v, want 0 and 2h", hours.Totals.Worked, hours.Totals.Awaiting)
			}
			trail, err := audit.New(w.rec.data)
			if err != nil {
				t.Fatal(err)
			}
			rv, err := review.NewReviewer(w.rec.data, trail, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if err := rv.Record(w.ctx, review.Decision{TenantID: w.km, TransactionID: pending.ID, ReviewerID: head, Outcome: outcome, MayDecideManual: true}); err != nil {
				t.Fatalf("the head-office manager's %s: %v", outcome, err)
			}
			hours, err = reader.Hours(w.ctx, w.km, day)
			if err != nil {
				t.Fatal(err)
			}
			switch outcome {
			case review.Approved:
				if hours.Totals.Worked != 2*time.Hour || hours.Totals.Awaiting != 0 {
					t.Errorf("approved: worked %v awaiting %v, want 2h and 0", hours.Totals.Worked, hours.Totals.Awaiting)
				}
			default:
				if hours.Totals.Worked != 0 || hours.Totals.Awaiting != 0 || hours.Totals.Refused != 2*time.Hour {
					t.Errorf("rejected: worked %v awaiting %v refused %v, want 0, 0 and 2h", hours.Totals.Worked, hours.Totals.Awaiting, hours.Totals.Refused)
				}
			}
		})
	}
}

// TestManualVerdictDB_NoPendingManualDecisionReachesTheSitesProjection (open topic 16 -> (a)): the site's
// projection (site_punches, holding_feed) never receives a pending manual record's decision, because no pending
// manual row at a partner's venue is ever born -- the "send for review" and a branch manager's record there are
// refused, the database refuses the direct 'flag' row (manual_record_site_pending, managerlink_test) -- and a
// pending LOCAL manual row names no site. Measured: KF's site_punches before and after a branch manager's
// pending local record, its approval and its rejection, and the refused partner attempts -- unchanged. CONTROL:
// an owner's 'ok' record at KF's venue does reach it (the projection is live in this world).
func TestManualVerdictDB_NoPendingManualDecisionReachesTheSitesProjection(t *testing.T) {
	w := newManualWorld(t)
	branch := w.admin("manager", "locations", "active")
	head := w.admin("manager", "all", "active")
	site := func() int64 {
		return w.count(`SELECT count(*) FROM site_punches WHERE tenant_id = $1 AND employer_tenant_id = $2`, w.kf, w.km)
	}
	before := site()
	trail, err := audit.New(w.rec.data)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := review.NewReviewer(w.rec.data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-5 * time.Hour).Truncate(time.Minute)
	for i, outcome := range []review.Outcome{review.Approved, review.Rejected} {
		p := w.person(uuid.Nil)
		rec, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: p, EnteredBy: branch, Direction: In, At: at.Add(time.Duration(i) * time.Minute)})
		if err != nil || rec.Verdict != "flag" {
			t.Fatalf("the pending local record: %+v %v", rec, err)
		}
		if err := rv.Record(w.ctx, review.Decision{TenantID: w.km, TransactionID: rec.ID, ReviewerID: head, Outcome: outcome, MayDecideManual: true}); err != nil {
			t.Fatalf("%s: %v", outcome, err)
		}
	}
	for _, e := range []Entry{
		{TenantID: w.km, EmployeeID: w.person(uuid.Nil), EnteredBy: branch, Direction: In, At: at, SiteLocationID: w.kfVenue},
		{TenantID: w.km, EmployeeID: w.person(uuid.Nil), EnteredBy: head, Direction: In, At: at, SiteLocationID: w.kfVenue, HoldForReview: true},
	} {
		if _, err := w.rec.Record(w.ctx, e); err == nil {
			t.Fatalf("a pending record at the partner's venue was written")
		}
	}
	if after := site(); after != before {
		t.Errorf("KF's site_punches went from %d to %d with no partner record written", before, after)
	}
	if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: w.person(uuid.Nil), EnteredBy: w.kmAdmin, Direction: In, At: at, SiteLocationID: w.kfVenue}); err != nil {
		t.Fatal(err)
	}
	if after := site(); after != before+1 {
		t.Errorf("CONTROL: an owner's ok record at KF's venue: site_punches %d -> %d, want one more", before, after)
	}
}

// TestManualVerdictDB_PreviewTrailsAnOwnRecordRefusal (ADR 0037 §4; the panel's review step): Preview, the read
// the panel's review step makes before it mints a confirmation, refuses a linked head-office manager's own record
// at a partner venue and leaves exactly one record.entry_refused row (layer domain) -- on the panel path that
// row is the attempt's only trace, the form never reaching Record. Nothing is written. CONTROLS: Preview of the
// same manager's record of another, of a branch manager at the partner venue (a refusal, not one's own) and of
// an owner's own record write no refusal row; each Preview's verdict is the rule's.
func TestManualVerdictDB_PreviewTrailsAnOwnRecordRefusal(t *testing.T) {
	w := newManualWorld(t)
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	own := w.person(head)
	if _, err := w.rec.Preview(w.ctx, Entry{TenantID: w.km, EmployeeID: own, EnteredBy: head, Direction: In, At: at, SiteLocationID: w.kfVenue}); !errors.Is(err, ErrOwnRecordAtPartnerVenue) {
		t.Fatalf("Preview of the linked manager's own partner record: %v, want ErrOwnRecordAtPartnerVenue", err)
	}
	rows := w.trailOf(ActionEntryRefused, own)
	if len(rows) != 1 || rows[0]["reason"] != "own_record_partner_venue" || rows[0]["layer"] != "domain" || rows[0]["path"] != "manual" {
		t.Fatalf("the refusal rows after Preview: %v, want one (own_record_partner_venue, domain)", rows)
	}
	if n := w.manualRowsOf(own); n != 0 {
		t.Errorf("Preview wrote %d records", n)
	}
	for _, c := range []struct {
		name    string
		e       Entry
		verdict string
		err     error
	}{
		{"the manager's record of another", Entry{EmployeeID: w.person(uuid.Nil), EnteredBy: head, SiteLocationID: w.kfVenue}, "ok", nil},
		{"a branch manager at the partner venue", Entry{EmployeeID: w.person(uuid.Nil), EnteredBy: branch, SiteLocationID: w.kfVenue}, "", ErrBranchAtPartnerVenue},
		{"a branch manager at home", Entry{EmployeeID: w.person(uuid.Nil), EnteredBy: branch}, "flag", nil},
		{"an owner's own record", Entry{EmployeeID: w.person(w.kmAdmin), EnteredBy: w.kmAdmin}, "ok", nil},
	} {
		c.e.TenantID, c.e.Direction, c.e.At = w.km, In, at
		v, err := w.rec.Preview(w.ctx, c.e)
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) || v.Value != c.verdict {
			t.Errorf("CONTROL %s: %q %v, want %q %v", c.name, v.Value, err, c.verdict, c.err)
		}
		if n := len(w.trailOf(ActionEntryRefused, c.e.EmployeeID)); n != 0 {
			t.Errorf("CONTROL %s: %d refusal rows", c.name, n)
		}
	}
}

// TestManualVerdictDB_MustApproveRefusesBeforeTheDatabase (a claim's approval, the manual layer): an Entry that
// must be written 'ok' by a writer the rule would write 'flag' for -- a branch manager, a linked head-office
// manager's own record -- is refused by THIS package (ErrNotApprover, ErrOwnRecord), not by 00133's trigger
// (RefusedByDatabase false: no INSERT was sent), and nothing is written. CONTROL: a head-office manager's
// MustApprove record is written 'ok'.
func TestManualVerdictDB_MustApproveRefusesBeforeTheDatabase(t *testing.T) {
	w := newManualWorld(t)
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	for _, c := range []struct {
		name   string
		by     uuid.UUID
		person uuid.UUID
		want   error
	}{
		{"a branch manager", branch, w.person(uuid.Nil), ErrNotApprover},
		{"a linked head-office manager's own record", head, w.person(head), ErrOwnRecord},
	} {
		_, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: c.person, EnteredBy: c.by, Direction: In, At: at, MustApprove: true})
		if !errors.Is(err, c.want) || RefusedByDatabase(err) {
			t.Errorf("%s: %v (database's: %v), want %v from this package", c.name, err, RefusedByDatabase(err), c.want)
		}
		if n := w.manualRowsOf(c.person); n != 0 {
			t.Errorf("%s: %d records written", c.name, n)
		}
	}
	rec, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: w.person(uuid.Nil), EnteredBy: head, Direction: In, At: at, MustApprove: true})
	if err != nil || rec.Verdict != "ok" {
		t.Errorf("CONTROL: a head-office manager's MustApprove record: %+v %v, want ok", rec, err)
	}
}

// scopeTo gives a fresh 'locations' manager the person's home venue (M17-04: since 00136 a scopeless branch manager
// sees no branch, and these tests mean one who sees the person's).
func scopeTo(t *testing.T, ctx context.Context, owner *pgx.Conn, tenantID, manager, employee uuid.UUID) {
	t.Helper()
	var by uuid.UUID
	var home *uuid.UUID
	if err := owner.QueryRow(ctx, `SELECT (SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1),
	        (SELECT location_id FROM employees WHERE tenant_id = $1 AND id = $2)`, tenantID, employee).Scan(&by, &home); err != nil {
		t.Fatalf("the owner and the person's home: %v", err)
	}
	if home == nil {
		t.Fatal("PREMISE: the person has no home venue to scope a branch manager to")
	}
	if err := giveScopeAs(ctx, owner, tenantID, manager, by, *home); err != nil {
		t.Fatal(err)
	}
}

// TestManualRecordDB_AnotherBranchsPersonIsAnUnknownEmployee (M17-04, ADR 0052 Ç1): a branch manager's hand-typed
// record of a person of ANOTHER branch is ErrUnknownEmployee -- the answer a person who does not exist gets -- and
// nothing is written: no record, no audit row. CONTROL: a branch manager of the person's branch writes it ('flag').
func TestManualRecordDB_AnotherBranchsPersonIsAnUnknownEmployee(t *testing.T) {
	w := newManualWorld(t)
	var elsewhere uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-04 elsewhere') RETURNING id`, w.km).Scan(&elsewhere); err != nil {
		t.Fatal(err)
	}
	stranger := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status) VALUES ($1, $2, 'M17-04', $3, $4, 'manager', 'active')`,
		stranger, w.km, "m1704-"+stranger.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.km, stranger, w.kmAdmin, elsewhere); err != nil {
		t.Fatal(err)
	}
	person := w.person(uuid.Nil)
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	rows := func() int64 {
		return w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND employee_id = $2`, w.km, person)
	}
	trail := func() int64 {
		return w.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND actor_id = $2`, w.km, stranger)
	}
	if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: person, EnteredBy: stranger, Direction: In, At: at}); !errors.Is(err, ErrUnknownEmployee) {
		t.Fatalf("another branch's person: %v, want ErrUnknownEmployee", err)
	}
	if n, a := rows(), trail(); n != 0 || a != 0 {
		t.Errorf("the refusal wrote %d records and %d audit rows", n, a)
	}
	branch := w.admin("manager", "locations", "active")
	rec, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: person, EnteredBy: branch, Direction: In, At: at})
	if err != nil || rec.Verdict != "flag" {
		t.Errorf("CONTROL: the person's branch manager: %+v %v, want a 'flag' record", rec, err)
	}
}

// giveScopeAs gives manager the listed branches in one transaction of conn, marked with owner as its actor (the
// _test.go exemption of redline R5d; test/fixtures GiveScope writes the rows).
func giveScopeAs(ctx context.Context, conn *pgx.Conn, tenantID, manager, owner uuid.UUID, locations ...uuid.UUID) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, owner.String()); err != nil {
		return err
	}
	if err := fixtures.GiveScope(ctx, tx, tenantID, manager, owner, locations...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TestManualRecordDB_BothHalvesOfTheBranchRule (M17-04, ADR 0052 Ç1's one rule): a branch manager's hand-typed record
// needs the venue it is filed at AND the person's unit in the record's week in scope. The branch manager is the home
// venue's:
//   - the UNIT half: a person whose profile venue is home but whose unit has been another venue since 2020 is
//     ErrUnknownEmployee, nothing written (the profile alone would have allowed it);
//   - the VENUE half: a person with no profile venue whose unit is home, filed at another venue, is ErrUnknownEmployee;
//     filed at home it is written ('flag', the CONTROL).
func TestManualRecordDB_BothHalvesOfTheBranchRule(t *testing.T) {
	w := newManualWorld(t)
	var home, elsewhere uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT location_id FROM employees WHERE id = $1`, w.employee).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-04 elsewhere') RETURNING id`, w.km).Scan(&elsewhere); err != nil {
		t.Fatal(err)
	}
	moved := w.person(uuid.Nil)
	floating := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, external_ref, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-04 Floating', 'active', now())`,
		floating, w.km, "m1704-"+floating.String()[:8])
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1::uuid::text, true), set_config('tappa.admin_actor', $2, true)`, w.km, w.kmAdmin.String()); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct{ who, venue uuid.UUID }{{moved, elsewhere}, {floating, home}} {
		if _, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
		                             VALUES ($1, $2, $3, '2020-01-06', $4)`, w.km, u.who, u.venue, w.kmAdmin); err != nil {
			t.Fatalf("a unit row: %v", err)
		}
	}
	if err := tx.Commit(w.ctx); err != nil {
		t.Fatal(err)
	}
	branch := w.admin("manager", "locations", "active")
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	written := func(person uuid.UUID) int64 {
		return w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND employee_id = $2`, w.km, person)
	}
	if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: moved, EnteredBy: branch, Direction: In, At: at}); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("the unit half: a home-profile person whose unit is elsewhere: %v, want ErrUnknownEmployee", err)
	}
	if _, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: floating, EnteredBy: branch, Direction: In, At: at, LocationID: elsewhere}); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("the venue half: a home-unit person filed elsewhere: %v, want ErrUnknownEmployee", err)
	}
	if n, m := written(moved), written(floating); n+m != 0 {
		t.Errorf("the refusals wrote %d + %d records", n, m)
	}
	rec, err := w.rec.Record(w.ctx, Entry{TenantID: w.km, EmployeeID: floating, EnteredBy: branch, Direction: In, At: at, LocationID: home})
	if err != nil || rec.Verdict != "flag" {
		t.Errorf("CONTROL: a home-unit person filed at home: %+v %v, want a 'flag' record", rec, err)
	}
}
