-- locations.sql -- tenant-scoped location reads for proof-of-place, plus the one
-- read the activation page needs. EVERY query here carries an explicit tenant_id
-- filter (CLAUDE.md section 4.5, belt + braces on RLS).
--
-- WHY wifi_ssid IS IN THE TWO PROOF-OF-PLACE QUERIES BELOW, since it is NOT
-- proof of anything (00010): because leaving it out is the change, not putting it
-- in. Both column lists mirror the whole table, which is what makes sqlc map them
-- onto the shared `store.Location` model. Measured on 00010 before this edit: with
-- wifi_ssid missing from the lists, sqlc v1.28 stopped using Location and emitted
-- two near-identical ten-field structs instead (GetLocationByIPRow,
-- ListLocationsForTenantRow), changing both function signatures. Naming the column
-- keeps the canonical mapping and costs one text field per row. NOTHING ON THE TAP
-- PATH READS IT -- the decision engine takes static_ips and gps_lat/gps_lng
-- (section 5, row 6); wifi_ssid is display data, and 00010 explains at length why
-- it must never become a decision input.
--
-- THE SAME HOLDS FOR external_ref AND active (migration 00037, M11): they are named
-- for the mapping, and NOTHING ON THE TAP PATH READS EITHER -- external_ref is the
-- integrator's identity and active is a label (K-20: the decision engine never sees
-- it). Measured on 00037: without them sqlc emitted GetLocationByIPRow and
-- ListLocationsForTenantRow again.
--
-- AND FOR day_cutoff (migration 00064, M15-02): named for the mapping. Neither query
-- is the place the cutoff is read -- GetEmployeeForTap resolves it, through the
-- employee's PROFILE branch, never the tapped or matched one (ADR 0032 §A.2).

-- name: GetLocationByIP :one
-- Proof-of-place, IP side (CLAUDE.md section 5, row 6): the location whose
-- static_ips contains the request source IP. static_ips is cidr[]; the source is
-- matched with @src::inet <<= ANY(static_ips), which is TRUE when the address
-- falls inside any configured range (a single IP is a /32, an ISP block a /29,
-- etc.). An unconfigured location has static_ips = '{}', so <<= ANY('{}') is
-- cleanly FALSE and it never matches (proof falls back to GPS).
--
-- 🔴 COUNTED LIMIT, AND IT IS PINNED BY A TEST RATHER THAN ONLY WRITTEN (backlog
-- T40): `<<=` is pure containment, so a stored "0.0.0.0/0" makes this query answer
-- "yes, that address belongs to this venue" for EVERY address on earth, the union
-- spelling ("0.0.0.0/1" + "128.0.0.0/1") does the same across two entries, and 24
-- entries can spell it while omitting only RFC 5737's never-routed 192.0.2.0/24.
-- The one predicate that refuses such a list lives in Go (netx.TooWideForProofOfPlace):
-- the write side refuses to STORE it and tap.ipMatches refuses to READ it as
-- evidence. Neither runs inside SQL, and a partial SQL copy was deliberately NOT
-- added -- `masklen(q) = 0` would close the single-entry spelling and none of the
-- others, i.e. a second, WEAKER rule, which is precisely the drift that let the
-- union through in the first place. Measured: this query has no production caller (the tap
-- path uses GetLocationForTap, which is keyed by the resolved tag and hands
-- static_ips to Go). internal/db/store_test.go's
-- TestGetLocationByIP_MatchesEverybodyWhenARangeDoes is the sign hung on this
-- sleeping surface.
SELECT id, tenant_id, name, static_ips, gps_lat, gps_lng, shift_start, shift_end,
       overnight, created_at, wifi_ssid, external_ref, active, day_cutoff
FROM locations
WHERE tenant_id = @tenant_id
  AND @src::inet <<= ANY(static_ips);

-- name: ListLocationsForTenant :many
-- GPS fallback path (CLAUDE.md section 5, row 6): when no IP matches, the domain
-- computes the haversine distance from the tap's GPS to each location and checks
-- the < 150 m radius. Returns every location in the tenant so that check can run.
SELECT id, tenant_id, name, static_ips, gps_lat, gps_lng, shift_start, shift_end,
       overnight, created_at, wifi_ssid, external_ref, active, day_cutoff
FROM locations
WHERE tenant_id = @tenant_id
ORDER BY name;

