// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/fix"
)

var updateFix = flag.Bool("update-fix", false, "rewrite testdata/fix/*.want from the current output")

// fixRun runs `jennifer fix` over files with the repository's modules and
// returns stdout, stderr and the exit code.
func fixRun(t *testing.T, write bool, files ...string) (string, string, int) {
	t.Helper()
	mods, err := filepath.Abs("../../modules")
	if err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	fx := &fixer{opts: fixOptions{write: write, mods: lintOptions{sysmoddir: mods}}, out: &out, errw: &errw}
	paths, err := fixFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	code := fx.run(paths)
	return out.String(), errw.String(), code
}

// fixText is what fix makes of one file's text: the diff applied, read back
// from a copy written with -w would also format it, so the corpus compares
// the rewrite itself.
func fixText(t *testing.T, path string) (string, string, int) {
	t.Helper()
	mods, _ := filepath.Abs("../../modules")
	var errw bytes.Buffer
	fx := &fixer{opts: fixOptions{mods: lintOptions{sysmoddir: mods}}, out: &bytes.Buffer{}, errw: &errw}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	abs := filepath.Clean(path)
	abs, _ = filepath.Abs(abs)
	floor, err := fixFloor(string(src), filepath.Dir(abs))
	if err != nil {
		t.Fatal(err)
	}
	lintModuleCache = nil
	res, err := fix.Rewrite(string(src), func(text string) ([]fix.Site, *fix.Env, error) {
		return fx.analyze(text, abs, filepath.Dir(abs), nil, true)
	}, floor.Gate)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var notes []string
	for _, n := range res.Notes {
		notes = append(notes, n.Rule)
	}
	return res.Text, strings.Join(notes, " "), len(res.Applied)
}

// Every rule on the corpus: the academy talks' real callers and one call of
// each rule (testdata/fix/rules.j); each rewrite is compared with its .want.
func TestFixCorpus(t *testing.T) {
	files, _ := filepath.Glob("testdata/fix/*.j")
	if len(files) < 8 {
		t.Fatalf("corpus has %d files", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			got, _, n := fixText(t, f)
			if n == 0 && !strings.Contains(f, "queues") {
				t.Fatalf("no rewrite")
			}
			want := strings.TrimSuffix(f, ".j") + ".want"
			if *updateFix {
				if err := os.WriteFile(want, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			w, err := os.ReadFile(want)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(w) {
				t.Errorf("rewrite differs from %s:\n%s", want, fix.UnifiedDiff("want", "got", string(w), got, 0))
			}
		})
	}
}

// The sites no rule can place are listed with their position, never guessed:
// a reorder that would change evaluation order, headers that are not a
// literal or differ in case only, options that are not a literal or already
// set a field, a cap of unknown sign, a wrong arity, a call in an
// interpolation, a variable read moved past a call that may change it.
func TestFixUnplaceableListed(t *testing.T) {
	_, notes, _ := fixText(t, "testdata/fix/rules.j")
	want := "imap.appendWith jsonrpc.clientWith jsonrpc.clientWith mqtt.connectWith mqtt.connectWith net.readAll/2 dot.nodeWith csv.parseWith imap.appendWith websocket.Options.caCert websocket.Options.skipVerify"
	if notes != want {
		t.Fatalf("notes %q, want %q", notes, want)
	}
	_, stderr, code := fixRun(t, false, "testdata/fix/rules.j")
	if code != fixExitPending {
		t.Fatalf("exit %d, want %d", code, fixExitPending)
	}
	for _, w := range []string{
		"rules.j:95:5: imap.appendWith: swapping the flags and the message",
		"rules.j:101:29: dot.nodeWith: `dot.nodeWith` takes 3 arguments, this call passes 2",
		"rules.j:104:39: csv.parseWith: inside a string interpolation",
	} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, stderr)
		}
	}
}

