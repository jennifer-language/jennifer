// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addErrorStruct("net", "NetError")
	add("net", `
connect(string) net.Conn
connectWith(string, net.ConnectOptions) net.Conn
connectTLS(string, net.TLSOptions?) net.Conn
startTLS(net.Conn, net.TLSOptions?) net.Conn
startTLSWith(net.Conn, net.ConnectOptions) net.Conn
listen(string) net.Listener
accept(net.Listener) net.Conn
owned readBytes(net.Conn, int) bytes
owned readAll(net.Conn, int?) bytes
owned readAllWith(net.Conn, net.ReadOptions) bytes
owned readN(net.Conn, int) bytes
writeBytes(net.Conn, bytes) null
setReadDeadline(net.Conn|net.UDPSocket, int) null
setWriteDeadline(net.Conn|net.UDPSocket, int) null
setIdleTimeout(net.Conn, int) null
abort(net.Conn) null
address(net.Conn|net.Listener|net.UDPSocket) string
listenUDP(string) net.UDPSocket
sendTo(net.UDPSocket, string, bytes) null
owned recvFrom(net.UDPSocket, int) net.Datagram
setBroadcast(net.UDPSocket, bool) null
bindToDevice(net.UDPSocket, string) null
owned lookup(string) list of string
owned lookupWith(string, net.LookupOptions) list of string
owned reverseLookup(string) list of string
owned reverseLookupWith(string, net.LookupOptions) list of string
close(net.Conn|net.Listener|net.UDPSocket|net.Fd) null
peerCred(net.Conn) net.Cred
fdOf(fs.File|net.Conn|net.Listener|net.UDPSocket) net.Fd
writeWithFds(net.Conn, bytes, list of net.Fd) null
owned readWithFds(net.Conn, int) net.FdRead
fdToFile(net.Fd, string) fs.File
fdToConn(net.Fd) net.Conn
fdToListener(net.Fd) net.Listener
inheritedFd(int) net.Fd
`)
}
