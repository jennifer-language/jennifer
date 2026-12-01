// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

import "testing"

// Nothing may follow a JWK object: not data, and not a stray closing bracket
// (json.Decoder.More reports false before one).
func TestJWKMembersRefuseTrailingData(t *testing.T) {
	if _, err := jwkMembers(`{"kty":"RSA"}`); err != nil {
		t.Fatalf("a plain object: %v", err)
	}
	for _, s := range []string{`{"kty":"RSA"}}`, `{"kty":"RSA"}]`, `{"kty":"RSA"} {}`} {
		if _, err := jwkMembers(s); err == nil {
			t.Errorf("%s accepted", s)
		}
	}
}
