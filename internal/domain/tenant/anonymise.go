package tenant

// anonymise.go -- Q13 step S6 (docs/plan/open-questions.md Q13; the coordinator's S6 design, U2/U4/U5/U7): the owner's
// "anonymise this person". One archived person's direct identifiers, personal details and old bonds -- the app
// password and every password link included, each holding an address (00182) -- go, in ONE transaction; the time and leave records stay (CLAUDE.md section 4.3), keyed by the same employee id, and show the
// placeholder name on this business's screens, which read the name from the employee row (U4). The employee row is
// NOT the only copy: a holding peer's site_punches keeps a snapshot of the name, external_ref and employee_code
// (00046), and punch_events keeps external_ref and employee_code (00048), which /v1 and the webhooks may already have
// sent -- all append-only, none touched. The confirmation page says so where it applies to the person (AnonymiseCosts).
//
// 🔴 IT IS THE EMPLOYER'S EXPLICIT DECISION, NOT THE PERIOD'S. The step does not read termination_date or the
// retention period: an Art. 17 request may come before any period ends, and an undated archive (no termination_date,
// archived before 00137) is anonymised only this way (U7). The period (config.Retention) is the switch that makes the
// panel offer the step at all, and it is the later automatic job's (S7) measure -- not this step's.
//
// 🔴 WHAT IT DOES NOT TOUCH: transactions, punch_events, site_punches, the leave records and their steps (section 4.3, U4,
// U5); admin_users and every identity table (U2) -- only the employee row's link to a login is cleared. It writes no
// deletion of any record: a later step decided by the lawyer's answer (deleting nameless time records when the period
// ends) stays possible, because this one is a separate, idempotent step that leaves its marker (00181's anonymised_at)
// and adds no trigger or constraint that would refuse a DELETE.
//
// THE ORDER INSIDE THE WRITE is Unarchive's: the actor is marked FIRST (00135's owner arm reads it when the link is
// cleared), then the employee row is locked (refuseOwnLinkedRow, FOR NO KEY UPDATE -- the person's lock for this
// write), and only then is admin_users read, by a plain read (ADR 0052's M17-50 note (c), managerlink.go's lock order).
//
// LOGS AND THE TRAIL: ids, counts and field NAMES only (CLAUDE.md section 7, ADR 0052 K6). No statement hands a
// personal value back to Go: the before-image is booleans, and the typed confirmation is compared in SQL.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionEmployeeAnonymised is the trail row of an anonymisation: the actor, the person as target, the names of the
// fields that changed and the counts of what was cut -- never a value.
const ActionEmployeeAnonymised = "employee.anonymised"

// anonymisedStaysArchived is 00181's CHECK: an anonymised row is a deactivated row.
const anonymisedStaysArchived = "employees_anonymised_stays_archived"

// anonymiseAttempts bounds the 40P01 retry (the revokes take the same locks as Unarchive's).
const anonymiseAttempts = signOutAttempts

// maxPlaceholder is employees.full_name's bound for every other writer (the panel's name rule, 120 characters).
const maxPlaceholder = 120

var (
	// ErrAnonymiseActive: the person is not archived. An active (or invited) person is archived first; nothing was
	// written.
	ErrAnonymiseActive = errors.New("tenant: only an archived employee can be anonymised")
	// ErrAlreadyAnonymised: the person carries 00181's marker -- a second press, or a stale page. Nothing was written.
	ErrAlreadyAnonymised = errors.New("tenant: the employee has already been anonymised")
	// ErrAnonymiseNameMismatch: the typed confirmation is not the person's name. Nothing was written.
	ErrAnonymiseNameMismatch = errors.New("tenant: the confirmation does not match the employee's name")
	// ErrAnonymiseNotPermitted: the actor is not an active owner of this business. The panel's route is owner-only;
	// this is the belt behind it (and 00135's arm behind this one, for a linked row).
	ErrAnonymiseNotPermitted = errors.New("tenant: only an owner of the business can anonymise an employee")
	// ErrAnonymisePlaceholder: the caller's placeholder is not a name the card could hold. A programming error.
	ErrAnonymisePlaceholder = errors.New("tenant: the anonymised name is not a valid name")
)

