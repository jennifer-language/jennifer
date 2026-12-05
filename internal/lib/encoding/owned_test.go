// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package encodinglib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// checkOwned checks the M30.6 owned-result guarantee of the builtin name: a
// binding site stores its result without a copy (RegisterNamespacedOwned).
func checkOwned(t *testing.T, in *interpreter.Interpreter, name string, args ...runtime.Value) {
	t.Helper()
	fn := in.LookupNamespacedBuiltin(LibraryName, name)
	ownedtest.Check(t, LibraryName+"."+name, ownedtest.Func(t, fn, args...), args...)
}

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned.
func TestOwnedResults(t *testing.T) {
	in := interpreter.New()
	Install(in)
	sv := runtime.StringVal
	for _, c := range [][2]string{
		{"hex", "00ff10"}, {"hex", ""}, {"base32", "MFRGG==="}, {"base64", "aGVsbG8="},
		{"base64-url", "_-8="}, {"ascii85", "87cURD]i,\"Ebo80"}, {"z85", "HelloWorld"},
		{"quoted-printable", "caf=C3=A9"}, {"uri-percent", "a%20b"}, {"uri-form", "a+b%21"},
	} {
		checkOwned(t, in, "fromText", sv(c[0]), sv(c[1]))
	}
	for _, codec := range []string{"utf-8", "utf-16", "utf-16le", "utf-32be", "ascii", "iso-8859-1", "windows-1252", "ebcdic"} {
		checkOwned(t, in, "encode", sv(codec), sv("abc"))
		checkOwned(t, in, "encode", sv(codec), sv(""))
	}
	checkOwned(t, in, "codecs")
	checkOwned(t, in, "parseForm", sv("a=1&b=x+y&a=2"))
	checkOwned(t, in, "parseForm", sv(""))
	checkOwned(t, in, "parseCookies", sv("sid=abc; theme=dark"))
	body := runtime.BytesVal([]byte("--XX\r\n" +
		"Content-Disposition: form-data; name=\"f\"; filename=\"a.txt\"\r\n" +
		"Content-Type: text/plain\r\n\r\nhello\r\n" +
		"--XX\r\nContent-Disposition: form-data; name=\"e\"\r\n\r\n\r\n" +
		"--XX--\r\n"))
	checkOwned(t, in, "parseMultipart", sv("multipart/form-data; boundary=XX"), body)
}
