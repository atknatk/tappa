package tenant

// managerlink.go -- M17-51 (ADR 0037 §4, §6, §10 T148-4): the link between a panel login and the employee row of the
// same person (employees.admin_user_id, 00129), as the owner's link screen reads and writes it.
//
// 🔴 THE LINK HAS TWO WRITERS AND THIS FILE CALLS ONE OF THEM. SetEmployeeManagerLink (db/queries/managerlinks.sql) is
// the owner's statement; the other is the carry inside CreateEmployee (Staff.Add, ADR 0037 §6). A third statement only
// clears it, on an archived row: AnonymiseEmployee (anonymise.go, Q13 S6). internal/db
// TestManagerLink_TheTwoWritersAreTheOnlyOnes pins the three; 00135 refuses a change of the value whose transaction names
// no owner who can sign in; 00132 writes the database's trail row (actor_id NULL) for every change, and Link and Unlink below
// writes the actor's row beside it ("Aktörlü satırı uygulama ayrıca yazar", ADR 0037 §4).
//
// 🔴 THE ORDER INSIDE THE WRITE IS THE LOCK ORDER. The verified actor is marked FIRST (the 00135 arm reads it; the
// own-card belt of 00132 too). Then the employee row is locked (FOR NO KEY UPDATE), and only then is anything about
// admin_users read -- by plain reads, never FOR SHARE or FOR UPDATE: 00133/00134's decision triggers lock the person's
// row FOR SHARE and then the owners' rows, and Memberships.Change locks the owners' rows first (ADR 0052's M17-50
// note (c)). A writer that took an owner lock and then wrote employees would close the cycle; this one takes none.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// The link's audit actions. The database writes employee.manager_link_changed itself (00132, no actor); these are
// the owner's rows beside it, and the refusals the panel's remedies write (ADR 0037 §6).
const (
	ActionManagerLinkSet     = "employee.manager_link_set"
	ActionManagerLinkCleared = "employee.manager_link_cleared"
	// ActionOwnRowDeactivationRefused: a linked manager pressed Deactivate on their own linked row (ADR 0037 §6).
	ActionOwnRowDeactivationRefused = "employee.own_row_deactivation_refused"
	// ActionAdministratorAddressRefused: a manager tried to add a row with the address of a login of this business
	// (ADR 0037 §6).
	ActionAdministratorAddressRefused = "employee.add_administrator_address_refused"
)

var (
	// ErrLinkNotPermitted: the actor is not an owner of this business who can sign in. The screen is owner-only, so
	// this is the belt behind the handler's gate (and the arm of 00135 behind this one).
	ErrLinkNotPermitted = errors.New("tenant: only an owner can link a login to an employee row")
	// ErrUnknownMember: no ACTIVE panel login with that id in this business. A disabled login is not a link target
	// (round 1 of the M17-51 audit: a disabled decoy was accepted).
	ErrUnknownMember = errors.New("tenant: no such active panel login in this business")
	// ErrRowAlreadyLinked: the row is linked to another login. Replacing a link is an unlink -- which widens and is
	// stopped during a suspension (ADR 0025's M17-51 note) -- and then a link; the link press never moves a link
	// itself, so the suspension-open route cannot be used to unlink.
	ErrRowAlreadyLinked = errors.New("tenant: the employee row is linked to another login; unlink it first")
	// ErrLinkUnchanged: the row is already linked to that login (or already unlinked). Nothing was written.
	ErrLinkUnchanged = errors.New("tenant: the link is already that")
	// ErrOwnLinkedRow: a manager pressed Deactivate, Unarchive or Move on the employee row linked to their own login
	// (ADR 0037 §6: a manager cannot deactivate their own linked row; an owner can. M17-07 and the M17 Phase A audit
	// extend the same self-decision rule to bringing it back and to moving it -- a move changes their own business
	// day, the shift their lateness is measured against and their dated home unit).
	ErrOwnLinkedRow = errors.New("tenant: a manager cannot deactivate, bring back or move their own linked employee row")
	// ErrEmailIsAnAdministrators: a manager tried to add a row with the address of a panel login of this business
	// (ADR 0037 §6; the API refuses the same at 422 -- ErrEmployeeEmailIsAdministrators). An owner may.
	ErrEmailIsAnAdministrators = errors.New("tenant: that address belongs to a panel login of this business")
	// ErrBornLinkRefused: 00135's born arm refused the add's carried link -- the database's carry disagreed with
	// CreateEmployee's and the actor is no owner. The two follow one rule (round 2 pins it by behaviour), but in READ
	// COMMITTED the trigger's SELECT takes a fresh snapshot: an owner deactivating, unlinking or relinking a row of
	// the same address between the statement's start and the trigger's read makes them disagree (round 3). The add is
	// then refused with a sentence, not a 500, and the manager tries again.
	ErrBornLinkRefused = errors.New("tenant: the address carries a manager link only the owner can renew")
)

