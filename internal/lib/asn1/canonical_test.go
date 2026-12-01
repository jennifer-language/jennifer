// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"encoding/hex"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

func decodeHex(t *testing.T, h string) (interpreter.Value, error) {
	t.Helper()
	b, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	return decodeFn(interpreter.BuiltinCtx{}, []interpreter.Value{interpreter.BytesVal(b)})
}

// Encodings X.690 forbids in BER as in DER are refused at decode, so two byte
// strings never name the same value.
func TestNonCanonicalFormsRefused(t *testing.T) {
	for name, h := range map[string]string{
		"OID padded arc":       "0604802a0304",
		"OID padded first":     "0603808001",
		"high tag below 31":    "1f0500",
		"high tag padded":      "1f8080808080808080800500",
		"INTEGER leading 00":   "0203000001",
		"INTEGER leading ff":   "0202ff80",
		"NULL with content":    "050161",
		"bare end-of-contents": "0000",
	} {
		if _, err := decodeHex(t, h); err == nil {
			t.Errorf("%s (%s): want an error", name, h)
		}
	}
	for name, h := range map[string]string{
		"INTEGER 128":  "02020080",
		"INTEGER -128": "020180",
		"NULL":         "0500",
		"OID 1.2.3.4":  "06032a0304",
		"high tag 31":  "1f1f00",
	} {
		if _, err := decodeHex(t, h); err != nil {
			t.Errorf("%s (%s): %v", name, h, err)
		}
	}
}

// asString refuses PrintableString / IA5String content outside the type's
// character set; pointer indices are digits without sign or leading zero; an
// OID arc with a leading zero is refused when building.
func TestStrictTextIndicesAndArcs(t *testing.T) {
	for _, h := range []string{"13024100", "1602c3a9"} {
		v, err := decodeHex(t, h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := asStringFn(interpreter.BuiltinCtx{}, []interpreter.Value{v}); err == nil {
			t.Errorf("asString of %s: want an error", h)
		}
	}
	seq, err := decodeHex(t, "3003020101")
	if err != nil {
		t.Fatal(err)
	}
	for _, ptr := range []string{"/+0", "/00", "/-0"} {
		if _, err := getFn(interpreter.BuiltinCtx{}, []interpreter.Value{seq, interpreter.StringVal(ptr)}); err == nil {
			t.Errorf("get %q: want an error", ptr)
		}
	}
	if _, err := getFn(interpreter.BuiltinCtx{}, []interpreter.Value{seq, interpreter.StringVal("/0")}); err != nil {
		t.Errorf("get /0: %v", err)
	}
	// An arc past what asn1.oid accepts does not come back out of asOid.
	big, err := decodeHex(t, "060a81ffffffffffffffff7f")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := asOidFn(interpreter.BuiltinCtx{}, []interpreter.Value{big}); err == nil {
		t.Error("asOid of an arc past the maximum: want an error")
	}
	if _, err := encodeOID("1.02.3"); err == nil {
		t.Error("encodeOID(1.02.3): want an error")
	}
}

// Equality of values that share children compares each pair of nodes once:
// sixty levels of sequence([a, a]) are 2^60 paths over 61 nodes.
func TestEqualityOverSharedChildren(t *testing.T) {
	build := func() interpreter.Value {
		v, err := nullFn(interpreter.BuiltinCtx{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 60; i++ {
			list := interpreter.GenericListVal([]interpreter.Value{v, v})
			if v, err = sequenceFn(interpreter.BuiltinCtx{}, []interpreter.Value{list}); err != nil {
				t.Fatal(err)
			}
		}
		return v
	}
	a, b := build(), build()
	done := make(chan bool, 1)
	go func() { done <- a.Equal(b) }()
	select {
	case eq := <-done:
		if !eq {
			t.Fatal("equal values compare unequal")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("equality is exponential in the depth")
	}
}
