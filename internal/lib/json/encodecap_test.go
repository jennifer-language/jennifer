// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package jsonlib

import (
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// Indentation repeats per element, so a deep document is capped by the text it
// would write, not by its own size.
func TestEncodeCap(t *testing.T) {
	saved := maxEncodeBytes
	maxEncodeBytes = 5000
	defer func() { maxEncodeBytes = saved }()
	elems := make([]node, 100)
	for i := range elems {
		elems[i] = doctree.Int(1)
	}
	n := doctree.List(elems)
	for range 50 {
		n = doctree.List([]node{n})
	}
	var sb strings.Builder
	var ce *limits.CapError
	if err := encodeNode(&sb, n, true, 0); !errors.As(err, &ce) {
		t.Errorf("pretty: err %v, want a limits.CapError", err)
	}
	if err := encodeNode(&sb, n, false, 0); err != nil {
		t.Errorf("compact: %v", err)
	}
}
