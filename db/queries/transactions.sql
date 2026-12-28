-- transactions.sql -- tenant-scoped reads and the single append-only write for
-- the product's core record. Every query carries an explicit tenant_id filter
-- (CLAUDE.md section 4.5, belt + braces on RLS). transactions is IMMUTABLE
-- (section 4.3): no UPDATE/DELETE queries exist here by design -- corrections are
-- a new row + audit_log, and the FLAGGED review flow writes to
-- transaction_reviews, never here.
--
-- POLICY DECISION COLUMNS (M3-07, migration 0008): policy_version_id, matched_sid,
-- policy_layer and policy_context bind each record to WHY it got its verdict. They
-- are part of every column list below so this file keeps returning the full store
-- Transaction model (additive). The tap engine's caller (M5-05) SUPPLIES the values
-- from policy.Decision + a section 4.7-safe policy.Context snapshot (a GPS DISTANCE,
-- never a raw coordinate); the DB CHECK transactions_policy_decision_consistent
-- guarantees the four columns are mutually consistent or all absent.

-- name: GetLastOpenTransaction :one
-- Direction toggle basis (CLAUDE.md section 5): the person's last OPEN check-in,
-- i.e. the most recent NON-PRACTICE type='in' with no later type='out'. If a row is
-- found the next tap is 'out'; if none (pgx.ErrNoRows) the next tap is 'in'.
-- Ordering is by occurred_at, NOT by calendar day, so the overnight shift (Rusty
-- Bar 18:00-02:00) toggles correctly at a 02:00 exit. Neutral on verdict: 'in' only
-- ever appears on decided taps (reject/ignored carry NULL type), so filtering on the
-- direction column is enough; whether a flagged 'in' counts is a domain (M3) call,
-- not the store's. Reads 00094's, 00091's and 00092's partial indexes (T245, below).
--
-- 🔴 `NOT t.practice` IS THE FIX FOR A MEASURED SECTION 5 VIOLATION (ADR 0008,
-- M5-11). This query used to be practice-NEUTRAL and the exclusion lived in the
-- caller, which discarded a practice row WITHOUT LOOKING AT THE ONE BENEATH IT. So
-- a practice row that merely sorted newest made a real, still-open check-in
-- invisible: the next tap resolved to 'in' instead of 'out', the real entry never
-- closed, and nothing signalled it (verdict ok, no note, no flag). Measured, three
-- rows per arm, the only difference being the practice row's occurred_at:
--
--      practice OLDER than the real 'in'  -> third tap 'out', 0 open check-ins
--      practice NEWER than the real 'in'  -> third tap 'in',  2 open check-ins
--
-- Reachable over plain HTTP: occurred_at is a shipped form field and the
-- sys:occurred-at-bound ceiling is 72 h. It is also exactly the shape M9-01's
-- offline queue will produce.
--
-- WHY IN THE QUERY AND NOT IN GO. "The person's last open check-in" is ONE
-- question, and answering it needs the ordering -- a caller that reads a single row
-- and rejects it cannot see past it without asking again. Deciding it here also
-- makes this query agree with the anomaly count in
-- internal/handler/seedflow_db_test.go (openCheckIns), which already carried
-- `AND NOT t.practice`.
--
-- SCOPE, exactly: the predicate is on the entry (t, and l below) only. "Was this
-- entry closed later" stays practice-NEUTRAL, because a closing 'out' closes it
-- whatever flag it carries -- it is asked as TWO NOT EXISTS since T245 (below), one
-- per value of the NOT NULL practice column, so together they still see every 'out'.
-- A practice 'out' should not exist (tap.isPracticeTap required no prior tap and no
-- open check-in, so resolveDirection could not return 'out' for it; since ADR 0026
-- no new record is practice, pinned by TestDecide_NoNewRecordIsEverPractice) -- but
-- no CHECK says so, and this query does not lean on it.
--
-- 🔴 T245: ONE ENTRY, ONE PROBE PER HALF -- THE SAME ANSWER, MEASURED CHEAPER. The
-- statement used to be "the latest `in` with no later `out`" as one anti-join, and
-- the practice-neutral NOT EXISTS could not be proved from 00091's predicate (NOT
-- practice), so it read 00005's index and filtered every row of the person after
-- the entry -- the refused and ignored taps (type NULL) included. The planner also
-- picked a Seq Scan + Materialize of the person's outs, or walked every `in` of a
-- person who is checked out. Two rewrites, each one PURE LOGIC (no fact about the
-- data is assumed):
--   * l: "the latest `in` with no later `out`" IS "the latest `in` (l), if it has no
--     later `out`". If an `out` O follows l, it follows every earlier `in` too
--     ((occurred_at, id) is a total order), so none of them qualifies either.
--   * o / p: NOT EXISTS (an `out` after it) = NOT EXISTS (a non-practice one) AND NOT
--     EXISTS (a practice one) -- practice is boolean NOT NULL (00005). The first is
--     provable from 00091's predicate and reads it; the second reads 00092's
--     (`WHERE practice`), where only historic practice rows live.
-- The subqueries are bound to the parameters, not to t: t IS l (t.id = l.id, l
-- already carries the tenant and the person), so it is the same row set -- and no
-- correlated sub-query is left for the tenant-scope belt to exempt.
-- Measured (lane DB, 2026-11-11, a temporary copy of transactions with its indexes
-- and policy, as tappa_app; six shapes: an open `in` with 43 197 undirected rows
-- after it, the same checked out, 60 or 730 days of history; custom and generic):
-- before 249-2 962 buffers and up to 64 ms wherever a flood or a long checked-out
-- history was walked (Seq Scan of o, or 43 198 rows filtered on 00005), 8 where
-- neither was; after 9-13 buffers, under 1 ms, in all twelve runs -- the shapes
-- with nothing to walk pay a page or five for the second probe. The agreement and
-- the plan are pinned by internal/db's lastopen_test.go.
--
-- COST, MEASURED (EXPLAIN (ANALYZE, BUFFERS), 5001 rows for one person, ADR 0008):
-- the predicate NEVER narrows the index range -- `practice` is not in
-- transactions_tenant_employee_occurred_idx, so it lands as
-- `Filter: ((NOT practice) AND (type = 'in'))` next to the type filter that was
-- always there. What it changes is where LIMIT 1 stops. Person currently checked
-- IN (the defect shape): 7 -> 9 buffers. Person currently checked OUT with a
-- practice row on top: 9 -> 16090 buffers, because the practice row was buying an
-- early exit by returning the WRONG row; the same person WITHOUT a practice row
-- already costs 10246 buffers today. So this is not a new worst case, it is the
-- one every ordinary employee's check-in already pays. Making it cheap is an
-- INDEX question (a migration, deliberately out of M5-11's scope) -- answered by
-- T157's indexes and T245's shape (above); these numbers are M5-11's, kept as history.
--
-- @at AND THE id TIE-BREAK (M15-02, ADR 0032 §A.4). The question is "the check-in
-- open AT the tap's instant", and the instant is the one the tap is decided at --
-- the declared occurred_at if the client sent one, the server's now otherwise
-- (checkin.Record's occurredAt; the caller passes it, never a zero value: a zero
-- @at finds nothing, and every tap would become an `in`). Two bounds, and BOTH
-- are needed:
--   * the outer row: an entry declared AFTER @at was not open at @at. Without it a
--     queued Monday 17:00 checkout (M9-01's offline queue) arriving after Tuesday's
--     09:00 entry would see Tuesday's entry as "the last open one" and close the
--     wrong day.
--   * inside NOT EXISTS: an out declared after @at had not happened at @at, so it
--     cannot have closed the entry. Bounding only the outer row would let a later
--     row hide an entry that was open at @at -- the same queued checkout, seen from
--     the other side.
-- For a live tap @at is now -- Record's now, read BEFORE the person's advisory lock
-- is taken -- and the rows beyond it are chiefly a manager's manual record: one
-- placed up to manual.FutureGrace (one minute) ahead, or one written while this tap
-- waited for the lock (the manual path does not take the person's lock today; M15-05
-- changes that). Such a row does not count until its instant arrives -- the rule,
-- applied. The same person's concurrent second tap can also land beyond @at; it is
-- inside the 60 s debounce, so it is `ignored` and carries no direction.
--
-- The order is (occurred_at, id) everywhere: in the row comparison, so of an `in`
-- and an `out` at the SAME instant the one with the larger id is the later one
-- (strict `>` on occurred_at alone made a same-instant out close nothing, and the
-- ORDER BY without id picked either of two same-instant entries), and in the ORDER
-- BY. It is the order the checkout classification (tappa_checkout_class's callers)
-- and the ledger read (ListWorkedShiftEvents: per person, occurred_at then id), so
-- the three READERS agree about which of two same-instant rows already in the table
-- came first. id is gen_random_uuid() (00005): the tie-break is arbitrary but total
-- and stable, which is all an order needs.
--
-- ⚠️ THE WRITER IS NOT ONE OF THEM, for its own row. A tap that declares EXACTLY the
-- microsecond of the open entry is decided as that entry's `out` (the entry is open
-- at @at), but the new row's id is random, so in (occurred_at, id) order the later
-- readers put it BEFORE the entry about half the time (measured in the M15-02
-- security review: 14 of 40) -- then the out is not that entry's closing out and
-- the entry stays open in the list. It takes a hand-written POST that hits the
-- entry's microsecond, and it gains no hours: the pair counts zero time either way.
--
-- business_day_start, direction_source (00065, M15-09), the five shift_* columns
-- (00095, T152) and client (00109, M16-04) are in the list because this query returns
-- the whole store Transaction
-- (a row type without them would be a second model); nothing here filters on any of
-- them. Whether this entry is still in the tap's business day is the engine's question
-- (M15-03), and ADR 0032 §A.6 says why this query does not need the classification
-- while the cutoff stays fixed.
--
-- A VOIDED RECORD IS NOT IN THE CHAIN (M17-52, Q109 (a), user decision 2026-12-22). M17-29's
-- void filter (two shapes, below) on the three record sets: the latest `in` (l) skips a
-- voided entry, so the entry before it is the one asked about; the two "closed by a later `out`"
-- probes (o, p) skip a voided `out`, so a voided checkout closes nothing. With no void the three
-- void predicates hold for every row and the answer is today's (TestVoidedRecord_
-- GetLastOpenTransactionSkipsIt, its void=false arms). The read is the same statement -- no new round, no row lock
-- (transaction_voids is read plainly; the tap's lock inventory is unchanged) -- and a failure is
-- this query's failure, on the path it already had. The engine (tap.PredictDirection, tap.Decide)
-- is unchanged: only its input is.
-- TWO SHAPES, MEASURED (M17-52 third-eye round, a person of 20 003 rows, as tappa_app): l stops at
-- its first row that is not voided, so it probes transaction_voids' UNIQUE (tenant_id,
-- transaction_id) per row. o and p may walk the person's whole out history under a generic plan
-- (693 pages before M17-52), and a per-row probe there read 10 697; so they ask NOT IN over the
-- business's voids, read once into a hashed SubPlan -- 695 pages (custom plan 11 -> 13).
-- transaction_id is NOT NULL, so NOT IN is the anti-join. Named costs: the hash is the business's
-- voids, read once per tap whose entry has a later out to check, so it grows with the business's
-- lifetime void count (append-only; measured with 10 000 voids: custom plan 547 pages, 4.3 ms); and
-- a business whose voids outgrow work_mem loses the hash and the probe becomes a scan of them per
-- row. Narrowing the hash to the person's voids (joined to transactions on (tenant_id, id) with
-- employee_id) was measured and refused (M17-52 final gate, 20 003-row person, 10 000 business
-- voids, rolled back): custom 1 019-1 553 / generic 51 311 pages against this shape's 148-681 /
-- 988-1 018 -- the join reads every void's record. p is a belt: a practice row is not voidable
-- (00147's belt (d)), so no test can void one.
SELECT id, tenant_id, employee_id, location_id, department_id, tag_uid, ctr,
       type, occurred_at, source_ip, ip_match, gps_lat, gps_lng, gps_match,
       sun_valid, trust, verdict, note, channel, entered_by, practice, queued,
       created_at, policy_version_id, matched_sid, policy_layer, policy_context,
       site_tenant_id, site_location_id, site_tag_uid, business_day_start,
       direction_source, shift_source, shift_start, shift_end, shift_overnight,
       shift_timezone, client
FROM transactions t
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id
  AND t.type = 'in'
  AND NOT t.practice
  AND t.occurred_at <= @at
  AND t.id = (
      SELECT l.id
      FROM transactions l
      WHERE l.tenant_id = @tenant_id
        AND l.employee_id = @employee_id
        AND l.type = 'in'
        AND NOT l.practice
        AND l.occurred_at <= @at
        AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = l.id)
      ORDER BY l.occurred_at DESC, l.id DESC
      LIMIT 1
  )
  AND NOT EXISTS (
      SELECT 1
      FROM transactions o
      WHERE o.tenant_id = @tenant_id
        AND o.employee_id = @employee_id
        AND o.type = 'out'
        AND NOT o.practice
        AND (o.occurred_at, o.id) > (t.occurred_at, t.id)
        AND o.occurred_at <= @at
        AND o.id NOT IN (SELECT v.transaction_id FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id)
  )
  AND NOT EXISTS (
      SELECT 1
      FROM transactions p
      WHERE p.tenant_id = @tenant_id
        AND p.employee_id = @employee_id
        AND p.type = 'out'
        AND p.practice
        AND (p.occurred_at, p.id) > (t.occurred_at, t.id)
        AND p.occurred_at <= @at
        AND p.id NOT IN (SELECT v.transaction_id FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id)
  );

