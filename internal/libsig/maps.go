// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("maps", `
owned keys(map of any to any) list of any -- Returns the keys of the map in insertion order.
owned values(map of any to any) list of any -- Returns the values of the map in insertion order.
has(map of any to any, any) bool -- Reports whether the map contains the key.
owned get(map of any to any, any, any) any -- Returns a copy of the value under the key, else of the fallback, which must be of the map's value type.
owned delete(map of any to any, any) map of any to any -- Returns a new map without the key; a missing key is an error.
owned without(map of any to any, list of any) map of any to any -- Returns a new map without every key in the list; a missing key is an error.
owned merge(map of any to any, map of any to any) map of any to any -- Returns a new map of the first map's entries with the second's layered on top, the second winning on collision.
owned intersect(map of any to any, map of any to any) map of any to any -- Returns a new map of the first map's entries whose key is also in the second, in the first map's order.
`)
}
