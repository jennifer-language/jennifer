// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// httpd.listen takes its httpd.Options as an optional second argument
// (M32.13): without it and with an empty Options it opens a server with the
// default limits; listenWith stays as the deprecated alias; a third argument
// and a non-Options second argument are refused, naming httpd.listen.
func TestListenOptionalOptions(t *testing.T) {
	ResetForTest()
	addr := runtime.StringVal("127.0.0.1:0")
	for _, tc := range []struct {
		name string
		fn   func(runtime.BuiltinCtx, []Value) (Value, error)
		args []Value
	}{
		{"listen", listenFn, []Value{addr}},
		{"listen Options{}", listenFn, []Value{addr, optionsVal(0, 0)}},
		{"listenWith", listenWithFn, []Value{addr, optionsVal(0, 0)}},
	} {
		srv, err := tc.fn(noCtx, tc.args)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if n, _ := maxInFlightFn(noCtx, []Value{srv}); n.Int() != defaultMaxInFlight {
			t.Errorf("%s: maxInFlight = %d, want %d", tc.name, n.Int(), defaultMaxInFlight)
		}
		_, _ = shutdownFn(noCtx, []Value{srv})
	}
	for _, tc := range []struct {
		args []Value
		want string
	}{
		{[]Value{addr, optionsVal(0, 0), optionsVal(0, 0)}, "httpd.listen expects 1 or 2 arguments (address, httpd.Options), got 3"},
		{[]Value{addr, runtime.IntVal(5)}, "httpd.listen: options must be a httpd.Options, got int"},
		{[]Value{addr, optionsVal(-1, 0)}, "httpd.listen: maxBodyBytes must be >= 0"},
	} {
		if _, err := listenFn(noCtx, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d args: %v, want %q", len(tc.args), err, tc.want)
		}
	}
	if _, err := listenWithFn(noCtx, []Value{addr}); err == nil || !strings.Contains(err.Error(), "httpd.listenWith expects 2 arguments") {
		t.Errorf("listenWith with 1 argument: %v", err)
	}
}
