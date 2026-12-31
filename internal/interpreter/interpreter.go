// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// callFromModule runs one of this interpreter's functions, called as a func
// value from another interpreter's code. When this is the entry program, the
// global frame depends on the calling chain (hostgate.go).
func (i *Interpreter) callFromModule(m *parser.MethodDef, captured []Binding, chain *CallChain, move int, args []runtime.Value) (runtime.Value, error) {
	if !i.isHost() {
		return i.callMethodWithDepthRoot(m, captured, chain, nil, move, args...)
	}
	root, ro := i.enterHost(chain)
	v, err := i.callMethodWithDepthRoot(m, captured, chain, root, move, args...)
	if ro {
		i.exitHost(chain)
	}
	return v, err
}

// builtinEntry records a registered builtin and the library that owns it.
// A call resolves a callee name to its entry; the call is only allowed if
// the owning library has been `use`d in the program.
type builtinEntry struct {
	Lib string
	Fn  runtime.Builtin
}

// libConstantEntry records a constant that ships with a library (e.g. math.PI).
// Looked up at evaluation time when a bare-IDENT reference isn't found in the
// user environment - same gating rule as builtins (owning library must be
// `use`d).
type libConstantEntry struct {
	Lib   string
	Value runtime.Value
}

// nsKey identifies a namespaced builtin or constant by (namespace,
// name). Used as a map key so a single map covers `bio.translate`,
// `os.getEnv`, etc. without nested maps. The namespace doubles as the
// owning library's name; the user enables the namespace via
// `use <lib>;` and addresses callees as `<lib>.name(...)`.
type nsKey struct {
	NS   string
	Name string
}

// Interpreter walks a parsed Program and runs it.
type Interpreter struct {
	Out             io.Writer // defaults to os.Stdout if nil
	Err             io.Writer // defaults to os.Stderr if nil
	In              io.Reader // defaults to os.Stdin if nil
	InREPL          bool      // set by the REPL so stdin-consuming builtins refuse
	Builtins        map[string]builtinEntry
	LibConstants    map[string]libConstantEntry // library-provided constants (math.PI, ...)
	NSBuiltins      map[nsKey]runtime.Builtin   // namespaced builtins: os.getEnv, bio.translate, ...
	NSOwned         map[nsKey]bool              // builtins whose result is private (RegisterNamespacedOwned)
	NSInPlace       map[nsKey]int               // 1 + the argument a builtin may change in place (RegisterNamespacedInPlace)
	NSConsumes      map[nsKey]int               // 1 + the argument a builtin keeps (RegisterNamespacedConsuming)
	NSConstants     map[nsKey]runtime.Value     // namespaced constants: os.PLATFORM, ...
	nsConstErrors   map[nsKey]error             // constants whose read throws (os.ARGS with a non-UTF-8 argument)
	NSStructs       map[nsKey]*parser.StructDef // namespaced struct definitions (os.Result, time.Time)
	objectTypes     map[nsKey]bool              // opaque object types (json.Value): registered like structs, but KindObject at runtime
	knownLibs       map[string]bool             // libraries with at least one registered builtin OR constant
	knownNamespaces map[string]bool             // libraries that registered through the namespaced API
	libsWithGlobals map[string]bool             // libraries that registered any RegisterGlobal name

	// Per-library registries for globals. RegisterGlobal* writes here at
	// Install time; processImports copies an activated library's entries
	// into the resolution maps (Builtins / LibConstants) and runs
	// collision detection against already-active libraries. Keyed
	// lib -> name -> value so two libraries registering the same global
	// name don't silently overwrite each other.
	globalFnsByLib    map[string]map[string]runtime.Builtin
	globalConstsByLib map[string]map[string]runtime.Value
	imported          map[string]bool   // libraries the program has `use`d
	nsPrefixes        map[string]string // active call-site prefix -> canonical namespace (after aliasing)
	nsAliasedAway     map[string]string // canonical namespace -> alias chosen by `use NAME as ALIAS;`
	methods           map[string]*parser.MethodDef
	structs           map[string]*parser.StructDef // top-level struct definitions hoisted at Run() time
	enums             map[string]*parser.EnumDef   // top-level enum definitions hoisted at Run() time
	global            *Environment                 // global scope where top-level statements live

	// Module system: the registry shared across a program run (cache,
	// cycle stack, search path, loader), and this interpreter's source
	// directory for resolving local imports. Wired by EnableModules; a nil
	// registry means module imports are not available here.
	modReg  *moduleReg
	baseDir string
	// moduleAliases maps an importer's `import "..." as NAME;` alias (or the
	// file stem) to the loaded module, so `NAME.member` resolves into that
	// module's own interpreter. Populated by loadModuleImports; nil until a
	// program imports a module.
	moduleAliases map[string]*loadedModule
	// declTypeErr is the first unresolvable declared type resolveDeclaredTypesOnce
	// met (M31.15); Run fails with it before the first statement.
	declTypeErr error
	// isModule is true when this interpreter is running a file loaded as a
	// module (via loadModule), false for a top-level script (CLI Run) or the
	// REPL. It gates `export`: a module publishes names, a script may not.
	isModule bool
	// loading is set while loadModule runs this module's Run: its own imports
	// load under the lock its loader holds, and its top-level chain carries
	// the load (CallChain.initOf), so plugin.load refuses there rather than
	// deadlock.
	loading bool

	// entryGlobalsImmutable is set by Run for a non-module entry program when
	// the program declares no mutable top-level global (only `def const` /
	// `func` / `def struct` / `def enum`). It widens read-only-parameter borrow
	// (argBorrowed) to a single-file script: with no mutable global for an
	// argument to alias and a body to mutate, the borrow aliasing hole is
	// unrepresentable, exactly as in a module. Left false for the REPL, whose
	// mutable global set grows across inputs.
	entryGlobalsImmutable bool
	// methodWrites is the per-method global write sets computeEntryGlobalSafe
	// finds, read by stampArgSnapshots during Run's setup and dropped after.
	methodWrites map[*parser.MethodDef]*globalWrites
	writeNames   *parser.NameTable // numbers the names in methodWrites

	// spawnReentry is set (on the host, for the whole run) when some spawn body
	// can re-enter the host and write its live globals (computeEntryGlobalSafe),
	// which voids the per-method GlobalSafe proofs.
	spawnReentry atomic.Bool
	// hostGlobalsImmutable is set on the host when its program declares no
	// mutable top-level global, so a re-entering task has none to write
	// (reentryHazard). It stays false (the hazard holds) until the host's own
	// setup has run, as during module loading.
	hostGlobalsImmutable atomic.Bool

	// structLits collects every struct / enum literal resolveQualifiedRefs walks
	// past, so Run can check their field sets once the module and namespace
	// tables exist (checkStructLits). Cleared after the check.
	structLits []*parser.StructLit

	// host is the entry-program interpreter for a module sub-interpreter, or
	// nil on the entry program itself. meta.callMain / meta.definedMain resolve
	// against it, so a module (e.g. `jsonrpc`, dispatching a wire method name)
	// can dispatch by name to methods defined in the program that imported it;
	// a cross-boundary `func` value likewise runs in its home via this. Set in
	// loadModule via Host(), so nested module loads still point at the ultimate
	// entry program, not an intermediate module.
	host *Interpreter
	// moduleNS is this sub-interpreter's module stem (e.g. "web"), the display
	// half of the identity its own structs and enums carry on both sides of a
	// module boundary (ownTypeIdentity). Empty on the entry program.
	moduleNS string
	// modulePath is this sub-interpreter's canonical path, the identity half
	// (StructNS is the stem for display, ModPath is the path for identity).
	// Empty on the entry program.
	modulePath string

	// sharedState holds run-scoped state a library needs to share across every
	// interpreter in one run (the entry program and all its module
	// sub-interpreters), keyed by an opaque string. It lives only on the
	// host/root interpreter (HostSharedState resolves through Host()), so it is
	// created fresh each Run and garbage-collected with the root - nothing leaks
	// between runs. This is the escape hatch for a handle-registry that must
	// resolve across a module boundary (kv.Store handles), which a per-Install
	// closure cannot do; a library that instead wants per-interpreter isolation
	// (intl) keeps closing over its own state and does not touch this.
	sharedMu    sync.Mutex
	sharedState map[string]any

	// gate orders the writes to this (host) interpreter's live globals against
	// the tasks spawned in modules that read them while running host code; see
	// hostgate.go. Unused on a module interpreter.
	gate hostGate

	// spawned task registry. Every `spawn { ... }` appends its
	// TaskState here; the CLI scans the slice on shutdown to surface
	// unobserved error tasks (the "loud-fail" stance). The mutex
	// protects the slice itself, not the individual TaskStates (those
	// coordinate via their own `done` channels).
	tasksMu       sync.Mutex
	tasks         []*runtime.TaskState
	taskCompactAt int   // registry length that triggers pruning observed tasks
	spawnTotal    int64 // monotonic count of every task spawned this run (registry prunes, so len(tasks) is not a total); for diagnostics

	// diagReq is set by RequestDiagnostics (wired to SIGUSR1 by the CLI) and
	// checked at loop-iteration / method-call checkpoints. A signal goroutine
	// only stores the flag; the snapshot is printed on the interpreter goroutine,
	// so it reads interpreter state race-free. The per-checkpoint Load is a plain
	// memory load (free on the hot path); the flag is false unless SIGUSR1 fired.
	diagReq atomic.Bool

	// exitReq, when non-zero, is an exit code the CLI asked for from a signal
	// goroutine (RequestExit, used by `jennifer profile` on SIGINT / SIGTERM).
	// The main chain's next loop checkpoint turns it into an `exit`. Read on
	// the host interpreter, so a loop inside a module sees it too.
	exitReq atomic.Int32

	// Profiling (optional dev feature; nil = off, the only cost on the hot
	// path being a nil check). Set via SetProfiler; the concrete collector
	// lives in internal/profile and is wired by `jennifer profile`. The
	// three flags gate the three instrumentation streams so an unused one
	// costs nothing. The statement timer's self/cumulative split
	// accumulates nested-statement time on the frame's CallChain, not here,
	// so parallel `spawn` bodies and concurrent dispatches each use their
	// own chain instead of racing a shared field.
	prof       Profiler
	profStmts  bool
	profCalls  bool
	profAllocs bool
	// profModules propagates the profiler into imported modules'
	// sub-interpreters, so their statements are attributed to their own file
	// positions. Off by default (and left off by `test --coverage`, which
	// reuses the profiler for the entry program only); `jennifer profile`
	// turns it on.
	profModules bool
	// sampler and sampleTick drive `jennifer profile --sample` (sampling.go):
	// nil unless SetSampler installed them, and consulted only behind the
	// prof nil check, so a run without a profiler pays nothing for them.
	sampler    Sampler
	sampleTick *atomic.Int64
	// dbg is the `jennifer debug` engine (debug.go): nil unless SetDebugger
	// installed one, and then every statement goes through debugStmt.
	dbg *Debugger
}

func New() *Interpreter {
	in := &Interpreter{
		Out:               os.Stdout,
		In:                os.Stdin,
		Builtins:          map[string]builtinEntry{},
		LibConstants:      map[string]libConstantEntry{},
		NSBuiltins:        map[nsKey]runtime.Builtin{},
		NSOwned:           map[nsKey]bool{},
		NSInPlace:         map[nsKey]int{},
		NSConsumes:        map[nsKey]int{},
		NSConstants:       map[nsKey]runtime.Value{},
		nsConstErrors:     map[nsKey]error{},
		NSStructs:         map[nsKey]*parser.StructDef{},
		objectTypes:       map[nsKey]bool{},
		knownLibs:         map[string]bool{},
		knownNamespaces:   map[string]bool{},
		libsWithGlobals:   map[string]bool{},
		globalFnsByLib:    map[string]map[string]runtime.Builtin{},
		globalConstsByLib: map[string]map[string]runtime.Value{},
		imported:          map[string]bool{},
		nsPrefixes:        map[string]string{},
		nsAliasedAway:     map[string]string{},
		methods:           map[string]*parser.MethodDef{},
		structs:           map[string]*parser.StructDef{},
		enums:             map[string]*parser.EnumDef{},
	}
	return in
}

// RegisterGlobal attaches a builtin function under the given Jennifer
// library name AND exposes it as a bare-name global. This is
// the high-bar API: it's reserved for `core`'s polymorphic structural
// primitives (`len`, `JENNIFER_VERSION`).
//
// Storage is per-library: the entry goes into `globalFnsByLib[lib][name]`,
// not directly into the global resolution map. processImports copies
// the entry into the resolution map (Builtins) when the library is
// activated by `use lib;`, and runs collision detection against any
// already-active library publishing the same global. The library
// that calls RegisterGlobal also receives a duplicate-`use` collision
// rule (see processImports) - any later `use NAME [as ALIAS];` after
// the first is rejected with "library already in scope."
//
// Exception: if the library is already imported when RegisterGlobal
// runs (auto-loaded `core` at startup), the entry is also written
// directly into the resolution map so the names are immediately live.
func (i *Interpreter) RegisterGlobal(lib, name string, fn runtime.Builtin) {
	if i.globalFnsByLib[lib] == nil {
		i.globalFnsByLib[lib] = map[string]runtime.Builtin{}
	}
	i.globalFnsByLib[lib][name] = fn
	i.knownLibs[lib] = true
	i.libsWithGlobals[lib] = true
	if i.imported[lib] {
		i.Builtins[name] = builtinEntry{Lib: lib, Fn: fn}
	}
}

// RegisterGlobalConst attaches a library-provided constant under the given
// Jennifer library name AND exposes it globally as a bare uppercase
// identifier (e.g. `JENNIFER_VERSION`). Same high bar as
// RegisterGlobal; same per-library storage and collision-at-use semantics.
func (i *Interpreter) RegisterGlobalConst(lib, name string, value runtime.Value) {
	if i.globalConstsByLib[lib] == nil {
		i.globalConstsByLib[lib] = map[string]runtime.Value{}
	}
	i.globalConstsByLib[lib][name] = value
	i.knownLibs[lib] = true
	i.libsWithGlobals[lib] = true
	if i.imported[lib] {
		i.LibConstants[name] = libConstantEntry{Lib: lib, Value: value}
	}
}

// RegisterNamespaced attaches a namespaced builtin. The library
// name doubles as the namespace prefix: `in.RegisterNamespaced("os",
// "platform", fn)` makes the function callable as `os.platform()` once
// the program writes `use os;`. This is the default; almost every
// library uses this and only `core` adds dual RegisterGlobal exposure
// on top.
func (i *Interpreter) RegisterNamespaced(lib, name string, fn runtime.Builtin) {
	i.NSBuiltins[nsKey{NS: lib, Name: name}] = fn
	delete(i.NSOwned, nsKey{NS: lib, Name: name})
	delete(i.NSInPlace, nsKey{NS: lib, Name: name})
	delete(i.NSConsumes, nsKey{NS: lib, Name: name})
	i.knownLibs[lib] = true
	i.knownNamespaces[lib] = true
}

// RegisterNamespacedOwned is RegisterNamespaced for a builtin whose every
// result is private to the caller: built by the call, sharing no backing (no
// bytes array, list, map or struct) with an argument or with interpreter
// state. A binding site (`def x init lib.fn(...)`, `$x = lib.fn(...)`) then
// stores the result without the defensive copy (M30.6). Mark a builtin only
// once audited, with a test that mutates the result and checks the arguments;
// its internal/libsig line carries `owned` to match.
func (i *Interpreter) RegisterNamespacedOwned(lib, name string, fn runtime.Builtin) {
	i.RegisterNamespaced(lib, name, fn)
	i.NSOwned[nsKey{NS: lib, Name: name}] = true
}

// RegisterNamespacedInPlace is RegisterNamespacedOwned for a builtin that may
// also change argument arg (0-based) in place and return it (M30.29). In
// `$v = lib.fn(..., $v, ...)`, where nothing else can see the old value of
// `$v`, the call site hands the variable's value over (BuiltinCtx.Moved
// reports it) instead of the builtin copying it first; every other call passes
// a value the builtin must not change, as for any builtin. The builtin changes
// a moved argument only once it can no longer fail, so a catch never observes
// a half-changed value, and returns it as its result.
func (i *Interpreter) RegisterNamespacedInPlace(lib, name string, arg int, fn runtime.Builtin) {
	i.RegisterNamespacedOwned(lib, name, fn)
	i.NSInPlace[nsKey{NS: lib, Name: name}] = arg + 1
}

// RegisterNamespacedConsuming is RegisterNamespaced for a builtin that keeps
// argument arg (0-based) beyond the call, as channel.send queues its value
// (M31.11). Where that argument is the last use of an owned method local
// (parser.QualifiedCallExpr.LastUseArg), the call site hands its value over
// (BuiltinCtx.Moved reports it) and the builtin keeps it without the copy it
// otherwise takes.
func (i *Interpreter) RegisterNamespacedConsuming(lib, name string, arg int, fn runtime.Builtin) {
	i.RegisterNamespaced(lib, name, fn)
	i.NSConsumes[nsKey{NS: lib, Name: name}] = arg + 1
}

// RegisterNamespacedConst attaches a namespaced constant. Same
// gating model as RegisterNamespaced - the constant is reachable only as
// `<lib>.NAME` and only after `use <lib>;`.
func (i *Interpreter) RegisterNamespacedConst(lib, name string, value runtime.Value) {
	i.NSConstants[nsKey{NS: lib, Name: name}] = value
	delete(i.nsConstErrors, nsKey{NS: lib, Name: name})
	i.knownLibs[lib] = true
	i.knownNamespaces[lib] = true
}

// RegisterNamespacedConstError attaches a namespaced constant whose every
// read throws err (raised like a builtin's error, so an error naming its kind
// keeps it): a host fact the program cannot be given as a value, such as
// `os.ARGS` when an argument is not valid UTF-8.
func (i *Interpreter) RegisterNamespacedConstError(lib, name string, err error) {
	i.NSConstants[nsKey{NS: lib, Name: name}] = runtime.Null()
	i.nsConstErrors[nsKey{NS: lib, Name: name}] = err
	i.knownLibs[lib] = true
	i.knownNamespaces[lib] = true
}

// RegisterNamespacedStruct attaches a library-provided struct
// definition behind `<lib>.`. User code then writes
// `def x as <lib>.<name>;` to declare a variable of that type and
// `<lib>.<name>{ field: expr, ... }` to construct one. Field access,
// chained lvalues, value semantics, and deep-const all reuse the
// user-struct machinery; the difference is only the lookup
// path. Same gating model as the other Register* methods: active
// only after `use <lib>;`. Field shape is fixed at registration
// time; the library can't add fields later.
func (i *Interpreter) RegisterNamespacedStruct(lib, name string, fields []types.Field) {
	def := &parser.StructDef{Name: name, Fields: make([]parser.StructField, len(fields))}
	for k, f := range fields {
		def.Fields[k] = parser.StructField{Name: f.Name, Type: f.Type}
		if f.Default != "" {
			def.Fields[k].Default = libraryDefault(lib, name, f)
			def.Fields[k].DefaultText = f.Default
			def.Fields[k].DefaultMemo = &atomic.Value{}
		}
	}
	i.NSStructs[nsKey{NS: lib, Name: name}] = def
	i.knownLibs[lib] = true
	i.knownNamespaces[lib] = true
}

// RegisterNamespacedObject registers an opaque, library-owned object type
// (e.g. json.Value). It registers like a fieldless namespaced struct so
// `def r as json.Value` parses and type-checks, but the runtime values are
// KindObject (built via interpreter.ObjectVal) - operators, `[index]`, and
// `.field` all reject them, and only the owning library's accessors reach
// inside. The library supplies the values through its own builtins. An
// optional display func renders the wrapped payload for Display() (REPL echo,
// `%v`); pass nil to fall back to the bare `<ns.name>` form.
func (i *Interpreter) RegisterNamespacedObject(lib, name string, display runtime.ObjectDisplayer) {
	i.RegisterNamespacedStruct(lib, name, nil)
	i.objectTypes[nsKey{NS: lib, Name: name}] = true
	runtime.RegisterObjectDisplayer(lib, name, display)
}

// SetNativeObjectZero records the payload an uninitialised `def x as ns.name;`
// of a native object type holds (json / toml / yaml register a null node, xml
// an empty text node), so the zero value is an ordinary payload of that type
// rather than a special case the library has to recognise.
func (i *Interpreter) SetNativeObjectZero(lib, name string, zero runtime.NativeObject) {
	objectZeros.Store(lib+"."+name, zero)
}

// objectZeros is keyed by "ns.name"; package-level for the same reason as
// objectDisplayers (a library registers the same immutable zero per
// interpreter).
var objectZeros sync.Map

// zeroObject is the zero value of an opaque object type.
func zeroObject(ns, name string) runtime.Value {
	if z, ok := objectZeros.Load(ns + "." + name); ok {
		return runtime.NativeObjectVal(ns, name, z.(runtime.NativeObject))
	}
	return runtime.ObjectVal(ns, name, runtime.Null())
}

// isObjectType reports whether (ns, name) names a registered opaque object
// type rather than an ordinary namespaced struct.
func (i *Interpreter) isObjectType(ns, name string) bool {
	return i.objectTypes[nsKey{NS: ns, Name: name}]
}

// IsObjectType reports whether (ns, name) names a registered opaque object
// type (json.Value) rather than an ordinary namespaced struct; `jennifer doc`
// lists the two kinds apart.
func (i *Interpreter) IsObjectType(ns, name string) bool {
	return i.isObjectType(ns, name)
}

// LookupNamespacedBuiltin returns the registered builtin for
// (namespace, name) or nil if none is registered. Test-only convenience
// so libraries with namespaced builtins can be exercised end-to-end
// without exporting the internal nsKey type.
func (i *Interpreter) LookupNamespacedBuiltin(ns, name string) runtime.Builtin {
	return i.NSBuiltins[nsKey{NS: ns, Name: name}]
}

