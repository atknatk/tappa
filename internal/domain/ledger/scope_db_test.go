package ledger

// scope_db_test.go -- M17-04 on real Postgres (docs/plan/m17-ik.md M17-04, ADR 0052 Ç1): every panel read of this
// package filters by the request's View INSIDE its statement, before the LIMIT. Two branches A and B; a person of
// each; one flagged check-in of A's person at A, one of B's at B, one of A's person at B and one of B's person at A
// (a punch at another branch: its punch location and the person's home disagree, so a branch manager of neither
// reads it -- R1, the writes' one rule -- only head office does); and thirty flagged rows of B's person on each side of A's row, so a
// filter applied after the page's LIMIT (25) would lose A's row and a filter in the statement does not.

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

type scopeWorld struct {
	r              *Reader
	tenant         uuid.UUID
	a, b           uuid.UUID // venues
	pa, pb         uuid.UUID // people, home a and b
	ra, rb, rx, rz uuid.UUID // pa at a, pb at b, pa at b, pb at a
	day            Date
}

func newScopeWorld(t *testing.T) *scopeWorld {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping (real Postgres required)")
	}
	ctx := context.Background()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	r, err := NewReader(data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	w := &scopeWorld{r: r, tenant: uuid.New(), a: uuid.New(), b: uuid.New(), pa: uuid.New(), pb: uuid.New(),
		day: Date{Year: 2026, Month: time.June, Day: 3}}
	noon := time.Date(2026, time.June, 3, 12, 0, 0, 0, zone)
	if err := data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		for _, s := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'Scope Probe Ltd', $2, 'bar', 'single', $3)`,
				[]any{w.tenant, "VAT-" + w.tenant.String(), maltaTenantZone}},
			{`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $3, 'Branch A'), ($2, $3, 'Branch B')`, []any{w.a, w.b, w.tenant}},
			{`INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $3, $4, 'Person A', 'active'), ($2, $3, $5, 'Person B', 'active')`,
				[]any{w.pa, w.pb, w.tenant, w.a, w.b}},
			// The crowd: thirty of B's on each side of A's row, the same day.
			{`INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust)
			  SELECT $1, $2, $3, 'in', $4::timestamptz + make_interval(mins => g), 'flag', 'nfc', 20
			    FROM generate_series(-90, 90, 3) AS g WHERE g <> 0`, []any{w.tenant, w.pb, w.b, noon}},
		} {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		// The three rows the test names (tappa_app writes no transactions.id: RETURNING gives it).
		for _, r := range []struct {
			into          *uuid.UUID
			person, venue uuid.UUID
			after         time.Duration
		}{{&w.ra, w.pa, w.a, 0}, {&w.rb, w.pb, w.b, 0}, {&w.rx, w.pa, w.b, time.Minute}, {&w.rz, w.pb, w.a, 2 * time.Minute}} {
			if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust)
			                            VALUES ($1, $2, $3, 'in', $4, 'flag', 'nfc', 20) RETURNING id`,
				w.tenant, r.person, r.venue, noon.Add(r.after)).Scan(r.into); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	return w
}

func idsOf[T any](rows []T, id func(T) uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		out = append(out, id(r))
	}
	return out
}

// TestScopeFilterDB_EveryReadOfTheViewIsFilteredBeforeItsLimit: for the day's records (The Pass and the
// transactions list), the review queue and its badge, the people list, one person's recent taps and the open
// check-ins of the anomaly screen: head office reads every row; a branch manager of A reads A's person's punches at
// A and nothing else -- never B's, never A's person at B, and A's row although sixty of B's surround it; the empty
// view (no branch selected) reads nothing. The CONTROL is head office's read of the same rows.
func TestScopeFilterDB_EveryReadOfTheViewIsFilteredBeforeItsLimit(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	recID := func(r Record) uuid.UUID { return r.ID }
	for _, c := range []struct {
		name  string
		view  permission.View
		check func(t *testing.T, got []uuid.UUID, what string)
	}{
		{"head office", permission.ViewAll(), func(t *testing.T, got []uuid.UUID, what string) {
			if what == "people" {
				if !slices.Contains(got, w.pa) || !slices.Contains(got, w.pb) {
					t.Errorf("head office's %s: %v, want both people", what, got)
				}
				return
			}
			if !slices.Contains(got, w.rb) && !slices.Contains(got, w.ra) {
				t.Errorf("CONTROL: head office's %s holds neither branch's row: %v", what, got)
			}
		}},
		{"branch A", permission.ViewOf(w.a), func(t *testing.T, got []uuid.UUID, what string) {
			want := []uuid.UUID{w.ra}
			if what == "people" {
				want = []uuid.UUID{w.pa}
			}
			if !slices.Equal(got, want) {
				t.Errorf("branch A's %s: %v, want exactly %v", what, got, want)
			}
		}},
		{"no branch", permission.View{}, func(t *testing.T, got []uuid.UUID, what string) {
			if len(got) != 0 {
				t.Errorf("the empty view's %s: %v, want nothing", what, got)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			day, err := w.r.Day(ctx, w.tenant, Filter{Date: w.day, View: c.view})
			if err != nil {
				t.Fatalf("Day: %v", err)
			}
			if c.name == "branch A" || c.name == "no branch" {
				c.check(t, idsOf(day.Records, recID), "day")
			}
			queue, err := w.r.Queue(ctx, w.tenant, ChannelsBoth, c.view, nil)
			if err != nil {
				t.Fatalf("Queue: %v", err)
			}
			if c.name != "head office" {
				c.check(t, idsOf(queue.Records, recID), "review queue")
			} else if len(queue.Records) != QueuePageSize || queue.Next == nil {
				t.Errorf("CONTROL: head office's queue holds %d rows (next %v), want a full page and more", len(queue.Records), queue.Next)
			}
			pending, err := w.r.Pending(ctx, w.tenant, ChannelsBoth, c.view)
			if err != nil {
				t.Fatalf("Pending: %v", err)
			}
			switch c.name {
			case "head office":
				if pending.N != 64 {
					t.Errorf("head office's badge: %d, want 64", pending.N)
				}
			case "branch A":
				if pending.N != 1 {
					t.Errorf("branch A's badge: %d, want 1 (B's sixty-one, A's person at B and B's person at A are not A's)", pending.N)
				}
			default:
				if pending.N != 0 {
					t.Errorf("the empty view's badge: %d, want 0", pending.N)
				}
			}
			roster, err := w.r.Roster(ctx, w.tenant, RosterFilter{View: c.view})
			if err != nil {
				t.Fatalf("Roster: %v", err)
			}
			c.check(t, idsOf(roster.People, func(p Person) uuid.UUID { return p.ID }), "people")
			strip := w.r.RecentTaps(ctx, w.tenant, w.pa, c.view)
			switch c.name {
			case "head office":
				if len(strip.Taps) != 2 {
					t.Errorf("head office's strip of A's person: %d taps, want 2", len(strip.Taps))
				}
			case "branch A":
				if len(strip.Taps) != 1 {
					t.Errorf("branch A's strip of A's person: %d taps, want 1 (not the punch at B)", len(strip.Taps))
				}
			default:
				if len(strip.Taps) != 0 {
					t.Errorf("the empty view's strip: %d taps, want 0", len(strip.Taps))
				}
			}
			odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: w.day, View: c.view})
			if err != nil {
				t.Fatalf("Anomalies: %v", err)
			}
			for _, o := range odd.Open {
				if c.name != "head office" && (o.ID == w.rb || o.ID == w.rx || o.ID == w.rz || o.LocationName == "Branch B") {
					t.Errorf("%s's open check-ins hold another branch's row %v", c.name, o)
				}
			}
		})
	}
}

