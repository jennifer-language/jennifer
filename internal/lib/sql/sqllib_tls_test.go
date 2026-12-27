// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package sqllib

import (
	"crypto/tls"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testca"
)

// checkTLS wants a config that verifies against the CA and has a certificate.
func checkTLS(t *testing.T, dsn string, cfg *tls.Config, ca *testca.CA) {
	t.Helper()
	switch {
	case cfg == nil:
		t.Errorf("%s: no TLS", dsn)
	case cfg.InsecureSkipVerify || cfg.RootCAs == nil || !cfg.RootCAs.Equal(ca.Pool()) || cfg.ServerName == "":
		t.Errorf("%s: does not verify against the CA (server name %q)", dsn, cfg.ServerName)
	case cfg.GetClientCertificate == nil:
		t.Errorf("%s: no client certificate", dsn)
	default:
		if c, err := cfg.GetClientCertificate(nil); err != nil || len(c.Certificate) == 0 {
			t.Errorf("%s: client certificate %v, %v", dsn, c, err)
		}
	}
}

// M33.31: the options' CA and client certificate give verified TLS for every
// DSN that allows it, a loopback host included, on every host it names.
func TestTLSMaterial(t *testing.T) {
	t.Setenv("PGHOST", "")
	t.Setenv("PGSSLMODE", "")
	ca := testca.New(t, "root")
	cert, key := ca.Issue(t, "app")
	m := tlsMaterial{caCert: ca.PEM, certPem: cert, keyPem: key}

	for _, dsn := range []string{
		"u:pw@tcp(127.0.0.1:3306)/app",
		"u:pw@tcp(db.example.com)/app",
		"u:pw@tcp(db.example.com:3306)/app?tls=true",
	} {
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.mysql("sql.open", cfg); err != nil {
			t.Errorf("%s: %v", dsn, err)
			continue
		}
		c, err := mysql.NewConnector(cfg) // completes the server name
		if err != nil || c == nil {
			t.Fatal(err)
		}
		normal := cfg.Clone()
		again, err := mysql.ParseDSN(normal.FormatDSN())
		if err != nil || again.TLSConfig != "true" {
			t.Errorf("%s: %v, %v", dsn, again, err)
		}
		if cfg.TLS.ServerName == "" {
			cfg.TLS.ServerName = "set by the driver"
		}
		checkTLS(t, dsn, cfg.TLS, ca)
	}

	for _, dsn := range []string{
		"postgres://u:pw@127.0.0.1/app",
		"postgres://u:pw@a.example.com,b.example.com/app?sslmode=verify-full",
		"host=localhost user=u",
	} {
		out, err := m.postgresDSN("sql.open", dsn)
		if err != nil {
			t.Errorf("%s: %v", dsn, err)
			continue
		}
		cfg, err := pgx.ParseConfig(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.postgres("sql.open", cfg); err != nil {
			t.Errorf("%s: %v", dsn, err)
			continue
		}
		checkTLS(t, dsn, cfg.TLSConfig, ca)
		for _, fb := range cfg.Fallbacks {
			checkTLS(t, dsn, fb.TLSConfig, ca)
		}
	}
}

// A DSN that rules verified TLS out is refused with any of the fields,
// allowInsecure or not, as is a bad pair; nothing is dialled.
func TestTLSMaterialRefused(t *testing.T) {
	ca := testca.New(t, "root")
	cert, key := ca.Issue(t, "app")
	_, otherKey := ca.Issue(t, "other")
	file := writeTestCA(t)
	bytesField := func(name string, b []byte) runtime.StructField {
		return runtime.StructField{Name: name, Value: runtime.BytesVal(b)}
	}
	caOnly := []runtime.StructField{bytesField("caCert", ca.PEM)}
	pair := []runtime.StructField{bytesField("certPem", cert), bytesField("keyPem", key)}
	for _, c := range []struct {
		driver, dsn string
		fields      []runtime.StructField
		want        string
	}{
		{"mysql", "u@tcp(127.0.0.1:1)/d?tls=skip-verify", caOnly, "caCert needs verified TLS, which tls=skip-verify rules out"},
		{"mysql", "u@tcp(127.0.0.1:1)/d?tls=false", pair, "certPem needs verified TLS, which tls=false rules out"},
		{"mysql", "u@tcp(127.0.0.1:1)/d?tls=true&allowFallbackToPlaintext=true", caOnly, "allowFallbackToPlaintext=true rules out"},
		{"mysql", "u@unix(/x.sock)/d", caOnly, "a Unix socket rules out"},
		{"mysql", "u@tcp(127.0.0.1:1)/d", []runtime.StructField{bytesField("caCert", []byte("x"))}, "caCert is not a valid PEM certificate"},
		{"mysql", "u@tcp(127.0.0.1:1)/d", pair[:1], "set both certPem and keyPem"},
		{"mysql", "u@tcp(127.0.0.1:1)/d", pair[1:], "set both certPem and keyPem"},
		{"mysql", "u@tcp(127.0.0.1:1)/d", []runtime.StructField{pair[0], bytesField("keyPem", otherKey)}, "does not match"},
		{"mysql", "u@tcp(127.0.0.1:1)/d", []runtime.StructField{{Name: "caCert", Value: runtime.StringVal("ca.pem")}}, "sql.Options.caCert must be bytes, got string"},
		{"postgres", "postgres://u@127.0.0.1:1/d?sslmode=disable", pair, "certPem needs verified TLS, which sslmode=disable rules out"},
		{"postgres", "postgres://u@127.0.0.1:1/d?sslmode=verify-ca&sslrootcert=" + file, pair, "sslmode=verify-ca rules out"},
		{"postgres", "host=/run/postgresql user=u", caOnly, "a Unix socket rules out"},
		{"postgres", "postgres://u@127.0.0.1:1/d?sslrootcert=" + file, caOnly, "sslrootcert and sql.Options.caCert name the same thing"},
		{"postgres", "postgres://u@127.0.0.1:1/d?sslcert=" + file + "&sslkey=" + file, pair, "sslcert and sql.Options.certPem name the same thing"},
		{"postgres", "postgres://u@127.0.0.1:1/d", pair[:1], "set both certPem and keyPem"},
	} {
		for _, insecure := range []bool{false, true} {
			fields := append([]runtime.StructField{{Name: "allowInsecure", Value: runtime.BoolVal(insecure)}}, c.fields...)
			_, err := openFn(ctx(), []Value{sv(c.driver), sv(c.dsn), runtime.NamespacedStructVal(LibraryName, "Options", fields)})
			if err == nil || errKind(err) != "runtime" || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s (allowInsecure %v): %v, want %q", c.dsn, insecure, err, c.want)
			}
		}
	}
}
