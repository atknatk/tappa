package leave

// holidays.go -- THE BUSINESS'S PUBLIC HOLIDAYS (M17-24 choices 2, 3 and 7; docs/plan/m17-ik.md M17-24; migration
// 00144's public_holidays): add, edit, remove and "Seed Malta holidays for YYYY". Head office alone (settings.go's
// settingsWriter). The statements are db/queries/hrsettings.sql.
//
// A HOLIDAY IS A DATE (HR-REF §3.4/17): holiday_date is a `date` and is read as workweek.Date (dateOf, UTC midnight of
// the pgtype.Date) -- never through a timestamptz, which could move it a day in Malta.
//
// A HOLIDAY KEEPS ITS DAY (M17-20 choice 10): an edit changes name, kind and paid; to move a holiday, remove it and add
// it again. The edit's command has no date, the statement names none, tappa_app has no UPDATE on the column and 00144's
// public_holidays_keep_their_day refuses one -- four layers, the last for every role.
//
// ONE LIVE HOLIDAY A DAY: the partial unique index decides (ON CONFLICT ... WHERE deleted_at IS NULL); an add on a day
// that already has one is ErrHolidayTaken (409). Seeding is idempotent on the same index: a day already live keeps its
// row as it is, and a removed holiday comes back (the card's named behaviour).
//
// THE TRAIL (choice 7): the holiday's id is the target; the detail carries its DATE and the changed fields' names --
// never the holiday's name (the precedent that a detail carries no name) and never a value.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// The holidays' refusals; none echoes the input.
var (
	// ErrHolidayTaken: the day already has a live holiday. 409.
	ErrHolidayTaken = errors.New("leave: the day already has a public holiday")
	// ErrUnknownHoliday: no live holiday of this business by that id (unknown, another business's or removed). 404.
	ErrUnknownHoliday = errors.New("leave: no such public holiday")
)

// maxHolidayName is 00144's public_holidays_name_length.
const maxHolidayName = 100

// Holiday is one live public holiday of the business.
type Holiday struct {
	ID   uuid.UUID
	Date workweek.Date
	Name string
	Kind leaverules.HolidayKind
	Paid bool
}

// HolidayKinds is the closed set of kinds (00144's public_holidays_kind_known), in the screen's order. For display
// alone; no rule reads it.
func HolidayKinds() []leaverules.HolidayKind {
	return []leaverules.HolidayKind{leaverules.HolidayPublic, leaverules.HolidayNational, leaverules.HolidayReligious, leaverules.HolidayInLieu}
}

func validKind(k leaverules.HolidayKind) bool {
	for _, c := range HolidayKinds() {
		if c == k {
			return true
		}
	}
	return false
}

// holidayName is a name at the boundary: trimmed, valid UTF-8 with no control character, 1-100 characters (00144's
// length and trim CHECKs count characters, as utf8.RuneCountInString does).
func holidayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return "", ErrInvalid
	}
	n := utf8.RuneCountInString(s)
	if n < 1 || n > maxHolidayName {
		return "", ErrInvalid
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", ErrInvalid
		}
	}
	return s, nil
}

// inHolidayYears reports whether d is in the years the screen offers (2000-2100, MaltaHolidays' bounds).
func inHolidayYears(d workweek.Date) bool {
	return d.Valid() && d.Year >= leaverules.FirstHolidayYear && d.Year <= leaverules.LastHolidayYear
}

// HolidayCmd is a new holiday.
type HolidayCmd struct {
	Date workweek.Date
	Name string
	Kind leaverules.HolidayKind
	Paid bool
}

func (c HolidayCmd) check() error {
	if !inHolidayYears(c.Date) || !validKind(c.Kind) {
		return ErrInvalid
	}
	if _, err := holidayName(c.Name); err != nil {
		return err
	}
	return nil
}

