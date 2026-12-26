// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("spi", `
-- note: Linux only.
-- full
open(string, spi.Options?) spi.Device -- Opens the spidev device at the path with the mode, speed and word size of the options (mode 0, 500 kHz, 8 bits per word by default).
transfer(spi.Device, bytes) bytes -- Clocks out the bytes and returns the same number of bytes clocked in, chip select held throughout.
close(spi.Device) null -- Closes the device; later calls throw kind "closed" and a second close does nothing.
`)
}
