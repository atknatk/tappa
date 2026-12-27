package db

// managerlinkowner_test.go -- M17-51 (ADR 0037 T148-4; docs/plan/m17-ik.md M17-51): migration 00135, the owner arm on
// a change of employees.admin_user_id, by direct statement as tappa_app in the business's context (the domain's
// gates bypassed), and the two pinned writers of the column (the scan).
//
// The world is mlNewWorld's (managerlink_test.go): KM with two owners, two head-office managers, a branch manager and
// a disabled one, their employee rows linked by the owner. Every probe runs in a savepoint that is always rolled back.

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
)

const mloArm = "manager_link_needs_an_owner"

// TestManagerLinkOwner00135_OnlyAnOwnerWhoCanSignInChangesALink: linking, relinking and unlinking a row pass with an
// active owner of the row's business as the actor; every other actor -- none, an empty one, a head-office manager, a
// branch manager, a disabled login, an owner who refused the row (unlinked_at), another business's owner, a login of no
// business -- and a system source beside the owner (the /v1 runner's 'api', a migration's) are refused with the arm's
// constraint name, and no refusal carries an id. The owner role in C's context with C's owner as the actor is refused on
// KM's row (the resolver answers only for the transaction's own business: fail-closed).
//
// MUTATION (measured, M17-51, the builder's own database, restored and its sha256 checked): the resolver clause switched off
// -> the head-office manager's link, unlink and relink pass, red; the source clause switched off -> the owner beside the
// /v1 runner's source passes, red.
func TestManagerLinkOwner00135_OnlyAnOwnerWhoCanSignInChangesALink(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	refused := mlAdmin(t, ctx, tx, w.km, "owner", "active")
	aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, refused)
	link := `UPDATE employees SET admin_user_id = $2 WHERE id = $1`
	unlink := `UPDATE employees SET admin_user_id = NULL WHERE id = $1`

	for _, c := range []struct {
		what string
		mark mlMark
		msg  string
	}{
		{"no marker", mlMark{}, "needs an owner as the transaction's actor, and none is set"},
		{"an empty marker", mlMark{actor: ""}, "needs an owner as the transaction's actor, and none is set"},
		{"a head-office manager", mlActor(w.head2), "needs an owner of the row's business who can sign in"},
		{"a branch manager", mlActor(w.branch), "needs an owner of the row's business who can sign in"},
		{"a disabled login", mlActor(w.disabled), "needs an owner of the row's business who can sign in"},
		{"an owner who refused the row", mlActor(refused), "needs an owner of the row's business who can sign in"},
		{"another business's owner", mlActor(w.cOwner), "needs an owner of the row's business who can sign in"},
		{"a login of no business", mlActor(uuid.New()), "needs an owner of the row's business who can sign in"},
		{"the owner beside the /v1 runner's source", mlMark{actor: w.owner.String(), source: "api"}, "a system writer does not carry it"},
		{"the owner beside a migration's source", mlMark{actor: w.owner.String(), source: "migration"}, "a system writer does not carry it"},
	} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, link, w.eOther, w.head2), mlCodeCheck, mloArm, c.msg, c.what+": a new link")
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, unlink, w.eHead), mlCodeCheck, mloArm, c.msg, c.what+": an unlink")
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, link, w.eHead, w.head2), mlCodeCheck, mloArm, c.msg, c.what+": a relink")
	}
	// The manager whose row it is, too: the "unlink -> decide -> relink" of ADR 0037 §5 needs an owner at both ends.
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), unlink, w.eHead), mlCodeCheck, mloArm,
		"needs an owner of the row's business who can sign in", "the linked manager unlinking their own row")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), link, w.eOther, w.head), mlCodeCheck, mloArm,
		"needs an owner of the row's business who can sign in", "a manager linking another row to themselves")

	for _, o := range []uuid.UUID{w.owner, w.ownerU} {
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(o), link, w.eOther, w.head2), "CONTROL: an owner links a row")
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(o), link, w.eHead, w.head2), "CONTROL: an owner relinks a row")
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(o), unlink, w.eHead), "CONTROL: an owner unlinks a row")
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), link, w.eOwner, w.owner), "CONTROL: the owner's own row, the same link (no change)")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.ownerU), link, w.eOwnerU, w.ownerU), "CONTROL: an owner links their own row")

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.c.String(), w.cOwner.String())
		mlRefused(t, opTry(t, ctx, sp, link, w.eOther, w.head2), mlCodeCheck, mloArm, "needs an owner of the row's business who can sign in",
			"the owner role in C's context, C's owner as the actor, KM's row")
	})
}

// TestManagerLinkOwner00135_OnlyAChangedLinkEntersIt: the update arm's WHEN -- a statement that names the column and
// leaves its value (SET admin_user_id = admin_user_id), and an UPDATE of another column of a linked row, pass with no
// marker; and the born arm's WHEN -- a row born with no link passes with no marker.
//
// MUTATION (measured, M17-51, the builder's own database, restored and its sha256 checked): the update trigger
// re-created without its WHEN -> the same-value statement is refused, red; the born trigger re-created without its
// WHEN -> the row born unlinked is refused, red.
func TestManagerLinkOwner00135_OnlyAChangedLinkEntersIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, `UPDATE employees SET admin_user_id = admin_user_id WHERE id = $1`, w.eHead),
		"the same value, no marker")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, `UPDATE employees SET full_name = 'Renamed' WHERE id = $1`, w.eHead),
		"another column of a linked row, no marker")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, `INSERT INTO employees (tenant_id, location_id, full_name) VALUES ($1, $2, 'Unborn')`,
		w.km, w.kmVenue), "a row born unlinked, no marker")
}

