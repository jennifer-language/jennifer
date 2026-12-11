// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("spi", `
open(string) spi.Device -- Opens the spidev device at the path in mode 0 at 500 kHz with 8 bits per word.
openWith(string, spi.Options) spi.Device -- Opens the spidev device at the path with the mode, speed and word size of the options.
transfer(spi.Device, bytes) bytes -- Clocks out the bytes and returns the same number of bytes clocked in, chip select held throughout.
close(spi.Device) null -- Closes the device; later calls throw kind "closed" and a second close does nothing.
`)
}
