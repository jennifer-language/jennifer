// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"math/rand"
	goruntime "runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// libtiffRuns is a page of 5203 columns as run lengths, white first, the rest
// of a row in the colour after the last run; libtiffG4 is what libtiff's
// tiffcp wrote for it. It has every mode, make-up codes of both colours and
// runs past 2560.
var libtiffRuns = [][]int{
	{5203}, {0, 5203}, {2561, 2600}, {64, 1, 63, 1728, 1792, 3}, {65, 2, 62, 1727, 1794, 2},
	{67, 1, 60, 1730, 1791, 1}, {64, 4, 57, 1733, 1788, 4}, {64, 4, 1845},
	{64, 4, 57, 1733, 1788, 4}, {10, 5, 49, 4, 57, 1733, 1788, 4}, {5203},
	{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}, {0, 2, 1, 1, 1, 1, 1, 1}, {5203},
}

const libtiffG4 = "93501f01f03c33901f1c07c1b2766a89a0194372020d6b399c370ca4b0d05050505e23cad0194ca6d2dc" +
	"9cff8888c8e88e88e88e88e88e88e88eabf8888c4446002002"

func unhexed(t testing.TB, s string) []byte {
	t.Helper()
	out, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// packRuns draws rows given as run lengths, one pixel at a time.
func packRuns(rows [][]int, width int, blackIs1 bool) []byte {
	var out []byte
	for _, runs := range rows {
		line := make([]byte, (width+7)/8)
		x := 0
		put := func(n, colour int) {
			for ; n > 0 && x < width; n-- {
				if (colour == 1) == blackIs1 {
					line[x/8] |= 0x80 >> (x % 8)
				}
				x++
			}
		}
		for i, n := range runs {
			put(n, i&1)
		}
		put(width-x, 0)
		out = append(out, line...)
	}
	return out
}

func TestCCITTReadsLibtiff(t *testing.T) {
	data, rows := unhexed(t, libtiffG4), int64(len(libtiffRuns))
	for _, black := range []bool{false, true} {
		want := packRuns(libtiffRuns, 5203, black)
		for _, n := range []int64{0, rows} {
			got, err := ccittDecode(data, ccittOptions{columns: 5203, rows: n, blackIs1: black}, int64(len(want)))
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("rows %d, blackIs1 %v: %v, %d bytes, want %d", n, black, err, len(got), len(want))
			}
		}
	}
}

// Every truncation is refused; with a row count, one that only loses the
// end-of-block code is not.
func TestCCITTTruncated(t *testing.T) {
	data, rows := unhexed(t, libtiffG4), int64(len(libtiffRuns))
	want := packRuns(libtiffRuns, 5203, false)
	whole := 0
	for n := range data {
		if _, err := ccittDecode(data[:n], ccittOptions{columns: 5203}, 1<<20); dataerr.KindOf(err) != dataKind {
			t.Errorf("%d bytes: %v, want kind %q", n, err, dataKind)
		}
		got, err := ccittDecode(data[:n], ccittOptions{columns: 5203, rows: rows}, 1<<20)
		if err == nil && bytes.Equal(got, want) {
			whole++
			continue
		}
		if dataerr.KindOf(err) != dataKind {
			t.Errorf("%d bytes of %d rows: %v, want kind %q", n, rows, err, dataKind)
		}
	}
	if whole != 1 {
		t.Errorf("%d truncations read as a whole page, want 1", whole)
	}
}

// bitWriter writes codes given as "0" and "1".
type bitWriter struct{ bits []byte }

func (w *bitWriter) put(codes ...string) {
	for _, c := range codes {
		w.bits = append(w.bits, strings.ReplaceAll(c, " ", "")...)
	}
}

func (w *bitWriter) align() {
	for len(w.bits)%8 != 0 {
		w.bits = append(w.bits, '0')
	}
}

func (w *bitWriter) bytes() []byte {
	out := make([]byte, (len(w.bits)+7)/8)
	for i, b := range w.bits {
		if b == '1' {
			out[i/8] |= 0x80 >> (i % 8)
		}
	}
	return out
}

const eofb = "000000000001 000000000001"

