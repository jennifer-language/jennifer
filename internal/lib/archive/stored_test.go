// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

func packBytes(t *testing.T, format string, in []entry) []byte {
	t.Helper()
	v, err := packFn(interpreter.BuiltinCtx{}, []interpreter.Value{str(format), entriesVal(in)})
	if err != nil {
		t.Fatalf("%s pack: %v", format, err)
	}
	return v.Bytes()
}

// TestStoredMimetypeLayout pins what ODF and EPUB require of their first
// member: method 0, no data descriptor, no extra field, so the media type
// sits in the clear at offset 30 + len("mimetype") = 38.
func TestStoredMimetypeLayout(t *testing.T) {
	const media = "application/vnd.oasis.opendocument.text"
	b := packBytes(t, "zip", []entry{
		{name: "mimetype", data: []byte(media), stored: true},
		{name: "content.xml", data: []byte(strings.Repeat("<p/>", 100))},
	})
	le := binary.LittleEndian
	if le.Uint32(b[0:]) != 0x04034b50 {
		t.Fatalf("no local file header at offset 0")
	}
	if flags := le.Uint16(b[6:]); flags&0x8 != 0 {
		t.Errorf("flags %#x: a data descriptor follows the stored member", flags)
	}
	if m := le.Uint16(b[8:]); m != 0 {
		t.Errorf("method %d, want 0 (stored)", m)
	}
	if n := le.Uint16(b[26:]); n != 8 {
		t.Errorf("name length %d, want 8", n)
	}
	if x := le.Uint16(b[28:]); x != 0 {
		t.Errorf("extra field length %d, want 0", x)
	}
	if le.Uint32(b[18:]) != uint32(len(media)) || le.Uint32(b[22:]) != uint32(len(media)) {
		t.Errorf("local header sizes %d/%d, want %d", le.Uint32(b[18:]), le.Uint32(b[22:]), len(media))
	}
	if got := string(b[30:38]); got != "mimetype" {
		t.Errorf("name at 30 = %q", got)
	}
	if got := string(b[38 : 38+len(media)]); got != media {
		t.Errorf("content at 38 = %q, want %q", got, media)
	}
	// Go's reader checks the CRC as it reads; unpack must agree.
	out := roundtrip(t, "zip", []entry{{name: "mimetype", data: []byte(media), stored: true}, {name: "c", data: []byte("x")}})
	if !out[0].stored || out[1].stored {
		t.Errorf("stored = %v, %v; want true, false", out[0].stored, out[1].stored)
	}
	if string(out[0].data) != media {
		t.Errorf("data = %q", out[0].data)
	}
}

func TestStoredMtime(t *testing.T) {
	for _, c := range []struct {
		in, want int64
	}{
		{0, 0},
		{315532800, 315532800},   // 1980-01-01, the first DOS second
		{1700000000, 1700000000}, // even
		{1700000001, 1700000000}, // odd rounds down
		{4354819199, 4354819198}, // 2107-12-31 23:59:59
	} {
		out := roundtrip(t, "zip", []entry{{name: "m", data: []byte("d"), mtime: c.in, stored: true}})
		if out[0].mtime != c.want {
			t.Errorf("mtime %d came back %d, want %d", c.in, out[0].mtime, c.want)
		}
	}
	for _, bad := range []int64{1, 315532799, 4354819200} {
		_, err := packFn(interpreter.BuiltinCtx{}, []interpreter.Value{str("zip"),
			entriesVal([]entry{{name: "m", data: []byte("d"), mtime: bad, stored: true}})})
		if err == nil || !strings.Contains(err.Error(), "MS-DOS time") {
			t.Errorf("mtime %d: err = %v, want the MS-DOS range error", bad, err)
		}
	}
}

func TestStoredUTF8Name(t *testing.T) {
	b := packBytes(t, "zip", []entry{{name: "größe.txt", data: []byte("x"), stored: true}})
	if flags := binary.LittleEndian.Uint16(b[6:]); flags&0x800 == 0 {
		t.Errorf("flags %#x: UTF-8 bit not set for a non-ASCII name", flags)
	}
	out := roundtrip(t, "zip", []entry{{name: "größe.txt", data: []byte("x"), stored: true}})
	if out[0].name != "größe.txt" {
		t.Errorf("name = %q", out[0].name)
	}
}

// A tar member has no compression of its own: stored is accepted (an entry
// unpacked from a zip can be packed into a tar) and reads back false.
func TestStoredIgnoredByTar(t *testing.T) {
	for _, format := range []string{"tar", "tar.gz"} {
		out := roundtrip(t, format, []entry{{name: "m", data: []byte("d"), stored: true}})
		if out[0].stored {
			t.Errorf("%s: stored came back true", format)
		}
	}
}

// A member another writer stored is reported as stored.
func TestUnpackReportsForeignStored(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, m := range []uint16{zip.Store, zip.Deflate} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: map[uint16]string{zip.Store: "s", zip.Deflate: "d"}[m], Method: m})
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("data"))
	}
	zw.Close()
	got, err := unpackZip(buf.Bytes(), defaultUnpackCaps())
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].stored || got[1].stored {
		t.Errorf("stored = %v, %v; want true, false", got[0].stored, got[1].stored)
	}
}

// TestDeflatedDosTime: readers that use the MS-DOS fields (Python's
// zipfile, LibreOffice, Windows) must not see a wrapped date. mtime 0 is the
// all-zero date with no timestamp field; a pre-1980 time keeps its exact
// value in the extended timestamp and zero DOS fields.
func TestDeflatedDosTime(t *testing.T) {
	for _, c := range []struct {
		mtime      int64
		date, time uint16
		ext        bool
	}{
		{0, 0, 0, false},
		{1000, 0, 0, true},
		{1700000000, 0x576e, 0xb1aa, true}, // 2023-11-14 22:13:20 UTC
	} {
		b := packBytes(t, "zip", []entry{{name: "a", data: []byte("data"), mtime: c.mtime}})
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		f := zr.File[0]
		if f.ModifiedDate != c.date || f.ModifiedTime != c.time {
			t.Errorf("mtime %d: DOS date/time %#x/%#x, want %#x/%#x", c.mtime, f.ModifiedDate, f.ModifiedTime, c.date, c.time)
		}
		if hasExtTime(f.Extra) != c.ext {
			t.Errorf("mtime %d: timestamp extra field %v, want %v", c.mtime, !c.ext, c.ext)
		}
		if got := roundtrip(t, "zip", []entry{{name: "a", data: []byte("data"), mtime: c.mtime}}); got[0].mtime != c.mtime {
			t.Errorf("mtime %d came back %d", c.mtime, got[0].mtime)
		}
	}
}
