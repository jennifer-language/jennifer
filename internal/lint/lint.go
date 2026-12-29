// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package lint reports patterns in Jennifer source that are compile-legal
// but stylistically or semantically suspect. It sits between `jennifer fmt`
// (which normalises lexical shape) and the parser (which rejects the
// outright illegal): the linter's slot is "the code parses, it runs, and
// something about it is still worth flagging."
//
// Each check has a stable ID (L001, L002, ...) so suppression comments and
// project configuration are portable and greppable. The public entry point
// is Check; the CLI (cmd/jennifer/lint.go) wraps it with file I/O and
// output-format rendering.
package lint

import "sort"

// Severity ranks a finding. The CLI's exit code is driven by whether any
// finding lands at or above a severity floor (see SeverityFloor).
type Severity int

const (
	// SeverityInfo is advisory - style thresholds a reader may reasonably
	// disagree with (method length, nesting depth). Below the exit-code
	// floor by default, so an info-only run still exits 0.
	SeverityInfo Severity = iota
	// SeverityWarning is the default for correctness-adjacent findings
	// (dead code, empty catch, non-Error throw, constant conditions).
	SeverityWarning
	// SeverityError marks findings that are unambiguously wrong: the L0nn
	// source errors and L122, a program `run` refuses at load.
	SeverityError
)

// String renders the severity as it appears in diagnostics and the JSON
// output shape.
func (s Severity) String() string {
	switch s {
	case SeverityInfo:
		return "info"
	case SeverityWarning:
		return "warning"
	case SeverityError:
		return "error"
	default:
		return "unknown"
	}
}

// SeverityFloor is the exit-code threshold: a run with findings at or above
// this severity exits 1, otherwise 0. Fixed at Warning for v1 (info-level
// style findings are reported but don't fail a build), mirroring the
// gofmt -l / shellcheck triaging shape.
const SeverityFloor = SeverityWarning

// Diagnostic is one finding. The field set matches the --format=json shape
// documented for the CLI: {id, file, line, col, message, severity}.
type Diagnostic struct {
	ID       string   // stable check ID, e.g. "L002"
	File     string   // source file the finding is in
	Line     int      // 1-based line
	Col      int      // 1-based column (rune-counted, matching the lexer)
	Message  string   // human-readable description
	Severity Severity // drives exit code and rendering
}

// check is the internal registry entry for one lint rule. desc feeds the
// help/catalog; run walks the program and appends diagnostics. IDs are grouped
// by concern: L0nn source errors (the file doesn't parse, or a directive is
// bad), L1nn correctness, L2nn complexity/style, L3nn API lifecycle. selectable
// is false for the L0nn source errors - they are always active and produced by
// the pipeline / suppression pass, so they can't be turned off with --checks.
type check struct {
	id         string
	desc       string
	severity   Severity
	selectable bool
	run        func(c *checkCtx)
}

// registry lists every check in ID order. A check with a nil run is either a
// source error (L0nn, produced outside the AST walk).
//
// It is populated in init() rather than as a var initializer: the check
// functions transitively reference severityOf, which reads registry, and Go's
// variable-initialization-cycle analysis rejects that even though nothing runs
// at init. An init() body is exempt from that analysis.
var registry []check

