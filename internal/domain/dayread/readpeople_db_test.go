package dayread

// readpeople_db_test.go -- ReadPeople (m17-batch-bdrows) is Read for a set in one statement: every asked person's facts
// are the facts Read gives that person, row for row, and every day resolves the same, against REAL Postgres as
// tappa_app. The fixture's people between them reach every tier -- an exception, the person's own history, a
// department, a branch and the business -- and one person nobody asks for names a venue whose rows must reach no one.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// rpShape is facts as an order-free text: every row by its category and subject, and the window. Two facts with the
// same shape resolve every day alike (the resolver reads nothing else).
func rpShape(f businessday.Facts) string {
	var parts []string
	add := func(kind string, subject string, rows []businessday.Row) {
		for _, r := range rows {
			parts = append(parts, fmt.Sprintf("%s/%s/%s", kind, subject, uuid.UUID(r.ID)))
		}
	}
	add("business", "", f.Business)
	add("person", "", f.Person)
	add("exception", "", f.Exceptions)
	for k, rows := range f.Branches {
		add("branch", uuid.UUID(k).String(), rows)
	}
	for k, rows := range f.Departments {
		add("department", uuid.UUID(k).String(), rows)
	}
	for _, u := range f.Units {
		parts = append(parts, "unit/"+uuid.UUID(u.ID).String())
	}
	sort.Strings(parts)
	return fmt.Sprintf("%s..%s|%s", f.Window.From, f.Window.Through, strings.Join(parts, ";"))
}

// rpSame asserts ReadPeople's answer for people over [from, through] is Read's for each of them, and returns the
// sources the days resolved from.
func rpSame(t *testing.T, ctx context.Context, q *store.Queries, tenant uuid.UUID, people []uuid.UUID, from, through workweek.Date) (map[businessday.Source]bool, error) {
	t.Helper()
	got, err := ReadPeople(ctx, q, tenant, people, from, through)
	if err != nil {
		return nil, err
	}
	distinct := map[uuid.UUID]bool{}
	for _, p := range people {
		distinct[p] = true
	}
	if len(got) != len(distinct) {
		t.Errorf("%s..%s: ReadPeople answered %d people, %d were asked", from, through, len(got), len(distinct))
	}
	seen := map[businessday.Source]bool{}
	for p := range distinct {
		want, err := Read(ctx, q, tenant, p, from, through)
		if err != nil {
			return nil, err
		}
		have, ok := got[p]
		if !ok {
			t.Errorf("%s..%s: %s has no entry", from, through, p)
			continue
		}
		if a, b := rpShape(have), rpShape(want); a != b {
			t.Errorf("%s..%s: %s's facts differ\n ReadPeople %s\n Read       %s", from, through, p, a, b)
		}
		gv, gok := have.Constant()
		wv, wok := want.Constant()
		if gv != wv || gok != wok {
			t.Errorf("%s..%s: %s's constant is %v (%v), Read's %v (%v)", from, through, p, gv, gok, wv, wok)
		}
		for d := from; !d.After(through); d = d.AddDays(1) {
			g, gok := have.On(d)
			w, wok := want.On(d)
			if g != w || gok != wok {
				t.Errorf("%s on %s: ReadPeople resolves %+v (%v), Read %+v (%v)", p, d, g, gok, w, wok)
			}
			if wok {
				seen[w.Source] = true
			}
		}
	}
	return seen, nil
}

