// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package regexlib implements Jennifer's `regex` library:
// regular expressions over `string` using Go's `regexp` package
// (RE2 syntax). No backreferences, no lookahead/lookbehind - RE2
// is a documented subset of PCRE.
//
// The library takes patterns as strings (no explicit
// `regex.Pattern` handle) and maintains an internal LRU cache of
// compiled patterns so hot loops get compile-once behaviour
// without user bookkeeping. Cap: 128 entries.
//
// The Go package is named regexlib to avoid colliding with the
// standard `regexp` package it depends on.
package regexlib

import (
	"container/list"
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "regex"

// Value alias keeps signatures short.
type Value = runtime.Value

// -------- Pattern cache --------

// cacheCap bounds the LRU's entry count. Chosen to comfortably cover real
// programs' distinct patterns without unbounded memory growth.
const cacheCap = 128

// cacheInstBudget bounds the LRU's total compiled size in instructions, so
// cacheCap programs near maxProgramSize cannot pile up (128 of 38k
// instructions measured 421 MB). A compiled instruction holds about 90 bytes,
// so MaxAllocBytes / 256 instructions (2^20, ~90 MB; 2^17 on jennifer-tiny) is
// about a third of MaxAllocBytes. Least recently used entries are evicted until
// the cache fits both bounds; the newest entry always stays.
var cacheInstBudget = limits.MaxAllocBytes / 256

// maxProgramSize bounds the compiled size (instruction count) of a single
// pattern. The LRU bounds entry count, not size, and Go's regexp allows a
// program of millions of instructions (~200 MB each) from a short attacker
// pattern, so cacheCap alone let a search feature be driven to many GB. A pattern
// over this is a catchable error. 50000 is far past any real pattern; the whole
// cache is bounded by cacheInstBudget.
var maxProgramSize = 50000

// maxPatternBytes bounds a pattern's length, checked before anything parses
// it. Measuring the program size means parsing and compiling, and that alone
// costs memory and time in proportion to the pattern: a 1 MiB literal took
// about 200 ms and 480 MB of allocation just to be refused by
// maxProgramSize. 32 KiB is far past a hand-written pattern; a generated one
// that needs more (a long word list) is past maxProgramSize anyway.
var maxPatternBytes = 32 << 10

// findAll's result budget in Value cells (48 bytes each). Measured: a
// regex.Match (five fields, a groups list, a groupsNamed map, the index slices)
// holds about 19 cells live, each capture group adds about 1.3 (its list
// element) and a named one about 8 more (its map entry). limits.MaxRangeElements
// cells keep a findAll result near the size of the largest materialised range
// (~768 MiB; ~48 MiB on jennifer-tiny): 838860 matches of a group-less pattern.
const (
	matchCells      = 20
	groupCells      = 2
	namedGroupCells = 6
	maxMatchCells   = int64(limits.MaxRangeElements)
)

// matchBudget is the most matches findAll returns for re.
func matchBudget(re *regexp.Regexp) int64 {
	named := 0
	for _, n := range re.SubexpNames() {
		if n != "" {
			named++
		}
	}
	return maxMatchCells / (matchCells + groupCells*int64(re.NumSubexp()) + namedGroupCells*int64(named))
}

type cacheEntry struct {
	pattern string
	re      *regexp.Regexp
	insts   int // compiled size (programCharge), or an upper bound for a pattern not measured
}

var (
	cacheMu    sync.Mutex
	cacheMap   = map[string]*list.Element{}
	cacheLRU   = list.New() // front = MRU, back = LRU
	cacheInsts int          // sum of the entries' insts
)

// resetCacheForTest clears the LRU between tests so eviction
// behaviour stays deterministic.
func resetCacheForTest() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cacheMap = map[string]*list.Element{}
	cacheLRU = list.New()
	cacheInsts = 0
}

