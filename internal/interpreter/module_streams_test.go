// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// A module writes where the entry program does (`profile` moves program
// output to stderr; a test captures it), not to the process's stdout.
func TestModuleWritesToTheEntryProgramsOut(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"main.j": "use io;\nimport \"./m.j\";\nio.printf(\"main\\n\");\nm.hello();\n",
		"m.j":    "use io;\nexport func hello() { io.printf(\"hello\\n\"); }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	in := interpreter.New()
	in.Out = &buf
	stdlib.InstallAll(in)
	in.EnableModules(dir, nil, moduleProgram, func(s *interpreter.Interpreter) { stdlib.InstallAll(s) })
	prog, err := moduleProgram(filepath.Join(dir, "main.j"))
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "main\nhello\n" {
		t.Errorf("Out = %q, want the module's lines too", got)
	}
}
