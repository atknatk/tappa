package handler

import (
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/qrcode"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The WALL PLAQUES half of the locations section — M6-06 PHASE B. Its writes
// are plaqueactions.go.
//
// 🔴 THE PANEL CANNOT CREATE A PLAQUE AND THIS FILE IS BUILT AROUND THAT (user
// decision, 2026-08-08: the inventory model). Tappa encodes a plaque, wraps its
// AES key under the KEK and LOADS the row; the panel's whole vocabulary is list,
// read, BIND, UN-BIND and RETIRE — never CREATE and never DELETE. There is no "add a
// plaque" control here, no route for one, and no handler in this file that reaches
// a loading statement.
//
// ⚠️ THE LAST CLAUSE USED TO READ "and no query behind it — db/queries/tags.sql
// ships no INSERT", WHICH IS NO LONGER TRUE (M8-05 FAZ B2c-2a, 2026-08-24). That
// file now carries InsertUnassigned, the encode endpoint's loader, which connects
// as tappa_app because ADR 0017 §3.1 leaves it no choice. The panel rule is
// unchanged and is now stated as what it is — a claim about THIS FILE's routes —
// rather than as a claim about a file it does not own.
//
// 🔴 AND THAT FILE NOW EXISTS: plaqueencode.go, THREE ROUTES UNDER /admin (M8-05 FAZ
// B2c-2b, 2026-08-24). So "the panel cannot create a plaque" is narrower than it
// reads and the narrowing belongs here, beside the sentence: the same PROCESS, behind
// the same panel session, does create plaques — over an APDU relay, one physical chip
// at a time. What is still true of THIS file is the vocabulary: nothing here lists,
// offers or reaches a create. THREE audit actions can appear on the plaque card when a
// round runs — plaque.loaded and plaque.encoded on the ordinary path, and
// plaque.unmarked when the marking failed after the chip was already personalised —
// and all three have words in plaqueActionWords below. ⚠️ THIS SENTENCE SAID "TWO"
// TWELVE LINES ABOVE THE HUNK THAT ADDED THE THIRD, and shipped that way through one
// audit (found on the ninth): ListPlaqueHistory filters on action LIKE 'plaque.%', so
// the card's contents are not a list anybody maintains here — counting them in prose
// is a claim about a query. internal/encode/rows.go says why the constants are
// declared in internal/domain/tenant rather than in that package.
//
// 🔴 §4.7 — NO KEY PASSES THROUGH THIS FILE, AND THE WALL IS A TYPE RATHER THAN A
// HABIT — AND AS OF 2026-08-24 THE LOAD-BEARING HALF IS A PRIVILEGE, NOT A TYPE.
// tenant.Plaque has no []byte field and the view models have none, which stops a key
// being CARRIED; migration 00022 stops it being read DIRECTLY, by revoking SELECT on
// tags.aes_key_ref from tappa_app.
//
// ⚠️ "DIRECTLY" IS LOAD-BEARING (audit, 2026-08-24): resolve_tag_by_uid still returns
// the column to any caller with EXECUTE, and the tap path cannot do without it.
// ⚠️ NO MECHANISM IS IN FORCE ON THAT PATH TODAY -- but one EXISTS and was not taken
// (a separate role holding EXECUTE on the resolver; measured). Two earlier versions of
// this line were both too strong: one said an inventory bounds the path, the other
// that nothing mechanical could. It is a COUNTED gap;
// cmd/tappa/storekeyshape_test.go's header names four escapes and the deferred option.
//
// ⚠️ AND THE RENDER-SIDE TEST IS NOT THE OTHER END OF THIS. The section test that
// greps the rendered bytes for `aes_key_ref`, `kek` and `envelope`
// -- but it renders from a FAKE Plaques source, so it can only ever prove
// that the TEMPLATE adds nothing. It is structurally unable to see a real leak, and an
// earlier version of this comment leaned on it as though it could.
//
// ⚠️ BOTH HALVES ARE NEEDED AND THE STATIC ONE WAS OVER-TRUSTED. This comment used to
// say no shipped tag query "RETURNS aes_key_ref ... pinned against the generated
// internal/store types". A security audit showed a value can return WITHOUT the
// generated type changing (`to_jsonb(g)::text AS status` is byte-identical), so the
// pin is defence in depth and the privilege is the wall.
// (⚠️ the SQL half permits the column in ONE named INSERT, because ADR 0017 §5.1
// step 3 must write it; the direction is what that rule is about.) The card's "encoded/pending"
// criterion is answered by a WORD derived from tags.encoded_at and the wall —
// keyStateOf below is the only thing that produces it, and it reads nothing about
// cryptography. What that word IS and IS NOT backed by is written at
// components/plaqueview.go and in internal/domain/tenant/plaque.go; the short
// version is that encoded_at is the step-9 stamp of the encode round (ADR 0017
// §5.1), the ONLY record that the chip took its keys, and NOTHING checks that the
// stored envelope is well formed (backlog T7). ⚠️ Until M10 F0-6 (2026-09-25) the
// word was derived from the row's mere existence, and incident A-1 is what that
// cost: a half-encoded plaque read "Encoded", was mounted, and refused every tap.
//
// 🔴 THE TENANT IS NEVER AN INPUT (§4.5). It comes from httpx.AdminOf(r), which
// the Protect chain resolved from a signed session cookie against the database.
// What a client contributes is a plaque UID — and a uid is a GLOBAL primary key, so
// the tenant predicate on GetTagForTenant is doing real work rather than
// decorating: without it a manager could read another business's plaque by typing a
// uid they read off a wall in another building.
//
// 🔴 §4.6 — A FAILED READ IS AN ERROR, NEVER AN EMPTY LIST. "This business has no
// plaques" is a claim, and a timeout is not evidence for it. PlaquesQueried gates
// every empty state and is set only after the database answered.

// The POST routes this half mounts, built from the section's own URL — the rule
// venueSaveHref already follows, so a form cannot post to a path nothing mounts.
var (
	plaqueMountHref   = locationsHref + "/plaque/mount"
	plaqueReplaceHref = locationsHref + "/plaque/replace"
	plaqueUnmountHref = locationsHref + "/plaque/unmount"
)

// plaqueActWords are the acknowledgement words and the audit action each one must
// be verified against.
//
// 🔴 EACH WORD POINTS AT A DIFFERENT ACTION, AND THAT IS THE WHOLE MECHANISM. A
// replace writes BOTH plaque.retired (for the old uid) and plaque.mounted (for the
// new one); a plain mount writes only plaque.mounted. Verifying "replaced" against
// plaque.mounted would therefore print "Plaque replaced" after a mere mount — the
// M6-04 defect (a URL claiming something that did not happen) in a new costume. So
// "plaque-replaced" is checked against plaque.RETIRED, which only a replacement
// writes, and the id in the address is the RETIRED plaque's.
var plaqueActWords = map[string]string{
	"plaque-mounted":  tenant.ActionPlaqueMounted,
	"plaque-replaced": tenant.ActionPlaqueRetired,
	// The un-mount writes its own action, so this word cannot be printed after a
	// mount or a replacement either.
	"plaque-unmounted": tenant.ActionPlaqueUnmounted,
}

// maxPlaqueBody is the ceiling on a plaque POST's body.
//
// IT IS SMALLER THAN maxVenueBody BECAUSE THE FORM IS SMALLER: two uids, or a uid
// and a venue id. A bare ParseForm would inherit net/http's 10 MB, and a valid
// session may spend adminSessionLimit requests per window — the argument
// maxVenueBody makes at length.
const maxPlaqueBody = 4 << 10

// locationsPlaques reads the plaque side of the section.
//
// IT IS A SEPARATE READ FROM THE VENUES because they are separate domains objects
// with separate failure modes, and §4.6 wants the manager told WHICH read failed.
func (a *AdminAuth) locationsPlaques(r *http.Request, view permission.View) (tenant.PlaqueScreen, error) {
	return a.plaques.Screen(r.Context(), httpx.AdminOf(r).TenantID(), view)
}

// fillPlaques puts the plaque lists that belong to no venue on the page, the counts
// and the cap notice on the view.
//
// 🔴 A PLAQUE AT A VENUE THE PAGE LISTS IS SHOWN IN THAT VENUE'S DETAIL (M12-34), in
// service or not -- venuePlaques reads it there. What stays here are the plaques no
// venue on the page can show: the box, a plaque on a wall at a venue past the list's
// cap, and a plaque out of service with no such venue. The SQL order (ListTagsForTenant:
// `location_id NULLS FIRST, uid`) is still the tiebreaker everywhere.
func fillPlaques(v *pages.LocationsView, screen tenant.PlaqueScreen, venues tenant.VenueScreen, zone *time.Location) {
	names := venueNames(venues)
	for _, p := range screen.Plaques {
		if p.OnAWall() {
			v.OnWalls++
		}
		if p.LocationID != nil && !p.InStock() {
			if _, listed := names[*p.LocationID]; listed {
				continue
			}
		}
		row := plaqueRowView(p, names, zone)
		switch {
		case p.InStock():
			v.Stock = append(v.Stock, row)
			// The same three predicates plaqueCardOf applies before it offers a mount
			// form (and AssignTagToLocation applies before it binds).
			if p.Encoded() && p.Changeable() {
				v.MountableStock++
			}
		case p.OnAWall():
			v.Elsewhere = append(v.Elsewhere, row)
		default:
			v.OutOfService = append(v.OutOfService, row)
		}
	}
	// OUT OF SERVICE READS NEWEST FIRST. "What came off the wall lately" is the
	// question this list answers; a plaque with no retirement stamp (a `lost` one
	// that was never retired) sorts after the stamped ones rather than before.
	sortNewestRetirementFirst(v.OutOfService)
	v.PlaquesQueried = true
	v.PlaquesCapped = screen.Capped
	v.PlaqueLimit = strconv.Itoa(len(screen.Plaques))
	v.PlaquesLoaded = len(screen.Plaques)
}

// sortNewestRetirementFirst orders plaques out of service by when they came off the
// wall, newest first; RetiredAt is the rendered stamp, "" for none, which sorts last.
func sortNewestRetirementFirst(rows []components.PlaqueRowView) {
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].RetiredAt > rows[j].RetiredAt
	})
}

