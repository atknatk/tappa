package shifts

// templates.go -- A UNIT'S NAMED WEEKLY TEMPLATES (M17-15; docs/plan/m17-ik.md M17-15, HR-REF §2.10, PAGES §A.7.3,
// §A.7.4, §A.14/10; migration 00142, 00144's rest-label CHECK): save the unit's week as a template, list the unit's
// live templates, delete one. Applying one is bulk.go's.
//
// A TEMPLATE IS A FROZEN SNAPSHOT, AND THE DATABASE DOES NOT HOLD THAT (M17-12's security review, D5): tappa_app may
// INSERT a slot into any template of its business. This file holds it instead, each by a test:
//   - the slots are written only by SaveTemplate, in the transaction that writes the template (the one caller of
//     InsertShiftTemplateSlot -- TestTemplateSlots_HaveOneWriter);
//   - a deleted template is not applied and takes no slot (LockLiveShiftTemplate reads live templates alone, FOR
//     SHARE, so a deletion waits for an application in flight -- TestTemplateDB_ADeletedTemplateIsNotApplied);
//   - an apply_template entry names only its own unit's live template (InsertApplyTemplateEntry reads the unit from
//     the template in the statement -- TestTemplateDB_TheEntryNamesTheTemplatesUnit).
//
// WHAT A TEMPLATE KEEPS (M17-23's hand-over, item 8): the unit's live rows of the week -- every person's, a cover
// person's too -- and, of the unit's own day labels, only the two rest labels (weekly_off, day_off: 00144's
// shift_template_slots_off_code_is_a_rest_label). The other four labels are left out and COUNTED (LabelsSkipped) --
// only for the people in full view: a cover person's labels are not read, and the result says one fixed sentence
// (LabelsWithheld), never a count. A day with slices keeps its slices (bulk.go: the unit's slices come first).
//
// THE TRAIL: a save and a deletion are one audit_log row each (shift_template.saved / shift_template.deleted). The
// detail carries ids and the slot count, NEVER THE NAME (the manager's free text stays out of audit_log -- 00142).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Trail appends an audit row inside the write's own transaction (audit.Recorder.RecordTx). The consumer's interface.
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// WithTrail gives the templates their audit trail. Without it a save and a deletion are refused (ErrNoTrail).
func WithTrail(t Trail) Option {
	return func(s *Service) {
		if t != nil {
			s.trail = t
		}
	}
}

// The template audit actions.
const (
	ActionTemplateSaved   = "shift_template.saved"
	ActionTemplateDeleted = "shift_template.deleted"
)

// MaxTemplateName is the longest template name, in characters (00142's shift_templates_name_length; PAGES §A.7.3).
const MaxTemplateName = 120

// The constraint a duplicate live name breaks (00142's case-insensitive unique index).
const constraintTemplateName = "shift_templates_live_name_key"

// The template refusals.
var (
	// ErrTemplateName: the name is empty after trimming, longer than MaxTemplateName characters, or carries a control
	// character. 400.
	ErrTemplateName = errors.New("shifts: not a template name")
	// ErrTemplateNameTaken: the unit has a live template of that name, whatever the case. 409.
	ErrTemplateNameTaken = errors.New("shifts: the unit has a template of that name")
	// ErrNoTrail: the service has no audit trail (WithTrail): a template's save and deletion, and a /v1 plan write
	// (ReplaceDaysByRefTx, M17-44b choice 11), are refused. 503; nothing is written.
	ErrNoTrail = errors.New("shifts: templates are not available")
)

// ParseTemplateName is a name's boundary: trimmed, 1-MaxTemplateName characters, no control character. The error never
// echoes the input.
func ParseTemplateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxTemplateName {
		return "", ErrTemplateName
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", ErrTemplateName
	}
	return name, nil
}

// SaveTemplate is one save: the unit's week as a named template.
type SaveTemplate struct {
	Unit
	Source workweek.Week
	Name   string
}

