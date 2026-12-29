// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/types"
)

// Node is the root interface for all AST nodes. Pos returns the source line/col
// a diagnostic about the node points at (for an operator or postfix node that is
// its operator or its left operand, not always its first character); Filename
// returns the source file (or "" if unknown).
//
// Start and End delimit the node's source text, the half-open range
// [Start, End): Start is its first character, End the position just past its
// last token (a statement's `;`, a block's or a function's closing `}`). Both
// count like Pos: 1-based lines, columns in runes. A parenthesized expression's
// range includes its parentheses. A node the parser did not build from source
// (a PreEval) has an empty range at Pos.
type Node interface {
	Pos() (line, col int)
	Start() (line, col int)
	End() (line, col int)
	Filename() string
	astNode()
}

type Stmt interface {
	Node
	stmtNode()
}

type Expr interface {
	Node
	exprNode()
}

// pos carries source position; embedded into every node. Line / Col is the
// diagnostic anchor (Pos); the int32 pairs are the node's source range (Start,
// End), zero until the parser sets them. Four int32s keep the range to the
// size of two ints per node.
type pos struct {
	File string
	Line int
	Col  int

	startLine, startCol int32
	endLine, endCol     int32
}

func (p pos) Pos() (int, int)  { return p.Line, p.Col }
func (p pos) Filename() string { return p.File }
func (p pos) astNode()         {}

// Start is the first character of the node's source text; Pos when unset.
func (p pos) Start() (int, int) {
	if p.startLine == 0 {
		return p.Line, p.Col
	}
	return int(p.startLine), int(p.startCol)
}

// End is the position just past the node's last token; Pos when unset.
func (p pos) End() (int, int) {
	if p.endLine == 0 {
		return p.Line, p.Col
	}
	return int(p.endLine), int(p.endCol)
}

func (p *pos) setStart(line, col int) { p.startLine, p.startCol = clamp32(line), clamp32(col) }
func (p *pos) setEnd(line, col int)   { p.endLine, p.endCol = clamp32(line), clamp32(col) }
func (p *pos) hasEnd() bool           { return p.endLine != 0 }

// clamp32 narrows a line or column to int32, saturating: no source the
// interpreter accepts comes near the limit.
func clamp32(n int) int32 {
	if n > 1<<31-1 {
		return 1<<31 - 1
	}
	return int32(n)
}

// The type descriptors live in internal/types (M32.3). These aliases keep the
// parser's own code and the AST fields spelled as before.
type (
	TypeKind = types.TypeKind
	Type     = types.Type
	FuncSig  = types.FuncSig
)

const (
	TypeInvalid = types.TypeInvalid
	TypeInt     = types.TypeInt
	TypeFloat   = types.TypeFloat
	TypeString  = types.TypeString
	TypeBool    = types.TypeBool
	TypeNull    = types.TypeNull
	TypeBytes   = types.TypeBytes
	TypeList    = types.TypeList
	TypeMap     = types.TypeMap
	TypeStruct  = types.TypeStruct
	TypeTask    = types.TypeTask
	TypeFunc    = types.TypeFunc
	TypeChannel = types.TypeChannel
	TypeVar     = types.TypeVar
)

var (
	PrimitiveType        = types.PrimitiveType
	ListType             = types.ListType
	MapType              = types.MapType
	StructType           = types.StructType
	TaskType             = types.TaskType
	ChannelType          = types.ChannelType
	NamespacedStructType = types.NamespacedStructType
)

// ---- Top-level program ----

type Program struct {
	pos
	Imports       []*ImportStmt       // `use LIB;` library imports
	ModuleImports []*ModuleImportStmt // `import "path.j" [as NAME];` module imports
	Methods       []*MethodDef
	Structs       []*StructDef // top-level `def struct Name { ... };` declarations
	Enums         []*EnumDef   // top-level `def enum Name { Variant ..., ... };` declarations
	// PendingEnumMatches lists every `match` whose arms the resolver rewrote
	// into variant patterns without being able to validate them - the subject's
	// enum lives in an imported module. Populated by Resolve(); the interpreter
	// validates each one (variant names, duplicate coverage, exhaustiveness)
	// after the modules are loaded. See MatchStmt.EnumType.
	PendingEnumMatches []*MatchStmt
	TopLevel           []Stmt // top-level statements executed in source order after method hoisting
	// Number of slots the global frame needs. Populated by
	// Resolve() during parse. Zero when Resolve() hasn't run - the
	// interpreter falls back to name-based lookup in that case, which
	// keeps unit tests that hand-build AST fragments working without
	// running the resolver.
	NumGlobals int
}

// ---- Statements ----

// ImportStmt is a `use NAME;` or `use NAME as ALIAS;` library import. AsName
// is empty for the plain form. When AsName is set, only `ALIAS.` resolves
// qualified calls into the library's namespace; the canonical NAME is
// shadowed at the use site (matches Python's `import foo as bar`).
type ImportStmt struct {
	pos
	Name   string
	AsName string // empty when there's no `as ALIAS` clause
}

func (*ImportStmt) stmtNode() {}

// ModuleImportStmt is a `import "path.j" [as NAME];` module import - a real
// module boundary (unlike `include`'s textual splice). Path is the logical,
// `/`-separated import string; AsName is the namespace prefix, empty for the
// bare form (the prefix is then the file stem, resolved by the interpreter).
type ModuleImportStmt struct {
	pos
	Path   string
	AsName string // empty when there's no `as NAME` clause
}

func (*ModuleImportStmt) stmtNode() {}

// Param is one formal parameter of a method.
type Param struct {
	Name string
	Type Type
	File string
	Line int
	Col  int
	// Optional marks the last parameter optional, `opts? as T` (M32.13): a
	// call may leave it out, and it is then T made without fields.
	Optional bool
	// Variadic marks the last parameter variadic, `...xs as list of T` (M33.2):
	// it collects the remaining arguments of a call. Type is the list.
	Variadic bool
	// Borrow is set by Resolve when the method body never writes this
	// parameter and its type is borrow-safe (a compound whose type stamp does
	// not recurse into element backing). The interpreter may then bind the
	// argument by alias instead of deep-copying it, when it runs in a context
	// with no mutable globals (a module) so the shared backing cannot be
	// mutated during the call. A read-only alias is observationally identical
	// to a copy; this only removes the copy.
	Borrow bool
}

// StructField is one declared field of a struct definition.
// Mirrors Param but is owned by StructDef rather than MethodDef.
type StructField struct {
	Name string
	Type Type
	File string
	Line int
	Col  int
	// Default is the field's declared default, `name as T init EXPR` (M32.12):
	// what a literal that leaves the field out, `def x as T;` and an omitted
	// options argument fill it with. nil: the field takes its type's zero value.
	// The interpreter checks at load that it is a constant.
	Default Expr
	// DefaultText is the default's source spelling, for docs and hover ("" when
	// there is none).
	DefaultText string
	// DefaultMemo is the interpreter's memo of the evaluated default, shared by
	// every copy of the field (nil when there is no default).
	DefaultMemo *atomic.Value
}

// StructDef is a top-level `def struct Name { field as type, ... };`
// declaration. Hoisted at Run() time alongside method
// definitions so order of declaration doesn't matter.
type StructDef struct {
	pos
	Name     string
	Fields   []StructField
	Exported bool // `export def struct ...` - published from the enclosing module
}