-- name: GetLocationWiFi :one
-- THE ACTIVATION READ (M5-02 phase B / Q14): the network name the page asks the
-- employee to join, for ONE location. Separate from the two queries above on
-- purpose -- neither of them is the activation path. GetLocationByIP is keyed by
-- the source IP, which is exactly what the employee does not have yet at the
-- moment we ask them to join the network, and ListLocationsForTenant returns the
-- whole tenant when the page needs one row.
--
-- KEYED BY LOCATION ID, AND THAT ID IS SERVER-SIDE. The activation flow already
-- holds it: ConsumeInviteAndActivate (db/queries/invites.sql) RETURNS
-- e.location_id for the employee it just activated. So phase B passes a value the
-- database produced, not one the client chose. Stated as intent for the caller,
-- NOT as a guarantee this query can enforce -- it cannot see where its argument
-- came from. What it does enforce is the tenant boundary: the explicit tenant_id
-- predicate plus the RLS policy mean an id from another tenant returns no row
-- (measured in internal/db/locations_test.go), so the worst a wrong id can do is
-- name another location OF THE SAME TENANT.
--
-- NARROW ON PURPOSE: id, tenant_id, name, wifi_ssid. static_ips, GPS and the
-- shift columns are not returned because the activation page has no use for them
-- -- the same "no more columns than needed" rule the resolver functions follow
-- (00003/00004/00009). name comes along so the page can say WHICH venue's network
-- it means; a venue with several locations would otherwise show a bare SSID.
--
-- wifi_ssid IS NULL means "this location has no network to show" (00010) and the
-- page skips the step. That is not an error and must not be rendered as one: a
-- skipped WiFi step costs the IP half of proof-of-place on later taps (section 5,
-- row 6), it does not cost the activation.
--
-- SECOND CALLER (M5-04): the TAP PAGE names the venue an employee just tapped
-- (internal/domain/tenant.Directory.TapPage). It reads `name` and ignores
-- wifi_ssid. The "server-side id" intent above still holds and is worth
-- restating for that path: the id comes from resolving the TAG (resolve_tag_by_uid
-- maps a plaque uid to its location), so the client supplies a uid and the
-- DATABASE supplies the location. The tenant is the SESSION's, not the tag's, so
-- a plaque belonging to another tenant returns NO ROW -- which is how the tap
-- page avoids rendering one tenant's venue name to another tenant's employee.
-- That is a DISCLOSURE choice, not the isolation decision: whether such a tap is
-- allowed is sys:tenant-mismatch's answer at POST time (hand-off N5).
SELECT id, tenant_id, name, wifi_ssid
FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id;

-- name: GetLocationForTap :one
-- PROOF OF PLACE FOR ONE LOCATION -- the TAPPED one (M5-05). This is the third
-- proof-of-place query and the three do not overlap: GetLocationByIP asks "which
-- location does this address belong to" (a search), ListLocationsForTenant asks
-- "where are all of them" (a scan), and this asks "what is the evidence AT the
-- plaque that was actually touched".
--
-- WHY THE TAPPED LOCATION AND NOT A SEARCH. §5 matches a tap against the venue
-- whose plaque is in front of the person, which the TAG resolves to -- never
-- against whichever venue happens to own the source address, and never against
-- the employee's profile location (a chain moves people between branches). So the
-- id comes from resolving the tag, the DATABASE supplies it, and the caller
-- supplies only a uid.
--
--   * static_ips  -> the IP half of proof of place (50 of 100 trust points). An
--                    unconfigured location carries '{}' and simply never matches,
--                    which drops the tap to the GPS path rather than failing it.
--   * gps_lat/lng -> the backup half. numeric, never float (section 6).
--   * shift_*     -> the LOCATION shift, used for lateness when the employee has
--                    no department shift (§5, M4-05). Nullable: a location with
--                    no shift means lateness is not computed, not that it is zero.
--
-- NO ROW is returned for an id belonging to another tenant -- the explicit
-- tenant_id predicate plus RLS (section 4.5, belt and braces). That is NOT how a
-- cross-tenant tap is refused: refusing it is sys:tenant-mismatch's decision and
-- it must be RECORDED (hand-off N5). All this does is make sure the decision is
-- never made on another tenant's evidence.
SELECT id, tenant_id, name, static_ips, gps_lat, gps_lng,
       shift_start, shift_end, overnight
FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id;

-- ---------------------------------------------------------------------------
-- THE LOCATIONS SECTION (M6-06 phase A). Everything above this line is on the
-- TAP PATH and its behaviour is unchanged by this task; everything below is the
-- panel's own reads and its writes.
--
-- 🔴 WHY THE SPLIT IS WORTH A HEADER. The four queries above answer DECISION
-- questions -- which venue owns this address, where are they all, what is the
-- evidence at the plaque that was touched -- and their column lists are pinned to
-- the shape sqlc maps onto store.Location (see the file header). The three below
-- answer an ADMINISTRATIVE question and are free to select what a form needs.
-- Merging them would make one query serve two audiences and the stricter one
-- would lose, which is the argument departments.sql already makes for its own
-- split.
--
-- 🔴 THESE WRITES CHANGE HOW LATER TAPS ARE JUDGED, WHICH IS WHY THEY ARE NOT
-- ORDINARY SETTINGS. static_ips is the IP half of proof of place (section 5 row
-- 6, 50 of 100 trust points), gps_lat/gps_lng are the backup half, and the shift
-- columns are what lateness is measured against. Emptying static_ips on a venue
-- does not fail anything and raises no error -- it silently moves every future
-- tap there onto the GPS path, and a tap with neither lands on `flag` (row 7).
-- internal/domain/tenant/venue.go records the before/after of all three in
-- audit_log for exactly that reason: `locations` carries no updated_at, so the
-- trail is the only place a change of judgement leaves a mark.
--
-- TENANT SCOPE (section 4.5, belt + braces on RLS): every statement below binds
-- tenant_id to the caller's parameter as a top-level conjunct of its OWN WHERE,
-- and runs inside db.(*DB).WithTenant.

