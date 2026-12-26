package db

// leave_test.go -- migration 00144 (M17-20, ADR 0052 Ç4/Ç7 and its "M17-20 uygulama notu"): leave in one model -- a
// person's leave record and its append-only lifecycle (leave_records, leave_steps), the business's types and HR
// settings, a person's dated annual entitlement and the business's public holidays -- and their belts: append-only,
// the lifecycle, one live record a day, the plan entry's fit (every role); the actor, the own row, Q90 (b)'s three and
// the plan lock (the tappa_app session alone). Everything runs in opTx's transaction, rolled back, unless a test says
// otherwise; the product's statements run as tappa_app in the tenant's context, the domain's gates bypassed (the card:
// "Go kapısı atlanarak, doğrudan tappa_app INSERT'iyle").

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
)

const (
	leaveFile = "00144_record_leave_in_one_model.sql"
	// leaveMigration is 00144's number: its Down refuses while a leave table holds a row, and this file's committed
	// cases (the race, the lock measurement) leave rows -- the walks set them aside first (aiLaterMigrations).
	leaveMigration = 144
	// sqlstateLeaveOverlap / sqlstateLeaveLifecycle are the two belts' own SQLSTATEs (the card's choices 4 and 5;
	// M17-22 maps them by name).
	sqlstateLeaveOverlap   = "TL001"
	sqlstateLeaveLifecycle = "TL002"
)

// leaveSetAsideSQL lifts 00144's Down refusal inside a walk's transaction: every row of the six tables. The record
// and its steps are append-only for every role (tappa_forbid_mutation), so the triggers are set aside for the
// statements (the keys' triggers with them); the rollback brings the rows back.
const leaveSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.leave_steps;
DELETE FROM public.leave_records;
DELETE FROM public.leave_types;
DELETE FROM public.hr_settings;
DELETE FROM public.annual_leave_entitlements;
DELETE FROM public.public_holidays;
SET LOCAL session_replication_role = origin;`

// leaveDownTables are what 00144's Down locks, in one statement (sorted).
var leaveDownTables = []string{"admin_users", "annual_leave_entitlements", "departments", "employees", "hr_settings",
	"leave_records", "leave_steps", "leave_types", "locations", "public_holidays", "shift_log", "shift_template_slots", "tenants"}

// leaveWith is tables and 00144's Down tables, sorted and without repeats: what a test that walks 00142's Down (which
// now needs 00144's before it) locks first.
func leaveWith(tables []string) []string {
	out := append(slices.Clone(tables), leaveDownTables...)
	slices.Sort(out)
	return slices.Compact(out)
}

// leaveDownFirst runs 00144's Down in q, its rows set aside first: 00142's Down drops shift_log, which the leave
// tables key.
func leaveDownFirst(t *testing.T, ctx context.Context, q pgx.Tx) {
	t.Helper()
	aiExec(t, ctx, q, leaveSetAsideSQL)
	_, down := opMigrationSections(t, leaveFile)
	opRunSection(t, ctx, q, down, "00144 Down")
}

// leaveTables are the six, with tappa_app's reach on each (attnum order; "" for none).
var leaveTables = []struct {
	name                   string
	selectCols, insertCols string
	updateCols             string
}{
	{"leave_records", "id,tenant_id,employee_id,type_code,start_date,end_date,born_status,origin,location_id,department_id,plan_entry_id,created_by,created_at,requester_link",
		"tenant_id,employee_id,type_code,start_date,end_date,born_status,origin,location_id,department_id,plan_entry_id,created_by,requester_link", ""},
	{"leave_steps", "id,tenant_id,record_id,step,reason,plan_entry_id,created_by,created_at",
		"tenant_id,record_id,step,reason,plan_entry_id,created_by", ""},
	{"leave_types", "tenant_id,code,requires_approval,active,full_pay_days,half_pay_days",
		"tenant_id,code,requires_approval,active,full_pay_days,half_pay_days", "requires_approval,active,full_pay_days,half_pay_days"},
	{"hr_settings", "tenant_id,leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit",
		"tenant_id,leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit",
		"leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit"},
	{"annual_leave_entitlements", "id,tenant_id,employee_id,days,effective_from,created_by,created_at,deleted_by,deleted_at",
		"tenant_id,employee_id,days,effective_from,created_by", "deleted_by"},
	{"public_holidays", "id,tenant_id,holiday_date,name,kind,paid,created_by,created_at,deleted_by,deleted_at",
		"tenant_id,holiday_date,name,kind,paid,created_by", "name,kind,paid,deleted_by"},
}

// leaveFunctions are 00144's ten trigger functions.
var leaveFunctions = []string{"leave_names_the_actor", "leave_steps_follow_the_lifecycle", "leave_one_live_record_a_day",
	"leave_plan_entry_fits", "leave_plan_week_is_open", "leave_records_writer_may_decide", "leave_steps_writer_may_decide",
	"annual_leave_entitlements_stamp_the_deletion", "annual_leave_entitlements_not_on_own_row", "public_holidays_keep_their_day"}

// ------------------------------------------------------------------ the world --

// leaveWorld is one business (Europe/Malta, the column's default) with two venues, a department under the second, one
// owner and one person at the first venue nobody is linked to.
type leaveWorld struct {
	tenant, venue, venue2, department, owner, person uuid.UUID
}

func leaveNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) leaveWorld {
	t.Helper()
	w := leaveWorld{tenant: aiTenant(t, ctx, tx), venue: uuid.New(), venue2: uuid.New(), department: uuid.New()}
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-20 Venue'), ($3, $2, 'M17-20 Venue Two')`,
		w.venue, w.tenant, w.venue2)
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-20 Kitchen')`,
		w.department, w.tenant, w.venue2)
	w.owner = mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
	w.person = mlEmployee(t, ctx, tx, w.tenant, w.venue)
	return w
}

// manager adds a manager login of the business in mode ('all' | 'locations') and status.
func (w leaveWorld) manager(t *testing.T, ctx context.Context, tx pgx.Tx, mode, status string) uuid.UUID {
	t.Helper()
	id := mlAdmin(t, ctx, tx, w.tenant, "manager", status)
	if mode == "locations" {
		// 'all' -> 'locations' only narrows: the owner's plain UPDATE needs no actor (00126).
		aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, id)
	}
	return id
}

// leaveDay is the open plan week's Monday (two weeks ahead) plus n days -- a plan day the lock does not bind.
func leaveDay(t *testing.T, n int) string {
	t.Helper()
	return planWeek(t, 2).Monday().AddDays(n).String()
}

// leaveRec is one leave record's columns.
type leaveRec struct {
	person          uuid.UUID
	typ, born       string
	origin          string
	start, end      string
	loc, dep, entry any
	by              uuid.UUID
}

// workHours is a Work Hours record of person written by by.
func workHours(person, by uuid.UUID, typ, born, start, end string) leaveRec {
	return leaveRec{person: person, typ: typ, born: born, origin: "work_hours", start: start, end: end, by: by}
}

const (
	leaveRecordSQL = `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin,
	                                             location_id, department_id, plan_entry_id, created_by)
	                  VALUES ($1, $2, $3, $4::date, $5::date, $6, $7, $8, $9, $10, $11) RETURNING id`
	leaveStepSQL = `INSERT INTO leave_steps (tenant_id, record_id, step, reason, plan_entry_id, created_by)
	                VALUES ($1, $2, $3, $4, $5, $6)`
)

// leaveInsert writes r in q (the caller's role and context).
func leaveInsert(ctx context.Context, q pgx.Tx, tenant uuid.UUID, r leaveRec) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, leaveRecordSQL, tenant, r.person, r.typ, r.start, r.end, r.born, r.origin, r.loc, r.dep, r.entry, r.by).Scan(&id)
	return id, err
}

// leaveOwnerRec writes r as the owner (no belt but the every-role ones binds it).
func leaveOwnerRec(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, r leaveRec) uuid.UUID {
	t.Helper()
	id, err := leaveInsert(ctx, tx, tenant, r)
	if err != nil {
		t.Fatalf("PREMISE: the owner's leave record %+v: %v", r, err)
	}
	return id
}

// leaveOwnerStep writes a step as the owner.
func leaveOwnerStep(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, record uuid.UUID, step string, reason, entry any, by uuid.UUID) {
	t.Helper()
	aiExec(t, ctx, tx, leaveStepSQL, tenant, record, step, reason, entry, by)
}

// leaveEntry writes a plan write's parent entry (replace_days) of the unit, written by by, as the owner.
func leaveEntry(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, loc uuid.UUID, dep any, by uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, planParentSQL, tenant, loc, dep, by).Scan(&id); err != nil {
		t.Fatalf("PREMISE: a plan entry: %v", err)
	}
	return id
}

// leavePlanned writes, as the owner, a planned label of person on day in the first venue, from a plan entry written by
// by (the plan's record names the entry's writer), and returns the record and the entry.
func leavePlanned(t *testing.T, ctx context.Context, tx pgx.Tx, w leaveWorld, person uuid.UUID, typ, day string, by uuid.UUID) (record, entry uuid.UUID) {
	t.Helper()
	entry = leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, by)
	record = leaveOwnerRec(t, ctx, tx, w.tenant, leaveRec{person: person, typ: typ, born: "planned", origin: "shift_plan",
		start: day, end: day, loc: w.venue, entry: entry, by: by})
	return record, entry
}

// leaveAppRec is r as tappa_app in the business's context with actor marked (rolled back).
func leaveAppRec(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, r leaveRec) error {
	t.Helper()
	m := mlMark{}
	if actor != uuid.Nil {
		m = mlActor(actor)
	}
	return mlApp(t, ctx, tx, tenant, m, func(app pgx.Tx) error {
		_, err := leaveInsert(ctx, app, tenant, r)
		return err
	})
}

// leaveAppStep is a step as tappa_app in the business's context with actor marked (rolled back).
func leaveAppStep(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor, record uuid.UUID, step string, reason, entry any, by uuid.UUID) error {
	t.Helper()
	m := mlMark{}
	if actor != uuid.Nil {
		m = mlActor(actor)
	}
	return mlExec(t, ctx, tx, tenant, m, leaveStepSQL, tenant, record, step, reason, entry, by)
}

// leaveWant fails unless err is code on constraint ("" = no constraint name), with no id in the message.
func leaveWant(t *testing.T, err error, code, constraint, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Errorf("%s: %v, want %s on %q", what, err, code, constraint)
		return
	}
	if pg.Code != code || pg.ConstraintName != constraint {
		t.Errorf("%s: %s %q (constraint %q), want %s on %q", what, pg.Code, pg.Message, pg.ConstraintName, code, constraint)
	}
	// The message alone: Postgres's DETAIL of a CHECK or a key names the failing row, ids included, by its own design.
	if mlIDInMessage.MatchString(pg.Message) {
		t.Errorf("%s: the refusal carries an id: %q", what, pg.Message)
	}
	// A belt's own RAISE carries no DETAIL at all (the third eye's round 2): nothing of the row rides along.
	if leaveRaised[constraint] && (pg.Detail != "" || pg.Hint != "") {
		t.Errorf("%s: the belt's refusal carries a DETAIL or HINT: %q / %q", what, pg.Detail, pg.Hint)
	}
}

// leaveRaised are the names 00144's trigger functions RAISE with (no catalog constraint answers by them).
var leaveRaised = map[string]bool{
	"leave_steps_follow_the_lifecycle": true, "leave_one_live_record_a_day": true, "leave_checked_in_its_own_business": true,
	"leave_plan_entry_is_a_parent": true, "leave_plan_entry_shares_the_writer": true, "leave_plan_entry_names_the_unit": true,
	"shift_plan_week_is_open": true, "leave_not_on_own_row": true, "leave_approval_needs_head_office": true,
	"leave_decision_needs_head_office": true, "leave_decision_needs_active_decider": true, "leave_decision_four_eyes": true,
	"annual_leave_entitlements_born_live": true, "annual_leave_entitlements_deleted_once": true,
	"annual_leave_entitlements_only_a_deletion": true, "public_holidays_born_live": true, "public_holidays_deleted_once": true,
	"public_holidays_keep_their_day": true,
	// 00180 (M17-56): an employee's request names the person's panel login as it is at the request.
	"leave_request_names_the_link": true,
}

// leaveActorRefused fails unless err is the actor belt's 42501 (its own sentence, no constraint name).
func leaveActorRefused(t *testing.T, err error, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || pg.ConstraintName != "" ||
		!strings.Contains(pg.Message, "names the transaction's verified actor") {
		t.Errorf("%s: %v, want the actor belt's 42501", what, err)
	}
}

// ------------------------------------------------------------------ the schema --

