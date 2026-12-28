package handler

// employeecard.go -- THE PERSON CARD'S SCREENS (M17-06; docs/plan/m17-ik.md M17-06, HR-REF §1.3.2-§1.3.5, ADR 0052
// K6, Ç1): the card page (a scoped read), its edit page and the edit's writes (head office: class 1), and the
// business's lists (positions, company labels, employment-type labels: class 1). The personal fields live in
// employeecardpersonal.go -- the one handler file on the personal details' closed list.
//
// 🔴 THE CARD IS READ IN THE REQUEST'S VIEW (M17-04's handover). tenant.Staff.Card carries the view inside its first
// statement; a person of another branch answers EXACTLY as a person who does not exist (one 404 page, the same
// words). The edit page and its writes are head office's (scopeGate refuses a branch manager before the handler
// runs), so a branch manager is drawn no edit, move or archive control and their POST reads nothing.
//
// 🔴 THE OWN CARD (ADR 0037, M17-49). A linked manager's own protected fields -- fixed_hours, standard_hours_per_day,
// employment_type, registration_status, hire_date and the pay periods (termination_date is M17-07's archive; the
// person's day cutoff is the business-day block's) -- are drawn read only, and a POST that would change one is
// refused here (403). That is the first layer; the second and last is 00132's belt in the database, which the domain
// does not pre-empt -- it only NAMES the belt's refusal (tenant.ErrOwnCardField, the 42501 kept in the chain). An
// owner may; the trail row says self_decided.
//
// 🔴 THE EDIT WRITES ONLY WHAT IT CHANGED (M17-06 round 2). The employment form carries the values it was drawn with
// (was_*); the domain applies only the fields that differ, onto the row as it is under the lock -- another writer's
// change since the page was drawn is kept. The personal form keeps every field it did not send.
//
// 🔴 THE EMPLOYEE CODE IS DISPLAY ONLY (Q75 deferred, M17-05 (c)): no field here writes it.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The card's CardActor is the panel's verified session (M17-05's handover): the two types cannot drift apart.
var _ tenant.CardActor = adminauth.Actor{}

// The card's routes, built from the section's own URL.
var (
	employeeCardHref           = employeesHref + "/card"
	employeeCardEditHref       = employeeCardHref + "/edit"
	employeeCardNameHref       = employeeCardHref + "/name"
	employeeCardEmploymentHref = employeeCardHref + "/employment"
	employeeCardPersonalHref   = employeeCardHref + "/personal"
	employeeCardPayHref        = employeeCardHref + "/pay-type"
	employeeListsHref          = employeesHref + "/lists"
)

// panelCard is the slice of internal/domain/tenant the card's screens need, declared here at the consumer (§7). The
// personal half is panelPersonal (employeecardpersonal.go).
type panelCard interface {
	panelPersonal
	Card(ctx context.Context, tenantID, employeeID uuid.UUID, view permission.View) (tenant.Card, error)
	Rename(ctx context.Context, a tenant.CardActor, employeeID uuid.UUID, name string) (string, error)
	UpdateEmployment(ctx context.Context, a tenant.CardActor, employeeID uuid.UUID, base, next tenant.Employment) (tenant.Employment, error)
	SetPayType(ctx context.Context, a tenant.CardActor, employeeID uuid.UUID, payType string, start time.Time) ([]tenant.PayPeriod, error)
	Positions(ctx context.Context, tenantID uuid.UUID) ([]tenant.Position, error)
	CompanyLabels(ctx context.Context, tenantID uuid.UUID) ([]tenant.CompanyLabel, error)
	EmploymentTypeLabels(ctx context.Context, tenantID uuid.UUID) (map[string]string, error)
	CreatePosition(ctx context.Context, a tenant.CardActor, name string) (uuid.UUID, error)
	SetPositionActive(ctx context.Context, a tenant.CardActor, id uuid.UUID, active bool) error
	DeletePosition(ctx context.Context, a tenant.CardActor, id uuid.UUID) error
	CreateCompanyLabel(ctx context.Context, a tenant.CardActor, code, name string) (uuid.UUID, error)
	SetCompanyLabelActive(ctx context.Context, a tenant.CardActor, id uuid.UUID, active bool) error
	DeleteCompanyLabel(ctx context.Context, a tenant.CardActor, id uuid.UUID) error
	SetEmploymentTypeLabel(ctx context.Context, a tenant.CardActor, employmentType, label string) error
	DirectoryCounts(ctx context.Context, tenantID uuid.UUID, f tenant.DirectoryFilter) (tenant.DirectoryCounts, error)
}

// EmployeeCard gives the panel the person card's service (M17-06). Without it the card's routes answer "not
// available" and the People page draws no card filter, stat card or card link (the pages it drew before).
func EmployeeCard(c panelCard) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(c) {
			a.card = c
		}
	}
}

// problemCardUnknown is the card's ONE answer to a person who is not there for this request: another business's,
// another branch's, removed, or never existed -- the same page, so it answers nothing about which.
var problemCardUnknown = pages.ProblemView{
	Title:   "We could not find that person",
	Message: "Nobody with that link is on the list you can see.",
	Hint:    "Go back to People and open them from the list.",
}

// problemOwnCard is the refusal of a linked manager's own protected field (ADR 0037): nothing was written.
var problemOwnCard = pages.ProblemView{
	Title:   "This part of your own card is the owner's",
	Message: "Your sign-in is linked to this person, so you cannot change their hours, employment type, registration, hire date or pay type. Nothing was changed.",
	Hint:    "Ask an owner of the business to make the change.",
}

