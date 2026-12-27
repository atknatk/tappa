// Command tappa is the Tappa server: a single binary serving the employee tap
// page, the admin dashboard and the JSON API.
//
// This file does wiring only — no business rules. See CLAUDE.md §3.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// 🔴 THE TIMEZONE DATABASE IS EMBEDDED BY THE COMMAND ITSELF (M8-01), so the
	// deployable artifact owns the guarantee rather than inheriting it.
	//
	// It was already linked in before this line — internal/domain/tap imports it, and
	// `go list -deps ./cmd/tappa` found exactly one copy — but that made the shipped
	// binary's correctness depend on ONE blank import in a package this command
	// merely happens to reach. Deleting that line, or changing which packages
	// cmd/tappa pulls in, would drop the database silently: nothing fails to compile
	// and no test on a developer machine notices, because a developer machine HAS
	// /usr/share/zoneinfo.
	//
	// WHAT IT COSTS IF IT IS MISSING, measured by this session twice over: the deploy
	// target is a single static binary on a scratch/distroless image with no system
	// tzdata, where time.LoadLocation returns an error — and every shift start, every
	// lateness verdict (CLAUDE.md §5) and eleven customer-visible dates resolve
	// through it. The failure is not a wrong minute, it is the whole product falling
	// back to UTC while looking healthy.
	//
	// The embed is idempotent: the linker includes one copy however many packages
	// import it (measured — the binary's size is unchanged by this line, and the
	// control binaries in cmd/tappa's packaging test show the ~400 KB the database
	// itself costs).
	_ "time/tzdata"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/appdevice"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/buildinfo"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/billing"
	"github.com/atknatk/tappa/internal/domain/checkin"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/legal"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/signup"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/egress"
	"github.com/atknatk/tappa/internal/encode"
	"github.com/atknatk/tappa/internal/handler"
	"github.com/atknatk/tappa/internal/handler/myleave"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/mail"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/internal/webhook"
	"github.com/atknatk/tappa/internal/webhook/delivery"
	"github.com/atknatk/tappa/internal/webhook/endpoints"
	"github.com/atknatk/tappa/web"
	"github.com/atknatk/tappa/web/templates/pages"
)

