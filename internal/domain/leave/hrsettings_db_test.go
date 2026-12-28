package leave

// hrsettings_db_test.go -- M17-24's acceptance criteria against REAL Postgres (CLAUDE.md §8): the screen's writers are
// tappa_app's (DATABASE_URL), so 00144's actor belt and the holiday's day belt bind every write under test.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// configRows counts the business's leave_types and hr_settings rows through the owner connection.
func (w *leaveWorld) configRows() (types, settings int) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM leave_types WHERE tenant_id = $1`, w.tenant).Scan(&types); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM hr_settings WHERE tenant_id = $1`, w.tenant).Scan(&settings)
	}); err != nil {
		w.t.Fatalf("count the configuration rows: %v", err)
	}
	return types, settings
}

// hrTrail is the business's hr.* audit rows: action, target and detail text, in order.
type hrTrailRow struct{ action, target, detail string }

func (w *leaveWorld) hrTrail() []hrTrailRow {
	w.t.Helper()
	var out []hrTrailRow
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT action, coalesce(target, ''), coalesce(detail::text, '') FROM audit_log
		                            WHERE tenant_id = $1 AND action LIKE 'hr.%' ORDER BY at, id`, w.tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r hrTrailRow
			if err := rows.Scan(&r.action, &r.target, &r.detail); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	}); err != nil {
		w.t.Fatalf("read the trail: %v", err)
	}
	return out
}

func (w *leaveWorld) holidaysOf(year int) []Holiday {
	w.t.Helper()
	p, err := w.svc.HRPage(context.Background(), w.as(w.owner), year)
	if err != nil {
		w.t.Fatalf("HRPage: %v", err)
	}
	return p.Holidays
}

// TestHolidaySeedDB (choice 2): the seed is idempotent on the partial index; 2026 is fourteen days with Good Friday on
// 2026-04-03; a removed holiday comes back alone; a day already live keeps its name; 1999 and 2101 are refused.
func TestHolidaySeedDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	owner := w.as(w.owner)

	n, err := w.svc.SeedHolidays(ctx, owner, 2026)
	if err != nil || n != 14 {
		t.Fatalf("the first seed: %d, %v -- want 14", n, err)
	}
	if n, err := w.svc.SeedHolidays(ctx, owner, 2026); err != nil || n != 0 {
		t.Fatalf("the second seed: %d, %v -- want 0", n, err)
	}
	days := w.holidaysOf(2026)
	if len(days) != 14 {
		t.Fatalf("2026 lists %d holidays, want 14", len(days))
	}
	var goodFriday *Holiday
	for i := range days {
		if days[i].Name == "Good Friday" {
			goodFriday = &days[i]
		}
	}
	if goodFriday == nil || goodFriday.Date != (workweek.Date{Year: 2026, Month: time.April, Day: 3}) {
		t.Fatalf("Good Friday 2026: %+v, want 2026-04-03", goodFriday)
	}

	// A renamed day keeps its name across a seed; a removed day comes back, alone.
	renamed := days[0]
	if _, err := w.svc.ChangeHoliday(ctx, owner, HolidayEdit{ID: renamed.ID, Name: "Our New Year", Kind: renamed.Kind, Paid: renamed.Paid}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := w.svc.RemoveHoliday(ctx, owner, goodFriday.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := w.holidaysOf(2026); len(got) != 13 {
		t.Fatalf("after the removal %d holidays are listed, want 13 (a removed holiday is not listed)", len(got))
	}
	if n, err := w.svc.SeedHolidays(ctx, owner, 2026); err != nil || n != 1 {
		t.Fatalf("the reseed: %d, %v -- want exactly the removed day", n, err)
	}
	for _, h := range w.holidaysOf(2026) {
		if h.ID == renamed.ID && h.Name != "Our New Year" {
			t.Errorf("the seed renamed a live day back to %q", h.Name)
		}
	}

	for _, year := range []int{1999, 2101} {
		if _, err := w.svc.SeedHolidays(ctx, owner, year); !errors.Is(err, ErrInvalid) {
			t.Errorf("seeding %d: %v, want ErrInvalid", year, err)
		}
	}
	if trail := w.hrTrail(); len(trail) == 0 || trail[0].action != ActionHolidaysSeeded || trail[0].target != "2026" {
		t.Errorf("the first trail row: %+v, want the seed of 2026", trail)
	}
}

// TestHolidayEditDB (choice 3): a second live holiday on a day is 409; the date never moves -- the edit has no date and
// the database refuses one for every role; a removed holiday is not edited.
func TestHolidayEditDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	owner := w.as(w.owner)
	day := workweek.Date{Year: 2027, Month: time.July, Day: 14}
	id, err := w.svc.AddHoliday(ctx, owner, HolidayCmd{Date: day, Name: "Founders Day", Kind: leaverules.HolidayPublic, Paid: true})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := w.svc.AddHoliday(ctx, owner, HolidayCmd{Date: day, Name: "Second", Kind: leaverules.HolidayPublic}); !errors.Is(err, ErrHolidayTaken) {
		t.Errorf("a second live holiday on the day: %v, want ErrHolidayTaken", err)
	}
	if _, err := w.svc.ChangeHoliday(ctx, owner, HolidayEdit{ID: id, Name: "Founders Day", Kind: leaverules.HolidayPublic, Paid: true}); !errors.Is(err, ErrUnchanged) {
		t.Errorf("an unchanged edit: %v, want ErrUnchanged", err)
	}
	changed, err := w.svc.ChangeHoliday(ctx, owner, HolidayEdit{ID: id, Name: "Founders' Day", Kind: leaverules.HolidayNational, Paid: false})
	if err != nil || !slices.Equal(changed, []string{"name", "kind", "paid"}) {
		t.Fatalf("the edit: %v, %v", changed, err)
	}

	// The belt: the date column cannot move, whoever writes (the owner connection here; tappa_app has no UPDATE on it).
	err = w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE public_holidays SET holiday_date = holiday_date + 1 WHERE tenant_id = $1 AND id = $2`, w.tenant, id)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "public_holidays_keep_their_day" {
		t.Errorf("moving a holiday's date: %v, want public_holidays_keep_their_day", err)
	}

	if err := w.svc.RemoveHoliday(ctx, owner, id); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := w.svc.ChangeHoliday(ctx, owner, HolidayEdit{ID: id, Name: "Again", Kind: leaverules.HolidayPublic}); !errors.Is(err, ErrUnknownHoliday) {
		t.Errorf("editing a removed holiday: %v, want ErrUnknownHoliday", err)
	}
	if err := w.svc.RemoveHoliday(ctx, owner, id); !errors.Is(err, ErrUnknownHoliday) {
		t.Errorf("removing it twice: %v, want ErrUnknownHoliday", err)
	}
	for _, h := range w.holidaysOf(2027) {
		if h.ID == id {
			t.Error("the removed holiday is still listed")
		}
	}
	// The day is free again once its holiday is removed.
	if _, err := w.svc.AddHoliday(ctx, owner, HolidayCmd{Date: day, Name: "Founders Day", Kind: leaverules.HolidayPublic, Paid: true}); err != nil {
		t.Errorf("adding the day again after its removal: %v", err)
	}
}

