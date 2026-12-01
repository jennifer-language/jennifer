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

	"jennifer-lang.dev/jennifer/internal/dnsconf"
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
