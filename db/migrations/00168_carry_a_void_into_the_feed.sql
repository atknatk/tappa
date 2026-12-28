-- 00168 -- M17-46 (docs/plan/m17-ik.md "M17-46 -- Duzeltmelerin surumlu akisi"; ADR 0054 K-6 (a') and 11b (a2); the user's
-- answers of 2026-12-24, through the coordinator, and the user's approval of CLAUDE.md §4.3's writer list): a void (00147)
-- reaches the punch feed as the record's next version, behind a per-business switch that is OFF by default.
--
-- WHAT A CORRECTION IS ON THE WIRE (11 (a')). The void of a record whose ok tap (or approved flag) wrote a feed event is
-- one more punch_events row for the SAME punch_id: version 2, status 'voided', every snapshot column the first event's
-- (K-32: the punch itself; channel, direction, people and venue as they were), recorded_at the void's. The guide's
-- "deduplicate by id + version" keeps it, because the version differs. Nothing else enters the feed: a manual record has
-- no event and still writes none (11b (a2) -- its reader is M17-53's own endpoint), and neither do a flag never approved,
-- a reject, an ignored tap or practice -- no event, no correction. A holding record cannot be voided (00147's belt,
-- void_not_on_a_holding_record), so holding_feed and tappa_holdingdefiner's matrix do not move (ADR 0027 §2 untouched).
--
-- THE WRITER STAYS punch_feed (card choice 4 (i)): a new AFTER INSERT trigger on transaction_voids runs the same function,
-- whose TG_RELID guard admits the third table. CLAUDE.md §4.3's closed list of punch_events writers keeps its three names;
-- the user approved that the list's writer now also writes a void's event and READS punch_events to copy the first event
-- (tappa_feedwriter gains SELECT on the columns it copies and keys on -- nothing more; still NOBYPASSRLS, own tenant only).
--
-- THE SWITCH -- tenants.feed_corrections_from timestamptz, NULL = off, is 00166's (M17-42): the column, its CHECK
-- tenants_feed_corrections_need_rms (no switch without the RMS mark) and its one writer op_set_feed_corrections, with
-- the operator's trail. This file adds no column; it reads that one (the coordinator's scope of 2026-12-24: both columns
-- in 00166, the feed here). A void written at or after the instant flows; one written before never does (no backfill).
-- Closing it (NULL) stops new ones and keeps what flowed (append-only); opening it again moves the instant, and the
-- voids in between never flow -- a named cost. It applies to every consumer alike (API key, OAuth punches:read,
-- webhook): they all read punch_events. punch_feed reads the switch FIRST on the void arm, before its context guard: an
-- off switch writes and raises nothing, so every void inserted while it is off behaves exactly as before this file.
--
-- NAMED COSTS OF THAT READ (the security audit of 2026-12-24):
--   * The opening's edge. The void compares its created_at (its transaction's start) with the instant the operator's
--     write stored; a void whose transaction began after that instant but whose INSERT ran before the operator's commit
--     reads the switch as off and never flows. The window is the operator's transaction, milliseconds; no record is lost
--     (the void is written, only its event is not).
--   * No context. Under this role's RLS a tenant row outside the transaction's tenant context reads as no row, which is
--     off: a void inserted without a context writes no event and raises nothing, where the two other arms raise 55000.
--     tappa_app cannot get there (transaction_voids' policy demands the context, 00147); only a BYPASSRLS session can --
--     a migration or the runbook.
--
-- THE GUARD FOR A NEVER-OPENED BUSINESS (acceptance 1) is computed, not a file recorded before this migration, and it
-- is at least as strong. TestFeedVoids00168_ANeverOpenedBusinessReadsAsBefore makes one record and one void in one
-- transaction and reads every punch_events row and every webhook delivery of the business as jsonb twice: with 00168 and
-- after 00168's own Down, which is the schema before this file. The "before" is therefore that schema itself on every CI
-- run, not one moment's fixture that a regenerate could launder; and a CONTROL (the switch open) shows the comparison
-- tells the two apart. Those rows are the whole input of GET /v1/punches and of the webhook body (punchwire builds both
-- from the event, and this change touches neither reader), so equal rows are equal answers. The bytes themselves are
-- pinned by TestPunches_AVoidOnAClosedSwitchLeavesTheAnswerByteForByte (the same page, byte for byte, before and after a
-- void on a never-opened business; CONTROL: open, the bytes change), next to TestPunches_NothingButTheFeedsColumnsAnswers
-- and TestWebhookPayload_CarriesNothingButTheFeedItem, unchanged.
--
-- THE ANNOUNCEMENT'S DISMISSAL (the coordinator's addition, 2026-12-24): admin_preferences_key_known (00165's six) gains
-- 'announce.feed-corrections', the same value shape as 00165's ({"dismissed": true}). Who sees the announcement is the
-- panel's (both paths on, owner and head office, not a suspended business), not this table's.
--
-- THE VERSION CHECK. punch_events_v1 (00048: version 1 AND 'valid') becomes punch_events_version_status, which also
-- admits exactly (2, 'voided'); one void per record (00147's transaction_voids_one_per_record) keeps the second version
-- the last, and punch_events_once (punch_id, tenant_id, version) is never reached by a second void. NOT VALID, and it
-- stays so: a validating ADD would scan punch_events under the ACCESS EXCLUSIVE every tap waits on, and every existing row
-- already passed the narrower CHECK it replaces. A NOT VALID CHECK binds every new row.
--
-- 00166's DOWN DROPS THE COLUMN this file's body reads and its grant names: walk 00168 back first (goose's order).
--
-- LOCKS. lock_timeout 1 s is the first statement of both sections. The four tables are locked in ONE statement, in the
-- order a void takes them (tenants is read before the void's INSERT, then transaction_voids, then the event its trigger
-- writes; admin_preferences is on no such path). CREATE OR REPLACE FUNCTION takes no table lock. Behind a long reader the
-- file gives up with 55P03 and changes nothing.
--
-- THE DOWN REFUSES WHILE A void's EVENT EXISTS (00112's form), and while a dismissal of the new key exists (the
-- coordinator's instruction -- unlike 00165's Down, which removes its dismissals): records are immutable and a version 2
-- row could not stay under the CHECK it would narrow. It checks the running role first (the tables are FORCE RLS: only a
-- role that sees every row may judge "no row"), locks before it looks, pins this file's body by md5 and gives 00112's
-- body back byte for byte. Walking it back is then the binary's way back, not the schema's. It adds 00048's
-- punch_events_v1 back VALID, which scans punch_events under the ACCESS EXCLUSIVE it holds -- a named cost of a Down.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.tenants, public.transaction_voids, public.punch_events, public.admin_preferences IN ACCESS EXCLUSIVE MODE;

-- ---------------------------------------------------------------------------
-- 0. PRECONDITION -- the body, the CHECKs and the switch this file changes are the ones it read.
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.transaction_voids') IS NULL THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) needs migration 00147 (transaction_voids). Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00112's body, byte for byte: a trigger changed by any other hand would be overwritten silently.
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.punch_feed()'::pg_catalog.regprocedure) IS DISTINCT FROM '1bda5aeed5b21a4bc7f83358cc980c9c' THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) replaces punch_feed, and its body is not the one 00112 installed. Another change reached it first: rebase this file on it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                    WHERE conrelid = 'public.punch_events'::pg_catalog.regclass AND conname = 'punch_events_v1' AND contype = 'c')
       OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                       WHERE conrelid = 'public.admin_preferences'::pg_catalog.regclass
                         AND conname = 'admin_preferences_key_known' AND contype = 'c'
                         AND pg_catalog.pg_get_constraintdef(oid) LIKE '%announce.overtime%') THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) widens punch_events_v1 (00048) and admin_preferences_key_known (00165), and one of them is not there as they left it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00166's switch: the column, its CHECK and its one writer.
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.tenants'::pg_catalog.regclass AND attname = 'feed_corrections_from' AND NOT attisdropped
                      AND atttypid = 'timestamptz'::pg_catalog.regtype)
       OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                       WHERE conrelid = 'public.tenants'::pg_catalog.regclass AND conname = 'tenants_feed_corrections_need_rms'
                         AND contype = 'c')
       OR pg_catalog.to_regprocedure('public.op_set_feed_corrections(text, uuid, boolean)') IS NULL THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) reads the feed''s correction switch, and 00166 (M17-42) -- its column, its CHECK and its writer -- is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00165's six keys exactly: a key another file added in between would be dropped silently by the CHECK below. The
    -- keys are read out of the definition's quoted literals (chr(39) is the quote).
    IF (SELECT pg_catalog.array_agg(m[1] ORDER BY m[1])
          FROM pg_catalog.pg_constraint AS c,
               LATERAL pg_catalog.regexp_matches(pg_catalog.pg_get_constraintdef(c.oid),
                                                 pg_catalog.chr(39) || '([^' || pg_catalog.chr(39) || ']+)' || pg_catalog.chr(39) || '::text',
                                                 'g') AS m
         WHERE c.conrelid = 'public.admin_preferences'::pg_catalog.regclass AND c.conname = 'admin_preferences_key_known')
       IS DISTINCT FROM ARRAY['announce.overtime', 'panel.branch', 'shifts.columns', 'shifts.unit', 'workhours.columns',
                              'workhours.unit']::text[] THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) widens admin_preferences_key_known, and its keys are not the six 00165 left. Rebase this file on the change that moved them. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.has_column_privilege('tappa_feedwriter', 'public.tenants', 'feed_corrections_from', 'SELECT')
       OR pg_catalog.has_column_privilege('tappa_feedwriter', 'public.punch_events', 'version', 'INSERT')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_trigger
                   WHERE tgrelid = 'public.transaction_voids'::pg_catalog.regclass AND tgname = 'transaction_voids_punch_feed')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                   WHERE conrelid = 'public.admin_preferences'::pg_catalog.regclass AND conname = 'admin_preferences_key_known'
                     AND pg_catalog.pg_get_constraintdef(oid) LIKE '%announce.feed-corrections%') THEN
        RAISE EXCEPTION 'migration 00168 (M17-46) gives the feed writer the switch and the version, adds the void trigger and the key announce.feed-corrections, and one is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 2. The version CHECK, one pair wider (NOT VALID -- the header says why).
