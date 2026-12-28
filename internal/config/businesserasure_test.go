package config_test

// businesserasure_test.go -- Q13-S5: TAPPA_BUSINESS_ERASURE is a closed set -- empty (the shipped value) is off, "on"
// is on, anything else stops the boot with a message that does not repeat the value.

import (
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/config"
)

func TestBusinessErasureFlag_IsEmptyOrOn(t *testing.T) {
	for _, c := range []struct {
		in      string
		on, bad bool
	}{
		{"", false, false},
		{config.BusinessErasureOn, true, false},
		{"ON", false, true}, {"true", false, true}, {"1", false, true}, {" on", false, true}, {"off", false, true}, {"q13s5-not-a-value", false, true},
	} {
		on, err := config.BusinessErasureFlag(c.in)
		if on != c.on || (err != nil) != c.bad {
			t.Errorf("BusinessErasureFlag(%q) = %v, %v; want %v, error %v", c.in, on, err, c.on, c.bad)
		}
		if err != nil && strings.HasPrefix(c.in, "q13s5-") && strings.Contains(err.Error(), c.in) {
			t.Errorf("the refusal of %q repeats the value: %v", c.in, err)
		}
		if err != nil && !strings.Contains(err.Error(), config.EnvBusinessErasure) {
			t.Errorf("the refusal does not name the variable: %v", err)
		}
	}
}
