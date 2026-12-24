package adminauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// A PANEL MEMBER'S PREFERENCES (M17-10; docs/plan/m17-ik.md M17-10, ADR 0052 "M17-10 uygulama notu",
// migration 00128): the unit a grid shows (Shifts, Work Hours), the columns it hides or shows, and the
// branch a scoped panel opens on -- kept on the server per MEMBERSHIP (one admin_users row; a person who
// belongs to two businesses has two sets, ADR 0031), replacing the per-device choice the source document
// described (PAGES §A.3, superseded by §A.14/8 and §B.5.5).
//
// 🔴 A PREFERENCE IS NEVER A PERMISSION. The reader offers a stored unit only while the permission matrix
// (internal/permission) lets the membership take the key's read on that unit's location TODAY -- the same
// Decide the panel applies -- and otherwise falls back, without an error, to the default:
//
//	a branch manager whose scope is ONE location   that location (its venue unit);
//	a branch manager of SEVERAL locations          NO selection -- every scoped read of the page is empty
//	                                               and the picker opens (ADR 0052 Ç1: "never everything");
//	head office ('all') and the owner              the business's first unit (ListPanelUnits' order: venues
//	                                               by name then id, each venue's own unit before its
//	                                               departments).
//
// panel.branch follows the same rule over the venues alone (a branch is a location, never a department);
// whether head office's panel reads it at all -- head office sees every branch -- is M17-04's decision.
//
// The default is passed through the same matrix, so it is never a unit outside the scope either. And the
// answer opens no read: a page still filters every read by the scope on its own request (M17-04). A stored
// unit is a suggestion this file checks, never a filter a page may trust -- so a scope that narrows after a
// choice leaks nothing through the old choice.
//
// THE MEMBERSHIP IS THE VERIFIED SESSION'S. Every method takes the Resolved that Verify made and reads the
// tenant and the membership from its Actor (which only Verify makes): a Resolved built by hand carries the
// zero Actor and is refused (ErrNoActor). Nothing here takes a membership id from a request.
//
// NO ACTOR MARKER, NO TRAIL ROW. The write is one statement on the caller's own row and no trigger reads a
// marker for this table (a marker nobody reads binds nothing -- M17-05's note); a preference changes nobody's
// data, so it writes no audit_log row.

// UnitKey names a preference whose value is a unit. The set is closed (00128's CHECK).
type UnitKey string

// The three unit keys.
const (
	PrefShiftsUnit    UnitKey = "shifts.unit"    // the Shifts grid's unit (M17-16)
	PrefWorkHoursUnit UnitKey = "workhours.unit" // the Work Hours grid's unit (M17-34)
	PrefPanelBranch   UnitKey = "panel.branch"   // a scoped panel's selected branch: a venue alone (M17-04)
)

// ColumnsKey names a preference whose value is a grid's column visibility. The set is closed (00128's CHECK).
type ColumnsKey string

// The two column keys.
const (
	PrefShiftsColumns    ColumnsKey = "shifts.columns"    // the Shifts grid (M17-16)
	PrefWorkHoursColumns ColumnsKey = "workhours.columns" // the Work Hours grid (M17-34)
)

// act is the read a unit key's page makes: a unit is offered only when the matrix lets the actor take it on
// the unit's location.
func (k UnitKey) act() (permission.Act, bool) {
	switch k {
	case PrefShiftsUnit:
		return permission.ActShiftRead, true
	case PrefWorkHoursUnit:
		return permission.ActWorkHours, true
	case PrefPanelBranch:
		return permission.ActEmployeeRead, true
	}
	return "", false
}

// venueOnly reports whether the key names a venue alone (a branch is a location, never a department).
func (k UnitKey) venueOnly() bool { return k == PrefPanelBranch }

func (k ColumnsKey) known() bool { return k == PrefShiftsColumns || k == PrefWorkHoursColumns }

// AnnouncementKey names a one-time panel announcement a membership dismisses (T21, migration 00165). The set is closed (00165's
// CHECK, one key wider in 00168). Who is SHOWN an announcement is the panel's (internal/handler, announcement.go); a row only
// says that this membership pressed Dismiss -- like every preference here it is never a permission.
type AnnouncementKey string

