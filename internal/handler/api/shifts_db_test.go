package api

// shifts_db_test.go -- GET /v1/shifts over the REAL chain, the shipped reader and the database (M17-44, Kabul 1-9 and
// 14): which rows the period read lists, the night slice and the two DST rules on the wire, the units and the location
// filter, the archived person, a replace-day's new ids, the cursor's parts, the answer's exact keys, the scope, RLS and
// the statements' plans. The plan's rows are written as the panel's replace-day writes them (a parent entry, the slice,
// its 'created' child; a removal is a new parent and a 'removed' child), on the owner connection: the writer's actor
// and plan-lock belts are tappa_app's (00142), and this file proves the read, not the write path.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/oauth"
)

// planSlice writes one live slice of person at venue (department nil: the venue unit) on day, under its own
// replace-day entry -- written by b's owner -- in one owner transaction (the 'created' child is a deferred belt).
func (w *punchWorld) planSlice(b punchBiz, person, venue uuid.UUID, dept *uuid.UUID, day, start, end string) uuid.UUID {
	w.r.t.Helper()
	var shift uuid.UUID
	w.ownerTx(func(tx pgx.Tx) error {
		var parent uuid.UUID
		if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
		                              VALUES ($1, 'replace_days', $2, $3, $4) RETURNING id`, b.id, venue, dept, b.admin).Scan(&parent); err != nil {
			return err
		}
		var err error
		shift, err = w.insertSlice(tx, b, parent, person, venue, dept, day, start, end)
		return err
	})
	return shift
}

// insertSlice is one planned row and its 'created' child under parent.
func (w *punchWorld) insertSlice(tx pgx.Tx, b punchBiz, parent, person, venue uuid.UUID, dept *uuid.UUID, day, start, end string) (uuid.UUID, error) {
	var shift uuid.UUID
	if err := tx.QueryRow(w.ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
	                              VALUES ($1, $2, $3, $4, $5::date, $6::time, $7::time, $8) RETURNING id`,
		b.id, person, venue, dept, day, start, end, b.admin).Scan(&shift); err != nil {
		return uuid.Nil, err
	}
	_, err := tx.Exec(w.ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
	                          VALUES ($1, $2, 'created', $3, $4, $5, $6)`, b.id, parent, venue, dept, shift, b.admin)
	return shift, err
}

// replaceSlice is a replace-day of one cell: under one new entry, shift's 'removed' child and, when again is set, a
// new row of the same fields (the write path rewrites an unchanged slice too -- choice 6). It returns the new row.
func (w *punchWorld) replaceSlice(b punchBiz, shift, person, venue uuid.UUID, dept *uuid.UUID, day, start, end string, again bool) uuid.UUID {
	w.r.t.Helper()
	var fresh uuid.UUID
	w.ownerTx(func(tx pgx.Tx) error {
		var parent uuid.UUID
		if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
		                              VALUES ($1, 'replace_days', $2, $3, $4) RETURNING id`, b.id, venue, dept, b.admin).Scan(&parent); err != nil {
			return err
		}
		if _, err := tx.Exec(w.ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
		                             VALUES ($1, $2, 'removed', $3, $4, $5, $6)`, b.id, parent, venue, dept, shift, b.admin); err != nil {
			return err
		}
		if !again {
			return nil
		}
		var err error
		fresh, err = w.insertSlice(tx, b, parent, person, venue, dept, day, start, end)
		return err
	})
	return fresh
}

func (w *punchWorld) ownerTx(fn func(tx pgx.Tx) error) {
	w.r.t.Helper()
	tx, err := w.r.owner.Begin(w.ctx)
	if err != nil {
		w.r.t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		if rb := tx.Rollback(w.ctx); rb != nil {
			w.r.t.Errorf("rollback: %v", rb)
		}
		w.r.t.Fatal(err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.r.t.Fatal(err)
	}
}

// shiftsWire is the page as decoded for the assertions.
type shiftsWire struct {
	Authoritative bool `json:"authoritative"`
	Period        struct {
		From, To, TimeZone string
	} `json:"period"`
	Data []struct {
		ID       string `json:"id"`
		Employee struct {
			ID           string  `json:"id"`
			ExternalRef  *string `json:"externalRef"`
			EmployeeCode *string `json:"employeeCode"`
		} `json:"employee"`
		Location struct {
			ID          string  `json:"id"`
			ExternalRef *string `json:"externalRef"`
			Name        string  `json:"name"`
		} `json:"location"`
		Department *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"department"`
		WorkDate    string `json:"workDate"`
		Start       string `json:"start"`
		End         string `json:"end"`
		EndsNextDay bool   `json:"endsNextDay"`
		StartsAt    string `json:"startsAt"`
		EndsAt      string `json:"endsAt"`
	} `json:"data"`
	HasMore    bool    `json:"hasMore"`
	NextCursor *string `json:"nextCursor"`
}

// shifts reads one page as raw, which must answer 200.
func (w *punchWorld) shifts(raw, query string) shiftsWire {
	w.r.t.Helper()
	rec := w.r.do(http.MethodGet, "/v1/shifts?"+query, raw, "")
	if rec.Code != http.StatusOK {
		w.r.t.Fatalf("GET /v1/shifts?%s: %d %s", query, rec.Code, rec.Body.String())
	}
	var p shiftsWire
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		w.r.t.Fatal(err)
	}
	return p
}

func (p shiftsWire) ids() []string {
	out := make([]string, 0, len(p.Data))
	for _, it := range p.Data {
		out = append(out, it.ID)
	}
	return out
}

// matchKey is choice 6's key of an item: (employee, workDate, start, end, location, department).
func (p shiftsWire) matchKeys() []string {
	out := make([]string, 0, len(p.Data))
	for _, it := range p.Data {
		dep := "-"
		if it.Department != nil {
			dep = it.Department.ID
		}
		out = append(out, strings.Join([]string{it.Employee.ID, it.WorkDate, it.Start, it.End, it.Location.ID, dep}, "|"))
	}
	return out
}

