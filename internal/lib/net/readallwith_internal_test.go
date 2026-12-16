// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package netlib

import (
	"errors"
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func readOptions(maxBytes int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "ReadOptions", []runtime.StructField{
		{Name: "maxBytes", Value: runtime.IntVal(maxBytes)},
	})
}

// net.readAllWith (M30.53): maxBytes 0 is the default cap, a positive value
// caps (kind "limit"), math.MAX_INT reads without a cap, a negative value
// throws, as the options of every other xWith cap.
func TestReadAllWith(t *testing.T) {
	read := func(maxBytes int64, payload string) (string, error) {
		_, client, server, _ := unixPair(t)
		call(t, writeBytesFn, client, bv(payload))
		call(t, closeFn, client)
		v, err := readAllWithFn(noCtx, []Value{server, readOptions(maxBytes)})
		if err != nil {
			return "", err
		}
		return string(v.Bytes()), nil
	}
	for _, m := range []int64{0, 5, math.MaxInt64} {
		if got, err := read(m, "hello"); err != nil || got != "hello" {
			t.Errorf("maxBytes %d: %q, %v", m, got, err)
		}
	}
	_, err := read(4, "hello")
	var re *runtime.RuntimeError
	if !errors.As(err, &re) || re.Kind != "limit" || !strings.Contains(err.Error(), "net.readAllWith: stream exceeds the 4-byte limit") {
		t.Errorf("maxBytes 4: %v, want the kind limit error", err)
	}
	if _, err := read(-1, "x"); !errHas(err, "must be 0 (the default), positive, or math.MAX_INT") {
		t.Errorf("maxBytes -1: %v", err)
	}
	_, _, server, _ := unixPair(t)
	if _, err := readAllWithFn(noCtx, []Value{server, runtime.IntVal(5)}); !errHas(err, "must be a net.ReadOptions") {
		t.Errorf("an int for the options: %v", err)
	}
}

// net.readAll takes the net.ReadOptions as an optional second argument
// (M32.13): with it, it reads as readAllWith does, naming net.readAll; without
// it, under the default cap; a third argument or an int is refused.
func TestReadAllOptional(t *testing.T) {
	read := func(args ...Value) (string, error) {
		_, client, server, _ := unixPair(t)
		call(t, writeBytesFn, client, bv("hello"))
		call(t, closeFn, client)
		v, err := readAllFn(noCtx, append([]Value{server}, args...))
		if err != nil {
			return "", err
		}
		return string(v.Bytes()), nil
	}
	for _, args := range [][]Value{nil, {readOptions(0)}, {readOptions(5)}} {
		if got, err := read(args...); err != nil || got != "hello" {
			t.Errorf("%d options: %q, %v", len(args), got, err)
		}
	}
	if _, err := read(readOptions(4)); !errHas(err, "net.readAll: stream exceeds the 4-byte limit") {
		t.Errorf("maxBytes 4: %v", err)
	}
	if _, err := read(runtime.IntVal(5)); !errHas(err, "net.readAll: options must be a net.ReadOptions, got int") {
		t.Errorf("an int for the options: %v", err)
	}
	if _, err := read(readOptions(0), readOptions(0)); !errHas(err, "net.readAll expects 1 or 2 arguments") {
		t.Errorf("three arguments: %v", err)
	}
}
