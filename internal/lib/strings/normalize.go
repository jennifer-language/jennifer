// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package stringslib

import (
	"errors"
	"fmt"
	"io"
	gostrings "strings"

	"golang.org/x/text/unicode/norm"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// normalForms are the Unicode normalization forms (UAX #15) by the names
// strings.normalize takes; the tables follow norm.Version, the Unicode version
// of the Go release that builds Jennifer (unicode.Version), as graphemes do.
var normalForms = map[string]norm.Form{"nfc": norm.NFC, "nfd": norm.NFD, "nfkc": norm.NFKC, "nfkd": norm.NFKD}

// normalForm reads the form argument; an unknown form is misuse.
func normalForm(fn string, args []runtime.Value) (norm.Form, string, error) {
	name, err := requireString(fn, args, 0)
	if err != nil {
		return 0, "", err
	}
	f, ok := normalForms[name]
	if !ok {
		return 0, "", fmt.Errorf("strings.%s: unknown normalization form %q (\"nfc\", \"nfd\", \"nfkc\" or \"nfkd\")", fn, name)
	}
	s, err := requireString(fn, args, 1)
	if err != nil {
		return 0, "", err
	}
	return f, s, nil
}

// errNormalCap stops a normalization whose result passes the string cap.
var errNormalCap = errors.New("cap")

// capBuilder is a strings.Builder that refuses to grow past
// limits.MaxStringBytes: a compatibility decomposition can make a string many
// times longer (U+FDFA is 18 characters in NFKD), so the cap is checked while
// the result is built, not after.
type capBuilder struct{ gostrings.Builder }

// normalCap is limits.MaxStringBytes; a test lowers it.
var normalCap = limits.MaxStringBytes

func (b *capBuilder) Write(p []byte) (int, error) {
	if b.Len()+len(p) > normalCap {
		return 0, errNormalCap
	}
	return b.Builder.Write(p)
}

// normalizeFn implements `strings.normalize(form, s) -> string` (M32.21): s in
// the Unicode normalization form "nfc", "nfd", "nfkc" or "nfkd". A result
// over limits.MaxStringBytes throws "limit".
func normalizeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityN("normalize", args, 2); err != nil {
		return runtime.Null(), err
	}
	f, s, err := normalForm("normalize", args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.IsNormalString(s) {
		return runtime.StringVal(s), nil
	}
	var b capBuilder
	w := f.Writer(&b)
	_, werr := io.WriteString(w, s)
	if werr == nil {
		werr = w.Close()
	}
	if errors.Is(werr, errNormalCap) {
		return runtime.Null(), limits.Capf("strings.normalize: the result exceeds the limit of %d bytes", normalCap)
	}
	if werr != nil {
		return runtime.Null(), fmt.Errorf("strings.normalize: %v", werr)
	}
	return runtime.StringVal(b.String()), nil
}

// isNormalizedFn implements `strings.isNormalized(form, s) -> bool`: whether s
// is already in the form, without building a copy.
func isNormalizedFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityN("isNormalized", args, 2); err != nil {
		return runtime.Null(), err
	}
	f, s, err := normalForm("isNormalized", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(f.IsNormalString(s)), nil
}
