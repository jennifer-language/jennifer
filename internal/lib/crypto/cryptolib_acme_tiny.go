// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

// TinyGo stubs for the crypto library's CSR / JWK surface (the ACME
// asymmetric operations). Like the RSA / ECDSA algorithm stubs, these need
// crypto/x509, which is off the TinyGo build, so jennifer-tiny returns a
// friendly "not available" error.
package cryptolib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func x509Unavailable(fn string) (runtime.Value, error) {
	return runtime.Null(), fmt.Errorf("crypto.%s is not available on jennifer-tiny (it needs crypto/x509, which is off the TinyGo build); use the default jennifer binary", fn)
}

func jwkPublicFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("jwkPublic")
}

func jwkToPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("jwkToPem")
}

func csrFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("csr")
}

func privateKeyPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("privateKeyPem")
}

func publicKeyPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("publicKeyPem")
}

func privateKeyFromPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("privateKeyFromPem")
}

func publicKeyFromPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return x509Unavailable("publicKeyFromPem")
}
