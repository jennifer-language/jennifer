// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"maps"
	"math/big"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// independentJWK rebuilds the RFC 7638 canonical public JWK from a PEM private
// key by a DIFFERENT route than jwkPublicFn: it marshals a map with
// encoding/json (which sorts keys, giving canonical member order for free),
// rather than hand-concatenating a string. Agreement between the two is strong
// evidence the canonical form and base64url member encodings are correct.
func independentJWK(t *testing.T, keyPEM []byte) string {
	t.Helper()
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		t.Fatal("independentJWK: not PEM")
	}
	var pub any
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		pub = publicOf(k)
	} else if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		pub = &k.PublicKey
	} else if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		pub = &k.PublicKey
	} else {
		t.Fatal("independentJWK: cannot parse key")
	}
	b64 := base64.RawURLEncoding.EncodeToString
	var m map[string]string
	switch p := pub.(type) {
	case *rsa.PublicKey:
		m = map[string]string{"kty": "RSA", "n": b64(p.N.Bytes()), "e": b64(big.NewInt(int64(p.E)).Bytes())}
	case *ecdsa.PublicKey:
		size := (p.Curve.Params().BitSize + 7) / 8
		crv := map[int]string{256: "P-256", 384: "P-384", 521: "P-521"}[p.Curve.Params().BitSize]
		point, err := p.Bytes() // 0x04 || x || y
		if err != nil {
			t.Fatal(err)
		}
		m = map[string]string{"kty": "EC", "crv": crv, "x": b64(point[1 : 1+size]), "y": b64(point[1+size:])}
	default:
		t.Fatal("independentJWK: unexpected key type")
	}
	out, _ := json.Marshal(m) // json.Marshal sorts map keys -> canonical order
	return string(out)
}

func publicOf(k any) any {
	switch kk := k.(type) {
	case *rsa.PrivateKey:
		return &kk.PublicKey
	case *ecdsa.PrivateKey:
		return &kk.PublicKey
	}
	return nil
}

// TestJWKMatchesIndependentOracle cross-checks jwkPublic's hand-built canonical
// JWK against an encoding/json oracle, for both key families.
func TestJWKMatchesIndependentOracle(t *testing.T) {
	_, ecKey := genKeypair(t, "p384")
	_, rsaKey := genKeypair(t, "rsa2048")
	for _, k := range [][]byte{ecKey, rsaKey} {
		jv, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(k)})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := jv.Str(), independentJWK(t, k); got != want {
			t.Errorf("jwkPublic canonical JWK mismatch:\n got  %s\n want %s", got, want)
		}
	}
}

func TestEcKeypairAndJWK(t *testing.T) {
	pubPEM, keyPEM := genKeypair(t, "p256")
	if !strings.Contains(string(keyPEM), "EC PRIVATE KEY") {
		t.Fatalf("keypair(\"p256\") did not return an EC PEM: %s", keyPEM)
	}
	if !strings.Contains(string(pubPEM), "BEGIN PUBLIC KEY") {
		t.Fatalf("keypair(\"p256\") did not return a PKIX public PEM: %s", pubPEM)
	}
	// The generated key must sign and verify.
	sig, err := signFn(noCtx, []runtime.Value{strArg("ecdsa-sha256"), bytesArg([]byte("m")), bytesArg(keyPEM)})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := verifyFn(noCtx, []runtime.Value{strArg("ecdsa-sha256"), bytesArg([]byte("m")), bytesArg(sig.Bytes()), bytesArg(pubPEM)}); err != nil || !ok.Bool() {
		t.Errorf("signature of the generated key did not verify (err %v)", err)
	}
	// JWK is canonical (members in lexicographic order crv, kty, x, y).
	jv, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(keyPEM)})
	if err != nil {
		t.Fatal(err)
	}
	jwk := jv.Str()
	if !strings.HasPrefix(jwk, `{"crv":"P-256","kty":"EC","x":"`) {
		t.Errorf("EC JWK not canonical: %s", jwk)
	}
}

