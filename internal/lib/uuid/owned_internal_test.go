// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package uuidlib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	s := interpreter.StringVal("0190a6c4-8a2e-7b3c-9d4e-5f6a7b8c9d0e")
	ownedtest.Check(t, "parse", ownedtest.Func(t, parseFn, s), s)
	nilID := interpreter.StringVal(NIL)
	ownedtest.Check(t, "parse NIL", ownedtest.Func(t, parseFn, nilID), nilID)
}
