// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package cryptolib

import (
	"errors"
	"fmt"
	"math/bits"
	"testing"

	"golang.org/x/crypto/scrypt"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestScryptParallelismCap: p up to 4 runs, p 5 is a "limit" error (ln=20,
// r=8, p=16 takes 48 s).
func TestScryptParallelismCap(t *testing.T) {
	var ce *limits.CapError
	args := func(p int64) []runtime.Value {
		return []runtime.Value{runtime.BytesVal([]byte("pw")), runtime.BytesVal([]byte("saltsalt")),
			runtime.IntVal(16), runtime.IntVal(1), runtime.IntVal(p), runtime.IntVal(16)}
	}
	if _, err := scryptFn(runtime.BuiltinCtx{}, args(4)); err != nil {
		t.Fatalf("p=4: %v", err)
	}
	if _, err := scryptFn(runtime.BuiltinCtx{}, args(5)); !errors.As(err, &ce) {
		t.Fatalf("p=5: %T %v, want a limits.CapError", err, err)
	}
}

// TestScryptMemoryCapBoundary: 128 * r * 2^ln at maxScryptMemory passes the
// bounds check, one step of r past it does not.
func TestScryptMemoryCapBoundary(t *testing.T) {
	ln := int64(bits.TrailingZeros64(maxScryptMemory / 128))
	if err := scryptBounds(ln, 1, 1, maxScryptP); err != nil {
		t.Fatalf("at the cap (ln=%d, r=1): %v", ln, err)
	}
	if err := scryptBounds(ln, 2, 1, maxScryptP); err == nil {
		t.Fatalf("past the cap (ln=%d, r=2) passed", ln)
	}
}

// A stored scrypt hash verifies up to p 16, the cap before 0.28.0, so hashes
// written then still check; p 17 is "limit". New derivations stay at p 4.
func TestScryptVerifyAcceptsOlderParallelism(t *testing.T) {
	salt := []byte("saltsalt")
	stored := func(p int) string {
		key, err := scrypt.Key([]byte("pw"), salt, 16, 1, p, 16)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("$scrypt$ln=4,r=1,p=%d$%s$%s", p, b64.EncodeToString(salt), b64.EncodeToString(key))
	}
	ok, err := verifyScrypt([]byte("pw"), stored(16))
	if err != nil || !ok {
		t.Fatalf("p=16: %v, %v", ok, err)
	}
	var ce *limits.CapError
	if _, err := verifyScrypt([]byte("pw"), stored(17)); !errors.As(err, &ce) {
		t.Fatalf("p=17: %T %v, want a limits.CapError", err, err)
	}
}

// TestScryptBlockCap: a small N with a large r must not let p multiply the
// memory (a stored hash of ln=1, r=4194304, p=16 asked for 8 GiB); usual
// parameters keep passing with every p.
func TestScryptBlockCap(t *testing.T) {
	var ce *limits.CapError
	r := int64(maxScryptMemory / 256)
	for _, p := range []int64{1, 4, 16} {
		if err := scryptBounds(1, r, p, maxScryptVerifyP); !errors.As(err, &ce) {
			t.Errorf("ln=1,r=%d,p=%d: %v, want a limits.CapError", r, p, err)
		}
		if err := scryptBounds(15, 8, p, maxScryptVerifyP); err != nil {
			t.Errorf("ln=15,r=8,p=%d: %v", p, err)
		}
	}
	if err := scryptBounds(1, maxScryptBlock/128, 1, maxScryptP); err != nil {
		t.Errorf("at the block cap: %v", err)
	}
}
