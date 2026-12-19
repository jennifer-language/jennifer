// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/libsig"
)

// docRun runs `jennifer doc ARGS...` in-process.
func docRun(args ...string) (code int, out, errOut string) {
	var o, e bytes.Buffer
	code = runDocName(args, &o, &e)
	return code, o.String(), e.String()
}

// checkDocName covers `jennifer doc NAME` over a real index (from
// TestSymbolIndex, which builds it): each kind of name, prefixes, the
// ambiguous and the unknown.
func checkDocName(t *testing.T, index string) {
	ix := "--index=" + index
	cases := []struct {
		name string
		code int
		out  []string // substrings of stdout
		err  []string // substrings of stderr
	}{
		// A builtin: its signature and summary.
		{"strings.split", 0, []string{"strings.split(string, string) list of string", "Splits the string"}, nil},
		// A module function: signature, parameters, result, examples.
		{"csv.parse", 0, []string{"csv.parse(s as string, d? as Dialect) as list of list of string", "Parameters:", "Returns: list of list of string", "Examples:"}, nil},
		// A struct with its fields; a library struct too.
		{"csv.Dialect", 0, []string{"def struct csv.Dialect", "Fields:", "delimiter as string"}, nil},
		{"httpd.Options", 0, []string{"def struct httpd.Options {", "Fields:"}, nil},
		// Constants of a library and a module.
		{"math.PI", 0, []string{"math.PI as float"}, nil},
		{"csv.MAX_RECORD_BYTES", 0, []string{"csv.MAX_RECORD_BYTES as int"}, nil},
		// A library: header with marker and note, one line per symbol, the
		// retired names last.
		{"httpd", 0, []string{"httpd (library, default binary only)", "A pull loop", "httpd.accept(httpd.Server) httpd.Request  -- ", "def struct httpd.Options", "deprecated: listenWith", "removed: listenTLS"}, nil},
		// A module.
		{"csv", 0, []string{"csv (module) - RFC 4180", "csv.parse(s as string, d? as Dialect)", "def struct csv.Dialect", "csv.MAX_RECORD_BYTES as int"}, nil},
		// Unique prefixes of a symbol and of a module.
		{"strings.graph", 0, []string{"strings.graphemes(string)"}, nil},
		{"docbl", 0, []string{"docblock (module)", "Reports, never enforces"}, nil},
		// A removed name still answers, with its replacement.
		{"strings.substring", 0, []string{"removed in 0.28.0; instead: a slice"}, nil},
		// The `gpio` library wins over the removed `gpio` module.
		{"gpio", 0, []string{"gpio (library, default binary only)"}, nil},
		// Ambiguous: the candidates, exit 1.
		{"strings.trim", 0, []string{"strings.trim(string) string"}, nil},
		{"strings.tri", 1, nil, []string{"ambiguous", "strings.trimLeft", "strings.trimSuffix"}},
		{"htt", 1, nil, []string{"ambiguous", "  http\n", "  httpd\n"}},
		// A bare symbol name lists where it lives.
		{"split", 1, nil, []string{"no library or module split", "strings.split"}},
		// Unknown.
		{"strings.nosuch", 1, nil, []string{"unknown name strings.nosuch"}},
		{"nosuchlib", 1, nil, []string{"unknown name nosuchlib"}},
	}
	for _, c := range cases {
		code, out, errOut := docRun(ix, c.name)
		if code != c.code {
			t.Errorf("doc %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", c.name, code, c.code, out, errOut)
			continue
		}
		for _, w := range c.out {
			if !strings.Contains(out, w) {
				t.Errorf("doc %s: stdout lacks %q:\n%s", c.name, w, out)
			}
		}
		for _, w := range c.err {
			if !strings.Contains(errOut, w) {
				t.Errorf("doc %s: stderr lacks %q:\n%s", c.name, w, errOut)
			}
		}
		if c.code == 1 && out != "" {
			t.Errorf("doc %s: printed %q on a failed lookup", c.name, out)
		}
	}
	// The surface leaves deprecated and removed names out of its lines.
	_, out, _ := docRun(ix, "httpd")
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "httpd.listenWith(") || strings.HasPrefix(l, "httpd.listenTLS") {
			t.Errorf("httpd surface lists a retired name: %q", l)
		}
	}
	// An index of another version warns on stderr; another format is refused.
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	write := func(name string) string {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	m["version"] = "0.0.1"
	if code, _, errOut := docRun("--index", write("old.json"), "strings.split"); code != 0 || !strings.Contains(errOut, "is the index of 0.0.1") {
		t.Errorf("other version: exit %d, stderr %q", code, errOut)
	}
	m["format"] = 99
	if code, _, errOut := docRun("--index", write("f99.json"), "strings.split"); code != 2 || !strings.Contains(errOut, "format 99") {
		t.Errorf("other format: exit %d, stderr %q", code, errOut)
	}
	// A named index that does not exist is an error, not the fallback.
	if code, _, _ := docRun("--index", filepath.Join(t.TempDir(), "none.json"), "strings.split"); code != 2 {
		t.Errorf("missing --index file: exit %d, want 2", code)
	}
}

