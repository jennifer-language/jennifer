// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// pos renders a source position as file:line:col.
func (p posKey) pos() string {
	return fmt.Sprintf("%s:%d:%d", p.file, p.line, p.col)
}

// Trace writes the Chrome Trace Event Format stream (consumed by
// chrome://tracing and https://www.speedscope.app/). Each recorded method
// call becomes a complete ("X") event; the post-order start/end spans nest
// into a flame chart. The events are written one by one, so a long timeline
// takes no memory beyond its own; calls it lacks (DroppedCalls) are counted in
// the document's otherData. Only valid for the statement profile - allocation
// events have no timeline to hang off, so the CLI rejects --allocs --format=trace.
func (c *Collector) Trace(w io.Writer) error {
	type args struct {
		Pos string `json:"pos"`
	}
	type event struct {
		Name string  `json:"name"`
		Ph   string  `json:"ph"`
		Ts   float64 `json:"ts"`  // microseconds since start
		Dur  float64 `json:"dur"` // microseconds
		Pid  int     `json:"pid"`
		Tid  int     `json:"tid"`
		Args args    `json:"args"`
	}
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw) // ends each event with a newline
	bw.WriteString("{\"traceEvents\":[\n")
	for i, ce := range c.callsSnapshot() {
		if i > 0 {
			bw.WriteByte(',')
		}
		err := enc.Encode(event{
			Name: ce.name,
			Ph:   "X",
			Ts:   float64(ce.start.Nanoseconds()) / 1000.0,
			Dur:  float64((ce.end - ce.start).Nanoseconds()) / 1000.0,
			Pid:  1,
			Tid:  ce.track + 1, // the main task is track 1
			Args: args{Pos: posKey{ce.file, ce.line, ce.col}.pos()},
		})
		if err != nil {
			return err
		}
	}
	bw.WriteString("],\"displayTimeUnit\":\"ms\"")
	if n := c.DroppedCalls(); n > 0 {
		fmt.Fprintf(bw, ",\"otherData\":{\"droppedCalls\":%d}", n)
	}
	bw.WriteString("}\n")
	return bw.Flush()
}

// sizeStr renders a byte count compactly in binary units: 512 B, 11.0 KiB,
// 1.8 MiB.
func sizeStr(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1024*1024*1024))
	}
}

// dur formats a duration compactly; the zero value prints as "0s".
func dur(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	return d.String()
}