func (*StructDef) stmtNode() {}

// EnumVariant is one variant of an `def enum` declaration. A payload-less
// variant (`Empty`) has no Fields; a payloaded variant (`Circle { r as float }`)
// carries a mini-struct field list.
type EnumVariant struct {
	Name   string
	Fields []StructField
	File   string
	Line   int
	Col    int
}

// EnumDef is a top-level `def enum Name { Variant [ { field as type, ... } ], ... };`
// sum-type declaration. Hoisted at Run() time alongside struct definitions so
// order of declaration doesn't matter. Each variant is a payload-less tag or a
// mini-struct; a value of the enum type holds exactly one variant.
type EnumDef struct {
	pos
	Name     string
	Variants []EnumVariant
	Exported bool // `export def enum ...` - published from the enclosing module
}

func (*EnumDef) stmtNode() {}

type MethodDef struct {
	pos
	Name     string
	Params   []Param
	Body     *Block
	Exported bool // `export func ...` - published from the enclosing module
	// ReturnType is the declared result, `func f() as T` (M30.21); nil when the
	// function declares none. Every `return` and falling off the end is
	// checked against it; `as null` makes a `return EXPR;` a parse error.
	ReturnType *Type
	// GlobalSafe is an interpreter annotation (not parser output): set by
	// Interpreter.computeEntryGlobalSafe after module load, true when this
	// method (transitively over its named calls) provably mutates no global. It
	// widens read-only-parameter borrow to an entry program that holds mutable
	// globals - such a method's never-written params may still be aliased,
	// because nothing reachable from it can mutate the global an argument aliases.
	// Computed for module methods too: one that reaches meta.callMain can mutate
	// a host global.
	// Written during Run (like the resolveQualifiedRefs Fn/Const stamps), so it
	// is valid only under the interpreter's one-Run-per-resolved-Program
	// assumption; see computeEntryGlobalSafe for the concurrency note.
	GlobalSafe bool
	// ReentryFree is set by the same analysis when this method provably cannot
	// (transitively) run arbitrary .j code - no func-value call, callback builtin,
	// meta.callMain, or call into a module method that is not ReentryFree itself.
	// A caller in another interpreter reads it to tell whether calling this method
	// can reach the caller's globals: a module method that is ReentryFree cannot.
	// False until proven, so a method the analysis never saw counts as re-entering.
	ReentryFree bool
	// ReturnsOwned is set by Resolve (markOwnership) when every value the method
	// returns is solely owned by the method frame - a fresh literal or scalar, a
	// local or a copied parameter, or the result of another owning method - so
	// nothing else references it once the frame exits. A caller then stores the
	// call result without the defensive copy a value that might alias a live
	// binding needs.
	ReturnsOwned bool
	// moved names the parameters and locals a last-use move takes the value
	// of (markLastUseMoves, M30.2). The borrow passes count them as written.
	moved map[string]bool
	// Literal marks the function of a func literal (M32.4), named FuncLitName.
	Literal bool
	// Captured lists, for a func literal, the enclosing locals its body reads:
	// each is copied from the enclosing frame (FromDepth, FromSlot, as a
	// VarExpr's Depth and Slot from the literal) when the literal is evaluated,
	// and bound read-only into Slot of every call's frame, after the
	// parameters. Set by the resolver.
	Captured []Capture
	// TypeParams are the type parameters of a generic function,
	// `func f[T ordered](...)` (M33.1); nil for any other. A call never runs
	// the body of a generic function itself but of its instance for the call's
	// types (Instance), kept in instances.
	TypeParams []types.TypeParam
	instances  *instanceTable
}

// FuncLitName is the name a func literal's function carries in messages.
const FuncLitName = "func literal"

// Capture is one enclosing local a func literal's body reads.
type Capture struct {
	Name      string
	Slot      int // in the closure's call frame
	FromDepth int // from the frame the literal is evaluated in
	FromSlot  int // -1: read by name (a constant reached through a spawn)
	IsConst   bool
}

// FuncLit is a func literal in expression position, `func(params) [as T] {
// body }` (M32.4). Its value is a func value whose captured locals are a
// snapshot taken when the literal is evaluated.
type FuncLit struct {
	pos
	Method *MethodDef
}

func (*FuncLit) exprNode() {}

// A MethodDef is the tree-walker's function, so it is what a func value holds:
// these methods are the runtime's Func interface (runtime.Func), which keeps the
// runtime from depending on the syntax tree.

// FuncName is the function's name.
func (m *MethodDef) FuncName() string { return m.Name }

// FuncParamCount is the number of parameters.
func (m *MethodDef) FuncParamCount() int { return len(m.Params) }

// FuncParamType is the declared type of parameter k.
func (m *MethodDef) FuncParamType(k int) types.Type { return m.Params[k].Type }

// FuncResult is the declared result type, nil when none is declared.
func (m *MethodDef) FuncResult() *types.Type { return m.ReturnType }

// FuncReturnsOwned reports the ownership analysis's ReturnsOwned.
func (m *MethodDef) FuncReturnsOwned() bool { return m.ReturnsOwned }

// Display is the parameter as declared: `name as T`, `opts? as T`.
func (p Param) Display() string {
	if p.Optional {
		return p.Name + "? as " + p.Type.String()
	}
	if p.Variadic {
		return "..." + p.Name + " as " + p.Type.String()
	}
	return p.Name + " as " + p.Type.String()
}

// FuncTypeParams is the function's type parameters, nil when it is not
// generic.
func (m *MethodDef) FuncTypeParams() []types.TypeParam { return m.TypeParams }

// TypeParamsText renders the type parameters as written, `[T ordered]`, or "".
func (m *MethodDef) TypeParamsText() string {
	if len(m.TypeParams) == 0 {
		return ""
	}
	s := "["
	for k, p := range m.TypeParams {
		if k > 0 {
			s += ", "
		}
		s += p.String()
	}
	return s + "]"
}

// TypeArgsText renders a call's type arguments as written, `[int]`, or "".
func TypeArgsText(ts []Type) string {
	if len(ts) == 0 {
		return ""
	}
	s := "["
	for k, t := range ts {
		if k > 0 {
			s += ", "
		}
		s += t.String()
	}
	return s + "]"
}

// FuncOptional reports whether the last parameter is optional (M32.13).
func (m *MethodDef) FuncOptional() bool {
	return len(m.Params) > 0 && m.Params[len(m.Params)-1].Optional
}

// FuncVariadic reports whether the last parameter is variadic (M33.2).
func (m *MethodDef) FuncVariadic() bool {
	return len(m.Params) > 0 && m.Params[len(m.Params)-1].Variadic
}

// Arity is how many arguments a call of m takes.
func (m *MethodDef) Arity() types.Arity {
	return types.Arity{N: len(m.Params), Optional: m.FuncOptional(), Variadic: m.FuncVariadic()}
}

// TakesArgs reports whether a call with n arguments, the last one a spread list
// when spread, fits m.
func (m *MethodDef) TakesArgs(n int, spread bool) bool {
	return n == len(m.Params) && !spread || m.takesOther(n, spread)
}

