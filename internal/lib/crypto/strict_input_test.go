// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package cryptolib

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

// bcrypt reads 72 bytes of a password and 60 characters of a hash; neither a
// longer password nor a longer hash passes for its beginning.
func TestVerifyBcryptReadsAll(t *testing.T) {
	for _, n := range []int{1, 71, 72} {
		pw := strings.Repeat("a", n)
		h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := verifyPw(pw, string(h)); !ok || err != nil {
			t.Errorf("%d bytes: %v, %v", n, ok, err)
		}
		if ok, err := verifyPw(pw+strings.Repeat("a", 73-n), string(h)); ok || err != nil {
			t.Errorf("73 bytes against a hash of %d: %v, %v", n, ok, err)
		}
		for _, bad := range []string{string(h) + "garbage", string(h) + "\n", string(h[:59])} {
			if ok, err := verifyPw(pw, bad); ok || dataerr.KindOf(err) != "crypto" {
				t.Errorf("hash %q: %v, %v, want a crypto error", bad, ok, err)
			}
		}
	}
}

// The base64 fields of the other two take no line break either.
func TestVerifyPasswordRefusesLineBreaks(t *testing.T) {
	stored := hashPw(t, "scrypt", "pw")
	if ok, err := verifyPw("pw", stored); !ok || err != nil {
		t.Fatalf("%v, %v", ok, err)
	}
	for _, bad := range []string{stored + "\n", stored[:len(stored)-5] + "\r\n" + stored[len(stored)-5:]} {
		if ok, err := verifyPw("pw", bad); ok || dataerr.KindOf(err) != "crypto" {
			t.Errorf("hash %q: %v, %v, want a crypto error", bad, ok, err)
		}
	}
}
