// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package decimallib

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/limits"
)

// dec is an exact decimal: the value coef * 10^-scale, scale >= 0. It is
// immutable once built (copies of a decimal.Decimal handle share it), so every
// operation allocates its result.
type dec struct {
	coef  *big.Int
	scale int
}

// maxDigits (maxdigits_std.go / maxdigits_tiny.go) bounds the digits a value
// may carry (coefficient digits and scale alike), so a pow or a parsed
// exponent cannot allocate without bound. parse and every result enforce the
// same exact count, so every value's toString parses back.

// maxExpZeros bounds the zeros an exponent may write out in a parsed string.
// maxDigits alone let 8 bytes of input ("1e999999") build a 415 KB
// coefficient, so a short list of strings cost seconds and gigabytes; digits
// that are spelled out cost their sender as much as they cost the reader. A
// float's exponent (up to 324) is far below it.
const maxExpZeros = 10000

// maxBits is a coefficient size past maxDigits: 2^maxBits > 10^maxDigits
// (log2(10) ~ 3.32193 < 3.3220), so a coefficient of more than maxBits bits
// has more than maxDigits digits. safeBits is one within it: 2^safeBits <
// 10^maxDigits. Only a coefficient in between is compared with 10^maxDigits.
const (
	maxBits  = maxDigits * 33220 / 10000
	safeBits = maxDigits * 33219 / 10000
)

// digitBound is 10^maxDigits, built on first use (about 415 KB at 1,000,000
// digits).
var digitBound = sync.OnceValue(func() *big.Int {
	return new(big.Int).Exp(bigTen, big.NewInt(maxDigits), nil)
})

// tooManyDigits reports whether |c| has more than maxDigits decimal digits.
func tooManyDigits(c *big.Int) bool {
	switch n := c.BitLen(); {
	case n <= safeBits:
		return false
	case n > maxBits:
		return true
	}
	return c.CmpAbs(digitBound()) >= 0
}

var (
	errLimit = errors.New("limit")
	// errExponent is a parsed exponent past maxExpZeros.
	errExponent = fmt.Errorf("exponent: %w", errLimit)
)

var (
	bigOne  = big.NewInt(1)
	bigTwo  = big.NewInt(2)
	bigFive = big.NewInt(5)
	bigTen  = big.NewInt(10)
	// powers caches 10^0 .. 10^63, the scales everyday money arithmetic uses.
	powers = func() []*big.Int {
		out := make([]*big.Int, 64)
		p := big.NewInt(1)
		for i := range out {
			out[i] = new(big.Int).Set(p)
			p.Mul(p, bigTen)
		}
		return out
	}()
)

// lastPower is the power of ten above the table that pow10 built last, so
// repeated arithmetic at one scale builds it once.
var lastPower atomic.Pointer[power]

type power struct {
	n int
	v *big.Int
}

// pow10 returns 10^n; callers must not modify the result.
func pow10(n int) *big.Int {
	if n < len(powers) {
		return powers[n]
	}
	if p := lastPower.Load(); p != nil && p.n == n {
		return p.v
	}
	v := new(big.Int).Exp(bigTen, big.NewInt(int64(n)), nil)
	lastPower.Store(&power{n: n, v: v})
	return v
}

// checked refuses a result past maxDigits.
func checked(d dec) (dec, error) {
	if d.scale > maxDigits || tooManyDigits(d.coef) {
		return dec{}, errLimit
	}
	return d, nil
}

func fromInt(n int64) dec {
	return dec{coef: big.NewInt(n), scale: 0}
}

