package handler

// employeecardpersonal.go -- THE PERSON CARD'S PERSONAL FIELDS (M17-06; ADR 0052 K6). The one handler file on the
// personal details' closed list (internal/domain/tenant's personaldetails_scan_test.go, personalPlaces): every
// function here that names Staff.PersonalDetails, Staff.SetPersonalDetails or the tenant.PersonalDetails type is on
// that list by name, and nothing else in this package may name them.
//
// 🔴 A VALUE NEVER REACHES A LOG, AN ERROR OR THE TRAIL (CLAUDE.md §7, ADR 0052 K6): a refusal names the field, the
// trail row (the domain's) names the changed fields, and no line below prints a value.
//
// 🔴 WHO SEES THEM. The card is read in the request's view (employeecard.go), so a branch manager sees the personal
// fields of their own branch's people only (the matrix's "employee read"). The ID card and passport numbers are
// HIDDEN from a branch manager: the source's branch detail modal (HR-REF §1.3.5) lists Nickname, Gender, Birthday,
// Mobile, Phone, Email and an unnamed "ID" -- it does not name the passport, and "ID" does not say whether it is the
// ID card number -- so the safer side of §7 is taken (M17-06's card correction).

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// panelPersonal is the personal half of panelCard, declared at the consumer (§7).
type panelPersonal interface {
	PersonalDetails(ctx context.Context, tenantID, employeeID uuid.UUID) (tenant.PersonalDetails, error)
	UpdatePersonalDetails(ctx context.Context, a tenant.CardActor, employeeID uuid.UUID, base, next tenant.PersonalDetails) (tenant.PersonalDetails, error)
}

var genderWords = map[string]string{"male": "Male", "female": "Female", "other": "Other"}

func personalText(s *string) string {
	if s == nil {
		return "—"
	}
	return *s
}

// cardPersonalLines is the card's personal panel (HR-REF §1.3.2/2) for a person the view already showed (c), or
// (nil, true) when the read failed -- the card says so rather than showing empty fields (§4.6). branch hides the ID
// card and passport numbers (the header's note).
func (a *AdminAuth) cardPersonalLines(r *http.Request, c tenant.Card, branch bool) ([]pages.CardLine, bool) {
	id := httpx.AdminOf(r)
	p, err := a.card.PersonalDetails(r.Context(), id.TenantID(), c.ID)
	if err != nil {
		a.log.Error("panel: could not read the personal details for the card", "err", err)
		return nil, true
	}
	email, err := a.staff.Email(r.Context(), id.TenantID(), c.ID)
	if err != nil {
		a.log.Error("panel: could not read the address for the card", "err", err)
		return nil, true
	}
	gender := "—"
	if p.Gender != nil {
		gender = genderWords[*p.Gender]
	}
	greetings := "Off"
	if p.GreetingsEnabled {
		greetings = "On"
	}
	lines := []pages.CardLine{
		{Label: "Name", Value: c.Name},
		{Label: "Nickname", Value: personalText(p.Nickname)},
		{Label: "Gender", Value: gender},
		{Label: "Birthday", Value: dayText(p.BirthDate), Mono: true},
		{Label: "Nationality", Value: personalText(p.Nationality), Mono: true},
		{Label: "Greeting language", Value: personalText(p.GreetingLanguage), Mono: true},
		{Label: "Birthday greeting", Value: greetings},
		{Label: "Email", Value: orDash(email), Mono: true},
		{Label: "Mobile", Value: personalText(p.PhonePrimary), Mono: true},
		{Label: "Phone", Value: personalText(p.PhoneSecondary), Mono: true},
	}
	if !branch {
		lines = append(lines,
			pages.CardLine{Label: "ID card number", Value: personalText(p.IDCardNumber), Mono: true},
			pages.CardLine{Label: "Passport number", Value: personalText(p.PassportNumber), Mono: true})
	}
	lines = append(lines, pages.CardLine{Label: "Address", Value: personalText(p.Address)})
	return lines, false
}

