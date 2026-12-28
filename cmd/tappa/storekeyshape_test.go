package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// storekeyshape_test.go -- THE §4.7 KEY WALL, MOVED OFF THE SQL TEXT AND ONTO THE
// GENERATED ARTIFACT.
//
// 🔴 WHY IT IS HERE AND NOT IN THE SQL SCAN, WHICH IS THE WHOLE LESSON OF FOUR
// AUDIT ROUNDS. internal/domain/tenant's TestPlaquesDB_NoShippedTagQuerySelectsTheKey
// reads db/queries/tags.sql and asks whether a statement hands `aes_key_ref` back to
// Go. Three successive designs of that scan -- absolute, directional,
// absolute-plus-allow-list -- were each beaten by a spelling nobody had listed:
//
//	round 2  )RETURNING with no space · )SELECT with no space · ON CONFLICT DO UPDATE
//	round 3  RETURNING * · RETURNING t.* · RETURNING tags.* · a trailing comment
//	         containing the word "returning"
//	round 4  AES_KEY_REF · Aes_Key_Ref · aes_key_reF (PostgreSQL folds unquoted
//	         identifiers to lower case) · bare `tags` · to_jsonb(tags) ·
//	         row_to_json(tags) · U&"\0061es_key_ref"
//
// SIX OF THE ROUND-4 SEVEN WERE RE-MEASURED HERE, each pasted into the SHIPPED
// loader and run through the real test: all six ESCAPED. The reason is not a bug in
// any one design -- it is that THE SET OF SQL SPELLINGS THAT RETURN A COLUMN IS NOT
// ENUMERABLE. Case folding, wildcards, whole-row functions, Unicode escapes, CTEs,
// aliases, ordinal references: a text scan is playing a game it cannot finish, and
// each round's "now it is complete" was falsified by the next reader.
//
// 🔴 THE GENERATED GO IS FINITE, IT IS OURS, AND go/ast CAN COUNT IT. Every one of
// those spellings has to arrive somewhere, and the somewhere is a FIELD ON A
// GENERATED RETURN TYPE. Measured by running `make gen` on the mutated queries and
// reading the output (probes reverted, reverts verified with cmp on both files):
//
//	RETURNING uid, created_at, AES_KEY_REF   ->  InsertUnassignedRow{Uid, CreatedAt,
//	                                             AesKeyRef []byte}
//	RETURNING uid, created_at, to_jsonb(tags) -> InsertUnassignedRow{Uid, CreatedAt,
//	                                             ToJsonb []byte}   <- THE WHOLE ROW
//	RETURNING *                              ->  the bespoke row type disappears and
//	                                             the signature becomes (Tag, error),
//	                                             scanning &i.AesKeyRef
//
// ⚠️ AND `ToJsonb` IS WHY A NAME SEARCH IS NOT ENOUGH EITHER: the field name gives
// nothing away. What changed in every case is the FIELD SET and the SHAPE. So this
// file pins those, not names.
//
// 🔴 THIS GATE IS DEFENCE IN DEPTH, NOT THE WALL. THE LOAD-BEARING HALF IS A
// PRIVILEGE (migration 00022, 2026-08-24): tappa_app has no SELECT on
// tags.aes_key_ref at all. That decision was taken because a security audit produced
// a leak THAT CHANGES NO SHAPE -- one substitution in GetTagForTenant's select list,
//
//	g.status  ->  to_jsonb(g)::text AS status
//
// which emits a row type BYTE-IDENTICAL to the shipped one and carries the whole row,
// wrapped key included, out through a field that was already a string. Measured: this
// inventory says "115 inventoried and matched", the []byte gate never looks, the SQL
// text wall sees nothing, redline-check exits 0 -- and the same mutation under the new
// privilege fails at runtime with `permission denied for table tags (SQLSTATE 42501)`.
//
// A static gate answers "what does a leak look like", and five rounds measured that
// question to be unbounded. The privilege system never asks it: if the column cannot
// be read, the expression does not matter.
//
// 🔴 WHAT THIS DOES **NOT** DO, because seven rounds of over-claiming is enough: it
// does not prove no key can reach Go, it does not see a shape-preserving
// substitution, and it does not see a call to resolve_tag_by_uid -- which returns the
// column and which the tap path cannot do without. Those two are covered by the
// privilege and by resolverCallSites below, respectively, and NEITHER is covered
// here. It proves that the GENERATED SURFACE is the one
// recorded -- 123 method signatures (2026-10-03) with their parameter and result structs expanded
// -- and that no []byte-carrying result is sourced from `tags`. A key reaching Go
// through raw SQL (internal/db/resolve.go does exactly that, legitimately), through a
// package that does not use sqlc, or through a hand-written scan is outside it.
//
// ⚠️ AND THE SENTENCE THAT USED TO SIT HERE DESCRIBED TWO GATES THAT NO LONGER EXIST
// (fifth audit): it claimed "the ten tags query functions return exactly the fields
// recorded below" and "no query over `tags` returns a NON-SCALAR". The rule was never
// non-scalar -- it was []byte -- and the gate had no notion of "over tags" at all; its
// own deletion note says so. Both are superseded by the inventory.
//
// The SQL scan is NOT deleted, for a reason that survives: it reads a different
// artifact, it costs nothing, and it fires on the spelling somebody types first. What
// it may not claim is completeness, and it does not.
//
// THE ONE LEGITIMATE READER IS NOT IN THIS ARTIFACT AT ALL, which is what makes the
// rule below narrow rather than allow-listed: resolve_tag_by_uid is a SECURITY
// DEFINER function (migration 00004) called with raw SQL from internal/db/resolve.go
// (line 254) and never through sqlc.
//
// ⚠️ THE COMMAND PUBLISHED HERE DID NOT PRODUCE THE RESULT PUBLISHED WITH IT, AND
// THAT IS THE FOURTH TIME THIS ROUND FAMILY HAS DONE IT (audit, 2026-08-24). It said
// `grep -rn "aes_key_ref" internal/store/*.go` "returns the INSERT parameter and
// nothing else". Re-run on this tree: ELEVEN hits -- one INSERT text inside a query
// constant, and TEN comment lines carried over from db/queries by sqlc. The
// CONCLUSION stands (no query READS the column); the evidence did not. Re-run here,
// with its output:
//
//	grep -rn "aes_key_ref" internal/store/*.go | grep -v "://"   -> 6 lines:
//	  tags.sql.go:266   INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, status)
//	  querier.go:758 / :2123 / :2409 / :2467 / :3434   -- five copied doc comments
//
// i.e. exactly ONE statement text, and it is the INSERT. A published measurement has
// to be reproducible in the tree that publishes it.

// storeTagsDir is the generated package this file judges.
const storeDir = "internal/store"

//
// 🔴 IT PINS THE SHAPE, NOT THE NAME, AND BOTH HALVES ARE LOAD-BEARING. The field
// NAMES catch a column being added or removed; the field TYPES catch a column being
// swapped for one of a different kind. `ToJsonb []byte` is caught by neither name
// nor type in isolation -- it is caught because the SET gained a member.
//
// A row type listed as nil is one that must NOT exist (the query returns a scalar or
// a model type); today every tags query has a bespoke Row.
//
// ⚠️ ADDING A COLUMN TO A RETURNING CLAUSE TURNS THIS RED, ON PURPOSE, EVEN WHEN THE
// COLUMN IS HARMLESS. That is the trade: a one-line update here, against a class of
// silent escape that four audits have now paid for. The message says what to do.

