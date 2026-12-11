// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("plugin", "plugin")
	add("plugin", `
load(string) plugin.Module -- Loads and initialises the .j module at the path on first use; later loads of the same file return the same module.
function(plugin.Module, string) func -- Returns the module's exported function of that name as a func value that runs in its module.
constant(plugin.Module, string) any -- Returns the value of the module's exported constant of that name.
has(plugin.Module, string) bool -- Reports whether the name is one of the module's exports.
exports(plugin.Module) list of string -- Returns every exported name of the module (functions, constants, structs, enums), sorted.
`)
}