// TestScopeFilterDB_TheRollTheClaimsAndTheirBadgeFollowTheView: the same two branches, one week later -- a closed
// 8-hour pair for A's person at A, for B's person at B, for A's person at B and for B's person at A (The Roll); the
// next week an open check-in of each with a claim on it (the claim queue and the badge's claim figure). Head office
// reads all four of each; a branch manager of A reads A's person's at A alone (A's person's hours at B and B's
// person's at A are not A's: R1, both halves -- audit round 2); the empty view reads nothing.
func TestScopeFilterDB_TheRollTheClaimsAndTheirBadgeFollowTheView(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	rollDay := Date{Year: 2026, Month: time.June, Day: 11}
	start := time.Date(2026, time.June, 11, 9, 0, 0, 0, zone)
	claimDay := time.Date(2026, time.June, 18, 9, 0, 0, 0, zone)
	dayStart := func(at time.Time) time.Time {
		return time.Date(at.Year(), at.Month(), at.Day(), 5, 0, 0, 0, zone)
	}
	claims := map[uuid.UUID]uuid.UUID{} // claim -> its person
	var claimA uuid.UUID
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		for i, p := range []struct{ person, venue uuid.UUID }{{w.pa, w.a}, {w.pb, w.b}, {w.pa, w.b}, {w.pb, w.a}} {
			in := start.Add(time.Duration(i) * 24 * time.Hour)
			for _, half := range []struct {
				typ string
				at  time.Time
			}{{"in", in}, {"out", in.Add(8 * time.Hour)}} {
				if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
				                          VALUES ($1, $2, $3, $4, $5, 'ok', 'nfc', 100, $6)`,
					w.tenant, p.person, p.venue, half.typ, half.at, dayStart(in)); err != nil {
					return err
				}
			}
			var anchor uuid.UUID
			at := claimDay.Add(time.Duration(i) * 24 * time.Hour)
			if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
			                           VALUES ($1, $2, $3, 'in', $4, 'ok', 'nfc', 100, $5) RETURNING id`,
				w.tenant, p.person, p.venue, at, dayStart(at)).Scan(&anchor); err != nil {
				return err
			}
			var id uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at)
			                           VALUES ($1, $2, $3, 'out', $4) RETURNING id`, w.tenant, p.person, anchor, at.Add(8*time.Hour)).Scan(&id); err != nil {
				return err
			}
			claims[id] = p.person
			if i == 0 {
				claimA = id
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	for _, c := range []struct {
		name        string
		view        permission.View
		claims      int
		hours       map[uuid.UUID]time.Duration
		claimIsOnly uuid.UUID
	}{
		{"head office", permission.ViewAll(), 4, map[uuid.UUID]time.Duration{w.pa: 16 * time.Hour, w.pb: 16 * time.Hour}, uuid.Nil},
		{"branch A", permission.ViewOf(w.a), 1, map[uuid.UUID]time.Duration{w.pa: 8 * time.Hour}, claimA},
		{"no branch", permission.View{}, 0, map[uuid.UUID]time.Duration{}, uuid.Nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			q, err := w.r.Claims(ctx, w.tenant, c.view)
			if err != nil || !q.Queried {
				t.Fatalf("Claims: %v", err)
			}
			if len(q.Claims) != c.claims || (c.claimIsOnly != uuid.Nil && q.Claims[0].ID != c.claimIsOnly) {
				t.Errorf("%s's claim queue: %d claims %v, want %d", c.name, len(q.Claims), idsOf(q.Claims, func(p PendingClaim) uuid.UUID { return p.ID }), c.claims)
			}
			pending, err := w.r.Pending(ctx, w.tenant, ChannelsBoth, c.view)
			if err != nil || !pending.Claims.Queried || pending.Claims.N != c.claims {
				t.Errorf("%s's badge counts %+v claims (%v), want %d", c.name, pending.Claims, err, c.claims)
			}
			roll, err := w.r.Hours(ctx, w.tenant, ReportFilter{Day: rollDay, View: c.view})
			if err != nil {
				t.Fatalf("Hours: %v", err)
			}
			got := map[uuid.UUID]time.Duration{}
			for _, p := range roll.People {
				got[p.EmployeeID] = p.Worked
			}
			if len(got) != len(c.hours) {
				t.Errorf("%s's Roll: %v, want %v", c.name, got, c.hours)
			}
			for id, want := range c.hours {
				if got[id] != want {
					t.Errorf("%s's Roll: %v worked %v, want %v", c.name, id, got[id], want)
				}
			}
		})
	}
}

// TestScopeFilterDB_EveryCounterFollowsThePunchRule (M17-04 audit O1): the counts and the grouped lists -- the day's
// verdict tally, the people tally, the floor, and the Odd shapes window's totals, people, venues, pairs and masked
// check-ins -- read a branch manager's punches only (the punch at a venue of the view AND the person's home in it).
// The world above plus a second person of each branch (pa2 home A, pb2 home B) and, in the window's week:
//   - on Monday and Tuesday: pa and pa2 tap at A 5 s apart (a pair, A's); pb and pb2 at B (B's) and at A (B's people
//     at A: a PLACE filter would count them for A, the punch rule does not);
//   - on Thursday 08:00 pb checks in at A, 09:00 pa2 at A and pb2 at B (the floor at Thursday noon);
//   - the next week a practice row of pa2 and of pb2, so each one's earlier check-ins are masked.
//
// Each of these rows carries distance-only evidence (GPS matched, IP not), so the people list has them. A branch
// manager of A reads A's people at A alone, and its positive control is never zero; head office reads more.
func TestScopeFilterDB_EveryCounterFollowsThePunchRule(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	pa2, pb2 := uuid.New(), uuid.New()
	at := func(day, hh, mm, ss int) time.Time { return time.Date(2026, time.June, day, hh, mm, ss, 0, zone) }
	type row struct {
		person, venue uuid.UUID
		at            time.Time
		practice      bool
	}
	var rows []row
	for _, d := range []int{1, 2} {
		rows = append(rows,
			row{w.pa, w.a, at(d, 8, 0, 0), false}, row{pa2, w.a, at(d, 8, 0, 5), false},
			row{w.pb, w.b, at(d, 8, 0, 0), false}, row{pb2, w.b, at(d, 8, 0, 5), false},
			row{w.pb, w.a, at(d, 10, 0, 0), false}, row{pb2, w.a, at(d, 10, 0, 5), false})
	}
	rows = append(rows, row{w.pb, w.a, at(4, 8, 0, 0), false}, row{pa2, w.a, at(4, 9, 0, 0), false}, row{pb2, w.b, at(4, 9, 0, 0), false},
		row{pa2, w.a, at(9, 9, 0, 0), true}, row{pb2, w.b, at(9, 9, 0, 0), true})
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $3, $4, 'Person A2', 'active'), ($2, $3, $5, 'Person B2', 'active')`,
			pa2, pb2, w.tenant, w.a, w.b); err != nil {
			return err
		}
		for _, r := range rows {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, ip_match, gps_match, practice)
			                          VALUES ($1, $2, $3, 'in', $4, 'ok', 'nfc', 50, false, true, $5)`, w.tenant, r.person, r.venue, r.at, r.practice); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	w.r.now = func() time.Time { return at(4, 12, 0, 0) }

	type reading struct {
		tally, roster, floor, records, masked int
		people, venues                        []uuid.UUID
		pairs                                 []string
		lastTap                               time.Time // pa's, on the people list
	}
	read := func(t *testing.T, view permission.View) reading {
		t.Helper()
		var got reading
		day, err := w.r.Screen(ctx, w.tenant, Filter{Date: w.day, View: view})
		if err != nil || day.Tally.State != Measured {
			t.Fatalf("Screen (the day): %v, tally %+v", err, day.Tally)
		}
		got.tally = day.Tally.Records
		pass, err := w.r.Screen(ctx, w.tenant, Filter{View: view})
		if err != nil || pass.Floor.State != Measured {
			t.Fatalf("Screen (the Pass): %v, floor %+v", err, pass.Floor)
		}
		got.floor = pass.Floor.People
		roster, err := w.r.Roster(ctx, w.tenant, RosterFilter{View: view})
		if err != nil || roster.Tally.State != Measured {
			t.Fatalf("Roster: %v, tally %+v", err, roster.Tally)
		}
		got.roster = roster.Tally.Everyone.Total()
		for _, p := range roster.People {
			if p.ID == w.pa && p.LastTap != nil {
				got.lastTap = p.LastTap.At.In(zone)
			}
		}
		odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: w.day, View: view})
		if err != nil {
			t.Fatalf("Anomalies: %v", err)
		}
		got.records = odd.Totals.Records
		got.masked = odd.Masked.StillOpen + odd.Masked.ClosedByItsCheckout
		got.people = idsOf(odd.People, func(p AnomalyPerson) uuid.UUID { return p.EmployeeID })
		got.venues = idsOf(odd.Venues, func(v AnomalyVenue) uuid.UUID { return v.LocationID })
		for _, p := range odd.Pairs {
			two := []string{p.First, p.Second} // the pair's order is its ids', not its names'
			slices.Sort(two)
			got.pairs = append(got.pairs, two[0]+"+"+two[1]+"@"+p.Venue)
		}
		slices.SortFunc(got.people, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		slices.Sort(got.pairs)
		return got
	}
	sorted := func(ids ...uuid.UUID) []uuid.UUID {
		slices.SortFunc(ids, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		return ids
	}

	branch := read(t, permission.ViewOf(w.a))
	// A's people at A: ra; pa and pa2 on Monday and Tuesday; pa2 on Thursday. pa's last tap is ra (Wednesday noon at
	// A), not rx a minute later at B.
	want := reading{tally: 1, roster: 2, floor: 1, records: 6, masked: 3,
		people: sorted(w.pa, pa2), venues: []uuid.UUID{w.a}, pairs: []string{"Person A+Person A2@Branch A"},
		lastTap: at(3, 12, 0, 0)}
	if !reflect.DeepEqual(branch, want) {
		t.Errorf("branch A reads\n  %+v\nwant\n  %+v", branch, want)
	}
	head := read(t, permission.ViewAll())
	if head.tally <= want.tally || head.roster <= want.roster || head.floor <= want.floor || head.records <= want.records ||
		head.masked <= want.masked || len(head.people) <= len(want.people) || len(head.venues) <= len(want.venues) || len(head.pairs) <= len(want.pairs) {
		t.Errorf("CONTROL: head office reads no more than branch A: %+v", head)
	}
	if !head.lastTap.Equal(at(3, 12, 1, 0)) {
		t.Errorf("CONTROL: head office's last tap of pa is %v, want rx at B", head.lastTap)
	}
}

// TestScopeFilterDB_EveryOtherReadHasBothCases (M17-04 audit round 2, item 2): the reads the two tests above leave
// unpinned, each with its two cases where the punch rule applies -- (1) another branch's record is not read, (2)
// another branch's PERSON tapping at this branch's venue is not read -- and the place/person reads with case (1):
//   - the decision banner (GetTransactionReviewInView) and today's decided count (CountReviewsSince);
//   - Odd shapes' "check-in missing" list, its plaques (the punch rule since audit round 5), its rules,
//     its per-venue record count and its deletion requests;
//   - the week's practice taps (The Roll), whether the business has any record (the landing), the people list's
//     cursor anchor and one person's recent taps.
//
// The CONTROL of each is head office's read of the same rows.
func TestScopeFilterDB_EveryOtherReadHasBothCases(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hh int) time.Time { return time.Date(2026, time.June, day, hh, 0, 0, 0, zone) }
	dayStart := func(day int) time.Time { return time.Date(2026, time.June, day, 5, 0, 0, 0, zone) }
	plaque := func(venue uuid.UUID) string {
		uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
		if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: venue, Key: make([]byte, 44), LastCtr: 1000}); err != nil {
			t.Fatal(err)
		}
		return uid
	}
	c, d := uuid.New(), uuid.New() // venue C: only A's person taps there; venue D: nobody does
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $3, 'Branch C'), ($2, $3, 'Branch D')`, c, d, w.tenant)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tagA, tagB := plaque(w.a), plaque(w.b)
	admin := uuid.New()
	type tap struct {
		person, venue uuid.UUID
		tag, sid      string
		gap           int
	}
	sidAA, sidBB, sidBA, sidAB := "sys:probe-a-at-a", "sys:probe-b-at-b", "sys:probe-b-at-a", "sys:probe-a-at-b"
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Owner', $3, $4, 'owner')`,
			admin, w.tenant, "owner-"+admin.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53)); err != nil {
			return err
		}
		// Thursday: a tap of each shape on a plaque, each with a counter gap and its own rule.
		for i, x := range []tap{{w.pa, w.a, tagA, sidAA, 3}, {w.pb, w.b, tagB, sidBB, 4}, {w.pb, w.a, tagA, sidBA, 5}, {w.pa, w.b, tagB, sidAB, 6}} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_layer, matched_sid, policy_context)
			                          VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, 'guardrail', $7, jsonb_build_object('tap:ctrGap', $8::int))`,
				w.tenant, x.person, x.venue, x.tag, 1100+i, at(4, 8+i), x.sid, x.gap); err != nil {
				return err
			}
		}
		// The week before: A's person's earlier read of A's plaque -- a branch view measures a gap from the view's own
		// previous read (M17-04 audit round 6), so the Thursday read's gap needs one.
		if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust)
		                          VALUES ($1, $2, $3, $4, 1050, true, 'in', $5, 'ok', 'nfc', 100)`, w.tenant, w.pa, w.a, tagA, at(-3, 8)); err != nil {
			return err
		}
		// A's person once at C.
		if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust)
		                          VALUES ($1, $2, $3, 'in', $4, 'ok', 'nfc', 100)`, w.tenant, w.pa, c, at(4, 14)); err != nil {
			return err
		}
		// Friday: four checkouts with no check-in open for them (the last record of each is an earlier day's check-in
		// or a checkout).
		for _, x := range []struct {
			person, venue uuid.UUID
			hh            int
		}{{w.pa, w.a, 8}, {w.pb, w.b, 8}, {w.pb, w.a, 9}, {w.pa, w.b, 9}} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
			                          VALUES ($1, $2, $3, 'out', $4, 'ok', 'nfc', 100, $5)`, w.tenant, x.person, x.venue, at(5, x.hh), dayStart(5)); err != nil {
				return err
			}
		}
		// The next week: practice taps, A's person at A, B's at A and B's at B.
		for _, x := range []struct{ person, venue uuid.UUID }{{w.pa, w.a}, {w.pb, w.a}, {w.pb, w.b}} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, practice)
			                          VALUES ($1, $2, $3, 'in', $4, 'ok', 'nfc', 100, true)`, w.tenant, x.person, x.venue, at(10, 9)); err != nil {
				return err
			}
		}
		// Today: a decision on A's person at A, B's at B and B's at A; a deletion request of each person.
		for _, r := range []uuid.UUID{w.ra, w.rb, w.rz} {
			if _, err := tx.Exec(ctx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`,
				w.tenant, r, admin); err != nil {
				return err
			}
		}
		for _, p := range []uuid.UUID{w.pa, w.pb} {
			if _, err := tx.Exec(ctx, `INSERT INTO audit_log (tenant_id, action, target, detail) VALUES ($1, 'employee.deletion_requested', $2::text, '{}'::jsonb)`,
				w.tenant, p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	type reading struct {
		decided              int
		banner               map[uuid.UUID]bool
		inMissing            []string // "person@venue"
		plaques, sids        []string
		venueA               int
		deletions            []uuid.UUID
		practice             int
		anyAtC, anyAtD, anyA bool
		afterB               []uuid.UUID
		stripB               int
	}
	names := map[string]string{"Person A": "pa", "Person B": "pb"}
	read := func(t *testing.T, view permission.View) reading {
		t.Helper()
		var got reading
		q, err := w.r.Queue(ctx, w.tenant, ChannelsBoth, view, nil)
		if err != nil || !q.Decided.Queried {
			t.Fatalf("Queue: %v, decided %+v", err, q.Decided)
		}
		got.decided = q.Decided.N
		got.banner = map[uuid.UUID]bool{}
		for _, r := range []uuid.UUID{w.ra, w.rb, w.rz} {
			_, ok, err := w.r.Decision(ctx, w.tenant, r, view)
			if err != nil {
				t.Fatalf("Decision: %v", err)
			}
			got.banner[r] = ok
		}
		odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: w.day, View: view})
		if err != nil {
			t.Fatalf("Anomalies: %v", err)
		}
		for _, o := range odd.InMissing {
			got.inMissing = append(got.inMissing, names[o.EmployeeName]+"@"+o.LocationName)
		}
		slices.Sort(got.inMissing)
		for _, p := range odd.Plaques {
			got.plaques = append(got.plaques, p.TagUID)
		}
		slices.Sort(got.plaques)
		for _, r := range odd.Policies {
			if strings.HasPrefix(r.SID, "sys:probe-") {
				got.sids = append(got.sids, r.SID)
			}
		}
		slices.Sort(got.sids)
		for _, v := range odd.Venues {
			if v.LocationID == w.a {
				got.venueA = v.Records
			}
		}
		got.deletions = idsOf(odd.DeletionRequests, func(d AnomalyDeletionRequest) uuid.UUID { return d.EmployeeID })
		slices.SortFunc(got.deletions, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		roll, err := w.r.Hours(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 10}, View: view})
		if err != nil {
			t.Fatalf("Hours: %v", err)
		}
		got.practice = roll.PracticeTaps
		for _, x := range []struct {
			v    permission.View
			into *bool
		}{{permission.ViewOf(c), &got.anyAtC}, {permission.ViewOf(d), &got.anyAtD}, {view, &got.anyA}} {
			if view.All() {
				x.v = view
			}
			s, err := w.r.Screen(ctx, w.tenant, Filter{View: x.v})
			if err != nil || !s.History.Queried {
				t.Fatalf("Screen: %v, history %+v", err, s.History)
			}
			*x.into = s.History.Any
		}
		after := w.pb
		roster, err := w.r.Roster(ctx, w.tenant, RosterFilter{View: view, AfterID: &after})
		if err != nil {
			t.Fatalf("Roster: %v", err)
		}
		got.afterB = idsOf(roster.People, func(p Person) uuid.UUID { return p.ID })
		got.stripB = len(w.r.RecentTaps(ctx, w.tenant, w.pb, view).Taps)
		return got
	}

	head := read(t, permission.ViewAll())
	branch := read(t, permission.ViewOf(w.a))
	sortedIDs := func(ids ...uuid.UUID) []uuid.UUID {
		slices.SortFunc(ids, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		return ids
	}

	// The decided count and the banner: A's person at A alone (not B's at B, not B's person at A).
	if head.decided != 3 || branch.decided != 1 {
		t.Errorf("today's decided: head office %d (want 3), branch A %d (want 1)", head.decided, branch.decided)
	}
	if !head.banner[w.ra] || !head.banner[w.rb] || !head.banner[w.rz] {
		t.Errorf("CONTROL: head office's banners %v, want all three", head.banner)
	}
	if !branch.banner[w.ra] || branch.banner[w.rb] || branch.banner[w.rz] {
		t.Errorf("branch A's banners %v, want A's person at A alone", branch.banner)
	}
	// Check-in missing: A's person's checkout at A alone.
	if want := []string{"pa@Branch A"}; !slices.Equal(branch.inMissing, want) {
		t.Errorf("branch A's check-in missing: %v, want %v", branch.inMissing, want)
	}
	if len(head.inMissing) != 4 {
		t.Errorf("CONTROL: head office's check-in missing: %v, want four", head.inMissing)
	}
	// Plaques: the plaque at A (A's person's gap there), never B's.
	if !slices.Equal(branch.plaques, []string{tagA}) {
		t.Errorf("branch A's plaques: %v, want [%s]", branch.plaques, tagA)
	}
	if want := []string{tagA, tagB}; !slices.Equal(head.plaques, sortedStrings(want)) {
		t.Errorf("CONTROL: head office's plaques: %v, want both", head.plaques)
	}
	// Rules: A's person's at A alone.
	if !slices.Equal(branch.sids, []string{sidAA}) {
		t.Errorf("branch A's rules: %v, want [%s]", branch.sids, sidAA)
	}
	if len(head.sids) != 4 {
		t.Errorf("CONTROL: head office's rules: %v, want four", head.sids)
	}
	// The venue's count: head office's less B's person's three records at A (rz, Thursday's, Friday's).
	if branch.venueA == 0 || branch.venueA != head.venueA-3 {
		t.Errorf("venue A's records: branch A %d, head office %d -- want head office's less B's person's three", branch.venueA, head.venueA)
	}
	// Deletion requests: A's person alone.
	if !slices.Equal(branch.deletions, []uuid.UUID{w.pa}) || !slices.Equal(head.deletions, sortedIDs(w.pa, w.pb)) {
		t.Errorf("deletion requests: branch A %v, head office %v", branch.deletions, head.deletions)
	}
	// Practice taps: A's person at A alone.
	if branch.practice != 1 || head.practice != 3 {
		t.Errorf("practice taps: branch A %d (want 1), head office %d (want 3)", branch.practice, head.practice)
	}
	// Any record: at C only A's person has tapped (not C's person), at D nobody.
	if branch.anyAtC || branch.anyAtD || !branch.anyA {
		t.Errorf("any record: C %v, D %v (want false, false), A %v (want true)", branch.anyAtC, branch.anyAtD, branch.anyA)
	}
	if !head.anyA {
		t.Error("CONTROL: head office reads no record at all")
	}
	// The cursor: B's person is no anchor for branch A -- the first page, A's person.
	if !slices.Equal(branch.afterB, []uuid.UUID{w.pa}) {
		t.Errorf("branch A's page after B's person: %v, want the first page [%v]", branch.afterB, w.pa)
	}
	// B's person's strip: B's person tapped at A, and branch A reads none of it.
	if branch.stripB != 0 || head.stripB == 0 {
		t.Errorf("B's person's strip: branch A %d (want 0), head office %d", branch.stripB, head.stripB)
	}
}

