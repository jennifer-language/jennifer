// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	addDataKind("decimal", "decimal")
	add("decimal", "-- note: Operands are Decimal, int or decimal string; a float only via `from`. `<` throws (`compare`); `div` is exact or throws. Over 1,000,000 digits (tiny 100,000): \"limit\".")
	add("decimal", `
from(string|int|float) decimal.Decimal -- Returns a decimal.Decimal from a decimal string, an int, or a float by its shortest printed form.
add(decimal.Decimal|int|string, decimal.Decimal|int|string) decimal.Decimal -- Returns the exact sum, with the larger of the two scales.
sub(decimal.Decimal|int|string, decimal.Decimal|int|string) decimal.Decimal -- Returns the exact difference, with the larger of the two scales.
mul(decimal.Decimal|int|string, decimal.Decimal|int|string) decimal.Decimal -- Returns the exact product, whose scale is the sum of the two scales.
div(decimal.Decimal|int|string, decimal.Decimal|int|string) decimal.Decimal -- Returns the exact quotient; throws kind "decimal" when it has no finite decimal form or the divisor is 0.
neg(decimal.Decimal|int|string) decimal.Decimal -- Returns the negated value.
abs(decimal.Decimal|int|string) decimal.Decimal -- Returns the absolute value.
normalize(decimal.Decimal|int|string) decimal.Decimal -- Returns the value with trailing zeros after the point removed.
round(decimal.Decimal|int|string, int, decimal.RoundOptions?) decimal.Decimal -- Returns the value at exactly the given scale, rounded half-even (or by the options' mode) or padded with zeros.
roundWith(decimal.Decimal|int|string, int, decimal.RoundOptions) decimal.Decimal -- Deprecated alias of decimal.round with options (removed in 0.32.0).
divRound(decimal.Decimal|int|string, decimal.Decimal|int|string, int, decimal.RoundOptions?) decimal.Decimal -- Returns the quotient at exactly the given scale, rounded half-even (or by the options' mode); throws for a zero divisor.
divRoundWith(decimal.Decimal|int|string, decimal.Decimal|int|string, int, decimal.RoundOptions) decimal.Decimal -- Deprecated alias of decimal.divRound with options (removed in 0.32.0).
pow(decimal.Decimal|int|string, int) decimal.Decimal -- Returns the value raised to a non-negative int power, exactly.
sum(list of any) decimal.Decimal -- Returns the exact sum of a list of operands, 0 for an empty list.
compare(decimal.Decimal|int|string, decimal.Decimal|int|string) int -- Returns -1, 0 or 1 as the first value is less than, equal to or greater than the second.
sign(decimal.Decimal|int|string) int -- Returns -1, 0 or 1 with the sign of the value.
scale(decimal.Decimal|int|string) int -- Returns the number of digits after the decimal point.
isInteger(decimal.Decimal|int|string) bool -- Reports whether the value has no fractional part (3.000 counts as an integer).
toInt(decimal.Decimal|int|string) int -- Returns the value as an int; throws for a fractional value or one that does not fit.
toFloat(decimal.Decimal|int|string) float -- Returns the nearest float; throws for a value past the float range.
`)
}
