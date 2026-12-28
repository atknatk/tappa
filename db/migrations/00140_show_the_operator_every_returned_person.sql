-- 00140 -- M17-07 (user decision 2026-12-19, "Kalıcı işaret"; ADR 0052's M17-07 note item 7, ADR 0010's M17-07
-- note): the operator's billing read counts every returned person as unstamped, for good.
--
-- 00139 gave employees a permanent mark, returned_at, written once by the unarchive. The panel's preview and close
-- (db/queries/billing.sql) count "status disagrees with the stamps OR returned_at IS NOT NULL" as unstamped; this
-- file gives op_read_tenant_billing the same count, so the operator sees every person ever brought back from the
-- archive -- including after a second archive, when the stamps agree again -- until docs/backlog.md T328 bills
-- every working period. TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure holds the two paths to each other.
--
-- WHAT CHANGES, in one transaction (goose's):
--   1. tappa_opdefiner, the read's owner, gains SELECT on employees.returned_at -- one column, not a secret
--      (ADR 0021's "never" list is the key and token columns), pinned in the same change by the privilege matrix
--      (TestOperator00026_PrivilegeMatrix's employees line, privcatalog) as ADR 0021's OP-5 rule asks.
--   2. op_read_tenant_billing -- 00098's body with TWO changes: the roster CTE also reads e.returned_at, and the
--      disagreeing count ORs it in. Ticket, audit, paging and the billable count are 00098's, verbatim (00138's
--      tappa_employee_is_billable still bills the first period only). Owner, ACL, SECURITY DEFINER and search_path
--      restated as 00098 does. The query keeps no semicolon of its own and names no new PL/pgSQL variable
--      (TestOpReadTenantBilling_TheNewestMonthIsTheZonesAtAnyInstant).
-- No signature changes. No table lock but the grant's; lock_timeout first (00054's rule).
--
-- THE GUARD: the body this file replaces must be 00098's (md5 of prosrc, 00098's precedent). The Down checks it
-- replaces THIS file's body, restores 00098's byte for byte and revokes the column.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.op_read_tenant_billing(text, text, uuid, integer)'::pg_catalog.regprocedure)
       IS DISTINCT FROM 'cb5bdbca370d87655974a45a38123135' THEN
        RAISE EXCEPTION 'migration 00140 (M17-07) replaces op_read_tenant_billing (00098''s body), and it is not that body. Another change reached it first: rebase this file on it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