// encodeG4 codes packed rows (black is 1) pixel by pixel, as T.6 describes it.
func encodeG4(rows []byte, width int, align bool) []byte {
	w := &bitWriter{}
	stride := (width + 7) / 8
	short := [2][]string{strings.Fields(ccittWhite), strings.Fields(ccittBlack)}
	long := [2][]string{strings.Fields(ccittWhiteLong + " " + ccittLong), strings.Fields(ccittBlackLong + " " + ccittLong)}
	run := func(colour, n int) {
		for n >= 64 {
			k := min(n/64, 40)
			w.put(long[colour][k-1])
			n -= k * 64
		}
		w.put(short[colour][n])
	}
	above := make([]byte, stride)
	pixel := func(line []byte, x int) int {
		if x < 0 {
			return 0
		}
		return int(line[x/8] >> (7 - x%8) & 1)
	}
	// next is the first change right of x, to a colour other than not (-1 for any).
	next := func(line []byte, x, not int) int {
		for x++; x < width; x++ {
			if c := pixel(line, x); c != pixel(line, x-1) && c != not {
				return x
			}
		}
		return width
	}
	vertical := map[int]string{0: "1", 1: "011", 2: "000011", 3: "0000011", -1: "010", -2: "000010", -3: "0000010"}
	for ; len(rows) > 0; rows = rows[stride:] {
		line := rows[:stride]
		if align {
			w.align()
		}
		for at, colour := -1, 0; at < width; {
			a1 := max(at, 0)
			for a1 < width && pixel(line, a1) == colour {
				a1++
			}
			b1 := next(above, at, colour)
			b2 := next(above, b1, -1)
			code, near := vertical[a1-b1]
			switch {
			case b2 < a1:
				w.put("0001")
				at = b2
			case near:
				w.put(code)
				at, colour = a1, 1-colour
			default:
				a2 := next(line, a1, -1)
				w.put("001")
				run(colour, a1-max(at, 0))
				run(1-colour, a2-a1)
				at = a2
			}
		}
		above = line
	}
	if align {
		w.align()
	}
	w.put(eofb)
	return w.bytes()
}

// Round trips through the test encoder, whose rows differ from the one above
// by small shifts, new runs and removed ones.
func TestCCITTRoundTrip(t *testing.T) {
	if got := hex.EncodeToString(encodeG4(packRuns(libtiffRuns, 5203, true), 5203, false)); got != libtiffG4 {
		t.Fatalf("the test encoder differs from libtiff:\n%s\n%s", got, libtiffG4)
	}
	r := rand.New(rand.NewSource(33))
	for i := range 400 {
		width := 1 + r.Intn(300)
		if i%20 == 0 {
			width += 6000
		}
		rows := make([][]int, 1+r.Intn(12))
		for y := range rows {
			if y > 0 && r.Intn(4) > 0 {
				rows[y] = append([]int{}, rows[y-1]...)
				for k := range rows[y] {
					rows[y][k] = max(0, rows[y][k]+r.Intn(5)-2)
				}
				continue
			}
			for x := 0; x < width; {
				n := r.Intn(1 + r.Intn(1+width))
				rows[y] = append(rows[y], n)
				x += n + 1
			}
		}
		align := i%2 == 0
		page := packRuns(rows, width, true)
		got, err := ccittDecode(encodeG4(page, width, align), ccittOptions{columns: width, blackIs1: true, byteAlign: align}, 1<<30)
		if err != nil || !bytes.Equal(got, page) {
			t.Fatalf("page %d (%d x %d): %v", i, width, len(rows), err)
		}
	}
}

