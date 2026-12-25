# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Password generation, validation, and complexity scoring against a policy
 * schema. A `Schema` names the allowed character classes (lowercase, uppercase,
 * digits, symbols), a length range, and per-class minimum counts;
 * `generate(schema)` produces a conforming password, `validate(schema, pw)`
 * reports whether a password meets the policy (and why not), and
 * `complexity(pw)` estimates a password's strength in bits of entropy.
 *
 * Randomness comes from the `crypto` library's crypto-grade source (character
 * choice and the final shuffle), so a generated password is unpredictable and
 * safe to mint as a real credential. Pure `.j` over `crypto` / `strings` /
 * `convert`; runs on both binaries.
 * @module password
 * @example
 * import "password.j" as password;
 * use io;
 * def policy as password.Schema init password.Schema{};
 * def pw as string init password.generate($policy);            # 16 chars, all classes
 * io.printf("%s  valid=%t  %s\n", $pw, password.validate($policy, $pw).valid,
 *           password.complexity($pw).label);
 */
use crypto;
use strings;
use convert;
use math;

# Character-class pools. `SYMBOLS` is the default symbol set; a schema may
# override it. `AMBIGUOUS` lists easily-confused glyphs dropped when a schema
# asks to exclude them.
def const LOWER as string init "abcdefghijklmnopqrstuvwxyz";
def const UPPER as string init "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
def const DIGITS as string init "0123456789";
def const SYMBOLS as string init '!@#$%^&*()-_=+[]{}|;:,.<>?/~';
def const AMBIGUOUS as string init "0Oo1lI|";

# MAX_LENGTH bounds a generated password, so a policy with a huge maxLength
# cannot make generate build a string of that size.
def const MAX_LENGTH as int init 4096;

/**
 * A password policy: allowed classes, a length range, per-class minimum
 * counts, the symbol set, and whether to drop ambiguous glyphs. `Schema{}` is
 * the default: 16 characters, all four classes, at least one of each.
 * @field minLength {int} shortest allowed length (also the generated length floor;
 *   default 16, below 1 is refused)
 * @field maxLength {int} longest allowed length (generation picks in the range;
 *   default 16)
 * @field lower {bool} include lowercase in the generation alphabet
 * @field upper {bool} include uppercase
 * @field digits {bool} include digits
 * @field symbols {bool} include symbols (from `symbolSet`)
 * @field symbolSet {string} the symbol characters to draw from
 * @field minLower {int} minimum lowercase (generation guarantees, validation requires)
 * @field minUpper {int} minimum uppercase
 * @field minDigits {int} minimum digits
 * @field minSymbols {int} minimum symbols
 * @field excludeAmbiguous {bool} drop ambiguous glyphs (0 O o 1 l I |) from generation
 */
export def struct Schema {
    minLength as int init 16,
    maxLength as int init 16,
    lower as bool init true,
    upper as bool init true,
    digits as bool init true,
    symbols as bool init true,
    symbolSet as string init SYMBOLS,
    minLower as int init 1,
    minUpper as int init 1,
    minDigits as int init 1,
    minSymbols as int init 1,
    excludeAmbiguous as bool
};

/**
 * A validation result: whether the password conforms, and a list of the
 * failed rules (empty when valid).
 * @field valid {bool} true when every rule passed
 * @field reasons {list of string} human-readable failed rules
 */
export def struct Report {
    valid as bool,
    reasons as list of string
};

/**
 * An estimated-strength summary of a password.
 * @field length {int} character count
 * @field classes {int} how many of the four classes are present (0-4)
 * @field poolSize {int} the estimated alphabet size (guessing space per char)
 * @field entropy {float} estimated bits of entropy (length * log2(poolSize))
 * @field label {string} a qualitative band: very weak / weak / reasonable / strong / very strong
 */
export def struct Strength {
    length as int,
    classes as int,
    poolSize as int,
    entropy as float,
    label as string
};

func fail(msg as string) {
    throw Error{kind: "password", message: $msg};
}

# checkSchema rejects a policy no password can meaningfully satisfy: a length
# range below 1 or inverted, or a negative class minimum. Run by the builders and
# again by generate / validate, since a Schema can also be built by hand.
func checkSchema(s as Schema) {
    if ($s.minLength < 1) {
        fail("minLength must be at least 1, got {$s.minLength}");
    }
    if ($s.minLength > $s.maxLength) {
        fail("minLength exceeds maxLength");
    }
    if ($s.minLower < 0 or $s.minUpper < 0 or $s.minDigits < 0 or $s.minSymbols < 0) {
        fail("class minimums must not be negative");
    }
    return null;
}

