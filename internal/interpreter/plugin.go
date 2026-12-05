// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"errors"
	"fmt"
	"sort"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// The runtime module loader behind the `plugin` library (M30.16). A plugin is
// an ordinary module loaded through loadModule from a path computed at run
// time: the same resolution (`./`, `../`, absolute, search path, `@vendor`),
// the same version / capability pragma gates, the same run-once cache. The
// importer binds no alias, so the program reaches the module's exports by name
// only (plugin.function / call / constant); its struct values keep the
// module's (stem, path) identity as they do across a static import.

// pluginNode positions a loader error that has no source node (a resolution
// or cycle error): left empty, the builtin call site fills it in.
type pluginNode struct{ parser.Stmt }

func (pluginNode) Pos() (int, int)  { return 0, 0 }
func (pluginNode) Filename() string { return "" }

// pluginPassKinds are the generic kinds a failed load passes on unchanged
// instead of reporting it as kind "plugin".
var pluginPassKinds = map[string]bool{"limit": true, "timeout": true, "closed": true, "cancelled": true, "net": true}

// LoadPlugin loads the module at path (resolved like an `import` written in
// the calling file) and runs its constant initialisers once, returning its
// canonical path and namespace (file stem). A second load of the same file
// returns the cached module, also when it was imported statically. Any failure
// to load is kind "plugin" (generic kinds and `exit` pass through).
func (c BuiltinCtx) LoadPlugin(path string) (canonical, ns string, err error) {
	if c.interp == nil || c.interp.modReg == nil {
		return "", "", KindedError("plugin", "plugin.load: module loading is not enabled in this context (run a program file)")
	}
	if c.Depth != nil && c.Depth.moduleInit {
		return "", "", fmt.Errorf("plugin.load: cannot load a module while a module initialises (called from a module constant)")
	}
	reg := c.interp.modReg
	reg.loadMu.Lock()
	defer reg.loadMu.Unlock()
	m, err := c.interp.loadModuleLocked(path, pluginNode{})
	if err != nil {
		return "", "", pluginLoadError(err)
	}
	return m.path, m.ns, nil
}

// pluginLoadError classifies a failed load as kind "plugin", keeping the
// position (in the plugin's file) and message. A generic kind, a thrown
// struct of one, and `exit` are returned unchanged.
func pluginLoadError(err error) error {
	switch e := err.(type) {
	case *ExitSignal:
		return err
	case *runtimeError:
		if pluginPassKinds[e.Kind] {
			return err
		}
		c := *e
		c.Kind = "plugin"
		return &c
	case *ErrorSignal:
		kind, msg := "", err.Error()
		if e.Value.Kind == KindStruct {
			for _, f := range e.Value.Fields() {
				switch {
				case f.Name == "kind" && f.Value.Kind == KindString:
					kind = f.Value.Str()
				case f.Name == "message" && f.Value.Kind == KindString:
					msg = f.Value.Str()
				}
			}
		}
		if pluginPassKinds[kind] {
			return err
		}
		return &runtimeError{Kind: "plugin", Msg: msg, File: e.File, Line: e.Line, Col: e.Col}
	}
	var kinded interface{ ErrorKind() string }
	if errors.As(err, &kinded) && pluginPassKinds[kinded.ErrorKind()] {
		return err
	}
	return &runtimeError{Kind: "plugin", Msg: err.Error()}
}

// pluginModule returns the loaded module with canonical path and namespace ns.
func (c BuiltinCtx) pluginModule(fn, canonical, ns string) (*loadedModule, error) {
	if c.interp == nil || c.interp.modReg == nil {
		return nil, fmt.Errorf("%s: module loading is not enabled in this context", fn)
	}
	reg := c.interp.modReg
	reg.cacheMu.RLock()
	m, ok := reg.cache[canonical]
	reg.cacheMu.RUnlock()
	if !ok || m.ns != ns {
		return nil, fmt.Errorf("%s: no module is loaded from %q (a plugin.Module comes from plugin.load)", fn, canonical)
	}
	return m, nil
}

// PluginExports lists the names the module exports (functions, constants,
// structs, enums), sorted.
func (c BuiltinCtx) PluginExports(fn, canonical, ns string) ([]string, error) {
	m, err := c.pluginModule(fn, canonical, ns)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(m.exports))
	for name := range m.exports {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// PluginFunction returns the module's exported function name as a func value
// that runs in the module, as `alias.name` without `(` does (M30.20).
func (c BuiltinCtx) PluginFunction(fn, canonical, ns, name string) (Value, error) {
	m, err := c.pluginModule(fn, canonical, ns)
	if err != nil {
		return Value{}, err
	}
	md, ok := m.interp.methods[name]
	if !ok || !m.exports[name] {
		if m.exports[name] {
			return Value{}, fmt.Errorf("%s: %q in module %q is not a function", fn, name, m.ns)
		}
		return Value{}, fmt.Errorf("%s: module %q exports no function %q", fn, m.ns, name)
	}
	return FuncValIn(md, m.interp), nil
}

// PluginConstant reads the module's exported constant name.
func (c BuiltinCtx) PluginConstant(fn, canonical, ns, name string) (Value, error) {
	m, err := c.pluginModule(fn, canonical, ns)
	if err != nil {
		return Value{}, err
	}
	if m.exports[name] {
		if b, gerr := m.interp.global.GetBinding(name); gerr == nil && b.IsConst {
			return b.Value, nil
		}
		return Value{}, fmt.Errorf("%s: %q in module %q is not a constant", fn, name, m.ns)
	}
	return Value{}, fmt.Errorf("%s: module %q exports no constant %q", fn, m.ns, name)
}
