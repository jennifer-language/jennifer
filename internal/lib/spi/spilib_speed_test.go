// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package spilib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// TestOpenWithSpeedRange: speedHz is a u32 in the kernel ABI; 2^32 must not
// truncate to 0 or 2^32+1 to 1 Hz. The device is a regular file (no ioctl is
// reached for an out-of-range speed).
func TestOpenWithSpeedRange(t *testing.T) {
	ResetForTest()
	path := filepath.Join(t.TempDir(), "spidev")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, speed := range []int64{-1, 1 << 32, 1<<32 + 1} {
		opts := interpreter.NamespacedStructVal(LibraryName, "Options", []interpreter.StructField{
			{Name: "speedHz", Value: interpreter.IntVal(speed)},
		})
		_, err := openWithFn(interpreter.BuiltinCtx{}, []Value{interpreter.StringVal(path), opts})
		if err == nil || !strings.Contains(err.Error(), "speedHz must be in 1..4294967295") {
			t.Errorf("speed %d: err = %v", speed, err)
		}
	}
}