// TestLeave00144_TheFiveAndTheReach: each of the six tables is born with CLAUDE.md §6's five (tenant_id NOT NULL,
// ENABLE + FORCE, one USING + WITH CHECK policy on the NULLIF expression, an index led by tenant_id, tappa_app's narrow
// grant); tappa_app's columns per verb are the card's lists exactly, it holds no DELETE, TRUNCATE, TRIGGER or
// REFERENCES; PUBLIC and every other product role reach nothing; the triggers are bound as the migration says; and the
// ten functions are INVOKER, owned by tappa_owner, EXECUTE in the owner alone, search_path pinned.
func TestLeave00144_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range leaveTables {
		rel := "public." + tb.name
		var enabled, forced bool
		if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = $1::regclass`, rel).Scan(&enabled, &forced); err != nil {
			t.Fatal(err)
		}
		if !enabled || !forced {
			t.Errorf("%s: ENABLE=%v FORCE=%v, want both", tb.name, enabled, forced)
		}
		var using, check string
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
		                             WHERE polrelid = $1::regclass`, rel).Scan(&using, &check); err != nil {
			t.Fatalf("%s: the one policy: %v", tb.name, err)
		}
		for _, e := range []string{using, check} {
			if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
				t.Errorf("%s: the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", tb.name, e)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'tenant_id' AND attnotnull`, rel) != 1 {
			t.Errorf("%s: tenant_id is not NOT NULL", tb.name)
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i
		                        JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                       WHERE i.indrelid = $1::regclass AND a.attname = 'tenant_id' AND i.indpred IS NULL`, rel) == 0 {
			t.Errorf("%s: no unconditional index is led by tenant_id", tb.name)
		}
		// Choice 9: no column but the id and the time has a default -- the value's one source is Go's preset.
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attrdef d JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum
		                            WHERE d.adrelid = $1::regclass AND a.attname NOT IN ('id', 'created_at')`, rel); n != 0 {
			t.Errorf("%s: %d column(s) other than id and created_at carry a default", tb.name, n)
		}
		for _, c := range []struct{ priv, want string }{
			{"SELECT", tb.selectCols}, {"INSERT", tb.insertCols}, {"UPDATE", tb.updateCols}, {"REFERENCES", ""},
		} {
			if got := opColumns(t, ctx, tx, "tappa_app", tb.name, c.priv); got != c.want {
				t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, tb.name, got, c.want)
			}
		}
		for _, verb := range []string{"DELETE", "TRUNCATE", "TRIGGER"} {
			if opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', $1::regclass, $2)::int`, rel, verb) != 0 {
				t.Errorf("tappa_app holds %s on %s", verb, tb.name)
			}
		}
		for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_holdingdefiner", "tappa_feedwriter"} {
			if opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, role) == 0 && role != "public" {
				continue
			}
			if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, $2::regclass, 'SELECT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'INSERT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'UPDATE')
			                                  OR has_table_privilege($1, $2::regclass, 'DELETE'))::int`, role, rel); n != 0 {
				t.Errorf("%s reaches %s", role, tb.name)
			}
		}
	}

	wantTriggers := map[string][]string{
		"leave_records": {
			"CREATE CONSTRAINT TRIGGER leave_one_live_record_a_day AFTER INSERT ON public.leave_records DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION leave_one_live_record_a_day()",
			// 00161 (M17-31): the week lock's belt, WHEN origin <> 'shift_plan' (a plan label passes).
			"CREATE TRIGGER leave_records_hr_week_is_open BEFORE INSERT ON public.leave_records FOR EACH ROW WHEN ((new.origin <> 'shift_plan'::text)) EXECUTE FUNCTION tappa_hr_leave_week_is_open()",
			"CREATE TRIGGER leave_records_name_the_actor AFTER INSERT ON public.leave_records FOR EACH ROW EXECUTE FUNCTION leave_names_the_actor()",
			"CREATE TRIGGER leave_records_no_mutation BEFORE DELETE OR UPDATE ON public.leave_records FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER leave_records_no_truncate BEFORE TRUNCATE ON public.leave_records FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER leave_records_plan_entry_fits AFTER INSERT ON public.leave_records FOR EACH ROW WHEN ((new.plan_entry_id IS NOT NULL)) EXECUTE FUNCTION leave_plan_entry_fits()",
			"CREATE TRIGGER leave_records_week_is_open AFTER INSERT ON public.leave_records FOR EACH ROW WHEN ((new.origin = 'shift_plan'::text)) EXECUTE FUNCTION leave_plan_week_is_open()",
			"CREATE CONSTRAINT TRIGGER leave_records_week_is_still_open AFTER INSERT ON public.leave_records DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN ((new.origin = 'shift_plan'::text)) EXECUTE FUNCTION leave_plan_week_is_open()",
			"CREATE TRIGGER leave_records_writer_may_decide AFTER INSERT ON public.leave_records FOR EACH ROW EXECUTE FUNCTION leave_records_writer_may_decide()",
		},
		"leave_steps": {
			"CREATE TRIGGER leave_steps_follow_the_lifecycle BEFORE INSERT ON public.leave_steps FOR EACH ROW EXECUTE FUNCTION leave_steps_follow_the_lifecycle()",
			// 00161 (M17-31): the week lock's belt.
			"CREATE TRIGGER leave_steps_hr_week_is_open BEFORE INSERT ON public.leave_steps FOR EACH ROW EXECUTE FUNCTION tappa_hr_leave_week_is_open()",
			"CREATE TRIGGER leave_steps_name_the_actor AFTER INSERT ON public.leave_steps FOR EACH ROW EXECUTE FUNCTION leave_names_the_actor()",
			"CREATE TRIGGER leave_steps_no_mutation BEFORE DELETE OR UPDATE ON public.leave_steps FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER leave_steps_no_truncate BEFORE TRUNCATE ON public.leave_steps FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER leave_steps_plan_entry_fits AFTER INSERT ON public.leave_steps FOR EACH ROW WHEN ((new.plan_entry_id IS NOT NULL)) EXECUTE FUNCTION leave_plan_entry_fits()",
			"CREATE TRIGGER leave_steps_week_is_open AFTER INSERT ON public.leave_steps FOR EACH ROW WHEN ((new.plan_entry_id IS NOT NULL)) EXECUTE FUNCTION leave_plan_week_is_open()",
			"CREATE CONSTRAINT TRIGGER leave_steps_week_is_still_open AFTER INSERT ON public.leave_steps DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN ((new.plan_entry_id IS NOT NULL)) EXECUTE FUNCTION leave_plan_week_is_open()",
			"CREATE TRIGGER leave_steps_writer_may_decide AFTER INSERT ON public.leave_steps FOR EACH ROW EXECUTE FUNCTION leave_steps_writer_may_decide()",
		},
		"annual_leave_entitlements": {
			"CREATE TRIGGER annual_leave_entitlements_name_the_actor AFTER INSERT OR UPDATE OF deleted_by ON public.annual_leave_entitlements FOR EACH ROW EXECUTE FUNCTION leave_names_the_actor()",
			"CREATE TRIGGER annual_leave_entitlements_not_on_own_row AFTER INSERT OR UPDATE OF deleted_by ON public.annual_leave_entitlements FOR EACH ROW EXECUTE FUNCTION annual_leave_entitlements_not_on_own_row()",
			"CREATE TRIGGER annual_leave_entitlements_stamp_the_deletion BEFORE INSERT OR UPDATE ON public.annual_leave_entitlements FOR EACH ROW EXECUTE FUNCTION annual_leave_entitlements_stamp_the_deletion()",
		},
		"public_holidays": {
			"CREATE TRIGGER public_holidays_keep_their_day BEFORE INSERT OR UPDATE ON public.public_holidays FOR EACH ROW EXECUTE FUNCTION public_holidays_keep_their_day()",
			"CREATE TRIGGER public_holidays_name_the_actor AFTER INSERT OR UPDATE OF deleted_by ON public.public_holidays FOR EACH ROW EXECUTE FUNCTION leave_names_the_actor()",
		},
		"leave_types": {},
		"hr_settings": {},
	}
	for tb, want := range wantTriggers {
		rows, err := tx.Query(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgrelid = $1::regclass AND NOT tgisinternal ORDER BY tgname`, "public."+tb)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s's triggers are\n  %s\nwant\n  %s", tb, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}

	for _, fn := range leaveFunctions {
		var owner string
		var definer, appExec, publicExec bool
		var config []string
		if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(p.proowner), p.prosecdef, coalesce(p.proconfig, '{}'),
		                                    has_function_privilege('tappa_app', p.oid, 'EXECUTE'),
		                                    EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a WHERE a.grantee = 0)
		                               FROM pg_proc p WHERE p.oid = ('public.' || $1 || '()')::regprocedure`, fn).Scan(&owner, &definer, &config, &appExec, &publicExec); err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		if owner != "tappa_owner" || definer || appExec || publicExec || !slices.Contains(config, "search_path=pg_catalog, pg_temp") {
			t.Errorf("%s: owner=%s definer=%v tappa_app EXECUTE=%v PUBLIC EXECUTE=%v config=%v, want tappa_owner, INVOKER, none, none, the pinned search_path",
				fn, owner, definer, appExec, publicExec, config)
		}
	}
}

// TestLeave00144_TheBeltsAreAfterRowTriggersInTheirOrder (the card's "Kemerlerin zamanı", fourth round D1): the actor,
// the plan lock, the plan entry's fit, choice 6 and Q90's belts are AFTER INSERT row triggers (pg_trigger.tgtype: ROW
// set, BEFORE clear, INSERT set) -- the entitlement's two also AFTER UPDATE -- and on each table the actor's trigger is
// the first of its AFTER row triggers by name (PostgreSQL fires a moment's triggers in name order). The behaviour: a
// write that breaks both the actor and the own-row rule is refused by the actor (42501, no constraint name); a write
// that breaks only the own-row rule is leave_not_on_own_row.
func TestLeave00144_TheBeltsAreAfterRowTriggersInTheirOrder(t *testing.T) {
	ctx, tx := opTx(t)
	const (
		tgRow    = 1
		tgBefore = 2
		tgInsert = 4
		tgUpdate = 16
	)
	for _, c := range []struct {
		table, trigger string
		update         bool
	}{
		{"leave_records", "leave_records_name_the_actor", false},
		{"leave_records", "leave_records_plan_entry_fits", false},
		{"leave_records", "leave_records_week_is_open", false},
		{"leave_records", "leave_records_writer_may_decide", false},
		{"leave_steps", "leave_steps_name_the_actor", false},
		{"leave_steps", "leave_steps_plan_entry_fits", false},
		{"leave_steps", "leave_steps_week_is_open", false},
		{"leave_steps", "leave_steps_writer_may_decide", false},
		{"annual_leave_entitlements", "annual_leave_entitlements_name_the_actor", true},
		{"annual_leave_entitlements", "annual_leave_entitlements_not_on_own_row", true},
		{"public_holidays", "public_holidays_name_the_actor", true},
	} {
		tgtype := opInt(t, ctx, tx, `SELECT tgtype FROM pg_trigger WHERE tgrelid = $1::regclass AND tgname = $2`, "public."+c.table, c.trigger)
		if tgtype&tgRow == 0 || tgtype&tgBefore != 0 || tgtype&tgInsert == 0 || (tgtype&tgUpdate != 0) != c.update {
			t.Errorf("%s: tgtype %d, want an AFTER INSERT%s row trigger", c.trigger, tgtype, map[bool]string{true: " OR UPDATE"}[c.update])
		}
	}
	for _, table := range []string{"leave_records", "leave_steps", "annual_leave_entitlements", "public_holidays"} {
		var first string
		if err := tx.QueryRow(ctx, `SELECT tgname FROM pg_trigger
		                             WHERE tgrelid = $1::regclass AND NOT tgisinternal AND tgconstraint = 0
		                               AND tgtype & 1 = 1 AND tgtype & 2 = 0 AND tgtype & 64 = 0
		                             ORDER BY tgname LIMIT 1`, "public."+table).Scan(&first); err != nil {
			t.Fatal(err)
		}
		if first != table+"_name_the_actor" {
			t.Errorf("%s's first AFTER row trigger by name is %s, want the actor's", table, first)
		}
	}

	w := leaveNewWorld(t, ctx, tx)
	h := w.manager(t, ctx, tx, "all", "active")
	mlLink(t, ctx, tx, w.person, h)
	own := workHours(w.person, h, "annual", "pending", leaveDay(t, 0), leaveDay(t, 0))
	leaveActorRefused(t, leaveAppRec(t, ctx, tx, w.tenant, uuid.Nil, own), "a write breaking the actor and the own row, unmarked")
	leaveActorRefused(t, leaveAppRec(t, ctx, tx, w.tenant, w.owner, own), "a write breaking the actor and the own row, another admin marked")
	leaveWant(t, leaveAppRec(t, ctx, tx, w.tenant, h, own), sqlstateInsufficientPrivi, "leave_not_on_own_row", "a write breaking the own row alone")
}

// TestRLS_Leave_TenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED, for each of the six tables: A's
// connection counts its own rows and none of B's (the positive control is A's own rows); a connection with no tenant
// context counts none; the owner sees both (the premise); an insert naming B's tenant from A's context -- B's own admin
// marked as the actor -- is refused by the policy's WITH CHECK (42501).
func TestRLS_Leave_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := leaveNewWorld(t, ctx, tx), leaveNewWorld(t, ctx, tx)
	records := map[uuid.UUID]uuid.UUID{}
	for _, w := range []leaveWorld{a, b} {
		records[w.tenant] = leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", leaveDay(t, 0), leaveDay(t, 0)))
		leaveOwnerStep(t, ctx, tx, w.tenant, records[w.tenant], "cancelled", nil, nil, w.owner)
		aiExec(t, ctx, tx, `INSERT INTO leave_types (tenant_id, code, requires_approval, active) VALUES ($1, 'annual', true, true)`, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
		                    VALUES ($1, 6, 1, 24, 5, true)`, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by)
		                    VALUES ($1, $2, 24, $3::date, $4)`, w.tenant, w.person, leaveDay(t, 0), w.owner)
		aiExec(t, ctx, tx, `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
		                    VALUES ($1, $2::date, 'M17-20 Day', 'national', true, $3)`, w.tenant, leaveDay(t, 1), w.owner)
	}
	for _, tb := range leaveTables {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM `+tb.name+` WHERE tenant_id = ANY ($1)`, []uuid.UUID{a.tenant, b.tenant}); n != 2 {
			t.Fatalf("PREMISE: the owner sees %d rows of %s for the two businesses, want 2", n, tb.name)
		}
		var seen int64
		if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb.name).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != 1 {
			t.Errorf("A's unfiltered read of %s counts %d rows, want its own 1 (and none of B's)", tb.name, seen)
		}
		if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb.name).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != 0 {
			t.Errorf("a read of %s with no tenant context counts %d rows, want 0", tb.name, seen)
		}
	}

	// WITH CHECK: from A's context, rows naming B -- B's own admin marked (the actor belt would pass).
	for _, c := range []struct{ what, sql string }{
		{"leave_records", leaveRecordSQL},
		{"leave_steps", leaveStepSQL},
		{"leave_types", `INSERT INTO leave_types (tenant_id, code, requires_approval, active) VALUES ($1, 'day_off', true, true)`},
		{"hr_settings", `INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
		                 VALUES ($1, 6, 1, 24, 5, true)`},
		{"annual_leave_entitlements", `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by)
		                               VALUES ($1, $2, 20, $3::date, $4)`},
		{"public_holidays", `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
		                     VALUES ($1, $2::date, 'Elsewhere', 'national', true, $3)`},
	} {
		var args []any
		switch c.what {
		case "leave_records":
			args = []any{b.tenant, b.person, "annual", leaveDay(t, 3), leaveDay(t, 3), "pending", "work_hours", nil, nil, nil, b.owner}
		case "leave_steps":
			args = []any{b.tenant, records[b.tenant], "submitted", nil, nil, b.owner}
		case "annual_leave_entitlements":
			args = []any{b.tenant, b.person, leaveDay(t, 3), b.owner}
		case "public_holidays":
			args = []any{b.tenant, leaveDay(t, 4), b.owner}
		default:
			args = []any{b.tenant}
		}
		err := mlApp(t, ctx, tx, a.tenant, mlActor(b.owner), func(app pgx.Tx) error {
			_, err := app.Exec(ctx, c.sql, args...)
			return err
		})
		if code, _ := opCode(err); code != sqlstateInsufficientPrivi {
			t.Errorf("an insert into %s naming B from A's context: %v, want the policy's 42501", c.what, err)
		}
	}
}

// TestLeave00144_TheRecordAndTheStepsAreAppendOnlyForEveryRole: UPDATE and DELETE on both tables -- tappa_app holds
// neither verb (42501), the owner is refused by tappa_forbid_mutation (23001); TRUNCATE, with CASCADE too, is refused
// for the owner (23001) once the pending commit-time events are fired (55006 otherwise).
func TestLeave00144_TheRecordAndTheStepsAreAppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	record := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "sick", "pending", leaveDay(t, 0), leaveDay(t, 1)))
	leaveOwnerStep(t, ctx, tx, w.tenant, record, "approved", nil, nil, w.owner)
	for _, c := range []struct{ table, update string }{
		{"leave_records", `UPDATE leave_records SET end_date = start_date WHERE tenant_id = $1`},
		{"leave_steps", `UPDATE leave_steps SET step = 'rejected' WHERE tenant_id = $1`},
	} {
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), c.update, w.tenant), sqlstateInsufficientPrivi, "tappa_app UPDATE on "+c.table)
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), `DELETE FROM `+c.table+` WHERE tenant_id = $1`, w.tenant),
			sqlstateInsufficientPrivi, "tappa_app DELETE on "+c.table)
		opWant(t, opTry(t, ctx, tx, c.update, w.tenant), sqlstateRestrictViolation, "the owner's UPDATE on "+c.table)
		opWant(t, opTry(t, ctx, tx, `DELETE FROM `+c.table+` WHERE tenant_id = $1`, w.tenant), sqlstateRestrictViolation, "the owner's DELETE on "+c.table)
	}
	opWant(t, opTry(t, ctx, tx, `TRUNCATE leave_records CASCADE`), "55006", "PREMISE: the record's commit-time check is pending")
	aiExec(t, ctx, tx, `SET CONSTRAINTS ALL IMMEDIATE`)
	opWant(t, opTry(t, ctx, tx, `TRUNCATE leave_steps`), sqlstateRestrictViolation, "the owner's TRUNCATE of the steps")
	opWant(t, opTry(t, ctx, tx, `TRUNCATE leave_records CASCADE`), sqlstateRestrictViolation, "the owner's TRUNCATE ... CASCADE of the records")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM leave_records WHERE tenant_id = $1 AND end_date > start_date`, w.tenant); n != 1 {
		t.Errorf("%d records after the refused changes, want the one as written", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM leave_steps WHERE tenant_id = $1 AND step = 'approved'`, w.tenant); n != 1 {
		t.Errorf("%d steps after the refused changes, want the one as written", n)
	}
}

// TestLeave00144_TheChecks: every CHECK refuses its own negative (23514 on its own name; each negative breaks that one
// CHECK alone) and passes its positive control. Written as the owner, whom the tappa_app belts do not bind.
func TestLeave00144_TheChecks(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	d0, d1 := leaveDay(t, 0), leaveDay(t, 1)
	entry := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner)
	base := workHours(w.person, w.owner, "annual", "pending", d0, d0)
	plan := leaveRec{person: w.person, typ: "day_off", born: "planned", origin: "shift_plan", start: d0, end: d0, loc: w.venue, entry: entry, by: w.owner}
	with := func(r leaveRec, f func(*leaveRec)) leaveRec { f(&r); return r }
	for _, c := range []struct {
		what       string
		r          leaveRec
		constraint string
	}{
		{"a type outside the six", with(base, func(r *leaveRec) { r.typ = "holiday" }), "leave_records_type_code_known"},
		{"a reversed range", with(base, func(r *leaveRec) { r.start, r.end = d1, d0 }), "leave_records_range_ordered"},
		{"a range of 367 days", with(base, func(r *leaveRec) { r.end = planWeek(t, 2).Monday().AddDays(366).String() }), "leave_records_range_within_a_year"},
		{"an infinite start", with(base, func(r *leaveRec) { r.start = "-infinity" }), "leave_records_dates_finite"},
		{"an infinite end", with(base, func(r *leaveRec) { r.end = "infinity" }), "leave_records_dates_finite"},
		{"a born status outside the three", with(base, func(r *leaveRec) { r.born = "rejected" }), "leave_records_born_status_known"},
		{"an origin outside the two", with(base, func(r *leaveRec) { r.origin = "api" }), "leave_records_origin_known"},
		{"a two-day plan record", with(plan, func(r *leaveRec) { r.end = d1 }), "leave_records_plan_is_one_day"},
		{"a plan record with no unit", with(plan, func(r *leaveRec) { r.loc = nil }), "leave_records_plan_names_its_unit"},
		{"a plan record with no entry", with(plan, func(r *leaveRec) { r.entry = nil }), "leave_records_plan_names_its_entry"},
		{"a plan record born pending", with(plan, func(r *leaveRec) { r.born = "pending" }), "leave_records_plan_is_born_planned"},
		{"a planned Work Hours record", with(base, func(r *leaveRec) { r.born = "planned" }), "leave_records_plan_is_born_planned"},
		{"a Work Hours record naming a unit", with(base, func(r *leaveRec) { r.loc = w.venue }), "leave_records_plan_names_its_unit"},
		{"a Work Hours record naming an entry", with(base, func(r *leaveRec) { r.entry = entry }), "leave_records_plan_names_its_entry"},
		{"a department with no venue", with(base, func(r *leaveRec) { r.dep = w.department }), "leave_records_department_under_a_venue"},
	} {
		leaveWant(t, leaveTryRec(t, ctx, tx, w.tenant, c.r), sqlstateCheckViolation, c.constraint, "a record with "+c.what)
	}
	for _, c := range []struct {
		what string
		r    leaveRec
	}{
		{"one Work Hours day", base},
		{"a Work Hours range of 366 days", with(base, func(r *leaveRec) { r.end = planWeek(t, 2).Monday().AddDays(365).String() })},
		{"a one-day plan record naming its unit and entry", plan},
		{"an approved Weekly Off", with(base, func(r *leaveRec) { r.typ, r.born = "weekly_off", "approved" })},
	} {
		if err := leaveTryRec(t, ctx, tx, w.tenant, c.r); err != nil {
			t.Errorf("the control (%s): %v", c.what, err)
		}
	}

	// The steps, each on a record whose state takes the step (the lifecycle's BEFORE trigger answers first otherwise).
	pending := func() uuid.UUID {
		return leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "unpaid", "pending", d0, d0))
	}
	for _, c := range []struct {
		what       string
		step       string
		reason     any
		entry      any
		constraint string
	}{
		{"a step outside the four", "decided", nil, nil, "leave_steps_step_known"},
		{"a rejection with no reason", "rejected", nil, nil, "leave_steps_reason_on_rejection"},
		{"an approval with a reason", "approved", "Fine.", nil, "leave_steps_reason_on_rejection"},
		{"a reason of 1001 characters", "rejected", strings.Repeat("r", 1001), nil, "leave_steps_reason_length"},
		{"an empty reason", "rejected", "", nil, "leave_steps_reason_length"},
		{"a reason with a leading space", "rejected", " Too many people off.", nil, "leave_steps_reason_trimmed"},
		{"a reason with a trailing newline", "rejected", "Too many people off.\n", nil, "leave_steps_reason_trimmed"},
		{"an approval naming a plan entry", "approved", nil, entry, "leave_steps_plan_entry_on_cancel_only"},
	} {
		leaveWant(t, opTry(t, ctx, tx, leaveStepSQL, w.tenant, pending(), c.step, c.reason, c.entry, w.owner),
			sqlstateCheckViolation, c.constraint, "a step: "+c.what)
	}
	for _, c := range []struct {
		what, step string
		reason     any
	}{
		{"a rejection with a trimmed reason of 1000 characters", "rejected", strings.Repeat("r", 1000)},
		{"an approval with no reason", "approved", nil},
		{"a cancellation", "cancelled", nil},
	} {
		if err := opTry(t, ctx, tx, leaveStepSQL, w.tenant, pending(), c.step, c.reason, nil, w.owner); err != nil {
			t.Errorf("the control (%s): %v", c.what, err)
		}
	}

	// The types.
	const leaveType = `INSERT INTO leave_types (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days) VALUES ($1, $2, true, true, $3, $4)`
	for _, c := range []struct {
		what, code string
		full, half any
		constraint string
	}{
		{"a code outside the six", "holiday", nil, nil, "leave_types_code_known"},
		{"sick with no full-pay days", "sick", nil, 10, "leave_types_days_on_limited_types"},
		{"maternity with no half-pay days", "maternity", 98, nil, "leave_types_days_on_limited_types"},
		{"annual with full-pay days", "annual", 5, nil, "leave_types_days_on_limited_types"},
		{"unpaid with half-pay days", "unpaid", nil, 5, "leave_types_days_on_limited_types"},
		{"367 full-pay days", "sick", 367, 0, "leave_types_days_in_range"},
		{"a negative half-pay count", "maternity", 0, -1, "leave_types_days_in_range"},
	} {
		leaveWant(t, opTry(t, ctx, tx, leaveType, w.tenant, c.code, c.full, c.half), sqlstateCheckViolation, c.constraint, "a type: "+c.what)
	}
	for _, c := range []struct {
		code       string
		full, half any
	}{
		{"weekly_off", nil, nil}, {"day_off", nil, nil}, {"annual", nil, nil}, {"unpaid", nil, nil}, {"sick", 366, 0}, {"maternity", 0, 366},
	} {
		if err := opTry(t, ctx, tx, leaveType, w.tenant, c.code, c.full, c.half); err != nil {
			t.Errorf("the control (the %s type): %v", c.code, err)
		}
	}

	// The settings.
	const settings = `INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
	                  VALUES ($1, $2, $3, $4, $5, true)`
	for _, c := range []struct {
		what                         string
		divisor, offs, annual, amber int
		constraint                   string
	}{
		{"a divisor of 0", 0, 1, 24, 5, "hr_settings_leave_divisor_range"},
		{"a divisor of 8", 8, 1, 24, 5, "hr_settings_leave_divisor_range"},
		{"a weekly-off cap of 8", 6, 8, 24, 5, "hr_settings_weekly_off_cap_range"},
		{"367 annual days", 6, 1, 367, 5, "hr_settings_annual_default_days_range"},
		{"a negative amber threshold", 6, 1, 24, -1, "hr_settings_badge_amber_days_range"},
	} {
		leaveWant(t, opTry(t, ctx, tx, settings, w.tenant, c.divisor, c.offs, c.annual, c.amber), sqlstateCheckViolation, c.constraint, "the settings: "+c.what)
	}
	if err := opTry(t, ctx, tx, settings, w.tenant, 7, 0, 366, 0); err != nil {
		t.Errorf("the control (the settings at their edges): %v", err)
	}
	opWant(t, opTry(t, ctx, tx, `INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days)
	                             VALUES ($1, 6, 1, 24, 5)`, w.tenant), sqlstateNotNullViolation, "the settings with no holiday credit (no column has a default)")

	// The entitlement.
	const entitlement = `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, $3, $4::date, $5)`
	leaveWant(t, opTry(t, ctx, tx, entitlement, w.tenant, w.person, 367, d0, w.owner), sqlstateCheckViolation,
		"annual_leave_entitlements_days_range", "an entitlement of 367 days")
	leaveWant(t, opTry(t, ctx, tx, entitlement, w.tenant, w.person, 24, "infinity", w.owner), sqlstateCheckViolation,
		"annual_leave_entitlements_effective_from_finite", "an entitlement from infinity")
	if err := opTry(t, ctx, tx, entitlement, w.tenant, w.person, 366, d0, w.owner); err != nil {
		t.Errorf("the control (an entitlement of 366 days): %v", err)
	}

	// The holiday.
	const holiday = `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by) VALUES ($1, $2::date, $3, $4, true, $5)`
	for _, c := range []struct {
		what, day, name, kind, constraint string
	}{
		{"a name of 101 characters", d0, strings.Repeat("n", 101), "national", "public_holidays_name_length"},
		{"no name", d0, "", "national", "public_holidays_name_length"},
		{"a leading space", d0, " Freedom Day", "national", "public_holidays_name_trimmed"},
		{"a kind outside the four", d0, "Freedom Day", "civic", "public_holidays_kind_known"},
		{"an infinite date", "infinity", "Freedom Day", "national", "public_holidays_date_finite"},
	} {
		leaveWant(t, opTry(t, ctx, tx, holiday, w.tenant, c.day, c.name, c.kind, w.owner), sqlstateCheckViolation, c.constraint, "a holiday with "+c.what)
	}
	for i, kind := range []string{"national", "religious", "public", "in_lieu"} {
		name := strings.Repeat("n", 100)
		if err := opTry(t, ctx, tx, holiday, w.tenant, leaveDay(t, 2+i), name, kind, w.owner); err != nil {
			t.Errorf("the control (a %s holiday named in 100 characters): %v", kind, err)
		}
	}
	opWant(t, opTry(t, ctx, tx, holiday, w.tenant, leaveDay(t, 2), "Again", "national", w.owner), sqlstateUniqueViolation,
		"a second live holiday on the same day")
}

