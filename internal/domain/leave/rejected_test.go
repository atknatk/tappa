package leave

import (
	"testing"

	"github.com/google/uuid"
)

// TestRejectedLeave_TheReasonIsTheWritersAndHeadOffices: Q95 (a) -- the birth's writer and the submitted step's writer
// are shown the reason; head office and the owner are; any other branch manager is not, nor the rejecting manager's
// mere absence of a writer role.
func TestRejectedLeave_TheReasonIsTheWritersAndHeadOffices(t *testing.T) {
	reader, born, submitted := uuid.New(), uuid.New(), uuid.New()
	tests := []struct {
		name        string
		head        bool
		createdBy   uuid.UUID
		submittedBy *uuid.UUID
		want        bool
	}{
		{"a branch reader who wrote the birth", false, reader, nil, true},
		{"a branch reader who submitted the plan's label", false, born, &reader, true},
		{"a branch reader who wrote neither (born pending)", false, born, nil, false},
		{"a branch reader who wrote neither (submitted by another)", false, born, &submitted, false},
		{"head office, writer of neither", true, born, &submitted, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			who := editorBranch
			if tt.head {
				who = editorOwner
			}
			if got := reasonShown(who, reader, tt.createdBy, tt.submittedBy); got != tt.want {
				t.Errorf("reasonShown = %v, want %v", got, tt.want)
			}
		})
	}
}