// writeTemp writes files into a fresh directory and returns its path.
func writeTemp(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// -w writes the rewrite, raises the version pragma to the release the
// replacements need and formats the file; a second run changes nothing.
func TestFixWriteRaisesFloorIdempotent(t *testing.T) {
	src := "# pragma-jennifer-version: >=0.26.0 <0.31.0\nuse io;\nuse decimal;\nimport \"dot.j\";\n\n" +
		"def g as dot.Graph init dot.digraph(\"g\");\n$g = dot.nodeWith($g, \"a\", {\"shape\": \"box\"});\n" +
		"io.printf(\"%v\\n\", decimal.div(1, 3, 2));\n"
	dir := writeTemp(t, map[string]string{"a.j": src})
	p := filepath.Join(dir, "a.j")
	if _, stderr, code := fixRun(t, true, p); code != fixExitClean {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got, _ := os.ReadFile(p)
	for _, w := range []string{"# pragma-jennifer-version: >=0.29.0 <0.31.0\n", "dot.attributedNode($g", "decimal.divRound(1, 3, 2)"} {
		if !strings.Contains(string(got), w) {
			t.Errorf("written file lacks %q:\n%s", w, got)
		}
	}
	if _, formatted, ok := formatFile(p); !ok || formatted != string(got) {
		t.Errorf("written file is not formatted")
	}
	out, stderr, code := fixRun(t, false, p)
	if code != fixExitClean || out != "" || stderr != "" {
		t.Fatalf("second run: exit %d, out %q, err %q", code, out, stderr)
	}
}

// A rewritten file without a version pragma gets one, `>=` the release the
// replacements need: before the header's other pragmas, else after its
// shebang and SPDX lines; a deck manifest below it is still named. A second run changes nothing.
func TestFixWriteInsertsPragma(t *testing.T) {
	call := "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);\n"
	spdx := "# SPDX-License-Identifier: MIT-0\n# SPDX-FileCopyrightText: Copyright (C) 2026 mplx\n"
	dir := writeTemp(t, map[string]string{
		"bare.j":         call,
		"comment.j":      "# A comment.\n" + call,
		"spdx.j":         spdx + "\n" + call,
		"shebang.j":      "#!/usr/bin/env -S jennifer run\n" + spdx + call,
		"caps.j":         "# app.j\n# pragma-jennifer-capability: net\n\n" + call,
		"deck/deck.toml": "[engines]\njennifer = \">=0.27.0\"\n",
		"deck/src/x.j":   spdx + "\n" + call,
	})
	pragma := "# pragma-jennifer-version: >=0.29.0\n"
	fixed := strings.Replace(call, "decimal.div(", "decimal.divRound(", 1)
	want := map[string]string{
		"bare.j":       pragma + "\n" + fixed,
		"comment.j":    pragma + "\n# A comment.\n" + fixed,
		"spdx.j":       spdx + pragma + "\n" + fixed,
		"shebang.j":    "#!/usr/bin/env -S jennifer run\n" + spdx + pragma + "\n" + fixed,
		"caps.j":       "# app.j\n" + pragma + "# pragma-jennifer-capability: net\n\n" + fixed,
		"deck/src/x.j": spdx + pragma + "\n" + fixed,
	}
	for name, w := range want {
		p := filepath.Join(dir, name)
		_, stderr, code := fixRun(t, true, p)
		manifest := "raise engines.jennifer in " + filepath.Join(dir, "deck/deck.toml") + " to \">=0.29.0\""
		if name == "deck/src/x.j" {
			if code != fixExitPending || !strings.Contains(stderr, manifest) {
				t.Errorf("%s: exit %d, err %q", name, code, stderr)
			}
		} else if code != fixExitClean {
			t.Errorf("%s: exit %d: %s", name, code, stderr)
		}
		if got, _ := os.ReadFile(p); string(got) != w {
			t.Errorf("%s:\n%s", name, fix.UnifiedDiff("want", "got", w, string(got), 0))
		}
		if out, _, _ := fixRun(t, false, p); out != "" {
			t.Errorf("%s: second run: %s", name, out)
		}
	}
}

// A directory stands for its scripts too: a file whose `#!` line runs jennifer
// is rewritten and keeps its mode. Other files, vendored and hidden ones and
// symlinks are left alone.
func TestFixDirectoryTakesScripts(t *testing.T) {
	call := "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);\n"
	take := map[string]string{
		"bin/run":    "#!/usr/bin/env -S jennifer run",
		"bin/serve":  "#!/usr/bin/env -S jennifer serve",
		"bin/direct": "#! /usr/bin/jennifer run",
		"bin/tiny":   "#!/usr/bin/env jennifer-tiny",
		"bin/joined": "#!/usr/bin/env -Sjennifer run",
		"bin/vars":   "#!/usr/bin/env -S -i A=1 jennifer run",
	}
	skip := map[string]string{
		"bin/plain":      "# jennifer",
		"bin/shell":      "#!/bin/sh jennifer",
		"bin/envsh":      "#!/usr/bin/env -S sh jennifer",
		"bin/other":      "#!/usr/bin/env jennifer-other",
		"bin/bare":       "#!",
		"bin/env":        "#!/usr/bin/env",
		"vendor/tool":    "#!/usr/bin/env -S jennifer run",
		".git/hooks/pre": "#!/usr/bin/env -S jennifer run",
	}
	files := map[string]string{"empty": ""}
	for _, m := range []map[string]string{take, skip} {
		for name, line := range m {
			files[name] = line + "\n" + call
		}
	}
	dir := writeTemp(t, files)
	if err := os.Symlink("run", filepath.Join(dir, "bin/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "bin/run"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := fixFiles([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(take) {
		t.Errorf("took %v, want the %d scripts", got, len(take))
	}
	for _, p := range got {
		if rel, _ := filepath.Rel(dir, p); take[rel] == "" {
			t.Errorf("took %s", rel)
		}
		if _, stderr, code := fixRun(t, true, p); code != fixExitClean {
			t.Errorf("%s: exit %d: %s", p, code, stderr)
		}
		if b, _ := os.ReadFile(p); !strings.Contains(string(b), "decimal.divRound(1, 3, 2)") {
			t.Errorf("%s not rewritten:\n%s", p, b)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "bin/run")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("bin/run: mode %v, %v; want 0755", info.Mode(), err)
	}
}

// The floor gates the rules: code that already needs the release that
// removes the old form is left alone, a pragma whose upper bound keeps the
// file below the replacement's release is listed, and a deck's manifest
// counts as the floor of a file without a pragma (and is named, not edited).
func TestFixFloorGates(t *testing.T) {
	call := "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);\n"
	dir := writeTemp(t, map[string]string{
		"new.j":             "# pragma-jennifer-version: >=0.30.0\n" + call,
		"pinned.j":          "# pragma-jennifer-version: >=0.26.0 <0.29.0\n" + call,
		"deck/deck.toml":    "[package]\nname = \"x\"\n\n[engines]\njennifer = \">=0.27.0\"\n",
		"deck/src/x.j":      call,
		"newdeck/deck.yaml": "engines:\n  jennifer: \">=0.30.0\"\n",
		"newdeck/src/x.j":   call,
	})
	out, stderr, code := fixRun(t, false, filepath.Join(dir, "new.j"), filepath.Join(dir, "newdeck/src/x.j"))
	if code != fixExitClean || out != "" || stderr != "" {
		t.Errorf("floor 0.30.0: exit %d, out %q, err %q", code, out, stderr)
	}
	out, stderr, code = fixRun(t, false, filepath.Join(dir, "pinned.j"))
	if code != fixExitPending || out != "" || !strings.Contains(stderr, "pinned.j:3:31: decimal.div/3: the version pragma's upper bound <0.29.0") {
		t.Errorf("pinned: exit %d, out %q, err %q", code, out, stderr)
	}
	out, stderr, code = fixRun(t, false, filepath.Join(dir, "deck/src/x.j"))
	if code != fixExitPending || !strings.Contains(out, "+def d as decimal.Decimal init decimal.divRound(1, 3, 2);") ||
		!strings.Contains(stderr, "raise engines.jennifer in "+filepath.Join(dir, "deck/deck.toml")+" to \">=0.29.0\"") {
		t.Errorf("deck: exit %d, out %q, err %q", code, out, stderr)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "deck/deck.toml")); !strings.Contains(string(b), "\">=0.27.0\"") {
		t.Errorf("the manifest was edited: %s", b)
	}
}

// Text in strings is never touched: a cooked string, a raw string, a
// comment; a call in an interpolation slot is listed, not rewritten.
func TestFixStringsUntouched(t *testing.T) {
	src := "use io;\nimport \"csv.j\";\n" +
		"io.printf(\"%s\\n\", \"csv.parseWith($t, \\\";\\\")\");\n" +
		"io.printf(\"%s\\n\", 'csv.parseWith($t, \";\")');\n" +
		"# csv.parseWith($t, \";\")\n" +
		"io.printf(\"%s\\n\", \"n: {len(csv.parseWith(\"a\", \";\"))}\");\n"
	dir := writeTemp(t, map[string]string{"s.j": src})
	out, stderr, code := fixRun(t, false, filepath.Join(dir, "s.j"))
	if out != "" || code != fixExitPending || !strings.Contains(stderr, "s.j:6:28: csv.parseWith: inside a string interpolation") {
		t.Fatalf("exit %d, out %q, err %q", code, out, stderr)
	}
}

// Namespaces resolve as lint resolves them: a `use ... as` alias and an
// `import ... as` prefix are followed, a module of the user's own named like
// a bundled one is not a bundled module, a user function of a rule's name is
// not a call into the library.
func TestFixAliases(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"a.j": "use decimal as dec;\nimport \"csv.j\" as tab;\n" +
			"def d as dec.Decimal init dec.round(\"1.25\", 1, \"up\");\n" +
			"def r as list of list of string init tab.parseWith(\"a;b\", \";\");\n" +
			"func parseWith(s as string, d as string) as string {\n    return $s;\n}\n" +
			"def s as string init parseWith(\"a\", \";\");\n",
		"own/dot.j": "export func nodeWith(a as string, b as string, c as string) as string {\n    return $a;\n}\n",
		"own/b.j":   "import \"./dot.j\";\ndef s as string init dot.nodeWith(\"a\", \"b\", \"c\");\n",
	})
	out, stderr, _ := fixRun(t, false, filepath.Join(dir, "a.j"), filepath.Join(dir, "own/b.j"))
	for _, w := range []string{
		"+def d as dec.Decimal init dec.round(\"1.25\", 1, dec.RoundOptions{mode: \"up\"});",
		"+def r as list of list of string init tab.parse(\"a;b\", tab.dialect(\";\"));",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("diff lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "own/b.j") || strings.Contains(out, "+def s as string init parse") || stderr != "" {
		t.Errorf("rewrote what is not a bundled call:\n%s\n%s", out, stderr)
	}
}

// An included file is fixed with the namespaces of the file that includes
// it; a test overlay sees its module's, and the module's own sites are left
// to fixing the module.
func TestFixIncludeAndOverlay(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"unit.j":        "use decimal;\ninclude \"topics/part.j\";\nio.printf(\"%v\\n\", half(\"3\"));\n",
		"topics/part.j": "func half(d as string) as decimal.Decimal {\n    return decimal.div($d, 2, 1);\n}\n",
		"mod.j":         "use decimal;\nexport func third() as decimal.Decimal {\n    return decimal.div(1, 3, 2);\n}\n",
		"mod_test.j":    "use testing;\nfunc testThird() {\n    testing.assertEqual(third(), decimal.div(1, 3, 2));\n}\n",
		"plain/nouse.j": "func half(d as string) as string {\n    return decimal.div($d, 2, 1);\n}\n",
	})
	out, _, _ := fixRun(t, false, filepath.Join(dir, "topics/part.j"), filepath.Join(dir, "mod_test.j"), filepath.Join(dir, "plain/nouse.j"))
	if !strings.Contains(out, "+    return decimal.divRound($d, 2, 1);") {
		t.Errorf("the included file was not fixed with its includer's `use`:\n%s", out)
	}
	if !strings.Contains(out, "+    testing.assertEqual(third(), decimal.divRound(1, 3, 2));") || strings.Contains(out, "mod.j\n") {
		t.Errorf("overlay:\n%s", out)
	}
	if strings.Contains(out, "nouse.j") {
		t.Errorf("a file that declares no namespace was rewritten:\n%s", out)
	}
}

