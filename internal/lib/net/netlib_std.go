// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Standard-Go implementation of the `net` library. Used by
// the default `jennifer` binary (standard-Go build). Under TinyGo
// (`jennifer-tiny`), the netlib_tinygo.go file is selected instead
// and returns friendly runtime errors from every entry point.

package netlib

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	stdnet "net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"jennifer-lang.dev/jennifer/internal/dnsconf"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/tlsconf"
)

// clampMillis converts a non-negative millisecond count to a time.Duration,
// clamping a value so large it would overflow int64 nanoseconds to the maximum
// representable duration (~292 years) instead of wrapping to a negative one. A
// "never time out" value thus behaves as an effectively-unbounded deadline, not
// the instant-timeout or infinite-wait the wrap produced.
func clampMillis(ms int64) time.Duration {
	if !limits.DurationFitsUnits(ms, time.Millisecond) {
		return time.Duration(limits.MaxDurationUnits(time.Millisecond)) * time.Millisecond
	}
	return time.Duration(ms) * time.Millisecond
}

// -------- Registries --------

// connState holds one live TCP connection. The buffered reader
// backs partial-length reads and the sticky-EOF idiom the
// fs handles established.
type connState struct {
	// mu guards the mutable fields below (c / r swap on startTLS, sticky) so a
	// spawned reader task and a main-task startTLS don't race on them. It is
	// held only for the short field-access critical sections, never across a
	// blocking read/write, so a concurrent net.setReadDeadline can still interrupt
	// an in-flight read.
	mu     sync.Mutex
	c      stdnet.Conn
	r      *bufio.Reader
	sticky bool
	host   string // bare hostname dialled (for a later startTLS); empty for accepted conns
	unix   bool   // a unix: stream socket (descriptor passing, peerCred)
	peer   string // the socket path a unix: connect dialled, which net.address reports

	// readMu serializes the blocking reads on r (readBytes, readAll, readN)
	// and the startTLS handshake-and-swap.
	readMu sync.Mutex
	// deadline is the read deadline last armed via net.setReadDeadline (zero when
	// cleared), so a read that re-arms it (an idle timeout, a cancel) can
	// restore it instead of wiping it.
	deadline time.Time
	// writeDeadline is the write deadline last armed via net.setWriteDeadline,
	// which startTLS restores after its handshake deadline.
	writeDeadline time.Time
	// idle is the idle timeout set via net.setIdleTimeout (0 = none): every
	// read re-arms the read deadline to now+idle before each underlying read.
	idle time.Duration
	// pending holds the bytes pushBack put in front of the stream, which r
	// reads before the socket (readWithFds serves them first). Under readMu.
	pending *bytes.Reader
	// partial is what a readN or readAll had read when it timed out or was
	// cancelled. It comes before r; the next one goes on from it, so a frame
	// polled for with a short timeout is not copied each time. Any other read
	// calls unreadPartial first. Under readMu.
	partial []byte
	// onClose, when set, runs once the handle is closed or aborted (AdoptConn).
	onClose func()
}

// closed runs onClose. The caller has taken s out of the registry.
func (s *connState) closed() {
	if s.onClose != nil {
		s.onClose()
	}
}

// cancelWatch lets task.cancel interrupt a blocking read, as it does
// time.sleep: when the calling task is cancelled, the read deadline moves into
// the past, which wakes the read. Without it a read in a cancelled (or
// discarded) task runs on until its peer answers or its idle deadline passes,
// holding the connection - a peer trickling a byte per idle period holds it
// indefinitely. nil (no watch) outside a task.
type cancelWatch struct {
	mu      sync.Mutex // orders the cancel against a re-arm of the deadline and stop
	c       deadlineSetter
	fired   bool
	stopped bool
	remove  func()
}

func watchCancel(ctx runtime.BuiltinCtx, c deadlineSetter) *cancelWatch {
	if ctx.Cancel == nil {
		return nil
	}
	w := &cancelWatch{c: c}
	w.remove = ctx.Cancel.OnCancel(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.stopped {
			w.fired = true
			_ = c.SetReadDeadline(time.Unix(1, 0))
		}
	})
	return w
}

// watchRead is watchCancel for a read of n bytes from r: when they are buffered
// the read cannot block and needs no watch. A cancelled task gets
// ErrTaskCancelled instead, with nothing read.
func watchRead(ctx runtime.BuiltinCtx, c deadlineSetter, r *bufio.Reader, n int64) (*cancelWatch, error) {
	if ctx.Cancel == nil || int64(r.Buffered()) < n {
		return watchCancel(ctx, c), nil
	}
	if ctx.Cancel.Cancelled.Load() {
		return nil, runtime.ErrTaskCancelled()
	}
	return nil, nil
}

// arm sets the read deadline unless the task was cancelled, so a per-chunk
// idle re-arm cannot undo the cancel.
func (w *cancelWatch) arm(when time.Time) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.fired {
		_ = w.c.SetReadDeadline(when)
	}
}

// stop ends the watch (more calls are no-ops) and reports whether the cancel
// fired; once it returns the deadline is no longer touched.
func (w *cancelWatch) stop() bool {
	if w == nil {
		return false
	}
	w.remove()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	return w.fired
}

// idleArmer returns the function a read calls before each underlying read
// when an idle timeout applies: it arms the read deadline to now+idle, or to
// the setReadDeadline deadline `user` when that comes first, so both bounds
// hold and whichever passes first fires. nil when idle is 0. A cancel watch
// arms through w, so a re-arm cannot undo a cancel.
func idleArmer(c deadlineSetter, w *cancelWatch, idle time.Duration, user time.Time) func() {
	if idle <= 0 {
		return nil
	}
	return func() {
		when := time.Now().Add(idle)
		if !user.IsZero() && user.Before(when) {
			when = user
		}
		if w != nil {
			w.arm(when)
		} else {
			_ = c.SetReadDeadline(when)
		}
	}
}

type listenerState struct {
	l stdnet.Listener
}

type udpState struct {
	c    stdnet.PacketConn
	unix bool // a unixgram: socket: peers are unixgram: addresses
	// mu guards deadline, the read deadline last armed by net.setReadDeadline
	// (zero when cleared), which a recvFrom woken by task.cancel restores.
	mu       sync.Mutex
	deadline time.Time
}

// maxNetHandles bounds each net registry (conns / listeners / udps) so a script
// that leaks handles (dials / listens without a matching net.close) surfaces a
// catchable error at a friendly limit rather than growing until it hits the OS
// file-descriptor ceiling.
const maxNetHandles = 4096

var (
	connsMu    sync.Mutex
	conns      = map[int64]*connState{}
	nextConnID int64

	listenersMu    sync.Mutex
	listeners      = map[int64]*listenerState{}
	nextListenerID int64

	udpsMu    sync.Mutex
	udps      = map[int64]*udpState{}
	nextUDPID int64
)

// maxReadBytes caps a single caller-requested read so a huge `n` cannot force a
// multi-gigabyte up-front allocation (or a makeslice panic). Read in chunks for
// more.
const maxReadBytes = limits.MaxAllocBytes

// ResetForTest wipes all three registries between runs. Exported
// so the _test package can drive it.
func ResetForTest() {
	connsMu.Lock()
	for _, s := range conns {
		if s != nil && s.c != nil {
			_ = s.c.Close()
		}
	}
	conns = map[int64]*connState{}
	nextConnID = 0
	connsMu.Unlock()

	listenersMu.Lock()
	for _, s := range listeners {
		if s != nil && s.l != nil {
			_ = s.l.Close()
		}
	}
	listeners = map[int64]*listenerState{}
	nextListenerID = 0
	listenersMu.Unlock()

	udpsMu.Lock()
	for _, s := range udps {
		if s != nil && s.c != nil {
			_ = s.c.Close()
		}
	}
	udps = map[int64]*udpState{}
	nextUDPID = 0
	udpsMu.Unlock()

	resetFds()
}

func resolveConn(fnName string, id int64) (*connState, error) {
	connsMu.Lock()
	defer connsMu.Unlock()
	s, ok := conns[id]
	if !ok {
		return nil, notOpen(fmt.Sprintf("%s: net.Conn id %d is not open (already closed, or never opened)", fnName, id))
	}
	return s, nil
}

func resolveListener(fnName string, id int64) (*listenerState, error) {
	listenersMu.Lock()
	defer listenersMu.Unlock()
	s, ok := listeners[id]
	if !ok {
		return nil, notOpen(fmt.Sprintf("%s: net.Listener id %d is not open (already closed, or never opened)", fnName, id))
	}
	return s, nil
}

func resolveUDP(fnName string, id int64) (*udpState, error) {
	udpsMu.Lock()
	defer udpsMu.Unlock()
	s, ok := udps[id]
	if !ok {
		return nil, notOpen(fmt.Sprintf("%s: net.UDPSocket id %d is not open (already closed, or never opened)", fnName, id))
	}
	return s, nil
}

// -------- TCP --------

// maxDatagram is the largest UDP payload (65,535 minus the 8-byte UDP header;
// an IPv4 datagram tops out lower, an IPv6 jumbogram needs a special path).
const maxDatagram = 65535 - 8

// notOpen is the error for a handle that is closed (or was never opened):
// Error{kind: "closed"}, the kind a call blocked on a socket that gets closed
// raises too (failure), so a loop handles both the same way.
func notOpen(message string) error {
	return runtime.KindedError("closed", message)
}

