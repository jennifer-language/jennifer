# `password` - password generation, validation, and scoring

Import with `import "password.j" as password;`. Generate passwords against a
policy `Schema`, validate a candidate password against that policy, and estimate
any password's strength in bits of entropy. Pure `.j` over `crypto` /
`strings` / `convert`; runs on both binaries.

> **Security note.** Randomness (character choice and the final shuffle) comes
> from the [`crypto`](../libraries/crypto.md) library's crypto-grade source, so
> a generated password is unpredictable and **safe to mint as a real
> credential**. It is not seedable (crypto randomness has no reproducible
> sequence). Storing passwords for later verification is a separate concern -
> use a memory-hard hash for that, not this generator.

```jennifer
import "password.j" as password;
use io;

def policy as password.Schema init password.Schema{};          # 16 chars, all classes
def pw as string init password.generate($policy);
io.printf("%s  valid=%t  %s\n", $pw,
          password.validate($policy, $pw).valid,
          password.complexity($pw).label);
```

Runnable: [`examples/modules/password_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/password_demo.j).

## The policy schema

| Field | Type | Default | |
| ----- | ---- | ------- | - |
| `minLength` | `int` | 16 | shortest length (also the generated-length floor); below 1 (`0` too) is refused |
| `maxLength` | `int` | 16 | longest length (generation picks in the range) |
| `lower`, `upper`, `digits` | `bool` | `true` | include that class in the alphabet |
| `symbols` | `bool` | `true` | include symbols (from `symbolSet`) |
| `symbolSet` | `string` | `!@#$%^&*()-_=+[]{}\|;:,.<>?/~` | the symbol characters to draw from |
| `minLower`, `minUpper`, `minDigits`, `minSymbols` | `int` | 1 | per-class minimum (generation guarantees, validation requires) |
| `excludeAmbiguous` | `bool` | `false` | drop ambiguous glyphs (`0 O o 1 l I \|`) from generation |

`password.Schema{}` is the strong default: 16 chars, all four classes, min 1
of each; a literal names only what differs
(`password.Schema{minLength: 12, maxLength: 20}`). `password.schema()` returns
`password.Schema{}`; it is deprecated and removed in 0.32.0.

Or start from `password.Schema{}` and apply the copy-on-write modifiers (each
returns a fresh `Schema`, so they chain):

| Call | Returns | |
| ---- | ------- | - |
| `password.withLength(s, lo, hi)` | `Schema` | set the length range (`lo == hi` for a fixed length) |
| `password.withClasses(s, lo, up, dig, sym)` | `Schema` | enable/disable each class (bools) |
| `password.withMinimums(s, lo, up, dig, sym)` | `Schema` | set the per-class minimum counts |
| `password.withSymbolSet(s, chars)` | `Schema` | replace the symbol pool |
| `password.withoutAmbiguous(s)` | `Schema` | exclude ambiguous glyphs from generation |

A **disabled class is authoritative over a leftover minimum**: `withClasses(s,
true, true, true, false)` on the default (which sets `minSymbols` to 1) produces
no symbols and requires none - the enable bool wins.

## Generate

```jennifer
import "password.j" as password;

def policy as password.Schema init password.withLength(password.Schema{}, 12, 20);
def pw as string init password.generate($policy);
```

Picks a length in `[minLength, maxLength]`, lays down the per-class minimums,
fills the rest from the enabled alphabet, and shuffles. Throws
`Error{kind: "password"}` for an infeasible schema - no classes enabled, an
empty required pool, `minLength > maxLength`, a `maxLength` over 4096, or
minimums that alone or together exceed `maxLength`.
`withLength` (and `generate` / `validate` for a hand-built schema) throws the same
error for a `minLength` below 1, and `withMinimums` for a negative minimum: an
invalid policy is refused, never clamped.

## Validate

```jennifer
import "password.j" as password;

def policy as password.Schema init password.Schema{};
def report as password.Report init password.validate($policy, "correct horse");
# Report { valid as bool, reasons as list of string }
```

Checks the **length bounds** and each **per-class minimum**, returning `valid`
plus a list of the failed rules (empty when valid). It checks minimums, not a
whitelist: a password is not rejected for containing characters outside the
schema's alphabet (which is how real password policies read). Disabled classes
impose no minimum.

## Complexity

```jennifer
import "password.j" as password;

def strength as password.Strength init password.complexity("correct horse");
# Strength { length, classes, poolSize, entropy as float, label }
```

Estimates strength independent of any schema. The **alphabet size** is the sum
of the class sizes present (lowercase / uppercase 26 each, digits 10, symbols
the default-set size of 28), and **entropy** is `length * log2(poolSize)` bits.
The `label` bands the entropy:

| Entropy (bits) | Label |
| -------------- | ----- |
| `< 28`         | very weak |
| `28 - 35`      | weak |
| `36 - 59`      | reasonable |
| `60 - 127`     | strong |
| `>= 128`       | very strong |

Entropy is a **ceiling on guessing difficulty given the character set**, not a
measure of memorability or dictionary resistance: `password` scores as
"reasonable" by length yet is trivially guessed. Treat the score as "how big is
the brute-force space," not "is this a good password."

## Scope

- **Crypto-grade randomness** from the `crypto` library (see the security note).
- **Complexity is character-set entropy**, with no dictionary, keyboard-walk, or
  repeated-character analysis, so a common word can score "reasonable".
- **Rune-based length**: `len` counts runes, so multi-byte characters count as
  one, consistent with the rest of the language.

## See also

- [crypto.md](../libraries/crypto.md) - the crypto-grade random source behind
  password generation.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | a password policy for API users |

## API reference

Every exported function, struct and constant of `password`, with its signature, generated
from the module's doc comments: [the `password` API reference](../api/password.md).