// storeSurface is THE INVENTORY: every *Queries method in internal/store, with its
// parameter types and its result types, and every result struct EXPANDED to its
// fields. 123 entries (2026-10-03, M10 WL-1), generated from the artifact and pinned verbatim;
// 125 since the activation ADR added the two consent queries.
//
// 🔴 IT REPLACES FIVE ROUNDS OF TYPE CLASSIFICATION, AND THE REASON IS A COUNT.
// Every previous design of this wall answered "what does a leak LOOK like":
//
//	round 1  the column name, case-sensitively
//	round 2  direction (INSERT in / RETURNING out), on whitespace boundaries
//	round 3  absolute text + an allow-list, plus a wildcard rule
//	round 4  the generated FIELD SETS of ten named tags row types
//	round 5  any []byte result, bare or as a field
//
// Five designs, five escapes, and the fifth audit produced three more in one sitting:
// `[][]byte` (a `:many` whole-row dump -- `SELECT to_jsonb(tags)` over a tenant --
// which is the NATURAL shape for that query and matched none of the []byte patterns),
// `json.RawMessage` (one line in sqlc.yaml's `overrides` renames the type and every
// pattern goes blind), and an EXISTING query repointed at `tags` while keeping the
// field name an exception was written for.
//
// The question "how does a leak look" has no finite answer. THE ARTIFACT DOES: 123
// methods, 20 files (2026-10-03), all generated by us. So the criterion is no longer "is this
// dangerous" but "IS THIS IN THE INVENTORY" -- the shape this repository has used
// three times and terminated three times (retireCallSites, deadlineWriters,
// sessionFields, and the constant-time inventory).
//
// WHAT A CHANGE COSTS: one line here, in a visible edit, at exactly the moment a
// human should be looking. A new query, a changed RETURNING, a new column on an
// existing row, a `overrides` entry, `[][]byte`, `json.RawMessage`, an alias, inner
// whitespace -- every one of them changes a signature or a field list and turns this
// red with a diff that names it.
//
// ⚠️ WHAT IT IS NOT: a claim that no key can reach Go. It says the generated surface
// is the one recorded. A key travelling through raw SQL (internal/db/resolve.go does
// exactly that, legitimately, via the SECURITY DEFINER resolver), through a hand-
// written scan, or through a package that does not use sqlc is outside it. Named
// here rather than discovered in a sixth audit.
//
// ⚠️ AND THREE THINGS THE FIFTH AUDIT EXPLICITLY DID NOT TRY, carried rather than
// implied: reading through a VIEW or a CTE, hiding bytes inside a pgtype wrapper, and
// a multi-value signature `(A, B, error)`.
//
// 🔴 THE CTE HALF WAS MEASURED AND THE PREDICTION WAS WRONG (audit, 2026-08-24). The
// sentence said those "would change a result type or a field list and land here". A
// CTE over resolve_tag_by_uid returns the envelope through a field that is ALREADY a
// string, so the result type does NOT change and it does NOT land here -- it lands in
// resolverCallSites. The pgtype and multi-value cases remain unmeasured.
//
// M10 WL-1 (2026-10-03, db/queries/branding.sql) added eight tenant_branding methods,
// recorded verbatim from the generated artifact: ClearTenantAccent, ClearTenantLogo,
// EnsureTenantBrand, GetTenantBrand, GetTenantBrandForUpdate, GetTenantLogo,
// SetTenantAccent, SetTenantLogo. One returns a []byte -- GetTenantLogoRow.Logo, the
// logo's bytes from tenant_branding, read by tenant AND digest. The two per-page reads
// carry no []byte field; internal/db's TestTenantBranding_PerPageReadsDoNotSelectTheLogo
// pins their select lists on the shipped text.
//
// M10 WL-8 (2026-10-03) added GetTenantPanelBrand, the panel chrome's per-request read:
// the business's name (tenants.name) beside GetTenantBrand's brand fields without the
// audit pair. No []byte field -- the same test pins its select list.
//
// M10 EM-7C (2026-10-09, db/queries/passwordresets.sql) added LockAdminForResetIssue
// and WithdrawPasswordReset, the recovery flow's one-live-link-per-account rule: an
// advisory lock keyed by the administrator and the retirement of a link recorded
// undelivered. Neither carries a []byte field nor calls a definer.
//
// M10 WL-13 (2026-10-09, db/queries/branding.sql) added GetTenantActivationBrand, the
// activation family's per-page read (GetTenantPanelBrand's fields plus the business's
// VIES verdict as a plain bool), and GetTenantActivationLogo, the activation wizard's
// logo bytes -- GetTenantLogo's statement with the VIES gate in its WHERE. The second
// returns a []byte, GetTenantActivationLogoRow.Logo: the logo's bytes from
// tenant_branding, read by tenant AND digest, exactly as GetTenantLogoRow.Logo. Neither
// calls a definer; internal/db's TestTenantBranding_PerPageReadsDoNotSelectTheLogo pins
// the first's select list and the second's positive control.
//
// M10 OP-15 phase B (written 2026-10-08, carried onto 00063 on 2026-10-20; ADR 0025 §3) widened TouchAdminSessionRow by two
// fields, the business's suspension -- tenants.suspended_at (*time.Time) and
// tenants.suspension_reason (*string, a code from a closed CHECK set) -- read by the
// panel's per-request statement so the write gate needs no second query. Harmless by
// this inventory's test: no []byte, no key, no model type, and neither column carries
// anything but a time and one of four words.
//
// M16-09 (2026-11-14) widened GetPanelPersonSummaryRow by LiveAppDevices (int64): a count of the
// person's unrevoked app_devices rows, so the card offers "Sign out their phones" to somebody
// signed in only in the app. Harmless by this inventory's test: a number -- no []byte, no device
// id, no key (tappa_app cannot SELECT public_key or key_digest at all, 00108), no label.
var storeSurface = map[string]string{
	"AuditEventVisible": "(context.Context, AuditEventVisibleParams{TenantID uuid.UUID; ID uuid.UUID}) (bool, error)",
	// M11 API-6: the API's employee (employees.sql), K-25's budget and the owner's alert (audit.sql)
	// and the invitation queue (invitequeue.sql). No address is returned (has_email / same_email are
	// booleans computed in SQL), no code and no hash; ids, names, instants and counts.
	"CountPanelEmployeesByStatus":    "(context.Context, CountPanelEmployeesByStatusParams{TenantID uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName *string; EmploymentType *string; RegistrationStatus *string; PayType *string; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]CountPanelEmployeesByStatusRow{Status string; Everyone int64; Matching int64}, error)",
	"GetPanelPersonSummary":          "(context.Context, GetPanelPersonSummaryParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetPanelPersonSummaryRow{ID uuid.UUID; Status string; Role *string; InvitedAt *time.Time; ActivatedAt *time.Time; DeactivatedAt *time.Time; LiveSessions int64; FirstSessionAt *time.Time; SessionLastUsedAt *time.Time; LiveAppDevices int64}, error)",
	"ListLastTapsForEmployees":       "(context.Context, ListLastTapsForEmployeesParams{EmployeeIds []uuid.UUID; TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListLastTapsForEmployeesRow{EmployeeID uuid.UUID; OccurredAt time.Time; Verdict string; Channel string}, error)",
	"ListPersonUnitAssignmentsUpTo":  "(context.Context, ListPersonUnitAssignmentsUpToParams{TenantID uuid.UUID; EmployeeID uuid.UUID; AsOf pgtype.Date}) ([]ListPersonUnitAssignmentsUpToRow{ID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	"ListRecentTapsForEmployee":      "(context.Context, ListRecentTapsForEmployeeParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListRecentTapsForEmployeeRow{OccurredAt time.Time; Type *string; Verdict string; Channel string; ReviewOutcome *string}, error)",
	"RetireUndeliveredInvites":       "(context.Context, RetireUndeliveredInvitesParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	"CountRecentSentInvites":         "(context.Context, CountRecentSentInvitesParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int32, error)",
	"FailInviteRequest":              "(context.Context, FailInviteRequestParams{Due *time.Time; TenantID uuid.UUID; EmployeeID uuid.UUID; LeaseUntil *time.Time}) (int32, error)",
	"NextInviteRequestDue":           "(context.Context, uuid.UUID) (*time.Time, error)",
	"ClaimInviteRequest":             "(context.Context, uuid.UUID) (ClaimInviteRequestRow{EmployeeID uuid.UUID; LeaseUntil *time.Time; Attempts int32; RequestedAt time.Time}, error)",
	"CountAPIBudgetAlerts":           "(context.Context, CountAPIBudgetAlertsParams{TenantID uuid.UUID; KeyID string}) (int32, error)",
	"CountAPIDeactivations":          "(context.Context, CountAPIDeactivationsParams{TenantID uuid.UUID; KeyID uuid.UUID}) (CountAPIDeactivationsRow{Deactivations int32; Oldest time.Time}, error)",
	"CreateEmployeeFromAPI":          "(context.Context, CreateEmployeeFromAPIParams{ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Email *string; TenantID uuid.UUID}) (CreateEmployeeFromAPIRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Status string; HasEmail bool}, error)",
	"DeferInviteRequest":             "(context.Context, DeferInviteRequestParams{Due *time.Time; TenantID uuid.UUID; EmployeeID uuid.UUID; LeaseUntil *time.Time}) (*time.Time, error)",
	"DeleteInviteRequest":            "(context.Context, DeleteInviteRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	"EnqueueInviteRequest":           "(context.Context, EnqueueInviteRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (uuid.UUID, error)",
	"FindLinkableEmployeeByEmail":    "(context.Context, FindLinkableEmployeeByEmailParams{Email string; TenantID uuid.UUID}) (FindLinkableEmployeeByEmailRow{ID uuid.UUID; SameEmail bool}, error)",
	"FinishInviteRequest":            "(context.Context, FinishInviteRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID; LeaseUntil *time.Time}) (uuid.UUID, error)",
	"GetAPIEmployee":                 "(context.Context, GetAPIEmployeeParams{TenantID uuid.UUID; ID uuid.UUID}) (GetAPIEmployeeRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Status string; HasEmail bool; ActivatedAt *time.Time; CreatedAt time.Time; UpdatedAt time.Time; QueuedAt *time.Time; HasLiveInvite bool; LiveInviteAt time.Time; LastUndelivered bool; LastAttemptAt time.Time}, error)",
	"GetEmployeeInviteStatus":        "(context.Context, GetEmployeeInviteStatusParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (string, error)",
	"GetInviteRequest":               "(context.Context, GetInviteRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (time.Time, error)",
	"GetLatestEmployeeByExternalRef": "(context.Context, GetLatestEmployeeByExternalRefParams{TenantID uuid.UUID; ExternalRef *string}) (uuid.UUID, error)",
	"GetLiveEmployeeByExternalRef":   "(context.Context, GetLiveEmployeeByExternalRefParams{Email *string; TenantID uuid.UUID; ExternalRef *string}) (GetLiveEmployeeByExternalRefRow{ID uuid.UUID; Status string; SameEmail bool}, error)",
	"IsAdministratorAddress":         "(context.Context, IsAdministratorAddressParams{TenantID uuid.UUID; Email string}) (bool, error)",
	"ListAPIBudgetAlerts":            "(context.Context, ListAPIBudgetAlertsParams{TenantID uuid.UUID; WindowSeconds int32}) ([]ListAPIBudgetAlertsRow{At time.Time; Target *string; KeyName string; GrantClientID *uuid.UUID; Budget int32}, error)",
	"ListAPIEmployees":               "(context.Context, ListAPIEmployeesParams{TenantID uuid.UUID; After *uuid.UUID; PageSize int32}) ([]ListAPIEmployeesRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Status string; HasEmail bool; ActivatedAt *time.Time; CreatedAt time.Time; UpdatedAt time.Time; QueuedAt *time.Time; HasLiveInvite bool; LiveInviteAt time.Time; LastUndelivered bool; LastAttemptAt time.Time}, error)",
	"LockAPIDeactivationBudget":      "(context.Context, LockAPIDeactivationBudgetParams{KeyID uuid.UUID; TenantID uuid.UUID}) (LockAPIDeactivationBudgetRow{ID uuid.UUID; Unlocked bool}, error)",
	"LockSandboxPlaque":              "(context.Context, LockSandboxPlaqueParams{Uid string; TenantID uuid.UUID}) (LockSandboxPlaqueRow{ID uuid.UUID; Unlocked bool}, error)",
	"LockEmployeeForAPI":             "(context.Context, LockEmployeeForAPIParams{Email *string; TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeForAPIRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Status string; HasEmail bool; SameEmail bool; ActivatedAt *time.Time}, error)",
	"LockEmployeeForQueuedInvite":    "(context.Context, LockEmployeeForQueuedInviteParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (string, error)",
	"RenewInviteRequestLease":        "(context.Context, RenewInviteRequestLeaseParams{TenantID uuid.UUID; EmployeeID uuid.UUID; LeaseUntil *time.Time}) (*time.Time, error)",
	"RequeueInviteRequest":           "(context.Context, RequeueInviteRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (error)",
	"UpdateEmployeeNamesFromAPI":     "(context.Context, UpdateEmployeeNamesFromAPIParams{FirstName *string; LastName *string; FullName string; EmployeeCode *string; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	// M11 API-1c: the site's reads of its projection (db/queries/sitepunches.sql) and the manager's
	// record at a peer's venue -- ids, names, counts and instants; no key, no evidence.
	"ListSitePunchesForPeriod":                  "(context.Context, ListSitePunchesForPeriodParams{TenantID uuid.UUID; FromAt time.Time; UntilAt time.Time; NewestFirst bool; RowLimit int32}) ([]ListSitePunchesForPeriodRow{TransactionID uuid.UUID; EmployerApiCode *string; EmployeeID *uuid.UUID; EmployeeRef *string; EmployeeCode *string; EmployeeName *string; SiteLocationID *uuid.UUID; LocationName *string; SiteTagUid *string; OccurredAt time.Time; Channel string; Type *string; Outcome string; CreatedAt time.Time}, error)",
	"ListSiteTagLastSeen":                       "(context.Context, uuid.UUID) ([]ListSiteTagLastSeenRow{TagUid string; LastSeen time.Time}, error)",
	"InsertManualSiteTransaction":               "(context.Context, InsertManualSiteTransactionParams{TenantID uuid.UUID; Type string; OccurredAt time.Time; Trust int16; Note *string; EnteredBy uuid.UUID; SiteTenantID uuid.UUID; SiteLocationID uuid.UUID; EmployeeID uuid.UUID}) (InsertManualSiteTransactionRow{ID uuid.UUID; OccurredAt time.Time; CreatedAt time.Time; Type *string; Verdict string; Channel string; Trust *int16; Practice bool; Queued bool}, error)",
	"ListSitePlaqueGaps":                        "(context.Context, ListSitePlaqueGapsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; RowLimit int32}) ([]ListSitePlaqueGapsRow{TagUid string; LocationName *string; Records int64; CounterGaps int64; LargestGap int32}, error)",
	"ListSiteLostPlaqueAlerts":                  "(context.Context, ListSiteLostPlaqueAlertsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; RowLimit int32}) ([]ListSiteLostPlaqueAlertsRow{TagUid string; LocationName *string; Refusals int64; LastAt time.Time}, error)",
	"AdvanceTagCounter":                         "(context.Context, AdvanceTagCounterParams{Ctr int32; TenantID uuid.UUID; Uid string}) (AdvanceTagCounterRow{Uid string; CtrGap int32}, error)",
	"AppendPolicyVersion":                       "(context.Context, AppendPolicyVersionParams{TenantID uuid.UUID; PolicyID uuid.UUID; VersionNo int32; Document []byte; CreatedBy *uuid.UUID}) (AppendPolicyVersionRow{ID uuid.UUID; VersionNo int32; CreatedAt time.Time}, error)",
	"AnyRecordWrittenSinceThisTransactionBegan": "(context.Context, AnyRecordWrittenSinceThisTransactionBeganParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (bool, error)",
	"AssignTagToLocation":                       "(context.Context, AssignTagToLocationParams{LocationID uuid.UUID; TenantID uuid.UUID; Uid string}) (AssignTagToLocationRow{Uid string; TenantID uuid.UUID; LocationID *uuid.UUID; LastCtr int32; Status string; RetiredAt *time.Time; ReplacedBy *string; CreatedAt time.Time; EncodedAt *time.Time}, error)",
	"AttachPolicyResource":                      "(context.Context, AttachPolicyResourceParams{TenantID uuid.UUID; PolicyID uuid.UUID; Resource string}) (AttachPolicyResourceRow{ID uuid.UUID; Resource string}, error)",
	"CancelPendingInvitesForEmployee":           "(context.Context, CancelPendingInvitesForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]uuid.UUID, error)",
	"ClearTenantAccent":                         "(context.Context, ClearTenantAccentParams{UpdatedBy uuid.UUID; TenantID uuid.UUID}) (int64, error)",
	"ClearTenantLogo":                           "(context.Context, ClearTenantLogoParams{UpdatedBy uuid.UUID; TenantID uuid.UUID}) (int64, error)",
	"CloseBillingPeriod":                        "(context.Context, CloseBillingPeriodParams{ClosedBy uuid.UUID; PeriodMonth pgtype.Date; TenantID uuid.UUID}) (CloseBillingPeriodRow{ID uuid.UUID; TenantID uuid.UUID; PeriodMonth pgtype.Date; PeriodFrom time.Time; PeriodTo time.Time; Timezone string; Plan string; FreePeriod bool; EmployeeCount int32; UnstampedEmployees int32; UnitPrice pgtype.Numeric; Currency string; AmountDue pgtype.Numeric; ClosedBy uuid.UUID; ClosedAt time.Time}, error)",
	"ConfirmRecentRemoval":                      "(context.Context, ConfirmRecentRemovalParams{TenantID uuid.UUID; ActorID uuid.UUID; Action string; Target string; WindowSeconds int32}) (string, error)",
	"ConsumeInviteAndActivate":                  "(context.Context, ConsumeInviteAndActivateParams{TenantID uuid.UUID; CodeHash string; ConsentBindingHash string}) (ConsumeInviteAndActivateRow{ID uuid.UUID; TenantID uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName string; Status string; InvitedAt *time.Time; ActivatedAt *time.Time; InviteID uuid.UUID}, error)",
	"ConsumePasswordResetAndSetPassword":        "(context.Context, ConsumePasswordResetAndSetPasswordParams{PasswordHash string; TenantID uuid.UUID; TokenHash string}) (ConsumePasswordResetAndSetPasswordRow{AdminUserID uuid.UUID; TenantID uuid.UUID; ResetID uuid.UUID; RetiredCount int64}, error)",
	"CountAnomalySignals":                       "(context.Context, CountAnomalySignalsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID}) (CountAnomalySignalsRow{Records int64; Judged int64; Unanswerable int64; DistanceOnly int64; OutsideVenue int64; OutsideVenueOnNetwork int64; CounterGaps int64; OtherVenue int64; Training int64; ManagerTyped int64; PartnerRecords int64; PartnerAnswerable int64}, error)",
	"CountDepartmentReferences":                 "(context.Context, CountDepartmentReferencesParams{TenantID uuid.UUID; ID uuid.UUID}) (CountDepartmentReferencesRow{EmployeeCount int64; TransactionCount int64}, error)",
	"CountLocationReferences":                   "(context.Context, CountLocationReferencesParams{TenantID uuid.UUID; ID uuid.UUID}) (CountLocationReferencesRow{DepartmentCount int64; EmployeeCount int64; TagCount int64; TransactionCount int64; HoldingCount int64}, error)",
	"CountMaskedOpenCheckIns":                   "(context.Context, CountMaskedOpenCheckInsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; FromAt time.Time; ToAt time.Time}) (CountMaskedOpenCheckInsRow{StillOpen int64; ClosedByItsCheckout int64}, error)",
	"CountOnTheFloorByVenue":                    "(context.Context, CountOnTheFloorByVenueParams{TenantID uuid.UUID; Since time.Time; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]CountOnTheFloorByVenueRow{LocationID *uuid.UUID; SiteLocationID *uuid.UUID; LocationName *string; People int64}, error)",
	"CountPanelTransactionsByVerdict":           "(context.Context, CountPanelTransactionsByVerdictParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EmployeeName *string; Channel *string; ScopeAll bool; ScopeLocations []uuid.UUID}) (CountPanelTransactionsByVerdictRow{Records int64; Approved int64; Flagged int64; Rejected int64; Ignored int64; Manual int64}, error)",
	"CountPendingFlagged":                       "(context.Context, CountPendingFlaggedParams{TenantID uuid.UUID; ChannelClass string; ScopeAll bool; ScopeLocations []uuid.UUID; Cap int32}) (int32, error)",
	"CountPracticeTaps":                         "(context.Context, CountPracticeTapsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID}) (int64, error)",
	"CountRecordsAtPartnerVenues":               "(context.Context, CountRecordsAtPartnerVenuesParams{TenantID uuid.UUID; FromAt time.Time; UntilAt time.Time}) (int64, error)",
	"CountRecentInvites":                        "(context.Context, CountRecentInvitesParams{EmployeeID uuid.UUID; TenantID uuid.UUID}) (CountRecentInvitesRow{TenantLastHour int32; TenantLastDay int32; EmployeeLastHour int32}, error)",
	"CountReviewsSince":                         "(context.Context, CountReviewsSinceParams{TenantID uuid.UUID; Since time.Time; ScopeAll bool; ScopeLocations []uuid.UUID}) (int32, error)",
	"CountTenantPlaques":                        "(context.Context, uuid.UUID) (CountTenantPlaquesRow{InService int64; InStock int64; ReadyToMount int64; Loaded int64}, error)",
	// M14-07 (ADR 0031 §5.2): VerifiedDigest is the bcrypt digest the password was compared with,
	// handed IN so the INSERT ... SELECT takes the row only while it still carries it (a refused
	// membership's sentinel, a changed password -> 0 rows). A parameter, never returned: the Row is
	// unchanged and carries no digest.
	"CreateAdminUser":             "(context.Context, CreateAdminUserParams{FullName string; Email *string; PasswordHash string; Role string; TenantID uuid.UUID}) (CreateAdminUserRow{ID uuid.UUID; TenantID uuid.UUID; FullName string; Role string; Status string; CreatedAt time.Time}, error)",
	"CreateDepartment":            "(context.Context, CreateDepartmentParams{TenantID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; LocationID uuid.UUID}) (Department{ID uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; DayCutoff pgtype.Time}, error)",
	"CreateEmployee":              "(context.Context, CreateEmployeeParams{TenantID uuid.UUID; FullName string; Role *string; Email *string; EmploymentType *string; DepartmentID *uuid.UUID; LocationID uuid.UUID}) (CreateEmployeeRow{ID uuid.UUID; TenantID uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName string; Role *string; Status string; CreatedAt time.Time; AdminUserID *uuid.UUID}, error)",
	"CreateInvite":                "(context.Context, CreateInviteParams{TenantID uuid.UUID; EmployeeID uuid.UUID; CodeHash string; ExpiresAt time.Time}) (CreateInviteRow{ID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time; UsedAt *time.Time}, error)",
	"CreateLocation":              "(context.Context, CreateLocationParams{Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; TenantID uuid.UUID}) (CreateLocationRow{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; CreatedAt time.Time}, error)",
	"CreatePasswordReset":         "(context.Context, CreatePasswordResetParams{TokenHash string; ExpiresAt time.Time; AdminUserID uuid.UUID; TenantID uuid.UUID}) (CreatePasswordResetRow{ID uuid.UUID; TenantID uuid.UUID; AdminUserID uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time; RetiredCount int64}, error)",
	"CreateSession":               "(context.Context, CreateSessionParams{TenantID uuid.UUID; EmployeeID uuid.UUID; TokenHash string; DeviceInfo *string}) (CreateSessionRow{ID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; DeviceInfo *string; CreatedAt time.Time; LastUsedAt *time.Time; RevokedAt *time.Time}, error)",
	"CreateTenant":                "(context.Context, CreateTenantParams{ID uuid.UUID; Name string; VatNumber string; BusinessType string; Structure string; Timezone string; VatVerified *bool; VatCheckedAt *time.Time}) (CreateTenantRow{ID uuid.UUID; Name string; VatNumber string; BusinessType string; Structure string; Plan string; Timezone string; PricePerEmployeeMonth pgtype.Numeric; VatVerified *bool; VatCheckedAt *time.Time; CreatedAt time.Time}, error)",
	"CreateTenantPolicy":          "(context.Context, CreateTenantPolicyParams{TenantID uuid.UUID; Name string; Enabled bool; CreatedBy *uuid.UUID}) (CreateTenantPolicyRow{ID uuid.UUID; Name string; Layer string; Enabled bool}, error)",
	"DeactivateEmployee":          "(context.Context, DeactivateEmployeeParams{TerminationDate pgtype.Date; TenantID uuid.UUID; ID uuid.UUID}) (DeactivateEmployeeRow{ID uuid.UUID; FullName string; Status string; DeactivatedAt *time.Time; TerminationDate pgtype.Date}, error)",
	"DeleteDepartment":            "(context.Context, DeleteDepartmentParams{TenantID uuid.UUID; ID uuid.UUID}) (DeleteDepartmentRow{ID uuid.UUID; LocationID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time}, error)",
	"DeleteLocation":              "(context.Context, DeleteLocationParams{TenantID uuid.UUID; ID uuid.UUID}) (DeleteLocationRow{ID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; CreatedAt time.Time}, error)",
	"DetachPolicyResource":        "(context.Context, DetachPolicyResourceParams{TenantID uuid.UUID; PolicyID uuid.UUID; Resource string}) (DetachPolicyResourceRow{ID uuid.UUID; Resource string}, error)",
	"EnsureBaselinePolicy":        "(context.Context, EnsureBaselinePolicyParams{ID uuid.UUID; TenantID uuid.UUID; Name string}) (error)",
	"EnsureBaselinePolicyVersion": "(context.Context, EnsureBaselinePolicyVersionParams{ID uuid.UUID; TenantID uuid.UUID; PolicyID uuid.UUID; Document []byte}) (error)",
	"EnsurePolicyAttachment":      "(context.Context, EnsurePolicyAttachmentParams{TenantID uuid.UUID; PolicyID uuid.UUID; Resource string}) (error)",
	"EnsureTenantBrand":           "(context.Context, EnsureTenantBrandParams{TenantID uuid.UUID; UpdatedBy uuid.UUID}) (error)",
	"FirstChargeableMonthShift":   "(context.Context, FirstChargeableMonthShiftParams{Timezone string; TenantID uuid.UUID}) (FirstChargeableMonthShiftRow{CurrentMonth pgtype.Date; ProposedMonth pgtype.Date}, error)",
	"GetAdminByID":                "(context.Context, GetAdminByIDParams{ID uuid.UUID; TenantID uuid.UUID}) (GetAdminByIDRow{ID uuid.UUID; TenantID uuid.UUID; FullName string; Email *string; Role string; Status string; CreatedAt time.Time; LastLoginAt *time.Time}, error)",
	"GetAdminForTenantChoice":     "(context.Context, GetAdminForTenantChoiceParams{ID uuid.UUID; TenantID uuid.UUID}) (GetAdminForTenantChoiceRow{ID uuid.UUID; TenantID uuid.UUID; Role string; FullName string; TenantName string}, error)",
	// PRE-EXISTING SYNC (not md.5): the three admin-password methods below shipped in
	// T73 (change own password) whose commit did not update this inventory, so this
	// test was already RED on the branch before ADR 0018's app_key_ref work. They are
	// recorded here verbatim from the generated artifact -- none returns a []byte over
	// `tags`, so none is a §4.7 finding -- purely to make the suite green again.
	"GetAdminSessionSecondsLeft":    "(context.Context, GetAdminSessionSecondsLeftParams{ID uuid.UUID; TenantID uuid.UUID}) (int32, error)", // T183: one integer, the switched cookie's Max-Age
	"GetAdminPasswordHashByID":      "(context.Context, GetAdminPasswordHashByIDParams{ID uuid.UUID; TenantID uuid.UUID}) (GetAdminPasswordHashByIDRow{ID uuid.UUID; PasswordHash string; Status string}, error)",
	"GetBillingPeriod":              "(context.Context, GetBillingPeriodParams{TenantID uuid.UUID; PeriodMonth pgtype.Date}) (GetBillingPeriodRow{ID uuid.UUID; TenantID uuid.UUID; TenantName string; PeriodMonth pgtype.Date; PeriodFrom time.Time; PeriodTo time.Time; Timezone string; Plan string; FreePeriod bool; EmployeeCount int32; UnstampedEmployees int32; UnitPrice pgtype.Numeric; Currency string; AmountDue pgtype.Numeric; ClosedBy uuid.UUID; ClosedAt time.Time}, error)",
	"GetDepartmentShift":            "(context.Context, GetDepartmentShiftParams{TenantID uuid.UUID; ID uuid.UUID}) (GetDepartmentShiftRow{ID uuid.UUID; TenantID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool}, error)",
	"GetEmployeeActivationContext":  "(context.Context, GetEmployeeActivationContextParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetEmployeeActivationContextRow{ID uuid.UUID; FullName string; Status string; LocationID *uuid.UUID; TenantName string}, error)",
	"GetEmployeeEmail":              "(context.Context, GetEmployeeEmailParams{TenantID uuid.UUID; ID uuid.UUID}) (GetEmployeeEmailRow{ID uuid.UUID; Email *string}, error)",
	"GetEmployeeForTap":             "(context.Context, GetEmployeeForTapParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetEmployeeForTapRow{Status string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; ActivatedAt *time.Time; TenantTimezone string; TenantBusinessType string; EffectiveDayCutoff pgtype.Time}, error)",
	"GetLastOpenTransaction":        "(context.Context, GetLastOpenTransactionParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; At time.Time}) (Transaction{ID uuid.UUID; TenantID uuid.UUID; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; TagUid *string; Ctr *int32; Type *string; OccurredAt time.Time; SourceIp *netip.Addr; IpMatch *bool; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; GpsMatch *bool; SunValid *bool; Trust *int16; Verdict string; Note *string; Channel string; EnteredBy *uuid.UUID; Practice bool; Queued bool; CreatedAt time.Time; PolicyVersionID *uuid.UUID; MatchedSid *string; PolicyLayer *string; PolicyContext []byte; SiteTenantID *uuid.UUID; SiteLocationID *uuid.UUID; SiteTagUid *string; BusinessDayStart *time.Time; DirectionSource *string; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; Client *string}, error)",
	"GetInviteRecipient":            "(context.Context, GetInviteRecipientParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetInviteRecipientRow{Email *string; FullName string; TenantName string; TenantVerified bool; IsAdminAddress bool}, error)",
	"GetLastTransactionForEmployee": "(context.Context, GetLastTransactionForEmployeeParams{TenantID uuid.UUID; EmployeeID *uuid.UUID}) (Transaction{ID uuid.UUID; TenantID uuid.UUID; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; TagUid *string; Ctr *int32; Type *string; OccurredAt time.Time; SourceIp *netip.Addr; IpMatch *bool; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; GpsMatch *bool; SunValid *bool; Trust *int16; Verdict string; Note *string; Channel string; EnteredBy *uuid.UUID; Practice bool; Queued bool; CreatedAt time.Time; PolicyVersionID *uuid.UUID; MatchedSid *string; PolicyLayer *string; PolicyContext []byte; SiteTenantID *uuid.UUID; SiteLocationID *uuid.UUID; SiteTagUid *string; BusinessDayStart *time.Time; DirectionSource *string; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; Client *string}, error)",
	"GetLocationByIP":               "(context.Context, GetLocationByIPParams{TenantID uuid.UUID; Src netip.Addr}) (Location{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; WifiSsid *string; ExternalRef *string; Active bool; DayCutoff pgtype.Time}, error)",
	"GetLocationForTap":             "(context.Context, GetLocationForTapParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLocationForTapRow{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool}, error)",
	"GetLocationWiFi":               "(context.Context, GetLocationWiFiParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLocationWiFiRow{ID uuid.UUID; TenantID uuid.UUID; Name string; WifiSsid *string}, error)",
	"GetPanelDepartment":            "(context.Context, GetPanelDepartmentParams{TenantID uuid.UUID; ID uuid.UUID}) (GetPanelDepartmentRow{ID uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; LocationName string}, error)",
	"GetPanelEmployeeForAction":     "(context.Context, GetPanelEmployeeForActionParams{TenantID uuid.UUID; ID uuid.UUID}) (GetPanelEmployeeForActionRow{ID uuid.UUID; FullName string; Status string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; ExternalRef *string; LocationName *string; DepartmentName *string; Anonymised bool}, error)",
	"GetPanelLocation":              "(context.Context, GetPanelLocationParams{TenantID uuid.UUID; ID uuid.UUID}) (GetPanelLocationRow{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; CreatedAt time.Time; ExternalRef *string}, error)",
	"GetPolicyForUpdate":            "(context.Context, GetPolicyForUpdateParams{TenantID uuid.UUID; ID uuid.UUID}) (GetPolicyForUpdateRow{ID uuid.UUID; Name string; Layer string; Enabled bool}, error)",
	"GetPolicyVersionDocument":      "(context.Context, GetPolicyVersionDocumentParams{TenantID uuid.UUID; PolicyID uuid.UUID; VersionNo int32}) (GetPolicyVersionDocumentRow{ID uuid.UUID; VersionNo int32; CreatedAt time.Time; CreatedBy *uuid.UUID; Document []byte; PolicyName string; Layer string; Enabled bool; AuthorName *string; DocumentBytes int32}, error)",
	"GetPunchFeedCounter":           "(context.Context, uuid.UUID) (int64, error)",
	// M11 API-8: the directory's own half -- the walk's clock and the business's company code, and a
	// page of its employees: identities, refs, codes, names, the active flag. No e-mail, no bytes.
	// The head's CreatedAt (the API-8 review, O-1/D-5): the business's creation instant, the lowest
	// asOf a cursor may carry -- a timestamp, harmless.
	"GetDirectoryHead":         "(context.Context, uuid.UUID) (GetDirectoryHeadRow{AsOf time.Time; ApiCode *string; CreatedAt time.Time}, error)",
	"ListDirectoryEmployees":   "(context.Context, ListDirectoryEmployeesParams{TenantID uuid.UUID; AfterAt time.Time; AfterID uuid.UUID; PageSize int32}) ([]ListDirectoryEmployeesRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string; Active bool; UpdatedAt time.Time}, error)",
	"GetPunchFeedHead":         "(context.Context, GetPunchFeedHeadParams{TenantID uuid.UUID; AfterSeq int64}) (GetPunchFeedHeadRow{LastSeq int64; NextSeq int64}, error)",
	"GetPunchHistoryWindow":    "(context.Context, GetPunchHistoryWindowParams{AfterTime time.Time; AfterSeq int64; TenantID uuid.UUID; FromTime time.Time; ToTime time.Time; ScanSize int32; WindowSize int32}) (GetPunchHistoryWindowRow{Scanned int64; EndTime time.Time; EndSeq int64}, error)",
	"GetRosterCursorAnchor":    "(context.Context, GetRosterCursorAnchorParams{TenantID uuid.UUID; ID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) (string, error)",
	"GetTagForTenant":          "(context.Context, GetTagForTenantParams{TenantID uuid.UUID; Uid string}) (GetTagForTenantRow{Uid string; TenantID uuid.UUID; LocationID *uuid.UUID; LastCtr int32; Status string; RetiredAt *time.Time; ReplacedBy *string; CreatedAt time.Time; EncodedAt *time.Time}, error)",
	"GetTenantAccount":         "(context.Context, uuid.UUID) (GetTenantAccountRow{ID uuid.UUID; Name string; VatNumber string; BusinessType string; Timezone string; VatVerified *bool; VatCheckedAt *time.Time; CreatedAt time.Time; StaffShiftVisible bool; StaffHoursWeeks *int16; StaffPasswordSignin bool}, error)",
	"GetTenantActivationBrand": "(context.Context, uuid.UUID) (GetTenantActivationBrandRow{Name string; VatVerified bool; Accent *string; LogoSha256 *string; LogoMime *string; LogoWidth *int32; LogoHeight *int32}, error)",
	"GetTenantActivationLogo":  "(context.Context, GetTenantActivationLogoParams{TenantID uuid.UUID; LogoSha256 string}) (GetTenantActivationLogoRow{Logo []byte; LogoMime *string}, error)",
	"GetTenantBrand":           "(context.Context, uuid.UUID) (GetTenantBrandRow{Accent *string; LogoSha256 *string; LogoMime *string; LogoWidth *int32; LogoHeight *int32; UpdatedAt time.Time; UpdatedBy uuid.UUID}, error)",
	"GetTenantBrandForUpdate":  "(context.Context, uuid.UUID) (GetTenantBrandForUpdateRow{Accent *string; LogoSha256 *string; LogoMime *string; LogoWidth *int32; LogoHeight *int32; UpdatedAt time.Time; UpdatedBy uuid.UUID}, error)",
	"GetTenantClock":           "(context.Context, uuid.UUID) (GetTenantClockRow{ID uuid.UUID; Name string; Timezone string}, error)",
	"GetTenantLogo":            "(context.Context, GetTenantLogoParams{TenantID uuid.UUID; LogoSha256 string}) (GetTenantLogoRow{Logo []byte; LogoMime *string}, error)",
	"GetTenantPanelBrand":      "(context.Context, uuid.UUID) (GetTenantPanelBrandRow{Name string; Accent *string; LogoSha256 *string; LogoMime *string; LogoWidth *int32; LogoHeight *int32}, error)",
	// M11 API-4b: /v1's suspension checkpoint -- one boolean, read in the write's own transaction.
	"GetTenantSuspended": "(context.Context, uuid.UUID) (bool, error)",
	// M17-43: /v1's employment sub-resource -- the person's employment read, the home venue by ref, the venue move and
	// the unit row with no writer; and its gate, the business's RMS mark (00166), one boolean.
	"GetEmployeeEmploymentAPI":        "(context.Context, GetEmployeeEmploymentAPIParams{TenantID uuid.UUID; ID uuid.UUID}) (GetEmployeeEmploymentAPIRow{ID uuid.UUID; Status string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; LocationRef *string; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; RegistrationStatus *string; FixedHours string; StandardHoursPerDay string}, error)",
	"InsertEmployeeUnitAssignmentAPI": "(context.Context, InsertEmployeeUnitAssignmentAPIParams{EffectiveFrom pgtype.Date; TenantID uuid.UUID; EmployeeID uuid.UUID}) (InsertEmployeeUnitAssignmentAPIRow{ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	"SetEmployeeLocationFromAPI":      "(context.Context, SetEmployeeLocationFromAPIParams{TenantID uuid.UUID; ID uuid.UUID; LocationID uuid.UUID}) (SetEmployeeLocationFromAPIRow{ID uuid.UUID; LocationID *uuid.UUID}, error)",
	"GetLocationIDByExternalRef":      "(context.Context, GetLocationIDByExternalRefParams{TenantID uuid.UUID; ExternalRef *string}) (uuid.UUID, error)",
	"GetTenantRMSConnected":           "(context.Context, uuid.UUID) (bool, error)",
	// M17-53: GET /v1/manual-records' switch -- the business's corrections opening (00166's feed_corrections_from), one
	// nullable instant over its own tenants row; it calls no definer.
	"GetTenantFeedCorrectionsFrom": "(context.Context, uuid.UUID) (*time.Time, error)",
	// M17-47: the /v1 week lock's range -- the business's zone and created_at, its own row.
	"GetTenantWeekLockRange": "(context.Context, uuid.UUID) (GetTenantWeekLockRangeRow{Timezone string; CreatedAt time.Time}, error)",
	"GetTransactionReview":   "(context.Context, GetTransactionReviewParams{TenantID uuid.UUID; TransactionID uuid.UUID}) (GetTransactionReviewRow{ReviewerID uuid.UUID; Outcome string}, error)",
	// M17-04 (audit D2): the decision banner's read in the request's view -- the outcome word alone, and nothing
	// when the record is not in the view.
	"GetTransactionReviewInView": "(context.Context, GetTransactionReviewInViewParams{TenantID uuid.UUID; TransactionID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) (string, error)",
	// M11 API-11: the sandbox simulation's read of the tap it recorded -- the decision's columns, no
	// source address, no coordinate, no policy context.
	"GetTapOutcome": "(context.Context, GetTapOutcomeParams{TenantID uuid.UUID; ID uuid.UUID}) (GetTapOutcomeRow{ID uuid.UUID; EmployeeID *uuid.UUID; Verdict string; Type *string; Trust *int16; Channel string; OccurredAt time.Time; MatchedSid *string; Practice bool; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; TagUid *string; SiteTagUid *string}, error)",
	// T258: the manual record already written for this person, direction, instant and author: its id,
	// instant, venue (this business's id and name, a partner's id), the manager's own note and whether
	// a punch claim's approval wrote it (2026-11-10: the panel says what the minute holds). No key, no
	// coordinate; the note goes to the manager's own screen, never to a log or an error.
	"ExistingManualRecord":    "(context.Context, ExistingManualRecordParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Type string; OccurredAt time.Time; EnteredBy uuid.UUID}) (ExistingManualRecordRow{ID uuid.UUID; OccurredAt time.Time; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; Note *string; LocationName *string; AnswersAClaim bool}, error)",
	"InsertManualTransaction": "(context.Context, InsertManualTransactionParams{TenantID uuid.UUID; Type string; OccurredAt time.Time; Trust int16; Pending bool; Note *string; EnteredBy uuid.UUID; LocationID *uuid.UUID; EmployeeID uuid.UUID}) (InsertManualTransactionRow{ID uuid.UUID; OccurredAt time.Time; CreatedAt time.Time; Type *string; Verdict string; Channel string; Trust *int16; Practice bool; Queued bool}, error)",
	// M15-15 (00068): the claim's INSERT, built from the anchor row -- ids, a kind and two moments
	// in; the new row's id and the database's created_at out. No evidence, no e-mail.
	// M15-16: the claim domain's reads and the decision's INSERT (internal/domain/claim) -- the
	// anchor's chain facts and resolved shift, the chain's direction/instants/business day/channel,
	// the claimed anchors' ids, the claim with its decision's outcome; ids, kinds, instants, a shift.
	// No evidence column, no note read back, no e-mail. And the manual record that answers a claim,
	// filed at the anchor's venue: InsertManualTransaction's narrowing and its return, word for word.
	// M15-18: the anchor also hands back its channel and direction_source (a vocabulary word, read
	// only through tap.RecordedDirectionSource -- the queue's "they chose this direction" mark); the
	// panel's claim queue (ids, the person's name, a kind, three instants) and the pending claims
	// among listed records (two ids: the record and its claim, the mark's link); and, in the review
	// round, the capped count of undecided claims (an integer). Nothing of the evidence, no note, no
	// e-mail.
	"GetPunchClaimAnchor":             "(context.Context, GetPunchClaimAnchorParams{TenantID uuid.UUID; ID uuid.UUID; EmployeeID uuid.UUID}) (GetPunchClaimAnchorRow{ID uuid.UUID; Type *string; Channel string; DirectionSource *string; OccurredAt time.Time; CreatedAt time.Time; BusinessDayStart *time.Time; Practice bool; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight bool}, error)",
	"ListPunchClaimChain":             "(context.Context, ListPunchClaimChainParams{TenantID uuid.UUID; EmployeeID uuid.UUID; FromAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; ToAt time.Time; RowLimit int32}) ([]ListPunchClaimChainRow{ID uuid.UUID; Type *string; OccurredAt time.Time; CreatedAt time.Time; BusinessDayStart *time.Time; Channel string; BeforeRange bool}, error)",
	"ListPunchClaimedAnchors":         "(context.Context, ListPunchClaimedAnchorsParams{TenantID uuid.UUID; EmployeeID uuid.UUID; AnchorIds []uuid.UUID}) ([]uuid.UUID, error)",
	"ListPendingPunchClaims":          "(context.Context, ListPendingPunchClaimsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListPendingPunchClaimsRow{ID uuid.UUID; EmployeeID uuid.UUID; EmployeeName *string; Kind string; ClaimedAt time.Time; CreatedAt time.Time; AnchorAt time.Time; AnchorTransactionID uuid.UUID}, error)",
	"ListPendingPunchClaimAnchors":    "(context.Context, ListPendingPunchClaimAnchorsParams{TenantID uuid.UUID; AnchorIds []uuid.UUID}) ([]ListPendingPunchClaimAnchorsRow{AnchorTransactionID uuid.UUID; ID uuid.UUID}, error)",
	"CountPendingPunchClaims":         "(context.Context, CountPendingPunchClaimsParams{ScopeAll bool; TenantID uuid.UUID; Cap int32; ScopeLocations []uuid.UUID}) (int64, error)",
	"GetPunchClaimForDecision":        "(context.Context, GetPunchClaimForDecisionParams{TenantID uuid.UUID; ID uuid.UUID}) (GetPunchClaimForDecisionRow{ID uuid.UUID; EmployeeID uuid.UUID; AnchorTransactionID uuid.UUID; Kind string; ClaimedAt time.Time; PrefilledAt *time.Time; CreatedAt time.Time; DecidedOutcome *string}, error)",
	"InsertPunchClaimDecision":        "(context.Context, InsertPunchClaimDecisionParams{Outcome string; DecidedBy uuid.UUID; ApprovedAt *time.Time; TransactionID *uuid.UUID; Note *string; ClaimID uuid.UUID; TenantID uuid.UUID}) (InsertPunchClaimDecisionRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertManualTransactionAtAnchor": "(context.Context, InsertManualTransactionAtAnchorParams{TenantID uuid.UUID; Type string; OccurredAt time.Time; Trust int16; Pending bool; Note *string; EnteredBy uuid.UUID; AnchorID uuid.UUID; EmployeeID uuid.UUID}) (InsertManualTransactionAtAnchorRow{ID uuid.UUID; OccurredAt time.Time; CreatedAt time.Time; Type *string; Verdict string; Channel string; Trust *int16; Practice bool; Queued bool}, error)",
	"InsertManualTransactionAtVenue":  "(context.Context, InsertManualTransactionAtVenueParams{TenantID uuid.UUID; Type string; OccurredAt time.Time; Trust int16; Pending bool; Note *string; EnteredBy uuid.UUID; LocationID uuid.UUID; EmployeeID uuid.UUID}) (InsertManualTransactionAtVenueRow{ID uuid.UUID; OccurredAt time.Time; CreatedAt time.Time; Type *string; Verdict string; Channel string; Trust *int16; Practice bool; Queued bool}, error)",
	"ListActiveVenuesAmong":           "(context.Context, ListActiveVenuesAmongParams{TenantID uuid.UUID; Ids []uuid.UUID}) ([]uuid.UUID, error)",
	"InsertPunchClaim":                "(context.Context, InsertPunchClaimParams{Kind string; ClaimedAt time.Time; PrefilledAt *time.Time; AnchorTransactionID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID}) (InsertPunchClaimRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertTransaction":               "(context.Context, InsertTransactionParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; TagUid *string; Ctr *int32; Type *string; OccurredAt time.Time; SourceIp *netip.Addr; IpMatch *bool; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; GpsMatch *bool; SunValid *bool; Trust *int16; Verdict string; Note *string; Channel string; EnteredBy *uuid.UUID; Practice bool; Queued bool; PolicyVersionID *uuid.UUID; MatchedSid *string; PolicyLayer *string; PolicyContext []byte; SiteTenantID *uuid.UUID; SiteLocationID *uuid.UUID; SiteTagUid *string; BusinessDayStart *time.Time; DirectionSource *string; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; Client *string}) (Transaction{ID uuid.UUID; TenantID uuid.UUID; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; TagUid *string; Ctr *int32; Type *string; OccurredAt time.Time; SourceIp *netip.Addr; IpMatch *bool; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; GpsMatch *bool; SunValid *bool; Trust *int16; Verdict string; Note *string; Channel string; EnteredBy *uuid.UUID; Practice bool; Queued bool; CreatedAt time.Time; PolicyVersionID *uuid.UUID; MatchedSid *string; PolicyLayer *string; PolicyContext []byte; SiteTenantID *uuid.UUID; SiteLocationID *uuid.UUID; SiteTagUid *string; BusinessDayStart *time.Time; DirectionSource *string; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; Client *string}, error)",
	"InsertTransactionReview":         "(context.Context, InsertTransactionReviewParams{TenantID uuid.UUID; ReviewerID uuid.UUID; Outcome string; Note *string; TransactionID uuid.UUID; MayDecideManual bool}) (InsertTransactionReviewRow{ID uuid.UUID; ReviewedAt time.Time}, error)",
	"InsertUnassigned":                "(context.Context, InsertUnassignedParams{Uid string; TenantID uuid.UUID; AesKeyRef []byte; AppKeyRef []byte}) (InsertUnassignedRow{Uid string; CreatedAt time.Time}, error)",
	"InviteConsentMatches":            "(context.Context, InviteConsentMatchesParams{ConsentBindingHash string; CodeHash string; TenantID uuid.UUID}) (bool, error)",
	"ListAdminSessionsForAdmin":       "(context.Context, ListAdminSessionsForAdminParams{TenantID uuid.UUID; AdminUserID uuid.UUID}) ([]ListAdminSessionsForAdminRow{ID uuid.UUID; TenantID uuid.UUID; AdminUserID uuid.UUID; CreatedAt time.Time; LastUsedAt *time.Time; RevokedAt *time.Time}, error)",
	"ListAnomalyPeople":               "(context.Context, ListAnomalyPeopleParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListAnomalyPeopleRow{EmployeeID *uuid.UUID; EmployeeName *string; Records int64; DistanceOnly int64; OutsideVenue int64; CounterGaps int64; OtherVenue int64}, error)",
	"ListAnomalyPlaques":              "(context.Context, ListAnomalyPlaquesParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListAnomalyPlaquesRow{TagUid *string; LocationName *string; Records int64; CounterGaps int64; LargestGap int32}, error)",
	"ListAnomalyPlaqueJumps":          "(context.Context, ListAnomalyPlaqueJumpsParams{TenantID uuid.UUID; LookbackFrom time.Time; FromAt time.Time; ToAt time.Time; TagUids []string; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListAnomalyPlaqueJumpsRow{TagUid string; LocationName *string; RevealedCtr *int32; RevealedAt time.Time; Gap int32; PreviousCtr *int32; PreviousAt *time.Time}, error)",
	"ListAnomalyPlaquesInView":        "(context.Context, ListAnomalyPlaquesInViewParams{TenantID uuid.UUID; LookbackFrom time.Time; RowLimit int32; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListAnomalyPlaquesInViewRow{TagUid *string; LocationName *string; Records int64; CounterGaps int64; LargestGap int32; RevealedCtr *int32; RevealedAt time.Time; PreviousCtr *int32; PreviousAt *time.Time}, error)",
	"ListAnomalyPolicySids":           "(context.Context, ListAnomalyPolicySidsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListAnomalyPolicySidsRow{MatchedSid *string; PolicyLayer *string; Records int64}, error)",
	"ListAnomalyVenues":               "(context.Context, ListAnomalyVenuesParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListAnomalyVenuesRow{LocationID uuid.UUID; LocationName *string; Records int64; Judged int64; Answerable int64; DistanceOnly int64; OutsideVenue int64; BothMatched int64; NetworkOnly int64; NeitherMatched int64}, error)",
	"ListBillingPeriods":              "(context.Context, ListBillingPeriodsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListBillingPeriodsRow{ID uuid.UUID; TenantID uuid.UUID; TenantName string; PeriodMonth pgtype.Date; PeriodFrom time.Time; PeriodTo time.Time; Timezone string; Plan string; FreePeriod bool; EmployeeCount int32; UnstampedEmployees int32; UnitPrice pgtype.Numeric; Currency string; AmountDue pgtype.Numeric; ClosedBy uuid.UUID; ClosedAt time.Time}, error)",
	"ListCheckoutsWithoutCheckIn":     "(context.Context, ListCheckoutsWithoutCheckInParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; FromAt time.Time; ToAt time.Time; RowLimit int32}) ([]ListCheckoutsWithoutCheckInRow{ID uuid.UUID; EmployeeID *uuid.UUID; EmployeeName *string; LocationName *string; SiteLocationID *uuid.UUID; OccurredAt time.Time; AfterEarlierDay bool}, error)",
	"ListDepartmentsForTenant":        "(context.Context, uuid.UUID) ([]ListDepartmentsForTenantRow{ID uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID; Name string; LocationName string}, error)",
	"ListFlaggedForReview":            "(context.Context, ListFlaggedForReviewParams{TenantID uuid.UUID; ChannelClass string; ScopeAll bool; ScopeLocations []uuid.UUID; CursorAt *time.Time; CursorID *uuid.UUID; PageSize int32}) ([]ListFlaggedForReviewRow{ID uuid.UUID; OccurredAt time.Time; Type *string; Trust *int16; Verdict string; Channel string; Practice bool; Queued bool; TagUid *string; Ctr *int32; IpMatch *bool; GpsMatch *bool; Note *string; PolicyLayer *string; LocationName *string; DepartmentName *string; EmployeeName *string; SiteLocationID *uuid.UUID; SiteTagUid *string; MatchedSid *string}, error)",
	"ListLivePasswordResetsForAdmin":  "(context.Context, ListLivePasswordResetsForAdminParams{TenantID uuid.UUID; AdminUserID uuid.UUID}) ([]ListLivePasswordResetsForAdminRow{ID uuid.UUID; TenantID uuid.UUID; AdminUserID uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time}, error)",
	"ListLocationsForTenant":          "(context.Context, uuid.UUID) ([]Location{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; WifiSsid *string; ExternalRef *string; Active bool; DayCutoff pgtype.Time}, error)",
	"ListOpenCheckIns":                "(context.Context, ListOpenCheckInsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; FromAt time.Time; ToAt time.Time; RowLimit int32}) ([]ListOpenCheckInsRow{ID uuid.UUID; EmployeeID *uuid.UUID; EmployeeName *string; LocationName *string; SiteLocationID *uuid.UUID; OccurredAt time.Time; ManagerTyped bool; WasMaskable bool}, error)",
	"ListPanelDepartments":            "(context.Context, ListPanelDepartmentsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListPanelDepartmentsRow{ID uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; LocationName string}, error)",
	"ListPanelEmployees":              "(context.Context, ListPanelEmployeesParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; Status *string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName *string; EmploymentType *string; RegistrationStatus *string; PayType *string; CursorName *string; CursorID *uuid.UUID; PageSize int32}) ([]ListPanelEmployeesRow{ID uuid.UUID; FullName string; Status string; InvitedAt *time.Time; ActivatedAt *time.Time; DeactivatedAt *time.Time; LocationID *uuid.UUID; Role *string; LocationName *string; DepartmentName *string; LiveSessions int64; SessionLastUsedAt *time.Time}, error)",
	"ListPanelLocations":              "(context.Context, ListPanelLocationsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListPanelLocationsRow{ID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; CreatedAt time.Time; ExternalRef *string; DepartmentCount int64}, error)",
	"ListPanelTransactions":           "(context.Context, ListPanelTransactionsParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EmployeeName *string; Verdict *string; Channel *string; ScopeAll bool; ScopeLocations []uuid.UUID; CursorAt *time.Time; CursorID *uuid.UUID; PageSize int32}) ([]ListPanelTransactionsRow{ID uuid.UUID; OccurredAt time.Time; Type *string; Trust *int16; Verdict string; Channel string; Practice bool; Queued bool; TagUid *string; Ctr *int32; IpMatch *bool; GpsMatch *bool; Note *string; PolicyLayer *string; LocationName *string; DepartmentName *string; EmployeeName *string; ReviewOutcome *string; ReviewNote *string; SiteLocationID *uuid.UUID; SiteTagUid *string; MatchedSid *string}, error)",
	"ListPendingInvitesForEmployee":   "(context.Context, ListPendingInvitesForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListPendingInvitesForEmployeeRow{ID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time}, error)",
	"ListPlaqueHistory":               "(context.Context, ListPlaqueHistoryParams{TenantID uuid.UUID; Target string; RowLimit int32}) ([]ListPlaqueHistoryRow{Action string; At time.Time; ActorName string; BySystem bool}, error)",
	"ListPolicyAttachments":           "(context.Context, ListPolicyAttachmentsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListPolicyAttachmentsRow{PolicyID uuid.UUID; Resource string}, error)",
	"ListPolicyDepartmentTargets":     "(context.Context, ListPolicyDepartmentTargetsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListPolicyDepartmentTargetsRow{ID uuid.UUID; Name string}, error)",
	"ListPolicySet":                   "(context.Context, uuid.UUID) ([]ListPolicySetRow{PolicyID uuid.UUID; Name string; Layer string; Enabled bool; VersionID uuid.UUID; VersionNo int32; Document []byte}, error)",
	"ListPolicyVenueTargets":          "(context.Context, ListPolicyVenueTargetsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListPolicyVenueTargetsRow{ID uuid.UUID; Name string}, error)",
	"ListPolicyVersions":              "(context.Context, ListPolicyVersionsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListPolicyVersionsRow{PolicyID uuid.UUID; Name string; Layer string; Enabled bool; VersionID *uuid.UUID; VersionNo *int32; VersionCreatedAt *time.Time; CreatedBy *uuid.UUID; AuthorName *string; DocumentBytes int32}, error)",
	"ListPunchEvents":                 "(context.Context, ListPunchEventsParams{TenantID uuid.UUID; AfterSeq int64; UptoSeq int64; Role string; OwnOnly bool; PageSize int32}) ([]ListPunchEventsRow{Seq int64; PunchID uuid.UUID; Version int32; Status string; PunchTime time.Time; RecordedAt time.Time; Channel string; Direction string; DirectionSource *string; EmployeeID uuid.UUID; EmployeeRef *string; EmployeeCode *string; EmployeeCompany *string; LocationID *uuid.UUID; LocationRef *string; LocationName *string; LocationCompany *string; TagUid *string}, error)",
	"ListPunchHistory":                "(context.Context, ListPunchHistoryParams{TenantID uuid.UUID; S0 int64; FromTime time.Time; ToTime time.Time; AfterTime time.Time; AfterSeq int64; EndTime time.Time; EndSeq int64; Role string; OwnOnly bool; PageSize int32}) ([]ListPunchHistoryRow{Seq int64; PunchID uuid.UUID; Version int32; Status string; PunchTime time.Time; RecordedAt time.Time; Channel string; Direction string; DirectionSource *string; EmployeeID uuid.UUID; EmployeeRef *string; EmployeeCode *string; EmployeeCompany *string; LocationID *uuid.UUID; LocationRef *string; LocationName *string; LocationCompany *string; TagUid *string}, error)",
	"ListPublishedLegalDocuments":     "(context.Context) ([]ListPublishedLegalDocumentsRow{ID uuid.UUID; Slug string; Body string; PublishedAt time.Time}, error)",
	"ListRollEmployees":               "(context.Context, ListRollEmployeesParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID}) ([]ListRollEmployeesRow{ID uuid.UUID; Role *string; HomeLocationID *uuid.UUID; HomeVenue *string}, error)",
	"ListSessionsForEmployee":         "(context.Context, ListSessionsForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListSessionsForEmployeeRow{ID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; DeviceInfo *string; CreatedAt time.Time; LastUsedAt *time.Time; RevokedAt *time.Time}, error)",
	"ListTagLastSeen":                 "(context.Context, uuid.UUID) ([]ListTagLastSeenRow{TagUid *string; LastSeen time.Time}, error)",
	"ListTagViewCounters":             "(context.Context, ListTagViewCountersParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListTagViewCountersRow{TagUid *string; LastSeen time.Time; ViewCtr int32}, error)",
	"ListTagsForTenant":               "(context.Context, ListTagsForTenantParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListTagsForTenantRow{Uid string; TenantID uuid.UUID; LocationID *uuid.UUID; LastCtr int32; Status string; RetiredAt *time.Time; ReplacedBy *string; CreatedAt time.Time; EncodedAt *time.Time}, error)",
	"ListTapsTakenTogether":           "(context.Context, ListTapsTakenTogetherParams{TenantID uuid.UUID; MinDays int32; RowLimit int32; FromAt time.Time; ToAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; Zone string; WithinSeconds float64}) ([]ListTapsTakenTogetherRow{FirstEmployeeName *string; SecondEmployeeName *string; LocationName *string; LocationID uuid.UUID; Together int64; Days int64; ClosestSeconds int32; TogetherDays []pgtype.Date}, error)",
	"ListWorkedShiftEvents":           "(context.Context, ListWorkedShiftEventsParams{TenantID uuid.UUID; FromAt time.Time; UntilAt time.Time; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListWorkedShiftEventsRow{EmployeeID *uuid.UUID; OccurredAt time.Time; Type *string; Verdict string; Channel string; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; CreatedAt time.Time; BusinessDayStart *time.Time; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; ReviewOutcome *string; EmployeeName *string; LocationName *string; LocationShiftStart pgtype.Time; LocationShiftEnd pgtype.Time; LocationOvernight *bool; DepartmentShiftStart pgtype.Time; DepartmentShiftEnd pgtype.Time; DepartmentOvernight *bool}, error)",
	// M11 API-14 (ADR 0046): GET /v1/timesheets' read -- ListWorkedShiftEvents' row for a page of employees
	// (the ledger converts it to that type, so the two stay field for field the same), and who the
	// page's employees are on the API's identifiers. No key material, no address, no evidence column.
	"ListTimesheetShiftEvents":         "(context.Context, ListTimesheetShiftEventsParams{TenantID uuid.UUID; FromAt time.Time; UntilAt time.Time; RowLimit int32; ToAt time.Time; AfterEmployee *uuid.UUID; PageSize int32}) ([]ListTimesheetShiftEventsRow{EmployeeID *uuid.UUID; OccurredAt time.Time; Type *string; Verdict string; Channel string; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; CreatedAt time.Time; BusinessDayStart *time.Time; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; ReviewOutcome *string; EmployeeName *string; LocationName *string; LocationShiftStart pgtype.Time; LocationShiftEnd pgtype.Time; LocationOvernight *bool; DepartmentShiftStart pgtype.Time; DepartmentShiftEnd pgtype.Time; DepartmentOvernight *bool}, error)",
	"ListTimesheetEmployees":           "(context.Context, ListTimesheetEmployeesParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID}) ([]ListTimesheetEmployeesRow{ID uuid.UUID; ExternalRef *string; EmployeeCode *string; FirstName *string; LastName *string; FullName string}, error)",
	"LockAdminForResetIssue":           "(context.Context, LockAdminForResetIssueParams{AdminUserID uuid.UUID; TenantID uuid.UUID}) (error)",
	"LockEmployeeForEmailChange":       "(context.Context, LockEmployeeForEmailChangeParams{TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeForEmailChangeRow{ID uuid.UUID; Email *string; Anonymised bool}, error)",
	"LockEmployeeForTap":               "(context.Context, LockEmployeeForTapParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (error)",
	"LockTenantForInviteLimits":        "(context.Context, uuid.UUID) (error)",
	"MarkAdminLoggedIn":                "(context.Context, MarkAdminLoggedInParams{ID uuid.UUID; TenantID uuid.UUID}) (MarkAdminLoggedInRow{ID uuid.UUID; LastLoginAt *time.Time}, error)",
	"MarkTagEncoded":                   "(context.Context, MarkTagEncodedParams{Uid string; TenantID uuid.UUID}) (MarkTagEncodedRow{Uid string; EncodedAt *time.Time}, error)",
	"MoveEmployee":                     "(context.Context, MoveEmployeeParams{TenantID uuid.UUID; ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID}) (MoveEmployeeRow{ID uuid.UUID; FullName string; LocationID *uuid.UUID; DepartmentID *uuid.UUID}, error)",
	"NextPolicyVersionNo":              "(context.Context, NextPolicyVersionNoParams{TenantID uuid.UUID; PolicyID uuid.UUID}) (int32, error)",
	"PolicyNameTaken":                  "(context.Context, PolicyNameTakenParams{TenantID uuid.UUID; Name string}) (bool, error)",
	"PreviewBillingPeriod":             "(context.Context, PreviewBillingPeriodParams{PeriodMonth pgtype.Date; TenantID uuid.UUID}) (PreviewBillingPeriodRow{TenantID uuid.UUID; TenantName string; Plan string; Timezone string; PeriodMonth pgtype.Date; PeriodFrom time.Time; PeriodTo time.Time; FirstChargeableMonth pgtype.Date; FreePeriod bool; EmployeeCount int32; UnstampedEmployees int32; UnitPrice pgtype.Numeric; AmountDue pgtype.Numeric; PeriodHasEnded bool; PeriodIsAfterSignup bool}, error)",
	"RecordAuditEvent":                 "(context.Context, RecordAuditEventParams{TenantID uuid.UUID; ActorID *uuid.UUID; Action string; Target *string; Detail []byte}) (RecordAuditEventRow{ID uuid.UUID; At time.Time}, error)",
	"RecordAuditEventOnce":             "(context.Context, RecordAuditEventOnceParams{ID uuid.UUID; TenantID uuid.UUID; ActorID *uuid.UUID; Action string; Target *string; Detail []byte}) (int64, error)",
	"RecordInviteConsent":              "(context.Context, RecordInviteConsentParams{ConsentBindingHash string; CodeHash string; TenantID uuid.UUID}) (RecordInviteConsentRow{ID uuid.UUID; ConsentedAt *time.Time}, error)",
	"RenameTenantPolicy":               "(context.Context, RenameTenantPolicyParams{Name string; TenantID uuid.UUID; ID uuid.UUID}) (RenameTenantPolicyRow{ID uuid.UUID; Name string}, error)",
	"RetireTagForReplacement":          "(context.Context, RetireTagForReplacementParams{ReplacedBy string; TenantID uuid.UUID; Uid string}) (RetireTagForReplacementRow{Uid string; TenantID uuid.UUID; LocationID *uuid.UUID; LastCtr int32; Status string; RetiredAt *time.Time; ReplacedBy *string; CreatedAt time.Time; EncodedAt *time.Time}, error)",
	"RevokeAdminSession":               "(context.Context, RevokeAdminSessionParams{ID uuid.UUID; TenantID uuid.UUID}) (RevokeAdminSessionRow{ID uuid.UUID; RevokedAt *time.Time}, error)",
	"RevokeAdminSessionsForAdmin":      "(context.Context, RevokeAdminSessionsForAdminParams{TenantID uuid.UUID; AdminUserID uuid.UUID}) ([]uuid.UUID, error)",
	"RevokeOtherAdminSessionsForAdmin": "(context.Context, RevokeOtherAdminSessionsForAdminParams{TenantID uuid.UUID; AdminUserID uuid.UUID; ExceptSessionID uuid.UUID}) ([]uuid.UUID, error)",
	"RevokeSession":                    "(context.Context, RevokeSessionParams{ID uuid.UUID; TenantID uuid.UUID}) (RevokeSessionRow{ID uuid.UUID; RevokedAt *time.Time}, error)",
	"RevokeSessionsForEmployee":        "(context.Context, RevokeSessionsForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]uuid.UUID, error)",
	"SecondsSinceLastRecordedTap":      "(context.Context, SecondsSinceLastRecordedTapParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; WindowSeconds float64}) (float64, error)",
	"SetEmployeeEmail":                 "(context.Context, SetEmployeeEmailParams{Email *string; TenantID uuid.UUID; ID uuid.UUID}) (SetEmployeeEmailRow{ID uuid.UUID; Email *string}, error)",
	"SetOwnAdminPassword":              "(context.Context, SetOwnAdminPasswordParams{PasswordHash string; ID uuid.UUID; TenantID uuid.UUID}) (uuid.UUID, error)",
	"SetPolicyEnabled":                 "(context.Context, SetPolicyEnabledParams{Enabled bool; TenantID uuid.UUID; ID uuid.UUID}) (SetPolicyEnabledRow{ID uuid.UUID; Name string; Layer string; Enabled bool}, error)",
	"SetTenantAccent":                  "(context.Context, SetTenantAccentParams{Accent string; UpdatedBy uuid.UUID; TenantID uuid.UUID}) (int64, error)",
	"SetTenantLogo":                    "(context.Context, SetTenantLogoParams{Logo []byte; LogoSha256 string; LogoMime string; LogoWidth int32; LogoHeight int32; UpdatedBy uuid.UUID; TenantID uuid.UUID}) (int64, error)",
	"TenantHasAnyTransaction":          "(context.Context, TenantHasAnyTransactionParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) (bool, error)",
	// M14-04 (ADR 0031 §5.3): the business's name (a string the shell prints) and the membership's
	// identity_id (a uuid, the switch's rate bucket) -- neither is key material: no []byte, no row dump.
	"TouchAdminSession":     "(context.Context, TouchAdminSessionParams{ID uuid.UUID; TenantID uuid.UUID}) (TouchAdminSessionRow{ID uuid.UUID; LastUsedAt *time.Time; AdminUserID uuid.UUID; Role string; FullName string; SuspendedAt *time.Time; SuspensionReason *string; TenantName string; IdentityID *uuid.UUID}, error)",
	"TouchSession":          "(context.Context, TouchSessionParams{ID uuid.UUID; TenantID uuid.UUID}) (TouchSessionRow{ID uuid.UUID; LastUsedAt *time.Time}, error)",
	"UnmountTagFromWall":    "(context.Context, UnmountTagFromWallParams{TenantID uuid.UUID; Uid string}) (UnmountTagFromWallRow{Uid string; TenantID uuid.UUID; LocationID *uuid.UUID; LastCtr int32; Status string; RetiredAt *time.Time; ReplacedBy *string; CreatedAt time.Time; EncodedAt *time.Time}, error)",
	"UpdateDepartment":      "(context.Context, UpdateDepartmentParams{Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; TenantID uuid.UUID; ID uuid.UUID}) (Department{ID uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID; Name string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; CreatedAt time.Time; DayCutoff pgtype.Time}, error)",
	"UpdateLocation":        "(context.Context, UpdateLocationParams{Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; TenantID uuid.UUID; ID uuid.UUID}) (UpdateLocationRow{ID uuid.UUID; TenantID uuid.UUID; Name string; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool; WifiSsid *string; CreatedAt time.Time}, error)",
	"UpdateTenantAccount":   "(context.Context, UpdateTenantAccountParams{Name string; BusinessType string; Timezone string; TenantID uuid.UUID}) (UpdateTenantAccountRow{ID uuid.UUID; Name string; VatNumber string; BusinessType string; Timezone string; VatVerified *bool; VatCheckedAt *time.Time; CreatedAt time.Time}, error)",
	"WithdrawPasswordReset": "(context.Context, WithdrawPasswordResetParams{TenantID uuid.UUID; ID uuid.UUID}) (error)",
	"WithTx":                "(pgx.Tx) (*Queries)",
	// M11 API-1b (migration 00043): InsertTransaction, GetLastOpenTransaction and
	// GetLastTransactionForEmployee carry transactions' three site columns -- the site
	// tenant (uuid), its venue (uuid) and the plaque's uid (text, already in tag_uid's
	// shape) -- in the params and the Transaction model. No key, no hash, no evidence column
	// joins: the model is transactions', which never held aes_key_ref.
	// M15-02 (migration 00064, ADR 0032 §A.2, §A.5): the business day. InsertTransaction,
	// GetLastOpenTransaction and GetLastTransactionForEmployee carry business_day_start (a
	// *time.Time, the frozen UTC start of a tap's business day) in the params and the Transaction
	// model; GetLastOpenTransaction takes @at (the instant the tap is decided at). The Location and
	// Department models gain day_cutoff (pgtype.Time, a wall-clock setting), named in their
	// full-row lists for the mapping; GetEmployeeForTap returns the resolved effective_day_cutoff.
	// The four Set*DayCutoff writes hand back an id and the stored time. No key, no hash, no
	// evidence: times and ids only, and none of the models is tags'.
	// M15-09 (migration 00065, ADR 0032 §B.4): who chose a tap's direction. InsertTransaction,
	// GetLastOpenTransaction and GetLastTransactionForEmployee carry direction_source (a *string,
	// 'auto' | 'employee' | NULL) in the params and the Transaction model. A word, no key, no
	// hash, no evidence; the model is transactions', which never held aes_key_ref.
	// T152 (migration 00095, ADR 0042): the shift a tap was judged against, frozen on its row.
	// InsertTransaction, GetLastOpenTransaction and GetLastTransactionForEmployee carry the five
	// shift_* columns (a source word, two pgtype.Time wall clocks, the overnight flag and a zone
	// name) in the params and the Transaction model; ListWorkedShiftEvents returns them for the
	// report. A word, two times, a bool and a zone: no key, no hash, no evidence.
	// M16-04 (migration 00109, ADR 0045 §2.4): which client wrote a tap. InsertTransaction,
	// GetLastOpenTransaction and GetLastTransactionForEmployee carry client (a *string, 'browser' |
	// 'app' | NULL) in the params and the Transaction model. A word, no key, no hash, no evidence;
	// the model is transactions', which never held aes_key_ref.
	"SetDepartmentDayCutoff": "(context.Context, SetDepartmentDayCutoffParams{DayCutoff pgtype.Time; TenantID uuid.UUID; ID uuid.UUID}) (SetDepartmentDayCutoffRow{ID uuid.UUID; DayCutoff pgtype.Time}, error)",
	"SetEmployeeDayCutoff":   "(context.Context, SetEmployeeDayCutoffParams{DayCutoff pgtype.Time; TenantID uuid.UUID; ID uuid.UUID}) (SetEmployeeDayCutoffRow{ID uuid.UUID; DayCutoff pgtype.Time}, error)",
	"SetLocationDayCutoff":   "(context.Context, SetLocationDayCutoffParams{DayCutoff pgtype.Time; TenantID uuid.UUID; ID uuid.UUID}) (SetLocationDayCutoffRow{ID uuid.UUID; DayCutoff pgtype.Time}, error)",
	"SetTenantDayCutoff":     "(context.Context, SetTenantDayCutoffParams{DayCutoff pgtype.Time; TenantID uuid.UUID}) (SetTenantDayCutoffRow{ID uuid.UUID; DayCutoff pgtype.Time}, error)",
	// M15-07 (db/queries/daycutoff.sql): the business-day settings screen's reads -- the
	// business's name, zone and cutoff; each venue's and department's name, cutoff and shift;
	// the people a level reaches (ids, placement, own cutoff -- no name, no e-mail); and the
	// venues each tapped at lately (two ids). No key, no hash, no evidence; no model is tags'.
	"GetDayCutoffBusiness": "(context.Context, uuid.UUID) (GetDayCutoffBusinessRow{Name string; Timezone string; DayCutoff pgtype.Time}, error)",
	// M15-07 review round: the change count a confirmation is bound to -- a count of the
	// level's trail rows for one target, an int and nothing else.
	"CountDayCutoffChanges":      "(context.Context, CountDayCutoffChangesParams{TenantID uuid.UUID; Target *string; Action string}) (int64, error)",
	"ListDayCutoffDepartments":   "(context.Context, ListDayCutoffDepartmentsParams{TenantID uuid.UUID; RowLimit int32}) ([]ListDayCutoffDepartmentsRow{ID uuid.UUID; LocationID uuid.UUID; Name string; DayCutoff pgtype.Time; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool}, error)",
	"ListDayCutoffPeople":        "(context.Context, ListDayCutoffPeopleParams{TenantID uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EmployeeID *uuid.UUID; RowLimit int32}) ([]ListDayCutoffPeopleRow{ID uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; DayCutoff pgtype.Time}, error)",
	"ListDayCutoffTouchedVenues": "(context.Context, ListDayCutoffTouchedVenuesParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; Since time.Time}) ([]ListDayCutoffTouchedVenuesRow{EmployeeID *uuid.UUID; LocationID *uuid.UUID}, error)",
	"ListDayCutoffVenues":        "(context.Context, ListDayCutoffVenuesParams{TenantID uuid.UUID; RowLimit int32}) ([]ListDayCutoffVenuesRow{ID uuid.UUID; Name string; DayCutoff pgtype.Time; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; Overnight bool}, error)",
	// M11 API-1 (migrations 00037-00039): the external-ref writes of the panel (K-18). Each
	// returns an id and the ref -- no key, no model type.
	"LockEmployeeForExternalRefChange": "(context.Context, LockEmployeeForExternalRefChangeParams{TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeForExternalRefChangeRow{ID uuid.UUID; ExternalRef *string; LocationID *uuid.UUID; Anonymised bool}, error)",
	"LockLocationForExternalRefChange": "(context.Context, LockLocationForExternalRefChangeParams{TenantID uuid.UUID; ID uuid.UUID}) (LockLocationForExternalRefChangeRow{ID uuid.UUID; ExternalRef *string}, error)",
	"SetEmployeeExternalRef":           "(context.Context, SetEmployeeExternalRefParams{ExternalRef *string; TenantID uuid.UUID; ID uuid.UUID}) (SetEmployeeExternalRefRow{ID uuid.UUID; ExternalRef *string}, error)",
	"SetLocationExternalRef":           "(context.Context, SetLocationExternalRefParams{ExternalRef *string; TenantID uuid.UUID; ID uuid.UUID}) (SetLocationExternalRefRow{ID uuid.UUID; ExternalRef *string}, error)",
	// M11 API-3 (migration 00051): the integration keys. The hash goes IN (InsertAPIKey) and
	// never comes back -- no row type carries token_hash, and tappa_app cannot read the column.
	"InsertAPIKey": "(context.Context, InsertAPIKeyParams{TenantID uuid.UUID; Name string; TokenHash string; PrefixHint string; CreatedBy uuid.UUID}) (InsertAPIKeyRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	// T174: the list also reads the creating membership's name and status (never its address).
	"ListAPIKeys":           "(context.Context, uuid.UUID) ([]ListAPIKeysRow{ID uuid.UUID; Name string; PrefixHint string; CreatedBy uuid.UUID; CreatedAt time.Time; LastUsedAt *time.Time; RevokedAt *time.Time; CreatorName string; CreatorStatus string; CreatorRole string}, error)",
	"RevokeAPIKey":          "(context.Context, RevokeAPIKeyParams{TenantID uuid.UUID; ID uuid.UUID}) (RevokeAPIKeyRow{ID uuid.UUID; Name string; PrefixHint string; RevokedAt *time.Time}, error)",
	"RevokeAllAPIKeys":      "(context.Context, uuid.UUID) ([]RevokeAllAPIKeysRow{ID uuid.UUID; Name string; PrefixHint string; RevokedAt *time.Time}, error)",
	"TouchAPIKey":           "(context.Context, TouchAPIKeyParams{TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"GetTenantAPIEnabledAt": "(context.Context, uuid.UUID) (*time.Time, error)",
	"GetAPIKeyRevokedAt":    "(context.Context, GetAPIKeyRevokedAtParams{TenantID uuid.UUID; ID uuid.UUID}) (*time.Time, error)",
	// M11 API-4 (migration 00052): the Idempotency-Key ledger -- a request hash goes in, a status and
	// a record's id come back; no body, no key.
	"DeleteExpiredIdempotency":       "(context.Context, uuid.UUID) (int64, error)",
	"DeleteExpiredIdempotencyForKey": "(context.Context, DeleteExpiredIdempotencyForKeyParams{TenantID uuid.UUID; KeyID uuid.UUID; IdemKey string}) (int64, error)",
	"ClaimIdempotency":               "(context.Context, ClaimIdempotencyParams{TenantID uuid.UUID; KeyID uuid.UUID; IdemKey string; RequestHash string}) (int64, error)",
	"GetIdempotency":                 "(context.Context, GetIdempotencyParams{TenantID uuid.UUID; KeyID uuid.UUID; IdemKey string}) (GetIdempotencyRow{RequestHash string; Status *int16; ResultRef *uuid.UUID}, error)",
	"RecordIdempotency":              "(context.Context, RecordIdempotencyParams{Status *int16; ResultRef *uuid.UUID; TenantID uuid.UUID; KeyID uuid.UUID; IdemKey string}) (int64, error)",
	// M11 API-5: PUT /v1/locations/{ref} -- a venue's name, ref and K-20 label go in; the row comes
	// back with its evidence columns only so the trail can say whether it has proof of place. No key,
	// no tag, nothing of a person.
	"LockLocationByExternalRef": "(context.Context, LockLocationByExternalRefParams{TenantID uuid.UUID; ExternalRef *string}) (LockLocationByExternalRefRow{ID uuid.UUID; Name string; ExternalRef *string; Active bool; CreatedAt time.Time; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric}, error)",
	"CreateLocationFromAPI":     "(context.Context, CreateLocationFromAPIParams{Name string; ExternalRef *string; Active bool; TenantID uuid.UUID}) (CreateLocationFromAPIRow{ID uuid.UUID; Name string; ExternalRef *string; Active bool; CreatedAt time.Time; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric}, error)",
	"UpdateLocationFromAPI":     "(context.Context, UpdateLocationFromAPIParams{Name string; Active bool; TenantID uuid.UUID; ID uuid.UUID}) (UpdateLocationFromAPIRow{ID uuid.UUID; Name string; ExternalRef *string; Active bool; CreatedAt time.Time; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric}, error)",
	"GetLocationForAPI":         "(context.Context, GetLocationForAPIParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLocationForAPIRow{ID uuid.UUID; Name string; ExternalRef *string; Active bool; CreatedAt time.Time; StaticIps []netip.Prefix; GpsLat pgtype.Numeric; GpsLng pgtype.Numeric}, error)",
	// M11 API-9 (table from 00048): the owner's webhook endpoint. The SEALED signing key goes in
	// (InsertWebhookEndpoint, RotateWebhookEndpointKey) and comes back on ONE read -- the one that
	// signs (GetWebhookEndpointForSigning); the panel's read names no key. No plaintext key anywhere.
	"GetWebhookEndpoint":           "(context.Context, uuid.UUID) (GetWebhookEndpointRow{ID uuid.UUID; Url string; Active bool; CreatedAt time.Time; RotatedAt *time.Time}, error)",
	"GetWebhookEndpointForSigning": "(context.Context, uuid.UUID) (GetWebhookEndpointForSigningRow{ID uuid.UUID; Url string; SigningKeySealed []byte; Active bool}, error)",
	"InsertWebhookEndpoint":        "(context.Context, InsertWebhookEndpointParams{TenantID uuid.UUID; ID uuid.UUID; Url string; SigningKeySealed []byte}) (time.Time, error)",
	"RotateWebhookEndpointKey":     "(context.Context, RotateWebhookEndpointKeyParams{SigningKeySealed []byte; TenantID uuid.UUID; ID uuid.UUID}) (*time.Time, error)",
	"ReaddressWebhookEndpoint":     "(context.Context, ReaddressWebhookEndpointParams{Url string; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"SetWebhookEndpointActive":     "(context.Context, SetWebhookEndpointActiveParams{Active bool; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"LockWebhookBucket":            "(context.Context, uuid.UUID) (LockWebhookBucketRow{ID uuid.UUID; Unlocked bool}, error)",
	"ReadWebhookBucket":            "(context.Context, ReadWebhookBucketParams{TenantID uuid.UUID; Actions []string; WindowSeconds int32}) (ReadWebhookBucketRow{Spent int32; Oldest time.Time}, error)",
	// M11 API-10 (table from 00048): the deliveries. A lease, a result (a closed class and a status --
	// never the remote's text), the event's snapshot columns (no address, coordinate, note or policy
	// context exist to read), the log's page and the resend. No key and no address: the one read
	// that carries the sealed key stays GetWebhookEndpointForSigning.
	"ClaimWebhookDelivery":         "(context.Context, ClaimWebhookDeliveryParams{LeaseSeconds int32; TenantID uuid.UUID}) (ClaimWebhookDeliveryRow{ID uuid.UUID; EndpointID uuid.UUID; PunchEventSeq int64; Attempt int32; LeaseUntil *time.Time}, error)",
	"GetPunchEventForDelivery":     "(context.Context, GetPunchEventForDeliveryParams{TenantID uuid.UUID; Seq int64}) (GetPunchEventForDeliveryRow{Seq int64; PunchID uuid.UUID; Version int32; Status string; PunchTime time.Time; RecordedAt time.Time; Channel string; Direction string; DirectionSource *string; EmployeeID uuid.UUID; EmployeeRef *string; EmployeeCode *string; EmployeeCompany *string; LocationID *uuid.UUID; LocationRef *string; LocationName *string; LocationCompany *string; TagUid *string}, error)",
	"RecordWebhookDeliveryResult":  "(context.Context, RecordWebhookDeliveryResultParams{State string; DelaySeconds int32; LastStatus *int32; LastErrorClass *string; TenantID uuid.UUID; ID uuid.UUID; LeaseUntil *time.Time}) (RecordWebhookDeliveryResultRow{Attempt int32; State string; NextAttemptAt time.Time}, error)",
	"NextWebhookDeliveryDue":       "(context.Context, uuid.UUID) (NextWebhookDeliveryDueRow{Pending int32; DueInSeconds int64}, error)",
	"ListWebhookDeliveries":        "(context.Context, ListWebhookDeliveriesParams{TenantID uuid.UUID; BeforeAt time.Time; BeforeID uuid.UUID; RetentionDays int32; PageSize int32}) ([]ListWebhookDeliveriesRow{ID uuid.UUID; PunchEventSeq int64; Attempt int32; NextAttemptAt time.Time; LeaseUntil *time.Time; State string; LastStatus *int32; LastErrorClass *string; CreatedAt time.Time; DeliveredAt *time.Time; PunchID uuid.UUID; InFlight bool}, error)",
	"LockWebhookDeliveryForResend": "(context.Context, LockWebhookDeliveryForResendParams{TenantID uuid.UUID; ID uuid.UUID; RetentionDays int32}) (LockWebhookDeliveryForResendRow{ID uuid.UUID; EndpointID uuid.UUID; State string; InFlight bool}, error)",
	"ResendWebhookDelivery":        "(context.Context, ResendWebhookDeliveryParams{TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	// T130 (00058): the retention. The log's and the resend's reads take the window's days (an int,
	// nothing is handed back that was not before); the sweep deletes and answers a count.
	"DeleteSettledWebhookDeliveries": "(context.Context, DeleteSettledWebhookDeliveriesParams{TenantID uuid.UUID; RetentionDays int32; MaxRows int32}) (int64, error)",
	// M11 API-10: an approval's site business (K-19's second tenant) -- an id, nothing of the record.
	"GetReviewedPunchSite": "(context.Context, GetReviewedPunchSiteParams{TenantID uuid.UUID; ID uuid.UUID}) (*uuid.UUID, error)",
	// M14-15 (00077): the owner's side of an administrator invitation. The token's HASH goes in (a
	// 64-hex string, never the token) and is never handed back -- tappa_app cannot read token_hash; the
	// list returns the address and the name the owner typed, to the owner's page alone.
	"CancelOpenAdminInvitesForAddress": "(context.Context, CancelOpenAdminInvitesForAddressParams{TenantID uuid.UUID; Email string}) (int64, error)",
	"InsertAdminInvite":                "(context.Context, InsertAdminInviteParams{Email string; FullName string; Role string; TokenHash string; ExpiresAt time.Time; TenantID uuid.UUID; InvitedBy uuid.UUID}) (InsertAdminInviteRow{ID uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time}, error)",
	"ListAdminInvites":                 "(context.Context, uuid.UUID) ([]ListAdminInvitesRow{ID uuid.UUID; Email string; FullName string; Role string; InvitedBy uuid.UUID; CreatedAt time.Time; ExpiresAt time.Time; UsedAt *time.Time; CancelledAt *time.Time}, error)",
	"CancelAdminInvite":                "(context.Context, CancelAdminInviteParams{TenantID uuid.UUID; ID uuid.UUID}) (CancelAdminInviteRow{ID uuid.UUID; ExpiresAt time.Time}, error)",
	"AdminInviteBusinessSuspended":     "(context.Context, AdminInviteBusinessSuspendedParams{TenantID uuid.UUID; ID uuid.UUID}) (bool, error)",
	// M14-16: the owner's side of a business's memberships. Ids, the role and status words, the name and
	// the address the business holds for its own people -- no identity_id, no link column, no digest.
	"LockActiveAdminOwners": "(context.Context, uuid.UUID) ([]uuid.UUID, error)",
	"LockAdminMember":       "(context.Context, LockAdminMemberParams{TenantID uuid.UUID; ID uuid.UUID}) (LockAdminMemberRow{ID uuid.UUID; Role string; Status string}, error)",
	"ListAdminMembers":      "(context.Context, uuid.UUID) ([]ListAdminMembersRow{ID uuid.UUID; FullName string; Email *string; Role string; Status string; CreatedAt time.Time; LastLoginAt *time.Time}, error)",
	"SetAdminMemberStatus":  "(context.Context, SetAdminMemberStatusParams{Status string; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"SetAdminMemberRole":    "(context.Context, SetAdminMemberRoleParams{Role string; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	// Issue #37 phase 1 (ADR 0047 §14.5, migration 00106): api_idempotency's grant namespace -- the
	// four twins of the key statements. No bytes; the grant id is not a secret.
	"ClaimIdempotencyForGrant":            "(context.Context, ClaimIdempotencyForGrantParams{TenantID uuid.UUID; GrantID uuid.UUID; IdemKey string; RequestHash string}) (int64, error)",
	"DeleteExpiredIdempotencyForGrantKey": "(context.Context, DeleteExpiredIdempotencyForGrantKeyParams{TenantID uuid.UUID; GrantID uuid.UUID; IdemKey string}) (int64, error)",
	"GetIdempotencyForGrant":              "(context.Context, GetIdempotencyForGrantParams{TenantID uuid.UUID; GrantID uuid.UUID; IdemKey string}) (GetIdempotencyForGrantRow{RequestHash string; Status *int16; ResultRef *uuid.UUID}, error)",
	"RecordIdempotencyForGrant":           "(context.Context, RecordIdempotencyForGrantParams{Status *int16; ResultRef *uuid.UUID; TenantID uuid.UUID; GrantID uuid.UUID; IdemKey string}) (int64, error)",
	// Issue #37 phase 1 (ADR 0047 §5, §11.3, §12; db/queries/oauth.sql): the OAuth codes, grants and
	// tokens. No method hands back a hash or a secret: the hashes are only ever PARAMETERS (an INSERT's
	// code_hash / token_hash), tappa_app cannot SELECT either column (00104), and the resolvers that
	// filter on them are hand-written (internal/db/resolveoauth.go). No bytes, no tags.
	"ConsumeOAuthCode":                 "(context.Context, ConsumeOAuthCodeParams{CodeID uuid.UUID; TenantID uuid.UUID}) (ConsumeOAuthCodeRow{Reached bool; Spent bool; PriorConsumedAt *time.Time; PriorGrantID *uuid.UUID; ClientID *uuid.UUID; RedirectUri *string; CodeChallenge *string; Scopes []string; CreatedBy *uuid.UUID}, error)",
	"DeleteExpiredOAuthCodes":          "(context.Context, uuid.UUID) (int64, error)",
	"DeleteExpiredOAuthTokensForGrant": "(context.Context, DeleteExpiredOAuthTokensForGrantParams{TenantID uuid.UUID; GrantID uuid.UUID}) (int64, error)",
	"DisconnectOAuthGrant":             "(context.Context, DisconnectOAuthGrantParams{Actor uuid.UUID; ID uuid.UUID; TenantID uuid.UUID}) (int64, error)",
	"GetOAuthRefreshTokenState":        "(context.Context, GetOAuthRefreshTokenStateParams{TenantID uuid.UUID; TokenID uuid.UUID}) (GetOAuthRefreshTokenStateRow{UsedAt *time.Time; RevokedAt *time.Time; ExpiresAt time.Time; WithinTolerance bool}, error)",
	"GetTenantAPIGate":                 "(context.Context, uuid.UUID) (GetTenantAPIGateRow{ApiEnabledAt *time.Time; ApiCode *string}, error)",
	// Issue #37 phase 3: the access token's lifetime by the database's clock, the Disconnect's read
	// of the grant's app, and GET /v1/business's card.
	"CheckOAuthAccessTokenLive":   "(context.Context, CheckOAuthAccessTokenLiveParams{TenantID uuid.UUID; TokenID uuid.UUID}) (bool, error)",
	"GetOAuthGrantForPanel":       "(context.Context, GetOAuthGrantForPanelParams{TenantID uuid.UUID; ID uuid.UUID}) (GetOAuthGrantForPanelRow{ID uuid.UUID; ClientID uuid.UUID}, error)",
	"GetAPIBusiness":              "(context.Context, uuid.UUID) (GetAPIBusinessRow{ID uuid.UUID; Name string; ApiCode *string}, error)",
	"InsertOAuthCode":             "(context.Context, InsertOAuthCodeParams{TenantID uuid.UUID; CodeHash string; ClientID uuid.UUID; CreatedBy uuid.UUID; RedirectUri string; Scopes []string; CodeChallenge string}) (InsertOAuthCodeRow{ID uuid.UUID; ExpiresAt time.Time}, error)",
	"InsertOAuthGrant":            "(context.Context, InsertOAuthGrantParams{TenantID uuid.UUID; ClientID uuid.UUID; Scopes []string; CreatedBy uuid.UUID}) (InsertOAuthGrantRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertOAuthToken":            "(context.Context, InsertOAuthTokenParams{TenantID uuid.UUID; GrantID uuid.UUID; Kind string; TokenHash string; Scopes []string}) (InsertOAuthTokenRow{ID uuid.UUID; ExpiresAt time.Time; ExpiresIn int64}, error)",
	"ListConnectedApps":           "(context.Context, uuid.UUID) ([]ListConnectedAppsRow{ID uuid.UUID; ClientID uuid.UUID; Scopes []string; CreatedBy uuid.UUID; ApproverName string; ApproverStatus string; CreatedAt time.Time; LastUsedAt *time.Time; HasLiveRefresh bool}, error)",
	"ListLiveWritingOAuthClients": "(context.Context, uuid.UUID) ([]uuid.UUID, error)",
	"LockLiveOAuthGrant":          "(context.Context, LockLiveOAuthGrantParams{TenantID uuid.UUID; GrantID uuid.UUID}) (LockLiveOAuthGrantRow{ID uuid.UUID; ClientID uuid.UUID; Scopes []string}, error)",
	"RevokeOAuthAccessToken":      "(context.Context, RevokeOAuthAccessTokenParams{TenantID uuid.UUID; TokenID uuid.UUID}) (int64, error)",
	"RevokeOAuthGrant":            "(context.Context, RevokeOAuthGrantParams{Reason string; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"RevokeOtherLiveOAuthTokens":  "(context.Context, RevokeOtherLiveOAuthTokensParams{TenantID uuid.UUID; GrantID uuid.UUID}) (int64, error)",
	"RotateOAuthRefreshToken":     "(context.Context, RotateOAuthRefreshTokenParams{TenantID uuid.UUID; TokenID uuid.UUID}) (uuid.UUID, error)",
	"SetOAuthCodeGrant":           "(context.Context, SetOAuthCodeGrantParams{GrantID uuid.UUID; TenantID uuid.UUID; CodeID uuid.UUID}) (int64, error)",
	"SupersedeLiveOAuthGrants":    "(context.Context, SupersedeLiveOAuthGrantsParams{TenantID uuid.UUID; ClientID uuid.UUID}) ([]uuid.UUID, error)",
	"TouchOAuthGrant":             "(context.Context, TouchOAuthGrantParams{TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	// M16-03 (migration 00108, ADR 0045 §2.3): the native app's devices and single-use request nonces
	// (appdevices.sql). The device key goes IN (CreateAppDeviceParams.PublicKey) and is never handed
	// back -- tappa_app cannot SELECT public_key or key_digest -- and the nonce's hash goes in and is
	// never returned either; ids, instants, the platform, the coarse label and a count.
	"CreateAppDevice":             "(context.Context, CreateAppDeviceParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Platform string; PublicKey []byte; DeviceLabel *string}) (CreateAppDeviceRow{ID uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; Platform string; DeviceLabel *string; CreatedAt time.Time; LastUsedAt *time.Time; RevokedAt *time.Time}, error)",
	"TouchAppDevice":              "(context.Context, TouchAppDeviceParams{ID uuid.UUID; TenantID uuid.UUID}) (TouchAppDeviceRow{ID uuid.UUID; LastUsedAt *time.Time}, error)",
	"RevokeAppDevice":             "(context.Context, RevokeAppDeviceParams{ID uuid.UUID; TenantID uuid.UUID}) (RevokeAppDeviceRow{ID uuid.UUID; RevokedAt *time.Time}, error)",
	"RevokeAppDevicesForEmployee": "(context.Context, RevokeAppDevicesForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]uuid.UUID, error)",
	"IssueAppRequestNonce":        "(context.Context, IssueAppRequestNonceParams{NonceHash string; TtlSeconds int32; DeviceID uuid.UUID; TenantID uuid.UUID}) (IssueAppRequestNonceRow{ID uuid.UUID; ExpiresAt time.Time}, error)",
	"ConsumeAppRequestNonce":      "(context.Context, ConsumeAppRequestNonceParams{TenantID uuid.UUID; DeviceID uuid.UUID; NonceHash string}) (uuid.UUID, error)",
	"CountLiveAppRequestNonces":   "(context.Context, CountLiveAppRequestNoncesParams{TenantID uuid.UUID; DeviceID uuid.UUID}) (int32, error)",
	"DeleteDeadAppRequestNonces":  "(context.Context, DeleteDeadAppRequestNoncesParams{TenantID uuid.UUID; DeviceID uuid.UUID}) (int64, error)",
	// M16-07: the live-nonce cap's two statements -- the device row's lock (it hands back the id it
	// locked, nothing else) and the drop of the oldest live nonces (a row count).
	"LockAppDeviceForNonce":          "(context.Context, LockAppDeviceForNonceParams{ID uuid.UUID; TenantID uuid.UUID}) (uuid.UUID, error)",
	"DropOldestLiveAppRequestNonces": "(context.Context, DropOldestLiveAppRequestNoncesParams{TenantID uuid.UUID; DeviceID uuid.UUID; Keep int32}) (int64, error)",
	// M16-19 (migration 00111, ADR 0045 §2.5): the live QR screens (liveqr.sql). The pairing code's
	// digest and the screen session's digest go IN (CreateLiveQRDisplayParams.PairingCodeHash,
	// ConsumeLiveQRDisplayPairingParams) and are never handed back -- tappa_app cannot SELECT
	// session_hash at all; ids, a location, instants.
	"CreateLiveQRDisplay":            "(context.Context, CreateLiveQRDisplayParams{TenantID uuid.UUID; LocationID uuid.UUID; PairingCodeHash string; TtlSeconds int32}) (CreateLiveQRDisplayRow{ID uuid.UUID; LocationID uuid.UUID; PairingExpiresAt time.Time; CreatedAt time.Time}, error)",
	"ConsumeLiveQRDisplayPairing":    "(context.Context, ConsumeLiveQRDisplayPairingParams{SessionHash string; TenantID uuid.UUID; ID uuid.UUID; PairingCodeHash string}) (ConsumeLiveQRDisplayPairingRow{ID uuid.UUID; LocationID uuid.UUID; PairedAt *time.Time}, error)",
	"RevokeLiveQRDisplay":            "(context.Context, RevokeLiveQRDisplayParams{TenantID uuid.UUID; ID uuid.UUID}) (RevokeLiveQRDisplayRow{ID uuid.UUID; RevokedAt *time.Time}, error)",
	"ListLiveQRDisplaysForLocation":  "(context.Context, ListLiveQRDisplaysForLocationParams{TenantID uuid.UUID; LocationID uuid.UUID}) ([]ListLiveQRDisplaysForLocationRow{ID uuid.UUID; LocationID uuid.UUID; CreatedAt time.Time; PairingExpiresAt time.Time; PairedAt *time.Time; RevokedAt *time.Time; LastSeenAt *time.Time}, error)",
	"ClearExpiredLiveQRPairingCodes": "(context.Context, uuid.UUID) (int64, error)",
	// M16-20: the screen page's read of its own screen (its pairing instant, the venue's name and
	// state, the business's suspension; no digest), the revocation's row lock (ids and instants) and
	// the last-seen stamp (00114, a row count).
	"GetLiveQRDisplayForScreen": "(context.Context, GetLiveQRDisplayForScreenParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLiveQRDisplayForScreenRow{ID uuid.UUID; LocationID uuid.UUID; PairedAt *time.Time; RevokedAt *time.Time; LocationName string; LocationActive bool; TenantSuspended bool}, error)",
	"TouchLiveQRDisplay":        "(context.Context, TouchLiveQRDisplayParams{TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"LockLiveQRDisplay":         "(context.Context, LockLiveQRDisplayParams{TenantID uuid.UUID; ID uuid.UUID}) (LockLiveQRDisplayRow{ID uuid.UUID; LocationID uuid.UUID; PairedAt *time.Time; RevokedAt *time.Time}, error)",
	// M16-23 (migration 00115): the manager-approved activation (activationrequests.sql). The consent
	// binding's digest goes IN (CreateActivationRequestParams.BindingHash, the phone's read and the
	// collection) and is never handed back; the six-digit pairing code comes back to the two places
	// that show it (the phone that asked, the panel's list) -- ids, a name, a venue name, a client, a
	// decision, instants, booleans and counts.
	// M16-45 (migration 00116): the staff app's usual shift and the owner's switch -- shift wall
	// clocks, a venue name and booleans; no key, no token.
	// M16-43: the person's own claims for the app -- kinds, instants, an outcome; no note, no decider.
	"ListOwnPunchClaims": "(context.Context, ListOwnPunchClaimsParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Since time.Time}) ([]ListOwnPunchClaimsRow{Kind string; ClaimedAt time.Time; CreatedAt time.Time; AnchorAt time.Time; Outcome *string; ApprovedAt *time.Time}, error)",
	// M16-51 (migration 00182, ADR 0051 §2.2, §2.3): the staff app password and its link
	// (staffpasswords.sql), the password sign-in's invitations' cancellation (invites.sql) and the owner's
	// switch (tenants.sql). The token's HMAC and the bcrypt hash go IN as strings and never come back --
	// tappa_app cannot read the stored hash; ids, the person's address in the business's own spelling
	// (the link and the notice go to it), names, a VIES verdict, booleans, counts and instants.
	"LockTenantForStaffPasswordLimits":         "(context.Context, uuid.UUID) (error)",
	"GetStaffPasswordTarget":                   "(context.Context, GetStaffPasswordTargetParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Email string}) (GetStaffPasswordTargetRow{ID uuid.UUID; Email string; FullName string; BusinessName string; VatVerified *bool}, error)",
	"HasLiveStaffPasswordLink":                 "(context.Context, HasLiveStaffPasswordLinkParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (bool, error)",
	"CountStaffPasswordLinksForTenant":         "(context.Context, uuid.UUID) (CountStaffPasswordLinksForTenantRow{LastHour int32; LastDay int32}, error)",
	"CountStaffPasswordLinksForEmployee":       "(context.Context, CountStaffPasswordLinksForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (CountStaffPasswordLinksForEmployeeRow{LastHour int32; LastDay int32}, error)",
	"RevokeExpiredStaffPasswordLinks":          "(context.Context, RevokeExpiredStaffPasswordLinksParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	"CreateStaffPasswordLink":                  "(context.Context, CreateStaffPasswordLinkParams{TokenHash string; TtlSeconds int32; TenantID uuid.UUID; EmployeeID uuid.UUID}) (CreateStaffPasswordLinkRow{ID uuid.UUID; LinkEmail string; ExpiresAt time.Time}, error)",
	"WithdrawStaffPasswordLink":                "(context.Context, WithdrawStaffPasswordLinkParams{TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"GetStaffPasswordLinkForUse":               "(context.Context, GetStaffPasswordLinkForUseParams{TenantID uuid.UUID; TokenHash string}) (GetStaffPasswordLinkForUseRow{ID uuid.UUID; EmployeeID uuid.UUID; Live bool; AddressHolds bool; PersonAllowed bool}, error)",
	"UseStaffPasswordLink":                     "(context.Context, UseStaffPasswordLinkParams{TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"RevokeOtherStaffPasswordLinks":            "(context.Context, RevokeOtherStaffPasswordLinksParams{TenantID uuid.UUID; EmployeeID uuid.UUID; KeepID uuid.UUID}) (int64, error)",
	"DeleteEmployeePasswordForUnarchive":       "(context.Context, DeleteEmployeePasswordForUnarchiveParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	"RevokeLiveStaffPasswordLinksForUnarchive": "(context.Context, RevokeLiveStaffPasswordLinksForUnarchiveParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	"UpdateEmployeePassword":                   "(context.Context, UpdateEmployeePasswordParams{Digest string; TenantID uuid.UUID; EmployeeID uuid.UUID; LinkID uuid.UUID}) (int64, error)",
	"InsertEmployeePassword":                   "(context.Context, InsertEmployeePasswordParams{Digest string; TenantID uuid.UUID; EmployeeID uuid.UUID; LinkID uuid.UUID}) (int64, error)",
	"GetStaffNoticeRecipient":                  "(context.Context, GetStaffNoticeRecipientParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetStaffNoticeRecipientRow{Email string; FullName string; BusinessName string; VatVerified *bool}, error)",
	// M16-55 (migration 00185, ADR 0051 §2.9): businessdeletion.sql's three.
	"GetBusinessDeletionOwner":                "(context.Context, GetBusinessDeletionOwnerParams{AdminUserID uuid.UUID; TenantID uuid.UUID}) (GetBusinessDeletionOwnerRow{Role string; Status string; Email *string; TenantName string; VatVerified *bool; Timezone string}, error)",
	"InsertBusinessDeletionRequest":           "(context.Context, InsertBusinessDeletionRequestParams{TenantID uuid.UUID; RequestedBy uuid.UUID; ConfirmTo *string}) (InsertBusinessDeletionRequestRow{ID uuid.UUID; RequestedAt time.Time}, error)",
	"GetAdminNoticeRecipient":                 "(context.Context, GetAdminNoticeRecipientParams{AdminUserID uuid.UUID; TenantID uuid.UUID}) (GetAdminNoticeRecipientRow{Email *string; BusinessName string; VatVerified *bool; Timezone string}, error)",
	"CancelPendingPasswordInvitesForEmployee": "(context.Context, CancelPendingPasswordInvitesForEmployeeParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]uuid.UUID, error)",
	"GetTenantStaffPasswordSigninForUpdate":   "(context.Context, uuid.UUID) (bool, error)",
	"SetTenantStaffPasswordSignin":            "(context.Context, SetTenantStaffPasswordSigninParams{StaffPasswordSignin bool; TenantID uuid.UUID}) (int64, error)",
	// M16-30/31: the owner's My hours window (read, locked read, write) and the person's own week --
	// ListWorkedShiftEvents' columns for one person, the records as state words, the waiting count; no
	// coordinate, address, trust or note.
	"CountOwnWaiting":                   "(context.Context, CountOwnWaitingParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; FromAt time.Time; ToAt time.Time}) (CountOwnWaitingRow{Records int32; Claims int32}, error)",
	"ListOwnRecords":                    "(context.Context, ListOwnRecordsParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; FromAt time.Time; ToAt time.Time; AfterAt *time.Time; AfterID *uuid.UUID; RowLimit int32}) ([]ListOwnRecordsRow{ID uuid.UUID; OccurredAt time.Time; Type *string; Channel string; Verdict string; ReviewOutcome *string; LocationName *string; SiteLocationID *uuid.UUID; ClaimID *uuid.UUID; ClaimOutcome *string}, error)",
	"GetTenantStaffHoursWeeksForUpdate": "(context.Context, uuid.UUID) (*int16, error)",
	"SetTenantStaffHoursWeeks":          "(context.Context, SetTenantStaffHoursWeeksParams{StaffHoursWeeks *int16; TenantID uuid.UUID}) (int64, error)",
	"GetTenantStaffHours":               "(context.Context, uuid.UUID) (GetTenantStaffHoursRow{StaffHoursWeeks *int16; Timezone string}, error)",
	"ListWorkedShiftEventsForEmployee":  "(context.Context, ListWorkedShiftEventsForEmployeeParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; FromAt time.Time; UntilAt time.Time; RowLimit int32}) ([]ListWorkedShiftEventsForEmployeeRow{EmployeeID *uuid.UUID; OccurredAt time.Time; Type *string; Verdict string; Channel string; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; CreatedAt time.Time; BusinessDayStart *time.Time; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; ReviewOutcome *string; EmployeeName *string; LocationName *string; LocationShiftStart pgtype.Time; LocationShiftEnd pgtype.Time; LocationOvernight *bool; DepartmentShiftStart pgtype.Time; DepartmentShiftEnd pgtype.Time; DepartmentOvernight *bool}, error)",
	// M16-37: the person's latest deletion request, for the People card -- one instant and two
	// booleans derived from its detail (what it closed), never the detail itself. The repeat rule's
	// per-person advisory lock (an id and a boolean) and its "asked in the window" boolean.
	"ListEmployeeDeletionRequests":   "(context.Context, ListEmployeeDeletionRequestsParams{TenantID uuid.UUID; EmployeeTarget *string}) ([]ListEmployeeDeletionRequestsRow{At time.Time; SignedOut bool; Deactivated bool}, error)",
	"LockEmployeeForDeletionRequest": "(context.Context, LockEmployeeForDeletionRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockEmployeeForDeletionRequestRow{ID uuid.UUID; Unlocked bool}, error)",
	"RecentDeletionRequestExists":    "(context.Context, RecentDeletionRequestExistsParams{TenantID uuid.UUID; EmployeeTarget string; WindowSeconds int32}) (bool, error)",
	// M16-37: Odd shapes' list of the last 90 days' deletion requests -- the trail row's id and
	// instant, the person's id and name; no detail.
	"ListRecentDeletionRequests":          "(context.Context, ListRecentDeletionRequestsParams{TenantID uuid.UUID; WindowDays int32; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListRecentDeletionRequestsRow{ID uuid.UUID; At time.Time; EmployeeID *uuid.UUID; EmployeeName *string}, error)",
	"GetEmployeeUsualShift":               "(context.Context, GetEmployeeUsualShiftParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetEmployeeUsualShiftRow{StaffShiftVisible bool; StaffHoursWeeks *int16; DepartmentShiftStart pgtype.Time; DepartmentShiftEnd pgtype.Time; DepartmentOvernight *bool; LocationShiftStart pgtype.Time; LocationShiftEnd pgtype.Time; LocationOvernight *bool; LocationName *string}, error)",
	"GetTenantStaffShiftVisibleForUpdate": "(context.Context, uuid.UUID) (bool, error)",
	"SetTenantStaffShiftVisible":          "(context.Context, SetTenantStaffShiftVisibleParams{StaffShiftVisible bool; TenantID uuid.UUID}) (int64, error)",
	"CountLiveQRScreensForApproval":       "(context.Context, CountLiveQRScreensForApprovalParams{TenantID uuid.UUID; LocationID *uuid.UUID; SessionLifetimeSeconds int32; SeenWithinSeconds int32}) (int32, error)",
	"WithdrawOpenActivationRequests":      "(context.Context, WithdrawOpenActivationRequestsParams{TenantID uuid.UUID; InviteID uuid.UUID}) (int64, error)",
	"CreateActivationRequest":             "(context.Context, CreateActivationRequestParams{Client string; BindingHash string; PairingCode string; TtlSeconds int32; TenantID uuid.UUID; InviteID uuid.UUID}) (CreateActivationRequestRow{ID uuid.UUID; PairingCode string; CreatedAt time.Time; ExpiresAt time.Time}, error)",
	"GetActivationRequestForBinding":      "(context.Context, GetActivationRequestForBindingParams{TenantID uuid.UUID; InviteID uuid.UUID; BindingHash string}) (GetActivationRequestForBindingRow{ID uuid.UUID; PairingCode string; CreatedAt time.Time; ExpiresAt time.Time; Decision *string; DecidedBy *uuid.UUID; WithdrawnAt *time.Time; CollectedAt *time.Time; Expired bool}, error)",
	"CollectActivationApproval":           "(context.Context, CollectActivationApprovalParams{TenantID uuid.UUID; InviteID uuid.UUID; BindingHash string}) (CollectActivationApprovalRow{ID uuid.UUID; DecidedBy *uuid.UUID}, error)",
	"ListOpenActivationRequests":          "(context.Context, ListOpenActivationRequestsParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListOpenActivationRequestsRow{ID uuid.UUID; EmployeeID uuid.UUID; FullName string; LocationName *string; Client string; PairingCode string; CreatedAt time.Time; ExpiresAt time.Time; ReplacesPhone bool}, error)",
	"LockActivationRequestForDecision":    "(context.Context, LockActivationRequestForDecisionParams{AdminUserID uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (LockActivationRequestForDecisionRow{ID uuid.UUID; EmployeeID uuid.UUID; Client string; Decision *string; WithdrawnAt *time.Time; Expired bool; EmployeeDeactivated bool; InviteUsable bool; Self bool; EmployeeLocationID *uuid.UUID}, error)",
	"DecideActivationRequest":             "(context.Context, DecideActivationRequestParams{Decision string; DecidedBy *uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (DecideActivationRequestRow{ID uuid.UUID; EmployeeID uuid.UUID; Decision *string; DecidedAt *time.Time}, error)",
	// M17-03 (migration 00122): the one reader of a manager's location scope.
	"ReadAdminScope": "(context.Context, ReadAdminScopeParams{TenantID uuid.UUID; AdminUserID uuid.UUID}) (ReadAdminScopeRow{Role string; ScopeMode string; Locations []uuid.UUID}, error)",
	// M17-05 (migrations 00123-00124): the employee card. The hours come back as decimal text (never a
	// float); the personal details' three statements are the only ones naming their table (internal/
	// domain/tenant's allow-list) and hand back the person's own fields to the card alone; no result carries
	// bytes or a digest.
	"GetEmployeeEmployment":         "(context.Context, GetEmployeeEmploymentParams{TenantID uuid.UUID; ID uuid.UUID}) (GetEmployeeEmploymentRow{ID uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; RegistrationStatus *string; FixedHours string; StandardHoursPerDay string; PositionID *uuid.UUID; CompanyLabelID *uuid.UUID; DefaultPayType string; Anonymised bool}, error)",
	"LockEmployeeEmployment":        "(context.Context, LockEmployeeEmploymentParams{TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeEmploymentRow{ID uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; RegistrationStatus *string; FixedHours string; StandardHoursPerDay string; PositionID *uuid.UUID; CompanyLabelID *uuid.UUID; DefaultPayType string; Anonymised bool}, error)",
	"SetEmployeeEmployment":         "(context.Context, SetEmployeeEmploymentParams{HireDate pgtype.Date; EmploymentType *string; RegistrationStatus *string; FixedHours string; StandardHoursPerDay string; PositionID *uuid.UUID; CompanyLabelID *uuid.UUID; DefaultPayType string; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"ListPositions":                 "(context.Context, uuid.UUID) ([]ListPositionsRow{ID uuid.UUID; Name string; IsActive bool}, error)",
	"CreatePosition":                "(context.Context, CreatePositionParams{Name string; TenantID uuid.UUID}) (uuid.UUID, error)",
	"SetPositionActive":             "(context.Context, SetPositionActiveParams{IsActive bool; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"DeletePosition":                "(context.Context, DeletePositionParams{TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"ListCompanyLabels":             "(context.Context, uuid.UUID) ([]ListCompanyLabelsRow{ID uuid.UUID; Code string; Name string; IsActive bool}, error)",
	"CreateCompanyLabel":            "(context.Context, CreateCompanyLabelParams{Code string; Name string; TenantID uuid.UUID}) (uuid.UUID, error)",
	"SetCompanyLabelActive":         "(context.Context, SetCompanyLabelActiveParams{IsActive bool; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"DeleteCompanyLabel":            "(context.Context, DeleteCompanyLabelParams{TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"ListEmploymentTypeLabels":      "(context.Context, uuid.UUID) ([]ListEmploymentTypeLabelsRow{EmploymentType string; Label string}, error)",
	"GetEmploymentTypeLabel":        "(context.Context, GetEmploymentTypeLabelParams{TenantID uuid.UUID; EmploymentType string}) (string, error)",
	"InsertEmploymentTypeLabel":     "(context.Context, InsertEmploymentTypeLabelParams{EmploymentType string; Label string; TenantID uuid.UUID}) (string, error)",
	"UpdateEmploymentTypeLabel":     "(context.Context, UpdateEmploymentTypeLabelParams{Label string; TenantID uuid.UUID; EmploymentType string}) (string, error)",
	"LockEmployeePayPeriods":        "(context.Context, LockEmployeePayPeriodsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockEmployeePayPeriodsRow{ID uuid.UUID; DefaultPayType string; Unlocked bool; Anonymised bool}, error)",
	"ListEmployeePayPeriods":        "(context.Context, ListEmployeePayPeriodsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListEmployeePayPeriodsRow{ID uuid.UUID; PayType string; StartDate pgtype.Date; EndDate pgtype.Date}, error)",
	"InsertEmployeePayPeriod":       "(context.Context, InsertEmployeePayPeriodParams{PayType string; StartDate pgtype.Date; EndDate pgtype.Date; TenantID uuid.UUID; EmployeeID uuid.UUID}) (uuid.UUID, error)",
	"SetEmployeePayPeriodType":      "(context.Context, SetEmployeePayPeriodTypeParams{PayType string; TenantID uuid.UUID; EmployeeID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"CloseEmployeePayPeriod":        "(context.Context, CloseEmployeePayPeriodParams{EndDate pgtype.Date; TenantID uuid.UUID; EmployeeID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"LockEmployeePersonalDetails":   "(context.Context, LockEmployeePersonalDetailsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockEmployeePersonalDetailsRow{ID uuid.UUID; Unlocked bool; Anonymised bool}, error)",
	"GetEmployeePersonalDetails":    "(context.Context, GetEmployeePersonalDetailsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetEmployeePersonalDetailsRow{EmployeeID uuid.UUID; Nickname *string; Gender *string; BirthDate pgtype.Date; Nationality *string; IDCardNumber *string; PassportNumber *string; Address *string; PhonePrimary *string; PhoneSecondary *string; GreetingLanguage *string; GreetingsEnabled bool}, error)",
	"InsertEmployeePersonalDetails": "(context.Context, InsertEmployeePersonalDetailsParams{Nickname *string; Gender *string; BirthDate pgtype.Date; Nationality *string; IDCardNumber *string; PassportNumber *string; Address *string; PhonePrimary *string; PhoneSecondary *string; GreetingLanguage *string; GreetingsEnabled bool; TenantID uuid.UUID; EmployeeID uuid.UUID}) (uuid.UUID, error)",
	"UpdateEmployeePersonalDetails": "(context.Context, UpdateEmployeePersonalDetailsParams{Nickname *string; Gender *string; BirthDate pgtype.Date; Nationality *string; IDCardNumber *string; PassportNumber *string; Address *string; PhonePrimary *string; PhoneSecondary *string; GreetingLanguage *string; GreetingsEnabled bool; TenantID uuid.UUID; EmployeeID uuid.UUID}) (uuid.UUID, error)",
	// M17-06: the person card's screens. The card is read in a view (its row: the person's own card fields and the
	// names of the units and lists it points at -- no personal field, no bytes); the unit history, the card's trail
	// rows (action, instant, the writer's value-free detail); the rename and the add's hire fields; the
	// directory's counts (numbers only -- the birthday count is a count, never a value); the own-card rule's link.
	"GetEmployeeCardInView":    "(context.Context, GetEmployeeCardInViewParams{TenantID uuid.UUID; ID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) (GetEmployeeCardInViewRow{ID uuid.UUID; FullName string; Status string; EmployeeCode *string; ExternalRef *string; Role *string; AdminUserID *uuid.UUID; LocationID *uuid.UUID; LocationName *string; DepartmentID *uuid.UUID; DepartmentName *string; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; RegistrationStatus *string; FixedHours string; StandardHoursPerDay string; PositionID *uuid.UUID; PositionName *string; CompanyLabelID *uuid.UUID; CompanyCode *string; CompanyName *string; DefaultPayType string; AnonymisedAt *time.Time}, error)",
	"ListEmployeeUnitHistory":  "(context.Context, ListEmployeeUnitHistoryParams{ScopeAll bool; ScopeLocations []uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListEmployeeUnitHistoryRow{EffectiveFrom pgtype.Date; CreatedAt time.Time; InView bool; LocationName string; DepartmentName string}, error)",
	"ListEmployeeCardActivity": "(context.Context, ListEmployeeCardActivityParams{TenantID uuid.UUID; Target string; Actions []string; EmployeeID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListEmployeeCardActivityRow{Action string; At time.Time; Detail string}, error)",
	"SetEmployeeFullName":      "(context.Context, SetEmployeeFullNameParams{FullName string; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"SetNewEmployeeHire":       "(context.Context, SetNewEmployeeHireParams{HireDate pgtype.Date; PositionID *uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"CountDirectory":           "(context.Context, CountDirectoryParams{HiredSince pgtype.Date; Today pgtype.Date; TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; Status *string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName *string; EmploymentType *string; RegistrationStatus *string; PayType *string}) (CountDirectoryRow{Total int64; OnBooks int64; Units int64; NewHires int64}, error)",
	"CountUpcomingBirthdays":   "(context.Context, CountUpcomingBirthdaysParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; MonthDays []string; Status *string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; FullName *string; EmploymentType *string; RegistrationStatus *string; PayType *string}) (int64, error)",
	"GetEmployeeCardLink":      "(context.Context, GetEmployeeCardLinkParams{TenantID uuid.UUID; ID uuid.UUID}) (*uuid.UUID, error)",
	"LockEmployeeName":         "(context.Context, LockEmployeeNameParams{TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeNameRow{FullName string; Anonymised bool}, error)",
	// M17-08 (migration 00127): the dated home unit. The writer copies the unit from the employees row and
	// hands back the row's own ids, its Monday and the database's created_at; the resolver's read hands back
	// the rows in force -- ids, a Monday and a timestamp, no name, no bytes, no digest.
	"InsertEmployeeUnitAssignment":    "(context.Context, InsertEmployeeUnitAssignmentParams{EffectiveFrom pgtype.Date; CreatedBy uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID}) (InsertEmployeeUnitAssignmentRow{ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	"ListEmployeeUnitAssignmentsUpTo": "(context.Context, ListEmployeeUnitAssignmentsUpToParams{TenantID uuid.UUID; AsOf pgtype.Date}) ([]ListEmployeeUnitAssignmentsUpToRow{ID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	// M17-10 (migration 00128): a panel member's own preferences. The read hands back the member's own value
	// as bytes -- a jsonb unit (ids) or column map (short names), never a key, a digest or another member's;
	// the upsert hands back the database's updated_at; the unit list hands back the business's venue and
	// department ids and names in the panel's order. None calls a definer.
	"ReadAdminPreference":  "(context.Context, ReadAdminPreferenceParams{TenantID uuid.UUID; AdminUserID uuid.UUID; Key string}) ([]byte, error)",
	"WriteAdminPreference": "(context.Context, WriteAdminPreferenceParams{TenantID uuid.UUID; AdminUserID uuid.UUID; Key string; Value []byte}) (time.Time, error)",
	"ListPanelUnits":       "(context.Context, uuid.UUID) ([]ListPanelUnitsRow{LocationID uuid.UUID; DepartmentID *uuid.UUID; LocationName string; DepartmentName *string}, error)",
	// M17-50 (migration 00134): who decides. The review's target read hands back the record's person, channel,
	// writer, verdict, direction and instant -- no evidence, no plaque, no key; the membership read hands back a
	// role, a status and one boolean; the other managers' read hands back ids alone (their mode is read through
	// ReadAdminScope). The changed signatures above add a boolean or a closed class word as a parameter.
	"ReadReviewTarget":        "(context.Context, ReadReviewTargetParams{TenantID uuid.UUID; ID uuid.UUID}) (ReadReviewTargetRow{EmployeeID *uuid.UUID; Channel string; EnteredBy *uuid.UUID; Verdict string; Type *string; OccurredAt time.Time; LocationID *uuid.UUID; PeerVenue bool; BusinessDayStart *time.Time; Voided bool}, error)",
	"ReadMembershipOnPerson":  "(context.Context, ReadMembershipOnPersonParams{TenantID uuid.UUID; EmployeeID uuid.UUID; AdminUserID uuid.UUID}) (ReadMembershipOnPersonRow{Role string; Status string; OwnRecord bool}, error)",
	"ListOtherActiveManagers": "(context.Context, ListOtherActiveManagersParams{TenantID uuid.UUID; AdminUserID uuid.UUID; EmployeeID uuid.UUID}) ([]uuid.UUID, error)", // M17-50 fix round 1: the record's person, whose linked manager is no approver of it
	// M17-51 (migration 00135): the owner's link screen. The row's lock and the row read hand back the person's id,
	// name, address, status and link; the writer hands back the row's id; the member read a login's name, address,
	// role and status; the two lists ids, names, addresses, statuses, links and one boolean; the two counts
	// integers. No evidence, no plaque, no key, no digest. CreateEmployee's row adds the carried link (ADR 0037 §6).
	"LockEmployeeForLink":         "(context.Context, LockEmployeeForLinkParams{TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeForLinkRow{ID uuid.UUID; FullName string; Email *string; Status string; AdminUserID *uuid.UUID}, error)",
	"SetEmployeeManagerLink":      "(context.Context, SetEmployeeManagerLinkParams{AdminUserID *uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	"GetLinkMember":               "(context.Context, GetLinkMemberParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLinkMemberRow{ID uuid.UUID; FullName string; Email *string; Role string; Status string}, error)",
	"ListLinkedEmployees":         "(context.Context, uuid.UUID) ([]ListLinkedEmployeesRow{AdminUserID *uuid.UUID; ID uuid.UUID; FullName string; Status string}, error)",
	"ListLinkCandidates":          "(context.Context, ListLinkCandidatesParams{MemberEmail *string; TenantID uuid.UUID}) ([]ListLinkCandidatesRow{ID uuid.UUID; FullName string; Email *string; AdminUserID *uuid.UUID; SameAddress bool}, error)",
	"CountSelfDecisions":          "(context.Context, CountSelfDecisionsParams{TenantID uuid.UUID; AdminUserID uuid.UUID; EmployeeID uuid.UUID}) (int32, error)",
	"CountAwaitingAnotherDecider": "(context.Context, CountAwaitingAnotherDeciderParams{TenantID uuid.UUID; ReaderID uuid.UUID}) (CountAwaitingAnotherDeciderRow{Records int32; Claims int32}, error)",
	"GetLinkRow":                  "(context.Context, GetLinkRowParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLinkRowRow{ID uuid.UUID; FullName string; Email *string; Status string; AdminUserID *uuid.UUID}, error)",
	// M17-07 (2026-12-15): the unarchive's one statement -- an id and a status back, nothing else. DeactivateEmployee
	// takes and returns the last working day (a date); DeleteInviteRequest returns its row count (the unarchive's
	// trail counts it). Harmless by this inventory's test: no []byte, no key, no model type, no definer.
	"UnarchiveEmployee": "(context.Context, UnarchiveEmployeeParams{TenantID uuid.UUID; ID uuid.UUID}) (UnarchiveEmployeeRow{ID uuid.UUID; Status string}, error)",
	// M17-14 (2026-12-20, migrations 00142-00143): the shift plan's write path and its live reads (db/queries/shifts.sql)
	// -- the person's namespaced lock with the facts the write checks, the unit pair, the person x day and unit x
	// week live rows (names, dates, times, writer, stamp), the parent and child log entries and the planned row.
	// Harmless by this inventory's test: uuids, strings, dates, times and a bool -- no []byte, no key, no model type --
	// and none calls a definer.
	"LockPlanPerson":             "(context.Context, LockPlanPersonParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockPlanPersonRow{Status string; LocationID *uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date; Unlocked bool}, error)",
	"GetShiftUnit":               "(context.Context, GetShiftUnitParams{DepartmentID *uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID}) (GetShiftUnitRow{LocationID uuid.UUID; DepartmentLocationID *uuid.UUID}, error)",
	"ListLivePersonShiftsOnDays": "(context.Context, ListLivePersonShiftsOnDaysParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Days []pgtype.Date}) ([]ListLivePersonShiftsOnDaysRow{ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time; LocationName string; DepartmentName *string; LocationExternalRef *string}, error)",
	"ListLiveUnitShiftsInWeek":   "(context.Context, ListLiveUnitShiftsInWeekParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; Monday pgtype.Date; Sunday pgtype.Date}) ([]ListLiveUnitShiftsInWeekRow{ID uuid.UUID; EmployeeID uuid.UUID; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time; CreatedBy *uuid.UUID; CreatedAt time.Time}, error)",
	"InsertReplaceDaysEntry":     "(context.Context, InsertReplaceDaysEntryParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"InsertShiftLogChild":        "(context.Context, InsertShiftLogChildParams{TenantID uuid.UUID; ParentID *uuid.UUID; Kind string; LocationID uuid.UUID; DepartmentID *uuid.UUID; ShiftID *uuid.UUID; CreatedBy uuid.UUID}) (error)",
	// M17-16: the Shifts page's six reads -- the picker's units in the view, the grid's people, their week at every
	// unit, and the log's entries, children and writers.
	"ListShiftUnitsInView":       "(context.Context, ListShiftUnitsInViewParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListShiftUnitsInViewRow{LocationID uuid.UUID; DepartmentID *uuid.UUID; LocationName string; DepartmentName *string}, error)",
	"ListShiftGridPeople":        "(context.Context, ListShiftGridPeopleParams{TenantID uuid.UUID; Ids []uuid.UUID}) ([]ListShiftGridPeopleRow{ID uuid.UUID; FullName string; EmployeeCode *string; LocationID *uuid.UUID; PositionName *string; FixedHours string; StandardHoursPerDay string; HireDate pgtype.Date; TerminationDate pgtype.Date}, error)",
	"ListLivePeopleShiftsInWeek": "(context.Context, ListLivePeopleShiftsInWeekParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; Monday pgtype.Date; Sunday pgtype.Date}) ([]ListLivePeopleShiftsInWeekRow{EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time}, error)",
	"ListShiftLogEntries":        "(context.Context, ListShiftLogEntriesParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; FromAt time.Time; UntilAt time.Time; CreatedBy *uuid.UUID; Kind *string; MaxEntries int32}) ([]ListShiftLogEntriesRow{ID uuid.UUID; Kind string; LocationID uuid.UUID; DepartmentID *uuid.UUID; LocationName string; DepartmentName *string; CreatedBy *uuid.UUID; CreatedByName *string; Source string; CreatedAt time.Time; CreatedCount int32; RemovedCount int32}, error)",
	"ListShiftLogChildren":       "(context.Context, ListShiftLogChildrenParams{TenantID uuid.UUID; ParentIds []uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListShiftLogChildrenRow{ParentID *uuid.UUID; Kind string; EmployeeID uuid.UUID; EmployeeName string; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time}, error)",
	"ListShiftLogWriters":        "(context.Context, ListShiftLogWritersParams{TenantID uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListShiftLogWritersRow{ID uuid.UUID; FullName string}, error)",
	"InsertPlannedShift":         "(context.Context, InsertPlannedShiftParams{TenantID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	// M17-15: copying a week and the unit's templates -- the two parent entries, the target week's held days, the live
	// template (read and FOR SHARE), its slots, the unit's list, the template and slot inserts and the soft deletion.
	// Harmless by this inventory's test: uuids, strings, dates, times and small integers -- no []byte, no key, no model
	// type -- and none calls a definer.
	"InsertCopyWeekEntry":      "(context.Context, InsertCopyWeekEntryParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; SourceMonday pgtype.Date; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"InsertApplyTemplateEntry": "(context.Context, InsertApplyTemplateEntryParams{CreatedBy uuid.UUID; TenantID uuid.UUID; TemplateID uuid.UUID}) (uuid.UUID, error)",
	"ListLiveUnitShiftsOnDays": "(context.Context, ListLiveUnitShiftsOnDaysParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EmployeeIds []uuid.UUID; Days []pgtype.Date}) ([]ListLiveUnitShiftsOnDaysRow{EmployeeID uuid.UUID; WorkDate pgtype.Date}, error)",
	"GetLiveShiftTemplate":     "(context.Context, GetLiveShiftTemplateParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLiveShiftTemplateRow{ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; SourceMonday pgtype.Date}, error)",
	"LockLiveShiftTemplate":    "(context.Context, LockLiveShiftTemplateParams{TenantID uuid.UUID; ID uuid.UUID}) (LockLiveShiftTemplateRow{ID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; SourceMonday pgtype.Date}, error)",
	"ListShiftTemplateSlots":   "(context.Context, ListShiftTemplateSlotsParams{TenantID uuid.UUID; TemplateID uuid.UUID}) ([]ListShiftTemplateSlotsRow{EmployeeID uuid.UUID; DayOffset int16; StartTime pgtype.Time; EndTime pgtype.Time; OffCode *string}, error)",
	"ListLiveShiftTemplates":   "(context.Context, ListLiveShiftTemplatesParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID}) ([]ListLiveShiftTemplatesRow{ID uuid.UUID; Name string; SourceMonday pgtype.Date; WorkedSlots int32; LabelSlots int32}, error)",
	"InsertShiftTemplate":      "(context.Context, InsertShiftTemplateParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; Name string; SourceMonday pgtype.Date; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"InsertShiftTemplateSlot":  "(context.Context, InsertShiftTemplateSlotParams{TenantID uuid.UUID; TemplateID uuid.UUID; EmployeeID uuid.UUID; DayOffset int16; StartTime pgtype.Time; EndTime pgtype.Time; OffCode *string}) (error)",
	"DeleteShiftTemplate":      "(context.Context, DeleteShiftTemplateParams{DeletedBy *uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	// M17-22 (2026-12-21, migration 00144): leave's write path and its live reads (db/queries/leave.sql) -- the
	// person's 'leave:' lock with the facts the write checks, the record by id with its derived state, the person's and
	// the people's live records, the punches a leave day reads, the annual entitlements, the business's type rows and
	// HR settings with the materialiser's two inserts, the record and the step -- and the view's two unfiltered unit
	// reads (employees.sql). Harmless by this inventory's test: uuids, strings, dates, times, small integers and bools --
	// no []byte, no key, no model type -- and none calls a definer.
	"LockLeavePerson":             "(context.Context, LockLeavePersonParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockLeavePersonRow{Status string; LocationID *uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; AdminUserID *uuid.UUID; Unlocked bool}, error)",
	"GetLeaveRecord":              "(context.Context, GetLeaveRecordParams{TenantID uuid.UUID; ID uuid.UUID}) (GetLeaveRecordRow{ID uuid.UUID; EmployeeID uuid.UUID; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; BornStatus string; Origin string; CreatedBy *uuid.UUID; RequesterLink *uuid.UUID; Submitted bool; Approved bool; Rejected bool; Cancelled bool; SubmittedBy *uuid.UUID}, error)",
	"ListLivePersonLeave":         "(context.Context, ListLivePersonLeaveParams{TenantID uuid.UUID; EmployeeID uuid.UUID; ThroughDay pgtype.Date; FromDay pgtype.Date}) ([]ListLivePersonLeaveRow{ID uuid.UUID; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; BornStatus string; Origin string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; Submitted bool; Approved bool}, error)",
	"ListLivePeopleLeave":         "(context.Context, ListLivePeopleLeaveParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; ThroughDay pgtype.Date; FromDay pgtype.Date}) ([]ListLivePeopleLeaveRow{ID uuid.UUID; EmployeeID uuid.UUID; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; BornStatus string; Origin string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; Submitted bool; Approved bool}, error)",
	"ListLeavePunches":            "(context.Context, ListLeavePunchesParams{TenantID uuid.UUID; EmployeeID *uuid.UUID; FromAt time.Time; UntilAt time.Time}) ([]ListLeavePunchesRow{OccurredAt time.Time; BusinessDayStart *time.Time; Countable bool}, error)",
	"ListLiveAnnualEntitlements":  "(context.Context, ListLiveAnnualEntitlementsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListLiveAnnualEntitlementsRow{ID uuid.UUID; Days int16; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	"ListLeaveTypes":              "(context.Context, uuid.UUID) ([]ListLeaveTypesRow{Code string; RequiresApproval bool; Active bool; FullPayDays *int16; HalfPayDays *int16}, error)",
	"GetHRSettings":               "(context.Context, uuid.UUID) (GetHRSettingsRow{LeaveDivisor int16; WeeklyOffCap int16; AnnualDefaultDays int16; BadgeAmberDays int16; HolidayCredit bool}, error)",
	"InsertLeaveTypePreset":       "(context.Context, InsertLeaveTypePresetParams{TenantID uuid.UUID; Code string; RequiresApproval bool; Active bool; FullPayDays *int16; HalfPayDays *int16}) (error)",
	"InsertHRSettingsPreset":      "(context.Context, InsertHRSettingsPresetParams{TenantID uuid.UUID; LeaveDivisor int16; WeeklyOffCap int16; AnnualDefaultDays int16; BadgeAmberDays int16; HolidayCredit bool}) (error)",
	"InsertLeaveRecord":           "(context.Context, InsertLeaveRecordParams{TenantID uuid.UUID; EmployeeID uuid.UUID; TypeCode string; StartDay pgtype.Date; EndDay pgtype.Date; BornStatus string; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"InsertLeaveStep":             "(context.Context, InsertLeaveStepParams{TenantID uuid.UUID; RecordID uuid.UUID; Step string; Reason *string; CreatedBy uuid.UUID}) (error)",
	"ListPersonUnitAssignments":   "(context.Context, ListPersonUnitAssignmentsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListPersonUnitAssignmentsRow{ID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	"ListUnitAssignmentsOfPeople": "(context.Context, ListUnitAssignmentsOfPeopleParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID}) ([]ListUnitAssignmentsOfPeopleRow{ID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	// M17-23 (2026-12-21): the roster label's leave half (db/queries/leave.sql) -- the label's insert and its end under
	// the plan's parent entry, the other unit's names for the 409, and the plan log's two history reads. Harmless by
	// this inventory's test: uuids, strings and dates -- no []byte, no key, no model type -- and none calls a definer.
	"InsertPlanLeave":              "(context.Context, InsertPlanLeaveParams{TenantID uuid.UUID; EmployeeID uuid.UUID; TypeCode string; Day pgtype.Date; LocationID uuid.UUID; DepartmentID *uuid.UUID; PlanEntryID uuid.UUID; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"InsertPlanLeaveCancel":        "(context.Context, InsertPlanLeaveCancelParams{TenantID uuid.UUID; RecordID uuid.UUID; PlanEntryID uuid.UUID; CreatedBy uuid.UUID}) (error)",
	"GetLeaveUnitName":             "(context.Context, GetLeaveUnitNameParams{DepartmentID *uuid.UUID; TenantID uuid.UUID; LocationID uuid.UUID}) (GetLeaveUnitNameRow{LocationName string; DepartmentName *string}, error)",
	"ListPlanLeaveMarkedInEntries": "(context.Context, ListPlanLeaveMarkedInEntriesParams{TenantID uuid.UUID; EntryIds []uuid.UUID}) ([]ListPlanLeaveMarkedInEntriesRow{PlanEntryID *uuid.UUID; EmployeeID uuid.UUID; EmployeeName string; TypeCode string; StartDate pgtype.Date}, error)",
	"ListPlanLeaveEndedInEntries":  "(context.Context, ListPlanLeaveEndedInEntriesParams{TenantID uuid.UUID; EntryIds []uuid.UUID}) ([]ListPlanLeaveEndedInEntriesRow{PlanEntryID *uuid.UUID; EmployeeID uuid.UUID; EmployeeName string; TypeCode string; StartDate pgtype.Date}, error)",
	// M17-17 (2026-12-21): the shift editor's two reads -- the person's employment facts without the leave lock (the
	// day types' gate and badges) and the cover search's three limited fields. Harmless by this inventory's test:
	// uuids and strings -- no []byte, no key, no model type -- and none calls a definer.
	"GetLeavePerson":    "(context.Context, GetLeavePersonParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetLeavePersonRow{Status string; EmploymentType *string}, error)",
	"SearchCoverPeople": "(context.Context, SearchCoverPeopleParams{TenantID uuid.UUID; Exclude []uuid.UUID; Pattern string}) ([]SearchCoverPeopleRow{ID uuid.UUID; FullName string; EmployeeCode *string; DepartmentName *string}, error)",
	// M17-28 (2026-12-22, migration 00160): the dated business day (db/queries/businessday.sql) -- the tap path's one
	// narrowed read, the person's history and day's exceptions, a tier's history, the three appends and the writers'
	// person lock. Harmless by this inventory's test: uuids, strings, dates, times and timestamps -- no []byte, no key,
	// no model type -- and none calls a definer.
	"ListBusinessDayRows":               "(context.Context, ListBusinessDayRowsParams{TenantID uuid.UUID; EmployeeID uuid.UUID; ThroughDay pgtype.Date; FromDay pgtype.Date}) ([]ListBusinessDayRowsRow{Kind string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; CreatedAt time.Time; ID uuid.UUID}, error)",
	"ListBusinessDayRowsOfPeople":       "(context.Context, ListBusinessDayRowsOfPeopleParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; ThroughDay pgtype.Date; FromDay pgtype.Date}) ([]ListBusinessDayRowsOfPeopleRow{Kind string; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; CreatedAt time.Time; ID uuid.UUID}, error)",
	"ListDayCutoffWorldRows":            "(context.Context, ListDayCutoffWorldRowsParams{TenantID uuid.UUID; AsOf pgtype.Date; EmployeeID *uuid.UUID}) ([]ListDayCutoffWorldRowsRow{Kind string; EmployeeID *uuid.UUID; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; CreatedAt time.Time; ID uuid.UUID}, error)",
	"ListEmployeeDayCutoffHistory":      "(context.Context, ListEmployeeDayCutoffHistoryParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) ([]ListEmployeeDayCutoffHistoryRow{ID uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; Source string; CreatedBy *uuid.UUID; CreatedAt time.Time}, error)",
	"ListEmployeeDayCutoffExceptionsOn": "(context.Context, ListEmployeeDayCutoffExceptionsOnParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Day pgtype.Date}) ([]ListEmployeeDayCutoffExceptionsOnRow{ID uuid.UUID; Day pgtype.Date; DayCutoff pgtype.Time; CreatedBy uuid.UUID; CreatedAt time.Time}, error)",
	"ListDayCutoffTierHistory":          "(context.Context, ListDayCutoffTierHistoryParams{TenantID uuid.UUID; Level string; LocationID *uuid.UUID; DepartmentID *uuid.UUID}) ([]ListDayCutoffTierHistoryRow{ID uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; Source string; CreatedBy *uuid.UUID; CreatedAt time.Time}, error)",
	"InsertEmployeeDayCutoffHistory":    "(context.Context, InsertEmployeeDayCutoffHistoryParams{TenantID uuid.UUID; EmployeeID uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; CreatedBy *uuid.UUID}) (InsertEmployeeDayCutoffHistoryRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertEmployeeDayCutoffException":  "(context.Context, InsertEmployeeDayCutoffExceptionParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Day pgtype.Date; DayCutoff pgtype.Time; CreatedBy uuid.UUID}) (InsertEmployeeDayCutoffExceptionRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertDayCutoffTierHistory":        "(context.Context, InsertDayCutoffTierHistoryParams{TenantID uuid.UUID; Level string; LocationID *uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; DayCutoff pgtype.Time; CreatedBy *uuid.UUID}) (InsertDayCutoffTierHistoryRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"LockEmployeeForDayCutoff":          "(context.Context, LockEmployeeForDayCutoffParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockEmployeeForDayCutoffRow{ID uuid.UUID; Status string}, error)",
	// M17-25 (2026-12-21): the leave screens (db/queries/leave.sql) -- the card's person facts (no lock) and annual
	// list, head office's pending block, an allowance row's insert and its soft deletion (deleted_by alone). Harmless
	// by this inventory's test: uuids, strings, dates, times, small integers and bools -- no []byte, no key, no model
	// type -- and none calls a definer.
	"GetLeaveCardPerson":      "(context.Context, GetLeaveCardPersonParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetLeaveCardPersonRow{Status string; LocationID *uuid.UUID; EmploymentType *string}, error)",
	"ListPersonAnnualHistory": "(context.Context, ListPersonAnnualHistoryParams{TenantID uuid.UUID; EmployeeID uuid.UUID; FromDay pgtype.Date; ThroughDay pgtype.Date}) ([]ListPersonAnnualHistoryRow{ID uuid.UUID; StartDate pgtype.Date; EndDate pgtype.Date; BornStatus string; Origin string; Submitted bool; Approved bool; Rejected bool; Cancelled bool}, error)",
	"ListPendingLeave":        "(context.Context, uuid.UUID) ([]ListPendingLeaveRow{ID uuid.UUID; EmployeeID uuid.UUID; EmployeeName string; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; Origin string; WriterName *string; WaitingSince time.Time}, error)",
	"InsertAnnualEntitlement": "(context.Context, InsertAnnualEntitlementParams{TenantID uuid.UUID; EmployeeID uuid.UUID; Days int16; EffectiveFrom pgtype.Date; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"DeleteAnnualEntitlement": "(context.Context, DeleteAnnualEntitlementParams{DeletedBy *uuid.UUID; TenantID uuid.UUID; EmployeeID uuid.UUID; ID uuid.UUID}) (uuid.UUID, error)",
	// M17-24 (2026-12-21): head office's HR settings screen (db/queries/hrsettings.sql) -- the public holidays' list,
	// insert, seed, lock, edit and soft removal, the type row's and the settings row's lock and update, and the pending
	// count by type. Harmless by this inventory's test: uuids, strings, dates, small integers and bools -- no []byte, no
	// key, no model type -- and none calls a definer.
	"CountPendingLeaveByType": "(context.Context, uuid.UUID) ([]CountPendingLeaveByTypeRow{TypeCode string; Pending int32}, error)",
	"InsertPublicHoliday":     "(context.Context, InsertPublicHolidayParams{TenantID uuid.UUID; HolidayDate pgtype.Date; Name string; Kind string; Paid bool; CreatedBy uuid.UUID}) (uuid.UUID, error)",
	"ListPublicHolidays":      "(context.Context, ListPublicHolidaysParams{TenantID uuid.UUID; FromDay pgtype.Date; ThroughDay pgtype.Date}) ([]ListPublicHolidaysRow{ID uuid.UUID; HolidayDate pgtype.Date; Name string; Kind string; Paid bool}, error)",
	"LockHRSettings":          "(context.Context, uuid.UUID) (LockHRSettingsRow{LeaveDivisor int16; WeeklyOffCap int16; AnnualDefaultDays int16; BadgeAmberDays int16; HolidayCredit bool}, error)",
	"LockLeaveType":           "(context.Context, LockLeaveTypeParams{TenantID uuid.UUID; Code string}) (LockLeaveTypeRow{RequiresApproval bool; Active bool; FullPayDays *int16; HalfPayDays *int16}, error)",
	"LockPublicHoliday":       "(context.Context, LockPublicHolidayParams{TenantID uuid.UUID; ID uuid.UUID}) (LockPublicHolidayRow{HolidayDate pgtype.Date; Name string; Kind string; Paid bool}, error)",
	"RemovePublicHoliday":     "(context.Context, RemovePublicHolidayParams{DeletedBy *uuid.UUID; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"SeedPublicHoliday":       "(context.Context, SeedPublicHolidayParams{TenantID uuid.UUID; HolidayDate pgtype.Date; Name string; Kind string; Paid bool; CreatedBy uuid.UUID}) (int64, error)",
	"UpdateHRSettings":        "(context.Context, UpdateHRSettingsParams{LeaveDivisor int16; WeeklyOffCap int16; AnnualDefaultDays int16; BadgeAmberDays int16; HolidayCredit bool; TenantID uuid.UUID}) (int64, error)",
	"UpdateLeaveType":         "(context.Context, UpdateLeaveTypeParams{RequiresApproval bool; Active bool; FullPayDays *int16; HalfPayDays *int16; TenantID uuid.UUID; Code string}) (int64, error)",
	"UpdatePublicHoliday":     "(context.Context, UpdatePublicHolidayParams{Name string; Kind string; Paid bool; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	// M17-29 (2026-12-22, migration 00147): a record's void (db/queries/voids.sql) -- the record's 'punch-decision:'
	// key, the void's target read, its insert, the anchor's void read and the docket's void lines. Harmless by this
	// inventory's test: uuids, strings, times and bools -- no []byte, no key, no model type -- and none calls a
	// definer. (ReadReviewTarget gained Voided, a bool, the same day.)
	"LockPunchDecision":     "(context.Context, LockPunchDecisionParams{TenantID uuid.UUID; TransactionID uuid.UUID}) (error)",
	"ReadVoidTarget":        "(context.Context, ReadVoidTargetParams{TenantID uuid.UUID; ID uuid.UUID}) (ReadVoidTargetRow{EmployeeID *uuid.UUID; LocationID *uuid.UUID; BusinessDayStart *time.Time; OccurredAt time.Time; Type *string; Channel string; Verdict string; Practice bool; EnteredBy *uuid.UUID; PeerVenue bool; Voided bool; Reviewed bool}, error)",
	"InsertTransactionVoid": "(context.Context, InsertTransactionVoidParams{TenantID uuid.UUID; TransactionID uuid.UUID; Reason string; VoidedBy uuid.UUID}) (InsertTransactionVoidRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"IsTransactionVoided":   "(context.Context, IsTransactionVoidedParams{TenantID uuid.UUID; TransactionID uuid.UUID}) (bool, error)",
	"ListTransactionVoids":  "(context.Context, ListTransactionVoidsParams{TenantID uuid.UUID; TransactionIds []uuid.UUID}) ([]ListTransactionVoidsRow{TransactionID uuid.UUID; Reason string; CreatedAt time.Time; VoidedBy uuid.UUID; VoidedByName string}, error)",
	// M17-31 (2026-12-22, migrations 00161 and 00162): the week lock (db/queries/worklock.sql) -- Hold's bound, its one
	// statement (the shared unit keys and the declaration) and its restore, the locker's exclusive key, the unit-weeks'
	// states, the event and its two snapshot appends, the snapshot's people, the unit week's raw rows and employment
	// windows, the pre-lock list's claims and the business-day check's locked weeks. Harmless by this inventory's
	// test: uuids, strings, dates, times, ints and bools -- no []byte, no key, no model type -- and none calls a definer.
	// M17-38/M17-39 (2026-12-24, migrations 00163 and 00164): the snapshot person's Phase E figures on its append and
	// its read (ints and a bool, NULL-able), and the overtime reader's locked weeks (ListLockedHomeWeeks) -- the same
	// harmless kinds, no definer.
	// M17-47q (2026-12-25): the queues' "Week locked" badge -- the page's records' candidate locked unit-weeks
	// (ListLockedRecordsOfPage: uuids, a time and dates), and the claim queue's rows now name their anchor's id
	// (ListPendingPunchClaims' AnchorTransactionID, a uuid) so the badge reads the anchor's week. The same harmless
	// kinds, no definer.
	"BoundLockTimeout":            "(context.Context) (BoundLockTimeoutRow{Previous string; Bounded string}, error)",
	"CountPendingClaimsOnRecords": "(context.Context, CountPendingClaimsOnRecordsParams{TenantID uuid.UUID; Ids []uuid.UUID}) (int64, error)",
	"HoldUnitWeeks":               "(context.Context, HoldUnitWeeksParams{Declaration string; TenantID uuid.UUID; Units []string}) (HoldUnitWeeksRow{Held int64; Declared string}, error)",
	"InsertWorkWeekLock":          "(context.Context, InsertWorkWeekLockParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WeekStart pgtype.Date; Action string; ActorID *uuid.UUID}) (InsertWorkWeekLockRow{ID uuid.UUID; CreatedAt time.Time}, error)",
	"InsertWorkWeekLockDay":       "(context.Context, InsertWorkWeekLockDayParams{TenantID uuid.UUID; LockID uuid.UUID; EmployeeID uuid.UUID; WorkDate pgtype.Date; UnitMinutes int64; ElsewhereMinutes int64}) (error)",
	"InsertWorkWeekLockPerson":    "(context.Context, InsertWorkWeekLockPersonParams{TenantID uuid.UUID; LockID uuid.UUID; EmployeeID uuid.UUID; TotalMinutes int64; RowsSeen int32; Home bool; FiguresVersion *int16; WorkedMinutes *int64; Unbucketed *int32; CreditDays *int16; OwedMinutes *int64; OvertimeApplies *bool; PlannedMinutes *int64}) (error)",
	"ListLockedHomeWeeks":         "(context.Context, ListLockedHomeWeeksParams{TenantID uuid.UUID; FromWeek pgtype.Date; ThroughWeek pgtype.Date; EmployeeIds []uuid.UUID}) ([]ListLockedHomeWeeksRow{EmployeeID uuid.UUID; WeekStart pgtype.Date; FiguresVersion *int16; WorkedMinutes *int64; Unbucketed *int32; CreditDays *int16; OwedMinutes *int64; OvertimeApplies *bool}, error)",
	"ListLockedRecordsOfPage":     "(context.Context, ListLockedRecordsOfPageParams{TenantID uuid.UUID; TransactionIds []uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListLockedRecordsOfPageRow{TransactionID uuid.UUID; EmployeeID *uuid.UUID; OccurredAt time.Time; WeekStart pgtype.Date}, error)",
	"ListLockedUnitWeeksFrom":     "(context.Context, ListLockedUnitWeeksFromParams{TenantID uuid.UUID; FromWeek pgtype.Date}) ([]ListLockedUnitWeeksFromRow{LocationID uuid.UUID; DepartmentID *uuid.UUID; WeekStart pgtype.Date; Action string}, error)",
	"ListPeopleEmployment":        "(context.Context, ListPeopleEmploymentParams{TenantID uuid.UUID; Ids []uuid.UUID}) ([]ListPeopleEmploymentRow{ID uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date}, error)",
	"ListUnitWeekRawPunches":      "(context.Context, ListUnitWeekRawPunchesParams{TenantID uuid.UUID; FromAt time.Time; ThroughAt time.Time; HomeIds []uuid.UUID; LocationID *uuid.UUID}) ([]ListUnitWeekRawPunchesRow{ID uuid.UUID; EmployeeID *uuid.UUID; VenueID *uuid.UUID; OccurredAt time.Time; Type *string; Verdict string; Reviewed bool}, error)",
	"ListUnitWeekStates":          "(context.Context, ListUnitWeekStatesParams{Units []string; Weeks []pgtype.Date; Onward []bool; TenantID uuid.UUID}) ([]ListUnitWeekStatesRow{LocationID uuid.UUID; DepartmentID *uuid.UUID; WeekStart pgtype.Date; Action string}, error)",
	"ListWeekLockPeople":          "(context.Context, ListWeekLockPeopleParams{TenantID uuid.UUID; LockID uuid.UUID}) ([]ListWeekLockPeopleRow{EmployeeID uuid.UUID; TotalMinutes int64; RowsSeen int32; Home bool; FiguresVersion *int16; WorkedMinutes *int64; Unbucketed *int32; CreditDays *int16; OwedMinutes *int64; OvertimeApplies *bool; PlannedMinutes *int64}, error)",
	"LockUnitForLocking":          "(context.Context, LockUnitForLockingParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID}) (error)",
	"ReadPersonWeekLockedForTap":  "(context.Context, ReadPersonWeekLockedForTapParams{TenantID uuid.UUID; At time.Time; EmployeeID uuid.UUID}) ([]ReadPersonWeekLockedForTapRow{WeekStart pgtype.Date; Homed bool; Locked bool}, error)",
	"ReadUnitPair":                "(context.Context, ReadUnitPairParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID}) (bool, error)",
	"ReadUnitWeekEvent":           "(context.Context, ReadUnitWeekEventParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WeekStart pgtype.Date}) (ReadUnitWeekEventRow{ID uuid.UUID; Action string; ActorID *uuid.UUID; CreatedAt time.Time; Source string}, error)",
	"RestoreLockTimeout":          "(context.Context, string) (error)",
	// M17-32 (2026-12-22): the parity path's reads (db/queries/parity.sql) -- the countable set (ListWorkedShiftEvents'
	// columns plus the record id and direction source) and the /v1 page's people (M17-34 B2 removed the day cutoff read). Harmless by
	// this inventory's test: uuids, strings, times, bools and wall-clock times; none calls a definer.
	"ListCountablePunches": "(context.Context, ListCountablePunchesParams{TenantID uuid.UUID; FromAt time.Time; UntilAt time.Time; EmployeeIds []uuid.UUID; ScopeAll bool; ScopeLocations []uuid.UUID; RowLimit int32}) ([]ListCountablePunchesRow{EmployeeID *uuid.UUID; OccurredAt time.Time; Type *string; Verdict string; Channel string; LocationID *uuid.UUID; SiteLocationID *uuid.UUID; CreatedAt time.Time; BusinessDayStart *time.Time; ShiftSource *string; ShiftStart pgtype.Time; ShiftEnd pgtype.Time; ShiftOvernight *bool; ShiftTimezone *string; ReviewOutcome *string; EmployeeName *string; LocationName *string; LocationShiftStart pgtype.Time; LocationShiftEnd pgtype.Time; LocationOvernight *bool; DepartmentShiftStart pgtype.Time; DepartmentShiftEnd pgtype.Time; DepartmentOvernight *bool; ID uuid.UUID; DirectionSource *string}, error)",
	"ListCountablePeople":  "(context.Context, ListCountablePeopleParams{TenantID uuid.UUID; FromAt time.Time; ToAt time.Time; AfterEmployee *uuid.UUID; PageSize int32}) ([]uuid.UUID, error)",
	// M17-34 (2026-12-22): the Work Hours grid's two reads (db/queries/workhours.sql) -- a lock's snapshot of days and the
	// name of the login that locked the week. Harmless by this inventory's test: uuids, dates, ints and a string; none
	// calls a definer.
	"ListWeekLockDays":       "(context.Context, ListWeekLockDaysParams{TenantID uuid.UUID; LockID uuid.UUID}) ([]ListWeekLockDaysRow{EmployeeID uuid.UUID; WorkDate pgtype.Date; UnitMinutes int64; ElsewhereMinutes int64}, error)",
	"ReadWorkHoursLockActor": "(context.Context, ReadWorkHoursLockActorParams{TenantID uuid.UUID; ID uuid.UUID}) (string, error)",
	// M17-35 (2026-12-22): the day modal's rejected leave lines (db/queries/leave.sql) -- a person's rejected records
	// over a range of days with the rejection's reason, writer and moment, over the caller's own business's rows (the
	// record view filters in Go, leave.RejectedLeave). Harmless: uuids, dates, strings and a time; no definer.
	"ListPersonRejectedLeave": "(context.Context, ListPersonRejectedLeaveParams{TenantID uuid.UUID; EmployeeID uuid.UUID; ThroughDay pgtype.Date; FromDay pgtype.Date}) ([]ListPersonRejectedLeaveRow{ID uuid.UUID; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; CreatedBy *uuid.UUID; SubmittedBy *uuid.UUID; RejectionReason *string; RejectedBy uuid.UUID; RejectedAt time.Time}, error)",
	// M17-38 (2026-12-23): the overtime reader's two reads (db/queries/overtime.sql) -- the people's contract and
	// employment fields, and their dated pay periods, over the caller's own business's rows. Harmless by this
	// inventory's test: uuids, strings, dates and a time; none calls a definer.
	"ListOvertimePayPeriods": "(context.Context, ListOvertimePayPeriodsParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID}) ([]ListOvertimePayPeriodsRow{ID uuid.UUID; EmployeeID uuid.UUID; PayType string; StartDate pgtype.Date; EndDate pgtype.Date; CreatedAt time.Time}, error)",
	"ListOvertimePeople":     "(context.Context, ListOvertimePeopleParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID}) ([]ListOvertimePeopleRow{ID uuid.UUID; EmploymentType *string; FixedHours string; StandardHoursPerDay string; HireDate pgtype.Date; TerminationDate pgtype.Date}, error)",
	// M17-40 (2026-12-23): the Overtime page's rows (db/queries/overtimepage.sql) -- the people of a view in the month's
	// payroll (the person cell, the employment window and the profile venue the card link asks) and their unit rows in force
	// by the month's last day, and the venues of the rows' worked records in the month's span (choice 10). Harmless by this
	// inventory's test: uuids, strings, dates, times and a bool; none calls a definer.
	"ListOvertimeRowPeople": "(context.Context, ListOvertimeRowPeopleParams{TenantID uuid.UUID; AsOf pgtype.Date; ScopeAll bool; ScopeLocations []uuid.UUID}) ([]ListOvertimeRowPeopleRow{ID uuid.UUID; FullName string; EmployeeCode *string; Status string; HireDate pgtype.Date; TerminationDate pgtype.Date; LocationID *uuid.UUID}, error)",
	"ListOvertimeRowVenues": "(context.Context, ListOvertimeRowVenuesParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; FromAt time.Time; UntilAt time.Time; WithPartners bool}) ([]ListOvertimeRowVenuesRow{EmployeeID uuid.UUID; LocationID *uuid.UUID; SiteLocationID *uuid.UUID}, error)",
	"ListOvertimeRowUnits":  "(context.Context, ListOvertimeRowUnitsParams{TenantID uuid.UUID; EmployeeIds []uuid.UUID; AsOf pgtype.Date}) ([]ListOvertimeRowUnitsRow{ID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; EffectiveFrom pgtype.Date; CreatedAt time.Time}, error)",
	// M16-63 (2026-12-24, Q13's preparation): the retention dry run (db/queries/retention.sql) -- the transaction's
	// read-only mark and one business's five counts. Harmless by this inventory's test: counts alone; none calls a
	// definer.
	"CountRetentionReach":   "(context.Context, CountRetentionReachParams{TenantID uuid.UUID; Now time.Time; AfterDays int32}) (CountRetentionReachRow{LeftPeople int64; UndatedArchived int64; PersonalRows int64; LeaveRecords int64; LeaveSteps int64}, error)",
	"MarkRetentionReadOnly": "(context.Context) (error)",
	// M17-53 (2026-12-24, the manual records' read): db/queries/manualrecords.sql -- one page of the caller's own
	// business's manual records with their review outcome, void and claim facts. Harmless by this inventory's test:
	// uuids, strings, times and bools; it calls no definer.
	"ListManualRecordsPage": "(context.Context, ListManualRecordsPageParams{TenantID uuid.UUID; FromTime time.Time; ToTime time.Time; AfterTime time.Time; AfterID uuid.UUID; OpenedFrom time.Time; OwnOnly bool; PageSize int32}) ([]ListManualRecordsPageRow{ID uuid.UUID; EmployeeID *uuid.UUID; EmployeeExternalRef *string; EmployeeCode *string; LocationID *uuid.UUID; LocationExternalRef *string; LocationName *string; SiteTenantID *uuid.UUID; SiteLocationID *uuid.UUID; Type *string; OccurredAt time.Time; CreatedAt time.Time; Verdict string; ReviewOutcome *string; Voided bool; FromClaim bool}, error)",
	// M17-44 (2026-12-25, the shift plan's read): db/queries/apishifts.sql -- one page of the caller's own business's
	// live planned slices, the whole business's (location NULL) or one venue's -- one statement, the venue its only
	// optional predicate (Kabul 14). Harmless by this inventory's test: uuids, strings, dates and times; it calls no
	// definer.
	"ListAPIShiftsPage": "(context.Context, ListAPIShiftsPageParams{TenantID uuid.UUID; LocationID *uuid.UUID; FromDate pgtype.Date; ToDate pgtype.Date; AfterDate pgtype.Date; AfterStart pgtype.Time; AfterID uuid.UUID; PageSize int32}) ([]ListAPIShiftsPageRow{ID uuid.UUID; EmployeeID uuid.UUID; EmployeeExternalRef *string; EmployeeCode *string; LocationID uuid.UUID; LocationExternalRef *string; LocationName string; DepartmentID *uuid.UUID; DepartmentName *string; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time}, error)",
	// M17-44b (2026-12-26, the connected system's plan write): db/queries/apishifts.sql -- the panel's replace-day
	// statements with no writer (00178: the /v1 runner's marker makes the rows 'api'), and tenants.sql's FOR SHARE read of
	// the business's own RMS mark. Harmless by this inventory's test: uuids, strings, dates, times and a bool; none calls
	// a definer.
	"InsertAPIReplaceDaysEntry": "(context.Context, InsertAPIReplaceDaysEntryParams{TenantID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID}) (uuid.UUID, error)",
	"InsertAPIShiftLogChild":    "(context.Context, InsertAPIShiftLogChildParams{TenantID uuid.UUID; ParentID *uuid.UUID; Kind string; LocationID uuid.UUID; DepartmentID *uuid.UUID; ShiftID *uuid.UUID}) (error)",
	"InsertAPIPlannedShift":     "(context.Context, InsertAPIPlannedShiftParams{TenantID uuid.UUID; EmployeeID uuid.UUID; LocationID uuid.UUID; DepartmentID *uuid.UUID; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time}) (uuid.UUID, error)",
	"LockTenantRMSConnected":    "(context.Context, uuid.UUID) (bool, error)",
	// M17-44b (2026-12-26, the plan write's answer and its replay): db/queries/apishifts.sql -- the 'created' children of
	// one of the caller's own business's API plan entries, in ListAPIShiftsPage's columns and order (a write's history,
	// replaced rows included). Harmless by this inventory's test: uuids, strings, dates and times; it calls no definer.
	"ListAPIShiftsOfEntry": "(context.Context, ListAPIShiftsOfEntryParams{TenantID uuid.UUID; EntryID uuid.UUID}) ([]ListAPIShiftsOfEntryRow{ID uuid.UUID; EmployeeID uuid.UUID; EmployeeExternalRef *string; EmployeeCode *string; LocationID uuid.UUID; LocationExternalRef *string; LocationName string; DepartmentID *uuid.UUID; DepartmentName *string; WorkDate pgtype.Date; StartTime pgtype.Time; EndTime pgtype.Time}, error)",
	// M17-45 (2026-12-25, /v1's approved leave): db/queries/leave.sql -- one page of the caller's own business's leave
	// records that reached approval, with the class the statement's CASE computes (never type_code) and the
	// cancellation's instant. Harmless by this inventory's test: uuids, strings, dates and a time; Class is the
	// CASE's text cast to text, '' for a code outside the mapping (internal/domain/leave's apiClassOf refuses anything
	// but the three). It calls no definer.
	"ListApprovedLeaveForAPI": "(context.Context, ListApprovedLeaveForAPIParams{TenantID uuid.UUID; FloorDay pgtype.Date; ToDay pgtype.Date; FromDay pgtype.Date; AfterDay pgtype.Date; AfterID uuid.UUID; PageSize int32}) ([]ListApprovedLeaveForAPIRow{ID uuid.UUID; EmployeeID uuid.UUID; EmployeeExternalRef *string; EmployeeCode *string; StartDate pgtype.Date; EndDate pgtype.Date; Class string; CancelledAt *time.Time}, error)",
	// M17-56 (2026-12-26, migration 00180): the employee's own leave request (db/queries/leave.sql) -- the person's
	// 'leave:' row under FOR SHARE with the facts the request checks and the link it freezes, the request's INSERT
	// (origin 'employee', born pending, no writer) and the person's own requests with their step flags. 00180 also
	// loosened three rows above: GetLeaveRecord's and ListPersonRejectedLeave's CreatedBy are *uuid.UUID (a request
	// names no writer) and GetLeaveRecord adds RequesterLink; ListPendingLeave's WriterName is *string (the LEFT JOIN).
	// Harmless by this inventory's test: uuids, strings, dates, a time and bools; none calls a definer.
	"LockLeaveRequester":   "(context.Context, LockLeaveRequesterParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (LockLeaveRequesterRow{Status string; LocationID *uuid.UUID; HireDate pgtype.Date; TerminationDate pgtype.Date; EmploymentType *string; AdminUserID *uuid.UUID; Unlocked bool}, error)",
	"InsertLeaveRequest":   "(context.Context, InsertLeaveRequestParams{TenantID uuid.UUID; EmployeeID uuid.UUID; TypeCode string; StartDay pgtype.Date; EndDay pgtype.Date; RequesterLink *uuid.UUID}) (uuid.UUID, error)",
	"ListOwnLeaveRequests": "(context.Context, ListOwnLeaveRequestsParams{TenantID uuid.UUID; EmployeeID uuid.UUID; FromDay pgtype.Date}) ([]ListOwnLeaveRequestsRow{ID uuid.UUID; TypeCode string; StartDate pgtype.Date; EndDate pgtype.Date; CreatedAt time.Time; Approved bool; Rejected bool; Cancelled bool}, error)",
	// Q13 S6 (2026-12-26, migration 00181): the owner's anonymisation of one archived person (db/queries/anonymise.sql)
	// -- the person's row under FOR NO KEY UPDATE with the typed name compared in the statement, the employee row's
	// identifiers replaced, and the personal row cleared; GetEmployeeCardInView above gains the marker. No statement
	// hands a personal value back: the rows are a status and booleans. Harmless by this inventory's test; none calls a
	// definer.
	"LockEmployeeForAnonymise":         "(context.Context, LockEmployeeForAnonymiseParams{ConfirmName string; TenantID uuid.UUID; ID uuid.UUID}) (LockEmployeeForAnonymiseRow{Status string; Anonymised bool; NameMatches bool}, error)",
	"AnonymiseEmployee":                "(context.Context, AnonymiseEmployeeParams{Placeholder string; TenantID uuid.UUID; ID uuid.UUID}) (AnonymiseEmployeeRow{FullNameChanged bool; FirstNameChanged bool; LastNameChanged bool; EmailChanged bool; EmployeeCodeChanged bool; RoleChanged bool; ExternalRefChanged bool; AdminUserIDChanged bool}, error)",
	"AnonymiseEmployeePersonalDetails": "(context.Context, AnonymiseEmployeePersonalDetailsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (AnonymiseEmployeePersonalDetailsRow{NicknameChanged bool; GenderChanged bool; BirthDateChanged bool; NationalityChanged bool; IDCardNumberChanged bool; PassportNumberChanged bool; AddressChanged bool; PhonePrimaryChanged bool; PhoneSecondaryChanged bool; GreetingLanguageChanged bool; GreetingsEnabledChanged bool}, error)",
	// Q13 S6, security and lens round (2026-12-26): whether the business ever had a connected system -- api_keys,
	// oauth_grants, webhook_endpoints (any row, revoked or not) and tenants.rms_connected_at, by the caller's own
	// tenant; a bool. The card writers' locks above (and GetPanelEmployeeForAction, the email and reference locks)
	// gain the marker as a bool. Harmless by this inventory's test; none calls a definer.
	"GetTenantEverConnected": "(context.Context, uuid.UUID) (bool, error)",
	// Q13 S6, the security delta (MEDIUM-1, MEDIUM-2): the person's own two facts behind the page's conditional
	// sentences -- a record at a partner's site, a feed event carrying their reference or code; two bools, the
	// caller's own tenant. Harmless by this inventory's test; it calls no definer.
	"GetPersonAnonymiseCosts": "(context.Context, GetPersonAnonymiseCostsParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (GetPersonAnonymiseCostsRow{AtPartnerSites bool; InFeed bool}, error)",
	// Q13 S6b (batch 24's third eye): every app password link of the person is deleted in the anonymisation's own
	// transaction -- each row keeps the address it went to. The caller's own tenant; it calls no definer.
	"DeleteStaffPasswordLinksForAnonymise": "(context.Context, DeleteStaffPasswordLinksForAnonymiseParams{TenantID uuid.UUID; EmployeeID uuid.UUID}) (int64, error)",
	// Q13 S7 (2026-12-27): the owner's retention action -- the page's counts and two cost facts over the people past
	// the cutoff (numbers and bools, never a person), and one batch of their ids locked in id order. The caller's own
	// tenant; none calls a definer.
	"CountRetentionEligible": "(context.Context, CountRetentionEligibleParams{TenantID uuid.UUID; Cutoff pgtype.Date}) (CountRetentionEligibleRow{Eligible int64; Undated int64; Linked int64; AtPartnerSites bool; InFeed bool}, error)",
	"LockRetentionBatch":     "(context.Context, LockRetentionBatchParams{TenantID uuid.UUID; Cutoff pgtype.Date; IncludeLinked bool; BatchSize int32}) ([]uuid.UUID, error)",
	// Q13-S5 (M16-61, the business eraser): businesserase.sql's eleven -- the requester's id, the membership rows still
	// to erase (by id, at most the cap + 1), the membership name (exact: only the row identity_erase_member erased), the
	// employee list (id and status), the employee row's identifiers, the live panel reset links, every open approval
	// request withdrawn, the live grants' ids, the webhook switch, the readback (counts only) and completed_at. Each over the caller's own business's rows, none hands back a personal value; none calls a
	// definer (the two identity functions are the eraser's own Go, businesserase.go).
	"GetErasureRequester":                  "(context.Context, GetErasureRequesterParams{TenantID uuid.UUID; RequestID uuid.UUID}) (uuid.UUID, error)",
	"ListAdminUsersToErase":                "(context.Context, ListAdminUsersToEraseParams{TenantID uuid.UUID; Placeholder string; RowLimit int32}) ([]uuid.UUID, error)",
	"RenameErasedAdminUser":                "(context.Context, RenameErasedAdminUserParams{Placeholder string; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"ListEmployeesToErase":                 "(context.Context, uuid.UUID) ([]ListEmployeesToEraseRow{ID uuid.UUID; Status string}, error)",
	"EraseEmployeeIdentifiers":             "(context.Context, EraseEmployeeIdentifiersParams{Placeholder string; TenantID uuid.UUID; ID uuid.UUID}) (int64, error)",
	"CancelLivePasswordResetsForErasure":   "(context.Context, uuid.UUID) (int64, error)",
	"WithdrawActivationRequestsForErasure": "(context.Context, uuid.UUID) (int64, error)",
	"ListLiveOAuthGrantsForErasure":        "(context.Context, uuid.UUID) ([]uuid.UUID, error)",
	"CloseWebhookEndpointsForErasure":      "(context.Context, uuid.UUID) (int64, error)",
	"ReadErasureLeftovers":                 "(context.Context, ReadErasureLeftoversParams{TenantID uuid.UUID; Placeholder string}) (ReadErasureLeftoversRow{AdminUsers int64; AdminSessions int64; PasswordResets int64; Employees int64; PersonalDetails int64; StaffPasswords int64; StaffPasswordLinks int64; StaffSessions int64; AppDevices int64; StaffInvites int64; ActivationRequests int64; InviteRequests int64; ApiKeys int64; OauthGrants int64; WebhookEndpoints int64; StaffPasswordSignin int64}, error)",
	"CompleteBusinessDeletionRequest":      "(context.Context, CompleteBusinessDeletionRequestParams{TenantID uuid.UUID; RequestID uuid.UUID}) (int64, error)",
	// Q13-S5: the eraser's readback of the panel invitations (admininvites.sql): a count.
	"CountAdminInvitesNotErased": "(context.Context, CountAdminInvitesNotErasedParams{TenantID uuid.UUID; Placeholder string}) (int64, error)",
}

// TestStoreSurface_IsTheOneRecorded is the inventory check.
//
// M17-04 (2026-12-14, ADR 0052's M17-04 note) changed 33 signatures and added one method. 29 panel reads take two
// parameters, ScopeAll (bool) and ScopeLocations ([]uuid.UUID) -- the view's own bit and list, read inside the
// statement; CreateEmployee takes an EmploymentType (*string, the add's born type); ReadAdminScope returns the role
// beside the mode; ReadReviewTarget returns the record's venue, whether it is a partner venue and its business-day
// start, and LockActivationRequestForDecision the person's home (the in-write scope checks); and
// ListPersonUnitAssignmentsUpTo is the in-write check's read of a person's dated home units. Harmless by this
// inventory's test: bools, uuids, strings and times -- no []byte, no key, no model type -- and none calls a definer.
// Both arms are load-bearing and both are mutation-checked: SURPLUS catches an added
// or changed method, MISSING catches a deleted one. The floor is EXACT rather than a
// minimum -- a floor with slack cannot notice the thing it exists for, which this
// file said 200 lines away while carrying `< 100` (fifth audit).
func TestStoreSurface_IsTheOneRecorded(t *testing.T) {
	t.Parallel()

	got := storeMethodSignatures(t)
	if len(got) != len(storeSurface) {
		t.Errorf("internal/store declares %d *Queries method(s); the inventory records %d",
			len(got), len(storeSurface))
	}
	for name, want := range storeSurface {
		have, ok := got[name]
		if !ok {
			t.Errorf("%s is in the inventory and NOT in internal/store. If the query was removed, "+
				"remove it here in the same edit; an inventory that describes a tree that no "+
				"longer exists stops being read", name)
			continue
		}
		if have != want {
			t.Errorf("%s\n  is:       %s\n  recorded: %s\nA signature changed. If the new shape "+
				"is harmless, update the inventory in the same edit and say why; if it carries "+
				"the KEK-wrapped key -- as []byte, [][]byte, json.RawMessage, a whole-row dump or "+
				"a model type -- it is a §4.7 breach", name, have, want)
		}
	}
	for name, have := range got {
		if _, ok := storeSurface[name]; !ok {
			t.Errorf("internal/store declares %s, which is NOT in the inventory:\n  %s\nA new "+
				"query has to be recorded, which is the moment to ask what it hands back", name, have)
		}
	}
	if !t.Failed() {
		t.Logf("%d *Queries method signature(s) inventoried and matched", len(got))
	}
}

// TestStoreSurface_NoByteCarryingQueryReadsTags binds the []byte results to their SQL.
//
// 🔴 THE INVENTORY ABOVE CANNOT SEE THIS ONE, AND THE FIFTH AUDIT MEASURED WHY. Its
// probe repointed an EXISTING query at `tags` (`g.aes_key_ref AS document`, JOIN tags)
// while keeping the Go field name -- and a signature pin compares SHAPES, so a query
// that keeps its exact field set while changing WHERE THE BYTES COME FROM is invisible
// to it. (The audit's own version happened to change the field count and does turn the
// inventory red -- measured -- but a careful edit would not.)
//
// So the three []byte-carrying results are bound to a fact about their SQL: none of
// them reads `tags`. That is checked against the generated query CONSTANT, which is
// the statement text sqlc actually shipped, not a copy of it.
//
// ⚠️ THE LIST IS DERIVED, NOT TYPED: the subject is every method whose result carries
// a []byte field, found by walking the artifact. If a fourth appears it is checked
// too, and if it reads `tags` it fails -- nobody has to remember to add it.
//
// ⚠️ COUNTED LIMITS, ALL UNDER-REPORT, AND THE FIRST TWO ARE MEASURED ESCAPES RATHER
// THAN HYPOTHETICALS (sixth audit, 2026-08-24). `tags` is matched as a word against a
// short list of spellings, and BOTH of these read the table directly, kept the field
// set identical, and PASSED:
//
//	(SELECT g2.aes_key_ref FROM "tags" g2 ...) AS document     -- quoted identifier
//	(SELECT aes_key_ref FROM tags, tenants LIMIT 1) AS document -- comma join
//
// (` tags)` and ` public.tags)` are absent from the list too.) Beyond those: a read
// reaching the table through a VIEW, a CTE alias defined elsewhere, or a SECURITY
// DEFINER function would not say `tags` at all. NONE of this is repaired by widening
// the list -- that is the chase five rounds lost. What closes the class is the
// privilege: as of 00022 tappa_app cannot SELECT the column, so a query written any
// of these ways fails at runtime. This gate is kept as a cheap second reading.
func TestStoreSurface_NoByteCarryingQueryReadsTags(t *testing.T) {
	t.Parallel()

	files, fset := parseStore(t)
	structs := map[string]*ast.StructType{}
	consts := map[string]string{}
	type qm struct{ name, result string }
	var methods []qm
	for _, f := range files {
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok {
				for _, sp := range gd.Specs {
					switch v := sp.(type) {
					case *ast.TypeSpec:
						if st, ok := v.Type.(*ast.StructType); ok {
							structs[v.Name.Name] = st
						}
					case *ast.ValueSpec:
						for i, id := range v.Names {
							if i < len(v.Values) {
								if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
									consts[id.Name] = strings.ToLower(lit.Value)
								}
							}
						}
					}
				}
				continue
			}
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || fd.Type.Results == nil {
				continue
			}
			if exprString(fset, fd.Recv.List[0].Type) != "*Queries" || len(fd.Type.Results.List) < 2 {
				continue
			}
			methods = append(methods, qm{fd.Name.Name, exprString(fset, fd.Type.Results.List[0].Type)})
		}
	}

	carriers := 0
	for _, m := range methods {
		st, ok := structs[strings.TrimPrefix(m.result, "[]")]
		if !ok {
			continue
		}
		carries := false
		for _, fl := range st.Fields.List {
			if exprString(fset, fl.Type) == "[]byte" {
				carries = true
			}
		}
		if !carries {
			continue
		}
		carriers++
		// sqlc names the constant after the method, lower-camel.
		key := strings.ToLower(m.name[:1]) + m.name[1:]
		sql, found := consts[key]
		if !found {
			t.Errorf("%s returns a []byte field and its query constant %q was not found; this "+
				"check cannot see what it reads", m.name, key)
			continue
		}
		for _, w := range []string{" tags ", " tags\n", "\ntags ", " tags(", " public.tags "} {
			if strings.Contains(sql, w) {
				t.Errorf("%s returns a []byte AND its statement reads `tags`. The only []byte "+
					"results this artifact may carry are policy documents; a byte column sourced "+
					"from `tags` is the KEK-wrapped key leaving the database (§4.7)", m.name)
				break
			}
		}
	}
	// 🔴 FIVE, MEASURED -- AND THE FIRST DRAFT OF THIS LINE SAID THREE, WHICH IS THE
	// EXACT DEFECT THE FIFTH AUDIT RAISED AS N-A5-8 AND WHICH I THEN REPEATED IN THE
	// SAME FILE WITHIN THE HOUR. Three []byte FIELDS exist; FIVE METHODS return a
	// struct containing one, because `Transaction` is returned by three readers:
	//
	//	GetPolicyVersionDocument  -> GetPolicyVersionDocumentRow.Document
	//	ListPolicySet             -> ListPolicySetRow.Document
	//	GetLastOpenTransaction    \
	//	GetLastTransactionForEmployee > Transaction.PolicyContext
	//	InsertTransaction         /
	//
	// A count in a message is a claim like any other; this one is now the output of the
	// walk above rather than a number I expected.
	//
	// 5 -> 6 (2026-10-03, M10 WL-1), measured by this walk:
	//
	//	GetTenantLogo             -> GetTenantLogoRow.Logo (tenant_branding.logo, ADR 0024 §4)
	//
	// the logo's re-encoded bytes, read by tenant and digest for the two logo routes.
	// Its statement reads tenant_branding; the word check above runs on it like on the
	// other five.
	//
	// 6 -> 7 (2026-10-09, M10 WL-13), measured by this walk:
	//
	//	GetTenantActivationLogo   -> GetTenantActivationLogoRow.Logo (tenant_branding.logo)
	//
	// the same bytes for the activation wizard's logo route, read by tenant AND digest
	// with the business's VIES verdict in the WHERE. Its statement reads tenant_branding
	// joined to tenants; the word check above runs on it like on the other six.
	//
	// 7 -> 8 (2026-10-15, M11 API-9), measured by this walk:
	//
	//	GetWebhookEndpointForSigning -> GetWebhookEndpointForSigningRow.SigningKeySealed
	//
	// the endpoint's signing key, SEALED under TAPPA_WEBHOOK_KEK with the endpoint's id as AAD
	// (ADR 0028 §6) -- CLAUDE.md §4.7's class, and the reason it is counted here. Its statement
	// reads webhook_endpoints by tenant; the word check above runs on it like on the other seven.
	if carriers != 8 {
		t.Errorf("%d method(s) return a []byte-carrying struct; EIGHT did when this was last pinned "+
			"(2026-10-15) -- two policy-document readers, three Transaction readers, the "+
			"two tenant logo readers (the logo routes' and the activation wizard's) and the webhook "+
			"endpoint's sealed-key reader. A ninth is either a new policy document or logo reader, "+
			"or a §4.7 finding", carriers)
	}
	if !t.Failed() {
		// 🔴 THE MESSAGE SAYS WHAT THE CHECK KNOWS, AND THE PREVIOUS ONE DID NOT. It
		// read "none reads `tags`" -- a claim about the SQL. Measured: the word match
		// below misses a QUOTED table name and a COMMA JOIN, both of which read tags
		// directly and both of which passed while this line printed that sentence as
		// evidence. A gate that prints a conclusion it cannot support is worse than a
		// silent one.
		t.Logf("%d []byte-carrying result(s) checked; none says `tags` in the spellings this "+
			"check knows (see its counted limits)", carriers)
	}
}

// storeMethodSignatures renders every *Queries method as "(params) (results)", with
// every result struct EXPANDED to its fields, so a field added to an existing row
// type changes the string even though the Go signature does not.
func storeMethodSignatures(t *testing.T) map[string]string {
	t.Helper()
	files, fset := parseStore(t)
	structs := map[string]*ast.StructType{}
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, sp := range gd.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok {
					if st, ok := ts.Type.(*ast.StructType); ok {
						structs[ts.Name.Name] = st
					}
				}
			}
		}
	}
	expand := func(typ string) string {
		base := strings.TrimPrefix(typ, "[]")
		st, ok := structs[base]
		if !ok {
			return typ
		}
		var fs []string
		for _, fl := range st.Fields.List {
			for _, id := range fl.Names {
				fs = append(fs, id.Name+" "+exprString(fset, fl.Type))
			}
		}
		return typ + "{" + strings.Join(fs, "; ") + "}"
	}

	out := map[string]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
				continue
			}
			if exprString(fset, fd.Recv.List[0].Type) != "*Queries" {
				continue
			}
			var ps, rs []string
			if fd.Type.Params != nil {
				for _, p := range fd.Type.Params.List {
					n := len(p.Names)
					if n == 0 {
						n = 1
					}
					for i := 0; i < n; i++ {
						ps = append(ps, expand(exprString(fset, p.Type)))
					}
				}
			}
			if fd.Type.Results != nil {
				for _, r := range fd.Type.Results.List {
					n := len(r.Names)
					if n == 0 {
						n = 1
					}
					for i := 0; i < n; i++ {
						rs = append(rs, expand(exprString(fset, r.Type)))
					}
				}
			}
			out[fd.Name.Name] = "(" + strings.Join(ps, ", ") + ") (" + strings.Join(rs, ", ") + ")"
		}
	}
	if len(out) == 0 {
		t.Fatalf("no *Queries methods parsed under %s; the scan is reading the wrong package", storeDir)
	}
	return out
}

//
// 🔴 IT PINS THE SHAPE, NOT THE NAME, AND BOTH HALVES ARE LOAD-BEARING. The field
// NAMES catch a column being added or removed; the field TYPES catch a column being
// swapped for one of a different kind. `ToJsonb []byte` is caught by neither name
// nor type in isolation -- it is caught because the SET gained a member.
//
// A row type listed as nil is one that must NOT exist (the query returns a scalar or
// a model type); today every tags query has a bespoke Row.
//
// ⚠️ ADDING A COLUMN TO A RETURNING CLAUSE TURNS THIS RED, ON PURPOSE, EVEN WHEN THE
// COLUMN IS HARMLESS. That is the trade: a one-line update here, against a class of
// silent escape that four audits have now paid for. The message says what to do.
// 🔴 A SECOND GATE STOOD HERE AND IS DELETED AS REDUNDANT (fifth audit, 2026-08-24).
// It pinned the exact field sets of the ten NAMED tags row types. Every one of those field sets is now INSIDE the
// inventory above -- `InsertUnassignedRow{Uid string; CreatedAt time.Time}` is part of
// InsertUnassigned's recorded signature -- and its surplus arm is covered too, because
// a new row type only ever arrives with a new method.
//
// It is removed rather than kept because a check that duplicates its neighbour is how
// the neighbour stops being read; this file argued exactly that when it deleted the
// second anti-vacuity counter in internal/encode. What is lost is a narrower failure
// message, and the inventory's message names the method and prints both strings, which
// is the same information.

// resolverCallSites is the INVENTORY of production Go files that name a
// `resolve_*` SECURITY DEFINER function inside a SQL string.
//
// 🔴 IT EXISTS BECAUSE THE PRIVILEGE WALL HAS A DOOR AND THE DOOR IS SHIPPED. A
// sixth audit walked past migration 00022's REVOKE without naming aes_key_ref at
// all:
//
//	(SELECT to_jsonb(r)::text FROM resolve_tag_by_uid(g.uid) r LIMIT 1) AS status
//
// substituted for `g.status` in GetTagForTenant. Measured as tappa_app: the 44-byte
// envelope came back, the generated row type was BYTE-IDENTICAL, and the inventory,
// the []byte gate, the SQL text wall and redline-check were all green. The CTE form
// -- the shape those gates' own comments name as "would land here" -- passed too.
//
// 🔴 THE WALL'S SHAPE, CORRECTED FOR THE THIRD TIME AND THIS TIME BY COUNTING RATHER
// THAN BY CLAIMING (2026-08-24). Three successive versions said, in turn, that the
// application role "cannot read the key", then that it reads it "through EXACTLY ONE
// named path, and that path is INVENTORIED". The first was false because the tap path
// needs the key. The second was false because THE INVENTORY IS TEXT MATCHING AND IT
// WAS BEATEN TWICE IN ONE SITTING. What is true:
//
//  1. Every DIRECT expression over tags.aes_key_ref is refused, and the structural
//     gain is real. ⚠️ BUT THE CREDIT HAS TO BE SPLIT, AND AN EARLIER VERSION OF
//     THIS ENTRY DID NOT SPLIT IT (audit, 2026-08-24). It said "TEN OF ELEVEN
//     attempted shapes answered `permission denied`" and filed all ten under
//     "PRIVILEGE (migration 00022)". Measured, two of those ten are refused by
//     privileges this migration never touched:
//
//     CREATE VIEW … SELECT aes_key_ref  -> permission denied for SCHEMA public
//     SET ROLE tappa_resolver           -> permission denied to SET ROLE
//     SELECT aes_key_ref FROM tags      -> permission denied for TABLE tags  <- 00022
//
//     🔴 SO 00022's OWN SHARE IS EIGHT: the column itself, to_jsonb, row_to_json,
//     SELECT *, octet_length, a quoted correlated subselect, COPY TO STDOUT, and a
//     pg_temp SECURITY DEFINER of one's own. A ninth and tenth were already refused
//     before it existed, and the eleventh (resolve_tag_by_uid) RETURNS.
//     ⚠️ A LATER AUDIT ADDED THIRTY MORE DIRECT SHAPES -- ONLY tags, g.*, json_agg,
//     INSERT/UPDATE/MERGE … RETURNING, DECLARE CURSOR, LATERAL, md5(key::text),
//     COPY TO PROGRAM, (g).aes_key_ref, ORDER BY, WHERE … IS NOT NULL and more --
//     and every one was refused. The eight is 00022's share of the ORIGINAL eleven,
//     not a ceiling on what it refuses.
//
//  2. The key REMAINS READABLE through resolve_tag_by_uid, and THAT CANNOT BE
//     CLOSED: a tap arrives with no tenant context and must unwrap the envelope to
//     verify a SUN (ADR 0002 md. 7). The eleventh shape is this one.
//
//  3. 🔴 NO MECHANISM IS IN FORCE TODAY -- AND ONE EXISTS, IT WAS SIMPLY NOT TAKEN.
//     An earlier version of this list said "NOTHING MECHANICAL LIMITS THAT PATH TO
//     ONE CALLER", and that is FALSE (measured, 2026-08-24). EXECUTE on the function
//     is an ordinary privilege: inside one BEGIN ... ROLLBACK, creating a role,
//     granting it EXECUTE and revoking tappa_app's makes the call answer
//     `ERROR: permission denied for function resolve_tag_by_uid`. proacl before and
//     after the rollback were identical.
//
//     THE OPTION, NAMED SO IT CAN BE WEIGHED RATHER THAN REDISCOVERED: give the
//     context-free resolution pool its OWN role, holding EXECUTE, and revoke it from
//     tappa_app. COST: a SECOND POOL in internal/db, which touches FAZ B2c-2b's pool
//     design -- so it is an architectural decision and is DEFERRED, not done here.
//     ⚠️ AND A MEASURED WRINKLE FOR WHOEVER TAKES IT: pool.go's roleRefusal fires
//     only on Privileged() = Super || BypassRLS || OwnsScopedTable ||
//     InheritsPrivilege, so a plain NOSUPERUSER/NOBYPASSRLS resolution role would NOT
//     be refused at boot -- the gate would not notice it either way.
//
//     🔴 WHY THE WRONG WORD MATTERED: "cannot be closed" (true -- the tap needs the
//     envelope) and "nothing mechanical exists" (false) were written in one breath,
//     and the second makes an operator stop looking. Those are different sentences
//     and only the first is earned.
//
//     WHAT IS TRUE TODAY: the two arms below catch the PLAIN spelling -- the one a
//     developer would write -- and MEASURABLY DO NOT catch an evasive one. Four
//     escapes, three reproduced end to end:
//
//     (a) U&"\0072esolve_tag_by_uid" -- a Unicode-escaped function name. sqlc
//     accepts it, the generated row type is BYTE-IDENTICAL, BOTH arms pass,
//     and the gate logs "0 definer calls" on a file whose line calls one.
//     ⚠️ This is the SAME TRICK that beat round four's text wall on the COLUMN
//     name (U&"\0061es_key_ref"), which this file lists at the top.
//
//     (b) a SPLIT STRING LITERAL in a new Go file --
//     fmt.Sprintf("... FROM %stag_by_uid($1) r", "resolve_") -- which arm 2's
//     six fixed names cannot see. go build and redline-check both pass.
//
//     (c) a FUTURE definer with a new name (say resolve_venue_by_id) called from a
//     new Go file: arm 2's list is six literal names and arm 1 reads only
//     db/queries. Not reproduced; it needs a migration that does not exist.
//
//     (d) 🔴 ADDING A LINE TO resolverCallSites -- WHICH NEEDS NO EVASION AT ALL, and
//     which the previous count MISSED. Measured end to end: a new production
//     file reading the envelope through the definer, plus ONE line here, and
//     both arms pass while arm 2 LOGS "2 file(s) name a resolver, all
//     inventoried". That is the same hole round three found in
//     keyRefAllowedLines and closed with a size ratchet ("a visible edit is not
//     a red test"), and this list shipped without one. It has one now -- see
//     the ratchet in TestResolverAccess_TheCallSitesAreTheOnesInventoried --
//     so growing the list costs a second, deliberate edit.
//     ⚠️ The ratchet does NOT tell a legitimate second caller from a smuggled
//     one; it removes the SILENT version. That distinction is a human's.
//
//  4. ⚠️ AND THAT PATH CROSSES THE TENANT BOUNDARY, because tappa_resolver holds
//     BYPASSRLS -- so this is §4.5 as well as §4.7. ADR 0002 md. 7 scoped that
//     bypass to the RESOLUTION path, where the tenant is the answer rather than the
//     question; a panel query calling it is outside that decision.
//
// 🔴 SO THIS IS A COUNTED GAP, NOT A CLOSED ONE, and it is written that way on
// purpose. agent-brief.md's second stopping rule: a new channel is NOT closed, it is
// COUNTED -- "a counted gap is safer than one CLAIMED closed". Five text designs, one
// privilege and two inventory arms later, the honest remainder is this paragraph.
// Handed on to the M8-05 card's hand-over list, under its own title.
//
// 🔴 THE POINTER IS A TITLE, NOT A NUMBER, AND THAT IS A REPAIR. It said "ITEM 17";
// measured, the list's labels ran 1..16, 18, 19, 17, and CommonMark RENUMBERS an
// ordered list from its first item -- so a reader following "item 17" landed on a
// different entry. The list is in order now, and this pointer no longer depends on
// that staying true. (A number in one file pointing into another is exactly what
// broke here, and what broke the M64 mutation ids two rounds earlier.) Find it with:
//
//	grep -n "SAYILDI, KAPATILMADI" docs/plan/m8-deploy-pilot.md
var resolverCallSites = map[string][]string{
	"internal/db/resolve.go": {
		"resolve_admin_by_email",
		"resolve_admin_session_by_token_hash",
		// M16-03 (00108): GetAppDeviceByID's call -- the same file, no new caller.
		"resolve_app_device_by_id",
		"resolve_invite_by_code_hash",
		// M16-19 (00111): the three live QR screen calls (GetLiveQRDisplayByID,
		// GetLiveQRDisplayByPairingCodeHash, GetLiveQRDisplayBySessionHash) -- the same file, no new
		// caller. The id one reads ANOTHER tenant's screen by design (a holding peer's tap, ADR 0027).
		"resolve_live_qr_display_by_id",
		"resolve_live_qr_display_by_pairing_code_hash",
		"resolve_live_qr_display_by_session_hash",
		"resolve_password_reset_by_token_hash",
		"resolve_session_by_token_hash",
		"resolve_tag_by_uid",
	},
}

// TestResolverAccess_NoSqlcQueryNamesADefiner is the first arm.
//
// db/queries is where a definer call would be EASY to add and INVISIBLE to review --
// it is SQL, it looks like every other query, and sqlc will generate a Go method for
// it. Measured on this tree: ZERO statement lines in the seventeen files name a
// `resolve_*` function, and db/queries/resolve.sql declares NO queries at all (it is
// a documentation file recording why sqlc cannot express these calls; the raw SQL
// lives in internal/db/resolve.go). So the rule costs nothing and needs no exemption.
//
// ⚠️ COUNTED LIMITS, ALL UNDER-REPORT. It matches the prefix `resolve_` in statement
// text, so ALL of these pass: a Unicode-escaped name (U&"\0072esolve_tag_by_uid" --
// MEASURED, sqlc accepts it and this test logs "0 definer calls" on the file that
// calls one), a definer named something else, and a read through a view. It catches
// the PLAIN spelling and nothing more. See this file's header for why that is written
// as a counted gap rather than chased.
func TestResolverAccess_NoSqlcQueryNamesADefiner(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(repoRoot, "db", "queries")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	files, named := 0, 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		files++
		body, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			t.Fatalf("reading %s: %v", e.Name(), rerr)
		}
		for i, line := range strings.Split(string(body), "\n") {
			trimmed := strings.TrimSpace(line)
			// 🔴 THE MARKER IS COUNTED BEFORE THE COMMENT SKIP, AND THE FIRST VERSION
			// OF THIS LOOP HAD IT AFTER -- so `named` could never increment and the
			// log line printed "0 named queries" over seventeen files holding a
			// hundred. Pattern 2, written by me, in the round that closed two other
			// instances of it. The number is load-bearing here: it is what says the
			// scan reached statements at all.
			if strings.HasPrefix(trimmed, "-- name:") {
				named++
			}
			if strings.HasPrefix(trimmed, "--") {
				continue
			}
			if strings.Contains(strings.ToLower(trimmed), "resolve_") {
				t.Errorf("db/queries/%s:%d names a SECURITY DEFINER resolver in a statement:\n  %s\n"+
					"Those functions are owned by tappa_resolver, which holds BYPASSRLS, and "+
					"resolve_tag_by_uid RETURNS aes_key_ref -- so a query calling it reads the "+
					"KEK-wrapped key AND crosses the tenant boundary, whatever migration 00022's "+
					"column privilege says. The one production caller is internal/db/resolve.go; "+
					"if a second is genuinely needed, it goes there and into resolverCallSites",
					e.Name(), i+1, trimmed)
			}
		}
	}
	// 17 -> 18 on 2026-09-26 (M10 OP-6): db/queries/operator.sql, a `-- name:`-less
	// DOCUMENT like resolve.sql -- every statement in it is a comment, so it adds no named
	// query (the count below is unchanged) and no statement line this scan reads.
	// 18 -> 19 on 2026-10-03 (M10 WL-1): db/queries/branding.sql, eight named queries
	// over tenant_branding; none calls a definer.
	// 19 -> 20 on 2026-10-14 (M11 API-1c): db/queries/sitepunches.sql, four named queries
	// over site_punches (the site's projection); none calls a definer.
	// 20 -> 21 on 2026-10-15 (M11 API-3): db/queries/apikeys.sql, seven named queries over
	// api_keys and the tenants gate; none calls a definer (the seventh resolver is called by
	// hand from internal/db/resolve.go).
	// 21 -> 22 on 2026-10-15 (M11 API-4): db/queries/apiidempotency.sql, five named queries
	// over api_idempotency (the Idempotency-Key ledger); none calls a definer.
	// 22 -> 23 on 2026-10-15 (M11 API-6): db/queries/invitequeue.sql, the invitation queue's
	// named queries over invite_requests (and the person's status); none calls a definer.
	// 23 -> 24 on 2026-10-15 (M11 API-7): db/queries/punchfeed.sql, the punch feed's two reads
	// over feed_counters and punch_events; neither calls a definer.
	// 24 -> 25 on 2026-10-15 (M11 API-8): db/queries/directory.sql, the directory's own half over
	// tenants and employees; neither query calls a definer (holding_directory is called by hand from
	// internal/db/holding.go).
	// 25 -> 26 on 2026-10-15 (M11 API-9): db/queries/webhooks.sql, the owner's webhook endpoint and
	// the ping bucket; none calls a definer.
	// 26 -> 27 on 2026-10-22 (M15-07): db/queries/daycutoff.sql, the business-day settings
	// screen's reads over tenants, locations, departments, employees, transactions and audit_log; none
	// calls a definer.
	// 27 -> 28 on 2026-10-23 (M15-15, migration 00068): db/queries/punchclaims.sql, the claim's INSERT
	// built from its anchor row (transactions); it calls no definer.
	// 28 -> 29 on 2026-10-26 (M14-15): db/queries/admininvites.sql, the owner's side of an administrator
	// invitation over admin_invites and admin_users; none calls a definer (the acceptances and the
	// resolver are called by hand from internal/db/identity.go).
	// 29 -> 30 on 2026-10-27 (M14-16): db/queries/adminmembers.sql, the owner's side of a business's
	// memberships over admin_users; none calls a definer. (M14's two were counted 27 -> 29 on their
	// branch; the merge that brought main into M14 adds M15's one.)
	// 30 -> 31 on 2026-11-14 (issue #37 phase 1): db/queries/oauth.sql, the OAuth codes, grants and
	// tokens over oauth_codes, oauth_grants, oauth_tokens, admin_users and tenants; none calls a definer
	// (the three resolvers are called by hand from internal/db/resolveoauth.go).
	// 31 -> 32 on 2026-11-14 (M16-03, migration 00108): db/queries/appdevices.sql, eight named queries
	// over app_devices and app_request_nonces; none calls a definer (the device resolver is called by
	// hand from internal/db/resolve.go). (Counted 30 -> 31 on the M16 branch; the merge that brought
	// main's issue #37 into M16 adds them up, 2026-11-18.)
	// 32 -> 33 on 2026-11-19 (M16-19, migration 00111): db/queries/liveqr.sql, five named queries over
	// live_qr_displays; none calls a definer (the three screen resolvers are called by hand from
	// internal/db/resolve.go).
	// 33 -> 34 on 2026-11-20 (M16-23, migration 00115): db/queries/activationrequests.sql, eight named
	// queries over activation_requests (and the live QR screens' count); none calls a definer.
	// 34 -> 35 on 2026-12-10 (M17-03, migration 00122): db/queries/adminscopes.sql, the one reader of a
	// manager's location scope (ReadAdminScope); it calls no definer -- the three scope writes carry
	// resolve_admin_owners_by_tenant in their own predicate and so are raw SQL in internal/db/adminscope.go.
	// 35 -> 36 on 2026-12-10 (M17-05, migrations 00123-00124): db/queries/employeecard.sql, the employee
	// card's employment fields, dictionaries, pay periods and personal details; none calls a definer.
	// 36 -> 37 on 2026-12-12 (M17-10, migration 00128): db/queries/adminpreferences.sql, a panel member's own
	// preferences (the read, the one-statement upsert) and the business's units in the panel's order; none
	// calls a definer.
	// 37 -> 38 on 2026-12-14 (M17-51, migration 00135): db/queries/managerlinks.sql, the owner's link screen
	// (the row's lock, the one link writer, the screen's reads, the band's count); none calls a definer.
	// 38 -> 39 on 2026-12-20 (M17-14, migrations 00142-00143): db/queries/shifts.sql, the shift plan's write path
	// and its live reads over planned_shifts, shift_log, employees, locations and departments; none calls a definer.
	// 39 -> 40 on 2026-12-21 (M17-22, migration 00144): db/queries/leave.sql, leave's write path and its live reads
	// over leave_records, leave_steps, leave_types, hr_settings, annual_leave_entitlements, employees and
	// transactions; none calls a definer.
	// 40 -> 41 on 2026-12-21 (M17-24): db/queries/hrsettings.sql, head office's HR settings screen over
	// public_holidays, leave_types, hr_settings and the pending count's leave_records and leave_steps; none calls a
	// definer.
	// 41 -> 42 on 2026-12-22 (M17-29, migration 00147): db/queries/voids.sql, a record's void over
	// transaction_voids, transactions, employees and admin_users; none calls a definer.
	// 42 -> 43 on 2026-12-22 (M17-28, migration 00160, stacked with M17-29 by M17-31's merge): db/queries/businessday.sql,
	// the dated business day over employee_day_cutoff_history, employee_day_cutoff_exceptions, day_cutoff_tier_history,
	// employee_unit_assignments and employees; none calls a definer.
	// 43 -> 44 on 2026-12-22 (M17-31, migrations 00161 and 00162): db/queries/worklock.sql, the week lock over
	// work_week_locks, its two snapshot tables, employee_unit_assignments, employees, transactions and punch_claims;
	// none calls a definer.
	// 44 -> 45 on 2026-12-22 (M17-32, stacked on M17-31 by M17-34): db/queries/parity.sql, the parity path's countable
	// set, the /v1 page's people and each person's day cutoff, over transactions, transaction_reviews,
	// transaction_voids, employees, tenants, departments and locations; none calls a definer.
	// 45 -> 46 on 2026-12-22 (M17-34): db/queries/workhours.sql, the Work Hours grid's snapshot days and lock actor, over
	// work_week_lock_days and admin_users; none calls a definer.
	// 46 -> 47 on 2026-12-23 (M17-38, the overtime reader): db/queries/overtime.sql, the reader's people and their
	// dated pay periods, over employees and employee_pay_periods; none calls a definer. (M17-40's overtimepage.sql
	// is counted on its own branch.)
	// 47 -> 48 on 2026-12-23 (M17-40, the Overtime page): db/queries/overtimepage.sql, the page's rows -- the view's
	// people in the month's payroll and their unit rows by the month's last day, over employees and
	// employee_unit_assignments; none calls a definer.
	// 48 -> 49 on 2026-12-24 (M16-63, Q13's preparation): db/queries/retention.sql, the retention dry run's read-only
	// mark and one business's five counts, over tenants, employees, employee_personal_details, leave_records and
	// leave_steps; none calls a definer.
	// 49 -> 50 on 2026-12-25 (M17-53, the manual records' read): db/queries/manualrecords.sql, one page of the
	// business's manual records with their review, void and claim facts, over transactions, employees, locations,
	// transaction_reviews, transaction_voids and punch_claim_decisions; none calls a definer.
	// 50 -> 51 on 2026-12-25 (M17-44, the shift plan's read): db/queries/apishifts.sql, one page of the business's live
	// planned slices, the whole business's or one venue's (one statement), over planned_shifts, shift_log, employees,
	// locations and departments; it calls no definer.
	// 51 -> 52 on 2026-12-26 (M16-51, Q13-S2, migration 00182; written 2026-11-28 as 00118): db/queries/staffpasswords.sql, fourteen named (sixteen since Q13-S2's two unarchive writes)
	// queries over employee_passwords, employee_password_links, employees and tenants; none calls a
	// definer (the two staff resolvers are called by hand from internal/db/staffpassword.go).
	// 52 -> 53 on 2026-12-26 (M16-55, Q13-S2, migration 00185; written 2026-11-30 as 00121): db/queries/businessdeletion.sql, three named
	// queries over business_deletion_requests, admin_users and tenants; none calls a definer (the operator's
	// half is op_*, called from internal/db/operatordeletion.go).
	// 53 -> 54 on 2026-12-26 (Q13 S6, the panel's anonymisation): db/queries/anonymise.sql, the person's lock and the
	// two clearing writes over employees and employee_personal_details; none calls a definer.
	// 54 -> 55 on 2026-12-27 (Q13-S5, the business eraser): db/queries/businesserase.sql, eleven named queries over the
	// business's admin_users, employees, password_resets, oauth_grants, webhook_endpoints, business_deletion_requests and
	// the readback's tables; none calls a definer (the two identity functions are called by hand from
	// internal/domain/tenant/businesserase.go).
	if files != 55 {
		t.Fatalf("read %d .sql file(s) under db/queries; FIFTY-FIVE were there when this was "+
			"pinned (2026-12-27; seventeen on 2026-08-24, plus operator.sql, branding.sql, sitepunches.sql, apikeys.sql, "+
			"apiidempotency.sql, invitequeue.sql, punchfeed.sql, directory.sql, webhooks.sql, daycutoff.sql, "+
			"punchclaims.sql, admininvites.sql, adminmembers.sql, oauth.sql, appdevices.sql, liveqr.sql, activationrequests.sql, "+
			"adminscopes.sql, employeecard.sql, adminpreferences.sql, managerlinks.sql, shifts.sql, leave.sql, hrsettings.sql, voids.sql, businessday.sql, worklock.sql, parity.sql, workhours.sql, overtime.sql, overtimepage.sql, retention.sql, manualrecords.sql, apishifts.sql, staffpasswords.sql, businessdeletion.sql, anonymise.sql and businesserase.sql)", files)
	}
	// A file count alone does not prove the STATEMENT lines were reached; this does.
	// EXACT, by this file's own standard 130 lines down ("a floor with slack cannot
	// notice the thing it exists for"). It was `< 100` against a measured 111 -- eleven
	// queries of silent slack, in the same round that pinned parseStore to != 19.
	// PRE-EXISTING SYNC (not md.5): the pin was 111 at 2026-08-24; T73 (change own
	// password) added three admin-password queries and its commit did not bump this
	// number, so this test was already RED on the branch before ADR 0018's work. It
	// is 114 now (111 + T73's three). ADR 0018 / md.5 added ZERO queries -- it only
	// added a parameter to the existing InsertUnassigned.
	// 114 -> 122 on 2026-10-03 (M10 WL-1): branding.sql's eight queries.
	// 122 -> 121 on 2026-10-03 (M10 OP-10 phase B): db/queries/legal.sql's
	// PublishLegalDocument went with the M7-06 panel's legal screen (00027 revoked
	// tappa_app's INSERT; the operator publishes through op_publish_legal).
	// 121 -> 122 on 2026-10-03 (M10 WL-8): branding.sql's GetTenantPanelBrand, the
	// panel chrome's read; it calls no definer.
	// 122 -> 125 on 2026-10-06 (M10 EM-6): employees.sql's GetEmployeeEmail,
	// LockEmployeeForEmailChange and SetEmployeeEmail, the address read and change; none
	// calls a definer.
	// 125 -> 128 on 2026-10-09 (M10 EM-7B): invites.sql's LockTenantForInviteLimits,
	// CountRecentInvites and GetInviteRecipient, the e-mail route's limits and address
	// read; none calls a definer.
	// 128 -> 130 on 2026-10-09 (M10 EM-7C): passwordresets.sql's LockAdminForResetIssue
	// and WithdrawPasswordReset, the recovery flow's one live link per account; neither
	// calls a definer.
	// 130 -> 132 on 2026-10-09 (activation by NFC tap, from main by the merge that brought
	// it into m10-a1; main pinned it 128 -> 130 alone): invites.sql's RecordInviteConsent
	// and InviteConsentMatches; neither calls a definer.
	// 132 -> 134 on 2026-10-09 (M10 WL-13): branding.sql's GetTenantActivationBrand and
	// GetTenantActivationLogo, the activation family's brand read and the wizard's logo
	// bytes; neither calls a definer.
	// 134 -> 138 on 2026-10-11 (M11 API-1): employees.sql's LockEmployeeForExternalRefChange
	// and SetEmployeeExternalRef, locations.sql's LockLocationForExternalRefChange and
	// SetLocationExternalRef -- the panel's external-ref writes (K-18); none calls a definer.
	// 138 -> 143 on 2026-10-14 (M11 API-1c): sitepunches.sql's four reads of the site's
	// projection and transactions.sql's InsertManualSiteTransaction; none calls a definer (the
	// peer's venue is read through holding_site_locations by internal/db/holding.go, by hand).
	// 143 -> 150 on 2026-10-15 (M11 API-3): apikeys.sql's seven queries; none calls a definer.
	// 150 -> 155 on 2026-10-15 (M11 API-4): apiidempotency.sql's five queries; none calls a definer.
	// 155 -> 159 on 2026-10-15 (M11 API-5): locations.sql's four venue queries of PUT
	// /v1/locations; none calls a definer.
	// 159 -> 183 on 2026-10-15 (M11 API-6): employees.sql's nine (the API's employee: lookup,
	// K-18, lock, create, names, two reads, the administrator-address check), audit.sql's four
	// (K-25's lock and count, the alert's dedupe and list) and invitequeue.sql's eleven; none
	// calls a definer.
	// 183 -> 184 on 2026-10-15 (M11 API-6, the worker): invitequeue.sql's NextInviteRequestDue,
	// when the tenant's next deferred request is due; it calls no definer.
	// 184 -> 186 on 2026-10-15 (M11 API-6, second round): invitequeue.sql's FailInviteRequest
	// (a failed send counts a try; a ceiling does not) and invites.sql's RetireUndeliveredInvite
	// (the queue gives up on a link it never delivered); CountRecentLiveInvites became
	// CountRecentSentInvites. None calls a definer.
	// 186 -> 188 on 2026-10-15 (M11 API-7): punchfeed.sql's GetPunchFeedHead and ListPunchEvents,
	// the read end of the punch feed; neither calls a definer.
	// 188 -> 191 on 2026-10-15 (M11 API-7b): punchfeed.sql's GetPunchFeedCounter, GetPunchHistoryWindow
	// and ListPunchHistory, the history query's snapshot, window and page; none calls a definer.
	// 191 -> 193 on 2026-10-15 (M11 API-8): directory.sql's GetDirectoryHead and ListDirectoryEmployees,
	// the directory's own half; neither calls a definer (the peers' half is holding_directory, called
	// by internal/db/holding.go by hand).
	// 193 -> 201 on 2026-10-15 (M11 API-9): webhooks.sql's eight -- the endpoint's two reads, its four
	// writes and the bucket's lock and count; none calls a definer.
	// 201 -> 209 on 2026-10-15 (M11 API-10): webhooks.sql's seven delivery queries (the lease, the event,
	// the result, the next due, the log, the resend's lock and the resend) and reviews.sql's
	// GetReviewedPunchSite; none calls a definer.
	// 209 -> 210 on 2026-10-18 (M11 API-11): transactions.sql's GetTapOutcome, the sandbox simulation's
	// read of the tap it recorded (no evidence column); it calls no definer.
	// 210 -> 211 on 2026-10-18 (M11 API-11 fix 1): tags.sql's LockSandboxPlaque, the simulation's
	// per-plaque advisory lock over the caller's own tenant row; it calls no definer.
	// 211 -> 212 on 2026-10-18 (T130): webhooks.sql's DeleteSettledWebhookDeliveries, the retention
	// sweep over the caller's own tenant; it calls no definer.
	// 212 -> 213 on 2026-10-19 (GRP-1): transactions.sql's CountRecordsAtPartnerVenues, a count of the
	// caller's own rows that name a peer's venue; it calls no definer (holding_group is read by
	// internal/db/holding.go by hand).
	// 213 -> 214 on 2026-10-20 (M11 API-4b): tenants.sql's GetTenantSuspended, /v1's suspension
	// checkpoint's read of the caller's own tenant row; it calls no definer.
	// The M12 rows below were renumbered by one at the merge that brought API-4b from main.
	// 214 -> 215 on 2026-10-20 (M12-13): transactions.sql's CountOnTheFloorByVenue, The Pass's "on the
	// floor now" over the caller's own rows; it calls no definer (a partner venue's name is read by
	// internal/db/holding.go by hand).
	// 215 -> 216 on 2026-10-20 (M12-16): transactions.sql's CountPanelTransactionsByVerdict, the day's
	// records by verdict under the list's own filters; it calls no definer.
	// 216 -> 218 on 2026-10-20 (M12-21, M12-25; recounted at the merge that brought C3 beside C1):
	// employees.sql's ListRollEmployees, the Roll's role and home venue per listed person, and
	// reviews.sql's CountReviewsSince, today's decisions; neither calls a definer.
	// 218 -> 219 on 2026-10-20 (M12-24; recounted at the merge that brought C4 beside C1 and C3):
	// anomalies.sql's ListAnomalyPlaqueJumps, the counters around each listed plaque's largest gap
	// over the caller's own rows; it calls no definer.
	// 219 -> 223 on 2026-10-20 (M12-17..19; recounted at the merge that brought C2 beside C1, C3
	// and C4): employees.sql's CountPanelEmployeesByStatus (the chips) and GetPanelPersonSummary
	// (the person card), transactions.sql's ListLastTapsForEmployees (the roster's last tap) and
	// ListRecentTapsForEmployee (the card's strip); none calls a definer.
	// 223 -> 227 on 2026-10-21 (M15-02, migration 00064): the four business-day cutoff writes --
	// tenants.sql's SetTenantDayCutoff, locations.sql's SetLocationDayCutoff, departments.sql's
	// SetDepartmentDayCutoff and employees.sql's SetEmployeeDayCutoff -- each an UPDATE of the
	// caller's own row; none calls a definer.
	// 227 -> 228 on 2026-10-22 (M15-05 review round): transactions.sql's
	// AnyRecordWrittenSinceThisTransactionBegan, internal/domain/manual's race check under the
	// person's tap lock over the caller's own rows; it calls no definer.
	// 228 -> 233 on 2026-10-22 (M15-07): daycutoff.sql's five reads behind the business-day
	// settings screen (GetDayCutoffBusiness, ListDayCutoffVenues, ListDayCutoffDepartments,
	// ListDayCutoffPeople, ListDayCutoffTouchedVenues), each over the caller's own rows; none
	// calls a definer.
	// 233 -> 234 on 2026-10-22 (M15-07 review round): daycutoff.sql's CountDayCutoffChanges,
	// a count of the caller's own audit_log rows; it calls no definer.
	// 234 -> 235 on 2026-10-22 (M15-06): anomalies.sql's ListCheckoutsWithoutCheckIn, the "check-in
	// missing" list over the caller's own rows; tappa_checkout_class is SECURITY INVOKER, so it
	// calls no definer.
	// 235 -> 236 on 2026-10-23 (M15-15, migration 00068): punchclaims.sql's InsertPunchClaim, an
	// INSERT built from the caller's own anchor row; it calls no definer.
	// 236 -> 242 on 2026-10-25 (M15-16): punchclaims.sql's GetPunchClaimAnchor, ListPunchClaimChain,
	// ListPunchClaimedAnchors, GetPunchClaimForDecision and InsertPunchClaimDecision, and
	// transactions.sql's InsertManualTransactionAtAnchor -- each over the caller's own rows; none calls
	// a definer (the 00068 triggers are SECURITY INVOKER).
	// 242 -> 244 on 2026-10-26 (M15-18): punchclaims.sql's ListPendingPunchClaims (the panel's claim
	// queue) and ListPendingPunchClaimAnchors (Odd shapes' "claim pending" mark) -- each over the
	// caller's own rows; neither calls a definer.
	// 244 -> 245 on 2026-10-26 (M15-18 review round): punchclaims.sql's CountPendingPunchClaims, the
	// capped count of the caller's own undecided claims beside the flagged badge; it calls no definer.
	// 245 -> 250 on 2026-10-27 (M14-15, counted on its own branch as 234 -> 239 and added up at the
	// merge that brought main into M14): admininvites.sql's five (CancelOpenAdminInvitesForAddress,
	// InsertAdminInvite, ListAdminInvites, CancelAdminInvite, AdminInviteBusinessSuspended), each over
	// the caller's own business's admin_invites (the INSERT from the inviter's own admin_users row, the
	// suspension read joined to its tenants row); none calls a definer.
	// 250 -> 255 on 2026-10-27 (M14-16, 239 -> 244 on its branch): adminmembers.sql's five
	// (LockActiveAdminOwners, LockAdminMember, ListAdminMembers, SetAdminMemberStatus,
	// SetAdminMemberRole), each over the caller's own business's admin_users; none calls a definer.
	// 255 -> 256 on 2026-10-31 (T183): admins.sql's GetAdminSessionSecondsLeft, over the caller's own
	// business's admin_sessions (the switched cookie's Max-Age); it calls no definer.
	// 256 -> 255 on 2026-11-02 (T187's contract, migration 00087, ADR 0036): admins.sql's
	// CreateAdminSession deleted with tappa_app's INSERT on admin_sessions -- a panel session is born in
	// identity_open_row_session (hand-written, internal/db.OpenRowSession), not in a generated query.
	// 255 -> 257 on 2026-11-07 (T197): audit.sql's RecordAuditEventOnce, an INSERT into the caller's own
	// business's audit_log under a caller-chosen id, and AuditEventVisible, whose read of the caller's
	// own rows tells its 0 rows apart; neither calls a definer.
	// 257 -> 258 on 2026-11-09 (T258): transactions.sql's ExistingManualRecord, a read of the caller's
	// own business's manual rows under the person's lock; it calls no definer.
	// 258 -> 260 on 2026-11-14 (M11 API-14, ADR 0046): transactions.sql's ListTimesheetShiftEvents and
	// employees.sql's ListTimesheetEmployees, two reads of the caller's own business; neither calls a definer.
	// 260 -> 283 on 2026-11-14 (issue #37 phase 1): oauth.sql's nineteen (the code, grant and token
	// statements of ADR 0047 §5.2-§5.3, §6, §8.1, §11.3, §12) and apiidempotency.sql's four grant twins;
	// each runs over the caller's own business's rows, none calls a definer.
	// 283 -> 286 on 2026-11-14 (issue #37 phase 3): oauth.sql's CheckOAuthAccessTokenLive and
	// GetOAuthGrantForPanel, tenants.sql's GetAPIBusiness -- reads of the caller's own business, no definer.
	// 286 -> 296 on 2026-11-14 (M16-03, M16-07; counted 258 -> 268 on the M16 branch, added up by the
	// merge that brought main's issue #37 into M16, 2026-11-18): appdevices.sql's eight (CreateAppDevice,
	// TouchAppDevice, RevokeAppDevice, RevokeAppDevicesForEmployee, IssueAppRequestNonce,
	// ConsumeAppRequestNonce, CountLiveAppRequestNonces, DeleteDeadAppRequestNonces) and the live-nonce
	// cap's LockAppDeviceForNonce and DropOldestLiveAppRequestNonces, each over the caller's own
	// business's rows; none calls a definer.
	// 296 -> 301 on 2026-11-19 (M16-19, migration 00111): liveqr.sql's five (CreateLiveQRDisplay,
	// ConsumeLiveQRDisplayPairing, RevokeLiveQRDisplay, ListLiveQRDisplaysForLocation,
	// ClearExpiredLiveQRPairingCodes), each over the caller's own business's rows; none calls a definer.
	// 301 -> 304 on 2026-11-19 (M16-20): liveqr.sql's GetLiveQRDisplayForScreen, LockLiveQRDisplay and
	// TouchLiveQRDisplay, each over the caller's own business's rows; none calls a definer.
	// 304 -> 312 on 2026-11-20 (M16-23, migration 00115): activationrequests.sql's eight
	// (CountLiveQRScreensForApproval, WithdrawOpenActivationRequests, CreateActivationRequest,
	// GetActivationRequestForBinding, CollectActivationApproval, ListOpenActivationRequests,
	// LockActivationRequestForDecision, DecideActivationRequest), each over the caller's own business's
	// rows; none calls a definer.
	// 312 -> 315 on 2026-11-23 (M16-45, migration 00116): employees.sql's GetEmployeeUsualShift and
	// tenants.sql's GetTenantStaffShiftVisibleForUpdate and SetTenantStaffShiftVisible, each over the
	// caller's own business's rows; none calls a definer.
	// 315 -> 316 on 2026-11-23 (M16-43): punchclaims.sql's ListOwnPunchClaims, over the caller's own
	// business's rows; it calls no definer.
	// 316 -> 322 on 2026-11-24 (M16-30/31, migration 00117): tenants.sql's GetTenantStaffHoursWeeksForUpdate,
	// SetTenantStaffHoursWeeks and GetTenantStaffHours, transactions.sql's ListWorkedShiftEventsForEmployee,
	// ListOwnRecords and CountOwnWaiting, each over the caller's own business's rows; none calls a definer.
	// 322 -> 323 on 2026-11-24 (M16-37): employees.sql's ListEmployeeDeletionRequests, over the
	// caller's own business's rows; it calls no definer.
	// 323 -> 325 on 2026-11-24 (M16-37's repeat rule): employees.sql's LockEmployeeForDeletionRequest and
	// RecentDeletionRequestExists, over the caller's own business's rows; neither calls a definer.
	// 325 -> 326 on 2026-11-24 (M16-37's anomaly list): anomalies.sql's ListRecentDeletionRequests, over
	// the caller's own business's rows; it calls no definer.
	// 326 -> 327 on 2026-12-10 (M17-03, migration 00122): adminscopes.sql's ReadAdminScope, over the
	// caller's own business's rows; it calls no definer.
	// 327 -> 351 on 2026-12-10 (M17-05, migrations 00123-00124): employeecard.sql's twenty-four (the
	// employment fields' read, lock and write; the three dictionaries' eleven; the pay periods' five, the
	// per-person key among them; the personal details' four), each over the caller's own business's rows;
	// none calls a definer.
	// 351 -> 353 on 2026-12-11 (M17-08, migration 00127): employees.sql's InsertEmployeeUnitAssignment and
	// ListEmployeeUnitAssignmentsUpTo -- the dated home unit's writer and the resolver's read, each over the
	// caller's own business's rows; neither calls a definer.
	// 353 -> 356 on 2026-12-12 (M17-10, migration 00128): adminpreferences.sql's ReadAdminPreference,
	// WriteAdminPreference and ListPanelUnits -- a member's own preference read and upsert and the business's
	// units in the panel's order, each over the caller's own business's rows; none calls a definer.
	// 356 -> 359 on 2026-12-13 (M17-50, migration 00134): reviews.sql's ReadReviewTarget and adminmembers.sql's
	// ReadMembershipOnPerson and ListOtherActiveManagers -- the review's target, a member's role and link to a
	// person, and the other active managers' ids, each over the caller's own business's rows; none calls a definer.
	// 359 -> 367 on 2026-12-14 (M17-51, migration 00135): managerlinks.sql's eight -- the row's lock, the owner's
	// link writer, the member and row reads, the two lists and the two counts of the link screen and the band, each
	// over the caller's own business's rows; none calls a definer.
	// 367 -> 368 on 2026-12-14 (M17-04, migration 00136): employees.sql's ListPersonUnitAssignmentsUpTo -- a person's
	// dated home units for the in-write scope check, over the caller's own business's rows; it calls no definer.
	// 368 -> 369 on 2026-12-14 (M17-04 audit D2): reviews.sql's GetTransactionReviewInView -- the decision banner's
	// outcome in the request's view, over the caller's own business's rows; it calls no definer.
	// 369 -> 370 on 2026-12-15 (M17-04 audit round 6): anomalies.sql's ListAnomalyPlaquesInView -- a branch view's
	// plaque rows from its own consecutive counters, over the caller's own business's rows; it calls no definer.
	// 370 -> 371 on 2026-12-15 (M17-04 audit rounds 7 and 8): tags.sql's ListTagViewCounters -- a branch view's last
	// seen and largest verified counter per plaque, over the caller's own business's rows; it calls no definer.
	// 371 -> 372 on 2026-12-15 (M17-07): employees.sql's UnarchiveEmployee -- the unarchive's write, over the caller's
	// own business's row; it calls no definer.
	// 372 -> 381 on 2026-12-19 (M17-06): employeecard.sql's nine card and directory statements -- the card in the
	// request's view, its unit history and activity, the rename's lock and write, the new person's hire and position,
	// the directory's two counts and the own-card link read -- over the caller's own business's rows; none calls a
	// definer.
	// 381 -> 388 on 2026-12-20 (M17-14, migrations 00142-00143): shifts.sql's seven -- the person's shift-plan lock,
	// the unit pair read, the person x day and unit x week live reads, the parent and child log entries and the
	// planned row's insert -- each over the caller's own business's rows; none calls a definer.
	// 388 -> 394 on 2026-12-21 (M17-16): shifts.sql's six Shifts page reads -- the picker's units in the view, the
	// grid's people, their live week at every unit, the log's entries, children and writers -- each over the caller's
	// own business's rows; none calls a definer.
	// 394 -> 408 on 2026-12-21 (M17-22, migration 00144): leave.sql's twelve -- the person's leave lock, the record by
	// id, the person's and the people's live records, the leave day's punches, the annual entitlements, the type rows
	// and HR settings with the materialiser's two inserts, the record and the step -- and employees.sql's two
	// unfiltered unit reads of the record's view; each over the caller's own business's rows; none calls a definer.
	// 408 -> 413 on 2026-12-21 (M17-23): leave.sql's five roster label queries -- the label's insert and its end, the
	// other unit's names, the plan log's two history reads; each over the caller's own business's rows; none calls a
	// definer.
	// 413 -> 423 on 2026-12-21 (M17-15): shifts.sql's ten copy and template queries -- the two parent entries, the
	// target's held days, the live template (read and FOR SHARE), its slots, the unit's list, the template and slot
	// inserts and the soft deletion; each over the caller's own business's rows; none calls a definer.
	// 423 -> 425 on 2026-12-21 (M17-17): the shift editor's two reads -- leave.sql's person facts without the lock and
	// shifts.sql's cover search (three limited fields); each over the caller's own business's rows; none calls a definer.
	// 425 -> 430 on 2026-12-21 (M17-25): leave.sql's five leave screen queries -- the card's person facts and annual
	// list, the pending block, the allowance insert and its soft deletion; each over the caller's own business's rows;
	// none calls a definer.
	// 430 -> 441 on 2026-12-21 (M17-24): hrsettings.sql's eleven -- the public holidays' list, insert, seed, lock, edit
	// and soft removal, the type row's and the settings row's lock and update, and the pending count by type; each over
	// the caller's own business's rows; none calls a definer.
	// 441 -> 446 on 2026-12-22 (M17-29, migration 00147): voids.sql's five -- the record's decision key, the void's
	// target, its insert, the anchor's void and the docket's void lines; each over the caller's own business's rows;
	// none calls a definer.
	// 446 -> 454 on 2026-12-22 (M17-28, migration 00160, stacked with M17-29 by M17-31's merge -- 441 + 5 + 8):
	// businessday.sql's eight -- the tap path's narrowed read, the person's history and day's exceptions, a tier's
	// history, the three appends and the writers' person lock; each over the caller's own business's rows; none calls
	// a definer.
	// 454 -> 469 on 2026-12-22 (M17-31, migrations 00161 and 00162): worklock.sql's fifteen -- Hold's three, the
	// locker's key, the states, the event and its two snapshot appends, the snapshot's people, the raw rows, the
	// employment windows, the unit pair, the newest event, the pre-lock claims and the locked weeks; each over the
	// caller's own business's rows; none calls a definer.
	// 469 -> 470 on 2026-12-22 (M17-28's review, B2/B4, merged into the stack): businessday.sql's world read -- the
	// business's dated rows on one day, over its own business's rows; it calls no definer.
	// 470 -> 473 on 2026-12-22 (M17-32, stacked on M17-31 by M17-34): parity.sql's three -- the countable set, the
	// /v1 page's people and the people's day cutoffs; each over the caller's own business's rows; none calls a definer.
	// 473 -> 475 on 2026-12-22 (M17-34): workhours.sql's two -- the snapshot's days and the lock's actor name; each
	// over the caller's own business's rows; none calls a definer.
	// 475 -> 474 on 2026-12-22 (M17-34 B2): parity.sql's ListPeopleDayCutoffs removed -- the profile coalesce is no
	// reader's cutoff now; the single path reads M17-28's dated rows (ledger.ParityCutoffs over dayread).
	// 474 -> 475 on 2026-12-22 (M17-35): leave.sql's ListPersonRejectedLeave -- the day modal's rejected lines, over
	// the caller's own business's rows; it calls no definer.
	// 475 -> 476 on 2026-12-22 (M17-30 choice 3, stacked on M17-35): transactions.sql's InsertManualTransactionAtVenue,
	// the day modal's manual record at a chosen venue, built from the caller's own employee and location rows; it calls
	// no definer.
	// 476 -> 477 on 2026-12-22 (M17-30 UI): transactions.sql's ListActiveVenuesAmong -- which of the dialog's listed
	// venues are the caller's own business's active ones (ids only), so no option always refuses; it calls no definer.
	// 477 -> 479 on 2026-12-23 (M17-38, the overtime reader): overtime.sql's ListOvertimePeople and
	// ListOvertimePayPeriods -- the reader's people (contract and employment fields) and their dated pay periods, over
	// the caller's own business's rows; neither calls a definer.
	// 479 -> 481 on 2026-12-23 (M17-40, the Overtime page): overtimepage.sql's ListOvertimeRowPeople and
	// ListOvertimeRowUnits -- the page's people of a view and their unit rows, the latter filtered by the candidates'
	// ids, over the caller's own business's rows; neither calls a definer.
	// 481 -> 482 on 2026-12-24 (M17-40 slice 3b, choice 10): overtimepage.sql's ListOvertimeRowVenues -- the venues of
	// the rows' worked records in the month's span (ids only), the partner arm only in head office's view; it calls no
	// definer (the partner names are db.HoldingOn's holding_site_locations, read apart).
	// 482 -> 483 on 2026-12-24 (m17-batch-bdrows): businessday.sql's ListBusinessDayRowsOfPeople -- ListBusinessDayRows
	// for a set of people in one statement, over the caller's own business's rows; it calls no definer.
	// 483 -> 484 on 2026-12-24 (M17-38 choice 11, T7 (a)): worklock.sql's ListLockedHomeWeeks -- the overtime reader's
	// locked weeks: each asked person's home row of a unit-week whose newest event is a lock, over the caller's own
	// business's rows; it calls no definer.
	// 484 -> 486 on 2026-12-24 (M16-63, Q13's preparation): retention.sql's MarkRetentionReadOnly and
	// CountRetentionReach -- the transaction's read-only mark and one business's five counts, over the caller's own
	// business's rows; neither calls a definer.
	// 486 -> 491 on 2026-12-25 (M17-43): /v1's employment sub-resource -- employeecard.sql's GetEmployeeEmploymentAPI and
	// SetEmployeeLocationFromAPI, employees.sql's InsertEmployeeUnitAssignmentAPI, locations.sql's
	// GetLocationIDByExternalRef and tenants.sql's GetTenantRMSConnected (the gate), each over the caller's own
	// business's rows; none calls a definer.
	// 491 -> 492 on 2026-12-25 (M17-53, the manual records' read): manualrecords.sql's ListManualRecordsPage -- one
	// page of the caller's own business's manual records; it calls no definer.
	// 492 -> 493 on 2026-12-25 (M17-53, the switch): tenants.sql's GetTenantFeedCorrectionsFrom -- the business's own
	// corrections opening, over its own tenants row; it calls no definer.
	// 493 -> 494 on 2026-12-25 (M17-47q): worklock.sql's ListLockedRecordsOfPage -- the queues' badge: of the page's
	// records, the candidate unit-weeks that are locked, over the caller's own business's rows; it calls no definer.
	// 494 -> 495 on 2026-12-25 (M17-44): apishifts.sql's ListAPIShiftsPage -- one page of the caller's own business's
	// live planned slices, the whole business's or one venue's (one statement, Kabul 14); it calls no definer.
	// 495 -> 496 on 2026-12-25 (M17-45, /v1's approved leave): leave.sql's ListApprovedLeaveForAPI -- one page of the
	// caller's own business's leave records that reached approval; it calls no definer.
	// 496 -> 497 on 2026-12-26 (M17-47): tenants.sql's GetTenantWeekLockRange -- the /v1 week lock's range, the business's
	// zone and created_at over its own tenants row; it calls no definer.
	// 497 -> 498 on 2026-12-26 (M17-47, the tap engine's step after the verdict): worklock.sql's ReadPersonWeekLockedForTap
	// -- the tap's candidate weeks on the person's home unit, over the caller's own business; it calls no definer.
	// 498 -> 502 on 2026-12-26 (M17-44b, the connected system's plan write): apishifts.sql's InsertAPIReplaceDaysEntry,
	// InsertAPIShiftLogChild and InsertAPIPlannedShift -- the replace-day with no writer, over the caller's own
	// business's plan -- and tenants.sql's LockTenantRMSConnected, its own tenants row FOR SHARE; none calls a definer.
	// 502 -> 503 on 2026-12-26 (M17-44b, step 4): apishifts.sql's ListAPIShiftsOfEntry -- the 'created' children of one
	// of the caller's own business's API plan entries, the write's answer and its replay's; it calls no definer.
	// 503 -> 506 on 2026-12-26 (M17-56, the employee's own request): leave.sql's LockLeaveRequester, InsertLeaveRequest
	// and ListOwnLeaveRequests -- over the caller's own business's rows; none calls a definer.
	// 506 -> 523 on 2026-12-26 (M16-51, Q13-S2, migration 00182; written 2026-11-28 as 00118): staffpasswords.sql's fourteen, invites.sql's
	// CancelPendingPasswordInvitesForEmployee and tenants.sql's GetTenantStaffPasswordSigninForUpdate and
	// SetTenantStaffPasswordSignin, each over the caller's own business's rows; none calls a definer.
	// 523 -> 526 on 2026-12-26 (M16-55, Q13-S2, migration 00185; written 2026-11-30 as 00121): businessdeletion.sql's three, each over the caller's
	// own business's rows; none calls a definer.
	// 526 -> 528 on 2026-12-26 (Q13-S2, the security lens's MEDIUM): staffpasswords.sql's DeleteEmployeePasswordForUnarchive and
	// RevokeLiveStaffPasswordLinksForUnarchive -- M17-07's unarchive cuts the person's password and live links; over the
	// caller's own business's rows, no definer.
	// 528 -> 531 on 2026-12-26 (Q13 S6, the owner's anonymisation): anonymise.sql's LockEmployeeForAnonymise,
	// AnonymiseEmployee and AnonymiseEmployeePersonalDetails -- over the caller's own business's rows; none calls a
	// definer.
	// 531 -> 532 on 2026-12-26 (Q13 S6, the security and lens round): anonymise.sql's GetTenantEverConnected -- the
	// caller's own business's connection facts; it calls no definer.
	// 532 -> 533 on 2026-12-26 (Q13 S6, the security delta): anonymise.sql's GetPersonAnonymiseCosts -- the caller's
	// own business's records and feed events of one person, as two bools; it calls no definer.
	// 533 -> 534 on 2026-12-27 (Q13 S6b, batch 24's third eye): anonymise.sql's DeleteStaffPasswordLinksForAnonymise --
	// the person's own link rows, the caller's own business; it calls no definer.
	// 534 -> 536 on 2026-12-27 (Q13 S7, the retention action and job): anonymise.sql's CountRetentionEligible and
	// LockRetentionBatch -- the caller's own business's people past the cutoff, as counts and ids; neither calls a
	// definer.
	// 536 -> 548 on 2026-12-27 (Q13-S5, the business eraser): businesserase.sql's eleven and admininvites.sql's
	// CountAdminInvitesNotErased (the one file that names the panel invitations) -- over the caller's own business's
	// rows; none calls a definer.
	if named != 548 {
		t.Fatalf("%d named quer(ies) were seen across %d files; FIVE HUNDRED AND FORTY-EIGHT were "+
			"there when this was pinned (2026-11-20: 111 on 2026-08-24, + T73's three "+
			"admin-password queries, + WL-1's eight branding queries, less OP-10's removed "+
			"PublishLegalDocument, + WL-8's panel brand read, + EM-6's three address queries, "+
			"+ EM-7B's three invitation e-mail queries, + EM-7C's two recovery queries, "+
			"+ the activation tap's two consent queries, + WL-13's two activation brand queries, "+
			"+ API-1's four external-ref queries, + API-1c's five site queries, + API-3's seven key queries, + API-4's five ledger queries, + API-5's four venue queries, + API-6's twenty-seven employee, budget and queue queries, + API-7's two feed reads, + API-7b's three history reads, + API-8's two directory reads, + API-9's eight webhook queries, + API-10's eight delivery and approval queries, + API-11's one tap outcome read and its fix round's plaque lock, + T130's retention sweep, + GRP-1's partner-venue count, + API-4b's suspension read, + M12-13's floor count, + M12-16's verdict count, + M12-21's roll homes, + M12-25's decision count, + M12-24's plaque counters, + M12-17..19's four People reads, + M15-02's four cutoff writes, + M15-05's race check, + M15-07's six settings reads, + M15-06's check-in missing list, + M15-15's claim INSERT, + M15-16's five claim queries and its manual record at the anchor's venue, + M15-18's claim queue, its pending mark and its count, + M14-15's five invitation queries, + M14-16's five membership queries, + T183's seconds-left read, less T187's removed CreateAdminSession, + T197's write-once audit insert and its visibility read, + T258's same-manual-record read, + API-14's two timesheet reads, + issue #37's nineteen OAuth queries and four idempotency grant twins, + its phase 3's three reads, + M16-03's eight device and nonce queries, + M16-07's two nonce-cap statements, + M16-19's five live QR screen queries, + M16-20's screen read, revocation lock and last-seen stamp, + M16-23's eight activation request queries, + M16-45's three shift queries, + M16-43's own claims read, + M16-30/31's six My hours queries, + M16-37's deletion request read, + its repeat lock and repeat check, + Odd shapes' 90-day deletion list, + M17-03's scope reader, + M17-05's twenty-four card queries, + M17-08's unit writer and resolver read, + M17-10's preference read, upsert and unit list, + M17-50's review target, membership and other managers reads, + M17-51's eight link-screen queries, + M17-04's person unit history, its decision banner read, its branch plaque rows and its branch chip reads, + M17-07's unarchive write, + M17-06's nine card "+
			"and directory queries, + M17-14's seven shift plan queries, + M17-16's six Shifts page reads, + M17-22's fourteen leave queries, + M17-23's five roster label queries, + M17-15's ten copy and template queries, + M17-17's two shift editor reads, + M17-25's five leave screen queries, + M17-24's eleven HR settings queries, + M17-29's five void queries, + M17-28's eight dated business day queries, + M17-31's fifteen week lock queries, + M17-32's three parity reads (less M17-34's removed day cutoff read), + M17-34's two Work Hours reads, + M17-35's rejected leave read, + M17-30's located manual record and its active venues read, + M17-38's two overtime reader reads, + M17-40's three Overtime page reads, + m17-batch-bdrows' set read of the business day, + M17-38's locked-weeks read, + M16-63's two retention statements, + M17-43's five employment queries, + M17-53's manual records page and its switch, + M17-47q's queue badge read, + M17-44's shifts read, + M17-45's approved leave page, + M17-47's week lock range, + M17-47's tap week read, + M17-44b's three plan writes and its mark lock, + M17-44b's entry read, + M17-56's three request queries, + M16-51's seventeen staff password queries, + M16-55's three business deletion queries, + Q13-S2's two unarchive staff password writes, + Q13 S6's five anonymisation queries, + Q13 S6b's link deletion, + Q13 S7's two retention action queries, + Q13-S5's twelve business eraser queries). "+
			"Update the number in the same edit that adds or removes a query", named, files)
	}
	if !t.Failed() {
		t.Logf("%d .sql file(s) read, %d named queries, 0 definer calls", files, named)
	}
}

// TestResolverAccess_TheCallSitesAreTheOnesInventoried is the second arm: WHERE the
// raw SQL lives, counted with go/ast rather than trusted.
//
// This is the shape internal/encode uses for retireCallSites and sessionFields, and
// it is tested BOTH WAYS -- a new file naming a resolver fails as surplus, and a
// resolver disappearing from the inventoried file fails as missing.
//
// ⚠️ COUNTED LIMITS, AND THIS ARM HAD NONE WRITTEN UNTIL AN AUDIT ASKED (2026-08-24).
// It matches SIX FIXED FULL NAMES inside string literals, so:
//   - a SPLIT LITERAL defeats it -- fmt.Sprintf("... %stag_by_uid($1) ...",
//     "resolve_") in a new file passes both arms, go build and redline-check.
//     MEASURED end to end.
//   - a definer with a NAME NOT ON THE LIST (a future resolve_venue_by_id) is
//     invisible here, and arm 1 only reads db/queries -- so a new Go file calling it
//     is caught by nothing.
//   - it skips internal/store (generated; its only hits are copied doc comments) and
//     _test.go files.
//
// See the header: this is counted, not closed.
func TestResolverAccess_TheCallSitesAreTheOnesInventoried(t *testing.T) {
	t.Parallel()

	got := map[string][]string{}
	err := filepath.Walk(repoRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := info.Name()
			if base == ".git" || base == "node_modules" || base == ".tools" || (path != repoRoot && isCheckout(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, rerr := filepath.Rel(repoRoot, path)
		if rerr != nil {
			return rerr
		}
		if strings.HasPrefix(rel, "internal/store/") {
			return nil // generated; its only hits are copied doc comments
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return nil
		}
		var found []string
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			for _, name := range []string{
				"resolve_admin_by_email", "resolve_admin_session_by_token_hash",
				"resolve_invite_by_code_hash", "resolve_password_reset_by_token_hash",
				"resolve_session_by_token_hash", "resolve_tag_by_uid",
				// M16-03 (00108): the device resolver, called by hand from internal/db/resolve.go.
				"resolve_app_device_by_id",
				// M16-19 (00111): the three live QR screen resolvers, called by hand from the same file.
				"resolve_live_qr_display_by_id", "resolve_live_qr_display_by_pairing_code_hash",
				"resolve_live_qr_display_by_session_hash",
			} {
				if strings.Contains(lit.Value, name) {
					found = append(found, name)
				}
			}
			return true
		})
		if len(found) > 0 {
			sort.Strings(found)
			got[filepath.ToSlash(rel)] = dedupe(found)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the tree: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("no file names a resolver in a string literal; the scan is not reading the tree")
	}

	for file, want := range resolverCallSites {
		have, ok := got[file]
		if !ok {
			t.Errorf("%s is inventoried as a resolver caller and no longer names one. If the raw "+
				"SQL moved, move this entry with it -- an inventory that describes a tree that "+
				"no longer exists stops being read", file)
			continue
		}
		if strings.Join(have, ",") != strings.Join(want, ",") {
			t.Errorf("%s names %v; the inventory records %v", file, have, want)
		}
	}
	for file, have := range got {
		if _, ok := resolverCallSites[file]; !ok {
			t.Errorf("%s names a SECURITY DEFINER resolver %v and is NOT inventoried. Those "+
				"functions bypass RLS and resolve_tag_by_uid returns the KEK-wrapped key, so a "+
				"second caller is a tenant-isolation and a §4.7 decision, not a refactor",
				file, have)
		}
	}
	// 🔴 THE INVENTORY'S OWN SIZE IS RATCHETED, AND ITS ABSENCE WAS THE FOURTH ESCAPE
	// (audit, 2026-08-24). Measured end to end: a new production file reading the
	// envelope through the definer, plus ONE line in resolverCallSites, and both arms
	// passed while this very Logf printed "2 file(s) name a resolver, all
	// inventoried" -- the gate ENDORSING a second caller that crosses the tenant
	// boundary. No Unicode escape, no split literal; just a line.
	//
	// Round three of this same task closed exactly this hole in keyRefAllowedLines,
	// for exactly this reason ("a visible edit is not a red test", mutation M26), and
	// this list shipped without the lesson. Growing it now costs a SECOND deliberate
	// edit, here, which is where a reviewer is looking.
	//
	// ⚠️ IT CANNOT TELL A LEGITIMATE SECOND CALLER FROM A SMUGGLED ONE. That is a
	// human's judgement and always was; what this removes is the SILENT version.
	if len(resolverCallSites) != 1 {
		t.Errorf("resolverCallSites holds %d entr(ies); ONE was the whole permission when this "+
			"ratchet was set (2026-08-24): internal/db/resolve.go. A second production caller of "+
			"a resolve_* definer reads the KEK-wrapped key AND crosses the tenant boundary "+
			"(tappa_resolver holds BYPASSRLS) -- say which caller, and why, and raise this "+
			"number in the same edit", len(resolverCallSites))
	}
	if !t.Failed() {
		t.Logf("%d file(s) name a resolver, all inventoried; inventory size %d",
			len(got), len(resolverCallSites))
	}
}

func dedupe(in []string) []string {
	out := in[:0:0]
	seen := map[string]bool{}
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// --- helpers -------------------------------------------------------------------

func parseStore(t *testing.T) (map[string]*ast.File, *token.FileSet) {
	t.Helper()
	dir := filepath.Join(repoRoot, storeDir)
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return strings.HasSuffix(fi.Name(), ".go") && !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", dir, err)
	}
	out := map[string]*ast.File{}
	for _, pkg := range pkgs {
		for path, f := range pkg.Files {
			out[filepath.Base(path)] = f
		}
	}
	// 🔴 THE FLOOR IS THE MEASURED NUMBER, NOT A NUMBER BELOW IT (audit, 2026-08-24).
	// It was 15 while the message said "nineteen were there" -- four files of silent
	// slack behind a figure presented as a floor. A floor with slack cannot notice the
	// thing it exists for; if a generated file disappears, that IS the event.
	//
	// 19 -> 20 (2026-10-03, M10 WL-1): db/queries/branding.sql adds branding.sql.go. The
	// eight methods it generates are in storeSurface, and GetTenantLogo is the sixth
	// []byte carrier counted in TestStoreSurface_NoByteCarryingQueryReadsTags.
	// 20 -> 21 (2026-10-14, M11 API-1c): db/queries/sitepunches.sql adds sitepunches.sql.go --
	// four reads of the site's projection, in storeSurface; none carries bytes.
	// 21 -> 22 (2026-10-15, M11 API-3): db/queries/apikeys.sql adds apikeys.sql.go -- seven
	// methods over api_keys and the tenants gate, in storeSurface; none carries bytes.
	// 22 -> 23 (2026-10-15, M11 API-4): db/queries/apiidempotency.sql adds apiidempotency.sql.go --
	// five methods over api_idempotency, in storeSurface; none carries bytes.
	// 23 -> 24 (2026-10-15, M11 API-6): db/queries/invitequeue.sql adds invitequeue.sql.go -- the
	// invitation queue's methods, in storeSurface; none carries bytes, none returns a code or a hash.
	// 24 -> 25 (2026-10-15, M11 API-7): db/queries/punchfeed.sql adds punchfeed.sql.go -- the punch
	// feed's two reads (the head and a page), in storeSurface; none carries bytes. (API-7b adds its
	// three history reads to the same file.)
	// 25 -> 26 (2026-10-15, M11 API-8): db/queries/directory.sql adds directory.sql.go -- the
	// directory's own half (the head and a page), in storeSurface; none carries bytes, none the e-mail.
	// 26 -> 27 (2026-10-15, M11 API-9): db/queries/webhooks.sql adds webhooks.sql.go -- the owner's
	// webhook endpoint (eight methods, in storeSurface). Two carry bytes, both the SEALED signing key
	// of webhook_endpoints (InsertWebhookEndpoint's parameter, GetWebhookEndpointForSigning's row);
	// neither reads tags.
	// 27 -> 28 (2026-10-22, M15-07): db/queries/daycutoff.sql adds daycutoff.sql.go -- the
	// business-day settings screen's reads (six since the review round), in storeSurface; none carries bytes, none reads tags.
	// 28 -> 29 (2026-10-23, M15-15): db/queries/punchclaims.sql adds punchclaims.sql.go -- the claim's
	// INSERT (one method, in storeSurface); it carries no bytes and reads no tags.
	// 29 -> 30 (2026-10-26, M14-15): db/queries/admininvites.sql adds admininvites.sql.go -- the owner's
	// side of an administrator invitation (five methods, in storeSurface); none carries bytes, none reads tags.
	// 30 -> 31 (2026-10-27, M14-16): db/queries/adminmembers.sql adds adminmembers.sql.go -- the owner's
	// side of a business's memberships (five methods, in storeSurface); none carries bytes, none reads tags.
	// (M14's two and M15's one were counted on separate branches; the merge that brought main into M14
	// before Deploy 1 adds them up, 2026-10-27.)
	// 31 -> 32 (2026-11-14, issue #37 phase 1): db/queries/oauth.sql adds oauth.sql.go -- the OAuth
	// codes, grants and tokens (nineteen methods, in storeSurface); none carries bytes, none reads tags.
	// 32 -> 33 (2026-11-14, M16-03, migration 00108): db/queries/appdevices.sql adds appdevices.sql.go --
	// the native app's devices and request nonces (eight methods, in storeSurface). No RESULT carries
	// bytes (the device key goes IN through CreateAppDeviceParams.PublicKey and is never returned --
	// tappa_app cannot SELECT it); none reads tags. (Counted 31 -> 32 on the M16 branch; the merge that
	// brought main's issue #37 into M16 adds them up, 2026-11-18.)
	// 33 -> 34 (2026-11-19, M16-19, migration 00111): db/queries/liveqr.sql adds liveqr.sql.go -- the
	// live QR screens (five methods, in storeSurface). No result carries bytes or a digest (the two
	// digests go IN as strings and are never returned); none reads tags.
	// 34 -> 35 (2026-11-20, M16-23, migration 00115): db/queries/activationrequests.sql adds
	// activationrequests.sql.go -- the manager-approved activation (eight methods, in storeSurface). No
	// result carries bytes or a digest (the consent binding's digest goes IN as a string and is never
	// returned); none reads tags.
	// 35 -> 36 (2026-12-10, M17-03, migration 00122): db/queries/adminscopes.sql adds adminscopes.sql.go --
	// a manager's location scope (one method, ReadAdminScope, in storeSurface). Its result carries a mode
	// and a list of venue ids -- no bytes, no digest; it reads no tags.
	// 36 -> 37 (2026-12-10, M17-05, migrations 00123-00124): db/queries/employeecard.sql adds
	// employeecard.sql.go -- the employee card (twenty-four methods, in storeSurface). No result carries
	// bytes or a digest; none reads tags.
	// 37 -> 38 (2026-12-12, M17-10, migration 00128): db/queries/adminpreferences.sql adds
	// adminpreferences.sql.go -- a panel member's own preferences (three methods, in storeSurface). One
	// result carries bytes: ReadAdminPreference's value, the member's own jsonb preference (a unit's ids or
	// a column map) -- no key, no digest; none reads tags.
	// 38 -> 39 (2026-12-14, M17-51, migration 00135): db/queries/managerlinks.sql adds managerlinks.sql.go -- the
	// owner's link screen (eight methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 39 -> 40 (2026-12-20, M17-14, migrations 00142-00143): db/queries/shifts.sql adds shifts.sql.go -- the shift
	// plan's write path and its live reads (seven methods, in storeSurface). No result carries bytes or a digest;
	// none reads tags.
	// 40 -> 41 (2026-12-21, M17-22, migration 00144): db/queries/leave.sql adds leave.sql.go -- leave's write path
	// and its live reads (twelve methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 41 -> 42 (2026-12-21, M17-24): db/queries/hrsettings.sql adds hrsettings.sql.go -- head office's HR settings
	// screen (eleven methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 42 -> 43 (2026-12-22, M17-29, migration 00147): db/queries/voids.sql adds voids.sql.go -- a record's void (five
	// methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 43 -> 44 (2026-12-22, M17-28, migration 00160, stacked with M17-29 by M17-31's merge): db/queries/businessday.sql
	// adds businessday.sql.go -- the dated business day's narrowed read, histories, appends and person lock (eight
	// methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 44 -> 45 (2026-12-22, M17-31, migrations 00161 and 00162): db/queries/worklock.sql adds worklock.sql.go -- the
	// week lock (fifteen methods, in storeSurface). No result carries bytes or a digest; none reads tags.
	// 45 -> 46 (2026-12-22, M17-32, stacked on M17-31 by M17-34): db/queries/parity.sql adds parity.sql.go -- the parity
	// path's three reads (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 46 -> 47 (2026-12-22, M17-34): db/queries/workhours.sql adds workhours.sql.go -- the grid's two reads (in
	// storeSurface). No result carries bytes or a digest; none reads tags.
	// 47 -> 48 (2026-12-23, M17-38, the overtime reader): db/queries/overtime.sql adds overtime.sql.go -- the reader's
	// two reads (in storeSurface). No result carries bytes or a digest; none reads tags. (M17-40's overtimepage.sql
	// is counted on its own branch.)
	// 48 -> 49 (2026-12-23, M17-40, the Overtime page): db/queries/overtimepage.sql adds overtimepage.sql.go -- the
	// page's two row reads (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 49 -> 50 (2026-12-24, M16-63, Q13's preparation): db/queries/retention.sql adds retention.sql.go -- the retention
	// dry run's read-only mark and count (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 50 -> 51 (2026-12-25, M17-53, the manual records' read): db/queries/manualrecords.sql adds manualrecords.sql.go --
	// the page read (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 51 -> 52 (2026-12-25, M17-44, the shift plan's read): db/queries/apishifts.sql adds apishifts.sql.go -- the
	// page read (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 52 -> 53 (2026-12-26, M16-51, Q13-S2, migration 00182; written 2026-11-28 as 00118): db/queries/staffpasswords.sql adds
	// staffpasswords.sql.go -- the staff app password and its link (fourteen methods, in storeSurface). No
	// result carries bytes or a secret's hash (the token's HMAC and the bcrypt hash go IN as strings and are
	// never returned -- tappa_app cannot read the stored hash); none reads tags.
	// 53 -> 54 (2026-12-26, M16-55, Q13-S2, migration 00185; written 2026-11-30 as 00121): db/queries/businessdeletion.sql adds
	// businessdeletion.sql.go -- the owner's request to delete the business (three methods, in storeSurface).
	// No result carries bytes or a digest (confirm_to goes IN as text and is never returned); none reads tags.
	// 54 -> 55 (2026-12-26, Q13 S6, the panel's anonymisation): db/queries/anonymise.sql adds anonymise.sql.go -- the
	// lock and the two clearing writes (in storeSurface). No result carries bytes or a digest; none reads tags.
	// 55 -> 56 (2026-12-27, Q13-S5, the business eraser): db/queries/businesserase.sql adds businesserase.sql.go -- the
	// eraser's eleven statements (in storeSurface). No result carries bytes or a digest (ids, a status, counts); none
	// reads tags.
	if len(out) != 56 {
		t.Fatalf("parsed %d file(s) under %s; FIFTY-SIX were generated when this floor was last set "+
			"(2026-12-27). If sqlc genuinely emits a different number now, change this number "+
			"in the same edit and say why -- do not widen it", len(out), storeDir)
	}
	return out, fset
}

// exprString renders a field's type the way it is written in the source.
func exprString(fset *token.FileSet, e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		return "*" + exprString(fset, v.X)
	case *ast.SelectorExpr:
		return exprString(fset, v.X) + "." + v.Sel.Name
	case *ast.ArrayType:
		if v.Len == nil {
			return "[]" + exprString(fset, v.Elt)
		}
		return "[N]" + exprString(fset, v.Elt)
	case *ast.MapType:
		return "map[" + exprString(fset, v.Key) + "]" + exprString(fset, v.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.StructType:
		return "struct{...}"
	case *ast.ChanType:
		return "chan"
	case *ast.FuncType:
		return "func"
	default:
		return fmt.Sprintf("%T", e)
	}
}
