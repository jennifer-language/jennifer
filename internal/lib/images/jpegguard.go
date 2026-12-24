// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"errors"
	"io"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// maxScans caps the scans of one JPEG. Each scan of a progressive image
// visits every block again, and one that changes nothing takes a few bytes,
// so without a cap a small file keeps the decoder busy for hours. Encoders
// write about ten.
const maxScans = 100

// peakBytesPerPixel is what a decode may hold at its peak, per pixel of the
// cap: the decoder's own image and the RGBA copy, 8 + 4 bytes for a 16-bit PNG.
const peakBytesPerPixel = 12

// checkJPEG refuses a JPEG whose decode costs far more than its pixel count
// says: over maxScans scans, or a progressive image whose coefficients (4
// bytes a sample, kept until the last scan) take the decode over
// peakBytesPerPixel * limit bytes. Anything malformed is left for the decoder
// to report.
//
// It follows the marker loop of image/jpeg: entropy-coded data and stray
// bytes up to the next marker are skipped, and nothing is read past the end
// marker. A scan ends at the first marker that is not a restart, which is as
// far as the decoder reads, so no scan can hide from the count.
func checkJPEG(fn string, data []byte, limit int64) error {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return nil
	}
	scans := 0
	for i := 2; ; {
		for i < len(data) && data[i] != 0xff {
			i++
		}
		for i < len(data) && data[i] == 0xff {
			i++
		}
		if i >= len(data) {
			return nil
		}
		marker := data[i]
		i++
		if marker == 0 || marker >= 0xd0 && marker <= 0xd7 {
			continue // an escaped 0xff, a restart marker
		}
		if marker == 0xd9 || i+2 > len(data) {
			return nil
		}
		n := int(data[i])<<8 | int(data[i+1])
		if n < 2 || i+n > len(data) {
			return nil
		}
		seg := data[i+2 : i+n]
		i += n
		switch marker {
		case 0xc2:
			if err := checkProgressive(fn, seg, limit); err != nil {
				return err
			}
		case 0xda:
			if scans++; scans > maxScans {
				return limits.Capf("%s: the JPEG has over %d scans", fn, maxScans)
			}
		}
	}
}

// checkProgressive applies the memory cap to a progressive frame header:
// precision, height, width, component count, then 3 bytes a component.
func checkProgressive(fn string, sof []byte, limit int64) error {
	if len(sof) < 6 || len(sof) != 6+3*int(sof[5]) {
		return nil
	}
	h, w := int64(sof[1])<<8|int64(sof[2]), int64(sof[3])<<8|int64(sof[4])
	var perMCU, maxH, maxV int64 // blocks
	for c := 6; c < len(sof); c += 3 {
		ch, cv := int64(sof[c+1]>>4), int64(sof[c+1]&15)
		if sof[5] == 1 {
			ch, cv = 1, 1 // the decoder ignores a lone component's factors
		}
		perMCU += ch * cv
		maxH, maxV = max(maxH, ch), max(maxV, cv)
	}
	if maxH == 0 || maxV == 0 {
		return nil
	}
	mcus := ((w + 8*maxH - 1) / (8 * maxH)) * ((h + 8*maxV - 1) / (8 * maxV))
	// A block is 64 samples: 256 bytes of coefficients and 64 of image; the
	// RGBA copy adds 4 bytes a pixel, and four components (CMYK) another 4.
	perPixel := int64(4)
	if sof[5] == 4 {
		perPixel = 8
	}
	need := mcus*perMCU*320 + w*h*perPixel
	// The slack keeps the padding of a tiny image out of the comparison.
	if (need-(1<<20))/peakBytesPerPixel > limit {
		return limits.Capf("%s: a %dx%d progressive JPEG needs %d MiB to decode, more than the %d-pixel limit allows", fn, w, h, need>>20, limit)
	}
	return nil
}

// errCancelled stops a decode whose task was cancelled.
var errCancelled = errors.New("decode cancelled")

// cancelReader hands the decoder data in small pieces and stops once the
// calling task is cancelled, so a long decode ends with its task.
type cancelReader struct {
	data []byte
	task *runtime.TaskState
}

func (r *cancelReader) Read(p []byte) (int, error) {
	if r.task != nil && r.task.Cancelled.Load() {
		return 0, errCancelled
	}
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