func TestCCITTRefuses(t *testing.T) {
	code := func(codes ...string) []byte {
		w := &bitWriter{}
		w.put(codes...)
		return w.bytes()
	}
	cases := []struct {
		name string
		data []byte
		o    ccittOptions
		want string
	}{
		{"empty", nil, ccittOptions{columns: 8}, "after 0 rows without an end-of-block code"},
		{"empty with rows", nil, ccittOptions{columns: 8, rows: 1}, "after 0 rows"},
		{"no end-of-block code", code("1111 1111"), ccittOptions{columns: 8}, "after 8 rows without"},
		{"unknown code", code("0000001 0000 0000 0000 0000"), ccittOptions{columns: 8}, "damaged in row 0"},
		{"unknown run", code("001 00000000 00000000 00000000"), ccittOptions{columns: 8}, "damaged in row 0"},
		{"change left of the last", code("001 0111 11 0000010 1", eofb), ccittOptions{columns: 5, rows: 2}, "damaged in row 0"},
		{"change left of the row", code("010 1 1", "0000010", eofb), ccittOptions{columns: 1}, "damaged in row 1"},
		{"change right of the row", code("011", eofb), ccittOptions{columns: 8}, "damaged in row 0"},
		{"run past the row", code("001 10011 11", eofb), ccittOptions{columns: 7}, "damaged in row 0"},
		{"pass past the row", code("0001 1", eofb), ccittOptions{columns: 8}, "damaged in row 0"},
		{"fewer rows", code("1", eofb), ccittOptions{columns: 8, rows: 2}, "after 1 of 2 rows"},
		{"bytes after the last row", code("1", "0000000", "00000000"), ccittOptions{columns: 8, rows: 1}, "1 byte(s) after"},
		{"bytes after the end", append(code("1", eofb), 0), ccittOptions{columns: 8}, "1 byte(s) after"},
		{"fill bits", code("1 0000001 1"), ccittOptions{columns: 8, rows: 2, byteAlign: true}, "fill bits before row 1"},
	}
	for _, c := range cases {
		out, err := ccittDecode(c.data, c.o, 1<<20)
		if err == nil || !strings.Contains(err.Error(), c.want) || dataerr.KindOf(err) != dataKind {
			t.Errorf("%s: %x, %v, want %q of kind %q", c.name, out, err, c.want, dataKind)
		}
	}
}

// An empty run inside a row is no change: the runs beside it are one, so the
// row below refers to the pixels.
func TestCCITTEmptyRuns(t *testing.T) {
	w := &bitWriter{}
	w.put("001", "1000", "0000110111") // 3 white, 0 black
	w.put("001", "1000", "11")         // 3 white, 2 black: the end of 8 columns
	w.put("1", "1", eofb)              // the same row: a change at 6, the end
	got, err := ccittDecode(w.bytes(), ccittOptions{columns: 8, blackIs1: true}, 1<<20)
	if err != nil || !bytes.Equal(got, []byte{0x03, 0x03}) {
		t.Errorf("got %x, %v, want 0303", got, err)
	}
}

// A blank row is one bit, so the cap is checked before a row is added, and
// for a row count before anything is read.
func TestCCITTCap(t *testing.T) {
	blank := bytes.Repeat([]byte{0xFF}, 1000)
	var ce *capError
	for _, rows := range []int64{0, 8000, math.MaxInt64} {
		_, err := ccittDecode(blank, ccittOptions{columns: 1 << 20, rows: rows}, 1<<20)
		if !errors.As(err, &ce) {
			t.Errorf("rows %d: %v, want the cap", rows, err)
		}
	}
	if out, err := ccittDecode([]byte{0xFF}, ccittOptions{columns: 9, rows: 8}, 16); err != nil || len(out) != 16 {
		t.Errorf("exactly the cap: %d bytes, %v", len(out), err)
	}
	if _, err := ccittDecode([]byte{0xFF}, ccittOptions{columns: 9, rows: 8}, 15); !errors.As(err, &ce) {
		t.Errorf("one byte under: %v, want the cap", err)
	}
}

// A row that cannot fit under the cap is not read: neither its columns nor
// memory for them.
func TestCCITTCapBeforeRow(t *testing.T) {
	// 001, white run 1 (000111), black run 1 (010): two changes in 12 bits.
	data := bytes.Repeat([]byte{0b00100011, 0b10100010, 0b00111010}, 1<<18)
	var m0, m1 goruntime.MemStats
	goruntime.ReadMemStats(&m0)
	_, err := ccittDecode(data, ccittOptions{columns: 1 << 20}, 1000)
	goruntime.ReadMemStats(&m1)
	var ce *capError
	if !errors.As(err, &ce) {
		t.Errorf("got %v, want the cap", err)
	}
	if used := m1.TotalAlloc - m0.TotalAlloc; used > 1<<20 {
		t.Errorf("%d KiB allocated for a refused row", used>>10)
	}
}

