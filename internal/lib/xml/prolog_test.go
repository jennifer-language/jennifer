// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

func decodeText(src string) (interpreter.Value, error) {
	return decodeFn([]interpreter.Value{interpreter.StringVal(src)})
}

// The XML declaration's pseudo-attributes are checked, and a document has at
// most one DOCTYPE, named; the prolog was skipped unchecked.
func TestPrologChecked(t *testing.T) {
	for _, src := range []string{
		`<?xml garbage?><a/>`,
		`<?xml?><a/>`,
		`<?xml version="2"?><a/>`,
		`<?xml encoding="UTF-8" version="1.0"?><a/>`,
		`<?xml version="1.0" standalone="maybe"?><a/>`,
		`<!DOCTYPE a><!DOCTYPE b><a/>`,
		`<!DOCTYPEa><a/>`,
	} {
		if _, err := decodeText(src); err == nil {
			t.Errorf("%s: want an error", src)
		}
	}
	for _, src := range []string{
		`<?xml version="1.0"?><a/>`,
		`<?xml version='1.1' encoding="ISO-8859-1" standalone="no" ?><a/>`,
		`<!DOCTYPE a [<!ELEMENT a EMPTY>]><a/>`,
	} {
		if _, err := decodeText(src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// Path indices are digits without sign or leading zero, and an index on `*`
// is refused rather than matching nothing.
func TestPathIndicesStrict(t *testing.T) {
	doc, err := decodeText(`<r><a>1</a><b>2</b><a>3</a></r>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a[02]", "a[+2]", "*[2]"} {
		if _, err := getFn(interpreter.BuiltinCtx{}, []interpreter.Value{doc, interpreter.StringVal(p)}); err == nil {
			t.Errorf("get %q: want an error", p)
		}
	}
	if _, err := getFn(interpreter.BuiltinCtx{}, []interpreter.Value{doc, interpreter.StringVal("a[2]")}); err != nil {
		t.Errorf("get a[2]: %v", err)
	}
}
