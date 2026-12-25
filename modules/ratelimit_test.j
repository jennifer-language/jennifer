# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# ratelimit_test.j - white-box tests for ratelimit.j. Run with:
#
#     jennifer test modules/ratelimit_test.j
#
# The overlay splices ratelimit.j in front of this file, so the tests reach its
# private `fixedAt` / `slidingAt` (which take an explicit `now`) by bare
# identifier and drive window boundaries deterministically over an in-process
# `kv` store - no clock waiting, no server. The public check / peek (which read
# the wall clock) and the memcache / redis backends are exercised in the Go suite
# (TestRatelimit).
use testing;

# fixedWindow: allow up to the limit within one aligned window, then deny with a
# retry-after equal to the seconds until the window rolls.
func testFixedWindow() {
    def st as kvstore.Store init kvstore.inProcessStore();
    def lim as Limiter init fixedWindow($st, 3, 60);
    # now=100 -> window idx 1 (60..119), resets in 120-100 = 20 s.
    def r1 as Result init fixedAt($lim, "k", 100, true);
    testing.assertTrue($r1.allowed);
    testing.assertEqual($r1.remaining, 2);
    testing.assertEqual($r1.resetSec, 20);
    fixedAt($lim, "k", 105, true); # 2nd hit
    def r3 as Result init fixedAt($lim, "k", 110, true);
    testing.assertTrue($r3.allowed);
    testing.assertEqual($r3.remaining, 0);
    # 4th hit in the same window is denied; retry-after = seconds to the roll.
    def r4 as Result init fixedAt($lim, "k", 115, true);
    testing.assertFalse($r4.allowed);
    testing.assertEqual($r4.retryAfterSec, 5); # 120 - 115
    # the next aligned window (now=120 -> idx 2) starts fresh.
    def r5 as Result init fixedAt($lim, "k", 120, true);
    testing.assertTrue($r5.allowed);
    testing.assertEqual($r5.remaining, 2);
}

# peek reports the state without recording a hit.
func testPeekDoesNotRecord() {
    def st as kvstore.Store init kvstore.inProcessStore();
    def lim as Limiter init fixedWindow($st, 2, 60);
    fixedAt($lim, "k", 100, true); # record one hit
    def p as Result init fixedAt($lim, "k", 100, false);
    testing.assertTrue($p.allowed);
    testing.assertEqual($p.remaining, 1);
    def p2 as Result init fixedAt($lim, "k", 100, false);
    testing.assertEqual($p2.remaining, 1); # the earlier peek did not record
}

# slidingWindow smooths the boundary burst a fixed window would allow: after the
# previous window is filled, a fresh request at the very start of the next window
# is still blocked (the previous window carries full weight).
func testSlidingSmoothsBoundary() {
    def st as kvstore.Store init kvstore.inProcessStore();
    def lim as Limiter init slidingWindow($st, 10, 60);
    # Fill window idx 1 (now=110, elapsed 50) to the limit.
    def i as int init 0;
    while ($i < 10) {
        slidingAt($lim, "k", 110, true);
        $i = $i + 1;
    }
    # Start of window idx 2 (now=120, elapsed 0): previous window weight is 1.0,
    # so estimate = 1 (this hit) + 10 = 11 > 10 -> denied. A fixed window would
    # have allowed a fresh burst of 10 here.
    def boundary as Result init slidingAt($lim, "k", 120, true);
    testing.assertFalse($boundary.allowed);
    testing.assertTrue($boundary.retryAfterSec > 0);
    # Deeper into window idx 2 (now=150, elapsed 30): previous weight is 0.5, so
    # its contribution has decayed to 5 and new requests fit again.
    def later as Result init slidingAt($lim, "k", 150, true);
    testing.assertTrue($later.allowed);
}

# A non-positive limit or window is rejected up front (before a div-by-zero).
func zeroWindow() {
    fixedWindow(inProcessStoreFor(), 5, 0);
}
func zeroLimit() {
    slidingWindow(inProcessStoreFor(), 0, 60);
}
func inProcessStoreFor() {
    return kvstore.inProcessStore();
}
func testRejectsBadConfig() {
    testing.assertThrows("zeroWindow", "ratelimit");
    testing.assertThrows("zeroLimit", "ratelimit");
}

