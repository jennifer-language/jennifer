// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package version

import "runtime"

// tinygoToolchain is the line `tinygo version` printed when this binary was
// built, which scripts/build-tinygo.sh writes into toolchain_gen.go (a file
// built only under the tinygo tag; .gitignored). "" when it was not recorded:
// a TinyGo binary cannot ask for its own TinyGo or LLVM version at run time.
var tinygoToolchain = ""

// Toolchain is the toolchain that built this binary, as `go version` or
// `tinygo version` prints it (meta.TOOLCHAIN, `jennifer version -v`), so two
// builds of one Jennifer version can be told apart in a benchmark.
func Toolchain() string {
	if runtime.Compiler == "tinygo" {
		if tinygoToolchain != "" {
			return tinygoToolchain
		}
		return "tinygo (version not recorded) using go version " + runtime.Version()
	}
	return "go version " + runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH
}
