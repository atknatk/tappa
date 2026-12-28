package handler

// scopechrome_golden_test.go -- the panel chrome golden's M17-04 rows (the card's "the panel shell golden is
// extended: the scoped manager's view and the filtered counters"). panelbrand_golden_test.go holds every chrome
// that existed before the card and is unchanged; these are NEW renders -- a branch manager's chrome with the branch
// selector and its own branch's count -- so their digests were printed by this test from the card's own tree (there
// is no "before" for a screen that did not exist; claimgolden_test.go's reasoning).
//
// What the selector must NOT move is asserted structurally as well: the chrome with the selector is the chrome
// without it plus exactly the selector's form, and a scope of one branch draws no selector at all.

import (
	"bytes"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"github.com/atknatk/tappa/web/templates/pages"
)

// scopedChromeRenders is the corpus: fixed inputs only.
func scopedChromeRenders() []unbrandedRender {
	body := templ.Raw(`<p>the section's own body</p>`)
	two := func(chosen bool) pages.PanelBranch {
		return pages.PanelBranch{Action: panelBranchHref, Back: reviewHref, Chosen: chosen, Options: []pages.PanelBranchOption{
			{ID: goldenVenueA.String(), Name: "Alpha", Selected: chosen}, {ID: goldenVenueB.String(), Name: "Beta"}}}
	}
	chrome := func(tab pages.PanelTab, p pages.PendingBadge, b pages.PanelBranch) pages.PanelChrome {
		return pages.PanelChrome{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: tab, Pending: p, Branch: b}
	}
	return []unbrandedRender{
		{"PanelShell, branch manager, review, a branch chosen, its own count",
			pages.PanelShell(chrome(pages.TabReview, pages.PendingBadge{Known: true, N: 2}, two(true))), body},
		{"PanelShell, branch manager, employees, no branch chosen, an empty count",
			pages.PanelShell(chrome(pages.TabEmployees, pages.PendingBadge{Known: true}, two(false))), body},
		{"PanelShell, branch manager, review, one branch, no selector",
			pages.PanelShell(chrome(pages.TabReview, pages.PendingBadge{Known: true, N: 2},
				pages.PanelBranch{Action: panelBranchHref, Back: reviewHref, Chosen: true, Options: []pages.PanelBranchOption{{ID: goldenVenueA.String(), Name: "Alpha", Selected: true}}})), body},
	}
}

// scopedChromeGolden is what each render printed on the card's tree (2026-12-14; reprinted the same day when the
// branch manager's chrome stopped drawing the Rules tab -- audit round 2, item 5 -- 914 bytes less each).
var scopedChromeGolden = map[string]unbrandedDigest{
	"PanelShell, branch manager, review, a branch chosen, its own count":      {10055, "ef380be407f657b387c8452308a994fabb71279791c9fc11ac2d9efbd2de17c0"},
	"PanelShell, branch manager, employees, no branch chosen, an empty count": {9955, "09c546735148d6a60955cc9bc70c5c5e74a5574f3a4210b27a7de10ef6919518"},
	"PanelShell, branch manager, review, one branch, no selector":             {9527, "1d5ebe73c778e9d59ebe302ec291827d326e303a87e5f878852e0279153cf1ed"},
}

// TestScopeChrome_TheBranchManagersChromeIsTheGolden: each render is its digest; the selector adds exactly its form
// (between the business block's place and the navigation) and moves nothing else; one branch draws no selector.
func TestScopeChrome_TheBranchManagersChromeIsTheGolden(t *testing.T) {
	renders := scopedChromeRenders()
	if len(renders) != len(scopedChromeGolden) {
		t.Fatalf("%d renders, %d goldens", len(renders), len(scopedChromeGolden))
	}
	for _, r := range renders {
		body := renderUnbranded(t, r)
		want, ok := scopedChromeGolden[r.name]
		if got := digestUnbranded(body); !ok || got != want {
			t.Errorf("%s: %d bytes sha256 %s; the golden is %+v", r.name, got.n, got.sum, want)
		}
	}
	// Structure: the selector is one form, and without it the chrome is the plain manager chrome.
	plain := func(tab pages.PanelTab, p pages.PendingBadge) []byte {
		return renderUnbranded(t, unbrandedRender{"plain", pages.PanelShell(pages.PanelChrome{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: tab, Pending: p}),
			templ.Raw(`<p>the section's own body</p>`)})
	}
	for i, base := range [][]byte{plain(pages.TabReview, pages.PendingBadge{Known: true, N: 2}), plain(pages.TabEmployees, pages.PendingBadge{Known: true})} {
		with := renderUnbranded(t, renders[i])
		start := bytes.Index(with, []byte(`<form method="post" action="`+panelBranchHref+`"`))
		if start < 0 {
			t.Fatalf("%s: no selector form", renders[i].name)
		}
		end := bytes.Index(with[start:], []byte(`</form>`))
		cut := append(append([]byte{}, with[:start]...), with[start+end+len(`</form>`):]...)
		if !bytes.Equal(cut, base) {
			t.Errorf("%s: without the selector the chrome is not the plain manager chrome", renders[i].name)
		}
		if strings.Count(string(with), `name="location"`) != 1 {
			t.Errorf("%s: the selector is not one select", renders[i].name)
		}
	}
	if one := renderUnbranded(t, renders[2]); !bytes.Equal(one, plain(pages.TabReview, pages.PendingBadge{Known: true, N: 2})) {
		t.Errorf("a scope of one branch draws something beyond the plain manager chrome")
	}
	// The head-office tabs (M17-04 audit round 2, item 5): a branch manager's chrome draws no Rules tab; head office's
	// (the same chrome without the flag) draws it.
	rules := `href="` + mustSectionHref(pages.TabPolicies) + `"`
	for _, r := range renders {
		if strings.Contains(string(renderUnbranded(t, r)), rules) {
			t.Errorf("%s: a branch manager's chrome draws the Rules tab", r.name)
		}
	}
	head := renderUnbranded(t, unbrandedRender{"head office", pages.PanelShell(pages.PanelChrome{FullName: "Maria Borg", Role: "manager", Tab: pages.TabReview}),
		templ.Raw(`<p>the section's own body</p>`)})
	if !strings.Contains(string(head), rules) {
		t.Error("CONTROL: head office's chrome draws no Rules tab")
	}
}
