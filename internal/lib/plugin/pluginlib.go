// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package pluginlib implements Jennifer's `plugin` library (M30.16): load a
// `.j` module from a path computed at run time and reach its exports by name.
//
// A plugin is an ordinary module. plugin.load resolves the path as an `import`
// in the calling file would (`./` and `../` from that file's directory, an
// absolute path, a bare name on the module search path, `@scope/package`
// under the vendor root), checks its version / capability pragmas, and runs
// its constant initialisers once; the run's module cache makes every later
// load of the same file return the same module. There is no unload.
//
// The handle is a plain struct, plugin.Module{name, path}: the module's file
// stem and canonical path, the key into the run's module cache. It crosses a
// spawn or a module boundary like any value and is valid in every task.
package pluginlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// LibraryName is the name programs `use` and the namespace prefix.
const LibraryName = "plugin"

// Install registers the plugin library.
func Install(in *interpreter.Interpreter) {
	in.RegisterNamespacedStruct(LibraryName, "Module", []parser.StructField{
		{Name: "name", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "path", Type: parser.PrimitiveType(parser.TypeString)},
	})
	in.RegisterNamespaced(LibraryName, "load", loadFn)
	in.RegisterNamespaced(LibraryName, "function", functionFn)
	in.RegisterNamespaced(LibraryName, "call", callFn)
	in.RegisterNamespaced(LibraryName, "constant", constantFn)
	in.RegisterNamespaced(LibraryName, "has", hasFn)
	in.RegisterNamespaced(LibraryName, "exports", exportsFn)
}

func makeModule(name, path string) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "Module", []interpreter.StructField{
		{Name: "name", Value: interpreter.StringVal(name)},
		{Name: "path", Value: interpreter.StringVal(path)},
	})
}

// handle reads a plugin.Module argument.
func handle(fn string, v interpreter.Value) (name, path string, err error) {
	if v.Kind != interpreter.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Module" {
		return "", "", fmt.Errorf("%s: argument 1 must be plugin.Module, got %s", fn, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Value.Kind != interpreter.KindString {
			continue
		}
		switch f.Name {
		case "name":
			name = f.Value.Str()
		case "path":
			path = f.Value.Str()
		}
	}
	return name, path, nil
}

// nameArg checks the export-name argument at index idx.
func nameArg(fn string, args []interpreter.Value, idx int) (string, error) {
	if args[idx].Kind != interpreter.KindString {
		return "", fmt.Errorf("%s: argument %d (name) must be string, got %s", fn, idx+1, args[idx].Kind)
	}
	return args[idx].Str(), nil
}

// plugin.load(path) -> plugin.Module
func loadFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("plugin.load expects 1 argument (path), got %d", len(args))
	}
	if args[0].Kind != interpreter.KindString {
		return interpreter.Null(), fmt.Errorf("plugin.load: path must be string, got %s", args[0].Kind)
	}
	path, ns, err := ctx.LoadPlugin(args[0].Str())
	if err != nil {
		return interpreter.Null(), err
	}
	return makeModule(ns, path), nil
}

// plugin.function(m, name) -> func
func functionFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "plugin.function"
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("%s expects 2 arguments (module, name), got %d", fn, len(args))
	}
	ns, path, err := handle(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := nameArg(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	return ctx.PluginFunction(fn, path, ns, name)
}

// plugin.call(m, name, args...) -> the function's result
func callFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "plugin.call"
	if len(args) < 2 {
		return interpreter.Null(), fmt.Errorf("%s expects at least 2 arguments (module, name[, args...]), got %d", fn, len(args))
	}
	ns, path, err := handle(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := nameArg(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	f, err := ctx.PluginFunction(fn, path, ns, name)
	if err != nil {
		return interpreter.Null(), err
	}
	return ctx.Invoke(f, args[2:]...)
}

// plugin.constant(m, name) -> the constant's value
func constantFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "plugin.constant"
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("%s expects 2 arguments (module, name), got %d", fn, len(args))
	}
	ns, path, err := handle(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := nameArg(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	return ctx.PluginConstant(fn, path, ns, name)
}

// plugin.has(m, name) -> bool: name is one of the module's exports.
func hasFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "plugin.has"
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("%s expects 2 arguments (module, name), got %d", fn, len(args))
	}
	ns, path, err := handle(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	name, err := nameArg(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	names, err := ctx.PluginExports(fn, path, ns)
	if err != nil {
		return interpreter.Null(), err
	}
	for _, n := range names {
		if n == name {
			return interpreter.BoolVal(true), nil
		}
	}
	return interpreter.BoolVal(false), nil
}

// plugin.exports(m) -> list of string, sorted
func exportsFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "plugin.exports"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (module), got %d", fn, len(args))
	}
	ns, path, err := handle(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	names, err := ctx.PluginExports(fn, path, ns)
	if err != nil {
		return interpreter.Null(), err
	}
	out := make([]interpreter.Value, len(names))
	for i, n := range names {
		out[i] = interpreter.StringVal(n)
	}
	return interpreter.ListVal(parser.PrimitiveType(parser.TypeString), out), nil
}
