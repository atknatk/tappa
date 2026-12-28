package tenant

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func pgCheck(constraint string) error {
	return &pgconn.PgError{Code: "23514", ConstraintName: constraint, Message: "check"}
}

// TestPlanPayType_TheRuleWithoutADatabase: the plan for each shape of the write rule, the periods given in
// a scrambled order with a gap -- the same start is in place; covering periods close the day before; the
// new end is the day before the next start, or open; nothing that ends before the new start is touched.
func TestPlanPayType_TheRuleWithoutADatabase(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	end := func(s string) *time.Time { d := day(s); return &d }
	periods := []PayPeriod{
		{ID: c, PayType: PayMonthly, Start: day("2026-06-01")},
		{ID: a, PayType: PayHourly, Start: day("2026-01-01"), End: end("2026-02-15")},
		{ID: b, PayType: PayDaily, Start: day("2026-03-01"), End: end("2026-05-31")},
	}
	for _, x := range []struct {
		name      string
		pay       string
		start     string
		inPlace   *uuid.UUID
		closes    map[uuid.UUID]string
		end       string // "" open
		unchanged bool
	}{
		{"the same start, another type", PayMonthly, "2026-03-01", &b, nil, "", false},
		{"the same start, the same type", PayDaily, "2026-03-01", &b, nil, "", true},
		{"inside a closed period", PayHourly, "2026-04-10", nil, map[uuid.UUID]string{b: "2026-04-09"}, "2026-05-31", false},
		{"inside the open period", PayHourly, "2026-07-01", nil, map[uuid.UUID]string{c: "2026-06-30"}, "", false},
		{"before every period", PayHourly, "2025-11-01", nil, map[uuid.UUID]string{}, "2025-12-31", false},
		{"in a gap: nothing covers, the next start bounds it", PayDaily, "2026-02-20", nil, map[uuid.UUID]string{}, "2026-02-28", false},
	} {
		t.Run(x.name, func(t *testing.T) {
			plan, unchanged := planPayType(periods, x.pay, day(x.start))
			if unchanged != x.unchanged {
				t.Errorf("unchanged = %v, want %v", unchanged, x.unchanged)
			}
			if (plan.inPlace == nil) != (x.inPlace == nil) || (plan.inPlace != nil && *plan.inPlace != *x.inPlace) {
				t.Errorf("in place = %v, want %v", plan.inPlace, x.inPlace)
			}
			if x.inPlace != nil {
				return
			}
			if len(plan.closes) != len(x.closes) {
				t.Errorf("closes %v, want %v", plan.closes, x.closes)
			}
			for id, want := range x.closes {
				if got, ok := plan.closes[id]; !ok || got.Format(time.DateOnly) != want {
					t.Errorf("close of %s = %v, want %s", id, got, want)
				}
			}
			got := ""
			if plan.end != nil {
				got = plan.end.Format(time.DateOnly)
				if plan.end.Before(day(x.start)) {
					t.Errorf("the new period would end before it starts")
				}
			}
			if got != x.end {
				t.Errorf("the new end = %q, want %q", got, x.end)
			}
		})
	}
}

// TestPayPeriodErr_TheDatabasesRefusalsAreNamed: the overlap (23P01) and the one-per-start key (23505)
// are ErrPayPeriodOverlap by their constraints' names -- never a 500; another error passes through.
func TestPayPeriodErr_TheDatabasesRefusalsAreNamed(t *testing.T) {
	for _, c := range []*pgconn.PgError{
		{Code: "23P01", ConstraintName: "employee_pay_periods_no_overlap"},
		{Code: "23505", ConstraintName: "employee_pay_periods_one_per_start"},
	} {
		if err := payPeriodErr(c); !errors.Is(err, ErrPayPeriodOverlap) {
			t.Errorf("%s on %s maps to %v, want ErrPayPeriodOverlap", c.Code, c.ConstraintName, err)
		}
		if err := cardErr("x", payPeriodErr(c)); !errors.Is(err, ErrPayPeriodOverlap) {
			t.Errorf("cardErr loses the overlap: %v", err)
		}
	}
	other := &pgconn.PgError{Code: "23P01", ConstraintName: "something_else"}
	if err := payPeriodErr(other); errors.Is(err, ErrPayPeriodOverlap) {
		t.Errorf("another constraint's 23P01 maps to the overlap")
	}
}

// TestPersonalWriteErr_TheFieldNotTheValue: each personal table CHECK maps to its field's name.
func TestPersonalWriteErr_TheFieldNotTheValue(t *testing.T) {
	for constraint, field := range map[string]string{
		"employee_personal_details_nickname_shape":          "nickname",
		"employee_personal_details_gender_known":            "gender",
		"employee_personal_details_birth_date_sane":         "birth_date",
		"employee_personal_details_nationality_shape":       "nationality",
		"employee_personal_details_id_card_shape":           "id_card_number",
		"employee_personal_details_passport_shape":          "passport_number",
		"employee_personal_details_address_shape":           "address",
		"employee_personal_details_phone_primary_shape":     "phone_primary",
		"employee_personal_details_phone_secondary_shape":   "phone_secondary",
		"employee_personal_details_greeting_language_shape": "greeting_language",
	} {
		var fe *CardFieldError
		if err := personalWriteErr(pgCheck(constraint)); !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s maps to %v, want the field %s", constraint, err, field)
		}
	}
}

// TestEmploymentWriteErr_ARefusalNamesItsFields: the database's employment refusals map to the field they
// are about by constraint name; a numeric overflow (22003 names no column) names both hours fields.
func TestEmploymentWriteErr_ARefusalNamesItsFields(t *testing.T) {
	for constraint, field := range map[string]string{
		"employees_fixed_hours_not_negative":    "fixed_hours",
		"employees_standard_hours_per_day_sane": "standard_hours_per_day",
	} {
		var fe *CardFieldError
		if err := employmentWriteErr(pgCheck(constraint)); !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s maps to %v, want the field %s", constraint, err, field)
		}
	}
	var fe *CardFieldError
	if err := employmentWriteErr(&pgconn.PgError{Code: "22003"}); !errors.As(err, &fe) || fe.Field != "fixed_hours,standard_hours_per_day" {
		t.Errorf("22003 maps to %v, want both hours fields named", err)
	}
}