// availableLibsString returns a sorted, comma-separated list of registered
// library names for use in error messages. "(none)" if nothing was
// installed.
func (i *Interpreter) availableLibsString() string {
	names := i.KnownLibraries()
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// KnownLibraries returns the names a `use NAME;` accepts - every library
// installed on this interpreter - sorted.
func (i *Interpreter) KnownLibraries() []string {
	names := make([]string, 0, len(i.knownLibs))
	for n := range i.knownLibs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// unhandledLoopFlowError converts a `break` or `continue` that
// reached a boundary it shouldn't have crossed (top of Run, top of a
// method body) into a positioned runtime error. Both signals are only
// valid inside a loop; reaching anywhere else means the source has a
// stray statement.
func unhandledLoopFlowError(r blockResult) error {
	kw := "break"
	if r.hasContinue {
		kw = "continue"
	}
	file, line, col := posFor(r.flow)
	return &runtime.RuntimeError{
		Msg:  fmt.Sprintf("`%s` is only valid inside a loop", kw),
		File: file, Line: line, Col: col,
	}
}

// canonicalErrorStructDef returns the StructDef the runtime hoists at
// startup. Field order matches the spec:
// kind, message, file, line, col.
func canonicalErrorStructDef() *parser.StructDef {
	str := types.PrimitiveType(types.TypeString)
	in := types.PrimitiveType(types.TypeInt)
	return &parser.StructDef{
		Name: runtime.ErrorStructName,
		Fields: []parser.StructField{
			{Name: "kind", Type: str},
			{Name: "message", Type: str},
			{Name: "file", Type: str},
			{Name: "line", Type: in},
			{Name: "col", Type: in},
		},
	}
}

// checkStructCycles rejects any struct that would contain itself by value -
// directly (`def struct Node { next as Node }`) or mutually (A holds a B that
// holds an A). Such a struct has no finite zero value under value semantics
// (there is no null / pointer struct field to terminate it), so materializing it
// would recurse forever and stack-overflow; this turns that fatal crash into a
// positioned, actionable error. Recursion *through* a `list` / `map` / `task`
// field is fine - those have a finite (empty / handle) zero - so only a direct
// struct-typed field is a by-value edge, and a module- or library-struct field
// (namespace / module path set) cannot cycle back to a local struct. Runs once
// after all top-level structs are hoisted, so mutual cycles across the whole set
// are visible.
func (i *Interpreter) checkStructCycles() error {
	const white, gray, black = 0, 1, 2
	color := make(map[string]int, len(i.structs))
	var visit func(name string) error
	visit = func(name string) error {
		def, ok := i.structs[name]
		if !ok {
			return nil // not a local struct; unknown-type errors surface elsewhere
		}
		color[name] = gray
		for _, f := range def.Fields {
			t := f.Type
			// Only a direct, local user struct field forms a by-value edge.
			if !i.localTypeRef(t) {
				continue
			}
			switch color[t.StructName] {
			case gray:
				return &runtime.RuntimeError{
					Msg: fmt.Sprintf("struct %q cannot contain itself by value (field %q is %q); a by-value struct cycle has no finite zero value - use `list of %s` (or a `map`) for recursive data",
						name, f.Name, t.StructName, t.StructName),
					File: f.File, Line: f.Line, Col: f.Col,
				}
			case white:
				if err := visit(t.StructName); err != nil {
					return err
				}
			}
		}
		color[name] = black
		return nil
	}
	// Sorted so the reported cycle is stable across runs (map order is random).
	names := make([]string, 0, len(i.structs))
	for name := range i.structs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if color[name] == white {
			if err := visit(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkEnumZeroCycles rejects an enum whose zero value (its first declared
// variant, payload zeroed) would recurse forever. A recursive enum is fine as
// long as its first variant is a safe base case (`enum List { Nil, Cons { tail
// as List } }` zeroes to Nil), but an enum whose *first* variant contains the
// enum by value - directly or through a struct / another enum's first variant -
// has no finite zero and would stack-overflow at materialisation. Only local
// by-value edges count (a `list` / `map` field, or a module / library type,
// terminates); struct-only cycles are already caught by checkStructCycles, so
// this runs after it and surfaces the enum-involving ones.
func (i *Interpreter) checkEnumZeroCycles() error {
	const white, gray, black = 0, 1, 2
	color := make(map[string]int)
	// localNamedDep returns ("E"|"S", name, true) when t is a direct local enum
	// or struct field type - the only by-value zero edges.
	localNamedDep := func(t types.Type) (string, string, bool) {
		if !i.localTypeRef(t) {
			return "", "", false
		}
		if _, ok := i.enums[t.StructName]; ok {
			return "E", t.StructName, true
		}
		if _, ok := i.structs[t.StructName]; ok {
			return "S", t.StructName, true
		}
		return "", "", false
	}
	var visit func(kind, name, rootEnum string) error
	visit = func(kind, name, rootEnum string) error {
		key := kind + ":" + name
		switch color[key] {
		case gray:
			ed := i.enums[rootEnum]
			file, line, col := "", 0, 0
			if ed != nil {
				file, line, col = posFor(ed)
			}
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("enum %q has no finite zero value: its first variant recurses into itself by value; put a payload-less (or non-recursive) variant first, or recurse through a `list` / `map` field", rootEnum),
				File: file, Line: line, Col: col,
			}
		case black:
			return nil
		}
		color[key] = gray
		// An enum's zero uses only its first variant; a struct's uses all fields.
		var deps []parser.StructField
		if kind == "E" {
			if ed := i.enums[name]; ed != nil && len(ed.Variants) > 0 {
				deps = ed.Variants[0].Fields
			}
		} else if sd := i.structs[name]; sd != nil {
			deps = sd.Fields
		}
		for _, f := range deps {
			if dk, dn, ok := localNamedDep(f.Type); ok {
				if err := visit(dk, dn, rootEnum); err != nil {
					return err
				}
			}
		}
		color[key] = black
		return nil
	}
	names := make([]string, 0, len(i.enums))
	for name := range i.enums {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if color["E:"+name] == white {
			if err := visit("E", name, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// posFor extracts (file, line, col) from any AST node. Used to construct
// positioned runtime errors that point at the right source file - important
// when an error originates inside an imported `.j` file.
func posFor(n parser.Node) (file string, line, col int) {
	line, col = n.Pos()
	return n.Filename(), line, col
}

// UnwaitedTaskErrors is the exit-time loud-fail scan for a program that ran to
// its end: it waits for every spawned task nobody observed (never task.wait'd
// or task.discard'd) to finish, and returns the errors those that failed hold.
// The CLI prints each to stderr and exits non-zero; an *ExitSignal among them
// (`exit` called inside a spawn body) supplies the exit code instead. Observed
// tasks are skipped without waiting - task.discard is the fire-and-forget
// escape hatch. Because it waits, a task that never finishes (an endless loop,
// or one blocked in a syscall such as net.accept) holds the program at its end
// until it is discarded or its socket is closed.
func (i *Interpreter) UnwaitedTaskErrors() []error {
	return i.unwaitedTaskErrors(true)
}

// FinishedTaskErrors is the scan for a program that ended early - by `exit` or
// an uncaught error: it reports the errors of unobserved tasks that have
// already finished and does not wait for those still running, which the
// process exit then abandons. `exit` ends the whole program, so a spawn that
// cannot finish (blocked in a syscall no cancellation reaches) must not keep it
// alive.
func (i *Interpreter) FinishedTaskErrors() []error {
	return i.unwaitedTaskErrors(false)
}

func (i *Interpreter) unwaitedTaskErrors(wait bool) []error {
	return i.takeTaskErrors(wait, false)
}

// TakeTaskErrors is UnwaitedTaskErrors (wait true) or FinishedTaskErrors (wait
// false) that also marks every task it reports observed, so a later scan does
// not report it again: the test runner scans after each test.
func (i *Interpreter) TakeTaskErrors(wait bool) []error {
	return i.takeTaskErrors(wait, true)
}

// AbandonTaskErrors is the test runner's scan after a test that failed: it
// returns the errors of the unobserved tasks that have finished and marks every
// unobserved task observed, those still running too, without waiting. A test
// that failed before it stopped a server leaves the task serving it blocked:
// waiting would hold the run forever, and a task left unobserved would hold
// the next test's scan instead. An error a given-up task ends with later is
// not reported; its test has failed already.
func (i *Interpreter) AbandonTaskErrors() []error {
	errs := i.takeTaskErrors(false, true)
	h := i.Host()
	h.tasksMu.Lock()
	for _, t := range h.tasks {
		if t != nil {
			t.Observed.Store(true)
		}
	}
	h.tasksMu.Unlock()
	return errs
}

// takeTaskErrors scans the run's registry, which lives on the entry program
// (a task spawned inside a module registers there too). Waiting, it repeats
// until a pass finds no task it has not seen: a task it waited for may have
// spawned another meanwhile.
func (i *Interpreter) takeTaskErrors(wait, mark bool) []error {
	h := i.Host()
	seen := map[*runtime.TaskState]bool{}
	var errs []error
	for {
		h.tasksMu.Lock()
		snapshot := append([]*runtime.TaskState(nil), h.tasks...)
		h.tasksMu.Unlock()
		fresh := false
		for _, t := range snapshot {
			if t == nil || seen[t] || t.Observed.Load() {
				continue
			}
			if wait {
				// A task already done receives on its closed channel at once, so
				// this is no slower than a done check in the common case.
				<-t.Done
			} else {
				select {
				case <-t.Done:
				default:
					continue // still running: abandoned by the process exit
				}
			}
			seen[t] = true
			fresh = true
			// The task that owns t may have waited for or discarded it while
			// this scan waited: then it is observed, not an unseen error.
			if t.Observed.Load() {
				continue
			}
			if mark {
				t.Observed.Store(true)
			}
			if t.Err != nil {
				errs = append(errs, t.Err)
			}
		}
		if !wait || !fresh {
			return errs
		}
	}
}

// MarkObserved flips the Observed flag on a task so the exit-time
// loud-fail skips it. Used by task.wait (success or rethrow) and
// task.discard once those ship in Phase 3. Exposed here so the
// `task` library can flip the flag without exporting the field
// directly.
func (i *Interpreter) MarkObserved(t *runtime.TaskState) { t.MarkObserved() }

// RegisterTaskForTest is the registry-side hook tests use to inject
// a pre-constructed TaskState (already Done, holding a synthetic
// error) so the registry-scan path can be exercised without going
// through evalSpawn. Production code uses registerTask via
// evalSpawn.
func (i *Interpreter) RegisterTaskForTest(t *runtime.TaskState) { i.registerTask(t) }

// CallByName invokes a top-level user method by name, with no
// arguments. Exported so libraries that need to dispatch by string
// name can do so - the `testing` library uses this to run
// user-defined test methods.
//
// The method must exist and take zero parameters; anything else
// surfaces as a positioned runtime error. The call runs against the
// interpreter's global env (same shape as calling the method from
// top-level source), and every downstream error (runtime.RuntimeError,
// ErrorSignal, ExitSignal) propagates unchanged. The caller
// decides how to classify each sentinel.
func (i *Interpreter) CallByName(name string) (runtime.Value, error) {
	m, ok := i.methods[name]
	if !ok {
		return runtime.Value{}, fmt.Errorf("function %q is not defined", name)
	}
	if len(m.Params) != 0 {
		return runtime.Value{}, fmt.Errorf("function %q takes %d parameter(s); CallByName only invokes zero-parameter functions", name, len(m.Params))
	}
	return i.callMethodWithDepth(m, nil)
}

// CallByNameWith invokes a top-level user method by name, binding args to its
// parameters in order with the same arity and declared-type checks as a normal
// call. The variadic sibling to CallByName (which stays the zero-arg compat
// entrypoint); used by testing.runWith and framework dispatchers that reach
// methods by string name with runtime-computed argument lists.
func (i *Interpreter) CallByNameWith(name string, args ...runtime.Value) (runtime.Value, error) {
	return i.CallByNameWithDepth(name, nil, args...)
}

// CallByNameWithDepth is CallByNameWith threading the caller's call-depth
// counter (see BuiltinCtx.Depth), so recursion that bounces through meta.call
// keeps accumulating on the caller's goroutine-local counter and trips the
// catchable depth guard instead of overflowing the Go stack. A nil counter
// starts fresh (a true root entry).
func (i *Interpreter) CallByNameWithDepth(name string, callerDepth *CallChain, args ...runtime.Value) (runtime.Value, error) {
	return i.CallByNameWithRoot(name, callerDepth, nil, args...)
}

// CallByNameWithRoot is CallByNameWithDepth with an explicit caller global frame
// (see callMethodWithDepthRoot). meta.call threads BuiltinCtx.root so a by-name
// call from inside a spawn body resolves against that goroutine's snapshot, not
// the live i.global.
func (i *Interpreter) CallByNameWithRoot(name string, callerDepth *CallChain, callerRoot *Environment, args ...runtime.Value) (runtime.Value, error) {
	m, ok := i.methods[name]
	if !ok {
		return runtime.Value{}, fmt.Errorf("function %q is not defined", name)
	}
	return i.callMethodWithDepthRoot(m, nil, callerDepth, callerRoot, 0, args...)
}

// CallMethodWith dispatches an already-resolved *MethodDef with the given args,
// skipping the name-map lookup CallByNameWith does. CallByNameWith delegates
// here after its lookup.
func (i *Interpreter) CallMethodWith(m *parser.MethodDef, args ...runtime.Value) (runtime.Value, error) {
	return i.callMethodWithDepth(m, nil, args...)
}

// callMethodWithDepth is the shared dispatch core. callerDepth threads the
// caller's goroutine-local call-depth counter (env.depth at the dispatch site)
// so a call chain that re-enters the interpreter across a boundary - a module
// call (dispatchModuleMethod), meta.call / meta.callMain - keeps accumulating on
// one counter and trips the catchable call-depth guard, while staying isolated
// from other goroutines (each spawn worker carries its own counter). A nil
// callerDepth mints a fresh counter: the correct behavior at a true root entry
// (the CLI invoking the entry program, a `testing` harness) where there is no
// caller chain to continue and each entry should stand alone.
func (i *Interpreter) callMethodWithDepth(m *parser.MethodDef, callerDepth *CallChain, args ...runtime.Value) (runtime.Value, error) {
	return i.callMethodWithDepthRoot(m, nil, callerDepth, nil, 0, args...)
}

// callMethodWithDepthRoot is callMethodWithDepth with an explicit caller global
// frame. callerRoot is the effective global the callee frame should parent at:
// the caller's goroutine-local snapshot when a builtin re-enters the SAME
// interpreter from inside a spawn body (Invoke of a func-value argument,
// meta.call), so the callee reads and writes that snapshot rather than the live
// i.global (which another goroutine's spawn body would otherwise race). nil
// parents at i.global, the right frame for a cross-interpreter dispatch (a module
// call, meta.callMain), which must use the callee interpreter's own global.
// moveArg is 1 + the index of an argument taken by move (parser.CallExpr.MoveArg:
// that parameter binds it without the value-semantics copy), 0 for none, or
// spreadLast.
func (i *Interpreter) callMethodWithDepthRoot(m *parser.MethodDef, captured []Binding, callerDepth *CallChain, callerRoot *Environment, moveArg int, args ...runtime.Value) (runtime.Value, error) {
	spread := moveArg == spreadLast
	args, err := i.withOmitted(m, args)
	if err != nil {
		return runtime.Value{}, err
	}
	if !m.TakesArgs(len(args), spread) {
		// A *runtime.RuntimeError (not a plain fmt.Errorf) so this is catchable by a
		// surrounding try/catch, exactly like the same-interpreter callUserMethod
		// path. This dispatch entry is reached for a cross-module method call and
		// for a func value called across a module boundary (evalCallValue); a plain
		// error here escapes every try/catch (execTry catches only *runtime.RuntimeError /
		// *ErrorSignal), so a wrong-arity handler passed to, e.g., web.onError would
		// leave the request unanswered instead of raising a catchable error.
		mf, ml, mc := posFor(m)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  m.Arity().Fault(fmt.Sprintf("function %q", m.Name), "parameter(s)", len(args), spread),
			File: mf, Line: ml, Col: mc,
		}
	}
	if len(m.TypeParams) > 0 {
		generic := m
		if m = rememberedInstance(generic, args, spread); m == nil {
			m, err = i.instanceFor(generic, args, genericCall{name: generic.Name, spread: spread, at: generic, argAt: func(int) parser.Node { return generic }})
		}
		if err != nil {
			return runtime.Value{}, err
		}
	}
	if m.FuncVariadic() && !spread {
		if args, err = collectValues(m, args); err != nil {
			return runtime.Value{}, err
		}
		if moveArg >= len(m.Params) {
			moveArg = 0 // one element of the list, whose others are the caller's
		}
	}
	if i.global == nil {
		i.global = NewEnvironment(nil)
	}
	parent := effectiveGlobal(i.global)
	if callerRoot != nil {
		parent = callerRoot
	}
	callFrame := borrowBlockEnv(parent, len(m.Params)+len(m.Captured))
	dc := callerDepth
	if dc == nil {
		dc = newDepthCounter()
	}
	callFrame.depth = dc
	// The caller may be another interpreter (a func value or meta.call across
	// a module boundary), so the arguments may alias host globals.
	borrowCtx := i.boundaryBorrowCtx(m)
	callFrame.borrowDefs = borrowCtx
	for idx, p := range m.Params {
		args[idx] = nullToFunc(args[idx], p.Type)
		if !args[idx].MatchesDeclared(p.Type) {
			releaseBlockEnv(callFrame)
			// Catchable *runtime.RuntimeError (see the arity check above): a plain error
			// would escape a surrounding try/catch on the cross-boundary path.
			return runtime.Value{}, argMismatch(m, idx, p.Type, args[idx])
		}
		var bound runtime.Value
		owned := true
		if moveArg == idx+1 {
			bound = stampDeclaredType(args[idx], p.Type) // taken by move: no copy
		} else {
			var borrowed bool
			var n int64
			bound, n, borrowed = i.bindArg(args[idx], p, borrowCtx)
			owned = !borrowed
			if !borrowed {
				i.accountCopy(callFrame, bound, n)
				i.recordParamCopy(args[idx], p)
				if b := dc.budget; b != nil {
					b.Add(n)
				}
			}
		}
		if err := callFrame.DefineAt(idx, p.Name, bound, p.Type, false); err != nil {
			releaseBlockEnv(callFrame)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), Line: p.Line, Col: p.Col}
		}
		if owned {
			callFrame.markOwned(idx)
		}
	}
	bindCaptured(callFrame, m, captured)
	// Count this cross-boundary dispatch as one call-depth unit: it adds Go
	// stack frames just like an ordinary call, so recursion that bounces through
	// the dispatch entry (meta.call self-recursion, a module method that calls
	// back via meta.callMain) trips the catchable guard instead of overflowing
	// the Go stack fatally. Balanced by the decrement below on every exit path.
	dc.n++
	if dc.n > limits.MaxCallDepth || stackTooDeep(dc) {
		dc.n--
		releaseBlockEnv(callFrame)
		// No call node reaches this entry: the error points at the function
		// being entered.
		file, line, col := posFor(m)
		return runtime.Value{}, &runtime.RuntimeError{
			Kind: "limit",
			Msg:  fmt.Sprintf("call stack too deep: exceeded the depth limit of %d nested calls, blocks, and expressions (possible infinite recursion)", limits.MaxCallDepth),
			File: file, Line: line, Col: col,
		}
	}
	if err := chainBytesLimitErr(callFrame); err != nil {
		dc.n--
		releaseBlockEnv(callFrame)
		err.File, err.Line, err.Col = posFor(m)
		return runtime.Value{}, err
	}
	res, err := i.execBlock(m.Body, callFrame)
	dc.n--
	releaseBlockEnv(callFrame)
	if err != nil {
		return runtime.Value{}, err
	}
	if res.hasBreak || res.hasContinue {
		return runtime.Value{}, unhandledLoopFlowError(res)
	}
	if res.hasReturn {
		return takeReturn(dc), nil
	}
	return i.fallOff(m)
}

// MethodNames returns the names of every top-level user method
// currently defined. Exported so a test runner can enumerate tests
// (e.g. by common prefix) without a separate registration mechanism.
// Order matches the map iteration order (not source order); callers
// that need stable ordering should sort the result.
func (i *Interpreter) MethodNames() []string {
	out := make([]string, 0, len(i.methods))
	for name := range i.methods {
		out = append(out, name)
	}
	return out
}

// HasMethod reports whether a top-level user method with the given name is
// defined. The companion to CallByName / CallByNameWith, so a dispatcher can
// validate a handler name before invoking it (meta.defined builds on this).
func (i *Interpreter) HasMethod(name string) bool {
	_, ok := i.methods[name]
	return ok
}

// Host returns the entry-program interpreter: this interpreter itself when it
// is the entry program (or the REPL), or the program that transitively
// imported this module. meta.callMain / meta.definedMain use it so a framework
// module can reach the entry program's top-level methods (its request
// handlers) - a capability module isolation otherwise denies, granted only
// through this explicit primitive.
func (i *Interpreter) Host() *Interpreter {
	if i.host != nil {
		return i.host
	}
	return i
}

// HostSharedState returns run-scoped state stored on the host/root interpreter
// under key, creating it via mk on first use. Every interpreter in a run (the
// entry program and its module sub-interpreters) resolves the same host, so a
// library that stores a handle-registry here shares it across the whole run -
// which is what lets a kv.Store handle opened in the entry program resolve
// inside a module (a per-Install closure cannot, since each interpreter Installs
// its own). Fresh each Run (the host is created per run and GC'd with it), so
// nothing leaks between runs. Guarded by the host's sharedMu, so it is safe to
// call from a spawn body.
func (i *Interpreter) HostSharedState(key string, mk func() any) any {
	h := i.Host()
	h.sharedMu.Lock()
	defer h.sharedMu.Unlock()
	if h.sharedState == nil {
		h.sharedState = map[string]any{}
	}
	if v, ok := h.sharedState[key]; ok {
		return v
	}
	v := mk()
	h.sharedState[key] = v
	return v
}

// CallHostWith invokes an entry-program method by name from a module, binding
// args to its parameters. A module's own structs carry the same identity in the
// module and in the entry program, so the arguments and the result cross as
// they are. On the entry program itself (Host() == i) it is just
// CallByNameWith. Backs meta.callMain.
func (i *Interpreter) CallHostWith(name string, args ...runtime.Value) (runtime.Value, error) {
	return i.CallHostWithDepth(name, nil, args...)
}

// CallHostWithDepth is CallHostWith threading the caller's call-depth counter
// (see BuiltinCtx.Depth); meta.callMain passes it so a handler dispatched into
// the host keeps accumulating call depth on the caller's goroutine-local counter
// (recursion through the hop still trips the catchable guard) while staying
// isolated from other concurrent workers. A nil counter starts fresh.
func (i *Interpreter) CallHostWithDepth(name string, callerDepth *CallChain, args ...runtime.Value) (runtime.Value, error) {
	host := i.Host()
	if host == i {
		return i.CallByNameWithDepth(name, callerDepth, args...)
	}
	// The global frame depends on the chain: the live one, the task's own
	// snapshot, or the live one read-only (hostgate.go).
	root, ro := host.enterHost(callerDepth)
	if ro {
		defer host.exitHost(callerDepth)
	}
	return host.CallByNameWithRoot(name, callerDepth, root, args...)
}

// SetModuleContext marks this interpreter as running a module (rather than a
// script), which permits `export`. The `jennifer test` white-box overlay path
// uses it: a `MODULE_test.j` spliced onto its `MODULE.j` is run as the module
// it tests, so the module's `export` markers are legal.
func (i *Interpreter) SetModuleContext(b bool) { i.isModule = b }

func (i *Interpreter) Run(prog *parser.Program) error {
	if i.Out == nil {
		i.Out = os.Stdout
	}
	if i.Err == nil {
		i.Err = os.Stderr
	}
	if i.In == nil {
		i.In = os.Stdin
	}
	// `export` publishes a module's names; it is meaningless in a script.
	// A module interpreter (loadModule) sets isModule; a script (CLI Run) or
	// the REPL does not, so an `export` here is a positioned error.
	if !i.isModule {
		if err := rejectExportInScript(prog); err != nil {
			return err
		}
	}
	// the scope-analysis pass runs here so callers that
	// obtained a *Program via parser.Parse (which itself does not
	// resolve) still get slot annotations before execution.
	// Idempotent - re-resolving an already-resolved program produces
	// the same annotations.
	if err := parser.Resolve(prog); err != nil {
		return err
	}
	if err := i.processImports(prog, false); err != nil {
		return err
	}
	// Structs: hoist before methods so a method body can reference a
	// struct type declared later in source order.
	//
	// The canonical `Error` struct is hoisted first - the
	// runtime wraps every catchable runtime error into a value of this
	// type, so it must be in scope from the program's very first
	// statement. User code may not redefine it; the existing
	// duplicate-struct check catches that as "struct \"Error\" is
	// defined more than once".
	if _, exists := i.structs[runtime.ErrorStructName]; !exists {
		i.structs[runtime.ErrorStructName] = canonicalErrorStructDef()
	}
	for _, s := range prog.Structs {
		if _, exists := i.structs[s.Name]; exists {
			file, line, col := posFor(s)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("struct %q is defined more than once", s.Name), File: file, Line: line, Col: col}
		}
		i.structs[s.Name] = s
	}
	// Enums are hoisted alongside structs and share the type namespace, so an
	// enum may not collide with a struct (or another enum) of the same name.
	for _, e := range prog.Enums {
		if _, exists := i.structs[e.Name]; exists {
			file, line, col := posFor(e)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("enum %q collides with a struct of the same name", e.Name), File: file, Line: line, Col: col}
		}
		if _, exists := i.enums[e.Name]; exists {
			file, line, col := posFor(e)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("enum %q is defined more than once", e.Name), File: file, Line: line, Col: col}
		}
		i.enums[e.Name] = e
	}
	if err := i.checkStructCycles(); err != nil {
		return err
	}
	if err := i.checkEnumZeroCycles(); err != nil {
		return err
	}
	if err := i.checkFieldDefaults(prog); err != nil {
		return err
	}
	// Methods: collect first so call order doesn't matter
	for _, m := range prog.Methods {
		if _, exists := i.methods[m.Name]; exists {
			file, line, col := posFor(m)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("function %q is defined more than once", m.Name), File: file, Line: line, Col: col}
		}
		if err := i.checkMethodNoShadow(m); err != nil {
			return err
		}
		i.methods[m.Name] = m
	}
	i.global = NewEnvironment(nil)
	if i.loading {
		i.global.depth.initOf = i.modReg.active
	}
	// Pre-size the global slot slice so top-level `def`s fill fixed slots
	// instead of growing the slice one entry at a time (O(n^2) for n globals).
	if prog.NumGlobals > 0 {
		i.global.slots = make([]Binding, prog.NumGlobals)
	}
	// Module imports load (and their modules initialise) before this
	// program's body runs - depth-first post-order, so an imported module
	// is fully initialised before the code that imports it.
	if err := i.loadModuleImports(prog); err != nil {
		return err
	}
	// Pre-resolve every QualifiedCallExpr / QualifiedConstRefExpr against the
	// now-populated namespace / builtin / const tables and module-alias table so
	// the runtime skips the per-access lookup on the hot path. Runs after
	// processImports (library namespaces) AND loadModuleImports (module aliases +
	// their loaded const values), since both dictate which prefixes are valid and
	// module-const stamping needs the imported module's constants to exist.
	i.resolveQualifiedRefs(prog)
	if err := i.checkGenerics(prog); err != nil {
		return err
	}
	// Every literal names its struct / variant statically, and must name every
	// field exactly, so a wrong field set is a load-time error rather than one
	// that waits for the branch holding the literal to run.
	if err := i.checkStructLits(); err != nil {
		return err
	}
	// Per-function escape analysis for read-only-parameter borrow: mark each
	// method that (transitively over its named calls) mutates no global, so its
	// never-written params may be borrowed. Runs after loadModuleImports +
	// resolveQualifiedRefs so module-alias and namespace tables are populated
	// (module calls and callback builtins are the analysis's unsafe cases). It
	// runs for modules too: a module has no mutable top-level global of its own,
	// but a method that reaches meta.callMain can mutate a *host* global its
	// borrowed argument aliases, and only this analysis (which flags callMain /
	// meta.call / callback builtins) catches that - entryGlobalsImmutable is
	// about the local interpreter's globals and would miss it.
	if !i.isModule && !hasMutableTopLevelGlobal(prog) {
		i.entryGlobalsImmutable = true
		// No task can write a host global that is not there (reentryHazard).
		i.hostGlobalsImmutable.Store(true)
	} else {
		i.computeEntryGlobalSafe(prog)
		i.stampTopMoves(prog)
		i.stampArgSnapshots(prog)
	}
	i.stampStableLists(prog)
	i.methodWrites, i.writeNames = nil, nil
	// Stamp every declared struct type once, single-threaded, before any
	// statement (and therefore any spawn) runs, so the per-execution
	// re-resolve in execDefine is a guarded no-op and a shared type node
	// reached from concurrent goroutines never write-races.
	if err := i.resolveDeclaredTypesOnce(prog); err != nil {
		return err
	}
	if err := i.checkOptionalParams(prog); err != nil {
		return err
	}
	// Stamp each spawn with the globals it needs so the snapshot copies only
	// those, not the whole global frame. Runs after resolveQualifiedRefs (the
	// analysis consults module aliases + namespaces). Single-threaded here,
	// before any spawn; falls back to copy-all for any body it cannot bound.
	i.computeSpawnCaptures(prog)
	// Finish the enum-pattern matches the resolver had to defer: their subject's
	// enum is declared in a module, which only exists now that the imports are
	// loaded and the declared types are stamped. This is where a cross-module
	// `match` gets the same variant-name, duplicate-coverage and exhaustiveness
	// checking a same-file one gets at parse time.
	if err := i.validatePendingEnumMatches(prog); err != nil {
		return err
	}
	if i.prof != nil {
		i.declareProfileFuncs(prog)
		i.prof.Start(time.Now())
	}
	if i.dbg != nil {
		i.registerDebug(prog)
	}
	res, err := i.execStmts(prog.TopLevel, i.global)
	// Top-level `defer`s run at program end, on every exit path (including an
	// `exit`, which finishFrame preserves over a failing defer).
	if len(i.global.deferred) > 0 {
		res, err = i.finishFrame(i.global, res, err)
	}
	if err != nil {
		return err
	}
	if res.hasBreak || res.hasContinue {
		return unhandledLoopFlowError(res)
	}
	return nil
}

// processImports walks `use NAME [as ALIAS];` statements and updates the
// interpreter's import / namespace tables. Shared by Run (one-shot batch
// mode) and EvalInteractive (REPL); the `repl` flag tunes a couple of
// behaviours - the REPL silently re-imports a library a user already
// `use`d (so re-running a snippet works), while batch mode would too,
// since `imported` is just a set.
//
// Namespace-aware rules:
//   - `use os;` activates prefix "os" -> namespace "os".
//   - `use os as o;` activates prefix "o" -> namespace "os" and records
//     that the canonical name "os" has been aliased. After the alias,
//     `os.foo()` is rejected with a "did you mean `o`?" hint.
//   - The prefix has to be unique among active namespaces; two libs
//     fighting for the same prefix is a positioned error.
func (i *Interpreter) processImports(prog *parser.Program, repl bool) error {
	// alreadyImported snapshots `imported` at entry. In batch mode it's empty;
	// in REPL it's whatever earlier inputs already activated. The
	// alias-with-globals rule uses this to silently no-op a repeated
	// `use lib;` in the REPL while still erroring on the in-source
	// duplicate (`use io; use io;` in one batch program).
	alreadyImported := make(map[string]bool, len(i.imported))
	for k := range i.imported {
		alreadyImported[k] = true
	}
	seenThisRun := map[string]bool{}
	for _, imp := range prog.Imports {
		if !i.knownLibs[imp.Name] {
			file, line, col := posFor(imp)
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("unknown library %q (available: %s)", imp.Name, i.availableLibsString()),
				File: file, Line: line, Col: col,
			}
		}
		// alias-with-globals rule: if the library exposes any
		// RegisterGlobal name, a second `use NAME [as ALIAS];` (in the same
		// batch program) collides on the globals. The first wins; the second
		// is rejected with a positioned error. In the REPL we silently
		// no-op a repeat so re-running a snippet still works.
		duplicate := seenThisRun[imp.Name] || (alreadyImported[imp.Name] && !repl)
		if i.libsWithGlobals[imp.Name] && duplicate {
			file, line, col := posFor(imp)
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("library %q already in scope (it exposes global names; only one `use %s [as ALIAS];` is allowed)", imp.Name, imp.Name),
				File: file, Line: line, Col: col,
			}
		}
		seenThisRun[imp.Name] = true
		// In the REPL, if this library has already been activated in an
		// earlier input we still want the prefix binding to stay - skip the
		// re-registration so we don't double-error or wipe an alias.
		if repl && alreadyImported[imp.Name] {
			continue
		}
		// Globals-publishing rules. Two checks before activation:
		//   1. "Alias on a globals-only library is meaningless." If the
		//      library has globals but no namespaced names, `as ALIAS`
		//      has nothing to rename - reject upfront rather than letting
		//      `ALIAS.NAME` fail later at the call site with a confusing
		//      message.
		//   2. "Two libraries cannot publish the same global." If
		//      activating this library would shadow a global already
		//      owned by an active library, reject with a positioned
		//      collision error. In practice `core` is the only library
		//      with globals today, so this is forward-looking; any
		//      future second `RegisterGlobal*`-using library trips here
		//      if it picks a name `core` already owns.
		if i.libsWithGlobals[imp.Name] {
			if imp.AsName != "" && !i.knownNamespaces[imp.Name] {
				file, line, col := posFor(imp)
				return &runtime.RuntimeError{
					Msg:  fmt.Sprintf("library %q has no namespaced names; `as %s` aliasing is meaningless here", imp.Name, imp.AsName),
					File: file, Line: line, Col: col,
				}
			}
			if other, name, hit := i.findGlobalCollision(imp.Name); hit {
				file, line, col := posFor(imp)
				return &runtime.RuntimeError{
					Msg:  fmt.Sprintf("library %q collides with already-active library %q on global %q (only one library may publish a given global name)", imp.Name, other, name),
					File: file, Line: line, Col: col,
				}
			}
		}
		i.imported[imp.Name] = true
		// Copy the activated library's globals into the resolution maps.
		// Doing this here (rather than at Register time) is what makes the
		// single-library-imported case work: each library's globals are
		// kept per-library at registration and only the imported one
		// becomes visible.
		for name, fn := range i.globalFnsByLib[imp.Name] {
			i.Builtins[name] = builtinEntry{Lib: imp.Name, Fn: fn}
		}
		for name, val := range i.globalConstsByLib[imp.Name] {
			i.LibConstants[name] = libConstantEntry{Lib: imp.Name, Value: val}
		}
		// Namespace bookkeeping. Every library is namespaced, so
		// every `use` activates a prefix; the flat-only escape hatch is gone.
		// (Exception: a globals-only library activates no namespace prefix -
		// caught above when AsName is set; the bare-`use` case just skips
		// this block because there's nothing in NSBuiltins / NSConstants
		// for the library and a `prefix.NAME` reference will fail with the
		// usual "unknown namespaced reference" error.)
		if !i.knownNamespaces[imp.Name] {
			continue
		}
		prefix := imp.Name
		if imp.AsName != "" {
			prefix = imp.AsName
			i.nsAliasedAway[imp.Name] = imp.AsName
		}
		if existingNS, taken := i.nsPrefixes[prefix]; taken && existingNS != imp.Name {
			file, line, col := posFor(imp)
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("namespace prefix %q is already bound to library %q", prefix, existingNS),
				File: file, Line: line, Col: col,
			}
		}
		i.nsPrefixes[prefix] = imp.Name
	}
	return nil
}

// findGlobalCollision checks whether any global name published by `lib`
// is also published by an already-imported library. Returns
// (collidingLib, globalName, true) on the first collision; ("", "",
// false) if none. Used by processImports to reject conflicting
// `use NAME;` activations before they wire up the resolution maps.
func (i *Interpreter) findGlobalCollision(lib string) (string, string, bool) {
	check := func(name string) (string, bool) {
		for other := range i.imported {
			if other == lib {
				continue
			}
			if _, has := i.globalConstsByLib[other][name]; has {
				return other, true
			}
			if _, has := i.globalFnsByLib[other][name]; has {
				return other, true
			}
		}
		return "", false
	}
	for name := range i.globalConstsByLib[lib] {
		if other, hit := check(name); hit {
			return other, name, true
		}
	}
	for name := range i.globalFnsByLib[lib] {
		if other, hit := check(name); hit {
			return other, name, true
		}
	}
	return "", "", false
}

// checkMethodNoShadow enforces the no-shadowing rules that apply to a
// top-level method definition:
//
//   - A method may not share its name with a flat builtin from a library
//     the program has `use`d (the existing rule).
//   - A method may not share its name with an active namespace prefix
//     (`func os() {}` is rejected after `use os;` because `os.foo()`
//     would then collide with a regular call to `os()`).
//
// Run() and EvalInteractive() share this so the REPL stays consistent
// with batch mode.
func (i *Interpreter) checkMethodNoShadow(m *parser.MethodDef) error {
	if b, isBuiltin := i.Builtins[m.Name]; isBuiltin && i.imported[b.Lib] {
		file, line, col := posFor(m)
		return &runtime.RuntimeError{
			Msg:  fmt.Sprintf("function %q shadows a builtin from `%s`; rename it or remove `use %s;`", m.Name, b.Lib, b.Lib),
			File: file, Line: line, Col: col,
		}
	}
	if _, isPrefix := i.nsPrefixes[m.Name]; isPrefix {
		file, line, col := posFor(m)
		return &runtime.RuntimeError{
			Msg:  fmt.Sprintf("function %q shadows imported namespace %q", m.Name, m.Name),
			File: file, Line: line, Col: col,
		}
	}
	return nil
}

// EvalInteractive runs a parsed Program in REPL mode. It differs from Run in
// three ways:
//
//  1. The global env is initialized lazily on the first call and preserved
//     across calls, so vars and consts defined in one REPL input remain
//     visible in the next.
//  2. Methods and imports already present are silently overwritten / no-oped
//     rather than producing "defined more than once" errors. The
//     builtin-shadowing rule still applies for new methods.
//  3. If the program's final TopLevel statement is a bare ExprStmt, the
//     value of that expression is returned to the caller so the REPL can
//     print it. For non-expression-ending input, the returned Value is null.
//
// EvalInteractive is intended for the REPL only; ordinary CLI runs use Run.
func (i *Interpreter) EvalInteractive(prog *parser.Program) (runtime.Value, error) {
	if i.Out == nil {
		i.Out = os.Stdout
	}
	if i.Err == nil {
		i.Err = os.Stderr
	}
	if i.In == nil {
		i.In = os.Stdin
	}
	// Spawned tasks resolve method calls, struct lookups, and namespace
	// prefixes by name from their own goroutines. New methods / structs /
	// imports write those shared tables,
	// which would be a data race against a still-running task - Go's
	// "concurrent map read and map write" is fatal and uncatchable. Refuse
	// the mutating input while any task is live; plain statements are fine
	// (spawn snapshots are isolated from the live global frame).
	if len(prog.Methods) > 0 || len(prog.Structs) > 0 || len(prog.Enums) > 0 || len(prog.Imports) > 0 || len(prog.ModuleImports) > 0 {
		if i.hasLiveTasks() {
			return runtime.Null(), fmt.Errorf("cannot define functions or structs or add imports while spawned tasks are running; task.wait() or task.discard() them first")
		}
	}
	// Func literals the unresolved input cannot run as a file would.
	if err := i.checkReplFuncLits(prog); err != nil {
		return runtime.Null(), err
	}
	if err := i.processImports(prog, true); err != nil {
		return runtime.Null(), err
	}
	// The REPL runs script-mode (not a module), so `export` is illegal here too
	// - reject it as batch mode does rather than silently accepting it.
	if !i.isModule {
		if err := rejectExportInScript(prog); err != nil {
			return runtime.Null(), err
		}
	}
	if _, exists := i.structs[runtime.ErrorStructName]; !exists {
		i.structs[runtime.ErrorStructName] = canonicalErrorStructDef()
	}
	for _, s := range prog.Structs {
		// REPL: silently re-define so a snippet can redeclare a struct.
		i.structs[s.Name] = s
	}
	for _, e := range prog.Enums {
		// REPL: silently re-define so a snippet can redeclare an enum.
		i.enums[e.Name] = e
	}
	if err := i.checkStructCycles(); err != nil {
		return runtime.Null(), err
	}
	if err := i.checkEnumZeroCycles(); err != nil {
		return runtime.Null(), err
	}
	if err := i.checkFieldDefaults(prog); err != nil {
		return runtime.Null(), err
	}
	if err := i.checkOptionalParams(prog); err != nil {
		return runtime.Null(), err
	}
	replaced := map[string]*parser.MethodDef{} // by this input; nil for a new name
	for _, m := range prog.Methods {
		if err := i.checkMethodNoShadow(m); err != nil {
			return runtime.Null(), err
		}
		if _, seen := replaced[m.Name]; !seen {
			replaced[m.Name] = i.methods[m.Name]
		}
		i.methods[m.Name] = m
	}
	if i.global == nil {
		i.global = NewEnvironment(nil)
	}
	// Module imports (`import "..."`) load and bind their namespaces before the
	// input's body runs, so a later `alias.member` resolves. The REPL flag lets
	// a re-submitted `import` no-op instead of erroring on the bound alias.
	// Modules stay disabled (a positioned error) if the REPL never called
	// EnableModules.
	if err := i.loadModuleImports(prog); err != nil {
		return runtime.Null(), err
	}
	if err := i.checkGenerics(prog); err != nil {
		// Refused: the input defines nothing, and what it redefined stays.
		for name, old := range replaced {
			if old != nil {
				i.methods[name] = old
			} else {
				delete(i.methods, name)
			}
		}
		return runtime.Null(), err
	}
	// A top-level `defer` in the REPL runs at the end of the input that
	// registered it (each input is its own top-level frame). Run them on every
	// exit path; on an error path the original error wins over a defer failure.
	last := runtime.Null()
	for _, st := range prog.TopLevel {
		if es, ok := st.(*parser.ExprStmt); ok {
			v, err := i.evalExpr(es.Expr, i.global)
			if err != nil {
				return runtime.Null(), i.unwindInput(err)
			}
			last = v
			continue
		}
		last = runtime.Null()
		res, err := i.execStmt(st, i.global)
		if err != nil {
			return runtime.Null(), i.unwindInput(err)
		}
		if res.hasBreak || res.hasContinue {
			// Plain defers run on any exit; an unhandled break / continue is
			// control flow, not a propagating error, so errdefers do NOT fire -
			// matching finishFrame and the documented semantics (errdefer is
			// skipped on break / continue).
			if derr := i.runDeferredCalls(i.global, nil); isExit(derr) {
				return runtime.Null(), derr
			}
			return runtime.Null(), unhandledLoopFlowError(res)
		}
	}
	if derr := i.runDeferredCalls(i.global, nil); derr != nil {
		return runtime.Null(), derr
	}
	return last, nil
}

// unwindInput runs the deferred calls of a REPL input that failed with err and
// returns the error to report: err, which wins over a deferred call's failure,
// or the exit a deferred call ran, which nothing supersedes.
func (i *Interpreter) unwindInput(err error) error {
	if derr := i.runDeferredCalls(i.global, err); isExit(derr) {
		return derr
	}
	return err
}

// blockResult carries control flow info out of a block, a few words wide so
// every statement can return one cheaply (M30.4).
//   - hasReturn: a `return` was executed; its value waits in the call chain's
//     CallChain.ret until the call site takes it (takeReturn).
//   - hasBreak: a `break;` was executed. Loop statements catch
//     this and exit; non-loop statements pass it through. A `break`
//     reaching the top level is a positioned runtime error.
//   - hasContinue: a `continue;` was executed. Loop statements
//     catch this and start the next iteration; non-loop statements
//     pass it through. Same misuse rule as break.
//
// At most one of the three flags is true at a time. flow is the break /
// continue statement, so an unhandled signal can be reported at its
// position.
type blockResult struct {
	hasReturn   bool
	hasBreak    bool
	hasContinue bool
	flow        parser.Stmt
}

// setReturn hands a `return`'s value to the call site through the chain
// (CallChain.ret): only the function's caller reads it, right after the body
// ends, so it need not travel up through every statement's result.
func setReturn(env *Environment, v runtime.Value) {
	if env.depth == nil {
		env.depth = newDepthCounter()
	}
	env.depth.ret = v
}

// checkReturn reports a value a `return` hands back that its function's
// declared return type does not accept, with the check a `def` makes (M30.21).
func (i *Interpreter) checkReturn(m *parser.MethodDef, v runtime.Value, at parser.Node) error {
	rt := m.ReturnType
	if err := i.resolveDeclaredStructNS(rt, at); err != nil {
		return err
	}
	if v.MatchesDeclared(*rt) {
		return nil
	}
	file, line, col := posFor(at)
	return &runtime.RuntimeError{
		Kind: "result",
		Msg:  fmt.Sprintf("function %q must return %s, got %s", m.Name, rt, runtime.TypeLabel(v)),
		File: file, Line: line, Col: col,
	}
}

// fallOff is the result of a body that ended without `return`: null, which a
// declared return type other than `null` refuses.
func (i *Interpreter) fallOff(m *parser.MethodDef) (runtime.Value, error) {
	if m.ReturnType == nil || runtime.Null().MatchesDeclared(*m.ReturnType) {
		return runtime.Null(), nil
	}
	file, line, col := posFor(m)
	return runtime.Value{}, &runtime.RuntimeError{
		Kind: "result",
		Msg:  fmt.Sprintf("function %q ends without a `return`, but must return %s", m.Name, m.ReturnType),
		File: file, Line: line, Col: col,
	}
}

// takeReturn returns the value the last `return` on chain dc set, and clears
// it so the chain does not keep it alive.
func takeReturn(dc *CallChain) runtime.Value {
	v := dc.ret
	dc.ret = runtime.Value{}
	return v
}

// flowsOut returns true if any control-flow flag is set - the result
// needs to propagate up through the calling block without executing
// subsequent statements.
func (r blockResult) flowsOut() bool {
	return r.hasReturn || r.hasBreak || r.hasContinue
}

// execBlock runs every statement of a block in a *new* child env so that
// vars declared inside the block don't leak out. The caller passes the
// enclosing env; nested blocks inherit through the parent chain.
// The resolver's NumSlots hint pre-sizes the slot slice so DefineAt
// avoids a grow on every write. The fresh env is borrowed
// from envPool and returned on the way out; Jennifer has no closures
// so no code retains a reference to the frame after the block ends.
func (i *Interpreter) execBlock(b *parser.Block, parent *Environment) (blockResult, error) {
	env := borrowBlockEnv(parent, b.NumSlots)
	// Count block nesting into the shared call-depth counter so the guard at the
	// call sites (evalCall / callUserMethod / callMethodWithDepth) bounds real
	// Go-stack depth, not call count alone: recursion through a body with several
	// nested blocks costs many Go frames per call. Increment-only - block and
	// expression nesting alone are bounded by the parser's stmtDepth / exprDepth
	// caps, so the counter can only run away through recursion, which always passes
	// a checked call site. Decrement on exit.
	env.depth.n++
	res, err := i.execStmts(b.Stmts, env)
	// Fast path: the vast majority of blocks register no defer, so skip the
	// (non-inlined) finishFrame call - and its by-value blockResult copy - with a
	// cheap length check. finishFrame re-checks, so this is purely an optimization.
	if len(env.deferred) > 0 {
		res, err = i.finishFrame(env, res, err)
	}
	env.depth.n--
	releaseBlockEnv(env)
	return res, err
}

func (i *Interpreter) execStmts(stmts []parser.Stmt, env *Environment) (blockResult, error) {
	for _, st := range stmts {
		res, err := i.execStmt(st, env)
		if err != nil {
			return blockResult{}, err
		}
		if res.flowsOut() {
			return res, nil
		}
	}
	return blockResult{}, nil
}

// execStmt executes one statement. When statement profiling is active it
// times the execution, splitting self time (this statement) from cumulative
// time (this statement plus everything it called) via the call chain's prof
// accumulator; otherwise it delegates straight to execStmtRaw with only a nil
// check of overhead, and a second for the debugger (debug.go), which takes the
// statement when one is installed.
func (i *Interpreter) execStmt(s parser.Stmt, env *Environment) (blockResult, error) {
	if i.prof == nil {
		if i.dbg != nil {
			return i.debugStmt(s, env)
		}
		return i.execStmtRaw(s, env)
	}
	if i.sampler != nil {
		// `profile --sample` (sampling.go): keep s on the chain's statement
		// stack while it runs, and charge the ticks that passed since the
		// chain last looked to the statements that ran meanwhile. Inline here,
		// not a call: the cost (two loads and a compare, a push and a pop) is
		// paid per statement.
		ss := i.chainSamples(env)
		if ss == nil {
			return i.execStmtRaw(s, env)
		}
		if ss.tick.Load() != ss.last {
			i.recordSamples(ss, false)
		}
		if ss.n < len(ss.stack) {
			ss.stack[ss.n] = s
		} else {
			ss.grow(s)
		}
		ss.n++
		ss.hw = ss.n
		res, err := i.execStmtRaw(s, env)
		ss.n--
		return res, err
	}
	if !i.profStmts {
		return i.execStmtRaw(s, env)
	}
	// The accumulator lives on the goroutine-local CallChain, which follows the
	// chain across module calls, func values and meta.callMain, so a nested
	// statement in another interpreter (a module, or the host reached back
	// through callMain) bubbles its time into this one exactly once.
	// A statement already running further up the same chain (recursion) records
	// no cumulative time of its own: the outermost activation's covers it.
	chain := env.depth
	if chain.active == nil {
		chain.active = make(map[parser.Stmt]int32)
	}
	outer := chain.active[s] == 0
	chain.active[s]++
	file, line, col := posFor(s)
	start := time.Now()
	savedChild, savedWait := chain.prof, chain.wait
	chain.prof, chain.wait = 0, 0
	res, err := i.execStmtRaw(s, env)
	elapsed := time.Since(start)
	cum := elapsed
	if !outer {
		cum = 0
	}
	// Self leaves out the nested statements (chain.prof) and the time this
	// statement itself spent blocked in a builtin (chain.wait, see waitCall).
	wait := time.Duration(chain.wait)
	i.prof.RecordStmt(file, line, col, elapsed-time.Duration(chain.prof)-wait, wait, cum)
	chain.prof, chain.wait = savedChild+int64(elapsed), savedWait
	if outer {
		delete(chain.active, s)
	} else {
		chain.active[s]--
	}
	return res, err
}