// failure turns a socket error into the error a Jennifer program sees. A
// deadline or dial timeout (a net.Error whose Timeout() is true) becomes a
// catchable Error{kind: "timeout"} reading "<prefix>: <op> timed out", the same
// shape for every call, TCP and UDP alike, so a poll loop can tell "nothing
// arrived yet" from a closed or broken socket by kind rather than by message. A
// socket closed under a blocked call - `net.close` from another task, the way
// to stop a task parked in `accept` or a read - becomes Error{kind: "closed"}
// reading "<prefix>: <op> on a closed socket", the kind a call on an
// already-closed handle raises too (notOpen). Anything else is a transport
// failure: a net.NetError (kind "net") whose reason says what went wrong and
// whose message is the OS text, as it read when this was a runtime error.
func failure(ctx runtime.BuiltinCtx, prefix, op string, err error) error {
	var ne stdnet.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return runtime.RaiseError("timeout", fmt.Sprintf("%s: %s timed out", prefix, op), ctx.File, ctx.Line, ctx.Col)
	}
	if errors.Is(err, stdnet.ErrClosed) {
		return runtime.RaiseError("closed", fmt.Sprintf("%s: %s on a closed socket", prefix, op), ctx.File, ctx.Line, ctx.Col)
	}
	if isAddrError(err) {
		return fmt.Errorf("%s: %v", prefix, err)
	}
	reason := failureReason(op, err)
	msg := fmt.Sprintf("%s: %v", prefix, err)
	if reason == "dns" {
		msg = dnsconf.Setup().Explain(msg)
	}
	return newNetError(ctx, op, reason, msg)
}

// isAddrError reports a malformed address (no port, a bad port): the caller's
// input, not the network, so it stays a runtime error.
func isAddrError(err error) bool {
	var addrErr *stdnet.AddrError
	return errors.As(err, &addrErr)
}

// failureReason classifies a socket error for NetError.reason: a failed name
// lookup is "dns"; refused, reset (a broken pipe and an aborted connection
// too: the peer tore the connection down) and unreachable come from the OS
// error number (errnoReason, per platform); a certificate or TLS protocol
// error, or anything else that fails a handshake, is "tls"; the rest "other".
func failureReason(op string, err error) string {
	var dnsErr *stdnet.DNSError
	if errors.As(err, &dnsErr) {
		return "dns"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if r := errnoReason(errno); r != "" {
			return r
		}
	}
	if isTLSError(err) || op == "handshake" {
		return "tls"
	}
	return "other"
}

// isTLSError reports whether err comes from certificate verification or the
// TLS protocol (a bad record, an alert from the peer).
func isTLSError(err error) bool {
	var certErr *tls.CertificateVerificationError
	var authErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	var recordErr tls.RecordHeaderError
	var alertErr tls.AlertError
	var opErr *stdnet.OpError
	switch {
	case errors.As(err, &certErr), errors.As(err, &authErr), errors.As(err, &hostErr),
		errors.As(err, &invalidErr), errors.As(err, &recordErr), errors.As(err, &alertErr):
		return true
	case errors.As(err, &opErr) && opErr.Op == "remote error":
		return true
	}
	return false
}

// tlsDialOp names the step a failed tls.Dial stopped at: "connect" when the
// TCP dial (or its name lookup) failed, else "handshake".
func tlsDialOp(err error) string {
	var opErr *stdnet.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return "connect"
	}
	return "handshake"
}

// DefaultTimeoutMs is the deadline a zero (or absent) timeoutMs stands for: it
// bounds a connect together with its TLS handshake, a startTLS handshake and a
// lookup, never a later read or write.
const DefaultTimeoutMs = 30000

// noDeadlineMs is the timeoutMs that asks for no deadline: the largest int.
const noDeadlineMs = math.MaxInt64

// defaultTimeout is DefaultTimeoutMs as a Duration; a variable so tests can
// lower it instead of waiting 30 s.
var defaultTimeout = DefaultTimeoutMs * time.Millisecond

// resolveTimeout turns a caller's timeoutMs into the deadline to arm: 0 is the
// default, the largest int is none (returned as 0), a negative value throws.
func resolveTimeout(fnName string, ms int64) (time.Duration, error) {
	switch {
	case ms < 0:
		return 0, fmt.Errorf("%s: timeoutMs must be >= 0 (0 = the default %d, %d = none), got %d", fnName, DefaultTimeoutMs, int64(noDeadlineMs), ms)
	case ms == 0:
		return defaultTimeout, nil
	case ms == noDeadlineMs:
		return 0, nil
	}
	return clampMillis(ms), nil
}

// dialOptions is a net.ConnectOptions read into Go: the resolved deadline (0 =
// none), the tls flag and the TLSOptions fields.
type dialOptions struct {
	timeout time.Duration
	tls     bool
	tlsSettings
	serverName string   // the name to verify instead of the dialled host; "" for none
	dnsServers []string // host:port, from a LookupOptions
}

// verifiedName is the name the server's certificate must carry on a connection
// dialled to host.
func (o dialOptions) verifiedName(host string) string {
	if o.serverName != "" {
		return o.serverName
	}
	return host
}

// tlsSettings is a net.TLSOptions read into Go.
type tlsSettings struct {
	skipVerify bool
	caCert     []byte
	policy     tlsconf.Policy   // minVersion / keyExchange
	rsaKex     bool             // allowInsecureRsaKeyExchange
	clientCert *tls.Certificate // certPem / keyPem; nil for none
}

// maxDNSServers bounds LookupOptions.dnsServers: each is tried in turn, so a
// long list only multiplies the wait.
const maxDNSServers = 16

// connectOptions reads a net.ConnectOptions argument.
func connectOptions(fnName string, v Value) (dialOptions, error) {
	var o dialOptions
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "ConnectOptions" {
		return o, fmt.Errorf("%s: options must be a net.ConnectOptions, got %s", fnName, typeName(v))
	}
	ms := int64(0)
	for _, f := range v.Fields() {
		switch f.Name {
		case "timeoutMs":
			if f.Value.Kind != runtime.KindInt {
				return o, fmt.Errorf("%s: net.ConnectOptions.timeoutMs must be int, got %s", fnName, f.Value.Kind)
			}
			ms = f.Value.Int()
		case "tls":
			if f.Value.Kind != runtime.KindBool {
				return o, fmt.Errorf("%s: net.ConnectOptions.tls must be bool, got %s", fnName, f.Value.Kind)
			}
			o.tls = f.Value.Bool()
		case "serverName":
			if f.Value.Kind != runtime.KindString {
				return o, fmt.Errorf("%s: net.ConnectOptions.serverName must be string, got %s", fnName, f.Value.Kind)
			}
			if err := checkServerName(fnName, f.Value.Str()); err != nil {
				return o, err
			}
			o.serverName = f.Value.Str()
		case "tlsOptions":
			if f.Value.Kind == runtime.KindNull {
				continue
			}
			t, err := tlsOptions(fnName, []Value{f.Value}, 0)
			if err != nil {
				return o, err
			}
			o.tlsSettings = t
		}
	}
	timeout, err := resolveTimeout(fnName, ms)
	if err != nil {
		return o, err
	}
	o.timeout = timeout
	return o, nil
}

// checkServerName refuses a serverName no certificate can carry, above all an
// address with its port, which would only show up as a failed verification.
func checkServerName(fnName, name string) error {
	bare := strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
	if strings.ContainsAny(name, "/ \t\r\n\x00") || strings.Contains(bare, ":") && stdnet.ParseIP(bare) == nil {
		return fmt.Errorf("%s: net.ConnectOptions.serverName must be a host name or IP address without a port, got %q", fnName, name)
	}
	return nil
}

// lookupOptions reads a net.LookupOptions argument.
func lookupOptions(fnName string, v Value) (dialOptions, error) {
	var o dialOptions
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "LookupOptions" {
		return o, fmt.Errorf("%s: options must be a net.LookupOptions, got %s", fnName, typeName(v))
	}
	ms := int64(0)
	for _, f := range v.Fields() {
		switch f.Name {
		case "timeoutMs":
			if f.Value.Kind != runtime.KindInt {
				return o, fmt.Errorf("%s: net.LookupOptions.timeoutMs must be int, got %s", fnName, f.Value.Kind)
			}
			ms = f.Value.Int()
		case "dnsServers":
			servers, err := dnsServers(fnName, f.Value)
			if err != nil {
				return o, err
			}
			o.dnsServers = servers
		}
	}
	timeout, err := resolveTimeout(fnName, ms)
	if err != nil {
		return o, err
	}
	o.timeout = timeout
	return o, nil
}

// dnsServers reads LookupOptions.dnsServers: each "ip" or "ip:port" (port 53
// by default) as host:port; a host name is an error.
func dnsServers(fnName string, v Value) ([]string, error) {
	if v.Kind == runtime.KindNull {
		return nil, nil
	}
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("%s: net.LookupOptions.dnsServers must be list of string, got %s", fnName, v.Kind)
	}
	list := v.List()
	if len(list) > maxDNSServers {
		return nil, fmt.Errorf("%s: net.LookupOptions.dnsServers names %d servers, at most %d", fnName, len(list), maxDNSServers)
	}
	var servers []string
	for _, e := range list {
		if e.Kind != runtime.KindString {
			return nil, fmt.Errorf("%s: net.LookupOptions.dnsServers must be list of string, got an element of %s", fnName, e.Kind)
		}
		addr, err := dnsconf.ServerAddr(e.Str())
		if err != nil {
			return nil, fmt.Errorf("%s: %v", fnName, err)
		}
		servers = append(servers, addr)
	}
	return servers, nil
}

// typeName names a value's type for an error: net.X for a net struct.
func typeName(v Value) string {
	if v.Kind == runtime.KindStruct && v.StructName() != "" {
		if v.StructNS() != "" {
			return v.StructNS() + "." + v.StructName()
		}
		return v.StructName()
	}
	return v.Kind.String()
}

// connectFn implements `net.connect(address[, net.ConnectOptions]) ->
// net.Conn`: connect, with TLS when the options say so, within timeoutMs (the
// default deadline without options).
func connectFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.connect expects 1 or 2 arguments (address, net.ConnectOptions), got %d", len(args))
	}
	return connectAs(ctx, "net.connect", args)
}

