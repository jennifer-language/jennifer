# `math` - numeric functions and constants

Enable with `use math;`. Arithmetic helpers, trigonometry, hyperbolics,
exponentials and logarithms, combinatorics, the special functions a
probability layer is built on (error, gamma and beta functions and their
regularized incomplete forms), and the constants `math.PI`, `math.E`,
`math.TAU`, `math.MAX_INT` and `math.MIN_INT`. Anything that would produce
`NaN` or `Infinity` in IEEE arithmetic is a positioned, catchable runtime error
instead, so a domain slip
(`math.ln(0)`, `math.asin(2)`) never yields a silent NaN. Every `math` error,
domain, overflow or a wrong argument, is kind `"runtime"` and its message names
the function (`math.sqrt: undefined for negative input -1.0`); the one
exception is `math.powInt`'s negative exponent, kind `"value"`.

```jennifer
use io;
use math;

io.printf("%f\n", math.PI);                    # 3.141592653589793
io.printf("%d\n", math.abs(0 - 42));           # 42
io.printf("%d\n", math.min(3, 7));             # 3
io.printf("%f\n", math.sqrt(2));               # 1.4142135623730951
io.printf("%f\n", math.pow(2, 10));            # 1024.0
io.printf("%d\n", math.powInt(3, 39));         # 4052555153018976267
io.printf("%d\n", math.floor(3.7));            # 3
io.printf("%d\n", math.ceil(3.2));             # 4
io.printf("%d\n", math.round(2.5));            # 3 (half away from zero)
```

## Functions

| Call             | Returns          | Notes                                         |
| ---------------- | ---------------- | --------------------------------------------- |
| `math.abs(x)`    | same type as `x` | \|x\|; int → int, float → float; errors on `math.abs(math.MIN_INT)` (no representable result) |
| `math.min(a, b)` | int or float     | int+int → int; mixed → float                  |
| `math.max(a, b)` | int or float     | same rule as `min`                            |
| `math.sqrt(x)`   | float            | errors on negative input                      |
| `math.pow(x, y)` | float            | errors if the result would be NaN or Infinity |
| `math.powInt(b, e)` | int          | exact `b^e` for int `b` and `e`; `powInt(0, 0)` is `1`; `e < 0` throws `"value"`; a result past `int` throws `"runtime"` (`integer overflow: math.powInt(2, 63)`), as `*` does. For larger results, `decimal.pow`. |
| `math.floor(x)`  | int              | toward `-∞`; accepts int (identity); errors if the result does not fit in a 64-bit int (NaN / Inf / out of range) |
| `math.ceil(x)`   | int              | toward `+∞`; same int-range error as `floor`  |
| `math.round(x)`  | int              | half-away-from-zero (`math.round(2.5)` = `3`); same int-range error as `floor` |

`min`/`max` follow the same numeric-promotion rule as `+`: same-type
arguments return that type; any `float` involved produces a `float`.

## Trigonometry and hyperbolics

Angles are in **radians**. Every function returns a `float`; the inverse
functions error outside their domain (via the strict-NaN rule), and `sinh` /
`cosh` error when they overflow to infinity.

| Call              | Returns | Notes                                              |
| ----------------- | ------- | -------------------------------------------------- |
| `math.sin(x)` / `math.cos(x)` / `math.tan(x)`     | float | Basic trig. |
| `math.asin(x)` / `math.acos(x)`                   | float | Inverse; error outside `[-1, 1]`. |
| `math.atan(x)`                                    | float | Inverse tangent. |
| `math.atan2(y, x)`                                | float | Quadrant-aware arctangent of `y/x`. |
| `math.sinh(x)` / `math.cosh(x)` / `math.tanh(x)`  | float | Hyperbolic; `sinh`/`cosh` error on overflow. |
| `math.asinh(x)`                                   | float | Inverse hyperbolic sine (all reals). |
| `math.acosh(x)`                                   | float | Inverse; error for `x < 1`. |
| `math.atanh(x)`                                   | float | Inverse; error outside `(-1, 1)`. |

## Exponentials and logarithms