func sortedStrings(s []string) []string {
	slices.Sort(s)
	return s
}

// TestScopeFilterDB_TheFilterOptionsFollowTheView (M17-04 audit round 3): the venue and department choices the day's
// records and the people list offer (the filters, the add form's venue, the card's placement) are the view's: a
// branch manager of A is offered A and A's department, never B or B's; head office is offered both (CONTROL).
func TestScopeFilterDB_TheFilterOptionsFollowTheView(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Skipf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	da, db := uuid.New(), uuid.New()
	if _, err := owner.Exec(ctx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $3, $4, 'Kitchen A'), ($2, $3, $5, 'Kitchen B')`,
		da, db, w.tenant, w.a, w.b); err != nil {
		t.Fatal(err)
	}
	optionIDs := func(o []Option) []uuid.UUID { return idsOf(o, func(x Option) uuid.UUID { return x.ID }) }
	for _, c := range []struct {
		name             string
		view             permission.View
		venues, kitchens []uuid.UUID
	}{
		{"head office", permission.ViewAll(), []uuid.UUID{w.a, w.b}, []uuid.UUID{da, db}},
		{"branch A", permission.ViewOf(w.a), []uuid.UUID{w.a}, []uuid.UUID{da}},
	} {
		day, err := w.r.Screen(ctx, w.tenant, Filter{Date: w.day, View: c.view})
		if err != nil {
			t.Fatal(err)
		}
		roster, err := w.r.Roster(ctx, w.tenant, RosterFilter{View: c.view})
		if err != nil {
			t.Fatal(err)
		}
		for what, o := range map[string]Options{"the day's records": day.Options, "the people list": roster.Options} {
			if got := sortedUUIDs(optionIDs(o.Locations)); !slices.Equal(got, sortedUUIDs(c.venues)) {
				t.Errorf("%s, %s: venues %v, want %v", c.name, what, got, sortedUUIDs(c.venues))
			}
			if got := sortedUUIDs(optionIDs(o.Departments)); !slices.Equal(got, sortedUUIDs(c.kitchens)) {
				t.Errorf("%s, %s: departments %v, want %v", c.name, what, got, sortedUUIDs(c.kitchens))
			}
		}
	}
}

func sortedUUIDs(ids []uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// TestScopeFilterDB_OddShapesPairInsideTheView (M17-04 audit round 4): the open check-ins, the masked tally and the
// checkouts with no check-in pair each row with the person's next (or previous) record -- and in a branch view only
// with a record the view shows. Three of A's people check in at A; after it, one checks out at B, one checks in at B,
// one does nothing. Three more check out at A; before it, one checked in at B, one checked out at B, one did nothing.
// The branch reads the three of each alike -- another branch's record neither closes a shown check-in nor opens a
// shown checkout, so it cannot be timed through them; head office reads the difference (CONTROL).
func TestScopeFilterDB_OddShapesPairInsideTheView(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hh int) time.Time { return time.Date(2026, time.June, day, hh, 0, 0, 0, zone) }
	bds := time.Date(2026, time.June, 16, 5, 0, 0, 0, zone)
	names := []string{"Odd P1", "Odd P2", "Odd P3", "Odd Q1", "Odd Q2", "Odd Q3", "Odd P4", "Odd Q4"}
	ids := make([]uuid.UUID, len(names))
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		row := func(person, venue uuid.UUID, kind string, hh int, practice bool) error {
			_, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start, practice)
			                        VALUES ($1, $2, $3, $4, $5, 'ok', 'nfc', 100, $6, $7)`, w.tenant, person, venue, kind, at(16, hh), bds, practice)
			return err
		}
		for i, n := range names {
			ids[i] = uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, $4, 'active')`,
				ids[i], w.tenant, w.a, n); err != nil {
				return err
			}
		}
		for _, r := range []struct {
			person   uuid.UUID
			venue    uuid.UUID
			kind     string
			hh       int
			practice bool
		}{
			{ids[0], w.a, "in", 9, false}, {ids[0], w.b, "out", 15, false}, {ids[0], w.a, "in", 20, true},
			{ids[1], w.a, "in", 9, false}, {ids[1], w.b, "in", 15, false}, {ids[1], w.a, "in", 20, true},
			{ids[2], w.a, "in", 9, false}, {ids[2], w.a, "in", 20, true},
			{ids[3], w.b, "in", 9, false}, {ids[3], w.a, "out", 17, false},
			{ids[4], w.b, "out", 9, false}, {ids[4], w.a, "out", 17, false},
			{ids[5], w.a, "out", 17, false},
			// P4: a check-in at A whose later training tap is at B -- maskable for head office, not for the branch.
			{ids[6], w.a, "in", 9, false}, {ids[6], w.b, "in", 20, true},
			// Q4: a checkout at A, a check-in at B, a checkout at A -- the 07:00 checkout written AFTER the 17:00 one
			// (below, its own transaction): with the day's check-in at B counted, the 17:00 one is an "extra" (not
			// listed); in the branch, which does not see it, an orphan.
			{ids[7], w.b, "in", 8, false}, {ids[7], w.a, "out", 17, false},
		} {
			if err := row(r.person, r.venue, r.kind, r.hh, r.practice); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
		                        VALUES ($1, $2, $3, 'out', $4, 'ok', 'nfc', 100, $5)`, w.tenant, ids[7], w.a, at(16, 7), bds)
		return err
	}); err != nil {
		t.Fatalf("seeding Q4's late-written checkout: %v", err)
	}
	type reading struct {
		open, inMissing []string // "name@venue"
		masked          MaskedOpenTally
	}
	read := func(view permission.View) reading {
		odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
		if err != nil {
			t.Fatal(err)
		}
		var got reading
		for _, o := range odd.Open {
			if strings.HasPrefix(o.EmployeeName, "Odd ") {
				got.open = append(got.open, o.EmployeeName+"@"+o.LocationName+" maskable="+strconv.FormatBool(o.WasMaskable))
			}
		}
		for _, o := range odd.InMissing {
			if strings.HasPrefix(o.EmployeeName, "Odd ") {
				got.inMissing = append(got.inMissing, o.EmployeeName+"@"+o.LocationName+" "+o.At.In(zone).Format("15:04"))
			}
		}
		slices.Sort(got.open)
		slices.Sort(got.inMissing)
		got.masked = odd.Masked
		return got
	}
	branch := read(permission.ViewOf(w.a))
	want := reading{open: []string{"Odd P1@Branch A maskable=true", "Odd P2@Branch A maskable=true", "Odd P3@Branch A maskable=true",
		"Odd P4@Branch A maskable=false"},
		inMissing: []string{"Odd Q1@Branch A 17:00", "Odd Q2@Branch A 17:00", "Odd Q3@Branch A 17:00", "Odd Q4@Branch A 07:00", "Odd Q4@Branch A 17:00"},
		masked:    MaskedOpenTally{StillOpen: 3}}
	if !slices.Equal(branch.open, want.open) || !slices.Equal(branch.inMissing, want.inMissing) || branch.masked != want.masked {
		t.Errorf("the branch reads %+v, want %+v -- another branch's record settled what the branch is shown", branch, want)
	}
	head := read(permission.ViewAll())
	switch {
	case slices.Contains(head.open, "Odd P1@Branch A maskable=true"):
		t.Errorf("CONTROL: head office reads P1's check-in open %v -- its checkout at B closes it", head.open)
	case !slices.Contains(head.open, "Odd P4@Branch A maskable=true"):
		t.Errorf("CONTROL: head office does not read P4's check-in maskable %v", head.open)
	case slices.Contains(head.inMissing, "Odd Q1@Branch A 17:00"):
		t.Errorf("CONTROL: head office reads Q1's checkout without a check-in %v -- its check-in at B opens it", head.inMissing)
	case head.masked.ClosedByItsCheckout == 0:
		t.Errorf("CONTROL: head office's masked tally %+v closes none", head.masked)
	}

	// TWO VENUES IN ONE VIEW (audit round 5): the chain is the view's, not the row's venue -- for a view of A and C, a
	// check-in at A is closed by a checkout at C, and a checkout at A closes a check-in at C. The view of A alone
	// leaves both unpaired (CONTROL).
	two := newScopeWorld(t)
	c := uuid.New()
	if err := two.r.data.WithTenant(ctx, two.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Branch C')`, c, two.tenant); err != nil {
			return err
		}
		r1, r2 := uuid.New(), uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $3, $4, 'Pair R1', 'active'), ($2, $3, $4, 'Pair R2', 'active')`,
			r1, r2, two.tenant, two.a); err != nil {
			return err
		}
		for _, r := range []struct {
			person, venue uuid.UUID
			kind          string
			hh            int
		}{{r1, two.a, "in", 9}, {r1, c, "out", 17}, {r2, c, "in", 9}, {r2, two.a, "out", 17}} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
			                          VALUES ($1, $2, $3, $4, $5, 'ok', 'nfc', 100, $6)`, two.tenant, r.person, r.venue, r.kind, at(16, r.hh), bds); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding the two venues: %v", err)
	}
	pairs := func(view permission.View) (open, inMissing int) {
		odd, err := two.r.Anomalies(ctx, two.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range odd.Open {
			if strings.HasPrefix(o.EmployeeName, "Pair ") {
				open++
			}
		}
		for _, o := range odd.InMissing {
			if strings.HasPrefix(o.EmployeeName, "Pair ") {
				inMissing++
			}
		}
		return open, inMissing
	}
	if open, inMissing := pairs(permission.ViewOf(two.a, c)); open != 0 || inMissing != 0 {
		t.Errorf("a view of A and C reads %d open check-ins and %d checkouts without one, want two pairs", open, inMissing)
	}
	if open, inMissing := pairs(permission.ViewOf(two.a)); open != 1 || inMissing != 1 {
		t.Errorf("CONTROL: a view of A alone reads %d open check-ins and %d checkouts without one, want one each", open, inMissing)
	}
}

