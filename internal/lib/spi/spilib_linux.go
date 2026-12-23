// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

// Linux implementation of the `spi` library over golang.org/x/sys/unix. The SPI
// ioctl numbers and the spi_ioc_transfer layout come from <linux/spi/spidev.h>
// (x/sys/unix exports neither), computed with the asm-generic _IOC macro so the
// magic numbers are derived, not transcribed.

package spilib

import (
	"errors"
	"fmt"
	"math"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"

	"jennifer-lang.dev/jennifer/internal/lib/devio"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// asm-generic ioctl encoding: dir<<30 | size<<16 | type<<8 | nr.
const (
	iocWrite  = 1
	spiMagic  = 0x6b // 'k'
	xferBytes = 32   // sizeof(struct spi_ioc_transfer)
)

func iow(nr, size uintptr) uintptr {
	return (uintptr(iocWrite) << 30) | (size << 16) | (uintptr(spiMagic) << 8) | nr
}

// SPI ioctl requests.
var (
	spiWrMode       = iow(1, 1) // SPI_IOC_WR_MODE, __u8
	spiWrBits       = iow(3, 1) // SPI_IOC_WR_BITS_PER_WORD, __u8
	spiWrMaxSpeedHz = iow(4, 4) // SPI_IOC_WR_MAX_SPEED_HZ, __u32
)

// spiMessage1 is SPI_IOC_MESSAGE(1): _IOW('k', 0, sizeof(spi_ioc_transfer)).
func spiMessage1() uintptr { return iow(0, xferBytes) }

// spiIocTransfer mirrors struct spi_ioc_transfer (32 bytes, naturally packed).
type spiIocTransfer struct {
	txBuf          uint64
	rxBuf          uint64
	length         uint32
	speedHz        uint32
	delayUsecs     uint16
	bitsPerWord    uint8
	csChange       uint8
	txNbits        uint8
	rxNbits        uint8
	wordDelayUsecs uint8
	pad            uint8
}

// devState is one open device. mu serialises transfer / close on it: close
// must not release the fd number while a transfer still uses it.
type devState struct {
	mu      sync.Mutex
	f       *os.File
	mode    uint8
	speedHz uint32
	bits    uint8 // bits per word; 0 means 8
	bufsiz  int   // spidev's per-message buffer, read at open
}

// wordBytes is the bytes one word takes in a transfer buffer (spidev: 1 for up
// to 8 bits, 2 up to 16, 4 above).
func (d *devState) wordBytes() int {
	switch {
	case d.bits == 0 || d.bits <= 8:
		return 1
	case d.bits <= 16:
		return 2
	}
	return 4
}

func (d *devState) bitsPerWord() uint8 {
	if d.bits == 0 {
		return 8
	}
	return d.bits
}

// defaultBufsiz is spidev's default buffer size (its bufsiz module parameter).
const defaultBufsiz = 4096

// bufsizPath holds spidev's buffer size: the most bytes one SPI_IOC_MESSAGE
// may move, summed over its transfers. A variable for tests.
var bufsizPath = "/sys/module/spidev/parameters/bufsiz"

// spidevBufsiz reads the spidev buffer size, or the default when the
// parameter is not readable (no sysfs, or no spidev module information).
func spidevBufsiz() int {
	raw, err := os.ReadFile(bufsizPath)
	if err != nil {
		return defaultBufsiz
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n <= 0 {
		return defaultBufsiz
	}
	return n
}

// ioctl issues one ioctl; a variable so tests can stand in for the driver.
var ioctl = ioctlPtr

// explain is err's OS text plus a hint for the errno values an spidev open or
// transfer commonly hits. A *PathError's path is dropped: callers name it.
func explain(err error) string {
	var en unix.Errno
	if !errors.As(err, &en) {
		return err.Error()
	}
	switch en {
	case unix.EACCES, unix.EPERM:
		return en.Error() + " (add the user to the group that owns the device, often spi)"
	case unix.EBUSY:
		return en.Error() + " (the device is in use)"
	case unix.ENODEV, unix.ENXIO:
		return en.Error() + " (no SPI controller behind this device node; is SPI enabled?)"
	case unix.ENOTTY:
		return en.Error() + " (not an spidev device)"
	case unix.EINVAL:
		return en.Error() + " (the controller does not support this setting)"
	}
	return en.Error()
}

var (
	devsMu sync.Mutex
	devs   = map[int64]*devState{}
	nextID int64
)

// ResetForTest wipes the registry between tests.
func ResetForTest() {
	devsMu.Lock()
	defer devsMu.Unlock()
	for _, d := range devs {
		if d != nil && d.f != nil {
			_ = d.f.Close()
		}
	}
	devs = map[int64]*devState{}
	nextID = 0
}

func resolveDev(fn string, args []Value) (*devState, error) {
	id, err := devio.HandleID(fn, args[0], LibraryName, "Device")
	if err != nil {
		return nil, err
	}
	devsMu.Lock()
	defer devsMu.Unlock()
	d, ok := devs[id]
	if !ok {
		return nil, runtime.KindedError("closed", fmt.Sprintf("%s: spi.Device id %d is not open (already closed, or never opened)", fn, id))
	}
	return d, nil
}

func ioctlPtr(fd int, req uintptr, p unsafe.Pointer) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(p))
	if e != 0 {
		return e
	}
	return nil
}

