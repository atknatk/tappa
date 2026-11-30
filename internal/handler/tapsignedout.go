package handler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/sun"
)

// A SIGNED-OUT PHONE'S TAP, TRAILED (T59 (a), the user's decision of 2026-11-19; M16-52, ADR 0051 §2.4.7,
// ADR 0010's note).
//
// GET /t with a REVOKED session is §5 row 3: no record, the activation page. Since T59 it logs one WARN.
// In a business where staff may sign in to the app by password, a phone signed out by somebody else's
// password set-up is the first thing a manager must be able to see -- so there, and only there, the WARN
// is joined by ONE audit_log row: tap.signed_out_phone (target the person, detail the channel alone),
// at most one per person every signedOutPhoneEvery. In THIS order, so a business outside the list is
// byte for byte what it was (no new read, no new log line):
//
//  1. the session's business is in TAPPA_STAFF_PASSWORD_TENANTS -- memory, no read;
//  2. its owner's switch is on (staff_password_signin) -- one read;
//  3. the NON-ADVANCING SUN pre-check passes (sun.PreviewWithoutReplayProtection: the CMAC, no counter
//     moved) AND the plaque's business is the session's -- a holding peer's plaque writes nothing.
//
// It is "a page opened with a plaque's proof", not "a proven touch": the pre-check cannot tell a replay
// (an old URL on the same phone passes too). Not a transactions row. POST /api/checkin's WARN and the
// activation landing do not write it; the app path is unchanged (a revoked device's identity is a claim
// before its signature -- M16-07).

// signedOutPhoneEvery is one row per person per window.
const signedOutPhoneEvery = 10 * time.Minute

// ActionSignedOutPhone is the row's action.
const ActionSignedOutPhone = "tap.signed_out_phone"

// staffSigninSwitch reads the owner's switch (*tenant.Accounts).
type staffSigninSwitch interface {
	StaffPasswordSigninOn(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// signedOutPhones is the tap page's T59 (a) state, set by ServeSignedOutPhones.
type signedOutPhones struct {
	scope    config.StaffPasswordTenants
	switches staffSigninSwitch
	audit    auditRecorder
	limiter  *limiter
}

// ServeSignedOutPhones turns the trail on (cmd/tappa). Without it -- and for every business outside the
// list -- the revoked branch is the WARN alone.
func (t *Tap) ServeSignedOutPhones(scope config.StaffPasswordTenants, switches staffSigninSwitch, rec auditRecorder) error {
	switch {
	case isNil(switches):
		return errors.New("handler: nil staff sign-in switch")
	case isNil(rec):
		return errors.New("handler: nil audit recorder")
	}
	t.signedOut = &signedOutPhones{scope: scope, switches: switches, audit: rec, limiter: newLimiter(1, signedOutPhoneEvery)}
	return nil
}

type signedOutPhoneDetail struct {
	Channel string `json:"channel"`
}

// signedOutPhone writes the row when all three gates pass (this file's order). It never changes the
// answer: the caller redirects to the activation page whatever happens here.
func (t *Tap) signedOutPhone(ctx context.Context, p sun.Params, id httpx.Identity) {
	s := t.signedOut
	if s == nil || !s.scope.Contains(id.Session.TenantID) {
		return
	}
	on, err := s.switches.StaffPasswordSigninOn(ctx, id.Session.TenantID)
	if err != nil {
		t.log.ErrorContext(ctx, "tap page: reading the staff sign-in switch failed", "tenant_id", id.Session.TenantID, "err_type", fmt.Sprintf("%T", err))
		return
	}
	if !on || !p.HasSUN() {
		return
	}
	pv, err := t.sun.PreviewWithoutReplayProtection(ctx, p)
	if err != nil || !pv.CMACValid || pv.TenantID != id.Session.TenantID {
		return
	}
	if within, _ := s.limiter.TryCharge(id.Session.TenantID.String() + ":" + id.Session.EmployeeID.String()); !within {
		return
	}
	actx, cancel := audit.Detached(ctx)
	defer cancel()
	if _, err := s.audit.Record(actx, audit.Event{
		TenantID: id.Session.TenantID,
		Action:   ActionSignedOutPhone,
		Target:   id.Session.EmployeeID.String(),
		Detail:   signedOutPhoneDetail{Channel: string(p.Channel)},
	}); err != nil {
		t.log.ErrorContext(actx, audit.EventWriteFailed, "action", ActionSignedOutPhone, "err_type", fmt.Sprintf("%T", err))
	}
}