// takesOther is TakesArgs past the plain case, apart so that TakesArgs inlines
// into the call path.
func (m *MethodDef) takesOther(n int, spread bool) bool {
	return m.Arity().Takes(n, spread)
}

// ArgType is the type argument k (0-based) of a call must have: its
// parameter's, or the element type for one a variadic parameter collects.
func (m *MethodDef) ArgType(k int, spread bool) types.Type {
	return types.ArgType(m.Arity(), k, spread, m.FuncParamType)
}

// Collects reports whether parameter k of a call collects the call's remaining
// arguments: it is variadic and the call spreads no list into it.
func (m *MethodDef) Collects(k int, spread bool) bool {
	return m.Params[k].Variadic && !spread
}

func (*MethodDef) stmtNode() {}

type Block struct {
	pos
	Stmts []Stmt
	// Number of slots this block's fresh frame needs.
	// Populated by Resolve() during parse. Zero when Resolve() hasn't
	// run - the interpreter's fallback path grows the slot slice on
	// demand in that case.
	NumSlots int
}

func (*Block) stmtNode() {}

// DefineStmt: `define $x as int [init <expr>];` or `define const NAME as int init <expr>;`
// InitExpr is nil for uninitialized variables (interpreter uses ZeroFor in that case).
// Constants always have InitExpr != nil (the parser enforces this).
type DefineStmt struct {
	pos
	IsConst  bool
	Exported bool   // `export def const ...` - published from the enclosing module
	VarName  string // for variables: the $-name; for constants: the UPPERCASE name
	VarType  Type
	InitExpr Expr // may be nil for uninitialized variables; never nil for constants
	// Slot the binding will occupy in its enclosing frame.
	// Populated by Resolve(); default -1 means "not resolved".
	Slot int
	// Borrow is set by markBorrowableDefs when this in-method `def` can store
	// its initializer by alias instead of deep-copying it (the local-binding
	// analogue of Param.Borrow). The interpreter still gates it on the method's
	// borrow context (env.borrowDefs) at execDefine.
	Borrow bool
	// Move is set by markLastUseDefs on `def x init $p` where `$p` is a
	// parameter this is the last use of (M30.5): the binding takes the
	// parameter's value without a copy. The parameter then counts as written
	// (writeScan), so it is never borrowed and the frame owns its value.
	Move bool
}

func (*DefineStmt) stmtNode() {}

// AssignStmt: `$x = <expr>;`
type AssignStmt struct {
	pos
	VarName string
	Value   Expr
	// (Depth, Slot) address the binding to update. Default -1.
	Depth int
	Slot  int
}

func (*AssignStmt) stmtNode() {}

// IndexAssignStmt: `$xs[i] = <expr>;`, `$m["k"] = <expr>;`, or a chain
// `$xs[i][j] = <expr>;`. Target is always an IndexExpr (an l-value
// chain rooted on a VarExpr). Distinguished from AssignStmt because the
// interpreter has to walk the index chain to find the slot to write,
// and because const-target enforcement runs only against the *root*
// binding (the VarExpr at the bottom of the chain).
type IndexAssignStmt struct {
	pos
	Target *IndexExpr
	Value  Expr
	// SnapValue is set (by the interpreter's argument-snapshot pass) when Value may
	// alias a global that evaluating the target's indexes may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapValue bool
}

func (*IndexAssignStmt) stmtNode() {}

// AppendStmt: `$xs[] = <expr>;` - the syntax-level append. The empty
// brackets are a write-only target meaning "the position just past the
// end of the list"; reading `$xs[]` is a parse error. Target is the list /
// bytes being appended to: a bare VarExpr (`$xs[] = v`) or a chained lvalue
// of `[i]` / `.field` steps rooted on one (`$s.items[] = v`,
// `$grid[y][] = v`). The container must be a list or bytes at runtime, the
// value's type is checked against the list's declared element type, and
// const roots are rejected as usual.
type AppendStmt struct {
	pos
	Target Expr
	Value  Expr
	// SnapValue is set (by the interpreter's argument-snapshot pass) when Value may
	// alias a global that evaluating the target's indexes may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapValue bool
}

func (*AppendStmt) stmtNode() {}

// FieldAssignStmt: `$p.field = <expr>;`. Same shape as
// IndexAssignStmt: the target chain is rooted on a VarExpr so the
// const-target rejection and write-back-to-binding bookkeeping live
// here. Only valid on a struct value; the assigned value's type is
// checked against the struct definition's declared field type.
type FieldAssignStmt struct {
	pos
	Target *FieldAccessExpr
	Value  Expr
	// SnapValue is set (by the interpreter's argument-snapshot pass) when Value may
	// alias a global that evaluating the target's indexes may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapValue bool
}

func (*FieldAssignStmt) stmtNode() {}

// IfStmt: `if (cond) { body } [elseif (cond) { body }]* [else { body }]?`
// ElseIfs is parallel to ElseIfBodies. Else may be nil.
type IfStmt struct {
	pos
	Cond         Expr
	Then         *Block
	ElseIfs      []Expr
	ElseIfBodies []*Block
	Else         *Block // nil if absent
}

func (*IfStmt) stmtNode() {}

// MatchArm is one `when V [, V ...] { body }` arm of a MatchStmt. Values holds
// one or more expressions compared to the subject by strict `==`; the first arm
// with any matching value runs its Body.
type MatchArm struct {
	pos
	Values []Expr
	Body   *Block
	// Variant / Bind carry an enum-variant pattern arm (`when Circle(c) {}` or
	// payload-less `when Empty {}`). Variant is the variant name; Bind is the
	// payload binder ("" = no binder). Set by the resolver when the match
	// subject is a known enum type and the arm head is one of its variants;
	// Values keeps the original head (`Circle(c)`) so a second Resolve re-derives
	// the pattern, but nothing evaluates it once Variant is set: a walker over
	// the AST must skip Values for a pattern arm, or it sees a call that never
	// runs. BindSlot is the resolved slot the binder occupies in the arm's fresh
	// block frame (-1 = none / unresolved).
	Variant  string
	Bind     string
	BindSlot int
}

// MatchStmt: `match (EXPR) { when V [, V ...] { body } ... [else { body }]? }`
// Subject is evaluated once; Arms are checked top-to-bottom; Else (optional
// default) may be nil. A statement, not an expression; no fall-through.
type MatchStmt struct {
	pos
	Subject Expr
	Arms    []MatchArm
	Else    *Block // nil if absent
	// EnumType is set when the resolver rewrote the arms into variant patterns
	// but could not validate them, because the subject's type is declared in an
	// imported module and so is invisible at parse time. It points at the
	// subject's declared type in the AST (so a later identity-stamping pass is
	// visible through it); the interpreter validates these once modules are
	// loaded. nil for a value match and for a fully-checked local enum match.
	EnumType *Type
	// SnapSubject is set (by the interpreter's argument-snapshot pass) when Subject may
	// alias a global that evaluating an arm's values may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapSubject bool
}

func (*MatchStmt) stmtNode() {}

// WhileStmt: `while (cond) { body }`
type WhileStmt struct {
	pos
	Cond Expr
	Body *Block
}

func (*WhileStmt) stmtNode() {}