// connectAs is connect named fnName: args holds the address and, optionally,
// a net.ConnectOptions.
func connectAs(ctx runtime.BuiltinCtx, fnName string, args []Value) (Value, error) {
	addr, err := takeStringArg(fnName, args, 0, "address")
	if err != nil {
		return runtime.Null(), err
	}
	o := dialOptions{timeout: defaultTimeout}
	if len(args) == 2 {
		if o, err = connectOptions(fnName, args[1]); err != nil {
			return runtime.Null(), err
		}
	}
	if o.serverName != "" && !o.tls {
		return runtime.Null(), fmt.Errorf("%s: net.ConnectOptions.serverName needs tls: true; for a later net.startTLS, pass it there", fnName)
	}
	return dial(ctx, fnName, addr, o)
}

// dial opens a connection: TCP, then a TLS handshake when o.tls, both within
// o.timeout (0 = no deadline). The deadline ends with the handshake; later
// reads and writes are bounded only by setReadDeadline / setWriteDeadline.
func dial(ctx runtime.BuiltinCtx, fnName, addr string, o dialOptions) (Value, error) {
	if network, path := splitUnix(addr); network != "" {
		return dialUnix(ctx, fnName, addr, network, path, o)
	}
	host, _, splitErr := stdnet.SplitHostPort(addr) // recorded so a later startTLS can reuse it
	// One deadline covers every address the hosts file lists for the name
	// and the TLS handshake, so a name with several addresses waits no
	// longer than o.timeout in all.
	dialer := &stdnet.Dialer{}
	var deadline time.Time
	if o.timeout > 0 {
		deadline = time.Now().Add(o.timeout)
	}
	targets := dialTargets(addr)
	var c stdnet.Conn
	var dialErr error // the first address's, when all fail
	if o.tls {
		if splitErr != nil {
			return runtime.Null(), fmt.Errorf("%s: address must be host:port: %v", fnName, splitErr)
		}
		cfg, err := clientTLSConfig(fnName, o.verifiedName(host), o.tlsSettings)
		if err != nil {
			return runtime.Null(), err
		}
		// DialWithDialer applies the dialer's deadline to the connect and the
		// handshake as a whole, and leaves no deadline on the connection. The
		// certificate is checked against the name, also when the hosts file
		// gave the address.
		for i, target := range targets {
			dialer.Deadline = addressDeadline(deadline, len(targets)-i)
			tc, err := tls.DialWithDialer(dialer, "tcp", target, cfg)
			if err == nil {
				c = tc
				break
			}
			dialErr = cmp.Or(dialErr, err)
		}
		if c == nil {
			return runtime.Null(), tlsDialFailure(ctx, fnName+": "+addr, dialErr)
		}
	} else {
		for i, target := range targets {
			dialer.Deadline = addressDeadline(deadline, len(targets)-i)
			tcp, err := dialer.Dial("tcp", target)
			if err == nil {
				c = tcp
				break
			}
			dialErr = cmp.Or(dialErr, err)
		}
		if c == nil {
			return runtime.Null(), failure(ctx, fnName+": "+addr, "connect", dialErr)
		}
	}
	connsMu.Lock()
	if len(conns) >= maxNetHandles {
		connsMu.Unlock()
		_ = c.Close()
		return runtime.Null(), limits.Capf("net: too many open connections (limit %d); each connect needs a matching net.close", maxNetHandles)
	}
	nextConnID++
	id := nextConnID
	conns[id] = &connState{c: c, r: bufio.NewReader(c), host: host}
	connsMu.Unlock()
	return makeConn(id), nil
}

// minAddressTime is the least time one of several addresses gets to connect, as
// in Go's own dialer. A var so tests can lower it.
var minAddressTime = 2 * time.Second

// addressDeadline is the deadline for the next of n addresses still to try: an
// equal share of the time left, so that one that never answers leaves the
// others theirs. A zero deadline (none) stays.
func addressDeadline(deadline time.Time, n int) time.Time {
	if deadline.IsZero() {
		return deadline
	}
	share := max(time.Until(deadline)/time.Duration(n), minAddressTime)
	if when := time.Now().Add(share); when.Before(deadline) {
		return when
	}
	return deadline
}

// registerConn adds a connection to the registry under the handle cap, and
// closes it when the cap is reached.
func registerConn(fnName string, c stdnet.Conn, peer string) (Value, error) {
	_, isUnix := c.(*stdnet.UnixConn)
	connsMu.Lock()
	if len(conns) >= maxNetHandles {
		connsMu.Unlock()
		_ = c.Close()
		return runtime.Null(), limits.Capf("%s: too many open connections (limit %d); each needs a matching net.close", fnName, maxNetHandles)
	}
	nextConnID++
	id := nextConnID
	conns[id] = &connState{c: c, r: bufio.NewReader(c), unix: isUnix, peer: peer}
	connsMu.Unlock()
	return makeConn(id), nil
}

// AdoptConn registers a connection another library has set up, such as one an
// HTTP server hands over: ahead is what its peer has already sent, which the
// first read returns, and onClose runs once the program has closed the handle,
// or at once when the handle cap refuses it. drop closes it again.
func AdoptConn(fnName string, c stdnet.Conn, ahead []byte, onClose func()) (conn Value, drop func(), err error) {
	conn, err = registerConn(fnName, c, "")
	if err != nil {
		onClose()
		return runtime.Null(), nil, err
	}
	id, err := extractID(fnName, "Conn", conn)
	if err != nil {
		return runtime.Null(), nil, err
	}
	connsMu.Lock()
	s := conns[id]
	connsMu.Unlock()
	s.onClose = onClose
	s.pushBack(s.r, ahead)
	return conn, func() { _ = closeConn(runtime.BuiltinCtx{}, id) }, nil
}

// registerListener adds a listener to the registry under the handle cap, and
// closes it when the cap is reached.
func registerListener(fnName string, l stdnet.Listener) (Value, error) {
	listenersMu.Lock()
	if len(listeners) >= maxNetHandles {
		listenersMu.Unlock()
		_ = l.Close()
		return runtime.Null(), limits.Capf("%s: too many open listeners (limit %d); each needs a matching net.close", fnName, maxNetHandles)
	}
	nextListenerID++
	id := nextListenerID
	listeners[id] = &listenerState{l: l}
	listenersMu.Unlock()
	return makeListener(id), nil
}

// -------- TLS --------

// testRootCAs, when non-nil, is added to the client config's trusted
// roots so tests can trust a self-signed local server. Nil in production.
var testRootCAs *x509.CertPool

// clientTLSConfig builds the client config for host (used for SNI and
// certificate-hostname checks). Verification is on unless the caller's
// net.TLSOptions set skipVerify; a non-empty caCert (PEM) is trusted in
// place of the system roots. minVersion / keyExchange set the floor and
// the offered key exchanges; the cipher suites stay Go's, with the RSA
// key exchange ones added for allowInsecureRsaKeyExchange.
func clientTLSConfig(fnName, host string, t tlsSettings) (*tls.Config, error) {
	cfg := &tls.Config{ServerName: host, InsecureSkipVerify: t.skipVerify}
	t.policy.Apply(cfg)
	if t.rsaKex {
		cfg.CipherSuites = tlsconf.ClientSuitesWithRSA()
	}
	tlsconf.Present(cfg, t.clientCert)
	switch {
	case len(t.caCert) > 0:
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(t.caCert) {
			return nil, fmt.Errorf("%s: caCert is not a valid PEM certificate", fnName)
		}
		cfg.RootCAs = pool
	case testRootCAs != nil:
		cfg.RootCAs = testRootCAs
	}
	return cfg, nil
}

// tlsOptions reads the optional net.TLSOptions argument at args[idx]:
// skipVerify (opt out of verification), caCert (a PEM certificate to
// trust), minVersion and keyExchange (validated here, before any dial), and
// allowInsecureRsaKeyExchange, refused where the other two leave only TLS 1.3;
// certPem and keyPem are the client's own certificate.
// Absent -> verify against the system roots, the declared defaults of
// minVersion and keyExchange; so is a field the struct lacks.
func tlsOptions(fnName string, args []Value, idx int) (tlsSettings, error) {
	var t tlsSettings
	minVersion, keyExchange := tlsconf.DefaultMinVersion, tlsconf.DefaultKeyExchange
	var certPem, keyPem []byte
	if len(args) <= idx {
		pol, err := tlsconf.Parse(minVersion, keyExchange)
		t.policy = pol
		return t, err
	}
	v := args[idx]
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "TLSOptions" {
		return t, fmt.Errorf("%s: options must be a net.TLSOptions, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		switch f.Name {
		case "skipVerify":
			if f.Value.Kind != runtime.KindBool {
				return t, fmt.Errorf("%s: net.TLSOptions.skipVerify must be bool, got %s", fnName, f.Value.Kind)
			}
			t.skipVerify = f.Value.Bool()
		case "caCert", "certPem", "keyPem":
			if f.Value.Kind != runtime.KindBytes {
				return t, fmt.Errorf("%s: net.TLSOptions.%s must be bytes, got %s", fnName, f.Name, f.Value.Kind)
			}
			switch f.Name {
			case "caCert":
				t.caCert = f.Value.Bytes()
			case "certPem":
				certPem = f.Value.Bytes()
			case "keyPem":
				keyPem = f.Value.Bytes()
			}
		case "allowInsecureRsaKeyExchange":
			if f.Value.Kind != runtime.KindBool {
				return t, fmt.Errorf("%s: net.TLSOptions.allowInsecureRsaKeyExchange must be bool, got %s", fnName, f.Value.Kind)
			}
			t.rsaKex = f.Value.Bool()
		case "minVersion", "keyExchange":
			if f.Value.Kind != runtime.KindString {
				return t, fmt.Errorf("%s: net.TLSOptions.%s must be string, got %s", fnName, f.Name, f.Value.Kind)
			}
			if f.Name == "minVersion" {
				minVersion = f.Value.Str()
			} else {
				keyExchange = f.Value.Str()
			}
		}
	}
	pol, err := tlsconf.Parse(minVersion, keyExchange)
	if err != nil {
		return t, fmt.Errorf("%s: net.TLSOptions.%v", fnName, err)
	}
	if t.rsaKex && pol.MinVersion > tls.VersionTLS12 {
		return t, fmt.Errorf("%s: net.TLSOptions.allowInsecureRsaKeyExchange needs TLS 1.2, which minVersion \"1.3\" and keyExchange \"hybrid\" rule out", fnName)
	}
	t.policy = pol
	if t.clientCert, err = tlsconf.ClientCertificate(certPem, keyPem); err != nil {
		return t, fmt.Errorf("%s: net.TLSOptions: %w", fnName, err)
	}
	return t, nil
}

