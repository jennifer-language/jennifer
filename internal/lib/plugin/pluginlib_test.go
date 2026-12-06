// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package pluginlib_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// load is the CLI's module loader: the requirement header, then lex,
// preprocess and parse.
func load(path string) (*parser.Program, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if rerr := reqcheck.CheckRequirements(string(src), path); rerr != nil {
		return nil, rerr
	}
	toks, err := lexer.TokenizeWithFile(string(src), path)
	if err != nil {
		return nil, err
	}
	toks, err = preproc.Process(toks, filepath.Dir(path), path)
	if err != nil {
		return nil, err
	}
	return parser.ParseTokens(toks)
}

// run writes files (names may hold a '/') into a temp dir and runs main.j
// with the module system on: search path <dir>/lib, vendor root <dir>/vendor.
func run(t *testing.T, files map[string]string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	setup := func(s *interpreter.Interpreter) {
		s.Out = &buf
		stdlib.InstallAll(s)
	}
	in := interpreter.New()
	setup(in)
	in.EnableModules(dir, []string{filepath.Join(dir, "lib")}, load, setup)
	in.SetVendorRoot(filepath.Join(dir, "vendor"))
	prog, err := load(filepath.Join(dir, "main.j"))
	if err != nil {
		t.Fatalf("parse main: %v", err)
	}
	runErr := in.Run(prog)
	if runErr == nil {
		for _, e := range in.UnwaitedTaskErrors() {
			runErr = e
		}
	}
	return buf.String(), runErr
}

