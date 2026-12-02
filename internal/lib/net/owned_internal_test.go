// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"bytes"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. The reads cover each buffer path: a fresh buffer,
// bytes already buffered, and a pooled chunk (n above readChunk), where two
// calls would share the pool's buffer if the result were not copied out.
func TestOwnedResults(t *testing.T) {
	peer := pipeConn(t)
	big1 := bytes.Repeat([]byte{'x'}, 50_000)
	big2 := bytes.Repeat([]byte{'y'}, 50_000)
	go func() {
		for _, b := range [][]byte{[]byte("hello"), []byte("world"), []byte("abcdef"), big1, big2, []byte("tail")} {
			if _, err := peer.Write(b); err != nil {
				return
			}
		}
		_ = peer.Close()
	}()
	conn := makeConn(1)
	iv := interpreter.IntVal
	ownedtest.Check(t, "readN", ownedtest.Func(t, readNFn, conn, iv(5)), conn)
	ownedtest.Check(t, "readBytes", ownedtest.Func(t, readBytesFn, conn, iv(3)), conn)
	ownedtest.Check(t, "readBytes pooled", ownedtest.Func(t, readBytesFn, conn, iv(100_000)), conn)
	ownedtest.CheckResult(t, "readAll", ownedtest.Call(t, readAllFn, conn), conn)

	sock := ownedtest.Call(t, listenUDPFn, interpreter.StringVal("127.0.0.1:0"))
	addr := ownedtest.Call(t, addressFn, sock)
	payload := interpreter.BytesVal([]byte("datagram"))
	for range 2 {
		ownedtest.Call(t, sendToFn, sock, addr, payload)
	}
	ownedtest.Check(t, "recvFrom", ownedtest.Func(t, recvFromFn, sock, iv(100)), sock, payload)
	ownedtest.Call(t, closeFn, sock)

	// The lookups build their list from the resolver's strings; checked where
	// the host resolves localhost without a network.
	SetDefaultTimeoutForTest(t, 2*time.Second)
	host := interpreter.StringVal("localhost")
	if v, err := lookupFn(interpreter.BuiltinCtx{}, []Value{host}); err == nil {
		ownedtest.CheckResult(t, "lookup", v, host)
	} else {
		t.Logf("lookup localhost: %v (not checked)", err)
	}
	ip := interpreter.StringVal("127.0.0.1")
	if v, err := reverseLookupFn(interpreter.BuiltinCtx{}, []Value{ip}); err == nil {
		ownedtest.CheckResult(t, "reverseLookup", v, ip)
	} else {
		t.Logf("reverseLookup 127.0.0.1: %v (not checked)", err)
	}
}
