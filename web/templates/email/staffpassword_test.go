package email

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestStaffPasswordLetters_NameOnlyAVerifiedBusiness (M16-51, ADR 0051 §2.3.6): the link and the notice
// name the person and the business only for a VIES-verified business; otherwise neutral words. Anyone can
// ask for the link e-mail for any address, so an unverified business's chosen name must never reach it.
func TestStaffPasswordLetters_NameOnlyAVerifiedBusiness(t *testing.T) {
	ctx := context.Background()
	link := testBase + staffPasswordPath + "?" + staffPasswordParam + "=" + randomValue(t)
	notice := testBase + staffPasswordPath
	for _, verified := range []bool{true, false} {
		ml, err := RenderStaffPasswordLink(ctx, link, StaffPasswordLinkView{BaseURL: testBase, EmployeeName: "Maria Borg",
			BusinessName: "Kebab Factory", BusinessVerified: verified, ValidFor: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		mn, err := RenderStaffPasswordSet(ctx, notice, StaffPasswordSetView{BaseURL: testBase, EmployeeName: "Maria Borg",
			BusinessName: "Kebab Factory", BusinessVerified: verified})
		if err != nil {
			t.Fatal(err)
		}
		for name, m := range map[string]string{"link": ml.Text, "notice": mn.Text} {
			named := strings.Contains(m, "Maria Borg") && strings.Contains(m, "Kebab Factory")
			neutral := !strings.Contains(m, "Maria") && !strings.Contains(m, "Kebab")
			if verified && !named {
				t.Errorf("verified %s does not name the person and the business:\n%s", name, m)
			}
			if !verified && !neutral {
				t.Errorf("unverified %s names the person or the business:\n%s", name, m)
			}
		}
		if !strings.Contains(ml.Text, "1 hour") {
			t.Errorf("the link e-mail does not state its life:\n%s", ml.Text)
		}
		if ml.Subject != subjectStaffPasswordLink || mn.Subject != subjectStaffPasswordSet {
			t.Errorf("subjects %q, %q", ml.Subject, mn.Subject)
		}
	}
}

// TestStaffPasswordLetters_RefuseALinkOutsideTheirPage: the link e-mail takes only the page with its one
// token; the notice only the bare page -- a query would be a slot a credential could travel in.
func TestStaffPasswordLetters_RefuseALinkOutsideTheirPage(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{
		testBase + staffPasswordPath,
		testBase + staffPasswordPath + "?t=",
		testBase + staffPasswordPath + "?x=" + randomValue(t),
		testBase + resetPath + "?t=" + randomValue(t),
		"https://evil.example" + staffPasswordPath + "?t=" + randomValue(t),
	} {
		if _, err := RenderStaffPasswordLink(ctx, bad, StaffPasswordLinkView{BaseURL: testBase, ValidFor: time.Hour}); !errors.Is(err, ErrLink) {
			t.Errorf("the link e-mail took %q: %v", bad, err)
		}
	}
	for _, bad := range []string{
		testBase + staffPasswordPath + "?t=" + randomValue(t),
		testBase + staffPasswordPath + "/",
		testBase + signInPath,
	} {
		if _, err := RenderStaffPasswordSet(ctx, bad, StaffPasswordSetView{BaseURL: testBase}); !errors.Is(err, ErrLink) {
			t.Errorf("the notice took %q: %v", bad, err)
		}
	}
}
