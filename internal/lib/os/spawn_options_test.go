// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	stdos "os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// TestSpawnModeTypoErrors: a stream value that is neither a keyword nor a path
// containing a separator is an error and creates no file.
func TestSpawnModeTypoErrors(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	wd, _ := stdos.Getwd()
	if err := stdos.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer stdos.Chdir(wd)
	_, err := spawnWithFn(interpreter.BuiltinCtx{}, []interpreter.Value{stringList("true"), spawnOpts("inhert", "")})
	if err == nil || !strings.HasPrefix(err.Error(), `os.spawnWith: unknown stdout mode "inhert"`) {
		t.Fatalf("err %v", err)
	}
	if _, serr := stdos.Stat(filepath.Join(dir, "inhert")); serr == nil {
		t.Fatal("the typo created a file")
	}
	// A bad stderr mode is reported before stdout's file is created.
	_, err = spawnWithFn(interpreter.BuiltinCtx{}, []interpreter.Value{stringList("true"), spawnOpts("./out.log", "discrad")})
	if err == nil || !strings.HasPrefix(err.Error(), `os.spawnWith: unknown stderr mode "discrad"`) {
		t.Fatalf("err %v", err)
	}
	if _, serr := stdos.Stat(filepath.Join(dir, "out.log")); serr == nil {
		t.Fatal("stdout file created despite the stderr error")
	}
	// "./name" is the explicit form for a file in the working directory.
	p, err := spawnWithFn(interpreter.BuiltinCtx{}, []interpreter.Value{stringList("echo", "hi"), spawnOpts("./capture", "")})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = waitFn(interpreter.BuiltinCtx{}, []interpreter.Value{p})
	if body, rerr := stdos.ReadFile(filepath.Join(dir, "capture")); rerr != nil || string(body) != "hi\n" {
		t.Fatalf("./capture: %q, %v", body, rerr)
	}
}

// TestSpawnRefusesOptions: the options map removed in 0.29.0 (or any second
// argument) is refused, naming os.spawnWith, and starts no process.
func TestSpawnRefusesOptions(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "out.log")
	const want = "os.spawn expects 1 argument (argv list), got 2; for stream modes, write os.spawnWith(argv, os.SpawnOptions{stdout: ..., stderr: ...})"
	for _, opts := range []interpreter.Value{
		optsMap("stdout", log),
		optsMap(),
		interpreter.IntVal(1),
		spawnOpts("discard", ""),
	} {
		_, err := spawnFn(interpreter.BuiltinCtx{}, []interpreter.Value{stringList("true"), opts})
		if err == nil || err.Error() != want {
			t.Errorf("err %v, want %q", err, want)
		}
	}
	if _, serr := stdos.Stat(log); serr == nil {
		t.Fatal("a refused spawn created its redirect file")
	}
}

// TestSpawnSameFileForBothStreams: stdout and stderr to one file (even spelled
// differently) share a descriptor, so neither stream overwrites the other.
func TestSpawnSameFileForBothStreams(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "x.log")
	p, err := spawnWithFn(interpreter.BuiltinCtx{}, []interpreter.Value{
		stringList("sh", "-c", "echo OUT-LINE-ONE; echo ERR >&2; echo OUT-LINE-TWO"),
		spawnOpts(log, dir+"/./x.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waitFn(interpreter.BuiltinCtx{}, []interpreter.Value{p}); err != nil {
		t.Fatal(err)
	}
	body, err := stdos.ReadFile(log)
	if err != nil || string(body) != "OUT-LINE-ONE\nERR\nOUT-LINE-TWO\n" {
		t.Fatalf("log = %q, %v", body, err)
	}
}