// venueOnWall counts each venue's plaques in service, for the venue cards.
func venueOnWall(screen tenant.PlaqueScreen) map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	for _, p := range screen.Plaques {
		if p.OnAWall() && p.LocationID != nil {
			out[*p.LocationID]++
		}
	}
	return out
}

// venuePlaques are one venue's plaques that are not in stock, for its detail: those in
// service first, in the query's order, then those out of service, newest retirement
// first. The first in service whose real code can be made is the one drawn.
func (a *AdminAuth) venuePlaques(d *components.VenueDetailView, screen tenant.PlaqueScreen, venues tenant.VenueScreen, venueID uuid.UUID) {
	names := venueNames(venues)
	var out []components.PlaqueRowView
	for _, p := range screen.Plaques {
		if p.InStock() || p.LocationID == nil || *p.LocationID != venueID {
			continue
		}
		row := plaqueRowView(p, names, screen.Zone)
		if p.OnAWall() {
			d.Plaques = append(d.Plaques, row)
			if d.Drawing == nil {
				d.Drawing = plaqueDrawingOf(a.log, a.plaqueTapBase, p)
			}
			continue
		}
		out = append(out, row)
	}
	sortNewestRetirementFirst(out)
	d.OutOfService = len(out)
	d.Plaques = append(d.Plaques, out...)
}