// PrefOvertimeAnnouncement is the overtime release's announcement (T21 (a): head office of a business on the Work Hours switch).
const PrefOvertimeAnnouncement AnnouncementKey = "announce.overtime"

// PrefFeedCorrectionsAnnouncement is Faz F's announcement (M17-46, migration 00168): drawn while the business's feed carries
// corrections and M17-53's manual read path is on, for the owner and head office, never for a suspended business. Its text
// waits for the user's approval; until then nothing draws it.
const PrefFeedCorrectionsAnnouncement AnnouncementKey = "announce.feed-corrections"

func (k AnnouncementKey) known() bool {
	return k == PrefOvertimeAnnouncement || k == PrefFeedCorrectionsAnnouncement
}

// dismissedValue is a dismissal's one stored value.
const dismissedValue = `{"dismissed": true}`

// PanelUnit is a unit a preference names: M17-08's pair -- a venue, and the department within it when there
// is one (internal/domain/tenant's Unit; this package does not import the domain, so the pair is spelled here).
type PanelUnit struct {
	LocationID uuid.UUID
	// DepartmentID is nil for a venue's own unit.
	DepartmentID *uuid.UUID
}

func (u PanelUnit) same(v PanelUnit) bool {
	if u.LocationID != v.LocationID || (u.DepartmentID == nil) != (v.DepartmentID == nil) {
		return false
	}
	return u.DepartmentID == nil || *u.DepartmentID == *v.DepartmentID
}

// UnitChoice is the reader's answer.
type UnitChoice struct {
	Unit PanelUnit
	// Selected is false when no unit is selected: every scoped read of the page is EMPTY and the picker
	// opens -- a branch manager of several locations with no valid stored choice, a scope with no location,
	// a business with no venue, a membership the matrix does not know.
	Selected bool
	// Stored reports that Unit is the member's own stored choice; false: the default.
	Stored bool
}

var (
	// ErrPreferenceInvalid: not a preference -- a key outside the closed set, a unit with no venue, a
	// department on a branch, a column name outside the shape or too many columns. Nothing was written.
	ErrPreferenceInvalid = errors.New("adminauth: not a preference")
	// ErrPreferenceRefused: a unit this member could not select today -- outside the scope, another
	// business's, or no longer there. ONE answer for the three, so the answer says nothing about a unit
	// outside the scope. Nothing was written.
	ErrPreferenceRefused = errors.New("adminauth: the unit cannot be chosen")
)

// The column map's limits: at most maxPreferenceColumns names, each a short lower-case identifier. The
// largest value these allow is well under 00128's admin_preferences_value_small (2 048 bytes of jsonb's
// text) -- internal/db TestAdminPreferences00128_TheKeySetAndTheSizeAreTheDatabases stores the widest one.
const maxPreferenceColumns = 32

var preferenceColumnName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// unitValue is a unit's stored shape: {"location": id} or {"location": id, "department": id}.
type unitValue struct {
	Location   uuid.UUID  `json:"location"`
	Department *uuid.UUID `json:"department,omitempty"`
}

// columnsValue is a column map's stored shape: {"columns": {"<name>": true|false, ...}}. A name the map does
// not carry keeps the grid's own default, and the grid owns the vocabulary (M17-16, M17-34): a name it no
// longer draws is ignored there.
type columnsValue struct {
	Columns map[string]bool `json:"columns"`
}

// Preferences reads and writes a membership's own preferences.
type Preferences struct {
	data MembershipDatabase
}

// NewPreferences builds the service.
func NewPreferences(data MembershipDatabase) (*Preferences, error) {
	if data == nil {
		return nil, errors.New("adminauth: nil database")
	}
	return &Preferences{data: data}, nil
}

// memberOf is the matrix's view of the session: its role and the scope Verify read.
func memberOf(r Resolved) permission.Actor {
	return permission.Actor{Role: permission.Role(r.Role), Scope: r.Scope}
}

