// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func b(s string) runtime.Value   { return runtime.BytesVal([]byte(s)) }
func str(s string) runtime.Value { return runtime.StringVal(s) }

// pack / unpack call the builtins the way the interpreter would.
func pack(t *testing.T, args ...runtime.Value) runtime.Value {
	t.Helper()
	v, err := packFn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("pack%v: %v", args, err)
	}
	return v
}

// packOpts builds a compress.PackOptions with level.
func packOpts(level string) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "PackOptions", []runtime.StructField{
		{Name: "level", Value: runtime.StringVal(level)},
	})
}

// packAt calls compress.pack at level.
func packAt(t *testing.T, algo, data, level string) runtime.Value {
	t.Helper()
	v, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(algo), b(data), packOpts(level)})
	if err != nil {
		t.Fatalf("pack(%s, %q, %s): %v", algo, data, level, err)
	}
	return v
}

func unpack(t *testing.T, args ...runtime.Value) runtime.Value {
	t.Helper()
	v, err := unpackFn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("unpack%v: %v", args, err)
	}
	return v
}

func TestRoundTripAll(t *testing.T) {
	data := "the quick brown fox the quick brown fox the quick brown fox"
	for _, algo := range []string{"gzip", "zlib", "deflate"} {
		comp := pack(t, str(algo), b(data))
		if comp.Kind != runtime.KindBytes {
			t.Fatalf("%s: pack result is %s, want bytes", algo, comp.Kind)
		}
		dec := unpack(t, str(algo), comp)
		if string(dec.Bytes()) != data {
			t.Errorf("%s round-trip: got %q", algo, dec.Bytes())
		}
	}
}

// TestPackReusesWritersCleanly packs different inputs in turn so pooled
// compressors are reused, and checks each output is the same as from a fresh
// writer: no state from the previous input may leak into the next.
func TestPackReusesWritersCleanly(t *testing.T) {
	inputs := []string{strings.Repeat("first input ", 200), "x", "", strings.Repeat("abc", 1000)}
	for _, algo := range []string{"gzip", "zlib", "deflate"} {
		for _, level := range []string{"fast", "default", "best"} {
			want := make([][]byte, len(inputs))
			for i, in := range inputs {
				want[i] = packAt(t, algo, in, level).Bytes()
			}
			for round := 0; round < 3; round++ {
				for i, in := range inputs {
					got := packAt(t, algo, in, level)
					if string(got.Bytes()) != string(want[i]) {
						t.Fatalf("%s/%s round %d input %d: output differs from the first pack", algo, level, round, i)
					}
					if dec := unpack(t, str(algo), got); string(dec.Bytes()) != in {
						t.Fatalf("%s/%s round %d input %d: round-trip got %q", algo, level, round, i, dec.Bytes())
					}
				}
			}
		}
	}
}

// TestPackConcurrent packs from several goroutines at once (run under -race).
func TestPackConcurrent(t *testing.T) {
	data := strings.Repeat("concurrent ", 500)
	done := make(chan string, 8)
	for g := 0; g < 8; g++ {
		go func() {
			for i := 0; i < 50; i++ {
				v, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("deflate"), b(data)})
				if err != nil {
					done <- err.Error()
					return
				}
				out, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("deflate"), v})
				if err != nil || string(out.Bytes()) != data {
					done <- "round-trip mismatch"
					return
				}
			}
			done <- ""
		}()
	}
	for g := 0; g < 8; g++ {
		if msg := <-done; msg != "" {
			t.Fatal(msg)
		}
	}
}

func TestGzipMagicAndShrinks(t *testing.T) {
	data := strings.Repeat("abcabcabc", 300)
	out := pack(t, str("gzip"), b(data))
	if len(out.Bytes()) < 2 || out.Bytes()[0] != 0x1f || out.Bytes()[1] != 0x8b {
		t.Errorf("gzip output missing magic 1f 8b: %x", out.Bytes())
	}
	if len(out.Bytes()) >= len(data) {
		t.Errorf("compressible data did not shrink: %d -> %d", len(data), len(out.Bytes()))
	}
}

func TestLevels(t *testing.T) {
	data := strings.Repeat("abcabc", 400)
	fast := packAt(t, "gzip", data, "fast")
	best := packAt(t, "gzip", data, "best")
	if len(best.Bytes()) > len(fast.Bytes()) {
		t.Errorf("best (%d) should not exceed fast (%d)", len(best.Bytes()), len(fast.Bytes()))
	}
	if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("gzip"), b(data), packOpts("turbo")}); err == nil {
		t.Error("expected an error for an unknown level")
	}
}

