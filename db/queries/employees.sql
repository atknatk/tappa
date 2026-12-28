-- employees.sql -- the employee reads, the two lifecycle writes a manager can make
-- from the panel (M6-05 phase B), AND SINCE M6-13 the statement that puts somebody
-- on the roster in the first place.
--
-- 🔴 UNTIL M6-13 THIS FILE COULD CHANGE AN EMPLOYEE AND NEVER CREATE ONE, and the
-- gap was measured in live production rather than reasoned about: a customer signed
-- up, reached the panel and asked how to add an employee. The answer was that they
-- could not -- `INSERT INTO employees` appeared ZERO times in this whole directory,
-- and the only thing in the repository that created an employee was
-- test/fixtures/seed.sql, which is outside the product. The roster listed, invited,
-- deactivated and moved people that nothing in the product could bring into
-- existence.
--
-- 🔴 THIS HEADER USED TO SAY "NO WRITE QUERY LIVES HERE" AND THAT SENTENCE IS NOW
-- FALSE, so it is replaced rather than left standing. What it was protecting is
-- still protected, and it is worth restating exactly, because the property was
-- never "employees is never updated" -- it was "activation cannot happen without
-- spending an invite" (M5-02 phase A, binding decision 2). ConsumeInviteAndActivate
-- (db/queries/invites.sql) remains the ONLY statement anywhere in db/queries that
-- writes status = 'active' ON employees, and no query below writes that value.
--
-- ⚠️ THE TABLE IS PART OF THE CLAIM AND IT WAS MISSING. Without it the sentence is
-- literally false: db/queries/tags.sql sets status = 'active' too, on `tags`, where
-- it means a plaque is in service and has nothing to do with an employee lifecycle.
-- A reader checking the claim with a bare grep finds that line and concludes the
-- comment is wrong, which is worse than saying less. The command that settles it:
--
--	$ grep -rn "^SET status.*'active'" db/queries/
--	db/queries/invites.sql:...  ConsumeInviteAndActivate  employees.status -> 'active'
--
-- ONE LINE. Both halves of that pattern are load-bearing and were measured: the
-- anchor drops the prose that NAMES the statement (including this paragraph), and
-- the 'active' literal drops the two other status writes in this directory --
-- tags.sql sets 'retired' and employees.sql sets 'deactivated'. Without them the
-- same grep returns three lines and none of the extras are about activation.
--
-- 🔴 AND CreateEmployee KEEPS THAT PROPERTY BY NOT NAMING status AT ALL, which is
-- stronger than naming it 'invited'. The column's DEFAULT (00003) supplies the
-- value, so there is no literal in this file an edit could widen into 'active' --
-- a new employee is born 'invited' because the SCHEMA says so, not because this
-- statement remembered to. Being born 'active' would skip activation entirely and
-- break the session/practice-tap chain section 5 rests on: an employee with no
-- session has nothing to tap with, and the invite is what mints one.
--
-- ⚠️ IT DOES NOT WRITE invited_at EITHER, AND THAT ABSENCE IS DELIBERATE. That column
-- stamps "an invitation was sent"; adding somebody to the roster sends nothing, because
-- the invite is a separate act (employeeInvite). Filling it here would put a date on
-- the screen for an invitation that does not exist -- and the invite flow does not read
-- it either, it reads employee_invites.
--
-- NO STATEMENT IN THIS PRODUCT HAS EVER WRITTEN THE COLUMN:
--
--	$ grep -rnE "invited_at *=" db/queries/     # 0 lines
--
-- ⚠️ AND THE COMMAND IS THE CLAIM, WHICH TOOK TWO CORRECTIONS. It was first a bare
-- `grep -n invited_at`, which does not settle anything: it matches this very paragraph.
-- The replacement then QUOTED that grep's line count -- and the count moved the moment
-- the sentence quoting it was added, because the sentence contains the pattern. Lesson
-- 380 in miniature, produced by the repair for lesson 380. What is written now is a
-- command whose answer is ZERO and therefore cannot be inflated by prose about it.
--
-- 🔴 THE GREPPABILITY THE OLD SENTENCE RELIED ON IS KEPT BY COUNTING RATHER THAN BY
-- ABSENCE. invites.sql said `UPDATE employees` appears once in the whole directory.
-- It appeared three times when this list was first written; it now appears TEN times
-- (measured 2026-12-15, M17-07 -- the list had fallen behind by three: the card, the
-- day cutoff and the manager link were never added), and a reader can list them:
--
--	$ grep -rn '^UPDATE employees' db/queries/
--	db/queries/employees.sql:...    DeactivateEmployee          status -> 'deactivated', termination_date (M17-07)
--	db/queries/employees.sql:...    UnarchiveEmployee           status 'deactivated' -> 'invited' (M17-07)
--	db/queries/employees.sql:...    MoveEmployee                location_id / department_id
--	db/queries/employees.sql:...    SetEmployeeEmail            email (M10 EM-6)
--	db/queries/employees.sql:...    SetEmployeeExternalRef      external_ref (M11 API-1)
--	db/queries/employees.sql:...    UpdateEmployeeNamesFromAPI  first/last/full name, code (M11 API-6)
--	db/queries/employees.sql:...    SetEmployeeDayCutoff        day_cutoff (M15-07)
--	db/queries/employeecard.sql:... SetEmployeeEmployment       the card's employment fields (M17-05)
--	db/queries/managerlinks.sql:... SetEmployeeManagerLink      admin_user_id (M17-51)
--	db/queries/invites.sql:...      ConsumeInviteAndActivate    status -> 'active'
--
-- None of them writes updated_at: migration 00037's trigger owns it (K-21) and moves it
-- only when a column the integration directory shows changes (names, code, external_ref,
-- status) -- so DeactivateEmployee, UnarchiveEmployee, SetEmployeeExternalRef,
-- UpdateEmployeeNamesFromAPI (when a value changes) and a FIRST ConsumeInviteAndActivate
-- move it; the others never do.
--
-- ⚠️ THE ANCHOR IS PART OF THE COMMAND. Without `^` it also returns the sentences of
-- prose that name the statements (when this was written, the three statements plus three
-- sentences, one of which was this paragraph). An audit read that as the comment misreporting its own output --
-- the claim ("three statements") was right and the reproduction was not, which is
-- the same defect as a stale number and is corrected the same way: print the command
-- that actually produces the list
--
-- Each writes a DIFFERENT part of the row and no two of them overlap: deactivation
-- never sets 'active', activation never sets 'deactivated', unarchiving (M17-07) sets
-- only 'invited' and only from 'deactivated', and the other seven do not name status at
-- all. That is the property; the list is how a reader checks it. Since M17-07 the
-- database holds the lifecycle's two edges too: 00137's safety net dates every entry
-- into 'deactivated' and refuses any exit but 'invited'.
--
-- 🔴 THE CREATION SIDE IS COUNTED THE SAME WAY, and it is a SEPARATE count because
-- an INSERT is a different verb with a different risk. It is the whole of how a row
-- can enter this table from the product:
--
--	$ grep -rn '^INSERT INTO employees' db/queries/
--	db/queries/employees.sql:...  CreateEmployee            status -> (schema default)
--	db/queries/employees.sql:...  CreateEmployeeFromAPI     status -> (schema default) (M11 API-6)
--
-- TWO, and the anchor matters here for the same reason it does above: unanchored,
-- the prose in this header that NAMES the statement is matched too. If that list
-- ever grows, the question to ask of the newcomer is the one this file already
-- answers three times over -- which column of the lifecycle does it write, and does
-- it name `status`.
--
-- ⚠️ WHAT IS NOT CLAIMED: this is not a privilege-level guarantee. 00003 grants
-- tappa_app table-wide UPDATE on employees, so hand-written SQL outside the
-- generated store could write anything. What this buys is that the generated
-- Querier -- the only database surface a handler may touch (CLAUDE.md section 3) --
-- offers exactly the UPDATEs listed above and no others. There is deliberately NO
-- reactivate query (nothing here writes 'active'); the way back from 'deactivated' is
-- UnarchiveEmployee, to 'invited', through a new activation (M17-07, ADR 0052 K3).
--
-- TENANT SCOPE (CLAUDE.md section 4.5, belt + braces on RLS): every query here
-- carries an explicit tenant_id predicate and runs inside db.(*DB).WithTenant.
-- The tenant comes from the context-less resolver (ADR 0002 madde 7), never from
-- the client.
--
-- ⚠️ THE ADDRESS (M10 EM-6). Until EM-6 no query here returned `email` -- the reads
-- below say why, each in its own words: no screen had a reader for it. EM-6 gives it
-- ONE reader (the action card shows the address on file) and ONE writer, and all of
-- that lives in the three statements at the end of this file. Every other read here
-- still leaves the column out. (M10 EM-7B added ONE more reader, outside this file:
-- invites.sql's GetInviteRecipient, which reads the address inside the transaction
-- that mints an e-mailed invitation -- that is where it has to run.)

-- name: GetEmployeeActivationContext :one
-- Everything the activation page must render about WHO is activating, in one
-- round trip: the greeting name, the current lifecycle status, the location whose
-- WiFi step comes next, and the DATA CONTROLLER's name for the GDPR Art. 13
-- notice.
--
-- WHY status IS SELECTED. Two callers need it and neither is cosmetic:
--   * the page refuses to invite a 'deactivated' person to activate (the
--     consuming statement would refuse anyway -- this only avoids showing a form
--     that cannot succeed);
--   * the POST path reads it BEFORE consuming to tell a FIRST activation from a
--     SECOND one (a new phone). That read is not a security decision -- the
--     consumption is atomic and authoritative -- it only decides whether the
--     employee's older sessions get revoked. A race there revokes sessions that
--     did not need revoking, which is fail-closed.
--
-- WHY THE TENANT NAME IS JOINED RATHER THAN QUERIED SEPARATELY. GDPR Art. 13(1)(a)
-- requires the identity of the CONTROLLER, and the controller here is the
-- employer, not Tappa (docs/handoff.md). Naming them costs one join on a row the
-- transaction can already see; a second query would cost a second round trip and
-- a second place to forget the tenant filter. The join is safe under RLS: the
-- tenants policy scopes on id, and inside WithTenant that is the same tenant.
--
-- NOT RETURNED: email, role, invited_at, deactivated_at, created_at. The
-- activation page has no use for them and the resolver-function precedent
-- (00003/00004/00009) is "no more columns than the caller needs".
--
-- THIRD CALLER (M5-04): the TAP PAGE reads full_name here for its greeting
-- (internal/domain/tenant.Directory.TapPage). It uses no other column -- the
-- venue it names is the TAPPED location, not e.location_id, and the status is
-- deliberately not a page input: whether a deactivated employee's tap is refused
-- is the sys:employee-deactivated guardrail's answer at POST time, and §5 row 4
-- requires that refusal to be RECORDED, which a page cannot do. The name is
-- kept as-is rather than widened to "GetEmployee...": one query serving the two
-- screens that greet somebody is the point, and a second near-identical query
-- would be the drift this file's header warns about.
SELECT e.id, e.full_name, e.status, e.location_id, t.name AS tenant_name
FROM employees e
JOIN tenants t ON t.id = e.tenant_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetEmployeeForTap :one
-- Everything the DECISION engine needs to know about the person tapping
-- (M5-05). It is a SECOND read of the same table rather than a widening of
-- GetEmployeeActivationContext above, and the reason is that the two answer
-- different questions with different audiences: that one builds a page (a name,
-- an employer, a venue) and this one builds tap.Input (a lifecycle state, two
-- scope ids, an activation instant). Widening the first would have put the
-- greeting query in the position of also being the decision query, and every
-- column added for one purpose would then be rendered by the other.
--
-- WHAT EACH COLUMN DECIDES, so nothing here is decoration:
--   * status         -> sys:employee-deactivated (§5 row 4: reject, RECORD it,
--                       and raise a security alert). The tap page does not
--                       REFUSE on it -- a page cannot record a refusal; since
--                       M15-12 it reads it for one thing only: a person who is
--                       not active gets no predicted direction (ADR 0032 §B.2).
--   * location_id    -> the employee's HOME location, compared against the
--                       TAPPED one for the cross-location fact (Q17). It never
--                       penalises a tap — chain staff move between branches —
--                       and the evidence is always matched against the TAPPED
--                       location, never this one.
--   * department_id  -> which shift applies: the department's if there is one,
--                       otherwise the tapped location's (§5, M4-05). Nullable.
--   * activated_at   -> the practice (TRAINING) tap: the first record after
--                       activation never counts toward hours. SERVER-side, which
--                       is what stops a client claiming practice=true on a real
--                       checkout to keep it out of the totals (M4-06).
--   * timezone       -> the tenant's IANA zone (Q01), needed to turn a shift's
--                       WALL-CLOCK start into an instant so lateness survives the
--                       Malta DST transitions. Joined for the same reason the
--                       query above joins the tenant name: one round trip, one
--                       place to remember the tenant filter.
--
-- TWO OF THE COLUMNS ALSO REACH THE RENDER LAYER, and that is stated rather than
-- left to be discovered, because an earlier version of this block described the
-- query as feeding tap.Input and nothing else:
--   * timezone       is BOTH a decision input (above) and what turns the stored
--                    UTC instant into the wall clock on the confirmation screen.
--   * business_type  is RENDER ONLY (M5-06). Nothing in tap.Input carries it and
--                    no rule reads it; it selects which of the fixed brand
--                    sentences the confirmation screen ends with ("Have a great
--                    shift - keep those kebabs rolling!" for a restaurant, the
--                    factory-floor wording for production, a neutral one for
--                    every other type). It is a CATEGORY, not an identity: the
--                    column is a CHECK-constrained enum of eight generic values
--                    (00001), so no tenant name, id or other tenant's data
--                    travels with it. Per-TENANT editable copy is M9-04's job and
--                    needs a column that does not exist yet -- until then two
--                    restaurants get the same sentence, which is a known limit
--                    and not a bug in this query.
--
-- NOT RETURNED: full_name, email, role, invited_at, deactivated_at. A DECISION
-- never reads a name, and a record that cannot hold one cannot leak one. That
-- claim is about the four columns above, not about the whole result set: the two
-- presentation columns exist precisely because the screen that follows the
-- decision has to say something, and neither of them is a name.
--
-- effective_day_cutoff (M15-02, ADR 0032 §A.2, K1) -> the WALL-CLOCK time this
-- person's business day starts at: the most specific of the four levels wins,
-- coalesce(person, department, PROFILE branch, business). The hierarchy is
-- resolved HERE, in one read, so tap.Decide receives one resolved value and knows
-- nothing of levels (§A.3). Three things the shape is for:
--   * the branch is the employee's PROFILE branch (e.location_id), never the
--     tapped one: the direction chain is the person's, and a chain worker who
--     clocks in at Sliema and out at St Julians must not have one shift cut by two
--     boundaries. It is the same column as location_id above, joined, not the
--     tapped location this tap's evidence is matched against.
--   * e.location_id is NULLABLE (00037:88, an API-managed employee -- K-14): the
--     LEFT JOIN then finds no branch and the level is skipped --
--     coalesce(person, department, business).
--   * the department is read on its OWN, not through its branch: a department
--     belongs to a branch (departments.location_id) that may differ from the
--     person's profile branch, and the department is the more specific level.
-- Both joins carry the employee's tenant_id as well as RLS (§4.5), so a
-- department or branch id of another tenant contributes nothing. tenants.day_cutoff
-- is NOT NULL, so the coalesce always has a value. The cutoff is only an input:
-- whether it APPLIES (the TAPPA_BUSINESS_DAY_FROM switch, §A.8) is decided in Go.
--
-- A SECOND READER SINCE M15-12, ON PURPOSE: the tap screen's predicted direction
-- (internal/domain/tenant, predictTap) reads status, timezone and
-- effective_day_cutoff through THIS query, so the button and the record are judged
-- from one resolution of the person's day (ADR 0032 §B.2). It renders none of them.
SELECT e.status, e.location_id, e.department_id, e.activated_at,
       t.timezone AS tenant_timezone, t.business_type AS tenant_business_type,
       coalesce(e.day_cutoff, d.day_cutoff, l.day_cutoff, t.day_cutoff)::time AS effective_day_cutoff
