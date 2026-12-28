package api

// employeesgolden_db_test.go -- M17-43 Kabul 3 (docs/plan/m17-ik.md M17-43): the employment sub-resource adds no byte to
// the base employee surface. Recorded BEFORE the card's migration and code, so it is born green on today's code; its red
// is shown by the CONTROL (a base DTO that leaks a new field).

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// The values a response carries that a fixture cannot fix in advance: the employee's id and the instants.
var (
	goldenEmployeeID = regexp.MustCompile(`"emp_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"`)
	goldenInstant    = regexp.MustCompile(`"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z"`)
)

// goldenOf is a response body with ref, the id and the instants put in their placeholders.
func goldenOf(body, ref string) string {
	s := strings.ReplaceAll(body, `"`+ref+`"`, `"REF"`)
	s = goldenEmployeeID.ReplaceAllString(s, `"emp_ID"`)
	return goldenInstant.ReplaceAllString(s, `"T"`)
}

// The golden bytes of today's base surface, by hand: employeeBody's fields in their declared order, writeJSON's newline,
// and the unknown-field refusal's details (json.Marshal sorts a map's keys).
const (
	goldenEmployee = `{"id":"emp_ID","externalRef":"REF","employeeCode":"77","firstName":"Rita","lastName":"Vella","fullName":"Rita Vella",` +
		`"active":true,"activated":false,"activatedAt":null,"hasEmail":false,"activationEmail":{"status":"none","at":null},` +
		`"createdAt":"T","updatedAt":"T"}`
	goldenPage         = `{"data":[` + goldenEmployee + `],"nextCursor":null}` + "\n"
	goldenUnknownField = `{"code":"validation_failed","message":"The body carries a field this endpoint does not accept.",` +
		`"details":{"allowed":["firstName","lastName","email","active","employeeCode","externalRef"],"reason":"unknown_field"}}` + "\n"
)

// TestEmployees_TheBaseSurfaceIsByteForByteTheGolden (M17-43 Kabul 3): PUT /v1/employees/{ref} -- a create (201), the
// same body again (200) --, GET /v1/employees/{ref} and GET /v1/employees answer exactly the golden bytes once the id,
// the ref and the instants are put in their placeholders; and the base PUT still refuses each of the sub-resource's
// fields (locationRef, employmentType, registrationStatus, contractHours, standardHoursPerDay, payType, payTypeFrom,
// hireDate, terminationDate) as an unknown field, with today's allowed list and no row opened.
//
// CONTROL: the same create answer re-encoded through a base DTO that leaks one sub-resource field (locationRef) is not
// the golden -- the comparison is able to go red.
func TestEmployees_TheBaseSurfaceIsByteForByteTheGolden(t *testing.T) {
	r := newDBRig(t)
	biz, owner := r.business(true)
	raw, _ := r.key(biz, owner)
	ref := newRef("GOLD")
	body := jsonBody(map[string]any{"firstName": "Rita", "lastName": "Vella", "email": nil, "active": true, "employeeCode": "77"})

	created := r.putEmp(raw, ref, body)
	if created.Code != http.StatusCreated {
		t.Fatalf("the create: %d %s", created.Code, created.Body.String())
	}
	again := r.putEmp(raw, ref, body)
	one := r.do(http.MethodGet, "/v1/employees/"+ref, raw, "")
	page := r.do(http.MethodGet, "/v1/employees", raw, "")
	for _, c := range []struct {
		what   string
		got    int
		body   string
		status int
		want   string
	}{
		{"PUT, a create", created.Code, created.Body.String(), http.StatusCreated, goldenEmployee + "\n"},
		{"PUT, the same body again", again.Code, again.Body.String(), http.StatusOK, goldenEmployee + "\n"},
		{"GET one", one.Code, one.Body.String(), http.StatusOK, goldenEmployee + "\n"},
		{"GET the page", page.Code, page.Body.String(), http.StatusOK, goldenPage},
	} {
		if c.got != c.status || goldenOf(c.body, ref) != c.want {
			t.Errorf("%s: %d\n%s\nwant %d\n%s", c.what, c.got, goldenOf(c.body, ref), c.status, c.want)
		}
	}

	other := newRef("GOLDNEW")
	for _, field := range []string{"locationRef", "employmentType", "registrationStatus", "contractHours", "standardHoursPerDay",
		"payType", "payTypeFrom", "hireDate", "terminationDate"} {
		with := map[string]any{"firstName": "Rita", "lastName": "Vella", "email": nil, "active": true}
		with[field] = "x"
		w := r.putEmp(raw, other, jsonBody(with))
		if w.Code != http.StatusUnprocessableEntity || w.Body.String() != goldenUnknownField {
			t.Errorf("the base PUT with %s: %d %s, want 422 and\n%s", field, w.Code, w.Body.String(), goldenUnknownField)
		}
	}
	if n := r.ownerCount(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND external_ref = $2`, biz, other); n != 0 {
		t.Errorf("the refused bodies opened %d rows", n)
	}

	// CONTROL.
	var e employeeBody
	if err := json.Unmarshal(created.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	leak, err := json.Marshal(struct {
		employeeBody
		LocationRef *string `json:"locationRef"`
	}{employeeBody: e})
	if err != nil {
		t.Fatal(err)
	}
	if goldenOf(string(leak)+"\n", ref) == goldenEmployee+"\n" {
		t.Fatal("CONTROL: a base DTO with a leaked field reads as the golden; the comparison could not go red")
	}
	plain, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if goldenOf(string(plain)+"\n", ref) != goldenEmployee+"\n" {
		t.Fatalf("CONTROL's premise: the create answer re-encoded is not the golden:\n%s", goldenOf(string(plain), ref))
	}
}
