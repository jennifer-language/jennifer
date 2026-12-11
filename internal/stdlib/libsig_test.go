// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package stdlib

import (
	"fmt"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestLibsigCoversInstalledBuiltins keeps the static signature table that
// `jennifer lint` reads (internal/libsig) in lock-step with what InstallAll
// registers: every line parses, every installed builtin has a signature, every
// signature names an installed builtin, every library struct type a signature
// mentions is registered, a line is `owned` exactly when its builtin is
// registered with RegisterNamespacedOwned, and every builtin has a one-line
// summary (M31.21) of the shape checkSummary asks for.
func TestLibsigCoversInstalledBuiltins(t *testing.T) {
	for _, err := range libsig.Errors() {
		t.Error(err)
	}
	in := interpreter.New()
	InstallAll(in)
	installed := map[string]map[string]bool{}
	for k := range in.NSBuiltins {
		if installed[k.NS] == nil {
			installed[k.NS] = map[string]bool{}
		}
		installed[k.NS][k.Name] = true
		if libsig.Lookup(k.NS, k.Name) == nil {
			t.Errorf("no libsig signature for %s.%s", k.NS, k.Name)
		} else if sum := libsig.Summary(k.NS, k.Name); sum == "" {
			t.Errorf("no libsig summary for %s.%s (append ` -- <one line>` to its signature)", k.NS, k.Name)
		} else if msg := checkSummary(sum); msg != "" {
			t.Errorf("libsig summary of %s.%s %s: %q", k.NS, k.Name, msg, sum)
		}
		if in.NSOwned[k] != libsig.Owned(k.NS, k.Name) {
			t.Errorf("%s.%s: RegisterNamespacedOwned %v, libsig `owned` %v", k.NS, k.Name, in.NSOwned[k], libsig.Owned(k.NS, k.Name))
		}
	}
	structs := map[string]bool{}
	for k := range in.NSStructs {
		structs[k.NS+"."+k.Name] = true
	}
	var checkType func(where string, ty parser.Type)
	checkType = func(where string, ty parser.Type) {
		switch ty.Kind {
		case parser.TypeStruct:
			if ty.StructNS != "" && !structs[ty.StructNS+"."+ty.StructName] {
				t.Errorf("%s: unregistered library type %s.%s", where, ty.StructNS, ty.StructName)
			}
		case parser.TypeList, parser.TypeTask, parser.TypeChannel:
			if ty.Element != nil {
				checkType(where, *ty.Element)
			}
		case parser.TypeMap:
			if ty.KeyType != nil {
				checkType(where, *ty.KeyType)
				checkType(where, *ty.ValType)
			}
		}
	}
	for _, lib := range libsig.Libraries() {
		for _, name := range libsig.Names(lib) {
			where := lib + "." + name
			if !installed[lib][name] {
				t.Errorf("libsig lists %s, which InstallAll does not register", where)
			}
			for _, sig := range libsig.Lookup(lib, name) {
				if sig.Owned != libsig.Owned(lib, name) {
					t.Errorf("%s: `owned` on some of its lines only", where)
				}
				for _, p := range sig.Params {
					for _, ty := range p.Alts {
						checkType(where, ty)
					}
				}
				for _, ty := range sig.Ret {
					checkType(where, ty)
				}
			}
		}
	}
}

// maxSummary is the longest summary a builtin may have: one line, short
// enough for a hover or a search result.
const maxSummary = 160

// checkSummary reports what is wrong with a libsig summary, or "": it starts
// with an upper-case letter, ends with a full stop, fits maxSummary, and is
// plain ASCII text without a tab (no typographic dashes or quotes).
func checkSummary(s string) string {
	switch {
	case len(s) > maxSummary:
		return fmt.Sprintf("is longer than %d bytes", maxSummary)
	case s[0] < 'A' || s[0] > 'Z':
		return "does not start with an upper-case letter"
	case !strings.HasSuffix(s, "."):
		return "does not end with a full stop"
	}
	for _, r := range s {
		if r < ' ' || r > '~' {
			return fmt.Sprintf("holds %q (plain ASCII only)", r)
		}
	}
	return ""
}
