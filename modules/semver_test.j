# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# semver_test.j - white-box tests for semver.j. Run with:
#
#     jennifer test modules/semver_test.j
#
# The overlay splices semver.j in first, so these tests reach its private
# helpers (isNum, sign, compareStr, compareIdent) by bare identifier as well
# as its exported surface.
use task;
use testing;
use meta;
use time;

# cmp compares two version strings, for terse ordering assertions.
func cmp(a as string, b as string) {
    return compare(parse($a), parse($b));
}

func testParseFields() {
    def v as Version init parse("1.2.3-rc.1+build.5");
    testing.assertEqual($v.major, 1);
    testing.assertEqual($v.minor, 2);
    testing.assertEqual($v.patch, 3);
    testing.assertEqual($v.prerelease, "rc.1");
    testing.assertEqual($v.build, "build.5");
}

func testRoundTrip() {
    testing.assertEqual(toString(parse("1.2.3")), "1.2.3");
    testing.assertEqual(toString(parse("1.0.0-alpha.1")), "1.0.0-alpha.1");
    testing.assertEqual(toString(parse("2.0.0+build.7")), "2.0.0+build.7");
    testing.assertEqual(toString(parse("1.2.3-rc.1+b.2")), "1.2.3-rc.1+b.2");
}

func testValidRejects() {
    testing.assertFalse(isValid("1.2.3.4")); # four segments
    testing.assertFalse(isValid("1.2")); # too few
    testing.assertFalse(isValid("01.0.0")); # leading zero in core
    testing.assertFalse(isValid("1.0.0-")); # empty prerelease
    testing.assertFalse(isValid("1.0.0+")); # empty build
    testing.assertFalse(isValid("1.0.0-01")); # leading zero in numeric prerelease
    testing.assertFalse(isValid("1.0.0-a..b")); # empty prerelease field
    testing.assertFalse(isValid(""));
    testing.assertTrue(isValid("0.0.0"));
    testing.assertTrue(isValid("1.0.0-alpha-beta")); # hyphen inside an identifier
}

func testParseThrowsOnInvalid() {
    testing.assertThrows("parseBad", "value");
}
func parseBad() {
    return parse("not-a-version");
}

func testCoreOrdering() {
    testing.assertEqual(cmp("1.0.0-alpha", "1.0.0"), -1);
    testing.assertEqual(cmp("1.0.0", "1.0.1"), -1);
    testing.assertEqual(cmp("1.0.1", "1.1.0"), -1);
    testing.assertEqual(cmp("1.1.0", "2.0.0"), -1);
    testing.assertEqual(cmp("2.0.0", "1.1.0"), 1);
    testing.assertEqual(cmp("1.0.0", "1.0.0"), 0);
}

# The precedence example from semver.org, item 11.
func testPrereleasePrecedence() {
    testing.assertEqual(cmp("1.0.0-alpha", "1.0.0-alpha.1"), -1);
    testing.assertEqual(cmp("1.0.0-alpha.1", "1.0.0-alpha.beta"), -1);
    testing.assertEqual(cmp("1.0.0-alpha.beta", "1.0.0-beta"), -1);
    testing.assertEqual(cmp("1.0.0-beta", "1.0.0-beta.2"), -1);
    testing.assertEqual(cmp("1.0.0-beta.2", "1.0.0-beta.11"), -1); # numeric, not lexical
    testing.assertEqual(cmp("1.0.0-beta.11", "1.0.0-rc.1"), -1);
    testing.assertEqual(cmp("1.0.0-rc.1", "1.0.0"), -1);
}

func testBuildIgnored() {
    testing.assertTrue(eq(parse("1.0.0+a"), parse("1.0.0+b")));
    testing.assertEqual(cmp("1.0.0+build.1", "1.0.0+build.2"), 0);
}

func testClassify() {
    testing.assertTrue(isStable(parse("1.0.0")));
    testing.assertFalse(isStable(parse("0.5.0"))); # 0.y.z is unstable
    testing.assertFalse(isStable(parse("1.0.0-rc")));
    testing.assertTrue(isPrerelease(parse("1.0.0-rc")));
    testing.assertFalse(isPrerelease(parse("1.0.0")));
}

func testIncrement() {
    testing.assertEqual(toString(incMajor(parse("1.2.3-rc+b"))), "2.0.0");
    testing.assertEqual(toString(incMinor(parse("1.2.3"))), "1.3.0");
    testing.assertEqual(toString(incPatch(parse("1.2.3"))), "1.2.4");
}

func testSort() {
    def vs as list of Version init [];
    $vs[] = parse("2.0.0");
    $vs[] = parse("1.0.0-alpha");
    $vs[] = parse("1.0.1");
    $vs[] = parse("1.0.0");
    $vs[] = parse("1.1.0");
    def out as list of Version init sort($vs);
    testing.assertEqual(toString($out[0]), "1.0.0-alpha");
    testing.assertEqual(toString($out[1]), "1.0.0");
    testing.assertEqual(toString($out[2]), "1.0.1");
    testing.assertEqual(toString($out[3]), "1.1.0");
    testing.assertEqual(toString($out[4]), "2.0.0");
}

