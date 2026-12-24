//go:build race

package adminauth

import "runtime/debug"

// timingSamples and timingSpreadGate UNDER -race — i.e. what `make test` runs.

// timingSamples is 7 under the race detector -- fewer than the plain build's 20, because the
// wall-clock fixtures are cheap here only by timingFixtureCost(), and the test is NOT skipped (a
// skipped test does not count as passed in this repo); it runs with a smaller sample and logs it.
//
// 🔴 IT WAS 3, AND AT 3 THE MEDIAN MEASURED THE CI MACHINE, NOT THE ARMS (T324). Two reds, read from
// the logs (the fixture cost is not in them; a login's floor in both is ~305-330 ms):
//
//	run 44336485716 (2026-11-18)  median spread 2.66x   arms' min 733 676 386 331 837 ms
//	run 51014658116 (2026-12-22)  median spread 2.65x   arms' min 510 479 366 306 305 ms
//
// Every arm makes MaxCandidates comparisons at one cost (Manager.pad; the dummy and the digests are
// both timingFixtureCost()), so no arm owes more work than another, and the logs agree: the slowest
// arm differs between the two runs, and in the second the arm with the highest median (974 ms) also
// gave the fastest sample of all (305 ms) -- one arm's own max/min there is 3.9x. A burst that slows
// two of an arm's three samples moves its median; at 7 it must slow four of seven.
//
// WHY THE SAMPLE AND NOT THE STATISTIC OR THE GATE. The statistic stays the median. A leak that slows
// every request (a constant shift) or most of them moves the median at 7 as it did at 3; only the noise
// needs a majority of a larger sample. A MINORITY leak -- one that slows fewer than half of an arm's
// requests -- is caught LESS often at 7 than at 3, because two of three samples are a majority and two
// of seven are not; that is the price of this change, stated rather than implied. The per-arm minimum
// would have passed the second run (1.67x) but not the first (837/331 = 2.52x), and it misses a leak
// that slows only some requests. A wider gate gives up a signal (timingSpreadGate's limit).
//
// THE NOISE CEILING AT 7 IS AN UNMEASURED ASSUMPTION (worstObservedNoise, T331). CI has produced 2.65x
// and 2.66x of noise alone at n=3 -- above the 1.59x anchor; at 7 no ratio has been collected yet. That
// a median of more interleaved samples spreads no wider than one of fewer is reasoning, not a
// measurement. Cost: 35 logins, ~11 s at the ~0.32 s floor (arithmetic) and ~25-29 s under CI's load
// (the two reds' 10.9 and 12.4 s for 15, scaled to 35).
//
// `make test` compiles blowfish without the detector (the Makefile's RACE_OPT_OUT, T190): what holds
// the spread there was first the sample's LENGTH (timingFixtureCostLong, with the measurement -- more
// samples of the old cost-4 length did not help). The sample count is the second half of that answer.
const timingSamples = 7

// raceBuild is whether this test binary was built with -race.
const raceBuild = true

// timingFixtureCost is the wall-clock fixtures' work factor in a -race build: the Long one when
// blowfish was compiled without the detector, the MinCost one when the detector makes the sample long.
// Two limits, of hand-typed commands and not of the Makefile's path: the stamp shows only the last
// -gcflags, and only the presence of -race=false is read, not which package it names.
func timingFixtureCost() int {
	if info, ok := debug.ReadBuildInfo(); ok && raceOptOutInBuild(info.Settings) {
		return timingFixtureCostLong
	}
	return timingFixtureCostInstrumented
}

// timingSpreadGate is 2.5x, DERIVED FROM MEASURED NOISE rather than chosen.
//
// 🔴 IT WAS 1.50x AND IT WENT RED ON A CLEAN TREE, 1 full-suite run in 5. At n=3,
// with 14 packages running concurrently under -race, the median of three samples
// measures the scheduler as much as it measures bcrypt.
//
// THE TWO ENDS, BOTH MEASURED ON THIS MACHINE:
//
//	NOISE (what must NOT trip the gate)
//	  10 consecutive full-suite runs, -race, this build:
//	      median spread  min 1.00x · median 1.01x · max 1.07x
//	      intra-arm max/min over all 30 arms: median 1.07x · max 1.56x
//	  an independent audit, on a more loaded machine:
//	      median spread 1.59x (the run that failed) · intra-arm swing 2.3x
//	  -> worst noise ever observed: 1.59x
//
//	SIGNAL (what the gate must still catch)
//	  dummy REMOVED entirely      515594x   (234 ns vs ~200 ms)
//	  dummy at cost 10 vs rows 12    4.04x  (50.5 ms vs 204 ms)
//	  dummy at cost 11 vs rows 12    1.91x  <- BELOW this gate; see the limit
//
// 2.5x sits above the worst observed noise with 1.57x of headroom.
//
// ⚠️ AN EARLIER VERSION SAID "1.62x below the NEAREST signal", naming 4.04x. That
// is wrong and the same file contradicted it four lines down: the nearest signal is
// the one-cost-step case at 1.91x, and it is BELOW this gate — deliberately given
// up, not caught. The honest phrasing is: 2.5x sits above all observed noise and
// below the nearest signal it still CATCHES (4.04x), having conceded the 1.91x one
// to the exact structural check.
//
// ⚠️ THE LIMIT, STATED RATHER THAN IMPLIED: this gate can no longer see a timing
// leak smaller than 2.5x. Concretely it would MISS a dummy one bcrypt cost step
// off (1.91x, measured above). That is acceptable ONLY because the cost mismatch
// is caught EXACTLY and without statistics by TestCost_MatchesTheDummyDigest and
// TestSeedDigests_UseTheDeclaredCost, which compare integers read out of the
// digests themselves. What is genuinely unguarded is a leak below 2.5x that is
// neither a missing dummy nor a cost mismatch — a third shape nobody has modelled.
// The !race build keeps a 1.50x gate and does catch the 1.91x case.
const timingSpreadGate = 2.5

// worstObservedNoise is the noise anchor of THIS build: 1.59x, the median spread an
// independent review measured under -race with 14 packages running concurrently on a
// loaded machine, before T324 (10 local full-suite runs peaked at 1.07x). It is NOT the
// worst noise ever seen: CI has since produced 2.65x and 2.66x of noise alone at n=3
// (timingSamples). Whether 1.59x holds as the ceiling at n=7 is an unmeasured assumption
// until T331 collects CI's logged ratios at 7 and this row is updated from them.
// TestTimingThresholds_AreBetweenTheNoiseAndTheSignal keeps the gate above it.
const worstObservedNoise = 1.59