// TestManagerLinkOwner00135_ARowBornLinkedIsTheCarryOrAnOwners (round 1 of the M17-51 audit; ADR 0037 §6): a row born
// linked passes when its link is the carry the database computes by CreateEmployee's rule -- the newest deactivated row
// of this business with this address (deactivated_at DESC NULLS LAST, then the greatest id) -- whoever the actor, or
// none; or when the actor is an owner who can sign in. Refused (the arm's constraint, the update arm's sentences): a
// manager's born link with no carry, with another address's carry, with an older row's link where a newer row carries
// another, with no address; no marker and no carry; a system source even beside the carry (the API never carries).
// tappa_app's COPY FROM is refused by row-level security before any trigger (0A000).
//
// MUTATION (measured, M17-51 round 1, the builder's own database, restored and its sha256 checked): the carry's accept
// switched off -> the manager's carried row is refused, red; the owner's accept switched off -> the owner's born link
// is refused, red; the refusal switched off (RETURN NEW for every born row) -> the manager's uncarried link passes,
// red; the carry's ORDER BY reversed -> the newer-row case red.
func TestManagerLinkOwner00135_ARowBornLinkedIsTheCarryOrAnOwners(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	// The deactivated rows live in the test's transaction (mlExec's probes are rolled back), written as the owner.
	gone := func(email string, link uuid.UUID, at string) {
		t.Helper()
		aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.km.String(), w.owner.String())
		aiExec(t, ctx, tx, `INSERT INTO employees (tenant_id, location_id, full_name, email, status, deactivated_at, admin_user_id)
		                    VALUES ($1, $2, 'Gone', $3, 'deactivated', `+at+`, $4)`, w.km, w.kmVenue, email, link)
		aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true), set_config('tappa.admin_actor', '', true)`)
	}
	born := `INSERT INTO employees (tenant_id, location_id, full_name, email, admin_user_id) VALUES ($1, $2, 'Born', $3, $4)`
	one, two, plain := "carry-one-"+uuid.NewString()[:8]+"@iso.example", "carry-two-"+uuid.NewString()[:8]+"@iso.example", "plain-"+uuid.NewString()[:8]+"@iso.example"
	gone(one, w.head, "now() - interval '2 days'")
	gone(two, w.head2, "now() - interval '2 days'")
	gone(two, w.head, "now() - interval '1 day'")

	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), born, w.km, w.kmVenue, one, w.head), "the carry, a manager as the actor")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, born, w.km, w.kmVenue, one, w.head), "the carry, no marker")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), born, w.km, w.kmVenue, two, w.head), "the newer deactivated row's carry")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), born, w.km, w.kmVenue, plain, w.head), "the owner, no carry")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.ownerU), born, w.km, w.kmVenue, nil, w.head2), "another owner, no address")

	const who = "needs an owner of the row's business who can sign in"
	for _, c := range []struct {
		what  string
		mark  mlMark
		email any
		link  uuid.UUID
		msg   string
	}{
		{"a manager, no carry", mlActor(w.head2), plain, w.head, who},
		{"a manager, another address's carry", mlActor(w.head2), one, w.head2, who},
		{"a manager, the older row's link", mlActor(w.head2), two, w.head2, who},
		{"a manager, no address", mlActor(w.head), nil, w.head, who},
		{"a disabled login", mlActor(w.disabled), plain, w.head, who},
		{"another business's owner", mlActor(w.cOwner), plain, w.head, who},
		{"no marker, no carry", mlMark{}, plain, w.head, "none is set"},
		{"the carry beside the /v1 runner's source", mlMark{actor: w.owner.String(), source: "api"}, one, w.head, "a system writer does not carry it"},
	} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, born, w.km, w.kmVenue, c.email, c.link), mlCodeCheck, mloArm, c.msg, c.what)
	}
	// A COPY never reaches the arm as tappa_app: row-level security refuses COPY FROM outright (0A000) -- measured here
	// so the scan's COPY shapes stay a belt, not the only answer.
	var pg *pgconn.PgError
	if err := mlApp(t, ctx, tx, w.km, mlActor(w.head2), func(app pgx.Tx) error {
		_, err := app.CopyFrom(ctx, pgx.Identifier{"employees"}, []string{"tenant_id", "location_id", "full_name", "admin_user_id"},
			pgx.CopyFromRows([][]any{{w.km, w.kmVenue, "Copied", w.head}}))
		return err
	}); !errors.As(err, &pg) || pg.Code != "0A000" {
		t.Errorf("a manager's COPY of a born link: %v, want 0A000 (row-level security refuses COPY FROM)", err)
	}
}

// TestManagerLinkOwner00135_TheMaintenancePathDisablesOneTriggerAndChecksItIsBack: the named maintenance path
// (deploy/README.md, "M17-51"): in one transaction the owner disables the one arm, unlinks a row by hand, enables it and
// checks pg_trigger.tgenabled = 'O' before COMMIT -- the check passes; with the ENABLE forgotten, the check refuses.
// CONTROL: the same hand-written unlink with the arm on is refused (no actor).
func TestManagerLinkOwner00135_TheMaintenancePathDisablesOneTriggerAndChecksItIsBack(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"employees"})
	w := mlNewWorld(t, ctx, tx)
	const check = `DO $$ BEGIN
	    IF (SELECT tgenabled FROM pg_catalog.pg_trigger WHERE tgrelid = 'public.employees'::pg_catalog.regclass
	         AND tgname = 'employees_the_link_needs_an_owner') IS DISTINCT FROM 'O' THEN
	        RAISE EXCEPTION 'employees_the_link_needs_an_owner is not enabled; nothing is committed';
	    END IF;
	END $$`
	unlink := `UPDATE public.employees SET admin_user_id = NULL WHERE id = $1`
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlRefused(t, opTry(t, ctx, sp, unlink, w.eHead), mlCodeCheck, mloArm, "none is set", "CONTROL: the hand-written unlink with the arm on")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.employees DISABLE TRIGGER employees_the_link_needs_an_owner`)
		aiExec(t, ctx, sp, unlink, w.eHead)
		aiExec(t, ctx, sp, `ALTER TABLE public.employees ENABLE TRIGGER employees_the_link_needs_an_owner`)
		aiExec(t, ctx, sp, check)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.employees DISABLE TRIGGER employees_the_link_needs_an_owner`)
		aiExec(t, ctx, sp, unlink, w.eHead)
		if err := opTry(t, ctx, sp, check); err == nil || !strings.Contains(err.Error(), "is not enabled") {
			t.Errorf("the check with the ENABLE forgotten: %v, want its refusal", err)
		}
	})
}

// ------------------------------------------------------------------------------------- the two writers --

// mloWriters are the pinned writers of employees.admin_user_id (ADR 0037 §4: "Bağı iki ifade yazar"): the owner's
// link statement and the carry on the panel's add -- the two that SET it -- and Q13 S6's anonymisation, which only
// clears it on an archived row under the owner's mark (00135's owner arm; its 00135 header names the case).
var mloWriters = []string{"SetEmployeeManagerLink", "CreateEmployee", "AnonymiseEmployee"}

// mloLinkReaders are statements that WRITE employees and NAME admin_user_id without writing the link -- each one read
// and filed by hand (the word net below cannot tell a read from a write, on purpose). Empty today.
var mloLinkReaders = map[string]string{}

// mloGoEmployeeWriters are production Go strings (by slash path of their file) that write employees outside db/queries,
// each one read and filed by hand. Empty today (measured, M17-51 round 2): every write of employees is a sqlc statement.
var mloGoEmployeeWriters = map[string]string{}

// mloGoLinkWordWriters are production Go strings, by "file (const)", that carry a write verb and the word
// admin_user_id without writing employees -- each read and filed by hand (round 3: the Go net catches the verb beside
// the word whatever the table). The three are the scope writers of internal/db/adminscope.go (M17-03): they write
// admin_users and admin_user_scopes, and name admin_user_id as the resolver's column and the scope row's.
var mloGoLinkWordWriters = map[string]string{
	"internal/db/adminscope.go (setAdminScopeModeSQL)":    "UPDATE admin_users; admin_user_id is the owner resolver's column",
	"internal/db/adminscope.go (insertAdminScopeRowSQL)":  "INSERT INTO admin_user_scopes; admin_user_id is the scope row's column",
	"internal/db/adminscope.go (deleteAdminScopeRowsSQL)": "DELETE FROM admin_user_scopes; admin_user_id is the scope row's column",
	// M17-04 audit: the owner's venue removal clears earlier generations' scope rows first.
	"internal/db/adminscope.go (deleteStaleAdminScopeRowsAtSQL)": "DELETE FROM admin_user_scopes; admin_user_id is the scope row's and the owner resolver's column",
}

// mloTable is the employees table as a statement can name it: bare or quoted, with or without a bare or quoted public
// schema. The text before it is a keyword and then whitespace -- or no whitespace before a quote ("UPDATE"employees"").
const mloTable = `(?:\s+(?:(?:public|"public")\s*\.\s*)?(?:employees\b|"employees")|\s*"public"\s*\.\s*(?:employees\b|"employees")|\s*"employees")`

var (
	// mloWritesEmployees is the word net (round 1 of the M17-51 audit, after asScopeModeWordRE): any UPDATE, INSERT
	// INTO, MERGE INTO or COPY whose target is employees -- any schema qualification, quoting, ONLY -- wherever it
	// stands in the statement (a data-modifying CTE included). It reads the statement with its comments replaced by
	// a space (mloStripComments, round 2). With mloLinkWord anywhere in the same statement, the statement is a link
	// writer until it is filed: an alias with a digit, a SET list with a subquery before the column, ON CONFLICT ...
	// DO UPDATE SET, MERGE's UPDATE SET or INSERT list -- the shapes the first, structural scan let through -- all
	// land here.
	mloWritesEmployees = regexp.MustCompile(`(?is)\b(?:update(?:\s+only)?|insert\s+into|merge\s+into|copy)` + mloTable)
	// mloGoWritesEmployees is the Go net (round 2): a Go string that writes employees at all, DELETE included. The
	// link's word may stand in another literal (Sprintf("UPDATE employees SET %s", "admin_user_id")), so for Go the
	// write alone decides.
	mloGoWritesEmployees = regexp.MustCompile(`(?is)\b(?:update(?:\s+only)?|insert\s+into|merge\s+into|copy|delete\s+from(?:\s+only)?)` + mloTable)
	mloLinkWord          = regexp.MustCompile(`(?i)\badmin_user_id\b`)
	// mloGoWriteVerb and mloGoVerbFormat widen the Go net to the table passed as an argument (round 3, the security
	// audit): a write verb anywhere beside the link's word ("UPDATE %s SET admin_user_id = $1"), and a write verb
	// followed directly by a format verb ("UPDATE %s SET %s = NULL"). Still not seen (named): a table name from another
	// file's constant or strings.Join spliced after the verb with no format verb -- 00135 stands behind it.
	mloGoWriteVerb  = regexp.MustCompile(`(?is)\b(?:update(?:\s+only)?|insert\s+into|merge\s+into|copy|delete\s+from(?:\s+only)?)\b`)
	mloGoVerbFormat = regexp.MustCompile(`(?is)\b(?:update(?:\s+only)?|insert\s+into|merge\s+into|copy|delete\s+from(?:\s+only)?)\s+%`)
	// mloUnicodeIdent is a Unicode-escaped identifier (U&"admin\005fuser_id"): no word net reads it, so it is
	// refused wherever it stands (round 2). None today.
	mloUnicodeIdent = regexp.MustCompile(`(?i)u&"`)
	// mloInsertHead finds each INSERT INTO employees and what follows its target (an optional alias): a column list
	// must come next. "INSERT INTO employees SELECT ..." (or VALUES, DEFAULT VALUES, a parenthesised query) names no
	// column and writes every one, the link included -- refused outright.
	mloInsertHead = regexp.MustCompile(`(?is)\b(?:insert\s+into|copy)` + mloTable + `(.{0,80})`)
	mloLeadWord   = regexp.MustCompile(`(?is)^\s*([a-z_][a-z0-9_]*)`)
)