-- ---------------------------------------------------------------------------
ALTER TABLE punch_events
    DROP CONSTRAINT punch_events_v1,
    ADD CONSTRAINT punch_events_version_status
        CHECK ((version = 1 AND status = 'valid') OR (version = 2 AND status = 'voided')) NOT VALID;

-- ---------------------------------------------------------------------------
-- 3. tappa_feedwriter's new reach -- each one a column the void arm reads or writes
-- (TestFeedwriter_EveryGrantIsIndividuallyNecessary revokes them one at a time). The SELECT is the first event's key
-- (tenant_id, punch_id, punch_tenant_id, version) and the snapshot it copies; never seq, recorded_at or status.
-- ---------------------------------------------------------------------------
GRANT SELECT (feed_corrections_from) ON tenants TO tappa_feedwriter;
GRANT SELECT (tenant_id, punch_id, punch_tenant_id, roles, version, punch_time, channel, direction, employee_id, employee_ref,
              employee_code, employee_company, location_id, location_ref, location_name, location_company, tag_uid,
              direction_source)
    ON punch_events TO tappa_feedwriter;
GRANT INSERT (version, status) ON punch_events TO tappa_feedwriter;

-- ---------------------------------------------------------------------------
-- 4. punch_feed -- 00112's body; the guard admits transaction_voids and the void arm writes version 2. The two arms
-- 00112 had do not move.
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.punch_feed()
    RETURNS trigger
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
    SET lock_timeout = '2s'
