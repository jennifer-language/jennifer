// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addErrorStruct("net", "NetError")
	add("net", "-- note: `timeoutMs` bounds connect and handshake only: bound reads with `setReadDeadline` / `setIdleTimeout`. `readBytes` is empty once the peer closed.")
	add("net", `
-- full
connect(string, net.ConnectOptions?) net.Conn -- Opens a TCP connection to the "host:port" (or "unix:path") address within the options' timeout (30 s by default, kind "timeout"), with TLS when they ask for it.
connectWith(string, net.ConnectOptions) net.Conn -- Deprecated alias of net.connect with the options (removed in 0.32.0).
connectTLS(string, net.TLSOptions?) net.Conn -- Deprecated: net.connect with tls: true in its options (removed in 0.32.0).
startTLS(net.Conn, net.ConnectOptions?) net.Conn -- Upgrades the open plaintext connection to TLS in place (STARTTLS) within the options' timeoutMs (30 s by default), with their tlsOptions.
startTLS(net.Conn, net.TLSOptions) net.Conn -- Deprecated shape: the TLS options go into net.ConnectOptions (removed in 0.32.0).
startTLSWith(net.Conn, net.ConnectOptions) net.Conn -- Deprecated alias of net.startTLS with the options (removed in 0.32.0).
listen(string) net.Listener -- Binds and listens on the address; ":0" picks an ephemeral port and "unix:path" a unix socket.
accept(net.Listener) net.Conn -- Blocks until the listener accepts a connection and returns it.
owned readBytes(net.Conn, int) bytes -- Blocks for at least one byte and returns what is available, up to the count; empty once the peer has closed.
owned readAll(net.Conn, net.ReadOptions?) bytes -- Reads the connection until end of stream, throwing kind "limit" past the options' maxBytes (256 MiB by default).
owned readAllWith(net.Conn, net.ReadOptions) bytes -- Deprecated alias of net.readAll with the options (removed in 0.32.0).
owned readN(net.Conn, int) bytes -- Reads exactly the count of bytes; a peer closing early throws kind "closed".
writeBytes(net.Conn, bytes) null -- Writes every byte to the connection, blocking until done.
setReadDeadline(net.Conn|net.UDPSocket, int) null -- Arms a read deadline the given milliseconds from now (0 clears it); a later read throws kind "timeout".
setWriteDeadline(net.Conn|net.UDPSocket, int) null -- Arms a write deadline the given milliseconds from now (0 clears it); a later write throws kind "timeout".
setIdleTimeout(net.Conn, int) null -- Makes every read throw kind "timeout" when no byte arrives for the given milliseconds; 0 clears it.
abort(net.Conn) null -- Closes the connection with a TCP reset instead of an orderly close.
address(net.Conn|net.Listener|net.UDPSocket) string -- Returns the peer address of a connection, or the local bound address of a listener or socket.
listenUDP(string) net.UDPSocket -- Binds a UDP socket (or a "unixgram:path" socket) at the address, usable as client and server.
sendTo(net.UDPSocket, string, bytes) null -- Sends the bytes as one datagram to the peer address.
owned recvFrom(net.UDPSocket, int) net.Datagram -- Blocks for one datagram of up to the count of bytes, marking a longer one truncated.
setBroadcast(net.UDPSocket, bool) null -- Enables or disables SO_BROADCAST on the socket so net.sendTo may target a broadcast address.
bindToDevice(net.UDPSocket, string) null -- Binds the socket to the named network interface with SO_BINDTODEVICE ("" clears it); Linux only.
owned lookup(string, net.LookupOptions?) list of string -- Resolves the host name to its IPv4 and IPv6 addresses within the options' timeout (30 s by default), asking only their dnsServers when given.
owned lookupWith(string, net.LookupOptions) list of string -- Deprecated alias of net.lookup with the options (removed in 0.32.0).
owned reverseLookup(string, net.LookupOptions?) list of string -- Resolves the IP address to its host names within the options' timeoutMs (30 s by default).
owned reverseLookupWith(string, net.LookupOptions) list of string -- Deprecated alias of net.reverseLookup with the options (removed in 0.32.0).
close(net.Conn|net.Listener|net.UDPSocket|net.Fd) null -- Closes the handle, removing a unix socket file it created; closing twice does nothing.
peerCred(net.Conn) net.Cred -- Returns the pid, uid and gid of the process at the other end of the unix socket; Linux only.
fdOf(fs.File|net.Conn|net.Listener|net.UDPSocket) net.Fd -- Returns a duplicate of the descriptor behind the handle, which stays open; TLS connections are refused.
writeWithFds(net.Conn, bytes, list of net.Fd) null -- Sends the bytes with the descriptors (at most 253) over the unix socket in one message.
owned readWithFds(net.Conn, int) net.FdRead -- Reads like net.readBytes and also returns the descriptors that arrived with the bytes.
fdToFile(net.Fd, string) fs.File -- Adopts the descriptor as an fs.File in mode "read", "write" or "append".
fdToConn(net.Fd) net.Conn -- Adopts the descriptor of a connected stream socket as a net.Conn.
fdToListener(net.Fd) net.Listener -- Adopts the descriptor of a listening socket as a net.Listener.
inheritedFd(int) net.Fd -- Returns socket-activation descriptor 3 plus the index, when LISTEN_PID and LISTEN_FDS pass it to this process.
`)
}
