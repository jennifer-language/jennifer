// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint

import (
	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// FixSites finds what `jennifer fix` rewrites (M31.12): the qualified calls,
// functions named as values, struct-literal fields and field accesses that a rule of internal/fix
// matches, resolved as L301 resolves them (a `use ... as` alias names its
// library, an `import` prefix its module, a bundled module only when the
// import found the system module dir's copy, an access's struct through the
// typer). cfg is the Config lint would check prog with. The sites come in
// source order of the walk; a site inside a string interpolation is marked.
func FixSites(prog *parser.Program, cfg Config) []fix.Site {
	c := &checkCtx{prog: prog, cfg: cfg}
	stems := bundledStems(c)
	var sites []fix.Site
	var interps []parser.Node
	typedWalk(c, nil, func(t *typer, e parser.Expr, resolve func(string) *binding) {
		switch n := e.(type) {
		case *parser.InterpStringExpr:
			interps = append(interps, n)
		case *parser.QualifiedCallExpr:
			var r *fix.Rule
			if c.cfg.Modules[n.Prefix] != nil {
				if stem, ok := stems[n.Prefix]; ok {
					r = fix.CallRule("", stem, n.Callee, len(n.Args))
				}
			} else if lib, ok := t.libCall(n.Prefix); ok {
				r = libCallRule(t, lib, n, resolve)
			}
			if r != nil {
				sites = append(sites, fix.Site{Rule: r, Prefix: n.Prefix, Call: n})
			}
		case *parser.QualifiedConstRefExpr:
			if r := fixRefRule(c, t, stems, n); r != nil {
				sites = append(sites, fix.Site{Rule: r, Prefix: n.Prefix, Ref: n})
			}
		case *parser.StructLit:
			if n.NS == "" || n.Enum != "" {
				return
			}
			stem, ok := stems[n.NS]
			if !ok {
				return
			}
			for i, f := range n.Fields {
				if r := fix.FieldRule(stem, n.Name, f.Name); r != nil {
					sites = append(sites, fix.Site{Rule: r, Prefix: n.NS, Lit: n, Field: i})
				}
			}
		case *parser.FieldAccessExpr:
			st, ok := t.typeOf(n.Target, resolve)
			if !ok || st.Kind != types.TypeStruct || st.StructNS == "" {
				return
			}
			stem, ok := stems[st.StructNS]
			if !ok {
				return
			}
			if r := fix.FieldRule(stem, st.StructName, n.Field); r != nil {
				sites = append(sites, fix.Site{Rule: r, Prefix: st.StructNS, Access: n})
			}
		}
	})
	// A function parameter that shares a global's name is renamed (M32.25).
	for _, sp := range shadowingParams(prog) {
		sites = append(sites, fix.Site{Rule: fix.ShadowingParam, Method: sp.Method, Param: sp.Index})
	}
	whens := whenValues(prog)
	for i := range sites {
		sites[i].InString = withinAny(sites[i].Node(), interps)
		sites[i].InWhen = withinAny(sites[i].Node(), whens)
	}
	return sites
}

func withinAny(n parser.Node, outers []parser.Node) bool {
	for _, o := range outers {
		if within(n, o) {
			return true
		}
	}
	return false
}

// within reports whether n lies inside the source range of outer.
func within(n, outer parser.Node) bool {
	if n.Filename() != outer.Filename() {
		return false
	}
	nl, nc := n.Start()
	ol, oc := outer.Start()
	el, ec := outer.End()
	after := nl > ol || (nl == ol && nc >= oc)
	before := nl < el || (nl == el && nc < ec)
	return after && before
}
