// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkLSPReparse measures one change to a large module: the whole-file
// reparse, lint, and the diagnostics conversion.
func BenchmarkLSPReparse(b *testing.B) {
	path, _ := filepath.Abs("../../modules/markdown.j")
	src, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	mods, _ := filepath.Abs("../../modules")
	s := newLSPServer(nil, nil, nil, lintOptions{sysmoddir: mods})
	d := &lspDoc{uri: pathURI(path), path: path}
	d.setText(string(src))
	s.resetCaches()
	defer func() { lintModuleCache, lintIncluderCache, lintFileCache = nil, nil, nil }()
	s.diagnostics(d) // warm the caches and the library surface
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.setText(string(src))
		s.diagnostics(d)
	}
}
