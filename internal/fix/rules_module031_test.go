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
	for _, r := range moduleDropRules[:len(moduleDropRules)-len(moduleLiteralRules)] {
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
		// The replacement takes the same parameters but the last, possibly
		// reordered (attach takes the app first).
		want := map[string]int{}
		for _, p := range old[:len(old)-1] {
			want[typeOf(p)]++
		}
		for _, p := range cur {
			want[typeOf(p)]--
		}
		for ty, n := range want {
			if n != 0 {
				t.Errorf("%s: %s and %s differ in parameters of type %s", r.ID(), r.Name, to, ty)
			}
		}
		if !regexp.MustCompile(`(?s)@deprecated use ` + "`" + r.Module + `\.` + to + `[^@]*?removed in 0\.32\.0\s*\*/\s*export func ` + r.Name + `\(`).MatchString(src) {
			t.Errorf("%s: its docblock does not end with a deprecation naming %s.%s and 0.32.0", r.ID(), r.Module, to)
		}
	}
}

// Each 0.31.0 constructor rule (M32.12) names a bundled function still
// exported without parameters, returning the struct of its replacement
// literal with nothing but that struct's defaults, and marked deprecated for
// the literal; its plan turns the call into the literal.
func TestModuleLiteralRules(t *testing.T) {
	if len(moduleLiteralRules) == 0 {
		t.Fatal("no moduleLiteral rules")
	}
	for _, r := range moduleLiteralRules {
		if r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rule removed in 0.32.0", r.ID())
		}
		if CallRule("", r.Module, r.Name, 0) != r {
			t.Errorf("%s: not in Rules", r.ID())
		}
		b, err := os.ReadFile("../../modules/" + r.Module + ".j")
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		lit := strings.TrimPrefix(r.To, "{p}.")
		typ := strings.TrimSuffix(lit, "{}")
		if !strings.Contains(src, "\nexport def struct "+typ+" {") {
			t.Errorf("%s: %s.%s is not an exported struct", r.ID(), r.Module, typ)
		}
		body := regexp.MustCompile(`(?s)\nexport func ` + r.Name + `\(\) as ` + typ + ` \{\n    def (\w+) as ` + typ + `;\n    return \$(\w+);\n\}`).FindStringSubmatch(src)
		if body == nil || body[1] != body[2] {
			t.Errorf("%s: %s.%s does not just return a fresh %s", r.ID(), r.Module, r.Name, typ)
		}
		want := "@deprecated use `" + r.Module + "." + lit + "`; removed in 0.32.0"
		if !regexp.MustCompile(`(?s)` + regexp.QuoteMeta(want) + `\s*\*/\s*export func ` + r.Name + `\(`).MatchString(src) {
			t.Errorf("%s: its docblock does not end with %q", r.ID(), want)
		}
	}
	if want := "`bc.defaults` is deprecated and removed in 0.32.0; use `bc.Options{}`"; CallRule("", "barcode", "defaults", 0).Message("bc") != want {
		t.Errorf("message %q, want %q", CallRule("", "barcode", "defaults", 0).Message("bc"), want)
	}
}

// Each orm rule (M32.28) names a function orm still exports with Arity
// parameters, marked deprecated for 0.32.0, and rewrites to calls orm exports.
func TestModuleOrmRules(t *testing.T) {
	b, err := os.ReadFile("../../modules/orm.j")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, r := range moduleOrmRules {
		if r.Gone() || r.Shape || r.Module != "orm" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 orm rule removed in 0.32.0", r.ID())
		}
		if CallRule("", "orm", r.Name, r.Arity) != r {
			t.Errorf("%s: not in Rules", r.ID())
		}
		if got := exportedParams(src, r.Name); len(got) != r.Arity {
			t.Errorf("%s: orm.%s takes %d parameters, want %d", r.ID(), r.Name, len(got), r.Arity)
		}
		if !regexp.MustCompile(`(?s)@deprecated use [^@]*?removed in 0\.32\.0\s*\*/\s*export func ` + r.Name + `\(`).MatchString(src) {
			t.Errorf("%s: its docblock does not end with a deprecation for 0.32.0", r.ID())
		}
		to := strings.TrimPrefix(r.To, "{p}.")
		to = to[:strings.Index(to, "(")]
		if exportedParams(src, to) == nil {
			t.Errorf("%s: orm.%s is not exported", r.ID(), to)
		}
	}
	if got := len(exportedParams(src, "column")); got != 4 {
		t.Errorf("orm.column takes %d parameters, want 4 (the setters fold into its options)", got)
	}
}