// venueNames maps a venue id onto the name the page prints.
//
// ⚠️ THE VENUE LIST IS CAPPED (venuePageLimit) AND THE PLAQUE LIST IS NOT KEYED TO
// IT, so a plaque mounted at a venue past the ceiling resolves to "". That is a
// THIRD state, not the stock one, and PlaqueRowView.VenueUnknown carries it —
// components/plaque.templ then prints "Venue could not be read", which is the
// treatment VenueRow already gives a missed department join.
//
// ⚠️ AN EARLIER VERSION OF THIS COMMENT CLAIMED THE TEMPLATE ALREADY DID THAT AND
// IT DID NOT: the only else-branch was "Not mounted yet", so a plaque ON A WALL was
// rendered as stock inside the "Plaques on the wall" list. Measured 2026-08-08: the
// largest tenant has 9 venues against a ceiling of 200, so nobody meets it — but a
// sentence describing behaviour the code does not have is the class this task keeps
// paying for, so the behaviour was added rather than the sentence softened.
func venueNames(screen tenant.VenueScreen) map[uuid.UUID]string {
	out := make(map[uuid.UUID]string, len(screen.Venues))
	for _, v := range screen.Venues {
		out[v.ID] = v.Name
	}
	return out
}

// plaqueRowView renders one plaque for the docket.
func plaqueRowView(p tenant.Plaque, names map[uuid.UUID]string, zone *time.Location) components.PlaqueRowView {
	row := components.PlaqueRowView{
		UID:        p.UID,
		Status:     plaqueStatusWord(p.Status),
		Counter:    strconv.FormatInt(int64(p.LastCtr), 10),
		LastSeen:   plaqueStamp(p.LastSeen, zone),
		KeyState:   keyStateOf(p),
		KeyAlert:   keyAlertOf(p),
		Replaces:   p.Replaces,
		ReplacedBy: p.ReplacedBy,
		RetiredAt:  plaqueStamp(p.RetiredAt, zone),
		Loaded:     plaqueStamp(&p.CreatedAt, zone),
		Frozen:     !p.Changeable(),
		// 🔴 THE LINK CARRIES THE ROW'S OWN SPELLING, AND THE LOOKUP PRESERVES IT
		// (tenant.PlaqueRef). Those two facts are ONE mechanism: `tags.uid` is char(14)
		// and case-sensitive, so a link built from the stored value and a lookup that
		// folded case would disagree — which is exactly what was measured happening, on
		// a row this very list had printed.
		OpenHref: locationsHref + "?plaque=" + p.UID,
	}
	if p.LocationID != nil {
		row.Venue = names[*p.LocationID]
		// MOUNTED BUT UNNAMED IS ITS OWN STATE. The venue list is capped and the
		// plaque list is not keyed to it, so a name can be missing for a plaque that
		// is very much on a wall; the template says which of the two it is.
		row.VenueUnknown = row.Venue == ""
	}
	return row
}

// plaqueStatusWord turns the column's vocabulary into the manager's.
//
// 🔴 THE DEFAULT IS A SAFE WORD, NOT THE RAW VALUE, AND IT IS FAIL-CLOSED. The
// status set is a schema CHECK (00004 + 00013) and it has GROWN once already —
// `unassigned` arrived in 00013 and a deny-list in the policy engine did not see
// it, which is the defect that round closed. A fifth value would reach this screen
// as "Not in service", which offers no action, rather than as a raw column value
// rendered as if the panel understood it.
func plaqueStatusWord(status string) string {
	switch status {
	case tenant.PlaqueActive:
		return "In service"
	case tenant.PlaqueUnassigned:
		return "In stock"
	case tenant.PlaqueRetired:
		return "Retired"
	case tenant.PlaqueLost:
		return "Reported lost"
	default:
		return "Not in service"
	}
}

