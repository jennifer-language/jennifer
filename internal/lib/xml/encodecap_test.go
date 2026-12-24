// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// Indentation repeats per element, so a deep document is capped by the text it
// would write.
func TestEncodeCap(t *testing.T) {
	saved := maxEncodeBytes
	maxEncodeBytes = 5000
	defer func() { maxEncodeBytes = saved }()
	n, derr := decodeXML("<r>" + strings.Repeat("<a>", 50) + strings.Repeat("<b/>", 100) + strings.Repeat("</a>", 50) + "</r>")
	if derr != nil {
		t.Fatal(derr)
	}
	var sb strings.Builder
	var ce *limits.CapError
	if err := encodeNode(&sb, n, true, 0, &outScope{}); !errors.As(err, &ce) {
		t.Errorf("pretty: err %v, want a limits.CapError", err)
	}
	sb.Reset()
	if err := encodeNode(&sb, n, false, 0, &outScope{}); err != nil {
		t.Errorf("compact: %v", err)
	}
}
