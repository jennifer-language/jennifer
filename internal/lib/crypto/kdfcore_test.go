package cryptolib

import "jennifer-lang.dev/jennifer/internal/runtime"

// The cap and vector tests call the per-algorithm cores crypto.deriveKey
// runs through these wrappers, one per algorithm, each reporting under a
// per-algorithm name (crypto.hkdf, pbkdf2, argon2id, scrypt).

func hkdfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return hkdfCore("crypto.hkdf", args)
}

func pbkdf2Fn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return pbkdf2Core("crypto.pbkdf2", args)
}

func argon2idFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return argon2idCore("crypto.argon2id", args)
}

func scryptFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return scryptCore("crypto.scrypt", args)
}