// cardUnavailable answers a card route in a build that did not wire the service.
func (a *AdminAuth) cardUnavailable(w http.ResponseWriter, r *http.Request) bool {
	if a.card != nil {
		return false
	}
	a.renderProblem(w, r, http.StatusServiceUnavailable, readFailedProblem(r))
	return true
}

// cardHref is a person's card page.
func cardHref(id uuid.UUID) string { return employeeCardHref + "?id=" + id.String() }

// cardEditHref is a person's edit page.
func cardEditHref(id uuid.UUID) string { return employeeCardEditHref + "?id=" + id.String() }

// The closed vocabularies a card URL may carry back.
var (
	cardDoneWords    = []string{"saved", "unchanged", "anonymised"}
	cardProblemWords = []string{"unreadable", "invalid", "probation", "dictionary", "overlap", "name"}
	// cardFieldWords are the field names a refusal may point at (CardFieldError's names).
	cardFieldWords = []string{"full_name", "hire_date", "fixed_hours", "standard_hours_per_day", "employment_type",
		"registration_status", "default_pay_type", "position_id", "company_label_id", "pay_type", "start_date",
		"nickname", "gender", "birth_date", "nationality", "id_card_number", "passport_number", "address",
		"phone_primary", "phone_secondary", "greeting_language"}
)

// ownCardOf reports whether the session is the card's linked admin, and whether it may still change the protected
// fields (an owner: ActOwnCardFields).
func ownCardOf(id httpx.AdminIdentity, c tenant.Card) (linked, mayProtected bool) {
	if c.LinkedAdmin == nil || *c.LinkedAdmin != id.Admin.AdminUserID {
		return false, true
	}
	return true, permission.Decide(reviewActor(id.Admin), permission.ActOwnCardFields, permission.Target{OwnRecord: true}).Allow
}

// employmentWords are the three employment types' default words (HR-REF §1.1.5's seed).
var employmentWords = map[string]string{
	tenant.EmploymentFullTime: "Full time", tenant.EmploymentPartTime: "Part time", tenant.EmploymentProbation: "Probation",
}

func employmentWord(labels map[string]string, v *string) string {
	if v == nil {
		return "—"
	}
	if l := labels[*v]; l != "" {
		return l
	}
	if w := employmentWords[*v]; w != "" {
		return w
	}
	return *v
}

var registrationWords = map[string]string{tenant.RegistrationRegistered: "Registered", tenant.RegistrationUnregistered: "Unregistered"}

var payWords = map[string]string{tenant.PayHourly: "Hourly", tenant.PayDaily: "Daily", tenant.PayMonthly: "Monthly"}