// mloStripComments replaces every SQL comment -- "--" to the end of its line, "/* */" nested -- with a space, and keeps
// quoted text whole ('...', E'...' with its backslashes, "...", $tag$...$tag$): a comment between a keyword and its
// table, or inside a column list, no longer hides the statement's shape, and a "--" inside a string literal is no
// comment (stripping it would hide the rest of its line).
func mloStripComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "--"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case strings.HasPrefix(s[i:], "/*"):
			depth := 0
			for i < len(s) {
				if strings.HasPrefix(s[i:], "/*") {
					depth, i = depth+1, i+2
				} else if strings.HasPrefix(s[i:], "*/") {
					depth, i = depth-1, i+2
					if depth == 0 {
						break
					}
				} else {
					i++
				}
			}
			b.WriteByte(' ')
		case s[i] == '\'' || s[i] == '"':
			q := s[i]
			// E'...' only when the E is a word of its own: ELSE'\' or date'C:\' end in an e and are ordinary
			// strings (round 3 of the M17-51 audit).
			escapes := q == '\'' && i > 0 && (s[i-1] == 'e' || s[i-1] == 'E') && (i < 2 || !mloIdentByte(s[i-2]))
			j := i + 1
			for j < len(s) {
				if escapes && s[j] == '\\' {
					j += 2
					continue
				}
				if s[j] == q {
					if j+1 < len(s) && s[j+1] == q {
						j += 2
						continue
					}
					break
				}
				j++
			}
			j = min(j+1, len(s))
			b.WriteString(s[i:j])
			i = j
		case s[i] == '$' && (i == 0 || !mloIdentByte(s[i-1])):
			// A dollar quote opens only where a token can start: "a$t$" is one identifier (round 3).
			if m := mloDollarTag.FindString(s[i:]); m != "" {
				if k := strings.Index(s[i+len(m):], m); k >= 0 {
					j := i + len(m) + k + len(m)
					b.WriteString(s[i:j])
					i = j
					continue
				}
			}
			b.WriteByte(s[i])
			i++
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// mloIdentByte reports whether b can stand inside an SQL identifier (a letter, a digit, '_', '$', a non-ASCII byte).
func mloIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9')
}

