// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/stdlib"
	"jennifer-lang.dev/jennifer/internal/types"
	"jennifer-lang.dev/jennifer/internal/version"
)

// docFormat is the version of `jennifer doc --json`'s layout. A reader
// (scripts/gen-symbols.j) refuses any other; a change that drops or renames a
// field, or changes a field's meaning, takes the next number.
const docFormat = 1

// docDump is the library side of the symbol index (M31.21): what the
// interpreter registers, described from internal/libsig.
type docDump struct {
	Format     int           `json:"format"`
	Version    string        `json:"version"`
	Libraries  []docLibrary  `json:"libraries"`
	Builtins   []docBuiltin  `json:"builtins"`
	Constants  []docConstant `json:"constants"`
	Structs    []docStruct   `json:"structs"`
	Deprecated []docRetired  `json:"deprecated"`
	Removed    []docRetired  `json:"removed"`
}

// docLibrary is one library's own entry (M32.14): Full is its libsig `--
// full` marker (default binary only), Note its `-- note:` text.
type docLibrary struct {
	Name string `json:"name"`
	Full bool   `json:"full"`
	Note string `json:"note"`
}

type docBuiltin struct {
	Lib        string   `json:"lib"`
	Name       string   `json:"name"`
	Signatures []string `json:"signatures"`
	Summary    string   `json:"summary"`
}

type docConstant struct {
	Lib  string `json:"lib"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type docStruct struct {
	Lib  string `json:"lib"`
	Name string `json:"name"`
	// Object marks an opaque library type (json.Value): no fields, values
	// reached only through the library's builtins.
	Object bool       `json:"object"`
	Fields []docField `json:"fields"`
}

type docField struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default,omitempty"` // the declared default as source (M32.12)
}

// docRetired is a deprecated or removed name. Kind is "function" (a builtin
// or a module function), "module" (a bundled module), "field" (a field of a
// module struct) or "shape" (one call shape of a function that stays); Name
// is qualified (`strings.substring`, `websocket.Options.caCert`,
// `net.readAll/2`). Source is `lib:<lib>` or `module:<module>`. Release is
// the release that removes it (deprecated) or removed it (removed).
type docRetired struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Instead string `json:"instead"`
	Release string `json:"release"`
}

// runDoc implements `jennifer doc --json` and `jennifer doc [--index FILE]
// NAME` (doc_name.go).
func runDoc(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		docUsage(os.Stdout)
		return 0
	}
	if len(args) == 1 && args[0] == "--json" {
		return runDocJSON()
	}
	return runDocName(args, stdout, os.Stderr)
}

func runDocJSON() int {
	dump, err := buildDocDump()
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer doc: %v\n", err)
		return 2
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(dump); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer doc: %v\n", err)
		return 2
	}
	return 0
}

