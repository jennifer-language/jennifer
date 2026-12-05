// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package httpdlib

import (
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// httpd.listen follows net's unix: address rules (internal/unixsock): an
// abstract name listens without a file, and a path that cannot fit in a
// socket address, an empty one, or a lone @ is refused.
func TestUnixAddressRules(t *testing.T) {
	ResetForTest()
	name := fmt.Sprintf("@jennifer-httpd-%d-%d", os.Getpid(), time.Now().UnixNano())
	srv, err := listenFn(noCtx, []Value{interpreter.StringVal("unix:" + name)})
	if err != nil {
		t.Fatalf("listen %s: %v", name, err)
	}
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Errorf("an abstract listen created a file %q", name)
	}
	c, err := net.Dial("unix", name)
	if err != nil {
		t.Errorf("dial %s: %v", name, err)
	} else {
		_ = c.Close()
	}
	_, _ = shutdownFn(noCtx, []Value{srv})
	for _, addr := range []string{"unix:", "unix:@", "unix:/tmp/" + strings.Repeat("x", 103)} {
		if _, err := listenFn(noCtx, []Value{interpreter.StringVal(addr)}); err == nil {
			t.Errorf("listen %q succeeded", addr)
		}
	}
}
