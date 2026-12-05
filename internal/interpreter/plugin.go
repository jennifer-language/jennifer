// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"errors"

	"jennifer-lang.dev/jennifer/internal/runtime"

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

// pluginLoadError classifies a failed load as kind "plugin", keeping the
// position (in the plugin's file) and message. A generic kind, a thrown
// struct of one, and `exit` are returned unchanged.
func pluginLoadError(err error) error {
	switch e := err.(type) {
	case *runtime.ExitSignal:
		return err
	case *runtime.RuntimeError:
		if pluginPassKinds[e.Kind] {
			return err
		}
		c := *e
		c.Kind = "plugin"
		return &c
	case *runtime.ErrorSignal:
		kind, msg := "", err.Error()
		if e.Value.Kind == runtime.KindStruct {
			for _, f := range e.Value.Fields() {
				switch {
				case f.Name == "kind" && f.Value.Kind == runtime.KindString:
					kind = f.Value.Str()
				case f.Name == "message" && f.Value.Kind == runtime.KindString:
					msg = f.Value.Str()
				}
			}
		}
		if pluginPassKinds[kind] {
			return err
		}
		return &runtime.RuntimeError{Kind: "plugin", Msg: msg, File: e.File, Line: e.Line, Col: e.Col}
	}
	var kinded interface{ ErrorKind() string }
	if errors.As(err, &kinded) && pluginPassKinds[kinded.ErrorKind()] {
		return err
	}
	return &runtime.RuntimeError{Kind: "plugin", Msg: err.Error()}
}
