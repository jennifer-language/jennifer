// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"bytes"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// TestExamples runs every *.j file under ../../examples/ and asserts its stdout
// matches the corresponding file under ../../examples/expected/.
// Files without a matching expected/ file are skipped (lets us add WIP examples).
func TestExamples(t *testing.T) {
	// Locate the examples directory relative to this test file.
	// `go test` runs with cwd = package dir, so we walk up to repo root.
	root, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatalf("locate examples: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read examples dir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".j") {
			continue
		}
		name := e.Name()
		t.Run(name, func(t *testing.T) {
			srcPath := filepath.Join(root, name)
			expectedPath := filepath.Join(root, "expected", strings.TrimSuffix(name, ".j")+".txt")
			expected, err := os.ReadFile(expectedPath)
			if err != nil {
				t.Skipf("no expected file at %s: %v", expectedPath, err)
				return
			}
			src, err := os.ReadFile(srcPath)
			if err != nil {
				t.Fatalf("read %s: %v", srcPath, err)
			}
			absPath, _ := filepath.Abs(srcPath)
			tokens, err := lexer.TokenizeWithFile(string(src), absPath)
			if err != nil {
				t.Fatalf("lex %s: %v", name, err)
			}
			tokens, err = preproc.Process(tokens, filepath.Dir(absPath), absPath)
			if err != nil {
				t.Fatalf("preproc %s: %v", name, err)
			}
			prog, err := parser.ParseTokens(tokens)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			in := interpreter.New()
			var buf bytes.Buffer
			in.Out = &buf
			stdlib.InstallAll(in)
			if err := in.Run(prog); err != nil {
				t.Fatalf("run %s: %v", name, err)
			}
			expected = hostGolden(name, expected)
			if buf.String() != string(expected) {
				t.Errorf("%s output mismatch:\n--- got ---\n%s\n--- want ---\n%s", name, buf.String(), string(expected))
			}
		})
	}
}

// hostGolden adapts a golden that prints the host: osinfo.j's is recorded on
// linux/amd64 and prints os.ARCH, so on another architecture (GOARCH=386 runs
// natively on amd64; the 32-bit targets of M29.6) the arch lines name it.
func hostGolden(name string, expected []byte) []byte {
	if name != "osinfo.j" || goruntime.GOARCH == "amd64" {
		return expected
	}
	return []byte(strings.ReplaceAll(string(expected), "= amd64\n", "= "+goruntime.GOARCH+"\n"))
}
