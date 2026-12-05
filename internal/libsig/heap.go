// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("heap", `
new(func) heap.Heap
newWith(func, heap.Options) heap.Heap
owned push(heap.Heap, any) heap.Heap
owned peek(heap.Heap) any
owned pop(heap.Heap) heap.Heap
size(heap.Heap) int
`)
}