var mloDollarTag = regexp.MustCompile(`^\$(?:[A-Za-z_][A-Za-z0-9_]*)?\$`)

// mloInsertWithoutColumns reports whether stmt has an INSERT INTO (or a COPY into) employees with no column list: after
// the target and an optional alias, the next thing must be "(" and a column name -- not SELECT, VALUES, DEFAULT
// VALUES, OVERRIDING, a parenthesised query.
func mloInsertWithoutColumns(stmt string) bool {
	keyword := map[string]bool{"select": true, "values": true, "default": true, "with": true, "table": true, "overriding": true, "on": true}
	for _, m := range mloInsertHead.FindAllStringSubmatch(stmt, -1) {
		rest := m[1]
		if w := mloLeadWord.FindStringSubmatch(rest); w != nil {
			word := strings.ToLower(w[1])
			if word == "as" {
				rest = rest[len(w[0]):]
				if a := mloLeadWord.FindStringSubmatch(rest); a != nil {
					rest = rest[len(a[0]):]
				}
			} else if !keyword[word] {
				rest = rest[len(w[0]):] // an alias without AS
			}
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, "(") {
			return true
		}
		c := mloLeadWord.FindStringSubmatch(strings.TrimLeft(rest[1:], " \t\r\n\""))
		if c == nil || keyword[strings.ToLower(c[1])] {
			return true
		}
	}
	return false
}

// mloWritesTheLink reports whether stmt (comments stripped) is, for the closed list, a writer of the link: it writes
// employees and names admin_user_id anywhere.
func mloWritesTheLink(stmt string) bool {
	return mloWritesEmployees.MatchString(stmt) && mloLinkWord.MatchString(stmt)
}

// mloFindings is the closed list's check, over each statement and string with its comments stripped: every sqlc
// statement writing employees and naming the link is one of the two writers or a filed reader, both writers are
// there and both still write it, no sqlc statement inserts into employees without a column list or names a
// Unicode-escaped identifier, and no production Go string writes employees at all (or names a Unicode-escaped
// identifier) unless its file is filed.
func mloFindings(sqlc map[string]string, goStrings []asGoString) []string {
	var out []string
	for name, raw := range sqlc {
		stmt := mloStripComments(raw)
		writes := mloWritesTheLink(stmt)
		_, reader := mloLinkReaders[name]
		switch {
		case writes && !slices.Contains(mloWriters, name) && !reader:
			out = append(out, "db/queries "+name+": writes employees and names admin_user_id, and is not one of the pinned writers")
		case !writes && slices.Contains(mloWriters, name):
			out = append(out, "db/queries "+name+": a pinned writer that no longer writes employees.admin_user_id")
		}
		if mloInsertWithoutColumns(stmt) {
			out = append(out, "db/queries "+name+": inserts into employees without a column list")
		}
		if mloUnicodeIdent.MatchString(stmt) {
			out = append(out, "db/queries "+name+": names a Unicode-escaped identifier")
		}
	}
	for _, name := range mloWriters {
		if _, ok := sqlc[name]; !ok {
			out = append(out, "db/queries "+name+": the writer is gone")
		}
	}
	for name := range mloLinkReaders {
		if _, ok := sqlc[name]; !ok {
			out = append(out, "db/queries "+name+": the filed reader is gone")
		}
	}
	for _, s := range goStrings {
		value := mloStripComments(s.value)
		_, filed := mloGoEmployeeWriters[s.file]
		switch {
		case filed:
		case mloGoWritesEmployees.MatchString(value):
			out = append(out, "Go "+s.label()+": writes employees outside db/queries")
		case mloGoWriteVerb.MatchString(value) && mloLinkWord.MatchString(value) && mloGoLinkWordWriters[s.file+" ("+s.name+")"] == "":
			out = append(out, "Go "+s.label()+": a write naming admin_user_id outside db/queries")
		case mloGoVerbFormat.MatchString(value):
			out = append(out, "Go "+s.label()+": a write whose table is a format argument")
		}
		if mloUnicodeIdent.MatchString(value) {
			out = append(out, "Go "+s.label()+": names a Unicode-escaped identifier")
		}
	}
	sort.Strings(out)
	return out
}

