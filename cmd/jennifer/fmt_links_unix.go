// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && (!tinygo || tinygo_devtools)

package main

import (
	"os"
	"syscall"
)

// hardLinks returns the file's link count (1 when it cannot tell).
func hardLinks(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

// copyOwner gives the file at path the owner and group of old, if it has
// others.
func copyOwner(old os.FileInfo, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	want, ok1 := old.Sys().(*syscall.Stat_t)
	have, ok2 := info.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 || (want.Uid == have.Uid && want.Gid == have.Gid) {
		return nil
	}
	return os.Chown(path, int(want.Uid), int(want.Gid))
}