// A deck's topic file reads the unit's enums and top-level variables, in
// the unit's order: it matches on another topic's enum, and its own
// variable's initializer reads another topic's.
func TestFixTopicInheritsUnit(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"src/d.j":            "use decimal;\ninclude \"topics/model.j\";\ninclude \"topics/sum.j\";\n",
		"src/topics/model.j": "def enum Num {\n    Ints{values as list of int},\n    Nothing\n};\ndef scale as int init 2;\n",
		"src/topics/sum.j": "def twice as int init $scale * 2;\n\nfunc third(n as Num) as decimal.Decimal {\n" +
			"    match ($n) {\n        when Ints(p) { return decimal.div(len($p.values), 3, $twice); }\n" +
			"        when Nothing { return decimal.div(0, 3, $scale); }\n    }\n}\n",
	})
	out, stderr, code := fixRun(t, false, filepath.Join(dir, "src/topics/sum.j"))
	if code != fixExitPending || strings.Count(out, "decimal.divRound(") != 2 {
		t.Fatalf("exit %d, out %q, err %q", code, out, stderr)
	}
}

// A file that does not parse or carries a malformed pragma is an error, not
// a partial rewrite.
func TestFixMalformedIsError(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"bad.j":          "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2;\n",
		"pragma.j":       "# pragma-jennifer-version: ^0.26.0\nuse decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);\n",
		"deck/deck.toml": "[engines]\njennifer = 0.27\n",
		"deck/x.j":       "use decimal;\ndef d as decimal.Decimal init decimal.div(1, 3, 2);\n",
	})
	for _, f := range []string{"bad.j", "pragma.j", "deck/x.j"} {
		out, stderr, code := fixRun(t, true, filepath.Join(dir, f))
		if code != fixExitFailure || out != "" || stderr == "" {
			t.Errorf("%s: exit %d, out %q, err %q", f, code, out, stderr)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "bad.j")); !strings.Contains(string(b), "decimal.div(1, 3, 2;") {
		t.Errorf("the broken file was written")
	}
}

