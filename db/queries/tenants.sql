-- tenants.sql -- reads of the tenant's own row, and the ONE write a customer may
-- make to it (M7-05).
--
-- TENANT SCOPE (CLAUDE.md section 4.5, belt + braces on RLS): the query carries an
-- explicit tenant_id predicate and runs inside db.(*DB).WithTenant. The tenant id
-- comes from a resolver or a verified session (ADR 0002 madde 7), never from the
-- client.
--
-- ⚠️ ON THIS TABLE THE SCOPE KEY IS `id`, NOT `tenant_id` (migration 00001, ADR 0002
-- madde 5), so `WHERE id = @tenant_id` IS the section 4.5 predicate here rather than
-- a lookup by primary key that happens to look like one. The RLS policy compares the
-- same column against app.tenant_id, which is what makes the belt and the braces
-- agree.
--
-- This file exists because M6-03 needed ONE fact -- what "today" means for this
-- business -- and there was nowhere honest to put it. The tap path never needed
-- it: every timestamp it handles is an instant, and CLAUDE.md section 6 keeps
-- instants in UTC. A DAY is the first thing this product has had to render that
-- is not an instant, and a day has no meaning without a zone.

-- name: GetTenantClock :one
-- The tenant's timezone -- the zone the panel's "day" is measured in.
--
-- 🔴 WHY THE PANEL CANNOT USE THE SERVER'S ZONE, OR THE BROWSER'S. Section 6 says
-- everything in the database is UTC and conversion happens at render; this query is
-- the render layer asking WHICH zone to convert to. Using the server's would make
-- the same business see a different day depending on where the VPS is; using the
-- browser's would let a client decide which records it is shown, and the client is
-- not the authority on anything here.
--
-- IT MATTERS MOST FOR THE OVERNIGHT SHIFT, which is the case section 5 keeps
-- returning to: Rusty Bar works 18:00-02:00, so a 02:00 check-out falls on the
-- NEXT calendar day in Malta and belongs to the next day's page. That is a
-- property of the day boundary, not a bug to be corrected -- the shift-aware view
-- is M6-07's report, and this query is what makes the boundary at least honest
-- and consistent rather than accidental.
--
-- timezone is NOT NULL DEFAULT 'Europe/Malta' (migration 0001), so this never
-- returns an empty zone for a row that exists; the caller still falls back to UTC
-- if the stored name is one the Go runtime cannot load, because an unparseable
-- zone must not cost the manager their page.
SELECT id, name, timezone
FROM tenants
WHERE id = @tenant_id;