// TemplateSaved is what a save wrote.
type TemplateSaved struct {
	ID uuid.UUID
	// Worked and Labels are the template's worked and label slots.
	Worked, Labels int
	// LabelsSkipped counts the day labels of people in full view that a template does not keep (annual, unpaid, sick,
	// maternity).
	LabelsSkipped int
	// LabelsWithheld: a person of the week is not in full view; their labels were not read (one fixed sentence).
	LabelsWithheld bool
}

// templateDetail is the audit row's detail: ids and counts, never the name.
type templateDetail struct {
	TemplateID   string `json:"template_id"`
	LocationID   string `json:"location_id"`
	DepartmentID string `json:"department_id,omitempty"`
	Slots        int    `json:"slots,omitempty"`
}

func detailOf(id uuid.UUID, u Unit, slots int) templateDetail {
	d := templateDetail{TemplateID: id.String(), LocationID: u.LocationID.String(), Slots: slots}
	if u.DepartmentID != nil {
		d.DepartmentID = u.DepartmentID.String()
	}
	return d
}

// SaveTemplate saves cmd.Source of cmd.Unit as the template cmd.Name: the unit in scope (ActShiftPlan; out of scope =
// no such unit), the week read as a copy reads it (weekSource), the slots written in this transaction and one audit
// row. A locked source week may be saved (HR-REF §2.5); a week with nothing to keep is ErrEmptySource (a template of
// no slot applies nothing -- the card's choice).
func (s *Service) SaveTemplate(ctx context.Context, actor Actor, cmd SaveTemplate) (TemplateSaved, error) {
	if actor == nil {
		return TemplateSaved{}, adminauth.ErrNoActor
	}
	name, err := ParseTemplateName(cmd.Name)
	if err != nil {
		return TemplateSaved{}, err
	}
	if cmd.LocationID == uuid.Nil || (cmd.DepartmentID != nil && *cmd.DepartmentID == uuid.Nil) || !cmd.Source.Monday().Valid() {
		return TemplateSaved{}, ErrInvalid
	}
	if s.trail == nil {
		return TemplateSaved{}, ErrNoTrail
	}
	tenantID, actorID := actor.TenantID(), actor.AdminUserID()
	if tenantID == uuid.Nil || actorID == uuid.Nil {
		return TemplateSaved{}, adminauth.ErrNoActor
	}
	var out TemplateSaved
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = TemplateSaved{}
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("shifts: mark the actor: %w", err)
		}
		q := store.New(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("shifts: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		if err := mayPlanUnit(ctx, q, tenantID, who, cmd.Unit); err != nil {
			return err
		}
		src, err := s.weekSource(ctx, tx, tenantID, who, cmd.Unit, cmd.Source, []workweek.Date{cmd.Source.Monday()})
		if err != nil {
			return err
		}
		out.LabelsWithheld = src.withheld
		var slots []store.InsertShiftTemplateSlotParams
		for _, id := range src.people() {
			for i, d := range src.days[id] {
				switch {
				case len(d.slices) > 0:
					for _, sl := range d.slices {
						slots = append(slots, store.InsertShiftTemplateSlotParams{EmployeeID: id, DayOffset: int16(i),
							StartTime: pgClock(sl.Start), EndTime: pgClock(sl.End)})
						out.Worked++
					}
				case d.label == LabelWeeklyOff || d.label == LabelDayOff:
					code := string(d.label)
					slots = append(slots, store.InsertShiftTemplateSlotParams{EmployeeID: id, DayOffset: int16(i), OffCode: &code})
					out.Labels++
				case d.label != "":
					out.LabelsSkipped++
				}
			}
		}
		if len(slots) == 0 {
			return ErrEmptySource
		}
		id, err := q.InsertShiftTemplate(ctx, store.InsertShiftTemplateParams{
			TenantID: tenantID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID, Name: name,
			SourceMonday: pgDay(cmd.Source.Monday()), CreatedBy: actorID,
		})
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == constraintTemplateName {
				return ErrTemplateNameTaken
			}
			return fmt.Errorf("shifts: write the template: %w", err)
		}
		for _, sl := range slots {
			sl.TenantID, sl.TemplateID = tenantID, id
			if err := q.InsertShiftTemplateSlot(ctx, sl); err != nil {
				return fmt.Errorf("shifts: write a template slot: %w", err)
			}
		}
		if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &actorID, Action: ActionTemplateSaved, Target: id.String(),
			Detail: detailOf(id, cmd.Unit, len(slots)),
		}); err != nil {
			return fmt.Errorf("shifts: write the trail: %w", err)
		}
		out.ID = id
		return nil
	})
	if err != nil {
		return TemplateSaved{}, err
	}
	return out, nil
}

