// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("testing", `
run(string) testing.Result -- Calls the named zero-argument function, catches every failure, appends the result to the accumulator and returns it.
runArgs(string, list of any) testing.Result -- Runs the named function as run does, binding the list to its parameters with arity and type checks.
results() list of testing.Result -- Returns a snapshot of the accumulated test results.
reset() null -- Clears the accumulated test results.
report(string, list of testing.Result) string -- Renders the results in the format "text", "tap" or "junit".
assertEqual(any, any) null -- Fails the test unless the actual value equals the expected one under deep structural equality.
assertNotEqual(any, any) null -- Fails the test if the actual value equals the expected one under deep structural equality.
assertTrue(bool) null -- Fails the test if the condition is false.
assertFalse(bool) null -- Fails the test if the condition is true.
assertContains(string, string) null -- Fails the test unless the needle is in the haystack: a substring of a string, an element of a list, or a key of a map.
assertContains(list of any|map of any to any, any) null
assertThrows(string, string) null -- Fails the test unless the named zero-argument function throws an error whose kind matches; "exit" matches a call to exit.
assertThrowsArgs(string, list of any, string) null -- Checks as assertThrows does, binding the list to the named function's parameters.
`)
}
