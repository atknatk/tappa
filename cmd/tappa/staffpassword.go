package main

import (
	"log/slog"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/handler"
	"github.com/atknatk/tappa/internal/invite"
)

// openStaffPasswords builds the staff app password's HTTP surface (M16-51, ADR 0051 §2.3, §2.8) -- or
// nothing. While TAPPA_STAFF_PASSWORD_TENANTS names no business it returns nil, and then POST
// /app/v1/password/request, GET and POST /staff/password are unknown paths ([H51-k]); M16-52's sign-in
// follows the same switch. Otherwise it mounts the link request on the app's surface and returns the page
// (a Mounter for appRouter) and the surface itself (its link outbox is drained at shutdown).
//
// THE LINK E-MAIL RIDES THE ONE BREAKER'S REFUSABLE SEND (the request is anonymous), and only while
// TAPPA_INVITE_DELIVERY=email -- links is handler.NewEmailStaffLinks' answer. Without it no link is minted
// at all: the request still answers 202 after its band.
//
// THE SIGN-IN (M16-52, POST /app/v1/signin) rides the same switch: it compares the password in svc and
// issues its invitations through the ONE invitation manager (invites) -- the sibling-retiring rule and
// the invitation lock are that manager's, so a sign-in's code is retired by a manager's press and the
// other way round.
func openStaffPasswords(cfg *config.Config, svc *adminauth.StaffPasswords, links handler.StaffLinkMailer, notices *handler.PersonNotices,
	trail *audit.Recorder, invites *invite.Manager, app *handler.App, log *slog.Logger) (*handler.StaffPasswords, error) {
	if !handler.StaffPasswordsEnabled(cfg) {
		return nil, nil
	}
	flow, err := handler.NewStaffPasswords(svc, links, notices, trail, cfg, log)
	if err != nil {
		return nil, err
	}
	if err := flow.ServeSignin(svc, invites); err != nil {
		return nil, err
	}
	if err := app.ServeStaffPasswords(flow); err != nil {
		return nil, err
	}
	return flow, nil
}