// TestHRSettingsDB (choices 5 and 6): the screen on a business with no rows shows the preset and writes nothing; a
// first save writes the seven preset rows and the change in one transaction -- an unchanged save writes none of them;
// the bounds are refused before the database.
func TestHRSettingsDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	owner := w.as(w.owner)

	page, err := w.svc.HRPage(ctx, owner, 0)
	if err != nil {
		t.Fatalf("HRPage: %v", err)
	}
	if page.Stored || page.Config.Settings != leaverules.PresetSettings() || page.Config.Types.Config(leaverules.Sick) != leaverules.PresetTypes().Config(leaverules.Sick) {
		t.Errorf("a business with no rows: stored %v, settings %+v", page.Stored, page.Config.Settings)
	}
	if ty, st := w.configRows(); ty != 0 || st != 0 {
		t.Fatalf("reading the screen wrote %d type and %d settings rows", ty, st)
	}

	if _, err := w.svc.SaveSettings(ctx, owner, leaverules.PresetSettings()); !errors.Is(err, ErrUnchanged) {
		t.Errorf("saving the preset unchanged: %v, want ErrUnchanged", err)
	}
	if ty, st := w.configRows(); ty != 0 || st != 0 {
		t.Fatalf("an unchanged save left %d type and %d settings rows: the materialiser is not in the save's transaction", ty, st)
	}

	next := leaverules.PresetSettings()
	next.LeaveDivisor, next.HolidayCredit = 5, false
	changed, err := w.svc.SaveSettings(ctx, owner, next)
	if err != nil || !slices.Equal(changed, []string{"leave_divisor", "holiday_credit"}) {
		t.Fatalf("the first save: %v, %v", changed, err)
	}
	if ty, st := w.configRows(); ty != 6 || st != 1 {
		t.Errorf("the first save wrote %d type and %d settings rows, want 6 and 1", ty, st)
	}
	if d, err := w.svc.LeaveDivisor(ctx, w.tenant); err != nil || d != 5 {
		t.Errorf("the divisor read back: %d, %v", d, err)
	}
	// "Today" is the service's clock in the business's zone: the page opens on its year.
	w.svc.now = func() time.Time { return time.Date(2031, time.December, 31, 23, 30, 0, 0, time.UTC) }
	if page, err := w.svc.HRPage(ctx, owner, 0); err != nil || page.Year != page.Today.Year || page.Today.Year < 2031 {
		t.Errorf("the page on the injected clock: year %d, today %v, %v", page.Year, page.Today, err)
	}
	w.svc.now = nil

	for _, bad := range []leaverules.Settings{
		{LeaveDivisor: 0, WeeklyOffCap: 2, AnnualDefaultDays: 14, BadgeAmberDays: 3},
		{LeaveDivisor: 8, WeeklyOffCap: 2, AnnualDefaultDays: 14, BadgeAmberDays: 3},
		{LeaveDivisor: 6, WeeklyOffCap: 8, AnnualDefaultDays: 14, BadgeAmberDays: 3},
		{LeaveDivisor: 6, WeeklyOffCap: 2, AnnualDefaultDays: 367, BadgeAmberDays: 3},
	} {
		if _, err := w.svc.SaveSettings(ctx, owner, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", bad, err)
		}
	}
	sick := leaverules.TypeConfig{Code: leaverules.Sick, Active: true, FullPayDays: 367, HalfPayDays: 0}
	if _, err := w.svc.SaveLeaveType(ctx, owner, sick); !errors.Is(err, ErrInvalid) {
		t.Errorf("367 sick days: %v, want ErrInvalid", err)
	}
}

