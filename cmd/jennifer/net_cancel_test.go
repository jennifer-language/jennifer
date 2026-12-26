// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestNetReadEndsOnCancel: task.cancel ends a read blocked on a peer that
// trickles a byte now and then (so the idle deadline never fires), for each
// read path - readBytes, readN (a Content-Length body) and readAll (a body to
// EOF) - and the task's socket is closed, not left to the peer. The peer
// trickles until the client closes or the test ends, so only the cancel can
// end a read; before each cancel the program waits for a byte on a control
// connection, which the server writes once it has read that request.
func TestNetReadEndsOnCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	stop := make(chan struct{})
	defer close(stop)
	// ctlConn is the program's control connection, accepted before any request.
	ctlConn := make(chan net.Conn, 1)
	go func() {
		c, err := ctl.Accept()
		if err != nil {
			return
		}
		ctlConn <- c
	}()
	var ctlMu sync.Mutex
	var ctlC net.Conn
	requested := func() {
		ctlMu.Lock()
		defer ctlMu.Unlock()
		if ctlC == nil {
			select {
			case ctlC = <-ctlConn:
			case <-stop:
				return
			}
		}
		ctlC.Write([]byte("r"))
	}
	closed := make(chan struct{}, 3)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 4096)
				n, _ := c.Read(buf)
				head := "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n"
				if strings.Contains(string(buf[:n]), "/eof") {
					head = "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n"
				}
				if strings.Contains(string(buf[:n]), "/raw") {
					head = ""
				}
				c.Write([]byte(head))
				requested()
				tick := time.NewTicker(100 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-stop:
						return
					case <-tick.C:
					}
					if _, err := c.Write([]byte("x")); err != nil {
						closed <- struct{}{}
						return
					}
				}
			}(c)
		}
	}()
	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	prog := fmt.Sprintf(`use testing;
use task;
use net;
use convert;
use encoding;
import %q as http;

func fetch(url as string) {
    def o as http.Options;
    $o.timeoutMs = 5000;
    return http.send("GET", $url, {}, "", $o).status;
}

func readRaw(address as string) {
    def c as net.Conn init net.connect($address, net.ConnectOptions{timeoutMs: 5000});
    defer net.close($c);
    net.writeBytes($c, encoding.encode("utf-8", "GET /raw HTTP/1.1\r\n\r\n"));
    while (true) {
        net.readBytes($c, 100000);
    }
    return 0;
}

def ctl as net.Conn init net.connect(%q);

func cancelled(sock as net.Conn, t as task of int) {
    net.readN($sock, 1);
    task.cancel($t);
    def msg as string init "";
    try {
        task.waitTimeout($t, %d);
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    return $msg;
}

for (def path in ["/length", "/eof"]) {
    def url as string init "http://%s" + $path;
    def t as task of int init spawn { return fetch($url); };
    testing.assertContains(cancelled($ctl, $t), "task cancelled");
}
def addr as string init %q;
def r as task of int init spawn { return readRaw($addr); };
testing.assertContains(cancelled($ctl, $r), "task cancelled");
`, httpMod, ctl.Addr().String(), testslow.Scale(5*time.Second).Milliseconds(), addr, addr)
	path := filepath.Join(t.TempDir(), "cancel.j")
	if err := os.WriteFile(path, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(path); code != testExitPass {
		t.Fatalf("cancel.j failed with code %d", code)
	}
	// each closed socket shows at the peer as a failed write
	deadline := time.After(testslow.Scale(10 * time.Second))
	for n := 0; n < 3; n++ {
		select {
		case <-closed:
		case <-deadline:
			t.Fatalf("%d of 3 connections closed after the cancel", n)
		}
	}
}

// TestCancelReachesModuleCode: task.cancel stops a spawned task while it runs
// in an imported module's function - a sleep and a loop there - not only in
// the program's own code. Each function signals on a channel once it runs, and
// the sleep outlasts any test, so only the cancel can end it.
func TestCancelReachesModuleCode(t *testing.T) {
	dir := t.TempDir()
	mod := `use time;
use channel;
export func nap(ready as channel of bool) {
    channel.send($ready, true);
    time.sleep(time.fromSeconds(3600));
    return 1;
}
export func spin(ready as channel of bool) {
    channel.send($ready, true);
    def n as int init 0;
    while (true) {
        $n = $n + 1;
    }
    return $n;
}
`
	prog := fmt.Sprintf(`use testing;
use task;
use channel;
import "./m.j" as m;
def ready as channel of bool init channel.make(2);
def a as task of int init spawn { return m.nap($ready); };
def b as task of int init spawn { return m.spin($ready); };
channel.recv($ready);
channel.recv($ready);
for (def t in [$a, $b]) {
    task.cancel($t);
    def msg as string init "";
    try {
        task.waitTimeout($t, %d);
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertContains($msg, "task cancelled");
}
`, testslow.Scale(5*time.Second).Milliseconds())
	if err := os.WriteFile(filepath.Join(dir, "m.j"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.j")
	if err := os.WriteFile(path, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(path); code != testExitPass {
		t.Fatalf("main.j failed with code %d", code)
	}
}
