// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package oslib

import (
	stdos "os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// A child stopped by SIGTSTP / SIGTTIN keeps a SIGTERM pending until it runs
// again: os.kill and os.signal's terminating names follow it with SIGCONT.

// stoppedChild spawns `sleep 30` (in its own group when group is set), stops
// it with SIGSTOP and waits until /proc shows it stopped.
func stoppedChild(t *testing.T, group bool) (runtime.Value, int) {
	t.Helper()
	var fields []runtime.StructField
	if group {
		fields = append(fields, groupOpt)
	}
	p, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("sleep", "30"), spawnOptsWith(fields...)})
	if err != nil {
		t.Fatal(err)
	}
	pid := 0
	for _, f := range p.Fields() {
		if f.Name == "pid" {
			pid = int(f.Value.Int())
		}
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(testslow.Scale(5 * time.Second))
	for time.Now().Before(deadline) {
		b, _ := stdos.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if i := strings.LastIndexByte(string(b), ')'); i >= 0 && i+2 < len(b) && b[i+2] == 'T' {
			return p, pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pid %d did not stop", pid)
	return p, pid
}

func TestKillEndsStoppedChild(t *testing.T) {
	skipIfNotLinux(t)
	for _, group := range []bool{false, true} {
		p, pid := stoppedChild(t, group)
		if _, err := killFn(runtime.BuiltinCtx{}, []runtime.Value{p}); err != nil {
			t.Fatal(err)
		}
		awaitDead(t, pid)
		_, _ = releaseFn(runtime.BuiltinCtx{}, []runtime.Value{p})
	}
}

func TestSignalEndsStoppedChild(t *testing.T) {
	skipIfNotLinux(t)
	for _, name := range []string{"term", "int", "hup", "quit"} {
		for _, group := range []bool{false, true} {
			p, pid := stoppedChild(t, group)
			sendSig(t, p, name)
			awaitDead(t, pid)
			_, _ = releaseFn(runtime.BuiltinCtx{}, []runtime.Value{p})
		}
	}
}

// TestSpawnGroupInheritRefused: group with stdin "inherit" is refused as
// "runtime" before the child starts, terminal or not.
func TestSpawnGroupInheritRefused(t *testing.T) {
	skipIfNotLinux(t)
	_, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("true"), spawnOptsWith(stdinField("inherit"), groupOpt)})
	want := `os.spawn: os.SpawnOptions{group: true} cannot take stdin "inherit"`
	if err == nil || !strings.HasPrefix(err.Error(), want) || kindOf(err) != "" {
		t.Errorf("err %v (kind %q), want runtime %q", err, kindOf(err), want)
	}
}

// TestSpawnEmptyModeNoPathHint: an unknown mode suggests its ./ spelling, an
// empty one does not ("(./)").
func TestSpawnEmptyModeNoPathHint(t *testing.T) {
	for _, c := range []struct{ mode, hint string }{{"", ""}, {"inhert", " (./inhert)"}} {
		if err := checkStdinMode("os.spawn", c.mode); err == nil || !strings.HasSuffix(err.Error(), "containing /"+c.hint) {
			t.Errorf("stdin %q: %v", c.mode, err)
		}
		if err := checkSpawnMode("os.spawn", "stdout", c.mode); err == nil || !strings.HasSuffix(err.Error(), "containing /"+c.hint) {
			t.Errorf("stdout %q: %v", c.mode, err)
		}
	}
}