// TestReadPeopleDB_IsReadForEveryPersonAndDay: five people and one id nobody holds, asked together (one asked twice),
// over the whole span and over a tap-sized window every week of the quarter the rows change in.
//   - p1: a person-level value and an exception; moves from venue A to venue B's department D (a department value).
//   - p2: venue C alone, whose branch value overrides the business.
//   - p3: venue C's department E, whose value overrides C's.
//   - p4: no profile venue and no unit (an API-managed person): the business alone.
//   - p5: venue A beside p1 -- A's rows are both people's, once each.
//   - p6: a person-level history of their own, starting earlier than p1's last change before most windows: a
//     narrowing that read another person's latest start (the correlation on employee_id dropped) loses p6's row.
//   - p7 and p8: every unit starts after the dated windows (2030, 2031; p8 moved once more in 2032), so in those
//     windows the first-written unit arm alone gives them a unit -- each their own first row.
//   - an outsider in venue Z, not asked: the statement reads no row of theirs (the units CTE names the asked
//     alone), so Z's branch row is never read. The leak proof between asked people is p1's venues (A, B) against
//     p2's and p3's (C): each is handed only the branch rows its own units name.
func TestReadPeopleDB_IsReadForEveryPersonAndDay(t *testing.T) {
	w := drNewWorld(t)
	a, b, c, z := w.venue(), w.venue(), w.venue(), w.venue()
	d, e := w.department(b), w.department(c)
	p1, p2, p3, p4, p5, outsider := w.person(a), w.person(c), w.person(c), w.person(uuid.Nil), w.person(a), w.person(z)
	p6, p7, p8 := w.person(b), w.person(c), w.person(a)
	move := workweek.WeekOf(drDay(t, "2026-02-18")).Monday()
	if move.Weekday() != time.Monday {
		t.Fatalf("PREMISE: the move's Monday is %s (%s)", move, move.Weekday())
	}

	w.tier("tenant", uuid.Nil, "2000-01-01", "05:00")
	w.tier("tenant", uuid.Nil, "2026-02-01", "06:00")
	w.tier("location", a, "2026-01-15", "04:00")
	w.tier("location", b, "2026-02-10", "03:00")
	w.tier("location", c, "2026-01-01", "02:30")
	w.tier("location", z, "2026-01-01", "01:00")
	w.tier("department", d, "2026-02-20", "08:00")
	w.tier("department", e, "2026-01-05", "09:00")
	w.history(p1, "2026-01-20", "02:00")
	w.history(p1, "2026-02-05", "")
	w.exception(p1, "2026-03-05", "21:00")
	w.history(p6, "2026-01-10", "04:30")
	w.history(p6, "2026-02-20", "01:15")
	w.unit(p1, a, nil, "2000-01-03", true)
	w.unit(p1, b, &d, move.String(), false)
	w.unit(p2, c, nil, "2000-01-03", true)
	w.unit(p3, c, &e, "2000-01-03", true)
	w.unit(p5, a, nil, "2000-01-03", true)
	w.unit(outsider, z, nil, "2000-01-03", true)
	w.unit(p6, b, nil, "2000-01-03", true)
	w.unit(p7, c, &e, "2030-01-07", true)
	w.unit(p8, a, nil, "2031-01-06", true)
	w.unit(p8, b, &d, "2032-01-05", false)

	asked := []uuid.UUID{p1, p2, p3, p4, p5, p6, p7, p8, p2, uuid.New()}
	seen := map[businessday.Source]bool{}
	w.in(func(ctx context.Context, q *store.Queries) error {
		got, err := rpSame(t, ctx, q, w.tenant, asked, drFrom, drThrough)
		if err != nil {
			return err
		}
		for s := range got {
			seen[s] = true
		}
		for day := drDay(t, "2026-01-01"); day.Before(drDay(t, "2026-04-01")); day = day.AddDays(7) {
			got, err := rpSame(t, ctx, q, w.tenant, asked, day.AddDays(-Tap.Before), day.AddDays(Tap.After))
			if err != nil {
				return err
			}
			for s := range got {
				seen[s] = true
			}
		}
		// The premises of the two arms the equality alone could pass without reaching.
		win, err := ReadPeople(ctx, q, w.tenant, asked, drDay(t, "2026-02-08"), drDay(t, "2026-02-16"))
		if err != nil {
			return err
		}
		if u := win[p7].Units; len(u) != 1 || u[0].Location != businessday.Key(c) {
			t.Errorf("PREMISE: p7's 2026 window holds units %+v; want their one first-written unit at C", u)
		}
		if u := win[p8].Units; len(u) != 1 || u[0].Location != businessday.Key(a) {
			t.Errorf("PREMISE: p8's 2026 window holds units %+v; want their first-written unit at A alone", u)
		}
		if r, ok := win[p6].On(drDay(t, "2026-02-12")); !ok || r.Source != businessday.SourcePerson || r.Cutoff != drHM(4, 30) {
			t.Errorf("PREMISE: p6 on 12 Feb resolves %+v (ok %v); want their own 04:30, while p1's latest start is later", r, ok)
		}
		return nil
	})
	for _, s := range []businessday.Source{businessday.SourceException, businessday.SourcePerson, businessday.SourceDepartment,
		businessday.SourceBranch, businessday.SourceBusiness} {
		if !seen[s] {
			t.Errorf("PREMISE: no day resolved from %v -- the fixture does not reach that tier", s)
		}
	}
}