// parse reads [+-]digits[.digits][e[+-]digits], or [+-].digits[...]. No spaces,
// separators, NaN or infinities.
func parse(s string) (dec, error) {
	bad := func() error { return fmt.Errorf("%s is not a decimal number", limits.Quote(s)) }
	in := s
	neg := false
	if in != "" && (in[0] == '+' || in[0] == '-') {
		neg = in[0] == '-'
		in = in[1:]
	}
	mant, exp := in, ""
	if i := strings.IndexAny(in, "eE"); i >= 0 {
		mant, exp = in[:i], in[i+1:]
		if exp == "" {
			return dec{}, bad()
		}
	}
	intPart, frac := mant, ""
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		intPart, frac = mant[:i], mant[i+1:]
	}
	if intPart == "" && frac == "" {
		return dec{}, bad()
	}
	for _, part := range []string{intPart, frac} {
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return dec{}, bad()
			}
		}
	}
	e := 0
	if exp != "" {
		// ParseInt at 64 bits, not Atoi: on a 32-bit int an exponent past
		// 2^31 would fail to parse ("bad") instead of reaching the cap.
		// A well-formed exponent past int64 is ErrRange, a limit too.
		n, err := strconv.ParseInt(exp, 10, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return dec{}, bad()
		}
		if n > maxDigits || n < -maxDigits {
			return dec{}, errExponent
		}
		e = int(n)
	}
	// Leading zeros carry no digits: toString writes "0.00123" for a value
	// whose coefficient has 3, and a scale of maxDigits gives maxDigits + 1
	// digit characters.
	digits := strings.TrimLeft(intPart+frac, "0")
	if len(digits) > maxDigits {
		return dec{}, errLimit
	}
	// The zeros the exponent adds after the last digit, or between the point
	// and the first one ("1e-9999" costs nothing yet, but every sum with it
	// and its toString write them out). A zero has none of the first kind.
	if digits != "" && e-len(frac) > maxExpZeros || -e-len(intPart) > maxExpZeros {
		return dec{}, errExponent
	}
	coef := scanDigits(digits)
	if neg {
		coef.Neg(coef)
	}
	scale := len(frac) - e
	if scale < 0 {
		// The exponent appends -scale zeros to the coefficient's digits.
		if digits != "" {
			if len(digits)-scale > maxDigits {
				return dec{}, errLimit
			}
			coef.Mul(coef, pow10(-scale))
		}
		scale = 0
	}
	return checked(dec{coef: coef, scale: scale})
}

// scanChunk is the digit count up to which scanDigits hands a string to
// big.Int.SetString directly.
const scanChunk = 2048

// scanDigits converts a string of ASCII digits (already validated, may be
// empty or have leading zeros) to its value. big.Int.SetString takes time
// quadratic in the length (2.8 s for 1,000,000 digits), so a long string is
// split in two, each half scanned the same way, and joined with one multiply
// by a power of ten: hi * 10^k + lo. The low half is scanChunk * 2^j digits,
// so the halves at one depth share their power, squared up from 10^scanChunk.
func scanDigits(s string) *big.Int {
	if len(s) <= scanChunk {
		z := new(big.Int)
		if s != "" {
			z.SetString(s, 10)
		}
		return z
	}
	pows := []*big.Int{new(big.Int).Exp(bigTen, big.NewInt(scanChunk), nil)}
	for k := scanChunk * 2; k < len(s); k *= 2 {
		last := pows[len(pows)-1]
		pows = append(pows, new(big.Int).Mul(last, last))
	}
	return scanSplit(s, pows)
}

// scanSplit scans s, which is longer than scanChunk; pows[j] is
// 10^(scanChunk * 2^j) for every chunk size below len(s).
func scanSplit(s string, pows []*big.Int) *big.Int {
	if len(s) <= scanChunk {
		z, _ := new(big.Int).SetString(s, 10)
		return z
	}
	j, k := 0, scanChunk
	for k*2 < len(s) {
		j, k = j+1, k*2
	}
	hi := scanSplit(s[:len(s)-k], pows)
	lo := scanSplit(s[len(s)-k:], pows)
	hi.Mul(hi, pows[j])
	return hi.Add(hi, lo)
}

// fromFloat takes a float through its shortest round-trip decimal form, so
// 0.1 becomes 0.1 rather than the binary value's full expansion.
func fromFloat(f float64) (dec, error) {
	return parse(strconv.FormatFloat(f, 'g', -1, 64))
}

// String renders plain notation: the scale's digits after the point, never an
// exponent.
func (d dec) String() string {
	digits := new(big.Int).Abs(d.coef).String()
	if d.scale > 0 {
		if len(digits) <= d.scale {
			digits = strings.Repeat("0", d.scale-len(digits)+1) + digits
		}
		cut := len(digits) - d.scale
		digits = digits[:cut] + "." + digits[cut:]
	}
	if d.coef.Sign() < 0 {
		return "-" + digits
	}
	return digits
}

// align returns both coefficients at the larger scale.
func align(a, b dec) (*big.Int, *big.Int, int) {
	switch {
	case a.scale == b.scale:
		return a.coef, b.coef, a.scale
	case a.scale < b.scale:
		return new(big.Int).Mul(a.coef, pow10(b.scale-a.scale)), b.coef, b.scale
	default:
		return a.coef, new(big.Int).Mul(b.coef, pow10(a.scale-b.scale)), a.scale
	}
}

func add(a, b dec) (dec, error) {
	x, y, s := align(a, b)
	return checked(dec{coef: new(big.Int).Add(x, y), scale: s})
}

func sub(a, b dec) (dec, error) {
	x, y, s := align(a, b)
	return checked(dec{coef: new(big.Int).Sub(x, y), scale: s})
}

func mul(a, b dec) (dec, error) {
	if a.scale+b.scale > maxDigits || a.coef.BitLen()+b.coef.BitLen() > maxBits+1 {
		return dec{}, errLimit
	}
	return checked(dec{coef: new(big.Int).Mul(a.coef, b.coef), scale: a.scale + b.scale})
}