// TestHRSettingsHeadOfficeDB (choice 1): a branch manager neither reads the screen nor writes any of it; head office
// (the 'all' manager) does.
func TestHRSettingsHeadOfficeDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	branch := w.as(w.branchA)
	holiday, err := w.svc.AddHoliday(ctx, w.as(w.owner), HolidayCmd{Date: workweek.Date{Year: 2026, Month: 3, Day: 2}, Name: "Ours", Kind: leaverules.HolidayPublic})
	if err != nil {
		t.Fatalf("the owner's holiday: %v", err)
	}
	if _, err := w.svc.HRPage(ctx, branch, 0); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's read: %v", err)
	}
	next := leaverules.PresetSettings()
	next.WeeklyOffCap = 3
	if _, err := w.svc.SaveSettings(ctx, branch, next); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's settings save: %v", err)
	}
	if _, err := w.svc.SeedHolidays(ctx, branch, 2026); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's seed: %v", err)
	}
	if _, err := w.svc.AddHoliday(ctx, branch, HolidayCmd{Date: workweek.Date{Year: 2026, Month: 1, Day: 2}, Name: "X", Kind: leaverules.HolidayPublic}); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's add: %v", err)
	}
	if _, err := w.svc.SaveLeaveType(ctx, branch, leaverules.TypeConfig{Code: leaverules.Annual, Active: true, RequiresApproval: true}); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's type save: %v", err)
	}
	if _, err := w.svc.ChangeHoliday(ctx, branch, HolidayEdit{ID: holiday, Name: "Theirs", Kind: leaverules.HolidayPublic}); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's edit: %v", err)
	}
	if err := w.svc.RemoveHoliday(ctx, branch, holiday); !errors.Is(err, ErrSettingsHeadOffice) {
		t.Errorf("a branch manager's removal: %v", err)
	}
	if got := w.holidaysOf(2026); len(got) != 1 || got[0].Name != "Ours" {
		t.Errorf("after the refusals the owner's holiday is %+v", got)
	}
	if ty, st := w.configRows(); ty != 0 || st != 0 {
		t.Errorf("a refused save wrote %d type and %d settings rows", ty, st)
	}
	// CONTROL: head office writes.
	if _, err := w.svc.SaveSettings(ctx, w.as(w.head), next); err != nil {
		t.Errorf("CONTROL: head office's save: %v", err)
	}
}

