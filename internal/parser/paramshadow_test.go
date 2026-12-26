// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"strings"
	"testing"
)

// A named function's parameter may not share its name with a global (M33.21),
// wherever the global stands; ResolveForLint accepts it, for lint and
// `jennifer fix`. A name bound in a top-level block, or a local of another
// function, is no global.
func TestParamSharingAGlobalsName(t *testing.T) {
	const fn = "func f(n as int, token as string) as string { return $token; }\n"
	for _, src := range []string{
		"def token as string init \"g\";\n" + fn,
		fn + "def token as string init \"g\";\n",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		err = Resolve(p)
		if err == nil || !strings.Contains(err.Error(), `parameter "token" of function "f" shares its name with a top-level variable or constant`) {
			t.Errorf("%q: %v, want the shared name refused", src, err)
		}
		if pe, ok := err.(*ParseError); !ok || pe.Col != 18 {
			t.Errorf("%q: %v is not placed at the parameter", src, err)
		}
		if err := ResolveForLint(p); err != nil {
			t.Errorf("%q: ResolveForLint: %v", src, err)
		}
	}
	for _, src := range []string{
		fn + "if (true) { def token as string init \"b\"; }\n",
		fn + "func g() { def token as string init \"b\"; }\n",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := Resolve(p); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}
