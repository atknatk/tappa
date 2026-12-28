-- hrsettings.sql -- head office's HR settings screen (M17-24; docs/plan/m17-ik.md M17-24, ADR 0052 Ç7; migration
-- 00144): the business's public holidays, its six leave types' numbers and its HR parameters. The reader and the
-- materialiser of the two configuration tables are M17-22's (leave.sql: ListLeaveTypes, GetHRSettings, the two
-- *Preset inserts); this file holds the screen's writers and the holiday reads.
--
-- TENANT SCOPE (CLAUDE.md §4.5, belt and braces): every statement names the business itself, although RLS is on.
--
-- A HOLIDAY IS A DATE, NOT AN INSTANT (HR-REF §3.4/17): holiday_date is a `date` and travels as one -- Go reads it as
-- workweek.Date, never through a timestamptz, so no zone can move it by a day.
--
-- A HOLIDAY KEEPS ITS DAY (00144's public_holidays_keep_their_day, and tappa_app has no UPDATE on holiday_date): the
-- edit writes name, kind and paid; a removal writes deleted_by (deleted_at is the trigger's). No statement here names
-- holiday_date in a SET.
--
-- ONE LIVE HOLIDAY A DAY: the unique index public_holidays_live_date_key is PARTIAL (WHERE deleted_at IS NULL). Both
-- inserts name it as their ON CONFLICT target, predicate included -- an inference without the predicate does not match
-- a partial index and the insert fails 42P10.

-- name: ListPublicHolidays :many
-- The business's live holidays in [@from_day, @through_day] (both inclusive), in date order: the screen's year. The
-- bounds are bare parameters (CLAUDE.md §6).
SELECT h.id, h.holiday_date, h.name, h.kind, h.paid
FROM public_holidays h
WHERE h.tenant_id = @tenant_id
  AND h.deleted_at IS NULL
  AND h.holiday_date >= @from_day::date
  AND h.holiday_date <= @through_day::date
ORDER BY h.holiday_date, h.id;

-- name: InsertPublicHoliday :one
-- One holiday the screen adds. A live holiday on the same day already: NO ROW (pgx.ErrNoRows), which the caller answers
-- 409 -- the partial unique index decides, so two concurrent adds of one day cannot both land. created_by is the
-- transaction's actor (00144's actor belt).
INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
VALUES (@tenant_id, @holiday_date::date, @name, @kind, @paid, @created_by)
ON CONFLICT (tenant_id, holiday_date) WHERE deleted_at IS NULL DO NOTHING
RETURNING id;

-- name: SeedPublicHoliday :execrows
-- One day of "Seed Malta holidays for YYYY" (HR-REF §3.2.9), the caller's loop over the preset's year in one
-- transaction; the rows written are the count the screen reports. IDEMPOTENT: a day already live keeps its row as it
-- is (name, kind and paid untouched); a removed holiday is not live, so seeding the year brings it back as a new row.
INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
VALUES (@tenant_id, @holiday_date::date, @name, @kind, @paid, @created_by)
ON CONFLICT (tenant_id, holiday_date) WHERE deleted_at IS NULL DO NOTHING;

-- name: LockPublicHoliday :one
-- One live holiday by id, locked for its edit or removal: the values the edit compares (an unchanged edit writes
-- nothing) and the date the trail names. A removed or unknown holiday: no row.
SELECT h.holiday_date, h.name, h.kind, h.paid
FROM public_holidays h
WHERE h.tenant_id = @tenant_id
  AND h.id = @id
  AND h.deleted_at IS NULL
FOR UPDATE;

-- name: UpdatePublicHoliday :execrows
-- A holiday's name, kind and paid -- never its date (the file's header).
UPDATE public_holidays
SET name = @name, kind = @kind, paid = @paid
WHERE tenant_id = @tenant_id
  AND id = @id
  AND deleted_at IS NULL;

-- name: RemovePublicHoliday :execrows
-- A soft removal: deleted_by is the transaction's actor (00144's actor belt); deleted_at is the trigger's.
UPDATE public_holidays
SET deleted_by = @deleted_by
WHERE tenant_id = @tenant_id
  AND id = @id
  AND deleted_at IS NULL;

-- name: LockLeaveType :one
-- One type row of the business, locked for its change (the materialiser has written it in the same transaction). The
-- day counts are NULL on every type but sick and maternity (00144's leave_types_days_on_limited_types).
SELECT t.requires_approval, t.active, t.full_pay_days, t.half_pay_days
FROM leave_types t
WHERE t.tenant_id = @tenant_id
  AND t.code = @code
FOR UPDATE;

-- name: UpdateLeaveType :execrows
-- One type row's numbers. The caller passes NULL day counts for an unlimited type (00144's CHECK).
UPDATE leave_types
SET requires_approval = @requires_approval,
    active = @active,
    full_pay_days = sqlc.narg(full_pay_days)::smallint,
    half_pay_days = sqlc.narg(half_pay_days)::smallint
WHERE tenant_id = @tenant_id
  AND code = @code;

-- name: LockHRSettings :one
-- The business's HR parameters, locked for their change (the materialiser has written the row in the same transaction).
SELECT h.leave_divisor, h.weekly_off_cap, h.annual_default_days, h.badge_amber_days, h.holiday_credit
FROM hr_settings h
WHERE h.tenant_id = @tenant_id
FOR UPDATE;

-- name: UpdateHRSettings :execrows
-- The business's HR parameters. They are dateless (M17-20 choice 10): a change reaches every week that is not locked.
UPDATE hr_settings
SET leave_divisor = @leave_divisor,
    weekly_off_cap = @weekly_off_cap,
    annual_default_days = @annual_default_days,
    badge_amber_days = @badge_amber_days,
    holiday_credit = @holiday_credit
WHERE tenant_id = @tenant_id;

-- name: CountPendingLeaveByType :many
-- How many of the business's records wait for a decision, by type: the screen's "they stay pending" count beside a
-- type whose approval is turned off (M17-24 choice 4 -- turning approval off writes no decision). Pending is derived,
-- never read from born_status alone: live (the anti-join), not approved, and born pending or submitted. HEAD OFFICE
-- ALONE asks it (internal/domain/leave settings.go, ActLeaveSettings): head office's view of a record does not look
-- at a unit (M17-22's view.go), so the business-wide count is exactly what its view holds. No LIMIT (M17-20's Bedel).
SELECT r.type_code, count(*)::integer AS pending
FROM leave_records r
WHERE r.tenant_id = @tenant_id
  AND NOT EXISTS (SELECT 1 FROM leave_steps AS x WHERE x.tenant_id = r.tenant_id AND x.step IN ('rejected', 'cancelled') AND x.record_id = r.id)
  AND NOT EXISTS (SELECT 1 FROM leave_steps a WHERE a.tenant_id = r.tenant_id AND a.record_id = r.id AND a.step = 'approved')
  AND (r.born_status = 'pending'
       OR EXISTS (SELECT 1 FROM leave_steps s WHERE s.tenant_id = r.tenant_id AND s.record_id = r.id AND s.step = 'submitted'))
GROUP BY r.type_code
ORDER BY r.type_code;
