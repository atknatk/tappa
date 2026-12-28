//go:build planseed

package shifts

// planseed_db_test.go -- `make seed-shifts` (M17-19; M17-15's hand-over, items 12 and 13): the dev seed's KF St
// Julians crew planned for three weeks through the plan's own writes, as the owner.
//
// 🔴 IT IS A DATA GENERATOR, NOT A TEST, AND THE BUILD TAG KEEPS IT OUT OF `make test`. `make lint` vets it under
// the tag (it compiles in CI), nothing runs it there, and no binary holds it (a _test.go file never is).
//
// 🔴 IT WRITES NO PLAN ROW BY HAND. Every row goes through the service the panel calls: ReplaceDays for the first
// week, SaveTemplate from it, CopyWeek into the second week (timed -- the copy's duration on the seed, M17-15 item 12)
// and ApplyTemplate onto the third. planned_shifts and shift_log are append-only (00142) and nothing is deleted, ever.
//
// 🔴 IT REFUSES ANY DATABASE BUT A DEVELOPMENT ONE, before it writes: TAPPA_ENV=dev, both DSNs on a loopback host,
// the owner role sees every row, and the dev seed's Kebab Factory tenant exists (make seed). A unit whose three
// weeks already hold a live row is refused ("planned once per window"): the seed never rewrites a plan.
//
// THE WEEKS are the three after this one in Europe/Malta (next week is open until its Monday begins -- the plan
// lock). THE CREW is KF St Julians' active people (the reference crew, fixtures.LocKFStJulians), in id order: five
// working days each, the two days off rotating; the first person (the venue's manager) works a split shift, the
// others alternate early (10:00-16:00) and late (16:00-22:00). No day label is planned: the dev seed's people carry
// no employment type, and the label arm refuses a label without one (leaverules.ReasonNoEmploymentType).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/fixtures"
)

