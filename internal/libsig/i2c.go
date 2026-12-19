// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("i2c", `
-- note: Linux only.
-- full
open(string, int) i2c.Bus -- Opens the I2C bus device and selects the 7-bit slave address (0 to 127).
read(i2c.Bus, int) bytes -- Reads up to the count of raw bytes (at most 8192) from the selected slave.
write(i2c.Bus, bytes) int -- Writes the raw bytes (at most 8192) to the selected slave and returns the count written.
readReg(i2c.Bus, int, int) bytes -- Writes the 1-byte register pointer, then reads up to the count of bytes in a separate transfer.
writeReg(i2c.Bus, int, bytes) int -- Writes the register byte followed by the data in one transaction; returns the data-byte count.
writeRead(i2c.Bus, bytes, int) bytes -- Writes the bytes then reads exactly the count of bytes in one combined transfer with a repeated start.
close(i2c.Bus) null -- Closes the bus; later calls throw kind "closed" and a second close does nothing.
`)
}
