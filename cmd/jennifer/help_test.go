// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// -h and --help print the subcommand's usage on stdout and exit 0 for the
// subcommands that took them as an unknown flag or a file name.
func TestSubcommandHelp(t *testing.T) {
	bin := profileBinary(t)
	for _, cmd := range []string{"run", "repl", "tokens", "ast", "fmt", "serve", "version"} {
		for _, flag := range []string{"-h", "--help"} {
			var stdout, stderr strings.Builder
			c := exec.Command(bin, cmd, flag)
			c.Stdout, c.Stderr = &stdout, &stderr
			if err := c.Run(); err != nil {
				t.Errorf("%s %s: %v\n%s", cmd, flag, err, stderr.String())
				continue
			}
			if want := "usage: jennifer " + cmd; !strings.HasPrefix(stdout.String(), want) {
				t.Errorf("%s %s: stdout %q, want it to start %q", cmd, flag, stdout.String(), want)
			}
		}
	}
}

// serve takes --vendor as run does, in both spellings, and hands it on to the
// child a --watch run starts.
func TestServeVendor(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.j")
	if err := os.WriteFile(file, []byte("def x as int init 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--vendor", "v", file}, {file, "--vendor=v"}} {
		_, _, f, err := parseServeArgs(args)
		if err != nil || f.vendor != "v" {
			t.Errorf("serve %q: %v, vendor %q", args, err, f.vendor)
			continue
		}
		if got := childRunArgs(file, f); !slices.Equal(got, []string{"run", "--vendor", "v", file}) {
			t.Errorf("serve %q: child args %q", args, got)
		}
	}
	if _, _, _, err := parseServeArgs([]string{file, "--vendor"}); err == nil {
		t.Error("serve --vendor without a directory accepted")
	}
}

// A served program imports a deck from the --vendor root.
func TestServeVendorImports(t *testing.T) {
	bin := profileBinary(t)
	dir := t.TempDir()
	deck := filepath.Join(dir, "deps", "acme", "greet")
	if err := os.MkdirAll(deck, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deck, "greet.j"),
		[]byte("export func hello() as string {\n    return \"hello from the deck\";\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "app.j")
	if err := os.WriteFile(app,
		[]byte("use io;\nimport \"@acme/greet/\";\nio.printf(\"%s\\n\", greet.hello());\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "serve", app, "--vendor", filepath.Join(dir, "deps")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hello from the deck") {
		t.Errorf("serve --vendor: %v\n%s", err, out)
	}
}
