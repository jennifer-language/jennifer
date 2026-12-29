// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package metalib_test

import (
	"bytes"
	goruntime "runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	metalib "jennifer-lang.dev/jennifer/internal/lib/meta"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/version"
)

func runOne(t *testing.T, src string) string {
	t.Helper()
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	metalib.Install(in)
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	return buf.String()
}

// TestVersionConstantMatchesPackage confirms the constant the user sees as
// meta.VERSION is the same string the rest of the binary uses.
func TestVersionConstantMatchesPackage(t *testing.T) {
	got := runOne(t, `use io; use meta; io.printf("%s", meta.VERSION);`)
	if got != version.Version {
		t.Errorf("meta.VERSION = %q, want %q", got, version.Version)
	}
}

// TestBuildConstantReportsCompiler confirms JENNIFER_BUILD is one of the
// expected tags. "gc" gets normalised to "go" (the user-facing toolchain
// name); "tinygo" passes through; any other value passes through too.
func TestBuildConstantReportsCompiler(t *testing.T) {
	got := runOne(t, `use io; use meta; io.printf("%s", meta.BUILD);`)
	var want string
	switch goruntime.Compiler {
	case "gc":
		want = "go"
	default:
		want = goruntime.Compiler
	}
	if got != want {
		t.Errorf("meta.BUILD = %q, want %q", got, want)
	}
}

// TestCapabilityQuery confirms meta.CAPABILITIES / meta.hasCapability report the
// build's host capabilities. The standard (gc) test build ships net + exec + sql.
func TestCapabilityQuery(t *testing.T) {
	if got := runOne(t, `use io; use meta; io.printf("%t %t %t", meta.hasCapability("net"), meta.hasCapability("exec"), meta.hasCapability("sql"));`); got != "true true true" {
		t.Errorf("hasCapability(net/exec/sql) = %q, want \"true true true\"", got)
	}
	// An unknown name is a typo: it throws kind "runtime", naming the known set.
	got := runOne(t, `use io; use meta;
try {
    io.printf("%t", meta.hasCapability("nope"));
} catch (e) {
    io.printf("%s: %s", $e.kind, $e.message);
}`)
	if !strings.HasPrefix(got, "runtime: ") || !strings.Contains(got, `unknown capability "nope"`) || !strings.Contains(got, "exec, net, sql") {
		t.Errorf("hasCapability(nope) = %q, want a runtime error listing exec, net, sql", got)
	}
	if got := runOne(t, `use io; use meta; io.printf("%v", meta.CAPABILITIES);`); got != `["exec", "net", "sql"]` {
		t.Errorf("meta.CAPABILITIES = %q, want [\"exec\", \"net\", \"sql\"]", got)
	}
}

// TestBareVersionNoLongerAvailable confirms bare JENNIFER_VERSION at
// a use site is an error: the constant is meta.VERSION.
func TestBareVersionNoLongerAvailable(t *testing.T) {
	in := interpreter.New()
	iolib.Install(in)
	metalib.Install(in)
	src := `use io; io.printf("%s", JENNIFER_VERSION);`
	prog, err := parser.Parse(src)
	if err != nil {
		// Acceptable: parser rejects the bare reference outright.
		return
	}
	err = in.Run(prog)
	if err == nil {
		t.Fatal("expected error for bare JENNIFER_VERSION reference, got nil")
	}
	if !strings.Contains(err.Error(), "undefined") && !strings.Contains(err.Error(), "JENNIFER_VERSION") {
		t.Errorf("error doesn't mention the missing constant: %v", err)
	}
}

// TestMetaCallDispatches confirms meta.call invokes a user method by a runtime
// string name and returns its value.
func TestMetaCallDispatches(t *testing.T) {
	got := runOne(t, `use io; use meta;
		func greet(name as string) { return "hi " + $name; }
		io.printf("%s", meta.call("greet", "ada"));`)
	if got != "hi ada" {
		t.Errorf("meta.call = %q, want %q", got, "hi ada")
	}
}

// TestMetaDefined confirms meta.defined reports method existence.
func TestMetaDefined(t *testing.T) {
	got := runOne(t, `use io; use meta;
		func f() { return 1; }
		io.printf("%t %t", meta.defined("f"), meta.defined("g"));`)
	if got != "true false" {
		t.Errorf("meta.defined = %q, want %q", got, "true false")
	}
}

// TestMetaCallMainOnEntryProgram confirms that on the entry program (where the
// host is the interpreter itself) callMain / definedMain coincide with the
// plain forms. Cross-module dispatch is covered by the web integration test.
func TestMetaCallMainOnEntryProgram(t *testing.T) {
	got := runOne(t, `use io; use meta;
		func answer() { return 7; }
		io.printf("%d %t", meta.callMain("answer"), meta.definedMain("answer"));`)
	if got != "7 true" {
		t.Errorf("meta.callMain/definedMain = %q, want %q", got, "7 true")
	}
}

func TestSignatureMain(t *testing.T) {
	got := runOne(t, `use io; use meta;
		func one(p as int) { return 1; }
		func two(p as int) as string { return ""; }
		func gen[T](p as T) { return $p; }
		func many(...p as list of int) { return 1; }
		io.printf("%s; %s; %s; %t; %t", meta.signatureMain("one"), meta.signatureMain("two"),
			meta.signatureMain("none"), meta.signatureMain("gen") == meta.signatureMain("one"),
			meta.signatureMain("many") == meta.signatureMain("one"));`)
	if want := "func(int); func(int) as string; ; false; false"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
