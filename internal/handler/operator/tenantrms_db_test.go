package operator_test

// tenantrms_db_test.go -- M17-42 end to end against PostgreSQL: the operator signs in and, on a
// business's overview, marks it connected to its RMS (op_set_rms_connected), opens its correction
// feed (op_set_feed_corrections), is refused a clear while the feed is open, closes the feed and
// clears the mark, each write followed by the overview its 303 lands on (op_begin_read +
// op_read_tenant_detail, migration 00166) -- on newLegalE2E's committed rig (op10_db_test.go), the
// store internal/db's production accessors on that connection (liveStore).
//
// WHAT ONE RUN LEAVES BEHIND: one fixture tenant ('FAKE api1a …', newHoldingFixtureTenants) with
// both marks cleared (the test ends there, and its cleanup clears them again if it stopped early --
// 00166's Down refuses while a business is marked), the tenant's own audit rows
// (tenant.rms_connected_set / _cleared, tenant.feed_corrections_opened / _closed -- append-only), and
// the operator's rows ('read' rows naming the tenant; the four kinds). The class is the backlog's T81.

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// TestE2E_TenantRMSMarksLeaveEveryTrail is M17-42's screen acceptance on PostgreSQL:
//
//  1. open the feed first: the write is ACCEPTED (303; the operator's 'feed_corrections_opened' row
//     records the ask) and the overview says "Not opened — the business is not marked connected.";
//     the business has no feed and no 'tenant.feed_corrections_opened' row;
//  2. mark: "Marked connected."; rms_connected_at set; 'tenant.rms_connected_set' naming the operator;
//     'rms_connected_set';
//  3. open the feed: "Correction feed opened."; feed_corrections_from set;
//  4. clear while the feed is open: accepted, "Not cleared — the correction feed is open."; the mark
//     kept, no 'tenant.rms_connected_cleared' row, the operator's 'rms_connected_cleared' row;
//  5. close the feed: "Correction feed closed."; then clear: "Connection cleared."; both NULL, one
//     'tenant.feed_corrections_closed' and one 'tenant.rms_connected_cleared' row;
//  6. every view of the overview left exactly one 'read' row naming the business.
func TestE2E_TenantRMSMarksLeaveEveryTrail(t *testing.T) {
	l := newLegalE2E(t)
	a := newHoldingFixtureTenants(t, l, "Europe/Malta")[0]
	sess := l.signIn(l.f)
	overview := "/operator/tenants/" + a.id.String()
	t.Cleanup(func() {
		_ = l.post(overview+"/rms/feed/close", url.Values{}, sess)
		_ = l.post(overview+"/rms/clear", url.Values{}, sess)
	})
	reads := func() int {
		return l.ownerInt(`SELECT count(*)::int FROM operator_audit_log WHERE kind = 'read' AND actor_admin_id = $1
		                   AND target_scope = 'tenant_detail' AND target_tenant_id = $2`, l.f.id, a.id)
	}
	opRows := func(kind string) int {
		return l.ownerInt(`SELECT count(*)::int FROM operator_audit_log WHERE kind = $1 AND actor_admin_id = $2
		                   AND target_tenant_id = $3`, kind, l.f.id, a.id)
	}
	tenantRows := func(action string) int {
		return l.ownerInt(`SELECT count(*)::int FROM audit_log WHERE tenant_id = $1 AND action = $2
		                   AND detail ->> 'actor_kind' = 'operator'`, a.id, action)
	}
	marks := func() (connected, feed bool) {
		return l.ownerInt(`SELECT count(*)::int FROM tenants WHERE id = $1 AND rms_connected_at IS NOT NULL`, a.id) == 1,
			l.ownerInt(`SELECT count(*)::int FROM tenants WHERE id = $1 AND feed_corrections_from IS NOT NULL`, a.id) == 1
	}
	views := 0
	follow := func(what, tail, done string) string {
		t.Helper()
		w := l.post(overview+"/rms"+tail, url.Values{}, sess)
		wantLoc := overview + "?done=" + done
		if loc := w.Result().Header.Get("Location"); w.Code != http.StatusSeeOther || loc != wantLoc {
			t.Fatalf("%s = %d to %q, want 303 to %q; log: %s", what, w.Code, loc, wantLoc, l.logs.String())
		}
		r := l.get(wantLoc, sess)
		views++
		if r.Code != http.StatusOK {
			t.Fatalf("the overview after %s = %d; log: %s", what, r.Code, l.logs.String())
		}
		return r.Body.String()
	}
	says := func(what, body string, want ...string) {
		t.Helper()
		if hs := rmsHeadingsOn(body); !slices.Equal(hs, want) {
			t.Errorf("after %s the overview says %v, want %v", what, hs, want)
		}
	}
	state := func(what string, wantConnected, wantFeed bool) {
		t.Helper()
		if c, f := marks(); c != wantConnected || f != wantFeed {
			t.Errorf("after %s: connected %v, feed %v; want %v, %v", what, c, f, wantConnected, wantFeed)
		}
	}

	// 1.
	says("opening the feed first", follow("opening the feed first", "/feed", "feed-opened"), headingRMSFeedNeedsConnected)
	state("opening the feed first", false, false)
	if opRows("feed_corrections_opened") != 1 || tenantRows("tenant.feed_corrections_opened") != 0 {
		t.Errorf("a refused open: %d operator row(s), %d tenant row(s); want the ask's one and none",
			opRows("feed_corrections_opened"), tenantRows("tenant.feed_corrections_opened"))
	}
	// 2.
	says("marking", follow("marking", "", "rms-connected"), headingRMSConnected)
	state("marking", true, false)
	if opRows("rms_connected_set") != 1 || tenantRows("tenant.rms_connected_set") != 1 {
		t.Errorf("marking: %d operator row(s), %d tenant row(s); want 1, 1", opRows("rms_connected_set"), tenantRows("tenant.rms_connected_set"))
	}
	// 3.
	says("opening the feed", follow("opening the feed", "/feed", "feed-opened"), headingRMSFeedOpened)
	state("opening the feed", true, true)
	if tenantRows("tenant.feed_corrections_opened") != 1 {
		t.Errorf("opening the feed: %d tenant row(s), want 1", tenantRows("tenant.feed_corrections_opened"))
	}
	// 4.
	says("clearing while the feed is open", follow("clearing while the feed is open", "/clear", "rms-cleared"), headingRMSFeedStillOpen)
	state("clearing while the feed is open", true, true)
	if opRows("rms_connected_cleared") != 1 || tenantRows("tenant.rms_connected_cleared") != 0 {
		t.Errorf("a refused clear: %d operator row(s), %d tenant row(s); want the ask's one and none",
			opRows("rms_connected_cleared"), tenantRows("tenant.rms_connected_cleared"))
	}
	// 5.
	says("closing the feed", follow("closing the feed", "/feed/close", "feed-closed"), headingRMSFeedClosed)
	state("closing the feed", true, false)
	says("clearing", follow("clearing", "/clear", "rms-cleared"), headingRMSCleared)
	state("clearing", false, false)
	if tenantRows("tenant.feed_corrections_closed") != 1 || tenantRows("tenant.rms_connected_cleared") != 1 ||
		opRows("feed_corrections_closed") != 1 || opRows("rms_connected_cleared") != 2 {
		t.Errorf("after closing and clearing: tenant rows %d, %d; operator rows %d, %d; want 1, 1, 1, 2",
			tenantRows("tenant.feed_corrections_closed"), tenantRows("tenant.rms_connected_cleared"),
			opRows("feed_corrections_closed"), opRows("rms_connected_cleared"))
	}
	// 6.
	if n := reads(); n != views {
		t.Errorf("%d 'read' row(s) naming the business, want %d (one per view)", n, views)
	}
}
