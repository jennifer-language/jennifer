// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package limits

import (
	"errors"
	"io"
	"strings"
)

// Chunks collects a run of bytes of unknown length. A slice grown by append
// copies what it holds and leaves the old copy behind as garbage, so reading up
// to a cap peaks at several times the cap; Chunks keeps every block it filled
// and copies once, in Bytes or String. The zero value is empty.
type Chunks struct {
	full [][]byte
	cur  []byte
	n    int64
}

const (
	minChunk = 512
	maxChunk = 1 << 20
)

// Len is the number of bytes collected.
func (c *Chunks) Len() int64 { return c.n }

// room makes cur have spare capacity. A block is as large as everything before
// it, within the two bounds, so short runs stay small.
func (c *Chunks) room() {
	if len(c.cur) < cap(c.cur) {
		return
	}
	if len(c.cur) > 0 {
		c.full = append(c.full, c.cur)
	}
	c.cur = make([]byte, 0, max(minChunk, min(c.n, maxChunk)))
}

// Append adds a copy of p. The first block is exactly p, so a line that comes in
// one piece costs no spare capacity.
func (c *Chunks) Append(p []byte) {
	if c.n == 0 && len(p) > 0 {
		c.cur = append(c.cur[:0], p...)
		c.n = int64(len(p))
		return
	}
	for len(p) > 0 {
		c.room()
		k := copy(c.cur[len(c.cur):cap(c.cur)], p)
		c.cur = c.cur[:len(c.cur)+k]
		c.n += int64(k)
		p = p[k:]
	}
}

// readAll adds everything r yields up to EOF.
func (c *Chunks) readAll(r io.Reader) error {
	for {
		c.room()
		k, err := r.Read(c.cur[len(c.cur):cap(c.cur)])
		c.cur = c.cur[:len(c.cur)+k]
		c.n += int64(k)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// Bytes returns the collected bytes as one slice and empties c.
func (c *Chunks) Bytes() []byte {
	if len(c.full) == 0 {
		out := c.cur
		*c = Chunks{}
		return out
	}
	out := make([]byte, 0, c.n)
	c.drain(func(b []byte) { out = append(out, b...) })
	return out
}

// String returns the collected bytes as a string and empties c, copying once.
func (c *Chunks) String() string {
	if len(c.full) == 0 {
		out := string(c.cur)
		*c = Chunks{}
		return out
	}
	var sb strings.Builder
	sb.Grow(int(c.n))
	c.drain(func(b []byte) { sb.Write(b) })
	return sb.String()
}

// drain hands out the blocks in order, dropping each one after its use.
func (c *Chunks) drain(use func([]byte)) {
	for i, b := range c.full {
		use(b)
		c.full[i] = nil
	}
	use(c.cur)
	*c = Chunks{}
}
