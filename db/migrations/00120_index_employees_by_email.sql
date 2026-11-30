-- +goose NO TRANSACTION
-- 00120 -- M16-51: employees_email_idx, the employees that carry an address, by address.
--
-- WHAT READS IT. 00118's two resolvers -- resolve_staff_password_targets (POST /app/v1/password/request)
-- and resolve_staff_signin_candidates (M16-52's sign-in) -- start from an address and no tenant: with `*`
-- in TAPPA_STAFF_PASSWORD_TENANTS they look across every business. employees_tenant_email_key (00037)
-- leads with tenant_id, so without this index each request would read every employee row of the
-- deployment. The predicate is the one `e.email = p_email` implies (citext's equality is strict), so the
-- planner proves it and the probe reads the address's rows only. tenant_id does not lead, on purpose: the
-- resolvers' key is the address, and the tenant is their RESULT (ADR 0002 md. 7).
--
-- A FILE OF ITS OWN, CONCURRENTLY, OUTSIDE A TRANSACTION (00070's and 00091's reasoning; CLAUDE.md §6's
-- hot-table rule): employees is read by every tap and written by every panel and API path, and a plain
-- CREATE INDEX holds SHARE on it for the build. CONCURRENTLY takes SHARE UPDATE EXCLUSIVE, which no DML
-- waits for. No lock_timeout: the build blocks no request, and in a NO TRANSACTION file a session setting
-- would outlive the statement on goose's pooled connection.
--
-- RE-RUNNABLE: an interrupted CONCURRENTLY build leaves an INVALID index behind, and goose records a NO
-- TRANSACTION file only at its end -- so the Up first drops a leftover of that name (only this file ever
-- makes it) and builds it again. The Down drops it CONCURRENTLY too, and the walks over later migrations'
-- Downs skip this file (internal/db's aiLaterSkips).

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS public.employees_email_idx;
CREATE INDEX CONCURRENTLY employees_email_idx
    ON public.employees (email)
    WHERE email IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS public.employees_email_idx;