// applyConfig pushes mode / bits / speed to the device.
func applyConfig(fd int, mode uint8, speedHz uint32, bits uint8) error {
	if err := ioctl(fd, spiWrMode, unsafe.Pointer(&mode)); err != nil {
		return fmt.Errorf("setting mode %d: %s", mode, explain(err))
	}
	if err := ioctl(fd, spiWrBits, unsafe.Pointer(&bits)); err != nil {
		return fmt.Errorf("setting %d bits per word: %s", bits, explain(err))
	}
	if err := ioctl(fd, spiWrMaxSpeedHz, unsafe.Pointer(&speedHz)); err != nil {
		return fmt.Errorf("setting speed %d Hz: %s", speedHz, explain(err))
	}
	return nil
}

// defaultSpeedHz is the clock spi.open and a zero Options.speedHz use.
const defaultSpeedHz = 500000

// checkModeSpeed validates a mode (0..3, CPOL/CPHA) and a clock in Hz.
func checkModeSpeed(fn string, mode, speed int64) error {
	if mode < 0 || mode > 3 {
		return fmt.Errorf("%s: mode must be 0..3, got %d", fn, mode)
	}
	// speed_hz is a u32: 2^32 would truncate to 0 ("keep the current max").
	if speed <= 0 || speed > math.MaxUint32 {
		return fmt.Errorf("%s: speedHz must be in 1..%d, got %d", fn, uint32(math.MaxUint32), speed)
	}
	return nil
}

// openDevice opens path and applies the configuration.
func openDevice(fn, path string, mode uint8, speedHz uint32, bits uint8) (Value, error) {
	f, oerr := os.OpenFile(path, os.O_RDWR, 0)
	if oerr != nil {
		return runtime.Null(), fmt.Errorf("%s: %s: %s", fn, path, explain(oerr))
	}
	if cerr := applyConfig(int(f.Fd()), mode, speedHz, bits); cerr != nil {
		_ = f.Close()
		return runtime.Null(), fmt.Errorf("%s: %s: %v", fn, path, cerr)
	}
	devsMu.Lock()
	// The registry is capped like serial's, so a program that leaks devices
	// gets a catchable "limit", not the OS descriptor ceiling.
	if len(devs) >= maxDevices {
		devsMu.Unlock()
		_ = f.Close()
		return runtime.Null(), limits.Capf("%s: too many open spi.Device (limit %d); close some with spi.close", fn, maxDevices)
	}
	nextID++
	id := nextID
	devs[id] = &devState{f: f, mode: mode, speedHz: speedHz, bits: bits, bufsiz: spidevBufsiz()}
	devsMu.Unlock()
	return devio.Handle(LibraryName, "Device", id), nil
}

// maxDevices bounds the open-device registry.
const maxDevices = 256

// spi.open(path[, spi.Options]) -> spi.Device. No options, or a literal that
// leaves a field out, takes the default: mode 0, speedHz 500000, bitsPerWord 8.
// An explicit 0 speedHz or bitsPerWord is out of range (see openAs).
func openFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("spi.open expects 1 or 2 arguments (path, spi.Options), got %d", len(args))
	}
	return openAs("spi.open", args)
}

// spi.openWith(path, spi.Options) -> spi.Device, the deprecated alias of
// spi.open with the options.
func openWithFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if err := devio.WantArgs("spi.openWith", args, 2); err != nil {
		return runtime.Null(), err
	}
	return openAs("spi.openWith", args)
}

