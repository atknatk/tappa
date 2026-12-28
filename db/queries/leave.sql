-- leave.sql -- the leave write path and its live reads (M17-22; docs/plan/m17-ik.md M17-22, ADR 0052 "M17-20 uygulama
-- notu"; migration 00144).
--
-- THE LIVE SHAPE (M17-20's one form, TestLeave00144_EveryLeaveReadIsLiveAndUnlimited reads this file): a record is live
-- while no 'rejected' or 'cancelled' step names it. Every statement here that reads leave_records carries NOT EXISTS
-- (SELECT 1 FROM leave_steps AS x WHERE ... x.step IN ('rejected', 'cancelled') AND x.record_id = r.id), but the one
-- lookup by id (GetLeaveRecord), which must find a record that is no longer live to say so -- it is listed by name in
-- that test's exceptions. The current state is derived from the birth and the submitted / approved steps, never read
-- from born_status alone.
--
-- NO LIMIT ANYWHERE (M17-20's "Bedel"): a record's visibility is decided in Go (internal/domain/leave view.go), so no
-- reader limits its rows before that filter. The lists are naturally bounded: one person's history, one week's people.
-- The panel's rule; the exceptions are named in internal/db's leaveLimitedReaders (/v1's ListApprovedLeaveForAPI pages
-- the whole business, its filter its own -- M17-45).
--
-- TENANT SCOPE (CLAUDE.md §4.5, belt and braces): every statement carries its own tenant_id predicate and every join
-- restates it, although RLS is on. No unit filter: the view is Go's (M17-20's definition).
--
-- NOTHING HERE UPDATES OR DELETES A LEAVE ROW: the record and its steps are append-only for every role (00144). The two
-- configuration tables are only INSERTed, ON CONFLICT DO NOTHING (the materialiser). The one UPDATE here is an annual
-- allowance row's soft deletion (deleted_by alone, M17-25) -- an entitlement is configuration, not a leave record.

-- name: LockLeavePerson :one
-- THE PERSON'S LEAVE LOCK, and the facts the write checks about them, in one statement (shifts.sql's LockPlanPerson
-- shape): a person not on this business's roster returns NO ROW and takes no lock. The employees row is read with a
-- plain SELECT -- no FOR SHARE or FOR UPDATE (M17-22 step 4, third eye D4): 00144's belts take the row FOR SHARE at the
-- INSERT, and only they.
--
-- THE KEY IS NAMESPACED ('leave:'), the one 00144's belts take again: a leave write never waits behind a tap (the tap's
-- person lock is unprefixed) nor a tap behind a leave write, and a plan write takes 'shift-plan:' before it.
-- The profile venue answers one question: may the actor read the person (ActEmployeeRead, M17-14's rule)?
SELECT e.status,
       e.location_id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.admin_user_id,
       (pg_advisory_xact_lock(hashtextextended('leave:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetLeavePerson :one
-- The person's employment facts WITHOUT the leave lock (M17-17): the shift editor's day-type gate and badges are a
-- read, and a read does not queue behind a write. Its answer is advisory -- the label arm's write takes the lock and
-- asks the gate again (M17-23 step 10). A person not on this business's roster returns no row. No profile venue: the
-- editor's view is the dated unit's (view.go), and the person's scope is the grid's question, asked before this read.
SELECT e.status,
       e.employment_type
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetLeaveCardPerson :one
-- The person's facts for the employee card's annual leave section (M17-25), WITHOUT the leave lock -- the card is a
-- read and does not queue behind a write. The profile venue answers ONE question: may the actor read the person's
-- leave at all (ActLeaveRead over the card's own venue, M17-06's card)? No: the one answer ErrUnknownPerson. The
-- records' own view is the dated unit's (view.go), never this venue's. A person with no home venue is readable by head
-- office alone (K-14). A person not on this business's roster returns no row.
SELECT e.status,
       e.location_id,
       e.employment_type
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetLeaveRecord :one
-- ONE RECORD BY ID, live or not -- the lookup of Confirm, Cancel and Decide (M17-22 choice 1). It must find a record
-- that is no longer live (a second cancellation is told so), so it is the one statement here without the liveness
-- anti-join (TestLeave00144_EveryLeaveReadIsLiveAndUnlimited's named exception). The state is the four step flags;
-- submitted_by is the actor who put a planned record to pending (Q90 (b)'s "writer", fourth round O1). No unit filter:
-- the caller decides the view in Go, and an out-of-view record answers exactly as one that does not exist. created_by is
-- NULL on an employee's own request (00180, M17-56), whose four-eyes writer is requester_link, the person's panel login
-- frozen at the request (NULL when they had none).
SELECT r.id,
       r.employee_id,
       r.type_code,
       r.start_date,
       r.end_date,
       r.born_status,
       r.origin,
       r.created_by,
       r.requester_link,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'submitted')::boolean AS submitted,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'approved')::boolean AS approved,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'rejected')::boolean AS rejected,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'cancelled')::boolean AS cancelled,
       sub.created_by AS submitted_by
FROM leave_records r
-- One submitted step at most (00144's unique key on (tenant_id, record_id, step)).
LEFT JOIN leave_steps sub ON sub.tenant_id = r.tenant_id AND sub.record_id = r.id AND sub.step = 'submitted'
WHERE r.tenant_id = @tenant_id
  AND r.id = @id;

-- name: ListLivePersonLeave :many
-- ONE PERSON'S LIVE RECORDS overlapping [@from_day, @through_day] (both inclusive), with the derived state: the write's
-- overlap check, its gates' counters (the year, the maternity episodes, the week) and the person reader. Rides
-- leave_records_tenant_employee_start_idx. The bounds are bare parameters (CLAUDE.md §6).
SELECT r.id,
       r.type_code,
       r.start_date,
       r.end_date,
       r.born_status,
       r.origin,
       r.location_id,
       r.department_id,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'submitted')::boolean AS submitted,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'approved')::boolean AS approved
FROM leave_records r
WHERE r.tenant_id = @tenant_id
  AND r.employee_id = @employee_id
  AND r.start_date <= @through_day::date
  AND r.end_date >= @from_day::date
  AND NOT EXISTS (SELECT 1 FROM leave_steps AS x WHERE x.tenant_id = r.tenant_id AND x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)
ORDER BY r.start_date, r.id;

-- name: ListLivePeopleLeave :many
-- ListLivePersonLeave for several people at once (a grid week, a plan log day; M17-23 reads it): the live records of
-- every person of @employee_ids overlapping [@from_day, @through_day]. The caller filters them by the view in Go,
-- after one read of the same people's unit rows (ListUnitAssignmentsOfPeople).
SELECT r.id,
       r.employee_id,
       r.type_code,
       r.start_date,
       r.end_date,
       r.born_status,
       r.origin,
       r.location_id,
       r.department_id,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'submitted')::boolean AS submitted,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'approved')::boolean AS approved
