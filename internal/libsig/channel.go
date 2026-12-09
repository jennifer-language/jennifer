// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("channel", `
make(int) channel of any
send(channel of any, any) null
owned recv(channel of any) any
owned recvTimeout(channel of any, int) any
close(channel of any) null
owned select(list of channel of any) any
owned selectTimeout(list of channel of any, int) any
size(channel of any) int
len(channel of any) int
capacity(channel of any) int
`)
	deprecate("channel", "len", "`channel.size`", "0.30.0")
}
