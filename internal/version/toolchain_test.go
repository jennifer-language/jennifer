// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package version

import (
	"runtime"
	"testing"
)

// Toolchain on the Go build is the line `go version` prints for the
// toolchain that built it (M32.24): the release, any GOEXPERIMENT suffix, and
// the target.
func TestToolchainGo(t *testing.T) {
	if runtime.Compiler != "gc" {
		t.Skip("the Go build only")
	}
	want := "go version " + runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH
	if got := Toolchain(); got != want {
		t.Fatalf("Toolchain() = %q, want %q", got, want)
	}
}

// A TinyGo build without the line build-tinygo.sh records says so instead of
// guessing.
func TestToolchainTinygoUnrecorded(t *testing.T) {
	if runtime.Compiler != "tinygo" {
		t.Skip("the TinyGo build only")
	}
	old := tinygoToolchain
	defer func() { tinygoToolchain = old }()
	tinygoToolchain = ""
	if got := Toolchain(); got != "tinygo (version not recorded) using go version "+runtime.Version() {
		t.Fatalf("Toolchain() = %q", got)
	}
}
