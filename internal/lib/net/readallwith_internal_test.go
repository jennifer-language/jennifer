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
