// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build tinygo

// jennifer-tiny stubs for the post-quantum algorithms ("mlkem768",
// "mlkem1024", "mlkem768x25519" / "hpke-mlkem768x25519", "mldsa44" / "65" /
// "87"): crypto/mlkem, crypto/hpke and crypto/mldsa (and the FIPS 140 SHA-3
// machinery under them) are off the TinyGo build.
package cryptolib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

func pqcUnavailable(fn, algo, pkg string) error {
	return fmt.Errorf("crypto.%s: %q is not available on jennifer-tiny (it needs %s, which is off the TinyGo build); use the default jennifer binary", fn, algo, pkg)
}

func mlkemKeypair(fn, algo string) (pub, priv []byte, err error) {
	return nil, nil, pqcUnavailable(fn, algo, "crypto/mlkem")
}

func mlkemPublic(fn, algo string, priv []byte) ([]byte, error) {
	return nil, pqcUnavailable(fn, algo, "crypto/mlkem")
}

func mlkemEncapsulate(fn, algo string, pub []byte) (ct, secret []byte, err error) {
	return nil, nil, pqcUnavailable(fn, algo, "crypto/mlkem")
}

func mlkemDecapsulate(fn, algo string, ct, priv []byte) ([]byte, error) {
	return nil, pqcUnavailable(fn, algo, "crypto/mlkem")
}

func hybridKeypair(fn string) (pub, priv []byte, err error) {
	return nil, nil, pqcUnavailable(fn, "mlkem768x25519", "crypto/hpke")
}

func hybridPublic(fn string, priv []byte) ([]byte, error) {
	return nil, pqcUnavailable(fn, "mlkem768x25519", "crypto/hpke")
}

func hpkeSeal(plaintext, pub []byte) (interpreter.Value, error) {
	return interpreter.Null(), pqcUnavailable("wrap", "hpke-mlkem768x25519", "crypto/hpke")
}

func hpkeOpen(sealed, priv []byte) (interpreter.Value, error) {
	return interpreter.Null(), pqcUnavailable("unwrap", "hpke-mlkem768x25519", "crypto/hpke")
}

func mldsaKeypair(fn, algo string) (pub, priv []byte, err error) {
	return nil, nil, pqcUnavailable(fn, algo, "crypto/mldsa")
}

func mldsaPublic(fn, algo string, priv []byte) ([]byte, error) {
	return nil, pqcUnavailable(fn, algo, "crypto/mldsa")
}

func mldsaSign(fn, algo string, msg, priv []byte) ([]byte, error) {
	return nil, pqcUnavailable(fn, algo, "crypto/mldsa")
}

func mldsaVerify(fn, algo string, msg, sig, pub []byte) (bool, error) {
	return false, pqcUnavailable(fn, algo, "crypto/mldsa")
}