-- name: LockEmployeeForTap :exec
-- SERIALISE ONE PERSON'S TAP DECISION (ADR 0006, layer 4).
--
-- 🔴 THE DEBOUNCE IS A READ-THEN-DECIDE, and without this it loses the same way
-- CLAUDE.md section 4.4 says a counter check loses: N concurrent requests all
-- gather BEFORE any of them has written, so every one of them sees the same old
-- predecessor and none of them is a duplicate. Measured, -race, one employee:
-- 50 simultaneous POSTs -> 51 counted rows, zero ignored, in 0.41 s. TWO
-- simultaneous POSTs are already enough.
--
-- The lock is TRANSACTION-SCOPED (pg_advisory_xact_lock), so it is released by
-- COMMIT or ROLLBACK and no code path can leak it. It is taken as the FIRST
-- statement of the transaction that gathers, decides and writes, so the whole
-- read-decide-write is serial FOR THIS PERSON.
--
-- THE KEY IS 64 BITS DERIVED FROM (tenant_id, employee_id). Advisory locks live
-- in one cluster-wide space and are NOT scoped by RLS or by database role, so the
-- tenant MUST be in the key or two tenants could collide by employee id alone.
-- A hash collision serialises two unrelated people. It can never mix their data
-- -- every statement inside still carries its own tenant_id filter and runs under
-- RLS -- but the WAIT IS NOT SMALL, and calling it "a few milliseconds" was the
-- fifth absolute sentence this change had measured out from under it. The loser
-- waits for the WHOLE locked section: measured, holding a person's key from
-- outside for 3 s delayed their POST by 3.32 s, and 50 simultaneous taps by one
-- person put the worst request at 1.46 s (QR) / 1.91 s (NFC). The ceiling is
-- middleware.Timeout(30s); this repo sets no statement_timeout or lock_timeout.
--
-- DIFFERENT PEOPLE DO NOT WAIT ON EACH OTHER'S LOCK: distinct keys, no shared row
-- lock.
--
-- 🔴 THEY DO STILL PAY FOR IT, THOUGH, and an earlier version of this comment said
-- otherwise. A waiter HOLDS ITS POOL CONNECTION while waiting, so a flood aimed at
-- ONE key parks connections that are doing nothing: sampled pg_stat_activity showed
-- up to 15 of 16 pooled connections in wait_event='advisory', versus 0 for the same
-- row volume spread across separate keys. Clean A/B (flood 150, victim a SINGLE
-- shot at a fixed 200 ms offset, fresh session per round, 3 rounds): an uninvolved
-- third party's single tap took 1.60/1.05/1.14 s against one key and
-- 0.178/0.178/0.176 s against separate keys -- 6-9x worse. Ceilings: the ByAddress
-- budget (3000/10min) and middleware.Timeout(30s). No record is lost either way.
--
-- ⚠️ MEASURING THIS WRONG IS EASY: a one-key flood driven from a SINGLE session
-- mostly returns 429 from the BySession 300/10min limit without ever reaching the
-- lock (a 200-request flood finished in 40 ms, all rate limited), which reads as
-- "no difference". Use distinct sessions for the flood and one shot for the victim.
SELECT pg_advisory_xact_lock(hashtextextended((sqlc.arg(tenant_id)::uuid)::text || ':' || (sqlc.arg(employee_id)::uuid)::text, 0));

-- name: AnyRecordWrittenSinceThisTransactionBegan :one
-- DID A DIRECTED RECORD OF THIS PERSON'S COMMIT AFTER THIS TRANSACTION BEGAN? (M15-05; ADR 0032
-- §A.6 "Eşzamanlı yazım"). internal/domain/manual asks it right after taking the person's tap
-- lock (LockEmployeeForTap), and starts its transaction again when the answer is yes.
--
-- 🔴 WHY THE LOCK ALONE DOES NOT CLOSE THE WINDOW. created_at is DEFAULT now() -- the
-- TRANSACTION's start, not the INSERT's. A manager's correction whose transaction BEGAN before the
-- person's checkout tap but reached the lock after the tap had committed is serial with the tap
-- yet carries the EARLIER created_at: the tap's out then reads as preceded by a checkout written
-- BEFORE it, and the classification calls it an orphan (c) instead of the correction's surplus
-- (e) -- measured by the M15-05 review: `closes,orphan`. A row written since this transaction's
-- now() is exactly that case; a new transaction's now() is after the tap's commit.
--
-- `type IS NOT NULL`: only a directed record takes part in the classification, so a refusal or an
-- ignored tap written meanwhile is no reason to start again. Explicit tenant_id beside RLS (§4.5).
SELECT EXISTS (
    SELECT 1
    FROM transactions
    WHERE tenant_id = @tenant_id
      AND employee_id = sqlc.arg(employee_id)::uuid
      AND type IS NOT NULL
      AND created_at > now()
) AS written_since;

-- name: SecondsSinceLastRecordedTap :one
-- THE SERVER-CLOCK LEG OF THE DEBOUNCE (ADR 0006): when did this person's most
-- recent TAP get WRITTEN? Not "claim to have happened" -- written.
--
-- 🔴 WHY THIS IS A SEPARATE QUERY AND NOT A COLUMN OFF THE ROW BELOW. The row
-- below is chosen by ORDER BY occurred_at, which is a CLIENT-DECLARABLE column,
-- so a caller can decide WHICH row is treated as the predecessor: declare a time
-- under the person's existing newest row and every new row sorts beneath it, so
-- the predecessor never advances and both legs of the gap keep measuring one
-- untouched old record (measured: 20 posts, 20 counted rows, 0.31 s). Ordering by
-- created_at instead answers the question the debounce actually asks -- "does
-- this person have a tap RECORDED in the last N seconds" -- and no caller can
-- reorder it, because created_at is the database's own now().
--
-- channel IN ('nfc','qr','qr_live') IS THE MANUAL EXEMPTION, expressed where it cannot be
-- dodged. created_at on a manual row is when a MANAGER TYPED IT, which carries no
-- claim about where the employee was: counting it would debounce an employee's
-- genuine tap thirty seconds after a manager's backdated entry, and would break
-- bulk manual entry. channel is server-derived, so this predicate is not a lever
-- a caller can reach.
--
-- qr_live IS IN SINCE M16-21 (ADR 0045 §2.5, ADR 0006): a live QR tap is a tap, and
-- the debounce is its one brake (no counter). Left out, a live QR predecessor with a
-- backdated occurred_at would be invisible to THIS leg and the declared leg alone
-- would decide -- the ADR 0006 hole, reopened silently for one channel
-- (TestLiveQRDB_ABackdatedLiveQRPredecessorStillDebounces).
--
-- 🔴 IT RETURNS AN AGE, NOT A TIMESTAMP, AND THAT IS LOAD-BEARING. An earlier
-- version returned created_at and let Go subtract it from its own clock. That
-- mixes two clock domains, and under contention it INVERTS: the application
-- captures `now` before waiting on the lock, while created_at is a LATER
-- transaction's start time, so the subtraction goes NEGATIVE and the skew guard
-- discards the leg -- which is exactly how a serialised request still came back
-- `ok`. Measured: now=…46.400 against a predecessor created_at=…46.475, 75 ms in
-- the future. Computing the age HERE keeps both ends on the database clock, so
-- there is no skew to guard against and no dependence on separate hosts agreeing.
--
-- clock_timestamp(), NOT now(): now() is the TRANSACTION START time, which in a
-- request that waited on the lock predates the row it is measuring against.
--
-- 🔴 IT IS BOUNDED BY THE DEBOUNCE WINDOW, and this runs INSIDE the per-person
-- advisory lock, so its cost is paid while holding a pool connection. Without the
-- bound it sorted the person's ENTIRE lifetime history: section 4.6 writes a row
-- for every flood POST and section 4.3 makes those rows permanent, so the scanned
-- set only ever grows, fastest for the very person being flooded.
--
-- The caller discards anything at or beyond the window anyway (the guardrail
-- fires on `gap < window`), so bounding here changes no decision — it only stops
-- the sort from ordering rows nobody can use. MEASURED on one employee with
-- 20 002 rows: sort input 20 002 -> 43, execution 22.1 / 47.5 / 11.8 ms ->
-- 10.2 / 10.2 / 15.8 ms.
--
-- ⚠️ IT BOUNDS THE SORT, NOT THE SCAN, and that is the honest limit. The index is
-- (tenant_id, employee_id, occurred_at); created_at is not in it, so the Bitmap
-- Heap Scan still visits every row of the person's history and throws them away
-- (measured: "Rows Removed by Filter: 19959"). Making the scan itself bounded
-- needs an index on created_at, which is a migration and was NOT taken here.
--
-- pgx.ErrNoRows means "no tap recorded for this person INSIDE THE WINDOW", which
-- never debounces (the safe zero value, section 4.6) — the same answer the
-- unbounded query produced by returning an age too large to win the min.
SELECT EXTRACT(EPOCH FROM (clock_timestamp() - created_at))::float8 AS seconds_since
FROM transactions
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND channel IN ('nfc', 'qr', 'qr_live')
  AND created_at > clock_timestamp() - make_interval(secs => sqlc.arg(window_seconds)::float8)
ORDER BY created_at DESC
LIMIT 1;

-- name: GetLastTransactionForEmployee :one
-- Debounce basis (CLAUDE.md section 5, row 5): the person's single most recent
-- tap. Debounce is PER-PERSON, not per-tag, so a queue of different people can
-- tap the same wall plaque back to back. The domain compares this row's
-- occurred_at with the new tap's time against the 60s window.
SELECT id, tenant_id, employee_id, location_id, department_id, tag_uid, ctr,
       type, occurred_at, source_ip, ip_match, gps_lat, gps_lng, gps_match,
       sun_valid, trust, verdict, note, channel, entered_by, practice, queued,
       created_at, policy_version_id, matched_sid, policy_layer, policy_context,
       site_tenant_id, site_location_id, site_tag_uid, business_day_start,
       direction_source, shift_source, shift_start, shift_end, shift_overnight,
       shift_timezone, client
FROM transactions
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
ORDER BY occurred_at DESC
LIMIT 1;

