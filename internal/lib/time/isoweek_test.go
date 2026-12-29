// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package timelib

import "testing"

func TestIsoWeek(t *testing.T) {
	for _, tc := range []struct{ date, want string }{
		{"2027-01-01", "53 2026 2026-W53 53"}, // a Friday
		{"2026-12-28", "53 2026 2026-W53 53"},
		{"2027-01-04", "1 2027 2027-W01 1"},
		{"2024-12-30", "1 2025 2025-W01 1"}, // the week year is ahead
		{"2024-06-15", "24 2024 2024-W24 24"},
	} {
		got := runProg(t, `
			use io;
			use time;
			def t as time.Time init time.parse("`+tc.date+`", "%Y-%m-%d");
			io.printf("%d %d %s", time.isoWeek($t), time.isoWeekYear($t),
				time.format($t, "%G-W%V %V|pad=0"));`)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.date, got, tc.want)
		}
	}
	// The week is the one at the time's own offset.
	got := runProg(t, `
		use io;
		use time;
		def t as time.Time init time.fromIso("2027-01-03T23:30:00Z");
		io.printf("%d %d", time.isoWeek($t), time.isoWeek(time.inZone($t, time.zone(3600, "CET"))));`)
	if got != "53 1" {
		t.Errorf("offset: got %q", got)
	}
}

func TestIsoWeekCodesAreFormatOnly(t *testing.T) {
	for _, layout := range []string{"%V", "%G"} {
		if _, err := strftimeParse(layout, "2026"); err == nil {
			t.Errorf("parse %q: no error", layout)
		}
	}
}
