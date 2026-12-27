package config_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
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

// rtA and rtB are two canonical business ids; rtA sorts before rtB in byte order.
const (
	rtA = "0f8e2a8c-0000-4000-8000-00000000000a"
	rtB = "7c1d9e44-0000-4000-8000-00000000000b"
)

// TestParseRetentionAutoTenants (Q13 S7, U6 (b)): empty and blanks are off; a list of canonical ids is on, in byte
// order; `*`, an empty entry, a duplicate, the nil id and every other spelling is refused, named by the key and the
// entry's position, never by the value.
func TestParseRetentionAutoTenants(t *testing.T) {
	for _, raw := range []string{"", " ", " \t\n "} {
		a, err := config.ParseRetentionAutoTenants(raw)
		if err != nil || a.Enabled() || len(a.IDs()) != 0 {
			t.Errorf("%q: Enabled %v, %d ids, %v; want off", raw, a.Enabled(), len(a.IDs()), err)
		}
	}
	a, err := config.ParseRetentionAutoTenants(" " + rtB + " , " + rtA + " ")
	if err != nil || !a.Enabled() {
		t.Fatalf("a two-entry list: Enabled %v, %v", a.Enabled(), err)
	}
	if ids := a.IDs(); len(ids) != 2 || ids[0].String() != rtA || ids[1].String() != rtB {
		t.Errorf("IDs() = %v, want %s then %s", ids, rtA, rtB)
	}
	for _, raw := range []string{
		"*", rtA + ",*", "* ", rtA + ",", "," + rtA, rtA + ",," + rtB, rtA + "," + rtA,
		"00000000-0000-0000-0000-000000000000", strings.ToUpper(rtA), "{" + rtA + "}", "urn:uuid:" + rtA,
		strings.ReplaceAll(rtA, "-", ""), "yes", "all",
	} {
		_, err := config.ParseRetentionAutoTenants(raw)
		if err == nil {
			t.Errorf("%q was accepted", raw)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, config.EnvRetentionAutoTenants) || !strings.Contains(msg, "entry ") ||
			!strings.HasSuffix(msg, "(the value is not repeated here)") {
			t.Errorf("%q: the refusal %q does not name the key and the entry", raw, msg)
		}
		if strings.Contains(strings.ToLower(msg), "0f8e2a8c") || strings.Contains(msg, "urn:") {
			t.Errorf("%q: the refusal repeats the value: %q", raw, msg)
		}
	}
}

// TestRetentionJob_OffWhenEitherKeyIsEmpty: the job's gate is on only when the period AND the list are both set.
func TestRetentionJob_OffWhenEitherKeyIsEmpty(t *testing.T) {
	days, err := config.ParseRetentionDays("30")
	if err != nil {
		t.Fatal(err)
	}
	list, err := config.ParseRetentionAutoTenants(rtA)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		r    config.Retention
		a    config.RetentionAuto
		on   bool
	}{
		{"neither", config.Retention{}, config.RetentionAuto{}, false},
		{"the period alone", days, config.RetentionAuto{}, false},
		{"the list alone", config.Retention{}, list, false},
		{"both", days, list, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ids, on := config.RetentionJob(tc.r, tc.a)
			if on != tc.on {
				t.Fatalf("on = %v, want %v", on, tc.on)
			}
			if !on && (d != 0 || ids != nil) {
				t.Fatalf("off answered %d days and %v", d, ids)
			}
			if on && (d != 30 || len(ids) != 1 || ids[0].String() != rtA) {
				t.Fatalf("on answered %d days and %v", d, ids)
			}
		})
	}
}