// cardPersonalForm is the edit page's personal form, filled from the card's values (head office only: the edit page
// is class 1); (nil, true) when the read failed -- no form is offered over values that could not be read.
func (a *AdminAuth) cardPersonalForm(r *http.Request, c tenant.Card) (*pages.CardPersonalForm, bool) {
	id := httpx.AdminOf(r)
	p, err := a.card.PersonalDetails(r.Context(), id.TenantID(), c.ID)
	if err != nil {
		a.log.Error("panel: could not read the personal details for the edit page", "err", err)
		return nil, true
	}
	return &pages.CardPersonalForm{
		Action:           employeeCardPersonalHref,
		Nickname:         textOf(p.Nickname),
		Gender:           textOf(p.Gender),
		BirthDate:        dateValue(p.BirthDate),
		Nationality:      textOf(p.Nationality),
		GreetingLanguage: textOf(p.GreetingLanguage),
		GreetingsEnabled: p.GreetingsEnabled,
		PhonePrimary:     textOf(p.PhonePrimary),
		PhoneSecondary:   textOf(p.PhoneSecondary),
		IDCardNumber:     textOf(p.IDCardNumber),
		PassportNumber:   textOf(p.PassportNumber),
		Address:          textOf(p.Address),
	}, false
}

// employeeCardPersonal saves the personal fields (head office: class 1). The form carries what the page was drawn
// with (was_*) next to what it sends: base is the stored details with the drawn values over them, next is base with
// the sent values over it, and the domain writes only the fields where next differs from base, under the row's lock
// -- a page drawn before another writer's change keeps that change (M17-06 round 3). A field the form did not send
// keeps its value; an unsubmitted key never clears anything. Nationality and the greeting language are applied ONLY IF
// CHANGED (HR-REF §1.3.3): a sent value equal to the drawn one in any case is the drawn value byte for byte, so a
// case-only difference is no change and the trail does not name the field
// (TestEmployeeCard_ThePersonalSaveKeepsWhatItDidNotSend). Every written value is still checked by the domain's rules.
func (a *AdminAuth) employeeCardPersonal(w http.ResponseWriter, r *http.Request) {
	employeeID, ok := a.cardWrite(w, r)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	cur, err := a.card.PersonalDetails(r.Context(), id.TenantID(), employeeID)
	if err != nil {
		a.cardAnswer(w, r, employeeID, err)
		return
	}
	form := r.PostForm
	// over writes the form's values under prefix onto d; only a sent key changes anything. sameCase names the two
	// fields a case-only difference from d's value does not change.
	over := func(prefix string, d *tenant.PersonalDetails, sameCase bool) bool {
		has := func(k string) bool { _, ok := form[prefix+k]; return ok }
		text := func(k string, dst **string) {
			if !has(k) {
				return
			}
			v := form.Get(prefix + k)
			if strings.TrimSpace(v) == "" {
				*dst = nil
				return
			}
			*dst = &v
		}
		unlessSame := func(k string, dst **string) {
			was := *dst
			text(k, dst)
			if sameCase && *dst != nil && was != nil && strings.EqualFold(strings.TrimSpace(**dst), *was) {
				*dst = was
			}
		}
		if has("birth_date") {
			day, err := parseDay(form.Get(prefix + "birth_date"))
			if err != nil {
				return false
			}
			d.BirthDate = day
		}
		text("nickname", &d.Nickname)
		text("gender", &d.Gender)
		unlessSame("nationality", &d.Nationality)
		text("id_card_number", &d.IDCardNumber)
		text("passport_number", &d.PassportNumber)
		text("address", &d.Address)
		text("phone_primary", &d.PhonePrimary)
		text("phone_secondary", &d.PhoneSecondary)
		unlessSame("greeting_language", &d.GreetingLanguage)
		// The checkbox: the form sends a hidden "off" before it, so an unticked box is still a sent field.
		if has("greetings_enabled") {
			d.GreetingsEnabled = slices.Contains(form[prefix+"greetings_enabled"], "on")
		}
		return true
	}
	base := cur
	if !over("was_", &base, false) {
		a.cardAnswer(w, r, employeeID, &tenant.CardFieldError{Field: "birth_date", Err: tenant.ErrCardField})
		return
	}
	next := base
	if !over("", &next, true) {
		a.cardAnswer(w, r, employeeID, &tenant.CardFieldError{Field: "birth_date", Err: tenant.ErrCardField})
		return
	}
	_, err = a.card.UpdatePersonalDetails(r.Context(), id.Admin.Actor(), employeeID, base, next)
	if err != nil && !errors.Is(err, tenant.ErrCardUnchanged) {
		var fe *tenant.CardFieldError
		if !errors.As(err, &fe) && !errors.Is(err, tenant.ErrUnknownEmployee) && !errors.Is(err, tenant.ErrAlreadyAnonymised) {
			a.log.Error("panel: could not save the personal details", "employee_id", employeeID)
		}
	}
	a.cardAnswer(w, r, employeeID, err)
}
