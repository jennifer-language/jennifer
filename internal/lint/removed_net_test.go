// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// TestRemovedNetShapes: L302 reports the removed builtin `net.eof` and the
// removed `net` call shapes: a trailing timeoutMs on connect and
// startTLS (a lone second argument only when it is certainly an int), and the
// trailing idle timeout of readAll / readN. It is a warning, and the arity
// (L109) and argument-type (L110) checks leave the old shapes to it.
func TestRemovedNetShapes(t *testing.T) {
	cfg := lint.DefaultConfig()
	const head = "use net;\ndef c as net.Conn init net.connect(\"h:1\");\ndef o as net.TLSOptions;\n"
	cases := []struct {
		name string
		src  string
		want int
		frag string
	}{
		{"connect with a timeout", "use net;\ndef c as net.Conn init net.connect(\"h:1\", 500);", 1, "`net.connect(addr, timeoutMs)` was removed in 0.29.0; use `net.connect(addr, net.ConnectOptions{timeoutMs: ...})`"},
		{"aliased connect with a timeout", "use net as n;\ndef c as n.Conn init n.connect(\"h:1\", 500);", 1, "use `n.connect(addr, n.ConnectOptions{"},
		{"connect", "use net;\ndef c as net.Conn init net.connect(\"h:1\");", 0, ""},
		{"connect options", "use net;\ndef c as net.Conn init net.connect(\"h:1\", net.ConnectOptions{timeoutMs: 500, tls: true});", 0, ""},
		{"connectTLS with an int", "use net;\ndef c as net.Conn init net.connectTLS(\"h:1\", 500);", 1, "`net.connectTLS` was removed in 0.32.0; use `net.connect(address, net.ConnectOptions{tls: true"},
		{"connectTLS with options", head + "def d as net.Conn init net.connectTLS(\"h:1\", $o);", 1, "`net.connectTLS` was removed in 0.32.0"},
		{"connectTLS with options and an int", head + "def d as net.Conn init net.connectTLS(\"h:1\", $o, 500);", 1, "`net.connectTLS` was removed in 0.32.0; use `net.connect(address, net.ConnectOptions{tls: true"},
		{"startTLS with an int variable", head + "def ms as int init 500;\nnet.startTLS($c, $ms);", 1, "use `net.startTLS(conn, net.ConnectOptions{timeoutMs"},
		{"startTLS with TLS options", head + "net.startTLS($c, $o);", 1, "`net.startTLS(conn, net.TLSOptions{...})` was removed in 0.32.0"},
		{"startTLS with options", head + "net.startTLS($c, net.ConnectOptions{timeoutMs: 500});", 0, ""},
		{"startTLS with options and an int", head + "net.startTLS($c, $o, 500);", 1, "`net.startTLS(..., timeoutMs)`"},
		{"startTLSWith", head + "net.startTLSWith($c, net.ConnectOptions{timeoutMs: 500});", 1, "`net.startTLSWith` was removed in 0.32.0; use `net.startTLS`"},
		{"readAll with an idle timeout", head + "def b as bytes init net.readAll($c, 100, 500);", 1, "`net.setIdleTimeout(conn, ms)` before `net.readAll(conn, net.ReadOptions{maxBytes: ...})`"},
		{"readAll with a cap", head + "def b as bytes init net.readAll($c, 100);", 1, "`net.readAll(conn, maxBytes)` was removed in 0.30.0"},
		{"readAll", head + "def b as bytes init net.readAll($c);", 0, ""},
		{"readN with an idle timeout", head + "def b as bytes init net.readN($c, 4, 500);", 1, "`net.readN(conn, n, idleTimeoutMs)`"},
		{"readN", head + "def b as bytes init net.readN($c, 4);", 0, ""},
		{"eof", head + "def e as bool init net.eof($c);", 1, "`net.eof` was removed in 0.29.0; use an empty `net.readBytes`"},
		{"setIdleTimeout", head + "net.setIdleTimeout($c, 500);", 0, ""},
		{"lookup options", "use net;\ndef a as list of string init net.lookup(\"localhost\", net.LookupOptions{timeoutMs: 500});", 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags := lintSrcResolved(t, c.src, only("L302", "L114", "L109", "L110"), cfg)
			if got := countID(diags, "L302"); got != c.want {
				t.Errorf("L302 count = %d, want %d: %v", got, c.want, diags)
			}
			if n := countID(diags, "L114") + countID(diags, "L109") + countID(diags, "L110"); n != 0 {
				t.Errorf("L114/L109/L110 also reported: %v", diags)
			}
			for _, d := range diags {
				if d.ID != "L302" {
					continue
				}
				if d.Severity != lint.SeverityWarning {
					t.Errorf("L302 severity = %v, want warning", d.Severity)
				}
				if !strings.Contains(d.Message, c.frag) {
					t.Errorf("L302 message %q lacks %q", d.Message, c.frag)
				}
			}
		})
	}
}
