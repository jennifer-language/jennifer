// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package httpdlib implements Jennifer's `httpd` library: an HTTP/1.1 server
// engine wrapping Go's `net/http`. It is the server counterpart to the `net`
// client primitives and the `http` client module - a server multiplexes many
// concurrent requests and wants the battle-tested Go engine (keep-alive,
// chunked transfer, TLS / HTTP-2, timeouts, graceful shutdown), where parsing
// each request in the tree-walker would be the wrong place for the hot path.
//
// Request handling is a **pull loop**. A Jennifer handler cannot be a callback
// handed to Go: the tree-walker is not re-entered from `net/http`'s own handler
// goroutines. Instead `net/http` accepts
// and parses concurrently on its own goroutines and hands the interpreter one
// request at a time: `httpd.accept($srv)` blocks for the next request and
// `httpd.respond($req, status, body)` answers it. The two concurrency worlds
// stay separate - Go owns the I/O concurrency, and a `.j` program opts into
// per-request parallelism with its own `spawn` (several `spawn`ed workers can
// each call `httpd.accept` on the same server handle to form a worker pool).
//
// Like `net`, the library uses a build-tag split: the real engine lives in
// httpdlib_std.go (default `jennifer`), and httpdlib_tinygo.go stubs every
// entry point with a friendly error under `jennifer-tiny` (no netdev in
// TinyGo's runtime). Handles use the integer-registry pattern:
// `httpd.Server{id as int}` and `httpd.Request{id as int}` on the Jennifer
// side, live Go state in mutex-guarded registries.
package httpdlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "httpd"

// Value type alias keeps signatures short.
type Value = runtime.Value

