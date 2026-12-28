package config

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// EnvRetentionDays is Q13's switch (step S1): the number of days after a person's termination_date before their
// personal data may be anonymised. It has NO DEFAULT and unset is OFF: no erasure and no anonymisation runs while it is
// empty. Q13 S6 (the card's step) and S7 (the retention action and its job) act on it, and production leaves it unset
// until the user's dated word and Q13's legal answer (docs/plan/open-questions.md Q13). A figure out of a Go constant
// would be this repository inventing a legal claim on a customer's behalf (the user's decision of 2026-07-31), so the
// period is only ever the operator's value.
//
// It is not TAPPA_RETENTION_YEARS: that key is neither required nor read since Q13 S7 (production's manifest keeps it one
// more release for the rollback target). This one is the switch.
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

// EnvRetentionAutoTenants is Q13 S7's automatic job's opt-in (U6 (b)): the businesses whose archived people past the
// period are anonymised by a daily job, without an owner's press. EMPTY IS OFF, and the job runs only while BOTH this
// list and TAPPA_RETENTION_DAYS are set (RetentionJob). There is no "every business" spelling: each business is named
// on purpose. Filling it in production is a separate USER word; production does not receive it (it lives in this file,
// not config.go, for retention.go's packaging reason above).
const EnvRetentionAutoTenants = "TAPPA_RETENTION_AUTO_TENANTS"

// RetentionAuto is the job's opt-in list. The zero value is OFF. The ids are not secret but are never logged: the
// start-up line says only "on" or "off" (AnnounceRetentionJob).
type RetentionAuto struct {
	on map[uuid.UUID]struct{}
}

// Enabled reports whether any business is named.
func (a RetentionAuto) Enabled() bool { return len(a.on) > 0 }

// IDs is the named businesses in uuid byte order (a fresh slice), so every replica walks them in one order.
func (a RetentionAuto) IDs() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(a.on))
	for id := range a.on {
		out = append(out, id)
	}
	slices.SortFunc(out, func(x, y uuid.UUID) int { return bytes.Compare(x[:], y[:]) })
	return out
}

// ParseRetentionAutoTenants parses TAPPA_RETENTION_AUTO_TENANTS as ParseStaffPasswordTenants parses its list: empty
// (or blanks) is off; otherwise a comma-separated list of tenant UUIDs in their canonical lower-case spelling, each
// trimmed. An empty entry, a duplicate, the nil UUID or a non-canonical spelling is refused, and so is `*`: this list
// starts a destructive job, so every business is named. Entries are named by position, never by value.
func ParseRetentionAutoTenants(raw string) (RetentionAuto, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RetentionAuto{}, nil
	}
	set := map[uuid.UUID]struct{}{}
	for i, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "*" {
			return RetentionAuto{}, fmt.Errorf("%s: entry %d is * -- this list names each business; there is no "+
				"spelling for every business%s", EnvRetentionAutoTenants, i+1, valueNotRepeated)
		}
		id, err := uuid.Parse(part)
		if err != nil || id == uuid.Nil || len(part) != 36 || id.String() != part {
			return RetentionAuto{}, fmt.Errorf("%s: entry %d is not a tenant UUID -- the list is lower-case tenant UUIDs "+
				"joined by commas, or empty for none%s", EnvRetentionAutoTenants, i+1, valueNotRepeated)
		}
		if _, dup := set[id]; dup {
			return RetentionAuto{}, fmt.Errorf("%s: entry %d repeats an earlier entry%s", EnvRetentionAutoTenants, i+1, valueNotRepeated)
		}
		set[id] = struct{}{}
	}
	return RetentionAuto{on: set}, nil
}

func retentionAutoFromEnv() (RetentionAuto, error) {
	return ParseRetentionAutoTenants(os.Getenv(EnvRetentionAutoTenants))
}

// RetentionJob is the automatic job's gate: the period and the businesses, and true only when BOTH keys are set. Either
// one empty is off, and the job does not start.
func RetentionJob(r Retention, a RetentionAuto) (days int, tenants []uuid.UUID, on bool) {
	d, set := r.Days()
	if !set || d < 1 || !a.Enabled() {
		return 0, nil, false
	}
	return d, a.IDs(), true
}

// AnnounceRetentionJob writes the job's state at start-up, a line in both states (AnnounceRetention's rule). Only "on"
// or "off": no business id, no count of them and no period is on the line.
func AnnounceRetentionJob(log *slog.Logger, r Retention, a RetentionAuto) {
	if _, _, on := RetentionJob(r, a); !on {
		log.Info("retention job is OFF: no archived person is anonymised without an owner's press",
			"variable", EnvRetentionAutoTenants, "retention_job", "off")
		return
	}
	log.Info("retention job is ON for the listed businesses; the list is not logged",
		"variable", EnvRetentionAutoTenants, "retention_job", "on")
}
