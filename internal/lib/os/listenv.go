// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"fmt"
	stdos "os"
	goruntime "runtime"
	"sort"
	"strings"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// listEnvFn implements `os.listEnv(prefix?) -> list of string` (M32.27): the
// names of the set environment variables, sorted, only those starting with
// prefix when one is given. Values stay with os.getEnv / getEnvBytes, so a
// value that is not UTF-8 throws only for the variable that is read.
func listEnvFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) > 1 {
		return runtime.Null(), fmt.Errorf("os.listEnv expects 0 or 1 argument (prefix?), got %d", len(args))
	}
	prefix := ""
	if len(args) == 1 {
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("os.listEnv: prefix must be string, got %s", args[0].Kind)
		}
		prefix = args[0].Str()
	}
	names, err := envNames(stdos.Environ(), prefix, goruntime.GOOS == "windows")
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]runtime.Value, len(names))
	for i, n := range names {
		out[i] = runtime.StringVal(n)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// envNames is the sorted names of the "NAME=value" entries that start with
// prefix: case-insensitively when fold is set (Windows, where names are, as
// getEnv reads them). An entry whose name starts with "=" (Windows' hidden
// per-drive directories, "=C:=C:\dir") is no variable a program can read or
// set by name and is left out. A name that is not UTF-8 throws kind "os".
func envNames(environ []string, prefix string, fold bool) ([]string, error) {
	if fold {
		prefix = strings.ToUpper(prefix)
	}
	names := make([]string, 0, len(environ))
	for _, kv := range environ {
		if kv == "" || kv[0] == '=' {
			continue
		}
		name, _, _ := strings.Cut(kv, "=")
		if off := limits.InvalidUTF8At(name); off >= 0 {
			return nil, dataerr.New(dataKind, "os.listEnv: a variable name is not valid UTF-8 at byte %d (%q)", off, name)
		}
		match := name
		if fold {
			match = strings.ToUpper(name)
		}
		if strings.HasPrefix(match, prefix) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}
