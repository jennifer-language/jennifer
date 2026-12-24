// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// Universal types in a form or with content X.690 forbids in BER as in DER
// are refused at decode with kind "asn1".
func TestFormAndContentRefused(t *testing.T) {
	for name, h := range map[string]string{
		"empty INTEGER":         "0200",
		"empty ENUMERATED":      "0a00",
		"empty BOOLEAN":         "0100",
		"BOOLEAN of two octets": "0102ffff",
		"primitive SEQUENCE":    "1000",
		"primitive SET":         "1100",
		"constructed INTEGER":   "2203020105",
		"constructed NULL":      "2500",
		"constructed BOOLEAN":   "2103010100",
		"empty OID":             "0600",
		"truncated OID":         "06022a81",
	} {
		_, err := decodeHex(t, h)
		if err == nil {
			t.Errorf("%s (%s): want an error", name, h)
			continue
		}
		if k := dataerr.KindOf(err); k != "asn1" {
			t.Errorf("%s (%s): %v: kind %q, want asn1", name, h, err, k)
		}
	}
	for name, h := range map[string]string{
		"BOOLEAN":              "0101ff",
		"empty SEQUENCE":       "3000",
		"constructed OCTET":    "2403040161",
		"context primitive 0":  "8000",
		"context constructed":  "a0020500",
		"INTEGER 0":            "020100",
		"indefinite SEQUENCE":  "3080020101" + "0000",
		"OID two sub-ids long": "06032a8101",
	} {
		if _, err := decodeHex(t, h); err != nil {
			t.Errorf("%s (%s): %v", name, h, err)
		}
	}
}

// An IMPLICIT tag read back as a universal type (retag) runs decode's checks,
// so no path reaches asInt / asOid / isNull / asBool with content decode
// refuses.
func TestRetagToUniversalIsCanonical(t *testing.T) {
	retag := func(h string, tag int64) (runtime.Value, error) {
		v, err := decodeHex(t, h)
		if err != nil {
			t.Fatalf("decode %s: %v", h, err)
		}
		return call(retagFn, runtime.StringVal("universal"), runtime.IntVal(tag), v)
	}
	for _, c := range []struct {
		h    string
		tag  int64
		want string
	}{
		{"80020005", tagInteger, "integer with a redundant leading octet"},
		{"8a02ff80", tagEnumerated, "with a redundant leading octet"},
		{"8000", tagInteger, "with no content octets"},
		{"86032a8001", tagOID, "padded with a leading 0x80 octet"},
		{"86022a81", tagOID, "truncated OID sub-identifier"},
		{"8000", tagOID, "OID with no content octets"},
		{"85020000", tagNull, "NULL with 2 content octets"},
		{"81020000", tagBoolean, "BOOLEAN with 2 content octets"},
		{"8000", tagSequence, "primitive"},
		{"a0020500", tagInteger, "constructed"},
	} {
		_, err := retag(c.h, c.tag)
		if err == nil {
			t.Errorf("retag %s to %d: want an error", c.h, c.tag)
			continue
		}
		if k := dataerr.KindOf(err); k != "asn1" || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "asn1.retag: ") {
			t.Errorf("retag %s to %d: %v (kind %q), want asn1 %q", c.h, c.tag, err, k, c.want)
		}
	}
	// Canonical content still reads back.
	v, err := retag("80020080", tagInteger)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := call(asIntFn, v); err != nil || n.Int() != 128 {
		t.Errorf("asInt: %v %v", n, err)
	}
	v, err = retag("86032a0304", tagOID)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := call(asOidFn, v); err != nil || s.Str() != "1.2.3.4" {
		t.Errorf("asOid: %v %v", s, err)
	}
	v, err = retag("8500", tagNull)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := call(isNullFn, v); err != nil || !b.Bool() {
		t.Errorf("isNull: %v %v", b, err)
	}
	// A constructed context element becomes a SEQUENCE; other universal
	// types and other classes take any content.
	for _, c := range []struct {
		h     string
		class string
		tag   int64
	}{
		{"a0020500", "universal", tagSequence},
		{"80020005", "universal", tagOctetString},
		{"80020005", "context", tagInteger},
		{"80020005", "application", tagOID},
	} {
		v, err := decodeHex(t, c.h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call(retagFn, runtime.StringVal(c.class), runtime.IntVal(c.tag), v); err != nil {
			t.Errorf("retag %s to %s %d: %v", c.h, c.class, c.tag, err)
		}
	}
}

// A builder makes no universal element decode refuses: tag 0 is the
// end-of-contents marker, and the primitive-only types take no child.
func TestUniversalTagsThatHoldNoValue(t *testing.T) {
	v, err := decodeHex(t, "80020005")
	if err != nil {
		t.Fatal(err)
	}
	universal := func(fn runtime.Builtin, tag int64) error {
		_, err := call(fn, runtime.StringVal("universal"), runtime.IntVal(tag), v)
		return err
	}
	for name, fn := range map[string]runtime.Builtin{"retag": retagFn, "tagged": taggedFn} {
		if err := universal(fn, 0); err == nil || dataerr.KindOf(err) != "" {
			t.Errorf("%s to universal 0: %v, want a misuse error", name, err)
		}
	}
	for _, tag := range []int64{tagBoolean, tagInteger, tagEnumerated, tagNull, tagOID} {
		if err := universal(taggedFn, tag); dataerr.KindOf(err) != "asn1" {
			t.Errorf("tagged universal %d: %v, want an asn1 error", tag, err)
		}
	}
	for _, tag := range []int64{tagSequence, tagOctetString} {
		if err := universal(taggedFn, tag); err != nil {
			t.Errorf("tagged universal %d: %v", tag, err)
		}
	}
	if _, err := call(taggedFn, runtime.StringVal("context"), runtime.IntVal(0), v); err != nil {
		t.Errorf("tagged context 0: %v", err)
	}
}