func TestStreamingMatchesOneShot(t *testing.T) {
	s, err := streamFn(runtime.BuiltinCtx{}, []runtime.Value{str("gzip")})
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"hello ", "world"} {
		if _, err := updateFn(runtime.BuiltinCtx{}, []runtime.Value{s, b(chunk)}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := finalizeFn(runtime.BuiltinCtx{}, []runtime.Value{s})
	if err != nil {
		t.Fatal(err)
	}
	dec := unpack(t, str("gzip"), out)
	if string(dec.Bytes()) != "hello world" {
		t.Errorf("streamed content = %q, want %q", dec.Bytes(), "hello world")
	}
	// finalize consumes the handle: a second finalize / update is kind
	// "closed", a discard does nothing (M29.46).
	_, err = finalizeFn(runtime.BuiltinCtx{}, []runtime.Value{s})
	if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "closed" {
		t.Errorf("second finalize: kind %q (%v), want closed", kind, err)
	}
	_, err = updateFn(runtime.BuiltinCtx{}, []runtime.Value{s, b("x")})
	if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "closed" {
		t.Errorf("update after finalize: kind %q (%v), want closed", kind, err)
	}
	if _, err := discardFn(runtime.BuiltinCtx{}, []runtime.Value{s}); err != nil {
		t.Errorf("discard after finalize: %v", err)
	}
}

// TestDiscardTwice: a second discard does nothing, any other use of a
// discarded stream is kind "closed" (M29.46).
func TestDiscardTwice(t *testing.T) {
	s, err := streamFn(runtime.BuiltinCtx{}, []runtime.Value{str("zlib")})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := discardFn(runtime.BuiltinCtx{}, []runtime.Value{s}); err != nil {
			t.Fatalf("discard %d: %v", i+1, err)
		}
	}
	_, err = updateFn(runtime.BuiltinCtx{}, []runtime.Value{s, b("x")})
	if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "closed" {
		t.Errorf("update after discard: kind %q (%v), want closed", kind, err)
	}
	_, err = finalizeFn(runtime.BuiltinCtx{}, []runtime.Value{s})
	if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "closed" {
		t.Errorf("finalize after discard: kind %q (%v), want closed", kind, err)
	}
}

func TestErrors(t *testing.T) {
	// unknown algorithm in each entry point
	if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("lzma"), b("x")}); err == nil {
		t.Error("pack: unknown algorithm should error")
	}
	if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("lzma"), b("x")}); err == nil {
		t.Error("unpack: unknown algorithm should error")
	}
	if _, err := streamFn(runtime.BuiltinCtx{}, []runtime.Value{str("lzma")}); err == nil {
		t.Error("stream: unknown algorithm should error")
	}
	// decompressing garbage
	if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("gzip"), b("not gzip at all")}); err == nil {
		t.Error("invalid gzip input should error")
	}
	// wrong kinds / arity
	if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("gzip"), runtime.IntVal(5)}); err == nil {
		t.Error("non-bytes input should error")
	}
	if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{b("x")}); err == nil {
		t.Error("missing algo should error")
	}
	// stream-handle validation
	if _, err := extractStreamID("compress.update", runtime.IntVal(1)); err == nil {
		t.Error("non-Stream handle should error")
	}
}

// unpack's maxBytes stops decompression one byte past the cap and raises
// a catchable Error{kind: "limit"} naming it; output that fits is returned
// whole, and a bad maxBytes is an argument error.
func TestUnpackMaxBytes(t *testing.T) {
	data := strings.Repeat("a", 1000)
	for _, algo := range []string{"gzip", "zlib", "deflate"} {
		comp := pack(t, str(algo), b(data))
		got, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str(algo), comp, unpackOpts(1000)})
		if err != nil || string(got.Bytes()) != data {
			t.Errorf("%s: output at exactly maxBytes should be returned whole: %v", algo, err)
		}
		_, err = unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str(algo), comp, unpackOpts(999)})
		sig, ok := err.(*runtime.ErrorSignal)
		if !ok {
			t.Fatalf("%s: over the cap want *ErrorSignal, got %T %v", algo, err, err)
		}
		if k := errorField(sig.Value, "kind"); k != "limit" {
			t.Errorf("%s: kind = %q, want limit", algo, k)
		}
		if m := errorField(sig.Value, "message"); !strings.Contains(m, "999-byte limit") {
			t.Errorf("%s: message %q should name the caller's limit", algo, m)
		}
	}
	comp := pack(t, str("zlib"), b(data))
	bad := runtime.NamespacedStructVal(LibraryName, "UnpackOptions", []runtime.StructField{{Name: "maxBytes", Value: str("10")}})
	for _, o := range []runtime.Value{unpackOpts(-1), bad} {
		if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("zlib"), comp, o}); err == nil {
			t.Errorf("maxBytes %v should be rejected", o)
		}
	}
}

