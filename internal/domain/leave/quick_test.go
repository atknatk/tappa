package leave

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
)

// quickDay is a markable day: Annual is the active code, Sick is drawn open (its limit withheld from a branch), Day Off
// is closed by the employment type, the rest open.
func quickDay(active leaverules.Code, id uuid.UUID, status leaverules.Status) QuickLeave {
	var types []DayType
	for _, c := range leaverules.Codes() {
		t := DayType{Code: c, Open: true}
		if c == leaverules.DayOff {
			t = DayType{Code: c, Reason: leaverules.ReasonNoDayOffForFullTime}
		}
		types = append(types, t)
	}
	return QuickLeave{DayTypes: DayTypes{Markable: true, Types: types, Active: active}, ActiveID: id, ActiveStatus: status}
}

// TestQuickLeave_TheLockClosesNewMarks: under the lock every code but the active one is closed with ReasonWeekLocked
// (Gate's priority 1 outranks the employment type and a withheld limit); the active code keeps its button; a
// day that is not the reader's keeps its reasonless closed buttons; unlocked changes nothing. ReasonWeekLocked is told
// to a branch manager as itself (it is not a withheld reason), so closing with it discloses nothing.
func TestQuickLeave_TheLockClosesNewMarks(t *testing.T) {
	if errors.Is(RefusalFor(editorBranch, leaverules.ReasonWeekLocked), ErrGateWithheld) {
		t.Fatal("ReasonWeekLocked is withheld from a branch: withLock would close a button with a hidden reason")
	}
	id := uuid.New()
	open := quickDay(leaverules.Annual, id, leaverules.Approved)
	if got := withLock(open, false); got.Locked || !equalTypes(got.Types, open.Types) {
		t.Errorf("unlocked: %+v, want the day unchanged", got)
	}
	got := withLock(open, true)
	if !got.Locked {
		t.Error("Locked not set")
	}
	for _, ty := range got.Types {
		switch {
		case ty.Code == leaverules.Annual:
			if !ty.Open || ty.Reason != leaverules.NoReason {
				t.Errorf("the active code under the lock: %+v, want open", ty)
			}
		case ty.Open || ty.Reason != leaverules.ReasonWeekLocked:
			t.Errorf("%s under the lock: %+v, want closed with week_locked", ty.Code, ty)
		}
	}
	if !equalTypes(open.Types, quickDay(leaverules.Annual, id, leaverules.Approved).Types) {
		t.Error("withLock changed its input's buttons")
	}

	closed := QuickLeave{DayTypes: DayTypes{Types: closedTypes()}}
	if got := withLock(closed, true); !got.Locked || !equalTypes(got.Types, closedTypes()) {
		t.Errorf("a day not the reader's to mark: %+v, want six reasonless closed buttons", got.Types)
	}
}

func equalTypes(a, b []DayType) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestQuickLeave_ConfirmAndRemoveUnderTheLock: M17-25's hand-off as corrected on 2026-12-22 (FD-6, M17-31 choice 8):
// the lock closes Confirm and a real record's Remove; a planned record's Remove stays open. With no record neither is
// drawn.
func TestQuickLeave_ConfirmAndRemoveUnderTheLock(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		name                string
		id                  uuid.UUID
		status              leaverules.Status
		locked              bool
		wantConfirm, wantRm bool
	}{
		{"planned, open week", id, leaverules.Planned, false, true, true},
		{"planned, locked week", id, leaverules.Planned, true, false, true},
		{"pending, open week", id, leaverules.Pending, false, false, true},
		{"pending, locked week", id, leaverules.Pending, true, false, false},
		{"approved, open week", id, leaverules.Approved, false, false, true},
		{"approved, locked week", id, leaverules.Approved, true, false, false},
		{"no record, open week", uuid.Nil, 0, false, false, false},
		{"no record, locked week", uuid.Nil, 0, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			active := leaverules.Annual
			if tt.id == uuid.Nil {
				active = ""
			}
			q := withLock(quickDay(active, tt.id, tt.status), tt.locked)
			if q.ConfirmOpen() != tt.wantConfirm || q.RemoveOpen() != tt.wantRm {
				t.Errorf("confirm %v remove %v, want %v %v", q.ConfirmOpen(), q.RemoveOpen(), tt.wantConfirm, tt.wantRm)
			}
		})
	}
}