// leaveTryRec is leaveInsert in a savepoint that is always rolled back.
func leaveTryRec(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, r leaveRec) error {
	t.Helper()
	var err error
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		_, err = leaveInsert(ctx, sp, tenant, r)
	})
	return err
}

// ------------------------------------------------------------------ the lifecycle --

// TestLeave00144_TheLifecycle (choice 2's table, the BEFORE INSERT belt of choice 5, every role): every allowed
// transition is accepted -- planned -> submitted, planned -> approved, pending -> approved, pending -> rejected and a
// cancellation from planned, pending and approved -- and every other one is TL002 on leave_steps_follow_the_lifecycle:
// an approval after a rejection, a submission after an approval, anything after a cancellation, a rejection of a
// planned record. The same transition twice is the unique key's (23505). A step naming no record of its business, in
// that business's context, is refused by the belt as the key would (23503).
func TestLeave00144_TheLifecycle(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	day := 0
	planned := func() uuid.UUID {
		day++
		r, _ := leavePlanned(t, ctx, tx, w, w.person, "annual", leaveDay(t, day%7), w.owner)
		return r
	}
	pending := func() uuid.UUID {
		day++
		return leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", leaveDay(t, 7+day), leaveDay(t, 7+day)))
	}
	step := func(record uuid.UUID, step string) error {
		var reason any
		if step == "rejected" {
			reason = "Too many people off."
		}
		return opTry(t, ctx, tx, leaveStepSQL, w.tenant, record, step, reason, nil, w.owner)
	}
	pass := func(err error, what string) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v, want it to pass", what, err)
		}
	}
	lifecycle := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateLeaveLifecycle, "leave_steps_follow_the_lifecycle", what)
	}

	r := planned()
	pass(step(r, "submitted"), "planned -> submitted")
	pass(step(r, "approved"), "pending -> approved")
	pass(step(r, "cancelled"), "approved -> cancelled")
	pass(step(planned(), "approved"), "planned -> approved")
	pass(step(planned(), "cancelled"), "planned -> cancelled")
	p := pending()
	pass(step(p, "rejected"), "pending -> rejected")
	pass(step(pending(), "cancelled"), "pending -> cancelled")

	lifecycle(step(p, "approved"), "an approval after a rejection")
	lifecycle(step(p, "cancelled"), "a cancellation after a rejection")
	a := pending()
	pass(step(a, "approved"), "PREMISE: an approval")
	lifecycle(step(a, "submitted"), "a submission after an approval")
	lifecycle(step(a, "rejected"), "a rejection after an approval")
	c := pending()
	pass(step(c, "cancelled"), "PREMISE: a cancellation")
	for _, next := range []string{"submitted", "approved", "rejected"} {
		lifecycle(step(c, next), next+" after a cancellation")
	}
	lifecycle(step(planned(), "rejected"), "a rejection of a planned record")
	lifecycle(step(pending(), "submitted"), "a submission of a pending record")

	opWant(t, step(a, "approved"), sqlstateUniqueViolation, "a second approval (the unique key, ADR 0009)")
	opWant(t, step(c, "cancelled"), sqlstateUniqueViolation, "a second cancellation")

	leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, uuid.New(), "cancelled", nil, nil, w.owner),
		sqlstateForeignKeyViolation, "leave_steps_record_fk", "a step naming no record of the business, in its context")
}

// ------------------------------------------------------- one live record a day --

// TestLeave00144_OneLiveRecordADay (choice 4's belt, every role, at commit): a record overlapping another live record
// of the person is TL001 on leave_one_live_record_a_day when the commit-time check fires; a record overlapping a
// rejected or a cancelled record, a record of another day and the same day of another person pass; a record cancelled
// in its own transaction is not checked. The check fires here with SET CONSTRAINTS ... IMMEDIATE in a savepoint, and by
// two REAL commits in TestLeave00144_TwoWritersOfOneDayCommitOnce.
func TestLeave00144_OneLiveRecordADay(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	other := mlEmployee(t, ctx, tx, w.tenant, w.venue)
	d0, d1, d2 := leaveDay(t, 0), leaveDay(t, 1), leaveDay(t, 2)
	const deferIt = `SET CONSTRAINTS leave_one_live_record_a_day DEFERRED`
	// The savepoint saves the deferral first: a SET CONSTRAINTS made in a RELEASED inner savepoint (opTry's) is
	// otherwise kept by the outer rollback (M17-12's correction).
	check := func(body func(sp pgx.Tx)) error {
		var err error
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, deferIt)
			body(sp)
			err = opTry(t, ctx, sp, `SET CONSTRAINTS leave_one_live_record_a_day IMMEDIATE`)
			aiExec(t, ctx, sp, deferIt)
		})
		return err
	}
	live := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "sick", "approved", d0, d1))
	aiExec(t, ctx, tx, `SET CONSTRAINTS leave_one_live_record_a_day IMMEDIATE`)
	aiExec(t, ctx, tx, deferIt)

	leaveWant(t, check(func(sp pgx.Tx) {
		leaveOwnerRec(t, ctx, sp, w.tenant, workHours(w.person, w.owner, "annual", "pending", d1, d2))
	}), sqlstateLeaveOverlap, "leave_one_live_record_a_day", "a record overlapping a live one by a day")
	leaveWant(t, check(func(sp pgx.Tx) {
		leavePlanned(t, ctx, sp, w, w.person, "day_off", d0, w.owner)
	}), sqlstateLeaveOverlap, "leave_one_live_record_a_day", "a planned label on a day of a live record")
	for _, c := range []struct {
		what string
		body func(sp pgx.Tx)
	}{
		{"the next day", func(sp pgx.Tx) {
			leaveOwnerRec(t, ctx, sp, w.tenant, workHours(w.person, w.owner, "annual", "pending", d2, d2))
		}},
		{"the same days of another person", func(sp pgx.Tx) {
			leaveOwnerRec(t, ctx, sp, w.tenant, workHours(other, w.owner, "annual", "pending", d0, d1))
		}},
		{"a record cancelled in its own transaction", func(sp pgx.Tx) {
			r := leaveOwnerRec(t, ctx, sp, w.tenant, workHours(w.person, w.owner, "annual", "pending", d0, d0))
			leaveOwnerStep(t, ctx, sp, w.tenant, r, "cancelled", nil, nil, w.owner)
		}},
	} {
		if err := check(c.body); err != nil {
			t.Errorf("the control (%s): %v", c.what, err)
		}
	}
	// A cancelled record frees its days.
	if err := check(func(sp pgx.Tx) {
		leaveOwnerStep(t, ctx, sp, w.tenant, live, "cancelled", nil, nil, w.owner)
		leaveOwnerRec(t, ctx, sp, w.tenant, workHours(w.person, w.owner, "annual", "pending", d0, d1))
	}); err != nil {
		t.Errorf("a record over a cancelled one: %v, want it to pass", err)
	}
	// A rejected record frees its days: a pending one, rejected, then a new record over it.
	if err := check(func(sp pgx.Tx) {
		r := leaveOwnerRec(t, ctx, sp, w.tenant, workHours(other, w.owner, "annual", "pending", d2, d2))
		leaveOwnerStep(t, ctx, sp, w.tenant, r, "rejected", "No.", nil, w.owner)
		leaveOwnerRec(t, ctx, sp, w.tenant, workHours(other, w.owner, "day_off", "approved", d2, d2))
	}); err != nil {
		t.Errorf("a record over a rejected one: %v, want it to pass", err)
	}
}

// leaveContextGuard is the commit-time belts' context check as 00144 writes it (the mutation below turns it off).
const leaveContextGuard = `IF NEW.tenant_id IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid
       AND NOT EXISTS`

// TestLeave00144_TheCommitTimeBeltsReadInTheRowsOwnBusiness (security round 2): the two commit-time belts read through
// RLS, and at commit tappa_app's context may be empty or another business's (WithTenantIn switches it inside one
// transaction). Each refuses then -- leave_checked_in_its_own_business, 42501 -- instead of seeing nothing and passing:
//   - one live record a day: tappa_app's record overlapping a live one, checked at commit with no context and with
//     another business's -> refused; in its own business's context -> TL001 (the CONTROL);
//   - the plan lock: tappa_app's plan record and plan cancellation of an open week, checked at commit with no context and
//     with another's -> refused; in its own -> passes (the CONTROL).
//
// MUTATION: one live record a day without the check -- with no context the overlap passes unseen (the finding).
// The INSERT-time belts need no check of their own: INSERT-time readers refuse on an empty read (fail closed).
func TestLeave00144_TheCommitTimeBeltsReadInTheRowsOwnBusiness(t *testing.T) {
	ctx, tx := opTx(t)
	w, b := leaveNewWorld(t, ctx, tx), leaveNewWorld(t, ctx, tx)
	d0 := leaveDay(t, 0)
	const deferAll = `SET CONSTRAINTS leave_one_live_record_a_day, leave_records_week_is_still_open, leave_steps_week_is_still_open DEFERRED`
	// fire checks the named deferred constraint now, as tappa_app in tenant's context (uuid.Nil: none). A refused fire
	// puts the event back (its savepoint aborts); every savepoint below saves the deferral first, so a passing fire's
	// IMMEDIATE does not outlive it (M17-12's correction).
	fire := func(q pgx.Tx, tenant uuid.UUID, name string) error {
		return aiApp(t, ctx, q, tenant, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, `SET CONSTRAINTS `+name+` IMMEDIATE`)
			return err
		})
	}
	blind := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateInsufficientPrivi, "leave_checked_in_its_own_business", what)
	}
	overlap := func(sp pgx.Tx) {
		aiExec(t, ctx, sp, deferAll)
		leaveOwnerRec(t, ctx, sp, w.tenant, workHours(w.person, w.owner, "sick", "approved", d0, d0))
		aiExec(t, ctx, sp, `SET CONSTRAINTS leave_one_live_record_a_day IMMEDIATE`)
		aiExec(t, ctx, sp, deferAll)
		if err := planAppExec(t, ctx, sp, w.tenant, w.owner, leaveRecordSQL, w.tenant, w.person, "annual", d0, d0, "pending", "work_hours",
			nil, nil, nil, w.owner); err != nil {
			t.Fatalf("PREMISE: tappa_app's overlapping record (the belt is at commit): %v", err)
		}
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		overlap(sp)
		blind(fire(sp, uuid.Nil, "leave_one_live_record_a_day"), "the overlap checked at commit with no context")
		blind(fire(sp, b.tenant, "leave_one_live_record_a_day"), "the overlap checked at commit in another business's context")
		leaveWant(t, fire(sp, w.tenant, "leave_one_live_record_a_day"), sqlstateLeaveOverlap, "leave_one_live_record_a_day",
			"CONTROL: the overlap checked at commit in its own business's context")
		aiExec(t, ctx, sp, deferAll)
	})
	t.Run("mutation: no context check", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, deferAll)
			aiExec(t, ctx, sp, mlMutate(t, mlFunction(t, leaveFile, "leave_one_live_record_a_day"), leaveContextGuard, "IF false AND NOT EXISTS"))
			overlap(sp)
			if err := fire(sp, uuid.Nil, "leave_one_live_record_a_day"); err != nil {
				t.Errorf("under the mutant the overlap with no context: %v, want it to pass unseen (the finding the check closes)", err)
			}
			aiExec(t, ctx, sp, deferAll)
		})
	})

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, deferAll)
		open := planWeek(t, 2).Monday().String()
		entry := leaveEntry(t, ctx, sp, w.tenant, w.venue, nil, w.owner)
		var record uuid.UUID
		if err := planApp(t, ctx, sp, w.tenant, w.owner, func(app pgx.Tx) error {
			var err error
			record, err = leaveInsert(ctx, app, w.tenant, leaveRec{person: w.person, typ: "day_off", born: "planned", origin: "shift_plan",
				start: open, end: open, loc: w.venue, entry: entry, by: w.owner})
			return err
		}); err != nil {
			t.Fatalf("PREMISE: tappa_app's plan record of an open week: %v", err)
		}
		cancel := leaveEntry(t, ctx, sp, w.tenant, w.venue, nil, w.owner)
		if err := planAppExec(t, ctx, sp, w.tenant, w.owner, leaveStepSQL, w.tenant, record, "cancelled", nil, cancel, w.owner); err != nil {
			t.Fatalf("PREMISE: tappa_app's plan cancellation of an open week: %v", err)
		}
		for _, name := range []string{"leave_records_week_is_still_open", "leave_steps_week_is_still_open"} {
			blind(fire(sp, uuid.Nil, name), name+" at commit with no context")
			blind(fire(sp, b.tenant, name), name+" at commit in another business's context")
		}
		for _, name := range []string{"leave_records_week_is_still_open", "leave_steps_week_is_still_open"} {
			if err := fire(sp, w.tenant, name); err != nil {
				t.Errorf("CONTROL: %s at commit in its own business's context: %v", name, err)
			}
		}
		aiExec(t, ctx, sp, deferAll)
	})
}

// leaveCommittedWorld commits a business (leaveNewWorld) on the owner connection and returns it: the cases that need
// two sessions or a real commit.
func leaveCommittedWorld(t *testing.T, ctx context.Context, owner *pgx.Conn) leaveWorld {
	t.Helper()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	w := leaveNewWorld(t, ctx, tx)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit the world: %v", err)
	}
	return w
}

// leaveConns are the owner and application connection strings, or a skip.
func leaveConns(t *testing.T) (appDSN, ownerDSN string) {
	t.Helper()
	appDSN, ownerDSN = os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	return appDSN, ownerDSN
}

// leaveAppTx opens tappa_app's READ COMMITTED transaction (the product's isolation) in tenant's context with actor
// marked.
func leaveAppTx(t *testing.T, ctx context.Context, appDSN string, tenant, actor uuid.UUID) pgx.Tx {
	t.Helper()
	c, err := pgx.Connect(ctx, appDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		tenant.String(), actor.String()); err != nil {
		t.Fatal(err)
	}
	return tx
}

