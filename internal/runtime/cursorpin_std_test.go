// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package runtime

import (
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

// The table keeps long strings no longer than a collection or two.
func TestRuneCursorDropsLongStrings(t *testing.T) {
	heap := func() uint64 {
		var m goruntime.MemStats
		goruntime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	goruntime.GC()
	before := heap()
	const size, count = 1 << 20, 48
	for i := 0; i < count; i++ {
		RuneOffset(strings.Repeat("abcdefgé", size/9), 1000)
	}
	held := uint64(0)
	for try := 0; try < 50; try++ { // the sweep runs beside the collector
		goruntime.GC()
		if held = heap() - min(before, heap()); held < 4*size {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%d MiB still held after %d strings of 1 MiB", held>>20, count)
}

// The sweep takes only long strings, and one noted after it is swept again.
func TestRuneCursorSweep(t *testing.T) {
	short, long := strings.Repeat("éa", 1000), strings.Repeat("éa", maxPinnedBytes/3+1)
	for round := 0; round < 3; round++ {
		RuneOffset(short, 1500)
		RuneOffset(long, 1500)
		sweepCursors()
		if hit, _ := cursorState(short); !hit {
			t.Fatalf("round %d: the short string lost its cursor", round)
		}
		if hit, _ := cursorState(long); hit {
			t.Fatalf("round %d: the long string kept its cursor", round)
		}
	}
}

// Strings at addresses used before by others keep getting exact offsets, with
// collections in between.
func TestRuneCursorAddressReuse(t *testing.T) {
	for i := 0; i < 3000; i++ {
		s := strings.Repeat([]string{"éa", "aé"}[i%2], 200)
		for _, r := range []int{131, 257, 100} {
			b, _ := RuneOffset(s, r)
			if wb, _ := naiveRuneOffset(s, r); b != wb {
				t.Fatalf("round %d: rune %d at %d, want %d", i, r, b, wb)
			}
		}
		if i%100 == 0 {
			goruntime.GC()
		}
	}
}

// Positions in a string and in what it grows into in place are independent.
func TestRuneCursorGrowingString(t *testing.T) {
	v := grown(strings.Repeat("éa", 200))
	for i := 0; i < 200; i++ {
		v = AppendStr(v, StringVal("ü-"))
		s := v.Str()
		for _, r := range []int{v.RuneLen() - 1, 300, v.RuneLen()} {
			b, _ := RuneOffset(s, r)
			if wb, _ := naiveRuneOffset(s, r); b != wb {
				t.Fatalf("append %d: rune %d at %d, want %d", i, r, b, wb)
			}
		}
	}
}
