// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package regexlib

import (
	"regexp"
	"regexp/syntax"
	goruntime "runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestBraceFreeProgramSize backs needsSizeCheck: patterns built from dense
// brace-free units compile to at most maxInstPerByte instructions per byte.
func TestBraceFreeProgramSize(t *testing.T) {
	units := []string{
		"|", "()", "(?:)*", "a*", "(a|)", `\b`, "[^a]", ".", "(?i)k", "x?",
		"(|)*", "()*?", "(?:a*)*", "(()|())", "a+?", "^$", `\pL`, "[[:alpha:]]",
		"(?s).", "(?U)a*", "é", "[a-zä]",
	}
	for _, u := range units {
		p := strings.Repeat(u, 2000/len(u))
		re, err := syntax.Parse(p, syntax.Perl)
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		prog, err := syntax.Compile(re.Simplify())
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		ratio := float64(len(prog.Inst)) / float64(len(p))
		if ratio > maxInstPerByte {
			t.Errorf("unit %q: %.2f instructions per byte, over %d", u, ratio, maxInstPerByte)
		}
	}
}

// TestCompileMissSingleParse: a cache miss on a short brace-free pattern
// costs about one regexp.Compile: checkProgramSize does not parse and compile
// it a second time (about twice the allocations).
func TestCompileMissSingleParse(t *testing.T) {
	const pattern = `^([a-z0-9._%+-]+)@([a-z0-9-]+(?:\.[a-z0-9-]+)*)\.([a-z]+)$`
	base := testing.AllocsPerRun(20, func() {
		if _, err := regexp.Compile(pattern); err != nil {
			t.Fatal(err)
		}
	})
	miss := testing.AllocsPerRun(20, func() {
		resetCacheForTest()
		if _, err := compilePattern("t", pattern); err != nil {
			t.Fatal(err)
		}
	})
	if miss > base*1.3 {
		t.Fatalf("cache miss: %.0f allocs, regexp.Compile alone %.0f", miss, base)
	}
}

// TestSplitPartCap: split refuses more than limits.MaxSplitParts parts.
func TestSplitPartCap(t *testing.T) {
	resetCacheForTest()
	s := strings.Repeat(",", limits.MaxSplitParts)
	if _, err := callRegex("split", ",", s); err == nil || !strings.Contains(err.Error(), "regex.split: more than") {
		t.Fatalf("got %v", err)
	}
	v, err := callRegex("split", ",", s[1:])
	if err != nil || len(v.List()) != limits.MaxSplitParts {
		t.Fatalf("at the cap: %v, %d parts", err, len(v.List()))
	}
}

// liveHeap is the heap in use after a collection.
func liveHeap() uint64 {
	var m goruntime.MemStats
	goruntime.GC()
	goruntime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestClassHeavyPatterns: a pattern is charged for its class tables, so the
// budget bounds memory.
func TestClassHeavyPatterns(t *testing.T) {
	for _, u := range []string{`\pL`, `\PL`, `[\pL\pN]`, `(?i)[À-ʯ]`, `(?i:k)`} {
		p := strings.Repeat(u, 200)
		if !needsSizeCheck(p) {
			t.Errorf("%q is not measured", u)
			continue
		}
		charge, err := checkProgramSize("t", p)
		if err != nil {
			t.Fatal(err)
		}
		before := liveHeap()
		re := regexp.MustCompile(p)
		perInst := (float64(liveHeap()) - float64(before)) / float64(charge)
		goruntime.KeepAlive(re)
		if perInst > 400 {
			t.Errorf("%q: %.0f bytes live per charged instruction", u, perInst)
		}
	}
	if _, err := compilePattern("t", strings.Repeat(`\pL`, 10900)); dataerr.KindOf(err) != "limit" {
		t.Errorf("10900 letter classes: %v, want kind limit", err)
	}
	for _, p := range []string{`(?:a|b)i`, `(?P<i>x)`, `(?s).i`, `(?-s:i)`, `a(?`} {
		if needsSizeCheck(p) {
			t.Errorf("%q is measured", p)
		}
	}
}

// TestEscapeCap: a result over the cap is refused, one at the cap is not.
func TestEscapeCap(t *testing.T) {
	saved := maxEscapeBytes
	maxEscapeBytes = 10
	defer func() { maxEscapeBytes = saved }()
	for s, ok := range map[string]bool{".....": true, "aaaaaaaa.": true, "aaaaaaaaa.": false, "......": false} {
		_, err := escapeFn(runtime.BuiltinCtx{}, []Value{runtime.StringVal(s)})
		if (err == nil) != ok {
			t.Errorf("escape(%q): %v", s, err)
		}
	}
	for b := 0; b < 128; b++ {
		if s := string(rune(b)); (len(regexp.QuoteMeta(s)) == 2) != (strings.Contains(metaBytes, s)) {
			t.Errorf("metaBytes disagrees with QuoteMeta on %q", s)
		}
	}
}