// AnonymiseCommand anonymises one archived person.
type AnonymiseCommand struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	// ActorID is the admin of the verified panel session, never the request's.
	ActorID uuid.UUID
	// Actor is the same admin (adminauth.Actor in production): clearing the link needs an owner's mark (00135).
	Actor CardActor
	// ConfirmName is what the owner typed; it must be the person's name (trimmed, case-insensitive).
	ConfirmName string
	// Placeholder is the fixed name the row takes (the panel's one constant; every screen shows it).
	Placeholder string
}

// Anonymised is what the step changed: the names of the fields it cleared or replaced, and the old bonds it cut
// (Bonds.StaffAppLinks counts the link rows DELETED here, not revoked as Unarchive's).
type Anonymised struct {
	// Fields are the column names that held something and now do not (or hold the placeholder), employees' first,
	// then employee_personal_details' -- in a fixed order. Names only.
	Fields []string
	Bonds  Unarchived
}

// anonymiseDetail is the trail row's payload: field names and counts only -- no name, no address, no number, no id of a
// session, device, invitation or request (CLAUDE.md section 7; ADR 0052 K6).
type anonymiseDetail struct {
	Fields                      []string `json:"fields"`
	SessionsRevoked             int      `json:"sessions_revoked"`
	AppDevicesRevoked           int      `json:"app_devices_revoked"`
	InvitesCancelled            int      `json:"invites_cancelled"`
	ActivationRequestsWithdrawn int      `json:"activation_requests_withdrawn"`
	InviteRequestsRemoved       int      `json:"invite_requests_removed"`
	StaffPasswordsRemoved       int      `json:"staff_passwords_removed"`
	StaffPasswordLinksRemoved   int      `json:"staff_password_links_removed"`
	// Trigger names the retention action (Q13 S7: retention.go's fixed words) on a row it wrote; the card's step leaves
	// it out, so S6's row keeps its shape.
	Trigger string `json:"trigger,omitempty"`
}