# effMin is a class's effective minimum: the requested minimum when the class
# is enabled, else 0 (a disabled class contributes nothing - the enable bool is
# authoritative over a leftover minimum).
func effMin(enabled as bool, m as int) {
    # A disabled class, or a negative minimum, contributes no requirement - a
    # negative min would otherwise make the corresponding check pass vacuously.
    if ($enabled and $m > 0) {
        return $m;
    }
    return 0;
}

# --- schema construction (exported) -----------------------------------------

/**
 * A strong default policy: exactly 16 characters, all four classes, at least
 * one of each, the default symbol set, ambiguous glyphs allowed: `Schema{}`.
 * @return {Schema} the default policy
 * @deprecated use `password.Schema{}`; removed in 0.32.0
 */
export func schema() as Schema {
    def s as Schema;
    return $s;
}

/**
 * Copy a schema with a new length range (set `lo == hi` for a fixed length).
 * @param s {Schema} the base schema
 * @param lo {int} minimum length
 * @param hi {int} maximum length
 * @return {Schema} a fresh schema
 * @throws {Error} kind "password" if `lo` < 1 or `lo` > `hi`
 */
export func withLength(s as Schema, lo as int, hi as int) as Schema {
    def out as Schema init $s;
    $out.minLength = $lo;
    $out.maxLength = $hi;
    checkSchema($out);
    return $out;
}

/**
 * Copy a schema with new class enables (which classes appear in generation).
 * @param s {Schema} the base schema
 * @param lo {bool} lowercase
 * @param up {bool} uppercase
 * @param dig {bool} digits
 * @param sym {bool} symbols
 * @return {Schema} a fresh schema
 */
export func withClasses(s as Schema, lo as bool, up as bool, dig as bool, sym as bool) as Schema {
    def out as Schema init $s;
    $out.lower = $lo;
    $out.upper = $up;
    $out.digits = $dig;
    $out.symbols = $sym;
    return $out;
}

/**
 * Copy a schema with new per-class minimum counts.
 * @param s {Schema} the base schema
 * @param lo {int} minimum lowercase
 * @param up {int} minimum uppercase
 * @param dig {int} minimum digits
 * @param sym {int} minimum symbols
 * @return {Schema} a fresh schema
 * @throws {Error} kind "password" on a negative minimum
 */
export func withMinimums(s as Schema, lo as int, up as int, dig as int, sym as int) as Schema {
    def out as Schema init $s;
    $out.minLower = $lo;
    $out.minUpper = $up;
    $out.minDigits = $dig;
    $out.minSymbols = $sym;
    checkSchema($out);
    return $out;
}

/**
 * Copy a schema with a replacement symbol set.
 * @param s {Schema} the base schema
 * @param setChars {string} the symbol characters to draw from
 * @return {Schema} a fresh schema
 */
export func withSymbolSet(s as Schema, setChars as string) as Schema {
    def out as Schema init $s;
    $out.symbolSet = $setChars;
    return $out;
}

/**
 * Copy a schema that excludes ambiguous glyphs (0 O o 1 l I |) from generation.
 * @param s {Schema} the base schema
 * @return {Schema} a fresh schema
 */
export func withoutAmbiguous(s as Schema) as Schema {
    def out as Schema init $s;
    $out.excludeAmbiguous = true;
    return $out;
}

# --- character pools (private) ----------------------------------------------

# filterOut returns `s` with every character that appears in `remove` deleted.
# Kept characters collect and join once (per-char `+` is O(N^2)).
func filterOut(s as string, remove as string) {
    def out as list of string init [];
    def cs as list of string init strings.chars($s);
    for (def ch in $cs) {
        if (not strings.contains($remove, $ch)) {
            $out[] = $ch;
        }
    }
    return strings.join($out, "");
}

# classPool returns the (ambiguity-filtered) character pool for one class.
func classPool(s as Schema, which as string) {
    def base as string init "";
    match ($which) {
        when "lower" { $base = LOWER; }
        when "upper" { $base = UPPER; }
        when "digits" { $base = DIGITS; }
        when "symbols" { $base = $s.symbolSet; }
    }
    if ($s.excludeAmbiguous) {
        $base = filterOut($base, AMBIGUOUS);
    }
    return $base;
}

