// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

package limits

// MaxNestingDepth caps structural nesting for jennifer-tiny, whose goroutine
// stack is a fixed 4 MB (see the Makefile's -stack-size and the TinyGo notes in
// docs/technical/tinygo.md). At the earlier 2 MB the tree-walker overflowed on
// the heaviest shape - a deeply-nested map literal - between depth 96 (survives)
// and 128 (segfaults); the 4 MB stack roughly doubles that floor, so 64 sits far
// below it with ample margin for shape variance, and is still an order of
// magnitude past the point where nesting is a code smell.
//
// Both caps here are the only guard against a stack overflow: TinyGo does not
// reliably trap one, and past the floor a run may panic or go on with corrupted
// values (wrong results, bogus type errors). Never lower -stack-size without
// re-measuring the floors and these caps with it.
const MaxNestingDepth = 64

// MaxCallDepth caps interpreter recursion for jennifer-tiny, whose fixed 4 MB
// stack overflows far sooner than the default binary's growable one. The budget
// counts every major tree-walker recursion step - a method call, a block entry
// (execBlock), and an expression-operand descent (evalExprDeep) - so the cap
// bounds real stack depth regardless of per-frame nesting. A simple recursion
// spends about 3 units per level, so 400 is about 133 simple levels. The stack
// guard (interpreter/stackguard_tiny.go, 3 MB) binds first for heavier frames:
// measured with a 1000-unit budget, it stopped simple recursion at 130 to 150
// levels, a heavy body at 27, and deep literals at the stack edge, each as a
// clean catchable error. Bounds the stack; per-frame value-copy heap is bounded
// separately by MaxCopyChainBytes.
const MaxCallDepth = 400

// MaxCopyChainBytes caps the estimated heap held by the value copies live along
// one call chain on jennifer-tiny - the heap companion to MaxCallDepth. Lower
// than the default binary's because the target's heap is far smaller: at 64 MiB
// a recursion that copies a large value per frame trips the catchable "limit"
// error well before exhausting a constrained host, instead of a fatal,
// uncatchable OOM. See the std-build note for the full rationale and the
// accounting's conservative, crude nature.
const MaxCopyChainBytes = 64 << 20

// MaxRangeElements caps range-literal materialisation for jennifer-tiny, whose
// heap is far smaller than the default binary's. It turns the same otherwise
// uncatchable "makeslice: cap out of range" panic (or an oversized allocation)
// on `0..n` into a positioned, catchable error. It must also fit: TinyGo's own
// allocation failure is fatal, so a cap past the target's heap turns nothing
// into an error. 1<<20 (~1M ints, ~48 MiB of Value, ~66 MB RSS) fits a
// 256 MB router. The caps derived from it (MaxSplitParts, readLines, findAll,
// ml, binary numbers) follow. Larger spans should use the lazy
// `for (def i in 0..n)` form, which allocates nothing. See the std-build note.
const MaxRangeElements = 1 << 20

// MaxChannelCapacity caps a single channel.make buffer on jennifer-tiny, whose
// heap is far smaller than the default binary's, so the ceiling is lower: 1<<18
// elements of a 48-byte Value is ~12 MiB, generous for a constrained target yet
// well below an allocation that would exhaust it. A larger capacity is a catchable
// error. See the std-build note for the full rationale.
const MaxChannelCapacity = 1 << 18

// MaxDecodedNodes caps how many value nodes one decode of untrusted text may
// materialise on jennifer-tiny, shared by the json / xml / toml decoders and the
// yaml converter. Lower than the default binary's because the heap is far
// smaller: at 1<<18 (~262k) nodes the decode peaks at tens of MiB (a node costs
// at most ~200 bytes at the peak), well past any realistic document on a
// constrained target. Exceeding it is a catchable "too many nodes" error. See
// the std-build note.
const MaxDecodedNodes = 1 << 18

// MaxMatrixElements caps how many elements a single `linalg` vector or matrix may
// hold on jennifer-tiny, whose heap is far smaller than the default binary's, so
// the ceiling is lower. Like its std sibling it is enforced at both the
// constructors and the readers, and sized in 48-byte Value cells (a `linalg`
// value is always fully materialised, like a channel buffer): 1<<18 elements is
// ~12 MiB of Value (a 512x512 matrix), matching MaxChannelCapacity's tiny
// budget, generous for a constrained target yet well below an allocation that
// would exhaust it. A larger
// vector or matrix is a catchable error. See the std-build note for the full
// rationale.
const MaxMatrixElements = 1 << 18

// MaxTokens caps how many tokens a single source file lexes into on
// jennifer-tiny, whose heap is far smaller than the default binary's, so the
// ceiling is lower. 1<<18 (~262K tokens, ~18 MiB of Token) matches
// MaxChannelCapacity's tiny budget: generous for the small scripts a constrained
// embedded target runs, yet well below an allocation that would exhaust its heap.
// A larger file is a positioned, catchable lex error. See the std-build note for
// the full rationale (the token-bomb amplification and the preprocessor
// interaction it complements).
const MaxTokens = 1 << 18

// MaxSourceBytes caps a single preprocessor-read source file on jennifer-tiny,
// whose heap is far smaller than the default binary's, so the ceiling is lower:
// 8 MiB is generous for the small scripts a constrained target runs yet well
// below an allocation that would exhaust its heap. See the std-build note for the
// full rationale.
const MaxSourceBytes = 8 << 20

// MaxCaptureBytes caps the text io.capture collects.
const MaxCaptureBytes = 32 << 20

// MaxAllocBytes caps one caller- or wire-sized buffer on jennifer-tiny, whose
// heap is far smaller than the default binary's: 32 MiB (an eighth of the std
// 256 MiB, the scale of MaxSourceBytes) is generous for a constrained target
// yet well below an allocation that would exhaust it. See the std-build note.
const MaxAllocBytes = 32 << 20

// MaxStringBytes caps a string a library builds on jennifer-tiny: the same
// value as MaxAllocBytes, as on the default build. See the std-build note.
const MaxStringBytes = MaxAllocBytes