// openAs is open named fn: args holds the path and, optionally, a spi.Options.
func openAs(fn string, args []Value) (Value, error) {
	path, err := devio.StringArg(fn, args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if len(args) == 1 {
		return openDevice(fn, path, 0, defaultSpeedHz, 8)
	}
	opts := args[1]
	if opts.Kind != runtime.KindStruct || opts.StructNS() != LibraryName || opts.StructName() != "Options" {
		return runtime.Null(), fmt.Errorf("%s: second argument must be a spi.Options, got %s", fn, opts.Kind)
	}
	// speedHz and bitsPerWord declare their defaults, which a literal
	// leaving one out gets; the values here stand in for a struct built
	// without a field. An explicit 0 is out of range.
	mode, speed, bits := int64(0), int64(defaultSpeedHz), int64(8)
	for _, f := range opts.Fields() {
		if f.Value.Kind != runtime.KindInt {
			continue
		}
		switch f.Name {
		case "mode":
			mode = f.Value.Int()
		case "speedHz":
			speed = f.Value.Int()
		case "bitsPerWord":
			bits = f.Value.Int()
		}
	}
	if err := checkModeSpeed(fn, mode, speed); err != nil {
		return runtime.Null(), err
	}
	if bits < 1 || bits > 32 {
		return runtime.Null(), fmt.Errorf("%s: bitsPerWord must be 1..32, got %d", fn, bits)
	}
	return openDevice(fn, path, uint8(mode), uint32(speed), uint8(bits))
}

// limitError is the Error{kind: "limit"} for a transfer over spidev's buffer.
// One transfer is one message with chip select held for its whole length, so
// it is not split: splitting would drop chip select between the parts.
func limitError(ctx runtime.BuiltinCtx, n, bufsiz int) error {
	return runtime.RaiseError("limit", fmt.Sprintf("spi.transfer: %d bytes exceed the spidev buffer of %d bytes "+
		"(one transfer is one chip-select assertion and is not split; raise the spidev.bufsiz module parameter, "+
		"e.g. spidev.bufsiz=65536 on the kernel command line, or transfer in parts if the device allows "+
		"chip select to drop between them)", n, bufsiz), ctx.File, ctx.Line, ctx.Col)
}

// spi.transfer(dev, data) -> bytes. Full-duplex: clocks out len(data) bytes and
// returns the len(data) bytes clocked in simultaneously, in one message (chip
// select asserted throughout). More than spidev's bufsiz bytes is kind "limit".
func transferFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if err := devio.WantArgs("spi.transfer", args, 2); err != nil {
		return runtime.Null(), err
	}
	d, err := resolveDev("spi.transfer", args)
	if err != nil {
		return runtime.Null(), err
	}
	tx, err := devio.BytesArg("spi.transfer", args, 1, "data")
	if err != nil {
		return runtime.Null(), err
	}
	if len(tx) == 0 {
		return runtime.BytesVal(nil), nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.f == nil {
		return runtime.Null(), runtime.RaiseError("closed", "spi.transfer: the device was closed", ctx.File, ctx.Line, ctx.Col)
	}
	if len(tx) > d.bufsiz {
		return runtime.Null(), limitError(ctx, len(tx), d.bufsiz)
	}
	if w := d.wordBytes(); len(tx)%w != 0 {
		return runtime.Null(), fmt.Errorf("spi.transfer: %d bits per word take %d bytes each; %d bytes is not a whole number of words", d.bitsPerWord(), w, len(tx))
	}
	rx := make([]byte, len(tx))
	xfer := spiIocTransfer{
		txBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
		rxBuf:       uint64(uintptr(unsafe.Pointer(&rx[0]))),
		length:      uint32(len(tx)),
		speedHz:     d.speedHz,
		bitsPerWord: d.bitsPerWord(),
	}
	if terr := ioctl(int(d.f.Fd()), spiMessage1(), unsafe.Pointer(&xfer)); terr != nil {
		if errors.Is(terr, unix.EMSGSIZE) {
			return runtime.Null(), limitError(ctx, len(tx), d.bufsiz)
		}
		return runtime.Null(), fmt.Errorf("spi.transfer: %s", explain(terr))
	}
	// Keep tx/rx alive until the ioctl returns (their addresses live in xfer).
	goruntime.KeepAlive(tx)
	goruntime.KeepAlive(rx)
	return runtime.BytesVal(rx), nil
}

// spi.close(dev) -> null. A second close of the same device does nothing.
func closeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if err := devio.WantArgs("spi.close", args, 1); err != nil {
		return runtime.Null(), err
	}
	id, err := devio.HandleID("spi.close", args[0], LibraryName, "Device")
	if err != nil {
		return runtime.Null(), err
	}
	devsMu.Lock()
	d, ok := devs[id]
	if !ok {
		devsMu.Unlock()
		return runtime.Null(), nil
	}
	delete(devs, id)
	devsMu.Unlock()
	d.mu.Lock() // wait for a transfer in flight
	defer d.mu.Unlock()
	f := d.f
	d.f = nil
	if cerr := f.Close(); cerr != nil {
		return runtime.Null(), fmt.Errorf("spi.close: %v", cerr)
	}
	return runtime.Null(), nil
}