-- name: ListPanelLocations :many
-- The venues as the panel lists them, with the number of departments inside each.
--
-- IT IS NOT ListLocationsForTenant AND MUST NOT BECOME IT. That query is on the
-- GPS fallback path of the decision engine and its column list is pinned to
-- store.Location; this one carries a count the engine has no use for and would
-- pay for on every tap.
--
-- 🔴 THE DEPARTMENT COUNT'S OWN tenant_id IS BOUND TO THE PARAMETER, NOT TO
-- l.tenant_id. The correlated form (`d.tenant_id = l.tenant_id`) reads as
-- equivalent and is not: it scopes the subquery to whatever the OUTER row
-- happens to be rather than to the caller, which is the shape
-- internal/domain/tenant/query_test.go lists as unscoped ("another column, not
-- the parameter"). RLS would still block it; the belt is what makes the second
-- defence visible.
--
-- LIMIT/OFFSET, NOT A KEYSET CURSOR, and the difference from the roster is a
-- measurement rather than a preference. A payroll is unbounded -- the employees
-- section pages at 50 because walking one is a design promise (rosterDesignCeiling)
-- -- whereas a venue list is bounded by the buildings a business operates in.
-- Measured on the development database (2026-08-08): the largest SINGLE tenant has
-- 9 locations and the largest has 5 departments; across the whole table the mean
-- per tenant is under 2. (Absolute row counts are deliberately not quoted here:
-- the development database grows on every suite run -- 117 553, 117 775 and
-- 121 030 were all measured on 2026-08-08. The PER-TENANT maximum is what this
-- bound rests on, and it does not move.) The bound below is therefore a CEILING that says
-- so when it is reached, not a pager.
SELECT l.id, l.name, l.static_ips, l.gps_lat, l.gps_lng,
       l.shift_start, l.shift_end, l.overnight, l.wifi_ssid, l.created_at,
       l.external_ref,
       (SELECT count(*) FROM departments d
         WHERE d.tenant_id = @tenant_id
           AND d.location_id = l.id) AS department_count
FROM locations l
WHERE l.tenant_id = @tenant_id
  -- 🔴 THE SCOPE (M17-04, ADR 0052 Ç1): a branch manager's venues are the request's view -- before the LIMIT.
  AND (sqlc.arg('scope_all')::boolean OR l.id = ANY(sqlc.arg('scope_locations')::uuid[]))
ORDER BY l.name, l.id
LIMIT @row_limit;

-- name: GetPanelLocation :one
-- One venue, for the edit form and for the BEFORE half of the audit row.
--
-- 🔴 IT IS READ INSIDE THE WRITE'S TRANSACTION so the trail describes the row the
-- UPDATE is about to change rather than a snapshot taken a round trip earlier --
-- the shape internal/domain/tenant/staff.go established for employees and for the
-- same reason: audit_log is append-only, so a trail row that describes a state
-- that never existed cannot be corrected.
--
-- NO ROW is returned for an id belonging to another tenant (explicit predicate +
-- RLS), which the caller turns into "no such venue in this business" rather than
-- into a 500 or into an answer about whether that id exists elsewhere.
SELECT id, tenant_id, name, static_ips, gps_lat, gps_lng,
       shift_start, shift_end, overnight, wifi_ssid, created_at, external_ref
FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id;

-- name: CreateLocation :one
-- Adds a venue.
--
-- 🔴 THE TENANT IS SELECTED, NOT ASSIGNED, AND THAT SHAPE WAS CHOSEN BY A TEST
-- GOING RED. The obvious spelling is `INSERT ... VALUES (@tenant_id, ...)`, and it
-- is the ONE shape the section 4.5 belt cannot see: an INSERT ... VALUES has no
-- WHERE and cannot have one, so the scanner in
-- internal/domain/tenant/query_test.go finds no statement to check and its
-- per-query anti-vacuity guard reports that it checked NOTHING (measured: that is
-- exactly what happened when this query was first written that way). The belt's
-- own comment said "no query this package calls inserts anything", which this task
-- made false.
--
-- Reading the tenant row instead gives the statement a scoped source, so the belt
-- checks it like any other: subject `tenants`, whose scope column is its own id
-- (migration 00001's policy says so). It also buys a real guarantee rather than
-- only a satisfied scanner -- the INSERT cannot happen at all unless the caller's
-- tenant row is VISIBLE under RLS, which is the same "join it rather than assign
-- it" argument MoveEmployee and CreateDepartment make for locations.
--
-- ⚠️ THIS IS THE SECOND DEFENCE, NOT THE ONLY ONE. The RLS policy's WITH CHECK on
-- `locations` (migration 00002) is what actually refuses a foreign tenant_id, and
-- the caller never supplies the value anyway: it comes from the resolved panel
-- session, never from the request.
--
-- 🔴 NULL IS PASSED THROUGH FOR EVERY OPTIONAL COLUMN AND IS NEVER DEFAULTED TO A
-- ZERO. A shift of NULL means "lateness is NOT COMPUTED for this venue"; 00:00
-- means "the shift starts at midnight" and would silently make every arrival late.
-- A GPS of NULL means "no coordinate registered"; 0,0 is a real point in the Gulf
-- of Guinea that passes the gps_pair CHECK and would put every tap 5 000 km from
-- its venue. The pair CHECKs (locations_gps_pair, locations_shift_pair) refuse a
-- half-filled pair; nothing in the schema can refuse a plausible zero, so the
-- boundary that builds these arguments is the only guard and it is tested.
INSERT INTO locations (
    tenant_id, name, static_ips, gps_lat, gps_lng,
    shift_start, shift_end, overnight, wifi_ssid
)
SELECT t.id, @name, @static_ips, sqlc.narg('gps_lat'), sqlc.narg('gps_lng'),
       sqlc.narg('shift_start'), sqlc.narg('shift_end'), @overnight, sqlc.narg('wifi_ssid')
FROM tenants t
WHERE t.id = @tenant_id
RETURNING id, tenant_id, name, static_ips, gps_lat, gps_lng,
          shift_start, shift_end, overnight, wifi_ssid, created_at;

-- name: UpdateLocation :one
-- Rewrites a venue's configuration.
--
-- 🔴 EVERY COLUMN IS ASSIGNED, INCLUDING THE ONES BEING CLEARED, and that is the
-- point rather than an oversight. A partial update ("only write what changed")
-- would need a way to say "leave this alone" that is distinct from "make this
-- NULL", and the two states this screen most needs to express are exactly
-- "clear the coordinates" and "clear the shift". One shape for both is how a
-- clear becomes a no-op.
--
-- 🔴 IT CANNOT MOVE A VENUE BETWEEN TENANTS. tenant_id is not in the SET list at
-- all, so there is no column here a caller could aim at another business; the
-- WHERE binds the caller's tenant and RLS refuses the row underneath it.
--
-- NO updated_at IS STAMPED because there is no such column (migration 00002 has
-- created_at only). That is stated rather than silently worked around: it is
-- precisely why internal/domain/tenant/venue.go writes an audit_log row inside
-- this statement's transaction -- without it, a change to the evidence a tap is
-- judged on would leave no trace anywhere.
UPDATE locations
SET name        = @name,
    static_ips  = @static_ips,
    gps_lat     = sqlc.narg('gps_lat'),
    gps_lng     = sqlc.narg('gps_lng'),
    shift_start = sqlc.narg('shift_start'),
    shift_end   = sqlc.narg('shift_end'),
    overnight   = @overnight,
    wifi_ssid   = sqlc.narg('wifi_ssid')
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, tenant_id, name, static_ips, gps_lat, gps_lng,
          shift_start, shift_end, overnight, wifi_ssid, created_at;

-- name: CountLocationReferences :one
-- What still points at this venue, so the screen can say WHY it cannot be deleted.
--
-- 🔴 IT IS ONE ROW AT A TIME, ON PURPOSE, AND THE COST IS WHY. Measured 2026-08-08 on
-- the largest tenant in the development database (9 locations), EXPLAIN (ANALYZE,
-- BUFFERS):
--
--   four counts on EVERY row of the venue list ..... 249.5 / 195.0 / 197.7 ms
--   four counts for ONE venue (this query) .......... 31.3 /  29.9 /  27.0 ms
--   nothing, because the list offers no control ..... 0
--
-- 🔴 THE ELIMINATED ALTERNATIVE -- four EXISTS per row -- HAS NO SINGLE NUMBER, and
-- finding that out took two wrong ones. An OR of EXISTS SHORT-CIRCUITS, and the
-- expensive predicate is the transactions one, so the cost depends on the DATA:
--
--   written order, tenant with 27 987 transactions ..... 8.4 / 6.4 / 7.3 ms
--     (the SECOND predicate, employees, is true for all 9 rows -- so `tags` and
--      `transactions` are never evaluated)
--   transactions predicate FIRST, same tenant ....... 241.8 / 150.7 / 143.0 ms
--   written order, tenant with 0 transactions ......... 0.55 / 1.26 / 0.34 ms
--
-- Three orders of magnitude over one expression. The counts cost the same whatever
-- the data does, which is the argument for them.
--
-- ⚠️ TWO EARLIER VERSIONS OF THIS BLOCK WERE WRONG AND BOTH WERE LABELLING FAILURES
-- rather than measurement ones. The first wrote "four EXISTS ... 8.154 ms" as if it
-- were the shape's cost; the second "corrected" it to "258.9 / 194.1 / 188.1 ms over
-- UNREFERENCED rows", which was a real timing of a query with NO TENANT FILTER over
-- the whole 122 000-row table, attributed to a tenant whose unreferenced count is
-- ZERO. Both times the number was true and the population was invented. The rule this
-- block now follows: a timing is written with its tenant, its row count and its
-- transaction count, or it is not written.
--
-- WHAT COSTS THE TIME is the transactions predicate: there is no index on
-- transactions(tenant_id, location_id), so it becomes a bitmap heap scan. So the delete control lives on the venue's
-- EDIT CARD rather than on every row of the list, where this runs once for the venue
-- the manager actually opened and the list pays NOTHING.
--
-- ⚠️ 9 LOCATIONS IS THE LARGEST TENANT THAT EXISTS HERE, NOT THE WORST CASE. The list
-- shape is bounded by venuePageLimit+1 = 201 rows; no tenant of that size exists to
-- measure, so the 288 ms figure is a measurement at loops=9 and the 201-row shape is
-- INFERRED from it. This query does not scale with the list at all -- it is one venue
-- however big the estate is -- which is the property that makes the inference safe
-- here even though it was not safe to skip stating it.
--
-- ⚠️ AND THESE COUNTS ARE NOT THE GUARD. They are what the SCREEN says; the guard is
-- the six ON DELETE RESTRICT foreign keys, which is what makes the race between this
-- read and the DELETE harmless (internal/domain/tenant/venue.go, DeleteVenue).
SELECT
    (SELECT count(*) FROM departments d
      WHERE d.tenant_id = @tenant_id AND d.location_id = @id) AS department_count,
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = @tenant_id AND e.location_id = @id) AS employee_count,
    (SELECT count(*) FROM tags t
      WHERE t.tenant_id = @tenant_id AND t.location_id = @id) AS tag_count,
    (SELECT count(*) FROM transactions x
      WHERE x.tenant_id = @tenant_id AND x.location_id = @id) AS transaction_count,
    -- M11 API-1c (ADR 0027 §9, "lokasyon silme"): a peer's employee's tap here is the PEER's row
    -- (its site_location_id), which this tenant cannot read -- so the count is read from this
    -- tenant's projection of it. transactions_site_location_fk (RESTRICT) is the last belt for a
    -- row the projection does not carry (an 'ignored' repeat).
    (SELECT count(*) FROM site_punches s
      WHERE s.tenant_id = @tenant_id AND s.site_location_id = @id) AS holding_count;

-- name: DeleteLocation :one
-- Removes a venue that nothing points at.
--
-- 🔴 THE FOREIGN KEYS ARE THE GUARD, NOT THE COUNT ABOVE. Six ON DELETE RESTRICT keys
-- reference locations and departments; between the moment the screen counted zero and
-- the moment this runs, another manager can hire somebody into this venue. Postgres
-- then answers 23503 and the row survives -- which is the CORRECT outcome and the
-- reason this statement carries no NOT EXISTS clause of its own. Adding one would put
-- a second, weaker copy of the rule in a place that cannot be atomic with the delete.
--
-- RETURNING NAMES THE ROW THAT IS ABOUT TO STOP EXISTING, which is the only way the
-- audit row can describe it: after this statement there is nothing left to read.
--
-- ⚠️ created_at IS IN THE LIST BECAUSE IT WAS ONCE MISSING AND THAT LOST IT FOREVER.
-- `locations` has no updated_at, so created_at is the only timestamp the row ever
-- carried; a trail entry without it cannot answer "how long did this venue operate".
-- Every column here exists so the deleted row can be described, not so it can be
-- restored -- there is no undelete.
DELETE FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, name, static_ips, gps_lat, gps_lng, shift_start, shift_end, overnight,
          wifi_ssid, created_at;

-- name: LockLocationForExternalRefChange :one
-- The integration identity on file for ONE venue, row-locked until the transaction ends
-- (M11 API-1, internal/domain/tenant.Venues.ChangeExternalRef) -- the employee twin's
-- shape (LockEmployeeForExternalRefChange): FOR NO KEY UPDATE, the lock the UPDATE below
-- takes anyway, so the trail's "before" is the value the write replaces.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS.
SELECT id, external_ref
FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id
FOR NO KEY UPDATE;

-- name: SetLocationExternalRef :one
-- Binds ONE venue to the integrator's identity, or unbinds it (NULL) (M11 API-1, K-18:
-- venues are never matched by name -- the owner fills this field, and PUT
-- /v1/locations/{ref} then updates THIS row instead of opening a second one).
--
-- IT NAMES external_ref AND NOTHING ELSE. Two refusals are the database's, by name:
-- locations_external_ref_shape (23514) and locations_tenant_external_ref_key (23505 --
-- another venue of this business holds it).
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS.
UPDATE locations
SET external_ref = sqlc.narg('external_ref')::text
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, external_ref;

