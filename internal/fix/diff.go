// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"fmt"
	"strings"
)

// diffContext is the number of unchanged lines around each hunk.
const diffContext = 3

// UnifiedDiff renders the line diff of a and b in unified format with the
// headers `--- from` and `+++ to`; "" when they are equal. lineBase is added
// to every hunk's line numbers (a snippet's place in its file, less one).
func UnifiedDiff(from, to, a, b string, lineBase int) string {
	if a == b {
		return ""
	}
	al, bl := splitLines(a), splitLines(b)
	ops := diffLines(al, bl)
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", from, to)
	// Group the ops into hunks: runs of changes with up to 2*context equal
	// lines between them.
	i := 0
	for i < len(ops) {
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i == len(ops) {
			break
		}
		start := i - diffContext
		if start < 0 {
			start = 0
		}
		end := i
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == ' ' {
				run++
			}
			if run == len(ops) || run-end > 2*diffContext {
				break
			}
			end = run
		}
		stop := end + diffContext
		if stop > len(ops) {
			stop = len(ops)
		}
		h := ops[start:stop]
		aStart, bStart := h[0].a, h[0].b
		var aN, bN int
		for _, o := range h {
			if o.kind != '+' {
				aN++
			}
			if o.kind != '-' {
				bN++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", hunkRange(aStart+lineBase, aN), hunkRange(bStart+lineBase, bN))
		for _, o := range h {
			line := o.text
			out.WriteByte(o.kind)
			out.WriteString(strings.TrimSuffix(line, "\n"))
			out.WriteByte('\n')
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\\ No newline at end of file\n")
			}
		}
		i = stop
	}
	return out.String()
}

func hunkRange(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if n == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// diffOp is one line of a diff: ' ' kept, '-' removed, '+' added; a and b are
// the 0-based line indexes in each text before this op.
type diffOp struct {
	kind byte
	text string
	a, b int
}

// maxDiffEdits bounds the edits diffLines searches for a shortest script: the
// search keeps the square of that many ints (32 MB at the bound).
const maxDiffEdits = 2000

// diffLines is a line edit script: Myers' O(ND) shortest one, or, past
// maxDiffEdits, one that replaces the lines between the first and the last
// change position by position (replaceLines).
func diffLines(a, b []string) []diffOp {
	n, m := len(a), len(b)
	max := n + m
	if max > maxDiffEdits {
		max = maxDiffEdits
	}
	v := make([]int, 2*max+3)
	at := max + 1 // the index of diagonal 0
	// trace[d] is v's diagonals -d..d before step d, all that step reads.
	var trace [][]int
	for d := 0; d <= max; d++ {
		trace = append(trace, append([]int(nil), v[at-d:at+d+1]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[at+k-1] < v[at+k+1]) {
				x = v[at+k+1]
			} else {
				x = v[at+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[at+k] = x
			if x >= n && y >= m {
				return backtrack(a, b, trace, d)
			}
		}
	}
	return replaceLines(a, b)
}

// replaceLines is the edit script of two texts that differ in many places:
// line i of one is compared with line i of the other after the lines both
// start with and before those both end with, and each run of differing lines
// is replaced as a whole.
func replaceLines(a, b []string) []diffOp {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	post := 0
	for post < len(a)-pre && post < len(b)-pre && a[len(a)-1-post] == b[len(b)-1-post] {
		post++
	}
	ops := make([]diffOp, 0, len(a)+len(b))
	x, y := 0, 0
	keep := func(n int) {
		for ; n > 0; n-- {
			ops = append(ops, diffOp{' ', a[x], x, y})
			x++
			y++
		}
	}
	replace := func(dx, dy int) {
		for ; dx > 0; dx-- {
			ops = append(ops, diffOp{'-', a[x], x, y})
			x++
		}
		for ; dy > 0; dy-- {
			ops = append(ops, diffOp{'+', b[y], x, y})
			y++
		}
	}
	keep(pre)
	endA, endB := len(a)-post, len(b)-post
	for x < endA && y < endB {
		if a[x] == b[y] {
			keep(1)
			continue
		}
		run := 1
		for x+run < endA && y+run < endB && a[x+run] != b[y+run] {
			run++
		}
		replace(run, run)
	}
	replace(endA-x, endB-y)
	keep(post)
	return ops
}

func backtrack(a, b []string, trace [][]int, d int) []diffOp {
	x, y := len(a), len(b)
	var rev []diffOp
	for ; d > 0; d-- {
		v := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && v[d+k-1] < v[d+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[d+prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, diffOp{' ', a[x], x, y})
		}
		if x == prevX {
			y--
			rev = append(rev, diffOp{'+', b[y], x, y})
		} else {
			x--
			rev = append(rev, diffOp{'-', a[x], x, y})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, diffOp{' ', a[x], x, y})
	}
	ops := make([]diffOp, len(rev))
	for i := range rev {
		ops[i] = rev[len(rev)-1-i]
	}
	return ops
}
