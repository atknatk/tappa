package db

// leave00180_test.go -- M17-56's migration 00180 on real Postgres: the Up refuses a standing request marker before it
// changes anything; the Down refuses over an employee's request (55000) and as tappa_app (42501), and otherwise gives
// back 00144's three bodies verbatim and 00144's columns and origin CHECK, and the Up takes them again. The belts' arms
// themselves are internal/domain/leave's request_db_test.go (Go and the database, each with its CONTROL).

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	leaveRequestFile = "00180_let_an_employee_ask_for_leave.sql"
	// leaveRequestMigration is 00180's number: its Down refuses while an employee's request exists, and the leave
	// domain's request tests commit them.
	leaveRequestMigration = 180
)

// leaveRequestSetAsideSQL lifts 00180's Down refusal inside a walk's transaction: every employee's request and its
// steps (the CHECKs keep a writerless row and a requester_link on a request alone). The two tables are append-only for
// every role, so the triggers are set aside for the statements; the rollback brings the rows back.
const leaveRequestSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.leave_steps WHERE record_id IN (SELECT id FROM public.leave_records WHERE origin = 'employee');
DELETE FROM public.leave_records WHERE origin = 'employee';
SET LOCAL session_replication_role = origin;`

// leaveRequestBodies are the three functions 00180 replaces whole.
var leaveRequestBodies = []string{"leave_names_the_actor", "leave_records_writer_may_decide", "leave_steps_writer_may_decide"}

// leaveBody is a function's body as a migration's Up writes it -- the text between its $$ quotes, which pg_proc.prosrc
// holds.
func leaveBody(t *testing.T, file, name string) string {
	t.Helper()
	fn := mlFunction(t, file, name)
	i := strings.Index(fn, "AS $$")
	j := strings.LastIndex(fn, "$$;")
	if i < 0 || j <= i {
		t.Fatalf("PREMISE: %s's %s has no $$ body", file, name)
	}
	return fn[i+len("AS $$") : j]
}

// TestLeaveRequest00180_TheUpRefusesAStandingMarker (00126's rule, the coordinator's GO): before the Up changes a
// column or a body it refuses (55000) a role or database default naming the request marker.
func TestLeaveRequest00180_TheUpRefusesAStandingMarker(t *testing.T) {
	up, _ := opMigrationSections(t, leaveRequestFile)
	g, d := strings.Index(up, "pg_catalog.pg_db_role_setting"), strings.Index(up, "ALTER TABLE public.leave_records")
	if g < 0 || d < 0 || g > d || !strings.Contains(up[g:d], "IN ('tappa.leave_requester')") ||
		!strings.Contains(up[g:d], "object_not_in_prerequisite_state") {
		t.Errorf("00180's Up does not refuse a role or database default naming the request marker before its first change (%d, %d)", g, d)
	}
}

// TestLeaveRequest00180_TheDown (the card's Down rule): over an employee's request it refuses (55000) and changes
// nothing; as tappa_app it refuses at its runner guard (42501); run, the three bodies are 00144's byte for byte,
// requester_link is gone, created_by is NOT NULL again and the origin CHECK is 00144's two; the Up takes 00180's back.
func TestLeaveRequest00180_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, leaveRequestFile)
	lockForDowns(t, ctx, tx, downTables(down))
	aiExec(t, ctx, tx, leaveRequestSetAsideSQL)
	live := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, fn := range leaveRequestBodies {
			var src string
			if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1 AND pronamespace = 'public'::regnamespace`, fn).Scan(&src); err != nil {
				t.Fatal(err)
			}
			out[fn] = src
		}
		return out
	}
	shape := func() (link bool, writerNullable bool, origin string) {
		t.Helper()
		link = opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.leave_records'::regclass
		                          AND attname = 'requester_link' AND NOT attisdropped`) == 1
		writerNullable = opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.leave_records'::regclass
		                                    AND attname = 'created_by' AND NOT attnotnull`) == 1
		origin, _ = opConstraint(t, ctx, tx, "leave_records", "leave_records_origin_known")
		return link, writerNullable, origin
	}
	for _, fn := range leaveRequestBodies {
		if got, want := live()[fn], leaveBody(t, leaveRequestFile, fn); got != want {
			t.Fatalf("PREMISE: the live %s is not 00180's", fn)
		}
	}
	if link, nullable, origin := shape(); !link || !nullable || !strings.Contains(origin, "'employee'") {
		t.Fatalf("PREMISE: at HEAD requester_link %v, created_by nullable %v, origin %s", link, nullable, origin)
	}

	w := leaveNewWorld(t, ctx, tx)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin)
		                    VALUES ($1, $2, 'annual', $3::date, $3::date, 'pending', 'employee')`, w.tenant, w.person, leaveDay(t, 0))
		var pg *pgconn.PgError
		if err := opTry(t, ctx, sp, down); !errors.As(err, &pg) || pg.Code != "55000" || !strings.Contains(pg.Message, "migration 00180 Down") {
			t.Errorf("the Down over an employee's request answered %v, want 55000 naming 00180's Down", err)
		}
	})
	if link, _, _ := shape(); !link {
		t.Fatal("the refused Down dropped requester_link")
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00180 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00180's runner guard", err)
		}
	})

	opRunSection(t, ctx, tx, down, "00180's Down")
	after := live()
	for _, fn := range leaveRequestBodies {
		if after[fn] != leaveBody(t, leaveFile, fn) {
			t.Errorf("after the Down %s is not 00144's body", fn)
		}
	}
	if link, nullable, origin := shape(); link || nullable || strings.Contains(origin, "'employee'") ||
		!strings.Contains(origin, "'shift_plan'::text, 'work_hours'::text]") {
		t.Errorf("after the Down requester_link %v, created_by nullable %v, origin %s; want 00144's", link, nullable, origin)
	}
	for _, c := range []string{"leave_records_writer_unless_requested", "leave_records_request_is_pending",
		"leave_records_request_types", "leave_records_link_on_request_only", "leave_records_requester_link_fk"} {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conname = $1`, c); n != 0 {
			t.Errorf("after the Down %s stands", c)
		}
	}

	opRunSection(t, ctx, tx, up, "00180's Up again")
	for _, fn := range leaveRequestBodies {
		if live()[fn] != leaveBody(t, leaveRequestFile, fn) {
			t.Errorf("after the Up again %s is not 00180's", fn)
		}
	}
	if link, nullable, origin := shape(); !link || !nullable || !strings.Contains(origin, "'employee'") {
		t.Errorf("after the Up again requester_link %v, created_by nullable %v, origin %s", link, nullable, origin)
	}
}

