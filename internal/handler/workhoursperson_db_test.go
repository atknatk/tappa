package handler

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/pdf/pdftest"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/xlsx"
	"github.com/atknatk/tappa/test/dbenv"
)

// personFileActor is the lock's head office writer (an owner of the business).
type personFileActor struct{ tenant, admin uuid.UUID }

func (a personFileActor) TenantID() uuid.UUID    { return a.tenant }
func (a personFileActor) AdminUserID() uuid.UUID { return a.admin }
func (a personFileActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// TestPersonFilesDB_ABranchsFilesCarryNoTimeOutOfItsView (M17-36 Kabul 13, Q99 (b)): grid's
// TestPersonDB_TheCardsDaysReadTheLock world -- p homed at A, 09-12 at A and 13-15 at B on Tuesday, A's week locked by
// head office. The real reader in each view, then the person's real XLSX and PDF: A's branch's files name B and its
// 2h 0m but carry neither of the pair's times; head office's carry "13:00 – 15:00" (the control: the scan would see it).
func TestPersonFilesDB_ABranchsFilesCarryNoTimeOutOfItsView(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	// Last week: every day of it is over, whatever the hour the test runs.
	week := workweek.WeekOf(workweek.WeekAt(time.Now(), zone).Monday().AddDays(-7))
	tenantID := uuid.New()
	exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-36 files', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		tenantID, "VAT-M1736-"+tenantID.String())
	venue := func(name string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, $2) RETURNING id`, tenantID, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := venue("m17-34 A"), venue("m17-34 B")
	head := seedManualWriter(t, data, tenantID, uuid.New())
	p := uuid.New()
	exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-36 Person', 'active', now())`,
		p, tenantID, a)
	exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		tenantID, p, a, week.Monday().AddDays(-56).String())
	tap := func(at uuid.UUID, i, hh int, dir string) {
		t.Helper()
		d := week.Monday().AddDays(i)
		when := time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, zone)
		tx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', $5)`, tenantID, p, at, when, dir); err != nil {
			t.Fatalf("a tap: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tap(a, 1, 9, "in")
	tap(a, 1, 12, "out")
	tap(b, 1, 13, "in")
	tap(b, 1, 15, "out")
	svc, err := grid.New(data, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	locks, err := worklock.New(data, trail, func(id uuid.UUID) bool { return id == tenantID }, svc, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	dbenv.RetryLockWait(t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		_, err := locks.Lock(ctx, personFileActor{tenantID, head}, tenant.Unit{LocationID: a}, week)
		return err
	})
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	const name = "M17-36 Person"
	files := func(t *testing.T, view permission.View) (workhours.PersonDays, string, string) {
		t.Helper()
		d, err := svc.Person(ctx, workhours.PersonQuery{TenantID: tenantID, EmployeeID: p, Range: week.Range(), View: view})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := xlsx.Write(personSheet(name, d))
		if err != nil {
			t.Fatal(err)
		}
		pdfDoc, err := personPDF(faces, name, d)
		if err != nil {
			t.Fatal(err)
		}
		f, err := pdftest.Parse(pdfDoc)
		if err != nil {
			t.Fatalf("the PDF is not well formed: %v", err)
		}
		runs, err := f.Runs()
		if err != nil {
			t.Fatalf("extract: %v", err)
		}
		return d, whSheetXML(t, doc), joined(runs)
	}

	t.Run("the A branch", func(t *testing.T) {
		d, sheet, text := files(t, permission.ViewOf(a))
		masked := 0
		for _, day := range d.Days {
			for _, pr := range day.Pairs {
				if pr.Masked {
					masked++
					if !pr.In.IsZero() || !pr.Out.IsZero() || pr.Open || pr.Minutes != 120 {
						t.Errorf("the masked line %+v, want no times, not open, B's 120 minutes", pr)
					}
				}
			}
		}
		if masked != 1 {
			t.Errorf("masked lines %d, want B's one", masked)
		}
		for file, body := range map[string]string{"the sheet": sheet, "the PDF": text} {
			for _, never := range []string{"13:00", "15:00"} {
				if strings.Contains(body, never) {
					t.Errorf("%s carries %q, a time at B (out of the view)", file, never)
				}
			}
			for _, want := range []string{"m17-34 B", "2h 0m"} {
				if !strings.Contains(body, want) {
					t.Errorf("%s lacks %q (Q99 (b): B's name and minutes)", file, want)
				}
			}
		}
	})
	t.Run("head office", func(t *testing.T) {
		_, sheet, text := files(t, permission.ViewAll())
		for file, body := range map[string]string{"the sheet": sheet, "the PDF": text} {
			if !strings.Contains(body, "13:00 – 15:00") {
				t.Errorf("%s lacks B's pair %q: the branch's scan would prove nothing", file, "13:00 – 15:00")
			}
		}
	})
}
