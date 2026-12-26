package config

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
)

// EnvParityTenants is the parity release switch's variable (FD-1, ADR 0053 §2.6; the format is Q73's proposal (b),
// which M17-32 settles): the businesses the punch pairing of ADR 0052 K1 is on for.
const EnvParityTenants = "TAPPA_PARITY_TENANTS"

// ParitySwitch is the parity release switch (FD-1): the set of businesses the switch is on for. The zero value is on
// for nobody. Its one question is On, handed by cmd/tappa to the closed list TestParityKey_OnlyTheClosedListAsks scans
// (ledger.Reader's UseParity, whose UsesParity the readers ask, and void.New; since M17-47 also the sandbox's own tap
// service, internal/sandbox's New); nothing else reads the set.
//
// 🔴 THE VALUE IS NEVER WRITTEN TO THE REPOSITORY: the repository is public and a business's id is a customer's trace
// (FD-1). It comes from a k8s Secret or the GitHub `production` environment, not from deploy/k8s/05-config.yaml. A
// business list is not a secret either, so it is not in namedKeys().
type ParitySwitch struct {
	on map[uuid.UUID]struct{}
}

// On reports whether the parity switch is on for the business (FD-1). uuid.Nil is never on.
func (s ParitySwitch) On(tenantID uuid.UUID) bool {
	if tenantID == uuid.Nil {
		return false
	}
	_, ok := s.on[tenantID]
	return ok
}

// Len is how many businesses the switch is on for -- the start-up line's count (AnnounceParity); the ids are never
// logged.
func (s ParitySwitch) Len() int { return len(s.on) }

// AnnounceParity writes the parity switch's size at start-up, a line in both states (AnnounceBusinessDay's rule: "off"
// is read, not inferred from silence). After a rollout of TAPPA_PARITY_TENANTS the count is the one check that the pod
// read the list (deploy/README.md, M17-37); the ids are never on the line -- a business's id is a customer's trace (FD-1).
func AnnounceParity(log *slog.Logger, s ParitySwitch) {
	if s.Len() == 0 {
		log.Info("parity switch is OFF: no business reads the punch pairing", "variable", EnvParityTenants,
			"parity_tenants", 0)
		return
	}
	log.Info("parity switch is ON for the listed businesses; their ids are not logged", "variable", EnvParityTenants,
		"parity_tenants", s.Len())
}

// ParseParityTenants reads TAPPA_PARITY_TENANTS: empty (or blanks) is "on for nobody" and not an error; otherwise a
// comma-separated list, each entry trimmed and then a canonical lower-case UUID (36 characters, hyphens in place).
// An empty entry, the nil UUID, another spelling (braces, "urn:uuid:", upper case) and a duplicate are refused --
// each is a paste gone wrong, and a switch that boots on a guess opens a business nobody chose (the card: a bad value
// stops the start-up). Entries are named by position, never by value.
func ParseParityTenants(raw string) (ParitySwitch, error) {
	if strings.TrimSpace(raw) == "" {
		return ParitySwitch{}, nil
	}
	set := map[uuid.UUID]struct{}{}
	for i, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		id, err := uuid.Parse(part)
		if err != nil || len(part) != 36 || part != strings.ToLower(part) || id == uuid.Nil {
			return ParitySwitch{}, fmt.Errorf("%s: entry %d is not a business id -- a lower-case UUID such as "+
				"00000000-0000-4000-8000-000000000000, entries joined by commas%s", EnvParityTenants, i+1, valueNotRepeated)
		}
		if _, dup := set[id]; dup {
			return ParitySwitch{}, fmt.Errorf("%s: entry %d repeats an earlier entry%s", EnvParityTenants, i+1, valueNotRepeated)
		}
		set[id] = struct{}{}
	}
	return ParitySwitch{on: set}, nil
}

func parityFromEnv() (ParitySwitch, error) { return ParseParityTenants(os.Getenv(EnvParityTenants)) }
