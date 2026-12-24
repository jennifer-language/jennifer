// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"archive/tar"
	"bytes"
	"errors"
	"testing"
)

// TestUnpackBudgetExactlyUsed: members that use up the total cap to the byte
// leave a budget of 0, which must refuse any further content (a hard link, a
// member) and still take an empty member. It used to read as "no cap".
func TestUnpackBudgetExactlyUsed(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 1000)
	build := func(extra ...tar.Header) []byte {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		if err := w.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Size: 1000, Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		w.Write(body)
		for _, h := range extra {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			w.Write(body[:h.Size])
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	link := tar.Header{Name: "l", Typeflag: tar.TypeLink, Linkname: "a"}
	member := tar.Header{Name: "m", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}
	empty := tar.Header{Name: "e", Typeflag: tar.TypeReg, Mode: 0o644}
	for _, c := range []struct {
		name  string
		raw   []byte
		total int64
		want  int // entries, or -1 for a cap error
	}{
		{"exact", build(), 1000, 1},
		{"exact, empty member", build(empty), 1000, 2},
		{"exact, hard link", build(link), 1000, -1},
		{"exact, member", build(member), 1000, -1},
		{"no cap, hard link", build(link), 0, 2},
	} {
		es, err := unpackTarMembers(bytes.NewReader(c.raw), unpackCaps{total: c.total}, 1<<20)
		var ce *capError
		if c.want < 0 {
			if !errors.As(err, &ce) {
				t.Errorf("%s: %d entries, err %v; want a cap error", c.name, len(es), err)
			}
			continue
		}
		if err != nil || len(es) != c.want {
			t.Errorf("%s: %d entries, err %v; want %d", c.name, len(es), err, c.want)
		}
	}
}