// TestLeave00144_TwoWritersOfOneDayCommitOnce (choice 4, the acceptance criterion): writers that skip Go's leave lock
// write the same person's same day in N concurrent READ COMMITTED transactions of tappa_app; each INSERT passes (the
// belt is at commit), and EXACTLY ONE commit succeeds -- every other is TL001 on leave_one_live_record_a_day. The
// first case is two writers in turn (the second's commit sees the first), the second N goroutines (-race).
func TestLeave00144_TwoWritersOfOneDayCommitOnce(t *testing.T) {
	appDSN, ownerDSN := leaveConns(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })

	t.Run("two in turn", func(t *testing.T) {
		w := leaveCommittedWorld(t, ctx, owner)
		first, second := leaveAppTx(t, ctx, appDSN, w.tenant, w.owner), leaveAppTx(t, ctx, appDSN, w.tenant, w.owner)
		day := leaveDay(t, 0)
		for i, tx := range []pgx.Tx{first, second} {
			if _, err := leaveInsert(ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", day, day)); err != nil {
				t.Fatalf("writer %d's INSERT: %v", i, err)
			}
		}
		if err := first.Commit(ctx); err != nil {
			t.Fatalf("the first commit: %v", err)
		}
		leaveWant(t, second.Commit(ctx), sqlstateLeaveOverlap, "leave_one_live_record_a_day", "the second commit of the same day")
	})

	t.Run("N goroutines", func(t *testing.T) {
		const n = 8
		w := leaveCommittedWorld(t, ctx, owner)
		day := leaveDay(t, 1)
		txs := make([]pgx.Tx, n)
		for i := range txs {
			txs[i] = leaveAppTx(t, ctx, appDSN, w.tenant, w.owner)
		}
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range txs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if _, err := leaveInsert(ctx, txs[i], w.tenant, workHours(w.person, w.owner, "annual", "pending", day, day)); err != nil {
					errs[i] = fmt.Errorf("insert: %w", err)
					_ = txs[i].Rollback(ctx)
					return
				}
				errs[i] = txs[i].Commit(ctx)
			}(i)
		}
		wg.Wait()
		committed := 0
		for i, err := range errs {
			switch code, _ := opCode(err); {
			case err == nil:
				committed++
			case code == sqlstateLeaveOverlap:
			default:
				t.Errorf("writer %d: %v, want a commit or TL001", i, err)
			}
		}
		if committed != 1 {
			t.Errorf("%d of %d writers committed the same day, want exactly 1", committed, n)
		}
		if got := opInt(t, ctx, owner, `SELECT count(*) FROM leave_records WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, w.person); got != 1 {
			t.Errorf("%d records of the day are stored, want 1", got)
		}
	})
}

// ------------------------------------------------------------ the writer belts --

// TestLeave00144_ALinkedManagerWritesNoRealLeaveOfTheirOwnRow (choice 6, ADR 0037; the tappa_app session alone): a
// manager linked to the person is refused (42501, leave_not_on_own_row) a real leave of their own row -- a pending and
// an approved birth, a submission, an approval, a rejection, the cancellation of a pending and of an approved record, an
// annual entitlement and its deletion (R4-D1: the deletion is an UPDATE of deleted_by). Their own planned label and
// the cancellation of a planned record pass; the same manager's leave of another person passes; an owner linked to
// their own row writes it (the owner passes; the stamp is M17-22's audit detail).
func TestLeave00144_ALinkedManagerWritesNoRealLeaveOfTheirOwnRow(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	h := w.manager(t, ctx, tx, "all", "active")
	mlLink(t, ctx, tx, w.person, h)
	other := mlEmployee(t, ctx, tx, w.tenant, w.venue)
	own := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateInsufficientPrivi, "leave_not_on_own_row", what)
	}
	d := func(n int) string { return leaveDay(t, n) }

	own(leaveAppRec(t, ctx, tx, w.tenant, h, workHours(w.person, h, "annual", "pending", d(0), d(0))), "a pending annual birth of their own row")
	own(leaveAppRec(t, ctx, tx, w.tenant, h, workHours(w.person, h, "weekly_off", "approved", d(0), d(0))), "an approved Weekly Off birth of their own row")
	ownPlan := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, h)
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, h, leaveRec{person: w.person, typ: "sick", born: "planned", origin: "shift_plan",
		start: d(1), end: d(1), loc: w.venue, entry: ownPlan, by: h}), "their own planned label")
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, h, workHours(other, h, "annual", "approved", d(0), d(0))), "CONTROL: their leave of another person")

	plannedRec, _ := leavePlanned(t, ctx, tx, w, w.person, "annual", d(2), w.owner)
	pendingRec := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", d(3), d(3)))
	approvedRec := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "approved", d(4), d(4)))
	own(leaveAppStep(t, ctx, tx, w.tenant, h, plannedRec, "submitted", nil, nil, h), "a submission of their own planned label")
	own(leaveAppStep(t, ctx, tx, w.tenant, h, plannedRec, "approved", nil, nil, h), "an approval of their own planned label")
	own(leaveAppStep(t, ctx, tx, w.tenant, h, pendingRec, "approved", nil, nil, h), "an approval of their own pending leave")
	own(leaveAppStep(t, ctx, tx, w.tenant, h, pendingRec, "rejected", "No.", nil, h), "a rejection of their own pending leave")
	own(leaveAppStep(t, ctx, tx, w.tenant, h, pendingRec, "cancelled", nil, nil, h), "a cancellation of their own pending leave")
	own(leaveAppStep(t, ctx, tx, w.tenant, h, approvedRec, "cancelled", nil, nil, h), "a cancellation of their own approved leave")
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, h, plannedRec, "cancelled", nil, nil, h), "a cancellation of their own planned label")

	const entitlement = `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 24, $3::date, $4)`
	own(mlExec(t, ctx, tx, w.tenant, mlActor(h), entitlement, w.tenant, w.person, d(0), h), "an annual entitlement of their own row")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), entitlement, w.tenant, other, d(0), h), "CONTROL: an entitlement of another person")
	var ent, otherEnt uuid.UUID
	if err := tx.QueryRow(ctx, entitlement+` RETURNING id`, w.tenant, w.person, d(0), w.owner).Scan(&ent); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, entitlement+` RETURNING id`, w.tenant, other, d(0), w.owner).Scan(&otherEnt); err != nil {
		t.Fatal(err)
	}
	const deletion = `UPDATE annual_leave_entitlements SET deleted_by = $2 WHERE id = $1`
	own(mlExec(t, ctx, tx, w.tenant, mlActor(h), deletion, ent, h), "the deletion of their own annual entitlement (R4-D1)")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), deletion, otherEnt, h), "CONTROL: the deletion of another person's entitlement")

	// The owner linked to their own row writes it.
	eo := mlEmployee(t, ctx, tx, w.tenant, w.venue)
	mlLink(t, ctx, tx, eo, w.owner)
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.owner, workHours(eo, w.owner, "annual", "approved", d(0), d(0))), "the owner's approved leave of their own row")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), entitlement, w.tenant, eo, d(0), w.owner), "the owner's entitlement of their own row")
}

// TestLeave00144_AWriteFromThePanelNamesTheTransactionsActor (choice 7): in the tappa_app session, a record, a step, an
// entitlement, its deletion, a holiday and its deletion whose writer is not the transaction's marked actor -- no
// marker, or another admin -- are 42501; the owner's session writes them unmarked (seed and fixtures). A holiday's
// rename names no actor (its trail is M17-24's audit row).
func TestLeave00144_AWriteFromThePanelNamesTheTransactionsActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	colleague := w.manager(t, ctx, tx, "all", "active")
	d0 := leaveDay(t, 0)
	record := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", d0, d0))
	var ent, hol uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by)
	                            VALUES ($1, $2, 24, $3::date, $4) RETURNING id`, w.tenant, w.person, d0, w.owner).Scan(&ent); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
	                            VALUES ($1, $2::date, 'Freedom Day', 'national', true, $3) RETURNING id`, w.tenant, d0, w.owner).Scan(&hol); err != nil {
		t.Fatal(err)
	}
	writes := []struct {
		what, sql string
		args      []any
	}{
		{"a record", leaveRecordSQL, []any{w.tenant, w.person, "annual", leaveDay(t, 1), leaveDay(t, 1), "pending", "work_hours", nil, nil, nil, w.owner}},
		{"a step", leaveStepSQL, []any{w.tenant, record, "cancelled", nil, nil, w.owner}},
		{"an entitlement", `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 20, $3::date, $4)`,
			[]any{w.tenant, w.person, d0, w.owner}},
		{"an entitlement's deletion", `UPDATE annual_leave_entitlements SET deleted_by = $2 WHERE id = $1`, []any{ent, w.owner}},
		{"a holiday", `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by) VALUES ($1, $2::date, 'Workers Day', 'national', true, $3)`,
			[]any{w.tenant, leaveDay(t, 1), w.owner}},
		{"a holiday's deletion", `UPDATE public_holidays SET deleted_by = $2 WHERE id = $1`, []any{hol, w.owner}},
	}
	for _, c := range writes {
		leaveActorRefused(t, mlExec(t, ctx, tx, w.tenant, mlMark{}, c.sql, c.args...), c.what+", unmarked")
		leaveActorRefused(t, mlExec(t, ctx, tx, w.tenant, mlActor(colleague), c.sql, c.args...), c.what+", another admin marked")
		mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), c.sql, c.args...), "CONTROL: "+c.what+", its writer marked")
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if err := opTry(t, ctx, sp, c.sql, c.args...); err != nil {
				t.Errorf("the owner's session, unmarked, writing %s: %v", c.what, err)
			}
		})
	}
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlMark{}, `UPDATE public_holidays SET name = 'Freedom Day (observed)' WHERE id = $1`, hol),
		"a holiday's rename names no actor")
}

// TestLeave00144_ADeletionIsOnceAndAHolidayKeepsItsDay (the stamps, every role): an entitlement and a holiday are born
// live; the first deleted_by stamps deleted_at from the trigger's clock; a second deletion is refused; an
// entitlement's other changes are refused; a holiday's date, business and writer never move, its name, kind and paid
// do; a named deleted_at is refused.
func TestLeave00144_ADeletionIsOnceAndAHolidayKeepsItsDay(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	colleague := w.manager(t, ctx, tx, "all", "active")
	d0 := leaveDay(t, 0)
	leaveWant(t, opTry(t, ctx, tx, `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by, deleted_by)
	                                 VALUES ($1, $2, 24, $3::date, $4, $4)`, w.tenant, w.person, d0, w.owner),
		sqlstateCheckViolation, "annual_leave_entitlements_born_live", "an entitlement born deleted")
	var ent uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by)
	                            VALUES ($1, $2, 24, $3::date, $4) RETURNING id`, w.tenant, w.person, d0, w.owner).Scan(&ent); err != nil {
		t.Fatal(err)
	}
	leaveWant(t, opTry(t, ctx, tx, `UPDATE annual_leave_entitlements SET days = 25 WHERE id = $1`, ent),
		sqlstateCheckViolation, "annual_leave_entitlements_only_a_deletion", "an entitlement's days changed")
	leaveWant(t, opTry(t, ctx, tx, `UPDATE annual_leave_entitlements SET deleted_by = $2, deleted_at = now() WHERE id = $1`, ent, w.owner),
		sqlstateCheckViolation, "annual_leave_entitlements_only_a_deletion", "a named deleted_at")
	before := time.Now().Add(-time.Minute)
	if err := opTry(t, ctx, tx, `UPDATE annual_leave_entitlements SET deleted_by = $2 WHERE id = $1`, ent, w.owner); err != nil {
		t.Fatalf("the deletion: %v", err)
	}
	var at *time.Time
	if err := tx.QueryRow(ctx, `SELECT deleted_at FROM annual_leave_entitlements WHERE id = $1`, ent).Scan(&at); err != nil || at == nil || at.Before(before) {
		t.Fatalf("the deletion's time: %v (%v), want the trigger's clock", at, err)
	}
	leaveWant(t, opTry(t, ctx, tx, `UPDATE annual_leave_entitlements SET deleted_by = $2 WHERE id = $1`, ent, colleague),
		sqlstateCheckViolation, "annual_leave_entitlements_deleted_once", "a second deletion")

	var hol uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
	                            VALUES ($1, $2::date, 'Freedom Day', 'national', true, $3) RETURNING id`, w.tenant, d0, w.owner).Scan(&hol); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, sql string }{
		{"its date", `UPDATE public_holidays SET holiday_date = holiday_date + 1 WHERE id = $1 AND $2::uuid IS NOT NULL`},
		{"its writer", `UPDATE public_holidays SET created_by = $2 WHERE id = $1`},
		{"its created_at", `UPDATE public_holidays SET created_at = created_at - interval '1 day' WHERE id = $1 AND $2::uuid IS NOT NULL`},
		{"a named deleted_at", `UPDATE public_holidays SET deleted_at = now() WHERE id = $1 AND $2::uuid IS NOT NULL`},
	} {
		leaveWant(t, opTry(t, ctx, tx, c.sql, hol, colleague), sqlstateCheckViolation, "public_holidays_keep_their_day", "a holiday's change of "+c.what)
	}
	if err := opTry(t, ctx, tx, `UPDATE public_holidays SET name = 'Freedom Day (observed)', kind = 'in_lieu', paid = false WHERE id = $1`, hol); err != nil {
		t.Errorf("the control (a holiday's name, kind and paid changed): %v", err)
	}
	if err := opTry(t, ctx, tx, `UPDATE public_holidays SET deleted_by = $2 WHERE id = $1`, hol, w.owner); err != nil {
		t.Fatalf("the holiday's deletion: %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM public_holidays WHERE id = $1 AND deleted_at IS NOT NULL`, hol); n != 1 {
		t.Error("the holiday's deletion did not stamp deleted_at")
	}
	leaveWant(t, opTry(t, ctx, tx, `UPDATE public_holidays SET name = 'Again' WHERE id = $1`, hol),
		sqlstateCheckViolation, "public_holidays_deleted_once", "an edit of a deleted holiday")
	if err := opTry(t, ctx, tx, `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
	                             VALUES ($1, $2::date, 'Freedom Day', 'national', true, $3)`, w.tenant, d0, w.owner); err != nil {
		t.Errorf("the control (a deleted holiday frees its day): %v", err)
	}
}

// ------------------------------------------------------------------ the plan --

// TestLeave00144_ALockedWeekTakesNoPlanLeave (choice 8; the tappa_app session alone): a plan record, and a plan's
// cancellation (a step naming a plan entry), of last week or this week is TS001 on shift_plan_week_is_open -- 00142's
// SQLSTATE and name, so M17-23 maps one error; the open week takes both. A Work Hours record of a past day passes (its
// lock is M17-31's), and the owner's session writes a locked week's plan record (choice 7).
func TestLeave00144_ALockedWeekTakesNoPlanLeave(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	locked := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateWeekLocked, "shift_plan_week_is_open", what)
	}
	plan := func(day string) leaveRec {
		entry := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner)
		return leaveRec{person: w.person, typ: "day_off", born: "planned", origin: "shift_plan", start: day, end: day, loc: w.venue, entry: entry, by: w.owner}
	}
	for _, c := range []struct {
		what string
		week int
	}{{"last week", -1}, {"this week", 0}} {
		day := planWeek(t, c.week).Sunday().String()
		locked(leaveAppRec(t, ctx, tx, w.tenant, w.owner, plan(day)), "a plan record of "+c.what)
		r := leaveOwnerRec(t, ctx, tx, w.tenant, plan(day))
		cancel := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner)
		locked(leaveAppStep(t, ctx, tx, w.tenant, w.owner, r, "cancelled", nil, cancel, w.owner), "a plan's cancellation of "+c.what)
		mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, r, "cancelled", nil, nil, w.owner),
			"CONTROL: a cancellation of "+c.what+" naming no plan entry (Work Hours' path)")
	}
	open := planWeek(t, 2).Monday().String()
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.owner, plan(open)), "a plan record of an open week")
	r := leaveOwnerRec(t, ctx, tx, w.tenant, plan(open))
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, r, "cancelled", nil, leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner), w.owner),
		"a plan's cancellation of an open week")
	past := planWeek(t, -2).Monday().String()
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.owner, workHours(w.person, w.owner, "sick", "approved", past, past)), "a Work Hours record of a past day")
	if _, err := leaveInsert(ctx, tx, w.tenant, plan(planWeek(t, 0).Monday().String())); err != nil {
		t.Errorf("the owner's session writing a locked week's plan record: %v", err)
	}
}

// TestLeave00144_TheWeekIsMeasuredAgainAtCommit (choice 8, 00143's lesson): the commit-time twins run the measurement
// once more. The clock is not the test's to move, so the case is built the other way round (00143's test): the locked
// week's row is written where the INSERT-time belt does not bind (the owner) and the deferred check is fired as
// tappa_app -- SET CONSTRAINTS ... IMMEDIATE in a savepoint, and a REAL commit on a connection of its own. Each is
// TS001; the controls: the same fire as the owner passes, and tappa_app's row of an open week passes.
func TestLeave00144_TheWeekIsMeasuredAgainAtCommit(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	locked := planWeek(t, 0).Monday().String()
	want := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateWeekLocked, "shift_plan_week_is_open", what)
	}
	// A SET CONSTRAINTS made in a savepoint that is RELEASED outlives the rollback around it (M17-12's correction), so
	// every savepoint below puts the two back to DEFERRED before it ends.
	const deferBoth = `SET CONSTRAINTS leave_records_week_is_still_open, leave_steps_week_is_still_open DEFERRED`
	fireAsApp := func(name string) error {
		return planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, `SET CONSTRAINTS `+name+` IMMEDIATE`)
			return err
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, deferBoth)
		leavePlanned(t, ctx, sp, w, w.person, "day_off", locked, w.owner)
		want(fireAsApp("leave_records_week_is_still_open"), "a locked week's plan record, checked as tappa_app at commit")
		if err := opTry(t, ctx, sp, `SET CONSTRAINTS leave_records_week_is_still_open IMMEDIATE`); err != nil {
			t.Errorf("the control (the same record, checked as the owner): %v", err)
		}
		aiExec(t, ctx, sp, deferBoth)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, deferBoth)
		r, _ := leavePlanned(t, ctx, sp, w, w.person, "day_off", locked, w.owner)
		leaveOwnerStep(t, ctx, sp, w.tenant, r, "cancelled", nil, leaveEntry(t, ctx, sp, w.tenant, w.venue, nil, w.owner), w.owner)
		want(fireAsApp("leave_steps_week_is_still_open"), "a locked week's plan cancellation, checked as tappa_app at commit")
		aiExec(t, ctx, sp, deferBoth)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, deferBoth)
		entry := leaveEntry(t, ctx, sp, w.tenant, w.venue, nil, w.owner)
		if err := planApp(t, ctx, sp, w.tenant, w.owner, func(app pgx.Tx) error {
			open := planWeek(t, 2).Monday().String()
			if _, err := leaveInsert(ctx, app, w.tenant, leaveRec{person: w.person, typ: "day_off", born: "planned", origin: "shift_plan",
				start: open, end: open, loc: w.venue, entry: entry, by: w.owner}); err != nil {
				return err
			}
			if _, err := app.Exec(ctx, `SET CONSTRAINTS leave_records_week_is_still_open IMMEDIATE`); err != nil {
				return err
			}
			_, err := app.Exec(ctx, deferBoth)
			return err
		}); err != nil {
			t.Errorf("the control (tappa_app's plan record of an open week, checked at commit): %v", err)
		}
		aiExec(t, ctx, sp, deferBoth)
	})

	conn, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	}()
	committing, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rw := leaveNewWorld(t, ctx, committing)
	leavePlanned(t, ctx, committing, rw, rw.person, "day_off", locked, rw.owner)
	aiExec(t, ctx, committing, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
	aiExec(t, ctx, committing, `SELECT set_config('app.tenant_id', $1, true)`, rw.tenant.String())
	want(committing.Commit(ctx), "a real commit, as tappa_app, of a locked week's plan record")
	var left int64
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, rw.tenant).Scan(&left); err != nil || left != 0 {
		t.Errorf("the refused commit left its fixture behind (%d tenant rows, %v)", left, err)
	}
}

