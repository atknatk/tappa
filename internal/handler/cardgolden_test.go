package handler

// cardgolden_test.go -- M17-06 round 2: the People page WITH the card's service wired (the directory's filters, its
// counter cards and the action card's "Open card"), held byte for byte for the owner. The unwired page is
// scopegolden_test.go's (testdata/m1704, unchanged by M17-06); these are the wired variant's.
//
// THE GOLDENS ARE CI'S. This tree's rule is that tests run in CI only, so a missing golden is not written here: the
// test fails and prints the page, gzipped and base64-encoded, on one line ("GOLDEN <file> <data>"); the file is made
// from that line and committed in a visible edit. From then on the page is compared byte for byte (today's date
// masked, as scopeGoldenMask does).

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/atknatk/tappa/internal/permission"
)

func TestCardGolden_ThePeoplePageWithTheCardWired(t *testing.T) {
	for _, p := range []struct {
		name, href string
		must       []string
	}{
		{"people", employeesHref, []string{"stat-card", `name="employment"`, `name="pay"`}},
		{"card", employeesHref + "?manage=" + goldenPersonA.String(), []string{"Open card"}},
	} {
		res := scopeGoldenPanelWith(t, "owner", permission.Scope{Mode: permission.ModeAll}, EmployeeCard(newFakeCard())).
			do(http.MethodGet, p.href, nil)
		if res.Code != http.StatusOK {
			t.Errorf("%s: %d, want 200", p.name, res.Code)
			continue
		}
		got := scopeGoldenMask(res.Body.Bytes())
		for _, want := range p.must {
			if !bytes.Contains(got, []byte(want)) {
				t.Errorf("%s: the wired page lacks %q", p.name, want)
			}
		}
		path := filepath.Join("testdata", "m1706", p.name+"-wired-owner.html")
		want, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			var z bytes.Buffer
			gz := gzip.NewWriter(&z)
			if _, err := gz.Write(got); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			t.Errorf("GOLDEN %s %s", path, base64.StdEncoding.EncodeToString(z.Bytes()))
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			lo := max(0, i-200)
			t.Errorf("%s: %d bytes, golden %d; first difference at byte %d:\n got: %q\nwant: %q", p.name,
				len(got), len(want), i, got[lo:min(len(got), i+200)], want[lo:min(len(want), i+200)])
		}
	}
}
