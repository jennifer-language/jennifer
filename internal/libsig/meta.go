// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("meta", `
hasCapability(string) bool -- Reports whether this build includes the named host capability; an unknown name is an error.
call(string, any...) any -- Calls the named top-level function of the calling program or module with the arguments, checking arity and types.
defined(string) bool -- Reports whether the calling program or module defines a function of that name.
callMain(string, any...) any -- Calls the named function of the entry program with the arguments, checking arity and types.
definedMain(string) bool -- Reports whether the entry program defines a function of that name.
signatureMain(string) string -- Returns the type of the entry program's function of that name as a func type is written, empty when there is none.
`)
}
