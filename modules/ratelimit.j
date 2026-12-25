# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * A rate limiter over a selectable key/value backend (`kvstore.Store` - the
 * in-process `kv`, or `memcache` / `redis` through their `kvStore`). Each key
 * (an IP, a user, an API token) is counted against a limit per time window; a `check` records a hit
 * and returns a `Result` with the decision plus the metadata for a compliant `429`
 * (remaining budget, reset time, and Retry-After). Two algorithms, both driven by
 * the wall clock and window-aligned keys (so they work identically on every
 * backend, needing only atomic increment):
 * - **fixed window** - a counter per aligned window; simplest, but a burst can
 *   straddle a window boundary (up to 2x the limit across the seam).
 * - **sliding window** - a weighted blend of the current and previous window
 *   counts, which smooths that boundary burst.
 * @module ratelimit
 * @note `check` counts the request, `peek` does not; limiters on one store share
 *   a key's count, so name the limit in the key (`login:IP`).
 * @example
 * def store as kvstore.Store init redis.kvStore($rc);
 * def lim as ratelimit.Limiter init ratelimit.slidingWindow($store, 100, 60);
 * def r as ratelimit.Result init ratelimit.check($lim, "ip:203.0.113.7");
 * if (not $r.allowed) {
 *     # respond 429 with Retry-After: $r.retryAfterSec
 * }
 */
use convert;
use math;
use time;
import "./kvstore.j" as kvstore;

/**
 * A configured limiter: a backend store, a per-window `limit`, the
 * window length `windowSec`, and the algorithm. Value-semantic; build with `fixedWindow` /
 * `slidingWindow`.
 * @field store {kvstore.Store} the backend store
 * @field limit {int} the maximum hits allowed per window
 * @field window {int} deprecated, removed in 0.32.0: use `windowSec`
 * @field algorithm {string} "fixed" (the default) or "sliding"; any other value (also "") is
 *   refused by `check` / `peek` with kind "ratelimit"
 * @field windowSec {int} the window length
 */
export def struct Limiter {
    store as kvstore.Store,
    limit as int,
    window as int init 0,
    algorithm as string init "fixed",
    windowSec as int init 0
};

/**
 * The outcome of a `check` / `peek`.
 * @field allowed {bool} whether this hit is within the limit
 * @field remaining {int} hits left in the window before the limit (0 once exhausted)
 * @field retryAfter {int} deprecated, removed in 0.32.0: use `retryAfterSec`
 * @field resetSeconds {int} deprecated, removed in 0.32.0: use `resetSec`
 * @field retryAfterSec {int} the wait before a retry (0 when allowed): the `Retry-After` value
 * @field resetSec {int} the time until the current window rolls over
 */
export def struct Result {
    allowed as bool,
    remaining as int,
    retryAfter as int init 0,
    resetSeconds as int init 0,
    retryAfterSec as int,
    resetSec as int
};

/**
 * A fixed-window limiter: `limit` hits per aligned `windowSec` seconds.
 * @param store {kvstore.Store} the backend store
 * @param limit {int} the maximum hits per window
 * @param windowSec {int} the window length in seconds
 * @return {Limiter} the configured limiter
 */
export func fixedWindow(store as kvstore.Store, limit as int, windowSec as int) as Limiter {
    requirePositive($limit, $windowSec);
    return Limiter{
        store: $store,
        limit: $limit,
        window: $windowSec,
        windowSec: $windowSec,
        algorithm: "fixed"
    };
}

# requirePositive rejects a non-positive limit / window up front, with a clear
# error - rather than a later, cryptic division-by-zero at `now // window`.
# MAX_WINDOW bounds the window (seconds) so the aligned-index arithmetic
# ((idx+1)*window and the 2*window TTL) cannot overflow int64 into a wrong reset
# deadline / TTL.
def const MAX_WINDOW as int init 2147483647;

func requirePositive(limit as int, window as int) {
    if ($limit < 1 or $window < 1) {
        throw Error{kind: "ratelimit", message: "ratelimit: limit and window must both be >= 1"};
    }
    if ($window > MAX_WINDOW) {
        throw Error{
            kind: "ratelimit",
            message: "ratelimit: window exceeds the maximum of {MAX_WINDOW}"
        };
    }
}

