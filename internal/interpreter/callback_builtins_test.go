// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every library whose builtins re-enter the engine (BuiltinCtx.Invoke /
// InvokeMove / CallByName / CallHost / CaptureOut) has its callback builtins in
// jCallbackBuiltins: a spawn body calling one runs the callback against the
// live globals only when the call is known (a kv.update missing from the
// table ran its function on a snapshot without them). Checked per library
// package; which of its builtins re-enter is the table's own business.
func TestCallbackBuiltinsListed(t *testing.T) {
	reenter := regexp.MustCompile(`\.(Invoke|InvokeMove|CallByName|CallHost|CaptureOut)\(`)
	libName := regexp.MustCompile(`const LibraryName = "(\w+)"`)
	listed := map[string]bool{}
	for k := range jCallbackBuiltins {
		listed[k[0]] = true
	}
	dirs, err := filepath.Glob("../lib/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		name, calls := "", false
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if m := libName.FindSubmatch(b); m != nil {
				name = string(m[1])
			}
			calls = calls || reenter.Match(b)
		}
		if calls && name != "" && !listed[name] {
			t.Errorf("%s: library %q re-enters the engine but has no entry in jCallbackBuiltins (globalsafe.go)", dir, name)
		}
	}
}
