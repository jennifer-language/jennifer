// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// The library dump lists every installed builtin with its signatures and
// summary, every constant and every struct, once each.
func TestDocDumpCoversInstalled(t *testing.T) {
	d, err := buildDocDump()
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != docFormat {
		t.Errorf("format %d, want %d", d.Format, docFormat)
	}
	in := interpreter.New()
	stdlib.InstallAll(in)
	builtins := map[string]docBuiltin{}
	for _, b := range d.Builtins {
		q := b.Lib + "." + b.Name
		if _, dup := builtins[q]; dup {
			t.Errorf("%s listed twice", q)
		}
		builtins[q] = b
	}
	for k := range in.NSBuiltins {
		b, ok := builtins[k.NS+"."+k.Name]
		if !ok {
			t.Errorf("builtin %s.%s missing", k.NS, k.Name)
			continue
		}
		if b.Summary == "" || len(b.Signatures) == 0 {
			t.Errorf("builtin %s.%s: no summary or signature", k.NS, k.Name)
		}
		for _, s := range b.Signatures {
			if !strings.HasPrefix(s, k.NS+"."+k.Name+"(") {
				t.Errorf("builtin %s.%s: signature %q", k.NS, k.Name, s)
			}
		}
	}
	if len(builtins) != len(in.NSBuiltins) {
		t.Errorf("%d builtins listed, %d installed", len(builtins), len(in.NSBuiltins))
	}
	if len(d.Constants) != len(in.NSConstants) || len(d.Structs) != len(in.NSStructs) {
		t.Errorf("%d constants and %d structs listed, %d and %d installed",
			len(d.Constants), len(d.Structs), len(in.NSConstants), len(in.NSStructs))
	}
	for _, c := range d.Constants {
		if c.Type == "" || strings.Contains(c.Type, "?") {
			t.Errorf("constant %s.%s: type %q", c.Lib, c.Name, c.Type)
		}
	}
	for _, r := range append(append([]docRetired{}, d.Deprecated...), d.Removed...) {
		if r.Instead == "" || r.Release == "" || r.Source == "" {
			t.Errorf("retired %s: %+v", r.Name, r)
		}
	}
}

// -h and --help print the usage and exit 0, as every subcommand's do.
func TestDocHelpExitsZero(t *testing.T) {
	for _, a := range []string{"-h", "--help"} {
		if code := runDoc([]string{a}); code != 0 {
			t.Errorf("runDoc(%q) = %d, want 0", a, code)
		}
	}
}

func TestDocRefusesOtherArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"--text"}, {"--json", "x"}} {
		if code := runDoc(args); code != 2 {
			t.Errorf("runDoc(%q) = %d, want 2", args, code)
		}
	}
}

// symbolIndex is the part of symbols.json the tests read.
type symbolIndex struct {
	Format  int    `json:"format"`
	Version string `json:"version"`
	Sources []struct {
		Source string `json:"source"`
		Status string `json:"status"`
	} `json:"sources"`
	Symbols []struct {
		Source    string   `json:"source"`
		Qualified string   `json:"qualified"`
		Kind      string   `json:"kind"`
		Signature []string `json:"signature"`
		Summary   string   `json:"summary"`
		Status    string   `json:"status"`
	} `json:"symbols"`
}

// buildIndex builds the interpreter, runs scripts/gen-symbols.j with it from
// the repository root, and returns the binary and the index's path.
func buildIndex(t *testing.T) (bin, index string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "jennifer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	index = filepath.Join(dir, "symbols.json")
	cmd := exec.Command(bin, "run", "scripts/gen-symbols.j", index)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "JENNIFER="+bin, "JENNIFER_SYSMODDIR="+filepath.Join(root, "modules"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen-symbols.j: %v\n%s", err, out)
	}
	return bin, index
}

