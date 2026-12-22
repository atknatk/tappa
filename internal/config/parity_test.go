package config

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestParseParityTenants (FD-1): empty or blanks is on for nobody; a canonical list is on for exactly its businesses
// (entries trimmed); every malformed entry, the nil UUID, another spelling and a repeat are refused, named by position,
// and the error never carries the value.
func TestParseParityTenants(t *testing.T) {
	a, b := "3f1c2a7e-5b6d-4e8f-9a0b-1c2d3e4f5a6b", "8b9c0d1e-2f3a-4b5c-8d6e-7f8a9b0c1d2e"
	for _, raw := range []string{"", "   ", "\t\n"} {
		s, err := ParseParityTenants(raw)
		if err != nil || s.Len() != 0 || s.On(uuid.MustParse(a)) {
			t.Errorf("%q: %v, %d on; want on for nobody", raw, err, s.Len())
		}
	}
	s, err := ParseParityTenants(" " + a + " ,\t" + b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Len() != 2 || !s.On(uuid.MustParse(a)) || !s.On(uuid.MustParse(b)) || s.On(uuid.New()) || s.On(uuid.Nil) {
		t.Errorf("the two-entry switch: %d on, a %v, b %v", s.Len(), s.On(uuid.MustParse(a)), s.On(uuid.MustParse(b)))
	}
	for _, c := range []struct {
		what, raw, entry string
	}{
		{"an empty entry", a + ",,", "entry 2 "},
		{"a trailing comma", a + ",", "entry 2 "},
		{"the nil UUID", "00000000-0000-0000-0000-000000000000", "entry 1 "},
		{"upper case", strings.ToUpper(a), "entry 1 "},
		{"braces", "{" + a + "}", "entry 1 "},
		{"a urn", "urn:uuid:" + a, "entry 1 "},
		{"no hyphens", strings.ReplaceAll(a, "-", ""), "entry 1 "},
		{"a name", "kebab-factory", "entry 1 "},
		{"a space-separated list", a + " " + b, "entry 1 "},
		{"a repeat", a + "," + b + "," + a, "entry 3 repeats"},
	} {
		_, err := ParseParityTenants(c.raw)
		if err == nil {
			t.Errorf("%s: accepted", c.what)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, EnvParityTenants) || !strings.Contains(msg, c.entry) {
			t.Errorf("%s: %q, want it to name %s and %q", c.what, msg, EnvParityTenants, c.entry)
		}
		if strings.Contains(msg, a[:8]) || strings.Contains(msg, b[:8]) || strings.Contains(msg, "kebab") {
			t.Errorf("%s: the error carries the value: %q", c.what, msg)
		}
	}
}
