package config_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/config"
)

// TestParseRetentionDays (Q13 S1): unset, empty and blanks are off; the two ends of the range are set; every other
// spelling is refused with one text that names the key and carries no part of the value.
//
// Surrounding blanks are refused, not trimmed (ParseRetentionDays's doc): " 7 " is in the refused rows, while blanks
// alone are off.
func TestParseRetentionDays(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"a space", " "},
		{"blanks", " \t\n "},
	} {
		t.Run("off/"+tc.name, func(t *testing.T) {
			r, err := config.ParseRetentionDays(tc.raw)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if r.Set() {
				t.Fatal("Set() = true for an empty value")
			}
			if d, ok := r.Days(); ok || d != 0 {
				t.Fatalf("Days() = %d, %v; want 0, false", d, ok)
			}
		})
	}

	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"1", 1},
		{"730", 730},
		{"36500", 36500},
	} {
		t.Run("set/"+tc.raw, func(t *testing.T) {
			r, err := config.ParseRetentionDays(tc.raw)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if d, ok := r.Days(); !r.Set() || !ok || d != tc.want {
				t.Fatalf("Set() = %v, Days() = %d, %v; want true, %d, true", r.Set(), d, ok, tc.want)
			}
		})
	}
	if config.RetentionDaysMax != 36500 {
		t.Fatalf("RetentionDaysMax = %d; M16-63's ceiling is 36500", config.RetentionDaysMax)
	}

	// CONTROL: the refusal of a value that shares no character with any row below. Every row's text must be this
	// one, byte for byte -- a text that does not depend on the value cannot carry it, including the rows whose value
	// is a substring of the fixed text ("0" is in "36500").
	_, ctrl := config.ParseRetentionDays("x")
	if ctrl == nil {
		t.Fatal("CONTROL: \"x\" accepted")
	}
	want := ctrl.Error()
	if !strings.Contains(want, config.EnvRetentionDays) || !strings.HasSuffix(want, "(the value is not repeated here)") {
		t.Fatalf("CONTROL: the refusal %q does not name %s or does not say the value is not repeated", want, config.EnvRetentionDays)
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"zero", "0"},
		{"past the ceiling", "36501"},
		{"far past the ceiling", "99999"},
		{"six digits", "100000"},
		{"an overflowing number", "99999999999999999999999"},
		{"a minus sign", "-1"},
		{"a plus sign", "+5"},
		{"a leading zero", "05"},
		{"zeros", "000"},
		{"a unit", "1d"},
		{"a decimal", "1.5"},
		{"surrounding blanks", " 7 "},
		{"a leading blank", " 7"},
		{"a trailing newline", "7\n"},
		{"an inner blank", "3 0"},
		{"an Arabic-Indic digit", "٧"},
		{"a fullwidth digit", "７"},
		{"a word", "seven"},
		{"a hex number", "0x10"},
		{"an exponent", "1e3"},
		{"an underscore", "1_000"},
	} {
		t.Run("refused/"+tc.name, func(t *testing.T) {
			r, err := config.ParseRetentionDays(tc.raw)
			if err == nil {
				t.Fatalf("%q accepted as %v", tc.raw, r)
			}
			if r.Set() {
				t.Fatal("a refused value left Set() = true")
			}
			if err.Error() != want {
				t.Fatalf("refusal of %q = %q; want the one fixed text %q", tc.raw, err.Error(), want)
			}
			// The value's own text, where the fixed text does not happen to contain it (the identity above covers
			// the rest).
			if v := strings.TrimSpace(tc.raw); len(v) > 1 && !strings.Contains(want, v) && strings.Contains(err.Error(), v) {
				t.Fatalf("the refusal carries the value: %q", err.Error())
			}
		})
	}
}

// TestLoad_RetentionDaysIsOffUnlessSet (Q13 S1): Load with the key unset is off and loads; an empty value is off; a set
// value reaches Config.Retention; a bad value stops the start-up, named by the key and without the value.
func TestLoad_RetentionDaysIsOffUnlessSet(t *testing.T) {
	setRequired(t)
	// Unset, not empty: t.Setenv restores whatever the environment held, and Unsetenv makes the first row "undefined".
	t.Setenv(config.EnvRetentionDays, "")
	if err := os.Unsetenv(config.EnvRetentionDays); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load()
	if err != nil {
		t.Fatalf("Load with the key unset: %v", err)
	}
	if c.Retention.Set() {
		t.Fatal("unset loaded as set")
	}

	t.Setenv(config.EnvRetentionDays, "")
	if c, err = config.Load(); err != nil {
		t.Fatalf("empty: %v", err)
	}
	if c.Retention.Set() {
		t.Fatal("empty loaded as set")
	}

	t.Setenv(config.EnvRetentionDays, "4321")
	if c, err = config.Load(); err != nil {
		t.Fatalf("4321: %v", err)
	}
	if d, ok := c.Retention.Days(); !ok || d != 4321 {
		t.Fatalf("4321 loaded as %d, %v", d, ok)
	}

	t.Setenv(config.EnvRetentionDays, "4321d")
	_, err = config.Load()
	if err == nil {
		t.Fatal("4321d loaded")
	}
	if !strings.Contains(err.Error(), config.EnvRetentionDays) || strings.Contains(err.Error(), "4321") {
		t.Fatalf("the start-up error does not name the key or carries the value: %v", err)
	}
}

// TestAnnounceRetention_TheStateIsOnTheStartUpLineAndTheNumberIsNot (Q13 S1): one INFO line in each state, naming the
// variable and "off" or "set"; the configured number appears nowhere on the line.
func TestAnnounceRetention_TheStateIsOnTheStartUpLineAndTheNumberIsNot(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"off", "", "off"},
		{"set", "28571", "set"},
		{"set at the ceiling", strconv.Itoa(config.RetentionDaysMax), "set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := config.ParseRetentionDays(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			// The time is dropped: its fractional seconds could spell the number by chance.
			noTime := func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			}
			config.AnnounceRetention(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: noTime})), r)
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 {
				t.Fatalf("%d lines, want exactly one: %q", len(lines), buf.String())
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
				t.Fatalf("not JSON: %v", err)
			}
			if rec["level"] != "INFO" || rec["variable"] != config.EnvRetentionDays || rec["retention"] != tc.want {
				t.Fatalf("line = %v, want INFO, variable %s, retention %q", rec, config.EnvRetentionDays, tc.want)
			}
			// No attribute beyond these four, so a number cannot ride in under another name.
			for k := range rec {
				switch k {
				case "level", "msg", "variable", "retention":
				default:
					t.Fatalf("the line carries an attribute %q: %s", k, lines[0])
				}
			}
			if tc.raw != "" && strings.Contains(lines[0], tc.raw) {
				t.Fatalf("the line carries the number: %s", lines[0])
			}
		})
	}
}
