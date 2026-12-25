package api

// employment_db_test.go -- M17-43's /v1/employees/{ref}/employment through the shipped chain on real Postgres: a key's
// PUT writes and answers what GET reads, a replay is the first answer, the 'api' unit row from the hire week's Monday;
// a closed business, another business's ref and a ref never held answer bodies an integrator cannot tell apart (Kabul 6);
// an OAuth grant of employees:write is 403 insufficient_scope on both routes (no implied scope, choice 10 (ii)); while
// suspended a PUT is 403 with no trail and a GET reads. The domain's rules are pinned in
// internal/domain/worklock/employmentapi_db_test.go.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/oauth"
)

// openEmployment is the shipped Staff with the "RMS connected" gate open for every business, so a test of the
// sub-resource need not mark its business; the gate itself is TestEmployment_TheGateIsTheOperatorsMark's.
type openEmployment struct{ *tenant.Staff }

func (openEmployment) EmploymentOpen(context.Context, uuid.UUID) (bool, error) { return true, nil }

// newEmploymentRig wires the employment routes as production does (HoldWeeks(worklock.Holder{})), gate open.
func newEmploymentRig(t *testing.T) *dbRig {
	t.Helper()
	return newDBRig(t, func(c *Config) {
		st, ok := c.Employees.(*tenant.Staff)
		if !ok {
			t.Fatalf("the rig's Employees is %T, want *tenant.Staff", c.Employees)
		}
		st.HoldWeeks(worklock.Holder{})
		c.Employment = openEmployment{st}
	})
}

// wiredEmployment wires the employment routes as production does: the Staff itself (its gate is the business's RMS
// mark, 00166), HoldWeeks(worklock.Holder{}).
func wiredEmployment(t *testing.T) func(*Config) {
	return func(c *Config) {
		st, ok := c.Employees.(*tenant.Staff)
		if !ok {
			t.Fatalf("the rig's Employees is %T, want *tenant.Staff", c.Employees)
		}
		st.HoldWeeks(worklock.Holder{})
		c.Employment = st
	}
}

func employmentPathOf(ref string) string { return "/v1/employees/" + ref + "/employment" }

// jobOf decodes an employment answer, refusing any key the contract does not name.
func jobOf(t *testing.T, w *httptest.ResponseRecorder) employmentBody {
	t.Helper()
	var b employmentBody
	dec := json.NewDecoder(strings.NewReader(w.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		t.Fatalf("status %d: the answer %q is not an employment: %v", w.Code, w.Body.String(), err)
	}
	return b
}

func textOf(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// TestEmployment_APutIsWhatAGetReads: a key's PUT is 200 with every field, its unit row is the business's 'api' row
// with no writer from the hire week's Monday; GET answers the same bytes; the same Idempotency-Key again is the first
// answer and writes nothing.
func TestEmployment_APutIsWhatAGetReads(t *testing.T) {
	r := newEmploymentRig(t)
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	ref, loc := newRef("JOB"), newRef("JOBLOC")
	if w := r.putEmp(raw, ref, empBody("Rita", "Vella", nil, true)); w.Code != http.StatusCreated {
		t.Fatalf("the employee: %d %s", w.Code, w.Body.String())
	}
	if w := r.putLoc(raw, loc, `{"name":"Sliema","active":true,"timezone":"Europe/Malta"}`); w.Code != http.StatusCreated {
		t.Fatalf("the location: %d %s", w.Code, w.Body.String())
	}
	body := jsonBody(map[string]any{
		"locationRef": loc, "employmentType": "full_time", "registrationStatus": "registered",
		"contractHours": "40", "standardHoursPerDay": "8", "payType": "monthly", "payTypeFrom": "2026-01-01",
		"hireDate": "2026-01-05",
	})
	key := uuid.NewString()
	w := r.do(http.MethodPut, employmentPathOf(ref), raw, body, "Idempotency-Key", key)
	if w.Code != http.StatusOK {
		t.Fatalf("the PUT: %d %s", w.Code, w.Body.String())
	}
	got := jobOf(t, w)
	if textOf(got.LocationRef) != loc || textOf(got.UnitFrom) != "2026-01-05" || textOf(got.EmploymentType) != "full_time" ||
		textOf(got.RegistrationStatus) != "registered" || got.ContractHours != "40" || got.StandardHoursPerDay != "8" ||
		textOf(got.PayType) != "monthly" || textOf(got.PayTypeFrom) != "2026-01-01" || textOf(got.HireDate) != "2026-01-05" ||
		got.TerminationDate != nil || !strings.HasPrefix(got.ID, "emp_") {
		t.Fatalf("the PUT answered %s", w.Body.String())
	}
	if n := r.ownerCount(`SELECT count(*) FROM employee_unit_assignments a JOIN employees e ON e.tenant_id = a.tenant_id AND e.id = a.employee_id
	                      WHERE a.tenant_id = $1 AND e.external_ref = $2 AND a.effective_from = '2026-01-05' AND a.source = 'api' AND a.created_by IS NULL`,
		biz, ref); n != 1 {
		t.Errorf("%d 'api' unit rows from the hire week's Monday, want 1", n)
	}
	put := w.Body.String()
	if g := r.do(http.MethodGet, employmentPathOf(ref), raw, ""); g.Code != http.StatusOK || g.Body.String() != put {
		t.Errorf("the GET: %d %s, want 200 and the PUT's answer %s", g.Code, g.Body.String(), put)
	}
	trail := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz)
	if w := r.do(http.MethodPut, employmentPathOf(ref), raw, body, "Idempotency-Key", key); w.Code != http.StatusOK || w.Body.String() != put {
		t.Errorf("the replay: %d %s, want the first answer", w.Code, w.Body.String())
	}
	if n := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz); n != trail {
		t.Errorf("the replay wrote %d trail rows", n-trail)
	}
}

