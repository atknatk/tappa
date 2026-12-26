-- operator.sql -- the platform operator's statements (M10; ADR 0021 §2 vi). A
-- DOCUMENT, not a sqlc input: like resolve.sql it declares NO `-- name:` query, so
-- sqlc skips it, and every statement below is a comment. The Go constants in
-- internal/db/operator.go mirror them verbatim; keep the two in sync by hand.
--
-- WHY HAND-WRITTEN: the five op_* functions of migration 00026 are called as
-- `SELECT op_x(...)` or `SELECT ... FROM op_touch_session($1)` (RETURNS TABLE / OUT
-- parameters), which sqlc v1.28 cannot type -- resolve.sql records the three
-- measurements. The two login lookups COULD be sqlc queries, but they read
-- platform_admins, a table with no tenant_id, through tappa_operator -- a role the
-- generated store (tappa_app's) never runs as -- so they live with the calls they
-- serve rather than in a package whose every query carries a tenant predicate.
--
-- WHO RUNS THEM: tappa_operator only (ADR 0021 §1). tappa_app holds no EXECUTE on any
-- op_* and no privilege on platform_admins, so the same statement on the customer
-- pool fails with 42501 -- loudly, in both directions (ADR 0021 §4).
--
-- EVERY VALUE IS A BOUND PARAMETER ($n). A value spliced into the SQL text would be
-- logged with the statement whatever log_parameter_max_length says (ADR 0021 "Karar
-- verilmedi", condition 2). The one quoted literal is the schema constant 'active'.
--
-- ============================================================================

-- OperatorByEmail -- the password step's lookup. tappa_operator's single policy on
-- platform_admins shows ACTIVE rows only (00026); `status = 'active'` repeats it in
-- the statement (belt beside the braces). Pending, disabled and unknown addresses are
-- therefore one answer: no row. The citext equality is schema-qualified (ADR 0002's
-- M6-01 trap: under a pinned search_path an unqualified = on citext silently turns
-- case-sensitive).
--   SELECT id, password_hash, totp_secret_sealed, totp_locked_until
--   FROM public.platform_admins
--   WHERE email OPERATOR(public.=) $1::public.citext AND status = 'active';

-- OperatorByID -- the TOTP step's lookup, keyed by the id the signed login challenge
-- carries.
--   SELECT id, password_hash, totp_secret_sealed, totp_locked_until
--   FROM public.platform_admins
--   WHERE id = $1 AND status = 'active';

-- RecordOperatorAuthEvent -- one pre-session row (closed kind set: the five failures and,
-- since 00031, 'password_ok', which names its account by id alone and moves no lock
-- counter; the address and the id are looked up by the definer, never stored).
--   SELECT public.op_record_auth_event($1, $2, $3);

-- OpenOperatorSession -- TOTP step advance + lock check + session + 'login' row, one
-- statement (00026 §5.3).
--   SELECT public.op_open_session($1, $2, $3);

-- CompleteOperatorEnrollment -- token consumption + credentials + first session +
-- 'enrollment' row, one statement (00026 §5.4). $2 is the RAW token text; the
-- definer hashes it.
--   SELECT public.op_complete_enrollment($1, $2, $3, $4, $5, $6);

-- TouchOperatorSession -- THE session predicate (00026 §5.1).
--   SELECT session_id, admin_id FROM public.op_touch_session($1);

-- CloseOperatorSession -- logout through the touch predicate (00026 §5.5).
--   SELECT public.op_close_session($1);

-- ============================================================================
-- OP-10 (migration 00027): the legal texts on the operator's surface.

-- BeginOperatorRead -- phase one of the two-phase reads (ADR 0021 §2 v 1): resolves
-- the session, writes the read's 'read' audit row and a ticket bound to it, returns the
-- RAW ticket. $2 is a read kind (00027's closed set: 'legal_versions'; 00029 added
-- 'tenants' and 'tenant_detail', 00030 'tenant_plaques', 00031 'operator_audit', 00032
-- 'tenant_billing'), $3 that kind's parameter object. The caller COMMITS before phase two.
--   SELECT public.op_begin_read($1, $2, $3::jsonb);

-- ReadLegalVersions -- phase two of the version list: $2 is the RAW ticket, $3/$4 the
-- page the ticket was bound to. One consuming UPDATE (session, kind, hash of ticket and
-- page, unconsumed, unexpired by the wall clock, created by a COMMITTED transaction),
-- then the page, newest first, capped at 200 rows.
--   SELECT version_id, slug, published_at, body_bytes, publisher_kind,
--          publisher_admin_id, publisher_name, is_current
--   FROM public.op_read_legal_versions($1, $2, $3, $4);

-- PublishLegal -- one new version and its 'legal_publish' audit row, one statement
-- (ADR 0020 §7). published_by is the session's operator; there is no actor argument.
--   SELECT public.op_publish_legal($1, $2, $3);

-- ============================================================================
-- OP-11 (migration 00029): the tenant list and one tenant's overview. Phase one of
-- both is BeginOperatorRead above, with kind 'tenants' ({page_number, page_size,
-- query}) or 'tenant_detail' ({tenant_id}). Inside both functions no row level
-- security applies (their owner is BYPASSRLS); the detail's statements name the tenant
-- themselves, and the list is bounded by its four columns and the 200-row ceiling.

-- ReadTenants -- phase two of the list: $2 is the RAW ticket, $3 the search term ('' for
-- every tenant), $4/$5 the page -- all bound in the ticket. The term matches a name as a
-- case-insensitive substring (strpos, no LIKE metacharacters), an admin's address
-- exactly (citext) -- only when the term contains '@' --, or the tenant's id when the
-- whole term is a hyphenated uuid; those two gates are the predicates by which phase
-- one writes the read's class ('address', 'id') into its audit row. Newest tenant first,
-- capped at 200 rows. Since 00063 (M10 OP-15) each row ends with suspended_at: when the tenant's
-- suspension began, NULL when it is not suspended.
--   SELECT tenant_id, tenant_name, created_at, plan, suspended_at
--   FROM public.op_read_tenants($1, $2, $3, $4, $5);

-- ReadTenantDetail -- phase two of the overview: $2 is the RAW ticket, $3 the tenant id
-- bound in it. Zero rows for an id that names no tenant; otherwise the identity and four
-- counts (locations; active employees, plaques and panel accounts), and -- since 00057 (M11
-- API-13a) -- the integration API's state: api_enabled_at (NULL while closed) and api_code; and
-- since 00063 (M10 OP-15) the suspension at the end: suspended_at and suspension_reason (both
-- NULL, or both set -- the reason a code of the closed set, returned as stored); and since 00166
-- (M17-42) the connected business's two marks: rms_connected_at and feed_corrections_from (NULL
-- while unset; the second is NULL whenever the first is).
--   SELECT tenant_id, tenant_name, created_at, plan, business_type,
--          location_count, active_employee_count, active_plaque_count, active_admin_count,
--          api_enabled_at, api_code, suspended_at, suspension_reason,
--          rms_connected_at, feed_corrections_from
--   FROM public.op_read_tenant_detail($1, $2, $3);

-- ============================================================================
-- OP-13 (migration 00030): one tenant's plaque inventory. Phase one is BeginOperatorRead
-- above, with kind 'tenant_plaques' and the overview's parameter object ({tenant_id}) --
-- the KIND tells the two reads' tickets apart. Inside the function no row level security
-- applies (its owner is BYPASSRLS); each of its three table references names the tenant,
-- and the definer holds no SELECT on either plaque key (the forms measured to fail: ADR
-- 0021, "OP-13 uygulama notu", PART I). Three of them, the writes' RETURNING *, do not
-- isolate the key grant: they need a write privilege on tags as well, which the definer
-- does not hold either, and each missing grant refuses them on its own (measured).

-- ReadTenantPlaques -- phase two of the inventory: $2 is the RAW ticket, $3 the tenant id
-- bound in it. Zero rows for an id that names no tenant; one row with NULL plaque columns
-- and plaque_count 0 for a tenant without plaques; otherwise one row per plaque, stock
-- first then by uid, capped at 200, every row carrying the tenant's name and plaque_count
-- (every plaque the tenant holds, counted before the cap). status is returned verbatim;
-- encoded_at is the one encode signal.
--   SELECT tenant_id, tenant_name, uid, status, location_id, location_name,
--          encoded_at, created_at, retired_at, replaced_by, last_ctr, plaque_count
--   FROM public.op_read_tenant_plaques($1, $2, $3);

-- ============================================================================
-- OP-14 (migration 00031): the operator's own audit log. Phase one is BeginOperatorRead
-- above, with kind 'operator_audit' and the parameter object {kind, page_number,
-- page_size}: kind '' (every kind) or one of operator_audit_log's kinds, page 1..1000. The
-- read's own 'read' row records the filter ({"filter": <kind>|"all"}) and the page.
-- tappa_operator holds no SELECT on operator_audit_log; this is the one way to read it.

-- ReadOperatorAudit -- phase two of the log: $2 is the RAW ticket, $3 the kind filter, $4/$5
-- the page -- all bound in the ticket. Newest first (at, then id), capped at 200 rows, the
-- OFFSET bounded at page 1000. The rows' detail is NOT returned raw: a closed list of shapes is
-- read out of it (search_class, filter_kind, legal_slug, legal_bytes) and every other shape
-- is detail_recognised = false with those columns NULL. Names come from platform_admins and
-- tenants by the ids each row carries.
--   SELECT audit_id, at, kind, session_id, actor_admin_id, actor_name,
--          target_admin_id, target_admin_name, target_tenant_id, target_tenant_name,
--          target_scope, page_number, page_size, search_class, filter_kind, legal_slug,
--          legal_bytes, detail_recognised
--   FROM public.op_read_audit($1, $2, $3, $4, $5);

-- ============================================================================
-- OP-12 (migration 00032): one tenant's billing months. Phase one is BeginOperatorRead above,
-- with kind 'tenant_billing' and the parameter object {tenant_id, page_number}: the page
-- 1..5, twelve of the tenant's own local months each (five pages are sixty months, the
-- tenant's own history depth). The read's 'read' row names the tenant and the page (page_size
-- 12) with detail {}. Inside the function no row level security applies (its owner is
-- BYPASSRLS); each of its three table references names the tenant. The definer reads the
-- columns the arithmetic needs -- the tenant's zone, plan, signup instant and price, the four
-- arguments of the billable predicate, the frozen month's figures -- and not
-- billing_periods.closed_by; it returns COUNTS, never an employee.

-- ReadTenantBilling -- phase two: $2 is the RAW ticket, $3 the tenant id and $4 the page, both
-- bound in it. Zero rows for an id that names no tenant; otherwise exactly twelve rows, newest
-- month first, page 1 holding the month the tenant is in (the wall clock read in its zone).
-- Each month is FROZEN (every figure read from billing_periods, none recomputed; closed_at;
-- no first_chargeable_month), LIVE (PreviewBillingPeriod's arithmetic over 00016's five
-- functions -- the third copy of it, held equal to the tenant's own path by a test; currency
-- NULL) or BEFORE SIGN-UP (after_signup false, every figure NULL -- never a zero). Money is
-- numeric at scale 2, never a float.
--   SELECT tenant_id, tenant_name, period_month, after_signup, frozen, period_from,
--          period_to, period_timezone, plan, first_chargeable_month, free_period, employee_count,
--          unstamped_employees, unit_price, currency, amount_due, closed_at, period_has_ended
--   FROM public.op_read_tenant_billing($1, $2, $3, $4);

-- TenantBillingStatementTimeout -- OP-12 phase B: phase two runs in a transaction of its own,
-- and this is that transaction's first statement. The operator's pool sets no
-- statement_timeout (0 on the server), and the read was measured taking seconds on a large
-- roster (ADR 0021's OP-12 note, L5), so the read carries its own bound: 15 000 ms, LOCAL to
-- the read's transaction -- it ends with it and never reaches the next user of the pooled
-- connection. A read past it is SQLSTATE 57014 and rolls back with its ticket's consumption;
-- the read's 'read' row, committed by phase one, stays. The number is not a parameter: SET
-- takes none, and this file carries no quoted literal.
--   SET LOCAL statement_timeout = 15000;

-- ============================================================================
-- OP-16 (migration 00034): one tenant's VAT number and verdict, and the operator's record of a
-- VIES re-check -- the first operator statement that CHANGES a tenant. Phase one of the read is
-- BeginOperatorRead above, with kind 'tenant_vat' and the overview's parameter object
-- {tenant_id} (00029's branch; the KIND tells the three reads' tickets apart); its 'read' row
-- names the tenant, no page, detail {}. Inside both functions no row level security applies
-- (their owner is BYPASSRLS): every reference to the tenant names p_tenant_id. The definer
-- reads the number and the verdict, writes the verdict and its time -- NOT the number -- and
-- appends the tenant's audit_log row (K6).

-- ReadTenantVAT -- phase two: $2 is the RAW ticket, $3 the tenant id, bound in it. Zero rows
-- for an id that names no tenant; otherwise one: the tenant's id and name, its VAT number and
-- the verdict on it (vat_verified NULL with vat_checked_at NULL: never asked; with a time: asked,
-- no answer; true / false: VIES's verdict).
--   SELECT tenant_id, tenant_name, vat_number, vat_verified, vat_checked_at
--   FROM public.op_read_tenant_vat($1, $2, $3);

-- RecordTenantVATCheck -- a one-phase write, RETURNS void: $2 the tenant, $3 the VAT number
-- the operator read and asked VIES about, $4 VIES's verdict (true or false; NULL -- "no answer"
-- -- is refused with 22023 and writes nothing). Bound to a committed read: unless $1's session
-- read $2 through ReadTenantVAT's first phase in an earlier, committed transaction, the same
-- 22023, and nothing is read from tenants, locked or written. In one call: the tenant's verdict
-- and its time (the wall clock), only if the tenant exists AND its number is still $3; then, only when that
-- changed the tenant, the tenant's audit_log row ('tenant.vat_rechecked', the operator as actor,
-- {actor_kind, before, after}, times in UTC, no number, `at` the same wall-clock read); and on
-- every accepted call the operator's 'tenant_vat_checked' row naming the tenant, detail {}. The
-- tenant is read by its id alone and the number compared in a variable (no statement names $3).
-- The answer is the same whatever the tenant held, whether the number matched or whether the
-- tenant exists -- but for a wait while another transaction holds an existing tenant's row
-- (ADR 0021's OP-16 note, LV3).
--   SELECT public.op_record_vat_check($1, $2, $3, $4);

-- M11 API-1 (migrations 00038 + 00039, K-22): the operator opens and closes a tenant's
-- integration API -- the ONLY writer of tenants.api_enabled_at and tenants.api_code. One-phase
-- writes, RETURNS void, the answer the same whatever the tenant held or whether it exists (an id
-- that names no tenant writes the operator's row alone). Inside both functions no row level
-- security applies: every reference to the tenant names $2, by its primary key alone. Since M11
-- API-13a OperatorDB's EnableTenantAPI / DisableTenantAPI call them (the tenant overview's two
-- forms), and op_read_tenant_detail returns api_enabled_at and api_code last (migration 00057).

-- EnableTenantAPI -- $2 the tenant, $3 its API code (the spec's `company`: ^[A-Z][A-Z0-9]{1,15}$,
-- else 22023 before anything is read). In one call, only if the tenant exists: api_enabled_at
-- keeps its first opening instant (or takes the wall clock), api_code becomes $3, and the
-- tenant's audit_log row ('tenant.api_enabled', {actor_kind, api_code}, `at` that wall clock);
-- on every accepted call the operator's 'tenant_api_enabled' row naming the tenant, detail {}.
--   SELECT public.op_enable_tenant_api($1, $2, $3);

-- DisableTenantAPI -- $2 the tenant. api_enabled_at becomes NULL and api_code is KEPT (punches
-- still carry it as their company); the tenant's 'tenant.api_disabled' row ({actor_kind}); the
-- operator's 'tenant_api_disabled' row on every accepted call.
--   SELECT public.op_disable_tenant_api($1, $2);

-- M11 API-1a (migration 00042; ADR 0027 §1): the operator's holdings. Three one-phase writes
-- and one two-phase read. The writes answer the same whatever they find (ADR 0021 §2 v 7,
-- B14): void (or the created id) on every accepted call, the operator's row on every accepted
-- call, the tenants' rows only when a membership changed; what happened is read back with
-- ReadHoldings. Inside the four functions no row level security applies: every statement names
-- $2/$3 -- the holding and the tenant -- explicitly.

-- CreateHolding -- $2 the holding's name (trimmed, 1..120 characters, no control character;
-- else 22023 before anything is written). An empty holding and the operator's 'holding_created'
-- row naming it ({"holding_id": ...}, no tenant). The answer is the new holding's id.
--   SELECT public.op_create_holding($1, $2);

-- AddHoldingMember -- $2 the holding, $3 the tenant. Under the holding's advisory lock and the
-- canonical tenants row locks, the tenant joins only if the holding and the tenant exist, the
-- tenant has no membership live or ended less than 60 seconds ago, every member's timezone is
-- the tenant's (K-36) and no member carries the tenant's API code; then 'tenant.holding_joined'
-- in the tenant's audit_log and 'tenant.holding_member_joined' in every other live member's. On
-- every accepted call the operator's 'holding_member_added' row naming the tenant and the holding.
--   SELECT public.op_add_holding_member($1, $2, $3);

-- RemoveHoldingMember -- $2 the holding, $3 the tenant. Under the same advisory lock, the
-- tenant's live membership (if any) ends at the wall clock; then 'tenant.holding_left' and, for
-- every remaining live member, 'tenant.holding_member_left'. On every accepted call the
-- operator's 'holding_member_removed' row.
--   SELECT public.op_remove_holding_member($1, $2, $3);

-- ReadHoldings -- phase one is BeginOperatorRead with kind 'holdings' and
-- {"page_number": n, "page_size": s}; phase two: $2 is the RAW ticket, $3/$4 the page, bound in
-- it. One row per membership (live first, then ended) and one per holding that never had a
-- member (NULL member columns); newest holding first; at most 200 rows.
--   SELECT holding_id, holding_name, holding_created_at, member_tenant_id, member_name,
--          member_timezone, member_api_code, joined_at, left_at
--   FROM public.op_read_holdings($1, $2, $3, $4);

-- ============================================================================
-- OP-15 (migration 00063): suspending a tenant and lifting the suspension -- two one-phase
-- writes, RETURNS void (ADR 0025 §2). Inside both functions no row level security applies
-- (their owner is BYPASSRLS): every statement that names a tenant names $2. The definer writes
-- the tenant's two suspension columns and nothing else of it, appends the tenant's audit_log
-- row (K6) and the operator's row. Not bound to a committed read: neither call tests a value
-- against a stored one (ADR 0025 §2, "Commit edilmiş okumaya bağ — GEREKMEZ").

-- SuspendTenant -- $2 the tenant, $3 the reason: one of 'non_payment', 'terms_breach',
-- 'security_hold', 'customer_request' (anything else, or a NULL, is refused with 22023 before
-- anything is read). The tenant's row is locked by its id alone (FOR NO KEY UPDATE); only if
-- it exists: one wall-clock read AFTER the lock, suspended_at kept if already set (else that
-- read) and the reason replaced, and the tenant's audit_log row ('tenant.suspended', the
-- operator as actor, {actor_kind, reason}, `at` the same read). On every accepted call the
-- operator's 'tenant_suspended' row naming the tenant, detail {}. The answer is the same
-- whatever the tenant held or whether it exists -- but for a wait while another transaction
-- holds an existing tenant's row (ADR 0025 limit 5).
--   SELECT public.op_suspend_tenant($1, $2, $3);