// keyStateOf is the M6-06 card's "encoded/pending" criterion, and it is the ONLY
// thing on this screen that says anything about a plaque's key.
//
// 🔴 IT READS NO KEY. It reads tags.encoded_at — the stamp ADR 0017 §5.1 step 9
// writes once the chip took its keys — and whether the plaque has a wall. "Pending"
// means pending a WALL, which is what the inventory model made representable (00013
// part 3: pending = location_id IS NULL).
//
// 🔴 THE WORD "ENCODED" USED TO BE LICENSED BY THE ROW'S EXISTENCE AND THAT WAS
// INCIDENT A-1 (M10 F0-6, 2026-09-25). The argument read "aes_key_ref is NOT NULL and
// only Tappa's loader writes rows, so a row that exists is a plaque somebody encoded"
// — and M8-05's encode endpoint writes the row at step 3, BEFORE touching the chip.
// A round that died there left a row this function called "Encoded by Taptime —
// pending a wall"; it was mounted at Rusty Bar and refused 12 taps out of 12. The
// value set is still CLOSED (the view-model test pins it): two sentences for a
// recorded encode, one for every unrecorded one.
//
// ⚠️ THE UNRECORDED SENTENCE MAKES NO CLAIM ABOUT TAPS, AND THAT IS A CORRECTION
// (second round, 2026-09-25). The first version said "every tap on it is rejected"
// for a plaque on a wall, and "a tap on it would be rejected" for one in the box.
// Neither is derivable from the row: a round whose chip WAS personalised and whose
// marking failed (plaque.unmarked — its trail line says "do not re-encode") has a
// working chip and the same NULL, and so does a round that died after step 7 and
// before step 9 — taps on those VERIFY. Rusty Bar's shape (91AE at WriteData, the
// row's key never reached the chip) cannot be told apart from them in the database
// today. What IS true of every one of them is what the row says: the encode was not
// recorded as finished, and the mount refuses it. The sentence says exactly that.
//
// ⚠️ WHAT IT DOES NOT CLAIM, stated because a word that overclaims is worse than no
// word: nothing here verifies the stored envelope is the well-formed 44-byte KEK
// wrapping. This screen cannot check it — checking would mean SELECTing the column,
// which is exactly what §4.7 forbids here — so the gap is backlog T7's and it needs a
// schema CHECK, not a screen.
//
// 🔴 AND THE COST OF THAT GAP IS BIGGER THAN A BAD WORD ON A CARD — measured by a
// security audit, 2026-08-10, on a row whose aes_key_ref is the 2-byte test
// placeholder: the card says "Encoded by Tappa", and an NFC tap on that plaque
// answers 500 with NO ROW WRITTEN to `transactions` (the chip counter stays where it
// was). That is a §4.6 loss on the tap path — the refusal leaves no trace — and it is
// NOT this panel's defect: the panel cannot create such a row (db/queries ships no
// INSERT over `tags`) and cannot repair one. It is recorded here because this is
// where the misleading WORD is produced, so whoever fixes T7 finds the whole cost in
// one place.
func keyStateOf(p tenant.Plaque) string {
	switch {
	case p.Encoded() && p.InStock():
		return "Encoded by Taptime — pending a wall"
	case p.Encoded():
		return "Encoded by Taptime"
	default:
		return "Encoding not recorded as finished"
	}
}

// keyAlertOf decides whether the docket carries a banner about an encode that was
// not recorded as finished, and which one: "stock", "wall", or "" for none.
//
// 🔴 TWO BANNERS BECAUSE THE TWO STATES ASK FOR DIFFERENT ACTS (M10 F0-6). An
// unrecorded plaque in the BOX costs a spare: the mount control is withheld and the
// statement would refuse it anyway — a warning (saffron). An unrecorded plaque ON A
// WALL — Rusty Bar's shape, which predates the gate and which no gate can reach back
// and undo — is serving a door it should not be on, and the act that fixes it is a
// replacement: components.ToneAlert, the brand's "a refusal or a danger" tone.
//
// ⚠️ THE FIRST VERSION JUSTIFIED THE ALERT TONE WITH "every tap there is rejected at
// the SUN check", and that was not derivable from the row (see keyStateOf): the
// same NULL covers a personalised chip whose marking failed, on which taps verify.
// The tone is argued from the rule the row breaks, not from a verdict it cannot see.
//
// A retired or lost plaque gets none: it serves no door and has no act left, so a
// banner would be an alarm with nothing to do about it. keyStateOf still says what
// it is.
func keyAlertOf(p tenant.Plaque) string {
	switch {
	case p.Encoded():
		return ""
	case p.InStock():
		return "stock"
	case p.OnAWall():
		return "wall"
	default:
		return ""
	}
}

// plaqueStamp renders an instant in the tenant's zone, or "" for none.
//
// nil IS "" AND "" IS RENDERED AS WORDS BY THE TEMPLATE. A zero time.Time would be
// orderable and formattable and would print 1 January year one, which is the exact
// mistake the pointer exists to make unavailable (the data layer's own lesson at
// ListTagLastSeen).
func plaqueStamp(t *time.Time, zone *time.Location) string {
	if t == nil {
		return ""
	}
	if zone == nil {
		zone = time.UTC
	}
	return t.In(zone).Format("2 Jan 2006 15:04")
}