FROM leave_records r
WHERE r.tenant_id = @tenant_id
  AND r.employee_id = ANY (@employee_ids::uuid[])
  AND r.start_date <= @through_day::date
  AND r.end_date >= @from_day::date
  AND NOT EXISTS (SELECT 1 FROM leave_steps AS x WHERE x.tenant_id = r.tenant_id AND x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)
ORDER BY r.employee_id, r.start_date, r.id;

-- name: ListLeavePunches :many
-- THE PERSON'S PUNCHES THAT A LEAVE DAY READS, over [@from_at, @until_at) of occurred_at (M17-22 step 7 and choice 8;
-- rides transactions_tenant_employee_occurred_idx, 00005). Each row's day is the caller's (tenant.PunchDay: the
-- business day's date when business_day_start is set, else the local date of occurred_at, in the business's zone), so
-- the window is one calendar day wider on each side than the days asked about.
--
-- WHICH ROWS: practice rows never; of the rest, ok rows and flag rows that no review rejected -- every channel, the
-- manual ones and a holding tap of this business's person included (the employer's record). reject and ignored rows are
-- not attendance. blocks is the "a punch on the day" 409's set (a PENDING flag counts there: it may yet be approved);
-- countable is M17-27's set, Q92 (a)'s Punched (ok, or a flag a review approved). The statement reads every venue and
-- every partner venue of the person: the 409's named cost (third eye O2) -- the answer carries no venue, time or count.
SELECT t.occurred_at,
       t.business_day_start,
       (t.verdict = 'ok' OR EXISTS (SELECT 1 FROM transaction_reviews v WHERE v.tenant_id = t.tenant_id AND v.transaction_id = t.id AND v.outcome = 'approved'))::boolean AS countable
