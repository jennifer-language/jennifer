// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package gpiolib

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOpenCap: like serial, at most maxChips chips are open at once; one more
// throws kind "limit", and a close makes room again. A regular file stands in
// for the chip.
func TestOpenCap(t *testing.T) {
	ResetForTest()
	old := ioctlPtr
	ioctlPtr = func(int, uintptr, unsafe.Pointer) error { return nil }
	t.Cleanup(func() { ioctlPtr = old; ResetForTest() })
	path := filepath.Join(t.TempDir(), "gpiochip")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := runtime.BuiltinCtx{}
	args := []Value{runtime.StringVal(path)}
	var first Value
	for i := 0; i < maxChips; i++ {
		c, err := openFn(ctx, args)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if i == 0 {
			first = c
		}
	}
	_, err := openFn(ctx, args)
	var ce *limits.CapError
	if !errors.As(err, &ce) || ce.ErrorKind() != "limit" {
		t.Fatalf("open past the cap: %T %v, want kind \"limit\"", err, err)
	}
	if _, err := closeFn(ctx, []Value{first}); err != nil {
		t.Fatal(err)
	}
	if _, err := openFn(ctx, args); err != nil {
		t.Errorf("open after a close: %v", err)
	}
}