// plaqueCard builds the card for ?plaque=<uid>, or nil.
//
// 🔴 IT IS THE THIRD CARD ON THIS SECTION AND AT MOST ONE IS EVER OPEN. venueForms
// takes ?venue= first and ?department= second; this runs only when neither opened
// anything, so the precedence is explicit rather than emergent.
//
// A REAL READ FAILURE IS AN ERROR, NOT A SENTENCE (§4.6). It is returned so the
// caller renders a problem page: "we could not find that plaque" would be a claim
// about the business built on a database that did not answer.
//
// The plaque it opened is returned beside the card: its venue is the one the page's
// detail then shows, with the card inside it (M12-34).
func (a *AdminAuth) plaqueCard(w http.ResponseWriter, r *http.Request, screen tenant.PlaqueScreen, venues tenant.VenueScreen, zone *time.Location) (*components.PlaqueFormView, tenant.Plaque, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("plaque"))
	if raw == "" {
		return nil, tenant.Plaque{}, nil
	}
	// 🔴 PlaqueRef, NOT PlaqueUID: THIS IS A LOOKUP AND THE COLUMN IS CASE-SENSITIVE.
	// The first version of this line upper-cased, and it was measured answering "that
	// plaque id is not one of this business's" about a row the same page had just
	// listed — because `tags.uid` is char(14) and the table still holds 18 010
	// lower-case rows that predate 00013. A screen that lists a row it cannot open is
	// the defect this section spent four rounds closing.
	uid, err := tenant.PlaqueRef(raw)
	if err != nil {
		// Not a plaque id: nothing was looked up, and the section's own sentence
		// covers it — the "unreadable" / "unknown" distinction unresolvedCardProblem
		// makes for venues.
		return nil, tenant.Plaque{}, nil
	}
	p, found, err := a.plaqueByUID(r, uid, screen)
	switch {
	case err != nil:
		return nil, tenant.Plaque{}, err
	case !found:
		return nil, tenant.Plaque{}, nil
	}
	f := plaqueCardOf(p, screen, venues, zone)
	// 🔴 THE TRAIL IS READ ONLY FOR THE OPEN CARD, never for the list. It is one
	// bounded query for one plaque, and putting it on every row would pay for it
	// N times to answer a question a manager asks about ONE door — the same
	// measurement that moved phase A's reference count off the venue list.
	trail, err := a.plaques.History(r.Context(), httpx.AdminOf(r).TenantID(), p.UID)
	if err != nil {
		// §4.6: OUR read failed, and "nothing has been done to this plaque" is a claim.
		return nil, tenant.Plaque{}, err
	}
	f.Trail = plaqueTrailView(trail, zone)
	// 🔴 THE REPLACEMENT IS CONFIRMED, AND THE CARD *IS* THE WARNING.
	//
	// Phase A's removals use a two-step shape — a link to ?confirm=remove, which mints
	// and arms a one-click button — because there is nothing else on that card to
	// decide. A replacement already requires a CHOICE (which spare goes on the wall),
	// so a second step would either throw the choice away or add a screen to an act
	// the card budgets 30 seconds for. Minting on THIS GET keeps the property the
	// mechanism actually buys, stated at deactivateconfirm.go: reaching the
	// irreversible write implies the server RENDERED the warning, in response to a
	// request for it, for THIS person, in THIS session, inside the window.
	//
	// THIS MINT HAPPENS ON A GET, outside the Origin gate, and since backlog T14 behind
	// mintGate instead (fetchsite.go): a ?plaque= or ?confirm=unmount navigation another
	// site started is refused before the card is built, so it arms nothing. The POST
	// that spends the value is still Origin-gated.
	//
	// 🔴 A FAILURE TO MINT SUPPRESSES THE CONTROL RATHER THAN SHIPPING A DEAD BUTTON —
	// removalView's rule. A form whose POST can only be refused is the defect this
	// card exists to avoid.
	// 🔴 THE SECOND STEP OF THE UN-MOUNT, AND IT REPLACES THE FIRST CARD RATHER THAN
	// SITTING BESIDE IT. Exactly one confirmation is minted per render (the cookie is
	// one per browser), so asking for the un-mount warning withdraws the replacement
	// form for that render — phase A's two-step shape, applied where it is needed.
	// ⚠️ THE STEP IS REACHABLE ONLY WHERE THE LINK TO IT IS OFFERED (M10 F0-6): the
	// card withholds the un-mount link from a plaque whose encode was not recorded, and
	// a typed ?confirm=unmount must not arm what the card declined to offer.
	if f.Mode == "onwall" && f.UnmountHref != "" && r.URL.Query().Get("confirm") == "unmount" {
		f.Mode = "unmount"
		f.Action = plaqueUnmountHref
		f.Successors = nil
		f.Blocked = ""
		f.Submit = "Take it off the wall"
	}

	// 🔴 AT MOST ONE CONFIRMATION IS MINTED PER RENDER, and the switch is exhaustive
	// rather than a chain of ifs so that a fourth mode cannot inherit whichever arm
	// happened to be last. The un-mount LINK carries no token — only the FORM behind
	// it does — so a card offering a link and a form arms exactly the form.
	var action string
	switch {
	case f.Mode == "unmount":
		action = confirmActionUnmountPlaque
	case f.Mode == "onwall" && f.Action != "":
		action = confirmActionReplacePlaque
	}
	if action != "" {
		token, err := a.setConfirmation(w, r, action, p.UID)
		if err != nil {
			a.log.Error("panel: could not mint the plaque confirmation",
				"err", err, "action", action)
			// A FAILURE TO MINT SUPPRESSES THE CONTROL RATHER THAN SHIPPING A DEAD
			// BUTTON — removalView's rule. The un-mount link survives, because it leads
			// to another GET rather than to a write.
			f.Mode = ""
			f.Action = ""
			f.Successors = nil
			f.Blocked = "We could not prepare that just now. Try again in a moment."
			return &f, p, nil
		}
		f.ConfirmField = confirmField
		f.ConfirmToken = token
	}
	return &f, p, nil
}