| Call             | Returns | Notes                                               |
| ---------------- | ------- | --------------------------------------------------- |
| `math.exp(x)`    | float   | `e^x`; errors on overflow.                          |
| `math.expm1(x)`  | float   | `e^x - 1`, accurate for small `x`.                  |
| `math.ln(x)`     | float   | Natural log; errors for `x <= 0`.                   |
| `math.log10(x)`  | float   | Base-10 log; errors for `x <= 0`.                   |
| `math.log2(x)`   | float   | Base-2 log; errors for `x <= 0`.                    |
| `math.log1p(x)`  | float   | `ln(1 + x)`, accurate for small `x`; errors for `x <= -1`. |
| `math.log(x, base)` | float | Log of `x` to an arbitrary `base`; exact at integer powers of the base (`log(1000, 10)` is `3.0`); errors for non-positive `x` / `base` or `base` 1. |

## Roots, magnitude, and sign

| Call             | Returns          | Notes                                       |
| ---------------- | ---------------- | ------------------------------------------- |
| `math.cbrt(x)`   | float            | Real cube root (handles negative `x`).      |
| `math.hypot(x, y)` | float          | `sqrt(x*x + y*y)` without intermediate overflow. |
| `math.sign(x)`   | same type as `x` | `-1` / `0` / `1` with the sign of `x` (int → int, float → float). |
| `math.trunc(x)`  | int              | Round toward zero; int argument is the identity. |

## Combinatorics

Integer in, integer out; a result past `int64` is a catchable overflow error
(not a silent wrap), consistent with the language's integer arithmetic.

| Call                | Returns | Notes                                            |
| ------------------- | ------- | ------------------------------------------------ |
| `math.factorial(n)` | int     | `n!`; errors on negative `n` or overflow (`n > 20`). |
| `math.comb(n, k)`   | int     | Binomial coefficient `nCr` (exact); `k > n` is `0`; errors negative `n`/`k`. |
| `math.perm(n, k)`   | int     | `k`-permutations of `n` (`nPr`, exact); `k > n` is `0`. |
| `math.gcd(a, b)`    | int     | Greatest common divisor (non-negative; `gcd(0, 0) = 0`). |
| `math.lcm(a, b)`    | int     | Least common multiple (`lcm(x, 0) = 0`); errors on overflow. |

## Special functions

All return a `float`. The error and gamma functions come from Go's standard
library; the **regularized incomplete** gamma and beta (the engine behind every
distribution CDF) use the standard series / continued-fraction algorithms,
with Loader's saddle-point form for the prefactor (no lgamma cancellation at
large parameters). Checked against mpmath: about `1e-14` relative for
parameters up to ~`1e4`; near the mean of a distribution with a parameter
around `1e6` the continued fraction keeps about `1e-12`; beyond about `1e10`
the iteration budget runs out and the call errors. Their results are
clamped to `[0, 1]`, and an argument that drives the series to a non-finite or
non-converged result is a catchable error, not a wrong value or a `NaN`.

