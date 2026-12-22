package db

// businessdayhistory_test.go -- migration 00160 (M17-28, ADR 0052 K2 and its "M17-28 uygulama notu"): the business
// day's cutoff, DATED -- a person's history, their one-day exceptions and the cascade's tier histories, three
// append-only tables with the starting row of every level that carries a value (the backfill) and the coverage query.
// Everything runs in opTx's transaction, rolled back; the product's statements run as tappa_app in the business's
// context.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

const (
	businessDayFile = "00160_date_the_business_day.sql"
	// businessDayMigration is 00160's number: its Down refuses while a panel row or an exception exists, and the
	// business-day writers' tests commit them -- the walks set them aside first (aiLaterMigrations).
	businessDayMigration = 160
)

// businessDaySetAsideSQL lifts 00160's Down refusal inside a walk's transaction: every panel row and every exception
// (an exception is always a panel row). The tables are append-only for every role (tappa_forbid_mutation), so the row
// triggers are set aside for the statements; the rollback brings the rows back.
const businessDaySetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.employee_day_cutoff_history WHERE source <> 'backfill';
DELETE FROM public.employee_day_cutoff_exceptions;
DELETE FROM public.day_cutoff_tier_history WHERE source <> 'backfill';
SET LOCAL session_replication_role = origin;`

// businessDayCoverageSQL is 00160's own coverage query, word for word: a business with no tier row, or a venue, a
// department or a person whose column is set with no starting row. The migration refuses unless it is 0.
const businessDayCoverageSQL = `SELECT (SELECT count(*) FROM public.tenants AS t
             WHERE NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = t.id AND h.level = 'tenant'))
         + (SELECT count(*) FROM public.locations AS l
             WHERE l.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = l.tenant_id AND h.level = 'location' AND h.location_id = l.id))
         + (SELECT count(*) FROM public.departments AS d
             WHERE d.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = d.tenant_id AND h.level = 'department' AND h.department_id = d.id))
         + (SELECT count(*) FROM public.employees AS e
             WHERE e.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.employee_day_cutoff_history AS h
                                WHERE h.tenant_id = e.tenant_id AND h.employee_id = e.id))`

// businessDayDownTables are what 00160's Down locks, in one statement (sorted).
var businessDayDownTables = []string{"admin_users", "day_cutoff_tier_history", "departments", "employee_day_cutoff_exceptions",
	"employee_day_cutoff_history", "employees", "locations", "tenants"}

// businessDayFunctions are 00160's two trigger functions.
var businessDayFunctions = []string{"day_cutoff_names_the_actor", "day_cutoff_not_on_own_row"}

// businessDayTables are the three, with tappa_app's reach on each (attnum order) and the indexes the migration
// creates (each led by tenant_id).
var businessDayTables = []struct {
	name, selects, inserts string
	indexes                map[string]string // index name -> what its definition carries
	triggers               []string
}{
	{
		name:    "employee_day_cutoff_history",
		selects: "id,tenant_id,employee_id,effective_from,day_cutoff,source,created_by,created_at",
		inserts: "tenant_id,employee_id,effective_from,day_cutoff,created_by",
		indexes: map[string]string{
			"employee_day_cutoff_history_tenant_employee_from_idx": "USING btree (tenant_id, employee_id, effective_from)",
		},
		triggers: []string{
			// 00161 (M17-31): the week lock's belt.
			"CREATE TRIGGER employee_day_cutoff_history_hr_weeks_are_open BEFORE INSERT ON public.employee_day_cutoff_history FOR EACH ROW EXECUTE FUNCTION tappa_hr_day_cutoff_weeks_are_open()",
			"CREATE TRIGGER employee_day_cutoff_history_name_the_actor AFTER INSERT ON public.employee_day_cutoff_history FOR EACH ROW EXECUTE FUNCTION day_cutoff_names_the_actor()",
			"CREATE TRIGGER employee_day_cutoff_history_no_mutation BEFORE DELETE OR UPDATE ON public.employee_day_cutoff_history FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER employee_day_cutoff_history_no_truncate BEFORE TRUNCATE ON public.employee_day_cutoff_history FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER employee_day_cutoff_history_not_on_own_row AFTER INSERT ON public.employee_day_cutoff_history FOR EACH ROW EXECUTE FUNCTION day_cutoff_not_on_own_row()",
		},
	},
	{
		name:    "employee_day_cutoff_exceptions",
		selects: "id,tenant_id,employee_id,day,day_cutoff,created_by,created_at",
		inserts: "tenant_id,employee_id,day,day_cutoff,created_by",
		indexes: map[string]string{
			"employee_day_cutoff_exceptions_tenant_employee_day_idx": "USING btree (tenant_id, employee_id, day)",
		},
		triggers: []string{
			// 00161 (M17-31): the week lock's belt.
			"CREATE TRIGGER employee_day_cutoff_exceptions_hr_weeks_are_open BEFORE INSERT ON public.employee_day_cutoff_exceptions FOR EACH ROW EXECUTE FUNCTION tappa_hr_day_cutoff_weeks_are_open()",
			"CREATE TRIGGER employee_day_cutoff_exceptions_name_the_actor AFTER INSERT ON public.employee_day_cutoff_exceptions FOR EACH ROW EXECUTE FUNCTION day_cutoff_names_the_actor()",
			"CREATE TRIGGER employee_day_cutoff_exceptions_no_mutation BEFORE DELETE OR UPDATE ON public.employee_day_cutoff_exceptions FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER employee_day_cutoff_exceptions_no_truncate BEFORE TRUNCATE ON public.employee_day_cutoff_exceptions FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER employee_day_cutoff_exceptions_not_on_own_row AFTER INSERT ON public.employee_day_cutoff_exceptions FOR EACH ROW EXECUTE FUNCTION day_cutoff_not_on_own_row()",
		},
	},
	{
		name:    "day_cutoff_tier_history",
		selects: "id,tenant_id,level,location_id,department_id,effective_from,day_cutoff,source,created_by,created_at",
		inserts: "tenant_id,level,location_id,department_id,effective_from,day_cutoff,created_by",
		indexes: map[string]string{
			"day_cutoff_tier_history_tenant_level_from_idx":      "USING btree (tenant_id, level, effective_from)",
			"day_cutoff_tier_history_tenant_location_from_idx":   "USING btree (tenant_id, location_id, effective_from) WHERE (level = 'location'::text)",
			"day_cutoff_tier_history_tenant_department_from_idx": "USING btree (tenant_id, department_id, effective_from) WHERE (level = 'department'::text)",
		},
		// The tier names no person: no own-row trigger (a named cost, ADR 0037 §7 does not list it).
		triggers: []string{
			// 00161 (M17-31): the week lock's belt.
			"CREATE TRIGGER day_cutoff_tier_history_hr_weeks_are_open BEFORE INSERT ON public.day_cutoff_tier_history FOR EACH ROW EXECUTE FUNCTION tappa_hr_day_cutoff_weeks_are_open()",
			"CREATE TRIGGER day_cutoff_tier_history_name_the_actor AFTER INSERT ON public.day_cutoff_tier_history FOR EACH ROW EXECUTE FUNCTION day_cutoff_names_the_actor()",
			"CREATE TRIGGER day_cutoff_tier_history_no_mutation BEFORE DELETE OR UPDATE ON public.day_cutoff_tier_history FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER day_cutoff_tier_history_no_truncate BEFORE TRUNCATE ON public.day_cutoff_tier_history FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
		},
	},
}

// The product's three writes as tappa_app sends them (db/queries/businessday.sql's column lists).
const (
	bdhPersonSQL = `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, created_by)
	                VALUES ($1, $2, $3::date, $4::time, $5)`
	bdhExceptionSQL = `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
	                   VALUES ($1, $2, $3::date, $4::time, $5)`
	bdhTierSQL = `INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, department_id, effective_from, day_cutoff, created_by)
	              VALUES ($1, $2, $3, $4, $5::date, $6::time, $7)`
	// The owner's forms name source (tappa_app cannot).
	bdhPersonOwnedSQL = `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source, created_by)
	                     VALUES ($1, $2, $3::date, $4::time, $5, $6)`
	bdhTierOwnedSQL = `INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, department_id, effective_from, day_cutoff, source, created_by)
	                   VALUES ($1, $2, $3, $4, $5::date, $6::time, $7, $8)`
)

// bdhWorld is one business (Europe/Malta, the column's default) with two venues, a department under the second, an
// owner and a person at the first venue nobody is linked to.
type bdhWorld struct {
	tenant, venue, venue2, department, owner, person uuid.UUID
}

func bdhNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) bdhWorld {
	t.Helper()
	w := bdhWorld{tenant: aiTenant(t, ctx, tx), venue: uuid.New(), venue2: uuid.New(), department: uuid.New()}
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 Venue'), ($3, $2, 'M17-28 Venue Two')`,
		w.venue, w.tenant, w.venue2)
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-28 Kitchen')`,
		w.department, w.tenant, w.venue2)
	w.owner = mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
	w.person = mlEmployee(t, ctx, tx, w.tenant, w.venue)
	return w
}

