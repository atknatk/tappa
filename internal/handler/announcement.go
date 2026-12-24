package handler

import (
	"context"
	"net/http"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// THE OVERTIME RELEASE'S ONE-TIME ANNOUNCEMENT (T21 (a); docs/plan/m17-ik.md M17-41 "Kapsam — yayın" 3; kullanıcı kararı
// 2026-12-24 (duyuru onay), koordinatör iletti). The words are the template's (pages/announcement.templ); this file decides
// WHO sees it and stores the dismissal.
//
// WHO: every section of the panel, while all three hold --
//   - the business is on the Work Hours switch, asked through the Overtime page's own gate (overtimeOn: its readers wired AND
//     the parity release switch on) -- T21 (a): no second switch, the release is the Work Hours switch;
//   - the member is the owner or head office (permission.HeadOffice: a manager whose mode is 'all'); a branch manager (mode
//     'locations') is never shown it and its chrome reads nothing for it;
//   - this MEMBERSHIP has not dismissed it (adminauth.PrefOvertimeAnnouncement, migration 00165). A person in two businesses
//     has two memberships and dismisses each on its own.
//   - the business is not suspended: the Dismiss press is a write the suspension gate refuses, so a suspended business's
//     chrome does not draw a button that cannot work. Once the suspension lifts the announcement comes back, unless this
//     membership had dismissed it before.
//
// A read that fails draws no announcement and logs the class (the chrome's rule: the section is still worth rendering). It
// never reads as "dismissed" in the store -- only Dismiss writes that.
//
// THE DISMISSAL IS A PREFERENCE, NOT A PERMISSION AND NOT EVIDENCE: no audit row (00128's preferences write none), no actor
// marker (no trigger reads one for this table). The route is class "free" (scope.go: it reads and writes nothing tied to a
// location or a person, like the column menus) and sits in the main writing group: the Origin check and the tenant binding
// run first, and a suspended business's press is refused like every other preference's (ADR 0025 §3's list is not widened).

// overtimeAnnouncementHref is the Dismiss press.
const overtimeAnnouncementHref = "/admin/announcements/overtime/dismiss"

// panelAnnouncements is what the panel needs of the preference service for announcements.
type panelAnnouncements interface {
	Dismissed(ctx context.Context, r adminauth.Resolved, key adminauth.AnnouncementKey) (bool, error)
	Dismiss(ctx context.Context, r adminauth.Resolved, key adminauth.AnnouncementKey) error
}

// PanelAnnouncements gives the panel the members' announcement dismissals (T21). Nil: no announcement is drawn and a press
// writes nothing -- the chrome is then byte-for-byte what it was before T21.
func PanelAnnouncements(p panelAnnouncements) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(p) {
			a.announcements = p
		}
	}
}

// overtimeAnnouncementFor reports whether the request's member is one the announcement is for, before any dismissal is read:
// the service wired, a live session, head office, and the business on the switch.
func (a *AdminAuth) overtimeAnnouncementFor(id httpx.AdminIdentity) bool {
	return a.announcements != nil && id.Live() && permission.HeadOffice(reviewActor(id.Admin)) && a.overtimeOn(id.TenantID())
}

// overtimeAnnouncement is the chrome's announcement for this request: the zero value (nothing drawn) unless the member is one
// it is for and has not dismissed it.
func (a *AdminAuth) overtimeAnnouncement(r *http.Request, id httpx.AdminIdentity) pages.PanelAnnouncement {
	if !a.overtimeAnnouncementFor(id) {
		return pages.PanelAnnouncement{}
	}
	if _, suspended := id.Suspension(); suspended {
		return pages.PanelAnnouncement{}
	}
	dismissed, err := a.announcements.Dismissed(r.Context(), id.Admin, adminauth.PrefOvertimeAnnouncement)
	if err != nil {
		a.log.Error("panel: could not read the overtime announcement's dismissal", "class", logErrClass(err))
		return pages.PanelAnnouncement{}
	}
	if dismissed {
		return pages.PanelAnnouncement{}
	}
	return pages.PanelAnnouncement{Action: overtimeAnnouncementHref, Back: r.URL.Path}
}

// overtimeAnnouncementDismiss stores the member's dismissal and returns to the page it was pressed on (branchBack: a panel
// read the inventory names, else the panel's home). The return keeps the path alone, never the query: branchBack matches exact
// paths, and losing a ?month= once, after a one-time dismissal, is the accepted cost (coordinator decision 2026-12-24). A business off the switch answers the router's own 404, as the Overtime
// page's routes do; a member the announcement is not for (a branch manager) writes nothing and is returned the same way as a
// press that wrote: there was nothing to dismiss.
func (a *AdminAuth) overtimeAnnouncementDismiss(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.overtimeOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := branchBack(r.PostForm.Get("back"))
	if !a.overtimeAnnouncementFor(id) {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if err := a.announcements.Dismiss(r.Context(), id.Admin, adminauth.PrefOvertimeAnnouncement); err != nil {
		a.log.Error("panel: could not store the overtime announcement's dismissal", "class", logErrClass(err))
		a.writeFailed(w, r, err)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
