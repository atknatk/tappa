package main

import (
	"context"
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
// surface's not_found and GET /staff/password with a plain 404 -- the routes do not exist; with a list,
// the request is accepted (202) and the page is served.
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
		if !on {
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

// TestStaffSignin_AnEmptyListIsAnUnknownPath (M16-52, ADR 0051 §2.4.1: "env boşken 404"): with
// TAPPA_STAFF_PASSWORD_TENANTS empty the composed router answers POST /app/v1/signin with the app
// surface's not_found -- the route does not exist; with a list it is the sign-in (an address that cannot
// be one is the ONE failure, 401 signin_failed, after the K comparisons).
func TestStaffSignin_AnEmptyListIsAnUnknownPath(t *testing.T) {
	for _, on := range []bool{false, true} {
		cfg := walkConfig(t, on)
		h := buildAppFeatures(t, cfg, on).router(cfg)
		req := httptest.NewRequest(http.MethodPost, "http://"+customerHost+handler.AppSigninPath, strings.NewReader(`{"email":"","password":""}`))
		req.RemoteAddr = "198.51.100.41:40000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		switch {
		case !on && (rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`)):
			t.Errorf("list empty: the sign-in answered %d %q, want 404 not_found", rec.Code, rec.Body.String())
		case on && (rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"signin_failed"`)):
			t.Errorf("list set: the sign-in answered %d %q, want 401 signin_failed", rec.Code, rec.Body.String())
		}
	}
}

// orderProbe is a drainer that records when it ran.
type orderProbe struct {
	name string
	log  *[]string
}

func (p orderProbe) Drain(context.Context) error { *p.log = append(*p.log, p.name); return nil }

// TestShutdown_TheSetupSummariesDrainBeforeTheOwnersQueue pins the M16-52 review's shutdown finding: the
// open hourly summaries (passwordSetups) are handed to the owners' queue, so they must drain BEFORE that
// queue closes its intake -- run() puts the pair in an inOrder inside the parallel drainers, and inOrder
// runs its members one after the other. MUTANT: the two as plain parallel members of drainers -- red.
func TestShutdown_TheSetupSummariesDrainBeforeTheOwnersQueue(t *testing.T) {
	var ran []string
	if err := (inOrder{orderProbe{"setups", &ran}, orderProbe{"owners", &ran}}).Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ran, ",") != "setups,owners" {
		t.Fatalf("inOrder ran %v", ran)
	}
	src, err := os.ReadFile(filepath.Join(repoRoot, "cmd", "tappa", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	line := ""
	for _, l := range strings.Split(string(src), "\n") {
		if strings.Contains(l, "shutdown(srv, httpShutdownGrace, drainers{") {
			line = l
		}
	}
	if !strings.Contains(line, "inOrder{passwordSetups, ownerNotices}") || strings.Count(line, "ownerNotices") != 1 {
		t.Fatalf("run()'s shutdown does not drain passwordSetups before ownerNotices in one inOrder: %q", strings.TrimSpace(line))
	}
}
