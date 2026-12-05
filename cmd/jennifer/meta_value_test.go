// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMetaResolvesInInstallingProgram: meta.call, meta.defined, meta.callMain
// and meta.definedMain resolve names in the program that installed the
// library. Called directly from a module, that is the module (and its entry
// program for the Main forms); passed as a value by the entry program and
// called from a module's lists.map, it is still the entry program.
func TestMetaResolvesInInstallingProgram(t *testing.T) {
	dir := t.TempDir()
	modSrc := `use lists;
use meta;
func modOnly() as string { return "mod"; }
export func mapBool(names as list of string, f as func(string) as bool) as list of bool {
    return lists.map($names, $f);
}
export func mapString(names as list of string, f as func(string) as string) as list of string {
    return lists.map($names, $f);
}
export func plain() as list of bool {
    return [meta.defined("mainOnly"), meta.defined("modOnly"), meta.definedMain("mainOnly"), meta.definedMain("modOnly")];
}
export func plainCall() as list of string {
    return [meta.call("modOnly"), meta.callMain("mainOnly")];
}
`
	modPath := filepath.Join(dir, "metamod.j")
	if err := os.WriteFile(modPath, []byte(modSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := fmt.Sprintf(`use testing;
use meta;
import %q as mm;
func mainOnly() as string { return "main"; }
def names as list of string init ["mainOnly", "modOnly"];
testing.assertEqual(mm.plain(), [false, true, true, false]);
testing.assertEqual(mm.plainCall(), ["mod", "main"]);
testing.assertEqual([meta.defined("mainOnly"), meta.defined("modOnly")], [true, false]);
testing.assertEqual(mm.mapBool($names, meta.defined), [true, false]);
testing.assertEqual(mm.mapBool($names, meta.definedMain), [true, false]);
testing.assertEqual(mm.mapString(["mainOnly"], meta.call), ["main"]);
testing.assertEqual(mm.mapString(["mainOnly"], meta.callMain), ["main"]);
`, modPath)
	progPath := filepath.Join(dir, "app.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("exit code %d", code)
	}
}
