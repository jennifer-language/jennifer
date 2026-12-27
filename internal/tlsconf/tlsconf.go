// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package tlsconf reads the TLS options httpd.Options and net.TLSOptions
// share (minVersion, keyExchange) and holds the cipher suites the two set. It is imported only from the default binary's files.
package tlsconf

import (
	"crypto/tls"
	"fmt"
)

// The declared defaults of the minVersion and keyExchange fields
// (types.Field.Default holds them as Jennifer source).
const (
	DefaultMinVersion  = "auto"
	DefaultKeyExchange = "default"
)

// Policy is a validated minVersion / keyExchange pair. The zero value is the
// default: TLS 1.2 floor, Go's default key exchanges.
type Policy struct {
	MinVersion uint16
	Curves     []tls.CurveID
}

// Parse validates minVersion ("auto", "1.2", "1.3") and keyExchange
// ("default", "hybrid", "classical"); "" is refused like any unknown value.
// "auto" is TLS 1.2, or 1.3 with keyExchange "hybrid", which offers the
// post-quantum hybrids alone (X25519MLKEM768 first, then SecP256r1MLKEM768
// and SecP384r1MLKEM1024), which only TLS 1.3 carries: an explicit "1.2" with
// "hybrid" is refused. The error starts with the field name, for the caller to
// prefix with its struct.
func Parse(minVersion, keyExchange string) (Policy, error) {
	var p Policy
	switch minVersion {
	case "auto", "1.2":
		p.MinVersion = tls.VersionTLS12
	case "1.3":
		p.MinVersion = tls.VersionTLS13
	default:
		return p, fmt.Errorf("minVersion must be \"auto\", \"1.2\" or \"1.3\", got %q", minVersion)
	}
	switch keyExchange {
	case "default":
	case "hybrid":
		if minVersion == "1.2" {
			return p, fmt.Errorf("keyExchange \"hybrid\" needs TLS 1.3: set minVersion to \"1.3\" or \"auto\", not \"1.2\"")
		}
		p.MinVersion = tls.VersionTLS13
		p.Curves = []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024}
	case "classical":
		p.Curves = []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}
	default:
		return p, fmt.Errorf("keyExchange must be \"default\", \"hybrid\" or \"classical\", got %q", keyExchange)
	}
	return p, nil
}

// Apply sets cfg's MinVersion and, unless the policy is the default key
// exchange, its CurvePreferences.
func (p Policy) Apply(cfg *tls.Config) {
	cfg.MinVersion = p.MinVersion
	if cfg.MinVersion == 0 {
		cfg.MinVersion = tls.VersionTLS12
	}
	if p.Curves != nil {
		cfg.CurvePreferences = append([]tls.CurveID(nil), p.Curves...)
	}
}

// ClientSuitesWithRSA are the suites a net client offers with
// allowInsecureRsaKeyExchange (M33.29): Go's own, then RSA key exchange with
// AES-GCM. Go offers those two only when they are listed, and always after the
// ECDHE suites, whatever the order here. The CBC, RC4 and 3DES forms stay out.
func ClientSuitesWithRSA() []uint16 {
	var ids []uint16
	for _, s := range tls.CipherSuites() {
		ids = append(ids, s.ID)
	}
	return append(ids, tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384)
}

// ServerCipherSuites are the TLS 1.2 suites an httpd server accepts: ECDHE
// with an AEAD (Mozilla "intermediate"). Go's default list also has the
// ECDHE AES-CBC-SHA1 suites. TLS 1.3 suites are not configurable.
var ServerCipherSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
}