// linkArm is 00135's constraint name: the database refused a change of the link whose transaction names no owner
// who can sign in.
const linkArm = "manager_link_needs_an_owner"

// LinkMember is a panel login as the link screen shows it.
type LinkMember struct {
	ID     uuid.UUID
	Name   string
	Email  string
	Role   string
	Status string
}

// LinkRow is an employee row as the link screen shows it.
type LinkRow struct {
	ID       uuid.UUID
	Name     string
	Email    string
	Status   string
	LinkedTo *uuid.UUID
	// SameAddress: the row's address is the login's own (a suggestion; ADR 0037 §3 -- never an automatic link).
	SameAddress bool
}

// LinkPreview is the confirmation screen's whole reading (ADR 0037 §4): both sides' name and address, how many
// times the login has decided a record of the row, the rows already linked to the login, and the login the row is
// linked to now.
type LinkPreview struct {
	Member LinkMember
	Row    LinkRow
	// SelfDecisions is how many flagged records and claims of the row the login has decided -- what the link would
	// have refused.
	SelfDecisions int
	// AlsoLinked are the other rows that are not deactivated and are linked to the same login (the warning).
	AlsoLinked []LinkRow
	// Replaces is the login the row is linked to now, when it is another one: the screen offers no link, only the
	// unlink (ErrRowAlreadyLinked).
	Replaces *LinkMember
}

// AwaitingAnotherDecider is the band's count (ADR 0037 §4: "N kaydı siz karar vermelisiniz").
type AwaitingAnotherDecider struct {
	Records int
	Claims  int
}

// LinkCommand is the owner's link press: link Row to Member. It never unlinks -- a uuid.Nil member is
// ErrUnknownMember (round 2 of the M17-51 audit: the suspension-open route unlinked through a nil member).
type LinkCommand struct {
	TenantID uuid.UUID
	// ActorID and Actor are the verified panel session's (adminauth.Actor); never the request's.
	ActorID uuid.UUID
	Actor   CardActor
	RowID   uuid.UUID
	// MemberID is the login to link; it must be an active membership of this business.
	MemberID uuid.UUID
}

// UnlinkCommand is the owner's unlink press: it carries no member, so the link route cannot reach it.
type UnlinkCommand struct {
	TenantID uuid.UUID
	ActorID  uuid.UUID
	Actor    CardActor
	RowID    uuid.UUID
}

// linkDetail is the actor's trail row. Ids and a count only (§7, ADR 0052 K6): no name, no address.
type linkDetail struct {
	EmployeeID    string `json:"employee_id"`
	From          string `json:"from"`
	To            string `json:"to"`
	SelfDecisions int    `json:"self_decisions"`
}

func memberOf(r store.GetLinkMemberRow) LinkMember {
	m := LinkMember{ID: r.ID, Name: r.FullName, Role: r.Role, Status: r.Status}
	if r.Email != nil {
		m.Email = *r.Email
	}
	return m
}

// LinksByMember returns, per login, the employee rows linked to it that are NOT deactivated (ADR 0037 §10 T148-4:
// the Managers page's "not linked" is computed over the active row -- a login linked only to a deactivated row is
// not linked).
func (s *Staff) LinksByMember(ctx context.Context, tenantID uuid.UUID) (map[uuid.UUID][]LinkRow, error) {
	out := map[uuid.UUID][]LinkRow{}
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListLinkedEmployees(ctx, tenantID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.AdminUserID == nil || r.Status == "deactivated" {
				continue
			}
			out[*r.AdminUserID] = append(out[*r.AdminUserID], LinkRow{ID: r.ID, Name: r.FullName, Status: r.Status, LinkedTo: r.AdminUserID})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: links by member: %w", err)
	}
	return out, nil
}

