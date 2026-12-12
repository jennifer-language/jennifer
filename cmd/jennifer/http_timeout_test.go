// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestHttpTimeout proves the http idle timeout: a server that accepts the
// connection but never responds must make the client fail (a catchable "read
// timed out" error) rather than block forever - the resource-exhaustion class
// this guards against. The .j program wraps the request in try / catch and
// asserts it was caught with kind "timeout". The server holds the connection
// until the test ends, so only the client's own timeout can end the read; the
// select deadline only bounds a hang.
func TestHttpTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hold := make(chan struct{})
	defer close(hold)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// Accept but never write a response; hold it until the test ends.
			go func(c net.Conn) {
				<-hold
				c.Close()
			}(c)
		}
	}()

	httpMod, err := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	url := "http://" + ln.Addr().String() + "/"
	prog := fmt.Sprintf(`use testing;
import %q as http;
def kind as string init "";
try {
    def o as http.Options;
    $o.timeoutMs = 250;
    def r as http.Response init http.send("GET", %q, {}, "", $o);
} catch (e) {
    $kind = $e.kind;
}
testing.assertEqual($kind, "timeout");`, httpMod, url)
	progPath := filepath.Join(dir, "timeout.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}

	done := make(chan int, 1)
	go func() {
		_, code := loadForTest(progPath)
		done <- code
	}()
	select {
	case code := <-done:
		if code != testExitPass {
			t.Fatalf("http timeout program failed with code %d", code)
		}
	case <-time.After(testslow.Scale(10 * time.Second)):
		t.Fatal("request did not time out (idle timeout not enforced)")
	}
}