func dayText(t *time.Time) string {
	if t == nil {
		return "—"
	}
	return t.Format("2 Jan 2006")
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// unitText names a unit: the venue, and the department within it.
func unitText(venue, department string) string {
	if department == "" {
		return orDash(venue)
	}
	return orDash(venue) + " · " + department
}

// employeeCardPage serves the card (HR-REF §1.3.2): a scoped read.
func (a *AdminAuth) employeeCardPage(w http.ResponseWriter, r *http.Request) {
	if a.cardUnavailable(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	employeeID, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	}
	view, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return
	}
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, view)
	switch {
	case err == nil:
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.log.Info("panel: a card nobody can see here was asked for", "actor_id", id.Admin.AdminUserID)
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	default:
		a.log.Error("panel: could not read the person card", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	head := a.headOffice(r)
	v := pages.EmployeeCardView{
		PanelChrome: a.chrome(r, pages.TabEmployees),
		Initials:    components.Initials(c.Name),
		Name:        c.Name,
		Archived:    c.Archived(),
		Subtitle:    cardSubtitle(c),
		BackHref:    employeesHref,
		Done:        oneOfWords(r.URL.Query().Get("done"), cardDoneWords...),
	}
	v.PanelChrome.Crumbs = []pages.Crumb{{Label: pages.SectionLabel(pages.TabEmployees), Href: employeesHref}, {Label: c.Name}}
	v.PanelChrome.Title = c.Name
	v.PanelChrome.Kicker = "Person card"
	if head && !c.Anonymised() {
		// THE EDIT AND THE ARCHIVE ARE HEAD OFFICE'S (class 1): a branch manager is drawn neither. An anonymised person
		// (Q13 S6) is drawn neither either: nothing is left to edit, and the archive is final.
		v.EditHref = cardEditHref(c.ID)
		v.Archive = cardArchive(c)
	}
	v.Personal, v.PersonalUnread = a.cardPersonalLines(r, c, !head)
	v.Employment = cardEmploymentLines(c)
	if line, ok := cardBusinessDay(c); ok {
		v.Employment = append(v.Employment, line)
		// Read only here (M17-06): the person's business day is changed in its own block on the People card, with its
		// review and confirmation; the card links there for whoever may change it, when that block is wired.
		if a.businessDays != nil && mayChangeBusinessDay(id, tenant.CutoffPerson) {
			v.BusinessDayHref = rosterReturn(ledger.RosterFilter{}, c.ID, "", "") + "#" + businessDayAnchor
		}
	}
	v.Pay = cardPayRows(c, time.Now().In(c.Zone))
	v.DefaultPay = orDash(payWords[c.Employment.DefaultPayType])
	for _, u := range c.Units {
		unit := "Another branch" // masked by the statement: a venue this view does not show (M17-06 round 2)
		if u.InView {
			unit = unitText(u.LocationName, u.DepartmentName)
		}
		v.Units = append(v.Units, pages.CardUnitRow{Unit: unit, From: u.EffectiveFrom.Format("Mon 2 Jan 2006")})
	}
	// M17-25: the annual leave section, after the card's own read (a person of the view).
	v.Annual = a.cardAnnual(r, c)
	// M17-36: the work days, in the card's view (Q99 (b)'s mask is the domain's).
	var drawn bool
	if v.WorkHours, drawn = a.cardWorkHours(r, c, view); !drawn {
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	for _, act := range c.Activity {
		v.Activity = append(v.Activity, pages.CardActivityRow{When: act.At.In(c.Zone).Format("2 Jan 2006 15:04"), Text: activityText(act)})
	}
	// Q13 S6: the anonymisation's marker or button, in the heading's actions (anonymise.go).
	a.anonymiseCardActions(r, c, &v)
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminEmployeeCard(v))
}

// cardBusinessDay is the card's business day line (M17-06, HR-REF §1.3.2/3): the cutoff the tap uses for the person
// and where it comes from. The domain reads it inside the card's own transaction, after the in-view read
// (Card.BusinessDay -- DayCutoffs.Person's value, which the People card's block reads too); an archived person taps
// nothing and has no line.
func cardBusinessDay(c tenant.Card) (pages.CardLine, bool) {
	if c.BusinessDay == nil {
		return pages.CardLine{}, false
	}
	return pages.CardLine{Label: "Business day starts", Value: clockOf(c.BusinessDay.Value) + " — " + sourceText(c.BusinessDay.Source)}, true
}

// cardSubtitle is the header's `code · company · position` (HR-REF §1.3.2/1), the parts that are set.
func cardSubtitle(c tenant.Card) string {
	var parts []string
	if c.Code != "" {
		parts = append(parts, c.Code)
	}
	if c.CompanyName != "" {
		parts = append(parts, c.CompanyName)
	}
	switch {
	case c.PositionName != "":
		parts = append(parts, c.PositionName)
	case c.Role != "":
		parts = append(parts, c.Role)
	}
	return strings.Join(parts, " · ")
}

// cardArchive is THE ONE PLACE the card's archive controls are decided (M17-06's seam, wired to M17-07): the card
// does not archive or unarchive itself -- both go to the People card's own confirmation (M17-07's handlers and confirm
// gate), the archive's with its last working day field. A person not archived is drawn "Archive"; an archived one
// "Bring them back", unless an integration owns the row (external_ref: its system brings them back, M17-07); the
// caller draws neither to a branch manager (class 1).
func cardArchive(c tenant.Card) pages.CardArchiveView {
	switch {
	case !c.Archived():
		return pages.CardArchiveView{Href: confirmDeactivateHref(ledger.RosterFilter{}, c.ID), Label: "Archive"}
	case c.ExternalRef == "":
		return pages.CardArchiveView{Href: confirmUnarchiveHref(ledger.RosterFilter{}, c.ID), Label: "Bring them back"}
	default:
		return pages.CardArchiveView{}
	}
}

// cardEmploymentLines is the employment panel (HR-REF §1.3.2/3).
func cardEmploymentLines(c tenant.Card) []pages.CardLine {
	e := c.Employment
	registration := "—"
	if e.RegistrationStatus != nil && (e.EmploymentType == nil || *e.EmploymentType != tenant.EmploymentProbation) {
		registration = registrationWords[*e.RegistrationStatus]
	}
	company := c.CompanyName
	if c.CompanyCode != "" && company != "" {
		company = c.CompanyCode + " · " + company
	}
	position := c.PositionName
	if position == "" {
		position = c.Role
	}
	lines := []pages.CardLine{
		{Label: "Registered company", Value: orDash(company)},
		{Label: "Branch / Department", Value: unitText(c.LocationName, c.DepartmentName)},
		{Label: "Position", Value: orDash(position)},
		{Label: "Employment type", Value: employmentWord(c.TypeLabels, e.EmploymentType)},
		{Label: "Registration status", Value: registration},
		{Label: "Hire date", Value: dayText(e.HireDate), Mono: true},
		{Label: "Weekly hours", Value: e.FixedHours, Mono: true},
		{Label: "Standard hours per day", Value: e.StandardHoursPerDay, Mono: true},
		{Label: "Default for new periods", Value: payWords[e.DefaultPayType]},
		{Label: "Employee code", Value: orDash(c.Code), Mono: true},
	}
	if c.Archived() {
		// M17-07's handover: the termination date is the LAST WORKING DAY, inclusive.
		lines = append(lines, pages.CardLine{Label: "Last working day", Value: dayText(e.TerminationDate), Mono: true})
	}
	return lines
}

// cardPayRows is the pay type panel (HR-REF §1.3.2/4): the type of each period, never an amount (ADR 0052 Ç6).
func cardPayRows(c tenant.Card, now time.Time) []pages.CardPayRow {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	out := make([]pages.CardPayRow, 0, len(c.PayPeriods))
	for i := len(c.PayPeriods) - 1; i >= 0; i-- {
		p := c.PayPeriods[i]
		to := "open"
		if p.End != nil {
			to = p.End.Format("2 Jan 2006")
		}
		out = append(out, pages.CardPayRow{
			Type: payWords[p.PayType], From: p.Start.Format("2 Jan 2006"), To: to,
			Current: !p.Start.After(today) && (p.End == nil || !p.End.Before(today)),
		})
	}
	return out
}

// activityText is one feed row's sentence: what the writer recorded, never a personal value.
func activityText(act tenant.CardActivity) string {
	switch act.Action {
	case tenant.ActionEmployeePayTypeSet:
		if act.PayType != "" {
			return "Pay type " + strings.ToLower(orDash(payWords[act.PayType])) + " from " + act.StartDate
		}
		return "Pay type changed"
	case tenant.ActionEmployeeDayCutoffUpdated:
		if act.To != "" {
			return "Business day starts at " + act.To
		}
		return "Business day start reset to the default"
	case tenant.ActionEmployeeEmploymentUpdated:
		if len(act.Fields) > 0 {
			return "Employment changed: " + strings.ReplaceAll(strings.Join(act.Fields, ", "), "_", " ")
		}
		return "Employment changed"
	}
	return act.Action
}

// ------------------------------------------------------------------------------ the edit --

// employeeCardEdit serves the edit page (HR-REF §1.3.3): head office (class 1).
func (a *AdminAuth) employeeCardEdit(w http.ResponseWriter, r *http.Request) {
	if a.cardUnavailable(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	employeeID, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	}
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, permission.ViewAll())
	switch {
	case err == nil:
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	default:
		a.log.Error("panel: could not read the person card for editing", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	// Q13 S6: an anonymised person's card has nothing left to edit, and every writer refuses it (the domain reads the
	// marker under each write's lock); the page is not drawn, whoever asks.
	if c.Anonymised() {
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseAlready)
		return
	}
	positions, err := a.card.Positions(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the positions", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	companies, err := a.card.CompanyLabels(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the company labels", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	_, mayProtected := ownCardOf(id, c)
	// M17-54: on a connected business a row with a ref takes these fields from the connected system.
	fromRMS := a.rmsOwned(r, c.ExternalRef)
	e := c.Employment
	v := pages.EmployeeCardEditView{
		PanelChrome: a.chrome(r, pages.TabEmployees),
		ID:          c.ID.String(),
		BackHref:    cardHref(c.ID),
		Problem:     oneOfWords(r.URL.Query().Get("problem"), cardProblemWords...),
		Field:       oneOfWords(r.URL.Query().Get("field"), cardFieldWords...),
		NameAction:  employeeCardNameHref,
		FullName:    c.Name,
		Employment: pages.CardEmploymentForm{
			Action:         employeeCardEmploymentHref,
			ReadOnly:       !mayProtected,
			FromRMS:        fromRMS,
			Positions:      dictionaryOptions(positionOptions(positions), e.PositionID, c.PositionName),
			Companies:      dictionaryOptions(companyOptions(companies), e.CompanyLabelID, c.CompanyName),
			Types:          employmentTypeOptions(c.TypeLabels),
			PositionID:     uuidParam(e.PositionID),
			CompanyID:      uuidParam(e.CompanyLabelID),
			EmploymentType: textOf(e.EmploymentType),
			Registration:   textOf(e.RegistrationStatus),
			HireDate:       dateValue(e.HireDate),
			FixedHours:     e.FixedHours,
			DayHours:       e.StandardHoursPerDay,
			DefaultPay:     e.DefaultPayType,
		},
		Pay: pages.CardPayForm{Action: employeeCardPayHref, ReadOnly: !mayProtected, FromRMS: fromRMS, Type: e.DefaultPayType},
		Unit: pages.CardUnitForm{
			Action:       employeeMoveHref,
			LocationID:   uuidParam(c.LocationID),
			DepartmentID: uuidParam(c.DepartmentID),
		},
	}
	if screen, err := a.venues.Screen(r.Context(), id.TenantID(), permission.ViewAll()); err == nil {
		for _, ven := range screen.Venues {
			v.Unit.Locations = append(v.Unit.Locations, components.OptionView{Value: ven.ID.String(), Label: ven.Name})
		}
		for _, d := range screen.Departments {
			v.Unit.Departments = append(v.Unit.Departments, components.OptionView{Value: d.ID.String(), Label: d.Name, Group: d.LocationName})
		}
		if fromRMS {
			// M17-54 choice 3: their own venue (a department change) and the venues with no ref.
			refs, deptVenue := venueRefsOf(screen)
			v.Unit.Locations = rmsMoveLocations(v.Unit.Locations, v.Unit.LocationID, refs)
			v.Unit.Departments = rmsMoveDepartments(v.Unit.Departments, deptVenue, v.Unit.Locations)
		}
	} else {
		a.log.Error("panel: could not read the venues for the unit form", "err", err)
	}
	v.Personal, v.PersonalUnread = a.cardPersonalForm(r, c)
	v.PanelChrome.Crumbs = []pages.Crumb{
		{Label: pages.SectionLabel(pages.TabEmployees), Href: employeesHref},
		{Label: c.Name, Href: cardHref(c.ID)},
		{Label: "Edit"},
	}
	v.PanelChrome.Title = "Edit " + c.Name
	v.PanelChrome.Kicker = "Person card · head office"
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminEmployeeCardEdit(v))
}

func textOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func dateValue(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.DateOnly)
}