// TestShiftsAPI_TheLiveRowsOfThePeriod (Kabul 1, S2, S7): the read lists the period's live rows only -- not a removed
// row, not another business's, not a day outside the range -- and a business marked connected to its RMS reads the
// same rows, its page saying it is not the plan of record.
func TestShiftsAPI_TheLiveRowsOfThePeriod(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	live := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-03", "09:00", "17:00")
	gone := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-04", "09:00", "17:00")
	w.replaceSlice(kf, gone, kf.emp, kf.venue, nil, "2026-11-04", "09:00", "17:00", false)
	w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-01", "09:00", "17:00") // the day before the range
	w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-09", "09:00", "17:00") // the day after it
	other := w.planSlice(w.km, w.km.emp, w.km.venue, nil, "2026-11-03", "09:00", "17:00")

	q := "from=2026-11-02&to=2026-11-08"
	before := w.shifts(kf.raw, q)
	if want := []string{"shf_" + live.String()}; !slices.Equal(before.ids(), want) {
		t.Fatalf("the period's live rows %v, want %v", before.ids(), want)
	}
	if !before.Authoritative || before.Period.From != "2026-11-02" || before.Period.To != "2026-11-08" || before.Period.TimeZone != "Europe/Malta" {
		t.Errorf("an unconnected business's page: %+v", before)
	}
	if before.HasMore || before.NextCursor != nil {
		t.Errorf("a one-row page says there is more: %+v", before)
	}
	if km := w.shifts(w.km.raw, q); !slices.Equal(km.ids(), []string{"shf_" + other.String()}) {
		t.Errorf("KM's page %v, want its own row alone", km.ids())
	}

	w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, kf.id)
	t.Cleanup(func() {
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, kf.id); err != nil {
			t.Errorf("cleanup the RMS mark: %v", err)
		}
	})
	after := w.shifts(kf.raw, q)
	if after.Authoritative {
		t.Errorf("a connected business's page says Taptime holds the plan of record")
	}
	if !slices.Equal(after.ids(), before.ids()) || !slices.Equal(after.matchKeys(), before.matchKeys()) {
		t.Errorf("connected %v, unconnected %v: the rows are not the same (S2)", after.ids(), before.ids())
	}
}

// TestShiftsAPI_TheNightSliceAndTheDSTInstants (Kabul 2 and 3): a slice belongs to the day it starts; one whose end is
// at or before its start -- 00:00 among them -- ends on the next day; and Malta's two DST days give choice 14's
// instants (the spring gap's transition, the autumn repeat's earlier instant), so a 22:00-06:00 night slice across the
// spring change is 7 hours of instants and one across the autumn change 9 (guide §9.6: the wall clock is the plan).
func TestShiftsAPI_TheNightSliceAndTheDSTInstants(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	tests := []struct {
		name, day, start, end string
		nextDay               bool
		startsAt, endsAt      string
	}{
		{"a night slice", "2027-01-12", "22:00", "06:00", true, "2027-01-12T21:00:00Z", "2027-01-13T05:00:00Z"},
		{"an end at midnight", "2027-01-19", "18:00", "00:00", true, "2027-01-19T17:00:00Z", "2027-01-19T23:00:00Z"},
		{"a day slice", "2027-06-15", "09:00", "17:00", false, "2027-06-15T07:00:00Z", "2027-06-15T15:00:00Z"},
		{"a start in the spring gap", "2027-03-28", "02:30", "06:00", false, "2027-03-28T01:00:00Z", "2027-03-28T04:00:00Z"},
		{"a start in the autumn repeat", "2027-10-31", "02:30", "06:00", false, "2027-10-31T00:30:00Z", "2027-10-31T05:00:00Z"},
		{"a night slice across the spring change, 7 hours", "2027-03-27", "22:00", "06:00", true, "2027-03-27T21:00:00Z", "2027-03-28T04:00:00Z"},
		{"a night slice across the autumn change, 9 hours", "2027-10-30", "22:00", "06:00", true, "2027-10-30T20:00:00Z", "2027-10-31T05:00:00Z"},
	}
	// One loop, no subtests: the world's helpers fail the test they were built with.
	for _, tc := range tests {
		id := w.planSlice(kf, kf.emp, kf.venue, nil, tc.day, tc.start, tc.end)
		p := w.shifts(kf.raw, "from="+tc.day+"&to="+tc.day)
		if len(p.Data) != 1 || p.Data[0].ID != "shf_"+id.String() {
			t.Errorf("%s: the day's page %v, want the one slice", tc.name, p.ids())
			continue
		}
		it := p.Data[0]
		if it.WorkDate != tc.day || it.Start != tc.start || it.End != tc.end || it.EndsNextDay != tc.nextDay ||
			it.StartsAt != tc.startsAt || it.EndsAt != tc.endsAt {
			t.Errorf("%s: the slice %+v, want %s %s-%s next day %v, %s to %s", tc.name, it, tc.day, tc.start, tc.end, tc.nextDay, tc.startsAt, tc.endsAt)
		}
	}
	// The night slice is the day it starts on: the next day's read does not list it.
	if p := w.shifts(kf.raw, "from=2027-01-13&to=2027-01-13"); len(p.Data) != 0 {
		t.Errorf("the morning after the night slice lists %v", p.ids())
	}
}