// compilePattern returns a compiled *regexp.Regexp for pattern,
// consulting and updating the LRU cache. Compile errors surface
// with the pattern quoted.
func compilePattern(fnName, pattern string) (*regexp.Regexp, error) {
	cacheMu.Lock()
	if elem, ok := cacheMap[pattern]; ok {
		cacheLRU.MoveToFront(elem)
		re := elem.Value.(*cacheEntry).re
		cacheMu.Unlock()
		return re, nil
	}
	cacheMu.Unlock()
	// Compile outside the lock: a large pattern takes milliseconds to hundreds
	// of them, and every other regex call in the process (spawned handlers
	// included) would wait on it. Two callers missing on the same pattern both
	// compile; the second insert finds the first and keeps it.
	if len(pattern) > maxPatternBytes {
		return nil, limits.Capf("%s: pattern %s is %d bytes, over the limit of %d", fnName, limits.Quote(pattern), len(pattern), maxPatternBytes)
	}
	// Bound the compiled program size before committing. regexp.Compile itself
	// has no instruction cap (only a per-{n} repeat limit), so nested repeats can
	// expand a short pattern into a huge machine; measure via the syntax package
	// (the same parse regexp.Compile does) and reject an oversized one. Only a
	// counted repeat ({n,m}) and a Unicode or case-folded class expand; any other
	// syntax costs at most maxInstPerByte instructions per pattern byte, so a
	// short pattern without them skips the second parse and compile.
	insts := max(len(pattern)*maxInstPerByte, 1)
	if needsSizeCheck(pattern) {
		n, err := checkProgramSize(fnName, pattern)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			insts = n
		}
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid pattern %s: %s", fnName, limits.Quote(pattern), parseProblem(err, pattern))
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if elem, ok := cacheMap[pattern]; ok {
		cacheLRU.MoveToFront(elem)
		return elem.Value.(*cacheEntry).re, nil
	}
	elem := cacheLRU.PushFront(&cacheEntry{pattern: pattern, re: re, insts: insts})
	cacheMap[pattern] = elem
	cacheInsts += insts
	for cacheLRU.Len() > 1 && (cacheLRU.Len() > cacheCap || cacheInsts > cacheInstBudget) {
		oldest := cacheLRU.Back()
		e := oldest.Value.(*cacheEntry)
		cacheLRU.Remove(oldest)
		delete(cacheMap, e.pattern)
		cacheInsts -= e.insts
	}
	return re, nil
}

// maxInstPerByte bounds the instructions per pattern byte of a pattern without
// a counted repeat, with margin: the densest units measured, `()` and
// `(()|())`, compile to 1.5 and 1.3 per byte (TestBraceFreeProgramSize).
const maxInstPerByte = 4

// needsSizeCheck reports whether pattern could compile past maxProgramSize.
func needsSizeCheck(pattern string) bool {
	return strings.IndexByte(pattern, '{') >= 0 || len(pattern)*maxInstPerByte > maxProgramSize ||
		strings.Contains(pattern, `\p`) || strings.Contains(pattern, `\P`) || foldsCase(pattern)
}

// foldsCase reports whether pattern has a flag group with i: `(?i)`, `(?si:`.
func foldsCase(pattern string) bool {
	for {
		_, rest, found := strings.Cut(pattern, "(?")
		if !found {
			return false
		}
		flags := rest[:len(rest)-len(strings.TrimLeft(rest, "imsU-"))]
		if strings.IndexByte(flags, 'i') >= 0 {
			return true
		}
		pattern = rest
	}
}

// runesPerInst is how many class runes weigh as much as one instruction: 4
// bytes each against about 90, held twice (the program and the parse tree).
const runesPerInst = 11

// programCharge is prog's size in instructions, its character classes
// included: an instruction for \pL holds a table of over a thousand runes.
func programCharge(prog *syntax.Prog) int {
	runes := 0
	for i := range prog.Inst {
		runes += len(prog.Inst[i].Rune)
	}
	return len(prog.Inst) + runes/runesPerInst
}

// checkProgramSize parses and compiles pattern through the syntax package (the
// same path regexp.Compile takes: Perl flags, simplify, compile) and rejects a
// program whose size (programCharge) exceeds maxProgramSize, before the full
// regexp machine is built and cached. It returns that size, which the cache's
// budget counts. A parse error here is left to regexp.Compile
// so the one error message is used (the count is then 0).
func checkProgramSize(fnName, pattern string) (int, error) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return 0, nil
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return 0, nil
	}
	if len(prog.Inst) > maxProgramSize {
		return 0, limits.Capf("%s: pattern %s compiles to %d instructions, over the limit of %d", fnName, limits.Quote(pattern), len(prog.Inst), maxProgramSize)
	}
	size := programCharge(prog)
	if size > maxProgramSize {
		return 0, limits.Capf("%s: pattern %s needs memory for %d instructions (its character classes counted), over the limit of %d", fnName, limits.Quote(pattern), size, maxProgramSize)
	}
	return size, nil
}

