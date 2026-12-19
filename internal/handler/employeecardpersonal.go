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
	SetPersonalDetails(ctx context.Context, a tenant.CardActor, employeeID uuid.UUID, p tenant.PersonalDetails) (tenant.PersonalDetails, error)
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

// employeeCardPersonal saves the personal fields (head office: class 1). A field the form did not send keeps its stored
// value -- an unsubmitted key never clears anything. Nationality and the greeting language are applied ONLY IF CHANGED
// (HR-REF §1.3.3): a posted value equal to the stored one in any case keeps the stored value byte for byte, so a
// case-only difference is no change and the trail does not name the field (TestEmployeeCard_ThePersonalSaveKeepsWhatItDidNotSend).
// Every value, kept or not, is still checked by the domain's rules.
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
	has := func(k string) bool { _, ok := form[k]; return ok }
	text := func(k string, stored *string) *string {
		if !has(k) {
			return stored
		}
		v := form.Get(k)
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return &v
	}
	unlessSame := func(k string, stored *string) *string {
		posted := text(k, stored)
		if posted != nil && stored != nil && strings.EqualFold(strings.TrimSpace(*posted), *stored) {
			return stored
		}
		return posted
	}
	next := cur
	if has("birth_date") {
		if next.BirthDate, err = parseDay(form.Get("birth_date")); err != nil {
			a.cardAnswer(w, r, employeeID, &tenant.CardFieldError{Field: "birth_date", Err: tenant.ErrCardField})
			return
		}
	}
	next.Nickname = text("nickname", cur.Nickname)
	next.Gender = text("gender", cur.Gender)
	next.Nationality = unlessSame("nationality", cur.Nationality)
	next.IDCardNumber = text("id_card_number", cur.IDCardNumber)
	next.PassportNumber = text("passport_number", cur.PassportNumber)
	next.Address = text("address", cur.Address)
	next.PhonePrimary = text("phone_primary", cur.PhonePrimary)
	next.PhoneSecondary = text("phone_secondary", cur.PhoneSecondary)
	next.GreetingLanguage = unlessSame("greeting_language", cur.GreetingLanguage)
	// The checkbox: the form sends a hidden "off" before it, so an unticked box is still a sent field.
	if has("greetings_enabled") {
		next.GreetingsEnabled = slices.Contains(form["greetings_enabled"], "on")
	}
	_, err = a.card.SetPersonalDetails(r.Context(), id.Admin.Actor(), employeeID, next)
	if err != nil && !errors.Is(err, tenant.ErrCardUnchanged) {
		var fe *tenant.CardFieldError
		if !errors.As(err, &fe) && !errors.Is(err, tenant.ErrUnknownEmployee) {
			a.log.Error("panel: could not save the personal details", "employee_id", employeeID)
		}
	}
	a.cardAnswer(w, r, employeeID, err)
}