// TestShiftsAPI_TheUnitsAndTheLocationFilter (Kabul 4, choice 12): a venue unit's slice has department null, a
// department's carries dep_ and its name; location reads every unit of one venue; an empty or malformed location is
// 400 with details.parameter location, a ref this business does not hold (another business's among them) is 404, an
// inactive venue is a venue, a venue without a ref is listed unfiltered with externalRef null, and location twice is
// 400.
func TestShiftsAPI_TheUnitsAndTheLocationFilter(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	var two, bare uuid.UUID
	if err := w.r.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'KF Second', 'KF-TWO') RETURNING id`, kf.id).Scan(&two); err != nil {
		t.Fatal(err)
	}
	if err := w.r.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'KF Bare') RETURNING id`, kf.id).Scan(&bare); err != nil {
		t.Fatal(err)
	}
	kitchen := uuid.New()
	w.exec(`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'Kitchen')`, kitchen, kf.id, two)
	day := "2026-11-03"
	home := w.planSlice(kf, kf.emp, kf.venue, nil, day, "06:00", "07:00")
	twoVenue := w.planSlice(kf, kf.emp, two, nil, day, "08:00", "09:00")
	twoKitchen := w.planSlice(kf, kf.emp, two, &kitchen, day, "10:00", "11:00")
	bareVenue := w.planSlice(kf, kf.emp, bare, nil, day, "12:00", "13:00")
	q := "from=" + day + "&to=" + day

	all := w.shifts(kf.raw, q)
	want := []string{"shf_" + home.String(), "shf_" + twoVenue.String(), "shf_" + twoKitchen.String(), "shf_" + bareVenue.String()}
	if !slices.Equal(all.ids(), want) {
		t.Fatalf("the business's day %v, want %v", all.ids(), want)
	}
	for i, it := range all.Data {
		switch i {
		case 2:
			if it.Department == nil || it.Department.ID != "dep_"+kitchen.String() || it.Department.Name != "Kitchen" {
				t.Errorf("the department's slice: %+v", it.Department)
			}
		default:
			if it.Department != nil {
				t.Errorf("a venue unit's slice %s names a department %+v", it.ID, it.Department)
			}
		}
	}
	if b := all.Data[3].Location; b.ID != "loc_"+bare.String() || b.ExternalRef != nil || b.Name != "KF Bare" {
		t.Errorf("the venue without a ref: %+v", b)
	}
	if h := all.Data[0]; h.Location.ExternalRef == nil || *h.Location.ExternalRef != "KF-LOC" || h.Employee.ID != "emp_"+kf.emp.String() ||
		h.Employee.ExternalRef == nil || *h.Employee.ExternalRef != "KF-EMP" || h.Employee.EmployeeCode == nil || *h.Employee.EmployeeCode != "KF-C1" {
		t.Errorf("the home venue's slice: %+v", h)
	}

	if p := w.shifts(kf.raw, q+"&location=KF-TWO"); !slices.Equal(p.ids(), want[1:3]) {
		t.Errorf("KF-TWO's units %v, want %v", p.ids(), want[1:3])
	}
	w.exec(`UPDATE locations SET active = false WHERE id = $1`, two)
	if p := w.shifts(kf.raw, q+"&location=KF-TWO"); !slices.Equal(p.ids(), want[1:3]) {
		t.Errorf("the inactive KF-TWO's units %v, want %v (K-20)", p.ids(), want[1:3])
	}
	for _, c := range []struct {
		name, query string
		status      int
		code        Code
		parameter   string
	}{
		{"an empty location", q + "&location=", http.StatusBadRequest, CodeInvalidRequest, paramLocation},
		{"a malformed location", q + "&location=" + url.QueryEscape("KF TWO"), http.StatusBadRequest, CodeInvalidRequest, paramLocation},
		{"a location that starts with a mark", q + "&location=-KF", http.StatusBadRequest, CodeInvalidRequest, paramLocation},
		{"a location never held", q + "&location=KF-NONE", http.StatusNotFound, CodeNotFound, ""},
		{"another business's location", q + "&location=KM-LOC", http.StatusNotFound, CodeNotFound, ""},
		{"location twice", q + "&location=KF-TWO&location=KF-TWO", http.StatusBadRequest, CodeInvalidRequest, ""},
	} {
		rec := w.r.do(http.MethodGet, "/v1/shifts?"+c.query, kf.raw, "")
		if rec.Code != c.status {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		p := problemOf(t, rec)
		if p.Code != c.code {
			t.Errorf("%s: %s", c.name, rec.Body.String())
			continue
		}
		if c.parameter != "" && p.Details["parameter"] != c.parameter {
			t.Errorf("%s: details %v", c.name, p.Details)
		}
		if c.status == http.StatusNotFound && p.Message != problemLocationNotFound.Message {
			t.Errorf("%s: the sentence %q is not the employment endpoint's", c.name, p.Message)
		}
	}
}

// TestShiftsAPI_AnArchivedPersonsSliceIsListed (Kabul 5, choice 3): the read is the plan, not the grid's drawing.
func TestShiftsAPI_AnArchivedPersonsSliceIsListed(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	id := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-05", "09:00", "17:00")
	w.exec(`UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE id = $1`, kf.emp)
	if p := w.shifts(kf.raw, "from=2026-11-05&to=2026-11-05"); !slices.Equal(p.ids(), []string{"shf_" + id.String()}) {
		t.Errorf("the archived person's day %v, want their live slice", p.ids())
	}
}

// TestShiftsAPI_AReplaceDayGivesNewIDsAndTheSameKeys (Kabul 6, choice 6): a cell rewritten with the same slice reads
// back under a new id with the same match key.
func TestShiftsAPI_AReplaceDayGivesNewIDsAndTheSameKeys(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	q := "from=2026-11-06&to=2026-11-06"
	first := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-06", "09:00", "17:00")
	before := w.shifts(kf.raw, q)
	second := w.replaceSlice(kf, first, kf.emp, kf.venue, nil, "2026-11-06", "09:00", "17:00", true)
	after := w.shifts(kf.raw, q)
	if !slices.Equal(before.ids(), []string{"shf_" + first.String()}) || !slices.Equal(after.ids(), []string{"shf_" + second.String()}) {
		t.Fatalf("before %v, after %v: the rewrite's new row is not the read", before.ids(), after.ids())
	}
	if !slices.Equal(before.matchKeys(), after.matchKeys()) {
		t.Errorf("the match key moved: %v -> %v", before.matchKeys(), after.matchKeys())
	}
}

