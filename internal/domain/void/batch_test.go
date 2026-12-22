package void

import (
	"testing"

	"github.com/atknatk/tappa/internal/domain/leave"
)

// TestVoid_TheBatchIsLeaves: the void's batch ceiling is leave's (the card), written out because the product code
// may not import leave (M17-20's allow-list); a change to either turns this red.
func TestVoid_TheBatchIsLeaves(t *testing.T) {
	if MaxBatch != leave.MaxBatch {
		t.Errorf("void.MaxBatch = %d, leave.MaxBatch = %d; the card makes them one ceiling", MaxBatch, leave.MaxBatch)
	}
}