func (i *Interpreter) execStmtRaw(s parser.Stmt, env *Environment) (blockResult, error) {
	switch st := s.(type) {
	case *parser.DefineStmt:
		return blockResult{}, i.execDefine(st, env)
	case *parser.AssignStmt:
		return blockResult{}, i.execAssign(st, env)
	case *parser.IndexAssignStmt:
		return blockResult{}, i.execIndexAssign(st, env)
	case *parser.AppendStmt:
		return blockResult{}, i.execAppend(st, env)
	case *parser.FieldAssignStmt:
		return blockResult{}, i.execFieldAssign(st, env)
	case *parser.IfStmt:
		return i.execIf(st, env)
	case *parser.MatchStmt:
		return i.execMatch(st, env)
	case *parser.WhileStmt:
		return i.execWhile(st, env)
	case *parser.ForStmt:
		return i.execFor(st, env)
	case *parser.ForEachStmt:
		return i.execForEach(st, env)
	case *parser.ReturnStmt:
		if st.Value == nil {
			if st.Func != nil {
				if err := i.checkReturn(st.Func, runtime.Null(), st); err != nil {
					return blockResult{}, err
				}
			}
			setReturn(env, runtime.Null())
			return blockResult{hasReturn: true}, nil
		}
		v, err := i.evalExpr(st.Value, env)
		if err != nil {
			return blockResult{}, err
		}
		if st.Func != nil {
			if err := i.checkReturn(st.Func, v, st); err != nil {
				return blockResult{}, err
			}
		}
		setReturn(env, v)
		return blockResult{hasReturn: true}, nil
	case *parser.BreakStmt:
		return blockResult{hasBreak: true, flow: st}, nil
	case *parser.ContinueStmt:
		return blockResult{hasContinue: true, flow: st}, nil
	case *parser.RepeatStmt:
		return i.execRepeat(st, env)
	case *parser.ExitStmt:
		return i.execExit(st, env)
	case *parser.TryStmt:
		return i.execTry(st, env)
	case *parser.ThrowStmt:
		return blockResult{}, i.execThrow(st, env)
	case *parser.DeferStmt:
		return blockResult{}, i.execDefer(st, env)
	case *parser.ExprStmt:
		if _, err := i.evalExpr(st.Expr, env); err != nil {
			return blockResult{}, err
		}
		return blockResult{}, nil
	}
	file, line, col := posFor(s)
	return blockResult{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unsupported statement type %T", s), File: file, Line: line, Col: col}
}

// rhsFreshLiteral reports whether an initializer / assignment RHS yields a
// value that cannot alias any existing binding, so the binding site can store
// it without a redundant eager deep copy. A list / map / struct literal builds
// a brand-new container and its evaluators already Copy() every element into it
// (evalListLit / evalMapLit / evalStructLit), so the whole value is private.
// Var / index / field reads, const refs, and calls can all hand back a
// reference into a live binding, so those are still eager-copied.
func rhsFreshLiteral(e parser.Expr) bool {
	switch e.(type) {
	case *parser.ListLit, *parser.MapLit, *parser.StructLit:
		return true
	case *parser.RangeExpr, *parser.SliceExpr:
		// A range materialises a new list and a slice returns a fresh copy, so
		// the binding site need not copy again - `def r init 0..n` would
		// otherwise allocate the whole range twice.
		return true
	}
	return false
}

// ownedCallResult reports whether e is a call whose result is solely owned: a
// method marked parser.MethodDef.ReturnsOwned, or a builtin registered with
// RegisterNamespacedOwned (QualifiedCallExpr.OwnedResult). The value it
// returns is referenced by nothing else once the call returns, so a bind site
// stores it without the defensive copy, exactly like a fresh literal.
func ownedCallResult(e parser.Expr) bool {
	switch c := e.(type) {
	case *parser.CallExpr:
		return c.Method != nil && c.Method.ReturnsOwned
	case *parser.QualifiedCallExpr:
		if c.OwnedResult {
			return true
		}
		mt, ok := c.Fn.(moduleMethodTarget)
		return ok && mt.method.ReturnsOwned
	}
	return false
}

// literalElemFresh reports whether literalElementValue stores the value a
// literal's element expression src produced as it is, without a copy (the same
// cases, kept apart so the store path stays a single inlined switch).
func (i *Interpreter) literalElemFresh(src parser.Expr) bool {
	switch e := src.(type) {
	case *parser.ListLit, *parser.MapLit, *parser.StructLit,
		*parser.RangeExpr, *parser.SliceExpr:
		return true
	case *parser.VarExpr:
		return e.Move && (!e.MoveGlobal || i.movesGlobal())
	}
	return false
}

// literalElemBytes is what an element of a literal adds to the allocation
// budget beyond its cell: the copy literalElementValue made of it, nothing for
// a nested literal, range or slice (charged where it was built) or a moved
// variable.
func (i *Interpreter) literalElemBytes(src parser.Expr, v runtime.Value) int64 {
	if i.literalElemFresh(src) {
		return 0
	}
	return copyBytes(v)
}

// literalFieldsBytes is what a struct or enum literal's fields add to the
// allocation budget: one cell per field, plus the copy of each field whose
// source is not fresh (literalElemBytes) and each zero value a left-out field
// took.
func (i *Interpreter) literalFieldsBytes(out []runtime.StructField, lits []parser.StructLitField, idx []int) int64 {
	n := runtime.ValueCellBytes * int64(len(out))
	for k, f := range out {
		if k < len(idx) && idx[k] >= 0 {
			n += i.literalElemBytes(lits[idx[k]].Expr, f.Value)
		} else {
			n += copyBytes(f.Value)
		}
	}
	return n
}

// matchLitFields pairs a literal's fields with the declared ones: idx[k] is
// the index in lits of declared field k, or -1 when the literal leaves it out.
// unknown is the first literal field the declaration lacks. Literals usually
// list their fields in declaration order, so the walk is linear then and
// allocates nothing for up to len(buf) fields.
func matchLitFields(lits []parser.StructLitField, decls []parser.StructField, buf []int) (idx []int, unknown *parser.StructLitField) {
	idx = buf[:0]
	if len(decls) > cap(buf) {
		idx = make([]int, 0, len(decls))
	}
	matched, next := 0, 0
	for _, d := range decls {
		j := -1
		if next < len(lits) && lits[next].Name == d.Name {
			j = next
		} else {
			for k := range lits {
				if lits[k].Name == d.Name {
					j = k
					break
				}
			}
		}
		if j >= 0 {
			matched++
			next = j + 1
		}
		idx = append(idx, j)
	}
	if matched < len(lits) {
		// Field names in a literal are unique (a parse error otherwise), so
		// some literal field matched no declaration.
		for k := range lits {
			found := false
			for _, d := range decls {
				if d.Name == lits[k].Name {
					found = true
					break
				}
			}
			if !found {
				return idx, &lits[k]
			}
		}
	}
	return idx, nil
}

// literalElementValue returns the value to store for a list element / map value
// / struct or enum field whose source expression is src and whose evaluated
// value is v. A copy keeps value semantics, but is skipped in two cases where
// the value is already private: a nested fresh literal (its own evaluator copied
// every element in, and nothing else references it), and a move-marked variable
// reference (VarExpr.Move - the sole read of a binding the enclosing assignment
// overwrites immediately after, so its backing can be moved in). Both drop a
// redundant deep copy of a nested compound; together they make incremental
// construction (`$acc = Node{ parts: [$acc, ...] }`) linear instead of
// quadratic. Everything else is copied, and under `profile --allocs` the copy
// is reported at src's position like a def / assignment copy.
func (i *Interpreter) literalElementValue(env *Environment, src parser.Expr, v runtime.Value) runtime.Value {
	switch e := src.(type) {
	case *parser.ListLit, *parser.MapLit, *parser.StructLit,
		*parser.RangeExpr, *parser.SliceExpr:
		return v
	case *parser.VarExpr:
		if (e.Move && (!e.MoveGlobal || i.movesGlobal())) || (e.MoveIfOwned && ownedParam(env, e)) {
			return v
		}
	case *parser.FieldAccessExpr:
		if e.Move && ownedParamField(env, e) {
			return v
		}
	}
	return i.eagerCopy(v, src)
}

// ownedParamField reports whether the field chain e (FieldAccessExpr.Move) is
// rooted at a parameter this call bound by copy or by move (Binding.Owned), so
// the returned literal may take the field's value without a copy.
func ownedParamField(env *Environment, e *parser.FieldAccessExpr) bool {
	var root parser.Expr = e
	for {
		fa, ok := root.(*parser.FieldAccessExpr)
		if !ok {
			break
		}
		root = fa.Target
	}
	v, ok := root.(*parser.VarExpr)
	return ok && ownedParam(env, v)
}

// ownedParam reports whether v names a parameter this call bound by copy, by
// move or from a temporary (Binding.Owned).
func ownedParam(env *Environment, v *parser.VarExpr) bool {
	if v.Slot < 0 {
		return false
	}
	b, err := env.GetBindingAt(v.Depth, v.Slot, v.Name)
	return err == nil && b.Owned
}

func (i *Interpreter) execDefine(st *parser.DefineStmt, env *Environment) error {
	// if the declared type names a struct, verify the
	// struct exists before any other check so an unknown name surfaces
	// as "unknown struct type" rather than a misleading type-mismatch.
	// Bare names look up in i.structs (user-defined); namespaced names
	// resolve the alias prefix first, then look up in i.NSStructs.
	// Resolve every struct type the declared type names - the type itself and
	// any list / map / task element types - so an aliased module or library
	// struct is stamped with the identity its values carry (bare `alias.Struct`
	// and `list of alias.Struct` alike). Without recursing into element types,
	// `def xs as list of alias.Struct` would leave the element tagged with the
	// alias and mismatch the stem-tagged values it is filled with.
	if err := i.resolveDeclaredStructNS(&st.VarType, st); err != nil {
		return err
	}
	var val runtime.Value
	if st.InitExpr != nil {
		v, err := i.evalExpr(st.InitExpr, env)
		if err != nil {
			return err
		}
		v = nullToFunc(v, st.VarType)
		if !v.MatchesDeclared(st.VarType) {
			file, line, col := posFor(st)
			noun := "variable"
			if st.IsConst {
				noun = "constant"
			}
			return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot initialize %s %s %q with value of type %s", st.VarType, noun, st.VarName, mismatchLabel(v)), File: file, Line: line, Col: col}
		}
		// Value semantics + type stamping: take an independent copy so the
		// initializer expression can't alias into this binding, and stamp
		// the declared element / key+value type onto the (possibly empty
		// or untyped) container so subsequent `$x[i] = ...` writes can
		// enforce the declared inner type. A fresh literal RHS is already
		// private (its evaluator copied every element), so skip the
		// redundant whole-value copy - only the stamp is needed, as for a call
		// result its method solely owns (ownedCallResult).
		// So is a parameter's value on its last use (st.Move, M30.5): nothing
		// reads the parameter again, and the frame owns it (never borrowed).
		if st.Move || rhsFreshLiteral(st.InitExpr) || ownedCallResult(st.InitExpr) {
			val = stampDeclaredType(v, st.VarType)
			i.accountCopy(env, val, 0)
		} else if st.Borrow && env.borrowDefs && borrowable(v, st.VarType) {
			// Local-binding borrow: alias the initializer instead of copying it.
			// The resolver proved the binding read-only and every root its
			// initializer aliases unwritten in the method, and the method's borrow
			// context (env.borrowDefs) rules out a mutable global being aliased and
			// mutated during the binding's life - so the alias is observationally
			// identical to a copy. borrowStamp writes only the binding's own header
			// (a nested value whose elements need stamping is copied instead).
			val = stampTopLevel(v, st.VarType)
		} else {
			i.recordCopy(v, st)
			c, n := v.DeepCopyBytes()
			val = stampDeclaredType(c, st.VarType)
			i.accountCopy(env, val, n)
			if b := env.allocBudget(); b != nil {
				if err := chargeBound(b, n, val, st.InitExpr, st); err != nil {
					return err
				}
			}
		}
	} else {
		// Spec decision: uninitialized variables get the zero value of
		// their declared type. Constants must always be initialized (the
		// parser enforces this; the assertion below is defensive).
		if st.IsConst {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: "internal: constant without init reached interpreter", File: file, Line: line, Col: col}
		}
		// structs need access to the interpreter's struct table to
		// populate every field's zero value. Route through a dedicated
		// helper that materialises the full field list (and validates
		// that the named struct actually exists).
		if st.VarType.Kind == types.TypeStruct && i.isEnumType(st.VarType.StructNS, st.VarType.StructName, st.VarType.ModPath) {
			// an enum zeroes to its first declared variant (payload zeroed).
			zero, err := i.zeroEnumFor(st.VarType.StructNS, st.VarType.StructName, st.VarType.ModPath, st)
			if err != nil {
				return err
			}
			val = zero
		} else if st.VarType.Kind == types.TypeStruct && i.isObjectType(st.VarType.StructNS, st.VarType.StructName) {
			// an opaque object type (json.Value) zeroes to an empty payload:
			// the library's registered native zero, else a wrapped null node -
			// not a struct.
			val = zeroObject(st.VarType.StructNS, st.VarType.StructName)
		} else if st.VarType.Kind == types.TypeStruct {
			zero, err := i.zeroStructFor(st.VarType.StructNS, st.VarType.StructName, st.VarType.ModPath, st)
			if err != nil {
				return err
			}
			val = zero
		} else {
			val = stampDeclaredType(runtime.ZeroFor(st.VarType), st.VarType)
		}
	}
	// A top-level def in the entry program adds a binding tasks may be reading
	// the frame around; it takes the host gate like any write (hostgate.go).
	if env.gate != nil {
		g, err := env.hostWriteGate(env, st.VarName)
		if err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		defer env.hostWriteDone(g)
	}
	// prefer the slot-based DefineAt when the resolver
	// already assigned this def a slot. Falls back to name-based
	// Define for REPL / ad-hoc AST paths.
	if st.Slot >= 0 {
		if err := env.DefineAt(st.Slot, st.VarName, val, st.VarType, st.IsConst); err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	} else {
		if err := env.Define(st.VarName, val, st.VarType, st.IsConst); err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	}
	return nil
}

// mismatchLabel names a value a declared type refused: its kind, or for a
// user function its declared signature (`func g(int) as bool`), since a
// `func(...)` slot refuses a function by its signature.
func mismatchLabel(v runtime.Value) string {
	if v.Kind == runtime.KindFunc {
		return runtime.TypeLabel(v)
	}
	return v.Kind.String()
}

// stampDeclaredType walks v and writes the declared inner-type pointers
// (Element for lists, KeyType/ValType for maps) onto the value and,
// recursively, onto every nested compound element. After this, an index
// chain has the type info it needs at each level to type-check writes -
// even though the literal expression that built v didn't carry any.
//
// Called at every binding boundary: Define, Assign, parameter pass,
// for-each iteration variable. Operates in place on v (caller is
// expected to have already Copy()'d if independence matters).
func stampDeclaredType(v runtime.Value, declType types.Type) runtime.Value {
	switch declType.Kind {
	case types.TypeFunc:
		// The binding's own signature replaces whatever the value carried, and
		// a plain `func` clears it: a check belongs to the binding, not the value.
		return v.WithSig(declType.Sig)
	case types.TypeList:
		if v.Kind != runtime.KindList {
			return v
		}
		v.SetElemTyp(declType.Element)
		if declType.Element != nil {
			et := declType.Element
			if et.Kind == types.TypeList || et.Kind == types.TypeMap || et.Kind == types.TypeFunc {
				for i := range v.List() {
					v.List()[i] = stampDeclaredType(v.List()[i], *et)
				}
			}
		}
	case types.TypeMap:
		if v.Kind != runtime.KindMap {
			return v
		}
		v.SetMapTypes(declType.KeyType, declType.ValType)
		if declType.ValType != nil {
			vt := declType.ValType
			if vt.Kind == types.TypeList || vt.Kind == types.TypeMap || vt.Kind == types.TypeFunc {
				for k := range v.Map() {
					v.Map()[k].Value = stampDeclaredType(v.Map()[k].Value, *vt)
				}
			}
		}
	case types.TypeTask:
		// Stamp the declared element type onto the task's shared state if it
		// doesn't already have one. The shared pointer means every Value referring
		// to the same task sees the same element type from now on. CompareAndSwap
		// makes the first-stamp set-once and race-free: a generic task bound by two
		// spawns concurrently deterministically keeps the first binder's type.
		if v.Kind != runtime.KindTask || v.Task() == nil {
			return v
		}
		if declType.Element != nil {
			et := *declType.Element
			v.Task().ElemTyp.CompareAndSwap(nil, &et)
		}
	case types.TypeChannel:
		// Mirror the task arm: stamp the channel's element type onto its shared
		// state (set-once via CompareAndSwap) so every Value referring to the same
		// channel agrees on T without racing on the stamp.
		if v.Kind != runtime.KindChannel || v.Chan() == nil {
			return v
		}
		if declType.Element != nil {
			et := *declType.Element
			v.Chan().ElemTyp.CompareAndSwap(nil, &et)
		}
	}
	return v
}

// bindParamValue is the arg-binding fast path used by
// evalCall. For scalar Kinds (int / float / bool / null / string)
// both Value.Copy and stampDeclaredType are no-ops, so we skip both
// function calls and return v directly. Compound Kinds (list / map /
// bytes / struct / task) still go through the copy + stamp path so
// value-semantics + declared-type propagation stay correct. Strings
// count as scalar here because Go strings are immutable at the host
// level; Jennifer never mutates a string in place. A func value is
// likewise immutable (Copy shares the *MethodDef pointer), so it takes the
// same no-copy path; it only takes the parameter's signature, or loses the
// one it carried for a plain `func` parameter.
//
// The second result is the bytes the copy allocated.
func bindParamValue(v runtime.Value, declType types.Type) (runtime.Value, int64) {
	switch v.Kind {
	case runtime.KindInt, runtime.KindFloat, runtime.KindBool, runtime.KindNull, runtime.KindString:
		return v, 0
	case runtime.KindFunc:
		return v.WithSig(declType.Sig), 0
	}
	c, n := v.DeepCopyBytes()
	return stampDeclaredType(c, declType), n
}

// accountCopy records that storing v into env's own binding added heap along
// the call chain, for the recursion memory guard (MaxCopyChainBytes): the n
// bytes the copy allocated, or, for a value that was not copied (n is 0: a
// fresh or moved value, a string), what its own level holds. Scalars add
// nothing, so the common hot path is cheap. Balanced by releaseBlockEnv, which
// takes env.frameBytes off the chain's counter when the frame is recycled.
func (i *Interpreter) accountCopy(env *Environment, v runtime.Value, n int64) {
	if n == 0 {
		n = runtime.ShallowValueBytes(v)
	}
	if n != 0 && env.depth != nil {
		env.frameBytes += n
		env.depth.liveBytes += n
	}
}

// copyChainBudget is the live recursion-copy byte budget the guard enforces,
// sourced from limits.MaxCopyChainBytes. A package var (not the const directly)
// so a test can lower it to exercise the guard without allocating a real
// gigabyte; production never writes it. Atomic because a goroutine another test
// spawned and never waited for can still be reading it when a test retunes it.
var copyChainBudget = newCopyChainBudget()

func newCopyChainBudget() *atomic.Int64 {
	b := new(atomic.Int64)
	b.Store(limits.MaxCopyChainBytes)
	return b
}

// chainBytesLimitErr returns a catchable "limit" error when the live
// recursion-copy memory has topped the budget, else nil. Checked at the
// call-depth guard sites so a recursion that copies a large value per frame
// raises the same catchable error as plain deep recursion, instead of growing
// the heap to a fatal, uncatchable OOM.
func chainBytesLimitErr(env *Environment) *runtime.RuntimeError {
	// The task's allocation budget (task.setAllocBudget): the parameter copies
	// just bound were counted without a check; check it here, once per call.
	if b := env.allocBudget(); b != nil {
		if e := b.Check(); e != nil {
			return e
		}
	}
	budget := copyChainBudget.Load()
	if env.depth == nil || env.depth.liveBytes <= budget {
		return nil
	}
	return &runtime.RuntimeError{
		Kind: "limit",
		Msg:  fmt.Sprintf("recursion used too much memory: live value copies exceeded the %d-byte limit (a large value copied on each of many recursive frames; pass it as a read-only parameter, or index it in place, to avoid the per-frame copy)", budget),
	}
}

// methodBorrowCtx reports whether read-only-parameter borrow is sound for a call
// to method m in this interpreter from code of the same interpreter - whether no
// mutable global an argument may alias can change during the call. That holds
// for an entry script that declares no mutable top-level global
// (entryGlobalsImmutable), and for a method the escape analysis proved mutates
// no global transitively (m.GlobalSafe) as long as no spawned task can re-enter
// the host and write its globals concurrently (reentryHazard). A module method
// can reach meta.callMain, which mutates host globals; m.GlobalSafe is false for
// it. Combined with Param.Borrow (never-written, borrow-safe type) at the bind
// site, and with CallExpr.ArgSnap, which copies an argument a later argument of
// the same call may mutate.
//
// Inside a module a re-entering task is no hazard (M31.31): a module holds no
// mutable global, so a value its code holds aliases a host global only if it
// came across the boundary by borrow, and boundaryBorrowCtx copies it there
// while the hazard holds. Values a module gets back from the host (a callback's
// or meta.callMain's result) are stored by copy unless they are owned.
func (i *Interpreter) methodBorrowCtx(m *parser.MethodDef) bool {
	if i.entryGlobalsImmutable {
		return true
	}
	return m.GlobalSafe && (i.isModule || !i.Host().reentryHazard())
}

// boundaryBorrowCtx is methodBorrowCtx for a call into method m of this
// interpreter from another one (a module call, a func value or meta.call
// crossing a module boundary): the arguments may alias the host's globals, so
// a re-entering task voids the borrow as it does in the host.
func (i *Interpreter) boundaryBorrowCtx(m *parser.MethodDef) bool {
	if i.entryGlobalsImmutable {
		return true
	}
	return m.GlobalSafe && !i.Host().reentryHazard()
}

// reentryHazard reports whether a spawned task may re-enter the host and write
// one of its mutable globals while a call holds a borrowed alias of it: some
// spawn body can re-enter (spawnReentry) and the host declares a mutable
// global. Called on the host.
func (i *Interpreter) reentryHazard() bool {
	return i.spawnReentry.Load() && !i.hostGlobalsImmutable.Load()
}

// hasMutableTopLevelGlobal reports whether the program declares a mutable
// top-level variable - the only construct that creates a global a method could
// alias through an argument and mutate. `def const` is immutable; a `def` nested
// in a top-level block lives in that block's frame, not the global scope reached
// by methods, so only the direct top-level statement list is scanned.
//
// INVARIANT (borrow soundness): this rests on three properties of the current
// evaluation model - (a) only top-level execution creates global-frame bindings,
// (b) `def const` is deep-immutable, (c) a method cannot create or mutate a
// global except through a top-level mutable `def` it aliases. If a future feature
// lets a method reach a global another way (a `global` keyword, a hoisting /
// scoping change, top-level shared state), the "globals-immutable script borrows
// everywhere" widening (entryGlobalsImmutable) becomes unsound and this function
// is the first thing to revisit.
func hasMutableTopLevelGlobal(prog *parser.Program) bool {
	for _, s := range prog.TopLevel {
		if d, ok := s.(*parser.DefineStmt); ok && !d.IsConst {
			return true
		}
	}
	return false
}

// bindArg binds one argument into a call frame, aliasing the argument's backing
// when the parameter is borrowable and borrowCtx (methodBorrowCtx for the callee)
// holds, and copying it otherwise (n is the bytes that took); borrowed reports
// which. The callee never writes a borrowed parameter, so the alias is observationally identical to a
// copy. A nested collection is borrowed only when it already carries the
// declared types throughout (borrowable).
func (i *Interpreter) bindArg(v runtime.Value, p parser.Param, borrowCtx bool) (bound runtime.Value, n int64, borrowed bool) {
	if p.Borrow && borrowCtx && borrowable(v, p.Type) {
		return stampTopLevel(v, p.Type), 0, true
	}
	bound, n = bindParamValue(v, p.Type)
	return bound, n, false
}

// borrowable reports whether a binding of type t can alias v's backing instead
// of copying it without the type stamp writing into that backing. For a flat
// list / map, a struct or bytes it can: the stamp (stampTopLevel) sets only the
// binding's own header (a map's types take a new descriptor). A
// nested collection (`list of list of float`, `map of string to list of int`)
// is stamped by stamping each element, which would write into the shared
// backing, so it is borrowed only when every nested container already carries
// its declared type (stampedAs, a read-only walk over the containers, not their
// scalars): then the stamp changes nothing below the header. Otherwise the
// caller copies, and stamps the copy (M30.3).
func borrowable(v runtime.Value, t types.Type) bool {
	return !nestedCollectionType(t) || stampedAs(v, t)
}

// nestedCollectionType reports whether stampDeclaredType recurses into a value
// of type t: a list whose elements, or a map whose values, are lists or maps.
func nestedCollectionType(t types.Type) bool {
	switch t.Kind {
	case types.TypeList:
		return t.Element != nil && (t.Element.Kind == types.TypeList || t.Element.Kind == types.TypeMap)
	case types.TypeMap:
		return t.ValType != nil && (t.ValType.Kind == types.TypeList || t.ValType.Kind == types.TypeMap)
	}
	return false
}

// stampTopLevel is stampDeclaredType without the recursion into nested
// elements: it writes only v's own header.
func stampTopLevel(v runtime.Value, t types.Type) runtime.Value {
	switch t.Kind {
	case types.TypeList:
		if v.Kind == runtime.KindList {
			v.SetElemTyp(t.Element)
		}
		return v
	case types.TypeMap:
		if v.Kind == runtime.KindMap {
			v.SetMapTypes(t.KeyType, t.ValType)
		}
		return v
	}
	return stampDeclaredType(v, t)
}

// stampedAs reports whether every nested container of v (the elements of a
// list, the values of a map, at each level t nests) already carries the type
// stampDeclaredType would give it, so stamping v changes nothing below v's own
// header. Only containers are visited, never their scalar elements.
func stampedAs(v runtime.Value, t types.Type) bool {
	switch t.Kind {
	case types.TypeList:
		et := t.Element
		if v.Kind != runtime.KindList || et == nil || (et.Kind != types.TypeList && et.Kind != types.TypeMap) {
			return true
		}
		for _, e := range v.List() {
			if !stampedNode(e, *et) {
				return false
			}
		}
	case types.TypeMap:
		vt := t.ValType
		if v.Kind != runtime.KindMap || vt == nil || (vt.Kind != types.TypeList && vt.Kind != types.TypeMap) {
			return true
		}
		for _, e := range v.Map() {
			if !stampedNode(e.Value, *vt) {
				return false
			}
		}
	}
	return true
}

// stampedNode reports whether the container e carries t's header stamp and,
// below it, stampedAs. A non-container where a container is declared does
// not match, so the caller copies (and the copy's check reports it).
func stampedNode(e runtime.Value, t types.Type) bool {
	switch t.Kind {
	case types.TypeList:
		if e.Kind != runtime.KindList || !sameRecordedType(e.ElemTyp(), t.Element) {
			return false
		}
	case types.TypeMap:
		if e.Kind != runtime.KindMap || !sameRecordedType(e.KeyTyp(), t.KeyType) || !sameRecordedType(e.ValTyp(), t.ValType) {
			return false
		}
	}
	return stampedAs(e, t)
}

// sameRecordedType compares two recorded types structurally (nil is generic).
func sameRecordedType(a, b *types.Type) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a == b || a.Equal(*b)
}

func (i *Interpreter) execAssign(st *parser.AssignStmt, env *Environment) error {
	// An int / bool variable takes an int / bool operand in place (intfast.go).
	if fastAssign(st, env) {
		return nil
	}
	// A read-only host entry refuses the write before the value runs, as the
	// index, append and field writes do, so a refused write has no effects.
	if env.depth != nil && env.depth.roGlobal != nil {
		v := &parser.VarExpr{Name: st.VarName, Depth: st.Depth, Slot: st.Slot}
		if err := env.hostReadOnly(v); err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	}
	val, err := i.evalExpr(st.Value, env)
	if err != nil {
		return err
	}
	// Value semantics + type stamping for compound assignments. The
	// destination's declared type tells us the inner shape; we re-stamp
	// because the right-hand-side may be a literal that's not yet
	// stamped. Primitives skip the stamp branch entirely.
	//
	// prefer the slot path when the resolver populated it.
	var b Binding
	if st.Slot >= 0 {
		b, err = env.GetBindingAt(st.Depth, st.Slot, st.VarName)
	} else {
		b, err = env.GetBinding(st.VarName)
	}
	if err == nil && st.Slot >= 0 && b.Name == "" {
		err = beforeDefinition(st.VarName, "assigned")
	}
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	// Validate against the declared type before stamping: stampDeclaredType
	// writes the declared inner-type pointers onto the value, which would
	// relabel a generic (literal / json.decode) collection as matching even
	// when its entries don't. Check the raw value first, mirroring execDefine.
	val = nullToFunc(val, b.DeclType)
	if !val.MatchesDeclared(b.DeclType) {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{
			Msg:  fmt.Sprintf("cannot assign %s to %s variable %q", mismatchLabel(val), b.DeclType, st.VarName),
			File: file, Line: line, Col: col,
		}
	}
	// A fresh literal RHS is already private (its evaluator copied every
	// element), so skip the redundant whole-value copy - only the stamp
	// is needed; so is a call result its method solely owns, and a local on
	// its last use (privateValue). Any other RHS may alias a live binding and
	// is eager-copied.
	if privateValue(st.Value) {
		val = stampDeclaredType(val, b.DeclType)
	} else {
		val = stampDeclaredType(i.eagerCopy(val, st), b.DeclType)
		if bud := env.allocBudget(); bud != nil {
			if err := chargeBound(bud, copyBytes(val), val, st.Value, st); err != nil {
				return err
			}
		}
	}
	if st.Slot >= 0 {
		if err := env.AssignAt(st.Depth, st.Slot, st.VarName, val); err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	} else {
		if err := env.Assign(st.VarName, val); err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
	}
	return nil
}

// execIndexAssign handles `$xs[i] = ...;`, `$m["k"] = ...;`, and chained
// forms. The const-target check fires once against the root binding; the
// rest is walking the index chain to find the slot and writing newVal.
// We operate on a Copy of the root binding so that intermediate slice
// aliasing doesn't leak out - the only thing visible to the caller is the
// final env.Assign at the end.
func (i *Interpreter) execIndexAssign(st *parser.IndexAssignStmt, env *Environment) error {
	rootVar := findIndexRoot(st.Target)
	if rootVar == nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: "internal: index-assign target has no root variable", File: file, Line: line, Col: col}
	}
	binding, err := env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if binding.IsConst {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot mutate contents of constant %q (const is deep)", rootVar.Name), File: file, Line: line, Col: col}
	}
	if err := env.hostReadOnly(rootVar); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}

	newVal, err := i.evalExpr(st.Value, env)
	if err != nil {
		return err
	}
	if st.SnapValue {
		newVal = newVal.Copy() // the target's indexes may change the global it read (argsnap.go)
	}

	// Route through the unified lvalue walker so mixed chains like
	// `$p.field[0] = ...` work alongside the original `$xs[i][j]` form.
	// The walker handles both IndexExpr and FieldAccessExpr
	// nodes; index-only chains still resolve through the same
	// indexInto / writeIndexedSlot helpers as before.
	steps, err := i.collectLvalueSteps(st.Target, env, st)
	if err != nil {
		return err
	}
	// The root may be a global of the entry program that tasks read; the
	// write takes the host gate from here to its end (hostgate.go), after the
	// value and the indexes were evaluated, so the gate is never held while
	// code that may block runs.
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil {
		g, err := env.hostWriteGate(f, rootVar.Name)
		if err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		defer env.hostWriteDone(g)
	}
	// Re-fetch the root binding: the RHS or an index expression may have
	// reassigned the same variable as a side effect (a method call that
	// writes the global), and committing the pre-evaluation copy would
	// silently discard that write.
	binding, err = env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil && f.gate.takeShared(rootVar.Name) {
		// A task has read this value without a copy (hostgate.go): change a
		// copy of it instead, which the write below stores.
		binding.Value = binding.Value.DeepCopy()
	}
	// Mutate the binding's own backing in place - no other live binding
	// aliases it (eager copies at every store site guarantee that), so this
	// stays amortised O(N) for append-in-a-loop.
	if b := env.allocBudget(); b != nil {
		// Charged before the write, so a write over budget changes nothing (the
		// root's backing is changed in place): the stored copy, plus the cells
		// of a new key when the root is a map (growth deeper in the chain is not
		// seen; an overwritten key is charged as if new). A private value was
		// charged where it was built.
		var n int64
		if !storeValuePrivate(st) {
			n = copyBytes(newVal)
		}
		if binding.Value.Kind == runtime.KindMap {
			n += 2 * runtime.ValueCellBytes
		}
		if err := b.ChargeAt(n, st); err != nil {
			return err
		}
	}
	rootCopy := binding.Value
	if err := i.applyLvalueWrite(&rootCopy, steps, newVal, st); err != nil {
		return err
	}
	if err := env.assignRoot(rootVar, rootCopy); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	return nil
}

// execAppend handles `$xs[] = expr;` and `$b[] = byte;`, bare or at the end
// of an lvalue chain (`$s.items[] = v`, `$grid[y][] = v`). The root binding is
// const-checked, the chain walked like an index / field assignment, and the
// value appended to the list or bytes it reaches, in place.
func (i *Interpreter) execAppend(st *parser.AppendStmt, env *Environment) error {
	rootVar := lvalueRootVar(st.Target)
	if rootVar == nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: "internal: append target has no root variable", File: file, Line: line, Col: col}
	}
	binding, err := env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if binding.IsConst {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot mutate contents of constant %q (const is deep)", rootVar.Name), File: file, Line: line, Col: col}
	}
	if err := env.hostReadOnly(rootVar); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	_, bare := st.Target.(*parser.VarExpr)
	if bare && binding.Value.Kind != runtime.KindList && binding.Value.Kind != runtime.KindBytes {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("`$%s[] = ...` requires a list or bytes, got %s", rootVar.Name, binding.Value.Kind), File: file, Line: line, Col: col}
	}
	newVal, err := i.evalExpr(st.Value, env)
	if err != nil {
		return err
	}
	if st.SnapValue {
		newVal = newVal.Copy() // the target's indexes may change the global it read (argsnap.go)
	}
	var steps []lvalueStep
	if !bare {
		if steps, err = i.collectLvalueSteps(st.Target, env, st); err != nil {
			return err
		}
	}
	// The root may be a global of the entry program that tasks read; the
	// write takes the host gate from here to its end (hostgate.go), after the
	// value and the indexes were evaluated, so the gate is never held while
	// code that may block runs.
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil {
		g, err := env.hostWriteGate(f, rootVar.Name)
		if err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		defer env.hostWriteDone(g)
	}
	// Re-fetch the root binding: the RHS (or an index expression) may have
	// reassigned the same variable as a side effect, and appending onto the
	// pre-evaluation copy would silently discard that write. The root's Kind
	// can't have changed (assignment enforces the declared type).
	binding, err = env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil && f.gate.takeShared(rootVar.Name) {
		// A task has read this value without a copy (hostgate.go): change a
		// copy of it instead, which the write below stores.
		binding.Value = binding.Value.DeepCopy()
	}
	// Mutate the binding's own backing in place - no other live binding
	// aliases it (eager copies at every store site guarantee that), so this
	// stays amortised O(N) for append-in-a-loop.
	if err := checkNesting(len(steps)+1, &newVal, st); err != nil {
		return err
	}
	rootCopy := binding.Value
	rootCopy.Nest = 0
	container := &rootCopy
	for _, step := range steps {
		if container, err = i.lvalueStepInto(container, step); err != nil {
			return err
		}
		container.Nest = 0 // the append changes every container on the path
	}
	if b := env.allocBudget(); b != nil {
		// Charged before the append, which changes the root's backing in place,
		// so an append over budget changes nothing.
		n := int64(1) // one byte
		if container.Kind == runtime.KindList {
			n = runtime.ValueCellBytes
			if !storeValuePrivate(st) {
				n += copyBytes(newVal)
			}
		}
		if err := b.ChargeAt(n, st); err != nil {
			return err
		}
	}
	private := storeValuePrivate(st)
	if err := appendInto(container, newVal, st, private); err != nil {
		return err
	}
	if !private && container.Kind == runtime.KindList {
		i.recordCopy(newVal, st) // appendInto stored a copy of newVal
	}
	if err := env.assignRoot(rootVar, rootCopy); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	return nil
}

// appendInto appends newVal to the list or bytes value at container, with the
// append form's checks: a bytes element is an int in [0, 255], a list element
// matches the list's declared element type and is stored as a stamped copy (so
// a nested container keeps its ElemTyp / ValTyp and later writes into it stay
// type-checked).
func appendInto(container *runtime.Value, newVal runtime.Value, st parser.Node, private bool) error {
	switch container.Kind {
	case runtime.KindBytes:
		if newVal.Kind != runtime.KindInt {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes element must be int in [0, 255], got %s", newVal.Kind), File: file, Line: line, Col: col}
		}
		if newVal.Int() < 0 || newVal.Int() > 255 {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes element value %d out of range [0, 255]", newVal.Int()), File: file, Line: line, Col: col}
		}
		container.SetBytes(append(container.Bytes(), byte(newVal.Int())))
		return nil
	case runtime.KindList:
		if container.ElemTyp() != nil && !newVal.MatchesDeclared(*container.ElemTyp()) {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot append %s to list of declared element type %s", mismatchLabel(newVal), container.ElemTyp()), File: file, Line: line, Col: col}
		}
		stored := newVal
		if !private {
			stored = newVal.Copy()
		}
		if container.ElemTyp() != nil {
			stored = stampDeclaredType(stored, *container.ElemTyp())
		}
		container.SetList(append(container.List(), stored))
		return nil
	}
	file, line, col := posFor(st)
	return &runtime.RuntimeError{Msg: fmt.Sprintf("append `[] = ...` requires a list or bytes, got %s", container.Kind), File: file, Line: line, Col: col}
}

