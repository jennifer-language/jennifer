// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("lists", `
owned push(list of any, any) list of any
owned first(list of any) any
owned last(list of any) any
owned reverse(list of any) list of any
owned sort(list of any) list of any
contains(list of any, any) bool
indexOf(list of any, any) int
mismatch(list of any, list of any, int?) int
owned concat(list of any, list of any) list of any
owned replicate(list of any, int) list of any
owned shuffle(list of any) list of any
owned unique(list of any) list of any
owned range(int, int, int) list of int
owned map(list of any, func) list of any
owned filter(list of any, func) list of any
owned reduce(list of any, func, any) any
owned find(list of any, func) any
any(list of any, func) bool
all(list of any, func) bool
owned sortBy(list of any, func) list of any
owned sortWith(list of any, func) list of any
`)
}