/**
 * A sliding-window limiter: like `fixedWindow`, but blends the current and
 * previous window counts so a burst cannot straddle a window boundary.
 * @param store {kvstore.Store} the backend store
 * @param limit {int} the maximum hits per window
 * @param windowSec {int} the window length in seconds
 * @return {Limiter} the configured limiter
 */
export func slidingWindow(store as kvstore.Store, limit as int, windowSec as int) as Limiter {
    requirePositive($limit, $windowSec);
    return Limiter{
        store: $store,
        limit: $limit,
        window: $windowSec,
        windowSec: $windowSec,
        algorithm: "sliding"
    };
}

# --- helpers (private) ---------------------------------------------

# result is a Result, with its deprecated field names filled in too.
func result(allowed as bool, remaining as int, retrySec as int, resetSec as int) as Result {
    return Result{
        allowed: $allowed,
        remaining: $remaining,
        retryAfter: $retrySec,
        resetSeconds: $resetSec,
        retryAfterSec: $retrySec,
        resetSec: $resetSec
    };
}

# windowOf is a limiter's window in seconds, by `windowSec` or by its deprecated
# name `window`; two different values are refused.
func windowOf(lim as Limiter) as int {
    if ($lim.windowSec == 0) {
        return $lim.window;
    }
    if ($lim.window != 0 and $lim.window != $lim.windowSec) {
        throw Error{
            kind: "ratelimit",
            message: "ratelimit: Limiter.windowSec ({$lim.windowSec}) and window ({$lim.window}) " +
                "differ; set windowSec"
        };
    }
    return $lim.windowSec;
}

func nowSeconds() {
    return time.unix(time.now());
}

# winKey names a window-aligned counter key.
func winKey(key as string, idx as int) {
    return "{$key}:{$idx}";
}

# countAt reads a window counter (0 when absent / expired).
func countAt(store as kvstore.Store, wk as string) {
    def v as string init kvstore.get($store, $wk);
    if (len($v) == 0) {
        return 0;
    }
    return convert.toInt($v);
}

func clampLow(n as int, lo as int) {
    if ($n < $lo) {
        return $lo;
    }
    return $n;
}

# --- fixed window --------------------------------------------------

# fixedAt evaluates the fixed-window algorithm at an explicit `now` (seconds); it
# records a hit when `record` is true. Split out so the overlay can drive window
# boundaries deterministically without waiting on the clock.
func fixedAt(lim as Limiter, key as string, now as int, record as bool) {
    def w as int init windowOf($lim);
    def idx as int init $now // $w;
    def resetIn as int init ($idx + 1) * $w - $now;
    def wk as string init winKey($key, $idx);
    def allowed as bool init true;
    def rem as int init 0;
    if ($record) {
        def count as int init kvstore.incrWindow($lim.store, $wk, 2 * $w);
        $allowed = $count <= $lim.limit;
        $rem = $lim.limit - $count;
    } else {
        def stored as int init countAt($lim.store, $wk);
        $allowed = $stored < $lim.limit;
        $rem = $lim.limit - $stored;
    }
    def retry as int init 0;
    if (not $allowed) {
        $retry = $resetIn;
    }
    return result($allowed, clampLow($rem, 0), $retry, $resetIn);
}

# --- sliding window ------------------------------------------------

# slidingFits reports whether a load of `count` hits in the current window and
# `prevCount` in the previous one is within the limit `elapsed` seconds into the
# window. The previous window weighs 1.0 at the start and 0 at the end.
func slidingFits(lim as Limiter, count as int, prevCount as int, elapsed as int) {
    def w as int init windowOf($lim);
    return $count + $prevCount * (($w - $elapsed) / $w) <= $lim.limit;
}

# fitsFrom is the first second of a window, 0 to its length, at which a load of
# `count` hits plus the decaying `prevCount` is within the limit; the length
# itself when none earlier is.
func fitsFrom(lim as Limiter, count as int, prevCount as int) as int {
    def w as int init windowOf($lim);
    if (slidingFits($lim, $count, $prevCount, 0)) {
        return 0;
    }
    if ($count >= $lim.limit) {
        return $w;
    }
    # prevCount * (w - e) / w <= limit - count  ->  e >= w - w * room / prevCount
    def e as int init $w - math.floor($w * (($lim.limit - $count) / $prevCount));
    # Rounding can put that a second early; the check decides.
    while ($e < $w and not slidingFits($lim, $count, $prevCount, $e)) {
        $e = $e + 1;
    }
    return $e;
}