// ForStmt: `for (init; cond; step) { body }`
// Init may be a DefineStmt or an AssignStmt; Step is an AssignStmt.
// Any field may be nil (e.g. `for (; cond ;) { ... }` would mean empty init/step).
type ForStmt struct {
	pos
	Init Stmt // *DefineStmt or *AssignStmt, or nil
	Cond Expr // must produce bool; nil means "true forever"
	Step Stmt // *AssignStmt or nil
	Body *Block
	// HeaderSlots is the number of bindings the resolver placed in the loop's
	// own header frame (the Init `def`). The interpreter pre-sizes that frame
	// so Init doesn't grow it, and the body frame stays sized to just its own
	// slots rather than header+body.
	HeaderSlots int
}

func (*ForStmt) stmtNode() {}

// ForEachStmt: `for (def NAME in EXPR) { body }`. The iteration variable
// is bound in the body's scope. For lists the value of NAME is each
// element in order; for maps it's each key in insertion order. EXPR is
// evaluated once at loop entry. Distinct from ForStmt because the two
// constructs share nothing semantically beyond the keyword - it's
// cleaner to have two AST nodes than one big union.
type ForEachStmt struct {
	pos
	VarName string
	Coll    Expr
	Body    *Block
	// Slot the iterator variable takes in the per-iteration
	// frame. Default -1 = not resolved. The iterator lives in a fresh
	// frame chained on top of the enclosing scope; the body's own
	// defs get slots after IterSlot in the same frame (via Body.NumSlots).
	IterSlot int
	// Borrow: the loop may iterate its source in place, without the deep
	// snapshot, because the body writes neither a binding the source could
	// alias nor the loop variable (markBorrowableDefs). BorrowGate: one of
	// those bindings is not a local of the method (a global), so the runtime
	// also needs the method's borrow context (env.borrowDefs), as a borrowed
	// `def` does.
	Borrow     bool
	BorrowGate bool
}

func (*ForEachStmt) stmtNode() {}

// ReturnStmt: `return;` (returns null) or `return EXPR;`.
type ReturnStmt struct {
	pos
	Value Expr // nil for bare `return;`
	// Func is the function this `return` ends, stamped by the resolver when
	// that function declares a return type (M30.21); nil otherwise, and in a
	// spawn body, whose `return` ends the task.
	Func *MethodDef
}

func (*ReturnStmt) stmtNode() {}

// BreakStmt: `break;` - exit the innermost enclosing loop. Errors at
// runtime if no loop is active.
type BreakStmt struct {
	pos
}

func (*BreakStmt) stmtNode() {}

// ContinueStmt: `continue;` - skip to the next iteration of the
// innermost enclosing loop. Same rule as BreakStmt; errors outside a
// loop.
type ContinueStmt struct {
	pos
}

func (*ContinueStmt) stmtNode() {}

// RepeatStmt: `repeat { ... } until (cond);` - post-test loop that
// runs the body at least once and stops when `cond` evaluates true.
// New keywords `repeat` and `until` were chosen over the
// `do { } while ...` shape so the inversion ("loop until done")
// reads as English and matches Jennifer's word-operator style.
type RepeatStmt struct {
	pos
	Body *Block
	Cond Expr
}

func (*RepeatStmt) stmtNode() {}

// ExitStmt: `exit;` (exit code 0) or `exit EXPR;` (EXPR must evaluate
// to int). Terminates the program immediately, skipping the rest of
// the current method's body, any caller frames, and any remaining
// top-level statements. Distinct from `return` (which is
// method-scoped).
type ExitStmt struct {
	pos
	Code Expr // nil for `exit;` -> 0
}

func (*ExitStmt) stmtNode() {}

// TryStmt: `try { body } catch (NAME) { handler }` - catchable error
// block. The body runs first; if any `throw` (user-issued or runtime)
// reaches this `try`, the handler runs with `NAME` bound to the
// thrown value in a fresh per-handler scope.
// TryStmt: `try { body } catch (name) { handler };`. CatchName
// is the identifier the handler binds. CatchSlot is the slot the caught
// value takes in the handler's fresh frame. Default -1 = not
// resolved.
type TryStmt struct {
	pos
	Body      *Block
	CatchName string
	CatchBody *Block
	CatchFile string // position of the `catch (NAME)` introducer for diagnostics
	CatchLine int
	CatchCol  int
	CatchSlot int // slot for CatchName in the handler frame; -1 = unresolved
}

func (*TryStmt) stmtNode() {}

// ThrowStmt: `throw EXPR;` - raises a catchable error. EXPR may
// produce any value (the convention is an `Error` struct - see
// docs/milestones.md).
type ThrowStmt struct {
	pos
	Value Expr
}

func (*ThrowStmt) stmtNode() {}

// DeferStmt: `defer CALL(args);` schedules a single call to run when the
// enclosing block exits, on every exit path (fall-through, return, break,
// continue, throw, exit), last-registered-first. Call is a *CallExpr or
// *QualifiedCallExpr (the parser rejects anything else); its arguments are
// evaluated at the defer site, the call runs at block exit.
//
// OnError marks the `errdefer` variant: the call runs only when the block is
// exiting because an error is propagating (a `throw` or a runtime error) -
// it is skipped on fall-through, `return`, `break`, `continue`, and `exit`.
// The two variants share this node so every statement walker (resolver, lint,
// AST dump) treats them identically; only the interpreter's frame teardown
// consults the flag.
type DeferStmt struct {
	pos
	Call    Expr
	OnError bool
}

func (*DeferStmt) stmtNode() {}

// PreEval wraps an already-computed runtime value so it can stand in an
// expression position. It exists only for the interpreter's `defer` machinery:
// arguments are evaluated at the defer site, then the captured values are spliced
// back into the call's argument list and fed through the normal call path. The
// payload is stored as `any` so the parser package stays free of an interpreter
// import; the interpreter's evalExpr type-asserts it back to a Value.
type PreEval struct {
	pos
	Value any
}

func (*PreEval) exprNode() {}

// NewPreEval builds a PreEval carrying value v at the given source position.
// Exported so the interpreter can construct one (the pos field is unexported).
func NewPreEval(v any, file string, line, col int) *PreEval {
	return &PreEval{pos: pos{File: file, Line: line, Col: col}, Value: v}
}

// ExprStmt: a bare expression terminated by `;` (used for calls like `printf(...)`).
type ExprStmt struct {
	pos
	Expr Expr
}

func (*ExprStmt) stmtNode() {}

// ---- Expressions ----

type IntLit struct {
	pos
	Value int64
}

func (*IntLit) exprNode() {}

type FloatLit struct {
	pos
	Value float64
}

func (*FloatLit) exprNode() {}

type StringLit struct {
	pos
	Value string
}

func (*StringLit) exprNode() {}

// InterpStringExpr is a cooked string with one or more `{expr}` interpolation
// slots (e.g. "total: {$sum}, next {$n + 1}"). It lowers to string concatenation
// with each slot value stringified (the `convert.toString` / Display form), but is
// kept as its own node so the whole toolchain treats each slot as real code: the
// resolver descends into Parts[i].Expr (parse-time undefined-variable / shadowing
// checks), lint checks inside slots, and profile attributes each slot to its own
// position. A part is either a literal chunk (Expr == nil, Lit set) or an
// expression slot (Expr != nil). Parts preserve source order.
type InterpStringExpr struct {
	pos
	Parts []InterpPart
	// Accum is BinaryExpr.Accum for a string whose first part is the target's
	// slot, `$s = "{$s}..."`.
	Accum bool
}

