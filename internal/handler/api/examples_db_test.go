package api

// examples_db_test.go -- the OpenAPI document's and the guide's request and answer examples are the
// SHIPPED handlers' answers (M11 API-12: "elle uydurma JSON yok"). One story -- the guide's -- runs
// through the real chain, the real domain, the real triggers and the real webhook sender against
// Postgres, and every answer is compared with its example in openapi.yaml: the same keys at every
// level, the same values except where a value is this run's own (an id, an instant, a cursor -- there
// the same kind of value: the same prefix, the same JSON type).
//
// THE STORY (the guide's, sections 4 to 10): two companies of one group, KF and KM. KF puts its
// location KF-VLT ("Valletta") and KM its department DEP-1 ("Production" -- a KM department is a
// location, plan §1's mapping note); KF puts two employees -- E-1042 with an address (its activation
// e-mail is queued) and E-1043 without one, then deactivates E-1043; KM puts M-2001. Each company has
// a webhook endpoint. Jane (KF) taps in at Valletta; Joe (KM) taps in at Valletta and, more than a
// minute later, out at Production -- plan §2 item 30's shift. The taps go through the tap path
// (checkin.Service.Record), so every punch of the examples is one the decision engine judged ok; the
// story waits about a minute for Joe's out (the repeat window). KF reads its location scope (Jane's in, Joe's in), KM its
// employer scope as a history range (Joe's in at KF's Valletta, his out at KM's Production), KF its
// directory (its two and KM's one); each company reads its timesheet of the day (Jane's open entry at
// KF, Joe's shift at KM). KF's sender posts Jane's punch; KF sends a test message.
//
// With -v the test prints every answer: that is how the examples were made (a fresh container,
// 2026-10-16) and how they are remade after a contract change.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/checkin"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/egress"
	"github.com/atknatk/tappa/internal/oauth"
	"github.com/atknatk/tappa/internal/webhook/delivery"
	"github.com/atknatk/tappa/internal/webhook/endpoints"
	"github.com/atknatk/tappa/test/fixtures"
)

// regexpSignature is the documented X-Taptime-Signature (components.parameters.Signature).
var regexpSignature = regexp.MustCompile(`^sha256=[0-9a-f]{64}$`)

// capturingSender records each post and answers 204 -- the receiver of the story.
type capturingSender struct {
	mu    sync.Mutex
	posts []capturedPost
}

type capturedPost struct {
	body   []byte
	header http.Header
}

func (c *capturingSender) Post(_ context.Context, _ egress.Endpoint, body []byte, header http.Header) egress.Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.posts = append(c.posts, capturedPost{body: append([]byte(nil), body...), header: header.Clone()})
	return egress.Result{Status: http.StatusNoContent}
}

func (c *capturingSender) all() []capturedPost {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]capturedPost(nil), c.posts...)
}

// exampleAnswer is one exchange of the story: what was sent and what came back.
type exampleAnswer struct {
	status int
	header http.Header
	body   []byte
	// request is the request's body (a write), or nil.
	request []byte
	// query is the request's query string (a read), or "".
	query string
}

// exampleStory is the story's answers by example name ("<operationId> <status>", "webhook punch",
// "webhook ping").
type exampleStory map[string]exampleAnswer

