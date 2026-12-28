package handler

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atknatk/tappa/web/templates/pages"
)

// ADR 0037's T148-6 (M17-51, 2026-12-14): T148-0's planned rung is gone. The guarantee runs for a linked sign-in
// (M17-49, M17-50), so the Rules screen draws its promise like every other rung, the summary counts it, and the
// Managers form says what is true: a manager decides their own records until the owner links them. The words are
// pinned in internal/domain/tenant (TestRulesScreen_TheSelfReviewSentenceIsWhatMatchDoes); this file pins what the
// screens draw around them.

const (
	t1480PlannedIntro  = "The last one below is still planned"
	t1480InviteWarning = "A manager can currently decide their own flagged record and type their own hours."
	linkInviteSentence = "Until you link a manager's sign-in to their employee record, they can decide their own flagged records."
)

// TestRulesScreen_EveryRungDrawsItsPromiseAndNoneIsPlanned: the summary counts every guardrail, the introduction no
// longer names a planned rung, and every rung -- sys:no-self-review included -- draws its effect, its lock label and
// the engine's sentence. MUTATION (measured, M17-51): the lock label put back behind a condition on the sid -> red.
func TestRulesScreen_EveryRungDrawsItsPromiseAndNoneIsPlanned(t *testing.T) {
	screen := policyScreenFixture()
	const line = `<p class="font-mono text-xs uppercase tracking-widest text-ink/70">`
	want := fmt.Sprintf("%s%d guardrails · %d baseline", line, len(screen.Guardrails), len(screen.Baseline))
	page := policyStatePage(t, policyPageState{screen: screen})
	if !strings.Contains(page, want) {
		t.Errorf("the page does not open with %q", want)
	}
	if strings.Contains(page, "planned") {
		t.Error("the Rules page still says planned")
	}
	body := policyGuaranteeBytes(t, screen, false)
	if strings.Contains(strings.Join(strings.Fields(body), " "), t1480PlannedIntro) {
		t.Error("the introduction still names a planned rung")
	}
	seen := false
	for _, g := range screen.Guardrails {
		number := fmt.Sprintf(`<span class="rung-no">%02d</span>`, g.Order)
		at := strings.Index(body, number)
		if at < 0 {
			t.Fatalf("%s has no rung", g.Sid)
		}
		plate := body[at+len(number):]
		if next := strings.Index(plate, `class="rung-no"`); next >= 0 {
			plate = plate[:next]
		}
		for _, promise := range []string{"Cannot be switched off", "Engine’s reason:", "effect-pill--locked"} {
			if !strings.Contains(plate, promise) {
				t.Errorf("%s's rung does not draw %q", g.Sid, promise)
			}
		}
		seen = seen || g.Sid == "sys:no-self-review"
	}
	if !seen {
		t.Fatal("PREMISE: the fixture has no sys:no-self-review rung")
	}
}

// TestManagersForm_TheLinkSentenceIsInTheFormAndNowhereElse: the invitation form carries the true sentence once, inside
// the form, across its whole row from the tablet up; T148-0's sentence is in no template; a server that sends no
// invitations draws no form and so no sentence.
func TestManagersForm_TheLinkSentenceIsInTheFormAndNowhereElse(t *testing.T) {
	render := func(canSend bool) string {
		t.Helper()
		var buf bytes.Buffer
		v := pages.ManagersView{CanSend: canSend, InviteHref: managersInviteHref, CancelHref: managersCancelHref, NameMaxLength: 100}
		if err := pages.AdminManagers(v).Render(context.Background(), &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	sentence := linkInviteSentence
	with := render(true)
	if n := strings.Count(with, sentence); n != 1 {
		t.Fatalf("the sentence appears %d times with the form, want 1", n)
	}
	open := strings.Index(with, managersInviteHref)
	at := strings.Index(with, sentence)
	end := strings.Index(with[open:], "</form>")
	if open < 0 || end < 0 || at < open || at > open+end {
		t.Errorf("the sentence at %d is outside the invite form %d..%d", at, open, open+end)
	}
	if !strings.Contains(with[max(0, at-120):at], "md:basis-full") {
		t.Error("the sentence does not take the form's whole row from the tablet up")
	}
	if strings.Contains(render(false), sentence) {
		t.Error("no form is drawn on a server that sends no invitations, and the sentence belongs to the form")
	}
	templates, err := filepath.Glob(filepath.Join("..", "..", "web", "templates", "*", "*.templ"))
	if err != nil || len(templates) < 10 {
		t.Fatalf("read %d template(s): %v", len(templates), err)
	}
	for _, path := range templates {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), t1480InviteWarning) {
			t.Errorf("%s still carries T148-0's sentence", path)
		}
		n := strings.Count(string(src), linkInviteSentence)
		if want := filepath.Base(path) == "admininvites.templ"; want != (n == 1) || n > 1 {
			t.Errorf("%s carries the sentence %d time(s)", path, n)
		}
	}
}