# alphabet returns the union of the enabled classes' pools.
func alphabet(s as Schema) {
    def a as string init "";
    if ($s.lower) {
        $a = $a + classPool($s, "lower");
    }
    if ($s.upper) {
        $a = $a + classPool($s, "upper");
    }
    if ($s.digits) {
        $a = $a + classPool($s, "digits");
    }
    if ($s.symbols) {
        $a = $a + classPool($s, "symbols");
    }
    return $a;
}

# drawRandom returns `n` characters drawn uniformly at random from `pool`
# (empty if the pool is empty). The caller appends the result into its own
# accumulator, so no per-draw copy of the growing list is made.
func drawRandom(pool as string, n as int) {
    def out as list of string;
    if (len($pool) == 0) {
        return $out;
    }
    def chars as list of string init strings.chars($pool);
    def i as int init 0;
    while ($i < $n) {
        $out[] = $chars[crypto.randInt(0, len($chars) - 1)];
        $i = $i + 1;
    }
    return $out;
}

# shuffleChars returns a crypto-grade Fisher-Yates shuffle of `xs` (a fresh
# list; the input is left unchanged). Used instead of `lists.shuffle` (which
# draws from math's non-crypto RNG) so the arrangement of a generated password
# is as unpredictable as its characters.
func shuffleChars(xs as list of string) {
    def out as list of string init $xs;
    def i as int init len($out) - 1;
    while ($i > 0) {
        def j as int init crypto.randInt(0, $i);
        def tmp as string init $out[$i];
        $out[$i] = $out[$j];
        $out[$j] = $tmp;
        $i = $i - 1;
    }
    return $out;
}

# countIn counts how many characters of `pw` appear in `pool`.
func countIn(pool as string, pw as string) {
    def n as int init 0;
    def cs as list of string init strings.chars($pw);
    for (def ch in $cs) {
        if (strings.contains($pool, $ch)) {
            $n = $n + 1;
        }
    }
    return $n;
}

# --- generation (exported) --------------------------------------------------

/**
 * Generate a password conforming to the schema: a length picked in
 * `[minLength, maxLength]`, at least the per-class minimums, the remainder
 * drawn from the enabled alphabet, then shuffled.
 * @param s {Schema} the policy
 * @return {string} a fresh password
 * @throws {Error} kind "password" if the schema is infeasible (no classes, an
 *   empty required pool, minimums that exceed the length) or maxLength is over 4096
 */
export func generate(s as Schema) as string {
    checkSchema($s);
    if ($s.maxLength > MAX_LENGTH) {
        fail("maxLength over {MAX_LENGTH}");
    }
    if (len(alphabet($s)) == 0) {
        fail("schema enables no character classes");
    }
    def minLo as int init effMin($s.lower, $s.minLower);
    def minUp as int init effMin($s.upper, $s.minUpper);
    def minDig as int init effMin($s.digits, $s.minDigits);
    def minSym as int init effMin($s.symbols, $s.minSymbols);
    if ($minSym > 0 and len(classPool($s, "symbols")) == 0) {
        fail("minimum symbols required but the symbol pool is empty");
    }
    # Each minimum is held to maxLength (at most MAX_LENGTH) first, so their sum
    # cannot overflow.
    for (def m in [$minLo, $minUp, $minDig, $minSym]) {
        if ($m > $s.maxLength) {
            fail("class minimum ({$m}) exceeds maxLength ({$s.maxLength})");
        }
    }
    def required as int init $minLo + $minUp + $minDig + $minSym;
    # Reject an infeasible schema up front (deterministically), then draw the
    # target length from the feasible window [max(minLength, required),
    # maxLength]. Drawing from minLength and throwing when the random target
    # happened to fall below `required` made the same schema succeed or throw
    # depending on the draw.
    if ($required > $s.maxLength) {
        fail("class minimums ({$required}) exceed maxLength ({$s.maxLength})");
    }
    def minTarget as int init $s.minLength;
    if ($required > $minTarget) {
        $minTarget = $required;
    }
    def target as int init $minTarget;
    if ($s.maxLength > $minTarget) {
        $target = crypto.randInt($minTarget, $s.maxLength);
    }
    def chars as list of string;
    for (def ch in drawRandom(classPool($s, "lower"), $minLo)) {
        $chars[] = $ch;
    }
    for (def ch in drawRandom(classPool($s, "upper"), $minUp)) {
        $chars[] = $ch;
    }
    for (def ch in drawRandom(classPool($s, "digits"), $minDig)) {
        $chars[] = $ch;
    }
    for (def ch in drawRandom(classPool($s, "symbols"), $minSym)) {
        $chars[] = $ch;
    }
    for (def ch in drawRandom(alphabet($s), $target - $required)) {
        $chars[] = $ch;
    }
    $chars = shuffleChars($chars);
    return strings.join($chars, "");
}