FROM transactions t
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id
  AND t.occurred_at >= @from_at::timestamptz
  AND t.occurred_at < @until_at::timestamptz
  AND t.practice = false
  -- M17-29 (the Faz C hand-over): a voided punch is no punch of the day -- neither the 409's nor the countable set.
  AND NOT EXISTS (SELECT 1 FROM transaction_voids vd WHERE vd.tenant_id = @tenant_id AND vd.transaction_id = t.id)
  AND (t.verdict = 'ok'
       OR (t.verdict = 'flag'
           AND NOT EXISTS (SELECT 1 FROM transaction_reviews v WHERE v.tenant_id = t.tenant_id AND v.transaction_id = t.id AND v.outcome = 'rejected')))
ORDER BY t.occurred_at, t.id;

-- name: ListLiveAnnualEntitlements :many
-- The person's dated annual allowance rows that are not soft-deleted (M17-21's Allowance resolves them at the year's
-- end; a deleted row never takes part).
SELECT a.id, a.days, a.effective_from, a.created_at
FROM annual_leave_entitlements a
WHERE a.tenant_id = @tenant_id
  AND a.employee_id = @employee_id
  AND a.deleted_at IS NULL
ORDER BY a.effective_from, a.created_at, a.id;

-- name: ListLeaveTypes :many
-- The business's type rows (M17-20's leave_types). Fewer than six -- none, before the first leave write -- is read as
-- the preset's (leaverules.Types.Config): a missing row is a value, not a permission.
SELECT t.code, t.requires_approval, t.active, t.full_pay_days, t.half_pay_days
FROM leave_types t
WHERE t.tenant_id = @tenant_id
ORDER BY t.code;

-- name: GetHRSettings :one
-- The business's HR parameters (M17-20's hr_settings). No row: the caller answers the preset.
SELECT h.leave_divisor, h.weekly_off_cap, h.annual_default_days, h.badge_amber_days, h.holiday_credit
FROM hr_settings h
WHERE h.tenant_id = @tenant_id;