// httpShutdownGrace is how long the server drains in-flight requests after a signal.
//
// 🔴 IT IS A NAMED CONSTANT SO THAT A TEST CAN READ IT, AND THE TEST IS THE POINT
// (security audit F4, 2026-08-24). Three numbers have to fit inside each other and
// nothing bound them:
//
//	httpShutdownGrace          20s   here — drain in-flight taps and panel requests
//	encode.DefaultCloseGrace    5s   internal/encode — wait for a mid-step round, then
//	                                 wipe every live session's plain plaque key
//	terminationGracePeriodSeconds 30s deploy/k8s/20-app.yaml — after this, SIGKILL
//
// The two Go waits run in sequence (Close is deferred, so it runs after Shutdown
// returns), so 20 + 5 = 25 must stay under 30. If any one of the three drifts, sun.Zero
// runs under SIGKILL and ADR 0017 §6 md. 7's wipe guarantee is silently gone — the
// failure mode is a process that looks like it shut down cleanly.
// TestShutdownBudget_TheTwoGoWaitsFitInsideTheKubernetesGrace reads all three,
// including the YAML, and refuses the drift.
//
// The reset outbox's drain (handler.ResetDrainGrace, M10 EM-5) is NOT a third term:
// it runs beside Shutdown, not after it (shutdown, below), and nests inside this
// number — TestShutdownBudget_TheResetDrainNestsInsideTheHTTPGrace and
// TestShutdown_DrainsTheResetOutboxAlongsideTheHTTPServer hold the two halves.
const httpShutdownGrace = 20 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// 🔴 THE HANDLER IS WRAPPED SO A CONTEXT-CARRYING RECORD GAINS ITS REQUEST ID
	// (M8-03). It is wrapped HERE, at the one place the process logger is built,
	// rather than at each of the 26 slog.Default() reads below: every service in
	// this file is handed slog.Default(), so wrapping the default handler reaches
	// all of them and there is no injected logger that could miss it.
	//
	// ⚠️ 26, RE-COUNTED AT M10 EM-5 (2026-10-03), which added the reset e-mail
	// channel's read — and found 25 before it, not the 24 written here: M10 WL-6's
	// brand-logo constructor had added one uncounted (24 at M10 OP-7, 23 before). A
	// first round wrote 44 and said all of them were in this file; both halves were
	// wrong, and the second half mattered because it made the §7 argument rest on a
	// tree that does not exist.
	//
	// ⚠️ THE MEASUREMENT IS WRITTEN AS A COMMAND, NOT AS A BARE NUMBER, BECAUSE THE
	// BARE NUMBER HAS NOW GONE STALE TWICE. This block wrote 44 in one round and 26
	// in another; 26 was already wrong when it was typed, because the same round
	// added three of the comment mentions it was supposed to be excluding. Run it:
	//
	//     grep -c 'slog[.]Default()' cmd/tappa/main.go     ->  30
	//
	// 30 = 26 real reads + 4 mentions inside comments (three in this block, one in
	// the legal-texts branch below). The bracket spelling is deliberate: it matches
	// the same lines as the escaped-dot form while NOT matching itself, so writing
	// the command here does not change the number the command reports.
	//
	// So: 26 real reads in this file, ALL of them below this line — and 23 more OUTSIDE
	// it, every one a `if log == nil { log = slog.Default() }` fall-back in a
	// constructor (13 under internal/domain, 9 under internal/handler, 1 in
	// internal/httpx; counted at M10 EM-5 with the same grep over internal, web and
	// cmd, test files and comment lines left out). 49 in the production tree
	// altogether.
	//
	// Those 23 do not weaken the sentence above, they widen it, and that is the
	// honest way to put it: the wrap is on the DEFAULT handler, so a service built
	// with a nil logger picks up the same wrapped handler by the same route. They
	// pre-date this card and none of them is a §7 violation being introduced here.
	//
	// httpx.WithRequestID carries the counted limit — only *Context calls can be
	// stamped, and M8-03 converted the tap decision chain rather than all 346 call
	// sites (backlog T51 measured why; 346 is the count on the tree BEFORE this
	// card, which is the tree the choice was made against).
	slog.SetDefault(slog.New(httpx.WithRequestID(logHandler(os.Stdout, cfg))))

	// 🔴 WHICH BUILD THIS IS, SAID BEFORE ANYTHING ELSE HAPPENS (M8-01). It is the
	// FIRST line this process writes, ahead of the database dial, because the moment
	// somebody most needs to know which commit is running is the moment the boot
	// FAILS — a process that cannot reach its database must still be identifiable.
	logBuild(slog.Default(), buildinfo.Read())
	// The business-day switch's state (ADR 0032 §A.8): configuration, not a secret, and a line
	// in both states, so "off" is read rather than inferred from silence.
	config.AnnounceBusinessDay(slog.Default(), cfg.BusinessDayFrom, time.Now())
	// The panel identity flag's state (ADR 0031 §8), the same way: a line in both states.
	config.AnnounceAdminIdentity(slog.Default(), cfg.AdminIdentity)
	// The parity switch's size (FD-1, M17-37): the count only, never the ids.
	config.AnnounceParity(slog.Default(), cfg.Parity)
	// The retention switch's state (Q13 S1): "off" or "set", never the number. Set, it turns on the card's anonymise
	// step (S6) and the retention page (S7) -- and, with the auto list, the daily job; anonymisation is irreversible.
	config.AnnounceRetention(slog.Default(), cfg.Retention)
	// Q13 S7's automatic job (U6 (b)): "on" or "off", never the businesses or the period.
	config.AnnounceRetentionJob(slog.Default(), cfg.Retention, cfg.RetentionAuto)

	// 🔴 A DELIVERY MODE THE CONFIGURATION ACCEPTS AND THIS BUILD DOES NOT IMPLEMENT
	// STOPS THE BOOT HERE, before the database is dialled (M10 EM-3). Since M10 EM-7B
	// this build implements all four combinations config.Load accepts — the reset
	// flow's e-mail channel since EM-5, the invitation's since EM-7B (the two switches
	// further down) — so today this refuses nothing config.Load lets through. It stays
	// because the shape it guards does not go away: the day a third value is added to
	// either closed set, a build that does not implement it must stop HERE rather than
	// boot into a silent default. TestArtifact_RefusesAnEmailDeliveryThisBuildLacks
	// drives the shipped binary through it.
	if err := unbuiltDelivery(cfg); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The pool is built with a bounded startup context: an unreachable database
	// must fail the boot, not hang it.
	dialCtx, cancelDial := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelDial()
	data, err := db.New(dialCtx, cfg)
	if err != nil {
		return err
	}
	defer data.Close()

	// 🔴 WHICH ROLE DID WE ACTUALLY CONNECT AS? Until M8-04 nothing asked, and the
	// product would serve happily on a DSN that voids tenant isolation entirely.
	//
	// THE REFUSAL IS NOT HERE, AND ITS ABSENCE FROM THIS FILE IS THE FIX. db.New
	// measures the role and returns an error instead of a pool when that role could
	// reach past row level security in production, so `data` above cannot exist on
	// such a connection and nothing in run() can forget to check. The first attempt
	// put the gate on these lines and guarded it with an AST scan of this function;
	// reducing the call to `_ = rlsRoleRefusal(…)` left the gate dead and the tests
	// green. See internal/db.New for the measurement and for why no opt-in escape
	// hatch ships with it.
	//
	// What remains here is the DEVELOPMENT warning, which is deliberately the half
	// that is safe to forget: on a developer's machine everything legitimately runs
	// as the owner, and the cost of losing this line is a missing log entry rather
	// than a tenant boundary.
	//
	// ⚠️ COUNTED LIMIT, MEASURED RATHER THAN ASSUMED (M8-04 phase B2, 3rd round):
	// NOTHING TESTS THESE LINES. The wiring test that used to parse this function's
	// AST was deleted this round — rightly, because scanning for identifiers left the
	// gate itself dead and stayed green — and the last thing looking at this file went
	// with it. Mutation run on this tree: deleting this whole `if` block and running
	// the full suite with both DSNs present gave ZERO failures. So the warning is
	// unpinned, and saying so is the point.
	//
	// (The deleted test is described rather than named: a citation to a test that no
	// longer exists is itself a finding here, and cmd/tappa's own citation ratchet
	// fails on one — which is how this very sentence was caught being written.)
	//
	// It was left that way rather than pinned, and the reason is a cost measurement
	// rather than a preference. A real test would have to boot run() — config,
	// listener, graceful shutdown — to observe one log line; an extracted-and-unit-
	// tested helper would prove the DECISION and still not prove this file CALLS it,
	// which is precisely the gap the deleted AST test used to hide. What matters is
	// pinned elsewhere and pinned behaviourally: internal/db's
	// TestNewRefusesAPrivilegedRoleInProduction drives the real constructor against a
	// real server, so the REFUSAL cannot be forgotten. This line is the developer
	// courtesy, and its failure mode is silence on one machine.
	if role := data.RoleFacts(); role.Privileged() {
		slog.Warn("database role can reach past row level security; this would be a startup failure in production",
			"role", role.User, "rolsuper", role.Super, "rolbypassrls", role.BypassRLS,
			"owns_or_can_become_owner_of_an_rls_table", role.OwnsScopedTable,
			"member_of_a_superuser_or_bypassrls_role", role.InheritsPrivilege,
			"member_of_any_role", role.MemberOfARole,
			"session_user", role.Session,
			"why", db.RoleRiskWhy)
	}

	// 🔴 TAPPA'S OWN LEGAL TEXTS (M7-06; M10 OP-10). The SNAPSHOT the public pages serve
	// from, on the customer pool -- legal_documents has no tenant_id at all (migration
	// 00020), so nothing this store does can name a business. It no longer WRITES: since
	// OP-10 the one writer is the platform operator's op_publish_legal (00027 revoked
	// tappa_app's INSERT), so it takes no audit sink -- the publication's audit row is
	// the definer's, in operator_audit_log. It is built HERE, before the operator
	// surface, because that surface's legal screen refreshes it after a publication
	// (ADR 0020 §7: one replica); the public surface below reads it.
	texts, err := legal.NewStore(data)
	if err != nil {
		return err
	}
	// 🔴 THE SNAPSHOT IS FILLED HERE AND A FAILURE IS NOT FATAL, WHICH IS A DECISION.
	// The public pages serve from memory precisely so /legal/* never touches the pool
	// (internal/domain/legal says why), and this is the read that fills it. If the
	// database is unreachable at boot the four pages fall back to exactly what they
	// printed before M7-06 — "this text has not been published yet" — which
	// UNDER-claims rather than over-claims, and is the direction this product is
	// required to be wrong in. Refusing to start would take the whole marketing site
	// down over a document nobody had published yet.
	//
	// IT NAMES NO TENANT, because there is none to name: legal.readContext runs the
	// read under a uuid that matches no tenant, so every RLS-scoped table is empty for
	// its duration and the only thing reachable is the one table whose policy is
	// `USING (true)`.
	if err := texts.Refresh(ctx); err != nil {
		// 🔴 THE LOGGER IS BOUND TO A NAME FIRST, AND THAT IS §4.7 PLUMBING RATHER THAN
		// STYLE. redline-check.sh's R7b scans for personal data inside a log call by
		// matching `log.`/`slog.`/`fmt.` followed by the call -- so a logger reached
		// through a CALL EXPRESSION (`slog.Default().Error(...)`) is invisible to it: the
		// closing paren ends the pattern before the arguments are read. An audit measured
		// it by injecting a name and an address here and watching redline-check return
		// exit 0, while the identical leak written as `slog.Error(...)` returned exit 1.
		//
		// This was the ONLY line in the production tree with that shape -- every other
		// logger is either injected into a constructor or bound to a `log` variable
		// first, which is the form used in every internal/domain package. Binding it
		// here removes the shape rather than documenting it, so R7b covers this file the
		// way it covers the rest.
		log := slog.Default()
		log.Error("the published legal texts could not be read at start-up; /legal will show its placeholders until a refresh succeeds (the next publication, or the operator's legal screen)", "err", err)
	}
	// THE VIES CHECKER IS BUILT HERE AND WAS THE ONLY OUTBOUND HTTP CLIENT IN THIS
	// PROCESS until M11 API-9 added the webhook's (internal/egress, built below beside the
	// panel -- to an owner-typed address, behind the dial-time gate; VIES is a constant URL and
	// does not go through it, ADR 0028's API-9 note). Q09 (2026-08-13) made the check BEST EFFORT: a timeout or an outage
	// records "not verified" and never stops a registration, so this dependency
	// cannot take the sign-up flow down with it. It is net/http and nothing else
	// (§1: no new dependency), it is pointed at a constant URL, and each endpoint that
	// calls it carries its own outbound budget (the sign-up wizard's per address,
	// internal/handler/signupratelimit.go; the operator's per session, OP-16's viesLimit).
	//
	// 🔴 ONE INSTANCE, TWO CONSUMERS (M10 OP-16, the orchestrator's K16-6): the sign-up
	// wizard below, and the operator surface's VAT re-check, which openOperatorSurface
	// hands it through operatorVIES -- an adapter onto the surface's own three-valued
	// answer, not a second client. It is built before the operator surface so both take
	// this one value (TestOperatorWiring_ThePoolReachesOnlyTheAuthenticator: signup.NewChecker
	// is named once in the command, and its value reaches exactly those two).
	//
	// ⚠️ IT IS PASSED EVEN IN DEVELOPMENT, deliberately: a checker that only exists
	// in production is a code path that is first exercised on a customer. What makes
	// that safe is the shape rather than the environment — the wizard's tests drive a
	// local server through the same seam, and a machine with no route to the
	// Commission simply records "not verified", which is a state the product handles.
	vies := signup.NewChecker()

	// THE PLATFORM OPERATOR'S SURFACE (M10 OP-7) -- its own pool, as tappa_operator,
	// opened and handed to its Authenticator inside openOperatorSurface and nowhere
	// else; this function sees only the Surface it mounts and the closer it defers.
	// Off (no TAPPA_OPERATOR_* set) is not an error; neither is a configured surface whose
	// database cannot be REACHED (db.ErrOperatorUnreachable: /operator answers 503 and the
	// customer product serves). Every other failure to open it -- a server that refused,
	// the role gate, the pin, a malformed DSN, a key of the wrong size -- stops the boot.
	// It is opened here, after the customer pool, so a customer database that is down is
	// reported first. It is handed the legal texts' snapshot (OP-10), which its legal
	// screen refreshes, and the VIES checker above (OP-16); the operator's pool stays inside
	// openOperatorSurface.
	// The business deletion's erasure notice (M16-55, ADR 0051 §2.9.7; Q13-S5): the in-process eraser queue when
	// TAPPA_BUSINESS_ERASURE is on, nil -- the operator surface's no-op default -- when it is off. The queue's worker
	// starts below, once the trail exists; the operator surface holds the queue only through the interface.
	erasureQueue := tenant.NewErasureQueue(slog.Default())
	erasure := erasureNoticeFor(cfg.BusinessErasure, erasureQueue)
	operatorSurface, closeOperator, err := openOperatorSurface(ctx, cfg, texts, vies, erasure, slog.Default())
	if err != nil {
		return err
	}
	defer closeOperator()

	sessions, err := session.New(data, cfg)
	if err != nil {
		return err
	}
	invites, err := invite.New(data, cfg)
	if err != nil {
		return err
	}
	trail, err := audit.New(data)
	if err != nil {
		return err
	}
	// ONE verifier for both consumers below. The activation flow gets it whole
	// because the activating tap (ADR 0026) must run the ATOMIC counter advance;
	// the tap page gets it through an interface that names only the preview.
	verifier := sun.NewVerifier(data, cfg.TagKEK, cfg.TagKEKPrevious)
	// The business's brand, READ side (M10 WL-6, WL-8, WL-13). The reader takes the pool
	// and nothing else: it reads, it never writes, and the tenant it reads is the one
	// each caller resolved -- a session, or (the activation wizard, WL-13) the invitation
	// in the activation cookie. The panel reads it for its chrome on every section
	// (WL-8); the two logo routes below read the bytes (WL-6); the activation flow reads
	// its six branded screens' brand and serves the wizard's logo (WL-13), and is built
	// here, so the reader is built first.
	brandReader, err := tenant.NewBrandReader(data)
	if err != nil {
		return err
	}
	activation, err := handler.NewActivation(invites, sessions, verifier, trail, brandReader, cfg, slog.Default())
	if err != nil {
		return err
	}

	// The tap screen (M5-04). It is given the NON-ADVANCING half of internal/sun
	// on purpose: sun.Verifier offers both entry points, but handler.Tap's
	// consumer-side interface names only PreviewWithoutReplayProtection, so the
	// page cannot spend a chip's counter even by accident. The atomic advance
	// belongs to POST /api/checkin (M5-05).
	// It carries the business-day switch (ADR 0032 §A.8) for the GET /t prediction, the same
	// value checkin.New reads from cfg: one switch, two consumers, no import between them.
	directory, err := tenant.NewDirectory(data, cfg.BusinessDayFrom)
	if err != nil {
		return err
	}
	// The tap ORCHESTRATOR (M5-05): the one thing on this path that writes an
	// attendance record. It gets the raw *db.DB rather than the verifier, because
	// the atomic counter advance and the record insert are its own work and
	// nothing above it may do either.
	checkins, err := checkin.New(data, trail, cfg, slog.Default())
	if err != nil {
		return err
	}
	// K-19's WORKER (M11 API-4, ADR 0028 §6): the in-process set of tenants with work, drained by one
	// loop. A recorded tap puts its tenant -- both tenants of a holding tap -- into it, and so does
	// every authenticated /v1 request (openAPISurface, below): no path ever scans across tenants. Its
	// first job, API-6's invitation queue, is added once the e-mail transport exists (below, after
	// the panel's invitation route); API-10's delivery job beside the webhook endpoint (below); an
	// approval and a resend notice too. The worker is started once every job is added. It drains
	// beside the HTTP server at shutdown.
	work, err := webhook.NewWorker(slog.Default())
	if err != nil {
		return err
	}
	checkins.NoticeWorkTo(work)
	// The operator surface is mounted by this same process, so opening a business's API on its
	// overview (M11 API-13a, K-22) puts the business into K-19's set at once: the deliveries that
	// waited while the API was closed go now, not at the gate's next recheck.
	operatorSurface.NoticeWorkTo(work)
	// cfg.TagKEKPrevious reveals nil unless a KEK rotation is in progress, and
	// NewVerifier drops empty entries — so this is the one-KEK wiring in the
	// steady state and the two-KEK wiring during the rotation window, with no
	// branch here to get wrong.
	//
	// An open window is ANNOUNCED, repeatedly, for the whole time it stays open:
	// see announceKEKRotationWindow.
	go announceKEKRotationWindow(ctx, cfg.TagKEKPrevious.Len() > 0, slog.Default())
	// The manual record writer (M6-08) — the SECOND writer of `transactions` in this
	// process, and the first that is not a tap. It exists because Q18 decided the
	// system produces no checkout of its own: an hour the software invented is an hour
	// that stops being evidence, so somebody has to type it.
	//
	// Same audit recorder again, and here the reason is the strongest of the five: the
	// record and its trail row are ONE act, `transactions` takes no UPDATE and no
	// DELETE, and a record that appeared with no trail would be an hour on a payslip
	// that nobody can be shown to have entered.
	entries, err := manual.NewRecorder(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// The punch claim service (M15-16/17, ADR 0032 Faz C): the result screen's card and
	// POST /api/claim on the tap surface, the decision on the panel (M15-18). It writes a claim
	// and its trail row in one act, and an approval only through the manual writer above --
	// the one writer of manual records -- so it takes that writer and the same trail.
	claims, err := claim.New(data, trail, entries, cfg.BusinessDayFrom, slog.Default())
	if err != nil {
		return err
	}
	// M17-33: the claim's anchor follows the same switch as the hours (ADR 0053 §2.6).
	claims.UseParity(cfg.Parity.On)
	tap, err := handler.NewTap(verifier, directory, sessions, checkins, claims, activation, trail, cfg, slog.Default())
	if err != nil {
		return err
	}
	// The native app's signed surface (M16-07, ADR 0045 §2.3): the tap's and the activation's
	// TWIN -- the same checkin service, the same directory, the same invitation manager and the
	// same sun verifier (the activating tap advances the counter, as CompleteByTap does; the tap
	// preview does not). The "who" is a device key, verified by internal/appdevice.
	devices, err := appdevice.New(data)
	if err != nil {
		return err
	}
	app, err := handler.NewApp(devices, invites, verifier, directory, checkins, activation, trail, cfg, slog.Default())
	if err != nil {
		return err
	}
	// "Missing times" in the staff app (M16-43, ADR 0050 (i)): the SAME claim service the result
	// screen's card sends through -- one Submit, one lock, one queue.
	if err := app.ServeClaims(claims, cfg); err != nil {
		return err
	}

	// Panel authentication (M6-01 phase B). It is a SEPARATE manager from
	// `sessions` on purpose — separate table, separate resolver, separate cookie
	// and a separately derived HMAC key — so an employee cookie can never reach
	// the panel and an admin cookie can never reach the tap surface.
	//
	// It also carries the middleware M6-02 mounts the dashboard behind
	// (AdminAuth.Protect), so the dashboard does not have to know how an admin is
	// resolved.
	//
	// THE PASSWORD-WORK GATE (backlog T86, internal/adminauth/workgate.go): ONE per process, handed to
	// the four services that run bcrypt -- this manager, the resets, the sign-up drafts and the manager
	// invitations -- so at most WorkSlots() password operations run at once, whatever the number of
	// sources, and a P is left to the tap surface this process shares.
	passwordWork, err := adminauth.NewWorkGate(adminauth.WorkSlots(), adminauth.WorkWait, slog.Default())
	if err != nil {
		return err
	}
	slog.Info("bcrypt work gate", "slots", adminauth.WorkSlots(), "wait", adminauth.WorkWait.String())
	admins, err := adminauth.New(data, cfg, adminauth.WithWorkGate(passwordWork))
	if err != nil {
		return err
	}
	// The panel's READ side (M6-03). It takes the same *db.DB every other service
	// does, so its queries run inside WithTenant and are subject to RLS as well as
	// to their own explicit tenant predicate.
	records, err := ledger.NewReader(data, slog.Default())
	if err != nil {
		return err
	}
	// THE PARITY PATH (M17-32, FD-1): the reader asks the release switch once per request and reads the business's
	// hours through parity or the chain. Off for every business not on TAPPA_PARITY_TENANTS.
	records.UseParity(cfg.Parity.On)
	// THE MANUAL RECORDS' SWITCH (M17-53): GET /v1/manual-records answers a business only once the operator opened its
	// corrections (M17-46's tenants.feed_corrections_from); without this every business is the closed switch's 404.
	records.UseCorrectionsSwitch(tenant.FeedCorrections{})
	// THE QUEUES' "WEEK LOCKED" BADGE (M17-47q): the ledger names the reader, worklock supplies it.
	records.UseWeekLocks(worklock.Badges{})
	// My hours in the staff app (M16-31): the panel's own reader, so a person's week is the
	// report's arithmetic for them.
	if err := app.ServeHours(records); err != nil {
		return err
	}
	// The browser's My hours (M16-32): the same reader, on the tap surface (GET /me/hours).
	if err := tap.ServeMyHours(records); err != nil {
		return err
	}
	// The panel's WRITE side (M6-04): the FLAGGED approval queue. It takes the SAME
	// audit recorder every other service does, because the review row and its audit
	// row have to share one transaction — internal/domain/review says why that is
	// the opposite of what most callers of internal/audit want.
	reviewer, err := review.NewReviewer(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// An APPROVAL writes the punch's feed events and webhook deliveries (00049), so its commit puts
	// the business -- and a holding record's site business -- into K-19's set (M11 API-10).
	reviewer.NoticeWorkTo(work)
	// The employees section's WRITE side (M6-05 phase B): deactivate, and move
	// somebody between venues or departments. It takes the SAME audit recorder for
	// the same reason the reviewer does — the employee change and its trail row have
	// to share one transaction, which is the opposite of what most callers of
	// internal/audit want (internal/domain/tenant/staff.go says why).
	staff, err := tenant.NewStaff(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// Q13-S5: the business eraser runs only with TAPPA_BUSINESS_ERASURE on; its worker ends with ctx (an erasure
	// in flight rolls back and stays "approved, not completed").
	if cfg.BusinessErasure {
		eraser, err := tenant.NewBusinessEraser(data, trail, slog.Default())
		if err != nil {
			return err
		}
		go erasureQueue.Run(ctx, eraser)
	}
	// M17-31: a move takes the week lock's unit keys first (worklock.Holder).
	staff.HoldWeeks(worklock.Holder{})
	// The locations section's venue and department side — its reads and its writes
	// (M6-06 phase A): venue
	// configuration and department management. It takes the SAME audit recorder as
	// the two above, and here the reason is sharper than for either of them —
	// `locations` has no updated_at, so the trail row written inside the write's own
	// transaction is the ONLY place a change to the evidence a tap is judged on
	// leaves a mark (internal/domain/tenant/venue.go).
	venues, err := tenant.NewVenues(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// The wall plaques (M6-06 phase B): the list a manager reads, mounting a plaque
	// Tappa loaded, replacing the one already on a wall, and taking one back off a
	// wall into stock. Same audit recorder
	// again, and here the reason is the sharpest of the four — retiring a plaque
	// takes away the thing every tap at that entrance is authenticated by (§5 row 1),
	// and `tags` has no updated_at either.
	//
	// 🔴 IT CANNOT CREATE A PLAQUE, AND THE REASON GIVEN FOR THAT WAS OVERTAKEN BY
	// EVENTS (corrected 2026-08-24, M8-05 FAZ B2c-2b). This said "db/queries/tags.sql
	// ships no INSERT" — false since FAZ B2c-2a added InsertUnassigned, and doubly so
	// now that this same function wires the endpoint that runs it, a hundred lines
	// below. What survives, and what the user decision of 2026-08-08 actually says, is
	// the DIVISION: creating a plaque means holding its AES key, so it belongs to the
	// encode relay (internal/encode, connecting as tappa_app because ADR 0017 §3.1
	// leaves no choice) and the panel only BINDS one to a wall. This type exposes no
	// loading method, which is the half that is still structural.
	plaques, err := tenant.NewPlaques(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// THE DEV-ONLY PLAQUE-TAP SIMULATOR (ADR 0026, "Geliştirme aracı"), gate 1 of 3:
	// constructed and mounted ONLY with TAPPA_DEV_TOOLS=1 (refused by config.Load
	// outside TAPPA_ENV=dev) on a loopback base URL. DevTap.Mount, DevTap.Simulate
	// and sun's WithDevelopmentMinting each check again.
	// A nil interface unless the gate passes; httpx.NewRouter skips nil features.
	var devTools httpx.Mounter
	if handler.DevToolsEnabled(cfg) {
		minter, err := verifier.WithDevelopmentMinting(cfg)
		if err != nil {
			return err
		}
		devTap, err := handler.NewDevTap(minter, plaques, invites, sessions, cfg, slog.Default())
		if err != nil {
			return err
		}
		devTools = devTap
		activation.EnableDevTools(cfg)
		tap.EnableDevTools(cfg)
		log := slog.Default()
		log.Warn("DEV TOOLS ARE MOUNTED: POST /dev/simulate-tap mints plaque taps (dev on loopback only)")
	}
	// records is passed TWICE, as the day reader and as the queue reader. Two
	// parameters rather than one because internal/handler declares two narrow
	// interfaces over it (§7, the consumer owns the interface); one implementation
	// satisfies both.
	//
	// 🔴 `invites` IS PASSED TO THE PANEL AS WELL AS TO THE ACTIVATION FLOW, AND IT IS
	// THE SAME MANAGER ON PURPOSE. It is what mints the code, and it hands the link to
	// a Channel rather than returning it — so the panel's access to a raw credential is
	// the sink internal/invite built for exactly this screen, not a second minting
	// path. Until this line the seam had no PRODUCTION caller — the type existed and so
	// did its audit action, and nothing in cmd/ reached them.
	//
	// ⚠️ "NO CALLER AT ALL" WOULD BE FALSE and was written that way for one round:
	// `git grep NewManagerVisibleChannel` finds internal/handler/e2e_db_test.go, where
	// M5-02 drove the channel end to end. The distinction matters — the seam was
	// TESTED and unmounted, which is the M5-04 shape (a capability delivered, approved
	// and dead in the wired product) rather than an unproven one.
	// 🔴 THE RULEBOOK IS BUILT FROM THE DECIDING SERVICE'S OWN WINDOWS, NOT FROM cfg.
	// checkins.Params() returns the bounded guardrail windows checkin.New resolved, so
	// the Policies screen prints the numbers the tap engine actually compares against.
	// Reading cfg a second time here would be a second construction of that wiring --
	// hand-off N3 was exactly that defect one layer down, where TAPPA_DEBOUNCE_SECONDS
	// was range-checked at startup and then never reached the guardrail, so a
	// deployment that configured 120 s ran 60 s and nothing said so. A screen that
	// re-derived it could disagree with the engine in the same silent way, and it is
	// the screen a customer would believe.
	// THE GPS RING COMES FROM THE SAME PLACE FOR THE SAME REASON. It is what
	// tap.Decide compares against through geo.WithinRadius, so the screen shows the
	// deciding service's own value rather than re-reading the environment.
	rules, err := tenant.NewRulebook(data, checkins.Params(), checkins.GPSRadiusM(), slog.Default())
	if err != nil {
		return err
	}
	// 🔴 THE WRITER'S AUTHORITY IS THE DECIDING SERVICE ITSELF (M6-09 phase B). The
	// panel asks the policy engine before it changes a rulebook, and it asks through
	// checkin.Service.PanelSet — StoredSet's all-or-nothing read, after completing a
	// stored baseline with any document a later release ADDED (ADR 0045 Bedel 10) — so
	// it never provisions a business, and a manager, refused at the guardrail stage,
	// leaves no rows behind in an append-only table. Passing
	// `checkins` here rather than building a second assembler is what keeps the gate
	// and the tap path deciding on the same rulebook.
	ruleWriter, err := tenant.NewRuleWriter(data, trail, checkins, checkins.Params(), slog.Default())
	if err != nil {
		return err
	}
	// 🔴 THE BILLING REGISTER (M6-12 phase B). It takes the same trail every other
	// writer takes, and for a reason that is stronger here than anywhere else:
	// billing.NewBook REFUSES a nil audit sink, because Close writes the frozen row and
	// the `billing.period_closed` row in ONE transaction — if the trail cannot be
	// written the freeze rolls back with it. Everywhere else a lost audit row would
	// hide a FAILURE; here it would hide a permanent, irreversible SUCCESS, and an
	// invoice nobody can attach to a person is worse than no invoice.
	//
	// NO PRICE AND NO MONTH BOUNDARY IS PASSED IN. Both live in migration 0016's
	// functions, called by db/queries/billing.sql, so there is ONE definition shared by
	// the live preview and the statement that freezes — a Go copy here would be a
	// second one that drifts.
	books, err := billing.NewBook(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// 🔴 THE BUSINESS'S OWN ROW (M7-05). It is the ninth writer and the only one that
	// can UPDATE `tenants` — the row every other tenant-scoped query in the product is
	// anchored to. It takes the same trail as the others and REFUSES a nil sink, for a
	// reason sharper than most: `tenants` has no updated_at column at all (migration
	// 00001), so the audit row written with RecordTx inside the same transaction is the
	// ONLY record anywhere that this business's timezone — the wall clock every shift
	// and every lateness verdict is resolved against — ever moved.
	accounts, err := tenant.NewAccounts(data, trail, slog.Default())
	if err != nil {
		return err
	}
	// 🔴 THE PLAQUE ENCODE RELAY (M8-05 FAZ B2c-2b, ADR 0017). This is the wiring that
	// turns internal/encode from a shipped mechanism into a live flow: until this line
	// nothing in the product imported that package, so nothing wrote `plaque.loaded`,
	// nothing wrote `plaque.encoded`, and `tags.encoded_at` could not be filled.
	//
	// 🔴 IT IS THE ONE DEPENDENCY THAT MAY BE ABSENT, AND encoder IS DECLARED AS THE
	// INTERFACE SO THAT ABSENCE IS A REAL nil. A nil *encode.Store assigned into an
	// interface is NOT nil (Go's typed nil) and would turn "this deployment has no
	// encode surface" into a panic on the first request.
	//
	// WHY IT CAN BE ABSENT: encode.NewStore builds the plaque's NDEF template at
	// construction, and sun.BuildTapNDEF refuses a base URL that is not https —
	// correctly, since that URL is burned into a physical plaque. TAPPA_BASE_URL
	// defaults to http://localhost:8080, so requiring it here would mean `make dev`
	// cannot start. internal/db/pool.go already records where that road ends: "a tool
	// that refuses to start in development is a tool somebody routes around."
	//
	// ⚠️ Q08 IS STILL OPEN AND THIS LINE DOES NOT CLOSE IT (ADR 0017 §6 md. 11). The
	// tap URL is derived from THIS DEPLOYMENT'S own base URL; if Q08 later picks a
	// different host, every plaque already encoded is a physical plaque swap. The rule
	// lives above the code and is unchanged: no PRODUCTION plaque is encoded until Q08
	// picks the host.

	// THE WRAPPER AND THE ROW PORT ARE FATAL WHERE THE STORE IS NOT, and the asymmetry
	// is the point: a wrong-sized KEK is a CONFIGURATION error config.Load already
	// refuses, and a nil pool or trail is a WIRING bug — neither is a deployment fact,
	// so neither may be tolerated. Only the NDEF template can legitimately be
	// unavailable, for the https reason above.
	//
	// ⚠️ THE SENTENCE HERE USED TO OPEN "Both of these are genuine start-up failures"
	// WITH NOTHING FOR "these" TO POINT AT — the paragraph in front of it is about Q08.
	// It was written in the same change set that corrected five other dangling
	// references, which is the whole lesson: a comment that names its subject cannot
	// drift onto a different one.
	encodeWrapper, err := encode.NewKEKWrapper(cfg.TagKEK)
	if err != nil {
		return err
	}
	// It takes the SAME audit recorder every other writer takes, and the reason is the
	// tenth in this function: ADR 0017 §5.2 writes the inventory row BEFORE the chip's
	// first irreversible command, so the row and its `plaque.loaded` entry have to
	// share one transaction — an entry that survived a rolled-back INSERT would be
	// evidence for a plaque that does not exist.
	encodeRows, err := encode.NewDBRows(data, trail)
	if err != nil {
		return err
	}
	var encoder handler.PlaqueEncoder
	// ONE value for the chip and for the drawing: the encode relay builds the plaque's
	// NDEF template from it, and the panel's plaque drawing (M12-12) builds the plaque's
	// QR code from it (handler.PlaqueDrawingsFrom, below). Joined once, so the two
	// cannot name different hosts.
	plaqueTapBase := handler.PlaqueTapBase(cfg.BaseURL)
	encodeStore, err := encode.NewStore(encode.Config{
		Rows:    encodeRows,
		Wrapper: encodeWrapper,
		// The tap URL, not the site root: this is what sun.BuildTapNDEF turns into
		// the plaque's NDEF record, and the plaque must open the tap page.
		// handler.TapPath is the route's own constant, so the plaque and the router
		// cannot drift apart.
		BaseURL: plaqueTapBase,
	})
	switch {
	case err != nil:
		// NOT FATAL, and loud rather than silent: the three routes are still mounted
		// (dashboard.go's rule about a complete routing table) and answer 503 with a
		// named fault, so an operator gets an explanation instead of a 404.
		slog.Warn("no plaque encode relay in this deployment: POST /admin/plaques/encode will refuse every round",
			"err", err, "base_url_scheme_must_be", "https")
	default:
		encoder = encodeStore
		// Close wipes every live session's key material and waits for in-flight steps
		// (ADR 0017 §6 md. 7). "The process will exit eventually" is exactly the answer
		// that item rejects.
		defer func() {
			if err := encodeStore.Close(); err != nil {
				slog.Error("the plaque encode store did not shut down cleanly", "err", err)
			}
		}()
	}

	// The business's brand, WRITE side (M10 WL-4, wired by WL-7): the Account editor's
	// three routes. It takes the same audit recorder every writer takes, because each
	// write and its tenant.brand_updated row share one transaction (RecordTx); the role
	// gate and the "is this the logo gate's output" check are inside it, so a route
	// that reached it without the handler's own checks still could not store a brand an
	// owner did not set or bytes the re-encoder did not write.
	brandWriter, err := tenant.NewBrands(data, trail, slog.Default())
	if err != nil {
		return err
	}

	// PANEL PASSWORD RECOVERY (M7-04 phase B) — the flow that lets an operator who
	// cannot sign in get back in without another owner doing it for them.
	//
	// 🔴 THE DELIVERY CHANNEL IS WHAT TAPPA_RESET_DELIVERY SAYS, AND THE SHIPPED
	// ConfigMap SAYS "email" SINCE 2026-10-09 (ADR 0022 §12 and its EM-5B note: a deploy
	// decision, taken after the user's SES steps and EM-5B's prerequisites; "none"
	// before it). Unlike invitations there is no interim channel, because the interim
	// channel would be "show the link to whoever typed the address into a public
	// form", which ADR 0015 identifies as the one thing standing between minting and
	// account takeover. config.ResetDelivery carries the argument in full.
	//
	// WHAT nil DOES ("none"): the request form says, before anything is typed, that
	// this deployment cannot send a link — and the POST answers without resolving the
	// address, minting a row or retiring anybody's pending link. The alternative
	// (mint and fail to send) would manufacture the harm ADR 0015 accepts, for no
	// benefit at all.
	//
	// WHAT "email" BUILDS (M10 EM-5): the SMTP transport from the settings config.Load
	// has already validated (mail.New — its errors name a field, never a value), and
	// the channel that renders the e-mail and hands it to it. NewAdminReset then starts
	// the outbox's worker, so the send is off the request path (ADR 0022 §6); the
	// shutdown sequence below drains it.
	//
	// 🔴 THE TRANSPORT GOES OUT ONLY THROUGH THE ONE BREAKER (M10 EM-7A, ADR 0022 §9):
	// the process-wide ceiling counts EVERY send — recovery link, change notice,
	// invitation — so it is built once, around the one transport, and every e-mail
	// channel is given the breaker, never the transport. NewEmailResetChannel takes
	// *mail.Breaker, and TestBreakerWiring_TheTransportReachesTheChannelsOnlyThroughOneBreaker
	// reads this function to hold the rest.
	//
	// 🔴 ONE TRANSPORT AND ONE BREAKER FOR BOTH E-MAIL FLOWS (M10 EM-7B). When EITHER flow
	// is "email" exactly one mail.New and one mail.NewBreaker run here, and that one
	// breaker is what the reset channel and the invitation route are given: one relay,
	// one SMTP identity, one count. With both flows off nothing is built — config.Load
	// has not even read the transport's settings.
	//
	// 🔴 THE PER-MAILBOX CAP IS THE INVITATION ROUTE'S ALONE (M10 EM-7C, ADR 0022's
	// EM-7C note): built below, in the invitation arm, around this one breaker, and
	// counted per BUSINESS and mailbox. The reset channel is given the breaker itself:
	// a recovery e-mail's per-recipient ceiling is one live link per account
	// (internal/adminauth), which never refuses an owner who holds no live link — a
	// count per mailbox did (EM-7C round 2, measured). Both wiring tests read this
	// function to hold the shape.
	//
	// 🔴 M14-17: THE ONE CAP IS BUILT HERE, BESIDE THE ONE BREAKER, because two flows now take it:
	// the invitation route (scope = the business) and the registration letters (scope "signup",
	// ADR 0031 §5.10's per-recipient cap). Still exactly one mail.NewRecipientCap around the one
	// breaker (TestBreakerWiring_…); the reset channel still takes the breaker itself.
	var (
		breaker      *mail.Breaker
		recipientCap *mail.RecipientCap
	)
	if cfg.ResetDelivery == config.ResetDeliveryEmail || cfg.InviteDelivery == config.InviteDeliveryEmail {
		transport, err := mail.New(cfg.Mail)
		if err != nil {
			return fmt.Errorf("main: building the e-mail transport: %w", err)
		}
		if breaker, err = mail.NewBreaker(transport, mail.BreakerConfig{Log: slog.Default()}); err != nil {
			return fmt.Errorf("main: building the e-mail breaker: %w", err)
		}
		if recipientCap, err = mail.NewRecipientCap(breaker); err != nil {
			return fmt.Errorf("main: building the per-mailbox cap: %w", err)
		}
	}
	var resetChannel handler.ResetChannel
	switch cfg.ResetDelivery {
	case config.ResetDeliveryNone:
		resetChannel = nil
	case config.ResetDeliveryEmail:
		if resetChannel, err = handler.NewEmailResetChannel(breaker, cfg.BaseURL, slog.Default()); err != nil {
			return err
		}
	default:
		// Unreachable (config.Load refuses every value outside the closed set). It is
		// written anyway because an unreachable branch that fails CLOSED is what stops
		// the next person's new case from silently defaulting to "no delivery, but the
		// screen says a link is on its way".
		return fmt.Errorf("main: TAPPA_RESET_DELIVERY=%q passed config validation but nothing implements it", cfg.ResetDelivery)
	}
	resets, err := adminauth.NewResets(data, cfg, adminauth.WithWorkGate(passwordWork))
	if err != nil {
		return err
	}
	resetFlow, err := handler.NewAdminReset(resets, resetChannel, trail, cfg, slog.Default())
	if err != nil {
		return err
	}
	// "Delete my account" in the staff app (M16-37): the panel's own staff service, so the request
	// revokes in SignOutPhones' order and the People card reads its trail row, and the owners' notices
	// (Q46 (b)) -- a bounded background queue of its own around the ONE breaker, sending only under
	// TAPPA_RESET_DELIVERY=email (the switch of every letter to an administrator's own address), the
	// owners and their addresses read by the recovery flow's resets. It is drained beside the reset
	// outbox at shutdown (drainers, below).
	ownerNotices, err := handler.NewEmailOwnerNotices(breaker, cfg.ResetDelivery == config.ResetDeliveryEmail, resets, cfg.BaseURL, trail, slog.Default())
	if err != nil {
		return err
	}
	if err := app.ServeDeletion(staff, ownerNotices); err != nil {
		return err
	}
	// THE STAFF APP PASSWORD (M16-51, ADR 0051 §2.2, §2.3): the link service is built always and shares
	// the ONE work gate (its cost-12 digest is password work like every other); the person notices -- a
	// bounded background queue of their own around the ONE breaker, sending only under
	// TAPPA_INVITE_DELIVERY=email, the switch of every letter to an employee's own address -- are built
	// always too (M16-52 and M16-55 add kinds). The HTTP surface exists only while
	// TAPPA_STAFF_PASSWORD_TENANTS names a business (openStaffPasswords); both queues drain at shutdown.
	staffSigninService, err := adminauth.NewStaffPasswords(data, cfg, adminauth.WithWorkGate(passwordWork))
	if err != nil {
		return err
	}
	personNotices, err := handler.NewEmailPersonNotices(breaker, cfg.InviteDelivery == config.InviteDeliveryEmail, staffSigninService, cfg.BaseURL, trail, slog.Default())
	if err != nil {
		return err
	}
	staffLinks := handler.NewEmailStaffLinks(breaker, cfg.InviteDelivery == config.InviteDeliveryEmail)
	staffSigninFlow, err := openStaffPasswords(cfg, staffSigninService, staffLinks, personNotices, trail, app, slog.Default())
	if err != nil {
		return err
	}
	// A nil Mounter while off (NewRouter skips it); the flow's Drain is nil-safe, so it is drained either way.
	var staffSigninPage httpx.Mounter
	if staffSigninFlow != nil {
		staffSigninPage = staffSigninFlow
	}
	slog.Info("staff app sign-in", "enabled", staffSigninFlow != nil)

	// THE PANEL IS GIVEN THE RECOVERY FLOW AS ITS CHANGE NOTIFIER (M10 EM-9), which is
	// why the recovery flow is wired ABOVE it: a change of one's own password from the
	// Account section sends the same "your password was changed" notice a spent
	// recovery link does, through the same channel and the same TAPPA_RESET_DELIVERY
	// switch — with "none", neither sends and both write the notice row that says so.
	//
	// THE INVITATION ROUTE IS WHAT TAPPA_INVITE_DELIVERY SAYS (M10 EM-7B, ADR 0022 §7).
	// "panel" — the shipped ConfigMap's value until 2026-10-09, "email" since (ADR 0022's
	// EM-5B note) — is the panel as it always was: the link on the manager's screen.
	// "email" gives the panel the invitation route built on
	// the per-mailbox cap (M10 EM-7C) around the ONE breaker above — an invitation is
	// counted by both AND may be refused by either, and the cap's question is asked
	// before anything is minted — and the panel then mails each link to the employee's
	// own address; NewAdminAuth refuses the option without the mode and the mode
	// without the option. Switching the ConfigMap is a deploy decision (§12).
	// The Venues page prints the GPS radius the decision engine uses -- its own value,
	// not a second read of the configuration (M12-34).
	panelOptions := []handler.AdminAuthOption{handler.PlaqueDrawingsFrom(plaqueTapBase),
		handler.GPSRadiusFrom(checkins.GPSRadiusM())}
	// The business-day settings (M15-07): the panel's four cards and their review. It reads
	// the switch through the SAME directory the tap's prediction reads, so the status line
	// and the engine answer "is the rule on" by one gate.
	dayCutoffs, err := tenant.NewDayCutoffs(data, trail, directory, slog.Default())
	if err != nil {
		return err
	}
	// M17-31: a business-day change in a locked week is refused (coarse by level).
	dayCutoffs.CheckWeeks(worklock.CutoffCheck)
	panelOptions = append(panelOptions, handler.BusinessDays(dayCutoffs))
	// The Spike's "Time claims" (M15-18): the list from the panel's read side, the focus and the
	// decision from the same claim service the tap surface submits through.
	panelOptions = append(panelOptions, handler.PunchClaims(records, claims))
	switch cfg.InviteDelivery {
	case config.InviteDeliveryPanel:
		// No e-mail transport: the integration API's invitation requests wait in the queue (an
		// employee it opens shows activationEmail "queued") and the owner shows a link on the panel.
		log := slog.Default()
		log.Info("the invitation queue is off: TAPPA_INVITE_DELIVERY is panel, so no invitation is e-mailed")
	case config.InviteDeliveryEmail:
		invitations, err := handler.NewEmailInvitations(recipientCap, cfg.BaseURL)
		if err != nil {
			return err
		}
		panelOptions = append(panelOptions, handler.InvitationsByEmail(invitations))
		// K-17's INVITATION QUEUE (M11 API-6, ADR 0028 §9): the integration API asks for
		// invitations and this worker sends them -- through the SAME transport and per-mailbox cap
		// as the panel's press (one set of ceilings, ADR 0022 §9) and the same invite.Manager (one
		// code key). It is a job of K-19's worker: it runs for a tenant the worker hands it, never
		// across tenants.
		queue, err := invite.NewQueue(invites, invitations.QueueSink(slog.Default()), trail, data)
		if err != nil {
			return err
		}
		if err := work.Add(queue); err != nil {
			return err
		}
	default:
		// Unreachable (config.Load refuses every value outside the closed set) and
		// written for the reason the reset switch's default is: a new value must fail
		// closed, never default to "the screen says the link was mailed".
		return fmt.Errorf("main: TAPPA_INVITE_DELIVERY=%q passed config validation but nothing implements it", cfg.InviteDelivery)
	}
	// THE INTEGRATION API'S KEYS (M11 API-3, ADR 0028 §3): the owner's panel issues, lists and
	// revokes them. Every build but the sandbox's issues tt_live_ keys (§11, K-10; API-11 gives
	// the sandbox build its own prefix). The /v1 chain that resolves them is API-4's.
	apiKeys, err := apikey.NewKeys(apiKeyPrefix, cfg.APIKeyHMACKey.Reveal(), data, trail)
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.IntegrationKeys(apiKeys))
	// A grant's deactivation budget alert names its app through the registry's resolver (ADR 0047 §8.7).
	apiKeys.NameAppsWith(data)
	// THE "CONNECTED APPS" AUTHORIZATION SERVER (issue #37, ADR 0047): the panel's consent and the
	// token endpoint's surface share one server over the pool and the trail (oauth.go).
	oauthServer, oauthTokens, err := openOAuth(cfg, data, trail, slog.Default())
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.OAuthConsent(oauthServer))
	// THE WEBHOOK ENDPOINT (M11 API-9, ADR 0028 §6, §7): the owner's one endpoint and its test ping,
	// sent through internal/egress -- the SSRF-safe client, the only defence while egress is open. It
	// is built whenever TAPPA_WEBHOOK_KEK is set, which config.Load requires outside dev; a dev
	// deployment without the KEK gets a panel that says the webhook is not configured. The client
	// refuses the node's own and the ingress's addresses (TAPPA_WEBHOOK_BLOCKED_ADDRESSES), required
	// outside dev too; in dev the registry rules alone apply.
	if cfg.WebhookKEK.Len() > 0 {
		webhookEgress, err := egress.New(egress.Options{
			Blocked:                       cfg.WebhookBlockedAddresses,
			DevelopmentWithoutBlockedList: cfg.Env == config.EnvDev,
		})
		if err != nil {
			return err
		}
		webhookEndpoints, err := endpoints.New(cfg.WebhookKEK.Reveal(), data, trail, webhookEgress)
		if err != nil {
			return err
		}
		// The owner's acts that may let a waiting delivery go put the business into K-19's set after
		// their commit (M11 API-10): a resend from the delivery log, and switching the endpoint on,
		// re-addressing it and rotating its key (each may open a gate a delivery is held at).
		webhookEndpoints.NoticeWorkTo(work)
		panelOptions = append(panelOptions, handler.IntegrationWebhook(webhookEndpoints))
		// THE WEBHOOK SENDER (M11 API-10, ADR 0028 §6): a job of K-19's worker, through the SAME
		// egress client as the ping -- one SSRF gate for every request to an owner's address. It runs
		// for a business the worker hands it (a tap, an approval, an API call, a resend), never across
		// businesses, and drains with the worker beside the HTTP server's Shutdown.
		deliveries, err := delivery.New(cfg.WebhookKEK.Reveal(), data, webhookEgress, slog.Default())
		if err != nil {
			return err
		}
		if err := work.Add(deliveries); err != nil {
			return err
		}
	}
	// THE MANAGER INVITATION (M14-15, ADR 0031 §5.11): issued, listed and cancelled by the owner, accepted
	// by the invitee through ADR 0031 §5.2's identity_accept_invite / _new. Built always; its routes are
	// mounted only while TAPPA_ADMIN_IDENTITY is on, and its e-mail rides the invitation transport above
	// (one per-mailbox cap, one breaker).
	adminInvites, err := adminauth.NewAdminInvites(data, cfg, adminauth.WithWorkGate(passwordWork))
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.AdminInvitations(adminInvites))
	// MEMBERSHIP MANAGEMENT (M14-16, ADR 0031 §5.12): disable / enable a membership and the two steps of
	// an ownership transfer, under the last-owner invariant. Built always; its routes are mounted only
	// while TAPPA_ADMIN_IDENTITY is on. The same audit recorder: each change's row is written in the
	// change's own transaction.
	memberships, err := adminauth.NewMemberships(data, trail)
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.AdminMemberships(memberships))
	// THE MANAGER LINK (M17-51, ADR 0037 §4): the owner's link screen, the Managers page's link column, the panel
	// home's band -- the employees' own service, whose Link and Unlink are one of the link's two writers.
	panelOptions = append(panelOptions, handler.ManagerLinks(staff))
	// THE SCOPE ON EVERY PANEL SURFACE (M17-04, ADR 0052 Ç1): a branch manager's selected branch (M17-10's
	// panel.branch) and the owner's mode-and-scope press on the Managers page.
	panelPrefs, err := adminauth.NewPreferences(data)
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.PanelPreferences(panelPrefs))
	// M17-06: the person card's screens (employeecard.go) -- the same Staff the roster writes through.
	panelOptions = append(panelOptions, handler.EmployeeCard(staff))
	// Q13 S6: the owner's "anonymise this person" on the card -- offered only while the retention period is
	// configured (the Q13 legal gate; off, its routes answer 404 and the card draws nothing of it).
	panelOptions = append(panelOptions, handler.PersonAnonymisation(staff, cfg.Retention.Set()))
	// Q13 S7: the owner's "anonymise people past retention" on People -- the same gate, and the period it measures by.
	retentionDays, retentionOn := cfg.Retention.Days()
	panelOptions = append(panelOptions, handler.RetentionAction(staff, retentionDays, retentionOn))
	// M17-55 (U9): the connection mark the Work Hours and Overtime pages, the card's Work hours and the files read.
	// M17-54 reads the same option: it draws the connected system's fields read only and refuses their presses early
	// (fail-open on a failed read: the domain reads the mark again in each write's own transaction).
	panelOptions = append(panelOptions, handler.Connection(staff))
	managerScopes, err := adminauth.NewScopes(data, trail)
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.ManagerScopes(managerScopes))
	// LEAVE'S WRITE PATH (M17-22, ADR 0052 Ç4): mark, confirm, cancel and decide, in one model.
	leaveWrites, err := leave.New(data, trail)
	if err != nil {
		return err
	}
	// THE EMPLOYEE'S OWN LEAVE REQUEST (M17-56, U5): GET and POST /me/leave, the tap session's page. The person is the
	// session's (the same verifier as the tap); the write is the leave service's, born pending, marked with the requester.
	myLeave, err := myleave.New(leaveWrites, sessions, trail, cfg, slog.Default())
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.LeaveWrites(leaveWrites), handler.HRSettings(leaveWrites))
	// THE LEAVE SCREENS (M17-25): the card's annual section and allowance writes, the review page's pending block.
	panelOptions = append(panelOptions, handler.LeaveScreens(leaveWrites))
	// THE VOID OF A RECORD (M17-29, ADR 0052 Ç3): the parity release switch's first caller (FD-1) -- off for a
	// business, the route answers 404 and no void is born.
	punchVoids, err := void.New(data, trail, cfg.Parity.On, slog.Default())
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.PunchVoids(punchVoids))
	// THE SHIFT PLAN'S WRITE (M17-14, ADR 0052): a replace of a person's days at one unit, under the plan lock. A day
	// label is a planned leave record of the same model (M17-23, Ç4): leave is the label arm's other half (WithLeave),
	// the grid's label reader (WithLabels) and the plan log's label lines (WithLogLabels).
	shiftPlan, err := shifts.New(data, shifts.WithLabels(leaveWrites), shifts.WithLeave(leaveWrites), shifts.WithLogLabels(leaveWrites), shifts.WithTrail(trail))
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, handler.ShiftPlan(shiftPlan))
	// THE SHIFTS PAGE (M17-16): the same service's reads, the members' column preferences and the business's leave
	// divisor (M17-23: the contract split's).
	panelOptions = append(panelOptions, handler.ShiftGrid(shiftPlan), handler.ShiftBulk(shiftPlan), handler.PanelColumns(panelPrefs), handler.HRDivisor(leaveWrites))
	// M17-17: the Shifts page's editor and cover search (shifts) and its day types (leave's one gate and counter reader).
	panelOptions = append(panelOptions, handler.ShiftEditor(shiftPlan), handler.ShiftLeave(leaveWrites))
	// THE WORK HOURS PAGE (M17-34, ADR 0052/0053): the grid's reader over the single path (leave's labels, the Q70 bit)
	// is also the week lock's Freezer -- the snapshot is the figures the page draws. The page and the lock exist only
	// for a business on the parity release switch (FD-1), asked through the ledger reader's one key.
	workHoursGrid, err := grid.New(data, leaveWrites, slog.Default())
	if err != nil {
		return err
	}
	// M17-38: the overtime reader's sources -- the same parity switch, leave's credit source (grid.Credits) and the
	// week source: grid.SnapshotWeeks scores a locked week from its snapshot (T7 (a), T10 (a)).
	workHoursGrid.UseOvertime(records.UsesParity, leaveWrites, grid.SnapshotWeeks{})
	weekLocks, err := worklock.New(data, trail, records.UsesParity, workHoursGrid, slog.Default())
	if err != nil {
		return err
	}
	// M17-47 (ADR 0054 D6): the tap engine's step after the verdict asks the same switch the week lock's writers ask.
	checkins.UseWeekLockSwitch(records.UsesParity)
	// The pre-lock list's leave counts are the leave domain's (M17-31 choice 13).
	weekLocks.CountLeave(leaveWrites)
	weekLocks.CountDays(workHoursGrid)
	// M17-35: the day modal reads through the same grid reader (one path: the modal's figures are the row's), its leave
	// section through leave's quick reader and its bins through the void's own gate (Voidable).
	panelOptions = append(panelOptions, handler.WorkHours(handler.WorkHoursDeps{
		Grid: workHoursGrid, Units: shiftPlan, Lock: weekLocks, On: records.UsesParity, Invalid: grid.ErrInvalid,
		Export: workHoursGrid, Person: workHoursGrid, TooMany: grid.ErrTooMany,
		Day: workHoursGrid, Leave: leaveWrites, Voidable: punchVoids, UnknownPerson: grid.ErrUnknownPerson,
		Manual: entries, Reviews: reviewer,
	}))
	// THE OVERTIME PAGE (M17-40): the month's rows from the employees' own service (the view in the statement), the
	// figures from the overtime reader above, the business's day from the plan's service, behind the same switch.
	// T5's rule (b) is set at the page's call site; the instant is the request's (Now nil: time.Now).
	panelOptions = append(panelOptions, handler.Overtime(handler.OvertimeDeps{
		Rows: staff, Figures: workHoursGrid, Today: shiftPlan, On: records.UsesParity, TooMany: grid.ErrTooMany,
	}))
	// THE OVERTIME RELEASE'S ANNOUNCEMENT (T21 (a)): behind the Overtime page's own gate above (the same switch), for head
	// office alone, dismissed per membership in the members' preferences (migration 00165).
	panelOptions = append(panelOptions, handler.PanelAnnouncements(panelPrefs))
	// THE LIVE QR SCREENS (M16-20, ADR 0045 §2.5): only while TAPPA_LIVE_QR_KEY is set -- the panel's
	// screens block and its two writes, and the screen page (liveScreen, a nil Mounter when off).
	liveQROptions, liveScreen, err := openLiveQR(cfg, data, trail, tap, app, slog.Default())
	if err != nil {
		return err
	}
	panelOptions = append(panelOptions, liveQROptions...)
	panelAuth, err := handler.NewAdminAuth(admins, trail, records, records, reviewer, staff, invites, venues, plaques, entries, rules, ruleWriter, books, accounts, brandReader, brandWriter, encoder, resetFlow, cfg, slog.Default(), panelOptions...)
	if err != nil {
		return err
	}

	// THE TWO LOGO ROUTES (M10 WL-6, ADR 0024 §5): GET /admin/brand/logo/{sha} and
	// GET /t/logo/{sha}. They are given the panel and the tap handlers rather than a
	// middleware of their own, so each route runs its surface's chain and spends that
	// surface's budgets -- the panel's flood and session limiters, and the one
	// TapLimiter GET /t and POST /api/checkin are metered by.
	logos, err := handler.NewBrandLogos(brandReader, panelAuth, tap, slog.Default())
	if err != nil {
		return err
	}

	// "DELETE A BUSINESS ACCOUNT" (M16-55, ADR 0051 §2.9): /account-deletion. The employee section always; the
	// owner form only under TAPPA_BUSINESS_DELETION=on -- then the panel's own Manager proves ownership with
	// the panel sign-in's budgets (SignInBudgets: the same limiters), the request is the business's own
	// transaction (tenant.BusinessDeletions), and the receipt and the other owners' notice ride the two
	// notice queues. Off, nothing but the config is handed in: no password comparison can be reached.
	var accountDeletion *handler.AccountDeletion
	if cfg.BusinessDeletion {
		deletions, err := tenant.NewBusinessDeletions(data, trail, slog.Default())
		if err != nil {
			return err
		}
		if accountDeletion, err = handler.NewAccountDeletion(cfg, admins, deletions, personNotices, ownerNotices, panelAuth.SignInBudgets(), slog.Default()); err != nil {
			return err
		}
	} else if accountDeletion, err = handler.NewAccountDeletion(cfg, nil, nil, nil, nil, handler.SignInBudgets{}, slog.Default()); err != nil {
		return err
	}
	slog.Info("business deletion owner form", "enabled", cfg.BusinessDeletion)

	// The PUBLIC surface (M7-01): the landing page at / and the four legal documents
	// under /legal. Until this line the root of the site answered 404 — the router
	// registered /healthz and /static/* at the top level and nothing else (2026-11-27:
	// and /favicon.ico, the same asset handler — internal/httpx.FaviconPath).
	//
	// 🔴 IT TAKES NO POOL, NO SESSION MANAGER AND NO AUDIT SINK, AND THAT IS THE
	// SECURITY DECISION RATHER THAN A CONVENIENCE. Every other feature above is handed
	// all three; this one is handed none, so no handler on it can reach the database,
	// read a cookie or write a row. internal/handler.Marketing records why that shape
	// is what replaces the panel's protections on a surface that has no identity to
	// protect.
	//
	// ⚠️ M7-06 GAVE IT ONE READER AND THE SENTENCE ABOVE STILL HOLDS. `texts` is the
	// legal-document SNAPSHOT, whose only method takes no context and returns no
	// error — it cannot query, so the pool stays out of reach of the one surface that
	// is deliberately unmetered.
	//
	// IT IS MOUNTED LAST for readability only — chi matches on the pattern, not on
	// registration order, and these paths overlap with nothing above.
	marketing := handler.NewMarketing(texts, slog.Default(), cfg.APIHost, cfg.BaseURL)
	// M16-55: /legal/cookies lists the business deletion step cookie only while its owner form is on.
	marketing.ServeBusinessDeletion(cfg.BusinessDeletion)

	// 🔴 THE SIGN-UP WIZARD (M7-02) — THE FIRST PATH IN THIS PROCESS THAT CREATES A
	// TENANT. Until this line, `INSERT INTO tenants` existed only in the seed fixture
	// and in test helpers, which is the fact migration 00011 built a risk boundary on
	// and said in writing would expire here.
	//
	// IT TAKES THE SAME audit RECORDER EVERY OTHER WRITER TAKES, and the reason is
	// the strongest of the eight: a registration is tenant + venues + first operator
	// in ONE transaction, and internal/domain/signup uses RecordTx so the trail row
	// shares that transaction. A registration that half-happened would leave a
	// `tenants` row nobody can sign into, cannot be deleted (§4.6) and holds the VAT
	// number against the customer's own second attempt.
	//
	// M14-17 (ADR 0031 §5.10): the trail row is the database's now (identity_claim_signup writes
	// signup.completed in the registration's own transaction), so the provisioner takes none; a
	// registration is a DRAFT until its link is confirmed (adminauth.SignupClaims), and the link
	// goes out through the one per-mailbox cap (scope "signup") when TAPPA_RESET_DELIVERY=email --
	// on a dev or sandbox installation without e-mail it is shown on screen, and anywhere else the
	// wizard takes no registrations (the user's decision of 2026-10-26).
	provisioner, err := signup.NewProvisioner(data, slog.Default())
	if err != nil {
		return err
	}
	signupClaims, err := adminauth.NewSignupClaims(data, cfg, adminauth.WithWorkGate(passwordWork))
	if err != nil {
		return err
	}
	var signupMailer handler.SignupMailSender
	if cfg.ResetDelivery == config.ResetDeliveryEmail {
		signupMailer = recipientCap
	}
	// The VIES checker is the one built before the operator surface above -- the process's
	// only outbound HTTP client, shared with the operator's VAT re-check.
	signupFlow, err := handler.NewSignup(provisioner, signupClaims, vies, signupMailer, cfg, slog.Default())
	if err != nil {
		return err
	}
	// The drafts' fixed-period sweep (R17), for the life of the process.
	go signupFlow.SweepEvery(ctx, time.Hour)
	// The identity event log's 90 days (R17) and, since 00103, the address change links a day after they
	// were spent, cancelled or expired (T294, ADR 0044 §5.9): identity_sweep_events, beside the drafts'.
	go sweepIdentityEventsEvery(ctx, data, identityEventSweepPeriod, slog.Default())
	// Q13 S7's automatic job (U6 (b), option A): only when BOTH TAPPA_RETENTION_DAYS and TAPPA_RETENTION_AUTO_TENANTS
	// are set; it never takes a row linked to a panel sign-in (retentionjob.go).
	startRetentionJob(ctx, cfg, staff, pages.AnonymisedName, slog.Default())

	// READINESS (M8-01). /healthz is registered by the router itself and is given
	// nothing; this is the endpoint that IS given the pool, because "can this process
	// serve a tap?" cannot be answered without one.
	//
	// 🔴 IT TAKES THE POOL AND NOT ONE OF THE NINE SERVICES ABOVE, deliberately. Every
	// service here reads or writes tenant data, and a readiness check that called one
	// would need a tenant to name — internal/db.Ping records why a tenant-scoped read
	// cannot answer this question at all (0 rows on a healthy database, because
	// tappa_app is NOBYPASSRLS outside WithTenant).
	//
	// 🔴 AND IT IS `data.Ping`, A BOUND METHOD, RATHER THAN `data`. A security audit
	// measured what the earlier spelling did: the parameter was a one-method interface
	// (correct on its own terms) but the VALUE was the pool wrapper, so *db.DB entered
	// internal/handler for the first time — and that wrapper also carries the six
	// context-less resolvers, in a package that already imports internal/db. Handing
	// over the method value hands over one call and no object: there is nothing to
	// type-assert back to. Passing `data` here no longer compiles, which is the same
	// class of guarantee as goose not being a module dependency.
	ready, err := handler.NewHealth(data.Ping, slog.Default())
	if err != nil {
		return err
	}

	// THE INTEGRATION API (M11 API-4): /v1 on TAPPA_API_HOST, or nothing (a nil Mounter, which
	// NewRouter skips). It is handed the pool, K-19's worker, the panel's venue domain (API-5), the
	// panel's employee domain (API-6) and the panel's report reader (API-14); api.go says the rest.
	// The sandbox build's simulation (sandbox.go); none in the production build (nosandbox.go).
	extensions, err := sandboxExtensions(cfg, data, work, slog.Default())
	if err != nil {
		return err
	}
	integrationAPI, err := openAPISurface(cfg, data, work, venues, staff, extensions, records, leaveWrites, weekLocks, shiftPlan, slog.Default(), oauthServer)
	if err != nil {
		return err
	}
	// The worker starts once every job is added (the invitation queue, above).
	if err := work.Start(ctx); err != nil {
		return err
	}

	// THE ASSET TABLE THE PAGES VERSION THEIR URLS WITH (internal/httpx/static.go). Hashed
	// here from the same embedded tree the router serves, so the ?v= a page writes is the
	// one the file server pins.
	assets, err := web.HashAssets(web.Static())
	if err != nil {
		return err
	}

	// THE NATIVE APP'S ASSOCIATION FILES (M16-08): each served only while its platform is configured.
	// The start-up line says which, in both states, so "not served" is read rather than inferred.
	appLinks, err := handler.NewAppLinks(cfg.BaseURL, cfg.AppAppleTeamID, cfg.AppAndroidSignerSHA256)
	if err != nil {
		return err
	}
	slog.Info("app association files", "apple_app_site_association", cfg.AppAppleTeamID != "",
		"assetlinks", len(cfg.AppAndroidSignerSHA256) > 0)

	// THE PROCESS'S ONE http.Server: the panel, the tap surface, the operator's host and
	// the integration API's host are routes of the same handler (httpx.NewRouter routes
	// by host), so every bound here covers all of them. Its three timeouts are set by
	// applyTimeouts and argued at productionTimeouts (server.go).
	srv := &http.Server{
		Addr:        cfg.Addr,
		BaseContext: assetContext(assets),
		Handler:     appRouter(cfg, slog.Default(), activation, tap, app, panelAuth, panelAuth.InviteAcceptance(), panelAuth.EmailUndo(), logos, marketing, signupFlow, resetFlow, ready, handler.NewBrandTheme(), operatorSurface, integrationAPI, oauthTokens, devTools, appLinks, liveScreen, myLeave, staffSigninPage, accountDeletion),
		// NO WriteTimeout, deliberately (WL-9 round 3): a recorded tap's confirmation
		// may be written up to resultBrandWait after httpx.RequestTimeout, and a shorter
		// WriteTimeout hands the client EOF while the access record says 200 (measured;
		// TestServer_SetsNoWriteTimeoutThatCutsAConfirmation). Nor an http.TimeoutHandler
		// around the router, for the same reason: measured, it answers 503 over a
		// written record, and that test does not see it (ADR 0023, WL-9 note).
		//
		// 🔴 SET, RATHER THAN LEFT AT GO'S 1 MiB DEFAULT (M8-03 round 4). Every
		// header this process reads is caller-supplied and unauthenticated, and the
		// default ceiling is what made a 900 KB X-Request-Id — and therefore a
		// 921 757-byte log line — possible at all. httpx.MaxRequestIDLen bounds THAT
		// header; this bounds the ones no rule has been written for. Neither
		// substitutes for the other, and httpx.MaxHeaderBytes carries the arithmetic
		// behind 16 KiB.
		MaxHeaderBytes: httpx.MaxHeaderBytes,
	}
	applyTimeouts(srv, productionTimeouts)

	errCh := make(chan error, 1)
	go func() {
		// Safe to log, here and in ListenAndServe's error on the fatal line: config.Load let through an IP
		// address or localhost and a port, nothing else (backlog T206, validAddr).
		slog.Info("listening", "addr", cfg.Addr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		// Drain in-flight taps before exiting: a dropped request is a lost
		// attendance record, and records are never lost (CLAUDE.md §4). The reset
		// outbox drains beside them; the deferred closes above run after both.
		slog.Info("shutting down")
		return shutdown(srv, httpShutdownGrace, drainers{resetFlow, signupFlow, work, panelAuth, ownerNotices, personNotices, staffSigninFlow}, handler.ResetDrainGrace)
	}
}

