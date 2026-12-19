// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("gpio", `
-- note: Linux only.
-- full
open(string) gpio.Chip -- Opens the gpiochip device at the path; a node that is not a gpiochip throws.
close(gpio.Chip) null -- Releases every line set up on the chip and closes it; a second close does nothing.
setup(gpio.Chip, int, string) null -- Requests the line at the offset as input or output (gpio.IN or gpio.OUT); throws if already set up.
read(gpio.Chip, int) int -- Returns the value of the line at the offset, 0 or 1.
write(gpio.Chip, int, int) null -- Sets the output line at the offset to 0 or 1.
release(gpio.Chip, int) null -- Releases the line at the offset back to the kernel.
`)
}
