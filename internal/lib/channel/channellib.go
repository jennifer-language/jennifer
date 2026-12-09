// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package channellib implements Jennifer's `channel` library: CSP-style channels
// carrying `channel of T` values between goroutines (the counterpart to `spawn` /
// `task`). A channel is a shared handle - copies, including the spawn snapshot,
// refer to the one underlying Go channel - but the VALUES sent through it are
// deep-copied at the send site, so channels carry copies and the
// no-shared-mutable-state guarantee holds. That is why channels, not mutexes /
// atomics, are the coordination primitive: shared locks would violate value
// semantics and stay rejected.
//
// Surface: make / send / recv / close, plus a fan-in select, the bounded
// recvTimeout / selectTimeout, and len / capacity.
//
// The Go package is named channellib so it doesn't collide with the `channel`
// type keyword if anyone imports it by short name.
package channellib

import (
	"errors"
	"fmt"
	"math"
	goruntime "runtime"
	"sync/atomic"
	"time"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "channel"

// Install registers the channel builtins.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "make", makeFn)
	// send keeps its value: on the last use of a method local the call site
	// hands it over, and the copy is skipped. A received value is the
	// channel's only reference, so the receivers' results are owned (M31.11).
	in.RegisterNamespacedConsuming(LibraryName, "send", 1, sendFn)
	in.RegisterNamespacedOwned(LibraryName, "recv", recvFn)
	in.RegisterNamespacedOwned(LibraryName, "recvTimeout", recvTimeoutFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
	in.RegisterNamespacedOwned(LibraryName, "select", selectFn)
	in.RegisterNamespacedOwned(LibraryName, "selectTimeout", selectTimeoutFn)
	in.RegisterNamespaced(LibraryName, "size", sizeFn("channel.size"))
	// Deprecated (M30.49): channel.len; removed in 0.30.0.
	in.RegisterNamespaced(LibraryName, "len", sizeFn("channel.len"))
	in.RegisterNamespaced(LibraryName, "capacity", capacityFn)
}

// extractChannel pulls the *ChannelState out of a KindChannel Value.
func extractChannel(fnName string, v runtime.Value) (*runtime.ChannelState, error) {
	if v.Kind != runtime.KindChannel {
		return nil, fmt.Errorf("%s: argument must be a channel, got %s", fnName, v.Kind)
	}
	if v.Chan() == nil {
		return nil, fmt.Errorf("%s: channel has no state (uninitialized; use channel.make)", fnName)
	}
	return v.Chan(), nil
}

// makeFn: channel.make(capacity) -> a fresh channel. capacity 0 is unbuffered
// (send blocks until a receiver is ready); capacity n buffers up to n values. The
// element type is recorded when the result binds to a `channel of T`.
func makeFn(_ runtime.BuiltinCtx, args []runtime.Value) (retVal runtime.Value, retErr error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("channel.make expects 1 argument (capacity), got %d", len(args))
	}
	if args[0].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("channel.make: capacity must be int, got %s", args[0].Kind)
	}
	capacity := args[0].Int()
	if capacity < 0 {
		return runtime.Null(), fmt.Errorf("channel.make: capacity must be >= 0, got %d", capacity)
	}
	// Cap the buffer a single channel can allocate. A buffered `chan Value`
	// commits its whole buffer eagerly (48 bytes per slot), so an unbounded
	// capacity is a multi-gigabyte allocation that OOM-kills the process before Go
	// even reaches its makechan "size out of range" panic - a fatal, unrecoverable
	// failure. Bounding it here turns that into a catchable error, the same class
	// as limits.MaxRangeElements.
	if capacity > int64(limits.MaxChannelCapacity) {
		return runtime.Null(), limits.Capf("channel.make: capacity %d exceeds the limit of %d", capacity, limits.MaxChannelCapacity)
	}
	// Belt-and-braces: the cap above keeps us well below the makechan panic
	// threshold, but recover any residual makechan panic so an unforeseen edge is
	// still a catchable error rather than an interpreter crash.
	defer func() {
		if r := recover(); r != nil {
			retVal, retErr = runtime.Null(), limits.Capf("channel.make: capacity %d is too large", capacity)
		}
	}()
	return runtime.ChannelVal(runtime.NewChannelState(int(capacity))), nil
}

