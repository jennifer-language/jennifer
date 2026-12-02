// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package gpiolib_test

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	gpiolib "jennifer-lang.dev/jennifer/internal/lib/gpio"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/parser"
)

func run(t *testing.T, src string) error {
	t.Helper()
	gpiolib.ResetForTest()
	prog, err := parser.Parse(src)
	if err != nil {
		return err
	}
	in := interpreter.New()
	in.Out = &bytes.Buffer{}
	iolib.Install(in)
	gpiolib.Install(in)
	return in.Run(prog)
}

func TestGpioErrors(t *testing.T) {
	const chip = `gpio.Chip{id: 1}` // never opened
	cases := []struct{ name, src, want string }{
		{"bad direction", `use gpio; gpio.setup(` + chip + `, 17, "sideways");`, "gpio.IN"},
		// A line offset is a u32; only a pin beyond that is out of range (a pin like
		// 100, valid on many SoC gpiochips, must reach the device, not be rejected).
		{"pin out of range", `use gpio; gpio.setup(` + chip + `, 5000000000, gpio.OUT);`, "out of range"},
		{"bad value", `use gpio; gpio.write(` + chip + `, 17, 5);`, "value must be 0 or 1"},
		{"chip not open", `use gpio; def v as int init gpio.read(` + chip + `, 17);`, "gpio.Chip id 1 is not open"},
		{"too many", `use gpio; gpio.release(` + chip + `, 17, 1);`, "gpio.release expects 2 arguments (gpio.Chip, pin), got 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := run(t, c.src)
			if err == nil {
				t.Fatalf("expected an error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q lacks %q", err.Error(), c.want)
			}
		})
	}
}

// TestPinOnlyRemoved (M30.25): the pin-only forms on a process-wide chip,
// and gpio.chip that selected it, are gone; a pin-only call names the
// gpio.open replacement.
func TestPinOnlyRemoved(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`use gpio; gpio.setup(17, gpio.OUT);`, "gpio.setup expects 3 arguments (gpio.Chip, pin, direction), got 2; there is no process-wide chip: open one with gpio.open(path) and pass the gpio.Chip first"},
		{`use gpio; def v as int init gpio.read(17);`, "gpio.read expects 2 arguments (gpio.Chip, pin), got 1; there is no process-wide chip"},
		{`use gpio; gpio.write(17, 1);`, "gpio.write expects 3 arguments (gpio.Chip, pin, value), got 2; there is no process-wide chip"},
		{`use gpio; gpio.release(17);`, "gpio.release expects 2 arguments (gpio.Chip, pin), got 1; there is no process-wide chip"},
		{`use gpio; gpio.chip("/dev/gpiochip0");`, "chip"},
	} {
		err := run(t, c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.src, err, c.want)
		}
	}
}

// gpio.IN / gpio.OUT are "in" / "out".
func TestGpioDirectionConstants(t *testing.T) {
	if err := run(t, `use gpio; use io; io.printf("%s %s", gpio.IN, gpio.OUT);`); err != nil {
		t.Fatalf("run: %v", err)
	}
}
