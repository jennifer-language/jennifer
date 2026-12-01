// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import "strings"

// replHistory is a tiny in-memory ring of past REPL submissions. The line
// editor walks it with Up/Down. Persistence to disk is a future feature -
// for now the history lives only for the duration of the session.
//
// Each entry is one input line: a multi-line block accumulated through the
// continuation prompt is stored line by line, since the single-line editor
// cannot redraw a recalled entry that spans rows.
type replHistory struct {
	entries []string
	max     int
}

const defaultHistoryCap = 100

func newReplHistory() *replHistory {
	return &replHistory{max: defaultHistoryCap}
}

// Add appends an entry. Adjacent duplicates are collapsed (a user retrying
// the same statement doesn't bloat the ring). Empty strings are ignored.
// When the ring reaches its cap, the oldest entry is dropped.
func (h *replHistory) Add(entry string) {
	// The editor recalls an entry into one line, so a multi-line submission
	// is stored line by line: recalled whole, its newlines would be drawn
	// over rows the editor does not clear.
	if strings.Contains(entry, "\n") {
		for _, line := range strings.Split(entry, "\n") {
			h.Add(strings.TrimRight(line, "\r"))
		}
		return
	}
	if strings.TrimSpace(entry) == "" {
		return
	}
	if n := len(h.entries); n > 0 && h.entries[n-1] == entry {
		return
	}
	h.entries = append(h.entries, entry)
	if len(h.entries) > h.max {
		h.entries = h.entries[len(h.entries)-h.max:]
	}
}