// bufferedConn presents a bufio.Reader's already-buffered bytes (then the
// raw connection) as a net.Conn, so a TLS handshake begun mid-stream
// (startTLS) never drops plaintext the reader read ahead.
type bufferedConn struct {
	r *bufio.Reader
	stdnet.Conn
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// listenFailure is the error of a failed listen: a malformed address stays a
// runtime error, anything else (the address in use, not available here, a
// name that does not resolve) is a NetError with op "listen".
func listenFailure(ctx runtime.BuiltinCtx, msg string, err error) error {
	if isAddrError(err) {
		return errors.New(msg)
	}
	return newNetError(ctx, "listen", failureReason("listen", err), msg)
}

// tlsDialFailure is failure for tls.Dial, which dials and shakes hands in one
// call: a timeout or closed socket reads "connect" as before, and a NetError
// names the step that failed (tlsDialOp).
func tlsDialFailure(ctx runtime.BuiltinCtx, prefix string, err error) error {
	op := tlsDialOp(err)
	if op == "connect" {
		return failure(ctx, prefix, "connect", err)
	}
	var ne stdnet.Error
	if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, stdnet.ErrClosed) {
		return failure(ctx, prefix, "connect", err)
	}
	return newNetError(ctx, op, failureReason(op, err), fmt.Sprintf("%s: %v", prefix, err))
}

// readAllFn implements `net.readAll(conn[, net.ReadOptions]) -> bytes`: read
// from the connection until EOF and return the whole remaining stream as one
// bytes, grown once in a Go loop (32 KiB chunks) instead of the per-byte interpreted
// accumulation a `.j` read-to-EOF loop pays. This is the throughput fix for
// whole-body reads (an HTTP / S3 object download).
//
// The default 256 MiB cap (matching net.readBytes / readN / recvFrom) makes an
// attacker-shaped endless stream a catchable error, not an OOM of the
// recover-less interpreter; a net.ReadOptions sets another cap. The idle
// timeout of net.setIdleTimeout re-arms the read deadline before each chunk.
func readAllFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	switch len(args) {
	case 1, 2:
	case 3:
		return runtime.Null(), errors.New("net.readAll expects 1 or 2 arguments (net.Conn, net.ReadOptions), got 3; for an idle timeout, call net.setIdleTimeout(conn, ms) first")
	default:
		return runtime.Null(), fmt.Errorf("net.readAll expects 1 or 2 arguments (net.Conn, net.ReadOptions), got %d", len(args))
	}
	return readAllAs(ctx, "net.readAll", args)
}

// readAllAs is readAll named fn: args holds the connection and, optionally, a
// net.ReadOptions. maxBytes 0 is the default cap (256 MiB), a negative value
// throws, math.MAX_INT reads without a cap.
func readAllAs(ctx runtime.BuiltinCtx, fn string, args []Value) (Value, error) {
	id, err := extractID(fn, "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	capped := true
	maxBytes := int64(maxReadBytes)
	if len(args) == 1 {
		return readAllConn(ctx, fn, id, maxBytes, capped)
	}
	o := args[1]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "ReadOptions" {
		return runtime.Null(), fmt.Errorf("%s: options must be a net.ReadOptions, got %s", fn, typeName(o))
	}
	for _, f := range o.Fields() {
		if f.Name != "maxBytes" {
			continue
		}
		if f.Value.Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("%s: net.ReadOptions.maxBytes must be int, got %s", fn, f.Value.Kind)
		}
		switch m := f.Value.Int(); {
		case m < 0:
			return runtime.Null(), fmt.Errorf("%s: net.ReadOptions.maxBytes must be 0 (the default), positive, or math.MAX_INT (no cap), got %d", fn, m)
		case m == math.MaxInt64:
			capped = false
		case m > 0:
			maxBytes = m
		}
	}
	return readAllConn(ctx, fn, id, maxBytes, capped)
}

// readAllConn reads conn id to EOF under the cap (none when !capped).
func readAllConn(ctx runtime.BuiltinCtx, fnName string, id int64, maxBytes int64, capped bool) (Value, error) {
	s, err := resolveConn(fnName, id)
	if err != nil {
		return runtime.Null(), err
	}
	// The read lock first, then the reader: a read that timed out may have
	// replaced s.r to put back what it took (pushBack).
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.mu.Lock()
	r := s.r
	c := s.c
	sticky := s.sticky
	idle, userDeadline := s.idle, s.deadline
	s.mu.Unlock()
	if sticky {
		return runtime.BytesVal([]byte{}), nil
	}
	out := s.partial
	s.partial = nil
	if capped && int64(len(out)) > maxBytes {
		return runtime.Null(), readAllTooLong(fnName, maxBytes)
	}
	tmp := make([]byte, 32*1024)
	w := watchCancel(ctx, c)
	if idle > 0 || w != nil {
		// The idle re-arm below (or a cancel) overwrites the conn's read
		// deadline; restore the one armed via net.setReadDeadline (zero when
		// none) on every exit so a later plain read doesn't inherit a stale
		// deadline and spuriously time out. Deferred first, so it runs after the watch has stopped.
		defer s.restoreReadDeadline(c)
	}
	defer w.stop()
	arm := idleArmer(c, w, idle, userDeadline)
	for {
		if arm != nil {
			arm()
		}
		nread, rerr := r.Read(tmp)
		if rerr != nil && w.stop() {
			// Cancelled: what was read stays in front of the stream, as on a
			// timeout, for whoever reads the connection next.
			s.partial = append(out, tmp[:nread]...)
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
		if nread > 0 {
			if capped && int64(len(out))+int64(nread) > maxBytes {
				return runtime.Null(), readAllTooLong(fnName, maxBytes)
			}
			out = append(out, tmp[:nread]...)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				s.mu.Lock()
				s.sticky = true
				s.mu.Unlock()
				return runtime.BytesVal(out), nil
			}
			// A timeout leaves the stream where it was: what was read stays
			// in front of the next read.
			s.partial = out
			return runtime.Null(), failure(ctx, fnName, "read", rerr)
		}
	}
}

func readAllTooLong(fnName string, maxBytes int64) error {
	return runtime.KindedError("limit", fmt.Sprintf("%s: stream exceeds the %d-byte limit", fnName, maxBytes))
}

// readNFn implements `net.readN(conn, n) -> bytes`: read
// exactly n bytes for a length-prefixed frame (an MQTT remaining-length body,
// an IMAP `{N}` literal, a RESP bulk string) in one Go loop, not a per-byte
// interpreted accumulation. A peer that closes after fewer than n bytes is a
// catchable "closed mid-frame" error, never a truncated return. The idle
// timeout works as in readAll.
func readNFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) == 3 {
		return runtime.Null(), errors.New("net.readN expects 2 arguments (net.Conn, n), got 3; for an idle timeout, call net.setIdleTimeout(conn, ms) first")
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.readN expects 2 arguments (net.Conn, n), got %d", len(args))
	}
	id, err := extractID("net.readN", "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	n, err := takeIntArg("net.readN", args, 1, "n")
	if err != nil {
		return runtime.Null(), err
	}
	if n < 0 {
		return runtime.Null(), fmt.Errorf("net.readN: n must be >= 0, got %d", n)
	}
	// Same per-call ceiling readBytes / recvFrom use: a caller-supplied (often
	// wire-derived) length can't force an unbounded up-front allocation.
	if n > maxReadBytes {
		return runtime.Null(), limits.Capf("net.readN: %d exceeds the %d-byte per-call limit", n, maxReadBytes)
	}
	s, err := resolveConn("net.readN", id)
	if err != nil {
		return runtime.Null(), err
	}
	s.readMu.Lock() // before reading s.r, as in readAll
	defer s.readMu.Unlock()
	if int64(len(s.partial)) > n {
		s.unreadPartial()
	}
	s.mu.Lock()
	r := s.r
	c := s.c
	idle, userDeadline := s.idle, s.deadline
	s.mu.Unlock()
	missing := n - int64(len(s.partial))
	w, err := watchRead(ctx, c, r, missing)
	if err != nil {
		return runtime.Null(), err
	}
	if idle > 0 || w != nil {
		// Restore the net.setReadDeadline deadline (zero when none) on every exit,
		// as in readAll: the per-chunk idle re-arm (or a cancel) must not leak
		// into later reads on this conn.
		defer s.restoreReadDeadline(c)
	}
	arm := idleArmer(c, w, idle, userDeadline)
	// The buffer grows with the bytes that arrive, so a wire-derived n from a
	// peer that then stalls does not commit n bytes up front.
	buf, rerr := limits.ReadN(r, missing, arm)
	if len(s.partial) > 0 {
		buf = append(s.partial, buf...)
		s.partial = nil
	}
	if w.stop() {
		s.partial = buf // the frame (or its start) stays readable, as on a timeout
		return runtime.Null(), runtime.ErrTaskCancelled()
	}
	if rerr != nil {
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			s.mu.Lock()
			s.sticky = true
			s.mu.Unlock()
			return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("net.readN: connection closed after %d of %d bytes", len(buf), n))
		}
		// A timeout leaves the stream where it was: the part of the frame
		// that arrived stays in front of the next read.
		s.partial = buf
		return runtime.Null(), failure(ctx, "net.readN", "read", rerr)
	}
	return runtime.BytesVal(buf), nil
}

