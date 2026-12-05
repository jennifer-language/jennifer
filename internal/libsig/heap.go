// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("heap", `
new(func) heap.Heap
newWith(func, heap.Options) heap.Heap
push(heap.Heap, any) null
owned pop(heap.Heap) any
owned peek(heap.Heap) any
size(heap.Heap) int
`)
}