-- ---------------------------------------------------------------------------
-- THE INTEGRATION API'S VENUE WRITE (M11 API-5, ADR 0028 §9: PUT /v1/locations/{ref}).
-- internal/domain/tenant/venueapi.go is the one caller; it runs inside the API's write
-- runner (internal/apikey.Writes: WithTenant of the KEY's tenant, never one the request
-- names).
--
-- 🔴 THESE STATEMENTS NAME name, external_ref AND active AND NOTHING OF THE EVIDENCE. The
-- API never writes static_ips, gps_lat/gps_lng, the shift or wifi_ssid (ADR 0028 §9, plan §2
-- item 10): a venue the API opens has no proof of place, so every tap there is recorded as
-- `flag` (CLAUDE.md §5 row 7 -- recorded, never refused) until the panel gives it an address
-- range or a coordinate. That is also why CLAUDE.md §5's netx rule has nothing to apply to
-- here: no address range enters through this path. active is K-20's LABEL; nothing on the
-- tap path reads it (the header of this file).
--
-- TENANT SCOPE (section 4.5, belt + braces): every statement binds tenant_id to @tenant_id as
-- a top-level conjunct of its own WHERE, on top of RLS.

-- name: LockLocationByExternalRef :one
-- The venue this business has bound to the integrator's ref (K-24: one per (tenant_id,
-- external_ref)), row-locked until the write's transaction ends -- FOR NO KEY UPDATE, the lock
-- the UPDATE below takes anyway, so the comparison ("unchanged?") and the trail's "before"
-- describe the row the UPDATE replaces. A venue is found by its ref ONLY: K-18, no match by
-- name.
SELECT id, name, external_ref, active, created_at, static_ips, gps_lat, gps_lng
FROM locations
WHERE tenant_id = @tenant_id
  AND external_ref = @external_ref
