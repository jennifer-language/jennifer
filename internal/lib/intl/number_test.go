// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package intllib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

func formatNum(t *testing.T, locale string, v runtime.Value, digits int64) string {
	t.Helper()
	out, err := formatNumberFn(noCtx, []runtime.Value{
		runtime.StringVal(locale), v, runtime.IntVal(digits)})
	if err != nil {
		t.Fatalf("formatNumber(%q, %s, %d): %v", locale, v.Display(), digits, err)
	}
	return out.Str()
}

// TestFormatNumberLocales checks each kind of rule against CLDR's own output:
// separators, the Swiss apostrophe, French narrow no-break spaces, Indian 3;2
// grouping, minimum grouping digits and the Unicode minus sign.
func TestFormatNumberLocales(t *testing.T) {
	big := runtime.FloatVal(1234567.891)
	cases := []struct {
		locale string
		v      runtime.Value
		digits int64
		want   string
	}{
		{"en", big, 2, "1,234,567.89"},
		{"en-US", big, 2, "1,234,567.89"},
		{"de", big, 2, "1.234.567,89"},
		{"de-DE", big, 2, "1.234.567,89"},
		{"de-AT", big, 2, "1 234 567,89"},
		{"de-CH", big, 2, "1’234’567.89"},
		{"fr", big, 2, "1 234 567,89"},
		{"fr-CA", big, 2, "1 234 567,89"},
		{"en-IN", runtime.IntVal(123456789), 0, "12,34,56,789"},
		{"hi", runtime.IntVal(1000), 0, "1,000"},
		{"es", runtime.IntVal(1234), 0, "1234"},
		{"es", runtime.IntVal(12345), 0, "12.345"},
		{"pl", runtime.IntVal(1234), 0, "1234"},
		{"pt-PT", runtime.IntVal(12345), 0, "12 345"},
		{"sv", runtime.IntVal(-1234), 0, "−1 234"},
		{"de", runtime.IntVal(-5), 2, "-5,00"},
		{"en", runtime.IntVal(999), 0, "999"},
		{"de_ch", runtime.IntVal(1000), 0, "1’1000"[:0] + "1’000"},
	}
	for _, c := range cases {
		if got := formatNum(t, c.locale, c.v, c.digits); got != c.want {
			t.Errorf("formatNumber(%q, %s, %d) = %q, want %q", c.locale, c.v.Display(), c.digits, got, c.want)
		}
	}
}

// TestFormatNumberRoundsHalfEven: ties go to the even digit, as ICU does, and a
// value that rounds to zero has no minus sign.
func TestFormatNumberRoundsHalfEven(t *testing.T) {
	cases := []struct {
		v      runtime.Value
		digits int64
		want   string
	}{
		{runtime.FloatVal(2.5), 0, "2"},
		{runtime.FloatVal(3.5), 0, "4"},
		{runtime.FloatVal(0.125), 2, "0.12"},
		{runtime.FloatVal(0.135), 2, "0.14"},
		{runtime.FloatVal(-0.004), 2, "0.00"},
		{runtime.FloatVal(999.996), 2, "1,000.00"},
		{runtime.IntVal(7), 3, "7.000"},
		{runtime.FloatVal(0.1), 20, "0.10000000000000000000"},
	}
	for _, c := range cases {
		if got := formatNum(t, "en", c.v, c.digits); got != c.want {
			t.Errorf("formatNumber(en, %s, %d) = %q, want %q", c.v.Display(), c.digits, got, c.want)
		}
	}
}

// TestFormatNumberErrors: an unknown language, a malformed locale, bad digits
// or a value that is no number throw; a regional locale falls back to its
// language.
func TestFormatNumberErrors(t *testing.T) {
	if got := formatNum(t, "de-BE", runtime.IntVal(1234), 0); got != "1.234" {
		t.Errorf("de-BE should fall back to de, got %q", got)
	}
	bad := [][]runtime.Value{
		{runtime.StringVal("xx"), runtime.IntVal(1), runtime.IntVal(0)},
		{runtime.StringVal(""), runtime.IntVal(1), runtime.IntVal(0)},
		{runtime.StringVal("de-"), runtime.IntVal(1), runtime.IntVal(0)},
		{runtime.StringVal("de.CH"), runtime.IntVal(1), runtime.IntVal(0)},
		{runtime.StringVal("en"), runtime.IntVal(1), runtime.IntVal(-1)},
		{runtime.StringVal("en"), runtime.IntVal(1), runtime.IntVal(21)},
		{runtime.StringVal("en"), runtime.StringVal("12"), runtime.IntVal(0)},
		{runtime.StringVal("en"), runtime.IntVal(1)},
	}
	for _, args := range bad {
		_, err := formatNumberFn(noCtx, args)
		if err == nil || !strings.Contains(err.Error(), "intl.formatNumber") {
			t.Errorf("formatNumber(%v) = %v, want an intl.formatNumber error", args, err)
		}
	}
}
