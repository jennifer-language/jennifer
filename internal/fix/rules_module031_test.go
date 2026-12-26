// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Each 0.31.0 module rename (M32.13) names a bundled x that takes Arity
// parameters, the last one optional (`name? as`), where the removed xWith
// required it.
func TestModuleWithRules(t *testing.T) {
	if len(moduleWithRules) == 0 {
		t.Fatal("no moduleWith rules")
	}
	for _, r := range moduleWithRules {
		if !r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rename removed in 0.32.0", r.ID())
		}
		to := strings.TrimPrefix(r.To, "{p}.")
		cur := exportedParams(moduleSource(t, r.Module), to)
		if len(cur) != r.Arity {
			t.Errorf("%s: %s.%s takes %d parameters, want %d", r.ID(), r.Module, to, len(cur), r.Arity)
			continue
		}
		for i, p := range cur {
			if strings.Contains(p, "? as ") != (i == len(cur)-1) {
				t.Errorf("%s: parameter %d of %s is %q; want only the last optional", r.ID(), i+1, to, p)
			}
		}
	}
	r := CallRule("", "csv", "parseDialect", 2)
	if r == nil || !r.Gone() {
		t.Fatalf("csv.parseDialect: rule %v, want a removed rename", r)
	}
	if want := "`tab.parseDialect` was removed in 0.32.0; use `tab.parse`"; !strings.HasPrefix(r.Message("tab"), want) {
		t.Errorf("message %q, want it to start with %q", r.Message("tab"), want)
	}
}

func moduleSource(t *testing.T, module string) string {
	t.Helper()
	b, err := os.ReadFile("../../modules/" + module + ".j")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

// Each 0.31.0 module rule that drops the last argument names a replacement
// exported with one parameter less.
func TestModuleDropRules(t *testing.T) {
	for _, r := range moduleDropRules[:len(moduleDropRules)-len(moduleLiteralRules)] {
		if !r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rule removed in 0.32.0", r.ID())
		}
		to := strings.TrimPrefix(r.To, "{p}.")
		to = to[:strings.Index(to, "(")]
		if cur := exportedParams(moduleSource(t, r.Module), to); len(cur) != r.Arity-1 {
			t.Errorf("%s: %s.%s takes %d parameters, want %d", r.ID(), r.Module, to, len(cur), r.Arity-1)
		}
	}
}

// Each 0.31.0 constructor rule (M32.12) becomes the literal of an exported
// struct.
func TestModuleLiteralRules(t *testing.T) {
	if len(moduleLiteralRules) == 0 {
		t.Fatal("no moduleLiteral rules")
	}
	for _, r := range moduleLiteralRules {
		if !r.Gone() || r.Shape || r.Module == "" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 module rule removed in 0.32.0", r.ID())
		}
		if CallRule("", r.Module, r.Name, 0) != r {
			t.Errorf("%s: not in Rules", r.ID())
		}
		typ := strings.TrimSuffix(strings.TrimPrefix(r.To, "{p}."), "{}")
		if !strings.Contains(moduleSource(t, r.Module), "\nexport def struct "+typ+" {") {
			t.Errorf("%s: %s.%s is not an exported struct", r.ID(), r.Module, typ)
		}
	}
	if want := "`bc.defaults` was removed in 0.32.0; use `bc.Options{}`"; CallRule("", "barcode", "defaults", 0).Message("bc") != want {
		t.Errorf("message %q, want %q", CallRule("", "barcode", "defaults", 0).Message("bc"), want)
	}
}

// Each orm rule (M32.28) rewrites to calls orm exports.
func TestModuleOrmRules(t *testing.T) {
	src := moduleSource(t, "orm")
	for _, r := range moduleOrmRules {
		if !r.Gone() || r.Shape || r.Module != "orm" || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 orm rule removed in 0.32.0", r.ID())
		}
		if CallRule("", "orm", r.Name, r.Arity) != r {
			t.Errorf("%s: not in Rules", r.ID())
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