// bdhWrites are the three product writes of w's person (or the venue, for the tier), by writer, from day.
func (w bdhWorld) writes(person, writer uuid.UUID, day string) []struct {
	table, sql string
	args       []any
} {
	return []struct {
		table, sql string
		args       []any
	}{
		{"employee_day_cutoff_history", bdhPersonSQL, []any{w.tenant, person, day, "06:00", writer}},
		{"employee_day_cutoff_exceptions", bdhExceptionSQL, []any{w.tenant, person, day, "06:00", writer}},
		{"day_cutoff_tier_history", bdhTierSQL, []any{w.tenant, "location", w.venue, nil, day, "06:00", writer}},
	}
}

// bdhOwnRow fails unless err is the own-row belt's 42501, named, with its phrase (ownCardBelt's).
func bdhOwnRow(t *testing.T, err error, what string) {
	t.Helper()
	leaveWant(t, err, sqlstateInsufficientPrivi, "day_cutoff_not_on_own_row", what)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && !strings.Contains(pg.Message, "of their own employee row") {
		t.Errorf("%s: the belt's message %q lacks the phrase internal/domain/tenant's ownCardBelt names", what, pg.Message)
	}
}

// ------------------------------------------------------------------ the schema --

// TestBusinessDay00160_TheFiveAndTheReach: each of the three tables is born with CLAUDE.md §6's five -- tenant_id NOT
// NULL, ENABLE + FORCE, ONE policy whose USING and WITH CHECK both read the NULLIF context, every index led by
// tenant_id (the migration's named ones are there) and tappa_app's narrow grant: it reads every column and inserts
// exactly the migration's column lists -- never id, source or created_at -- and holds no UPDATE, DELETE, TRUNCATE,
// TRIGGER or REFERENCES; PUBLIC and the other product roles reach nothing.
func TestBusinessDay00160_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range businessDayTables {
		reg := "public." + tb.name
		var enabled, forced bool
		if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = $1::regclass`, reg).Scan(&enabled, &forced); err != nil {
			t.Fatalf("%s: %v", tb.name, err)
		}
		if !enabled || !forced {
			t.Errorf("%s: ENABLE=%v FORCE=%v, want both", tb.name, enabled, forced)
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_policy WHERE polrelid = $1::regclass`, reg); n != 1 {
			t.Errorf("%s: %d policies, want one", tb.name, n)
		}
		var using, check string
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
		                             WHERE polrelid = $1::regclass`, reg).Scan(&using, &check); err != nil {
			t.Fatalf("%s: the one policy: %v", tb.name, err)
		}
		for _, e := range []string{using, check} {
			if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
				t.Errorf("%s: the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", tb.name, e)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'tenant_id' AND attnotnull`, reg) != 1 {
			t.Errorf("%s: tenant_id is not NOT NULL", tb.name)
		}
		for name, want := range tb.indexes {
			var def string
			if err := tx.QueryRow(ctx, `SELECT pg_get_indexdef(('public.' || $1::text)::regclass)`, name).Scan(&def); err != nil {
				t.Fatalf("%s: the index %s: %v", tb.name, name, err)
			}
			if !strings.Contains(def, " ON "+reg+" ") || !strings.HasSuffix(def, want) {
				t.Errorf("%s: the index %s is %q, want it on the table ending %q", tb.name, name, def, want)
			}
		}
		// Every index but the primary key leads with tenant_id -- not only the named ones.
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i
		                            JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                           WHERE i.indrelid = $1::regclass AND NOT i.indisprimary AND a.attname <> 'tenant_id'`, reg); n != 0 {
			t.Errorf("%s: %d indexes do not lead with tenant_id", tb.name, n)
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_index WHERE indrelid = $1::regclass AND NOT indisprimary`, reg); n != int64(len(tb.indexes)) {
			t.Errorf("%s: %d secondary indexes, want the migration's %d", tb.name, n, len(tb.indexes))
		}

		for _, c := range []struct{ priv, want string }{
			{"SELECT", tb.selects},
			{"INSERT", tb.inserts},
			{"UPDATE", ""},
			{"REFERENCES", ""},
		} {
			if got := opColumns(t, ctx, tx, "tappa_app", tb.name, c.priv); got != c.want {
				t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, tb.name, got, c.want)
			}
		}
		for _, col := range []string{"id", "source", "created_at"} {
			if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = $2
			                             AND has_column_privilege('tappa_app', attrelid, attname, 'INSERT')`, reg, col); n != 0 {
				t.Errorf("tappa_app may write %s.%s", tb.name, col)
			}
		}
		for _, verb := range []string{"UPDATE", "DELETE", "TRUNCATE", "TRIGGER", "REFERENCES"} {
			if opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', $1, $2)::int`, reg, verb) != 0 {
				t.Errorf("tappa_app holds %s on %s", verb, tb.name)
			}
		}
		for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
			if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, $2::regclass, 'SELECT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'INSERT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'UPDATE')
			                                  OR has_table_privilege($1, $2::regclass, 'DELETE'))::int`, role, reg); n != 0 {
				t.Errorf("%s reaches %s", role, tb.name)
			}
		}
	}
}

// TestBusinessDay00160_TheTriggersAndTheirFunctions: each table carries exactly the migration's triggers -- row
// UPDATE OR DELETE and statement TRUNCATE to tappa_forbid_mutation, an AFTER INSERT row trigger to the actor belt,
// and on the person's two tables an AFTER INSERT row trigger to the own-row belt (the tier has none); the two belts
// are INVOKER functions owned by tappa_owner, their search_path pinned, EXECUTE in the owner alone.
func TestBusinessDay00160_TheTriggersAndTheirFunctions(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range businessDayTables {
		var triggers string
		if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(pg_get_triggerdef(oid), E'\n' ORDER BY tgname), '') FROM pg_trigger
		                             WHERE tgrelid = ('public.' || $1::text)::regclass AND NOT tgisinternal`, tb.name).Scan(&triggers); err != nil {
			t.Fatal(err)
		}
		for _, want := range tb.triggers {
			if !strings.Contains(triggers, want) {
				t.Errorf("%s's triggers lack\n  %s\nthey are:\n%s", tb.name, want, triggers)
			}
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = ('public.' || $1::text)::regclass AND NOT tgisinternal`, tb.name); n != int64(len(tb.triggers)) {
			t.Errorf("%s: %d triggers, want %d", tb.name, n, len(tb.triggers))
		}
	}
	for _, fn := range businessDayFunctions {
		var owner, config string
		var definer, appExec, publicExec bool
		if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(p.proowner), p.prosecdef, coalesce(array_to_string(p.proconfig, ';'), ''),
		                                    has_function_privilege('tappa_app', p.oid, 'EXECUTE'),
		                                    EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a WHERE a.grantee = 0)
		                               FROM pg_proc p WHERE p.oid = ('public.' || $1::text || '()')::regprocedure`, fn).Scan(&owner, &definer, &config, &appExec, &publicExec); err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		if owner != "tappa_owner" || definer || appExec || publicExec {
			t.Errorf("%s: owner=%s definer=%v tappa_app EXECUTE=%v PUBLIC EXECUTE=%v, want tappa_owner, INVOKER, neither", fn, owner, definer, appExec, publicExec)
		}
		if !strings.Contains(config, "search_path=pg_catalog, pg_temp") {
			t.Errorf("%s: proconfig %q, want the search_path pinned to pg_catalog, pg_temp", fn, config)
		}
	}
}

