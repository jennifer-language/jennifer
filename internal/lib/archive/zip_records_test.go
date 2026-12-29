// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
)

func zipOf(t *testing.T, dirs, files int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := range dirs {
		if _, err := w.Create(fmt.Sprintf("d%d/", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range files {
		if _, err := w.Create(fmt.Sprintf("f%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Directories are not entries, yet each costs memory: more records than
// 2 * maxEntries + 1024 are refused before zip.NewReader builds them.
func TestZipRecordsCapped(t *testing.T) {
	caps := unpackCaps{total: 1 << 20, entryBytes: 1 << 20, entries: 10}
	if _, err := unpackZip(zipOf(t, 1040, 4), caps); err != nil {
		t.Fatalf("1044 records: %v", err)
	}
	var ce *capError
	b := zipOf(t, 1045, 0)
	if _, err := unpackZip(b, caps); !errors.As(err, &ce) {
		t.Fatalf("1045 records: got %v, want a cap error", err)
	}
	// A record count of 1 in the end record changes nothing.
	end := bytes.LastIndex(b, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint16(b[end+8:], 1)
	binary.LittleEndian.PutUint16(b[end+10:], 1)
	if _, err := unpackZip(b, caps); !errors.As(err, &ce) {
		t.Fatalf("forged count: got %v, want a cap error", err)
	}
}

func TestZipRecordsCount(t *testing.T) {
	b := zipOf(t, 3, 4)
	for name, in := range map[string][]byte{
		"plain":    b,
		"prefixed": append([]byte("#!/bin/sh\n"), b...),
	} {
		if n := zipRecords(in, 100); n != 7 {
			t.Errorf("%s: %d records, want 7", name, n)
		}
	}
	for _, in := range [][]byte{nil, []byte("PK"), bytes.Repeat([]byte("PK\x05\x06"), 9), b[:len(b)-1]} {
		_ = zipRecords(in, 100) // no panic
	}
}