// TestShiftsAPI_TheCursor (Kabul 7, choice 7, choice 10): a walk of limit 1 reads every slice once in (workDate,
// start, id) order; each part of a cursor is checked on its own; a cursor of another range, venue or walk is 400; an
// unknown location with another venue's cursor is 404 (the location before the binding).
func TestShiftsAPI_TheCursor(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	var two uuid.UUID
	if err := w.r.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'KF Second', 'KF-TWO') RETURNING id`, kf.id).Scan(&two); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"shf_" + w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-02", "08:00", "12:00").String(),
		"shf_" + w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-02", "13:00", "17:00").String(),
		"shf_" + w.planSlice(kf, kf.emp, two, nil, "2026-11-03", "06:00", "10:00").String(),
		"shf_" + w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-04", "22:00", "06:00").String(),
	}
	q := "from=2026-11-02&to=2026-11-08"
	var got []string
	cursor := ""
	var first string
	for pages := 0; ; pages++ {
		if pages > len(want) {
			t.Fatalf("the walk does not end: %v", got)
		}
		p := w.shifts(kf.raw, q+"&limit=1"+cursor)
		got = append(got, p.ids()...)
		if (p.NextCursor != nil) != p.HasMore {
			t.Fatalf("nextCursor %v with hasMore %v", p.NextCursor, p.HasMore)
		}
		if !p.HasMore {
			break
		}
		if first == "" {
			first = *p.NextCursor
		}
		cursor = "&cursor=" + url.QueryEscape(*p.NextCursor)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the walk %v, want %v", got, want)
	}

	// first: shc_20261102_0480_<id>_<binding>.
	parts := strings.Split(strings.TrimPrefix(first, shiftsCursorPrefix), "_")
	if !strings.HasPrefix(first, shiftsCursorPrefix) || len(parts) != 4 || parts[0] != "20261102" || parts[1] != "0480" {
		t.Fatalf("the first cursor %q", first)
	}
	flip := func(s string) string {
		if s[len(s)-1] == '0' {
			return s[:len(s)-1] + "1"
		}
		return s[:len(s)-1] + "0"
	}
	join := func(prefix string, p ...string) string { return prefix + strings.Join(p, "_") }
	location := func(at string) string {
		rec := w.r.do(http.MethodGet, "/v1/shifts?"+q+"&location="+at+"&limit=1", kf.raw, "")
		var p shiftsWire
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.NextCursor == nil {
			t.Fatalf("a walk at %s: %d %s", at, rec.Code, rec.Body.String())
		}
		return *p.NextCursor
	}
	homeCursor := location("KF-LOC")
	for _, c := range []struct {
		name, query string
		status      int
	}{
		{"the prefix", q + "&cursor=" + join("shx_", parts...), http.StatusBadRequest},
		{"the item's prefix", q + "&cursor=" + join(shiftIDPrefix, parts...), http.StatusBadRequest},
		{"a day before the range", q + "&cursor=" + join(shiftsCursorPrefix, "20261101", parts[1], parts[2], parts[3]), http.StatusBadRequest},
		{"a day after the range", q + "&cursor=" + join(shiftsCursorPrefix, "20261109", parts[1], parts[2], parts[3]), http.StatusBadRequest},
		{"a day that is no date", q + "&cursor=" + join(shiftsCursorPrefix, "20261131", parts[1], parts[2], parts[3]), http.StatusBadRequest},
		{"the minute 1440", q + "&cursor=" + join(shiftsCursorPrefix, parts[0], "1440", parts[2], parts[3]), http.StatusBadRequest},
		{"a three-digit minute", q + "&cursor=" + join(shiftsCursorPrefix, parts[0], "480", parts[2], parts[3]), http.StatusBadRequest},
		{"an upper-case id", q + "&cursor=" + join(shiftsCursorPrefix, parts[0], parts[1], strings.ToUpper(parts[2]), parts[3]), http.StatusBadRequest},
		{"a short id", q + "&cursor=" + join(shiftsCursorPrefix, parts[0], parts[1], parts[2][1:], parts[3]), http.StatusBadRequest},
		{"the binding", q + "&cursor=" + join(shiftsCursorPrefix, parts[0], parts[1], parts[2], flip(parts[3])), http.StatusBadRequest},
		{"another range", "from=2026-11-02&to=2026-11-09&cursor=" + first, http.StatusBadRequest},
		{"the business's cursor at one venue", q + "&location=KF-LOC&cursor=" + first, http.StatusBadRequest},
		{"one venue's cursor for the business", q + "&cursor=" + homeCursor, http.StatusBadRequest},
		{"one venue's cursor at another", q + "&location=KF-TWO&cursor=" + homeCursor, http.StatusBadRequest},
		{"an unknown location with another venue's cursor", q + "&location=KF-NONE&cursor=" + homeCursor, http.StatusNotFound},
		{"another business's cursor", q + "&cursor=" + first, http.StatusBadRequest},
	} {
		raw := kf.raw
		if c.name == "another business's cursor" {
			raw = w.km.raw
		}
		rec := w.r.do(http.MethodGet, "/v1/shifts?"+c.query, raw, "")
		if rec.Code != c.status {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		p := problemOf(t, rec)
		if c.status == http.StatusBadRequest && p.Details["parameter"] != fieldCursor {
			t.Errorf("%s: details %v", c.name, p.Details)
		}
	}
	// The venue's own cursor continues its walk.
	if p := w.shifts(kf.raw, q+"&location=KF-LOC&limit=1&cursor="+homeCursor); len(p.Data) != 1 || p.Data[0].ID != want[1] {
		t.Errorf("the venue's second page %v, want %s", p.ids(), want[1])
	}
}

// TestShiftsAPI_TheKeysAreTheCardsList (Kabul 8, choice 2): the envelope and every item carry exactly the card's keys
// -- no writer, no written-at, no contract figure, no label.
func TestShiftsAPI_TheKeysAreTheCardsList(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	kitchen := uuid.New()
	w.exec(`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'Kitchen')`, kitchen, kf.id, kf.venue)
	w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-03", "09:00", "17:00")
	w.planSlice(kf, kf.emp, kf.venue, &kitchen, "2026-11-03", "18:00", "22:00")
	rec := w.r.do(http.MethodGet, "/v1/shifts?from=2026-11-03&to=2026-11-03&limit=1", kf.raw, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), kf.admin.String()) {
		t.Errorf("the page names the writer: %s", rec.Body.String())
	}
	var page map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	check := func(what string, v any, want ...string) {
		t.Helper()
		slices.Sort(want)
		if got := mrKeys(t, v); !slices.Equal(got, want) {
			t.Errorf("%s's keys %v, want %v", what, got, want)
		}
	}
	check("the page", page, "authoritative", "period", "data", "hasMore", "nextCursor")
	check("the period", page["period"], "from", "to", "timeZone")
	walk := []any{}
	items, _ := page["data"].([]any)
	walk = append(walk, items...)
	next, _ := page["nextCursor"].(string)
	rec = w.r.do(http.MethodGet, "/v1/shifts?from=2026-11-03&to=2026-11-03&limit=1&cursor="+url.QueryEscape(next), kf.raw, "")
	var second map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &second) != nil {
		t.Fatalf("the second page: %d %s", rec.Code, rec.Body.String())
	}
	more, _ := second["data"].([]any)
	walk = append(walk, more...)
	if len(walk) != 2 {
		t.Fatalf("the walk read %d items, want 2", len(walk))
	}
	for i, v := range walk {
		it, _ := v.(map[string]any)
		check(fmt.Sprintf("item %d", i), it, "id", "employee", "location", "department", "workDate", "start", "end", "endsNextDay", "startsAt", "endsAt")
		check(fmt.Sprintf("item %d's employee", i), it["employee"], "id", "externalRef", "employeeCode")
		check(fmt.Sprintf("item %d's location", i), it["location"], "id", "externalRef", "name")
		if it["department"] != nil {
			check(fmt.Sprintf("item %d's department", i), it["department"], "id", "name")
		}
	}
	if d, _ := walk[0].(map[string]any); d["department"] != nil {
		t.Errorf("the venue unit's department is %v, want null", d["department"])
	}
	if d, _ := walk[1].(map[string]any); d["department"] == nil {
		t.Errorf("the department's slice has department null")
	}
}

// seedPendingGrant is a live grant of scopes and its access token, written by the owner connection in the business's
// context, the rows Approve's code and ExchangeCode would leave. It exists because shifts:read waits for the USER's
// approval of its consent sentence (oauth's pendingUserApproval) and Approve refuses it: no product path grants it, so
// the route's tests seed the grant. The token is hashed by the rig's server, as mintPair hashes one.
func (r *dbRig) seedPendingGrant(tenant, owner uuid.UUID, c oauth.Client, scopes ...string) string {
	r.t.Helper()
	ctx := context.Background()
	at, err := oauth.Mint(oauth.KindAccess)
	if err != nil {
		r.t.Fatal(err)
	}
	h, err := r.grants.Hasher().Hash(oauth.KindAccess, at)
	if err != nil {
		r.t.Fatal(err)
	}
	tx, err := r.owner.Begin(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
		r.t.Fatal(err)
	}
	var grant uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO oauth_grants (tenant_id, client_id, scopes, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
		tenant, c.ID, oauth.Canonical(scopes), owner).Scan(&grant); err != nil {
		r.t.Fatalf("seed the grant: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO oauth_tokens (tenant_id, grant_id, kind, token_hash, scopes, expires_at)
	                           VALUES ($1, $2, 'access', $3, $4, now() + interval '1 hour')`,
		tenant, grant, h.RevealToTheDatabase(), oauth.Canonical(scopes)); err != nil {
		r.t.Fatalf("seed the access token: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		r.t.Fatal(err)
	}
	return at.RevealInTokenResponse()
}