// parseProblem describes a compile error without repeating the pattern raw:
// Go's message ends with the offending piece verbatim, newlines and all, and
// for a missing ")" that piece is the whole rest of the pattern. The piece is
// quoted (and cut short) only when it is not the whole pattern, which the
// message already names.
func parseProblem(err error, pattern string) string {
	var se *syntax.Error
	if !errors.As(err, &se) {
		return err.Error()
	}
	if se.Expr == "" || se.Expr == pattern {
		return string(se.Code)
	}
	return fmt.Sprintf("%s: %s", se.Code, limits.Quote(se.Expr))
}

// -------- Install --------

func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Match", []types.Field{
		{Name: "text", Type: types.PrimitiveType(types.TypeString)},
		{Name: "start", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "end", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "groups", Type: types.ListType(types.PrimitiveType(types.TypeString))},
		{Name: "groupsNamed", Type: types.MapType(
			types.PrimitiveType(types.TypeString),
			types.PrimitiveType(types.TypeString),
		)},
	})

	in.RegisterNamespaced(LibraryName, "matches", matchesFn)
	in.RegisterNamespacedOwned(LibraryName, "find", findFn)
	in.RegisterNamespacedOwned(LibraryName, "findAll", findAllFn)
	in.RegisterNamespaced(LibraryName, "replace", replaceFn)
	in.RegisterNamespacedOwned(LibraryName, "split", splitFn)
	in.RegisterNamespaced(LibraryName, "escape", escapeFn)
}

// takeStringArg is the boundary check for a positional string.
func takeStringArg(fnName string, args []Value, idx int, role string) (string, error) {
	if args[idx].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Str(), nil
}

// -------- byte -> rune index translation --------

// runeTracker converts ascending byte offsets in s to rune indices in
// amortized O(len(s)) total, by counting runes only over the slice since the
// last offset. A single tracker threaded through all matches of a findAll turns
// an O(N*M) rescan-from-start into O(N). Offsets within and across matches are
// ascending; a rare non-monotonic offset falls back to a full recount.
type runeTracker struct {
	s        string
	lastByte int
	lastRune int
}

func newRuneTracker(s string) *runeTracker { return &runeTracker{s: s} }

func (t *runeTracker) at(off int) int {
	if off <= 0 {
		return 0
	}
	if off < t.lastByte {
		// Non-monotonic (defensive): recount from the start.
		if off >= len(t.s) {
			return utf8.RuneCountInString(t.s)
		}
		return utf8.RuneCountInString(t.s[:off])
	}
	if off > len(t.s) {
		off = len(t.s)
	}
	t.lastRune += utf8.RuneCountInString(t.s[t.lastByte:off])
	t.lastByte = off
	return t.lastRune
}

// -------- Match construction --------

// buildMatch builds a regex.Match Value from a submatch slice
// (parallel to re.SubexpNames()) and the source string.
// submatchIndex is the [start_byte, end_byte, group1_start,
// group1_end, ...] slice from FindStringSubmatchIndex; can be
// nil for no match, in which case a sentinel is returned.
func buildMatch(re *regexp.Regexp, s string, submatch []string, indices []int, tr *runeTracker) Value {
	if submatch == nil || indices == nil {
		return sentinelMatch()
	}
	startByte := indices[0]
	endByte := indices[1]
	startRune := tr.at(startByte)
	endRune := tr.at(endByte)

	// Positional groups. Slot 0 in submatch is the full match;
	// callers see groups 1..N, so skip index 0.
	positional := make([]Value, 0, len(submatch)-1)
	for i := 1; i < len(submatch); i++ {
		positional = append(positional, runtime.StringVal(submatch[i]))
	}

	// Named groups. SubexpNames() returns "" for unnamed slots
	// and the group name for named ones; slot 0 is always "".
	named := make([]runtime.MapEntry, 0)
	names := re.SubexpNames()
	for i := 1; i < len(names); i++ {
		if names[i] == "" {
			continue
		}
		named = append(named, runtime.MapEntry{
			Key:   runtime.StringVal(names[i]),
			Value: runtime.StringVal(submatch[i]),
		})
	}

	return runtime.NamespacedStructVal(LibraryName, "Match", []runtime.StructField{
		{Name: "text", Value: runtime.StringVal(submatch[0])},
		{Name: "start", Value: runtime.IntVal(int64(startRune))},
		{Name: "end", Value: runtime.IntVal(int64(endRune))},
		{Name: "groups", Value: runtime.ListVal(
			types.PrimitiveType(types.TypeString), positional,
		)},
		{Name: "groupsNamed", Value: runtime.MapVal(
			types.PrimitiveType(types.TypeString),
			types.PrimitiveType(types.TypeString),
			named,
		)},
	})
}

