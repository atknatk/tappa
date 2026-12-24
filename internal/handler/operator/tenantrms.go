package operator

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/web/templates/operatorpages"
)

// THE BUSINESS'S RMS MARKS, ON ITS OVERVIEW (M17-42; migration 00166). Two facts of tenants, each
// written by the platform operator alone, here and nowhere else: op_set_rms_connected is the only
// writer of tenants.rms_connected_at (the business is connected to its RMS) and op_set_feed_corrections
// the only writer of tenants.feed_corrections_from (the business's correction feed is open from that
// instant). The precedent is the integration API (tenantapi.go): four routes, in the console's group
// (routes.go, mount) -- host gate, security headers, flood gate, same-origin gate (a POST from
// another origin is 403 before any store call), requireOperator, sessionGate:
//
//	POST /operator/tenants/{id}/rms             mark the business connected (op_set_rms_connected, on)
//	POST /operator/tenants/{id}/rms/clear       clear the mark (op_set_rms_connected, off)
//	POST /operator/tenants/{id}/rms/feed        open the correction feed (op_set_feed_corrections, on)
//	POST /operator/tenants/{id}/rms/feed/close  close it (op_set_feed_corrections, off)
//
// None reads a body: the business is the path's, the write is the route's.
//
// A WRITE'S ANSWER SAYS NOTHING ABOUT WHAT IT FOUND (ADR 0021 §2 v 7, B14). The database clears
// the mark only while the feed is closed, and opens the feed only on a business marked connected;
// a refused change is an accepted call that writes nothing, answered the same. So an accepted call
// is a 303 to the overview naming what was ASKED (done), and the overview's own audited read says
// what HAPPENED (rmsResultNotice).
//
// EVERY CALL LEAVES ITS TRAIL in the database, not here: the operator's 'rms_connected_set' /
// 'rms_connected_cleared' / 'feed_corrections_opened' / 'feed_corrections_closed' row on every
// accepted call, and the business's own audit row when the business was written (00166).
//
// WHAT IS LOGGED: the business's id, the operator's id and internal/db's error (a call and a
// SQLSTATE). Never the session token or its hash (ADR 0020 §5).

// rmsDone is what a write asked for, as the 303 after it names it.
type rmsDone string

const (
	rmsConnected  rmsDone = "rms-connected"
	rmsCleared    rmsDone = "rms-cleared"
	rmsFeedOpened rmsDone = "feed-opened"
	rmsFeedClosed rmsDone = "feed-closed"
)

// rmsDoneOf parses the overview's done word: one that is not one of the four is no ask -- no
// sentence, and nothing of the query on the page.
func rmsDoneOf(done string) (rmsDone, bool) {
	switch d := rmsDone(done); d {
	case rmsConnected, rmsCleared, rmsFeedOpened, rmsFeedClosed:
		return d, true
	}
	return "", false
}

// tenantRMSPath is the mark form's action, /operator/tenants/<id>/rms; the other three hang under it.
func tenantRMSPath(tenant uuid.UUID) string       { return pathTenants + "/" + tenant.String() + "/rms" }
func tenantRMSClearPath(tenant uuid.UUID) string  { return tenantRMSPath(tenant) + "/clear" }
func tenantFeedPath(tenant uuid.UUID) string      { return tenantRMSPath(tenant) + "/feed" }
func tenantFeedClosePath(tenant uuid.UUID) string { return tenantFeedPath(tenant) + "/close" }

// rmsNotice is the sentence on the overview about the last RMS write. rmsNoticeNone draws nothing.
type rmsNotice int

const (
	rmsNoticeNone rmsNotice = iota
	rmsNoticeConnected
	rmsNoticeNotConnected
	rmsNoticeCleared
	rmsNoticeFeedStillOpen
	rmsNoticeStillConnected
	rmsNoticeFeedOpened
	rmsNoticeFeedNeedsConnection
	rmsNoticeFeedNotOpened
	rmsNoticeFeedClosed
	rmsNoticeFeedNotClosed
)