// activeMember reads a login of this business that can be a link's target: an active membership, else
// ErrUnknownMember.
func activeMember(ctx context.Context, q *store.Queries, tenantID, memberID uuid.UUID) (store.GetLinkMemberRow, error) {
	m, err := q.GetLinkMember(ctx, store.GetLinkMemberParams{TenantID: tenantID, ID: memberID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Status != "active") {
		return store.GetLinkMemberRow{}, ErrUnknownMember
	}
	return m, err
}

// LinkCandidates returns the login and the rows the owner may pick for it: every row that is not deactivated.
func (s *Staff) LinkCandidates(ctx context.Context, tenantID, memberID uuid.UUID) (LinkMember, []LinkRow, error) {
	var member LinkMember
	var out []LinkRow
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		m, err := activeMember(ctx, q, tenantID, memberID)
		if err != nil {
			return err
		}
		member = memberOf(m)
		rows, err := q.ListLinkCandidates(ctx, store.ListLinkCandidatesParams{TenantID: tenantID, MemberEmail: m.Email})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, LinkRow{ID: r.ID, Name: r.FullName, Email: deref(r.Email), LinkedTo: r.AdminUserID, SameAddress: r.SameAddress})
		}
		return nil
	})
	if err != nil {
		return LinkMember{}, nil, wrap("link candidates", err)
	}
	return member, out, nil
}

// PreviewLink reads the confirmation screen (ADR 0037 §4). It writes nothing.
func (s *Staff) PreviewLink(ctx context.Context, tenantID, memberID, rowID uuid.UUID) (LinkPreview, error) {
	var p LinkPreview
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		m, err := activeMember(ctx, q, tenantID, memberID)
		if err != nil {
			return err
		}
		p.Member = memberOf(m)
		rows, err := q.ListLinkCandidates(ctx, store.ListLinkCandidatesParams{TenantID: tenantID, MemberEmail: m.Email})
		if err != nil {
			return err
		}
		found := false
		for _, r := range rows {
			row := LinkRow{ID: r.ID, Name: r.FullName, Email: deref(r.Email), LinkedTo: r.AdminUserID, SameAddress: r.SameAddress}
			switch {
			case r.ID == rowID:
				p.Row, found = row, true
			case r.AdminUserID != nil && *r.AdminUserID == memberID:
				p.AlsoLinked = append(p.AlsoLinked, row)
			}
		}
		if !found {
			// A deactivated row is not a candidate: the screen offers none, and a typed id gets the same answer as
			// one of another business.
			return ErrUnknownEmployee
		}
		if p.Row.LinkedTo != nil && *p.Row.LinkedTo != memberID {
			o, err := q.GetLinkMember(ctx, store.GetLinkMemberParams{TenantID: tenantID, ID: *p.Row.LinkedTo})
			if err != nil {
				return fmt.Errorf("the row's current login: %w", err)
			}
			cur := memberOf(o)
			p.Replaces = &cur
		}
		n, err := q.CountSelfDecisions(ctx, store.CountSelfDecisionsParams{TenantID: tenantID, AdminUserID: memberID, EmployeeID: rowID})
		if err != nil {
			return err
		}
		p.SelfDecisions = int(n)
		return nil
	})
	if err != nil {
		return LinkPreview{}, wrap("preview link", err)
	}
	return p, nil
}

// Link links an UNLINKED row to an active login and writes the actor's trail row, in one transaction. It never
// writes NULL: a uuid.Nil member is ErrUnknownMember before anything is read. The actor must be an owner of this
// business who can sign in (ErrLinkNotPermitted); the database refuses anybody else too (00135).
func (s *Staff) Link(ctx context.Context, c LinkCommand) error {
	if c.MemberID == uuid.Nil {
		return ErrUnknownMember
	}
	to := c.MemberID
	return s.writeLink(ctx, UnlinkCommand{TenantID: c.TenantID, ActorID: c.ActorID, Actor: c.Actor, RowID: c.RowID}, &to)
}