// Markdown `jennifer` blocks and docblock examples are reviewed on stderr and
// never written, even with -w.
func TestFixReviewsSnippets(t *testing.T) {
	md := "# Notes\n\n```jennifer\ndef g as dot.Graph init dot.nodeWith($g, \"a\", {});\n```\n\n```sh\ndot.nodeWith\n```\n"
	j := "use decimal;\n\n/**\n * Third.\n * @example\n * decimal.div(1, 3, 2);\n * @return {decimal.Decimal} it\n */\nfunc third() as decimal.Decimal {\n    return decimal.divRound(1, 3, 2);\n}\n"
	dir := writeTemp(t, map[string]string{"notes.md": md, "doc.j": j})
	out, stderr, code := fixRun(t, true, dir)
	if code != fixExitPending || out != "" {
		t.Fatalf("exit %d, out %q", code, out)
	}
	for _, w := range []string{
		"notes.md (Markdown block at line 4, review only)",
		"@@ -4 +4 @@\n-def g as dot.Graph init dot.nodeWith($g, \"a\", {});\n+def g as dot.Graph init dot.attributedNode($g, \"a\", {});",
		"doc.j (docblock example at line 6, review only)",
		"+decimal.divRound(1, 3, 2);",
	} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, stderr)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.md")); string(b) != md {
		t.Errorf("the Markdown file was written")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "doc.j")); string(b) != j {
		t.Errorf("the docblock was written")
	}
}

