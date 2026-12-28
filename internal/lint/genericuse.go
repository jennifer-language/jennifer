// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import "jennifer-lang.dev/jennifer/internal/parser"

// checkGenericUse reports (L126) what the interpreter refuses about generic
// functions at load (parser.CheckGenerics, the same walk and messages).
func checkGenericUse(c *checkCtx) {
	known := map[string]bool{"Error": true}
	for _, sd := range c.prog.Structs {
		known[sd.Name] = true
	}
	for _, ed := range c.prog.Enums {
		known[ed.Name] = true
	}
	for _, n := range c.cfg.UnitTypes {
		known[n] = true
	}
	methods := map[string]*parser.MethodDef{}
	for _, m := range c.prog.Methods {
		methods[m.Name] = m
	}
	libs := map[string]bool{}
	for _, im := range c.prog.Imports {
		if im.AsName != "" {
			libs[im.AsName] = true
		} else {
			libs[im.Name] = true
		}
	}
	lookup := func(prefix, name string) (*parser.MethodDef, bool) {
		if prefix == "" {
			return methods[name], false
		}
		if mod := c.cfg.Modules[prefix]; mod != nil {
			return exportedMethod(mod, name), false
		}
		return nil, libs[prefix]
	}
	for _, f := range parser.CheckGenerics(c.prog, func(n string) bool { return known[n] }, lookup) {
		c.reportAt("L126", f.File, f.Line, f.Col, f.Msg)
	}
}