// pack, unpack and stream take their options struct as an optional last
// argument: empty options are the plain call, another type and one argument
// more are refused naming the function; the xWith aliases behave the same.
func TestOptionalOptions(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	must := func(v runtime.Value, err error) runtime.Value {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	data := b(strings.Repeat("abc", 100))
	plain := must(packFn(ctx, []runtime.Value{str("gzip"), data}))
	if got := must(packFn(ctx, []runtime.Value{str("gzip"), data, packOpts("default")})); string(got.Bytes()) != string(plain.Bytes()) {
		t.Error("pack with the default level differs from pack")
	}
	bare := runtime.NamespacedStructVal(LibraryName, "PackOptions", nil)
	if got := must(packFn(ctx, []runtime.Value{str("gzip"), data, bare})); string(got.Bytes()) != string(plain.Bytes()) {
		t.Error("pack with options built without level differs from pack")
	}
	// lzw has the one level "default", which its options may name.
	lzwPlain := must(packFn(ctx, []runtime.Value{str("lzw"), data}))
	for _, o := range []runtime.Value{packOpts("default"), bare} {
		if got := must(packFn(ctx, []runtime.Value{str("lzw"), data, o})); string(got.Bytes()) != string(lzwPlain.Bytes()) {
			t.Error("lzw with the default level differs from pack")
		}
	}
	if got := must(packWithFn(ctx, []runtime.Value{str("gzip"), data, packOpts("best")})); string(got.Bytes()) != string(must(packFn(ctx, []runtime.Value{str("gzip"), data, packOpts("best")})).Bytes()) {
		t.Error("packWith differs from pack with options")
	}
	empty := runtime.NamespacedStructVal(LibraryName, "UnpackOptions", nil)
	if got := must(unpackFn(ctx, []runtime.Value{str("gzip"), plain, empty})); string(got.Bytes()) != string(data.Bytes()) {
		t.Error("unpack with empty options differs from unpack")
	}
	if got := must(unpackWithFn(ctx, []runtime.Value{str("gzip"), plain, empty})); string(got.Bytes()) != string(data.Bytes()) {
		t.Error("unpackWith differs from unpack")
	}
	for _, fn := range []runtime.Builtin{streamFn, streamWithFn} {
		s := must(fn(ctx, []runtime.Value{str("deflate"), packOpts("fast")}))
		if _, err := discardFn(ctx, []runtime.Value{s}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		fn   runtime.Builtin
		args []runtime.Value
		want string
	}{
		{packFn, []runtime.Value{str("gzip"), data, str("best")}, "compress.pack: options must be a compress.PackOptions"},
		{unpackFn, []runtime.Value{str("zlib"), plain, runtime.IntVal(1000)}, "compress.unpack: options must be a compress.UnpackOptions"},
		{streamFn, []runtime.Value{str("gzip"), str("fast")}, "compress.stream: options must be a compress.PackOptions"},
		{packFn, []runtime.Value{str("gzip"), data, packOpts(""), str("x")}, "compress.pack expects 2 or 3 arguments"},
		{unpackFn, []runtime.Value{str("gzip"), plain, empty, str("x")}, "compress.unpack expects 2 or 3 arguments"},
		{streamFn, []runtime.Value{str("gzip"), packOpts(""), str("x")}, "compress.stream expects 1 or 2 arguments"},
		{packFn, []runtime.Value{str("gzip"), data, packOpts("turbo")}, "compress.pack: unknown level"},
		{packWithFn, []runtime.Value{str("gzip"), data, packOpts("turbo")}, "compress.packWith: unknown level"},
		{streamWithFn, []runtime.Value{str("gzip"), str("fast")}, "compress.streamWith: options must be a compress.PackOptions"},
		// level declares the default "default" (M32.12): an explicit "" is
		// an unknown level.
		{packFn, []runtime.Value{str("gzip"), data, packOpts("")}, `compress.pack: unknown level ""`},
		{packFn, []runtime.Value{str("lzw"), data, packOpts("")}, `compress.pack: unknown level ""`},
		{streamFn, []runtime.Value{str("gzip"), packOpts("")}, `compress.stream: unknown level ""`},
		{packFn, []runtime.Value{str("lzw"), data, packOpts("best")}, `compress.pack: lzw has only the level "default", got "best"`},
	} {
		if _, err := c.fn(ctx, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

func errorField(v runtime.Value, name string) string {
	for _, f := range v.Fields() {
		if f.Name == name {
			return f.Value.Str()
		}
	}
	return ""
}