func positionOptions(ps []tenant.Position) []dictionaryOption {
	out := make([]dictionaryOption, 0, len(ps))
	for _, p := range ps {
		out = append(out, dictionaryOption{id: p.ID, label: p.Name, active: p.IsActive})
	}
	return out
}

func companyOptions(cs []tenant.CompanyLabel) []dictionaryOption {
	out := make([]dictionaryOption, 0, len(cs))
	for _, c := range cs {
		out = append(out, dictionaryOption{id: c.ID, label: c.Code + " · " + c.Name, active: c.IsActive})
	}
	return out
}

type dictionaryOption struct {
	id     uuid.UUID
	label  string
	active bool
}

// dictionaryOptions are a form's choices: the active entries, and the card's own entry even when it is inactive
// (HR-REF §1.2.10: forms hide inactive entries; a card keeps the one it names). The card's own entry is there EVEN
// WHEN THE LIST DOES NOT CARRY IT (the dictionaries are read with a 500-row bound): it is added from the card's own
// name (a caller with no name -- the add form's posted id -- adds nothing), so a save never sends the empty choice
// for a position or company the page did not draw (M17-06 round 2).
func dictionaryOptions(all []dictionaryOption, current *uuid.UUID, currentName string) []components.OptionView {
	var out []components.OptionView
	found := false
	for _, o := range all {
		mine := current != nil && *current == o.id
		found = found || mine
		if o.active || mine {
			out = append(out, components.OptionView{Value: o.id.String(), Label: o.label})
		}
	}
	if current != nil && !found && currentName != "" {
		out = append([]components.OptionView{{Value: current.String(), Label: currentName}}, out...)
	}
	return out
}

