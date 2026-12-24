-- retention.sql -- M16-63 (Q13's preparation): what a retention period WOULD reach, counted and nothing else.
--
-- EVERY STATEMENT HERE IS A SELECT and the package that calls them (internal/domain/retention) has no write path: its
-- source scan holds this file to SELECT-only statements with no write verb, and its two names to the package's store
-- allow-list. Nothing in this file deletes, anonymises or writes a value; the periods are not decided (Q13) and no
-- constant names one -- the day count is the caller's argument.
--
-- THE DEFINITION (the M16-63 card; deploy/README.md's dry-run block counts the same five, per business):
--   a LEFT person   status = 'deactivated' and termination_date before the cutoff, the cutoff being the clock's date in
--                   the business's zone (tenants.timezone) minus after_days;
--   UNDATED archive status = 'deactivated' and termination_date IS NULL -- 00124 added the column with no backfill and
--                   00137 stamps it only on later transitions, so everyone archived before 00137 is here. No date is
--                   inferred (deactivated_at is no fallback: 00016 has undated rows); the erasure card decides them;
--   personal rows   the left people's employee_personal_details rows with at least one of the ten value columns filled
--                   (greetings_enabled has a default and is not a value);
--   leave records   the left people's leave_records rows, and leave steps: those records' leave_steps rows.

-- MarkRetentionReadOnly makes the transaction read-only. It is the first statement of the package's one transaction
-- after WithTenant's tenant context (readOnlyTenant): switching a transaction to read-only after its first query is
-- allowed (only the other way is refused), and every write after it is refused with 25006.
-- name: MarkRetentionReadOnly :exec
SELECT pg_catalog.set_config('transaction_read_only', 'on', true);

-- CountRetentionReach is one business's five figures. The business's own row gives the cutoff; a business the
-- context cannot see gives no row (pgx.ErrNoRows), never zeros.
-- name: CountRetentionReach :one
SELECT
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.status = 'deactivated'
        AND e.termination_date < c.cutoff)::bigint AS left_people,
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.status = 'deactivated'
        AND e.termination_date IS NULL)::bigint AS undated_archived,
    (SELECT count(*) FROM employee_personal_details p
      WHERE p.tenant_id = sqlc.arg(tenant_id)
        AND p.employee_id IN (SELECT e.id FROM employees e
                               WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.status = 'deactivated'
                                 AND e.termination_date < c.cutoff)
        AND (p.nickname IS NOT NULL OR p.gender IS NOT NULL OR p.birth_date IS NOT NULL OR p.nationality IS NOT NULL
             OR p.id_card_number IS NOT NULL OR p.passport_number IS NOT NULL OR p.address IS NOT NULL
             OR p.phone_primary IS NOT NULL OR p.phone_secondary IS NOT NULL OR p.greeting_language IS NOT NULL))::bigint
        AS personal_rows,
    (SELECT count(*) FROM leave_records r
      WHERE r.tenant_id = sqlc.arg(tenant_id)
        AND r.employee_id IN (SELECT e.id FROM employees e
                               WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.status = 'deactivated'
                                 AND e.termination_date < c.cutoff))::bigint AS leave_records,
    (SELECT count(*) FROM leave_steps s
       JOIN leave_records r ON r.tenant_id = s.tenant_id AND r.id = s.record_id
      WHERE s.tenant_id = sqlc.arg(tenant_id)
        AND r.employee_id IN (SELECT e.id FROM employees e
                               WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.status = 'deactivated'
                                 AND e.termination_date < c.cutoff))::bigint AS leave_steps
FROM (SELECT ((sqlc.arg(now)::timestamptz AT TIME ZONE t.timezone)::date - sqlc.arg(after_days)::int) AS cutoff
        FROM tenants t
       WHERE t.id = sqlc.arg(tenant_id)) AS c;