func TestRsaKeypairAndJWK(t *testing.T) {
	_, kv := genKeypair(t, "rsa2048")
	jv, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(kv)})
	if err != nil {
		t.Fatal(err)
	}
	// Canonical RSA JWK order is e, kty, n.
	if !strings.HasPrefix(jv.Str(), `{"e":"`) || !strings.Contains(jv.Str(), `"kty":"RSA"`) {
		t.Errorf("RSA JWK not canonical: %s", jv.Str())
	}
	// There is no weak size to ask for.
	for _, algo := range []string{"rsa1024", "rsa512", "rsa"} {
		if _, err := keypairFn(noCtx, []runtime.Value{strArg(algo)}); err == nil {
			t.Errorf("keypair accepted %q", algo)
		}
	}
	// The old integer-bits form is not an algorithm name.
	if _, err := keypairFn(noCtx, []runtime.Value{runtime.IntVal(2048)}); err == nil {
		t.Error("keypair accepted an int")
	}
}

func TestJWKThumbprintStable(t *testing.T) {
	_, kv := genKeypair(t, "p256")
	a, _ := jwkPublicFn(noCtx, []runtime.Value{bytesArg(kv)})
	b, _ := jwkPublicFn(noCtx, []runtime.Value{bytesArg(kv)})
	if a.Str() != b.Str() {
		t.Fatal("jwkPublic is not deterministic for the same key")
	}
	// The thumbprint (RFC 7638) hashes the required members in lexical order.
	if !strings.HasPrefix(a.Str(), `{"crv":"P-256","kty":"EC","x":"`) {
		t.Fatalf("not the canonical member order: %s", a.Str())
	}
}

// jwkPublic supports only the RSA and EC key types JOSE/ACME use here. An
// Ed25519 (OKP) key must be a clean positioned error, never a panic from the
// type switch's default arm - parseAnyPrivate accepts it (ed25519 is a
// crypto.Signer) so the rejection has to happen in jwkPublic itself.
func TestJWKRejectsEd25519(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if _, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(keyPEM)}); err == nil {
		t.Error("jwkPublic accepted an Ed25519 key; want an unsupported-key-type error")
	}
}

func TestCSRForDomains(t *testing.T) {
	_, kv := genKeypair(t, "p256")
	domains := runtime.ListVal(types.PrimitiveType(types.TypeString),
		[]runtime.Value{runtime.StringVal("example.com"), runtime.StringVal("www.example.com")})
	dv, err := csrFn(noCtx, []runtime.Value{bytesArg(kv), domains})
	if err != nil {
		t.Fatal(err)
	}
	// The DER parses as a valid CSR carrying both SAN domains.
	csr, err := x509.ParseCertificateRequest(dv.Bytes())
	if err != nil {
		t.Fatalf("csr produced invalid DER: %v", err)
	}
	if err := csr.CheckSignature(); err != nil {
		t.Errorf("csr signature invalid: %v", err)
	}
	if len(csr.DNSNames) != 2 || csr.DNSNames[0] != "example.com" {
		t.Errorf("csr SANs = %v, want [example.com www.example.com]", csr.DNSNames)
	}
	// An empty domain list is rejected.
	empty := runtime.ListVal(types.PrimitiveType(types.TypeString), nil)
	if _, err := csrFn(noCtx, []runtime.Value{bytesArg(kv), empty}); err == nil {
		t.Error("csr accepted an empty domain list")
	}
	_ = pem.Block{}
}