# White-box: private helpers reached by bare identifier.
func testPrivateHelpers() {
    testing.assertTrue(isNum("42"));
    testing.assertFalse(isNum("4a"));
    testing.assertEqual(sign(-5), -1);
    testing.assertEqual(sign(0), 0);
    testing.assertEqual(sign(9), 1);
    testing.assertEqual(compareStr("alpha", "beta"), -1);
    testing.assertEqual(compareIdent("1", "beta"), -1); # numeric ranks below alphanumeric
    testing.assertEqual(compareIdent("2", "11"), -1); # numeric compared numerically
}

func testParsesInterpreterVersion() {
    # A real build stamps meta.VERSION with a semver ("0.17.0-dev+<n>.<sha>");
    # a plain `go test` build (no version codegen) uses the placeholder "dev",
    # which is correctly not semver. Assert validity only for a real version.
    if (not (meta.VERSION == "dev")) {
        testing.assertTrue(isValid(meta.VERSION));
    }
}

# --- comparison helpers + diff + rsort ------------------------------

func testCompareHelpers() {
    testing.assertTrue(gte(parse("2.0.0"), parse("2.0.0")));
    testing.assertTrue(gte(parse("2.0.1"), parse("2.0.0")));
    testing.assertFalse(gte(parse("1.9.9"), parse("2.0.0")));
    testing.assertTrue(lte(parse("2.0.0"), parse("2.0.0")));
    testing.assertTrue(lte(parse("1.0.0"), parse("2.0.0")));
    testing.assertTrue(neq(parse("1.0.0"), parse("1.0.1")));
    testing.assertFalse(neq(parse("1.0.0"), parse("1.0.0+build"))); # build ignored
}

func testDiff() {
    testing.assertEqual(diff(parse("1.2.3"), parse("2.0.0")), "major");
    testing.assertEqual(diff(parse("1.2.3"), parse("1.3.0")), "minor");
    testing.assertEqual(diff(parse("1.2.3"), parse("1.2.4")), "patch");
    testing.assertEqual(diff(parse("1.2.3"), parse("1.2.3-rc.1")), "prerelease");
    testing.assertEqual(diff(parse("1.2.3"), parse("1.2.3")), "");
    testing.assertEqual(diff(parse("1.2.3"), parse("1.2.3+build")), ""); # build ignored
}

func testRsort() {
    def vs as list of Version init [];
    $vs[] = parse("1.0.0");
    $vs[] = parse("2.0.0");
    $vs[] = parse("1.5.0");
    def out as list of Version init rsort($vs);
    testing.assertEqual(toString($out[0]), "2.0.0");
    testing.assertEqual(toString($out[1]), "1.5.0");
    testing.assertEqual(toString($out[2]), "1.0.0");
}

# --- ranges: single constraints ----

func testWildcardMatchesAnyRelease() {
    testing.assertTrue(satisfies("1.0.0", "*"));
    testing.assertTrue(satisfies("0.0.1", ""));
    testing.assertTrue(satisfies("9.9.9", "any"));
    testing.assertFalse(satisfies("not-a-version", "*"));
    testing.assertFalse(satisfies("1.0.0-rc.1", "*")); # prerelease excluded
}

func testExactAndCaret() {
    testing.assertTrue(satisfies("1.2.3", "1.2.3"));
    testing.assertTrue(satisfies("1.2.3", "=1.2.3"));
    testing.assertFalse(satisfies("1.2.4", "1.2.3"));
    testing.assertTrue(satisfies("1.4.9", "^1.2.0"));
    testing.assertFalse(satisfies("2.0.0", "^1.2.0"));
    testing.assertTrue(satisfies("0.2.9", "^0.2.3"));
    testing.assertFalse(satisfies("0.3.0", "^0.2.3"));
    testing.assertFalse(satisfies("0.0.4", "^0.0.3"));
    testing.assertTrue(satisfies("0.0.9", "^0.0"));
    testing.assertFalse(satisfies("0.1.0", "^0.0"));
}

func testTildeAndComparators() {
    testing.assertTrue(satisfies("1.2.9", "~1.2.3"));
    testing.assertFalse(satisfies("1.3.0", "~1.2.3"));
    testing.assertTrue(satisfies("1.5.0", "~1"));
    testing.assertFalse(satisfies("2.0.0", "~1"));
    testing.assertTrue(satisfies("2.0.0", ">=1.2.3"));
    testing.assertFalse(satisfies("1.2.2", ">=1.2.3"));
    testing.assertTrue(satisfies("1.2.4", ">1.2.3"));
    testing.assertFalse(satisfies("1.2.3", ">1.2.3"));
    testing.assertFalse(satisfies("1.2.4", "<=1.2.3"));
    testing.assertTrue(satisfies("1.2.2", "<1.2.3"));
}

