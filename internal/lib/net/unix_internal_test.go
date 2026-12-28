// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && linux

package netlib

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	fslib "jennifer-lang.dev/jennifer/internal/lib/fs"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
	"jennifer-lang.dev/jennifer/internal/types"
)

var noCtx = runtime.BuiltinCtx{}

func sv(s string) Value { return runtime.StringVal(s) }
func bv(b string) Value { return runtime.BytesVal([]byte(b)) }

func call(t *testing.T, fn func(runtime.BuiltinCtx, []Value) (Value, error), args ...Value) Value {
	t.Helper()
	v, err := fn(noCtx, args)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	return v
}

func field(v Value, name string) Value {
	for _, f := range v.Fields() {
		if f.Name == name {
			return f.Value
		}
	}
	return runtime.Null()
}

// openFds counts this process's open descriptors. A leak check compares
// with `>`: a descriptor of an earlier test can close asynchronously (a
// goroutine finishing, a finalizer) between two counts, so fewer is not a
// failure (seen on the linux/386 CI job).
func openFds(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	return len(ents)
}

// unixPair listens on a socket in a temp dir and returns the listener, a
// connected client and the accepted server side.
func unixPair(t *testing.T) (l, client, server Value, path string) {
	t.Helper()
	ResetForTest()
	t.Cleanup(ResetForTest)
	path = filepath.Join(t.TempDir(), "s.sock")
	l = call(t, listenFn, sv("unix:"+path))
	client = call(t, connectFn, sv("unix:"+path))
	server = call(t, acceptFn, l)
	return l, client, server, path
}

func TestUnixStreamRoundTrip(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	l, client, server, path := unixPair(t)
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o660 {
		t.Fatalf("socket file: %v %v, want a 0660 socket", fi, err)
	}
	if got := call(t, addressFn, l).Str(); got != path {
		t.Errorf("address(listener) = %q, want %q", got, path)
	}
	if got := call(t, addressFn, client).Str(); got != path {
		t.Errorf("address(client) = %q, want %q", got, path)
	}
	if got := call(t, addressFn, server).Str(); got != "" {
		t.Errorf("address(accepted) = %q, want \"\" (an unnamed peer)", got)
	}
	call(t, writeBytesFn, client, bv("ping"))
	if got := string(call(t, readNFn, server, runtime.IntVal(4)).Bytes()); got != "ping" {
		t.Errorf("server read %q", got)
	}
	call(t, writeBytesFn, server, bv("pong"))
	if got := string(call(t, readBytesFn, client, runtime.IntVal(10)).Bytes()); got != "pong" {
		t.Errorf("client read %q", got)
	}
	call(t, closeFn, client)
	if got := call(t, readBytesFn, server, runtime.IntVal(10)).Bytes(); len(got) != 0 {
		t.Errorf("read after the peer closed = %q, want empty (EOF)", got)
	}
	cred := call(t, peerCredFn, server)
	if field(cred, "pid").Int() != int64(os.Getpid()) || field(cred, "uid").Int() != int64(os.Getuid()) || field(cred, "gid").Int() != int64(os.Getgid()) {
		t.Errorf("peerCred = %v", cred)
	}
	call(t, closeFn, l)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("socket file left after net.close: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
		t.Errorf("leftover entries: %v", entries)
	}
}