func employmentTypeOptions(labels map[string]string) []components.OptionView {
	out := make([]components.OptionView, 0, 3)
	for _, t := range []string{tenant.EmploymentFullTime, tenant.EmploymentPartTime, tenant.EmploymentProbation} {
		out = append(out, components.OptionView{Value: t, Label: employmentWord(labels, &t)})
	}
	return out
}

// cardWrite is the shared boundary of the card's writes: bound the body, parse it, read the subject.
func (a *AdminAuth) cardWrite(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if a.cardUnavailable(w, r) {
		return uuid.Nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxEmployeeActionBody)
	if err := r.ParseForm(); err != nil {
		// Classified, never printed: net/url quotes the input, and personal values travel through these forms.
		a.log.Warn("panel card write refused: the form could not be read")
		a.redirect(w, employeesHref+"?problem=unreadable")
		return uuid.Nil, false
	}
	employeeID, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("id")))
	if err != nil {
		a.log.Warn("panel card write refused: the posted employee id is not a uuid")
		a.redirect(w, employeesHref+"?problem=unreadable")
		return uuid.Nil, false
	}
	return employeeID, true
}

// cardAnswer turns a card write's outcome into the 303 (or the page) the press gets.
func (a *AdminAuth) cardAnswer(w http.ResponseWriter, r *http.Request, employeeID uuid.UUID, err error) {
	back := func(problem, field string) {
		q := url.Values{"id": {employeeID.String()}}
		setIf(q, "problem", oneOfWords(problem, cardProblemWords...))
		setIf(q, "field", oneOfWords(field, cardFieldWords...))
		a.redirect(w, employeeCardEditHref+"?"+q.Encode())
	}
	var fe *tenant.CardFieldError
	switch {
	case err == nil:
		a.redirect(w, cardHref(employeeID)+"&done=saved")
	case errors.Is(err, tenant.ErrCardUnchanged):
		a.redirect(w, cardHref(employeeID)+"&done=unchanged")
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
	case errors.Is(err, tenant.ErrAlreadyAnonymised):
		// Q13 S6: a write on an anonymised person's card (the domain's refusal under the write's lock). Ids only.
		a.log.Info("panel card write refused: the person was anonymised", "employee_id", employeeID)
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseAlready)
	case errors.Is(err, tenant.ErrRMSOwned):
		// M17-54: the connected system's field on this row. No trail; ids only (§7).
		a.log.Info("panel card write refused: the connected system's field", "employee_id", employeeID)
		a.renderProblem(w, r, http.StatusConflict, problemRMSOwned)
	case errors.Is(err, tenant.ErrOwnCardField):
		a.log.Warn("panel card write refused: a linked manager's own protected field", "employee_id", employeeID)
		a.renderProblem(w, r, http.StatusForbidden, problemOwnCard)
	case errors.Is(err, tenant.ErrProbationRegistration):
		back("probation", "registration_status")
	case errors.Is(err, tenant.ErrUnknownDictionaryEntry):
		back("dictionary", "")
	case errors.Is(err, tenant.ErrPayPeriodOverlap):
		back("overlap", "start_date")
	case errors.Is(err, tenant.ErrEmployeeName):
		back("name", "full_name")
	case errors.As(err, &fe):
		// The field's NAME, never its value (§7, ADR 0052 K6).
		a.log.Warn("panel card write refused: a field cannot be stored", "field", fe.Field)
		back("invalid", fe.Field)
	default:
		a.log.Error("panel: could not save the person card", "err", err, "employee_id", employeeID)
		a.writeFailed(w, r, err)
	}
}

// employeeCardName renames a person (the panel's name rule, normalised -- HR-REF §1.2.1 (3)).
func (a *AdminAuth) employeeCardName(w http.ResponseWriter, r *http.Request) {
	employeeID, ok := a.cardWrite(w, r)
	if !ok {
		return
	}
	_, err := a.card.Rename(r.Context(), httpx.AdminOf(r).Admin.Actor(), employeeID, r.PostFormValue("full_name"))
	a.cardAnswer(w, r, employeeID, err)
}

