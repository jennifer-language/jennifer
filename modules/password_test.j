# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# password_test.j - white-box tests for password.j. Run with:
#
#     jennifer test modules/password_test.j
#
# Everything here is offline: generation is exercised as a property
# (generate(schema) conforms to schema, has the right length, and meets the
# minimums) over many crypto-random draws - the invariant holds every time, so
# no seed is needed (crypto randomness is not seedable); validate and complexity
# are pure. password.j already `use`s crypto / strings / convert / math,
# so the overlay only adds testing.
use testing;

# base is the default policy, `password.Schema{}` to a caller; here the overlay
# makes Schema a local struct, whose literal must name `excludeAmbiguous`.
func base() as Schema {
    def s as Schema;
    return $s;
}

func testComplexityEntropyIsLengthTimesLog2Pool() {
    # "0123": 4 digits over a 10-symbol pool -> 4 * log2(10) bits
    testing.assertEqual(complexity("0123").entropy, 4.0 * math.log2(10));
    # "abcdefgh": 8 lowercase over 26 -> 8 * log2(26)
    testing.assertEqual(complexity("abcdefgh").entropy, 8.0 * math.log2(26));
}

func testDefaultGenerateConforms() {
    def s as Schema;
    def i as int init 0;
    while ($i < 50) {
        def pw as string init generate($s);
        testing.assertEqual(len($pw), 16);
        def r as Report init validate($s, $pw);
        testing.assertTrue($r.valid);
        $i = $i + 1;
    }
}

func testGenerateVariableLengthInRange() {
    def s as Schema init withLength(base(), 12, 20);
    def i as int init 0;
    while ($i < 50) {
        def pw as string init generate($s);
        testing.assertTrue(len($pw) >= 12);
        testing.assertTrue(len($pw) <= 20);
        $i = $i + 1;
    }
}

func testGenerateNoSymbolsHasNoSymbols() {
    # disable symbols; the leftover minSymbols from the default must be ignored
    def s as Schema init withClasses(withLength(base(), 24, 24), true, true, true, false);
    def i as int init 0;
    while ($i < 30) {
        def pw as string init generate($s);
        def c as Strength init complexity($pw);
        # only lower/upper/digit classes -> pool 62, no symbols counted
        testing.assertEqual($c.poolSize, 62);
        $i = $i + 1;
    }
}

func testGenerateExcludeAmbiguous() {
    def s as Schema init withoutAmbiguous(withLength(base(), 40, 40));
    def i as int init 0;
    while ($i < 30) {
        def pw as string init generate($s);
        testing.assertEqual(countIn(AMBIGUOUS, $pw), 0);
        $i = $i + 1;
    }
}

func testGenerateInfeasibleThrows() {
    # minimums (4) exceed the length (2)
    def s as Schema init withLength(base(), 2, 2);
    def threw as bool init false;
    try {
        generate($s);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "password");
    }
    testing.assertTrue($threw);
}

func testValidateTooShortAndMinimums() {
    def s as Schema;
    def r as Report init validate($s, "abc");
    testing.assertTrue(not $r.valid);
    # "abc": too short, plus missing upper/digits/symbols = 4 reasons
    testing.assertEqual(len($r.reasons), 4);
}

func testValidatePassesCompliant() {
    def s as Schema init withLength(base(), 8, 32);
    def r as Report init validate($s, "Abcdef1!");
    testing.assertTrue($r.valid);
    testing.assertEqual(len($r.reasons), 0);
}

func testValidateTooLong() {
    def s as Schema init withLength(base(), 4, 6);
    def r as Report init validate($s, "Abcdefghij1!");
    testing.assertTrue(not $r.valid);
}

func testComplexityClassesAndPool() {
    def c as Strength init complexity("Abc123!@");
    testing.assertEqual($c.length, 8);
    testing.assertEqual($c.classes, 4);
    # 26 + 26 + 10 + len(SYMBOLS)
    testing.assertEqual($c.poolSize, 62 + len(SYMBOLS));
}

