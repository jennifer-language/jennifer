// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package interpreter_test

import (
	"bytes"
	"os"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// nullSampler drops every sample.
type nullSampler struct{}

func (nullSampler) RecordSamples([]interpreter.SampleFrame, int64, bool) {}

const sampleBenchSrc = `
func cpu(n as int) as int {
    def total as int init 0;
    def i as int init 0;
    while ($i < $n) {
        $total = $total + $i % 7;
        $i = $i + 1;
    }
    return $total;
}
cpu(200000);
`

func benchSampled(b *testing.B, sampled bool) {
	prog, err := parser.Parse(sampleBenchSrc)
	if err != nil {
		b.Fatal(err)
	}
	var tick atomic.Int64
	b.ResetTimer()
	for k := 0; k < b.N; k++ {
		in := interpreter.New()
		var buf bytes.Buffer
		in.Out = &buf
		if sampled {
			in.SetProfiler(&waitRecorder{}, false, false, false)
			in.SetSampler(nullSampler{}, &tick)
		}
		if err := in.Run(prog); err != nil {
			b.Fatal(err)
		}
	}
}

// The cost of `jennifer profile --sample` on a loop of small statements, the
// worst case for a per-statement cost: compare the two.
func BenchmarkSampleOffLoop(b *testing.B) { benchSampled(b, false) }
func BenchmarkSampleOnLoop(b *testing.B)  { benchSampled(b, true) }

// TestSampleOverheadAlternating measures the sampled run against the plain
// one, alternating to cancel out machine load; opt-in, as timings do not
// belong in CI.
func TestSampleOverheadAlternating(t *testing.T) {
	if testing.Short() || os.Getenv("JENNIFER_SAMPLE_OVERHEAD") == "" {
		t.Skip("set JENNIFER_SAMPLE_OVERHEAD=1 to measure")
	}
	prog, err := parser.Parse(sampleBenchSrc)
	if err != nil {
		t.Fatal(err)
	}
	var tick atomic.Int64
	run := func(sampled bool) time.Duration {
		in := interpreter.New()
		var buf bytes.Buffer
		in.Out = &buf
		if sampled {
			in.SetProfiler(&waitRecorder{}, false, false, false)
			in.SetSampler(nullSampler{}, &tick)
		}
		start := time.Now()
		if err := in.Run(prog); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	var off, on []time.Duration
	for k := 0; k < 60; k++ {
		off = append(off, run(false))
		on = append(on, run(true))
	}
	sort.Slice(off, func(i, j int) bool { return off[i] < off[j] })
	sort.Slice(on, func(i, j int) bool { return on[i] < on[j] })
	t.Logf("off min %v p25 %v med %v; on min %v p25 %v med %v; min ratio %.3f p25 ratio %.3f med ratio %.3f",
		off[0], off[15], off[30], on[0], on[15], on[30],
		float64(on[0])/float64(off[0]), float64(on[15])/float64(off[15]), float64(on[30])/float64(off[30]))
}