AS $$
DECLARE
    v_tenant    uuid;
    v_punch     uuid;
    v_employee  uuid;
    v_location  uuid;
    v_tag       character(14);
    v_occurred  timestamptz;
    v_channel   text;
    v_type      text;
    v_verdict   text;
    v_practice  boolean;
    v_site      uuid;
    v_code      text;
    v_api_on    timestamptz;
    v_ref       text;
    v_emp_code  text;
    v_loc_ref   text;
    v_loc_name  text;
    v_endpoint  uuid;
    v_seq       bigint;
    v_xact      text;
    v_held      text;
    v_stored    text;
    v_dsrc      text;
    v_void      boolean := false;
    v_corr      timestamptz;
    v_roles     text[];
    v_loc_co    text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.transactions'::pg_catalog.regclass, 'public.transaction_reviews'::pg_catalog.regclass,
                           'public.transaction_voids'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'punch_feed: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF TG_RELID = 'public.transactions'::pg_catalog.regclass THEN
        IF NEW.site_tenant_id IS NOT NULL THEN
            RETURN NULL;
        END IF;
        IF NEW.verdict <> 'ok' OR NEW.channel NOT IN ('nfc', 'qr', 'qr_live') OR NEW.practice IS NOT FALSE OR NEW.type IS NULL THEN
            RETURN NULL;
        END IF;
        v_tenant   := NEW.tenant_id;
        v_punch    := NEW.id;
        v_employee := NEW.employee_id;
        v_location := NEW.location_id;
        v_tag      := NEW.tag_uid;
        v_occurred := NEW.occurred_at;
        v_channel  := NEW.channel;
        v_type     := NEW.type;
        v_stored   := NEW.direction_source;
    ELSIF TG_RELID = 'public.transaction_reviews'::pg_catalog.regclass THEN
        IF NEW.outcome <> 'approved' THEN
            RETURN NULL;
        END IF;
        v_tenant := NEW.tenant_id;
    ELSE
        -- A void (M17-46, ADR 0054 K-6 (a')): the record's next version. THE SWITCH first (dc karari EK 2 (B)), before the
        -- context guard: off -- NULL, the default -- writes nothing and raises nothing, so every void reads as it did before
        -- this arm existed. A void written before the switch opened never flows (no backfill); one written while it is
        -- closed never flows either, and closing it keeps what flowed. Under this role's RLS a tenant row outside the
        -- context reads as no row, which is off.
        v_tenant := NEW.tenant_id;
        v_void   := true;
        SELECT s.feed_corrections_from, s.api_enabled_at INTO v_corr, v_api_on
          FROM public.tenants AS s
         WHERE s.id = v_tenant;
        IF v_corr IS NULL OR NEW.created_at < v_corr THEN
            RETURN NULL;
        END IF;
    END IF;

    IF v_tenant IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
        RAISE EXCEPTION 'punch_feed: the row''s tenant is not the transaction''s tenant context'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF TG_RELID = 'public.transaction_reviews'::pg_catalog.regclass THEN
        SELECT t.id, t.employee_id, t.location_id, t.tag_uid, t.type, t.occurred_at, t.channel, t.verdict, t.practice, t.site_tenant_id,
               t.direction_source
          INTO v_punch, v_employee, v_location, v_tag, v_type, v_occurred, v_channel, v_verdict, v_practice, v_site,
               v_stored
          FROM public.transactions AS t
         WHERE t.id = NEW.transaction_id
           AND t.tenant_id = v_tenant;
        IF NOT FOUND THEN
            -- The review's key names the row in this tenant and the context is this tenant: a miss
            -- is a broken grant or policy -- said, not skipped (§4.6: no silent drop).
            RAISE EXCEPTION 'punch_feed: the approved record is not readable in its own tenant'
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
        IF v_site IS NOT NULL THEN
            RETURN NULL;
        END IF;
        IF v_verdict <> 'flag' OR v_channel NOT IN ('nfc', 'qr', 'qr_live') OR v_practice IS NOT FALSE OR v_type IS NULL THEN
            RETURN NULL;
        END IF;
    END IF;

    IF v_void THEN
        -- THE RECORD'S EVENT, COPIED (K-32): no event, no correction -- a flag never approved, a reject, an ignored tap
        -- and a manual record have none. A holding record is refused before this row exists (00147's belt,
        -- void_not_on_a_holding_record); were that belt ever loosened, the roles predicate still finds no event -- a
        -- holding punch's employer event is '{employer}' alone (holding_feed) and its site's is another business's.
        SELECT pe.roles, pe.punch_time, pe.channel, pe.direction, pe.employee_id, pe.employee_ref, pe.employee_code,
               pe.employee_company, pe.location_id, pe.location_ref, pe.location_name, pe.location_company, pe.tag_uid,
               pe.direction_source
          INTO v_roles, v_occurred, v_channel, v_type,
               v_employee, v_ref, v_emp_code, v_code, v_location, v_loc_ref, v_loc_name, v_loc_co, v_tag,
               v_dsrc
          FROM public.punch_events AS pe
         WHERE pe.tenant_id = v_tenant
           AND pe.punch_id = NEW.transaction_id
           AND pe.roles = '{employer,location}'::text[]
           AND pe.punch_tenant_id = v_tenant
           AND pe.version = 1;
        IF NOT FOUND THEN
            RETURN NULL;
        END IF;
        v_punch := NEW.transaction_id;
    ELSE
        -- Who chose the direction (M15-13): ADR 0032 §B.4's reader rule, 00067's header.
        v_dsrc := CASE WHEN v_channel IN ('nfc', 'qr', 'qr_live') AND v_type IS NOT NULL THEN CASE WHEN v_stored IS NULL THEN 'auto' WHEN v_stored IN ('auto', 'employee') THEN v_stored END END;

        SELECT s.api_code, s.api_enabled_at INTO v_code, v_api_on
          FROM public.tenants AS s
         WHERE s.id = v_tenant;
        SELECT e.external_ref, e.employee_code INTO v_ref, v_emp_code
          FROM public.employees AS e
         WHERE e.id = v_employee
           AND e.tenant_id = v_tenant;
        IF v_location IS NOT NULL THEN
            SELECT l.external_ref, l.name INTO v_loc_ref, v_loc_name
              FROM public.locations AS l
             WHERE l.id = v_location
               AND l.tenant_id = v_tenant;
        END IF;
    END IF;
    IF v_api_on IS NOT NULL THEN
        SELECT w.id INTO v_endpoint
          FROM public.webhook_endpoints AS w
         WHERE w.tenant_id = v_tenant
           AND w.active;
    END IF;

    -- ONE COUNTER SET PER TRANSACTION (ADR 0028 §5's lock invariant, made mechanical -- the API-2
    -- review's D-1): the counter row(s) the transaction's FIRST event locked are the only ones a
    -- later event of the same transaction may use. A transaction that holds tenant A's counter and
    -- reaches for B's is the half of a deadlock (measured: two rows in one raw transaction, 175 of
    -- 240 attempts 40P01) -- refused here, loudly, before the lock. The mark is transaction-local and
    -- undone with a rolled-back savepoint (checkin's retry).
    v_xact := pg_catalog.pg_current_xact_id()::text;
    v_held := pg_catalog.current_setting('tappa.feed_counters', true);
    IF v_held IS NOT NULL AND pg_catalog.split_part(v_held, ':', 1) = v_xact THEN
        IF pg_catalog.strpos(v_held, v_tenant::text) = 0 THEN
            RAISE EXCEPTION 'punch feed: this event needs a counter outside the set this transaction''s first event locked; one counter set per transaction (ADR 0028 §5)'
                USING ERRCODE = 'TF001';
        END IF;
    ELSE
        PERFORM pg_catalog.set_config('tappa.feed_counters', v_xact || ':' || v_tenant::text, true);
    END IF;

    INSERT INTO public.feed_counters AS c (tenant_id, last_seq) VALUES (v_tenant, 1)
    ON CONFLICT (tenant_id) DO UPDATE SET last_seq = c.last_seq + 1
    RETURNING c.last_seq INTO v_seq;

    IF v_void THEN
        -- version 2, 'voided': the same punch_id's next row (punch_events_once keys the version); the snapshot is the
        -- first event's, recorded_at the void's.
        INSERT INTO public.punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, version, status, punch_time, recorded_at,
                                         channel, direction, employee_id, employee_ref, employee_code, employee_company,
                                         location_id, location_ref, location_name, location_company, tag_uid, direction_source)
        VALUES (v_tenant, v_seq, v_punch, v_tenant, v_roles, 2, 'voided', v_occurred, pg_catalog.now(),
                v_channel, v_type, v_employee, v_ref, v_emp_code, v_code,
                v_location, v_loc_ref, v_loc_name, v_loc_co, v_tag, v_dsrc);
    ELSE
        INSERT INTO public.punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, punch_time, recorded_at, channel,
                                         direction, employee_id, employee_ref, employee_code, employee_company, location_id,
                                         location_ref, location_name, location_company, tag_uid, direction_source)
        VALUES (v_tenant, v_seq, v_punch, v_tenant, '{employer,location}'::text[], v_occurred, pg_catalog.now(), v_channel,
                v_type, v_employee, v_ref, v_emp_code, v_code, v_location, v_loc_ref, v_loc_name, v_code, v_tag, v_dsrc);
    END IF;
    IF v_endpoint IS NOT NULL THEN
        INSERT INTO public.webhook_deliveries (tenant_id, endpoint_id, punch_event_seq) VALUES (v_tenant, v_endpoint, v_seq);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER transaction_voids_punch_feed
    AFTER INSERT ON transaction_voids
    FOR EACH ROW
    EXECUTE FUNCTION public.punch_feed();

-- ---------------------------------------------------------------------------
-- 5. The announcement's dismissal key -- 00165's six and one.
-- ---------------------------------------------------------------------------
ALTER TABLE public.admin_preferences DROP CONSTRAINT admin_preferences_key_known;
ALTER TABLE public.admin_preferences ADD CONSTRAINT admin_preferences_key_known
    CHECK (key IN ('shifts.unit', 'shifts.columns', 'workhours.unit', 'workhours.columns', 'panel.branch', 'announce.overtime',
                   'announce.feed-corrections'));

-- ---------------------------------------------------------------------------
-- 6. POSTCONDITION -- the owner, the definer flag, the settings and the EXECUTE grants are unchanged (CREATE OR REPLACE
-- keeps them), the trigger fires after each inserted void, and the writer reaches no UPDATE or DELETE.
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.pg_get_userbyid((SELECT proowner FROM pg_catalog.pg_proc WHERE oid = 'public.punch_feed()'::pg_catalog.regprocedure)) <> 'tappa_feedwriter'
       OR NOT (SELECT prosecdef FROM pg_catalog.pg_proc WHERE oid = 'public.punch_feed()'::pg_catalog.regprocedure)
       OR (SELECT pg_catalog.array_to_string(proconfig, ';') FROM pg_catalog.pg_proc
            WHERE oid = 'public.punch_feed()'::pg_catalog.regprocedure) IS DISTINCT FROM 'search_path=pg_catalog, pg_temp;lock_timeout=2s'
       OR pg_catalog.has_function_privilege('tappa_app', 'public.punch_feed()', 'EXECUTE')
       OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger
                       WHERE tgrelid = 'public.transaction_voids'::pg_catalog.regclass AND tgname = 'transaction_voids_punch_feed'
                         AND tgfoid = 'public.punch_feed()'::pg_catalog.regprocedure AND tgenabled = 'O')
       OR pg_catalog.has_any_column_privilege('tappa_feedwriter', 'public.punch_events', 'UPDATE')
       OR pg_catalog.has_table_privilege('tappa_feedwriter', 'public.punch_events', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_feedwriter', 'public.punch_events', 'TRUNCATE')
       OR pg_catalog.has_column_privilege('tappa_feedwriter', 'public.punch_events', 'seq', 'SELECT')
       OR pg_catalog.has_column_privilege('tappa_feedwriter', 'public.punch_events', 'status', 'SELECT') THEN
        RAISE EXCEPTION 'migration 00168 (M17-46): punch_feed must keep its owner, definer flag and settings and nobody but its owner execute it, the void trigger must fire it, and tappa_feedwriter must reach punch_events by its INSERT and the named SELECT alone. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A void's EVENT REFUSES (CLAUDE.md §4.3): a version 2 row is a record of the feed and nothing could keep
-- it under the CHECK this Down narrows. A dismissal of the new key refuses too (the coordinator's instruction). The
-- runner check comes first (00147's guard); then the tables, in the Up's order, LOCKED BEFORE THEY ARE LOOKED AT; then
-- this file's body by md5. The switch is 00166's: this Down takes only the feed writer's read of it away.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00168 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no void''s event and narrow the CHECK unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.tenants, public.transaction_voids, public.punch_events, public.admin_preferences IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.punch_events WHERE version <> 1 OR status <> 'valid') THEN
        RAISE EXCEPTION 'migration 00168 Down: punch_events holds a void''s event (version 2, voided); events are immutable and the version CHECK cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM public.admin_preferences WHERE key = 'announce.feed-corrections') THEN
        RAISE EXCEPTION 'migration 00168 Down: admin_preferences holds a dismissal of announce.feed-corrections; the key set cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.punch_feed()'::pg_catalog.regprocedure) IS DISTINCT FROM '2f3380f8b952af471d68b442fa7bb8da' THEN
        RAISE EXCEPTION 'migration 00168 Down: punch_feed is not the body 00168 installed. Another change reached it after this file: walk that one back first. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE public.admin_preferences DROP CONSTRAINT admin_preferences_key_known;
ALTER TABLE public.admin_preferences ADD CONSTRAINT admin_preferences_key_known
    CHECK (key IN ('shifts.unit', 'shifts.columns', 'workhours.unit', 'workhours.columns', 'panel.branch', 'announce.overtime'));

DROP TRIGGER transaction_voids_punch_feed ON transaction_voids;

-- 00112's body, byte for byte (the Up's precondition pins its md5).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.punch_feed()
    RETURNS trigger
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
    SET lock_timeout = '2s'
AS $$
DECLARE
    v_tenant    uuid;
    v_punch     uuid;
    v_employee  uuid;
    v_location  uuid;
    v_tag       character(14);
    v_occurred  timestamptz;
    v_channel   text;
    v_type      text;
    v_verdict   text;
    v_practice  boolean;
    v_site      uuid;
    v_code      text;
    v_api_on    timestamptz;
    v_ref       text;
    v_emp_code  text;
    v_loc_ref   text;
    v_loc_name  text;
    v_endpoint  uuid;
    v_seq       bigint;
    v_xact      text;
    v_held      text;
    v_stored    text;
    v_dsrc      text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.transactions'::pg_catalog.regclass, 'public.transaction_reviews'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'punch_feed: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF TG_RELID = 'public.transactions'::pg_catalog.regclass THEN
        IF NEW.site_tenant_id IS NOT NULL THEN
            RETURN NULL;
        END IF;
        IF NEW.verdict <> 'ok' OR NEW.channel NOT IN ('nfc', 'qr', 'qr_live') OR NEW.practice IS NOT FALSE OR NEW.type IS NULL THEN
            RETURN NULL;
        END IF;
        v_tenant   := NEW.tenant_id;
        v_punch    := NEW.id;
        v_employee := NEW.employee_id;
        v_location := NEW.location_id;
        v_tag      := NEW.tag_uid;
        v_occurred := NEW.occurred_at;
        v_channel  := NEW.channel;
        v_type     := NEW.type;
        v_stored   := NEW.direction_source;
    ELSE
        IF NEW.outcome <> 'approved' THEN
            RETURN NULL;
        END IF;
        v_tenant := NEW.tenant_id;
    END IF;

    IF v_tenant IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
        RAISE EXCEPTION 'punch_feed: the row''s tenant is not the transaction''s tenant context'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF TG_RELID = 'public.transaction_reviews'::pg_catalog.regclass THEN
        SELECT t.id, t.employee_id, t.location_id, t.tag_uid, t.type, t.occurred_at, t.channel, t.verdict, t.practice, t.site_tenant_id,
               t.direction_source
          INTO v_punch, v_employee, v_location, v_tag, v_type, v_occurred, v_channel, v_verdict, v_practice, v_site,
               v_stored
          FROM public.transactions AS t
         WHERE t.id = NEW.transaction_id
           AND t.tenant_id = v_tenant;
        IF NOT FOUND THEN
            -- The review's key names the row in this tenant and the context is this tenant: a miss
            -- is a broken grant or policy -- said, not skipped (§4.6: no silent drop).
            RAISE EXCEPTION 'punch_feed: the approved record is not readable in its own tenant'
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
        IF v_site IS NOT NULL THEN
            RETURN NULL;
        END IF;
        IF v_verdict <> 'flag' OR v_channel NOT IN ('nfc', 'qr', 'qr_live') OR v_practice IS NOT FALSE OR v_type IS NULL THEN
            RETURN NULL;
        END IF;
    END IF;

    -- Who chose the direction (M15-13): ADR 0032 §B.4's reader rule, 00067's header.
    v_dsrc := CASE WHEN v_channel IN ('nfc', 'qr', 'qr_live') AND v_type IS NOT NULL THEN CASE WHEN v_stored IS NULL THEN 'auto' WHEN v_stored IN ('auto', 'employee') THEN v_stored END END;

    SELECT s.api_code, s.api_enabled_at INTO v_code, v_api_on
      FROM public.tenants AS s
     WHERE s.id = v_tenant;
    SELECT e.external_ref, e.employee_code INTO v_ref, v_emp_code
      FROM public.employees AS e
     WHERE e.id = v_employee
       AND e.tenant_id = v_tenant;
    IF v_location IS NOT NULL THEN
        SELECT l.external_ref, l.name INTO v_loc_ref, v_loc_name
          FROM public.locations AS l
         WHERE l.id = v_location
           AND l.tenant_id = v_tenant;
    END IF;
    IF v_api_on IS NOT NULL THEN
        SELECT w.id INTO v_endpoint
          FROM public.webhook_endpoints AS w
         WHERE w.tenant_id = v_tenant
           AND w.active;
    END IF;

    -- ONE COUNTER SET PER TRANSACTION (ADR 0028 §5's lock invariant, made mechanical -- the API-2
    -- review's D-1): the counter row(s) the transaction's FIRST event locked are the only ones a
    -- later event of the same transaction may use. A transaction that holds tenant A's counter and
    -- reaches for B's is the half of a deadlock (measured: two rows in one raw transaction, 175 of
    -- 240 attempts 40P01) -- refused here, loudly, before the lock. The mark is transaction-local and
    -- undone with a rolled-back savepoint (checkin's retry).
    v_xact := pg_catalog.pg_current_xact_id()::text;
    v_held := pg_catalog.current_setting('tappa.feed_counters', true);
    IF v_held IS NOT NULL AND pg_catalog.split_part(v_held, ':', 1) = v_xact THEN
        IF pg_catalog.strpos(v_held, v_tenant::text) = 0 THEN
            RAISE EXCEPTION 'punch feed: this event needs a counter outside the set this transaction''s first event locked; one counter set per transaction (ADR 0028 §5)'
                USING ERRCODE = 'TF001';
        END IF;
    ELSE
        PERFORM pg_catalog.set_config('tappa.feed_counters', v_xact || ':' || v_tenant::text, true);
    END IF;

    INSERT INTO public.feed_counters AS c (tenant_id, last_seq) VALUES (v_tenant, 1)
    ON CONFLICT (tenant_id) DO UPDATE SET last_seq = c.last_seq + 1
    RETURNING c.last_seq INTO v_seq;

    INSERT INTO public.punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, punch_time, recorded_at, channel,
                                     direction, employee_id, employee_ref, employee_code, employee_company, location_id,
                                     location_ref, location_name, location_company, tag_uid, direction_source)
    VALUES (v_tenant, v_seq, v_punch, v_tenant, '{employer,location}'::text[], v_occurred, pg_catalog.now(), v_channel,
            v_type, v_employee, v_ref, v_emp_code, v_code, v_location, v_loc_ref, v_loc_name, v_code, v_tag, v_dsrc);
    IF v_endpoint IS NOT NULL THEN
        INSERT INTO public.webhook_deliveries (tenant_id, endpoint_id, punch_event_seq) VALUES (v_tenant, v_endpoint, v_seq);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

REVOKE INSERT (version, status) ON punch_events FROM tappa_feedwriter;
REVOKE SELECT (tenant_id, punch_id, punch_tenant_id, roles, version, punch_time, channel, direction, employee_id, employee_ref,
               employee_code, employee_company, location_id, location_ref, location_name, location_company, tag_uid,
               direction_source)
    ON punch_events FROM tappa_feedwriter;
REVOKE SELECT (feed_corrections_from) ON tenants FROM tappa_feedwriter;

-- 00048's CHECK by its text, VALID as it was: the scan runs under the ACCESS EXCLUSIVE this Down holds anyway, and only
-- when no void's event exists.
ALTER TABLE punch_events
    DROP CONSTRAINT punch_events_version_status,
    ADD CONSTRAINT punch_events_v1 CHECK (version = 1 AND status = 'valid');

