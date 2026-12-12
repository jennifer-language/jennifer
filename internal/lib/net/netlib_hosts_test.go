// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib_test

import (
	"fmt"
	stdnet "net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/dnsconf"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// A name a chosen hosts file lists is taken from the file as written, before
// Go's resolver tries the search list (M30.30): net.lookup returns the file's
// address and net.connect dials it.
func TestHostsFileNameAsWritten(t *testing.T) {
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_, _ = c.Write([]byte("hi"))
			_ = c.Close()
		}
	}()
	_, port, _ := stdnet.SplitHostPort(ln.Addr().String())
	hosts := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(hosts, []byte("127.0.0.1 db.jennifer-test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer dnsconf.SetHostsForTest(hosts)()
	out, err := runProg(t, fmt.Sprintf(`use io;
use net;
io.printf("%%v\n", net.lookup("DB.jennifer-test."));
def c as net.Conn init net.connect("db.jennifer-test:%s");
io.printf("%%d\n", len(net.readAll($c)));
net.close($c);
`, port))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "[\"127.0.0.1\"]\n2" {
		t.Errorf("got %q", out)
	}
}

// A name the hosts file lists with several addresses is dialled within one
// timeoutMs in all, the TLS handshake included, not timeoutMs per address.
func TestHostsFileDialOneDeadline(t *testing.T) {
	var lns []stdnet.Listener
	port := "0"
	for _, ip := range []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"} {
		ln, err := stdnet.Listen("tcp", stdnet.JoinHostPort(ip, port))
		if err != nil {
			t.Skipf("listen on %s: %v", ip, err)
		}
		defer ln.Close()
		_, port, _ = stdnet.SplitHostPort(ln.Addr().String())
		lns = append(lns, ln)
	}
	// Accept, then never answer the TLS handshake.
	held := make(chan stdnet.Conn, 16)
	defer func() {
		for {
			select {
			case c := <-held:
				_ = c.Close()
			default:
				return
			}
		}
	}()
	for _, ln := range lns {
		go func(ln stdnet.Listener) {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				held <- c
			}
		}(ln)
	}
	hosts := filepath.Join(t.TempDir(), "hosts")
	body := "127.0.0.1 slow.jennifer-test\n127.0.0.2 slow.jennifer-test\n127.0.0.3 slow.jennifer-test\n"
	if err := os.WriteFile(hosts, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	defer dnsconf.SetHostsForTest(hosts)()
	start := time.Now()
	_, err := runProg(t, fmt.Sprintf(`use net;
def c as net.Conn init net.connectWith("slow.jennifer-test:%s", net.ConnectOptions{timeoutMs: 400, tls: true});
`, port))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("connect succeeded")
	}
	if elapsed < 400*time.Millisecond || elapsed > testslow.Scale(900*time.Millisecond) {
		t.Errorf("connect took %v, want about one 400 ms timeout (%v)", elapsed, err)
	}
}