-- name: CreateTenant :one
-- Creates a business. THE FIRST WRITE INTO `tenants` THAT ANY APPLICATION PATH IN
-- THIS PRODUCT HAS EVER MADE (M7-02): until this query, `INSERT INTO tenants`
-- appeared only in test/fixtures/seed.sql and in test helpers, which is the fact
-- migration 00011 built a risk boundary on and said would expire here.
--
-- 🔴 THE CALLER SUPPLIES `id`, AND IT IS NOT A STYLE CHOICE -- IT IS THE ONLY SHAPE
-- THAT CAN WORK. `tenants` is the one table whose RLS policy scopes on `id` rather
-- than on `tenant_id` (migration 00001, ADR 0002 madde 5), so the WITH CHECK compares
-- the inserted `id` against app.tenant_id. A row taking the column DEFAULT
-- gen_random_uuid() would produce an id the transaction's context has never heard
-- of, and every such INSERT fails the policy. Migration 00016 says the same from the
-- privilege side and is why `id` is in the INSERT grant at all: "without INSERT on
-- `id` the application could not create a tenant".
--
-- ⚠️ SO THE TENANT CONTEXT IS SET TO A ROW THAT DOES NOT EXIST YET, which reads
-- alarming and is the safest possible thing to do with an unauthenticated caller.
-- The whole transaction runs under app.tenant_id = <the new id>, and under that
-- context RLS makes EVERY table in the schema empty: there is no row anywhere whose
-- tenant_id equals a uuid nothing has ever used. The wizard therefore runs with
-- strictly LESS reach than any authenticated panel request, not more.
--
-- 🔴 AND THE VALUE IS NEVER THE CALLER'S. internal/domain/signup mints it with
-- uuid.NewRandom (crypto/rand) inside the provisioning call; no field of the sign-up
-- form, no cookie and no query parameter reaches it. That is what stops the obvious
-- attack on the paragraph above -- a stranger naming somebody else's tenant id and
-- getting a transaction scoped to it. TestSignupProvision_TenantIDIsNeverTakenFromTheRequest
-- asserts it at the boundary.
--
-- THREE COLUMNS ARE ABSENT FROM THE INSERT LIST AND TAKE THEIR DEFAULTS: `plan`
-- ('founding'), `price_per_employee_month` (1.50) and `created_at` (now()). That is
-- migration 00016's decision, enforced by privilege rather than by this file --
-- tappa_app has no INSERT on any of the three, so naming one here would not compile
-- against the database. A new customer gets the founding offer and the published
-- price, which is exactly what the landing page sells.
--
-- vat_number is globally UNIQUE (migration 00001), so a second registration of the
-- same business fails with 23505 rather than creating a duplicate tenant. The
-- boundary turns that into a plain sentence on the form; it is NOT an enumeration
-- concern worth hiding, because a VAT number is public data that anyone can put into
-- VIES.
INSERT INTO tenants (
    id, name, vat_number, business_type, structure, timezone,
    vat_verified, vat_checked_at
)
VALUES (
    @id, @name, @vat_number, @business_type, @structure, @timezone,
    sqlc.narg('vat_verified'), sqlc.narg('vat_checked_at')
)
RETURNING id, name, vat_number, business_type, structure, plan, timezone,
          price_per_employee_month, vat_verified, vat_checked_at, created_at;

-- name: GetTenantAccount :one
-- The business's own facts, for the account settings screen (M7-05).
--
-- 🔴 IT IS A SEPARATE QUERY FROM GetTenantClock RATHER THAN A WIDENING OF IT, AND THE
-- REASON IS THE CALLER LIST. GetTenantClock is read on EVERY panel render that needs a
-- day boundary -- the transactions section, the review queue, the reports, the plaque
-- stamps, the policy history -- and widening it would put the VAT number and the VAT
-- verdict into every one of those code paths for the sake of one screen. Two queries
-- keep "which columns can reach which screen" a fact grep can answer.
--
-- ⚠️ `plan` AND `price_per_employee_month` ARE DELIBERATELY ABSENT. They are the
-- commercial terms, which migration 00016 made the operator's rather than the
-- customer's, and M6-12 phase B closed the READ side of them to owners only at
-- /admin/billing. A settings screen that printed them would re-open that side door for
-- every manager, which is the widest possible reading of the narrowest possible gate.
--
-- vat_verified and vat_checked_at (migration 00017) ARE selected, and this is the first
-- statement anywhere in the product that reads them back. Their four states are
-- described where they are declared; the display sentence lives in internal/handler.
--
-- staff_shift_visible (00116, M16-45) is the owner's "these are my staff's real shifts" switch,
-- drawn on this screen beside the business's other facts; staff_password_signin (00182, M16-51) the
-- owner's "staff may sign in to the app with a password" switch.
SELECT id, name, vat_number, business_type, timezone,
       vat_verified, vat_checked_at, created_at, staff_shift_visible, staff_hours_weeks,
       staff_password_signin
FROM tenants
WHERE id = @tenant_id;

-- name: GetTenantStaffShiftVisibleForUpdate :one
-- The switch's value BEFORE an owner's change, locked, for the trail's "before" (Accounts.Save's
-- rule: the row describes the change that happened, not one read a moment earlier).
SELECT staff_shift_visible
FROM tenants
WHERE id = @tenant_id
FOR UPDATE;

-- name: SetTenantStaffShiftVisible :execrows
-- The owner's switch (M16-45, ADR 0050 (iv)). The one column 00116 grants.
UPDATE tenants
SET staff_shift_visible = @staff_shift_visible
WHERE id = @tenant_id;

