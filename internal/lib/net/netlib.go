// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package netlib implements Jennifer's `net` library:
// blocking TCP, UDP and Unix domain sockets (with descriptor passing) plus
// DNS lookups. The
// design mirrors `fs`: blocking on purpose, with non-blocking
// use composed through `spawn` rather than a duplicated
// `*Async` surface.
//
// Name resolution follows the files internal/dnsconf picks (M29.5).
//
// The library uses a build-tag split. The default `jennifer`
// binary (standard-Go build) ships the real implementations in
// netlib_std.go; `jennifer-tiny` (TinyGo build) ships stubs in
// netlib_tinygo.go that return a friendly runtime error pointing
// the user back at `jennifer`. Same shape as `os.run` /
// `os.spawn` under TinyGo.
//
// Handles use the integer-registry pattern from hash and
// fs: `net.Conn{id as int}`, `net.Listener{id as int}`,
// `net.UDPSocket{id as int}` on the Jennifer side; live Go state
// lives in per-registry maps guarded by mutexes.
package netlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "net"

// Value type alias keeps signatures short.
type Value = runtime.Value

// Install registers the net surface with the interpreter.
// The actual implementations of connect / connectWith / listen / accept / read /
// write / address / listenUDP / sendTo / recvFrom / lookup /
// reverseLookup are provided by the build-tag-selected file
// (netlib_std.go or netlib_tinygo.go); this file registers them
// and installs the shared verbs (close, struct definitions).
func Install(in runtime.Registry) {
	// The resolver configuration (JENNIFER_RESOLV_CONF / JENNIFER_HOSTS, the
	// prefix's etc, /etc) is picked once per process; see internal/dnsconf.
	setupDNS()

	// Structs.
	in.RegisterNamespacedStruct(LibraryName, "Conn", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Listener", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "UDPSocket", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Datagram", []parser.StructField{
		{Name: "data", Type: parser.PrimitiveType(parser.TypeBytes)},
		{Name: "peer", Type: parser.PrimitiveType(parser.TypeString)},
		// truncated: the datagram was longer than recvFrom's n, so data holds
		// only its first n bytes (the rest is gone - a datagram is read whole).
		{Name: "truncated", Type: parser.PrimitiveType(parser.TypeBool)},
	})
	// TLS handshake options; the zero value verifies against the system
	// roots. `skipVerify: true` accepts any certificate (insecure); a
	// non-empty `caCert` (PEM) trusts a specific / self-signed certificate.
	// `minVersion` ("1.2" / "1.3") and `keyExchange` ("default" / "hybrid" /
	// "classical"), empty = the default (internal/tlsconf).
	in.RegisterNamespacedStruct(LibraryName, "TLSOptions", []parser.StructField{
		{Name: "skipVerify", Type: parser.PrimitiveType(parser.TypeBool)},
		{Name: "caCert", Type: parser.PrimitiveType(parser.TypeBytes)},
		{Name: "minVersion", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "keyExchange", Type: parser.PrimitiveType(parser.TypeString)},
	})
	// Options of connectWith / startTLSWith / lookupWith / reverseLookupWith;
	// the zero value is a plaintext connect within the default deadline.
	// timeoutMs: 0 = DefaultTimeoutMs, the largest int = none, negative throws.
	in.RegisterNamespacedStruct(LibraryName, "ConnectOptions", []parser.StructField{
		{Name: "timeoutMs", Type: parser.PrimitiveType(parser.TypeInt)},
		{Name: "tls", Type: parser.PrimitiveType(parser.TypeBool)},
		{Name: "tlsOptions", Type: parser.Type{Kind: parser.TypeStruct, StructNS: LibraryName, StructName: "TLSOptions"}},
	})
	// The options of lookupWith / reverseLookupWith. timeoutMs as in
	// ConnectOptions. dnsServers ("ip" or "ip:port", port 53 by default, at
	// most 16): lookupWith asks those servers alone (no hosts file, no search
	// list); empty is the configured resolver. reverseLookupWith refuses it.
	in.RegisterNamespacedStruct(LibraryName, "LookupOptions", []parser.StructField{
		{Name: "timeoutMs", Type: parser.PrimitiveType(parser.TypeInt)},
		{Name: "dnsServers", Type: parser.ListType(parser.PrimitiveType(parser.TypeString))},
	})
	// The options of readAllWith. maxBytes: 0 = the default cap (256 MiB),
	// math.MAX_INT = none, negative throws.
	in.RegisterNamespacedStruct(LibraryName, "ReadOptions", []parser.StructField{
		{Name: "maxBytes", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	// A transport failure (refused, reset, unreachable, DNS, TLS): kind "net",
	// thrown by every call that touches a socket. `op` names the call that
	// failed, `reason` why; `sent` and `replied` are the exchange facts a
	// protocol module (http) fills in, false from net itself.
	in.RegisterNamespacedStruct(LibraryName, "NetError", []parser.StructField{
		{Name: "kind", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "message", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "op", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "reason", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "sent", Type: parser.PrimitiveType(parser.TypeBool)},
		{Name: "replied", Type: parser.PrimitiveType(parser.TypeBool)},
	})

	// Unix domain sockets: the peer's credentials, and open descriptors
	// passed over a unix: stream connection (SCM_RIGHTS).
	in.RegisterNamespacedStruct(LibraryName, "Cred", []parser.StructField{
		{Name: "pid", Type: parser.PrimitiveType(parser.TypeInt)},
		{Name: "uid", Type: parser.PrimitiveType(parser.TypeInt)},
		{Name: "gid", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Fd", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "FdRead", []parser.StructField{
		{Name: "data", Type: parser.PrimitiveType(parser.TypeBytes)},
		{Name: "fds", Type: parser.ListType(parser.Type{Kind: parser.TypeStruct, StructNS: LibraryName, StructName: "Fd"})},
	})

	// TCP.
	in.RegisterNamespaced(LibraryName, "connect", connectFn)
	in.RegisterNamespaced(LibraryName, "connectWith", connectWithFn)
	in.RegisterNamespaced(LibraryName, "connectTLS", connectTLSFn)
	in.RegisterNamespaced(LibraryName, "startTLS", startTLSFn)
	in.RegisterNamespaced(LibraryName, "startTLSWith", startTLSWithFn)
	in.RegisterNamespaced(LibraryName, "listen", listenFn)
	in.RegisterNamespaced(LibraryName, "accept", acceptFn)
	in.RegisterNamespacedOwned(LibraryName, "readBytes", readBytesFn)
	in.RegisterNamespacedOwned(LibraryName, "readAll", readAllFn)
	in.RegisterNamespacedOwned(LibraryName, "readAllWith", readAllWithFn)
	in.RegisterNamespacedOwned(LibraryName, "readN", readNFn)
	in.RegisterNamespaced(LibraryName, "writeBytes", writeBytesFn)
	in.RegisterNamespaced(LibraryName, "setReadDeadline", setReadDeadlineFn)
	in.RegisterNamespaced(LibraryName, "setWriteDeadline", setWriteDeadlineFn)
	in.RegisterNamespaced(LibraryName, "setIdleTimeout", setIdleTimeoutFn)
	in.RegisterNamespaced(LibraryName, "address", addressFn)
	in.RegisterNamespaced(LibraryName, "abort", abortFn)

	// UDP.
	in.RegisterNamespaced(LibraryName, "listenUDP", listenUDPFn)
	in.RegisterNamespaced(LibraryName, "sendTo", sendToFn)
	in.RegisterNamespacedOwned(LibraryName, "recvFrom", recvFromFn)
	in.RegisterNamespaced(LibraryName, "setBroadcast", setBroadcastFn)
	in.RegisterNamespaced(LibraryName, "bindToDevice", bindToDeviceFn)

	// Unix domain sockets.
	in.RegisterNamespaced(LibraryName, "peerCred", peerCredFn)
	in.RegisterNamespaced(LibraryName, "fdOf", fdOfFn)
	in.RegisterNamespaced(LibraryName, "writeWithFds", writeWithFdsFn)
	in.RegisterNamespacedOwned(LibraryName, "readWithFds", readWithFdsFn)
	in.RegisterNamespaced(LibraryName, "fdToFile", fdToFileFn)
	in.RegisterNamespaced(LibraryName, "fdToConn", fdToConnFn)
	in.RegisterNamespaced(LibraryName, "fdToListener", fdToListenerFn)
	in.RegisterNamespaced(LibraryName, "inheritedFd", inheritedFdFn)

	// DNS.
	in.RegisterNamespacedOwned(LibraryName, "lookup", lookupFn)
	in.RegisterNamespacedOwned(LibraryName, "lookupWith", lookupWithFn)
	in.RegisterNamespacedOwned(LibraryName, "reverseLookup", reverseLookupFn)
	in.RegisterNamespacedOwned(LibraryName, "reverseLookupWith", reverseLookupWithFn)

	// Polymorphic close - dispatches on the argument's struct tag.
	// Lives here (not in the build-tag files) because dispatch is
	// pure Jennifer-value logic; the actual close syscall is in the
	// build-tag file.
	in.RegisterNamespaced(LibraryName, "close", closeFn)
}

// makeConn / makeListener / makeUDPSocket construct the Jennifer
// struct values wrapping a registry id. Defined here so both build
// tags can produce them.
func makeConn(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Conn", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeListener(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Listener", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeUDPSocket(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "UDPSocket", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeFd(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Fd", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeFdRead(data []byte, fds []Value) Value {
	fdType := parser.Type{Kind: parser.TypeStruct, StructNS: LibraryName, StructName: "Fd"}
	return runtime.NamespacedStructVal(LibraryName, "FdRead", []runtime.StructField{
		{Name: "data", Value: runtime.BytesVal(data)},
		{Name: "fds", Value: runtime.ListVal(fdType, fds)},
	})
}

func makeCred(pid, uid, gid int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Cred", []runtime.StructField{
		{Name: "pid", Value: runtime.IntVal(pid)},
		{Name: "uid", Value: runtime.IntVal(uid)},
		{Name: "gid", Value: runtime.IntVal(gid)},
	})
}

func makeDatagram(data []byte, peer string, truncated bool) Value {
	return runtime.NamespacedStructVal(LibraryName, "Datagram", []runtime.StructField{
		{Name: "data", Value: runtime.BytesVal(data)},
		{Name: "peer", Value: runtime.StringVal(peer)},
		{Name: "truncated", Value: runtime.BoolVal(truncated)},
	})
}

// NetErrorKind is the kind of every transport failure: a generic kind, which
// a module that rewraps the errors it catches passes on unchanged.
const NetErrorKind = "net"

// newNetError throws a net.NetError anchored at the call site: `op` is the
// socket call that failed ("connect", "handshake", "read", "write", "accept",
// "listen", "lookup"), `reason` one of refused / reset / unreachable / dns /
// tls / other. The message is the text the error had as a runtime error.
func newNetError(ctx runtime.BuiltinCtx, op, reason, message string) error {
	v := runtime.NamespacedStructVal(LibraryName, "NetError", []runtime.StructField{
		{Name: "kind", Value: runtime.StringVal(NetErrorKind)},
		{Name: "message", Value: runtime.StringVal(message)},
		{Name: "op", Value: runtime.StringVal(op)},
		{Name: "reason", Value: runtime.StringVal(reason)},
		{Name: "sent", Value: runtime.BoolVal(false)},
		{Name: "replied", Value: runtime.BoolVal(false)},
	})
	return &runtime.ErrorSignal{Value: v, File: ctx.File, Line: ctx.Line, Col: ctx.Col}
}

// extractID pulls the integer id out of a struct value of the given
// namespaced-struct name. Returns a boundary error mentioning what
// the caller passed in so mis-typed arguments surface cleanly.
func extractID(fnName, wantStruct string, v Value) (int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != wantStruct {
		return 0, fmt.Errorf("%s: argument must be a net.%s, got %s", fnName, wantStruct, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: net.%s.id is not int (got %s)", fnName, wantStruct, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: net.%s has no id field", fnName, wantStruct)
}

// takeStringArg pulls out a positional string argument or errors
// with the role name for context.
func takeStringArg(fnName string, args []Value, idx int, role string) (string, error) {
	if args[idx].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Str(), nil
}

// takeBytesArg pulls out a positional bytes argument.
func takeBytesArg(fnName string, args []Value, idx int, role string) ([]byte, error) {
	if args[idx].Kind != runtime.KindBytes {
		return nil, fmt.Errorf("%s: %s must be bytes, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Bytes(), nil
}

// takeIntArg pulls out a positional non-negative int argument.
func takeIntArg(fnName string, args []Value, idx int, role string) (int64, error) {
	if args[idx].Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fnName, role, args[idx].Kind)
	}
	if args[idx].Int() < 0 {
		return 0, fmt.Errorf("%s: %s must be non-negative, got %d", fnName, role, args[idx].Int())
	}
	return args[idx].Int(), nil
}

// stringSlice wraps a Go []string as a Jennifer `list of string`.
// Used by DNS lookup returns.
func stringSlice(ss []string) Value {
	out := make([]Value, len(ss))
	for i, s := range ss {
		out[i] = runtime.StringVal(s)
	}
	return runtime.ListVal(parser.PrimitiveType(parser.TypeString), out)
}

// closeFn dispatches on the argument's struct tag. Every handle kind (Conn,
// Listener, UDPSocket, Fd) shares this verb, so the caller has one closer to
// remember. A second close does nothing; any later use throws "closed".
func closeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const want = "net.Conn, net.Listener, net.UDPSocket or net.Fd"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.close expects 1 argument (%s), got %d", want, len(args))
	}
	v := args[0]
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName {
		return runtime.Null(), fmt.Errorf("net.close: argument must be a %s; got %s", want, v.Kind)
	}
	switch v.StructName() {
	case "Conn":
		id, err := extractID("net.close", "Conn", v)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.Null(), closeConn(id)
	case "Listener":
		id, err := extractID("net.close", "Listener", v)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.Null(), closeListener(id)
	case "UDPSocket":
		id, err := extractID("net.close", "UDPSocket", v)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.Null(), closeUDP(id)
	case "Fd":
		return runtime.Null(), closeFd(v)
	default:
		return runtime.Null(), fmt.Errorf("net.close: argument must be a %s; got net.%s", want, v.StructName())
	}
}