// rmsSentences are the notices' words (skill tappa-brand: say what happened and what to do). Each
// outcome is a fact the read showed. Pinned word for word: TestOperatorRMS_TheResultIsReadNotPosted.
var rmsSentences = map[rmsNotice]apiSentence{
	rmsNoticeConnected: {operatorpages.HoldingNoticeOK, "Marked connected.",
		"The business is marked connected to its RMS from the time shown below.", false},
	rmsNoticeNotConnected: {operatorpages.HoldingNoticeWarn, "Not marked — nothing changed.",
		"The RMS section shows the business as the database holds it now. Mark it again from there if it should be connected.", false},
	rmsNoticeCleared: {operatorpages.HoldingNoticeOK, "Connection cleared.",
		"The business is no longer marked connected to its RMS.", false},
	rmsNoticeFeedStillOpen: {operatorpages.HoldingNoticeWarn, "Not cleared — the correction feed is open.",
		"The database clears the connection only while the correction feed is closed. Close the feed first, then clear the connection.", false},
	rmsNoticeStillConnected: {operatorpages.HoldingNoticeWarn, "It is still marked connected.",
		"The RMS section shows the business as the database holds it now. Clear it again from there if it should not be connected.", false},
	rmsNoticeFeedOpened: {operatorpages.HoldingNoticeOK, "Correction feed opened.",
		"The business's correction feed is open from the time shown below.", false},
	rmsNoticeFeedNeedsConnection: {operatorpages.HoldingNoticeWarn, "Not opened — the business is not marked connected.",
		"The database opens the correction feed only for a business marked connected to its RMS. Mark it connected first.", false},
	rmsNoticeFeedNotOpened: {operatorpages.HoldingNoticeWarn, "Not opened — nothing changed.",
		"The RMS section shows the business as the database holds it now. Open the feed again from there if it should be open.", false},
	rmsNoticeFeedClosed: {operatorpages.HoldingNoticeOK, "Correction feed closed.",
		"The business's correction feed is closed. Opening it again starts it from that moment.", false},
	rmsNoticeFeedNotClosed: {operatorpages.HoldingNoticeWarn, "It is still open.",
		"The RMS section shows the business as the database holds it now. Close the feed again from there if it should be closed.", false},
}

// rmsResultNotice is the sentence the overview's own read says about a write: never what the POST
// was answered. Like apiResultNotice it says what IS, not who did it -- a form posted twice gets the
// same sentence (a stated limit).
func rmsResultNotice(done string, o db.TenantOverview) rmsNotice {
	d, ok := rmsDoneOf(done)
	if !ok {
		return rmsNoticeNone
	}
	connected, feed := o.RMSConnectedAt != nil, o.FeedCorrectionsFrom != nil
	switch d {
	case rmsConnected:
		if connected {
			return rmsNoticeConnected
		}
		return rmsNoticeNotConnected
	case rmsCleared:
		switch {
		case !connected:
			return rmsNoticeCleared
		case feed:
			return rmsNoticeFeedStillOpen
		}
		return rmsNoticeStillConnected
	case rmsFeedOpened:
		switch {
		case feed:
			return rmsNoticeFeedOpened
		case !connected:
			return rmsNoticeFeedNeedsConnection
		}
		return rmsNoticeFeedNotOpened
	}
	if !feed {
		return rmsNoticeFeedClosed
	}
	return rmsNoticeFeedNotClosed
}

// rmsView is the overview's RMS section: the two marks as the read returned them, the four forms'
// paths and the notice.
func rmsView(o db.TenantOverview, notice rmsNotice) operatorpages.TenantRMSView {
	v := operatorpages.TenantRMSView{
		Connected:     o.RMSConnectedAt != nil,
		FeedOpen:      o.FeedCorrectionsFrom != nil,
		ConnectPath:   tenantRMSPath(o.ID),
		ClearPath:     tenantRMSClearPath(o.ID),
		FeedPath:      tenantFeedPath(o.ID),
		FeedClosePath: tenantFeedClosePath(o.ID),
	}
	if o.RMSConnectedAt != nil {
		v.ConnectedAt = utcStamp(*o.RMSConnectedAt)
	}
	if o.FeedCorrectionsFrom != nil {
		v.FeedFrom = utcStamp(*o.FeedCorrectionsFrom)
	}
	if n, ok := rmsSentences[notice]; ok {
		v.NoticeTone, v.NoticeHeading, v.Notice = n.tone, n.heading, n.sentence
	}
	return v
}

// rmsResultPath is the overview with what a write asked for -- the 303's target. Every value is a
// word of rmsDone and a uuid's canonical text, so nothing a client sent reaches the Location but the
// id the handler parsed.
func rmsResultPath(tenant uuid.UUID, done rmsDone) string {
	return pathTenants + "/" + tenant.String() + "?done=" + string(done)
}

