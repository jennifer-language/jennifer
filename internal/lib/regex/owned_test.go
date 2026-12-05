// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package regexlib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// checkOwned checks the M30.6 owned-result guarantee of the builtin name: a
// binding site stores its result without a copy (RegisterNamespacedOwned).
func checkOwned(t *testing.T, in *interpreter.Interpreter, name string, args ...runtime.Value) {
	t.Helper()
	fn := in.LookupNamespacedBuiltin(LibraryName, name)
	ownedtest.Check(t, LibraryName+"."+name, ownedtest.Func(t, fn, args...), args...)
}

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	in := interpreter.New()
	Install(in)
	sv := runtime.StringVal
	semver := `^(?P<major>\d+)\.(?P<minor>\d+)\.(?P<patch>\d+)(?:-([0-9A-Za-z.]+))?$`
	checkOwned(t, in, "find", sv(semver), sv("1.22.3-rc.1"))
	checkOwned(t, in, "find", sv(semver), sv("not a version"))
	checkOwned(t, in, "findAll", sv(`(?P<k>\w+)=(\w*)`), sv("a=1 b= c=3"))
	checkOwned(t, in, "findAll", sv(`x`), sv("abc"))
	checkOwned(t, in, "split", sv(`\s*,\s*`), sv("a , b,c"))
	checkOwned(t, in, "split", sv(`,`), sv("abc"))
}