// cmp compares by sign, then by magnitude, and aligns the scales only when
// the magnitudes are too close to tell.
func cmp(a, b dec) int {
	sa, sb := a.coef.Sign(), b.coef.Sign()
	if sa != sb || sa == 0 {
		return min(max(sa-sb, -1), 1)
	}
	if a.scale != b.scale {
		loA, hiA := a.magnitude()
		loB, hiB := b.magnitude()
		switch {
		case loA >= hiB:
			return sa
		case hiA <= loB:
			return -sa
		}
	}
	x, y, _ := align(a, b)
	return x.Cmp(y)
}

// magnitude bounds the decimal exponent of a value other than 0:
// 10^lo <= |d| < 10^hi.
func (d dec) magnitude() (lo, hi int) {
	// 2^(n-1) <= |coef| < 2^n, and 0.30102 < log10(2) < 0.30103.
	n := int64(d.coef.BitLen())
	return int((n-1)*30102/100000) - d.scale, int(n*30103/100000) + 1 - d.scale
}

// residuePrime is the modulus of residue, a random prime of 62 bits: chosen
// per process, so input cannot be built to collide.
var residuePrime = sync.OnceValue(func() *big.Int {
	for {
		p := new(big.Int).SetUint64(rand.Uint64()>>2 | 1<<61 | 1)
		if p.ProbablyPrime(20) {
			return p
		}
	}
})

// residue is coef * 10^-scale modulo residuePrime, the same for equal values
// at different scales.
func (d dec) residue() uint64 {
	p := residuePrime()
	r := new(big.Int).Mod(d.coef, p)
	if d.scale > 0 {
		inv := new(big.Int).ModInverse(bigTen, p)
		r.Mul(r, inv.Exp(inv, big.NewInt(int64(d.scale)), p))
		r.Mod(r, p)
	}
	return r.Uint64()
}

// mode is a rounding rule, applied to the discarded remainder of a division.
type mode int

const (
	halfEven mode = iota
	halfUp
	halfDown
	up
	down
	ceiling
	floor
)

var modeNames = map[string]mode{
	"half-even": halfEven,
	"half-up":   halfUp,
	"half-down": halfDown,
	"up":        up,
	"down":      down,
	"ceiling":   ceiling,
	"floor":     floor,
}

const modeList = `"half-even", "half-up", "half-down", "up", "down", "ceiling", "floor"`

// roundQuo returns num / den rounded to an integer by the mode. den != 0.
func roundQuo(num, den *big.Int, m mode) *big.Int {
	q, r := new(big.Int).QuoRem(num, den, new(big.Int))
	if r.Sign() == 0 {
		return q
	}
	// sign of the exact quotient; q rounded toward zero, r has num's sign
	neg := (num.Sign() < 0) != (den.Sign() < 0)
	away := false
	switch m {
	case up:
		away = true
	case down:
	case ceiling:
		away = !neg
	case floor:
		away = neg
	default:
		// compare the discarded part with one half: 2|r| against |den|
		twice := new(big.Int).Mul(new(big.Int).Abs(r), bigTwo)
		c := twice.Cmp(new(big.Int).Abs(den))
		switch m {
		case halfUp:
			away = c >= 0
		case halfDown:
			away = c > 0
		case halfEven:
			away = c > 0 || (c == 0 && q.Bit(0) == 1)
		}
	}
	if away {
		if neg {
			q.Sub(q, bigOne)
		} else {
			q.Add(q, bigOne)
		}
	}
	return q
}

// roundTo returns d at exactly `scale` decimal places: padded with zeros when
// that adds places, rounded by the mode when it removes them.
func roundTo(d dec, scale int, m mode) (dec, error) {
	if scale > maxDigits {
		return dec{}, errLimit
	}
	if scale >= d.scale {
		return checked(dec{coef: new(big.Int).Mul(d.coef, pow10(scale-d.scale)), scale: scale})
	}
	return checked(dec{coef: roundQuo(d.coef, pow10(d.scale-scale), m), scale: scale})
}

var errDivZero = errors.New("division by zero")

// errInexact means a scale-less division has no finite decimal result.
var errInexact = errors.New("inexact")

// div returns a / b at `scale` places (rounded by the mode), or, with scale <
// 0, exactly: at the scale difference of the operands (a.scale - b.scale, at
// least 0), with more places only when the quotient needs them, as Java's
// BigDecimal and Python's decimal choose.
func div(a, b dec, scale int, m mode) (dec, error) {
	if b.coef.Sign() == 0 {
		return dec{}, errDivZero
	}
	if scale < 0 {
		return divExact(a, b)
	}
	if scale > maxDigits {
		return dec{}, errLimit
	}
	// a / b = (ca / cb) * 10^(sb - sa); at `scale` places the coefficient is
	// ca * 10^(scale + sb - sa) / cb.
	e := scale + b.scale - a.scale
	num, den := new(big.Int).Set(a.coef), new(big.Int).Set(b.coef)
	if e >= 0 {
		num.Mul(num, pow10(e))
	} else {
		den.Mul(den, pow10(-e))
	}
	return checked(dec{coef: roundQuo(num, den, m), scale: scale})
}