// startTLSFn implements `net.startTLS(conn, net.ConnectOptions?) ->
// net.Conn` (M32.26): upgrade an open plaintext connection to TLS in place
// (for STARTTLS) within the options' timeoutMs (30 s by default) and with
// their tlsOptions. The tls flag is ignored: the call is the request for TLS.
func startTLSFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "net.startTLS"
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (net.Conn, net.ConnectOptions), got %d", fn, len(args))
	}
	id, err := extractID(fn, "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	o := dialOptions{timeout: defaultTimeout}
	if len(args) == 2 {
		o, err = connectOptions(fn, args[1])
	} else {
		o.tlsSettings, err = tlsOptions(fn, nil, 0)
	}
	if err != nil {
		return runtime.Null(), err
	}
	return upgradeTLS(ctx, fn, id, o)
}

// upgradeTLS runs the client handshake on connection id within o.timeout (0 =
// no deadline) and swaps the registry entry to the TLS connection. The
// server certificate is verified against o.serverName, or the hostname the
// connection was opened with; the same handle is returned.
func upgradeTLS(ctx runtime.BuiltinCtx, fnName string, id int64, o dialOptions) (Value, error) {
	s, err := resolveConn(fnName, id)
	if err != nil {
		return runtime.Null(), err
	}
	host := o.verifiedName(s.host)
	if host == "" {
		return runtime.Null(), fmt.Errorf("%s: this connection was not dialled to a host name (a unix: socket, a child process or an accepted one); name the server to verify in net.ConnectOptions.serverName", fnName)
	}
	cfg, err := clientTLSConfig(fnName, host, o.tlsSettings)
	if err != nil {
		return runtime.Null(), err
	}
	// Hold readMu across the whole handshake-and-swap so no blocking read is in
	// flight while the transport is upgraded: a reader parked in net.readBytes
	// keeps its snapshot of the pre-upgrade *bufio.Reader and would consume raw
	// TLS record bytes as if they were plaintext after the swap. Snapshot the
	// mutable fields under s.mu rather than reading them unlocked - a concurrent
	// net.setReadDeadline writes s.deadline under mu, so an unlocked read races it.
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.unreadPartial()
	s.mu.Lock()
	r := s.r
	c := s.c
	readDeadline, writeDeadline := s.deadline, s.writeDeadline
	s.mu.Unlock()

	// Hand the handshake the buffered reader + raw conn so no read-ahead
	// plaintext is lost, then swap the registry entry to the TLS conn. The
	// timeout arms a combined handshake deadline on the underlying conn (a
	// stalled peer otherwise hangs the upgrade, which reads and writes), then
	// restores the deadlines the caller armed with setRead/WriteDeadline.
	tlsConn := tls.Client(&bufferedConn{r: r, Conn: c}, cfg)
	if o.timeout > 0 {
		_ = c.SetDeadline(time.Now().Add(o.timeout))
	}
	hErr := tlsConn.Handshake()
	if o.timeout > 0 {
		_ = c.SetReadDeadline(readDeadline)
		_ = c.SetWriteDeadline(writeDeadline)
	}
	if hErr != nil {
		return runtime.Null(), failure(ctx, fnName, "handshake", hErr)
	}
	s.mu.Lock()
	s.c = tlsConn
	s.r = bufio.NewReader(tlsConn)
	s.pending = nil // what is left of it is ciphertext the TLS layer reads
	s.sticky = false
	s.mu.Unlock()
	return makeConn(id), nil
}

func listenFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.listen expects 1 argument (address), got %d", len(args))
	}
	addr, err := takeStringArg("net.listen", args, 0, "address")
	if err != nil {
		return runtime.Null(), err
	}
	if network, path := splitUnix(addr); network != "" {
		return listenUnix(ctx, addr, network, path)
	}
	l, lErr := stdnet.Listen("tcp", addr)
	if lErr != nil {
		return runtime.Null(), listenFailure(ctx, fmt.Sprintf("net.listen: %s: %v", addr, lErr), lErr)
	}
	listenersMu.Lock()
	if len(listeners) >= maxNetHandles {
		listenersMu.Unlock()
		_ = l.Close()
		return runtime.Null(), limits.Capf("net.listen: too many open listeners (limit %d); each needs a matching net.close", maxNetHandles)
	}
	nextListenerID++
	id := nextListenerID
	listeners[id] = &listenerState{l: l}
	listenersMu.Unlock()
	return makeListener(id), nil
}

func acceptFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.accept expects 1 argument (net.Listener), got %d", len(args))
	}
	id, err := extractID("net.accept", "Listener", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveListener("net.accept", id)
	if err != nil {
		return runtime.Null(), err
	}
	c, aErr := s.l.Accept()
	if aErr != nil {
		return runtime.Null(), failure(ctx, "net.accept", "accept", aErr)
	}
	connsMu.Lock()
	if len(conns) >= maxNetHandles {
		connsMu.Unlock()
		_ = c.Close()
		return runtime.Null(), limits.Capf("net.accept: too many open connections (limit %d); each accepted conn needs a matching net.close", maxNetHandles)
	}
	nextConnID++
	newID := nextConnID
	_, isUnix := c.(*stdnet.UnixConn)
	conns[newID] = &connState{c: c, r: bufio.NewReader(c), unix: isUnix}
	connsMu.Unlock()
	return makeConn(newID), nil
}

// readBytesFn reads *up to* n bytes from a TCP connection. Unlike
// fs.readBytes (which uses io.ReadFull because files have
// known sizes), TCP is a stream where "up to N" is the natural
// unit: block for at least one byte to arrive, then return
// whatever the buffered reader has, capped at n. Callers who need
// exactly N bytes call it in a loop until they've assembled the
// payload.
func readBytesFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.readBytes expects 2 arguments (net.Conn, n), got %d", len(args))
	}
	id, err := extractID("net.readBytes", "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	n, err := takeIntArg("net.readBytes", args, 1, "n")
	if err != nil {
		return runtime.Null(), err
	}
	if n > maxReadBytes {
		return runtime.Null(), limits.Capf("net.readBytes: %d exceeds the %d-byte per-call limit", n, maxReadBytes)
	}
	s, err := resolveConn("net.readBytes", id)
	if err != nil {
		return runtime.Null(), err
	}
	// Snapshot the reader pointer under the lock (a concurrent startTLS may
	// swap it); do the blocking read outside the lock so net.setReadDeadline can
	// still interrupt it.
	s.readMu.Lock() // before reading s.r, as in readAll
	s.unreadPartial()
	s.mu.Lock()
	r := s.r
	c := s.c
	idle, userDeadline := s.idle, s.deadline
	s.mu.Unlock()
	// One read returns what is buffered, or what one underlying read brings,
	// so a buffer of n bytes is mostly unused: read into what is buffered, or
	// else a pooled chunk, and copy out the bytes that arrived.
	var buf []byte
	pooled := false
	if b := r.Buffered(); b > 0 {
		buf = make([]byte, min(int(n), b))
	} else if n > readChunk {
		cp := readChunkPool.Get().(*[]byte)
		defer readChunkPool.Put(cp)
		buf, pooled = *cp, true
	} else {
		buf = make([]byte, n)
	}
	w, err := watchRead(ctx, c, r, 1)
	if err != nil {
		s.readMu.Unlock()
		return runtime.Null(), err
	}
	// An idle timeout arms the deadline for this read (one underlying read at
	// most) and the setReadDeadline one is restored after it, before readMu
	// is released: a restore after the unlock would overwrite the deadline
	// the next reader armed.
	armed := false
	if arm := idleArmer(c, w, idle, userDeadline); arm != nil && r.Buffered() == 0 {
		arm()
		armed = true
	}
	read, rerr := r.Read(buf)
	if w.stop() {
		s.pushBack(r, buf[:read]) // the connection may still be read by another task
		s.restoreReadDeadline(c)
		s.readMu.Unlock()
		return runtime.Null(), runtime.ErrTaskCancelled()
	}
	if armed {
		s.restoreReadDeadline(c)
	}
	s.readMu.Unlock()
	if rerr != nil {
		if errors.Is(rerr, io.EOF) {
			s.mu.Lock()
			s.sticky = true
			s.mu.Unlock()
			return runtime.BytesVal(ownBytes(buf, read, pooled)), nil
		}
		// A deadline set by net.setReadDeadline surfaces as a catchable
		// Error{kind: "timeout"}, so a poll-with-timeout loop can tell "no data
		// yet, send a keepalive" apart from a real connection failure. The
		// deadline is not cleared; the caller re-arms it (or clears it with ms
		// 0) before the next read.
		return runtime.Null(), failure(ctx, "net.readBytes", "read", rerr)
	}
	return runtime.BytesVal(ownBytes(buf, read, pooled)), nil
}

// readChunk is the most one net.readBytes reads when nothing is buffered
// and the caller asks for more; readChunkPool holds those buffers.
const readChunk = 64 << 10

var readChunkPool = sync.Pool{New: func() any {
	b := make([]byte, readChunk)
	return &b
}}