func testPrereleaseGate() {
    testing.assertFalse(satisfies("2.0.0-rc.1", "^1.2.0"));
    testing.assertFalse(satisfies("1.3.0-beta", "~1.2.0"));
    testing.assertTrue(satisfies("1.2.3-rc.1", "=1.2.3-rc.1"));
    # a prerelease matches a range that pins a prerelease at the same tuple
    testing.assertTrue(satisfies("1.2.3-rc.2", ">=1.2.3-rc.1 <1.3.0"));
    # but not one pinned at a different tuple
    testing.assertFalse(satisfies("1.4.0-rc.1", ">=1.2.3-rc.1 <2.0.0"));
}

func testInvalidVersionNeverMatches() {
    testing.assertFalse(satisfies("1.2", "^1.0.0"));
    testing.assertFalse(satisfies("", "*"));
}

# A caret / tilde range whose operand carries a prerelease keeps that
# prerelease as the inclusive lower bound (npm semantics), rather than
# rounding up to the bare release and excluding it.
func testCaretTildePrereleaseLowerBound() {
    testing.assertTrue(satisfies("1.2.3-rc.2", "^1.2.3-rc.1"));
    testing.assertTrue(satisfies("1.2.3-rc.1", "^1.2.3-rc.1"));
    testing.assertFalse(satisfies("1.2.3-rc.0", "^1.2.3-rc.1")); # below the pinned prerelease
    testing.assertTrue(satisfies("1.2.4", "^1.2.3-rc.1")); # a later release still matches
    testing.assertTrue(satisfies("1.2.3-rc.2", "~1.2.3-rc.1"));
    testing.assertFalse(satisfies("1.3.0-rc.1", "~1.2.3-rc.1")); # outside the tilde patch window
}

func testMinVersionCaretPrerelease() {
    testing.assertEqual(minVersion("^1.2.3-rc.1"), "1.2.3-rc.1");
    testing.assertEqual(minVersion("~1.2.3-rc.1"), "1.2.3-rc.1");
}

# --- ranges: compound (new) -----------------------------------------

func testCompoundAnd() {
    testing.assertTrue(satisfies("1.5.0", ">=1.2.0 <2.0.0"));
    testing.assertFalse(satisfies("2.0.0", ">=1.2.0 <2.0.0"));
    testing.assertFalse(satisfies("1.1.0", ">=1.2.0 <2.0.0"));
    testing.assertTrue(satisfies("1.9.0", ">=1.2.0,<2.0.0")); # comma also = AND
}

func testCompoundOr() {
    testing.assertTrue(satisfies("1.4.0", "^1.0.0 || ^3.0.0"));
    testing.assertTrue(satisfies("3.4.0", "^1.0.0 || ^3.0.0"));
    testing.assertFalse(satisfies("2.0.0", "^1.0.0 || ^3.0.0"));
}

func testHyphenRanges() {
    testing.assertTrue(satisfies("2.0.0", "1.2.3 - 2.3.4"));
    testing.assertTrue(satisfies("2.3.4", "1.2.3 - 2.3.4")); # inclusive upper
    testing.assertFalse(satisfies("2.3.5", "1.2.3 - 2.3.4"));
    testing.assertFalse(satisfies("1.2.2", "1.2.3 - 2.3.4"));
    testing.assertTrue(satisfies("2.3.9", "1.2 - 2.3")); # partial upper -> <2.4.0
    testing.assertFalse(satisfies("2.4.0", "1.2 - 2.3"));
}

func testXRangesAndBarePartials() {
    testing.assertTrue(satisfies("1.9.9", "1.x"));
    testing.assertFalse(satisfies("2.0.0", "1.x"));
    testing.assertTrue(satisfies("1.2.7", "1.2.*"));
    testing.assertFalse(satisfies("1.3.0", "1.2.X"));
    testing.assertTrue(satisfies("1.2.7", "1.2")); # bare 2-part = 1.2.x
    testing.assertFalse(satisfies("1.3.0", "1.2"));
    testing.assertTrue(satisfies("1.9.0", "1")); # bare 1-part = 1.x
}

# --- ranges: selection + validation (new) ---------------------------

func testMaxSatisfying() {
    def vers as list of string init ["1.0.0", "1.2.0", "1.4.3", "2.0.0"];
    testing.assertEqual(maxSatisfying($vers, "^1.2.0"), "1.4.3");
    testing.assertEqual(maxSatisfying($vers, ">=1.0.0"), "2.0.0");
    testing.assertEqual(maxSatisfying($vers, "~1.0.0"), "1.0.0");
    testing.assertEqual(maxSatisfying($vers, "^9.0.0"), "");
    def messy as list of string init ["bad", "1.2.0", "also-bad", "1.3.0"];
    testing.assertEqual(maxSatisfying($messy, "^1.0.0"), "1.3.0"); # invalids skipped
}

func testMinSatisfying() {
    def vers as list of string init ["1.0.0", "1.2.0", "1.4.3", "2.0.0"];
    testing.assertEqual(minSatisfying($vers, "^1.2.0"), "1.2.0");
    testing.assertEqual(minSatisfying($vers, ">=1.0.0"), "1.0.0");
    testing.assertEqual(minSatisfying($vers, "^9.0.0"), "");
}