func TestUnixAbstract(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	name := fmt.Sprintf("@jennifer-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	cwd, _ := os.Getwd()
	before, _ := os.ReadDir(cwd)
	l := call(t, listenFn, sv("unix:"+name))
	if got := call(t, addressFn, l).Str(); got != name {
		t.Errorf("address = %q, want %q", got, name)
	}
	c := call(t, connectFn, sv("unix:"+name))
	s := call(t, acceptFn, l)
	call(t, writeBytesFn, c, bv("abstract"))
	if got := string(call(t, readNFn, s, runtime.IntVal(8)).Bytes()); got != "abstract" {
		t.Errorf("read %q", got)
	}
	// A second listen on a live abstract name fails.
	if _, err := listenFn(noCtx, []Value{sv("unix:" + name)}); err == nil {
		t.Error("second listen on a live abstract name succeeded")
	}
	call(t, closeFn, l)
	if after, _ := os.ReadDir(cwd); len(after) != len(before) {
		t.Errorf("an abstract socket created a file in the working directory")
	}
}

func TestUnixBadAddresses(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	long := "/tmp/" + strings.Repeat("x", 103) // 108 bytes
	cases := []struct {
		fn   func(runtime.BuiltinCtx, []Value) (Value, error)
		addr string
		want string
	}{
		{connectFn, "unix:", "empty"},
		{listenFn, "unix:", "empty"},
		{connectFn, "unix:@", "abstract socket name after @ is empty"},
		{listenFn, "unix:" + long, "at most 107"},
		{connectFn, "unix:" + long, "at most 107"},
		{connectFn, "unix:/tmp/a\x00b", "NUL"},
		{connectFn, "unixgram:/tmp/x", "datagram socket"},
		{listenFn, "unixgram:/tmp/x", "datagram socket"},
		{listenUDPFn, "unix:/tmp/x", "stream socket"},
		{listenUDPFn, "unixgram:" + long, "at most 107"},
	}
	if _, err := dialTLS(sv("unix:/tmp/x"), tlsOpts(false, nil)); err == nil || !strings.Contains(err.Error(), "net.ConnectOptions.serverName") {
		t.Errorf("TLS over unix: %v", err)
	}
	for _, c := range cases {
		_, err := c.fn(noCtx, []Value{sv(c.addr)})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: err = %v, want one containing %q", c.addr, err, c.want)
			continue
		}
		var sig *runtime.ErrorSignal
		if errors.As(err, &sig) {
			t.Errorf("%q: a bad address is a runtime error, got a thrown %v", c.addr, sig.Value)
		}
	}
	// The longest path that fits (107 bytes) works.
	dir := t.TempDir()
	p := filepath.Join(dir, strings.Repeat("y", 107-len(dir)-1))
	if len(p) != 107 {
		t.Fatalf("path is %d bytes", len(p))
	}
	l := call(t, listenFn, sv("unix:"+p))
	call(t, closeFn, l)
	// A missing socket is a NetError, not a runtime error.
	_, err := connectFn(noCtx, []Value{sv("unix:" + filepath.Join(dir, "none"))})
	var sig *runtime.ErrorSignal
	if !errors.As(err, &sig) || sig.Value.StructName() != "NetError" {
		t.Errorf("connect to a missing socket: %v, want a net.NetError", err)
	}
}

func TestUnixStaleSocket(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	dir := t.TempDir()
	path := filepath.Join(dir, "s.sock")
	// A socket file nobody listens on any more.
	ul, err := stdnet.ListenUnix("unix", &stdnet.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ul.SetUnlinkOnClose(false)
	_ = ul.Close()
	l := call(t, listenFn, sv("unix:"+path))
	// A live socket is never taken over.
	_, err = listenFn(noCtx, []Value{sv("unix:" + path)})
	var sig *runtime.ErrorSignal
	if !errors.As(err, &sig) || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("listen on a live socket: %v, want a NetError (address already in use)", err)
	}
	call(t, closeFn, l)
	// A file that is not a socket stays.
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenFn(noCtx, []Value{sv("unix:" + path)}); err == nil {
		t.Error("listen over a regular file succeeded")
	}
	if b, _ := os.ReadFile(path); string(b) != "data" {
		t.Errorf("the regular file was changed: %q", b)
	}
}

