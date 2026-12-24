// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package tomllib

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// allocated is what fn allocates, in bytes.
func allocated(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// The redefinition state must not hold a copy of the path per line or per
// segment: these documents of 90 and 650 KB used to allocate over 200 MB (and
// 1.3 GB at twice the size).
func TestLongPathsStayLinear(t *testing.T) {
	var header strings.Builder
	header.WriteString("[" + strings.Repeat("a", 50_000) + "]\n")
	for i := range 4000 {
		fmt.Fprintf(&header, "k%d.b=1\n", i)
	}
	seg := strings.Repeat(".a", 800)
	inline := make([]string, 400)
	for i := range inline {
		inline[i] = fmt.Sprintf("k%d%s=1", i, seg)
	}
	for name, src := range map[string]string{
		"header": header.String(),
		"inline": "x={" + strings.Join(inline, ",") + "}\n",
	} {
		var err error
		got := allocated(func() { _, err = decodeToml(src) })
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got > 200<<20 {
			t.Errorf("%s: %d bytes of TOML allocated %d MB", name, len(src), got>>20)
		}
	}
}

// Nested inline tables under dotted keys stop at the depth cap while parsing.
func TestInlineDottedDepth(t *testing.T) {
	key := "a" + strings.Repeat(".a", limits.MaxNestingDepth/2)
	src := "x=" + strings.Repeat("{"+key+"=", 50) + "1" + strings.Repeat("}", 50) + "\n"
	var ce *limits.CapError
	if _, err := decodeToml(src); !errors.As(err, &ce) {
		t.Errorf("err %v, want a limits.CapError", err)
	}
}

func TestEncodeCap(t *testing.T) {
	saved := maxEncodeBytes
	maxEncodeBytes = 5000
	defer func() { maxEncodeBytes = saved }()
	var b strings.Builder
	b.WriteString("[" + strings.Repeat("k", 100) + "]\n")
	for i := range 100 {
		fmt.Fprintf(&b, "t%d={}\n", i)
	}
	n, err := decodeToml(b.String())
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	var ce *limits.CapError
	if err := emitTable(&sb, n, nil, false); !errors.As(err, &ce) {
		t.Errorf("err %v, want a limits.CapError", err)
	}
}