-- ReinstateTenant -- $2 the tenant (NULL is refused with 22023). The same order; only if the
-- tenant exists: both columns cleared and the tenant's 'tenant.reinstated' row ({actor_kind},
-- `at` the call's one wall-clock read) -- whether or not it was suspended; on every accepted
-- call the operator's 'tenant_reinstated' row.
--   SELECT public.op_reinstate_tenant($1, $2);

-- ============================================================================
-- M17-42 (migration 00166; ADR 0054): the connected business's two marks -- two one-phase writes,
-- RETURNS void, in OP-15's shape. Inside both functions no row level security applies: every
-- statement that names a tenant names $2. The definer writes the business's two mark columns and
-- nothing else of it, appends the business's audit_log row when its row was written (K6) and the
-- operator's row on every accepted call. The answer is the same whatever the business held or
-- whether it exists; what happened is read back through ReadTenantDetail.

-- SetRMSConnected -- $2 the business, $3 on (true) or off (false); a NULL is refused with 22023
-- before anything is read. On: rms_connected_at keeps its first instant (else the call's one
-- wall-clock read) and 'tenant.rms_connected_set'. Off: rms_connected_at becomes NULL -- only while
-- feed_corrections_from is NULL -- and 'tenant.rms_connected_cleared'. On every accepted call the
-- operator's 'rms_connected_set' / 'rms_connected_cleared' row naming the business, detail {}.
--   SELECT public.op_set_rms_connected($1, $2, $3);

