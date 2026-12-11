package workweek

import (
	"bytes"
	"time"
)

// Effective is what Resolve reads from an effective-dated record: when it is in force, and the two tie-breaks.
type Effective struct {
	// From is the first day the record is in force.
	From Date
	// Through is the last day it is in force; zero for open-ended. A Through before From is a reversed
	// range, and a reversed record is ignored (HR-REF §1.5/2, §1.5/4).
	Through Date
	// CreatedAt is when the record was written; on the same From the newest wins.
	CreatedAt time.Time
	// ID is the record's uuid. A uuid.UUID is assignable to it as it is. On the same From and CreatedAt the
	// largest wins, compared byte by byte -- the order PostgreSQL gives uuid, so the tie-break agrees with
	// "ORDER BY id DESC" in a query that resolves the same rows.
	ID [16]byte
}

// Resolve is THE effective-dated resolver (HR-REF §0.1, §0.3/1, §1.2.5, §1.5/2, §1.5/4; ADR 0052 K2): of the
// records in force on day, the one that started latest; on the same start the newest CreatedAt, then the
// largest ID. A record whose From is not a valid date, or whose range is reversed, is never in force. The
// answer does not depend on the order of records. ok is false when no record is in force on day.
//
// ONE RESOLVER FOR EVERY DATED FACT: the unit assignment (M17-08; read on a week's Monday, or on a month's
// Last day), the pay type (M17-05), the business-day history (M17-28) and the annual entitlement (Faz C).
// A resolver that picked the earliest match is what produced wrong pay types in the reference (HR-REF §1.5/2).
func Resolve[T any](records []T, day Date, effective func(T) Effective) (record T, ok bool) {
	var best Effective
	for _, r := range records {
		e := effective(r)
		if !e.inForce(day) {
			continue
		}
		if !ok || e.wins(best) {
			record, best, ok = r, e, true
		}
	}
	return record, ok
}

func (e Effective) inForce(day Date) bool {
	if !e.From.Valid() || day.Before(e.From) {
		return false
	}
	if e.Through.Zero() {
		return true
	}
	// A reversed range (Through before From) covers no day, so it is never in force.
	return e.Through.Valid() && !day.After(e.Through)
}

func (e Effective) wins(o Effective) bool {
	if c := e.From.Compare(o.From); c != 0 {
		return c > 0
	}
	if !e.CreatedAt.Equal(o.CreatedAt) {
		return e.CreatedAt.After(o.CreatedAt)
	}
	return bytes.Compare(e.ID[:], o.ID[:]) > 0
}