// execFieldAssign handles `$p.field = expr;` and chained lvalues that
// end at a field. The lvalue chain is rooted on a VarExpr,
// just like an IndexAssign, so the same "copy the binding, walk down,
// write at the leaf, reassign" pattern works. We also enforce the
// struct definition's declared type at the leaf write.
func (i *Interpreter) execFieldAssign(st *parser.FieldAssignStmt, env *Environment) error {
	rootVar := findFieldRoot(st.Target)
	if rootVar == nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: "internal: field-assign target has no root variable", File: file, Line: line, Col: col}
	}
	binding, err := env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if binding.IsConst {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot mutate contents of constant %q (const is deep)", rootVar.Name), File: file, Line: line, Col: col}
	}
	if err := env.hostReadOnly(rootVar); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	newVal, err := i.evalExpr(st.Value, env)
	if err != nil {
		return err
	}
	if st.SnapValue {
		newVal = newVal.Copy() // the target's indexes may change the global it read (argsnap.go)
	}
	// Build the lvalue step list outside-to-leaf - the AST nests with
	// the leaf-most step on the outside (e.g. `$p.a.b.c = ...` has
	// FieldAccess(c, FieldAccess(b, FieldAccess(a, VarExpr(p)))) so we
	// collect from the outside in and reverse.
	steps, err := i.collectLvalueSteps(st.Target, env, st)
	if err != nil {
		return err
	}
	// The root may be a global of the entry program that tasks read; the
	// write takes the host gate from here to its end (hostgate.go), after the
	// value and the indexes were evaluated, so the gate is never held while
	// code that may block runs.
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil {
		g, err := env.hostWriteGate(f, rootVar.Name)
		if err != nil {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		defer env.hostWriteDone(g)
	}
	// Re-fetch the root binding: the RHS or an index expression may have
	// reassigned the same variable as a side effect, and committing the
	// pre-evaluation copy would silently discard that write.
	binding, err = env.getBindingRoot(rootVar)
	if err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: rootErrMsg(rootVar.Name, err), File: file, Line: line, Col: col}
	}
	if f := env.bindingFrame(rootVar); f != nil && f.gate != nil && f.gate.takeShared(rootVar.Name) {
		// A task has read this value without a copy (hostgate.go): change a
		// copy of it instead, which the write below stores.
		binding.Value = binding.Value.DeepCopy()
	}
	// Mutate the binding's own backing in place - no other live binding
	// aliases it (eager copies at every store site guarantee that), so this
	// stays amortised O(N) for append-in-a-loop.
	if b := env.allocBudget(); b != nil {
		// Charged before the write, so a write over budget changes nothing (the
		// root's backing is changed in place): the stored copy, plus the cells
		// of a new key when the root is a map (growth deeper in the chain is not
		// seen; an overwritten key is charged as if new).
		var n int64
		if !storeValuePrivate(st) {
			n = copyBytes(newVal)
		}
		if binding.Value.Kind == runtime.KindMap {
			n += 2 * runtime.ValueCellBytes
		}
		if err := b.ChargeAt(n, st); err != nil {
			return err
		}
	}
	rootCopy := binding.Value
	if err := i.applyLvalueWrite(&rootCopy, steps, newVal, st); err != nil {
		return err
	}
	if err := env.assignRoot(rootVar, rootCopy); err != nil {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	return nil
}

// lvalueStep is one operation in a chained lvalue: either an index
// (for `[i]`) or a field name (for `.field`). Index values are
// pre-evaluated so the walker doesn't need an environment.
type lvalueStep struct {
	isField bool
	field   string
	slot    *int32 // the field node's index hint (fieldIndex)
	index   runtime.Value
	// Position info for any error raised at this step.
	file string
	line int
	col  int
}

// collectLvalueSteps walks a chained lvalue from its outside in,
// evaluating each `[i]` index, then reverses so the caller gets steps
// in root-to-leaf order.
func (i *Interpreter) collectLvalueSteps(leaf parser.Expr, env *Environment, st parser.Node) ([]lvalueStep, error) {
	var steps []lvalueStep
	for cur := leaf; cur != nil; {
		switch n := cur.(type) {
		case *parser.FieldAccessExpr:
			fl, ln, cl := posFor(n)
			steps = append(steps, lvalueStep{isField: true, field: n.Field, slot: &n.Slot, file: fl, line: ln, col: cl})
			cur = n.Target
		case *parser.IndexExpr:
			fl, ln, cl := posFor(n)
			idx, err := i.evalExpr(n.Index, env)
			if err != nil {
				return nil, err
			}
			steps = append(steps, lvalueStep{index: idx, file: fl, line: ln, col: cl})
			cur = n.Target
		case *parser.VarExpr:
			cur = nil
		default:
			file, line, col := posFor(st)
			return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("internal: unexpected lvalue node %T", n), File: file, Line: line, Col: col}
		}
	}
	// Reverse: AST is leaf-on-outside, we want root-on-outside.
	for l, r := 0, len(steps)-1; l < r; l, r = l+1, r-1 {
		steps[l], steps[r] = steps[r], steps[l]
	}
	return steps, nil
}

// applyLvalueWrite walks a copied root through the step list, descending
// into the structure at each non-leaf step, then writing newVal at the
// leaf. Leaf step semantics match writeIndexedSlot for `[i]` and the
// per-struct-field type check for `.field`.
func (i *Interpreter) applyLvalueWrite(rootCopy *runtime.Value, steps []lvalueStep, newVal runtime.Value, st parser.Node) error {
	if len(steps) == 0 {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{Msg: "internal: lvalue write with no steps", File: file, Line: line, Col: col}
	}
	// The written value (and a map key) sits len(steps) containers below the
	// root; the root's other branches were within the nesting cap already.
	if err := checkNesting(len(steps), &newVal, st); err != nil {
		return err
	}
	if err := checkNesting(len(steps), &steps[len(steps)-1].index, st); err != nil {
		return err
	}
	cur := rootCopy
	cur.Nest = 0 // the write changes every container on the path
	for k := 0; k < len(steps)-1; k++ {
		next, err := i.lvalueStepInto(cur, steps[k])
		if err != nil {
			return err
		}
		cur = next
		cur.Nest = 0
	}
	return i.lvalueWriteLeaf(cur, steps[len(steps)-1], newVal, st)
}

// lvalueStepInto descends one level into a struct field or container
// element, returning a *Value pointing into the structure so the next
// step writes through.
func (i *Interpreter) lvalueStepInto(parent *runtime.Value, step lvalueStep) (*runtime.Value, error) {
	if step.isField {
		if parent.Kind != runtime.KindStruct {
			return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("field access `.%s` requires a struct, got %s", step.field, parent.Kind), File: step.file, Line: step.line, Col: step.col}
		}
		if k := fieldIndex(parent.Fields(), step.field, step.slot); k >= 0 {
			return &parent.Fields()[k].Value, nil
		}
		return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("struct %q has no field %q", parent.StructName(), step.field), File: step.file, Line: step.line, Col: step.col}
	}
	// Fake a parser.Node for the indexInto call site - it only reads
	// position info from the node.
	return indexInto(parent, step.index, posNode{file: step.file, line: step.line, col: step.col})
}

// privateValue reports whether the value of e is held by nothing else once a
// store takes it: a fresh literal, an owned call result (rhsFreshLiteral,
// ownedCallResult), or a variable on its last use (VarExpr.Move: the binding is
// never read again, M30.2).
func privateValue(e parser.Expr) bool {
	if v, ok := e.(*parser.VarExpr); ok {
		return v.Move
	}
	return rhsFreshLiteral(e) || ownedCallResult(e)
}

// storeValuePrivate reports whether st is a field, index or append write whose
// value nothing else holds (privateValue), so it is stored without a copy. A
// value the argument-snapshot pass copied (SnapValue) is private too, but was
// copied already.
func storeValuePrivate(st parser.Node) bool {
	switch w := st.(type) {
	case *parser.FieldAssignStmt:
		return !w.SnapValue && privateValue(w.Value)
	case *parser.IndexAssignStmt:
		return !w.SnapValue && privateValue(w.Value)
	case *parser.AppendStmt:
		return !w.SnapValue && privateValue(w.Value)
	}
	return false
}

// lvalueWriteLeaf writes newVal at the leaf step. Field writes consult
// the struct definition for the declared field type so the value can be
// type-checked. Index writes route through writeIndexedSlot which
// already enforces declared element / value types.
func (i *Interpreter) lvalueWriteLeaf(parent *runtime.Value, step lvalueStep, newVal runtime.Value, st parser.Node) error {
	if step.isField {
		if parent.Kind != runtime.KindStruct {
			return &runtime.RuntimeError{Msg: fmt.Sprintf("field access `.%s` requires a struct, got %s", step.field, parent.Kind), File: step.file, Line: step.line, Col: step.col}
		}
		def, ok := i.lookupStructDef(parent.StructNS(), parent.StructName(), parent.ModPath())
		if !ok {
			return &runtime.RuntimeError{Msg: fmt.Sprintf("internal: struct %q definition missing at assignment", parent.StructName()), File: step.file, Line: step.line, Col: step.col}
		}
		// The value stores its fields in declaration order, so one index
		// serves both the definition and the value.
		if dk := fieldDeclIndex(def.Fields, step.field, step.slot); dk >= 0 {
			decl := &def.Fields[dk]
			// A module struct's field types were stamped with the module's
			// identity when it loaded, so they match the values on either side.
			declType := decl.Type
			newVal = nullToFunc(newVal, declType)
			if !newVal.MatchesDeclared(declType) {
				return &runtime.RuntimeError{Msg: fmt.Sprintf("field %q of struct %q expects %s, got %s", decl.Name, parent.StructName(), declType, runtime.TypeLabel(newVal)), File: step.file, Line: step.line, Col: step.col}
			}
			k := dk
			if k >= len(parent.Fields()) || parent.Fields()[k].Name != decl.Name {
				k = fieldIndex(parent.Fields(), decl.Name, nil)
			}
			stored := newVal
			if !storeValuePrivate(st) {
				stored = i.eagerCopy(newVal, st)
			}
			if k >= 0 {
				parent.Fields()[k].Value = stampDeclaredType(stored, declType)
				return nil
			}
			// Defensive: the field is declared but the runtime value is missing.
			parent.SetFields(append(parent.Fields(), runtime.StructField{Name: decl.Name, Value: stampDeclaredType(stored, declType)}))
			return nil
		}
		return &runtime.RuntimeError{Msg: fmt.Sprintf("struct %q has no field %q", parent.StructName(), step.field), File: step.file, Line: step.line, Col: step.col}
	}
	// Index write at the leaf - reuse the existing writer with a
	// synthetic position node so error messages point at the index
	// operation rather than the outer statement.
	private := storeValuePrivate(st)
	if err := writeIndexedSlot(parent, step.index, newVal, posNode{file: step.file, line: step.line, col: step.col}, private); err != nil {
		return err
	}
	// A list element or map value is stored as a copy (writeIndexedSlot);
	// report it like the field write above.
	if !private && (parent.Kind == runtime.KindList || parent.Kind == runtime.KindMap) {
		i.recordCopy(newVal, st)
	}
	return nil
}

// posNode lets us synthesise a parser.Node carrying just position info
// for helpers (indexInto, writeIndexedSlot) that expect one.
type posNode struct {
	file string
	line int
	col  int
}

func (p posNode) Pos() (int, int)  { return p.line, p.col }
func (p posNode) Filename() string { return p.file }

// zeroStructFor builds a zero-initialised struct value for the named
// struct. Each field gets its type's zero value, recursing through
// nested struct fields so a `def p as Point;` for
// `def struct Point { name as string, inner as Other };` produces a
// fully-populated value (no nil fields slot through to runtime
// surprises later). `ns` is empty for user-defined
// structs and set for library-provided namespaced ones.
func (i *Interpreter) zeroStructFor(ns, name, modPath string, st parser.Node) (runtime.Value, error) {
	// An opaque library type (json.Value, ...) zeroes to its registered empty
	// payload wherever it appears - a struct field or enum payload included -
	// never to a struct of its (non-existent) fields.
	if ns != "" && modPath == "" && i.isObjectType(ns, name) {
		return zeroObject(ns, name), nil
	}
	// A bare name in a module that names one of its own structs (a type no
	// resolve pass stamped) takes the module's identity, as a stamped one has.
	if ns == "" && modPath == "" && i.modulePath != "" && name != runtime.ErrorStructName {
		if _, own := i.structs[name]; own {
			ns, modPath = i.ownTypeIdentity()
		}
	}
	// Another module's struct: build it inside that module's own interpreter,
	// so nested fields naming its sibling types (or modules it imports) resolve
	// there. The value carries the module's identity, which is the identity the
	// importer uses too. A non-empty modPath resolves by canonical path (unique
	// even when two loaded modules share a stem); the stem fallback covers a
	// type that carries no ModPath. Library namespaced structs (in NSStructs)
	// fall through to the normal path below.
	if ns != "" && !i.ownModPath(modPath) {
		if _, isLib := i.NSStructs[nsKey{NS: ns, Name: name}]; !isLib || modPath != "" {
			mod := i.moduleByPath(modPath)
			if mod == nil && modPath == "" {
				mod = i.moduleByNS(ns)
			}
			if mod != nil && mod.isOwnStruct(name) {
				return mod.interp.zeroStructFor(mod.ns, name, mod.path, st)
			}
		}
	}
	def, ok := i.lookupStructDef(ns, name, modPath)
	if !ok {
		file, line, col := posFor(st)
		if ns != "" {
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct %s.%s", ns, name), File: file, Line: line, Col: col}
		}
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct %q", name), File: file, Line: line, Col: col}
	}
	fields, err := i.zeroPayload(def.Fields, st)
	if err != nil {
		return runtime.Value{}, err
	}
	if ns != "" {
		// modPath is the module identity (empty for a library struct).
		return runtime.ModuleStructVal(ns, modPath, name, fields), nil
	}
	return runtime.StructVal(name, fields), nil
}

// lookupStructDef finds a struct definition by (namespace, name, module
// path). Bare names hit the user-defined table; namespaced names hit the
// library-registered table; a non-empty modPath identifies a module struct
// by its canonical path (the identity that stays unique when two loaded
// modules share a file stem).
func (i *Interpreter) lookupStructDef(ns, name, modPath string) (*parser.StructDef, bool) {
	if i.ownModPath(modPath) {
		// This module's own struct, under the identity it carries everywhere.
		def, ok := i.structs[name]
		return def, ok
	}
	if modPath != "" {
		// A module struct: resolve through the canonical path, never the
		// stem - a stem lookup is ambiguous under a same-stem collision.
		if mod := i.moduleByPath(modPath); mod != nil {
			if def, ok := mod.interp.structs[name]; ok {
				return def, true
			}
		}
		return nil, false
	}
	if ns != "" {
		if def, ok := i.NSStructs[nsKey{NS: ns, Name: name}]; ok {
			return def, true
		}
		// A module struct reached without a ModPath: after
		// resolveDeclaredStructNS its namespace is the module stem, and the
		// definition lives in the module's own interpreter (not i.NSStructs).
		// Consult it so a cross-module field write (`$x.field = ...`) and
		// zero-value construction resolve, matching the `alias.Struct{...}`
		// literal path. Ambiguous stems return nil (the caller needs a
		// ModPath to disambiguate).
		if mod := i.moduleByNS(ns); mod != nil {
			if def, ok := mod.interp.structs[name]; ok {
				return def, true
			}
		}
		return nil, false
	}
	// A bare name: the entry program's own struct, or Error. Inside a module its
	// own structs carry the module's identity, so a bare value named like one is
	// some other program's struct, not this module's.
	if i.modulePath != "" && name != runtime.ErrorStructName {
		return nil, false
	}
	def, ok := i.structs[name]
	return def, ok
}

// findIndexRoot walks an IndexExpr chain back to the underlying VarExpr.
// The parser guarantees that an IndexAssignStmt's Target is rooted on a
// VarExpr (the chain bottom), but production code shouldn't trust that
// invariant blindly: nil indicates "no usable root" and the caller
// surfaces an internal error.
//
// the chain may also include FieldAccessExpr nodes (mixed
// `$p.list[0].field` lvalues), so the walker handles both.
func findIndexRoot(ix *parser.IndexExpr) *parser.VarExpr {
	var cur parser.Expr = ix
	for {
		switch n := cur.(type) {
		case *parser.IndexExpr:
			cur = n.Target
		case *parser.FieldAccessExpr:
			cur = n.Target
		case *parser.VarExpr:
			return n
		default:
			return nil
		}
	}
}

// findFieldRoot is findIndexRoot's twin for FieldAssignStmt - both
// chains share the same shape (a mix of `.field` and `[i]` ops rooted
// on a VarExpr).
func findFieldRoot(fa *parser.FieldAccessExpr) *parser.VarExpr {
	var cur parser.Expr = fa
	for {
		switch n := cur.(type) {
		case *parser.IndexExpr:
			cur = n.Target
		case *parser.FieldAccessExpr:
			cur = n.Target
		case *parser.VarExpr:
			return n
		default:
			return nil
		}
	}
}

// lvalueRootVar returns the VarExpr an lvalue chain (`$p`, `$p[i].f`, ...) is
// rooted on, or nil when the root is not a variable.
func lvalueRootVar(e parser.Expr) *parser.VarExpr {
	switch n := e.(type) {
	case *parser.VarExpr:
		return n
	case *parser.IndexExpr:
		return findIndexRoot(n)
	case *parser.FieldAccessExpr:
		return findFieldRoot(n)
	}
	return nil
}

// indexInto returns a *Value pointing at the slot designated by idx
// within parent. Used by both reads (in evalExpr's IndexExpr case) and
// intermediate steps of index-assign chains. Out-of-bounds list indices
// and missing map keys both error positionally.
// positioned is the minimal interface indexInto / writeIndexedSlot
// need from their statement parameter: just enough to produce
// positioned error messages. parser.Node satisfies it; the
// synthetic posNode does too without having to implement the rest of
// the unexported-method `Node` interface.
type positioned interface {
	Pos() (line, col int)
	Filename() string
}

// posOf extracts (file, line, col) from any positioned value -
// parser.Node or our synthetic posNode. Use this in helpers that take
// the positioned interface so the same code path serves both.
func posOf(p positioned) (file string, line, col int) {
	line, col = p.Pos()
	return p.Filename(), line, col
}

func indexInto(parent *runtime.Value, idx runtime.Value, st positioned) (*runtime.Value, error) {
	switch parent.Kind {
	case runtime.KindList:
		if idx.Kind != runtime.KindInt {
			file, line, col := posOf(st)
			return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("list index must be int, got %s", idx.Kind), File: file, Line: line, Col: col}
		}
		// Compare in int64 before narrowing to int: on a 32-bit build (tinygo)
		// int(1<<32) is 0, so a huge out-of-range index would pass the check and
		// read/write element 0 - a silent wrong-slot instead of an error.
		if idx.Int() < 0 || idx.Int() >= int64(len(parent.List())) {
			file, line, col := posOf(st)
			return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("list index %d out of bounds (len %d)", idx.Int(), len(parent.List())), File: file, Line: line, Col: col}
		}
		n := int(idx.Int())
		return &parent.List()[n], nil
	case runtime.KindMap:
		// A key of another type is a mistake, not a missing entry, and `==`
		// would let an int find a float key.
		if err := checkMapKey(parent, idx, st); err != nil {
			return nil, err
		}
		// Fast path: a complete index plus a hashable key answers hit and
		// miss in O(1). The index being usable means every key is hashable,
		// so a hashable key absent from it is a genuine miss.
		if enc, ok := runtime.MapKeyEncode(idx); ok && parent.MapIndexUsable() {
			if pos, hit := parent.MapIndex().Get(enc); hit {
				return &parent.Map()[pos].Value, nil
			}
			file, line, col := posOf(st)
			return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("map has no entry for key %s", idx.Display()), File: file, Line: line, Col: col}
		}
		for k := range parent.Map() {
			if parent.Map()[k].Key.Equal(idx) {
				return &parent.Map()[k].Value, nil
			}
		}
		file, line, col := posOf(st)
		return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("map has no entry for key %s", idx.Display()), File: file, Line: line, Col: col}
	}
	file, line, col := posOf(st)
	return nil, &runtime.RuntimeError{Msg: fmt.Sprintf("cannot index into %s", parent.Kind), File: file, Line: line, Col: col}
}

// writeIndexedSlot sets parent[idx] = newVal. Lists: in-bounds only.
// Maps: existing key updates in place, missing key extends the map
// (insertion order is preserved). Element/value-type mismatches error.
func writeIndexedSlot(parent *runtime.Value, idx runtime.Value, newVal runtime.Value, st positioned, private bool) error {
	switch parent.Kind {
	case runtime.KindList:
		if idx.Kind != runtime.KindInt {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("list index must be int, got %s", idx.Kind), File: file, Line: line, Col: col}
		}
		// int64 compare before narrowing (32-bit safety; see indexInto).
		if idx.Int() < 0 || idx.Int() >= int64(len(parent.List())) {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("list index %d out of bounds (len %d)", idx.Int(), len(parent.List())), File: file, Line: line, Col: col}
		}
		n := int(idx.Int())
		if parent.ElemTyp() != nil && !newVal.MatchesDeclared(*parent.ElemTyp()) {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot assign %s to list element of declared type %s", mismatchLabel(newVal), parent.ElemTyp()), File: file, Line: line, Col: col}
		}
		// Stamp the stored copy with the declared element type: an
		// unstamped nested container (a fresh literal RHS) carries no
		// ElemTyp/ValTyp of its own, and later writes into it would skip
		// the declared-type check entirely. A private value is stored as it
		// is (storeValuePrivate).
		stored := newVal
		if !private {
			stored = newVal.Copy()
		}
		if parent.ElemTyp() != nil {
			stored = stampDeclaredType(stored, *parent.ElemTyp())
		}
		parent.List()[n] = stored
		return nil
	case runtime.KindMap:
		if err := checkMapKey(parent, idx, st); err != nil {
			return err
		}
		if parent.ValTyp() != nil && !newVal.MatchesDeclared(*parent.ValTyp()) {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot assign %s to map value of declared type %s", mismatchLabel(newVal), parent.ValTyp()), File: file, Line: line, Col: col}
		}
		// Stamp the stored copy with the declared value type (same
		// reasoning as the list arm above).
		stored := newVal
		if !private {
			stored = newVal.Copy()
		}
		if parent.ValTyp() != nil {
			stored = stampDeclaredType(stored, *parent.ValTyp())
		}
		// Fast path: a hashable key goes through the index. Build it lazily
		// (once, O(n)) if this map has not been indexed yet, then every
		// update / insert is O(1) - turning `$m[$k] = $v` in a loop from
		// O(n^2) into O(n).
		if enc, hashable := runtime.MapKeyEncode(idx); hashable {
			if !parent.MapIndexUsable() {
				parent.BuildMapIndex()
			}
			if parent.MapIndexUsable() {
				mi := parent.MapIndex()
				if pos, hit := mi.Get(enc); hit {
					parent.Map()[pos].Value = stored
				} else {
					parent.SetMap(append(parent.Map(), runtime.MapEntry{Key: idx.Copy(), Value: stored}))
					mi.Set(enc, len(parent.Map())-1)
				}
				return nil
			}
			// buildMapIndex declined (duplicate-key literal): fall through.
		}
		// Linear-scan fallback: a non-hashable key, or a map the index can't
		// represent. Adding a non-hashable key disables the index for good.
		for k := range parent.Map() {
			if parent.Map()[k].Key.Equal(idx) {
				parent.Map()[k].Value = stored
				return nil
			}
		}
		// New key: append, preserving insertion order.
		parent.SetMap(append(parent.Map(), runtime.MapEntry{Key: idx.Copy(), Value: stored}))
		parent.SetMapIndex(nil)
		return nil
	case runtime.KindBytes:
		// byte slot writes accept an int in [0, 255]. Out-of-range
		// writes are positioned runtime errors (same shape as list
		// out-of-bounds), and a non-int RHS is rejected as a type error.
		if idx.Kind != runtime.KindInt {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes index must be int, got %s", idx.Kind), File: file, Line: line, Col: col}
		}
		// int64 compare before narrowing (32-bit safety; see indexInto).
		if idx.Int() < 0 || idx.Int() >= int64(len(parent.Bytes())) {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes index %d out of bounds (len %d)", idx.Int(), len(parent.Bytes())), File: file, Line: line, Col: col}
		}
		n := int(idx.Int())
		if newVal.Kind != runtime.KindInt {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes element must be int in [0, 255], got %s", newVal.Kind), File: file, Line: line, Col: col}
		}
		if newVal.Int() < 0 || newVal.Int() > 255 {
			file, line, col := posOf(st)
			return &runtime.RuntimeError{Msg: fmt.Sprintf("bytes element value %d out of range [0, 255]", newVal.Int()), File: file, Line: line, Col: col}
		}
		parent.Bytes()[n] = byte(newVal.Int())
		return nil
	}
	file, line, col := posOf(st)
	return &runtime.RuntimeError{Msg: fmt.Sprintf("cannot index-assign into %s", parent.Kind), File: file, Line: line, Col: col}
}

// checkMapKey returns an error when key is not of the key type m records.
func checkMapKey(m *runtime.Value, key runtime.Value, st positioned) error {
	kt := m.KeyTyp()
	if kt == nil || key.MatchesDeclared(*kt) {
		return nil
	}
	file, line, col := posOf(st)
	return &runtime.RuntimeError{Msg: fmt.Sprintf("map key must be %s, got %s", kt, key.Kind), File: file, Line: line, Col: col}
}