// plaqueByUID answers from the page's own list first and falls back to the
// tenant-scoped by-uid read for a row past the ceiling — venueByID's rule, and for
// the reason venueForms states: a row past the cap is not a row that stopped
// existing.
func (a *AdminAuth) plaqueByUID(r *http.Request, uid string, screen tenant.PlaqueScreen) (tenant.Plaque, bool, error) {
	for _, p := range screen.Plaques {
		if p.UID == uid {
			return p, true, nil
		}
	}
	// A BRANCH MANAGER'S PAGE LISTS EVERY ROW OF ITS VIEW (M17-04): a row the list did not hold is another branch's
	// and is answered as one that does not exist -- the by-id read below is head office's (a row past the cap).
	if !a.headOffice(r) {
		return tenant.Plaque{}, false, nil
	}
	p, err := a.plaques.Plaque(r.Context(), httpx.AdminOf(r).TenantID(), uid)
	switch {
	case err == nil:
		return p, true, nil
	case errors.Is(err, tenant.ErrUnknownPlaque), errors.Is(err, tenant.ErrPlaqueUID):
		return tenant.Plaque{}, false, nil
	default:
		return tenant.Plaque{}, false, err
	}
}

// plaqueCardOf decides which state the card is in — the Mode values are enumerated
// at components.PlaqueFormView.Mode, which is the one place they are listed.
//
// 🔴 A CONTROL IS OFFERED ONLY WHERE THE SERVER WOULD ACCEPT THE PRESS. Every arm
// that cannot lead to a write says WHY in a sentence instead — the property
// TestLocationsSection_OffersNoActionTheServerWouldRefuse holds for the department
// form and this file's tests hold for plaques. The order of the arms is the order
// of the refusals: what the DATABASE will not accept first, then what the BUSINESS
// does not have.
func plaqueCardOf(p tenant.Plaque, screen tenant.PlaqueScreen, venues tenant.VenueScreen, zone *time.Location) components.PlaqueFormView {
	f := components.PlaqueFormView{
		Heading:   p.UID,
		CloseHref: locationsHref,
		Plaque:    plaqueRowView(p, venueNames(venues), zone),
	}
	switch {
	case !p.Changeable():
		// The frozen development residue (00013's NOT VALID constraint). The row's own
		// banner already carries the warning; this is why there is no control.
		f.Blocked = "This plaque cannot be changed, so it cannot be mounted or replaced."
	case p.InStock() && !p.Encoded():
		// 🔴 M10 F0-6 / INCIDENT A-1. AssignTagToLocation refuses a row with no
		// encoded_at in its own WHERE, so a mount form here could only fail — and before
		// the gate existed it did not fail, it mounted a plaque whose key the chip never
		// received. The card says why instead of offering the control.
		//
		// ⚠️ SHORT ON PURPOSE (second round): the row's own banner above already says
		// why and what to do instead. Repeating the reason here put the same clause on
		// one card four times — skill tappa-brand's "readable in three seconds" is lost
		// by the third copy.
		f.Blocked = "No mount is offered for this plaque."
	case p.InStock():
		options := venueOptionViews(venues.Venues)
		if len(options) == 0 {
			f.Blocked = "Add a venue first — a plaque is mounted at an entrance, and this business has none yet."
			break
		}
		f.Mode = "mount"
		f.Action = plaqueMountHref
		f.Venues = options
		f.Submit = "Mount this plaque"
	case p.OnAWall():
		// 🔴 TAKING IT DOWN IS ALWAYS ON OFFER FOR A MOUNTED PLAQUE, and that is the
		// repair for a defect an audit measured: a plaque put on the WRONG door could
		// not be moved, could not go back to stock, and with no spare in the box this
		// card offered nothing at all — while every tap there was judged against the
		// wrong venue's IP and coordinate (§5 row 7, the approval queue).
		//
		// ⚠️ EXCEPT FOR A PLAQUE WHOSE ENCODE WAS NOT RECORDED AS FINISHED (M10 F0-6), and the
		// reason is the sentence the link carries: "it goes back into stock, ready to
		// mount where it belongs". For Rusty Bar's shape that is false — back in stock
		// it is a plaque the bind refuses, because its encoding was not recorded as
		// finished. Whether taps on it verify is NOT knowable from the row (the same
		// NULL covers a personalised chip whose marking failed — see keyStateOf), so
		// the card makes no claim about the door either way; the act that settles it
		// is a replacement with a freshly encoded plaque, below.
		if p.Encoded() {
			f.UnmountHref = locationsHref + "?plaque=" + p.UID + "&confirm=unmount"
		}
		spares := stockOptions(screen, p.UID)
		if len(spares) == 0 {
			f.Mode = "onwall"
			if !p.Encoded() {
				f.Blocked = "There is no encoded spare plaque in stock to replace it with. " +
					"Once a new plaque has been encoded it appears in stock — then replace this one."
				break
			}
			// ⚠️ AND THE SENTENCE NO LONGER ENDS AT "ask us for one". A manager whose
			// plaque is on the wrong door does not need a spare — they need it off the
			// wall — and the old copy sent them to us for a thing they already had.
			// "encoded" was added by M10 F0-6: a stock plaque whose encoding never
			// finished is listed in stock but is not a spare, and "no spare in stock"
			// above a stock list with one in it would read as a contradiction.
			f.Blocked = "There is no encoded spare plaque in stock to swap this one for. " +
				"If it is simply on the wrong door, take it off the wall below and mount " +
				"it where it belongs — that costs no spare."
			break
		}
		f.Mode = "onwall"
		f.Action = plaqueReplaceHref
		f.Successors = spares
		f.Submit = "Replace this plaque"
	default:
		f.Blocked = "This plaque is out of service. Its record is kept — the taps it took still point at it — but it cannot go back on a wall."
	}
	return f
}