// assetContext is the server's BaseContext: every request's context carries the asset
// table, which is what makes layout's documentHead write /static/css/app.css?v=<hash>
// (web.AssetURL) and the file server pin it for a year.
//
// 🔴 IT IS INSTALLED HERE, ON THE SERVER, AND NOT AS A MIDDLEWARE IN httpx.NewRouter,
// and the reason is the tests. NewRouter is what most handler tests mount, and app.css
// is a build product (gitignored; CI builds it, a laptop may not): a table installed
// there would put a hash into every page those tests read only where the stylesheet
// was built, and change it with every CSS edit -- the byte goldens under
// internal/handler/testdata included. Installed on the server, the tests read the
// bare URL and production reads the versioned one;
// TestServer_PagesNameVersionedAssetsThatArePinned drives this function over the
// composed router, and TestServer_SetsTheAssetBaseContext holds run() to it.
func assetContext(assets *web.Assets) func(net.Listener) context.Context {
	return func(net.Listener) context.Context {
		return web.WithAssets(context.Background(), assets)
	}
}

// drainer is the one thing the shutdown sequence needs from the recovery flow,
// declared at the consumer (§7). handler.AdminReset.Drain is the implementation.
type drainer interface {
	Drain(ctx context.Context) error
}

// shutdown drains the HTTP server and the reset outbox AT THE SAME TIME, and returns
// when both are done — before run()'s deferred closes, so the database pool is still
// open for the outbox's last rows (ADR 0022 §6.6).
//
// 🔴 CONCURRENT, NOT SEQUENTIAL, AND THAT IS WHAT KEEPS THE KILL BUDGET.
// TestShutdownBudget_TheTwoGoWaitsFitInsideTheKubernetesGrace counts httpShutdownGrace
// and encode.DefaultCloseGrace and nothing else; a drain run AFTER Shutdown returned
// would add drainGrace to that sum without any test reading it (ADR 0022 B18: a 3 s
// sleep added here left the three budget tests green), and a drain run BEFORE Shutdown
// keeps the listener open for drainGrace, taking requests whose grants the closed
// outbox can only record undelivered. Started first, in its own goroutine, the
// sequence costs max(httpGrace, drainGrace) and closes the listener at once — and
// drainGrace nests inside httpGrace (TestShutdownBudget_TheResetDrainNestsInsideTheHTTPGrace).
// TestShutdown_DrainsTheResetOutboxAlongsideTheHTTPServer drives this function with a
// request in flight and a stuck send, and holds both halves: the listener refuses a new
// connection within 300 ms, and the total stays under T + D - margin.
//
// The outbox stops taking grants the moment the drain starts; a request still in
// flight that mints after that records its grants undelivered, synchronously, inside
// the HTTP drain (handler.AdminReset.dispatch).
func shutdown(srv *http.Server, httpGrace time.Duration, outbox drainer, drainGrace time.Duration) error {
	drained := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), drainGrace)
		defer cancel()
		drained <- outbox.Drain(ctx)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), httpGrace)
	defer cancel()
	httpErr := srv.Shutdown(ctx)
	return errors.Join(httpErr, <-drained)
}

