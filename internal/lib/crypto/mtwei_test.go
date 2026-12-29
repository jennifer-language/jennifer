// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package cryptolib

import (
	"bytes"
	"crypto/sha256"
	"math/big"
	"strings"
	"testing"
)

// TestMtweiRoundTrip is the correctness anchor for the EC-SRP port: a client and
// a server that share credentials + salt must independently derive the SAME
// 32-byte key. That mutual agreement is exactly what a real RouterOS login
// checks, so a passing round trip means the point arithmetic, the compressed
// decode, the tangle, and the two docrypto halves all interoperate.
func TestMtweiRoundTrip(t *testing.T) {
	salt := []byte("0123456789abcdef") // 16 bytes
	user, pass := "admin", "s3cret"

	validator := mtweiID(user, pass, salt)

	// Client keypair is plain; the server's is entangled with the validator.
	clientPriv, clientPub := mustKeygen(t, nil)
	serverPriv, serverPub := mustKeygen(t, validator)

	clientKey, err := mtweiClientKey(clientPriv, serverPub, clientPub, validator)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	serverKey, err := mtweiServerKey(serverPriv, clientPub, serverPub, validator)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	if !bytes.Equal(clientKey, serverKey) {
		t.Fatalf("shared key mismatch:\n client %x\n server %x", clientKey, serverKey)
	}
	if len(clientKey) != 32 {
		t.Fatalf("shared key length = %d, want 32", len(clientKey))
	}
}

// TestMtweiWrongPasswordDiffers - a wrong password on the client yields a key
// the server does not compute, i.e. auth would fail (as it must).
func TestMtweiWrongPasswordDiffers(t *testing.T) {
	salt := []byte("fedcba9876543210")
	serverValidator := mtweiID("admin", "correct", salt)
	clientValidator := mtweiID("admin", "wrong", salt)

	clientPriv, clientPub := mustKeygen(t, nil)
	serverPriv, serverPub := mustKeygen(t, serverValidator)

	clientKey, err := mtweiClientKey(clientPriv, serverPub, clientPub, clientValidator)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	serverKey, err := mtweiServerKey(serverPriv, clientPub, serverPub, serverValidator)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	if bytes.Equal(clientKey, serverKey) {
		t.Fatal("wrong password produced a matching key")
	}
}

// TestMtweiCurveSanity checks the generator and a couple of decoded points lie
// on the curve, catching a mistranscribed constant.
func TestMtweiCurveSanity(t *testing.T) {
	c := mtweiInit()
	if !c.onCurve(&ecPoint{x: c.gx, y: c.gy}) {
		t.Fatal("generator is not on the curve")
	}
	// 2G, 3G must also be on the curve.
	g := &ecPoint{x: c.gx, y: c.gy}
	g2 := c.double(g)
	g3 := c.add(g2, g)
	if !c.onCurve(g2) || !c.onCurve(g3) {
		t.Fatal("2G/3G not on the curve")
	}
	// The subgroup order times G is the point at infinity.
	if inf := c.mul(g, c.order); !inf.inf {
		t.Fatal("order*G is not the identity")
	}
}

// onCurve is a test helper: y^2 == x^3 + a*x + b (mod p).
func (c *mtweiCurve) onCurve(p *ecPoint) bool {
	if p.inf {
		return true
	}
	lhs := new(big.Int).Mul(p.y, p.y)
	lhs.Mod(lhs, c.p)
	rhs := new(big.Int).Mul(p.x, p.x)
	rhs.Mul(rhs, p.x)
	ax := new(big.Int).Mul(c.a, p.x)
	rhs.Add(rhs, ax)
	rhs.Add(rhs, c.b)
	rhs.Mod(rhs, c.p)
	return lhs.Cmp(rhs) == 0
}

// mixedPoint replicates the validator-derived `mixed` point tangle computes
// internally, so a test can craft serverKey = compress(-mixed) - the input that
// collapses tangle's sum to the point at infinity.
func mixedPoint(c *mtweiCurve, validator []byte, negate int) *ecPoint {
	v := new(big.Int).SetBytes(validator)
	vpt := c.mul(&ecPoint{x: c.gx, y: c.gy}, v)
	vpubX := new(big.Int).Add(vpt.x, c.w2m)
	vpubX.Mod(vpubX, c.p)
	sum := sha256.Sum256(pad32(vpubX))
	edpx := new(big.Int).SetBytes(sum[:])
	for {
		h := sha256.Sum256(pad32(edpx))
		edpxm := new(big.Int).SetBytes(h[:])
		edpxm.Add(edpxm, c.m2w)
		edpxm.Mod(edpxm, c.p)
		if pt, ok := c.decompress(edpxm, negate); ok {
			return pt
		}
		edpx.Add(edpx, big.NewInt(1))
	}
}