func TestUnixDeadline(t *testing.T) {
	_, client, _, _ := unixPair(t)
	call(t, setReadDeadlineFn, client, runtime.IntVal(50))
	_, err := readBytesFn(noCtx, []Value{client, runtime.IntVal(10)})
	if !errHas(err, "timed out") {
		t.Errorf("read past the deadline: %v, want a timeout", err)
	}
	_, err = readWithFdsFn(noCtx, []Value{client, runtime.IntVal(10)})
	if !errHas(err, "timed out") {
		t.Errorf("readWithFds past the deadline: %v, want a timeout", err)
	}
}

func TestUnixHandleCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.sock")
	ln, err := stdnet.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	fillRegistries(t)
	before := openFds(t)
	_, err = connectFn(noCtx, []Value{sv("unix:" + path)})
	wantCapError(t, "unix connect", err)
	_, err = listenFn(noCtx, []Value{sv("unix:" + filepath.Join(dir, "t.sock"))})
	wantCapError(t, "unix listen", err)
	_, err = listenUDPFn(noCtx, []Value{sv("unixgram:")})
	wantCapError(t, "unixgram listenUDP", err)
	if _, err := os.Lstat(filepath.Join(dir, "t.sock")); !os.IsNotExist(err) {
		t.Errorf("a listen refused at the cap left its socket file: %v", err)
	}
	// The accepted side of the refused connect is still in ln's queue; it is
	// the only descriptor that may remain.
	if after := openFds(t); after > before+1 {
		t.Errorf("%d descriptors leaked at the cap", after-before)
	}
}

