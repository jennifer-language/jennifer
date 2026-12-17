// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package httpdlib

import (
	"crypto/tls"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// tlsServer opens an httpd TLS server with the given extra Options fields and
// returns its address.
func tlsServer(t *testing.T, extra ...runtime.StructField) string {
	t.Helper()
	ResetForTest()
	certPEM, keyPEM := selfSignedPEM(t)
	fields := append([]runtime.StructField{
		field("certPem", runtime.BytesVal(certPEM)),
		field("keyPem", runtime.BytesVal(keyPEM)),
	}, extra...)
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(fields...)})
	if err != nil {
		t.Fatalf("listen TLS: %v", err)
	}
	t.Cleanup(func() { shutdownFn(noCtx, []Value{srv}) })
	addr, err := addressFn(noCtx, []Value{srv})
	if err != nil {
		t.Fatal(err)
	}
	return addr.Str()
}

// handshake dials addr with cfg (verification off) and returns the
// connection state, or the handshake error.
func handshake(addr string, cfg *tls.Config) (tls.ConnectionState, error) {
	cfg.InsecureSkipVerify = true
	c, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return tls.ConnectionState{}, err
	}
	defer c.Close()
	return c.ConnectionState(), nil
}

func str(s string) Value { return runtime.StringVal(s) }

// M30.45: minVersion "1.3" refuses a client capped at TLS 1.2; the default
// accepts it.
func TestTLSServerMinVersion(t *testing.T) {
	addr := tlsServer(t)
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12}); err != nil {
		t.Fatalf("default server refused a TLS 1.2 client: %v", err)
	}
	addr = tlsServer(t, field("minVersion", str("1.3")))
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12}); err == nil {
		t.Fatal(`minVersion "1.3" accepted a TLS 1.2 client`)
	}
	st, err := handshake(addr, &tls.Config{})
	if err != nil || st.Version != tls.VersionTLS13 {
		t.Fatalf(`minVersion "1.3": version %x, err %v`, st.Version, err)
	}
}

// M32.12: minVersion "auto" (the default) with keyExchange "hybrid" is a
// TLS 1.3 floor; explicit "auto" / "default" on a plaintext server are the
// defaults, not a TLS setting, and are accepted.
func TestTLSServerAutoMinVersion(t *testing.T) {
	addr := tlsServer(t, field("minVersion", str("auto")), field("keyExchange", str("hybrid")))
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12}); err == nil {
		t.Error(`"auto" + "hybrid" accepted a TLS 1.2 client`)
	}
	st, err := handshake(addr, &tls.Config{})
	if err != nil || st.Version != tls.VersionTLS13 {
		t.Errorf(`"auto" + "hybrid": version %x, err %v`, st.Version, err)
	}
	addr = tlsServer(t, field("minVersion", str("auto")))
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12}); err != nil {
		t.Errorf(`"auto" refused a TLS 1.2 client: %v`, err)
	}
	ResetForTest()
	srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"),
		optsVal(field("minVersion", str("auto")), field("keyExchange", str("default")))})
	if err != nil {
		t.Fatalf(`plaintext with "auto" / "default": %v`, err)
	}
	shutdownFn(noCtx, []Value{srv})
}

// M30.45: keyExchange "hybrid" refuses a classical-only client and a TLS 1.2
// client, and takes X25519MLKEM768; "classical" negotiates X25519 with a
// client offering both.
func TestTLSServerKeyExchange(t *testing.T) {
	addr := tlsServer(t, field("keyExchange", str("hybrid")))
	if _, err := handshake(addr, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519}}); err == nil {
		t.Error(`keyExchange "hybrid" accepted an X25519-only client`)
	}
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12}); err == nil {
		t.Error(`keyExchange "hybrid" accepted a TLS 1.2 client`)
	}
	if st, err := handshake(addr, &tls.Config{}); err != nil || st.CurveID != tls.X25519MLKEM768 {
		t.Errorf(`keyExchange "hybrid": curve %v, err %v`, st.CurveID, err)
	}

	addr = tlsServer(t, field("keyExchange", str("classical")))
	st, err := handshake(addr, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519}})
	if err != nil || st.CurveID != tls.X25519 {
		t.Errorf(`keyExchange "classical": curve %v, err %v`, st.CurveID, err)
	}

	addr = tlsServer(t, field("keyExchange", str("default")))
	if st, err := handshake(addr, &tls.Config{}); err != nil || st.CurveID != tls.X25519MLKEM768 {
		t.Errorf(`keyExchange "default": curve %v, err %v`, st.CurveID, err)
	}
}