func expect(t *testing.T, files map[string]string, want string) {
	t.Helper()
	out, err := run(t, files)
	if err != nil {
		t.Fatalf("run: %v\noutput: %s", err, out)
	}
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

const greeter = `
export def const VERSION as string init "1.2";
export def struct Note { text as string };
export func greet(name as string) as string { return "hello " + $name; }
export func add(a as int, b as int) as int { return $a + $b; }
export func note(s as string) as Note { return Note{text: $s}; }
export func bad() as int { return helper(); }
func helper() as string { return "x"; }
`

func TestLoadCallFunctionConstant(t *testing.T) {
	expect(t, map[string]string{
		"plugins/greeter.j": greeter,
		"main.j": `use io; use plugin; use strings; use path;
def name as string init "greeter";
def m as plugin.Module init plugin.load("./plugins/" + $name + ".j");
io.printf("%s %s\n", $m.name, path.base($m.path));
io.printf("%s\n", plugin.function($m, "greet")("ann"));
def f as func(string) as string init plugin.function($m, "greet");
io.printf("%s\n", $f("bob"));
io.printf("%d\n", plugin.function($m, "add")(2, 3));
io.printf("%s\n", plugin.constant($m, "VERSION"));
io.printf("%s\n", strings.join(plugin.exports($m), ","));
io.printf("%v %v %v\n", plugin.has($m, "greet"), plugin.has($m, "helper"), plugin.has($m, "Note"));
io.printf("%s\n", plugin.function($m, "note")("x").text);
io.printf("%v\n", plugin.function($m, "add") == plugin.function($m, "add"));
`,
	}, "greeter greeter.j\nhello ann\nhello bob\n5\n1.2\nNote,VERSION,add,bad,greet,note\ntrue false true\nx\ntrue\n")
}

// Every misuse is kind "runtime"; the function's own checks (arity,
// argument and declared return types) apply as for a direct call.
func TestCallErrors(t *testing.T) {
	expect(t, map[string]string{
		"greeter.j": greeter,
		"main.j": `use io; use plugin;
def m as plugin.Module init plugin.load("./greeter.j");
try { plugin.function($m, "bad")(); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.function($m, "add")(1); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.function($m, "add")(1, "x"); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.function($m, "helper")(); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.constant($m, "greet"); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.constant($m, "NOPE"); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.function($m, "VERSION"); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.function(plugin.Module{name: "x", path: "/x.j"}, "f")(); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
`,
	}, `runtime: function "bad" must return int, got string
runtime: function "add" takes 2 parameter(s), got 1
runtime: argument 2 to "add" must be int, got string
runtime: plugin.function: module "greeter" exports no function "helper"
runtime: plugin.constant: "greet" in module "greeter" is not a constant
runtime: plugin.constant: module "greeter" exports no constant "NOPE"
runtime: plugin.function: "VERSION" in module "greeter" is not a function
runtime: plugin.function: no module is loaded from "/x.j" (a plugin.Module comes from plugin.load)
`)
}

// A module loads once: its constants initialise once, however often and
// from wherever (a static import, plugin.load, a spawned task) it is loaded.
func TestRunOnceAndTasks(t *testing.T) {
	expect(t, map[string]string{
		"iface.j": `export def struct Point { x as int, y as int };`,
		"p/shapes.j": `use io;
import "../iface.j";
def const LOADED as int init announce();
func announce() as int { io.printf("shapes init\n"); return 1; }
export func shift(p as iface.Point, d as int) as iface.Point { return iface.Point{x: $p.x + $d, y: $p.y + $d}; }
`,
		"main.j": `use io; use plugin; use task;
import "./iface.j";
import "./p/shapes.j";
def ts as list of task of int init [];
for (def k in 0..16) {
    $ts[] = spawn {
        def mm as plugin.Module init plugin.load("./p/shapes.j");
        def r as iface.Point init plugin.function($mm, "shift")(iface.Point{x: $k, y: 0}, 1);
        return $r.x;
    };
}
def sum as int init 0;
for (def t in $ts) { $sum = $sum + task.wait($t); }
io.printf("sum %d\n", $sum);
def a as plugin.Module init plugin.load("./p/shapes.j");
def b as plugin.Module init plugin.load("./p/../p/shapes.j");
io.printf("%v\n", $a == $b);
`,
	}, "shapes init\nsum 136\ntrue\n")
}

// Tasks load different plugins at once, and one loads the other's
// dependency: loads are serialised, each module still initialises once.
func TestConcurrentLoads(t *testing.T) {
	files := map[string]string{
		"dep.j": `use io; def const D as int init hi(); func hi() as int { io.printf("dep\n"); return 1; }
export func d() as int { return D; }`,
		"main.j": `use io; use plugin; use task;
def names as list of string init ["./p0.j", "./p1.j", "./p2.j", "./p3.j"];
def ts as list of task of int init [];
for (def k in 0..12) {
    $ts[] = spawn { return plugin.function(plugin.load($names[$k % 4]), "v")(); };
}
def sum as int init 0;
for (def t in $ts) { $sum = $sum + task.wait($t); }
io.printf("sum %d\n", $sum);
`,
	}
	for k := 0; k < 4; k++ {
		files["p"+string(rune('0'+k))+".j"] = `import "./dep.j"; export func v() as int { return dep.d() + ` + string(rune('0'+k)) + `; }`
	}
	expect(t, files, "dep\nsum 30\n")
}

// A thrown value crosses as it is: a struct of a module both sides import
// keeps its identity, a generic Error keeps its kind.
func TestThrowsAndStructIdentity(t *testing.T) {
	expect(t, map[string]string{
		"iface.j": `export def struct PlugError { kind as string, message as string, code as int };`,
		"p.j": `import "./iface.j";
export func fail(c as int) { throw iface.PlugError{kind: "p", message: "failed", code: $c}; }
export func plain() { throw Error{kind: "limit", message: "too big"}; }
`,
		"main.j": `use io; use plugin;
import "./iface.j";
def m as plugin.Module init plugin.load("./p.j");
try { plugin.function($m, "fail")(7); } catch (e) {
    def pe as iface.PlugError init $e;
    io.printf("%s %d\n", $pe.kind, $pe.code);
}
try { plugin.function($m, "plain")(); } catch (e) { io.printf("%s %s\n", $e.kind, $e.message); }
`,
	}, "p 7\nlimit too big\n")
}

// A load that fails is kind "plugin" with the plugin's message and, where
// the fault is in the plugin, its position; a generic kind passes through.
func TestLoadErrors(t *testing.T) {
	out, err := run(t, map[string]string{
		"p/broken.j":    `export func f() as int { return 1 +; }`,
		"p/old.j":       "# pragma-jennifer-version: >=0.1.0 <0.2.0\nexport func f() as int { return 1; }\n",
		"p/badcap.j":    "# pragma-jennifer-capability: teleport\nexport func f() as int { return 1; }\n",
		"p/cyca.j":      `import "./cycb.j"; export func f() as int { return 1; }`,
		"p/cycb.j":      `import "./cyca.j"; export func g() as int { return 1; }`,
		"p/initload.j":  `use plugin; def const M as plugin.Module init plugin.load("./cyca.j"); export func f() as int { return 1; }`,
		"p/initthrow.j": `def const X as int init boom(); func boom() as int { throw Error{kind: "custom", message: "nope"}; }`,
		"p/initlimit.j": `def const X as int init boom(); func boom() as int { throw Error{kind: "limit", message: "cap"}; }`,
		"p/script.j":    `def x as int init 1;`,
		"main.j": `use io; use plugin;
for (def n in ["./p/missing.j", "./p/broken.j", "./p/old.j", "./p/badcap.j", "./p/cyca.j", "./p/initload.j",
        "./p/initthrow.j", "./p/initlimit.j", "./p/script.j", "p/../x.j", "./p/broken.txt", "@none/x"]) {
    try { plugin.load($n); io.printf("%s loaded\n", $n); } catch (e) { io.printf("%s %s %s\n", $n, $e.kind, path.base($e.file)); }
}
use path;
`,
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	want := []string{
		"./p/missing.j plugin main.j",
		"./p/broken.j plugin main.j", // a parse error names its file in the message
		"./p/old.j plugin main.j",
		"./p/badcap.j plugin main.j",
		"./p/cyca.j plugin cycb.j",
		"./p/initload.j plugin initload.j",
		"./p/initthrow.j plugin initthrow.j",
		"./p/initlimit.j limit initlimit.j",
		"./p/script.j plugin script.j",
		"p/../x.j plugin main.j",
		"./p/broken.txt plugin main.j",
		"@none/x plugin main.j",
	}
	if got := strings.Split(strings.TrimSpace(out), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
	}
}

// A path resolves as an import in the calling file would: relative to the
// module that calls plugin.load, a bare name on the search path, `@scope/pkg`
// under the vendor root.
func TestPathResolution(t *testing.T) {
	expect(t, map[string]string{
		"p/loader.j": `use plugin;
export func sibling(n as string) as plugin.Module { return plugin.load("./" + $n + ".j"); }`,
		"p/q.j":                   `export func id() as string { return "p/q"; }`,
		"q.j":                     `export func id() as string { return "q"; }`,
		"lib/tools/hammer.j":      `export func id() as string { return "hammer"; }`,
		"vendor/acme/tool/tool.j": `export func id() as string { return "acme"; }`,
		"main.j": `use io; use plugin;
def l as plugin.Module init plugin.load("./p/loader.j");
io.printf("%s\n", plugin.function(plugin.function($l, "sibling")("q"), "id")());
io.printf("%s\n", plugin.function(plugin.load("./q.j"), "id")());
io.printf("%s\n", plugin.function(plugin.load("tools/hammer.j"), "id")());
io.printf("%s\n", plugin.function(plugin.load("@acme/tool"), "id")());
`,
	}, "p/q\nq\nhammer\nacme\n")
}

func TestArgumentErrors(t *testing.T) {
	expect(t, map[string]string{
		"main.j": `use io; use plugin;
try { plugin.load(1); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
try { plugin.exports("x"); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
`,
	}, "runtime: plugin.load: path must be string, got int\nruntime: plugin.exports: argument 1 must be plugin.Module, got string\n")
}

// The example plugin host (examples/plugin/), as CI smoke-runs it.
func TestExampleProgram(t *testing.T) {
	mainPath, err := filepath.Abs(filepath.Join("..", "..", "..", "examples", "plugin", "main.j"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	setup := func(s *interpreter.Interpreter) {
		s.Out = &buf
		stdlib.InstallAll(s)
	}
	in := interpreter.New()
	setup(in)
	in.EnableModules(filepath.Dir(mainPath), nil, load, setup)
	prog, err := load(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v\n%s", err, buf.String())
	}
	want := `banner: exports TITLE
circle: exports TITLE, measure
circle: area(2) = 12.57
circle: refused -1.0: negative radius
square: exports TITLE, measure
square: area(2) = 4.00
missing: not loaded
`
	if buf.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", buf.String(), want)
	}
}

// plugin.call is gone: plugin.function(m, name)(args...) is the one way to
// call an export by name.
func TestNoCall(t *testing.T) {
	_, err := run(t, map[string]string{
		"greeter.j": greeter,
		"main.j": `use plugin;
def m as plugin.Module init plugin.load("./greeter.j");
plugin.call($m, "greet", "ann");
`,
	})
	if err == nil || !strings.Contains(err.Error(), `unknown function "call"`) {
		t.Errorf("plugin.call: %v, want an unknown function", err)
	}
}
