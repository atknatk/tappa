package adminauth

import (
	_ "embed" // the reject list is a file of its own, its header checked by a test
	"errors"
	"strings"
	"unicode/utf8"
)

// THE STAFF PASSWORD'S RULES (M16-51, ADR 0051 §2.2): at least MinStaffPasswordRunes characters, at most
// MaxPasswordBytes bytes (bcrypt's limit -- password.go refuses rather than truncates), and not on the
// reject list. The list compensates for what the sign-in deliberately does not have -- an account lock
// (ADR 0051 §2.4.8: "kilit yok; telafi bütçeler, ret listesi, uyarı, fiziksel bağ").
//
// THE CHECK RUNS BEFORE ANY DIGEST AND ANY DATABASE READ, so a refused password costs no bcrypt and tells
// nothing about the link it was typed for.

// MinStaffPasswordRunes is the floor: the panel's (signup.MinPasswordRunes) -- one rule for every
// password a person of this product chooses.
const MinStaffPasswordRunes = 8

//go:embed staffpassword_rejects.txt
var staffPasswordRejectFile string

// staffPasswordRejects is the list's entries, read once from the embedded file (its header skipped).
var staffPasswordRejects = parseStaffPasswordRejects(staffPasswordRejectFile)

func parseStaffPasswordRejects(file string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, line := range strings.Split(file, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out[line] = struct{}{}
	}
	return out
}

// The three refusals a chosen password can meet. Each is a sentinel that quotes no value.
var (
	ErrStaffPasswordShort  = errors.New("adminauth: the chosen secret is shorter than the floor")
	ErrStaffPasswordLong   = errors.New("adminauth: the chosen secret is longer than bcrypt takes")
	ErrStaffPasswordCommon = errors.New("adminauth: the chosen secret is on the reject list")
)

// CheckStaffPassword applies the rules above to a chosen password. nil means it may be hashed.
func CheckStaffPassword(chosen string) error {
	switch {
	case utf8.RuneCountInString(chosen) < MinStaffPasswordRunes:
		return ErrStaffPasswordShort
	case len(chosen) > MaxPasswordBytes:
		return ErrStaffPasswordLong
	case staffPasswordRejected(chosen):
		return ErrStaffPasswordCommon
	}
	return nil
}

// staffPasswordRejected reports whether a password is on the list (case-insensitively, after trimming
// the spaces around it) or one of the two shapes the list cannot enumerate: one character repeated, and a
// run of consecutive digits up or down ("23456789", "98765432").
func staffPasswordRejected(chosen string) bool {
	p := strings.ToLower(strings.TrimSpace(chosen))
	if _, ok := staffPasswordRejects[p]; ok {
		return true
	}
	return oneCharacterRepeated(p) || digitRun(p)
}

func oneCharacterRepeated(p string) bool {
	first, size := utf8.DecodeRuneInString(p)
	if size == 0 {
		return false
	}
	for _, r := range p {
		if r != first {
			return false
		}
	}
	return true
}

func digitRun(p string) bool {
	if len(p) < 2 {
		return false
	}
	step := 0
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
		if i == 0 {
			continue
		}
		d := int(p[i]) - int(p[i-1])
		if d != 1 && d != -1 {
			return false
		}
		if step == 0 {
			step = d
		} else if d != step {
			return false
		}
	}
	return true
}
