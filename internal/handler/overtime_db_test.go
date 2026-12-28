package handler

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// TestOvertimeDB_TheWeekOf29JuneIsJulysNet (M17-40 Kabul 2, its second half): the page through the real row read
// (tenant.Staff.OvertimeRows) and the real overtime reader (grid.Service.Overtime over the single path). One person,
// full time on 40 h and paid monthly, works 45 h in the week Mon 29 June - Sun 5 July 2026; the week's Thursday is
// 2 July, so the week is July's (workweek's Thursday rule), though two of its days are June's. The page's clock is Tue
// 7 July 12:00 in Malta: under T5 (b) as the page passes it, the week of 29 June is over (its Sunday business day ended
// at Monday's 05:00) and July's later weeks are not.
//   - July's page draws the week (29 Jun - 5 Jul) and nets its 5 h over: "+5h 0m"; every later week is "week not over".
//   - June's page has no such week and draws no 5 h: the two June days do not reach June's net.
//   - A future month (March 2027) is 200 and every week of it is "week not over" (Kabul 8).
func TestOvertimeDB_TheWeekOf29JuneIsJulysNet(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	// in runs one statement in an owner transaction, with the tenant context (a transactions row's feed trigger) or
	// the verified actor (the card's protected fields and the pay periods, 00132) set first.
	in := func(setting string, value uuid.UUID, sql string, args ...any) {
		t.Helper()
		tx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if setting != "" {
			if _, err := tx.Exec(ctx, `SELECT set_config($1, $2, true)`, setting, value.String()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	tenantID := uuid.New()
	in("", uuid.Nil, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-40 page', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		tenantID, "VAT-M1740-"+tenantID.String())
	var venue uuid.UUID
	if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-40 venue') RETURNING id`, tenantID).Scan(&venue); err != nil {
		t.Fatal(err)
	}
	head := seedManualWriter(t, data, tenantID, uuid.New())
	p := uuid.New()
	in("", uuid.Nil, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-40 Person', 'active', now())`,
		p, tenantID, venue)
	in("", uuid.Nil, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2026-05-04'::date, 'backfill')`,
		tenantID, p, venue)
	in("tappa.admin_actor", head, `UPDATE employees SET employment_type = 'full_time', fixed_hours = 40 WHERE tenant_id = $1 AND id = $2`, tenantID, p)
	in("tappa.admin_actor", head, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'monthly', '2026-05-01'::date)`,
		tenantID, p)

	monday, err := workweek.ParseDate("2026-06-29")
	if err != nil {
		t.Fatal(err)
	}
	seam := workweek.WeekOf(monday)
	// Monday to Friday, 09:00-18:00 local: 2700 minutes on 2400 owed.
	for i := range 5 {
		d := monday.AddDays(i)
		for _, tap := range []struct {
			hh  int
			dir string
		}{{9, "in"}, {18, "out"}} {
			at := time.Date(d.Year, time.Month(d.Month), d.Day, tap.hh, 0, 0, 0, zone)
			in("app.tenant_id", tenantID, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			                               VALUES ($1, $2, $3, $4, 'ok', 'qr', $5)`, tenantID, p, venue, at, tap.dir)
		}
	}

	staff, err := tenant.NewStaff(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := grid.New(data, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	credits, err := leave.New(data, trail)
	if err != nil {
		t.Fatal(err)
	}
	reader.UseOvertime(func(id uuid.UUID) bool { return id == tenantID }, credits, grid.LiveWeeks{})
	o := headOffice()
	o.tenant = tenantID
	clock := time.Date(2026, time.July, 7, 12, 0, 0, 0, zone)
	b := newOvertimePanel(t, o, staff, reader, func() time.Time { return clock })

	row := regexp.MustCompile(`(?s)<tr id="overtime-row-` + p.String() + `"[^>]*>.*?</tr>`)
	page := func(month string) (string, string) {
		t.Helper()
		rec := b.do(http.MethodGet, "/admin/overtime?month="+month, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d\n%s", month, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		r := row.FindString(body)
		if r == "" {
			t.Fatalf("%s: the person has no row", month)
		}
		return body, r
	}

	july, julyRow := page("2026-07")
	if !strings.Contains(july, "29 Jun — 5 Jul") {
		t.Fatal("PREMISE: July's page does not head the week of 29 June")
	}
	if n := strings.Count(julyRow, "+5h 0m"); n < 2 {
		t.Errorf("July's row draws +5h 0m %d time(s), want the week's cell and the month's net: %s", n, julyRow)
	}
	julyWeeks := workweek.Month{Year: 2026, Month: 7}.Weeks()
	if julyWeeks[0] != seam {
		t.Fatalf("PREMISE: July's first week is %v, not the week of 29 June", julyWeeks[0].Monday())
	}
	if n := strings.Count(julyRow, "week not over"); n != len(julyWeeks)-1 {
		t.Errorf("July's row has %d weeks not over at Tue 7 July noon, want the %d after the week of 29 June", n, len(julyWeeks)-1)
	}
	june, juneRow := page("2026-06")
	if strings.Contains(june, "29 Jun") {
		t.Error("June's page heads the week of 29 June, a July week")
	}
	if strings.Contains(juneRow, "+5h 0m") {
		t.Errorf("June's row draws the week of 29 June's 5 h: %s", juneRow)
	}
	_, marchRow := page("2027-03")
	if want, n := len(workweek.Month{Year: 2027, Month: 3}.Weeks()), strings.Count(marchRow, "week not over"); n != want {
		t.Errorf("March 2027 has %d weeks not over, want all %d", n, want)
	}
}

// TestOvertimeDB_TheNovemberExample (M17-40 Kabul 1, HR-REF §4.4.5's end-to-end example, its numbers only): one person
// at branch A, monthly, full time on 48 h, cutoff 06:00, through the real row read and the real overtime reader.
//   - Week 1 (2-8 November 2026): Monday's five punches (a second check-in three minutes after the first, the parity
//     path drops it), Tuesday's 17:00 in and Wednesday's 01:30 out (before the cutoff: Tuesday's), Wednesday's 10:00 in
//     and a manual 18:00 out written pending by one owner and approved by another, Thursday at branch B, an approved
//     annual Friday (credit 48/6 = 8 h), Saturday 12:00-21:00, a weekly off Sunday (no credit). 2599 minutes worked on
//     2400 due: +199.
//   - Weeks 2-4: 2580, 3300 and 2880 minutes on 2880 due: -300, +420 and 0 (muted).
//   - On 2 December the month nets +319 (+5h 19m). On 25 November the fourth week is not over and the net is the same.
//   - While Wednesday's out is pending it counts 0 minutes: week 1 is -281 (-4h 41m).
func TestOvertimeDB_TheNovemberExample(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	// in runs one statement in an owner transaction with the given settings (the tenant context for a transactions
	// row's feed trigger, the verified actor for the card's protected fields, the pay periods and leave) set first.
	in := func(settings map[string]uuid.UUID, sql string, args ...any) uuid.UUID {
		t.Helper()
		tx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for k, v := range settings {
			if _, err := tx.Exec(ctx, `SELECT set_config($1, $2, true)`, k, v.String()); err != nil {
				t.Fatal(err)
			}
		}
		var id uuid.UUID
		if strings.Contains(sql, "RETURNING id") {
			err = tx.QueryRow(ctx, sql, args...).Scan(&id)
		} else {
			_, err = tx.Exec(ctx, sql, args...)
		}
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return id
	}

	tenantID := uuid.New()
	in(nil, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-40 november', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		tenantID, "VAT-M1740N-"+tenantID.String())
	branchA := in(nil, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'Branch A') RETURNING id`, tenantID)
	branchB := in(nil, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'Branch B') RETURNING id`, tenantID)
	writer := seedManualWriter(t, data, tenantID, uuid.New())
	head := seedManualWriter(t, data, tenantID, uuid.New())
	actor := map[string]uuid.UUID{"tappa.admin_actor": head}
	tenantCtx := map[string]uuid.UUID{"app.tenant_id": tenantID}
	p := uuid.New()
	in(nil, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-40 November', 'active', now())`,
		p, tenantID, branchA)
	in(nil, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2026-09-07'::date, 'backfill')`,
		tenantID, p, branchA)
	in(actor, `UPDATE employees SET employment_type = 'full_time', fixed_hours = 48 WHERE tenant_id = $1 AND id = $2`, tenantID, p)
	in(actor, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'monthly', '2026-09-01'::date)`,
		tenantID, p)
	six := 6 * time.Hour
	if err := fixtures.DatePersonCutoff(ctx, owner, tenantID, p, &six); err != nil {
		t.Fatal(err)
	}

	at := func(day, hh, mm int) time.Time { return time.Date(2026, time.November, day, hh, mm, 0, 0, zone) }
	tap := func(venue uuid.UUID, when time.Time, dir string) {
		t.Helper()
		in(tenantCtx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		               VALUES ($1, $2, $3, $4, 'ok', 'qr', $5)`, tenantID, p, venue, when, dir)
	}
	shift := func(day, fromH, fromM, toH, toM int) {
		t.Helper()
		tap(branchA, at(day, fromH, fromM), "in")
		tap(branchA, at(day, toH, toM), "out")
	}
	// Week 1.
	tap(branchA, at(2, 10, 58), "in")
	tap(branchA, at(2, 11, 1), "in")
	tap(branchA, at(2, 15, 2), "out")
	tap(branchA, at(2, 17, 55), "in")
	tap(branchA, at(2, 23, 40), "out")
	tap(branchA, at(3, 17, 0), "in")
	tap(branchA, at(4, 1, 30), "out")
	tap(branchA, at(4, 10, 0), "in")
	manual := in(map[string]uuid.UUID{"app.tenant_id": tenantID, "tappa.admin_actor": writer},
		`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		 VALUES ($1, $2, $3, $4, 'flag', 'manual', 'out', $5, 0) RETURNING id`, tenantID, p, branchA, at(4, 18, 0), writer)
	tap(branchB, at(5, 9, 0), "in")
	tap(branchB, at(5, 17, 0), "out")
	for _, l := range []struct{ code, day string }{{"annual", "2026-11-06"}, {"weekly_off", "2026-11-08"}} {
		in(actor, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		           VALUES ($1, $2, $3, $4::date, $4::date, 'approved', 'work_hours', $5)`, tenantID, p, l.code, l.day, head)
	}
	shift(7, 12, 0, 21, 0)
	// Week 2: 5 x 516 = 2580. Week 3: 5 x 660 = 3300. Week 4: 6 x 480 = 2880.
	for d := 9; d <= 13; d++ {
		shift(d, 9, 0, 17, 36)
	}
	for d := 16; d <= 20; d++ {
		shift(d, 8, 0, 19, 0)
	}
	for d := 23; d <= 28; d++ {
		shift(d, 9, 0, 17, 0)
	}

	staff, err := tenant.NewStaff(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := grid.New(data, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	credits, err := leave.New(data, trail)
	if err != nil {
		t.Fatal(err)
	}
	reader.UseOvertime(func(id uuid.UUID) bool { return id == tenantID }, credits, grid.LiveWeeks{})
	o := headOffice()
	o.tenant = tenantID
	clock := time.Date(2026, time.December, 2, 12, 0, 0, 0, zone)
	b := newOvertimePanel(t, o, staff, reader, func() time.Time { return clock })
	row := regexp.MustCompile(`(?s)<tr id="overtime-row-` + p.String() + `"[^>]*>.*?</tr>`)
	november := func() string {
		t.Helper()
		rec := b.do(http.MethodGet, "/admin/overtime?month=2026-11", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET November: %d\n%s", rec.Code, rec.Body.String())
		}
		r := row.FindString(rec.Body.String())
		if r == "" {
			t.Fatal("the person has no November row")
		}
		return r
	}
	// inOrder reports whether every want is in r, each after the one before.
	inOrder := func(r string, want ...string) bool {
		at := 0
		for _, w := range want {
			i := strings.Index(r[at:], w)
			if i < 0 {
				return false
			}
			at += i + len(w)
		}
		return true
	}

	if r := november(); !inOrder(r, ">-4h 41m<", ">-5h 0m<", ">+7h 0m<", ">0h 0m<") {
		t.Errorf("with Wednesday's out pending, week 1 is not -4h 41m before the other three weeks: %s", r)
	}
	in(tenantCtx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`,
		tenantID, manual, head)

	r := november()
	if !inOrder(r, `title="43h 19m worked, 40h 0m due, 8h 0m leave credit">+3h 19m<`, ">-5h 0m<", ">+7h 0m<",
		`<span class="text-ink/70" title="48h 0m worked, 48h 0m due, 0h 0m leave credit">0h 0m</span>`, ">+5h 19m<") {
		t.Errorf("November after the approval is not +3h 19m, -5h 0m, +7h 0m, a muted 0h 0m and a +5h 19m net: %s", r)
	}
	if strings.Contains(r, "week not over") {
		t.Errorf("on 2 December a November week is not over: %s", r)
	}
	clock = time.Date(2026, time.November, 25, 12, 0, 0, 0, zone)
	r = november()
	if !inOrder(r, ">+3h 19m<", ">-5h 0m<", ">+7h 0m<", "week not over", ">+5h 19m<") || strings.Count(r, "week not over") != 1 {
		t.Errorf("on 25 November the fourth week is not the one not over, or the net moved: %s", r)
	}
}
