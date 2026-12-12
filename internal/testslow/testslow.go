// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package testslow holds the two allowances a timing test may make for a
// loaded machine (M31.29). Everything else waits for an event, never for time.
//
//   - Scale stretches an upper bound on a duration by JENNIFER_TEST_SLOWDOWN
//     (a number >= 1, default 1; CI sets it for the coverage and 386 jobs). A
//     lower bound stays exact: a slow machine never makes a wait shorter.
//   - Attempts runs a statistical check (a sampled share, a rate, a spacing) a
//     few times and passes when one attempt is within bounds; a wrong result
//     fails every attempt.
//
// AwaitParked is the event most "let it block" sleeps stood for: a goroutine
// blocked in a named function. InstallProbe offers it to a Jennifer program as
// probe.parked(fn, n).
//
// Import it from _test.go files only, so no binary carries it.
package testslow

import (
	"fmt"
	"math"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	jrt "jennifer-lang.dev/jennifer/internal/runtime"
)

// Env names the variable Factor reads.
const Env = "JENNIFER_TEST_SLOWDOWN"

var (
	factorOnce sync.Once
	factor     float64
)

// Factor returns JENNIFER_TEST_SLOWDOWN, 1 when unset. Any other value than a
// finite number >= 1 panics: a misspelt setting must not pass silently.
func Factor() float64 {
	factorOnce.Do(func() {
		factor = parseFactor(os.Getenv(Env))
	})
	return factor
}

func parseFactor(s string) float64 {
	if s == "" {
		return 1
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 {
		panic(fmt.Sprintf("%s must be a number >= 1, got %q", Env, s))
	}
	return f
}

// Scale returns the upper bound d stretched by Factor.
func Scale(d time.Duration) time.Duration {
	return time.Duration(float64(d) * Factor())
}

// Attempts runs attempt up to n times and returns as soon as one returns "".
// When every attempt reports a problem, the test fails with all of them.
func Attempts(t testing.TB, n int, attempt func() string) {
	t.Helper()
	var fails []string
	for k := 1; k <= n; k++ {
		msg := attempt()
		if msg == "" {
			return
		}
		fails = append(fails, fmt.Sprintf("attempt %d: %s", k, msg))
	}
	t.Error(strings.Join(fails, "\n"))
}

// Parked counts the goroutines blocked (in any state but running or runnable)
// with fn on their stack.
func Parked(fn string) int {
	buf := make([]byte, 1<<16)
	for {
		n := goruntime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	c := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		hdr, _, _ := strings.Cut(g, "\n")
		if !strings.Contains(hdr, "[running") && !strings.Contains(hdr, "[runnable") && strings.Contains(g, fn) {
			c++
		}
	}
	return c
}

// AwaitParked waits until n goroutines are blocked in fn: the event a test
// orders on instead of a sleep. The deadline only bounds a failure.
func AwaitParked(fn string, n int) error {
	deadline := time.Now().Add(Scale(10 * time.Second))
	for Parked(fn) < n {
		if time.Now().After(deadline) {
			return fmt.Errorf("fewer than %d goroutines blocked in %s", n, fn)
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

// InstallProbe registers probe.parked(fn, n), AwaitParked for a Jennifer
// program under test.
func InstallProbe(in jrt.Registry) {
	in.RegisterNamespaced("probe", "parked", func(_ jrt.BuiltinCtx, args []jrt.Value) (jrt.Value, error) {
		return jrt.Null(), AwaitParked(args[0].Str(), int(args[1].Int()))
	})
}
