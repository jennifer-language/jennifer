// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix

package fslib

import (
	"os"
	"path/filepath"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every fs builtin registered with
// RegisterNamespacedOwned: whole-file and handle reads, the secret read, stat,
// and the listings, including an empty file and an empty directory.
func TestOwnedResults(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	data := write("data.txt", "hello world", 0o644)
	emptyFile := write("empty.txt", "", 0o644)
	secret := write("secret.key", "s3cret", 0o600)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("sub/inner.txt", "inner", 0o644)
	emptyDir := filepath.Join(dir, "none")
	if err := os.Mkdir(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sv := interpreter.StringVal
	for _, c := range []struct {
		name string
		fn   interpreter.Builtin
		args []Value
	}{
		{"readBytes", readBytesDispatchFn, []Value{sv(data)}},
		{"readBytes empty file", readBytesDispatchFn, []Value{sv(emptyFile)}},
		{"readSecretBytes", readSecretFn, []Value{sv(secret)}},
		{"stat", statFn, []Value{sv(data)}},
		{"list", listFn, []Value{sv(dir)}},
		{"list empty", listFn, []Value{sv(emptyDir)}},
		{"listBytes", listBytesFn, []Value{sv(dir)}},
		{"walk", walkFn, []Value{sv(dir)}},
		{"walkBytes", walkBytesFn, []Value{sv(dir)}},
	} {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), c.args...)
	}
	// The handle form: each call reads the next chunk into a buffer of its own.
	h, err := openFn(interpreter.BuiltinCtx{}, []Value{sv(data), sv("read")})
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn(interpreter.BuiltinCtx{}, []Value{h})
	ownedtest.Check(t, "readBytes handle", ownedtest.Func(t, readBytesDispatchFn, h, interpreter.IntVal(4)), h)
}
