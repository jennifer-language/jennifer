// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"os"
	"path/filepath"
	"testing"
)

// moduleSources reads every bundled module that parses standalone (a file with
// `include` needs the preprocessor and is left out).
func moduleSources(b *testing.B) ([]string, int64) {
	files, _ := filepath.Glob("../../modules/*.j")
	var srcs []string
	var total int64
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := Parse(string(data)); err != nil {
			continue
		}
		srcs = append(srcs, string(data))
		total += int64(len(data))
	}
	return srcs, total
}

// BenchmarkParseModules parses the bundled modules with Parse.
func BenchmarkParseModules(b *testing.B) {
	srcs, total := moduleSources(b)
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, s := range srcs {
			if _, err := Parse(s); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkParseAllModules parses the same sources with the recovering ParseAll.
func BenchmarkParseAllModules(b *testing.B) {
	srcs, total := moduleSources(b)
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, s := range srcs {
			if _, errs := ParseAll(s); len(errs) > 0 {
				b.Fatal(errs[0])
			}
		}
	}
}
