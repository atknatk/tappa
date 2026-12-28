package handler

// phaseb_test.go -- M17-19 (Faz B kapanışı): the closure's route checks over the whole of the plan's write surface, read
// from the scope inventory rather than listed by hand, so a plan write added later is counted without being named.

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
)

// planWriteRoutes are the inventory's POSTs under the Shifts page and leave's four: every write that reaches the
// shift plan or a roster label.
func planWriteRoutes() []string {
	var out []string
	for key := range panelRouteScopes {
		method, path, _ := strings.Cut(key, " ")
		if method != http.MethodPost {
			continue
		}
		if strings.HasPrefix(path, shiftsHref+"/") || path == leaveMarkHref || strings.HasPrefix(path, leaveMarkHref+"/") {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// TestPhaseB_EveryPlanWriteIsRefusedWhileSuspended (M17-19, "Rotalar"): a suspended business is refused every plan write
// -- the replace of days, the copy and the templates, the Shifts page's two preferences and leave's four -- with the
// suspension's own page, for both roles, before any service is asked (no option is given: a route that reached its
// handler would answer 503, not the suspension). The count is PINNED: a plan write added to the inventory turns this
// red until it is counted here, and one mounted outside the main writing group (ADR 0025 §3) is red below.
func TestPhaseB_EveryPlanWriteIsRefusedWhileSuspended(t *testing.T) {
	routes := planWriteRoutes()
	// Seven under /admin/shifts (days, copy, templates, templates/apply, templates/delete, unit, columns) and leave's four.
	if len(routes) != 11 {
		t.Errorf("the plan's write routes are %d, want 11 (recount and pin): %v", len(routes), routes)
	}
	suspensionSentence := func(body string) bool {
		for _, s := range []string{suspensionSentenceNonPayment, suspensionSentenceTermsBreach, suspensionSentenceNeutral} {
			if strings.Contains(body, s) {
				return true
			}
		}
		return false
	}
	for _, role := range []string{"owner", "manager"} {
		b := claimPanelWith(t, leaveAdmins(role, leaveHeadScope, true), nil, newFakeLedger())
		for _, path := range routes {
			res := b.do(http.MethodPost, path, url.Values{})
			if res.Code != http.StatusForbidden || !suspensionSentence(res.Body.String()) {
				t.Errorf("%s: a suspended business's POST %s answered %d without the suspension's sentence", role, path, res.Code)
			}
		}
	}
	// CONTROL: the same presses in a business that is not suspended never meet the suspension.
	b := claimPanelWith(t, leaveAdmins("owner", leaveHeadScope, false), nil, newFakeLedger())
	for _, path := range routes {
		if res := b.do(http.MethodPost, path, url.Values{}); suspensionSentence(res.Body.String()) {
			t.Errorf("CONTROL: POST %s met the suspension in a business that is not suspended", path)
		}
	}
}

// TestPhaseB_EveryPlanWriteIsClassified (M17-19, "Rotalar"): every plan write is in the scope inventory's scoped class
// except the column preference, which is one's own (class 0), and leave's decision, which is head office's
// (ActLeaveDecide, class 1) -- none is unclassified.
func TestPhaseB_EveryPlanWriteIsClassified(t *testing.T) {
	for _, path := range planWriteRoutes() {
		want := scopeScoped
		switch path {
		case shiftsColumnsHref:
			want = scopeFree
		case leaveDecideHref:
			want = scopeHeadOffice
		}
		if got := panelRouteScopes[routeKey(http.MethodPost, path)]; got != want {
			t.Errorf("POST %s is %v, want %v", path, got, want)
		}
	}
}