FOR NO KEY UPDATE;

-- name: CreateLocationFromAPI :one
-- Opens the venue for a ref this business does not hold yet.
--
-- 🔴 ON CONFLICT (tenant_id, external_ref) DO NOTHING IS THE CONCURRENCY GUARD. Two PUTs of a
-- new ref race past the lookup above (no row to lock); the second INSERT waits on the first's
-- index entry, and when the first commits it returns NO ROW instead of 23505 -- the caller then
-- locks the row the first one made and treats the request as an update. The unique constraint
-- (locations_tenant_external_ref_key, 00037) is what makes "a repeated PUT opens no row" true
-- under concurrency, not the lookup.
--
-- THE TENANT IS SELECTED, NOT ASSIGNED -- CreateLocation's shape and reason (the belt can see a
-- WHERE; the INSERT happens only if the caller's own tenant row is visible). static_ips takes its
-- default ('{}'), GPS and the shift stay NULL: no evidence, no lateness.
INSERT INTO locations (tenant_id, name, external_ref, active)
SELECT t.id, @name, @external_ref, @active
FROM tenants t
WHERE t.id = @tenant_id
ON CONFLICT (tenant_id, external_ref) DO NOTHING
RETURNING id, name, external_ref, active, created_at, static_ips, gps_lat, gps_lng;

