package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// THE EMPLOYMENT SUB-RESOURCE (M17-43; docs/plan/m17-ik.md M17-43): GET and PUT /v1/employees/{ref}/employment -- an
// employee's home venue, employment fields and dated pay type, under their own scopes (employment:read,
// employment:write; employees:write does not open them -- the coordinator's 10 (ii)). The base PUT /v1/employees/{ref}
// and its body are unchanged.
//
// IT OPENS ONLY FOR A BUSINESS CONNECTED TO ITS RMS (M17-42's flag): elsewhere a request that passes the credential and
// the scope (and, for the PUT, the no-query check) answers the unknown-route 404, the same bytes as a path nobody
// registered, before the body is read. The gate is in the handler, after the group's middleware: a token without
// employment:read / employment:write is 403 insufficient_scope at an unconnected business too, so the scope check, not
// this gate, is what such a caller sees.
//
// THE PUT REPLACES, WITH TWO NAMED EXCEPTIONS (EK 2 (C)): a left-out locationRef or payType changes nothing; their
// explicit null is 422 `type`. Every other left-out (or null) field is cleared. terminationDate is read-only: in a PUT
// body it is 422 unknown_field.

// Employment is the employee domain's employment as /v1 sees it (*tenant.Staff). Declared at the consumer.
type Employment interface {
	// EmploymentOpen reports whether the business may use the sub-resource (M17-42's "RMS connected").
	EmploymentOpen(ctx context.Context, tenantID uuid.UUID) (bool, error)
	PutEmploymentTx(ctx context.Context, tx pgx.Tx, c tenant.EmploymentPut, admit func(context.Context) error) (tenant.EmploymentPutResult, error)
	APIEmploymentByRef(ctx context.Context, tenantID uuid.UUID, ref string) (tenant.APIEmployment, error)
	APIEmploymentByID(ctx context.Context, tenantID, id uuid.UUID) (tenant.APIEmployment, error)
}

var _ Employment = (*tenant.Staff)(nil)

// The route and the body's keys.
const (
	employmentPath           = "/employees/{ref}/employment"
	employmentTail           = "/employment"
	fieldLocationRef         = "locationRef"
	fieldEmploymentType      = "employmentType"
	fieldRegistrationStatus  = "registrationStatus"
	fieldContractHours       = "contractHours"
	fieldStandardHoursPerDay = "standardHoursPerDay"
	fieldPayType             = "payType"
	fieldPayTypeFrom         = "payTypeFrom"
	fieldHireDate            = "hireDate"
)

var employmentFields = []string{fieldLocationRef, fieldEmploymentType, fieldRegistrationStatus, fieldContractHours,
	fieldStandardHoursPerDay, fieldPayType, fieldPayTypeFrom, fieldHireDate}