// parseDay reads an <input type=date> value; "" is nil, anything else that is not a date is an error.
func parseDay(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func optionalID(raw string) (*uuid.UUID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func optionalWord(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	return &raw
}

// employeeCardEmployment saves the employment fields. A field a read-only form did not send keeps the card's value;
// a linked manager's change of a protected field is refused here (403), before the domain and 00132 refuse it again.
// Probation hides the registration status on the form and CLEARS it here (HR-REF §1.2.8): the row never holds both.
func (a *AdminAuth) employeeCardEmployment(w http.ResponseWriter, r *http.Request) {
	employeeID, ok := a.cardWrite(w, r)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, permission.ViewAll())
	if err != nil {
		a.cardAnswer(w, r, employeeID, err)
		return
	}
	// THE PAGE'S OWN VALUES (M17-06, the stale form): the form carries what it was drawn with (was_*) beside what the
	// manager sent; only a field whose two differ is a change, and the domain applies only those onto the row as it is
	// under the lock -- a field another writer changed since the page was drawn is kept. A field the form did not send
	// (a disabled select, a missing key) is no change at all.
	base := c.Employment
	bad := employmentFromForm(r.PostForm, "was_", &base)
	next := base
	if b := employmentFromForm(r.PostForm, "", &next); b != "" {
		bad = b
	}
	if bad != "" {
		a.cardAnswer(w, r, employeeID, &tenant.CardFieldError{Field: bad, Err: tenant.ErrCardField})
		return
	}
	if next.EmploymentType != nil && *next.EmploymentType == tenant.EmploymentProbation {
		next.RegistrationStatus = nil
	}
	// M17-54: the connected system's fields come before the own-card rule (choice 8) -- the row's fact, not the actor's.
	if protectedChanged(base, next) && a.rmsOwned(r, c.ExternalRef) {
		a.cardAnswer(w, r, employeeID, tenant.ErrRMSOwned)
		return
	}
	if linked, mayProtected := ownCardOf(id, c); linked && !mayProtected && protectedChanged(base, next) {
		a.cardAnswer(w, r, employeeID, tenant.ErrOwnCardField)
		return
	}
	_, err = a.card.UpdateEmployment(r.Context(), id.Admin.Actor(), employeeID, base, next)
	a.cardAnswer(w, r, employeeID, err)
}

// employmentFromForm overwrites in e every employment field the form sent under prefix+name, and answers the name of
// the first that does not parse ("" when all do). A key the form did not send leaves e's value.
func employmentFromForm(form url.Values, prefix string, e *tenant.Employment) string {
	has := func(k string) bool { _, ok := form[prefix+k]; return ok }
	get := func(k string) string { return form.Get(prefix + k) }
	var bad string
	var err error
	if has("position_id") {
		if e.PositionID, err = optionalID(get("position_id")); err != nil {
			bad = "position_id"
		}
	}
	if has("company_label_id") {
		if e.CompanyLabelID, err = optionalID(get("company_label_id")); err != nil {
			bad = "company_label_id"
		}
	}
	if has("employment_type") {
		e.EmploymentType = optionalWord(get("employment_type"))
	}
	if has("registration_status") {
		e.RegistrationStatus = optionalWord(get("registration_status"))
	}
	if has("hire_date") {
		if e.HireDate, err = parseDay(get("hire_date")); err != nil {
			bad = "hire_date"
		}
	}
	if has("fixed_hours") {
		e.FixedHours = strings.TrimSpace(get("fixed_hours"))
		if e.FixedHours == "" {
			e.FixedHours = "0" // HR-REF §1.3.3: blank is 0
		}
	}
	if has("standard_hours_per_day") {
		e.StandardHoursPerDay = strings.TrimSpace(get("standard_hours_per_day"))
	}
	if has("default_pay_type") {
		e.DefaultPayType = strings.TrimSpace(get("default_pay_type"))
	}
	return bad
}

// protectedChanged reports whether next changes one of the own-card belt's employment fields.
func protectedChanged(cur, next tenant.Employment) bool {
	sameDay := func(x, y *time.Time) bool {
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		return x.Format(time.DateOnly) == y.Format(time.DateOnly)
	}
	sameText := func(x, y *string) bool { return textOf(x) == textOf(y) }
	hours := func(h string) string {
		if strings.Contains(h, ".") {
			h = strings.TrimRight(strings.TrimRight(h, "0"), ".")
		}
		return h
	}
	return !sameDay(cur.HireDate, next.HireDate) || !sameText(cur.EmploymentType, next.EmploymentType) ||
		!sameText(cur.RegistrationStatus, next.RegistrationStatus) || hours(cur.FixedHours) != hours(next.FixedHours) ||
		hours(cur.StandardHoursPerDay) != hours(next.StandardHoursPerDay)
}

// employeeCardPay sets the pay type from a day (payperiods.go's write rule). The pay periods are protected on a
// linked row: a linked manager's press is refused here.
func (a *AdminAuth) employeeCardPay(w http.ResponseWriter, r *http.Request) {
	employeeID, ok := a.cardWrite(w, r)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, permission.ViewAll())
	if err != nil {
		a.cardAnswer(w, r, employeeID, err)
		return
	}
	if a.rmsOwned(r, c.ExternalRef) {
		a.cardAnswer(w, r, employeeID, tenant.ErrRMSOwned)
		return
	}
	if linked, mayProtected := ownCardOf(id, c); linked && !mayProtected {
		a.cardAnswer(w, r, employeeID, tenant.ErrOwnCardField)
		return
	}
	start, err := parseDay(r.PostFormValue("start_date"))
	if err != nil || start == nil {
		a.cardAnswer(w, r, employeeID, &tenant.CardFieldError{Field: "start_date", Err: tenant.ErrCardField})
		return
	}
	_, err = a.card.SetPayType(r.Context(), id.Admin.Actor(), employeeID, strings.TrimSpace(r.PostFormValue("pay_type")), *start)
	a.cardAnswer(w, r, employeeID, err)
}

