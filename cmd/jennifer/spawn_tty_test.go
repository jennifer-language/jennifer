// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSpawnOnTerminal runs programs under a pty (util-linux `script`): a group
// child may not inherit the terminal as stdin (it would stop on SIGTTIN at its
// first read), and os.kill ends a stopped child sharing the terminal. The
// child stops itself with SIGSTOP: under script(1) this program's group is
// orphaned, where the kernel discards SIGTTIN instead of stopping.
func TestSpawnOnTerminal(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("no script(1) for a pty")
	}
	if out, err := exec.Command(script, "-qc", "test -t 0", "/dev/null").CombinedOutput(); err != nil {
		t.Skipf("script gives no pty: %v %s", err, out)
	}
	bin := profileBinary(t)
	dir := t.TempDir()
	prog := filepath.Join(dir, "p.j")
	src := `use os;
use io;
try {
    os.spawn(["sh", "-c", "read x"], os.SpawnOptions{stdin: "inherit", group: true});
    io.printf("spawned\n");
} catch (e) { io.printf("refused %s\n", $e.message); }
def p as os.Process init os.spawn(["sh", "-c", "kill -STOP $$; echo resumed"], os.SpawnOptions{stdin: "inherit"});
try { os.waitTimeout($p, 500); io.printf("not stopped\n"); } catch (e) { io.printf("stopped %s\n", $e.kind); }
os.kill($p);
try { def r as os.Result init os.waitTimeout($p, 5000); io.printf("ended %d\n", $r.exitCode); } catch (e) { io.printf("after kill %s\n", $e.kind); os.signal($p, "kill"); }
`
	if err := os.WriteFile(prog, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, "-qc", bin+" run "+prog, "/dev/null")
	cmd.Dir = dir
	done := make(chan struct{})
	var out []byte
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("hung: %s", out)
	}
	got := strings.ReplaceAll(string(out), "\r", "")
	for _, want := range []string{
		`refused os.spawn: os.SpawnOptions{group: true} cannot take stdin "inherit"`,
		"stopped timeout",
		"ended 143",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "resumed") {
		t.Errorf("the stopped child ran on after SIGTERM:\n%s", got)
	}
}
