package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/handler"
)

// TestPackaging_TheStaffPasswordListShipsEmpty (M16-51, ADR 0051 §2.8): the ConfigMap carries
// TAPPA_STAFF_PASSWORD_TENANTS and ships it EMPTY -- the sign-in off everywhere; filling it is a config
// PR of its own, the user's decision -- the value parses, and no env entry of the serving container
// overrides it.
func TestPackaging_TheStaffPasswordListShipsEmpty(t *testing.T) {
	cfgSrc, err := os.ReadFile(filepath.Join(repoRoot, "deploy", "k8s", "05-config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	appSrc, err := os.ReadFile(filepath.Join(repoRoot, "deploy", "k8s", "20-app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cm := configMapValues(t, string(cfgSrc))
	got, ok := cm[config.EnvStaffPasswordTenants]
	if !ok {
		t.Fatalf("%s is not a ConfigMap key", config.EnvStaffPasswordTenants)
	}
	if got != "" {
		t.Errorf("the ConfigMap ships %s non-empty; it ships empty until a config PR the user decides", config.EnvStaffPasswordTenants)
	}
	if v, err := config.ParseStaffPasswordTenants(got); err != nil || v.Enabled() {
		t.Errorf("the shipped value does not parse to none: %v %v", v.Enabled(), err)
	}
	if _, overridden := containerEnvEntries(t, string(appSrc), servingContainer)[config.EnvStaffPasswordTenants]; overridden {
		t.Errorf("%s is an env entry of the serving container: it would override the ConfigMap's value", config.EnvStaffPasswordTenants)
	}
}

// TestStaffPasswords_H51k_AnEmptyListIsAnUnknownPath is [H51-k]: with TAPPA_STAFF_PASSWORD_TENANTS empty
// the composed router (the one run() serves) answers POST /app/v1/password/request with the app
// surface's not_found, and GET and POST /staff/password with a plain 404 -- the routes do not exist; with a
// list, the request is accepted (202) and the page is served. The POST (the password's setting) is held
// off-only: with a list its answer is the form's, not this test's (Q13-S2, the coordinator's condition).
func TestStaffPasswords_H51k_AnEmptyListIsAnUnknownPath(t *testing.T) {
	for _, on := range []bool{false, true} {
		cfg := walkConfig(t, on)
		f := buildAppFeatures(t, cfg, on)
		if f.app.ServesStaffPasswords() != on || (f.staffPassword != nil) != on {
			t.Fatalf("on=%v: the surface is served %v / page %v", on, f.app.ServesStaffPasswords(), f.staffPassword != nil)
		}
		h := f.router(cfg)
		req := httptest.NewRequest(http.MethodPost, "http://"+customerHost+handler.AppPasswordRequestPath, strings.NewReader(`{"email":"maria@example.test"}`))
		req.RemoteAddr = "198.51.100.40:40000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		page := httptest.NewRecorder()
		h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "http://"+customerHost+adminauth.StaffPasswordPath, nil))
		set := httptest.NewRecorder()
		setReq := httptest.NewRequest(http.MethodPost, "http://"+customerHost+adminauth.StaffPasswordPath, strings.NewReader("token=x"))
		setReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		h.ServeHTTP(set, setReq)
		if !on {
			if set.Code != http.StatusNotFound || set.Body.String() != "404 page not found\n" {
				t.Errorf("list empty: POST %s answered %d, want the plain 404", adminauth.StaffPasswordPath, set.Code)
			}
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
				t.Errorf("list empty: the request answered %d %q, want 404 not_found", rec.Code, rec.Body.String())
			}
			if page.Code != http.StatusNotFound || page.Body.String() != "404 page not found\n" {
				t.Errorf("list empty: the page answered %d, want the plain 404", page.Code)
			}
			continue
		}
		if rec.Code != http.StatusAccepted {
			t.Errorf("list set: the request answered %d, want 202", rec.Code)
		}
		if page.Code != http.StatusOK || page.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("list set: the page answered %d (Referrer-Policy %q)", page.Code, page.Header().Get("Referrer-Policy"))
		}
	}
}
