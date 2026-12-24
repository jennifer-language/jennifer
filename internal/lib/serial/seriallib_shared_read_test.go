// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package seriallib

import (
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// serial.flush drops what a read with parity on decoded past its n bytes.
func TestFlushDropsDecodedInput(t *testing.T) {
	for _, parity := range []string{"none", "even"} {
		master, slave := ptyPair(t)
		p := openWith(t, slave, field("parity", runtime.StringVal(parity)), field("shared", runtime.BoolVal(true)))
		ctx := runtime.BuiltinCtx{}
		if _, err := master.Write([]byte("STALE")); err != nil {
			t.Fatal(err)
		}
		if v, err := readFn(ctx, []Value{p, runtime.IntVal(1)}); err != nil || string(v.Bytes()) != "S" {
			t.Fatalf("%s: first read %q, %v", parity, v.Bytes(), err)
		}
		if _, err := flushFn(ctx, []Value{p}); err != nil {
			t.Fatal(err)
		}
		if _, err := master.Write([]byte("new")); err != nil {
			t.Fatal(err)
		}
		if v, err := readFn(ctx, []Value{p, runtime.IntVal(3)}); err != nil || v.Bytes()[0] != 'n' {
			t.Errorf("%s: read after flush %q, %v; want the new bytes", parity, v.Bytes(), err)
		}
	}
}

// A flush does not wait for a read that is blocked on an idle line.
func TestFlushBesideBlockedRead(t *testing.T) {
	master, slave := ptyPair(t)
	p := openWith(t, slave, field("parity", runtime.StringVal("even")), field("shared", runtime.BoolVal(true)))
	read := startRead(p, nil)
	time.Sleep(20 * time.Millisecond)
	flushed := make(chan struct{})
	go func() { _, _ = flushFn(runtime.BuiltinCtx{}, []Value{p}); close(flushed) }()
	select {
	case <-flushed:
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("serial.flush waits for the blocked read")
	}
	_, _ = master.Write([]byte("x"))
	if r := <-read; r.err != nil || string(r.v.Bytes()) != "x" {
		t.Errorf("read = %q, %v", r.v.Bytes(), r.err)
	}
}

type readResult struct {
	v   Value
	err error
}

func startRead(p Value, task *runtime.TaskState) chan readResult {
	done := make(chan readResult, 1)
	go func() {
		v, err := readFn(runtime.BuiltinCtx{Cancel: task}, []Value{p, runtime.IntVal(16)})
		done <- readResult{v, err}
	}()
	return done
}

// Cancelling some of the readers of one port wakes exactly those; the others go
// on waiting, without a deadline that is not theirs.
func TestCancelOneOfSeveralReaders(t *testing.T) {
	for _, parity := range []string{"none", "even"} {
		master, slave := ptyPair(t)
		p := openWith(t, slave, field("parity", runtime.StringVal(parity)), field("shared", runtime.BoolVal(true)))
		staying := startRead(p, nil)
		time.Sleep(20 * time.Millisecond) // so that it is the one in the device read
		tasks := []*runtime.TaskState{{}, {}, {}}
		var cancelled []chan readResult
		for _, ts := range tasks {
			cancelled = append(cancelled, startRead(p, ts))
		}
		time.Sleep(20 * time.Millisecond)
		for _, ts := range tasks {
			ts.RequestCancel()
		}
		for i, c := range cancelled {
			select {
			case r := <-c:
				if r.err == nil || r.err.Error() != runtime.ErrTaskCancelled().Error() {
					t.Errorf("%s: cancelled reader %d = %q, %v", parity, i, r.v.Bytes(), r.err)
				}
			case <-time.After(testslow.Scale(5 * time.Second)):
				t.Fatalf("%s: cancelled reader %d still waits", parity, i)
			}
		}
		select {
		case r := <-staying:
			t.Fatalf("%s: the reader that was not cancelled returned %q, %v", parity, r.v.Bytes(), r.err)
		case <-time.After(20 * time.Millisecond):
		}
		_, _ = master.Write([]byte("x"))
		select {
		case r := <-staying:
			if r.err != nil || string(r.v.Bytes()) != "x" {
				t.Errorf("%s: remaining reader = %q, %v", parity, r.v.Bytes(), r.err)
			}
		case <-time.After(testslow.Scale(5 * time.Second)):
			t.Fatalf("%s: the remaining reader misses the data", parity)
		}
	}
}

// Whatever a cancel does to a read racing with arriving bytes, no byte is lost.
func TestCancelKeepsArrivedBytes(t *testing.T) {
	master, slave := ptyPair(t)
	p := openWith(t, slave, field("shared", runtime.BoolVal(true)))
	ctx := runtime.BuiltinCtx{}
	for i := 0; i < 100; i++ {
		ts := &runtime.TaskState{}
		done := startRead(p, ts)
		go ts.RequestCancel()
		_, _ = master.Write([]byte{byte('a' + i%26)})
		r := <-done
		if r.err != nil {
			_, _ = setReadDeadlineFn(ctx, []Value{p, runtime.IntVal(testslow.Scale(2 * time.Second).Milliseconds())})
			r.v, r.err = readFn(ctx, []Value{p, runtime.IntVal(16)})
			_, _ = setReadDeadlineFn(ctx, []Value{p, runtime.IntVal(0)})
		}
		if r.err != nil || string(r.v.Bytes()) != string(rune('a'+i%26)) {
			t.Fatalf("round %d: %q, %v", i, r.v.Bytes(), r.err)
		}
	}
}
