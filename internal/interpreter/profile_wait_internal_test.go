// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/libsig"
)

// Every blockingBuiltins entry names a library function, so a typo or a
// renamed builtin cannot leave a blocking call counted as self time.
func TestBlockingBuiltinsAreLibraryFunctions(t *testing.T) {
	for lib, names := range blockingBuiltins {
		for name := range names {
			if len(libsig.Lookup(lib, name)) == 0 {
				t.Errorf("blockingBuiltins: %s.%s is not a library function", lib, name)
			}
		}
	}
}
