// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package netlib

import (
	"bytes"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	stdnet "net"

	"jennifer-lang.dev/jennifer/internal/dnsconf"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// timedOutRead sends data and lets one readN of n bytes time out over it.
func timedOutRead(t *testing.T, peer stdnet.Conn, data string, n int64) {
	t.Helper()
	go peer.Write([]byte(data))
	_, _ = setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{makeConn(1), runtime.IntVal(100)})
	if _, err := readNFn(runtime.BuiltinCtx{}, []Value{makeConn(1), runtime.IntVal(n)}); err == nil {
		t.Fatal("readN should time out")
	}
	_, _ = setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{makeConn(1), runtime.IntVal(0)})
}

// Whatever reads a connection after a timed-out readN gets its bytes first.
func TestPartialFrameAnyNextRead(t *testing.T) {
	conn := makeConn(1)
	for name, next := range map[string]func(t *testing.T, peer stdnet.Conn) string{
		"readBytes": func(t *testing.T, _ stdnet.Conn) string {
			v, err := readBytesFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(2)})
			if err != nil {
				t.Fatal(err)
			}
			w, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(2)})
			if err != nil {
				t.Fatal(err)
			}
			return string(v.Bytes()) + string(w.Bytes())
		},
		"shorter readN": func(t *testing.T, _ stdnet.Conn) string {
			var got string
			for i := 0; i < 2; i++ {
				v, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(2)})
				if err != nil {
					t.Fatal(err)
				}
				got += string(v.Bytes())
			}
			return got
		},
		"two more timeouts": func(t *testing.T, peer stdnet.Conn) string {
			timedOutRead(t, peer, "EF", 9)
			timedOutRead(t, peer, "GH", 9)
			v, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(8)})
			if err != nil {
				t.Fatal(err)
			}
			return strings.TrimSuffix(string(v.Bytes()), "EFGH")
		},
		"readAll": func(t *testing.T, peer stdnet.Conn) string {
			peer.Close()
			v, err := readAllFn(runtime.BuiltinCtx{}, []Value{conn})
			if err != nil {
				t.Fatal(err)
			}
			return string(v.Bytes())
		},
	} {
		t.Run(name, func(t *testing.T) {
			peer := pipeConn(t)
			timedOutRead(t, peer, "ABCD", 9)
			if got := next(t, peer); got != "ABCD" {
				t.Errorf("got %q, want ABCD", got)
			}
		})
	}
}

// Polling for a large frame does not copy what has arrived at every timeout.
func TestReadNPollIsLinear(t *testing.T) {
	peer := pipeConn(t)
	conn := makeConn(1)
	const size, polls = 8 << 20, 50
	go peer.Write(make([]byte, size))
	_, _ = setReadDeadlineFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(testslow.Scale(time.Second).Milliseconds())})
	if _, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(size + 1)}); err == nil {
		t.Fatal("readN should time out")
	}
	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	for i := 0; i < polls; i++ { // the deadline has passed: each times out at once
		if _, err := readNFn(runtime.BuiltinCtx{}, []Value{conn, runtime.IntVal(size + 1)}); err == nil {
			t.Fatal("readN should time out")
		}
	}
	goruntime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 2*size {
		t.Errorf("%d polls allocated %d MiB", polls, used>>20)
	}
}

// An address that never answers leaves the others of its name their share of
// the time.
func TestDeadFirstAddress(t *testing.T) {
	defer func(d time.Duration) { minAddressTime = d }(minAddressTime)
	minAddressTime = 100 * time.Millisecond
	ResetForTest()
	defer ResetForTest()
	silent, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	_, port, _ := stdnet.SplitHostPort(silent.Addr().String())
	answering, err := stdnet.Listen("tcp", "127.0.0.2:"+port)
	if err != nil {
		t.Skipf("listen on 127.0.0.2: %v", err)
	}
	defer answering.Close()
	second := make(chan struct{}, 1)
	go func() {
		c, err := answering.Accept()
		if err != nil {
			return
		}
		second <- struct{}{}
		c.Close()
	}()
	hosts := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(hosts, []byte("127.0.0.1 two.jennifer-test\n127.0.0.2 two.jennifer-test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer dnsconf.SetHostsForTest(hosts)()
	// The TLS handshake with the first address never ends.
	_, err = dial(runtime.BuiltinCtx{}, "net.connect", "two.jennifer-test:"+port, dialOptions{timeout: testslow.Scale(time.Second), tls: true})
	if err == nil {
		t.Fatal("connect succeeded")
	}
	select {
	case <-second:
	case <-time.After(testslow.Scale(time.Second)):
		t.Errorf("the second address was not tried: %v", err)
	}
}

func TestAddressDeadline(t *testing.T) {
	if !addressDeadline(time.Time{}, 3).IsZero() {
		t.Error("no deadline should stay none")
	}
	end := time.Now().Add(30 * time.Second)
	if left := time.Until(addressDeadline(end, 3)); left < 9*time.Second || left > 10*time.Second {
		t.Errorf("first of 3 in 30 s gets %v", left)
	}
	if got := addressDeadline(end, 1); !got.Equal(end) && end.Sub(got) > time.Second {
		t.Errorf("the last address gets %v of 30 s", time.Until(got))
	}
	if left := time.Until(addressDeadline(time.Now().Add(3*time.Second), 3)); left < time.Second {
		t.Errorf("the least share is %v", left)
	}
}

// net.sendTo takes the address of the socket's family.
func TestResolvePeerFamily(t *testing.T) {
	hosts := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(hosts, []byte("::1 both.jennifer-test\n127.0.0.1 both.jennifer-test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer dnsconf.SetHostsForTest(hosts)()
	for local, want := range map[string]string{"127.0.0.1:0": "127.0.0.1:9", "[::1]:0": "[::1]:9", ":0": "127.0.0.1:9"} {
		c, err := stdnet.ListenPacket("udp", local)
		if err != nil {
			t.Logf("listen on %s: %v", local, err)
			continue
		}
		got, err := resolvePeer(c, "both.jennifer-test:9")
		if err != nil || got.String() != want {
			t.Errorf("from %s: %v, %v; want %s", local, got, err, want)
		}
		c.Close()
	}
}

// A read that finds its bytes buffered starts no goroutine to watch for a
// cancel, and takes nothing for a cancelled task.
func TestBufferedReadWatch(t *testing.T) {
	peer := pipeConn(t)
	go peer.Write(bytes.Repeat([]byte("x"), 100))
	conn := makeConn(1)
	state := &runtime.TaskState{}
	ctx := runtime.BuiltinCtx{Cancel: state}
	if _, err := readBytesFn(ctx, []Value{conn, runtime.IntVal(1)}); err != nil {
		t.Fatal(err)
	}
	s, _ := resolveConn("test", 1)
	if w, err := watchRead(ctx, s.c, s.r, 1); w != nil || err != nil {
		t.Errorf("a buffered read is watched (%v)", err)
	}
	state.RequestCancel()
	left := s.r.Buffered()
	for _, fn := range []runtime.Builtin{readBytesFn, readNFn} {
		if _, err := fn(ctx, []Value{conn, runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Errorf("read in a cancelled task: %v", err)
		}
	}
	if s.r.Buffered() != left {
		t.Error("a cancelled task took bytes")
	}
}
