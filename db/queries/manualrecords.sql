-- THE MANUAL RECORDS' PERIOD READ (M17-53; docs/plan/m17-ik.md M17-53 choices 1-7; ADR 0054 K-6 (b), question 11b (a2)).
--
-- A page of the business's manual records (channel = 'manual') whose occurred_at falls in [from_time, to_time) -- the
-- local days the caller asked for, as instants (ledger.RangeOf) -- each with what a connected system needs to know of it
-- NOW: its verdict, its one review's outcome, whether it is voided, whether a claim's approval wrote it. The status is
-- Go's (ledger.manualStatus), from these three facts; the statement does not decide it.
--
-- WHY A PERIOD READ AND NOT A FEED (choice 1). transactions has no commit-ordered column: created_at is DEFAULT now(),
-- the writing transaction's START, so a cursor on it skips a row whose transaction commits late. The feed's seq is a
-- per-business counter row (ADR 0028 K-13); a manual record has no event. The connected system rereads its open period
-- and matches records by id, so a record's later review or void reaches it on the next read.
--
-- THE CURSOR IS A POSITION IN (occurred_at, id) ORDER, both bounds bare parameters (CLAUDE.md §6: a coalesce() in the
-- bound turns the index condition into a filter). The first page passes after_time = from_time and after_id = the nil
-- uuid: no gen_random_uuid() value is below it, so every row at from_time itself is on the page. A row written BEHIND the
-- cursor while a reader walks is not in that walk; the next read of the period has it (choice 6's named cost).
--
-- THE SWITCH (choice 4, S3 (a)): only records written at or after M17-46's opening (opened_from) are listed -- a record
-- written before it is the connected system's under the guide's old rule, and listing it would count a correction the
-- business already typed there a second time. Whether the switch is open is asked before this statement runs; a closed
-- switch never reaches it.
--
-- OWN ONLY (choice 3; ADR 0047 OA-4): an OAuth token's read passes own_only = true and a record at a holding peer's
-- venue (site_tenant_id set) is not on its page; an API key passes false and the record is listed with its site ids --
-- the peer venue's name is holding_site_locations' (ledger, never a join here: tappa_app cannot read the peer's row).
--
-- THE EMPLOYEE IS A LEFT JOIN so a manual row with no person is listed and REFUSED in Go (ErrManualRecordShape), never
-- dropped by the join (§4.6). No manual writer produces one: 00005 lets employee_id be NULL only on reject/ignored.
--
-- 🔴 NOTHING ELSE LEAVES: no note, no review or void reason, no writer (entered_by, reviewer_id, voided_by), no trust, no
-- evidence column (a manual row has none -- 00005's NULLs, InsertManualTransaction's absent columns). Every table carries
-- an explicit tenant_id predicate on top of RLS (§4.5).
--
-- name: ListManualRecordsPage :many
SELECT t.id,
       t.employee_id,
       e.external_ref   AS employee_external_ref,
       e.employee_code  AS employee_code,
       t.location_id,
       l.external_ref   AS location_external_ref,
       l.name           AS location_name,
       t.site_tenant_id,
       t.site_location_id,
       t.type,
       t.occurred_at,
       t.created_at,
       t.verdict,
       r.outcome        AS review_outcome,
       (v.id IS NOT NULL)::boolean AS voided,
       EXISTS (SELECT 1
                 FROM punch_claim_decisions d
                WHERE d.tenant_id = @tenant_id
                  AND d.transaction_id = t.id)::boolean AS from_claim
FROM transactions t
LEFT JOIN employees e
       ON e.tenant_id = @tenant_id
      AND e.id = t.employee_id
LEFT JOIN locations l
       ON l.tenant_id = @tenant_id
      AND l.id = t.location_id
LEFT JOIN transaction_reviews r
       ON r.tenant_id = @tenant_id
      AND r.transaction_id = t.id
LEFT JOIN transaction_voids v
       ON v.tenant_id = @tenant_id
      AND v.transaction_id = t.id
WHERE t.tenant_id = @tenant_id
  AND t.channel = 'manual'
  AND NOT t.practice
  AND t.occurred_at >= @from_time::timestamptz
  AND t.occurred_at < @to_time::timestamptz
  AND (t.occurred_at, t.id) > (@after_time::timestamptz, @after_id::uuid)
  AND t.created_at >= @opened_from::timestamptz
  AND (NOT @own_only::boolean OR t.site_tenant_id IS NULL)
ORDER BY t.occurred_at, t.id
LIMIT @page_size;