func TestFixArgs(t *testing.T) {
	if _, ok := parseFixArgs([]string{"-w", "--diff", "a.j"}); ok {
		t.Errorf("-w with --diff accepted")
	}
	if _, ok := parseFixArgs([]string{"-w"}); ok {
		t.Errorf("no path accepted")
	}
	if o, ok := parseFixArgs([]string{"--sysmoddir=/m", "-I", "/i", "a.j"}); !ok || o.mods.sysmoddir != "/m" || len(o.mods.includes) != 1 || o.paths[0] != "a.j" {
		t.Errorf("got %+v %v", o, ok)
	}
}

// The rewritten corpus is well-formed against the replacements' signatures:
// no arity, argument-type, binding-type, literal-field or unknown-member
// finding.
func TestFixCorpusLintsClean(t *testing.T) {
	wants, _ := filepath.Glob("testdata/fix/*.want")
	dir := t.TempDir()
	mods, _ := filepath.Abs("../../modules")
	for _, w := range wants {
		b, err := os.ReadFile(w)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, strings.TrimSuffix(filepath.Base(w), ".want")+".j")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		diags, _, _, failed := lintComputeDiags(p, lintOptions{sysmoddir: mods, checks: "L109,L110,L111,L113,L114", hasChecks: true})
		if failed {
			t.Fatalf("%s: lint failed", w)
		}
		for _, d := range diags {
			if !(d.ID == "L109" && strings.Contains(d.Message, "nodeWith")) {
				t.Errorf("%s:%d:%d: %s [%s]", w, d.Line, d.Col, d.Message, d.ID)
			}
		}
	}
}