// TestManagerLink_TheTwoWritersAreTheOnlyOnes (ADR 0037 §10 criterion 4, the statements' half; T148-4): the link is
// written by exactly two sqlc statements -- SetEmployeeManagerLink (the owner's link screen) and CreateEmployee (the
// carry on the panel's add) -- and by no other statement in db/queries and no string in the product's Go code
// (internal/store aside: it is generated from db/queries). Each change of the value leaves the database's trail
// (TestManagerLink00132_TheTrailRecordsEveryChangeAndNothingElse) and needs an owner actor (00135). The API's
// CreateEmployeeFromAPI is not a writer (ADR 0037 §6: "API taşımaz").
//
// THE NET (round 1 of the M17-51 audit): a statement that writes employees -- UPDATE, INSERT INTO, MERGE INTO, COPY;
// any alias, schema, quoting, ON CONFLICT, CTE -- and names admin_user_id anywhere is a writer until it is one of
// the two or filed in mloLinkReaders; an INSERT INTO employees with no column list is refused outright (it writes
// every column; 00135's born arm refuses its link in the database too).
//
// CONTROLS: an unlisted UPDATE (aliased, with a digit, qualified, quoted, multi-line, with a subquery or a function
// call before the column), an unlisted INSERT, an upsert's DO UPDATE SET, both MERGE arms, a data-modifying CTE, a
// COPY naming the link, four INSERTs with no column list, an API insert carrying the link, a listed writer that stops
// writing it, a Go string writing it and a Go string inserting with no column list are each caught; an unfiled
// statement that only READS the link is caught and passes once filed; another table's admin_user_id, a table whose
// name starts with employees and a COPY of employees naming no link are not.
//
// The CONTROLS are the scan's mutations: they run the finder over the real statements plus one changed statement
// each. MUTATION (measured, M17-51 round 1, overlay of this file): the unlisted-writer case switched off -> red; the
// Go-string loop switched off -> red; the no-column-list check switched off -> red; the net narrowed to UPDATE alone
// -> red. (Round 2, overlay of this file) comment stripping switched off -> the comment shapes red and the commented
// column list a false alarm again; the stripper blind to quoted literals -> the "--" and E-string shapes red; the
// no-space quoted-table alternatives removed -> red; the Unicode check switched off -> red; the Go net narrowed back
// to strings naming the link -> the Sprintf, DELETE and bulk-insert shapes red. (Round 3, overlay of this file) the
// E-string read after any e -> the ELSE'\' and date'C:\' shapes red; a dollar quote opened inside an identifier -> the
// a$t$ shape red; the verb-beside-the-word net off -> the table-as-argument link write red; the verb-then-format net
// off -> the "UPDATE %s SET %s" and "DELETE FROM %s" shapes red; mloGoLinkWordWriters ignored -> the three scope
// writers of internal/db/adminscope.go red.
func TestManagerLink_TheTwoWritersAreTheOnlyOnes(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("read db/queries: %v", err)
	}
	var src strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
		src.WriteString("\n")
	}
	sqlc := asSqlcStatements(src.String())
	if len(sqlc) < 100 {
		t.Fatalf("PREMISE: %d sqlc statements read -- the scan is reading the wrong tree", len(sqlc))
	}
	goStrings, walked := asGoStrings(t, filepath.Join("..", ".."))
	for _, dir := range asGoStringDirs {
		if walked[dir] == 0 {
			t.Fatalf("PREMISE: no production Go file read under %s/", dir)
		}
	}
	for _, f := range mloFindings(sqlc, goStrings) {
		t.Error(f)
	}

	with := func(extra string) map[string]string { return asSqlcStatements(src.String() + "\n" + extra + "\n") }
	for _, c := range []struct{ what, extra, name string }{
		{"an unlisted UPDATE", "-- name: SneakyLink :exec\nUPDATE employees SET admin_user_id = @admin_user_id WHERE tenant_id = @tenant_id AND id = @id;", "SneakyLink"},
		{"an aliased, qualified, multi-line UPDATE", "-- name: SneakyLink2 :exec\nUPDATE public.employees AS e\n   SET full_name = e.full_name,\n       admin_user_id = NULL\n WHERE e.tenant_id = @tenant_id;", "SneakyLink2"},
		{"an unlisted INSERT", "-- name: SneakyBorn :one\nINSERT INTO employees (tenant_id, full_name, admin_user_id) VALUES (@tenant_id, @full_name, @admin_user_id) RETURNING id;", "SneakyBorn"},
		{"a COPY naming the link", "-- name: SneakyCopy :exec\nCOPY employees (tenant_id, full_name, admin_user_id) FROM STDIN;", "SneakyCopy"},
		// Round 1 of the M17-51 audit: the shapes the structural scan let through.
		{"an alias with a digit", "-- name: SneakyDigit :exec\nUPDATE employees e2 SET admin_user_id = NULL WHERE e2.tenant_id = @tenant_id;", "SneakyDigit"},
		{"a subquery before the column in the SET list", "-- name: SneakySub :exec\nUPDATE employees SET full_name = (SELECT full_name FROM employees x WHERE x.id = @id), admin_user_id = NULL WHERE tenant_id = @tenant_id;", "SneakySub"},
		{"a function call before the column", "-- name: SneakyFn :exec\nUPDATE employees SET role = extract(epoch from now())::text, admin_user_id = NULL WHERE tenant_id = @tenant_id;", "SneakyFn"},
		{"INSERT ... ON CONFLICT DO UPDATE SET", "-- name: SneakyUpsert :exec\nINSERT INTO employees (tenant_id, full_name) VALUES (@tenant_id, @n) ON CONFLICT (id) DO UPDATE SET admin_user_id = NULL;", "SneakyUpsert"},
		{"a MERGE's UPDATE SET", "-- name: SneakyMerge :exec\nMERGE INTO employees e USING (SELECT @id::uuid AS id) s ON e.id = s.id WHEN MATCHED THEN UPDATE SET admin_user_id = NULL;", "SneakyMerge"},
		{"a MERGE's INSERT list", "-- name: SneakyMerge2 :exec\nMERGE INTO public.employees AS e USING x ON false WHEN NOT MATCHED THEN INSERT (tenant_id, admin_user_id) VALUES (x.t, x.a);", "SneakyMerge2"},
		{"a quoted table", "-- name: SneakyQuoted :exec\nUPDATE \"employees\" SET admin_user_id = NULL WHERE tenant_id = @tenant_id;", "SneakyQuoted"},
		{"a quoted, qualified table", "-- name: SneakyQuoted2 :exec\nUPDATE \"public\".\"employees\" SET admin_user_id = NULL;", "SneakyQuoted2"},
		{"a data-modifying CTE", "-- name: SneakyCTE :exec\nWITH u AS (UPDATE employees SET admin_user_id = NULL RETURNING id) SELECT count(*) FROM u;", "SneakyCTE"},
		{"an INSERT with no column list", "-- name: SneakyAll :exec\nINSERT INTO employees SELECT * FROM employees WHERE id = @id;", "SneakyAll"},
		{"an INSERT ... VALUES with no column list", "-- name: SneakyAll2 :exec\nINSERT INTO public.employees VALUES (@a, @b);", "SneakyAll2"},
		{"an INSERT of a parenthesised query", "-- name: SneakyAll3 :exec\nINSERT INTO employees AS e (SELECT * FROM employees);", "SneakyAll3"},
		{"an INSERT ... DEFAULT VALUES", "-- name: SneakyAll4 :exec\nINSERT INTO employees DEFAULT VALUES;", "SneakyAll4"},
		{"a COPY with no column list", "-- name: SneakyAll5 :exec\nCOPY employees FROM STDIN;", "SneakyAll5"},
		// Round 2 of the M17-51 audit: comments, no-space quoting, a Unicode-escaped column, a "--" inside a literal.
		{"a block comment between the keyword and the table", "-- name: SneakyBlock :exec\nUPDATE /* x */ employees SET admin_user_id = NULL;", "SneakyBlock"},
		{"a nested block comment", "-- name: SneakyNested :exec\nUPDATE /* a /* b */ c */ public.employees SET admin_user_id = NULL;", "SneakyNested"},
		{"an inline line comment between the keyword and the table", "-- name: SneakyLine :exec\nUPDATE -- x\n employees SET admin_user_id = NULL;", "SneakyLine"},
		{"a comment inside INSERT INTO", "-- name: SneakyInto :exec\nINSERT/**/INTO employees (tenant_id, admin_user_id) VALUES (@t, @a);", "SneakyInto"},
		{"no space around a quoted table", "-- name: SneakyTight :exec\nUPDATE\"employees\"SET admin_user_id = NULL;", "SneakyTight"},
		{"no space before a quoted schema", "-- name: SneakyTight2 :exec\nUPDATE\"public\".employees SET admin_user_id = NULL;", "SneakyTight2"},
		{"a Unicode-escaped column", "-- name: SneakyUnicode :exec\nUPDATE employees SET U&\"admin\\005fuser_id\" = NULL WHERE tenant_id = @tenant_id;", "SneakyUnicode"},
		{"a Unicode-escaped table", "-- name: SneakyUnicode2 :exec\nUPDATE U&\"employ\\0065es\" SET full_name = @n;", "SneakyUnicode2"},
		{"a \"--\" inside a literal before the column", "-- name: SneakyDash :exec\nUPDATE employees SET full_name = '--', admin_user_id = NULL;", "SneakyDash"},
		{"an E-string's escaped quote before the column", "-- name: SneakyEsc :exec\nUPDATE employees SET full_name = E'\\'--', admin_user_id = NULL;", "SneakyEsc"},
		// Round 3: a word ending in e before a quote is no E-string; a "$t$" inside an identifier opens no dollar quote.
		{"ELSE'\\' then a comment-hidden CTE", "-- name: SneakyElse :exec\nWITH a AS (SELECT CASE WHEN true THEN 'x' ELSE'\\' END AS v), u AS (UPDATE/**/employees SET admin_user_id = NULL RETURNING 1) SELECT 1 WHERE 'q' = '';", "SneakyElse"},
		{"date'C:\\' then a comment-hidden CTE", "-- name: SneakyDate :exec\nWITH a AS (SELECT date'C:\\' AS v), u AS (UPDATE/**/employees SET admin_user_id = NULL RETURNING 1) SELECT 1 WHERE 'q' = '';", "SneakyDate"},
		{"identifiers carrying $t$ around a comment-hidden CTE", "-- name: SneakyDollar :exec\nWITH a AS (SELECT 1 AS a$t$), u AS (UPDATE/**/employees SET admin_user_id = NULL RETURNING 1) SELECT 1 AS b$t$;", "SneakyDollar"},
		// The net does not tell a read from a write, on purpose: a statement that writes employees and only READS the
		// link is caught until it is filed in mloLinkReaders (the filing is the review).
		{"a read of the link in an UPDATE's WHERE, unfiled", "-- name: ReadsTheLink :exec\nUPDATE employees SET full_name = @full_name WHERE tenant_id = @tenant_id AND admin_user_id = @admin_user_id;", "ReadsTheLink"},
	} {
		f := mloFindings(with(c.extra), goStrings)
		if len(f) != 1 || !strings.Contains(f[0], c.name) {
			t.Errorf("CONTROL: %s is not caught: %v", c.what, f)
		}
	}
	for _, c := range []struct{ what, extra string }{
		{"another table's admin_user_id", "-- name: OtherTable :exec\nUPDATE admin_sessions SET admin_user_id = @a WHERE id = @id;"},
		{"an INSERT into another table whose name starts with employees", "-- name: OtherTable2 :exec\nINSERT INTO employee_pay_periods (tenant_id, employee_id) VALUES (@t, @e); INSERT INTO employees_archive SELECT 1;"},
		{"a COPY of employees naming no link", "-- name: CopyNoLink :exec\nCOPY employees (tenant_id, full_name) FROM STDIN;"},
		// Round 2: the first net's false alarm -- a comment opening the column list -- is gone once comments are stripped.
		{"a comment opening an INSERT's column list", "-- name: CommentedList :exec\nINSERT INTO employees (/* c */ tenant_id, full_name) VALUES (@t, @n);"},
		{"the link's word inside a comment of another table's write", "-- name: CommentedWord :exec\nUPDATE employees SET full_name = @n /* not admin_user_id */ WHERE id = @id;"},
	} {
		if f := mloFindings(with(c.extra), goStrings); len(f) != 0 {
			t.Errorf("CONTROL: %s is caught: %v", c.what, f)
		}
	}
	if _, ok := sqlc["CreateEmployeeFromAPI"]; !ok {
		t.Fatal("PREMISE: CreateEmployeeFromAPI is not a sqlc statement")
	}
	carrying := maps.Clone(sqlc)
	carrying["CreateEmployeeFromAPI"] = strings.Replace(sqlc["CreateEmployeeFromAPI"], "INSERT INTO employees (tenant_id,", "INSERT INTO employees (admin_user_id, tenant_id,", 1)
	if carrying["CreateEmployeeFromAPI"] == sqlc["CreateEmployeeFromAPI"] {
		t.Fatal("PREMISE: the API insert's column list was not found")
	}
	if f := mloFindings(carrying, goStrings); len(f) != 1 || !strings.Contains(f[0], "CreateEmployeeFromAPI") {
		t.Errorf("CONTROL: the API insert carrying the link is not caught: %v", f)
	}
	stopped := maps.Clone(sqlc)
	stopped["SetEmployeeManagerLink"] = "UPDATE employees SET full_name = full_name WHERE id = @id"
	if f := mloFindings(stopped, goStrings); len(f) != 1 || !strings.Contains(f[0], "no longer writes") {
		t.Errorf("CONTROL: a listed writer that stops writing the link is not caught: %v", f)
	}
	// The Go net: any production Go string writing employees is caught (the write alone; round 2).
	for _, c := range []struct{ what, value, want string }{
		{"a Go string writing the link", "UPDATE employees SET admin_user_id = $1 WHERE id = $2", "outside db/queries"},
		{"a Go string inserting with no column list", "INSERT INTO employees SELECT * FROM staging", "outside db/queries"},
		{"a Sprintf format whose column is another literal", "UPDATE employees SET %s = NULL WHERE tenant_id = $1", "outside db/queries"},
		{"a Go DELETE of employees", "DELETE FROM public.employees WHERE id = $1", "outside db/queries"},
		{"a Go string with a comment before the table", "UPDATE /* x */ \"employees\"SET full_name = $1", "outside db/queries"},
		{"a Go string naming a Unicode-escaped identifier", "SELECT U&\"admin\\005fuser_id\" FROM x", "Unicode-escaped"},
		// Round 3 (the security audit): the table as a format argument.
		{"a Go write of the link whose table is an argument", "UPDATE %s SET admin_user_id = $1 WHERE id = $2", "admin_user_id outside db/queries"},
		{"a Go write whose table and column are arguments", "UPDATE %s SET %s = NULL WHERE id = $1", "table is a format argument"},
		{"a Go DELETE whose table is an argument", "DELETE FROM %s WHERE id = $1", "table is a format argument"},
	} {
		leaky := append(slices.Clone(goStrings), asGoString{at: "internal/handler/zz.go:1:1", file: "internal/handler/zz.go", value: c.value})
		if f := mloFindings(sqlc, leaky); len(f) != 1 || !strings.Contains(f[0], "internal/handler/zz.go") || !strings.Contains(f[0], c.want) {
			t.Errorf("CONTROL: %s is not caught: %v", c.what, f)
		}
	}
	for _, v := range []string{"SELECT admin_user_id FROM employees WHERE id = $1", "UPDATE employee_pay_periods SET x = 1", "the employees page",
		"Update your details", "Copy the link: %s", "UPDATE locations SET name = $1"} {
		quiet := append(slices.Clone(goStrings), asGoString{at: "internal/handler/zz.go:1:1", file: "internal/handler/zz.go", value: v})
		if f := mloFindings(sqlc, quiet); len(f) != 0 {
			t.Errorf("CONTROL: %q is caught: %v", v, f)
		}
	}
	for key := range mloGoLinkWordWriters {
		seen := false
		for _, g := range goStrings {
			seen = seen || g.file+" ("+g.name+")" == key
		}
		if !seen {
			t.Errorf("mloGoLinkWordWriters names %s, which is no production Go string", key)
		}
	}
	mloGoEmployeeWriters["internal/handler/zz.go"] = "a control: a file filed by hand"
	filedGo := mloFindings(sqlc, append(slices.Clone(goStrings), asGoString{at: "internal/handler/zz.go:1:1", file: "internal/handler/zz.go", value: "DELETE FROM employees"}))
	delete(mloGoEmployeeWriters, "internal/handler/zz.go")
	if len(filedGo) != 0 {
		t.Errorf("CONTROL: a filed Go writer is still caught: %v", filedGo)
	}
	filed := asSqlcStatements(src.String() + "\n-- name: ReadsTheLink :exec\nUPDATE employees SET full_name = @full_name WHERE tenant_id = @tenant_id AND admin_user_id = @a;\n")
	mloLinkReaders["ReadsTheLink"] = "a control: a statement filed by hand"
	f := mloFindings(filed, goStrings)
	delete(mloLinkReaders, "ReadsTheLink")
	if len(f) != 0 {
		t.Errorf("CONTROL: a filed reader is still caught: %v", f)
	}
}

