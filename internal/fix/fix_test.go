// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/types"
)

// The rule table covers every deprecation L301 reports: each deprecated
// builtin of internal/libsig, each `@deprecated` exported function and each
// field documented as deprecated in the bundled modules. A deprecation with
// no rule must be added here (as a rule, or to the table's exceptions with
// the reason).
func TestRulesCoverDeprecations(t *testing.T) {
	for _, name := range libsig.DeprecatedNames() {
		lib, fn, _ := strings.Cut(name, ".")
		d, _ := libsig.Deprecated(lib, fn)
		if CallRule(lib, "", fn, -1) == nil {
			t.Errorf("deprecated builtin %s (removed in %s) has no fix rule", name, d.Removed)
		}
	}
	files, _ := filepath.Glob("../../modules/*.j")
	if len(files) == 0 {
		t.Fatal("no modules found")
	}
	funcRe := regexp.MustCompile(`^export func ([A-Za-z0-9_]+)\(`)
	structRe := regexp.MustCompile(`^export def struct ([A-Za-z0-9_]+)`)
	fieldRe := regexp.MustCompile(`^\s*\* @field ([A-Za-z0-9_]+) \{[^}]*\} deprecated`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.j") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		stem := strings.TrimSuffix(filepath.Base(f), ".j")
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			field := fieldRe.FindStringSubmatch(l)
			deprecatedFn := strings.HasPrefix(strings.TrimSpace(l), "* @deprecated")
			if field == nil && !deprecatedFn {
				continue
			}
			for _, next := range lines[i+1:] {
				if m := funcRe.FindStringSubmatch(next); m != nil && deprecatedFn {
					n++
					if CallRule("", stem, m[1], -1) == nil {
						t.Errorf("%s: `@deprecated` %s.%s has no fix rule", f, stem, m[1])
					}
					break
				}
				if m := structRe.FindStringSubmatch(next); m != nil && field != nil {
					n++
					if FieldRule(stem, m[1], field[1]) == nil {
						t.Errorf("%s: deprecated field %s.%s.%s has no fix rule", f, stem, m[1], field[1])
					}
					break
				}
				if strings.HasPrefix(next, "export ") || strings.HasPrefix(next, "func ") {
					break
				}
			}
		}
	}
	for _, r := range Rules {
		if r.plan == nil || r.Since == "" || r.Removed == "" || r.To == "" {
			t.Errorf("rule %s is incomplete", r.ID())
		}
		if r.Shape && (r.Old == "" || r.Use == "") {
			t.Errorf("shape rule %s has no lint message", r.ID())
		}
	}
}

// A rule marked Gone names a form this interpreter no longer has: the module
// function is not exported, the struct has no such field, the builtin is not
// in internal/libsig, the call shape fits none of its signatures. A rule not
// Gone names a form that still exists. M31.27 removed what 0.29.0
// deprecated and M33.21 what 0.31.0 did, so every rule of both is Gone.
func TestGoneRulesAreRemoved(t *testing.T) {
	read := func(stem string) string {
		b, err := os.ReadFile("../../modules/" + stem + ".j")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	exists := func(r *Rule) bool {
		switch {
		case r.Field != "":
			src := read(r.Module)
			i := strings.Index(src, "export def struct "+r.Name+" {")
			if i < 0 {
				t.Fatalf("%s: no struct %s in %s.j", r.ID(), r.Name, r.Module)
			}
			body := src[i : i+strings.Index(src[i:], "};")]
			return regexp.MustCompile(`(?m)^\s*` + r.Field + ` as `).MatchString(body)
		case r.Module != "":
			return regexp.MustCompile(`(?m)^export func ` + r.Name + `\(`).MatchString(read(r.Module))
		case r.Shape:
			for _, sig := range libsig.Lookup(r.Lib, r.Name) {
				if sig.Accepts(r.Arity) && !(r.Opts != "" && optionsSlot(sig, r.Arity, r.Lib, r.Opts)) {
					return true
				}
			}
			return false
		}
		return len(libsig.Lookup(r.Lib, r.Name)) > 0
	}
	for _, r := range Rules {
		if !r.Gone() {
			t.Errorf("rule %s is not marked removed (M31.27 and M33.21 removed what 0.29.0 and 0.31.0 deprecated)", r.ID())
		}
		if got := exists(r); got == r.Gone() {
			t.Errorf("rule %s: Gone %v, but the old form exists: %v", r.ID(), r.Gone(), got)
		}
	}
	r := CallRule("decimal", "", "div", 4)
	if want := "`dec.div(a, b, scale, mode)` was removed in 0.30.0; use `dec.divRound(a, b, scale, dec.RoundOptions{mode: ...})`"; r.Message("dec") != want {
		t.Errorf("message %q, want %q", r.Message("dec"), want)
	}
	if want := "`ws.Options.caCert` was removed in 0.30.0; use `tlsOptions.caCert`"; FieldRule("websocket", "Options", "caCert").Message("ws") != want {
		t.Errorf("field message %q", FieldRule("websocket", "Options", "caCert").Message("ws"))
	}
}

// optionsSlot reports whether argument n of sig is the optional options
// struct lib.opts (M32.13), which a shape rule of that count leaves alone.
func optionsSlot(sig libsig.Sig, n int, lib, opts string) bool {
	p, ok := sig.ParamFor(n - 1)
	if !ok || !p.Optional {
		return false
	}
	for _, a := range p.Alts {
		if a.Kind == types.TypeStruct && a.StructNS == lib && a.StructName == opts {
			return true
		}
	}
	return false
}

// Each 0.31.0 rename (M32.13) names a builtin x that takes its options struct
// as the optional last argument, where the removed xWith required it.
func TestLibWithRules(t *testing.T) {
	if len(libWithRules) == 0 {
		t.Fatal("no libWith rules")
	}
	for _, r := range libWithRules {
		if !r.Gone() || r.Shape || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 rename removed in 0.32.0", r.ID())
		}
		to := strings.TrimPrefix(r.To, "{p}.")
		sigs := libsig.Lookup(r.Lib, to)
		if len(sigs) != 1 {
			t.Errorf("%s: %s has %d signatures, want one", r.ID(), to, len(sigs))
			continue
		}
		if n := len(sigs[0].Params); n == 0 || !sigs[0].Params[n-1].Optional {
			t.Errorf("%s -> %s: want an optional last parameter: %s", r.ID(), to, sigs[0].Text)
		}
	}
}