FROM employees e
JOIN tenants t ON t.id = e.tenant_id
LEFT JOIN departments d ON d.id = e.department_id AND d.tenant_id = e.tenant_id
LEFT JOIN locations l ON l.id = e.location_id AND l.tenant_id = e.tenant_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: ListPanelEmployees :many
-- The PANEL's ROSTER read (M6-05 phase A): one page of the people who work here,
-- alphabetically, with the two facts the card asks for beside each name -- where
-- they work, where they are in the employment lifecycle, and whether a phone of
-- theirs is still signed in.
--
-- 🔴 IT LISTS THE DEACTIVATED BY DEFAULT AND THERE IS NO STATUS PREDICATE UNLESS
-- THE CALLER ASKS FOR ONE (section 4.6). Somebody who has left is exactly the
-- person a manager comes looking for months later -- a payroll query, a dispute, a
-- reference -- and a list that quietly drops them makes their records unreachable
-- through the only screen that answers "who works here?". M6-03 rejected three
-- shortlisting options for this reason and handed the question to this section;
-- the same rule applies here. The status parameter NARROWS on request and defaults
-- to NULL, which matches every row.
--
-- 🔴 SECTION 4.7 -- WHAT THIS QUERY DELIBERATELY DOES NOT SELECT. The tables it
-- reads carry secrets and near-secrets, and none of them is in the column list:
--
--	sessions.token_hash   the HMAC of a live credential. It exists to be MATCHED
--	                      (db/queries/sessions.sql says so) and is never handed
--	                      back to Go, here least of all -- this row would put it on
--	                      a rendered page.
--	sessions.device_info  a coarse device label ("iPhone Safari"). Not a secret,
--	                      but nothing on this screen needs it: the card asks
--	                      whether an ACTIVE DEVICE EXISTS and when it was last
--	                      used, and a count plus a timestamp answer both. A column
--	                      selected for no reader is the thing that weakens the
--	                      argument above, so it stays out (the same finding that
--	                      removed four columns from ListPanelTransactions).
--	sessions.id           an identifier for a credential. The panel has no per-
--	                      session control in phase A, so there is nothing to name.
--	employees.email       the invitation address. Phase B (invite / re-invite) is
--	                      where an address earns a reader; a roster does not.
--	employee_invites.*    NOT JOINED AT ALL. The invite CODE is hashed
--	                      (code_hash) and the card's "shown exactly once" rule is
--	                      phase B's; a list that touched the invite table would be
--	                      one edit away from rendering one.
--
-- WHAT IT DOES SELECT ABOUT SESSIONS IS TWO AGGREGATES, and they are computed in a
-- LATERAL rather than per row in Go. ListSessionsForEmployee already exists and
-- answers this for ONE person; calling it once per listed employee is an N+1.
--
-- 🔴 THE TABLE BELOW WAS RE-MEASURED AT THE SHIPPED PAGE SIZE AND THE FIRST VERSION
-- OF IT WAS WRONG IN THE FLATTERING DIRECTION. It quoted "a page of 26", which is
-- RosterPageSize+1 for the page size this section had BEFORE the 2026-08-07
-- decision -- so the numbers described a query the product no longer runs, and they
-- understated the lateral's cost. Re-measured at LIMIT 51 (50 + the one extra row),
-- largest tenant, warm cache, ANALYZEd, 5 repeats each:
--
--	page of 51 WITHOUT the lateral (baseline)       3.7 - 9.2 ms
--	page of 51 WITH the lateral (SHIPPED)          16.1 - 18.5 ms
--	ONE ListSessionsForEmployee call                0.7 - 1.2 ms
--	  => the N+1 shape, 50 rows                    35 - 58 ms  AND 50 extra round
--	                                                            trips on a pooled
--	                                                            connection shared
--	                                                            with the tap path
--
-- 🔴 AND THE MECHANISM IS NOT WHAT "26 INDEX PROBES" IMPLIED. EXPLAIN ANALYZE shows
-- the probes themselves are nearly free -- loops=51 on an Index Scan using
-- sessions_tenant_idx, well under a millisecond in total. What the lateral actually
-- costs is a PLAN CHANGE above it: without it the sort is a `top-N heapsort` that
-- stops after 51 rows and needs tens of kilobytes; with it the planner sorts the
-- tenant's WHOLE roster with a `quicksort` needing about a megabyte across its
-- workers. So the cost is roughly 2-4x the baseline and it scales with the ROSTER,
-- not with the page.
--
-- ⚠️ THE SORT'S MEMORY IS DELIBERATELY GIVEN AS AN ORDER RATHER THAN A FIGURE. It is
-- proportional to the roster, which is the magnitude that grows on every `make test`
-- run (see the drift warning in internal/handler/adminratelimit.go) -- an exact
-- kilobyte count here would be stale on the same schedule as the headcount it
-- derives from, which is the defect three audits of this task kept finding.
--
-- THE DECISION IS UNCHANGED AND THE REASON IS UNCHANGED: one round trip at 16-18 ms
-- beats fifty round trips carrying 35-58 ms of database time. What changed is the
-- margin, which was overstated. No index is added and none is needed --
-- sessions_tenant_idx (tenant_id, employee_id) is migration 00003's and it is what
-- the probe uses.
--
-- ⚠️ THE AGGREGATES ARE OVER LIVE SESSIONS ONLY, and that is a choice with a cost.
-- revoked_at IS NULL is inside the lateral, so last_used_at is the last use of a
-- device that is STILL signed in. A person whose phone was revoked yesterday reads
-- as "no active device" with no date beside it. That is the honest answer to the
-- card's question ("aktif cihaz var mi, son kullanim") and it is deliberately not
-- a device HISTORY: revoked rows are never deleted (00003 REVOKEs DELETE on
-- sessions) and a history view would be its own query with its own screen.
--
-- KEYSET PAGINATION ON (full_name, id), NOT OFFSET. The pair is a total order --
-- id breaks ties between namesakes, and a roster has plenty -- so no person can be
-- skipped or shown twice when somebody is invited while a manager is halfway down
-- the list. It is client-supplied and that is safe for the same reason the
-- transactions cursor is: it can only move the reader within their OWN tenant,
-- because the tenant predicate is not a parameter the client contributes to.
--
-- 🔴 THE ORDER IS ALPHABETICAL BECAUSE THE QUESTION IS "WHO WORKS HERE?". Sorting
-- by created_at (the shape ListPanelTransactions uses) would be cheaper to reason
-- about and useless to browse: a manager looking for Maria does not know when she
-- was hired. Measured cost of the sort on the largest tenant: a top-N sort of the
-- whole roster, 6.1 - 13.3 ms thousands of names deep -- FLAT with depth, which is
-- what keyset buys, and the flatness is the finding rather than the milliseconds.
-- No index on (tenant_id, full_name) exists and none is added; adding one is a
-- migration and the sort does not justify it today.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit e.tenant_id predicate is
-- required even though RLS is on, every JOIN restates tenant_id in its own ON
-- clause, and the LATERAL carries its own e.tenant_id-independent predicate bound
-- to the CALLER's parameter rather than to the outer row -- so a lateral that
-- somehow saw a foreign employees row still could not read that tenant's sessions.
--
-- ⚠️ OF THOSE THREE, ONLY TWO ARE NETTED; THE JOIN ... ON RESTATEMENT IS DISCIPLINE.
-- Measured rather than assumed: deleting `l.tenant_id = e.tenant_id` from the
-- locations JOIN below leaves internal/domain/ledger ok AND internal/handler ok --
-- the whole suite green. internal/domain/ledger/query_test.go excludes JOIN ... ON
-- structurally and correctly (a condition there constrains the join, not the rows
-- returned), which is exactly why nothing watches it. RLS still stops foreign rows;
-- what is unguarded is the second defence on the JOINs specifically. It is written
-- here rather than netted because the net that would catch it is the same widening
-- that file has now declined twice, with its reasons.
--
-- THE JOINS ARE LEFT JOINS: department_id is nullable by design (00003 -- a bar
-- does not model departments), and location_id is NOT NULL but a LEFT JOIN costs
-- nothing and cannot drop a person if the row is ever repaired badly. Dropping a
-- person from the roster because a join missed is a section 4.6 breach committed
-- by a read.
-- 🔴 THE SHAPE OF THE LATERAL IS DICTATED BY sqlc's NULLABILITY INFERENCE, AND THE
-- TWO OBVIOUS SPELLINGS BOTH PRODUCE A ROW TYPE THAT IS WRONG AT RUNTIME. Measured
-- with sqlc v1.28 by generating each one (the M1-08 lesson: a generator's exit code
-- is not a type check), and RE-MEASURED after an audit could not reproduce them from
-- the shipped file alone. To re-run: copy db/ and sqlc.yaml into an empty directory,
-- replace db/queries with the four forms below, and generate.
--
--	max(s.last_used_at)                 -> `SessionLastUsedAt interface{}`  sqlc
--	                                       cannot type an aggregate through a
--	                                       LATERAL at all
--	max(s.last_used_at)::timestamptz    -> `SessionLastUsedAt time.Time`    the cast
--	                                       makes it NOT NULL, and max() over zero
--	                                       live sessions IS NULL -- pgx would fail
--	                                       to scan for every person with no phone
--	                                       signed in, which is the ORDINARY case
--	count(*) OVER () (bare)             -> `LiveSessions int64` while the LEFT JOIN
--	                                       can yield NULL -- the same scan failure
--	                                       in the other column
--
-- What is written below types correctly BECAUSE of its shape rather than in spite
-- of it: last_used_at is a PLAIN COLUMN of a LEFT-JOINed subquery (so sqlc infers
-- *time.Time, which is what "nobody signed in" needs), and the count is COALESCEd
-- in the OUTER select (so it is never NULL and int64 is honest). COALESCE(...,0) is
-- not a fabricated value here: no lateral row means literally zero live sessions.
--
-- count(*) OVER () COUNTS BEFORE THE LIMIT. Window functions are evaluated after
-- WHERE and before ORDER BY/LIMIT, so the LIMIT 1 picks the most recently used
-- device while the count still sees every live one. Verified against ground truth
-- rather than argued: the same aggregates computed by a GROUP BY over the whole
-- largest tenant agree row for row -- 0 count mismatches and 0 timestamp mismatches,
-- re-run twice as that tenant grew. The load-bearing claim is THE TWO ZEROS; how many
-- rows were compared is a timestamp rather than a fact, because that fixture is hired
-- into by every `make test` run and employees cannot be deleted, so it is not written
-- down.
--
-- NULLS LAST is load-bearing: last_used_at is nullable (00003 -- it is stamped on
-- USE, and a session created seconds ago has never been used), so a freshly issued
-- device must not sort above one that has actually been used.
--
-- M12-18 (panel redesign D3) ADDED e.role: the job title a manager typed (00003: free
-- text, nullable, no decision reads it). Each person's LAST TAP is NOT read here but by
-- ListLastTapsForEmployees, below, over this page's ids -- that statement says why.
SELECT e.id, e.full_name, e.status, e.invited_at, e.activated_at, e.deactivated_at,
       e.location_id, e.role,
       l.name AS location_name,
       d.name AS department_name,
       COALESCE(ls.live_sessions, 0)::bigint AS live_sessions,
       ls.last_used_at AS session_last_used_at