GRANT SELECT (returned_at) ON public.employees TO tappa_opdefiner;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_read_tenant_billing(p_session text, p_ticket text, p_tenant_id uuid,
                                              p_page_number integer)
    RETURNS TABLE (tenant_id uuid, tenant_name text, period_month date, after_signup boolean,
                   frozen boolean, period_from timestamptz, period_to timestamptz,
                   period_timezone text, plan text, first_chargeable_month date,
                   free_period boolean, employee_count integer, unstamped_employees integer,
                   unit_price numeric, currency text, amount_due numeric,
                   closed_at timestamptz, period_has_ended boolean)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
    v_page    integer;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('tenant_id', p_tenant_id,
                                              'page_number', p_page_number)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'tenant_billing'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_tenant_billing: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    v_page := greatest(1, least(coalesce(p_page_number, 1), 5));

    RETURN QUERY
        WITH scope AS (
            SELECT t.id, t.name, t.plan AS tenant_plan, t.timezone AS zone,
                   t.price_per_employee_month AS price, t.created_at AS signed_up_at,
                   date_trunc('month', t.created_at AT TIME ZONE t.timezone)::date AS signup_month,
                   date_trunc('month', clock_timestamp() AT TIME ZONE t.timezone)::date AS this_month
              FROM public.tenants AS t
             WHERE t.id = p_tenant_id
        ), months AS (
            SELECT (s.this_month - make_interval(months => (v_page - 1) * 12 + g.i))::date AS month
              FROM scope AS s, generate_series(0, 11) AS g(i)
        ), closed AS (
            SELECT b.period_month AS month, b.period_from AS from_at, b.period_to AS to_at,
                   b.timezone AS zone, b.plan AS closed_plan, b.free_period AS free,
                   b.employee_count AS billable, b.unstamped_employees AS unstamped,
                   b.unit_price AS price, b.currency AS money, b.amount_due AS amount,
                   b.closed_at AS when_closed
              FROM public.billing_periods AS b
             WHERE b.tenant_id = p_tenant_id
               AND b.period_month IN (SELECT m.month FROM months AS m)
        ), bounded AS (
            SELECT m.month,
                   public.tappa_local_month_start(m.month, s.zone) AS from_at,
                   public.tappa_local_month_start((m.month + interval '1 month')::date, s.zone) AS to_at
              FROM months AS m, scope AS s
             WHERE m.month >= s.signup_month
               AND NOT EXISTS (SELECT 1 FROM closed AS c WHERE c.month = m.month)
        ), governed AS (
            SELECT d.month, d.from_at, d.to_at,
                   public.tappa_plan_in_force(p_tenant_id, d.from_at, s.tenant_plan) AS plan
              FROM bounded AS d, scope AS s
        ), live AS MATERIALIZED (
            SELECT g.month, g.from_at, g.to_at, g.plan,
                   public.tappa_first_chargeable_month(g.plan, s.signed_up_at, s.zone) AS first_chargeable
              FROM governed AS g, scope AS s
        ), roster AS MATERIALIZED (
            SELECT e.status, e.activated_at, e.deactivated_at, e.returned_at
              FROM public.employees AS e
             WHERE e.tenant_id = p_tenant_id
        ), counted AS (
            SELECT l.month,
                   count(r.status) FILTER (WHERE public.tappa_employee_is_billable(
                       r.status, r.activated_at, r.deactivated_at, l.from_at, l.to_at))::integer AS billable
              FROM live AS l
              LEFT JOIN roster AS r ON true
             GROUP BY l.month
        ), disagreeing AS (
            SELECT (count(*) FILTER (WHERE public.tappa_employee_lifecycle_status(
                       r.activated_at, r.deactivated_at) <> r.status
                   -- M17-07 (00139, 00140): a person ever brought back from the archive, for good -- the
                   -- operator's view of the archive-unarchive lever, also after a second archive
                   -- (db/queries/billing.sql's two twins).
                   OR r.returned_at IS NOT NULL))::integer AS n
              FROM roster AS r
        )
        SELECT s.id, s.name, m.month,
               c.month IS NOT NULL OR l.month IS NOT NULL,
               c.month IS NOT NULL,
               coalesce(c.from_at, l.from_at),
               coalesce(c.to_at, l.to_at),
               CASE WHEN c.month IS NOT NULL THEN c.zone WHEN l.month IS NOT NULL THEN s.zone END,
               CASE WHEN c.month IS NOT NULL THEN c.closed_plan WHEN l.month IS NOT NULL THEN l.plan END,
               CASE WHEN l.month IS NOT NULL THEN l.first_chargeable END,
               coalesce(c.free, l.month < l.first_chargeable),
               coalesce(c.billable, n.billable),
               CASE WHEN c.month IS NOT NULL THEN c.unstamped WHEN l.month IS NOT NULL THEN u.n END,
               CASE WHEN c.month IS NOT NULL THEN c.price WHEN l.month IS NOT NULL THEN s.price END,
               c.money,
               CASE WHEN c.month IS NOT NULL THEN c.amount
                    WHEN l.month IS NOT NULL
                    THEN public.tappa_billing_amount_due(l.month < l.first_chargeable, s.price, n.billable)::numeric(12, 2) END,
               c.when_closed,
               CASE WHEN c.month IS NOT NULL THEN true WHEN l.month IS NOT NULL THEN l.to_at <= clock_timestamp() END
          FROM scope AS s
          CROSS JOIN months AS m
          LEFT JOIN closed AS c ON c.month = m.month
          LEFT JOIN live AS l ON l.month = m.month
          LEFT JOIN counted AS n ON n.month = m.month
          CROSS JOIN disagreeing AS u
         ORDER BY m.month DESC;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) TO tappa_operator;

