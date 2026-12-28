package brand

// labels.go -- THE HR LABELS' NAMED EXCEPTION TO THE PALETTE (M17-16; CLAUDE.md §9, ADR 0052 K4, the user's answer
// to Q86). The Shifts page draws six day labels as light-ground/dark-text badges and the visitor tag in one text
// colour; the Work Hours grid (M17-34, Q97) adds its review ring, pending and odd corner badges and elsewhere box.
// None of these values is a palette token. They live in tailwind.config.js's hrLabel block -- outside
// `colors`, so no utility exists for any of them -- and this file is their Go copy, pinned to that block by
// TestHRLabels_TheGoCopyEqualsTailwindConfig and held to WCAG AA by TestHRLabels_EveryPairReachesAA.
//
// Nothing in the product reads these values at run time: the badges are CSS rules. The copy exists so that the
// contrast is computed from numbers the test did not type twice, the way the palette's is.

import "slices"

// HRLabelPair is one badge: its ground and its text.
type HRLabelPair struct {
	// Name is the block's stem: "weekly-off" for weekly-off-bg and weekly-off-fg.
	Name         string
	Ground, Text uint32
}

// The six badges, in the order the grid lists the labels, and the visitor tag's text.
var hrLabelPairs = [...]HRLabelPair{
	{"weekly-off", 0xF1F5F9, 0x1E293B},
	{"annual", 0xD1FAE5, 0x065F46},
	{"unpaid", 0xFFE4E6, 0x9F1239},
	{"day-off", 0xE0F2FE, 0x075985},
	{"sick", 0xFFEDD5, 0x9A3412},
	{"maternity", 0xFCE7F3, 0x9D174D},
}

// HRVisitorHex is the visitor tag's text. Its grounds are paper and the zebra row (porcelain at 50% over paper)
// -- never porcelain itself, where it is 4.36:1 (TestHRLabels_TheVisitorTagReachesAAOnItsGrounds).
const HRVisitorHex = 0xB45309

// The Work Hours grid's marks (M17-34; ADR 0052 K4, the user's decision of 2026-12-09; tones Q97's, approved by the
// coordinator 2026-12-22). Each is measured on the grounds it is drawn on (TestHRLabels_TheWorkHoursMarksReachAAOnTheirGrounds):
// a text 4.5:1, a non-text mark 3:1 (WCAG 1.4.11) on paper, the zebra row and the green-lite chip.
const (
	// HRReviewRingHex is the review ring: a hollow, non-text ring.
	HRReviewRingHex = 0x7C3AED
	// HRPendingFillHex is the pending corner badge's filled dot -- the visitor tag's dark amber, a non-text mark -- and
	// HRPendingTextHex its numeral, white on the fill.
	HRPendingFillHex = 0xB45309
	HRPendingTextHex = 0xFFFFFF
	// HROddFrameHex is the odd-count corner badge's 2 px frame (raw neither 2 nor 4), the same dark amber, round a
	// paper inside and an ink numeral. Amber is never a text colour on this grid but the visitor tag's.
	HROddFrameHex = 0xB45309
	// HRElsewhereHex is the elsewhere box's dashed frame and its text (hours and venue name). The box's inside is
	// always paper, so the text is measured on paper; the frame stands on the cell's ground.
	HRElsewhereHex = 0x1D4ED8
)

// HRLabelPairs is the six badges, a copy.
func HRLabelPairs() []HRLabelPair { return slices.Clone(hrLabelPairs[:]) }

// HRLabelContrast is a badge's text-on-ground contrast (WCAG 2.x).
func HRLabelContrast(p HRLabelPair) float64 {
	return contrastRatio(paletteColor(p.Ground), paletteColor(p.Text))
}

// HRVisitorContrasts is the visitor tag's contrast on its two grounds: paper, and the zebra row -- porcelain at
// 50% over paper, composited per channel in sRGB the way a browser paints it, the half-way channel rounded DOWN
// (the lower of the two contrasts; the other rounding is higher, measured in the test).
func HRVisitorContrasts() (paper, zebra float64) {
	text := paletteColor(HRVisitorHex)
	return contrastRatio(text, paletteColor(palettePaperHex)), contrastRatio(text, hrZebra())
}

// HRContrastOn is a colour's contrast on a ground (WCAG 2.x), for the marks above.
func HRContrastOn(fg, ground uint32) float64 {
	return contrastRatio(paletteColor(fg), paletteColor(ground))
}

// HRZebraHex is the zebra row as one colour: porcelain at 50% over paper, the half-way channel rounded down.
func HRZebraHex() uint32 {
	z := hrZebra()
	return uint32(z.R)<<16 | uint32(z.G)<<8 | uint32(z.B)
}

// hrZebra is porcelain at 50% over paper.
func hrZebra() Color {
	p, q := paletteColor(palettePorcelainHex), paletteColor(palettePaperHex)
	half := func(a, b uint8) uint8 { return uint8((uint16(a) + uint16(b)) / 2) }
	return Color{R: half(p.R, q.R), G: half(p.G, q.G), B: half(p.B, q.B)}
}
