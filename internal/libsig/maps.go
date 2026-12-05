// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("maps", `
owned keys(map of any to any) list of any
owned values(map of any to any) list of any
has(map of any to any, any) bool
owned delete(map of any to any, any) map of any to any
owned without(map of any to any, list of any) map of any to any
owned merge(map of any to any, map of any to any) map of any to any
owned intersect(map of any to any, map of any to any) map of any to any
`)
}