// TestScopeFilterDB_TheFloorPairsInsideTheView (M17-04 audit round 4): "on the floor now" takes a person's last
// check-in and the checkout that ends it, and in a branch view only from records the view shows. Three of A's people
// check in at A at 09:00; at 15:00 one checks out at B, one checks in at B, one does nothing; a fourth checks in at A
// and later takes a training checkout at B. The branch counts the four alike -- on its floor -- whatever another
// branch recorded (the named cost: until the entry is StaleOpenIn old); head office counts the difference (CONTROL).
func TestScopeFilterDB_TheFloorPairsInsideTheView(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(hh int) time.Time { return time.Date(2026, time.June, 16, hh, 0, 0, 0, zone) }
	w.r.now = func() time.Time { return at(18) }
	ids := make([]uuid.UUID, 4)
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		for i := range ids {
			ids[i] = uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, $4, 'active')`,
				ids[i], w.tenant, w.a, "Floor P"+strconv.Itoa(i+1)); err != nil {
				return err
			}
		}
		for _, r := range []struct {
			person   uuid.UUID
			venue    uuid.UUID
			kind     string
			hh       int
			practice bool
		}{
			{ids[0], w.a, "in", 9, false}, {ids[0], w.b, "out", 15, false},
			{ids[1], w.a, "in", 9, false}, {ids[1], w.b, "in", 15, false},
			{ids[2], w.a, "in", 9, false},
			{ids[3], w.a, "in", 9, false}, {ids[3], w.b, "out", 15, true},
		} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, practice)
			                          VALUES ($1, $2, $3, $4, $5, 'ok', 'nfc', 100, $6)`, w.tenant, r.person, r.venue, r.kind, at(r.hh), r.practice); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	floor := func(view permission.View) map[uuid.UUID]int {
		pass, err := w.r.Screen(ctx, w.tenant, Filter{View: view})
		if err != nil || pass.Floor.State != Measured {
			t.Fatalf("Screen: %v, floor %+v", err, pass.Floor)
		}
		got := map[uuid.UUID]int{}
		for _, v := range pass.Floor.Venues {
			got[v.LocationID] = v.People
		}
		return got
	}
	if got := floor(permission.ViewOf(w.a)); len(got) != 1 || got[w.a] != 4 {
		t.Errorf("the branch's floor is %v, want the four at A -- another branch's record moved its count", got)
	}
	// Head office: P1 left (its checkout at B), P2 is at B, P3 is at A, P4's training checkout ends it.
	if got := floor(permission.ViewAll()); got[w.a] != 1 || got[w.b] != 1 {
		t.Errorf("CONTROL: head office's floor is %v, want one at A and one at B", got)
	}

	// TWO VENUES IN ONE VIEW (audit round 5): for a view of A and C, a check-in at A ends with a checkout at C and one
	// at C with a checkout at A -- nobody is on the floor, whichever venue the view lists first; the view of A alone
	// still has the first on its floor (CONTROL).
	two := newScopeWorld(t)
	two.r.now = func() time.Time { return at(18) }
	c := uuid.New()
	if err := two.r.data.WithTenant(ctx, two.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Branch C')`, c, two.tenant); err != nil {
			return err
		}
		f1, f2 := uuid.New(), uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $3, $4, 'Floor F1', 'active'), ($2, $3, $4, 'Floor F2', 'active')`,
			f1, f2, two.tenant, two.a); err != nil {
			return err
		}
		for _, r := range []struct {
			person, venue uuid.UUID
			kind          string
			hh            int
		}{{f1, two.a, "in", 9}, {f1, c, "out", 15}, {f2, c, "in", 9}, {f2, two.a, "out", 15}} {
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust)
			                          VALUES ($1, $2, $3, $4, $5, 'ok', 'nfc', 100)`, two.tenant, r.person, r.venue, r.kind, at(r.hh)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding the two venues: %v", err)
	}
	people := func(view permission.View) int {
		pass, err := two.r.Screen(ctx, two.tenant, Filter{View: view})
		if err != nil || pass.Floor.State != Measured {
			t.Fatalf("Screen: %v, floor %+v", err, pass.Floor)
		}
		return pass.Floor.People
	}
	if n := people(permission.ViewOf(two.a, c)); n != 0 {
		t.Errorf("a view of A and C has %d on the floor, want nobody", n)
	}
	if n := people(permission.ViewOf(two.a)); n != 1 {
		t.Errorf("CONTROL: a view of A alone has %d on the floor, want the one whose checkout was at C", n)
	}
}