func runExampleStory(t *testing.T) exampleStory {
	t.Helper()
	w := newPunchWorld(t, unmetered, wiredEmployment(t))
	r := w.r
	story := exampleStory{}
	ctx := context.Background()
	record := func(name string, rec interface {
		Result() *http.Response
	}, body []byte, request []byte, query string) {
		res := rec.Result()
		story[name] = exampleAnswer{status: res.StatusCode, header: res.Header, body: body, request: request, query: query}
		t.Logf("example %s: %d\nrequest: %s%s\nanswer: %s", name, res.StatusCode, request, query, body)
	}
	must := func(name string, got, want int, body string) {
		if got != want {
			t.Fatalf("%s: %d %s, want %d", name, got, body, want)
		}
	}

	// The two companies: open APIs, company codes, keys, one group.
	newCompany := func(code string) punchBiz {
		var b punchBiz
		b.code = code
		b.id, b.admin = r.business(true)
		w.exec(`UPDATE tenants SET api_code = $2 WHERE id = $1`, b.id, code)
		b.raw, b.keyID = r.key(b.id, b.admin)
		return b
	}
	kf, km := newCompany("KF"), newCompany("KM")
	h := w.holding()
	t.Cleanup(func() {
		bg := context.Background()
		if _, err := r.owner.Exec(bg, `DELETE FROM holding_members WHERE holding_id = $1`, h); err != nil {
			t.Errorf("cleanup memberships: %v", err)
		}
		if _, err := r.owner.Exec(bg, `DELETE FROM holdings WHERE id = $1`, h); err != nil {
			t.Errorf("cleanup holding: %v", err)
		}
	})
	w.join(h, kf.id)
	w.join(h, km.id)

	// Locations (section 4).
	putLocation := func(b punchBiz, ref, body, example string) uuid.UUID {
		rec := r.putLoc(b.raw, ref, body)
		must("putLocation", rec.Code, http.StatusCreated, rec.Body.String())
		if example != "" {
			record(example, rec, rec.Body.Bytes(), []byte(body), "")
		}
		var got locationBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		id, err := uuid.Parse(strings.TrimPrefix(got.ID, locationIDPrefix))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	kf.venue = putLocation(kf, "KF-VLT", `{"name":"Valletta","active":true,"timezone":"Europe/Malta"}`, "putLocation 201")
	km.venue = putLocation(km, "DEP-1", `{"name":"Production","active":true}`, "")

	// Plaques at the two locations (mounted in the panel: no API writes a plaque).
	for _, b := range []*punchBiz{&kf, &km} {
		b.tag = strings.ToUpper(hex.EncodeToString(randomBytes(t, 7)))
		w.plaque(b.tag, b.id, b.venue, randomBytes(t, 44), 1000000)
	}

	// Employees (section 5).
	putEmployee := func(b punchBiz, ref, body string, want int) employeeBody {
		rec := r.putEmp(b.raw, ref, body)
		must("putEmployee "+ref, rec.Code, want, rec.Body.String())
		if ref == "E-1042" {
			record("putEmployee 201", rec, rec.Body.Bytes(), []byte(body), "")
		}
		return empOf(t, rec)
	}
	jane := putEmployee(kf, "E-1042", `{"firstName":"Jane","lastName":"Example","email":"jane.example@example.com","active":true,"employeeCode":"1042"}`, http.StatusCreated)
	putEmployee(kf, "E-1043", `{"firstName":"Sam","lastName":"Placeholder","email":null,"active":true}`, http.StatusCreated)
	joe := putEmployee(km, "M-2001", `{"firstName":"Joe","lastName":"Sample","email":"joe.sample@example.com","active":true,"employeeCode":"2001"}`, http.StatusCreated)
	del := r.do(http.MethodDelete, "/v1/employees/E-1043", kf.raw, "")
	must("deleteEmployee", del.Code, http.StatusOK, del.Body.String())
	record("deleteEmployee 200", del, del.Body.Bytes(), nil, "")
	resend := r.do(http.MethodPost, "/v1/employees/E-1042/resend-activation", kf.raw, "")
	must("resendActivation", resend.Code, http.StatusAccepted, resend.Body.String())
	record("resendActivation 202", resend, resend.Body.Bytes(), nil, "")
	one := r.do(http.MethodGet, "/v1/employees/E-1042", kf.raw, "")
	must("getEmployee", one.Code, http.StatusOK, one.Body.String())
	record("getEmployee 200", one, one.Body.Bytes(), nil, "")
	list := r.do(http.MethodGet, "/v1/employees?limit=2", kf.raw, "")
	must("listEmployees", list.Code, http.StatusOK, list.Body.String())
	record("listEmployees 200", list, list.Body.Bytes(), nil, "limit=2")
	kf.emp, km.emp = idOfEmp(t, jane), idOfEmp(t, joe)

	// Webhook endpoints (section 9), before the taps: an endpoint receives the events written after it.
	sender := &capturingSender{}
	kek := randomBytes(t, 32)
	svc, err := endpoints.New(kek, r.d, r.trail, sender)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		b    punchBiz
		addr string
	}{{kf, "https://hooks.example.com/taptime"}, {km, "https://erp.example.com/taptime/webhook"}} {
		if _, err := svc.Create(ctx, endpoints.CreateCommand{TenantID: c.b.id, ActorID: c.b.admin, Address: c.addr}); err != nil {
			t.Fatalf("create the endpoint: %v", err)
		}
	}

	// The taps go through THE TAP PATH ITSELF -- checkin.Service.Record with the shipped 60-second
	// repeat window: the policy engine's decision, the atomic counter advance, the write and the feed's
	// triggers. So the engine, not the story, judges every punch of the examples, and the test stops
	// if one is not ok (ADR 0028, the API-12 second fix note). Before the taps:
	//   - the two locations' network ranges are set, as their owners set them in the panel (no API
	//     takes them; without them a tap waits for approval -- guide §11 item 10);
	//   - Jane, then Joe, activate: the invitation's wizard and the activation touch (ADR 0026) write
	//     what ConsumeInvite's SET writes. No API writes it, and the touch is no punch. One statement
	//     each, so the directory's (updatedAt, id) order -- Sam, Jane, Joe -- is the example's.
	w.exec(`UPDATE locations SET static_ips = '{203.0.113.0/24}' WHERE id = $1`, kf.venue)
	w.exec(`UPDATE locations SET static_ips = '{192.0.2.0/24}' WHERE id = $1`, km.venue)
	for _, id := range []uuid.UUID{kf.emp, km.emp} {
		w.exec(`UPDATE employees SET status = 'active', activated_at = COALESCE(activated_at, now()) WHERE id = $1`, id)
	}
	// Their own business days, far from now (M15-04): the tap path below runs with the switch on,
	// and the businesses' 05:00 would make Joe's out an `in` when the story runs across it. The
	// person tier, in each employer's own context; nothing of it reaches an example's body.
	for _, b := range []punchBiz{kf, km} {
		if err := r.d.WithTenant(ctx, b.id, func(ctx context.Context, tx pgx.Tx) error {
			_, e := fixtures.GiveFarDayCutoff(ctx, tx, r.owner, b.id, b.emp, time.Now())
			return e
		}); err != nil {
			t.Fatalf("the employee's day cutoff: %v", err)
		}
	}
	taps, err := checkin.New(r.d, r.trail, &config.Config{GPSRadiusMeters: 150, Debounce: 60 * time.Second, Freshness: 180 * time.Second,
		BusinessDayFrom: fixtures.BusinessDaySwitchOn()},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctrs := map[string]uint32{}
	tapAt := func(who string, employer, site punchBiz, from string) uuid.UUID {
		ctrs[site.tag]++
		res, err := taps.Record(ctx, checkin.Request{SessionTenantID: employer.id, EmployeeID: employer.emp, TagUID: site.tag,
			Ctr: 1000000 + ctrs[site.tag], Channel: tap.ChannelNFC, CMACVerified: true, TagTenantID: site.id,
			SourceIP: netip.MustParseAddr(from)})
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if res.Outcome != checkin.OutcomeRecorded || res.Decision.Verdict != tap.VerdictOK {
			t.Fatalf("%s: the tap path answered %s/%s (%s), not a recorded ok: the story's examples would not be a punch",
				who, res.Outcome, res.Decision.Verdict, res.Decision.MatchedSid)
		}
		return res.TransactionID
	}
	// Joe in at Valletta (a punch between two companies) and Jane in at Valletta, live: nothing on
	// the tap page sends a time, so each punchTime is the server's instant.
	joeIn := tapAt("Joe in at Valletta", km, kf, "203.0.113.7")
	tapAt("Jane in at Valletta", kf, kf, "203.0.113.8")
	// Joe out at Production -- plan §2 item 30's shift. A repeat of the same person within 60
	// seconds is no punch, and the distance is the smaller of two measures: the declared instants
	// and the database's own age of the earlier row (clock_timestamp() - created_at; CLAUDE.md §5,
	// ADR 0006). The story's rows are written NOW, so the out waits until both measures of Joe's
	// in are past the window -- on the database's clock, not by a sleep of a fixed length.
	// Written sooner, the engine judges the out an ignored repeat and the line above stops the test.
	for start := time.Now(); ; time.Sleep(250 * time.Millisecond) {
		var age float64
		if err := r.owner.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM clock_timestamp() - created_at)::float8 FROM transactions WHERE id = $1`,
			joeIn).Scan(&age); err != nil {
			t.Fatal(err)
		}
		if age > 61 && time.Since(start) > 61*time.Second {
			break
		}
		if time.Since(start) > 3*time.Minute {
			t.Fatalf("Joe's in is %.1f s old after %v", age, time.Since(start))
		}
	}
	tapAt("Joe out at Production", km, km, "192.0.2.7")

	// The feed (section 6): KF's location scope.
	feed := w.get(kf.raw, "scope=location&limit=100")
	must("listPunches", feed.Code, http.StatusOK, feed.Body.String())
	record("listPunches 200 feed", feed, feed.Body.Bytes(), nil, "scope=location&limit=100")

	// The history (section 7): KM's employer scope over the last two hours.
	to := time.Now().UTC().Truncate(time.Hour).Add(time.Hour)
	from := to.Add(-3 * time.Hour)
	hq := "scope=employer&from=" + url.QueryEscape(from.Format(time.RFC3339)) + "&to=" + url.QueryEscape(to.Format(time.RFC3339))
	hist := w.get(km.raw, hq)
	must("listPunches history", hist.Code, http.StatusOK, hist.Body.String())
	record("listPunches 200 history", hist, hist.Body.Bytes(), nil, hq)

	// The directory (section 8): KF's whole directory.
	dir := r.do(http.MethodGet, "/v1/directory", kf.raw, "")
	must("listDirectory", dir.Code, http.StatusOK, dir.Body.String())
	record("listDirectory 200", dir, dir.Body.Bytes(), nil, "")

	// The timesheet (section 9): each company's day -- the business-local day of Joe's check-in
	// (Jane's is milliseconds later), read rather than assumed so a story run across a local midnight
	// asks for the day the shifts are on. KF lists Jane, checked in and not out; KM lists Joe, whose
	// shift began at KF's Valletta and ended at KM's Production -- KM's time, not KF's.
	var day string
	if err := r.owner.QueryRow(ctx, `SELECT to_char(t.occurred_at AT TIME ZONE n.timezone, 'YYYY-MM-DD')
	                                    FROM transactions t JOIN tenants n ON n.id = t.tenant_id WHERE t.id = $1`, joeIn).Scan(&day); err != nil {
		t.Fatal(err)
	}
	tq := "from=" + day + "&to=" + day
	for _, c := range []struct {
		b    punchBiz
		name string
	}{{kf, "listTimesheets 200 kf"}, {km, "listTimesheets 200 km"}} {
		rec := r.do(http.MethodGet, "/v1/timesheets?"+tq, c.b.raw, "")
		must(c.name, rec.Code, http.StatusOK, rec.Body.String())
		record(c.name, rec, rec.Body.Bytes(), nil, tq)
	}

	// The business card (issue #37, ADR 0047 §8.4): KF's key reads its own business -- the fixture's
	// name set to the document's first.
	if _, err := r.owner.Exec(ctx, `UPDATE tenants SET name = 'Kebab Factory Ltd' WHERE id = $1`, kf.id); err != nil {
		t.Fatal(err)
	}
	card := r.do(http.MethodGet, "/v1/business", kf.raw, "")
	must("getBusiness", card.Code, http.StatusOK, card.Body.String())
	record("getBusiness 200", card, card.Body.Bytes(), nil, "")
	// And an OAuth access token's (issue #37 phase 4, ADR 0047 §8.4, OA-2): a business whose API
	// Taptime never enabled, connected to an app -- its card's companyCode is null.
	bakery, bakeryOwner := r.business(true)
	r.neverOpened(bakery)
	if _, err := r.owner.Exec(ctx, `UPDATE tenants SET name = 'Example Bakery Ltd' WHERE id = $1`, bakery); err != nil {
		t.Fatal(err)
	}
	conn := r.connect(bakery, bakeryOwner, r.app([]string{oauth.ScopeTimesheetsRead}), oauth.ScopeTimesheetsRead)
	connected := r.do(http.MethodGet, "/v1/business", conn.raw, "")
	must("getBusiness connected", connected.Code, http.StatusOK, connected.Body.String())
	record("getBusiness 200 connected", connected, connected.Body.Bytes(), nil, "")

	// The webhook (section 10): KF's sender posts its deliveries; KF sends a test message.
	job, err := delivery.New(kek, r.d, sender, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := job.RunFor(ctx, kf.id); err != nil {
		var later *delivery.Later
		if !errors.As(err, &later) {
			t.Fatalf("run KF's deliveries: %v", err)
		}
	}
	var janeDelivery *capturedPost
	for _, p := range sender.all() {
		if bytes.Contains(p.body, []byte(`"externalRef":"E-1042"`)) {
			janeDelivery = &p
		}
	}
	if janeDelivery == nil {
		t.Fatalf("KF's sender did not post Jane's punch (%d posts)", len(sender.all()))
	}
	story["webhook punch"] = exampleAnswer{header: janeDelivery.header, body: janeDelivery.body}
	t.Logf("example webhook punch:\n%s\n%v", janeDelivery.body, janeDelivery.header)
	before := len(sender.all())
	if _, err := svc.Ping(ctx, kf.id, kf.admin); err != nil {
		t.Fatalf("ping: %v", err)
	}
	posts := sender.all()
	if len(posts) != before+1 {
		t.Fatalf("the ping posted %d requests", len(posts)-before)
	}
	ping := posts[len(posts)-1]
	story["webhook ping"] = exampleAnswer{header: ping.header, body: ping.body}
	t.Logf("example webhook ping:\n%s", ping.body)

	// The shift plan (section 9.6, M17-44), before employment marks KF connected to its RMS: KF's page is the plan of
	// record (authoritative true). An owner writes Jane's slice at Valletta's venue unit on the timesheet's day,
	// 09:00-17:00, as the panel's replace-day writes it (shifts_db_test.go's planSlice).
	w.planSlice(kf, kf.emp, kf.venue, nil, day, "09:00", "17:00")
	plan := r.do(http.MethodGet, "/v1/shifts?"+tq, kf.raw, "")
	must("listShifts", plan.Code, http.StatusOK, plan.Body.String())
	record("listShifts 200", plan, plan.Body.Bytes(), nil, tq)

	// Employment (section 5.7, M17-43), LAST so no answer above sees Jane's home venue: the operator marks KF connected
	// to its RMS (00166 -- the sub-resource opens only there), KF places Jane at Valletta, full time, paid hourly, from
	// her hire week's Monday (she has no home unit yet), and reads it back.
	w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, kf.id)
	t.Cleanup(func() {
		if _, err := r.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, kf.id); err != nil {
			t.Errorf("cleanup the RMS mark: %v", err)
		}
	})
	jobBody := `{"locationRef":"KF-VLT","employmentType":"full_time","registrationStatus":"registered","contractHours":"40",` +
		`"standardHoursPerDay":"8","payType":"hourly","payTypeFrom":"2026-11-02","hireDate":"2026-11-02"}`
	putAnswer := r.do(http.MethodPut, employmentPathOf("E-1042"), kf.raw, jobBody)
	must("putEmployment", putAnswer.Code, http.StatusOK, putAnswer.Body.String())
	record("putEmployment 200", putAnswer, putAnswer.Body.Bytes(), []byte(jobBody), "")
	getAnswer := r.do(http.MethodGet, employmentPathOf("E-1042"), kf.raw, "")
	must("getEmployment", getAnswer.Code, http.StatusOK, getAnswer.Body.String())
	record("getEmployment 200", getAnswer, getAnswer.Body.Bytes(), nil, "")

	// The manual records (section 9.5, M17-53), after employment: the operator turns KF's corrections on (00166's
	// switch; KF is connected above), and a manager of KF enters Jane's check-out by hand at her home venue on the
	// timesheet's day (a minute past its local midnight: on the day, never ahead of now) -- written after the opening,
	// so it is listed, counted, and no claim wrote it.
	w.exec(`UPDATE tenants SET feed_corrections_from = clock_timestamp() WHERE id = $1`, kf.id)
	t.Cleanup(func() {
		if _, err := r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL WHERE id = $1`, kf.id); err != nil {
			t.Errorf("cleanup the corrections switch: %v", err)
		}
	})
	w.exec(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, queued, entered_by, practice)
	        SELECT e.tenant_id, e.id, e.location_id,
	               (date_trunc('day', j.occurred_at AT TIME ZONE n.timezone) + interval '1 minute') AT TIME ZONE n.timezone,
	               'ok', 'manual', 'out', false, $3, false
	          FROM employees e, transactions j, tenants n
	         WHERE e.tenant_id = $1 AND e.external_ref = 'E-1042' AND j.id = $2 AND n.id = e.tenant_id`, kf.id, joeIn, kf.admin)
	manualAnswer := r.do(http.MethodGet, "/v1/manual-records?"+tq, kf.raw, "")
	must("listManualRecords", manualAnswer.Code, http.StatusOK, manualAnswer.Body.String())
	record("listManualRecords 200", manualAnswer, manualAnswer.Body.Bytes(), nil, tq)

	// The approved leave (section 9.7, M17-45), after employment: KF is connected above (the read opens only there). A
	// manager's approved annual day of Jane's on the timesheet's day -- its class is paid, its type is not on the wire.
	w.approvedLeave(kf, day)
	leaveAnswer := r.do(http.MethodGet, "/v1/leave?"+tq, kf.raw, "")
	must("listLeave", leaveAnswer.Code, http.StatusOK, leaveAnswer.Body.String())
	record("listLeave 200", leaveAnswer, leaveAnswer.Body.Bytes(), nil, tq)

	// The connected system's plan (section 9.8, M17-44b), after employment: KF is connected above (the write opens only
	// there). Jane's slice at Valletta's own unit on next week's Monday, 09:00-17:00 -- a week ahead, because a week's
	// plan locks when the week begins. Before the week lock below, which locks this week alone.
	planBody := `{"location":"KF-VLT","department":null,"dates":["` + planNextMonday() + `"],"slices":[{"start":"09:00","end":"17:00"}]}`
	planAnswer := r.do(http.MethodPut, "/v1/employees/E-1042/shifts", kf.raw, planBody)
	must("putShifts", planAnswer.Code, http.StatusOK, planAnswer.Body.String())
	record("putShifts 200", planAnswer, planAnswer.Body.Bytes(), []byte(planBody), "")

	// The week lock (section 4.1, M17-47), LAST so no answer above meets a locked week: KF is connected above, and the
	// connected system locks Valletta's current week (KF was created today, so its first week is the only one in range).
	weekBody := `{"locked":true}`
	weekAnswer := r.do(http.MethodPut, "/v1/locations/KF-VLT/weeks/"+s47ThisMonday(), kf.raw, weekBody)
	must("putWeek", weekAnswer.Code, http.StatusOK, weekAnswer.Body.String())
	record("putWeek 200", weekAnswer, weekAnswer.Body.Bytes(), []byte(weekBody), "")
	return story
}

// The keys whose values are a run's own: an id, an instant, a cursor. Their example and their answer
// are compared by kind (prefix and JSON type), every other value exactly.
var volatileExampleKeys = map[string]bool{
	"id": true, "createdAt": true, "updatedAt": true, "activatedAt": true, "at": true, "punchTime": true,
	"recordedAt": true, "asOf": true, "nextCursor": true, "tagId": true, "deliveryId": true, "sentAt": true,
	// The timesheet's days are the run's own day (the story runs live).
	"from": true, "to": true, "date": true,
	// So is the shift plan's slice (M17-44): its day and the instants of its wall clocks.
	"workDate": true, "startsAt": true, "endsAt": true,
	// So is the approved leave's record (M17-45): its last day and, once cancelled, the cancellation's instant.
	"through": true, "cancelledAt": true,
	// So are the plan write's dates (M17-44b): a week ahead of the run's (a list: each date is compared by kind).
	"dates": true,
}

// sameExample compares an example with an answer (both in the subset's types), path naming where.
func sameExample(path string, example, answer any, volatile bool) error {
	switch e := example.(type) {
	case *ymap:
		a, ok := answer.(*ymap)
		if !ok {
			return fmt.Errorf("%s: the example is an object, the answer %T", path, answer)
		}
		if strings.Join(sortedKeys(e), ",") != strings.Join(sortedKeys(a), ",") {
			return fmt.Errorf("%s: the example's keys %v, the answer's %v", path, sortedKeys(e), sortedKeys(a))
		}
		for _, k := range e.keys {
			if err := sameExample(path+"."+k, e.m[k], a.m[k], volatileExampleKeys[k]); err != nil {
				return err
			}
		}
		return nil
	case []any:
		a, ok := answer.([]any)
		if !ok || len(a) != len(e) {
			return fmt.Errorf("%s: the example is a list of %d, the answer %v", path, len(e), answer)
		}
		for i := range e {
			// A volatile key's list is volatile item by item (the plan write's dates); every other list is compared exactly.
			if err := sameExample(fmt.Sprintf("%s[%d]", path, i), e[i], a[i], volatile); err != nil {
				return err
			}
		}
		return nil
	}
	if volatile {
		if (example == nil) != (answer == nil) {
			return fmt.Errorf("%s: the example %v, the answer %v (null on one side only)", path, example, answer)
		}
		es, eok := example.(string)
		as, aok := answer.(string)
		if eok != aok {
			return fmt.Errorf("%s: the example %v and the answer %v are not the same type", path, example, answer)
		}
		if eok && valueKind(es) != valueKind(as) {
			return fmt.Errorf("%s: the example %q and the answer %q are not the same kind", path, es, as)
		}
		return nil
	}
	if canonical(example) != canonical(answer) {
		return fmt.Errorf("%s: the example %v, the answer %v", path, example, answer)
	}
	return nil
}

// valueKind is a volatile string's kind: its prefix up to the first '_' (loc_, cur_, hst_ ...), or
// "instant" for an RFC 3339 instant.
func valueKind(s string) string {
	if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return "instant"
	}
	if i := strings.IndexByte(s, '_'); i > 0 {
		return s[:i+1]
	}
	return "other"
}

// byRef orders a page's data by externalRef: GET /v1/employees pages in id order, and the story's
// ids are random, so the example (E-1042, then E-1043) is compared with the answer in that order.
func byRef(page any) {
	data, _ := yat(page, "data")
	list, _ := data.([]any)
	ref := func(v any) string { r, _ := yat(v, "externalRef"); return fmt.Sprint(r) }
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && ref(list[j]) < ref(list[j-1]); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func sortedKeys(m *ymap) []string {
	k := append([]string(nil), m.keys...)
	sortStrings(k)
	return k
}

// storyExamples names where each answer of the story is in openapi.yaml: the request body's example
// (a write) and the answer's.
var storyExamples = map[string]struct{ request, answer []string }{
	"putLocation 201": {
		request: []string{"paths", "/v1/locations/{ref}", "put", "requestBody", "content", "application/json", "examples", "valletta", "value"},
		answer:  []string{"paths", "/v1/locations/{ref}", "put", "responses", "201", "content", "application/json", "examples", "valletta", "value"}},
	"putEmployee 201": {
		request: []string{"paths", "/v1/employees/{ref}", "put", "requestBody", "content", "application/json", "examples", "jane", "value"},
		answer:  []string{"paths", "/v1/employees/{ref}", "put", "responses", "201", "content", "application/json", "examples", "jane", "value"}},
	"getEmployee 200":           {answer: []string{"paths", "/v1/employees/{ref}", "get", "responses", "200", "content", "application/json", "examples", "jane", "value"}},
	"listEmployees 200":         {answer: []string{"paths", "/v1/employees", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"deleteEmployee 200":        {answer: []string{"paths", "/v1/employees/{ref}", "delete", "responses", "200", "content", "application/json", "examples", "sam", "value"}},
	"resendActivation 202":      {answer: []string{"paths", "/v1/employees/{ref}/resend-activation", "post", "responses", "202", "content", "application/json", "examples", "jane", "value"}},
	"listPunches 200 feed":      {answer: []string{"paths", "/v1/punches", "get", "responses", "200", "content", "application/json", "examples", "feed", "value"}},
	"listPunches 200 history":   {answer: []string{"paths", "/v1/punches", "get", "responses", "200", "content", "application/json", "examples", "history", "value"}},
	"listDirectory 200":         {answer: []string{"paths", "/v1/directory", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"listTimesheets 200 kf":     {answer: []string{"paths", "/v1/timesheets", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"listTimesheets 200 km":     {answer: []string{"paths", "/v1/timesheets", "get", "responses", "200", "content", "application/json", "examples", "km", "value"}},
	"getBusiness 200":           {answer: []string{"paths", "/v1/business", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"getBusiness 200 connected": {answer: []string{"paths", "/v1/business", "get", "responses", "200", "content", "application/json", "examples", "connected", "value"}},
	"putEmployment 200": {
		request: []string{"paths", "/v1/employees/{ref}/employment", "put", "requestBody", "content", "application/json", "examples", "jane", "value"},
		answer:  []string{"paths", "/v1/employees/{ref}/employment", "put", "responses", "200", "content", "application/json", "examples", "jane", "value"}},
	"getEmployment 200": {answer: []string{"paths", "/v1/employees/{ref}/employment", "get", "responses", "200", "content", "application/json", "examples", "jane", "value"}},
	"putShifts 200": {
		request: []string{"paths", "/v1/employees/{ref}/shifts", "put", "requestBody", "content", "application/json", "examples", "jane", "value"},
		answer:  []string{"paths", "/v1/employees/{ref}/shifts", "put", "responses", "200", "content", "application/json", "examples", "jane", "value"}},
	"putWeek 200": {
		request: []string{"paths", "/v1/locations/{ref}/weeks/{monday}", "put", "requestBody", "content", "application/json", "examples", "lock", "value"},
		answer:  []string{"paths", "/v1/locations/{ref}/weeks/{monday}", "put", "responses", "200", "content", "application/json", "examples", "locked", "value"}},
	"listManualRecords 200": {answer: []string{"paths", "/v1/manual-records", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"listShifts 200":        {answer: []string{"paths", "/v1/shifts", "get", "responses", "200", "content", "application/json", "examples", "kf", "value"}},
	"listLeave 200":         {answer: []string{"paths", "/v1/leave", "get", "responses", "200", "content", "application/json", "examples", "jane", "value"}},
	"webhook punch":         {answer: []string{"webhooks", "punch", "post", "requestBody", "content", "application/json", "examples", "jane", "value"}},
	"webhook ping":          {answer: []string{"webhooks", "ping", "post", "requestBody", "content", "application/json", "examples", "ping", "value"}},
}

// TestOpenAPI_TheExamplesAreTheHandlersAnswers (M11 API-12): every request and answer example of
// openapi.yaml's operations and webhooks is the story's -- the shipped handlers' -- exchange: the
// request body exactly as sent, the answer with the same keys everywhere and the same values except
// a run's own (volatileExampleKeys: the same kind there). Both ways: an example the story does not
// produce is red, and so is a story answer without its example. The webhook's headers are the
// documented ones.
//
// MUTANTS (measured, API-12 report): an example's name edited; a key added to an example; a field
// dropped from the punch item (punchwire) -- each red.
func TestOpenAPI_TheExamplesAreTheHandlersAnswers(t *testing.T) {
	story := runExampleStory(t)
	doc := openAPIDoc(t)
	pinned := map[string]bool{}
	for name, where := range storyExamples {
		got, ok := story[name]
		if !ok {
			t.Errorf("the story has no answer %q", name)
			continue
		}
		for _, side := range []struct {
			path []string
			body []byte
		}{{where.request, got.request}, {where.answer, got.body}} {
			if side.path == nil {
				continue
			}
			pinned[strings.Join(side.path, "/")] = true
			example, ok := yat(doc, side.path...)
			if !ok {
				t.Errorf("%s: no example at %v", name, side.path)
				continue
			}
			answer, err := jsonValue(side.body)
			if err != nil {
				t.Fatalf("%s: %v (%q)", name, err, side.body)
			}
			if name == "listEmployees 200" {
				byRef(answer)
			}
			if err := sameExample(name, example, answer, false); err != nil {
				t.Errorf("%v\nthe handler's: %s", err, side.body)
			}
		}
	}
	for name := range story {
		if _, ok := storyExamples[name]; !ok {
			t.Errorf("the story's %q has no example in the document", name)
		}
	}
	// Every operation example of the document is pinned here (the error responses' are pinned by
	// TestOpenAPI_EveryRouteAndErrorDocumented).
	walked := 0
	for _, section := range []string{"paths", "webhooks"} {
		sec, _ := doc.get(section)
		walkValues(sec, section, func(path string, v any) {
			if !strings.HasSuffix(path, "/value") || !strings.Contains(path, "/examples/") {
				return
			}
			walked++
			if !pinned[path] {
				t.Errorf("the example %s is pinned to no answer of the story", path)
			}
		})
	}
	if walked != len(pinned) {
		t.Errorf("anti-vacuity: %d examples walked, %d pinned", walked, len(pinned))
	}
	// The webhook's headers: the documented content type, user agent and signature shape.
	for _, name := range []string{"webhook punch", "webhook ping"} {
		h := story[name].header
		if h.Get("Content-Type") != "application/json" || h.Get("User-Agent") != "Taptime-Webhooks/1" ||
			!regexpSignature.MatchString(h.Get("X-Taptime-Signature")) || len(h) != 3 {
			t.Errorf("%s: the headers %v are not the documented three", name, h)
		}
	}
}
