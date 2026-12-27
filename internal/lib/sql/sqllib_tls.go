// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"jennifer-lang.dev/jennifer/internal/tlsconf"
)

// tlsMaterial is the PEM of sql.Options (M33.31): the CA the server's
// certificate must chain to, in place of the system's, and the certificate the
// client presents with its key. A MySQL DSN can name neither; a Postgres DSN
// names files. Any of them asks for verified TLS, on loopback too, and is
// refused where the DSN rules that out: a CA nobody checks against would only
// look safe.
type tlsMaterial struct {
	caCert, certPem, keyPem []byte
}

// set names the first field given, "" for none.
func (m tlsMaterial) set() string {
	switch {
	case len(m.caCert) > 0:
		return "caCert"
	case len(m.certPem) > 0:
		return "certPem"
	case len(m.keyPem) > 0:
		return "keyPem"
	}
	return ""
}

// apply puts the material into a verifying client config.
func (m tlsMaterial) apply(fn string, cfg *tls.Config) error {
	if len(m.caCert) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(m.caCert) {
			return fmt.Errorf("%s: sql.Options.caCert is not a valid PEM certificate", fn)
		}
		cfg.RootCAs = pool
	}
	cert, err := tlsconf.ClientCertificate(m.certPem, m.keyPem)
	if err != nil {
		return fmt.Errorf("%s: sql.Options: %w", fn, err)
	}
	tlsconf.Present(cfg, cert)
	return nil
}

// needsTLS is the refusal of a DSN that does not give verified TLS.
func (m tlsMaterial) needsTLS(fn, has, want string) error {
	return fmt.Errorf("%s: sql.Options.%s needs verified TLS, which %s rules out; %s", fn, m.set(), has, want)
}

// mysql sets the material on a config the TLS policy has passed.
func (m tlsMaterial) mysql(fn string, cfg *mysql.Config) error {
	if m.set() == "" {
		return nil
	}
	switch {
	case cfg.Net == "unix":
		return m.needsTLS(fn, "a Unix socket", "use a TCP address")
	case cfg.TLSConfig != "" && cfg.TLSConfig != "true":
		return m.needsTLS(fn, "tls="+cfg.TLSConfig, "use tls=true")
	case cfg.AllowFallbackToPlaintext:
		return m.needsTLS(fn, "allowFallbackToPlaintext=true", "drop it")
	}
	cfg.TLSConfig = "true"
	cfg.TLS = &tls.Config{} // the driver adds the host as ServerName
	return m.apply(fn, cfg.TLS)
}

// postgresDSN checks a Postgres DSN against the material and adds
// `sslmode=verify-full` where it names no mode.
func (m tlsMaterial) postgresDSN(fn, dsn string) (string, error) {
	if m.set() == "" {
		return dsn, nil
	}
	mode, named, err := postgresParam(dsn, "sslmode")
	if err != nil {
		return "", fmt.Errorf("%s: the Postgres DSN cannot be parsed: %s", fn, redactDSN(err.Error()))
	}
	if named && mode != "verify-full" {
		return "", m.needsTLS(fn, "sslmode="+mode, "use sslmode=verify-full")
	}
	for _, p := range []struct {
		param, field string
		given        bool
	}{
		{"sslrootcert", "caCert", len(m.caCert) > 0},
		{"sslcert", "certPem", len(m.certPem) > 0},
		{"sslkey", "keyPem", len(m.keyPem) > 0},
	} {
		if _, inDSN, _ := postgresParam(dsn, p.param); inDSN && p.given {
			return "", fmt.Errorf("%s: the DSN's %s and sql.Options.%s name the same thing; keep one", fn, p.param, p.field)
		}
	}
	_, unix, err := postgresHosts(dsn)
	if err != nil {
		return "", fmt.Errorf("%s: the Postgres DSN cannot be parsed: %s", fn, redactDSN(err.Error()))
	}
	for _, u := range unix {
		if u {
			return "", m.needsTLS(fn, "a Unix socket", "use a TCP host")
		}
	}
	if named {
		return dsn, nil
	}
	return withVerifyFull(dsn), nil
}

// postgres sets the material on the config of a DSN postgresDSN has passed,
// for every host it may dial.
func (m tlsMaterial) postgres(fn string, cfg *pgx.ConnConfig) error {
	if m.set() == "" {
		return nil
	}
	configs := []*tls.Config{cfg.TLSConfig}
	for _, fb := range cfg.Fallbacks {
		configs = append(configs, fb.TLSConfig)
	}
	for _, c := range configs {
		if c == nil || c.InsecureSkipVerify {
			return m.needsTLS(fn, "the DSN", "name sslmode=verify-full in it")
		}
		if err := m.apply(fn, c); err != nil {
			return err
		}
	}
	return nil
}