// TestJwkToPemRoundTrip proves crypto.jwkToPem is a correct inverse of
// jwkPublic: a key -> jwkPublic -> jwkToPem produces a PEM public key that
// verifies a signature made with the matching private key, for both RSA and EC.
func TestJwkToPemRoundTrip(t *testing.T) {
	msg := []byte("the quick brown fox")

	// RSA
	_, rsaKey := genKeypair(t, "rsa2048")
	rjwk, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(rsaKey)})
	if err != nil {
		t.Fatal(err)
	}
	rpem, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(rjwk.Str())})
	if err != nil {
		t.Fatalf("jwkToPem RSA: %v", err)
	}
	if rpem.Kind != runtime.KindBytes {
		t.Fatalf("jwkToPem returned %s, want bytes", rpem.Kind)
	}
	rsig, err := signFn(noCtx, []runtime.Value{strArg("rsa-pkcs1-sha256"), bytesArg(msg), bytesArg(rsaKey)})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := verifyFn(noCtx, []runtime.Value{strArg("rsa-pkcs1-sha256"), bytesArg(msg), bytesArg(rsig.Bytes()), bytesArg(rpem.Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	if ok.Kind != runtime.KindBool || !ok.Bool() {
		t.Errorf("RSA: signature did not verify against the jwkToPem public key")
	}

	// EC (P-256)
	_, ecKey := genKeypair(t, "p256")
	ejwk, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(ecKey)})
	if err != nil {
		t.Fatal(err)
	}
	epem, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(ejwk.Str())})
	if err != nil {
		t.Fatalf("jwkToPem EC: %v", err)
	}
	esig, err := signFn(noCtx, []runtime.Value{strArg("ecdsa-sha256"), bytesArg(msg), bytesArg(ecKey)})
	if err != nil {
		t.Fatal(err)
	}
	ok, err = verifyFn(noCtx, []runtime.Value{strArg("ecdsa-sha256"), bytesArg(msg), bytesArg(esig.Bytes()), bytesArg(epem.Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	if ok.Kind != runtime.KindBool || !ok.Bool() {
		t.Errorf("EC: signature did not verify against the jwkToPem public key")
	}
}

// TestJwkToPemRejectsMalformed pins that jwkToPem errors (not panics) on bad input.
func TestJwkToPemRejectsMalformed(t *testing.T) {
	cases := []string{
		`not json`,
		`{"kty":"oct","k":"AAAA"}`,                         // symmetric key, unsupported
		`{"kty":"RSA","e":"AQAB"}`,                         // missing n
		`{"kty":"RSA","n":"!!bad!!","e":"AQAB"}`,           // bad base64url
		`{"kty":"EC","crv":"P-999","x":"AA","y":"AA"}`,     // unknown curve
		`{"kty":"EC","crv":"P-256","x":"AAAA","y":"AAAA"}`, // off-curve point
	}
	for _, c := range cases {
		if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(c)}); err == nil {
			t.Errorf("jwkToPem(%q) = nil error, want an error", c)
		}
	}
}

// TestJwkToPemRejectsOversizedModulus pins the RSA modulus size cap: a JWK whose
// modulus exceeds 16384 bits is rejected (a hostile JWKS entry cannot become a
// CPU-DoS at rsaVerify time), not turned into a giant, slow-to-verify key.
func TestJwkToPemRejectsOversizedModulus(t *testing.T) {
	big := make([]byte, 2049) // 2049 bytes = 16392 bits, just past the 16384 cap
	for i := range big {
		big[i] = 0xff
	}
	jwk := `{"kty":"RSA","e":"AQAB","n":"` + base64.RawURLEncoding.EncodeToString(big) + `"}`
	if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(jwk)}); err == nil {
		t.Fatal("jwkToPem accepted a >16384-bit RSA modulus; want an error")
	}
	// A normal 2048-bit modulus is still accepted (regression guard on the cap).
	ok := make([]byte, 256) // 2048 bits
	ok[0] = 0xff
	ok[255] = 0x01 // a modulus is odd
	jwk2 := `{"kty":"RSA","e":"AQAB","n":"` + base64.RawURLEncoding.EncodeToString(ok) + `"}`
	if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(jwk2)}); err != nil {
		t.Fatalf("jwkToPem rejected a normal 2048-bit modulus: %v", err)
	}
}

// TestJwkToPemCoordinates: an EC coordinate not of the curve's size is refused,
// and a coordinate past the field (x = p) is not a point.
func TestJwkToPemCoordinates(t *testing.T) {
	_, kv := genKeypair(t, "p256")
	jwk, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(kv)})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(jwk.Str()), &m); err != nil {
		t.Fatal(err)
	}
	x, _ := base64.RawURLEncoding.DecodeString(m["x"])
	enc := func(x []byte) string {
		return `{"kty":"EC","crv":"P-256","x":"` + base64.RawURLEncoding.EncodeToString(x) + `","y":"` + m["y"] + `"}`
	}
	if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(jwk.Str())}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append([]byte{0}, x...), append([]byte{1}, x...), x[1:]} {
		if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(enc(bad))}); err == nil || !strings.Contains(err.Error(), "must be 32 bytes each") {
			t.Errorf("%d-byte coordinate: %v", len(bad), err)
		}
	}
	p := elliptic.P256().Params().P.Bytes()
	if _, err := jwkToPemFn(noCtx, []runtime.Value{runtime.StringVal(enc(p))}); err == nil {
		t.Error("x = p accepted")
	}
}