// Unit is the reader: the member's unit for key, as the package comment's rule decides it. A stored value
// that does not parse, names a unit that is gone, or names one the matrix refuses today is IGNORED, without
// an error -- the default stands in. An error is a read that failed (the caller answers it as it answers a
// failed scope read); it is never "everything".
func (p *Preferences) Unit(ctx context.Context, r Resolved, key UnitKey) (UnitChoice, error) {
	a := r.Actor()
	if !a.Valid() {
		return UnitChoice{}, ErrNoActor
	}
	act, ok := key.act()
	if !ok {
		return UnitChoice{}, ErrPreferenceInvalid
	}
	var raw []byte
	var units []PanelUnit
	err := p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		v, err := q.ReadAdminPreference(ctx, store.ReadAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key),
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		default:
			raw = v
		}
		units, err = panelUnits(ctx, q, a.TenantID(), key)
		return err
	})
	if err != nil {
		return UnitChoice{}, fmt.Errorf("adminauth: read a unit preference: %w", err)
	}
	var stored *PanelUnit
	if raw != nil {
		if u, err := decodeUnit(raw, key); err == nil {
			stored = &u
		}
	}
	return chooseUnit(memberOf(r), act, stored, units), nil
}

// SetUnit stores u as the member's unit for key. A unit the member could not select today (the matrix
// refuses its location, or it is not one of the business's units) is ErrPreferenceRefused and nothing is
// written: the picker offers only selectable units, so a refusal is a crafted request or a race with a
// deletion -- and the reader would ignore the value anyway.
func (p *Preferences) SetUnit(ctx context.Context, r Resolved, key UnitKey, u PanelUnit) error {
	a := r.Actor()
	if !a.Valid() {
		return ErrNoActor
	}
	act, ok := key.act()
	if !ok {
		return ErrPreferenceInvalid
	}
	value, err := encodeUnit(u, key)
	if err != nil {
		return err
	}
	err = p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		units, err := panelUnits(ctx, q, a.TenantID(), key)
		if err != nil {
			return err
		}
		if !selectable(memberOf(r), act, u, units) {
			return ErrPreferenceRefused
		}
		_, err = q.WriteAdminPreference(ctx, store.WriteAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key), Value: value,
		})
		return err
	})
	if errors.Is(err, ErrPreferenceRefused) {
		return ErrPreferenceRefused
	}
	if err != nil {
		return fmt.Errorf("adminauth: write a unit preference: %w", err)
	}
	return nil
}

// Columns is the member's column visibility for key: column name -> shown. Nothing stored, or a stored
// value that does not parse, is an EMPTY map -- every column keeps the grid's own default.
func (p *Preferences) Columns(ctx context.Context, r Resolved, key ColumnsKey) (map[string]bool, error) {
	a := r.Actor()
	if !a.Valid() {
		return nil, ErrNoActor
	}
	if !key.known() {
		return nil, ErrPreferenceInvalid
	}
	var raw []byte
	err := p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		v, err := store.New(tx).ReadAdminPreference(ctx, store.ReadAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key),
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		}
		raw = v
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("adminauth: read a column preference: %w", err)
	}
	if raw != nil {
		if cols, err := decodeColumns(raw); err == nil {
			return cols, nil
		}
	}
	return map[string]bool{}, nil
}

// SetColumns stores cols as the member's column visibility for key (the whole map: a name it leaves out goes
// back to the grid's default).
func (p *Preferences) SetColumns(ctx context.Context, r Resolved, key ColumnsKey, cols map[string]bool) error {
	a := r.Actor()
	if !a.Valid() {
		return ErrNoActor
	}
	if !key.known() {
		return ErrPreferenceInvalid
	}
	value, err := encodeColumns(cols)
	if err != nil {
		return err
	}
	err = p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := store.New(tx).WriteAdminPreference(ctx, store.WriteAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key), Value: value,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("adminauth: write a column preference: %w", err)
	}
	return nil
}

// Dismissed reports whether the member has dismissed the announcement key names. Nothing stored, or a stored value that is not
// exactly the writer's, is false -- the announcement is drawn again, which is the honest failure for a one-time notice. An error
// is a read that failed (the caller draws no announcement and logs it; it never reads as "dismissed").
func (p *Preferences) Dismissed(ctx context.Context, r Resolved, key AnnouncementKey) (bool, error) {
	a := r.Actor()
	if !a.Valid() {
		return false, ErrNoActor
	}
	if !key.known() {
		return false, ErrPreferenceInvalid
	}
	var raw []byte
	err := p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		v, err := store.New(tx).ReadAdminPreference(ctx, store.ReadAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key),
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		}
		raw = v
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("adminauth: read an announcement preference: %w", err)
	}
	return raw != nil && decodeDismissed(raw), nil
}