# Whitespace after a comparator operator must not turn ">= 1.2.3" into an
# exact match (the operator and operand rejoin).
func testWhitespaceAfterOperator() {
    testing.assertTrue(satisfies("1.5.0", ">= 1.2.3"));
    testing.assertFalse(satisfies("1.1.0", ">= 1.2.3"));
    testing.assertTrue(satisfies("1.2.0", "<= 2.0.0"));
    testing.assertTrue(satisfies("1.9.9", "^ 1.2.0"));
    testing.assertTrue(satisfies("1.5.0", ">= 1.2.0 < 2.0.0"));
    testing.assertFalse(satisfies("2.1.0", ">= 1.2.0 < 2.0.0"));
}

func testValidRange() {
    testing.assertTrue(validRange("*"));
    testing.assertTrue(validRange(""));
    testing.assertTrue(validRange("^1.2.0"));
    testing.assertTrue(validRange(">=1.0.0 <2.0.0"));
    testing.assertTrue(validRange("^1.0.0 || ~2.3.0"));
    testing.assertTrue(validRange("1.2.3 - 2.3.4"));
    testing.assertTrue(validRange("1.x"));
    testing.assertFalse(validRange("garbage!!"));
    testing.assertFalse(validRange(">=notaversion"));
}

# One operand grammar for validRange and satisfies: what validRange rejects,
# satisfies throws for, instead of evaluating a malformed operand.
func testMalformedRangesAreInvalid() {
    def bad as list of string init [
        ">=1.2.3.4",
        "^1.2.3.4",
        "~1.2.3.4.5",
        "01.2.3",
        ">=01",
        "1.2.3-01",
        "^1.2.3-",
        "^1.2.3+",
        "1.x.3",
        ">=1.2.3-a..b",
        "1.2-rc",
        ">=1.2.3 <",
        "^99999999999999999999",
        ">=99999999999999999999.0.0",
        "99999999999999999999 - 2",
        "1.2.3.4 - 2",
        "foo"
    ];
    for (def r in $bad) {
        testing.assertFalse(validRange($r));
        def kind as string init "";
        try {
            satisfies("1.2.3", $r);
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($kind, "value");
        testing.assertEqual(minVersion($r), "");
    }
    testing.assertThrows("maxSatisfyingInvalidRange", "value");
    testing.assertTrue(validRange("1.2.x"));
    testing.assertTrue(validRange("^1.2.3-rc.1+b.2"));
    testing.assertTrue(satisfies("1.2.3", "x.x.x"));
    testing.assertTrue(satisfies("1.2.3", "^9223372036854775806 || 1.2"));
}
func maxSatisfyingInvalidRange() {
    return maxSatisfying(["1.0.0"], ">=1.2.3.4");
}

# --- ranges: private machinery --------------------------------------

func testRangeHelpers() {
    testing.assertTrue(isWild("*"));
    testing.assertTrue(isWild("x"));
    testing.assertFalse(isWild("1.0.0"));
    def c as Core init parseCore("1.2.x");
    testing.assertEqual($c.major, 1);
    testing.assertEqual($c.minor, 2);
    testing.assertEqual($c.count, 2);
    testing.assertEqual(toString(caretUpper(parseCore("1.2.3"))), "2.0.0");
    testing.assertEqual(toString(tildeUpper(parseCore("1.2"))), "1.3.0");
    testing.assertEqual(len(tokenize(">=1.2.0  <2.0.0")), 2);
    testing.assertEqual(operandOf(">=1.2.0"), "1.2.0");
}

# --- lenient input: coerce / clean ----------------------------------

func testCoerce() {
    testing.assertEqual(coerce("v1.2.3"), "1.2.3");
    testing.assertEqual(coerce("1.2"), "1.2.0");
    testing.assertEqual(coerce("2"), "2.0.0");
    testing.assertEqual(coerce("release-2.3"), "2.3.0");
    testing.assertEqual(coerce("v01.02.03"), "1.2.3"); # leading zeros normalised
    testing.assertEqual(coerce("latest"), "");
}

func testClean() {
    testing.assertEqual(clean("v1.2.3"), "1.2.3");
    testing.assertEqual(clean("  =1.2.3  "), "1.2.3");
    testing.assertEqual(clean("1.2.3+build"), "1.2.3+build");
    testing.assertEqual(clean("1.2"), ""); # strict: not a full version
    testing.assertEqual(clean("garbage"), "");
}

# --- range algebra: minVersion / intersects / subset / gtr ----------

func testMinVersion() {
    testing.assertEqual(minVersion("^1.2.0"), "1.2.0");
    testing.assertEqual(minVersion(">=1.2.3"), "1.2.3");
    testing.assertEqual(minVersion(">1.2.3"), "1.2.4");
    testing.assertEqual(minVersion("<2.0.0"), "0.0.0");
    testing.assertEqual(minVersion("^2.0.0 || ^0.5.0"), "0.5.0");
    testing.assertEqual(minVersion("garbage"), "");
}

func testIntersects() {
    testing.assertTrue(intersects("^1.2.0", ">=1.5.0"));
    testing.assertFalse(intersects("^1.2.0", "^2.0.0"));
    testing.assertTrue(intersects(">=1.5.0 <1.8.0", "^1.2.0"));
    testing.assertFalse(intersects("^1.0.0", "^2.0.0 || ^3.0.0"));
    testing.assertTrue(intersects("^1.0.0 || ^3.0.0", "^3.2.0"));
    testing.assertFalse(intersects("^1.0.0", "garbage"));
}

func testSubset() {
    testing.assertTrue(subset("^1.5.0", "^1.0.0"));
    testing.assertFalse(subset("^1.0.0", "^1.5.0"));
    testing.assertTrue(subset("~1.2.3", "^1.0.0"));
    testing.assertTrue(subset(">=1.2.0 <1.5.0", "^1.0.0"));
    testing.assertTrue(subset("^1.0.0 || ^2.0.0", ">=1.0.0 <3.0.0"));
    testing.assertFalse(subset("^1.0.0 || ^3.0.0", "^1.0.0")); # the ^3 clause is not covered
}

func testGtrLtrOutside() {
    testing.assertTrue(gtr("2.0.0", "^1.2.0"));
    testing.assertFalse(gtr("1.5.0", "^1.2.0"));
    testing.assertFalse(gtr("9.9.9", ">=1.0.0")); # unbounded above
    testing.assertTrue(ltr("0.9.0", "^1.2.0"));
    testing.assertFalse(ltr("1.5.0", "^1.2.0"));
    testing.assertTrue(outside("2.0.0", "^1.2.0"));
    testing.assertTrue(outside("0.1.0", "^1.2.0"));
    testing.assertFalse(outside("2.5.0", "^1.0.0 || ^3.0.0")); # interior gap is not outside
}

# --- range algebra: prerelease-precise ------------------------------

func testMinVersionPrerelease() {
    testing.assertEqual(minVersion(">=1.2.3-rc.1"), "1.2.3-rc.1");
    testing.assertEqual(minVersion(">=1.2.3-rc.1 <2.0.0"), "1.2.3-rc.1");
    # the version right after an excluded prerelease is that prerelease + ".0" (npm)
    testing.assertEqual(minVersion(">1.2.3-rc.1"), "1.2.3-rc.1.0");
}

func testIntersectsPrerelease() {
    testing.assertTrue(intersects(">=1.2.3-rc.1 <1.2.3", ">=1.2.3-rc.2 <1.2.3")); # same tuple
    testing.assertFalse(intersects(">=1.2.3-rc.1 <1.2.3", ">=1.5.0-rc.1 <1.5.0")); # different tuple
    testing.assertFalse(intersects(">=1.2.3-rc.1 <1.2.3", "^1.0.0")); # pre-only vs release
    testing.assertTrue(intersects(">=1.2.3-rc.1 <2.0.0", "^1.5.0")); # shares releases
}

func testSubsetPrerelease() {
    testing.assertTrue(subset(">=1.2.3-rc.1 <1.3.0", ">=1.2.3-rc.1 <1.3.0"));
    testing.assertFalse(subset(">=1.2.3-rc.1 <2.0.0", "^1.2.3")); # caret admits no prereleases
    testing.assertTrue(subset(">=1.2.3-rc.5 <1.5.0", ">=1.2.3-rc.1 <2.0.0")); # outer pins the tuple
}

func testLtrPrerelease() {
    testing.assertTrue(ltr("1.2.3-rc.0", ">=1.2.3-rc.1 <2.0.0"));
    testing.assertFalse(ltr("1.2.3-rc.2", ">=1.2.3-rc.1 <2.0.0"));
}

# --- simplifyRange --------------------------------------------------

func testSimplifyRange() {
    def vers as list of string init ["1.0.0", "1.1.0", "1.2.0", "1.3.0", "2.0.0", "2.1.0"];
    testing.assertEqual(
        simplifyRange($vers, ">=1.0.0 <=1.0.0 || >=1.1.0 <=1.3.0"),
        ">=1.0.0 <=1.3.0");
    testing.assertEqual(simplifyRange($vers, ">=1.0.0"), "*");
    testing.assertEqual(simplifyRange($vers, "^9.0.0"), "<0.0.0-0");
    testing.assertEqual(simplifyRange($vers, "^1.0.0"), "^1.0.0"); # original kept when shorter
    testing.assertEqual(simplifyRange($vers, "1.0.0 || 2.1.0"), "1.0.0 || 2.1.0");
}

# simplifyRange must not drop prerelease versions the original matched (the "*"
# shortcut excludes prereleases): the produced range still matches them.
func testSimplifyRangePreservesPrereleases() {
    def vers as list of string init ["1.2.3-rc.1"];
    def out as string init simplifyRange($vers, ">=1.2.3-rc.1 <1.3.0");
    testing.assertFalse($out == "*"); # "*" would match nothing here
    testing.assertTrue(satisfies("1.2.3-rc.1", $out)); # the produced range keeps it
}

# isValid is true exactly when parse succeeds: a core part above MAX_PART fails
# both, rather than validating and then breaking a later parse / sort.
func testIsValidAgreesWithParseOnHugeParts() {
    testing.assertTrue(isValid("9223372036854775806.0.0"));
    testing.assertEqual(parse("9223372036854775806.0.0").major, MAX_PART);
    testing.assertFalse(isValid("9223372036854775807.0.0"));
    testing.assertFalse(isValid("99999999999999999999.0.0"));
    testing.assertFalse(isValid("1.99999999999999999999.0"));
    testing.assertFalse(isValid("1.0.99999999999999999999"));
    testing.assertThrows("parseHuge", "value");
}

# isValid decides a string shorter than MAX_PART_TEXT from the grammar alone and
# checks the core numbers only for a longer one; both paths agree with parse.
func testIsValidLengthPaths() {
    for (def v in [
        "1.2.3",
        "123456789012.1.12",
        "1.2.3-rc.1+b.5",
        "1.2.3-a.very.long.prerelease.tag",
        "1.2.3+build.metadata.longer.than.nineteen",
        "999999999999999999.0.0"
    ]) {
        testing.assertTrue(isValid($v));
        testing.assertEqual(toString(parse($v)), $v);
    }
    testing.assertTrue(isValid("123456789012345.0.0")); # exactly 19: the full check
    testing.assertFalse(isValid("1.2.3-01"));
    testing.assertFalse(isValid("9999999999999999999.0.0"));
}
func parseHuge() {
    return parse("99999999999999999999.0.0");
}

# Numeric prerelease identifiers have no size limit and compare numerically
# without passing through an int.
func testHugePrereleaseNumbersCompare() {
    testing.assertTrue(isValid("1.0.0-99999999999999999999"));
    testing.assertEqual(cmp("1.0.0-99999999999999999999", "1.0.0-99999999999999999998"), 1);
    testing.assertEqual(cmp("1.0.0-9", "1.0.0-10"), -1);
    testing.assertEqual(cmp("1.0.0-99999999999999999999", "1.0.0-99999999999999999999"), 0);
    testing.assertEqual(cmp("1.0.0-99999999999999999999", "1.0.0-alpha"), -1);
}

# Caret / tilde bounds at the largest valid part reach the infinity sentinel
# instead of overflowing, and versions above 1e12 still order.
func testRangesAtTheLargestPart() {
    testing.assertTrue(satisfies("9223372036854775806.0.0", "^9223372036854775806.0.0"));
    testing.assertTrue(satisfies("1.9223372036854775806.5", "~1.9223372036854775806.0"));
    testing.assertTrue(satisfies("0.0.9223372036854775806", "^0.0.9223372036854775806"));
    testing.assertFalse(satisfies("2000000000001.0.0", "^2000000000000.0.0"));
    testing.assertTrue(satisfies("2000000000000.5.0", "^2000000000000.0.0"));
    testing.assertTrue(satisfies("5000000000000.0.0", ">=1.0.0"));
}

func testIncrementPastTheLargestPartThrows() {
    testing.assertThrows("incMajorAtMax", "value");
    testing.assertEqual(toString(incPatch(parse("1.2.3"))), "1.2.4");
}
func incMajorAtMax() {
    return incMajor(parse("9223372036854775806.0.0"));
}

# --- fixes from the 2026-12-05 review ---------------------------------

# A strict `>` above a part at its largest value carries into the next part
# instead of throwing, and a range with nothing above it is empty.
func testMinVersionAtTheLargestPart() {
    testing.assertEqual(minVersion(">1.0.9223372036854775806"), "1.1.0");
    testing.assertEqual(minVersion(">1.9223372036854775806"), "2.0.0");
    testing.assertEqual(minVersion(">9223372036854775806"), "");
    testing.assertTrue(intersects(">1.0.9223372036854775806", "*"));
}

# The version right after an excluded prerelease is that prerelease + ".0".
func testMinVersionAfterExcludedPrerelease() {
    testing.assertEqual(minVersion(">1.3.2-beta.2"), "1.3.2-beta.2.0");
    testing.assertTrue(satisfies(minVersion(">1.3.2-beta.2"), ">1.3.2-beta.2"));
}

# coerce never throws: a number no version can hold is no match.
func testCoerceOversizedNumber() {
    testing.assertEqual(coerce("v99999999999999999999.1"), "");
    testing.assertEqual(coerce("9223372036854775807"), "");
    testing.assertEqual(coerce("1.99999999999999999999"), "");
    testing.assertEqual(coerce("v9223372036854775806.007"), "9223372036854775806.7.0");
}

# An all-wildcard operand puts no bound on its side.
func testAllWildcardOperandIsUnbounded() {
    testing.assertTrue(satisfies("5.0.0", "^*"));
    testing.assertTrue(satisfies("5.0.0", "~*"));
    testing.assertTrue(satisfies("5.0.0", "^x.x.x"));
    testing.assertTrue(satisfies("5.0.0", "=x.x"));
    testing.assertTrue(satisfies("5.0.0", "1.2.3 - *"));
    testing.assertTrue(satisfies("1.5.0", "1.2.3 - x.x"));
    testing.assertFalse(satisfies("1.0.0", ">*"));
    testing.assertEqual(minVersion(">*"), "");
    testing.assertTrue(subset("^2", "=x.x"));
    testing.assertTrue(intersects("<=*", "^2"));
}

# A hyphen range keeps the prerelease of its lower bound.
func testHyphenKeepsLowerPrerelease() {
    testing.assertTrue(satisfies("1.2.3-rc.1", "1.2.3-rc.1 - 2.0.0"));
    testing.assertTrue(satisfies("1.2.3-rc.2", "1.2.3-rc.1 - 2.0.0"));
    testing.assertFalse(satisfies("1.2.3-rc.0", "1.2.3-rc.1 - 2.0.0"));
    testing.assertEqual(minVersion("1.2.3-rc.1 - 2.0.0"), "1.2.3-rc.1");
}

# The floor of a range is 0.0.0-0, so 0.0.0 prereleases can be in range.
func testFloorAdmitsZeroPrereleases() {
    testing.assertTrue(satisfies("0.0.0-0", "<=0.0.0-1"));
    testing.assertEqual(minVersion("<=0.0.0-1"), "0.0.0-0");
    testing.assertEqual(minVersion("0.0.0-1"), "0.0.0-1");
    testing.assertTrue(intersects("0.0.0-1", "0.0.0-1"));
    testing.assertTrue(ltr("0.0.0-0", "0.0.0-1"));
    # npm: `>=0.0.0` is no lower bound, so `<0.0.0-1` alone decides
    testing.assertTrue(satisfies("0.0.0-0", ">=0 <0.0.0-1"));
}

# A caret / tilde / partial upper bound excludes the bound's prereleases even
# when another comparator pins that tuple (npm writes `^1.2` as `<2.0.0-0`).
func testImpliedUpperBoundExcludesItsPrereleases() {
    testing.assertFalse(satisfies("1.3.0-rc.1", "<=1.2 >=1.3.0-rc.1"));
    testing.assertFalse(satisfies("2.0.0-rc.1", "^1.2.3 >=2.0.0-rc.0"));
    testing.assertFalse(satisfies("1.2.0-rc.1", "<1.2 >=1.2.0-rc.0"));
}

# maxSatisfying parses the range once, and sort builds one key per version:
# both cost about what parsing the versions does.
func testRangeAndSortCostScaleWithParsing() {
    def strs as list of string init [];
    for (def i in 0..8000) {
        $strs[] = "{$i % 7}.{$i % 13}.{$i % 5}-rc.{$i % 11}";
    }
    # Up to three attempts (timing is noisy on a loaded machine); a range
    # parsed per version or a key per comparison fails all three.
    def tries as list of string init [];
    while (len($tries) < 3) {
        def vs as list of Version init [];
        def t0 as time.Time init time.now();
        for (def s in $strs) {
            $vs[] = parse($s);
        }
        def base as int init time.milliseconds(time.sub(time.now(), $t0));
        $t0 = time.now();
        maxSatisfying($strs, ">=1.2.3-rc.1 <5.0.0 || ^6.1.0-rc.0 || ~0.3.1 >0.3.2-rc.4");
        def maxMs as int init time.milliseconds(time.sub(time.now(), $t0));
        $t0 = time.now();
        def sorted as list of Version init sort($vs);
        def sortMs as int init time.milliseconds(time.sub(time.now(), $t0));
        testing.assertEqual(len($sorted), 8000);
        if ($maxMs < 4 * $base + 200 and $sortMs < 2 * $base + 200) {
            break;
        }
        $tries[] = "parsing {$base} ms, maxSatisfying {$maxMs} ms, sort {$sortMs} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# sort agrees with compare on identifiers of every kind.
func testSortMatchesCompare() {
    def vs as list of Version init [];
    for (def s in [
        "1.0.0-alpha.1",
        "1.0.0",
        "1.0.0-alpha",
        "1.0.0-alpha.beta",
        "1.0.0-beta.11",
        "1.0.0-beta.2",
        "1.0.0-rc.1",
        "1.0.0-99999999999999999999",
        "1.0.0-1",
        "1.0.0-alpha.-",
        "10.0.0",
        "9223372036854775806.0.0",
        "1.0.0-beta",
        "0.0.0-0",
        "1.0.0+b2",
        "1.0.0-A"
    ]) {
        $vs[] = parse($s);
    }
    def out as list of Version init sort($vs);
    def i as int init 1;
    while ($i < len($out)) {
        testing.assertNotEqual(compare($out[$i - 1], $out[$i]), 1);
        $i = $i + 1;
    }
    testing.assertEqual(toString($out[0]), "0.0.0-0");
    testing.assertEqual(toString($out[len($out) - 1]), "9223372036854775806.0.0");
}

func satisfiesEmptyClause() {
    satisfies("1.0.0", "^1 ||");
}
func testEmptyClauseIsInvalid() {
    for (def r in ["||", "^1 ||", "|| ^1", "^1 || || ^2", "^1 || ,"]) {
        testing.assertFalse(validRange($r));
        testing.assertEqual(minVersion($r), "");
        testing.assertFalse(intersects($r, "*"));
    }
    testing.assertTrue(validRange(""));
    testing.assertTrue(satisfies("5.0.0", ""));
    testing.assertThrows("satisfiesEmptyClause", "value");
}

func testMinVersionPrereleaseFloor() {
    testing.assertEqual(minVersion(">1.2.3 <1.2.4-rc.5"), "1.2.4-0");
    testing.assertTrue(satisfies("1.2.4-0", ">1.2.3 <1.2.4-rc.5"));
    testing.assertEqual(minVersion(">1.2.3-rc.1 <1.2.3-rc.1.0"), "");
    testing.assertEqual(minVersion(">1.2.3 <1.2.4-0"), "");
    testing.assertFalse(intersects(">1.2.3 <1.2.4-0", "<1.2.4-0"));
    testing.assertEqual(minVersion(">=1.0.0 <2.0.0-rc.1"), "1.0.0");
}

func testSubsetEqualLowerBounds() {
    testing.assertTrue(subset("1.0.0", ">1.0.0 || >=1.0.0"));
    testing.assertTrue(subset(">=1.0.0", ">1.0.0 || 1.0.0"));
    testing.assertFalse(subset("1.0.0", ">1.0.0 || >=1.0.1"));
}

# Ranges of many clauses: the work must not grow with the product of the clause
# numbers. The allocation budget counts it without a clock.
func manyClauses() as int {
    task.setAllocBudget(250000000);
    def even as list of string init [];
    def odd as list of string init [];
    def versions as list of string init [];
    for (def i in 0..500) {
        $even[] = "{$i}.0.0-rc.1 - {$i}.0.0";
        $odd[] = "{$i}.1.0-rc.1 - {$i}.1.0";
        $versions[] = "{$i}.0.0-rc.2";
    }
    def a as string init strings.join($even, "||");
    def b as string init strings.join($odd, "||");
    testing.assertFalse(intersects($a, $b));
    testing.assertTrue(intersects($a, $b + "||499.0.0-rc.1 - 499.0.0-rc.2"));
    testing.assertTrue(subset($a, $a));
    testing.assertFalse(subset($a, $b));
    testing.assertEqual(maxSatisfying($versions, $a), "499.0.0-rc.2");
    testing.assertEqual(minSatisfying($versions, $a), "0.0.0-rc.2");
    return task.allocatedBytes();
}
func testManyClauses() {
    def t as task of int init spawn {
        return manyClauses();
    };
    testing.assertTrue(task.wait($t) < 250000000);
}

# Ranges that allow the same versions are subsets of each other, however their
# bounds are written.
func testSubsetComparesWhatIsAllowed() {
    for (def pair in [
        [">=1.0.0 <2.0.0", "^1.0.0"],
        [">=1.0.0 <1.5.0 || >=1.5.0 <2.0.0", "^1.0.0"],
        [">=1.0.0 <3.0.0", "1.x || 2.x"],
        [">=1.0.0 <=1.5.0 || >1.5.0 <2.0.0", "1.x"],
        [">=1.2.3 <=1.2.5", "1.2.3 || 1.2.4 || 1.2.5"],
        [">=1.2.3-rc.1 <2.0.0", ">=1.2.3-rc.1 <2.0.0-0"]
    ]) {
        testing.assertTrue(subset($pair[0], $pair[1]));
        testing.assertTrue(subset($pair[1], $pair[0]));
    }
    testing.assertTrue(subset(">1.2.3 <1.2.4", "^9.0.0")); # allows nothing
    testing.assertFalse(subset(">=1.0.0 <=2.0.0", "^1.0.0"));
    testing.assertFalse(subset(">=1.0.0 <3.0.0", "1.x || >2.0.0"));
    testing.assertFalse(subset(">=1.2.3-rc.1 <1.2.3", "^1.0.0"));
    testing.assertFalse(subset(">=2.0.0-rc.1 <2.0.1", ">=1.0.0"));
    testing.assertFalse(subset("*", "<9.0.0"));
}

# A prerelease the range does not admit is outside it at either end.
func testOutsidePrereleases() {
    testing.assertTrue(gtr("1.2.4-rc", "<1.2.4"));
    testing.assertTrue(gtr("1.2.4", "<1.2.4"));
    testing.assertFalse(gtr("1.2.3", "<1.2.4"));
    testing.assertFalse(gtr("1.2.4-rc", ">=1.2.4-alpha <1.2.4"));
    testing.assertFalse(gtr("1.2.4-rc", "<1.2.4 || 2.0.0"));
    testing.assertTrue(ltr("1.2.3-rc", ">1.2.2"));
    testing.assertFalse(ltr("1.2.3", ">1.2.2"));
    testing.assertTrue(outside("1.2.4-rc", "<1.2.4"));
}