// TestLeaveTypeApprovalOffDB (choice 4, HR-REF §3.4/15): turning a type's approval off decides nothing -- the pending
// record stays pending, and the save says how many stay.
func TestLeaveTypeApprovalOffDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	owner := w.as(w.owner)
	on := leaverules.TypeConfig{Code: leaverules.Annual, Active: true, RequiresApproval: true}
	if _, err := w.svc.SaveLeaveType(ctx, owner, on); err != nil {
		t.Fatalf("approval on: %v", err)
	}
	id := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
	off := on
	off.RequiresApproval = false
	saved, err := w.svc.SaveLeaveType(ctx, owner, off)
	if err != nil || saved.PendingKept != 1 || !slices.Equal(saved.Changed, []string{"requires_approval"}) {
		t.Fatalf("approval off: %+v, %v -- want one pending kept", saved, err)
	}
	var steps int
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM leave_steps WHERE tenant_id = $1 AND record_id = $2`, w.tenant, id).Scan(&steps)
	}); err != nil {
		t.Fatal(err)
	}
	if steps != 0 {
		t.Errorf("the save wrote %d step(s) on the pending record, want none", steps)
	}
	page, err := w.svc.HRPage(ctx, owner, 0)
	if err != nil || page.Pending[leaverules.Annual] != 1 {
		t.Errorf("the screen's pending count: %v, %v -- want 1", page.Pending, err)
	}
	// The counts of a limited type are its own; an unlimited type carries none.
	if _, err := w.svc.SaveLeaveType(ctx, owner, leaverules.TypeConfig{Code: leaverules.Sick, Active: true, FullPayDays: 20, HalfPayDays: 30}); err != nil {
		t.Errorf("sick's counts: %v", err)
	}
	if _, err := w.svc.SaveLeaveType(ctx, owner, leaverules.TypeConfig{Code: leaverules.Annual, Active: true, FullPayDays: 1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a count on annual: %v, want ErrInvalid", err)
	}
}

// TestHRTrailDB (choice 7): every hr.* row's detail carries field names, a date, a year and a count -- never a value
// and never a holiday's name. The CONTROL: the names written are distinctive, and the rows exist.
func TestHRTrailDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	owner := w.as(w.owner)
	const secretName = "Zanzibar Lantern Festival"
	id, err := w.svc.AddHoliday(ctx, owner, HolidayCmd{Date: workweek.Date{Year: 2028, Month: 5, Day: 9}, Name: secretName, Kind: leaverules.HolidayPublic, Paid: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.ChangeHoliday(ctx, owner, HolidayEdit{ID: id, Name: secretName + " Eve", Kind: leaverules.HolidayInLieu, Paid: false}); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RemoveHoliday(ctx, owner, id); err != nil {
		t.Fatal(err)
	}
	next := leaverules.PresetSettings()
	next.AnnualDefaultDays, next.BadgeAmberDays = 211, 177
	if _, err := w.svc.SaveSettings(ctx, owner, next); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SaveLeaveType(ctx, owner, leaverules.TypeConfig{Code: leaverules.Maternity, Active: false, FullPayDays: 233, HalfPayDays: 199}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SeedHolidays(ctx, owner, 2028); err != nil {
		t.Fatal(err)
	}

	allowedKeys := map[string]bool{"fields": true, "date": true, "year": true, "added": true}
	allowedFields := map[string]bool{"leave_divisor": true, "weekly_off_cap": true, "annual_default_days": true,
		"badge_amber_days": true, "holiday_credit": true, "active": true, "requires_approval": true, "full_pay_days": true,
		"half_pay_days": true, "name": true, "kind": true, "paid": true}
	actions := map[string]bool{}
	for _, row := range w.hrTrail() {
		actions[row.action] = true
		for _, leak := range []string{"Zanzibar", "Lantern"} {
			if strings.Contains(row.detail, leak) || strings.Contains(row.target, leak) {
				t.Errorf("%s carries the holiday's name: %s / %s", row.action, row.target, row.detail)
			}
		}
		// The values (the target is an id, a code or a year, whose digits may happen to hold these).
		for _, leak := range []string{"in_lieu", "211", "177", "233", "199"} {
			if strings.Contains(row.detail, leak) {
				t.Errorf("%s carries the value %q: %s", row.action, leak, row.detail)
			}
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(row.detail), &d); err != nil {
			t.Fatalf("%s detail: %v", row.action, err)
		}
		for k, v := range d {
			if !allowedKeys[k] {
				t.Errorf("%s detail carries the key %q", row.action, k)
			}
			if k == "fields" {
				for _, f := range v.([]any) {
					if !allowedFields[f.(string)] {
						t.Errorf("%s names the field %v", row.action, f)
					}
				}
			}
		}
	}
	for _, a := range []string{ActionHolidayAdded, ActionHolidayChanged, ActionHolidayRemoved, ActionSettingsChanged,
		ActionLeaveTypeChanged, ActionHolidaysSeeded} {
		if !actions[a] {
			t.Errorf("CONTROL: no %s row", a)
		}
	}
}

// TestPendingByTypeDB (choice 4's count): a record waits when it is live, not approved, and born pending OR submitted
// from a planned label; a rejected, a cancelled and an approved record do not.
func TestPendingByTypeDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
	submitted := w.planned(w.employee, "annual", w.day(1), w.owner)
	w.step(submitted, "submitted", w.owner)
	for i, end := range []string{"rejected", "cancelled", "approved"} {
		id := w.record(rec{person: w.employee, code: "annual", from: w.day(2 + i), to: w.day(2 + i), born: "pending", by: w.branchA})
		w.step(id, end, w.owner)
	}
	w.planned(w.employee, "annual", w.day(5), w.owner) // a planned label alone waits for nothing
	page, err := w.svc.HRPage(ctx, w.as(w.owner), 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Pending[leaverules.Annual] != 2 {
		t.Errorf("annual's pending count: %d, want 2 (the born-pending record and the submitted label)", page.Pending[leaverules.Annual])
	}
	if len(page.Pending) != 1 {
		t.Errorf("pending counts by type: %v, want annual alone", page.Pending)
	}
}
