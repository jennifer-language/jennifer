// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// mapsGetValType returns V for a `maps.get(m, key, fallback)` call whose map
// argument certainly is a `map of K to V`. The libsig table has no type
// variables, so this one relation (the fallback and the result are the map's
// value type) is spelled out here: L110 checks the fallback against V and the
// typer gives the call the type V.
func (t *typer) mapsGetValType(call *parser.QualifiedCallExpr, resolve func(string) *binding) (types.Type, bool) {
	if call.Callee != "get" || len(call.Args) != 3 {
		return types.Type{}, false
	}
	if lib, ok := t.libCall(call.Prefix); !ok || lib != "maps" {
		return types.Type{}, false
	}
	mt, ok := t.typeOf(call.Args[0], resolve)
	if !ok || mt.Kind != types.TypeMap || mt.ValType == nil || !known(*mt.ValType) {
		return types.Type{}, false
	}
	return *mt.ValType, true
}

// checkMapsGet reports a `maps.get` fallback that certainly is not the map's
// value type (L110); the runtime refuses it the same way.
func (t *typer) checkMapsGet(call *parser.QualifiedCallExpr, name string, resolve func(string) *binding) {
	if vt, ok := t.mapsGetValType(call, resolve); ok {
		t.reportArg(call.Args[2], 2, name, vt, false, resolve)
	}
}
