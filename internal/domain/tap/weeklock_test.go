package tap

// weeklock_test.go -- M17-47's step after the verdict (Kabul 9; ADR 0054 D6): its pure parts, each beside its CONTROL.
// The read, its savepoint and the holding employer's read are the checkin DB test's (Kabul 10).

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/policy"
)

// lockedWeek is a connected business with the switch on whose tap-day week is locked on the person's home unit.
func lockedWeek() WeekLock {
	return WeekLock{Connected: true, Parity: true, Weeks: []LockWeek{{Homed: true, Locked: true}, {Homed: true}}}
}

// openWeek is the same business with both candidate weeks open: the CONTROL of every locked case.
func openWeek() WeekLock {
	return WeekLock{Connected: true, Parity: true, Weeks: []LockWeek{{Homed: true}, {Homed: true}}}
}

func qrOnSiteInput() Input {
	in := onSiteInput()
	in.Channel = ChannelQR
	in.SUN = SUNResult{}
	return in
}

func with(in Input, w WeekLock) Input {
	in.WeekLock = w
	return in
}

// TestDecide_LockedWeekFlagsAnOkTapAndKeepsTheEngineTrail: the step turns ok into flag on every tap channel, appends
// the lock's sentence and keeps everything else the engine said -- the deciding sid, its layer and version, the frozen
// policy context, the engine's notes and the trust score. CONTROL: the open week leaves the ok.
func TestDecide_LockedWeekFlagsAnOkTapAndKeepsTheEngineTrail(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		in   func() Input
	}{
		{"nfc", onSiteInput},
		{"static_qr", qrOnSiteInput},
		{"live_qr", func() Input { return withVenueIP(liveQRInput()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// One input decided twice: its fixtures' ids (uuid.New) are the same in both decisions.
			in := tc.in()
			open, locked := Decide(with(in, openWeek())), Decide(with(in, lockedWeek()))
			if open.Verdict != VerdictOK || open.MatchedSid != policy.SidIPOrGPSOK || strings.Contains(open.Note, WeekLockedNote) {
				t.Fatalf("CONTROL: the open week: %q via %q, note %q; want ok without the lock's sentence", open.Verdict, open.MatchedSid, open.Note)
			}
			if locked.Verdict != VerdictFlag {
				t.Fatalf("the locked week: %q via %q, want flag", locked.Verdict, locked.MatchedSid)
			}
			// PolicyVersionID is a pointer: each decision carries its own, so the ids are compared, not the pointers.
			if locked.MatchedSid != open.MatchedSid || locked.Layer != open.Layer || !reflect.DeepEqual(locked.PolicyVersionID, open.PolicyVersionID) ||
				locked.Trust != open.Trust || !reflect.DeepEqual(locked.PolicyContext, open.PolicyContext) {
				t.Errorf("the engine's trail changed: sid %q/%q layer %q/%q trust %d/%d", locked.MatchedSid, open.MatchedSid,
					locked.Layer, open.Layer, locked.Trust, open.Trust)
			}
			if !strings.HasPrefix(locked.Note, open.Note) || !strings.Contains(locked.Note, WeekLockedNote) {
				t.Errorf("the notes: locked %q, open %q; want the open week's notes and the lock's sentence", locked.Note, open.Note)
			}
			if locked.Type == nil || open.Type == nil || *locked.Type != *open.Type {
				t.Errorf("the direction: %v / %v, want the same one (a flag joins the chain)", locked.Type, open.Type)
			}
		})
	}
}

