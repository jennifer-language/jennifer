// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"reflect"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// envNames (M32.27): sorted names, a prefix, Windows' case-insensitive match
// (as getEnv reads names there), its hidden "=C:" entries left out, and a
// name that is not UTF-8 refused with kind "os".
func TestEnvNames(t *testing.T) {
	environ := []string{"PATH=/bin", "APP_PORT=80", "app_mode=dev", "EMPTY=", "APP_KEY=a=b", "=C:=C:\\dir"}
	for _, c := range []struct {
		prefix string
		fold   bool
		want   []string
	}{
		{"", false, []string{"APP_KEY", "APP_PORT", "EMPTY", "PATH", "app_mode"}},
		{"APP_", false, []string{"APP_KEY", "APP_PORT"}},
		{"app_", true, []string{"APP_KEY", "APP_PORT", "app_mode"}},
		{"NONE", false, []string{}},
	} {
		got, err := envNames(environ, c.prefix, c.fold)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("envNames(%q, fold %t) = %v, %v; want %v", c.prefix, c.fold, got, err, c.want)
		}
	}
	_, err := envNames([]string{"OK=1", "BAD\xff=1"}, "", false)
	if err == nil || dataerr.KindOf(err) != "os" {
		t.Errorf("non-UTF-8 name: err %v (kind %q), want kind os", err, dataerr.KindOf(err))
	}
}

// os.listEnv sees setEnv and unsetEnv at once, lists a variable set to "",
// and takes at most one string argument.
func TestListEnv(t *testing.T) {
	t.Setenv("JENNIFER_M3227_A", "1")
	t.Setenv("JENNIFER_M3227_EMPTY", "")
	t.Setenv("JENNIFER_M3227_GONE", "x")
	call := func(args ...runtime.Value) []string {
		t.Helper()
		v, err := listEnvFn(runtime.BuiltinCtx{}, args)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range v.List() {
			out = append(out, e.Str())
		}
		return out
	}
	if _, err := unsetEnvFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal("JENNIFER_M3227_GONE")}); err != nil {
		t.Fatal(err)
	}
	want := []string{"JENNIFER_M3227_A", "JENNIFER_M3227_EMPTY"}
	if got := call(runtime.StringVal("JENNIFER_M3227_")); !reflect.DeepEqual(got, want) {
		t.Errorf("listEnv(prefix) = %v, want %v", got, want)
	}
	all := strings.Join(call(), "\n")
	if !strings.Contains(all, "JENNIFER_M3227_A") || strings.Contains(all, "JENNIFER_M3227_GONE") {
		t.Errorf("listEnv() misses a set variable or lists an unset one")
	}
	for _, args := range [][]runtime.Value{{runtime.IntVal(1)}, {runtime.StringVal("a"), runtime.StringVal("b")}} {
		if _, err := listEnvFn(runtime.BuiltinCtx{}, args); err == nil {
			t.Errorf("listEnv(%v): want an error", args)
		}
	}
}