// TestBusinessDay00160_RLSTenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED (§6: a tenant_id filter
// in the probe would make 0 rows prove nothing): one row of each table is written for business A as the owner;
// tappa_app in B's context counts 0 of each, in A's context counts A's row (the positive control), with no context
// counts 0; and an insert naming B's tenant from A's context -- B's own admin marked as the actor, so the actor belt
// would pass -- is refused by the policy's WITH CHECK.
func TestBusinessDay00160_RLSTenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := bdhNewWorld(t, ctx, tx), bdhNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, bdhPersonOwnedSQL, a.tenant, a.person, "2026-12-01", "06:00", "backfill", nil)
	aiExec(t, ctx, tx, bdhExceptionSQL, a.tenant, a.person, "2026-12-02", "04:00", a.owner)
	aiExec(t, ctx, tx, bdhTierOwnedSQL, a.tenant, "tenant", nil, nil, "2026-12-01", "05:30", "backfill", nil)
	count := func(tenant uuid.UUID, table string) int64 {
		t.Helper()
		var n int64
		if err := aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n)
		}); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		return n
	}
	for _, tb := range businessDayTables {
		if n := count(b.tenant, tb.name); n != 0 {
			t.Errorf("%s: B's connection sees %d rows with no filter, want 0 (A's row is A's)", tb.name, n)
		}
		if n := count(a.tenant, tb.name); n != 1 {
			t.Errorf("%s: A's connection sees %d rows with no filter, want 1 (its own)", tb.name, n)
		}
		if n := count(uuid.Nil, tb.name); n != 0 {
			t.Errorf("%s: a connection with no tenant context sees %d rows, want 0", tb.name, n)
		}
	}
	for _, c := range b.writes(b.person, b.owner, "2026-12-07") {
		err := mlExec(t, ctx, tx, a.tenant, mlActor(b.owner), c.sql, c.args...)
		opWant(t, err, sqlstateInsufficientPrivi, "A's context inserting a row of B into "+c.table)
		if _, msg := opCode(err); !strings.Contains(msg, "row-level security") {
			t.Errorf("%s: A's context writing B's row was refused by %q, want the policy's WITH CHECK", c.table, msg)
		}
	}
}

