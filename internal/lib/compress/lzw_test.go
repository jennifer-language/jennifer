// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"bytes"
	stdlzw "compress/lzw"
	"encoding/hex"
	"errors"
	"math/rand"
	"strings"
	"testing"
)

// sample is n bytes that compress, with enough variety to fill the table:
// words drawn from a small vocabulary with random separators.
func sample(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := []string{"stream", "object", "endobj", "xref", "trailer", "/Filter", "/LZWDecode", "0 R", "BT", "ET", "Tj"}
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(words[r.Intn(len(words))])
		b.WriteByte(" \n\t()<>"[r.Intn(7)])
		if r.Intn(5) == 0 {
			b.WriteByte(byte(r.Intn(256)))
		}
	}
	return b.Bytes()[:n]
}

// PDF 32000-1, 7.4.4.2: "-----A---B" is codes 256 45 258 258 65 259 66 257.
func TestLZWPdfExample(t *testing.T) {
	const want = "800b6050220c0c8501"
	got := lzwEncode([]byte("-----A---B"))
	if hex.EncodeToString(got) != want {
		t.Errorf("encode = %x, want %s", got, want)
	}
	raw, _ := hex.DecodeString(want)
	out, err := lzwDecode(raw, 1, 1<<20)
	if err != nil || string(out) != "-----A---B" {
		t.Errorf("decode = %q, %v", out, err)
	}
}

// Round trips across the 9 / 10 / 11 / 12-bit code widths and a clear code
// at the full table, in the early-change form the encoder writes.
func TestLZWRoundTripEarly(t *testing.T) {
	for _, n := range []int{0, 1, 2, 300, 700, 1500, 3500, 9000, 200000} {
		in := sample(n, int64(n))
		out, err := lzwDecode(lzwEncode(in), 1, 1<<30)
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("%d bytes: round trip failed (%v, %d bytes back)", n, err, len(out))
		}
	}
	// Every single byte value, and a long run of one byte (the code-being-
	// defined case, KwKwK).
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	for _, in := range [][]byte{all, bytes.Repeat([]byte{'a'}, 100000)} {
		out, err := lzwDecode(lzwEncode(in), 1, 1<<30)
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("round trip of %d bytes failed: %v", len(in), err)
		}
	}
}

// The late-change form is what Go's compress/lzw (MSB, 8-bit literals) writes:
// lateChange decodes it, early change does not.
func TestLZWLateChangeMatchesGo(t *testing.T) {
	for _, n := range []int{10, 700, 1500, 3500, 9000, 200000} {
		in := sample(n, int64(n)+7)
		var b bytes.Buffer
		w := stdlzw.NewWriter(&b, stdlzw.MSB, 8)
		_, _ = w.Write(in)
		_ = w.Close()
		out, err := lzwDecode(b.Bytes(), 0, 1<<30)
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("%d bytes: late-change decode failed (%v)", n, err)
		}
		if n >= 700 {
			if early, err := lzwDecode(b.Bytes(), 1, 1<<30); err == nil && bytes.Equal(early, in) {
				t.Errorf("%d bytes: early change decoded a late-change stream", n)
			}
		}
	}
}

// encodeNoClear writes a stream that never clears the table: once it is full
// the codes stay 12 bits and no entry is added, as a decoder then reads them.
func encodeNoClear(data []byte, early int) []byte {
	var out []byte
	var buf uint64
	nbits := 0
	emit := func(code, width int) {
		buf = buf<<width | uint64(code)
		nbits += width
		for nbits >= 8 {
			out = append(out, byte(buf>>(nbits-8)))
			nbits -= 8
		}
		buf &= 1<<nbits - 1
	}
	table := map[int]int{}
	next, fresh := lzwFirst, true
	put := func(code int) {
		emit(code, lzwWidth(decoderNext(next, fresh), early))
		fresh = false
	}
	cur := int(data[0])
	for _, b := range data[1:] {
		key := cur<<8 | int(b)
		if code, ok := table[key]; ok {
			cur = code
			continue
		}
		put(cur)
		if next < lzwMaxCodes {
			table[key] = next
		}
		if next <= lzwMaxCodes {
			next++
		}
		cur = int(b)
	}
	put(cur)
	if next <= lzwMaxCodes {
		next++
	}
	put(lzwEnd)
	if nbits > 0 {
		out = append(out, byte(buf<<(8-nbits)))
	}
	return out
}

func TestLZWFullTableWithoutClear(t *testing.T) {
	in := sample(300000, 3)
	for _, early := range []int{0, 1} {
		out, err := lzwDecode(encodeNoClear(in, early), early, 1<<30)
		if err != nil || !bytes.Equal(out, in) {
			t.Fatalf("early=%d: %v", early, err)
		}
	}
}