// stockOptions is the spare plaques a replacement may choose from.
//
// IT EXCLUDES THE PLAQUE BEING REPLACED, which cannot be in stock anyway (it is
// `active`) — the filter is there so that a future status change cannot make the
// card offer a plaque as its own successor. The domain refuses that with
// ErrSamePlaque; this is the courtesy.
//
// A FROZEN ROW IS NOT OFFERED. The database would refuse the write with 23514, and
// a control that leads to a refusal is the defect this section has spent four
// review rounds closing.
//
// NOR IS A PLAQUE WHOSE ENCODE WAS NOT RECORDED AS FINISHED (M10 F0-6): AssignTagToLocation
// refuses it, and the refusal would roll the whole replacement back — so offering it
// would be a dropdown entry that can only fail.
func stockOptions(screen tenant.PlaqueScreen, exclude string) []components.OptionView {
	out := make([]components.OptionView, 0, len(screen.Plaques))
	for _, p := range screen.Plaques {
		if !p.InStock() || !p.Changeable() || !p.Encoded() || p.UID == exclude {
			continue
		}
		out = append(out, components.OptionView{Value: p.UID, Label: p.UID})
	}
	return out
}

// plaqueActionWords is the ONE place a trail action becomes a manager's word.
//
// 🔴 IT IS A MAP WITH A DERIVED COMPLETENESS CHECK, NOT A switch, AND THAT IS THE
// SIXTH TIME THIS TASK HAS PAID FOR A HAND-MAINTAINED LIST. The switch it replaces
// named two actions; the same change set added a THIRD (plaque.unmounted) and the
// panel printed the raw database word at a manager —
// "plaque.unmounted 10 Aug 2026 02:17 · E2E Owner" — while three comments claimed the
// render layer turned it into a sentence. The others in this family: a guardrail
// deny-list that missed a fourth tag status, a §4.7 scan of seven forbidden words, a
// type wall built as a deny-list, and a hand-counted vocabulary slice.
//
// TestPlaqueTrail_NamesEveryActionTheDOMAINCanWrite derives the action set from
// internal/domain/tenant's own const block with go/ast and fails on any value that
// is missing here. So the list cannot go stale: adding an action without a word is
// RED, and nobody has to remember this file exists.
// 🔴 THE SEVENTH TIME, AND IT WAS CAUGHT BY THE MECHANISM RATHER THAN BY A READER.
// M8-05 FAZ B2c-2a added two ENCODE acts to the vocabulary (ADR 0017 §5.1 steps 3
// and 9); the completeness test turned RED naming both, before either could reach a
// screen. That is the derivation earning its keep — the previous six were found
// after shipping.
//
// THE TWO WORDS ARE THE MANAGER'S, NOT THE ADR'S. "Loaded into stock" says what a
// plaque row without a wall is; "Encoded" says the chip took its keys. Neither says
// "unassigned", which is a column value, and neither mentions a key.
var plaqueActionWords = map[string]string{
	tenant.ActionPlaqueMounted:   "Mounted",
	tenant.ActionPlaqueRetired:   "Retired",
	tenant.ActionPlaqueUnmounted: "Taken off the wall",
	tenant.ActionPlaqueLoaded:    "Loaded into stock",
	tenant.ActionPlaqueEncoded:   "Encoded",
	// 🔴 THE WORD SAYS WHAT THE MANAGER MUST DO, because this is the one trail line
	// on this card whose reader has a decision to make. The plaque IS encoded — the
	// chip took its keys — and the row could not record it, so re-running would drive
	// a second round at a chip that is already personalised. "Encoded — needs checking"
	// is deliberately not "failed": nothing failed on the plaque.
	tenant.ActionPlaqueUnmarked: "Encoded, but not recorded — do not re-encode",
	// M10 F0-6: somebody tried to put this plaque on a wall and the bind refused it,
	// because its encoding was not recorded as finished. It names the plaque's state rather than
	// blaming the person — the screen never offered the act, so the page was stale.
	tenant.ActionPlaqueMountRefused: "Refused a wall — encoding not recorded as finished",
}

// plaqueTrailView turns the trail's own vocabulary into the manager's.
//
// 🔴 AN UNMAPPED ACTION FALLS BACK TO THE RAW WORD, WHICH IS THE FAIL-VISIBLE
// DIRECTION AND IS NOT A LICENCE. It means a future action shows up ugly rather than
// invisibly; the completeness test is what stops that from shipping. The previous
// version had the same fallback and a comment calling it "a FUTURE plaque act" —
// while the act it was describing had shipped in the same diff.
func plaqueTrailView(events []tenant.PlaqueEvent, zone *time.Location) []components.PlaqueEventView {
	out := make([]components.PlaqueEventView, 0, len(events))
	for _, e := range events {
		what, ok := plaqueActionWords[e.Action]
		if !ok {
			what = e.Action
		}
		at := e.At
		out = append(out, components.PlaqueEventView{
			What:     what,
			When:     plaqueStamp(&at, zone),
			Who:      e.ActorName,
			BySystem: e.BySystem,
		})
	}
	return out
}

