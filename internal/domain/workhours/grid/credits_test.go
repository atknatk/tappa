package grid_test

import (
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// leave's Service is grid.Credits' one producer (M17-38 choice 1): cmd/tappa's wiring relies on it, and this line
// breaks the build the day the two drift apart.
var _ grid.Credits = (*leave.Service)(nil)