// TestScopeFilterDB_APlaqueRowIsTheViewsPunches (M17-04 audit rounds 5, 6 and 9): an Odd shapes plaque row -- its records,
// its gaps, the jump and the read before it -- is computed in a branch view from the view's punches alone, a read's gap
// being its counter less the view's previous verified read less one (never the gap frozen at tap time). Four shapes,
// each read with and without another branch's record:
//
//	tapped: A's plaque, A's person reads it at 08:00 (#100) and at 10:00 (#110); between them B's person (home B)
//	        reads it at 09:00 (#105) -- the read just before the jump;
//	moved:  the plaque hung on B's wall at 07:00, when A's person read it there (#200); at 11:00, on A's wall, A's
//	        person reads it (#205) -- the read before is the one at B, so the branch has no earlier read: no gap;
//	later:  A's person reads A's plaque at 08:00 (#300) and at 10:00 (#305); B's person reads it at 12:00 (#310) --
//	        the larger counter, so head office's jump; A's person's refused read at 09:00 (#999, SUN not valid) is a
//	        record, never a counter;
//	frozen: the security round's shape -- A's person at 08:00 (#90) and 10:00 (#101), B's person at 09:00 (#95). The
//	        10:00 record's frozen gap is 5 with the hidden read (its "from" would be #95, the hidden read's exact
//	        counter) and 10 without; the branch reads 10 both ways;
//	early:  A's person's read before the gap is in the previous week (#400, Thursday 20:00), the gap's in this one
//	        (#404) -- the view's previous read is looked for before the week (CounterJumpLookback), as head office's;
//	activated: A's person reads #500 and #502; #501 was an activation tap, which writes no row (ADR 0026) -- the
//	        frozen gap of #502 is 0, so head office has no row; the branch has one (gap 1), because A's person has a
//	        frozen gap on another plaque this week (audit round 9's named cost: the row's gate is the person's bit);
//	quiet:  the same activation noise (#700, #702) read by a person of A with no frozen gap in the view -- no row in
//	        either (the gate still keeps a new hire's activation tap off the list); with the other branch's records,
//	        that person also reads a plaque on B's wall with a frozen gap -- a punch outside the view, so no bit;
//	beyond: the view's read before the gap (#600) is 40 days back, past CounterJumpLookback -- the named cost: the
//	        branch has no value for the gap, so no row; head office's row stands (its earlier read "not on record").
//
// The branch's row is the same both ways; head office counts the other record, prints the hidden read's time and
// counter, or takes the hidden jump (CONTROL). Named cost: a gap only another branch's person revealed is head office's
// to see, and a read the view does not show is a page nobody posted, as far as the branch can tell.
func TestScopeFilterDB_APlaqueRowIsTheViewsPunches(t *testing.T) {
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(hh int) time.Time { return time.Date(2026, time.June, 16, hh, 0, 0, 0, zone) }
	type row struct {
		records, gaps, largest int
		from, to               int
		state                  CounterJumpState
		jumpAt                 time.Time
		previous               string // "nil" or the time
	}
	read := func(t *testing.T, hidden bool) (head, branch map[string]row) {
		w := newScopeWorld(t)
		owner, err := pgx.Connect(ctx, ownerDSN)
		if err != nil {
			t.Fatalf("connect as the owner: %v", err)
		}
		t.Cleanup(func() { _ = owner.Close(context.Background()) })
		plaque := func(venue uuid.UUID) string {
			uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
			if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: venue, Key: make([]byte, 44), LastCtr: 1000}); err != nil {
				t.Fatal(err)
			}
			return uid
		}
		tapped, moved, later, frozen, early := plaque(w.a), plaque(w.a), plaque(w.a), plaque(w.a), plaque(w.a)
		activated, beyond, quiet, elsewhere := plaque(w.a), plaque(w.a), plaque(w.a), plaque(w.b)
		pc := uuid.New() // A's second person, with no frozen gap in the view
		if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, 'Person C', 'active')`, pc, w.tenant, w.a)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		type read struct {
			person, venue uuid.UUID
			tag           string
			ctr, gap, hh  int
			hidden        bool
			alone         int // the frozen gap when the hidden reads are not there (0: the same)
		}
		if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			for _, r := range []read{
				{w.pa, w.a, tapped, 100, 0, 8, false, 0}, {w.pb, w.a, tapped, 105, 4, 9, true, 0}, {w.pa, w.a, tapped, 110, 4, 10, false, 0},
				{w.pa, w.b, moved, 200, 6, 7, true, 0}, {w.pa, w.a, moved, 205, 4, 11, false, 0},
				{w.pa, w.a, later, 300, 0, 8, false, 0}, {w.pa, w.a, later, 305, 4, 10, false, 0}, {w.pb, w.a, later, 310, 4, 12, true, 0},
				{w.pa, w.a, frozen, 90, 0, 8, false, 0}, {w.pb, w.a, frozen, 95, 4, 9, true, 0}, {w.pa, w.a, frozen, 101, 5, 10, false, 10},
				{w.pa, w.a, early, 400, 0, -100, false, 0}, {w.pa, w.a, early, 404, 3, 10, false, 0},
				// #501 is an activation tap: the counter advanced, no row was written (ADR 0026), so #502's frozen gap is 0.
				{w.pa, w.a, activated, 500, 0, 8, false, 0}, {w.pa, w.a, activated, 502, 0, 10, false, 0},
				{w.pa, w.a, beyond, 600, 0, -960, false, 0}, {w.pa, w.a, beyond, 605, 4, 10, false, 0},
				{pc, w.a, quiet, 700, 0, 8, false, 0}, {pc, w.a, quiet, 702, 0, 10, false, 0}, {pc, w.b, elsewhere, 50, 3, 9, true, 0},
			} {
				if r.hidden && !hidden {
					continue
				}
				if !hidden && r.alone > 0 {
					r.gap = r.alone
				}
				if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
				                          VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int))`,
					w.tenant, r.person, r.venue, r.tag, r.ctr, at(r.hh), r.gap); err != nil {
					return err
				}
			}
			// The branch's own person's refused read of "later" at 09:00 (a replayed or forged URL): a record, but its
			// counter is what the phone sent, never one the chip's advance accepted -- no read to measure a gap from.
			if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, trust)
			                          VALUES ($1, $2, $3, $4, 999, false, $5, 'reject', 'nfc', 20)`, w.tenant, w.pa, w.a, later, at(9)); err != nil {
				return err
			}
			return nil
		}); err != nil {
			t.Fatalf("seeding: %v", err)
		}
		names := map[string]string{tapped: "tapped", moved: "moved", later: "later", frozen: "frozen", early: "early",
			activated: "activated", beyond: "beyond", quiet: "quiet"}
		rows := func(view permission.View) map[string]row {
			odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]row{}
			for _, p := range odd.Plaques {
				name, ok := names[p.TagUID]
				if !ok {
					continue
				}
				r := row{records: p.Records, gaps: p.CounterGaps, largest: p.LargestGap, from: p.JumpFrom, to: p.JumpTo, state: p.JumpState, jumpAt: p.JumpAt.In(zone), previous: "nil"}
				if p.JumpPreviousAt != nil {
					r.previous = p.JumpPreviousAt.In(zone).Format("15:04")
				}
				got[name+"@"+p.LocationName] = r
			}
			return got
		}
		return rows(permission.ViewAll()), rows(permission.ViewOf(w.a))
	}
	headWith, branchWith := read(t, true)
	headWithout, branchWithout := read(t, false)
	want := map[string]row{
		"tapped@Branch A": {records: 2, gaps: 1, largest: 9, from: 100, to: 110, state: CounterJumpRead, jumpAt: at(10), previous: "08:00"},
		"later@Branch A":  {records: 3, gaps: 1, largest: 4, from: 300, to: 305, state: CounterJumpRead, jumpAt: at(10), previous: "08:00"},
		"frozen@Branch A": {records: 2, gaps: 1, largest: 10, from: 90, to: 101, state: CounterJumpRead, jumpAt: at(10), previous: "08:00"},
		"early@Branch A":  {records: 1, gaps: 1, largest: 3, from: 400, to: 404, state: CounterJumpRead, jumpAt: at(10), previous: "20:00"},
		// The named cost (audit round 9): activation noise on a plaque of a person with a frozen gap elsewhere.
		"activated@Branch A": {records: 2, gaps: 1, largest: 1, from: 500, to: 502, state: CounterJumpRead, jumpAt: at(10), previous: "08:00"},
	}
	if !maps.Equal(branchWith, want) || !maps.Equal(branchWithout, want) {
		t.Errorf("the branch reads %+v with another branch's records and %+v without, want %+v both ways", branchWith, branchWithout, want)
	}
	if headWith["tapped@Branch A"].records != 3 || headWith["tapped@Branch A"].previous != "09:00" ||
		headWith["moved@Branch A"].previous != "07:00" || !headWith["later@Branch A"].jumpAt.Equal(at(12)) || maps.Equal(headWith, headWithout) ||
		headWith["frozen@Branch A"].from != 95 || headWith["frozen@Branch A"].largest != 5 || headWithout["frozen@Branch A"].from != 90 ||
		headWith["beyond@Branch A"] != (row{records: 1, gaps: 1, largest: 4, from: 600, to: 605, state: CounterJumpRead, jumpAt: at(10), previous: "nil"}) ||
		headWith["activated@Branch A"] != (row{}) || headWith["quiet@Branch A"] != (row{}) {
		t.Errorf("CONTROL: head office reads %+v with the other records and %+v without", headWith, headWithout)
	}
}

// TestScopeFilterDB_AWholeViewDiffersFromHeadOfficeOnlyWhereNamed (M17-04 audit rounds 7, 8 and 9): a branch manager whose
// venues are every venue of the business, with every person's home among them, reads the plaque rows head office reads
// wherever ListAnomalyPlaquesInView's header names no difference -- and the named differences, exactly. Shapes, on A's
// plaque unless said:
//
//	EQUAL
//	plain:     #100, #105 (four reads never posted), #106;
//	week:      #400 in the previous week, #404 in this one;
//	refused:   (B's) #700, the debounce's ignored #703 (SUN valid: the counter advanced), a refused #999, #705;
//	tied:      #800, #805 and #810, both gaps 4 -- the higher counter is the jump;
//	inverted:  #900 declared at 10:00, #905 at 09:00 -- no earlier read is printed (none is earlier by declared time);
//	inverted3: #1100 at 10:05, #1101 at 10:00, #1105 at 10:10 -- the latest earlier read by declared time is #1100,
//	           not "from" (#1101), so no earlier read is printed (head office's rule);
//	sametime:  #1000 at 09:00, #1004 at 09:00 too -- the earlier read is printed (equal declared times count);
//	sametie:   #1000 and #1001 both at 09:00, #1005 at 10:00 -- of two earlier reads at one declared time the higher
//	           counter is the earlier read, so 09:00 is printed ("from" is #1001);
//	replayed:  #1400 at 08:00, a refused replay of #1400 (SUN not valid) at 09:00, #1404 at 10:00 -- the earlier read
//	           is the verified one: 08:00 is printed, never the replay's 09:00;
//	moved:     (C's) #300 on A's wall, #305 on C's -- the earlier read is at the view's other venue;
//	actonly:   (A's second person, with no frozen gap anywhere) #500, #502 -- #501 was an activation tap (no row,
//	           ADR 0026), no frozen gap: no row anywhere;
//	malformed: (the same person) #1500 with no snapshot, #1505 whose tap:ctrGap is a string -- neither is a frozen
//	           gap, so the person has none and there is no row anywhere.
//
//	NAMED DIFFERENCES (an accepted advance that wrote no row here counts as missing pages in the branch's value; a
//	frozen-gap read with no earlier read of the view has no value; the row's gate is the person's frozen-gap bit, not
//	the plaque's)
//	actnoise:  (A's first person, who has frozen gaps on other plaques) #500, #502 -- head office has no row, the
//	           branch one: gap 1 from #500 with its time (audit round 9's named cost);
//	actgap:    #250, an activation, #256 (frozen 4) -- the branch's gap is 5 from #250 with its time, head office's 4
//	           from #251 "not on record";
//	actgap2:   #100, #107 (frozen 5, after an activation), #113 (frozen 5) -- the branch's jump is #100 -> #107 (6),
//	           head office's #107 -> #113 (the tie goes to the higher counter);
//	firstthen: #1200 (frozen 4, the first read after a mount) and #1206 (frozen 5) -- the branch counts one gap, head
//	           office two;
//	firstonly: #1300 (frozen 4) alone -- head office has a row, the branch none.
func TestScopeFilterDB_AWholeViewDiffersFromHeadOfficeOnlyWhereNamed(t *testing.T) {
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(hh, mm int) time.Time { return time.Date(2026, time.June, 16, hh, mm, 0, 0, zone) }
	w := newScopeWorld(t)
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	c := uuid.New()
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Branch C')`, c, w.tenant)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	plaque := func(name string, venue uuid.UUID) string {
		uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
		if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: venue, Key: make([]byte, 44), LastCtr: 1}); err != nil {
			t.Fatal(err)
		}
		names[uid] = name
		return uid
	}
	plain, week, refused, tied := plaque("plain", w.a), plaque("week", w.a), plaque("refused", w.b), plaque("tied", w.a)
	inverted, inverted3, sametime, moved := plaque("inverted", w.a), plaque("inverted3", w.a), plaque("sametime", w.a), plaque("moved", c)
	actonly, actgap, actgap2 := plaque("actonly", w.a), plaque("actgap", w.a), plaque("actgap2", w.a)
	sametie, replayed, malformed, actnoise := plaque("sametie", w.a), plaque("replayed", w.a), plaque("malformed", w.a), plaque("actnoise", w.a)
	pc := uuid.New() // A's second person, with no frozen gap anywhere
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, 'Person C', 'active')`, pc, w.tenant, w.a)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	firstthen, firstonly := plaque("firstthen", w.a), plaque("firstonly", w.a)
	type read struct {
		person, venue uuid.UUID
		tag           string
		ctr, gap      int
		at            time.Time
		verdict       string // "" ok
	}
	ok := func(person, venue uuid.UUID, tag string, ctr, gap int, at time.Time) read {
		return read{person, venue, tag, ctr, gap, at, ""}
	}
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		for _, r := range []read{
			ok(w.pa, w.a, plain, 100, 0, at(8, 0)), ok(w.pb, w.a, plain, 105, 4, at(9, 0)), ok(w.pa, w.a, plain, 106, 0, at(10, 0)),
			ok(w.pa, w.a, week, 400, 0, at(-100, 0)), ok(w.pa, w.a, week, 404, 3, at(10, 0)),
			ok(w.pb, w.b, refused, 700, 0, at(8, 0)), {w.pb, w.b, refused, 703, 2, at(9, 0), "ignored"},
			{w.pb, w.b, refused, 999, 0, at(10, 0), "reject"}, ok(w.pb, w.b, refused, 705, 1, at(11, 0)),
			ok(w.pa, w.a, tied, 800, 0, at(8, 0)), ok(w.pa, w.a, tied, 805, 4, at(9, 0)), ok(w.pa, w.a, tied, 810, 4, at(10, 0)),
			ok(w.pa, w.a, inverted, 900, 0, at(10, 0)), ok(w.pa, w.a, inverted, 905, 4, at(9, 0)),
			ok(w.pa, w.a, inverted3, 1100, 0, at(10, 5)), ok(w.pb, w.a, inverted3, 1101, 0, at(10, 0)), ok(w.pa, w.a, inverted3, 1105, 3, at(10, 10)),
			ok(w.pa, w.a, sametime, 1000, 0, at(9, 0)), ok(w.pa, w.a, sametime, 1004, 3, at(9, 0)),
			ok(w.pa, w.a, moved, 300, 0, at(8, 0)), ok(w.pa, c, moved, 305, 4, at(10, 0)),
			ok(pc, w.a, actonly, 500, 0, at(8, 0)), ok(pc, w.a, actonly, 502, 0, at(10, 0)),
			ok(w.pa, w.a, actnoise, 500, 0, at(8, 0)), ok(w.pa, w.a, actnoise, 502, 0, at(10, 0)),
			ok(w.pa, w.a, sametie, 1000, 0, at(9, 0)), ok(w.pa, w.a, sametie, 1001, 0, at(9, 0)), ok(w.pa, w.a, sametie, 1005, 3, at(10, 0)),
			ok(w.pa, w.a, replayed, 1400, 0, at(8, 0)), {w.pa, w.a, replayed, 1400, 0, at(9, 0), "reject"}, ok(w.pa, w.a, replayed, 1404, 3, at(10, 0)),
			{pc, w.a, malformed, 1500, 0, at(8, 0), "bare"}, {pc, w.a, malformed, 1505, 4, at(10, 0), "malformed"},
			ok(w.pa, w.a, actgap, 250, 0, at(8, 0)), ok(w.pa, w.a, actgap, 256, 4, at(10, 0)),
			ok(w.pa, w.a, actgap2, 100, 0, at(8, 0)), ok(w.pa, w.a, actgap2, 107, 5, at(9, 0)), ok(w.pa, w.a, actgap2, 113, 5, at(10, 0)),
			ok(w.pa, w.a, firstthen, 1200, 4, at(9, 0)), ok(w.pa, w.a, firstthen, 1206, 5, at(10, 0)),
			ok(w.pa, w.a, firstonly, 1300, 4, at(9, 0)),
		} {
			var q string
			switch r.verdict {
			case "":
				q = `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
				     VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int))`
			case "bare":
				q = `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust)
				     SELECT $1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100 WHERE $7::int IS NOT NULL`
			case "malformed":
				q = `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
				     VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int::text))`
			case "ignored":
				q = `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, trust, policy_layer, matched_sid, policy_context)
				     VALUES ($1, $2, $3, $4, $5, true, $6, 'ignored', 'nfc', 100, 'guardrail', 'sys:person-debounce', jsonb_build_object('tap:ctrGap', $7::int))`
			default:
				q = `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, trust, policy_context)
				     VALUES ($1, $2, $3, $4, $5, false, $6, 'reject', 'nfc', 20, jsonb_build_object('tap:ctrGap', $7::int))`
			}
			if _, err := tx.Exec(ctx, q, w.tenant, r.person, r.venue, r.tag, r.ctr, r.at, r.gap); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	rows := func(view permission.View) map[string]AnomalyPlaque {
		odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]AnomalyPlaque{}
		for _, p := range odd.Plaques {
			if name, ok := names[p.TagUID]; ok {
				p.TagUID = name
				got[name] = p
			}
		}
		return got
	}
	head, branch := rows(permission.ViewAll()), rows(permission.ViewOf(w.a, w.b, c))
	for _, name := range []string{"plain", "week", "refused", "tied", "inverted", "inverted3", "sametime", "sametie", "replayed", "moved",
		"actonly", "malformed"} {
		h, hok := head[name]
		b, bok := branch[name]
		if hok != bok || !reflect.DeepEqual(b, h) {
			t.Errorf("%s: the whole view reads %+v (listed %v), head office %+v (listed %v)", name, b, bok, h, hok)
		}
	}
	// PREMISES: the equal shapes say what their names say (head office's own reading).
	for _, name := range []string{"actonly", "malformed"} {
		if _, listed := head[name]; listed {
			t.Errorf("PREMISE: head office lists the %s plaque: %+v", name, head[name])
		}
	}
	for name, want := range map[string]struct {
		from, to int
		previous *time.Time
	}{
		"inverted":  {900, 905, nil},
		"inverted3": {1101, 1105, nil},
		"sametime":  {1000, 1004, ptr(at(9, 0))},
		"sametie":   {1001, 1005, ptr(at(9, 0))},
		"replayed":  {1400, 1404, ptr(at(8, 0))},
		"tied":      {805, 810, ptr(at(9, 0))},
		"moved":     {300, 305, ptr(at(8, 0))},
	} {
		p := head[name]
		if p.JumpFrom != want.from || p.JumpTo != want.to || (p.JumpPreviousAt == nil) != (want.previous == nil) ||
			(want.previous != nil && !p.JumpPreviousAt.Equal(*want.previous)) {
			t.Errorf("PREMISE: head office's %s jump is #%d -> #%d, earlier read %v; want #%d -> #%d, %v",
				name, p.JumpFrom, p.JumpTo, p.JumpPreviousAt, want.from, want.to, want.previous)
		}
	}
	// THE NAMED DIFFERENCES, exactly.
	type shape struct {
		listed        bool
		gaps, largest int
		from, to      int
		previous      *time.Time
	}
	shapeOf := func(m map[string]AnomalyPlaque, name string) shape {
		p, listed := m[name]
		if !listed {
			return shape{}
		}
		return shape{true, p.CounterGaps, p.LargestGap, p.JumpFrom, p.JumpTo, p.JumpPreviousAt}
	}
	for _, c := range []struct {
		name         string
		head, branch shape
	}{
		{"actgap", shape{true, 1, 4, 251, 256, nil}, shape{true, 1, 5, 250, 256, ptr(at(8, 0))}},
		{"actgap2", shape{true, 2, 5, 107, 113, ptr(at(9, 0))}, shape{true, 2, 6, 100, 107, ptr(at(8, 0))}},
		{"firstthen", shape{true, 2, 5, 1200, 1206, ptr(at(9, 0))}, shape{true, 1, 5, 1200, 1206, ptr(at(9, 0))}},
		{"firstonly", shape{true, 1, 4, 1295, 1300, nil}, shape{}},
		{"actnoise", shape{}, shape{true, 1, 1, 500, 502, ptr(at(8, 0))}},
	} {
		for _, side := range []struct {
			who       string
			got, want shape
		}{{"head office", shapeOf(head, c.name), c.head}, {"the whole view", shapeOf(branch, c.name), c.branch}} {
			g, wnt := side.got, side.want
			if g.listed != wnt.listed || g.gaps != wnt.gaps || g.largest != wnt.largest || g.from != wnt.from || g.to != wnt.to ||
				(g.previous == nil) != (wnt.previous == nil) || (wnt.previous != nil && !g.previous.Equal(*wnt.previous)) {
				t.Errorf("%s: %s reads %+v, want %+v", c.name, side.who, g, wnt)
			}
		}
	}
}

// TestScopeFilterDB_WhereAHiddenReadSatIsNotShown (M17-04 audit round 8): with the frozen gap's bit carried by neither the
// verdict nor the note (base:ctr-gap-review off, or another rule winning), which visible read carries a frozen gap places
// a hidden accepted read: just before R's first read (W1) or just before R's second (W2). A's branch view reads the same
// plaque row in both worlds -- the values are its own counters, the frozen gap only says there is a row.
func TestScopeFilterDB_WhereAHiddenReadSatIsNotShown(t *testing.T) {
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(hh, mm int) time.Time { return time.Date(2026, time.June, 16, hh, mm, 0, 0, zone) }
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	type read struct {
		person   func(w *scopeWorld) uuid.UUID
		ctr, gap int
		at       time.Time
	}
	pa := func(w *scopeWorld) uuid.UUID { return w.pa }
	pb := func(w *scopeWorld) uuid.UUID { return w.pb } // B's person: hidden from A's view
	worlds := map[string][]read{
		"W1": {{pa, 101, 0, at(9, 0)}, {pb, 110, 8, at(9, 30)}, {pa, 111, 0, at(10, 0)}, {pa, 120, 8, at(11, 0)}},
		"W2": {{pa, 101, 0, at(9, 0)}, {pa, 111, 9, at(10, 0)}, {pb, 119, 7, at(10, 30)}, {pa, 120, 0, at(11, 0)}},
	}
	got := map[string][2]AnomalyPlaque{}
	for name, reads := range worlds {
		w := newScopeWorld(t)
		uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
		if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: w.a, Key: make([]byte, 44), LastCtr: 100}); err != nil {
			t.Fatal(err)
		}
		if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			for _, r := range reads {
				if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
				     VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int))`,
					w.tenant, r.person(w), w.a, uid, r.ctr, r.at, r.gap); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("%s: seeding: %v", name, err)
		}
		var pair [2]AnomalyPlaque
		for i, view := range []permission.View{permission.ViewOf(w.a), permission.ViewAll()} {
			odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range odd.Plaques {
				if p.TagUID == uid {
					p.TagUID = ""
					pair[i] = p
				}
			}
		}
		got[name] = pair
	}
	if !reflect.DeepEqual(got["W1"][0], got["W2"][0]) {
		t.Errorf("A's view tells the worlds apart: W1 %+v, W2 %+v", got["W1"][0], got["W2"][0])
	}
	if p := got["W1"][0]; p.Records != 3 || p.CounterGaps != 2 || p.LargestGap != 9 || p.JumpFrom != 101 || p.JumpTo != 111 {
		t.Errorf("A's view reads %+v, want 3 records, 2 gaps, #101 -> #111 (9)", p)
	}
	// PREMISE: head office tells them apart (its jump is the frozen one) -- the worlds do differ.
	if got["W1"][1].JumpTo == got["W2"][1].JumpTo {
		t.Errorf("PREMISE: head office reads the same jump in both worlds: %+v", got["W1"][1])
	}
}