// ownBytes returns buf[:read], copied out when buf is a pooled chunk.
func ownBytes(buf []byte, read int, pooled bool) []byte {
	if pooled {
		return append([]byte(nil), buf[:read]...)
	}
	return buf[:read]
}

// deadlineKind selects which direction a deadline governs. There is no combined
// form: a read deadline and a write deadline are separate things (stance 1), so a
// caller that wants both arms both. This is deliberate - a single combined
// deadline left expired by the poll idiom would silently break the next write.
type deadlineKind int

const (
	dlRead  deadlineKind = iota // read only (net.setReadDeadline)
	dlWrite                     // write only (net.setWriteDeadline)
)

// deadlineSetter is the deadline surface shared by a stream net.Conn and a
// datagram net.PacketConn, so one helper arms either handle.
type deadlineSetter interface {
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

func armDeadline(d deadlineSetter, when time.Time, kind deadlineKind) error {
	if kind == dlRead {
		return d.SetReadDeadline(when)
	}
	return d.SetWriteDeadline(when)
}

// applyDeadline is the shared body of net.setReadDeadline / setWriteDeadline. A
// positive `ms` sets an absolute deadline that many milliseconds from now; once
// it passes, a pending or subsequent operation in the governed direction fails
// with a distinguishable timeout error until the deadline is reset. `ms == 0`
// clears it. `kind` selects the direction: the read-only form is what lets a
// single-threaded client poll for a packet with a timeout WITHOUT arming a write
// deadline - so a keepalive / reply after a read timeout still succeeds.
func applyDeadline(fnName string, args []Value, kind deadlineKind) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (net.Conn or net.UDPSocket, ms), got %d", fnName, len(args))
	}
	ms, err := takeIntArg(fnName, args, 1, "ms")
	if err != nil {
		return runtime.Null(), err
	}
	var when time.Time // the zero Time clears any existing deadline
	if ms > 0 {
		when = time.Now().Add(clampMillis(ms))
	}
	// Dispatch on the handle kind: a stream net.Conn or a datagram
	// net.UDPSocket (its PacketConn honours the same deadline methods).
	v := args[0]
	if v.Kind == runtime.KindStruct && v.StructNS() == LibraryName && v.StructName() == "UDPSocket" {
		id, err := extractID(fnName, "UDPSocket", v)
		if err != nil {
			return runtime.Null(), err
		}
		s, err := resolveUDP(fnName, id)
		if err != nil {
			return runtime.Null(), err
		}
		// Armed under mu, as a cancelled recvFrom re-arms it.
		s.mu.Lock()
		if kind == dlRead {
			s.deadline = when
		}
		derr := armDeadline(s.c, when, kind)
		s.mu.Unlock()
		if derr != nil {
			return runtime.Null(), fmt.Errorf("%s: %v", fnName, derr)
		}
		return runtime.Null(), nil
	}
	id, err := extractID(fnName, "Conn", v)
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveConn(fnName, id)
	if err != nil {
		return runtime.Null(), err
	}
	s.mu.Lock()
	c := s.c
	// s.deadline is the read-deadline baseline readBytes / readAll / readN
	// save and restore (they only ever touch the read side), so a write-only call
	// must not update it - else a later read would inherit the write deadline.
	if kind == dlRead {
		s.deadline = when
	} else {
		s.writeDeadline = when
	}
	// Armed under mu, as restoreReadDeadline re-arms it, so the last one set
	// is the one on the connection.
	derr := armDeadline(c, when, kind)
	s.mu.Unlock()
	if derr != nil {
		return runtime.Null(), fmt.Errorf("%s: %v", fnName, derr)
	}
	return runtime.Null(), nil
}

// restoreReadDeadline re-arms the read deadline net.setReadDeadline set (zero
// when none) after a read armed its own. It reads the deadline now, under mu,
// not when the read began: a task may have set a new one meanwhile.
func (s *connState) restoreReadDeadline(c stdnet.Conn) {
	s.mu.Lock()
	_ = c.SetReadDeadline(s.deadline)
	s.mu.Unlock()
}

// unreadPartial puts what a timed-out readN or readAll had read back into the
// stream, for a read that does not go on from it. The caller holds readMu, and
// takes s.r after this.
func (s *connState) unreadPartial() {
	taken := s.partial
	s.partial = nil
	s.pushBack(s.r, taken)
}

// pushBack puts the bytes a read took back in front of the stream, so the next
// read sees them again. The caller holds readMu and r is s.r; the
// replacement reader holds those bytes, then what r had buffered, then what is
// left of an earlier pushBack, then the connection.
func (s *connState) pushBack(r *bufio.Reader, taken []byte) {
	if len(taken) == 0 {
		return
	}
	buffered, _ := r.Peek(r.Buffered())
	data := append(append([]byte(nil), taken...), buffered...)
	if s.pending != nil && s.pending.Len() > 0 {
		// What an earlier pushBack left that r has not come to yet.
		rest, _ := io.ReadAll(s.pending)
		data = append(data, rest...)
	}
	s.pending = bytes.NewReader(data)
	s.mu.Lock()
	s.r = bufio.NewReader(io.MultiReader(s.pending, s.c))
	s.mu.Unlock()
}

// setReadDeadlineFn arms or clears a read-only deadline: the poll-with-timeout
// primitive. On a timeout the write side is untouched, so a reply / keepalive
// still goes out.
func setReadDeadlineFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	return applyDeadline("net.setReadDeadline", args, dlRead)
}

// setWriteDeadlineFn arms or clears a write-only deadline, bounding a slow / stalled
// send without affecting reads.
func setWriteDeadlineFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	return applyDeadline("net.setWriteDeadline", args, dlWrite)
}

// setIdleTimeoutFn implements `net.setIdleTimeout(conn, ms)`: while set,
// every read on the connection (readBytes, readAll, readN) re-arms the read
// deadline to `ms` from now before each underlying read, so a stall of `ms`
// throws kind "timeout" and a slow but steady transfer is never cut. A
// setReadDeadline deadline still applies: whichever passes first fires. 0 or
// the largest int clears it; a negative value throws.
func setIdleTimeoutFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.setIdleTimeout expects 2 arguments (net.Conn, ms), got %d", len(args))
	}
	id, err := extractID("net.setIdleTimeout", "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("net.setIdleTimeout: ms must be int, got %s", args[1].Kind)
	}
	ms := args[1].Int()
	if ms < 0 {
		return runtime.Null(), fmt.Errorf("net.setIdleTimeout: ms must be >= 0 (0 or %d = none), got %d", int64(noDeadlineMs), ms)
	}
	var idle time.Duration
	if ms != noDeadlineMs {
		idle = clampMillis(ms)
	}
	s, err := resolveConn("net.setIdleTimeout", id)
	if err != nil {
		return runtime.Null(), err
	}
	s.mu.Lock()
	s.idle = idle
	s.mu.Unlock()
	return runtime.Null(), nil
}

func writeBytesFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.writeBytes expects 2 arguments (net.Conn, bytes), got %d", len(args))
	}
	id, err := extractID("net.writeBytes", "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	data, err := takeBytesArg("net.writeBytes", args, 1, "data")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveConn("net.writeBytes", id)
	if err != nil {
		return runtime.Null(), err
	}
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	if _, werr := c.Write(data); werr != nil {
		return runtime.Null(), failure(ctx, "net.writeBytes", "write", werr)
	}
	return runtime.Null(), nil
}

// addressFn is polymorphic on the handle kind. For a net.Conn it
// returns the peer's remote address (who you're talking to). For a
// net.Listener or net.UDPSocket it returns the local bound
// address; that's the one servers need after binding to `:0` to
// discover which ephemeral port the kernel picked.
func addressFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.address expects 1 argument (net.Conn, net.Listener, or net.UDPSocket), got %d", len(args))
	}
	v := args[0]
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName {
		return runtime.Null(), fmt.Errorf("net.address: argument must be a net.Conn, net.Listener, or net.UDPSocket; got %s", v.Kind)
	}
	switch v.StructName() {
	case "Conn":
		id, err := extractID("net.address", "Conn", v)
		if err != nil {
			return runtime.Null(), err
		}
		s, err := resolveConn("net.address", id)
		if err != nil {
			return runtime.Null(), err
		}
		s.mu.Lock()
		c := s.c
		s.mu.Unlock()
		if s.peer != "" {
			return runtime.StringVal(s.peer), nil
		}
		return runtime.StringVal(addrString(c.RemoteAddr())), nil
	case "Listener":
		id, err := extractID("net.address", "Listener", v)
		if err != nil {
			return runtime.Null(), err
		}
		s, err := resolveListener("net.address", id)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.StringVal(addrString(s.l.Addr())), nil
	case "UDPSocket":
		id, err := extractID("net.address", "UDPSocket", v)
		if err != nil {
			return runtime.Null(), err
		}
		s, err := resolveUDP("net.address", id)
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.StringVal(addrString(s.c.LocalAddr())), nil
	default:
		return runtime.Null(), fmt.Errorf("net.address: argument must be a net.Conn, net.Listener, or net.UDPSocket; got net.%s", v.StructName())
	}
}

func closeConn(ctx runtime.BuiltinCtx, id int64) error {
	connsMu.Lock()
	s, ok := conns[id]
	if !ok {
		connsMu.Unlock()
		return nil // a second close does nothing (M29.46)
	}
	delete(conns, id)
	connsMu.Unlock()
	defer s.closed()
	s.mu.Lock() // a startTLS in another task may be swapping s.c
	c := s.c
	s.mu.Unlock()
	if c == nil {
		return nil
	}
	if err := c.Close(); err != nil && !onlyCloseNotify(c, err) {
		return failure(ctx, "net.close", "close", err)
	}
	return nil
}