// Every number of a JWK has one spelling: no line breaks, no stray trailing
// bits, no padding.
func TestJwkToPemCanonicalBase64(t *testing.T) {
	for _, algo := range []string{"p256", "rsa2048"} {
		_, key := genKeypair(t, algo)
		jv, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(key)})
		if err != nil {
			t.Fatal(err)
		}
		var jwk map[string]string
		if err := json.Unmarshal([]byte(jv.Str()), &jwk); err != nil {
			t.Fatal(err)
		}
		toPem := func(member, value string) error {
			m := maps.Clone(jwk)
			m[member] = value
			text, _ := json.Marshal(m)
			_, err := jwkToPemFn(noCtx, []runtime.Value{strArg(string(text))})
			return err
		}
		for member, value := range jwk {
			if member == "kty" || member == "crv" {
				continue
			}
			if err := toPem(member, value); err != nil {
				t.Fatalf("%s %q: %v", algo, member, err)
			}
			bad := []string{value + "\n", value[:2] + "\r\n" + value[2:], value + "="}
			if len(value)%4 != 0 {
				// The last character carries unused bits; canonically zero.
				last := strings.IndexByte(b64urlAlphabet, value[len(value)-1])
				bad = append(bad, value[:len(value)-1]+string(b64urlAlphabet[last+1]))
			}
			for _, v := range bad {
				if err := toPem(member, v); dataerr.KindOf(err) != "crypto" {
					t.Errorf("%s %q as %q: %v, want a crypto error", algo, member, v, err)
				}
			}
		}
	}
}

const b64urlAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// An ML-DSA key's JWK is the AKP form of RFC 9964, and jwkToPem turns it back
// into the public key.
func TestJwkMLDSA(t *testing.T) {
	for jose, algo := range joseMLDSANames {
		pub, priv := genKeypair(t, algo)
		keyPem, err := privateKeyPemFn(noCtx, []runtime.Value{strArg(algo), bytesArg(priv)})
		if err != nil {
			t.Fatal(err)
		}
		jwk, err := jwkPublicFn(noCtx, []runtime.Value{bytesArg(keyPem.Bytes())})
		if err != nil {
			t.Fatal(err)
		}
		b64 := base64.RawURLEncoding.EncodeToString(pub)
		if want := `{"alg":"` + jose + `","kty":"AKP","pub":"` + b64 + `"}`; jwk.Str() != want {
			t.Fatalf("%s: jwkPublic = %.60s..., want %.60s...", jose, jwk.Str(), want)
		}
		back, err := jwkToPemFn(noCtx, []runtime.Value{strArg(jwk.Str())})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := publicKeyFromPemFn(noCtx, []runtime.Value{strArg(algo), bytesArg(back.Bytes())})
		if err != nil || string(raw.Bytes()) != string(pub) {
			t.Errorf("%s: jwkToPem gives another key (%v)", jose, err)
		}
		for _, bad := range []string{
			`{"kty":"AKP","pub":"` + b64 + `"}`,
			`{"kty":"AKP","alg":"ML-DSA-99","pub":"` + b64 + `"}`,
			`{"kty":"AKP","alg":"` + jose + `"}`,
			`{"kty":"AKP","alg":"` + jose + `","pub":"` + b64[:len(b64)-8] + `"}`,
			`{"kty":"AKP","alg":"` + jose + `","pub":"` + b64 + `="}`,
		} {
			_, err := jwkToPemFn(noCtx, []runtime.Value{strArg(bad)})
			if err == nil || dataerr.KindOf(err) != "crypto" {
				t.Errorf("%s: jwkToPem(%.50s...) = %v, want kind crypto", jose, bad, err)
			}
		}
	}
}