func TestSeedDB_KFStJuliansPlan(t *testing.T) {
	if env := os.Getenv("TAPPA_ENV"); env != config.EnvDev {
		t.Fatalf("refused: TAPPA_ENV is %q; this seed writes only to a dev database", env)
	}
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	for name, dsn := range map[string]string{"DATABASE_URL": appDSN, "DATABASE_MIGRATE_URL": ownerDSN} {
		if !planSeedLoopback(dsn) {
			t.Fatalf("refused: %s is not a database on a loopback host", name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	data, err := db.New(ctx, &config.Config{Env: config.EnvDev, DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer data.Close()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	defer func() {
		if err := owner.Close(context.Background()); err != nil {
			t.Logf("close the owner connection: %v", err)
		}
	}()
	if err := planSeedIsDev(ctx, owner); err != nil {
		t.Fatalf("refused: %v", err)
	}
	crew, err := planSeedCrew(ctx, owner)
	if err != nil {
		t.Fatalf("read the crew: %v", err)
	}
	if len(crew) == 0 {
		t.Fatal("refused: KF St Julians has no active person with a home unit (make seed)")
	}

	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(data, WithTrail(trail))
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	first := workweek.WeekAt(time.Now(), zone).Next()
	weeks := []workweek.Week{first, first.Next(), first.Next().Next()}
	unit := Unit{LocationID: fixtures.LocKFStJulians}
	for _, wk := range weeks {
		rows, err := svc.UnitWeek(ctx, fixtures.TenantKF, unit, wk)
		if err != nil {
			t.Fatalf("read the week of %s: %v", wk, err)
		}
		if len(rows) > 0 {
			t.Fatalf("refused: KF St Julians' week of %s already holds %d planned row(s); the seed plans a window once "+
				"and never rewrites a plan (run it again after that week has passed)", wk, len(rows))
		}
	}
	actor := testActor{tenant: fixtures.TenantKF, admin: fixtures.AdminKFOwner}

	// Week 1: each person's five days, one replace of days per person.
	split := []shiftplan.Shift{{Start: 10 * 60, End: 14 * 60}, {Start: 17 * 60, End: 22 * 60}}
	early := []shiftplan.Shift{{Start: 10 * 60, End: 16 * 60}}
	late := []shiftplan.Shift{{Start: 16 * 60, End: 22 * 60}}
	days := weeks[0].Days()
	for i, id := range crew {
		var dates []workweek.Date
		for d := range 7 {
			if d != i%7 && d != (i+1)%7 {
				dates = append(dates, days[d])
			}
		}
		slices := early
		switch {
		case i == 0:
			slices = split
		case i%2 == 0:
			slices = late
		}
		if _, err := svc.ReplaceDays(ctx, actor, ReplaceDays{EmployeeID: id, Unit: unit, Dates: dates, Slices: slices}); err != nil {
			t.Fatalf("plan person %d of %d in the week of %s: %v", i+1, len(crew), weeks[0], err)
		}
	}

	saved, err := svc.SaveTemplate(ctx, actor, SaveTemplate{Unit: unit, Source: weeks[0], Name: "St Julians standard " + weeks[0].Monday().String()})
	if err != nil {
		t.Fatalf("save the template: %v", err)
	}

	start := time.Now()
	copied, err := svc.CopyWeek(ctx, actor, CopyWeek{Unit: unit, Source: weeks[0], Target: weeks[1], Mode: ModeCheck})
	took := time.Since(start)
	if err != nil {
		t.Fatalf("copy the week of %s into %s: %v", weeks[0], weeks[1], err)
	}

	applied, err := svc.ApplyTemplate(ctx, actor, ApplyTemplate{TemplateID: saved.ID, Target: weeks[2], Mode: ModeCheck})
	if err != nil {
		t.Fatalf("apply the template onto the week of %s: %v", weeks[2], err)
	}
	t.Logf("KF St Julians planned: %d people; week of %s written by replace of days; template %s (%d worked slots); "+
		"week of %s copied (%d days) in %s; week of %s from the template (%d days)",
		len(crew), weeks[0], saved.ID, saved.Worked, weeks[1], copied.Created, took, weeks[2], applied.Created)
}

// planSeedCrew are KF St Julians' active people whose home unit is the venue, in id order.
func planSeedCrew(ctx context.Context, owner *pgx.Conn) ([]uuid.UUID, error) {
	rows, err := owner.Query(ctx, `SELECT e.id FROM employees AS e
	                               WHERE e.tenant_id = $1 AND e.location_id = $2 AND e.status = 'active'
	                                 AND EXISTS (SELECT 1 FROM employee_unit_assignments AS a WHERE a.tenant_id = e.tenant_id AND a.employee_id = e.id)
	                               ORDER BY e.id`, fixtures.TenantKF, fixtures.LocKFStJulians)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// planSeedIsDev asks the database which kind it is: the owner role sees every row, and the dev seed is there.
func planSeedIsDev(ctx context.Context, owner *pgx.Conn) error {
	var bypass, seeded bool
	if err := owner.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		return fmt.Errorf("the RLS-bypass probe: %w", err)
	}
	if !bypass {
		return errors.New("DATABASE_MIGRATE_URL's role neither is a superuser nor has BYPASSRLS: row level security would hide the crew")
	}
	if err := owner.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tenants WHERE id = $1)`, fixtures.TenantKF).Scan(&seeded); err != nil {
		return err
	}
	if !seeded {
		return errors.New("this database has no dev seed (make seed): it is not a development database")
	}
	return nil
}

// planSeedLoopback is the timesheet seed's loopback rule (internal/domain/checkin/timesheetseed_db_test.go): a
// postgres:// URL whose one host is localhost or a loopback address; a host= or hostaddr= in the query, a host list
// and a keyword string are refused rather than parsed.
func planSeedLoopback(dsn string) bool {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || strings.Contains(u.Host, ",") {
		return false
	}
	for k := range u.Query() {
		if k = strings.ToLower(k); k == "host" || k == "hostaddr" {
			return false
		}
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