# A sliding window at a fresh key (no previous window) behaves like a plain
# counter.
func testSlidingFreshKey() {
    def st as kvstore.Store init kvstore.inProcessStore();
    def lim as Limiter init slidingWindow($st, 2, 60);
    def a as Result init slidingAt($lim, "fresh", 100, true);
    testing.assertTrue($a.allowed);
    def b as Result init slidingAt($lim, "fresh", 100, true);
    testing.assertTrue($b.allowed);
    def c as Result init slidingAt($lim, "fresh", 100, true);
    testing.assertFalse($c.allowed); # 3rd exceeds limit 2
}

# algorithm defaults to "fixed"; "" or an unknown algorithm is refused.
func checkAlgorithm(algorithm as string) {
    def lim as Limiter init fixedWindow(kvstore.inProcessStore(), 3, 60);
    $lim.algorithm = $algorithm;
    check($lim, "k");
}
func testAlgorithmDefault() {
    def lim as Limiter;
    testing.assertEqual($lim.algorithm, "fixed");
    testing.assertThrowsArgs("checkAlgorithm", [""], "ratelimit");
    testing.assertThrowsArgs("checkAlgorithm", ["token"], "ratelimit");
}

# retriesWhenTold drives `hits` hits at `now`, checks that one second less than
# the last one's retryAfter would not do, and reports whether a hit after
# exactly retryAfter is allowed.
func retriesWhenTold(limit as int, window as int, hits as int, now as int) as bool {
    def lim as Limiter init slidingWindow(kvstore.inProcessStore(), $limit, $window);
    def last as Result;
    for (def i in 0..$hits) {
        $last = slidingAt($lim, "k", $now, true);
    }
    testing.assertFalse($last.allowed);
    testing.assertFalse(slidingAt($lim, "k", $now + $last.retryAfter - 1, false).allowed);
    return slidingAt($lim, "k", $now + $last.retryAfterSec, true).allowed;
}
# A client that waits retryAfter is let in: a full window still weighs on the
# next one after the roll.
func testSlidingRetryAfterIsEnough() {
    testing.assertTrue(retriesWhenTold(10, 60, 11, 6000));
    testing.assertTrue(retriesWhenTold(10, 60, 25, 6030));
    testing.assertTrue(retriesWhenTold(1, 60, 2, 6059));
    testing.assertTrue(retriesWhenTold(3, 7, 5, 700));
    testing.assertTrue(retriesWhenTold(100, 3600, 101, 7201));
    # within one window: 10 old hits at weight 1.0 leave no room until second 12
    def lim as Limiter init slidingWindow(kvstore.inProcessStore(), 10, 60);
    for (def i in 0..10) {
        slidingAt($lim, "k", 60, true);
    }
    def r as Result init slidingAt($lim, "k", 120, true);
    testing.assertEqual($r.retryAfterSec, 12);
    testing.assertTrue(slidingAt($lim, "k", 132, true).allowed);
}

# A Limiter built by hand is checked like one from fixedWindow.
func evalWith(limit as int, window as int) {
    evalAt(
        Limiter{
            store: kvstore.inProcessStore(),
            limit: $limit,
            window: $window,
            algorithm: "sliding"
        },
        "k",
        100,
        false);
}
func testAHandBuiltLimiterIsChecked() {
    testing.assertThrowsArgs("evalWith", [5, 0], "ratelimit");
    testing.assertThrowsArgs("evalWith", [0, 60], "ratelimit");
}

# The names 0.31.0 deprecates: a Limiter built with `window`, and a Result
# holding each time under both names.
func testDeprecatedFields() {
    def lim as Limiter init Limiter{
        store: kvstore.inProcessStore(),
        limit: 1,
        window: 60,
        algorithm: "fixed"
    };
    def r as Result init fixedAt($lim, "old", 130, true);
    testing.assertEqual($r.resetSec, 50);
    testing.assertEqual($r.resetSeconds, 50);
    $r = fixedAt($lim, "old", 131, true);
    testing.assertEqual($r.retryAfterSec, 49);
    testing.assertEqual($r.retryAfter, 49);
    $lim.windowSec = 60;
    testing.assertEqual(windowOf($lim), 60);
    $lim.windowSec = 30;
    testing.assertThrowsArgs("windowOf", [$lim], "ratelimit");
}