// TestDecide_LockedWeekChangesNoOtherOutcome: only ok moves. The business's deny stays reject, the debounce's ignored
// stays ignored (it runs first), and an evidence review stays the same flag with the same sid and notes -- the lock's
// sentence is added to none of them. CONTROL: each outcome in the open week is the same one.
func TestDecide_LockedWeekChangesNoOtherOutcome(t *testing.T) {
	t.Parallel()
	deny := func() Input {
		in := onSiteInput()
		in.PolicySet.Tenant = []policy.Policy{{
			VersionID: uuid.New(), Layer: policy.LayerTenant,
			Document: policy.Document{Version: "v", Name: "no taps here", Statements: []policy.Statement{{
				Sid: "own:closed", Effect: policy.EffectDeny, Action: []policy.Action{policy.ActionTapRecord},
				Resource: []string{"location/*"}, Reason: "this venue is closed",
			}}},
		}}
		return in
	}
	for _, tc := range []struct {
		name    string
		in      func() Input
		want    Verdict
		wantSid string
	}{
		{"the business's deny", deny, VerdictReject, "own:closed"},
		{"the debounce", func() Input {
			in := onSiteInput()
			in.LastForPerson = &Transaction{OccurredAt: in.Now.Add(-20 * time.Second), Direction: TypeIn}
			return in
		}, VerdictIgnored, "sys:person-debounce"},
		{"no evidence", baseInput, VerdictFlag, policy.SidNoEvidenceReview},
		{"a reported mock location", func() Input { in := onSiteInput(); in.MockLocation = boolp(true); return in }, VerdictFlag, policy.SidMockLocationReview},
		{"a counter gap", func() Input { in := onSiteInput(); in.SUN = SUNResult{Valid: true, CtrGap: 3}; return in }, VerdictFlag, policy.SidCtrGapReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// One input decided twice: its fixtures' ids (uuid.New) are the same in both decisions.
			in := tc.in()
			open, locked := Decide(with(in, openWeek())), Decide(with(in, lockedWeek()))
			if open.Verdict != tc.want || open.MatchedSid != tc.wantSid {
				t.Fatalf("CONTROL: the open week: %q via %q, want %q via %q", open.Verdict, open.MatchedSid, tc.want, tc.wantSid)
			}
			if locked.Verdict != open.Verdict || locked.MatchedSid != open.MatchedSid || locked.Note != open.Note || locked.Trust != open.Trust {
				t.Errorf("the locked week: %q via %q note %q, want the open week's %q via %q note %q", locked.Verdict, locked.MatchedSid,
					locked.Note, open.Verdict, open.MatchedSid, open.Note)
			}
		})
	}
}

// TestDecide_TheWeekLockFacts: when the facts hold. The switch off or no connection changes nothing; the day before's
// week counts; a week with no home unit is not locked. CONTROL: the tap day's locked home week flags.
func TestDecide_TheWeekLockFacts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		w    WeekLock
		want Verdict
	}{
		{"CONTROL: the tap day's home week locked", lockedWeek(), VerdictFlag},
		{"the day before's home week locked", WeekLock{Connected: true, Parity: true, Weeks: []LockWeek{{Homed: true}, {Homed: true, Locked: true}}}, VerdictFlag},
		{"a single candidate (both days in one week)", WeekLock{Connected: true, Parity: true, Weeks: []LockWeek{{Homed: true, Locked: true}}}, VerdictFlag},
		{"not connected", WeekLock{Parity: true, Weeks: lockedWeek().Weeks}, VerdictOK},
		{"the switch off", WeekLock{Connected: true, Weeks: lockedWeek().Weeks}, VerdictOK},
		{"no home unit that week", WeekLock{Connected: true, Parity: true, Weeks: []LockWeek{{Locked: true}, {}}}, VerdictOK},
		{"no week read", WeekLock{Connected: true, Parity: true}, VerdictOK},
		{"the zero value", WeekLock{}, VerdictOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := onSiteInput()
			in.WeekLock = tc.w
			if got := Decide(in); got.Verdict != tc.want {
				t.Fatalf("%+v: %q via %q, want %q", tc.w, got.Verdict, got.MatchedSid, tc.want)
			}
		})
	}
	// The source address is not what the step reads: an ok on GPS alone flags the same way.
	in := baseInput()
	here := liveVenueGPS
	in.GPS, in.LocationGPS = &here, &here
	in.SourceIP = netip.Addr{}
	if got := Decide(with(in, lockedWeek())); got.Verdict != VerdictFlag || got.MatchedSid != policy.SidGPSOnlyAllow {
		t.Fatalf("a GPS-only ok in a locked week: %q via %q, want flag via %s", got.Verdict, got.MatchedSid, policy.SidGPSOnlyAllow)
	}
}
