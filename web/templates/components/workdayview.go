package components

// workdayview.go -- the Work Hours day modal's view (M17-35; docs/plan/m17-ik.md M17-35, PAGES §B.8). Every word and
// number is the server's: the handler hands this file times already printed in the business's zone, the minutes already
// written by shiftplan.FormatScreen, the sentences already chosen, and the template decides nothing but the markup.

// WorkDayView is the modal's body (the dialog's content, and the page of a request without the script).
type WorkDayView struct {
	// Href is the modal's own address (the script's refresh after a write).
	Href string
	// Name is the person; Sub the day and where ("Mon 15 Jun · Sliema" / "Mon 15 Jun · elsewhere").
	Name, Sub string
	// Position is the person's position, "" none.
	Position string
	// Fields are the hidden fields every write of the modal posts back (the modal's query).
	Fields WorkDayFields
	// Window is the work day's window ("05:00 → 05:00 next day"); "" when the server could not resolve it.
	Window string
	Start  WorkDayStart
	// Locked is the modal's lock sentence ("" in an open week): every write the lock closes is drawn closed.
	Locked string
	// Outcome is a write's notice (the day start's sentences); Problem the single error line.
	Outcome *DayCutoffOutcome
	Problem string
	// TooMany: the read passed the row cap -- no list and no figure.
	TooMany bool
	Review  *WorkDayReview
	// Band is the elsewhere mode's band ("" in unit mode); BandNote its second line.
	Band, BandNote string
	// Hidden are the sentences a branch reader gets instead of another venue's list (Q99 (b)).
	Hidden []string
	Rows   []WorkDayRow
	// Shifts are the planned day's lines ("09:00 → 17:00 · Sliema"); Labels its label lines.
	Shifts []string
	Labels []string
	// OtherLabels are the person's planned labels on the day at other units (choice 8): typed only when the record is
	// in the reader's view, else "Day marked at {unit}".
	OtherLabels []WorkDayOtherLabel
	// Rejected are the day's rejected leave records (Q95 (a)).
	Rejected []WorkDayRejected
	// Leave is the quick leave section (nil: not drawn).
	Leave *LeaveQuickView
	// Worked is the footer's figure (the refreshed grid row's).
	Worked string
	// AddHref is "+ Add manual" ("" not drawn: no add right, or a locked day).
	AddHref string
}

// WorkDayFields are the modal's query, posted back by each of its writes.
type WorkDayFields struct {
	Employee, Day, Unit, Mode, Zebra string
}

// WorkDayStart is the "Day starts at" line: head office's two-way editor, or a branch's read-only pill.
type WorkDayStart struct {
	// Value is H(D) ("05:00"); "" unresolved.
	Value string
	// Editor draws head office's editor (two presses: only this day, from this day onwards).
	Editor       bool
	OnlyAction   string
	OnwardAction string
}

// WorkDayReview is the unit mode's review panel.
type WorkDayReview struct {
	Count string
	Items []string
	// EveryVenue: the list holds every venue's punches of the day (the person mode in a view of the whole business).
	EveryVenue bool
	// YourVenues: the person mode in a branch's view -- the list holds the view's venues' punches, the others are
	// sentences.
	YourVenues bool
}

// WorkDayRow is one display row: a check-in and a check-out side by side, or a punch without a direction alone.
type WorkDayRow struct {
	In, Out, Undirected *WorkDaySide
	// Suggest is the suggested check-in's sentence ("" none) -- a status line; its Accept is the manual dialog's.
	Suggest string
}

// WorkDaySide is one punch of a display row.
type WorkDaySide struct {
	ID string
	// Dir is "in", "out" or "" (no recognised direction); DirWord its chip.
	Dir, DirWord string
	Time, Area   string
	Manual       bool
	// Approval is the approval tag ("" none); Tone is "pending", "approved" or "rejected".
	Approval, Tone string
	// Channel is the channel chip ("" none -- a partner row draws no evidence, K-39).
	Channel  string
	Warnings []string
	// Void draws the bin (the void's own answer, never a second gate); VoidNote is the sentence a refused void draws
	// instead (the linked manager's own record).
	Void     bool
	VoidNote string
	// VoidAction is the bin's write.
	VoidAction string
}

// WorkDayOtherLabel is another unit's planned label of the person on the day. Code and Word are "" when the record is
// out of the reader's view: the line then names the unit alone.
type WorkDayOtherLabel struct {
	Unit       string
	Code, Word string
}

// WorkDayRejected is one rejected leave record on the day.
type WorkDayRejected struct {
	Word, Range string
	// Reason is "" for a reader the record's reason is not shown to.
	Reason string
}

// WorkDayMissing is the empty side's words.
func WorkDayMissing(in bool) string {
	if in {
		return "Missing check in"
	}
	return "Missing check out"
}
