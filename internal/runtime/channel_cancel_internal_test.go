// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"errors"
	"regexp"
	goruntime "runtime"
	"testing"
	"time"
)

// parkedRecv matches a goroutine blocked in ChannelState.Recv.
var parkedRecv = regexp.MustCompile(`\[(?:select|chan receive)[^\]]*\]:\n(?:runtime\.[^\n]*\n[^\n]*\n)*[^\n]*\(\*ChannelState\)\.Recv`)

// awaitParkedRecv returns once a goroutine is blocked in ChannelState.Recv.
func awaitParkedRecv(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if parkedRecv.Match(buf[:goruntime.Stack(buf, true)]) {
			return
		}
	}
	t.Fatal("no receiver waits")
}

// A send that need not wait goes through in a cancelled task, every time.
func TestSendWithRoomIgnoresCancel(t *testing.T) {
	cancelled := make(chan struct{})
	close(cancelled)
	c := NewChannelState(1)
	for i := range 200 {
		if err := c.Send(IntVal(int64(i)), cancelled); err != nil {
			t.Fatalf("send %d with room: %v", i, err)
		}
		if v, ok, err := c.Recv(cancelled); err != nil || !ok || v.Int() != int64(i) {
			t.Fatalf("recv %d: %v %v %v", i, v, ok, err)
		}
	}
	// To a receiver that already waits on an unbuffered channel, too.
	for i := range 50 {
		u := NewChannelState(0)
		got := make(chan int64, 1)
		go func() { v, _, _ := u.Recv(nil); got <- v.Int() }()
		awaitParkedRecv(t)
		if err := u.Send(IntVal(int64(i)), cancelled); err != nil {
			t.Fatalf("send %d to a waiting receiver: %v", i, err)
		}
		if v := <-got; v != int64(i) {
			t.Fatalf("got %d, want %d", v, i)
		}
	}
}

// A send without room still ends on cancel, and on a closed channel as before.
func TestSendWithoutRoomEndsOnCancel(t *testing.T) {
	cancelled := make(chan struct{})
	close(cancelled)
	c := NewChannelState(1)
	if err := c.Send(IntVal(1), nil); err != nil {
		t.Fatal(err)
	}
	var re *RuntimeError
	if err := c.Send(IntVal(2), cancelled); !errors.As(err, &re) || re.Kind != "cancelled" {
		t.Fatalf("full channel: got %v, want kind cancelled", err)
	}
	c.CloseOnce()
	if err := c.Send(IntVal(3), cancelled); !errors.Is(err, ErrChannelClosed) {
		t.Fatalf("closed channel: got %v", err)
	}
}