-- +goose Down
-- 00098's body goes back VERBATIM, then the column is revoked. Nothing refuses: no row is touched (00139's mark
-- stays; the panel's count still reads it).
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.op_read_tenant_billing(text, text, uuid, integer)'::pg_catalog.regprocedure)
       IS DISTINCT FROM 'd0aabe9576b7b5de68740b41b23f1f0c' THEN
        RAISE EXCEPTION 'migration 00140 (M17-07) Down restores 00098''s op_read_tenant_billing, and the body in place is not 00140''s. Another change reached it after 00140: undo that first. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_read_tenant_billing(p_session text, p_ticket text, p_tenant_id uuid,
                                              p_page_number integer)
    RETURNS TABLE (tenant_id uuid, tenant_name text, period_month date, after_signup boolean,
                   frozen boolean, period_from timestamptz, period_to timestamptz,
                   period_timezone text, plan text, first_chargeable_month date,
                   free_period boolean, employee_count integer, unstamped_employees integer,
                   unit_price numeric, currency text, amount_due numeric,
                   closed_at timestamptz, period_has_ended boolean)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
    v_page    integer;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('tenant_id', p_tenant_id,
                                              'page_number', p_page_number)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'tenant_billing'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_tenant_billing: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    v_page := greatest(1, least(coalesce(p_page_number, 1), 5));

    RETURN QUERY
        WITH scope AS (
            SELECT t.id, t.name, t.plan AS tenant_plan, t.timezone AS zone,
                   t.price_per_employee_month AS price, t.created_at AS signed_up_at,
                   date_trunc('month', t.created_at AT TIME ZONE t.timezone)::date AS signup_month,
                   date_trunc('month', clock_timestamp() AT TIME ZONE t.timezone)::date AS this_month
              FROM public.tenants AS t
             WHERE t.id = p_tenant_id
        ), months AS (
            SELECT (s.this_month - make_interval(months => (v_page - 1) * 12 + g.i))::date AS month
              FROM scope AS s, generate_series(0, 11) AS g(i)
        ), closed AS (
            SELECT b.period_month AS month, b.period_from AS from_at, b.period_to AS to_at,
                   b.timezone AS zone, b.plan AS closed_plan, b.free_period AS free,
                   b.employee_count AS billable, b.unstamped_employees AS unstamped,
                   b.unit_price AS price, b.currency AS money, b.amount_due AS amount,
                   b.closed_at AS when_closed
              FROM public.billing_periods AS b
             WHERE b.tenant_id = p_tenant_id
               AND b.period_month IN (SELECT m.month FROM months AS m)
        ), bounded AS (
            SELECT m.month,
                   public.tappa_local_month_start(m.month, s.zone) AS from_at,
                   public.tappa_local_month_start((m.month + interval '1 month')::date, s.zone) AS to_at
              FROM months AS m, scope AS s
             WHERE m.month >= s.signup_month
               AND NOT EXISTS (SELECT 1 FROM closed AS c WHERE c.month = m.month)
        ), governed AS (
            SELECT d.month, d.from_at, d.to_at,
                   public.tappa_plan_in_force(p_tenant_id, d.from_at, s.tenant_plan) AS plan
              FROM bounded AS d, scope AS s
        ), live AS MATERIALIZED (
            SELECT g.month, g.from_at, g.to_at, g.plan,
                   public.tappa_first_chargeable_month(g.plan, s.signed_up_at, s.zone) AS first_chargeable
              FROM governed AS g, scope AS s
        ), roster AS MATERIALIZED (
            SELECT e.status, e.activated_at, e.deactivated_at
              FROM public.employees AS e
             WHERE e.tenant_id = p_tenant_id
        ), counted AS (
            SELECT l.month,
                   count(r.status) FILTER (WHERE public.tappa_employee_is_billable(
                       r.status, r.activated_at, r.deactivated_at, l.from_at, l.to_at))::integer AS billable
              FROM live AS l
              LEFT JOIN roster AS r ON true
             GROUP BY l.month
        ), disagreeing AS (
            SELECT (count(*) FILTER (WHERE public.tappa_employee_lifecycle_status(
                       r.activated_at, r.deactivated_at) <> r.status))::integer AS n
              FROM roster AS r
        )
        SELECT s.id, s.name, m.month,
               c.month IS NOT NULL OR l.month IS NOT NULL,
               c.month IS NOT NULL,
               coalesce(c.from_at, l.from_at),
               coalesce(c.to_at, l.to_at),
               CASE WHEN c.month IS NOT NULL THEN c.zone WHEN l.month IS NOT NULL THEN s.zone END,
               CASE WHEN c.month IS NOT NULL THEN c.closed_plan WHEN l.month IS NOT NULL THEN l.plan END,
               CASE WHEN l.month IS NOT NULL THEN l.first_chargeable END,
               coalesce(c.free, l.month < l.first_chargeable),
               coalesce(c.billable, n.billable),
               CASE WHEN c.month IS NOT NULL THEN c.unstamped WHEN l.month IS NOT NULL THEN u.n END,
               CASE WHEN c.month IS NOT NULL THEN c.price WHEN l.month IS NOT NULL THEN s.price END,
               c.money,
               CASE WHEN c.month IS NOT NULL THEN c.amount
                    WHEN l.month IS NOT NULL
                    THEN public.tappa_billing_amount_due(l.month < l.first_chargeable, s.price, n.billable)::numeric(12, 2) END,
               c.when_closed,
               CASE WHEN c.month IS NOT NULL THEN true WHEN l.month IS NOT NULL THEN l.to_at <= clock_timestamp() END
          FROM scope AS s
          CROSS JOIN months AS m
          LEFT JOIN closed AS c ON c.month = m.month
          LEFT JOIN live AS l ON l.month = m.month
          LEFT JOIN counted AS n ON n.month = m.month
          CROSS JOIN disagreeing AS u
         ORDER BY m.month DESC;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_tenant_billing(text, text, uuid, integer) TO tappa_operator;

REVOKE SELECT (returned_at) ON public.employees FROM tappa_opdefiner;