// logBuild states which commit is serving.
//
// 🔴 THE LOG IS THE SURFACE, AND CHOOSING IT WAS THE DECISION IN THIS HALF OF
// M8-01. The alternatives were an HTTP header, a /healthz body and a /readyz body,
// and all three publish the running commit to anybody who asks: a revision tells an
// attacker exactly which code — and therefore which known defects — this deployment
// runs. It is not on §4.7's secret list and it is not a credential, but it is not
// free either, and nothing needed it to be public. Both channels that DO need it are
// already privileged: this line (the operator has the log) and `go version -m` on
// the artifact (the operator has the file). No flag was added for the same reason —
// `go version -m bin/tappa` already prints every field of this struct, and a
// -version flag would have been a second implementation of one fact.
//
// ⚠️ A MODIFIED TREE IS A WARNING, NOT AN INFO LINE. The revision in a binary built
// from a dirty checkout names a state that binary is NOT, so the deploy cannot be
// traced back to any commit at all. It is not refused — `make dev` and every
// developer build is modified, and a tool that refuses to run in development is a
// tool nobody runs — but a production process must be visibly different from one
// that can be traced, and severity is the field an operator filters on.
func logBuild(log *slog.Logger, b buildinfo.Build) {
	if b.Modified {
		log.Warn("build: this binary was compiled from a MODIFIED working tree, so its revision does not identify it", b.LogArgs()...)
		return
	}
	log.Info("build", b.LogArgs()...)
}