// onlyCloseNotify reports whether closing c failed only in the close_notify a
// TLS connection sends first, because the peer had already reset it or does not
// read. The socket is closed all the same, and the peer must not be able to
// turn a finished exchange into an error.
func onlyCloseNotify(c stdnet.Conn, err error) bool {
	if _, ok := c.(*tls.Conn); !ok {
		return false
	}
	var op *stdnet.OpError
	return !errors.As(err, &op) || op.Op != "close"
}

// abortFn implements `net.abort(conn)`: close a TCP connection with a reset
// instead of the orderly FIN of net.close. SO_LINGER set to 0 makes the
// kernel discard unsent data and answer with RST, so the peer's next read or
// write fails with a NetError of reason "reset" - how a test or a fake server
// produces the failure a crashed or overloaded peer causes. A TLS connection
// is aborted at its TCP layer, without a close_notify. The handle is retired
// as by net.close.
func abortFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.abort expects 1 argument (net.Conn), got %d", len(args))
	}
	id, err := extractID("net.abort", "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	connsMu.Lock()
	s, ok := conns[id]
	if !ok {
		connsMu.Unlock()
		return runtime.Null(), nil // already closed or aborted: nothing to do (M29.46)
	}
	if s.unix {
		connsMu.Unlock()
		return runtime.Null(), errors.New("net.abort: a unix: connection has no reset; close it with net.close")
	}
	delete(conns, id)
	connsMu.Unlock()
	defer s.closed()
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	raw := tcpOf(c)
	if raw == nil {
		_ = c.Close()
		return runtime.Null(), fmt.Errorf("net.abort: not a TCP connection")
	}
	if err := raw.SetLinger(0); err != nil {
		_ = raw.Close()
		return runtime.Null(), fmt.Errorf("net.abort: %v", err)
	}
	if err := raw.Close(); err != nil {
		return runtime.Null(), fmt.Errorf("net.abort: %v", err)
	}
	return runtime.Null(), nil
}

// closeWriteFn implements `net.closeWrite(conn)`: end the sending direction and
// keep reading. A TCP connection sends its FIN, a unix: one shuts its writing
// side down, a TLS one sends close_notify; the peer reads the end of the stream
// either way. A repeated call does nothing, nor does one on a connection the
// peer has already torn down: there is no direction left to end, and the next
// read reports what happened.
func closeWriteFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "net.closeWrite"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (net.Conn), got %d", fn, len(args))
	}
	id, err := extractID(fn, "Conn", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveConn(fn, id)
	if err != nil {
		return runtime.Null(), err
	}
	s.mu.Lock()
	c := s.c
	s.mu.Unlock()
	h, ok := c.(interface{ CloseWrite() error })
	if !ok {
		return runtime.Null(), fmt.Errorf("%s: this connection has no separate sending direction", fn)
	}
	if err := h.CloseWrite(); err != nil && !peerGone(err) {
		return runtime.Null(), failure(ctx, fn, "write", err)
	}
	return runtime.Null(), nil
}

// peerGone reports whether err says that the peer has torn the connection down.
func peerGone(err error) bool {
	return errors.Is(err, syscall.ENOTCONN) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

// tcpOf finds the TCP connection under c: c itself, or the one a TLS
// connection (connectTLS, or startTLS over a bufferedConn) runs on.
func tcpOf(c stdnet.Conn) *stdnet.TCPConn {
	for c != nil {
		switch v := c.(type) {
		case *stdnet.TCPConn:
			return v
		case *tls.Conn:
			c = v.NetConn()
		case *bufferedConn:
			c = v.Conn
		default:
			return nil
		}
	}
	return nil
}

func closeListener(id int64) error {
	listenersMu.Lock()
	s, ok := listeners[id]
	if !ok {
		listenersMu.Unlock()
		return nil // a second close does nothing (M29.46)
	}
	delete(listeners, id)
	listenersMu.Unlock()
	if s.l != nil {
		if err := s.l.Close(); err != nil {
			return fmt.Errorf("net.close: %v", err)
		}
	}
	return nil
}

// -------- UDP --------

func listenUDPFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("net.listenUDP expects 1 argument (address), got %d", len(args))
	}
	addr, err := takeStringArg("net.listenUDP", args, 0, "address")
	if err != nil {
		return runtime.Null(), err
	}
	if network, path := splitUnix(addr); network != "" {
		return listenUnixgram(ctx, addr, network, path)
	}
	c, lErr := stdnet.ListenPacket("udp", addr)
	if lErr != nil {
		return runtime.Null(), listenFailure(ctx, fmt.Sprintf("net.listenUDP: %s: %v", addr, lErr), lErr)
	}
	udpsMu.Lock()
	if len(udps) >= maxNetHandles {
		udpsMu.Unlock()
		_ = c.Close()
		return runtime.Null(), limits.Capf("net.listenUDP: too many open UDP sockets (limit %d); each needs a matching net.close", maxNetHandles)
	}
	nextUDPID++
	id := nextUDPID
	udps[id] = &udpState{c: c}
	udpsMu.Unlock()
	return makeUDPSocket(id), nil
}

// resolvePeer is the address net.sendTo sends to from c. Of several addresses
// the hosts file lists, it is the first of the socket's address family; a
// socket on a wildcard address sends to both.
func resolvePeer(c stdnet.PacketConn, peer string) (*stdnet.UDPAddr, error) {
	targets := dialTargets(peer)
	target := targets[0]
	if local, ok := c.LocalAddr().(*stdnet.UDPAddr); ok && len(targets) > 1 && !local.IP.IsUnspecified() {
		v4 := local.IP.To4() != nil
		if i := slices.IndexFunc(targets, func(t string) bool {
			a, err := netip.ParseAddrPort(t)
			return err == nil && a.Addr().Is4() == v4
		}); i >= 0 {
			target = targets[i]
		}
	}
	return stdnet.ResolveUDPAddr("udp", target)
}

func sendToFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("net.sendTo expects 3 arguments (net.UDPSocket, peer, bytes), got %d", len(args))
	}
	id, err := extractID("net.sendTo", "UDPSocket", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	peer, err := takeStringArg("net.sendTo", args, 1, "peer")
	if err != nil {
		return runtime.Null(), err
	}
	data, err := takeBytesArg("net.sendTo", args, 2, "data")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveUDP("net.sendTo", id)
	if err != nil {
		return runtime.Null(), err
	}
	if network, path := splitUnix(peer); s.unix || network != "" {
		return sendToUnix(ctx, s, peer, network, path, data)
	}
	peerAddr, resolveErr := resolvePeer(s.c, peer)
	if resolveErr != nil {
		msg := fmt.Sprintf("net.sendTo: %s: %v", peer, resolveErr)
		var dnsErr *stdnet.DNSError
		if !errors.As(resolveErr, &dnsErr) {
			return runtime.Null(), errors.New(msg)
		}
		return runtime.Null(), newNetError(ctx, "lookup", "dns", dnsconf.Setup().Explain(msg))
	}
	if _, werr := s.c.WriteTo(data, peerAddr); werr != nil {
		return runtime.Null(), failure(ctx, "net.sendTo", "write", werr)
	}
	return runtime.Null(), nil
}

func recvFromFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.recvFrom expects 2 arguments (net.UDPSocket, n), got %d", len(args))
	}
	id, err := extractID("net.recvFrom", "UDPSocket", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	n, err := takeIntArg("net.recvFrom", args, 1, "n")
	if err != nil {
		return runtime.Null(), err
	}
	if n > maxReadBytes {
		return runtime.Null(), limits.Capf("net.recvFrom: %d exceeds the %d-byte per-call limit", n, maxReadBytes)
	}
	s, err := resolveUDP("net.recvFrom", id)
	if err != nil {
		return runtime.Null(), err
	}
	// Read into a buffer of the largest possible datagram, whatever n is: a
	// datagram longer than the buffer is cut short by the kernel and the rest
	// discarded without a word, so a buffer of only n bytes could not tell a
	// truncated datagram from a short one. The result carries the first n bytes
	// and `truncated` reports whether any were dropped. The buffer is pooled and
	// the result copied out of it, so a call costs the datagram, not 64 KiB.
	bp := datagramPool.Get().(*[]byte)
	defer datagramPool.Put(bp)
	buf := *bp
	// task.cancel wakes the read, as it does a TCP read; the deadline it moved
	// is then restored.
	w := watchCancel(ctx, s.c)
	if s.unix {
		// A unix datagram may be longer than a UDP one, and the kernel's
		// MSG_TRUNC reports a cut, so a buffer of n bytes serves; one above
		// maxDatagram is allocated per call.
		if n > maxDatagram {
			buf = make([]byte, n)
		}
		return recvFromUnix(ctx, s, w, buf, n)
	}
	read, peer, rerr := s.c.ReadFrom(buf)
	if w.stop() {
		s.mu.Lock()
		_ = s.c.SetReadDeadline(s.deadline)
		s.mu.Unlock()
		if rerr != nil { // a datagram that arrived is handed on, not dropped
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
	}
	if rerr != nil {
		return runtime.Null(), failure(ctx, "net.recvFrom", "read", rerr)
	}
	truncated := int64(read) > n
	if truncated {
		read = int(n)
	}
	return makeDatagram(bytes.Clone(buf[:read]), peer.String(), truncated), nil
}

// datagramPool holds maxDatagram-byte receive buffers for recvFrom.
var datagramPool = sync.Pool{New: func() any {
	b := make([]byte, maxDatagram)
	return &b
}}

// setBroadcastFn toggles the SO_BROADCAST socket option on a UDP socket, so a
// sendTo may target a subnet or the limited broadcast address (255.255.255.255).
// The kernel refuses a broadcast send on a socket without it; receiving a
// broadcast needs no option. The actual setsockopt lives in a platform helper
// (setSocketBroadcast) so the best-effort Windows build still compiles.
func setBroadcastFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.setBroadcast expects 2 arguments (net.UDPSocket, enabled), got %d", len(args))
	}
	id, err := extractID("net.setBroadcast", "UDPSocket", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindBool {
		return runtime.Null(), fmt.Errorf("net.setBroadcast: second argument (enabled) must be bool, got %s", args[1].Kind)
	}
	s, err := resolveUDP("net.setBroadcast", id)
	if err != nil {
		return runtime.Null(), err
	}
	if s.unix {
		return runtime.Null(), errors.New("net.setBroadcast: a unixgram: socket has no broadcast")
	}
	sc, ok := s.c.(interface {
		SyscallConn() (syscall.RawConn, error)
	})
	if !ok {
		return runtime.Null(), fmt.Errorf("net.setBroadcast: this UDP socket does not support broadcast control")
	}
	rc, cerr := sc.SyscallConn()
	if cerr != nil {
		return runtime.Null(), fmt.Errorf("net.setBroadcast: %v", cerr)
	}
	val := 0
	if args[1].Bool() {
		val = 1
	}
	var opErr error
	if ctlErr := rc.Control(func(fd uintptr) { opErr = setSocketBroadcast(fd, val) }); ctlErr != nil {
		return runtime.Null(), fmt.Errorf("net.setBroadcast: %v", ctlErr)
	}
	if opErr != nil {
		return runtime.Null(), fmt.Errorf("net.setBroadcast: %v", opErr)
	}
	return runtime.Null(), nil
}

