package main

// businesserasure_test.go -- Q13-S5: the operator surface's erasure notice is the in-process queue only with
// TAPPA_BUSINESS_ERASURE on; off (the shipped value) it is a NIL interface -- the surface's no-op default -- and never
// a typed nil that would read as "wired".

import (
	"log/slog"
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

func TestErasureNoticeFor_IsTheQueueOnlyWhenSwitchedOn(t *testing.T) {
	q := tenant.NewErasureQueue(slog.New(slog.DiscardHandler))
	if n := erasureNoticeFor(false, q); n != nil {
		t.Errorf("off: the notice is %T, want a nil interface", n)
	}
	if n := erasureNoticeFor(true, nil); n != nil {
		t.Errorf("on without a queue: the notice is %T, want a nil interface", n)
	}
	if n := erasureNoticeFor(true, q); n == nil {
		t.Error("on: the notice is nil, want the queue")
	}
}
