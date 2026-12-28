package leaverules

import "github.com/atknatk/tappa/internal/domain/workweek"

// Tone is a badge's tone. The template maps it onto the palette (saffron for Amber, tomato for Red); the label's
// own badge is M17-16's exception pair. There is no new colour (M17-25).
type Tone uint8

const (
	// Neutral is the badge's plain tone.
	Neutral Tone = iota + 1
	// Amber warns: few annual days left, or sick's half-pay tier.
	Amber
	// Red stops: nothing left, or the limit blocks the day.
	Red
)

// Badge is a badge's value and tone, never its text: the template words it (HR-REF §3.3.1; PAGES §A.7.1,
// §B.8.4). A badge that is not Shown is not drawn. Badges are drawn for full-time staff only.
type Badge struct {
	Shown bool
	// Used and Of are the annual "used/allowance" and the sick "used/(full+half)".
	Used, Of int
	// FullUsed and HalfUsed are sick's hint: full-pay and half-pay days used, said apart.
	FullUsed, HalfUsed int
	// HalfPay asks for the amber half-pay warning: the day falls in sick's half-pay tier.
	HalfPay bool
	// Until is maternity's "-> DD/MM": the episode's last paid day.
	Until workweek.Date
	// UsedUp is maternity's "Used": the limit blocks the day.
	UsedUp bool
	Tone   Tone
}

// AnnualBadge is the annual badge: used/allowance; red once nothing remains, amber at amberDays or fewer
// remaining (the business's badge_amber_days), neutral otherwise. The value is the single counter's.
func AnnualBadge(s Staffing, a AnnualUsage, amberDays int) Badge {
	if s != FullTime {
		return Badge{}
	}
	b := Badge{Shown: true, Used: a.Used, Of: a.Allowance, Tone: Neutral}
	switch remaining := a.Allowance - a.Used; {
	case remaining <= 0:
		b.Tone = Red
	case remaining <= amberDays:
		b.Tone = Amber
	}
	return b
}

// SickBadge is the sick badge: used/(full+half), toned by the next tier -- Full neutral, Half amber, None or
// Blocked red -- with the half-pay warning when the day is in the half-pay tier (LG-06).
func SickBadge(s Staffing, u Usage, limit Limit) Badge {
	if s != FullTime {
		return Badge{}
	}
	b := Badge{
		Shown:    true,
		Used:     u.FullUsed + u.HalfUsed,
		Of:       limit.Full + limit.Half,
		FullUsed: u.FullUsed,
		HalfUsed: u.HalfUsed,
		HalfPay:  u.NextTier == Half,
		Tone:     Neutral,
	}
	switch {
	case u.Blocked || u.NextTier == None:
		b.Tone = Red
	case u.NextTier == Half:
		b.Tone = Amber
	}
	return b
}

// MaternityBadge is the maternity badge: none before an episode (no marked day in the day's period), "Used"
// while the limit blocks the day (red), otherwise the episode's last paid day (neutral).
func MaternityBadge(s Staffing, u Usage) Badge {
	switch {
	case s != FullTime:
		return Badge{}
	case u.Blocked:
		return Badge{Shown: true, UsedUp: true, Tone: Red}
	case u.FullUsed+u.HalfUsed+u.NoneUsed == 0:
		return Badge{}
	}
	return Badge{Shown: true, Until: u.PeriodEnd, Tone: Neutral}
}
