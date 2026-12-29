// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package kv

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// fileVersion identifies the content of a store file: whether it exists and the
// SHA-256 of its bytes (the rule `flatdb.save` uses). The zero value is "no
// file".
type fileVersion struct {
	exists bool
	sum    [sha256.Size]byte
}

func versionOf(data []byte) fileVersion {
	return fileVersion{exists: true, sum: sha256.Sum256(data)}
}

// currentVersion reads the version of the file at path now.
func currentVersion(path string) (fileVersion, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fileVersion{}, nil
		}
		return fileVersion{}, err
	}
	defer f.Close()
	// A store file is at most maxFileBytes, so whatever is longer is another
	// file already by the bytes hashed here.
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, limits.LimitPlusOne(maxFileBytes))); err != nil {
		return fileVersion{}, err
	}
	return fileVersion{exists: true, sum: [sha256.Size]byte(h.Sum(nil))}, nil
}

// Write-lock timing: the lock is held only for a read, a hash and a rename, so a
// holder older than lockStale crashed there; a waiter outlasts that.
var (
	lockWait  = 15 * time.Second
	lockStale = 10 * time.Second
	lockPoll  = 5 * time.Millisecond
)

var lockSeq atomic.Int64

// commitLocked renames the staged temp file over s.path if the file is still the
// version this store last read or wrote, under the store's write lock
// (`<path>.lock`), so no other writer can replace it between the check and the
// rename. A changed, created or deleted file is refused with kind "kv" and left
// as it is. The caller holds s.mu and removes tmp on error.
func (s *store) commitLocked(tmp string) error {
	lp := s.path + ".lock"
	release, held, err := acquireLock(lp)
	if err != nil {
		return err
	}
	defer release()
	if testHookLocked != nil {
		testHookLocked(lp)
	}
	now := s.onDisk
	if !s.sameFile() {
		if now, err = currentVersion(s.path); err != nil {
			return err
		}
	}
	if now != s.onDisk {
		what := "changed"
		switch {
		case !now.exists:
			what = "was deleted"
		case !s.onDisk.exists:
			what = "was created"
		}
		return dataerr.New("kv", "%s %s since this store last read or wrote it (another writer); not written, close every handle and reopen to continue from its content", s.path, what)
	}
	// A writer that judged this lock stale (held past lockStale) may have
	// broken it and another may hold it now: then this one steps back.
	if !held() {
		return dataerr.New("kv", "%s: the write lock was broken by another writer while this one held it; not written, close every handle and reopen to continue", s.path)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	// Still under the lock, so it is this store's file. Without the stat the next
	// write reads the file back.
	s.onDiskInfo, _ = os.Stat(s.path)
	return nil
}

// sameFile reports whether the file at s.path is the one this store last read or
// wrote, going by its identity, size and modification time; then its content need
// not be read back. Every other kv writer replaces the file, which changes its
// identity. A time without a fraction may come from a file system that keeps
// whole seconds, too coarse to tell two writes apart: that is false.
func (s *store) sameFile() bool {
	if s.onDiskInfo == nil || s.onDiskInfo.ModTime().Nanosecond() == 0 {
		return false
	}
	fi, err := os.Stat(s.path)
	return err == nil && os.SameFile(fi, s.onDiskInfo) && fi.Size() == s.onDiskInfo.Size() &&
		fi.ModTime().Equal(s.onDiskInfo.ModTime())
}

// testHookLocked, when set by a test, runs once the write lock is taken.
var testHookLocked func(lp string)

// acquireLock creates the lock file exclusively, holding "<id> <unix seconds>",
// and returns a release that removes it while it still holds that id, and a
// held that reports whether it still does. A lock older than lockStale is
// broken; one held past lockWait is a "timeout" error.
func acquireLock(lp string) (release func(), held func() bool, err error) {
	id := fmt.Sprintf("%d.%d.%d %d", os.Getpid(), time.Now().UnixNano(), lockSeq.Add(1), time.Now().Unix())
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(lp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, werr := f.WriteString(id)
			cerr := f.Close()
			if werr == nil {
				werr = cerr
			}
			if werr != nil {
				_ = os.Remove(lp)
				return nil, nil, werr
			}
			held := func() bool {
				b, rerr := os.ReadFile(lp)
				return rerr == nil && string(b) == id
			}
			return func() {
				if held() {
					_ = os.Remove(lp)
				}
			}, held, nil
		}
		if !os.IsExist(err) {
			return nil, nil, err
		}
		breakStale(lp)
		if time.Now().After(deadline) {
			return nil, nil, dataerr.New("timeout", "%s: the write lock is still held after %s", lp, lockWait)
		}
		time.Sleep(lockPoll)
	}
}

// breakStale removes the lock at lp if its holder is older than lockStale. The
// lock is first renamed to a unique scratch name, so two breakers never both act
// on one file; if the moved lock turns out not to be the stale one observed (a
// new holder took it meanwhile), it is put back with an exclusive create. When
// a third writer created the lock in that window the put-back fails and the
// moved holder has lost its lock: its held check before the rename sees that
// and it writes nothing, so only the new holder proceeds.
func breakStale(lp string) {
	holder, err := os.ReadFile(lp)
	if err != nil || !lockIsStale(lp, string(holder)) {
		return
	}
	scratch := fmt.Sprintf("%s.stale.%d.%d", lp, os.Getpid(), lockSeq.Add(1))
	if os.Rename(lp, scratch) != nil {
		return
	}
	moved, _ := os.ReadFile(scratch)
	if string(moved) != string(holder) {
		if f, ferr := os.OpenFile(lp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); ferr == nil {
			_, _ = f.Write(moved)
			_ = f.Close()
		}
	}
	_ = os.Remove(scratch)
}

// lockIsStale reports whether the holder's stamp is more than lockStale away
// from now: older, or ahead, which only a clock set back since (a board without
// a battery clock after a restart) leaves behind. A holder without a readable stamp (a writer that crashed between creating the
// lock and writing its id) ages by the file's mtime.
func lockIsStale(lp, holder string) bool {
	var stamp time.Time
	if sp := strings.LastIndexByte(holder, ' '); sp >= 0 {
		if n, err := strconv.ParseInt(holder[sp+1:], 10, 64); err == nil {
			stamp = time.Unix(n, 0)
		}
	}
	if stamp.IsZero() {
		fi, err := os.Stat(lp)
		if err != nil {
			return false
		}
		stamp = fi.ModTime()
	}
	age := time.Since(stamp)
	return age > lockStale || age < -lockStale
}
