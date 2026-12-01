// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package graphemes

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestUnicodeBreakTest runs every case of GraphemeBreakTest.txt of the table's
// Unicode version: "÷" marks a break, "×" none.
func TestUnicodeBreakTest(t *testing.T) {
	f, err := os.Open("testdata/GraphemeBreakTest.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	header, cases := false, 0
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "GraphemeBreakTest-"+UnicodeVersion) {
			header = true
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var want []string
		var cur strings.Builder
		for _, tok := range strings.Fields(line) {
			switch tok {
			case "÷":
				if cur.Len() > 0 {
					want = append(want, cur.String())
					cur.Reset()
				}
			case "×":
			default:
				cp, err := strconv.ParseUint(tok, 16, 32)
				if err != nil {
					t.Fatalf("bad line %q", line)
				}
				cur.WriteRune(rune(cp))
			}
		}
		s := strings.Join(want, "")
		got := Split(s)
		if strings.Join(got, "|") != strings.Join(want, "|") || len(got) != len(want) {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
		if Count(s) != len(want) {
			t.Errorf("%s: Count %d, want %d", line, Count(s), len(want))
		}
		cases++
	}
	if !header {
		t.Fatalf("testdata is not GraphemeBreakTest-%s", UnicodeVersion)
	}
	if cases < 700 {
		t.Fatalf("only %d cases read", cases)
	}
}

func TestExamples(t *testing.T) {
	for s, want := range map[string]int{
		"":        0,
		"abc":     3,
		"é":      1,
		"👍🏽":      1,
		"🇩🇪🇫🇷":    2,
		"👨‍👩‍👧‍👦": 1,
		"\r\n":    1,
		"한국어":     3,
		"각":     1,
	} {
		if got := Count(s); got != want {
			t.Errorf("Count(%q) = %d, want %d", s, got, want)
		}
	}
}
