package tap

// weeklock.go -- the tap engine's one step outside the policy engine (M17-47, ADR 0054 D6, CLAUDE.md §5): an ok tap in
// a locked week of the person's home unit is recorded for a manager's review. U6: USER 2026-12-26: yes -- this
// file is the rule's one place. The lock's source is not asked: a unit-week whose newest event is 'lock' counts
// whoever set it, so a panel lock set before the business connected counts too -- the step leans toward more review.
//
// WHY AFTER THE VERDICT, NOT A GUARDRAIL (K2): a guardrail is terminal. It would drop the baseline's evidence notes,
// turn the business's own deny into a flag and replace the deciding rule's sid. The step changes ONE thing, an ok into
// a flag, and keeps everything the engine said: MatchedSid, Layer, PolicyVersionID, PolicyContext (the engine's frozen
// input -- the step is outside it), the notes and the trust score. The named cost: the trail names an allow rule while
// the record is flag; the note says why.

// WeekLockedNote is the record's note for such a tap. USER text, placeholder (the 2026-12-25 list): it enters the
// immutable transactions row (§4.3), so it does not merge without the USER's word. It names no source, as the step
// asks none (the coordinator's wording, 2026-12-26). The panel shows it; the person's
// result screen prints no note (CLAUDE.md §9).
const WeekLockedNote = "Week locked; decide after it is unlocked."

// WeekLock is the facts the caller reads in the employer's context (a holding tap's record is the employer's, so its
// connection, switch and home unit are): whether the business has a connected system (its RMS), whether its parity
// switch is on, and the tap's candidate weeks -- the week of the tap's local day and of the day before (the belt's
// model, 00161's tappa_hr_week_open). The caller reads no week while the switch is off.
type WeekLock struct {
	Connected bool
	Parity    bool
	Weeks     []LockWeek
}

// LockWeek is one candidate week: whether the person had a home unit on its Monday, and whether that unit-week's newest
// event is a lock.
type LockWeek struct {
	Homed  bool
	Locked bool
}

// Holds is the rule's question: connected, the switch on, and a candidate week locked on the person's home unit. A week
// with no home unit is not locked (the lock does not touch it); the location's own week is never read.
func (w WeekLock) Holds() bool {
	if !w.Connected || !w.Parity {
		return false
	}
	for _, k := range w.Weeks {
		if k.Homed && k.Locked {
			return true
		}
	}
	return false
}

// lockedWeekReview is the step: only ok becomes flag. reject (the business's deny included), ignored (the debounce ran
// first), a redirect and a flag stay as they are -- the system never approves on its own and never refuses for a lock
// (§4.6).
func lockedWeekReview(dec *Decision, w WeekLock) {
	if dec.Verdict != VerdictOK || !w.Holds() {
		return
	}
	dec.Verdict = VerdictFlag
	dec.Note = appendNote(dec.Note, WeekLockedNote)
}