// sendFn: channel.send(ch, value) -> null. The value is deep-copied in (value
// semantics: the receiver gets its own copy), then sent - blocking per the
// channel's capacity. Sending on a closed channel, or one closed while the send
// waits, is a catchable error; so is task.cancel of the spawn blocked here.
func sendFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("channel.send expects 2 arguments (channel, value), got %d", len(args))
	}
	state, err := extractChannel("channel.send", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	// Validate the value against the channel's declared element type at the send
	// site, so a wrong-typed send fails here rather than deferring to the receiving
	// binding. ElemTyp is nil only for a channel not yet bound to a `channel of T`
	// (a fresh channel.make result), which stays unchecked - like a generic list.
	if et := state.ElemTyp.Load(); et != nil && !args[1].MatchesDeclared(*et) {
		return runtime.Null(), fmt.Errorf("channel.send: value must be %s, got %s", *et, args[1].Kind)
	}
	if state.IsClosed() {
		return runtime.Null(), closedErr("channel.send: send on a closed channel")
	}
	v := args[1]
	if !ctx.Moved(1) {
		v = v.Copy() // the sender keeps its value; the receiver gets its own
	}
	if err := state.Send(v, ctx.Cancel.CancelSignal()); err != nil {
		if errors.Is(err, runtime.ErrChannelClosed) {
			return runtime.Null(), closedErr("channel.send: send on a closed channel")
		}
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

// recvFn: channel.recv(ch) -> T. Blocks until a value is available and returns it.
// On a channel that has been closed AND drained, it throws a catchable "receive on
// a closed channel" error - the drain idiom is `try { while (true) {
// process(channel.recv($ch)); } } catch (e) { }`. task.cancel of the spawn
// blocked here raises "task cancelled".
func recvFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("channel.recv expects 1 argument (channel), got %d", len(args))
	}
	state, err := extractChannel("channel.recv", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	v, ok, err := state.Recv(ctx.Cancel.CancelSignal())
	if err != nil {
		return runtime.Null(), err
	}
	if !ok {
		return runtime.Null(), closedErr("channel.recv: receive on a closed channel")
	}
	return v, nil
}

// closedErr is the error of a send on a closed channel or a receive from a
// closed, drained one: kind "closed", the generic kind of a closed peer, so a
// drain loop tells the end of the stream from a failure by kind.
func closedErr(msg string) error { return runtime.KindedError("closed", msg) }

// maxTimeoutMillis is the largest ms a time.Duration holds.
const maxTimeoutMillis = int64(math.MaxInt64) / int64(time.Millisecond)

// timeoutMillis reads an xTimeout's ms: an int from 0 (poll) to
// maxTimeoutMillis; anything else is a "runtime" error.
func timeoutMillis(fn string, v runtime.Value) (int64, error) {
	if v.Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: ms must be int, got %s", fn, v.Kind)
	}
	if v.Int() < 0 || v.Int() > maxTimeoutMillis {
		return 0, fmt.Errorf("%s: ms must be 0 to %d, got %d", fn, maxTimeoutMillis, v.Int())
	}
	return v.Int(), nil
}

// recvTimeoutFn: channel.recvTimeout(ch, ms) -> T. channel.recv bounded by a
// millisecond deadline: the next value if one arrives within ms, else a
// catchable Error{kind: "timeout"}. No value is taken on a timeout (one that
// arrives later stays for the next receive), so no value is lost to a race.
// ms 0 polls: a waiting value, else the timeout at once. A closed and drained
// channel throws as channel.recv does; task.cancel wakes it like recv.
func recvTimeoutFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("channel.recvTimeout expects 2 arguments (channel, ms), got %d", len(args))
	}
	state, err := extractChannel("channel.recvTimeout", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	ms, err := timeoutMillis("channel.recvTimeout", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	v, ok, timedOut, err := state.RecvTimeout(ctx.Cancel.CancelSignal(), timer.C)
	if err != nil {
		return runtime.Null(), err
	}
	if timedOut {
		return runtime.Null(), runtime.KindedError("timeout", fmt.Sprintf("channel.recvTimeout: timed out after %d ms", ms))
	}
	if !ok {
		return runtime.Null(), closedErr("channel.recvTimeout: receive on a closed channel")
	}
	return v, nil
}

// closeFn: channel.close(ch) -> null. Closes the channel so a draining receiver
// sees the end. Closing an already-closed channel does nothing (M29.46). After
// close, further sends throw kind "closed"; buffered values still receive until
// drained.
func closeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("channel.close expects 1 argument (channel), got %d", len(args))
	}
	state, err := extractChannel("channel.close", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	state.CloseOnce()
	return runtime.Null(), nil
}

// selectFn: channel.select(channels) -> T. A fan-in receive: blocks until any of
// the channels has a value and returns it (the next value from whichever channel
// is ready first). A closed channel is dropped from the wait set; when every
// channel is closed and drained, it throws a catchable "all channels are closed"
// error. Note this returns the received VALUE, not an index (a channel receive is
// destructive, and Jennifer has no multiple-return, so an index-plus-value select
// would need a follow-up shape); it is the merge / fan-in primitive.
func selectFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("channel.select expects 1 argument (list of channel), got %d", len(args))
	}
	states, err := selectList("channel.select", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	v, ok, _, err := selectRecv(states, ctx.Cancel.CancelSignal(), nil)
	if err != nil {
		return runtime.Null(), err
	}
	if ok {
		return v, nil
	}
	return runtime.Null(), closedErr("channel.select: all channels are closed")
}