// TestLeave00144_APlanEntryFitsItsRecord (every role): a record's or a step's plan entry is a parent (replace, copy or
// template) of shift_log, of the same business and writer, whose unit is the record's. Refused, each on its own name:
// a child entry, another writer's entry, another unit's entry (the department too), and a plan's cancellation of a Work
// Hours record (no unit); another business's entry is the composite key's (23503). The controls pass.
func TestLeave00144_APlanEntryFitsItsRecord(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	colleague := w.manager(t, ctx, tx, "all", "active")
	b := leaveNewWorld(t, ctx, tx)
	day := leaveDay(t, 0)
	parent := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner)
	_, shift := planOwnerWrite(t, ctx, tx, planWorld{tenant: w.tenant, venue: w.venue, owner: w.owner, employee: w.person}, w.venue, nil, day)
	var child uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM shift_log WHERE tenant_id = $1 AND shift_id = $2 AND kind = 'created'`, w.tenant, shift).Scan(&child); err != nil {
		t.Fatal(err)
	}
	byColleague := leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, colleague)
	otherUnit := leaveEntry(t, ctx, tx, w.tenant, w.venue2, nil, w.owner)
	otherDept := leaveEntry(t, ctx, tx, w.tenant, w.venue2, w.department, w.owner)
	foreign := leaveEntry(t, ctx, tx, b.tenant, b.venue, nil, b.owner)
	rec := func(entry uuid.UUID, loc, dep any) leaveRec {
		return leaveRec{person: w.person, typ: "day_off", born: "planned", origin: "shift_plan", start: day, end: day, loc: loc, dep: dep, entry: entry, by: w.owner}
	}
	for _, c := range []struct {
		what       string
		r          leaveRec
		code       string
		constraint string
	}{
		{"a child entry", rec(child, w.venue, nil), sqlstateCheckViolation, "leave_plan_entry_is_a_parent"},
		{"another writer's entry", rec(byColleague, w.venue, nil), sqlstateCheckViolation, "leave_plan_entry_shares_the_writer"},
		{"another venue's entry", rec(otherUnit, w.venue, nil), sqlstateCheckViolation, "leave_plan_entry_names_the_unit"},
		{"the venue's entry for a department's record", rec(otherUnit, w.venue2, w.department), sqlstateCheckViolation, "leave_plan_entry_names_the_unit"},
		{"a department's entry for the venue's record", rec(otherDept, w.venue2, nil), sqlstateCheckViolation, "leave_plan_entry_names_the_unit"},
		{"another business's entry", rec(foreign, w.venue, nil), sqlstateForeignKeyViolation, "leave_records_plan_entry_fk"},
	} {
		leaveWant(t, leaveTryRec(t, ctx, tx, w.tenant, c.r), c.code, c.constraint, "a plan record naming "+c.what)
	}
	for _, c := range []struct {
		what string
		r    leaveRec
	}{{"its own venue's entry", rec(parent, w.venue, nil)}, {"its own department's entry", rec(otherDept, w.venue2, w.department)}} {
		if err := leaveTryRec(t, ctx, tx, w.tenant, c.r); err != nil {
			t.Errorf("the control (a plan record naming %s): %v", c.what, err)
		}
	}

	planned := leaveOwnerRec(t, ctx, tx, w.tenant, rec(parent, w.venue, nil))
	wh := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "approved", leaveDay(t, 1), leaveDay(t, 1)))
	for _, c := range []struct {
		what       string
		record     uuid.UUID
		entry      uuid.UUID
		constraint string
	}{
		{"a child entry", planned, child, "leave_plan_entry_is_a_parent"},
		{"another writer's entry", planned, byColleague, "leave_plan_entry_shares_the_writer"},
		{"another unit's entry", planned, otherUnit, "leave_plan_entry_names_the_unit"},
		{"a Work Hours record", wh, parent, "leave_plan_entry_names_the_unit"},
	} {
		leaveWant(t, opTry(t, ctx, tx, leaveStepSQL, w.tenant, c.record, "cancelled", nil, c.entry, w.owner), sqlstateCheckViolation, c.constraint,
			"a plan's cancellation naming "+c.what)
	}
	if err := opTry(t, ctx, tx, leaveStepSQL, w.tenant, planned, "cancelled", nil, leaveEntry(t, ctx, tx, w.tenant, w.venue, nil, w.owner), w.owner); err != nil {
		t.Errorf("the control (a plan's cancellation naming its unit's entry): %v", err)
	}
}

// ---------------------------------------------------------------- Q90 (b) --

// leaveQ90 is a business for Q90 (b)'s belts: the owner O, two head-office managers A and B, a branch manager L, a
// disabled head-office manager D, and the person P nobody is linked to.
type leaveQ90 struct {
	leaveWorld
	a, b, l, d uuid.UUID
}

func leaveQ90World(t *testing.T, ctx context.Context, tx pgx.Tx) leaveQ90 {
	t.Helper()
	w := leaveQ90{leaveWorld: leaveNewWorld(t, ctx, tx)}
	w.a, w.b = w.manager(t, ctx, tx, "all", "active"), w.manager(t, ctx, tx, "all", "active")
	w.l = w.manager(t, ctx, tx, "locations", "active")
	w.d = w.manager(t, ctx, tx, "all", "disabled")
	return w
}

// TestLeave00144_Q90TheModeBelt (Q90 (b) #1): a 'locations' writer's approved birth of a credit-giving record (annual,
// sick, maternity, unpaid) and its approval of a planned credit-giving record are leave_approval_needs_head_office;
// the same writer's pending birth, submission and approved Weekly Off pass, and a head-office manager's approved birth
// passes.
func TestLeave00144_Q90TheModeBelt(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveQ90World(t, ctx, tx)
	d := leaveDay(t, 0)
	for _, typ := range []string{"annual", "sick", "maternity", "unpaid"} {
		leaveWant(t, leaveAppRec(t, ctx, tx, w.tenant, w.l, workHours(w.person, w.l, typ, "approved", d, d)), sqlstateCheckViolation,
			"leave_approval_needs_head_office", "a branch manager's approved "+typ+" birth")
		mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.l, workHours(w.person, w.l, typ, "pending", d, d)), "CONTROL: a branch manager's pending "+typ+" birth")
		mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.a, workHours(w.person, w.a, typ, "approved", d, d)), "CONTROL: a head-office manager's approved "+typ+" birth")
		planned, _ := leavePlanned(t, ctx, tx, w.leaveWorld, w.person, typ, d, w.owner)
		leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.l, planned, "approved", nil, nil, w.l), sqlstateCheckViolation,
			"leave_approval_needs_head_office", "a branch manager's approval of a planned "+typ+" label")
		mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.l, planned, "submitted", nil, nil, w.l), "CONTROL: a branch manager's submission of a planned "+typ+" label")
	}
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.l, workHours(w.person, w.l, "weekly_off", "approved", d, d)), "CONTROL: a branch manager's approved Weekly Off")
	offPlan, _ := leavePlanned(t, ctx, tx, w.leaveWorld, w.person, "day_off", d, w.owner)
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.l, offPlan, "approved", nil, nil, w.l), "CONTROL: a branch manager's approval of a planned Day Off")
}

// TestLeave00144_Q90TheDeciders (Q90 (b) #2): a pending record is decided by an active owner or an active 'all'
// manager -- a branch manager's approval and rejection are leave_decision_needs_head_office; a disabled head-office
// manager's is leave_decision_needs_active_decider; the owner's and another head-office manager's pass.
func TestLeave00144_Q90TheDeciders(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveQ90World(t, ctx, tx)
	d := leaveDay(t, 0)
	record := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.a, "annual", "pending", d, d))
	for _, step := range []string{"approved", "rejected"} {
		var reason any
		if step == "rejected" {
			reason = "No."
		}
		leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.l, record, step, reason, nil, w.l), sqlstateCheckViolation,
			"leave_decision_needs_head_office", "a branch manager's "+step)
		leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.d, record, step, reason, nil, w.d), sqlstateCheckViolation,
			"leave_decision_needs_active_decider", "a disabled head-office manager's "+step)
		mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, record, step, reason, nil, w.owner), "CONTROL: the owner's "+step)
		mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.b, record, step, reason, nil, w.b), "CONTROL: another head-office manager's "+step)
	}
	// A record born approved is a decision too (security round 2): a disabled writer's is refused, every type; its pending
	// birth is no decision and passes.
	for _, typ := range []string{"annual", "weekly_off"} {
		leaveWant(t, leaveAppRec(t, ctx, tx, w.tenant, w.d, workHours(w.person, w.d, typ, "approved", d, d)), sqlstateCheckViolation,
			"leave_decision_needs_active_decider", "a disabled head-office manager's approved "+typ+" birth")
	}
	mlPasses(t, leaveAppRec(t, ctx, tx, w.tenant, w.d, workHours(w.person, w.d, "annual", "pending", d, d)),
		"CONTROL: a disabled head-office manager's pending birth")
}

// TestLeave00144_Q90FourEyes (Q90 (b) #3, the card's cases; the writer is the actor who put the record to pending):
//   - A wrote a pending record: A's decision is leave_decision_four_eyes, B's passes;
//   - an owner who is the business's only approver decides their own pending record; with a second active owner, or an
//     active 'all' manager, they cannot; the person's linked login and a disabled manager are not counted;
//   - O wrote a planned label and A submitted it: A's decision is leave_decision_four_eyes, O's passes (O is not the
//     writer); when L (a branch manager) submitted it, L's decision is leave_decision_needs_head_office first and O's
//     still passes.
func TestLeave00144_Q90FourEyes(t *testing.T) {
	ctx, tx := opTx(t)
	d := leaveDay(t, 0)
	fourEyes := func(err error, what string) {
		t.Helper()
		leaveWant(t, err, sqlstateCheckViolation, "leave_decision_four_eyes", what)
	}

	w := leaveQ90World(t, ctx, tx)
	byA := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.a, "annual", "pending", d, d))
	fourEyes(leaveAppStep(t, ctx, tx, w.tenant, w.a, byA, "approved", nil, nil, w.a), "the writer's approval")
	fourEyes(leaveAppStep(t, ctx, tx, w.tenant, w.a, byA, "rejected", "No.", nil, w.a), "the writer's rejection")
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.b, byA, "approved", nil, nil, w.b), "CONTROL: another head-office manager's approval")

	// The owner's narrow exception.
	lone := leaveNewWorld(t, ctx, tx)
	branch := lone.manager(t, ctx, tx, "locations", "active")
	disabled := lone.manager(t, ctx, tx, "all", "disabled")
	_, _ = branch, disabled
	own := leaveOwnerRec(t, ctx, tx, lone.tenant, workHours(lone.person, lone.owner, "annual", "pending", d, d))
	mlPasses(t, leaveAppStep(t, ctx, tx, lone.tenant, lone.owner, own, "approved", nil, nil, lone.owner),
		"the sole approver's decision of their own pending record (a branch manager and a disabled manager are no approvers)")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlAdmin(t, ctx, sp, lone.tenant, "owner", "active")
		fourEyes(leaveAppStep(t, ctx, sp, lone.tenant, lone.owner, own, "approved", nil, nil, lone.owner), "with a second active owner")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		lone.manager(t, ctx, sp, "all", "active")
		fourEyes(leaveAppStep(t, ctx, sp, lone.tenant, lone.owner, own, "approved", nil, nil, lone.owner), "with an active head-office manager")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		linked := lone.manager(t, ctx, sp, "all", "active")
		mlLink(t, ctx, sp, lone.person, linked)
		mlPasses(t, leaveAppStep(t, ctx, sp, lone.tenant, lone.owner, own, "approved", nil, nil, lone.owner),
			"the only other head-office manager is the person's own login: not counted")
	})
	// The exception is the record's own business's: from another context the set is not read (fail closed) -- the
	// policy refuses the row first, so the measurement is the exception's condition in the body (read in review).

	// The writer is the one who put the record to pending.
	planned, _ := leavePlanned(t, ctx, tx, w.leaveWorld, w.person, "annual", leaveDay(t, 1), w.owner)
	leaveOwnerStep(t, ctx, tx, w.tenant, planned, "submitted", nil, nil, w.a)
	fourEyes(leaveAppStep(t, ctx, tx, w.tenant, w.a, planned, "approved", nil, nil, w.a), "the submitter's approval")
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, planned, "approved", nil, nil, w.owner), "the planner's approval (not the writer)")
	byL, _ := leavePlanned(t, ctx, tx, w.leaveWorld, w.person, "annual", leaveDay(t, 2), w.owner)
	leaveOwnerStep(t, ctx, tx, w.tenant, byL, "submitted", nil, nil, w.l)
	leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.l, byL, "approved", nil, nil, w.l), sqlstateCheckViolation,
		"leave_decision_needs_head_office", "the branch submitter's approval")
	mlPasses(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, byL, "approved", nil, nil, w.owner), "the planner's approval of the branch submission")

	// The set leaves out the decider and the writer: O born a pending record; the other candidate is the person's
	// linked login or a disabled manager -> O passes; an active 'all' A -> refused.
	solo := leaveNewWorld(t, ctx, tx)
	soloRec := leaveOwnerRec(t, ctx, tx, solo.tenant, workHours(solo.person, solo.owner, "sick", "pending", d, d))
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		solo.manager(t, ctx, sp, "all", "disabled")
		mlPasses(t, leaveAppStep(t, ctx, sp, solo.tenant, solo.owner, soloRec, "rejected", "No.", nil, solo.owner),
			"the other candidate is a disabled manager")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		solo.manager(t, ctx, sp, "all", "active")
		fourEyes(leaveAppStep(t, ctx, sp, solo.tenant, solo.owner, soloRec, "rejected", "No.", nil, solo.owner), "with an active head-office manager")
	})
}

// TestLeave00144_Q90ALinkedOwnerStaysInTheApproverSet (the third eye's round 2, 2a): only the person's linked MANAGER
// login leaves the four-eyes set; a second owner linked to the person stays in it. The owner O decides the pending record
// O wrote while that linked owner exists: leave_decision_four_eyes. MUTATION: the owners' half leaving out the link too
// (AND r.admin_user_id IS DISTINCT FROM v_link) -- the same decision passes, so the refusal above is the set's.
func TestLeave00144_Q90ALinkedOwnerStaysInTheApproverSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	second := mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
	mlLink(t, ctx, tx, w.person, second)
	d := leaveDay(t, 0)
	record := leaveOwnerRec(t, ctx, tx, w.tenant, workHours(w.person, w.owner, "annual", "pending", d, d))
	leaveWant(t, leaveAppStep(t, ctx, tx, w.tenant, w.owner, record, "approved", nil, nil, w.owner), sqlstateCheckViolation,
		"leave_decision_four_eyes", "the owner's decision of their own record beside a second owner linked to the person")
	t.Run("mutation: the owners' half leaves out the link", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, mlMutate(t, mlFunction(t, leaveRequestFile, "leave_steps_writer_may_decide"),
				"AND r.admin_user_id IS DISTINCT FROM v_put_pending)",
				"AND r.admin_user_id IS DISTINCT FROM v_put_pending AND r.admin_user_id IS DISTINCT FROM v_link)"))
			mlPasses(t, leaveAppStep(t, ctx, sp, w.tenant, w.owner, record, "approved", nil, nil, w.owner),
				"under the mutant the owner's decision (the linked owner no longer counted)")
		})
	})
}

// TestLeave00144_Q90AWideningRacesTheOwnersOwnDecision (00134's race, on committed rows, READ COMMITTED): the sole
// approver O decides the pending record O wrote while, in another session, O widens a branch manager M to 'all' the
// product's way (the owners' rows FOR NO KEY UPDATE first). The belt takes the owners' rows FOR SHARE before it reads
// the set: the widening first -> the decision waits and is then refused (leave_decision_four_eyes); the decision first
// -> the widening waits and the decision commits.
func TestLeave00144_Q90AWideningRacesTheOwnersOwnDecision(t *testing.T) {
	appDSN, ownerDSN := leaveConns(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	const lockOwners = `SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active' ORDER BY id FOR NO KEY UPDATE`
	const widen = `UPDATE admin_users SET scope_mode = 'all' WHERE tenant_id = $1 AND id = $2`
	for _, widenFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "widening first", false: "decision first"}[widenFirst], func(t *testing.T) {
			setup, err := owner.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w := leaveNewWorld(t, ctx, setup)
			m := w.manager(t, ctx, setup, "locations", "active")
			d := leaveDay(t, 0)
			record := leaveOwnerRec(t, ctx, setup, w.tenant, workHours(w.person, w.owner, "annual", "pending", d, d))
			if err := setup.Commit(ctx); err != nil {
				t.Fatalf("commit the race's world: %v", err)
			}
			writer, decider := leaveAppTx(t, ctx, appDSN, w.tenant, w.owner), leaveAppTx(t, ctx, appDSN, w.tenant, w.owner)
			doWiden := func() error {
				if _, err := writer.Exec(ctx, lockOwners, w.tenant); err != nil {
					return err
				}
				_, err := writer.Exec(ctx, widen, w.tenant, m)
				return err
			}
			doDecide := func() error {
				_, err := decider.Exec(ctx, leaveStepSQL, w.tenant, record, "approved", nil, nil, w.owner)
				return err
			}
			first, second, firstTx, secondTx := doWiden, doDecide, writer, decider
			if !widenFirst {
				first, second, firstTx, secondTx = doDecide, doWiden, decider, writer
			}
			if err := first(); err != nil {
				t.Fatalf("the first act: %v", err)
			}
			var wg sync.WaitGroup
			var secondErr error
			wg.Add(1)
			go func() { defer wg.Done(); secondErr = second() }()
			waited := false
			for deadline := time.Now().Add(3 * time.Second); !waited && time.Now().Before(deadline); {
				var n int64
				if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'
				                                AND (query LIKE 'INSERT INTO leave_steps%' OR query LIKE 'SELECT id FROM admin_users%')`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				waited = n > 0
				if !waited {
					time.Sleep(10 * time.Millisecond)
				}
			}
			if err := firstTx.Commit(ctx); err != nil {
				t.Fatalf("the first act's commit: %v", err)
			}
			wg.Wait()
			if secondErr == nil {
				secondErr = secondTx.Commit(ctx)
			} else {
				_ = secondTx.Rollback(ctx)
			}
			if !waited {
				t.Error("PREMISE: the second act never waited on the first -- the interleaving was not the one under test")
			}
			steps := opInt(t, ctx, owner, `SELECT count(*) FROM leave_steps WHERE tenant_id = $1 AND record_id = $2`, w.tenant, record)
			if widenFirst {
				leaveWant(t, secondErr, sqlstateCheckViolation, "leave_decision_four_eyes", "the decision after the widening committed")
				if steps != 0 {
					t.Errorf("%d steps, want 0", steps)
				}
			} else {
				if secondErr != nil {
					t.Errorf("the widening after the decision committed: %v, want it to pass", secondErr)
				}
				if steps != 1 {
					t.Errorf("%d steps, want the decision", steps)
				}
			}
		})
	}
}

// ------------------------------------------------------------------ the scans --

// leaveRecordReaders are the db/queries statements that may name leave_records in FROM or JOIN without the liveness
// anti-join (writers, history), each with why.
var leaveRecordReaders = map[string]string{
	// M17-22: the one lookup by id (Confirm, Cancel, Decide). It must find a record that is no longer live, to answer
	// "already removed" and "not pending" by name; it returns the four step flags, and every caller derives the state
	// from them -- never from born_status alone.
	"GetLeaveRecord": "the lookup by id reads a record that is no longer live, to say so",
	// M17-23: the plan log's label lines are history -- a label its entry wrote and a later entry ended is still the
	// line the first entry wrote (as the log's own children read removed rows). The type each line shows is decided in
	// Go by the record's view (labels.go).
	"ListPlanLeaveMarkedInEntries": "the plan log's history: the labels an entry wrote, live or not",
	"ListPlanLeaveEndedInEntries":  "the plan log's history: the labels an entry ended, which are not live by definition",
	// M17-25: the card lists the year's annual records with their state -- a rejected or cancelled one included (the
	// card's status chips) -- so it reads past liveness; it returns the four step flags and the state is derived from
	// them. The type is in its WHERE (annual alone), and each row passes view.go's inView in Go (card.go).
	"ListPersonAnnualHistory": "the card's annual history: the year's annual records with their state, live or not",
	// M17-35: the day modal's read-only rejected line (Q95 (a)) reads rejected records, which are not live by
	// definition; its JOIN on the rejected step is its WHERE, and each row passes view.go's inView in Go (RejectedLeave),
	// which decides the reason's reader too.
	"ListPersonRejectedLeave": "the day modal's rejected line: rejected records, not live by definition",
	// M16-63: a retention period reaches every record of a left person, live or not -- the dry run counts them all and
	// shows none.
	"CountRetentionReach": "the retention dry run: every record of a left person, live or not, counted",
	// M17-45 (choice 12): /v1's approved leave lists a record approved and LATER cancelled, with its cancellation's
	// instant (choice 5), so it reads past liveness by design; its WHERE is reached-approval (born approved or an
	// approved step) and never a rejected one.
	"ListApprovedLeaveForAPI": "/v1's approved leave: a record cancelled after its approval stays listed, as cancelled",
	// M17-56 (U5-a): the person's own requests are listed with their outcome -- "Not approved" and "Cancelled" included,
	// never why -- so the list reads past liveness; it returns the step flags and the state is derived from them. Its
	// WHERE is the person's own (the session's) and origin 'employee': no view to apply.
	"ListOwnLeaveRequests": "the person's own requests with their outcome, a refused or cancelled one included",
}

// leaveLimitedReaders are the db/queries statements over leave_records that may carry a LIMIT, each with why. The panel's
// visibility is Go's (the card's "Bedel"), so no panel reader limits its rows before that filter.
var leaveLimitedReaders = map[string]string{
	// M17-45 (choice 12): /v1's view is the whole business and its filter is the statement's own WHERE, so the page's
	// LIMIT comes after the filter, not before a Go one.
	"ListApprovedLeaveForAPI": "/v1's approved leave is paged; its filter is in the statement, so the LIMIT follows it",
}

var (
	leaveReference = regexp.MustCompile(`(?i)\b(?:from|join)\s+(?:public\.)?leave_records\b(?:\s+(?:as\s+)?([a-z_][a-z0-9_]*))?`)
	leaveAntiJoin  = regexp.MustCompile(`(?is)\bnot\s+exists\s*\(\s*select\s+1\s+from\s+(?:public\.)?leave_steps\s+(?:as\s+)?([a-z_][a-z0-9_]*)\s+where\s+((?:[^()]|\([^()]*\))*)\)`)
	leaveLimit     = regexp.MustCompile(`(?i)\blimit\b`)
)

// leaveLiveReadProblems lists every reference to leave_records in FROM or JOIN in stmt that does not carry its own
// liveness anti-join: NOT EXISTS (SELECT 1 FROM leave_steps x WHERE ... x.step IN ('rejected', 'cancelled') ...
// x.record_id = alias.id ...). One anti-join per reference, named by the reference's alias.
func leaveLiveReadProblems(stmt string) []string {
	body := strings.ToLower(planLineComment.ReplaceAllString(stmt, ""))
	type join struct{ steps, where string }
	var joins []join
	for _, m := range leaveAntiJoin.FindAllStringSubmatch(body, -1) {
		joins = append(joins, join{m[1], m[2]})
	}
	var problems []string
	for _, m := range leaveReference.FindAllStringSubmatch(body, -1) {
		alias := m[1]
		if alias == "" || planAliasStopper[alias] {
			alias = "leave_records"
		}
		ok := false
		for _, j := range joins {
			s, a := regexp.QuoteMeta(j.steps), regexp.QuoteMeta(alias)
			ended := regexp.MustCompile(`\b` + s + `\.step\s+in\s*\(\s*(?:'rejected'\s*,\s*'cancelled'|'cancelled'\s*,\s*'rejected')\s*\)`)
			record := regexp.MustCompile(`\b` + s + `\.record_id\s*=\s*` + a + `\.id\b|\b` + a + `\.id\s*=\s*` + s + `\.record_id\b`)
			if ended.MatchString(j.where) && record.MatchString(j.where) {
				ok = true
				break
			}
		}
		if !ok {
			problems = append(problems, "leave_records AS "+alias+" without NOT EXISTS (SELECT 1 FROM leave_steps x WHERE x.step IN ('rejected', 'cancelled') AND x.record_id = "+alias+".id)")
		}
	}
	return problems
}

// leaveQueryStatements is every db/queries statement as name -> text.
func leaveQueryStatements(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("PREMISE: the queries: %v (%d files)", err, len(files))
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		heads := planNameHeader.FindAllStringSubmatchIndex(src, -1)
		for i, h := range heads {
			end := len(src)
			if i+1 < len(heads) {
				end = heads[i+1][0]
			}
			out[src[h[2]:h[3]]] = src[h[1]:end]
		}
	}
	return out
}

// TestLeave00144_EveryLeaveReadIsLiveAndUnlimited (the card's one live shape and its LIMIT rule): every db/queries
// statement that names leave_records in FROM or JOIN carries the liveness anti-join, or stands by name in
// leaveRecordReaders, and carries no LIMIT, or stands in leaveLimitedReaders (a stale entry in either is red). The
// positive controls: malformed statements written here are caught, the well-formed one is not.
func TestLeave00144_EveryLeaveReadIsLiveAndUnlimited(t *testing.T) {
	const live = `SELECT r.id FROM leave_records AS r
	               WHERE r.tenant_id = $1
	                 AND NOT EXISTS (SELECT 1 FROM leave_steps AS x WHERE x.tenant_id = r.tenant_id AND x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)`
	for _, c := range []struct {
		what, stmt string
		bad        bool
	}{
		{"the live shape", live, false},
		{"the live shape, turned", strings.Replace(strings.Replace(live, "x.record_id = r.id", "r.id = x.record_id", 1), "('rejected', 'cancelled')", "('cancelled', 'rejected')", 1), false},
		{"no anti-join", `SELECT count(*) FROM leave_records r WHERE r.tenant_id = $1`, true},
		{"no alias, no anti-join", `SELECT count(*) FROM leave_records WHERE tenant_id = $1`, true},
		{"the cancellations alone", strings.Replace(live, "x.step IN ('rejected', 'cancelled')", "x.step = 'cancelled'", 1), true},
		{"the rejections alone", strings.Replace(live, "('rejected', 'cancelled')", "('rejected')", 1), true},
		{"the anti-join on another alias", strings.Replace(live, "x.record_id = r.id", "x.record_id = q.id", 1), true},
		{"an anti-join in a comment only", "SELECT r.id FROM leave_records r -- NOT EXISTS (SELECT 1 FROM leave_steps x WHERE x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)\n WHERE r.tenant_id = $1", true},
		{"a JOIN with no anti-join", live + ` UNION ALL SELECT p.id FROM employees e JOIN leave_records p ON p.employee_id = e.id`, true},
	} {
		if got := leaveLiveReadProblems(c.stmt); (len(got) > 0) != c.bad {
			t.Errorf("CONTROL %s: problems %q, want bad=%v", c.what, got, c.bad)
		}
	}
	if !leaveLimit.MatchString(planLineComment.ReplaceAllString(live+" ORDER BY r.start_date LIMIT 100", "")) {
		t.Error("CONTROL: a reader with a LIMIT is not caught")
	}
	if leaveLimit.MatchString(planLineComment.ReplaceAllString(live+" -- no LIMIT here", "")) {
		t.Error("CONTROL: a LIMIT in a comment is read as a LIMIT")
	}

	named := map[string]bool{}
	for name, stmt := range leaveQueryStatements(t) {
		text := planLineComment.ReplaceAllString(stmt, "")
		if !leaveReference.MatchString(text) {
			continue
		}
		named[name] = true
		if _, ok := leaveRecordReaders[name]; !ok {
			for _, p := range leaveLiveReadProblems(stmt) {
				t.Errorf("%s reads %s", name, p)
			}
		}
		if _, ok := leaveLimitedReaders[name]; !ok && leaveLimit.MatchString(text) {
			t.Errorf("%s reads leave_records with a LIMIT: the visibility is Go's, so no reader limits rows before it (M17-20)", name)
		}
	}
	for _, list := range []map[string]string{leaveRecordReaders, leaveLimitedReaders} {
		for name := range list {
			if !named[name] {
				t.Errorf("an exception names %s, which no db/queries statement reading leave_records is", name)
			}
		}
	}
}

// leavePlaces is the ALLOW-LIST over the product's Go (TestPersonalDetails_EveryNamingIsOnTheClosedList's form, by file):
// the files that may name leave_records or leave_steps, a sqlc statement that does, a leave domain package or a leave
// record's Go type -- each with why. Anything else is red. venue.go's two RESTRICT key names (leave_records_location_fk,
// leave_records_department_fk) are constraint names, not the table, and need no place.
var leavePlaces = map[string]string{
	// M17-22: leave's one write path and its reads (internal/domain/leave), each file by what it names.
	"internal/domain/leave/leave.go":    "the four writes: GetLeaveRecord, InsertLeaveRecord, InsertLeaveStep; imports leaverules",
	"internal/domain/leave/decide.go":   "Decide's step (InsertLeaveStep); imports leaverules",
	"internal/domain/leave/read.go":     "a person's live leave (ListLivePersonLeave); imports leaverules",
	"internal/domain/leave/view.go":     "the people's live leave in a view (ListLivePeopleLeave); imports leaverules",
	"internal/domain/leave/birth.go":    "a birth's rules; imports leaverules",
	"internal/domain/leave/settings.go": "the types and HR settings preset and their writers (M17-24), the pending count by type for head office (CountPendingLeaveByType); imports leaverules",
	"internal/handler/leave.go":         "the panel's leave handler: imports internal/domain/leave and leaverules",
	// M17-24: head office's HR settings screen -- the public holidays' writers (no leave record) and the panel handler.
	"internal/domain/leave/holidays.go": "the public holidays' writers and the Malta seed; imports leaverules",
	"internal/handler/hrsettings.go":    "head office's HR settings screen: imports internal/domain/leave and leaverules",
	// M17-23: the roster label is a planned leave record. The plan write reaches leave only through shifts' consumer
	// interfaces (LeavePlan, Labels, LogLabels); these files are leave's side of them and the press's answer.
	"internal/domain/leave/plan.go":   "the label arm's leave half: InsertPlanLeave, InsertPlanLeaveCancel, ListLivePersonLeave; the bulk write's source labels (UnitLabels: ListLivePeopleLeave); imports leaverules",
	"internal/domain/leave/labels.go": "the grid's labels and the plan log's lines (ListLivePeopleLeave, ListPlanLeave*InEntries); imports leaverules",
	"internal/handler/shiftwrite.go":  "the plan press's answer to the label arm's refusals: imports internal/domain/leave",
	"cmd/tappa/main.go":               "wiring: constructs internal/domain/leave",
	// M17-17: the shift editor's day types -- leave's one gate and counter reader (EditorLeave over read.go's facts),
	// and the panel handler that words them.
	"internal/domain/leave/editor.go": "the editor's day types, badges and other units' labels (readFacts, GetLeaveUnitName); imports leaverules",
	"internal/handler/shiftedit.go":   "the Shifts editor's handler: imports internal/domain/leave and leaverules",
	// M17-25: the leave screens -- the card's annual section (annual records alone, in the reader's view), head
	// office's pending block, the quick component's read -- and the panel handler that words them.
	"internal/domain/leave/card.go":    "the card's annual section (ListPersonAnnualHistory, readFacts); imports leaverules",
	"internal/domain/leave/pending.go": "head office's pending block (ListPendingLeave); imports leaverules",
	"internal/domain/leave/quick.go":   "the quick component's read (DayTypes, PersonLeave); imports leaverules",
	"internal/handler/leavescreens.go": "the leave screens' handler: imports internal/domain/leave and leaverules",
	// M17-31: the week lock's pre-lock list counts the home staff's pending leave and unconfirmed labels through the leave
	// domain (worklock reaches it by its consumer interface, LeaveOpen, and names no leave).
	"internal/domain/leave/weekopen.go": "the pre-lock list's two counts (ListLivePeopleLeave), never a record shown",
	// M17-38: the overtime engine's credit source -- grid.Credits' one producer (approved records only, in the view
	// the caller gives; T9 is open).
	"internal/domain/leave/credit.go": "the overtime credit's leave days and holidays (ListLivePeopleLeave, ListPublicHolidays); imports leaverules",
	// M17-35: the Work Hours day modal's handler words the leave component -- the quick buttons, the other units'
	// labels and the rejected lines -- through its consumer interface (panelWorkDayLeave: EditorLeave, QuickLeave,
	// RejectedLeave) and names no leave statement.
	"internal/handler/workhoursday.go": "the day modal's leave component (EditorLeave, QuickLeave, RejectedLeave): imports internal/domain/leave",
	// M16-63 (Q13's preparation): the retention dry run counts the left people's leave records and steps
	// (CountRetentionReach) -- figures to the log, never a record.
	"internal/domain/retention/count.go": "the retention dry run's count (CountRetentionReach), never a record shown",
	// M17-45 (choice 12): /v1's approved leave -- the domain read (ListApprovedLeaveForAPI: the class, never the type)
	// and the one /v1 file that reaches it, an opened file of a closed area (leaveOpenedFiles).
	"internal/domain/leave/api.go":  "/v1's approved leave read (ListApprovedLeaveForAPI): the class, never the type",
	"internal/handler/api/leave.go": "GET /v1/leave's handler: imports internal/domain/leave (an opened file, leaveOpenedFiles)",
	// M17-56 (U5, the user's decision of 2026-12-26): the employee's own leave request -- the domain write and the
	// person's own list (request.go: LockLeaveRequester, InsertLeaveRequest, ListOwnLeaveRequests) and the browser page
	// that reaches it (internal/handler/myleave, outside every closed prefix: the staff app, My hours and the tap path
	// stay closed -- U5-c, no app route).
	"internal/domain/leave/request.go":    "the employee's own request and their own list (LockLeaveRequester, InsertLeaveRequest, ListOwnLeaveRequests); imports leaverules",
	"internal/handler/myleave/myleave.go": "the employee's leave request page: imports internal/domain/leave and leaverules",
}

// leaveOpenedFiles are the files of a closed area (leaveNeverHere) the card opens BY NAME, each with why (M17-45 choice
// 12): the prefix stays closed, and every other file under it still may not name leave. An entry must stand under a
// closed prefix (else it is no exception and belongs on leavePlaces alone), must be on leavePlaces and must name leave;
// the day label's names stay refused in it (leaveLabelName).
var leaveOpenedFiles = map[string]string{
	"internal/handler/api/leave.go": "M17-45: /v1 approved leave (ADR 0054 D2)",
}

// leaveMigrations are the migrations that may name the two tables, each with why. A function body of another file --
// an op_* or holding_* definer, the feed's triggers (punch_feed, holding_feed), a resolver -- naming them is red.
var leaveMigrations = map[string]string{
	"00144_record_leave_in_one_model.sql": "the tables' own migration",
	// M17-31 choice 8: the week lock's belt on a record and on a step reads the record's dates and person to name its
	// weeks (tappa_hr_leave_week_is_open, SECURITY INVOKER -- no definer); the Down LOCKs both tables to drop the triggers.
	"00161_lock_a_units_week.sql": "the week lock's belts on leave_records and leave_steps (an invoker trigger)",
	// M17-45 choice 8: /v1's approved leave walks the business's records by period, and no index had start_date right
	// after tenant_id; 00175 builds (tenant_id, start_date, id) -- an index, no body names the table -- and its Down LOCKs
	// leave_records to drop it.
	"00175_add_the_leave_read_scope.sql": "the approved leave's period index on leave_records (no function body)",
	// M17-56: the employee's own request -- leave_records' columns and CHECKs, and 00144's three belts (invoker
	// triggers, no definer) taught the writerless request; the Down LOCKs the two tables.
	"00180_let_an_employee_ask_for_leave.sql": "the employee's request on leave_records and 00144's three belts (invoker triggers)",
}

// leaveNeverHere are the paths the card's visibility table gives "nothing" -- the tap path and the activation (browser
// and app), the live QR, /v1 (sandbox included), the feed and the webhooks, the operator, the holding readers, the
// ledger's reports -- by prefix: no place on leavePlaces may be there. The /v1 reads that live in internal/domain/tenant
// are named by file (the package is no boundary).
var leaveNeverHere = []string{
	"internal/domain/tap/", "internal/domain/checkin/", "internal/domain/ledger/", "internal/sun/", "internal/liveqr/",
	"internal/appdevice/", "internal/handler/tap", "internal/handler/checkin", "internal/handler/apptap",
	"internal/handler/appactivate", "internal/handler/activate", "internal/handler/activation",
	"internal/handler/api/", "internal/handler/oauthapi/", "internal/oauth/", "internal/apikey/", "internal/sandbox/",
	"internal/punchwire/", "internal/webhook/", "internal/handler/operator/", "internal/operatorauth/",
	// M17-44b: the /v1 plan write's wire -- the types the surface reaches the plan's writer by, so that it never imports
	// internal/domain/shifts; the wire is closed too, or it would be the label scan's way round.
	"internal/planwire/",
	// The employee's own surfaces (the card: "Çalışanın kendisi: M17'de yüzey yok", Q72; 2026-12-26, U5: the one
	// browser page internal/handler/myleave is opened by the user's decision and is on leavePlaces -- these stay closed,
	// U5-c): the staff app (every
	// internal/handler/app* file -- tap, hours, claims, account, activation, links) and its browser twins (My hours, the
	// result screen's claim card), with the claim domain behind both.
	"internal/handler/app", "internal/handler/myhours", "internal/handler/claim.go", "internal/handler/claimcontext.go",
	"internal/domain/claim/",
	"internal/domain/tenant/apiread.go", "internal/domain/tenant/apibusiness.go", "internal/domain/tenant/punchfeed.go",
	"internal/domain/tenant/staffapi.go", "internal/domain/tenant/venueapi.go",
	"internal/db/holding.go", "internal/db/virtualtags.go",
	// The mail the team and the owners receive (invites, resets, address changes, owner notices, sign-up confirmations):
	// a letter is handed on as freely as the team's schedule file (Q94's sweep).
	"internal/mail/", "internal/invite/", "internal/handler/inviteemail.go", "internal/handler/resetmail.go",
	"internal/handler/accountemail.go", "internal/handler/ownernotice.go", "internal/handler/signupconfirm.go",
	// M17-26 (the closure's scan, "sandbox"): the sandbox build's wiring -- the package is closed above, its two
	// build-tagged twins in cmd/tappa are named here.
	"cmd/tappa/sandbox.go", "cmd/tappa/nosandbox.go",
}

var (
	leavePersonalTable = regexp.MustCompile(`(?i)\bleave_(?:records|steps)\b`)
	// A leave domain package (M17-21's leaverules, M17-22's domain) is the entry point another package reaches leave by.
	leaveDomainImport = regexp.MustCompile(leaveImportOf(`github\.com/atknatk/tappa/internal/domain/leave[a-z0-9_]*`))
	// A leave record's Go type, wherever its package (the domain's entry points return it).
	leaveRecordType = regexp.MustCompile(`\bLeave(?:Record|Step)s?\b`)
	// The day label: a leave's type reaches a reader without naming leave at all -- through the grid's label kind, the
	// panel's label words or the grid itself (shifts.Grid, GridDay, GridPerson ...), and the shifts domain is the entry
	// point to all three. They are the panel's (internal/handler/shift*.go, internal/domain/shifts), so they are not on
	// leavePlaces: they are refused only in the closed areas (leaveNeverHere; Q94, the sweep of 2026-12-21).
	leaveLabelName = regexp.MustCompile(`\b(?:LabelKind|shiftLabelWords|shareLabelWords)\b|\bshifts\.Grid[A-Za-z]*\b|` +
		leaveImportOf(`github\.com/atknatk/tappa/internal/domain/shifts`))
)

// leaveImportOf is the pattern of an import path -- the package pathRe or one under it -- in either delimiter: an
// interpreted or a raw string are both legal Go import paths.
func leaveImportOf(pathRe string) string {
	return "[\"`]" + pathRe + "(?:/[^\"`]*)?[\"`]"
}

// leaveGoProblems is what one Go source names: the two tables, a store method whose statement does, a leave domain
// package or a leave record's type. A name built from pieces at run time escapes it (the redline's stated limit).
// leaveDomainMethod is a call of the leave domain's two read entry points through a consumer-side interface (§7) --
// the shape an import scan cannot see (personalDomainMethods' precedent). Only the two distinctive names: the domain's
// other methods (Decide, Mark, Cancel, Confirm, Settings) name the tap engine and others too, and a writer reaching
// them needs the leave package's types, which the import and type scans already read.
var leaveDomainMethod = regexp.MustCompile(`\.(?:PersonLeave|PeopleLeave)\b`)

func leaveGoProblems(src string, methods []string) []string {
	var out []string
	if m := leavePersonalTable.FindString(src); m != "" {
		out = append(out, "names "+m)
	}
	for _, name := range methods {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(src) {
			out = append(out, "names the store method "+name)
		}
	}
	if m := leaveDomainImport.FindString(src); m != "" {
		out = append(out, "imports "+m)
	}
	if m := leaveDomainMethod.FindString(src); m != "" {
		out = append(out, "calls the leave domain's "+m)
	}
	if m := leaveRecordType.FindString(src); m != "" {
		out = append(out, "names the type "+m)
	}
	return out
}

// leaveRepoGo is every product Go file under cmd, internal and test (rel path -> text): no test, no generated store, no
// generated template.
func leaveRepoGo(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	for _, dir := range []string{"cmd", "internal", "test"} {
		if err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") ||
				strings.HasPrefix(rel, "internal/store/") || strings.HasSuffix(rel, "_templ.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = string(b)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// leaveMethods are the sqlc statements naming the two tables (their Go methods carry the same names).
func leaveMethods(t *testing.T) []string {
	t.Helper()
	var methods []string
	for name, stmt := range leaveQueryStatements(t) {
		if leavePersonalTable.MatchString(planLineComment.ReplaceAllString(stmt, "")) {
			methods = append(methods, name)
		}
	}
	slices.Sort(methods)
	return methods
}

// leaveGoFindings is every Go file off the allow-list that names leave, every file in a closed area that names the day
// label (leaveLabelName), and every allow-list entry that stands in a closed area or names nothing (stale).
func leaveGoFindings(files map[string]string, methods []string) []string {
	var out []string
	named := map[string]bool{}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if slices.ContainsFunc(leaveNeverHere, func(never string) bool { return strings.HasPrefix(rel, never) }) {
			if m := leaveLabelName.FindString(files[rel]); m != "" {
				out = append(out, rel+" names the day label's "+m+": an area the card gives nothing (Q94)")
			}
		}
		problems := leaveGoProblems(files[rel], methods)
		if len(problems) == 0 {
			continue
		}
		named[rel] = true
		if _, ok := leavePlaces[rel]; !ok {
			for _, p := range problems {
				out = append(out, rel+" "+p+": off the leave allow-list (M17-20 visibility table)")
			}
		}
	}
	for rel := range leavePlaces {
		_, opened := leaveOpenedFiles[rel]
		for _, never := range leaveNeverHere {
			if strings.HasPrefix(rel, never) && !opened {
				out = append(out, "the allow-list holds "+rel+", in "+never+" -- an area the card gives nothing")
			}
		}
		if !named[rel] {
			out = append(out, "the allow-list holds "+rel+", which names no leave (stale)")
		}
	}
	for rel := range leaveOpenedFiles {
		if !slices.ContainsFunc(leaveNeverHere, func(never string) bool { return strings.HasPrefix(rel, never) }) {
			out = append(out, "the opened files hold "+rel+", under no closed prefix -- an exception to nothing")
		}
		if _, ok := leavePlaces[rel]; !ok {
			out = append(out, "the opened files hold "+rel+", which is not on the leave allow-list")
		}
		if !named[rel] {
			out = append(out, "the opened files hold "+rel+", which names no leave (stale)")
		}
	}
	slices.Sort(out)
	return out
}

// leaveMigrationFindings is every migration off leaveMigrations naming the two tables (a function body included: an
// op_*, a holding_*, punch_feed, holding_feed, a resolver).
func leaveMigrationFindings(files map[string]string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if _, ok := leaveMigrations[name]; ok {
			continue
		}
		if m := leavePersonalTable.FindString(planLineComment.ReplaceAllString(files[name], "")); m != "" {
			out = append(out, name+" names "+m+": off the leave migrations' list (M17-20 visibility table)")
		}
	}
	return out
}

func leaveRepoMigrations(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "db", "migrations", "*.sql"))
	if err != nil || len(paths) < 100 {
		t.Fatalf("PREMISE: the migrations: %v (%d files)", err, len(paths))
	}
	out := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = string(b)
	}
	return out
}