// bindToDeviceFn binds a UDP socket to a specific network interface via
// SO_BINDTODEVICE, so a sendTo leaves on that link and only datagrams arriving
// on it are received - the interface selection a wildcard bind (0.0.0.0:0)
// otherwise leaves to the kernel routing table. This is what lets a broadcast
// to 255.255.255.255 reach a device on a chosen NIC of a multi-homed host (a
// `@deckyard/mactelnet` bootstrap of a router with no IP yet). An empty iface clears the
// binding. Linux-only; unprivileged on Linux 5.7+ for a socket not yet bound
// to a device, otherwise CAP_NET_RAW (EPERM without). The setsockopt lives in a platform helper
// (setSocketBindToDevice) so the non-Linux best-effort builds still compile.
func bindToDeviceFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("net.bindToDevice expects 2 arguments (net.UDPSocket, iface), got %d", len(args))
	}
	id, err := extractID("net.bindToDevice", "UDPSocket", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	iface, err := takeStringArg("net.bindToDevice", args, 1, "iface")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := resolveUDP("net.bindToDevice", id)
	if err != nil {
		return runtime.Null(), err
	}
	if s.unix {
		return runtime.Null(), errors.New("net.bindToDevice: a unixgram: socket has no network interface")
	}
	sc, ok := s.c.(interface {
		SyscallConn() (syscall.RawConn, error)
	})
	if !ok {
		return runtime.Null(), fmt.Errorf("net.bindToDevice: this UDP socket does not support interface binding")
	}
	rc, cerr := sc.SyscallConn()
	if cerr != nil {
		return runtime.Null(), fmt.Errorf("net.bindToDevice: %v", cerr)
	}
	var opErr error
	if ctlErr := rc.Control(func(fd uintptr) { opErr = setSocketBindToDevice(fd, iface) }); ctlErr != nil {
		return runtime.Null(), fmt.Errorf("net.bindToDevice: %v", ctlErr)
	}
	if opErr != nil {
		return runtime.Null(), fmt.Errorf("net.bindToDevice: %v", opErr)
	}
	return runtime.Null(), nil
}

func closeUDP(id int64) error {
	udpsMu.Lock()
	s, ok := udps[id]
	if !ok {
		udpsMu.Unlock()
		return nil // a second close does nothing (M29.46)
	}
	delete(udps, id)
	udpsMu.Unlock()
	if s.c != nil {
		if err := s.c.Close(); err != nil {
			return fmt.Errorf("net.close: %v", err)
		}
	}
	return nil
}

// -------- DNS --------

// resolver answers net.lookup / reverseLookup; a variable so tests
// can hand in one that never answers. It is the process-wide resolver, which
// setupDNS routes through the configured files.
var resolver = stdnet.DefaultResolver

// setupDNS picks the resolver configuration once per process and, when it is
// not the system's, routes net.DefaultResolver through it (internal/dnsconf).
func setupDNS() { dnsconf.Setup() }

// dialTargets is what a host:port dials: the addresses a chosen hosts file
// lists for the host as written, in order, or addr itself for Go's resolver.
// A hosts entry applies to the name as written only (M30.30), so it is
// looked up here, before Go's resolver tries the search list.
func dialTargets(addr string) []string {
	host, port, err := stdnet.SplitHostPort(addr)
	if err != nil {
		return []string{addr}
	}
	if _, perr := netip.ParseAddr(host); perr == nil {
		return []string{addr}
	}
	addrs, ok := dnsconf.HostsLookup(host)
	if !ok || len(addrs) == 0 {
		return []string{addr}
	}
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = stdnet.JoinHostPort(a.String(), port)
	}
	return out
}

// hostsFirst answers a name the chosen hosts file lists from the file, and
// passes any other to lookup.
func hostsFirst(lookup func(context.Context, string) ([]string, error)) func(context.Context, string) ([]string, error) {
	return func(c context.Context, name string) ([]string, error) {
		if addrs, ok := dnsconf.HostsLookup(name); ok {
			out := make([]string, len(addrs))
			for i, a := range addrs {
				out[i] = a.String()
			}
			return out, nil
		}
		return lookup(c, name)
	}
}

// lookupDeadline runs a lookup under timeout (0 = no deadline). A lookup cut
// off by the deadline is kind "timeout"; any other failure a NetError with
// op "lookup" and reason "dns".
func lookupDeadline(ctx runtime.BuiltinCtx, fnName, name string, timeout time.Duration,
	run func(context.Context, string) ([]string, error)) (Value, error) {
	return lookupWithin(ctx, fnName, name, timeout, false, run)
}

// lookupWithin is lookupDeadline; explicitServers (LookupOptions.dnsServers)
// leaves out the configuration hint, which is about the configured resolver.
func lookupWithin(ctx runtime.BuiltinCtx, fnName, name string, timeout time.Duration, explicitServers bool,
	run func(context.Context, string) ([]string, error)) (Value, error) {
	c := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		c, cancel = context.WithTimeout(c, timeout)
		defer cancel()
	}
	out, err := run(c, name)
	if err != nil {
		var dnsErr *stdnet.DNSError
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &dnsErr) && dnsErr.IsTimeout) {
			return runtime.Null(), runtime.RaiseError("timeout", fmt.Sprintf("%s: %s: lookup timed out", fnName, name), ctx.File, ctx.Line, ctx.Col)
		}
		msg := fmt.Sprintf("%s: %s: %v", fnName, name, err)
		if !explicitServers {
			msg = dnsconf.Setup().Explain(msg)
		}
		return runtime.Null(), newNetError(ctx, "lookup", "dns", msg)
	}
	return stringSlice(out), nil
}

// lookupArgs reads `(name[, net.LookupOptions])` (with: the With alias, whose
// options are required) and returns the name and the options (without them:
// the default deadline).
func lookupArgs(fnName, role string, args []Value, with bool) (string, dialOptions, error) {
	if with && len(args) != 2 {
		return "", dialOptions{}, fmt.Errorf("%s expects 2 arguments (%s, net.LookupOptions), got %d", fnName, role, len(args))
	}
	if len(args) != 1 && len(args) != 2 {
		return "", dialOptions{}, fmt.Errorf("%s expects 1 or 2 arguments (%s, net.LookupOptions), got %d", fnName, role, len(args))
	}
	name, err := takeStringArg(fnName, args, 0, role)
	if err != nil {
		return "", dialOptions{}, err
	}
	if len(args) == 1 {
		return name, dialOptions{timeout: defaultTimeout}, nil
	}
	o, err := lookupOptions(fnName, args[1])
	if err != nil {
		return "", dialOptions{}, err
	}
	return name, o, nil
}

// lookupFn implements `net.lookup(host[, net.LookupOptions])`: within the
// options' timeoutMs (30 s without). With dnsServers it asks only those (no
// hosts file, no search list, A then AAAA).
func lookupFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return lookupAs(ctx, "net.lookup", args, false)
}

func lookupAs(ctx runtime.BuiltinCtx, fnName string, args []Value, with bool) (Value, error) {
	host, o, err := lookupArgs(fnName, "host", args, with)
	if err != nil {
		return runtime.Null(), err
	}
	if len(o.dnsServers) == 0 {
		return lookupDeadline(ctx, fnName, host, o.timeout, hostsFirst(resolver.LookupHost))
	}
	return lookupWithin(ctx, fnName, host, o.timeout, true, func(c context.Context, name string) ([]string, error) {
		return dnsconf.Query(c, o.dnsServers, name)
	})
}

// reverseLookupFn implements `net.reverseLookup(ip[, net.LookupOptions])`:
// within the options' timeoutMs (30 s without), through the configured
// resolver. It asks no named server, so a dnsServers list is refused rather
// than ignored.
func reverseLookupFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return reverseLookupAs(ctx, "net.reverseLookup", args, false)
}

func reverseLookupAs(ctx runtime.BuiltinCtx, fnName string, args []Value, with bool) (Value, error) {
	ip, o, err := lookupArgs(fnName, "ip", args, with)
	if err != nil {
		return runtime.Null(), err
	}
	if len(o.dnsServers) > 0 {
		return runtime.Null(), fmt.Errorf("%s: net.LookupOptions.dnsServers is not supported (a reverse lookup asks the configured resolver)", fnName)
	}
	return lookupDeadline(ctx, fnName, ip, o.timeout, resolver.LookupAddr)
}
