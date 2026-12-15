package permission

import (
	"slices"
	"strings"

	"github.com/google/uuid"
)

// View is what one panel request's SCOPED READS may show (M17-04, ADR 0052 Ç1 "Süzgeç sorgudadır"): every location
// of the business (head office: an owner, or a manager whose mode is 'all') or a closed list of locations (a branch
// manager: the branch selected in the panel's header, inside the scope).
//
// 🔴 THE ZERO VALUE IS "NOTHING". A View nobody built shows no row: not all, no location. Every reader takes it as a
// parameter and hands the database both halves -- the explicit "all" flag and the list -- and the one SQL predicate
// is (all OR location = ANY(list)); an empty or NULL list matches nothing (internal/db
// TestScopeFilter_EveryScopedQueryUsesTheOnePredicate holds every query to that form, and refuses the empty-array
// shapes that would read an empty list as "no filter"). "All" is never inferred from an empty list: it is its own
// bit, set only by ViewAll.
type View struct {
	all       bool
	locations []uuid.UUID
}

// ViewAll is head office's view: every location of the business.
func ViewAll() View { return View{all: true} }

// ViewOf is a view of exactly these locations (a zero id is dropped; none: nothing).
func ViewOf(locations ...uuid.UUID) View {
	out := make([]uuid.UUID, 0, len(locations))
	for _, l := range locations {
		if l != uuid.Nil {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return View{locations: slices.Compact(out)}
}

// All reports whether the view is head office's (no location filter).
func (v View) All() bool { return v.all }

// Locations is the view's location list for the database: never nil (an empty list is "nothing" either way, but a
// non-nil slice is what the reader means to send), and a copy.
func (v View) Locations() []uuid.UUID {
	if v.locations == nil {
		return []uuid.UUID{}
	}
	return slices.Clone(v.locations)
}

// Shows reports whether a row of location may be shown: every location for ViewAll, a listed one otherwise. A row with
// no location (a holding peer venue's record) is shown only to head office.
func (v View) Shows(location uuid.UUID) bool {
	if v.all {
		return true
	}
	return location != uuid.Nil && slices.Contains(v.locations, location)
}

// Empty reports whether the view shows nothing (no location and not all).
func (v View) Empty() bool { return !v.all && len(v.locations) == 0 }

// HeadOffice reports whether the matrix reads actor as head office -- an owner, or a manager whose mode is 'all' --
// the one test the panel uses to decide that a request's scoped reads are unfiltered. It asks Decide (a read on no
// location is allowed to head office alone), so it cannot disagree with the matrix.
func HeadOffice(actor Actor) bool {
	return Decide(actor, ActEmployeeRead, Target{}).Allow
}

// Branch reports whether actor is a branch manager the matrix knows (a manager whose mode is 'locations').
func Branch(actor Actor) bool { return classify(actor) == kindBranch }