// Every rule of the table is a removed form (M31.27, M33.21): linting the
// corpus' calls, and a bare use of each module form the corpus lacks, gives an
// L302 naming the replacement and the release, and for the corpus no deprecation, arity, argument-type, struct-field or
// unknown-member finding besides. `jennifer fix` still rewrites them
// (TestFixCorpus).
func TestFixRulesAreL302(t *testing.T) {
	mods, _ := filepath.Abs("../../modules")
	files, _ := filepath.Glob("testdata/fix/*.j")
	var msgs []string
	for _, f := range files {
		diags, _, _, failed := lintComputeDiags(f, lintOptions{sysmoddir: mods, checks: "L109,L110,L113,L114,L301,L302", hasChecks: true})
		if failed {
			t.Fatalf("%s: lint failed", f)
		}
		for _, d := range diags {
			if d.ID != "L302" {
				t.Errorf("%s:%d:%d: %s [%s]", f, d.Line, d.Col, d.Message, d.ID)
				continue
			}
			msgs = append(msgs, d.Message)
		}
	}
	all := strings.Join(msgs, "\n")
	bare := filepath.Join(t.TempDir(), "bare.j")
	for _, r := range fix.Rules {
		ns := r.Lib
		if ns == "" {
			ns = r.Module
		}
		if !strings.Contains(all, r.Message(ns)) && !(ns == "decimal" && strings.Contains(all, r.Message("dec"))) {
			use := ns + "." + r.Name + "(" + strings.TrimSuffix(strings.Repeat("null, ", r.Arity), ", ") + ");"
			if r.Field != "" {
				use = "def v as " + ns + "." + r.Name + ";\n$v." + r.Field + ";"
			}
			if err := os.WriteFile(bare, []byte("import \""+r.Module+".j\";\n"+use+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			diags, _, _, _ := lintComputeDiags(bare, lintOptions{sysmoddir: mods, checks: "L302", hasChecks: true})
			if r.Module == "" || len(diags) != 1 || !strings.Contains(diags[0].Message, r.Message(ns)) {
				t.Errorf("%q: got %v, want an L302 %q", use, diags, r.Message(ns))
			}
		}
	}
}

// removedFieldModules is where TestRemovedFieldLiteralsFail imports the
// bundled modules from.
var removedFieldModules = "../../modules"

// A literal naming a struct field 0.30.0 removed (M31.27) is an error when the
// program runs (lint's L302 names the replacement).
func TestRemovedFieldLiteralsFail(t *testing.T) {
	for _, c := range []struct{ module, lit, field string }{
		{"websocket", "websocket.Options{caCert: encoding.encode(\"utf-8\", \"x\")}", "caCert"},
		{"websocket", "websocket.Options{skipVerify: true}", "skipVerify"},
		{"http", "http.Options{allowCrossOriginRedirect: true}", "allowCrossOriginRedirect"},
	} {
		mod, _ := filepath.Abs(filepath.Join(removedFieldModules, c.module+".j"))
		src := "use encoding;\nimport \"" + mod + "\" as " + c.module + ";\n" +
			"def o as " + c.module + ".Options init " + c.lit + ";\n"
		dir := writeTemp(t, map[string]string{"app.j": src})
		var code int
		stderr := captureStderr(t, func() { code = runFile(filepath.Join(dir, "app.j"), nil, "") })
		if code == 0 || !strings.Contains(stderr, "unknown field \""+c.field+"\"") {
			t.Errorf("%s: exit %d, stderr %q, want an error naming the field", c.lit, code, stderr)
		}
	}
}

// orm's setters (M32.28) are folded only into an `orm.column` call they wrap
// directly: a schema from another function or a variable, or an options
// literal already setting the field, is listed.
func TestFixOrmSettersListed(t *testing.T) {
	_, notes, n := fixText(t, "testdata/fix/orm_setters.j")
	if want := "orm.notNull orm.notNull orm.notNull"; notes != want {
		t.Fatalf("notes %q, want %q", notes, want)
	}
	if n != 6 {
		t.Errorf("%d sites rewritten, want 6", n)
	}
	_, stderr, _ := fixRun(t, false, "testdata/fix/orm_setters.j")
	for _, w := range []string{
		"orm_setters.j:16:6: orm.notNull: the schema is not an `orm.column(s, name, kind[, opts])` call",
		"orm_setters.j:18:6: orm.notNull: the schema is not an `orm.column(s, name, kind[, opts])` call",
		"orm_setters.j:19:6: orm.notNull: the column's options literal already sets `notNull`",
	} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, stderr)
		}
	}
}

