package adminauth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestStaffPasswordRejects_HeaderMatchesTheBody holds the reject list's header to its body (M16-51, ADR
// 0051 §2.2, the card's "kaynak, lisans, boyut ve SHA-256 dosya başında"): the source and licence lines
// are present, the entry count and the SHA-256 are the body's, every entry is lower case, unique and on a
// line of its own, and the list is inside §2.2's bound for a hand-written list (at most 300).
func TestStaffPasswordRejects_HeaderMatchesTheBody(t *testing.T) {
	var header []string
	var body strings.Builder
	entries := 0
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(staffPasswordRejectFile, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			if entries > 0 {
				t.Fatalf("a header line after the first entry: %q", line)
			}
			header = append(header, line)
			continue
		}
		if line == "" || line != strings.ToLower(strings.TrimSpace(line)) {
			t.Fatalf("entry %d is empty, padded or not lower case", entries+1)
		}
		if seen[line] {
			t.Fatalf("entry %d repeats an earlier one", entries+1)
		}
		seen[line] = true
		entries++
		body.WriteString(line + "\n")
	}
	field := func(name string) string {
		t.Helper()
		for _, h := range header {
			if v, ok := strings.CutPrefix(h, "# "+name+": "); ok {
				return strings.TrimSpace(v)
			}
		}
		t.Fatalf("the header has no %q line", name)
		return ""
	}
	if field("source") == "" || field("licence") == "" {
		t.Fatal("the header names no source or no licence")
	}
	if n, err := strconv.Atoi(field("entries")); err != nil || n != entries {
		t.Fatalf("the header says %q entries; the body holds %d", field("entries"), entries)
	}
	if size, _, _ := strings.Cut(field("bytes"), " "); size != strconv.Itoa(body.Len()) {
		t.Fatalf("the header says %s bytes; the body is %d", size, body.Len())
	}
	sum := sha256.Sum256([]byte(body.String()))
	if got := field("sha256"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("the header's sha256 is %s; the body's is %x", got, sum)
	}
	if entries == 0 || entries > 300 {
		t.Fatalf("%d entries; a hand-written list is 1..300 (ADR 0051 §2.2)", entries)
	}
	if len(staffPasswordRejects) != entries {
		t.Fatalf("the parsed list holds %d entries, the file %d", len(staffPasswordRejects), entries)
	}
}

// TestCheckStaffPassword_H51h is [H51-h]: a short password, a 73-byte one and a listed one are refused,
// each with its own sentinel, before anything is hashed; a password at the floor and one at 72 bytes
// pass. The list is matched case-insensitively and around spaces, and the two shapes the list cannot
// enumerate (one character repeated, a run of digits) are refused too.
func TestCheckStaffPassword_H51h(t *testing.T) {
	for _, tc := range []struct {
		name, pw string
		want     error
	}{
		{"empty", "", ErrStaffPasswordShort},
		{"seven characters", "Kq7!xZp", ErrStaffPasswordShort},
		{"seven runes in more bytes", "ħġżċħġż", ErrStaffPasswordShort},
		{"73 bytes", strings.Repeat("ab", 36) + "c", ErrStaffPasswordLong},
		{"listed", "password1", ErrStaffPasswordCommon},
		{"listed, other case", "PassWord123", ErrStaffPasswordCommon},
		{"listed, padded", " iloveyou ", ErrStaffPasswordCommon},
		{"listed product name", "Taptime123", ErrStaffPasswordCommon},
		{"one character repeated", "zzzzzzzzzz", ErrStaffPasswordCommon},
		{"a digit run up", "23456789", ErrStaffPasswordCommon},
		{"a digit run down", "98765432", ErrStaffPasswordCommon},
		{"eight characters", "Kq7!xZp2", nil},
		{"72 bytes", strings.Repeat("ab", 36), nil},
		{"a passphrase", "copper kettle on the third shelf", nil},
		{"digits that are not a run", "20481937", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckStaffPassword(tc.pw); !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("CheckStaffPassword = %v, want %v", err, tc.want)
			}
		})
	}
	// The sentinels quote no value.
	for _, err := range []error{ErrStaffPasswordShort, ErrStaffPasswordLong, ErrStaffPasswordCommon} {
		if strings.Contains(err.Error(), "password1") {
			t.Fatalf("%v quotes a value", err)
		}
	}
}

