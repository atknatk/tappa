package config_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
)

// TestStaffPasswordTenants_Parse holds TAPPA_STAFF_PASSWORD_TENANTS' three forms (M16-51, ADR 0051 §2.8):
// empty is none (the routes do not exist -- [H51-k]'s premise), `*` is every business, a list names
// businesses; and every malformed value stops the boot without repeating it.
func TestStaffPasswordTenants_Parse(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	for _, tc := range []struct {
		name    string
		v       string
		enabled bool
		all     bool
		ids     []uuid.UUID
	}{
		{"unset", "", false, false, nil},
		{"blanks", "   ", false, false, nil},
		{"every business", "*", true, true, nil},
		{"every business, padded", " * ", true, true, nil},
		{"one", a.String(), true, false, []uuid.UUID{a}},
		{"two, padded", " " + a.String() + " , " + b.String() + " ", true, false, []uuid.UUID{a, b}},
		{"upper case", strings.ToUpper(a.String()), true, false, []uuid.UUID{a}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := config.ParseStaffPasswordTenants(tc.v)
			if err != nil {
				t.Fatalf("ParseStaffPasswordTenants: %v", err)
			}
			if got.Enabled() != tc.enabled || got.All() != tc.all || len(got.IDs()) != len(tc.ids) {
				t.Fatalf("enabled %v all %v ids %v, want %v %v %v", got.Enabled(), got.All(), got.IDs(), tc.enabled, tc.all, tc.ids)
			}
			for i, id := range tc.ids {
				if got.IDs()[i] != id || !got.Contains(id) {
					t.Fatalf("entry %d: %v, want %v (and contained)", i, got.IDs()[i], id)
				}
			}
			if other := uuid.New(); got.Contains(other) != tc.all {
				t.Fatalf("an unlisted business is contained: %v, want %v", got.Contains(other), tc.all)
			}
		})
	}
	for _, tc := range []struct{ name, v, entry string }{
		{"not a uuid", "canary-tenant", "entry 1"},
		{"the nil uuid", uuid.Nil.String(), "entry 1"},
		{"an empty entry", a.String() + ",", "entry 2"},
		{"a duplicate", a.String() + "," + a.String(), "entry 2"},
		{"star beside an id", "*," + a.String(), "entry 1"},
		{"braces", "{" + a.String() + "}", "entry 1"},
		{"no hyphens", strings.ReplaceAll(a.String(), "-", ""), "entry 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.ParseStaffPasswordTenants(tc.v)
			if err == nil {
				t.Fatalf("ParseStaffPasswordTenants(%q) accepted it", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, config.EnvStaffPasswordTenants) || !strings.Contains(msg, tc.entry) {
				t.Fatalf("the error does not name the variable and %s: %q", tc.entry, msg)
			}
			if strings.Contains(msg, "canary") || strings.Contains(msg, a.String()) {
				t.Fatalf("the error repeats the value: %q", msg)
			}
		})
	}
	if (config.StaffPasswordTenants{}).Enabled() {
		t.Fatal("the zero value is enabled; the shipped state must be none")
	}
}