// M30.45: the TLS 1.2 suites are ECDHE + AEAD only: a client offering only
// Go's default ECDHE AES-CBC-SHA1 suites is refused, an AEAD one accepted.
func TestTLSServerRefusesCBCSuites(t *testing.T) {
	addr := tlsServer(t)
	cbc := []uint16{
		tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA, tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
	}
	if st, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: cbc}); err == nil {
		t.Errorf("server accepted CBC suite %s", tls.CipherSuiteName(st.CipherSuite))
	}
	if _, err := handshake(addr, &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{
		tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256, tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	}}); err != nil {
		t.Errorf("server refused ChaCha20-Poly1305: %v", err)
	}
}

// M30.45: a bad minVersion / keyExchange, "hybrid" with an explicit "1.2", a
// non-string value, and either option on a plaintext server throw at
// listen with options.
func TestTLSServerOptionErrors(t *testing.T) {
	certPEM, keyPEM := selfSignedPEM(t)
	cases := []struct {
		fields []runtime.StructField
		want   string
	}{
		{[]runtime.StructField{field("minVersion", str("1.1"))}, `httpd.Options.minVersion must be "auto", "1.2" or "1.3", got "1.1"`},
		{[]runtime.StructField{field("minVersion", str(""))}, `httpd.Options.minVersion must be "auto", "1.2" or "1.3", got ""`},
		{[]runtime.StructField{field("keyExchange", str(""))}, `httpd.Options.keyExchange must be "default", "hybrid" or "classical", got ""`},
		{[]runtime.StructField{field("minVersion", str("TLS1.3"))}, `minVersion must be`},
		{[]runtime.StructField{field("keyExchange", str("pq"))}, `httpd.Options.keyExchange must be "default", "hybrid" or "classical", got "pq"`},
		{[]runtime.StructField{field("keyExchange", str("Hybrid"))}, `keyExchange must be`},
		{[]runtime.StructField{field("keyExchange", str("hybrid")), field("minVersion", str("1.2"))}, `keyExchange "hybrid" needs TLS 1.3`},
		{[]runtime.StructField{field("minVersion", runtime.IntVal(3))}, `httpd.Options.minVersion must be string`},
	}
	for _, c := range cases {
		ResetForTest()
		fields := append([]runtime.StructField{
			field("certPem", runtime.BytesVal(certPEM)),
			field("keyPem", runtime.BytesVal(keyPEM)),
		}, c.fields...)
		srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(fields...)})
		if err == nil {
			shutdownFn(noCtx, []Value{srv})
			t.Errorf("%v: no error", c.fields)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: error %q, want %q", c.fields, err, c.want)
		}
	}
	for _, name := range []string{"minVersion", "keyExchange"} {
		ResetForTest()
		val := "1.3"
		if name == "keyExchange" {
			val = "classical"
		}
		srv, err := listenFn(noCtx, []Value{runtime.StringVal("127.0.0.1:0"), optsVal(field(name, str(val)))})
		if err == nil {
			shutdownFn(noCtx, []Value{srv})
			t.Errorf("%s on a plaintext server: no error", name)
		} else if !strings.Contains(err.Error(), "apply to TLS") {
			t.Errorf("%s on a plaintext server: %v", name, err)
		}
	}
}