// The index holds every installed builtin and every exported function,
// struct, enum and constant of the bundled modules (found here with the Go
// parser, independently of docblock), with a source, a signature and a
// summary for each builtin; the site builder refuses an index of another
// format version.
func TestSymbolIndex(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin, indexPath := buildIndex(t)
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var idx symbolIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Format != 1 || idx.Version == "" {
		t.Fatalf("format %d, version %q", idx.Format, idx.Version)
	}
	have := map[string]bool{}
	for _, s := range idx.Symbols {
		key := s.Source + " " + s.Kind + " " + s.Qualified
		if have[key] {
			t.Errorf("%s listed twice", key)
		}
		have[key] = true
		if s.Status != "removed" && len(s.Signature) == 0 {
			t.Errorf("%s has no signature", key)
		}
		if strings.HasPrefix(s.Source, "lib:") && s.Kind == "function" && s.Status != "removed" && s.Summary == "" {
			t.Errorf("%s has no summary", key)
		}
	}

	in := interpreter.New()
	stdlib.InstallAll(in)
	for k := range in.NSBuiltins {
		if !have["lib:"+k.NS+" function "+k.NS+"."+k.Name] {
			t.Errorf("builtin %s.%s missing from the index", k.NS, k.Name)
		}
	}

	root, err := filepath.Abs(filepath.Join("..", "..", "modules"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "*.j"))
	if err != nil {
		t.Fatal(err)
	}
	include := regexp.MustCompile(`(?m)^\s*include "(?:\./)?([A-Za-z0-9_-]+\.inc\.j)";`)
	parents := map[string][]string{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range include.FindAllStringSubmatch(string(src), -1) {
			parents[m[1]] = append(parents[m[1]], strings.TrimSuffix(filepath.Base(f), ".j"))
		}
	}
	exported := 0
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasSuffix(base, "_test.j") {
			continue
		}
		mods := []string{strings.TrimSuffix(base, ".j")}
		if strings.HasSuffix(base, ".inc.j") {
			mods = parents[base]
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// A partial is parsed on its own, so its include line goes.
		prog, err := parser.Parse(include.ReplaceAllString(string(src), ""))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		want := func(kind, name string) {
			exported++
			for _, mod := range mods {
				if key := "module:" + mod + " " + kind + " " + mod + "." + name; !have[key] {
					t.Errorf("%s missing from the index", key)
				}
			}
		}
		for _, m := range prog.Methods {
			if m.Exported {
				want("function", m.Name)
			}
		}
		for _, s := range prog.Structs {
			if s.Exported {
				want("struct", s.Name)
			}
		}
		for _, e := range prog.Enums {
			if e.Exported {
				want("enum", e.Name)
			}
		}
		for _, st := range prog.TopLevel {
			if d, ok := st.(*parser.DefineStmt); ok && d.IsConst && d.Exported {
				want("constant", d.VarName)
			}
		}
	}
	if exported < 500 {
		t.Errorf("only %d exported module symbols found; the scan is broken", exported)
	}

	// The site builder checks the format version: it builds from this index
	// (given a release version) and refuses it once the format differs.
	var anyIdx map[string]any
	if err := json.Unmarshal(raw, &anyIdx); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(indexPath)
	write := func(name string, format int) string {
		anyIdx["format"] = format
		anyIdx["version"] = "0.30.0"
		b, err := json.Marshal(anyIdx)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good, bad := write("good.json", 1), write("bad.json", 2)
	site := func(out, index string) (string, error) {
		cmd := exec.Command(bin, "run", "scripts/gen-api-site.j", out, index)
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "JENNIFER_SYSMODDIR="+root)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	if out, err := site(filepath.Join(dir, "site"), good); err != nil {
		t.Fatalf("gen-api-site.j: %v\n%s", err, out)
	}
	for _, f := range []string{"index.html", "site.css", "data/0.30.0.js", "0.30.0/index.html", "0.30.0/lib-strings.html", "0.30.0/module-csv.html"} {
		if _, err := os.Stat(filepath.Join(dir, "site", f)); err != nil {
			t.Errorf("site: %v", err)
		}
	}
	page, err := os.ReadFile(filepath.Join(dir, "site", "0.30.0", "lib-strings.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `id="function-trim"`) {
		t.Error("lib-strings.html has no anchor for strings.trim")
	}
	out, err := site(filepath.Join(dir, "site2"), bad)
	if err == nil || !strings.Contains(out, "not a symbols.json of format 1") {
		t.Errorf("format 2 accepted: %v\n%s", err, out)
	}

	// The two readers of this index added by M32.14 (doc_name_test.go).
	t.Run("doc name", func(t *testing.T) { checkDocName(t, indexPath) })
	t.Run("jennifer-md", func(t *testing.T) { checkJenniferMD(t, bin, indexPath) })
}
