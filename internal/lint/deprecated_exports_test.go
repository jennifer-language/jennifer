// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestDeprecatedModuleExports: L301 reports a call to a module function whose
// docblock carries `@deprecated`, its text (continuation lines joined) the
// message; a function without the tag, or with it on a private function or a
// detached comment, is not reported.
func TestDeprecatedModuleExports(t *testing.T) {
	const modSrc = `/**
 * Old.
 * @param a {int} a
 * @deprecated use ` + "`m.fresh`" + ` with options;
 *   removed in 0.29.0
 * @return {int} a
 */
export func old(a as int) { return $a; }

/**
 * Bare.
 * @deprecated
 */
export func bare() { return 1; }

/**
 * Fresh.
 */
export func fresh(a as int) { return $a; }

/**
 * @deprecated detached
 */

export func detached() { return 1; }
`
	mod, err := parser.Parse(modSrc)
	if err != nil {
		t.Fatal(err)
	}
	cfg := lint.DefaultConfig()
	cfg.Modules = map[string]*parser.Program{"m": mod}
	cfg.DeprecatedExports = lint.ModuleDeprecations(cfg.Modules, func(string) ([]byte, error) {
		return []byte(modSrc), nil
	})
	src := `import "./m.j" as m;
def a as int init m.old(1);
def b as int init m.bare();
def c as int init m.fresh(1);
def d as int init m.detached();`
	diags := lintSrc(t, src, only("L301"), cfg)
	var got []string
	for _, d := range diags {
		got = append(got, d.Message)
	}
	want := []string{
		"`m.old` is deprecated: use `m.fresh` with options; removed in 0.29.0",
		"`m.bare` is deprecated",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestDeprecatedStructField: L301 reports `http.Options.allowCrossOriginRedirect`
// of the bundled module, named in a literal or read / set through a typed
// value; the new field, and the same name in a module of the user's own, are
// left alone.
func TestDeprecatedStructField(t *testing.T) {
	mod, err := parser.Parse(`export def struct Options {
    maxBytes as int,
    allowCrossOriginRedirect as bool,
    allowInsecureCrossOriginRedirect as bool
};`)
	if err != nil {
		t.Fatal(err)
	}
	const want = "`h.Options.allowCrossOriginRedirect` is deprecated and removed in 0.30.0; use `allowInsecureCrossOriginRedirect`"
	cases := []struct {
		name    string
		src     string
		bundled bool
		want    int
	}{
		{"literal", `def o as h.Options init h.Options{maxBytes: 0, allowCrossOriginRedirect: true};`, true, 1},
		{"assignment", "def o as h.Options;\n$o.allowCrossOriginRedirect = true;", true, 1},
		{"read", "def o as h.Options;\ndef b as bool init $o.allowCrossOriginRedirect;", true, 1},
		{"new field", "def o as h.Options init h.Options{allowInsecureCrossOriginRedirect: true};\n$o.allowInsecureCrossOriginRedirect = false;", true, 0},
		{"a module of the user's own", "def o as h.Options;\n$o.allowCrossOriginRedirect = true;", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := lint.DefaultConfig()
			cfg.Modules = map[string]*parser.Program{"h": mod}
			cfg.Bundled = map[string]bool{"h": c.bundled}
			diags := lintSrcResolved(t, "import \"http.j\" as h;\n"+c.src, only("L301"), cfg)
			if len(diags) != c.want {
				t.Fatalf("got %d L301, want %d: %v", len(diags), c.want, diags)
			}
			for _, d := range diags {
				if d.Message != want {
					t.Errorf("message %q, want %q", d.Message, want)
				}
			}
		})
	}
}

// TestDeprecatedWebsocketTLSFields: L301 reports `websocket.Options.caCert` and
// `skipVerify`, replaced by `tlsOptions`; `tlsOptions` itself is left alone.
func TestDeprecatedWebsocketTLSFields(t *testing.T) {
	mod, err := parser.Parse(`export def struct TLS {
    caCert as bytes,
    skipVerify as bool
};
export def struct Options {
    timeoutMs as int,
    caCert as bytes,
    skipVerify as bool,
    tlsOptions as TLS
};`)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, src string
		want      []string
	}{
		{"literal", `def o as ws.Options init ws.Options{timeoutMs: 0, skipVerify: true};`,
			[]string{"`ws.Options.skipVerify` is deprecated and removed in 0.30.0; use `tlsOptions.skipVerify`"}},
		{"assignment", "def o as ws.Options;\n$o.caCert = $o.caCert;",
			[]string{"`ws.Options.caCert` is deprecated and removed in 0.30.0; use `tlsOptions.caCert`",
				"`ws.Options.caCert` is deprecated and removed in 0.30.0; use `tlsOptions.caCert`"}},
		{"tlsOptions", "def o as ws.Options;\n$o.tlsOptions.skipVerify = true;", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := lint.DefaultConfig()
			cfg.Modules = map[string]*parser.Program{"ws": mod}
			cfg.Bundled = map[string]bool{"ws": true}
			diags := lintSrcResolved(t, "import \"websocket.j\" as ws;\n"+c.src, only("L301"), cfg)
			if len(diags) != len(c.want) {
				t.Fatalf("got %d L301, want %d: %v", len(diags), len(c.want), diags)
			}
			for i, d := range diags {
				if d.Message != c.want[i] {
					t.Errorf("message %q, want %q", d.Message, c.want[i])
				}
			}
		})
	}
}