// plaqueReceipt verifies a plaque acknowledgement, or answers "say nothing".
//
// 🔴 THIS IS M6-05's RULE (2) AND M6-06 PHASE A's READING C', APPLIED TO AN ACT
// WHOSE ROW IS STILL THERE. The rows a replacement touched ARE rendered beneath the
// banner, so a state-shaped heading could have backed itself — but "replaced" is an
// EVENT claim, and the only thing that can support one is the actor's own trail
// row. The audit entry carries the actor, which the tags row cannot.
//
// 🔴 THE FAST PATH PAYS NOTHING. The query runs only when the word is one of those
// in plaqueActWords AND the address carries a readable uid.
//
// 🔴 A FAILED READ IS SILENCE, NOT A PROBLEM PAGE. Nothing is authorised by this
// answer; it decides whether a sentence appears.
func (a *AdminAuth) plaqueReceipt(r *http.Request, done string) *components.PlaqueReceiptView {
	action, needsCheck := plaqueActWords[done]
	if !needsCheck {
		return nil
	}
	// A LOOKUP KEY into audit_log.target, so the spelling is the one that was written.
	uid, err := tenant.PlaqueRef(r.URL.Query().Get("id"))
	if err != nil {
		// Nothing was looked up. A malformed uid is indistinguishable from an
		// unmatched one in everything the caller can observe: no banner either way.
		return nil
	}
	id := httpx.AdminOf(r)
	receipt, err := a.plaques.ConfirmPlaqueAct(r.Context(), id.TenantID(),
		id.Admin.AdminUserID, action, uid)
	if err != nil {
		a.log.Error("panel: could not read the plaque receipt", "err", err)
		return nil
	}
	if !receipt.Found {
		return nil
	}
	return &components.PlaqueReceiptView{
		Replaced:  done == "plaque-replaced",
		Unmounted: done == "plaque-unmounted",
		Name:      receipt.Name,
	}
}

// plaqueReturn builds the 303 a completed plaque act lands on.
//
// 🔴 THE UID IS A LOOKUP KEY AND NEVER A SOURCE OF TEXT — venueRemovalReturn's
// rule. It is a client value the moment it is in the address bar, so the section
// uses it only to find the actor's own audit entry; the sentence and the name come
// from THAT row.
func plaqueReturn(done, uid string) string {
	w := oneOfWords(done, venueDoneWords...)
	if w == "" || uid == "" {
		return locationsHref
	}
	return locationsHref + "?done=" + w + "&id=" + uid
}

// PlaqueDrawingsFrom gives the panel the tap URL its plaque drawings encode — the
// value PlaqueTapBase returned, the same one the encode relay was given. Without it
// (or with a base no plaque could carry) a plaque card draws no QR code.
func PlaqueDrawingsFrom(tapBase string) AdminAuthOption {
	return func(a *AdminAuth) { a.plaqueTapBase = tapBase }
}

// plaqueQRLevel is the drawn code's error correction: M, the level operatorpages'
// enrollment code uses. The printed plaque's level is the print run's decision (skill
// tappa-brand, "Plaket baskısı"); a drawing at a different level still decodes to the
// same URL, which is the only thing it claims.
const plaqueQRLevel = qrcode.M

// plaqueDrawingOf draws a plaque that is on a wall, with the QR code it carries
// (M12-12, D4), or returns nil.
//
// 🔴 nil RATHER THAN A PATTERN, IN EVERY CASE THE REAL CODE CANNOT BE MADE. The URL
// is sun.PlaqueQRURL's — "<tapBase>?tag=<UID>", no ctr, no cmac, no src marker (the
// server derives the QR channel from the missing SUN pair) — and that helper refuses
// any base BuildTapNDEF would refuse: a development http://localhost base draws no
// code, because no plaque could have been encoded with it. A plaque not on a wall is
// not drawn (the drawing shows a plaque where it hangs), and neither is a row in the
// frozen non-canonical spelling: the code would name an upper-case uid the row does
// not have.
//
// ⚠️ TWO OF THE nil ARMS ARE NOT EXPECTED and are logged as such: a canonical row whose
// uid is not hex, and a URL the encoder will not take. Each writes a WARN that names no
// uid and no URL (and, for the hex arm, not the decoder's error, which quotes the
// offending byte) — the drawing is a display detail, so the card still opens.
func plaqueDrawingOf(log *slog.Logger, tapBase string, p tenant.Plaque) *components.PlaqueDrawingView {
	if !p.OnAWall() || !p.Canonical {
		return nil
	}
	uid, err := hex.DecodeString(p.UID)
	if err != nil {
		log.Warn("panel: a canonical plaque uid is not hex; its drawing is not shown")
		return nil
	}
	qrURL, err := sun.PlaqueQRURL(tapBase, uid)
	if err != nil {
		return nil
	}
	code, err := qrcode.Encode([]byte(qrURL), plaqueQRLevel)
	if err != nil {
		log.Warn("panel: the plaque QR code could not be encoded; its drawing is not shown", "err", err)
		return nil
	}
	return &components.PlaqueDrawingView{
		Last4:  strings.ToUpper(p.UID[len(p.UID)-4:]),
		QRPath: code.SVGPath(qrcode.QuietZone),
		QRSide: code.SVGSide(qrcode.QuietZone),
	}
}
