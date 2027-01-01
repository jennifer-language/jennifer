// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the crypto library's key-generation, CSR, and
// JWK surface - the asymmetric operations an ACME (RFC 8555) client needs on top
// of the sign / verify in cryptolib_asym_std.go. Same build-tag split: these pull
// in crypto/rsa, crypto/ecdsa, and crypto/x509, so jennifer-tiny gets the stubs
// in cryptolib_acme_tiny.go.
package cryptolib

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"strings"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// b64uRaw is unpadded base64url, the encoding JOSE / JWK members use.
var b64uRaw = base64.RawURLEncoding

// ----- key generation -----

// ecAlgoCurve maps a keypair algorithm name to the JOSE curve name curveName
// reports.
var ecAlgoCurve = map[string]string{"p256": "P-256", "p384": "P-384", "p521": "P-521"}

// rsaKeypair generates an RSA key of the given size: the private key as PKCS#8
// PEM and the public key as PKIX PEM.
func rsaKeypair(fn, algo string, bits int) (pub, priv []byte, err error) {
	k, err := rsa.GenerateKey(crand.Reader, bits)
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	pub, err = publicPEM(fn, &k.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	return pub, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ecKeypair generates an ECDSA key on the named NIST curve: the private key as
// SEC1 PEM and the public key as PKIX PEM.
func ecKeypair(fn, algo string) (pub, priv []byte, err error) {
	curve, err := curveByName(ecAlgoCurve[algo])
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	k, err := ecdsa.GenerateKey(curve, crand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, nil, fmt.Errorf("crypto.%s: %v", fn, err)
	}
	pub, err = publicPEM(fn, &k.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	return pub, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// parseAnyPrivate parses a PEM private key of any supported type into a
// crypto.Signer (RSA or ECDSA), for CSR signing and public-key extraction.
func parseAnyPrivate(fn string, keyPem []byte) (crypto.Signer, error) {
	block, err := decodePEM(fn, keyPem, pemPKCS8, pemRSA, pemEC)
	if err != nil {
		return nil, err
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, checkRSABits(fn, k.N)
	}
	if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, checkRSABits(fn, rk.N)
		}
		if s, ok := k.(crypto.Signer); ok {
			return s, nil
		}
	}
	return nil, dataerr.New("crypto", "crypto.%s: could not parse an RSA, EC, Ed25519 or ML-DSA private key", fn)
}

// ----- JWK (RFC 7517 / 7638) -----

// jwkPublicFn implements crypto.jwkPublic(privatePem) -> string: the RFC 7638
// canonical public JWK JSON (members in lexicographic order, no whitespace) of
// the key's public half. Hashing this with SHA-256 yields the JWK thumbprint
// (RFC 7638); embedding it verbatim gives a JWS `jwk` header.
func jwkPublicFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 || args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("crypto.jwkPublic expects 1 bytes argument (private PEM)")
	}
	signer, err := parseAnyPrivate("jwkPublic", args[0].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	switch pub := signer.Public().(type) {
	case *rsa.PublicKey:
		e := big.NewInt(int64(pub.E)).Bytes()
		jwk := `{"e":"` + b64uRaw.EncodeToString(e) + `","kty":"RSA","n":"` + b64uRaw.EncodeToString(pub.N.Bytes()) + `"}`
		return runtime.StringVal(jwk), nil
	case *ecdsa.PublicKey:
		size := coordBytes(pub.Curve.Params().BitSize)
		crv, err := curveName(pub.Curve)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkPublic: %v", err)
		}
		// Bytes is the uncompressed point: 0x04, then x and y of size bytes.
		point, err := pub.Bytes()
		if err != nil || len(point) != 1+2*size {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkPublic: invalid EC public key")
		}
		jwk := `{"crv":"` + crv + `","kty":"EC","x":"` + b64uRaw.EncodeToString(point[1:1+size]) +
			`","y":"` + b64uRaw.EncodeToString(point[1+size:]) + `"}`
		return runtime.StringVal(jwk), nil
	case *mldsa.PublicKey:
		// RFC 9964: an AKP key's thumbprint members are alg, kty and pub.
		alg, err := joseMLDSA(pub.Parameters())
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkPublic: %v", err)
		}
		jwk := `{"alg":"` + alg + `","kty":"AKP","pub":"` + b64uRaw.EncodeToString(pub.Bytes()) + `"}`
		return runtime.StringVal(jwk), nil
	default:
		return runtime.Null(), dataerr.New("crypto", "crypto.jwkPublic: unsupported key type (want RSA, EC or ML-DSA)")
	}
}

// joseMLDSANames maps the JOSE algorithm of an AKP key (RFC 9964) to this
// library's name.
var joseMLDSANames = map[string]string{"ML-DSA-44": "mldsa44", "ML-DSA-65": "mldsa65", "ML-DSA-87": "mldsa87"}