// execForEach runs the body once per element (lists), once per key (maps) or
// once per byte (bytes, each an int in [0, 255]), binding the iteration variable in a fresh per-iteration scope
// so the binding doesn't leak out and `def` re-bindings don't accumulate.
func (i *Interpreter) execForEach(st *parser.ForEachStmt, env *Environment) (blockResult, error) {
	// A range source iterates lazily: `for (def i in 0..n)` never materialises
	// the list, so a huge range costs no allocation.
	if rng, ok := st.Coll.(*parser.RangeExpr); ok {
		return i.execForEachRange(st, rng, env)
	}
	coll, err := i.evalExpr(st.Coll, env)
	if err != nil {
		return blockResult{}, err
	}
	// Surface the iteration variable's declared type to the binding so
	// MatchesDeclared works in the body. For lists it's the element type;
	// for maps it's the key type; for bytes it's int. A string is refused:
	// its elements could be bytes, code points or graphemes, and the loop
	// must say which (strings.chars, an index loop over a byte slice, ...).
	var iterType types.Type
	switch coll.Kind {
	case runtime.KindList:
		if coll.ElemTyp() != nil {
			iterType = *coll.ElemTyp()
		}
	case runtime.KindMap:
		if coll.KeyTyp() != nil {
			iterType = *coll.KeyTyp()
		}
	case runtime.KindBytes:
		iterType = types.PrimitiveType(types.TypeInt)
	case runtime.KindChannel:
		if coll.Chan() != nil {
			if et := coll.Chan().ElemTyp.Load(); et != nil {
				iterType = *et
			}
		}
	default:
		file, line, col := posFor(st)
		return blockResult{}, &runtime.RuntimeError{Msg: fmt.Sprintf("for-each requires a list, map, bytes or channel, got %s", coll.Kind), File: file, Line: line, Col: col}
	}

	body := func(iter runtime.Value) (blockResult, error) {
		// Each iteration opens its own scope so the binding is fresh. The
		// iterator and the body's defs share this one frame (matching the
		// resolver, which numbers the iterator slot 0 and body defs after
		// it). Pre-size to Body.NumSlots and bind the iterator at its
		// resolved slot: binding name-only would leave slot 0 empty, and the
		// first body `def` grows the slot slice over it, shadowing the
		// iterator with a zero binding.
		// Borrow the per-iteration frame from the pool instead of allocating
		// a fresh map + slot slice every pass. Safe to release once the body
		// returns: Jennifer has no closure that could retain the frame, and a
		// spawn in the body captures a deep-copied snapshot, not this env.
		iterEnv := borrowBlockEnv(env, st.Body.NumSlots)
		// A collection that records no element type (a literal, a function's
		// result) gives the variable the type of the element it holds.
		t := iterType
		if t.Kind == types.TypeInvalid {
			t = runtime.ShallowType(iter)
		}
		// iter comes from the loop's own deep-copied snapshot (below), so it is
		// already private - no second copy needed here; or, for a borrowing
		// loop, it aliases an element nothing writes while the loop runs.
		if err := iterEnv.DefineAt(st.IterSlot, st.VarName, iter, t, false); err != nil {
			releaseBlockEnv(iterEnv)
			file, line, col := posFor(st)
			return blockResult{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		iterEnv.depth.n++
		res, err := i.execStmts(st.Body.Stmts, iterEnv)
		iterEnv.depth.n--
		if len(iterEnv.deferred) > 0 {
			res, err = i.finishFrame(iterEnv, res, err)
		}
		releaseBlockEnv(iterEnv)
		return res, err
	}
	emit := func(iter runtime.Value) (blockResult, error) {
		if err := i.loopCheckpoint(env, st); err != nil {
			return blockResult{}, err
		}
		return body(iter)
	}

	// A channel is not a collection to snapshot: each pass receives one value,
	// as channel.recv does (a cancellation point, the received value the
	// loop's own), until the channel is closed and drained. Only the receive
	// ends the loop: a "closed" the body throws propagates like any error.
	// The checkpoint comes before the receive: a value taken from the channel
	// always reaches the body, so a cancelled consumer leaves the rest of the
	// queue to the others. The end of the stream is no iteration and has no
	// checkpoint, as with the other collections.
	if coll.Kind == runtime.KindChannel {
		state := coll.Chan()
		if state == nil {
			file, line, col := posFor(st)
			return blockResult{}, &runtime.RuntimeError{Msg: "for-each: channel has no state (uninitialized; use channel.make)", File: file, Line: line, Col: col}
		}
		cancel := env.rootCancel().CancelSignal()
		for {
			if state.Drained() {
				return blockResult{}, nil
			}
			if err := i.loopCheckpoint(env, st); err != nil {
				return blockResult{}, err
			}
			v, ok, err := state.Recv(cancel)
			if err != nil {
				file, line, col := posFor(st)
				return blockResult{}, builtinError(err, file, line, col)
			}
			if !ok {
				return blockResult{}, nil
			}
			if bud := env.allocBudget(); bud != nil {
				if err := bud.ChargeAt(allocEstimate(v), st); err != nil {
					return blockResult{}, err
				}
			}
			res, err := body(v)
			if err != nil {
				return blockResult{}, err
			}
			if res.hasReturn {
				return res, nil
			}
			if res.hasBreak {
				return blockResult{}, nil
			}
		}
	}

	// Iterate a deep copy of the collection so the loop is fully independent of
	// in-loop mutation to the same binding. A shallow header copy is not enough:
	// a nested in-place write (`$grid[1][0] = 99`) mutates backing the header
	// still points at, so a later iteration would yield the mutated value - the
	// value-semantics violation the per-iteration copy could not prevent (it
	// copies too late, after the mutation). One deep copy up front is O(n) once
	// and always consistent; the per-iteration bind then needs no further copy.
	//
	// The resolver marks a loop whose body writes neither the source's roots
	// nor the loop variable (ForEachStmt.Borrow): nothing can change the
	// source while it runs, so it iterates the source in place, and the loop
	// variable aliases each element read-only. A loop that leaves early then
	// pays nothing for the elements it never reaches.
	snap := coll
	if !(st.Borrow && (!st.BorrowGate || env.borrowDefs)) {
		snap = coll.Copy()
		// The snapshot is a deep copy, so it counts against the task's
		// allocation budget like any other copy.
		if bud := env.allocBudget(); bud != nil {
			if err := bud.ChargeAt(copyBytes(snap), st); err != nil {
				return blockResult{}, err
			}
		}
	}
	switch coll.Kind {
	case runtime.KindList:
		snapshot := snap.List()
		for _, elem := range snapshot {
			res, err := emit(elem)
			if err != nil {
				return blockResult{}, err
			}
			if res.hasReturn {
				return res, nil
			}
			if res.hasBreak {
				return blockResult{}, nil
			}
		}
	case runtime.KindMap:
		snapshot := snap.Map()
		for _, entry := range snapshot {
			res, err := emit(entry.Key)
			if err != nil {
				return blockResult{}, err
			}
			if res.hasReturn {
				return res, nil
			}
			if res.hasBreak {
				return blockResult{}, nil
			}
		}
	case runtime.KindBytes:
		// The snapshot is the loop's own copy: writes to the bytes in the
		// body (`$b[0] = 9`) do not change what later iterations see.
		for _, b := range snap.Bytes() {
			res, err := emit(runtime.IntVal(int64(b)))
			if err != nil {
				return blockResult{}, err
			}
			if res.hasReturn {
				return res, nil
			}
			if res.hasBreak {
				return blockResult{}, nil
			}
		}
	}
	return blockResult{}, nil
}

func (i *Interpreter) execIf(st *parser.IfStmt, env *Environment) (blockResult, error) {
	cond, err := i.evalBool(st.Cond, env, "`if` condition")
	if err != nil {
		return blockResult{}, err
	}
	if cond {
		return i.execBlock(st.Then, env)
	}
	for idx, c := range st.ElseIfs {
		ok, err := i.evalBool(c, env, "`elseif` condition")
		if err != nil {
			return blockResult{}, err
		}
		if ok {
			return i.execBlock(st.ElseIfBodies[idx], env)
		}
	}
	if st.Else != nil {
		return i.execBlock(st.Else, env)
	}
	return blockResult{}, nil
}

// execMatch evaluates the subject once, then checks each `when` arm top-to-bottom,
// comparing the subject to the arm's values by strict `==` (Value.Equal, the same
// path the `==` operator uses). The first matching arm's block runs in its own
// scope; a `when`'s values are evaluated left-to-right only until one matches.
// With no matching arm and no `else`, the statement is a no-op. There is no
// fall-through, and `break` / `continue` in an arm act on the enclosing loop.
func (i *Interpreter) execMatch(st *parser.MatchStmt, env *Environment) (blockResult, error) {
	subject, err := i.evalExpr(st.Subject, env)
	if err != nil {
		return blockResult{}, err
	}
	if st.SnapSubject {
		subject = subject.Copy() // an arm's values may change the global it read (argsnap.go)
	}
	isEnum := subject.Kind == runtime.KindEnum
	for ai := range st.Arms {
		arm := &st.Arms[ai]
		// Enum-pattern arm (`when Circle(c)` / `when Empty`): the resolver set
		// Variant when the subject is a known enum type. Match on the active
		// variant tag and bind the payload; value comparison never applies.
		if arm.Variant != "" {
			if isEnum && subject.Variant() == arm.Variant {
				return i.runPatternArm(arm, arm.Bind, subject, env)
			}
			continue
		}
		// A value arm, OR - in code the resolver did not see (REPL input) -
		// an enum-pattern arm it never rewrote. If the subject is an enum,
		// read the arm head as a variant pattern at runtime before falling
		// back to `==`.
		if isEnum && len(arm.Values) == 1 {
			if variant, bind, ok := i.enumArmPattern(arm.Values[0], subject); ok {
				if subject.Variant() == variant {
					return i.runPatternArm(arm, bind, subject, env)
				}
				continue
			}
		}
		for _, ve := range arm.Values {
			v, err := i.evalExpr(ve, env)
			if err != nil {
				return blockResult{}, err
			}
			if subject.Equal(v) {
				return i.execBlock(arm.Body, env)
			}
		}
	}
	if st.Else != nil {
		return i.execBlock(st.Else, env)
	}
	return blockResult{}, nil
}

// enumArmPattern reads an unresolved `when` arm head as a variant pattern of the
// subject's enum: `Variant` (a ConstRef) or `Variant(bind)` (a Call binding one
// bare name). It returns ok only when the name is an actual variant of the
// subject's enum, so a genuine value arm (`when $other`, `when SOME_CONST`) still
// falls through to value comparison. Only the resolver-skipped paths (spawn /
// REPL) reach here; the batch path arrives pre-rewritten with arm.Variant set.
func (i *Interpreter) enumArmPattern(e parser.Expr, subject runtime.Value) (variant, bind string, ok bool) {
	var name string
	switch ex := e.(type) {
	case *parser.ConstRefExpr:
		name = ex.Name
	case *parser.CallExpr:
		if len(ex.Args) != 1 {
			return "", "", false
		}
		a, isRef := ex.Args[0].(*parser.ConstRefExpr)
		if !isRef {
			return "", "", false
		}
		name, bind = ex.Callee, a.Name
	default:
		return "", "", false
	}
	def, found := i.lookupEnumDef(subject.StructNS(), subject.StructName(), subject.ModPath())
	if !found {
		return "", "", false
	}
	for vi := range def.Variants {
		if def.Variants[vi].Name == name {
			return name, bind, true
		}
	}
	return "", "", false
}

// runPatternArm runs an enum-variant pattern arm's body, binding the variant
// payload (when the arm has a binder) as a read-only snapshot in a fresh frame.
// BindSlot >= 0 uses the resolver-assigned slot; < 0 (spawn / REPL, unresolved)
// binds by name. The payload carries runtime.MatchPayloadNS so it can never be re-bound
// to a declared type, and is `const` so a write gets a clean "cannot mutate"
// error rather than a struct-def-lookup failure - build a fresh value to
// transform it. Mirrors how execForEach seeds its iteration variable.
func (i *Interpreter) runPatternArm(arm *parser.MatchArm, bind string, subject runtime.Value, env *Environment) (blockResult, error) {
	if bind == "" {
		return i.execBlock(arm.Body, env)
	}
	fields := make([]runtime.StructField, len(subject.Fields()))
	for k, f := range subject.Fields() {
		fields[k] = runtime.StructField{Name: f.Name, Value: f.Value.Copy()}
	}
	payload := runtime.NamespacedStructVal(runtime.MatchPayloadNS, subject.Variant(), fields)
	frame := borrowBlockEnv(env, arm.Body.NumSlots)
	var derr error
	if arm.BindSlot >= 0 {
		derr = frame.DefineAt(arm.BindSlot, bind, payload, types.Type{}, true)
	} else {
		derr = frame.Define(bind, payload, types.Type{}, true)
	}
	if derr != nil {
		releaseBlockEnv(frame)
		file, line, col := posFor(arm)
		return blockResult{}, &runtime.RuntimeError{Msg: derr.Error(), File: file, Line: line, Col: col}
	}
	frame.depth.n++
	res, err := i.execStmts(arm.Body.Stmts, frame)
	frame.depth.n--
	if len(frame.deferred) > 0 {
		res, err = i.finishFrame(frame, res, err)
	}
	releaseBlockEnv(frame)
	return res, err
}

func (i *Interpreter) execWhile(st *parser.WhileStmt, env *Environment) (blockResult, error) {
	for {
		if err := i.loopCheckpoint(env, st); err != nil {
			return blockResult{}, err
		}
		cond, err := i.evalBool(st.Cond, env, "`while` condition")
		if err != nil {
			return blockResult{}, err
		}
		if !cond {
			return blockResult{}, nil
		}
		res, err := i.execBlock(st.Body, env)
		if err != nil {
			return blockResult{}, err
		}
		if res.hasReturn {
			return res, nil
		}
		if res.hasBreak {
			return blockResult{}, nil
		}
		// hasContinue (or no flow): fall through to the next iteration.
	}
}

func (i *Interpreter) execFor(st *parser.ForStmt, env *Environment) (blockResult, error) {
	// for-statements introduce their own scope: the init's binding (if any)
	// is visible in cond/step/body, but NOT after the loop. Borrow the header
	// frame from the pool (freed on every exit path via defer) so a `for`
	// nested in a hot loop doesn't allocate a fresh frame each pass; the body
	// block borrows its own frame under this one. Pre-size to HeaderSlots so
	// the Init `def` binds into an existing slot instead of growing the slice.
	forEnv := borrowBlockEnv(env, st.HeaderSlots)
	defer releaseBlockEnv(forEnv)
	if st.Init != nil {
		if _, err := i.execStmt(st.Init, forEnv); err != nil {
			return blockResult{}, err
		}
	}
	for {
		if err := i.loopCheckpoint(env, st); err != nil {
			return blockResult{}, err
		}
		if st.Cond != nil {
			cond, err := i.evalBool(st.Cond, forEnv, "`for` condition")
			if err != nil {
				return blockResult{}, err
			}
			if !cond {
				return blockResult{}, nil
			}
		}
		res, err := i.execBlock(st.Body, forEnv)
		if err != nil {
			return blockResult{}, err
		}
		if res.hasReturn {
			return res, nil
		}
		if res.hasBreak {
			return blockResult{}, nil
		}
		// On `continue` (or no flow) we still run the step before the
		// next condition check, matching the C-style for loop where
		// `continue` jumps to the step, not past it.
		if st.Step != nil {
			if _, err := i.execStmt(st.Step, forEnv); err != nil {
				return blockResult{}, err
			}
		}
	}
}

// execRepeat runs the body at least once, then re-checks `until`
// AFTER each pass. The loop exits when the condition is true (the
// inversion is the whole reason `until` was picked over `do { } while
// !cond`). Same break/continue handling as the other loops.
func (i *Interpreter) execRepeat(st *parser.RepeatStmt, env *Environment) (blockResult, error) {
	for {
		if err := i.loopCheckpoint(env, st); err != nil {
			return blockResult{}, err
		}
		res, err := i.execBlock(st.Body, env)
		if err != nil {
			return blockResult{}, err
		}
		if res.hasReturn {
			return res, nil
		}
		if res.hasBreak {
			return blockResult{}, nil
		}
		// hasContinue (or no flow): re-evaluate `until` before the next pass.
		done, err := i.evalBool(st.Cond, env, "`repeat ... until` condition")
		if err != nil {
			return blockResult{}, err
		}
		if done {
			return blockResult{}, nil
		}
	}
}

// execExit terminates the program by returning a sentinel `exitSignal`
// error that propagates up through every frame to Run / EvalInteractive.
// The CLI catches the sentinel and translates it into an OS exit code.
// See P4.
func (i *Interpreter) execExit(st *parser.ExitStmt, env *Environment) (blockResult, error) {
	code := int64(0)
	if st.Code != nil {
		v, err := i.evalExpr(st.Code, env)
		if err != nil {
			return blockResult{}, err
		}
		if v.Kind != runtime.KindInt {
			file, line, col := posFor(st.Code)
			return blockResult{}, &runtime.RuntimeError{Msg: fmt.Sprintf("`exit` argument must be int, got %s", v.Kind), File: file, Line: line, Col: col}
		}
		code = v.Int()
	}
	return blockResult{}, &runtime.ExitSignal{Code: int(code)}
}

// execThrow evaluates the thrown expression and returns an
// *ErrorSignal carrying its value. Position is the `throw` keyword's
// own source location so a top-level uncaught throw points at the
// statement, not deep inside whatever expression built the value.
func (i *Interpreter) execThrow(st *parser.ThrowStmt, env *Environment) error {
	v, err := i.evalExpr(st.Value, env)
	if err != nil {
		return err
	}
	file, line, col := posFor(st)
	return &runtime.ErrorSignal{Value: stampThrowSite(i.eagerCopy(v, st), file, line, col), File: file, Line: line, Col: col}
}

// errorLocationZero reports whether field is one of the location fields
// (file / line / col) an `Error{...}` literal may leave out, and its zero. Only
// the reserved `Error` struct has them: a thrown Error with no location takes
// the throw site's (stampThrowSite), so `throw Error{kind: k, message: m};`
// needs no placeholder location.
func errorLocationZero(ex *parser.StructLit, field string) (runtime.Value, bool) {
	if ex.NS != "" || ex.Name != runtime.ErrorStructName {
		return runtime.Value{}, false
	}
	switch field {
	case "file":
		return runtime.StringVal(""), true
	case "line", "col":
		return runtime.IntVal(0), true
	}
	return runtime.Value{}, false
}

// stampThrowSite fills the location of a thrown `Error` that has none (file
// "", line 0, col 0) with the throw site, so a caught error says where it was
// raised. An Error that already carries a location - a caught runtime error
// rethrown, or one built with an explicit position - is left as is; so is any
// other thrown value.
func stampThrowSite(v runtime.Value, file string, line, col int) runtime.Value {
	if v.Kind != runtime.KindStruct || v.StructNS() != "" || v.StructName() != runtime.ErrorStructName {
		return v
	}
	var fileIdx, lineIdx, colIdx = -1, -1, -1
	for k, f := range v.Fields() {
		switch f.Name {
		case "file":
			fileIdx = k
		case "line":
			lineIdx = k
		case "col":
			colIdx = k
		}
	}
	if fileIdx < 0 || lineIdx < 0 || colIdx < 0 ||
		v.Fields()[fileIdx].Value.Str() != "" || v.Fields()[lineIdx].Value.Int() != 0 || v.Fields()[colIdx].Value.Int() != 0 {
		return v
	}
	v.Fields()[fileIdx].Value = runtime.StringVal(file)
	v.Fields()[lineIdx].Value = runtime.IntVal(int64(line))
	v.Fields()[colIdx].Value = runtime.IntVal(int64(col))
	return v
}

// deferredCall is a `defer`red call: the original call expression plus its
// arguments already evaluated (and snapshotted) at the defer site. Only the args
// are captured early - the callee dispatch happens when the call runs, by feeding
// the captured values back through the normal call path as PreEval literals.
// onError marks an `errdefer`: run only when the frame is exiting with a
// propagating error (see runDeferredCalls).
type deferredCall struct {
	call    parser.Expr // *parser.CallExpr or *parser.QualifiedCallExpr
	args    []runtime.Value
	onError bool
}

// execDefer evaluates the deferred call's arguments now and records the call on
// the current frame; the call itself runs when the frame exits (finishFrame).
// Handles both `defer` and `errdefer` (DeferStmt.OnError).
func (i *Interpreter) execDefer(st *parser.DeferStmt, env *Environment) error {
	argExprs := deferCallArgs(st.Call)
	args := make([]runtime.Value, len(argExprs))
	for idx, a := range argExprs {
		v, err := i.evalExpr(a, env)
		if err != nil {
			return err
		}
		// Snapshot the argument value at the defer site (Go's defer semantics):
		// a later mutation of the source binding must not change what the
		// deferred call receives. Copy is cheap for scalars and handle structs.
		args[idx] = i.eagerCopy(v, a)
	}
	env.deferred = append(env.deferred, deferredCall{call: st.Call, args: args, onError: st.OnError})
	return nil
}

// deferCallArgs returns the argument expressions of the two call shapes the
// parser allows after `defer`.
func deferCallArgs(call parser.Expr) []parser.Expr {
	switch c := call.(type) {
	case *parser.CallExpr:
		return c.Args
	case *parser.QualifiedCallExpr:
		return c.Args
	}
	return nil
}

// finishFrame runs env's deferred calls (LIFO) as the frame exits and merges
// their outcome with the frame's result. It is a no-op (and allocation-free)
// when the frame registered no defer - the common case. A deferred call that
// errors supersedes a normal / return / break / continue / throw outcome (Go's
// panic-in-defer rule), but never an ExitSignal: exit is the strongest,
// uncatchable escape, so it still runs the defers but is not overridden by one
// that fails.
func (i *Interpreter) finishFrame(env *Environment, res blockResult, err error) (blockResult, error) {
	if len(env.deferred) == 0 {
		return res, err
	}
	// `return $g;` yields the binding's value without a copy (the caller copies
	// it), and a deferred call that changes $g in place would change the value
	// already returned: take it out of reach first.
	// The deferred calls return values of their own through the same chain,
	// so the frame's is kept aside while they run.
	var ret runtime.Value
	if res.hasReturn {
		ret = env.depth.ret
		if isCompoundCopyKind(ret.Kind) {
			ret = ret.DeepCopy()
		}
	}
	derr := i.runDeferredCalls(env, err)
	if res.hasReturn {
		env.depth.ret = ret
	}
	if derr == nil || isExit(err) {
		return res, err
	}
	return blockResult{}, derr
}

// errdeferFires reports whether an `errdefer` should run for a frame exiting with
// err: only a genuinely propagating error (a `throw` or a runtime error) arms
// errdefers, never a nil (success / return / break / continue, none of which
// reach here as an error) or an *ExitSignal (a deliberate termination, not a
// failure).
func errdeferFires(err error) bool { return err != nil && !isExit(err) }

// isExit reports whether err is an `exit` on its way out.
func isExit(err error) bool {
	_, ok := err.(*runtime.ExitSignal)
	return ok
}

// runDeferredCalls invokes env.deferred in LIFO order, always running every one
// (a failure does not stop the rest - cleanup should complete). err is what the
// frame is exiting with; an `errdefer` entry runs only while that is a
// propagating error. A deferred call that itself errors replaces it for the
// entries still to run - the frame IS now exiting with an error, so an
// earlier-registered errdefer (e.g. the release of a resource acquired before
// the failing defer) still fires. An `exit`, the frame's or a deferred call's,
// is final: a later failure does not replace it, and no errdefer runs after it.
// Returns the last error a deferred call produced, or the exit one ran, or nil,
// and clears the frame's list first so a deferred call cannot re-enter its own
// frame's list.
//
// Loops in the calls do not stop at their cancellation checkpoint
// (loopCheckpoint): a cancelled task runs its cleanup to the end.
func (i *Interpreter) runDeferredCalls(env *Environment, err error) error {
	d := env.deferred
	if len(d) == 0 {
		return nil
	}
	env.deferred = nil
	chain := env.depth
	chain.deferring++
	defer func() { chain.deferring-- }()
	var derr error
	for j := len(d) - 1; j >= 0; j-- {
		if d[j].onError && !errdeferFires(err) {
			continue
		}
		if e := i.invokeDeferred(d[j], env); e != nil && !isExit(err) {
			derr, err = e, e
		}
	}
	return derr
}

// invokeDeferred runs one captured call by splicing its snapshotted arguments
// back into a shallow clone of the call expression as PreEval literals, then
// dispatching through the normal call path - so user methods, namespaced
// builtins, and module functions all run unchanged (the clone preserves the
// resolver's pre-stamped Method / Fn pointers).
func (i *Interpreter) invokeDeferred(dc deferredCall, env *Environment) error {
	file, line, col := posFor(dc.call)
	litArgs := make([]parser.Expr, len(dc.args))
	for k, v := range dc.args {
		litArgs[k] = parser.NewPreEval(v, file, line, col)
	}
	switch c := dc.call.(type) {
	case *parser.CallExpr:
		clone := *c
		clone.Args = litArgs
		_, err := i.evalCall(&clone, env)
		return err
	case *parser.QualifiedCallExpr:
		clone := *c
		clone.Args = litArgs
		_, err := i.evalQualifiedCall(&clone, env)
		return err
	}
	return nil
}

// execTry runs the body and, if it produces a catchable error
// (*ErrorSignal from `throw`, or *runtime.RuntimeError from a builtin /
// language operation), runs the handler with the catch variable
// bound to the thrown value. *ExitSignal propagates uncaught (the
// program-level escape is uncatchable per spec). blockResult flags
// (return/break/continue) flow through unchanged so the surrounding
// method / loop sees them.
func (i *Interpreter) execTry(st *parser.TryStmt, env *Environment) (blockResult, error) {
	// Run the body in its own frame (the resolver scopes body defs there), so
	// a `def` skipped by a throw is out of scope afterward rather than leaving
	// a zeroed slot in the enclosing frame that reads as null.
	bodyEnv := borrowBlockEnv(env, st.Body.NumSlots)
	bodyEnv.depth.n++
	res, err := i.execStmts(st.Body.Stmts, bodyEnv)
	bodyEnv.depth.n--
	// Body defers run at body exit, before the catch. A defer that throws is
	// itself catchable here (it is lexically part of the try body).
	if len(bodyEnv.deferred) > 0 {
		res, err = i.finishFrame(bodyEnv, res, err)
	}
	releaseBlockEnv(bodyEnv)
	if err == nil {
		return res, nil
	}
	// ExitSignal is uncatchable - propagate.
	if _, ok := err.(*runtime.ExitSignal); ok {
		return blockResult{}, err
	}
	// Convert err into the catch value.
	var caught runtime.Value
	switch e := err.(type) {
	case *runtime.ErrorSignal:
		caught = e.Value
	case *runtime.RuntimeError:
		caught = runtime.RuntimeErrorValue(e)
	default:
		// Unknown error type - don't try to catch it; let it propagate.
		return blockResult{}, err
	}
	// Bind the catch variable in a fresh handler frame, then run the
	// handler. The frame is pre-sized to CatchBody.NumSlots and the
	// variable bound at its resolved slot (slot 0), mirroring
	// execForEach: binding name-only would leave slot 0 empty, and the
	// first catch-body `def` would grow the slot slice over it, making
	// every later slot-resolved read of the catch variable hit a zeroed
	// (null) binding. In the resolver-less REPL path CatchSlot is -1,
	// so DefineAt falls back to the name map and still runs the
	// no-shadowing check (the resolver rejects shadowing at parse time
	// on the batch path).
	declType := types.StructType(runtime.ErrorStructName)
	if caught.Kind != runtime.KindStruct || caught.StructName() != runtime.ErrorStructName {
		// User threw a non-Error value (any kind is permitted by the
		// spec). The variable takes the type of that value, so the catch
		// body can assign it one of the same type.
		declType = runtime.ShallowType(caught)
	}
	catchEnv := borrowBlockEnv(env, st.CatchBody.NumSlots)
	if err := catchEnv.DefineAt(st.CatchSlot, st.CatchName, i.eagerCopy(caught, posNode{file: st.CatchFile, line: st.CatchLine, col: st.CatchCol}), declType, false); err != nil {
		releaseBlockEnv(catchEnv)
		return blockResult{}, &runtime.RuntimeError{Msg: err.Error(), File: st.CatchFile, Line: st.CatchLine, Col: st.CatchCol}
	}
	catchEnv.depth.n++
	res, err = i.execStmts(st.CatchBody.Stmts, catchEnv)
	catchEnv.depth.n--
	if len(catchEnv.deferred) > 0 {
		res, err = i.finishFrame(catchEnv, res, err)
	}
	releaseBlockEnv(catchEnv)
	return res, err
}

// evalBool evaluates an expression that must yield a bool; otherwise it
// produces a positional runtime error referring to `ctx`.
func (i *Interpreter) evalBool(e parser.Expr, env *Environment, ctx string) (bool, error) {
	if r, ok := fastCondition(e, env); ok {
		return r, nil
	}
	v, err := i.evalExpr(e, env)
	if err != nil {
		return false, err
	}
	if v.Kind != runtime.KindBool {
		file, line, col := posFor(e)
		return false, &runtime.RuntimeError{Msg: fmt.Sprintf("%s must be bool, got %s", ctx, v.Kind), File: file, Line: line, Col: col}
	}
	return v.Bool(), nil
}

// evalInterpString evaluates a cooked-string interpolation: the literal chunks
// concatenated with each slot value stringified via Display (the same form
// convert.toString produces), so no `use convert` is needed and any value kind
// interpolates. Kept out of evalExpr so its builder does not enlarge the frame
// of every expression evaluation.
//
// A string that starts with its assignment's own target (Accum) is an append:
// the target's value is kept aside and the rest built and appended to it.
func (i *Interpreter) evalInterpString(ex *parser.InterpStringExpr, env *Environment) (runtime.Value, error) {
	var b strings.Builder
	var head runtime.Value // the target's string, when there is one (Accum)
	headLen := 0
	litBytes := 0 // literal text still to come
	for k := range ex.Parts {
		litBytes += len(ex.Parts[k].Lit)
	}
	// The rune count is the sum over the pieces, unless one starts inside a
	// sequence that the piece before it may have begun.
	runes, exact := 0, true
	for k := range ex.Parts {
		part := &ex.Parts[k]
		if part.Expr == nil {
			b.WriteString(part.Lit)
			runes += utf8.RuneCountInString(part.Lit)
			exact = exact && !runtime.JoinsRune(part.Lit)
			litBytes -= len(part.Lit)
			continue
		}
		env.depth.n++
		v, err := i.evalExpr(part.Expr, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		if v.Kind == runtime.KindString {
			s := v.Str()
			if headLen+b.Len()+len(s) > limits.MaxStringBytes {
				return runtime.Value{}, interpLimitErr(ex)
			}
			if k == 0 && ex.Accum {
				head, headLen = v, len(s)
				continue
			}
			b.Grow(len(s) + litBytes)
			b.WriteString(s)
			runes += v.RuneLen()
			exact = exact && !runtime.JoinsRune(s)
			continue
		}
		start := b.Len()
		v.DisplayTo(&b, false)
		if headLen+b.Len() > limits.MaxStringBytes {
			return runtime.Value{}, interpLimitErr(ex)
		}
		runes += utf8.RuneCountInString(b.String()[start:])
	}
	var out runtime.Value
	if exact {
		out = runtime.StringValRunes(b.String(), runes)
	} else {
		out = runtime.StringVal(b.String())
	}
	if head.Kind != runtime.KindString {
		if bud := env.allocBudget(); bud != nil {
			if err := bud.ChargeAt(int64(b.Len()), ex); err != nil {
				return runtime.Value{}, err
			}
		}
		return out, nil
	}
	if err := chargeConcat(env, ex, true, head, b.Len()); err != nil {
		return runtime.Value{}, err
	}
	return runtime.AppendStr(head, out), nil
}

// interpLimitErr is the string cap's error for an interpolated string.
func interpLimitErr(ex *parser.InterpStringExpr) error {
	return &runtime.RuntimeError{Kind: "limit", Msg: fmt.Sprintf("interpolated string exceeds the %d-byte limit", limits.MaxStringBytes), File: ex.File, Line: ex.Line, Col: ex.Col}
}

func (i *Interpreter) evalExpr(e parser.Expr, env *Environment) (runtime.Value, error) {
	switch ex := e.(type) {
	case *parser.PreEval:
		// A value captured at a `defer` site, spliced back into the call's
		// argument list (see invokeDeferred). Return it verbatim.
		return ex.Value.(runtime.Value), nil
	case *parser.IntLit:
		return runtime.IntVal(ex.Value), nil
	case *parser.FloatLit:
		return runtime.FloatVal(ex.Value), nil
	case *parser.StringLit:
		return runtime.StringVal(ex.Value), nil
	case *parser.InterpStringExpr:
		return i.evalInterpString(ex, env)
	case *parser.BoolLit:
		return runtime.BoolVal(ex.Value), nil
	case *parser.NullLit:
		return runtime.Null(), nil
	case *parser.VarExpr:
		// prefer the O(1) slot path when the resolver
		// annotated this reference. Falls back to the O(depth) name
		// walk otherwise (REPL, hand-built AST fragments).
		var v runtime.Value
		var err error
		if ex.Slot >= 0 {
			v, err = env.GetAt(ex.Depth, ex.Slot, ex.Name)
		} else {
			v, err = env.Get(ex.Name)
		}
		if err != nil {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		// Return the binding's value directly. It may share slice / map
		// headers with the stored binding, but that is safe: any site that
		// stores it into another binding (execDefine / execAssign /
		// bindParamValue) deep-copies first, and the mutation sites fetch
		// their target via GetBinding, not this path.
		return v, nil
	case *parser.ConstRefExpr:
		// 1. User scope first (variables and `def const`). Prefer the O(1) slot
		// path when the resolver annotated this reference; fall back to the
		// name-map walk (REPL / hand-built AST) otherwise.
		var b Binding
		var err error
		if ex.Slot >= 0 {
			b, err = env.GetBindingAt(ex.Depth, ex.Slot, ex.Name)
		} else {
			b, err = env.GetBinding(ex.Name)
		}
		if err == nil {
			if b.Name == "" && ex.Slot >= 0 {
				// The resolver bound this name to a global slot whose `def const`
				// has not run yet: a method reached during top-level init reads a
				// constant defined further down.
				return runtime.Value{}, earlyConstError(ex)
			}
			if !b.IsConst {
				file, line, col := posFor(ex)
				return runtime.Value{}, &runtime.RuntimeError{
					Msg:  fmt.Sprintf("%q is a variable; use `$%s` to reference it", ex.Name, ex.Name),
					File: file, Line: line, Col: col,
				}
			}
			return b.Value, nil
		}
		// 2. Library-provided constants (e.g. math.PI), only when the
		// owning library has been `use`d.
		if c, ok := i.LibConstants[ex.Name]; ok {
			if !i.imported[c.Lib] {
				file, line, col := posFor(ex)
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("`%s` requires `use %s;`", ex.Name, c.Lib), File: file, Line: line, Col: col}
			}
			return c.Value, nil
		}
		// 3. A bare top-level method name used in expression position (not
		// followed by `(`) is a first-class function value. Since a method name
		// can never collide with a variable / constant (the def/func namespace is
		// shared), reaching here unambiguously means the function value.
		if m, ok := i.methods[ex.Name]; ok {
			// Record the defining interpreter so a cross-module call runs the body
			// in its home context (its own `use` / `import` namespaces resolve).
			return runtime.FuncValIn(m, i), nil
		}
		if ex.Later {
			return runtime.Value{}, earlyConstError(ex)
		}
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("undefined name %q", ex.Name), File: file, Line: line, Col: col}
	case *parser.BinaryExpr:
		return i.evalBinary(ex, env)
	case *parser.UnaryExpr:
		return i.evalUnary(ex, env)
	case *parser.CallExpr:
		return i.evalCall(ex, env)
	case *parser.CallValueExpr:
		return i.evalCallValue(ex, env)
	case *parser.LenExpr:
		return i.evalLen(ex, env)
	case *parser.FuncLit:
		return i.evalFuncLit(ex, env)
	case *parser.SpawnExpr:
		return i.evalSpawn(ex, env)
	case *parser.QualifiedCallExpr:
		return i.evalQualifiedCall(ex, env)
	case *parser.QualifiedConstRefExpr:
		return i.evalQualifiedConst(ex)
	case *parser.ListLit:
		return i.evalListLit(ex, env)
	case *parser.MapLit:
		return i.evalMapLit(ex, env)
	case *parser.IndexExpr:
		return i.evalIndex(ex, env)
	case *parser.RangeExpr:
		return i.evalRange(ex, env)
	case *parser.SliceExpr:
		return i.evalSlice(ex, env)
	case *parser.StructLit:
		return i.evalStructLit(ex, env)
	case *parser.FieldAccessExpr:
		return i.evalFieldAccess(ex, env)
	}
	file, line, col := posFor(e)
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unsupported expression type %T", e), File: file, Line: line, Col: col}
}

// earlyConstError is the error of a function or func literal that reads a
// top-level constant before its `def const` has run.
func earlyConstError(ex *parser.ConstRefExpr) error {
	file, line, col := posFor(ex)
	return &runtime.RuntimeError{
		Msg:  fmt.Sprintf("constant %s is read before its definition has run; top-level constants are defined in source order, so define it above the code that first reaches this read", ex.Name),
		File: file, Line: line, Col: col,
	}
}

// evalListLit builds a runtime list from a literal. Element types come
// from the values; the declared element type is set later by the
// surrounding Define/Assign when MatchesDeclared runs. The "list of T"
// constraint is enforced at assignment time, not literal time.
func (i *Interpreter) evalListLit(ex *parser.ListLit, env *Environment) (runtime.Value, error) {
	out := make([]runtime.Value, 0, len(ex.Elements))
	h := 0
	for _, e := range ex.Elements {
		env.depth.n++
		v, err := i.evalExpr(e, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		if err := literalChild(&v, e, &h); err != nil {
			return runtime.Value{}, err
		}
		out = append(out, i.literalElementValue(env, e, v))
	}
	// Element type is left unset on the raw literal; the receiving
	// binding's MatchesDeclared check stamps it on via type inference at
	// the Define site. This keeps `[1, 2, 3]` usable as both `list of int`
	// and `list of int`-element nesting without re-parsing.
	if b := env.allocBudget(); b != nil {
		n := runtime.ValueCellBytes * int64(len(out))
		for k, e := range ex.Elements {
			n += i.literalElemBytes(e, out[k])
		}
		if err := b.ChargeAt(n, ex); err != nil {
			return runtime.Value{}, err
		}
	}
	lv := runtime.GenericListVal(out)
	lv.Nest = uint16(h + 1)
	return lv, nil
}

// evalMapLit builds a runtime map from a literal. Insertion order is
// preserved (the entries slice is built in source order); deduplication
// is *not* performed here - duplicate keys are caught when the value is
// assigned to a typed binding, or simply produce extra entries the
// reader can spot.
func (i *Interpreter) evalMapLit(ex *parser.MapLit, env *Environment) (runtime.Value, error) {
	entries := make([]runtime.MapEntry, 0, len(ex.Keys))
	// A duplicate key makes a corrupt two-entry map (only the first reachable),
	// so reject it. Hashable keys go through a seen-set; the rare non-hashable
	// key (a list / map) falls back to an Equal scan of prior such keys.
	seen := runtime.NewMapIndex(len(ex.Keys))
	var nonHashable []runtime.Value
	h := 0
	for k, keyExpr := range ex.Keys {
		env.depth.n++
		key, err := i.evalExpr(keyExpr, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		if err := literalChild(&key, keyExpr, &h); err != nil {
			return runtime.Value{}, err
		}
		if enc, hashable := runtime.MapKeyEncode(key); hashable {
			if _, dup := seen.Get(enc); dup {
				file, line, col := posFor(keyExpr)
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("duplicate key %s in map literal", key.Display()), File: file, Line: line, Col: col}
			}
			seen.Set(enc, 0)
		} else {
			for _, prev := range nonHashable {
				if prev.Equal(key) {
					file, line, col := posFor(keyExpr)
					return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("duplicate key %s in map literal", key.Display()), File: file, Line: line, Col: col}
				}
			}
			nonHashable = append(nonHashable, key)
		}
		// Copied before the value is evaluated, which may write the global the
		// key came from.
		key = key.Copy()
		env.depth.n++
		val, err := i.evalExpr(ex.Values[k], env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		if err := literalChild(&val, ex.Values[k], &h); err != nil {
			return runtime.Value{}, err
		}
		entries = append(entries, runtime.MapEntry{Key: key, Value: i.literalElementValue(env, ex.Values[k], val)})
	}
	if b := env.allocBudget(); b != nil {
		n := 2 * runtime.ValueCellBytes * int64(len(entries))
		for k, e := range entries {
			n += copyBytes(e.Key) + i.literalElemBytes(ex.Values[k], e.Value)
		}
		if err := b.ChargeAt(n, ex); err != nil {
			return runtime.Value{}, err
		}
	}
	out := runtime.GenericMapVal(entries)
	out.Nest = uint16(h + 1)
	// Index the literal up front: `def m init {...}` skips the binding-site
	// deep copy (rhsFreshLiteral), so this is where a literal map gets its
	// index. buildMapIndex declines (leaves nil) for duplicate or
	// non-hashable keys, so those keep linear-scanning.
	out.BuildMapIndex()
	return out, nil
}

// evalStructLit constructs a struct value from a literal. The
// literal's name must match a hoisted top-level `def struct`; every
// declared field of the struct must appear exactly once in the literal
// (no defaults at the literal level - users who want a zero-initialised
// struct write `def p as Point;` without `init`); each value's runtime
// type is checked against the declared field type. Fields are emitted
// in *declaration* order regardless of the literal's source order so
// the resulting Value is canonical.
func (i *Interpreter) evalStructLit(ex *parser.StructLit, env *Environment) (runtime.Value, error) {
	// Enum construction reuses the StructLit node: a local `Enum.Variant{...}`
	// (NS names an enum type) or the cross-module `alias.Enum.Variant{...}`
	// (Enum segment set). Everything else is an ordinary struct literal.
	//
	// The two-segment form is ambiguous when a local enum shares its name with
	// an imported module's alias or a library namespace: `m.Opt{ a: 7 }` is a
	// module struct literal, not variant `Opt` of a local `def enum m`. The
	// namespace wins - it is the older, cross-file meaning - so an enum named
	// after an alias shadows nothing.
	if ex.Enum != "" || (ex.NS != "" && i.enums[ex.NS] != nil && !i.isNamespaceOrAlias(ex.NS)) {
		return i.evalEnumLit(ex, env)
	}
	// namespaced literals (`os.Result{ ... }`) resolve via the
	// alias prefix then the NSStructs table; bare literals use the
	// user-defined struct table as before.
	var def *parser.StructDef
	var resolvedNS string
	var resolvedModPath string
	bundled := false // a struct of a module in the system module dir
	if mod, ok := i.moduleAliases[ex.NS]; ok {
		// `alias.Struct{...}` - construct an importer-visible module struct.
		d, exists := mod.interp.structs[ex.Name]
		if !exists {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("module %q has no struct %q", ex.NS, ex.Name), File: file, Line: line, Col: col}
		}
		if !mod.exports[ex.Name] {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: struct %q is not exported from module %q", ex.NS, ex.Name, ex.Name, ex.NS), File: file, Line: line, Col: col}
		}
		def = d
		resolvedNS = mod.ns
		resolvedModPath = mod.path
		bundled = mod.bundled
	} else if ex.NS != "" {
		canonical, err := i.resolveNamespacePrefix(ex.NS)
		if err != nil {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		d, ok := i.NSStructs[nsKey{NS: canonical, Name: ex.Name}]
		if !ok {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct %s.%s", ex.NS, ex.Name), File: file, Line: line, Col: col}
		}
		def = d
		resolvedNS = canonical
	} else {
		d, ok := i.structs[ex.Name]
		if !ok {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown struct %q", ex.Name), File: file, Line: line, Col: col}
		}
		def = d
		// Inside a module the value carries the module's identity, the one its
		// importers name it by (empty in the entry program; Error stays bare).
		if ex.Name != runtime.ErrorStructName {
			resolvedNS, resolvedModPath = i.ownTypeIdentity()
		}
	}
	// Pair the literal's fields with the declared ones. Reject unknown fields
	// up-front so the user gets one clear error instead of "missing field X"
	// followed by "stray field Y".
	var buf [16]int
	idx, unknown := matchLitFields(ex.Fields, def.Fields, buf[:])
	if unknown != nil {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown field %q in struct %q", unknown.Name, ex.Name), File: unknown.File, Line: unknown.Line, Col: unknown.Col}
	}
	out := make([]runtime.StructField, 0, len(def.Fields))
	h := 0
	var zeroStruct runtime.Value // built on the first left-out field of a bundled-module struct
	for k, decl := range def.Fields {
		if idx[k] < 0 {
			if zero, optional := errorLocationZero(ex, decl.Name); optional {
				out = append(out, runtime.StructField{Name: decl.Name, Value: zero})
				continue
			}
			if dv, ok, err := i.typeOwner(resolvedModPath).fieldDefault(decl); ok {
				if err != nil {
					return runtime.Value{}, err
				}
				out = append(out, runtime.StructField{Name: decl.Name, Value: dv})
				continue
			}
			if resolvedNS != "" && resolvedModPath == "" {
				// A library struct literal may leave a field out: it takes the
				// field's zero value, as `def x as lib.T;` gives every field. The
				// library owns the type and may add fields in any release, which
				// would otherwise break every literal of it in user code.
				zero, err := i.zeroPayload([]parser.StructField{decl}, ex)
				if err != nil {
					return runtime.Value{}, err
				}
				out = append(out, zero[0])
				continue
			}
			if bundled {
				// The same exemption for a module that ships in the system
				// module dir. The zero is built as `def x as m.T;` builds it,
				// inside the module, so a field naming a sibling module type
				// carries the importer-visible identity.
				if zeroStruct.Kind != runtime.KindStruct {
					z, err := i.zeroStructFor(resolvedNS, ex.Name, resolvedModPath, ex)
					if err != nil {
						return runtime.Value{}, err
					}
					zeroStruct = z
				}
				for _, zf := range zeroStruct.Fields() {
					if zf.Name == decl.Name {
						out = append(out, zf)
						break
					}
				}
				continue
			}
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("missing field %q in struct %q literal (it has no default)", decl.Name, ex.Name), File: file, Line: line, Col: col}
		}
		lit := &ex.Fields[idx[k]]
		env.depth.n++
		v, err := i.evalExpr(lit.Expr, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		declType := decl.Type
		v = nullToFunc(v, declType)
		if !v.MatchesDeclared(declType) {
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("field %q of struct %q expects %s, got %s", decl.Name, ex.Name, declType, runtime.TypeLabel(v)), File: lit.File, Line: lit.Line, Col: lit.Col}
		}
		if err := literalChild(&v, lit.Expr, &h); err != nil {
			return runtime.Value{}, err
		}
		out = append(out, runtime.StructField{Name: decl.Name, Value: stampDeclaredType(i.literalElementValue(env, lit.Expr, v), declType)})
	}
	if resolvedNS == "" {
		resolvedModPath = "" // a user struct: the bare name is its identity
	}
	// resolvedModPath: module identity (empty for a library struct).
	sv := runtime.StructValOf(runtime.LiteralIdentity(&ex.Ident, resolvedNS, resolvedModPath, ex.Name, ""), out)
	// Cache the height only when every field came from the literal; a field
	// left out took a zero value that literalChild did not measure.
	if len(ex.Fields) == len(def.Fields) {
		sv.Nest = uint16(h + 1)
	}
	if b := env.allocBudget(); b != nil {
		if err := b.ChargeAt(i.literalFieldsBytes(out, ex.Fields, idx), ex); err != nil {
			return runtime.Value{}, err
		}
	}
	return sv, nil
}

// lookupEnumDef resolves an enum definition by (ns, name, modPath). A local
// enum has empty ns/modPath; a module enum resolves through the canonical path
// (or the stem fallback) into the module's own interpreter.
func (i *Interpreter) lookupEnumDef(ns, name, modPath string) (*parser.EnumDef, bool) {
	if i.ownModPath(modPath) {
		// This module's own enum, under the identity it carries everywhere.
		def, ok := i.enums[name]
		return def, ok
	}
	if modPath != "" {
		if mod := i.moduleByPath(modPath); mod != nil {
			if def, ok := mod.interp.enums[name]; ok {
				return def, true
			}
		}
		return nil, false
	}
	if ns != "" {
		if mod := i.moduleByNS(ns); mod != nil {
			if def, ok := mod.interp.enums[name]; ok {
				return def, true
			}
		}
		return nil, false
	}
	// A bare name: the entry program's own enum. Inside a module its own enums
	// carry the module's identity (see lookupStructDef).
	if i.modulePath != "" {
		return nil, false
	}
	def, ok := i.enums[name]
	return def, ok
}

// isEnumType reports whether (ns, name, modPath) names an enum type.
func (i *Interpreter) isEnumType(ns, name, modPath string) bool {
	_, ok := i.lookupEnumDef(ns, name, modPath)
	return ok
}

// zeroEnumFor builds the zero value of an enum type: its first declared
// variant, with any payload fields zeroed. Another module's enum is built
// inside that module's own interpreter, mirroring zeroStructFor; the value
// carries the module's identity, which is the one the importer uses too.
func (i *Interpreter) zeroEnumFor(ns, name, modPath string, st parser.Node) (runtime.Value, error) {
	// A bare name in a module names one of its own enums (a type no resolve
	// pass stamped): it takes the module's identity, as a stamped one has.
	if ns == "" && modPath == "" && i.modulePath != "" {
		if _, own := i.enums[name]; own {
			ns, modPath = i.ownTypeIdentity()
		}
	}
	if (ns != "" || modPath != "") && !i.ownModPath(modPath) {
		mod := i.moduleByPath(modPath)
		if mod == nil && modPath == "" {
			mod = i.moduleByNS(ns)
		}
		if mod != nil {
			if _, ok := mod.interp.enums[name]; ok {
				return mod.interp.zeroEnumFor(mod.ns, name, mod.path, st)
			}
		}
	}
	def, ok := i.lookupEnumDef(ns, name, modPath)
	if !ok {
		file, line, col := posFor(st)
		if ns != "" {
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown enum %s.%s", ns, name), File: file, Line: line, Col: col}
		}
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown enum %q", name), File: file, Line: line, Col: col}
	}
	v0 := def.Variants[0]
	fields, err := i.zeroPayload(v0.Fields, st)
	if err != nil {
		return runtime.Value{}, err
	}
	return runtime.EnumVal(ns, modPath, name, v0.Name, fields), nil
}

// validatePendingEnumMatches completes the checks the resolver had to defer for
// a `match` whose subject type is declared in an imported module. The resolver
// rewrote the arms into variant patterns (so binders got their slots) but could
// not see the enum; now the module is loaded, so the variant names, duplicate
// coverage and exhaustiveness are checked exactly as a same-file match's are.
// Runs before the first statement executes, so a bad cross-module match fails
// the program at load rather than falling silently through at runtime.
func (i *Interpreter) validatePendingEnumMatches(prog *parser.Program) error {
	for _, st := range prog.PendingEnumMatches {
		if st == nil || st.EnumType == nil {
			continue
		}
		t := st.EnumType
		// Stamp the alias form (`sh.Shape`) to the module's (stem, path)
		// identity. Idempotent, and best-effort: an unresolvable type falls
		// through to the not-an-enum error below with its own position.
		_ = i.resolveDeclaredStructNS(t, st)
		ed, ok := i.lookupEnumDef(t.StructNS, t.StructName, t.ModPath)
		if !ok {
			file, line, col := posFor(st)
			return &runtime.RuntimeError{
				Msg:  fmt.Sprintf("`match` uses variant patterns, but its subject type %s is not an enum", t.String()),
				File: file, Line: line, Col: col,
			}
		}
		if err := checkEnumArms(st, ed, t.String()); err != nil {
			return err
		}
	}
	return nil
}

// checkEnumArms validates an already-rewritten pattern match against its enum:
// every arm names a real variant, no variant is covered twice, a binder only
// appears on a variant that has a payload, and the arm set is exhaustive unless
// an `else` is present. Mirrors the resolver's same-file checks, including their
// wording, so a cross-module match reports identically to a local one.
func checkEnumArms(st *parser.MatchStmt, ed *parser.EnumDef, typeName string) error {
	variantByName := make(map[string]*parser.EnumVariant, len(ed.Variants))
	for vi := range ed.Variants {
		variantByName[ed.Variants[vi].Name] = &ed.Variants[vi]
	}
	covered := make(map[string]bool, len(ed.Variants))
	for ai := range st.Arms {
		arm := &st.Arms[ai]
		file, line, col := posFor(arm)
		vdef, isVariant := variantByName[arm.Variant]
		if !isVariant {
			return &runtime.RuntimeError{Msg: fmt.Sprintf("%q is not a variant of enum %s", arm.Variant, typeName), File: file, Line: line, Col: col}
		}
		if covered[arm.Variant] {
			return &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s is covered more than once in this `match`", arm.Variant), File: file, Line: line, Col: col}
		}
		covered[arm.Variant] = true
		if arm.Bind != "" && len(vdef.Fields) == 0 {
			return &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s has no payload to bind (write `when %s`)", arm.Variant, arm.Variant), File: file, Line: line, Col: col}
		}
	}
	if st.Else != nil {
		return nil
	}
	var missing []string
	for vi := range ed.Variants {
		if !covered[ed.Variants[vi].Name] {
			missing = append(missing, ed.Variants[vi].Name)
		}
	}
	if len(missing) > 0 {
		file, line, col := posFor(st)
		return &runtime.RuntimeError{
			Msg:  fmt.Sprintf("`match` on enum %s is not exhaustive: missing %s (cover every variant or add an `else`)", typeName, strings.Join(missing, ", ")),
			File: file, Line: line, Col: col,
		}
	}
	return nil
}

// zeroPayload builds the zero values for a variant's (or struct's) declared
// field list, recursing into nested struct / enum field types.
func (i *Interpreter) zeroPayload(declFields []parser.StructField, st parser.Node) ([]runtime.StructField, error) {
	fields := make([]runtime.StructField, len(declFields))
	for k, decl := range declFields {
		if dv, ok, err := i.fieldDefault(decl); ok {
			if err != nil {
				return nil, err
			}
			fields[k] = runtime.StructField{Name: decl.Name, Value: dv}
			continue
		}
		var fv runtime.Value
		switch {
		case decl.Type.Kind == types.TypeStruct && i.isEnumType(decl.Type.StructNS, decl.Type.StructName, decl.Type.ModPath):
			sub, err := i.zeroEnumFor(decl.Type.StructNS, decl.Type.StructName, decl.Type.ModPath, st)
			if err != nil {
				return nil, err
			}
			fv = sub
		case decl.Type.Kind == types.TypeStruct:
			subNS := decl.Type.StructNS
			if subNS != "" {
				if canonical, err := i.resolveNamespacePrefix(subNS); err == nil {
					subNS = canonical
				}
			}
			sub, err := i.zeroStructFor(subNS, decl.Type.StructName, decl.Type.ModPath, st)
			if err != nil {
				return nil, err
			}
			fv = sub
		default:
			fv = stampDeclaredType(runtime.ZeroFor(decl.Type), decl.Type)
		}
		fields[k] = runtime.StructField{Name: decl.Name, Value: fv}
	}
	return fields, nil
}

// evalEnumLit constructs an enum value from a StructLit reused as an enum
// literal: local `Enum.Variant` / `Enum.Variant{...}` (NS = enum type) or
// cross-module `alias.Enum.Variant[...]` (Enum segment set, NS = module alias).
func (i *Interpreter) evalEnumLit(ex *parser.StructLit, env *Environment) (runtime.Value, error) {
	var def *parser.EnumDef
	var resolvedNS, resolvedModPath string
	if ex.Enum != "" {
		mod, ok := i.moduleAliases[ex.NS]
		if !ok {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown module alias %q in enum construction %s.%s.%s", ex.NS, ex.NS, ex.Enum, ex.Name), File: file, Line: line, Col: col}
		}
		d, exists := mod.interp.enums[ex.Enum]
		if !exists {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("module %q has no enum %q", ex.NS, ex.Enum), File: file, Line: line, Col: col}
		}
		if !mod.exports[ex.Enum] {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("%s.%s: enum %q is not exported from module %q", ex.NS, ex.Enum, ex.Enum, ex.NS), File: file, Line: line, Col: col}
		}
		def = d
		resolvedNS = mod.ns
		resolvedModPath = mod.path
	} else {
		def = i.enums[ex.NS]
		resolvedNS, resolvedModPath = i.ownTypeIdentity()
	}
	var vdef *parser.EnumVariant
	for k := range def.Variants {
		if def.Variants[k].Name == ex.Name {
			vdef = &def.Variants[k]
			break
		}
	}
	if vdef == nil {
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("enum %s has no variant %q", def.Name, ex.Name), File: file, Line: line, Col: col}
	}
	if ex.Bare {
		if len(vdef.Fields) > 0 {
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s carries a payload; construct it as %s.%s{ ... }", def.Name, ex.Name, def.Name, ex.Name), File: file, Line: line, Col: col}
		}
		return runtime.EnumValOf(runtime.LiteralIdentity(&ex.Ident, resolvedNS, resolvedModPath, def.Name, ex.Name), nil), nil
	}
	// The mirror of the check above: a payload-less variant is written bare, so
	// `Shape.Empty{}` is a mistake worth naming rather than silently accepting.
	if len(vdef.Fields) == 0 {
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s has no payload; write it as %s.%s, without braces", def.Name, ex.Name, def.Name, ex.Name), File: file, Line: line, Col: col}
	}
	var buf [16]int
	idx, unknown := matchLitFields(ex.Fields, vdef.Fields, buf[:])
	if unknown != nil {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown field %q in variant %s.%s", unknown.Name, def.Name, ex.Name), File: unknown.File, Line: unknown.Line, Col: unknown.Col}
	}
	out := make([]runtime.StructField, 0, len(vdef.Fields))
	h := 0
	for k, decl := range vdef.Fields {
		if idx[k] < 0 {
			if dv, ok, err := i.typeOwner(resolvedModPath).fieldDefault(decl); ok {
				if err != nil {
					return runtime.Value{}, err
				}
				out = append(out, runtime.StructField{Name: decl.Name, Value: dv})
				continue
			}
			file, line, col := posFor(ex)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("missing field %q in variant %s.%s literal (it has no default)", decl.Name, def.Name, ex.Name), File: file, Line: line, Col: col}
		}
		lit := &ex.Fields[idx[k]]
		env.depth.n++
		v, err := i.evalExpr(lit.Expr, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		declType := decl.Type
		v = nullToFunc(v, declType)
		if !v.MatchesDeclared(declType) {
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("field %q of variant %s.%s expects %s, got %s", decl.Name, def.Name, ex.Name, declType, runtime.TypeLabel(v)), File: lit.File, Line: lit.Line, Col: lit.Col}
		}
		if err := literalChild(&v, lit.Expr, &h); err != nil {
			return runtime.Value{}, err
		}
		out = append(out, runtime.StructField{Name: decl.Name, Value: stampDeclaredType(i.literalElementValue(env, lit.Expr, v), declType)})
	}
	ev := runtime.EnumValOf(runtime.LiteralIdentity(&ex.Ident, resolvedNS, resolvedModPath, def.Name, ex.Name), out)
	ev.Nest = uint16(h + 1)
	if b := env.allocBudget(); b != nil {
		if err := b.ChargeAt(i.literalFieldsBytes(out, ex.Fields, idx), ex); err != nil {
			return runtime.Value{}, err
		}
	}
	return ev, nil
}