// TestLeave00144_EveryLeaveNamingIsOnTheClosedList (the card's visibility table: "Operatör, holding, /v1 (sandbox dahil),
// akış, tap yolu: hiçbir şeyi"; TestPersonalDetails_EveryNamingIsOnTheClosedList's form): the product's Go names the two
// tables, their statements, a leave domain package or a leave record's type only in the files on leavePlaces, none of
// which stands in a closed area; no migration but 00144 names the tables (a feed trigger's, a definer's or a resolver's
// body included). ANTI-VACUITY: the scan reads the tap path, /v1, the feed, the live QR and the migrations' feed bodies;
// the mutation set below shows each shape caught.
func TestLeave00144_EveryLeaveNamingIsOnTheClosedList(t *testing.T) {
	goFiles, migrations, methods := leaveRepoGo(t), leaveRepoMigrations(t), leaveMethods(t)
	for _, f := range leaveGoFindings(goFiles, methods) {
		t.Error(f)
	}
	for _, f := range leaveMigrationFindings(migrations) {
		t.Error(f)
	}
	for _, must := range []string{"internal/handler/tap.go", "internal/handler/apptap.go", "internal/handler/appactivate.go",
		"internal/handler/activate.go", "internal/domain/checkin/checkin.go", "internal/liveqr/liveqr.go",
		"internal/domain/tenant/punchfeed.go", "internal/domain/tenant/staffapi.go", "internal/punchwire/punchwire.go",
		// M17-26: the operator, the sandbox (its package and its build-tagged wiring) and the webhook feed's delivery.
		"internal/handler/operator/audit.go", "internal/sandbox/runner.go", "cmd/tappa/sandbox.go",
		"internal/webhook/delivery/delivery.go"} {
		if _, ok := goFiles[must]; !ok {
			t.Errorf("ANTI-VACUITY: the scan does not read %s (moved? the closed list is stale)", must)
		}
	}
	if !leaveLabelName.MatchString(goFiles["internal/handler/shifts.go"]) || !leaveLabelName.MatchString(goFiles["internal/handler/shiftspdf.go"]) {
		t.Error("ANTI-VACUITY: the day label's names match nothing in the panel's Shifts handlers -- the closed areas' label scan reads no shape")
	}
	feedBodies := 0
	for _, src := range migrations {
		feedBodies += strings.Count(src, "FUNCTION public.punch_feed") + strings.Count(src, "FUNCTION public.holding_feed")
	}
	if feedBodies == 0 {
		t.Error("ANTI-VACUITY: no migration defines punch_feed or holding_feed -- the scan reads no feed body")
	}
}

