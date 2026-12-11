// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("serial", "serial")
	add("serial", `
open(string, int) serial.Port -- Opens the serial device exclusively in raw 8N1 at the standard baud rate, without flow control.
openWith(string, serial.Options) serial.Port -- Opens the serial device with the full configuration of the options.
read(serial.Port, int) bytes -- Blocks until at least one byte arrives, then returns up to the count; throws kind "timeout" past a read deadline.
write(serial.Port, bytes) null -- Writes all of the bytes to the port; throws kind "timeout" past a write deadline.
flush(serial.Port) null -- Discards the port's buffered input and output.
close(serial.Port) null -- Closes the port; later calls throw kind "closed" and a second close does nothing.
setReadDeadline(serial.Port, int) null -- Arms a read deadline the milliseconds from now (0 clears it); a later read throws kind "timeout".
setWriteDeadline(serial.Port, int) null -- Arms a write deadline the milliseconds from now (0 clears it); a later write throws kind "timeout".
`)
}
