// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"archive/tar"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every archive builtin registered with
// RegisterNamespacedOwned, for every format, with an empty member and a tar
// hard link (whose entry must not share the linked member's data).
func TestOwnedResults(t *testing.T) {
	ctx := interpreter.BuiltinCtx{}
	must := func(v interpreter.Value, err error) interpreter.Value {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
	entries := entriesVal([]entry{
		{name: "a.txt", data: []byte("alpha"), mode: 0o644, mtime: 1_700_000_000},
		{name: "dir/b.bin", data: []byte{0, 1, 2, 3}, mode: 0o600, mtime: 1_700_000_000},
		{name: "empty", data: []byte{}, mode: 0o644, mtime: 1_700_000_000},
	})
	opts := interpreter.NamespacedStructVal(LibraryName, "UnpackOptions", []interpreter.StructField{
		{Name: "maxTotalBytes", Value: interpreter.IntVal(0)},
		{Name: "maxEntryBytes", Value: interpreter.IntVal(0)},
		{Name: "maxEntries", Value: interpreter.IntVal(0)},
		{Name: "skipSpecial", Value: interpreter.BoolVal(false)},
	})
	for _, format := range []string{"tar", "zip", "tar.gz"} {
		f := str(format)
		packed := must(packFn(ctx, []interpreter.Value{f, entries}))
		ownedtest.Check(t, "pack "+format, ownedtest.Func(t, packFn, f, entries), f, entries)
		ownedtest.Check(t, "unpack "+format, ownedtest.Func(t, unpackFn, f, packed), f, packed)
		ownedtest.Check(t, "unpackWith "+format, ownedtest.Func(t, unpackWithFn, f, packed, opts), f, packed, opts)
	}
	linked := interpreter.BytesVal(tarWith(t, []member{
		{tar.Header{Name: "real", Mode: 0o644, Typeflag: tar.TypeReg}, "payload"},
		{tar.Header{Name: "link", Mode: 0o644, Typeflag: tar.TypeLink, Linkname: "real"}, ""},
	}))
	ownedtest.Check(t, "unpack hard link", ownedtest.Func(t, unpackFn, str("tar"), linked), linked)
}