| Call                    | Returns | Notes                                        |
| ----------------------- | ------- | -------------------------------------------- |
| `math.erf(x)` / `math.erfc(x)` | float | Error function and its complement (`erf + erfc = 1`). |
| `math.gamma(x)`         | float   | Gamma function Γ(x); errors at the poles (`0`, negative integers) and on overflow. |
| `math.lgamma(x)`        | float   | ln\|Γ(x)\|, for range; errors at the poles. |
| `math.beta(a, b)`       | float   | Beta function B(a, b) = Γ(a)Γ(b) / Γ(a+b); `a, b > 0`. |
| `math.lbeta(a, b)`      | float   | ln B(a, b), the stable log form; `a, b > 0`. |
| `math.regGammaP(a, x)`  | float   | Regularized lower incomplete gamma `P(a, x)` in `[0, 1]` (the gamma / chi-square CDF); `a > 0`, `x >= 0`. |
| `math.regGammaQ(a, x)`  | float   | Upper complement `Q(a, x) = 1 - P(a, x)`.    |
| `math.regBetaI(x, a, b)`| float   | Regularized incomplete beta `I_x(a, b)` in `[0, 1]` (the CDF engine for the beta, Student's t, F, and binomial); `0 <= x <= 1`, `a, b > 0`. |

## Randomness

| Call                    | Returns | Notes                                          |
| ----------------------- | ------- | ---------------------------------------------- |
| `math.rand()`           | float   | uniform in `[0, 1)`                            |
| `math.randInt(lo, hi)`  | int     | uniform in `[lo, hi]` inclusive; errors if `lo > hi` |
| `math.randSeed(n)`      | null    | reseeds the shared source deterministically    |

The library keeps one shared pseudo-random source. It is seeded from OS
entropy at startup, so every run produces a different stream; call
`math.randSeed(n)` for reproducible output (tests, demos, simulations). The same source drives `lists.shuffle`, so one `randSeed`
call makes both deterministic together. (`uuid` and the `password` module draw from the [`crypto`](crypto.md)
library's crypto-grade source instead, so `randSeed` does not affect them.)

The source is **not cryptographically secure**: it is Go's `math/rand`,
seedable and predictable once observed. Don't derive secrets, tokens or keys
from it.

```jennifer
use io;
use math;

math.randSeed(42);                              # reproducible from here on
io.printf("%f\n", math.rand());                 # same value every run
io.printf("%d\n", math.randInt(1, 6));          # die roll, seeded
```

### For secure random numbers, use `crypto`

When the value must be unpredictable (a password, token, nonce, or a
shuffle an adversary must not guess), use the [`crypto`](crypto.md)
library's crypto-grade source. `crypto.randInt(lo, hi)` has the same shape
as `math.randInt` (inclusive `[lo, hi]`) and is unseedable (there is no
`crypto.randSeed`):

```jennifer
use io;
use crypto;

io.printf("%d\n", crypto.randInt(1, 6));        # secure, unbiased die roll
def token as bytes init crypto.randBytes(32);   # 256 bits of secure entropy
```

To keep `math`'s fast, `lists.shuffle`-sharing stream but with an
unguessable seed, draw the seed from `crypto` once at startup:

```jennifer
use math;
use crypto;

# a full-width unpredictable seed from the crypto-grade source
math.randSeed(crypto.randInt(0 - 9223372036854775807, 9223372036854775807));

# math.rand / math.randInt / lists.shuffle now run off an unguessable seed:
# fast and non-reproducible, but still NOT cryptographically secure output.
```

This only makes the *starting point* unpredictable. The stream is still
`math/rand` and becomes predictable once enough output is observed; for
output that must stay secret, use `crypto.randInt` / `crypto.randBytes`
directly.

## Constants

| Name      | Kind  | Value                |
| --------- | ----- | -------------------- |
| `math.PI`  | float | 3.141592653589793... |
| `math.E`   | float | 2.718281828459045... |
| `math.TAU` | float | 6.283185307179586... (`2*PI`, the full-turn constant) |
| `math.MAX_INT` | int | 9223372036854775807, the largest int; an option's "none" (`net.ConnectOptions{timeoutMs: math.MAX_INT}`) |
| `math.MIN_INT` | int | -9223372036854775808, the smallest int |

Constants are referenced through the `math.` prefix; bare `PI` and `E`
are not in scope. With `use math as m;` the alias takes over
(`m.PI`, `m.E`).

## Strictness

The library refuses to produce NaN or Infinity:

| Call | Why it errors |
| --- | --- |
| `math.sqrt(-1)` | undefined for negative input |
| `math.pow(0, -1)` | result would be Infinity |
| `math.pow(-1, 0.5)` | result would be NaN |

There are no `math.NAN` / `math.INF` constants: these are errors at the
boundary, as the language refuses to coerce types silently.

See also: [../user-guide/index.md](../user-guide/index.md), [../technical/interpreter.md](../technical/interpreter.md#builtins-and-libraries), [index.md](index.md).

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Build your own GPT in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/microgpt/) | exp, log, tanh and random weights in a scalar autodiff engine |
