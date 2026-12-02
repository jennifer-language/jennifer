// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("gpio", `
open(string) gpio.Chip
close(gpio.Chip) null
setup(gpio.Chip, int, string) null
read(gpio.Chip, int) int
write(gpio.Chip, int, int) null
release(gpio.Chip, int) null
`)
}
