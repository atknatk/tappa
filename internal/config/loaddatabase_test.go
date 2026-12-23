package config_test

import (
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/config"
)

// TestLoadDatabase_ReadsOnlyTheEnvironmentAndTheDSN: with every server secret unset, LoadDatabase still loads -- it
// reads TAPPA_ENV and DATABASE_URL and nothing else (cmd/presencegap's Job carries one secret, M17-37) -- and it
// keeps Load's refusals for the two it reads. The control is Load on the same environment, which refuses.
func TestLoadDatabase_ReadsOnlyTheEnvironmentAndTheDSN(t *testing.T) {
	for _, k := range []string{"TAPPA_SESSION_HMAC_KEY", "TAPPA_TAG_KEK", "TAPPA_INVITE_HMAC_KEY", "TAPPA_API_KEY_HMAC_KEY",
		"TAPPA_OAUTH_HMAC_KEY", "TAPPA_WEBHOOK_KEK", "TAPPA_RETENTION_YEARS", "TAPPA_SMTP_USERNAME", "TAPPA_SMTP_PASSWORD"} {
		t.Setenv(k, "")
	}
	t.Setenv("TAPPA_RESET_DELIVERY", "email")
	t.Setenv("TAPPA_INVITE_DELIVERY", "email")
	t.Setenv("DATABASE_MIGRATE_URL", "")
	tests := []struct {
		name, env, dsn, migrate string
		refusal                 string // "" = loads
	}{
		{"prod with a DSN", "prod", "postgres://app@db/tappa", "", ""},
		{"dev with a DSN", "dev", "postgres://app@db/tappa", "", ""},
		{"no DSN", "prod", "", "", "DATABASE_URL is required"},
		{"the migration role's DSN", "prod", "postgres://owner@db/tappa", "postgres://owner@db/tappa", "must not equal DATABASE_MIGRATE_URL"},
		{"an environment outside the closed set", "production", "postgres://app@db/tappa", "", "TAPPA_ENV"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TAPPA_ENV", tc.env)
			t.Setenv("DATABASE_URL", tc.dsn)
			t.Setenv("DATABASE_MIGRATE_URL", tc.migrate)
			if tc.refusal == "" {
				untaggedOnly(t)
			}
			c, err := config.LoadDatabase()
			if tc.refusal == "" {
				if err != nil {
					t.Fatalf("LoadDatabase: %v", err)
				}
				if c.Env != tc.env || c.DatabaseURL.Reveal() != tc.dsn {
					t.Errorf("LoadDatabase = env %q, dsn set %v; want %q and the DSN", c.Env, c.DatabaseURL.Reveal() != "", tc.env)
				}
				if c.IsHardened() != (tc.env == "prod") {
					t.Errorf("IsHardened = %v for %q", c.IsHardened(), tc.env)
				}
				if _, err := config.Load(); err == nil {
					t.Error("CONTROL FAILED: Load loads on this environment too, so the case proves nothing")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.refusal) {
				t.Errorf("LoadDatabase error = %v; want it to say %q", err, tc.refusal)
			}
		})
	}
}
