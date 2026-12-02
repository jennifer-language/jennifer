// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package pathlib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	for _, p := range []string{"/a/b/c.txt", "c.txt", "", "/"} {
		v := interpreter.StringVal(p)
		ownedtest.Check(t, "split "+p, ownedtest.Func(t, splitFn, v), v)
	}
}