func init() {
	registry = []check{
		// L0nn - source errors: always active, not user-selectable.
		{id: "L001", desc: "lex-error: the source could not be tokenized", severity: SeverityError, run: nil},
		{id: "L002", desc: "parse-error: the source could not be parsed", severity: SeverityError, run: nil},
		{id: "L003", desc: "preproc-error: an include could not be spliced", severity: SeverityError, run: nil},
		{id: "L004", desc: "invalid-directive: a malformed or unknown-ID lint-disable comment", severity: SeverityError, run: nil},
		// L1nn - correctness / bug-risk.
		{id: "L101", desc: "unused-local: a local binding that is never referenced", severity: SeverityWarning, selectable: true, run: checkUnusedLocal},
		{id: "L102", desc: "dead-code-after-terminator: statements after return/throw/exit/break/continue", severity: SeverityWarning, selectable: true, run: checkDeadCode},
		{id: "L103", desc: "empty-catch: a catch block with no body", severity: SeverityWarning, selectable: true, run: checkEmptyCatch},
		{id: "L104", desc: "throw-non-error: a throw whose value is not statically an Error", severity: SeverityWarning, selectable: true, run: checkThrowNonError},
		{id: "L105", desc: "constant-condition: a statically constant if/while condition", severity: SeverityWarning, selectable: true, run: checkConstantCondition},
		{id: "L106", desc: "unused-import: a `use` / `import` whose namespace is never referenced", severity: SeverityWarning, selectable: true, run: checkUnusedImport},
		{id: "L107", desc: "undefined-call: an unqualified call to a name that is not a defined function", severity: SeverityWarning, selectable: true, run: checkUndefinedCall},
		{id: "L108", desc: "undefined-name: an unqualified bare name (a constant, or a function used as a value) that is not defined", severity: SeverityWarning, selectable: true, run: checkUndefinedConstant},
		{id: "L109", desc: "call-arity: a call to a same-file function, imported-module function, or library builtin with the wrong argument count", severity: SeverityWarning, selectable: true, run: checkCallArity},
		{id: "L110", desc: "argument-type: a call argument whose static type differs from the parameter's (same-file, imported-module, or library builtin)", severity: SeverityWarning, selectable: true, run: checkArgTypes},
		{id: "L111", desc: "binding-type: a value whose static type differs from the declared type of the variable, field, or element it is stored in", severity: SeverityWarning, selectable: true, run: checkBindingTypes},
		{id: "L112", desc: "undeclared-namespace: a `ns.name` reference whose namespace has no `use` / `import`", severity: SeverityWarning, selectable: true, run: checkUndeclaredNamespace},
		{id: "L113", desc: "struct-literal-fields: a same-file or imported-module struct / enum-variant literal with an unknown or missing field", severity: SeverityWarning, selectable: true, run: checkStructLitFields},
		{id: "L114", desc: "unknown-member: a `ns.name` naming a function, constant, or type its library does not register or its imported module does not export", severity: SeverityWarning, selectable: true, run: checkUnknownMember},
		{id: "L115", desc: "unknown-library: a `use NAME;` naming a library that does not exist", severity: SeverityWarning, selectable: true, run: checkUnknownLibrary},
		{id: "L116", desc: "literal-interpolation-slot: a `{expr}` string slot holding only a literal (`[\"{\", \"}\"]` is one string with the slot `\", \"`, not two)", severity: SeverityWarning, selectable: true, run: checkLiteralInterpSlot},
		{id: "L117", desc: "printf-format: a string-literal `io.printf` / `sprintf` / `eprintf` format that printf would refuse (a malformed verb or modifier, a verb count other than the value count, a value of a static type its verb does not take)", severity: SeverityWarning, selectable: true, run: checkPrintfFormat},
		{id: "L118", desc: "missing-return-type: an exported function that declares no return type (`func f(...) as T`); info, so a gate keeps passing while a module or deck is typed", severity: SeverityInfo, selectable: true, run: checkMissingReturnType},
		{id: "L119", desc: "return-tag: a function whose docblock `@return {type}` names another type than its declared return type", severity: SeverityWarning, selectable: true, run: checkReturnTag},
		{id: "L120", desc: "no-effect: an expression statement that is only a name or a literal (`math.sqrt;` where a call was meant, `$x;`), which can neither change anything nor throw", severity: SeverityWarning, selectable: true, run: checkNoEffect},
		{id: "L121", desc: "unknown-type: a bare type name in a declaration that names no struct or enum of the file or what it includes (often a module's struct written without its alias)", severity: SeverityWarning, selectable: true, run: checkUnknownType},
		{id: "L122", desc: "default-cycle: a struct or enum variant field whose default builds itself without end (a literal in it leaves out a field whose default leads back); `run` refuses the program at load", severity: SeverityError, selectable: true, run: checkDefaultCycle},
		{id: "L123", desc: "unknown-field: a field access `$v.f` where `$v`'s static type is a struct lint knows and it has no field `f` (`run` throws there)", severity: SeverityWarning, selectable: true, run: checkFieldAccess},
		{id: "L124", desc: "insecure-opt-out: an option that turns a security check off, an `allowInsecure...` field or `skipVerify`, set to a literal `true` in a struct literal or by assignment; info, so every opt-out is visible in review (a value computed at run time is not reported)", severity: SeverityInfo, selectable: true, run: checkInsecureOptOut},
		{id: "L125", desc: "null-call: a call `$f(...)` / `$x.cb(...)` through a func that may be null (a func field declared `init null` or set to null in the file; a func variable with no or a null initializer, or assigned null) on a path no `!= null` test, early return / throw or guarded copy covers, followed within one function; `run` throws \"runtime\" there", severity: SeverityWarning, selectable: true, run: checkNullCall},
		{id: "L126", desc: "generic-use: a generic function whose body does with a value of a type parameter what its constraint does not allow, or a call of one with type arguments it does not take or need; `run` refuses the program at load", severity: SeverityError, selectable: true, run: checkGenericUse},
		{id: "L127", desc: "bidi-control: a Unicode bidirectional control character (U+202A to U+202E, U+2066 to U+2069, U+200E, U+200F, U+061C) in the source, a comment and a string included: it is invisible and can make a line display in another order than it runs in", severity: SeverityWarning, selectable: true, run: checkBidiControl},
		// L2nn - complexity & style.
		{id: "L201", desc: "function-too-long: function body exceeds the statement-count threshold", severity: SeverityInfo, selectable: true, run: checkMethodTooLong},
		{id: "L202", desc: "nesting-too-deep: block nesting exceeds the depth threshold", severity: SeverityInfo, selectable: true, run: checkNestingTooDeep},
		{id: "L203", desc: "line-too-long: a source line exceeds the column limit", severity: SeverityInfo, selectable: true, run: checkLineTooLong},
		{id: "L204", desc: "interpolation-slot-too-complex: a call or other non-trivial expression inside a `{expr}` string slot", severity: SeverityInfo, selectable: true, run: checkInterpSlotComplexity},
		{id: "L205", desc: "accumulator-parameter: a function that takes, mutates, and returns a list/map parameter, or grows a struct/bytes one with `[] =` (an O(n^2) copy-in / copy-out accumulator; not reported when every call in the file is `$v = f($v, ...)` on a method local outside a `try`, or passes a constant literal), or copies a parameter into a local, grows that, and returns it (O(n^2) however it is called)", severity: SeverityInfo, selectable: true, run: checkAccumulatorParam},
		// L3nn - API lifecycle.
		{id: "L301", desc: "deprecation: a call to a builtin marked deprecated in internal/libsig or to a module function whose docblock carries `@deprecated` (its text is the message), or a field of a bundled module's struct or a call shape the `jennifer fix` rule table marks deprecated and not yet removed, with what to use instead and the release that removes it; info until the removal, so a gate keeps passing while code migrates", severity: SeverityInfo, selectable: true, run: checkDeprecated},
		{id: "L302", desc: "removed-api: a call to a builtin removed in internal/libsig, an import of a module removed from the bundle or a call to a removed function of a bundled module, or a removed call shape (`io.printf` / `sprintf` / `eprintf` with one non-string value, `lists.range(a, b)`, `convert.toString(n, radix)`; from 0.29.0 the trailing timeouts of `net`, the positional interval of `fs.watch` and options map of `os.spawn`, the positional caps of `compress.unpack` / `images.decode`, the two-argument `xml.decode`, a literal `\"tgz\"`, `\"rsa-sha*\"` or `sql` driver alias, a `string` password, the pin-only `gpio` calls, the chained `ml` hyper-parameters, `convert.toInt` on a float; from 0.30.0 the forms of the `jennifer fix` rule table: module functions, struct fields, `channel.len` and the trailing tuning arguments of `net.readAll`, `compress`, `images`, `decimal`; from 0.32.0 the names, fields and call shapes 0.31.0 deprecated, and a function parameter that shares a global's name), with what to use instead", severity: SeverityWarning, selectable: true, run: checkRemoved},
		{id: "L303", desc: "invalid-requirement-header: a malformed / duplicate / unknown `# pragma-jennifer-*` directive", severity: SeverityWarning, selectable: true, run: checkRequirementHeader},
		{id: "L304", desc: "misplaced-requirement-header: a `# pragma-jennifer-*` line after the first statement, where it is no part of the header; `run` refuses the file at load", severity: SeverityError, selectable: true, run: checkMisplacedPragma},
	}
}

