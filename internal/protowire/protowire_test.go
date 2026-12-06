// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package protowire

import (
	"bytes"
	"math"
	"testing"
)

func TestVarint(t *testing.T) {
	for _, c := range []struct {
		v    uint64
		want []byte
	}{
		{0, []byte{0x00}},
		{1, []byte{0x01}},
		{127, []byte{0x7f}},
		{128, []byte{0x80, 0x01}},
		{300, []byte{0xac, 0x02}},
		{math.MaxUint64, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}},
	} {
		got := AppendVarint(nil, c.v)
		if !bytes.Equal(got, c.want) {
			t.Errorf("AppendVarint(%d) = % x, want % x", c.v, got, c.want)
		}
		if VarintLen(c.v) != len(c.want) {
			t.Errorf("VarintLen(%d) = %d, want %d", c.v, VarintLen(c.v), len(c.want))
		}
	}
	if VarintLen(math.MaxUint64) != MaxVarintLen {
		t.Errorf("MaxVarintLen %d, longest varint %d", MaxVarintLen, VarintLen(math.MaxUint64))
	}
}

// The protobuf documentation's examples: field 1 = 150 (08 96 01) and field
// 2 = "testing" (12 07 74 65 73 74 69 6e 67), plus a fixed32 and a fixed64.
func TestFields(t *testing.T) {
	fields := []Field{
		{Number: 1, Wire: Varint, Value: 150},
		{Number: 2, Wire: Bytes, Data: []byte("testing")},
		{Number: 3, Wire: Fixed32, Value: 0x01020304},
		{Number: 4, Wire: Fixed64, Value: 0x0102030405060708},
	}
	want := []byte{
		0x08, 0x96, 0x01,
		0x12, 0x07, 't', 'e', 's', 't', 'i', 'n', 'g',
		0x1d, 0x04, 0x03, 0x02, 0x01,
		0x21, 0x08, 0x07, 0x06, 0x05, 0x04, 0x03, 0x02, 0x01,
	}
	got := Encode(fields)
	if !bytes.Equal(got, want) {
		t.Fatalf("Encode = % x, want % x", got, want)
	}
	if cap(got) != len(want) {
		t.Errorf("Encode allocated %d bytes for %d", cap(got), len(want))
	}
	var one []byte
	for _, f := range fields {
		if n := len(AppendField(nil, f)); n != EncodedLen(f) {
			t.Errorf("field %d: EncodedLen %d, encoded %d", f.Number, EncodedLen(f), n)
		}
		one = AppendField(one, f)
	}
	if !bytes.Equal(one, want) {
		t.Errorf("AppendField one by one differs from Encode")
	}
	if got := AppendTag(nil, 1<<29-1, Bytes); !bytes.Equal(got, []byte{0xfa, 0xff, 0xff, 0xff, 0x0f}) {
		t.Errorf("largest tag = % x", got)
	}
}
