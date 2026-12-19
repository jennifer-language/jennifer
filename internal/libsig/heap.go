// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("heap", "-- note: A value, not a handle: `$h = heap.push($h, x)`.")
	add("heap", `
new(func, heap.Options?) heap.Heap -- Returns an empty heap ordered by the key (int, float, string or bool) the function returns for each element, smallest first unless the options' order is "max".
newWith(func, heap.Options) heap.Heap -- Deprecated alias of heap.new with options (removed in 0.32.0).
owned push(heap.Heap, any) heap.Heap -- Returns the heap with a copy of the value added.
owned peek(heap.Heap) any -- Returns a copy of the element with the smallest key (largest for a max heap); an empty heap is an error.
owned pop(heap.Heap) heap.Heap -- Returns the heap without the element peek returns; an empty heap is an error.
size(heap.Heap) int -- Returns the number of elements in the heap.
`)
}