// divExact divides when the quotient has a finite decimal expansion: the
// reduced denominator holds only the primes 2 and 5.
func divExact(a, b dec) (dec, error) {
	num, den := new(big.Int).Set(a.coef), new(big.Int).Set(b.coef)
	if den.Sign() < 0 {
		num.Neg(num)
		den.Neg(den)
	}
	// den > 0 here (b != 0). den = 2^twos * 5^fives * rest, and the quotient is
	// finite exactly when rest divides num. (A GCD would be quadratic.)
	twos := int(den.TrailingZeroBits())
	rest := new(big.Int).Rsh(den, uint(twos))
	fives := removeFives(rest, math.MaxInt)
	if rest.Cmp(bigOne) != 0 {
		q, r := new(big.Int).QuoRem(num, rest, new(big.Int))
		if r.Sign() != 0 {
			return dec{}, errInexact
		}
		num = q
	}
	// Cancel the 2s and 5s num shares, so the quotient gets no needless places.
	if num.Sign() == 0 {
		twos, fives = 0, 0
	} else {
		n := min(twos, int(num.TrailingZeroBits()))
		num.Rsh(num, uint(n))
		twos -= n
		fives -= removeFives(num, fives)
	}
	k := max(twos, fives)
	if k+a.scale-b.scale > maxDigits {
		return dec{}, errLimit
	}
	// num / den = num * (10^k / den) / 10^k, with 10^k / den = 2^(k-twos) * 5^(k-fives)
	coef := num.Lsh(num, uint(k-twos))
	if k > fives {
		coef.Mul(coef, new(big.Int).Exp(bigFive, big.NewInt(int64(k-fives)), nil))
	}
	scale := k + a.scale - b.scale
	if scale < 0 {
		coef.Mul(coef, pow10(-scale))
		scale = 0
	}
	return checked(dec{coef: coef, scale: scale})
}

// removeFives divides x (not 0) in place by its largest power of 5, at most
// 5^limit, and returns the exponent: first by 5, 25, 625, ... while each
// divides, then by the same powers in descending order for the remainder of
// the exponent.
func removeFives(x *big.Int, limit int) int {
	pows := []*big.Int{bigFive}
	q, r := new(big.Int), new(big.Int)
	n := 0
	take := func(i int) bool {
		if 1<<i > limit-n {
			return false
		}
		if q.QuoRem(x, pows[i], r); r.Sign() != 0 {
			return false
		}
		x.Set(q)
		n += 1 << i
		return true
	}
	i := 0
	for ; take(i); i++ {
		pows = append(pows, new(big.Int).Mul(pows[i], pows[i]))
	}
	for i--; i >= 0; i-- {
		take(i)
	}
	return n
}

// normalize removes trailing zeros after the point. The zeros are counted on
// the decimal string and removed with one division (one division per zero was
// O(n^2) for a 100,000-digit coefficient).
func normalize(d dec) dec {
	if d.coef.Sign() == 0 {
		return dec{coef: new(big.Int), scale: 0}
	}
	if d.scale == 0 {
		return dec{coef: new(big.Int).Set(d.coef), scale: 0}
	}
	digits := d.coef.String()
	z := 0
	for z < d.scale && digits[len(digits)-1-z] == '0' {
		z++
	}
	c := new(big.Int).Set(d.coef)
	if z > 0 {
		c.Quo(c, pow10(z))
	}
	return dec{coef: c, scale: d.scale - z}
}

// isInteger reports whether the value has no fractional part.
func isInteger(d dec) bool {
	if d.scale == 0 {
		return true
	}
	return new(big.Int).Rem(d.coef, pow10(d.scale)).Sign() == 0
}

// pow raises d to a non-negative integer power exactly.
func pow(d dec, n int) (dec, error) {
	if d.coef.Sign() == 0 || n == 0 {
		if n == 0 {
			return fromInt(1), nil
		}
		return dec{coef: new(big.Int), scale: 0}, nil
	}
	// the result needs about n times the operand's size
	if int64(d.scale)*int64(n) > maxDigits || int64(d.coef.BitLen()-1)*int64(n) > maxBits {
		return dec{}, errLimit
	}
	return checked(dec{
		coef:  new(big.Int).Exp(d.coef, big.NewInt(int64(n)), nil),
		scale: d.scale * n,
	})
}
