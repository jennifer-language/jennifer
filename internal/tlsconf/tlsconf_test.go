// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package tlsconf

import (
	"crypto/tls"
	"strings"
	"testing"
)

// M32.12: minVersion "auto" (the declared default) is TLS 1.2, or 1.3 with
// keyExchange "hybrid"; explicit "1.2" / "1.3" keep their meaning.
func TestParseMinVersion(t *testing.T) {
	cases := []struct {
		minVersion, keyExchange string
		want                    uint16
	}{
		{DefaultMinVersion, DefaultKeyExchange, tls.VersionTLS12},
		{"auto", "classical", tls.VersionTLS12},
		{"auto", "hybrid", tls.VersionTLS13},
		{"1.2", "default", tls.VersionTLS12},
		{"1.3", "default", tls.VersionTLS13},
		{"1.3", "hybrid", tls.VersionTLS13},
	}
	for _, c := range cases {
		p, err := Parse(c.minVersion, c.keyExchange)
		if err != nil {
			t.Errorf("Parse(%q, %q): %v", c.minVersion, c.keyExchange, err)
			continue
		}
		if p.MinVersion != c.want {
			t.Errorf("Parse(%q, %q): MinVersion %x, want %x", c.minVersion, c.keyExchange, p.MinVersion, c.want)
		}
	}
	if p, _ := Parse("auto", "default"); p.Curves != nil {
		t.Errorf(`keyExchange "default": curves %v, want Go's list`, p.Curves)
	}
}

// M32.12: "" is no longer the default of either field but an unknown value;
// an explicit "1.2" with "hybrid" still throws.
func TestParseRefuses(t *testing.T) {
	cases := []struct{ minVersion, keyExchange, want string }{
		{"", "default", `minVersion must be "auto", "1.2" or "1.3", got ""`},
		{"", "hybrid", `minVersion must be "auto", "1.2" or "1.3", got ""`},
		{"auto", "", `keyExchange must be "default", "hybrid" or "classical", got ""`},
		{"1.1", "default", `minVersion must be "auto", "1.2" or "1.3", got "1.1"`},
		{"1.2", "hybrid", `keyExchange "hybrid" needs TLS 1.3`},
	}
	for _, c := range cases {
		_, err := Parse(c.minVersion, c.keyExchange)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%q, %q): error %v, want %q", c.minVersion, c.keyExchange, err, c.want)
		}
	}
}