FROM employees e
LEFT JOIN locations   l ON l.tenant_id = e.tenant_id AND l.id = e.location_id
LEFT JOIN departments d ON d.tenant_id = e.tenant_id AND d.id = e.department_id
LEFT JOIN LATERAL (
    SELECT s.last_used_at, count(*) OVER () AS live_sessions
    FROM sessions s
    WHERE s.tenant_id = @tenant_id
      AND s.employee_id = e.id
      AND s.revoked_at IS NULL
    ORDER BY s.last_used_at DESC NULLS LAST
    LIMIT 1
) ls ON TRUE
WHERE e.tenant_id = @tenant_id
  -- 🔴 THE SCOPE (M17-04, ADR 0052 Ç1): a branch manager's people are the people whose home venue (the profile's
  -- location_id) is in the request's view -- inside the statement, BEFORE the LIMIT, so a page is never filled with
  -- rows a Go filter would then drop. The view's two halves are separate parameters: scope_all is head office's
  -- explicit "every location"; the list is the branch; an empty list matches nothing (internal/db
  -- TestScopeFilter_EveryScopedQueryUsesTheOnePredicate).
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
  AND (sqlc.narg('status')::text IS NULL
       OR e.status = sqlc.narg('status')::text)
  AND (sqlc.narg('location_id')::uuid IS NULL
       OR e.location_id = sqlc.narg('location_id')::uuid)
  AND (sqlc.narg('department_id')::uuid IS NULL
       OR e.department_id = sqlc.narg('department_id')::uuid)
  AND (sqlc.narg('full_name')::text IS NULL
       OR e.full_name ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.employee_code ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.role ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR EXISTS (SELECT 1 FROM positions sp WHERE sp.tenant_id = @tenant_id AND sp.id = e.position_id
                   AND sp.name ILIKE '%' || sqlc.narg('full_name')::text || '%'))
  -- The directory's two card filters (M17-06, HR-REF §1.3.1): employment (type, and registration for FT/PT) and the
  -- pay type in force today -- a dated period's only: default_pay_type is the default for a NEW period's record
  -- (M17-05), never a pay type in force, so a person with no period matches no pay type. CountPanelEmployeesByStatus,
  -- CountDirectory and CountUpcomingBirthdays carry the same lines.
  AND (sqlc.narg('employment_type')::text IS NULL
       OR e.employment_type = sqlc.narg('employment_type')::text)
  AND (sqlc.narg('registration_status')::text IS NULL
       OR e.registration_status = sqlc.narg('registration_status')::text)
  AND (sqlc.narg('pay_type')::text IS NULL
       OR sqlc.narg('pay_type')::text = (SELECT pp.pay_type FROM employee_pay_periods pp
                                                  WHERE pp.tenant_id = @tenant_id AND pp.employee_id = e.id
                                                    AND pp.start_date <= current_date
                                                    AND (pp.end_date IS NULL OR pp.end_date >= current_date)
                                                  ORDER BY pp.start_date DESC LIMIT 1))
  AND (sqlc.narg('cursor_name')::text IS NULL
       OR (e.full_name, e.id) > (sqlc.narg('cursor_name')::text,
                                 sqlc.narg('cursor_id')::uuid))
ORDER BY e.full_name ASC, e.id ASC
LIMIT sqlc.arg('page_size')::int;

-- name: ListLastTapsForEmployees :many
-- Each listed person's LAST TAP (M12-18, panel redesign D3): the newest NON-PRACTICE
-- record of each employee id on one roster page, and of it only the instant, the verdict
-- word and the channel -- the row says "14:31 today", "refused", "by hand", never why.
-- Practice rows are not attendance (ADR 0008) and are skipped. A person with no record
-- has NO ROW here; internal/domain/ledger reads that as "no tap yet", which it may say
-- only because this statement answered (RosterPage.LastTaps is Measured).
--
-- 🔴 WHY A SECOND STATEMENT AND NOT A THIRD LATERAL IN ListPanelEmployees, which is the
-- shape the M12-18 card names. Measured with sqlc v1.28: a column of a LEFT JOIN LATERAL
-- subquery is typed by its SOURCE column's nullability, not by the join's --
-- transactions.occurred_at, verdict and channel are NOT NULL, so the row type came out
-- `LastTapAt time.Time` / `LastTapVerdict string`, and pgx would fail to scan the NULLs
-- the LEFT JOIN produces for every person who never tapped -- the ordinary state of
-- somebody just added. CASE, NULLIF and a cast were each generated and each typed wrong
-- (interface{}, bool, time.Time); a scalar subquery too (time.Time). Joining
-- transactions back by the lateral's id types correctly, but the planner then hashed
-- the tenant's whole transactions table (EXPLAIN: Hash Left Join over a Seq Scan,
-- 6.4 ms against 0.6 ms) -- and either lateral runs for the WHOLE roster, because the
-- list sorts every row before its LIMIT.
--
-- So this reads AT MOST ONE PAGE OF PEOPLE: unnest(@employee_ids) is the page's ids (Go
-- hands RosterPageSize of them), each probes transactions_tenant_employee_occurred_idx
-- (tenant_id, employee_id, occurred_at DESC) in order and stops at its first
-- non-practice row. CROSS JOIN LATERAL drops the people with no record, so every
-- selected column is genuinely NOT NULL and sqlc's types are honest. The id only breaks
-- a tie between two records of one microsecond; an Incremental Sort on the presorted
-- occurred_at costs nothing when there is none.
--
-- 🔴 K-39 / SECTION 4.7 -- WHAT IT DOES NOT SELECT: note, trust, ip_match, gps_match,
-- gps_lat, gps_lng, source_ip, matched_sid, policy_context, the venue and the plaque. A
-- last tap taken at a holding PEER's venue (site_location_id) is therefore the same
-- three facts as any other; its verdict word is the residue ADR 0027 §13 item 5 names
-- (internal/db/evidencereaders_test.go files it so).
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit t.tenant_id predicate is
-- required even though RLS is on. The ids come from this tenant's own page, and a
-- foreign id would only ever find nothing: RLS and the predicate both bind the probe.
--
-- EXPLAIN ANALYZE (2026-10-20, seeded KF tenant, its 25 employee ids, 3 000 synthetic
-- records added inside a rolled-back transaction, ANALYZEd, as tappa_app): Nested Loop
-- over Function Scan on unnest; per id Limit / Incremental Sort (Presorted Key
-- occurred_at) / Index Scan using transactions_tenant_employee_occurred_idx (loops=25,
-- 2 rows each, Filter NOT practice), 0.6 ms with the probe's own id array built in.
--
-- THE VIEW (M17-04 audit, ADR 0052 Ç1's punch rule): a branch view's last tap is the newest punch AT A VENUE OF THE
-- VIEW of a person whose profile venue is in it -- the PUNCH shape every other punch read carries
-- (internal/db/scopefilter_test.go). A tap at another branch is not this branch's to show, so the probe walks on to
-- the newest one that is; a person with none shows "no tap yet". 'all' reads as before.
SELECT p.employee_id::uuid AS employee_id, lt.occurred_at, lt.verdict, lt.channel
FROM unnest(@employee_ids::uuid[]) AS p(employee_id)
CROSS JOIN LATERAL (
    SELECT t.occurred_at, t.verdict, t.channel
    FROM transactions t
    WHERE t.tenant_id = @tenant_id
      AND t.employee_id = p.employee_id
      AND NOT t.practice
      AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
    ORDER BY t.occurred_at DESC, t.id DESC
    LIMIT 1
) lt;

-- name: GetRosterCursorAnchor :one
-- The name of ONE employee, by id -- the anchor a roster page continues from.
--
-- 🔴 IT EXISTS SO THE PAGING CURSOR CAN CARRY AN ID INSTEAD OF A NAME, and that is a
-- section 4.6 fix rather than a tidy-up. The cursor used to carry the anchor's
-- full_name in the query string with a length bound on it, because a query string is
-- not a place to put an unbounded value. full_name IS unbounded (`text`, no CHECK),
-- so a name past the bound was dropped -- and a dropped cursor makes "next page"
-- serve the SAME page. Measured by a security audit on real Postgres: a 605-rune
-- name on a page boundary served page one forever, leaving everybody behind it
-- unreachable by browsing and listing the first page twice.
--
-- Reading the name here removes the failure at its source: an id is 36 characters
-- whatever the person is called, so there is nothing left to bound and nothing left
-- to drop.
--
-- IT ALSO TAKES A PERSON'S NAME OUT OF THE URL, which the Referrer-Policy note in
-- internal/handler/adminlogin.go had recorded as an open privacy wrinkle: a "next
-- page" link used to contain a real employee's full name, so it reached browser
-- history and anything looking at the address bar. That is closed as a side effect
-- rather than as the goal, and it is the reason this shape was chosen over an opaque
-- encoded token -- a token still carries the name, just illegibly, so it would have
-- fixed neither the length nor the disclosure.
--
-- COST: one lookup on the primary key, paid ONLY on a paged request (never on a
-- section view or a filter change). Measured through tappa_app on the largest
-- tenant, warm, 5 repeats: 0.44 - 0.51 ms, against a roster page that costs
-- 19 - 68 ms -- about 2%.
--
-- ⚠️ THAT FIGURE WAS WRITTEN HERE AS "0.6 - 1.9 ms" BEFORE IT WAS MEASURED, and the
-- correction is left visible because the mistake has a shape worth recognising: the
-- first timing bound a subquery that FOUND the id into the measurement, which is work
-- the product never does -- it already has the id, it came from the URL. Timing a
-- probe instead of the production shape is the M0-04 lesson, and it inflated this
-- number roughly fourfold.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit tenant_id predicate is
-- required even though RLS is on. A foreign id returns no row, which the caller reads
-- as "no cursor" and answers with the first page -- more of the caller's OWN roster,
-- never somebody else's.
SELECT e.full_name
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
  -- The scope (M17-04): a cursor naming another branch's person anchors nothing.
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]));