// unbuiltDelivery refuses a delivery mode this build does not implement (M10 EM-3).
// It used to refuse "email" for each flow until that flow's channel existed — the
// reset flow's line left with EM-5, the invitation's with EM-7B — and what is left is
// the closed set this build DOES implement: {none, email} for the reset flow and
// {panel, email} for invitations. config.Load already refuses every other value, so
// this is the second, build-side half of that rule: a value added to a closed set in
// internal/config without a channel here stops the boot, naming the variable, instead
// of reaching run()'s switches. Like config's own refusal it does not repeat the
// value: a value pasted into the wrong variable could be anything.
func unbuiltDelivery(cfg *config.Config) error {
	switch cfg.ResetDelivery {
	case config.ResetDeliveryNone, config.ResetDeliveryEmail:
	default:
		return fmt.Errorf("main: TAPPA_RESET_DELIVERY is not a delivery this build implements (ADR 0022 §5); "+
			"set it to %s or %s. The value is not repeated here", config.ResetDeliveryNone, config.ResetDeliveryEmail)
	}
	switch cfg.InviteDelivery {
	case config.InviteDeliveryPanel, config.InviteDeliveryEmail:
	default:
		return fmt.Errorf("main: TAPPA_INVITE_DELIVERY is not a delivery this build implements (ADR 0022 §7); "+
			"set it to %s or %s. The value is not repeated here", config.InviteDeliveryPanel, config.InviteDeliveryEmail)
	}
	return nil
}

