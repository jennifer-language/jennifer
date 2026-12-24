// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"crypto/tls"
	"encoding/binary"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestHTTP2StalledWriteAborted: writeTimeoutMs frees the slot of a peer that
// stops reading over HTTP/2 too, where the stream's write deadline alone does
// not (its RST_STREAM waits for the blocked connection).
func TestHTTP2StalledWriteAborted(t *testing.T) {
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(
		field("certPem", runtime.BytesVal(certPEM)),
		field("keyPem", runtime.BytesVal(keyPEM)),
		field("writeTimeoutMs", runtime.IntVal(300)))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shutdownFn(noCtx, []Value{srv}) })
	st, err := resolveServer("test", srv.Fields()[0].Value.Int())
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 128<<20) // more than the kernel's socket buffers
	serveOnce(srv, func(req Value) {
		_, _ = respondFn(noCtx, []Value{req, runtime.IntVal(200), runtime.StringVal(big)})
	})

	c, err := tls.Dial("tcp", st.addr, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if p := c.ConnectionState().NegotiatedProtocol; p != "h2" {
		t.Fatalf("negotiated %q, want h2", p)
	}
	frame := func(kind, flags byte, stream uint32, payload []byte) []byte {
		h := binary.BigEndian.AppendUint32(nil, uint32(len(payload))<<8|uint32(kind))
		h = append(h, flags)
		return append(binary.BigEndian.AppendUint32(h, stream), payload...)
	}
	msg := []byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")
	// SETTINGS_INITIAL_WINDOW_SIZE and the connection window at their maximum,
	// so only the socket holds the response back.
	msg = append(msg, frame(4, 0, 0, []byte{0, 4, 0x7f, 0xff, 0xff, 0xff})...)
	msg = append(msg, frame(8, 0, 0, []byte{0x7f, 0xff, 0, 0})...)
	// GET https / with :authority x; END_STREAM | END_HEADERS.
	msg = append(msg, frame(1, 5, 1, []byte{0x82, 0x87, 0x84, 0x01, 0x01, 'x'})...)
	if _, err := c.Write(msg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request to take a slot", func() bool { return len(st.sem) == 1 })
	waitFor(t, "writeTimeoutMs to free the slot of the stalled HTTP/2 peer", func() bool { return len(st.sem) == 0 })
}