# slidingRetry is the seconds until a denied request fits, if no other hit comes
# meanwhile: in this window, once the previous one has aged enough, else in the
# next one, where this window's hits age in turn.
func slidingRetry(
    lim as Limiter,
    curCount as int,
    prevCount as int,
    elapsed as int,
    resetIn as int) {
    def at as int init fitsFrom($lim, $curCount + 1, $prevCount);
    if ($at < windowOf($lim)) {
        return math.max($at - $elapsed, 1);
    }
    return $resetIn + fitsFrom($lim, 1, $curCount);
}

# slidingAt evaluates the sliding-window algorithm at an explicit `now`.
func slidingAt(lim as Limiter, key as string, now as int, record as bool) {
    def w as int init windowOf($lim);
    def idx as int init $now // $w;
    def elapsed as int init $now - $idx * $w;
    def resetIn as int init ($idx + 1) * $w - $now;
    def curK as string init winKey($key, $idx);
    def prevCount as int init countAt($lim.store, winKey($key, $idx - 1));
    # weight of the previous window: 1.0 at the window start, 0 at its end.
    def weight as float init ($w - $elapsed) / $w;
    def prevWeighted as float init $prevCount * $weight;
    def curCount as int init 0;
    def load as float init 0.0;
    def allowed as bool init true;
    if ($record) {
        $curCount = kvstore.incrWindow($lim.store, $curK, 2 * $w);
        $load = $curCount + $prevWeighted;
        $allowed = $load <= $lim.limit;
    } else {
        $curCount = countAt($lim.store, $curK);
        $load = $curCount + $prevWeighted;
        $allowed = ($load + 1.0) <= $lim.limit; # would a new hit fit
    }
    def remF as float init $lim.limit - $load;
    def rem as int init 0;
    if ($remF > 0.0) {
        $rem = math.floor($remF);
    }
    def retry as int init 0;
    if (not $allowed) {
        $retry = slidingRetry($lim, $curCount, $prevCount, $elapsed, $resetIn);
    }
    return result($allowed, $rem, $retry, $resetIn);
}

# --- dispatch (exported) -------------------------------------------

func evalAt(lim as Limiter, key as string, now as int, record as bool) {
    requirePositive($lim.limit, windowOf($lim)); # a Limiter can be built by hand
    if ($lim.algorithm == "fixed") {
        return fixedAt($lim, $key, $now, $record);
    }
    if ($lim.algorithm == "sliding") {
        return slidingAt($lim, $key, $now, $record);
    }
    throw Error{
        kind: "ratelimit",
        message: "ratelimit: unknown algorithm '{$lim.algorithm}' (want fixed or sliding)"
    };
}

/**
 * Record one hit against `key` and return the `Result` (decision + remaining +
 * reset + retry-after). The counter is created and armed with the window TTL on
 * the first hit, so it resets on its own - nothing to reap.
 * @param limiter {Limiter} the configured limiter
 * @param key {string} the counter key (an IP, user, or API token)
 * @return {Result} the decision and rate-limit metadata
 * @throws {Error} kind "ratelimit" on an unknown `algorithm`, or a `limit` or `window` out of range
 */
export func check(limiter as Limiter, key as string) as Result {
    return evalAt($limiter, $key, nowSeconds(), true);
}

/**
 * Report the current state for `key` **without** recording a hit: `allowed` is
 * whether the next hit would be within the limit, plus the same remaining / reset
 * / retry-after metadata.
 * @param limiter {Limiter} the configured limiter
 * @param key {string} the counter key
 * @return {Result} the current rate-limit state
 * @throws {Error} kind "ratelimit" on an unknown `algorithm`, or a `limit` or `window` out of range
 */
export func peek(limiter as Limiter, key as string) as Result {
    return evalAt($limiter, $key, nowSeconds(), false);
}
