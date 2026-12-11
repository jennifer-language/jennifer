// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("heap", `
new(func) heap.Heap -- Returns an empty min-heap ordered by the key (int, float, string or bool) the function returns for each element.
newWith(func, heap.Options) heap.Heap -- Returns an empty heap ordered by the key function, smallest or largest key first as the options' order says.
owned push(heap.Heap, any) heap.Heap -- Returns the heap with a copy of the value added.
owned peek(heap.Heap) any -- Returns a copy of the element with the smallest key (largest for a max heap); an empty heap is an error.
owned pop(heap.Heap) heap.Heap -- Returns the heap without the element peek returns; an empty heap is an error.
size(heap.Heap) int -- Returns the number of elements in the heap.
`)
}