func ptr[T any](v T) *T { return &v }

// TestScopeFilterDB_ThePersonsBitPlacesNoHiddenRead (M17-04 audit round 9): one person of A (R) reads two plaques on
// A's wall in one week, each twice with a view gap of 8 between the reads. One hidden accepted read (B's person, Q)
// sits just before R's second read on plaque P (world X) or on plaque S (world Y); the other plaque's gap is pages
// nobody posted. R carries exactly one frozen gap in both worlds -- the bit ListAnomalyPeople's counter_gaps gives A's
// branch. Gated per plaque, the frozen gap would list only the plaque without the hidden read; gated by R's bit, A's
// branch reads both plaques' rows the same in both worlds. Head office tells the worlds apart (PREMISE).
func TestScopeFilterDB_ThePersonsBitPlacesNoHiddenRead(t *testing.T) {
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hh, mm int) time.Time { return time.Date(2026, time.June, 16+day, hh, mm, 0, 0, zone) }
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	type read struct {
		hidden   bool // B's person (Q), else A's (R)
		onS      bool // plaque S, else plaque P
		ctr, gap int
		at       time.Time
	}
	common := []read{{false, false, 101, 0, at(0, 9, 0)}, {false, true, 201, 0, at(1, 9, 0)}}
	worlds := map[string][]read{
		"X": append(slices.Clone(common), read{true, false, 109, 7, at(0, 10, 30)}, read{false, false, 110, 0, at(0, 11, 0)},
			read{false, true, 210, 8, at(1, 11, 0)}),
		"Y": append(slices.Clone(common), read{false, false, 110, 8, at(0, 11, 0)}, read{true, true, 209, 7, at(1, 10, 30)},
			read{false, true, 210, 0, at(1, 11, 0)}),
	}
	got := map[string][2]map[string]AnomalyPlaque{}
	for name, reads := range worlds {
		w := newScopeWorld(t)
		uids := map[bool]string{}
		for onS, last := range map[bool]int32{false: 100, true: 200} {
			uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
			if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: w.a, Key: make([]byte, 44), LastCtr: last}); err != nil {
				t.Fatal(err)
			}
			uids[onS] = uid
		}
		if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			for _, r := range reads {
				person := w.pa
				if r.hidden {
					person = w.pb
				}
				if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
				     VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int))`,
					w.tenant, person, w.a, uids[r.onS], r.ctr, r.at, r.gap); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("%s: seeding: %v", name, err)
		}
		var pair [2]map[string]AnomalyPlaque
		for i, view := range []permission.View{permission.ViewOf(w.a), permission.ViewAll()} {
			odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: view})
			if err != nil {
				t.Fatal(err)
			}
			pair[i] = map[string]AnomalyPlaque{}
			for _, p := range odd.Plaques {
				for onS, uid := range uids {
					if p.TagUID == uid {
						p.TagUID = map[bool]string{false: "P", true: "S"}[onS]
						pair[i][p.TagUID] = p
					}
				}
			}
		}
		got[name] = pair
	}
	if !reflect.DeepEqual(got["X"][0], got["Y"][0]) {
		t.Errorf("A's view tells the worlds apart:\n X %+v\n Y %+v", got["X"][0], got["Y"][0])
	}
	for name, want := range map[string][2]int{"P": {101, 110}, "S": {201, 210}} {
		p, listed := got["X"][0][name]
		if !listed || p.Records != 2 || p.CounterGaps != 1 || p.LargestGap != 8 || p.JumpFrom != want[0] || p.JumpTo != want[1] ||
			p.JumpPreviousAt == nil || p.JumpPreviousAt.In(zone).Format("15:04") != "09:00" {
			t.Errorf("A's view reads plaque %s as %+v (listed %v), want 2 records, 1 gap, #%d -> #%d (8), earlier read 09:00",
				name, p, listed, want[0], want[1])
		}
	}
	if reflect.DeepEqual(got["X"][1], got["Y"][1]) {
		t.Errorf("PREMISE: head office reads the same rows in both worlds: %+v", got["X"][1])
	}
}

// TestScopeFilterDB_ThePlaqueGateIsThePeopleBit (M17-04 audit round 10): ListAnomalyPlaquesInView's gate (`gapped`) is
// the set of people whose ListAnomalyPeople row has counter_gaps > 0 -- pinned here by the two reads, not by reading the
// SQL. Every person of A has a probe plaque read twice with a view gap of 4 and no frozen gap (#100 at 08:00, #105 at
// 10:00), and at most one frozen tap:ctrGap of their own elsewhere, on a second plaque with no earlier read (so that
// plaque never has a value):
//
//	plain:      an ok read in the week -> the probe row stands;
//	ignored:    the debounce's ignored row in the week -> stands (People counts every verdict);
//	reject:     a refused row (SUN not valid) in the week -> stands;
//	unverified: a flagged row whose SUN did not verify -> stands;
//	practice:   a practice row in the week -> as People;
//	lookback:   an ok read nine days before the week (inside CounterJumpLookback) -> no row;
//	after:      an ok read in the next week -> no row;
//	negative:   a snapshot of -3 -> no row (a gap is > 0);
//	none:       no snapshot gap at all -> no row.
//
// And one shared plaque (single): Y, with no frozen gap anywhere, reads #100 and #105 (the view gap); Z, whose frozen
// gap is elsewhere in the week, reads #106 (no view gap) -- no row: the gap > 0 read must itself be a gapped person's.
// For every probe plaque, listed in A's view <=> that person's People row has counter_gaps > 0 (the list is under its cap).
func TestScopeFilterDB_ThePlaqueGateIsThePeopleBit(t *testing.T) {
	ctx := context.Background()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the plaques are written by the owner")
	}
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hh int) time.Time { return time.Date(2026, time.June, 16+day, hh, 0, 0, 0, zone) }
	w := newScopeWorld(t)
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	plaque := func() string {
		uid := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
		if err := fixtures.LoadPlaque(ctx, owner, fixtures.Plaque{UID: uid, TenantID: w.tenant, Wall: w.a, Key: make([]byte, 44), LastCtr: 1}); err != nil {
			t.Fatal(err)
		}
		return uid
	}
	type row struct {
		person   uuid.UUID
		tag      string
		ctr      int
		at       time.Time
		kind     string // ok, ignored, reject, unverified, practice
		snapshot int
	}
	insert := map[string]string{
		"ok": `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
		       VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, jsonb_build_object('tap:ctrGap', $7::int))`,
		"ignored": `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, trust, policy_layer, matched_sid, policy_context)
		       VALUES ($1, $2, $3, $4, $5, true, $6, 'ignored', 'nfc', 100, 'guardrail', 'sys:person-debounce', jsonb_build_object('tap:ctrGap', $7::int))`,
		"reject": `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, trust, policy_context)
		       VALUES ($1, $2, $3, $4, $5, false, $6, 'reject', 'nfc', 20, jsonb_build_object('tap:ctrGap', $7::int))`,
		"unverified": `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, policy_context)
		       VALUES ($1, $2, $3, $4, $5, false, 'in', $6, 'flag', 'nfc', 20, jsonb_build_object('tap:ctrGap', $7::int))`,
		"practice": `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, type, occurred_at, verdict, channel, trust, practice, policy_context)
		       VALUES ($1, $2, $3, $4, $5, true, 'in', $6, 'ok', 'nfc', 100, true, jsonb_build_object('tap:ctrGap', $7::int))`,
	}
	type shape struct {
		name string
		own  *row // the person's one frozen-gap row (nil: none)
		want bool
	}
	shapes := []shape{
		{"plain", &row{at: at(0, 12), kind: "ok", snapshot: 3}, true},
		{"ignored", &row{at: at(0, 12), kind: "ignored", snapshot: 3}, true},
		{"reject", &row{at: at(0, 12), kind: "reject", snapshot: 3}, true},
		{"unverified", &row{at: at(0, 12), kind: "unverified", snapshot: 3}, true},
		{"practice", &row{at: at(0, 12), kind: "practice", snapshot: 3}, true},
		{"lookback", &row{at: at(-9, 12), kind: "ok", snapshot: 3}, false},
		{"after", &row{at: at(7, 12), kind: "ok", snapshot: 3}, false},
		{"negative", &row{at: at(0, 12), kind: "ok", snapshot: -3}, false},
		{"none", nil, false},
	}
	people := map[string]uuid.UUID{}
	probes := map[string]string{} // plaque -> shape
	var rows []row
	person := func(name string) uuid.UUID {
		id := uuid.New()
		people[name] = id
		return id
	}
	for _, s := range shapes {
		p, probe := person(s.name), plaque()
		probes[probe] = s.name
		rows = append(rows, row{p, probe, 100, at(0, 8), "ok", 0}, row{p, probe, 105, at(0, 10), "ok", 0})
		if s.own != nil {
			own := *s.own
			own.person, own.tag, own.ctr = p, plaque(), 50
			rows = append(rows, own)
		}
	}
	y, z, single := person("Y"), person("Z"), plaque()
	probes[single] = "single"
	rows = append(rows, row{y, single, 100, at(0, 8), "ok", 0}, row{y, single, 105, at(0, 10), "ok", 0},
		row{z, single, 106, at(0, 11), "ok", 0}, row{z, plaque(), 50, at(0, 12), "ok", 3})
	if err := w.r.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		for name, id := range people {
			if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, $4, 'active')`,
				id, w.tenant, w.a, "Gate "+name); err != nil {
				return err
			}
		}
		for _, r := range rows {
			if _, err := tx.Exec(ctx, insert[r.kind], w.tenant, r.person, w.a, r.tag, r.ctr, r.at, r.snapshot); err != nil {
				return fmt.Errorf("%s row: %w", r.kind, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	odd, err := w.r.Anomalies(ctx, w.tenant, ReportFilter{Day: Date{Year: 2026, Month: time.June, Day: 16}, View: permission.ViewOf(w.a)})
	if err != nil {
		t.Fatal(err)
	}
	if odd.MorePeople {
		t.Fatalf("PREMISE: the People list is capped (%d rows); the equivalence needs every person", len(odd.People))
	}
	bit := map[uuid.UUID]bool{}
	for _, p := range odd.People {
		bit[p.EmployeeID] = p.CounterGaps > 0
	}
	listed := map[string]bool{}
	for _, p := range odd.Plaques {
		if name, ok := probes[p.TagUID]; ok {
			listed[name] = true
		}
	}
	for _, s := range shapes {
		if listed[s.name] != s.want {
			t.Errorf("%s: the probe plaque listed %v, want %v", s.name, listed[s.name], s.want)
		}
		if listed[s.name] != bit[people[s.name]] {
			t.Errorf("%s: the probe plaque listed %v, but People's counter_gaps > 0 is %v -- the gate is not People's bit",
				s.name, listed[s.name], bit[people[s.name]])
		}
	}
	if listed["single"] {
		t.Errorf("single: listed -- the gap > 0 read is Y's (no frozen gap); Z's read on it has no view gap")
	}
	if !bit[z] || bit[y] {
		t.Errorf("PREMISE: People's bit is Z %v, Y %v; want true, false", bit[z], bit[y])
	}
}