// capsVariant resolves an `Enum.Variant` or `alias.Enum.Variant` that the parser
// shaped as field access on a constant, which happens whenever the enum's type
// name is spelled in capitals (`RGB.Red`, `m.RGB.Red`): the constant-name rule
// sends `RGB` down the `ORIGIN.x` deep-const field-access path. It returns the
// enum and its identity, nil when ex.Target names no enum. The caller has made
// sure that no constant of that name exists: a real binding always wins.
func (i *Interpreter) capsVariant(ex *parser.FieldAccessExpr) (ed *parser.EnumDef, ns, modPath string) {
	switch ref := ex.Target.(type) {
	case *parser.ConstRefExpr:
		return i.enums[ref.Name], i.moduleNS, i.modulePath
	case *parser.QualifiedConstRefExpr:
		if m := i.moduleAliases[ref.Prefix]; m != nil && m.exports[ref.Name] {
			return m.interp.enums[ref.Name], m.ns, m.path
		}
	}
	return nil, "", ""
}

// enumVariantFromFieldAccess evaluates a capsVariant. handled is false when the
// target is a real binding or is not an enum, leaving ordinary field access to
// run.
func (i *Interpreter) enumVariantFromFieldAccess(ex *parser.FieldAccessExpr, env *Environment) (runtime.Value, bool, error) {
	switch ref := ex.Target.(type) {
	case *parser.ConstRefExpr:
		if _, err := env.GetBinding(ref.Name); err == nil {
			return runtime.Value{}, false, nil
		}
	case *parser.QualifiedConstRefExpr:
		if ref.Const != nil { // a constant, stamped at load
			return runtime.Value{}, false, nil
		}
	}
	ed, ns, modPath := i.capsVariant(ex)
	if ed == nil {
		return runtime.Value{}, false, nil
	}
	for vi := range ed.Variants {
		if ed.Variants[vi].Name != ex.Field {
			continue
		}
		if len(ed.Variants[vi].Fields) > 0 {
			file, line, col := posFor(ex)
			return runtime.Value{}, true, &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s carries a payload; construct it as %s.%s{ ... }", ed.Name, ex.Field, ed.Name, ex.Field), File: file, Line: line, Col: col}
		}
		return runtime.EnumVal(ns, modPath, ed.Name, ex.Field, nil), true, nil
	}
	file, line, col := posFor(ex)
	return runtime.Value{}, true, &runtime.RuntimeError{Msg: fmt.Sprintf("enum %s has no variant %q", ed.Name, ex.Field), File: file, Line: line, Col: col}
}

// evalFieldAccess reads a struct field. Errors on a non-struct target
// (with a positioned message naming the field that was requested) and
// on an unknown field name (which can happen if the user mistypes a
// field in a getter chain - the struct value carries the field list
// so we can spot it here).
func (i *Interpreter) evalFieldAccess(ex *parser.FieldAccessExpr, env *Environment) (runtime.Value, error) {
	// `Prefix.name` with a constant-shaped Prefix and a non-constant-shaped name
	// parses as field access on a (deep-const) struct - the `ORIGIN.x` form. An
	// enum named in capitals lands in exactly that shape, so try the variant
	// reading before evaluating the target: without this the target lookup fails
	// with a baffling "undefined name RGB" even though `def c as RGB;` and
	// `match ($c)` both resolve the type fine.
	switch ex.Target.(type) {
	case *parser.ConstRefExpr, *parser.QualifiedConstRefExpr:
		if v, handled, verr := i.enumVariantFromFieldAccess(ex, env); handled {
			return v, verr
		}
	}
	env.depth.n++
	parent, err := i.evalExpr(ex.Target, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if parent.Kind == runtime.KindObject {
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("`.%s`: a %s.%s is opaque - use the %s.* accessors (e.g. %s.get) to reach inside", ex.Field, parent.StructNS(), parent.StructName(), parent.StructNS(), parent.StructNS()), File: file, Line: line, Col: col}
	}
	if parent.Kind != runtime.KindStruct {
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("field access `.%s` requires a struct, got %s", ex.Field, parent.Kind), File: file, Line: line, Col: col}
	}
	if k := fieldIndex(parent.Fields(), ex.Field, &ex.Slot); k >= 0 {
		return parent.Fields()[k].Value, nil
	}
	file, line, col := posFor(ex)
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("struct %q has no field %q", parent.StructName(), ex.Field), File: file, Line: line, Col: col}
}

// fieldIndex returns the index of the field called name, or -1. hint, when
// not nil, is a node's remembered index (FieldAccessExpr.Slot): tried first,
// and updated after a scan, so repeated access through one node costs one
// name compare whatever the field's position.
func fieldIndex(fields []runtime.StructField, name string, hint *int32) int {
	if hint != nil {
		if h := int(atomic.LoadInt32(hint)); h < len(fields) && fields[h].Name == name {
			return h
		}
	}
	for k := range fields {
		if fields[k].Name == name {
			if hint != nil {
				atomic.StoreInt32(hint, int32(k))
			}
			return k
		}
	}
	return -1
}

// fieldDeclIndex is fieldIndex over a struct definition's fields.
func fieldDeclIndex(fields []parser.StructField, name string, hint *int32) int {
	if hint != nil {
		if h := int(atomic.LoadInt32(hint)); h < len(fields) && fields[h].Name == name {
			return h
		}
	}
	for k := range fields {
		if fields[k].Name == name {
			if hint != nil {
				atomic.StoreInt32(hint, int32(k))
			}
			return k
		}
	}
	return -1
}

// evalIndex implements read access for `$xs[i]`, `$m["k"]`, or arbitrary
// nesting. Reads of out-of-bounds list indices and missing map keys are
// positioned runtime errors (no null fallback - that's the decision
// from milestones.md). Bytes read as int in [0, 255].
func (i *Interpreter) evalIndex(ex *parser.IndexExpr, env *Environment) (runtime.Value, error) {
	env.depth.n++
	parent, err := i.evalExpr(ex.Target, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if ex.SnapTarget {
		parent = parent.Copy() // the index may change the global it read (argsnap.go)
	}
	env.depth.n++
	idx, err := i.evalExpr(ex.Index, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if parent.Kind == runtime.KindObject {
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("a %s.%s is opaque - cannot index with `[ ]`; use %s.get with a JSON pointer", parent.StructNS(), parent.StructName(), parent.StructNS()), File: file, Line: line, Col: col}
	}
	if parent.Kind == runtime.KindBytes {
		return readByteAt(parent, idx, ex)
	}
	slot, err := indexInto(&parent, idx, ex)
	if err != nil {
		return runtime.Value{}, err
	}
	return *slot, nil
}

// readByteAt returns parent.Bytes[idx] as IntVal, with the same
// out-of-bounds rules the list path uses.
func readByteAt(parent runtime.Value, idx runtime.Value, node parser.Node) (runtime.Value, error) {
	if idx.Kind != runtime.KindInt {
		file, line, col := posFor(node)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("bytes index must be int, got %s", idx.Kind), File: file, Line: line, Col: col}
	}
	// int64 compare before narrowing (32-bit safety; see indexInto).
	if idx.Int() < 0 || idx.Int() >= int64(len(parent.Bytes())) {
		file, line, col := posFor(node)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("bytes index %d out of bounds (len %d)", idx.Int(), len(parent.Bytes())), File: file, Line: line, Col: col}
	}
	n := int(idx.Int())
	return runtime.IntVal(int64(parent.Bytes()[n])), nil
}

// evalRange materialises a half-open range Lo..Hi into a fresh `list of int`.
// A range used as a `for`-each source iterates lazily (execForEachRange) and
// never reaches here.
func (i *Interpreter) evalRange(ex *parser.RangeExpr, env *Environment) (runtime.Value, error) {
	lo, hi, err := i.rangeBounds(ex.Lo, ex.Hi, env, ex)
	if err != nil {
		return runtime.Value{}, err
	}
	// A range materialises every element at once. Guard the count so a bad or
	// huge bound raises a positioned, catchable error instead of Go's
	// uncatchable "makeslice: cap out of range" panic (or a multi-GB
	// allocation) - the same reason the call-depth cap exists. rangeBounds
	// guarantees lo <= hi, so a negative `count` means the int64 subtraction
	// itself overflowed (e.g. -9e18..9e18), which is likewise far over the cap.
	// The lazy for-each form (execForEachRange) has no such limit.
	count := hi - lo
	if count < 0 || count > int64(limits.MaxRangeElements) {
		file, line, col := posFor(ex)
		size := "the range"
		if count >= 0 {
			size = fmt.Sprintf("%d elements", count)
		}
		return runtime.Value{}, &runtime.RuntimeError{Kind: "limit", Msg: fmt.Sprintf("range too large to materialise into a list (%s exceeds the limit of %d); iterate lazily with `for (def i in lo..hi)` instead", size, limits.MaxRangeElements), File: file, Line: line, Col: col}
	}
	if b := env.allocBudget(); b != nil {
		if err := b.ChargeAt(runtime.ValueCellBytes*count, ex); err != nil {
			return runtime.Value{}, err
		}
	}
	out := make([]runtime.Value, 0, int(count))
	for n := lo; n < hi; n++ {
		out = append(out, runtime.IntVal(n))
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeInt), out), nil
}

// rangeBounds evaluates a range's endpoints (both required) and checks they are
// int with lo <= hi.
func (i *Interpreter) rangeBounds(loE, hiE parser.Expr, env *Environment, node parser.Node) (int64, int64, error) {
	env.depth.n++
	lv, err := i.evalExpr(loE, env)
	env.depth.n--
	if err != nil {
		return 0, 0, err
	}
	env.depth.n++
	hv, err := i.evalExpr(hiE, env)
	env.depth.n--
	if err != nil {
		return 0, 0, err
	}
	if lv.Kind != runtime.KindInt || hv.Kind != runtime.KindInt {
		file, line, col := posFor(node)
		return 0, 0, &runtime.RuntimeError{Msg: fmt.Sprintf("range bounds must be int, got %s..%s", lv.Kind, hv.Kind), File: file, Line: line, Col: col}
	}
	if lv.Int() > hv.Int() {
		file, line, col := posFor(node)
		return 0, 0, &runtime.RuntimeError{Msg: fmt.Sprintf("range lower bound %d exceeds upper bound %d", lv.Int(), hv.Int()), File: file, Line: line, Col: col}
	}
	return lv.Int(), hv.Int(), nil
}

// execForEachRange iterates `for (def i in lo..hi)` over [lo, hi) without
// materialising a list.
func (i *Interpreter) execForEachRange(st *parser.ForEachStmt, rng *parser.RangeExpr, env *Environment) (blockResult, error) {
	lo, hi, err := i.rangeBounds(rng.Lo, rng.Hi, env, rng)
	if err != nil {
		return blockResult{}, err
	}
	iterType := types.PrimitiveType(types.TypeInt)
	for n := lo; n < hi; n++ {
		if err := i.loopCheckpoint(env, st); err != nil {
			return blockResult{}, err
		}
		iterEnv := borrowBlockEnv(env, st.Body.NumSlots)
		if err := iterEnv.DefineAt(st.IterSlot, st.VarName, runtime.IntVal(n), iterType, false); err != nil {
			releaseBlockEnv(iterEnv)
			file, line, col := posFor(st)
			return blockResult{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		iterEnv.depth.n++
		res, rerr := i.execStmts(st.Body.Stmts, iterEnv)
		iterEnv.depth.n--
		if len(iterEnv.deferred) > 0 {
			res, rerr = i.finishFrame(iterEnv, res, rerr)
		}
		releaseBlockEnv(iterEnv)
		if rerr != nil {
			return blockResult{}, rerr
		}
		if res.hasReturn {
			return res, nil
		}
		if res.hasBreak {
			return blockResult{}, nil
		}
	}
	return blockResult{}, nil
}

// evalSlice returns a fresh half-open sub-collection Target[Lo..Hi] for a list,
// bytes, or string (rune-indexed). Open ends default to 0 / len. The result is
// a value-semantic copy, never a view.
func (i *Interpreter) evalSlice(ex *parser.SliceExpr, env *Environment) (runtime.Value, error) {
	env.depth.n++
	coll, err := i.evalExpr(ex.Target, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if ex.SnapTarget {
		coll = coll.Copy() // the bounds may change the global it read (argsnap.go)
	}
	var n int
	switch coll.Kind {
	case runtime.KindList:
		n = len(coll.List())
	case runtime.KindBytes:
		n = len(coll.Bytes())
	case runtime.KindString:
		n = coll.RuneLen()
	default:
		file, line, col := posFor(ex)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("cannot slice a %s; `[a..b]` works on a list, bytes, or string", coll.Kind), File: file, Line: line, Col: col}
	}
	lo, hi, err := i.sliceBounds(ex.Lo, ex.Hi, n, env, ex)
	if err != nil {
		return runtime.Value{}, err
	}
	switch coll.Kind {
	case runtime.KindList:
		out := coll // copy the header (preserves ElemTyp); rebuild the element slice
		out.Nest = 0
		out.SetList(make([]runtime.Value, hi-lo))
		for j := lo; j < hi; j++ {
			out.List()[j-lo] = coll.List()[j].Copy()
		}
		// The slice is a fresh copy of the elements; a store of it copies nothing
		// more (rhsFreshLiteral), so the copy is reported here, once per slice.
		i.recordCopy(out, ex)
		if b := env.allocBudget(); b != nil {
			if err := b.ChargeAt(copyBytes(out), ex); err != nil {
				return runtime.Value{}, err
			}
		}
		return out, nil
	case runtime.KindBytes:
		b := make([]byte, hi-lo)
		copy(b, coll.Bytes()[lo:hi])
		out := runtime.BytesVal(b)
		i.recordCopy(out, ex)
		if bud := env.allocBudget(); bud != nil {
			if err := bud.ChargeAt(int64(len(b)), ex); err != nil {
				return runtime.Value{}, err
			}
		}
		return out, nil
	default: // KindString
		s := coll.Str()
		if len(s) == n {
			// Pure ASCII (byte length equals rune count): rune offsets are byte
			// offsets, so slice the backing directly. The substring shares backing,
			// so this allocates nothing - unlike `[]rune(s)`, which allocated a
			// 4-byte-per-rune copy of the whole string on every slice (a per-char
			// loop was quadratic in allocation).
			return runtime.StringValRunes(s[lo:hi], hi-lo), nil
		}
		// Non-ASCII: find the byte offsets of rune lo and rune hi by decoding,
		// rather than materialising the whole string as []rune. The walk
		// resumes from the string's rune cursor (runecursor.go), so slicing
		// forward through a string is O(n) overall.
		blo, bhi := runtime.RuneSpan(s, lo, hi)
		return runtime.StringValRunes(s[blo:bhi], hi-lo), nil
	}
}

// sliceBounds resolves slice endpoints against a collection of length n: open
// ends default to 0 / n, both endpoints must be int, and 0 <= lo <= hi <= n
// (strict, like an index read).
func (i *Interpreter) sliceBounds(loE, hiE parser.Expr, n int, env *Environment, node parser.Node) (int, int, error) {
	// Bounds-check in int64 BEFORE the int() cast: on a 32-bit target
	// (jennifer-tiny on embedded) a value like 1<<32 would otherwise truncate
	// to a small in-range int and silently return the wrong slice instead of
	// the out-of-bounds error (the same trap the hkdf length guard closes).
	lo, hi := int64(0), int64(n)
	if loE != nil {
		env.depth.n++
		lv, err := i.evalExpr(loE, env)
		env.depth.n--
		if err != nil {
			return 0, 0, err
		}
		if lv.Kind != runtime.KindInt {
			file, line, col := posFor(node)
			return 0, 0, &runtime.RuntimeError{Msg: fmt.Sprintf("slice lower bound must be int, got %s", lv.Kind), File: file, Line: line, Col: col}
		}
		lo = lv.Int()
	}
	if hiE != nil {
		env.depth.n++
		hv, err := i.evalExpr(hiE, env)
		env.depth.n--
		if err != nil {
			return 0, 0, err
		}
		if hv.Kind != runtime.KindInt {
			file, line, col := posFor(node)
			return 0, 0, &runtime.RuntimeError{Msg: fmt.Sprintf("slice upper bound must be int, got %s", hv.Kind), File: file, Line: line, Col: col}
		}
		hi = hv.Int()
	}
	if lo < 0 || hi > int64(n) || lo > hi {
		file, line, col := posFor(node)
		return 0, 0, &runtime.RuntimeError{Msg: fmt.Sprintf("slice range [%d, %d) out of bounds for length %d", lo, hi, n), File: file, Line: line, Col: col}
	}
	return int(lo), int(hi), nil
}

// Every evaluation of a sub-expression counts the descent into the shared
// call-depth counter (`env.depth.n++` around it): the operands in evalBinary /
// evalLogical / evalUnary, call arguments and callees, literal elements and
// field values, index / slice / field-access targets and bounds, `len` operands
// and interpolation slots. So do the statement bodies that run without
// execBlock (for-each, match arms, try and catch). Each of these adds Go frames
// per nesting level, so charging them keeps the guard aware of a recursive call
// wrapped in many of them (e.g. `return id(id(... f(n-1) ...))` or nested
// `try` blocks), which would otherwise overflow the Go stack at a recursion
// depth far below the call cap. Increment-only, like execBlock. The bump is
// written inline at each site, not through a helper: a helper is not inlined,
// and a call plus a copy of the large Value result on every operand cost tight
// numeric loops about a fifth of their speed.

func (i *Interpreter) evalBinary(b *parser.BinaryExpr, env *Environment) (runtime.Value, error) {
	// constant-fold shortcut. Set by the resolver when both
	// operands were compile-time literals (or nested folded chains).
	// The folded value is itself a literal so evalExpr returns
	// immediately.
	if b.Folded != nil {
		return i.evalExpr(b.Folded, env)
	}
	// Logical and/or evaluate the left operand first and short-circuit before
	// touching the right - important when the right has side effects (calls).
	// Int and bool operands read in place, with no Value copies (intfast.go).
	if b.Op.IsLogical() {
		if r, ok := fastCondition(b, env); ok {
			return runtime.BoolVal(r), nil
		}
		return i.evalLogical(b, env)
	}
	if b.Op.IsComparison() {
		if r, ok := fastCondition(b, env); ok {
			return runtime.BoolVal(r), nil
		}
	} else if n, ok := intOperand(b, env); ok {
		return runtime.IntVal(n), nil
	}
	env.depth.n++
	lv, err := i.evalExpr(b.Left, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if b.SnapLeft {
		lv = lv.Copy() // Right may change the global Left read (argsnap.go)
	}
	env.depth.n++
	rv, err := i.evalExpr(b.Right, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	// The position fields directly, not posFor: every operation reaches here,
	// and posFor's interface call is costly on TinyGo.
	file, line, col := b.File, b.Line, b.Col
	if b.Op.IsComparison() {
		return i.evalComparison(b.Op, lv, rv, file, line, col)
	}
	if isBitOp(b.Op) {
		return i.evalBitOp(b.Op, lv, rv, file, line, col)
	}
	if lv.Kind == runtime.KindString && rv.Kind == runtime.KindString && b.Op == parser.OpAdd {
		return evalConcat(b, lv, rv, env)
	}
	return i.evalArithmetic(b.Op, lv, rv, file, line, col)
}

// evalConcat is `+` on two strings.
func evalConcat(b *parser.BinaryExpr, lv, rv runtime.Value, env *Environment) (runtime.Value, error) {
	// The cap a library-built string has (strings.replicate / join): a
	// doubling loop ends in a catchable "limit", not Go's out-of-memory fatal.
	r := len(rv.Str())
	n := len(lv.Str()) + r
	if n > limits.MaxStringBytes {
		return runtime.Value{}, &runtime.RuntimeError{Kind: "limit", Msg: fmt.Sprintf("string concatenation of %d bytes exceeds the %d-byte limit", n, limits.MaxStringBytes), File: b.File, Line: b.Line, Col: b.Col}
	}
	if err := chargeConcat(env, b, b.Accum, lv, r); err != nil {
		return runtime.Value{}, err
	}
	if b.Accum {
		return runtime.AppendStr(lv, rv), nil
	}
	return runtime.ConcatStr(lv, rv), nil
}

// chargeConcat counts what adding r bytes to the string lv allocates against
// the task's allocation budget: the whole result, or only what is new when the
// result may grow lv's buffer (accum).
func chargeConcat(env *Environment, at runtime.Positioned, accum bool, lv runtime.Value, r int) error {
	bud := env.allocBudget()
	if bud == nil {
		return nil
	}
	if accum {
		return bud.ChargeAt(runtime.AppendStrBytes(lv, r), at)
	}
	return bud.ChargeAt(int64(len(lv.Str())+r), at)
}

// isBitOp returns true for the bitwise operators. Kept separate
// from BinaryOp.IsLogical / IsComparison so each category retains its
// own quick-check.
func isBitOp(op parser.BinaryOp) bool {
	switch op {
	case parser.OpBitOr, parser.OpBitXor, parser.OpBitAnd, parser.OpShl, parser.OpShr:
		return true
	}
	return false
}

// evalBitOp evaluates a bitwise operator. Both operands must be `int`;
// `float` is rejected because bit-twiddling a floating-point bit
// pattern is almost always a typo - the user can `convert.toInt` if
// they really mean it. Shift count rules:
//   - Negative count is a runtime error (no implicit reverse-direction).
//   - Count >= 64 is allowed; Go's >> / << produce the "shifted off the
//     end" result (0 for `<<` and for arithmetic `>>` of a non-negative
//     value, -1 for arithmetic `>>` of a negative value). Predictable
//     and matches what hardware does.
func (i *Interpreter) evalBitOp(op parser.BinaryOp, lv, rv runtime.Value, file string, line, col int) (runtime.Value, error) {
	if lv.Kind != runtime.KindInt || rv.Kind != runtime.KindInt {
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("operator %s requires int operands, got %s and %s", op, lv.Kind, rv.Kind),
			File: file, Line: line, Col: col,
		}
	}
	a, b := lv.Int(), rv.Int()
	switch op {
	case parser.OpBitAnd:
		return runtime.IntVal(a & b), nil
	case parser.OpBitOr:
		return runtime.IntVal(a | b), nil
	case parser.OpBitXor:
		return runtime.IntVal(a ^ b), nil
	case parser.OpShl, parser.OpShr:
		if b < 0 {
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  fmt.Sprintf("shift count must be non-negative, got %d", b),
				File: file, Line: line, Col: col,
			}
		}
		// Cap the visible shift at 64: Go's runtime panics for >= 64
		// with `>>` of an int when count is uint, but produces a
		// predictable result if we mask it ourselves.
		if b >= 64 {
			if op == parser.OpShl {
				return runtime.IntVal(0), nil
			}
			// Arithmetic right shift of >= 64 saturates to 0 or -1.
			if a < 0 {
				return runtime.IntVal(-1), nil
			}
			return runtime.IntVal(0), nil
		}
		if op == parser.OpShl {
			return runtime.IntVal(a << uint(b)), nil
		}
		return runtime.IntVal(a >> uint(b)), nil
	}
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown bitwise operator %s", op), File: file, Line: line, Col: col}
}

// evalLogical implements short-circuit `and`/`or`. Both operands must be bool;
// the right operand is only evaluated when the left doesn't already decide.
func (i *Interpreter) evalLogical(b *parser.BinaryExpr, env *Environment) (runtime.Value, error) {
	// An int-comparison operand is answered in place (intfast.go).
	var lv runtime.Value
	if r, ok := fastCondition(b.Left, env); ok {
		lv = runtime.BoolVal(r)
	} else {
		var err error
		env.depth.n++
		lv, err = i.evalExpr(b.Left, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
	}
	if lv.Kind != runtime.KindBool {
		file, line, col := posFor(b.Left)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("left operand of `%s` must be bool, got %s", b.Op, lv.Kind),
			File: file, Line: line, Col: col,
		}
	}
	// Short-circuit
	if b.Op == parser.OpAnd && !lv.Bool() {
		return runtime.BoolVal(false), nil
	}
	if b.Op == parser.OpOr && lv.Bool() {
		return runtime.BoolVal(true), nil
	}
	if r, ok := fastCondition(b.Right, env); ok {
		return runtime.BoolVal(r), nil
	}
	env.depth.n++
	rv, err := i.evalExpr(b.Right, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if rv.Kind != runtime.KindBool {
		file, line, col := posFor(b.Right)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("right operand of `%s` must be bool, got %s", b.Op, rv.Kind),
			File: file, Line: line, Col: col,
		}
	}
	return runtime.BoolVal(rv.Bool()), nil
}

func (i *Interpreter) evalUnary(u *parser.UnaryExpr, env *Environment) (runtime.Value, error) {
	// constant-fold shortcut. Set by the resolver when the
	// operand was a compile-time literal; the folded value is itself
	// a literal so evalExpr returns immediately.
	if u.Folded != nil {
		return i.evalExpr(u.Folded, env)
	}
	env.depth.n++
	v, err := i.evalExpr(u.Operand, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	file, line, col := u.File, u.Line, u.Col // not posFor: see evalBinary
	switch u.Op {
	case parser.OpNeg:
		switch v.Kind {
		case runtime.KindInt:
			// MinInt64 has no positive image; negating it wraps back to
			// itself. Every other int op errors on overflow, so this must too.
			if v.Int() == math.MinInt64 {
				return runtime.Value{}, &runtime.RuntimeError{
					Msg:  fmt.Sprintf("integer overflow: -(%d)", v.Int()),
					File: file, Line: line, Col: col,
				}
			}
			return runtime.IntVal(-v.Int()), nil
		case runtime.KindFloat:
			return runtime.FloatVal(-v.Float()), nil
		}
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("unary `-` requires int or float, got %s", v.Kind),
			File: file, Line: line, Col: col,
		}
	case parser.OpNot:
		if v.Kind != runtime.KindBool {
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  fmt.Sprintf("unary `not` requires bool, got %s", v.Kind),
				File: file, Line: line, Col: col,
			}
		}
		return runtime.BoolVal(!v.Bool()), nil
	case parser.OpBitNot:
		if v.Kind != runtime.KindInt {
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  fmt.Sprintf("unary `~` requires int, got %s", v.Kind),
				File: file, Line: line, Col: col,
			}
		}
		return runtime.IntVal(^v.Int()), nil
	}
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown unary operator %s", u.Op), File: file, Line: line, Col: col}
}

