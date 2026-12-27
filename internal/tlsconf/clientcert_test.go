// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package tlsconf

import (
	"encoding/pem"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/testca"
)

// M33.31: a pair loads with its intermediates; half a pair, a key of another
// certificate and an encrypted key are errors that say so.
func TestClientCertificate(t *testing.T) {
	ca := testca.New(t, "root").Intermediate(t, "sub")
	cert, key := ca.Issue(t, "client")
	_, otherKey := ca.Issue(t, "other")
	encrypted := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1}})
	legacy := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte{1},
		Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-256-CBC,00"}})

	if c, err := ClientCertificate(nil, nil); c != nil || err != nil {
		t.Errorf("no pair: %v, %v", c, err)
	}
	if c, err := ClientCertificate(cert, key); err != nil || len(c.Certificate) != 2 {
		t.Errorf("pair with an intermediate: %v, %v", c, err)
	}
	for _, c := range []struct {
		name      string
		cert, key []byte
		want      string
	}{
		{"no key", cert, nil, "set both certPem and keyPem"},
		{"no certificate", nil, key, "set both certPem and keyPem"},
		{"another key", cert, otherKey, "private key does not match public key"},
		{"encrypted key", cert, encrypted, "keyPem is encrypted"},
		{"encrypted key, old form", cert, legacy, "keyPem is encrypted"},
		{"not PEM", []byte("x"), []byte("y"), "bad certPem / keyPem pair"},
	} {
		if _, err := ClientCertificate(c.cert, c.key); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}