// ParseHoliday is the add form at the boundary: an ISO day in 2000-2100, a name, a kind of the closed four, paid.
func ParseHoliday(date, name, kind string, paid bool) (HolidayCmd, error) {
	d, err := workweek.ParseDate(strings.TrimSpace(date))
	if err != nil {
		return HolidayCmd{}, ErrInvalid
	}
	c := HolidayCmd{Date: d, Kind: leaverules.HolidayKind(strings.TrimSpace(kind)), Paid: paid}
	if c.Name, err = holidayName(name); err != nil {
		return HolidayCmd{}, err
	}
	if err := c.check(); err != nil {
		return HolidayCmd{}, err
	}
	return c, nil
}

// HolidayEdit is a holiday's change: name, kind and paid. It has no date (M17-20 choice 10).
type HolidayEdit struct {
	ID   uuid.UUID
	Name string
	Kind leaverules.HolidayKind
	Paid bool
}

func (c HolidayEdit) check() error {
	if c.ID == uuid.Nil || !validKind(c.Kind) {
		return ErrInvalid
	}
	if _, err := holidayName(c.Name); err != nil {
		return err
	}
	return nil
}

// ParseHolidayEdit is the edit form at the boundary.
func ParseHolidayEdit(id, name, kind string, paid bool) (HolidayEdit, error) {
	hid, err := ParseID(id)
	if err != nil {
		return HolidayEdit{}, err
	}
	c := HolidayEdit{ID: hid, Kind: leaverules.HolidayKind(strings.TrimSpace(kind)), Paid: paid}
	if c.Name, err = holidayName(name); err != nil {
		return HolidayEdit{}, err
	}
	if err := c.check(); err != nil {
		return HolidayEdit{}, err
	}
	return c, nil
}