// TestManagerLinkOwner00135_ALinkRacesAManagersDecision (round 1 of the M17-51 audit; the M17-50 lock order, note (c)):
// on committed rows, in READ COMMITTED, the owner links a head-office manager M to a person's row while, in another
// session, M decides a manual flagged record of that person (written by the owner). The link takes the employee row
// (UPDATE) and reads the owners through the resolver without a lock; the decision takes the employee row FOR SHARE
// (00133) and then the owners FOR SHARE (00134) -- both start at the employee row, so the second act WAITS and no
// order deadlocks (no 40P01):
//   - the link first: the decision waits, then sees the link and is refused as a self-decision;
//   - the decision first: the link waits, and both commit (the link after it is a later fact).
//
// This test races raw statements and lets the first act finish its statement before the second starts, so it pins
// the two outcomes, not the lock order; the order (a link paused after its first lock) is
// internal/domain/tenant TestManagerLinkDB_ADecisionHoldingThePersonDoesNotDeadlockTheLink.
func TestManagerLinkOwner00135_ALinkRacesAManagersDecision(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	for _, linkFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the link first", false: "the decision first"}[linkFirst], func(t *testing.T) {
			setup, err := owner.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w := mlNewWorld(t, ctx, setup)
			var record uuid.UUID
			aiExec(t, ctx, setup, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
			if err := setup.QueryRow(ctx, mlManualSQL, w.km, w.eOther, w.kmVenue, time.Now().Add(-time.Hour), "flag", "in", w.owner, nil, nil).Scan(&record); err != nil {
				t.Fatalf("the owner's manual flag: %v", err)
			}
			if err := setup.Commit(ctx); err != nil {
				t.Fatalf("commit the race's world: %v", err)
			}
			begin := func() (pgx.Tx, uint32) {
				c, err := pgx.Connect(ctx, appDSN)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = c.Close(context.Background()) })
				var pid uint32
				if err := c.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
					t.Fatal(err)
				}
				tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String()); err != nil {
					t.Fatal(err)
				}
				return tx, pid
			}
			linker, linkerPID := begin()
			decider, deciderPID := begin()
			doLink := func() error {
				if _, err := linker.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.owner.String()); err != nil {
					return err
				}
				_, err := linker.Exec(ctx, `UPDATE employees SET admin_user_id = $3 WHERE tenant_id = $1 AND id = $2`, w.km, w.eOther, w.head2)
				return err
			}
			doDecide := func() error {
				_, err := decider.Exec(ctx, mlReviewSQL, w.km, record, w.head2, "approved")
				return err
			}
			first, second, firstTx, secondTx, secondPID := doLink, doDecide, linker, decider, deciderPID
			if !linkFirst {
				first, second, firstTx, secondTx, secondPID = doDecide, doLink, decider, linker, linkerPID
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
				// The second act's own backend (round 2: an unfiltered probe counted any session's lock wait).
				if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE pid = $1 AND wait_event_type = 'Lock'`, secondPID).Scan(&n); err != nil {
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
			var pg *pgconn.PgError
			if errors.As(secondErr, &pg) && pg.Code == "40P01" {
				t.Fatalf("the second act deadlocked: %v", secondErr)
			}
			var reviews int64
			var link *uuid.UUID
			if err := owner.QueryRow(ctx, `SELECT count(*) FROM transaction_reviews WHERE tenant_id = $1 AND transaction_id = $2`, w.km, record).Scan(&reviews); err != nil {
				t.Fatal(err)
			}
			if err := owner.QueryRow(ctx, `SELECT admin_user_id FROM employees WHERE tenant_id = $1 AND id = $2`, w.km, w.eOther).Scan(&link); err != nil {
				t.Fatal(err)
			}
			if link == nil || *link != w.head2 {
				t.Errorf("the row is linked to %v, want the manager", link)
			}
			if linkFirst {
				if !errors.As(secondErr, &pg) || pg.Code != "23514" || !strings.Contains(pg.Message, "self-review forbidden") {
					t.Errorf("the decision after the link committed: %v, want the self-review refusal", secondErr)
				}
				if reviews != 0 {
					t.Errorf("%d reviews, want 0", reviews)
				}
			} else {
				if secondErr != nil {
					t.Errorf("the link after the decision committed: %v, want it to pass", secondErr)
				}
				if reviews != 1 {
					t.Errorf("%d reviews, want 1 (the decision, then the link)", reviews)
				}
			}
		})
	}
}