// encodePoint renders a point as the 33-byte compressed public key (same format
// as mtweiKeygen's output).
func encodePoint(c *mtweiCurve, p *ecPoint) []byte {
	x := new(big.Int).Add(p.x, c.w2m)
	x.Mod(x, c.p)
	out := make([]byte, 33)
	copy(out[:32], pad32(x))
	if p.y.Bit(0) == 1 {
		out[32] = 1
	}
	return out
}

// TestMtweiClientKeyRejectsDegeneratePoint pins a crafted serverKey equal to
// -mixed makes tangle's point addition collapse to infinity; mtweiClientKey must
// return a catchable error, not dereference the nil coordinate (a fatal crash).
func TestMtweiClientKeyRejectsDegeneratePoint(t *testing.T) {
	c := mtweiInit()
	validator := mtweiID("admin", "s3cret", []byte("0123456789abcdef"))
	mixed := mixedPoint(c, validator, 1)
	neg := &ecPoint{x: new(big.Int).Set(mixed.x), y: new(big.Int).Sub(c.p, mixed.y)}
	neg.y.Mod(neg.y, c.p)
	serverKey := encodePoint(c, neg)

	clientPriv, clientPub := mustKeygen(t, nil)
	_, err := mtweiClientKey(clientPriv, serverKey, clientPub, validator)
	if err == nil {
		t.Fatal("crafted degenerate serverKey must be rejected, not crash")
	}
	if !strings.Contains(err.Error(), "degenerate") {
		t.Fatalf("want a degenerate-point error, got: %v", err)
	}
}

// mustKeygen runs mtweiKeygen and fails the test if the random source does.
func mustKeygen(t *testing.T, validator []byte) ([]byte, []byte) {
	t.Helper()
	priv, pub, err := mtweiKeygen(validator)
	if err != nil {
		t.Fatalf("mtweiKeygen: %v", err)
	}
	return priv, pub
}

// TestMtweiDegenerateValidator pins that a validator equal to 0 or to the
// group order (G*v is the point at infinity) is a catchable error from both
// mtweiClientKey and validator-entangled keygen, not a nil-dereference panic.
func TestMtweiDegenerateValidator(t *testing.T) {
	c := mtweiInit()
	clientPriv, clientPub := mustKeygen(t, nil)
	_, serverPub := mustKeygen(t, mtweiID("admin", "s3cret", []byte("0123456789abcdef")))
	for name, v := range map[string][]byte{
		"zero":  make([]byte, 32),
		"order": pad32(c.order),
	} {
		_, err := mtweiClientKey(clientPriv, serverPub, clientPub, v)
		if err == nil || !strings.Contains(err.Error(), "degenerate") {
			t.Errorf("%s: mtweiClientKey err = %v, want degenerate-validator error", name, err)
		}
		if _, _, err := mtweiKeygen(v); err == nil || !strings.Contains(err.Error(), "degenerate") {
			t.Errorf("%s: mtweiKeygen err = %v, want degenerate-validator error", name, err)
		}
	}
}

// The ladder agrees with adding the generator up one at a time, also for a
// scalar over the group order.
func TestMtweiLadder(t *testing.T) {
	c := mtweiInit()
	g := &ecPoint{x: c.gx, y: c.gy}
	want := c.infinity()
	for k := int64(0); k < 40; k++ {
		for _, n := range []*big.Int{big.NewInt(k), new(big.Int).Add(c.order, big.NewInt(k))} {
			got := c.mul(g, n)
			if got.inf != want.inf || !got.inf && (got.x.Cmp(want.x) != 0 || got.y.Cmp(want.y) != 0) {
				t.Fatalf("%s*G is wrong", n)
			}
		}
		want = c.add(want, g)
	}
	// Every scalar takes the same number of steps.
	for _, n := range []*big.Int{new(big.Int), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))} {
		if l := new(big.Int).Add(n, new(big.Int).Lsh(c.order, 5)).BitLen(); l != 258 {
			t.Errorf("%d steps for %s, want 258", l, n)
		}
	}
}
