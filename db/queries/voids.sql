-- voids.sql -- M17-29 (ADR 0052 Ç3; docs/plan/m17-ik.md M17-29): a record's void, the second append-only row beside it
-- (00147's transaction_voids). Every statement carries the explicit tenant predicate beside RLS (§4.5). The reason is
-- read only by the record's history (the docket) and never by a count.

-- name: LockPunchDecision :exec
-- The record's decision key (ADR 0053 §2.4; M17-29 choice 4): a void, a review's decision and a claim's approval of
-- the same record take it, so none of them reads the other's absence and commits beside it (a write skew). Taken
-- before the tap's person lock in every path that takes both; the tap never takes this namespace. A batch takes its
-- keys in the transaction ids' byte order.
SELECT pg_advisory_xact_lock(hashtextextended('punch-decision:' || sqlc.arg('tenant_id')::uuid::text || ':' || sqlc.arg('transaction_id')::uuid::text, 0));

-- name: ReadVoidTarget :one
-- What the void's gates read about a record, under its decision key (M17-29 choice 3): its person, its venue and its
-- business-day anchor (the scope's two facts), whether it is a holding peer's row, its verdict, channel, writer and
-- practice bit (the not-voidable classes and the pending flag's decision class), whether it is already voided, and
-- whether it carries a decision (a `flag` without one is pending). No evidence column. Another business's id, or none,
-- is no row.
SELECT t.employee_id, t.location_id, t.business_day_start, t.occurred_at, t.type, t.channel, t.verdict, t.practice,
       t.entered_by, (t.site_tenant_id IS NOT NULL)::boolean AS peer_venue,
       EXISTS (SELECT 1 FROM transaction_voids v
                WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)::boolean AS voided,
       EXISTS (SELECT 1 FROM transaction_reviews r
                WHERE r.tenant_id = @tenant_id AND r.transaction_id = t.id)::boolean AS reviewed
FROM transactions t
WHERE t.tenant_id = @tenant_id
  AND t.id = @id;

-- name: InsertTransactionVoid :one
-- The void. created_at is the database's (outside the grant); 00147's belt re-checks the writer, the record, the
-- holding row, the not-voidable classes, the own record and the writer's membership.
INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by)
VALUES (@tenant_id, @transaction_id, @reason, @voided_by)
RETURNING id, created_at;

-- name: IsTransactionVoided :one
-- Whether a record is voided -- a claim approval's anchor, read under the anchor's decision key (M17-29 choice 5).
SELECT EXISTS (SELECT 1 FROM transaction_voids v
                WHERE v.tenant_id = @tenant_id AND v.transaction_id = sqlc.arg('transaction_id')::uuid)::boolean AS voided;

-- name: ListTransactionVoids :many
-- The voids of a set of records, with the writer's name: the record's history line on its docket (M17-29 choice 10)
-- and the void set a reader subtracts. The caller passes ids it already read in this business; the predicate and RLS
-- keep it there.
SELECT v.transaction_id, v.reason, v.created_at, v.voided_by, a.full_name AS voided_by_name
FROM transaction_voids v
JOIN admin_users a ON a.tenant_id = v.tenant_id AND a.id = v.voided_by
WHERE v.tenant_id = @tenant_id
  AND a.tenant_id = @tenant_id
  AND v.transaction_id = ANY(sqlc.arg('transaction_ids')::uuid[])
ORDER BY v.transaction_id;