func joseMLDSA(p mldsa.Parameters) (string, error) {
	for jose, algo := range joseMLDSANames {
		if mldsaParams(algo) == p {
			return jose, nil
		}
	}
	return "", fmt.Errorf("unsupported ML-DSA parameter set")
}

func curveName(c elliptic.Curve) (string, error) {
	switch c {
	case elliptic.P256():
		return "P-256", nil
	case elliptic.P384():
		return "P-384", nil
	case elliptic.P521():
		return "P-521", nil
	default:
		return "", fmt.Errorf("unsupported curve")
	}
}

// curveByName is the inverse of curveName: the JOSE curve identifier to the
// standard NIST curve. Unknown / unsupported curves (P-256K, Ed25519 as an "EC"
// crv, ...) are rejected.
func curveByName(name string) (elliptic.Curve, error) {
	switch name {
	case "P-256":
		return elliptic.P256(), nil
	case "P-384":
		return elliptic.P384(), nil
	case "P-521":
		return elliptic.P521(), nil
	default:
		return nil, fmt.Errorf("unsupported curve %q (want P-256 / P-384 / P-521)", name)
	}
}

// jwkToPemFn implements crypto.jwkToPem(jwkJson) -> bytes: the inverse of
// jwkPublic. It parses a public JWK (an RSA `{kty,n,e}`, EC `{kty,crv,x,y}` or
// ML-DSA `{kty,alg,pub}` key; the base64url members are the RFC 7518 big-endian integers) and returns a
// PKIX / SubjectPublicKeyInfo PEM ("PUBLIC KEY") - exactly the shape
// crypto.verify takes for "rsa-*" / "ecdsa-*", so a JWKS entry resolves to a
// verification key. This is the missing half that lets `jwt` verify against a
// JWKS by `kid` without hand-rolling ASN.1. Only public members are read; a JWK
// carrying private fields (`d`, `p`, ...) still yields only the public key.
// minJWKRSABits is the smallest RSA modulus jwkToPem turns into a key.
const minJWKRSABits = 1024

// jwkMembers reads the top-level members of a JWK object, exactly as named:
// json.Unmarshal into a struct matches names case-insensitively (`"KTY"` read
// as `kty`) and keeps the last of a repeated member. A repeated member is an
// error; the string members a public key uses are returned, others skipped.
func jwkMembers(text string) (map[string]string, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("a JWK is a JSON object")
	}
	out := map[string]string{}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, _ := t.(string)
		if seen[name] {
			return nil, fmt.Errorf("member %q appears twice", name)
		}
		seen[name] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		switch name {
		case "kty", "n", "e", "crv", "x", "y", "alg", "pub":
			var v string
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("member %q is not a string", name)
			}
			out[name] = v
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, fmt.Errorf("unterminated object")
	}
	// More reports false before a stray `}` or `]` too: only the end of the
	// input ends a JWK.
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("data after the object")
	}
	return out, nil
}

// jwkBytes decodes a member's base64url (RFC 7515 section 2: no padding, no line
// breaks). DecodeString skips line breaks, and ignores non-zero trailing bits
// unless Strict, so one key would have many spellings.
func jwkBytes(s string) ([]byte, error) {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return nil, base64.CorruptInputError(i)
	}
	return b64uRaw.Strict().DecodeString(s)
}

func jwkToPemFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 || args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("crypto.jwkToPem expects 1 string argument (JWK JSON)")
	}
	var jwk struct {
		Kty string `json:"kty"`
		N   string `json:"n"`
		E   string `json:"e"`
		Crv string `json:"crv"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}
	members, err := jwkMembers(args[0].Str())
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: invalid JWK JSON: %v", err)
	}
	jwk.Kty, jwk.N, jwk.E = members["kty"], members["n"], members["e"]
	jwk.Crv, jwk.X, jwk.Y = members["crv"], members["x"], members["y"]
	var pub crypto.PublicKey
	switch jwk.Kty {
	case "RSA":
		if jwk.N == "" || jwk.E == "" {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: RSA JWK is missing \"n\" or \"e\"")
		}
		nb, err := jwkBytes(jwk.N)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: bad RSA modulus \"n\": %v", err)
		}
		eb, err := jwkBytes(jwk.E)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: bad RSA exponent \"e\": %v", err)
		}
		// RFC 7518 6.3.1: the shortest form, so a key has one spelling.
		if nb[0] == 0 || eb[0] == 0 {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: RSA \"n\" or \"e\" has a leading zero byte")
		}
		n := new(big.Int).SetBytes(nb)
		e := new(big.Int).SetBytes(eb)
		// A public exponent must be a small positive odd int (typically 65537).
		// Reject anything that would not fit an int or is nonsensical, so a
		// malformed JWK is a clean error rather than a huge / invalid key.
		// The exponent is odd and at least 3 (RFC 8017 3.1); the modulus is
		// odd and at least 1024 bits, below which a key offers no security.
		if n.Sign() <= 0 || e.Sign() <= 0 || !e.IsInt64() || e.Int64() > (1<<31-1) || e.Int64() < 3 || e.Bit(0) == 0 {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: invalid RSA parameters")
		}
		if n.Bit(0) == 0 || n.BitLen() < minJWKRSABits {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: RSA modulus of %d bits is not a usable key (odd, at least %d bits)", n.BitLen(), minJWKRSABits)
		}
		// Cap the modulus size (see maxRSABits): this key typically comes from
		// a remote, attacker-influenced JWKS.
		if err := checkRSABits("jwkToPem", n); err != nil {
			return runtime.Null(), err
		}
		pub = &rsa.PublicKey{N: n, E: int(e.Int64())}
	case "EC":
		curve, err := curveByName(jwk.Crv)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: %v", err)
		}
		if jwk.X == "" || jwk.Y == "" {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: EC JWK is missing \"x\" or \"y\"")
		}
		xb, err := jwkBytes(jwk.X)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: bad EC coordinate \"x\": %v", err)
		}
		yb, err := jwkBytes(jwk.Y)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: bad EC coordinate \"y\": %v", err)
		}
		// RFC 7518 6.2.1.2: a coordinate has the curve's full size, leading
		// zeros included. The uncompressed point is 0x04 || x || y;
		// ParseUncompressedPublicKey checks the range and that the point is on
		// the curve.
		if size := coordBytes(curve.Params().BitSize); len(xb) != size || len(yb) != size {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: \"x\" and \"y\" must be %d bytes each on %s, got %d and %d", size, jwk.Crv, len(xb), len(yb))
		}
		point := append(append([]byte{4}, xb...), yb...)
		ecPub, err := ecdsa.ParseUncompressedPublicKey(curve, point)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: invalid public key: %v", err)
		}
		pub = ecPub
	case "AKP":
		// RFC 9964: alg is required and names the parameter set.
		algo, ok := joseMLDSANames[members["alg"]]
		if !ok {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: an AKP JWK needs \"alg\" ML-DSA-44, ML-DSA-65 or ML-DSA-87, got %q", members["alg"])
		}
		params := mldsaParams(algo)
		raw, err := jwkBytes(members["pub"])
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: bad AKP \"pub\": %v", err)
		}
		if len(raw) != params.PublicKeySize() {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: \"pub\" must be %d bytes for %s, got %d", params.PublicKeySize(), members["alg"], len(raw))
		}
		mlPub, err := mldsa.NewPublicKey(params, raw)
		if err != nil {
			return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: invalid public key: %v", err)
		}
		pub = mlPub
	default:
		return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: unsupported key type %q (want \"RSA\", \"EC\" or \"AKP\")", jwk.Kty)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: %v", err)
	}
	// Round-trip the DER to validate the key (rejects an off-curve EC point,
	// which MarshalPKIXPublicKey does not check but ParsePKIXPublicKey does).
	if _, err := x509.ParsePKIXPublicKey(der); err != nil {
		return runtime.Null(), dataerr.New("crypto", "crypto.jwkToPem: invalid public key: %v", err)
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return runtime.BytesVal(out), nil
}

// ----- CSR (PKCS#10) -----

// csrFn implements crypto.csr(privatePem, domains) -> bytes: a DER-encoded
// PKCS#10 certificate-signing request for `domains` (as subject-alt DNS names,
// the first also the common name), signed with the private key. ACME's finalize
// step wants base64url of this DER.
func csrFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 || args[0].Kind != runtime.KindBytes || args[1].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("crypto.csr expects (private PEM bytes, list of domain strings)")
	}
	domains := make([]string, 0, len(args[1].List()))
	for _, d := range args[1].List() {
		if d.Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("crypto.csr: every domain must be a string")
		}
		domains = append(domains, d.Str())
	}
	if len(domains) == 0 {
		return runtime.Null(), fmt.Errorf("crypto.csr: need at least one domain")
	}
	signer, err := parseAnyPrivate("csr", args[0].Bytes())
	if err != nil {
		return runtime.Null(), err
	}
	tmpl := &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: domains[0]},
		DNSNames: domains,
	}
	der, err := x509.CreateCertificateRequest(crand.Reader, tmpl, signer)
	if err != nil {
		return runtime.Null(), fmt.Errorf("crypto.csr: %v", err)
	}
	return runtime.BytesVal(der), nil
}
