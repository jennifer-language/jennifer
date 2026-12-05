// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("plugin", "plugin")
	add("plugin", `
load(string) plugin.Module
function(plugin.Module, string) func
call(plugin.Module, string, any...) any
constant(plugin.Module, string) any
has(plugin.Module, string) bool
exports(plugin.Module) list of string
`)
}