-- name: GetTenantStaffPasswordSigninForUpdate :one
-- The password sign-in switch BEFORE an owner's change, locked, for the trail's "before" (M16-51).
SELECT staff_password_signin
FROM tenants
WHERE id = @tenant_id
FOR UPDATE;

-- name: SetTenantStaffPasswordSignin :execrows
-- The owner's "staff may sign in to the app with a password" switch (M16-51, ADR 0051 §2.8, Q56 (b)), and
-- signup.Provision's switching a NEW business on in its registration's transaction. The one column 00182
-- grants on tenants. It opens nothing alone: the business must also be in TAPPA_STAFF_PASSWORD_TENANTS.
UPDATE tenants
SET staff_password_signin = @staff_password_signin
WHERE id = @tenant_id;

-- name: GetTenantStaffHoursWeeksForUpdate :one
-- The My hours window BEFORE an owner's change, locked, for the trail's "before" (M16-30).
SELECT staff_hours_weeks
FROM tenants
WHERE id = @tenant_id
FOR UPDATE;

-- name: SetTenantStaffHoursWeeks :execrows
-- The owner's My hours setting (M16-30): NULL is off, else 1, 2, 4 or 13 whole weeks (00117's CHECK).
UPDATE tenants
SET staff_hours_weeks = sqlc.narg('staff_hours_weeks')::smallint
WHERE id = @tenant_id;