// TestStaffPasswordToken_NamesItsBusinessAndCannotPrintItself: a minted token is 64 base64url
// characters that open to the business it was minted for and a 64-hex HMAC under the flow's key; a
// changed character, a foreign key, a wrong length, a nil business and junk all refuse with the one
// error; every printing path shows the placeholder.
func TestStaffPasswordToken_NamesItsBusinessAndCannotPrintItself(t *testing.T) {
	key, err := deriveStaffLinkKey(testKey())
	if err != nil {
		t.Fatal(err)
	}
	tenant := uuid.New()
	tok, err := newStaffPasswordToken(tenant)
	if err != nil {
		t.Fatal(err)
	}
	raw := tok.reveal()
	if len(raw) != staffTokenLen {
		t.Fatalf("a token of %d characters, want %d", len(raw), staffTokenLen)
	}
	got, hash, err := tok.open(key)
	if err != nil || got != tenant || len(hash) != 64 {
		t.Fatalf("open: %v %v %d", got, err, len(hash))
	}
	again, err := newStaffPasswordToken(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, h2, _ := again.open(key); h2 == hash {
		t.Fatal("two tokens of one business share a digest")
	}
	other, err := deriveKey(testKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, h3, err := tok.open(other); err != nil || h3 == hash {
		t.Fatalf("another key gives the same digest (%v)", err)
	}
	flip := []byte(raw)
	flip[40] ^= 1
	if _, h4, err := ParseStaffPasswordToken(string(flip)).open(key); err == nil && h4 == hash {
		t.Fatal("a changed character gives the same digest")
	}
	nilTenant, err := newStaffPasswordToken(uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{
		"empty": "", "short": raw[:63], "long": raw + "A", "not base64url": strings.Repeat("!", 64),
		"nil business": nilTenant.reveal(),
	} {
		if _, _, err := ParseStaffPasswordToken(v).open(key); !errors.Is(err, ErrStaffLinkUnusable) {
			t.Errorf("%s: %v, want ErrStaffLinkUnusable", name, err)
		}
	}
	type holder struct{ T StaffPasswordToken }
	held := holder{tok}
	for _, text := range []string{
		fmt.Sprint(tok), fmt.Sprintf("%v %+v %#v %s %q %x", tok, tok, tok, tok, tok, tok),
		fmt.Sprintf("%+v", held), tok.LogValue().String(),
	} {
		if strings.Contains(text, raw) {
			t.Fatalf("a printing path shows the token: %q", text)
		}
	}
	if b, _ := tok.MarshalText(); strings.Contains(string(b), raw) {
		t.Fatal("MarshalText shows the token")
	}
	_ = slog.Any("t", tok)
	g := StaffLinkGrant{Token: tok}
	if link := g.Link("https://taptime.example/"); link != "https://taptime.example"+StaffPasswordPath+"?"+StaffPasswordParam+"="+raw {
		t.Fatalf("Link = %q", link)
	}
}

// TestStaffLinkKey_IsItsOwn: the link key is derived from the session key with the card's label, and it
// is not any other derived key of this package (a token of one flow cannot be replayed in another).
func TestStaffLinkKey_IsItsOwn(t *testing.T) {
	if staffLinkKeyLabel != "tappa/staff-password-link/v1/key-derivation" {
		t.Fatalf("the label is %q, not the card's", staffLinkKeyLabel)
	}
	staff, err := deriveStaffLinkKey(testKey())
	if err != nil {
		t.Fatal(err)
	}
	for name, derive := range map[string]func([]byte) ([]byte, error){
		"session": deriveKey, "reset": deriveResetKey, "proof": deriveProofKey, "verify": deriveVerifyKey, "link": deriveLinkKey,
		"change": deriveChangeKey, "undo": deriveUndoKey, "invite": deriveInviteKey,
	} {
		k, err := derive(testKey())
		if err != nil {
			t.Fatal(err)
		}
		if string(k) == string(staff) {
			t.Errorf("the staff link key equals the %s key", name)
		}
	}
	if _, err := deriveStaffLinkKey([]byte("short")); err == nil {
		t.Fatal("a short session key derived a link key")
	}
}