// Unlink clears the row's link and writes the actor's trail row, in one transaction (the same owner rule as Link).
// Unlinking widens a manager's own decisions: the panel mounts it behind the suspension (ADR 0025's M17-51 note).
func (s *Staff) Unlink(ctx context.Context, c UnlinkCommand) error {
	return s.writeLink(ctx, c, nil)
}

// writeLink is Link (to set) and Unlink (to nil): only those two choose to.
func (s *Staff) writeLink(ctx context.Context, c UnlinkCommand, to *uuid.UUID) error {
	if err := requireActor(c.TenantID, c.ActorID); err != nil {
		return err
	}
	if err := unitActor(c.Actor, c.TenantID, c.ActorID); err != nil {
		return err
	}
	if c.RowID == uuid.Nil {
		return ErrUnknownEmployee
	}
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		// THE ACTOR FIRST (00135 and 00132 read it).
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		if s.afterLinkMarked != nil {
			s.afterLinkMarked(ctx)
		}
		q := store.New(tx)
		// THE EMPLOYEE ROW SECOND, locked -- before any read of admin_users (the lock order above).
		row, err := q.LockEmployeeForLink(ctx, store.LockEmployeeForLinkParams{TenantID: c.TenantID, ID: c.RowID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownEmployee
		}
		if err != nil {
			return fmt.Errorf("lock the row: %w", err)
		}
		// Plain reads from here: no owner row is locked.
		actor, err := q.GetLinkMember(ctx, store.GetLinkMemberParams{TenantID: c.TenantID, ID: c.ActorID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLinkNotPermitted
		}
		if err != nil {
			return fmt.Errorf("read the actor: %w", err)
		}
		if actor.Role != "owner" || actor.Status != "active" {
			return ErrLinkNotPermitted
		}
		if to != nil {
			if row.Status == "deactivated" {
				// Linking a deactivated row protects nothing -- the carry reads the link a deactivated row KEPT, and
				// the screen offers no such row.
				return ErrAlreadyDeactivated
			}
			if _, err := activeMember(ctx, q, c.TenantID, *to); err != nil {
				if errors.Is(err, ErrUnknownMember) {
					return err
				}
				return fmt.Errorf("read the login: %w", err)
			}
		}
		if sameLink(row.AdminUserID, to) {
			return ErrLinkUnchanged
		}
		if to != nil && row.AdminUserID != nil {
			// A link press never moves a link: unlink first (ErrRowAlreadyLinked).
			return ErrRowAlreadyLinked
		}
		n := 0
		if to != nil {
			got, err := q.CountSelfDecisions(ctx, store.CountSelfDecisionsParams{TenantID: c.TenantID, AdminUserID: *to, EmployeeID: c.RowID})
			if err != nil {
				return fmt.Errorf("count the login's decisions: %w", err)
			}
			n = int(got)
		}
		if _, err := q.SetEmployeeManagerLink(ctx, store.SetEmployeeManagerLinkParams{TenantID: c.TenantID, ID: c.RowID, AdminUserID: to}); err != nil {
			if isLinkArm(err) {
				// The arm refused what the read above admitted: the owner was disabled or refused the row in between.
				return ErrLinkNotPermitted
			}
			if isForeignKeyViolation(err) {
				return ErrUnknownMember
			}
			return fmt.Errorf("set the link: %w", err)
		}
		action := ActionManagerLinkSet
		if to == nil {
			action = ActionManagerLinkCleared
		}
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: c.TenantID,
			ActorID:  &c.ActorID,
			Action:   action,
			Target:   c.RowID.String(),
			Detail:   linkDetail{EmployeeID: c.RowID.String(), From: idText(row.AdminUserID), To: idText(to), SelfDecisions: n},
		})
		return err
	})
	if err != nil {
		return linkWrap(err)
	}
	s.log.Info("manager link changed", "employee_id", c.RowID, "actor_id", c.ActorID, "linked", to != nil)
	return nil
}