// validPlaceholder is the name rule the placeholder must keep: present, trimmed, bounded, no control character.
func validPlaceholder(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || utf8.RuneCountInString(s) > maxPlaceholder || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Anonymise runs the step (see the file's head), retrying a deadlock as Unarchive does.
func (s *Staff) Anonymise(ctx context.Context, c AnonymiseCommand) (Anonymised, error) {
	if err := requireIDs(c.TenantID, c.EmployeeID, c.ActorID); err != nil {
		return Anonymised{}, err
	}
	if err := unitActor(c.Actor, c.TenantID, c.ActorID); err != nil {
		return Anonymised{}, err
	}
	if !validPlaceholder(c.Placeholder) {
		return Anonymised{}, ErrAnonymisePlaceholder
	}
	if strings.TrimSpace(c.ConfirmName) == "" {
		return Anonymised{}, ErrAnonymiseNameMismatch
	}
	var (
		out Anonymised
		err error
	)
	for attempt := 1; ; attempt++ {
		out, err = s.anonymiseOnce(ctx, c)
		if !isDeadlock(err) || attempt == anonymiseAttempts {
			break
		}
		// The whole transaction was rolled back, so the next try starts from nothing.
		s.log.Warn("employee anonymisation deadlocked; retrying", "employee_id", c.EmployeeID, "attempt", attempt)
	}
	if err != nil {
		return Anonymised{}, wrap("anonymise", err)
	}
	// Ids, counts and field names only (section 7).
	s.log.Info("employee anonymised",
		"employee_id", c.EmployeeID, "actor_id", c.ActorID, "fields", len(out.Fields),
		"sessions_revoked", out.Bonds.Sessions, "app_devices_revoked", out.Bonds.AppDevices,
		"invites_cancelled", out.Bonds.Invites, "activation_requests_withdrawn", out.Bonds.ActivationRequests,
		"invite_requests_removed", out.Bonds.InviteRequests,
		"staff_app_signins_removed", out.Bonds.StaffAppSignIns, "staff_app_links_removed", out.Bonds.StaffAppLinks)
	return out, nil
}

func (s *Staff) anonymiseOnce(ctx context.Context, c AnonymiseCommand) (Anonymised, error) {
	var out Anonymised
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		// THE ACTOR FIRST: 00135's owner arm reads the mark when the link is cleared.
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		q := store.New(tx)
		// ADR 0037 (M17-49): a manager does not act on the row linked to their own login; an owner may. This locks the
		// row (FOR NO KEY UPDATE) for the rest of the transaction -- before any read of admin_users.
		if err := refuseOwnLinkedRow(ctx, q, c.TenantID, c.ActorID, c.EmployeeID); err != nil {
			return err
		}
		actor, err := q.GetLinkMember(ctx, store.GetLinkMemberParams{TenantID: c.TenantID, ID: c.ActorID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAnonymiseNotPermitted
		}
		if err != nil {
			return fmt.Errorf("read the actor: %w", err)
		}
		if actor.Role != "owner" || actor.Status != "active" {
			return ErrAnonymiseNotPermitted
		}
		who, err := q.LockEmployeeForAnonymise(ctx, store.LockEmployeeForAnonymiseParams{
			ConfirmName: c.ConfirmName, TenantID: c.TenantID, ID: c.EmployeeID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownEmployee
		}
		if err != nil {
			return fmt.Errorf("lock the employee: %w", err)
		}
		switch {
		case who.Status != statusDeactivated:
			return ErrAnonymiseActive
		case who.Anonymised:
			return ErrAlreadyAnonymised
		case !who.NameMatches:
			return ErrAnonymiseNameMismatch
		}
		out, err = s.anonymisePerson(ctx, tx, q, c.TenantID, c.EmployeeID, &c.ActorID, c.Placeholder, "")
		return err
	})
	return out, err
}

// anonymisePerson is ONE person's write, shared by the card's step (anonymiseOnce) and the retention action
// (retention.go): the employee row's identifiers, the personal row, the old bonds, the app password and every password
// link (S6b), and the person's trail row, in the
// caller's transaction. The caller has marked the actor where there is one (00135 reads the mark when a link is
// cleared) and holds the person's row lock (FOR NO KEY UPDATE), read archived and unmarked. actorID is the trail
// row's actor; trigger is "" for the card's step (its row keeps S6's shape) and names the retention action otherwise.
func (s *Staff) anonymisePerson(ctx context.Context, tx pgx.Tx, q *store.Queries, tenantID, employeeID uuid.UUID,
	actorID *uuid.UUID, placeholder, trigger string) (Anonymised, error) {
	var out Anonymised
	row, err := q.AnonymiseEmployee(ctx, store.AnonymiseEmployeeParams{
		Placeholder: placeholder, TenantID: tenantID, ID: employeeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The row is locked and was read archived and unmarked by the caller: no row here is a broken premise.
		return Anonymised{}, errors.New("the employee row changed under its own lock")
	}
	if err != nil {
		return Anonymised{}, fmt.Errorf("anonymise the employee row: %w", err)
	}
	out.Fields = employeeFieldsChanged(row)
	personal, err := q.AnonymiseEmployeePersonalDetails(ctx, store.AnonymiseEmployeePersonalDetailsParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No personal row: nothing to clear.
	case err != nil:
		return Anonymised{}, fmt.Errorf("anonymise the personal details: %w", err)
	default:
		out.Fields = append(out.Fields, personalFieldsChanged(personal)...)
	}
	if out.Bonds, err = cutOldBonds(ctx, q, tenantID, employeeID); err != nil {
		return Anonymised{}, err
	}
	// M16-51's app password and its links (Q13-S2 landed after S6 was cut): the password row keeps set_email and
	// every link row keeps link_email, so both go -- the link rows deleted, not revoked, unlike Unarchive's.
	passwords, err := q.DeleteEmployeePasswordForUnarchive(ctx, store.DeleteEmployeePasswordForUnarchiveParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Anonymised{}, fmt.Errorf("remove the app sign-in: %w", err)
	}
	links, err := q.DeleteStaffPasswordLinksForAnonymise(ctx, store.DeleteStaffPasswordLinksForAnonymiseParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Anonymised{}, fmt.Errorf("remove the app sign-in links: %w", err)
	}
	out.Bonds.StaffAppSignIns, out.Bonds.StaffAppLinks = int(passwords), int(links)
	// The trail shares the whole act's fate: if it cannot be written, nothing above happened.
	if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: tenantID,
		ActorID:  actorID,
		Action:   ActionEmployeeAnonymised,
		Target:   employeeID.String(),
		Detail: anonymiseDetail{
			Fields:          nonNilFields(out.Fields),
			SessionsRevoked: out.Bonds.Sessions, AppDevicesRevoked: out.Bonds.AppDevices,
			InvitesCancelled: out.Bonds.Invites, ActivationRequestsWithdrawn: out.Bonds.ActivationRequests,
			InviteRequestsRemoved: out.Bonds.InviteRequests,
			StaffPasswordsRemoved: out.Bonds.StaffAppSignIns, StaffPasswordLinksRemoved: out.Bonds.StaffAppLinks,
			Trigger: trigger,
		},
	}); err != nil {
		return Anonymised{}, err
	}
	return out, nil
}

// employeeFieldsChanged names the employee row's fields that held something before the step, in a fixed order.
func employeeFieldsChanged(r store.AnonymiseEmployeeRow) []string {
	var out []string
	for _, f := range []struct {
		name    string
		changed bool
	}{
		{"full_name", r.FullNameChanged}, {"first_name", r.FirstNameChanged}, {"last_name", r.LastNameChanged},
		{"email", r.EmailChanged}, {"employee_code", r.EmployeeCodeChanged}, {"role", r.RoleChanged},
		{"external_ref", r.ExternalRefChanged}, {"admin_user_id", r.AdminUserIDChanged},
	} {
		if f.changed {
			out = append(out, f.name)
		}
	}
	return out
}

// personalFieldsChanged names the personal row's fields that held something before the step, in a fixed order.
func personalFieldsChanged(r store.AnonymiseEmployeePersonalDetailsRow) []string {
	var out []string
	for _, f := range []struct {
		name    string
		changed bool
	}{
		{"nickname", r.NicknameChanged}, {"gender", r.GenderChanged}, {"birth_date", r.BirthDateChanged},
		{"nationality", r.NationalityChanged}, {"id_card_number", r.IDCardNumberChanged},
		{"passport_number", r.PassportNumberChanged}, {"address", r.AddressChanged},
		{"phone_primary", r.PhonePrimaryChanged}, {"phone_secondary", r.PhoneSecondaryChanged},
		{"greeting_language", r.GreetingLanguageChanged}, {"greetings_enabled", r.GreetingsEnabledChanged},
	} {
		if f.changed {
			out = append(out, f.name)
		}
	}
	return out
}

// nonNilFields keeps the trail's "fields" a JSON array, never null.
func nonNilFields(f []string) []string {
	if f == nil {
		return []string{}
	}
	return f
}

// AnonymiseCosts are the facts behind the confirmation page's two conditional sentences, for one person of one
// business. The name and the identifiers do not live only on the employee row, and the page says so only where it is
// true:
//   - AtPartnerSites: some record of the person is a holding tap at a partner's site -- the partner's site_punches
//     projection keeps the name, after the membership ends too (the person's own records, not today's membership);
//   - InFeed: some event of the person's in the business's own punch feed carries their reference or staff code --
//     written on every ok tap, connected or not, and a key made later can page it out;
//   - EverConnected: the business ever had a connected system (GetTenantEverConnected's closed set).
type AnonymiseCosts struct {
	AtPartnerSites bool
	InFeed         bool
	EverConnected  bool
}

// Connected is the connected-system sentence's condition: something about the person was, or can still be, sent out.
func (c AnonymiseCosts) Connected() bool { return c.EverConnected || c.InFeed }

// AnonymiseCosts reads the person's AnonymiseCosts in the business's own context, in one transaction. A failed read is
// an error, never "no cost" -- the page does not guess a cost away. A person the business does not have answers every
// fact false (the statements are EXISTS); the page's own card read answers "unknown" before this is asked.
func (s *Staff) AnonymiseCosts(ctx context.Context, tenantID, employeeID uuid.UUID) (AnonymiseCosts, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return AnonymiseCosts{}, ErrUnknownEmployee
	}
	var out AnonymiseCosts
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		person, err := q.GetPersonAnonymiseCosts(ctx, store.GetPersonAnonymiseCostsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return err
		}
		ever, err := q.GetTenantEverConnected(ctx, tenantID)
		if err != nil {
			return err
		}
		out = AnonymiseCosts{AtPartnerSites: person.AtPartnerSites, InFeed: person.InFeed, EverConnected: ever}
		return nil
	})
	if err != nil {
		return AnonymiseCosts{}, fmt.Errorf("tenant: anonymise costs: %w", err)
	}
	return out, nil
}