// fdOfFile registers f as an fs.File and returns a net.Fd duplicating it.
func fdOfFile(t *testing.T, f *os.File, mode string) Value {
	t.Helper()
	fv, err := fslib.AdoptFile("test", f, mode, f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return call(t, fdOfFn, fv)
}

// readFsFile reads an fs.File to EOF through its *os.File.
func readFsFile(t *testing.T, v Value) string {
	t.Helper()
	var out []byte
	err := fslib.WithFile("test", v, func(f *os.File) error {
		var rerr error
		out, rerr = io.ReadAll(f)
		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestFdPassingRoundTrip(t *testing.T) {
	fslib.ResetForTest()
	t.Cleanup(fslib.ResetForTest)
	l, client, server, _ := unixPair(t)
	base := openFds(t)

	// A temp file's descriptor.
	tmp := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(tmp, []byte("file contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(tmp)
	if err != nil {
		t.Fatal(err)
	}
	fileFd := fdOfFile(t, f, "read")
	// A pipe's read end.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	pipeFd := fdOfFile(t, pr, "read")
	// The listener's own descriptor.
	lisFd := call(t, fdOfFn, l)

	call(t, writeWithFdsFn, client, bv("three"), fdListOf(fileFd, pipeFd, lisFd))
	got := call(t, readWithFdsFn, server, runtime.IntVal(100))
	if string(field(got, "data").Bytes()) != "three" {
		t.Fatalf("data = %q", field(got, "data").Bytes())
	}
	recv := field(got, "fds").List()
	if len(recv) != 3 {
		t.Fatalf("received %d descriptors, want 3", len(recv))
	}
	for _, v := range recv {
		fdsMu.Lock()
		fd := fds[mustID(t, v)]
		fdsMu.Unlock()
		if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("received descriptor %d is not close-on-exec (%v)", fd, err)
		}
	}

	if got := readFsFile(t, call(t, fdToFileFn, recv[0], sv("read"))); got != "file contents" {
		t.Errorf("file read through the received descriptor: %q", got)
	}
	// The pipe: written here, read through the received descriptor.
	_, _ = pw.Write([]byte("through the pipe"))
	_ = pw.Close()
	if got := readFsFile(t, call(t, fdToFileFn, recv[1], sv("read"))); got != "through the pipe" {
		t.Errorf("pipe read through the received descriptor: %q", got)
	}
	// An adopted Fd is retired.
	if _, err := fdToFileFn(noCtx, []Value{recv[0], sv("read")}); !errHas(err, "is not open") {
		t.Errorf("adopting an adopted net.Fd: %v, want a closed-handle error", err)
	}
	// The listener: accept through the received descriptor.
	if _, err := fdToConnFn(noCtx, []Value{recv[2]}); err == nil || !strings.Contains(err.Error(), "listens") {
		t.Errorf("fdToConn on a listening socket: %v", err)
	}
	l2 := call(t, fdToListenerFn, recv[2]) // the refusal above left the Fd usable
	call(t, closeFn, l2)
	call(t, closeFn, l)

	// net.close takes a net.Fd too: a second close does nothing, a later
	// use throws "closed".
	for _, v := range []Value{fileFd, pipeFd, lisFd} {
		call(t, closeFn, v)
		call(t, closeFn, v)
		if _, err := fdToFileFn(noCtx, []Value{v, sv("read")}); !errHas(err, "is not open") || !isClosedKind(err) {
			t.Errorf("using a closed net.Fd: %v, want kind closed", err)
		}
	}
	call(t, closeFn, client)
	call(t, closeFn, server)
	fslib.ResetForTest()
	if n := openFds(t); n > base {
		t.Errorf("%d descriptors more than before the exchange", n-base)
	}
}

func mustID(t *testing.T, v Value) int64 {
	t.Helper()
	id, err := fdArg("test", v)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A listener's descriptor passed to another handle accepts connections.
func TestFdPassedListenerAccepts(t *testing.T) {
	l, client, server, path := unixPair(t)
	lisFd := call(t, fdOfFn, l)
	call(t, writeWithFdsFn, client, bv("L"), fdListOf(lisFd))
	recv := field(call(t, readWithFdsFn, server, runtime.IntVal(1)), "fds").List()
	l2 := call(t, fdToListenerFn, recv[0])
	go func() {
		c, err := stdnet.Dial("unix", path)
		if err == nil {
			_, _ = c.Write([]byte("hello"))
			_ = c.Close()
		}
	}()
	// Both handles share one socket; accept on the passed one.
	c := call(t, acceptFn, l2)
	if got := string(call(t, readNFn, c, runtime.IntVal(5)).Bytes()); got != "hello" {
		t.Errorf("read %q", got)
	}
	call(t, closeFn, l2)
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("closing an adopted listener removed the socket file: %v", err)
	}
	call(t, closeFn, lisFd)
}

func fdListOf(vs ...Value) Value {
	return runtime.ListVal(types.Type{Kind: types.TypeStruct, StructNS: LibraryName, StructName: "Fd"}, vs)
}

func errHas(err error, sub string) bool { return err != nil && strings.Contains(err.Error(), sub) }

// Descriptors that arrive on a plain read are closed by the kernel, and a
// refused send leaks nothing.
func TestFdsUnclaimedAreClosed(t *testing.T) {
	_, client, server, _ := unixPair(t)
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw := []int{}
	for range 5 {
		d, err := dupCloexec(int(f.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, d)
	}
	vals, err := registerFds("test", raw)
	if err != nil {
		t.Fatal(err)
	}
	base := openFds(t)
	for range 20 {
		call(t, writeWithFdsFn, client, bv("x"), fdListOf(vals...))
		if got := call(t, readBytesFn, server, runtime.IntVal(1)).Bytes(); string(got) != "x" {
			t.Fatalf("read %q", got)
		}
	}
	if n := openFds(t); n > base {
		t.Errorf("descriptors after 20 plain reads: %d, want at most %d", n, base)
	}
	// SCM_MAX_FD and the data rule are checked before anything is sent.
	many := make([]Value, maxFdsPerMsg+1)
	for i := range many {
		many[i] = vals[0]
	}
	_, err = writeWithFdsFn(noCtx, []Value{client, bv("x"), fdListOf(many...)})
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Errorf("254 descriptors: %v, want kind limit", err)
	}
	if _, err := writeWithFdsFn(noCtx, []Value{client, bv(""), fdListOf(vals[0])}); err == nil {
		t.Error("descriptors with no data were accepted")
	}
	call(t, setReadDeadlineFn, server, runtime.IntVal(50))
	if _, err := readBytesFn(noCtx, []Value{server, runtime.IntVal(1)}); !errHas(err, "timed out") {
		t.Errorf("a refused send delivered something: %v", err)
	}
	if n := openFds(t); n > base {
		t.Errorf("descriptors after the refused sends: %d, want at most %d", n, base)
	}
}

// A control message that does not fit (253 descriptors plus the credentials
// SO_PASSCRED adds) is an error, and every descriptor it brought is closed.
func TestReadWithFdsTruncatedControl(t *testing.T) {
	_, client, server, _ := unixPair(t)
	s, _ := resolveConn("test", mustConnID(t, server))
	rc, _ := s.c.(*stdnet.UnixConn).SyscallConn()
	_ = rc.Control(func(fd uintptr) { _ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PASSCRED, 1) })
	f, _ := os.Open(os.DevNull)
	defer f.Close()
	d, _ := dupCloexec(int(f.Fd()))
	vals, _ := registerFds("test", []int{d})
	many := make([]Value, maxFdsPerMsg)
	for i := range many {
		many[i] = vals[0]
	}
	base := openFds(t)
	call(t, writeWithFdsFn, client, bv("x"), fdListOf(many...))
	_, err := readWithFdsFn(noCtx, []Value{server, runtime.IntVal(1)})
	if err == nil || !strings.Contains(err.Error(), "descriptors it carried are closed") {
		t.Errorf("err = %v, want a truncated / unexpected control message error", err)
	}
	if n := openFds(t); n > base {
		t.Errorf("descriptors after the refused message: %d, want at most %d", n, base)
	}
	// With room for both: the credentials message is not SCM_RIGHTS, so it
	// is refused the same way.
	call(t, writeWithFdsFn, client, bv("y"), fdListOf(vals[0]))
	_, err = readWithFdsFn(noCtx, []Value{server, runtime.IntVal(1)})
	if err == nil || !strings.Contains(err.Error(), "unexpected control message") {
		t.Errorf("err = %v, want unexpected control message", err)
	}
	if n := openFds(t); n > base {
		t.Errorf("descriptors after the unexpected message: %d, want at most %d", n, base)
	}
}

func mustConnID(t *testing.T, v Value) int64 {
	t.Helper()
	id, err := extractID("test", "Conn", v)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func cmsg(level, typ int32, data []byte) []byte {
	h := unix.Cmsghdr{Level: level, Type: typ}
	h.SetLen(unix.CmsgLen(len(data)))
	out := make([]byte, unix.CmsgSpace(len(data)))
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(&h)), unix.SizeofCmsghdr))
	copy(out[unix.CmsgLen(0):], data)
	return out
}

func TestParseRights(t *testing.T) {
	rights := unix.UnixRights(7, 8)
	got, err := parseRights(rights)
	if err != nil || len(got) != 2 || got[0] != 7 || got[1] != 8 {
		t.Errorf("parseRights = %v, %v", got, err)
	}
	// Two messages, the second of another kind: the rights are returned so
	// the caller closes them, with an error.
	got, err = parseRights(append(append([]byte(nil), rights...), cmsg(unix.SOL_SOCKET, unix.SCM_CREDENTIALS, make([]byte, 12))...))
	if err == nil || len(got) != 2 {
		t.Errorf("rights + credentials: %v, %v", got, err)
	}
	// A partial descriptor.
	got, err = parseRights(cmsg(unix.SOL_SOCKET, unix.SCM_RIGHTS, []byte{9, 0, 0, 0, 1, 2}))
	if err == nil || len(got) != 1 || got[0] != 9 {
		t.Errorf("partial descriptor: %v, %v", got, err)
	}
	// A short header and a length past the buffer.
	if _, err := parseRights(rights[:4]); err == nil {
		t.Error("short header accepted")
	}
	bad := append([]byte(nil), rights...)
	h := (*unix.Cmsghdr)(unsafe.Pointer(&bad[0]))
	h.SetLen(len(bad) + 8)
	if got, err := parseRights(bad); err == nil || len(got) != 0 {
		t.Errorf("bad length: %v, %v", got, err)
	}
	if got, err := parseRights(nil); err != nil || len(got) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}
}

// At the descriptor cap, received descriptors are all closed and the error is
// kind "limit".
func TestReadWithFdsAtCap(t *testing.T) {
	_, client, server, _ := unixPair(t)
	f, _ := os.Open(os.DevNull)
	defer f.Close()
	d, _ := dupCloexec(int(f.Fd()))
	vals, _ := registerFds("test", []int{d})
	call(t, writeWithFdsFn, client, bv("x"), fdListOf(vals[0], vals[0], vals[0]))
	fdsMu.Lock()
	for i := int64(1); len(fds) < maxNetHandles; i++ {
		fds[-i] = -1
	}
	fdsMu.Unlock()
	base := openFds(t)
	_, err := readWithFdsFn(noCtx, []Value{server, runtime.IntVal(1)})
	var ce *limits.CapError
	if !errors.As(err, &ce) {
		t.Errorf("readWithFds at the cap: %v, want kind limit", err)
	}
	if n := openFds(t); n > base {
		t.Errorf("descriptors after the refused read: %d, want at most %d", n, base)
	}
	fdsMu.Lock()
	for id := range fds {
		if id < 0 {
			delete(fds, id)
		}
	}
	fdsMu.Unlock()
}

func TestFdToFileModes(t *testing.T) {
	ResetForTest()
	fslib.ResetForTest()
	t.Cleanup(ResetForTest)
	t.Cleanup(fslib.ResetForTest)
	pr, pw, _ := os.Pipe()
	defer pr.Close()
	fv := fdOfFile(t, pw, "write")
	for _, mode := range []string{"read", "append", "bogus"} {
		if _, err := fdToFileFn(noCtx, []Value{fv, sv(mode)}); err == nil {
			t.Errorf("fdToFile(write end, %q) succeeded", mode)
		}
	}
	if _, err := fdToConnFn(noCtx, []Value{fv}); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("fdToConn on a pipe: %v", err)
	}
	wf := call(t, fdToFileFn, fv, sv("write"))
	if err := fslib.WithFile("test", wf, func(f *os.File) error { _, err := f.Write([]byte("w")); return err }); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1)
	if _, err := pr.Read(b); err != nil || b[0] != 'w' {
		t.Errorf("read %q %v", b, err)
	}
}