func (i *Interpreter) evalComparison(op parser.BinaryOp, lv, rv runtime.Value, file string, line, col int) (runtime.Value, error) {
	// `==` / `!=` work for any same-kind comparison (and across int/float); `!=`
	// is exactly the negation of `==`. Other comparisons require numeric operands.
	if op == parser.OpEq {
		return runtime.BoolVal(lv.Equal(rv)), nil
	}
	if op == parser.OpNeq {
		return runtime.BoolVal(!lv.Equal(rv)), nil
	}
	// pure-int fast path. Every numeric `for` loop
	// (`$i < N`, `$i <= max`) hits this per iteration and would
	// otherwise pay two `AsFloat` conversions per compare.
	if lv.Kind == runtime.KindInt && rv.Kind == runtime.KindInt {
		a, b := lv.Int(), rv.Int()
		switch op {
		case parser.OpLt:
			return runtime.BoolVal(a < b), nil
		case parser.OpGt:
			return runtime.BoolVal(a > b), nil
		case parser.OpLe:
			return runtime.BoolVal(a <= b), nil
		case parser.OpGe:
			return runtime.BoolVal(a >= b), nil
		}
	}
	// pure-float fast path. Symmetrical to the int case.
	if lv.Kind == runtime.KindFloat && rv.Kind == runtime.KindFloat {
		a, b := lv.Float(), rv.Float()
		switch op {
		case parser.OpLt:
			return runtime.BoolVal(a < b), nil
		case parser.OpGt:
			return runtime.BoolVal(a > b), nil
		case parser.OpLe:
			return runtime.BoolVal(a <= b), nil
		case parser.OpGe:
			return runtime.BoolVal(a >= b), nil
		}
	}
	// Mixed int/float: compare exactly. Converting the int to float64 would
	// lose precision above 2^53 (e.g. 9007199254740993 > 9007199254740992.0
	// must be true), so route through runtime.CompareIntFloat.
	// A NaN operand is unordered: every ordering comparison (< > <= >=) is false,
	// per IEEE - matching the pure-float fast path above. (== / != already returned
	// via Equal.) Without this, the NaN would route through runtime.CompareIntFloat and
	// compare as a truncated integer.
	if lv.Kind == runtime.KindInt && rv.Kind == runtime.KindFloat {
		if runtime.IsNaN(rv.Float()) {
			return runtime.BoolVal(false), nil
		}
		return i.orderResult(op, runtime.CompareIntFloat(lv.Int(), rv.Float()), file, line, col)
	}
	if lv.Kind == runtime.KindFloat && rv.Kind == runtime.KindInt {
		if runtime.IsNaN(lv.Float()) {
			return runtime.BoolVal(false), nil
		}
		return i.orderResult(op, -runtime.CompareIntFloat(rv.Int(), lv.Float()), file, line, col)
	}
	// String ordering: lexicographic by UTF-8 bytes (which is Unicode
	// code-point order for valid UTF-8), matching how == / != already accept
	// strings. A mixed string/number comparison stays a type error below.
	if lv.Kind == runtime.KindString && rv.Kind == runtime.KindString {
		switch op {
		case parser.OpLt:
			return runtime.BoolVal(lv.Str() < rv.Str()), nil
		case parser.OpGt:
			return runtime.BoolVal(lv.Str() > rv.Str()), nil
		case parser.OpLe:
			return runtime.BoolVal(lv.Str() <= rv.Str()), nil
		case parser.OpGe:
			return runtime.BoolVal(lv.Str() >= rv.Str()), nil
		}
	}
	if !lv.IsNumeric() || !rv.IsNumeric() {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("operator %s needs two numbers or two strings, got %s and %s", op, lv.Kind, rv.Kind), File: file, Line: line, Col: col}
	}
	// Any remaining numeric combination is same-kind (handled above) or would
	// have matched a fast path; fall back to float compare for completeness.
	a, _ := lv.AsFloat()
	b, _ := rv.AsFloat()
	return i.orderResult(op, floatSign(a, b), file, line, col)
}

// orderResult turns the sign of (lhs - rhs) into the boolean an ordering
// operator asks for.
func (i *Interpreter) orderResult(op parser.BinaryOp, sign int, file string, line, col int) (runtime.Value, error) {
	switch op {
	case parser.OpLt:
		return runtime.BoolVal(sign < 0), nil
	case parser.OpGt:
		return runtime.BoolVal(sign > 0), nil
	case parser.OpLe:
		return runtime.BoolVal(sign <= 0), nil
	case parser.OpGe:
		return runtime.BoolVal(sign >= 0), nil
	}
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown comparison %s", op), File: file, Line: line, Col: col}
}

func floatSign(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (i *Interpreter) evalArithmetic(op parser.BinaryOp, lv, rv runtime.Value, file string, line, col int) (runtime.Value, error) {
	// Pure-int fast path keeps int results exact for +, -, *, div, %.
	// `/` is NOT in the int fast path: per Python 3 semantics it always
	// returns float (see the mixed/float section below).
	if lv.Kind == runtime.KindInt && rv.Kind == runtime.KindInt {
		switch op {
		case parser.OpAdd:
			s, ovf := addOverflow(lv.Int(), rv.Int())
			if ovf {
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("integer overflow: %d + %d", lv.Int(), rv.Int()), File: file, Line: line, Col: col}
			}
			return runtime.IntVal(s), nil
		case parser.OpSub:
			d, ovf := subOverflow(lv.Int(), rv.Int())
			if ovf {
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("integer overflow: %d - %d", lv.Int(), rv.Int()), File: file, Line: line, Col: col}
			}
			return runtime.IntVal(d), nil
		case parser.OpMul:
			p, ovf := mulOverflow(lv.Int(), rv.Int())
			if ovf {
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("integer overflow: %d * %d", lv.Int(), rv.Int()), File: file, Line: line, Col: col}
			}
			return runtime.IntVal(p), nil
		case parser.OpFloorDiv:
			if rv.Int() == 0 {
				return runtime.Value{}, &runtime.RuntimeError{Msg: "integer division by zero", File: file, Line: line, Col: col}
			}
			// MinInt64 / -1 overflows (its magnitude has no positive image).
			if lv.Int() == minInt64 && rv.Int() == -1 {
				return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("integer overflow: %d // %d", lv.Int(), rv.Int()), File: file, Line: line, Col: col}
			}
			// Go's `/` on ints is truncate-toward-zero. Python-style `div`
			// (floor) only differs when signs differ; align with Python here.
			q := lv.Int() / rv.Int()
			if (lv.Int()%rv.Int() != 0) && ((lv.Int() < 0) != (rv.Int() < 0)) {
				q--
			}
			return runtime.IntVal(q), nil
		case parser.OpMod:
			if rv.Int() == 0 {
				return runtime.Value{}, &runtime.RuntimeError{Msg: "integer modulo by zero", File: file, Line: line, Col: col}
			}
			return runtime.IntVal(flooredMod(lv.Int(), rv.Int())), nil
		}
	}
	// Mixed or float operands: promote both to float (modulo is rejected for
	// floats; `div` returns a float that is the floor of the true quotient).
	a, aok := lv.AsFloat()
	b, bok := rv.AsFloat()
	if !aok || !bok {
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("operator %s requires numeric operands, got %s and %s", op, lv.Kind, rv.Kind), File: file, Line: line, Col: col}
	}
	var r float64
	switch op {
	case parser.OpAdd:
		r = a + b
	case parser.OpSub:
		r = a - b
	case parser.OpMul:
		r = a * b
	case parser.OpDiv:
		if b == 0 {
			return runtime.Value{}, &runtime.RuntimeError{Msg: "division by zero", File: file, Line: line, Col: col}
		}
		r = a / b
	case parser.OpFloorDiv:
		if b == 0 {
			return runtime.Value{}, &runtime.RuntimeError{Msg: "division by zero", File: file, Line: line, Col: col}
		}
		r = floorDiv(a, b)
	case parser.OpMod:
		return runtime.Value{}, &runtime.RuntimeError{Msg: "operator % requires int operands, got float", File: file, Line: line, Col: col}
	default:
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown binary operator %s", op), File: file, Line: line, Col: col}
	}
	// r - r is NaN exactly when r is +/-Inf or NaN.
	if r-r != 0 {
		return runtime.Value{}, floatOverflowError(a, b, op, file, line, col)
	}
	return runtime.FloatVal(r), nil
}

// floatOverflowError enforces the language's strict "undefined results error"
// stance for the operator layer: an IEEE overflow to +/-Inf or a NaN is a
// positioned, catchable error rather than a value that silently enters program
// state (the same discipline int overflow, the `1e400` literal, and the math /
// convert boundaries already apply). The constant folder mirrors this
// (fold.go), so a folded and an unfolded overflow behave identically. The
// check stays in evalArithmetic with one shared result path; only this cold
// error build is out of line, so the float fast path keeps a small frame.
func floatOverflowError(a, b float64, op parser.BinaryOp, file string, line, col int) error {
	return &runtime.RuntimeError{
		Msg:  fmt.Sprintf("float overflow: %v %s %v produced a non-finite result", a, op, b),
		File: file, Line: line, Col: col,
	}
}

// int64 bounds as untyped constants, so the integer overflow helpers use no
// function call (math.MinInt64 / MaxInt64 would do), keeping the int fast path
// branch-only.
const (
	minInt64 = -1 << 63
	maxInt64 = 1<<63 - 1
)

// addOverflow / subOverflow / mulOverflow return their result and whether it
// overflowed int64, so integer arithmetic can raise a positioned error instead
// of silently wrapping (the language's "undefined results error" stance).
func addOverflow(a, b int64) (int64, bool) {
	s := a + b
	// Same-sign operands whose sum flips sign overflowed.
	if (a > 0 && b > 0 && s < 0) || (a < 0 && b < 0 && s >= 0) {
		return 0, true
	}
	return s, false
}

func subOverflow(a, b int64) (int64, bool) {
	d := a - b
	if (a >= 0 && b < 0 && d < 0) || (a < 0 && b > 0 && d >= 0) {
		return 0, true
	}
	return d, false
}

func mulOverflow(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, false
	}
	// MinInt64 * -1 has no positive image; guard before the p/a probe (which
	// would itself divide MinInt64 by -1 and panic).
	if (a == minInt64 && b == -1) || (b == minInt64 && a == -1) {
		return 0, true
	}
	p := a * b
	if p/a != b {
		return 0, true
	}
	return p, false
}

// flooredMod is the remainder consistent with floored `//`, so the identity
// (a // b) * b + (a % b) == a holds for negative operands (Python semantics).
// Callers guarantee b != 0.
func flooredMod(a, b int64) int64 {
	r := a % b
	if r != 0 && ((r < 0) != (b < 0)) {
		r += b
	}
	return r
}

// floorDiv computes math.Floor(a/b) without importing math (TinyGo size).
// Equivalent to math.Floor(a / b) for finite, non-zero b.
func floorDiv(a, b float64) float64 {
	q := a / b
	// Round toward negative infinity. The intrinsic `math.Floor` is fine but
	// we avoid the import for TinyGo binary size. A magnitude at or beyond 2^63
	// (or NaN/Inf) has no fractional part and would overflow the int64
	// conversion below to platform-defined garbage; it already equals its own
	// floor, so return it directly.
	if q != q || q >= 9223372036854775808.0 || q <= -9223372036854775808.0 {
		return q
	}
	if q < 0 && q != float64(int64(q)) {
		return float64(int64(q) - 1)
	}
	return float64(int64(q))
}

// evalLen is the runtime side of the `len(EXPR)` language
// built-in. Polymorphic across the four kinds where "structural
// length" is well-defined; any other kind is a positioned runtime
// error. The invocation is a parser-level primary expression rather
// than a library function call.
func (i *Interpreter) evalLen(ex *parser.LenExpr, env *Environment) (runtime.Value, error) {
	env.depth.n++
	v, err := i.evalExpr(ex.Operand, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	switch v.Kind {
	case runtime.KindString:
		// Rune count (Unicode code points), not byte count. Uses the strRunes
		// cache so len() is O(1) on a string built via StringVal.
		return runtime.IntVal(int64(v.RuneLen())), nil
	case runtime.KindList:
		return runtime.IntVal(int64(len(v.List()))), nil
	case runtime.KindMap:
		return runtime.IntVal(int64(len(v.Map()))), nil
	case runtime.KindBytes:
		return runtime.IntVal(int64(len(v.Bytes()))), nil
	}
	file, line, col := posFor(ex)
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("len() expects a string, list, map or bytes, got %s", v.Kind), File: file, Line: line, Col: col}
}

// evalSpawn implements `spawn { ... }`. Phase 2 launches a
// goroutine that runs the body and signals completion via the
// TaskState's done channel; evalSpawn itself returns immediately with
// a wrapping Value whose Task field points at the same shared state.
// The spawn frame receives a deep-copy snapshot of every binding
// visible in the caller's scope chain (see snapshotForSpawn), so the
// goroutine never touches caller-owned data after spawn returns -
// value-semantics capture is what keeps the model data-race-free by
// construction.
//
// Three signals that don't fit the "task captures the body's result"
// model get special handling:
//
//   - `exit EXPR;` inside the spawn terminates the whole program. The
//     ExitSignal travels up through the goroutine boundary on the
//     panic / synchronous-return path (it's recorded as the task's
//     `Err`, and the registry scan at exit re-raises it so the CLI
//     observes the requested exit code). Spec: exit is not a task
//     error to be recovered via task.wait.
//   - `break` / `continue` inside the body with no enclosing loop
//     surface as the same misuse-of-loop-flow error a method body
//     would produce. They live on the task's Err field; the body
//     "completed" with an error.
//   - `throw` / runtime errors become the task's Err normally.
//
// The task's declared element type is left for the caller (Define /
// Assign) to enforce via MatchesDeclared; this function just records
// the body's return value when the goroutine finishes. Phase 3
// surfaces the result via task.wait.
func (i *Interpreter) evalSpawn(ex *parser.SpawnExpr, env *Environment) (runtime.Value, error) {
	var spawnEnv *Environment
	if i.prof != nil && i.profAllocs {
		start := time.Now()
		spawnEnv = i.snapshotForSpawn(env, ex.Captures)
		file, line, col := posFor(ex)
		i.prof.RecordSpawnCopy(file, line, col, time.Since(start))
	} else {
		spawnEnv = i.snapshotForSpawn(env, ex.Captures)
	}
	// The snapshot deep-copies what the body captures: charged to the
	// spawning task's allocation budget, which the new task shares.
	if bud := env.allocBudget(); bud != nil {
		n := int64(0)
		for cur := spawnEnv; cur != nil; cur = cur.parent {
			for _, b := range cur.vars {
				n += copyBytes(b.Value)
			}
		}
		if err := bud.ChargeAt(n, ex); err != nil {
			return runtime.Value{}, err
		}
	}
	if i.prof != nil {
		i.prof.RecordTask()
	}
	state := &runtime.TaskState{Done: make(chan struct{})}
	i.registerTask(state)
	if i.dbg != nil {
		i.dbg.spawned(state, ex)
	}

	// Point the spawn root's cancel flag at this task's Cancelled bit. Every
	// frame in the spawned goroutine reaches it via env.root, so a loop
	// checkpoint (loopCheckpoint) observes task.cancel cooperatively. spawnEnv is
	// the locals snapshot; its root is the globals snapshot both frames share.
	if spawnEnv.root != nil {
		spawnEnv.root.cancel = state
	}
	// The call chain carries it too, into frames that root elsewhere (another
	// module's functions). The snapshot root minted a fresh chain, so this
	// marks only the spawned goroutine.
	if spawnEnv.depth != nil {
		spawnEnv.depth.cancel = state
		// A task of the entry program's own code reaches the entry program
		// again through a module against its own snapshot (hostgate.go).
		if i.isHost() {
			spawnEnv.depth.hostRoot = spawnEnv.root
		}
		// A task spawned under an allocation budget counts toward the same one.
		if b := env.allocBudget(); b != nil {
			spawnEnv.depth.budget = b
		}
		// A task started by a module's constant initialiser belongs to that
		// load: plugin.load refuses on it while the load runs.
		if env.depth != nil {
			spawnEnv.depth.initOf = env.depth.initOf
		}
	}

	i.enableHostGate()
	go i.runSpawn(state, ex, spawnEnv)
	return wrapTask(state), nil
}

// runSpawn is the goroutine body for a spawned block. It executes the
// body, classifies the result into Result / Err, and closes Done (waking any
// multi-way waiter) so every observer (task.wait future-phase, the registry
// scan, the display form) sees the same final state. Writes to state happen
// before the close; readers must observe close before reading.
func (i *Interpreter) runSpawn(state *runtime.TaskState, ex *parser.SpawnExpr, spawnEnv *Environment) {
	defer state.Finish()

	res, err := i.execSpawnBody(ex, spawnEnv)
	if err != nil {
		state.Err = err
		return
	}
	if res.hasBreak || res.hasContinue {
		state.Err = unhandledLoopFlowError(res)
		return
	}
	if res.hasReturn {
		state.Result = takeReturn(spawnEnv.depth)
	} else {
		state.Result = runtime.Null()
	}
}

// execSpawnBody runs a spawn body in its own frame (execBlock's, sized by
// the resolver), with the enclosing locals it reads through slots bound
// from the snapshot first.
func (i *Interpreter) execSpawnBody(ex *parser.SpawnExpr, spawnEnv *Environment) (blockResult, error) {
	env := borrowBlockEnv(spawnEnv, ex.NumSlots)
	for _, c := range ex.Captured {
		if b, ok := spawnEnv.vars[c.Name]; ok {
			_ = env.DefineAt(c.Slot, c.Name, b.Value, b.DeclType, b.IsConst)
		}
	}
	env.depth.n++
	res, err := i.execStmts(ex.Body, env)
	if len(env.deferred) > 0 {
		res, err = i.finishFrame(env, res, err)
	}
	env.depth.n--
	releaseBlockEnv(env)
	return res, err
}

// registerTask appends a freshly-spawned task to the per-run registry.
// The registry feeds the exit-time loud-fail scan (UnwaitedTaskErrors).
func (i *Interpreter) registerTask(state *runtime.TaskState) {
	// One registry per run, on the entry program, wherever the spawn is: the
	// exit-time scan and the diagnostics read it there.
	i = i.Host()
	i.tasksMu.Lock()
	// Prune already-observed tasks (irrelevant to the exit-time loud-fail
	// scan) so a long-running spawner - a server that spawns per request /
	// accept - doesn't grow the registry without bound. The threshold grows
	// with the live-task count after each prune, keeping this amortized O(1)
	// per spawn even when few tasks are prunable.
	if len(i.tasks) >= i.taskCompactAt {
		kept := i.tasks[:0]
		for _, t := range i.tasks {
			// A task discarded while still running must stay registered:
			// hasLiveTasks relies on the registry to keep the REPL from
			// mutating shared tables under a live goroutine.
			if t != nil && (!t.Observed.Load() || !t.IsDone()) {
				kept = append(kept, t)
			}
		}
		i.tasks = kept
		i.taskCompactAt = 2*len(i.tasks) + 16
	}
	i.tasks = append(i.tasks, state)
	i.spawnTotal++
	i.tasksMu.Unlock()
}

// RequestDiagnostics asks the interpreter to print a one-shot diagnostic
// snapshot - the current source position and the spawned-task count - to Err at
// its next loop-iteration or method-call checkpoint, then keep running. It is
// safe to call from a signal-handler goroutine: it only stores an atomic flag;
// the snapshot itself runs on the interpreter goroutine. The CLI wires this to
// SIGUSR1 (`kill -USR1 <pid>`), so a program stuck in a loop can be asked
// "where?" without stopping it. If the interpreter is idle (not inside a loop or
// call), the snapshot appears at the next checkpoint reached.
func (i *Interpreter) RequestDiagnostics() { i.diagReq.Store(true) }

// RequestExit asks the program to stop as if it ran `exit code;` at the main
// goroutine's next loop checkpoint, so deferred calls run and every statement
// in progress finishes its profile record. Safe to call from a signal-handler
// goroutine (it only stores an atomic). A program blocked in a builtin, or one
// whose main goroutine runs no loop, does not reach a checkpoint; the caller
// decides how long to wait for it.
func (i *Interpreter) RequestExit(code int) { i.Host().exitReq.Store(int32(code)) }

// dumpDiagnostics prints the snapshot and clears the request. Called from a
// checkpoint (on the interpreter goroutine) only when diagReq is set, so it reads
// interpreter state without a data race. The format is a fixed, documented block
// (see docs/libraries/os.md) - labeled lines between an `=== ... ===` header and
// a matching rule, on stderr, so it is human-readable and greppable:
//
//	=== jennifer diagnostics (SIGUSR1) ===
//	time:       2026-01-02T15:04:05Z07:00
//	executing:  path/to/file.j:42:5
//	tasks:      3 spawned, 2 live
//	goroutines: 6
//	memory:     heap 12.4 MiB (sys 68.0 MiB), 14 GCs
//	======================================
//
// loopCheckpoint is the per-iteration cooperative checkpoint shared by every
// loop kind (while / C-for / for-each / range-for / repeat). It services a
// pending diagnostics request (SIGUSR1) and observes task cancellation: inside a
// spawn body whose task has been cancelled it returns a catchable "task
// cancelled" runtime error so the loop - and the spawn - stops at this safe
// point. On the main goroutine env.root.cancel is nil, so this is one atomic-nil
// check per iteration and never fires. Placing the check only at loop
// checkpoints (not evalCall) keeps the call hot path untouched, matching where
// the diagnostics poll already lives; a non-terminating recursion with no loop is
// still bounded by the call-depth guard.
//
// A cancellation does not stop a loop while deferred calls run
// (CallChain.deferring): `defer closeAll($conns)` must release every connection
// of a cancelled task. The loop that was to stop is the body's, and it has ended
// by then or meets its next checkpoint after them. A requested exit is raised
// once, as nothing catches it, so it too leaves the loops of the deferred calls
// it unwinds through alone.
func (i *Interpreter) loopCheckpoint(env *Environment, node positioned) error {
	if i.diagReq.Load() {
		i.dumpDiagnostics(node)
	}
	if code := i.Host().exitReq.Load(); code != 0 && env.rootCancel() == nil && i.Host().exitReq.CompareAndSwap(code, 0) {
		return &runtime.ExitSignal{Code: int(code)}
	}
	// Inside a cancelled spawn body, raise a catchable "task cancelled" so the loop
	// stops at this safe point. The body catches it to exit cleanly with a partial
	// result; uncaught, it becomes the task's error (surfaced by task.wait). On the
	// main goroutine env.rootCancel() is nil, so this never fires.
	if ts := env.rootCancel(); ts != nil && ts.Cancelled.Load() && !env.deferring() {
		file, line, col := posOf(node)
		return &runtime.RuntimeError{Kind: "cancelled", Msg: "task cancelled", File: file, Line: line, Col: col}
	}
	return nil
}

func (i *Interpreter) dumpDiagnostics(node positioned) {
	i.diagReq.Store(false)
	w := i.Err
	if w == nil {
		w = os.Stderr
	}
	file, line, col := posOf(node)

	h := i.Host()
	h.tasksMu.Lock()
	spawned := h.spawnTotal
	live := 0
	for _, t := range h.tasks {
		if t != nil && !t.IsDone() {
			live++
		}
	}
	h.tasksMu.Unlock()

	// The runtime read (ReadMemStats stops the world briefly) is behind a
	// build-tag helper: fine for a rare, user-triggered dump, and TinyGo's
	// runtime.MemStats omits NumGC (the dump never runs there anyway).
	goroutines, heap, sys, numGC := runtimeSnapshot()

	const header = "=== jennifer diagnostics (SIGUSR1) ==="
	fmt.Fprintf(w, "\n%s\n", header)
	fmt.Fprintf(w, "time:       %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(w, "executing:  %s:%d:%d\n", file, line, col)
	fmt.Fprintf(w, "tasks:      %d spawned, %d live\n", spawned, live)
	fmt.Fprintf(w, "goroutines: %d\n", goroutines)
	fmt.Fprintf(w, "memory:     heap %s (sys %s), %d GCs\n", mib(heap), mib(sys), numGC)
	fmt.Fprintln(w, strings.Repeat("=", len(header)))
}

// mib renders a byte count as a one-decimal MiB string for the diagnostics dump.
func mib(b uint64) string {
	return fmt.Sprintf("%.1f MiB", float64(b)/(1024*1024))
}

// hasLiveTasks reports whether any spawned task is still running.
// Non-blocking. Used by EvalInteractive to refuse table-mutating REPL
// input while a task's goroutine may still be reading those tables.
func (i *Interpreter) hasLiveTasks() bool {
	h := i.Host()
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	for _, s := range h.tasks {
		if !s.IsDone() {
			return true
		}
	}
	return false
}

// effectiveGlobal returns the env that should serve as the "global"
// parent for a fresh user-method call frame. In ordinary (single
// goroutine) execution this is i.global. Inside a spawned goroutine
// the caller's env chain terminates at the spawn snapshot (parent=nil
// by construction in snapshotForSpawn), so the outermost ancestor is
// the snapshot itself. Routing method-call frames through that
// snapshot - instead of the live i.global the parent goroutine is
// still mutating - is what makes spawn bodies that call user
// functions data-race-free. Cached as env.root at
// construction time, so this is an O(1) field read.
func effectiveGlobal(env *Environment) *Environment {
	if env == nil {
		return nil
	}
	if env.root != nil {
		return env.root
	}
	// Defensive fallback for envs constructed outside the pool / New*
	// paths (should not happen in shipping code but keeps hand-built
	// test fixtures working).
	cur := env
	for cur.parent != nil {
		cur = cur.parent
	}
	return cur
}

// snapshotForSpawn flattens every binding visible in the caller's
// scope chain - including top-level definitions in the global frame -
// into a fresh environment with no parent. Deep-copying every value
// means the spawned body can mutate its own copies without affecting
// the caller. Detaching the parent means name lookups stop at the
// snapshot frame, so writes to names that originally lived in an
// outer scope (including the global) don't propagate back. Methods,
// libraries, and namespaced constants live on the Interpreter struct
// (`i.methods`, `i.Builtins`, `i.NSBuiltins`, ...), not the env
// chain, so the detached frame still resolves them through the
// regular evalCall / evalQualified* paths. The no-shadowing rule
// prevents collisions; we keep the innermost binding (most-specific
// wins) if a name somehow appears twice.
func (i *Interpreter) snapshotForSpawn(env *Environment, caps *parser.SpawnCaptures) *Environment {
	if i.dbg != nil {
		// Under the debugger a task copies every global and local, so `print`
		// and `locals` in it see what the program could read there, not only
		// what its code happens to read (the capture scan below).
		caps = nil
	}
	// Two-frame snapshot:
	//   1. globals - copies of i.global's bindings only. effectiveGlobal
	//      walks here, so user-method calls inside the spawn see exactly
	//      the same global surface they would in serial code (the
	//      no-shadowing rule doesn't trip on captured locals).
	//   2. locals  - copies of every non-global binding visible at the
	//      spawn site, chained on top of (1).
	// Both frames hold copies, so any post-spawn parent-goroutine writes
	// to i.global or to the caller frame don't reach the spawn body.
	// Snapshot the launching goroutine's OWN global frame, not the live
	// i.global. In serial code effectiveGlobal(env) is i.global; inside a
	// spawn body it is the enclosing spawn's detached global snapshot.
	// Either way it is a frame this goroutine owns and this call runs
	// synchronously on the launching goroutine, so iterating it here never
	// races a parent goroutine still writing i.global (the "concurrent map
	// iteration and map write" fatal a nested spawn would otherwise hit).
	// It is also more correct: a nested spawn captures its enclosing scope,
	// not the main goroutine's live globals.
	root := effectiveGlobal(env)
	globalSnap := NewEnvironment(nil)
	if root != nil {
		// The spawn-capture analysis names the globals this body (transitively)
		// needs, so copy only those; a nil caps or AllGlobals copies the whole
		// frame (the always-correct fallback).
		var want map[string]bool
		if caps != nil && !caps.AllGlobals {
			want = caps.Globals
		}
		// Globals are slot-backed, so copyBindingsFilteredInto reconstructs their
		// name->value view from root.slots (plus any name-map fallback bindings).
		// The live host globals are only written by the main goroutine, through
		// the host gate; a read-only task launching from host code copies them
		// under the gate too (hostgate.go).
		if env.roRead(root) {
			root.gate.mu.Lock()
			root.copyBindingsFilteredInto(globalSnap.vars, want)
			root.gate.mu.Unlock()
		} else {
			root.copyBindingsFilteredInto(globalSnap.vars, want)
		}
	}
	localSnap := NewEnvironment(globalSnap)
	// Only the enclosing locals the body reads (M30.7): a function it calls
	// cannot see them, so the capture scan names them all. nil copies every
	// local, the fallback for a body the scan could not bound.
	var wantLocals map[string]bool
	if caps != nil && !caps.AllLocals {
		wantLocals = caps.Locals
	}
	for cur := env; cur != nil && cur != root; cur = cur.parent {
		// Inner frames shadow outer ones: a name already captured by a nearer
		// frame is left untouched.
		cur.copyBindingsFilteredInto(localSnap.vars, wantLocals)
	}
	return localSnap
}

// wrapTask builds the KindTask Value from a completed (or pending,
// post-Phase 2) TaskState. The element type is unknown at this point;
// the caller's Define / Assign check enforces it via MatchesDeclared.
func wrapTask(state *runtime.TaskState) runtime.Value {
	return runtime.TaskHandleVal(state)
}

// callUserMethod runs a resolved top-level method `m` with argument expressions
// `argExprs` evaluated in the caller's env. It backs the dynamic function-value
// call (evalCallValue); the static named-call path (evalCall) keeps a
// byte-identical copy of this body inline for hot-path inlining (see the note
// there - keep the two in lock-step). It checks arity, evaluates + type-checks +
// value-copies each argument into a fresh pooled call frame parented at the
// caller's effective globals, threads the caller's call-depth counter onto the
// callee frame (so the chain shares one counter and trips the catchable depth
// guard while concurrent chains stay isolated), runs the body, and maps the block
// result to a return value. `calleeName` and `node` supply the display name and
// positions for errors / the profiler.
func (i *Interpreter) callUserMethod(m *parser.MethodDef, captured []Binding, argExprs []parser.Expr, argSnap []bool, spread bool, env *Environment, calleeName string, node parser.Expr) (runtime.Value, error) {
	if !m.TakesArgs(len(argExprs), spread) {
		file, line, col := posFor(node)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  m.Arity().Fault(fmt.Sprintf("function %q", calleeName), "argument(s)", len(argExprs), spread),
			File: file, Line: line, Col: col,
		}
	}
	// Evaluate each argument in the caller's env and bind it straight into the
	// fresh call frame, interleaved so no intermediate []Value is allocated per
	// call. The call frame is borrowed from the pool and pre-sized to hold the N
	// parameter slots; its parent is globals - not the caller env - so a
	// partially-bound frame is never visible to arg evaluation.
	var vals []runtime.Value // a generic call's arguments, evaluated to find the instance
	if len(m.TypeParams) > 0 {
		var err error
		if vals, err = i.evalGenericArgs(argExprs, argSnap, env); err != nil {
			return runtime.Value{}, err
		}
		generic := m
		if m = rememberedInstance(generic, vals, spread); m == nil {
			m, err = i.instanceFor(generic, vals, genericCall{name: calleeName, spread: spread, at: node, argAt: func(idx int) parser.Node { return argExprs[idx] }})
			if err != nil {
				return runtime.Value{}, err
			}
		}
		argSnap = nil
	}
	numParams := len(m.Params)
	callFrame := borrowBlockEnv(effectiveGlobal(env), numParams+len(m.Captured))
	dc := env.depth
	callFrame.depth = dc
	borrowCtx := i.methodBorrowCtx(m)
	callFrame.borrowDefs = borrowCtx
	for idx, p := range m.Params {
		if idx == len(argExprs) || (p.Variadic && !spread) {
			if err := i.bindRest(i, m, argExprs, vals, env, callFrame, func(k int, want types.Type, v runtime.Value) error {
				file, line, col := posFor(argExprs[k])
				return &runtime.RuntimeError{
					Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", k+1, calleeName, want, mismatchLabel(v)),
					File: file, Line: line, Col: col,
				}
			}); err != nil {
				releaseBlockEnv(callFrame)
				return runtime.Value{}, err
			}
			continue
		}
		a := argExprs[idx]
		var v runtime.Value
		if vals != nil {
			v = vals[idx]
		} else {
			var err error
			env.depth.n++
			v, err = i.evalExpr(a, env)
			env.depth.n--
			if err != nil {
				releaseBlockEnv(callFrame)
				return runtime.Value{}, err
			}
		}
		v = nullToFunc(v, p.Type)
		if !v.MatchesDeclared(p.Type) {
			releaseBlockEnv(callFrame)
			file, line, col := posFor(a)
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", idx+1, calleeName, p.Type, mismatchLabel(v)),
				File: file, Line: line, Col: col,
			}
		}
		// Value semantics: arguments copy into the call frame, so callee
		// mutations don't leak back to the caller. bindArg stamps the declared
		// parameter type (so compound params know their element / key+value type
		// for index-write checks) and skips Copy for scalar kinds (a no-op) and
		// for a borrowable parameter (a read-only alias - no copy happens, so no
		// eager-copy is recorded). An argument a later one may mutate
		// (argSnap) is never borrowed.
		argBorrow := borrowCtx && (argSnap == nil || !argSnap[idx]) && (vals != nil || !i.mayCarryHostValue(a))
		bound, n, borrowed := i.bindArg(v, p, argBorrow)
		if !borrowed {
			i.accountCopy(callFrame, bound, n)
			if i.prof != nil && i.profAllocs && isCompoundCopyKind(v.Kind) {
				i.recordEagerCopy(v, a)
			}
			if b := env.depth.budget; b != nil {
				b.Add(n)
			}
		}
		if err := callFrame.DefineAt(idx, p.Name, bound, p.Type, false); err != nil {
			releaseBlockEnv(callFrame)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), Line: p.Line, Col: p.Col}
		}
		// A borrowed temporary (a fresh literal, an owned result) is held by
		// nothing else: the frame owns it too.
		if !borrowed || privateValue(a) {
			callFrame.markOwned(idx)
		}
	}
	bindCaptured(callFrame, m, captured)
	// Call-depth guard. The counter was threaded from the caller frame onto the
	// callee frame above (rather than read off effectiveGlobal's shared root), so a
	// chain shares one counter while concurrent chains stay isolated: parallel
	// `spawn` bodies and handlers dispatched into the shared host via
	// meta.callMain each track their own depth without racing. Raise a
	// positioned, catchable error before the Go goroutine stack overflows into a
	// fatal, unrecoverable crash - the analogue of a RecursionError.
	dc.n++
	if dc.n > limits.MaxCallDepth || stackTooDeep(dc) {
		dc.n--
		releaseBlockEnv(callFrame)
		file, line, col := posFor(node)
		return runtime.Value{}, &runtime.RuntimeError{
			Kind: "limit",
			Msg:  fmt.Sprintf("call stack too deep: exceeded the depth limit of %d nested calls, blocks, and expressions (possible infinite recursion)", limits.MaxCallDepth),
			File: file, Line: line, Col: col,
		}
	}
	// Recursion memory guard: the heap companion to the depth cap (see
	// chainBytesLimitErr). A large value copied on each of many frames OOMs the
	// process - a fatal, uncatchable crash - long before the frame count trips the
	// depth cap; raise the same catchable "limit" instead.
	if cbErr := chainBytesLimitErr(callFrame); cbErr != nil {
		dc.n--
		releaseBlockEnv(callFrame)
		file, line, col := posFor(node)
		cbErr.File, cbErr.Line, cbErr.Col = file, line, col
		return runtime.Value{}, cbErr
	}
	if i.prof != nil && i.profStmts {
		pf, pl, pc := posFor(node)
		i.prof.RecordCallDepth(pf, pl, pc, dc.n)
	}
	var res blockResult
	var err error
	if i.prof != nil && i.profCalls {
		start := time.Now()
		res, err = i.execBlock(m.Body, callFrame)
		pf, pl, pc := posFor(node)
		i.prof.RecordCall(m.Name, pf, pl, pc, start, time.Now(), i.traceTrack(dc))
	} else {
		res, err = i.execBlock(m.Body, callFrame)
	}
	dc.n--
	releaseBlockEnv(callFrame)
	if err != nil {
		return runtime.Value{}, err
	}
	if res.hasBreak || res.hasContinue {
		// A `break` or `continue` in the method body that wasn't caught by an
		// inner loop is a misuse - they don't cross the method-call boundary into
		// the caller's loop.
		return runtime.Value{}, unhandledLoopFlowError(res)
	}
	if res.hasReturn {
		return takeReturn(dc), nil
	}
	return i.fallOff(m)
}