// logHandler builds the process's base slog handler from the configuration.
//
// config.Load has already refused anything outside the closed set, so the switch
// below has no "unknown format" branch to get wrong: text is the default and json
// is the only alternative.
func logHandler(w io.Writer, cfg *config.Config) slog.Handler {
	opts := &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}
	if cfg.LogFormat == config.LogFormatJSON {
		return slog.NewJSONHandler(w, opts)
	}
	return slog.NewTextHandler(w, opts)
}

func parseLevel(s string) slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return slog.LevelInfo
	}
	return l
}

// kekRotationWarnEvery is how often an OPEN rotation window re-announces itself.
//
// It repeats rather than firing once because the state it describes is open-ended
// and dangerous in proportion to how long it lasts. A single line at start-up is
// invisible to the failure that matters: a pod that booted three weeks ago, mid
// rotation, on a step 3 nobody ever ran.
//
// ⚠️ THE RUNBOOK'S GATE MUST NOT DEPEND ON THIS INTERVAL, and an earlier version
// did: it grepped a five-minute log window for the OPEN line, so for a pod older
// than five minutes it only saw one when (uptime mod 15 min) < 5 min — right
// 5/15 = 33% of the time, and silently "closed" the other 67%. The gate now reads
// the START-UP line, which is always in the container's log, so this interval is
// a nagging cadence and nothing keys off it.
var kekRotationWarnEvery = 15 * time.Minute