// FuzzCCITT: whatever decodes has whole rows, and codes back to a page that
// decodes to the same rows.
func FuzzCCITT(f *testing.F) {
	f.Add(unhexed(f, libtiffG4), uint16(5203), uint8(0), false)
	f.Add(encodeG4([]byte{0xF0, 0x0F, 0xAA}, 8, true), uint16(8), uint8(3), true)
	f.Fuzz(func(t *testing.T, data []byte, columns uint16, rows uint8, align bool) {
		o := ccittOptions{columns: int(columns) + 1, rows: int64(rows), blackIs1: true, byteAlign: align}
		out, err := ccittDecode(data, o, 1<<16)
		if err != nil {
			return
		}
		stride := (o.columns + 7) / 8
		if len(out)%stride != 0 || rows > 0 && len(out) != int(rows)*stride {
			t.Fatalf("%d bytes for %d rows of %d", len(out), rows, stride)
		}
		back, err := ccittDecode(encodeG4(out, o.columns, align), ccittOptions{columns: o.columns, blackIs1: true, byteAlign: align}, 1<<16)
		if err != nil || !bytes.Equal(back, out) {
			t.Fatalf("round trip: %v", err)
		}
	})
}

// unpackWith builds a compress.UnpackOptions of the fields given.
func unpackWith(fields ...runtime.StructField) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "UnpackOptions", fields)
}

func intField(name string, v int64) runtime.StructField {
	return runtime.StructField{Name: name, Value: runtime.IntVal(v)}
}

func boolField(name string) runtime.StructField {
	return runtime.StructField{Name: name, Value: runtime.BoolVal(true)}
}

// The options of one algorithm are refused for another, and pack and stream
// write none of the three formats.
func TestCCITTOptions(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	page := runtime.BytesVal(unhexed(t, libtiffG4))
	got, err := unpackFn(ctx, []runtime.Value{str("ccittg4"), page, unpackWith(intField("columns", 5203), boolField("blackIs1"))})
	if err != nil || !bytes.Equal(got.Bytes(), packRuns(libtiffRuns, 5203, true)) {
		t.Fatalf("unpack: %v", err)
	}
	cases := []struct {
		algo string
		opts []runtime.Value
		want string
	}{
		{"ccittg4", nil, "needs compress.UnpackOptions.columns"},
		{"ccittg4", []runtime.Value{unpackWith(intField("rows", 3))}, "needs compress.UnpackOptions.columns"},
		{"ccittg4", []runtime.Value{unpackWith(intField("columns", -1))}, "columns must be 1 to 16777216"},
		{"ccittg4", []runtime.Value{unpackWith(intField("columns", ccittMaxColumns+1))}, "columns must be 1 to 16777216"},
		{"ccittg4", []runtime.Value{unpackWith(intField("columns", 8), intField("rows", -1))}, "rows must be 0"},
		{"ccittg4", []runtime.Value{unpackWith(boolField("lateChange"))}, `lateChange is an option of "lzw", not of "ccittg4"`},
		{"gzip", []runtime.Value{unpackWith(intField("columns", 8))}, `columns is an option of "ccittg4", not of "gzip"`},
		{"lzw", []runtime.Value{unpackWith(intField("rows", 8))}, "rows is an option"},
		{"packbits", []runtime.Value{unpackWith(boolField("blackIs1"))}, "blackIs1 is an option"},
		{"runlength", []runtime.Value{unpackWith(boolField("byteAlign"))}, "byteAlign is an option"},
	}
	for _, c := range cases {
		_, err := unpackFn(ctx, append([]runtime.Value{str(c.algo), page}, c.opts...))
		if err == nil || !strings.Contains(err.Error(), c.want) || dataerr.KindOf(err) != "" {
			t.Errorf("%s: %v, want misuse %q", c.algo, err, c.want)
		}
	}
	for _, algo := range []string{"ccittg4", "packbits", "runlength"} {
		if _, err := packFn(ctx, []runtime.Value{str(algo), b("x")}); err == nil || !strings.Contains(err.Error(), "only read") {
			t.Errorf("pack %s: %v", algo, err)
		}
		if _, err := streamFn(ctx, []runtime.Value{str(algo)}); err == nil || !strings.Contains(err.Error(), "only read") {
			t.Errorf("stream %s: %v", algo, err)
		}
	}
}

func BenchmarkCCITT(b *testing.B) {
	data := unhexed(b, libtiffG4)
	for b.Loop() {
		if _, err := ccittDecode(data, ccittOptions{columns: 5203}, 1<<20); err != nil {
			b.Fatal(err)
		}
	}
}