// selectList reads select's list-of-channel argument (non-empty).
func selectList(fn string, v runtime.Value) ([]*runtime.ChannelState, error) {
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("%s: argument must be a list of channel, got %s", fn, v.Kind)
	}
	states := make([]*runtime.ChannelState, 0, len(v.List()))
	for i, e := range v.List() {
		s, err := extractChannel(fmt.Sprintf("%s: element %d", fn, i), e)
		if err != nil {
			return nil, err
		}
		states = append(states, s)
	}
	if len(states) == 0 {
		return nil, fmt.Errorf("%s: the list is empty (no channels to select on)", fn)
	}
	return states, nil
}

// selectTimeoutFn: channel.selectTimeout(channels, ms) -> T. channel.select
// bounded by a millisecond deadline: the next value from whichever channel is
// ready first, else a catchable Error{kind: "timeout"}. Nothing is taken on a
// timeout. ms 0 polls. Every channel closed and drained throws as select does;
// task.cancel wakes it like select.
func selectTimeoutFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("channel.selectTimeout expects 2 arguments (list of channel, ms), got %d", len(args))
	}
	states, err := selectList("channel.selectTimeout", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	ms, err := timeoutMillis("channel.selectTimeout", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	v, ok, timedOut, err := selectRecv(states, ctx.Cancel.CancelSignal(), timer.C)
	if err != nil {
		return runtime.Null(), err
	}
	if timedOut {
		return runtime.Null(), runtime.KindedError("timeout", fmt.Sprintf("channel.selectTimeout: timed out after %d ms", ms))
	}
	if ok {
		return v, nil
	}
	return runtime.Null(), closedErr("channel.selectTimeout: all channels are closed")
}

// selectStart rotates the channel a select polls first, so a channel that always
// has a value ready cannot starve the ones after it in the list.
var selectStart atomic.Uint32

// selectRecv receives the next value from whichever channel in states is ready
// first, or reports ok=false once every channel is closed and drained (a closed
// channel is dropped from the wait set; the call keeps blocking on the open
// ones). There is no reflect.Select under TinyGo, so it registers one waker with
// every channel BEFORE polling them without blocking - a send or close the poll
// missed then pokes the waker (see interpreter/waitset.go). A sender that has
// poked but not yet parked on an unbuffered channel is not receivable yet;
// HasPendingSend covers that brief window with a short retry instead of a sleep
// on the waker. cancel (nil never fires) aborts the wait with ErrTaskCancelled;
// timeout (nil never fires) ends it with timedOut, having taken nothing. Every
// channel is polled once before the timeout is looked at, so a 0 ms timeout
// still takes a value that is ready.
func selectRecv(states []*runtime.ChannelState, cancel <-chan struct{}, timeout <-chan time.Time) (v runtime.Value, ok, timedOut bool, err error) {
	waker := runtime.NewWaker()
	for _, s := range states {
		s.Subscribe(waker)
	}
	defer func() {
		for _, s := range states {
			s.Unsubscribe(waker)
		}
	}()
	live := append([]*runtime.ChannelState(nil), states...)
	spins := 0
	for len(live) > 0 {
		start := int(selectStart.Add(1) % uint32(len(live)))
		pending := false
		for k := 0; k < len(live); k++ {
			i := (start + k) % len(live)
			v, ok, ready := live[i].TryRecv()
			if !ready {
				pending = pending || live[i].HasPendingSend()
				continue
			}
			if ok {
				return v, true, false, nil
			}
			// Closed and drained: drop it and rescan the rest.
			live = append(live[:i], live[i+1:]...)
			k = -1
			if len(live) == 0 {
				break
			}
			start = 0
		}
		if len(live) == 0 {
			break
		}
		if pending {
			// A sender is between its poke and parking on the channel: yield so it
			// can park, then poll again. Back off to a short sleep if it takes
			// longer than a few yields (it is on another thread).
			select {
			case <-cancel:
				return runtime.Value{}, false, false, runtime.ErrTaskCancelled()
			case <-timeout:
				return runtime.Value{}, false, true, nil
			default:
			}
			spins++
			if spins < 16 {
				goruntime.Gosched()
			} else {
				time.Sleep(50 * time.Microsecond)
			}
			continue
		}
		spins = 0
		select {
		case <-waker:
		case <-cancel:
			return runtime.Value{}, false, false, runtime.ErrTaskCancelled()
		case <-timeout:
			return runtime.Value{}, false, true, nil
		}
	}
	return runtime.Value{}, false, false, nil
}

// sizeFn: channel.size(ch) -> int, the values waiting in the buffer: a
// container's item count is `size`, as heap.size and ringbuffer.size are
// (conventions.md). `channel.len` is the deprecated old name.
func sizeFn(name string) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("%s expects 1 argument (channel), got %d", name, len(args))
		}
		state, err := extractChannel(name, args[0])
		if err != nil {
			return runtime.Null(), err
		}
		return runtime.IntVal(int64(len(state.Ch))), nil
	}
}

// capacityFn: channel.capacity(ch) -> int. The channel's buffer capacity (0 =
// unbuffered).
func capacityFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("channel.capacity expects 1 argument (channel), got %d", len(args))
	}
	state, err := extractChannel("channel.capacity", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(int64(state.Capacity)), nil
}