// ParseHolidayYear is a year at the boundary: four digits in 2000-2100 (choice 2: outside it, 400).
func ParseHolidayYear(s string) (int, error) {
	s = strings.TrimSpace(s)
	if len(s) != 4 {
		return 0, ErrInvalid
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < leaverules.FirstHolidayYear || y > leaverules.LastHolidayYear {
		return 0, ErrInvalid
	}
	return y, nil
}

// holidayRefusal maps 00144's refusals of a holiday row by CONSTRAINT NAME (never the error's Detail, which holds the
// failing row) to this file's sentinels: the length and trim CHECKs to ErrInvalid (a name Go's trim kept that
// PostgreSQL's [[:space:]] does not), the live day to ErrHolidayTaken.
func holidayRefusal(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.ConstraintName {
	case "public_holidays_name_length", "public_holidays_name_trimmed", "public_holidays_kind_known", "public_holidays_date_finite":
		return ErrInvalid
	case "public_holidays_live_date_key":
		return ErrHolidayTaken
	}
	return err
}

// yearHolidays reads the business's live holidays of year, in date order.
func yearHolidays(ctx context.Context, q *store.Queries, tenantID uuid.UUID, year int) ([]Holiday, error) {
	from := workweek.Date{Year: year, Month: 1, Day: 1}
	rows, err := q.ListPublicHolidays(ctx, store.ListPublicHolidaysParams{
		TenantID: tenantID, FromDay: pgDay(from), ThroughDay: pgDay(workweek.Date{Year: year, Month: 12, Day: 31}),
	})
	if err != nil {
		return nil, fmt.Errorf("leave: read the public holidays: %w", err)
	}
	out := make([]Holiday, 0, len(rows))
	for _, r := range rows {
		out = append(out, Holiday{ID: r.ID, Date: dateOf(r.HolidayDate), Name: r.Name, Kind: leaverules.HolidayKind(r.Kind), Paid: r.Paid})
	}
	return out, nil
}

// AddHoliday writes one holiday (choice 3). A day with a live holiday already is ErrHolidayTaken.
func (s *Service) AddHoliday(ctx context.Context, actor Actor, cmd HolidayCmd) (uuid.UUID, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return uuid.Nil, err
	}
	if err := cmd.check(); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		id = uuid.Nil
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		id, err = q.InsertPublicHoliday(ctx, store.InsertPublicHolidayParams{
			TenantID: tenantID, HolidayDate: pgDay(cmd.Date), Name: cmd.Name, Kind: string(cmd.Kind), Paid: cmd.Paid,
			CreatedBy: actorID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrHolidayTaken
		}
		if err != nil {
			return fmt.Errorf("leave: write the public holiday: %w", holidayRefusal(err))
		}
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionHolidayAdded, id.String(), settingsTrail{Date: cmd.Date.String()})
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// ChangeHoliday writes a holiday's name, kind and paid (choice 3) and returns the changed fields' names; ErrUnchanged
// when nothing differs (nothing written), ErrUnknownHoliday when there is no live holiday by that id.
func (s *Service) ChangeHoliday(ctx context.Context, actor Actor, cmd HolidayEdit) ([]string, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return nil, err
	}
	if err := cmd.check(); err != nil {
		return nil, err
	}
	var changed []string
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		changed = nil
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		row, err := q.LockPublicHoliday(ctx, store.LockPublicHolidayParams{TenantID: tenantID, ID: cmd.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownHoliday
		}
		if err != nil {
			return fmt.Errorf("leave: lock the public holiday: %w", err)
		}
		if row.Name != cmd.Name {
			changed = append(changed, fieldName)
		}
		if row.Kind != string(cmd.Kind) {
			changed = append(changed, fieldKind)
		}
		if row.Paid != cmd.Paid {
			changed = append(changed, fieldPaid)
		}
		if len(changed) == 0 {
			return ErrUnchanged
		}
		n, err := q.UpdatePublicHoliday(ctx, store.UpdatePublicHolidayParams{
			TenantID: tenantID, ID: cmd.ID, Name: cmd.Name, Kind: string(cmd.Kind), Paid: cmd.Paid,
		})
		if err != nil {
			return fmt.Errorf("leave: write the public holiday: %w", holidayRefusal(err))
		}
		if n != 1 {
			return fmt.Errorf("leave: the public holiday was not written (%d rows)", n)
		}
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionHolidayChanged, cmd.ID.String(),
			settingsTrail{Date: dateOf(row.HolidayDate).String(), Fields: changed})
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// RemoveHoliday removes a live holiday (a soft deletion; the list no longer shows it). ErrUnknownHoliday when there
// is none by that id.
func (s *Service) RemoveHoliday(ctx context.Context, actor Actor, id uuid.UUID) error {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return err
	}
	if id == uuid.Nil {
		return ErrInvalid
	}
	return s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		row, err := q.LockPublicHoliday(ctx, store.LockPublicHolidayParams{TenantID: tenantID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownHoliday
		}
		if err != nil {
			return fmt.Errorf("leave: lock the public holiday: %w", err)
		}
		n, err := q.RemovePublicHoliday(ctx, store.RemovePublicHolidayParams{TenantID: tenantID, ID: id, DeletedBy: &actorID})
		if err != nil {
			return fmt.Errorf("leave: remove the public holiday: %w", err)
		}
		if n != 1 {
			return fmt.Errorf("leave: the public holiday was not removed (%d rows)", n)
		}
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionHolidayRemoved, id.String(), settingsTrail{Date: dateOf(row.HolidayDate).String()})
	})
}

// SeedHolidays writes the Malta preset's holidays of year that the business has no live row for (choice 2) and
// returns how many it wrote. Idempotent: a second seed writes 0, and a day already live keeps its name, kind and paid.
// A year outside 2000-2100 is ErrInvalid. A seed that writes nothing writes no trail row either.
func (s *Service) SeedHolidays(ctx context.Context, actor Actor, year int) (int, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return 0, err
	}
	days, err := leaverules.MaltaHolidays(year)
	if err != nil {
		return 0, ErrInvalid
	}
	var added int
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		added = 0
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		for _, h := range days {
			n, err := q.SeedPublicHoliday(ctx, store.SeedPublicHolidayParams{
				TenantID: tenantID, HolidayDate: pgDay(h.Date), Name: h.Name, Kind: string(h.Kind), Paid: h.Paid,
				CreatedBy: actorID,
			})
			if err != nil {
				return fmt.Errorf("leave: seed the public holidays: %w", holidayRefusal(err))
			}
			added += int(n)
		}
		if added == 0 {
			return nil
		}
		n := added
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionHolidaysSeeded, strconv.Itoa(year), settingsTrail{Year: year, Added: &n})
	})
	if err != nil {
		return 0, err
	}
	return added, nil
}