-- name: InsertLeaveTypePreset :exec
-- THE MATERIALISER'S TYPE ROW (M17-20 choice 9): the preset's row for one code, or nothing when the business has it
-- already. The caller writes the six in leaverules' closed code order, then the settings row, so two first writes of
-- one business wait on each other at the unique key instead of deadlocking. The two day counts are NULL for every
-- type but sick and maternity (00144's leave_types_days_on_limited_types): the caller passes NULL there.
INSERT INTO leave_types (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days)
VALUES (@tenant_id, @code, @requires_approval, @active, sqlc.narg(full_pay_days)::smallint, sqlc.narg(half_pay_days)::smallint)
ON CONFLICT (tenant_id, code) DO NOTHING;

-- name: InsertHRSettingsPreset :exec
-- THE MATERIALISER'S SETTINGS ROW, written after the six type rows.
INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
VALUES (@tenant_id, @leave_divisor, @weekly_off_cap, @annual_default_days, @badge_amber_days, @holiday_credit)
ON CONFLICT (tenant_id) DO NOTHING;

-- name: InsertLeaveRecord :one
-- A Work Hours record (M17-22's Mark): no unit, no plan entry (00144 choice 3). created_by is the transaction's actor
-- (00144's actor belt); id and created_at are the database's. The cast keeps the writer a value: a panel record always
-- names one (00180's leave_records_writer_unless_requested).
INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
VALUES (@tenant_id, @employee_id, @type_code, @start_day::date, @end_day::date, @born_status, 'work_hours', @created_by::uuid)
RETURNING id;

-- name: InsertLeaveStep :exec
-- One transition of a record (Confirm's submitted / approved, Decide's approved / rejected, Cancel's cancelled). 00144's
-- lifecycle belt judges it under the person's leave lock; a second of the same step is the unique key's 23505. reason is
-- a rejection's alone (NULL otherwise), trimmed and 1-1000 characters -- checked at the boundary before it gets here.
INSERT INTO leave_steps (tenant_id, record_id, step, reason, created_by)
VALUES (@tenant_id, @record_id, @step, sqlc.narg(reason)::text, @created_by);

-- ---------------------------------------------------------------- the roster's labels (M17-23) --
--
-- A ROSTER LABEL IS A LEAVE RECORD (Ç4): origin 'shift_plan', born 'planned', one day, naming the unit that wrote it and
-- the plan's parent entry (00144: plan_is_born_planned, plan_names_its_unit, plan_names_its_entry, plan_is_one_day;
-- leave_plan_entry_fits holds the unit and the writer to the parent's; the plan lock's belts hold its week). The plan
-- write takes the person's 'shift-plan:' lock, then 'leave:' (LockLeavePerson), and only then reads.

-- name: InsertPlanLeave :one
-- One day label of the plan write (internal/domain/leave plan.go): created_by is the transaction's actor (00144's actor
-- belt) and the parent entry's writer (leave_plan_entry_shares_the_writer).
INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id,
                           department_id, plan_entry_id, created_by)
VALUES (@tenant_id, @employee_id, @type_code, @day::date, @day::date, 'planned', 'shift_plan', @location_id::uuid,
        sqlc.narg(department_id)::uuid, @plan_entry_id::uuid, @created_by::uuid)
RETURNING id;

-- name: InsertPlanLeaveCancel :exec
-- The plan write's end of its own unit's planned label: a 'cancelled' step naming the parent entry (00144's
-- leave_plan_entry_names_the_unit holds it to the record's unit; the lifecycle belt to a live record).
INSERT INTO leave_steps (tenant_id, record_id, step, plan_entry_id, created_by)
VALUES (@tenant_id, @record_id, 'cancelled', @plan_entry_id::uuid, @created_by);

-- name: GetLeaveUnitName :one
-- The names of a label's unit: the plan write's 409 names another unit's label by its unit (Q85 (a)). No leave row.
SELECT l.name AS location_name,
       d.name AS department_name
FROM locations l
LEFT JOIN departments d ON d.tenant_id = l.tenant_id AND d.id = sqlc.narg(department_id)::uuid
WHERE l.tenant_id = @tenant_id
  AND l.id = @location_id;

-- name: ListPlanLeaveMarkedInEntries :many
-- THE PLAN LOG'S "MARKED" LINES (M17-23 choice 7): the labels the given parent entries wrote, LIVE OR NOT -- the log
-- is history, so a label cancelled since is still the line its entry wrote (the leaveRecordReaders exception, as
-- ListShiftLogChildren reads removed rows). The caller decides each line's type by the record's view in Go; the
-- person's name is the log's own (the entry names the person already).
SELECT r.plan_entry_id,
       r.employee_id,
       e.full_name AS employee_name,
       r.type_code,
       r.start_date
FROM leave_records r
JOIN employees e ON e.tenant_id = r.tenant_id AND e.id = r.employee_id
WHERE r.tenant_id = @tenant_id
  AND r.plan_entry_id = ANY(@entry_ids::uuid[])
ORDER BY r.plan_entry_id, r.start_date, r.id;

-- name: ListPlanLeaveEndedInEntries :many
-- THE PLAN LOG'S "REMOVED" LINES: the labels the given parent entries ended (a 'cancelled' step naming the entry),
-- with the ended record's person, type and day. History, like the marked lines.
SELECT s.plan_entry_id,
       r.employee_id,
       e.full_name AS employee_name,
       r.type_code,
       r.start_date
FROM leave_steps s
JOIN leave_records r ON r.tenant_id = s.tenant_id AND r.id = s.record_id
JOIN employees e ON e.tenant_id = s.tenant_id AND e.id = r.employee_id
WHERE s.tenant_id = @tenant_id
  AND s.plan_entry_id = ANY(@entry_ids::uuid[])
  AND s.step = 'cancelled'
ORDER BY s.plan_entry_id, r.start_date, s.id;

-- ---------------------------------------------------------------- the leave screens (M17-25) --

-- name: ListPersonAnnualHistory :many
-- THE CARD'S ANNUAL LIST (M17-25): one person's ANNUAL records that start in [@from_day, @through_day] -- the year a
-- record's days are counted in (M17-21: a record belongs to its start year) -- in every state, a rejected or cancelled
-- one included, because the card draws each with its status. History, so no liveness anti-join (leaveRecordReaders).
-- No unit filter: the caller keeps a record only when it is in the reader's view (view.go), and draws no other type.
-- The four step flags derive the state (never born_status alone).
SELECT r.id,
       r.start_date,
       r.end_date,
       r.born_status,
       r.origin,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'submitted')::boolean AS submitted,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'approved')::boolean AS approved,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'rejected')::boolean AS rejected,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'cancelled')::boolean AS cancelled
