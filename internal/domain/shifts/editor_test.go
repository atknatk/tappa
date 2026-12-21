package shifts

// editor_test.go -- the cover search's boundary (M17-17), pure: the query's shape and the LIKE pattern's escapes.

import (
	"errors"
	"strings"
	"testing"
)

func TestParseCoverQuery(t *testing.T) {
	tests := []struct {
		name, raw, want string
		ok              bool
	}{
		{"a name", "maria", "maria", true},
		{"trimmed", "  Borg ", "Borg", true},
		{"a Maltese name", "Ċensu Żammit", "Ċensu Żammit", true},
		{"sixty-four characters", strings.Repeat("ħ", MaxCoverQuery), strings.Repeat("ħ", MaxCoverQuery), true},
		{"empty", "", "", false},
		{"only spaces", "   ", "", false},
		{"sixty-five characters", strings.Repeat("a", MaxCoverQuery+1), "", false},
		{"invalid UTF-8", "ma\xffria", "", false},
		{"a NUL", "ma\x00ria", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCoverQuery(tt.raw)
			if tt.ok {
				if err != nil || got != tt.want {
					t.Errorf("ParseCoverQuery(%q) = %q, %v; want %q", tt.raw, got, err, tt.want)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("ParseCoverQuery(%q) error %v, want ErrInvalid", tt.raw, err)
			}
		})
	}
}

// TestCoverPattern_EscapesTheWildcards: % and _ and the escape character itself are literal (the statement's ESCAPE
// '\'), so a query of "%" finds a name with a percent sign, not everyone.
func TestCoverPattern_EscapesTheWildcards(t *testing.T) {
	tests := map[string]string{
		"maria":   `%maria%`,
		"100%":    `%100\%%`,
		"a_b":     `%a\_b%`,
		`back\sl`: `%back\\sl%`,
		`\%_`:     `%\\\%\_%`,
	}
	for q, want := range tests {
		if got := coverPattern(q); got != want {
			t.Errorf("coverPattern(%q) = %q, want %q", q, got, want)
		}
	}
}
