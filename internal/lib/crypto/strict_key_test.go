// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package cryptolib

import (
	"bytes"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

func errKind(err error) string {
	var k interface{ ErrorKind() string }
	if errors.As(err, &k) {
		return k.ErrorKind()
	}
	return dataerr.KindOf(err)
}

// A PEM key is one block of a type the call takes, with nothing after it; text
// before it is allowed.
func TestKeyPemIsOneBlock(t *testing.T) {
	msg := []byte("m")
	type key struct {
		algo      string
		priv, pub []byte
	}
	ec, rs := key{algo: "ecdsa-sha256"}, key{algo: "rsa-pkcs1-sha256"}
	ec.priv, ec.pub = ecKeyPEMs(t)
	rs.priv, rs.pub = rsaKeyPEMs(t)
	for _, k := range []key{ec, rs} {
		v, err := pemSign(k.algo, msg, k.priv)
		sig := mustBytes(t, v, err)
		relabel := func(p []byte, to string) []byte {
			b, _ := pem.Decode(p)
			return pem.EncodeToMemory(&pem.Block{Type: to, Bytes: b.Bytes})
		}
		withHeader := func(p []byte) []byte {
			b, _ := pem.Decode(p)
			return pem.EncodeToMemory(&pem.Block{Type: b.Type, Headers: map[string]string{"X": "y"}, Bytes: b.Bytes})
		}
		join := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
		attrs := []byte("Bag Attributes\n    friendlyName: k\nKey Attributes: <No Attributes>\n")
		broken := []byte("-----BEGIN PRIVATE KEY-----\n!!\n-----END PRIVATE KEY-----\n")
		for _, c := range []struct {
			name string
			f    func(p []byte) []byte
			ok   bool
		}{
			{"alone", func(p []byte) []byte { return p }, true},
			{"text before", func(p []byte) []byte { return join(attrs, p) }, true},
			{"white space after", func(p []byte) []byte { return join(p, []byte("\r\n \n")) }, true},
			{"text after", func(p []byte) []byte { return join(p, []byte("x\n")) }, false},
			{"second block", func(p []byte) []byte { return join(p, p) }, false},
			{"broken block before", func(p []byte) []byte { return join(broken, p) }, false},
			{"other type", func(p []byte) []byte { return relabel(p, "CERTIFICATE") }, false},
			{"header line", withHeader, false},
		} {
			_, serr := pemSign(k.algo, msg, c.f(k.priv))
			_, verr := pemVerify(k.algo, msg, sig, c.f(k.pub))
			want := map[bool]string{true: "", false: "crypto"}[c.ok]
			if errKind(serr) != want || errKind(verr) != want {
				t.Errorf("%s, %s: sign %v, verify %v; want kind %q", k.algo, c.name, serr, verr, want)
			}
		}
	}
	enc := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1}})
	if _, err := pemSign("rsa-pkcs1-sha256", msg, enc); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Errorf("encrypted key: %v", err)
	}
}

// An oversized key is refused before x509 looks at its numbers.
func TestOversizedPrivateKeyIsCheap(t *testing.T) {
	// SEQUENCE { INTEGER 0, then eight INTEGERs of size bytes }: a PKCS#1 key.
	der := func(tag byte, body []byte) []byte {
		n := len(body)
		return append([]byte{tag, 0x83, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}
	num := func(size int) []byte { return der(2, append([]byte{0x7f}, bytes.Repeat([]byte{0xff}, size-1)...)) }
	body := []byte{2, 1, 0}
	for _, size := range []int{100000, 3, 100000, 50000, 50000, 50000, 50000, 50000} {
		body = append(body, num(size)...)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: der(0x30, body)})
	start := time.Now()
	_, err := pemSign("rsa-pkcs1-sha256", []byte("m"), key)
	if errKind(err) != "limit" {
		t.Errorf("got %v, want kind limit", err)
	}
	if d := time.Since(start); d > testslow.Scale(time.Second) {
		t.Errorf("took %v", d)
	}
}

// A JWK's numbers have one width, so a key has one spelling.
func TestJWKNumberWidth(t *testing.T) {
	jwk := func(priv []byte) string {
		v, err := jwkPublicFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.BytesVal(priv)})
		if err != nil {
			t.Fatal(err)
		}
		return v.Str()
	}
	ecPriv, _ := ecKeyPEMs(t)
	rsaPriv, _ := rsaKeyPEMs(t)
	for text, members := range map[string][]string{jwk(ecPriv): {"x", "y"}, jwk(rsaPriv): {"n", "e"}} {
		if _, err := jwkToPemFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal(text)}); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		m, err := jwkMembers(text)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range members {
			raw, _ := jwkBytes(m[name])
			padded := b64uRaw.EncodeToString(append([]byte{0}, raw...))
			_, err := jwkToPemFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.StringVal(strings.Replace(text, `"`+m[name]+`"`, `"`+padded+`"`, 1))})
			if errKind(err) != "crypto" {
				t.Errorf("%q with a leading zero byte: %v, want kind crypto", name, err)
			}
		}
	}
}

// The random buffer keeps no byte it has handed out.
func TestRandBufferForgets(t *testing.T) {
	randMu.Lock()
	randPos = len(randBuf)
	randMu.Unlock()
	if err := RandFill(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := RandByte(); err != nil {
		t.Fatal(err)
	}
	randMu.Lock()
	defer randMu.Unlock()
	if !bytes.Equal(randBuf[:101], make([]byte, 101)) {
		t.Error("served bytes are still in the buffer")
	}
	if bytes.Equal(randBuf[101:], make([]byte, len(randBuf)-101)) {
		t.Error("the unserved bytes are gone too")
	}
}
