// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func jpegSeg(marker byte, body ...byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(body)+2)), body...)
}

// progressiveJPEG is a w x h progressive JPEG of comps full-resolution
// components, whose scans each send one end-of-band run per component.
func progressiveJPEG(w, h, comps, scans int) []byte {
	out := []byte{0xff, 0xd8}
	out = append(out, jpegSeg(0xdb, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)...)
	sof := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(comps)}
	for c := range comps {
		sof = append(sof, byte(c+1), 0x11, 0)
	}
	out = append(out, jpegSeg(0xc2, sof...)...)
	// AC table 0 with one symbol, code 0: an end-of-band run of 2^14 blocks
	// plus 14 bits.
	dht := append([]byte{0x10, 1}, make([]byte, 15)...)
	out = append(out, jpegSeg(0xc4, append(dht, 0xe0)...)...)
	for range scans {
		for c := range comps {
			out = append(out, jpegSeg(0xda, 1, byte(c+1), 0, 1, 1, 0)...)
			for left := (w + 7) / 8 * ((h + 7) / 8); left > 0; left -= 32767 {
				out = append(out, 0x7f, 0xff, 0x00)
			}
		}
	}
	return append(out, 0xff, 0xd9)
}

func decodeKind(t *testing.T, args ...Value) string {
	t.Helper()
	_, err := decodeFn(runtime.BuiltinCtx{}, args)
	if err == nil {
		return ""
	}
	if k := dataerr.KindOf(err); k != "" {
		return k
	}
	return errorKind(t, err)
}

func TestJPEGScanCap(t *testing.T) {
	if k := decodeKind(t, raw(progressiveJPEG(16, 16, 1, maxScans))); k != "" {
		t.Errorf("%d scans: kind %q, want an image", maxScans, k)
	}
	over := progressiveJPEG(16, 16, 1, maxScans+1)
	if k := decodeKind(t, raw(over), decodeOpts(math.MaxInt64)); k != "limit" {
		t.Errorf("%d scans: kind %q, want limit", maxScans+1, k)
	}
	// Stray bytes, fill bytes and a restart marker before a scan, which the
	// decoder skips, do not hide it.
	noisy := bytes.ReplaceAll(over, []byte{0xff, 0xda}, []byte{1, 2, 0xff, 0xd3, 0xff, 0x00, 0xff, 0xff, 0xda})
	if k := decodeKind(t, raw(noisy)); k != "limit" {
		t.Errorf("noisy: kind %q, want limit", k)
	}
	// What follows the end marker is not part of the image.
	tail := append(progressiveJPEG(16, 16, 1, 1), bytes.Repeat(jpegSeg(0xda, 0), 500)...)
	if k := decodeKind(t, raw(tail)); k != "" {
		t.Errorf("trailer: kind %q, want an image", k)
	}
}

// A progressive color JPEG keeps 4 bytes of coefficients a sample, so it is
// charged by the memory its decode takes.
func TestProgressiveMemoryCap(t *testing.T) {
	color := raw(progressiveJPEG(1000, 1000, 3, 1))
	if k := decodeKind(t, color, decodeOpts(1_100_000)); k != "limit" {
		t.Errorf("color at 1.1 Mpx: kind %q, want limit", k)
	}
	if k := decodeKind(t, color, decodeOpts(2_000_000)); k != "" {
		t.Errorf("color at 2 Mpx: kind %q, want an image", k)
	}
	if k := decodeKind(t, raw(progressiveJPEG(1000, 1000, 1, 1)), decodeOpts(1_000_000)); k != "" {
		t.Errorf("gray at its own size: kind %q, want an image", k)
	}
}

func TestDecodeStopsWhenCancelled(t *testing.T) {
	task := &runtime.TaskState{}
	task.RequestCancel()
	_, err := decodeFn(runtime.BuiltinCtx{Cancel: task}, []Value{raw(progressiveJPEG(16, 16, 1, 1))})
	var re *runtime.RuntimeError
	if !errors.As(err, &re) || re.Kind != "cancelled" {
		t.Errorf("err %v, want kind cancelled", err)
	}
}
