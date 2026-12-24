// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package regexlib

import (
	"regexp"
	"regexp/syntax"
	"slices"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// One match takes time linear in the input, but a pattern that matches short
// after a long failed attempt (`(?s)<!--.*?-->|<` on "<!--<!--...") reads to
// the end of the input for every match, and package regexp cannot be stopped
// between the matches of a FindAll or ReplaceAll. In a task, a long input is
// therefore scanned one match at a time, so that task.cancel ends the call.

// pollBytes is the input length from which a scan in a task polls for
// cancellation; a shorter one takes a fraction of a second at worst.
const pollBytes = 4096

// findAllIndex is re.FindAllStringSubmatchIndex(s, n) (n > 0) that ends with
// the calling task.
func findAllIndex(ts *runtime.TaskState, re *regexp.Regexp, s string, n int) ([][]int, error) {
	next := matcher(ts, re, s, true)
	if next == nil {
		return re.FindAllStringSubmatchIndex(s, n), nil
	}
	var out [][]int
	err := eachMatch(ts, next, s, func(idx []int) bool {
		out = append(out, idx)
		return len(out) < n
	})
	return out, err
}

// eachMatch calls f with the index slice of every match FindAll would list,
// until f returns false or the task is cancelled. next is the matcher of s.
func eachMatch(ts *runtime.TaskState, next func(pos int) []int, s string, f func(idx []int) bool) error {
	prevEnd := -1
	for pos := 0; pos <= len(s); {
		if ts.Cancelled.Load() {
			return runtime.ErrTaskCancelled()
		}
		idx := next(pos)
		if idx == nil {
			return nil
		}
		accept := true
		if idx[1] == pos {
			// An empty match: not right after the previous match, and the
			// search moves on by a character.
			accept = idx[0] != prevEnd
			_, w := utf8.DecodeRuneInString(s[pos:])
			pos += max(w, 1)
		} else {
			pos = idx[1]
		}
		prevEnd = idx[1]
		if accept && !f(idx) {
			return nil
		}
	}
	return nil
}

// matcher returns the search for the first match in s at or after a position,
// with its groups or without, or nil when package regexp is to scan s in one
// go: outside a task, and for a short input.
//
// Package regexp cannot search from a position, so the rest of the string is
// searched. That is the same unless the pattern looks at what precedes the
// position (`^`, `\b`): such a pattern is searched from the character before,
// by a variant that skips it.
func matcher(ts *runtime.TaskState, re *regexp.Regexp, s string, groups bool) func(pos int) []int {
	if ts == nil || len(s) <= pollBytes {
		return nil
	}
	find := func(s string) []int {
		if groups {
			return re.FindStringSubmatchIndex(s)
		}
		return re.FindStringIndex(s)
	}
	looks, onlyStart := looksBehind(re.String())
	if !looks {
		return func(pos int) []int { return shift(find(s[pos:]), pos) }
	}
	var after *regexp.Regexp
	if !onlyStart {
		if after = skipFirst(re); after == nil {
			return nil
		}
	}
	direct := true
	return func(pos int) []int {
		if pos == 0 {
			return find(s)
		}
		if onlyStart {
			return nil
		}
		_, w := utf8.DecodeLastRuneInString(s[:pos])
		if direct {
			// re itself does when its match does not start with that
			// character, and is faster. Once one does, others will.
			idx := find(s[pos-w:])
			if idx == nil || idx[0] >= w {
				return shift(idx, pos-w)
			}
			direct = false
		}
		idx := after.FindStringSubmatchIndex(s[pos-w:])
		if idx == nil {
			return nil
		}
		// Group 1 is the match itself.
		return shift(idx[2:], pos-w)
	}
}

// shift adds by to the offsets of an index slice (-1 is a group that did not
// take part).
func shift(idx []int, by int) []int {
	for i := range idx {
		if idx[i] >= 0 {
			idx[i] += by
		}
	}
	return idx
}

// skipFirst is re as group 1 of a pattern that matches one character and then,
// as an unanchored search does, the leftmost match after it. It goes through
// the pattern cache; nil if it does not compile (re is close to the size cap,
// or ends in an open \Q).
func skipFirst(re *regexp.Regexp) *regexp.Regexp {
	after, err := compilePattern("regex", `\A(?s:.)(?s:.*?)(`+re.String()+`)`)
	if err != nil || after.NumSubexp() != re.NumSubexp()+1 {
		return nil
	}
	return after
}

// looksBehind reports whether a pattern can test what precedes a match, and
// whether it can match only at the start of the text (it begins with `^` or
// `\A`).
func looksBehind(pattern string) (looks, onlyStart bool) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return true, false
	}
	var walk func(re *syntax.Regexp) bool
	walk = func(re *syntax.Regexp) bool {
		switch re.Op {
		case syntax.OpBeginLine, syntax.OpBeginText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
			return true
		}
		return slices.ContainsFunc(re.Sub, walk)
	}
	first := re
	for (first.Op == syntax.OpConcat || first.Op == syntax.OpCapture) && len(first.Sub) > 0 {
		first = first.Sub[0]
	}
	return walk(re), first.Op == syntax.OpBeginText
}
