// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package stringslib

import (
	"bufio"
	"compress/gzip"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func normalize(t *testing.T, form, s string) string {
	t.Helper()
	v, err := normalizeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal(form), runtime.StringVal(s)})
	if err != nil {
		t.Fatalf("normalize(%q, %q): %v", form, s, err)
	}
	return v.Str()
}

func isNormalized(t *testing.T, form, s string) bool {
	t.Helper()
	v, err := isNormalizedFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal(form), runtime.StringVal(s)})
	if err != nil {
		t.Fatal(err)
	}
	return v.Bool()
}

// The conformance file is the one of the Unicode version Go's tables follow,
// so a Go upgrade that moves unicode.Version fails here until it is replaced.
func TestNormalizationVersion(t *testing.T) {
	if norm.Version != unicode.Version {
		t.Fatalf("norm tables %s, unicode %s", norm.Version, unicode.Version)
	}
	f, err := os.Open("testdata/NormalizationTest.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(z).ReadString('\n')
	if want := "# NormalizationTest-" + unicode.Version + ".txt\n"; line != want {
		t.Fatalf("testdata is %q, want %q", line, want)
	}
}

// TestNormalizationConformance (M32.21): every case of Unicode's
// NormalizationTest.txt, columns c1..c5 with
//
//	NFC:  c2 == toNFC(c1) == toNFC(c2) == toNFC(c3);  c4 == toNFC(c4) == toNFC(c5)
//	NFD:  c3 == toNFD(c1) == toNFD(c2) == toNFD(c3);  c5 == toNFD(c4) == toNFD(c5)
//	NFKC: c4 == toNFKC(c1..c5)
//	NFKD: c5 == toNFKD(c1..c5)
//
// and isNormalized agreeing with normalize for each column. Idempotence is
// the c2 / c3 / c4 / c5 cases: each is its own form's output.
func TestNormalizationConformance(t *testing.T) {
	f, err := os.Open("testdata/NormalizationTest.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	cases := 0
	for sc.Scan() {
		ln := sc.Text()
		if ln == "" || ln[0] == '#' || ln[0] == '@' {
			continue
		}
		fields := strings.Split(ln, ";")
		var c [6]string
		for i := 1; i <= 5; i++ {
			var b strings.Builder
			for _, h := range strings.Fields(fields[i-1]) {
				r, err := strconv.ParseUint(h, 16, 32)
				if err != nil {
					t.Fatalf("%q: %v", ln, err)
				}
				b.WriteRune(rune(r))
			}
			c[i] = b.String()
		}
		check := func(form, want string, from ...int) {
			for _, i := range from {
				if got := normalize(t, form, c[i]); got != want {
					t.Errorf("%s(c%d) of %q = %+q, want %+q", form, i, ln, got, want)
				}
				if got := isNormalized(t, form, c[i]); got != (c[i] == want) {
					t.Errorf("isNormalized(%s, c%d) of %q = %t", form, i, ln, got)
				}
			}
		}
		check("nfc", c[2], 1, 2, 3)
		check("nfc", c[4], 4, 5)
		check("nfd", c[3], 1, 2, 3)
		check("nfd", c[5], 4, 5)
		check("nfkc", c[4], 1, 2, 3, 4, 5)
		check("nfkd", c[5], 1, 2, 3, 4, 5)
		cases++
		if t.Failed() {
			return
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if cases < 19000 {
		t.Fatalf("only %d cases read", cases)
	}
}

// An unknown form and a non-string argument are misuse; "NFC" in capitals is
// not a form name (forms are lower-case, like every other algorithm name).
func TestNormalizeMisuse(t *testing.T) {
	for _, args := range [][]runtime.Value{
		{runtime.StringVal("nfx"), runtime.StringVal("a")},
		{runtime.StringVal("NFC"), runtime.StringVal("a")},
		{runtime.StringVal("nfc"), runtime.IntVal(1)},
		{runtime.StringVal("nfc")},
	} {
		if _, err := normalizeFn(runtime.BuiltinCtx{}, args); err == nil {
			t.Errorf("normalize(%v): want an error", args)
		}
		if _, err := isNormalizedFn(runtime.BuiltinCtx{}, args); err == nil {
			t.Errorf("isNormalized(%v): want an error", args)
		}
	}
	if got := normalize(t, "nfc", "é"); got != "é" {
		t.Errorf("nfc(e + U+0301) = %+q", got)
	}
}

// A compatibility decomposition that would pass the string cap throws
// "limit" while it is built: U+FDFA is 3 bytes and 33 in NFKD.
func TestNormalizeCap(t *testing.T) {
	old := normalCap
	normalCap = 1000
	defer func() { normalCap = old }()
	s := strings.Repeat("\ufdfa", 40) // 120 bytes in, 1320 out
	_, err := normalizeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("nfkd"), runtime.StringVal(s)})
	var capErr *limits.CapError
	if !errors.As(err, &capErr) {
		t.Fatalf("err %v, want a limit error", err)
	}
	if got := normalize(t, "nfc", s); got != s {
		t.Errorf("nfc changed U+FDFA")
	}
}

// TestNormalizeLongMarkRun pins the documented exception for a run of more than
// 30 combining marks: U+034F is inserted after the 30th.
func TestNormalizeLongMarkRun(t *testing.T) {
	marks := func(n int) string { return strings.Repeat("\u0301", n) }
	if s := "a" + marks(30); normalize(t, "nfd", s) != s || !isNormalized(t, "nfd", s) {
		t.Error("a run of 30 marks should stay as it is")
	}
	long := "a" + marks(40)
	want := "a" + marks(30) + "\u034f" + marks(10)
	if got := normalize(t, "nfd", long); got != want {
		t.Errorf("normalize: %+q", got)
	}
	if isNormalized(t, "nfd", long) || !isNormalized(t, "nfd", want) {
		t.Error("isNormalized should ask for the inserted U+034F")
	}
}