var (
	problemEmploymentUnknownField = &Problem{Code: CodeValidationFailed,
		Message: "The body carries a field this endpoint does not accept.",
		Details: map[string]any{"reason": reasonUnknownField, "allowed": employmentFields}}
	problemLocationRefType = invalidField(fieldLocationRef, reasonType,
		"locationRef must be a location reference; leave it out to keep the home location.")
	problemLocationRefInvalid = invalidField(fieldLocationRef, reasonInvalid,
		"locationRef must be 1 to 64 characters of A-Z, a-z, 0-9, '.', '_', '~' and '-', starting with a letter or a digit.")
	problemLocationNotFound = &Problem{Code: CodeNotFound,
		Message: "This business has no location with that reference."}
	problemEmploymentTypeType    = invalidField(fieldEmploymentType, reasonType, "employmentType must be a string or null.")
	problemEmploymentTypeInvalid = invalidField(fieldEmploymentType, reasonInvalid,
		"employmentType must be full_time, part_time or probation, or null for none.")
	problemRegistrationType    = invalidField(fieldRegistrationStatus, reasonType, "registrationStatus must be a string or null.")
	problemRegistrationInvalid = invalidField(fieldRegistrationStatus, reasonInvalid,
		"registrationStatus must be registered or unregistered, or null for none.")
	problemRegistrationOnProbation = invalidField(fieldRegistrationStatus, reasonMismatch,
		"An employee on probation has no registration status; send null.")
	problemContractHoursType    = invalidField(fieldContractHours, reasonType, "contractHours must be a decimal string or null.")
	problemContractHoursInvalid = invalidField(fieldContractHours, reasonInvalid,
		`contractHours must be a decimal string of hours from "0" to "9999.99" with at most two decimals, such as "37.5".`)
	problemDayHoursType    = invalidField(fieldStandardHoursPerDay, reasonType, "standardHoursPerDay must be a decimal string or null.")
	problemDayHoursInvalid = invalidField(fieldStandardHoursPerDay, reasonInvalid,
		`standardHoursPerDay must be a decimal string of hours above "0" and at most "24" with at most two decimals, such as "8".`)
	problemPayTypeType    = invalidField(fieldPayType, reasonType, "payType must be a string; leave it out to keep the pay type.")
	problemPayTypeInvalid = invalidField(fieldPayType, reasonInvalid, "payType must be hourly, daily or monthly.")
	problemPayTypeAlone   = invalidField(fieldPayType, reasonRequired, "payType and payTypeFrom are sent together.")
	problemPayFromAlone   = invalidField(fieldPayTypeFrom, reasonRequired, "payTypeFrom and payType are sent together.")
	problemPayFromType    = invalidField(fieldPayTypeFrom, reasonType, "payTypeFrom must be a date string.")
	problemPayFromInvalid = invalidField(fieldPayTypeFrom, reasonInvalid,
		"payTypeFrom must be a calendar date YYYY-MM-DD from 1900-01-01 to 9999-12-31.")
	problemHireDateType    = invalidField(fieldHireDate, reasonType, "hireDate must be a date string or null.")
	problemHireDateInvalid = invalidField(fieldHireDate, reasonInvalid,
		"hireDate must be a calendar date YYYY-MM-DD from 1900-01-01 to 9999-12-31.")
	problemHireAfterLastDay = invalidField(fieldHireDate, reasonInvalid,
		"hireDate cannot be after the employee's last working day.")
	problemEmployeeArchived = invalidField(fieldRef, reasonInvalid,
		"This employee is archived; their employment is read-only. PUT the employee with active:true to bring them back.")
	problemWeekLocked = &Problem{Code: CodeWeekLocked,
		Message: "The home location would change in a week that is locked. Nothing was changed; ask the business to unlock the week or try again after it."}
	problemEmploymentGone = &Problem{Code: CodeNotFound,
		Message: "The employee this Idempotency-Key recorded no longer exists."}
)

// employmentBody is the answer: the PUT's fields, and the two the PUT does not write.
type employmentBody struct {
	ID                  string  `json:"id"`
	LocationRef         *string `json:"locationRef"`
	UnitFrom            *string `json:"unitFrom"`
	EmploymentType      *string `json:"employmentType"`
	RegistrationStatus  *string `json:"registrationStatus"`
	ContractHours       string  `json:"contractHours"`
	StandardHoursPerDay string  `json:"standardHoursPerDay"`
	PayType             *string `json:"payType"`
	PayTypeFrom         *string `json:"payTypeFrom"`
	HireDate            *string `json:"hireDate"`
	TerminationDate     *string `json:"terminationDate"`
}

func dateText(d *workweek.Date) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

func employmentOf(e tenant.APIEmployment) employmentBody {
	return employmentBody{
		ID: employeeIDPrefix + e.EmployeeID.String(), LocationRef: e.LocationRef, UnitFrom: dateText(e.UnitFrom),
		EmploymentType: e.EmploymentType, RegistrationStatus: e.RegistrationStatus,
		ContractHours: e.ContractHours, StandardHoursPerDay: e.StandardHoursPerDay,
		PayType: e.PayType, PayTypeFrom: dateText(e.PayTypeFrom),
		HireDate: dateText(e.HireDate), TerminationDate: dateText(e.TerminationDate),
	}
}

// employmentPut is a parsed body: nil is left out (or, where null is allowed, null).
type employmentPut struct {
	locationRef, employmentType, registrationStatus, contractHours, dayHours, payType *string
	payTypeFrom                                                                       workweek.Date
	hireDate                                                                          *workweek.Date
}