// The four routes (routes.go), each the same steps; none reads a body:
//
//	the session (storeSession)                 -> the sign-in
//	an id that is not the hyphenated form      -> 404, no store call
//	the write: a dead session                  -> the sign-in
//	the write: any other error                 -> 503, a fault page that sends the operator to the
//	                                              tenants (the overview shows what the database holds)
//	the write accepted                         -> 303 to the overview, done=<the ask>

// markRMSConnected is POST /operator/tenants/{id}/rms: ask the database to mark the business
// connected to its RMS.
func (s *Surface) markRMSConnected(w http.ResponseWriter, r *http.Request) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	tenant, ok := tenantID(chi.URLParam(r, "id"))
	if !ok {
		s.problem(w, r, http.StatusNotFound, problemTenantNotAnID)
		return
	}
	if s.writeRMS(w, r, tenant, func(ctx context.Context) error { return s.tenantStore.SetRMSConnected(ctx, hash, tenant, true) }) {
		s.log.InfoContext(r.Context(), "operator asked to mark a business connected to its RMS",
			"tenant_id", tenant.String(), "admin_id", id.AdminID.String())
		s.redirect(w, rmsResultPath(tenant, rmsConnected))
	}
}

// clearRMSConnected is POST /operator/tenants/{id}/rms/clear: ask the database to clear the mark (it
// does only while the correction feed is closed).
func (s *Surface) clearRMSConnected(w http.ResponseWriter, r *http.Request) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	tenant, ok := tenantID(chi.URLParam(r, "id"))
	if !ok {
		s.problem(w, r, http.StatusNotFound, problemTenantNotAnID)
		return
	}
	if s.writeRMS(w, r, tenant, func(ctx context.Context) error { return s.tenantStore.SetRMSConnected(ctx, hash, tenant, false) }) {
		s.log.InfoContext(r.Context(), "operator asked to clear a business's RMS connection",
			"tenant_id", tenant.String(), "admin_id", id.AdminID.String())
		s.redirect(w, rmsResultPath(tenant, rmsCleared))
	}
}

// openFeedCorrections is POST /operator/tenants/{id}/rms/feed: ask the database to open the
// business's correction feed (it does only on a business marked connected).
func (s *Surface) openFeedCorrections(w http.ResponseWriter, r *http.Request) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	tenant, ok := tenantID(chi.URLParam(r, "id"))
	if !ok {
		s.problem(w, r, http.StatusNotFound, problemTenantNotAnID)
		return
	}
	if s.writeRMS(w, r, tenant, func(ctx context.Context) error { return s.tenantStore.SetFeedCorrections(ctx, hash, tenant, true) }) {
		s.log.InfoContext(r.Context(), "operator asked to open a business's correction feed",
			"tenant_id", tenant.String(), "admin_id", id.AdminID.String())
		s.redirect(w, rmsResultPath(tenant, rmsFeedOpened))
	}
}

// closeFeedCorrections is POST /operator/tenants/{id}/rms/feed/close: ask the database to close the
// business's correction feed.
func (s *Surface) closeFeedCorrections(w http.ResponseWriter, r *http.Request) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	tenant, ok := tenantID(chi.URLParam(r, "id"))
	if !ok {
		s.problem(w, r, http.StatusNotFound, problemTenantNotAnID)
		return
	}
	if s.writeRMS(w, r, tenant, func(ctx context.Context) error { return s.tenantStore.SetFeedCorrections(ctx, hash, tenant, false) }) {
		s.log.InfoContext(r.Context(), "operator asked to close a business's correction feed",
			"tenant_id", tenant.String(), "admin_id", id.AdminID.String())
		s.redirect(w, rmsResultPath(tenant, rmsFeedClosed))
	}
}

// writeRMS runs one of the four writes under tenantAPIWriteTimeout, detached from the client (a
// client that leaves still gets the write, as writeTenantAPI), and answers its two failures itself.
// It reports false when it has answered.
func (s *Surface) writeRMS(w http.ResponseWriter, r *http.Request, tenant uuid.UUID, write func(context.Context) error) bool {
	r = answered(r)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), tenantAPIWriteTimeout)
	defer cancel()
	switch err := write(ctx); {
	case errors.Is(err, db.ErrOperatorRefused):
		s.redirect(w, pathSignIn)
		return false
	case err != nil:
		s.log.ErrorContext(r.Context(), "operator: a change of a business's RMS marks was not confirmed",
			"tenant_id", tenant.String(), "err", err)
		s.problem(w, r, http.StatusServiceUnavailable, problemTenantRMSNotConfirmed)
		return false
	}
	return true
}
