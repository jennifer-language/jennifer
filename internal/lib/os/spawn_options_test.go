// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	stdos "os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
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
	_, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("true"), spawnOpts("inhert", "")})
	if err == nil || !strings.HasPrefix(err.Error(), `os.spawn: unknown stdout mode "inhert"`) {
		t.Fatalf("err %v", err)
	}
	if _, serr := stdos.Stat(filepath.Join(dir, "inhert")); serr == nil {
		t.Fatal("the typo created a file")
	}
	// A bad stderr mode is reported before stdout's file is created.
	_, err = spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("true"), spawnOpts("./out.log", "discrad")})
	if err == nil || !strings.HasPrefix(err.Error(), `os.spawn: unknown stderr mode "discrad"`) {
		t.Fatalf("err %v", err)
	}
	if _, serr := stdos.Stat(filepath.Join(dir, "out.log")); serr == nil {
		t.Fatal("stdout file created despite the stderr error")
	}
	// "./name" is the explicit form for a file in the working directory.
	p, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("echo", "hi"), spawnOpts("./capture", "")})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = waitFn(runtime.BuiltinCtx{}, []runtime.Value{p})
	if body, rerr := stdos.ReadFile(filepath.Join(dir, "capture")); rerr != nil || string(body) != "hi\n" {
		t.Fatalf("./capture: %q, %v", body, rerr)
	}
}

// TestSpawnRefusesOptions: the options map removed in 0.29.0 (or any other
// non-SpawnOptions second argument) is refused as the wrong options type, and
// starts no process; os.SpawnOptions{} and the alias os.spawnWith run the
// child as os.spawn without options does (M32.13).
func TestSpawnRefusesOptions(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "out.log")
	for _, c := range []struct {
		opts runtime.Value
		want string
	}{
		{optsMap("stdout", log), "os.spawn: options must be an os.SpawnOptions, got map"},
		{optsMap(), "os.spawn: options must be an os.SpawnOptions, got map"},
		{runtime.IntVal(1), "os.spawn: options must be an os.SpawnOptions, got int"},
	} {
		_, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("true"), c.opts})
		if err == nil || err.Error() != c.want {
			t.Errorf("err %v, want %q", err, c.want)
		}
	}
	if _, serr := stdos.Stat(log); serr == nil {
		t.Fatal("a refused spawn created its redirect file")
	}
	for _, args := range [][]runtime.Value{
		{stringList("echo", "hi")},
		{stringList("echo", "hi"), spawnOpts("", "")},
	} {
		p, err := spawnFn(runtime.BuiltinCtx{}, args)
		if err != nil {
			t.Fatal(err)
		}
		r, err := waitFn(runtime.BuiltinCtx{}, []runtime.Value{p})
		if out, _ := resultStdout(r); err != nil || out != "hi\n" {
			t.Errorf("%d arguments: stdout %q, %v", len(args), out, err)
		}
	}
	p, err := spawnWithFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("echo", "hi"), spawnOpts("", "")})
	if err != nil {
		t.Fatal(err)
	}
	r, err := waitFn(runtime.BuiltinCtx{}, []runtime.Value{p})
	if out, _ := resultStdout(r); err != nil || out != "hi\n" {
		t.Errorf("spawnWith: stdout %q, %v", out, err)
	}
}

// TestSpawnSameFileForBothStreams: stdout and stderr to one file (even spelled
// differently) share a descriptor, so neither stream overwrites the other.
func TestSpawnSameFileForBothStreams(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "x.log")
	p, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{
		stringList("sh", "-c", "echo OUT-LINE-ONE; echo ERR >&2; echo OUT-LINE-TWO"),
		spawnOpts(log, dir+"/./x.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := waitFn(runtime.BuiltinCtx{}, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	body, err := stdos.ReadFile(log)
	if err != nil || string(body) != "OUT-LINE-ONE\nERR\nOUT-LINE-TWO\n" {
		t.Fatalf("log = %q, %v", body, err)
	}
}