-- name: CountPanelEmployeesByStatus :many
-- How many people the roster holds per lifecycle status (M12-17, panel redesign D3):
-- the People screen's status chips and its "N on the books" kicker.
--
-- TWO FIGURES PER STATUS, FROM ONE SCAN.
--
--	everyone   the whole roster, no predicate but the tenant's. The kicker's total is the
--	           sum of the three, and it does NOT move with the filters: it answers "how
--	           many people are on the books", not "how many match what I typed".
--	matching   ListPanelEmployees' venue, department and name predicates, spelled the
--	           SAME WAY (ledger.TestStatusTally_SharesTheRostersPredicates compares the
--	           lines), and NOT its status predicate -- each chip shows how many the list
--	           would hold if that chip were picked, so the status is what is grouped on,
--	           never what is filtered on. Nor its cursor: a count is of the whole list,
--	           not of the page.
--
-- The predicates sit in a FILTER rather than in the WHERE so one pass over the tenant's
-- employees answers both figures; two statements would scan twice and could straddle a
-- hire. internal/domain/ledger runs this in the SAME transaction as the page it counts
-- (Reader.Roster), inside its own savepoint, so a failure costs the chips and never the
-- list.
--
-- 🔴 DEACTIVATED PEOPLE ARE COUNTED (section 4.6), for the reason ListPanelEmployees lists
-- them: somebody who has left is still on the books a manager looks through.
--
-- K-14: an employee with no home venue (location_id NULL, an API-managed row) is in
-- `everyone` and in `matching` unless a venue filter is set -- exactly where the list
-- shows them ("No home venue") and where it does not.
--
-- SECTION 4.7: no name, address, session or invitation column is selected; the result is
-- three words and six counts.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit e.tenant_id predicate is
-- required even though RLS is on. No JOIN.
--
-- EXPLAIN (2026-10-20, seeded KF tenant, 25 of 36 employees, tappa_app, ANALYZEd): Seq
-- Scan on employees filtered on tenant_id -> HashAggregate on status -> Sort (3 rows),
-- 0.4 ms. The table is small enough that the planner skips employees_tenant_idx; on a
-- large roster the same shape reads that index, and its cost is one pass over the
-- tenant's roster -- the pass the list's own name sort already pays.
SELECT e.status,
       count(*)::bigint AS everyone,
       count(*) FILTER (
           -- The tenant again (M17-06): the FILTER now holds the pay type's subquery, and a FILTER that holds a SELECT is
           -- read like any WHERE by the belt (internal/sqlbelt's filterHoldsSelect) -- redundant beside the outer WHERE.
           WHERE e.tenant_id = @tenant_id
             AND (sqlc.narg('location_id')::uuid IS NULL
                  OR e.location_id = sqlc.narg('location_id')::uuid)
             AND (sqlc.narg('department_id')::uuid IS NULL
                  OR e.department_id = sqlc.narg('department_id')::uuid)
             AND (sqlc.narg('full_name')::text IS NULL
                  OR e.full_name ILIKE '%' || sqlc.narg('full_name')::text || '%'
                  OR e.employee_code ILIKE '%' || sqlc.narg('full_name')::text || '%'
                  OR e.role ILIKE '%' || sqlc.narg('full_name')::text || '%'
                  OR EXISTS (SELECT 1 FROM positions sp WHERE sp.tenant_id = @tenant_id AND sp.id = e.position_id
                              AND sp.name ILIKE '%' || sqlc.narg('full_name')::text || '%'))
             AND (sqlc.narg('employment_type')::text IS NULL
                  OR e.employment_type = sqlc.narg('employment_type')::text)
             AND (sqlc.narg('registration_status')::text IS NULL
                  OR e.registration_status = sqlc.narg('registration_status')::text)
             AND (sqlc.narg('pay_type')::text IS NULL
                  OR sqlc.narg('pay_type')::text = (SELECT pp.pay_type FROM employee_pay_periods pp
                                                             WHERE pp.tenant_id = @tenant_id AND pp.employee_id = e.id
                                                               AND pp.start_date <= current_date
                                                               AND (pp.end_date IS NULL OR pp.end_date >= current_date)
                                                             ORDER BY pp.start_date DESC LIMIT 1))
       )::bigint AS matching
FROM employees e
WHERE e.tenant_id = @tenant_id
  -- The scope (M17-04): "everyone" is everyone the request may see -- another branch's people are not counted.
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
GROUP BY e.status
ORDER BY e.status;

-- name: GetPanelPersonSummary :one
-- ONE person's summary for the People card (M12-20, panel redesign D3): the job title, the
-- lifecycle stamps, and what a manager chasing a phone needs -- how many browser sessions
-- are live, since when the oldest of them, when one was last used.
--
-- 🔴 IT IS A SEPARATE STATEMENT AND GetPanelEmployeeForAction IS NOT WIDENED. That one is
-- read INSIDE Deactivate and Move, in the write's own transaction, to name the FROM half
-- of the audit row; every column added to it is a column those writes read for nothing.
--
-- THE LIFECYCLE STAMPS ARE THE COLUMNS AS THEY ARE: invited_at is written by NO statement
-- of this product (CreateEmployee says so), so a person added in the panel has it NULL and
-- the card prints no "invited on" date rather than inventing one -- the pending invitation's
-- own date comes from ListPendingInvitesForEmployee instead.
--
-- 🔴 SECTION 4.7 -- WHAT IT DOES NOT SELECT: employees.email, sessions.token_hash,
-- sessions.device_info, sessions.id (beyond the join below, never returned), and nothing of
-- employee_invites. The session facts are a COUNT and two INSTANTS.
--
-- LIVE MEANS revoked_at IS NULL, exactly ListPanelEmployees' lateral: the card's count and
-- the roster row's count are the same number. A deactivated person keeps theirs (user
-- decision 2026-08-07: deactivating does not sign phones out), and the card says so.
--
-- live_app_devices (M16-09) is the native app's twin, a SEPARATE count: "Sign out their phones"
-- closes both (RevokeAppDevicesForEmployee, tenant.Staff.SignOutPhones), so the card must offer
-- it to a person signed in only in the app -- with one "who" credential per person (Q40 (a)) that
-- is everybody who uses the app. Same predicate as the revoke (tenant_id, employee_id,
-- revoked_at IS NULL), so the count the warning states is the set the revoke changes. It reads
-- only columns tappa_app may SELECT (00108: never public_key or key_digest). The roster row's
-- count stays the browser's until M16-26 lists devices on the card.
--
-- THE SHAPE IS DICTATED BY sqlc's NULLABILITY INFERENCE, the hazard ListPanelEmployees
-- documents: a LEFT JOIN LATERAL column is typed by its SOURCE column. last_used_at is
-- nullable at the source, so ls.last_used_at types as *time.Time; created_at is NOT NULL, so
-- the oldest live session's created_at is reached by joining sessions back on the lateral's
-- id (fs) -- a LEFT JOIN of a TABLE, which sqlc types nullable, which is what "no session"
-- needs. The count is COALESCEd in the outer select.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit e.tenant_id predicate is required
-- even though RLS is on, both laterals bind the CALLER's tenant parameter, and the sessions
-- join restates the tenant in its ON. A foreign id returns no row.
--
-- EXPLAIN ANALYZE (2026-10-20, seeded KF tenant, as tappa_app): Index Scan using
-- employees_id_tenant_key for the one person; the two session laterals and the join back
-- Seq Scan a 23-row sessions table (on a large one they probe sessions_tenant_idx
-- (tenant_id, employee_id), as ListPanelEmployees measures), 1.3 ms.
SELECT e.id, e.status, e.role, e.invited_at, e.activated_at, e.deactivated_at,
       COALESCE(ls.live_sessions, 0)::bigint AS live_sessions,
       fs.created_at AS first_session_at,
       ls.last_used_at AS session_last_used_at,
       (SELECT count(*)
        FROM app_devices d
        WHERE d.tenant_id = @tenant_id
          AND d.employee_id = e.id
          AND d.revoked_at IS NULL)::bigint AS live_app_devices
FROM employees e
LEFT JOIN LATERAL (
    SELECT s.last_used_at, count(*) OVER () AS live_sessions
    FROM sessions s
    WHERE s.tenant_id = @tenant_id
      AND s.employee_id = e.id
      AND s.revoked_at IS NULL
    ORDER BY s.last_used_at DESC NULLS LAST
    LIMIT 1
) ls ON TRUE
LEFT JOIN LATERAL (
    SELECT s.id
    FROM sessions s
    WHERE s.tenant_id = @tenant_id
      AND s.employee_id = e.id
      AND s.revoked_at IS NULL
    ORDER BY s.created_at ASC, s.id ASC
    LIMIT 1
) f ON TRUE
LEFT JOIN sessions fs ON fs.tenant_id = e.tenant_id AND fs.id = f.id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetPanelEmployeeForAction :one
-- ONE person, with the placement facts a manager needs before acting on them
-- (M6-05 phase B): who they are, where they are in the lifecycle, and where they
-- currently work.
--
-- 🔴 IT IS READ INSIDE THE SAME TRANSACTION AS THE WRITE THAT FOLLOWS IT, which is
-- what makes the audit row describe the row that actually changed. The previous
-- status and the previous placement are the FROM half of every trail entry this
-- section writes, and reading them in a separate round trip would let a concurrent
-- change slip between the two -- the trail would then name a state that was never
-- the one this action moved away from.
--
-- IT IS ALSO WHAT TELLS "no such person" APART FROM "the write was refused". Both
-- come back from an UPDATE as zero rows, and section 4.6 needs the manager to be
-- told which: "that person is not on this roster" and "they are already
-- deactivated" are different sentences and only one of them is about a mistake.
--
-- 🔴 SECTION 4.7 -- IT DOES NOT SELECT email, AND employee_invites IS NOT JOINED.
-- The action card names a person and offers three buttons; an address has no reader
-- on it, and the invitation table holds the code hash. The one place an activation
-- link is ever rendered is the response to the POST that mints it (internal/invite
-- Channel), never a row read back from storage.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit tenant_id predicate is
-- required even though RLS is on, and both LEFT JOINs restate it in their own ON
-- clause. A foreign id returns no row, which the caller reads as "not on this
-- roster" -- never as another tenant's person.
-- Q13 S6: the 00181 marker -- the action card draws no way back for an anonymised person, and the unarchive
-- reads it before the integration's rule (an anonymised row with no home venue carries 'deleted-<id>').
SELECT e.id, e.full_name, e.status, e.location_id, e.department_id, e.external_ref,
       l.name AS location_name,
       d.name AS department_name,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