FROM leave_records r
WHERE r.tenant_id = @tenant_id
  AND r.employee_id = @employee_id
  AND r.type_code = 'annual'
  AND r.start_date >= @from_day::date
  AND r.start_date <= @through_day::date
ORDER BY r.start_date, r.id;

-- name: ListPersonRejectedLeave :many
-- THE DAY MODAL'S REJECTED LINE (M17-35 choice 7, Q95 (a)): one person's REJECTED records overlapping
-- [@from_day, @through_day] (both inclusive), each with its rejection -- the step's reason, writer and moment -- and the
-- record's two writers: the birth's (created_by) and the submitted step's (NULL when it was born pending). Not live by
-- definition, so no liveness anti-join (leaveRecordReaders); no unit filter and no LIMIT: the caller keeps a record only
-- when it is in the reader's view (view.go's RejectedLeave) and decides there whether the reader is shown the reason.
-- One rejected and one submitted step at most (00144's unique key on (tenant_id, record_id, step)).
SELECT r.id,
       r.type_code,
       r.start_date,
       r.end_date,
       r.created_by,
       sub.created_by AS submitted_by,
       rej.reason AS rejection_reason,
       rej.created_by AS rejected_by,
       rej.created_at AS rejected_at
FROM leave_records r
JOIN leave_steps rej ON rej.tenant_id = r.tenant_id AND rej.record_id = r.id AND rej.step = 'rejected'
LEFT JOIN leave_steps sub ON sub.tenant_id = r.tenant_id AND sub.record_id = r.id AND sub.step = 'submitted'
WHERE r.tenant_id = @tenant_id
  AND r.employee_id = @employee_id
  AND r.start_date <= @through_day::date
  AND r.end_date >= @from_day::date
ORDER BY rej.created_at, r.id;

-- name: ListPendingLeave :many
-- THE PENDING BLOCK (M17-25; head office's alone): every live record waiting for a decision -- born pending, or a
-- planned label submitted and not yet approved -- with its person, its writer (the actor who put it to pending:
-- decide.go's four-eyes rule -- the birth's writer when it was born pending, else the submitted step's) and the moment
-- it began to wait. NO LIMIT (M17-20's "Bedel"): the caller filters by the view in Go and cuts the list after it.
-- THE WRITER IS A LEFT JOIN (M17-56): an employee's own request names no writer (created_by NULL, 00180), and an INNER
-- JOIN would drop it from the block without a word; writer_name is then NULL and the panel says who asked.
SELECT r.id,
       r.employee_id,
       e.full_name AS employee_name,
       r.type_code,
       r.start_date,
       r.end_date,
       r.origin,
       w.full_name AS writer_name,
       (CASE WHEN r.born_status = 'pending' THEN r.created_at ELSE sub.created_at END)::timestamptz AS waiting_since
FROM leave_records r
JOIN employees e ON e.tenant_id = r.tenant_id AND e.id = r.employee_id
LEFT JOIN leave_steps sub ON sub.tenant_id = r.tenant_id AND sub.record_id = r.id AND sub.step = 'submitted'
LEFT JOIN admin_users w ON w.tenant_id = r.tenant_id
                       AND w.id = (CASE WHEN r.born_status = 'pending' THEN r.created_by ELSE sub.created_by END)
WHERE r.tenant_id = @tenant_id
  AND (r.born_status = 'pending' OR sub.id IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM leave_steps a WHERE a.tenant_id = r.tenant_id AND a.record_id = r.id AND a.step = 'approved')
  AND NOT EXISTS (SELECT 1 FROM leave_steps AS x WHERE x.tenant_id = r.tenant_id AND x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)
ORDER BY waiting_since, r.id;

-- name: InsertAnnualEntitlement :one
-- A dated annual allowance row (M17-25). created_by is the transaction's actor (00144's actor belt); 00144's own-row
-- belt refuses a linked manager's own row (leave_not_on_own_row). days 0-366 is checked at the boundary first.
INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by)
VALUES (@tenant_id, @employee_id, @days, @effective_from::date, @created_by)
RETURNING id;

-- name: DeleteAnnualEntitlement :one
-- THE SOFT DELETION of one live allowance row of the person (M17-25): deleted_by alone -- the one column tappa_app may
-- update; deleted_at is 00144's trigger's. A row of another person, a deleted one or none at all returns NO ROW. The
-- row stays (append-only history); the resolution leaves it out.
UPDATE annual_leave_entitlements
SET deleted_by = @deleted_by
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND id = @id
  AND deleted_by IS NULL
RETURNING id;

-- name: ListApprovedLeaveForAPI :many
-- /v1's APPROVED LEAVE (M17-45; docs/plan/m17-ik.md M17-45 choices 3-5; ADR 0054 D2 (a)): one page of the business's
-- records that REACHED APPROVAL -- born approved, or given an approved step (a planned label Confirm approved
-- included) -- whose days touch [from_day, to_day]: start_date <= to_day AND end_date >= from_day. A record cancelled
-- AFTER its approval stays listed, with its cancellation's instant: the connected system learns of it on its next read
-- of the period (choice 5). A record that never reached approval -- a planned label never confirmed, a pending one, a
-- rejected one, one cancelled before any approval -- is never listed. The state is the steps', as stateFrom derives
-- it (rejected stands over everything; a rejection follows no approval -- 00144's lifecycle -- and is excluded anyway).
--
-- NOT LIVE, AND LIMITED (TestLeave00144_EveryLeaveReadIsLiveAndUnlimited's two named exceptions): the read reaches past
-- liveness on purpose (a cancelled approval is listed), and it carries a LIMIT because /v1's view is the whole business
-- and its filter is this statement's own -- the bound comes after the filter, not before a Go one (M17-20's rule is for
-- the panel's view).
--
-- THE CLASS IS DECIDED HERE AND THE TYPE NEVER LEAVES (choice 4, D7): the CASE is leaverules.ClassOf's mapping, held to
-- it code by code by a test; the statement returns the class and never type_code, so no Go struct carries the type. A
-- code outside the CASE is NULL, which COALESCE turns into '' so the column is a typed, never-NULL text (sqlc: string;
-- a bare ::text would make it string too, but a NULL would then fail inside pgx's scan as an anonymous error rather
-- than as the closed class); the caller's closed three-value check refuses '' and fails the whole read (never a row
-- dropped, never a silent 'paid').
--
-- THE WINDOW'S BOUNDS ARE BARE PARAMETERS (CLAUDE.md §6). floor_day is from_day - 365, computed in Go: a record spans at
-- most 366 days (00144's leave_records_range_within_a_year), so no record touching the window starts before it, and
-- the bound keeps the scan to a year. It rides 00175's leave_records_tenant_start_idx (tenant_id, start_date, id): the
-- window an index condition after tenant_id's equality, the order the index's (choice 8; chosen on reasoning, its plans
-- printed in CI by internal/handler/api's TestLeaveAPI_TheWindowIsAnIndexCondition, the 50 ms criterion not measured
-- here). The cursor is a position in (start_date, id) order; the first page passes after_day = floor_day and after_id =
-- the nil uuid (no gen_random_uuid() value is below it).
--
-- NO admin_users JOIN (choice 3, O2): a record whose writer or approver is gone or inactive is listed. The employees JOIN
-- has no status, archive or termination filter: an archived or departed person's approved leave is still paid for.
-- Every table carries an explicit tenant_id predicate on top of RLS (§4.5).
SELECT r.id,
       r.employee_id,
       e.external_ref  AS employee_external_ref,
       e.employee_code AS employee_code,
       r.start_date,
       r.end_date,
       COALESCE(CASE r.type_code
           WHEN 'weekly_off' THEN 'rest'
           WHEN 'day_off' THEN 'rest'
           WHEN 'unpaid' THEN 'unpaid'
           WHEN 'annual' THEN 'paid'
           WHEN 'sick' THEN 'paid'
           WHEN 'maternity' THEN 'paid'
       END, '')::text AS class,
       c.created_at    AS cancelled_at
FROM leave_records r
JOIN employees e
  ON e.tenant_id = @tenant_id
 AND e.id = r.employee_id
LEFT JOIN leave_steps c
       ON c.tenant_id = @tenant_id
      AND c.record_id = r.id
      AND c.step = 'cancelled'
WHERE r.tenant_id = @tenant_id
  AND r.start_date >= @floor_day::date
  AND r.start_date <= @to_day::date
  AND r.end_date >= @from_day::date
  AND (r.start_date, r.id) > (@after_day::date, @after_id::uuid)
  AND (r.born_status = 'approved'
       OR EXISTS (SELECT 1 FROM leave_steps a WHERE a.tenant_id = @tenant_id AND a.record_id = r.id AND a.step = 'approved'))
  AND NOT EXISTS (SELECT 1 FROM leave_steps j WHERE j.tenant_id = @tenant_id AND j.record_id = r.id AND j.step = 'rejected')
ORDER BY r.start_date, r.id
LIMIT @page_size;

-- ------------------------------------------------------------- the employee's own request (M17-56) --
--
-- THE EMPLOYEE ASKS FOR THEIR OWN LEAVE (U5; 00180): a record of origin 'employee', born pending, naming no writer. The
-- person comes from the session cookie alone (internal/handler/myleave); nothing here takes a person from a request
-- body. The write runs in the request's own marked transaction (internal/domain/leave request.go).

-- name: LockLeaveRequester :one
-- LockLeavePerson for the employee's own request, with the person's row held FOR SHARE until the commit (the card's
-- S1 race decision, coordinator 2026-12-25): admin_user_id -- the link the request freezes into requester_link -- is
-- read under that lock, and 00180's belt reads the same row FOR SHARE again at the INSERT, so no Unlink or Link can
-- land between the read and the write. The leave lock is taken in the select list first (the panel's order: the
-- 'leave:' key, then the row). A person not on this business's roster returns no row.
SELECT e.status,
       e.location_id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.admin_user_id,
       (pg_advisory_xact_lock(hashtextextended('leave:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
FOR SHARE OF e;

-- name: InsertLeaveRequest :one
-- The employee's own request: origin 'employee', born 'pending', no writer, no unit; requester_link is the person's
-- link read by LockLeaveRequester (NULL when they have none). 00180's CHECKs and belts hold every part again.
INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, requester_link)
VALUES (@tenant_id, @employee_id, @type_code, @start_day::date, @end_day::date, 'pending', 'employee', sqlc.narg(requester_link)::uuid)
RETURNING id;

-- name: ListOwnLeaveRequests :many
-- THE PERSON'S OWN REQUESTS (the page's list): origin 'employee' alone -- what the person asked, never a record a
-- manager wrote -- ending on or after @from_day, newest first, with the step flags the state is derived from. A refused
-- request is listed ("Not approved"), so this reads past liveness (leaveRecordReaders' named exception); no reason, no
-- writer and no decider is read: the person is told the outcome, never why (U5-a). The type is one of the three a
-- request can carry (00180's leave_records_request_types). One person's history: no LIMIT (M17-20).
SELECT r.id,
       r.type_code,
       r.start_date,
       r.end_date,
       r.created_at,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'approved')::boolean AS approved,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'rejected')::boolean AS rejected,
       EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'cancelled')::boolean AS cancelled
FROM leave_records r
WHERE r.tenant_id = @tenant_id
  AND r.employee_id = @employee_id
  AND r.origin = 'employee'
  AND r.end_date >= @from_day::date
ORDER BY r.start_date DESC, r.id;