func (*InterpStringExpr) exprNode() {}

// InterpPart is one piece of an InterpStringExpr: a literal chunk (Expr == nil) or
// an expression slot (Expr != nil, Lit unused).
type InterpPart struct {
	Lit  string
	Expr Expr
}

type BoolLit struct {
	pos
	Value bool
}

func (*BoolLit) exprNode() {}

type NullLit struct {
	pos
}

func (*NullLit) exprNode() {}

// ListLit: a `[expr, expr, ...]` literal. Element types are checked
// against the declared variable type at assignment time; the parser
// doesn't constrain element types itself.
type ListLit struct {
	pos
	Elements []Expr
}

func (*ListLit) exprNode() {}

// MapLit: a `{key: value, key: value, ...}` literal. Keys and values are
// arbitrary expressions; the interpreter enforces that keys are of the
// declared key type and hashable. Insertion order is preserved.
type MapLit struct {
	pos
	Keys, Values []Expr // parallel slices
}

func (*MapLit) exprNode() {}

// IndexExpr: `$xs[i]` for lists or `$m[k]` for maps. The same node
// covers both - the interpreter dispatches at evaluation time based on
// the kind of Target.
//
// Used as both an r-value (read) in expressions and as an l-value
// (write target) in AssignStmt-with-index. We attach the operation site
// for positioned error messages on out-of-bounds reads / missing-key
// reads / write-type-mismatch.
type IndexExpr struct {
	pos
	Target Expr
	Index  Expr
	// SnapTarget is set (by the interpreter's argument-snapshot pass) when Target may
	// alias a global that evaluating Index may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapTarget bool
}

func (*IndexExpr) exprNode() {}

// RangeExpr is a half-open range `Lo..Hi` used as a value (a `list of int`) or
// as a `for`-each source (iterated without materialising). Both endpoints are
// required and must be int; `Lo <= Hi`. It is NOT the slice form - a range
// inside index brackets parses to SliceExpr.
type RangeExpr struct {
	pos
	Lo Expr
	Hi Expr
}

func (*RangeExpr) exprNode() {}

// SliceExpr is `Target[Lo..Hi]` - a fresh half-open sub-collection of a list /
// bytes / string. Either endpoint may be nil for the open forms (`[Lo..]`,
// `[..Hi]`, `[..]`), defaulting to 0 / len. Read-only (never an l-value); the
// operation site is attached for positioned out-of-bounds errors.
type SliceExpr struct {
	pos
	Target Expr
	Lo     Expr
	Hi     Expr
	// SnapTarget is set (by the interpreter's argument-snapshot pass) when Target may
	// alias a global that evaluating Lo or Hi may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapTarget bool
}

func (*SliceExpr) exprNode() {}

// StructLit is `Name{ field: expr, ... }` or
// `lib.Name{ field: expr, ... }`. The struct's name must
// reference a top-level `def struct` declaration (bare form) or a
// library-registered namespaced struct (qualified form). Field
// expressions are evaluated in source order; the interpreter
// type-checks each value against the struct definition's declared
// type.
type StructLit struct {
	pos
	NS     string // optional library prefix at the use site; empty for user-defined structs
	Enum   string // enum-construction middle segment: set only for the cross-module form `NS.Enum.Variant{...}`, where NS is the module alias, Enum the enum type, Name the variant. Empty for a struct literal and for a same-module enum literal (`Enum.Variant{...}` parses as NS=Enum, Name=Variant).
	Name   string
	Bare   bool // true for the payload-less enum form written with no braces (`Shape.Empty`); Fields is nil. Distinguishes it from an empty struct literal `Foo{}` only for diagnostics.
	Fields []StructLitField
	// Ident is the interpreter's memo of the type identity this literal last
	// built (an *runtime.Identity); the parser leaves it empty. Atomic:
	// tasks may evaluate one literal at once.
	Ident atomic.Value
}

// StructLitField is one `field: expr` entry in a struct literal.
type StructLitField struct {
	Name string
	Expr Expr
	File string
	Line int
	Col  int
}

func (*StructLit) exprNode() {}

// FieldAccessExpr is `$p.field`. The parser produces this
// when it sees `.` after a value expression (after the existing
// qualified-call special case rules out namespace-prefix usage).
// Used as both r-value (read) and l-value (assignment target).
type FieldAccessExpr struct {
	pos
	Target Expr
	Field  string
	// Slot is the interpreter's guess at the field's index in the struct
	// value, from the last access through this node (read and written with
	// sync/atomic: spawned tasks share the node). A hint only: every use
	// checks the name at that index.
	Slot int32
	// Move is set by markReturnFieldMoves (M30.2) on a chain of field reads
	// off a parameter, `$c.names`, that is an element of the literal a
	// `return` builds: once the frame exits, the result is the only holder. The
	// interpreter takes the value without a copy when the call bound that
	// parameter by copy or move (Binding.Owned), and copies it when borrowed.
	Move bool
}

func (*FieldAccessExpr) exprNode() {}

type VarExpr struct {
	pos
	Name string // without the leading $
	// (Depth, Slot) locate the binding in the runtime scope
	// chain. Depth is how many parent pointers to walk from the
	// current environment; Slot is the slot index in that frame.
	// Both default to -1, meaning "not resolved" - the interpreter
	// falls back to name-based lookup so ad-hoc AST fragments in
	// tests keep working. Populated by Resolve() during parse.
	Depth int
	Slot  int
	// Move is set by markMoveableAssign when this reference is the sole read of
	// a variable that the enclosing assignment overwrites with a fresh literal
	// embedding it (`$v = ...{ $v }...`). A literal evaluator then stores the
	// value by move (no copy): the binding is replaced right after, so the old
	// backing is solely owned by the new structure. Makes incremental tree
	// construction linear instead of quadratic.
	//
	// markLastUseMoves (M30.2) sets it too, on the last use of a parameter or
	// local the frame owns, as a literal's element or the whole value of a
	// write (`$segs[] = Seg{points: $xs}`, `$out[] = $x`): nothing reads the
	// binding again, so the store takes its backing without a copy.
	Move bool
	// MoveGlobal is set by the interpreter on a Move whose variable is a
	// top-level one: a live global, copied after all once a task can re-enter
	// the program and hold its value.
	MoveGlobal bool
	// MoveIfOwned is set by markReturnFieldMoves on a parameter that is an
	// element of the literal a `return` builds (`return Block{inlines:
	// $inlines}`): taken without a copy when the call bound the parameter by
	// copy, by move or from a temporary (Binding.Owned).
	MoveIfOwned bool
}

func (*VarExpr) exprNode() {}

// ConstRefExpr is a bare-identifier reference in an expression context
// (e.g. `printf(MAX)`). The interpreter resolves it to a constant in scope.
// A bare-identifier reference to a variable is rejected at runtime with a hint
// to use the `$` sigil.
type ConstRefExpr struct {
	pos
	Name string
	// Same shape as VarExpr - see the comment there.
	Depth int
	Slot  int
	// Later marks a name in a func literal's body whose top-level `def const`
	// stands further down, for the error of a call that comes too early.
	Later bool
}

