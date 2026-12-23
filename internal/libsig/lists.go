// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("lists", `
owned push(list of any, any) list of any -- Returns the list with the item appended, in place when the result is assigned back to the same variable, otherwise a copy.
owned first(list of any) any -- Returns the first element of the list; an empty list is an error.
owned last(list of any) any -- Returns the last element of the list; an empty list is an error.
owned reverse(list of any) list of any -- Returns a new list with the elements in reverse order.
owned sort(list of any) list of any -- Returns a new list sorted ascending; the elements must share a comparable kind (numbers, strings or bools).
contains(list of any, any) bool -- Reports whether the item appears in the list under structural equality.
indexOf(list of any, any) int -- Returns the index of the first element equal to the item, or -1 if absent.
mismatch(list of any, list of any, int?) int -- Returns the first index at or after an optional start (default 0) where the two lists differ, or -1 if they agree to the end.
owned concat(list of any, list of any) list of any -- Returns a new list of the first list's elements followed by the second's.
owned replicate(list of any, int) list of any -- Returns the list repeated a non-negative number of times, with deep-copied elements.
owned shuffle(list of any) list of any -- Returns a new list with the elements in uniformly random order, using the random source of the math library.
owned unique(list of any) list of any -- Returns a new list keeping the first occurrence of each value, in order, under == equality.
owned runs(list of any) list of list of any -- Returns the list cut into maximal runs of equal adjacent elements under == equality, in order.
owned range(int, int, int) list of int -- Returns the integers from the start, stepping by the non-zero step, while strictly before the exclusive end.
owned map(list of any, func) list of any -- Returns a new list of the function applied to each element.
owned filter(list of any, func) list of any -- Returns a new list of the elements for which the function returns true.
owned reduce(list of any, func, any) any -- Folds the list from the left, calling the function with the accumulator and each element, starting from a copy of the initial value.
owned find(list of any, func) any -- Returns the first element for which the function returns true; none matching is an error.
any(list of any, func) bool -- Reports whether the function returns true for any element, short-circuiting.
all(list of any, func) bool -- Reports whether the function returns true for every element (true for an empty list).
owned sortBy(list of any, func) list of any -- Returns a new list sorted ascending by the key the function returns for each element.
owned sortWith(list of any, func) list of any -- Returns a new list sorted stably by the comparator, whose negative int result puts its first argument first.
`)
}
