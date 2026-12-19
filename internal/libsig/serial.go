// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("serial", "serial")
	add("serial", `
-- note: Linux only.
-- full
open(string, serial.Options?) serial.Port -- Opens the serial device with the line configuration of the options (9600 8N1, no flow control, exclusive by default).
open(string, int) serial.Port -- Deprecated shape: the baud rate goes into serial.Options (removed in 0.32.0).
openWith(string, serial.Options) serial.Port -- Deprecated alias of serial.open with the options (removed in 0.32.0).
read(serial.Port, int) bytes -- Blocks until at least one byte arrives, then returns up to the count; throws kind "timeout" past a read deadline.
write(serial.Port, bytes) null -- Writes all of the bytes to the port; throws kind "timeout" past a write deadline.
flush(serial.Port) null -- Discards the port's buffered input and output.
close(serial.Port) null -- Closes the port; later calls throw kind "closed" and a second close does nothing.
setReadDeadline(serial.Port, int) null -- Arms a read deadline the milliseconds from now (0 clears it); a later read throws kind "timeout".
setWriteDeadline(serial.Port, int) null -- Arms a write deadline the milliseconds from now (0 clears it); a later write throws kind "timeout".
`)
}
