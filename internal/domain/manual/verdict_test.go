package manual

// verdict_test.go -- M17-50: VerdictFor and PartnerGate are the ONE rule that chooses a manual record's verdict
// (ADR 0052 Ç2; ADR 0037 §4, §9 question 2 (a); open topic 16 -> (a)), and manualRefusal maps 00133's manual
// trigger arms by CONSTRAINT name. Pure: no database.

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	wOwner    = Writer{Role: "owner", Mode: "all", Active: true}
	wHead     = Writer{Role: "manager", Mode: "all", Active: true}
	wBranch   = Writer{Role: "manager", Mode: "locations", Active: true}
	wDisabled = Writer{Role: "manager", Mode: "all", Active: false}
)

func own(w Writer) Writer { w.OwnRecord = true; return w }

// TestVerdictFor_OkOnlyForAnApproversOrdinaryUnheldRecord is the card's positive rule, row by row: 'ok' <=> an
// active writer, holding the manual-punch approval (owner or 'all'), not a linked manager's own record, and not
// sent for review; 'flag' otherwise; an unresolved writer is refused.
func TestVerdictFor_OkOnlyForAnApproversOrdinaryUnheldRecord(t *testing.T) {
	tests := []struct {
		name string
		w    Writer
		hold bool
		want string
		self bool
		err  error
	}{
		{"an owner", wOwner, false, "ok", false, nil},
		{"a head-office manager", wHead, false, "ok", false, nil},
		{"a branch manager", wBranch, false, "flag", false, nil},
		{"an owner sends it for review", wOwner, true, "flag", false, nil},
		{"a head-office manager sends it for review", wHead, true, "flag", false, nil},
		{"a branch manager sends it for review", wBranch, true, "flag", false, nil},
		{"a linked head-office manager's own record", own(wHead), false, "flag", false, nil},
		{"a linked branch manager's own record", own(wBranch), false, "flag", false, nil},
		{"a linked owner's own record", own(wOwner), false, "ok", true, nil},
		{"a linked owner's own record sent for review", own(wOwner), true, "flag", false, nil},
		{"a disabled writer", wDisabled, false, "", false, ErrWriterUnresolved},
		{"an unknown role", Writer{Role: "admin", Mode: "all", Active: true}, false, "", false, ErrWriterUnresolved},
		{"an owner in an impossible mode", Writer{Role: "owner", Mode: "locations", Active: true}, false, "", false, ErrWriterUnresolved},
		{"a manager in no mode", Writer{Role: "manager", Mode: "", Active: true}, false, "", false, ErrWriterUnresolved},
		{"the zero writer", Writer{}, false, "", false, ErrWriterUnresolved},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := VerdictFor(tc.w, tc.hold)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if v.Value != tc.want || v.SelfDecided != tc.self {
				t.Errorf("verdict %q self_decided %v, want %q %v", v.Value, v.SelfDecided, tc.want, tc.self)
			}
		})
	}
}

// TestPartnerGate_OkOrNothingAtAPartnersVenue: a record at a holding partner's venue is written 'ok' or refused --
// a branch manager, a linked head-office manager's own record and "send for review" are refused; an owner's own
// passes stamped; a head-office manager's record of another passes.
func TestPartnerGate_OkOrNothingAtAPartnersVenue(t *testing.T) {
	tests := []struct {
		name string
		w    Writer
		hold bool
		self bool
		err  error
	}{
		{"an owner", wOwner, false, false, nil},
		{"a head-office manager, another's record", wHead, false, false, nil},
		{"a linked owner's own record", own(wOwner), false, true, nil},
		{"a branch manager", wBranch, false, false, ErrBranchAtPartnerVenue},
		{"a linked branch manager's own record", own(wBranch), false, false, ErrOwnRecordAtPartnerVenue},
		{"a linked head-office manager's own record", own(wHead), false, false, ErrOwnRecordAtPartnerVenue},
		{"a linked head-office manager's own record sent for review", own(wHead), true, false, ErrOwnRecordAtPartnerVenue},
		{"an owner sends it for review", wOwner, true, false, ErrNoHoldAtPartnerVenue},
		{"a head-office manager sends it for review", wHead, true, false, ErrNoHoldAtPartnerVenue},
		{"a disabled writer", wDisabled, false, false, ErrWriterUnresolved},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := PartnerGate(tc.w, tc.hold)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("err %v, want %v", err, tc.err)
			}
			if tc.err == nil && (v.Value != "ok" || v.SelfDecided != tc.self) {
				t.Errorf("verdict %q self_decided %v, want ok %v", v.Value, v.SelfDecided, tc.self)
			}
		})
	}
}

// TestManualRefusal_MapsTheTriggersArmsByName: each of 00133's manual arms maps to its error by CONSTRAINT name
// (marked as the database's refusal), whatever the message says; an unnamed 23514, another SQLSTATE and a
// non-database error pass through unchanged.
func TestManualRefusal_MapsTheTriggersArmsByName(t *testing.T) {
	for constraint, want := range map[string]error{
		"manual_record_writer":       ErrWriterUnresolved,
		"manual_record_self_site":    ErrOwnRecordAtPartnerVenue,
		"manual_record_branch_site":  ErrBranchAtPartnerVenue,
		"manual_record_site_pending": ErrNoHoldAtPartnerVenue,
		"manual_record_ok_writer":    ErrNotApprover,
		"manual_record_self_ok":      ErrOwnRecord,
	} {
		got := manualRefusal(&pgconn.PgError{Code: "23514", ConstraintName: constraint, Message: "any text the migration owns"})
		var db refusedByDatabase
		if !errors.Is(got, want) || !errors.As(got, &db) || !isWriterRefusal(got) {
			t.Errorf("%s -> %v, want %v marked as the database's", constraint, got, want)
		}
	}
	for _, err := range []error{
		&pgconn.PgError{Code: "23514", Message: "manual_record_writer"},
		&pgconn.PgError{Code: "23505", ConstraintName: "manual_record_writer"},
		errors.New("manual_record_writer"),
	} {
		if got := manualRefusal(err); got != err || isWriterRefusal(got) {
			t.Errorf("%v -> %v, want it unchanged", err, got)
		}
	}
}
