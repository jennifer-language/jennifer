// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// TestHttpOneShotNonClosingServer is the regression test for the one-shot
// request path ignoring response framing (bug-http-report.md). A server that
// frames its response correctly (Content-Length or chunked) but ignores the
// client's Connection: close and holds the socket open must not make
// http.send block until the idle timeout: the client must return as soon
// as the framing says the body is complete.
//
// Every *closing* test server (Go net/http, Python http.server, a Jennifer
// httpd) masks this bug, because EOF arrives and even a read-to-EOF reader
// completes; only a non-closing peer - a Cisco ASA gateway, some proxies -
// exposes it. Both framing styles are covered because the one-shot path used to
// frame neither.
func TestHttpOneShotNonClosingServer(t *testing.T) {
	const body = "<hello/>"
	cases := []struct {
		name  string
		reply string
	}{
		{
			name: "content-length",
			reply: fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/xml\r\n"+
				"Content-Length: %d\r\nConnection: Keep-Alive\r\n\r\n%s",
				len(body), body),
		},
		{
			name: "chunked",
			reply: fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/xml\r\n"+
				"Transfer-Encoding: chunked\r\nConnection: Keep-Alive\r\n\r\n"+
				"%x\r\n%s\r\n0\r\n\r\n", len(body), body),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
					go func(c net.Conn) {
						// Drain the request head, reply with correct framing, then
						// DELIBERATELY hold the socket open until the test ends
						// (ignore Connection: close) - the behaviour a Cisco
						// appliance / a keep-alive proxy shows. If framing works
						// the client has already returned.
						br := bufio.NewReader(c)
						for {
							line, err := br.ReadString('\n')
							if err != nil {
								c.Close()
								return
							}
							if line == "\r\n" {
								break
							}
						}
						fmt.Fprint(c, tc.reply)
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
			url := "http://" + ln.Addr().String() + "/x"
			// A 5s idle timeout: if the fix works the request returns in
			// milliseconds; if it does not, the timeout throws and the program
			// fails. The select below only bounds a hang.
			prog := fmt.Sprintf(`use testing;
import %q as http;
def o as http.Options;
$o.timeoutMs = 5000;
def r as http.Response init http.send("GET", %q, {}, "", $o);
testing.assertEqual($r.status, 200);
testing.assertEqual($r.body, %q);`, httpMod, url, body)
			progPath := filepath.Join(dir, "nonclosing.j")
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
					t.Fatalf("one-shot request against non-closing %s server failed with code %d", tc.name, code)
				}
			case <-time.After(testslow.Scale(20 * time.Second)):
				t.Fatalf("one-shot request against non-closing %s server hung (response framing ignored)", tc.name)
			}
		})
	}
}