// The two MUTUALLY EXCLUSIVE tokens the start-up line carries. They are the
// runbook's gate, and their whole design is that the gate reads a POSITIVE FACT
// instead of an absence.
//
// 🔴 WHY BOTH STATES ARE ANNOUNCED. The previous version logged only when the
// window was OPEN, so the operator's check was "grep finds nothing" — and nothing
// is what you also get from a raised log level, a rotated log, a log query typed
// against the wrong pod, or simply not having looked yet. "Closed" and "I cannot
// tell" were the same reading, on the one gate standing between an operator and
// destroying the escrow copy of a leaked KEK. Now exactly one of these appears at
// start-up, so:
//
//	kekWindowClosed present, kekWindowOpen absent -> genuinely closed
//	kekWindowOpen present                         -> genuinely open
//	NEITHER present                               -> UNKNOWN, and the runbook stops
//
// The closed line is INFO and fires once: it is a boot fact, like a version line,
// not an alarm. Making it a warning would train the operator to ignore the family
// of lines that includes the real one.
const (
	kekWindowOpen   = "kek_rotation_window=open"
	kekWindowClosed = "kek_rotation_window=closed"
)

func announceKEKRotationWindow(ctx context.Context, open bool, log *slog.Logger) {
	if !open {
		// The POSITIVE "closed" fact. Without it the runbook's gate would be
		// reading an absence, which is indistinguishable from not having looked.
		log.Info("KEK rotation window is CLOSED: this process accepts only the current tag KEK ("+
			kekWindowClosed+")",
			"variable", "TAPPA_TAG_KEK_PREVIOUS", "accepts_previous_kek", false)
		return
	}
	warn := func() {
		log.Warn("KEK rotation window is OPEN: this process still accepts the PREVIOUS tag KEK, "+
			"so a leaked key has not been retired yet ("+kekWindowOpen+"). Finish the rotation by "+
			"unsetting the variable and rolling out (deploy/README.md, KEK dondurme, step 3)",
			"variable", "TAPPA_TAG_KEK_PREVIOUS", "accepts_previous_kek", true)
	}
	warn()
	t := time.NewTicker(kekRotationWarnEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			warn()
		}
	}
}

// erasureNoticeFor is the operator surface's erasure notice: the queue when the switch is on, a NIL interface
// (the surface's no-op default) when it is off -- never a typed nil.
func erasureNoticeFor(on bool, q *tenant.ErasureQueue) operator.ErasureNotice {
	if !on || q == nil {
		return nil
	}
	return q
}