// TestAnnounceRetentionJob_SaysOnOrOffAndNoId: one INFO line in each state, naming the variable and "on" or "off"; no
// business id, no period and no count of businesses is on the line.
func TestAnnounceRetentionJob_SaysOnOrOffAndNoId(t *testing.T) {
	days, err := config.ParseRetentionDays("28571")
	if err != nil {
		t.Fatal(err)
	}
	list, err := config.ParseRetentionAutoTenants(rtA + "," + rtB)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		r    config.Retention
		a    config.RetentionAuto
		want string
	}{
		{"off: neither", config.Retention{}, config.RetentionAuto{}, "off"},
		{"off: the list without the period", config.Retention{}, list, "off"},
		{"off: the period without the list", days, config.RetentionAuto{}, "off"},
		{"on", days, list, "on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			noTime := func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			}
			config.AnnounceRetentionJob(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: noTime})), tc.r, tc.a)
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 {
				t.Fatalf("%d lines, want exactly one: %q", len(lines), buf.String())
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
				t.Fatalf("not JSON: %v", err)
			}
			if rec["level"] != "INFO" || rec["variable"] != config.EnvRetentionAutoTenants || rec["retention_job"] != tc.want {
				t.Fatalf("line = %v, want INFO, variable %s, retention_job %q", rec, config.EnvRetentionAutoTenants, tc.want)
			}
			for k := range rec {
				switch k {
				case "level", "msg", "variable", "retention_job":
				default:
					t.Fatalf("the line carries an attribute %q: %s", k, lines[0])
				}
			}
			for _, needle := range []string{"0f8e2a8c", "7c1d9e44", "28571", " 2 "} {
				if strings.Contains(lines[0], needle) {
					t.Fatalf("the line carries %q: %s", needle, lines[0])
				}
			}
		})
	}
}

// TestLoad_RetentionAutoTenantsIsOffUnlessSet: unset and empty load off; a list reaches Config.RetentionAuto; a bad
// value stops the start-up, named by the key and without the value.
func TestLoad_RetentionAutoTenantsIsOffUnlessSet(t *testing.T) {
	setRequired(t)
	t.Setenv(config.EnvRetentionAutoTenants, "")
	if err := os.Unsetenv(config.EnvRetentionAutoTenants); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load()
	if err != nil || c.RetentionAuto.Enabled() {
		t.Fatalf("unset: Enabled %v, %v", c != nil && c.RetentionAuto.Enabled(), err)
	}
	t.Setenv(config.EnvRetentionAutoTenants, "")
	if c, err = config.Load(); err != nil || c.RetentionAuto.Enabled() {
		t.Fatalf("empty: %v", err)
	}
	t.Setenv(config.EnvRetentionAutoTenants, rtA)
	if c, err = config.Load(); err != nil || !c.RetentionAuto.Enabled() {
		t.Fatalf("a list: %v", err)
	}
	t.Setenv(config.EnvRetentionAutoTenants, rtA+",*")
	_, err = config.Load()
	if err == nil {
		t.Fatal("a list with * loaded")
	}
	if !strings.Contains(err.Error(), config.EnvRetentionAutoTenants) || strings.Contains(err.Error(), "0f8e2a8c") {
		t.Fatalf("the start-up error does not name the key or carries the value: %v", err)
	}
}

// retentionAutoValue is a line that gives TAPPA_RETENTION_AUTO_TENANTS a value: `KEY=x`, `KEY: x`.
var retentionAutoValue = regexp.MustCompile(`TAPPA_RETENTION_AUTO_TENANTS\s*[:=]\s*["']?[0-9a-zA-Z*{]`)

// TestRetentionAutoTenants_NoManifestGivesItAValue: the job is off in every environment this repository ships --
// production, sandbox and the example env file name the key at most with no value. Filling it is a separate USER word.
// CONTROL: the planted lines are caught and the empty ones are not.
func TestRetentionAutoTenants_NoManifestGivesItAValue(t *testing.T) {
	for _, line := range []string{"TAPPA_RETENTION_AUTO_TENANTS=" + rtA, `  TAPPA_RETENTION_AUTO_TENANTS: "` + rtA + `"`,
		"TAPPA_RETENTION_AUTO_TENANTS=*"} {
		if !retentionAutoValue.MatchString(line) {
			t.Fatalf("CONTROL: %q is not caught", line)
		}
	}
	for _, line := range []string{"TAPPA_RETENTION_AUTO_TENANTS=", `  TAPPA_RETENTION_AUTO_TENANTS: ""`,
		"# TAPPA_RETENTION_AUTO_TENANTS -- the job's list"} {
		if retentionAutoValue.MatchString(line) {
			t.Fatalf("CONTROL: %q is caught", line)
		}
	}
	root := filepath.Join("..", "..")
	files := []string{filepath.Join(root, ".env.example")}
	for _, dir := range []string{"deploy/k8s", "deploy/sandbox"} {
		m, err := filepath.Glob(filepath.Join(root, dir, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 5 {
		t.Fatalf("PREMISE: %d files to read", len(files))
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if retentionAutoValue.MatchString(line) {
				t.Errorf("%s:%d gives %s a value; it ships empty", p, i+1, config.EnvRetentionAutoTenants)
			}
		}
	}
}