// TestEmployment_NotFoundTellsNothing (Kabul 6): a closed business's employment path is the unknown route's 404 body;
// with the gate open, another business's ref and a ref never held are the same bytes; a location ref another business
// holds is the location 404, the same as one no business holds.
func TestEmployment_NotFoundTellsNothing(t *testing.T) {
	closed := newDBRig(t)
	cBiz, cOwner := closed.business(true)
	cRaw, _ := closed.key(cBiz, cOwner)
	cRef := newRef("JOBC")
	if w := closed.putEmp(cRaw, cRef, empBody("Closed", "Gate", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	route := closed.do(http.MethodGet, "/v1/no-such-route", cRaw, "").Body.String()
	for _, m := range []string{http.MethodGet, http.MethodPut} {
		if w := closed.do(m, employmentPathOf(cRef), cRaw, `{}`); w.Code != http.StatusNotFound || w.Body.String() != route {
			t.Errorf("a closed business's %s: %d %s, want the unknown route's 404 %s", m, w.Code, w.Body.String(), route)
		}
	}

	r := newEmploymentRig(t)
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	other, otherOwner := r.business(true)
	otherRaw, _ := r.key(other, otherOwner)
	theirs, theirLoc := newRef("JOBO"), newRef("JOBOLOC")
	if w := r.putEmp(otherRaw, theirs, empBody("Other", "Business", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	if w := r.putLoc(otherRaw, theirLoc, `{"name":"Elsewhere","active":true,"timezone":"Europe/Malta"}`); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	never := r.do(http.MethodGet, employmentPathOf(newRef("JOBN")), raw, "")
	if never.Code != http.StatusNotFound {
		t.Fatalf("a ref never held: %d %s", never.Code, never.Body.String())
	}
	for _, m := range []string{http.MethodGet, http.MethodPut} {
		if w := r.do(m, employmentPathOf(theirs), raw, `{}`); w.Code != http.StatusNotFound || w.Body.String() != never.Body.String() {
			t.Errorf("another business's ref, %s: %d %s, want %s", m, w.Code, w.Body.String(), never.Body.String())
		}
	}

	mine := newRef("JOBM")
	if w := r.putEmp(raw, mine, empBody("Mine", "Own", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	trail := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz)
	var first string
	for i, loc := range []string{theirLoc, newRef("JOBNLOC")} {
		w := r.do(http.MethodPut, employmentPathOf(mine), raw, jsonBody(map[string]any{"locationRef": loc}))
		if w.Code != http.StatusNotFound || problemOf(t, w).Message != problemLocationNotFound.Message {
			t.Errorf("location ref %d: %d %s, want the location 404", i, w.Code, w.Body.String())
		}
		if i == 0 {
			first = w.Body.String()
		} else if w.Body.String() != first {
			t.Errorf("another business's location %s and one no business holds %s differ", first, w.Body.String())
		}
	}
	if n := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz); n != trail {
		t.Errorf("the refused PUTs wrote %d trail rows", n-trail)
	}
}

// TestEmployment_ScopesAndSuspension (choice 10 (ii), ADR 0028 §10): a grant of employees:read and employees:write
// is 403 insufficient_scope on both routes, details.scope naming the route's own; a grant of the employment scopes
// (seeded: seedPendingGrant -- their consent sentences wait for the USER) passes. While suspended a PUT is 403 tenant_suspended and writes nothing; a GET reads.
func TestEmployment_ScopesAndSuspension(t *testing.T) {
	r := newEmploymentRig(t)
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	ref := newRef("JOBS")
	if w := r.putEmp(raw, ref, empBody("Scope", "Probe", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	old := r.connect(biz, owner, r.app([]string{oauth.ScopeEmployeesRead, oauth.ScopeEmployeesWrite}), oauth.ScopeEmployeesRead, oauth.ScopeEmployeesWrite)
	for _, x := range []struct{ method, scope string }{{http.MethodGet, oauth.ScopeEmploymentRead}, {http.MethodPut, oauth.ScopeEmploymentWrite}} {
		w := r.do(x.method, employmentPathOf(ref), old.raw, `{}`)
		if w.Code != http.StatusForbidden || problemOf(t, w).Code != CodeInsufficientScope || !strings.Contains(w.Body.String(), x.scope) {
			t.Errorf("an employees grant, %s: %d %s, want 403 insufficient_scope naming %s", x.method, w.Code, w.Body.String(), x.scope)
		}
	}
	scoped := r.seedPendingGrant(biz, owner, r.app([]string{oauth.ScopeEmploymentRead, oauth.ScopeEmploymentWrite}), oauth.ScopeEmploymentRead, oauth.ScopeEmploymentWrite)
	if w := r.do(http.MethodPut, employmentPathOf(ref), scoped.raw, `{"employmentType":"part_time"}`); w.Code != http.StatusOK {
		t.Errorf("an employment grant's PUT: %d %s", w.Code, w.Body.String())
	}

	r.suspend(biz)
	trail := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz)
	if w := r.do(http.MethodPut, employmentPathOf(ref), raw, `{"employmentType":"full_time"}`); w.Code != http.StatusForbidden || problemOf(t, w).Code != CodeTenantSuspended {
		t.Errorf("a suspended PUT: %d %s, want 403 tenant_suspended", w.Code, w.Body.String())
	}
	if n := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz); n != trail {
		t.Errorf("the suspended PUT wrote %d trail rows", n-trail)
	}
	if w := r.do(http.MethodGet, employmentPathOf(ref), raw, ""); w.Code != http.StatusOK || textOf(jobOf(t, w).EmploymentType) != "part_time" {
		t.Errorf("a suspended GET: %d %s, want 200 and the last write", w.Code, w.Body.String())
	}
}

// TestEmployment_AHoldingPeersRefsAreNotFound (Kabul 6, ADR 0027: the holding opens no write path and no read of a
// peer's employment): KF and KM are in one holding. KM's key reading or writing KF's employee ref is the bytes of a ref
// never held; KM's PUT of its own employee with KF's location ref is the bytes of a location ref no business holds;
// KF's employee is unchanged.
func TestEmployment_AHoldingPeersRefsAreNotFound(t *testing.T) {
	r := newEmploymentRig(t)
	kf, kfOwner := r.business(true)
	km, kmOwner := r.business(true)
	ctx := context.Background()
	var h uuid.UUID
	if err := r.owner.QueryRow(ctx, `INSERT INTO holdings (name) VALUES ($1) RETURNING id`, "m17-43 "+uuid.NewString()[:8]).Scan(&h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		if _, err := r.owner.Exec(bg, `DELETE FROM holding_members WHERE holding_id = $1`, h); err != nil {
			t.Errorf("cleanup memberships: %v", err)
		}
		if _, err := r.owner.Exec(bg, `DELETE FROM holdings WHERE id = $1`, h); err != nil {
			t.Errorf("cleanup holding: %v", err)
		}
	})
	for _, m := range []uuid.UUID{kf, km} {
		if _, err := r.owner.Exec(ctx, `INSERT INTO holding_members (holding_id, member_tenant_id, joined_at) VALUES ($1, $2, clock_timestamp() - interval '10 minutes')`, h, m); err != nil {
			t.Fatal(err)
		}
	}
	kfRaw, _ := r.key(kf, kfOwner)
	kmRaw, _ := r.key(km, kmOwner)
	kfRef, kfLoc, kmRef := newRef("JOBKF"), newRef("JOBKFLOC"), newRef("JOBKM")
	if w := r.putEmp(kfRaw, kfRef, empBody("Peer", "Person", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	if w := r.putLoc(kfRaw, kfLoc, `{"name":"KF Sliema","active":true,"timezone":"Europe/Malta"}`); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	if w := r.putEmp(kmRaw, kmRef, empBody("Own", "Person", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	before := r.do(http.MethodGet, employmentPathOf(kfRef), kfRaw, "").Body.String()

	never := r.do(http.MethodGet, employmentPathOf(newRef("JOBNEVER")), kmRaw, "").Body.String()
	for _, m := range []string{http.MethodGet, http.MethodPut} {
		if w := r.do(m, employmentPathOf(kfRef), kmRaw, `{"employmentType":"full_time"}`); w.Code != http.StatusNotFound || w.Body.String() != never {
			t.Errorf("KM's %s of KF's employee: %d %s, want the never-held bytes %s", m, w.Code, w.Body.String(), never)
		}
	}
	noVenue := r.do(http.MethodPut, employmentPathOf(kmRef), kmRaw, jsonBody(map[string]any{"locationRef": newRef("JOBNOLOC")})).Body.String()
	if w := r.do(http.MethodPut, employmentPathOf(kmRef), kmRaw, jsonBody(map[string]any{"locationRef": kfLoc})); w.Code != http.StatusNotFound || w.Body.String() != noVenue {
		t.Errorf("KM's PUT with KF's location ref: %d %s, want the no-venue bytes %s", w.Code, w.Body.String(), noVenue)
	}
	if after := r.do(http.MethodGet, employmentPathOf(kfRef), kfRaw, "").Body.String(); after != before {
		t.Errorf("KF's employment after KM's requests %s, was %s", after, before)
	}
}

// TestEmployment_TheHoursAndProbationRules (Kabul 9): the hours are the panel's pattern at /v1 -- contractHours a decimal
// string from "0" to "9999.99" with at most two decimals, standardHoursPerDay above "0" and at most "24"; a JSON number
// for either is 422 invalid (the card's word for a float, its error table's reason for a value outside the rule -- not
// type, which is a string field sent as a boolean or an object), as are three decimals, a negative and a value out of
// range; registrationStatus on probation is 422 mismatch. Each refusal names its field and writes nothing; each edge
// that passes is 200.
func TestEmployment_TheHoursAndProbationRules(t *testing.T) {
	r := newEmploymentRig(t)
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	ref := newRef("JOBH")
	if w := r.putEmp(raw, ref, empBody("Hours", "Rule", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	trail := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz)
	for _, c := range []struct {
		name, body, field, reason string
	}{
		{"a float contractHours", `{"contractHours":37.5}`, fieldContractHours, reasonInvalid},
		{"three decimals", `{"contractHours":"37.555"}`, fieldContractHours, reasonInvalid},
		{"a negative", `{"contractHours":"-1"}`, fieldContractHours, reasonInvalid},
		{"out of range", `{"contractHours":"10000"}`, fieldContractHours, reasonInvalid},
		{"not a number", `{"contractHours":"forty"}`, fieldContractHours, reasonInvalid},
		{"a boolean contractHours", `{"contractHours":true}`, fieldContractHours, reasonType},
		{"a float standardHoursPerDay", `{"standardHoursPerDay":8}`, fieldStandardHoursPerDay, reasonInvalid},
		{"a zero day", `{"standardHoursPerDay":"0"}`, fieldStandardHoursPerDay, reasonInvalid},
		{"past 24", `{"standardHoursPerDay":"24.01"}`, fieldStandardHoursPerDay, reasonInvalid},
		{"a registration on probation", `{"employmentType":"probation","registrationStatus":"registered"}`, fieldRegistrationStatus, reasonMismatch},
	} {
		w := r.do(http.MethodPut, employmentPathOf(ref), raw, c.body)
		p := problemOf(t, w)
		if w.Code != 422 || p.Code != CodeValidationFailed || p.Details["field"] != c.field || p.Details["reason"] != c.reason {
			t.Errorf("%s: %d %s, want 422 %s %s", c.name, w.Code, w.Body.String(), c.field, c.reason)
		}
	}
	if n := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz); n != trail {
		t.Errorf("the refused PUTs wrote %d trail rows", n-trail)
	}
	for _, body := range []string{
		`{"contractHours":"0"}`, `{"contractHours":"9999.99"}`, `{"contractHours":"37.5"}`,
		`{"standardHoursPerDay":"0.01"}`, `{"standardHoursPerDay":"24"}`,
		`{"employmentType":"probation","registrationStatus":null}`,
	} {
		if w := r.do(http.MethodPut, employmentPathOf(ref), raw, body); w.Code != http.StatusOK {
			t.Errorf("the edge %s: %d %s, want 200", body, w.Code, w.Body.String())
		}
	}
}

// TestEmployment_TheGateIsTheOperatorsMark: wired as production wires it (the Staff itself, no stand-in), a business
// the operator has not marked connected to its RMS (00166) answers the employment routes as an unknown route -- GET
// and PUT alike, 404 with the unknown route's code, nothing written; marked, the same GET is 200. CONTROL: an unknown
// route's answer, compared with.
func TestEmployment_TheGateIsTheOperatorsMark(t *testing.T) {
	r := newDBRig(t, wiredEmployment(t))
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	t.Cleanup(func() {
		if _, err := r.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, biz); err != nil {
			t.Errorf("clear the mark: %v", err)
		}
	})
	ref := newRef("JOBG")
	if w := r.putEmp(raw, ref, empBody("Gate", "Closed", nil, true)); w.Code != http.StatusCreated {
		t.Fatal(w.Body.String())
	}
	unknown := problemOf(t, r.do(http.MethodGet, "/v1/employees/"+ref+"/nowhere", raw, ""))
	if unknown.Code == "" {
		t.Fatal("PREMISE: an unknown route answers a problem with a code")
	}
	trail := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz)
	for _, c := range []struct{ method, body string }{{http.MethodGet, ""}, {http.MethodPut, `{"contractHours":"40"}`}} {
		w := r.do(c.method, employmentPathOf(ref), raw, c.body)
		if p := problemOf(t, w); w.Code != http.StatusNotFound || p.Code != unknown.Code {
			t.Errorf("%s on an unmarked business: %d %s, want 404 %s", c.method, w.Code, w.Body.String(), unknown.Code)
		}
	}
	if n := r.ownerCount(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, biz); n != trail {
		t.Errorf("the closed routes wrote %d trail rows", n-trail)
	}
	if _, err := r.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, biz); err != nil {
		t.Fatal(err)
	}
	if w := r.do(http.MethodGet, employmentPathOf(ref), raw, ""); w.Code != http.StatusOK {
		t.Errorf("GET on a marked business: %d %s, want 200", w.Code, w.Body.String())
	}
}
