// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"strings"
)

// flagValue reads the value of flag at args[*i], written `flag=VALUE` or as
// the next argument (advancing *i past it). ok is false when the value is
// missing or empty: an empty directory is a mistake, not the default.
func flagValue(args []string, i *int, flag string) (string, bool) {
	if v, found := strings.CutPrefix(args[*i], flag+"="); found {
		return v, v != ""
	}
	if *i+1 >= len(args) {
		return "", false
	}
	*i++
	return args[*i], args[*i] != ""
}

// dirFlag reads a directory flag (--sysmoddir, --vendor, -I) as flagValue
// does. Every subcommand parses its directory flags with it, so a missing or
// empty value is refused with one message: `<flag> needs a directory
// argument`, which the caller prefixes with `jennifer <cmd>: ` and answers
// with exit 2.
func dirFlag(args []string, i *int, flag string) (string, error) {
	return pathFlag(args, i, flag, "directory")
}

// pathFlag is dirFlag for a flag naming a path of another kind ("file").
func pathFlag(args []string, i *int, flag, kind string) (string, error) {
	v, ok := flagValue(args, i, flag)
	if !ok {
		return "", fmt.Errorf("%s needs a %s argument", flag, kind)
	}
	return v, nil
}

// dirFlagName returns which module-resolution flag (--sysmoddir, --vendor,
// -I) the argument a spells, in either form, or "".
func dirFlagName(a string) string {
	for _, flag := range []string{"--sysmoddir", "--vendor", "-I"} {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return flag
		}
	}
	return ""
}
