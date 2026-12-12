// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// A `MODULE_test.j` overlay is spliced onto its `MODULE.j` so the test methods
// reach the module's private names by bare identifier, and the combined
// program is run as the module it tests (so `export` is legal).
func TestModuleTestOverlaySplicesModule(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calc.j"), []byte(
		`export func add(a as int, b as int) { return $a + $b; }
func secret() { return 42; }
def const BASE as int init 100;`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "calc_test.j"), []byte(
		`use testing;
func testPublic() { testing.assertEqual(add(2, 3), 5); }
func testPrivate() { testing.assertEqual(secret(), 42); }`), 0o644); err != nil {
		t.Fatal(err)
	}

	in, code := loadForTest(filepath.Join(dir, "calc_test.j"))
	if in == nil || code != testExitPass {
		t.Fatalf("loadForTest returned code %d", code)
	}
	// The test methods are hoisted...
	for _, name := range []string{"testPublic", "testPrivate"} {
		if !hasMethod(in, name) {
			t.Errorf("test method %q not discovered", name)
		}
	}
	// ...and the module's private names were spliced in (reachable by bare
	// identifier). A private test running secret()/BASE proves it end to end.
	if !hasMethod(in, "secret") {
		t.Errorf("module private method `secret` not spliced into scope")
	}
	if _, err := in.CallByName("testPrivate"); err != nil {
		t.Errorf("white-box test reading a private name failed: %v", err)
	}
}

// A module that itself `import`s a sibling module can be tested through its
// overlay: the test path enables the module system, so the spliced module's
// own imports resolve (local, relative to the test file's directory).
func TestOverlayModuleImportsSibling(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dep.j"), []byte(
		`export func base() { return 40; }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.j"), []byte(
		`import "./dep.j" as dep;
export func answer() { return dep.base() + 2; }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mod_test.j"), []byte(
		`use testing;
func testAnswer() { testing.assertEqual(answer(), 42); }`), 0o644); err != nil {
		t.Fatal(err)
	}
	in, code := loadForTest(filepath.Join(dir, "mod_test.j"))
	if in == nil || code != testExitPass {
		t.Fatalf("loadForTest returned code %d (module-importing-module overlay)", code)
	}
	if _, err := in.CallByName("testAnswer"); err != nil {
		t.Errorf("overlay whose module imports a sibling failed: %v", err)
	}
}

// Every shipped white-box overlay (modules/*_test.j) is spliced onto its
// sibling module, loaded, and has all of its `test*` methods run (with
// setUp/tearDown around each, matching `jennifer test`). One data-driven guard
// covers the whole modules/ tree, so a new module's overlay is exercised
// automatically once it lands - and a module drifting out of sync with its
// overlay fails here.
func TestShippedModuleOverlays(t *testing.T) {
	overlays, err := filepath.Glob(filepath.Join("..", "..", "modules", "*_test.j"))
	if err != nil {
		t.Fatal(err)
	}
	// A broken glob (wrong relative path) would otherwise pass vacuously; the
	// shipped set is far larger than this floor.
	if len(overlays) < 40 {
		t.Fatalf("expected the full set of module overlays, found only %d", len(overlays))
	}
	// The modules' timeBudget reads the slowdown; under -race the interpreter
	// runs in this instrumented binary, several times slower (M31.29).
	t.Setenv(testslow.Env, strconv.FormatFloat(testslow.Factor()*raceScale, 'g', -1, 64))
	for _, overlay := range overlays {
		name := strings.TrimSuffix(filepath.Base(overlay), "_test.j")
		t.Run(name, func(t *testing.T) {
			in, code := loadForTest(overlay)
			if in == nil || code != testExitPass {
				t.Fatalf("overlay failed to load: code %d", code)
			}
			tests := discoverTests(in, nil)
			if len(tests) == 0 {
				t.Fatalf("no test methods (default `test*` convention) found")
			}
			hasSetUp := hasMethod(in, "setUp")
			hasTearDown := hasMethod(in, "tearDown")
			for _, m := range tests {
				if hasSetUp {
					if _, err := in.CallByName("setUp"); err != nil {
						t.Errorf("%s: setUp failed: %v", m, err)
						continue
					}
				}
				if _, err := in.CallByName(m); err != nil {
					t.Errorf("%s: %v", m, err)
				}
				if hasTearDown {
					if _, err := in.CallByName("tearDown"); err != nil {
						t.Errorf("%s: tearDown failed: %v", m, err)
					}
				}
			}
		})
	}
}

// A plain test file with no sibling module keeps working (no overlay spliced),
// and its own `export` is still rejected (it is not a module).
func TestNonOverlayTestFileUnaffected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain_test.j"), []byte(
		`use testing;
func testOk() { testing.assertEqual(1, 1); }`), 0o644); err != nil {
		t.Fatal(err)
	}
	in, code := loadForTest(filepath.Join(dir, "plain_test.j"))
	if in == nil || code != testExitPass {
		t.Fatalf("plain test file failed to load: code %d", code)
	}
	if !hasMethod(in, "testOk") {
		t.Errorf("test method not discovered in plain test file")
	}
}

// The overlay's own `use` / `import`s would satisfy a namespace the module
// forgot to declare, so the suite would pass while a real import of the module
// fails. The runner checks the module alone first and refuses to run it.
func TestModuleTestOverlayRejectsUndeclaredNamespace(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"n.j":      "export func shout(s as string) { return strings.upper($s) + helper.tag(); }\n",
		"helper.j": "export func tag() { return \"!\"; }\n",
		"n_test.j": "use strings;\nuse testing;\nimport \"./helper.j\" as helper;\n" +
			"func testShout() { testing.assertEqual(shout(\"hi\"), \"HI!\"); }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, code := loadForTest(filepath.Join(dir, "n_test.j")); code != testExitFailure {
		t.Errorf("a module missing its own `use` / `import` loaded with code %d, want %d", code, testExitFailure)
	}
	// Declaring them in the module makes it load.
	if err := os.WriteFile(filepath.Join(dir, "n.j"), []byte("use strings;\nimport \"./helper.j\" as helper;\n"+
		"export func shout(s as string) { return strings.upper($s) + helper.tag(); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(filepath.Join(dir, "n_test.j")); code != testExitPass {
		t.Errorf("a module declaring its namespaces loaded with code %d", code)
	}
}
