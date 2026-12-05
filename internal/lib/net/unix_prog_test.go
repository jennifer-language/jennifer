// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package netlib_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnixSocketsProgram: a Jennifer program listens on a socket in a temp
// dir and a spawned task connects; the pair exchanges bytes, a temp file's
// descriptor (read back through fdToFile) and a listener's descriptor
// (accepted on through fdToListener), a datagram over unixgram:, the peer's
// credentials, and a readWithFds woken by task.cancel.
func TestUnixSocketsProgram(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("from the file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runProg(t, fmt.Sprintf(`
		use io; use net; use task; use fs; use encoding;
		def dir as string init %q;
		def path as string init $dir + "/s.sock";
		def l as net.Listener init net.listen("unix:" + $path);
		io.printf("%%v;", net.address($l) == $path);
		def t as task of string init spawn {
			def c as net.Conn init net.connect("unix:" + $path);
			net.writeBytes($c, encoding.encode("utf-8", "hi"));
			def r as net.FdRead init net.readWithFds($c, 16);
			def f as fs.File init net.fdToFile($r.fds[0], "read");
			def text as string init fs.readLine($f);
			fs.close($f);
			def l2 as net.Listener init net.fdToListener($r.fds[1]);
			def c3 as net.Conn init net.accept($l2);
			def via as bytes init net.readN($c3, 3);
			net.close($c3);
			net.close($l2);
			net.close($c);
			return encoding.decode("utf-8", $r.data) + ":" + $text + ":" + encoding.decode("utf-8", $via);
		};
		def s as net.Conn init net.accept($l);
		io.printf("%%s;", encoding.decode("utf-8", net.readN($s, 2)));
		def cred as net.Cred init net.peerCred($s);
		io.printf("%%v;", $cred.pid > 0);
		def tf as fs.File init fs.open($dir + "/f.txt", "read");
		def fileFd as net.Fd init net.fdOf($tf);
		fs.close($tf);
		def lisFd as net.Fd init net.fdOf($l);
		net.writeWithFds($s, encoding.encode("utf-8", "fds"), [$fileFd, $lisFd]);
		net.closeFd($fileFd);
		net.closeFd($lisFd);
		def c2 as net.Conn init net.connect("unix:" + $path);
		net.writeBytes($c2, encoding.encode("utf-8", "abc"));
		io.printf("%%s;", task.wait($t));
		net.close($c2);

		def a as net.UDPSocket init net.listenUDP("unixgram:" + $dir + "/d.sock");
		def u as net.UDPSocket init net.listenUDP("unixgram:");
		net.sendTo($u, "unixgram:" + $dir + "/d.sock", encoding.encode("utf-8", "dg"));
		def dg as net.Datagram init net.recvFrom($a, 16);
		io.printf("%%s %%v;", encoding.decode("utf-8", $dg.data), $dg.peer == "");
		net.close($u);
		net.close($a);

		# A fresh pair whose peer stays open: $s's peer closed, so a read on it
		# would see end of stream instead of waiting to be cancelled.
		def idle as net.Conn init net.connect("unix:" + $path);
		def quiet as net.Conn init net.accept($l);
		def w as task of int init spawn {
			def r as net.FdRead init net.readWithFds($quiet, 16);
			return len($r.data);
		};
		task.cancel($w);
		try { task.wait($w); io.printf("returned;"); } catch (e) { io.printf("%%s;", $e.kind); }
		net.close($quiet);
		net.close($idle);
		try { net.connect("unix:"); } catch (e) { io.printf("%%s;", $e.kind); }
		net.close($s);
		net.close($l);
		io.printf("%%v", fs.exists($path));
	`, dir))
	if err != nil {
		t.Fatalf("run: %v (out=%q)", err, out)
	}
	want := "true;hi;true;fds:from the file:abc;dg true;cancelled;runtime;false"
	if out != want {
		t.Fatalf("got  %q\nwant %q", out, want)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("left in the temp dir: %s", strings.Join(names, ", "))
	}
}