func TestUnixgram(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	dir := t.TempDir()
	pa, pb := filepath.Join(dir, "a.sock"), filepath.Join(dir, "b.sock")
	a := call(t, listenUDPFn, sv("unixgram:"+pa))
	b := call(t, listenUDPFn, sv("unixgram:"+pb))
	u := call(t, listenUDPFn, sv("unixgram:"))
	if got := call(t, addressFn, a).Str(); got != pa {
		t.Errorf("address = %q", got)
	}
	if got := call(t, addressFn, u).Str(); got != "" {
		t.Errorf("address(unbound) = %q", got)
	}
	call(t, sendToFn, a, sv("unixgram:"+pb), bv("from a"))
	dg := call(t, recvFromFn, b, runtime.IntVal(100))
	if string(field(dg, "data").Bytes()) != "from a" || field(dg, "peer").Str() != "unixgram:"+pa {
		t.Errorf("datagram = %v", dg)
	}
	// The peer is an address sendTo takes back.
	call(t, sendToFn, b, field(dg, "peer"), bv("reply"))
	if got := string(field(call(t, recvFromFn, a, runtime.IntVal(100)), "data").Bytes()); got != "reply" {
		t.Errorf("reply = %q", got)
	}
	call(t, sendToFn, u, sv("unixgram:"+pb), bv("anon"))
	dg = call(t, recvFromFn, b, runtime.IntVal(2))
	if string(field(dg, "data").Bytes()) != "an" || !field(dg, "truncated").Bool() || field(dg, "peer").Str() != "" {
		t.Errorf("unbound datagram = %v", dg)
	}
	// Longer than a UDP datagram: n sizes the buffer, and a cut to n is
	// reported, also above maxDatagram.
	for _, tc := range []struct {
		n, want int
		trunc   bool
	}{{1 << 20, 70000, false}, {70000, 70000, false}, {69999, 69999, true}, {66000, 66000, true}, {1000, 1000, true}} {
		call(t, sendToFn, a, sv("unixgram:"+pb), runtime.BytesVal(bytes.Repeat([]byte{'z'}, 70000)))
		dg = call(t, recvFromFn, b, runtime.IntVal(int64(tc.n)))
		if got := len(field(dg, "data").Bytes()); got != tc.want || field(dg, "truncated").Bool() != tc.trunc {
			t.Errorf("70000-byte datagram, n %d: %d bytes, truncated %v", tc.n, got, field(dg, "truncated").Bool())
		}
	}
	// Mixing the families is refused.
	if _, err := sendToFn(noCtx, []Value{a, sv("127.0.0.1:9"), bv("x")}); err == nil {
		t.Error("unixgram socket sent to host:port")
	}
	udp := call(t, listenUDPFn, sv("127.0.0.1:0"))
	if _, err := sendToFn(noCtx, []Value{udp, sv("unixgram:" + pb), bv("x")}); err == nil {
		t.Error("UDP socket sent to unixgram:")
	}
	if _, err := setBroadcastFn(noCtx, []Value{a, runtime.BoolVal(true)}); err == nil {
		t.Error("setBroadcast on unixgram accepted")
	}
	// A second bind on a live path fails; a stale one is cleared.
	if _, err := listenUDPFn(noCtx, []Value{sv("unixgram:" + pa)}); err == nil {
		t.Error("second bind on a live unixgram path succeeded")
	}
	call(t, closeFn, a)
	call(t, closeFn, b)
	if _, err := os.Lstat(pa); !os.IsNotExist(err) {
		t.Errorf("unixgram socket file left after close: %v", err)
	}
	// A deadline applies.
	c := call(t, listenUDPFn, sv("unixgram:"+pa))
	call(t, setReadDeadlineFn, c, runtime.IntVal(30))
	if _, err := recvFromFn(noCtx, []Value{c, runtime.IntVal(10)}); !errHas(err, "timed out") {
		t.Errorf("recvFrom past the deadline: %v", err)
	}
}