// Without an installed index the library builtins come from the live table
// (said on stderr); module symbols ask for the index.
func TestDocNameWithoutIndex(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "symbols.json")
	saved := docIndexCandidates
	docIndexCandidates = func() []string { return []string{missing} }
	defer func() { docIndexCandidates = saved }()

	code, out, errOut := docRun("strings.split")
	if code != 0 || !strings.Contains(out, "strings.split(string, string) list of string") ||
		!strings.Contains(errOut, "no symbol index at "+missing) {
		t.Errorf("builtin fallback: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	code, out, _ = docRun("httpd")
	if code != 0 || !strings.Contains(out, "httpd (library, default binary only)") || !strings.Contains(out, "A pull loop") {
		t.Errorf("library fallback: exit %d\n%s", code, out)
	}
	code, out, _ = docRun("math.PI")
	if code != 0 || !strings.Contains(out, "math.PI as float") {
		t.Errorf("constant fallback: exit %d\n%s", code, out)
	}
	code, _, errOut = docRun("csv.parse")
	if code != 1 || !strings.Contains(errOut, "module symbols need the symbol index") || !strings.Contains(errOut, "--index") {
		t.Errorf("module without index: exit %d, stderr %q", code, errOut)
	}
}

func TestDocNameUsage(t *testing.T) {
	for _, args := range [][]string{{"--index"}, {"--index="}, {"a", "b"}, {"--bogus", "a"}, {"--index", "x"}} {
		if code, _, _ := docRun(args...); code != 2 {
			t.Errorf("doc %q: exit %d, want 2", args, code)
		}
	}
}

// libsig's `-- note:` and `-- full` reach `jennifer doc --json`.
func TestDocDumpLibraries(t *testing.T) {
	d, err := buildDocDump()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Libraries) != len(libsig.Libraries()) {
		t.Fatalf("%d libraries dumped, libsig has %d", len(d.Libraries), len(libsig.Libraries()))
	}
	found := false
	for _, l := range d.Libraries {
		if l.Name == "httpd" {
			found = l.Full && strings.Contains(l.Note, "`accept`")
		}
	}
	if !found {
		t.Errorf("httpd's full marker and note are not in the dump: %+v", d.Libraries)
	}
}

// indexItem is one library or module item parsed back out of JENNIFER.md.
type indexItem struct {
	full  bool
	names map[string][]string // kind -> names
	note  string
}

var itemHead = regexp.MustCompile("^- \\*\\*`([a-z0-9_]+)`\\*\\*( `\\[full\\]`)?(?: - (.*))?$")

// parseIndex reads the items between start and end (two headings) of a
// generated JENNIFER.md, joining each item's continuation lines.
func parseIndex(t *testing.T, md, start, end string) map[string]indexItem {
	t.Helper()
	a := strings.Index(md, start)
	b := strings.Index(md, end)
	if a < 0 || b < a {
		t.Fatalf("no section %q .. %q", start, end)
	}
	var items []string
	inItem := false
	for _, l := range strings.Split(md[a:b], "\n") {
		switch {
		case strings.HasPrefix(l, "- **`"):
			items = append(items, l)
			inItem = true
		case inItem && strings.HasPrefix(l, "  "):
			items[len(items)-1] += " " + strings.TrimSpace(l)
		default:
			inItem = false
			continue
		}
		// Wrapped at 80 columns; only a single word may run longer.
		if len([]rune(l)) > 80 && strings.Contains(strings.TrimSpace(l), " ") {
			t.Errorf("index line over 80 columns: %q", l)
		}
	}
	out := map[string]indexItem{}
	labels := map[string]string{"structs": "struct", "enums": "enum", "types": "type", "constants": "constant"}
	for _, it := range items {
		m := itemHead.FindStringSubmatch(it)
		if m == nil {
			continue
		}
		item := indexItem{full: m[2] != "", names: map[string][]string{}}
		rest := m[3]
		// The names end at the first full stop (no name holds one); the note
		// follows.
		if dot := strings.Index(rest, "."); dot >= 0 && !strings.HasPrefix(rest, "-") {
			item.note = strings.TrimSpace(rest[dot+1:])
			for _, seg := range strings.Split(rest[:dot], "; ") {
				kind := "function"
				if label, list, ok := strings.Cut(seg, ": "); ok && labels[label] != "" {
					kind, seg = labels[label], list
				}
				item.names[kind] = strings.Fields(seg)
			}
		} else {
			item.note = strings.TrimSpace(strings.TrimPrefix(rest, "-"))
		}
		if _, dup := out[m[1]]; dup {
			t.Errorf("%s listed twice", m[1])
		}
		out[m[1]] = item
	}
	return out
}