-- name: InsertTransaction :one
-- THE TAP write path -- and it stopped being THE ONLY one on 2026-08-10.
--
-- 🔴 THIS COMMENT SAID "THE single write path" UNTIL M6-08 ADDED THE SECOND ONE.
-- InsertManualTransaction (below) is a manager typing a record for somebody with no
-- phone, and it is a DIFFERENT STATEMENT rather than a second caller of this one --
-- see its own header for why the narrowing is done in SQL. Both remain INSERTs and
-- there is still no UPDATE or DELETE of `transactions` anywhere in db/queries
-- (section 4.3), which is the property the old sentence was reaching for; what the
-- sentence actually claimed was a count, and the count changed.
--
-- WHAT IS STILL SINGULAR: this is the only statement the TAP path writes, and the
-- only one that may set tag_uid, ctr, sun_valid, source_ip, ip_match, gps_lat,
-- gps_lng, gps_match or the four policy-decision columns. A manager-entered record
-- names none of them, and its statement has no parameter for any of them.
--
-- id and created_at use DB defaults; every other column
-- is set by the tap engine, including practice and queued (no silent default is
-- relied on for those two -- the engine states them). tenant_id is provided
-- explicitly and WITH CHECK confirms it matches the context (section 4.5).
-- employee_id/location_id/department_id/tag_uid/ctr are nullable so a
-- context-less reject (stolen plaque, no session) is still recorded -- section
-- 4.6, a record is never lost.
--
-- The four POLICY-DECISION columns (M3-07) are also written here so the record
-- carries WHY it got its verdict: policy_version_id (the pinned append-only version,
-- NULL for a guardrail/default decision), matched_sid (the deciding sid --
-- MACHINE-FILTERABLE, "sys:..." | tenant sid | "default"), policy_layer
-- (guardrail|baseline|tenant) and policy_context (the section 4.7-safe input
-- snapshot). The caller passes them from policy.Decision; passing all four NULL is
-- valid too (the consistency CHECK permits the all-absent state, section 4.6).
--
-- THE THREE SITE COLUMNS (M11 API-1b, migration 00043, ADR 0027 §4): a tap on a PEER's
-- plaque (two tenants of one holding) is the employer's record -- tenant_id is the
-- session's -- with the plaque's tenant, venue and uid in site_tenant_id,
-- site_location_id and site_tag_uid, and location_id / tag_uid NULL (the local and the
-- site columns never share a row -- a CHECK). The caller passes the three NULL for
-- every other tap. What may stand there is not the caller's word: the composite keys
-- tie the venue and the plaque to the site tenant, the CHECKs hold the shape by channel,
-- and holding_site_gate refuses a site that is not a peer of the employer.
--
-- business_day_start (M15-02, migration 00064, ADR 0032 §A.5): the UTC start of the
-- business day a DIRECTED nfc/qr decision was made in, frozen on the row because the
-- cutoff that produced it may change later. NULL for an undirected decision (reject,
-- ignored), for the manual channel and for every row before M15; the caller forces
-- the NULL in code (insertParams, M15-04 -- until then it passes NULL for every
-- tap), and transactions_business_day_needs_a_direction is the second safety. A tap
-- on a PEER's plaque is the employer's row (above) and carries the employer's
-- business day like any other; InsertManualSiteTransaction, the manual site sibling,
-- has no such parameter.
--
-- direction_source (M15-09, migration 00065, ADR 0032 §B.4): who chose the direction
-- -- 'auto' (the engine's D was recorded) or 'employee' (the person asked for the
-- other one and it was recorded). NULL for an undirected decision, for the manual
-- channel (the direction is the manager's; there is no 'manager' value) and for every
-- row written before M15-11, whose insertParams writes it on every directed nfc/qr tap.
-- On a directed nfc/qr row NULL reads as "before M15, the engine's choice"; the one
-- place that says so is tap.RecordedDirectionSource. Two NOT VALID CHECKs (00065,
-- validated by 00066) are the second safety. Neither manual statement has the
-- parameter, and the column has no default, so their rows are NULL.
--
-- THE SHIFT SNAPSHOT (T152, migration 00095, ADR 0042): shift_source and the four
-- shift_* values are the shift this tap was judged against -- the department's when it
-- has one, otherwise the TAPPED venue's (section 5, Q17) -- frozen so that editing a
-- venue's hours later does not rewrite a past week's late count. 'none' = judged
-- against no shift. Written on a DIRECTED nfc/qr decision only (insertParams forces
-- NULL for the rest, by the business day's rule); NULL on every row before 00095 and
-- on manual rows, which the report measures against today's shift and says so.
-- 00095's NOT VALID CHECK transactions_shift_snapshot_shape is the second safety.
--
-- client (M16-04, migration 00109, ADR 0045 §2.4): which client wrote the tap --
-- 'browser' (the tap page, POST /api/checkin) or 'app' (the native app's /app/v1,
-- M16-07). SERVER-DERIVED from the endpoint that accepted the request (checkin.Request's
-- Client, set by the handler -- never a body field, header or user agent). NULL on every
-- row before 00109, on the manual channel (insertParams forces it: a manager's record is
-- not a tap) and on a row no client wrote (the API sandbox). The three manual statements
-- do not name the column and it has no default, so their rows are NULL. 00109's two
-- CHECKs (validated by 00110): the value set admits NULL and the two values and nothing
-- else, and a manual row carries no client -- there is no "a tap must carry a client"
-- CHECK, because it would refuse the previous binary's taps during the rollout and lose
-- them (section 4.6).
INSERT INTO transactions (
    tenant_id, employee_id, location_id, department_id, tag_uid, ctr, type,
    occurred_at, source_ip, ip_match, gps_lat, gps_lng, gps_match, sun_valid,
    trust, verdict, note, channel, entered_by, practice, queued,
    policy_version_id, matched_sid, policy_layer, policy_context,
    site_tenant_id, site_location_id, site_tag_uid, business_day_start,
    direction_source, shift_source, shift_start, shift_end, shift_overnight,
    shift_timezone, client
) VALUES (
    @tenant_id, @employee_id, @location_id, @department_id, @tag_uid, @ctr, @type,
    @occurred_at, @source_ip, @ip_match, @gps_lat, @gps_lng, @gps_match,
    @sun_valid, @trust, @verdict, @note, @channel, @entered_by, @practice, @queued,
    @policy_version_id, @matched_sid, @policy_layer, @policy_context,
    @site_tenant_id, @site_location_id, @site_tag_uid, @business_day_start,
    @direction_source, @shift_source, @shift_start, @shift_end, @shift_overnight,
    @shift_timezone, @client
)
RETURNING id, tenant_id, employee_id, location_id, department_id, tag_uid, ctr,
          type, occurred_at, source_ip, ip_match, gps_lat, gps_lng, gps_match,
          sun_valid, trust, verdict, note, channel, entered_by, practice, queued,
          created_at, policy_version_id, matched_sid, policy_layer, policy_context,
          site_tenant_id, site_location_id, site_tag_uid, business_day_start,
          direction_source, shift_source, shift_start, shift_end, shift_overnight,
          shift_timezone, client;

-- name: ExistingManualRecord :one
-- THE SAME MANUAL RECORD, ALREADY WRITTEN (backlog T258, user decision 2026-11-09). The panel
-- confirmation is not single-use (T12, ADR 0005), so a double press of "Record it" sends the same
-- confirmed entry twice; this is the read manual.Record makes UNDER THE PERSON'S TAP LOCK before it
-- writes, and a row here means the second press writes nothing. The key is the statement the
-- manager made: the person, the direction, the instant and the author. Venue and note are not in it
-- -- one person cannot check in twice at one instant, so a second row with another venue or another
-- note would still be the same statement twice. Only channel 'manual' rows: a tap at the same
-- instant is not the manager's own record. Served by transactions_tenant_employee_occurred_idx.
--
-- WHAT THE ROW SAYS, SO THE SCREEN CAN BE HONEST (user decision 2026-11-10). When the venue or the
-- note differs from what was just confirmed, nothing is written either, but the panel says so
-- instead of "already saved": the venue (this business's own, by name; a partner venue by id, named
-- from the person's partner list), the note, and whether the row answers a punch claim (its
-- decision names it, punch_claim_decisions_one_per_record) -- that row was not pressed by anybody.
SELECT t.id, t.occurred_at, t.location_id, t.site_location_id, t.note,
       l.name AS location_name,
       EXISTS (
         SELECT 1 FROM punch_claim_decisions d
         WHERE d.tenant_id = @tenant_id
           AND d.transaction_id = t.id
       ) AS answers_a_claim
FROM transactions t
LEFT JOIN locations l
  ON l.id = t.location_id
 AND l.tenant_id = @tenant_id
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id::uuid
  AND t.channel = 'manual'
  AND t.type = @type::text
  AND t.occurred_at = @occurred_at
  AND t.entered_by = @entered_by::uuid
ORDER BY t.created_at, t.id
LIMIT 1;

-- name: InsertManualTransaction :one
-- THE MANAGER'S OWN RECORD (M6-08). Somebody with no phone worked a shift, or an
-- entry was left open and nobody tapped out (Q18: the system produces NO checkout of
-- its own). A named administrator types it, and their id is on the row forever.
--
-- 🔴 WHY IT IS A SEPARATE STATEMENT AND NOT A SECOND CALLER OF InsertTransaction.
-- That one takes verdict, channel, type, practice, queued, sun_valid, tag_uid, ctr,
-- source_ip and the coordinates AS PARAMETERS, because the tap engine computes all of
-- them. This path computes none of them, and passing constants from Go would put the
-- narrowing in a Go file where the next edit can widen it silently. Here the narrowing
-- IS the statement:
--
--	verdict   'ok' or 'flag'    from one boolean; this path cannot produce reject or ignored
--	channel   literal 'manual'  and therefore cannot masquerade as a tap
--	practice  literal false     a manager's keystroke is nobody's training tap
--	queued    = the flag        queued is the APPROVAL queue (00005: flag -> true)
--	tag_uid / ctr / sun_valid / source_ip / ip_match /
--	gps_lat / gps_lng / gps_match / the four policy columns
--	                            NOT IN THE COLUMN LIST AT ALL -> NULL
--
-- 🔴 THE ABSENT COLUMNS ARE THE SECTION 4.7 WALL AND THE SECTION 5 ONE AT THE SAME
-- TIME. A column this statement cannot name is a column this path cannot fill: there
-- is no parameter a coordinate could arrive in, and no parameter that could claim a
-- chip was read. sun_valid stays NULL rather than false because 00005 keeps three
-- states and the third is the true one here -- "not evaluated for this channel".
-- Writing false would say "we checked the chip and it failed" about a check that
-- never applied, and internal/domain/checkin's insertParams already refuses to write
-- it for the same reason.
--
-- 🔴 verdict IS 'ok' OR 'flag' AND NOTHING ELSE, AND WHICH ONE IS A DECISION MADE ABOVE THIS STATEMENT
-- (M17-50, ADR 0052 Ç2; ADR 0037 §9 question 2 (a)). It used to be the literal 'ok', argued as "the
-- declaration IS the evidence, carried by entered_by" -- with the corollary that a flagged manual record
-- would sit in the queue forever because "the person who would approve it is the person who wrote it".
-- That corollary no longer holds: since M17-50 a manual flag is decided by SOMEBODY ELSE (four eyes,
-- 00134's manual_review_four_eyes), so a flag is no longer a dead end. The rule that chooses is one pure
-- function, internal/domain/manual.VerdictFor: 'ok' only when the writer is an active owner or an
-- active manager of the whole business ('all' mode), the record is not a linked manager's OWN, and the
-- writer did not ask to send it for review; otherwise 'flag'. Q18's cost ("the total stays short until
-- somebody approves it") is ACCEPTED for those writers (ADR 0037 §9 question 2 (a)) and is exactly the
-- Awaiting state the report already has (internal/domain/ledger's endpointState); for the approvers'
-- own ordinary records it does not arise, because those are still written 'ok'.
--
-- THE NARROWING STAYS IN THE STATEMENT: the only input is a boolean (@pending), and the CASE below can
-- produce 'ok' or 'flag' and nothing else -- never reject or ignored. queued follows the verdict, as the
-- tap engine writes it (queued = verdict is flag). The database belts the choice (00133's
-- transactions_manual_names_its_writer): an 'ok' needs an owner or an 'all' writer
-- (manual_record_ok_writer), a linked manager's own record is never 'ok' (manual_record_self_ok).
-- What makes the row honest is still, first of all, the CHANNEL, which every report separates.
--
-- 🔴 trust IS PASSED AND IT IS THE BASELINE (section 5: 20 + 50 IP + 30 GPS). It
-- measures EVIDENCE, not outcome (M4-06), so a record with neither place-proof scores
-- the baseline and says so on the docket beside an APPROVED stamp. The number comes
-- from internal/domain/tap.TrustBase; it is a parameter rather than a literal here so
-- section 5's formula has exactly one home.
--
-- 🔴 IT IS AN INSERT ... SELECT, THE SHAPE db/queries/reviews.sql USES, AND THE SELECT
-- DOES THREE THINGS AT ONCE:
--
--	scope        the row can only be built from an employee in THIS tenant, so a
--	             foreign or invented id produces 0 rows -> pgx.ErrNoRows -> a
--	             sentence, never a foreign write (section 4.5, belt; the composite
--	             FK (employee_id, tenant_id) is the braces)
--	placement    location_id and department_id are READ FROM THE EMPLOYEE ROW rather
--	             than posted. A manager cannot mis-file somebody into another venue
--	             by editing a form, and the composite FKs on both columns are
--	             satisfied by construction because the values came from a row that
--	             already satisfies them.
--	              ⚠️ COUNTED LIMIT: somebody covering a shift at ANOTHER venue is
--	                 recorded against their HOME venue, so the venue breakdown and
--	                 the lateness shift are their usual branch's. Section 5 wants the
--	                 TAPPED location -- and there is no tapped location here. The
--	                 employee row is the only server-derived answer; a posted one
--	                 would be the manager's guess with a foreign-key check on it.
--	atomicity    the read and the write are one statement, so the placement cannot
--	             change between them.
--
-- 🔴 ONE EXCEPTION TO "READ FROM THE EMPLOYEE ROW" (M11 API-1, K-14). An employee the
-- integration manages may have NO home venue (migration 00037), and a record of work
-- with no venue is a record no report can file. For THAT employee only, the venue is
-- the manager's choice (@location_id), resolved inside this tenant by the join below --
-- so a foreign or invented venue still produces 0 rows, never a foreign write, and the
-- composite FK (location_id, tenant_id) is still the braces. For everybody with a home
-- venue the posted value is NOT READ: the join's `e.location_id IS NULL` keeps it out,
-- so the "a manager cannot mis-file somebody" property above holds for them unchanged.
-- No venue at all (home NULL and none chosen, or one not this tenant's) is 0 rows;
-- internal/domain/manual tells that apart from an unknown employee by reading the
-- employee first, in the same transaction.
--
-- @tenant_id APPEARS TWICE ON PURPOSE, exactly as in InsertTransactionReview: once as
-- the column being written (which the RLS WITH CHECK re-verifies) and once as the
-- SELECT's own scope predicate.
--
-- 🔴 A DEACTIVATED EMPLOYEE IS NOT EXCLUDED, and that is deliberate rather than an
-- oversight. Section 5 row 4 refuses a deactivated person's TAP because their
-- proof-of-person is void; a manual record has no session for them at all -- the
-- proof-of-person is the ADMINISTRATOR. Somebody's last shift is often typed after
-- they leave, and refusing it would create an unpayable shift with no remedy, since
-- deactivation is one-way (docs/adr/0010) and `transactions` takes no UPDATE. The
-- screen says the person is deactivated before the button is pressed.
--
-- 🔴 type IS A PARAMETER AND IT IS THE ONLY ONE THAT SHAPES THE RECORD'S MEANING.
-- It is cast to text (not sqlc.narg), so Go cannot pass NULL; transactions_type_check
-- refuses anything but 'in'/'out'; and transactions_ok_has_direction refuses a NULL
-- one anyway on an 'ok' row. Three layers, none of them a Go `if`.
--
-- THE THREE OTHER PARAMETERS ARE CAST FOR THE SAME REASON, and it is a real
-- difference rather than decoration: trust, entered_by and employee_id are nullable
-- (entered_by) or foreign-keyed (employee_id) columns, so without the casts sqlc
-- would hand Go a *int16 and a *uuid.UUID -- i.e. it would make "no administrator on
-- this row" and "no trust score" EXPRESSIBLE from this path. They are not. `note` is
-- the one field that really is optional, and it is the only sqlc.narg here.
INSERT INTO transactions (
    tenant_id, employee_id, location_id, department_id, type, occurred_at,
    trust, verdict, note, channel, entered_by, practice, queued
)
SELECT @tenant_id, e.id, COALESCE(e.location_id, l.id), e.department_id, @type::text,
       @occurred_at, @trust::smallint, CASE WHEN @pending::boolean THEN 'flag' ELSE 'ok' END,
       sqlc.narg('note')::text, 'manual', @entered_by::uuid, false, @pending::boolean
FROM employees e
LEFT JOIN locations l
       ON l.tenant_id = @tenant_id
      AND l.id = sqlc.narg('location_id')::uuid
      AND e.location_id IS NULL
WHERE e.tenant_id = @tenant_id
  AND e.id = sqlc.arg('employee_id')::uuid
  AND (e.location_id IS NOT NULL OR l.id IS NOT NULL)
RETURNING id, occurred_at, created_at, type, verdict, channel, trust, practice, queued;

-- name: InsertManualSiteTransaction :one
-- THE MANAGER'S OWN RECORD AT A PEER'S VENUE (M11 API-1c, ADR 0027 §9 "Manuel kayıt"; K-1a: the
-- record is the EMPLOYER's). InsertManualTransaction's statement and its narrowing, with the
-- venue a PEER's -- and verdict still the LITERAL 'ok' (M17-50): a pending holding manual row is never
-- born, because its decision would reach the site's projection (00112's holding_feed, ADR 0052 Ç2 and
-- open topic 16 -> (a)); internal/domain/manual refuses a branch manager, a linked head-office
-- manager's own record and a "send for review" here, and 00133's trigger refuses them again.
-- site_tenant_id and site_location_id are set, location_id and tag_uid are NULL (K-30: a row naming a
-- site names no local venue and no plaque). Everything above that statement says about channel,
-- practice, the absent evidence columns, trust and the deactivated employee holds here word for word;
-- queued is the literal false that goes with the literal 'ok'.
--
-- 🔴 WHERE THE TWO SITE VALUES COME FROM. Not the form: the form posts a location id, and the
-- caller resolves it through holding_site_locations -- the closed list's reader of a PEER's venues
-- (K-33) -- and passes that row's site_tenant_id and location_id. Past this statement the
-- database decides again: holding_site_gate (00043) refuses a site that is not the employer's
-- peer right now (manual is STRICT -- ADR 0027 §6) and the composite key ties the venue to that
-- tenant. The site then sees the record as employer_manual (holding_feed), separate and out of
-- every total.
--
-- department_id IS THE EMPLOYEE'S (their department's shift, if any, is theirs wherever they work
-- -- CLAUDE.md §5); a department is not a venue, and K-30 does not touch it.
INSERT INTO transactions (
    tenant_id, employee_id, location_id, department_id, type, occurred_at,
    trust, verdict, note, channel, entered_by, practice, queued, site_tenant_id, site_location_id
)
SELECT @tenant_id, e.id, NULL, e.department_id, @type::text,
       @occurred_at, @trust::smallint, 'ok', sqlc.narg('note')::text, 'manual',
       @entered_by::uuid, false, false, @site_tenant_id::uuid, @site_location_id::uuid
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = sqlc.arg('employee_id')::uuid
RETURNING id, occurred_at, created_at, type, verdict, channel, trust, practice, queued;

-- name: InsertManualTransactionAtAnchor :one
-- THE MANAGER'S RECORD THAT ANSWERS AN EMPLOYEE'S CLAIM, FILED AT THE CLAIM'S ANCHOR'S VENUE (M15-16,
-- ADR 0032 §C.4: "mekân = çapanın mekânı"). InsertManualTransaction's statement and its narrowing --
-- verdict 'ok' or 'flag' from one boolean, channel 'manual', practice false, queued the flag, no evidence
-- column named, trust a parameter, entered_by required -- word for word, with ONE difference: location_id
-- is READ FROM THE ANCHOR ROW rather than from the employee row. A claim's approval passes @pending
-- false (its record is 'ok' -- ADR 0052 open topic 17 -> (a): only head office approves, and
-- internal/domain/manual refuses rather than write a pending approval).
--
-- 🔴 WHY THE ANCHOR AND NOT THE HOME VENUE. InsertManualTransaction files at the person's home venue
-- and calls that a COUNTED LIMIT: "there is no tapped location here". For a claim there IS one -- the
-- anchor, the record whose missing half is claimed, taken at a plaque on a wall -- and the approved
-- half belongs to the same shift at the same venue (§5: the TAPPED location, never the profile's).
-- The venue still comes from a row the database holds, never from a form: the SELECT reads the
-- anchor under its tenant AND its person (§4.5's belt; the composite FK (location_id, tenant_id) the
-- braces), so another tenant's or another person's anchor, or an anchor filed at no local venue (a
-- holding peer's -- internal/domain/manual files that one with InsertManualSiteTransaction -- or a
-- plaque on no wall), is ZERO ROWS, never a foreign write.
--
-- department_id IS THE EMPLOYEE'S, as on every manual row (InsertManualSiteTransaction's sentence: a
-- department is not a venue). created_at is not named: the database's clock (00068's decision trigger
-- holds the row to being written no earlier than the claim).
INSERT INTO transactions (
    tenant_id, employee_id, location_id, department_id, type, occurred_at,
    trust, verdict, note, channel, entered_by, practice, queued
)
SELECT @tenant_id, e.id, a.location_id, e.department_id, @type::text,
       @occurred_at, @trust::smallint, CASE WHEN @pending::boolean THEN 'flag' ELSE 'ok' END,
       sqlc.narg('note')::text, 'manual', @entered_by::uuid, false, @pending::boolean
FROM transactions a
JOIN employees e
  ON e.id = a.employee_id
 AND e.tenant_id = @tenant_id
WHERE a.tenant_id = @tenant_id
  AND a.id = sqlc.arg('anchor_id')::uuid
  AND a.employee_id = sqlc.arg('employee_id')::uuid
  AND a.location_id IS NOT NULL
RETURNING id, occurred_at, created_at, type, verdict, channel, trust, practice, queued;

-- name: InsertManualTransactionAtVenue :one
-- THE DAY MODAL'S MANUAL RECORD, FILED AT THE VENUE THE MANAGER CHOSE (M17-30 choice 3; PAGES §B.9).
-- InsertManualTransaction's statement and its narrowing -- verdict 'ok' or 'flag' from one boolean, channel
-- 'manual', practice false, queued the flag, no evidence column named, trust a parameter, entered_by required --
-- word for word, with ONE difference: location_id is the PARAMETER, for everybody, not the profile's.
--
-- 🔴 WHY A POSTED VENUE IS NOT "THE MANAGER'S GUESS" HERE. InsertManualTransaction keeps the profile venue so a
-- form cannot mis-file somebody; the modal's dialog is where a manager files the shift a person covered at another
-- branch, the record §5 wants at the TAPPED venue. The venue is still resolved by the database, never trusted: the
-- join reads it inside THIS tenant and ACTIVE (an unknown, a foreign or an archived venue is ZERO ROWS, never a
-- foreign write; the composite FK (location_id, tenant_id) is the braces), and internal/domain/manual holds a
-- branch manager to the venues in their scope before the statement runs (writerInScope; ErrVenue, the same answer
-- as a venue that does not exist).
--
-- department_id IS THE EMPLOYEE'S, the pair the tap path writes for a tap at another branch
-- (internal/domain/checkin: f.departmentID = emp.DepartmentID, whatever plaque was tapped): a department is not a
-- venue (InsertManualSiteTransaction's sentence), so the two paths never file one shift two ways.
INSERT INTO transactions (
    tenant_id, employee_id, location_id, department_id, type, occurred_at,
    trust, verdict, note, channel, entered_by, practice, queued
)
SELECT @tenant_id, e.id, l.id, e.department_id, @type::text,
       @occurred_at, @trust::smallint, CASE WHEN @pending::boolean THEN 'flag' ELSE 'ok' END,
       sqlc.narg('note')::text, 'manual', @entered_by::uuid, false, @pending::boolean
FROM employees e
JOIN locations l
  ON l.tenant_id = @tenant_id
 AND l.id = sqlc.arg('location_id')::uuid
 AND l.active
WHERE e.tenant_id = @tenant_id
  AND e.id = sqlc.arg('employee_id')::uuid
RETURNING id, occurred_at, created_at, type, verdict, channel, trust, practice, queued;

-- name: ListActiveVenuesAmong :many
-- THE DAY MODAL'S DIALOG OFFERS ONLY A VENUE IT CAN FILE AT (M17-30 choice 3, "aktif lokasyonlar"). The dialog's venue
-- list is the scope's units (ListShiftUnitsInView), which rightly lists an inactive venue -- Shifts and the grid's
-- pickers still show its history. InsertManualTransactionAtVenue files at an ACTIVE venue only, so an inactive one in
-- the list would be an option that always refuses (the dead-button trap). This read answers which of the listed ids
-- are this business's active venues; the handler drops the rest. Ids only: no name, no address, no evidence column.
SELECT id
FROM locations
WHERE tenant_id = @tenant_id
  AND active
  AND id = ANY(@ids::uuid[])
ORDER BY id;

-- name: ListPanelTransactions :many
-- The PANEL's read of the day (M6-03). One page of the immutable record, newest
-- first, filtered by the six things a manager asks about: a day, a location, a
-- department, a person, a verdict and a channel.
--
-- 🔴 IT IS A READ AND ONLY A READ. transactions is IMMUTABLE (section 4.3); the
-- correction flow is M6-08 and it writes a NEW ROW plus audit_log, never here.
-- Filters HIDE rows, they never remove them -- a page that shows nothing has still
-- asked the database (section 4.6).
--
-- 🔴 SECTION 4.7 -- WHAT THIS QUERY DELIBERATELY DOES NOT SELECT, and the absence is
-- the point rather than an oversight. The row on disk carries gps_lat, gps_lng and
-- source_ip; NONE of the three is in the column list. The screen shows the SIGNS
-- (ip_match, gps_match) because that is what section 5 rows 6-7 actually decided
-- on, and a coordinate that is never selected is a coordinate that cannot reach a
-- template, an HTML attribute, a log line or a CSV. policy_context is left out for
-- the same reason at one remove: it is section 4.7-safe by construction (a
-- DISTANCE, migration 0008) but it is a decision snapshot for replay, not screen
-- content, and selecting it would put every future key it gains on a rendered page.
--
-- 🔴 AND NEITHER ARE entered_by, location_id, department_id OR employee_id, which
-- an audit found this query selecting and NOTHING reading. That is not tidiness:
-- the paragraph above defends this screen on the ground that a column which is
-- never SELECTED cannot reach a template, and four columns carried for no reader
-- weaken exactly that argument -- entered_by identifies an ADMINISTRATOR, and the
-- three ids are the joins' INPUTS rather than the panel's output. The names below
-- are what the screen shows; the ids stay in the database. Whoever needs one for a
-- link (M6-04's review queue will) adds it back WITH its reader, in one edit.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit t.tenant_id predicate is
-- REQUIRED even though RLS is on, and every JOIN re-states tenant_id in its own ON
-- clause so a joined name can never come from a neighbouring tenant even if a
-- foreign id somehow reached the column. The tenant comes from the panel session
-- (httpx.AdminIdentity), never from the request.
--
-- THE JOINS ARE LEFT JOINS BECAUSE THE COLUMNS ARE NULLABLE, and migration 0005
-- explains why they have to be: a stolen plaque touched with no cookie writes a
-- reject with NO employee_id, and that is the record we most want to keep. An
-- INNER JOIN here would silently drop exactly those rows -- a section 4.6 breach
-- committed by a read.
--
-- KEYSET PAGINATION, NOT OFFSET. transactions is append-only and new rows sort to
-- the TOP of occurred_at DESC, so an OFFSET page 2 fetched after a fresh tap lands
-- would repeat a row page 1 already showed. The cursor is the (occurred_at, id)
-- pair of the last row rendered; the id breaks ties between taps sharing a
-- timestamp so no row can be skipped or shown twice. It is client-supplied and
-- that is safe: it can only move the reader within their OWN tenant's timeline,
-- because the tenant predicate above is not a parameter the client controls.
--
-- THE PERSON FILTER IS A NAME MATCH RATHER THAN AN ID (user decision, 2026-08-06),
-- and the reason is a measurement rather than a preference. The id form needed the
-- panel to render every employee of the tenant as an <option> so one could be
-- picked: measured on a real page, that list was 835 319 of the page's 867 233
-- bytes -- 96% -- and it grew with the payroll forever, on a page that is
-- Cache-Control: no-store and therefore re-sent on every view and every filter
-- change. Matching here instead makes the control a text box and the page ~31 KB,
-- whatever size the business is.
--
-- 🔴 IT MATCHES REGARDLESS OF STATUS, AND THAT IS §4.6 RATHER THAN AN OVERSIGHT.
-- The alternative shortlists (active only; anyone who tapped recently) were all
-- measured and REJECTED for exactly this: they make a person who has left
-- unfindable through the panel, and their records are the ones a manager most often
-- needs months later. There is no status predicate below and there must not be one.
--
-- 🔴 THE MATCH RUNS IN A MATERIALIZED CTE, AND THE NUMBER THAT FIRST JUSTIFIED IT
-- DID NOT REPRODUCE. This block is rewritten because an audit could not confirm it,
-- and re-measuring showed the original claim was an artefact.
--
-- WHAT WAS OBSERVED, AND IT WAS REAL. With the ILIKE as a filter over the LEFT
-- JOIN, EXPLAIN ANALYZE showed a NESTED LOOP re-scanning the tenant's employees
-- once per transaction row -- 318 loops, 107 319 rows removed by the join filter,
-- 343 443 buffer hits, 14.3 s for one page. That output is real; the CONCLUSION
-- drawn from it ("the join shape is 27x slower") was not.
--
-- WHY IT DID NOT REPRODUCE, MEASURED RATHER THAN GUESSED. The development database
-- had NEVER been analysed: pg_stat_user_tables showed last_analyze, last_autoanalyze
-- and last_autovacuum all NULL, with n_live_tup = 5 326 for a table holding 111 167
-- rows. The planner was choosing plans from statistics roughly twenty times too
-- small. After ANALYZE, on the same tenant and the same day, warm cache, 5 repeats:
--
--	JOIN filter (the original shape)   2.0 - 2.2 ms
--	CTE AS MATERIALIZED (this one)     7.6 - 10.0 ms
--	CTE AS NOT MATERIALIZED            7.7 - 17.7 ms
--
-- So on correct statistics the shape this replaced is about FOUR TIMES FASTER, and
-- MATERIALIZED versus NOT MATERIALIZED is indistinguishable. The "27x" and "95x"
-- figures are withdrawn.
--
-- 🔴 SO WHY KEEP IT. Not for speed -- it costs roughly 6-8 ms per filtered request
-- on this data, and the gap widens with how many names the pattern matches
-- (~6 ms for a selective one, ~37 ms for one matching many; and for a pattern
-- matching NOTHING the CTE is the FASTER of the two) -- but because the two shapes fail differently. The CTE's cost is
-- BOUNDED: employees is scanned once (verified, loops=1) and the outer query probes
-- a small id set, so the worst case is O(employees) + O(rows in the day). The join
-- filter's cost is PLANNER-DEPENDENT, and this repository has one measured instance
-- of that planner choosing O(rows in the day x employees) and taking 14 s -- on a
-- surface whose budget is 300 requests per session, sharing a connection pool with
-- the tap path. Paying 6-8 ms to remove a tail that was observed once is the trade;
-- it is written down so somebody who disagrees can reverse it knowingly.
--
-- ⚠️ LIMIT: NOTHING TESTS THE KEYWORD. Removing MATERIALIZED leaves the whole suite
-- green, because with current statistics the planner produces loops=1 either way --
-- so its absence is invisible to any behavioural test, and a test that grepped for
-- the word would be a change detector rather than a net. The guarantee here is an
-- argument about worst cases, not an asserted invariant.
--
-- ⚠️ LIMIT -- UNICODE CASE FOLDING, AND IT MATTERS FOR BOTH OUR MARKETS. ILIKE
-- folds case with the database collation, which is not the same as language-aware
-- folding. Measured against real rows:
--
--	'haddiem'  finds "Haddiem Zammit" (h-bar)          works
--	'ZAMMIT' / 'zammit' both find "Zammit" (z-dot)     works
--	'istanbul' finds "Istanbul Isik" (dotted I)        works
--	'ISIK'     does NOT find "Isik"                    FAILS  (lower('I') is 'i',
--	                                                   never dotless 'i')
--	NFC "Cafe" does NOT find an NFD-stored "Cafe"      FAILS  (Postgres does not
--	                                                   normalise; the accent is a
--	                                                   separate code point)
--
-- Malta and Turkey are the two markets, so the Turkish dotless-i case is a real
-- one rather than a curiosity. NO SECURITY CONSEQUENCE and no §4.6 consequence:
-- a name that fails to match narrows to nothing, and the UNFILTERED day still
-- lists every record -- so nothing becomes unreachable, it just is not found by
-- that spelling. Fixing it properly means a normalising/ICU collation or a
-- generated normalised column, i.e. a migration.
--
-- NO INDEX IS ADDED. A leading-wildcard ILIKE cannot use a btree, so going faster
-- means pg_trgm plus a GIN index -- an extension and a migration, which is not this
-- task's to write. The CTE's employee scan measured on its own is 6.5-8.6 ms for
-- 7 769 employees (EXPLAIN ANALYZE, warm cache, 3 repeats, after ANALYZE; an
-- independent audit measured 9.8-11.2 ms on the same shape). That does not justify
-- an extension plus a migration.
--
-- ⚠️ EVERY NUMBER IN THIS BLOCK CARRIES ITS CONDITIONS because the ones that did
-- not were withdrawn: they were taken on a database that had never been ANALYZEd,
-- and the planner was choosing from statistics ~20x too small.
--
-- Uses transactions_tenant_occurred_idx (tenant_id, occurred_at DESC), which
-- migration 0005 created for exactly this shape.
WITH matched_employees AS MATERIALIZED (
    -- Empty, cheaply, when no name was typed: the guard below is a one-time filter
    -- the planner evaluates before touching the table.
    SELECT e2.id
    FROM employees e2
    WHERE e2.tenant_id = @tenant_id
      AND sqlc.narg('employee_name')::text IS NOT NULL
      AND e2.full_name ILIKE '%' || sqlc.narg('employee_name')::text || '%'
)
-- 🔴 M6-04 ADDED rv.outcome, AND IT IS THE CARD'S "the list reads the latest
-- decision through a JOIN". The verdict column keeps saying what the ENGINE decided
-- and can never say anything else (section 4.3); whether a HUMAN has since approved
-- or rejected that flag lives in transaction_reviews and is read here. The two are
-- rendered as two different things -- the stamp is the engine's, the tally is the
-- manager's -- so a decided record neither hides its flag nor pretends to still be
-- waiting.
--
-- ONE ROW AT MOST, so the LEFT JOIN cannot multiply the page: transaction_reviews
-- has UNIQUE (transaction_id) (00005, "a record is decided ONCE"). This is the only
-- join in the query whose absence of a cardinality guarantee would silently change
-- how many dockets a page holds, which is why the guarantee is named.
--
-- COST, MEASURED 2026-08-07 (M6-04, commit 2e7ec64). The SETUP is dated because the
-- three timings below mean nothing without it, and because 1 628 is a property of the
-- corpus rather than a fact about any deployment: EXPLAIN ANALYZE against the SEED
-- tenant, on a day that held 1 628 records AS SEEDED THEN, warm cache, after ANALYZE,
-- 3 repeats each after a warm-up run. Re-seeding moves that figure and nothing here
-- re-measures it, so read it as "the size of the day these numbers were taken on",
-- not as a live count:
--
--	without the review join   0.745 / 0.622 / 0.463 ms
--	with it                   6.084 / 0.632 / 0.611 ms
--
-- The 6.084 ms is the first run of the changed shape and is a PLAN/CACHE artefact
-- rather than the join's price -- the two settle indistinguishably, which is what
-- an equality probe against a UNIQUE index costs on a 26-row page. The outlier is
-- printed rather than dropped because a range that excludes its own first
-- measurement is the kind this repository has had to withdraw before.
-- 🔴 policy_layer IS SELECTED SO A NOTE CAN NAME THE RULE BEHIND IT (M8-04 FAZ B3).
-- A note is one of OUR sentences on all three layers this column can hold: it is a
-- CHECK-constrained enum of guardrail, baseline and tenant (migration 0008), the
-- first two are this binary's and the third is a scoped copy of a shipped statement,
-- prose included (tenant.copyOfShipped) -- but
-- the DOCUMENT that decided may be the customer's own, and until this column
-- travelled with the note nothing on the panel said so. A manager reading
-- "verified via GPS only" on a flagged record has a different next step depending
-- on whether the rule that produced it is one they can change.
--
-- ⚠️ AN EARLIER SPELLING OF THIS PARAGRAPH SAID THE CUSTOMER WRITES THE PROSE
-- ("its author-written `reason` becomes this note verbatim") and the audit after it
-- measured that to be false: there is no production path by which a customer
-- supplies a statement's words. Recorded rather than quietly replaced, because the
-- claim becomes true the day M9-07's raw-JSON editor lands (Q22 defers it), and
-- because the tests that would catch that day are named on
-- ledger.Record.NoteIsTenants.
--
-- IT IS SECTION 4.7-SAFE, which is why it may join the list the paragraph above
-- guards: policy_layer is a CHECK-constrained three-word enum
-- (guardrail|baseline|tenant, migration 0008). It carries no coordinate, no
-- address and no free text -- unlike policy_context, which stays unselected for
-- the reason given above.
-- 🔴 M11 API-1c: site_location_id AND site_tag_uid NAME THE VENUE AND THE PLAQUE OF A ROW
-- TAKEN AT A PEER'S VENUE (ADR 0027 §4, §9 -- one of the employer's nine readers). Such a row's
-- location_id and tag_uid are NULL (K-30), so the join below finds no name for it; the reader
-- names it from holding_site_locations (internal/domain/ledger's siteVenues), the one way into
-- the peer's venue list. Ids only -- no evidence column is added (K-39). matched_sid is read for
-- the same rows: it names the rule whose sentence (note) describes the peer's evidence, which the
-- reader replaces for such a row (internal/domain/ledger's evidenceSids); it is not rendered.
SELECT t.id, t.occurred_at, t.type, t.trust, t.verdict, t.channel, t.practice,
       t.queued, t.tag_uid, t.ctr, t.ip_match, t.gps_match, t.note, t.policy_layer,
       l.name AS location_name,
       d.name AS department_name,
       e.full_name AS employee_name,
       rv.outcome AS review_outcome,
       rv.note AS review_note,
       t.site_location_id, t.site_tag_uid, t.matched_sid
FROM transactions t
LEFT JOIN locations   l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
LEFT JOIN employees   e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
WHERE t.tenant_id = @tenant_id
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @to_at
  AND (sqlc.narg('location_id')::uuid IS NULL
       OR t.location_id = sqlc.narg('location_id')::uuid)
  AND (sqlc.narg('department_id')::uuid IS NULL
       OR t.department_id = sqlc.narg('department_id')::uuid)
  AND (sqlc.narg('employee_name')::text IS NULL
       OR t.employee_id IN (SELECT id FROM matched_employees))
  AND (sqlc.narg('verdict')::text IS NULL
       OR t.verdict = sqlc.narg('verdict')::text)
  AND (sqlc.narg('channel')::text IS NULL
       OR t.channel = sqlc.narg('channel')::text)
  -- 🔴 THE SCOPE (M17-04, ADR 0052 Ç1): a branch manager reads the punches taken at a venue of the request's view
  -- by a person whose home venue is in it too (the punch writes' one rule, on the current home venue) -- inside
  -- the statement, before any LIMIT. A holding peer venue's row (location_id NULL) is head office's alone.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
  AND (sqlc.narg('cursor_at')::timestamptz IS NULL
       OR (t.occurred_at, t.id) < (sqlc.narg('cursor_at')::timestamptz,
                                   sqlc.narg('cursor_id')::uuid))
ORDER BY t.occurred_at DESC, t.id DESC
LIMIT sqlc.arg('page_size')::int;

-- name: CountPanelTransactionsByVerdict :one
-- The day's records counted by verdict (M12-16, D3): the ledger's summary line ("10 records · 6
-- approved · … · 1 manual entry") and the counts on its verdict chips.
--
-- 🔴 THE SAME ROWS ListPanelTransactions LISTS, MINUS TWO PREDICATES, AND THE TWO ARE THE POINT.
-- Tenant, day window, venue, department, the name CTE and the channel are copied predicate for
-- predicate; the VERDICT filter is left out because the chips ARE the verdict choice (each chip's
-- count must hold whichever chip is pressed), and the CURSOR because a count is of the day, not of
-- a page. So `records` equals the rows the list shows across every page with no verdict chosen,
-- and each verdict's figure equals the list with that verdict chosen -- pinned by
-- TestTally_CountsWhatTheListShows. Change a predicate in one statement and not the other and
-- that test goes red.
--
-- THE NAME CTE IS ListPanelTransactions' OWN, status-agnostic for its reason (§4.6): a person who
-- has left is found, and their records are counted.
--
-- NO JOIN: the list's joins only NAME a row (LEFT JOINs, and transaction_reviews is UNIQUE per
-- record), so none of them changes which rows exist or how many. `verdict` is the ENGINE's (§4.3);
-- a manager's later decision is not folded into it here either.
--
-- ⚠️ IT READS `verdict`, AND A PARTNER-VENUE ROW'S VERDICT IS COUNTED: the residue ADR 0027 §13
-- item 5 names (the employer sees the outcome of its own staff's taps at a partner venue, never the
-- evidence behind it). internal/db's evidence inventory files it so.
--
-- Bounds are bare parameters; the optional filters are sqlc.narg, null meaning "do not narrow",
-- exactly as in ListPanelTransactions.
--
-- TENANT SCOPE (§4.5): explicit predicate on the row and in the CTE, beside RLS; the tenant is the
-- panel session's. It runs in the SAME WithTenant as the page it summarises (ledger.Screen), in
-- its own savepoint.
--
-- EXPLAIN (ANALYZE, BUFFERS), 2026-10-20, seed tenant after `make seed` and one simulated day,
-- today's window, no filter: Bitmap Index Scan on transactions_tenant_occurred_idx -> Bitmap Heap
-- Scan (21 rows) -> Aggregate, the CTE never executed; shared hit=5, 0.31 ms.
WITH matched_employees AS MATERIALIZED (
    SELECT e2.id
    FROM employees e2
    WHERE e2.tenant_id = @tenant_id
      AND sqlc.narg('employee_name')::text IS NOT NULL
      AND e2.full_name ILIKE '%' || sqlc.narg('employee_name')::text || '%'
)
SELECT count(*)                                         AS records,
       count(*) FILTER (WHERE t.verdict = 'ok')         AS approved,
       count(*) FILTER (WHERE t.verdict = 'flag')       AS flagged,
       count(*) FILTER (WHERE t.verdict = 'reject')     AS rejected,
       count(*) FILTER (WHERE t.verdict = 'ignored')    AS ignored,
       count(*) FILTER (WHERE t.channel = 'manual')     AS manual
FROM transactions t
WHERE t.tenant_id = @tenant_id
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @to_at
  AND (sqlc.narg('location_id')::uuid IS NULL
       OR t.location_id = sqlc.narg('location_id')::uuid)
  AND (sqlc.narg('department_id')::uuid IS NULL
       OR t.department_id = sqlc.narg('department_id')::uuid)
  AND (sqlc.narg('employee_name')::text IS NULL
       OR t.employee_id IN (SELECT id FROM matched_employees))
  AND (sqlc.narg('channel')::text IS NULL
       OR t.channel = sqlc.narg('channel')::text)
  -- The scope (M17-04): ListPanelTransactions' predicate -- the counts and the list are one set.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))));

-- name: ListWorkedShiftEvents :many
-- The REPORTS section's read (M6-07 phase A): the raw material worked hours are
-- computed from. One row per DIRECTION-CARRYING record, ordered so that one pass
-- over the result reconstructs each person's in/out chain.
--
-- 🔴 IT IS A READ AND ONLY A READ. transactions is IMMUTABLE (section 4.3). This
-- query totals nothing and stores nothing: there is no minutes_late column and no
-- hours column, and there must not be one — a stored total would be a second
-- representation of a sum the record already determines, and correcting it would
-- mean an UPDATE. The arithmetic lives in internal/domain/ledger and is recomputed
-- on every view.
--
-- 🔴 SECTION 4.7 -- WHAT THIS QUERY DELIBERATELY DOES NOT SELECT. gps_lat, gps_lng
-- and source_ip are on the row and NONE of them is in the column list, for the same
-- reason ListPanelTransactions gives: a coordinate that is never selected cannot
-- reach a template, an HTML attribute, a log line or a CSV, and phase B of this task
-- writes a CSV. policy_context is left out too — it is section 4.7-safe by
-- construction (a DISTANCE, migration 0008) but it is a replay snapshot rather than
-- report content, and selecting it would put every future key it gains into an
-- export. entered_by is left out because it names an ADMINISTRATOR and a report about
-- EMPLOYEES has no reader for one; `channel = 'manual'` is what marks a
-- manager-entered row, which is the pairing section 5 itself uses.
--
-- 🔴 AND NOTHING IS SELECTED THAT HAS NO READER. t.id orders the result and is NOT
-- in the column list; the department's NAME is not selected either, only its shift,
-- because what the report says about a department is which shift it imposed. An audit
-- found ListPanelTransactions carrying four columns nothing read, and the objection
-- was not tidiness: the paragraph above defends this screen on the ground that an
-- unselected column cannot reach an export, and columns carried for no reader are
-- what weaken it.
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit t.tenant_id predicate is
-- REQUIRED even though RLS is on, and every JOIN re-states tenant_id in its own ON
-- clause so a joined name or shift can never come from a neighbouring tenant. The
-- tenant comes from the panel session (httpx.AdminIdentity), never from the request.
--
-- WHY THE JOINS ARE LEFT JOINS: migration 0005 makes employee_id, location_id and
-- department_id nullable so a context-less record is still written (section 4.6). An
-- INNER JOIN would silently drop exactly those rows, which is a section 4.6 breach
-- committed by a read. A direction-carrying row with no employee cannot join anybody's
-- chain, so the caller counts it separately rather than dropping it silently -- and
-- today there are none. The number is the QUERY rather than a figure, because a figure
-- here goes stale on every `make test` run:
--
--      SELECT count(*) FROM transactions WHERE type IS NOT NULL AND employee_id IS NULL;
--
-- It answered 0 on 2026-08-10, over a table holding 301 819 rows. So this is a guard
-- rather than a workaround -- and a guard whose zero is worth re-checking rather than
-- inheriting.
--
-- `NOT t.practice` IS THE SAME EXCLUSION GetLastOpenTransaction CARRIES, and the
-- M6-07 card requires this query to carry it too. A practice row is a type='in' that
-- is never followed by an 'out' (ADR 0008), so leaving it in would put every new
-- starter's training tap into the manager's "needs action" queue on their first day,
-- and would open a chain that no checkout ever closes. Practice records are counted
-- separately by CountPracticeTaps below, so nothing is hidden -- they are excluded
-- from the ARITHMETIC and shown as their own tally.
--
-- `t.type IS NOT NULL` is what excludes reject and ignored without naming them, and
-- since 00014 the schema holds that: transactions_refusal_has_no_direction refuses a
-- reject or an ignored row with a direction. (00005 constrained the other direction
-- only, transactions_ok_has_direction, and this line once wrongly claimed otherwise.)
-- Behind it, internal/domain/tap: Decide assigns a direction ONLY inside its
-- `if dec.Verdict == VerdictOK || dec.Verdict == VerdictFlag` gate (decide.go).
--
-- 00014's Down reopens the shape, so internal/domain/ledger's endpointState still treats
-- an unrecognised verdict as NOT payable rather than trusting that it can never arrive.
--
-- THE WINDOW HAS TWO EDGES AND THEY MEAN DIFFERENT THINGS. from_at/until_at bound what
-- is READ; the reporting period the caller attributes hours to ends earlier. The tail
-- between them is how far past the period a closing tap is looked for, so that a shift
-- starting at 18:00 on the last night of the period and ending at 02:00 is a closed
-- interval rather than an anomaly. internal/domain/ledger says how long the tail is
-- and why it is the engine's own tap.StaleOpenIn.
--
-- ORDERED BY (employee_id, occurred_at, id) so ONE forward pass rebuilds every
-- person's chain: rows arrive grouped by person and in the order the taps happened.
-- The id breaks ties between two taps sharing a timestamp, so the pass is
-- deterministic. NULL employee_id sorts last (Postgres default for ASC), which keeps
-- the unattributable rows out of everybody else's chain.
--
-- THE LIMIT IS A BOUND ON THE REQUEST, NOT A PAGE. There is no cursor here: a total is
-- not something one can page through, and half a chain is a wrong total rather than a
-- partial one. The caller asks for one row more than it can use and says so on the
-- screen if that row arrives, because a silently truncated total is exactly the "state
-- something you have not measured" failure section 4.6 exists to prevent.
--
-- 🔴 THIS BLOCK NAMES NO INDEX, AND THAT IS THE CONCLUSION RATHER THAN AN OMISSION.
-- Three successive versions of it asserted which index the planner picks, and all
-- three were disproved -- twice by a re-measurement on a LATER day, and once by an
-- independent reviewer measuring on the SAME day and getting a different answer again.
-- The development database grows on every `make test` run, so its statistics move, and
-- the planner chooses between the tenant-scoped indexes accordingly. "It depends on
-- the statistics" is the honest answer, and writing a name here has only ever produced
-- a fourth wrong one.
--
-- ⚠️ SO WHAT IS RECORDED IS THE SHAPE AND THE COST, ANCHORED TO A DATE AND CARRYING ITS
-- CONDITIONS. It is one observation, not a property of the query. Re-run it before
-- believing it.
--
-- MEASURED 2026-08-10 (EXPLAIN ANALYZE, BUFFERS; warm cache; `ANALYZE transactions` run
-- first; seed tenant 10000000-...-0001, whose whole history is nine days long -- 34 061
-- rows in total, of which 24 750 carry a direction and 14 177 carry a direction and are
-- not practice). Each panel request runs THREE statements: GetTenantClock, this one and
-- CountPracticeTaps.
--
--      the week reading 12 087 rows   112.0 / 95.2 / 97.0 / 91.1 ms
--          -> a tenant-scoped bitmap index scan, then a filter that discards the rest
--             of the tenant's history: Rows Removed by Filter 17 323,
--             Heap Blocks exact=5 059
--      a week reading 0 rows          17.5 / 16.7 / 16.6 ms
--
-- ⚠️ AN INDEPENDENT RUN THE SAME DAY SAW THE OTHER INDEX and correspondingly different
-- counters (34 303 scanned, 22 109 removed). Both are the same plan SHAPE -- scan the
-- tenant, filter the week -- which is why the shape is what is written down.
--
-- ⚠️ AND A DERIVED CLAIM WENT WITH AN OLDER VERSION: it said one week was "~90% of what
-- the tenant has". Measured, it is 12 087 of 34 061 -- about 35%. The number was a
-- mislabel (a total row count quoted as a direction-carrying non-practice count) and
-- the ratio built on it inherited the error. The first run is printed rather than
-- dropped, because a range that excludes its own first measurement is the kind this
-- repository has had to withdraw before.
--
-- NO INDEX IS ADDED HERE -- that would be a migration, and nothing measured asks for
-- one: the busy figure is a development-database shape (a tenant whose entire history
-- is one week wide), and a business with a year of records behind a one-week window is
-- the selective case.
-- 🔴 M11 API-1c: site_location_id NAMES THE VENUE OF A ROW
-- TAKEN AT A PEER'S VENUE (ADR 0027 §4, §9 -- one of the employer's nine readers). Such a row's
-- location_id is NULL (K-30), so the join below finds no name for it; the reader
-- names it -- and finds its SHIFT -- from holding_site_locations (internal/domain/ledger's siteVenues), the one way into
-- the peer's venue list. Ids only -- no evidence column is added (K-39).
--
-- A SECOND CALLER: THE PASS'S HOURLY TAPE (M12-14, internal/domain/ledger/tape.go), over
-- [local midnight - tap.StaleOpenIn, now) with row_limit = TapeEventCap + 1. It reads the
-- direction chain and the venue only -- not the verdict, not the review, not the shifts -- so the
-- statement's evidence-inventory entry (`residue`, internal/db) is unchanged by it. EXPLAIN
-- (ANALYZE, BUFFERS) of that window, 2026-10-20, seed tenant after `make seed` and one simulated
-- day (22 rows in the table): Bitmap Index Scan on transactions_tenant_occurred_idx -> Bitmap Heap
-- Scan (Rows Removed by Filter 3) -> the four left joins -> Sort -> Limit; 19 rows, shared hit=19,
-- 1.06 ms -- one observation on a tiny table, for the reason the block above gives.
--
-- 🔴 M15-05: created_at AND business_day_start ARE READ BY THE CHECKOUT CLASSIFICATION (ADR 0032
-- §A.6), in both callers. business_day_start is the out's frozen business day (S; NULL before M15
-- and on manual rows), created_at is the database's own write instant -- the classification's W
-- ("the record before this checkout was written AFTER it": a manager's correction). Both are
-- columns of the record itself, no evidence (K-39), and neither is printed: the arithmetic reads
-- them and drops them. created_at is the SERVER's (DEFAULT now(); no statement writes it --
-- internal/domain/ledger's source test pins that), which is why W reads it and never occurred_at,
-- the client's claim. EXPLAIN (ANALYZE, BUFFERS), 2026-10-21, the M15 development database, seed
-- tenant 10000000-...-0001, the week from Monday 2026-10-19 plus the tail (262 rows returned),
-- three runs each: the same plan before and after the two columns, shared hit 162 both, the row
-- width estimate 149 -> 165 bytes.
--
-- 🔴 T152 (00095, ADR 0042): t.shift_* IS THE SHIFT THE TAP WAS JUDGED AGAINST, frozen on the
-- row. The report measures lateness against it when shift_source is set; the joined l.shift_* /
-- d.shift_* (and the peer venue's, from holding_site_locations) are TODAY's shift and are read
-- only for a row without a snapshot -- every row before 00095 and every manual row -- which the
-- report counts and names on the screen. Still no minutes_late: the snapshot is an input the
-- record carries, not a total, and the one lateness function (tap.MinutesLate) computes from it.
--
-- M17-37 (the plan after M17-29's void anti-join, named M17-32's cost): EXPLAIN (ANALYZE, BUFFERS) of the GENERIC
-- plan -- PREPARE with bare parameters, plan_cache_mode = force_generic_plan (the API-8 method) -- 2026-12-22, after
-- ANALYZE, on M17-33's throwaway test database (the seed's reading follows), its
-- largest business: 24 000 directed rows over ten days, a week window returning 12 000, scope all, row_limit 20 001;
-- transaction_voids held 68 rows in all. Two runs: an Index Scan on transactions_tenant_employee_directed_idx (it
-- yields the ORDER BY, no Sort), the four left joins each reading the business's rows ONCE under a Materialize (a
-- tenant-index scan, the id as a Join Filter per row), and a Nested Loop Anti Join whose inner side is a Seq Scan on
-- transaction_voids, also once under a Materialize (loops=1); 21.3 / 21.0 ms (re-read 2026-12-22: 24.8 ms). One observation on a small voids
-- table: with many voids the planner's inner side is expected to move to transaction_voids_one_per_record
-- (tenant_id, transaction_id) -- not measured here.
-- THE SEED (re-read 2026-12-22, M17-37 gate 4): once scripts/seed.sh's second step (seedkeys) had run -- the earlier
-- 500 was a database loaded from seed.sql alone. Same method, GENERIC and CUSTOM (force_custom_plan), as tappa_app
-- under the tenant's context, after ANALYZE: 106 KF rows, the week window returning 78, no voids. The seed does NOT
-- read transactions_tenant_employee_directed_idx: generic is an Index Scan on transactions_tenant_occurred_idx,
-- employees hashed once (a Hash Right Join), the other three joins and the voids anti-join probed per row (loops=78)
-- and a quicksort of the 78 rows; shared hit 193,
-- 1.23 / 1.24 / 1.20 ms. Custom: a Seq Scan, hash joins, the voids side once under a Materialize; shared hit 18,
-- 0.51 / 0.55 / 0.51 ms. The ordered index is the throwaway's 24 000-row choice; at the seed's size the planner
-- sorts instead, and the times say nothing about scale.
SELECT t.employee_id, t.occurred_at, t.type, t.verdict, t.channel, t.location_id,
       t.site_location_id,
       t.created_at, t.business_day_start,
       t.shift_source, t.shift_start, t.shift_end, t.shift_overnight, t.shift_timezone,
       rv.outcome AS review_outcome,
       e.full_name AS employee_name,
       l.name AS location_name,
       l.shift_start AS location_shift_start,
       l.shift_end   AS location_shift_end,
       l.overnight   AS location_overnight,
       d.shift_start AS department_shift_start,
       d.shift_end   AS department_shift_end,
       d.overnight   AS department_overnight
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
LEFT JOIN employees   e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
LEFT JOIN locations   l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
WHERE t.tenant_id = @tenant_id
  AND t.type IS NOT NULL
  AND NOT t.practice
  -- M17-29/M17-32 choice 4: a voided record is in no chain -- the parity path's definition, so a business going
  -- back from parity to the chain does not get a voided punch's hours back (M17-37).
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @until_at
  -- 🔴 THE SCOPE (M17-04, ADR 0052 Ç1): a branch manager reads the punches taken at a venue of the request's view
  -- by a person whose home venue is in it too (the punch writes' one rule, on the current home venue) -- inside
  -- the statement, before any LIMIT. A holding peer venue's row (location_id NULL) is head office's alone.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
ORDER BY t.employee_id, t.occurred_at, t.id
LIMIT sqlc.arg('row_limit')::int;

-- name: ListTimesheetShiftEvents :many
-- GET /v1/timesheets' read (M11 API-14, ADR 0046): ListWorkedShiftEvents for ONE PAGE OF EMPLOYEES.
--
-- 🔴 THE COLUMN LIST IS ListWorkedShiftEvents' OWN, COLUMN FOR COLUMN, AND THAT IS THE GUARANTEE
-- THAT THERE IS ONE ARITHMETIC. internal/domain/ledger converts each row of this statement to a
-- store.ListWorkedShiftEventsRow (a Go type conversion, which compiles only while the two generated
-- row types have the same fields in the same order with the same types) and hands it to the same
-- events() and accumulate() the panel's report runs. A column added to one statement and not the
-- other is a build failure, not a drift. Everything ListWorkedShiftEvents' block says about what is
-- NOT selected (no gps_lat, gps_lng, source_ip, policy_context, entered_by -- section 4.7), about the
-- LEFT JOINs (section 4.6), about NOT t.practice and t.type IS NOT NULL, and about the window's two
-- edges holds here unchanged.
--
-- WHAT IS DIFFERENT IS THE PAGE. `page` picks at most page_size employees, in id order after the
-- cursor (NULL: the first page), among those with a direction-carrying, non-practice record IN THE
-- PERIOD [from_at, to_at) -- the population the report lists. The main read then takes those
-- employees' rows over the report's own window [from_at, until_at), the tail included, ordered so one
-- pass rebuilds each chain. A person's chain is per person (accumulate resets at every new employee),
-- so a page of people gives each of them exactly the figures the whole-tenant read gives them.
--
-- THE LIMIT IS STILL A BOUND ON THE REQUEST (row_limit = ReportEventCap + 1). The caller drops the
-- last employee of a read that hit it -- half a chain is a wrong total -- and the next page starts at
-- that employee (ledger.Timesheet).
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit tenant_id predicate in the page AND in the
-- read, RLS beside both, every JOIN re-stating tenant_id. The tenant is the API key's, never a
-- request parameter.
WITH page AS (
    SELECT DISTINCT p.employee_id
    FROM transactions p
    WHERE p.tenant_id = @tenant_id
      AND p.employee_id IS NOT NULL
      AND p.type IS NOT NULL
      AND NOT p.practice
      AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = p.id)
      AND p.occurred_at >= @from_at
      AND p.occurred_at <  @to_at
      AND (sqlc.narg('after_employee')::uuid IS NULL OR p.employee_id > sqlc.narg('after_employee')::uuid)
    ORDER BY p.employee_id
    LIMIT sqlc.arg('page_size')::int
)
SELECT t.employee_id, t.occurred_at, t.type, t.verdict, t.channel, t.location_id,
       t.site_location_id,
       t.created_at, t.business_day_start,
       t.shift_source, t.shift_start, t.shift_end, t.shift_overnight, t.shift_timezone,
       rv.outcome AS review_outcome,
       e.full_name AS employee_name,
       l.name AS location_name,
       l.shift_start AS location_shift_start,
       l.shift_end   AS location_shift_end,
       l.overnight   AS location_overnight,
       d.shift_start AS department_shift_start,
       d.shift_end   AS department_shift_end,
       d.overnight   AS department_overnight
FROM transactions t
JOIN page pg ON pg.employee_id = t.employee_id
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
LEFT JOIN employees   e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
LEFT JOIN locations   l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
WHERE t.tenant_id = @tenant_id
  AND t.type IS NOT NULL
  AND NOT t.practice
  -- M17-29/M17-32 choice 4: a voided record is in no chain -- the parity path's definition, so a business going
  -- back from parity to the chain does not get a voided punch's hours back (M17-37).
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @until_at
ORDER BY t.employee_id, t.occurred_at, t.id
LIMIT sqlc.arg('row_limit')::int;

-- name: CountPracticeTaps :one
-- How many TRAINING taps fall in the reporting period (M6-07 phase A).
--
-- 🔴 IT EXISTS SO THAT "excluded" IS NOT THE SAME AS "invisible". Section 5 says a
-- practice tap never counts toward worked hours and the M6-07 card says practice rows
-- are shown SEPARATELY; ListWorkedShiftEvents drops them from the chain, so without
-- this count the report would silently differ from the transactions list by however
-- many training taps the week held. It answers one number, and the screen prints it
-- beside the sentence that says what it is not part of.
--
-- IT IS BOUNDED BY THE REPORTING PERIOD, NOT BY THE READ WINDOW: a training tap after
-- the period belongs to the next report.
--
-- TENANT SCOPE (section 4.5): explicit predicate beside RLS, tenant from the session.
SELECT count(*) AS practice_taps
FROM transactions t
WHERE t.tenant_id = @tenant_id
  AND t.practice
  AND t.occurred_at >= @from_at
  AND t.occurred_at < @to_at
  -- The scope (M17-04): ListWorkedShiftEvents' predicate.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))));

-- name: CountRecordsAtPartnerVenues :one
-- How many of THIS business's own records name a holding peer's venue (site_tenant_id set -- its
-- staff tapping a partner's plaque, or its manager's record for one) in [from_at, until_at) by the
-- declared time -- the Group section's one figure (GRP-1). They are this business's own rows, read
-- under its own RLS; nothing of the peer is read. Training taps are not counted (they are not
-- records of work -- CountPracticeTaps' rule).
--
-- TENANT SCOPE (section 4.5): explicit predicate beside RLS, tenant from the session.
SELECT count(*) AS records
FROM transactions
WHERE tenant_id = @tenant_id
  AND site_tenant_id IS NOT NULL
  AND NOT practice
  AND occurred_at >= @from_at
  AND occurred_at < @until_at;

-- name: TenantHasAnyTransaction :one
-- Does this business have a record -- ANY record, on ANY day (M7-03 phase B)?
--
-- 🔴 IT EXISTS TO DECIDE WHETHER ONE PIECE OF ADVICE IS WORTH GIVING, and the advice
-- is "Pick another day above" on the panel's landing section. That sentence is only
-- useful if another day could hold something; for a business with no records at all
-- it is a date picker offered as the answer to "why is this empty".
--
-- 🔴 IT IS NOT "HAS THIS BUSINESS A WORKING PLAQUE", AND THE DIFFERENCE IS A DEFECT
-- AN AUDIT MEASURED. The first version keyed the withdrawal off the plaque count, on
-- the assumption that no plaque means no record. That is false: a manager can type a
-- record by hand (channel='manual', tag_uid NULL) and an audit proved it with a real
-- INSERT into a tenant holding zero plaques. So the manager who types last week in
-- and then opens the panel would have been told nothing about the other day their
-- records are actually on. The question is asked of the records themselves.
--
-- EXISTS RATHER THAN count(*): the answer is one bit and the scan stops at the first
-- index entry, so the cost does not grow with a busy tenant's history.
--
-- COST (measured 2026-08-14, EXPLAIN ANALYZE BUFFERS, 5 runs, load 2.6-4.1; the
-- table held 128,067 rows across 25,954 tenants): Index Only Scan using
-- transactions_tenant_location_idx, shared hit=4 for the seeded KF tenant (10,193 of
-- those rows) and shared hit=3 for a tenant with none. Execution 0.069-0.184 ms (KF)
-- and 0.063-0.203 ms (empty).
--
-- ⚠️ `Heap Fetches: 0` IS AN OBSERVATION, NOT A PROPERTY, AND IT DEPENDS ON VACUUM.
-- The index-only scan can skip the heap only for pages the visibility map marks
-- all-visible, so a row nobody has vacuumed yet still costs one fetch. Measured both
-- ways on the same day: the settled KF tenant gave Heap Fetches 0 / shared hit=4,
-- and a tenant inserted seconds earlier (inside BEGIN … ROLLBACK) gave
-- **Heap Fetches: 1 / shared hit=5**. What is stable is the PLAN NODE and the bound:
-- EXISTS stops at the first row, so it is at most ONE heap page whatever the vacuum
-- state, and the cost does not grow with a busy tenant's history. That bound is what
-- makes it cheaper than the plaque count beside it, which fetched five heap blocks.
--
-- TENANT SCOPE (section 4.5): explicit predicate beside RLS.
SELECT EXISTS (
    SELECT 1 FROM transactions x WHERE x.tenant_id = @tenant_id
      -- The scope (M17-04): "no record yet" is said of the request's view.
      AND (sqlc.arg('scope_all')::boolean OR (x.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = x.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
) AS any_record;

-- name: ListRecentTapsForEmployee :many
-- ONE person's last seven records (M12-19, panel redesign D3): the People card's strip of
-- mini dockets -- day, direction, time, the engine's verdict word and, when a manager has
-- since decided a flag, the decision.
--
-- Practice rows are skipped (ADR 0008: not attendance, and the roster's last tap skips them
-- too, so the strip and the row agree on which record is the newest). LIMIT 7 is the card's
-- figure; the caller asks for exactly that many and does not page.
--
-- type IS SELECTED NULLABLE ON PURPOSE: a refusal or an ignored repeat has no direction
-- (00014's CHECK), and the strip prints "—" for it rather than guessing one.
--
-- 🔴 K-39 / SECTION 4.7 -- WHAT IT DOES NOT SELECT: note, trust, ip_match, gps_match, gps_lat,
-- gps_lng, source_ip, matched_sid, policy_context, policy_layer, the venue (location_id or
-- site_location_id) and the plaque. A record taken at a holding PEER's venue is therefore
-- day / direction / time / word like any other; its verdict word is the residue ADR 0027 §13
-- item 5 names (internal/db/evidencereaders_test.go files it so). The review's note is not
-- selected either -- a manager's free text has no place on a strip of words.
--
-- rv.outcome is ONE ROW AT MOST: transaction_reviews has UNIQUE (transaction_id) (00005).
--
-- TENANT SCOPE (section 4.5, belt + braces): the explicit t.tenant_id predicate is required
-- even though RLS is on, and the review JOIN restates the tenant in its ON. employee_id only
-- narrows inside the caller's tenant: a foreign id finds nothing.
--
-- EXPLAIN ANALYZE (2026-10-20, seeded KF tenant, 3 000 synthetic records added inside a
-- rolled-back transaction, ANALYZEd, as tappa_app): Limit / Incremental Sort (Presorted Key
-- occurred_at) / Nested Loop Left Join over an Index Scan using
-- transactions_tenant_employee_occurred_idx (8 rows read for 7, Filter NOT practice); the
-- review side a Seq Scan of an EMPTY transaction_reviews -- on a populated one it is the
-- UNIQUE (transaction_id) probe ListPanelTransactions measures. 0.5 ms.
SELECT t.occurred_at, t.type, t.verdict, t.channel, rv.outcome AS review_outcome
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id
  AND NOT t.practice
  -- The scope (M17-04, ADR 0052 Ç1): the records the request's view shows, before the LIMIT.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
ORDER BY t.occurred_at DESC, t.id DESC
LIMIT 7;

-- name: GetTapOutcome :one
-- One recorded tap's outcome, by its id: what the sandbox's simulation answers with (M11 API-11,
-- internal/sandbox; ADR 0028 §11) -- on the first call and on an Idempotency-Key replay, whose
-- ledger row keeps only the record's id (ADR 0028 §8: no response body is stored).
--
-- IT NAMES NO EVIDENCE: no source address, no coordinate, no policy context -- the columns a caller
-- needs to tell what the decision was and nothing a log or a response must not carry (CLAUDE.md §7).
-- tag_uid / site_tag_uid and location_id / site_location_id are both selected because a tap on a
-- PEER's plaque records the plaque and the venue in the site columns (ADR 0027 §6).
--
-- TENANT SCOPE (section 4.5): explicit predicate beside RLS -- a record of another business matches
-- nothing.
SELECT id, employee_id, verdict, type, trust, channel, occurred_at, matched_sid, practice,
       location_id, site_location_id, tag_uid, site_tag_uid
FROM transactions
WHERE tenant_id = @tenant_id
  AND id = @id;

-- name: CountOnTheFloorByVenue :many
-- The Pass's "on the floor now" (M12-13, D3): how many PEOPLE are checked in right now, per venue.
-- One row per venue; the big number is the sum of the rows, so the figure and its breakdown come
-- from one statement and cannot disagree.
--
-- "CHECKED IN" IS GetLastOpenTransaction's PREDICATE, per person: a non-practice `in` with no
-- `out` of the same person after it. Each person counts once, at the venue of their LATEST such
-- `in` (by occurred_at, then id), so two unclosed check-ins in a row (the pre-ADR-0008 shape) do
-- not make one person two. A flagged `in` counts: it is a record (§4.6), and whether it is
-- approved is the review queue's business, not the floor's.
--
-- 🔴 T272: THE LATEST ENTRY FIRST, THEN ONE PROBE PER HALF -- T245'S SHAPE, THE SAME ANSWER. The
-- statement used to ask "each person's latest `in` with no later `out`" as one anti-join inside
-- the DISTINCT ON, and the planner answered it with a Hash Anti Join whose inner side was a
-- scan of EVERY `out` the business ever recorded -- read on each panel load, growing with the
-- history, not with the window. Two rewrites, each PURE LOGIC (no fact about the data assumed):
--   * e: "the latest `in` in the window with no later `out`" IS "the latest `in` in the window
--     (e), if it has no later `out`". If an `out` O has O.occurred_at > e.occurred_at, it is
--     later than every earlier `in` of the window too (each has occurred_at <= e's), so none of
--     them qualifies either and the person is not on the floor -- exactly what the old
--     statement answered. The comparison stays `>` on occurred_at alone, as it was: an `out` at
--     the very instant of the entry closes nothing here, and this change does not move that.
--   * o / p: NOT EXISTS (a later `out`) = NOT EXISTS (a non-practice one) AND NOT EXISTS (a
--     practice one) -- practice is boolean NOT NULL (00005). The first is provable from
--     00091's predicate and probes it per entry; the second reads 00092's (`WHERE practice`),
--     where only historic practice rows live. Together they still see every `out`, practice
--     or not, as the old anti-join did (a practice `out` should not exist -- ADR 0026 -- but
--     no CHECK says so, and this statement does not lean on it).
-- What is left is the window's own read (e): every row the business recorded since @since, or
-- 00094's entries of the business -- the planner's pick. A flood of refused or ignored taps
-- INSIDE the window is read there once per load (T298).
-- Measured (lane DB, 2026-11-11; a temporary copy of transactions with its indexes and policy,
-- as tappa_app, plan forced custom and generic; 20 people at 09:00 in / 17:00 out every day,
-- 12 of them in since 6 h, 8 in and out today, 20 historic practice rows): 730 days of history
-- 516-544 pages and 21-30 ms before, 120-122 pages and ~1.5 ms after; 60 days 50 before, 100
-- after (both ~1-6 ms: a short history pays the per-entry probes); 60 days with 43 198
-- refused/ignored taps inside the window 808 before, 118 after; 730 days with the same flood
-- 2 249-2 472 before, 1 117-1 340 after (the window's read, see above). WHERE THE GAIN IS: the
-- generic plan (pgx's statement cache settles on it) and the in-window burst. The old statement's
-- custom plan is data-dependent: on these scratch shapes it hashed the outs too (516 pages), but
-- on floor_test.go's own data it already probed per person (Nested Loop Anti Join, 104 pages --
-- fewer than this statement's ~146) and only its generic plan read the history (Seq Scan + Hash
-- Anti Join, 568-571; third-eye review's measurement, T272). The agreement and the plan are
-- pinned by internal/db's floor_test.go.
--
-- 🔴 @since IS now - tap.StaleOpenIn, COMPUTED IN GO, and it is a bare parameter (no coalesce):
-- a check-in older than the engine's own "forgotten checkout" horizon is not somebody on the
-- floor, it is an anomaly (Odd shapes lists it). The clock is the server's (the Go process), the
-- instant compared is the record's declared occurred_at -- the same pair ListOpenCheckIns uses.
-- The outer row repeats `occurred_at >= @since`: logically redundant (every id the subquery picks
-- satisfies it), it is what keeps the outer scan to the window instead of the tenant's history.
--
-- 🔴 §4.1 / §4.2: this is DERIVED FROM RECORDED TAPS, not tracking. Nothing here reads a
-- coordinate or an address; the venue is the plaque's (location_id) or, for a row taken at a
-- holding peer's venue, site_location_id (K-30) -- named by internal/domain/ledger from
-- holding_site_locations (siteVenuesFor), the one way into a peer's venue list. No evidence column
-- is read (K-39: a partner row adds a person to the count, never a fact about the peer's network).
--
-- A ROW WITH NO EMPLOYEE IS NOT A PERSON and is left out (employee_id IS NOT NULL): a direction
-- is only ever assigned to a recognised person (internal/domain/tap), so the predicate is a
-- guard. Rows with neither venue id group under NULL/NULL and are returned, not dropped.
--
-- NO LIMIT: the rows are bounded by the business's venues plus its peers', not by its history.
--
-- TENANT SCOPE (§4.5): the explicit predicate on the outer row, the entry's row (in its own scan
-- and again on the derived table e, whose WHERE the panel belt reads as a statement of its own),
-- both probes' rows and the join's ON, beside RLS -- each probe bound to @tenant_id, not to the
-- outer alias.
-- The tenant comes from the panel session. (The outer statement is over transactions rather than
-- over a CTE of the picked rows because internal/domain/tenant's
-- TestTransactionsQueries_CarryAnExplicitTenantPredicate refuses a statement that reads a tenant
-- table with no WHERE -- the CTE shape's outer SELECT had none.)
--
-- The 2026-10-20 plan (seed tenant, 72 rows) read 78 pages with the old anti-join; it is
-- superseded by T272's numbers above.
SELECT t.location_id, t.site_location_id, l.name AS location_name, count(*) AS people
FROM transactions t
LEFT JOIN locations l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
WHERE t.tenant_id = @tenant_id
  AND t.occurred_at >= @since
  AND t.id IN (
      SELECT e.id
      FROM (
          SELECT DISTINCT ON (x.employee_id) x.id, x.tenant_id, x.employee_id, x.occurred_at
          FROM transactions x
          WHERE x.tenant_id = @tenant_id
            AND x.employee_id IS NOT NULL
            AND x.type = 'in'
            AND NOT x.practice
            AND x.occurred_at >= @since
            -- THE CHAIN IS THE VIEW'S (M17-04 audit round 4, Odd shapes' rule): a branch takes a person's last check-in,
            -- and the checkout that ends it, only from the records it shows. Named cost: a person who checked in here
            -- and out at another branch stays on this branch's floor until the entry is StaleOpenIn old.
            AND (sqlc.arg('scope_all')::boolean OR x.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
            -- M17-52 (Q109 (a)): a voided check-in is nobody's last; the one before it is asked about.
            AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = x.id)
          ORDER BY x.employee_id, x.occurred_at DESC, x.id DESC
      ) e
      WHERE e.tenant_id = @tenant_id
        AND NOT EXISTS (
                SELECT 1
                FROM transactions o
                WHERE o.tenant_id = @tenant_id
                  AND o.employee_id = e.employee_id
                  AND o.type = 'out'
                  AND NOT o.practice
                  AND o.occurred_at > e.occurred_at
                  AND (sqlc.arg('scope_all')::boolean OR o.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
                  -- M17-52: a voided checkout closes nothing.
                  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = o.id)
            )
        AND NOT EXISTS (
                SELECT 1
                FROM transactions p
                WHERE p.tenant_id = @tenant_id
                  AND p.employee_id = e.employee_id
                  AND p.type = 'out'
                  AND p.practice
                  AND p.occurred_at > e.occurred_at
                  AND (sqlc.arg('scope_all')::boolean OR p.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
                  -- M17-52: a voided checkout closes nothing.
                  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = p.id)
            )
  )
-- 🔴 THE SCOPE (M17-04, ADR 0052 Ç1): a branch manager reads the punches taken at a venue of the request's view
-- by a person whose home venue is in it too (the punch writes' one rule, on the current home venue) -- inside
-- the statement, before any LIMIT. A holding peer venue's row (location_id NULL) is head office's alone.
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
GROUP BY t.location_id, t.site_location_id, l.name
ORDER BY count(*) DESC, l.name, t.location_id, t.site_location_id;

-- name: ListWorkedShiftEventsForEmployee :many
-- The staff app's My hours totals (M16-31): ListWorkedShiftEvents for ONE PERSON.
--
-- 🔴 THE COLUMN LIST IS ListWorkedShiftEvents' OWN, COLUMN FOR COLUMN -- ledger converts each row to
-- a store.ListWorkedShiftEventsRow (a Go type conversion that compiles only while the two generated
-- types match) and hands it to the same events() and accumulate() the panel's report runs. One
-- arithmetic: what ListWorkedShiftEvents' block says about the columns NOT selected, the LEFT JOINs,
-- NOT practice, type IS NOT NULL and the window's edges holds here unchanged.
--
-- TENANT AND PERSON SCOPE (section 4.5): the explicit tenant_id AND employee_id predicates beside
-- RLS; both come from the verified device row, never from the request.
SELECT t.employee_id, t.occurred_at, t.type, t.verdict, t.channel, t.location_id,
       t.site_location_id,
       t.created_at, t.business_day_start,
       t.shift_source, t.shift_start, t.shift_end, t.shift_overnight, t.shift_timezone,
       rv.outcome AS review_outcome,
       e.full_name AS employee_name,
       l.name AS location_name,
       l.shift_start AS location_shift_start,
       l.shift_end   AS location_shift_end,
       l.overnight   AS location_overnight,
       d.shift_start AS department_shift_start,
       d.shift_end   AS department_shift_end,
       d.overnight   AS department_overnight
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
LEFT JOIN employees   e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
LEFT JOIN locations   l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id
  AND t.type IS NOT NULL
  AND NOT t.practice
  -- M17-29/M17-32 choice 4: a voided record is in no chain -- the parity path's definition, so a business going
  -- back from parity to the chain does not get a voided punch's hours back (M17-37).
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @until_at
ORDER BY t.occurred_at, t.id
LIMIT sqlc.arg('row_limit')::int;

-- name: ListOwnRecords :many
-- The staff app's My hours list (M16-31): every one of the person's records in a week, refusals
-- and ignored repeats included (their type may be NULL -- 00014), in time order, one page.
--
-- 🔴 SECTION 4.7 -- WHAT IT DOES NOT SELECT: gps_lat, gps_lng, source_ip, policy_context (the
-- ledger docket's rule), trust_score and the record's note (the employee screens' rule of
-- 2026-11-02: no trust number, no rule note), the review's note and the claim decision's note (a
-- manager's free text), entered_by (a typed record does not name the manager).
--
-- The venue is the tapped location's name; a tap at a holding peer's venue carries
-- site_location_id, which the caller names through holding_site_locations (ledger.siteVenuesFor,
-- the ledger's own naming). A claim anchored on the row: its decision, if any (00068: one claim per
-- anchor, one decision per claim).
--
-- Keyset page: (occurred_at, id) after the cursor. TENANT AND PERSON SCOPE (section 4.5): explicit
-- predicates beside RLS, every JOIN restating the tenant.
SELECT t.id, t.occurred_at, t.type, t.channel, t.verdict,
       rv.outcome AS review_outcome,
       l.name AS location_name,
       t.site_location_id,
       c.id AS claim_id,
       cd.outcome AS claim_outcome
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
LEFT JOIN locations l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN punch_claims c
       ON c.tenant_id = t.tenant_id AND c.anchor_transaction_id = t.id
LEFT JOIN punch_claim_decisions cd
       ON cd.tenant_id = c.tenant_id AND cd.claim_id = c.id
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = @employee_id
  AND NOT t.practice
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @to_at
  AND (sqlc.narg('after_at')::timestamptz IS NULL
       OR (t.occurred_at, t.id) > (sqlc.narg('after_at')::timestamptz, sqlc.narg('after_id')::uuid))
ORDER BY t.occurred_at, t.id
LIMIT sqlc.arg('row_limit')::int;

-- name: CountOwnWaiting :one
-- The staff app's "waiting for your manager" line (M16-31): in the window [from_at, to_at), the
-- person's flagged records nobody has decided and their claims with no decision (anchored in the
-- window). Practice rows excluded. TENANT AND PERSON SCOPE (section 4.5): every WHERE binds its
-- table's tenant_id to @tenant_id, beside RLS.
SELECT
  (SELECT count(*) FROM transactions t
     WHERE t.tenant_id = @tenant_id AND t.employee_id = @employee_id
       AND NOT t.practice AND t.verdict = 'flag'
       AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
       AND NOT EXISTS (SELECT 1 FROM transaction_reviews rv
                        WHERE rv.tenant_id = @tenant_id AND rv.transaction_id = t.id)
       -- M17-29 (choice 6): a voided record is waiting for nobody.
       AND NOT EXISTS (SELECT 1 FROM transaction_voids vd
                        WHERE vd.tenant_id = @tenant_id AND vd.transaction_id = t.id))::int AS records,
  (SELECT count(*) FROM punch_claims c
     JOIN transactions a ON a.tenant_id = c.tenant_id AND a.id = c.anchor_transaction_id
     WHERE c.tenant_id = @tenant_id AND a.tenant_id = @tenant_id AND c.employee_id = @employee_id
       AND a.occurred_at >= @from_at AND a.occurred_at < @to_at
       AND NOT EXISTS (SELECT 1 FROM punch_claim_decisions cd
                        WHERE cd.tenant_id = @tenant_id AND cd.claim_id = c.id))::int AS claims;