func TestLZWErrorsAndCap(t *testing.T) {
	good := lzwEncode([]byte("-----A---B"))
	cases := map[string][]byte{
		"without an end code": good[:len(good)-2],
		"after the end":       append(append([]byte(nil), good...), 0),
		"past the table":      {0x80, 0x0b, 0x7f, 0xf0}, // 256 45 then code 511
		"not a literal":       {0x80, 0x40, 0x80},       // 256 258
	}
	for want, data := range cases {
		_, err := lzwDecode(data, 1, 1<<20)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	_, err := lzwDecode(lzwEncode(bytes.Repeat([]byte{'x'}, 10000)), 1, 100)
	var ce *capError
	if !errors.As(err, &ce) {
		t.Errorf("cap: got %v, want a capError", err)
	}
}

// libtiffStrip is the 900 bytes (i*i + i/7) mod 251 as libtiff 4 writes them
// with LZW compression (tiffcp -c lzw): early change, codes past 511 and 1023.
const libtiffStrip = "" +
	"80000020404840322419104a4653d24554c67181c504b3825d82ec0f134fcb17308cb897" +
	"6a060b29c710b8eec20a18d680d312e42e72678cd2af8313246ea20a211ea6d71179ae57" +
	"6a965b462739cc028d0fab888d7388354e47722205cd13d8a1a28119b89305005b090040" +
	"013050e500d3855e7f28895eecf54a14c64312829d6d35eaa52e873d1b8c85c2b148a051" +
	"2995cba65379ed149a56301acee068a89068452b9a801161610cb674084ae906502c9289" +
	"65850b6a3768f918dc19a21bc3b4abc4a8b40e201cc535e8b93812423e0e6eb35398d4ea" +
	"38bd5000d4b8a56e4c6f1dc24aa25399122e681e448cd3e0b5b690238016e7419bbd6477" +
	"1f0219c9b350ec1cde5b23cd4471301dcacb5926d0c733114c8e3c198b04e24118945016" +
	"8681e8902a8ca3b1124f16a671d206056260de4a1767202a210e2511aa0788c401767c07" +
	"83e980050a44d9cc1c10e6c060431ba1d92c798ae5c042431da2d98c1c14e0f122059040" +
	"00f67c0fa0190c0812e12960219a4340004a862650d606958291ea4f8967a94a2b8165e0" +
	"e8171cc520c8131ca558e61f014699463a8920f9e666952438ce2485a0a1ee7099a5d956" +
	"4e924441003d0ec3a0e83b8f6409124993e5697c681c87d02e1889a36118571a47c04a27" +
	"8f8551b40888a3d9667705e3695a778703f18e0b0c45800a2b956038be5c8343c1b01f94" +
	"8078ee708a46006a540424b8284701e468264a83c520625d8986d8e0039361b19c3681e5" +
	"68a47a13a241e0500a202168358486d1302b8306b136310567917e470be1900e6c966470" +
	"d625056071dc6b17e5512e430ee350c02b8a02589023890260a22c0c2360f24413456984" +
	"6c9e40905e278e0499706f81a1c0cc4a98c7c866351466f842301427205c3a97e078b855" +
	"8022a152030be5d0383d9b8221540b0fe750b8658825a85e530484f8425004e550685d89" +
	"26a0cc7b118121722a9dc47062680ec0f1863783a648f6179c04c0a407190440940719e4" +
	"b8c2171ee63932368860d9e266956458da2886e10014789be679825a9585213c4d1304c1" +
	"344f94a5696e619a2709e8068461d8aa3891e581a47b042248e64f99c0186a3493e6b82c" +
	"29922688302e14475074431a8148f667854419ba1f138008c6638664d8143b1c82c99622" +
	"9761c164199621b172211902a9be380064a0565f8b479122191a23b03a608d80c9863a85" +
	"06c11e240065d8f61e1f45f90c2783471964418ac158046b164478dc278640b9f27199c5" +
	"d9544d91c418f63a0de360d6360de3a8f8429204e9585e9a27300406c1b0530e42505b8d" +
	"c0100c42e0891723a81105711c31c03845108314068521323881988019e0943c0cd05220" +
	"c6f04013e014340cd07428c098801de1946c05319412061845188128670581be1b47c08a" +
	"03c2c0240dd0f205c590541e8268210e71261047609f0a60245e0760643ac5606e0643cc" +
	"5d8850a2080758bd12219c1f8191e233c578910ea16c2182e034020798e51b233c640c21" +
	"7c2f05e0be184324688db1ce3d40501c06211c2f87912a2cc698f603e114369010"

func TestLZWReadsLibtiff(t *testing.T) {
	raw, err := hex.DecodeString(libtiffStrip)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 900)
	for i := range want {
		want[i] = byte((i*i + i/7) % 251)
	}
	got, err := lzwDecode(raw, 1, 1<<20)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("libtiff strip: %v (%d bytes)", err, len(got))
	}
	if back, err := lzwDecode(lzwEncode(want), 1, 1<<20); err != nil || !bytes.Equal(back, want) {
		t.Fatalf("round trip: %v", err)
	}
}