func TestInheritedFdRefusals(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	t.Setenv("LISTEN_PID", "")
	t.Setenv("LISTEN_FDS", "")
	if _, err := inheritedFdFn(noCtx, []Value{runtime.IntVal(0)}); err == nil || !strings.Contains(err.Error(), "not set") {
		t.Errorf("no environment: %v", err)
	}
	t.Setenv("LISTEN_PID", fmt.Sprint(os.Getpid()+1))
	t.Setenv("LISTEN_FDS", "1")
	if _, err := inheritedFdFn(noCtx, []Value{runtime.IntVal(0)}); err == nil || !strings.Contains(err.Error(), "not this process") {
		t.Errorf("another pid: %v", err)
	}
	t.Setenv("LISTEN_PID", fmt.Sprint(os.Getpid()))
	if _, err := inheritedFdFn(noCtx, []Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Errorf("n out of range: %v", err)
	}
}

// Socket activation end to end: a child started with a listening socket at
// descriptor 3 and LISTEN_PID set to its own pid (through sh's exec) adopts
// it and accepts on it.
func TestInheritedFdChild(t *testing.T) {
	if os.Getenv("JENNIFER_TEST_INHERITED") == "1" {
		v, err := inheritedFdFn(noCtx, []Value{runtime.IntVal(0)})
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		if _, err := inheritedFdFn(noCtx, []Value{runtime.IntVal(0)}); err == nil {
			fmt.Println("ERR second adoption succeeded")
			os.Exit(1)
		}
		l, err := fdToListenerFn(noCtx, []Value{v})
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		c, err := acceptFn(noCtx, []Value{l})
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		b, _ := readNFn(noCtx, []Value{c, runtime.IntVal(2)})
		fmt.Println("GOT", string(b.Bytes()))
		os.Exit(0)
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	path := filepath.Join(t.TempDir(), "act.sock")
	ul, err := stdnet.ListenUnix("unix", &stdnet.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ul.Close()
	lf, err := ul.File()
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	cmd := exec.Command("sh", "-c", `LISTEN_PID=$$ LISTEN_FDS=1 exec "$0" -test.run='^TestInheritedFdChild$'`, os.Args[0])
	cmd.Env = append(os.Environ(), "JENNIFER_TEST_INHERITED=1")
	cmd.ExtraFiles = []*os.File{lf}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c, err := stdnet.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte("ok"))
	_ = c.Close()
	if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), "GOT ok") {
		t.Errorf("child: %v\n%s", err, out.String())
	}
}