// webapi.install's guard reads the Api variable on every request while attach
// copies it at the call, so fix rewrites install only where nothing can tell
// them apart (M32.17); every other call is listed with its reason, and its
// text is left as it was.
func TestFixWebapiInstallListed(t *testing.T) {
	const head = "import \"webapi.j\" as webapi;\nimport \"web.j\" as web;\n" +
		"def api as webapi.Api init webapi.new();\ndef app as web.App init web.new();\n"
	const guard = "func g(ctx as web.Context) { return webapi.guard($api, $ctx); }\n"
	for _, tc := range []struct{ name, src, why string }{
		{"later", guard + "$app = webapi.install($api, $app, g);\n" +
			"$api = webapi.mount($api, 1, \"/v1\");\n", "`$api` may be assigned after the call"},
		{"laterfield", guard + "$app = webapi.install($api, $app, g);\n" +
			"$api.routes = [];\n", "`$api` may be assigned after the call"},
		{"infunc", guard + "func later() { $api = webapi.new(); }\n" +
			"$app = webapi.install($api, $app, g);\n", "`$api` may be assigned after the call"},
		{"inliteral", guard + "def f as func init func() { $api = webapi.new(); };\n" +
			"$app = webapi.install($api, $app, g);\n", "`$api` may be assigned after the call"},
		{"loop", guard + "for (def i in 0..2) {\n    $app = webapi.install($api, $app, g);\n" +
			"    $api = webapi.new();\n}\n", "not a top-level statement outside any loop"},
		{"guardmore", "use io;\nfunc g(ctx as web.Context) { io.printf(\"x\\n\"); return webapi.guard($api, $ctx); }\n" +
			"$app = webapi.install($api, $app, g);\n", "does more than `return webapi.guard($api, $ctx);`"},
		{"guardother", "def other as webapi.Api init webapi.new();\n" +
			"func g(ctx as web.Context) { return webapi.guard($other, $ctx); }\n" +
			"$app = webapi.install($api, $app, g);\n", "does more than"},
		{"guardused", guard + "$app = webapi.install($api, $app, g);\n$app = web.before($app, g);\n",
			"the guard function `g` is used elsewhere"},
		{"guardcall", guard + "func pick() as func { return g; }\n" +
			"$app = webapi.install($api, $app, pick());\n", "the guard argument is not the name of a function"},
		{"apicall", guard + "$app = webapi.install(webapi.new(), $app, g);\n", "the Api argument is not a variable"},
		{"swap", guard + "func mk() as web.App { $api = webapi.new(); return web.new(); }\n" +
			"$app = webapi.install($api, mk(), g);\n", "swapping the Api and the app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTemp(t, map[string]string{"main.j": head + tc.src})
			path := filepath.Join(dir, "main.j")
			_, notes, n := fixText(t, path)
			if n != 0 || notes != "webapi.install" {
				t.Fatalf("%d rewritten, notes %q; want the call listed", n, notes)
			}
			_, stderr, _ := fixRun(t, false, path)
			if !strings.Contains(stderr, tc.why) {
				t.Errorf("stderr lacks %q:\n%s", tc.why, stderr)
			}
		})
	}
}

