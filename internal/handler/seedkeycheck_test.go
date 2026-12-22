package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/test/fixtures"
)

// THE SEED'S SECOND STEP, ASKED BEFORE THE FIRST TAP (M17-37 item 5).
//
// `make seed` is two steps (scripts/seed.sh): psql loads seed.sql, whose
// tags.aes_key_ref is a 44-byte ASCII placeholder, and then seedkeys rewrites every
// one of them as a real envelope under TAPPA_TAG_KEK. A database that got only the
// first step -- loaded with a bare `psql < seed.sql`, as a throwaway database is --
// passes every check newSeedFlow made before this one: the KF rows are there, and
// the placeholder is exactly the 44 bytes migration 00021 demands. MEASURED on such
// a database (2026-12-22): TestSeedDB_ADayAtKFStJulians failed with "Grace Attard:
// the activating tap answered 500" and nothing else -- no Postgres error, nothing
// in the test's own output naming the cause -- while running seedkeys turned the
// same test green. The 500 is sun.Unwrap's GCM refusal on the tap path.
//
// So newSeedFlow now opens every seeded plaque's envelope the way the tap path
// will, and fails with a sentence naming the missing step before any test spends
// a tap on it. It reads through resolve_tag_by_uid -- the product's own door, the
// role every seed test already runs as -- so it asks for no privilege the harness
// did not have.

// errSeedKeyPlaceholder: the column still holds seed.sql's placeholder bytes;
// seedkeys has never run against this database.
var errSeedKeyPlaceholder = errors.New("seed: plaque key is seed.sql's placeholder")

// errSeedKeyUnopened: the envelope does not open under the configured KEK with the
// plaque's own UID -- wrapped under another KEK, moved from another row, or bytes
// that are no envelope at all.
var errSeedKeyUnopened = errors.New("seed: plaque key does not open under TAPPA_TAG_KEK")

// errSeedKeyNotTheFixture: the envelope opens, but not to fixtures.SeedTagKey --
// this database was seeded from something other than this tree's seedkeys.
var errSeedKeyNotTheFixture = errors.New("seed: plaque key is not the documented fixture key")

// seedEnvelopeRefusal says whether one seeded plaque's stored envelope is what
// seedkeys writes: it opens under kek with the UID as AAD, to SeedTagKey(uid).
// The error names a class and the UID; it never carries a byte of the envelope,
// the key or the KEK (§4.7).
func seedEnvelopeRefusal(kek []byte, uid string, ref []byte) error {
	uidBytes, err := fixtures.SeedTagUIDBytes(uid)
	if err != nil {
		return fmt.Errorf("seed: plaque %s: %w", uid, err)
	}
	if bytes.Equal(ref, []byte(fixtures.SeedPlaceholderKeyLabel+uid)) {
		return fmt.Errorf("plaque %s: %w", uid, errSeedKeyPlaceholder)
	}
	key, err := sun.Unwrap(kek, uidBytes, ref)
	if err != nil {
		// sun.Unwrap's errors carry lengths and crypto/cipher's fixed sentence only.
		return fmt.Errorf("plaque %s: %w (%v)", uid, errSeedKeyUnopened, err)
	}
	defer sun.Zero(key)
	if !bytes.Equal(key, fixtures.SeedTagKey(uid)) {
		return fmt.Errorf("plaque %s: %w", uid, errSeedKeyNotTheFixture)
	}
	return nil
}

// requireSeedKeysWrapped fails the test, with the step to run, when any seeded
// plaque's envelope is not what seedkeys writes under kek.
func requireSeedKeysWrapped(t *testing.T, data *db.DB, kek []byte) {
	t.Helper()
	for _, tag := range fixtures.SeedTags {
		resolved, err := data.GetTagByUID(context.Background(), tag.UID)
		if err != nil {
			t.Fatalf("resolve seeded plaque %s: %v", tag.UID, err)
		}
		if err := seedEnvelopeRefusal(kek, tag.UID, resolved.AESKeyRef); err != nil {
			t.Fatalf("%v. Every NFC tap on it would answer 500. `make seed` has two steps and "+
				"this database has not had the second: run `make seed` again, or wrap the keys "+
				"alone with `go run ./test/fixtures/seedkeys | psql` as the owner role, under the "+
				"same TAPPA_TAG_KEK this test reads (scripts/seed.sh step 2)", err)
		}
	}
}

// TestSeedEnvelopeRefusal_NamesEveryWayASeededKeyIsNotWrapped holds the pre-check
// without a database. The good envelope is the positive control: a check that
// refused it would fail every seed test on a correctly seeded database, which is
// as useless as the 500 it replaces.
func TestSeedEnvelopeRefusal_NamesEveryWayASeededKeyIsNotWrapped(t *testing.T) {
	kek := bytes.Repeat([]byte{0x11}, 32)
	otherKEK := bytes.Repeat([]byte{0x22}, 32)
	uid := fixtures.TagKFStJulians
	uidBytes, err := fixtures.SeedTagUIDBytes(uid)
	if err != nil {
		t.Fatal(err)
	}
	otherUIDBytes, err := fixtures.SeedTagUIDBytes(fixtures.TagKFMellieha)
	if err != nil {
		t.Fatal(err)
	}
	wrap := func(t *testing.T, k, u, key []byte) []byte {
		t.Helper()
		ref, err := sun.Wrap(k, u, key)
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}

	tests := []struct {
		name string
		ref  []byte
		want error
	}{
		{"what seedkeys writes", wrap(t, kek, uidBytes, fixtures.SeedTagKey(uid)), nil},
		{"seed.sql's placeholder", []byte(fixtures.SeedPlaceholderKeyLabel + uid), errSeedKeyPlaceholder},
		{"wrapped under another KEK", wrap(t, otherKEK, uidBytes, fixtures.SeedTagKey(uid)), errSeedKeyUnopened},
		{"another plaque's envelope", wrap(t, kek, otherUIDBytes, fixtures.SeedTagKey(fixtures.TagKFMellieha)), errSeedKeyUnopened},
		{"44 bytes of something else", bytes.Repeat([]byte{0xDE, 0xAD}, 22), errSeedKeyUnopened},
		{"empty", nil, errSeedKeyUnopened},
		{"opens to a key that is not the fixture's", wrap(t, kek, uidBytes, bytes.Repeat([]byte{0x33}, 16)), errSeedKeyNotTheFixture},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := seedEnvelopeRefusal(kek, uid, tt.ref)
			if tt.want == nil {
				if got != nil {
					t.Fatalf("refused the envelope seedkeys writes: %v", got)
				}
				return
			}
			if !errors.Is(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			// The sentence names the plaque, so the reader knows which row.
			if !bytes.Contains([]byte(got.Error()), []byte(uid)) {
				t.Fatalf("the refusal %q does not name plaque %s", got, uid)
			}
		})
	}
}
