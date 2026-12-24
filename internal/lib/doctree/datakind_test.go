// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"math"
	"testing"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// A document's value that no Jennifer value holds is a data error, the
// library's kind; the wrong accessor for a node is misuse.
func TestAccessorErrorKinds(t *testing.T) {
	l := &Lib{Name: "doc", AsTime: func(n Node) (stdtime.Time, error) { return stdtime.Parse(stdtime.RFC3339, n.Str()) }}
	inf, late := Float(math.Inf(1)), Datetime("3000-01-01T00:00:00Z", 0)
	type accessor = func(string, []runtime.Value) (runtime.Value, error)
	for _, c := range []struct {
		name string
		fn   accessor
		n    Node
		kind string
	}{
		{"asFloat of inf", l.asFloat, inf, "doc"},
		{"asFloats of nan", l.asFloats, List([]Node{Float(math.NaN())}), "doc"},
		{"asDecimal of inf", l.asDecimal, inf, "doc"},
		{"asDatetime past the range", l.asDatetime, late, "doc"},
		{"asDatetime of a float", l.asDatetime, inf, ""},
		{"asFloat of a datetime", l.asFloat, late, ""},
	} {
		_, err := c.fn("doc.fn", []runtime.Value{l.Wrap(c.n)})
		if err == nil {
			t.Errorf("%s: no error", c.name)
		} else if got := dataerr.KindOf(err); got != c.kind {
			t.Errorf("%s: %v: kind %q, want %q", c.name, err, got, c.kind)
		}
	}
}
