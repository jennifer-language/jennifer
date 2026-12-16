// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Each 0.31.0 module rename (M32.13) names a bundled xWith that is still
// exported with Arity parameters and marked `@deprecated use mod.x`, and an x
// that takes the same parameters with the last one optional (`name? as`).
func TestModuleWithRules(t *testing.T) {
	if len(moduleWithRules) == 0 {
		t.Fatal("no moduleWith rules")
	}
	for _, r := range moduleWithRules {
		if r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rename removed in 0.32.0", r.ID())
		}
		b, err := os.ReadFile("../../modules/" + r.Module + ".j")
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		to := strings.TrimPrefix(r.To, "{p}.")
		old := exportedParams(src, r.Name)
		cur := exportedParams(src, to)
		if old == nil || cur == nil {
			t.Errorf("%s: %s.%s or %s.%s is not exported", r.ID(), r.Module, r.Name, r.Module, to)
			continue
		}
		if len(old) != r.Arity || len(cur) != r.Arity {
			t.Errorf("%s: %s takes %d, %s %d parameters, want %d each", r.ID(), r.Name, len(old), to, len(cur), r.Arity)
			continue
		}
		for i := range old {
			wantOpt := i == len(old)-1
			if strings.Contains(cur[i], "? as ") != wantOpt || strings.Contains(old[i], "?") {
				t.Errorf("%s: parameter %d is %q in %s and %q in %s; want only %s's last optional", r.ID(), i+1, old[i], r.Name, cur[i], to, to)
			}
			if typeOf(old[i]) != typeOf(cur[i]) {
				t.Errorf("%s: parameter %d is %s in %s, %s in %s", r.ID(), i+1, typeOf(old[i]), r.Name, typeOf(cur[i]), to)
			}
		}
		want := "@deprecated use `" + r.Module + "." + to + "`; removed in 0.32.0"
		if !regexp.MustCompile(`(?s)` + regexp.QuoteMeta(want) + `\s*\*/\s*export func ` + r.Name + `\(`).MatchString(src) {
			t.Errorf("%s: its docblock does not end with %q", r.ID(), want)
		}
	}
	r := CallRule("", "csv", "parseDialect", 2)
	if r == nil || r.Gone() {
		t.Fatalf("csv.parseDialect: rule %v, want a deprecated rename", r)
	}
	if want := "`tab.parseDialect` is deprecated and removed in 0.32.0; use `tab.parse`"; !strings.HasPrefix(r.Message("tab"), want) {
		t.Errorf("message %q, want it to start with %q", r.Message("tab"), want)
	}
}

// exportedParams returns the parameter declarations of the exported function
// name ("a as int", "opts? as Options"), or nil when there is none.
func exportedParams(src, name string) []string {
	m := regexp.MustCompile(`(?ms)^export func ` + name + `\((.*?)\) as `).FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	var out []string
	for _, p := range strings.Split(m[1], ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// typeOf is the type of a parameter declaration.
func typeOf(param string) string {
	_, ty, _ := strings.Cut(param, " as ")
	return ty
}

// Each 0.31.0 module rule that drops the last argument names a bundled
// function still exported with Arity parameters and marked deprecated, and a
// replacement exported with the same parameters but the last.
func TestModuleDropRules(t *testing.T) {
	for _, r := range moduleDropRules {
		if r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rule removed in 0.32.0", r.ID())
		}
		b, err := os.ReadFile("../../modules/" + r.Module + ".j")
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		to := strings.TrimPrefix(r.To, "{p}.")
		to = to[:strings.Index(to, "(")]
		old, cur := exportedParams(src, r.Name), exportedParams(src, to)
		if len(old) != r.Arity || len(cur) != r.Arity-1 {
			t.Errorf("%s: %s takes %d, %s %d parameters, want %d and %d", r.ID(), r.Name, len(old), to, len(cur), r.Arity, r.Arity-1)
			continue
		}
		for i := range cur {
			if typeOf(old[i]) != typeOf(cur[i]) {
				t.Errorf("%s: parameter %d is %s in %s, %s in %s", r.ID(), i+1, typeOf(old[i]), r.Name, typeOf(cur[i]), to)
			}
		}
		if !regexp.MustCompile(`(?s)@deprecated use ` + "`" + r.Module + `\.` + to + `[^@]*?removed in 0\.32\.0\s*\*/\s*export func ` + r.Name + `\(`).MatchString(src) {
			t.Errorf("%s: its docblock does not end with a deprecation naming %s.%s and 0.32.0", r.ID(), r.Module, to)
		}
	}
}
