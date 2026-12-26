package config

import (
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

// EnvRetentionDays is Q13's switch (step S1): the number of days after a person's termination_date before their
// personal data may be anonymised. It has NO DEFAULT and unset is OFF: no erasure and no anonymisation runs while it is
// empty. Nothing reads it yet -- the steps that would act on it (Q13 S6/S7) come later, each behind the user's dated word
// and Q13's legal answer (docs/plan/open-questions.md Q13). A figure out of a Go constant would be this repository
// inventing a legal claim on a customer's behalf (the user's decision of 2026-07-31), so the period is only ever the
// operator's value.
//
// It is not TAPPA_RETENTION_YEARS: that key is required, read by nothing and carries a placeholder (config.go's field
// comment). This one is the switch.
//
// Not a secret, so not in namedKeys(). It lives in this file, not config.go, on purpose: production does not receive it
// (deploy/k8s/05-config.yaml names it only in a comment), and the packaging test that requires every variable config.go
// spells to be injected must not force a value into the manifest -- the parity switch's precedent (parity.go).
const EnvRetentionDays = "TAPPA_RETENTION_DAYS"

// RetentionDaysMax is the longest period the key takes: a hundred years. It is a sanity ceiling, not a legal range. It
// is M16-63's ceiling: internal/domain/retention's dry-run count takes its maxAfterDays from this constant, so the
// switch and the count cannot disagree about what a period may be. (The constant lives here rather than there because
// internal/db imports this package and retention imports internal/db: config cannot import retention.)
const RetentionDaysMax = 36500

// Retention is the retention period's switch (TAPPA_RETENTION_DAYS). The zero value is OFF. The day count is not a
// field a caller can read on its own: Days hands it out only beside Set's answer, so a zero is never read as a period.
type Retention struct {
	days int
	set  bool
}

// Set reports whether the period is configured. False is off: nothing may be erased or anonymised by it.
func (r Retention) Set() bool { return r.set }

// Days is the period in days and true when the key is set; 0 and false when it is off.
func (r Retention) Days() (int, bool) { return r.days, r.set }

// errRetentionDays is the one refusal, whatever the value: its text cannot depend on the value, so it cannot carry it
// (backlog T206; the shape of valueNotRepeated's other refusals).
var errRetentionDays = errors.New(EnvRetentionDays + ": must be a whole number of days within [1, " + strconv.Itoa(RetentionDaysMax) + "] in ASCII " +
	"digits -- no sign, no leading zero, no unit, no surrounding blanks; leave it empty to keep it off" + valueNotRepeated)

// ParseRetentionDays reads TAPPA_RETENTION_DAYS. Empty or blanks only is OFF and not an error. Otherwise the value is
// ASCII digits only, with no sign, no leading zero and no unit, within [1, RetentionDaysMax]; anything else is a
// start-up failure.
//
// SURROUNDING BLANKS ARE REFUSED, NOT TRIMMED. A value with content has exactly one spelling, as TAPPA_ADDR's has
// (" :8080" is refused): this is a legal period, and a paste that carried a blank may have carried more than the
// number. Blanks alone are the one exception, and they mean off -- the parity switch's rule for an empty value
// (ParseParityTenants), kept so that an empty `KEY=  ` line in an env file reads as "not set" rather than stopping the
// boot.
func ParseRetentionDays(raw string) (Retention, error) {
	if strings.TrimSpace(raw) == "" {
		return Retention{}, nil
	}
	// Five digits at most: 36500 has five, so a longer value is out of range and the loop below cannot overflow.
	if len(raw) > 5 || raw[0] == '0' {
		return Retention{}, errRetentionDays
	}
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		// Byte by byte: a non-ASCII digit (U+0660 and the like) is a multi-byte sequence and none of its bytes is in
		// '0'..'9'.
		if c < '0' || c > '9' {
			return Retention{}, errRetentionDays
		}
		n = n*10 + int(c-'0')
	}
	if n < 1 || n > RetentionDaysMax {
		return Retention{}, errRetentionDays
	}
	return Retention{days: n, set: true}, nil
}

func retentionFromEnv() (Retention, error) { return ParseRetentionDays(os.Getenv(EnvRetentionDays)) }

// AnnounceRetention writes the switch's state at start-up, a line in both states (AnnounceBusinessDay's rule: "off" is
// read, not inferred from silence). The number is never on the line: the state is the check that a pod read the key,
// and the period itself is the operator's to read in the manifest, not in a log that outlives it.
func AnnounceRetention(log *slog.Logger, r Retention) {
	if !r.Set() {
		log.Info("retention period is OFF: nothing is erased or anonymised by it", "variable", EnvRetentionDays,
			"retention", "off")
		return
	}
	log.Info("retention period is SET; its value is not logged", "variable", EnvRetentionDays, "retention", "set")
}
