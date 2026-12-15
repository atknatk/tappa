-- tags.sql -- tenant-scoped tag queries. Runs AFTER GetTagByUID (resolve.sql)
-- has established the tenant context, so per CLAUDE.md section 4.5 every query
-- here carries an explicit tenant_id filter (belt + braces on top of RLS).

-- name: AdvanceTagCounter :one
-- THE replay guard (CLAUDE.md section 4.4, the single most critical query). The
-- counter advance is ONE atomic statement: the UPDATE succeeds only when the
-- presented ctr is strictly greater than the stored last_ctr. Comparison is '<',
-- NEVER '>=' -- '>=' would let the SAME counter pass twice, which is replay
-- itself. On replay (equal or smaller ctr) prev.old_ctr < @ctr is false, no row
-- updates, RETURNING is empty, and the caller sees pgx.ErrNoRows -> reject.
--
-- Returning the ctr gap (ctr - old_last_ctr - 1) for base:ctr-gap-review (M3-06)
-- is why we cannot use a bare UPDATE ... RETURNING: we need the OLD last_ctr, but
-- in PG16/17 RETURNING sees the NEW row. The prev CTE captures the OLD value
-- under the statement-start snapshot; the UPDATE joins it back via FROM. The gap
-- is then t.last_ctr - prev.old_ctr - 1: after SET, RETURNING's t.last_ctr IS the
-- new value (= @ctr), and prev.old_ctr is the pre-update value -- so no parameter
-- appears in the RETURNING expression (a param inside arithmetic in RETURNING
-- trips sqlc v1.28's query re-parse; t.last_ctr sidesteps it and is provably @ctr).
--
-- FOR UPDATE in prev locks the row so two concurrent taps with the same ctr
-- serialise: the second blocks, then re-reads last_ctr = @ctr under READ
-- COMMITTED, its prev.old_ctr < @ctr is false, and it updates 0 rows -> ErrNoRows.
-- Exactly one wins. (Basic 2-goroutine atomicity is probed in the store test; the
-- full N-goroutine -race proof belongs to M2-06, per the M1-08 brief.)
--
-- Every table reference is aliased and every column qualified: sqlc v1.28 leaks
-- the outer UPDATE target (tags t) into the prev CTE's scope, so a bare `uid`
-- inside prev is (wrongly) flagged ambiguous. Qualifying with p./t. and renaming
-- prev's outputs (old_uid/old_ctr) removes any bare `uid` and satisfies both
-- sqlc and Postgres.
WITH prev AS (
    SELECT p.uid AS old_uid, p.last_ctr AS old_ctr
    FROM tags p
    WHERE p.uid = @uid AND p.tenant_id = @tenant_id
    FOR UPDATE
)
UPDATE tags t
SET last_ctr = @ctr
FROM prev
WHERE t.uid = prev.old_uid
  AND t.tenant_id = @tenant_id
  AND prev.old_ctr < @ctr
RETURNING t.uid, (t.last_ctr - prev.old_ctr - 1)::integer AS ctr_gap;

-- ============================================================================
-- THE PANEL SIDE (M6-06 phase B, migration 00013). Everything below serves the
-- INVENTORY MODEL: Tappa encodes a plaque and LOADS the row, the panel only
-- BINDS it to a wall (user decision 2026-08-08).
--
-- 🔴 THERE IS NO INSERT IN THIS SECTION, AND THAT IS THE DECISION, NOT AN
-- OMISSION. Creating a plaque means holding its AES key, and the key never passes
-- through the panel (section 4.7, Q06: the key is produced by the M8-05 runbook).
-- The panel's whole vocabulary is: list, read, bind, UN-bind and retire -- never
-- create and never delete.
--
-- ⚠️ TWO WORDS OF THIS PARAGRAPH WERE CORRECTED ON 2026-08-24 (M8-05 FAZ B2c-2a)
-- AND THE DECISION IS UNCHANGED. It read "THERE IS NO INSERT HERE" -- a claim about
-- the FILE, made in a section header about the PANEL -- and "The row is loaded by an
-- operator as tappa_owner". The file now has an INSERT, at the bottom, under its own
-- header: ADR 0017 §3.1 measured the role question closed, and the loader is the
-- encode ENDPOINT connecting as tappa_app, not an operator as tappa_owner
-- (internal/db/pool.go refuses an owner DSN in production). What has NOT changed is
-- the sentence this section is actually about: a MANAGER still cannot create a
-- plaque, and none of the statements below it can.
--
-- 🔴 AND aes_key_ref IS IN NO **RETURNING OR SELECT** LIST BELOW. It is a
-- KEK-wrapped envelope, useless without the KEK, but useless-if-stolen is not a
-- reason to hand it to a screen.
--
-- ⚠️ THIS LINE READ "IS IN NO COLUMN LIST BELOW" UNTIL 2026-08-24 AND ITS OWN FILE
-- REFUTED IT 405 LINES DOWN: InsertUnassigned's INSERT names the column, because
-- ADR 0017 §5.1 step 3 cannot write it otherwise. The paragraph directly above was
-- corrected for exactly that statement in the same change set and this sentence was
-- skipped -- and three comments in this file (at the panel section, the encode
-- section and InsertUnassigned's own RETURNING note) point AT this header as their
-- authority. The DIRECTION is what the rule was always about: the value travels IN,
-- in one named statement, and comes back OUT nowhere.
--
-- The ONE path that legitimately needs to READ it is the SUN verification, which
-- reads it through resolve_tag_by_uid (00004) and no SQLC QUERY reads it at all.
-- ⚠️ "NOWHERE ELSE" WAS TOO BIG AND IS NARROWED (2026-08-24): TWO production packages
-- call that function -- internal/sun/preview.go and internal/domain/checkin/checkin.go,
-- both via db.GetTagByUID, whose ResolvedTag carries AESKeyRef []byte. What is true is
-- that no query in THIS file reads the column. A panel query
-- that selected it would put a wrapped key into template data, log lines and
-- HTTP responses for a value no pixel renders.
-- ============================================================================

-- name: ListTagsForTenant :many
-- The plaque list: uid, status, bound location, last_ctr. The card's fifth column,
-- LAST SEEN, is a SEPARATE query (ListTagLastSeen, below) -- the reason is a typing
-- one and it is argued there, not a scoping one.
--
-- ORDER IS THE SCREEN'S ORDER AND IT IS DETERMINISTIC: unbound stock first
-- (location_id IS NULL sorts first under NULLS FIRST), then by uid. A manager
-- opening this tab is usually there to mount something; the plaques that need an
-- action are the ones with no wall. uid is the tiebreaker so the list never
-- depends on physical row order.
--
-- encoded_at IS ON THE LIST (M10 F0-6, 2026-09-25) because it is the ONLY record
-- that the chip took its keys (ADR 0017 §5.1 step 9). The row itself is written at
-- step 3, before the chip is touched, so "a row exists" says "we intended to encode
-- this" and nothing more -- incident A-1 (2026-09-24) was a panel that read it as
-- more. It is a timestamp, not key material: tappa_app holds a column-level SELECT
-- on it (00022 Part 3), and aes_key_ref / app_key_ref stay out (see the header).
SELECT g.uid, g.tenant_id, g.location_id, g.last_ctr, g.status, g.retired_at,
       g.replaced_by, g.created_at, g.encoded_at
FROM tags g
WHERE g.tenant_id = @tenant_id
  -- The scope (M17-04): a branch manager sees the plaques of its venues; an unmounted plaque (no venue) is head
  -- office's alone.
  AND (sqlc.arg('scope_all')::boolean OR g.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
ORDER BY g.location_id NULLS FIRST, g.uid;

-- name: GetTagForTenant :one
-- One plaque, for the detail/edit card. Same column set as the list -- no
-- aes_key_ref (see the header), and encoded_at for the list's reason.
--
-- KEYED BY uid, WHICH IS PUBLIC (it is printed on the plaque and sits in the NFC
-- URL), so the tenant predicate is doing real work here rather than decorating:
-- uid is a GLOBAL primary key, so without it a manager could read another
-- tenant's plaque row by guessing nothing at all -- just by typing a uid they
-- read off a wall in another building. RLS refuses it too; this is the belt.
SELECT g.uid, g.tenant_id, g.location_id, g.last_ctr, g.status, g.retired_at,
       g.replaced_by, g.created_at, g.encoded_at
FROM tags g
WHERE g.tenant_id = @tenant_id
  AND g.uid = @uid;

-- name: AssignTagToLocation :one
-- BIND: move a loaded plaque out of stock and onto a wall.
--
-- 🔴 THE PRECONDITION IS IN THE STATEMENT, NOT IN THE CALLER. `status =
-- 'unassigned'` in the WHERE makes this a single atomic transition: two managers
-- binding the same plaque to two different entrances produce ONE winner and one
-- pgx.ErrNoRows, with no read-then-write window in between (the section 4.4
-- shape, applied to a different column). A caller that checked the status first
-- and then updated would have exactly the TOCTOU hole that shape exists to
-- forbid.
--
-- BOTH COLUMNS MOVE IN ONE STATEMENT because 00013's CHECKs require it:
-- tags_unassigned_has_no_location forbids an unassigned row from holding a
-- location, and tags_active_requires_location forbids an active row from
-- lacking one. So "set the location" and "make it active" cannot be two
-- statements -- the schema refuses the intermediate state, which is the point.
--
-- THE LOCATION IS NOT VALIDATED HERE AND DOES NOT NEED TO BE: the composite FK
-- (location_id, tenant_id) -> locations (id, tenant_id) refuses an id from
-- another tenant with 23503. The screen turns that into a sentence; it is not a
-- 500 and it is not a silent success.
--
-- THE ::uuid CAST CARRIES WEIGHT (the M6-06 phase A lesson about actor_id/target):
-- 00013 made location_id nullable, so without the cast sqlc emits *uuid.UUID and a
-- nil would mean "bind this plaque to nowhere". The schema still refuses it
-- (tags_active_requires_location -> 23514), but a parameter that cannot express
-- the mistake is better than one that has to be caught.
--
-- 🔴 `encoded_at IS NOT NULL` IS THE SECOND PRECONDITION AND IT IS IN THE STATEMENT
-- FOR THE SAME REASON AS THE FIRST (M10 F0-6, 2026-09-25). ADR 0017 §5.1 writes the
-- row at step 3, BEFORE the chip is touched, and stamps encoded_at at step 9, AFTER
-- the chip took its keys; a round that dies in between leaves an `unassigned` row
-- whose key the chip never received. Incident A-1 (2026-09-24, live pilot): a
-- re-encode of an already-personalised chip died at WriteData with 91AE, the row
-- stayed unstamped, the panel mounted it at Rusty Bar, and that door took 12 taps
-- with 0 valid -- every SUN was checked against a key that exists only in the
-- database.
--
-- ⚠️ WHAT THE STAMP DOES AND DOES NOT CARRY, measured rather than assumed (second
-- round, 2026-09-25). encoded_at records that the round reached ADR 0017 §5.1 step 9.
-- For a round run by the SHIPPED driver, step 8 (ChangeKey on application key 0,
-- ADR 0018's app_key_ref) comes before it, so the stamp implies key 0 was rotated off
-- the factory default -- and on production the two stamped plaques both carry
-- app_key_ref (orchestrator measurement, 2026-09-25). A row stamped BEFORE step 8
-- shipped (internal/encode/driver.go: step 8 arrived later than the stamp, and md. 5
-- closed on silicon only on 2026-09-24) carries the stamp WITHOUT that implication.
-- So this predicate enforces "the encode round was recorded as finished"; it is §5.1's
-- "a plaque cannot go on a wall while key 0 is still the factory default" only for
-- rounds that ran step 8, and it is not a check of key 0 itself.
--
-- Reading the stamp first and then binding would be the read-then-write window the
-- status predicate already refuses. Zero rows here is therefore ambiguous by
-- construction, and classifyMount (internal/domain/tenant/plaque.go) resolves it
-- with a second read on the failure path only.
--
-- THE SCHEMA CARRIES THE SAME RULE SINCE MIGRATION 00025 (M10 Faz 0 F0-6b), for
-- every role and every statement: tags_active_requires_recorded_encode refuses any
-- transition INTO `active` on a row whose encode was not recorded before the
-- statement (23001). This WHERE still refuses FIRST, so this statement answers
-- pgx.ErrNoRows and never that 23001 -- the division classifyMount depends on.
--
-- ⚠️ THE REPLACE FLOW RUNS THIS SAME STATEMENT AFTER THE RETIRE, INSIDE ONE
-- TRANSACTION, so an unstamped successor rolls the retirement back too: the old
-- plaque stays `active` on its wall. The retire has NO stamp predicate and must not
-- get one -- Rusty Bar's own plaque is `active` with a NULL stamp, and retiring it is
-- exactly the repair.
--
-- RETURNING carries encoded_at so the plaque handed back is the row as it now
-- stands rather than a value with the stamp silently missing.
UPDATE tags
SET location_id = @location_id::uuid,
    status = 'active'
WHERE tenant_id = @tenant_id
  AND uid = @uid
  AND status = 'unassigned'
  AND encoded_at IS NOT NULL
RETURNING uid, tenant_id, location_id, last_ctr, status, retired_at, replaced_by, created_at, encoded_at;

-- name: RetireTagForReplacement :one
-- RETIRE: the old plaque of a "Replace tag", stamped with what replaced it.
--
-- THE ROW IS NOT DELETED AND CANNOT BE (00004 revokes DELETE from tappa_app):
-- historical transactions resolve through tag_uid and must keep resolving
-- (section 4.6). Retirement is a status plus a timestamp plus a pointer.
--
-- `status = 'active'` IN THE WHERE, for the same atomicity reason as the bind,
-- and one more: it makes retirement IDEMPOTENT-SAFE in the honest direction. A
-- second POST matches zero rows and returns pgx.ErrNoRows, so the caller can
-- tell "already retired" from "just retired" instead of silently re-stamping
-- retired_at -- which would rewrite the audit answer to "when did this plaque
-- leave the wall".
--
-- last_ctr IS NOT TOUCHED, and 00013's tags_counter_monotonic trigger is the
-- reason this is worth a sentence: the trigger fires only when last_ctr would go
-- BACKWARDS, so a retire that leaves it alone passes. An earlier proposal for
-- that trigger required a strict INCREASE on every update, which would have
-- refused exactly this statement -- the central write of the replace flow.
--
-- @replaced_by IS THE NEW PLAQUE'S uid and the self-FK (replaced_by, tenant_id)
-- -> tags (uid, tenant_id) forces it to be a plaque of the SAME tenant that
-- already exists. So the new row must be loaded before the old one can point at
-- it, which is the correct order for the audit chain anyway.
--
-- THE ::char(14) CAST, same reason as the bind's ::uuid: replaced_by is nullable
-- in the schema (most plaques are never replaced), so without it sqlc emits
-- *string and this query -- whose whole subject is the replacement -- would accept
-- "retire, replaced by nothing". That is a legitimate state for a LOST plaque and
-- it deserves its own statement, not a nil in this one.
--
-- 🔴 AND THAT CAST SILENTLY TRUNCATES, WHICH IS WHY THE LAST PREDICATE EXISTS.
-- Measured: 'AABBCCDDEEFF01ZZZZZZ'::char(14) -> 'AABBCCDDEEFF01', length 14, NO
-- ERROR. Postgres truncates an over-long value to a char(n) without complaint. So
-- an unvalidated successor uid does not fail -- it becomes a DIFFERENT, possibly
-- REAL plaque, and the self-FK then happily accepts it because that plaque exists.
-- The audit chain would point at the wrong successor and nothing would say so.
--
-- The guard is on the UNCAST parameter (`::text`), so it sees the value the caller
-- actually sent rather than the truncated one, and it is the SAME canonical form
-- 00013 put on the column (tags_uid_canonical_hex). An over-long, lower-case or
-- malformed uid now matches zero rows -> pgx.ErrNoRows, which the caller already
-- handles as "no such plaque". Handler-boundary validation is still owed (section
-- 7); this makes forgetting it non-catastrophic instead of silent.
UPDATE tags
SET status = 'retired',
    retired_at = now(),
    replaced_by = @replaced_by::char(14)
WHERE tenant_id = @tenant_id
  AND uid = @uid
  AND status = 'active'
  AND @replaced_by::text ~ '^[0-9A-F]{14}$'
RETURNING uid, tenant_id, location_id, last_ctr, status, retired_at, replaced_by, created_at, encoded_at;

-- name: ListTagLastSeen :many
-- "Last seen" for every plaque of this tenant that HAS been tapped -- the fifth
-- column of the M6-06 plaque list. The caller joins it to ListTagsForTenant by uid.
--
-- 🔴 WHY IT IS A SEPARATE QUERY AND NOT A COLUMN ON THE LIST, which is what it
-- obviously should be. Both shapes were written and measured; the column loses on
-- TYPE HONESTY, not on cost. As a correlated subquery the value is NULL for a
-- never-tapped plaque, and sqlc v1.28 cannot be persuaded to call it nullable:
--
--   (SELECT max(...) ...)              -> LastSeen interface{}   (untyped)
--   (SELECT max(...) ...)::timestamptz -> LastSeen time.Time     (NOT NULL -- a LIE)
--   LEFT JOIN LATERAL ... max(...)     -> LastSeen interface{}
--   LEFT JOIN LATERAL ... ORDER BY/LIMIT 1 -> LastSeen time.Time (still a lie)
--
-- The third and fourth compile and then fail at run time on exactly the rows this
-- milestone exists for -- measured, by this file's own control:
--   `can't scan into dest[8] (col: last_seen): cannot scan NULL into *time.Time`
-- on a stock plaque, i.e. every plaque that has never been tapped.
--
-- 🔴 AND ACCEPTING time.Time WITH A ZERO VALUE FOR "NEVER TAPPED" WOULD BE THE SAME
-- MISTAKE THIS MILESTONE IS ALREADY HANDING TO THE APPLICATION ROUND. tags.location_id
-- became nullable in 00013 and google/uuid scans SQL NULL into uuid.Nil WITHOUT AN
-- ERROR, so an unbound plaque arrives at the tap path looking like a plaque bound to
-- the zero location. A zero time.Time meaning "never" is that bug's twin: a value
-- that is silently valid, orderable and formattable, and wrong. So the absence is
-- represented by ABSENCE -- a plaque with no row here has never been tapped, and
-- nothing can mistake that for a timestamp.
--
-- The GROUP BY makes the type honest for free: a group EXISTS only when it has
-- rows, so max() over it is genuinely NOT NULL and `time.Time` is the truth.
--
-- COST -- MEASURED FOR THIS STATEMENT, 2026-08-09, and stated with the population
-- because a timing without one is how this repository has been wrong before.
-- Tenant 10000000-...-0001: 11 plaques, ~29 800 transactions of which ~24 900 carry
-- a tag_uid, out of ~248 000 rows in a 238 MB relation.
--
--   EXPLAIN (ANALYZE, BUFFERS): HashAggregate over a Bitmap Heap Scan on
--   transactions, driven by a Bitmap Index Scan on transactions_tenant_location_idx
--   -- the index 00013 DOES add (T11) -- ~5 090 shared buffers, 3 output rows
--   (only 3 of the 11 plaques have ever been tapped).
--   Execution Time: 31.7-38.1 ms over SIX runs (median ~32).
--
--   ⚠️ AN EARLIER VERSION OF THIS LINE SAID "21.2 / 24.7 / 26.1 ms" and that was the
--   WARM END OF ONE THREE-RUN SAMPLE. An independent measurement of the same
--   statement got 34.5 / 36.2 / 35.6 -- same plan, same node, same buffer count,
--   ~40% more wall clock. The shape is what reproduces; the absolute is a property
--   of the machine and the moment. This repo's own rule, learned three times over on
--   `make test` timings: write a RANGE with the number of runs, or write nothing.
--
-- It is ONE pass over the tenant's rows, not one subquery per plaque; that shape,
-- not any new index, is what makes the column shippable (the per-plaque correlated
-- form measured 195-203 ms on the same data -- see 00013's "Last seen" block).
--
-- ⚠️ THIS PARAGRAPH USED TO CLAIM "one Index Only Scan over
-- transactions_tenant_tag_occurred_idx (00013)" AND EVERY WORD OF IT WAS WRONG:
-- that index does not exist (00013 measures it and explicitly does NOT add it), the
-- node is a Bitmap Heap Scan and not an Index Only Scan, and the pointer to "the
-- numbers that justify it" led to the paragraph explaining why it was REJECTED. The
-- claim was written when an earlier draft did add the index and was not re-measured
-- when that decision reversed. It shipped in the generated mirror too
-- (internal/store/tags.sql.go), which is the reason it is corrected here rather
-- than deleted: the comment is the only place either file explains this cost.
--
-- WHAT IT DOES DEPEND ON, measured by dropping it inside a rolled-back transaction:
-- without transactions_tenant_location_idx the planner falls back to
-- transactions_tenant_occurred_idx, reads 69 575 index rows instead of 29 575, and
-- the statement takes 47.7 ms with 486 buffer reads. So T11's index helps this
-- query as the TENANT filter, which is a second reason it earns its place -- and it
-- is a constant factor, not a change of shape.
--
-- tag_uid IS NOT NULL: manual rows (channel='manual') carry no plaque, and a NULL
-- group would be a row the caller can never join to anything.
SELECT x.tag_uid, max(x.occurred_at)::timestamptz AS last_seen
FROM transactions x
WHERE x.tenant_id = @tenant_id
  AND x.tag_uid IS NOT NULL
GROUP BY x.tag_uid;

-- name: ListTagViewCounters :many
-- A BRANCH VIEW'S "Last seen" AND "Chip reads" (M17-04 audit rounds 6-8), per plaque the view has a punch on: the last
-- punch's declared time and the largest counter of the view's own verified reads (SUN valid: the reads the chip's
-- advance accepted), under the punch rule -- a branch manager's plaque card is the last tap of ITS branch's people at
-- ITS venues. tags.last_ctr is advanced by every accepted read, another branch's person's included, so a branch reading
-- it would learn that a hidden tap happened and its exact counter; the branch's card prints view_ctr instead, 0 when
-- the view has no verified read (what a plaque nobody has read prints; "a hidden read exists" and "none" read alike).
-- Only a branch view calls it (Plaques.Screen); head office reads ListTagLastSeen above, its text and plan untouched by
-- M17-04 (round 7 measured a scoped, two-aggregate form spilling head office's sort). As ListTagLastSeen, a plaque with
-- no row here has never been tapped in the view, and the GROUP BY keeps last_seen honestly NOT NULL.
-- LAST SEEN IS HEAD OFFICE'S RULE OVER THE VIEW (audit round 9): the latest punch of any kind -- a refused or unverified
-- read included, as ListTagLastSeen counts every row --; only view_ctr is limited to verified reads
-- (TestPlaquesDB_ABranchsChipReadsAreItsOwnReads holds both).
SELECT x.tag_uid,
       max(x.occurred_at)::timestamptz                         AS last_seen,
       coalesce(max(x.ctr) FILTER (WHERE x.sun_valid), 0)::int AS view_ctr
FROM transactions x
WHERE x.tenant_id = @tenant_id
  AND x.tag_uid IS NOT NULL
  AND (sqlc.arg('scope_all')::boolean OR (x.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = x.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
GROUP BY x.tag_uid;

-- name: UnmountTagFromWall :one
-- UN-BIND: take a plaque off its wall and put it back in stock.
--
-- 🔴 IT EXISTS BECAUSE MOUNTING WAS OTHERWISE IRREVERSIBLE, AND TWO SHIPPED COMMENTS
-- CLAIMED THE OPPOSITE WITH A "MEASURED" LABEL ON THEM. An audit drove it: a plaque
-- mounted at the wrong entrance could not be moved, could not be returned to stock,
-- and — with no spare in the box — its card offered NOTHING at all. Meanwhile every
-- tap at that door was judged against the WRONG venue's IP and coordinate, so it
-- reached section 5 row 7 and landed in the approval queue. The schema always
-- permitted the reverse; the product simply had no statement for it.
--
-- BOTH COLUMNS MOVE IN ONE STATEMENT, for the same reason AssignTagToLocation's two
-- do: 00013's CHECKs bind them. tags_active_requires_location forbids an active row
-- without a location and tags_unassigned_has_no_location forbids an unassigned row
-- with one, so "clear the wall" and "return it to stock" cannot be two statements —
-- the schema refuses the intermediate state, which is the point.
--
-- `status = 'active'` IN THE WHERE, the section 4.4 shape applied to a third column:
-- two managers pressing at once produce ONE winner and one pgx.ErrNoRows, with no
-- read-then-write window. A second press matches nothing, so "already off the wall"
-- is distinguishable from "just taken off" rather than silently re-writing the row.
--
-- 🔴 IT IS NOT A RETIREMENT AND MUST NOT BECOME ONE. retired_at and replaced_by are
-- untouched: this plaque is going back in the box to be mounted somewhere else, not
-- leaving service. The audit answer "when did this plaque leave the wall for good"
-- belongs to RetireTagForReplacement and stays there.
--
-- last_ctr IS NOT TOUCHED, so 00013's tags_counter_monotonic trigger never fires —
-- it is armed only on a BACKWARDS move (RetireTagForReplacement carries the same
-- note, and the same earlier proposal would have refused this statement too).
UPDATE tags
SET location_id = NULL,
    status = 'unassigned'
WHERE tenant_id = @tenant_id
  AND uid = @uid
  AND status = 'active'
RETURNING uid, tenant_id, location_id, last_ctr, status, retired_at, replaced_by, created_at, encoded_at;

-- name: CountTenantPlaques :one
-- HOW MANY PLAQUES THIS BUSINESS HAS, AND HOW MANY OF THEM A TAP CAN ACTUALLY USE.
--
-- IT EXISTS FOR ONE SENTENCE ON ONE SCREEN (M7-03 phase B): the panel's landing
-- section could not tell "a quiet day" apart from "this business has never been
-- able to record anything", so it told a customer on their first afternoon to pick
-- another day. Answering that needs a fact about the BUSINESS, and the day query
-- next door only knows about the day.
--
-- 🔴 THREE COUNTS RATHER THAN ONE, BECAUSE "CANNOT RECORD" HAS THREE CAUSES AND
-- THEY NEED THREE DIFFERENT SENTENCES. 00013's four statuses split them: nothing
-- loaded at all, loaded but still in the box ('unassigned'), and every plaque out
-- of service ('retired' or 'lost'). A single "no plaque works" count would tell a
-- manager with three in a drawer that Tappa had sent nothing, and would tell a
-- business whose last plaque was retired that its replacement is in the box.
-- in_stock is counted rather than inferred from loaded - in_service for exactly
-- that reason: the leftover is retired and lost, which is a third thing.
--
-- 🔴 `status = 'active'` IS NOT A SYNONYM FOR "HAS A WALL" AND THAT IS WHY IT IS
-- THE PREDICATE. It is the same test the tap path applies (section 5 row 1: lost,
-- retired and unassigned all reject), so the screen's claim "no tap can be recorded
-- yet" is derived from the condition that would actually reject the tap rather than
-- from a second opinion about it. 00013's tags_active_requires_location makes the
-- wall implied by it.
--
-- 🔴 NO uid, NO location_id, NO aes_key_ref -- SEE THIS FILE'S HEADER. The caller
-- needs two integers and a query that returned rows would put a plaque identifier
-- into template data for a screen that renders none of it.
--
-- 🔴 COST, MEASURED -- AND IT IS **NOT** AN INDEX-ONLY SCAN. `status` is not in
-- tags_tenant_idx (tenant_id, location_id), so the two FILTERs force the heap. This
-- line first read "three counts over tags_tenant_idx", which implies index-only and
-- is the SAME MISTAKE this file already carries a correction for on ListTagLastSeen.
--
-- EXPLAIN (ANALYZE, BUFFERS) as tappa_app with app.tenant_id set, 5 runs, load
-- 2.6-4.1, 2026-08-14. The table held 40,544 rows across 34,545 tenants (12 MB); the
-- tenant asked for was the seeded KF, with 15 of them:
--
--   Aggregate <- Result (One-Time Filter: the RLS policy) <- Bitmap Heap Scan on tags
--     <- Bitmap Index Scan on tags_tenant_idx
--   Heap Blocks: exact=5   Buffers: shared hit=8   (3 index + 5 heap)
--   Execution Time: 0.209 / 0.217 / 0.232 / 0.358 / 1.433 ms
--
-- The scanned set is still the size of ONE customer's estate -- tens of plaques, not
-- thousands -- so the heap access is five pages rather than a table scan. What is
-- being recorded here is that it IS heap access, at that tenant size and that row
-- count, and not a claim that it is free.
--
-- 🔴 ready_to_mount IS THE FOURTH COUNT AND in_stock IS NOT ITS SYNONYM (M10 F0-6,
-- second round). AssignTagToLocation refuses an unassigned row with no encoded_at,
-- so "in the box" and "can go on a wall" diverge exactly on the rows a failed encode
-- round leaves behind. A screen that printed in_stock beside the words "ready to
-- mount" was promising a mount the statement would refuse. in_stock is kept, because
-- "no plaque is on a wall, but some are in the box" is still the right STATE; the
-- number a sentence calls "ready" is this one. Same predicate as the bind, so the
-- count and the refusal cannot disagree.
SELECT count(*) FILTER (WHERE g.status = 'active')::bigint     AS in_service,
       count(*) FILTER (WHERE g.status = 'unassigned')::bigint AS in_stock,
       count(*) FILTER (WHERE g.status = 'unassigned'
                          AND g.encoded_at IS NOT NULL)::bigint AS ready_to_mount,
       count(*)::bigint                                        AS loaded
FROM tags g
WHERE g.tenant_id = @tenant_id;

-- ============================================================================
-- THE ENCODE SIDE (M8-05 FAZ B2c-2a, migration 00022). ADR 0017 §5.1: the row is
-- written at step 3, BEFORE the chip's first irreversible command, and marked at
-- step 9, after the chip has taken its keys.
--
-- 🔴 THE HEADER OF THIS FILE SAYS "THERE IS NO INSERT HERE, AND THAT IS THE
-- DECISION, NOT AN OMISSION", AND THE STATEMENT BELOW ENDS THAT. The sentence was
-- about the PANEL and it stays true of the panel: a manager still cannot create a
-- plaque, and the list/bind/unbind/retire vocabulary above is unchanged. What
-- changes is that Tappa's own encode endpoint now has a statement, because ADR
-- 0017 §3.1 measured the role question closed: the encode flow is an HTTP
-- endpoint, internal/db/pool.go refuses an owner/superuser/BYPASSRLS DSN in
-- production, so the loader connects as tappa_app like everything else.
--
-- 🔴 AND THIS IS THE FIRST INSERT OVER `tags` IN db/queries, because two shipped
-- comments rest on its absence and both expire here.
--
-- ⚠️ THE MEASUREMENT PRINTED HERE WAS SELF-FALSIFYING AND IS NOW DATED AS THE
-- HISTORICAL READING IT IS (audit, 2026-08-24). It read:
--
--     grep -c "INSERT INTO tags" db/queries/*.sql   ->  0 on every one of the
--                                                       17 files (2026-08-24)
--
-- That was true of the tree BEFORE this change set and it was written INTO THE
-- FILE THAT MAKES IT FALSE, in the present tense, with today's date beside it. Run
-- now, the same command answers `db/queries/tags.sql:2` across the same 17 files --
-- the two hits being this statement and MarkTagEncoded's neighbour below. A
-- measurement that its own diff refutes has to say WHICH TREE it measured:
--
--     BEFORE this change set (2026-08-24) ... 0 hits across 17 files
--     AFTER  this change set ................ 2 hits, both in this file
--
--   * 00013 Part 3: "STILL NOT REACHABLE FROM THE APPLICATION ... db/queries has
--     NO INSERT over `tags` ... That protection does NOT expire with the next
--     round ... it expires the day a loader or runbook writes one." This is that
--     day. 00013 also inverted the guardrail on the same day it wrote that
--     sentence (sys:tag-not-active now demands `active` instead of listing the
--     bad statuses), which is what makes today's `unassigned` row refuse a tap on
--     its own rather than by luck.
--   * 00013 Part 2 declined to revoke tappa_app's TABLE-WIDE INSERT with the note
--     "the day a loader writes plaques through the application role, this line is
--     what has to be revisited". Backlog T16 is that item; 00022 restates it and
--     neither closes it. What bounds it today: the value crossing the boundary is
--     the 44-byte KEK envelope, never the plain key (ADR 0017 §3.1), and
--     aes_key_ref is not on any UPDATE grant, so it is write-ONCE.
-- ============================================================================

-- name: InsertUnassigned :one
-- STEP 3: the row, written before the chip is touched.
--
-- 🔴 WHY IT IS SAFE TO WRITE A ROW FOR A CHIP THAT IS NOT YET PERSONALISED, and
-- it is the whole reason the order is this way round (ADR 0017 §5.2). The two
-- half-write modes are NOT symmetric:
--   row, no chip -> a dead inventory row. status='unassigned', location_id NULL,
--                   so it is not on a wall and CLAUDE.md §5 row 1 rejects any tap
--                   on it. The wrapped key is still ours, so the SAME key can be
--                   driven onto the chip on a second attempt. Recoverable.
--   chip, no row -> a chip carrying a key that exists NOWHERE. It cannot be
--                   authenticated, re-keyed or verified again. Permanently scrap,
--                   and a §4.7 key-management loss.
-- So the row goes first. What the row means afterwards is "we intended to encode
-- this", which is exactly why 00022 adds encoded_at and why MarkTagEncoded below
-- exists.
--
-- 🔴 status IS THE LITERAL 'unassigned' AND NEVER 'active'. Two independent
-- reasons, and the second is structural rather than a matter of care: an 'active'
-- row would show a boxed plaque as in service on the panel's plaque list (the
-- M8-05 card's own trap), AND it would violate 00013's
-- tags_active_requires_location, because a plaque that has just been encoded is
-- not on anybody's wall yet. The schema refuses the mistake; this literal means
-- the flow never asks it to.
--
-- 🔴 location_id IS WRITTEN AS AN EXPLICIT NULL RATHER THAN OMITTED. Omitting it
-- would be a silent reliance on a DEFAULT that does not exist -- 00004 declares
-- `location_id uuid` with no default, and 00013's
-- tags_unassigned_has_no_location requires the value to be NULL for this status
-- anyway. Writing it out means the statement says what the constraint demands
-- instead of arriving at it by accident, and it keeps the column list and the
-- VALUES list the same length, which is what cmd/tappa/insertscope_test.go can
-- line up.
--
-- @tenant_id IS A NAMED VALUE, NOT AN IMPLICIT ONE, and that is CLAUDE.md §4.5's
-- belt beside RLS's braces. The braces are real: the tags policy carries WITH
-- CHECK as well as USING (00004), tappa_app is NOBYPASSRLS, so a row stamped with
-- ANOTHER tenant's id is refused. What WITH CHECK cannot do is notice that the
-- statement never said which tenant it meant -- tags.tenant_id is NOT NULL with
-- no default, so an INSERT that omits it does not "land in the session's tenant",
-- it FAILS with a not-null violation. cmd/tappa/insertscope_test.go asserts
-- exactly this shape across the whole of db/queries, and internal/encode's Rows
-- port carries the same note for its implementer.
--
-- 🔴 A DUPLICATE uid MUST FAIL, AND IT DOES -- uid is the PRIMARY KEY (00004), so
-- a second INSERT for one chip answers 23505 rather than overwriting. That is the
-- required behaviour on both sides: Rows.InsertUnassigned's contract says "It
-- must fail rather than overwrite", and ADR 0017 §6 md. 12 counts the cost of the
-- alternative -- uid is GLOBAL and public (printed on the plaque, in the tap URL),
-- so an overwrite would let one round destroy another tenant's plaque row. The
-- same md. 12 records the axis this statement does NOT close: 23505 on a uid the
-- caller cannot SELECT is a cross-tenant existence oracle, and today the only
-- cleanup for an occupied uid is tappa_owner by hand.
--
-- 🔴 @app_key_ref IS THE SECOND WRAPPED KEY, WRITTEN IN THE SAME INSERT (ADR 0018,
-- migration 00023). It is the KEK-GCM envelope of NTAG 424 DNA application key 0
-- (the AppMasterKey), the twin of aes_key_ref (key 1). It travels IN as a bound
-- parameter and is the SARMALI (wrapped) value -- the 44-byte envelope, NEVER the
-- plain key, which is never in a log, a query or the repo (CLAUDE.md §4.7). It is
-- written HERE, beside aes_key_ref, and never by a later UPDATE, because ADR 0017
-- §5.2 puts the row before the chip: "row, no chip" is recoverable, "chip, no row"
-- is a permanent §4.7 loss, so both envelopes are in the DB before step 8 touches
-- the chip. The column is NULLABLE (00023-öncesi rows were born without it), so a
-- nil []byte here means "no key 0 minted yet" -- which is what the encode driver
-- passes until FAZ B wires the step-8 mint. It is deliberately NOT in RETURNING,
-- for aes_key_ref's reason (this file's header): a wrapped key does not travel back
-- out through a query result.
INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
RETURNING uid, created_at;

-- name: MarkTagEncoded :one
-- STEP 9: the chip took its keys, so stamp the row.
--
-- 🔴 coalesce() MAKES IT IDEMPOTENT AT THE STATEMENT LEVEL, which is what lets a
-- retry be a retry. A second call writes the STORED timestamp back over itself,
-- so it returns the FIRST time rather than a new one -- the answer to "when was
-- this chip personalised" cannot drift because somebody pressed the button twice
-- or a proxy replayed a request. It also lands exactly on the one UPDATE
-- 00022's tags_encoded_at_write_once permits without firing (value -> SAME value;
-- 00011's BOUNDARY 2: a guard that fires on a duplicate makes the caller report
-- failure for work that succeeded).
--
-- THE TRIGGER IS THE BELT AND THIS coalesce IS THE BRACE, not the other way
-- round. This statement is one writer; the trigger binds EVERY writer including
-- tappa_owner, which no REVOKE can reach. A hand-written UPDATE at a psql prompt
-- gets 23001; this statement gets a no-op.
--
-- 🔴 THE TIME IS THE DATABASE'S now(), NEVER A CALLER-SUPPLIED TIMESTAMP, and the
-- precedent is not a preference: audit_log.at and transactions.created_at are
-- server-side for the same reason (a clock-skewed phone, or a malicious one,
-- must not be able to backdate a record). ADR 0017 §2.2 says to assume the phone
-- in this flow is compromised, which makes the point concrete rather than
-- theoretical -- and CLAUDE.md §6 fixes the type: timestamptz, UTC, converted to
-- local only when it is rendered.
--
-- now() AND NOT clock_timestamp(): now() is the TRANSACTION's start time, so if
-- this statement ever shares a transaction with another write, both carry the
-- same instant. Nothing here needs sub-transaction resolution, and a stable value
-- is the easier one to reason about in an audit.
--
-- THE EXPLICIT tenant_id PREDICATE IS §4.5's BELT, and on this table it does real
-- work rather than decorating: uid is a GLOBAL primary key and it is PUBLIC, so
-- without the predicate the statement's scope would be "any plaque in the world
-- with this uid" and only RLS would narrow it. With it, the statement says what
-- it means even on a code path where the tenant GUC was never set.
--
-- 🔴 ZERO ROWS MEANS "NO SUCH PLAQUE IN THIS TENANT" (pgx.ErrNoRows) AND NOT
-- "ALREADY ENCODED". The distinction matters because the obvious alternative --
-- `WHERE ... AND encoded_at IS NULL` -- would collapse the two: a retry would
-- look identical to a uid that belongs to somebody else, and a caller that
-- treated ErrNoRows as "fine, it was already done" would then swallow the second
-- case silently. Here a retry SUCCEEDS and returns the original timestamp, so
-- ErrNoRows keeps exactly one meaning.
UPDATE tags
SET encoded_at = coalesce(encoded_at, now())
WHERE uid = @uid AND tenant_id = @tenant_id
RETURNING uid, encoded_at;

-- name: LockSandboxPlaque :one
-- The sandbox's simulated tap holds the plaque it touches from the read of its counter to the end
-- of the write's transaction (M11 API-11 fix 1). A simulation mints the chip's NEXT read --
-- last_ctr+1 -- and the atomic advance then judges it (CLAUDE.md §4.4); two simulations of one
-- plaque that read the counter at once both mint the same read, and the second advance refuses
-- it: a recorded reject that no chip would have produced. Measured before this lock: an own tap and
-- a group tap of one plaque at once rejected one in four rounds -- the own path's location lock
-- does not cover a group tap, which never locks the PEER's venue (ADR 0016 §2: no query in the
-- peer's context). The key is the plaque's uid, which the simulation derives without reading the
-- peer's rows (internal/sandbox/plaque.go), namespaced so it never meets LockEmployeeForTap's or
-- another key's string. A hash collision serialises two simulations; it never mixes their data.
--
-- THE ORDER is location (an own venue's, FOR NO KEY UPDATE) -> this lock -> the plaque's row (the
-- advance) -> the person's lock (Record): no simulation takes this lock after a later one in that
-- list, so it adds no cycle. The lock is taken in the SELECT list over the caller's own tenant row
-- (the belt -- audit.sql's LockAPIDeactivationBudget shape): a context in which that row is not visible
-- returns no row and takes no lock, which the caller treats as a failure.
SELECT t.id,
       (pg_advisory_xact_lock(hashtextextended('sandbox-plaque:' || sqlc.arg(uid)::text, 0)) IS NULL)::boolean AS unlocked
FROM tenants t
WHERE t.id = @tenant_id;