// AwaitingAnotherDecider counts the band (ADR 0037 §4): pending flagged records and claims whose person is linked to
// a manager login other than the reader -- that manager may not decide them, so somebody else must.
func (s *Staff) AwaitingAnotherDecider(ctx context.Context, tenantID, readerID uuid.UUID) (AwaitingAnotherDecider, error) {
	var out AwaitingAnotherDecider
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		r, err := store.New(tx).CountAwaitingAnotherDecider(ctx, store.CountAwaitingAnotherDeciderParams{TenantID: tenantID, ReaderID: readerID})
		if err != nil {
			return err
		}
		out = AwaitingAnotherDecider{Records: int(r.Records), Claims: int(r.Claims)}
		return nil
	})
	if err != nil {
		return AwaitingAnotherDecider{}, fmt.Errorf("tenant: awaiting another decider: %w", err)
	}
	return out, nil
}

func sameLink(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func isLinkArm(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == linkArm
}

func linkWrap(err error) error {
	switch {
	case errors.Is(err, ErrLinkNotPermitted), errors.Is(err, ErrUnknownMember), errors.Is(err, ErrLinkUnchanged),
		errors.Is(err, ErrRowAlreadyLinked),
		errors.Is(err, ErrUnknownEmployee), errors.Is(err, ErrAlreadyDeactivated), errors.Is(err, ErrNoCardActor):
		return err
	}
	return fmt.Errorf("tenant: set link: %w", err)
}

// refuseAdministratorAddress refuses a non-owner's add with the address of a panel login of this business (ADR 0037
// §6). No such login: nil, without reading the actor.
func refuseAdministratorAddress(ctx context.Context, q *store.Queries, tenantID, actorID uuid.UUID, email string) error {
	admin, err := q.IsAdministratorAddress(ctx, store.IsAdministratorAddressParams{TenantID: tenantID, Email: email})
	if err != nil {
		return fmt.Errorf("administrator address: %w", err)
	}
	if !admin {
		return nil
	}
	m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{TenantID: tenantID, AdminUserID: actorID, EmployeeID: uuid.Nil})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the actor's role: %w", err)
	}
	if err == nil && m.Role == "owner" && m.Status == "active" {
		return nil
	}
	return ErrEmailIsAnAdministrators
}

// refuseOwnLinkedRow refuses a non-owner's deactivation, unarchive or move of the row linked to their own login (ADR
// 0037 §6). The row is locked FOR NO KEY UPDATE first (the lock the write takes anyway); a row of no login, or another
// login's, is nil without reading the actor. No row: nil -- the caller's own read answers ErrUnknownEmployee.
func refuseOwnLinkedRow(ctx context.Context, q *store.Queries, tenantID, actorID, employeeID uuid.UUID) error {
	row, err := q.LockEmployeeForLink(ctx, store.LockEmployeeForLinkParams{TenantID: tenantID, ID: employeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock the row: %w", err)
	}
	if row.AdminUserID == nil || *row.AdminUserID != actorID {
		return nil
	}
	m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{TenantID: tenantID, AdminUserID: actorID, EmployeeID: employeeID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the actor's role: %w", err)
	}
	if err == nil && m.Role == "owner" && m.Status == "active" {
		return nil
	}
	return ErrOwnLinkedRow
}

// InviteDraft reads the name and the address of an employee row for "Invite as manager" (ADR 0037 §10 T148-4): the
// panel's link carries the row's id only. A deactivated row is ErrUnknownEmployee -- nobody is invited from it.
func (s *Staff) InviteDraft(ctx context.Context, tenantID, employeeID uuid.UUID) (LinkRow, error) {
	var out LinkRow
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		r, err := store.New(tx).GetLinkRow(ctx, store.GetLinkRowParams{TenantID: tenantID, ID: employeeID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.Status == statusDeactivated) {
			return ErrUnknownEmployee
		}
		if err != nil {
			return err
		}
		out = LinkRow{ID: r.ID, Name: r.FullName, Email: deref(r.Email), Status: r.Status, LinkedTo: r.AdminUserID}
		return nil
	})
	if err != nil {
		return LinkRow{}, wrap("invite draft", err)
	}
	return out, nil
}