// KnownIDs returns every registered ID in ID order - used to validate IDs in
// directives and config.
func KnownIDs() []string {
	ids := make([]string, len(registry))
	for i, c := range registry {
		ids[i] = c.id
	}
	sort.Strings(ids)
	return ids
}

// isKnownID reports whether id names a registered check or source error.
func isKnownID(id string) bool {
	for _, c := range registry {
		if c.id == id {
			return true
		}
	}
	return false
}

// isSelectable reports whether id names a check that --checks / .jennifer-lint
// may enable or exclude (the L0nn source errors are always on).
func isSelectable(id string) bool {
	for _, c := range registry {
		if c.id == id {
			return c.selectable
		}
	}
	return false
}

// selectableIDs returns the IDs that participate in --checks selection (every
// check except the always-on L0nn source errors).
func selectableIDs() []string {
	var ids []string
	for _, c := range registry {
		if c.selectable {
			ids = append(ids, c.id)
		}
	}
	sort.Strings(ids)
	return ids
}

// Catalog returns each check's ID, description, and default severity for
// help output. Order is stable (registry order).
func Catalog() []struct {
	ID       string
	Desc     string
	Severity Severity
} {
	out := make([]struct {
		ID       string
		Desc     string
		Severity Severity
	}, len(registry))
	for i, c := range registry {
		out[i].ID = c.id
		out[i].Desc = c.desc
		out[i].Severity = c.severity
	}
	return out
}
