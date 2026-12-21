package leaverules

import "testing"

func TestAnnualBadge(t *testing.T) {
	tests := []struct {
		name string
		used int
		want Tone
	}{
		{"remaining = threshold + 1 is neutral", 10, Neutral},
		{"remaining = threshold is amber", 11, Amber},
		{"remaining = 0 is red", 14, Red},
		{"over the allowance is red", 15, Red},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := AnnualBadge(FullTime, AnnualUsage{Allowance: 14, Used: tt.used}, 3)
			if !b.Shown || b.Used != tt.used || b.Of != 14 || b.Tone != tt.want {
				t.Errorf("badge = %+v; want shown, %d/14, tone %v", b, tt.used, tt.want)
			}
		})
	}
}

// TestSickAndMaternityBadges is LG-06 plus the other tones and the maternity forms.
func TestSickAndMaternityBadges(t *testing.T) {
	t.Run("LG-06 badge and notice", func(t *testing.T) {
		sick := SickBadge(FullTime, Usage{Code: Sick, FullUsed: 15, HalfUsed: 3, NextTier: Half}, sickLimit)
		want := Badge{Shown: true, Used: 18, Of: 51, FullUsed: 15, HalfUsed: 3, HalfPay: true, Tone: Amber}
		if sick != want {
			t.Errorf("sick badge = %+v; want %+v", sick, want)
		}
		if m := MaternityBadge(FullTime, Usage{Code: Maternity, NextTier: Full}); m.Shown {
			t.Errorf("maternity with nothing used = %+v; want no badge", m)
		}
		if b := SickBadge(FullTime, Usage{Code: Sick, FullUsed: 3, NextTier: Full}, sickLimit); b.HalfPay {
			t.Error("sick at the full tier asks for the half-pay notice")
		}
	})
	t.Run("sick tones", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			u    Usage
			want Tone
		}{
			{"full is neutral", Usage{NextTier: Full}, Neutral},
			{"half is amber", Usage{NextTier: Half}, Amber},
			{"none is red", Usage{NextTier: None, Blocked: true}, Red},
			{"blocked at full is red", Usage{NextTier: Full, Blocked: true}, Red},
		} {
			if got := SickBadge(FullTime, tt.u, sickLimit).Tone; got != tt.want {
				t.Errorf("%s: tone %v; want %v", tt.name, got, tt.want)
			}
		}
	})
	t.Run("maternity forms", func(t *testing.T) {
		open := MaternityBadge(FullTime, Usage{Code: Maternity, FullUsed: 10, NextTier: Full, PeriodEnd: day("2026-06-07")})
		if want := (Badge{Shown: true, Until: day("2026-06-07"), Tone: Neutral}); open != want {
			t.Errorf("during an episode = %+v; want %+v", open, want)
		}
		used := MaternityBadge(FullTime, Usage{Code: Maternity, FullUsed: 98, NextTier: None, Blocked: true})
		if want := (Badge{Shown: true, UsedUp: true, Tone: Red}); used != want {
			t.Errorf("blocked = %+v; want %+v", used, want)
		}
	})
	t.Run("no badge for staff who are not full time", func(t *testing.T) {
		for _, s := range []Staffing{NotFullTime, StaffingUnset} {
			if AnnualBadge(s, AnnualUsage{Allowance: 0, Used: 1}, 3).Shown ||
				SickBadge(s, Usage{NextTier: Half}, sickLimit).Shown ||
				MaternityBadge(s, Usage{FullUsed: 3, Blocked: true}).Shown {
				t.Errorf("staffing %v draws a badge", s)
			}
		}
	})
}