// sentinelMatch is the "no match" return of regex.find. Distinct
// from a real match with text="" (an empty capture) because the
// sentinel has start=-1 / end=-1.
func sentinelMatch() Value {
	return runtime.NamespacedStructVal(LibraryName, "Match", []runtime.StructField{
		{Name: "text", Value: runtime.StringVal("")},
		{Name: "start", Value: runtime.IntVal(-1)},
		{Name: "end", Value: runtime.IntVal(-1)},
		{Name: "groups", Value: runtime.ListVal(
			types.PrimitiveType(types.TypeString), nil,
		)},
		{Name: "groupsNamed", Value: runtime.MapVal(
			types.PrimitiveType(types.TypeString),
			types.PrimitiveType(types.TypeString),
			nil,
		)},
	})
}

// -------- Verbs --------

func matchesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("regex.matches expects 2 arguments (pattern, s), got %d", len(args))
	}
	pattern, err := takeStringArg("regex.matches", args, 0, "pattern")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeStringArg("regex.matches", args, 1, "s")
	if err != nil {
		return runtime.Null(), err
	}
	re, err := compilePattern("regex.matches", pattern)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(re.MatchString(s)), nil
}

func findFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("regex.find expects 2 arguments (pattern, s), got %d", len(args))
	}
	pattern, err := takeStringArg("regex.find", args, 0, "pattern")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeStringArg("regex.find", args, 1, "s")
	if err != nil {
		return runtime.Null(), err
	}
	re, err := compilePattern("regex.find", pattern)
	if err != nil {
		return runtime.Null(), err
	}
	// One execution: the submatch strings are slices of s at the returned
	// indices, so there is no need for a second FindStringSubmatch pass.
	indices := re.FindStringSubmatchIndex(s)
	return buildMatch(re, s, submatchFromIndex(s, indices), indices, newRuneTracker(s)), nil
}

// submatchFromIndex reconstructs the FindStringSubmatch string slice from a
// FindStringSubmatchIndex result (a non-participating group, index -1, is "").
func submatchFromIndex(s string, idx []int) []string {
	if idx == nil {
		return nil
	}
	out := make([]string, len(idx)/2)
	for i := range out {
		start, end := idx[2*i], idx[2*i+1]
		if start >= 0 && end >= 0 {
			out[i] = s[start:end]
		}
	}
	return out
}

func findAllFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("regex.findAll expects 2 arguments (pattern, s), got %d", len(args))
	}
	pattern, err := takeStringArg("regex.findAll", args, 0, "pattern")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeStringArg("regex.findAll", args, 1, "s")
	if err != nil {
		return runtime.Null(), err
	}
	re, err := compilePattern("regex.findAll", pattern)
	if err != nil {
		return runtime.Null(), err
	}
	// Bound the match count so an empty-matching pattern on a long input is a
	// catchable error, not a fatal OOM. Asking for one match past the cap also
	// bounds the index slices FindAll builds.
	maxMatches := matchBudget(re)
	allIdx, err := findAllIndex(ctx.Cancel, re, s, int(maxMatches)+1)
	if err != nil {
		return runtime.Null(), err
	}
	if int64(len(allIdx)) > maxMatches {
		return runtime.Null(), limits.Capf("regex.findAll: more than %d matches (the limit for a pattern with %d groups)", maxMatches, re.NumSubexp())
	}
	results := make([]Value, len(allIdx))
	// One tracker for the whole scan: match offsets are ascending, so byte->
	// rune conversion stays amortized O(len(s)) instead of O(matches*len(s)).
	tr := newRuneTracker(s)
	for i := range allIdx {
		results[i] = buildMatch(re, s, submatchFromIndex(s, allIdx[i]), allIdx[i], tr)
	}
	return runtime.ListVal(
		types.NamespacedStructType(LibraryName, "Match"),
		results,
	), nil
}

func replaceFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("regex.replace expects 3 arguments (pattern, s, replacement), got %d", len(args))
	}
	pattern, err := takeStringArg("regex.replace", args, 0, "pattern")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeStringArg("regex.replace", args, 1, "s")
	if err != nil {
		return runtime.Null(), err
	}
	replacement, err := takeStringArg("regex.replace", args, 2, "replacement")
	if err != nil {
		return runtime.Null(), err
	}
	re, err := compilePattern("regex.replace", pattern)
	if err != nil {
		return runtime.Null(), err
	}
	// Bound the result before building it. A capture lies inside its match,
	// so each `$` in the replacement adds at most the match length, giving
	// len(s) - matched + count*len(replacement) + dollars*matched. A first
	// pass that replaces every match with "" counts matches and matched
	// bytes; its output is at most len(s).
	var count, matched int64
	next := matcher(ctx.Cancel, re, s, strings.Contains(replacement, "$"))
	if next == nil {
		re.ReplaceAllStringFunc(s, func(m string) string {
			count++
			matched += int64(len(m))
			return ""
		})
	} else if err := eachMatch(ctx.Cancel, next, s, func(idx []int) bool {
		count++
		matched += int64(idx[1] - idx[0])
		return true
	}); err != nil {
		return runtime.Null(), err
	}
	dollars := int64(strings.Count(replacement, "$"))
	bound, ok := limits.MulInt64(count, int64(len(replacement)))
	if ok {
		var refs int64
		refs, ok = limits.MulInt64(dollars, matched)
		if ok {
			bound, ok = limits.AddInt64(bound, refs)
		}
	}
	if ok {
		bound, ok = limits.AddInt64(bound, int64(len(s))-matched)
	}
	if !ok || bound > limits.MaxStringBytes {
		return runtime.Null(), limits.Capf("regex.replace: result could exceed the %d-byte limit", int64(limits.MaxStringBytes))
	}
	if next == nil {
		return runtime.StringVal(re.ReplaceAllString(s, replacement)), nil
	}
	var out []byte
	end := 0
	if err := eachMatch(ctx.Cancel, next, s, func(idx []int) bool {
		out = append(out, s[end:idx[0]]...)
		out = re.ExpandString(out, replacement, s, idx)
		end = idx[1]
		return true
	}); err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(string(append(out, s[end:]...))), nil
}

func splitFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("regex.split expects 2 arguments (pattern, s), got %d", len(args))
	}
	pattern, err := takeStringArg("regex.split", args, 0, "pattern")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeStringArg("regex.split", args, 1, "s")
	if err != nil {
		return runtime.Null(), err
	}
	re, err := compilePattern("regex.split", pattern)
	if err != nil {
		return runtime.Null(), err
	}
	// One Value per part: cap the count like strings.split. Split(n) stops
	// after n parts, so the index slice is bounded too.
	parts, err := splitParts(ctx.Cancel, re, s, limits.MaxSplitParts+1)
	if err != nil {
		return runtime.Null(), err
	}
	if len(parts) > limits.MaxSplitParts {
		return runtime.Null(), limits.Capf("regex.split: more than %d parts", limits.MaxSplitParts)
	}
	out := make([]Value, len(parts))
	for i, p := range parts {
		out[i] = runtime.StringVal(p)
	}
	return runtime.ListVal(
		types.PrimitiveType(types.TypeString), out,
	), nil
}

// splitParts is re.Split(s, n) (n > 0) that ends with the calling task.
func splitParts(ts *runtime.TaskState, re *regexp.Regexp, s string, n int) ([]string, error) {
	next := matcher(ts, re, s, false)
	if next == nil {
		return re.Split(s, n), nil
	}
	var parts []string
	beg, end := 0, 0
	err := eachMatch(ts, next, s, func(idx []int) bool {
		if len(parts) == n-1 {
			return false
		}
		// An empty match at the start splits nothing off.
		if end = idx[0]; idx[1] != 0 {
			parts = append(parts, s[beg:end])
		}
		beg = idx[1]
		return true
	})
	if end != len(s) {
		parts = append(parts, s[beg:])
	}
	return parts, err
}

// metaBytes are the bytes regexp.QuoteMeta puts a backslash before.
const metaBytes = `\.+*?()|[]{}^$`

// maxEscapeBytes caps regex.escape's result; a test lowers it.
var maxEscapeBytes = limits.MaxStringBytes

func escapeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("regex.escape expects 1 argument (s), got %d", len(args))
	}
	s, err := takeStringArg("regex.escape", args, 0, "s")
	if err != nil {
		return runtime.Null(), err
	}
	if len(s) > maxEscapeBytes/2 { // each byte becomes at most two
		size := len(s)
		for i := 0; i < len(s); i++ {
			if strings.IndexByte(metaBytes, s[i]) >= 0 {
				size++
			}
		}
		if size > maxEscapeBytes {
			return runtime.Null(), limits.Capf("regex.escape: result exceeds the %d-byte limit", maxEscapeBytes)
		}
	}
	return runtime.StringVal(regexp.QuoteMeta(s)), nil
}

// ResetForTest wipes the LRU cache. Exported so the _test package
// can drive it.
func ResetForTest() {
	resetCacheForTest()
}
