// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package compresslib

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
)

func TestRuns(t *testing.T) {
	seq := func(from, to int) []byte {
		var out []byte
		for i := from; i <= to; i++ {
			out = append(out, byte(i))
		}
		return out
	}
	// The example of Apple's Technical Note TN1023.
	const apple = "feaa0280002afdaa0380002a22f7aa"
	appleRaw := unhexed(t, "aaaaaa80002aaaaaaaaa80002a22aaaaaaaaaaaaaaaaaaaa")
	// A strip tiffcp wrote: runs and literals of more than 128 bytes.
	libtiff := "8107ff077f0102030909" + hex.EncodeToString(seq(0, 122)) + "057b7c7d7e7f80" + "81008100d5000005"
	libtiffRaw := cat(bytes.Repeat([]byte{7}, 130), []byte{1, 2, 3, 9, 9}, seq(0, 128), make([]byte, 300), []byte{5})

	cases := []struct {
		name, algo string
		data, want []byte
	}{
		{"Apple's example", "packbits", unhexed(t, apple), appleRaw},
		{"libtiff's strip", "packbits", unhexed(t, libtiff), libtiffRaw},
		{"empty", "packbits", nil, nil},
		{"128 does nothing", "packbits", []byte{128, 0, 'a', 128, 255, 'b', 128}, []byte("abb")},
		{"128 ends", "runlength", []byte{0, 'a', 255, 'b', 128}, []byte("abb")},
		{"only the end", "runlength", []byte{128}, nil},
		{"longest run", "runlength", []byte{129, 'x', 128}, bytes.Repeat([]byte{'x'}, 128)},
	}
	for _, c := range cases {
		got, err := runsDecode(c.algo, c.data, int64(len(c.want)))
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("%s: %x, %v, want %x", c.name, got, err, c.want)
		}
		if len(c.want) == 0 {
			continue
		}
		var ce *capError
		if _, err := runsDecode(c.algo, c.data, int64(len(c.want)-1)); !errors.As(err, &ce) {
			t.Errorf("%s: one byte under the output: %v, want the cap", c.name, err)
		}
	}
}

func TestRunsRefuse(t *testing.T) {
	cases := []struct {
		name, algo string
		data       []byte
		want       string
	}{
		{"literal past the end", "packbits", []byte{2, 'a', 'b'}, "ends inside a run"},
		{"run without its byte", "packbits", []byte{200}, "ends inside a run"},
		{"literal past the end", "runlength", []byte{1, 'a'}, "ends inside a run"},
		{"no end byte", "runlength", []byte{0, 'a'}, "without an end byte"},
		{"empty", "runlength", nil, "without an end byte"},
		{"bytes after the end", "runlength", []byte{0, 'a', 128, '\n'}, "1 byte(s) after"},
	}
	for _, c := range cases {
		out, err := runsDecode(c.algo, c.data, 1<<20)
		if err == nil || !strings.Contains(err.Error(), c.want) || dataerr.KindOf(err) != dataKind {
			t.Errorf("%s %s: %x, %v, want %q of kind %q", c.algo, c.name, out, err, c.want, dataKind)
		}
	}
}

// FuzzRuns: the two formats read the same bytes up to the first length byte
// 128, and never return more than 64 bytes for one of input.
func FuzzRuns(f *testing.F) {
	f.Add([]byte{0, 'a', 255, 'b', 128})
	f.Add(unhexed(f, "feaa0280002afdaa0380002a22f7aa"))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := runsDecode("runlength", data, 1<<20)
		if err == nil {
			same, err := runsDecode("packbits", data, 1<<20)
			if err != nil || !bytes.Equal(same, out) {
				t.Fatalf("packbits differs: %v", err)
			}
		}
		if out, err = runsDecode("packbits", data, 1<<20); err == nil && len(out) > 64*len(data) {
			t.Fatalf("%d bytes from %d", len(out), len(data))
		}
	})
}
