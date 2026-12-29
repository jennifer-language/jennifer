// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package metalib implements Jennifer's `meta` library: a home for
// constants that describe the running Jennifer interpreter itself
// rather than the host environment (which lives in `os`) or any user
// data (which is the rest of the standard library).
//
// The library holds interpreter-identity constants (`meta.VERSION`,
// `meta.BUILD`, `meta.SYSMODDIR`) plus a small reflection surface
// (`meta.call` / `meta.defined`) for invoking a top-level user method by
// a runtime string name. The library exists because `meta.VERSION` and
// `meta.BUILD` are conceptually the same kind of fact ("identity of this
// interpreter binary") and historically `JENNIFER_VERSION` lived in
// `core` for lack of a better home. With `meta` shipping, `core` returns
// to its strict charter of polymorphic structural primitives. The 5+-name
// rule that normally gates new libraries is bent here because
// interpreter-identity and interpreter-reflection facts don't fit any
// existing library cleanly; further runtime introspection (git SHA, GC
// stats, scheduler info) has a natural home here too.
//
// All names are namespaced under the `meta.` prefix. Programs enable
// the library with `use meta;` like every other non-core library.
package metalib

import (
	"fmt"
	goruntime "runtime"
	"strings"

	"jennifer-lang.dev/jennifer/internal/capabilities"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
	"jennifer-lang.dev/jennifer/internal/version"
)

// capabilitiesConstant builds the `meta.CAPABILITIES` list-of-string value from the
// build's capability set.
func capabilitiesConstant() runtime.Value {
	caps := capabilities.All()
	data := make([]runtime.Value, len(caps))
	for i, c := range caps {
		data[i] = runtime.StringVal(c)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), data)
}

// LibraryName is the Jennifer name programs `use` to enable these
// constants, and doubles as the namespace prefix.
const LibraryName = "meta"

// sysmoddir holds the resolved system module directory. The CLI resolves
// it from its --sysmoddir / JENNIFER_SYSMODDIR / compile-time layers and
// hands the winning value to SetSysmoddir before Install runs, so
// meta.SYSMODDIR reflects the actual resolved directory (not a static
// Install-time constant). Empty until set.
var sysmoddir string

// SetSysmoddir records the resolved system module directory for the
// meta.SYSMODDIR constant. The CLI calls it once at startup, after
// resolving the layer precedence, before Install.
func SetSysmoddir(dir string) { sysmoddir = dir }