# --- validation (exported) --------------------------------------------------

/**
 * Validate a password against a schema. Checks the length bounds and each
 * per-class minimum; it does not reject characters outside the alphabet (a
 * policy sets minimums, not a whitelist).
 * @param s {Schema} the policy
 * @param pw {string} the password to check
 * @return {Report} `valid` plus the list of failed-rule `reasons`
 * @throws {Error} kind "password" on an invalid schema (see `withLength` /
 *   `withMinimums`)
 */
export func validate(s as Schema, pw as string) as Report {
    checkSchema($s);
    def reasons as list of string;
    def n as int init len($pw);
    if ($n < $s.minLength) {
        $reasons[] = "too short (minimum {$s.minLength})";
    }
    if ($n > $s.maxLength) {
        $reasons[] = "too long (maximum {$s.maxLength})";
    }
    def lo as int init countIn(LOWER, $pw);
    def up as int init countIn(UPPER, $pw);
    def dig as int init countIn(DIGITS, $pw);
    # Count only real symbols, and against THIS schema's set (what generate draws
    # from), not the default SYMBOLS: a schema built with withSymbolSet would
    # otherwise reject its own generated passwords (and accept symbols outside its
    # policy). Counting a fixed set also avoids `n - lo - up - dig` treating a
    # space / newline as a "symbol", so "   " cannot satisfy minSymbols.
    def sym as int init countIn($s.symbolSet, $pw);
    if ($lo < effMin($s.lower, $s.minLower)) {
        $reasons[] = "needs at least {$s.minLower} lowercase";
    }
    if ($up < effMin($s.upper, $s.minUpper)) {
        $reasons[] = "needs at least {$s.minUpper} uppercase";
    }
    if ($dig < effMin($s.digits, $s.minDigits)) {
        $reasons[] = "needs at least {$s.minDigits} digits";
    }
    if ($sym < effMin($s.symbols, $s.minSymbols)) {
        $reasons[] = "needs at least {$s.minSymbols} symbols";
    }
    return Report{valid: (len($reasons) == 0), reasons: $reasons};
}

# --- complexity (exported) --------------------------------------------------

# labelFor maps entropy bits to a qualitative strength band.
func labelFor(bits as float) {
    if ($bits < 28.0) {
        return "very weak";
    }
    if ($bits < 36.0) {
        return "weak";
    }
    if ($bits < 60.0) {
        return "reasonable";
    }
    if ($bits < 128.0) {
        return "strong";
    }
    return "very strong";
}

/**
 * Estimate a password's strength. The alphabet size is the sum of the class
 * sizes present (lower/upper 26 each, digits 10, symbols the default-set
 * size), and entropy is `length * log2(alphabet)` bits.
 * @param pw {string} the password
 * @return {Strength} length, class count, pool size, entropy bits, and a label
 */
export func complexity(pw as string) as Strength {
    def n as int init len($pw);
    def lo as int init countIn(LOWER, $pw);
    def up as int init countIn(UPPER, $pw);
    def dig as int init countIn(DIGITS, $pw);
    def sym as int init $n - $lo - $up - $dig;
    def classes as int init 0;
    def pool as int init 0;
    if ($lo > 0) {
        $classes = $classes + 1;
        $pool = $pool + 26;
    }
    if ($up > 0) {
        $classes = $classes + 1;
        $pool = $pool + 26;
    }
    if ($dig > 0) {
        $classes = $classes + 1;
        $pool = $pool + 10;
    }
    if ($sym > 0) {
        $classes = $classes + 1;
        $pool = $pool + len(SYMBOLS);
    }
    def bits as float init 0.0;
    if ($pool >= 2 and $n > 0) {
        $bits = convert.toFloat($n) * math.log2($pool);
    }
    return Strength{
        length: $n,
        classes: $classes,
        poolSize: $pool,
        entropy: $bits,
        label: labelFor($bits)
    };
}