func testComplexityBands() {
    testing.assertEqual(complexity("aaaa").label, "very weak");
    testing.assertEqual(complexity("").label, "very weak");
    # 20 chars over the full 90-symbol pool is well past 128 bits
    testing.assertEqual(complexity("Abc123!@Xyz789#$Klm4").label, "very strong");
}

func testComplexityEmptyIsZero() {
    def c as Strength init complexity("");
    testing.assertEqual($c.length, 0);
    testing.assertEqual($c.classes, 0);
    testing.assertEqual($c.poolSize, 0);
    testing.assertEqual($c.entropy, 0.0);
}

# CORRECTNESS: validate() counts symbols against the schema's own symbolSet (what
# generate draws from), not the default SYMBOLS - so a custom symbol set round
# trips: a generated password satisfies its own schema, and symbols inside the set
# are recognised.
func testValidateUsesSchemaSymbolSet() {
    def s as Schema init withSymbolSet(base(), "€§");
    # generate draws symbols from the set; its output must satisfy validate
    def pw as string init generate($s);
    testing.assertTrue(validate($s, $pw).valid);
    # a 16-char password whose only "symbol" is in the custom set counts; the same
    # with a default-set symbol (not in "€§") fails minSymbols
    testing.assertTrue(validate($s, "Abcdefghij12345€").valid);
    testing.assertFalse(validate($s, "Abcdefghij12345!").valid);
}

func hugePolicy() {
    return generate(withLength(base(), 16, 100000000));
}
# A huge maxLength is refused rather than generated.
func testMaxLengthCapped() {
    testing.assertThrows("hugePolicy", "password");
    testing.assertEqual(len(generate(withLength(base(), 4096, 4096))), 4096);
}

func negativeLength() {
    return withLength(base(), -5, -1);
}

func zeroLength() {
    return withLength(base(), 0, 0);
}

func invertedLength() {
    return withLength(base(), 8, 4);
}

func negativeMinimums() {
    return withMinimums(base(), -3, -3, -3, -3);
}

func handBuiltZeroLength() {
    def s as Schema;
    $s.minLength = 0;
    $s.maxLength = 0;
    $s.minLower = 0;
    $s.minUpper = 0;
    $s.minDigits = 0;
    $s.minSymbols = 0;
    return generate($s);
}

func handBuiltNegativeValidate() {
    def s as Schema;
    $s.minLength = -5;
    return validate($s, "");
}

# A negative / zero length or a negative minimum is refused, not clamped
# silently (withLength(0, 0) would make generate return "" and validate accept
# it).
func testInvalidSchemaRejected() {
    testing.assertThrows("negativeLength", "password");
    testing.assertThrows("zeroLength", "password");
    testing.assertThrows("invertedLength", "password");
    testing.assertThrows("negativeMinimums", "password");
    testing.assertThrows("handBuiltZeroLength", "password");
    testing.assertThrows("handBuiltNegativeValidate", "password");
    testing.assertEqual(len(generate(withMinimums(withLength(base(), 1, 1), 0, 0, 0, 0))), 1);
}

# The fields declare the default policy, which the deprecated schema() still
# returns, so a zero Schema generates 16 characters of every class.
func testSchemaFieldDefaults() {
    def s as Schema;
    testing.assertEqual($s.minLength, 16);
    testing.assertEqual($s.maxLength, 16);
    testing.assertTrue($s == schema());
    def p as string init generate($s);
    testing.assertEqual(len($p), 16);
    testing.assertTrue(validate($s, $p).valid);
}

func overflowingMinimums() {
    def s as Schema init base();
    $s.minLower = 9223372036854775807;
    generate($s);
}

# Minimums whose sum is past int64 are an infeasible schema.
func testHugeMinimumsAreRefused() {
    testing.assertThrows("overflowingMinimums", "password");
}