-- name: GetTenantStaffHours :one
-- What the staff app's My hours read needs about the business (M16-31): the window and the zone
-- (the window is whole weeks in the business's zone).
SELECT staff_hours_weeks, timezone
FROM tenants
WHERE id = @tenant_id;

-- name: UpdateTenantAccount :one
-- Rewrites the three facts a business may change about itself (M7-05).
--
-- 🔴 THE THREE COLUMNS tappa_app MAY UPDATE, AND THE TWO ABSENCES ARE THE DECISION
-- RATHER THAN AN OVERSIGHT. Migration 00016 granted
-- UPDATE (name, vat_number, business_type, structure, timezone) and this statement
-- named only name, business_type and timezone; migration 00024 (M10 Faz 0 OP-3)
-- then closed the grant to the same three, so the two absences below are the
-- schema's as well as this statement's.
--
--   vat_number  ABSENT. It is globally UNIQUE (migration 00001), so a self-service
--               edit is the one write on this screen with a CROSS-TENANT effect: a
--               business can take a number no tenant holds yet and thereby refuse
--               another business its registration (measured -- the wizard answers
--               23505 and tells the visitor the business is already registered).
--               And it would strand the pair beside it: tappa_app holds no UPDATE on
--               vat_verified / vat_checked_at at all (migration 00017 granted INSERT
--               only), so the row would keep saying "VIES confirmed this" about a
--               number VIES has never seen -- a claim the product has not measured,
--               which is section 4.6 read as a statement rather than as a verdict.
--   structure   ABSENT FROM THE SET LIST *AND* FROM RETURNING, AND THE SECOND HALF IS
--               A CORRECTION. Nothing reads it after CreateTenant -- pinned by
--               TestSignupStructure_DecidesNothingAfterSignUp, which bans the READ
--               outside the sign-up path and turned red when this screen tried to print
--               it. So the column is not selected at all: an editable control would
--               have been a control over nothing, and a read-only one would have made
--               this the first reader of a field the wizard's wording promises decides
--               nothing.
--
-- 🔴 THE UPDATE CARRIES ITS OWN section 4.5 PREDICATE (`id = @tenant_id`) AND IS NOT
-- LEFT TO RLS. Belt and braces: without it a statement that reached this file with the
-- wrong context would rewrite whatever row the policy did allow.
--
-- RETURNING is the FULL row, not the three columns, because the screen re-renders from
-- what was stored rather than from what was posted -- so a value the database
-- normalised, or a column somebody else changed in between, is what the customer sees.
UPDATE tenants
SET name          = @name,
    business_type = @business_type,
    timezone      = @timezone
WHERE id = @tenant_id
RETURNING id, name, vat_number, business_type, timezone,
          vat_verified, vat_checked_at, created_at;

-- name: GetTenantSuspended :one
-- Whether the operator has suspended this business (ADR 0025 §1; 00063's suspended_at) -- the ONE
-- read of /v1's suspension checkpoint (M11 API-4b; ADR 0028 §10; internal/handler/api/suspension.go).
-- It runs INSIDE the write's own transaction (apikey.Writes.Run, the key's tenant context), so the
-- answer and the write it decides are one transaction's.
--
-- 🔴 A PLAIN READ -- NO ROW LOCK, AND THAT IS THE MEASURED DECISION (API-4b; ADR 0028 §10 "API-4b
-- eki"). FOR KEY SHARE does not conflict with the operator's FOR NO KEY UPDATE, so it would order
-- nothing; FOR SHARE does, and it would make op_suspend_tenant wait for every /v1 write of the
-- business in flight -- and share lockers that keep arriving are granted past the waiting operator
-- (measured: 3 overlapping writers, 23-204 grants in 0.5-4.5 s of waiting; a lock_timeout does not
-- bound it, each wait starts its own). The suspended party could hold off its own suspension. The
-- price of the plain read, named: a write that read "not suspended" before the suspension committed
-- may commit after it -- one write per request already past this read, and in total every request in
-- flight at the suspension's commit (bounded by RequestTimeout and idle_in_transaction_session_timeout,
-- 30 s each, the pool and the key bucket); the panel gate's own semantics (ADR 0025 limit 6: "the
-- effect is on the next request").
--
-- §4.5: `id = @tenant_id` is the explicit predicate (tenants is scoped by its own id -- see this
-- file's header) and the transaction's app.tenant_id is RLS's. A business that does not exist, or
-- one RLS hides, is no row: pgx.ErrNoRows, which the checkpoint answers as an outage (503), never
-- as "not suspended".
SELECT (suspended_at IS NOT NULL)::boolean AS suspended
FROM tenants
WHERE id = @tenant_id;

-- name: GetTenantRMSConnected :one
-- Whether the operator has marked this business connected to its RMS (M17-42's mark, 00166's
-- rms_connected_at). SEVEN READERS: the panel's (M17-55, and M17-54's drawing and early refusals;
-- tenant.Staff.Connected), /v1's employment gate (M17-43; tenant.Staff.EmploymentOpen), since M17-44 GET /v1/shifts'
-- `authoritative` (ledger.Reader.Shifts -- read in the shifts read's own transaction, beside its rows; it gates nothing
-- there, false answers authoritative true), since M17-47 the week lock's writers (worklock: the panel's lock and unlock
-- rules, and the /v1 venue lock, each in its own write's transaction; a row-less business is an error), the Work Hours
-- grid (its presses) and the tap's week lock step (checkin, in a savepoint of the decision's transaction, only while
-- the parity switch is on), and since M17-54 the panel's gate on the connected system's fields (tenant's
-- rmsConnectedTx, in each write's own transaction: writeEmployment, SetPayType, Move and SaveVenue; a row-less business
-- is an error, never "not connected"). M17-44b's closure of the panel's slices reads the mark with its own FOR SHARE
-- statement (LockTenantRMSConnected), not this one. For the gate:
-- a business that is not marked does not have the sub-resource (404, the unknown route). A plain read
-- in its own bounded transaction, before the route's work: a mark cleared while a request is past
-- this read lets that one request finish (the gate decides the next request, as the suspension gate
-- does -- ADR 0025 limit 6). §4.5: `id = @tenant_id` is the explicit predicate and app.tenant_id is
-- RLS's; a business that does not exist, or one RLS hides, is no row -- pgx.ErrNoRows, answered as an
-- outage (503), never as "open".
SELECT (rms_connected_at IS NOT NULL)::boolean AS connected
FROM tenants
WHERE id = @tenant_id;