// TestBusinessDay00160_RowsAreAppendOnlyForEveryRole: tappa_app may neither UPDATE nor DELETE a row (42501, the grant);
// the owner -- the role a deploy authenticates as -- is refused both by tappa_forbid_mutation (23001), and a TRUNCATE
// too. The row is still there after every attempt.
func TestBusinessDay00160_RowsAreAppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := bdhNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, bdhPersonOwnedSQL, w.tenant, w.person, "2026-12-01", "06:00", "panel", w.owner)
	aiExec(t, ctx, tx, bdhExceptionSQL, w.tenant, w.person, "2026-12-02", "04:00", w.owner)
	aiExec(t, ctx, tx, bdhTierOwnedSQL, w.tenant, "location", w.venue, nil, "2026-12-01", "05:30", "panel", w.owner)
	for _, tb := range businessDayTables {
		update := `UPDATE ` + tb.name + ` SET day_cutoff = '07:00' WHERE tenant_id = $1`
		del := `DELETE FROM ` + tb.name + ` WHERE tenant_id = $1`
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), update, w.tenant), sqlstateInsufficientPrivi, "tappa_app UPDATE of "+tb.name)
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), del, w.tenant), sqlstateInsufficientPrivi, "tappa_app DELETE of "+tb.name)
		opWant(t, opTry(t, ctx, tx, update, w.tenant), sqlstateRestrictViolation, "the owner's UPDATE of "+tb.name)
		opWant(t, opTry(t, ctx, tx, del, w.tenant), sqlstateRestrictViolation, "the owner's DELETE of "+tb.name)
		opWant(t, opTry(t, ctx, tx, `TRUNCATE `+tb.name), sqlstateRestrictViolation, "the owner's TRUNCATE of "+tb.name)
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM `+tb.name+` WHERE tenant_id = $1 AND day_cutoff <> '07:00'`, w.tenant); n != 1 {
			t.Errorf("%s: %d rows after the refused changes, want the one row as written", tb.name, n)
		}
	}
}

// ------------------------------------------------------------------ the belts --

// TestBusinessDay00160_APanelRowNamesTheTransactionsActor (choice 11, 00144's form): in the tappa_app session a row of
// any of the three tables whose writer is not the transaction's marked actor -- no marker, or a colleague's -- is the
// actor belt's 42501, and a marker that is not a uuid fails its cast (22P02); the marked writer passes. tappa_app
// cannot name source, id or created_at (42501, the column grant). The owner's session writes unmarked (the seed and
// the fixtures).
func TestBusinessDay00160_APanelRowNamesTheTransactionsActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := bdhNewWorld(t, ctx, tx)
	colleague := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
	for _, c := range w.writes(w.person, w.owner, "2026-12-07") {
		leaveActorRefused(t, mlExec(t, ctx, tx, w.tenant, mlMark{}, c.sql, c.args...), c.table+", unmarked")
		leaveActorRefused(t, mlExec(t, ctx, tx, w.tenant, mlActor(colleague), c.sql, c.args...), c.table+", a colleague marked")
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlMark{actor: "not-a-uuid"}, c.sql, c.args...), "22P02", c.table+", a marker that is not a uuid")
		mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), c.sql, c.args...), "CONTROL: "+c.table+", its writer marked")
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if err := opTry(t, ctx, sp, c.sql, c.args...); err != nil {
				t.Errorf("the owner's session, unmarked, writing %s: %v", c.table, err)
			}
		})
	}
	for _, c := range []struct{ what, sql string }{
		{"the history's source", `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
		                          VALUES ($1, $2, '2026-12-07', '06:00', 'backfill') RETURNING $3::uuid`},
		{"the history's id", `INSERT INTO employee_day_cutoff_history (id, tenant_id, employee_id, effective_from, day_cutoff, created_by)
		                      VALUES (gen_random_uuid(), $1, $2, '2026-12-07', '06:00', $3)`},
		{"the history's created_at", `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, created_by, created_at)
		                              VALUES ($1, $2, '2026-12-07', '06:00', $3, now())`},
		{"the exception's id", `INSERT INTO employee_day_cutoff_exceptions (id, tenant_id, employee_id, day, day_cutoff, created_by)
		                        VALUES (gen_random_uuid(), $1, $2, '2026-12-07', '06:00', $3)`},
		{"the exception's created_at", `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by, created_at)
		                                VALUES ($1, $2, '2026-12-07', '06:00', $3, now())`},
		{"the tier's source", `INSERT INTO day_cutoff_tier_history (tenant_id, level, effective_from, day_cutoff, source)
		                       VALUES ($1, 'tenant', '2026-12-07', '06:00', 'backfill') RETURNING $2::uuid, $3::uuid`},
		{"the tier's id", `INSERT INTO day_cutoff_tier_history (id, tenant_id, level, effective_from, day_cutoff, created_by)
		                   VALUES (gen_random_uuid(), $1, 'tenant', '2026-12-07', '06:00', $3) RETURNING $2::uuid`},
		{"the tier's created_at", `INSERT INTO day_cutoff_tier_history (tenant_id, level, effective_from, day_cutoff, created_by, created_at)
		                           VALUES ($1, 'tenant', '2026-12-07', '06:00', $3, now()) RETURNING $2::uuid`},
	} {
		opWant(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), c.sql, w.tenant, w.person, w.owner), sqlstateInsufficientPrivi, "tappa_app naming "+c.what)
	}
}

// TestBusinessDay00160_ALinkedManagerWritesNoCutoffOfTheirOwnRow (choice 10, the DB layer -- the Go gate bypassed):
// a manager login linked to the person, writing the person's history or exception as tappa_app with its own marker,
// is the own-row belt's 42501 on day_cutoff_not_on_own_row, its message carrying the phrase the domain names
// ErrOwnCardField by; the same manager writes another person's rows, and the tier of their own venue (the tier names
// no person: no own-row belt); an OWNER linked to their own row writes it.
func TestBusinessDay00160_ALinkedManagerWritesNoCutoffOfTheirOwnRow(t *testing.T) {
	ctx, tx := opTx(t)
	w := bdhNewWorld(t, ctx, tx)
	h := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
	mlLink(t, ctx, tx, w.person, h)
	other := mlEmployee(t, ctx, tx, w.tenant, w.venue)

	bdhOwnRow(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhPersonSQL, w.tenant, w.person, "2026-12-07", "06:00", h), "their own history")
	bdhOwnRow(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhPersonSQL, w.tenant, w.person, "2026-12-07", nil, h), "their own history back to the cascade")
	bdhOwnRow(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhExceptionSQL, w.tenant, w.person, "2026-12-07", "06:00", h), "their own exception")
	bdhOwnRow(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhExceptionSQL, w.tenant, w.person, "2026-12-07", nil, h), "their own exception withdrawn")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhPersonSQL, w.tenant, other, "2026-12-07", "06:00", h), "CONTROL: their history of another person")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhExceptionSQL, w.tenant, other, "2026-12-07", "06:00", h), "CONTROL: their exception of another person")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(h), bdhTierSQL, w.tenant, "location", w.venue, nil, "2026-12-07", "06:00", h),
		"the tier of their own venue (no own-row belt on the tier)")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = 'public.day_cutoff_tier_history'::regclass
	                            AND tgfoid = 'public.day_cutoff_not_on_own_row()'::regprocedure`); n != 0 {
		t.Errorf("the tier table carries %d own-row triggers, want none", n)
	}

	eo := mlEmployee(t, ctx, tx, w.tenant, w.venue)
	mlLink(t, ctx, tx, eo, w.owner)
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), bdhPersonSQL, w.tenant, eo, "2026-12-07", "06:00", w.owner), "the owner's history of their own row")
	mlPasses(t, mlExec(t, ctx, tx, w.tenant, mlActor(w.owner), bdhExceptionSQL, w.tenant, eo, "2026-12-07", "06:00", w.owner), "the owner's exception of their own row")
}

