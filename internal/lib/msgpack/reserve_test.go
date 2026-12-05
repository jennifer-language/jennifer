// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package msgpacklib

import (
	"bytes"
	"runtime"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
)

// allocated is the number of bytes f allocates.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// Nested containers that each declare the rest of the input pass every
// per-level check; their reservations share one budget, so the decode costs
// about as much as one container of that size, not one per level.
func TestNestedCountsShareOneReservation(t *testing.T) {
	const depth, body = 25, 1 << 16
	caps := doctree.DecodeCaps{Depth: 1000, Nodes: 1 << 21}
	cases := []struct {
		name, msg string
		head      []byte
	}{
		// array32(65536) at each level; the innermost reads the zeros and
		// the next level up finds the input at its end.
		{"array", "unexpected end of input at offset", []byte{0xdd, 0, 1, 0, 0}},
		// map32(32768) {0: <next level>}; the innermost repeats key 0.
		{"map", "duplicate map key 0 at offset", []byte{0xdf, 0, 0, 0x80, 0, 0}},
	}
	for _, c := range cases {
		in := append(bytes.Repeat(c.head, depth), make([]byte, body)...)
		var err *codecError
		n := allocated(func() { _, err = decodeAll(in, caps) })
		if err == nil || err.limit || !bytes.Contains([]byte(err.msg), []byte(c.msg)) {
			t.Fatalf("%s: got %v, want %q", c.name, err, c.msg)
		}
		t.Logf("%s: %d bytes, %dx", c.name, n, n/uint64(len(in)))
		if n > 300*uint64(len(in)) {
			t.Errorf("%s: %d-byte input allocated %d bytes (%dx)", c.name, len(in), n, n/uint64(len(in)))
		}
	}
}