// Install registers the meta library's constants and reflection helpers.
func Install(in runtime.Registry) {
	in.RegisterNamespacedConst(LibraryName, "VERSION", runtime.StringVal(version.Version))
	in.RegisterNamespacedConst(LibraryName, "BUILD", runtime.StringVal(buildTag()))
	in.RegisterNamespacedConst(LibraryName, "TOOLCHAIN", runtime.StringVal(version.Toolchain()))
	in.RegisterNamespacedConst(LibraryName, "SYSMODDIR", runtime.StringVal(sysmoddir))

	// Host capabilities this interpreter was built with (the same set the
	// `# pragma-jennifer-capability:` header is checked against): `net`, `exec`,
	// `sql`, or none on jennifer-tiny. `meta.CAPABILITIES` is the sorted list;
	// `meta.hasCapability(name)` lets a script branch on one and throws on a
	// name no build knows.
	in.RegisterNamespacedConst(LibraryName, "CAPABILITIES", capabilitiesConstant())

	// call / defined / callMain / definedMain resolve names in the program
	// the library is installed on, also when one is passed as a value and
	// called from another program's code (a module's lists.map). A registry
	// that is no engine (a bare test) falls back to the caller's.
	host, _ := in.(runtime.Host)
	on := func(ctx runtime.BuiltinCtx) runtime.BuiltinCtx {
		if host != nil {
			ctx.Host = host
		}
		return ctx
	}
	in.RegisterNamespaced(LibraryName, "hasCapability", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("meta.hasCapability expects 1 argument (name), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.hasCapability: name must be string, got %s", args[0].Kind)
		}
		// An unknown name is a typo, not a capability this build lacks.
		if !capabilities.Known(args[0].Str()) {
			return runtime.Null(), fmt.Errorf("meta.hasCapability: unknown capability %q (known: %s)",
				args[0].Str(), strings.Join(capabilities.KnownNames(), ", "))
		}
		return runtime.BoolVal(capabilities.Has(args[0].Str())), nil
	})

	// Dynamic dispatch: invoke a top-level user method by a runtime string
	// name. The general form of what `testing.run` does for tests - a
	// dispatcher (the `jsonrpc` module) matches a wire method name to a handler
	// and calls it here. Unlike `testing.run`, it does not catch `exit`: dispatch
	// is transparent, so a runtime error or thrown Error propagates to the
	// caller (catchable with `try` / `catch`) and `exit` ends the program.
	in.RegisterNamespaced(LibraryName, "call", func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) < 1 {
			return runtime.Null(), fmt.Errorf("meta.call expects at least 1 argument (name[, args...]), got 0")
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.call: name must be string, got %s", args[0].Kind)
		}
		// Thread the caller's call-depth counter and global frame (ctx handles
		// both) so recursion that bounces through meta.call still trips the
		// catchable guard, and a meta.call inside a spawn body resolves against
		// that goroutine's snapshot rather than the live globals.
		if host != nil {
			return host.CallNamed(ctx, args[0].Str(), args[1:])
		}
		return ctx.CallByName(args[0].Str(), args[1:]...)
	})

	// meta.defined(name) reports whether a top-level user method exists, so a
	// dispatcher can validate a handler name at registration time.
	in.RegisterNamespaced(LibraryName, "defined", func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("meta.defined expects 1 argument (name), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.defined: name must be string, got %s", args[0].Kind)
		}
		return runtime.BoolVal(on(ctx).HasMethod(args[0].Str())), nil
	})

	// meta.callMain / meta.definedMain are the module-to-entry-program siblings
	// of call / defined: they resolve against the *entry program's* top-level
	// methods rather than the caller's. Modules run on isolated
	// sub-interpreters, so a framework module (like `web`) that dispatches to
	// handler methods defined in the program that imported it must reach across
	// that boundary - this is the one explicit way to do so. Called from the
	// entry program itself, `main` and the plain forms coincide (the entry
	// program is its own host).
	in.RegisterNamespaced(LibraryName, "callMain", func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) < 1 {
			return runtime.Null(), fmt.Errorf("meta.callMain expects at least 1 argument (name[, args...]), got 0")
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.callMain: name must be string, got %s", args[0].Kind)
		}
		// Thread the caller's call-depth counter (see meta.call) so a handler
		// dispatched into the host keeps accumulating depth on the caller's
		// goroutine-local counter and stays catchable under recursion.
		return on(ctx).CallHost(args[0].Str(), args[1:]...)
	})

	in.RegisterNamespaced(LibraryName, "definedMain", func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("meta.definedMain expects 1 argument (name), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.definedMain: name must be string, got %s", args[0].Kind)
		}
		return runtime.BoolVal(on(ctx).HostHasMethod(args[0].Str())), nil
	})

	// meta.signatureMain lets a dispatcher that takes names from outside accept
	// only the functions declared as handlers: callMain alone also reaches a
	// generic or variadic function that happens to take the arguments.
	in.RegisterNamespaced(LibraryName, "signatureMain", func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("meta.signatureMain expects 1 argument (name), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("meta.signatureMain: name must be string, got %s", args[0].Kind)
		}
		sig := on(ctx).HostMethodSig(args[0].Str())
		if sig == nil {
			return runtime.StringVal(""), nil
		}
		return runtime.StringVal(types.Type{Kind: types.TypeFunc, Sig: sig}.String()), nil
	})
}

// buildTag distinguishes which Go variant compiled the interpreter.
// TinyGo sets `runtime.Compiler` to `"tinygo"`; the standard `go`
// toolchain sets it to `"gc"`, which we normalise to `"go"` because
// it's the user-facing toolchain name even if `gc` is the internal
// compiler identifier. Any other value is passed through so future
// alternative compilers (gccgo, etc.) appear honestly.
func buildTag() string {
	switch goruntime.Compiler {
	case "tinygo":
		return "tinygo"
	case "gc":
		return "go"
	default:
		return goruntime.Compiler
	}
}