// TestShiftsAPI_ATimesheetTokenDoesNotReachThePlan (Kabul 9, choice 9): a token with timesheets:read alone is 403
// insufficient_scope naming shifts:read; a token with shifts:read (its grant seeded: seedPendingGrant) reads.
func TestShiftsAPI_ATimesheetTokenDoesNotReachThePlan(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	path := "/v1/shifts?from=2026-11-02&to=2026-11-08"
	ts := w.r.connect(kf.id, kf.admin, w.r.app([]string{oauth.ScopeTimesheetsRead}), oauth.ScopeTimesheetsRead)
	rec := w.r.do(http.MethodGet, path, ts.raw, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a timesheet token: %d %s", rec.Code, rec.Body.String())
	}
	if p := problemOf(t, rec); p.Code != CodeInsufficientScope || p.Details["scope"] != oauth.ScopeShiftsRead {
		t.Errorf("a timesheet token: %s", rec.Body.String())
	}
	plan := w.r.seedPendingGrant(kf.id, kf.admin, w.r.app([]string{oauth.ScopeShiftsRead}), oauth.ScopeShiftsRead)
	if rec := w.r.do(http.MethodGet, path, plan, ""); rec.Code != http.StatusOK {
		t.Errorf("a shifts token: %d %s", rec.Code, rec.Body.String())
	}
}