// TestBusinessDay00160_TheChecksAndTheKeys: a cutoff is a minute of the day below 24:00 ('05:00:30' and '24:00' are
// 23514 on each table's *_is_a_minute_of_the_day); a day is finite ('infinity' on *_from_a_day / *_a_day); a panel
// row names a writer and a backfill row none, both ways; the source is one of two; an exception always names its
// writer (23502); the tier's level names its one key (each wrong shape) and the business level carries a value;
// the keys are this business's (23503 on each named composite key); and a venue or a department a tier row names
// cannot be deleted (ON DELETE RESTRICT, as the owner and as tappa_app) -- a department no row names is.
func TestBusinessDay00160_TheChecksAndTheKeys(t *testing.T) {
	ctx, tx := opTx(t)
	w, other := bdhNewWorld(t, ctx, tx), bdhNewWorld(t, ctx, tx)
	check := func(sql, constraint, what string, args ...any) {
		t.Helper()
		leaveWant(t, opTry(t, ctx, tx, sql, args...), sqlstateCheckViolation, constraint, what)
	}
	for _, v := range []string{"05:00:30", "24:00"} {
		check(bdhPersonOwnedSQL, "employee_day_cutoff_history_is_a_minute_of_the_day", "a history cutoff of "+v,
			w.tenant, w.person, "2026-12-07", v, "panel", w.owner)
		check(bdhExceptionSQL, "employee_day_cutoff_exceptions_is_a_minute_of_the_day", "an exception cutoff of "+v,
			w.tenant, w.person, "2026-12-07", v, w.owner)
		check(bdhTierOwnedSQL, "day_cutoff_tier_history_is_a_minute_of_the_day", "a tier cutoff of "+v,
			w.tenant, "location", w.venue, nil, "2026-12-07", v, "panel", w.owner)
	}
	for _, d := range []string{"infinity", "-infinity"} {
		check(bdhPersonOwnedSQL, "employee_day_cutoff_history_from_a_day", "a history from "+d,
			w.tenant, w.person, d, "06:00", "panel", w.owner)
		check(bdhExceptionSQL, "employee_day_cutoff_exceptions_a_day", "an exception on "+d,
			w.tenant, w.person, d, "06:00", w.owner)
		check(bdhTierOwnedSQL, "day_cutoff_tier_history_from_a_day", "a tier row from "+d,
			w.tenant, "location", w.venue, nil, d, "06:00", "panel", w.owner)
	}
	check(bdhPersonOwnedSQL, "employee_day_cutoff_history_panel_rows_name_a_writer", "a backfill history row naming a writer",
		w.tenant, w.person, "2026-12-07", "06:00", "backfill", w.owner)
	check(bdhPersonOwnedSQL, "employee_day_cutoff_history_panel_rows_name_a_writer", "a panel history row naming no writer",
		w.tenant, w.person, "2026-12-07", "06:00", "panel", nil)
	check(bdhPersonOwnedSQL, "employee_day_cutoff_history_source_known", "a history source outside the two",
		w.tenant, w.person, "2026-12-07", "06:00", "api", nil)
	check(bdhTierOwnedSQL, "day_cutoff_tier_history_panel_rows_name_a_writer", "a backfill tier row naming a writer",
		w.tenant, "location", w.venue, nil, "2026-12-07", "06:00", "backfill", w.owner)
	check(bdhTierOwnedSQL, "day_cutoff_tier_history_panel_rows_name_a_writer", "a panel tier row naming no writer",
		w.tenant, "location", w.venue, nil, "2026-12-07", "06:00", "panel", nil)
	check(bdhTierOwnedSQL, "day_cutoff_tier_history_source_known", "a tier source outside the two",
		w.tenant, "location", w.venue, nil, "2026-12-07", "06:00", "api", nil)
	opWant(t, opTry(t, ctx, tx, bdhExceptionSQL, w.tenant, w.person, "2026-12-07", "06:00", nil), sqlstateNotNullViolation, "an exception naming no writer")

	for _, c := range []struct {
		what     string
		level    string
		loc, dep any
	}{
		{"the business naming a venue", "tenant", w.venue, nil},
		{"the business naming a department", "tenant", nil, w.department},
		{"a branch naming no venue", "location", nil, nil},
		{"a branch naming a department too", "location", w.venue2, w.department},
		{"a department naming no department", "department", nil, nil},
		{"a department naming a venue too", "department", w.venue2, w.department},
		{"a level outside the three", "holding", nil, nil},
	} {
		check(bdhTierOwnedSQL, "day_cutoff_tier_history_level_names_its_key", c.what,
			w.tenant, c.level, c.loc, c.dep, "2026-12-07", "06:00", "backfill", nil)
	}
	check(bdhTierOwnedSQL, "day_cutoff_tier_history_business_has_a_value", "the business inheriting",
		w.tenant, "tenant", nil, nil, "2026-12-07", nil, "backfill", nil)
	// The controls of the shapes: each level with its own key, a branch and a department inheriting (NULL).
	for _, c := range []struct {
		level    string
		loc, dep any
		cutoff   any
	}{{"tenant", nil, nil, "06:00"}, {"location", w.venue, nil, nil}, {"department", nil, w.department, nil}} {
		if err := opTry(t, ctx, tx, bdhTierOwnedSQL, w.tenant, c.level, c.loc, c.dep, "2026-12-07", c.cutoff, "backfill", nil); err != nil {
			t.Errorf("CONTROL: a %s row with its own key: %v", c.level, err)
		}
	}

	fk := func(sql, constraint, what string, args ...any) {
		t.Helper()
		leaveWant(t, opTry(t, ctx, tx, sql, args...), sqlstateForeignKeyViolation, constraint, what)
	}
	fk(bdhPersonOwnedSQL, "employee_day_cutoff_history_employee_fk", "a history of another business's person",
		w.tenant, other.person, "2026-12-07", "06:00", "backfill", nil)
	fk(bdhPersonOwnedSQL, "employee_day_cutoff_history_created_by_fk", "a history by another business's admin",
		w.tenant, w.person, "2026-12-07", "06:00", "panel", other.owner)
	fk(bdhExceptionSQL, "employee_day_cutoff_exceptions_employee_fk", "an exception of another business's person",
		w.tenant, other.person, "2026-12-07", "06:00", w.owner)
	fk(bdhExceptionSQL, "employee_day_cutoff_exceptions_created_by_fk", "an exception by another business's admin",
		w.tenant, w.person, "2026-12-07", "06:00", other.owner)
	fk(bdhTierOwnedSQL, "day_cutoff_tier_history_location_fk", "a branch of another business's venue",
		w.tenant, "location", other.venue, nil, "2026-12-07", "06:00", "backfill", nil)
	fk(bdhTierOwnedSQL, "day_cutoff_tier_history_department_fk", "a department of another business",
		w.tenant, "department", nil, other.department, "2026-12-07", "06:00", "backfill", nil)
	fk(bdhTierOwnedSQL, "day_cutoff_tier_history_created_by_fk", "a tier row by another business's admin",
		w.tenant, "location", w.venue, nil, "2026-12-07", "06:00", "panel", other.owner)

	// ON DELETE RESTRICT: a venue and a department a tier row names are kept.
	venue3, dept3, spare := uuid.New(), uuid.New(), uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 Venue Three')`, venue3, w.tenant)
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-28 Bar'), ($4, $2, $3, 'M17-28 Spare')`,
		dept3, w.tenant, venue3, spare)
	aiExec(t, ctx, tx, bdhTierOwnedSQL, w.tenant, "department", nil, dept3, "2026-12-07", "06:00", "backfill", nil)
	fk(`DELETE FROM departments WHERE id = $1`, "day_cutoff_tier_history_department_fk", "the owner deleting a department a tier row names", dept3)
	leaveWant(t, mlExec(t, ctx, tx, w.tenant, mlMark{}, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2`, w.tenant, dept3),
		sqlstateForeignKeyViolation, "day_cutoff_tier_history_department_fk", "tappa_app deleting a department a tier row names")
	if err := opTry(t, ctx, tx, `DELETE FROM departments WHERE id = $1`, spare); err != nil {
		t.Fatalf("CONTROL: a department no tier row names is deleted: %v", err)
	}
	venue4 := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 Venue Four')`, venue4, w.tenant)
	aiExec(t, ctx, tx, bdhTierOwnedSQL, w.tenant, "location", venue4, nil, "2026-12-07", "06:00", "backfill", nil)
	fk(`DELETE FROM locations WHERE id = $1`, "day_cutoff_tier_history_location_fk", "the owner deleting a venue a tier row names", venue4)
	leaveWant(t, mlExec(t, ctx, tx, w.tenant, mlMark{}, `DELETE FROM locations WHERE tenant_id = $1 AND id = $2`, w.tenant, venue4),
		sqlstateForeignKeyViolation, "day_cutoff_tier_history_location_fk", "tappa_app deleting a venue a tier row names")
}

