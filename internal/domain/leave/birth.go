package leave

import (
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/permission"
)

// Op is the write a birth status is asked for.
type Op uint8

const (
	// OpMark is real leave written in Work Hours (Mark).
	OpMark Op = iota + 1
	// OpConfirm is a planned label turned into real leave (Confirm): the step it takes.
	OpConfirm
	// OpPlan is a roster label written in Shifts (M17-23).
	OpPlan
)

// BirthStatus is a write's status (M17-22 choice 7; Q90 (b), user decision 2026-12-21). Pure: the actor's role and
// mode come from actor.
//
//   - A roster label (OpPlan) is always planned; Q90 does not touch it.
//   - A CREDITING type (annual, sick, maternity, unpaid) written or confirmed by anyone who is not head office (a
//     branch manager) is pending: head office decides.
//   - Otherwise -- head office or the owner writing, or a rest type (weekly off, day off) by anyone -- the type's
//     requires_approval decides: pending when it is on, approved when it is off (the preset's).
//
// Head office is permission.HeadOffice: the owner and an 'all' manager. A role or mode the matrix does not know is
// not head office, so its crediting write is held pending -- never approved by a guess.
func BirthStatus(actor permission.Actor, t leaverules.TypeConfig, op Op) leaverules.Status {
	if op == OpPlan {
		return leaverules.Planned
	}
	if crediting(t.Code) && !permission.HeadOffice(actor) {
		return leaverules.Pending
	}
	if t.RequiresApproval {
		return leaverules.Pending
	}
	return leaverules.Approved
}

// crediting reports whether code gives credit when approved: annual, sick, maternity and unpaid (00144's
// leave_approval_needs_head_office names the same four). A code outside the closed set is treated as crediting, so
// it is never approved by default.
func crediting(code leaverules.Code) bool {
	class, ok := leaverules.ClassOf(code)
	return !ok || class != leaverules.Rest
}