-- SetFeedCorrections -- $2 the business, $3 on or off. On: feed_corrections_from keeps an open
-- feed's instant, or takes the call's -- only while rms_connected_at is set -- and
-- 'tenant.feed_corrections_opened'. Off: feed_corrections_from becomes NULL and
-- 'tenant.feed_corrections_closed'. On every accepted call the operator's 'feed_corrections_opened' /
-- 'feed_corrections_closed' row.
--   SELECT public.op_set_feed_corrections($1, $2, $3);

-- ============================================================================
-- Issue #37 phase 1 (migration 00107; ADR 0047 §10.2): the OAuth app registry. Four one-phase
-- writes and one two-phase read, mirrored by internal/db/operatoroauth.go. No secret value is ever
-- an argument: $5/$3 is the hex HMAC of the secret, $6/$4 its hint.
--
-- RegisterOAuthClient -- $2 the name (1..64, trimmed, 00093's isolate rule), $3 the redirect list
-- (1..5 addresses, each https-with-a-DNS-name or loopback, no query/fragment/userinfo, <= 512
-- bytes, no repeats), $4 the scopes (a non-empty subset of the closed set -- eight since 00167), $5 the secret's hash,
-- $6 its hint. Else 22023 before anything is written. The new app and the operator's
-- 'oauth_client_registered' row; the answer is the app's id.
--   SELECT public.op_register_oauth_client($1, $2, $3, $4, $5, $6);
--
-- RotateOAuthClientSecret -- $2 the app, $3/$4 the new hash and hint. The secret is replaced
-- unless the app is disabled; the operator's 'oauth_client_secret_rotated' row on every accepted call.
--   SELECT public.op_rotate_oauth_client_secret($1, $2, $3, $4);
--
-- SetOAuthClientRedirects -- $2 the app, $3 the whole new list (the rule above). Replaced unless
-- the app is disabled; the 'oauth_client_redirects_changed' row on every accepted call.
--   SELECT public.op_set_oauth_client_redirects($1, $2, $3);
--
-- DisableOAuthClient -- $2 the app. disabled_at, one way, unless already set; the
-- 'oauth_client_disabled' row on every accepted call. No tenant row is written.
--   SELECT public.op_disable_oauth_client($1, $2);
--
-- op_set_oauth_client_scopes (migration 00167, M17-43 S4; ADR 0021 note) -- NO GO CALLER YET: the operator's
-- screen is not built, and operator.go holds no wrapper until it is. $2 the app, $3 the whole new
-- scope list (a non-empty subset of the closed set; outside it, a NULL element or an empty list is
-- 22023 before anything is written). allowed_scopes replaced unless the app is disabled; no grant
-- or token is widened, and a narrowing takes effect on old tokens at once (the resolver intersects).
-- The 'oauth_client_scopes_changed' row ({client_id, before, after}) on every accepted call.
--   SELECT public.op_set_oauth_client_scopes($1, $2, $3);
--
-- ReadOAuthClients -- phase one is BeginOperatorRead with kind 'oauth_clients' and
-- {page_number, page_size}; phase two consumes the ticket and returns the page, newest app first,
-- never the secret's hash.
--   SELECT client_id, name, redirect_uris, allowed_scopes, secret_hint, secret_rotated_at,
--          created_at, created_by, created_by_name, disabled_at
--   FROM public.op_read_oauth_clients($1, $2, $3, $4);

-- ============================================================================
-- M16-55 (migration 00185; ADR 0051 §2.9.6): the business deletion requests. Three one-phase void
-- writes and one two-phase read, mirrored by internal/db/operatordeletion.go. Each write: $2 the
-- tenant, $3 the request (NULL is refused with 22023); the operator's row naming the tenant on EVERY
-- accepted call; the effect only by the request's state (the state filters are the locking reads'
-- WHEREs), lock order the request row, then tenants.
--
-- ApproveBusinessDeletion -- an open request: approved_at, and while the tenant is not suspended the
-- suspension (customer_request) with the tenant's 'tenant.suspended' row.
--   SELECT public.op_approve_business_deletion($1, $2, $3);
--
-- CancelBusinessDeletion -- a request neither cancelled nor completed: cancelled_at (the trigger clears
-- confirm_to), and when it was approved and the reason is still customer_request the suspension lifted
-- with the tenant's 'tenant.reinstated' row.
--   SELECT public.op_cancel_business_deletion($1, $2, $3);
--
-- RenotifyBusinessDeletion -- the operator's 'business_deletion_renotified' row, nothing else.
--   SELECT public.op_renotify_business_deletion($1, $2, $3);
--
-- ReadDeletionRequests -- phase one is BeginOperatorRead with kind 'deletion_requests' and {}; phase two
-- consumes the ticket, writes the 'business_deletion_read' row and returns the list, oldest first, never
-- the confirmation address.
--   SELECT id, tenant_id, tenant_name, requested_at, approved_at, completed_at, cancelled_at,
--          confirm_pending, confirm_attempts, days_left
--   FROM public.op_read_deletion_requests($1, $2);