// TestLeaveRequest00180_TheUpIsOnlyAddedArms (the header's "byte for byte"): each of 00180's three bodies holds 00144's
// lines in order -- the new lines are additions and the one changed line of four eyes. CONTROL: a body with a 00144
// line dropped is caught.
func TestLeaveRequest00180_TheUpIsOnlyAddedArms(t *testing.T) {
	// The lines 00180 rewrites (not adds): the step belt's record read and four eyes' writer. Lines are compared with
	// their spaces collapsed (a DECLARE block realigns when a variable joins it).
	norm := func(l string) string { return strings.Join(strings.Fields(l), " ") }
	rewritten := map[string]bool{
		"SELECT r.employee_id, r.born_status, r.type_code, r.created_by":                           true,
		"INTO v_employee, v_born, v_type, v_born_by":                                               true,
		"v_put_pending := CASE WHEN v_born = 'pending' THEN v_born_by ELSE v_submit_by::uuid END;": true,
	}
	keeps := func(old, new string) string {
		lines := strings.Split(new, "\n")
		i := 0
		for _, l := range strings.Split(old, "\n") {
			if rewritten[norm(l)] {
				continue
			}
			for i < len(lines) && norm(lines[i]) != norm(l) {
				i++
			}
			if i == len(lines) {
				return l
			}
			i++
		}
		return ""
	}
	for _, fn := range leaveRequestBodies {
		old, new := leaveBody(t, leaveFile, fn), leaveBody(t, leaveRequestFile, fn)
		if lost := keeps(old, new); lost != "" {
			t.Errorf("00180's %s drops or reorders 00144's line %q", fn, lost)
		}
	}
	old := leaveBody(t, leaveFile, "leave_names_the_actor")
	dropped := strings.Replace(leaveBody(t, leaveRequestFile, "leave_names_the_actor"), "    RETURN NULL;\nEND;", "END;", 1)
	if keeps(old, dropped) == "" {
		t.Error("CONTROL: a body missing a 00144 line is not caught")
	}
}
