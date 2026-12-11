// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addErrorStruct("net", "NetError")
	add("net", `
connect(string) net.Conn -- Opens a TCP connection to the "host:port" (or "unix:path") address, giving up after 30 s with kind "timeout".
connectWith(string, net.ConnectOptions) net.Conn -- Opens a connection to the address with the options' timeout and optional TLS on connect.
connectTLS(string, net.TLSOptions?) net.Conn -- Opens a TCP connection to the address and completes a TLS handshake, both within 30 s.
startTLS(net.Conn, net.TLSOptions?) net.Conn -- Upgrades the open plaintext connection to TLS in place (STARTTLS), giving up after 30 s.
startTLSWith(net.Conn, net.ConnectOptions) net.Conn -- Upgrades the open connection to TLS in place with the options' timeoutMs and tlsOptions.
listen(string) net.Listener -- Binds and listens on the address; ":0" picks an ephemeral port and "unix:path" a unix socket.
accept(net.Listener) net.Conn -- Blocks until the listener accepts a connection and returns it.
owned readBytes(net.Conn, int) bytes -- Blocks for at least one byte and returns what is available, up to the count; empty once the peer has closed.
owned readAll(net.Conn) bytes -- Reads the connection until end of stream, throwing kind "limit" past 256 MiB.
owned readAllWith(net.Conn, net.ReadOptions) bytes -- Reads the connection until end of stream under the options' maxBytes cap.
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
owned lookup(string) list of string -- Resolves the host name to its IPv4 and IPv6 addresses within 30 s.
owned lookupWith(string, net.LookupOptions) list of string -- Resolves the host name with the options' timeout, asking only their dnsServers when given.
owned reverseLookup(string) list of string -- Resolves the IP address to its host names within 30 s.
owned reverseLookupWith(string, net.LookupOptions) list of string -- Resolves the IP address to its host names within the options' timeoutMs.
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