// docUsage prints `jennifer doc`'s usage to w.
func docUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer doc [--index FILE] NAME")
	fmt.Fprintln(w, "       jennifer doc --json")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "NAME is a library or module (`csv`: its surface, one line per symbol) or a")
	fmt.Fprintln(w, "symbol (`strings.split`: its signatures, summary, parameters, result, errors,")
	fmt.Fprintln(w, "fields and examples). A name matches exactly, else by a unique prefix;")
	fmt.Fprintln(w, "otherwise the candidates are listed and the exit status is 1.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "The symbol index (symbols.json) is read from --index FILE, else from beside")
	fmt.Fprintf(w, "the jennifer binary, else from %s. Without one only the\n", defaultDocIndex())
	fmt.Fprintln(w, "library builtins are known (from the interpreter's own table); module symbols")
	fmt.Fprintln(w, "need the index.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "--json prints the library side of the symbol index as JSON: every library")
	fmt.Fprintln(w, "with its note, every builtin with its signatures and summary, the constants,")
	fmt.Fprintln(w, "the structs, and the deprecated and removed names.")
}

// buildDocDump collects the dump from a fresh interpreter with every library
// installed. A builtin the signature table does not describe is an error, not
// an entry without a signature: the coverage test keeps the two in step.
func buildDocDump() (*docDump, error) {
	if errs := libsig.Errors(); len(errs) > 0 {
		return nil, errs[0]
	}
	in := interpreter.New()
	stdlib.InstallAll(in)
	d := &docDump{Format: docFormat, Version: version.Version, Libraries: []docLibrary{},
		Builtins: []docBuiltin{}, Constants: []docConstant{}, Structs: []docStruct{},
		Deprecated: []docRetired{}, Removed: []docRetired{}}
	for _, lib := range libsig.Libraries() {
		d.Libraries = append(d.Libraries, docLibrary{Name: lib, Full: libsig.Full(lib), Note: libsig.Note(lib)})
	}
	for k := range in.NSBuiltins {
		sigs := libsig.Lookup(k.NS, k.Name)
		summary := libsig.Summary(k.NS, k.Name)
		if len(sigs) == 0 || summary == "" {
			return nil, fmt.Errorf("%s.%s has no signature or summary in internal/libsig", k.NS, k.Name)
		}
		b := docBuiltin{Lib: k.NS, Name: k.Name, Summary: summary}
		for _, s := range sigs {
			b.Signatures = append(b.Signatures, k.NS+"."+s.Text)
		}
		d.Builtins = append(d.Builtins, b)
	}
	sort.Slice(d.Builtins, func(a, b int) bool {
		return qualLess(d.Builtins[a].Lib, d.Builtins[a].Name, d.Builtins[b].Lib, d.Builtins[b].Name)
	})
	for k, v := range in.NSConstants {
		d.Constants = append(d.Constants, docConstant{Lib: k.NS, Name: k.Name, Type: valueType(v)})
	}
	sort.Slice(d.Constants, func(a, b int) bool {
		return qualLess(d.Constants[a].Lib, d.Constants[a].Name, d.Constants[b].Lib, d.Constants[b].Name)
	})
	for k, def := range in.NSStructs {
		s := docStruct{Lib: k.NS, Name: k.Name, Object: in.IsObjectType(k.NS, k.Name), Fields: []docField{}}
		for _, f := range def.Fields {
			s.Fields = append(s.Fields, docField{Name: f.Name, Type: docTypeText(f.Type), Default: f.DefaultText})
		}
		d.Structs = append(d.Structs, s)
	}
	sort.Slice(d.Structs, func(a, b int) bool {
		return qualLess(d.Structs[a].Lib, d.Structs[a].Name, d.Structs[b].Lib, d.Structs[b].Name)
	})
	for _, q := range libsig.DeprecatedNames() {
		lib, name, _ := strings.Cut(q, ".")
		dep, _ := libsig.Deprecated(lib, name)
		d.Deprecated = append(d.Deprecated, docRetired{Source: "lib:" + lib, Name: q, Kind: "function", Instead: dep.Instead, Release: dep.Removed})
	}
	for _, q := range libsig.RemovedNames() {
		lib, name, _ := strings.Cut(q, ".")
		r, _ := libsig.Removed(lib, name)
		d.Removed = append(d.Removed, docRetired{Source: "lib:" + lib, Name: q, Kind: "function", Instead: r.Instead, Release: r.Release})
	}
	for _, m := range libsig.RemovedModules() {
		r, _ := libsig.RemovedModule(m)
		d.Removed = append(d.Removed, docRetired{Source: "module:" + m, Name: m, Kind: "module", Instead: r.Instead, Release: r.Release})
	}
	for _, q := range libsig.RemovedModuleFuncs() {
		mod, name, _ := strings.Cut(q, ".")
		r, _ := libsig.RemovedModuleFunc(mod, name)
		d.Removed = append(d.Removed, docRetired{Source: "module:" + mod, Name: q, Kind: "function", Instead: r.Instead, Release: r.Release})
	}
	// The `jennifer fix` rule table: renamed or reshaped functions and
	// struct fields, deprecated until their release removes them.
	for _, r := range fix.Rules {
		source, ns := "lib:"+r.Lib, r.Lib
		if r.Lib == "" {
			source, ns = "module:"+r.Module, r.Module
		}
		kind := "function"
		switch {
		case r.Field != "":
			kind = "field"
		case r.Shape:
			kind = "shape"
		}
		e := docRetired{Source: source, Name: r.ID(), Kind: kind, Instead: strings.ReplaceAll(r.To, "{p}", ns), Release: r.Removed}
		if r.Gone() {
			d.Removed = append(d.Removed, e)
		} else {
			d.Deprecated = append(d.Deprecated, e)
		}
	}
	retiredLess := func(xs []docRetired) func(a, b int) bool {
		return func(a, b int) bool {
			if xs[a].Source != xs[b].Source {
				return xs[a].Source < xs[b].Source
			}
			return xs[a].Name < xs[b].Name
		}
	}
	sort.SliceStable(d.Deprecated, retiredLess(d.Deprecated))
	sort.SliceStable(d.Removed, retiredLess(d.Removed))
	return d, nil
}

func qualLess(lib1, name1, lib2, name2 string) bool {
	if lib1 != lib2 {
		return lib1 < lib2
	}
	return name1 < name2
}

// docTypeText renders a declared type in Jennifer's syntax, `any` for an open
// element.
func docTypeText(t types.Type) string {
	return strings.ReplaceAll(t.String(), "<?>", "any")
}

// valueType names the type of a registered constant's value.
func valueType(v runtime.Value) string {
	switch v.Kind {
	case runtime.KindList:
		if et := v.ElemTyp(); et != nil {
			return "list of " + docTypeText(*et)
		}
		return "list of " + commonType(v.List())
	case runtime.KindMap:
		if kt, vt := v.KeyTyp(), v.ValTyp(); kt != nil && vt != nil {
			return "map of " + docTypeText(*kt) + " to " + docTypeText(*vt)
		}
		var keys, vals []runtime.Value
		for _, e := range v.Map() {
			keys, vals = append(keys, e.Key), append(vals, e.Value)
		}
		return "map of " + commonType(keys) + " to " + commonType(vals)
	case runtime.KindStruct, runtime.KindObject:
		if ns := v.StructNS(); ns != "" {
			return ns + "." + v.StructName()
		}
		return v.StructName()
	}
	return v.Kind.String()
}

// commonType is the one type every element shares, or `any`.
func commonType(xs []runtime.Value) string {
	if len(xs) == 0 {
		return "any"
	}
	t := valueType(xs[0])
	for _, x := range xs[1:] {
		if valueType(x) != t {
			return "any"
		}
	}
	return t
}