-- name: GetTenantWeekLockRange :one
-- The business's zone and its first instant (00001's created_at): the range a connected system's week lock may name
-- (M17-47 choice 1) -- from the week the business was created in, in its own zone, to the business's current week. Read
-- in the /v1 week lock's own transaction, before any statement that carries the asked week (CLAUDE.md §7: the client's
-- date is checked in Go, never sent to a query out of range). §4.5: `id = @tenant_id` is the explicit predicate and
-- app.tenant_id is RLS's; a business with no row is pgx.ErrNoRows, an error, never "in range".
SELECT timezone, created_at
FROM tenants
WHERE id = @tenant_id;

-- name: LockTenantRMSConnected :one
-- Whether the operator has marked this business connected to its RMS (00166's rms_connected_at), held FOR SHARE to the
-- end of the plan write's transaction (M17-44b choice 6, K-b (i)): op_set_rms_connected's UPDATE waits for a write that
-- read the mark, and a write waits for an UPDATE in flight -- so the mark the write decided on is the mark at its commit,
-- which 00178's closure belt reads again. Both writers read it (the panel's slice arm, CopyWeek, ApplyTemplate; the
-- /v1 replace). FOR SHARE needs UPDATE on a column of tenants (TestShiftsWrite_TheAppMayLockTheTenantRowForShare).
-- §4.5: `id = @tenant_id` is the explicit predicate; no row (RLS hides it, or no such business) is pgx.ErrNoRows -- an
-- outage, never "not connected".
-- THE NAMED COST (GetTenantSuspended's API-4b measurement is the precedent): FOR SHARE conflicts with every UPDATE of
-- the business's tenants row -- op_set_rms_connected, and the owner's own settings saves (UpdateTenantAccount, the
-- staff switches) -- so they wait for the plan writes in flight, and share lockers that keep arriving can be granted
-- past a waiting UPDATE. The card chose it (K-b (i)) so the mark cannot change under a write; the plan writes are
-- short, panel- or RMS-paced, and the tap path never takes this lock.
SELECT (rms_connected_at IS NOT NULL)::boolean AS connected
FROM tenants
WHERE id = @tenant_id
FOR SHARE;

-- name: GetTenantFeedCorrectionsFrom :one
-- When the operator opened this business's corrections (M17-46's switch, 00166's feed_corrections_from), NULL while
-- closed -- the ONE read of GET /v1/manual-records' switch (M17-53; tenant.FeedCorrections, behind ledger's
-- CorrectionsSwitch). It runs in the manual records read's own transaction, under that read's statement bound
-- (tenant.APIReadTimeout), before the page: a record is listed only when written at or after the instant it answers.
-- §4.5: `id = @tenant_id` is the explicit predicate and app.tenant_id is RLS's; a business that does not exist, or one
-- RLS hides, is no row -- pgx.ErrNoRows, answered as an outage (503), never as "open" and never as "closed".
SELECT feed_corrections_from
FROM tenants
WHERE id = @tenant_id;

-- name: SetTenantDayCutoff :one
-- The business level of the business-day cutoff (M15-02, migration 00064, ADR 0032
-- §A.2): the wall-clock time at which every business day of this tenant starts unless
-- a branch, department or person overrides it. NOT NULL -- the business level never
-- inherits; it is the end of GetEmployeeForTap's coalesce. tappa_app's UPDATE on
-- tenants is a column list (00024) and 00064 adds day_cutoff to it, nothing else.
-- WRITES THE SETTING ONLY. Who may change it, the shift-conflict warning, the
-- confirmation and the audit_log row are the panel's (M15-07, ADR 0032 §A.7); this
-- statement is the one write those all go through. It carries its own section 4.5
-- predicate (tenant_id) and is not left to RLS. RETURNING is what was stored, so
-- the screen re-renders from the database, not from the form.
UPDATE tenants
SET day_cutoff = @day_cutoff
WHERE id = @tenant_id
RETURNING id, day_cutoff;

-- name: GetAPIBusiness :one
-- GET /v1/business (issue #37, ADR 0047 §8.4, OA-2): the credential's business as the integration API
-- names it -- its id, its name and its company code (tenants.api_code, NULL until the operator opens
-- the API). WithTenant + the explicit id: the ONE business the key or the grant resolved to.
SELECT id, name, api_code
FROM tenants
WHERE id = @tenant_id;
