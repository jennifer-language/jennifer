// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package testslow

import (
	"testing"
)

func TestParseFactor(t *testing.T) {
	for s, want := range map[string]float64{"": 1, "1": 1, "2.5": 2.5, "10": 10} {
		if got := parseFactor(s); got != want {
			t.Errorf("parseFactor(%q) = %v, want %v", s, got, want)
		}
	}
	for _, s := range []string{"0.5", "0", "-1", "x", "NaN", "Inf", "2s"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("parseFactor(%q) did not panic", s)
				}
			}()
			parseFactor(s)
		}()
	}
}

// recorder captures what Attempts reports instead of failing this test.
type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Error(args ...any) {
	r.errs = append(r.errs, args[0].(string))
}

func TestAttempts(t *testing.T) {
	calls := 0
	r := &recorder{TB: t}
	Attempts(r, 3, func() string {
		calls++
		if calls < 2 {
			return "off"
		}
		return ""
	})
	if calls != 2 || len(r.errs) != 0 {
		t.Errorf("second attempt passes: calls %d, errors %v", calls, r.errs)
	}
	calls = 0
	r = &recorder{TB: t}
	Attempts(r, 3, func() string { calls++; return "off" })
	if calls != 3 || len(r.errs) != 1 || r.errs[0] != "attempt 1: off\nattempt 2: off\nattempt 3: off" {
		t.Errorf("all fail: calls %d, errors %q", calls, r.errs)
	}
}
