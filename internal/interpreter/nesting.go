// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// Value nesting is bounded where values are built (M28.37). Every walk over a
// value - DeepCopy, Equal, findImpostorStruct, stampDeclaredType,
// Display, the format encoders - recurses once per nesting level, so a value
// nested without bound (`$n = N{kids: [$n]}` in a loop) overran the stack: on
// jennifer-tiny's fixed 4 MB stack at a few thousand levels, silently
// corrupting memory (a nil dereference, "slice out of range", "close of closed
// channel" from a clobbered channel), and on the default binary's growable
// stack eventually as Go's fatal stack overflow. Neither was catchable.
//
// Unbounded nesting needs a recursive type, and only a struct or enum type can
// be recursive, so every level past the static depth of a declared type is
// added by an interpreter store: a list / map / struct / enum literal, or an
// index / field / append write. Those check that the value they build stays
// within limits.MaxNestingDepth container levels (1000, 64 on jennifer-tiny)
// and raise a catchable "limit" error otherwise, the cap the json / xml / toml
// decoders and encoders already apply. A library builtin adds at most the
// static nesting of its result type on top, so every value a walk meets is at
// most about MaxNestingDepth deep. An opaque object counts too when it holds
// values of the program (runtime.NativeNester): heap.push checks the cap for
// the heap it returns. A literal caches the height it measured
// (Value.nest), so wrapping a value again and again - a tree built by moving
// the accumulator into each new node - costs O(1) per level, not a walk.

// literalChild folds one element, key or field value of a literal into *h, the
// deepest so far, and returns the catchable "limit" error, positioned at node,
// when the literal would nest past limits.MaxNestingDepth. The literal then
// caches its height, *h + 1, in Value.nest.
func literalChild(v *runtime.Value, node parser.Node, h *int) error {
	c := runtime.NestHeight(v, limits.MaxNestingDepth-1)
	if c > limits.MaxNestingDepth-1 {
		file, line, col := posFor(node)
		return nestingLimitError(file, line, col)
	}
	*h = max(*h, c)
	return nil
}

// checkNesting returns the catchable "limit" error, positioned at node, when v
// stored `levels` containers below the root of the value being written (the
// step count for an lvalue write) would nest the result past
// limits.MaxNestingDepth; nil otherwise. The root's other branches were within
// the cap already. The writer clears the cached height of every container
// along the path (clearNestPath).
func checkNesting(levels int, v *runtime.Value, node parser.Node) error {
	budget := limits.MaxNestingDepth - levels
	if runtime.NestHeight(v, budget) <= budget {
		return nil
	}
	file, line, col := posFor(node)
	return nestingLimitError(file, line, col)
}

// nestingLimitError is the "limit" error for a value built past the nesting cap.
func nestingLimitError(file string, line, col int) *runtime.RuntimeError {
	return &runtime.RuntimeError{
		Kind: "limit",
		Msg:  fmt.Sprintf("value nests deeper than the %d-level limit", limits.MaxNestingDepth),
		File: file, Line: line, Col: col,
	}
}