-- name: UpdateLocationFromAPI :one
-- Renames the venue and sets its label. Nothing else: the evidence, the shift and the network
-- name are the panel's (see the block header), and tenant_id is not in the SET list.
UPDATE locations
SET name   = @name,
    active = @active
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, name, external_ref, active, created_at, static_ips, gps_lat, gps_lng;

-- name: GetLocationForAPI :one
-- One venue as the API answers with it -- for an Idempotency-Key REPLAY, whose ledger row keeps
-- only the venue's id (ADR 0028 §8: no response body is stored), so the answer is the venue as
-- it is NOW.
SELECT id, name, external_ref, active, created_at, static_ips, gps_lat, gps_lng
FROM locations
WHERE tenant_id = @tenant_id
  AND id = @id;

-- name: SetLocationDayCutoff :one
-- The business-day cutoff of a BRANCH: it applies to the employees whose PROFILE branch
-- this is (employees.location_id) -- never to whoever taps one of its plaques
-- (M15-02, migration 00064, ADR 0032 §A.2). NULL = inherit the next level up;
-- sqlc.narg so "clear the override" is a value the caller can send.
-- WRITES THE SETTING ONLY. Who may change it, the shift-conflict warning, the
-- confirmation and the audit_log row are the panel's (M15-07, ADR 0032 §A.7); this
-- statement is the one write those all go through. It carries its own section 4.5
-- predicate (tenant_id) and is not left to RLS. RETURNING is what was stored, so
-- the screen re-renders from the database, not from the form.
UPDATE locations
SET day_cutoff = sqlc.narg('day_cutoff')
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id, day_cutoff;

-- name: GetLocationIDByExternalRef :one
-- The venue this business has bound to the integrator's ref, NOT locked (M17-43): the employment PUT names a home
-- venue by its ref and resolves it before it takes its unit keys. A ref another business holds -- a holding peer's
-- included -- is no row here (RLS and the explicit predicate), the same answer as a ref nobody holds, so the 404 tells
-- the caller nothing about other businesses (the card's Kabul 6). M17-44: GET /v1/shifts' `location` filter resolves
-- its ref here too, in the shifts read's own transaction; a venue whose external_ref is NULL is never found by it.
SELECT id
FROM locations
WHERE tenant_id = @tenant_id
  AND external_ref = @external_ref;
