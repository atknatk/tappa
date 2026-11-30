package pages

import (
	"context"
	"strings"
	"testing"
)

// TestAppSigninSignals_TheyRenderAndAreAbsentWhenEmpty (M16-52, ADR 0051 §2.4.7): Odd shapes' "Phones set
// up by app sign-in (last 30 days)" block lists its people and is absent with none (a business where
// nobody did renders byte for byte); the approval list's row warns when the phone asks with a password
// sign-in's invitation, and only then.
func TestAppSigninSignals_TheyRenderAndAreAbsentWhenEmpty(t *testing.T) {
	ctx := context.Background()
	empty := renderPage(t, func(b *strings.Builder) error { return anomalyAppSigninSetups(AnomaliesView{}).Render(ctx, b) })
	if empty != "" {
		t.Fatalf("the block renders with no rows: %q", empty)
	}
	got := renderPage(t, func(b *strings.Builder) error {
		return anomalyAppSigninSetups(AnomaliesView{AppSigninSetupDays: 30,
			AppSigninSetups: []AnomalyAppSigninSetupView{{Who: "Maria Borg", On: "Mon 30 Nov 2026"}}}).Render(ctx, b)
	})
	for _, want := range []string{"Phones set up by app sign-in (last 30 days)", "Maria Borg", "Set up Mon 30 Nov 2026"} {
		if !strings.Contains(got, want) {
			t.Errorf("the block lacks %q", want)
		}
	}
}

func TestApprovalsCard_APasswordSigninsRequestWarns(t *testing.T) {
	ctx := context.Background()
	row := ApprovalRowView{ID: "r", Name: "Maria Borg", Client: "App", Code: "482 913", Asked: "just now", Deadline: "12:15"}
	plain := renderPage(t, func(b *strings.Builder) error {
		return approvalsCard(EmployeesView{Approvals: []ApprovalRowView{row}}).Render(ctx, b)
	})
	row.AppSignin = true
	warned := renderPage(t, func(b *strings.Builder) error {
		return approvalsCard(EmployeesView{Approvals: []ApprovalRowView{row}}).Render(ctx, b)
	})
	const warning = "asking after an app sign-in, not an invitation you sent"
	if strings.Contains(plain, warning) || !strings.Contains(warned, warning) {
		t.Fatalf("the warning: without the flag %v, with it %v", strings.Contains(plain, warning), strings.Contains(warned, warning))
	}
}