// evalCallValue runs a call through a function-valued expression (`$f(args)`,
// `$fns[0](x)`, `makeAdder(1)(2)`). The callee is evaluated to a value that must
// be a non-null KindFunc; dispatch then reuses callUserMethod, so arity / type
// checks, value-semantics arg copies, and the call-depth guard are identical to
// a named method call.
func (i *Interpreter) evalCallValue(c *parser.CallValueExpr, env *Environment) (runtime.Value, error) {
	env.depth.n++
	fv, err := i.evalExpr(c.Callee, env)
	env.depth.n--
	if err != nil {
		return runtime.Value{}, err
	}
	if fv.Kind != runtime.KindFunc {
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  fmt.Sprintf("cannot call a %s value; only a `func` value is callable", fv.Kind),
			File: file, Line: line, Col: col,
		}
	}
	if fv.IsNullFunc() {
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  nullCallMessage(c.Callee),
			File: file, Line: line, Col: col,
		}
	}
	if sig := fv.FuncSig(); sig != nil {
		return i.callWithSig(fv, sig, c, env)
	}
	return i.callFuncValue(fv, c, env)
}

// callWithSig calls a func value bound as a `func(...)` type (M30.21): the
// arguments are checked against the signature's parameter types before the
// call, and the result against its result type after it. A wrong result throws
// kind "result", apart from a fault inside the function.
func (i *Interpreter) callWithSig(fv runtime.Value, sig *types.FuncSig, c *parser.CallValueExpr, env *Environment) (runtime.Value, error) {
	file, line, col := posFor(c)
	if !sig.Arity().Takes(len(c.Args), c.Spread) {
		return runtime.Value{}, &runtime.RuntimeError{
			Msg:  sig.Arity().Fault(fmt.Sprintf("a %s value", types.Type{Kind: types.TypeFunc, Sig: sig}), "argument(s)", len(c.Args), c.Spread),
			File: file, Line: line, Col: col,
		}
	}
	args := make([]parser.Expr, len(c.Args))
	for idx, a := range c.Args {
		env.depth.n++
		v, err := i.evalExpr(a, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		want := sig.ArgType(idx, c.Spread)
		v = nullToFunc(v, want)
		if !v.MatchesDeclared(want) {
			af, al, ac := posFor(a)
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  fmt.Sprintf("argument %d to a %s value must be %s, got %s", idx+1, types.Type{Kind: types.TypeFunc, Sig: sig}, want, runtime.TypeLabel(v)),
				File: af, Line: al, Col: ac,
			}
		}
		af, al, ac := posFor(a)
		args[idx] = parser.NewPreEval(snapArg(v, c.ArgSnap, idx), af, al, ac)
	}
	call := *c
	call.Args = args
	call.ArgSnap = nil
	res, err := i.callFuncValue(fv, &call, env)
	if err != nil {
		return runtime.Value{}, err
	}
	if sig.Result != nil && !res.MatchesDeclared(*sig.Result) {
		return runtime.Value{}, &runtime.RuntimeError{
			Kind: "result",
			Msg:  fmt.Sprintf("a %s value returned %s", types.Type{Kind: types.TypeFunc, Sig: sig}, runtime.TypeLabel(res)),
			File: file, Line: line, Col: col,
		}
	}
	return res, nil
}

// callFuncValue runs the function a non-null func value holds with c's
// arguments.
func (i *Interpreter) callFuncValue(fv runtime.Value, c *parser.CallValueExpr, env *Environment) (runtime.Value, error) {
	if bi, _ := fv.BuiltinFn(); bi != nil {
		return i.callBuiltinValue(bi, c, env)
	}
	// A func value carrying a home interpreter different from the caller runs its
	// body in that home context, so the body resolves its own `use` / `import`
	// namespaces (a func value passed across a module boundary would otherwise
	// run against the caller's namespaces and fail to resolve its aliases).
	// Struct identities are the same in every interpreter, so the arguments, the
	// result and a thrown value cross as they are.
	if home := fnHome(fv); home != nil && home != i {
		args := make([]runtime.Value, len(c.Args))
		for idx, a := range c.Args {
			env.depth.n++
			v, err := i.evalExpr(a, env)
			env.depth.n--
			if err != nil {
				return runtime.Value{}, err
			}
			args[idx] = snapArg(v, c.ArgSnap, idx)
		}
		move := 0
		if c.Spread {
			move = spreadLast
		}
		return home.callFromModule(methodOf(fv), capturedOf(fv), env.depth, move, args)
	}
	m := methodOf(fv)
	return i.callUserMethod(m, capturedOf(fv), c.Args, c.ArgSnap, c.Spread, env, m.Name, c)
}

func (i *Interpreter) evalCall(c *parser.CallExpr, env *Environment) (runtime.Value, error) {
	// User method? Prefer the pre-resolved pointer the
	// resolver pass stamped onto the CallExpr; fall back to the
	// method-name map for resolver-less paths (REPL turns, tests
	// that hand-build ASTs).
	m := c.Method
	if m == nil {
		if hit, ok := i.methods[c.Callee]; ok {
			m = hit
		}
	}
	if m != nil {
		// The named-method dispatch body is kept INLINE here (rather than
		// delegating to callUserMethod) because evalCall is the hot path: the
		// helper is far too large for Go to inline, so routing every user-method
		// call through it adds a non-inlinable multi-argument call boundary that
		// measurably slows recursion-heavy code. The logic below is byte-identical
		// to callUserMethod (which serves the rarer dynamic `$f(args)` path); the
		// deliberate duplication trades a little repetition for the inlined hot
		// path. Keep the two in lock-step if either changes.
		if !m.TakesArgs(len(c.Args), c.Spread) {
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{
				Msg:  m.Arity().Fault(fmt.Sprintf("function %q", c.Callee), "argument(s)", len(c.Args), c.Spread),
				File: file, Line: line, Col: col,
			}
		}
		argSnap := c.ArgSnap
		var vals []runtime.Value // a generic call's arguments, evaluated to find the instance
		if len(m.TypeParams) > 0 {
			var err error
			if m, vals, err = i.bindNamedCall(m, c, env); err != nil {
				return runtime.Value{}, err
			}
			argSnap = nil
		}
		numParams := len(m.Params)
		callFrame := borrowBlockEnv(effectiveGlobal(env), numParams)
		dc := env.depth
		callFrame.depth = dc
		borrowCtx := i.methodBorrowCtx(m)
		callFrame.borrowDefs = borrowCtx
		for idx, p := range m.Params {
			if idx == len(c.Args) || (p.Variadic && !c.Spread) {
				if err := i.bindRest(i, m, c.Args, vals, env, callFrame, func(k int, want types.Type, v runtime.Value) error {
					file, line, col := posFor(c.Args[k])
					return &runtime.RuntimeError{
						Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", k+1, c.Callee, want, mismatchLabel(v)),
						File: file, Line: line, Col: col,
					}
				}); err != nil {
					releaseBlockEnv(callFrame)
					return runtime.Value{}, err
				}
				continue
			}
			a := c.Args[idx]
			var v runtime.Value
			if vals != nil {
				v = vals[idx]
			} else {
				var err error
				env.depth.n++
				v, err = i.evalExpr(a, env)
				env.depth.n--
				if err != nil {
					releaseBlockEnv(callFrame)
					return runtime.Value{}, err
				}
			}
			v = nullToFunc(v, p.Type)
			if !v.MatchesDeclared(p.Type) {
				releaseBlockEnv(callFrame)
				file, line, col := posFor(a)
				return runtime.Value{}, &runtime.RuntimeError{
					Msg:  fmt.Sprintf("argument %d to %q must be %s, got %s", idx+1, c.Callee, p.Type, mismatchLabel(v)),
					File: file, Line: line, Col: col,
				}
			}
			var bound runtime.Value
			owned := true
			if c.MoveArg == idx+1 && (!c.MoveGlobal || i.movesGlobal()) {
				// The caller's binding is dead after this call (parser.CallExpr.MoveArg),
				// so the parameter takes the value by move: no copy.
				bound = stampDeclaredType(v, p.Type)
			} else {
				// An argument a later one may mutate (ArgSnap) is never borrowed; one
				// in vals was copied already where it had to be.
				argBorrow := borrowCtx && (argSnap == nil || !argSnap[idx]) && (vals != nil || !i.mayCarryHostValue(a))
				var borrowed bool
				var n int64
				bound, n, borrowed = i.bindArg(v, p, argBorrow)
				owned = !borrowed || privateValue(a)
				if !borrowed {
					i.accountCopy(callFrame, bound, n)
					if i.prof != nil && i.profAllocs && isCompoundCopyKind(v.Kind) {
						i.recordEagerCopy(v, a)
					}
					if b := env.depth.budget; b != nil {
						b.Add(n)
					}
				}
			}
			if err := callFrame.DefineAt(idx, p.Name, bound, p.Type, false); err != nil {
				releaseBlockEnv(callFrame)
				return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), Line: p.Line, Col: p.Col}
			}
			if owned {
				callFrame.markOwned(idx)
			}
		}
		dc.n++
		if dc.n > limits.MaxCallDepth || stackTooDeep(dc) {
			dc.n--
			releaseBlockEnv(callFrame)
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{
				Kind: "limit",
				Msg:  fmt.Sprintf("call stack too deep: exceeded the depth limit of %d nested calls, blocks, and expressions (possible infinite recursion)", limits.MaxCallDepth),
				File: file, Line: line, Col: col,
			}
		}
		if cbErr := chainBytesLimitErr(callFrame); cbErr != nil {
			dc.n--
			releaseBlockEnv(callFrame)
			file, line, col := posFor(c)
			cbErr.File, cbErr.Line, cbErr.Col = file, line, col
			return runtime.Value{}, cbErr
		}
		if i.prof != nil && i.profStmts {
			pf, pl, pc := posFor(c)
			i.prof.RecordCallDepth(pf, pl, pc, dc.n)
		}
		var res blockResult
		var err error
		if i.prof != nil && i.profCalls {
			start := time.Now()
			res, err = i.execBlock(m.Body, callFrame)
			pf, pl, pc := posFor(c)
			i.prof.RecordCall(m.Name, pf, pl, pc, start, time.Now(), i.traceTrack(dc))
		} else {
			res, err = i.execBlock(m.Body, callFrame)
		}
		dc.n--
		releaseBlockEnv(callFrame)
		if err != nil {
			return runtime.Value{}, err
		}
		if res.hasBreak || res.hasContinue {
			return runtime.Value{}, unhandledLoopFlowError(res)
		}
		if res.hasReturn {
			return takeReturn(dc), nil
		}
		return i.fallOff(m)
	}
	// Builtin? Only callable if the owning library was `use`d.
	if b, ok := i.Builtins[c.Callee]; ok {
		if !i.imported[b.Lib] {
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("`%s` requires `use %s;`", c.Callee, b.Lib), File: file, Line: line, Col: col}
		}
		if c.Spread {
			return runtime.Value{}, librarySpreadError(c)
		}
		args := make([]runtime.Value, 0, len(c.Args))
		for _, a := range c.Args {
			env.depth.n++
			v, err := i.evalExpr(a, env)
			env.depth.n--
			if err != nil {
				return runtime.Value{}, err
			}
			args = append(args, v)
		}
		pf, pl, pc := posFor(c)
		ctx := runtime.BuiltinCtx{Out: i.stdout(env), Err: i.Err, In: i.In, InREPL: i.InREPL, File: pf, Line: pl, Col: pc, Depth: env.depth, Host: i, Cancel: env.rootCancel(), Deferring: env.deferring(), Frame: effectiveGlobal(env)}
		v, err := b.Fn(ctx, args)
		if err != nil {
			return runtime.Value{}, builtinError(err, pf, pl, pc)
		}
		v.Nest = 0 // a library may derive its result from an argument (nesting.go)
		if bud := env.allocBudget(); bud != nil {
			if err := bud.ChargeAt(allocEstimate(v), c); err != nil {
				return runtime.Value{}, err
			}
		}
		return v, nil
	}
	file, line, col := posFor(c)
	return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown function %q", c.Callee), File: file, Line: line, Col: col}
}

// resolveNamespacePrefix turns the source-level prefix on a qualified
// reference (`os` in `os.platform()`) into the canonical namespace tag
// the namespaced-builtin registry is keyed on, applying following rules:
//
//   - active prefix: the canonical namespace is returned, no error.
//   - canonical name that's been aliased away: error with the alias as
//     a "did you mean?" hint.
//   - canonical name of a namespaced lib the program hasn't `use`d:
//     error with the `use <lib>;` reminder.
//   - anything else: error as an unknown namespace.
//
// The caller decorates the returned error with positional info.
// isNamespaceOrAlias reports whether prefix currently names an imported module
// alias or an active library namespace. Used to settle the `NS.Name{...}`
// ambiguity in favour of the namespace when a local enum shares its name.
func (i *Interpreter) isNamespaceOrAlias(prefix string) bool {
	if _, isModule := i.moduleAliases[prefix]; isModule {
		return true
	}
	_, isNS := i.nsPrefixes[prefix]
	return isNS
}

func (i *Interpreter) resolveNamespacePrefix(prefix string) (string, error) {
	if ns, ok := i.nsPrefixes[prefix]; ok {
		return ns, nil
	}
	if alias, aliased := i.nsAliasedAway[prefix]; aliased {
		return "", fmt.Errorf("namespace %q is aliased; did you mean `%s`?", prefix, alias)
	}
	if i.knownNamespaces[prefix] {
		return "", fmt.Errorf("namespace %q requires `use %s;`", prefix, prefix)
	}
	if _, isModule := i.moduleAliases[prefix]; isModule {
		// The prefix names an imported module. Module functions and
		// constants (`prefix.fn(...)`, `prefix.CONST`) resolve elsewhere;
		// reaching here means it was used as a struct-type prefix
		// (`prefix.Type` / `prefix.Type{...}`), which is not yet available -
		// call a module function that returns the value instead.
		return "", fmt.Errorf("module %q struct types are not available yet; call a `%s.` function that returns the value", prefix, prefix)
	}
	return "", fmt.Errorf("unknown namespace %q", prefix)
}

// evalQualifiedCall handles `prefix.callee(args)`. The prefix is
// resolved to a namespace (alias-aware), then the (namespace, callee)
// pair is looked up in the namespaced-builtin registry.
func (i *Interpreter) evalQualifiedCall(c *parser.QualifiedCallExpr, env *Environment) (runtime.Value, error) {
	// Pre-resolved module-alias method stamped by resolveQualifiedRefs: dispatch
	// straight through, skipping the moduleAliases lookup + existence / export
	// checks (already done at stamp time). The Builtin fast path below handles
	// the library case; both fall back to the slow paths when unstamped.
	if mt, ok := c.Fn.(moduleMethodTarget); ok {
		return i.dispatchModuleMethod(mt.mod, mt.method, c, env)
	}
	// A module alias resolves into a loaded module's own interpreter, not a
	// library namespace. Aliases are collision-checked against library
	// prefixes at bind time, so a prefix is one or the other, never both.
	if m, ok := i.moduleAliases[c.Prefix]; ok {
		return i.callModuleMethod(m, c, env)
	}
	// prefer the pre-resolved Builtin pointer stamped by
	// resolveQualifiedRefs. Falls back to the resolveNamespacePrefix
	// + NSBuiltins path for resolver-less callers (REPL, hand-built
	// ASTs, prefixes that weren't valid at resolve time).
	var fn runtime.Builtin
	if c.Fn != nil {
		if hit, ok := c.Fn.(runtime.Builtin); ok {
			fn = hit
		}
	}
	if fn == nil {
		ns, err := i.resolveNamespacePrefix(c.Prefix)
		if err != nil {
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
		}
		hit, ok := i.NSBuiltins[nsKey{NS: ns, Name: c.Callee}]
		if !ok {
			file, line, col := posFor(c)
			return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown function %q in namespace %q", c.Callee, ns), File: file, Line: line, Col: col}
		}
		fn = hit
	}
	if c.Spread {
		return runtime.Value{}, librarySpreadError(c)
	}
	args := make([]runtime.Value, 0, len(c.Args))
	for idx, a := range c.Args {
		env.depth.n++
		v, err := i.evalExpr(a, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		args = append(args, snapArg(v, c.ArgSnap, idx))
	}
	pf, pl, pc := posFor(c)
	ctx := runtime.BuiltinCtx{Out: i.stdout(env), Err: i.Err, In: i.In, InREPL: i.InREPL, File: pf, Line: pl, Col: pc, Depth: env.depth, Host: i, Cancel: env.rootCancel(), Deferring: env.deferring(), Frame: effectiveGlobal(env), StableList: c.StableList}
	var gate *hostGate
	if c.InPlace {
		ctx.MovedArg, gate = i.inPlaceHandOver(c, env)
	} else if c.Consume {
		ctx.MovedArg = c.LastUseArg
	}
	var v runtime.Value
	var err error
	switch {
	case i.prof == nil:
		v, err = fn(ctx, args)
	case i.sampler != nil:
		v, err = i.sampledCall(c, fn, ctx, args, env)
	case i.profStmts && i.blockingCall(c):
		v, err = i.waitCall(fn, ctx, args, env)
	default:
		v, err = fn(ctx, args)
	}
	env.hostWriteDone(gate)
	if err != nil {
		return runtime.Value{}, builtinError(err, pf, pl, pc)
	}
	v.Nest = 0 // a library may derive its result from an argument (nesting.go)
	if bud := env.allocBudget(); bud != nil {
		// A builtin's result is estimated here, at the call site, so no
		// library has to count what it allocates.
		n := int64(0)
		if ctx.MovedArg == 0 {
			n = allocEstimate(v)
		} else {
			n = movedGrowth(v, args, ctx.MovedArg-1)
		}
		if smallHandle(v, n) {
			bud.Add(n)
			return v, nil
		}
		if err := bud.ChargeAt(n, c); err != nil {
			return runtime.Value{}, err
		}
	}
	return v, nil
}

// inPlaceHandOver decides whether the builtin of `$v = lib.fn(..., $v, ...)`
// (c.InPlace, marked by markOwnership: the old `$v` is dead) gets `$v`'s value
// to change in place, and returns 1 + its argument index (0 for a copy as
// usual). A method local always qualifies. A top-level variable is a live host
// global: not while a spawned task can re-enter the host, and once a spawn has
// turned the host gate on (hostgate.go) only under the gate, like any in-place
// write, and only if no read-only task has read the value; the returned gate is
// held until the builtin returns (hostWriteDone).
func (i *Interpreter) inPlaceHandOver(c *parser.QualifiedCallExpr, env *Environment) (int, *hostGate) {
	if !c.InPlaceGlobal {
		return c.InPlaceArg, nil
	}
	if i.Host().spawnReentry.Load() {
		return 0, nil
	}
	var v *parser.VarExpr
	switch a := c.Args[c.InPlaceArg-1].(type) {
	case *parser.VarExpr:
		v = a
	case *parser.FieldAccessExpr:
		v = findFieldRoot(a) // `$s.buf = lib.fn(..., $s.buf, ...)`
	}
	if v == nil {
		return 0, nil
	}
	f := env.bindingFrame(v)
	if f == nil || f.gate == nil {
		return c.InPlaceArg, nil
	}
	g, err := env.hostWriteGate(f, v.Name)
	if err != nil {
		return 0, nil // the assignment raises the read-only error itself
	}
	if f.gate.shared[v.Name] {
		// A task holds this value: copy. The flag stays for the write that
		// stores the result, which a field write needs to copy the root.
		env.hostWriteDone(g)
		return 0, nil
	}
	return c.InPlaceArg, g
}

// builtinError normalizes an error returned by a builtin. Control-flow
// signals - a thrown Jennifer error (*ErrorSignal) or an exit (*ExitSignal) -
// propagate unwrapped, so a Go builtin can raise a catchable Jennifer error
// (testing assertions, RaiseError). Any other Go error is wrapped into a
// positioned runtime.RuntimeError at the call site, the long-standing behavior, of
// the kind it names if it has an ErrorKind method.
func builtinError(err error, file string, line, col int) error {
	switch e := err.(type) {
	case *runtime.ErrorSignal, *runtime.ExitSignal:
		return err
	case *runtime.RuntimeError:
		// Already a positioned, classified runtime error - e.g. a Kind:"limit"
		// depth error raised inside a lists.map callback / meta.call, or a
		// cross-boundary dispatch arity/type error. Preserve it rather than
		// re-wrapping: re-wrapping dropped the Kind (catch saw "runtime") and
		// doubled the "runtime error at FILE:L:C: runtime error at ..." prefix.
		// Backfill only a missing position so an error with none still points
		// somewhere (the callback call site). The fill goes into a copy: the
		// error may be shared (a failed task's error reaches every waiter).
		if e.File != "" && e.Line != 0 {
			return e
		}
		c := *e
		if c.File == "" {
			c.File = file
		}
		if c.Line == 0 {
			c.Line, c.Col = line, col
		}
		return &c
	}
	// A Go error that names its kind (limits.CapError: kind "limit"), however
	// deeply a library wrapped it with %w, keeps that kind; the message is the
	// whole wrapped text.
	var kinded interface{ ErrorKind() string }
	if errors.As(err, &kinded) {
		return &runtime.RuntimeError{Kind: kinded.ErrorKind(), Msg: err.Error(), File: file, Line: line, Col: col}
	}
	return &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
}

// evalQualifiedConst handles `prefix.NAME`. Resolution mirrors
// evalQualifiedCall; the result is the constant's value.
func (i *Interpreter) evalQualifiedConst(c *parser.QualifiedConstRefExpr) (runtime.Value, error) {
	// Prefer the pre-resolved Value stamped by resolveQualifiedRefs - a library
	// OR module-alias const. It is immutable / deep-const and store sites copy,
	// so returning the shared value is safe. This is the O(1) hot path; both the
	// library namespace lookup and the module GetBinding slot scan below are
	// fallbacks reached only for an unstamped ref (REPL, or a missing / private
	// name whose proper error the fallback still produces).
	if c.Const != nil {
		if v, ok := c.Const.(runtime.Value); ok {
			return v, nil
		}
	}
	// `Enum.Variant` where the variant name is constant-shaped (e.g. `A`, `OK`)
	// lexes as a qualified constant reference; if the prefix is a local enum it
	// is a payload-less variant construction.
	if ed, ok := i.enums[c.Prefix]; ok {
		for vi := range ed.Variants {
			if ed.Variants[vi].Name == c.Name {
				if len(ed.Variants[vi].Fields) > 0 {
					file, line, col := posFor(c)
					return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("variant %s.%s carries a payload; construct it as %s.%s{ ... }", ed.Name, c.Name, ed.Name, c.Name), File: file, Line: line, Col: col}
				}
				return runtime.EnumVal(i.moduleNS, i.modulePath, ed.Name, c.Name, nil), nil
			}
		}
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("enum %s has no variant %q", ed.Name, c.Name), File: file, Line: line, Col: col}
	}
	// A module alias reads a constant from the loaded module's own scope.
	if m, ok := i.moduleAliases[c.Prefix]; ok {
		return i.moduleConst(m, c)
	}
	ns, err := i.resolveNamespacePrefix(c.Prefix)
	if err != nil {
		file, line, col := posFor(c)
		return runtime.Value{}, &runtime.RuntimeError{Msg: err.Error(), File: file, Line: line, Col: col}
	}
	v, ok := i.NSConstants[nsKey{NS: ns, Name: c.Name}]
	if cerr, bad := i.nsConstErrors[nsKey{NS: ns, Name: c.Name}]; ok && bad {
		file, line, col := posFor(c)
		return runtime.Value{}, builtinError(cerr, file, line, col)
	}
	if !ok {
		file, line, col := posFor(c)
		// A function of the namespace without `(` is the function as a
		// value (M30.20).
		if b, isFn := i.NSBuiltins[nsKey{NS: ns, Name: c.Name}]; isFn {
			return runtime.BuiltinFuncVal(ns+"."+c.Name, b), nil
		}
		return runtime.Value{}, &runtime.RuntimeError{Msg: fmt.Sprintf("unknown constant %q in namespace %q", c.Name, ns), File: file, Line: line, Col: col}
	}
	return v, nil
}

// resolveQualifiedRefs is the second resolver pass. Runs from
// Interpreter.Run after processImports has populated the namespace /
// alias / import tables, walks the AST once, and pre-fills
// QualifiedCallExpr.Fn / QualifiedConstRefExpr.Const with the exact
// Builtin / Value the interpreter would otherwise look up on every
// call. Unresolvable prefixes (bad alias, unimported namespace,
// unknown callee) stay nil - the runtime fallback path handles them
// with the original positioned error messages.
//
// Idempotent: re-running on an already-annotated AST just replaces
// the pointers with the same values.
func (i *Interpreter) resolveQualifiedRefs(prog *parser.Program) {
	if prog == nil {
		return
	}
	for _, s := range prog.TopLevel {
		i.walkStmtForQualifiedRefs(s)
	}
	for _, m := range prog.Methods {
		if m == nil || m.Body == nil {
			continue
		}
		for _, s := range m.Body.Stmts {
			i.walkStmtForQualifiedRefs(s)
		}
	}
	// Field defaults (M32.12) are expressions too: their literals are checked
	// at load like any other, though a default is built only when first used.
	walkDefaults := func(fields []parser.StructField) {
		for _, f := range fields {
			if f.Default != nil {
				i.walkExprForQualifiedRefs(f.Default)
			}
		}
	}
	for _, sd := range prog.Structs {
		walkDefaults(sd.Fields)
	}
	for _, ed := range prog.Enums {
		for _, v := range ed.Variants {
			walkDefaults(v.Fields)
		}
	}
}

func (i *Interpreter) walkStmtForQualifiedRefs(s parser.Stmt) {
	switch st := s.(type) {
	case *parser.DefineStmt:
		i.walkExprForQualifiedRefs(st.InitExpr)
	case *parser.AssignStmt:
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.IndexAssignStmt:
		i.walkExprForQualifiedRefs(st.Target)
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.AppendStmt:
		i.walkExprForQualifiedRefs(st.Target)
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.FieldAssignStmt:
		i.walkExprForQualifiedRefs(st.Target)
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.IfStmt:
		i.walkExprForQualifiedRefs(st.Cond)
		i.walkBlockForQualifiedRefs(st.Then)
		for idx := range st.ElseIfs {
			i.walkExprForQualifiedRefs(st.ElseIfs[idx])
			i.walkBlockForQualifiedRefs(st.ElseIfBodies[idx])
		}
		i.walkBlockForQualifiedRefs(st.Else)
	case *parser.WhileStmt:
		i.walkExprForQualifiedRefs(st.Cond)
		i.walkBlockForQualifiedRefs(st.Body)
	case *parser.ForStmt:
		i.walkStmtForQualifiedRefs(st.Init)
		i.walkExprForQualifiedRefs(st.Cond)
		i.walkStmtForQualifiedRefs(st.Step)
		i.walkBlockForQualifiedRefs(st.Body)
	case *parser.ForEachStmt:
		i.walkExprForQualifiedRefs(st.Coll)
		i.walkBlockForQualifiedRefs(st.Body)
	case *parser.RepeatStmt:
		i.walkBlockForQualifiedRefs(st.Body)
		i.walkExprForQualifiedRefs(st.Cond)
	case *parser.ReturnStmt:
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.ExitStmt:
		i.walkExprForQualifiedRefs(st.Code)
	case *parser.ThrowStmt:
		i.walkExprForQualifiedRefs(st.Value)
	case *parser.TryStmt:
		i.walkBlockForQualifiedRefs(st.Body)
		i.walkBlockForQualifiedRefs(st.CatchBody)
	case *parser.MatchStmt:
		i.walkExprForQualifiedRefs(st.Subject)
		for idx := range st.Arms {
			for _, v := range st.Arms[idx].Values {
				i.walkExprForQualifiedRefs(v)
			}
			i.walkBlockForQualifiedRefs(st.Arms[idx].Body)
		}
		i.walkBlockForQualifiedRefs(st.Else)
	case *parser.DeferStmt:
		i.walkExprForQualifiedRefs(st.Call)
	case *parser.ExprStmt:
		i.walkExprForQualifiedRefs(st.Expr)
	case *parser.Block:
		i.walkBlockForQualifiedRefs(st)
	}
}

func (i *Interpreter) walkBlockForQualifiedRefs(b *parser.Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		i.walkStmtForQualifiedRefs(s)
	}
}

func (i *Interpreter) walkExprForQualifiedRefs(e parser.Expr) {
	if e == nil {
		return
	}
	switch ex := e.(type) {
	case *parser.QualifiedCallExpr:
		if ns, ok := i.nsPrefixes[ex.Prefix]; ok {
			if fn, hit := i.NSBuiltins[nsKey{NS: ns, Name: ex.Callee}]; hit {
				ex.Fn = fn
				ex.OwnedResult = i.NSOwned[nsKey{NS: ns, Name: ex.Callee}]
				ex.InPlace = ex.InPlaceArg > 0 && i.NSInPlace[nsKey{NS: ns, Name: ex.Callee}] == ex.InPlaceArg
				ex.Consume = ex.LastUseArg > 0 && i.NSConsumes[nsKey{NS: ns, Name: ex.Callee}] == ex.LastUseArg
			}
		} else if m, ok := i.moduleAliases[ex.Prefix]; ok {
			// Module-alias method: stamp the resolved (module, *MethodDef) so
			// evalQualifiedCall dispatches straight through dispatchModuleMethod,
			// skipping the per-call prefix / method-existence / export lookups.
			// Left unstamped when the name is missing or private, so the runtime
			// path still raises the proper "no method" / "not exported" error.
			if md, found := m.interp.methods[ex.Callee]; found && m.exports[ex.Callee] {
				ex.Fn = moduleMethodTarget{mod: m, method: md}
			}
		}
		for _, a := range ex.Args {
			i.walkExprForQualifiedRefs(a)
		}
	case *parser.QualifiedConstRefExpr:
		if ns, ok := i.nsPrefixes[ex.Prefix]; ok {
			if v, hit := i.NSConstants[nsKey{NS: ns, Name: ex.Name}]; hit && i.nsConstErrors[nsKey{NS: ns, Name: ex.Name}] == nil {
				ex.Const = v
			} else if b, isFn := i.NSBuiltins[nsKey{NS: ns, Name: ex.Name}]; isFn && !hit {
				ex.Const = runtime.BuiltinFuncVal(ns+"."+ex.Name, b)
			}
		} else if m, ok := i.moduleAliases[ex.Prefix]; ok {
			// Module-alias constant: stamp the exported const's deep-const value
			// so evalQualifiedConst returns it directly, skipping the per-access
			// GetBinding slot scan + export check. Left unstamped (nil) when the
			// name is missing or private, so the runtime path still raises the
			// proper "no constant" / "not exported" error. Safe to cache: a
			// module is run-once and its consts are deep-const; the module
			// structs a const holds already carry the identity the importer
			// names them by.
			if b, err := m.interp.global.GetBinding(ex.Name); err == nil && b.IsConst && m.exports[ex.Name] {
				ex.Const = b.Value
			} else if md, found := m.interp.methods[ex.Name]; found && m.exports[ex.Name] {
				// An exported module function without `(` is the function as
				// a value, running in its module (M30.20).
				ex.Const = runtime.FuncValIn(md, m.interp)
			}
		}
	case *parser.CallExpr:
		for _, a := range ex.Args {
			i.walkExprForQualifiedRefs(a)
		}
	case *parser.BinaryExpr:
		i.walkExprForQualifiedRefs(ex.Left)
		i.walkExprForQualifiedRefs(ex.Right)
	case *parser.UnaryExpr:
		i.walkExprForQualifiedRefs(ex.Operand)
	case *parser.LenExpr:
		i.walkExprForQualifiedRefs(ex.Operand)
	case *parser.IndexExpr:
		i.walkExprForQualifiedRefs(ex.Target)
		i.walkExprForQualifiedRefs(ex.Index)
	case *parser.FieldAccessExpr:
		i.walkExprForQualifiedRefs(ex.Target)
	case *parser.ListLit:
		for _, el := range ex.Elements {
			i.walkExprForQualifiedRefs(el)
		}
	case *parser.MapLit:
		for k := range ex.Keys {
			i.walkExprForQualifiedRefs(ex.Keys[k])
			i.walkExprForQualifiedRefs(ex.Values[k])
		}
	case *parser.StructLit:
		i.structLits = append(i.structLits, ex)
		for _, f := range ex.Fields {
			i.walkExprForQualifiedRefs(f.Expr)
		}
	case *parser.SpawnExpr:
		for _, s := range ex.Body {
			i.walkStmtForQualifiedRefs(s)
		}
	case *parser.FuncLit:
		for _, s := range ex.Method.Body.Stmts {
			i.walkStmtForQualifiedRefs(s)
		}
	case *parser.CallValueExpr:
		i.walkExprForQualifiedRefs(ex.Callee)
		for _, a := range ex.Args {
			i.walkExprForQualifiedRefs(a)
		}
	case *parser.RangeExpr:
		i.walkExprForQualifiedRefs(ex.Lo)
		i.walkExprForQualifiedRefs(ex.Hi)
	case *parser.SliceExpr:
		i.walkExprForQualifiedRefs(ex.Target)
		i.walkExprForQualifiedRefs(ex.Lo)
		i.walkExprForQualifiedRefs(ex.Hi)
	case *parser.InterpStringExpr:
		// A `{expr}` interpolation slot is real code: pre-stamp any qualified
		// call / const inside it (`"{io.printf(...)}"`, `{m.CONST}`) so it takes
		// the O(1) path like the same expression anywhere else.
		for p := range ex.Parts {
			i.walkExprForQualifiedRefs(ex.Parts[p].Expr)
		}
	}
}

// callBuiltinValue calls a library builtin held in a `func` value (M30.20):
// the arguments evaluated as for a direct call, the builtin's own checks, and
// its error anchored at the call.
func (i *Interpreter) callBuiltinValue(bi runtime.Builtin, c *parser.CallValueExpr, env *Environment) (runtime.Value, error) {
	if c.Spread {
		return runtime.Value{}, librarySpreadError(c)
	}
	args := make([]runtime.Value, 0, len(c.Args))
	for idx, a := range c.Args {
		env.depth.n++
		v, err := i.evalExpr(a, env)
		env.depth.n--
		if err != nil {
			return runtime.Value{}, err
		}
		args = append(args, snapArg(v, c.ArgSnap, idx))
	}
	pf, pl, pc := posFor(c)
	ctx := runtime.BuiltinCtx{Out: i.stdout(env), Err: i.Err, In: i.In, InREPL: i.InREPL, File: pf, Line: pl, Col: pc, Depth: env.depth, Host: i, Cancel: env.rootCancel(), Deferring: env.deferring(), Frame: effectiveGlobal(env)}
	v, err := bi(ctx, args)
	if err != nil {
		return runtime.Value{}, builtinError(err, pf, pl, pc)
	}
	v.Nest = 0 // a library may derive its result from an argument (nesting.go)
	if bud := env.allocBudget(); bud != nil {
		if err := bud.ChargeAt(allocEstimate(v), c); err != nil {
			return runtime.Value{}, err
		}
	}
	return v, nil
}