// Template is one live template as the list shows it (PAGES §A.14/10): its name, the week it came from and its worked
// and label slots.
type Template struct {
	ID             uuid.UUID
	Name           string
	Source         workweek.Week
	Worked, Labels int
}

// Templates is the unit's live templates, by name. The caller has allowed the unit (the Shifts page asks ActShiftPlan
// of its venue before it draws the list); a unit outside view is refused here too, as the grid refuses it.
func (s *Service) Templates(ctx context.Context, tenantID uuid.UUID, view permission.View, u Unit) ([]Template, error) {
	if tenantID == uuid.Nil || u.LocationID == uuid.Nil || !view.Shows(u.LocationID) {
		return nil, ErrInvalid
	}
	var out []Template
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListLiveShiftTemplates(ctx, store.ListLiveShiftTemplatesParams{
			TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID,
		})
		if err != nil {
			return err
		}
		out = make([]Template, 0, len(rows))
		for _, r := range rows {
			out = append(out, Template{ID: r.ID, Name: r.Name, Source: workweek.WeekOf(dateOf(r.SourceMonday)),
				Worked: int(r.WorkedSlots), Labels: int(r.LabelSlots)})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the templates: %w", err)
	}
	return out, nil
}

// DeleteTemplate soft-deletes a live template of a unit the actor may plan: one UPDATE of deleted_by (the database
// stamps deleted_at) and one audit row. A template that does not exist, is deleted already or whose unit is out of
// scope is one answer (ErrUnknownTemplate). A deleted template's name is free again (the unique index is on live
// templates).
func (s *Service) DeleteTemplate(ctx context.Context, actor Actor, id uuid.UUID) error {
	if actor == nil {
		return adminauth.ErrNoActor
	}
	if id == uuid.Nil {
		return ErrInvalid
	}
	if s.trail == nil {
		return ErrNoTrail
	}
	tenantID, actorID := actor.TenantID(), actor.AdminUserID()
	if tenantID == uuid.Nil || actorID == uuid.Nil {
		return adminauth.ErrNoActor
	}
	return s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("shifts: mark the actor: %w", err)
		}
		q := store.New(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("shifts: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		t, err := q.GetLiveShiftTemplate(ctx, store.GetLiveShiftTemplateParams{TenantID: tenantID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownTemplate
		}
		if err != nil {
			return fmt.Errorf("shifts: read the template: %w", err)
		}
		u := Unit{LocationID: t.LocationID, DepartmentID: t.DepartmentID}
		if err := mayPlanUnit(ctx, q, tenantID, who, u); err != nil {
			if errors.Is(err, ErrUnknownUnit) {
				return ErrUnknownTemplate
			}
			return err
		}
		if _, err := q.DeleteShiftTemplate(ctx, store.DeleteShiftTemplateParams{DeletedBy: &actorID, TenantID: tenantID, ID: id}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnknownTemplate
			}
			return fmt.Errorf("shifts: delete the template: %w", err)
		}
		if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &actorID, Action: ActionTemplateDeleted, Target: id.String(), Detail: detailOf(id, u, 0),
		}); err != nil {
			return fmt.Errorf("shifts: write the trail: %w", err)
		}
		return nil
	})
}
