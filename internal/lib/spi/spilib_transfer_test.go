// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package spilib

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"jennifer-lang.dev/jennifer/internal/lib/devio"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// fakeDriver stands in for spidev: it answers SPI_IOC_MESSAGE(1) by echoing
// tx into rx with every byte inverted, refuses a message over its bufsiz with
// EMSGSIZE (as spidev_message does), and accepts the configuration ioctls.
type fakeDriver struct {
	mu       sync.Mutex
	bufsiz   int
	messages int
	speeds   []uint32
	entered  chan struct{} // closed when a transfer enters the ioctl, if set
	release  chan struct{} // a transfer in the ioctl waits for it, if set
}

func (d *fakeDriver) ioctl(_ int, req uintptr, p unsafe.Pointer) error {
	if req != spiMessage1() {
		return nil
	}
	x := (*spiIocTransfer)(p)
	d.mu.Lock()
	d.messages++
	d.speeds = append(d.speeds, x.speedHz)
	bufsiz := d.bufsiz
	d.mu.Unlock()
	if int(x.length) > bufsiz {
		return unix.EMSGSIZE
	}
	if d.entered != nil {
		close(d.entered)
		<-d.release
	}
	// The buffer addresses sit in u64 fields; the field's leading
	// pointer-sized word holds them on 64-bit and little-endian 32-bit targets.
	tx := unsafe.Slice(*(**byte)(unsafe.Pointer(&x.txBuf)), x.length)
	rx := unsafe.Slice(*(**byte)(unsafe.Pointer(&x.rxBuf)), x.length)
	for i := range tx {
		rx[i] = ^tx[i]
	}
	return nil
}

// withFake installs d for the test and registers a device (a regular file,
// whose fd the fake ignores) with the given recorded bufsiz.
func withFake(t *testing.T, d *fakeDriver, bufsiz int) Value {
	t.Helper()
	ResetForTest()
	old := ioctl
	ioctl = d.ioctl
	t.Cleanup(func() { ioctl = old })
	f, err := os.Create(filepath.Join(t.TempDir(), "spidev"))
	if err != nil {
		t.Fatal(err)
	}
	devsMu.Lock()
	nextID++
	id := nextID
	devs[id] = &devState{f: f, speedHz: 500000, bufsiz: bufsiz}
	devsMu.Unlock()
	return devio.Handle(LibraryName, "Device", id)
}

func errKind(err error) (string, string) {
	sig, ok := err.(*runtime.ErrorSignal)
	if !ok {
		return "runtime", err.Error()
	}
	var kind, msg string
	for _, f := range sig.Value.Fields() {
		switch f.Name {
		case "kind":
			kind = f.Value.Str()
		case "message":
			msg = f.Value.Str()
		}
	}
	return kind, msg
}

// TestTransferOverBufsiz: a transfer over spidev's bufsiz is kind "limit"
// before it reaches the kernel (which fails it with a bare "message too
// long"), naming bufsiz and how to raise it, and is not split (which would drop chip
// select mid-transfer). Exactly bufsiz bytes still goes out as one message.
func TestTransferOverBufsiz(t *testing.T) {
	d := &fakeDriver{bufsiz: 4096}
	h := withFake(t, d, 4096)
	v, err := transferFn(runtime.BuiltinCtx{}, []Value{h, runtime.BytesVal(make([]byte, 4096))})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Bytes()) != 4096 || v.Bytes()[0] != 0xff {
		t.Fatalf("rx: %d bytes, first %#x", len(v.Bytes()), v.Bytes()[0])
	}
	_, err = transferFn(runtime.BuiltinCtx{}, []Value{h, runtime.BytesVal(make([]byte, 4097))})
	if err == nil {
		t.Fatal("4097 bytes: no error")
	}
	kind, msg := errKind(err)
	if kind != "limit" || !strings.Contains(msg, "4097 bytes exceed the spidev buffer of 4096 bytes") ||
		!strings.Contains(msg, "spidev.bufsiz") {
		t.Errorf("got %s %q", kind, msg)
	}
	if d.messages != 1 {
		t.Errorf("driver saw %d messages, want 1 (the over-size one must not be sent or split)", d.messages)
	}
}

// TestTransferEMSGSIZE: a driver buffer smaller than the recorded bufsiz (the
// parameter unreadable, a different driver) still surfaces as kind "limit".
func TestTransferEMSGSIZE(t *testing.T) {
	h := withFake(t, &fakeDriver{bufsiz: 16}, 4096)
	_, err := transferFn(runtime.BuiltinCtx{}, []Value{h, runtime.BytesVal(make([]byte, 17))})
	if kind, _ := errKind(err); kind != "limit" {
		t.Errorf("got %v", err)
	}
}

// TestSpidevBufsiz: the module parameter is read when present, else 4096.
func TestSpidevBufsiz(t *testing.T) {
	old := bufsizPath
	t.Cleanup(func() { bufsizPath = old })
	p := filepath.Join(t.TempDir(), "bufsiz")
	bufsizPath = p
	if got := spidevBufsiz(); got != 4096 {
		t.Errorf("missing parameter: %d", got)
	}
	if err := os.WriteFile(p, []byte("65536\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := spidevBufsiz(); got != 65536 {
		t.Errorf("65536: got %d", got)
	}
}

// TestCloseWaitsForTransfer: close waits for a transfer in another task that
// is still in the ioctl before it releases the fd.
func TestCloseWaitsForTransfer(t *testing.T) {
	d := &fakeDriver{bufsiz: 4096, entered: make(chan struct{}), release: make(chan struct{})}
	h := withFake(t, d, 4096)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = transferFn(runtime.BuiltinCtx{}, []Value{h, runtime.BytesVal([]byte{1, 2})})
	}()
	<-d.entered
	closed := make(chan error, 1)
	go func() {
		_, err := closeFn(runtime.BuiltinCtx{}, []Value{h})
		closed <- err
	}()
	// Close is blocked behind the transfer, not merely not yet run.
	if err := testslow.AwaitParked("lib/spi.closeFn", 1); err != nil {
		t.Error(err)
	}
	select {
	case <-closed:
		t.Error("close returned while a transfer was in flight")
	default:
	}
	close(d.release)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}