// TestLeave00144_TheAllowListCatchesTheShapesTheCardNames is the mutation set, injected into the real tree's text: the
// day label reaching a closed area without naming leave (the tap handler naming shifts.LabelKind, a /v1 read taking a
// shifts.GridPerson, a webhook naming shiftLabelWords, the operator importing the shifts domain, the staff app naming
// shareLabelWords -- Q94's sweep), the tap handler naming the table, the app activation calling a leave statement, the ledger importing a leave package,
// a /v1 read in staffapi.go naming a leave record's type, the live QR naming the steps, My hours calling the leave
// domain through its own interface, the app's hours naming a leave statement, a new definer migration
// naming the table in its body, punch_feed's body naming it, and the allow-list widened into the tap path or the staff app -- each is a
// finding; the real tree alone is none (the CONTROL).
func TestLeave00144_TheAllowListCatchesTheShapesTheCardNames(t *testing.T) {
	goFiles, migrations := leaveRepoGo(t), leaveRepoMigrations(t)
	methods := append(leaveMethods(t), "ListLeaveOfPerson")
	if n := len(leaveGoFindings(goFiles, methods)) + len(leaveMigrationFindings(migrations)); n != 0 {
		t.Fatalf("CONTROL: the real tree has %d findings", n)
	}
	var feed string
	for name, src := range migrations {
		if strings.Contains(src, "FUNCTION public.punch_feed") {
			feed = name
		}
	}
	for _, m := range []struct {
		what, file, add string
		migration       bool
	}{
		{"the tap handler naming the table", "internal/handler/tap.go", "\nconst sneak = `SELECT type_code FROM leave_records`\n", false},
		{"the app activation calling a leave statement", "internal/handler/appactivate.go", "\nfunc sneak(q interface{ ListLeaveOfPerson() }) { q.ListLeaveOfPerson() }\n", false},
		{"the ledger importing a leave package", "internal/domain/ledger/sneak.go", "package ledger\nimport _ \"github.com/atknatk/tappa/internal/domain/leaverules\"\n", false},
		{"a /v1 read in staffapi.go naming a leave record's type", "internal/domain/tenant/staffapi.go", "\nvar _ []LeaveRecord\n", false},
		{"the live QR naming the steps", "internal/liveqr/liveqr.go", "\n// SELECT 1 FROM leave_steps\n", false},
		{"My hours calling the leave domain through its own interface", "internal/handler/myhours.go", "\nfunc sneak(l interface{ PersonLeave() }) { l.PersonLeave() }\n", false},
		{"the app's hours naming a leave statement", "internal/handler/apphours.go", "\nfunc sneak(q interface{ ListLivePersonLeave() }) { q.ListLivePersonLeave() }\n", false},
		{"a new definer naming the table", "00999_read_leave_from_the_operator.sql", "CREATE FUNCTION public.op_read_leave() RETURNS int LANGUAGE sql AS $$ SELECT count(*)::int FROM public.leave_records $$;\n", true},
		{"the tap handler naming the day label's kind", "internal/handler/tap.go", "\nvar _ shifts.LabelKind\n", false},
		{"a /v1 read taking the grid", "internal/handler/api/employees.go", "\nfunc sneak(g shifts.GridPerson) string { return g.Name }\n", false},
		{"a webhook naming the panel's label words", "internal/webhook/signing.go", "\nvar _ = shiftLabelWords\n", false},
		{"the operator importing the shifts domain", "internal/handler/operator/apps.go", "\nimport _ \"github.com/atknatk/tappa/internal/domain/shifts\"\n", false},
		{"the staff app naming the share words", "internal/handler/apptap.go", "\nvar _ = shareLabelWords\n", false},
		{"the tap path importing a shifts subpackage in a raw string", "internal/domain/tap/sneak.go", "package tap\nimport _ `github.com/atknatk/tappa/internal/domain/shifts/sub`\n", false},
		{"the ledger importing a leave package in a raw string", "internal/domain/ledger/sneak.go", "package ledger\nimport _ `github.com/atknatk/tappa/internal/domain/leaverules`\n", false},
		{"an invite letter naming the day label's kind", "internal/invite/email.go", "\nvar _ shifts.LabelKind\n", false},
		{"an owner notice naming the share words", "internal/handler/ownernotice.go", "\nvar _ = shareLabelWords\n", false},
		{"punch_feed's body naming the table", feed, "\n-- +goose StatementBegin\nCREATE OR REPLACE FUNCTION public.punch_feed() RETURNS trigger LANGUAGE plpgsql AS $f$ BEGIN PERFORM 1 FROM public.leave_steps; RETURN NULL; END $f$;\n-- +goose StatementEnd\n", true},
	} {
		t.Run(m.what, func(t *testing.T) {
			var findings []string
			if m.migration {
				files := maps.Clone(migrations)
				files[m.file] += m.add
				findings = leaveMigrationFindings(files)
			} else {
				files := maps.Clone(goFiles)
				files[m.file] += m.add
				findings = leaveGoFindings(files, methods)
			}
			if len(findings) == 0 {
				t.Errorf("%s is not caught", m.what)
			}
		})
	}
	t.Run("the allow-list widened into the staff app", func(t *testing.T) {
		files := maps.Clone(goFiles)
		files["internal/handler/appleave.go"] = "package handler\nconst q = `SELECT 1 FROM leave_records`\n"
		leavePlaces["internal/handler/appleave.go"] = "a widening"
		defer delete(leavePlaces, "internal/handler/appleave.go")
		if got := leaveGoFindings(files, methods); len(got) != 1 || !strings.Contains(got[0], "an area the card gives nothing") {
			t.Errorf("a widening into the staff app: %q, want the one closed-area finding", got)
		}
	})
	t.Run("the allow-list widened into the tap path", func(t *testing.T) {
		files := maps.Clone(goFiles)
		files["internal/handler/tapleave.go"] = "package handler\nconst q = `SELECT 1 FROM leave_records`\n"
		leavePlaces["internal/handler/tapleave.go"] = "a widening"
		defer delete(leavePlaces, "internal/handler/tapleave.go")
		if got := leaveGoFindings(files, methods); len(got) != 1 || !strings.Contains(got[0], "an area the card gives nothing") {
			t.Errorf("an allow-list entry in the tap path: %q, want the one closed-area finding", got)
		}
	})
	// M17-56: the leave request page is a place by name -- taken off the list it is red, and a twin of it in the staff
	// app (U5-c: no app route) is red even when listed.
	t.Run("the leave request page off the allow-list", func(t *testing.T) {
		const page = "internal/handler/myleave/myleave.go"
		why := leavePlaces[page]
		delete(leavePlaces, page)
		defer func() { leavePlaces[page] = why }()
		if got := leaveGoFindings(goFiles, methods); len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), page) {
			t.Errorf("the page off the allow-list: %q, want it caught", got)
		}
	})
	t.Run("the leave request page's twin in the staff app", func(t *testing.T) {
		const twin = "internal/handler/appleaverequest.go"
		files := maps.Clone(goFiles)
		files[twin] = "package handler\nimport _ \"github.com/atknatk/tappa/internal/domain/leave\"\n"
		leavePlaces[twin] = "a widening"
		defer delete(leavePlaces, twin)
		if got := leaveGoFindings(files, methods); len(got) != 1 || !strings.Contains(got[0], "an area the card gives nothing") {
			t.Errorf("the page's twin in the staff app: %q, want the one closed-area finding", got)
		}
	})
	t.Run("a stale allow-list entry", func(t *testing.T) {
		leavePlaces["internal/domain/tenant/card.go"] = "a stale entry"
		defer delete(leavePlaces, "internal/domain/tenant/card.go")
		if got := leaveGoFindings(goFiles, methods); len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Errorf("a stale allow-list entry: %q, want the one stale finding", got)
		}
	})
}

// TestLeave00144_TheOpenedFileIsOneFileAndNoMore (M17-45 choice 12, its three CONTROLs and the opened files' own rules):
// /v1's one opened file (internal/handler/api/leave.go) names leave and the tree is clean; another file of the same
// directory naming leave is red; the day label named in the opened file itself is red; an opened entry planted outside
// every closed prefix, one off leavePlaces and one that names no leave are each red.
func TestLeave00144_TheOpenedFileIsOneFileAndNoMore(t *testing.T) {
	goFiles, methods := leaveRepoGo(t), leaveMethods(t)
	const opened = "internal/handler/api/leave.go"
	if len(leaveOpenedFiles) != 1 {
		t.Fatalf("leaveOpenedFiles opens %d files, want exactly one (M17-45's handler): %v", len(leaveOpenedFiles), leaveOpenedFiles)
	}
	if _, ok := leaveOpenedFiles[opened]; !ok {
		t.Fatalf("PREMISE: %s is not an opened file", opened)
	}
	if len(leaveGoProblems(goFiles[opened], methods)) == 0 {
		t.Fatalf("PREMISE: %s names no leave -- the exception opens nothing", opened)
	}
	if got := leaveGoFindings(goFiles, methods); len(got) != 0 {
		t.Fatalf("CONTROL: the real tree has findings %q", got)
	}
	t.Run("another file of the same directory naming leave", func(t *testing.T) {
		files := maps.Clone(goFiles)
		files["internal/handler/api/employees.go"] += "\nimport _ \"github.com/atknatk/tappa/internal/domain/leave\"\n"
		if got := leaveGoFindings(files, methods); len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "internal/handler/api/employees.go") {
			t.Errorf("a second /v1 file importing the leave domain: %q, want it caught", got)
		}
	})
	t.Run("the day label in the opened file", func(t *testing.T) {
		files := maps.Clone(goFiles)
		files[opened] += "\nvar _ shifts.LabelKind\n"
		if got := leaveGoFindings(files, methods); len(got) != 1 || !strings.Contains(got[0], "day label") {
			t.Errorf("the day label in the opened file: %q, want the one label finding", got)
		}
	})
	t.Run("an opened entry under no closed prefix", func(t *testing.T) {
		leaveOpenedFiles["internal/handler/leavescreens.go"] = "a planted entry"
		defer delete(leaveOpenedFiles, "internal/handler/leavescreens.go")
		if got := leaveGoFindings(goFiles, methods); len(got) != 1 || !strings.Contains(got[0], "under no closed prefix") {
			t.Errorf("an opened entry outside the closed areas: %q, want the one finding", got)
		}
	})
	t.Run("an opened entry off the allow-list", func(t *testing.T) {
		files := maps.Clone(goFiles)
		files["internal/handler/api/leavetwo.go"] = "package api\nimport _ \"github.com/atknatk/tappa/internal/domain/leave\"\n"
		leaveOpenedFiles["internal/handler/api/leavetwo.go"] = "a planted entry"
		defer delete(leaveOpenedFiles, "internal/handler/api/leavetwo.go")
		got := strings.Join(leaveGoFindings(files, methods), "\n")
		if !strings.Contains(got, "leavetwo.go, which is not on the leave allow-list") {
			t.Errorf("an opened entry that is not on leavePlaces: %q, want it caught", got)
		}
	})
	t.Run("an opened entry naming no leave", func(t *testing.T) {
		leaveOpenedFiles["internal/handler/api/directory.go"] = "a planted entry"
		leavePlaces["internal/handler/api/directory.go"] = "a planted entry"
		defer delete(leaveOpenedFiles, "internal/handler/api/directory.go")
		defer delete(leavePlaces, "internal/handler/api/directory.go")
		got := strings.Join(leaveGoFindings(goFiles, methods), "\n")
		if !strings.Contains(got, "the opened files hold internal/handler/api/directory.go, which names no leave (stale)") {
			t.Errorf("an opened entry naming no leave: %q, want it caught", got)
		}
	})
}

// ------------------------------------------------------------- the ops roles --

// TestLeave00144_TheOpsRolesReachNoLeave (the card's visibility table; 00123's test): production's two BYPASSRLS human
// ops roles are created in the test's transaction below 00144, with the default ACL that hands them every new table
// (and writes to tappa_readwrite). After 00144's Up neither holds ANY privilege on leave_records or leave_steps, and the
// premise that the ACL did hand them the new tables is measured on leave_types. CONTROL, the cluster without the roles:
// the DO block passes and changes nothing. MUTATION: the Up with its DO block cut out refuses (55000, the self-check),
// and a privilege held through a role membership is refused by the self-check too.
func TestLeave00144_TheOpsRolesReachNoLeave(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	lockForDowns(t, ctx, tx, leaveDownTables)
	up, _ := opMigrationSections(t, leaveFile)
	leaveDownFirst(t, ctx, tx)
	block := cardDoBlock(t, up, "tappa_readonly")
	if !strings.Contains(block, "public.leave_records, public.leave_steps") {
		t.Fatalf("PREMISE: the DO block found is not 00144's")
	}
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, r) != 0 {
			aiExec(t, ctx, tx, `ALTER ROLE `+r+` RENAME TO zz_m1720_was_`+strings.TrimPrefix(r, "tappa_"))
		}
	}
	if err := holdingNestedRun(t, ctx, tx, block); err != nil {
		t.Fatalf("CONTROL: the DO block on a cluster without the ops roles: %v", err)
	}
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		aiExec(t, ctx, tx, `CREATE ROLE `+r+` NOLOGIN BYPASSRLS`)
	}
	aiExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`)
	aiExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT INSERT, UPDATE, DELETE ON TABLES TO tappa_readwrite`)

	t.Run("mutation: the Up without its DO block refuses", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			cut := strings.Replace(up, block, "SELECT 1;\n", 1)
			if cut == up {
				t.Fatal("PREMISE: the DO block was not cut out")
			}
			err := holdingNestedRun(t, ctx, sp, cut)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "tappa_readonly or tappa_readwrite reaches") {
				t.Fatalf("the Up without the block = %v, want the self-check's 55000", err)
			}
		})
	})

	opRunSection(t, ctx, tx, up, "00144 Up beside the ops roles")
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT has_table_privilege($1, 'public.leave_types', 'SELECT')::int`, r) != 1 {
			t.Errorf("PREMISE: %s does not read leave_types -- the default ACL did not reach the new tables", r)
		}
		for _, table := range []string{"leave_records", "leave_steps"} {
			for _, verb := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
				if opInt(t, ctx, tx, `SELECT has_table_privilege($1, ('public.' || $2)::regclass, $3)::int`, r, table, verb) != 0 {
					t.Errorf("%s holds %s on %s after 00144", r, verb, table)
				}
			}
			if opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, ('public.' || $2)::regclass, 'SELECT')
			                              OR has_any_column_privilege($1, ('public.' || $2)::regclass, 'UPDATE'))::int`, r, table) != 0 {
				t.Errorf("%s holds a column privilege on %s after 00144", r, table)
			}
		}
	}
	check := leaveSelfCheck(t, up)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `CREATE ROLE zz_m1720_leave_reader NOLOGIN; GRANT SELECT (id) ON leave_steps TO zz_m1720_leave_reader;
		                    GRANT zz_m1720_leave_reader TO tappa_readonly`)
		err := holdingNestedRun(t, ctx, sp, check)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "tappa_readonly or tappa_readwrite reaches") {
			t.Errorf("the self-check beside a membership that reads leave_steps = %v, want 55000", err)
		}
	})
}

// leaveSelfCheck is the Up's last statement block: the reach read back.
func leaveSelfCheck(t *testing.T, up string) string {
	t.Helper()
	parts := strings.Split(up, "-- +goose StatementBegin")
	block, _, ok := strings.Cut(parts[len(parts)-1], "-- +goose StatementEnd")
	if !ok || !strings.Contains(block, "has_any_column_privilege") {
		t.Fatal("PREMISE: the Up's last block is not the self-check")
	}
	return block
}

