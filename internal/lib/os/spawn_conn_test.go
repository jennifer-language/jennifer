// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package oslib

import (
	"bytes"
	stdos "os"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	encodinglib "jennifer-lang.dev/jennifer/internal/lib/encoding"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	netlib "jennifer-lang.dev/jennifer/internal/lib/net"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

const connPrelude = `use io; use os; use net; use encoding; use task;
func b(s as string) as bytes { return encoding.encode("utf-8", $s); }
func text(raw as bytes) as string { return encoding.decode("utf-8", $raw); }
func start(argv as list of string) as os.Process { return os.spawn($argv, os.SpawnOptions{stdio: "conn"}); }
`

func runConn(t *testing.T, src string) (string, error) {
	t.Helper()
	prog, err := parser.Parse(connPrelude + src)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	in := interpreter.New()
	in.Out = &out
	for _, install := range []func(runtime.Registry){iolib.Install, Install, netlib.Install, encodinglib.Install, tasklib.Install} {
		install(in)
	}
	err = in.Run(prog)
	return out.String(), err
}

// os.SpawnOptions.stdio "conn" (M33.16).
func TestSpawnConn(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"interleaved, then half-closed", `
			def p as os.Process init start(["sh", "-c", "while read l; do echo \"got $l\"; done; echo bye; echo err >&2; exit 3"]);
			net.writeBytes($p.conn, b("one\n"));
			io.printf("%s", text(net.readN($p.conn, 8)));
			net.writeBytes($p.conn, b("two\n"));
			net.closeWrite($p.conn);
			net.closeWrite($p.conn);
			io.printf("%s", text(net.readAll($p.conn)));
			def r as os.Result init os.wait($p);
			io.printf("%d [%s] [%s]", $r.exitCode, $r.stdout, $r.stderr);`,
			"got one\ngot two\nbye\n3 [] [err\n]"},
		{"closing the connection ends the child, also with a later child running", `
			def p as os.Process init start(["cat"]);
			def q as os.Process init os.spawn(["sleep", "60"]);
			def r as os.Process init start(["cat"]);
			net.close($p.conn);
			net.close($p.conn);
			io.printf("%d ", os.waitTimeout($p, 20000).exitCode);
			net.close($r.conn);
			io.printf("%d", os.waitTimeout($r, 20000).exitCode);
			os.kill($q);`, "0 0"},
		{"a read deadline, then a killed child", `
			def p as os.Process init os.spawn(["sleep", "60"], os.SpawnOptions{stdio: "conn", group: true});
			net.setReadDeadline($p.conn, 30);
			try { net.readBytes($p.conn, 1); } catch (e) { io.printf("%s ", $e.kind); }
			net.setReadDeadline($p.conn, 0);
			os.signal($p, "kill");
			io.printf("%d %d", len(net.readBytes($p.conn, 1)), os.wait($p).exitCode);`, "timeout 0 137"},
		{"a child that ends mid-read", `
			def p as os.Process init start(["sh", "-c", "printf ab; exit 7"]);
			try { net.readN($p.conn, 4); } catch (e) { io.printf("%s: %s ", $e.kind, $e.message); }
			io.printf("%d", os.wait($p).exitCode);`, "closed: net.readN: connection closed after 2 of 4 bytes 7"},
		{"output of a child that left input unread", `
			def p as os.Process init start(["head", "-c", "2"]);
			net.writeBytes($p.conn, b("abcdef"));
			os.wait($p);
			io.printf("%s ", text(net.readAll($p.conn)));
			try { net.writeBytes($p.conn, b("x")); } catch (e) { io.printf("%s %s", $e.kind, $e.reason); }
			net.closeWrite($p.conn);`, "ab net reset"},
		{"stderr to its own place", `
			def p as os.Process init os.spawn(["sh", "-c", "echo x >&2; echo y"], os.SpawnOptions{stdio: "conn", stderr: "discard"});
			io.printf("%s[%s]", text(net.readAll($p.conn)), os.wait($p).stderr);`, "y\n[]"},
		{"no connection without stdio", `
			def p as os.Process init os.spawn(["true"]);
			try { net.readBytes($p.conn, 1); } catch (e) { io.printf("%s ", $e.kind); }
			net.close($p.conn);
			def zero as os.Process;
			io.printf("%d %d", os.wait($p).exitCode, $zero.conn.id);`, "closed 0 0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if out, err := runConn(t, c.src); err != nil || out != c.want {
				t.Errorf("%q, %v\nwant %q", out, err, c.want)
			}
		})
	}
}

// Every byte value crosses both ways, more of them than the socket buffers hold.
func TestSpawnConnLarge(t *testing.T) {
	out, err := runConn(t, `
		def data as bytes;
		for (def i in 0..256) { $data[] = $i; }
		def big as bytes;
		for (def i in 0..12000) { for (def x in $data) { $big[] = $x; } }
		def p as os.Process init start(["cat"]);
		def c as net.Conn init $p.conn;
		def w as task of int init spawn { net.writeBytes($c, $big); net.closeWrite($c); return 1; };
		def back as bytes init net.readAll($c);
		task.wait($w);
		net.close($c);
		io.printf("%d %t %d", len($back), $back == $big, os.wait($p).exitCode);`)
	if err != nil || out != "3072000 true 0" {
		t.Errorf("%q, %v", out, err)
	}
}

func TestSpawnConnRefused(t *testing.T) {
	for opts, want := range map[string]string{
		`stdio: "pipe"`:                       `unknown stdio mode "pipe"; known: conn`,
		`stdio: "conn", stdin: "inherit"`:     `stdin "inherit": stdio "conn" already sets the child's stdin`,
		`stdio: "conn", stdout: "discard"`:    `stdout "discard": stdio "conn" already sets the child's stdout`,
		`stdio: "conn", stdout: "./no.log"`:   `already sets the child's stdout`,
		`stdio: "conn", input: b("x")`:        `write to the process's conn`,
		`stdio: "conn", stderr: "nowhere"`:    `nowhere`,
		`stdio: "conn", dir: "/no/such/dir1"`: `does not exist`,
	} {
		_, err := runConn(t, `os.spawn(["true"], os.SpawnOptions{`+opts+`});`)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", opts, err, want)
		}
	}
	if _, err := stdos.Stat("no.log"); err == nil {
		t.Error("a refused spawn created its log file")
	}
}

// Neither a child that ran nor one that could not start leaves a descriptor.
func TestSpawnConnDescriptors(t *testing.T) {
	const rounds = `for (def i in 0..20) {
		try { start(["/no/such/program"]); } catch (e) { }
		def p as os.Process init start(["cat"]);
		net.close($p.conn);
		os.wait($p);
		os.release($p);
	}`
	count := func() int {
		if _, err := runConn(t, rounds); err != nil {
			t.Fatal(err)
		}
		fds, err := stdos.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		return len(fds)
	}
	if first, second := count(), count(); second > first+5 {
		t.Errorf("%d descriptors open, then %d", first, second)
	}
}