// A real service behind a socket file: Docker's GET /_ping, read only.
func TestDockerPing(t *testing.T) {
	const sock = "/var/run/docker.sock"
	if c, err := stdnet.DialTimeout("unix", sock, testslow.Scale(time.Second)); err != nil {
		t.Skipf("no usable %s: %v", sock, err)
	} else {
		_ = c.Close()
	}
	ResetForTest()
	t.Cleanup(ResetForTest)
	c := call(t, connectFn, sv("unix:"+sock))
	call(t, setReadDeadlineFn, c, runtime.IntVal(5000))
	call(t, writeBytesFn, c, bv("GET /_ping HTTP/1.0\r\nHost: docker\r\n\r\n"))
	resp := string(call(t, readAllFn, c).Bytes())
	if !strings.HasPrefix(resp, "HTTP/1.") || !strings.HasSuffix(resp, "OK") {
		t.Errorf("response: %q", resp)
	}
	call(t, closeFn, c)
}

// readWithFds returns bytes of its own (RegisterNamespacedOwned).
func TestOwnedReadWithFds(t *testing.T) {
	_, client, server, _ := unixPair(t)
	call(t, writeBytesFn, client, bv("hello"))
	call(t, writeBytesFn, client, bv("world"))
	ownedtest.Check(t, "readWithFds", ownedtest.Func(t, readWithFdsFn, server, runtime.IntVal(5)), server)
}