LEFT JOIN locations   l ON l.tenant_id = e.tenant_id AND l.id = e.location_id
LEFT JOIN departments d ON d.tenant_id = e.tenant_id AND d.id = e.department_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: DeactivateEmployee :one
-- Ends somebody's employment as far as this product is concerned (M6-05 phase B):
-- status -> 'deactivated', with the stamp that matches it.
--
-- 🔴 WHAT MAKES THE NEXT TAP A REJECT IS THIS COLUMN, AND NOTHING ELSE. Section 5
-- row 4 says a deactivated employee's tap is REJECTED, RECORDED and alerted on;
-- tap.Decide reads employees.status into the policy context and
-- sys:employee-deactivated denies on that field alone. This statement is therefore
-- the whole mechanism, and it is the reason the obvious companion write is absent:
--
-- 🔴 IT DOES NOT REVOKE SESSIONS, AND THAT IS A USER DECISION (2026-08-07) TAKEN
-- AGAINST THE FIRST DRAFT OF THE CARD. db/queries/sessions.sql states the argument
-- at RevokeSessionsForEmployee in as many words ("DEACTIVATION MUST NOT CALL
-- THIS"): revoking adds nothing to the refusal and moves every later tap by that
-- person onto the "revoked session" branch, where a caller taking the obvious
-- shortcut writes NO record -- which is the section 4.6 loss the reject branch
-- exists to avoid. revoked_at stays what it was built for: a lost or stolen phone,
-- and the second-activation replacement.
--
-- 🔴 THERE IS NO REACTIVATE STATEMENT, AND THE ABSENCE IS STILL THE DECISION -- WHAT
-- CHANGED IN M17-07 IS THE WAY BACK, NOT THE DOOR. The invite path refuses a deactivated
-- employee by design (invites.sql: re-activating through an invite would be a
-- privilege-escalation path around the manager-only deactivation), and that stays.
-- Bringing somebody back is UnarchiveEmployee below: head office's two-step act
-- (ADR 0052 K3, user decision 2026-12-09), to 'invited' and never to 'active', in one
-- transaction that revokes every old bond first. Only after it can an invitation be
-- spent. docs/adr/0010's M17-07 note records how its §2 changed.
--
-- THE STATUS TEST IS IN THE WHERE, so a second press writes nothing and the caller
-- sees zero rows rather than a second stamp. COALESCE keeps the FIRST
-- deactivated_at for the same reason RevokeSession does: the stamp answers "when
-- did this end", and rewriting it would edit history (section 4.6). Both together
-- make a double submission idempotent AND silent in the trail -- the caller writes
-- its audit row only when this statement returns a row.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS. A
-- foreign id matches nothing, so this cannot end another tenant's employment.
--
-- THE TERMINATION DATE (M17-07, ADR 0052 K3, HR-REF §1.2.3): the archive is this
-- statement plus the last working day. The panel passes the date its form chose (a
-- given day, or today in the business's zone) and NAMES THE COLUMN: a BEFORE UPDATE OF
-- trigger runs only for the columns in the SET list, so 00132's self-card belt sees a
-- termination date only when this statement writes it (the M17-49 hand-off). The /v1
-- deactivation passes NULL: COALESCE keeps the column as it is and 00137's safety net
-- stamps today in the business's zone. Either way a row that enters 'deactivated'
-- leaves this statement with a date.
UPDATE employees
SET status           = 'deactivated',
    deactivated_at   = COALESCE(deactivated_at, now()),
    termination_date = COALESCE(sqlc.narg('termination_date')::date, termination_date)
WHERE tenant_id = @tenant_id
  AND id = @id
  AND status <> 'deactivated'
RETURNING id, full_name, status, deactivated_at, termination_date;

-- name: UnarchiveEmployee :one
-- Brings an archived person back (M17-07, ADR 0052 K3 and its sub-decision #3a, user
-- decision 2026-12-09): status 'deactivated' -> 'invited'. The person comes back through
-- a NEW activation -- this statement does not write 'active' (ConsumeInviteAndActivate
-- stays its only writer, Q59) and 00137's safety net refuses any other way out of
-- 'deactivated'.
--
-- 🔴 IT IS ONE HALF OF ONE TRANSACTION. tenant.Staff.Unarchive runs it with the
-- employee row locked and, in the same transaction, revokes the person's sessions and
-- app devices, cancels their pending invitations, withdraws the open approval requests
-- of those invitations, deletes a queued invitation request, and writes the
-- employee.unarchived trail row. Run alone it would bring back a person whose old phone
-- and old links still work -- the "old bonds come alive" the sub-decision refuses.
--
-- WHAT IT CLEARS, AND WHAT IT KEEPS:
--   termination_date  cleared: the archive's date (ADR 0052 K3; 00137 clears it too --
--                     the column is named so 00132's belt sees the change: a linked
--                     manager may not unarchive their own row).
--   activated_at,     KEPT (user decision 2026-12-17, option 1; 00138). They are the
--   deactivated_at    billing stamps, and their one writer stays COALESCE(..., now())
--                     (the pricing page's fact): cleared, every unfrozen month the
--                     person worked would stop counting them. Kept, the row describes its
--                     FIRST period, and 00138 bills the returned shape (deactivated_at
--                     set, status 'invited' -- or 'active' after the new activation,
--                     whose COALESCE keeps activated_at) over [activated_at,
--                     deactivated_at). It STAYS counted as unstamped (user decision
--                     2026-12-19): that is the operator's view of the lever -- an
--                     owner can stop billing for staff by archive -> unarchive. NAMED
--                     COST: the new working period is not billed until a lifecycle
--                     events table exists (docs/backlog.md T328) -- toward the customer.
--   returned_at       WRITTEN ONCE (user decision 2026-12-19, "Kalıcı işaret"; 00139):
--                     COALESCE keeps the FIRST return's instant, and 00139's trigger
--                     refuses any other writer, any change and any clearing; 00141's
--                     refuses a way out of 'deactivated' that does not write it. Archived
--                     again, the stamps agree once more (both COALESCE) -- the mark is
--                     what keeps the person in unstamped_employees (billing.sql's two
--                     counts, 00140's operator read) for good, until T328.
--
-- NO external_ref PREDICATE: the domain refuses an integration-managed row before this
-- runs (#3b, the row locked), and employees_tenant_external_ref_key's 23505 is the belt,
-- recognised by name. The address's twin, employees_tenant_email_key (K-24), refuses a
-- person whose address another live row holds now. No row: the person is not archived
-- (any more) -- a second press.
UPDATE employees
SET status           = 'invited',
    termination_date = NULL,
    returned_at      = COALESCE(returned_at, now())
WHERE tenant_id = @tenant_id
  AND id = @id
  AND status = 'deactivated'
RETURNING id, status;

-- name: MoveEmployee :one
-- Re-places one person: a different venue, a different department, or both
-- (M6-05 phase B).
--
-- 🔴 IT NEVER NAMES status, so a move cannot activate, deactivate or resurrect
-- anybody. That is what keeps the three-statement split in this file's header
-- meaningful: each write owns one part of the lifecycle and this one owns none of
-- it. A deactivated person CAN be moved, deliberately -- a payroll correction
-- months later is exactly the kind of repair section 4.6 wants to stay possible.
--
-- 🔴 THE PLACEMENT IS JOINED RATHER THAN ASSIGNED, and that is what turns "does
-- this venue belong to this tenant?" into a property of the statement instead of a
-- check the caller has to remember. The FROM clause matches the location inside the
-- caller's tenant, so a foreign or invented location_id produces ZERO ROWS -- not a
-- foreign write and not an error the manager has to be shown as a 500.
--
-- ⚠️ AND IT IS THE SECOND DEFENCE, NOT THE ONLY ONE. Migration 00003 gives
-- employees a COMPOSITE foreign key on (location_id, tenant_id) -> locations and
-- (department_id, tenant_id) -> departments, so a cross-tenant placement is
-- structurally impossible even if every predicate below were deleted: the database
-- answers 23503. The predicates buy the DIFFERENCE BETWEEN A REFUSAL AND AN ERROR,
-- which is what section 4.6 asks for on a screen a person is standing in front of.
--
-- ⚠️ COUNTED LIMIT: d.tenant_id = @tenant_id IS A SECOND BELT THAT NOTHING PINS,
-- AND IT IS BEHAVIOUR-EQUIVALENT TODAY. Removing it leaves every test green, and an
-- audit checked why before reporting it: departments_location_fk is COMPOSITE, so
-- `d.location_id = l.id` together with `l.tenant_id = @tenant_id` already implies
-- the department's tenant. There is no input that can tell the two versions apart,
-- so this is an unpinned belt rather than an unmeasured risk -- and it stays,
-- because §4.5 asks for the explicit predicate whether or not another clause
-- happens to imply it, and the implication depends on a foreign key that a future
-- migration could narrow.
--
-- THE DEPARTMENT IS OPTIONAL AND ITS ABSENCE IS FIRST CLASS (00003: a bar does not
-- model departments). NULL means "no department", which is a legitimate destination
-- and not a missing argument -- so a LEFT JOIN supplies it and the guard in the
-- WHERE refuses only the case that is genuinely wrong: a department id that was
-- given and does not resolve inside this tenant. Without that guard the LEFT JOIN
-- would quietly turn an unknown department into "no department", which is a silent
-- wrong write rather than a refusal.
--
-- ⚠️ THE DEPARTMENT'S TENANT PREDICATE SITS IN A JOIN ... ON, WHICH THIS REPOSITORY
-- KNOWS IS UNNETTED. The same note is on ListPanelEmployees above, measured: the
-- scope check in internal/domain/*/query_test.go excludes ON clauses structurally
-- and correctly. Here the composite FK is what makes it more than discipline -- a
-- department from another tenant cannot be written even with the ON clause gone.
--
-- 🔴 AND THE DEPARTMENT MUST BELONG TO THE DESTINATION VENUE (d.location_id = l.id).
-- That predicate is NOT tenant isolation -- it is section 5 correctness, and it was
-- missing until a security audit measured what it cost: "MOVE venueA with deptB
-- (which belongs to venueB) -> 303; stored location=venueA department=deptB". The
-- schema does not forbid it (departments carries its own location_id and the
-- composite FK only binds the TENANT), and the panel's dropdown OFFERS every
-- department in the business, so the screen was proposing the combination.
--
-- WHY IT MATTERS BEYOND TIDINESS: a department is not a label. Lateness is computed
-- from the DEPARTMENT's shift when there is one (section 5, internal/domain/checkin
-- via GetDepartmentShift), and a policy can be scoped to `department/<id>`
-- (internal/policy). So a mismatched pair silently judges somebody against ANOTHER
-- branch's shift and another branch's rules -- a wrong answer that looks like a
-- right one, which is the failure this file's own header is about.
--
-- IT IS ENFORCED IN THE STATEMENT rather than by filtering the dropdown, because
-- the dropdown is a courtesy and this is the boundary: a hand-posted pair, a stale
-- form, or a department moved between venues after the page rendered all arrive
-- here. The list is still shown whole, GROUPED BY VENUE NAME
-- (ListDepartmentsForTenant orders by location) so the pairing is visible; narrowing
-- it as the venue changes would need a script this section deliberately does not
-- load. What a mismatch gets is a refusal with a sentence, not a silent write.
--
-- TENANT SCOPE (section 4.5, belt + braces): e.tenant_id and l.tenant_id are both
-- bound to the caller's parameter as top-level conjuncts of the statement's own
-- WHERE, on top of RLS.
UPDATE employees e
SET location_id   = l.id,
    department_id = d.id
FROM locations l
LEFT JOIN departments d
       ON d.tenant_id = @tenant_id
      AND d.id = sqlc.narg('department_id')::uuid
      AND d.location_id = l.id
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
  AND l.tenant_id = @tenant_id
  AND l.id = @location_id
  AND (sqlc.narg('department_id')::uuid IS NULL OR d.id IS NOT NULL)
RETURNING e.id, e.full_name, e.location_id, e.department_id;

-- name: CreateEmployee :one
-- Puts somebody on the roster (M6-13). It is the ONLY way a row enters `employees`
-- from inside the product.
--
-- 🔴 IT DOES NOT NAME status, SO THE SCHEMA'S DEFAULT DECIDES IT: 'invited'. The
-- header states the argument in full; the short version is that a literal here
-- would be a second place the lifecycle's starting value is written, and the one
-- value that must never appear ('active') then becomes one edit away. What this
-- statement CAN produce is exactly one status, and it produces it by omission.
--
-- 🔴 THE VENUE IS SELECTED, NOT ASSIGNED -- the shape MoveEmployee and
-- CreateDepartment already argue for. The SELECT matches the location inside the
-- caller's tenant, so a foreign or invented location_id produces ZERO ROWS, which
-- the caller turns into a sentence for the manager rather than a 23503 read out of
-- a driver error string.
--
-- ⚠️ AND IT IS THE SECOND DEFENCE, NOT THE ONLY ONE. employees_location_fk is a
-- COMPOSITE key on (location_id, tenant_id) -> locations (id, tenant_id), and
-- employees_department_fk the same for departments (00003), so a cross-tenant
-- placement is structurally impossible even with every predicate below deleted --
-- the database answers 23503. The predicates buy the DIFFERENCE BETWEEN A REFUSAL
-- AND AN ERROR (section 4.6), on a screen somebody is standing in front of. The
-- composite key is what a test must exercise with a real cross-tenant id, because
-- the predicate alone would be satisfied by a caller who forged the tenant.
--
-- THE DEPARTMENT IS OPTIONAL AND ITS ABSENCE IS FIRST CLASS (00003: a bar does not
-- model departments). NULL means "no department" -- a legitimate placement, not a
-- missing argument -- so a LEFT JOIN supplies it and the guard in the WHERE refuses
-- only the case that is genuinely wrong: a department id that WAS given and does
-- not resolve inside this tenant, or resolves to a department of a DIFFERENT venue.
-- Without that guard the LEFT JOIN would quietly turn an unknown department into
-- "no department" -- a silent wrong write rather than a refusal.
--
-- 🔴 THE DEPARTMENT MUST BELONG TO THE CHOSEN VENUE (d.location_id = l.id), for the
-- reason MoveEmployee records at length after a security audit measured the pair
-- being accepted: a department is not a label. Lateness is computed from the
-- DEPARTMENT's shift when there is one (section 5), and a policy can be scoped to
-- `department/<id>`, so a mismatched pair judges somebody against another branch's
-- shift and another branch's rules -- a wrong answer that looks like a right one.
-- Creating such a pair would be worse than moving into one, because there is no
-- earlier correct state to notice the change from.
--
-- ⚠️ email IS citext AND ITS UNIQUE INDEX IS PARTIAL. employees_tenant_email_key is
-- UNIQUE (tenant_id, email) WHERE email IS NOT NULL, so TWO EMPLOYEES WITH NO
-- ADDRESS ARE LEGAL and two with the same address -- differing only in case -- are
-- not. That makes the difference between NULL and the empty string load-bearing in
-- a way no other optional column here has: '' is NOT NULL, so it enters the index,
-- and a SECOND employee saved with an empty address would collide with the first.
-- The boundary converts "" to NULL before it reaches this statement and
-- TestStaffDB_TwoPeopleWithNoEmailAreLegal is what turns red if that stops
-- happening. A 23505 from here is a REFUSAL with a sentence, never a 500.
--
-- NOT RETURNED: email. The roster never renders an address (GetPanelEmployeeForAction
-- makes the same choice and states why), and a column that is not selected is one a
-- later view model cannot accidentally carry. The caller needs the id, the placement
-- and the status it was born with; it already knows the address it just sent.
--
-- TENANT SCOPE (section 4.5, belt + braces on RLS): the explicit tenant_id predicate
-- binds the venue's scope column to the caller's parameter as a top-level conjunct,
-- and the INSERT's own tenant_id is the same parameter -- which the RLS policy's
-- WITH CHECK on `employees` (00003) independently refuses to let differ from the
-- session's. The value never comes from the request: it is the resolved panel
-- session's tenant.
--
-- 🔴 WHERE THAT PREDICATE IS PINNED, AND WHERE IT IS NOT -- BOTH MEASURED, because an
-- audit asked exactly this and the two answers are different:
--
--	THIS FILE          internal/domain/tenant/query_test.go derives the queries it
--	                   checks from the package's own calls with go/ast and requires a
--	                   top-level `l.tenant_id = @tenant_id` conjunct. Deleting the
--	                   predicate here turns it RED and names CreateEmployee.
--	internal/store/    NOT pinned by any test, and it does not need to be: it is
--	                   GENERATED. Hand-editing the predicate out of employees.sql.go
--	                   survives a targeted `go test` -- an audit measured that -- but
--	                   `make check` runs `gen` before `test` and ends in
--	                   `git diff --exit-code`, and regeneration rewrites the file from
--	                   THIS one. Measured 2026-08-17: the edited file's sha changes
--	                   back on `make sqlc`, so the diff is non-empty and check fails.
--
-- Which is to say the belt lives in this file and the generated copy cannot drift
-- from it without the build saying so. The braces (RLS) are asserted separately, and
-- an audit confirmed them independently: an INSERT with a forged tenant_id is refused
-- by the policy's WITH CHECK, not merely by the predicate above.
--
-- 🔴 THE CARRY (M17-51, ADR 0037 §6) -- ONE OF THE LINK'S TWO WRITERS. A row opened with the address of a
-- DEACTIVATED row the owner had linked to a panel login is born linked to the same login: a linked manager who
-- (through the owner) leaves and comes back on the same address cannot shed their link by a new row. It is not an
-- automatic link -- it copies the owner's earlier decision and only restricts. Several deactivated linked rows with
-- the address: the newest deactivated_at wins (NULLS LAST), on a tie the greatest id. No address, a live row of
-- the address (the unique index refuses the insert anyway) or no linked row: NULL, as before. The API's
-- CreateEmployeeFromAPI does NOT carry (ADR 0037 §6: the owner links an API-made row). 00132 trails a row born
-- linked; internal/db TestManagerLink_TheTwoWritersAreTheOnlyOnes pins the two writers.
INSERT INTO employees (
    tenant_id, location_id, department_id, full_name, role, email, admin_user_id, employment_type
)
SELECT @tenant_id, l.id, d.id, @full_name,
       sqlc.narg('role'), sqlc.narg('email')::citext,
       (SELECT c.admin_user_id
          FROM employees c
         WHERE c.tenant_id = @tenant_id
           AND c.email = sqlc.narg('email')::citext
           AND c.status = 'deactivated'
           AND c.admin_user_id IS NOT NULL
         ORDER BY c.deactivated_at DESC NULLS LAST, c.id DESC
         LIMIT 1),
       -- M17-04: a branch manager's add is born on probation (ADR 0052 Ç1, the matrix's ProbationOnly); NULL for
       -- head office's add, as before. A protected card column: Staff.Add marks the actor first (M17-05).
       sqlc.narg('employment_type')::text
FROM locations l
LEFT JOIN departments d
       ON d.tenant_id = @tenant_id
      AND d.id = sqlc.narg('department_id')::uuid
      AND d.location_id = l.id
WHERE l.tenant_id = @tenant_id
  AND l.id = @location_id
  AND (sqlc.narg('department_id')::uuid IS NULL OR d.id IS NOT NULL)
RETURNING id, tenant_id, location_id, department_id, full_name, role, status, created_at, admin_user_id;

-- name: GetEmployeeEmail :one
-- The address on file for ONE person (M10 EM-6): what the action card shows.
--
-- 🔴 IT IS A SEPARATE READ FROM GetPanelEmployeeForAction, NOT A WIDENING OF IT.
-- That read feeds tenant.Person, which Deactivate and Move hand back and the panel
-- logs around; Person has no address field and that is one of its walls. Adding the
-- column there would put an address on a value whose every other consumer has no use
-- for it. Here the address travels in its own small result, to the one screen that
-- renders it.
--
-- email IS NULLABLE (00003): NULL means "no address on file", which is an ordinary
-- state (an employee who is handed a link in person), not a missing row.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS. A
-- foreign id returns no row, which the caller reads as "not on this roster".
SELECT id, email
FROM employees
WHERE tenant_id = @tenant_id
  AND id = @id;

-- name: LockEmployeeForEmailChange :one
-- The same row as GetEmployeeEmail, ROW-LOCKED FOR UPDATE until the transaction ends
-- (M10 EM-6, step 2 of internal/domain/tenant.Staff.ChangeEmail).
--
-- 🔴 THE LOCK MODE IS THE POINT, AND IT IS FOR UPDATE RATHER THAN THE WEAKER MODE A
-- PLAIN UPDATE TAKES. An UPDATE that does not touch a key column takes FOR NO KEY
-- UPDATE, which does NOT conflict with the FOR KEY SHARE lock a foreign-key check
-- takes -- and CreateInvite's insert into employee_invites takes exactly that on this
-- row. So without FOR UPDATE an invitation inserted by a concurrent, not yet committed
-- transaction is invisible to the change and survives it. FOR UPDATE waits for that
-- transaction to end; the change's SECOND cancellation then sees and retires the new
-- invitation. Measured both ways in staffemail_db_test.go.
--
-- ⚠️ ITS COST: FOR UPDATE also conflicts with the FOR KEY SHARE every other foreign-
-- key insert takes on this row -- a tap's transactions row, a new session -- so for
-- the few statements of the change's transaction those wait. That is a counted limit
-- (ADR 0022's EM-6 note), not a hidden one.
--
-- It returns the address so the change compares against the value it LOCKED, not a
-- value read a round trip earlier: two managers saving the same address at once
-- produce one write.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS.
-- Q13 S6: the 00181 marker -- no address is written back onto an anonymised person (tenant.ErrAlreadyAnonymised).
SELECT id, email, (anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees
WHERE tenant_id = @tenant_id
  AND id = @id
FOR UPDATE;

-- name: SetEmployeeEmail :one
-- Writes the address on file, or clears it (NULL) (M10 EM-6).
--
-- 🔴 IT NAMES email AND NOTHING ELSE. A changed address cannot activate, deactivate
-- or move anybody, which keeps the header's list of UPDATEs a list of disjoint
-- writes.
--
-- THE VALUE IS VALIDATED BEFORE IT ARRIVES (internal/domain/tenant, against
-- internal/mail's recipient rule), and the column is citext with a PARTIAL unique
-- index (tenant_id, email) WHERE email IS NOT NULL -- so another person in the SAME
-- business holding the address answers 23505 on employees_tenant_email_key, which the
-- caller turns into a sentence, and NULL never collides.
--
-- The invitations this change must retire are retired by CancelPendingInvitesForEmployee
-- in the SAME transaction, not here: one statement per table keeps each table's
-- writes greppable in its own file.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS. A
-- foreign id matches nothing.
UPDATE employees
SET email = sqlc.narg('email')::citext
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, email;

-- name: LockEmployeeForExternalRefChange :one
-- The integration identity on file for ONE person, row-locked until the transaction ends
-- (M11 API-1, internal/domain/tenant.Staff.ChangeExternalRef).
--
-- FOR NO KEY UPDATE is the lock SetEmployeeExternalRef takes anyway (external_ref is not a
-- key column), taken FIRST so the "before" the trail records is the value the write
-- replaces: two owners saving at once write one after the other, each describing what the
-- other left. It does not conflict with the FOR KEY SHARE a foreign-key insert takes, so
-- a tap that names this employee is not held up by it.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS.
-- Q13 S6: the 00181 marker -- the panel's reference change refuses an anonymised person (tenant.ErrAlreadyAnonymised).
SELECT id, external_ref, location_id, (anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees
WHERE tenant_id = @tenant_id
  AND id = @id
FOR NO KEY UPDATE;

-- name: SetEmployeeExternalRef :one
-- Binds ONE person to the integrator's identity, or unbinds them (NULL) (M11 API-1, K-18:
-- the owner links an existing employee to the RMS/ERP record before the API is switched
-- on, so the first sync does not create a second row).
--
-- 🔴 IT NAMES external_ref AND NOTHING ELSE, like SetEmployeeEmail: a ref cannot
-- activate, deactivate or move anybody. updated_at moves because external_ref is one of
-- the directory's columns (migration 00037's trigger, K-21).
--
-- THE DATABASE IS THE AUTHORITY ON THE THREE REFUSALS, each by name:
--   employees_external_ref_shape         23514 -- the ref is not URL-safe (the boundary
--                                         checks the same pattern first);
--   employees_tenant_external_ref_key    23505 -- another LIVE person of this business
--                                         holds it (a deactivated one does not);
--   employees_home_or_external_ref       23514 -- unbinding somebody with no home venue
--                                         (K-14): the ref is then their only anchor.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS. A foreign id
-- matches nothing.
UPDATE employees
SET external_ref = sqlc.narg('external_ref')::text
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, external_ref;

-- ===========================================================================================
-- THE INTEGRATION API'S EMPLOYEE (M11 API-6; ADR 0028 §9, K-14, K-15, K-16, K-18, K-21, K-24).
-- internal/domain/tenant (staffapi.go) is the one caller; it runs these inside the API's write
-- runner (internal/apikey.Writes), whose transaction is in the KEY's tenant context.
--
-- NONE OF THEM SELECTS email OR location_id. The API never answers with an address (ADR 0028
-- §8: GET /v1/employees is e-mail-less) -- the address is compared in SQL where it has to be
-- (FindLinkableEmployeeByEmail, the unique index) and read back only as "is there one"
-- (has_email); and K-14's home venue is not part of the API's employee, so these statements
-- are not among the location_id readers internal/db's TestEmployeeLocationReaders_Counted
-- counts.
--
-- A LIVE ROW IS status <> 'deactivated' -- the predicate of employees_tenant_external_ref_key
-- and employees_tenant_email_key (00037, K-24). A deactivated row keeps its ref; a re-hire is a
-- NEW row under the same ref (ADR 0010, plan §2 item 9).
--
-- TENANT SCOPE (section 4.5, belt + braces): every statement binds tenant_id to @tenant_id as
-- a top-level conjunct of its own WHERE (and of every sub-query's), on top of RLS.
-- ===========================================================================================

-- name: GetLiveEmployeeByExternalRef :one
-- The live employee this business holds under the integrator's ref -- at most one
-- (employees_tenant_external_ref_key). NOT locked: it decides which path a PUT takes; the path
-- then locks the row by id (LockEmployeeForAPI) in the order ChangeEmail's comment argues.
-- same_email compares the address on file with the PUT's BYTE FOR BYTE (ErrSameEmail's rule: a
-- change of capitals is a change) without the address ever reaching Go.
SELECT id, status,
       (email::text IS NOT DISTINCT FROM sqlc.narg('email')::text)::boolean AS same_email
FROM employees
WHERE tenant_id = @tenant_id
  AND external_ref = @external_ref
  AND status <> 'deactivated';

-- name: GetLatestEmployeeByExternalRef :one
-- The most recent row under the ref, live or not: what GET /v1/employees/{ref} answers when
-- no live row holds the ref (the deactivated one; ADR 0010 -- a ref's history is its rows).
SELECT id
FROM employees
WHERE tenant_id = @tenant_id
  AND external_ref = @external_ref
ORDER BY (status <> 'deactivated') DESC, created_at DESC, id DESC
LIMIT 1;

-- name: FindLinkableEmployeeByEmail :one
-- K-18's first binding: a live employee of THIS business with no ref yet whose address is the
-- one the PUT carries (citext -- the column's own equality, which is also the unique index's).
-- At most one live row holds an address (employees_tenant_email_key), so at most one row.
-- NEVER across tenants: a holding's peers are not searched (K-24; ADR 0027 §13 item 10).
-- same_email says whether the bytes match too (a match in capitals only is still an address
-- change once bound -- ErrSameEmail's rule).
SELECT id,
       (email::text = @email::text)::boolean AS same_email
FROM employees
WHERE tenant_id = @tenant_id
  AND external_ref IS NULL
  AND status <> 'deactivated'
  AND email = @email::citext;

-- name: LockEmployeeForAPI :one
-- One employee, row-locked FOR UPDATE until the API write's transaction ends -- the mode
-- LockEmployeeForEmailChange takes and for its reason: it conflicts with the FOR KEY SHARE a
-- concurrent CreateInvite's foreign-key check holds, so an invitation being minted right now
-- for this person commits (or rolls back) before the PUT reads the row, and the PUT's second
-- retirement (staffapi.go) then sees it. activated_at says whether the person has ever
-- activated (K-15: an activated person's new address gets no invitation).
SELECT id, external_ref, employee_code, first_name, last_name, full_name, status,
       (email IS NOT NULL)::boolean AS has_email,
       (email::text IS NOT DISTINCT FROM sqlc.narg('email')::text)::boolean AS same_email,
       activated_at
FROM employees
WHERE tenant_id = @tenant_id
  AND id = @id
FOR UPDATE;

-- name: CreateEmployeeFromAPI :one
-- Opens the employee for a ref this business holds no live row under (a new person, or a
-- re-hire: ADR 0010). location_id stays NULL -- K-14: the integrator names no home venue, the
-- ref is the row's anchor (employees_home_or_external_ref). status is the column's DEFAULT,
-- 'invited' (CreateEmployee's argument: no literal here can be widened into 'active').
--
-- 🔴 THE CONCURRENCY GUARD IS THE UNIQUE INDEX, ANSWERED BY NAME. Two PUTs of a new ref race past
-- the lookup (no row to lock); the second INSERT waits on the first's index entry and, when the
-- first commits, raises 23505 on employees_tenant_external_ref_key. The caller runs this inside a
-- SAVEPOINT, rolls back to it on that name and takes the row the first one made as a change. An
-- address another live person holds raises 23505 on employees_tenant_email_key instead -- 409
-- email_unavailable (isEmailTaken), no row opened. It is not ON CONFLICT ... DO NOTHING
-- (CreateLocationFromAPI's form): the arbiter of a PARTIAL index needs its predicate restated,
-- and that trailing WHERE is read by internal/domain/tenant's §4.5 scan as the statement's own
-- (measured -- the scan went red on it); the belt is not loosened, the statement is written so it
-- has one WHERE.
--
-- THE TENANT IS SELECTED, NOT ASSIGNED (CreateLocationFromAPI's shape: the belt reads a WHERE).
INSERT INTO employees (tenant_id, external_ref, employee_code, first_name, last_name, full_name, email)
SELECT t.id, @external_ref, sqlc.narg('employee_code'), @first_name, @last_name, @full_name,
       sqlc.narg('email')::citext
FROM tenants t
WHERE t.id = @tenant_id
RETURNING id, external_ref, employee_code, first_name, last_name, full_name, status,
          (email IS NOT NULL)::boolean AS has_email;

-- name: UpdateEmployeeNamesFromAPI :one
-- Writes the integrator's names and code. NOTHING ELSE: not status (a PUT deactivates through
-- DeactivateEmployee, and nothing here can activate anybody), not the address (SetEmployeeEmail,
-- with the retirements beside it), not the placement. full_name is the two names joined -- the
-- name the panel's roster shows -- so a rename reaches the panel. updated_at moves through
-- 00037's trigger (K-21): every column named here is a directory column.
UPDATE employees
SET first_name    = @first_name,
    last_name     = @last_name,
    full_name     = @full_name,
    employee_code = sqlc.narg('employee_code')
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: GetAPIEmployee :one
-- One employee as the API answers with it (ADR 0028 §8, §9): NO ADDRESS -- whether there is one
-- (has_email), and the activation e-mail's state, from three LEFT JOINs:
--   r    a request waiting in the queue (invite_requests, K-17) -- queued_at NULL is none;
--   li   the newest invitation that can still be spent (not used, not retired, not expired --
--        ListPendingInvitesForEmployee's three conditions) AND WAS DELIVERED: its
--        invite.code_emailed row (or, in the panel mode, invite.code_shown_to_manager) names it by
--        detail.invite_id. A minted invitation whose send failed is NOT "sent" (API-6 review O-1);
--   la   the person's LAST delivery attempt in the trail -- emailed, shown, undelivered or refused;
--        last_undelivered says the last one did not reach anybody.
-- No code and no hash: employee_invites is read for id and created_at alone, audit_log for the
-- action, the time and the invitation's id -- both trail reads bound to this person, served by
-- audit_log_invite_delivery_idx (00054). The has_* flags carry the absences (sqlc cannot see a
-- derived table's LEFT JOIN as nullable; the coalesced times are then placeholders).
SELECT e.id, e.external_ref, e.employee_code, e.first_name, e.last_name, e.full_name, e.status,
       (e.email IS NOT NULL)::boolean AS has_email,
       e.activated_at, e.created_at, e.updated_at,
       r.requested_at AS queued_at,
       (li.employee_id IS NOT NULL)::boolean AS has_live_invite,
       coalesce(li.created_at, e.created_at)::timestamptz AS live_invite_at,
       coalesce(la.action IN ('invite.undelivered', 'invite.email_refused'), false)::boolean AS last_undelivered,
       coalesce(la.at, e.created_at)::timestamptz AS last_attempt_at
FROM employees e
LEFT JOIN invite_requests r ON r.tenant_id = @tenant_id AND r.employee_id = e.id
LEFT JOIN (
    SELECT i.employee_id, max(i.created_at)::timestamptz AS created_at
    FROM employee_invites i
    JOIN audit_log d ON d.tenant_id = @tenant_id
                    AND d.target = (@id::uuid)::text
                    AND d.target = i.employee_id::text
                    AND d.action IN ('invite.code_emailed', 'invite.code_shown_to_manager')
                    AND d.detail->>'invite_id' = i.id::text
    WHERE i.tenant_id = @tenant_id
      AND i.employee_id = @id
      AND i.used_at IS NULL
      AND i.cancelled_at IS NULL
      AND now() < i.expires_at
    GROUP BY i.employee_id
) li ON li.employee_id = e.id
LEFT JOIN (
    SELECT DISTINCT ON (la_a.target) la_a.target, la_a.action, la_a.at
    FROM audit_log la_a
    WHERE la_a.tenant_id = @tenant_id
  AND la_a.target = (@id::uuid)::text
      AND la_a.action IN ('invite.code_emailed', 'invite.code_shown_to_manager', 'invite.undelivered', 'invite.email_refused')
    ORDER BY la_a.target, la_a.at DESC, la_a.id DESC
) la ON la.target = e.id::text
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: ListAPIEmployees :many
-- A page of this business's employees, live and deactivated, panel-made (no ref) and API-made,
-- in id order after the cursor (the previous page's last id; NULL for the first page). The same
-- columns as GetAPIEmployee, for the same reasons -- no address.
--
-- THE PAGE IS CHOSEN FIRST (the CTE) and the activation e-mail's two trail reads run PER ROW of it
-- (LATERAL), each an index probe on audit_log_invite_delivery_idx (migration 00054: the four
-- delivery actions, keyed by tenant, target and time) -- API-6 review D-3, measured on 2 000
-- employees and 240 000 trail rows: reading the business's whole trail and sorting it took
-- 127-156 ms a page. The figures before and after are in ADR 0028's API-6 note.
WITH page AS (
    SELECT pe.id
    FROM employees pe
    WHERE pe.tenant_id = @tenant_id
      AND (sqlc.narg('after')::uuid IS NULL OR pe.id > sqlc.narg('after')::uuid)
    ORDER BY pe.id
    LIMIT @page_size
)
SELECT e.id, e.external_ref, e.employee_code, e.first_name, e.last_name, e.full_name, e.status,
       (e.email IS NOT NULL)::boolean AS has_email,
       e.activated_at, e.created_at, e.updated_at,
       r.requested_at AS queued_at,
       (li.created_at IS NOT NULL)::boolean AS has_live_invite,
       coalesce(li.created_at, e.created_at)::timestamptz AS live_invite_at,
       coalesce(la.action IN ('invite.undelivered', 'invite.email_refused'), false)::boolean AS last_undelivered,
       coalesce(la.at, e.created_at)::timestamptz AS last_attempt_at
FROM employees e
JOIN page pg ON pg.id = e.id
LEFT JOIN invite_requests r ON r.tenant_id = @tenant_id AND r.employee_id = e.id
LEFT JOIN LATERAL (
    SELECT max(i.created_at)::timestamptz AS created_at
    FROM employee_invites i
    WHERE i.tenant_id = @tenant_id
      AND i.employee_id = e.id
      AND i.used_at IS NULL
      AND i.cancelled_at IS NULL
      AND now() < i.expires_at
      AND EXISTS (SELECT 1
                    FROM audit_log d
                   WHERE d.tenant_id = @tenant_id
                     AND d.target = e.id::text
                     AND d.action IN ('invite.code_emailed', 'invite.code_shown_to_manager')
                     AND d.detail->>'invite_id' = i.id::text)
) li ON true
LEFT JOIN LATERAL (
    SELECT la_a.action, la_a.at
    FROM audit_log la_a
    WHERE la_a.tenant_id = @tenant_id
      AND la_a.target = e.id::text
      AND la_a.action IN ('invite.code_emailed', 'invite.code_shown_to_manager', 'invite.undelivered', 'invite.email_refused')
    ORDER BY la_a.at DESC, la_a.id DESC
    LIMIT 1
) la ON true
WHERE e.tenant_id = @tenant_id
ORDER BY e.id;

-- name: IsAdministratorAddress :one
-- Whether an address is, as citext, the address of an administrator of THIS business (ADR
-- 0022 §7: an activation link mailed to the panel's own inbox is ADR 0005 Y-D with one step
-- fewer). GetInviteRecipient asks the same at send time; the API asks it at the request, so the
-- integrator hears 422 instead of a queued request the worker would refuse.
SELECT EXISTS (
    SELECT 1
    FROM admin_users a
    WHERE a.tenant_id = @tenant_id
      AND a.email = @email::citext
)::boolean AS is_admin;

-- name: ListRollEmployees :many
-- The ROLL's second read (M12-21): the job title and the HOME venue of the people whose records
-- the week's ListWorkedShiftEvents returned, so the report can say "Line Cook · Valletta" under a
-- name and mark a day worked at another venue.
--
-- 🔴 IT IS A SEPARATE STATEMENT, NOT THREE MORE COLUMNS ON ListWorkedShiftEvents, AND THE REASON
-- IS §5 / Q17 RATHER THAN COST. Lateness is judged against the TAPPED venue's shift, never the
-- person's home one, and internal/domain/ledger's resolveShift is structurally unable to reach the
-- home venue because the row it is handed (ListWorkedShiftEventsRow) has no field for it. Putting
-- e.location_id on that row would turn the guarantee into a convention. The cost side agrees: the
-- worked-shift read returns up to ReportEventCap + 1 rows, and a person's title and home are a
-- per-PERSON fact that row would repeat on every one of them.
--
-- K-14: employees.location_id is NULL for a person with no home venue (migration 00037). The
-- reader treats NULL as "no home" -- no other-venue mark is claimed for that person, and their
-- counted shifts are reported as NOT JUDGED (ledger Totals.OtherVenueUnknown), never as "at home".
--
-- NO STATUS PREDICATE: a deactivated person's hours of this week are still on the Roll, and so is
-- their title. Every id is the tenant's own (ListWorkedShiftEvents' employee_id); a foreign id
-- matches nothing here -- the explicit predicate below and RLS both refuse it (§4.5).
--
-- TENANT SCOPE (§4.5, belt + braces): explicit e.tenant_id predicate, and the venue join re-states
-- the tenant in its ON clause so a home venue's NAME can never come from a neighbouring business.
-- Holding (K-39): a home venue is always the employer's own (the composite FK (location_id,
-- tenant_id) -> locations, migration 00003); no peer's venue is reachable from this statement.
--
-- MEASURED 2026-10-20 (EXPLAIN ANALYZE as tappa_app in the tenant's context, a PREPAREd statement
-- so the array is a real parameter; seed tenant 10000000-0000-4000-8000-000000000001 after `make
-- seed` + the simulated day, its 11 employees with records passed as the array; after ANALYZE,
-- warm, 4 runs):
--
--	Sort <- Hash Left Join (Seq Scan employees: tenant_id AND id = ANY($2);
--	                        Hash <- Seq Scan locations hl)   11 rows, 0.34 / 0.38 / 0.48 / 0.50 ms
--
-- A SEQ SCAN BECAUSE THE TABLE HOLDS 47 ROWS in that database, which is the planner's honest
-- answer at that size and says nothing about a large payroll; the id = ANY probe has the primary
-- key to use when a scan stops being cheaper. One observation with its conditions, not a property.
SELECT e.id,
       e.role,
       e.location_id AS home_location_id,
       hl.name       AS home_venue
FROM employees e
LEFT JOIN locations hl ON hl.tenant_id = e.tenant_id AND hl.id = e.location_id
WHERE e.tenant_id = @tenant_id
  AND e.id = ANY(@employee_ids::uuid[])
ORDER BY e.id;

-- name: ListTimesheetEmployees :many
-- GET /v1/timesheets' second read (M11 API-14, ADR 0046): who the page's employees are, on the API's
-- own identifiers -- the integrator's reference, the employee code and the names, the columns
-- GET /v1/directory answers for the business's own staff (ListDirectoryEmployees).
--
-- 🔴 NO e.email (ADR 0028 §8, K-24: no address leaves the API) and NO e.location_id: the home venue
-- is not a payroll fact, and ListTimesheetShiftEvents' rows (the hours) never meet this statement's,
-- so a person's home venue cannot reach the shift resolution (section 5 / Q17) through it.
--
-- NO STATUS PREDICATE: a deactivated person's hours of the period are still payable. Every id is the
-- tenant's own (ListTimesheetShiftEvents' employee_id); a foreign id matches nothing -- the explicit
-- predicate and RLS both refuse it (section 4.5).
SELECT e.id, e.external_ref, e.employee_code, e.first_name, e.last_name, e.full_name
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = ANY(@employee_ids::uuid[])
ORDER BY e.id;

-- name: SetEmployeeDayCutoff :one
-- The business-day cutoff of ONE PERSON: the most specific level. It is not a directory
-- column, so it does not move employees.updated_at (00037's trigger)
-- (M15-02, migration 00064, ADR 0032 §A.2). NULL = inherit the next level up;
-- sqlc.narg so "clear the override" is a value the caller can send.
-- WRITES THE SETTING ONLY. Who may change it, the shift-conflict warning, the
-- confirmation and the audit_log row are the panel's (M15-07, ADR 0032 §A.7); this
-- statement is the one write those all go through. It carries its own section 4.5
-- predicate (tenant_id) and is not left to RLS. RETURNING is what was stored, so
-- the screen re-renders from the database, not from the form.
UPDATE employees
SET day_cutoff = sqlc.narg('day_cutoff')
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, day_cutoff;

-- name: GetEmployeeUsualShift :one
-- The staff app's "Usual shift" line and the switch that allows it (M16-45, ADR 0050 (iv); Q52
-- (1) (a), (2) (c)): the person's department's shift, and their PROFILE location's shift and name.
-- The profile, not a tapped venue: the line says "usual", there is no tap, and it computes no late
-- minutes (CLAUDE.md §5's "the tapped location" is lateness's rule). The caller prefers the
-- department's shift when it is set, as the engine does.
--
-- staff_shift_visible is the owner's statement that these values are real shifts (00116); with it
-- off the caller shows nothing and uses no shift. The predicate is on every table (§4.5).
-- staff_hours_weeks (00117, M16-30) rides here for /me's hoursWeeks: the owner's My hours window,
-- NULL when off -- the app shows the My hours link only when it is set.
-- A person with no home venue (K-14) still gets a row: the location's three columns are NULL, so
-- only a department's shift can apply, and the line names no venue.
SELECT t.staff_shift_visible,
       t.staff_hours_weeks,
       d.shift_start AS department_shift_start,
       d.shift_end   AS department_shift_end,
       d.overnight   AS department_overnight,
       l.shift_start AS location_shift_start,
       l.shift_end   AS location_shift_end,
       l.overnight   AS location_overnight,
       l.name        AS location_name
FROM employees e
JOIN tenants t
  ON t.id = e.tenant_id AND t.id = @tenant_id
LEFT JOIN locations l
  ON l.tenant_id = e.tenant_id AND l.id = e.location_id AND l.tenant_id = @tenant_id
LEFT JOIN departments d
  ON d.tenant_id = e.tenant_id AND d.id = e.department_id AND d.tenant_id = @tenant_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: ListEmployeeDeletionRequests :many
-- The person's latest "delete my account" request from the staff app (M16-37), for the People
-- card: at most one instant, none when they never asked. From the trail itself -- the request
-- writes no other row. TENANT SCOPE (section 4.5): explicit predicate beside RLS; the target is the
-- employee id as the trail writes it.
--
-- WHAT IT CLOSED comes from the row's own detail (tenant.deletionDetail), never from the person's
-- status now: a person deactivated when they asked kept their credentials, and one deactivated
-- since was signed out when they asked. signed_out is "a revoked count is not 0" -- compared as
-- text, so a detail of another shape reads false instead of failing the cast (ListAPIBudgetAlerts'
-- lesson); deactivated is the detail's flag.
SELECT a.at,
       (coalesce(a.detail->>'revoked_sessions', '0') <> '0'
        OR coalesce(a.detail->>'revoked_devices', '0') <> '0')::boolean AS signed_out,
       (coalesce(a.detail->>'deactivated', '') = 'true')::boolean AS deactivated
FROM audit_log a
WHERE a.tenant_id = @tenant_id
  AND a.action = 'employee.deletion_requested'
  AND a.target = @employee_target
ORDER BY a.at DESC
LIMIT 1;

-- name: LockEmployeeForDeletionRequest :one
-- SERIALISE ONE PERSON'S DELETION REQUESTS (M16-37's repeat rule). A deactivated person keeps their
-- app device (T59), so they can ask again and again; a repeat inside RecentDeletionRequestExists'
-- window writes nothing. That is a READ-THEN-DECIDE, and without a lock two concurrent requests both
-- read "none yet" and both write (LockAPIDeactivationBudget's argument: READ COMMITTED takes a fresh
-- snapshot per statement, and a transaction-scoped advisory lock is released only after its COMMIT
-- is visible). It is the transaction's FIRST statement, before the revokes' row locks.
--
-- THE KEY IS NAMESPACED ('deletion-request:' keeps it apart from LockEmployeeForTap's bare
-- "<tenant>:<employee>" and every other key) and taken by this statement alone, so it joins no lock
-- cycle; a hash collision serialises two unrelated requests and mixes nothing.
--
-- IT READS THE PERSON'S ROW and takes the lock in the SELECT LIST (LockAPIDeactivationBudget's §4.5
-- shape): explicit tenant_id beside RLS, and a person not on this business's roster returns NO ROW
-- and takes no lock.
SELECT e.id,
       (pg_advisory_xact_lock(hashtextextended('deletion-request:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: RecentDeletionRequestExists :one
-- Did this person already ask, in the last @window_seconds (the repeat rule's window)? Read under
-- LockEmployeeForDeletionRequest, after it, so a request committed by the holder before is seen.
-- `at` is the database's clock (00005's DEFAULT) and so is now(). TENANT SCOPE (section 4.5):
-- explicit predicate beside RLS; rides audit_log_tenant_target_idx.
SELECT EXISTS (
    SELECT 1
    FROM audit_log a
    WHERE a.tenant_id = @tenant_id
      AND a.action = 'employee.deletion_requested'
      AND a.target = @employee_target::text
      AND a.at > now() - make_interval(secs => @window_seconds::int)
) AS recent;

-- name: InsertEmployeeUnitAssignment :one
-- One dated row of the person's home-unit history (M17-08, migration 00127): the unit the employees row
-- holds NOW, from @effective_from (a Monday the caller worked out in the business's zone --
-- internal/domain/tenant's writer). Written in the same transaction as CreateEmployee or MoveEmployee, right
-- after it, so the pair copied here is the pair that statement just validated (the department belongs to the
-- venue); nothing a request supplied is the unit.
--
-- A PERSON WITH NO HOME VENUE GETS NO ROW (zero rows: an API-managed employee, K-14, is unit-less). The
-- panel never writes such a person, so the writer reads zero rows as a fault.
--
-- created_by IS THE TRANSACTION'S ACTOR, and 00127's trigger refuses anything else (42501); source is not
-- named -- tappa_app cannot write it, and its DEFAULT is 'panel'. id and created_at are the database's.
--
-- TENANT SCOPE (section 4.5, belt + braces): the row's tenant_id is the employee row's own, and that row is
-- matched by @tenant_id as a top-level conjunct, on top of RLS and the composite keys.
INSERT INTO employee_unit_assignments (
    tenant_id, employee_id, location_id, department_id, effective_from, created_by
)
SELECT e.tenant_id, e.id, e.location_id, e.department_id, @effective_from::date, @created_by::uuid
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
  AND e.location_id IS NOT NULL
RETURNING id, location_id, department_id, effective_from, created_at;

-- name: InsertEmployeeUnitAssignmentAPI :one
-- InsertEmployeeUnitAssignment's /v1 twin (M17-43, migration 00167): the unit the employees row holds NOW, from
-- @effective_from, written inside the /v1 runner's transaction. created_by is not named -- the writer is an API key or
-- an OAuth grant, not an admin_users row (its id is in the trail, K-23) -- and source is not named either: its DEFAULT
-- reads the runner's 'api' marker (00167), and 00127's CHECK holds that an api row names no writer. Without the marker
-- the DEFAULT is 'panel' and the same CHECK refuses the writer-less row, so this statement cannot write a panel row.
--
-- A PERSON WITH NO HOME VENUE GETS NO ROW (zero rows); the writer sets the venue first, in the same transaction.
--
-- TENANT SCOPE (section 4.5, belt + braces): the row's tenant_id is the employee row's own, matched by @tenant_id as a
-- top-level conjunct, on top of RLS and the composite keys.
INSERT INTO employee_unit_assignments (
    tenant_id, employee_id, location_id, department_id, effective_from
)
SELECT e.tenant_id, e.id, e.location_id, e.department_id, @effective_from::date
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
  AND e.location_id IS NOT NULL
RETURNING id, location_id, department_id, effective_from, created_at;

-- name: ListEmployeeUnitAssignmentsUpTo :many
-- The rows the unit resolver chooses from on day @as_of (M17-08): every row of the business already in force
-- on that day (effective_from <= @as_of). internal/domain/tenant hands them, per employee, to
-- internal/domain/workweek's Resolve -- the latest start, then the newest created_at, then the largest id --
-- so the rule is written once; a week asks with its Monday, a month with its last day.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate beside RLS; rides
-- employee_unit_assignments_tenant_employee_from_idx.
SELECT a.id, a.employee_id, a.location_id, a.department_id, a.effective_from, a.created_at
FROM employee_unit_assignments a
WHERE a.tenant_id = @tenant_id
  AND a.effective_from <= @as_of::date
ORDER BY a.employee_id, a.effective_from, a.created_at, a.id;

-- name: ListPersonUnitAssignments :many
-- EVERY row of ONE person's unit history, unfiltered by day (M17-22; M17-20's "bir kaydın görünümü", second round D1,
-- fourth round O2): a leave record's view resolves the home unit of each Monday of the record in memory, from this one
-- read. No as_of predicate, on purpose: a record whose days all precede the person's first row would read an empty set
-- through ListPersonUnitAssignmentsUpTo, the person would look row-less and the earliest-row rule would never apply.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate beside RLS; rides
-- employee_unit_assignments_tenant_employee_from_idx.
SELECT a.id, a.employee_id, a.location_id, a.department_id, a.effective_from, a.created_at
FROM employee_unit_assignments a
WHERE a.tenant_id = @tenant_id
  AND a.employee_id = @employee_id
ORDER BY a.effective_from, a.created_at, a.id;

-- name: ListUnitAssignmentsOfPeople :many
-- ListPersonUnitAssignments for several people in one read (M17-22; a grid week, a plan log day -- M17-23): every row
-- of every person of @employee_ids, unfiltered by day, for the same in-memory resolution.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate beside RLS; rides
-- employee_unit_assignments_tenant_employee_from_idx.
SELECT a.id, a.employee_id, a.location_id, a.department_id, a.effective_from, a.created_at
FROM employee_unit_assignments a
WHERE a.tenant_id = @tenant_id
  AND a.employee_id = ANY (@employee_ids::uuid[])
ORDER BY a.employee_id, a.effective_from, a.created_at, a.id;

-- name: ListPersonUnitAssignmentsUpTo :many
-- ListEmployeeUnitAssignmentsUpTo for ONE person (M17-04): the rows a punch write's scope check hands to the same
-- resolver (internal/domain/tenant ResolveUnits -> workweek.Resolve) -- the rule is still written once; only the
-- set of rows is narrower. Read inside the write's own transaction (ADR 0052 Ç1's one rule: the person's unit on the
-- Monday of the punch's week).
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate beside RLS; rides
-- employee_unit_assignments_tenant_employee_from_idx.
SELECT a.id, a.employee_id, a.location_id, a.department_id, a.effective_from, a.created_at
FROM employee_unit_assignments a
WHERE a.tenant_id = @tenant_id
  AND a.employee_id = @employee_id
  AND a.effective_from <= @as_of::date
ORDER BY a.effective_from, a.created_at, a.id;