// ----------------------------------------------------------------------------- the lists --

// employeeLists serves the business's lists (HR-REF §1.3.4): head office (class 1).
func (a *AdminAuth) employeeLists(w http.ResponseWriter, r *http.Request) {
	if a.cardUnavailable(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	positions, err := a.card.Positions(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the positions", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	companies, err := a.card.CompanyLabels(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the company labels", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	labels, err := a.card.EmploymentTypeLabels(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the employment type labels", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	v := pages.EmployeeListsView{
		PanelChrome: a.chrome(r, pages.TabEmployees),
		Action:      employeeListsHref,
		Done:        oneOfWords(r.URL.Query().Get("done"), listDoneWords...),
		Problem:     oneOfWords(r.URL.Query().Get("problem"), listProblemWords...),
	}
	for _, p := range positions {
		v.Positions = append(v.Positions, pages.ListRow{ID: p.ID.String(), Label: p.Name, Active: p.IsActive})
	}
	for _, c := range companies {
		v.Companies = append(v.Companies, pages.ListRow{ID: c.ID.String(), Code: c.Code, Label: c.Name, Active: c.IsActive})
	}
	for _, t := range []string{tenant.EmploymentFullTime, tenant.EmploymentPartTime, tenant.EmploymentProbation} {
		v.Types = append(v.Types, pages.ListRow{ID: t, Code: t, Label: employmentWord(labels, &t)})
	}
	v.PanelChrome.Crumbs = []pages.Crumb{{Label: pages.SectionLabel(pages.TabEmployees), Href: employeesHref}, {Label: "Lists"}}
	v.PanelChrome.Title = "Positions, companies and employment types"
	v.PanelChrome.Kicker = "People · head office"
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminEmployeeLists(v))
}

var (
	listDoneWords    = []string{"saved", "unchanged"}
	listProblemWords = []string{"unreadable", "invalid", "taken", "in-use", "unknown"}
	listOps          = []string{"position-add", "position-on", "position-off", "position-delete", "company-add",
		"company-on", "company-off", "company-delete", "type-label"}
)

// employeeListsSave is the lists' one POST: `do` names the act (a closed set).
func (a *AdminAuth) employeeListsSave(w http.ResponseWriter, r *http.Request) {
	if a.cardUnavailable(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxEmployeeActionBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel lists write refused: the form could not be read")
		a.redirect(w, employeeListsHref+"?problem=unreadable")
		return
	}
	actor := httpx.AdminOf(r).Admin.Actor()
	ctx := r.Context()
	op := r.PostFormValue("do")
	if !slices.Contains(listOps, op) {
		a.redirect(w, employeeListsHref+"?problem=unreadable")
		return
	}
	var err error
	entry := func() (uuid.UUID, bool) {
		id, perr := uuid.Parse(strings.TrimSpace(r.PostFormValue("entry")))
		return id, perr == nil
	}
	switch op {
	case "position-add":
		_, err = a.card.CreatePosition(ctx, actor, r.PostFormValue("name"))
	case "company-add":
		_, err = a.card.CreateCompanyLabel(ctx, actor, r.PostFormValue("code"), r.PostFormValue("name"))
	case "type-label":
		err = a.card.SetEmploymentTypeLabel(ctx, actor, strings.TrimSpace(r.PostFormValue("entry")), r.PostFormValue("label"))
	default:
		eid, ok := entry()
		if !ok {
			a.redirect(w, employeeListsHref+"?problem=unknown")
			return
		}
		switch op {
		case "position-on", "position-off":
			err = a.card.SetPositionActive(ctx, actor, eid, op == "position-on")
		case "position-delete":
			err = a.card.DeletePosition(ctx, actor, eid)
		case "company-on", "company-off":
			err = a.card.SetCompanyLabelActive(ctx, actor, eid, op == "company-on")
		case "company-delete":
			err = a.card.DeleteCompanyLabel(ctx, actor, eid)
		}
	}
	switch {
	case err == nil:
		a.redirect(w, employeeListsHref+"?done=saved")
	case errors.Is(err, tenant.ErrCardUnchanged):
		a.redirect(w, employeeListsHref+"?done=unchanged")
	case errors.Is(err, tenant.ErrDictionaryEntryTaken):
		a.redirect(w, employeeListsHref+"?problem=taken")
	case errors.Is(err, tenant.ErrDictionaryEntryInUse):
		a.redirect(w, employeeListsHref+"?problem=in-use")
	case errors.Is(err, tenant.ErrUnknownDictionaryEntry):
		a.redirect(w, employeeListsHref+"?problem=unknown")
	case errors.Is(err, tenant.ErrCardField):
		a.redirect(w, employeeListsHref+"?problem=invalid")
	default:
		a.log.Error("panel: could not save the lists", "err", err)
		a.writeFailed(w, r, err)
	}
}

// ------------------------------------------------------------------------- the directory --

// cardLink is the card's link for the People card, "" in a build without the card's service.
func (a *AdminAuth) cardLink(id uuid.UUID) string {
	if a.card == nil {
		return ""
	}
	return cardHref(id)
}

// payFilterOptions and employmentFilterOptions are the directory's card filters.
func payFilterOptions() []components.OptionView {
	return []components.OptionView{
		{Value: tenant.PayHourly, Label: payWords[tenant.PayHourly]},
		{Value: tenant.PayDaily, Label: payWords[tenant.PayDaily]},
		{Value: tenant.PayMonthly, Label: payWords[tenant.PayMonthly]},
	}
}

func employmentFilterOptions(labels map[string]string) []components.OptionView {
	out := make([]components.OptionView, 0, len(employmentFilterWords))
	for _, w := range employmentFilterWords {
		t, reg, ok := strings.Cut(w, ".")
		label := employmentWord(labels, &t)
		if ok {
			label += " – " + registrationWords[reg]
		}
		out = append(out, components.OptionView{Value: w, Label: label})
	}
	return out
}

// directory adds the card's filters and stat cards to the People page (M17-06, HR-REF §1.3.1). The counts are of
// the FILTERED set the list shows -- the status chip included -- in the request's view; a failed count says so on
// the cards and the list below still stands (§4.6).
func (a *AdminAuth) directory(r *http.Request, f ledger.RosterFilter, v *pages.EmployeesView) {
	if a.card == nil {
		return
	}
	id := httpx.AdminOf(r)
	labels, err := a.card.EmploymentTypeLabels(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the employment type labels", "err", err)
		labels = nil
	}
	v.Filters.Card = &components.RosterCardFilter{
		Employment: employmentParam(f), Pay: f.PayType,
		Employments: employmentFilterOptions(labels), Pays: payFilterOptions(),
	}
	d := &pages.DirectoryView{}
	if a.headOffice(r) {
		d.ListsHref = employeeListsHref
	}
	counts, err := a.card.DirectoryCounts(r.Context(), id.TenantID(), tenant.DirectoryFilter{
		Name: f.Name, Status: f.Status, LocationID: f.LocationID, DepartmentID: f.DepartmentID,
		EmploymentType: f.EmploymentType, RegistrationStatus: f.RegistrationStatus, PayType: f.PayType, View: f.View,
	})
	if err != nil {
		a.log.Error("panel: could not count the directory", "err", err)
		d.Unread = true
	} else {
		d.Total, d.OnBooks, d.Units, d.NewHires, d.UpcomingBirthdays =
			counts.Total, counts.OnBooks, counts.Units, counts.NewHires, counts.UpcomingBirthdays
	}
	v.Directory = d
}

// staffCardFieldsOr is the add form's card block as it was posted, or an empty one.
func staffCardFieldsOr(c *components.StaffCardFields) components.StaffCardFields {
	if c == nil {
		return components.StaffCardFields{}
	}
	return *c
}

// postedCardFields reads the add form's card block (M17-06) when the card's service is wired: the echo for a
// refusal, and the command's fields. A date that is not a date is a refusal by field.
func (a *AdminAuth) postedCardFields(r *http.Request, posted *components.StaffFormView, c *tenant.AddCommand) string {
	if a.card == nil {
		return ""
	}
	f := components.StaffCardFields{
		PositionID: strings.TrimSpace(r.PostFormValue("position_id")),
		HireDate:   strings.TrimSpace(r.PostFormValue("hire_date")),
		Gender:     strings.TrimSpace(r.PostFormValue("gender")),
		BirthDate:  strings.TrimSpace(r.PostFormValue("birth_date")),
		Mobile:     r.PostFormValue("phone_primary"),
	}
	posted.Card = &f
	var err error
	if c.PositionID, err = optionalID(f.PositionID); err != nil {
		return "position_id"
	}
	if c.HireDate, err = parseDay(f.HireDate); err != nil {
		return "hire_date"
	}
	if c.BirthDate, err = parseDay(f.BirthDate); err != nil {
		return "birth_date"
	}
	c.Gender, c.Mobile = f.Gender, f.Mobile
	return ""
}

// addCardFieldSentences are the add form's card refusals, by field (never the value).
// addOwnCardSentence is the add form's own-card refusal (ADR 0037; 00132's belt behind a carried link, 00135), in
// the card's own-card pattern.
const addOwnCardSentence = "Your sign-in is linked to this person, so their hire date and employment type are the " +
	"owner's to set. Leave them blank, or ask the owner. Nothing was changed."

// addOwnCardBranchSentence is the same refusal for a branch manager, whose add is born on probation with a required
// hire date (tenant.Staff.Add): they cannot leave those blank, so the one remedy is the owner.
const addOwnCardBranchSentence = "Your sign-in is linked to this person, so the owner adds them back. " +
	"Ask the owner to do it. Nothing was changed."

var addCardFieldSentences = map[string]string{
	"position_id":   "Choose a position from the list, or type a job title.",
	"hire_date":     "Give the day they start, as a date.",
	"gender":        "Choose their gender.",
	"birth_date":    "Give their birthday, as a date.",
	"phone_primary": "Give their mobile number with the country code, for example +356.",
	"email":         "Give their email address.",
}