func (*ConstRefExpr) exprNode() {}

type CallExpr struct {
	pos
	Callee string
	Args   []Expr
	// Spread reports that the last argument is a list spread into the
	// variadic parameter, `f(...$xs)` (M33.2).
	Spread bool
	// Pre-resolved pointer to the top-level user method
	// this call targets. Filled in by Resolve() when Callee matches
	// a hoisted method name. nil for builtin calls (dispatched
	// through the Builtins / NSBuiltins registries) and for
	// resolver-less paths (REPL, tests that bypass Resolve). The
	// interpreter's evalCall consults this before the methods-map
	// lookup, so the hot recursion path (fib, walk) skips a hash
	// lookup per call.
	Method *MethodDef
	// MoveArg is 1 + the index of an argument the call may take by move, 0 for
	// none: set by Resolve (markOwnership) on `$v = f(..., $v, ...)` and on
	// `return f(..., $v, ...)` (M31.28) where `$v` is an owned method local named
	// once in the call, outside any `try` in the method. The old value is dead on
	// every path out of the statement - replaced on success or returned past,
	// its frame unwound on an error - so the parameter binds it
	// without the value-semantics copy, and a callee that mutates and returns its
	// parameter does so in place.
	MoveArg int
	// MoveGlobal says MoveArg names a top-level variable (TopMoves): a live
	// global, copied after all once a task can re-enter the program, which a
	// module loaded by plugin.load may bring about after the call was marked.
	MoveGlobal bool
	// ArgSnap marks the arguments to snapshot (deep-copy, or not borrow) as soon
	// as they are evaluated, because a later argument may run code that mutates
	// the global they alias (`f($g, mutatesG())`). Set by the interpreter's
	// argument-snapshot pass; nil means none.
	ArgSnap []bool
	// TypeArgs are the type arguments written at the call,
	// `quicksort[int]([])` (M33.1); nil when the arguments bind them.
	TypeArgs []Type
}

func (*CallExpr) exprNode() {}

// CallValueExpr is a call through an arbitrary function-valued expression:
// `$f(args)` (a variable holding a `func`), or any postfix `(...)` on a value
// that evaluates to a function - `makeAdder(1)(2)`, `$fns[0](x)`. The static
// call `name(args)` naming a top-level method stays a CallExpr (resolved to a
// *MethodDef); CallValueExpr is the dynamic path where the callee is only known
// at run time to be a KindFunc value.
type CallValueExpr struct {
	pos
	Callee Expr // the function-valued expression
	Args   []Expr
	// Spread reports that the last argument is a list spread into the
	// variadic parameter, `f(...$xs)` (M33.2).
	Spread bool
	// ArgSnap is CallExpr.ArgSnap: it marks the arguments to snapshot (deep-copy, or not borrow) as soon
	// as they are evaluated, because a later argument may run code that mutates
	// the global they alias (`f($g, mutatesG())`). Set by the interpreter's
	// argument-snapshot pass; nil means none.
	ArgSnap []bool
}

func (*CallValueExpr) exprNode() {}

// LenExpr is the `len(EXPR)` language built-in. Polymorphic
// over string (rune count), list (element count), map (entry count),
// and bytes (byte count); any other kind is a positioned runtime
// error. `len` is a reserved keyword in expression position, not a
// library function - removing the `core` library dropped the
// last name registered via the global-builtin path.
type LenExpr struct {
	pos
	Operand Expr
}

func (*LenExpr) exprNode() {}

// SpawnExpr is the `spawn { ... }` block primary expression. The
// body is a statement list run in a separate goroutine (Phase 2); the
// expression's value is a `task of T` where `T` is the body's return
// type. Variables referenced from the enclosing scope are deep-copied
// into the spawned frame at spawn time, matching the value-semantics
// capture of a method call. `return EXPR;` inside the body produces
// the task's value; bare `return;` produces null.
type SpawnExpr struct {
	pos
	Body []Stmt
	// Captures names the globals this spawn body (transitively, through the
	// methods it calls) actually references, so the spawn snapshot copies only
	// those rather than every top-level binding. Set by the interpreter's
	// spawn-capture analysis in Run's setup; the parser never populates it. nil
	// means "not analysed" and AllGlobals means "could not bound the set" - both
	// fall back to copying all globals, so the default is always correct.
	Captures *SpawnCaptures
	// NumSlots sizes the frame the body runs in, as Block.NumSlots does; set
	// by the resolver (0 for an unresolved body, which binds by name).
	NumSlots int
	// Captured lists the enclosing locals the body reads through a slot of
	// its frame; the task binds each from its snapshot before the body runs.
	Captured []CapturedSlot
}

// CapturedSlot is one enclosing local a spawn body reads through a slot.
type CapturedSlot struct {
	Name string
	Slot int
}

// SpawnCaptures is the result of the spawn-capture analysis for one SpawnExpr.
type SpawnCaptures struct {
	AllGlobals bool            // copy every global (a dynamic/unresolved call reaches unknown globals)
	Globals    map[string]bool // the specific global names needed, when AllGlobals is false
	AllLocals  bool            // copy every enclosing local (the body has a node the scan cannot bound)
	Locals     map[string]bool // the enclosing local names the body reads, when AllLocals is false
}

func (*SpawnExpr) exprNode() {}

// QualifiedCallExpr is a namespaced call: `IDENT . IDENT ( args )`. The
// Prefix is the use-site identifier (the library's namespace or its
// alias if `use lib as alias;` was set). The interpreter looks up
// (Prefix, Callee) against the namespaced-builtin registry.
type QualifiedCallExpr struct {
	pos
	Prefix string
	Callee string
	Args   []Expr
	// Spread reports that the last argument is a list spread into the
	// variadic parameter, `f(...$xs)` (M33.2).
	Spread bool
	// Pre-resolved namespaced-builtin descriptor stamped by
	// Interpreter.resolveQualifiedRefs after processImports runs.
	// Kept `any` to avoid a parser -> interpreter import cycle; the
	// interpreter treats it as an *builtinEntry-shaped value and
	// falls back to the resolveNamespacePrefix + NSBuiltins map
	// lookup when this is nil (REPL turns, hand-built ASTs,
	// resolver-less paths).
	Fn any
	// OwnedResult is stamped with Fn for a builtin registered with
	// RegisterNamespacedOwned: its result is private to the caller, so a
	// binding site stores it without a copy (M30.6).
	OwnedResult bool
	// InPlaceArg is 1 + the index of the argument `$v` in `$v = lib.f(...,
	// $v, ...)` or `return lib.f(..., $v, ...)` that a builtin may change in place instead of copying (M30.29),
	// 0 for none: `$v` is named once in the right-hand side, as that direct
	// argument, and is an owned local of a method or an owned top-level
	// variable (InPlaceGlobal). Set by Resolve (markOwnership).
	InPlaceArg    int
	InPlaceGlobal bool
	// InPlace is stamped with Fn when the builtin is registered to take
	// argument InPlaceArg in place (RegisterNamespacedInPlace).
	InPlace bool
	// LastUseArg is 1 + the index of an argument that is the last use of an
	// owned method local (markLastUseMoves, M31.11), 0 for none: nothing reads
	// the variable after the call, so a builtin that keeps the argument may
	// take its backing. Set on `send` calls only, the one consuming builtin.
	LastUseArg int
	// Consume is stamped with Fn when the builtin is registered to keep
	// argument LastUseArg (RegisterNamespacedConsuming).
	Consume bool
	// MoveArg is CallExpr.MoveArg for a module method call; ignored for a
	// builtin, which never copies its arguments.
	MoveArg int
	// MoveGlobal is CallExpr.MoveGlobal.
	MoveGlobal bool
	// ArgSnap is CallExpr.ArgSnap. A builtin and a module call evaluate every
	// argument before using any, so a marked argument is copied right after it
	// is evaluated.
	ArgSnap []bool
	// StableList is stamped on a call of a `lists` callback function whose
	// callback cannot write the list being walked (stampStableLists); an
	// unstamped one walks a copy.
	StableList bool
	// TypeArgs are the type arguments written at the call, as on CallExpr.
	TypeArgs []Type
}

