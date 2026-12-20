package shiftplan

import "strconv"

// FormatScreen prints minutes the way every hour column on screen does (PAGES §A.4): "{h}h {m}m" -- "8h 0m",
// "31h 15m", "0h 5m". A negative amount carries a leading "-" ("-5h 0m"); the grid never shows one.
func FormatScreen(minutes int64) string { return format(minutes, "h ", "m") }

// FormatPDF prints minutes the way the PDF export does (PAGES §A.9): "{h} h {m} m", with the spaces of print --
// "40 h 0 m". The same number as FormatScreen, written for paper.
func FormatPDF(minutes int64) string { return format(minutes, " h ", " m") }

func format(minutes int64, hours, mins string) string {
	sign := ""
	// Through uint64, so that the most negative int64 has a magnitude too.
	u := uint64(minutes)
	if minutes < 0 {
		sign = "-"
		u = -u
	}
	return sign + strconv.FormatUint(u/60, 10) + hours + strconv.FormatUint(u%60, 10) + mins
}