// Dismiss stores the member's dismissal of the announcement key names. It is idempotent: a second press rewrites the same value.
// There is no way back through the product (tappa_app holds no DELETE on the table and this is the only value written).
func (p *Preferences) Dismiss(ctx context.Context, r Resolved, key AnnouncementKey) error {
	a := r.Actor()
	if !a.Valid() {
		return ErrNoActor
	}
	if !key.known() {
		return ErrPreferenceInvalid
	}
	err := p.data.WithTenant(ctx, a.TenantID(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := store.New(tx).WriteAdminPreference(ctx, store.WriteAdminPreferenceParams{
			TenantID: a.TenantID(), AdminUserID: a.AdminUserID(), Key: string(key), Value: []byte(dismissedValue),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("adminauth: write an announcement preference: %w", err)
	}
	return nil
}

// decodeDismissed reads a stored dismissal: exactly one field, "dismissed", whose value is the JSON literal true. Anything else
// (another field, false, a string "true") is not a dismissal.
func decodeDismissed(raw []byte) bool {
	fields, err := strictObject(raw)
	if err != nil || len(fields) != 1 {
		return false
	}
	v, ok := fields["dismissed"]
	return ok && bytes.Equal(bytes.TrimSpace(v), []byte("true"))
}

// panelUnits is the business's units in ListPanelUnits' order -- for a venue-only key, its venues alone.
func panelUnits(ctx context.Context, q *store.Queries, tenantID uuid.UUID, key UnitKey) ([]PanelUnit, error) {
	rows, err := q.ListPanelUnits(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]PanelUnit, 0, len(rows))
	for _, r := range rows {
		if key.venueOnly() && r.DepartmentID != nil {
			continue
		}
		out = append(out, PanelUnit{LocationID: r.LocationID, DepartmentID: r.DepartmentID})
	}
	return out, nil
}

// selectable reports whether u is one of units and the matrix lets actor take act on its location today.
// It is the reader's one test, for the stored unit and for every default alike.
func selectable(actor permission.Actor, act permission.Act, u PanelUnit, units []PanelUnit) bool {
	return slices.ContainsFunc(units, u.same) &&
		permission.Decide(actor, act, permission.Target{Locations: []uuid.UUID{u.LocationID}}).Allow
}

// chooseUnit is the reader's rule (the package comment's), over values already read: the stored unit while
// it is selectable; else the scope's default, itself selectable or nothing.
func chooseUnit(actor permission.Actor, act permission.Act, stored *PanelUnit, units []PanelUnit) UnitChoice {
	if stored != nil && selectable(actor, act, *stored, units) {
		return UnitChoice{Unit: *stored, Selected: true, Stored: true}
	}
	switch actor.Scope.Mode {
	case permission.ModeLocations:
		// One location in scope: that location's own unit. Several, or none: no selection -- never the
		// first of them, which would choose a branch for the manager and hide that a choice is missing.
		if len(actor.Scope.Locations) == 1 {
			u := PanelUnit{LocationID: actor.Scope.Locations[0]}
			if selectable(actor, act, u, units) {
				return UnitChoice{Unit: u, Selected: true}
			}
		}
	case permission.ModeAll:
		for _, u := range units {
			if selectable(actor, act, u, units) {
				return UnitChoice{Unit: u, Selected: true}
			}
		}
	}
	return UnitChoice{}
}

// encodeUnit is u's stored value for key, or ErrPreferenceInvalid (no venue; a department on a venue-only
// key; a zero department id).
func encodeUnit(u PanelUnit, key UnitKey) ([]byte, error) {
	if u.LocationID == uuid.Nil || (u.DepartmentID != nil && (*u.DepartmentID == uuid.Nil || key.venueOnly())) {
		return nil, ErrPreferenceInvalid
	}
	b, err := json.Marshal(unitValue{Location: u.LocationID, Department: u.DepartmentID})
	if err != nil {
		return nil, fmt.Errorf("adminauth: encode a unit preference: %w", err)
	}
	return b, nil
}

// decodeUnit reads a stored unit for key: exactly the shape encodeUnit writes, or ErrPreferenceInvalid -- the
// field "location" and, where the key allows a department, an optional "department", each a JSON string holding
// a uuid in its CANONICAL text (lower case, hyphenated: what uuid.UUID.String() writes). Nothing else reads:
// encoding/json's struct match ignores case ({"LOCATION": ...} would read), and uuid.Parse also takes
// urn:uuid:... and {...}, so the fields are matched by exact name and every id must equal its own canonical form.
// A null department is not "no department" (the writer omits the field). A duplicate field cannot reach here:
// jsonb keeps the last one when the value is stored.
func decodeUnit(raw []byte, key UnitKey) (PanelUnit, error) {
	fields, err := strictObject(raw)
	if err != nil {
		return PanelUnit{}, ErrPreferenceInvalid
	}
	var u PanelUnit
	for name, v := range fields {
		id, ok := canonicalUUID(v)
		if !ok {
			return PanelUnit{}, ErrPreferenceInvalid
		}
		switch name {
		case "location":
			u.LocationID = id
		case "department":
			u.DepartmentID = &id
		default:
			return PanelUnit{}, ErrPreferenceInvalid
		}
	}
	// No location, a zero id, or a department on a venue-only key.
	if _, err := encodeUnit(u, key); err != nil {
		return PanelUnit{}, ErrPreferenceInvalid
	}
	return u, nil
}

// canonicalUUID reads v as a JSON string holding a uuid in canonical text, and nothing else.
func canonicalUUID(v json.RawMessage) (uuid.UUID, bool) {
	var s string
	if !bytes.HasPrefix(bytes.TrimSpace(v), []byte(`"`)) || json.Unmarshal(v, &s) != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	if err != nil || id.String() != s {
		return uuid.Nil, false
	}
	return id, true
}

// encodeColumns is cols' stored value, or ErrPreferenceInvalid (too many names, or a name outside the shape).
func encodeColumns(cols map[string]bool) ([]byte, error) {
	if err := checkColumns(cols); err != nil {
		return nil, err
	}
	if cols == nil {
		cols = map[string]bool{}
	}
	b, err := json.Marshal(columnsValue{Columns: cols})
	if err != nil {
		return nil, fmt.Errorf("adminauth: encode a column preference: %w", err)
	}
	return b, nil
}

// decodeColumns reads a stored column map: exactly the shape encodeColumns writes, or ErrPreferenceInvalid --
// one field, "columns" by its exact name, holding an object whose every value is a JSON boolean (a null is not
// false) and whose names keep checkColumns' shape. A duplicate name cannot reach here: jsonb keeps the last one.
func decodeColumns(raw []byte) (map[string]bool, error) {
	fields, err := strictObject(raw)
	if err != nil || len(fields) != 1 {
		return nil, ErrPreferenceInvalid
	}
	inner, ok := fields["columns"]
	if !ok {
		return nil, ErrPreferenceInvalid
	}
	named, err := strictObject(inner)
	if err != nil {
		return nil, ErrPreferenceInvalid
	}
	cols := make(map[string]bool, len(named))
	for name, v := range named {
		switch string(bytes.TrimSpace(v)) {
		case "true":
			cols[name] = true
		case "false":
			cols[name] = false
		default:
			return nil, ErrPreferenceInvalid
		}
	}
	if err := checkColumns(cols); err != nil {
		return nil, err
	}
	return cols, nil
}

func checkColumns(cols map[string]bool) error {
	if len(cols) > maxPreferenceColumns {
		return ErrPreferenceInvalid
	}
	for name := range cols {
		if !preferenceColumnName.MatchString(name) {
			return ErrPreferenceInvalid
		}
	}
	return nil
}

// strictObject decodes exactly one JSON object into its fields, raw: another JSON value (null included), a
// second value or trailing data is an error.
func strictObject(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("not an object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the value")
	}
	return fields, nil
}
