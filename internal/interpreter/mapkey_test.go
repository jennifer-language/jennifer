// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// A map takes only keys of its key type, read or written, by index or through
// the maps library; one with no recorded type takes any.
func TestMapKeyType(t *testing.T) {
	const decls = `
		use io; use maps; use json;
		def struct Rec { m as map of int to string };
		def mi as map of int to string init {1: "a"};
		def mf as map of float to string init {1.0: "a"};
		def ms as map of string to int init {"a": 1};
		def r as Rec init Rec{m: {1: "a"}};
	`
	for expr, want := range map[string]string{
		`$mi[1.0]`:                       "map key must be int, got float",
		`$mf[1]`:                         "map key must be float, got int",
		`$ms[1]`:                         "map key must be string, got int",
		`$ms[null]`:                      "map key must be string, got null",
		`$r.m[1.0]`:                      "map key must be int, got float",
		`maps.has($mi, 1.0)`:             "maps.has: key must be int, the map's key type, got float",
		`maps.get($ms, 1, 0)`:            "maps.get: key must be string, the map's key type, got int",
		`maps.delete($mf, 1)`:            "maps.delete: key must be float, the map's key type, got int",
		`maps.without($mi, [1.0])`:       "maps.without: key must be int, the map's key type, got float",
		`maps.intersect($mi, $mf)`:       "maps.intersect: the maps must have the same key type, got int and float",
		`$ms["b"]`:                       "map has no entry for key b",
		`{1: "x"}[1.0]`:                  "",
		`maps.has({1: "x"}, 1.0)`:        "",
		`maps.intersect($mi, {1: true})`: "",
	} {
		_, err := runAllLibs(t, decls+"io.printf(\"%v\", "+expr+");")
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", expr, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", expr, err, want)
		}
	}
}
