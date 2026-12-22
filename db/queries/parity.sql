-- M17-32 (ADR 0052 K1, K2, §6; ADR 0053 §2.6): the parity path's reads. The algorithm is M17-27's pure engine
-- (internal/domain/parity); internal/domain/ledger asks the switch once per request and, when it is on, reads the
-- hours through these statements instead of the chain's (ListWorkedShiftEvents and its two siblings).

-- name: ListCountablePunches :many
-- THE COUNTABLE SET (FD-10), ONE STATEMENT: every punch that may enter a parity day of the request.
--
-- 🔴 IT IS A READ AND ONLY A READ (§4.3): no total is stored; internal/domain/ledger recomputes on every view.
--
-- THE COLUMNS ARE ListWorkedShiftEvents' OWN, IN ITS ORDER, PLUS t.id AND t.direction_source. internal/domain/ledger
-- maps each row onto a store.ListWorkedShiftEventsRow field by field (countableRow) so the same events() names the
-- venue and resolves the shift for the lateness column; the engine orders two punches at one instant by t.id and the
-- review warnings read direction_source. Everything ListWorkedShiftEvents' block says about what is NOT selected
-- (no gps_lat, gps_lng, source_ip, policy_context, entered_by -- section 4.7) and about the LEFT JOINs (section 4.6)
-- holds here.
--
-- WHAT IS IN THE SET, IN THE STATEMENT (choice 3):
--   * a voided record is never read (M17-29's transaction_voids, the anti-join) -- in no total and no raw count;
--   * reject and ignored carry no direction (00014), so `t.type IS NOT NULL` leaves them out; practice is left out;
--   * a pending and a refused flag ARE read: the engine puts them in the raw and pending counts, never in the total
--     (the caller's class from the verdict and the review).
--
-- THE WINDOW IS THE CALLER'S ±24 h WIDENING (HR-REF §4.3.2/1): from_at is the range's first local midnight minus
-- 24 h, until_at its last plus 24 h; the engine drops the buckets outside the range. Bounds are bare parameters
-- (CLAUDE.md §6, API-8). employee_ids NULL reads every person; a list narrows to them (My hours, /v1's page).
--
-- THE SCOPE (M17-04, choice 3): ListWorkedShiftEvents' predicate -- the punch's venue AND the person's profile venue
-- in the view -- inside the statement, before the LIMIT. A holding peer's row (location_id NULL) is head office's.
--
-- TENANT SCOPE (§4.5): the explicit predicate beside RLS; every JOIN restates tenant_id.
--
-- ORDERED BY (employee_id, occurred_at, id) and LIMITed one past ReportEventCap: a cut person is a floor, never a
-- total (ADR 0046 §3, readLimit/truncatedBy).
--
-- THE PLAN (M17-37, M17-32's named cost): EXPLAIN (ANALYZE, BUFFERS) of the GENERIC plan -- PREPARE with bare
-- parameters, plan_cache_mode = force_generic_plan (the API-8 method) -- 2026-12-22, after ANALYZE, on M17-33's
-- throwaway test database (the seed's reading follows), its largest business: 24 000
-- directed rows over ten days, the widened window returning 12 000, employee_ids NULL, scope all, row_limit 20 001;
-- transaction_voids held 68 rows in all. Two runs: an Index Scan on transactions_tenant_occurred_idx with the type,
-- practice, people and scope predicates as its Filter, the four left joins probed per row (e and l by their
-- id_tenant keys, rv by transaction_reviews_tenant_idx on (tenant_id, transaction_id), d by departments_tenant_idx
-- with the id as a Join Filter; re-read 2026-12-22, 138.8 ms), a Nested Loop
-- Anti Join whose inner side is a Seq Scan on transaction_voids run once PER ROW (loops=12 000, 68 rows each), then
-- a quicksort of the ORDER BY (about 2 MB); 131.5 / 118.7 ms, against ListWorkedShiftEvents' 21 ms for the same
-- rows on the same day (that statement's index yields its order and its voids scan runs once). One observation: it
-- names the shape, not a property; a larger voids table is expected to move the inner side to
-- transaction_voids_one_per_record -- not measured here. No index is added on it.
-- THE SEED (re-read 2026-12-22, M17-37 gate 4): the seeded day could be simulated once scripts/seed.sh's second
-- step (seedkeys) had run -- the earlier 500 was a database loaded from seed.sql alone, which newSeedFlow now
-- refuses by name. Same method, both GENERIC and CUSTOM (force_custom_plan), as tappa_app under the tenant's
-- context, after ANALYZE: the KF tenant held 106 rows (seed.sql plus this machine's simulated days), the window
-- returned 78, no voids, no reviews. Generic, three runs: an Index Scan on transactions_tenant_occurred_idx (tenant
-- and range as its Index Cond), employees hashed once (a Hash Right Join), the other three joins and the voids
-- anti-join probed per row (loops=78), a quicksort;
-- shared hit 193, 1.40 / 1.20 / 1.20 ms. Custom: a Seq Scan of the table, hash joins, the voids side once under a
-- Materialize; shared hit 18, 0.70 / 0.55 / 0.62 ms, planning 1.5 ms. At this size the times say nothing about
-- scale (the throwaway reading above does); the seed answers the statement in the same shape.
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
       d.overnight   AS department_overnight,
       t.id,
       t.direction_source
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
LEFT JOIN employees   e ON e.tenant_id = t.tenant_id AND e.id = t.employee_id
LEFT JOIN locations   l ON l.tenant_id = t.tenant_id AND l.id = t.location_id
LEFT JOIN departments d ON d.tenant_id = t.tenant_id AND d.id = t.department_id
WHERE t.tenant_id = @tenant_id
  AND t.type IS NOT NULL
  AND NOT t.practice
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)
  AND t.occurred_at >= @from_at
  AND t.occurred_at <  @until_at
  AND (sqlc.narg('employee_ids')::uuid[] IS NULL OR t.employee_id = ANY(sqlc.narg('employee_ids')::uuid[]))
  AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
ORDER BY t.employee_id, t.occurred_at, t.id
LIMIT sqlc.arg('row_limit')::int;

-- name: ListCountablePeople :many
-- GET /v1/timesheets' page on the parity path (ADR 0046): at most page_size employees, in id order after the cursor,
-- among those with a countable punch in [from_at, to_at) -- the caller passes the punches' widened window, so a
-- business day's after-midnight punch pages its person -- ListTimesheetShiftEvents' page CTE with the countable set's
-- predicates (no void, no practice, a direction). The punches themselves are then read by
-- ListCountablePunches over the widened window for exactly these people. /v1 has no branch view (the key is the
-- business's), so the statement carries no scope.
SELECT DISTINCT p.employee_id::uuid AS employee_id
FROM transactions p
WHERE p.tenant_id = @tenant_id
  AND p.employee_id IS NOT NULL
  AND p.type IS NOT NULL
  AND NOT p.practice
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = p.id)
  AND p.occurred_at >= @from_at
  AND p.occurred_at <  @to_at
  AND (sqlc.narg('after_employee')::uuid IS NULL OR p.employee_id > sqlc.narg('after_employee')::uuid)
ORDER BY 1
LIMIT sqlc.arg('page_size')::int;
