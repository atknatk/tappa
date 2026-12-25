package api

// leave_db_test.go -- GET /v1/leave over the REAL chain, the shipped gate (00166's tenants.rms_connected_at, read by
// tenant.Staff) and the shipped read (leave.Service) against the database (M17-45 Kabul 1 and 6). The route is the
// test-only one (withTestRoutes): before 00175 the shipped router does not register it (card choice 9), so the §4.7
// table's walk of the shipped routes (TestSuspension_TheSection47Table) cannot hold its cell yet; the cell is measured
// here instead.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/httpx"
)

// wireLeave gives the rig's surface the shipped leave read and mounts GET /v1/leave on its test routes.
func (w *punchWorld) wireLeave() {
	w.r.t.Helper()
	svc, err := leave.New(w.r.d, w.r.trail)
	if err != nil {
		w.r.t.Fatal(err)
	}
	w.r.s.leaves = svc
	withTestRoutes(w.r.s, func(rt chi.Router) { rt.Get(leavePath, w.r.s.listLeave) })
	w.r.h = httpx.NewRouter(&config.Config{APIHost: apiHost}, nil, w.r.s)
}

// connectRMS marks b connected to its RMS (00166's mark, the gate) and clears the mark when the test ends: 00166's Down
// refuses over a mark.
func (w *punchWorld) connectRMS(b punchBiz) {
	w.r.t.Helper()
	t := w.r.t
	t.Cleanup(func() {
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, b.id); err != nil {
			t.Errorf("cleanup the RMS mark: %v", err)
		}
	})
	w.exec(`UPDATE tenants SET rms_connected_at = coalesce(rms_connected_at, clock_timestamp()) WHERE id = $1`, b.id)
}

// approvedLeave writes one approved annual day of b's employee on day, as b's owner, through the owner connection in b's
// context (00144's belts are tappa_app's; leave rows are append-only and never cleaned up).
func (w *punchWorld) approvedLeave(b punchBiz, day string) uuid.UUID {
	w.r.t.Helper()
	ctx := context.Background()
	tx, err := w.r.owner.Begin(ctx)
	if err != nil {
		w.r.t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			w.r.t.Logf("rollback the leave fixture: %v", err)
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		b.id.String(), b.admin.String()); err != nil {
		w.r.t.Fatal(err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                            VALUES ($1, $2, 'annual', $3::date, $3::date, 'approved', 'work_hours', $4) RETURNING id`,
		b.id, b.emp, day, b.admin).Scan(&id); err != nil {
		w.r.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		w.r.t.Fatal(err)
	}
	return id
}

// TestLeaveAPI_TheGateIsTheRMSMarkAndASuspensionKeepsTheReadOpen (Kabul 1, Kabul 6, choice 10): a business holds an
// approved record. Before the operator's RMS mark its key is 404 with leave's own sentence -- never an empty page;
// marked, the record is listed with its employee's identifiers; suspended by the operator it still reads it, 200 (a read
// never reaches the checkpoint). A second business, never marked, is 404 throughout and never lists the first's record.
func TestLeaveAPI_TheGateIsTheRMSMarkAndASuspensionKeepsTheReadOpen(t *testing.T) {
	w := newPunchWorld(t, wiredEmployment(t))
	w.wireLeave()
	const path = "/v1/leave?from=2027-03-01&to=2027-03-31"
	one, two := w.c, w.d
	record := w.approvedLeave(one, "2027-03-02")

	closed := func(b punchBiz, when string) {
		t.Helper()
		rec := w.r.do(http.MethodGet, path, b.raw, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s, want the closed gate's 404", when, rec.Code, rec.Body.String())
		}
		if p := problemOf(t, rec); p.Code != CodeNotFound || p.Message != problemLeaveClosed.Message {
			t.Fatalf("%s: %s is not the closed gate's problem", when, rec.Body.String())
		}
	}
	listed := func(rec *httptest.ResponseRecorder, when string) leavePage {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", when, rec.Code, rec.Body.String())
		}
		return leavePageOf(t, rec)
	}
	closed(one, "the business before the RMS mark")
	closed(two, "the second business, never marked")

	w.connectRMS(one)
	p := listed(w.r.do(http.MethodGet, path, one.raw, ""), "the business marked")
	if len(p.Data) != 1 || p.Data[0].ID != leaveIDPrefix+record.String() || p.Data[0].Class != "paid" || p.Data[0].Status != "approved" ||
		p.Data[0].From != "2027-03-02" || p.Data[0].Through != "2027-03-02" || p.Data[0].CancelledAt != nil {
		t.Fatalf("the business marked: %+v, want its one approved paid day", p.Data)
	}
	if e := p.Data[0].Employee; e.ID != "emp_"+one.emp.String() || e.ExternalRef == nil || *e.ExternalRef != one.code+"-EMP" ||
		e.EmployeeCode == nil || *e.EmployeeCode != one.code+"-C1" {
		t.Errorf("the business's employee: %+v", e)
	}
	closed(two, "the second business while the first is marked")

	w.r.suspend(one.id)
	if !w.r.isSuspended(one.id) {
		t.Fatal("PREMISE: the operator's call did not suspend the business")
	}
	if p := listed(w.r.do(http.MethodGet, path, one.raw, ""), "the business suspended"); len(p.Data) != 1 || p.Data[0].ID != leaveIDPrefix+record.String() {
		t.Errorf("the business suspended: %+v, want its record", p.Data)
	}
}

// leavePageOf decodes a page of leave under the contract's keys alone.
func leavePageOf(t *testing.T, rec *httptest.ResponseRecorder) leavePage {
	t.Helper()
	var p leavePage
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("the answer %q is not a page of leave: %v", rec.Body.String(), err)
	}
	return p
}