func (*QualifiedCallExpr) exprNode() {}

// QualifiedConstRefExpr is a namespaced constant reference: `IDENT . IDENT`
// without a following `(`. Resolution mirrors QualifiedCallExpr.
type QualifiedConstRefExpr struct {
	pos
	Prefix string
	Name   string
	// Pre-resolved namespaced-constant Value pointer stamped
	// by Interpreter.resolveQualifiedRefs. Kept `any` for the same
	// import-cycle reason as QualifiedCallExpr.Fn; the interpreter
	// dereferences it as a *Value.
	Const any
}

func (*QualifiedConstRefExpr) exprNode() {}

type BinaryOp int

const (
	OpAdd BinaryOp = iota
	OpSub
	OpMul
	OpDiv      // `/` - always returns float
	OpFloorDiv // `div` - floor division (int//int -> int; involves float -> float floor)
	OpMod
	OpLt
	OpGt
	OpLe
	OpGe
	OpEq
	OpNeq // != - the negation of OpEq (same operand rules)
	OpAnd
	OpOr

	// Bitwise - int only, never short-circuit.
	OpBitOr  // |
	OpBitXor // ^
	OpBitAnd // &
	OpShl    // <<
	OpShr    // >> (arithmetic / sign-extending on signed int)
)

func (o BinaryOp) String() string {
	switch o {
	case OpAdd:
		return "+"
	case OpSub:
		return "-"
	case OpMul:
		return "*"
	case OpDiv:
		return "/"
	case OpFloorDiv:
		return "//"
	case OpMod:
		return "%"
	case OpLt:
		return "<"
	case OpGt:
		return ">"
	case OpLe:
		return "<="
	case OpGe:
		return ">="
	case OpEq:
		return "=="
	case OpNeq:
		return "!="
	case OpAnd:
		return "and"
	case OpOr:
		return "or"
	case OpBitOr:
		return "|"
	case OpBitXor:
		return "^"
	case OpBitAnd:
		return "&"
	case OpShl:
		return "<<"
	case OpShr:
		return ">>"
	}
	return "?"
}

// IsComparison reports whether the op is a comparison (result type is bool).
func (o BinaryOp) IsComparison() bool {
	switch o {
	case OpLt, OpGt, OpLe, OpGe, OpEq, OpNeq:
		return true
	}
	return false
}

// IsLogical reports whether the op is a short-circuit logical operator.
func (o BinaryOp) IsLogical() bool {
	return o == OpAnd || o == OpOr
}

// UnaryOp identifies a prefix-unary operator.
type UnaryOp int

const (
	OpNeg    UnaryOp = iota // -x  (numeric)
	OpNot                   // not x  (bool)
	OpBitNot                // ~x  (bitwise NOT on int)
)

func (o UnaryOp) String() string {
	switch o {
	case OpNeg:
		return "-"
	case OpNot:
		return "not"
	case OpBitNot:
		return "~"
	}
	return "?"
}

// UnaryExpr is a prefix-unary expression: `-EXPR` or `not EXPR`.
type UnaryExpr struct {
	pos
	Op      UnaryOp
	Operand Expr
	// Pre-computed constant-fold result stamped by Resolve
	// when Operand collapses to a compile-time literal. The
	// interpreter's evalUnary returns Folded's value directly when
	// present, skipping the operand walk + op switch. nil for
	// runtime-only expressions and resolver-less paths.
	Folded Expr
}

func (*UnaryExpr) exprNode() {}

type BinaryExpr struct {
	pos
	Op    BinaryOp
	Left  Expr
	Right Expr
	// Pre-computed constant-fold result. Same convention
	// as UnaryExpr.Folded - the resolver stamps this when both
	// Left and Right collapse to literals (transitively through
	// their own Folded fields, so `(1+2)*3` folds to 9). Ops that
	// would error at fold time (division by zero, shift-count
	// negative) are left unfolded so the runtime hits them with
	// proper source-position information.
	Folded Expr
	// SnapLeft is set (by the interpreter's argument-snapshot pass) when Left may
	// alias a global that evaluating Right may change in place: the evaluator copies it
	// as soon as it is evaluated, as for CallExpr.ArgSnap.
	SnapLeft bool
	// Accum marks a `+` on the way to the target read first in `$s = $s + ...`
	// (markAccum): a string result replaces Left, so it may grow Left's buffer.
	Accum bool
}

func (*BinaryExpr) exprNode() {}

// sprintArgs renders a call's arguments, each after a comma.
func sprintArgs(args []Expr, spread bool) string {
	s := ""
	for k, a := range args {
		s += ", "
		if spread && k == len(args)-1 {
			s += "..."
		}
		s += Sprint(a)
	}
	return s
}

