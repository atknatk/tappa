package handler

// accountstaffpassword.go -- the owner's "staff may sign in to the app with a password" switch on the
// account screen (M16-51, ADR 0051 §2.8, Q56 (b)). One checkbox, one POST, owner-only on both sides: the
// handler refuses a manager before reading the form, and the domain reads the owner from admin_users
// inside the write's own transaction, beside its audit row (tenant.staff_password_signin_updated).

import (
	"errors"
	"net/http"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
)

var accountStaffPasswordHref = accountHref + "/staff-app-sign-in"

func (a *AdminAuth) accountStaffPasswordSave(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !mayEditAccount(id) {
		a.log.Warn("panel staff app sign-in switch refused: this admin is not an owner",
			"actor_id", id.Admin.AdminUserID, "role", id.Admin.Role)
		a.redirect(w, accountReturn("", "not-permitted"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAccountBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel staff app sign-in switch refused: the form could not be read")
		a.redirect(w, accountReturn("", "unreadable"))
		return
	}
	// A checkbox: present and "on" means on; absent means off. Anything else is not a press of this form.
	var on bool
	switch r.PostFormValue("staff_password_signin") {
	case "on":
		on = true
	case "":
	default:
		a.redirect(w, accountReturn("", "unreadable"))
		return
	}
	err := a.accounts.SetStaffPasswordSignin(r.Context(), id.TenantID(), id.Admin.AdminUserID, on)
	switch {
	case err == nil:
		a.redirect(w, accountReturn("app-sign-in", ""))
	case errors.Is(err, tenant.ErrStaffPasswordSigninNotPermitted):
		a.log.Warn("panel staff app sign-in switch refused by the domain: not an active owner", "actor_id", id.Admin.AdminUserID)
		a.redirect(w, accountReturn("", "not-permitted"))
	default:
		a.log.Error("panel: writing the staff app sign-in switch failed", "actor_id", id.Admin.AdminUserID, "err", err)
		a.redirect(w, accountReturn("", "unavailable"))
	}
}
