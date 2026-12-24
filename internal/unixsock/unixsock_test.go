// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux

package unixsock

import (
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Of several instances starting at once on a stale socket exactly one gets it,
// and that one is reachable.
func TestConcurrentListenOnStaleSocket(t *testing.T) {
	dir := t.TempDir()
	for round := 0; round < 40; round++ {
		path := filepath.Join(dir, "s")
		stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		stale.SetUnlinkOnClose(false)
		_ = stale.Close()

		var mu sync.Mutex
		var got []net.Listener
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if l, err := Listen(path); err == nil {
					mu.Lock()
					got = append(got, l)
					mu.Unlock()
				}
			}()
		}
		close(start)
		wg.Wait()
		if len(got) != 1 {
			t.Errorf("round %d: %d instances listen", round, len(got))
		} else if c, err := net.Dial("unix", path); err != nil {
			t.Errorf("round %d: the instance that listens is not reachable: %v", round, err)
		} else {
			_ = c.Close()
		}
		for _, l := range got {
			_ = l.Close()
		}
		if t.Failed() {
			return
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("socket file left behind: %v", err)
		}
	}
}