// ------------------------------------------------------------------ the store --

// TestBusinessDay00160_TheStoreRunsAsTappaApp: every statement of db/queries/businessday.sql runs through
// store.New as tappa_app in the business's context -- a missing GRANT is visible only to a test that runs as
// tappa_app (the card's "Eksik GRANT" trap): the three INSERTs (the writer marked), the person's lock, the three
// panel reads, and the tap path's one narrowed read, which returns every kind it names (the business, the branch of
// the person's unit, the person, the window's exception, the unit) and nothing of another business.
func TestBusinessDay00160_TheStoreRunsAsTappaApp(t *testing.T) {
	ctx, tx := opTx(t)
	w, other := bdhNewWorld(t, ctx, tx), bdhNewWorld(t, ctx, tx)
	for _, x := range []bdhWorld{w, other} {
		aiExec(t, ctx, tx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
		                    VALUES ($1, $2, $3, '2000-01-03', 'backfill')`, x.tenant, x.person, x.venue)
		aiExec(t, ctx, tx, bdhTierOwnedSQL, x.tenant, "tenant", nil, nil, "2000-01-01", "05:00", "backfill", nil)
	}
	date := func(s string) pgtype.Date {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return pgtype.Date{Time: d, Valid: true}
	}
	clock := func(h, m int) pgtype.Time {
		return pgtype.Time{Microseconds: int64(h*60+m) * 60 * 1_000_000, Valid: true}
	}
	err := mlApp(t, ctx, tx, w.tenant, mlActor(w.owner), func(app pgx.Tx) error {
		q := store.New(app)
		if _, err := q.InsertDayCutoffTierHistory(ctx, store.InsertDayCutoffTierHistoryParams{TenantID: w.tenant, Level: "location",
			LocationID: &w.venue, EffectiveFrom: date("2026-12-01"), DayCutoff: clock(6, 0), CreatedBy: &w.owner}); err != nil {
			return err
		}
		if _, err := q.InsertEmployeeDayCutoffHistory(ctx, store.InsertEmployeeDayCutoffHistoryParams{TenantID: w.tenant,
			EmployeeID: w.person, EffectiveFrom: date("2026-12-01"), DayCutoff: clock(4, 30), CreatedBy: &w.owner}); err != nil {
			return err
		}
		if _, err := q.InsertEmployeeDayCutoffException(ctx, store.InsertEmployeeDayCutoffExceptionParams{TenantID: w.tenant,
			EmployeeID: w.person, Day: date("2026-12-10"), DayCutoff: clock(23, 0), CreatedBy: w.owner}); err != nil {
			return err
		}
		if p, err := q.LockEmployeeForDayCutoff(ctx, store.LockEmployeeForDayCutoffParams{TenantID: w.tenant, EmployeeID: w.person}); err != nil {
			return err
		} else if p.ID != w.person || p.Status != "active" {
			t.Errorf("the person's lock read %+v", p)
		}
		hist, err := q.ListEmployeeDayCutoffHistory(ctx, store.ListEmployeeDayCutoffHistoryParams{TenantID: w.tenant, EmployeeID: w.person})
		if err != nil {
			return err
		}
		if len(hist) != 1 || hist[0].Source != "panel" || hist[0].CreatedBy == nil || *hist[0].CreatedBy != w.owner || hist[0].DayCutoff != clock(4, 30) {
			t.Errorf("the person's history read %+v, want the one panel row", hist)
		}
		exc, err := q.ListEmployeeDayCutoffExceptionsOn(ctx, store.ListEmployeeDayCutoffExceptionsOnParams{TenantID: w.tenant, EmployeeID: w.person, Day: date("2026-12-10")})
		if err != nil {
			return err
		}
		if len(exc) != 1 || exc[0].CreatedBy != w.owner || exc[0].DayCutoff != clock(23, 0) {
			t.Errorf("the day's exceptions read %+v, want the one row", exc)
		}
		tier, err := q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{TenantID: w.tenant, Level: "location", LocationID: &w.venue})
		if err != nil {
			return err
		}
		if len(tier) != 1 || tier[0].Source != "panel" || tier[0].DayCutoff != clock(6, 0) {
			t.Errorf("the venue's tier read %+v, want the one panel row", tier)
		}
		business, err := q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{TenantID: w.tenant, Level: "tenant"})
		if err != nil {
			return err
		}
		if len(business) != 1 || business[0].Source != "backfill" || business[0].CreatedBy != nil {
			t.Errorf("the business's tier read %+v, want the one backfill row", business)
		}
		rows, err := q.ListBusinessDayRows(ctx, store.ListBusinessDayRowsParams{TenantID: w.tenant, EmployeeID: w.person,
			FromDay: date("2026-12-07"), ThroughDay: date("2026-12-13")})
		if err != nil {
			return err
		}
		kinds := map[string]int{}
		for _, r := range rows {
			kinds[r.Kind]++
			if r.Kind == "location" && (r.LocationID == nil || *r.LocationID != w.venue) {
				t.Errorf("a branch row of %v, want the unit's venue", r.LocationID)
			}
		}
		want := map[string]int{"tenant": 1, "location": 1, "person": 1, "exception": 1, "unit": 1}
		if len(kinds) != len(want) {
			t.Errorf("the narrowed read returned kinds %v, want %v", kinds, want)
		}
		for k, n := range want {
			if kinds[k] != n {
				t.Errorf("the narrowed read returned %d %q rows, want %d (all: %v)", kinds[k], k, n, kinds)
			}
		}
		// Another business's person, asked with this business's tenant: nothing (the explicit filter and RLS).
		none, err := q.ListBusinessDayRows(ctx, store.ListBusinessDayRowsParams{TenantID: w.tenant, EmployeeID: other.person,
			FromDay: date("2026-12-07"), ThroughDay: date("2026-12-13")})
		if err != nil {
			return err
		}
		for _, r := range none {
			if r.Kind != "tenant" {
				t.Errorf("another business's person read a %q row through this business", r.Kind)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("the store as tappa_app: %v", err)
	}
}

// ---------------------------------------------------------------- the migration --

// TestBusinessDay00160_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with lock_timeout --
// the Up's keys take SHARE ROW EXCLUSIVE on five parents, the Down's LOCK ACCESS EXCLUSIVE on them.
func TestBusinessDay00160_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, businessDayFile)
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
			t.Errorf("%s's %s opens with %q, want %q", businessDayFile, name, first, want)
		}
	}
}

// bdhBackfilled is one starting row as the Up wrote it.
type bdhBackfilled struct {
	from, cutoff, source string
	writer               bool
}

// TestBusinessDay00160_TheBackfillAndTheDown is the card's migration criteria, in this test's transaction (rolled
// back), with the tables the Down locks taken first (lockForDowns):
//
//   - a panel row of any of the three tables (an exception is always one): the Down is 55000 naming 00160 and drops
//     nothing;
//   - as tappa_app the Down is 42501 and drops nothing;
//   - with the panel rows set aside the Down drops the three tables and both functions, taking no strong lock outside
//     the tables it names;
//   - as tappa_app the Up then refuses (42501, its runner guard) before it creates anything;
//   - the Up again: every business gets one 'backfill' tier row, no writer, of tenants.day_cutoff, from the day the
//     business was created IN ITS ZONE (2026-06-14T22:30Z is 15 June in Malta, 2026-06-15T02:30Z is 14 June in New
//     York -- the same day workweek.DateIn gives); a venue, a department and a person whose column is set get one each,
//     of that value, from the same day; one whose column is NULL gets none;
//   - the coverage query is 0 after the Up -- over the whole database, not only the fixtures.
func TestBusinessDay00160_TheBackfillAndTheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, businessDayFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, businessDayDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00160's Down, want %v", got, businessDayDownTables)
	}
	lockForDowns(t, ctx, tx, businessDayDownTables)
	aiExec(t, ctx, tx, businessDaySetAsideSQL)
	const tables = `SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace
	                 AND relname IN ('employee_day_cutoff_history', 'employee_day_cutoff_exceptions', 'day_cutoff_tier_history')`

	w := bdhNewWorld(t, ctx, tx)
	for _, c := range []struct{ what, sql string }{
		{"a panel history row", `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, created_by)
		                         VALUES ($1, $2, '2026-12-07', '06:00', $3) RETURNING $4::uuid`},
		{"an exception", `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
		                  VALUES ($1, $2, '2026-12-07', NULL, $3) RETURNING $4::uuid`},
		{"a panel tier row", `INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, effective_from, day_cutoff, created_by)
		                      VALUES ($1, 'location', $4, '2026-12-07', NULL, $3) RETURNING $2::uuid`},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, c.sql, w.tenant, w.person, w.owner, w.venue)
			err := holdingNestedRun(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00160 Down") {
				t.Errorf("the Down over %s answered %v, want 55000 naming 00160", c.what, err)
			}
			if n := opInt(t, ctx, sp, tables); n != 3 {
				t.Errorf("the Down refused over %s left %d of the three tables, want 3", c.what, n)
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		opWant(t, err, sqlstateInsufficientPrivi, "the Down as tappa_app")
		if n := opInt(t, ctx, sp, tables); n != 3 {
			t.Errorf("the Down as tappa_app left %d of the three tables, want 3", n)
		}
	})

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00160 Down")
		if n := opInt(t, ctx, sp, tables); n != 0 {
			t.Fatalf("after 00160's Down %d of the three tables are still there", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = ANY ($1)`, businessDayFunctions); n != 0 {
			t.Fatalf("after 00160's Down %d of the two functions are still there", n)
		}
		if extra := strongTableLocksOutside(t, ctx, sp, businessDayDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}

		// The runner guard: as tappa_app, the Up refuses before it creates anything.
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, up).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00160 (M17-28): the running role") {
			t.Fatalf("the Up as tappa_app answered %v, want 42501 naming 00160's runner guard", err)
		}

		at := func(s string) time.Time {
			v, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		malta, york := uuid.New(), uuid.New()
		maltaBorn, yorkBorn := at("2026-06-14T22:30:00Z"), at("2026-06-15T02:30:00Z")
		const maltaDay, yorkDay = "2026-06-15", "2026-06-14"
		for _, c := range []struct {
			zone, day string
			born      time.Time
		}{{"Europe/Malta", maltaDay, maltaBorn}, {"America/New_York", yorkDay, yorkBorn}} {
			loc, err := time.LoadLocation(c.zone)
			if err != nil {
				t.Fatal(err)
			}
			if got := workweek.DateIn(c.born, loc).String(); got != c.day {
				t.Fatalf("PREMISE: workweek.DateIn(%s, %s) = %s, the fixture expects %s", c.born.Format(time.RFC3339), c.zone, got, c.day)
			}
		}
		aiExec(t, ctx, sp, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone, day_cutoff, created_at)
		                    VALUES ($1, 'M17-28 Malta', $2, 'restaurant', 'multi', 'Europe/Malta', '06:30', $3)`, malta, "VAT-M1728-"+malta.String(), maltaBorn)
		aiExec(t, ctx, sp, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone, created_at)
		                    VALUES ($1, 'M17-28 York', $2, 'restaurant', 'single', 'America/New_York', $3)`, york, "VAT-M1728-"+york.String(), yorkBorn)
		setVenue, nullVenue, yorkVenue := uuid.New(), uuid.New(), uuid.New()
		aiExec(t, ctx, sp, `INSERT INTO locations (id, tenant_id, name, day_cutoff) VALUES ($1, $2, 'M17-28 Set', '04:15'), ($3, $2, 'M17-28 Unset', NULL)`,
			setVenue, malta, nullVenue)
		aiExec(t, ctx, sp, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 York')`, yorkVenue, york)
		setDept, nullDept := uuid.New(), uuid.New()
		aiExec(t, ctx, sp, `INSERT INTO departments (id, tenant_id, location_id, name, day_cutoff) VALUES ($1, $2, $3, 'M17-28 Set', '07:00'), ($4, $2, $3, 'M17-28 Unset', NULL)`,
			setDept, malta, nullVenue, nullDept)
		setEmp, nullEmp, yorkEmp := uuid.New(), uuid.New(), uuid.New()
		for _, e := range []struct {
			id, tenant, venue uuid.UUID
			cutoff            any
		}{{setEmp, malta, nullVenue, "03:45"}, {nullEmp, malta, setVenue, nil}, {yorkEmp, york, yorkVenue, "02:00"}} {
			aiExec(t, ctx, sp, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, day_cutoff)
			                    VALUES ($1, $2, $3, 'M17-28 Walk', 'active', now(), $4::time)`, e.id, e.tenant, e.venue, e.cutoff)
		}

		opRunSection(t, ctx, sp, up, "00160 Up again")

		read := func(sql string, args ...any) []bdhBackfilled {
			t.Helper()
			rows, err := sp.Query(ctx, sql, args...)
			if err != nil {
				t.Fatal(err)
			}
			out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (bdhBackfilled, error) {
				var x bdhBackfilled
				var cutoff *string
				err := r.Scan(&x.from, &cutoff, &x.source, &x.writer)
				if cutoff != nil {
					x.cutoff = *cutoff
				}
				return x, err
			})
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		const tierRows = `SELECT effective_from::text, to_char(day_cutoff, 'HH24:MI'), source, created_by IS NOT NULL
		                    FROM day_cutoff_tier_history
		                   WHERE tenant_id = $1 AND level = $2
		                     AND location_id IS NOT DISTINCT FROM $3::uuid AND department_id IS NOT DISTINCT FROM $4::uuid`
		const personRows = `SELECT effective_from::text, to_char(day_cutoff, 'HH24:MI'), source, created_by IS NOT NULL
		                      FROM employee_day_cutoff_history WHERE tenant_id = $1 AND employee_id = $2`
		for _, c := range []struct {
			what string
			got  []bdhBackfilled
			want []bdhBackfilled
		}{
			{"Malta's business", read(tierRows, malta, "tenant", nil, nil), []bdhBackfilled{{maltaDay, "06:30", "backfill", false}}},
			{"New York's business (the column's default)", read(tierRows, york, "tenant", nil, nil), []bdhBackfilled{{yorkDay, "05:00", "backfill", false}}},
			{"a venue with a cutoff", read(tierRows, malta, "location", setVenue, nil), []bdhBackfilled{{maltaDay, "04:15", "backfill", false}}},
			{"a venue with none", read(tierRows, malta, "location", nullVenue, nil), nil},
			{"a department with a cutoff", read(tierRows, malta, "department", nil, setDept), []bdhBackfilled{{maltaDay, "07:00", "backfill", false}}},
			{"a department with none", read(tierRows, malta, "department", nil, nullDept), nil},
			{"a person with a cutoff", read(personRows, malta, setEmp), []bdhBackfilled{{maltaDay, "03:45", "backfill", false}}},
			{"a person with none", read(personRows, malta, nullEmp), nil},
			{"a New York person with a cutoff", read(personRows, york, yorkEmp), []bdhBackfilled{{yorkDay, "02:00", "backfill", false}}},
		} {
			if !slices.Equal(c.got, c.want) {
				t.Errorf("%s: the backfill wrote %+v, want %+v", c.what, c.got, c.want)
			}
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM employee_day_cutoff_exceptions`); n != 0 {
			t.Errorf("the Up wrote %d exceptions, want none (an exception is a panel row)", n)
		}
		if n := opInt(t, ctx, sp, businessDayCoverageSQL); n != 0 {
			t.Errorf("the coverage query found %d set levels without a starting row after the Up, want 0", n)
		}
	})
}