// TestLeave00144_TheReachIsReadBack (00143's test): the Up's self-check refuses (55000, its own sentence) each
// widening and passes on the schema as migrated (the CONTROL). Every widening is rolled back with its savepoint.
func TestLeave00144_TheReachIsReadBack(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	up, _ := opMigrationSections(t, leaveFile)
	check := leaveSelfCheck(t, up)
	if err := holdingNestedRun(t, ctx, tx, check); err != nil {
		t.Fatalf("the CONTROL (the schema as migrated): %v", err)
	}
	const beyond, others, rls = "tappa_app reaches the leave tables beyond", "holds a privilege on the leave tables", "is not ENABLE and FORCE ROW LEVEL SECURITY"
	for _, c := range []struct{ what, setup, sentence string }{
		{"an UPDATE of a record", `GRANT UPDATE (end_date) ON leave_records TO tappa_app`, beyond},
		{"an UPDATE of a step", `GRANT UPDATE (reason) ON leave_steps TO tappa_app`, beyond},
		{"a DELETE of a record", `GRANT DELETE ON leave_records TO tappa_app`, beyond},
		{"a TRUNCATE of the steps", `GRANT TRUNCATE ON leave_steps TO tappa_app`, beyond},
		{"a TRIGGER on the types", `GRANT TRIGGER ON leave_types TO tappa_app`, beyond},
		{"a REFERENCES on the settings", `GRANT REFERENCES (tenant_id) ON hr_settings TO tappa_app`, beyond},
		{"an UPDATE of a type's code", `GRANT UPDATE (code) ON leave_types TO tappa_app`, beyond},
		{"an UPDATE of the settings' tenant", `GRANT UPDATE (tenant_id) ON hr_settings TO tappa_app`, beyond},
		{"an UPDATE of an entitlement's days", `GRANT UPDATE (days) ON annual_leave_entitlements TO tappa_app`, beyond},
		{"an UPDATE of a holiday's date", `GRANT UPDATE (holiday_date) ON public_holidays TO tappa_app`, beyond},
		{"an INSERT of a record's id", `GRANT INSERT (id) ON leave_records TO tappa_app`, beyond},
		{"an INSERT of a step's created_at", `GRANT INSERT (created_at) ON leave_steps TO tappa_app`, beyond},
		{"an INSERT of an entitlement's deleted_by", `GRANT INSERT (deleted_by) ON annual_leave_entitlements TO tappa_app`, beyond},
		{"an INSERT of a holiday's deleted_at", `GRANT INSERT (deleted_at) ON public_holidays TO tappa_app`, beyond},
		{"a DELETE through a role membership", `CREATE ROLE zz_m1720_leave_reach NOLOGIN NOSUPERUSER NOBYPASSRLS;
		    GRANT DELETE ON public_holidays TO zz_m1720_leave_reach;
		    GRANT zz_m1720_leave_reach TO tappa_app`, beyond},
		{"PUBLIC's SELECT", `GRANT SELECT (id) ON leave_records TO PUBLIC`, others},
		{"the resolver's SELECT", `GRANT SELECT (id) ON leave_steps TO tappa_resolver`, others},
		{"the feed writer's SELECT", `GRANT SELECT (tenant_id) ON leave_types TO tappa_feedwriter`, others},
		{"the holding definer's DELETE", `GRANT DELETE ON annual_leave_entitlements TO tappa_holdingdefiner`, others},
		{"the identity definer's SELECT", `GRANT SELECT (tenant_id) ON hr_settings TO tappa_identitydefiner`, others},
		{"no FORCE on the records", `ALTER TABLE leave_records NO FORCE ROW LEVEL SECURITY`, rls},
		{"no RLS on the holidays", `ALTER TABLE public_holidays DISABLE ROW LEVEL SECURITY`, rls},
		{"the steps' policy dropped", `DROP POLICY leave_steps_tenant_isolation ON leave_steps`, rls},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, `SET LOCAL lock_timeout = '5s'`)
				aiExec(t, ctx, sp, c.setup)
				err := holdingNestedRun(t, ctx, sp, check)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, c.sentence) {
					t.Errorf("the self-check beside %s = %v, want 55000 with %q", c.what, err, c.sentence)
				}
			})
		})
	}
}

// ------------------------------------------------------------- the template --

// TestLeave00144_ATemplateKeepsTheRestLabelsAlone (the card's "Şablon dilimleri yalnız dinlenme etiketi taşır"): a
// template slot with a sick, maternity, annual or unpaid code is 23514 on shift_template_slots_off_code_is_a_rest_label;
// weekly_off and day_off pass.
func TestLeave00144_ATemplateKeepsTheRestLabelsAlone(t *testing.T) {
	ctx, tx := opTx(t)
	w := leaveNewWorld(t, ctx, tx)
	var tpl uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by)
	                            VALUES ($1, $2, 'Week A', $3::date, $4) RETURNING id`, w.tenant, w.venue, planWeek(t, 0).Monday().String(), w.owner).Scan(&tpl); err != nil {
		t.Fatal(err)
	}
	const slot = `INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, off_code) VALUES ($1, $2, $3, $4, $5)`
	for i, code := range []string{"sick", "maternity", "annual", "unpaid"} {
		leaveWant(t, opTry(t, ctx, tx, slot, w.tenant, tpl, w.person, i, code), sqlstateCheckViolation,
			"shift_template_slots_off_code_is_a_rest_label", "a template slot with a "+code+" label")
	}
	for i, code := range []string{"weekly_off", "day_off"} {
		if err := opTry(t, ctx, tx, slot, w.tenant, tpl, w.person, 5+i, code); err != nil {
			t.Errorf("the control (a %s slot): %v", code, err)
		}
	}
}

// --------------------------------------------------------------- the migration --

// TestLeave00144_OpensWithASecondsLockTimeout: both sections open with lock_timeout -- the Up's keys take SHARE ROW
// EXCLUSIVE on employees and five more parents, the Down ACCESS EXCLUSIVE on them.
func TestLeave00144_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, leaveFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		var first string
		for _, line := range strings.Split(section, "\n")[1:] {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			first = line
			break
		}
		if first != want {
			t.Errorf("%s's %s opens with %q, want %q", leaveFile, name, first, want)
		}
	}
}

// TestLeave00144_TheDown is the card's Down criteria, in this test's transaction (rolled back), with the tables the
// Down locks taken first (lockForDowns) and the committed rows set aside:
//   - a row in any of the six tables: 55000 naming 00144, nothing changed;
//   - a runner that is neither superuser nor BYPASSRLS (tappa_app): 42501 before anything;
//   - otherwise the Down drops the six tables, the ten functions and the template CHECK, taking no strong lock outside
//     the tables it names, and the Up builds them again.
func TestLeave00144_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, leaveFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, leaveDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00144's Down, want %v", got, leaveDownTables)
	}
	lockForDowns(t, ctx, tx, leaveDownTables)
	aiExec(t, ctx, tx, leaveSetAsideSQL)
	w := leaveNewWorld(t, ctx, tx)
	for _, c := range []struct{ what, sql string }{
		{"a record", `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		              VALUES ($1, $2, 'annual', current_date, current_date, 'pending', 'work_hours', $3)`},
		{"a type", `INSERT INTO leave_types (tenant_id, code, requires_approval, active) VALUES ($1, 'annual', true, true) RETURNING $2::uuid, $3::uuid`},
		{"the settings", `INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
		                  VALUES ($1, 6, 1, 24, 5, true) RETURNING $2::uuid, $3::uuid`},
		{"an entitlement", `INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 24, current_date, $3)`},
		{"a holiday", `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by) VALUES ($1, current_date, 'Day', 'public', true, $3)
		               RETURNING $2::uuid`},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, c.sql, w.tenant, w.person, w.owner)
			err := holdingNestedRun(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00144 Down") {
				t.Errorf("the Down over %s answered %v, want 55000 naming 00144", c.what, err)
			}
			if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.leave_records')`) != 1 {
				t.Error("the refused Down dropped the table")
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00144 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00144's runner guard", err)
		}
	})
	const tables = `SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace
	                 AND relname IN ('leave_records', 'leave_steps', 'leave_types', 'hr_settings', 'annual_leave_entitlements', 'public_holidays')`
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00144 Down")
		if n := opInt(t, ctx, sp, tables); n != 0 {
			t.Fatalf("after 00144's Down %d of the six tables are still there", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = ANY ($1)`, leaveFunctions); n != 0 {
			t.Fatalf("after 00144's Down %d of the ten functions are still there", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_constraint WHERE conname = 'shift_template_slots_off_code_is_a_rest_label'`); n != 0 {
			t.Fatal("after 00144's Down the template's rest-label CHECK is still there")
		}
		if extra := strongTableLocksOutside(t, ctx, sp, leaveDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}
		opRunSection(t, ctx, sp, up, "00144 Up again")
		if n := opInt(t, ctx, sp, tables); n != 6 {
			t.Errorf("after the Up again %d of the six tables, want 6", n)
		}
	})
}

// TestLeave00144_TheUpRefusesWhatItCannotStandBeside: every refusal of 00144's Up is 55000 with its own sentence and
// changes nothing -- the tables already there (the Up at HEAD), a standing actor marker (a role default, upper case, a
// database default of its source), a template slot carrying a leave label, and 00142's tables missing; the CONTROL:
// with none of them, the same Up runs.
func TestLeave00144_TheUpRefusesWhatItCannotStandBeside(t *testing.T) {
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, leaveFile)
	lockForDowns(t, ctx, tx, leaveWith(shiftPlanDownTables))
	want := func(t *testing.T, err error, sentence, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, sentence) {
			t.Fatalf("the Up beside %s = %v, want 55000 with %q", what, err, sentence)
		}
	}
	t.Run("the tables are already there", func(t *testing.T) {
		want(t, holdingNestedRun(t, ctx, tx, up), "and one of them is already there", "the tables at HEAD")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		leaveDownFirst(t, ctx, sp)
		for _, c := range []struct{ what, setup, sentence string }{
			{"a role default of the actor", `ALTER ROLE tappa_app SET tappa.admin_actor = '00000000-0000-0000-0000-000000000001'`,
				"a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker"},
			{"a role default of the actor, upper case", `ALTER ROLE tappa_app SET "TAPPA.ADMIN_ACTOR" = 'x'`,
				"a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker"},
			{"a database default of the source", `DO $d$ BEGIN EXECUTE format('ALTER DATABASE %I SET tappa.admin_actor_source = %L', current_database(), 'api'); END $d$`,
				"a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker"},
		} {
			t.Run(c.what, func(t *testing.T) {
				aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
					aiExec(t, ctx, sp2, c.setup)
					want(t, holdingNestedRun(t, ctx, sp2, up), c.sentence, c.what)
				})
			})
		}
		t.Run("a template slot carrying a leave label", func(t *testing.T) {
			aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
				w := leaveNewWorld(t, ctx, sp2)
				var tpl uuid.UUID
				if err := sp2.QueryRow(ctx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by)
				                             VALUES ($1, $2, 'Week S', $3::date, $4) RETURNING id`, w.tenant, w.venue, planWeek(t, 0).Monday().String(), w.owner).Scan(&tpl); err != nil {
					t.Fatal(err)
				}
				aiExec(t, ctx, sp2, `INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, off_code) VALUES ($1, $2, $3, 0, 'sick')`,
					w.tenant, tpl, w.person)
				want(t, holdingNestedRun(t, ctx, sp2, up), "a template slot carries a paid or unpaid leave label", "a sick slot")
			})
		})
		t.Run("00142's tables missing", func(t *testing.T) {
			aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
				aiExec(t, ctx, sp2, shiftPlanSetAsideSQL)
				_, down42 := opMigrationSections(t, shiftPlanFile)
				opRunSection(t, ctx, sp2, down42, "00142 Down")
				want(t, holdingNestedRun(t, ctx, sp2, up), "Migrate in order", "no shift_log")
			})
		})
		t.Run("CONTROL: none of them", func(t *testing.T) {
			if err := holdingNestedRun(t, ctx, sp, up); err != nil {
				t.Fatalf("the Up with nothing in its way: %v", err)
			}
		})
	})
}

// leaveTablesSection is the Up's CREATE TABLE and CREATE INDEX statements -- every statement that touches an existing
// table but the template CHECK -- with the six tables renamed zz_m1720_* (strongTableLocksOutside does not count zz_
// tables, and the names do not collide with the tables at HEAD).
func leaveTablesSection(t *testing.T, up string) string {
	t.Helper()
	from, to := strings.Index(up, "CREATE TABLE leave_records ("), strings.Index(up, "-- --- RLS: the five")
	if from < 0 || to < from {
		t.Fatalf("PREMISE: the Up's table section is not where this test reads it")
	}
	section := up[from:to]
	for _, tb := range []string{"leave_records", "leave_steps", "leave_types", "hr_settings", "annual_leave_entitlements", "public_holidays"} {
		section = regexp.MustCompile(`\b`+tb).ReplaceAllString(section, "zz_m1720_"+tb)
	}
	return section
}

// TestLeave00144_TheUpTakesNoLockATapWaitsFor (the card's lock measurement; deploy/README.md "M17-20"): the Up's
// statements that touch existing tables -- the six CREATE TABLEs with their composite keys and the indexes -- take
// SHARE ROW EXCLUSIVE on exactly admin_users, departments, employees, locations, shift_log and tenants, and nothing
// stronger on any existing table (read from pg_locks). While they are held, a second session's FOR KEY SHARE on each
// of the six -- a tap's key checks -- does not wait; the CONTROL: an activation's row lock on employees (what its
// UPDATE takes) waits and gives up at its lock_timeout (55P03). The template CHECK's ACCESS EXCLUSIVE on
// shift_template_slots is the Down test's and the deploy note's: no deployed binary writes that table.
func TestLeave00144_TheUpTakesNoLockATapWaitsFor(t *testing.T) {
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, leaveFile)
	section := leaveTablesSection(t, up)
	parents := []string{"admin_users", "departments", "employees", "locations", "shift_log", "tenants"}

	other, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	}()
	var person uuid.UUID
	if err := other.QueryRow(ctx, `SELECT id FROM employees LIMIT 1`).Scan(&person); err != nil {
		t.Fatalf("PREMISE: a person row for the activation's probe: %v", err)
	}

	// A short lock_timeout and a retry: a parallel package's writer may hold one of the parents (00142's test).
	const sp = "m1720_locks"
	var ran bool
	for attempt := 0; attempt < 200 && !ran; attempt++ {
		aiExec(t, ctx, tx, `SAVEPOINT `+sp)
		aiExec(t, ctx, tx, `SET LOCAL lock_timeout = '100ms'`)
		_, err := tx.Conn().PgConn().Exec(ctx, section).ReadAll()
		if err == nil {
			ran = true
			break
		}
		if code, _ := opCode(err); code != sqlstateLockNotAvailable {
			t.Fatalf("the Up's table statements: %v", err)
		}
		lockUndoSavepoint(t, ctx, tx, sp)
		time.Sleep(50 * time.Millisecond)
	}
	if !ran {
		t.Fatal("the Up's table statements could not take their locks in 200 attempts")
	}
	defer lockUndoSavepoint(t, ctx, tx, sp)

	if extra := strongTableLocksOutside(t, ctx, tx, parents); len(extra) > 0 {
		t.Errorf("the Up took a strong lock on %v, outside the six parents", extra)
	}
	rows, err := tx.Query(ctx, `SELECT c.relname || ' ' || l.mode FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_class c ON c.oid = l.relation
	                             WHERE l.locktype = 'relation' AND l.granted AND l.pid = pg_backend_pid() AND c.relname = ANY ($1)
	                               AND l.mode IN ('ShareRowExclusiveLock', 'ExclusiveLock', 'AccessExclusiveLock') ORDER BY 1`, parents)
	if err != nil {
		t.Fatal(err)
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range parents {
		want = append(want, p+" ShareRowExclusiveLock")
	}
	if !slices.Equal(held, want) {
		t.Errorf("the parents' strong locks are %q, want SHARE ROW EXCLUSIVE on each of the six and nothing stronger: %q", held, want)
	}
	t.Logf("measured: %s", strings.Join(held, ", "))

	probe := func(timeout, sql string, args ...any) error {
		ptx, err := other.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := ptx.Rollback(context.Background()); err != nil {
				t.Logf("rollback the probe: %v", err)
			}
		}()
		if _, err := ptx.Exec(ctx, `SET LOCAL lock_timeout = '`+timeout+`'`); err != nil {
			t.Fatal(err)
		}
		_, err = ptx.Exec(ctx, sql, args...)
		return err
	}
	for _, p := range parents {
		if err := probe("2s", `SELECT 1 FROM public.`+p+` LIMIT 1 FOR KEY SHARE SKIP LOCKED`); err != nil {
			t.Errorf("a tap's FOR KEY SHARE on %s waited behind the Up: %v", p, err)
		}
	}
	// The activation's UPDATE employees takes ROW EXCLUSIVE on the table first: it conflicts with SHARE ROW EXCLUSIVE.
	if err := probe("500ms", `UPDATE public.employees SET full_name = full_name WHERE id = $1 AND false`, person); err == nil {
		t.Error("CONTROL: an UPDATE of employees did not wait -- the probe does not see the Up's locks")
	} else if code, _ := opCode(err); code != sqlstateLockNotAvailable {
		t.Errorf("CONTROL: an UPDATE of employees: %v, want 55P03", err)
	}
}

// TestLeave00144_ALeaveWriteHoldsThePersonRowUntilItsCommit (the card's named cost, measured): the record's belt reads
// the person's row FOR SHARE (one statement with the writer's membership), so between a leave write and its commit
// another session's row lock for an UPDATE of that person (the activation's UPDATE employees takes FOR NO KEY UPDATE)
// waits -- 55P03 at its lock_timeout -- and passes once the leave commits; a tap's key check (FOR KEY SHARE, what the
// transactions row's foreign key takes) does not wait. MUTATION: the belt without FOR SHARE -- the same UPDATE's lock
// does not wait, so the measurement is the belt's.
func TestLeave00144_ALeaveWriteHoldsThePersonRowUntilItsCommit(t *testing.T) {
	appDSN, ownerDSN := leaveConns(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	probe := func(sql string, args ...any) error {
		ptx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ptx.Rollback(context.Background()) }()
		if _, err := ptx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
			t.Fatal(err)
		}
		_, err = ptx.Exec(ctx, sql, args...)
		return err
	}
	const activation = `SELECT 1 FROM employees WHERE tenant_id = $1 AND id = $2 FOR NO KEY UPDATE`
	const tapKey = `SELECT 1 FROM employees WHERE tenant_id = $1 AND id = $2 FOR KEY SHARE`

	w := leaveCommittedWorld(t, ctx, owner)
	leave := leaveAppTx(t, ctx, appDSN, w.tenant, w.owner)
	day := leaveDay(t, 0)
	if _, err := leaveInsert(ctx, leave, w.tenant, workHours(w.person, w.owner, "annual", "pending", day, day)); err != nil {
		t.Fatalf("the leave write: %v", err)
	}
	if code, _ := opCode(probe(activation, w.tenant, w.person)); code != sqlstateLockNotAvailable {
		t.Errorf("the activation's row lock beside an open leave write: %s, want 55P03 (the person row is held FOR SHARE)", code)
	}
	if err := probe(tapKey, w.tenant, w.person); err != nil {
		t.Errorf("a tap's key check beside an open leave write: %v, want no wait", err)
	}
	if err := leave.Commit(ctx); err != nil {
		t.Fatalf("the leave's commit: %v", err)
	}
	if err := probe(activation, w.tenant, w.person); err != nil {
		t.Errorf("the activation's row lock after the leave committed: %v, want it to pass", err)
	}

	t.Run("mutation: the belt without FOR SHARE", func(t *testing.T) {
		mw := leaveCommittedWorld(t, ctx, owner)
		c, err := pgx.Connect(ctx, ownerDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		mtx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = mtx.Rollback(context.Background()) }()
		aiExec(t, ctx, mtx, `SET LOCAL lock_timeout = '5s'`)
		aiExec(t, ctx, mtx, mlMutate(t, mlFunction(t, leaveRequestFile, "leave_records_writer_may_decide"), "FOR SHARE OF e;", ";"))
		aiExec(t, ctx, mtx, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
		aiExec(t, ctx, mtx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, mw.tenant.String(), mw.owner.String())
		if _, err := leaveInsert(ctx, mtx, mw.tenant, workHours(mw.person, mw.owner, "annual", "pending", day, day)); err != nil {
			t.Fatalf("the leave write under the mutant: %v", err)
		}
		if err := probe(activation, mw.tenant, mw.person); err != nil {
			t.Errorf("under the mutant the activation's row lock: %v, want no wait (so the wait above is the belt's)", err)
		}
	})
}