// Install registers the httpd surface. The listen / accept / respond / ...
// implementations come from the build-tag-selected file (httpdlib_std.go or
// httpdlib_tinygo.go); this file registers them and the shared struct types.
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Server", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Request", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	// Stream is a response sent in parts (respondStream).
	in.RegisterNamespacedStruct(LibraryName, "Stream", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	// Options carries the per-server limits, TLS certificate and switches for
	// httpd.listen with options. A 0 field selects that limit's built-in default.
	in.RegisterNamespacedStruct(LibraryName, "Options", []types.Field{
		{Name: "maxBodyBytes", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxInFlight", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "respondTimeoutMs", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "bodyTimeoutMs", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "writeTimeoutMs", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxHeaderBytes", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "dirListing", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "followSymlinks", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "certPem", Type: types.PrimitiveType(types.TypeBytes)},
		{Name: "keyPem", Type: types.PrimitiveType(types.TypeBytes)},
		{Name: "etag", Type: types.PrimitiveType(types.TypeBool)},
		// TLS only: "auto" / "1.2" / "1.3", and "default" / "hybrid" /
		// "classical" (internal/tlsconf).
		{Name: "minVersion", Type: types.PrimitiveType(types.TypeString), Default: `"auto"`},
		{Name: "keyExchange", Type: types.PrimitiveType(types.TypeString), Default: `"default"`},
		{Name: "maxStreams", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxQueued", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxConnections", Type: types.PrimitiveType(types.TypeInt)},
	})

	// Lifecycle.
	in.RegisterNamespaced(LibraryName, "listen", listenFn)
	in.RegisterNamespaced(LibraryName, "setMaxBufferBudget", setMaxBufferBudgetFn)
	in.RegisterNamespaced(LibraryName, "setMaxBufferBudgetFromRAM", setMaxBufferBudgetFromRAMFn)
	in.RegisterNamespaced(LibraryName, "address", addressFn)
	in.RegisterNamespaced(LibraryName, "maxInFlight", maxInFlightFn)
	in.RegisterNamespaced(LibraryName, "maxStreams", maxStreamsFn)
	in.RegisterNamespaced(LibraryName, "shutdown", shutdownFn)

	// Pull loop.
	in.RegisterNamespaced(LibraryName, "accept", acceptFn)

	// Request accessors.
	in.RegisterNamespaced(LibraryName, "method", methodFn)
	in.RegisterNamespaced(LibraryName, "path", pathFn)
	in.RegisterNamespaced(LibraryName, "query", queryFn)
	in.RegisterNamespaced(LibraryName, "rawQuery", rawQueryFn)
	in.RegisterNamespaced(LibraryName, "header", headerFn)
	in.RegisterNamespaced(LibraryName, "host", hostFn)
	in.RegisterNamespaced(LibraryName, "body", bodyFn)
	in.RegisterNamespacedOwned(LibraryName, "formParts", formPartsFn)
	in.RegisterNamespacedOwned(LibraryName, "formFields", formFieldsFn)
	in.RegisterNamespaced(LibraryName, "remoteAddr", remoteAddrFn)
	in.RegisterNamespaced(LibraryName, "isOpen", isOpenFn)
	in.RegisterNamespaced(LibraryName, "timedOut", timedOutFn)

	// Request-scoped scratch (compute-once-per-request notes).
	in.RegisterNamespaced(LibraryName, "requestValue", requestValueFn)
	in.RegisterNamespaced(LibraryName, "setRequestValue", setRequestValueFn)

	// Response.
	in.RegisterNamespaced(LibraryName, "setHeader", setHeaderFn)
	in.RegisterNamespaced(LibraryName, "removeHeader", removeHeaderFn)
	in.RegisterNamespaced(LibraryName, "etag", etagFn)
	in.RegisterNamespaced(LibraryName, "respond", respondFn)
	in.RegisterNamespaced(LibraryName, "serveFile", serveFileFn)
	in.RegisterNamespaced(LibraryName, "serveDir", serveDirFn)

	// A response in parts, and a connection handed over.
	in.RegisterNamespaced(LibraryName, "respondStream", respondStreamFn)
	in.RegisterNamespaced(LibraryName, "write", writeFn)
	in.RegisterNamespaced(LibraryName, "flush", flushFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
	in.RegisterNamespaced(LibraryName, "setWriteDeadline", setWriteDeadlineFn)
	in.RegisterNamespaced(LibraryName, "setIdleTimeout", setIdleTimeoutFn)
	in.RegisterNamespaced(LibraryName, "streamEnded", streamEndedFn)
	in.RegisterNamespaced(LibraryName, "upgrade", upgradeFn)
}

// makeServer / makeRequest build the Jennifer struct values wrapping a registry
// id. Defined here so both build tags produce them identically.
func makeServer(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Server", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeRequest(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Request", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func makeStream(id int64) Value {
	return runtime.NamespacedStructVal(LibraryName, "Stream", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

// extractID pulls the integer id out of a namespaced-struct value, with a
// boundary error naming what the caller passed.
func extractID(fnName, wantStruct string, v Value) (int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != wantStruct {
		return 0, fmt.Errorf("%s: argument must be a httpd.%s, got %s", fnName, wantStruct, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: httpd.%s.id is not int (got %s)", fnName, wantStruct, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: httpd.%s has no id field", fnName, wantStruct)
}

// takeStringArg pulls a positional string argument or errors with the role.
func takeStringArg(fnName string, args []Value, idx int, role string) (string, error) {
	if args[idx].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Str(), nil
}

// takeIntArg pulls a positional int argument.
func takeIntArg(fnName string, args []Value, idx int, role string) (int64, error) {
	if args[idx].Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Int(), nil
}

// takeBytesArg pulls a positional bytes argument.
func takeBytesArg(fnName string, args []Value, idx int, role string) ([]byte, error) {
	if args[idx].Kind != runtime.KindBytes {
		return nil, fmt.Errorf("%s: %s must be bytes, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Bytes(), nil
}

// serverOpts is an httpd.Options as written: each field exactly as the caller
// set it (0 = "use the default"); resolveServerLimits / resolveRespondTimeout
// validate the ranges.
type serverOpts struct {
	maxBody, inFlight, respondMs, bodyMs, writeMs, maxHeader int64
	maxStreams, maxQueued, maxConns                          int64
	dirListing, followSymlinks, etag                         bool
	// certPem / keyPem make listen with options serve TLS (both or neither).
	certPem, keyPem []byte
	// minVersion / keyExchange as written ("auto" / "default" without
	// options); listen validates them.
	minVersion, keyExchange string
}

// defaultServerOpts is serverOpts without options: the declared defaults of
// minVersion / keyExchange (tlsconf.DefaultMinVersion / DefaultKeyExchange;
// tlsconf is not imported here, which the TinyGo build shares), every other
// field zero.
func defaultServerOpts() serverOpts {
	return serverOpts{minVersion: "auto", keyExchange: "default"}
}

// takeOptionsArg reads an httpd.Options struct value into serverOpts; a field
// the struct lacks keeps its default.
func takeOptionsArg(fnName string, v Value) (serverOpts, error) {
	o := defaultServerOpts()
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Options" {
		return o, fmt.Errorf("%s: options must be a httpd.Options, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		switch f.Name {
		case "dirListing", "followSymlinks", "etag":
			if f.Value.Kind != runtime.KindBool {
				return o, fmt.Errorf("%s: httpd.Options.%s must be bool, got %s", fnName, f.Name, f.Value.Kind)
			}
			switch f.Name {
			case "dirListing":
				o.dirListing = f.Value.Bool()
			case "followSymlinks":
				o.followSymlinks = f.Value.Bool()
			default:
				o.etag = f.Value.Bool()
			}
			continue
		case "certPem", "keyPem":
			if f.Value.Kind == runtime.KindNull {
				continue
			}
			if f.Value.Kind != runtime.KindBytes {
				return o, fmt.Errorf("%s: httpd.Options.%s must be bytes, got %s", fnName, f.Name, f.Value.Kind)
			}
			if f.Name == "certPem" {
				o.certPem = f.Value.Bytes()
			} else {
				o.keyPem = f.Value.Bytes()
			}
			continue
		case "minVersion", "keyExchange":
			if f.Value.Kind != runtime.KindString {
				return o, fmt.Errorf("%s: httpd.Options.%s must be string, got %s", fnName, f.Name, f.Value.Kind)
			}
			if f.Name == "minVersion" {
				o.minVersion = f.Value.Str()
			} else {
				o.keyExchange = f.Value.Str()
			}
			continue
		}
		var dst *int64
		switch f.Name {
		case "maxBodyBytes":
			dst = &o.maxBody
		case "maxInFlight":
			dst = &o.inFlight
		case "respondTimeoutMs":
			dst = &o.respondMs
		case "bodyTimeoutMs":
			dst = &o.bodyMs
		case "writeTimeoutMs":
			dst = &o.writeMs
		case "maxHeaderBytes":
			dst = &o.maxHeader
		case "maxStreams":
			dst = &o.maxStreams
		case "maxQueued":
			dst = &o.maxQueued
		case "maxConnections":
			dst = &o.maxConns
		default:
			continue
		}
		if f.Value.Kind != runtime.KindInt {
			return o, fmt.Errorf("%s: httpd.Options.%s must be int, got %s", fnName, f.Name, f.Value.Kind)
		}
		*dst = f.Value.Int()
	}
	return o, nil
}

// takeBodyArg accepts a response body as either a string or bytes.
func takeBodyArg(fnName string, v Value) ([]byte, error) {
	switch v.Kind {
	case runtime.KindString:
		return []byte(v.Str()), nil
	case runtime.KindBytes:
		// Copy at the boundary: the socket write happens later, on the
		// handler goroutine, after respond has returned - handing it the
		// caller's backing would let a post-respond `$buf[i] = ...`
		// mutation race the write.
		out := make([]byte, len(v.Bytes()))
		copy(out, v.Bytes())
		return out, nil
	default:
		return nil, fmt.Errorf("%s: body must be string or bytes, got %s", fnName, v.Kind)
	}
}
