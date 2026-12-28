package config_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/config"
)

// TestAnnounceParity_TheCountIsOnTheStartUpLineAndTheIdsAreNot (FD-1, M17-37): one INFO line in both states carrying
// the variable and the count; the listed ids appear nowhere on it, in any case.
func TestAnnounceParity_TheCountIsOnTheStartUpLineAndTheIdsAreNot(t *testing.T) {
	a, b := "1b4e28ba-2fa1-41d2-883f-0016d3cca427", "6fa459ea-ee8a-4ca4-894e-db77e160355e"
	for _, tc := range []struct {
		name string
		raw  string
		want float64
		says string
	}{
		{"off", "", 0, "OFF"},
		{"on for two", a + "," + b, 2, "ON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := config.ParseParityTenants(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			config.AnnounceParity(slog.New(slog.NewJSONHandler(&buf, nil)), s)
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 {
				t.Fatalf("%d lines, want exactly one: %q", len(lines), buf.String())
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
				t.Fatalf("not JSON: %v", err)
			}
			if rec["level"] != "INFO" || rec["variable"] != config.EnvParityTenants || rec["parity_tenants"] != tc.want ||
				!strings.Contains(rec["msg"].(string), tc.says) {
				t.Fatalf("line = %v, want INFO, variable %s, parity_tenants %v, msg saying %s",
					rec, config.EnvParityTenants, tc.want, tc.says)
			}
			low := strings.ToLower(lines[0])
			for _, id := range []string{a, b, strings.ReplaceAll(a, "-", ""), strings.ReplaceAll(b, "-", "")} {
				if strings.Contains(low, id) {
					t.Fatalf("the line carries a listed id: %s", lines[0])
				}
			}
		})
	}
}
