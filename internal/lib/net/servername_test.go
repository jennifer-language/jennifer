// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"crypto/tls"
	stdnet "net"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func namedOpts(useTLS bool, name string) Value {
	return runtime.NamespacedStructVal(LibraryName, "ConnectOptions", []runtime.StructField{
		{Name: "timeoutMs", Value: runtime.IntVal(20000)},
		{Name: "tls", Value: runtime.BoolVal(useTLS)},
		{Name: "serverName", Value: runtime.StringVal(name)}})
}

// net.ConnectOptions.serverName is the name TLS verifies in place of the
// dialled host (M33.17): on connect, on startTLS, and over a unix: socket,
// which has no host of its own. The test certificate is for localhost.
func TestServerName(t *testing.T) {
	cert, pool, _ := genCert(t)
	trust(t, pool)
	serve := func(l stdnet.Listener) {
		tl := tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{cert}})
		t.Cleanup(func() { tl.Close() })
		go func() {
			for {
				c, err := tl.Accept()
				if err != nil {
					return
				}
				go echoOnce(c)
			}
		}()
	}
	tcp, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serve(tcp)
	_, port, _ := stdnet.SplitHostPort(tcp.Addr().String())
	path := t.TempDir() + "/s"
	unix, err := stdnet.Listen("unix", path)
	if err != nil {
		t.Skip("no unix sockets here")
	}
	serve(unix)

	connect := func(addr string, opts ...Value) (Value, error) {
		return connectFn(ctx(), append([]Value{runtime.StringVal(addr)}, opts...))
	}
	upgrade := func(addr string, opts ...Value) (Value, error) {
		c, err := connect(addr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := startTLSFn(ctx(), append([]Value{c}, opts...))
		if err != nil {
			_, _ = closeFn(ctx(), []Value{c})
		}
		return v, err
	}
	for _, c := range []struct {
		what string
		call func(string, ...Value) (Value, error)
		addr string
		opts []Value
		want string // "" = verified
	}{
		{"connect, right name", connect, "localhost:" + port, []Value{namedOpts(true, "localhost")}, ""},
		{"connect, other name", connect, "localhost:" + port, []Value{namedOpts(true, "other.example")}, "other.example"},
		{"startTLS, other name", upgrade, "localhost:" + port, []Value{namedOpts(false, "other.example")}, "other.example"},
		{"unix connect", connect, "unix:" + path, []Value{namedOpts(true, "localhost")}, ""},
		{"unix connect, other name", connect, "unix:" + path, []Value{namedOpts(true, "other.example")}, "other.example"},
		{"unix connect, no name", connect, "unix:" + path, []Value{namedOpts(true, "")}, "no host name to verify"},
		{"unix startTLS", upgrade, "unix:" + path, []Value{namedOpts(false, "localhost")}, ""},
		{"unix startTLS, no name", upgrade, "unix:" + path, nil, "name the server to verify"},
		{"without TLS", connect, "localhost:" + port, []Value{namedOpts(false, "localhost")}, "serverName needs tls: true"},
		{"with a port", connect, "localhost:" + port, []Value{namedOpts(true, "localhost:443")}, "without a port"},
		{"a URL", connect, "localhost:" + port, []Value{namedOpts(true, "https://localhost")}, "without a port"},
	} {
		v, err := c.call(c.addr, c.opts...)
		if c.want != "" {
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v, want %q", c.what, err, c.want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.what, err)
			continue
		}
		if _, err := writeBytesFn(ctx(), []Value{v, runtime.BytesVal([]byte("hi"))}); err != nil {
			t.Errorf("%s: %v", c.what, err)
		}
		if got, err := readNFn(ctx(), []Value{v, runtime.IntVal(2)}); err != nil || string(got.Bytes()) != "hi" {
			t.Errorf("%s: %v", c.what, err)
		}
		_, _ = closeFn(ctx(), []Value{v})
	}
	for _, name := range []string{"::1", "[::1]", "127.0.0.1", "a.example"} {
		if err := checkServerName("f", name); err != nil {
			t.Error(err)
		}
	}
	connsMu.Lock()
	defer connsMu.Unlock()
	if len(conns) != 0 {
		t.Errorf("%d connections left open", len(conns))
	}
}
