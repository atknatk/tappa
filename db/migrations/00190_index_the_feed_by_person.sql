-- +goose NO TRANSACTION
-- 00190 -- Q13 Parti 29: punch_events_tenant_employee_identified_idx, a business's feed events that carry a reference or a
-- staff code, by person.
--
-- WHAT READS IT. The two in_feed arms of db/queries/anonymise.sql: GetPersonAnonymiseCosts' (the person's confirmation
-- page: does an event of this person carry an identifier) and CountRetentionEligible's (the retention page: does an event
-- of any eligible person). Both ask `tenant_id = $1 AND employee_id = <person> AND (employee_ref IS NOT NULL OR
-- employee_code IS NOT NULL)`. Before this file punch_events' only tenant-leading index was punch_events_tenant_time_idx
-- (00048), so both arms read the business's whole feed by tenant_id and filtered employee_id on the heap -- the generic
-- retention plan once per eligible person (measured: CI run 52341725754, TestAnonymiseFeedPlan_TheInFeedArmsPlans). The
-- feed grows with every ok tap. With this index each arm reads the person's identified events and stops at the first.
--
-- PARTIAL, ON PURPOSE. The predicate is the arms' clause word for word, so the planner proves it from both; and since no
-- other statement over punch_events names it, no other plan can move to this index -- the feed's pages and history
-- windows keep walking punch_events_pkey and punch_events_tenant_time_idx, which their tests pin. An event with neither
-- identifier is never asked about and stays out of it.
--
-- A FILE OF ITS OWN, CONCURRENTLY, OUTSIDE A TRANSACTION (00091's and 00184's reasoning; CLAUDE.md §6's hot-table rule):
-- punch_events is written by every ok tap's feed trigger, and a plain CREATE INDEX holds SHARE on it for the build --
-- every tap's event INSERT would queue behind it. CONCURRENTLY takes SHARE UPDATE EXCLUSIVE, which no DML waits for;
-- what it waits for itself is the transactions older than its snapshots. No lock_timeout here, for 00070's reason (the
-- named deviation from CLAUDE.md §6 that 00091, 00131 and 00184 carry): the build blocks no request, and in a NO
-- TRANSACTION file a session setting would outlive the statement on goose's pooled connection (or land on another one).
--
-- RE-RUNNABLE: an interrupted CONCURRENTLY build leaves an INVALID index behind, and goose records a NO TRANSACTION file
-- only at its end -- so the Up first drops a leftover of that name (only this file ever makes it) and builds it again.
-- The Down drops it CONCURRENTLY too (a plain DROP INDEX takes ACCESS EXCLUSIVE on punch_events) and loses nothing: the
-- index is not UNIQUE, so taking it away admits no row the schema would refuse. The test walks over later migrations'
-- Downs skip this file (internal/db's aiLaterSkips and opAtVersionSkips): CONCURRENTLY cannot run there.

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS public.punch_events_tenant_employee_identified_idx;
CREATE INDEX CONCURRENTLY punch_events_tenant_employee_identified_idx
    ON public.punch_events (tenant_id, employee_id)
    WHERE employee_ref IS NOT NULL OR employee_code IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS public.punch_events_tenant_employee_identified_idx;