// TestShiftsAPI_RLSKeepsAnotherBusinessesPlan (CLAUDE.md §4.5, §6): in A's context a plain read of planned_shifts --
// no tenant_id predicate, so a zero count is RLS's -- sees none of B's rows; the owner's control sees them.
func TestShiftsAPI_RLSKeepsAnotherBusinessesPlan(t *testing.T) {
	w := newPunchWorld(t)
	b := []uuid.UUID{
		w.planSlice(w.km, w.km.emp, w.km.venue, nil, "2026-11-03", "09:00", "17:00"),
		w.planSlice(w.km, w.km.emp, w.km.venue, nil, "2026-11-04", "09:00", "17:00"),
	}
	count := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) (n int) {
		if err := q.QueryRow(w.ctx, `SELECT count(*) FROM planned_shifts WHERE id = ANY($1)`, b).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(w.r.owner); n != len(b) {
		t.Fatalf("CONTROL: the owner sees %d of B's %d rows", n, len(b))
	}
	if err := w.r.d.WithTenant(w.ctx, w.kf.id, func(ctx context.Context, tx pgx.Tx) error {
		if n := count(tx); n != 0 {
			t.Errorf("A's context sees %d of B's rows", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// shiftsSQL is a generated statement of apishifts.sql, read from the store's file (the store keeps it unexported).
func shiftsSQL(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "store", "apishifts.sql.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	head := "const " + name + " = `"
	i := strings.Index(src, head)
	if i < 0 {
		t.Fatalf("no %s in internal/store/apishifts.sql.go", name)
	}
	rest := src[i+len(head):]
	return rest[:strings.Index(rest, "`")]
}

// planNodes walks an EXPLAIN (FORMAT JSON) plan and calls fn with every node.
func planNodes(v any, fn func(node map[string]any)) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			planNodes(e, fn)
		}
	case map[string]any:
		if p, ok := x["Plan"]; ok {
			planNodes(p, fn)
			return
		}
		fn(x)
		if kids, ok := x["Plans"]; ok {
			planNodes(kids, fn)
		}
	}
}

// shiftsPlanSeed writes n slices at each of venues for b in tx -- ten a day, 06:00 to 15:00 on the hour and half an
// hour each, from Monday 2027-01-04 on, shared in turn among eight people of the venue's own -- each venue's under one
// replace-day entry: months of a business's plan. (One person holding every slice let the planner walk the plan person
// by person, CI run 51739630273: a plan no business has.)
func (w *punchWorld) shiftsPlanSeed(tx pgx.Tx, b punchBiz, venues []uuid.UUID, n int) {
	w.r.t.Helper()
	if err := func() error {
		for _, venue := range venues {
			var parent uuid.UUID
			if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
			                              VALUES ($1, 'replace_days', $2, NULL, $3) RETURNING id`, b.id, venue, b.admin).Scan(&parent); err != nil {
				return err
			}
			people, err := tx.Query(w.ctx, `INSERT INTO employees (tenant_id, location_id, full_name)
			                                SELECT $1::uuid, $2::uuid, 'Plan person ' || g FROM generate_series(1, 8) AS g RETURNING id`, b.id, venue)
			if err != nil {
				return err
			}
			staff, err := pgx.CollectRows(people, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			if _, err := tx.Exec(w.ctx, `WITH rows AS (
			        INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
			        SELECT $1::uuid, ($2::uuid[])[1 + g % 8], $3::uuid, NULL::uuid, date '2027-01-04' + g / 10, time '06:00' + make_interval(hours => g % 10),
			               time '06:30' + make_interval(hours => g % 10), $4::uuid
			          FROM generate_series(0, $5::int - 1) AS g
			        RETURNING id)
			    INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
			    SELECT $1::uuid, $6::uuid, 'created', $3::uuid, NULL::uuid, rows.id, $4::uuid FROM rows`, b.id, staff, venue, b.admin, n, parent); err != nil {
				return fmt.Errorf("seed the plan at %s: %w", venue, err)
			}
		}
		return nil
	}(); err != nil {
		w.r.t.Fatal(err)
	}
}

// shiftsVenues opens n more venues of b in tx and returns them after b's own.
func (w *punchWorld) shiftsVenues(tx pgx.Tx, b punchBiz, n int) []uuid.UUID {
	w.r.t.Helper()
	rows, err := tx.Query(w.ctx, `INSERT INTO locations (tenant_id, name)
	                                     SELECT $1::uuid, $2::text || ' plan venue ' || g FROM generate_series(1, $3::int) AS g RETURNING id`, b.id, b.code, n)
	if err != nil {
		w.r.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		w.r.t.Fatal(err)
	}
	return append([]uuid.UUID{b.venue}, ids...)
}

// shiftsPlanVerdict is what one EXPLAIN says of planned_shifts' scan, by Kabul 14's measure: the work_date range an
// index condition on an index whose columns before work_date are each matched by equality (a range after an
// unconstrained location_id or person does not count), the cursor's row comparison in that index condition, the venue
// an index condition, and the range in no filter.
type shiftsPlanVerdict struct {
	Index         string
	RangeIndexed  bool
	CursorIndexed bool
	VenueIndexed  bool
	RangeFiltered bool
}

var (
	shiftsCursorCond = regexp.MustCompile(`ROW\((?:[a-z_]+\.)?work_date, (?:[a-z_]+\.)?start_time, (?:[a-z_]+\.)?id\) >`)
	shiftsRangeText  = regexp.MustCompile(`work_date (?:>=|<=|>|<|BETWEEN) `)
)

func shiftsEquality(col string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^a-z_])` + col + ` = `)
}

func shiftsVerdictOf(doc any, columns map[string][]string) shiftsPlanVerdict {
	var v shiftsPlanVerdict
	planNodes(doc, func(node map[string]any) {
		// A bitmap heap scan's Recheck Cond repeats its index condition; it is no filter.
		for _, key := range []string{"Filter", "Join Filter"} {
			if text, _ := node[key].(string); shiftsRangeText.MatchString(text) {
				v.RangeFiltered = true
			}
		}
		name, _ := node["Index Name"].(string)
		cols, ok := columns[name]
		if !ok {
			return
		}
		cond, _ := node["Index Cond"].(string)
		v.Index = name
		at := slices.Index(cols, "work_date")
		leading := at >= 0
		for _, c := range cols[:max(at, 0)] {
			leading = leading && shiftsEquality(c).MatchString(cond)
		}
		if leading && strings.Contains(cond, "work_date >= ") && strings.Contains(cond, "work_date <= ") {
			v.RangeIndexed = true
			v.CursorIndexed = v.CursorIndexed || shiftsCursorCond.MatchString(cond)
		}
		v.VenueIndexed = v.VenueIndexed || shiftsEquality("location_id").MatchString(cond)
	})
	return v
}

// TestShiftsAPI_TheRangeIsAnIndexCondition (Kabul 14, choice 8): over a business's months of plan -- five venues of
// 2 400 slices each, ten a day from 2027-01-04 -- beside another business's as many, ANALYZEd, with every scan the
// planner has left on, the shipped statement (ListAPIShiftsPage, the venue optional as `$2 IS NULL OR location_id = $2`)
// is EXPLAINed (ANALYZE, BUFFERS) in a custom and a generic plan, for the whole business's read (NULL) and for one
// venue's, from a cursor in the middle of a week. Every plan is logged with its verdict, so CI's log carries the
// measurement (CI's step "The seed's query plans, printed" runs it with -v: a passing test's t.Log reaches no log
// otherwise).
//
// The choice (karar (koordinatör yetkisiyle, 2026-12-25)): CI run 51745142781 measured three candidates -- two
// statements, and one statement written coalesce and IS NULL OR -- over this seed; all three kept the range an index
// condition in all four plans, IS NULL OR read the two statements' buffers in every plan, coalesce more in the
// business's custom plan, and the card's rule picks one statement when both forms pass. The card's Kabul 14 note
// carries the twelve plans.
//
// NOTHING IS LEFT BEHIND: the seed, the ANALYZE and every EXPLAIN run in ONE owner transaction that is rolled back --
// planned_shifts and shift_log are append-only, so committed seed rows would stay in a lasting database for good. The
// statistics ANALYZE writes are pg_statistic rows of the same transaction (ANALYZE samples the transaction's own
// inserts as live), so the planner sees them; the EXPLAINs run as tappa_app in the business's context (SET LOCAL ROLE,
// the RLS policies applying), as the product's reads do. One thing outlives the rollback: ANALYZE writes
// pg_class.reltuples in place, so the tables' row estimate stays inflated until the next (auto)ANALYZE -- an estimate,
// not a row.
//
// The pin: in each of the four plans the work_date range is an index condition on an index whose leading columns are
// matched by equality -- planned_shifts_tenant_date_idx (00174) offers it for the whole business, which no index of
// 00142 or 00143 could -- and never a filter; and the statement's range and cursor bounds are bare parameters (CLAUDE.md
// §6), the venue its only optional predicate. NOT PINNED, A NAMED COST: the cursor's row comparison. In the measured
// custom plans the planner walks the business person by person (planned_shifts_tenant_employee_date_idx) and the cursor
// is a filter; in the generic plans it is an index condition. Which index carries a page is the planner's pick for the
// data (Kabul 14's "if possible"), so each plan's cursor is logged by name, not asserted.
func TestShiftsAPI_TheRangeIsAnIndexCondition(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	tx, err := w.r.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(context.Background()); err != nil {
			t.Errorf("roll the seed back: %v", err)
		}
	})
	venues := w.shiftsVenues(tx, kf, 4)
	w.shiftsPlanSeed(tx, kf, venues, 2400)
	w.shiftsPlanSeed(tx, w.km, w.shiftsVenues(tx, w.km, 4), 2400)
	for _, table := range []string{"planned_shifts", "shift_log"} {
		if _, err := tx.Exec(w.ctx, `ANALYZE `+table); err != nil {
			t.Fatalf("ANALYZE %s: %v", table, err)
		}
	}
	columns := map[string][]string{}
	rows, err := tx.Query(w.ctx, `SELECT c.relname::text, array_agg(a.attname::text ORDER BY k.ord)
	                                       FROM pg_catalog.pg_index AS i
	                                       JOIN pg_catalog.pg_class AS c ON c.oid = i.indexrelid
	                                       CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
	                                       JOIN pg_catalog.pg_attribute AS a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
	                                      WHERE i.indrelid = 'public.planned_shifts'::regclass
	                                      GROUP BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		var cols []string
		if err := rows.Scan(&name, &cols); err != nil {
			t.Fatal(err)
		}
		columns[name] = cols
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(columns["planned_shifts_tenant_date_idx"], []string{"tenant_id", "work_date", "start_time", "id"}) {
		t.Fatalf("PREMISE: planned_shifts' indexes %v hold no (tenant_id, work_date, start_time, id) -- 00174 not applied", columns)
	}

	sql := shiftsSQL(t, "listAPIShiftsPage")
	for _, line := range []string{
		"  AND ($2::uuid IS NULL OR s.location_id = $2::uuid)\n",
		"  AND s.work_date BETWEEN $3::date AND $4::date\n",
		"  AND (s.work_date, s.start_time, s.id) > ($5::date, $6::time, $7::uuid)\n",
	} {
		if strings.Count(sql, line) != 1 {
			t.Fatalf("PREMISE: the shipped statement has no single %q -- the venue is its only optional predicate, the range and the cursor bare (§6):\n%s", line, sql)
		}
	}
	const (
		types = "uuid, uuid, date, date, date, time, uuid, integer"
		rest  = "'2027-04-05', '2027-04-11', '2027-04-07', '12:00', '80000000-0000-0000-0000-000000000000', 101"
	)
	type read struct {
		name, sql, types, args string
	}
	reads := []read{
		{"business", sql, types, fmt.Sprintf("'%s', NULL, %s", kf.id, rest)},
		{"venue", sql, types, fmt.Sprintf("'%s', '%s', %s", kf.id, venues[2], rest)},
	}

	// From here on the transaction is tappa_app's in KF's context, as WithTenant's is.
	for _, s := range []string{`SELECT set_config('app.tenant_id', '` + kf.id.String() + `', true)`, `SET LOCAL ROLE tappa_app`, `SET LOCAL jit = off`} {
		if _, err := tx.Exec(w.ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	explain := func(t *testing.T, r read, mode string) (string, any) {
		t.Helper()
		var text strings.Builder
		var plan []byte
		ctx := w.ctx
		// Each measurement in a savepoint of its own: a failed one is rolled back alone and the next still runs.
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := func(tx pgx.Tx) error {
			for _, s := range []string{`SET LOCAL plan_cache_mode = ` + mode, `PREPARE m1744_plan(` + r.types + `) AS ` + r.sql} {
				if _, err := tx.Exec(ctx, s); err != nil {
					return fmt.Errorf("%s: %w", s, err)
				}
			}
			lines, err := tx.Query(ctx, `EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) EXECUTE m1744_plan(`+r.args+`)`)
			if err != nil {
				return err
			}
			got, err := pgx.CollectRows(lines, pgx.RowTo[string])
			if err != nil {
				return err
			}
			text.WriteString(strings.Join(got, "\n"))
			if err := tx.QueryRow(ctx, `EXPLAIN (FORMAT JSON) EXECUTE m1744_plan(`+r.args+`)`).Scan(&plan); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `DEALLOCATE m1744_plan`)
			return err
		}(sp); err != nil {
			if rerr := sp.Rollback(ctx); rerr != nil {
				t.Errorf("roll the measurement back: %v", rerr)
			}
			t.Fatal(err)
		}
		if err := sp.Commit(ctx); err != nil { // RELEASE: the savepoint ends, the outer transaction goes on
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(plan, &doc); err != nil {
			t.Fatal(err)
		}
		return text.String(), doc
	}

	for _, r := range reads {
		for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
			t.Run(r.name+"/"+mode, func(t *testing.T) {
				text, doc := explain(t, r, mode)
				v := shiftsVerdictOf(doc, columns)
				t.Logf("Kabul 14 -- the shipped statement, the %s read, %s: %+v\n%s", r.name, mode, v, text)
				if !v.RangeIndexed || v.RangeFiltered {
					t.Errorf("the shipped %s read, %s: the work_date range is no index condition on equality-led columns (or is a filter): %+v\n%s", r.name, mode, v, text)
				}
				if !v.CursorIndexed {
					t.Logf("Kabul 14 -- named cost: the %s read's %s carries the cursor as a filter (index %s)", r.name, mode, v.Index)
				}
			})
		}
	}
}

// planReadSeam is the rig's database with one statement of the plan's read answered by the test: the shipped reader runs
// against Postgres, and the statement named by its sqlc name -- matched in the statement's own `-- name:` line -- is
// given row instead of its result. nil row passes every statement through.
type planReadSeam struct {
	inner ledger.Database
	name  string
	row   pgx.Row
}

func (s *planReadSeam) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	return s.inner.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, planReadSeamTx{Tx: tx, seam: s})
	})
}

type planReadSeamTx struct {
	pgx.Tx
	seam *planReadSeam
}

func (t planReadSeamTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if t.seam.row != nil && strings.Contains(sql, "-- name: "+t.seam.name+" :") {
		return t.seam.row
	}
	return t.Tx.QueryRow(ctx, sql, args...)
}

// seamRow is a row the seam answers: err, or the values copied into the scan's destinations.
type seamRow struct {
	err  error
	vals []any
}

func (r seamRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.vals) {
		return fmt.Errorf("the seam's row has %d values for %d destinations", len(r.vals), len(dest))
	}
	for i, d := range dest {
		switch p := d.(type) {
		case *bool:
			*p = r.vals[i].(bool)
		case *string:
			*p = r.vals[i].(string)
		case *uuid.UUID:
			*p = r.vals[i].(uuid.UUID)
		default:
			return fmt.Errorf("the seam's row cannot fill a %T", d)
		}
	}
	return nil
}

// TestShiftsAPI_AnUnreadableMarkOrZoneIs503OnTheShippedReader (S7, choice 10.7; the auditor's DÜŞÜK 2): on the shipped
// reader against Postgres, the RMS mark's read and the zone's read failing -- and a zone that is empty or does not load
// -- are each 503 unavailable with no page (no `authoritative` guessed, no instant in UTC), and the log line carries the
// closed class, never the failure's text: the fake error and the bad zone carry a secret-like marker the log must not.
// CONTROL: the same seam answering a value is 200 with that value on the page -- the mark true is `authoritative:
// false`, the zone Asia/Tokyo is the period's zone and the instant's -- so the seam sits on the very statement it fails.
func TestShiftsAPI_AnUnreadableMarkOrZoneIs503OnTheShippedReader(t *testing.T) {
	const marker = "SECRET-REF"
	seam := &planReadSeam{}
	var logs bytes.Buffer
	w := newPunchWorld(t, func(c *Config) {
		reader, err := ledger.NewReader(seam, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		c.Shifts = reader
		c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	})
	seam.inner = w.r.d
	kf := w.kf
	slice := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-03", "09:00", "17:00")
	const q = "from=2026-11-02&to=2026-11-08"

	if p := w.shifts(kf.raw, q); !slices.Equal(p.ids(), []string{"shf_" + slice.String()}) || !p.Authoritative || p.Period.TimeZone != "Europe/Malta" {
		t.Fatalf("CONTROL (the seam open): %+v", p)
	}
	seam.name, seam.row = "GetTenantRMSConnected", seamRow{vals: []any{true}}
	if p := w.shifts(kf.raw, q); len(p.Data) != 1 || p.Authoritative {
		t.Fatalf("CONTROL (the seam answers the mark true): %+v -- the seam is not on the mark's statement", p)
	}
	seam.name, seam.row = "GetTenantClock", seamRow{vals: []any{kf.id, "KF", "Asia/Tokyo"}}
	if p := w.shifts(kf.raw, q); len(p.Data) != 1 || p.Period.TimeZone != "Asia/Tokyo" || p.Data[0].StartsAt != "2026-11-03T00:00:00Z" {
		t.Fatalf("CONTROL (the seam answers the zone Asia/Tokyo): %+v -- the seam is not on the zone's statement", p)
	}

	for _, c := range []struct {
		name, statement string
		row             seamRow
	}{
		{"the RMS mark unreadable", "GetTenantRMSConnected", seamRow{err: errors.New("read failed near " + marker)}},
		{"the zone unreadable", "GetTenantClock", seamRow{err: errors.New("read failed near " + marker)}},
		{"the zone empty", "GetTenantClock", seamRow{vals: []any{kf.id, "KF", ""}}},
		{"the zone not loadable", "GetTenantClock", seamRow{vals: []any{kf.id, "KF", "Mars/" + marker}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			seam.name, seam.row = c.statement, c.row
			logs.Reset()
			rec := w.r.do(http.MethodGet, "/v1/shifts?"+q, kf.raw, "")
			if rec.Code != http.StatusServiceUnavailable || problemOf(t, rec).Code != CodeUnavailable {
				t.Fatalf("%d %s, want 503 %s", rec.Code, rec.Body.String(), CodeUnavailable)
			}
			if body := rec.Body.String(); strings.Contains(body, "authoritative") || strings.Contains(body, "timeZone") || strings.Contains(body, marker) {
				t.Errorf("the 503 carries a page or the failure: %s", body)
			}
			out := logs.String()
			if !strings.Contains(out, "class=database") {
				t.Errorf("the log line has no class=database: %s", out)
			}
			if strings.Contains(out, marker) {
				t.Errorf("the log line carries the failure's text: %s", out)
			}
		})
	}
	seam.row = nil
	if p := w.shifts(kf.raw, q); len(p.Data) != 1 || !p.Authoritative || p.Period.TimeZone != "Europe/Malta" {
		t.Fatalf("CONTROL (the seam open again): %+v", p)
	}
}