// Sprint produces a stable, readable representation of any AST node - used in tests.
func Sprint(n Node) string {
	switch v := n.(type) {
	case *Program:
		s := "Program{"
		for _, im := range v.Imports {
			s += Sprint(im) + " "
		}
		for _, m := range v.Methods {
			s += Sprint(m) + " "
		}
		for _, st := range v.TopLevel {
			s += Sprint(st) + " "
		}
		return s + "}"
	case *ImportStmt:
		if v.AsName != "" {
			return fmt.Sprintf("Import(%s as %s)", v.Name, v.AsName)
		}
		return fmt.Sprintf("Import(%s)", v.Name)
	case *MethodDef:
		params := ""
		for i, p := range v.Params {
			if i > 0 {
				params += ", "
			}
			params += p.Display()
		}
		return fmt.Sprintf("Method(%s%s(%s), %s)", v.Name, v.TypeParamsText(), params, Sprint(v.Body))
	case *Block:
		s := "Block["
		for i, st := range v.Stmts {
			if i > 0 {
				s += "; "
			}
			s += Sprint(st)
		}
		return s + "]"
	case *DefineStmt:
		kind := "Define"
		if v.IsConst {
			kind = "Const"
		}
		name := "$" + v.VarName
		if v.IsConst {
			name = v.VarName
		}
		if v.InitExpr == nil {
			return fmt.Sprintf("%s(%s as %s)", kind, name, v.VarType)
		}
		return fmt.Sprintf("%s(%s as %s = %s)", kind, name, v.VarType, Sprint(v.InitExpr))
	case *AssignStmt:
		return fmt.Sprintf("Assign($%s = %s)", v.VarName, Sprint(v.Value))
	case *IfStmt:
		s := fmt.Sprintf("If(%s, %s", Sprint(v.Cond), Sprint(v.Then))
		for i, c := range v.ElseIfs {
			s += fmt.Sprintf(", ElseIf(%s, %s)", Sprint(c), Sprint(v.ElseIfBodies[i]))
		}
		if v.Else != nil {
			s += fmt.Sprintf(", Else(%s)", Sprint(v.Else))
		}
		return s + ")"
	case *WhileStmt:
		return fmt.Sprintf("While(%s, %s)", Sprint(v.Cond), Sprint(v.Body))
	case *ForStmt:
		initS := "<nil>"
		if v.Init != nil {
			initS = Sprint(v.Init)
		}
		condS := "<nil>"
		if v.Cond != nil {
			condS = Sprint(v.Cond)
		}
		stepS := "<nil>"
		if v.Step != nil {
			stepS = Sprint(v.Step)
		}
		return fmt.Sprintf("For(%s; %s; %s, %s)", initS, condS, stepS, Sprint(v.Body))
	case *ReturnStmt:
		if v.Value == nil {
			return "Return"
		}
		return fmt.Sprintf("Return(%s)", Sprint(v.Value))
	case *BreakStmt:
		return "Break"
	case *ContinueStmt:
		return "Continue"
	case *RepeatStmt:
		return fmt.Sprintf("Repeat(%s, until %s)", Sprint(v.Body), Sprint(v.Cond))
	case *ExitStmt:
		if v.Code == nil {
			return "Exit"
		}
		return fmt.Sprintf("Exit(%s)", Sprint(v.Code))
	case *TryStmt:
		return fmt.Sprintf("Try(%s, catch %s %s)", Sprint(v.Body), v.CatchName, Sprint(v.CatchBody))
	case *ThrowStmt:
		return fmt.Sprintf("Throw(%s)", Sprint(v.Value))
	case *DeferStmt:
		if v.OnError {
			return fmt.Sprintf("Errdefer(%s)", Sprint(v.Call))
		}
		return fmt.Sprintf("Defer(%s)", Sprint(v.Call))
	case *ExprStmt:
		return fmt.Sprintf("ExprStmt(%s)", Sprint(v.Expr))
	case *IntLit:
		return fmt.Sprintf("Int(%d)", v.Value)
	case *FloatLit:
		return fmt.Sprintf("Float(%g)", v.Value)
	case *StringLit:
		return fmt.Sprintf("Str(%q)", v.Value)
	case *InterpStringExpr:
		s := "Interp("
		for i, part := range v.Parts {
			if i > 0 {
				s += ", "
			}
			if part.Expr == nil {
				s += fmt.Sprintf("%q", part.Lit)
			} else {
				s += "{" + Sprint(part.Expr) + "}"
			}
		}
		return s + ")"
	case *BoolLit:
		return fmt.Sprintf("Bool(%t)", v.Value)
	case *NullLit:
		return "Null"
	case *VarExpr:
		return fmt.Sprintf("Var($%s)", v.Name)
	case *ConstRefExpr:
		return fmt.Sprintf("Const(%s)", v.Name)
	case *CallExpr:
		s := fmt.Sprintf("Call(%s", v.Callee)
		s += sprintArgs(v.Args, v.Spread)
		return s + ")"
	case *LenExpr:
		return fmt.Sprintf("Len(%s)", Sprint(v.Operand))
	case *FuncLit:
		s := "Func("
		for i, p := range v.Method.Params {
			if i > 0 {
				s += ", "
			}
			if p.Variadic {
				s += "..."
			}
			s += p.Name + " " + p.Type.String()
		}
		s += "){"
		for i, st := range v.Method.Body.Stmts {
			if i > 0 {
				s += "; "
			}
			s += Sprint(st)
		}
		return s + "}"
	case *SpawnExpr:
		s := "Spawn{"
		for i, st := range v.Body {
			if i > 0 {
				s += "; "
			}
			s += Sprint(st)
		}
		return s + "}"
	case *QualifiedCallExpr:
		s := fmt.Sprintf("QCall(%s.%s", v.Prefix, v.Callee)
		s += sprintArgs(v.Args, v.Spread)
		return s + ")"
	case *QualifiedConstRefExpr:
		return fmt.Sprintf("QConst(%s.%s)", v.Prefix, v.Name)
	case *BinaryExpr:
		return fmt.Sprintf("(%s %s %s)", Sprint(v.Left), v.Op, Sprint(v.Right))
	case *UnaryExpr:
		return fmt.Sprintf("(%s %s)", v.Op, Sprint(v.Operand))
	case *ListLit:
		s := "List["
		for i, e := range v.Elements {
			if i > 0 {
				s += ", "
			}
			s += Sprint(e)
		}
		return s + "]"
	case *MapLit:
		s := "Map{"
		for i := range v.Keys {
			if i > 0 {
				s += ", "
			}
			s += Sprint(v.Keys[i]) + ": " + Sprint(v.Values[i])
		}
		return s + "}"
	case *IndexExpr:
		return fmt.Sprintf("Index(%s, %s)", Sprint(v.Target), Sprint(v.Index))
	case *IndexAssignStmt:
		return fmt.Sprintf("IndexAssign(%s = %s)", Sprint(v.Target), Sprint(v.Value))
	case *AppendStmt:
		return fmt.Sprintf("Append(%s = %s)", Sprint(v.Target), Sprint(v.Value))
	case *StructLit:
		prefix := ""
		if v.NS != "" {
			prefix = v.NS + "."
		}
		if v.Enum != "" {
			prefix += v.Enum + "."
		}
		if v.Bare {
			return prefix + v.Name
		}
		s := prefix + v.Name + "{"
		for i, f := range v.Fields {
			if i > 0 {
				s += ", "
			}
			s += f.Name + ": " + Sprint(f.Expr)
		}
		return s + "}"
	case *FieldAccessExpr:
		return fmt.Sprintf("Field(%s.%s)", Sprint(v.Target), v.Field)
	case *FieldAssignStmt:
		return fmt.Sprintf("FieldAssign(%s = %s)", Sprint(v.Target), Sprint(v.Value))
	case *StructDef:
		s := "Struct(" + v.Name + "{"
		for i, f := range v.Fields {
			if i > 0 {
				s += ", "
			}
			s += f.Name + " as " + f.Type.String()
		}
		return s + "})"
	case *EnumDef:
		s := "Enum(" + v.Name + "{"
		for i, vr := range v.Variants {
			if i > 0 {
				s += ", "
			}
			s += vr.Name
			if len(vr.Fields) > 0 {
				s += "{"
				for j, f := range vr.Fields {
					if j > 0 {
						s += ", "
					}
					s += f.Name + " as " + f.Type.String()
				}
				s += "}"
			}
		}
		return s + "})"
	case *ForEachStmt:
		return fmt.Sprintf("ForEach($%s in %s, %s)", v.VarName, Sprint(v.Coll), Sprint(v.Body))
	}
	return fmt.Sprintf("<unknown %T>", n)
}