// A byte order mark shifts no edit on line 1 and stays in the file.
func TestFixByteOrderMark(t *testing.T) {
	for _, src := range []string{
		"use channel; def c as int init channel.len(channel.make(1));\n",
		"import \"websocket.j\"; use net; def o as websocket.Options init websocket.Options{skipVerify: true};\n",
		"# pragma-jennifer-version: >=0.20.0\nuse channel;\ndef c as int init channel.len(channel.make(1));\n",
	} {
		dir := writeTemp(t, map[string]string{"plain.j": src, "bom.j": "\uFEFF" + src})
		want, stderr, _ := fixRun(t, false, filepath.Join(dir, "plain.j"))
		got, bomErr, _ := fixRun(t, false, filepath.Join(dir, "bom.j"))
		got = strings.ReplaceAll(strings.ReplaceAll(got, "\uFEFF", ""), "bom.j", "plain.j")
		if want == "" || got != want {
			t.Errorf("%q:\n%s%s\nwant\n%s%s", src, got, bomErr, want, stderr)
		}
	}
	raised, err := fix.RaisePragma("\uFEFF# pragma-jennifer-version: >=0.20.0\n", 1, "0.29.0", "")
	if err != nil || raised != "\uFEFF# pragma-jennifer-version: >=0.29.0\n" {
		t.Errorf("raised pragma: %q, %v", raised, err)
	}
}

// The search for the files that include one sees a changed file.
func TestIncludeTargetsFollowsChanges(t *testing.T) {
	dir := realPathT(writeTemp(t, map[string]string{"a.inc.j": "", "b.inc.j": "", "m.j": "include \"a.inc.j\";\n"}))
	a, b := filepath.Join(dir, "a.inc.j"), filepath.Join(dir, "b.inc.j")
	if got, _ := findIncluder(a, 0); got != filepath.Join(dir, "m.j") {
		t.Errorf("includer of a: %q", got)
	}
	writeTemp2(t, dir, map[string]string{"m.j": "# changed\ninclude \"b.inc.j\";\n"})
	if got, _ := findIncluder(a, 0); got != "" {
		t.Errorf("includer of a after the change: %q", got)
	}
	if got, _ := findIncluder(b, 0); got != filepath.Join(dir, "m.j") {
		t.Errorf("includer of b after the change: %q", got)
	}
}