// parseEmploymentBody reads exactly one JSON object with employmentFields' keys and types. The values' rules are the
// domain's (refused by field there); a JSON number for an hours field is `invalid` (the wire form is a decimal
// string -- CLAUDE.md §6: no float), any other non-string is `type`.
func parseEmploymentBody(body []byte) (employmentPut, *Problem) {
	if !utf8.Valid(body) {
		return employmentPut{}, problemNotUTF8
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	raw, duplicate, ok := readObject(dec)
	if !ok {
		return employmentPut{}, problemLocationBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return employmentPut{}, problemLocationBody
	}
	if duplicate {
		return employmentPut{}, problemDuplicateField
	}
	for k := range raw {
		known := false
		for _, f := range employmentFields {
			known = known || k == f
		}
		if !known {
			return employmentPut{}, problemEmploymentUnknownField
		}
	}
	// str is the key's string: (nil, false) when left out, (nil, true) for null, a Problem for any other type.
	str := func(key string, typ, number *Problem) (*string, bool, *Problem) {
		v, ok := raw[key]
		if !ok {
			return nil, false, nil
		}
		t := bytes.TrimSpace(v)
		if bytes.Equal(t, []byte("null")) {
			return nil, true, nil
		}
		var s string
		if json.Unmarshal(v, &s) != nil {
			if number != nil && len(t) > 0 && (t[0] == '-' || (t[0] >= '0' && t[0] <= '9')) {
				return nil, true, number
			}
			return nil, true, typ
		}
		if brokenEscape(v, s) {
			return nil, true, problemNotUTF8
		}
		return &s, true, nil
	}
	date := func(s *string, invalid *Problem) (*workweek.Date, *Problem) {
		if s == nil {
			return nil, nil
		}
		d, err := workweek.ParseDate(*s)
		if err != nil || d.Year < 1900 {
			return nil, invalid
		}
		return &d, nil
	}
	var out employmentPut
	var sent bool
	var prob *Problem
	if out.locationRef, sent, prob = str(fieldLocationRef, problemLocationRefType, nil); prob != nil {
		return employmentPut{}, prob
	} else if sent && out.locationRef == nil {
		return employmentPut{}, problemLocationRefType
	} else if out.locationRef != nil && !tenant.ValidAPIExternalRef(*out.locationRef) {
		return employmentPut{}, problemLocationRefInvalid
	}
	if out.employmentType, _, prob = str(fieldEmploymentType, problemEmploymentTypeType, nil); prob != nil {
		return employmentPut{}, prob
	}
	if out.registrationStatus, _, prob = str(fieldRegistrationStatus, problemRegistrationType, nil); prob != nil {
		return employmentPut{}, prob
	}
	if out.contractHours, _, prob = str(fieldContractHours, problemContractHoursType, problemContractHoursInvalid); prob != nil {
		return employmentPut{}, prob
	}
	if out.dayHours, _, prob = str(fieldStandardHoursPerDay, problemDayHoursType, problemDayHoursInvalid); prob != nil {
		return employmentPut{}, prob
	}
	hire, _, prob := str(fieldHireDate, problemHireDateType, nil)
	if prob != nil {
		return employmentPut{}, prob
	}
	if out.hireDate, prob = date(hire, problemHireDateInvalid); prob != nil {
		return employmentPut{}, prob
	}
	payType, paySent, prob := str(fieldPayType, problemPayTypeType, nil)
	if prob != nil {
		return employmentPut{}, prob
	}
	if paySent && payType == nil {
		return employmentPut{}, problemPayTypeType
	}
	from, fromSent, prob := str(fieldPayTypeFrom, problemPayFromType, nil)
	switch {
	case prob != nil:
		return employmentPut{}, prob
	case fromSent && from == nil:
		return employmentPut{}, problemPayFromType
	case paySent && !fromSent:
		return employmentPut{}, problemPayFromAlone
	case fromSent && !paySent:
		return employmentPut{}, problemPayTypeAlone
	}
	if paySent {
		d, prob := date(from, problemPayFromInvalid)
		if prob != nil {
			return employmentPut{}, prob
		}
		out.payType, out.payTypeFrom = payType, *d
	}
	return out, nil
}

// employmentProblem turns a domain refusal into the API's answer; ok=false for an error that is not a refusal (an
// outage, ErrUnitBusy, ErrUnitChanged and ErrEmployeeChangedConcurrently: 503 unavailable -- the client repeats with its
// Idempotency-Key).
func employmentProblem(err error) (*Problem, bool) {
	var ef *tenant.EmployeeFieldError
	var cf *tenant.CardFieldError
	switch {
	case errors.Is(err, tenant.ErrUnknownEmployee):
		return problemEmployeeNotFound, true
	case errors.Is(err, tenant.ErrEmployeeArchived):
		return problemEmployeeArchived, true
	case errors.Is(err, tenant.ErrUnknownVenueRef):
		return problemLocationNotFound, true
	case errors.Is(err, tenant.ErrWeekLocked):
		return problemWeekLocked, true
	case errors.Is(err, tenant.ErrProbationRegistration):
		return problemRegistrationOnProbation, true
	case errors.Is(err, tenant.ErrTerminationBeforeHire):
		return problemHireAfterLastDay, true
	case errors.As(err, &ef):
		if ef.Field == tenant.FieldLocationRef {
			return problemLocationRefInvalid, true
		}
		return problemEmployeeRef, true
	case errors.As(err, &cf):
		switch cf.Field {
		case "employment_type":
			return problemEmploymentTypeInvalid, true
		case "registration_status":
			return problemRegistrationInvalid, true
		case "fixed_hours", "fixed_hours,standard_hours_per_day":
			return problemContractHoursInvalid, true
		case "standard_hours_per_day":
			return problemDayHoursInvalid, true
		case "hire_date":
			return problemHireDateInvalid, true
		case "pay_type":
			return problemPayTypeInvalid, true
		case "start_date":
			return problemPayFromInvalid, true
		}
	}
	return nil, false
}

// employmentOpen is the business gate, reached only past authenticate, scopeGate and writesTakeNoQuery: false answers
// the unknown-route 404 (a closed business, or no domain wired);
// an outage is answered here and reported as false too.
func (s *Surface) employmentOpen(w http.ResponseWriter, r *http.Request) bool {
	p, _ := PrincipalOf(r)
	if s.employment == nil {
		s.notFound(w, r)
		return false
	}
	open, err := s.employment.EmploymentOpen(r.Context(), p.TenantID)
	if err != nil {
		s.unavailable(w, r, "reading whether the employment sub-resource is open failed", err)
		return false
	}
	if !open {
		s.notFound(w, r)
		return false
	}
	return true
}

func (s *Surface) putEmployment(w http.ResponseWriter, r *http.Request) {
	if !s.employmentOpen(w, r) {
		return
	}
	ref, ok := employeeRef(r, employmentTail)
	if !ok {
		writeProblem(w, problemEmployeeRef)
		return
	}
	body, prob := readBody(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	in, prob := parseEmploymentBody(body)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	p, _ := PrincipalOf(r)
	var done tenant.EmploymentPutResult
	out, replayed, ok := s.write(w, r, body, func(ctx context.Context, tx pgx.Tx, g *Gate) (apikey.Outcome, error) {
		res, err := s.employment.PutEmploymentTx(ctx, tx, tenant.EmploymentPut{
			TenantID: p.TenantID, ActorID: *p.Actor(), Via: p.Attribution().Via, ClientID: p.Attribution().ClientID,
			ExternalRef: ref, LocationRef: in.locationRef,
			EmploymentType: in.employmentType, RegistrationStatus: in.registrationStatus,
			ContractHours: in.contractHours, StandardHoursPerDay: in.dayHours, HireDate: in.hireDate,
			PayType: in.payType, PayTypeFrom: in.payTypeFrom,
		}, func(ctx context.Context) error { return g.Admit(ctx, WriteEmployeeChange) })
		if err != nil {
			if prob, refusal := employmentProblem(err); refusal {
				return apikey.Outcome{}, prob
			}
			return apikey.Outcome{}, err
		}
		done = res
		id := res.Employment.EmployeeID
		return apikey.Outcome{Status: http.StatusOK, Ref: &id}, nil
	})
	if !ok {
		return
	}
	e := done.Employment
	if replayed {
		if out.Ref == nil {
			s.unavailable(w, r, "a replayed employment write carries no employee id", errors.New("nil result_ref"))
			return
		}
		got, err := s.employment.APIEmploymentByID(r.Context(), p.TenantID, *out.Ref)
		switch {
		case errors.Is(err, tenant.ErrUnknownEmployee):
			writeProblem(w, problemEmploymentGone)
			return
		case err != nil:
			s.unavailable(w, r, "reading a replayed employment failed", err)
			return
		}
		e = got
	}
	// Always 200: the PUT never opens a resource, so a replay answers what the first answer was.
	writeJSON(w, http.StatusOK, employmentOf(e))
}

func (s *Surface) getEmployment(w http.ResponseWriter, r *http.Request) {
	if !s.employmentOpen(w, r) {
		return
	}
	if _, prob := readQuery(r, nil, problemNoQuery); prob != nil {
		writeProblem(w, prob)
		return
	}
	ref, ok := employeeRef(r, employmentTail)
	if !ok {
		writeProblem(w, problemEmployeeRef)
		return
	}
	p, _ := PrincipalOf(r)
	e, err := s.employment.APIEmploymentByRef(r.Context(), p.TenantID, ref)
	if err != nil {
		if prob, refusal := employmentProblem(err); refusal {
			writeProblem(w, prob)
			return
		}
		s.unavailable(w, r, "reading an employment failed", err)
		return
	}
	writeJSON(w, http.StatusOK, employmentOf(e))
}