// net.abort refuses a unix connection and leaves it open.
func TestUnixAbortRefused(t *testing.T) {
	_, client, server, _ := unixPair(t)
	if _, err := abortFn(noCtx, []Value{client}); err == nil {
		t.Fatal("abort of a unix connection succeeded")
	}
	call(t, writeBytesFn, client, bv("still open"))
	if got := string(call(t, readNFn, server, runtime.IntVal(10)).Bytes()); got != "still open" {
		t.Errorf("read %q", got)
	}
}

// TestReadWithFdsEOF: once the peer has closed, readWithFds returns empty
// data and no descriptors, and keeps doing so, as readBytes does.
func TestReadWithFdsEOF(t *testing.T) {
	_, client, server, _ := unixPair(t)
	call(t, closeFn, client)
	for i := 0; i < 2; i++ {
		r := call(t, readWithFdsFn, server, runtime.IntVal(16))
		if d := field(r, "data").Bytes(); len(d) != 0 {
			t.Errorf("read %d after the peer closed: data %q, want empty", i, d)
		}
		if n := len(field(r, "fds").List()); n != 0 {
			t.Errorf("read %d after the peer closed: %d fds, want none", i, n)
		}
	}
}

// isClosedKind reports whether err carries the generic kind "closed".
func isClosedKind(err error) bool {
	var re *runtime.RuntimeError
	return errors.As(err, &re) && re.Kind == "closed"
}