// TestReadPeopleDB_TheSeedPeopleReadAsRead: each seed business's people, asked together over the last eight weeks,
// read as each read alone. Skipped without the seed.
func TestReadPeopleDB_TheSeedPeopleReadAsRead(t *testing.T) {
	data := drData(t)
	ctx := context.Background()
	byTenant := map[uuid.UUID][]uuid.UUID{}
	for _, s := range drSeedPeople {
		byTenant[s.tenant] = append(byTenant[s.tenant], s.person)
	}
	for tenant, people := range byTenant {
		missing := false
		err := data.WithTenant(ctx, tenant, func(ctx context.Context, tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = ANY($2::uuid[])`, tenant, people).Scan(&n); err != nil {
				return err
			}
			if n != len(people) {
				missing = true
				return nil
			}
			today := workweek.DateIn(time.Now(), time.UTC)
			_, err := rpSame(t, ctx, store.New(tx), tenant, people, today.AddDays(-56), today.AddDays(Tap.After))
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", tenant, err)
		}
		if missing {
			t.Skipf("the seed is not loaded (%s's people are not there): make seed", tenant)
		}
	}
}

// TestReadPeople_NoPersonNoStatement: an empty set is an empty answer and no statement.
func TestReadPeople_NoPersonNoStatement(t *testing.T) {
	f := &drNoReads{}
	got, err := ReadPeople(context.Background(), store.New(f), uuid.New(), nil, drFrom, drThrough)
	if err != nil || len(got) != 0 || f.calls != 0 {
		t.Errorf("ReadPeople(no one) = %d people, %v after %d statements; want none, nil and none", len(got), err, f.calls)
	}
}

// TestReadPeopleDB_TheSetReadIsOneBusinesss (section 4.5, belt + braces; CLAUDE.md §6: the isolation test and the
// production query want different shapes): B's person has a row of every kind.
//   - Belt: in B's transaction (RLS shows B), asked for business A by name with B's person -- only the statement's own
//     tenant predicate hides B's rows.
//   - RLS: in A's transaction, asked for business B by name -- the predicate names B, so only RLS hides them.
//   - CONTROL: in B's transaction, asked for B, every kind is read.
func TestReadPeopleDB_TheSetReadIsOneBusinesss(t *testing.T) {
	a, b := drNewWorld(t), drNewWorld(t)
	venue := b.venue()
	p := b.person(venue)
	b.tier("tenant", uuid.Nil, "2000-01-01", "05:00")
	b.tier("location", venue, "2026-01-01", "04:00")
	b.history(p, "2026-01-10", "03:00")
	b.exception(p, "2026-02-04", "22:00")
	b.unit(p, venue, nil, "2000-01-03", true)
	read := func(w drWorld, asked uuid.UUID) map[string]int {
		t.Helper()
		kinds := map[string]int{}
		w.in(func(ctx context.Context, q *store.Queries) error {
			rows, err := q.ListBusinessDayRowsOfPeople(ctx, store.ListBusinessDayRowsOfPeopleParams{TenantID: asked,
				EmployeeIds: []uuid.UUID{p}, FromDay: pgDay(drDay(t, "2026-02-01")), ThroughDay: pgDay(drDay(t, "2026-02-08"))})
			for _, r := range rows {
				kinds[r.Kind]++
			}
			return err
		})
		return kinds
	}
	if got := read(b, a.tenant); len(got) != 0 {
		t.Errorf("belt: B's transaction asked for A read %v; want nothing (the tenant predicate)", got)
	}
	if got := read(a, b.tenant); len(got) != 0 {
		t.Errorf("RLS: A's transaction asked for B read %v; want nothing (RLS)", got)
	}
	got := read(b, b.tenant)
	for _, k := range []string{"tenant", "location", "person", "exception", "unit"} {
		if got[k] == 0 {
			t.Errorf("CONTROL: B's own read has no %q row (all: %v)", k, got)
		}
	}
}
