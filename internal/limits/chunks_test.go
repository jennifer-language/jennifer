// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package limits

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"runtime"
	"testing"
)

func TestChunksKeepsContent(t *testing.T) {
	want := make([]byte, 3<<20+7)
	for i := range want {
		want[i] = byte(i * 7 >> 3)
	}
	fill := func() *Chunks {
		c := &Chunks{}
		for i := 0; i < len(want); i += 4093 {
			c.Append(want[i:min(i+4093, len(want))])
		}
		return c
	}
	if c := fill(); c.Len() != int64(len(want)) || !bytes.Equal(c.Bytes(), want) || c.Len() != 0 {
		t.Error("Bytes differs from what was appended, or did not empty")
	}
	if fill().String() != string(want) {
		t.Error("String differs from what was appended")
	}
	if got, err := ReadAll(bytes.NewReader(want), int64(len(want))); err != nil || !bytes.Equal(got, want) {
		t.Errorf("ReadAll at the limit: %v, or other content", err)
	}
	if _, err := ReadAll(bytes.NewReader(want), int64(len(want))-1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ReadAll one past the limit: %v", err)
	}
	var empty Chunks
	if len(empty.Bytes()) != 0 || empty.String() != "" {
		t.Error("the zero value is not empty")
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) { return len(p), nil }

// A read that runs into its limit allocates about the limit, not the several
// times it that growing one slice costs.
func TestLimitedReadsAllocateOnce(t *testing.T) {
	const limit = 16 << 20
	for name, read := range map[string]func() error{
		"ReadAll": func() error {
			_, err := ReadAll(endless{}, limit)
			return err
		},
		"ReadDelim": func() error {
			_, err := ReadDelim(bufio.NewReader(endless{}), '\n', limit)
			return err
		},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := read()
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%s: %v, want ErrTooLarge", name, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > limit*3/2 {
			t.Errorf("%s allocated %d bytes for a limit of %d", name, got, limit)
		}
	}
}

func TestReadDelimSpansBuffers(t *testing.T) {
	line := bytes.Repeat([]byte("abc"), 5000)
	br := bufio.NewReaderSize(bytes.NewReader(append(append([]byte{}, line...), "\nrest"...)), 16)
	got, err := ReadDelim(br, '\n', 1<<20)
	if err != nil || !bytes.Equal(got, append(append([]byte{}, line...), '\n')) {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
	if got, err = ReadDelim(br, '\n', 1<<20); string(got) != "rest" || err != io.EOF {
		t.Errorf("tail %q, %v", got, err)
	}
}