// checkJenniferMD generates JENNIFER.md from the index and checks that its
// library and module indexes list every current export, by kind, and no
// deprecated or removed one, with the `[full]` markers and notes of the
// sources; then that --check passes on that output and fails on a stale copy.
func checkJenniferMD(t *testing.T, bin, index string) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(t.TempDir(), "JENNIFER.md")
	gen := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"run", "scripts/gen-jennifer-md.j"}, args...)...)
		cmd.Dir = root
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	if out, err := gen(index, outPath); err != nil {
		t.Fatalf("gen-jennifer-md.j: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	md := string(raw)
	if strings.Contains(md, "<!-- jennifer-md:") {
		t.Error("a marker is left in the output")
	}
	tmpl, err := os.ReadFile(filepath.Join(root, "docs", "jennifer-md", "JENNIFER.template.md"))
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(tmpl), "## Standard library")
	if !strings.HasPrefix(md, head) {
		t.Error("the hand-written part before the library index is not the template's")
	}

	var idx struct {
		Version string `json:"version"`
		Sources []struct {
			Source, Kind, Name, Status, Note string
			Full                             bool
		} `json:"sources"`
		Symbols []struct {
			Source, Name, Kind, Status string
		} `json:"symbols"`
	}
	b, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(md, idx.Version) && idx.Version != "" && idx.Version != "dev" {
		t.Errorf("the output records the version %s", idx.Version)
	}

	libs := parseIndex(t, md, "## Standard library", "## Module library")
	mods := parseIndex(t, md, "## Module library", "## Two complete programs")
	want := map[string]map[string][]string{} // source -> kind -> current names
	retired := map[string][]string{}         // source -> deprecated or removed names
	for _, s := range idx.Symbols {
		if s.Status == "current" {
			if want[s.Source] == nil {
				want[s.Source] = map[string][]string{}
			}
			want[s.Source][s.Kind] = append(want[s.Source][s.Kind], s.Name)
		} else {
			retired[s.Source] = append(retired[s.Source], s.Name)
		}
	}
	nRetired := 0
	for _, src := range idx.Sources {
		items := libs
		if src.Kind == "module" {
			items = mods
		}
		item, listed := items[src.Name]
		if src.Status != "current" {
			if listed {
				t.Errorf("%s %s is %s but listed", src.Kind, src.Name, src.Status)
			}
			continue
		}
		if !listed {
			t.Errorf("%s %s missing from JENNIFER.md", src.Kind, src.Name)
			continue
		}
		if item.full != src.Full {
			t.Errorf("%s: [full] %v, index full %v", src.Name, item.full, src.Full)
		}
		if item.note != strings.TrimSpace(src.Note) {
			t.Errorf("%s: note %q, index note %q", src.Name, item.note, src.Note)
		}
		for _, kind := range []string{"function", "struct", "enum", "type", "constant"} {
			w := append([]string(nil), want[src.Source][kind]...)
			sort.Strings(w)
			if strings.Join(item.names[kind], " ") != strings.Join(w, " ") {
				t.Errorf("%s %s: listed %v, current %v", src.Name, kind, item.names[kind], w)
			}
		}
		for _, r := range retired[src.Source] {
			for _, names := range item.names {
				for _, n := range names {
					if n == r {
						t.Errorf("%s lists %s, which is deprecated or removed", src.Name, r)
					}
				}
			}
			nRetired++
		}
	}
	if len(libs) < 40 || len(mods) < 60 || nRetired < 20 {
		t.Errorf("%d libraries, %d modules, %d retired names checked; the parse is broken", len(libs), len(mods), nRetired)
	}
	// The live table agrees: every installed builtin of a library is listed,
	// unless it is deprecated.
	d, err := buildDocDump()
	if err != nil {
		t.Fatal(err)
	}
	deprecated := map[string]bool{}
	for _, r := range d.Deprecated {
		deprecated[r.Name] = true
	}
	for _, bi := range d.Builtins {
		listed := false
		for _, n := range libs[bi.Lib].names["function"] {
			listed = listed || n == bi.Name
		}
		if listed == deprecated[bi.Lib+"."+bi.Name] {
			t.Errorf("builtin %s.%s: listed %v, deprecated %v", bi.Lib, bi.Name, listed, deprecated[bi.Lib+"."+bi.Name])
		}
	}

	// --check: the output just written is current, a changed copy is stale.
	if out, err := gen("--check", index, outPath); err != nil || !strings.Contains(out, "is current") {
		t.Errorf("--check on a fresh file: %v\n%s", err, out)
	}
	stale := filepath.Join(t.TempDir(), "stale.md")
	if err := os.WriteFile(stale, []byte(strings.Replace(md, "- **`strings`**", "- **`strings`** stale", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := gen("--check", index, stale)
	if err == nil || !strings.Contains(out, "is stale") || !strings.Contains(out, "make build-go jennifer-md") {
		t.Errorf("--check on a stale file: %v\n%s", err, out)
	}
}
