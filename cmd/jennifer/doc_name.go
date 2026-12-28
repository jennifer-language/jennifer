// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"jennifer-lang.dev/jennifer/internal/version"
)

// `jennifer doc NAME` (M32.14): one symbol or one library's / module's
// surface, printed from the symbol index installed with the interpreter
// (symbols.json, scripts/gen-symbols.j).

// symIndexFormat is the symbols.json layout this reader understands
// (scripts/gen-symbols.j FORMAT).
const symIndexFormat = 1

type symIndex struct {
	Format  int         `json:"format"`
	Version string      `json:"version"`
	Sources []symSource `json:"sources"`
	Symbols []symSymbol `json:"symbols"`
}

type symSource struct {
	Source  string `json:"source"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
	Instead string `json:"instead"`
	Release string `json:"release"`
	Full    bool   `json:"full"`
	Note    string `json:"note"`
}

type symSymbol struct {
	Source    string      `json:"source"`
	Name      string      `json:"name"`
	Qualified string      `json:"qualified"`
	Kind      string      `json:"kind"`
	Signature []string    `json:"signature"`
	Summary   string      `json:"summary"`
	Doc       string      `json:"doc"`
	Status    string      `json:"status"`
	Instead   string      `json:"instead"`
	Release   string      `json:"release"`
	Since     string      `json:"since"`
	Params    []symParam  `json:"params"`
	Returns   symTyped    `json:"returns"`
	Throws    []symTyped  `json:"throws"`
	Examples  []string    `json:"examples"`
	Fields    []symParam  `json:"fields"`
	Changes   []symChange `json:"changes"`
}

type symParam struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     string `json:"default"`
	Optional    bool   `json:"optional"`
	Variadic    bool   `json:"variadic"`
}

type symTyped struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

type symChange struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Instead string `json:"instead"`
	Release string `json:"release"`
}

// defaultDocIndex is the index the packages install beside JENNIFER.md. A
// variable so tests can point it at a missing file.
var defaultDocIndex = func() string { return version.DocDir() + "/symbols.json" }

// docIndexCandidates lists where an index is looked for when --index is not
// given: beside the running binary (the Windows installer's layout, and
// `make build-go symbols` in a checkout), then the documentation directory.
var docIndexCandidates = func() []string {
	var out []string
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		out = append(out, filepath.Join(filepath.Dir(exe), "symbols.json"))
	}
	return append(out, defaultDocIndex())
}

// runDocName implements `jennifer doc [--index FILE] NAME`.
func runDocName(args []string, out, errw io.Writer) int {
	indexPath, name := "", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--index":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "jennifer doc: --index needs a FILE")
				return 2
			}
			i++
			indexPath = args[i]
		case strings.HasPrefix(a, "--index="):
			indexPath = strings.TrimPrefix(a, "--index=")
			if indexPath == "" {
				fmt.Fprintln(errw, "jennifer doc: --index needs a FILE")
				return 2
			}
		case strings.HasPrefix(a, "-"):
			docUsage(errw)
			return 2
		case name != "":
			docUsage(errw)
			return 2
		default:
			name = a
		}
	}
	if name == "" {
		docUsage(errw)
		return 2
	}
	idx, fallback, err := loadDocIndex(indexPath, errw)
	if err != nil {
		fmt.Fprintf(errw, "jennifer doc: %v\n", err)
		return 2
	}
	return docLookup(idx, fallback, name, out, errw)
}

// loadDocIndex reads the index at path, or the first one found where an
// index is installed. With none found it falls back to the library side of
// the live table (fallback names the paths looked at); a named --index that
// cannot be read is an error.
func loadDocIndex(path string, errw io.Writer) (*symIndex, string, error) {
	paths := []string{path}
	if path == "" {
		paths = docIndexCandidates()
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) && path == "" {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		var idx symIndex
		if err := json.Unmarshal(raw, &idx); err != nil {
			return nil, "", fmt.Errorf("%s: not a symbol index: %v", p, err)
		}
		if idx.Format != symIndexFormat {
			return nil, "", fmt.Errorf("%s: symbol index format %d, this interpreter reads %d", p, idx.Format, symIndexFormat)
		}
		if idx.Version != version.Version {
			fmt.Fprintf(errw, "jennifer doc: warning: %s is the index of %s, this interpreter is %s\n", p, idx.Version, version.Version)
		}
		return &idx, "", nil
	}
	d, err := buildDocDump()
	if err != nil {
		return nil, "", err
	}
	where := strings.Join(paths, " or ")
	fmt.Fprintf(errw, "jennifer doc: no symbol index at %s; using the interpreter's library table (no modules)\n", where)
	return indexFromDump(d), where, nil
}

// indexFromDump is the library side of an index, built from the live table:
// what `jennifer doc` knows without symbols.json.
func indexFromDump(d *docDump) *symIndex {
	idx := &symIndex{Format: symIndexFormat, Version: d.Version}
	for _, l := range d.Libraries {
		idx.Sources = append(idx.Sources, symSource{Source: "lib:" + l.Name, Kind: "library", Name: l.Name, Status: "current", Full: l.Full, Note: l.Note})
	}
	for _, b := range d.Builtins {
		idx.Symbols = append(idx.Symbols, symSymbol{Source: "lib:" + b.Lib, Name: b.Name, Qualified: b.Lib + "." + b.Name,
			Kind: "function", Signature: b.Signatures, Summary: b.Summary, Status: "current"})
	}
	for _, s := range d.Structs {
		sym := symSymbol{Source: "lib:" + s.Lib, Name: s.Name, Qualified: s.Lib + "." + s.Name, Kind: "struct", Status: "current"}
		if s.Object {
			sym.Kind = "type"
		}
		var parts []string
		for _, f := range s.Fields {
			sym.Fields = append(sym.Fields, symParam{Name: f.Name, Type: f.Type, Default: f.Default})
			p := f.Name + " as " + f.Type
			if f.Default != "" {
				p += " init " + f.Default
			}
			parts = append(parts, p)
		}
		switch {
		case s.Object:
			sym.Signature = []string{sym.Qualified}
		case len(parts) == 0:
			sym.Signature = []string{"def struct " + sym.Qualified + " {}"}
		default:
			sym.Signature = []string{"def struct " + sym.Qualified + " { " + strings.Join(parts, ", ") + " }"}
		}
		idx.Symbols = append(idx.Symbols, sym)
	}
	for _, c := range d.Constants {
		q := c.Lib + "." + c.Name
		idx.Symbols = append(idx.Symbols, symSymbol{Source: "lib:" + c.Lib, Name: c.Name, Qualified: q,
			Kind: "constant", Signature: []string{q + " as " + c.Type}, Status: "current"})
	}
	for _, r := range d.Deprecated {
		if r.Kind != "function" {
			continue
		}
		for i := range idx.Symbols {
			if idx.Symbols[i].Source == r.Source && idx.Symbols[i].Qualified == r.Name {
				idx.Symbols[i].Status, idx.Symbols[i].Instead, idx.Symbols[i].Release = "deprecated", r.Instead, r.Release
			}
		}
	}
	for _, r := range d.Removed {
		if r.Kind == "function" && strings.HasPrefix(r.Source, "lib:") {
			lib, name, _ := strings.Cut(r.Name, ".")
			idx.Symbols = append(idx.Symbols, symSymbol{Source: r.Source, Name: name, Qualified: lib + "." + name,
				Kind: "function", Status: "removed", Instead: r.Instead, Release: r.Release})
		}
	}
	return idx
}

// docLookup resolves name and prints what it names. An exact name wins (a
// current entry over a removed one of the same name); else a unique prefix
// among the current and deprecated names at the same level (a library or
// module for a bare name, a symbol for a qualified one). Ambiguous and
// unknown names exit 1, the first listing the candidates.
func docLookup(idx *symIndex, fallback, name string, out, errw io.Writer) int {
	srcs, syms := exactMatches(idx, name)
	if len(srcs)+len(syms) == 0 {
		var cands []string
		srcs, syms, cands = prefixMatches(idx, name)
		if len(cands) > 1 {
			fmt.Fprintf(errw, "jennifer doc: %s is ambiguous; it matches:\n", name)
			for _, c := range cands {
				fmt.Fprintf(errw, "  %s\n", c)
			}
			return 1
		}
	}
	if len(srcs)+len(syms) == 0 {
		if !strings.Contains(name, ".") {
			if named := symbolsNamed(idx, name); len(named) > 0 {
				fmt.Fprintf(errw, "jennifer doc: no library or module %s; symbols of that name:\n", name)
				for _, c := range named {
					fmt.Fprintf(errw, "  %s\n", c)
				}
				return 1
			}
		}
		fmt.Fprintf(errw, "jennifer doc: unknown name %s\n", name)
		if fallback != "" {
			fmt.Fprintf(errw, "jennifer doc: module symbols need the symbol index (looked for %s); pass --index FILE\n", fallback)
		}
		return 1
	}
	for i, s := range srcs {
		if i > 0 {
			fmt.Fprintln(out)
		}
		printSource(idx, s, out)
	}
	for i, s := range syms {
		if i > 0 || len(srcs) > 0 {
			fmt.Fprintln(out)
		}
		printSymbol(s, out)
	}
	return 0
}

func exactMatches(idx *symIndex, name string) ([]symSource, []symSymbol) {
	var srcs []symSource
	var syms []symSymbol
	for _, s := range idx.Sources {
		if s.Name == name {
			srcs = append(srcs, s)
		}
	}
	for _, s := range idx.Symbols {
		if s.Qualified == name {
			syms = append(syms, s)
		}
	}
	return preferLive(srcs, func(s symSource) string { return s.Status }),
		preferLive(syms, func(s symSymbol) string { return s.Status })
}

// preferLive drops removed entries when a live one of the same name exists
// (the `gpio` library and the removed `gpio` module).
func preferLive[T any](xs []T, status func(T) string) []T {
	var live []T
	for _, x := range xs {
		if status(x) != "removed" {
			live = append(live, x)
		}
	}
	if len(live) > 0 {
		return live
	}
	return xs
}

func prefixMatches(idx *symIndex, name string) ([]symSource, []symSymbol, []string) {
	var srcs []symSource
	var syms []symSymbol
	seen := map[string]bool{}
	var cands []string
	add := func(c string) {
		if !seen[c] {
			seen[c] = true
			cands = append(cands, c)
		}
	}
	if !strings.Contains(name, ".") {
		for _, s := range idx.Sources {
			if s.Status != "removed" && strings.HasPrefix(s.Name, name) {
				srcs = append(srcs, s)
				add(s.Name)
			}
		}
	} else {
		for _, s := range idx.Symbols {
			if s.Status != "removed" && strings.HasPrefix(s.Qualified, name) {
				syms = append(syms, s)
				add(s.Qualified)
			}
		}
	}
	sort.Strings(cands)
	return srcs, syms, cands
}

func symbolsNamed(idx *symIndex, name string) []string {
	var out []string
	for _, s := range idx.Symbols {
		if s.Status != "removed" && s.Name == name {
			out = append(out, s.Qualified)
		}
	}
	sort.Strings(out)
	return out
}

// printSource prints a library's or module's header, note and surface: one
// line per symbol (one per call shape for a function), then its deprecated
// and removed names.
func printSource(idx *symIndex, s symSource, out io.Writer) {
	head := s.Name + " (" + s.Kind
	if s.Full {
		head += ", default binary only"
	}
	head += ")"
	if s.Summary != "" {
		head += " - " + s.Summary
	}
	fmt.Fprintln(out, head)
	if s.Status != "current" {
		fmt.Fprintln(out, statusLine(s.Status, s.Instead, s.Release))
	}
	if s.Note != "" {
		fmt.Fprintln(out, s.Note)
	}
	var deprecated, removed []string
	first := true
	for _, sym := range idx.Symbols {
		if sym.Source != s.Source {
			continue
		}
		switch sym.Status {
		case "deprecated":
			deprecated = append(deprecated, sym.Name)
			continue
		case "removed":
			removed = append(removed, sym.Name)
			continue
		}
		if first {
			fmt.Fprintln(out)
			first = false
		}
		lines := surfaceLines(sym)
		for i, l := range lines {
			if i == 0 && sym.Summary != "" {
				l += "  -- " + sym.Summary
			}
			fmt.Fprintln(out, l)
		}
	}
	if len(deprecated)+len(removed) > 0 {
		fmt.Fprintln(out)
	}
	if len(deprecated) > 0 {
		fmt.Fprintf(out, "deprecated: %s\n", strings.Join(deprecated, " "))
	}
	if len(removed) > 0 {
		fmt.Fprintf(out, "removed: %s\n", strings.Join(removed, " "))
	}
}

// surfaceLines is a symbol's line(s) in a surface listing.
func surfaceLines(s symSymbol) []string {
	switch s.Kind {
	case "function":
		if len(s.Signature) > 0 {
			return s.Signature
		}
	case "struct":
		return []string{"def struct " + s.Qualified}
	case "type":
		return []string{"type " + s.Qualified}
	}
	if len(s.Signature) > 0 {
		return s.Signature[:1]
	}
	return []string{s.Qualified}
}

func statusLine(status, instead, release string) string {
	l := status
	if release != "" {
		if status == "removed" {
			l += " in " + release
		} else {
			l += ", removed in " + release
		}
	}
	if instead != "" {
		l += "; instead: " + instead
	}
	return l
}

// printSymbol prints everything the index holds on one symbol.
func printSymbol(s symSymbol, out io.Writer) {
	if len(s.Signature) == 0 {
		fmt.Fprintln(out, s.Qualified)
	}
	for _, l := range s.Signature {
		fmt.Fprintln(out, l)
	}
	if s.Status != "current" && s.Status != "" {
		fmt.Fprintln(out, statusLine(s.Status, s.Instead, s.Release))
	}
	if s.Summary != "" {
		fmt.Fprintf(out, "\n%s\n", s.Summary)
	}
	if s.Doc != "" {
		fmt.Fprintf(out, "\n%s\n", s.Doc)
	}
	if len(s.Params) > 0 {
		fmt.Fprintln(out, "\nParameters:")
		for _, p := range s.Params {
			fmt.Fprintln(out, "  "+paramLine(p))
		}
	}
	if s.Returns.Type != "" {
		fmt.Fprintln(out, "\nReturns: "+typedLine(s.Returns))
	}
	if len(s.Throws) > 0 {
		fmt.Fprintln(out, "\nThrows:")
		for _, t := range s.Throws {
			fmt.Fprintln(out, "  "+typedLine(t))
		}
	}
	if len(s.Fields) > 0 && s.Kind == "struct" {
		fmt.Fprintln(out, "\nFields:")
		for _, f := range s.Fields {
			fmt.Fprintln(out, "  "+paramLine(f))
		}
	}
	for _, c := range s.Changes {
		fmt.Fprintf(out, "\n%s: %s\n", c.Name, statusLine(c.Status, c.Instead, c.Release))
	}
	for i, ex := range s.Examples {
		if i == 0 {
			fmt.Fprintln(out, "\nExamples:")
		} else {
			fmt.Fprintln(out)
		}
		for _, l := range strings.Split(ex, "\n") {
			fmt.Fprintln(out, strings.TrimRight("  "+l, " "))
		}
	}
	if s.Since != "" {
		fmt.Fprintf(out, "\nSince %s.\n", s.Since)
	}
}

func paramLine(p symParam) string {
	l := p.Name
	if p.Variadic {
		l = "..." + l
	}
	if p.Optional {
		l += "?"
	}
	l += " as " + p.Type
	if p.Default != "" {
		l += " init " + p.Default
	}
	if p.Description != "" {
		l += " - " + p.Description
	}
	return l
}

func typedLine(t symTyped) string {
	if t.Description == "" {
		return t.Type
	}
	return t.Type + " - " + t.Description
}
