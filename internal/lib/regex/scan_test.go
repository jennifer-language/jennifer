// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package regexlib

import (
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// inTask calls a regex builtin as a spawn body does.
func inTask(ts *runtime.TaskState, name string, args ...string) (Value, error) {
	in := interpreter.New()
	Install(in)
	vs := make([]Value, len(args))
	for i, a := range args {
		vs[i] = runtime.StringVal(a)
	}
	return in.LookupNamespacedBuiltin("regex", name)(runtime.BuiltinCtx{Cancel: ts}, vs)
}

// TestTaskScanMatchesRegexp: the match-by-match scan of a task lists exactly
// what package regexp does, above all for patterns that look behind the
// position the search continues from.
func TestTaskScanMatchesRegexp(t *testing.T) {
	resetCacheForTest()
	pad := strings.Repeat("foo bar\nbar  foo, żółw 12-3\n\n", pollBytes/28+1)
	texts := []string{pad, "x" + pad + "\n", strings.Repeat("a", pollBytes+3), strings.Repeat("ab ", pollBytes/3+2) + "é"}
	patterns := []string{
		`foo`, `o*`, ``, `a`, `a|`, `(a)|(b)?`, `\bfoo\b`, `\b`, `\B`, `\Bo`, `^`, `(?m)^`, `(?m)^\w+`, `(?m)$`, `$`,
		`^foo|bar`, `^x|foo`, `^foo`, `(^foo)`, `\Afoo(.)`, `\s+$|^\s+`, `(?i)BAR|\bż(\w*)`, `(?P<w>\w+)\s(?P<v>\w+)`,
		`(?s).`, `(?U)\w+`, `(?m)(^|,)([^,\n]*)`, `\Qfoo`, `\bfoo\Q `, `(?s)<!--.*?-->|f`, `(?:^f)*o`,
	}
	for _, p := range patterns {
		re := regexp.MustCompile(p)
		for i, s := range texts {
			got, err := findAllIndex(&runtime.TaskState{}, re, s, 1<<30)
			if want := re.FindAllStringSubmatchIndex(s, -1); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("findAll %q on text %d: %d matches, want %d (%v)", p, i, len(got), len(want), err)
			}
			for _, repl := range []string{"", "-", "<$0>", "${1}$w"} {
				v, err := inTask(&runtime.TaskState{}, "replace", p, s, repl)
				if want := re.ReplaceAllString(s, repl); err != nil || v.Str() != want {
					t.Errorf("replace %q by %q on text %d differs (%v)", p, repl, i, err)
				}
			}
			for _, n := range []int{1, 2, 5, 1 << 30} {
				got, err := splitParts(&runtime.TaskState{}, re, s, n)
				if want := re.Split(s, n); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("split %q into %d on text %d: %d parts, want %d (%v)", p, n, i, len(got), len(want), err)
				}
			}
		}
	}
}

// TestScanIsCancellable: findAll, replace and split of a long input end with
// their task. Every match of the pattern reads to the end of the input, so an
// uncancelled scan takes quadratic time.
func TestScanIsCancellable(t *testing.T) {
	resetCacheForTest()
	s := strings.Repeat("<!--", 2000)
	for _, p := range []string{`(?s)<!--.*?-->|<`, `(?s)\B<!--.*?-->|<`} {
		for name, args := range map[string][]string{"findAll": {p, s}, "replace": {p, s, "x"}, "split": {p, s}} {
			ts := &runtime.TaskState{}
			ts.RequestCancel()
			_, err := inTask(ts, name, args...)
			var re *runtime.RuntimeError
			if !errors.As(err, &re) || re.Kind != "cancelled" {
				t.Errorf("regex.%s in a cancelled task: got %v, want kind cancelled", name, err)
			}
		}
	}
}
